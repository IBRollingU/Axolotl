package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type App struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Bundle      string    `json:"bundle"`
	Version     string    `json:"version"`
	Build       string    `json:"build"`
	Platform    string    `json:"platform"` // tvOS or iOS
	DeviceID    string    `json:"deviceId"`
	Device      string    `json:"device"`
	SourceURL   string    `json:"sourceUrl,omitempty"`
	Origin      *Source   `json:"origin,omitempty"`
	File        string    `json:"file"`
	Prev        string    `json:"prev,omitempty"` // the file before this one, in case the new version is worse
	PrevVersion string    `json:"prevVersion,omitempty"`
	Extensions  int       `json:"extensions"`
	Added       time.Time `json:"added"`
	Installed   bool      `json:"installed"` // this exact file is on the device
	LastTry     time.Time `json:"lastTry"`
	LastSuccess time.Time `json:"lastSuccess"`
	Expires     time.Time `json:"expires"`
	LastResult  string    `json:"lastResult"`
	LastError   string    `json:"lastError"`
	ErrorKind   string    `json:"errorKind"`
	ICloud      bool      `json:"icloud,omitempty"`   // asks for iCloud, so it may not open with a free Apple ID
	ICloudOK    bool      `json:"icloudOk,omitempty"` // the person said to install it anyway
	Log         string    `json:"log"`
	Fails       int       `json:"fails"`
	AutoOff     bool      `json:"autoOff"`
	Team        string    `json:"team,omitempty"`    // the Apple team it was last signed for
	Moving      bool      `json:"moving,omitempty"`  // waiting to be installed again for another team
	OldCopy     bool      `json:"oldCopy,omitempty"` // the copy from the team before may still be on the device
	NewVersion  string    `json:"newVersion,omitempty"`
	AutoUpdate  bool      `json:"autoUpdate,omitempty"`
	Asks        []string  `json:"asks,omitempty"` // what the app may ask for: camera, contacts…
	IconURL     string    `json:"iconUrl,omitempty"`
	Warned      time.Time `json:"warned"`
	Running     bool      `json:"-"`
	Step        string    `json:"-"`
}

type Device struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Model    string    `json:"model"`
	Platform string    `json:"platform"`
	Wireless bool      `json:"wireless"` // an Apple TV reached over the network; otherwise a cable
	OnWifi   bool      `json:"onWifi"`   // an iPhone or iPad seen without its cable
	LastSeen time.Time `json:"lastSeen"`
	ip       string
	port     int
}

type Data struct {
	Server       string               `json:"server,omitempty"` // the Axolotl website
	Token        string               `json:"token,omitempty"`
	User         string               `json:"user,omitempty"`
	SignInOwn    string               `json:"signInOwn,omitempty"`  // sign-in server typed in here
	SignInSite   string               `json:"signInSite,omitempty"` // sign-in server the website named
	AppleID      string               `json:"appleId,omitempty"`
	IDHere       bool                 `json:"idHere,omitempty"` // this computer makes its own ID, no server
	IDKind       string               `json:"idKind,omitempty"` // which of Apple's code made it
	Theme        string               `json:"theme,omitempty"`
	Slim         bool                 `json:"slim,omitempty"`       // the sidebar shows only its icons
	Grid         bool                 `json:"grid,omitempty"`       // apps as icons, not rows
	NoIntro      bool                 `json:"noIntro,omitempty"`    // no opening animation
	Still        bool                 `json:"still,omitempty"`      // no moving background
	Icons        int                  `json:"icons,omitempty"`      // 1 once missedIcons has run
	Simple       string               `json:"simple,omitempty"`     // simple graphics: "" decides by itself, "on" or "off"
	News         string               `json:"news,omitempty"`       // the newest version whose news was shown
	PhoneTip     bool                 `json:"phoneTip,omitempty"`   // knows about Developer Mode
	Background   bool                 `json:"background,omitempty"` // starts at login and stays when the window closes
	Paid         bool                 `json:"paid,omitempty"`
	Team         string               `json:"team,omitempty"` // the Apple team apps are signed for
	Teams        []Team               `json:"teams,omitempty"`
	TeamsAt      time.Time            `json:"teamsAt"`
	TeamWatch    time.Time            `json:"teamWatch"`          // until then, look whether a paid account is ready
	NoRemote     map[string]bool      `json:"noRemote,omitempty"` // regenerate / add / remove switched off for the website
	Apps         []*App               `json:"apps"`
	Devices      []*Device            `json:"devices"`
	NewIDs       map[string]time.Time `json:"newIds"` // app identifiers registered with Apple, and when
	Library      []Saved              `json:"library,omitempty"`
	LookedAt     time.Time            `json:"lookedAt"`
	Guard        Guard                `json:"guard"`
	PrefsDirty   bool                 `json:"prefsDirty,omitempty"`
	Events       []string             `json:"events,omitempty"` // still to be told to the website
	AddError     string               `json:"-"`                // why the last thing couldn't be added
	LastCheckin  time.Time            `json:"-"`
	CheckinError string               `json:"-"`
}

// Saved is a GitHub repo or app source the person keeps in their library.
type Saved struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type Store struct {
	mu   sync.Mutex
	d    Data
	path string
}

var (
	home  string // where Axolotl keeps its files
	store *Store
)

func openStore(dir string) (*Store, error) {
	for _, sub := range []string{"", "apps", "tmp", "engine"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	s := &Store{path: filepath.Join(dir, "axolotl.json")}
	b, err := os.ReadFile(s.path)
	if err == nil {
		if err = json.Unmarshal(b, &s.d); err != nil { // keep the damaged file rather than overwrite it
			os.Rename(s.path, s.path+".damaged-"+time.Now().Format("20060102-150405"))
			s.d = Data{}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if s.d.NewIDs == nil {
		s.d.NewIDs = map[string]time.Time{}
	}
	if s.d.NoRemote == nil {
		s.d.NoRemote = map[string]bool{}
	}
	return s, nil
}

// edit changes the saved data. Everything goes through here, so two jobs can't overwrite each other.
func (s *Store) edit(f func(d *Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.d)
	b, _ := json.MarshalIndent(&s.d, "", " ")
	tmp := s.path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("couldn't save: %v", err)
		return
	}
	if err := os.Rename(tmp, s.path); err != nil {
		log.Printf("couldn't save: %v", err)
	}
}

func (s *Store) read(f func(d *Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.d)
}

// app returns a copy of one app.
func (s *Store) app(id string) (a App, ok bool) {
	s.read(func(d *Data) {
		if p := d.app(id); p != nil {
			a, ok = *p, true
		}
	})
	return
}

func (d *Data) app(id string) *App {
	for _, a := range d.Apps {
		if a.ID == id {
			return a
		}
	}
	return nil
}

func (d *Data) device(id string) *Device {
	for _, v := range d.Devices {
		if v.ID == id {
			return v
		}
	}
	return nil
}

func (s *Store) event(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	log.Print(msg)
	s.edit(func(d *Data) {
		d.Events = append(d.Events, msg)
		if len(d.Events) > 50 {
			d.Events = d.Events[len(d.Events)-50:]
		}
	})
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func maskEmail(e string) string {
	name, host, ok := strings.Cut(e, "@")
	if !ok || name == "" {
		return e
	}
	r := []rune(name)
	if len(r) <= 2 {
		return string(r[:1]) + "•@" + host
	}
	return string(r[:2]) + strings.Repeat("•", min(len(r)-2, 6)) + "@" + host
}
