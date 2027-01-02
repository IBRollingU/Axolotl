package main

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Pairable struct {
	Name  string `json:"name"`
	Model string `json:"model"`
	IP    string `json:"-"`
	Port  int    `json:"-"`
	Key   string `json:"key"`
	Done  bool   `json:"done"` // this computer is already paired with it
}

var (
	lookFor  = browse // replaced in tests
	scanning sync.Mutex
	pairable struct {
		sync.Mutex
		list []Pairable
	}
	udidRe = regexp.MustCompile("(?m)^UDID: `([^`]+)`")
	usbRe  = regexp.MustCompile(`(?m)^([0-9A-Fa-f][0-9A-Fa-f-]{20,})\s*\((USB|Network)\)`)
	tags   = map[string]string{} // Bonjour tag -> device id, so the engine isn't asked twice
)

func platformOf(model string) string {
	if strings.HasPrefix(model, "AppleTV") {
		return "tvOS"
	}
	return "iOS"
}

// scan looks for Apple TVs on the network and for iPhones and iPads on a cable.
func scan() {
	scanning.Lock() // a second request waits its turn rather than using an old answer
	defer scanning.Unlock()
	var wg sync.WaitGroup
	var fresh, ready []service
	wg.Add(2)
	go func() { defer wg.Done(); fresh = lookFor(svcPairing, 4*time.Second) }()
	go func() { defer wg.Done(); ready = lookFor(svcPaired, 4*time.Second) }()
	wg.Wait()
	list := []Pairable{}
	for _, s := range fresh {
		name := s.txt("name")
		if name == "" {
			name = s.Name
		}
		list = append(list, Pairable{Name: name, Model: s.txt("model"), IP: s.IP, Port: s.Port, Key: s.IP + ":" + strconv.Itoa(s.Port)})
	}

	for _, s := range ready {
		id := s.txt("identifier")
		if id == "" {
			continue
		}
		for _, tag := range s.TXT["authtag"] {
			udid := tags[id+"|"+tag]
			if udid == "" && havePairings() {
				if out, err := engine(15*time.Second, nil, "check", "find-pairing", "--identifier", id, "--auth-tag", tag); err == nil {
					if m := udidRe.FindStringSubmatch(out); m != nil {
						udid = m[1]
						tags[id+"|"+tag] = udid
					}
				}
			}
			if udid != "" {
				noteWireless(udid, s.IP, s.Port)
				break
			}
		}
	}
	store.read(func(d *Data) { // after the loop above, so addresses are up to date
		for i := range list {
			for _, v := range d.Devices {
				if v.Wireless && ((v.ip != "" && v.ip == list[i].IP) || v.Name == list[i].Name) {
					list[i].Done = true
				}
			}
		}
	})
	pairable.Lock()
	pairable.list = list
	pairable.Unlock()
	scanCable()
}

func pairDir() string { return filepath.Join(home, "engine", "PlumeImpactor", "pairing_files") }

func havePairings() bool {
	l, _ := filepath.Glob(filepath.Join(pairDir(), "*.plist"))
	return len(l) > 0
}

func pairInfo(udid string) (name, model string) {
	b, err := os.ReadFile(filepath.Join(pairDir(), filepath.Base(udid)+".json"))
	if err != nil {
		return
	}
	var v struct{ Name, Model string }
	json.Unmarshal(b, &v)
	return v.Name, v.Model
}

func noteWireless(udid, ip string, port int) {
	name, model := pairInfo(udid)
	if name == "" {
		name = "Apple TV"
	}
	addDevice(Device{ID: udid, Name: name, Model: model, Platform: platformOf(model), Wireless: true, ip: ip, port: port})
}

func addDevice(n Device) {
	n.LastSeen = time.Now()
	store.edit(func(d *Data) {
		if v := d.device(n.ID); v != nil {
			if n.Model == "" {
				n.Model, n.Platform = v.Model, v.Platform
			}
			*v = n
			for _, a := range d.Apps {
				if a.DeviceID == n.ID {
					a.Device = n.Name
				}
			}
		} else {
			d.Devices = append(d.Devices, &n)
		}
	})
}

