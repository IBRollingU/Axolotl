package main

// What happens when the window is closed: Axolotl closes with it, unless the person chose to keep it running in
// the background. If it's in the middle of an app, it finishes that first, so nothing is left half installed.

import (
	"log"
	"sync"
	"time"
)

var window struct {
	sync.Mutex
	turn int // goes up each time the window opens or closes
}

func windowTurn() int {
	window.Lock()
	defer window.Unlock()
	window.turn++
	return window.turn
}

func windowOpened() { windowTurn() }

func staysOn() (on bool) {
	store.read(func(d *Data) { on = d.Background })
	return
}

// setBackground switches both halves together: starting when the person logs in, and staying after the window closes.
func setBackground(on bool) error {
	if err := setStartup(on); err != nil {
		return err
	}
	store.edit(func(d *Data) { d.Background = on })
	return nil
}

func windowClosed() {
	turn := windowTurn()
	if staysOn() {
		return
	}
	signIn.stop()
	for told := false; ; pause(time.Second) {
		window.Lock()
		reopened := window.turn != turn
		window.Unlock()
		if reopened {
			return
		}
		update.Lock()
		stage := update.Stage
		update.Unlock()
		busy, waiting := working()
		if stage == "ready" && osName == "Windows" { // the new version is taking over and this one ends by itself
			return
		}
		if !busy && len(waiting) == 0 && stage != "working" {
			log.Print("closed with its window")
			quit()
			return
		}
		if !told {
			told = true
			notify("Finishing what it’s doing. Axolotl closes by itself after that.")
		}
	}
}
