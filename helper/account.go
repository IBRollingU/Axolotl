package main

// Signing in to an Apple ID. The email, password and code are typed into Axolotl's own window on this
// computer and go straight to the engine's input. They are never saved, logged or sent to the website.

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type SignIn struct {
	mu     sync.Mutex
	Stage  string // "", "working", "code", "sms", "done", "failed"
	Error  string
	Kind   string
	run    *engineRun
	cancel context.CancelFunc
	email  string
	turn   int // which sign-in this is, so one that was cancelled never continues
}

var signIn SignIn

var codeRe = regexp.MustCompile(`^\d{6}$`)

func (s *SignIn) set(stage, kind, msg string) {
	s.mu.Lock()
	s.Stage, s.Kind, s.Error = stage, kind, msg
	s.mu.Unlock()
}

func (s *SignIn) view() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, step, _ := madeHere()
	return map[string]any{"stage": s.Stage, "error": s.Error, "kind": s.Kind, "step": step, "email": maskEmail(s.email)}
}

func (s *SignIn) start(email, password string) error {
	email = strings.TrimSpace(email)
	if email == "" || password == "" || strings.ContainsAny(email+password, "\r\n") {
		return problem("input", "Enter your Apple ID email and password.")
	}
	if !strings.Contains(email, "@") && strings.Trim(email, "+0123456789 ()-") != "" { // some Apple IDs are phone numbers
		return problem("input", "Type the whole email, with the part after the @.")
	}
	var err error
	store.edit(func(d *Data) {
		if d.signInServer() == "" {
			err = problem("server", "Axolotl needs its sign-in server first.")
		} else {
			err = d.Guard.maySignIn(email, time.Now())
		}
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.Stage == "working" || s.Stage == "code" || s.Stage == "sms" {
		s.mu.Unlock()
		return problem("input", "A sign-in is already going.")
	}
	s.Stage, s.Error, s.Kind, s.email = "working", "", "", email
	s.turn++
	turn := s.turn
	s.mu.Unlock()
	go s.conversation(turn, email, password)
	return nil
}

// over says whether this sign-in was cancelled, or replaced by a newer one.
func (s *SignIn) over(turn int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turn != turn || s.Stage == ""
}

func (s *SignIn) conversation(turn int, email, password string) {
	appleTurn.Lock()
	defer appleTurn.Unlock()
	if s.over(turn) {
		return
	}
	err := wakeServer()
	if s.over(turn) { // getting ready can take minutes
		return
	}
	if err != nil {
		s.set("failed", kindOf(err), err.Error())
		return
	}
	s.attempt(turn, email, password, 1)
}

func (s *SignIn) attempt(turn int, email, password string, try int) {
	secret := password
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	var mu sync.Mutex
	var text strings.Builder
	at, sentPassword := 0, false
	var r *engineRun
	ready := make(chan struct{})
	seen := func(t string) {
		<-ready
		mu.Lock()
		defer mu.Unlock()
		text.WriteString(t)
		rest := text.String()[at:]
		next := func(marker string) bool {
			if i := strings.Index(rest, marker); i >= 0 {
				at += i + len(marker)
				rest = rest[i+len(marker):]
				return true
			}
			return false
		}
		if !sentPassword && next("Enter password:") { // once, and only once
			sentPassword = true
			r.say(password)
			password = ""
		}
		if next("Enter the code sent via SMS") {
			s.set("sms", "", "")
		} else if next("Enter the code sent to your device") {
			s.set("code", "sms-ok", "")
		} else if next("Enter 2FA code") {
			s.set("code", "", "")
		}
	}
	dropOldIDs()
	r, err := startEngine(ctx, seen, "account", "login", "-u", email)
	close(ready)
	if err != nil {
		s.set("failed", kindOf(err), err.Error())
		return
	}
	s.mu.Lock()
	s.run, s.cancel = r, cancel
	s.mu.Unlock()
	<-r.done
	s.mu.Lock()
	s.run, s.cancel = nil, nil
	cancelled := s.Stage == ""
	s.mu.Unlock()
	if cancelled {
		store.edit(func(d *Data) { d.Guard.LastApple = time.Now() })
		return
	}
	if r.err == nil {
		old := ""
		store.edit(func(d *Data) {
			old = d.AppleID
			d.Guard.saw("", time.Now())
			d.AppleID = email
			if !strings.EqualFold(old, email) { // a different team signs differently, so every app installs afresh
				d.Paid, d.Team, d.Teams, d.TeamsAt, d.TeamWatch = false, "", nil, time.Time{}, time.Time{}
				d.NewIDs = map[string]time.Time{}
				for _, a := range d.Apps {
					a.Installed, a.Moving = false, false
				}
			}
			for _, a := range d.Apps { // give apps that were waiting for this a clean start
				if a.ErrorKind == "signin" || a.ErrorKind == "locked" || a.ErrorKind == "busy" || a.ErrorKind == "server" {
					a.Fails, a.LastTry = 0, time.Time{}
				}
			}
		})
		s.set("done", "", "")
		store.event("Signed in to an Apple ID on this computer")
		wake()
		return
	}
	out := r.output()
	p := explain(out)
	log.Printf("sign-in stopped (%s): %s", p.Kind, tail(strings.ReplaceAll(out, email, "(your email)"), 700))
	if p.Kind == "server" && !strings.Contains(out, "SRP error") && ctx.Err() == nil {
		// The computer ID is fetched before the password is sent, so Apple hasn't seen a sign-in. Small
		// servers often need a second go, so trying again is safe here, and nowhere else.
		if try < 3 {
			pause(15 * time.Second)
			if !s.over(turn) {
				s.attempt(turn, email, secret, try+1)
			}
			return
		}
		store.edit(func(d *Data) { d.Guard.LastApple = time.Now() })
		s.set("failed", p.Kind, p.Msg)
		return
	}
	if ctx.Err() != nil {
		p = problem("slow", "That took too long, so the sign-in was stopped. Nothing was tried again.")
	}
	store.edit(func(d *Data) {
		switch p.Kind {
		case "password", "code", "email", "refused", "blocked", "sms", "locked":
			d.Guard.refused(email, time.Now())
		}
		if p.Kind != "locked" {
			d.Guard.saw(p.Kind, time.Now())
			return
		}
		p = problem("locked", lockedMsg(email))
		d.Guard.LastApple = time.Now()
		if strings.EqualFold(email, d.AppleID) { // the one that's signed in: renewing stops too
			d.Guard.saw("locked", time.Now())
		}
	})
	s.set("failed", p.Kind, p.Msg)
}

func (s *SignIn) reply(code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == nil || (s.Stage != "code" && s.Stage != "sms") {
		return problem("input", "There’s no sign-in waiting for a code.")
	}
	if code != "sms" {
		if code = strings.ReplaceAll(strings.TrimSpace(code), " ", ""); !codeRe.MatchString(code) {
			return problem("input", "The code is 6 numbers.")
		}
	} else if s.Kind != "sms-ok" {
		return problem("input", "Apple didn’t offer a text message for this account.")
	}
	s.Stage, s.Kind = "working", ""
	s.run.say(code)
	return nil
}

func (s *SignIn) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	s.Stage, s.Error, s.Kind = "", "", ""
}

// signOut forgets the session. The computer's identity stays, so signing in again doesn't look like a
// brand-new computer to Apple.
func signOut() error {
	email := ""
	store.read(func(d *Data) { email = d.AppleID })
	if email == "" {
		return nil
	}
	if _, err := engine(time.Minute, nil, "account", "logout", "-u", email); err != nil {
		// make sure the session is gone even if the engine can't do it
		if e := os.Remove(filepath.Join(home, "engine", "PlumeImpactor", "accounts.json")); e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	store.edit(func(d *Data) {
		d.Guard.leave()
		d.AppleID, d.Paid = "", false
	})
	signIn.set("", "", "")
	return nil
}

// dropOldIDs removes computer IDs made without a serial number, which is how they were made before Apple's change
// in December 2026. Apple may refuse them with an error that reads like a wrong email. Only when nobody is signed
// in, because a working session depends on its ID.
func dropOldIDs() {
	free := false
	store.read(func(d *Data) { free = d.AppleID == "" || d.Guard.Stop == "signin" })
	if !free {
		return
	}
	files, _ := filepath.Glob(filepath.Join(home, "engine", "PlumeImpactor", "anisette", "*", "state.plist"))
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && !strings.Contains(string(b), "<key>serial</key>") {
			os.RemoveAll(filepath.Dir(f))
			log.Print("computer ID: removed one from before Apple's change")
		}
	}
}

// removeAccount takes everything about the Apple ID off this computer, including the computer's ID, so the next
// sign-in starts like the first one. It works when nobody is signed in too. The count of refused passwords stays,
// or this would be a way around the wait that keeps accounts from being locked. The signing key stays as well:
// without it every app would need a new certificate, and there are only a few.
func removeAccount() error {
	busy := false
	store.read(func(d *Data) {
		for _, a := range d.Apps {
			busy = busy || a.Running
		}
	})
	if busy || !appleTurn.TryLock() {
		return problem("input", "Axolotl is talking to Apple. Wait until it’s finished, then try again.")
	}
	defer appleTurn.Unlock()
	f := filepath.Join(home, "engine", "PlumeImpactor", "accounts.json")
	if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
		return err
	}
	store.edit(func(d *Data) {
		d.Guard.leave()
		d.AppleID, d.Paid, d.Team, d.Teams, d.TeamsAt, d.TeamWatch = "", false, "", nil, time.Time{}, time.Time{}
		for _, a := range d.Apps { // signed afresh after the next sign-in
			a.Installed, a.Moving = false, false
		}
	})
	until, pauses := time.Time{}, 0
	store.read(func(d *Data) { until, pauses = d.Guard.Until, d.Guard.Pauses })
	forgetID("")
	store.edit(func(d *Data) { d.Guard.Until, d.Guard.Pauses = until, pauses }) // a pause Apple asked for still counts
	store.event("Removed the Apple ID from this computer")
	return nil
}

type Cert struct {
	Name   string `json:"name"`
	Serial string `json:"serial"`
	From   string `json:"from"`
	Ours   bool   `json:"ours"`
}

var certRe = regexp.MustCompile("- `([^`]*)` with the serial number `([^`]*)`, status `[^`]*`, inuse `(\\d)`, expires `[^`]*`, from the machine named `([^`]*)`")

func listCerts() ([]Cert, error) {
	out, err := withApple(func() (string, error) {
		email := ""
		store.read(func(d *Data) { email = d.AppleID })
		return engine(2*time.Minute, nil, "certificate", "list", "-u", email)
	})
	if err != nil {
		return nil, err
	}
	certs := []Cert{}
	for _, m := range certRe.FindAllStringSubmatch(out, -1) {
		certs = append(certs, Cert{m[1], m[2], m[4], m[3] == "1"})
	}
	return certs, nil
}
