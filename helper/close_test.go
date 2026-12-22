package main

import (
	"testing"
	"time"
)

func TestClosingTheWindow(t *testing.T) {
	setup(t)
	was := quit
	defer func() { quit = was; line.busy = false }()
	quits := make(chan bool, 9)
	quit = func() { quits <- true }
	gone := func(d time.Duration) bool {
		select {
		case <-quits:
			return true
		case <-time.After(d):
			return false
		}
	}
	windowClosed()
	if !gone(time.Second) {
		t.Fatal("closing the window should close Axolotl")
	}
	store.edit(func(d *Data) { d.Background = true })
	windowClosed()
	if gone(50 * time.Millisecond) {
		t.Fatal("it was asked to stay in the background")
	}
	store.edit(func(d *Data) { d.Background = false })
	set := func(b bool) { line.Lock(); line.busy = b; line.Unlock() }
	set(true)
	go windowClosed()
	if gone(80 * time.Millisecond) {
		t.Fatal("it stopped in the middle of an app")
	}
	set(false)
	if !gone(time.Second) {
		t.Fatal("it should close when the app is done")
	}
	set(true)
	go windowClosed()
	time.Sleep(50 * time.Millisecond)
	windowOpened()
	time.Sleep(50 * time.Millisecond)
	set(false)
	if gone(100 * time.Millisecond) {
		t.Fatal("the window was opened again, so it should stay")
	}
}
