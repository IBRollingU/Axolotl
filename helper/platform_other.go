//go:build !windows && !darwin

package main

// Used only for testing Axolotl on other systems.

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const osName = "Computer"

func dataDir() string             { h, _ := os.UserHomeDir(); return filepath.Join(h, ".axolotl-helper") }
func quiet(*exec.Cmd)             {}
func findEngine() (string, error) { return "", errors.New("use --engine") }
func findIDTools() (string, error) {
	d := os.Getenv("AXOLOTL_TOOLS")
	if d == "" {
		return "", errors.New("not here")
	}
	return filepath.Join(d, "anisette-server"), nil
}
func settle(bool) bool      { return false }
func setStartup(bool) error { return nil }
func fileTypes()            {}
func startupOn() bool       { return true }
func showWindow(string)     {}
func openWindow(u string)   { log.Print("window: " + u) }
func tell(msg string)       { log.Print(msg) }
func notify(string)         {}

const updateFile = "Axolotl.test"

func startMenu() {}

func applyUpdate(f string) error { return nil }

func chooseProject() string { return os.Getenv("AXOLOTL_TEST_PROJECT") }

func multicastFrom(fd uintptr, a [4]byte) {
	syscall.SetsockoptInet4Addr(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, a)
}

func phonePlugged() bool { return false }

func appleAppHere() bool        { return true }
func installPhoneDriver() error { return nil }

func openAppleDevices() {}

func swapWindow() {}
