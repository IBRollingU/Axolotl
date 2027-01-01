package main

// The guard sits in front of every conversation with Apple. Accounts get locked by repeated failed
// sign-ins, retry loops and identities shared by strangers, so Axolotl never does those things:
//
//   - It signs in only when the person presses Sign in, once per press. It never retries a password.
//   - Three refused passwords in an hour and it makes the person wait, before Apple does.
//   - If Apple says an account is locked or asks for a new sign-in, everything stops until the person acts.
//   - If Apple is busy, it waits 1 hour, then 2, 4, 8, up to a day.
//   - Requests go one at a time, with a gap between them.
//   - It never removes a certificate unless the person picks it.
//   - The sign-in server must be your own. Known public ones are refused, and there is no fallback.

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Guard struct {
	Stop      string      `json:"stop,omitempty"` // "locked" or "signin": waits for the person
	Why       string      `json:"why,omitempty"`
	Since     time.Time   `json:"since,omitempty"`
	Until     time.Time   `json:"until,omitempty"` // a pause that ends by itself
	Pauses    int         `json:"pauses,omitempty"`
	BadTries  []time.Time `json:"badTries,omitempty"`
	LastApple time.Time   `json:"lastApple,omitempty"`
	// Addresses Apple said are locked, when they aren't the one signed in. A mistyped address can be somebody
	// else's, so it must never keep another one out.
	Locked []string `json:"locked,omitempty"`
}

func (g *Guard) lockedFor(email string) bool {
	for _, x := range g.Locked {
		if strings.EqualFold(x, email) {
			return true
		}
	}
	return false
}

// lock remembers that Apple locked this address.
func (g *Guard) lock(email string) {
	if email != "" && !g.lockedFor(email) {
		g.Locked = append(g.Locked, email)
	}
}

const (
	maxBadTries = 3
	freeApps    = 3
	freeNewIDs  = 10
	week        = 7 * 24 * time.Hour
)

var appleGap = 20 * time.Second // the shortest time between two conversations with Apple

type Problem struct{ Kind, Msg string }

func (p *Problem) Error() string { return p.Msg }

func problem(kind, msg string) *Problem { return &Problem{kind, msg} }

func kindOf(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.Kind
	}
	return "other"
}

// lockedMsg names the address, because the one that's locked may be a typo and not the person's own.
func lockedMsg(email string) string {
	return "Apple says " + maskEmail(email) + " is locked. If that isn’t your email, type the right one. If it is, unlock it at iforgot.apple.com, then press “I’ve unlocked it”."
}

const (
	msgLocked = "Apple locked this Apple ID for security. Unlock it at iforgot.apple.com, then come back and press “I’ve unlocked it”. Axolotl won’t contact Apple until you do."
	msgSignIn = "Apple wants you to sign in again. Open Axolotl on your computer and sign in to your Apple ID."
)

