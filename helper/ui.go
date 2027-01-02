package main

// Axolotl's window: a page served only to this computer. Other programs and websites can't use it:
// it listens on 127.0.0.1, needs a private key kept in the person's own folder, and refuses other origins.

import (
	"bytes"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed ui
var ui embed.FS

var (
	key  string
	port = "5176"
	quit = func() { stopID(); os.Exit(0) }
)

// iconParts takes the icon apart for the opening animation, where the ring and the axolotl move separately.
func iconParts(icon []byte) (ring, axo []byte) {
	defs := bytes.Index(icon, []byte("</defs>")) + len("</defs>")
	from := bytes.LastIndex(icon[:bytes.Index(icon, []byte(`fill="url(#ring)"/><circle`))], []byte("<path"))
	split := bytes.Index(icon, []byte(`<ellipse cx="214"`))
	end := []byte("</svg>")
	ring = append(append(append(ring, icon[:defs]...), icon[from:split]...), end...)
	return ring, append(append(axo, icon[:defs]...), icon[split:]...)
}

var themes = []string{"auto", "daylight", "midnight", "axolotl", "christmas", "graphite"}

func loadKey() (string, error) {
	f := filepath.Join(home, "window.key")
	if b, err := os.ReadFile(f); err == nil && len(b) == 64 {
		return string(b), nil
	}
	k := randomHex(32)
	return k, os.WriteFile(f, []byte(k), 0o600)
}

func windowURL() string { return "http://127.0.0.1:" + port + "/open?k=" + key }

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	reply(w, 400, map[string]string{"error": err.Error(), "kind": kindOf(err)})
}

