package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"flag"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const osName = "Windows"

// The signing engine travels inside Axolotl.exe, so there is one file to download.
//
//go:embed engine/plumesign.exe
var engineFile []byte

const runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

func dataDir() string { return filepath.Join(os.Getenv("LOCALAPPDATA"), "Axolotl") }

func quiet(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // no black window
}

func run(name string, args ...string) error {
	c := exec.Command(name, args...)
	quiet(c)
	return c.Run()
}

func findEngine() (string, error) {
	if len(engineFile) < 1<<20 {
		return "", errors.New("this copy was built without the signing engine")
	}
	f := filepath.Join(home, "plumesign.exe")
	if b, err := os.ReadFile(f); err == nil && bytes.Equal(b, engineFile) {
		return f, nil
	}
	return f, os.WriteFile(f, engineFile, 0o700)
}

// Written by the build: what makes the computer ID.
//
//go:embed engine/anisette-server.exe
var idServer []byte

func findIDTools() (string, error) {
	if len(idServer) < 1<<20 {
		return "", errors.New("this copy was built without it")
	}
	dir := filepath.Join(home, "tools")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for _, old := range []string{"7z.exe", "7z.dll"} { // from versions before 1.5.0
		os.Remove(filepath.Join(dir, old))
	}
	f := filepath.Join(dir, "anisette-server.exe")
	if b, err := os.ReadFile(f); err == nil && bytes.Equal(b, idServer) {
		return f, nil
	}
	return f, os.WriteFile(f, idServer, 0o700)
}

func place() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Axolotl", "Axolotl.exe")
}

func versionFile() string { return filepath.Join(home, "version") } // which version is in place

// settle puts Axolotl in its own folder the first time it's opened, wherever it was downloaded to,
// then starts that copy. No administrator rights are needed.
func settle(background bool) bool {
	me, err := os.Executable()
	if err != nil || strings.EqualFold(me, place()) {
		return false
	}
	if b, err := os.ReadFile(versionFile()); err == nil && version != "dev" && newer(string(b), version) {
		if exec.Command(place()).Start() == nil { // an old download was opened: the newer one here stays
			return true
		}
	}
	askToQuit() // an older version may be running
	if err := os.MkdirAll(filepath.Dir(place()), 0o755); err != nil {
		return false
	}
	if err := copyFile(me, place(), 0o755); err != nil {
		tell("Axolotl couldn’t copy itself into place: " + err.Error())
		return true
	}
	setStartup(staysOn())
	shortcut()
	c := exec.Command(place(), flag.Args()...)
	return c.Start() == nil
}

func shortcut() {
	c := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		`$s=(New-Object -ComObject WScript.Shell).CreateShortcut([Environment]::GetFolderPath('Programs')+'\Axolotl.lnk'); $s.TargetPath=$env:AXOLOTL_EXE; $s.Save()`)
	quiet(c)
	c.Env = append(os.Environ(), "AXOLOTL_EXE="+place())
	c.Run()
}

