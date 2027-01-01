package main

// Axolotl's own window on Windows: the page inside a real window with rounded corners and the round
// buttons on the left, drawn by the WebView2 that comes with Windows. It runs as its own small process,
// so if anything goes wrong with it, apps still regenerate and Edge opens the page instead.

import (
	"errors"
	"log"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

const (
	winClass         = "AxolotlWindow"
	startW, startH   = 860, 540 // the two sizes it comes in
	largeW, largeH   = 1040, 680
	noWebView        = 3 // the window's exit code when WebView2 can't be used
	broke            = 4 // and when it worked, but stopped later
	wmClose          = 0x0010
	wmNCLeftDown     = 0x00A1
	swpKeepZ         = 0x0004 | 0x0010
	swpFrameChanged  = 0x0020 | 0x0001 | 0x0002 | 0x0004 | 0x0010
	windowBackground = 0x00301110 // #101130
)

var ownWindow struct {
	sync.Mutex
	cmd *exec.Cmd
	bad bool // WebView2 didn't work here, so use Edge
}

func findWindow() uintptr {
	w, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(w16(winClass))), 0)
	return w
}

func openWindow(u string) {
	windowOpened()
	ownWindow.Lock()
	defer ownWindow.Unlock()
	if ownWindow.bad {
		edgeWindow(u)
		return
	}
	if w := findWindow(); w != 0 {
		if r, _, _ := user32.NewProc("IsIconic").Call(w); r != 0 {
			user32.NewProc("ShowWindow").Call(w, 9)
		}
		user32.NewProc("SetForegroundWindow").Call(w)
		return
	}
	me, err := os.Executable()
	if err != nil {
		edgeWindow(u)
		return
	}
	c := exec.Command(me, "--window", "--home", home)
	c.Env = append(os.Environ(), "AXOLOTL_WINDOW="+u) // not on the command line, where other programs could read it
	if err := c.Start(); err != nil {
		edgeWindow(u)
		return
	}
	ownWindow.cmd = c
	began := time.Now()
	go func() {
		err := c.Wait()
		ownWindow.Lock()
		defer ownWindow.Unlock()
		if ownWindow.cmd == c {
			ownWindow.cmd = nil
		}
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			if err == nil { // closed by the person
				go windowClosed()
			}
			return
		}
		switch ee.ExitCode() {
		case noWebView:
			log.Print("window: WebView2 isn’t working here, using Edge")
			ownWindow.bad = true
			edgeWindow(u)
		case broke: // it does work here, so open the same kind of window again
			if time.Since(began) > 10*time.Second {
				go openWindow(u)
			}
		}
	}()
}

