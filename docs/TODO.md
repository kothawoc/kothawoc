# To do later

Known gaps and ideas that were put off on purpose. The next steps are in `phase-1-design.md`, section 10.

## Encryption

- The list of files is kept in memory as a whole: 60 to 100 MB for 100,000 files, which are checked in 0.7 s (measured on a desktop).
- Show encrypted files as an ordinary folder with FUSE. WebDAV needs a file manager or program that knows it.
- Tor's state (which relays it uses) and the log are not encrypted.
- Protection against older copies being put back, and against changes to the mail index.
- Offer the change to bbolt to its project.

## Mail

- Thunderbird did not show new mail by itself within 15 s in 2 of about 20 test runs, right after moving a message.
  Another IMAP program is told in 0.1 s. Not explained: it did not happen again with Thunderbird's log on.
- Whole messages are read into memory, so very large attachments use a lot of it.
- Renaming a large folder writes one small file for each message in it.
- If a message is deleted on one device, and changed on another whose mail server copy is then lost, a small state file
  without a message stays behind.
- Unsubscribing from a folder is not synced.
- Only one mail server per process, as mox keeps its settings in global variables.
- Try more than 4,000 messages, Android, and a slow link.

### Fetching

- Try it with real providers.
- OAuth, which Outlook.com and some others need.
- Passwords are synced to all devices. A choice to keep one on a single device could be added.
- If a message is deleted on one device, while another that was off fetches it with a mark set at the provider (such as
  read), it comes back. A change beats a deletion.
- `mail check` cannot try an account that is only used through Tor.
- Moving, reading and deleting are not sent back to the provider.
- Messages over 100 MB are left there, with a warning.
- Deleted mail is recognised by the remembered deletions, so those cannot simply be cleaned up later.

### Sending and signing

- Try it with real providers.
- Show in mail programs whether a signature is good. A header field added on delivery, or a mark, are options.
- Offer a separate signing key for an account, besides the device key. One key for all links them. Decided on 2026-12-30: both
  are to be possible, the device key comes first. Contacts have to learn each key.
- Friends, conversations and groups work over Tor between separate sessions on one laptop and a phone in the emulator (2026-12-31). Not tried: two networks, and a real phone.
- If the device that always sends is only switched off, mail that waits for it has to be released by hand (`mail via`, then
  `mail send`). If it was removed from the group, another takes over. A removed device could still send what it has, so
  a message may go out twice.
- Sending directly between devices that know each other without a provider.
- **Learning keys from mail** (wanted since 2026-12-31, planned with step 8 of phase 2). Signed mail brings the sender's identity, so people who write to each
  other can find out that both have the app, and connect without a code:
  - Outgoing signed mail also carries the statement that says whose device signed it. The signature alone names only a device.
  - Incoming signed mail is checked, and the address, person and device are remembered, and offered for the contact with that address.
  - This only makes somebody known. A direct connection still needs both to tick "Connect directly"; the app can suggest it when both have the other's key.
  - A signature shows who holds the key, not that the address is really theirs. So the first key seen for an address is marked as unconfirmed, and
    a different one later is a warning, never a silent replacement. Mail that is junk, or not signed, teaches nothing.
  - A choice to switch it off, both for sending the statement and for remembering.
- The list of tags that gateways add is short. Extend it when others turn up.

## Everything else

- Notifications: saying whether a
  note that waited was shown in the end.
- Tunnels: only TCP.
- LDAP: renaming a contact's entry (its `uid`), making address books, photos, and fields that LDAP has no name for here.
- Deletions are remembered for good. A deleted file can be brought back for 30 days, but not an earlier version of a changed one, nor one
  that was deleted while no other device had it. Moving a large file counts as a deletion, and uses space for a while.
- Records are not signed.
- Leaving out files: what other devices have is only shown while one is connected. A large file that was fetched singly cannot be
  removed from one device only.
- An interrupted transfer of a large file goes on where it was, but reads what it has first. A change to a large file sends all of it again.
- Android has only been tried in an emulator (Android 15), with a picture in front of its camera. Not tried: a real phone, direct
  links on the local network, older Android versions, and how much battery it uses.
