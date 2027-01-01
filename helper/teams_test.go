package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSwitchingToAPaidAccount(t *testing.T) {
	setup(t)
	login(t)
	if err := pairingFlow(t); err != nil {
		t.Fatal(err)
	}
	a, err := addApp(ipa(t, "com.one", "AppleTVOS"), "", "TV-1")
	if err != nil {
		t.Fatal(err)
	}
	regenerate(a.ID, opts{})
	x, _ := store.app(a.ID)
	if x.LastResult != "ok" || x.Team != "FREE1" || x.OldCopy || store.d.Paid {
		t.Fatalf("free: %+v", x)
	}

	// paid, but Apple isn't done with it
	mode("bought")
	if err := checkAccount(true); err != nil || store.d.Team != "FREE1" || store.d.TeamWatch.IsZero() || len(store.d.Teams) != 2 {
		t.Fatalf("waiting: %v %+v", err, store.d.Teams)
	}
	if useTeam("PAID1") == nil {
		t.Fatal("switched before it was ready")
	}

	// ready: nothing moves until the person says so
	mode("member")
	store.edit(func(d *Data) { d.TeamsAt = time.Now().Add(-7 * time.Hour) })
	watchAccount()
	if j, ok := next(); !ok || j.key != "account" {
		t.Fatal("didn't look again")
	} else {
		j.run()
	}
	regenerate(a.ID, opts{})
	if x, _ = store.app(a.ID); x.Team != "FREE1" || x.OldCopy || store.d.Paid || !store.d.TeamWatch.IsZero() || !store.d.paidReady() {
		t.Fatalf("moved by itself: %+v", x)
	}

	// the switch fails once, because the device is off, and is tried again although the old copy still works
	n := calls("--refresh")
	if err := useTeam("PAID1"); err != nil {
		t.Fatal(err)
	}
	mode("member weird")
	j, _ := next()
	j.run()
	if x, _ = store.app(a.ID); x.LastResult != "failed" || !x.Moving || x.OldCopy || !due(&x, time.Now().Add(2*time.Hour)) {
		t.Fatalf("gave up: %+v", x)
	}
	mode("member")
	regenerate(a.ID, opts{})
	x, _ = store.app(a.ID)
	if x.LastResult != "ok" || x.Team != "PAID1" || !x.OldCopy || x.Moving || !store.d.Paid || calls("--refresh") != n || time.Until(x.Expires) < 300*24*time.Hour {
		t.Fatalf("switch: %+v", x)
	}

	// the membership ends: nothing goes back to the free team by itself
	mode("bought")
	regenerate(a.ID, opts{})
	if x, _ = store.app(a.ID); x.ErrorKind != "team" || x.Team != "PAID1" || store.d.Team != "PAID1" {
		t.Fatalf("lapsed: %+v", x)
	}
	if err := useTeam("FREE1"); err != nil || store.d.Paid {
		t.Fatal("couldn't go back", err)
	}
}

// Apps from before 1.5.0 don't say which team signed them. The saved sign-in does.
func TestOlderAppsGetTheirTeam(t *testing.T) {
	setup(t)
	f := filepath.Join(home, "engine", "PlumeImpactor", "accounts.json")
	os.MkdirAll(filepath.Dir(f), 0o700)
	os.WriteFile(f, []byte(`{"accounts":{"A@b.c":{"team_id":"OLD1"}}}`), 0o600)
	store.edit(func(d *Data) {
		d.AppleID, d.Team = "a@b.c", ""
		d.Apps = []*App{{ID: "a1", LastSuccess: time.Now()}, {ID: "a2"}}
	})
	adoptTeams()
	if store.d.Apps[0].Team != "OLD1" || store.d.Apps[1].Team != "" || store.d.Team != "" {
		t.Fatalf("%+v", store.d.Apps[0])
	}
	store.edit(func(d *Data) { d.Paid = true })
	adoptTeams()
	if store.d.Team != "OLD1" {
		t.Fatal("a paid account should stay where it is")
	}
}
