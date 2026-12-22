package main

// Finding apps: a GitHub repo, an AltStore-style source, or a plain .ipa link.
// Axolotl remembers where an app came from, so "Get newest version" works later.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Source struct {
	Kind    string `json:"kind"`  // "github", "source" or "project"
	Where   string `json:"where"` // owner/repo, the source's address, or the project's path
	Pick    string `json:"pick"`  // which file, app or scheme
	Version string `json:"version,omitempty"`
}

type Choice struct {
	Name    string  `json:"name"`
	Detail  string  `json:"detail"`
	Version string  `json:"version"`
	URL     string  `json:"url"`
	Size    int64   `json:"size"`
	TV      bool    `json:"tv"`
	Icon    string  `json:"icon,omitempty"`
	About   string  `json:"about,omitempty"`
	Source  *Source `json:"source,omitempty"`
}

var (
	githubAPI = "https://api.github.com"
	repoRe    = regexp.MustCompile(`^https://(?:www\.)?github\.com/([\w.-]+)/([\w.-]+?)(?:\.git)?(?:/(?:releases|tags|tree|blob)(?:/.*)?)?/?$`)
	digits    = regexp.MustCompile(`[\d.]+`)
	tvName    = regexp.MustCompile(`(?i)tvos|apple[ _-]?tv`)
)

func fetchJSON(link string, into any) error {
	u, err := url.Parse(link)
	if err != nil || !secureURL(u) {
		return problem("link", "Links have to start with https://")
	}
	c := http.Client{Timeout: 25 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || !secureURL(r.URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, err := http.NewRequest("GET", link, nil)
	if err != nil {
		return problem("link", "That link isn’t written correctly.")
	}
	req.Header.Set("User-Agent", "Axolotl")
	req.Header.Set("Accept", "application/json")
	r, err := c.Do(req)
	if err != nil {
		return problem("link", "Couldn’t reach that address. Check the link and the internet connection.")
	}
	defer r.Body.Close()
	switch {
	case r.StatusCode == 404:
		return problem("link", "Nothing was found there. It may be private or misspelled.")
	case r.StatusCode == 403 || r.StatusCode == 429:
		return problem("link", "That site is limiting requests right now. Try again in an hour, or paste the .ipa link itself.")
	case r.StatusCode != 200:
		return problem("link", "That address didn’t answer properly. Try again later.")
	}
	if json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(into) != nil {
		return problem("link", "That link isn’t an app, a GitHub repo or an app source.")
	}
	return nil
}

func find(link string) ([]Choice, error) {
	link = strings.TrimSpace(link)
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || !secureURL(u) {
		return nil, problem("link", "Links have to start with https://")
	}
	if strings.HasSuffix(strings.ToLower(u.Path), ".ipa") {
		return []Choice{{Name: strings.TrimSuffix(fileTitle(u.Path), ".ipa"), URL: link, Detail: u.Host}}, nil
	}
	if m := repoRe.FindStringSubmatch(link); m != nil {
		return findGitHub(m[1] + "/" + m[2])
	}
	return findSource(link)
}

func findGitHub(repo string) ([]Choice, error) {
	var rels []struct {
		Tag    string `json:"tag_name"`
		Draft  bool   `json:"draft"`
		Pre    bool   `json:"prerelease"`
		Assets []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := fetchJSON(githubAPI+"/repos/"+repo+"/releases?per_page=15", &rels); err != nil {
		return nil, err
	}
	for _, pre := range []bool{false, true} { // finished versions first, test versions only if there's nothing else
		for _, r := range rels {
			if r.Draft || r.Pre != pre {
				continue
			}
			out := []Choice{}
			for _, a := range r.Assets {
				if strings.HasSuffix(strings.ToLower(a.Name), ".ipa") {
					out = append(out, Choice{Name: a.Name, Detail: "GitHub: " + repo, Version: r.Tag, URL: a.URL, Size: a.Size, TV: tvName.MatchString(a.Name),
						Source: &Source{"github", repo, a.Name, r.Tag}})
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	return nil, problem("link", "That repo has no .ipa files in its releases, so there’s nothing to install.")
}

// Sources are written by hand, so a number may be text and the other way round. That shouldn't spoil the rest.
type text string
type size int64

func (t *text) UnmarshalJSON(b []byte) error { *t = text(strings.Trim(string(b), `"`)); return nil }
func (n *size) UnmarshalJSON(b []byte) error {
	f, _ := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	*n = size(f)
	return nil
}

func findSource(link string) ([]Choice, error) {
	var s struct {
		Name string `json:"name"`
		Apps []struct {
			Name     string `json:"name"`
			Bundle   string `json:"bundleIdentifier"`
			Icon     string `json:"iconURL"`
			Subtitle string `json:"subtitle"`
			Version  text   `json:"version"`
			URL      string `json:"downloadURL"`
			Size     size   `json:"size"`
			Versions []struct {
				Version text   `json:"version"`
				URL     string `json:"downloadURL"`
				Size    size   `json:"size"`
			} `json:"versions"`
		} `json:"apps"`
	}
	if err := fetchJSON(link, &s); err != nil {
		return nil, err
	}
	out := []Choice{}
	for _, a := range s.Apps {
		if len(a.Versions) > 0 { // newest first, by convention
			a.Version, a.URL, a.Size = a.Versions[0].Version, a.Versions[0].URL, a.Versions[0].Size
		}
		if u, err := url.Parse(a.URL); a.Name == "" || err != nil || !secureURL(u) {
			continue
		}
		if i, err := url.Parse(a.Icon); err != nil || !secureURL(i) {
			a.Icon = ""
		}
		out = append(out, Choice{Icon: a.Icon, About: a.Subtitle, Name: a.Name, Detail: orElse(s.Name, "App source"), Version: string(a.Version), URL: a.URL, Size: int64(a.Size), TV: tvName.MatchString(a.Name),
			Source: &Source{"source", link, orElse(a.Bundle, a.Name), string(a.Version)}})
		if len(out) == 300 {
			break
		}
	}
	if len(out) == 0 {
		return nil, problem("link", "That link isn’t an app, a GitHub repo or an app source.")
	}
	return out, nil
}

// newest looks up the current version of an app that came from a repo or a source.
func newest(s Source) (link, version string, err error) {
	var list []Choice
	if s.Kind == "github" {
		list, err = findGitHub(s.Where)
	} else {
		list, err = findSource(s.Where)
	}
	if err != nil {
		return "", "", err
	}
	plain := func(n string) string { return digits.ReplaceAllString(strings.ToLower(n), "") }
	for _, same := range []func(string) bool{func(n string) bool { return n == s.Pick }, func(n string) bool { return plain(n) == plain(s.Pick) }} {
		for _, c := range list {
			if same(c.Source.Pick) {
				return c.URL, c.Version, nil
			}
		}
	}
	return "", "", problem("link", "The newest version doesn’t include that file any more. Add the app again and choose another.")
}