func handler() http.Handler {
	page, _ := ui.ReadFile("ui/index.html")
	font, _ := ui.ReadFile("ui/inter.woff2")
	icon, _ := ui.ReadFile("ui/icon.svg")
	mux := http.NewServeMux()
	send := func(kind string, b []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Content-Type", kind); w.Write(b) }
	}
	mux.HandleFunc("GET /inter.woff2", send("font/woff2", font))
	mux.HandleFunc("GET /icon.svg", send("image/svg+xml", icon))
	ring, axo := iconParts(icon)
	mux.HandleFunc("GET /ring.svg", send("image/svg+xml", ring))
	mux.HandleFunc("GET /axolotl.svg", send("image/svg+xml", axo))
	mux.HandleFunc("GET /open", func(w http.ResponseWriter, r *http.Request) {
		if !same(r.URL.Query().Get("k"), key) {
			http.Error(w, "Open Axolotl from your apps instead.", 403)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "axolotl", Value: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 31536000})
		to := "/"
		if r.URL.Query().Get("window") == "1" { // Axolotl's own window on Windows, which draws its own buttons
			to = "/?window=1"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if !signedIn(r) {
			http.Error(w, "Open Axolotl from your apps instead.", 403)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data: https:; font-src 'self'; connect-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'")
		t := ""
		store.read(func(d *Data) {
			t = `data-theme="` + orElse(d.Theme, "auto") + `"`
			if d.Slim {
				t += ` data-slim="1"`
			}
			if d.NoIntro {
				t += ` data-intro="0"`
			}
		})
		w.Write(bytes.Replace(page, []byte(`data-theme="auto"`), []byte(t), 1)) // no flash of the wrong colours
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, state()) })
	act := func(p string, f func(q map[string]string) error) {
		mux.HandleFunc("POST /api/"+p, func(w http.ResponseWriter, r *http.Request) {
			q := map[string]string{}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&q); err != nil && err != io.EOF {
				reply(w, 400, map[string]string{"error": "That didn’t arrive properly. Try again."})
				return
			}
			if err := f(q); err != nil {
				fail(w, err)
				return
			}
			reply(w, 200, state())
		})
	}
	act("link", func(q map[string]string) error { return link(q["server"], q["code"]) })
	act("unlink", func(q map[string]string) error { unlink(); return nil })
	act("server", func(q map[string]string) error {
		s := ""
		if strings.TrimSpace(q["url"]) != "" {
			var err error
			if s, err = checkSignInServer(q["url"]); err != nil {
				return problem("input", err.Error())
			}
		}
		changed := false
		store.edit(func(d *Data) {
			changed = d.SignInOwn != s
			d.SignInOwn = s
			d.Guard.Until, d.Guard.Pauses = time.Time{}, 0
		})
		if on, _, _ := madeHere(); on && changed {
			forgetID("This computer has a new ID. Sign in once more.")
		}
		return nil
	})
	act("signin", func(q map[string]string) error { return signIn.start(q["email"], q["password"]) })
	act("signin/code", func(q map[string]string) error { return signIn.reply(q["code"]) })
	act("signin/stop", func(q map[string]string) error { signIn.stop(); return nil })
	act("account/check", func(q map[string]string) error { return checkAccount(q["watch"] == "1") })
	act("account/use", func(q map[string]string) error { return useTeam(q["team"]) })
	act("oldcopy", func(q map[string]string) error {
		store.edit(func(d *Data) {
			for _, a := range d.Apps {
				if a.ID == q["id"] || q["id"] == "" {
					a.OldCopy = false
				}
			}
		})
		return nil
	})
	act("signout", func(q map[string]string) error { return signOut() })
	act("account/remove", func(q map[string]string) error { return removeAccount() })
	act("unlocked", func(q map[string]string) error {
		store.edit(func(d *Data) { // an unlocked account always needs a new sign-in
			if d.Guard.Stop == "locked" {
				d.Guard = Guard{Stop: "signin", Why: msgSignIn, Since: time.Now(), LastApple: d.Guard.LastApple}
			}
		})
		signIn.set("", "", "")
		return nil
	})
	act("scan", func(q map[string]string) error { scan(); return nil })
	act("pair", func(q map[string]string) error { return pairing.start(q["key"]) })
	act("pair/pin", func(q map[string]string) error { return pairing.pin(q["code"]) })
	act("pair/stop", func(q map[string]string) error { pairing.stop(); return nil })
	act("device/forget", func(q map[string]string) error {
		n := 0
		store.read(func(d *Data) {
			for _, a := range d.Apps {
				if a.DeviceID == q["id"] {
					n++
				}
			}
		})
		if n > 0 {
			return problem("input", "Remove its apps from Axolotl first.")
		}
		for _, ext := range []string{".plist", ".json"} {
			os.Remove(filepath.Join(pairDir(), filepath.Base(q["id"])+ext))
		}
		store.edit(func(d *Data) {
			for i, v := range d.Devices {
				if v.ID == q["id"] {
					d.Devices = append(d.Devices[:i], d.Devices[i+1:]...)
					return
				}
			}
		})
		poke()
		return nil
	})
	act("add", func(q map[string]string) error {
		if u, err := url.Parse(q["url"]); err != nil || u.Host == "" || !secureURL(u) {
			return problem("input", "App links start with https://")
		}
		var from *Source
		if k := q["kind"]; k == "github" || k == "source" {
			from = &Source{k, q["where"], q["pick"], q["version"]}
		}
		icon := ""
		if i, err := url.Parse(q["icon"]); err == nil && i.Host != "" && secureURL(i) {
			icon = q["icon"]
		}
		for _, dev := range strings.Split(q["device"], ",") {
			askAddIcon(q["url"], dev, icon, from)
		}
		return nil
	})
	act("phones/install", func(q map[string]string) error { return setUpPhones() })
	act("phones/tip", func(q map[string]string) error { store.edit(func(d *Data) { d.PhoneTip = true }); return nil })
	act("again", func(q map[string]string) error { return installAgain(q["id"], q["device"]) })
	act("apple-devices", func(q map[string]string) error { go openAppleDevices(); return nil })
	act("theme", func(q map[string]string) error {
		if t := q["theme"]; t != "" && !contains(themes, t) {
			return problem("input", "There’s no theme with that name.")
		}
		store.edit(func(d *Data) {
			d.Theme = orElse(q["theme"], d.Theme)
			if q["still"] != "" {
				d.Still = q["still"] == "1"
			}
			if q["grid"] != "" {
				d.Grid = q["grid"] == "1"
			}
			if q["slim"] != "" {
				d.Slim = q["slim"] == "1"
			}
			switch q["simple"] {
			case "auto":
				d.Simple = ""
			case "on", "off":
				d.Simple = q["simple"]
			}
			if q["intro"] != "" {
				d.NoIntro = q["intro"] == "0"
			}
		})
		return nil
	})
	act("open", func(q map[string]string) error { // a file someone double-clicked
		if err := openFile(q["path"]); err != nil {
			store.edit(func(d *Data) { d.AddError = err.Error() })
		}
		openWindow(windowURL())
		return nil
	})
	act("opened/add", func(q map[string]string) error { return takeOpened(q["id"], q["device"]) })
	act("goback", func(q map[string]string) error { return goBack(q["id"]) })
	act("news", func(q map[string]string) error { store.edit(func(d *Data) { d.News = version }); return nil })
	mux.HandleFunc("POST /api/report", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, map[string]string{"text": helpReport()}) })
	act("seen", func(q map[string]string) error { store.edit(func(d *Data) { d.AddError = "" }); return nil })
	act("project", func(q map[string]string) error {
		if osName == "Windows" {
			return problem("project", "Xcode projects can only be built on a Mac.")
		}
		return askProject(Source{"project", q["path"], q["scheme"], ""}, q["device"])
	})
	mux.HandleFunc("GET /me.png", serveFace)
	mux.HandleFunc("POST /api/face", func(w http.ResponseWriter, r *http.Request) {
		if err := saveFace(r.Body); err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, state())
	})
	mux.HandleFunc("POST /api/shelf", func(w http.ResponseWriter, r *http.Request) {
		q := map[string]string{}
		json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&q)
		reply(w, 200, discover(q["fresh"] == "1"))
	})
	mux.HandleFunc("POST /api/search", func(w http.ResponseWriter, r *http.Request) {
		q := map[string]string{}
		json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&q)
		l, err := searchGitHub(q["words"], q["device"])
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, l)
	})
	mux.HandleFunc("POST /api/find", func(w http.ResponseWriter, r *http.Request) {
		q := map[string]string{}
		json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&q)
		c, err := find(q["url"])
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, c)
	})
	mux.HandleFunc("POST /api/project/choose", func(w http.ResponseWriter, r *http.Request) {
		p := chooseProject()
		if p == "" {
			reply(w, 200, map[string]any{})
			return
		}
		p, schemes, err := openProject(p)
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, map[string]any{"path": p, "name": fileTitle(p), "schemes": schemes})
	})
	act("regenerate", func(q map[string]string) error {
		if _, ok := store.app(q["id"]); !ok {
			return problem("input", "That app isn’t in Axolotl any more.")
		}
		if q["anyway"] == "1" {
			store.edit(func(d *Data) {
				if a := d.app(q["id"]); a != nil {
					a.ICloudOK = true
				}
			})
		}
		askFor(q["id"], opts{Redownload: q["update"] == "1", Revoke: q["revoke"], Anyway: q["anyway"] == "1"})
		return nil
	})
	act("regenerate-all", func(q map[string]string) error {
		ids := []string{}
		store.read(func(d *Data) {
			for _, a := range d.Apps {
				ids = append(ids, a.ID)
			}
		})
		for _, id := range ids {
			askFor(id, opts{})
		}
		return nil
	})
	act("autoupdate", func(q map[string]string) error {
		store.edit(func(d *Data) {
			if a := d.app(q["id"]); a != nil && a.Origin != nil {
				a.AutoUpdate = q["on"] == "1"
			}
		})
		return nil
	})
	act("library/save", func(q map[string]string) error {
		u, err := url.Parse(strings.TrimSpace(q["url"]))
		if err != nil || u.Host == "" || !secureURL(u) {
			return problem("link", "Links have to start with https://")
		}
		link, name := strings.TrimSpace(q["url"]), strings.TrimSpace(q["name"])
		if m := repoRe.FindStringSubmatch(link); m != nil {
			name = m[2]
		}
		store.edit(func(d *Data) {
			for _, s := range d.Library {
				if s.URL == link {
					return
				}
			}
			if len(d.Library) < 100 {
				d.Library = append(d.Library, Saved{orElse(name, u.Host), link})
			}
		})
		return nil
	})
	act("library/remove", func(q map[string]string) error {
		store.edit(func(d *Data) {
			for i, s := range d.Library {
				if s.URL == q["url"] {
					d.Library = append(d.Library[:i], d.Library[i+1:]...)
					return
				}
			}
		})
		return nil
	})
	act("update", func(q map[string]string) error { go getUpdate(); return nil })
	act("update/look", func(q map[string]string) error { lookForAxolotl(true); return nil })
	act("show", func(q map[string]string) error { openWindow(windowURL()); return nil })
	mux.HandleFunc("POST /api/check", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, checkUp()) })
	mux.HandleFunc("GET /icon/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !signedIn(r) {
			http.Error(w, "no", 403)
			return
		}
		b, err := os.ReadFile(iconFile(r.PathValue("id")))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=600")
		w.Write(b)
	})
	act("remove", func(q map[string]string) error { removeApp(q["id"]); poke(); return nil })
	act("auto", func(q map[string]string) error {
		store.edit(func(d *Data) {
			if a := d.app(q["id"]); a != nil {
				a.AutoOff, d.PrefsDirty = q["on"] != "1", true
			}
		})
		poke()
		return nil
	})
	act("remote", func(q map[string]string) error {
		if q["what"] == "regenerate" || q["what"] == "add" || q["what"] == "remove" {
			store.edit(func(d *Data) { d.NoRemote[q["what"]] = q["on"] != "1" })
			poke()
		}
		return nil
	})
	act("startup", func(q map[string]string) error { return setBackground(q["on"] == "1") })
	act("opened", func(q map[string]string) error { windowOpened(); return nil }) // the Mac window says these two
	act("closed", func(q map[string]string) error { go windowClosed(); return nil })
	mux.HandleFunc("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ By string }
		json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&q)
		// Another copy of Axolotl asks this before putting itself in place. An older one doesn't get to.
		if strings.HasPrefix(r.UserAgent(), "Go-http-client") && version != "dev" && q.By != "dev" && (q.By == "" || newer(version, q.By)) {
			log.Printf("kept version %s: an older copy was opened", version)
			go openWindow(windowURL())
			fail(w, problem("version", "A newer Axolotl is already here."))
			return
		}
		time.AfterFunc(300*time.Millisecond, quit)
		reply(w, 200, state())
	})
	mux.HandleFunc("POST /api/certs", func(w http.ResponseWriter, r *http.Request) {
		c, err := listCerts()
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, c)
	})
	mux.HandleFunc("POST /api/file", func(w http.ResponseWriter, r *http.Request) { // an .ipa dropped on the window
		f := newFile()
		o, err := os.OpenFile(f, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
		if err != nil {
			fail(w, err)
			return
		}
		_, err = io.Copy(o, http.MaxBytesReader(w, r.Body, maxIPA))
		o.Close()
		if err != nil {
			os.Remove(f)
			fail(w, problem("file", "That file couldn’t be copied. Check there’s enough space, then try again."))
			return
		}
		devs := strings.Split(r.URL.Query().Get("device"), ",")
		for i, dev := range devs {
			use := f
			if i < len(devs)-1 { // each device keeps its own copy
				use = newFile()
				if err := copyFile(f, use, 0o600); err != nil {
					fail(w, err)
					return
				}
			}
			a, err := addApp(use, "", dev)
			if err != nil {
				if use != f {
					os.Remove(f)
				}
				fail(w, err)
				return
			}
			askFor(a.ID, opts{})
		}
		reply(w, 200, state())
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if r.Host != "127.0.0.1:"+port { // a web page pretending to be this address
			http.Error(w, "no", 403)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			o := r.Header.Get("Origin")
			if !signedIn(r) || (o != "" && o != "http://127.0.0.1:"+port) || (r.Method != "GET" && r.Header.Get("X-Axolotl") != "1") {
				reply(w, 401, map[string]string{"error": "Open Axolotl from your apps again."})
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func signedIn(r *http.Request) bool {
	c, err := r.Cookie("axolotl")
	return err == nil && same(c.Value, key)
}

func state() map[string]any {
	busy, waiting := working()
	here, _, _ := madeHere()
	out := map[string]any{"version": version, "computer": hostName(), "os": osName, "busy": busy, "now": time.Now(), "signIn": signIn.view(), "pairing": pairing.view(), "startup": staysOn(), "opened": openedFiles()}
	pairable.Lock()
	out["pairable"] = append([]Pairable{}, pairable.list...)
	pairable.Unlock()
	update.Lock()
	out["update"] = map[string]any{"version": update.Version, "page": update.Page, "stage": update.Stage, "error": update.Error, "note": update.Note, "can": update.url != "", "drag": osName == "Mac"}
	update.Unlock()
	cable.Lock()
	out["cable"], out["phones"] = cable.trouble, phonesView()
	cable.Unlock()
	store.read(func(d *Data) {
		apps, devs := []any{}, []any{}
		for _, a := range d.Apps {
			q := false
			for _, w := range waiting {
				q = q || strings.HasPrefix(w, "app "+a.ID)
			}
			icon := a.IconURL
			if _, err := os.Stat(iconFile(a.ID)); err == nil {
				icon = "/icon/" + a.ID + "?v=" + a.Version
			}
			apps = append(apps, map[string]any{"icon": icon, "newVersion": a.NewVersion, "autoUpdate": a.AutoUpdate, "asks": a.Asks, "bundle": a.Bundle, "id": a.ID, "name": a.Name, "version": a.Version, "platform": a.Platform, "device": a.Device, "deviceId": a.DeviceID, "expires": ms(a.Expires), "last": ms(a.LastSuccess),
				"result": a.LastResult, "error": a.LastError, "kind": a.ErrorKind, "running": a.Running, "step": a.Step, "waiting": q, "auto": !a.AutoOff, "link": updatable(d, a), "origin": a.Origin, "log": a.Log, "prev": a.PrevVersion, "canGoBack": a.Prev != "", "oldCopy": a.OldCopy, "moving": a.Moving})
		}
		for _, v := range d.Devices {
			devs = append(devs, map[string]any{"id": v.ID, "name": v.Name, "platform": v.Platform, "model": v.Model, "wireless": v.Wireless, "wifi": v.Wireless || v.OnWifi, "seen": ms(v.LastSeen), "near": time.Since(v.LastSeen) < 11*time.Minute})
		}
		adding := 0
		for _, w := range waiting {
			if strings.HasPrefix(w, "add ") {
				adding++
			}
		}
		ids := 0
		var first time.Time
		for _, t := range d.NewIDs {
			if time.Since(t) < week {
				ids++
				if first.IsZero() || t.Before(first) {
					first = t
				}
			}
		}
		if !first.IsZero() {
			first = first.Add(week)
		}
		out["phoneTip"] = false
		for _, a := range d.Apps {
			if a.Platform == "iOS" && a.Installed && !d.PhoneTip {
				out["phoneTip"] = true
			}
		}
		out["idFree"], out["library"] = ms(first), append([]Saved{}, d.Library...)
		events := d.Events
		if len(events) > 8 {
			events = events[len(events)-8:]
		}
		until := any(nil)
		if time.Now().Before(d.Guard.Until) {
			until = ms(d.Guard.Until)
		}
		remote := map[string]bool{}
		for _, k := range []string{"regenerate", "add", "remove"} {
			remote[k] = !d.NoRemote[k]
		}
		out["apps"], out["devices"], out["adding"], out["fetching"], out["newIds"], out["remote"], out["paid"] = apps, devs, adding, fetching.String(), ids, remote, d.Paid
		out["apple"] = map[string]any{"who": maskEmail(d.AppleID), "stop": d.Guard.Stop, "why": d.Guard.Why, "until": until}
		out["teams"] = map[string]any{"list": append([]Team{}, d.Teams...), "using": d.Team, "at": ms(d.TeamsAt), "watching": !d.TeamWatch.IsZero()}
		out["site"] = map[string]any{"address": d.Server, "user": d.User, "error": d.CheckinError, "last": ms(d.LastCheckin)}
		out["addError"], out["simple"], out["news"] = d.AddError, orElse(d.Simple, "auto"), whatsNew(d)
		out["theme"], out["still"] = orElse(d.Theme, "auto"), d.Still
		out["intro"], out["slim"], out["grid"], out["face"] = !d.NoIntro, d.Slim, d.Grid, faceTime()
		out["server"] = map[string]any{"own": d.SignInOwn, "site": d.SignInSite, "ready": d.signInServer() != "", "here": here && d.SignInOwn == ""}
	})
	return out
}

func serve(l net.Listener) {
	s := &http.Server{Handler: handler(), ReadHeaderTimeout: 10 * time.Second}
	log.Print(s.Serve(l))
}
