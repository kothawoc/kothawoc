# Known limits

How things are, on purpose or for now. Tasks are in `TODO.md`.

## Mail

- Only one mail server per process, as mox keeps its settings in global variables.
- Renaming a large folder writes one small file for each message in it.
- Reading, moving and deleting is sent back only if the user wants it, and only from then on. What is changed at the provider is not taken over
  here. A message deleted here goes to the trash there, and is never removed from that. Without a trash there, or a folder of the same name, it
  stays where it is. If more than half of an account's mail (and over 50 messages) is deleted here at once, it all stays there. Not tried with a
  real provider.
- Tor's own files stay readable with encryption: they name relays, but neither this device nor others, and have no keys.
- Messages over 100 MB are left at the provider, with a warning. Smaller ones are in memory while they are fetched: 190 to 320 MB in all for one of
  60 MB. 20,000 messages took 70 s to fetch from a server on the same computer and 30 s to show, with 170 MB; 2,000 took 60 s over a link with
  0.6 s delay and 400 kB/s.
- Passwords are synced to all devices, unless the user keeps one on a single device. If it was synced before, others may still have an old copy
  on their disks, so for certainty it should be changed at the provider. If that device is lost, the account has to be added again.
- A change beats a deletion: a message deleted on one device comes back if another, that was off, fetches it with a mark set at the provider.
  If a deleted message was changed elsewhere and is lost at the server, a small state file stays behind.
- Deleted mail is recognised by the remembered deletions, so those cannot simply be cleaned up.
- A removed device could still send what it has, so a message may go out twice. The same can happen
  if the user takes over mail from a device that is off ("Send from this device") just after that one sent it. A device that comes back waits 3
  minutes with late mail, to hear of that first; if its links take longer, it sends too.
- Accounts with `-unsigned` can give two copies if mail went both directly and through the provider. Friends who share no address have to write one
  into the contact by hand.
- The list of tags that gateways add is short.
- Thunderbird did not show new mail within 15 s in 2 of about 20 runs, right after moving a message. Our server told a waiting program within 31 ms in
  1,500 such moves, so it seems to be Thunderbird.

## Files

- The list of files is in memory: 60 to 100 MB for 100,000 files, checked in 0.7 s (on a desktop).
- Earlier versions of a file are on the devices that received the change, not on the one where another program made it. With only one device there
  are none, but for calendars and contacts.
- Deletions are remembered for good. A deleted file can be brought back for 30 days, but not if no other device had it. Moving a large file counts as a
  deletion, and uses space for a while.
- Of files over 0.5 MB only what has changed is sent, if the other device has an earlier version of the same name. Both read the whole file for that.
  A renamed file is sent as a whole.
- What a device has while it is away is what it had when it was last connected, at most 50,000 files.
- An interrupted transfer goes on where it was, but reads what it has first.
- Records are not signed.

## Calendars and contacts

- Notes were tried with the calendar service of Evolution 3.56: finding the list, writing, changing and deleting there, and changes from elsewhere. Its
  windows were not, nor were its events, todos and contacts.
- If a program changes an older version of an entry, such as DAVx⁵ on a phone that was away, that is combined with the newer one. Where both changed the
  same detail, the program's change counts, and the other version is kept in `.conflicts`. Deleting an older version is still refused, and so is a
  change to one that was deleted, or of which the older version is no longer there.
- Android: todos and notes have no place in its own apps. New contacts go to one address book ("personal", if there is one). Phonetic names and
  alarms after the start of an event are not shown. Events with an unknown time zone are left out, with a line in the log. Contacts of a book that is
  only to be read can be changed, and are then changed back.
- The Calendar app in Android's bare emulator crashes on events that do not repeat. Etar works.

## Device features

- While nothing happens, the core wakes the processor about 20 times a second in short bursts, and sends and receives 15 kB a minute for each device that is
  linked through Tor. After sleep (suspend), links and mail are checked within 20 seconds; that was
  not tried with a real one.
- Updates with Obtainium: in an emulator it found, downloaded and checked our release from the link on the website. The last step, installing, was not tried, as the
  release is only for ARM. It warns that it may stop working on phones with Google's services, once Google only allows apps by developers that it knows. That would concern our `.apk` too.
