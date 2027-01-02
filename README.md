<p align="center">
  <img src="docs/logo.png" width="128" alt="Axolotl logo">
</p>

<h1 align="center">Axolotl</h1>

<p align="center">Sideload apps to your Apple TV, iPhone or iPad from Windows or Mac, and keep them signed.</p>

<p align="center">
  <a href="https://github.com/IBRollingU/Axolotl/releases/latest"><img src="https://img.shields.io/github/v/release/IBRollingU/Axolotl?label=version&color=CF2E68" alt="Latest version"></a>
  <a href="https://github.com/IBRollingU/Axolotl/releases"><img src="https://img.shields.io/github/downloads/IBRollingU/Axolotl/total?color=4263E8" alt="Downloads"></a>
  <img src="https://img.shields.io/badge/runs%20on-Windows%20%7C%20Mac-555" alt="Runs on Windows and Mac">
</p>

<p align="center">
  <img src="docs/screenshot.png" width="720" alt="Axolotl showing apps installed on an Apple TV and an iPhone">
</p>

Apps you sign with a free Apple ID stop opening after 7 days. Axolotl signs your apps, installs them over your home network and renews them before the week is up. No jailbreak, no Xcode and no paid developer account.

It's still early. Windows to Apple TV works. Signing in on a Mac and installing to an iPhone or iPad haven't been fully tested yet, so expect some bugs.

## Features

- Installs `.ipa` files on Apple TV over the network, and on iPhone and iPad by cable (Wi-Fi after the first time)
- Renews apps when about 3 days are left
- Drop in a file, paste a GitHub or AltStore source link, or pick something from the built-in library
- Can run in the background if you want it to (off by default)
- Finds its own updates
- Works with paid Apple developer accounts too, and only switches when you say so
- Lets you go back to the previous version of an app if an update is bad
- On Windows, double-click an `.ipa` to open it
- Runs light on older computers and Hackintoshes (**Settings > General > Simple graphics**)
- A few themes, including a Christmas one with snow

## Install

### Windows 10 / 11

1. Download [Axolotl.exe](https://github.com/IBRollingU/Axolotl/releases/latest/download/Axolotl.exe) and open it.
2. If you get "Windows protected your PC", click **More info**, then **Run anyway**.

### Mac (macOS 12 or later)

1. Download [Axolotl-Helper-Mac.zip](https://github.com/IBRollingU/Axolotl/releases/latest/download/Axolotl-Helper-Mac.zip) and unzip it.
2. Drag Axolotl into Applications and open it.
3. If macOS blocks it, go to **System Settings > Privacy & Security** and click **Open Anyway**.

The warnings show up because the app isn't signed with a paid certificate.

## Using it

1. Sign in with your Apple ID and type the code Apple sends you. A spare Apple ID is a good idea.
2. Add your device.
   - **Apple TV:** open **Settings > Remotes and Devices > Remote App and Devices** and stay on that screen. Pick the TV in Axolotl and type the code it shows.
   - **iPhone / iPad:** plug it in, unlock it and tap **Trust**. On Windows, Axolotl offers to install Apple's driver if it's missing.
3. Click **Add App** and choose your app. Apple TV apps and iPhone apps are separate files, so grab the right one.
4. Open Axolotl every 3 days so it can renew your apps, or turn on **Run in the background** in Settings.

## FAQ

**Is this safe? Do you get my password?**

We never see your password. It's only used to sign in to Apple from your own computer, and it isn't saved. There are no Axolotl accounts, ads or tracking. Your sign-in and app list are stored on your computer, in `%LOCALAPPDATA%\Axolotl` on Windows or `~/Library/Application Support/Axolotl Desktop` on Mac. Don't share that folder.

The code is all here, and GitHub builds the downloads from it. If you want to check your download, compare it with `SHA256SUMS.txt` on the [release page](https://github.com/IBRollingU/Axolotl/releases/latest).

**What does it connect to?**

Apple, GitHub (updates and apps), AltStore's app list, and any links you add. The first time, it also downloads a 4 MB Apple file from sharebin.eu that's needed for signing in. It checks that file and won't use it if it's been changed. There's an optional setting to control Axolotl from a website, which is off unless you set it up.

**How many apps can I install?**

With a free Apple ID, 3 per device and 10 new ones a week. That's Apple's limit.

**I bought a paid developer account. Now what?**

Open **Settings > Account** and click **Check my account**. Apple can take up to two days to turn it on. When it's ready, click **Switch**. Your apps get installed again as new copies, so save anything you need first, then delete the old ones on your device.

**Can I use the same Apple ID on two computers?**

Yes, but they don't sync. Stick to one computer per device.

## Troubleshooting

**The app closes right after I open it**

It probably needs iCloud, which free Apple IDs can't use. Provenance 3.3.0 does this. Axolotl warns you before installing apps that ask for iCloud.

**My app stopped opening after a week**

It ran out. Turn the device on, open the app's page in Axolotl and click **Regenerate now**.

**It can't find my Apple TV**

Make sure both are on the same network and the TV is awake. VPNs can get in the way.

**It can't find my iPhone on Windows**

Windows can show an iPhone by itself, but Axolotl needs Apple's driver to talk to it. Plug the iPhone in and click **Install** when Axolotl asks. Then unlock the iPhone and tap **Trust**. Still nothing? Unplug it and plug it back in.

**The app won't open on my iPhone**

Turn on **Settings > Privacy & Security > Developer Mode** and restart. If it says Untrusted Developer, go to **Settings > General > VPN & Device Management**, tap your Apple ID and then **Trust**. Apple asks for this with every sideloaded app, and a paid account doesn't change it.

**Sign-in fails**

Don't keep trying, since Apple can lock your account. Update Axolotl first, then try once more.

**Installing takes forever**

Big apps are slow. Some are close to 1 GB and have to be downloaded, signed and sent to your device. Renewing is much faster.

**It says my email or password is wrong, but it isn't**

Use **Show password** to check what you typed. If it's right, click **Remove** under the sign-in form and sign in once more. That clears the account from this computer and starts fresh. It doesn't touch your other computers. Don't keep retrying, or Apple may lock the account.

**It feels slow**

Turn on **Simple graphics** in **Settings > General**, or pick the Midnight theme.

Something else? [Open an issue](https://github.com/IBRollingU/Axolotl/issues) and paste the report from **Settings > Check > Report for help**. It leaves out your private details, but have a quick look first. Never share your password, codes or anything from the Axolotl folder.

## Disclaimer

Axolotl isn't made by, approved by or connected to Apple. Apple TV, iPhone, iPad and Mac are Apple's trademarks.

Use it at your own risk. Apple could change something that breaks it, or limit an Apple ID that's used for sideloading. Only install apps you trust and have the right to use. Axolotl doesn't host any apps and can't tell you if one is safe.

## Credits

Built on [PlumeImpactor](https://github.com/bitxeno/PlumeImpactor) and [anisette-server-rs](https://github.com/fdkevin0/anisette-server-rs). Full list and licences in [THIRD-PARTY.md](helper/THIRD-PARTY.md).
