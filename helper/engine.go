package main

// Runs the signing engine (PlumeImpactor's plumesign, MIT licence), a separate program that talks to
// Apple and to the devices. Axolotl decides when it may run and what it may do.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var enginePath string

func engineEnv() []string {
	dir, tmp := filepath.Join(home, "engine"), filepath.Join(home, "tmp")
	server, team := "", ""
	store.read(func(d *Data) { server, team = d.signInServer(), d.Team })
	if server == "" {
		server = "https://sign-in-server.not-set.invalid" // never the engine's own public default
	}
	drop := map[string]bool{"APPDATA": true, "XDG_CONFIG_HOME": true, "TMPDIR": true, "TMP": true, "TEMP": true, "PLUME_ANISETTE_URL": true, "RUST_LOG": true, "AXOLOTL_TEAM": true, "RUST_BACKTRACE": true}
	env := []string{}
	for _, e := range os.Environ() {
		if k, _, _ := strings.Cut(e, "="); !drop[strings.ToUpper(k)] {
			env = append(env, e)
		}
	}
	return append(env, "APPDATA="+dir, "XDG_CONFIG_HOME="+dir, "TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp, "PLUME_ANISETTE_URL="+server, "AXOLOTL_TEAM="+team, "RUST_LOG=info", "NO_COLOR=1")
}

type engineRun struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	mu    sync.Mutex
	out   strings.Builder
	done  chan struct{}
	err   error
}

var stamp = regexp.MustCompile(`^\[\d{4}-\d\d-\d\d \d\d:\d\d:\d\d [A-Z]+\s+[^\]]*\] `)

// startEngine starts the engine. seen gets every piece of text as it appears, including prompts that
// don't end their line. Nothing written to the engine (passwords, codes) is ever logged.
func startEngine(ctx context.Context, seen func(text string), args ...string) (*engineRun, error) {
	if _, err := os.Stat(enginePath); err != nil {
		return nil, problem("engine", "The signing engine is missing. Download Axolotl again.")
	}
	r := &engineRun{cmd: exec.CommandContext(ctx, enginePath, args...), done: make(chan struct{})}
	r.cmd.Env, r.cmd.Dir = engineEnv(), home
	quiet(r.cmd)
	r.cmd.WaitDelay = 5 * time.Second
	var err error
	if r.stdin, err = r.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	so, err := r.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	se, err := r.cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := r.cmd.Start(); err != nil {
		return nil, problem("engine", "The signing engine couldn’t start: "+err.Error())
	}
	var wg sync.WaitGroup
	for _, p := range []io.Reader{so, se} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			br := bufio.NewReader(p)
			buf := make([]byte, 4096)
			for {
				n, err := br.Read(buf)
				if n > 0 {
					t := string(buf[:n])
					r.mu.Lock()
					if r.out.Len() < 1<<20 {
						r.out.WriteString(t)
					}
					r.mu.Unlock()
					if seen != nil {
						seen(t)
					}
				}
				if err != nil {
					return
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		r.err = r.cmd.Wait()
		close(r.done)
	}()
	return r, nil
}

func (r *engineRun) say(line string) { io.WriteString(r.stdin, line+"\n") }

func (r *engineRun) output() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ls := strings.Split(strings.ReplaceAll(r.out.String(), "\r", ""), "\n")
	for i, l := range ls {
		ls[i] = stamp.ReplaceAllString(l, "")
	}
	return strings.TrimSpace(strings.Join(ls, "\n"))
}

// engine runs one command to the end.
func engine(limit time.Duration, seen func(string), args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	r, err := startEngine(ctx, seen, args...)
	if err != nil {
		return "", err
	}
	r.stdin.Close()
	<-r.done
	out := noteTeams(r.output())
	if ctx.Err() != nil {
		return out, problem("away", "That took too long. Check that the device is on and connected.")
	}
	if r.err != nil {
		var ee *exec.ExitError
		if !errors.As(r.err, &ee) {
			return out, problem("engine", r.err.Error())
		}
		p := explain(out)
		log.Printf("engine %s failed (%s): %s", args[0], p.Kind, p.Msg)
		return out, p
	}
	return out, nil
}

// wakeServer waits for your sign-in server before Apple is involved: on free hosting it sleeps when unused.
var wakeServer = func() error {
	server, own := "", ""
	store.read(func(d *Data) { server, own = d.signInServer(), d.SignInOwn })
	if on, _, _ := madeHere(); on && own == "" {
		return makeID()
	}
	if server == "" || allowLocalHTTP {
		return nil
	}
	for end := time.Now().Add(3 * time.Minute); time.Now().Before(end); time.Sleep(5 * time.Second) {
		c := http.Client{Timeout: 90 * time.Second}
		if r, err := c.Get(server + "/v3/client_info"); err == nil {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
			r.Body.Close()
			if r.StatusCode == 200 && strings.Contains(string(b), "client_info") {
				return nil
			}
		}
	}
	return problem("asleep", "Your sign-in server isn’t answering. Check that it’s running, then try again. Apple wasn’t contacted.")
}

var (
	appleTurn sync.Mutex
	pause     = func(d time.Duration) { time.Sleep(d) }
)

// withApple is the only way to run a command that contacts Apple: one at a time, spaced out,
// and only while the guard allows it.
func withApple(f func() (string, error)) (string, error) {
	appleTurn.Lock()
	defer appleTurn.Unlock()
	var err error
	var wait time.Duration
	store.read(func(d *Data) {
		switch err = d.Guard.allowed(time.Now()); {
		case err != nil:
		case d.AppleID == "":
			err = problem("signin", "Sign in to your Apple ID in Axolotl on your computer first.")
		case d.signInServer() == "":
			err = problem("server", "Axolotl doesn’t have a sign-in server yet.")
		}
		wait = appleGap - time.Since(d.Guard.LastApple)
	})
	if err != nil {
		return "", err
	}
	if err := wakeServer(); err != nil {
		return "", err
	}
	if wait > 0 {
		pause(wait)
	}
	out, err := f()
	kind := ""
	if err != nil {
		kind = kindOf(err)
	}
	if kind == "password" { // a saved session was refused; only the person can fix that
		kind, err = "signin", problem("signin", msgSignIn)
	}
	switch kind {
	case "", "locked", "signin", "busy", "server":
		store.edit(func(d *Data) {
			if d.Guard.saw(kind, time.Now()); kind == "locked" {
				d.Guard.lock(d.AppleID)
			}
		})
	default:
		store.edit(func(d *Data) { d.Guard.LastApple = time.Now() })
	}
	return out, err
}
