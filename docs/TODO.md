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
- A master key that signs the device keys, and revoking a lost device. Recommended; the user put the decision off on 2026-12-31.
- If the device that always sends is only switched off, mail that waits for it has to be released by hand (`mail via`, then
  `mail send`). If it was removed from the group, another takes over. A removed device could still send what it has, so
  a message may go out twice.
- Sending directly between devices that know each other without a provider.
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
- Clipboard: Wayland desktops other than KDE (wlr or ext data-control; GNOME has nothing for it), pictures, and a button in Android's notification.
- Calls: the sound on the computer needs Bluetooth hands-free, where the computer is a headset for the phone (PipeWire and oFono or its own backend
  can do that). Open `tel:` links. A list of missed calls, also of when the computer was away. Only tried in an emulator, not with two SIM cards or a second
  call that waits. Google Play allows the call log permission to few kinds of apps; elsewhere it does not matter.
- Sound from one device on another (PipeWire, Opus), and showing a screen (the ScreenCast portal, MediaProjection).
- Also from KDE Connect: text messages.
- Sound: that of a phone (Android asks each time), choosing the loudspeaker, muting the computer meanwhile, lower quality for slow links.
- Media players: going to a place in the song, cover pictures, choosing the loudspeaker, and pausing when the phone rings.
- Phone notifications: choosing which apps, their pictures and other buttons, and answering from the desktop's own notification.
- Enhancement, for later: links over Bluetooth, for devices that share no network and to spare them Tor. BlueZ on Linux (RFCOMM or L2CAP over D-Bus) and
  Android's Bluetooth sockets could both be a `Transport` below SSH, as Tor and TCP are, with the addresses swapped over an existing link.
- Left out for now, as the user decided: phone as a webcam over the local network: camera and hardware encoder on Android, and a PipeWire camera or v4l2loopback on Linux.