- Language: below Android 13, the phone's notifications and share pages are in the language of the phone, also if another was chosen in the app.
- Controlling a phone: typing works in the field that has the cursor. Below Android 13 the whole text of a field is written again, passwords
  cannot be typed, and up and down go by whole paragraphs. When the pointer comes from the edge of a computer's screen, its layout counts. Ctrl and the wheel zoom;
  other gestures with several fingers are not possible.
- KDE before 6.4 or so types only characters of the keyboard layout. Its wrong scroll direction is corrected in `remote/portal.go`.
- On Wayland, the pointer is put in place by way of a corner of the screen when it has rested, as the portal does not tell where it is.
- On KDE, the portal shows the screen again without a question, also after a restart, if the user has ticked "allow restoring" and the same screen is
  still there. For the mouse and keyboard it does so without a box. (Read in the source of 6.3.5; tried with a stand-in only.)
- KDE's input capture portal (6.3.5) enables the edges when asked to disable them, so the pointer was lost at an edge that was switched off. We
  take the edges away instead (`remote/capture_portal.go`). Meta+Shift+Esc always brings the pointer back.
- With several screens, the pointer arrives at the exact place. This was tried with up to three of different sizes in KWin 6.3.6. For GNOME it
  follows Mutter's code, and was not tried. In a few odd layouts, such as screens that only touch at a corner, it can arrive on another screen.
- Seeing a screen: at most 1920 points on the longer side, and 25 pictures a second. Simulated, with a whole page of moving text: at 60 kB/s, like
  Tor, 9 to 18 pictures a second, half a second old; at 20 kB/s about one a second, 1.5 s old.
- A phone shows its screen only after a question by Android, each time: an app cannot keep that permission. After a lost link it goes on for
  70 s without a new one. Giving its sound to one device ends showing the
  screen, and the other way round, as Android allows one at a time; the sound of the screen that is shown works. Apps can hide
  themselves from it, such as those of banks.
- On X11 all screens are shown side by side. A phone that lies around is not shown without a touch: Android would allow pictures by way of the
  accessibility service, but such a phone is locked, and its lock is left out of them.
- Covers that a player on a computer only has on the net (as with Spotify) are not shown, as they would have to be fetched from there. The
  pictures of notifications and players are at most 400 points wide.
- Of a computer, the loudspeaker can be chosen and its volume set from other devices. Louder than 100 % is shown as 100. Headphones that
  share a plug with the loudspeaker are switched by the computer itself, and are not listed on their own. Tried with PulseAudio only.
- Pictures on the clipboard are only sent by hand, up to 10 MB.
- GNOME on Wayland lets no clipboard managers in, so Kothawoc uses its clipboard there as a program for X11 would. GNOME needs Xwayland for that, which
  takes about 60 MB of memory if nothing else uses it.
- Which loudspeaker plays the sound of another device is chosen in the desktop's volume control, where Kothawoc is listed while it plays.
- Of text messages with pictures or for several people (MMS), a computer shows text and pictures, but only the names of videos and other files. It
  cannot write such messages, nor reply to a group: Android only lets the phone's own app for messages do that. Nor does it show those that the phone has not fetched yet. A list has the threads of the last
  5,000 messages.
- A phone remembers up to 20 missed calls for a computer that is away, until Kothawoc is restarted there.
- Phone as webcam: programs that ask PipeWire or the camera portal see it. Those that only know V4L2 (`/dev/video…`) do not; some of them work
  when started with `pw-v4l2`. The picture is always 1280x720 at 25 a second, with black bars beside an upright one. It was tried with GStreamer
  and the emulator's camera, over Tor, not with a real phone or a browser.
- The sound of a screen goes over the ordinary link. If that is Tor and the picture has a direct path, the sound is about a second late.
- Google Play allows the call log permission to few kinds of apps.
- Newsreaders get posts written in Markdown as plain text and as HTML together; one that knows no MIME shows both, with their headers.
- A post opened in a newsreader counts as read in the app, but not the other way round: NNTP has no way to say so. A program that fetches many
  posts at once is taken to store them only, not to show them. One that fetches just a few new ones for later makes them count as read.
- Files in posts: up to 20 in one, each up to 100 MB. They count against the space for groups, and for a conversation (200 MB from each person).
  WebP and HEIC pictures are sent and saved, but not shown, and what the camera wrote into those stays. Somebody who looks into a group without
  subscribing sees only the names of files.