func scanCable() {
	trouble := ""
	defer func() {
		cable.Lock()
		cable.trouble = trouble
		cable.Unlock()
	}()
	out, err := engine(20*time.Second, nil, "device-id")
	if err != nil || !usbRe.MatchString(out) {
		plugged, running := phonePlugged(), appleUSB()
		trouble = unseen(plugged, running)
		lookAtPhones(plugged, running, appleAppHere, openAppleDevices)
		return // nothing plugged in, or Apple’s USB part isn’t there
	}
	lookAtPhones(true, true, nil, nil)
	for _, m := range usbRe.FindAllStringSubmatch(out, -1) {
		known := false
		store.edit(func(d *Data) {
			if v := d.device(m[1]); v != nil && v.Model != "" && !v.Wireless {
				v.LastSeen, v.OnWifi, known = time.Now(), m[2] == "Network", true
			}
		})
		if known {
			continue
		}
		info, err := engine(20*time.Second, nil, "device-info", "-u", m[1], "-x")
		i := strings.Index(info, "<?xml")
		if err != nil || i < 0 {
			trouble = cableTrouble(info)
			log.Printf("a device on a cable isn't ready: %s", tail(strings.TrimSpace(info), 600))
			continue
		}
		v, err := parsePlist([]byte(info[i:]))
		if err != nil {
			continue
		}
		model := pstr(v, "ProductType")
		addDevice(Device{ID: m[1], Name: orElse(pstr(v, "DeviceName"), "iPhone"), Model: model, Platform: platformOf(model), OnWifi: m[2] == "Network"})
	}
}

// unseen explains an iPhone or iPad that the computer knows is plugged in but Apple's USB part doesn't offer.
func unseen(plugged, running bool) string {
	switch {
	case !plugged:
		return ""
	case !running:
		return "Your device is plugged in, but Windows can’t talk to it yet. It needs Apple’s driver, or the Apple Devices app open."
	}
	return "Your device is plugged in, but not ready yet. Unlock it and press Trust. If nothing appears on it, unplug it and plug it back in."
}

