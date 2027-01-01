package main

// Apps opened from outside the window: a double-click on an .ipa file, or "Open with Axolotl".

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Opened struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	For  string `json:"for"` // tvOS or iOS
	path string
}

var opened struct {
	sync.Mutex
	list []Opened
}

// openFile puts a file in front of the person. Nothing is installed until they've said where.
func openFile(path string) error {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".ipa") {
		return problem("file", "That isn’t an .ipa file.")
	}
	info, err := readIPA(path)
	if err != nil {
		return err
	}
	opened.Lock()
	defer opened.Unlock()
	for _, o := range opened.list {
		if o.path == path {
			return nil
		}
	}
	if len(opened.list) < 20 {
		opened.list = append(opened.list, Opened{randomHex(6), info.Name, info.Platform, path})
	}
	return nil
}

func openedFiles() []Opened {
	opened.Lock()
	defer opened.Unlock()
	return append([]Opened{}, opened.list...)
}

// takeOpened installs an opened file on the chosen devices, or drops it when there are none.
func takeOpened(id, devices string) error {
	opened.Lock()
	var o *Opened
	for i := range opened.list {
		if opened.list[i].ID == id {
			x := opened.list[i]
			o = &x
			opened.list = append(opened.list[:i], opened.list[i+1:]...)
			break
		}
	}
	opened.Unlock()
	if o == nil || devices == "" {
		return nil
	}
	for _, dev := range strings.Split(devices, ",") {
		f := newFile() // the person's own file stays where it is
		if err := copyFile(o.path, f, 0o600); err != nil {
			return problem("file", "That file couldn’t be copied. Check it’s still there and that there’s enough space.")
		}
		a, err := addApp(f, "", dev)
		if err != nil {
			return err
		}
		askFor(a.ID, opts{})
	}
	return nil
}

// fileAsked is the .ipa this copy of Axolotl was started with, if any.
func fileAsked(args []string) string {
	if len(args) != 1 || !strings.EqualFold(filepath.Ext(args[0]), ".ipa") {
		return ""
	}
	p, err := filepath.Abs(args[0])
	if err != nil {
		return ""
	}
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}
