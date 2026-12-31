# To do

Tasks only. Finished ones are taken out (git remembers them).
How things are and will stay for now is in `limits.md`.

## Needs the user, other hardware or accounts

- [ ] Real mail providers, for fetching and sending
- [ ] A real phone (direct links, battery use, two SIM cards, a waiting call), older Android versions, two different networks
- [ ] GNOME, and a screen reader
- [ ] Screen sharing on a real desktop and phone, with a friend, and directly between two networks
- [ ] Report to others: KDE's wrong scroll direction (`NotifyPointerAxis`), its InputCapture `Disable` that enables, our fixes to bbolt, go-vcard and glauth/ldap

## Mail

- [ ] OAuth, which Outlook.com and others need
- [ ] Show in mail programs whether a signature is good
- [ ] A separate signing key for an account, as a choice
- [ ] Keep an account's password on one device only, as a choice
- [ ] Take over waiting mail when the device that always sends is off for long
- [ ] `mail check` for accounts used only through Tor
- [ ] Send moving, reading and deleting back to the provider, as a choice
- [ ] Sync unsubscribing from a folder
- [ ] Do not read whole messages into memory; try more than 4,000 messages, and a slow link
- [ ] Thunderbird did not show new mail within 15 s in 2 of about 20 runs, right after moving a message; not explained

## Friends and groups

- [ ] Send a single contact as a card; share with a whole private group; free/busy of all calendars together
- [ ] Editor for Markdown; Matrix and XMPP gateways (later)

## Files and encryption

- [ ] Show encrypted files as an ordinary folder (FUSE)
- [ ] Encrypt Tor's state and the log
- [ ] Protect against older copies being put back, and against changes to the mail index
- [ ] Earlier versions of changed files
- [ ] Send only the changed parts of large files
- [ ] Remove a singly fetched large file from one device; show what others have while they are away

## Calendars and contacts

- [ ] LDAP: rename an entry, make address books, photos
- [ ] Android: send answers to invitations; contact groups and relations; take over contacts already on the phone
- [ ] Try notes in a real program

## Device features

- [ ] Controlling a phone: below Android 13; the layout in use on KDE if there are several
- [ ] Remote control: wlroots desktops, presenting slides, dragging across, several screens of different sizes
- [ ] Clipboard: GNOME on Wayland
- [ ] Calls: sound on the computer (Bluetooth hands-free), `tel:` links, missed calls
- [ ] Text messages: reading older ones
- [ ] Sound: choose the loudspeaker, mute the computer meanwhile, lower quality for slow links
- [ ] Media players: jump in the song, cover pictures, loudspeaker
- [ ] Phone notifications: pictures, other buttons, answering from the desktop's own notification
- [ ] Tunnels for UDP
- [ ] Links over Bluetooth (later)
- [ ] Phone as webcam (put off by the user)

## Before a release

- [ ] Translations: the core's texts need codes or a table (the window's are ready)
- [ ] Packages for distributions
- [ ] Licences of the Rust libraries; Qt's source for the Android package (LGPL)
- [ ] Android: the service as a process of its own, so that swiping the window away does not interrupt links
