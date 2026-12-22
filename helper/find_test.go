package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindAndGetNewest(t *testing.T) {
	setup(t)
	login(t)
	pairingFlow(t)
	allowLocalHTTP = true
	defer func() { allowLocalHTTP = false }()
	app, ver := ipa(t, "com.gh", "AppleTVOS"), "1.0"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/a/b/releases":
			fmt.Fprintf(w, `[{"tag_name":"beta","prerelease":true,"assets":[{"name":"Beta.ipa","browser_download_url":"x"}]},{"tag_name":"v%[1]s","assets":[{"name":"note.txt"},{"name":"App-%[1]s-iOS.ipa","browser_download_url":"%[2]s/no"},{"name":"App-%[1]s-tvOS.ipa","size":5,"browser_download_url":"%[2]s/f.ipa"}]}]`, ver, srv.URL)
		case "/f.ipa":
			http.ServeFile(w, r, app)
		case "/src":
			fmt.Fprintf(w, `{"name":"Shop","apps":[{"name":"One","bundleIdentifier":"x.one","size":"5","versions":[{"version":3,"size":3.8e7,"downloadURL":"%s/f.ipa"},{"version":"2","downloadURL":"%s/old.ipa"}]},{"name":"Bad","downloadURL":"http://evil.example/x.ipa"}]}`, srv.URL, srv.URL)
		case "/page":
			w.Write([]byte("<html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	githubAPI = srv.URL
	l, err := find("https://github.com/a/b")
	if err != nil || len(l) != 2 || l[0].TV || !l[1].TV || l[1].Version != "v1.0" {
		t.Fatalf("%+v %v", l, err)
	}
	if l, err := find(srv.URL + "/src"); err != nil || len(l) != 1 || l[0].Version != "3" {
		t.Fatalf("%+v %v", l, err)
	}
	for _, bad := range []string{srv.URL + "/page", srv.URL + "/gone", "http://example.com/a.ipa", "file:///etc/passwd", "hello", "https://github.com/none/none"} {
		if _, err := find(bad); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	askAdd(l[1].URL, "TV-1", l[1].Source)
	drain()
	id := store.d.Apps[0].ID
	ver = "2.0" // the file's name changes with the version
	regenerate(id, opts{Redownload: true})
	if x, _ := store.app(id); x.LastResult != "ok" || x.Origin == nil || x.Origin.Version != "v2.0" {
		t.Fatalf("%+v %+v", x, x.Origin)
	}
	askAdd(srv.URL+"/no", "TV-1", nil)
	drain()
	if store.d.AddError == "" {
		t.Fatal("a failed add said nothing")
	}
}

func TestXcodeProject(t *testing.T) {
	setup(t)
	login(t)
	pairingFlow(t)
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "Mine.xcodeproj"), 0o755)
	xcodebuild = filepath.Join(dir, "xcodebuild")
	os.WriteFile(xcodebuild, []byte(`#!/bin/bash
[[ "$*" == *-list* ]] && { echo 'note: hi'; echo '{"project":{"schemes":["My TV"]}}'; exit; }
[[ "$*" == *CODE_SIGNING_ALLOWED=NO* && "$*" == *appletvos* ]] || exit 9
while [ $# -gt 0 ]; do [ "$1" = -derivedDataPath ] && d="$2"; [ "$1" = -scheme ] && s="$2"; shift; done
[ "$s" = Broken ] && { echo "/a/b.swift:3:1: error: cannot find 'x' in scope"; exit 65; }
a="$d/Build/Products/Release-appletvos/Mine.app"; mkdir -p "$a"; echo bin > "$a/Mine"; chmod +x "$a/Mine"
echo '<plist><dict><key>CFBundleName</key><string>Mine</string><key>CFBundleIdentifier</key><string>me.mine</string><key>DTPlatformName</key><string>appletvos</string></dict></plist>' > "$a/Info.plist"
`), 0o755)
	p, s, err := openProject(dir)
	if err != nil || len(s) != 1 || s[0] != "My TV" {
		t.Fatalf("%v %v %v", p, s, err)
	}
	if err := askProject(Source{"project", p, "My TV", ""}, "TV-1"); err != nil {
		t.Fatal(err)
	}
	drain()
	x := *store.d.Apps[0]
	if x.Name != "Mine" || x.LastResult != "ok" || x.Origin == nil {
		t.Fatalf("%+v", x)
	}
	regenerate(x.ID, opts{Redownload: true})
	if y, _ := store.app(x.ID); y.LastResult != "ok" || y.File == x.File {
		t.Fatalf("%+v", y)
	}
	askProject(Source{"project", p, "Broken", ""}, "TV-1")
	drain()
	if !strings.Contains(store.d.AddError, "cannot find 'x'") {
		t.Fatal(store.d.AddError)
	}
	if _, err := buildProject(Source{"project", p, "-exportArchive", ""}, "tvOS", filepath.Join(dir, "o")); err == nil {
		t.Fatal("an option was accepted as a scheme")
	}
	if l, _ := filepath.Glob(filepath.Join(home, "build-*")); len(l) > 0 {
		t.Fatal("build leftovers")
	}
}

func TestBuiltInServer(t *testing.T) {
	setup(t)
	defer func() { builtInServer = "" }()
	store.edit(func(d *Data) { d.SignInOwn = "" })
	for s, want := range map[string]string{"": "", "https://ani.sidestore.io": "", "https://mine.example/": "https://mine.example"} {
		if builtInServer = s; store.d.signInServer() != want {
			t.Errorf("%q gives %q", s, store.d.signInServer())
		}
	}
}
