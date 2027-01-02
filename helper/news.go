package main

// What changed in this version, shown once after an update.

var news = []string{
	"On Windows, Axolotl offers to install Apple’s driver when it can’t talk to your iPhone.",
	"Apps you added yourself now show in the Library, so you can put them on another device.",
	"After the first app on an iPhone, Axolotl explains how to turn on Developer Mode.",
}

func whatsNew(d *Data) []string {
	if version == "dev" || d.News == version || d.AppleID == "" {
		return nil // already seen, or a new person who has nothing to compare with
	}
	return news
}
