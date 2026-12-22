"""Used only by the build, on a real Windows computer. Starts signing in with a made-up account that doesn't exist,
to see whether Apple reads the request. A normal "no such account" answer is what we want. 403 or 503 means Apple
turned the request away unread, so nobody could sign in, and that version isn't published."""
import os, re, subprocess, sys, threading, uuid
engine, url = sys.argv[1], sys.argv[2]
ok = True
for n in range(1, 6):  # five times as a brand-new computer, because about half of all new IDs start out unusable
    d = os.path.abspath(f"signin-try{n}"); os.makedirs(d, exist_ok=True)
    env = {**os.environ, "APPDATA": d, "TMP": d, "TEMP": d, "PLUME_ANISETTE_URL": url, "RUST_LOG": "info", "NO_COLOR": "1"}
    who = f"axolotl-build-{uuid.uuid4().hex[:12]}@icloud.com"
    p = subprocess.Popen([engine, "account", "login", "-u", who], env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    t = threading.Timer(200, p.kill); t.start()
    out = p.communicate(b"not-a-real-password\n")[0].decode("utf-8", "replace"); t.cancel()
    print(f"--- new computer {n}\n{out[-1800:]}")
    m = re.search(r"SRP error (-?\d+)", out)
    if not m or int(m[1]) >= 0 or m[1] in ("-29004", "-29003", "-80045", "-22410"):
        ok = False
        print(f"::error title=Sign-in is blocked::New computer {n}: {m[1] if m else 'no answer from Apple'}")
if not ok: sys.exit(1)
print("::notice title=Sign-in reaches Apple::Apple read the request and said there's no such account, as it should, on 5 new computers out of 5.")
sys.stdout.flush(); os._exit(0)
