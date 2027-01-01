# Used by the build, on a real Windows computer: opens Axolotl's window, starts choosing a picture and closes the
# chooser, the way a person would. The window has to stay, and closing it has to really close it.
import ctypes, json, os, shutil, subprocess, sys, time, urllib.request
from playwright.sync_api import sync_playwright
exe = os.path.abspath(sys.argv[1]); shots = os.path.abspath("shots"); os.makedirs(shots, exist_ok=True)
local = os.environ["LOCALAPPDATA"]; home = local + r"\Axolotl"; place = local + r"\Programs\Axolotl\Axolotl.exe"
for n in ("Axolotl.exe", "msedgewebview2.exe"):  # nothing left over from an earlier check
    subprocess.run(["taskkill", "/f", "/im", n], capture_output=True)
time.sleep(3)
shutil.rmtree(home, ignore_errors=True); os.makedirs(os.path.dirname(place), exist_ok=True); shutil.copy(exe, place)
u = ctypes.windll.user32; window = lambda: u.FindWindowW("AxolotlWindow", None); chooser = lambda: u.FindWindowW("#32770", None)
def shot(n):
    from PIL import ImageGrab
    ImageGrab.grab().save(os.path.join(shots, n + ".png"))
def until(what, f, secs=30):
    end = time.time() + secs
    while time.time() < end:
        try:
            v = f()
            if v: print("ok  ", what); return v
        except Exception: pass
        time.sleep(.25)
    shot("window-failed"); print(open(home + r"\axolotl.log").read()); sys.exit("FAILED: " + what)
def ask(p):
    r = urllib.request.Request("http://127.0.0.1:5176/api/" + p, b"{}", {"X-Axolotl": "1", "Cookie": "axolotl=" + open(home + r"\window.key").read()})
    return json.load(urllib.request.urlopen(r, timeout=10))
try:
    subprocess.Popen([place])
    w = until("the window opens", window, 60); time.sleep(8)
    until("the window can be driven", lambda: urllib.request.urlopen("http://127.0.0.1:9222/json/version", timeout=3).status == 200, 40)
    with sync_playwright() as p:
        b = p.chromium.connect_over_cdp("http://127.0.0.1:9222"); g = b.contexts[0].pages[0]; g.set_default_timeout(20000)
        for n in range(3):
            g.click("[data-page=settings]"); g.click("[data-key=account]"); g.click("[data-do=photo]")
            c = until("the picture chooser opens", chooser); time.sleep(1)
            u.PostMessageW(w, 7, 0, 0); time.sleep(.5)  # as when the window behind it is clicked
            if n == 0: shot("4-chooser")
            until("the chooser closes", lambda: not chooser() or (u.PostMessageW(chooser(), 0x10, 0, 0), time.sleep(1), not chooser())[2]); time.sleep(3)  # it can miss the first ask while it is still opening
            assert window() == w, "the window was replaced"; print("ok   the window stayed")
        assert g.evaluate("document.body.classList.contains('win')"); g.click("[data-key=look]"); g.click("[data-key=christmas]"); g.click("[data-page=apps]"); time.sleep(3); shot("5-christmas")
        import plistlib, zipfile
        ipa = os.path.join(os.environ["TEMP"], "My App.ipa"); z = zipfile.ZipFile(ipa, "w")
        z.writestr("Payload/A.app/Info.plist", plistlib.dumps({"CFBundleIdentifier": "x.y", "CFBundleName": "Clicked", "CFBundleExecutable": "A", "CFBundleShortVersionString": "1", "CFBundleSupportedPlatforms": ["AppleTVOS"], "UIDeviceFamily": [3]})); z.writestr("Payload/A.app/A", b"x"); z.close()
        os.startfile(ipa)  # the same as a double-click
        until("a double-clicked app opens in Axolotl", lambda: "Clicked" in g.inner_text("dialog")); shot("7-clicked"); assert window() == w
    # Asked without Playwright, which makes every page believe it is always visible.
    from websockets.sync.client import connect
    page = next(x for x in json.load(urllib.request.urlopen("http://127.0.0.1:9222/json", timeout=5)) if x["type"] == "page" and ":5176" in x["url"])
    with connect(page["webSocketDebuggerUrl"]) as c:
        def js(x):
            c.send(json.dumps({"id": 1, "method": "Runtime.evaluate", "params": {"expression": x, "returnByValue": True}}))
            while True:
                m = json.loads(c.recv(timeout=10))
                if m.get("id") == 1: return m["result"]["result"].get("value")
        print("before:", js("document.visibilityState + ' ' + document.hasFocus()"))
        u.ShowWindow(w, 6); until("minimizing stops the drawing", lambda: js("document.hidden") and js("document.body.classList.contains('rest')"))
        u.ShowWindow(w, 9); until("and it comes back", lambda: not js("document.hidden")); time.sleep(2); shot("6-back")
        print("after:", js("document.visibilityState + ' ' + document.hasFocus()"))
    def off():
        return "Axolotl.exe" not in subprocess.run(["tasklist", "/fi", "imagename eq Axolotl.exe"], capture_output=True, text=True).stdout
    assert not off(), "the check can't see Axolotl running"
    u.PostMessageW(w, 0x10, 0, 0)
    until("closing the window closes it", lambda: not window()); until("nothing is left running", off, 20); time.sleep(6); assert not window() and off(), "it opened again by itself"; assert "closed with its window" in open(home + r"\axolotl.log").read(); print("ok   it stays closed")
    assert subprocess.run(["reg", "query", r"HKCU\Software\Microsoft\Windows\CurrentVersion\Run", "/v", "Axolotl"], capture_output=True).returncode, "it still starts at login"
    subprocess.Popen([place]); w = until("it opens again", window, 60); time.sleep(8)
    r = urllib.request.Request("http://127.0.0.1:5176/api/startup", b'{"on":"1"}', {"X-Axolotl": "1", "Cookie": "axolotl=" + open(home + r"\window.key").read()}); urllib.request.urlopen(r, timeout=10).read()
    u.PostMessageW(w, 0x10, 0, 0); until("with the switch on, the window closes", lambda: not window()); time.sleep(5); assert not off(), "it should have stayed in the background"; print("ok   and it stays in the background")
    ask("show"); until("it opens again when asked", window)
    log = open(home + r"\axolotl.log").read(); print(log); assert "using Edge" not in log
finally:
    subprocess.run(["taskkill", "/f", "/im", "Axolotl.exe"], capture_output=True)
