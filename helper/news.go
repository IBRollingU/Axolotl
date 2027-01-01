package main

// What changed in this version, shown once after an update.

var news = []string{
	"Trouble signing in? You can now remove the account from this computer and start fresh.",
	"Axolotl stops reusing computer IDs from before Apple’s December change, which could make a right password look wrong.",
	"Show password lets you check what you typed.",
}

func whatsNew(d *Data) []string {
	if version == "dev" || d.News == version || d.AppleID == "" {
		return nil // already seen, or a new person who has nothing to compare with
	}
	return news
}
