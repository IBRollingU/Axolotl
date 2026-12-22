package main

// Your own Xcode projects (Mac only). Xcode just compiles; Axolotl does the signing, so Xcode doesn't
// need an Apple ID.

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	xcodebuild = "/usr/bin/xcodebuild"
	schemeRe   = regexp.MustCompile(`^[^-\x00-\x1f][^\x00-\x1f]{0,120}$`)
)

func xcode(limit time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	b, err := exec.CommandContext(ctx, xcodebuild, args...).CombinedOutput()
	return string(b), err
}

// openProject accepts a project, a workspace or the folder around one.
func openProject(p string) (string, []string, error) {
	if !strings.HasSuffix(p, ".xcodeproj") && !strings.HasSuffix(p, ".xcworkspace") {
		found := ""
		for _, ext := range []string{"*.xcodeproj", "*.xcworkspace"} { // a workspace wins: it knows about the project
			if l, _ := filepath.Glob(filepath.Join(p, ext)); len(l) > 0 {
				found = l[0]
			}
		}
		if found == "" {
			return "", nil, problem("project", "There’s no Xcode project in that folder.")
		}
		p = found
	}
	if !filepath.IsAbs(p) {
		return "", nil, problem("project", "Choose the project again.")
	}
	out, err := xcode(3*time.Minute, projectFlag(p), p, "-list", "-json")
	i := strings.Index(out, "{")
	var l struct{ Project, Workspace struct{ Schemes []string } }
	if err != nil || i < 0 || json.NewDecoder(strings.NewReader(out[i:])).Decode(&l) != nil {
		return "", nil, problem("project", "Xcode couldn’t open that project. Install Xcode from the App Store, open it once, then try again.")
	}
	s := append(l.Project.Schemes, l.Workspace.Schemes...)
	if len(s) == 0 {
		return "", nil, problem("project", "That project has no schemes. Open it in Xcode once, then try again.")
	}
	return p, s, nil
}

func projectFlag(p string) string {
	if strings.HasSuffix(p, ".xcworkspace") {
		return "-workspace"
	}
	return "-project"
}

func buildProject(s Source, platform, dest string) (string, error) {
	if !schemeRe.MatchString(s.Pick) || !filepath.IsAbs(s.Where) {
		return "", problem("project", "Choose the project again.")
	}
	work, err := os.MkdirTemp(home, "build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	sdk, target := "iphoneos", "generic/platform=iOS"
	if platform == "tvOS" {
		sdk, target = "appletvos", "generic/platform=tvOS"
	}
	out, err := xcode(40*time.Minute, projectFlag(s.Where), s.Where, "-scheme", s.Pick, "-configuration", "Release", "-sdk", sdk, "-destination", target,
		"-derivedDataPath", work, "CODE_SIGNING_ALLOWED=NO", "CODE_SIGNING_REQUIRED=NO", "CODE_SIGN_IDENTITY=", "build")
	if err != nil {
		msg := "Xcode couldn’t build this project."
		for _, l := range strings.Split(out, "\n") {
			if i := strings.Index(l, "error: "); i >= 0 {
				msg += " " + tail(l[i+7:], 200)
				break
			}
		}
		return out, problem("project", msg)
	}
	apps, _ := filepath.Glob(filepath.Join(work, "Build", "Products", "Release-"+sdk, "*.app"))
	if len(apps) != 1 {
		return out, problem("project", "That scheme didn’t make exactly one app. Choose the scheme for the app itself.")
	}
	return out, packApp(apps[0], dest)
}

func packApp(app, dest string) error {
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	err = filepath.WalkDir(app, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		st, err := os.Stat(p) // follows links, so what they point to is packed
		if err != nil || st.IsDir() {
			return err
		}
		rel, err := filepath.Rel(filepath.Dir(app), p)
		if err != nil {
			return err
		}
		h, err := zip.FileInfoHeader(st)
		if err != nil {
			return err
		}
		h.Name, h.Method = "Payload/"+filepath.ToSlash(rel), zip.Deflate
		w, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		i, err := os.Open(p)
		if err != nil {
			return err
		}
		defer i.Close()
		_, err = io.Copy(w, i)
		return err
	})
	if e := z.Close(); err == nil {
		err = e
	}
	return err
}

func askProject(s Source, device string) error {
	dev, ok := Device{}, false
	store.read(func(d *Data) {
		if v := d.device(device); v != nil {
			dev, ok = *v, true
		}
	})
	if !ok {
		return problem("device", "Choose a device first.")
	}
	enqueue("add "+s.Where+" "+s.Pick+" "+device, func() {
		f := newFile()
		_, err := buildProject(s, dev.Platform, f)
		var a *App
		if err == nil {
			a, err = addApp(f, "", device)
		} else {
			os.Remove(f)
		}
		if err != nil {
			failedAdd(s.Pick, err)
			return
		}
		setOrigin(a.ID, &s)
		regenerate(a.ID, opts{})
	})
	return nil
}
