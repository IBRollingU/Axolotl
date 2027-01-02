package main

import (
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const osName = "Mac"

const label = "com.axolotl.desktop"

func dataDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Library", "Application Support", "Axolotl Desktop")
}

func quiet(*exec.Cmd) {}

func myApp() string { // …/Axolotl Desktop.app
	me, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(me); err == nil {
		me = r
	}
	if app := filepath.Dir(filepath.Dir(filepath.Dir(me))); strings.HasSuffix(app, ".app") {
		return app
	}
	return ""
}

func findEngine() (string, error) {
	f := filepath.Join(myApp(), "Contents", "Resources", "plumesign")
	if _, err := os.Stat(f); err != nil {
		return "", errors.New("this copy was built without the signing engine")
	}
	return f, nil
}

func findIDTools() (string, error) {
	dir := os.Getenv("AXOLOTL_TOOLS") // set by the build when it tries them
	if dir == "" {
		dir = filepath.Join(myApp(), "Contents", "Resources")
	}
	f := filepath.Join(dir, "anisette-server")
	if _, err := os.Stat(f); err != nil {
		return "", errors.New("this copy was built without it")
	}
	return f, nil
}

func fileTypes() {} // on a Mac, files are dropped on the window

func agentFile() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Library", "LaunchAgents", label+".plist")
}

func startupOn() bool { _, err := os.Stat(agentFile()); return err == nil }

func setStartup(on bool) error {
	if !on {
		err := os.Remove(agentFile()) // takes effect at the next login; Axolotl keeps running until then
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	me := filepath.Join(myApp(), "Contents", "MacOS", "AxolotlDesktop")
	os.MkdirAll(filepath.Dir(agentFile()), 0o755)
	return os.WriteFile(agentFile(), []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>--background</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ProcessType</key><string>Background</string>
<key>AssociatedBundleIdentifiers</key><string>%s</string>
</dict></plist>
`, label, html.EscapeString(me), label)), 0o644)
}

// settle moves the app into Applications the first time, and has macOS start the working copy.
func settle(background bool) bool {
	app := myApp()
	if app == "" || background {
		return false
	}
	userHome, _ := os.UserHomeDir()
	mine := filepath.Join(userHome, "Applications")
	if !strings.HasPrefix(app, "/Applications/") && !strings.HasPrefix(app, mine+"/") {
		dest := "/Applications"
		if f, err := os.CreateTemp(dest, ".axolotl"); err == nil {
			f.Close()
			os.Remove(f.Name())
		} else {
			dest = mine
			os.MkdirAll(dest, 0o755)
		}
		to := filepath.Join(dest, "Axolotl Desktop.app")
		askToQuit()
		os.RemoveAll(to)
		if err := exec.Command("/usr/bin/ditto", app, to).Run(); err != nil {
			tell("macOS didn’t let Axolotl move itself. Drag Axolotl Desktop into your Applications folder, then open it from there.")
			return true
		}
		exec.Command("/usr/bin/open", to).Run()
		return true
	}
	if !alive() {
		if err := setStartup(true); err != nil {
			return false // run right here instead
		}
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		exec.Command("/bin/launchctl", "bootout", domain+"/"+label).Run()
		exec.Command("/bin/launchctl", "bootstrap", domain, agentFile()).Run()
		for i := 0; i < 40 && !alive(); i++ {
			time.Sleep(250 * time.Millisecond)
		}
		if !staysOn() { // it was only needed to start it now
			setStartup(false)
		}
	}
	if !alive() {
		return false
	}
	askToShow()
	return true
}

// The window and the menu bar icon are one small Mac app. The background part starts it and tells it when to show.
var screen struct {
	sync.Mutex
	in   io.WriteCloser
	live bool
}

func startScreen(show bool) bool {
	screen.Lock()
	defer screen.Unlock()
	if screen.live {
		if show {
			_, err := io.WriteString(screen.in, "show\n")
			return err == nil
		}
		return true
	}
	c := exec.Command(filepath.Join(myApp(), "Contents", "MacOS", "AxolotlWindow"))
	c.Env = append(os.Environ(), "AXOLOTL_URL="+windowURL()) // not an argument: other people on this Mac could read those
	if show {
		c.Env = append(c.Env, "AXOLOTL_SHOW=1")
	}
	in, err := c.StdinPipe()
	if err != nil || c.Start() != nil {
		return false
	}
	screen.in, screen.live = in, true
	go func() {
		err := c.Wait()
		screen.Lock()
		screen.live = false
		screen.Unlock()
		if err == nil { // the person chose Quit in the Dock
			windowClosed()
		}
	}()
	return true
}

func startMenu() { startScreen(false) }

func showWindow(string) {}

func openWindow(u string) {
	windowOpened()
	if !startScreen(true) {
		exec.Command("/usr/bin/open", u).Run()
	}
}

const updateFile = "Axolotl-Helper-Mac.zip"

// applyUpdate unpacks the new version and shows it next to Applications. macOS doesn't let an app without a
// paid certificate replace itself, so the person drags it across.
func applyUpdate(f string) error {
	h, _ := os.UserHomeDir()
	to := filepath.Join(h, "Downloads", "Axolotl update")
	os.RemoveAll(to)
	if err := exec.Command("/usr/bin/ditto", "-x", "-k", f, to).Run(); err != nil {
		return problem("update", "The update couldn’t be unpacked. Try again.")
	}
	os.Remove(f)
	app := filepath.Join(to, "Axolotl Desktop.app")
	if exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", app).Run() != nil {
		os.RemoveAll(to)
		return problem("update", "The update looked damaged, so it wasn’t kept.")
	}
	exec.Command("/usr/bin/open", "/Applications").Run()
	return exec.Command("/usr/bin/open", "-R", app).Run()
}

func chooseProject() string {
	b, err := exec.Command("/usr/bin/osascript", "-e", `POSIX path of (choose folder with prompt "Choose the folder that has your Xcode project")`).Output()
	if err != nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(string(b)), "/")
}

func tell(msg string) {
	exec.Command("/usr/bin/osascript", "-e", "on run argv", "-e", `display dialog (item 1 of argv) buttons {"OK"} default button 1 with title "Axolotl" with icon caution`, "-e", "end run", msg).Run()
}

func notify(msg string) {
	exec.Command("/usr/bin/osascript", "-e", "on run argv", "-e", `display notification (item 1 of argv) with title "Axolotl"`, "-e", "end run", msg).Run()
}

func multicastFrom(fd uintptr, a [4]byte) {
	syscall.SetsockoptInet4Addr(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, a)
}

func phonePlugged() bool { return false }

func appleAppHere() bool        { return true }
func installPhoneDriver() error { return nil }

func openAppleDevices() {}

func swapWindow() {}
