package main

// The computer ID. Apple's sign-in wants proof of which computer is asking, made by Apple's own code.
// Axolotl makes it here instead of asking a server: it downloads one small file of Apple's, from macOS, once,
// and runs it inside anisette-server-rs, a separate program (GPL-2.0) that keeps it in a closed-off pretend
// computer and only answers this one. Neither of them ever gets an Apple ID or password.
//
// It has to be the macOS file. Since October 2026 Apple lets an ID made by its Windows code sign in, but then
// won't let it sign apps (-80046).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type pinned struct {
	name string
	size int64
	sum  string
}

// This exact file only: the part of macOS 26.7.1 that makes IDs. The size and fingerprint are Apple's own file's,
// so where it's downloaded from can't change what runs. The build also checks Apple's signature on it.
var (
	coreURL  = "https://sharebin.eu/files/CoreADI.x86_64" // hands the file out to an empty form
	coreFile = pinned{"CoreADI-26.x86_64", 3677696, "4b6b320f08edcf5d65ed1141399b76a8d9323fee2045c577c5d2f30f35a5dae1"}
)

// The kind of ID this version makes. Change it whenever older IDs must be thrown away and made again:
// "macos" IDs were never checked with Apple, and about half of them are refused at sign-in (-29004).
const idKind = "macos2"

var idMaker struct {
	turn sync.Mutex // held while getting ready, which can take minutes the first time

	sync.Mutex // guards the rest, only ever for a moment
	on         bool
	server     string // anisette-server-rs
	seven      string // 7-Zip, to open Apple's installer
	step       string // what it's doing, for the window
	url        string
	cmd        *exec.Cmd
	idle       *time.Timer
}

func idStep(s string) { idMaker.Lock(); idMaker.step = s; idMaker.Unlock() }

func madeHere() (on bool, step, url string) {
	idMaker.Lock()
	defer idMaker.Unlock()
	return idMaker.on, idMaker.step, idMaker.url
}

func coreADI() string { return filepath.Join(home, "id", "CoreADI-26.x86_64") }

func (p pinned) matches(file string) bool {
	st, err := os.Stat(file)
	if err != nil || st.Size() != p.size {
		return false
	}
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)) == p.sum
}

// adoptID turns this on when the pieces came with this copy. Moving over from a sign-in server gives
// the computer a new ID, so Apple needs one new sign-in. Apps and certificates stay as they are.
func adoptID() {
	server, seven, err := findIDTools()
	if err != nil {
		log.Printf("computer ID: %v", err)
		return
	}
	idMaker.Lock()
	idMaker.on, idMaker.server, idMaker.seven = true, server, seven
	idMaker.Unlock()
	moved := false
	store.edit(func(d *Data) {
		if moved = !d.IDHere || d.IDKind != idKind; moved {
			d.IDHere, d.IDKind, d.SignInOwn = true, idKind, ""
		}
	})
	if moved {
		forgetID("Axolotl now makes this computer’s ID in a new way. Sign in once more to finish the change.")
	}
}

// forgetID drops the ID made by another server: each kind only understands its own.
func forgetID(why string) {
	dir := filepath.Join(home, "engine", "PlumeImpactor")
	for _, f := range []string{"anisette", "state.plist", "identifier", "adi.pb"} {
		os.RemoveAll(filepath.Join(dir, f))
	}
	store.edit(func(d *Data) {
		d.Guard.Until, d.Guard.Pauses = time.Time{}, 0
		if d.AppleID != "" && d.Guard.Stop != "locked" {
			d.Guard.Stop, d.Guard.Why, d.Guard.Since = "signin", why, time.Now()
		}
	})
	signIn.set("", "", "")
}

// getCore downloads Apple's file, once.
func getCore() error {
	if coreFile.matches(coreADI()) {
		return nil
	}
	dir := filepath.Dir(coreADI())
	os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := getPinned(coreURL, coreADI(), coreFile); err != nil {
		os.Remove(coreADI())
		return err
	}
	return nil
}

