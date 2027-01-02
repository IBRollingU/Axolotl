package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	renewBefore = 3 * 24 * time.Hour
	maxIPA      = 4 << 30
)

type ipaInfo struct {
	Name, Bundle, Version, Build, Platform string
	Extensions                             int
	Asks                                   []string
	ICloud                                 bool // asks for iCloud, which Apple only gives to paid accounts
}

var usage = []struct{ key, name string }{{"NSCameraUsageDescription", "Camera"}, {"NSMicrophoneUsageDescription", "Microphone"}, {"NSLocationWhenInUseUsageDescription", "Location"},
	{"NSLocationAlwaysAndWhenInUseUsageDescription", "Location"}, {"NSContactsUsageDescription", "Contacts"}, {"NSPhotoLibraryUsageDescription", "Photos"}, {"NSCalendarsUsageDescription", "Calendar"},
	{"NSCalendarsFullAccessUsageDescription", "Calendar"}, {"NSBluetoothAlwaysUsageDescription", "Bluetooth"}, {"NSLocalNetworkUsageDescription", "Local network"}, {"NSHealthShareUsageDescription", "Health"}, {"NSUserTrackingUsageDescription", "Tracking across other apps"}}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

var mainPlist = regexp.MustCompile(`^Payload/[^/]+\.app/Info\.plist$`)
var extPlist = regexp.MustCompile(`^Payload/[^/]+\.app/(PlugIns|Extensions)/[^/]+\.appex/Info\.plist$`)

func readIPA(file string) (*ipaInfo, error) {
	bad := problem("file", "That isn’t a working app file (.ipa).")
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, bad
	}
	defer z.Close()
	var info *ipaInfo
	exts, program := 0, ""
	for _, f := range z.File {
		if extPlist.MatchString(f.Name) {
			exts++
		}
		if info != nil || !mainPlist.MatchString(f.Name) || f.UncompressedSize64 > 8<<20 {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, bad
		}
		b, err := io.ReadAll(io.LimitReader(r, 8<<20))
		r.Close()
		if err != nil {
			return nil, bad
		}
		m, err := parsePlist(b)
		if err != nil {
			return nil, bad
		}
		info = &ipaInfo{Name: pstr(m, "CFBundleDisplayName", "CFBundleName", "CFBundleExecutable"), Bundle: pstr(m, "CFBundleIdentifier"),
			Version: pstr(m, "CFBundleShortVersionString"), Build: pstr(m, "CFBundleVersion")}
		for _, u := range usage {
			if pstr(m, u.key) != "" && !contains(info.Asks, u.name) {
				info.Asks = append(info.Asks, u.name)
			}
		}
		program = strings.TrimSuffix(f.Name, "Info.plist") + pstr(m, "CFBundleExecutable")
		plats := strings.ToLower(pstr(m, "DTPlatformName"))
		if l, ok := m["CFBundleSupportedPlatforms"].([]any); ok {
			plats += strings.ToLower(fmt.Sprint(l...))
		}
		info.Platform = "iOS"
		if strings.Contains(plats, "simulator") {
			return nil, problem("file", "This app was built for a simulator, so it can’t run on a real device.")
		}
		if strings.Contains(plats, "tv") {
			info.Platform = "tvOS"
		}
	}
	if info == nil || info.Bundle == "" {
		return nil, bad
	}
	info.Name, info.Extensions = orElse(info.Name, "App"), exts
	info.ICloud = wantsICloud(z, program)
	return info, nil
}

// wantsICloud looks for the iCloud permission in what the app was signed with. Apple doesn't give it to free
// accounts, so it's left out when signing, and many apps that count on it stop the moment they're opened.
func wantsICloud(z *zip.ReadCloser, program string) bool {
	for _, f := range z.File {
		if f.Name != program || f.UncompressedSize64 > 1<<30 {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return false
		}
		defer r.Close()
		mark, buf, kept := []byte("<key>com.apple.developer.icloud-container-identifiers</key>"), make([]byte, 1<<20), 0
		for {
			n, err := io.ReadFull(r, buf[kept:])
			got := buf[:kept+n]
			if bytes.Contains(got, mark) {
				return true
			}
			if err != nil {
				return false
			}
			kept = copy(buf, got[len(got)-len(mark):])
		}
	}
	return false
}