var problems = []struct {
	re        *regexp.Regexp
	kind, msg string
}{
	{regexp.MustCompile(`Failed to send SMS`), "sms", "Apple won’t text a code to this computer. Use the code that shows on an iPhone, iPad or Mac where this Apple ID is signed in."},
	{regexp.MustCompile(`axolotl_refused`), "update", "Apple changed something and is turning Axolotl away. It isn’t your email or password, and your account wasn’t used. Check for a new version in Settings."},
	{regexp.MustCompile(`-80046|-22410|-80045|-29004`), "blocked", "Apple didn’t accept this computer’s ID, so your password isn’t the problem. Don’t keep trying. Check for a new version of Axolotl in Settings."},
	{regexp.MustCompile(`SRP error (403|503)\b`), "blocked", "Apple turned the sign-in away before looking at your password, so your password isn’t the problem. Don’t keep trying. Check for a new version of Axolotl in Settings."},
	{regexp.MustCompile(`-20209|-20751|account (has been |is )?locked|locked for security`), "locked", msgLocked},
	{regexp.MustCompile(`-20970|-80002`), "email", "Apple doesn’t know that email. Your password wasn’t checked. Look for a typo, and check the part after the @."},
	{regexp.MustCompile(`-20101|-20283|-22406|Your Apple (ID|Account) or password`), "password", "Apple didn’t accept that email or password. Press Show password and check every letter, because keyboards can type symbols differently. Then try once more."},
	{regexp.MustCompile(`Bad 2FA code|-21669`), "code", "That code wasn’t right. Start again and Apple will send a new one."},
	{regexp.MustCompile(`-29003|(?i)anisette`), "server", "Something went wrong while making this computer’s ID. Wait a minute, then try again."},
	{regexp.MustCompile(`team_unavailable`), "team", "Apple says the developer account Axolotl was using isn’t active any more. Choose another one in Settings, Account."},
	{regexp.MustCompile(`certificate_reset_required`), "certs", "This Apple ID already has as many certificates as it’s allowed. Choose one to replace in Axolotl on your computer."},
	{regexp.MustCompile(`device_class_mismatch`), "device", "Apple registered this Apple TV as the wrong kind of device, so apps for it can’t be signed. Remove the device from your Apple developer account, or use another Apple ID."},
	{regexp.MustCompile(`\b429\b|\b503\b|Too Many Requests|-22421`), "busy", "Apple is asking everyone to slow down. Axolotl will wait and try again later."},
	{regexp.MustCompile(`Account '.*' not found|No account selected|session (has )?expired|error 1100\b|status 401|HTTP request error 401|HTTP Some\(401\)`), "signin", msgSignIn},
	{regexp.MustCompile(`Additional authentication|extra step required`), "extra", "Apple needs something from you first. Sign in at account.apple.com, accept anything it asks, then try again here."},
	{regexp.MustCompile(`(?i)maximum (number of )?app ?ids?|app ?ids? limit|error 9120\b`), "ids", "This Apple ID has used its 10 new apps for the week. Try again in a few days."},
	{regexp.MustCompile(`(?i)ApplicationVerificationFailed|0xe8008024|0xe800801`), "verify", "The device didn’t accept the signature. Check the date on the device, then try again. If it keeps happening, this Apple ID may not be able to sign apps."},
	{regexp.MustCompile(`(?i)maximum number of (installed )?apps|MIInstallerErrorDomain.*13\b|free developer profile`), "slots", "This device already has 3 apps signed with a free Apple ID. Remove one from the device first."},
	{regexp.MustCompile(`(?i)Pair verify failed|pair again|pairing file`), "pair", "This device forgot your computer. Pair it again in Axolotl on your computer."},
	{regexp.MustCompile(`can't install to target device type`), "platform", "This app isn’t made for that kind of device."},
	{regexp.MustCompile(`(?i)connection refused|timed? ?out|unreachable|os error (10060|10061|60|61|110|111|113)\b|No devices connected|not found.*device`), "away", "Couldn’t reach the device. Turn it on and check it’s on the same network as your computer."},
	{regexp.MustCompile(`(?i)dns error|error sending request|failed to lookup`), "offline", "Couldn’t reach Apple. Check the internet connection."},
}

var srpRe = regexp.MustCompile(`SRP error (-?\d+)`)

// explain turns what the signing engine said into something a person can act on.
func explain(out string) *Problem {
	for _, p := range problems {
		if p.re.MatchString(out) {
			if m := srpRe.FindStringSubmatch(out); m != nil && (p.kind == "email" || p.kind == "password" || p.kind == "blocked") {
				return problem(p.kind, p.msg+" ("+m[1]+")") // the number tells which of these it really was
			}
			return problem(p.kind, p.msg)
		}
	}
	if m := regexp.MustCompile(`Authentication SRP error (-\d+): ([^\n\[]{0,200})`).FindStringSubmatch(out); m != nil {
		return problem("refused", "Apple refused the sign-in: "+strings.TrimSpace(m[2])+" ("+m[1]+")") // counts as a try, so it can't be repeated endlessly
	}
	last := ""
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "Error:") {
			last = strings.TrimSpace(strings.TrimPrefix(l, "Error:"))
		}
	}
	if last == "" {
		last = "The signing engine stopped without saying why. Details are in the log."
	}
	if len(last) > 280 {
		last = last[:280] + "…"
	}
	return problem("other", last)
}

