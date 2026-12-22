package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pin(name, body string) pinned {
	h := sha256.Sum256([]byte(body))
	return pinned{name, int64(len(body)), hex.EncodeToString(h[:])}
}

func TestComputerIDIsMadeHere(t *testing.T) {
	setup(t)
	body, asked := "installer", 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked++; w.Write([]byte(body)) }))
	defer srv.Close()
	wasURL, wasFile := coreURL, coreFile
	coreURL, coreFile = srv.URL, pin("core", body)
	tools := t.TempDir()
	for _, n := range []string{"anisette-server", "7zz"} {
		copyFile(enginePath, filepath.Join(tools, n), 0o755)
	}
	t.Setenv("AXOLOTL_TOOLS", tools)
	defer func() {
		stopID()
		idMaker.on = false
		coreURL, coreFile = wasURL, wasFile
	}()

	// someone who used a server before, signed in
	old := filepath.Join(home, "engine", "PlumeImpactor", "anisette", "x")
	keep := filepath.Join(home, "engine", "PlumeImpactor", "keys")
	os.MkdirAll(old, 0o700)
	os.MkdirAll(keep, 0o700)
	store.edit(func(d *Data) { d.AppleID = "me@example.com" })
	adoptID()
	if store.d.SignInOwn != "" || store.d.AppleID == "" || store.d.Guard.Stop != "signin" {
		t.Fatal("didn't move over from the server")
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("kept the other server's ID")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("lost the certificate keys")
	}
	if err := makeID(); err != nil {
		t.Fatal(err)
	}
	u := store.d.signInServer()
	if !strings.HasPrefix(u, "http://127.0.0.1:") || !strings.Contains(strings.Join(engineEnv(), "\n"), "PLUME_ANISETTE_URL="+u) {
		t.Fatal(u)
	}
	stopID()
	if err := makeID(); err != nil || asked != 1 {
		t.Fatal("downloaded again", err, asked)
	}
	if l, _ := os.ReadDir(filepath.Dir(coreADI())); len(l) != 1 {
		t.Fatal("left big files behind", l)
	}
	store.edit(func(d *Data) { d.Guard.Stop = "" })
	adoptID() // the next start changes nothing
	if store.d.Guard.Stop != "" {
		t.Fatal("asked for another sign-in")
	}
	// someone with the older kind of ID gets a new one, and signs in once more
	os.MkdirAll(old, 0o700)
	store.edit(func(d *Data) { d.IDKind = "macos" })
	adoptID()
	if _, err := os.Stat(old); err == nil || store.d.Guard.Stop != "signin" {
		t.Fatal("kept the older kind of ID")
	}
	// a changed file is never used
	stopID()
	os.Remove(coreADI())
	body = "something"
	if err := makeID(); kindOf(err) != "id" {
		t.Fatal(err)
	}
}

func TestCancelledSignInNeverContinues(t *testing.T) {
	setup(t)
	hold, was := make(chan bool), wakeServer
	defer func() { wakeServer = was }()
	wakeServer = func() error { <-hold; return nil }
	signIn.start("old@example.com", "right password")
	time.Sleep(50 * time.Millisecond) // let it reach the wait
	signIn.stop()
	signIn.start("me@example.com", "right password")
	close(hold)
	until(t, "code", stage("code"))
	if calls("old@example.com") != 0 || calls("account login") != 1 {
		t.Fatal("the cancelled sign-in went ahead")
	}
	signIn.stop()
	until(t, "engine gone", func() bool { signIn.mu.Lock(); defer signIn.mu.Unlock(); return signIn.run == nil })
	appleTurn.Lock()
	appleTurn.Unlock()
}