// appleUSB says whether Apple's USB part is answering on this computer.
func appleUSB() bool {
	if osName != "Windows" {
		return true
	}
	c, err := net.DialTimeout("tcp", "127.0.0.1:27015", time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

var cable struct {
	sync.Mutex
	trouble string // why something that's plugged in can't be used yet
}

func cableTrouble(out string) string {
	l := strings.ToLower(out)
	switch {
	case strings.Contains(l, "passwordprotected") || strings.Contains(l, "password protected"):
		return "Your device is locked. Unlock it and leave it on its Home Screen."
	case strings.Contains(l, "userdenied") || strings.Contains(l, "user denied"):
		return "Your device was told not to trust this computer. Unplug it, plug it back in and press Trust."
	case strings.Contains(l, "pairrecord") || strings.Contains(l, "pair record") || strings.Contains(l, "pairing") || strings.Contains(l, "invalidhostid"):
		if osName == "Windows" {
			return "Your device is plugged in, but Windows hasn’t finished trusting it. Open the Apple Devices app, select it there, then press Trust on the device."
		}
		return "Your device is plugged in, but macOS hasn’t finished trusting it. Open Finder, select it in the sidebar and press Trust there, then press Trust on the device."
	}
	return "Your device is plugged in but isn’t answering properly. Unlock it, unplug it and plug it back in. The details are in Axolotl’s log."
}

func orElse(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---------- pairing an Apple TV ----------

type Pairing struct {
	mu     sync.Mutex
	Stage  string // "", "working", "pin", "checking", "done", "failed"
	Name   string
	Error  string
	run    *engineRun
	cancel context.CancelFunc
}

var pairing Pairing

func (p *Pairing) set(stage, msg string) {
	p.mu.Lock()
	p.Stage, p.Error = stage, msg
	p.mu.Unlock()
}

func (p *Pairing) view() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return map[string]any{"stage": p.Stage, "name": p.Name, "error": p.Error}
}

func (p *Pairing) start(key string) error {
	var t *Pairable
	pairable.Lock()
	for i := range pairable.list {
		if pairable.list[i].Key == key {
			c := pairable.list[i]
			t = &c
		}
	}
	pairable.Unlock()
	if t == nil {
		return problem("input", "That Apple TV isn’t showing its pairing screen any more. On the Apple TV open Settings, Remotes and Devices, Remote App and Devices.")
	}
	p.mu.Lock()
	if p.Stage == "working" || p.Stage == "pin" || p.Stage == "checking" {
		p.mu.Unlock()
		return problem("input", "Pairing is already going.")
	}
	p.Stage, p.Name, p.Error = "working", t.Name, ""
	p.mu.Unlock()
	go p.conversation(*t)
	return nil
}

func (p *Pairing) conversation(t Pairable) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	before := map[string]time.Time{}
	files, _ := filepath.Glob(filepath.Join(pairDir(), "*.plist"))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			before[f] = st.ModTime()
		}
	}
	var text strings.Builder
	var mu sync.Mutex
	asked := false
	r, err := startEngine(ctx, func(s string) {
		mu.Lock()
		defer mu.Unlock()
		text.WriteString(s)
		if !asked && strings.Contains(text.String(), "Enter PIN:") {
			asked = true
			p.set("pin", "")
		}
	}, "pair", "--ip", t.IP, "--port", strconv.Itoa(t.Port), "--host", "Axolotl on "+hostName())
	if err != nil {
		p.set("failed", err.Error())
		return
	}
	p.mu.Lock()
	p.run, p.cancel = r, cancel
	p.mu.Unlock()
	<-r.done
	p.mu.Lock()
	p.run, p.cancel = nil, nil
	stopped := p.Stage == ""
	p.mu.Unlock()
	if stopped {
		return
	}
	if r.err != nil {
		out, msg := r.output(), "Pairing didn’t work. Leave the Apple TV on its pairing screen and try again."
		if ctx.Err() != nil {
			msg = "The code wasn’t entered in time. Try again."
		} else if strings.Contains(out, "wrong PIN") {
			msg = "That code wasn’t right. Try again with the new code on the Apple TV."
		} else if strings.Contains(out, "rejected pairing") {
			msg = "The Apple TV refused. Wait a minute, open its pairing screen again and retry."
		}
		p.set("failed", msg)
		return
	}
	p.set("checking", "")
	udid := ""
	files, _ = filepath.Glob(filepath.Join(pairDir(), "*.plist"))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && !st.ModTime().Equal(before[f]) {
			udid = strings.TrimSuffix(filepath.Base(f), ".plist")
		}
	}
	if udid == "" {
		p.set("failed", "The Apple TV paired but its details weren’t saved. Try again.")
		return
	}
	name, model := pairInfo(udid)
	addDevice(Device{ID: udid, Name: orElse(name, t.Name), Model: model, Platform: platformOf(orElse(model, "AppleTV")), Wireless: true, ip: t.IP})
	store.event("Paired %s with this computer", orElse(name, t.Name))
	p.set("done", "")
	for i := 0; i < 4; i++ { // the address for installing appears a few seconds after pairing
		scan()
		found := false
		store.read(func(d *Data) { v := d.device(udid); found = v != nil && v.port > 0 })
		if found {
			break
		}
		time.Sleep(2 * time.Second)
	}
	wake()
}

func (p *Pairing) pin(code string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil || p.Stage != "pin" {
		return problem("input", "The Apple TV isn’t waiting for a code.")
	}
	if code = strings.ReplaceAll(strings.TrimSpace(code), " ", ""); !codeRe.MatchString(code) {
		return problem("input", "The code is 6 numbers.")
	}
	p.Stage = "working"
	p.run.say(code)
	return nil
}

func (p *Pairing) stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel != nil {
		p.cancel()
	}
	p.Stage, p.Error = "", ""
}
