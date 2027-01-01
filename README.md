# Kothawoc

Private, peer-to-peer syncing between your own devices, with no central server.

Your devices together are your **self group**: that group is your identity. Each device has its own key, and the group is the
set of keys that trust each other. There is no account and no single master device.

**Early version.** Devices can trust each other, link over Tor, move to the local network when they
share one, and keep a folder of files the same on each. Ordinary programs can use the calendars, todos, notes,
contacts and mail in it. Mail can be fetched from and sent through other accounts, but has not been tried with a real provider yet. Keep backups: this is new code.
See `docs/phase-1-design.md` for the plan, `docs/TODO.md` for what is left to do, `docs/limits.md` for known limits and `docs/CREDITS.md` for the projects this builds on.

For step-by-step help with pairing, mail, calendars, other programs, remote control and more, see the [guides](docs/guides/README.md).

## Build

Needs Go, a C compiler and Rust. The first build compiles Tor and takes several minutes.

    make
    make test

The graphical application also needs cmake and the Qt 6 development files. On Debian:

    sudo apt install cmake qt6-base-dev qt6-declarative-dev qt6-l10n-tools qt6-multimedia-dev libzxing-dev libvpx-dev libxkbcommon-dev libpipewire-0.3-dev
    make app

`qt6-multimedia-dev` and `libzxing-dev` are for reading codes with a camera, and `libpipewire-0.3-dev` for showing the screen on
Wayland. They can be left out.

On Debian and what is made from it, `make deb` then makes a package, `bin/kothawoc_VERSION_amd64.deb`, for `sudo apt install ./FILE`. It fits
the release that it was made on.

