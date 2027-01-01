package main

import (
	"archive/zip"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var fakeDir string

func TestMain(m *testing.M) {
	d, _ := os.MkdirTemp("", "axo")
	fakeDir = d
	os.Setenv("FAKE_DIR", d)
	enginePath = filepath.Join(d, "engine.exe")
	if b, err := exec.Command("go", "build", "-o", enginePath, "./cmd/fakeengine").CombinedOutput(); err != nil {
		panic(string(b))
	}
	pause = func(time.Duration) {}
	wakeServer = func() error { return nil }
	c := m.Run()
	os.RemoveAll(d)
	os.Exit(c)
}

func setup(t *testing.T) {
	t.Helper()
	if store != nil { // let the test before this one finish what it was doing
		signIn.stop()
		for i := 0; i < 300; i++ {
			if appleTurn.TryLock() {
				appleTurn.Unlock()
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	home = t.TempDir()
	s, err := openStore(home)
	if err != nil {
		t.Fatal(err)
	}
	store, key, signIn, tags = s, strings.Repeat("k", 64), SignIn{}, map[string]string{}
	pairing = Pairing{}
	os.Remove(filepath.Join(fakeDir, "calls"))
	mode("")
	line.tasks = nil
	lookFor = func(svc string, _ time.Duration) []service {
		if svc == svcPairing {
			return []service{{Name: "abc", IP: "192.0.2.5", Port: 49152, TXT: map[string][]string{"name": {"Living Room"}, "model": {"AppleTV14,1"}}}}
		}
		return []service{{Name: "x", IP: "192.0.2.5", Port: 50000, TXT: map[string][]string{"identifier": {"ID"}, "authtag": {"other", "tagTV1"}}}}
	}
	store.edit(func(d *Data) { d.SignInOwn = "https://mine.example" })
}

func mode(m string) { os.WriteFile(filepath.Join(fakeDir, "mode"), []byte(m), 0o600) }
func calls(has string) (n int) {
	b, _ := os.ReadFile(filepath.Join(fakeDir, "calls"))
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, has) {
			n++
		}
	}
	return
}

func until(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if f() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("never happened: %s (sign-in %v)", what, signIn.view())
}

func stage(s string) func() bool { return func() bool { return signIn.view()["stage"] == s } }

func drain() {
	for {
		k, ok := next()
		if !ok {
			return
		}
		k.run()
	}
}

func ipa(t *testing.T, bundle, platform string) string {
	f := newFile()
	o, _ := os.Create(f)
	z := zip.NewWriter(o)
	w, _ := z.Create("Payload/A.app/Info.plist")
	w.Write([]byte(`<?xml version="1.0"?><!DOCTYPE plist><plist version="1.0"><dict><key>CFBundleName</key><string>` + strings.ToUpper(bundle[4:]) + `</string><key>CFBundleIdentifier</key><string>` + bundle + `</string><key>CFBundleShortVersionString</key><string>1.2</string><key>CFBundleSupportedPlatforms</key><array><string>` + platform + `</string></array></dict></plist>`))
	w, _ = z.Create("Payload/A.app/PlugIns/W.appex/Info.plist")
	w.Write([]byte("x"))
	z.Close()
	o.Close()
	return f
}

func login(t *testing.T) {
	t.Helper()
	if err := signIn.start("me@example.com", "right password"); err != nil {
		t.Fatal(err)
	}
	until(t, "code asked", stage("code"))
	if err := signIn.reply("123 456"); err != nil {
		t.Fatal(err)
	}
	until(t, "signed in", stage("done"))
}

func TestSignIn(t *testing.T) {
	setup(t)
	login(t)
	b, _ := os.ReadFile(store.path)
	if strings.Contains(string(b), "right password") || calls("right password") > 0 {
		t.Fatal("the password was saved or put on the command line")
	}
	signIn.set("", "", "")
	signIn.start("me@example.com", "right password")
	until(t, "code asked", stage("code"))
	if signIn.reply("sms") != nil {
		t.Fatal("sms refused")
	}
	until(t, "sms asked", stage("sms"))
	signIn.reply("123456")
	until(t, "signed in by text", stage("done"))
	if err := signOut(); err != nil || store.d.AppleID != "" {
		t.Fatal("still signed in")
	}
}

func TestWrongPasswordIsNeverRetried(t *testing.T) {
	setup(t)
	for i := 1; i <= 3; i++ {
		if err := signIn.start("me@example.com", "nope"); err != nil {
			t.Fatal(err)
		}
		until(t, "refused", stage("failed"))
		if calls("account login") != i {
			t.Fatalf("Apple was contacted %d times for %d presses", calls("account login"), i)
		}
	}
	if err := signIn.start("me@example.com", "right password"); kindOf(err) != "wait" {
		t.Fatalf("a fourth try within the hour was allowed: %v", err)
	}
	store.edit(func(d *Data) {
		for _, l := range d.Guard.Tries {
			for i := range l {
				l[i] = time.Now().Add(-61 * time.Minute)
			}
		}
	})
	login(t)
}

func TestLockedStopsEverything(t *testing.T) {
	setup(t)
	login(t)
	scan()
	store.edit(func(d *Data) {
		d.Devices = append(d.Devices, &Device{ID: "TV-1", Name: "Living Room", Platform: "tvOS", Wireless: true, port: 1, LastSeen: time.Now()})
	})
	a, err := addApp(ipa(t, "com.one", "AppleTVOS"), "", "TV-1")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(pairDir(), 0o700)
	os.WriteFile(filepath.Join(pairDir(), "TV-1.plist"), nil, 0o600)
	mode("locked")
	regenerate(a.ID, opts{})
	n := calls("sign-rsd")
	regenerate(a.ID, opts{})
	queueDue()
	drain()
	if n != 1 || calls("sign-rsd") != 1 {
		t.Fatalf("kept contacting Apple after a lock: %d then %d", n, calls("sign-rsd"))
	}
	if store.d.Guard.Stop != "locked" || store.d.Guard.maySignIn("me@example.com", time.Now()) != nil {
		t.Fatal("a lock should stop renewing, and not the person")
	}
}

func TestBusyBacksOff(t *testing.T) {
	g, now := Guard{}, time.Now()
	want := []time.Duration{1, 2, 4, 8, 16, 24, 24}
	for _, h := range want {
		g.saw("busy", now)
		if d := g.Until.Sub(now); d != h*time.Hour {
			t.Fatalf("waits %v, wanted %dh", d, h)
		}
		if g.allowed(now) == nil || g.allowed(g.Until) != nil {
			t.Fatal("pause isn't respected")
		}
		now = g.Until
	}
	g.saw("", now)
	if g.Pauses != 0 || g.allowed(now) != nil {
		t.Fatal("a good answer should clear the pause")
	}
}

func TestInstallRenewAndLimits(t *testing.T) {
	setup(t)
	login(t)
	if err := pairingFlow(t); err != nil {
		t.Fatal(err)
	}
	a, err := addApp(ipa(t, "com.one", "AppleTVOS"), "", "TV-1")
	if err != nil {
		t.Fatal(err)
	}
	mode("short")
	regenerate(a.ID, opts{})
	x, _ := store.app(a.ID)
	if x.LastResult != "ok" || !x.Installed || x.Extensions != 1 || calls("--refresh") != 0 || calls("sign-rsd --ip 192.0.2.5 --port 50000") != 1 {
		t.Fatalf("first install: %+v", x)
	}
	if calls("server=https://mine.example") != calls("|") {
		t.Fatal("the engine was started without your own server")
	}
	mode("") // 2 days left: due, and renewed the light way
	queueDue()
	drain()
	x, _ = store.app(a.ID)
	if calls("--refresh") != 1 || calls("sign-rsd") != 2 || time.Until(x.Expires) < 6*24*time.Hour {
		t.Fatalf("renewal: %+v", x)
	}
	queueDue()
	if _, w := working(); len(w) != 0 {
		t.Fatal("renews again although it has a week left")
	}
	mode("norenew") // when the light way fails, it installs in full, once
	regenerate(a.ID, opts{})
	if x, _ = store.app(a.ID); x.LastResult != "ok" || calls("sign-rsd") != 4 {
		t.Fatalf("fallback: %+v", x)
	}
	mode("")
	for _, b := range []string{"com.two", "com.three"} {
		n, err := addApp(ipa(t, b, "AppleTVOS"), "", "auto")
		if err != nil {
			t.Fatal(err)
		}
		regenerate(n.ID, opts{})
	}
	before := calls("sign-rsd")
	if _, err := addApp(ipa(t, "com.four", "AppleTVOS"), "", "TV-1"); kindOf(err) != "slots" || calls("sign-rsd") != before {
		t.Fatalf("a fourth app: %v", err)
	}
	if _, err := addApp(ipa(t, "com.phone", "iPhoneOS"), "", "TV-1"); kindOf(err) != "platform" {
		t.Fatalf("an iPhone app on an Apple TV: %v", err)
	}
	if l, _ := os.ReadDir(filepath.Join(home, "apps")); len(l) != 3 {
		t.Fatalf("%d files kept for 3 apps", len(l))
	}
	mode("paid")
	regenerate(a.ID, opts{Revoke: "AAA111"})
	if !store.d.Paid || calls("--revoke-certificate AAA111") != 1 {
		t.Fatal("paid account not noticed")
	}
}

func pairingFlow(t *testing.T) error {
	t.Helper()
	scan()
	if err := pairing.start("192.0.2.5:49152"); err != nil {
		return err
	}
	until(t, "PIN asked", func() bool { return pairing.view()["stage"] == "pin" })
	if err := pairing.pin("654321"); err != nil {
		return err
	}
	until(t, "paired", func() bool { return pairing.view()["stage"] == "done" })
	until(t, "address found", func() (ok bool) {
		store.read(func(d *Data) { v := d.device("TV-1"); ok = v != nil && v.port == 50000 && v.Name == "Living Room" })
		return
	})
	return nil
}

func TestCertificatesAreNeverRemovedUnasked(t *testing.T) {
	setup(t)
	login(t)
	pairingFlow(t)
	mode("certs")
	a, _ := addApp(ipa(t, "com.one", "AppleTVOS"), "", "TV-1")
	regenerate(a.ID, opts{})
	x, _ := store.app(a.ID)
	if x.ErrorKind != "certs" || calls("--revoke") != 0 || due(&x, time.Now().Add(90*24*time.Hour)) {
		t.Fatalf("%+v", x)
	}
	c, err := listCerts()
	if err != nil || len(c) != 2 || c[0].Serial != "AAA111" || c[0].From != "Old PC" {
		t.Fatalf("%v %v", c, err)
	}
	regenerate(a.ID, opts{Revoke: "AAA111"})
	if x, _ = store.app(a.ID); x.LastResult != "ok" {
		t.Fatal(x.LastError)
	}
}

func TestExpiredSessionWaitsForPerson(t *testing.T) {
	setup(t)
	login(t)
	pairingFlow(t)
	a, _ := addApp(ipa(t, "com.one", "AppleTVOS"), "", "TV-1")
	mode("expired")
	regenerate(a.ID, opts{})
	regenerate(a.ID, opts{})
	if calls("sign-rsd") != 1 || store.d.Guard.Stop != "signin" {
		t.Fatal("kept using an ended session")
	}
	mode("")
	signIn.set("", "", "")
	login(t)
	regenerate(a.ID, opts{})
	if x, _ := store.app(a.ID); x.LastResult != "ok" {
		t.Fatal(x.LastError)
	}
}

func TestSignInServerRules(t *testing.T) {
	for s, ok := range map[string]bool{"https://mine.onrender.com/": true, "http://127.0.0.1:6969": true, "http://mine.example": false, "https://ani.sidestore.io": false,
		"https://MAC-ANI.jkcoxson.com/": false, "nonsense": false, "https://a:b@c.d": false, "": false} {
		if _, err := checkSignInServer(s); (err == nil) != ok {
			t.Errorf("%q: %v", s, err)
		}
	}
	setup(t)
	store.edit(func(d *Data) { d.SignInOwn = "" })
	if err := signIn.start("a@b.c", "x"); kindOf(err) != "server" || calls("") > 1 {
		t.Fatal("signed in without a server of your own")
	}
	if e := strings.Join(engineEnv(), "\n"); !strings.Contains(e, "PLUME_ANISETTE_URL=https://sign-in-server.not-set.invalid") {
		t.Fatal("the engine could fall back to a public server")
	}
}

func TestExplain(t *testing.T) {
	for s, k := range map[string]string{
		"Error: Authentication SRP error -20101: x": "password", "Error: Authentication SRP error -20209: x": "locked", "Error: Bad 2FA code": "code", "Error: Authentication SRP error -20970: x": "email", "Error: Authentication SRP error -99999: Odd": "refused",
		"Error: Anisette error: nope": "server", "Error: HTTP request error 503 attempting to connect to x": "busy", "Error: Account 'a' not found. Use": "signin",
		"Error: Pair verify failed: the device no longer accepts": "pair", "Error: Connection refused (os error 111)": "away", "Error: plum": "other", "": "other",
		"Error: tvos bundle can't install to target device type: AppleTV": "platform"} {
		if p := explain(s); p.Kind != k || p.Msg == "" {
			t.Errorf("%q: %s, wanted %s", s, p.Kind, k)
		}
	}
}

func TestBinaryPlist(t *testing.T) { // made with Python's plistlib
	b, _ := base64.StdEncoding.DecodeString(binPlist)
	m, err := parsePlist(b)
	if err != nil || m["CFBundleIdentifier"] != "x.y" || m["CFBundleName"] != "Café 🎬" || m["N"] != int64(70000) || m["L"].([]any)[1] != true {
		t.Fatalf("%v %v", m, err)
	}
	for i := range b { // damaged files must not crash it
		c := append([]byte{}, b...)
		c[i] ^= 0xff
		parsePlist(c)
		parsePlist(b[:i])
	}
}

func TestDNS(t *testing.T) {
	name := func(s string) (b []byte) {
		for _, l := range dnsLabels(s) {
			b = append(append(b, byte(len(l))), l...)
		}
		return append(b, 0)
	}
	rr := func(n string, typ byte, d []byte) []byte {
		return append(append(name(n), 0, typ, 0x80, 1, 0, 0, 0, 10, byte(len(d)>>8), byte(len(d))), d...)
	}
	inst := `My\.TV.` + svcPaired
	pkt := []byte{0, 0, 0x84, 0, 0, 0, 0, 4, 0, 0, 0, 0}
	pkt = append(pkt, rr(svcPaired, 12, name(inst))...)
	pkt = append(pkt, rr(inst, 33, append([]byte{0, 0, 0, 0, 0xc3, 0x50}, name("tv.local.")...))...)
	pkt = append(pkt, rr(inst, 16, append([]byte{11}, "authTag=a=b"...))...)
	pkt = append(pkt, rr("tv.local.", 1, []byte{192, 0, 2, 9})...)
	s := assemble(dnsParse(pkt), svcPaired)
	if len(s) != 1 || s[0].Name != "My.TV" || s[0].IP != "192.0.2.9" || s[0].Port != 50000 || s[0].txt("authTag") != "a=b" {
		t.Fatalf("%+v", s)
	}
	for i := range pkt {
		c := append([]byte{}, pkt...)
		c[i] ^= 0xff
		dnsParse(c)
		dnsParse(pkt[:i])
	}
}

func TestWindowIsPrivate(t *testing.T) {
	setup(t)
	srv := httptest.NewServer(handler())
	defer srv.Close()
	port = strings.TrimPrefix(srv.URL, "http://127.0.0.1:")
	do := func(method, path string, f func(*http.Request)) int {
		r, _ := http.NewRequest(method, srv.URL+path, strings.NewReader("{}"))
		if f != nil {
			f(r)
		}
		c := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		a, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		a.Body.Close()
		return a.StatusCode
	}
	good := func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "axolotl", Value: key})
		r.Header.Set("X-Axolotl", "1")
	}
	for i, c := range []struct{ got, want int }{
		{do("GET", "/api/state", nil), 401}, {do("GET", "/", nil), 403}, {do("GET", "/open?k=wrong", nil), 403}, {do("GET", "/open?k="+key, nil), 303},
		{do("GET", "/api/state", good), 200}, {do("POST", "/api/scan", good), 200},
		{do("POST", "/api/scan", func(r *http.Request) { good(r); r.Header.Del("X-Axolotl") }), 401},
		{do("POST", "/api/scan", func(r *http.Request) { good(r); r.Header.Set("Origin", "https://evil.example") }), 401},
		{do("GET", "/api/state", func(r *http.Request) { good(r); r.Host = "evil.example" }), 403},
	} {
		if c.got != c.want {
			t.Errorf("case %d: %d, wanted %d", i, c.got, c.want)
		}
	}
	b, _ := json.Marshal(state())
	for _, secret := range []string{key, "me@example.com"} {
		if strings.Contains(string(b), secret) {
			t.Error("state leaks " + secret)
		}
	}
}

func TestAddingAgainWhileInstalling(t *testing.T) {
	setup(t)
	login(t)
	pairingFlow(t)
	a, _ := addApp(ipa(t, "com.one", "AppleTVOS"), "", "TV-1")
	done := make(chan bool)
	go func() { regenerate(a.ID, opts{}); done <- true }()
	until(t, "installing", func() bool { return calls("sign-rsd") == 1 })
	b, err := addApp(ipa(t, "com.one", "AppleTVOS"), "", "TV-1")
	<-done
	x, _ := store.app(a.ID)
	if err != nil || b.ID != a.ID || x.File != b.File || x.Installed {
		t.Fatalf("%v %+v", err, x)
	}
	regenerate(a.ID, opts{})
	if x, _ = store.app(a.ID); x.LastResult != "ok" || !x.Installed {
		t.Fatal(x.LastError)
	}
	tidy()
	addApp(ipa(t, "com.one", "AppleTVOS"), "", "TV-1")
	if l, _ := os.ReadDir(filepath.Join(home, "apps")); len(l) != 2 { // this one and the one before it
		t.Fatal("old files are kept")
	}
}
