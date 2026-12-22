package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestShelfPicksTheRightFileForEachDevice(t *testing.T) {
	setup(t)
	files := map[string]string{ // real file names, as published
		"Provenance-Emu/Provenance": "Provenance-3.3.0-iOS.ipa Provenance-3.3.0-tvOS.ipa", "streamyfin/streamyfin": "streamyfin-ios-tv.ipa streamyfin-ios.ipa",
		"Manic-EMU/ManicEMU": "ManicEMU.v2.1.0.SideloadJIT.WithWatchOS.ipa ManicEMU.v2.1.0.SideloadJIT.ipa ManicEMUTV.v2.1.0.SideloadJIT.ipa",
		"yattee/yattee":      "Yattee-2.0.0-iOS.ipa Yattee-2.0.0-tvOS.ipa", "utmapp/UTM": "UTM-HV.ipa UTM-SE-visionOS.ipa UTM-SE.ipa UTM.ipa", "XITRIX/iTorrent": "iTorrent.ipa", "zydeco/minivmac4ios": "minivmac4ios-2.6.ipa"}
	var asked atomic.Int32
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/search") {
			w.Write([]byte(`{"items":[{"full_name":"a/b","description":null,"stargazers_count":5,"html_url":"https://github.com/a/b","owner":{"avatar_url":"https://x/y.png"}}]}`))
			return
		}
		asked.Add(1)
		f := files[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/"), "/releases")]
		if f == "" || down.Load() {
			http.NotFound(w, r)
			return
		}
		var l []string
		for _, n := range strings.Fields(f) {
			l = append(l, `{"name":"`+n+`","browser_download_url":"https://github.com/x/`+n+`"}`)
		}
		w.Write([]byte(`[{"tag_name":"v1","assets":[` + strings.Join(l, ",") + `]}]`))
	}))
	defer srv.Close()
	was, local, alt := githubAPI, allowLocalHTTP, altStore
	githubAPI, allowLocalHTTP, altStore = srv.URL, true, srv.URL+"/alt"
	defer func() { githubAPI, allowLocalHTTP, altStore = was, local, alt }()
	s := discover(false)
	want := map[string][2]string{"Manic EMU": {"ManicEMUTV.v2.1.0.SideloadJIT.ipa", "ManicEMU.v2.1.0.SideloadJIT.ipa"},
		"Streamyfin": {"streamyfin-ios-tv.ipa", "streamyfin-ios.ipa"}, "Yattee": {"Yattee-2.0.0-tvOS.ipa", "Yattee-2.0.0-iOS.ipa"}, "UTM SE": {"", "UTM-SE.ipa"}, "iTorrent": {"", "iTorrent.ipa"}, "Mini vMac": {"", "minivmac4ios-2.6.ipa"}}
	n := 0
	for _, i := range s.Items {
		pick := func(c *Choice) string {
			if c == nil {
				return ""
			}
			return c.Source.Pick
		}
		if w, ok := want[i.Name]; ok {
			if n++; pick(i.TV) != w[0] || pick(i.IOS) != w[1] {
				t.Errorf("%s: %q %q", i.Name, pick(i.TV), pick(i.IOS))
			}
		}
	}
	if n != 6 || s.Missed != 0 {
		t.Fatal(n, s.Missed)
	}
	was2 := asked.Load()
	discover(false)
	if asked.Load() != was2 {
		t.Fatal("asked again too soon")
	}
	down.Store(true)
	if s = discover(true); s.Missed != 6 || len(s.Items) < 6 {
		t.Fatal("forgot the shelf when the pages were down")
	}
	if r, err := searchGitHub("vortx & x:y", "tv"); err != nil || len(r) != 1 {
		t.Fatal(r, err)
	}
	if saveFace(strings.NewReader("not a picture")) == nil {
		t.Fatal("kept something that isn't a picture")
	}
}