// swapWindow closes the window an older version left open, so this version can open its own.
func swapWindow() {
	for i := 0; i < 40; i++ {
		w := findWindow()
		if w == 0 {
			break
		}
		if i == 0 {
			user32.NewProc("PostMessageW").Call(w, wmClose, 0, 0)
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	os.Remove(place() + ".old")
}

func closeWindow() {
	ownWindow.Lock()
	c := ownWindow.cmd
	ownWindow.Unlock()
	if c != nil {
		c.Process.Kill()
	}
}

type winRect struct{ left, top, right, bottom int32 }

type frame struct {
	wnd     uintptr
	view    *edge.Chromium
	ready   bool
	big     bool // the larger of the two sizes
	closing bool
	bare    bool // the page says its own buttons work, so Windows' title bar can go
}

var win frame

// windowArgs is empty in every published version. The build sets it on a copy it only tests with.
var windowArgs = ""

func (f *frame) scale() float64 {
	d, _, _ := user32.NewProc("GetDpiForWindow").Call(f.wnd)
	if d == 0 {
		return 1
	}
	return float64(d) / 96
}

func (f *frame) rect() (r winRect) {
	user32.NewProc("GetWindowRect").Call(f.wnd, uintptr(unsafe.Pointer(&r)))
	return
}

func (f *frame) place(r winRect) {
	user32.NewProc("SetWindowPos").Call(f.wnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), swpKeepZ)
}

func sizeFile() string { return filepath.Join(home, "window.size") }

func workArea() (r winRect) {
	user32.NewProc("SystemParametersInfoW").Call(0x30, 0, uintptr(unsafe.Pointer(&r)), 0)
	return
}

// middle is a window of this size in the middle of the screen, never bigger than the screen.
func middle(w, h float64) winRect {
	a := workArea()
	wide, high := min(int32(w), a.right-a.left), min(int32(h), a.bottom-a.top)
	x, y := a.left+(a.right-a.left-wide)/2, a.top+(a.bottom-a.top-high)/2
	return winRect{x, y, x + wide, y + high}
}

// size is how big the window is now, in the screen's own dots, and never bigger than the screen.
func (f *frame) size(wnd uintptr) (w, h int32) {
	s := 1.0
	if d, _, _ := user32.NewProc("GetDpiForWindow").Call(wnd); d != 0 {
		s = float64(d) / 96
	}
	fw, fh := float64(startW), float64(startH)
	if f.big {
		fw, fh = largeW, largeH
	}
	r := middle(fw*s, fh*s)
	return r.right - r.left, r.bottom - r.top
}

// grow switches between the two sizes, keeping the middle where it is, and remembers the choice.
func (f *frame) grow(big bool) {
	if f.big == big {
		return
	}
	old := f.rect()
	f.big = big
	w, h := f.size(f.wnd)
	a := workArea()
	x := max(a.left, min(a.right-w, (old.left+old.right-w)/2))
	y := max(a.top, min(a.bottom-h, (old.top+old.bottom-h)/2))
	if old.left < a.left-w || old.left > a.right { // on another screen
		x, y = old.left, old.top
	}
	f.place(winRect{x, y, x + w, y + h})
	say := "normal"
	if big {
		say = "large"
	}
	os.WriteFile(sizeFile(), []byte(say), 0o600)
}

func (f *frame) rescale() {
	if c := f.view.GetController().GetICoreWebView2Controller3(); c != nil {
		// Called directly: the library's own version passes the address of the number instead of the number.
		c.Vtbl.PutRasterizationScale.Call(uintptr(unsafe.Pointer(c)), uintptr(math.Float64bits(f.scale())))
		if got, err := c.GetRasterizationScale(); err != nil || math.Abs(got-f.scale()) > 0.01 {
			c.PutShouldDetectMonitorScaleChanges(true) // let Windows choose the size instead
		}
	}
}

// strip shows or hides Windows' own title bar. It stays until the page has proved its buttons are there.
func (f *frame) strip(bare bool) {
	f.bare = bare
	user32.NewProc("SetWindowPos").Call(f.wnd, 0, 0, 0, 0, 0, swpFrameChanged)
	if f.ready {
		f.view.Resize()
	}
}

func windowProc(wnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	pass := func() uintptr {
		r, _, _ := user32.NewProc("DefWindowProcW").Call(wnd, uintptr(msg), wp, lp)
		return r
	}
	switch msg {
	case 0x0083: // the page reaches the top edge; the other edges keep Windows' own resizing and shadow
		if wp == 0 || !win.bare {
			return pass()
		}
		r := *(**winRect)(unsafe.Pointer(&lp))
		top := r.top
		pass()
		r.top = top
		return 0
	case 0x0024: // how small and big it may get
		p := *(**[10]int32)(unsafe.Pointer(&lp))
		w, h := win.size(wnd)
		p[6], p[7], p[8], p[9] = w, h, w, h
		return 0
	case 0x0084: // the edges don't resize it
		if at := pass(); at >= 10 && at <= 17 {
			return 18
		} else {
			return at
		}
	case 0x0005:
		if win.ready && wp == 1 { // minimized: stop drawing until it comes back
			win.view.Hide()
		} else if win.ready {
			win.view.Show()
			win.view.Resize()
		}
		return 0
	case 0x0003:
		if win.ready {
			win.view.NotifyParentWindowPositionChanged()
		}
		return 0
	case 0x0007:
		if win.ready { // it refuses while a file chooser is open, which is fine
			if err := win.view.GetController().MoveFocus(edge.COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC); err != nil {
				log.Printf("window: focus: %v", err)
			}
		}
		return 0
	case 0x02E0: // moved to a screen with a different scale
		win.place(**(**winRect)(unsafe.Pointer(&lp)))
		if win.ready {
			win.rescale()
		}
		return 0
	case wmClose:
		win.closing = true
		return pass()
	case 0x0002:
		win.closing = true
		user32.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	return pass()
}

// said handles what the page asks for. Only Axolotl's own page is ever shown here.
func (f *frame) said(m string) {
	post := user32.NewProc("PostMessageW")
	switch {
	case m == "here":
		f.strip(true)
	case m == "drag":
		user32.NewProc("ReleaseCapture").Call()
		post.Call(f.wnd, wmNCLeftDown, 2, 0)
	case m == "close":
		post.Call(f.wnd, wmClose, 0, 0)
	case m == "small":
		user32.NewProc("ShowWindow").Call(f.wnd, 6)
	case m == "normal", m == "large":
		f.grow(m == "large")
	case strings.HasPrefix(m, "open:"):
		if u, err := url.Parse(m[5:]); err == nil && u.Scheme == "https" && u.Host != "" {
			run("rundll32", "url.dll,FileProtocolHandler", u.String())
		}
	}
}

// showWindow is the whole life of the window's process.
func showWindow(u string) {
	runtime.LockOSThread()
	logTo(filepath.Join(home, "axolotl.log"))
	user32.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3)) // sharp on every screen
	inst, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	icon, _, _ := user32.NewProc("LoadIconW").Call(inst, 1)
	cursor, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512)
	brush, _, _ := syscall.NewLazyDLL("gdi32.dll").NewProc("CreateSolidBrush").Call(windowBackground)
	name := w16(winClass)
	c := wndClass{proc: syscall.NewCallback(windowProc), instance: inst, name: name, icon: icon, cursor: cursor, background: brush}
	c.size = uint32(unsafe.Sizeof(c))
	user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&c)))
	// An ordinary window without the maximize box, so it can't fill the screen with empty space.
	win.wnd, _, _ = user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(w16("Axolotl"))), 0x00CE0000, 0, 0, startW, startH, 0, 0, inst, 0)
	if win.wnd == 0 {
		os.Exit(noWebView)
	}
	if b, err := os.ReadFile(sizeFile()); err == nil {
		win.big = string(b) == "large"
	}
	w, h := win.size(win.wnd)
	win.place(middle(float64(w), float64(h)))
	dwm := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	round, dark := int32(2), int32(1)
	if dwm.Find() == nil {
		dwm.Call(win.wnd, 33, uintptr(unsafe.Pointer(&round)), 4) // rounded corners, on Windows 11
		dwm.Call(win.wnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
	}
	user32.NewProc("SetWindowPos").Call(win.wnd, 0, 0, 0, 0, 0, swpFrameChanged)
	user32.NewProc("ShowWindow").Call(win.wnd, 5)

	late := time.AfterFunc(25*time.Second, func() { os.Exit(noWebView) })
	v := edge.NewChromium()
	v.DataPath = filepath.Join(home, "window")
	if windowArgs != "" {
		v.AdditionalBrowserArgs = []string{windowArgs}
	}
	v.SetErrorCallback(func(err error) {
		if win.closing {
			os.Exit(0)
		}
		log.Printf("window: %v", err)
		if win.ready {
			os.Exit(broke)
		}
		os.Exit(noWebView)
	})
	v.MessageCallback = func(m string, _ *edge.ICoreWebView2, _ *edge.ICoreWebView2WebMessageReceivedEventArgs) { win.said(m) }
	v.ProcessFailedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2ProcessFailedEventArgs) { win.strip(false) }
	win.view = v
	v.Embed(win.wnd)
	late.Stop()
	v.SetBackgroundColour(0x10, 0x11, 0x30, 255)
	if s, err := v.GetSettings(); err == nil {
		s.PutIsStatusBarEnabled(false)
		s.PutAreDevToolsEnabled(false)
		s.PutIsZoomControlEnabled(false)
	}
	v.PutIsPasswordAutosaveEnabled(false) // Apple passwords are never kept
	v.PutIsGeneralAutofillEnabled(false)
	win.ready = true
	win.rescale()
	v.Resize()
	v.Navigate(u + "&window=1")
	v.GetController().MoveFocus(edge.COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC)
	var m winMsg
	for {
		r, _, _ := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		user32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
	os.Exit(0)
}
