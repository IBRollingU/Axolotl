// Axolotl's window and menu bar icon on a Mac. The background part starts this, tells it when to show the
// window by writing "show", and serves the page. It only ever talks to this computer.
import Cocoa
import Metal
import WebKit

/// The strip along the top that moves the window. The page fills the whole window, so without this it takes every click.
final class Strip: NSView {
    override var mouseDownCanMoveWindow: Bool { return true }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { return true }
    override func mouseDown(with event: NSEvent) { window?.performDrag(with: event) }
}

final class App: NSObject, NSApplicationDelegate, NSWindowDelegate, NSMenuDelegate, WKUIDelegate, WKNavigationDelegate, WKScriptMessageHandler {
    let start: URL
    let base: String
    let key: String
    var window: NSWindow?
    var web: WKWebView?
    var item: NSStatusItem?
    var state: [String: Any] = [:]

    init(start: URL, key: String) {
        self.start = start
        self.key = key
        self.base = "http://127.0.0.1:\(start.port ?? 5176)"
        super.init()
    }

    func applicationDidFinishLaunching(_ n: Notification) {
        let bar = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        let icon = NSImage(systemSymbolName: "arrow.triangle.2.circlepath", accessibilityDescription: "Axolotl")
        icon?.isTemplate = true
        bar.button?.image = icon
        bar.button?.imagePosition = .imageLeading
        let menu = NSMenu()
        menu.delegate = self
        bar.menu = menu
        item = bar
        buildMainMenu()
        listen()
        refresh()
        _ = Timer.scheduledTimer(timeInterval: 30, target: self, selector: #selector(refresh), userInfo: nil, repeats: true)
        if ProcessInfo.processInfo.environment["AXOLOTL_SHOW"] == "1" { show() }
        if ProcessInfo.processInfo.environment["AXOLOTL_TRY"] == "1" { DispatchQueue.main.asyncAfter(deadline: .now() + 2) { self.tryOut() } }
        if ProcessInfo.processInfo.environment["AXOLOTL_TRY"] == "close" { DispatchQueue.main.asyncAfter(deadline: .now() + 8) { self.window?.performClose(nil) } }
    }

    // Used by the build: is the top of the window for moving it, and is the green button off?
    func tryOut() {
        guard let w = window, let all = w.contentView, let edge = all.superview else { exit(2) }
        func at(_ fromTop: CGFloat) -> String {
            let p = NSPoint(x: all.bounds.midX, y: all.bounds.height - fromTop)
            return edge.hitTest(all.convert(p, to: edge.superview)).map { String(describing: type(of: $0)) } ?? "nothing"
        }
        let top = at(12), page = at(200), green = w.standardWindowButton(.zoomButton)?.isEnabled ?? false
        print("top: \(top), page: \(page), green button on: \(green), size: \(Int(all.bounds.width))x\(Int(all.bounds.height))")
        exit((top == "Strip" || top.contains("Titlebar")) && page.hasPrefix("WK") && !green ? 0 : 1)
    }

    // The background part writes a line when the window should open, and closes the pipe when it quits.
    func listen() {
        DispatchQueue.global().async {
            while let line = readLine() {
                if line == "show" { DispatchQueue.main.async { self.show() } }
            }
            DispatchQueue.main.async { NSApp.terminate(nil) }
        }
    }

    func buildMainMenu() {
        let bar = NSMenu(), app = NSMenuItem(), edit = NSMenuItem()
        bar.addItem(app)
        bar.addItem(edit)
        let a = NSMenu()
        a.addItem(withTitle: "Hide Axolotl", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
        a.addItem(withTitle: "Close Window", action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")
        let quit = NSMenuItem(title: "Quit Axolotl", action: #selector(quitAll), keyEquivalent: "q")
        quit.target = self
        a.addItem(quit)
        app.submenu = a
        let e = NSMenu(title: "Edit")
        e.addItem(withTitle: "Undo", action: Selector(("undo:")), keyEquivalent: "z")
        e.addItem(withTitle: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        e.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        e.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        e.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        edit.submenu = e
        NSApp.mainMenu = bar
    }

    @objc func show() {
        NSApp.setActivationPolicy(.regular)
        if window == nil {
            let conf = WKWebViewConfiguration()
            // Without graphics acceleration everything is drawn by the processor, so the page keeps its scenery still.
            conf.applicationNameForUserAgent = MTLCreateSystemDefaultDevice() == nil ? "AxolotlMac AxolotlSlow" : "AxolotlMac"
            conf.userContentController.add(self, name: "axolotl")
            let view = WKWebView(frame: .zero, configuration: conf)
            view.uiDelegate = self
            view.navigationDelegate = self
            let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 860, height: 540),
                             styleMask: [.titled, .closable, .miniaturizable, .fullSizeContentView],
                             backing: .buffered, defer: false)
            w.title = "Axolotl"
            w.titleVisibility = .hidden
            w.titlebarAppearsTransparent = true
            w.collectionBehavior = [.fullScreenNone]
            w.backgroundColor = NSColor(red: 0.055, green: 0.067, blue: 0.188, alpha: 1)
            w.isReleasedWhenClosed = false
            w.delegate = self
            let all = NSView(frame: NSRect(x: 0, y: 0, width: 860, height: 540))
            let strip = Strip(frame: NSRect(x: 0, y: 510, width: 860, height: 30)) // as tall as the page's own top bar
            view.frame = all.bounds
            view.autoresizingMask = [.width, .height]
            strip.autoresizingMask = [.width, .minYMargin]
            all.addSubview(view)
            all.addSubview(strip)
            w.contentView = all
            w.standardWindowButton(.zoomButton)?.isEnabled = false // the size is chosen in Settings
            w.center()
            w.setFrameAutosaveName("AxolotlMain")
            window = w
            grow(UserDefaults.standard.bool(forKey: "large"), animate: false)
            web = view
            view.load(URLRequest(url: start))
        }
        call("opened", post: true) { _ in }
        window?.makeKeyAndOrderFront(nil)
        window?.orderFrontRegardless()
        NSApp.activate(ignoringOtherApps: true)
    }

    // Axolotl comes in two sizes and can't be stretched, so there's never a lot of empty space.
    func grow(_ big: Bool, animate: Bool) {
        guard let w = window else { return }
        UserDefaults.standard.set(big, forKey: "large")
        var size = big ? NSSize(width: 1040, height: 680) : NSSize(width: 860, height: 540)
        if let s = (w.screen ?? NSScreen.main)?.visibleFrame.size { // never bigger than the screen
            size = NSSize(width: min(size.width, s.width), height: min(size.height, s.height))
        }
        w.contentMinSize = NSSize(width: 1, height: 1)
        w.contentMaxSize = NSSize(width: 4000, height: 4000)
        let old = w.frame, new = w.frameRect(forContentRect: NSRect(origin: .zero, size: size)).size
        let at = NSRect(x: old.midX - new.width / 2, y: old.midY - new.height / 2, width: new.width, height: new.height)
        w.setFrame(w.constrainFrameRect(at, to: w.screen), display: true, animate: animate)
        w.contentMinSize = size
        w.contentMaxSize = size
    }

    func windowShouldZoom(_ w: NSWindow, toFrame: NSRect) -> Bool { return false } // nor by double-clicking the top

    func userContentController(_ c: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let say = message.body as? String else { return }
        if say == "normal" || say == "large" { grow(say == "large", animate: true) }
    }

    func windowWillClose(_ n: Notification) {
        NSApp.setActivationPolicy(.accessory) // leaves the Dock straight away
        call("closed", post: true) { _ in } // Axolotl closes too, unless it was asked to stay in the background
        DispatchQueue.main.async { // the page uses the most memory, and opening it again is quick
            self.web = nil
            self.window = nil
        }
    }

    func applicationShouldHandleReopen(_ a: NSApplication, hasVisibleWindows v: Bool) -> Bool {
        show()
        return true
    }

    // ---- menu bar ----
    func call(_ path: String, post: Bool, done: @escaping ([String: Any]) -> Void) {
        guard let url = URL(string: base + "/api/" + path) else { return }
        var r = URLRequest(url: url)
        r.httpShouldHandleCookies = false
        r.setValue("axolotl=" + key, forHTTPHeaderField: "Cookie")
        if post {
            r.httpMethod = "POST"
            r.httpBody = "{}".data(using: .utf8)
            r.setValue("1", forHTTPHeaderField: "X-Axolotl")
        }
        URLSession.shared.dataTask(with: r) { data, _, _ in
            guard let data = data, let j = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return }
            DispatchQueue.main.async { done(j) }
        }.resume()
    }

    @objc func refresh() {
        call("state", post: false) { [weak self] s in
            guard let self = self else { return }
            self.state = s
            let soon = self.apps().compactMap { self.hoursLeft($0) }.filter { $0 < 24 }
            self.item?.button?.title = soon.isEmpty ? "" : " !"
        }
    }

    func apps() -> [[String: Any]] { return state["apps"] as? [[String: Any]] ?? [] }

    func hoursLeft(_ a: [String: Any]) -> Double? {
        guard let ms = a["expires"] as? Double else { return nil }
        return (ms / 1000 - Date().timeIntervalSince1970) / 3600
    }

    func menuWillOpen(_ menu: NSMenu) { refresh() }

    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        let list = apps()
        if list.isEmpty { menu.addItem(withTitle: "No apps yet", action: nil, keyEquivalent: "") }
        for a in list.prefix(12) {
            let name = a["name"] as? String ?? "App"
            var text = "not installed yet"
            if a["running"] as? Bool == true {
                text = "working"
            } else if let h = hoursLeft(a) {
                text = h <= 0 ? "stopped working" : h < 48 ? "\(max(1, Int(h.rounded()))) h left" : "\(Int((h / 24).rounded())) days left"
            }
            menu.addItem(withTitle: name + ": " + text, action: nil, keyEquivalent: "")
        }
        menu.addItem(NSMenuItem.separator())
        add(menu, "Open Axolotl", #selector(show))
        if !list.isEmpty { add(menu, "Regenerate All", #selector(regenerateAll)) }
        menu.addItem(NSMenuItem.separator())
        add(menu, "Quit Axolotl", #selector(quitAll))
    }

    func add(_ menu: NSMenu, _ title: String, _ action: Selector) {
        let i = NSMenuItem(title: title, action: action, keyEquivalent: "")
        i.target = self
        menu.addItem(i)
    }

    @objc func regenerateAll() { call("regenerate-all", post: true) { [weak self] _ in self?.refresh() } }
    @objc func quitAll() { call("quit", post: true) { _ in } }

    // ---- the page ----
    @objc(webView:runOpenPanelWithParameters:initiatedByFrame:completionHandler:)
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters, initiatedByFrame frame: WKFrameInfo,
                 completionHandler: @escaping ([URL]?) -> Void) {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection
        guard let w = window else { completionHandler(nil); return }
        panel.beginSheetModal(for: w) { r in completionHandler(r == .OK ? panel.urls : nil) }
    }

    @objc(webView:createWebViewWithConfiguration:forNavigationAction:windowFeatures:)
    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for navigationAction: WKNavigationAction,
                 windowFeatures: WKWindowFeatures) -> WKWebView? {
        if let u = navigationAction.request.url, u.scheme == "https" { NSWorkspace.shared.open(u) }
        return nil
    }

    @objc(webView:decidePolicyForNavigationAction:decisionHandler:)
    func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        // links meant for a new window are handled above; the page itself stays on this computer
        let ok = navigationAction.targetFrame == nil || navigationAction.request.url?.host == "127.0.0.1"
        decisionHandler(ok ? .allow : .cancel)
    }
}

guard let link = ProcessInfo.processInfo.environment["AXOLOTL_URL"], let url = URL(string: link), url.host == "127.0.0.1",
      let key = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first(where: { $0.name == "k" })?.value else { exit(1) }
let app = NSApplication.shared
let delegate = App(start: url, key: key)
app.setActivationPolicy(.accessory)
app.delegate = delegate
app.run()