func secureURL(u *url.URL) bool {
	h := u.Hostname()
	return u.Scheme == "https" || (u.Scheme == "http" && allowLocalHTTP && h == "127.0.0.1")
}

var allowLocalHTTP = false // only the tests turn this on

// fetching is how far the download is, for the window to show.
var fetching meter

type meter struct {
	sync.Mutex
	done, all int64
}

func (m *meter) start(all int64) { m.Lock(); m.done, m.all = 0, all; m.Unlock() }

func (m *meter) Write(b []byte) (int, error) {
	m.Lock()
	m.done += int64(len(b))
	m.Unlock()
	return len(b), nil
}

func (m *meter) String() string {
	m.Lock()
	defer m.Unlock()
	if m.all < 5<<20 || m.done == 0 {
		return ""
	}
	return fmt.Sprintf("%d%% of %d MB", m.done*100/m.all, m.all/1e6)
}

func download(link, dest string) error {
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || !secureURL(u) {
		return problem("link", "App links must start with https://")
	}
	c := &http.Client{Timeout: 45 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 8 || !secureURL(r.URL) {
			return errors.New("that link leads somewhere that isn’t secure")
		}
		return nil
	}}
	r, err := c.Get(link)
	if err != nil {
		return problem("link", "Couldn’t download the app. Check the link and the internet connection.")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return problem("link", fmt.Sprintf("Couldn’t download the app. The link answered with error %d.", r.StatusCode))
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	fetching.start(r.ContentLength)
	n, err := io.Copy(io.MultiWriter(f, &fetching), io.LimitReader(r.Body, maxIPA+1))
	fetching.start(0)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return problem("link", "The download was interrupted. Try again.")
	}
	if n > maxIPA {
		return problem("link", "That file is too big to be an app.")
	}
	return nil
}

// addApp takes a downloaded or chosen .ipa and lists it. It checks everything it can before Apple is involved.
func addApp(file, source, want string) (*App, error) {
	info, err := readIPA(file)
	if err != nil {
		os.Remove(file)
		return nil, err
	}
	kind := map[string]string{"tvOS": "Apple TV", "iOS": "iPhone or iPad"}[info.Platform]
	var a *App
	store.edit(func(d *Data) {
		var dev *Device
		if want != "" && want != "auto" {
			if dev = d.device(want); dev == nil {
				for _, v := range d.Devices {
					if v.Name == want {
						dev = v
					}
				}
			}
			if dev == nil {
				err = problem("device", "That device isn’t paired with this computer.")
				return
			}
		} else {
			for _, v := range d.Devices {
				if v.Platform == info.Platform && (dev == nil || v.LastSeen.After(dev.LastSeen)) {
					dev = v
				}
			}
			if dev == nil {
				err = problem("device", "Connect an "+kind+" first.")
				return
			}
		}
		if dev.Platform != info.Platform {
			err = problem("platform", fmt.Sprintf("%s is an app for %s, and %s isn’t one.", info.Name, kind, dev.Name))
			return
		}
		for _, x := range d.Apps { // the same app again: replace its file
			if x.Bundle == info.Bundle && x.DeviceID == dev.ID {
				a = x
			}
		}
		fresh := a == nil
		if fresh {
			on := 0
			for _, x := range d.Apps {
				if x.DeviceID == dev.ID && x.Expires.After(time.Now()) {
					on++
				}
			}
			if !d.Paid && on >= freeApps {
				err = problem("slots", fmt.Sprintf("%s already has 3 apps, the most a free Apple ID allows. Remove one first.", dev.Name))
				return
			}
			if err = idsLeft(d, info.Bundle); err != nil {
				return
			}
			a = &App{ID: "a" + randomHex(6), Added: time.Now()}
			d.Apps = append(d.Apps, a)
		} else if a.File != "" && a.File != file {
			keepPrev(a)
		}
		a.Name, a.Bundle, a.Version, a.Build, a.Platform, a.Extensions = info.Name, info.Bundle, info.Version, info.Build, info.Platform, info.Extensions
		a.Origin = nil
		a.DeviceID, a.Device, a.File, a.SourceURL, a.Installed = dev.ID, dev.Name, file, source, false
		a.Asks, a.NewVersion, a.IconURL = info.Asks, "", ""
		a.Fails, a.LastError, a.ErrorKind, a.LastResult = 0, "", "", ""
		a.ICloud = info.ICloud
		c := *a
		a = &c
	})
	if err != nil {
		os.Remove(file)
		return nil, err
	}
	saveIcon(a.ID, file)
	store.event("Added %s (%s app) for %s", a.Name, kind, a.Device)
	return a, nil
}

