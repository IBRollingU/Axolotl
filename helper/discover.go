package main

// The Library's own shelf: open-source apps whose developers publish the files themselves, and a search
// for anything else on GitHub. Nothing is hosted by Axolotl; every file comes from its developer.

import (
	"encoding/json"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type shelf struct {
	Name, About, Repo, Kind string
	tv, ios                 *regexp.Regexp // which file is for which device
}

var re = regexp.MustCompile

// Each of these was checked to publish .ipa files on its own releases page. Provenance 3.3.0 isn't here because it
// needs iCloud and stops when it's opened with a free Apple ID.
var shelves = []shelf{
	{"Manic EMU", "Classic console games, with controllers and skins", "Manic-EMU/ManicEMU", "Games", re(`(?i)^manicemutv.*\.ipa$`), re(`(?i)^manicemu\.v[\d.]+\.SideloadJIT\.ipa$`)},
	{"Streamyfin", "Watch your own Jellyfin server", "streamyfin/streamyfin", "Video", re(`(?i)-ios-tv.*\.ipa$`), re(`(?i)-ios\.ipa$`)},
	{"Yattee", "Private online video. This is a test version.", "yattee/yattee", "Video", re(`(?i)tvos.*\.ipa$`), re(`(?i)-ios\.ipa$`)},
	{"UTM SE", "Runs other systems on an iPhone or iPad", "utmapp/UTM", "Tools", nil, re(`^UTM-SE\.ipa$`)},
	{"iTorrent", "Torrents that work with the Files app", "XITRIX/iTorrent", "Tools", nil, re(`(?i)^itorrent.*\.ipa$`)},
	{"Mini vMac", "An early Mac. You add your own system files.", "zydeco/minivmac4ios", "Tools", nil, re(`(?i)^minivmac.*\.ipa$`)},
}

var altStore = "https://apps.altstore.io"

// Item is one app on the shelf, with the right file for each kind of device.
type Item struct {
	Name  string  `json:"name"`
	About string  `json:"about"`
	Icon  string  `json:"icon"`
	Kind  string  `json:"kind"`
	From  string  `json:"from"`
	Page  string  `json:"page,omitempty"`
	TV    *Choice `json:"tv,omitempty"`
	IOS   *Choice `json:"ios,omitempty"`
}

type Shelf struct {
	Items  []Item    `json:"items"`
	Missed int       `json:"missed"` // how many couldn't be reached this time
	At     time.Time `json:"at"`
	By     string    `json:"by"` // the version that made it, so a new list shows up straight away
}

var discoverTurn sync.Mutex

func owner(repo string) string {
	return "https://github.com/" + strings.Split(repo, "/")[0] + ".png?size=96"
}

// discover gives the shelf, asking the developers' pages at most twice a day.
func discover(fresh bool) Shelf {
	discoverTurn.Lock()
	defer discoverTurn.Unlock()
	file := filepath.Join(home, "shelf.json")
	var old Shelf
	if b, err := os.ReadFile(file); err == nil {
		json.Unmarshal(b, &old)
	}
	if old.By == version && len(old.Items) > 0 && !fresh && time.Since(old.At) < 12*time.Hour && (old.Missed == 0 || time.Since(old.At) < 20*time.Minute) {
		return old
	}
	got := make([]*Item, len(shelves))
	var more []Item
	var wg sync.WaitGroup
	for i, s := range shelves {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, err := findGitHub(s.Repo)
			if err != nil {
				return
			}
			it := Item{Name: s.Name, About: s.About, Kind: s.Kind, Icon: owner(s.Repo), From: s.Repo, Page: "https://github.com/" + s.Repo}
			for _, c := range l {
				file, c := c.Source.Pick, c
				c.Name, c.Icon = s.Name, it.Icon
				if s.tv != nil && it.TV == nil && s.tv.MatchString(file) {
					c.TV, it.TV = true, &c
				} else if s.ios != nil && it.IOS == nil && s.ios.MatchString(file) {
					c.TV, it.IOS = false, &c
				}
			}
			if it.TV != nil || it.IOS != nil {
				got[i] = &it
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		l, err := findSource(altStore)
		if err != nil {
			return
		}
		for _, c := range l {
			c := c
			if strings.Contains(strings.ToLower(c.Source.Pick), "altstore") || len(more) == 12 { // AltStore itself needs its own helper
				continue
			}
			more = append(more, Item{Name: c.Name, About: c.About, Icon: c.Icon, Kind: "AltStore", From: "AltStore", IOS: &c})
		}
	}()
	wg.Wait()
	out := Shelf{Items: []Item{}, At: time.Now(), By: version}
	for i, it := range got {
		if it == nil { // keep what was known if a page didn't answer this time
			out.Missed++
			for _, o := range old.Items {
				if o.From == shelves[i].Repo {
					it = &o
				}
			}
		}
		if it != nil {
			out.Items = append(out.Items, *it)
		}
	}
	out.Items = append(out.Items, more...)
	if len(out.Items) > 0 {
		if b, err := json.Marshal(out); err == nil {
			os.WriteFile(file, b, 0o600)
		}
	}
	return out
}

type Repo struct {
	Name  string `json:"name"`
	About string `json:"about"`
	Stars int    `json:"stars"`
	Icon  string `json:"icon"`
	URL   string `json:"url"`
}

// searchGitHub looks for projects. Whether one has an app to install is only known after opening it.
func searchGitHub(words, device string) ([]Repo, error) {
	words = strings.Join(strings.Fields(regexp.MustCompile(`[^\p{L}\p{N} ._-]+`).ReplaceAllString(words, " ")), " ")
	if words == "" || len(words) > 80 {
		return nil, problem("input", "Type a name to look for.")
	}
	var r struct {
		Items []struct {
			Full  string `json:"full_name"`
			About string `json:"description"`
			Stars int    `json:"stargazers_count"`
			URL   string `json:"html_url"`
			Owner struct {
				Icon string `json:"avatar_url"`
			} `json:"owner"`
		} `json:"items"`
	}
	ask := func(q string) error {
		return fetchJSON(githubAPI+"/search/repositories?per_page=15&q="+url.QueryEscape(q), &r)
	}
	kind := map[string]string{"tv": " tvos", "ios": " ios"}[device]
	if err := ask(words + orElse(kind, " ios") + " in:name,description,topics,readme archived:false"); err != nil {
		return nil, err
	}
	if len(r.Items) == 0 {
		if err := ask(words + " in:name,description"); err != nil {
			return nil, err
		}
	}
	out := []Repo{}
	for _, i := range r.Items {
		if repoRe.MatchString(i.URL) {
			out = append(out, Repo{i.Full, i.About, i.Stars, i.Owner.Icon, i.URL})
		}
	}
	return out, nil
}

func faceFile() string { return filepath.Join(home, "me.png") }

// saveFace keeps the picture someone chose for themselves. It never leaves this computer.
func saveFace(r io.Reader) error {
	b, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		return err
	}
	if len(b) == 0 {
		os.Remove(faceFile())
		return nil
	}
	c, _, err := image.DecodeConfig(strings.NewReader(string(b)))
	if err != nil || c.Width > 1024 || c.Height > 1024 {
		return problem("input", "That picture couldn’t be used. Try a different one.")
	}
	return os.WriteFile(faceFile(), b, 0o600)
}

func faceTime() int64 {
	if st, err := os.Stat(faceFile()); err == nil {
		return st.ModTime().UnixMilli()
	}
	return 0
}

func serveFace(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(faceFile())
	if !signedIn(r) || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(b))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(b)
}
