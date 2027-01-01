package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportHidesWhoItIsAbout(t *testing.T) {
	setup(t)
	store.edit(func(d *Data) {
		d.AppleID = "sam@icloud.com"
		d.Teams = []Team{{ID: "AB12CD34EF", Name: "Sam Jones"}}
		d.Devices = []*Device{{ID: "00008110-000A1B2C3D4E5F60", Name: "Sam's iPhone", Model: "iPhone15,2"}}
		d.Apps = []*App{{Name: "Yattee", Version: "2.0", Platform: "iOS", LastResult: "failed", ErrorKind: "away", LastError: "Couldn’t find Sam's iPhone."}}
	})
	os.WriteFile(filepath.Join(home, "axolotl.log"), []byte(`2027/01/01 10:00:00 engine failed for sa•••@icloud.com other@x.org
C:\Users\Delano\AppData\x /Users/sam/Library/y 192.168.1.20 aa:bb:cc:dd:ee:ff
team AB12CD34EF QQ11WW22EE device 00008110-000A1B2C3D4E5F60 1b4e28ba2fa111d2883f0016d3cca427 https://a.b/?token=secret Sam Jones
`), 0o600)
	r := helpReport()
	for _, bad := range []string{"icloud", "x.org", "Delano", "/sam", "192.168", "aa:bb", "AB12CD34EF", "QQ11WW22EE", "00008110", "1b4e28", "secret", "Sam"} {
		if strings.Contains(r, bad) {
			t.Errorf("still says %q:\n%s", bad, r)
		}
	}
	if !strings.Contains(r, "Yattee 2.0") || !strings.Contains(r, "iPhone15,2") || !strings.Contains(r, "10:00:00") {
		t.Errorf("says too little:\n%s", r)
	}
}

func TestOpeningAFileAndGoingBack(t *testing.T) {
	setup(t)
	login(t)
	if err := pairingFlow(t); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(t.TempDir(), "One.ipa")
	copyFile(ipa(t, "com.one", "AppleTVOS"), mine, 0o600)
	if openFile("One.ipa") == nil || openFile(filepath.Join(home, "axolotl.json")) == nil {
		t.Fatal("opened something that isn't an app")
	}
	if err := openFile(mine); err != nil || openFile(mine) != nil || len(openedFiles()) != 1 || openedFiles()[0].For != "tvOS" {
		t.Fatal(err, openedFiles())
	}
	if err := takeOpened(openedFiles()[0].ID, "TV-1"); err != nil {
		t.Fatal(err)
	}
	drain()
	if _, err := os.Stat(mine); err != nil || len(openedFiles()) != 0 || len(store.d.Apps) != 1 || !store.d.Apps[0].Installed {
		t.Fatal("not installed, or the person's own file was touched")
	}
	id, first := store.d.Apps[0].ID, store.d.Apps[0].File
	if _, err := addApp(ipa(t, "com.one", "AppleTVOS"), "", "TV-1"); err != nil {
		t.Fatal(err)
	}
	store.edit(func(d *Data) { d.Apps[0].AutoUpdate = true })
	tidy()
	if x, _ := store.app(id); x.Prev != first {
		t.Fatalf("%+v", x)
	}
	if err := goBack(id); err != nil {
		t.Fatal(err)
	}
	drain()
	x, _ := store.app(id)
	if x.File != first || x.Prev == "" || x.AutoUpdate || !x.Installed {
		t.Fatalf("%+v", x)
	}
	removeApp(id)
	if l, _ := os.ReadDir(filepath.Join(home, "apps")); len(l) != 0 {
		t.Fatal("left files behind", len(l))
	}
}