// idsLeft keeps a free Apple ID inside its 10 new apps a week.
func idsLeft(d *Data, bundle string) error {
	if d.Paid {
		return nil
	}
	var oldest time.Time
	n := 0
	for b, t := range d.NewIDs {
		if time.Since(t) > week {
			continue
		}
		if b == bundle {
			return nil
		}
		n++
		if oldest.IsZero() || t.Before(oldest) {
			oldest = t
		}
	}
	if n >= freeNewIDs {
		return problem("ids", "A free Apple ID can add 10 new apps a week. The next one is available "+oldest.Add(week).Local().Format("Monday at 15:04")+".")
	}
	return nil
}

func newFile() string { return filepath.Join(home, "apps", randomHex(8)+".ipa") }

// ---------- signing and installing ----------

func setStep(id, s string) {
	store.read(func(d *Data) {
		if a := d.app(id); a != nil {
			a.Step = s
		}
	})
}

type opts struct {
	Redownload bool
	Revoke     string // a certificate the person chose to replace
	Anyway     bool   // install it even though it probably won't open
}

func regenerate(id string, o opts) {
	a, ok := store.app(id)
	if !ok {
		return
	}
	store.edit(func(d *Data) {
		if x := d.app(id); x != nil {
			x.Running, x.Step, x.LastTry = true, "Getting ready", time.Now()
		}
	})
	poke()
	start := a.File
	out, expires, made, err := install(&a, o)
	kind := kindOf(err)
	store.edit(func(d *Data) {
		x := d.app(id)
		if x == nil {
			return
		}
		x.Running, x.Step, x.Log = false, "", tail(out, 5500)
		if err != nil {
			x.LastResult, x.LastError, x.ErrorKind = "failed", err.Error(), kind
			x.Fails++
			return
		}
		x.LastResult, x.LastError, x.ErrorKind, x.Fails, x.Installed = "ok", "", "", 0, x.File == start
		x.LastSuccess, x.Expires = time.Now(), expires
		if d.Team != "" {
			x.OldCopy = x.OldCopy || x.Team != "" && x.Team != d.Team
			x.Team, x.Moving = d.Team, false
		}
		if x.File == start { // if someone added a newer file meanwhile, keep that one: it's next in line
			x.Name, x.Version, x.Build, x.File, x.Extensions = a.Name, a.Version, a.Build, a.File, a.Extensions
			x.Origin, x.SourceURL = a.Origin, a.SourceURL
			x.Prev, x.PrevVersion = a.Prev, a.PrevVersion
			if o.Redownload {
				x.NewVersion, x.Asks = "", a.Asks
			}
		} else if a.File != start {
			os.Remove(a.File)
		}
		if d.Team == "" && expires.Sub(made) > 8*24*time.Hour {
			d.Paid = true
		}
		if t, ok := d.NewIDs[x.Bundle]; !ok || time.Since(t) > week {
			d.NewIDs[x.Bundle] = time.Now()
		}
	})
	if err != nil {
		store.event("Failed - %s: %s", a.Name, err)
		if time.Until(a.Expires) < 48*time.Hour {
			notify(a.Name + ": " + err.Error())
		}
	} else {
		msg := fmt.Sprintf("%s regenerated on %s (%.1f days left)", a.Name, a.Device, time.Until(expires).Hours()/24)
		if o.Redownload {
			msg = strings.Replace(msg, " regenerated", " updated and regenerated", 1)
		}
		store.event("%s", msg)
	}
	poke()
}

