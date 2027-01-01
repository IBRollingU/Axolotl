"""Used only by the build, on a real Windows computer. Starts signing in with no address at all. Apple answers that
the address is missing (-80002) only when it accepts Axolotl and reads on. Made-up addresses can't show that: they get
-20970, which is also what Apple says when it turns the app away. Anything but -80002 stops the release."""
import os, re, subprocess, sys, threading
engine, url = sys.argv[1], sys.argv[2]
ok = True
for n in range(1, 6):  # five times as a brand-new computer, because about half of all new IDs start out unusable
    d = os.path.abspath(f"signin-try{n}"); os.makedirs(d, exist_ok=True)
    env = {**os.environ, "APPDATA": d, "TMP": d, "TEMP": d, "PLUME_ANISETTE_URL": url, "RUST_LOG": "info", "NO_COLOR": "1"}
    who = ""
    p = subprocess.Popen([engine, "account", "login", "-u", who], env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    t = threading.Timer(400, p.kill); t.start()
    out = p.communicate(b"not-a-real-password\n")[0].decode("utf-8", "replace"); t.cancel()
    print(f"--- new computer {n}\n{out[-1800:]}")
    m = re.search(r"SRP error (-?\d+)", out)
    if not m or m[1] != "-80002":
        ok = False
        print(f"::error title=Sign-in is blocked::New computer {n}: {m[1] if m else 'no answer from Apple'}")
if not ok: sys.exit(1)
print("::notice title=Sign-in reaches Apple::Apple read the request on 5 new computers out of 5, and only missed an address.")
sys.stdout.flush(); os._exit(0)
