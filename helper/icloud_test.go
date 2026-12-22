package main

import (
	"archive/zip"
	"os"
	"strings"
	"testing"
)

func iCloudIPA(t *testing.T, lead int) string {
	f := newFile()
	o, _ := os.Create(f)
	z := zip.NewWriter(o)
	w, _ := z.Create("Payload/A.app/Info.plist")
	w.Write([]byte(`<?xml version="1.0"?><!DOCTYPE plist><plist version="1.0"><dict><key>CFBundleName</key><string>Cloudy</string><key>CFBundleExecutable</key><string>Cloudy</string><key>CFBundleIdentifier</key><string>com.cloudy</string><key>CFBundleSupportedPlatforms</key><array><string>AppleTVOS</string></array></dict></plist>`))
	w, _ = z.Create("Payload/A.app/Cloudy")
	w.Write([]byte(strings.Repeat("x", lead) + `<key>com.apple.developer.icloud-container-identifiers</key>` + strings.Repeat("y", 3<<20)))
	z.Close()
	o.Close()
	return f
}

func TestICloudIsSeenAnywhereInTheProgram(t *testing.T) {
	setup(t)
	for _, lead := range []int{0, 1<<20 - 70, 1<<20 - 30, 1<<20 - 1, 1 << 20, 2<<20 - 80, 2<<20 - 100} {
		if i, err := readIPA(iCloudIPA(t, lead)); err != nil || !i.ICloud {
			t.Fatalf("missed it %d bytes in: %v", lead, err)
		}
	}
	if i, err := readIPA(ipa(t, "com.plain", "AppleTVOS")); err != nil || i.ICloud {
		t.Fatal("a plain app was taken for one that needs iCloud")
	}
}

func TestICloudAppAsksFirst(t *testing.T) {
	setup(t)
	store.edit(func(d *Data) {
		d.Devices = append(d.Devices, &Device{ID: "tagTV1", Name: "Living Room", Platform: "tvOS", Wireless: true})
	})
	a, err := addApp(iCloudIPA(t, 5), "", "auto")
	if err != nil {
		t.Fatal(err)
	}
	regenerate(a.ID, opts{})
	x, _ := store.app(a.ID)
	if x.ErrorKind != "icloud" || calls("sign") != 0 || len(store.d.NewIDs) != 0 {
		t.Fatalf("it should ask before using up an app: %q, %d calls", x.ErrorKind, calls("sign"))
	}
	regenerate(a.ID, opts{Anyway: true})
	if x, _ = store.app(a.ID); x.ErrorKind == "icloud" {
		t.Fatal("it was told to install anyway")
	}
	store.edit(func(d *Data) { d.Paid = true })
	regenerate(a.ID, opts{})
	if x, _ = store.app(a.ID); x.ErrorKind == "icloud" {
		t.Fatal("a paid account has iCloud")
	}
}

func TestDownloadProgress(t *testing.T) {
	var m meter
	m.start(781548550)
	m.Write(make([]byte, 78154855))
	if s := m.String(); s != "10% of 781 MB" {
		t.Fatal(s)
	}
	m.start(-1)
	m.Write(make([]byte, 9))
	if m.String() != "" {
		t.Fatal("no size, no percentage")
	}
}
