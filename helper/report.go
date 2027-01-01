package main

// A report someone can paste when they ask for help. It says what happened and leaves out who it happened to.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var private = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`[\w.+•-]+@[\w.-]+`), "[email]"},
	{regexp.MustCompile(`https?://\S+`), "[link]"},
	{regexp.MustCompile(`(?i)(/Users/|/home/|[A-Z]:\\Users\\)[^/\\\s]+`), "${1}[me]"},
	{regexp.MustCompile(`\b[0-9A-Fa-f]{8}-[0-9A-Fa-f]{16}\b|\b[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}\b|\b[0-9A-Fa-f]{16,}\b`), "[id]"},
	{regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`), "[address]"},
	{regexp.MustCompile(`\b(?:[0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}\b`), "[address]"},
	{regexp.MustCompile(`\b[A-Z0-9]{10}\b`), "[id]"}, // teams and serial numbers
}

func helpReport() string {
	var b strings.Builder
	hide := []string{}
	store.read(func(d *Data) {
		fmt.Fprintf(&b, "Axolotl %s, %s (%s)\n", version, osName, runtime.GOARCH)
		who := "not signed in"
		if d.AppleID != "" {
			who = "signed in, free"
			if d.Paid {
				who = "signed in, paid"
			}
		}
		fmt.Fprintf(&b, "Apple ID: %s", who)
		if d.Guard.Stop != "" || time.Now().Before(d.Guard.Until) {
			fmt.Fprintf(&b, " (waiting: %s)", orElse(d.Guard.Stop, "busy"))
		}
		b.WriteString("\nDevices:")
		for _, v := range d.Devices {
			fmt.Fprintf(&b, " %s;", v.Model)
			hide = append(hide, v.Name, v.ID)
		}
		b.WriteString("\n")
		for _, a := range d.Apps {
			fmt.Fprintf(&b, "App: %s %s, %s, %s", a.Name, a.Version, a.Platform, orElse(a.LastResult, "not installed"))
			if a.LastError != "" {
				fmt.Fprintf(&b, ", %s: %s", a.ErrorKind, a.LastError)
			}
			b.WriteString("\n")
		}
		hide = append(hide, d.AppleID, d.User)
		for _, t := range d.Teams {
			hide = append(hide, t.ID, t.Name)
		}
	})
	l, _ := os.ReadFile(filepath.Join(home, "axolotl.log"))
	lines := strings.Split(strings.TrimSpace(tail(string(l), 9000)), "\n")
	if len(lines) > 60 {
		lines = lines[len(lines)-60:]
	}
	b.WriteString("\nWhat happened lately:\n" + strings.Join(lines, "\n") + "\n")
	return clean(b.String(), append(hide, hostName()))
}

func clean(s string, names []string) string {
	for _, n := range names {
		if len([]rune(n)) > 2 {
			s = strings.ReplaceAll(s, n, "[hidden]")
		}
	}
	for _, p := range private {
		s = p.re.ReplaceAllString(s, p.to)
	}
	return s
}
