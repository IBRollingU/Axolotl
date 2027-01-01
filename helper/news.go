package main

// What changed in this version, shown once after an update.

var news = []string{
	"Fixes signing in after Apple’s change on January 1. Right emails were refused with error -20970.",
	"If Apple says one email is locked, you can still sign in with another. A typo no longer locks you out.",
	"If Apple turns Axolotl away again, it now says so, without using your account.",
}

func whatsNew(d *Data) []string {
	if version == "dev" || d.News == version || d.AppleID == "" {
		return nil // already seen, or a new person who has nothing to compare with
	}
	return news
}