- Videos in posts are played without the help of the graphics card, as some drivers crash there. Newsreaders do not put the parts of a large file
  together unless they are made for binaries.
- Matrix programs: tried with Element on the desktop. The address is `http://127.0.0.1:8008`, for programs on the same device. They can read, write, reply,
  delete, send and save files, and see up to 2000 older messages of each room. Making or leaving groups, adding people, changing a message, reactions
  and calls are not possible there. Chats have no threads, so all posts of a group are in one row, and the subject is on top of the first of a thread.
  Nothing is encrypted between the program and Kothawoc, which are on one device. Programs that only accept `https://` need the certificate (`-tls`).
  Element X needs "sliding sync", which is missing.
- XMPP programs: tried with Profanity and Dino. The user is `me@localhost`, the port 5222. Without `-tls` (or the switch for encryption) the connection is
  plain, which Profanity needs told (`tls disable`) and Dino refuses; with it they must trust the certificate. Friends are in the contact list and groups are
  bookmarks that programs enter by themselves. Writing, replying, deleting, files, and the history (XEP-0313) work. The program's own encryption (OMEMO)
  has to be off, which Dino wants to be told in each conversation. Messages count as read when the program says so, or once you reply.
  Gajim and phones have not been tried.
- Files can be dropped on a device, a conversation or a post on the desktop; folders and addresses from a browser cannot.
- Newsreaders show the long names of groups; the title is only in the description.
- Notifications do not say whether one that waited was shown in the end.
- Syncthing does not tell others an address on 127.0.0.1, so the relay has to be entered for each other device. Its token for relays is not supported, and
  two Syncthings on one device do not find each other through it.

## What was tried

- Linking, conversations and groups over Tor between separate sessions on one laptop and a phone in the emulator (Android 15). Shared calendars,
  direct mail (1.4 MB in 4 to 24 s) and asking through a friend between sessions on the laptop only.
- Arabic, from right to left: the main pages, settings, a conversation, a thread and the editor, and Android 15 in the emulator.
- Controlling a phone: Android 15 in the emulator.
- On Android (emulator): choosing pictures and a video from the phone for a post, playing the video, light and dark, and switching off while it may read
  notifications. Android then starts an empty process for that permission; nothing runs in it.
- Android 11 in the emulator: linking, files, notifications, clipboard, contacts, calendars, controlling it and seeing its screen. With the emulator's
  older graphics (`-gpu swiftshader_indirect`) half of each shape is missing there; with `-gpu guest` all is right.
- The steps of the guides for mail, calendars, contacts, LDAP and groups with Thunderbird 153, and for calendars, tasks and contacts with Evolution 3.56.
- Those for tunnels, remote control and screen sharing, between computers with X11 on one machine. The parts about phones and Wayland were not gone through again.
- Those for chat, with Thunderbird, Dino and Profanity. Thunderbird shows nothing from before it signed in, shows friends as offline with Matrix, and with XMPP
  does not enter groups by itself.
- The clipboard with GNOME 48 and 50, without a screen in a container (`scripts/test-gnome.sh`), not yet on a real desktop.
- The packages and the AppImage: installed and started in containers with Debian 12 and 13, Ubuntu 24.04 and 26.04, Fedora 44 and Arch.
- Remote control with KDE and X11. STUN servers: 40 of the list were asked on 2026-12-31, all answered.
- Notes with jtx Board 2.17 and DAVx⁵ 4.5 (Android 15 in the emulator, Kothawoc on the computer): found by itself, notes came and went, and a note that was
  changed on both sides had both changes. Android can wait a minute before it sends one. jtx Board keeps the old text of a note that is open while a new one
  arrives, and saving it there undoes the change; that is a fault in jtx Board.
- Syncthing 1.29 through the relay, in two containers that had no other way: linked directly (300 MB in 6 seconds), after a restart of Kothawoc (back in
  80 seconds), and over Tor (10 MB in 46 seconds). Not on a phone.

## The earlier name

Until 2027-01-01 this was called PersonalSync, also inside. Devices with a version from before 0.1.0-alpha.1 cannot connect to newer ones, and their profiles are not read: pair again.
