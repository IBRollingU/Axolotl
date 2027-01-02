package main

import (
	"strings"
	"testing"
	"time"
)

func TestDeviceListSaysWhatIsWrong(t *testing.T) {
	setup(t)
	pairingFlow(t)
	scan()
	if !pairable.list[0].Done {
		t.Fatal("a paired Apple TV is offered as if it were new")
	}
	mode("untrusted")
	store.edit(func(d *Data) { d.Devices = nil })
	scan()
	if !strings.Contains(cable.trouble, "trusting it") {
		t.Fatalf("%q", cable.trouble)
	}
	mode("")
	scan()
	if cable.trouble != "" {
		t.Fatal("the message stays after it's fixed")
	}
}

func TestSleepingServerNeverReachesApple(t *testing.T) {
	setup(t)
	login(t)
	old := wakeServer
	defer func() { wakeServer = old }()
	wakeServer = func() error { return problem("asleep", "x") }
	n := calls("")
	if _, err := listCerts(); kindOf(err) != "asleep" || calls("") != n || store.d.Guard.allowed(time.Now()) != nil {
		t.Fatal("Apple was contacted, or a pause was started")
	}
}

func TestServerHiccupIsRetriedWithoutAppleSeeingIt(t *testing.T) {
	setup(t)
	mode("flaky")
	login(t)
	if calls("account login") != 3 {
		t.Fatal(calls("account login"))
	}
	setup(t)
	mode("noserver")
	signIn.start("me@example.com", "right password")
	until(t, "gives up", stage("failed"))
	if calls("account login") != 3 || store.d.Guard.maySignIn("a@b.c", time.Now()) != nil {
		t.Fatal("it should stop after 3 and not lock the person out for an hour")
	}
}

func TestPluggedInButNotSeenIsExplained(t *testing.T) {
	if unseen(false, false) != "" || !strings.Contains(unseen(true, false), "Apple Devices") || !strings.Contains(unseen(true, true), "Trust") {
		t.Fatal("wrong advice")
	}
}

func TestPhoneDriverIsOfferedOnlyWhenItIsMissing(t *testing.T) {
	setPhones("", "")
	phones.opened = false
	opens := 0
	look := func(plugged, running, app bool) string {
		lookAtPhones(plugged, running, func() bool { return app }, func() { opens++ })
		return phonesView()["stage"]
	}
	if look(false, false, false) != "" || look(true, false, false) != "missing" || look(true, true, false) != "" {
		t.Fatal("offered at the wrong time")
	}
	if look(true, false, true) != "closed" || look(true, false, true) != "closed" || opens != 1 {
		t.Fatalf("Apple's app was opened %d times", opens)
	}
	setPhones("failed", "why")
	if look(true, false, false) != "failed" || look(false, false, false) != "failed" || look(true, true, false) != "" {
		t.Fatal("the reason disappeared, or stayed too long")
	}
}
