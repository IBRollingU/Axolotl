package main

// An Apple ID can sign for more than one team: the free one everyone has, the one that comes with a paid
// developer account, or an employer's. The same app signed for another team is a different app to the device,
// so it lands next to the old one instead of replacing it. That's why Axolotl stays with one team and only
// changes when the person presses Switch.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Team struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Paid  bool   `json:"paid"`
	Ready bool   `json:"ready"`
}

const (
	teamLook  = 6 * time.Hour // how often to ask Apple whether a new membership is ready
	teamWatch = 14 * 24 * time.Hour
)

// Printed by the signing engine every time it asks Apple which teams there are.
var teamRe = regexp.MustCompile(`(?m)^AXOLOTL TEAM (\S+) (free|paid) (active|waiting) (using|other) ?(.*)$\n?`)

// noteTeams remembers the teams in what the engine said, and returns the rest of it.
func noteTeams(out string) string {
	found := teamRe.FindAllStringSubmatch(out, -1)
	if len(found) == 0 {
		return out
	}
	news := ""
	store.edit(func(d *Data) {
		d.Teams, d.TeamsAt = nil, time.Now()
		for _, m := range found {
			t := Team{m[1], strings.TrimSpace(m[5]), m[2] == "paid", m[3] == "active"}
			d.Teams = append(d.Teams, t)
			if m[4] == "using" {
				d.Team = t.ID
			}
			if t.ID == d.Team {
				d.Paid = t.Paid
			}
			if t.Paid && t.Ready && !d.TeamWatch.IsZero() {
				d.TeamWatch, news = time.Time{}, "Your paid developer account is ready. Open Settings, Account to switch to it."
				if d.Paid {
					news = "Your paid developer account is ready, and Axolotl is using it."
				}
			}
		}
	})
	if news != "" {
		store.event("%s", news)
		notify(news)
	}
	return teamRe.ReplaceAllString(out, "")
}

func usingTeam() (id string) {
	store.read(func(d *Data) { id = d.Team })
	return
}

// adoptTeams is for apps that were installed before Axolotl kept track of teams.
func adoptTeams() {
	var saved struct {
		Accounts map[string]struct {
			Team string `json:"team_id"`
		} `json:"accounts"`
	}
	b, err := os.ReadFile(filepath.Join(home, "engine", "PlumeImpactor", "accounts.json"))
	if err != nil || json.Unmarshal(b, &saved) != nil {
		return
	}
	store.edit(func(d *Data) {
		for email, x := range saved.Accounts {
			if x.Team == "" || d.Team != "" || !strings.EqualFold(email, d.AppleID) {
				continue
			}
			for _, a := range d.Apps {
				if a.Team == "" && !a.LastSuccess.IsZero() {
					a.Team = x.Team
				}
			}
			if d.Paid { // already signing with a paid account: stay there
				d.Team = x.Team
			}
		}
	})
}

// checkAccount asks Apple which teams this Apple ID has. Nothing is signed or changed.
func checkAccount(watch bool) error {
	_, err := withApple(func() (string, error) {
		email := ""
		store.read(func(d *Data) { email = d.AppleID })
		return engine(2*time.Minute, nil, "account", "teams", "-u", email)
	})
	if err != nil && kindOf(err) != "team" { // "team": it did answer, but the team in use is gone
		return err
	}
	store.edit(func(d *Data) {
		if watch && !d.paidReady() {
			d.TeamWatch = time.Now().Add(teamWatch)
		}
	})
	return nil
}

func (d *Data) paidReady() bool {
	for _, t := range d.Teams {
		if t.Paid && t.Ready {
			return true
		}
	}
	return false
}

// watchAccount looks again now and then after someone says they've just paid.
func watchAccount() {
	look := false
	store.edit(func(d *Data) {
		if !d.TeamWatch.IsZero() && time.Now().After(d.TeamWatch) {
			d.TeamWatch = time.Time{}
		}
		look = !d.TeamWatch.IsZero() && time.Since(d.TeamsAt) > teamLook && d.Guard.allowed(time.Now()) == nil && d.AppleID != ""
	})
	if look {
		enqueue("account", func() { checkAccount(true) })
	}
}

// useTeam changes the team apps are signed for, then installs every app again for the new one.
func useTeam(id string) error {
	var err error
	ids := []string{}
	store.edit(func(d *Data) {
		var t *Team
		for i := range d.Teams {
			if d.Teams[i].ID == id {
				t = &d.Teams[i]
			}
		}
		if t == nil || !t.Ready {
			err = problem("input", "Apple says that account isn’t ready yet.")
			return
		}
		if d.Team == id {
			return
		}
		for _, a := range d.Apps {
			if a.Running {
				err = problem("input", "Wait until "+a.Name+" is finished, then try again.")
				return
			}
		}
		d.Team, d.Paid, d.TeamWatch = t.ID, t.Paid, time.Time{}
		for _, a := range d.Apps {
			a.Installed, a.Fails, a.LastError, a.ErrorKind = false, 0, "", ""
			if !a.LastSuccess.IsZero() {
				a.LastResult = "ok"
			}
			a.Moving = a.Team != "" && a.Team != id && !a.LastSuccess.IsZero()
			ids = append(ids, a.ID)
		}
		d.Events = append(d.Events, "Switched to "+t.Name)
	})
	for _, x := range ids {
		askFor(x, opts{})
	}
	return err
}
