package main

// Talks to the Axolotl website: tells it what's installed and picks up requests. The website never gets
// the Apple ID, its password, certificates or the session.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"
)

const every = 30 * time.Second

var pokes = make(chan struct{}, 1)

// poke tells the website about a change right away instead of at the next round.
func poke() {
	select {
	case pokes <- struct{}{}:
	default:
	}
}

func siteAddress(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && u.Hostname() == "127.0.0.1")) {
		return "", problem("input", "Use your Axolotl website’s address, starting with https://")
	}
	return u.Scheme + "://" + u.Host, nil
}

func post(address, token string, body, into any) (int, error) {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", address, bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	c := http.Client{Timeout: 90 * time.Second, // free hosting can take a minute to wake up
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer r.Body.Close()
	return r.StatusCode, json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(into)
}

func link(server, code string) error {
	server, err := siteAddress(server)
	if err != nil {
		return err
	}
	var got struct{ Token, User, Error string }
	status, err := post(server+"/api/agent/pair", "", map[string]string{"code": code, "hostname": hostName()}, &got)
	if status == 0 {
		return problem("input", "Couldn’t reach that website. Check the address. Free hosting can take a minute to wake up.")
	}
	if got.Error != "" {
		return problem("input", got.Error)
	}
	if status != 200 || err != nil || got.Token == "" {
		return problem("input", fmt.Sprintf("That address didn’t answer like an Axolotl website (%d).", status))
	}
	store.edit(func(d *Data) { d.Server, d.Token, d.User, d.CheckinError = server, got.Token, got.User, "" })
	poke()
	return nil
}

func unlink() {
	server, token := "", ""
	store.edit(func(d *Data) {
		server, token = d.Server, d.Token
		d.Server, d.Token, d.User, d.SignInSite, d.CheckinError = "", "", "", "", ""
	})
	if token != "" {
		var x any
		post(server+"/api/agent/unlink", token, map[string]string{}, &x)
	}
}

func ms(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

func report(d *Data, busy bool) map[string]any {
	apps, devices, prefs := []any{}, []any{}, map[string]any{}
	for _, a := range d.Apps {
		src := "file"
		if a.SourceURL != "" {
			src = "link"
		}
		apps = append(apps, map[string]any{"id": a.ID, "name": a.Name, "device": a.Device, "platform": a.Platform, "lastSuccess": ms(a.LastSuccess), "expiresAt": ms(a.Expires),
			"lastResult": a.LastResult, "lastError": a.LastError, "running": a.Running, "step": a.Step, "version": a.Version, "build": a.Build, "log": a.Log, "type": "ipa", "source": src,
			"bundleId": a.Bundle, "removedExtensions": a.Extensions})
		prefs[a.ID] = map[string]bool{"auto": !a.AutoOff}
	}
	for _, v := range d.Devices {
		devices = append(devices, map[string]any{"name": v.Name, "udid": v.ID, "platform": v.Platform, "model": niceModel(v.Model)})
	}
	apple := map[string]any{"signedIn": d.AppleID != "", "who": maskEmail(d.AppleID), "stop": d.Guard.Stop, "why": d.Guard.Why, "until": nil}
	if time.Now().Before(d.Guard.Until) {
		apple["until"] = ms(d.Guard.Until)
	}
	out := map[string]any{"hostname": hostName(), "interval": int(every / time.Second), "busy": busy, "apps": apps, "devices": devices, "events": d.Events, "apple": apple,
		"os": runtime.GOOS, "version": version, "signInServer": d.signInServer() != "", "remote": map[string]bool{"regenerate": !d.NoRemote["regenerate"], "add": !d.NoRemote["add"], "remove": !d.NoRemote["remove"]}}
	if d.PrefsDirty {
		out["prefs"] = prefs
	}
	return out
}

func checkin() {
	var body map[string]any
	var server, token string
	sent := 0
	busy, waiting := working()
	store.read(func(d *Data) {
		server, token, sent = d.Server, d.Token, min(len(d.Events), 20)
		if token != "" {
			body = report(d, busy || len(waiting) > 0)
			body["events"] = append([]string{}, d.Events[:sent]...)
			b, _ := json.Marshal(body) // a private copy: other jobs go on changing the original
			body = nil
			json.Unmarshal(b, &body)
		}
	})
	if token == "" {
		return
	}
	var got struct {
		Commands     []struct{ Action, ID, URL, Device string }
		Prefs        map[string]struct{ Auto *bool }
		SignInServer *string
	}
	status, err := post(server+"/api/agent/checkin", token, body, &got)
	if status != 200 || err != nil {
		msg := "Couldn’t reach the website. Axolotl keeps your apps running without it."
		if status == 401 {
			msg = "This computer isn’t linked any more. Link it again."
		}
		store.edit(func(d *Data) { d.CheckinError = msg })
		return
	}
	store.edit(func(d *Data) {
		if d.Token != token {
			return
		}
		d.LastCheckin, d.CheckinError = time.Now(), ""
		d.Events = append([]string{}, d.Events[min(sent, len(d.Events)):]...)
		if body["prefs"] != nil {
			d.PrefsDirty = false
		}
		if !d.PrefsDirty {
			for id, p := range got.Prefs {
				if a := d.app(id); a != nil && p.Auto != nil {
					a.AutoOff = !*p.Auto
				}
			}
		}
		if got.SignInServer != nil {
			if s, err := checkSignInServer(*got.SignInServer); err == nil {
				d.SignInSite = s
			} else {
				d.SignInSite = ""
			}
		}
	})
	for _, c := range got.Commands {
		obey(c.Action, c.ID, c.URL, c.Device)
	}
}

// obey carries out what the website asked for, if this computer allows it.
func obey(action, id, link, device string) {
	off := func(k string) (v bool) { store.read(func(d *Data) { v = d.NoRemote[k] }); return }
	switch action {
	case "addipa":
		if off("add") {
			store.event("Blocked: the website asked to add an app, but this computer only allows that from the Axolotl app")
		} else if u, err := url.Parse(link); err != nil || !secureURL(u) {
			store.event("Blocked: app links from the website must start with https://")
		} else {
			askAdd(link, device, nil)
		}
	case "remove":
		if off("remove") {
			store.event("Blocked: the website asked to remove an app, but this computer only allows that from the Axolotl app")
		} else {
			removeApp(id)
		}
	case "refresh", "update":
		if off("regenerate") {
			store.event("Blocked: the website asked to regenerate, but this computer only allows that from the Axolotl app")
			return
		}
		store.read(func(d *Data) {
			for _, a := range d.Apps {
				if id == "all" || a.ID == id {
					askFor(a.ID, opts{Redownload: action == "update"})
				}
			}
		})
	}
	poke()
}

func siteLoop() {
	for {
		checkin()
		select {
		case <-pokes:
			time.Sleep(400 * time.Millisecond) // let a few changes gather
		case <-time.After(every):
		}
	}
}

func scanLoop() {
	for {
		scan()
		time.Sleep(5 * time.Minute)
	}
}
