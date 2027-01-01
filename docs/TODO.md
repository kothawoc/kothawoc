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

## Window

- [ ] Say "reply" instead of "answer" for posts (also in the editor and what newsreaders get over NNTP), messages and notifications, in English and all eight translations. Calls and questions stay "answer"

## Before a release

- [ ] Decide on the name (perhaps Kothawoc), then change the executable and what the app calls itself; the rest of the code can keep the old one
- [ ] Website on GitHub Pages, in a repository of its own: features with screenshots (made-up data, taken by a script), and a technical page
- [ ] Guides on it: pairing, mail (IMAP, SMTP), calendars and contacts (CalDAV, CardDAV), LDAP, newsreaders, Matrix and XMPP, remote control, screen sharing, tunnels
- [ ] Somebody who speaks them should read the texts in the other eight languages
- [ ] Run `make sources`, and publish what it makes beside the Android package
