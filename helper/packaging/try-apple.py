"""Used only by the GitHub build. Makes a throwaway computer ID the way Axolotl does and asks Apple's sign-in to
start for an account that doesn't exist. No password is involved, not even a made-up one: this is the step before it.
Some new IDs are refused for good (-29004), so, like the app, it makes another until Apple accepts one."""
import base64, datetime, hashlib, json, os, plistlib, ssl, sys, time, urllib.error, urllib.request, uuid
from websockets.sync.client import connect

ca, url = sys.argv[1], sys.argv[2]
b64 = lambda b: base64.b64encode(b).decode()
now = lambda: datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
tls = ssl.create_default_context(cafile=ca)
tls.verify_flags &= ~getattr(ssl, "VERIFY_X509_STRICT", 0)


# Since 25 December 2026 Apple turns away a sign-in that doesn't say which app is asking.
NAMED = {"X-Apple-Client-App-Name": "Axolotl", "X-Apple-I-Client-Bundle-Id": "com.ibrollingu.axolotl"}
SERIAL = "C02000000000"  # made up, like the rest of this Mac: IDs made without one are nearly all refused


def post(path, body, head):
    r = urllib.request.Request(path, plistlib.dumps(body) if body is not None else None, head)
    return plistlib.loads(urllib.request.urlopen(r, timeout=30, context=tls).read())


def answer(info, agent):
    me = os.urandom(16)
    head = {"X-Mme-Client-Info": info, "User-Agent": agent, "Content-Type": "text/x-xml-plist", "X-Apple-I-MD-LU": hashlib.sha256(me).hexdigest(),
            "X-Mme-Device-Id": str(uuid.UUID(bytes=me)), "X-Apple-I-Client-Time": now(), "X-Apple-I-TimeZone": "UTC", "X-Apple-Locale": "en_US", "X-Apple-I-SRL-NO": SERIAL, **NAMED}
    where = post("https://gsa.apple.com/grandslam/GsService2/lookup", None, head)["urls"]
    state = given = None
    with connect(url.replace("http", "ws", 1) + "/v3/provisioning_session", max_size=8 << 20) as ws:
        for text in ws:
            m = json.loads(text)
            if m["result"] == "GiveIdentifier":
                ws.send(json.dumps({"identifier": b64(me)}))
            elif m["result"] == "GiveStartProvisioningData":
                ws.send(json.dumps({"spim": post(where["midStartProvisioning"], {"Header": {}, "Request": {}}, head)["Response"]["spim"]}))
            elif m["result"] == "GiveEndProvisioningData":
                a = post(where["midFinishProvisioning"], {"Header": {}, "Request": {"cpim": m["cpim"]}}, head)["Response"]
                given = str(a.get("X-Apple-I-MD-RINFO"))
                ws.send(json.dumps({"ptm": a["ptm"], "tk": a["tk"], "X-Apple-I-MD-RINFO": given}))
            elif m["result"] == "ProvisioningSuccess":
                state = m["adi_pb"]
                break
            else:
                raise RuntimeError(m["result"])
    r = urllib.request.Request(url + "/v3/get_headers", json.dumps({"identifier": b64(me), "adi_pb": state}).encode(), {"Content-Type": "application/json"})
    got = json.load(urllib.request.urlopen(r, timeout=30))
    cpd = {k: got[k] for k in ("X-Apple-I-MD", "X-Apple-I-MD-M", "X-Apple-I-MD-RINFO")}
    cpd |= {k: head[k] for k in ("X-Apple-I-MD-LU", "X-Mme-Device-Id", "X-Apple-I-TimeZone", "X-Apple-Locale")}
    cpd |= {"X-Apple-I-Client-Time": now(), "X-Apple-I-SRL-NO": SERIAL, "capp": "Axolotl", "bootstrap": "true", "icscrec": "true", "loc": "en_GB", "pbe": "false", "prkgen": "true", "svct": "iCloud"}
    ask = {"Header": {"Version": "1.0.1"}, "Request": {"A2k": b"\x01" + os.urandom(255), "cpd": cpd, "o": "init", "ps": ["s2k", "s2k_fo"], "u": f"axolotl.{uuid.uuid4().hex[:14]}@icloud.com"}}
    h = {"Content-Type": "text/x-xml-plist", "Accept": "*/*", "X-MMe-Client-Info": info, **NAMED,
         "User-Agent": "akd/1.0 CFNetwork/808.1.4" if "<Windows;" in info else "akd/1.0 CFNetwork/978.0.7 Darwin/18.7.0"}  # as the engine sends it
    try:
        s = post("https://gsa.apple.com/grandslam/GsService2", ask, h)["Response"]
        s = s.get("Status", s)
        code, say = s.get("ec"), s.get("em", "")
    except urllib.error.HTTPError as e:
        code, say = e.code, "turned away unread"
    return code, say, given, got["X-Apple-I-MD-RINFO"]


mine = json.load(urllib.request.urlopen(url + "/v3/client_info", timeout=20))
for n in range(1, 21):
    try:
        r = answer(mine["client_info"], mine["user_agent"])
    except Exception as e:
        r = (type(e).__name__, str(e)[:200], None, None)
    print(f"ID {n}: answer {r[0]} {r[1]!r}", flush=True)
    if isinstance(r[0], int) and r[0] not in (403, 503, -29004, -29003, -80045, -80009, -80010, -22410):
        print(f"::notice title=Apple accepts the computer ID::ID number {n} was accepted ({r[0]} {r[1]})")
        break
    time.sleep(4)
else:
    print(f"::error title=Apple doesn't accept the computer ID::{r[0]} {r[1]}")
    sys.exit(1)
