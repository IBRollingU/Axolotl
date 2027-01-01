// A stand-in for the signing engine, for tests. It prints and asks exactly what the real one does,
// but contacts nobody. A file named "mode" in $FAKE_DIR says how it should behave.
package main

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func info(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "[%s INFO  plumesign::commands] %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(f, a...))
}
func die(f string, a ...any) { fmt.Fprintf(os.Stderr, "Error: "+f+"\n", a...); os.Exit(1) }

func main() {
	dir := os.Getenv("FAKE_DIR")
	b, _ := os.ReadFile(filepath.Join(dir, "mode"))
	mode := string(b)
	is := func(m string) bool { return strings.Contains(mode, m) }
	args := strings.Join(os.Args[1:], " ")
	l, _ := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	fmt.Fprintf(l, "%d %s | server=%s\n", time.Now().UnixMilli(), args, os.Getenv("PLUME_ANISETTE_URL"))
	in := bufio.NewReader(os.Stdin)
	line := func() string { s, _ := in.ReadString('\n'); return strings.TrimSpace(s) }
	opt := func(n string) string {
		for i, a := range os.Args {
			if a == n && i+1 < len(os.Args) {
				return os.Args[i+1]
			}
		}
		return ""
	}
	root := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "PlumeImpactor")
	os.MkdirAll(filepath.Join(root, "pairing_files"), 0o700)
	// what the real one prints each time it asks Apple for the teams
	team := "FREE1"
	teams := func() {
		want, paid := os.Getenv("AXOLOTL_TEAM"), "waiting"
		if is("member") {
			paid = "active"
		}
		if want != "" {
			team = want
		}
		using := func(t string) string {
			if t == team {
				return "using"
			}
			return "other"
		}
		kind := "free"
		if is("paid") { // the free team itself was upgraded
			kind = "paid"
		}
		fmt.Println("AXOLOTL TEAM FREE1 " + kind + " active " + using("FREE1") + " Del (Personal Team)")
		if is("member") || is("bought") {
			fmt.Println("AXOLOTL TEAM PAID1 paid " + paid + " " + using("PAID1") + " Del")
		}
		if team == "PAID1" && !is("member") {
			die("[team_unavailable] The chosen team can't be used")
		}
	}
	switch {
	case strings.HasPrefix(args, "account teams"):
		teams()
	case strings.HasPrefix(args, "--backend"):
		http.ListenAndServe(opt("--listen"), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"client_info":"x","user_agent":"y"}`) }))
	case strings.HasPrefix(args, "account login"):
		fmt.Print("Enter password: ")
		pw := line()
		fmt.Println("Logging in...")
		if is("flaky") {
			if n, _ := os.ReadFile(filepath.Join(dir, "calls")); strings.Count(string(n), "account login") < 3 {
				die("Anisette error: Invalid argument anisette server returned HTTP 503 Service Unavailable; please try again later")
			}
		}
		if is("noserver") {
			die("Anisette error: nope")
		}
		if is("locked") {
			die("Authentication SRP error -20209: This Apple Account has been locked for security reasons.")
		}
		if is("503") {
			die("HTTP request error 503 attempting to connect to https://gsa.apple.com")
		}
		if pw != "right password" {
			die("Authentication SRP error -20101: Your Apple Account or password was incorrect.")
		}
		info("Enter the code sent to your device, or type 'sms' to receive it by text message: ")
		c := line()
		if c == "sms" {
			info("Enter the code sent via SMS: ")
			c = line()
		}
		if c != "123456" {
			die("Bad 2FA code")
		}
		os.WriteFile(filepath.Join(root, "accounts.json"), []byte("{}"), 0o600)
		info("Successfully logged in and account saved.")
	case strings.HasPrefix(args, "account logout"):
		os.Remove(filepath.Join(root, "accounts.json"))
	case strings.HasPrefix(args, "pair "):
		fmt.Print("Enter PIN:")
		if line() != "654321" {
			die("wrong PIN")
		}
		os.WriteFile(filepath.Join(root, "pairing_files", "TV-1.plist"), []byte("x"), 0o600)
		os.WriteFile(filepath.Join(root, "pairing_files", "TV-1.json"), []byte(`{"name":"Living Room","model":"AppleTV14,1","remotepairing_udid":"TV-1"}`), 0o600)
		info("SUCCESS: Remote pairing file saved")
	case strings.HasPrefix(args, "check find-pairing"):
		if opt("--auth-tag") != "tagTV1" {
			die("Failed to validate pairing for %s", opt("--identifier"))
		}
		fmt.Println("UDID: `TV-1`")
	case strings.HasPrefix(args, "device-id"):
		if is("nousb") {
			die("Connection refused (os error 111)")
		}
		fmt.Println("00008110-000A1B2C3D4E5F60 (USB)")
	case strings.HasPrefix(args, "device-info"):
		if is("untrusted") {
			die("unexpected response: missing PairRecordData in pair record response")
		}
		fmt.Println(`<?xml version="1.0"?><plist version="1.0"><dict><key>DeviceName</key><string>Del's iPhone</string><key>ProductType</key><string>iPhone15,2</string></dict></plist>`)
	case strings.HasPrefix(args, "certificate list"):
		info("You have 2 certificates registered.")
		info(" - `Apple Development: a@b.c` with the serial number `AAA111`, status `Issued`, inuse `0`, expires `Some(2027-01-01T00:00:00Z)`, from the machine named `Old PC`.")
		info(" - `Apple Development: a@b.c` with the serial number `BBB222`, status `Issued`, inuse `0`, expires `None`, from the machine named ``.")
	case strings.HasPrefix(args, "sign"):
		info("Restoring session for a•••@b.c...")
		time.Sleep(300 * time.Millisecond)
		switch {
		case is("expired"):
			die("Developer API error 1100 (HTTP Some(200)): Your session has expired. Please log in. [URL: x]")
		case is("locked"):
			die("Authentication SRP error -20209: locked")
		case is("busy"):
			die("HTTP request error 429 attempting to connect to https://developerservices2.apple.com")
		case is("certs") && opt("--revoke-certificate") == "":
			die("[certificate_reset_required] The certificate limit of this account is reached")
		case is("norenew") && strings.Contains(args, "--refresh"):
			die("something odd about that app")
		case is("weird"):
			die("something nobody has seen before")
		}
		teams()
		info("Registering device: X (%s)", opt("--udid"))
		info("Archive bundle progress: 50%%")
		info("AFC upload progress: 50%%")
		time.Sleep(200 * time.Millisecond)
		info("Installation progress: 90%%")
		days := 7
		if is("paid") || team == "PAID1" {
			days = 364
		}
		if is("short") {
			days = 2
		}
		n := time.Now().UTC()
		os.WriteFile(opt("--output-provision"), []byte("0\x82junk<?xml version=\"1.0\"?><plist version=\"1.0\"><dict><key>CreationDate</key><date>"+n.Format(time.RFC3339)+"</date><key>ExpirationDate</key><date>"+n.AddDate(0, 0, days).Format(time.RFC3339)+"</date></dict></plist>junk"), 0o600)
		info("Installation complete!")
	default:
		die("unexpected: %s", args)
	}
}
