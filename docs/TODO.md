# To do

Tasks only. Finished ones are taken out (git remembers them).
How things are and will stay for now is in `limits.md`.

## Needs the user, other hardware or accounts

- [ ] Real mail providers, for fetching and sending
- [ ] A real phone (direct links, battery use, two SIM cards, a waiting call), older Android versions, two different networks
- [ ] GNOME, and a screen reader
- [ ] Screen sharing on a real desktop and phone, with a friend, and directly between two networks
- [ ] Report to others: KDE's wrong scroll direction (`NotifyPointerAxis`), its InputCapture `Disable` that enables, our fixes to bbolt, go-vcard, pulse and glauth/ldap

## Mail

- [ ] OAuth, which Outlook.com and others need
- [ ] A separate signing key for an account, as a choice

## Device features

- [ ] Clipboard: GNOME on Wayland
- [ ] Calls: sound on the computer (Bluetooth hands-free)
- [ ] Links over Bluetooth (later)

## Before a release

- [ ] Website: switch on GitHub Pages in the settings of `kothawoc/kothawoc.github.io` (branch `main`, folder `/`)
- [ ] Website: pictures of a real phone
- [ ] Packages for Arch, Ubuntu 26.04 and Fedora besides Debian 13, and an AppImage for the others, each built and tried in a container
- [ ] Build the command alone on AlmaLinux 8, so that it runs on older systems (tried by hand, works)
- [ ] GitHub Actions for tests and releases
- [ ] Make the source public (then set `-source` in `src/website/main.go` to it, and say so under Downloads)
- [ ] Guides: try the steps in each program once more, and add pictures
- [ ] Somebody who speaks them should read the texts in the other eight languages
- [ ] Run `make sources`, and publish what it makes beside the Android package and the AppImage
