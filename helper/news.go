package main

// What changed in this version, shown once after an update.

var news = []string{
	"Bought a paid Apple developer account? Check it in Settings, Account, and switch when you’re ready.",
	"Axolotl uses far less of your computer when its window isn’t in front.",
	"New simple graphics for computers without graphics acceleration, in Settings, General.",
	"Didn’t like an update? Go back to the version before it from the app’s page.",
	"Need help? Settings, Check makes a report you can paste, without your private details.",
}

func whatsNew(d *Data) []string {
	if version == "dev" || d.News == version || d.AppleID == "" {
		return nil // already seen, or a new person who has nothing to compare with
	}
	if osName == "Windows" {
		return append(append([]string{}, news...), "Double-click an .ipa file to open it in Axolotl.")
	}
	return news
}