func getPinned(link, to string, p pinned) error {
	off := problem("offline", "Couldn’t download Apple’s sign-in file. Check the internet connection, then try again.")
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	stuck := time.AfterFunc(time.Minute, cancel) // pushed back as long as something arrives
	defer stuck.Stop()
	req, err := http.NewRequestWithContext(ctx, "POST", link, nil)
	if err != nil {
		return err
	}
	idStep("Downloading Apple’s sign-in file, only this once")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("computer ID: %v", err)
		return off
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		log.Printf("computer ID: the download answered %s", r.Status)
		return off
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	buf, got, shown := make([]byte, 256<<10), int64(0), int64(-1)
	for {
		n, e := r.Body.Read(buf)
		stuck.Reset(time.Minute)
		if got += int64(n); got > p.size {
			break
		}
		if _, err := f.Write(buf[:n]); err != nil {
			return problem("file", "There isn’t enough space on this computer for Apple’s sign-in file.")
		}
		if pc := got * 100 / p.size; pc != shown {
			shown = pc
			idStep(fmt.Sprintf("Downloading Apple’s sign-in file, only this once: %d%%", pc))
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			log.Printf("computer ID: %v", e)
			return off
		}
	}
	f.Close()
	if !p.matches(to) {
		return problem("id", "The download wasn’t exactly Apple’s file, so Axolotl didn’t use it. Check for a new version of Axolotl.")
	}
	return nil
}

// makeID gets everything ready and running. It stops by itself after half an hour without use.
func makeID() error {
	idMaker.turn.Lock()
	defer idMaker.turn.Unlock()
	defer idStep("")
	if _, _, u := madeHere(); u != "" && answers(u) {
		restIdle()
		return nil
	}
	stopID()
	if err := getCore(); err != nil {
		return err
	}
	idStep("Starting")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	at := l.Addr().String()
	l.Close()
	c := exec.Command(idMaker.server, "--backend", "macos", "--v3-only", "--binary", coreADI(), "--listen", at)
	c.Dir = home
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "ANISETTE_") {
			c.Env = append(c.Env, e)
		}
	}
	quiet(c)
	said := &tailWriter{}
	c.Stdout, c.Stderr = said, said
	if err := c.Start(); err != nil {
		log.Printf("computer ID: %v", err)
		return problem("id", "The part that makes this computer’s ID couldn’t start. Antivirus software may have removed it. Download Axolotl again.")
	}
	gone := make(chan struct{})
	go func() { c.Wait(); close(gone) }()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); {
		if answers("http://" + at) {
			idMaker.Lock()
			idMaker.url, idMaker.cmd = "http://"+at, c
			idMaker.Unlock()
			restIdle()
			return nil
		}
		select {
		case <-gone:
			end = time.Time{}
		case <-time.After(200 * time.Millisecond):
		}
	}
	c.Process.Kill()
	log.Printf("computer ID: it didn’t start: %s", said)
	return problem("id", "The part that makes this computer’s ID didn’t start. Restart Axolotl, then try again.")
}

func answers(u string) bool {
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	r, err := c.Get(u + "/v3/client_info")
	if err != nil {
		return false
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<14))
	return r.StatusCode == 200 && strings.Contains(string(b), "client_info")
}

func restIdle() {
	idMaker.Lock()
	defer idMaker.Unlock()
	if idMaker.idle != nil {
		idMaker.idle.Stop()
	}
	idMaker.idle = time.AfterFunc(30*time.Minute, stopID)
}

func stopID() {
	idMaker.Lock()
	defer idMaker.Unlock()
	if idMaker.cmd != nil {
		idMaker.cmd.Process.Kill()
	}
	idMaker.cmd, idMaker.url = nil, ""
}

// tailWriter keeps the start of what a program says, for the log.
type tailWriter struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.b) < 2000 {
		t.b = append(t.b, p...)
	}
	return len(p), nil
}

func (t *tailWriter) String() string { t.mu.Lock(); defer t.mu.Unlock(); return string(t.b) }

// tryID is for the build: it gets the ID ready like a real computer would, then runs a check against it.
func tryID(check []string) int {
	server, seven, err := findIDTools()
	if err == nil {
		idMaker.on, idMaker.server, idMaker.seven = true, server, seven
		err = makeID()
	}
	if err != nil {
		fmt.Println("The computer ID isn’t working:", err)
		return 2
	}
	defer stopID()
	_, _, u := madeHere()
	fmt.Println("Apple’s file was downloaded, checked and started.")
	if len(check) == 0 {
		return 0
	}
	c := exec.Command(check[0], append(check[1:], u)...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if c.Run() != nil {
		return 1
	}
	return 0
}
