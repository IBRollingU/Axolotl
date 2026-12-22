# Used by the build, on a real Windows computer: updates one version of Axolotl to the next the way a person
# would, and checks that the new one is running with its window open. Nothing is published if this fails.
import ctypes, glob, hashlib, http.server, json, os, shutil, subprocess, sys, threading, time, urllib.request
old, new = os.path.abspath(sys.argv[1]), os.path.abspath(sys.argv[2])
shots = os.path.abspath("shots"); os.makedirs(shots, exist_ok=True)
data = open(new, "rb").read()
class Site(http.server.BaseHTTPRequestHandler):  # stands in for GitHub
    def log_message(self, *a): pass
    def do_GET(self):
        b = data if self.path == "/Axolotl.exe" else json.dumps({"tag_name": "helper-v0.0.2", "assets": [{"name": "Axolotl.exe", "browser_download_url": "http://127.0.0.1:6001/Axolotl.exe", "digest": "sha256:" + hashlib.sha256(data).hexdigest()}]}).encode()
        self.send_response(200); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", 6001), Site).serve_forever, daemon=True).start()
local = os.environ["LOCALAPPDATA"]; home = local + r"\Axolotl"; place = local + r"\Programs\Axolotl\Axolotl.exe"
os.makedirs(os.path.dirname(place), exist_ok=True); shutil.copy(old, place)
u = ctypes.windll.user32
def window(): return u.FindWindowW("AxolotlWindow", None)
def shot(n):
    try:
        from PIL import ImageGrab
        ImageGrab.grab().save(os.path.join(shots, n + ".png"))
    except Exception as e: print("no picture:", e)
def ask(p, body=None):
    r = urllib.request.Request("http://127.0.0.1:5176/api/" + p, body, {"X-Axolotl": "1", "Cookie": "axolotl=" + open(home + r"\window.key").read()})
    return json.load(urllib.request.urlopen(r, timeout=10))
def until(what, f, secs):
    end = time.time() + secs
    while time.time() < end:
        try:
            v = f()
            if v: print("ok  ", what); return v
        except Exception: pass
        time.sleep(.25)
    shot("failed"); print(open(home + r"\axolotl.log").read() if os.path.exists(home + r"\axolotl.log") else "no log"); sys.exit("FAILED: " + what)
running = lambda v: ask("state")["version"] == v
try:
    subprocess.Popen([place, "--allow-local-http"])
    until("the old version runs", lambda: running("0.0.1"), 60); w = until("its window opens", window, 60); time.sleep(8); shot("1-before")
    assert ask("update/look", b"{}")["update"]["version"] == "0.0.2"
    ask("update", b"{}"); t = time.time(); gone = 0; last = time.time()
    while time.time() - t < 90:  # how long is there no window at all?
        now = time.time()
        if not window(): gone += now - last
        last = now
        if now - t > 3.2 and not os.path.exists(shots + r"\2-during.png"): shot("2-during")
        try:
            if running("0.0.2") and window() not in (0, w): break
        except Exception: pass
        time.sleep(.05)
    until("the new version runs by itself", lambda: running("0.0.2"), 5); until("its own window opens", lambda: window() not in (0, w), 20)
    print(f"took {time.time() - t:.1f} seconds, with no window for {gone:.1f}"); time.sleep(8); shot("3-after")
    assert open(place, "rb").read() == data, "the wrong file is in place"
    down = os.path.abspath("Downloads-Axolotl.exe"); shutil.copy(old, down); subprocess.Popen([down, "--allow-local-http"]); time.sleep(12)
    assert open(place, "rb").read() == data and running("0.0.2"), "an old download replaced the new version"; print("ok   opening an old download keeps the new version")
    print(open(home + r"\axolotl.log").read())
finally:
    subprocess.run(["taskkill", "/f", "/im", "Axolotl.exe"], capture_output=True); subprocess.run(["taskkill", "/f", "/im", "Downloads-Axolotl.exe"], capture_output=True)
