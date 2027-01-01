package main

// What changed in this version, shown once after an update.

var news = []string{
	"Fixes signing in after Apple’s change on January 1. Right emails were refused with error -20970.",
	"A typo no longer blocks the right email. You get 3 tries for each email before Axolotl asks you to wait.",
	"If Apple turns Axolotl away again, it now says so, without using your account.",
}

func whatsNew(d *Data) []string {
	if version == "dev" || d.News == version || d.AppleID == "" {
		return nil // already seen, or a new person who has nothing to compare with
	}
	return news
}