- On Android, the service could be a process of its own, so that swiping the window away does not interrupt links.
- Android's own calendar and contacts: todos and notes have no place there. New contacts go to one address book ("personal", if there is one).
  Contact groups, relations and phonetic names are not shown. An answer to an invitation is saved but not sent. Alarms after the start of an event are not shown.
  An event with an unknown time zone is left out, with a line in the log. Contacts already on the phone, in other accounts, are not taken over.
- The Calendar app in Android's bare emulator crashes on any event that does not repeat (it reads a missing rule as text). Etar works.
- Texts of the window are ready for translation (`qsTr`), those that come from the core, such as errors and notifications, are not: they need codes or a table.
- The application has no translations, no packages for distributions, and has not been tried with a screen reader.
- On a phone, a Qt release has to follow the LGPL: offer Qt's source and let people replace the libraries.
- Notes have not been tried in a real program, and nothing between two separate machines.
- Collect the licences of the Rust libraries before a release.
- Offer our fixes to go-vcard and glauth/ldap.

## Device features (as KDE Connect, and more)

Done: notifications, sending files, clipboard, remote control (touchpad, keyboard, media keys), sharing the mouse and keyboard, calls, battery, finding a phone, its notifications. Each new one must be allowed per device, and be off at first if it could be abused.

- Remote control and sharing the mouse: only tried with KDE and X11; GNOME is untested, and wlroots desktops need their own protocols (virtual-pointer,
  virtual-keyboard, layer-shell). KDE before 6.4 or so types only characters that the keyboard layout has. Presenting slides. Taking a dragged file or a
  held key along. With several screens of different sizes, the place where the pointer arrives is not exact.
- KDE scrolls the wrong way up to at least 6.8.4 (`NotifyPointerAxis` in xdg-desktop-portal-kde); corrected in `remote/portal.go`. Report it to them.
- Clipboard: GNOME on Wayland, which has nothing for it, and pictures.
- Calls: the sound on the computer needs Bluetooth hands-free, where the computer is a headset for the phone (PipeWire and oFono or its own backend
  can do that). Open `tel:` links. A list of missed calls, also of when the computer was away. Only tried in an emulator, not with two SIM cards or a second
  call that waits. Google Play allows the call log permission to few kinds of apps; elsewhere it does not matter.
- Screen sharing, with optional remote control (wanted since 2026-12-31, not started). Two cases, with permissions of their own:
  - **With friends**, for example to help parents. Not allowed by default. The person whose screen it is has to agree each time, and
    separately to being controlled. They see all the while that it is on, and can stop it at once.
  - **Between one's own devices**, such as reaching the desktop at home from the laptop elsewhere. Nobody may be there to agree, so this needs a lasting
    permission, set on the device that is to be reached, for each device and off at first.
  - How: WebRTC for the picture and sound, set up over the existing Tor link, with STUN to find a direct path and a TURN server as fallback.
    Capture with the ScreenCast portal on the Linux desktop and MediaProjection on Android; control as in `remote/`.
  - To settle: whose STUN and TURN servers. A direct path shows both sides each other's IP address, and the servers see them too, which
    Tor otherwise hides, so the app should say so first. Whether the desktop's portal and Android allow it with nobody there to confirm, also after a restart.
- Text messages: only sending. Reading older ones needs one more Android permission and a page for conversations.
- Sound: choosing the loudspeaker, muting the computer meanwhile, lower quality for slow links.
- Media players: going to a place in the song, cover pictures, and choosing the loudspeaker.
- Phone notifications: their pictures and other buttons, and answering from the desktop's own notification.
- Enhancement, for later: links over Bluetooth, for devices that share no network and to spare them Tor. BlueZ on Linux (RFCOMM or L2CAP over D-Bus) and
  Android's Bluetooth sockets could both be a `Transport` below SSH, as Tor and TCP are, with the addresses swapped over an existing link.
- Left out for now, as the user decided: phone as a webcam over the local network: camera and hardware encoder on Android, and a PipeWire camera or v4l2loopback on Linux.
- Newsreaders and the app each remember by themselves what was read. Newsreaders show the long names of groups; the title is only in the description.
- The commands cannot reach a program whose profile folder has a path of over 100 characters, as a socket's path is limited.
- Shared calendars: sending a single contact as a card; sharing with a whole private group; free/busy of all calendars together. On the phone, contacts of a book that is only to
  be read can be changed, and are then changed back.
