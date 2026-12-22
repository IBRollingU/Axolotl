package main

import (
	"log"
	"os"
	"runtime/debug"
	"sync"
	"time"
)

// One worker does all signing and installing, in order. Requests from the window, the website and the
// daily check all end up in this line, and asking twice for the same thing counts once.

type task struct {
	key string
	run func()
}

var line struct {
	sync.Mutex
	tasks []task
	busy  bool
}
var bell = make(chan struct{}, 1)

func enqueue(key string, run func()) {
	line.Lock()
	defer line.Unlock()
	for _, t := range line.tasks {
		if t.key == key {
			return
		}
	}
	line.tasks = append(line.tasks, task{key, run})
	wake()
}

func wake() {
	select {
	case bell <- struct{}{}:
	default:
	}
}

func working() (busy bool, waiting []string) {
	line.Lock()
	defer line.Unlock()
	for _, t := range line.tasks {
		waiting = append(waiting, t.key)
	}
	return line.busy, waiting
}

func next() (task, bool) {
	line.Lock()
	defer line.Unlock()
	if len(line.tasks) == 0 {
		line.busy = false
		return task{}, false
	}
	t := line.tasks[0]
	line.tasks, line.busy = line.tasks[1:], true
	return t, true
}

func safely(what string, f func()) {
	defer func() {
		if e := recover(); e != nil {
			log.Printf("%s stopped unexpectedly: %v\n%s", what, e, debug.Stack())
			store.edit(func(d *Data) {
				for _, a := range d.Apps {
					if a.Running {
						a.Running, a.LastResult, a.LastError, a.Fails = false, "failed", "Something went wrong. Try again.", a.Fails+1
					}
				}
			})
		}
	}()
	f()
}

func worker() {
	tick := time.NewTicker(time.Minute)
	for {
		for {
			t, ok := next()
			if !ok {
				break
			}
			safely(t.key, t.run)
		}
		queueDue()
		safely("warnings", func() { warnings(time.Now()) })
		poke()
		if _, w := working(); len(w) > 0 {
			continue
		}
		select {
		case <-bell:
		case <-tick.C:
		}
	}
}

func queueDue() {
	ids := []string{}
	store.read(func(d *Data) {
		if d.AppleID == "" || d.signInServer() == "" || d.Guard.allowed(time.Now()) != nil {
			return
		}
		for _, a := range d.Apps {
			if due(a, time.Now()) {
				ids = append(ids, a.ID)
			}
		}
	})
	for _, id := range ids {
		askFor(id, opts{})
	}
}

func askFor(id string, o opts) {
	key := "app " + id
	if o.Redownload || o.Revoke != "" {
		key += " full"
	}
	enqueue(key, func() { regenerate(id, o) })
}

func failedAdd(what string, err error) {
	store.event("Failed - couldn't add app from link: %s", err)
	store.edit(func(d *Data) { d.AddError = what + ": " + err.Error() })
	poke()
}

func setIcon(id, link string) {
	store.edit(func(d *Data) {
		if a := d.app(id); a != nil {
			a.IconURL = link
		}
	})
}

func setOrigin(id string, s *Source) {
	store.edit(func(d *Data) {
		if a := d.app(id); a != nil {
			a.Origin = s
		}
	})
}

func askAdd(link, device string, from *Source) { askAddIcon(link, device, "", from) }

func askAddIcon(link, device, icon string, from *Source) {
	enqueue("add "+link+" "+device, func() {
		f := newFile()
		err := download(link, f)
		var a *App
		if err == nil {
			a, err = addApp(f, link, device)
		} else {
			os.Remove(f)
		}
		if err != nil {
			failedAdd("Couldn’t add that app", err)
			return
		}
		setOrigin(a.ID, from)
		setIcon(a.ID, icon)
		regenerate(a.ID, opts{})
	})
}
