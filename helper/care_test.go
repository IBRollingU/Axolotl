package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWarnings(t *testing.T) {
	setup(t)
	now := time.Now()
	store.edit(func(d *Data) {
		d.AppleID = "me@example.com"
		d.Devices = []*Device{{ID: "off", Name: "TV", LastSeen: now.Add(-time.Hour)}, {ID: "on", Name: "Phone", LastSeen: now}}
		d.Apps = []*App{{ID: "1", Name: "Soon", DeviceID: "off", Device: "TV", Expires: now.Add(5 * time.Hour)}, {ID: "2", Name: "Fine", DeviceID: "off", Expires: now.Add(50 * time.Hour)},
			{ID: "3", Name: "Handled", DeviceID: "on", Expires: now.Add(5 * time.Hour)}}
	})
	warnings(now)
	warnings(now.Add(10 * time.Minute))
	a, _ := store.app("1")
	b, _ := store.app("2")
	c, _ := store.app("3")
	if !a.Warned.Equal(now) || !b.Warned.IsZero() || !c.Warned.IsZero() {
		t.Fatalf("%v %v %v", a.Warned, b.Warned, c.Warned)
	}
}

func TestNewer(t *testing.T) {
	for p, want := range map[[2]string]bool{{"1.0.1", "1.0.0"}: true, {"1.0.10", "1.0.9"}: true, {"1.0.0", "1.0.0"}: false, {"1.0.0", "1.1"}: false, {"2", "1.9.9"}: true, {"junk", "1.0.0"}: false} {
		if newer(p[0], p[1]) != want {
			t.Errorf("%v", p)
		}
	}
}

func TestAxolotlUpdate(t *testing.T) {
	setup(t)
	allowLocalHTTP = true
	old := version
	version, updateRepo = "1.0.0", "a/b"
	defer func() { allowLocalHTTP, version, updateRepo = false, old, "" }()
	file, tag, private := []byte("new program"), "helper-v1.0.0", true
	var srv *httptest.Server
	sum := sha256.Sum256(file)
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/f" {
			w.Write(file)
		} else if private {
			http.NotFound(w, r)
		} else {
			fmt.Fprintf(w, `{"tag_name":"%s","assets":[{"name":"%s","browser_download_url":"%s/f","digest":"sha256:%s"}]}`, tag, updateFile, srv.URL, hex.EncodeToString(sum[:]))
		}
	}))
	defer srv.Close()
	githubAPI = srv.URL
	if lookForAxolotl(true); update.Version != "" || !strings.Contains(update.Note, "private") {
		t.Fatalf("%+v", update.Update)
	}
	private = false
	if lookForAxolotl(true); update.Note != "Axolotl is up to date." {
		t.Fatalf("%+v", update.Update)
	}
	tag = "helper-v1.2.0"
	lookForAxolotl(true)
	if getUpdate(); update.Version != "1.2.0" || update.Stage != "ready" {
		t.Fatalf("%+v", update.Update)
	}
	file = []byte("something else") // not what GitHub listed
	lookForAxolotl(true)
	if getUpdate(); update.Stage != "failed" {
		t.Fatal("a file that doesn't match was accepted")
	}
}

func TestCheckUp(t *testing.T) {
	setup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	onlineTest = srv.URL
	n := calls("account")
	bad := ""
	for _, c := range checkUp() {
		if !c.OK {
			bad += c.Name + ","
			if c.Say == "" {
				t.Error("no explanation for " + c.Name)
			}
		}
	}
	if bad != "Apple ID," || calls("account") != n {
		t.Fatal(bad)
	}
}

func cgbi(w, h int) []byte { // the way Xcode writes icons: blue first, no zlib header
	var raw bytes.Buffer
	for y := 0; y < h; y++ {
		raw.WriteByte(1)
		for x := 0; x < w; x++ {
			if x == 0 {
				raw.Write([]byte{10, 20, 100, 128})
			} else {
				raw.Write([]byte{0, 0, 0, 0})
			}
		}
	}
	var z bytes.Buffer
	f, _ := flate.NewWriter(&z, 9)
	f.Write(raw.Bytes())
	f.Close()
	out := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(k string, d []byte) {
		out = binary.BigEndian.AppendUint32(out, uint32(len(d)))
		out = append(append(append(out, k...), d...), 0, 0, 0, 0)
	}
	chunk("CgBI", []byte{0x50, 0, 0x20, 2})
	hd := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(w)), uint32(h))
	chunk("IHDR", append(hd, 8, 6, 0, 0, 0))
	chunk("IDAT", z.Bytes())
	chunk("IEND", nil)
	return out
}

func TestIcons(t *testing.T) {
	setup(t)
	b := cgbi(12, 12)
	m, err := decodeIcon(b)
	if err != nil || m.At(5, 5) != (color.NRGBA{199, 39, 19, 128}) {
		t.Fatalf("%v %v", m, err)
	}
	for i := range b {
		c := append([]byte{}, b...)
		c[i] ^= 0xff
		decodeIcon(c)
		decodeIcon(b[:i])
	}
	f := home + "/i.ipa"
	o, _ := os.Create(f)
	z := zip.NewWriter(o)
	w, _ := z.Create("Payload/A.app/AppIcon60x60@2x.png")
	w.Write(b)
	z.Close()
	o.Close()
	saveIcon("x", f)
	if _, err := os.Stat(iconFile("x")); err != nil {
		t.Fatal(err)
	}
}

func TestAppUpdatesAreNoticed(t *testing.T) {
	setup(t)
	allowLocalHTTP = true
	defer func() { allowLocalHTTP = false }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v2","assets":[{"name":"A.ipa","browser_download_url":"http://127.0.0.1/x"}]}]`)
	}))
	defer srv.Close()
	githubAPI = srv.URL
	store.edit(func(d *Data) {
		d.Apps = []*App{{ID: "1", Installed: true, Origin: &Source{"github", "a/b", "A.ipa", "v1"}}, {ID: "2", Installed: true, AutoUpdate: true, Origin: &Source{"github", "a/b", "A.ipa", "v1"}},
			{ID: "3", Installed: true, AutoUpdate: true, Origin: &Source{"github", "a/b", "A.ipa", "v2"}}}
	})
	lookForUpdates()
	_, w := working()
	if store.d.Apps[0].NewVersion != "v2" || store.d.Apps[2].NewVersion != "" || len(w) != 1 || !strings.Contains(w[0], "app 2") {
		t.Fatalf("%v", w)
	}
}

func TestIconComesApartForTheOpeningAnimation(t *testing.T) {
	icon, _ := ui.ReadFile("ui/icon.svg")
	ring, axo := iconParts(icon)
	for _, b := range [][]byte{ring, axo} {
		if d := xml.NewDecoder(bytes.NewReader(b)); true {
			for {
				if _, err := d.Token(); err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if bytes.Contains(ring, []byte("url(#skin)\"")) || bytes.Contains(axo, []byte("url(#ring)\"")) {
		t.Fatal("the parts are mixed up")
	}
}
