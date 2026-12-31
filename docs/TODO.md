# To do

Tasks only. Finished ones are taken out (git remembers them); those of the part being built are ticked until it is complete.
How things are and will stay for now is in `limits.md`.

## Being built: screen sharing

Friends: off by default, agreed to each time, control agreed to separately, always visible, stopped at once.
Own devices: a lasting permission for each device, set on the one to be reached, off at first.

The picture goes over the existing link. WebRTC is only for when that is Tor and too slow; STUN and TURN are best effort.

- [x] A direct path: WebRTC arranged over the Tor link, STUN servers picked at random from a list of open ones
- [x] Capture on X11, compress with VP8, and a stream that adapts to the speed of the link
- [x] Permissions and asking, for friends and for own devices; showing it in the window
- [x] Capture on Wayland (ScreenCast portal, PipeWire)
- [ ] Try it on a real Wayland desktop; on X11, one screen of several
- [x] Use the direct path when the link is Tor, as a choice that says that the other side and the servers see the internet address; settings for own STUN and TURN servers
- [x] Offer one's own screen to somebody, instead of being asked
- [x] Mouse and keyboard on the screen that is seen, agreed to separately
- [ ] Sound
- [x] Android: showing the screens of others, and its own
- [ ] Find out whether the portal allows it with nobody there to confirm, also after a restart
- [ ] A phone with nobody there: pictures by way of the accessibility service, about three a second (Android 11)

## Needs the user, other hardware or accounts

- [ ] Real mail providers, for fetching and sending
- [ ] A real phone (direct links, battery use, two SIM cards, a waiting call), older Android versions, two different networks
- [ ] GNOME, and a screen reader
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

- [ ] Share what was read between newsreaders and the app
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

- [ ] Controlling a phone: try it on a real one and below Android 13; the layout of the computer's keyboard from the screen edge
- [ ] Remote control: wlroots desktops, presenting slides, dragging across, several screens of different sizes
- [ ] Clipboard: pictures, and GNOME on Wayland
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