[The releases](https://github.com/kothawoc/kothawoc/releases) have packages for Debian, Ubuntu, Fedora and Arch, and an AppImage, a single file for other
desktops. GitHub makes them for each change (`.github/workflows/build.yml`); `scripts/package.sh` and `scripts/appimage.sh` do the same in a container.

Elsewhere, `make install` copies the programs to `~/.local`, with an entry in the desktop's menu. `make install PREFIX=/usr/local` (with sudo) does it for
all users, and `make uninstall` removes them. Your files and settings stay.

The code is in `src/`, and changed copies of other projects are in `third_party/`. `make mirror` copies every repository
that this uses into `mirrors/` (about 1 GB), in case one disappears.

## The application

    bin/kothawoc-app

It is the whole program, with everything built in. Closing the window hides it in the system tray, and it keeps
syncing. Starting it again, or clicking the icon, brings the window back. Quit is in the icon's menu. If the desktop has no tray,
closing the window ends it.

The window uses the language of the system, or the one chosen in the settings: Arabic, Chinese (simplified), Dutch, English, French, German,
Italian, Russian or Spanish. For a new one, run `src/gui/i18n.sh pt`, for example, and translate `src/gui/i18n/kothawoc_pt.ts` with Qt Linguist. The phone's own texts
are in `src/gui/android/res/values-*`; `language` there is the code of the language, for notifications. The command line is in English.

`bin/kothawoc run` does the same without a window, for machines without a screen. Only one of the two can use a profile at a time.
The commands below work with either.

### Without a screen

After `make install`, systemd can start it with the computer, and again if it ever fails:

    systemctl --user enable --now kothawoc
    loginctl enable-linger              # also run while you are not logged in
    journalctl --user -u kothawoc   # its messages

For a machine that only stores files, switch off what it does not need: `kothawoc feature imap smtp dav ldap fetch off`.

### Android

    make mirror                     # for the source of ZXing, which reads the codes
    export ANDROID_SDK_ROOT=... ANDROID_NDK_ROOT=... QT_ROOT=...
    scripts/android.sh arm64        # makes bin/kothawoc-arm64.apk; amd64 is for the emulator

This needs Android SDK 35 with its build tools, NDK 26.1, Qt 6.8 for both Android and the desktop, with Multimedia, and the Rust target
`aarch64-linux-android`. It is signed with a test key unless `ANDROID_KEYSTORE` names yours. Android only updates an app
that has the same signature, and removing the app removes its key and files, so choose a key before using it for real.

The Calendars page has "Show them in the phone's apps". With it, any calendar or contacts app on the phone shows and edits them, in an account
named Kothawoc. Todos and notes are not included, as Android has no place for them.

It goes on syncing when the window is swiped away, and after the phone restarts. The Stop button of its notification, or "Switch off" at the end of the
settings, ends it until you open it again, also over a restart of the phone. Settings can ask Android to let it
work while the phone sleeps.

The files are in the app's private storage. The Files app and the file pickers of other apps show them as "Kothawoc". The app
needs no storage permission, and is left out of Android's backups, as a copy of the device key on another phone would be a clone of this device.

## Link two devices

Choose "Show code" on one device and "Read code" on the other. Point the camera at the code, or copy it as text. Without a screen:

    bin/kothawoc pair              # shows a code
    bin/kothawoc pair KOTHAWOC:1:...

A code works once, for five minutes. Whoever reads it gets access to everything, so do not send it to others. The rest of
your devices learn about the new one by themselves.

If both devices are in a group already, both ask whether to join the groups. **REJECT** is the default, because all devices of
both would then share everything.

To stop trusting a device, on all of yours:

    bin/kothawoc remove laptop

It keeps the files that it already has. Your other devices learn of it when they next sync.

The first start over Tor can take several minutes, and each link often takes 30 seconds or more. If both devices are on
the same local network, they then connect directly as well. A firewall may need to allow incoming connections on
high ports on at least one of them. Use `run -lan=false` to turn this off.

Keys can also be exchanged by hand, with `id` on each device and `trust 'KEY' NAME` on the other.

To try two devices on one machine, give each its own folder with `-profile`:

    bin/kothawoc -profile profiles/a run
    bin/kothawoc -profile profiles/b run

## Notifications and tunnels

Show a notification on your other devices, such as when a long job is done:

    make; bin/kothawoc notify "Build finished"
    bin/kothawoc notify -to phone "Tea is ready"

Devices that are away show it when they connect, within 3 days. It is also shown by those that run without the window, if they have a desktop. `mute DEVICE` hides those of one device.

A tunnel makes a program or server that one device can reach available on another. The device it goes through has to allow it first:

    bin/kothawoc tunnel allow 8080 laptop        # on the desktop: port 8080 here, for laptop
    bin/kothawoc tunnel add 9000 desktop 8080    # on the laptop: http://127.0.0.1:9000 is now that program

`udp:5353` is the same for UDP, such as for DNS or a game; through Tor that is slow. `printer.lan:631` instead of a port allows an address in that device's network. `tunnel` lists everything, and `tunnel deny` takes it
back, also for connections that are open. All programs and users on the device with the tunnel can use it. The rules are not
synced, so that a device cannot give itself access to another.

Syncthing can reach your other devices through Kothawoc as well, with `bin/kothawoc feature syncthing on` on each of them. See
[the guide](docs/guides/syncthing.md).

## Files and the clipboard

"Send files" on a device's card gives it files, which land with its downloads and are not part of the synced folder. On a computer you can also
drop them on the card. On Android, choose Kothawoc under "Share" in any app. Without a window:

    bin/kothawoc send phone photo.jpg notes.pdf

The clipboard, a text or a picture, is sent when you choose "Send clipboard": on a device's card, in the tray's menu, in the notification that Kothawoc always
has on Android, or with `clipboard DEVICE send`. If you want text to go to a device each time you copy some, open ⋮ on its card and tick "Share
it automatically" (or `clipboard DEVICE on`). The other device then asks whether you want that too, and nothing goes by itself before you say yes
there. Android does not let apps see what you copy, so a phone always needs the button.

The automatic way, and the tray on Wayland, work with KDE, GNOME, sway, Hyprland and others that let clipboard managers in. They leave out what
password managers mark as secret.

## Remote control

A phone, or another computer, can be the touchpad and keyboard of a computer. Switch it on at the computer that is to be
controlled: open the menu on the device's card and tick "Let it control this computer", or `control DEVICE on`. Then
press "Remote control" on the other device.

It uses what the desktop offers: XTEST on X11, and the RemoteDesktop portal on Wayland (KDE and GNOME have it; sway and other
wlroots desktops do not so far). A Wayland desktop asks for permission the first time. A notification appears when it starts, and the
card has a button to stop it. Switching it off ends it at once.

A phone can be controlled as well, from a computer or another phone: tick "Let it control this phone" on the phone, and then switch
Kothawoc on in Android's accessibility settings, which the app opens. Android first refuses that to apps that did not come from a
store; the app says what to do then. A pointer appears on the phone while it is used. The left button is a finger, the right one
goes back, the middle one goes to the home screen, and the wheel scrolls. The phone can also be put beside a computer's screen, as another
computer can.

## A phone's notifications, battery, and finding it

The battery level of each device is on its card, and there is a notification if
one runs low. "Make it ring, to find it", under ⋮, sounds an alarm on a phone,
even if it is silent, until you tap "Found it", stop it, or two minutes pass.
Any of your own devices may do so, as it cannot be allowed once a phone is lost.

To see the notifications of a phone's apps on another device, open that device
under ⋮ on the phone, tick "See its notifications", and switch Kothawoc on
in the settings that Android opens. The other device can then also dismiss them
and reply to messages. Those that apps mark as secret are left out, and so are
lasting ones such as music players. "Choose apps" leaves out others, such as
that of your bank. Nothing of them is stored, except the names of the apps. On KDE, you can reply to a message in the notification
itself, also one from a friend.

    kothawoc find phone [stop]
    kothawoc notifications phone
    kothawoc notifications phone reply 1 On my way

## Music and videos

A device can show and control what plays on another: pause, next, previous, and
volume. Allow that on the device that plays, under ⋮ and "Let it control what
plays here". On Linux this works with all players that follow the MPRIS
standard, browsers too, and on Android with those that Android itself can
control.

    kothawoc media phone
    kothawoc media phone play
    kothawoc media phone volume 30
    kothawoc media phone jump 1:30
    kothawoc media laptop speaker Headphones

## Sound

A device can play what a computer plays, for example a phone with headphones.
Under ⋮, choose "Play the sound of this device there" on the computer, or "Play
its sound here" on the other device, which the computer has to allow first. It
also works through Tor, a second or so later. Mute the computer itself if you
do not want to hear it twice. The microphone is never sent.

    kothawoc sound phone give
    kothawoc sound phone stop

It works with PipeWire and PulseAudio. A phone gives its own sound with the
same button there, from Android 10. Android asks each time, and has only one
question for sound and screen; the screen is not sent. It leaves out calls, and
apps that do not allow it.

A computer can stay silent while its sound plays on another device: tick "Keep this computer silent meanwhile" there, or use
`sound quiet on`. The volume control of the desktop then shows an output called "Kothawoc: plays elsewhere" until it ends.

## The phone as a webcam

On the phone, open the computer's page and choose "Use the camera of this phone there". Programs on the computer then find a camera
with the name of the phone, until you switch it off on either side. Only the phone can switch it on. Turn the phone for a wide
picture, and choose "Front or back" for the other camera. The sound is not sent. This needs PipeWire on the computer.

## Seeing another screen

"See its screen" is under ⋮ on the other computer's card, or "Ask to see their screen" on a friend's page. Somebody has to agree
there each time. For your own devices you can allow it for good instead, to reach a computer when nobody is at it. Friends can
only ask if you ticked that on their page. Whoever is seen has a line at the top of the window that says so, with a button to stop it.

"Show this screen there" offers yours, without being asked first; they have a minute to accept. While you see a screen, tick "Use the
mouse and keyboard there" below it to help: that is a question of its own there, and ends with the picture. Characters are sent as
they are, so the keyboard layouts may differ. Shortcuts that your own desktop uses do not get through.

On a phone, two fingers enlarge the picture and one moves it. Tick "Control it" to use what you see: tap to click, hold for the right
button, scroll with two fingers, and to drag, tap, then touch again and move. "Keyboard" types there.

The screen of a phone can be seen as well, and used if it may be controlled. Android asks on the phone each time, even if you allowed it for
good. If Kothawoc is not in front there, touch its notification first; a phone that may be controlled shows the question at once.

"Sound" plays here what plays there, calls too, but never the microphone. That is a question of its own as well. On a phone, Android
also asks the first time.

The picture goes over the usual encrypted link. If that is Tor and too slow, both devices can switch on "Look for a direct path" in the
settings. Each then learns the internet address of the other, and so do the servers that help (public STUN servers, or your own). Over Tor it is slower and coarser. On Wayland the desktop itself also asks, once, and which screen to show: do that before you rely on
seeing it from elsewhere.

## Commands

Your other devices can run commands on a computer, such as locking the screen.
Write them in the computer's settings under "Commands", each with a name, and
allow each device under ⋮. The others only see the names. The commands are not
synced and can only be changed on that computer itself.

    kothawoc commands add Lock loginctl lock-session
    kothawoc commands allow phone
    kothawoc do desktop Lock

## Calls

A computer can show who calls your phone, and answer, reject, mute, hang up or make a call. Switch it on at the phone: open the menu
on the computer's card and tick "See and make calls, and send texts". Android then asks for its permissions; the call log is
for the number, and contacts are for the name. A notification with buttons appears on the computer, and the same is on the phone's card there. To
make a call, open the menu on that card, or use `call DEVICE NUMBER`. You speak on the phone itself: Android gives apps no sound of calls. Once installed,
Kothawoc can also be chosen for telephone links (`tel:`) on the desktop. It asks before it calls.

There you can also send text messages, and find numbers by name in your address books. Replies show up with the phone's
notifications. What plays on the computer pauses during a call, unless you switch that off.

The messages that are on the phone can be read there too, once "Read text messages" is ticked on the phone. That is a question of its own,
as such messages often have codes for logging in. The computer asks the phone each time and keeps none of them.

    kothawoc texts phone
    kothawoc people ada
    kothawoc text phone +12025550123 On my way

## One mouse and keyboard for several computers

Open the menu on the other computer's card and choose where its screen is (or `beside DEVICE right`). Push the pointer over
that edge, and it goes there, together with the keyboard; push it back over the same edge to return. The other computer has to let this
one control it, as above. Keys are passed on by their place, so the keyboard layout of the other computer counts: set the same
one there. A phone gets what this keyboard types. The pointer also comes back when the connection is lost, or with Super+Shift+Esc.

On Wayland this needs the InputCapture portal (KDE 6.1 or GNOME 45, or later), and KDE asks for permission each time the program starts.

## Switching things off

Each device can do as much or as little as you want. The window has this under Settings, or:

    bin/kothawoc feature                                  # what is on
    bin/kothawoc feature imap smtp dav ldap fetch off     # such as for a server that only keeps files

It applies at once and stays that way. `run -imap ...` and the like go before it, for that run.

## Synced files

Everything in the profile's `self/` folder is kept the same on all your devices. `run` prints where it is. By default that is
`~/.local/share/kothawoc/default/self/`.

If two devices change the same file while apart, the latest version wins. The other is saved in `self/.conflicts/`,
which is synced too. Copy back anything you want from it, and delete the rest.

## Calendars, todos, notes and contacts

While `run` is going, programs on the same device can use these through CalDAV and CardDAV. To see the address, user
name and password:

    bin/kothawoc apps

In Thunderbird, choose New Calendar, On the Network, and enter that user name and address. For contacts, choose New
Address Book, Add CardDAV Address Book. In Evolution, choose New, Memo List (or Calendar), CalDAV,
and enter the address and user name; that also shows notes, which Thunderbird does not. Only these two have been tried.

Different changes to the same event or contact on two devices are combined. If both changed the same detail, the
latest wins and the other version is saved in `self/.conflicts/`.

Programs that only support LDAP can look up, add, change and delete contacts that way. Thunderbird can only look them up over LDAP, so use CardDAV there, or
choose New Address Book, Add LDAP Address Book, and enter the host `127.0.0.1`, port 5389, and the base DN and bind DN shown.

Only programs on this device can connect. A second profile running at the same time needs its own addresses, such as
`run -dav 127.0.0.1:5234 -ldap 127.0.0.1:5390`.

### Programs that insist on encryption

Start with `run -tls`. Everything then also listens with TLS on a port 10000 higher: 15143 (IMAP), 15587 (SMTP), 15233
(`https://`) and 15389 (`ldaps://`). In mail programs choose SSL/TLS, not STARTTLS. `bin/kothawoc tls` shows the certificate and how to
make programs trust it. Leave this off if you do not need it: these connections never leave the device.

If another program uses one of these ports, Kothawoc starts without that service and says so in the settings. "Change the
ports" there, or this, sets others, for the one with TLS too:

    kothawoc port                     list them
    kothawoc port imap 6143 16143
    kothawoc port imap default

## Mail

While `run` is going, mail programs on the same device can read and file mail through IMAP, and send through SMTP. `bin/kothawoc apps` shows the
server, user name and password. Choose no encryption: the connection stays on this device. Folders, flags, moves and
deletions are the same on all your devices.

Only Thunderbird has been tried. A second profile needs its own address: `run -imap 127.0.0.1:5144 -smtp 127.0.0.1:5588`.

### Fetching from other accounts

    bin/kothawoc mail add work ann@example.org imap.example.org
    bin/kothawoc mail check work

This asks for the password, then logs in and lists the folders without fetching anything. While `run` is going, all mail in the
inbox is copied, and new mail as it arrives. Add folders with `-folder 'Sent Items=Sent'` (then also `-folder INBOX`). For POP3 add `-pop3`, or choose it in the window.

- **Nothing changes at the provider.** Mail is not deleted or marked as read there, and what you do with it here is not
  sent back. Some providers do their own thing after POP3 access; check their settings.
- **The account and password are synced** to all your devices. Where the profile is protected (see below), the
  password is stored encrypted. Every running device fetches;
  a message is still stored once. Use `run -fetch=false` on a device that should not.
- **Many providers need an app password**, made in their settings. Those that only accept their own login page (OAuth), such as
  Outlook.com, do not work yet.
- **Connections go directly** to the provider, unless you add `-tor`. Then they only go through Tor, which some providers refuse.
- `-days 90` fetches only mail of the last 90 days. Leave it out later to get the rest.
- Only tested with local test servers so far, not with any real provider.

### Sending

Add `-smtp` to an account, and say which addresses it is for. Repeat this for each provider:

    bin/kothawoc mail add -smtp smtp.example.org -address ann@example.org work ann@example.org imap.example.org
    bin/kothawoc mail add -smtp smtp.example.net -address '*@ann.example' own ann

The first also fetches; the second only sends. The sender address (From) of each message decides which account is used. `ann+shop@`,
`ann-shop@` and `ann_shop@` count as `ann@`.

If no account fits, or several do, the message is held. A note in the inbox on all your devices says what to type, and any of
them can answer:

    bin/kothawoc mail outbox
    bin/kothawoc mail send -always ID work    # -always remembers it for this address
    bin/kothawoc mail drop ID

Mail normally leaves from the device it was written on. To let it always leave from one device, such as a desktop at home:

    bin/kothawoc mail via desktop             # for all accounts, or name some; "any" undoes it

`desktop` is a name that `peers` shows. Mail written elsewhere then waits until that device is on and connected.

- **Mail is signed with the device's key.** The signature contains that device's Tor address. Anyone who gets mail from
  two of your addresses can see that both come from the same device. Use `-unsigned` for accounts where that matters.
- `kothawoc mail verify FILE` checks a saved message. Mail programs do not show the result yet.
- Mail that cannot be sent is tried again for 3 days. You are told if it is refused.
- If the program is stopped at just the wrong moment, a message can be sent twice, but it is not lost.

## Leaving files out

Normally everything is on every device. A phone can leave out large folders or files, while a machine that is always on keeps them:

    bin/kothawoc skip                  # show the folders, their sizes, and what is left out here
    bin/kothawoc skip add Films        # do not keep this folder here
    bin/kothawoc skip remove Films     # fetch it again
    bin/kothawoc skip larger 100       # do not fetch files over 100 MB; "off" for no limit
    bin/kothawoc skip list Films       # what is in it on your other devices
    bin/kothawoc skip fetch Films/One.mkv   # keep only this here
    bin/kothawoc skip unfetch Films/One.mkv # remove a file here only, once another device has it

The same is in the settings of the application. It is each device's own choice.

- A file that is here is only removed when another device that keeps it has said that it has this version or a newer one.
- Nothing you do in a folder that is left out reaches other devices. If you take it back, new files in it are synced then.
- The size limit is for files that are not here yet. Those made on this device are synced, whatever their size.
- When less than 500 MB are free, the application warns. Files over 1 MB are not fetched if less than 200 MB would remain.
- Mail, calendars and contacts cannot be left out. To have a device only store them, switch features off (see above).

## Calendars and address books

The application's Calendars page makes, renames, colours and deletes them, on all your devices. Without a window:

    bin/kothawoc calendars add Family "#0b8043"
    bin/kothawoc calendars rename Family Home
    bin/kothawoc contacts add Work

On Android, "Show them in the phone's apps" on that page puts them in the phone's own calendar and contacts. It is off until you
switch it on, and Android asks for permission. Entries can then be added and changed there. On a computer, use a program such as
Thunderbird; Settings shows how to connect it.

They can be shared with a person, on the page about them under People, or with all members of a private group, on the page of that group.
A calendar can be shared with only the times when you are busy, and so can all of yours together. If you own the group, whoever you add gets it too; in a group of somebody
else you are asked about each new member first. It only goes to people whom you are connected to directly.

To give a friend one contact, press "+" in the conversation with them. You see what is in it before it goes; your notes about that
person stay here. The other one can then add it to their address book.

## Deleted and changed files

When you delete a file, your other devices keep it for 30 days, if it fits in a quarter of their free space:

    bin/kothawoc deleted               # list them, also those of connected devices
    bin/kothawoc restore "a/file.txt"  # bring it back, on all devices

When a changed file arrives, a device also keeps what was there before, in the same space and for as long: at most one version every ten minutes,
20 of each file, none larger than 100 MB:

    bin/kothawoc versions                 # of all files
    bin/kothawoc versions "a/file.txt"    # of this one, with a number for each
    bin/kothawoc versions "a/file.txt" 2  # make it that again, on all devices

The application has this in its settings. It includes events and contacts. Deleted mail is in the mail program's own trash folder.

## Protection

Links between devices are always encrypted. This is about what is stored on each device.

**Keys and passwords.** The application keeps a key in the system's key store (GNOME Keyring, KWallet or another with the
"Secret Service" interface, and Android's own key store). With it, the device key, the password for programs and the
passwords of mail accounts are encrypted. This happens by itself, except with `-profile`/`--profile`. If there is no key
store, they are stored readable, as before.

    bin/kothawoc protect          # show what is protected
    bin/kothawoc protect on       # or off, which stays off
    bin/kothawoc code             # make a recovery code

Without the key store, only the **recovery code** opens the profile. If both are lost, so is this device's identity: it has to
be set up and paired again ("Lost both?" in the window, or `kothawoc start-over`). Its files are only lost if they are encrypted too.

**All files.** If the disk is not encrypted already, this encrypts the content and names of all synced files here, and
the mail server's index:

    bin/kothawoc encrypt on       # or off; also in the settings of the application

- It needs a recovery code, and shows a new one if there is none.
- Everything is copied, checked and only then deleted, so for a while it needs as much free space as the files use. Deleting
  does not wipe a disk: old content may be found on it until it is overwritten.
- Other programs can no longer open the files directly. File managers can, at `webdav://me@127.0.0.1:5233/files/` (KDE) or
  `dav://me@127.0.0.1:5233/files/` (GNOME), with the password that `apps` shows. This also works without encryption.
- It is each device's own choice. The others do not notice.
- Still readable: names of trusted devices, settings, which Tor relays are used, how many files there are and their sizes.
- The log is encrypted too, and `kothawoc log` shows it. Text that `kothawoc run` writes to a terminal or to systemd is not.
- It protects a device that is switched off or a copied disk, not against programs that run as you.

**Headless devices** often have no key store. They can read the recovery code from a file instead, which should be on another
disk, or come from systemd (`LoadCredentialEncrypted=kothawoc-code:...`):

    bin/kothawoc -key-file /media/key/code code          # makes the code, and the file
    bin/kothawoc -key-file /media/key/code encrypt on
    bin/kothawoc -key-file /media/key/code run

## Files in a profile

The folders follow the XDG standard of Linux desktops:

| Folder | Variable | Contents |
|---|---|---|
| `~/.local/share/kothawoc/default` | `XDG_DATA_HOME` | Everything that matters. Back this up, as a whole |
| `~/.local/state/kothawoc/default` | `XDG_STATE_HOME` | `log`, `tor/` and `mailserver/`. They are made again when missing |
| `$XDG_RUNTIME_DIR/kothawoc/default` | | `control`, a socket for the commands |

With `-profile DIR` (`--profile` for the application), everything is in that one folder instead.

| File | Contents |
|---|---|
| `device_key` | This device's private key, encrypted if the profile is protected. Never copy it to another device. |
| `app_password` | The password for mail, calendar and contact programs. Delete it and restart to get a new one. |
| `tls_ca.pem`, `tls_key.pem` | Only after using `-tls`: the certificate for programs to trust, and the private key. Delete both to get new ones |
| `trusted_devices` | One trusted key per line, with a name. Use `remove` to remove a device: a line that is only deleted here comes back when your other devices still vouch for it. |
| `vault.json` | The key for everything encrypted, itself encrypted with the key store and the recovery code. Without this file they are of no use |
| `storage.json` | Whether all files are encrypted |
| `device_name` | What other devices call this one |
| `features.json` | What is switched on or off here. Not synced |
| `rules.json` | Tunnels, what other devices may reach here, and which are muted. Not synced |
| `log`, `log.old` | Messages of the graphical application, from this run and the last. With encryption, `.encrypted` is in their names |
| `self/` | Your synced files. With encryption, this, `sync/` and `mailserver/` have `.encrypted` in their names |
| `mailserver/` | The mail server's index. It has links to your mail and not a second copy. While the program is stopped it can be deleted; it is filled again |
| `sync/` | What has been synced. If you delete `self/` on purpose, delete this too |
| `tor/` | Tor's own state |

## Licence

MIT. Libraries keep their own licences; see `LICENSES/`.
