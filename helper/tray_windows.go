package main

// The icon next to the clock on Windows: click to open, right-click for a small menu, and messages.

import (
	"log"
	"runtime"
	"syscall"
	"unsafe"
)

type notifyIcon struct {
	size           uint32
	wnd            uintptr
	id, flags, msg uint32
	icon           uintptr
	tip            [128]uint16
	state, mask    uint32
	info           [256]uint16
	version        uint32
	title          [64]uint16
	infoFlags      uint32
	guid           [16]byte
	balloon        uintptr
}

type wndClass struct {
	size, style                        uint32
	proc                               uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	small                              uintptr
}

type winMsg struct {
	wnd            uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	trayIcon notifyIcon
	trayMade uint32 // Explorer restarted: put the icon back
	trayLive bool
)

func w16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func fill(to []uint16, s string) {
	u, _ := syscall.UTF16FromString(s)
	if len(u) > len(to) {
		u = append(u[:len(to)-1:len(to)-1], 0)
	}
	copy(to, u)
}

func shellNotify(action uintptr) bool {
	r, _, _ := shell32.NewProc("Shell_NotifyIconW").Call(action, uintptr(unsafe.Pointer(&trayIcon)))
	return r != 0
}

func trayMessage(msg string) {
	if !trayLive {
		return
	}
	n := trayIcon
	n.flags = 0x10
	fill(n.title[:], "Axolotl")
	fill(n.info[:], msg)
	shell32.NewProc("Shell_NotifyIconW").Call(1, uintptr(unsafe.Pointer(&n)))
}

func trayProc(wnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch {
	case msg == 0x8001 && lp&0xffff == 0x0202, msg == 0x8001 && lp&0xffff == 0x0405: // click, or click on a message
		go openWindow(windowURL())
		return 0
	case msg == 0x8001 && lp&0xffff == 0x0205:
		trayMenu(wnd)
		return 0
	case msg == trayMade && trayMade != 0:
		shellNotify(0)
		return 0
	}
	r, _, _ := user32.NewProc("DefWindowProcW").Call(wnd, uintptr(msg), wp, lp)
	return r
}

func trayMenu(wnd uintptr) {
	m, _, _ := user32.NewProc("CreatePopupMenu").Call()
	add := user32.NewProc("AppendMenuW")
	add.Call(m, 0, 1, uintptr(unsafe.Pointer(w16("Open Axolotl"))))
	add.Call(m, 0, 2, uintptr(unsafe.Pointer(w16("Regenerate all apps"))))
	add.Call(m, 0x800, 0, 0)
	add.Call(m, 0, 3, uintptr(unsafe.Pointer(w16("Quit"))))
	var p struct{ x, y int32 }
	user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&p)))
	user32.NewProc("SetForegroundWindow").Call(wnd) // so the menu closes when you click elsewhere
	c, _, _ := user32.NewProc("TrackPopupMenu").Call(m, 0x0100|0x0002, uintptr(p.x), uintptr(p.y), 0, wnd, 0)
	user32.NewProc("DestroyMenu").Call(m)
	switch c {
	case 1:
		go openWindow(windowURL())
	case 2:
		go tellRunning("regenerate-all")
	case 3:
		shellNotify(2)
		quit()
	}
}

func tray() {
	runtime.LockOSThread()
	inst, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	name := w16("AxolotlTray")
	c := wndClass{proc: syscall.NewCallback(trayProc), instance: inst, name: name}
	c.size = uint32(unsafe.Sizeof(c))
	user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&c)))
	wnd, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, 0, inst, 0)
	if wnd == 0 {
		log.Printf("tray: %v", err)
		return
	}
	r, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(w16("TaskbarCreated"))))
	trayMade = uint32(r)
	icon, _, _ := user32.NewProc("LoadIconW").Call(inst, 1)
	trayIcon = notifyIcon{wnd: wnd, id: 1, flags: 1 | 2 | 4, msg: 0x8001, icon: icon}
	trayIcon.size = uint32(unsafe.Sizeof(trayIcon))
	fill(trayIcon.tip[:], "Axolotl")
	trayLive = shellNotify(0)
	log.Printf("tray icon: %v", trayLive)
	var m winMsg
	for {
		r, _, _ := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		user32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
}