func tail(s string, n int) string {
	if len(s) > n {
		s = strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

var percent = regexp.MustCompile(`^[A-Za-z ]+ progress: (\d+%)`)

var progress = []struct{ mark, step string }{
	{"Restoring session", "Checking with Apple"}, {"Registering device", "Asking Apple for a certificate"}, {"Archive bundle progress", "Packing"},
	{"AFC upload progress", "Sending to the device"}, {"Installation progress", "Installing"}, {"Skip signing while in refresh mode", "Renewing"},
}

func install(a *App, o opts) (out string, expires, made time.Time, err error) {
	fresh := false
	store.read(func(d *Data) { fresh = updatable(d, a) })
	if o.Redownload && fresh {
		f, link := newFile(), a.SourceURL
		if a.Origin != nil && a.Origin.Kind == "project" {
			setStep(a.ID, "Building in Xcode")
			out, err = buildProject(*a.Origin, a.Platform, f)
		} else {
			setStep(a.ID, "Downloading the newest version")
			ver := ""
			if a.Origin != nil {
				link, ver, err = newest(*a.Origin)
			}
			if err == nil {
				err = download(link, f)
			}
			if err == nil && a.Origin != nil {
				n := *a.Origin
				n.Version = ver
				a.Origin, a.SourceURL = &n, link
			}
		}
		if err != nil {
			os.Remove(f)
			return
		}
		info, e := readIPA(f)
		if e == nil && (info.Bundle != a.Bundle || info.Platform != a.Platform) {
			e = problem("file", "That link now leads to a different app.")
		}
		if e != nil {
			os.Remove(f)
			err = e
			return
		}
		old, oldVersion := a.File, a.Version
		a.File, a.Installed, a.Name, a.Version, a.Build, a.Extensions, a.Asks = f, false, info.Name, info.Version, info.Build, info.Extensions, info.Asks
		saveIcon(a.ID, f)
		defer func() {
			if err == nil {
				if a.Prev != "" && a.Prev != old {
					os.Remove(a.Prev)
				}
				a.Prev, a.PrevVersion = old, oldVersion
			} else {
				os.Remove(f)
			}
		}()
	}
	if _, e := os.Stat(a.File); e != nil {
		err = problem("file", "The app’s file is missing on this computer. Add the app again.")
		return
	}
	paid := false
	store.read(func(d *Data) { paid = d.Paid })
	if a.ICloud && !paid && !a.ICloudOK && !o.Anyway && a.LastSuccess.IsZero() {
		err = problem("icloud", "Not installed yet. "+a.Name+" asks for iCloud, which Apple only gives to paid accounts. Some apps like this work anyway, and others close as soon as you open them.")
		return
	}
	// Find the device before going to Apple: no point using up a request if it's switched off.
	setStep(a.ID, "Finding "+a.Device)
	dev, e := reach(a.DeviceID)
	if e != nil {
		err = e
		return
	}
	profile := filepath.Join(home, "tmp", randomHex(6)+".mobileprovision")
	defer func() {
		os.Remove(profile)
		clearTmp()
	}()
	seen := func(t string) {
		for _, p := range progress {
			if i := strings.LastIndex(t, p.mark); i >= 0 {
				step := p.step
				if m := percent.FindStringSubmatch(t[i:]); m != nil {
					step += " " + m[1]
				}
				setStep(a.ID, step)
			}
		}
	}
	run := func(renew bool) (string, error) {
		return withApple(func() (string, error) {
			email := ""
			store.read(func(d *Data) { email = d.AppleID })
			args := []string{"sign"}
			if dev.Wireless {
				args = []string{"sign-rsd", "--ip", dev.ip, "--port", strconv.Itoa(dev.port)}
			}
			args = append(args, "--apple-id", "--register-and-install", "--remove-extensions", "--output-provision", profile, "--udid", dev.ID, "-u", email, "-p", a.File)
			if renew {
				args = append(args, "--refresh")
			}
			if o.Revoke != "" {
				args = append(args, "--revoke-certificate", o.Revoke)
			}
			return engine(40*time.Minute, seen, args...)
		})
	}
	renewed := false
	team := usingTeam()
	if a.Installed && (team == "" || a.Team == "" || a.Team == team) && o.Revoke == "" && a.Expires.After(time.Now()) {
		// Still on the device: a new permission file is enough. It's the lightest thing to ask Apple for,
		// and the app doesn't close or lose anything.
		setStep(a.ID, "Renewing")
		out, err = run(true)
		renewed = err == nil && (a.Team == "" || a.Team == usingTeam()) // for another team, this renewed nothing
		if k := kindOf(err); err != nil && k != "other" && k != "verify" {
			return
		}
	}
	if !renewed {
		setStep(a.ID, "Signing")
		var more string
		more, err = run(false)
		if out != "" {
			more = out + "\n\n--- installing in full ---\n" + more
		}
		if out = more; err != nil {
			return
		}
	}
	b, e := os.ReadFile(profile)
	if e == nil {
		made, expires, e = profileDates(b)
	}
	if e != nil { // installed, but the end date couldn't be read: assume the shortest
		log.Printf("couldn't read when %s runs out: %v", a.Name, e)
		made, expires = time.Now(), time.Now().Add(week)
	}
	return
}

func reach(id string) (Device, error) {
	get := func() (dev Device, ok bool) {
		store.read(func(d *Data) {
			if v := d.device(id); v != nil {
				dev, ok = *v, true
			}
		})
		return
	}
	dev, ok := get()
	if !ok {
		return dev, problem("device", "That device isn’t paired with this computer any more.")
	}
	for try := 0; try < 2; try++ {
		scan()
		dev, _ = get()
		if time.Since(dev.LastSeen) < time.Minute && (!dev.Wireless || dev.port > 0) {
			return dev, nil
		}
	}
	if dev.Wireless {
		return dev, problem("away", "Couldn’t find "+dev.Name+". Turn it on and check it’s on the same network as your computer.")
	}
	return dev, problem("away", "Couldn’t find "+dev.Name+". Unlock it and plug it in, or check it’s on the same Wi-Fi if you turned that on.")
}

// tidy removes app files nothing refers to any more.
func tidy() {
	keep := map[string]bool{}
	store.read(func(d *Data) {
		for _, a := range d.Apps {
			keep[filepath.Base(a.File)], keep[filepath.Base(a.Prev)] = true, true
		}
	})
	l, _ := os.ReadDir(filepath.Join(home, "apps"))
	for _, e := range l {
		if !keep[e.Name()] {
			os.Remove(filepath.Join(home, "apps", e.Name()))
		}
	}
}

func clearTmp() {
	l, _ := os.ReadDir(filepath.Join(home, "tmp"))
	for _, e := range l {
		os.RemoveAll(filepath.Join(home, "tmp", e.Name()))
	}
}

// due decides whether an app should be renewed now without anyone asking.
func due(a *App, now time.Time) bool {
	if a.AutoOff || a.Running {
		return false
	}
	if a.LastSuccess.IsZero() && a.Fails == 0 {
		return false // its first install is already waiting in line
	}
	if !a.Expires.IsZero() && a.Expires.Sub(now) > renewBefore && !a.Moving {
		return false
	}
	if a.Fails > 0 {
		switch a.ErrorKind { // waiting won't fix these, so don't keep knocking
		case "certs", "ids", "slots", "platform", "device", "verify", "file", "signin", "locked", "icloud", "team":
			if a.ErrorKind != "verify" && a.ErrorKind != "ids" {
				return false
			}
			return now.Sub(a.LastTry) > 24*time.Hour
		case "away", "asleep": // the device was off; Apple wasn't involved
			return now.Sub(a.LastTry) > 30*time.Minute
		}
		wait := time.Hour << min(a.Fails-1, 4) // 1, 2, 4, 8, 16 hours
		return now.Sub(a.LastTry) > wait
	}
	return true
}

func removeApp(id string) (App, bool) {
	var gone App
	ok := false
	store.edit(func(d *Data) {
		for i, a := range d.Apps {
			if a.ID == id {
				gone, ok = *a, true
				d.Apps = append(d.Apps[:i], d.Apps[i+1:]...)
				return
			}
		}
	})
	if ok {
		os.Remove(iconFile(id))
		for _, f := range []string{gone.File, gone.Prev} {
			if strings.HasPrefix(f, filepath.Join(home, "apps")) {
				os.Remove(f)
			}
		}
		store.event("Removed %s on %s from Axolotl (it stays installed until it expires)", gone.Name, gone.Device)
	}
	return gone, ok
}

// updatable: files sent through the website have a link that works once, so there's nothing newer to get.
func updatable(d *Data, a *App) bool {
	if a.Origin != nil {
		return true
	}
	return a.SourceURL != "" && (d.Server == "" || !strings.HasPrefix(a.SourceURL, d.Server+"/dl/"))
}

func fileTitle(p string) string { return p[strings.LastIndex(p, "/")+1:] }

func niceModel(m string) string {
	for _, k := range []struct{ id, name string }{{"AppleTV5", "Apple TV HD"}, {"AppleTV", "Apple TV 4K"}, {"iPhone", "iPhone"}, {"iPad", "iPad"}} {
		if strings.HasPrefix(m, k.id) {
			return k.name
		}
	}
	return m
}

// keepPrev keeps the file an app has now, so the person can go back to it. Only the last one is kept.
func keepPrev(a *App) {
	if a.Prev != "" && a.Prev != a.File {
		os.Remove(a.Prev)
	}
	a.Prev, a.PrevVersion = a.File, a.Version
}

// goBack installs the version before this one again. It also stops automatic updates, or the newer version
// would come straight back.
func goBack(id string) error {
	a, ok := store.app(id)
	if !ok || a.Prev == "" {
		return problem("input", "There’s no earlier version of this app here.")
	}
	if a.Running {
		return problem("input", "Wait until it’s finished, then try again.")
	}
	info, err := readIPA(a.Prev)
	if err != nil {
		return err
	}
	store.edit(func(d *Data) {
		if x := d.app(id); x != nil {
			x.File, x.Prev, x.PrevVersion = x.Prev, x.File, x.Version
			x.Name, x.Version, x.Build, x.Extensions, x.Asks, x.ICloud = info.Name, info.Version, info.Build, info.Extensions, info.Asks, info.ICloud
			x.Installed, x.AutoUpdate, x.Fails = false, false, 0
		}
	})
	askFor(id, opts{})
	return nil
}

// installAgain puts an app that's already here on more devices, without looking for its file again.
func installAgain(id, devices string) error {
	a, ok := store.app(id)
	if !ok {
		return problem("input", "That app isn’t here any more.")
	}
	for _, dev := range strings.Split(devices, ",") {
		f := newFile()
		if err := copyFile(a.File, f, 0o600); err != nil {
			return problem("file", "The app’s file couldn’t be copied. Check there’s enough space.")
		}
		n, err := addApp(f, a.SourceURL, dev)
		if err != nil {
			return err
		}
		store.edit(func(d *Data) {
			if x := d.app(n.ID); x != nil && a.Origin != nil && x.ID != id {
				o := *a.Origin
				x.Origin, x.AutoUpdate = &o, a.AutoUpdate
			}
		})
		askFor(n.ID, opts{})
	}
	return nil
}