// fileTypes lets Windows open .ipa files with Axolotl. If another app already opens them, it keeps doing that and
// Axolotl is one of the choices under "Open with".
func fileTypes() {
	me, err := os.Executable()
	if err != nil || !strings.EqualFold(me, place()) {
		return
	}
	const classes = `HKCU\Software\Classes\`
	command := `"` + place() + `" "%1"`
	ask := exec.Command("reg", "query", classes+`Axolotl.ipa\shell\open\command`, "/ve")
	quiet(ask)
	if out, err := ask.Output(); err == nil && strings.Contains(string(out), place()) {
		return
	}
	nobody := run("reg", "query", `HKCR\.ipa`) != nil
	run("reg", "add", classes+"Axolotl.ipa", "/ve", "/d", "App for iPhone or Apple TV", "/f")
	run("reg", "add", classes+`Axolotl.ipa\DefaultIcon`, "/ve", "/d", `"`+place()+`",0`, "/f")
	run("reg", "add", classes+`Axolotl.ipa\shell\open\command`, "/ve", "/d", command, "/f")
	run("reg", "add", classes+`.ipa\OpenWithProgids`, "/v", "Axolotl.ipa", "/t", "REG_SZ", "/d", "", "/f")
	if nobody {
		run("reg", "add", classes+".ipa", "/ve", "/d", "Axolotl.ipa", "/f")
	}
}

func setStartup(on bool) error {
	if on {
		return run("reg", "add", runKey, "/v", "Axolotl", "/t", "REG_SZ", "/d", `"`+place()+`" --background`, "/f")
	}
	if !startupOn() {
		return nil
	}
	return run("reg", "delete", runKey, "/v", "Axolotl", "/f")
}

func startupOn() bool { return run("reg", "query", runKey, "/v", "Axolotl") == nil }

// edgeWindow is the spare way to show the page: Edge's app mode, which looks like an ordinary window, or the usual browser.
func edgeWindow(u string) {
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		edge := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
		if _, err := os.Stat(edge); base != "" && err == nil {
			if exec.Command(edge, "--app="+u, "--window-size=860,580").Start() == nil {
				return
			}
		}
	}
	run("rundll32", "url.dll,FileProtocolHandler", u)
}

func tell(msg string) {
	t, _ := syscall.UTF16PtrFromString("Axolotl")
	m, _ := syscall.UTF16PtrFromString(msg)
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x30)
}

// phonePlugged asks Windows itself whether an iPhone or iPad is on a cable.
func phonePlugged() bool {
	c := exec.Command("pnputil", "/enum-devices", "/connected")
	quiet(c)
	b, _ := c.Output()
	return strings.Contains(strings.ToUpper(string(b)), `USB\VID_05AC&PID_12`)
}

// openAppleDevices opens Apple's app, or its page in the Microsoft Store when it isn't installed.
func openAppleDevices() {
	c := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		`$a=Get-StartApps | Where-Object {$_.Name -eq 'Apple Devices' -or $_.Name -eq 'iTunes'} | Sort-Object Name | Select-Object -First 1; if($a){Start-Process ('shell:AppsFolder\'+$a.AppID)}else{Start-Process 'ms-windows-store://search/?query=Apple%20Devices'}`)
	quiet(c)
	if err := c.Run(); err != nil {
		log.Printf("Apple Devices: %v", err)
	}
}

// appleAppHere says whether Apple Devices or iTunes is installed.
func appleAppHere() bool {
	c := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		`if(Get-StartApps | Where-Object {$_.Name -eq 'Apple Devices' -or $_.Name -eq 'iTunes'}){'yes'}`)
	quiet(c)
	b, err := c.Output()
	return err != nil || strings.Contains(string(b), "yes") // when in doubt, don't offer to install anything
}

// installPhoneDriver gets Apple's driver and service. Windows asks for permission itself.
func installPhoneDriver() error {
	winget, err := exec.LookPath("winget")
	if err != nil {
		openAppleDevices()
		return problem("driver", "This Windows can’t install it by itself. Get Apple Devices from the Microsoft Store page that just opened, then open it once.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, winget, "install", "--exact", "--id", "Apple.AppleMobileDeviceSupport", "--source", "winget",
		"--silent", "--accept-package-agreements", "--accept-source-agreements", "--disable-interactivity")
	quiet(c)
	out, err := c.CombinedOutput()
	if waitForUSB(40 * time.Second) {
		return nil
	}
	log.Printf("Apple's driver: %v %s", err, tail(strings.TrimSpace(string(out)), 900))
	if err == nil {
		return problem("driver", "Apple’s driver is installed, but it hasn’t started. Restart your computer, then plug your device in again.")
	}
	return problem("driver", "Apple’s driver wasn’t installed. When Windows asks for permission, press Yes. You can also get the Apple Devices app from the Microsoft Store.")
}

func chooseProject() string { return "" }

func notify(msg string) { trayMessage(msg) }

func startMenu() {
	os.Remove(place() + ".old") // left over from an update
	if me, err := os.Executable(); err == nil && strings.EqualFold(me, place()) {
		os.WriteFile(versionFile(), []byte(version), 0o600)
	}
	quit = func() { closeWindow(); stopID(); os.Exit(0) }
	go tray()
}

const updateFile = "Axolotl.exe"

// applyUpdate swaps in the new version and starts it. Windows allows renaming a running program, not replacing it.
func applyUpdate(f string) error {
	old := place() + ".old"
	os.Remove(old)
	if err := os.Rename(place(), old); err != nil {
		return problem("update", "Windows wouldn’t let Axolotl replace itself. Download it again instead.")
	}
	if err := copyFile(f, place(), 0o755); err != nil {
		os.Rename(old, place())
		return err
	}
	os.Remove(f)
	time.AfterFunc(2500*time.Millisecond, func() {
		// Started directly: the new version waits for this one to end. The window stays open and says so,
		// and the new version swaps it for its own once it's running, so Axolotl never just disappears.
		if err := exec.Command(place(), "--updated").Start(); err != nil {
			log.Printf("update: the new version didn’t start: %v", err)
			os.Rename(place(), place()+".bad")
			if os.Rename(old, place()) == nil {
				os.Remove(place() + ".bad")
			}
			update.Lock()
			update.Stage, update.Error = "failed", "The new version wouldn’t start, so Axolotl kept the one you have. Antivirus software may be blocking it."
			update.Unlock()
			return
		}
		log.Printf("update: handing over to the new version")
		stopID()
		os.Exit(0)
	})
	return nil
}

func multicastFrom(fd uintptr, a [4]byte) {
	syscall.SetsockoptInet4Addr(syscall.Handle(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, a)
}