// allowed says whether Axolotl may contact Apple right now.
func (g *Guard) allowed(now time.Time) error {
	if g.Stop != "" {
		return problem(g.Stop, g.Why)
	}
	if now.Before(g.Until) {
		return problem("busy", g.Why+" Next try: "+g.Until.Local().Format("Mon 15:04")+".")
	}
	return nil
}

func (g *Guard) maySignIn(email string, now time.Time) error {
	if g.lockedFor(email) {
		return problem("locked", lockedMsg(email))
	}
	if now.Before(g.Until) && !strings.HasPrefix(g.Why, "Your sign-in server") { // a server hiccup is no reason to keep someone out
		return problem("busy", g.Why+" Next try: "+g.Until.Local().Format("Mon 15:04")+".")
	}
	recent := g.BadTries[:0:0]
	for _, t := range g.BadTries {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	g.BadTries = recent
	if len(recent) >= maxBadTries {
		return problem("wait", "Apple refused the last 3 tries, and more could lock the account. Check the password at account.apple.com, then try again after "+recent[0].Add(time.Hour).Local().Format("15:04")+".")
	}
	return nil
}

// saw records how a conversation with Apple went.
func (g *Guard) saw(kind string, now time.Time) {
	g.LastApple = now
	switch kind {
	case "":
		*g = Guard{LastApple: now, Locked: g.Locked}
	case "locked":
		g.Stop, g.Why, g.Since = "locked", msgLocked, now
	case "signin":
		g.Stop, g.Why, g.Since = "signin", msgSignIn, now
	case "password", "code", "email", "refused", "blocked", "sms":
		g.BadTries = append(g.BadTries, now)
	case "busy", "server":
		wait := time.Hour << min(g.Pauses, 5)
		if wait > 24*time.Hour {
			wait = 24 * time.Hour
		}
		g.Pauses++
		g.Until, g.Since = now.Add(wait), now
		g.Why = "Apple is busy."
		if kind == "server" {
			g.Why = "Your sign-in server didn’t work."
		}
	}
}

// Sign-in servers used by thousands of strangers. Sharing one identity with them is what gets accounts locked.
var publicServers = []string{"ani.sidestore.io", "ani.sidestore.app", "mac-ani.jkcoxson.com", "ani.jkcoxson.com", "ani.f1sh.me",
	"ani.iloader.app", "iamgasgass-anisette.onrender.com", "ani.sidestore.zip", "ani.846969.xyz", "ani.neoarz.xyz", "ani.npeg.us", "ani.stikstore.app"}

func checkSignInServer(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" {
		return "", errors.New("That isn’t a web address. It should look like https://my-server.onrender.com")
	}
	h := strings.ToLower(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (h == "127.0.0.1" || h == "localhost")) {
		return "", errors.New("The address has to start with https://")
	}
	for _, p := range publicServers {
		if h == p {
			return "", errors.New("That’s a public server shared by thousands of people, which is what gets Apple IDs locked. Use your own.")
		}
	}
	return raw, nil
}

// builtInServer is put in by the build, so people who download Axolotl have nothing to set up.
var builtInServer = ""

func (d *Data) signInServer() string {
	if d.SignInOwn != "" {
		return d.SignInOwn
	}
	if on, _, u := madeHere(); on {
		return orElse(u, "http://127.0.0.1:9") // the real address once it runs
	}
	if d.SignInSite != "" {
		return d.SignInSite
	}
	s, _ := checkSignInServer(builtInServer)
	return s
}

// leave is for when an account is taken off this computer: what was said about it no longer stops anyone else.
func (g *Guard) leave(email string) {
	if g.Stop == "locked" {
		g.lock(email)
	}
	g.Stop, g.Why = "", ""
}
