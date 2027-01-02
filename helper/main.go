// Axolotl keeps sideloaded Apple TV, iPhone and iPad apps signed. This is the part that runs on a Mac or
// a Windows PC: it signs in to an Apple ID, signs apps, and installs them over the home network.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var version = "dev" // filled in by the build

func hostName() string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	return orElse(h, "Computer")
}

func main() {
	background := flag.Bool("background", false, "start without opening the window")
	dir := flag.String("home", "", "keep files in this folder")
	eng := flag.String("engine", "", "use this signing engine")
	flag.StringVar(&port, "port", port, "port for the window")
	test := flag.Bool("allow-local-http", false, "for tests only")
	window := flag.Bool("window", false, "only show the window; Axolotl uses this itself")
	try := flag.Bool("try-id", false, "used by the build to check the computer ID works")
	tryPhones := flag.Bool("try-phones", false, "used by the build to check Apple's driver installs")
	updated := flag.Bool("updated", false, "started by the version this one replaces")
	flag.Parse()
	allowLocalHTTP = *test

	custom := *dir != ""
	if home = *dir; home == "" {
		home = dataDir()
	}
	home, _ = filepath.Abs(home)
	if *tryPhones {
		if err := installPhoneDriver(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *try {
		os.MkdirAll(home, 0o700)
		os.Exit(tryID(flag.Args()))
	}
	if *window {
		showWindow(os.Getenv("AXOLOTL_WINDOW"))
		return
	}
	if *updated { // let the old version finish and close first
		for i := 0; i < 100 && alive(); i++ {
			time.Sleep(200 * time.Millisecond)
		}
		time.Sleep(500 * time.Millisecond)
	}
	var err error
	if store, err = openStore(home); err != nil {
		tell("Axolotl can’t use its folder: " + err.Error())
		os.Exit(1)
	}
	if key, err = loadKey(); err != nil {
		tell("Axolotl can’t use its folder: " + err.Error())
		os.Exit(1)
	}
	if !custom && settle(*background) { // moved itself to its proper place, or started the background copy
		return
	}
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil { // already running: just show the window
		if f := fileAsked(flag.Args()); f != "" {
			askToOpen(f)
		} else if !*background {
			askToShow()
		}
		return
	}
	logTo(filepath.Join(home, "axolotl.log"))
	log.Printf("Axolotl %s started", version)
	if enginePath = *eng; enginePath == "" {
		if enginePath, err = findEngine(); err != nil {
			log.Printf("engine: %v", err)
		}
	}
	if !custom && !staysOn() {
		go setStartup(false) // versions before 1.4.6 switched it on by themselves
	}
	store.edit(func(d *Data) {
		if d.AppleID == "" && len(d.Apps) == 0 {
			d.News = version // someone new: nothing to compare with
		}
		if d.AppleID == "" && d.Guard.Stop == "locked" { // before 1.5.3, a lock on any address kept everyone out
			d.Guard.Stop, d.Guard.Why = "", ""
		}
	})
	adoptID()
	adoptTeams()
	clearTmp()
	tidy()
	go missedIcons()
	go serve(l)
	startMenu()
	go careLoop()
	go siteLoop()
	go scanLoop()
	go phoneLoop()
	if *updated {
		log.Print("update: finished")
		swapWindow()
	}
	go fileTypes()
	if f := fileAsked(flag.Args()); f != "" {
		if err := openFile(f); err != nil {
			store.edit(func(d *Data) { d.AddError = err.Error() })
		}
	}
	if !*background {
		openWindow(windowURL())
	}
	worker()
}

func logTo(f string) {
	if st, err := os.Stat(f); err == nil && st.Size() > 2<<20 {
		os.Rename(f, f+".old")
	}
	if o, err := os.OpenFile(f, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(o)
	}
}

// alive says whether Axolotl is already running on this computer.
func alive() bool {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get("http://127.0.0.1:" + port + "/icon.svg")
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 200
}

func careLoop() {
	time.Sleep(20 * time.Second)
	for {
		safely("updates", func() { lookForAxolotl(false); lookForUpdates(); watchAccount() })
		time.Sleep(time.Hour)
	}
}

func tellRunning(what string) bool { return tellWith(what, []byte(`{"by":"`+version+`"}`)) }

func tellWith(what string, body []byte) bool {
	req, _ := http.NewRequest("POST", "http://127.0.0.1:"+port+"/api/"+what, bytes.NewReader(body))
	req.Header.Set("X-Axolotl", "1")
	req.AddCookie(&http.Cookie{Name: "axolotl", Value: key})
	c := http.Client{Timeout: 8 * time.Second}
	r, err := c.Do(req)
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 200
}

func askToShow() {
	if !tellRunning("show") {
		openWindow(windowURL())
	}
}

// askToOpen hands a file to the Axolotl that's already running.
func askToOpen(f string) {
	b, _ := json.Marshal(map[string]string{"path": f})
	if !tellWith("open", b) {
		openWindow(windowURL())
	}
}

func askToQuit() {
	if tellRunning("quit") {
		for i := 0; i < 20 && alive(); i++ {
			time.Sleep(200 * time.Millisecond)
		}
	}
}

func copyFile(from, to string, mode os.FileMode) error {
	i, err := os.Open(from)
	if err != nil {
		return err
	}
	defer i.Close()
	o, err := os.OpenFile(to+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err = io.Copy(o, i); err == nil {
		err = o.Close()
	} else {
		o.Close()
	}
	if err != nil {
		return err
	}
	return os.Rename(to+".new", to)
}
