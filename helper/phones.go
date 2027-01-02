package main

// iPhones and iPads on Windows. Windows can show an iPhone by itself, but only Apple's own driver lets an app talk
// to it. Apple's Devices app and iTunes bring it along, and Apple also offers it by itself, which is the smallest
// way to get it. It comes from Apple through Windows' own package manager, which checks the file.

import (
	"sync"
	"time"
)

var phones struct {
	sync.Mutex
	stage  string // "", "missing" (the driver isn't here), "closed" (Apple's app is, but not open), "working", "failed"
	msg    string
	opened bool // Apple's app is opened once by itself, and never again after someone closes it
}

func phonesView() map[string]string {
	phones.Lock()
	defer phones.Unlock()
	return map[string]string{"stage": phones.stage, "msg": phones.msg}
}

func setPhones(stage, msg string) {
	phones.Lock()
	phones.stage, phones.msg = stage, msg
	phones.Unlock()
}

// lookAtPhones runs when nothing answers over USB, and works out what's missing.
func lookAtPhones(plugged, running bool, appHere func() bool, open func()) {
	phones.Lock()
	stage := phones.stage
	phones.Unlock()
	if stage == "working" {
		return
	}
	if running || !plugged {
		if stage != "failed" || running {
			setPhones("", "")
		}
		return
	}
	if !appHere() {
		if stage != "failed" {
			setPhones("missing", "")
		}
		return
	}
	setPhones("closed", "")
	phones.Lock()
	first := !phones.opened
	phones.opened = true
	phones.Unlock()
	if first {
		open()
	}
}

// phoneLoop notices a cable being plugged in while the driver isn't there. With the driver, the normal scan does it.
func phoneLoop() {
	if osName != "Windows" {
		return
	}
	was := appleUSB()
	for {
		time.Sleep(20 * time.Second)
		now := appleUSB()
		if now != was || !now && phonePlugged() {
			scanCable()
		}
		was = now
	}
}

func setUpPhones() error {
	phones.Lock()
	busy := phones.stage == "working"
	phones.stage, phones.msg = "working", ""
	phones.Unlock()
	if busy {
		return nil
	}
	go func() {
		if err := installPhoneDriver(); err != nil {
			setPhones("failed", err.Error())
			return
		}
		setPhones("", "")
		store.event("Apple’s iPhone driver is installed")
		scanCable()
	}()
	return nil
}

// waitForUSB gives Apple's service a moment to start.
func waitForUSB(d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Second) {
		if appleUSB() {
			return true
		}
	}
	return false
}
