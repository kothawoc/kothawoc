# Phase 1 design: PersonalSync, the self group (draft 5)

The **self group** is the user's own identity: the group of devices that belong to one person. It is a term of the design, and not the
name of the program.

Scope: `brief-pt-1-of-3.txt` plus later clarifications. Parts 2 and 3 have not been read or designed for.
Status: steps 1 to 8 of the build order are done. What is missing is in `TODO.md`. Code sources and licences are in `CREDITS.md`.

## 1. Principles

- **A device is its key.** The device's public key is its identity, and its Tor address comes from that key.
- **Links are peer to peer.** Once connected, neither side is the server. Each service gets its own channel.
- **Refuse by default.** Unknown devices are rejected unless a pairing code is being shown. Unknown services
  are refused without dropping the link.
- **Files are the truth.** Synced data is ordinary files. Databases are only local copies that can be rebuilt.
- **Reuse first.** Search for suitable code before writing each part, and record it in `CREDITS.md`.
- **Park, don't discard.** Ideas set aside go in section 9 with the reason.
- **Core is MIT.** No GPL or AGPL code. Unmodified MPL-2.0 dependencies are accepted, because MPL covers only its own
  files. The GUI is MIT too, and uses Qt under the LGPL as shared libraries. Linux and Android come first, but
  portable choices are preferred where they cost nothing.

## 2. Data model

The syncing described here is built, in `store/` and `filesync/`. `calendars/` and `contacts/` are
in use, and so is `mail/`, except the outbox; the other folders are still a plan.

```
<profile>/
|-- device_key, trusted_devices, tor/     never synced
|-- app_password                          never synced: for calendar and contact programs on this device
|-- mailserver/                           never synced: the mail server's copy, can be deleted
|-- sync/index                            never synced: versions, and how far each device has got
`-- self/                                 synced between the user's own devices
    |-- members/<device-id>               name, who introduced it, revoked or not
    |-- config/<service>/                 server settings
    |-- secrets/<service>/                mail credentials
    |-- calendars/<collection>/           events, todos and notes, one .ics file each
    |-- contacts/<collection>/            one .vcf file each (also the LDAP view)
    |-- mail/<account>/                   messages, their state, and the outbox
    |-- .conflicts/                       losing versions, synced like everything else
    `-- .sync/                            not synced: temporary files, recent versions for merging, and shows
                                          that the folder is really there
```

One file per item matches the existing "vdir" convention for calendars and contacts, used by tools such as
vdirsyncer.

### Leaving files out

A device can leave out folders, and files over a size. It keeps no records of what it leaves out, and does not pass any on. So
it can neither look as if files were deleted, nor say anything about versions it does not have.

- When a folder is left out, this device asks all others for all their records again. A file is dropped when a record includes
  the version that is here. Until then it stays, is still offered, and conflicts are left to a device that keeps the folder.
- A device that is about to drop a file says so with its record (`leaving`). That does not count as having it. Otherwise
  two devices that leave out a folder at the same time could each rely on the other.
- After each change of what is left out, a device counts its edits under a new random id in the versions. A new file with
  the name of a forgotten one is then a separate version, and not the next one, so neither is lost.
- The random tests (`TestSkipRandom`) check that no content that is current disappears from all devices.

### Encryption at rest

Each profile can have a random master key (`vault.json`). It is stored encrypted, once with a random key from the system's key
store, and once with a random recovery code of 160 bits. There is no passphrase, as people choose weak ones. All other keys are
made from it with HKDF, one for each purpose.

| What | When | How |
|---|---|---|
| `device_key`, `app_password`, `tls_key.pem` | With a vault | XChaCha20-Poly1305, bound to the file's name (`vault.Seal`) |
| `self/secrets/` | With a vault | `disk.Sealed` for these files only; their names stay |
| All of `self/`, old versions, temporary files | Encryption on | `disk.Sealed`: 64 KiB pieces with ChaCha20-Poly1305, a key for each file; names with HMAC-SIV and AES-CTR |
| The index in `sync/` | Encryption on | Each line by itself (`disk.Lines`), as the file only grows |
| mox's database | Encryption on | AES-256-XTS for each page, in our copy of bbolt. XTS does not detect changes |

- The store sees plain names, content, sizes and times. Its tests pass on both kinds of storage.
- A program that runs would take what another one encrypts for content, and sync it. So all changes need the profile's lock, and
  a profile that was opened before a change cannot be started after it.
- Turning encryption on or off stops the core, copies everything, reads the copy back and compares it, switches `storage.json`, and
  deletes the original. The core then starts again in the same process. A crash at any point leaves one complete set.
- KWallet writes a new secret to disk 5 seconds after accepting it, so protecting waits for 7.
- An encrypted database cannot be mapped into memory, so all of it is kept there.
- The keys for all of this are in memory while the program runs.
- On Android only keys and passwords are encrypted. Android encrypts the storage of apps itself.

### Records

Each file, including deleted ones, has a record: path, content hash, size, when and by which device it was
changed, and one counter per device that has changed it. The counters show whether one version follows another or
both changed separately, without relying on clocks. Records are kept in an index, which can be rebuilt from the files.

### When devices meet

| Situation | Result |
|---|---|
| Only one side changed the file | Take the newer version |
| Both changed it | Calendar and contact files are merged. For others the latest wins, and the other goes to `.conflicts/` |
| Both made the same change | Nothing to do |
| One deleted it, one edited it | Keep the edit |
| A file on one side is a folder on the other | Keep the folder; the file goes to `.conflicts/` |

- **Order does not matter.** Every device reaches the same result whatever route changes take. Merging calendar and
  contact files must keep to this: the same inputs must give the same bytes everywhere.
- **Files are replaced whole.** Content is checked against its hash in a temporary file, then moved into place.
- **A missing or unreadable folder is not a deletion.** Syncing stops if `self/.sync` is missing.
- **Clocks** only choose between separate changes, and the loser is always kept.
- **Not signed yet.** Records are trusted because they come from a trusted device. Signatures are needed before
  sharing with other people, or to ignore changes passed on from a revoked device.
- **Not synced:** empty folders, symbolic links, permissions and names other systems cannot store.
- **Deletions** are remembered for good at the moment. They are small, and can be cleaned up later.

### Merging calendars and contacts

`pim/` compares both versions with the last one they share, and keeps the changes from each side.

- Single details, such as the title or place, are merged separately. Start and end times go together, and so do a
  todo's status, completion date and percentage.
- Lists, such as categories, attendees, phone numbers and reminders, get what either side added and lose what either removed.
- Long text is merged line by line with diff3.
- If both changed the same detail, the latest wins and the whole losing version also goes to `.conflicts/`. At the
  moment only the log and that folder show this; the GUI should point it out.
- Up to 12 versions of each file are kept for this, spread further apart as they age. They are not synced. Without a
  shared version, or for files over 1 MB, it falls back to the latest wins and keeps the other.

### Protocol

Each device pulls from the others. It asks for records after the last one it saw, using `changes@personalsync.v1`, and leaves
that open to hear about new changes. It fetches missing content with `content@personalsync.v1`, up to 32 files at once
because each takes a round trip over Tor. An interrupted file starts again from its beginning. Changes also pass
through devices in between, so two devices that are never online together still catch up.

### Todos and notes

Both use CalDAV, like events: todos are `VTODO` and notes are `VJOURNAL`. Collections accept all three unless a
program asks for one kind when creating it.

App support for `VJOURNAL` is patchy and needs testing. An IMAP notes folder is a possible addition.

### Calendar and contact server

`dav/` serves CalDAV and CardDAV at `http://127.0.0.1:5233/`, only to this device, with a random password for each profile.

- Programs find the calendars and address books by themselves. Tested with Thunderbird 153: events, todos and
  contacts both ways, and separate edits merged. Notes are only tested with a library, because Thunderbird has no support for them.
- A program that has not seen the latest version is refused, so it cannot overwrite a change that just arrived.
- One `personal` calendar and address book are offered at first, and stored only once used, so that new devices do
  not each create their own. Name, colour, description and accepted kinds are small files in the collection's folder.
- go-webdav cannot create calendars with all their details, or rename or colour them, so `dav/collection.go` does. Its
  contact search minds capitals and only checks the first number, so `dav/search.go` replaces it.
- go-vcard damaged some contacts when rewriting them: `CATEGORIES:a,b` became one category. `third_party/go-vcard` has
  a small fix, which should be offered to that project.
- Missing: scheduling (sending invitations) and `sync-collection`, so programs list everything on each refresh.

### LDAP

`ldap/` offers the same contacts, to look up, add, change or delete, at `ldap://127.0.0.1:5389/` under `dc=personalsync`, with an `ou` for each address
book. It uses the same password, and only this device can connect. CardDAV is the better choice where a program has both,
because it can also make changes and work offline.

- Tested with `ldapsearch` and Thunderbird 153: searching the address book, and completing addresses when writing mail.
- Names follow `inetOrgPerson`, plus the ones Thunderbird uses for home addresses and second email addresses.
- Contacts are kept in memory once read, because programs search on every key press.
- glauth/ldap shortened filters such as `a*b` to `a*`, and dropped the connection for text with brackets.
  `third_party/glauth-ldap` has a fix, which should be offered to that project.
- A change only touches the fields it names. The rest of the contact, such as its photo, stays as it was. An attribute without a place in
  a contact is refused, so nothing is lost silently. Tested with OpenLDAP's `ldapmodify`.
- Every search and change needs the password. Without it, a program can only see that this is an LDAP server.
- Missing: renaming entries, photos, contact groups, a schema for programs that ask for one, and encryption (not needed on one device).

### TLS for local programs

Off unless `run` is started with `-tls`. Traffic stays on the device, so it adds no security, but some programs insist on
`https`, `ldaps`, `imaps` or `smtps`. Each service then has a second port, 10000 higher. `localtls` ends the
encryption there and passes the content on to the ordinary port, so the services know nothing about it.

- Go's own `crypto/tls` and `crypto/x509` do all of it. No other library is needed.
- The certificate is signed by an authority made for it. That is only valid for `localhost`, `127.0.0.1` and `::1`, and its
  key is never saved, so trusting it gives nobody the means to make other certificates. Each profile has its own, for 10
  years.
- `personalsync tls` shows the fingerprint, and how to trust it. The program does not change what the system trusts.
- Left out: STARTTLS, and trusting it automatically. [smallstep/truststore](https://github.com/smallstep/truststore) could do the latter,
  but needs administrator rights and `certutil`, and does not look for Thunderbird's profiles.
- On Android, apps ignore certificates added by the user unless they opt in, so this may not help there.

## 3. Mail

- **Stored as received.** Tags such as `[External]` stay in the stored and displayed message.
- **Signing.** The device a message is written on signs it with its own key, in the format of DKIM but in a header of its
  own, `X-Personalsync-Signature`. The domain is the onion address, which is the public key. It covers the sender,
  recipients, date, subject, type and body. What is signed always begins with `from:`, so it cannot be reused in SSH.
- **Which key.** For now the device key for all accounts, or none (`-unsigned`). A separate key for an account is to
  become a choice, for those who do not want their addresses linked. `mail/sign` works with any ed25519 key; what is missing
  is keeping such keys, and contacts learning them.
- **Checking.** Known gateway tags are removed from a temporary copy of the subject. The signer applies
  the same rule before signing, so a subject that really begins with a tag still verifies.
- **In mail programs.** Mail gets the tag (IMAP keyword) `signed` when it arrives, if a contact or an own device signed it, and
  `suspicious` if somebody else did than the contact it says it is from. Thunderbird 153 shows them once the user adds tags
  with the names "Signed" and "Suspicious". Providers cannot set these.
- **Limits.** The tags are not set again when somebody becomes a contact later. Mail whose signature no longer fits has none,
  as lists and gateways change mail too. A gateway that changes the body, for example by adding a footer, breaks the signature. This is
  shown as "changed", not hidden.
- **Master key (optional).** It signs the user's device keys, so contacts see several devices as one person
  and a lost device can be revoked.
- **Accepted trade-off.** Recipients can work out the sending device's Tor address. Strangers are still refused, but
  may be able to tell when it is online.

**Built so far:** mail as synced files, and a local IMAP server. The files are the truth. Below `self/mail/main/`:

- `messages/<xx>/<hash>.eml`: a message exactly as received. It never changes, and is deleted with its last copy.
- `state/<id>.json`: folder, flags and arrival time. Separate changes to one message are combined.
- `folders/<id>.json`: a folder and what it is for (sent, trash and so on). The id follows from the name.

**Each message is stored once.** mox wants a file for each message. For those that are in the synced files it gets a link that names the
content instead, and reads go to the synced file. Only a message that a program just added is a real file, until the next sync, well under a second.
400 messages of 48 kB took 20.4 MB in `mailserver/` before this, and 1.7 MB after. Older profiles are converted at the next start.
As mox's copy can no longer save a message that another device deleted too early, the store sets deleted messages aside in
`.sync/deleted/` for a week. That is not synced.

**The IMAP server is mox, slightly modified, and can be replaced.** Its database is only a local copy in `<profile>/mailserver/`. Delete that
and it is filled again from the files; mail programs then download the mail again.

| Part | Knows about |
|---|---|
| `mail` | Files, and two small interfaces: `mail.Server` and `mail.Tx` (one all-or-nothing update). Not mox or any database |
| `mail/moxserver` | mox and its database. The only package that does |
| `mail/mailtest` | A server in memory, and `Run`: the checks that any server must pass |

To use another server or database, write another `mail.Server`, pass `mailtest.Run`, and change one line in
`app`. Synced mail stays as it is.

How changes behave:

- What mail programs did is copied to the files first, then the files to the server, in one update. A crash repeats it safely.
- A message changed on one device and deleted on another is kept.
- Renaming a folder changes the state of every message in it. Other devices see their mail move.
- A new message in a folder that was deleted elsewhere brings the folder back.
- Each device numbers its messages separately, so a mail program should stay with the same device.

Checked on 2026-12-30: 400 random histories on three devices with failures and lost servers, where no message was lost or
doubled; mox against the same checks over IMAP; ten sudden stops; and Thunderbird 153. With 4,000 messages the server filled in
10 s, the second device had everything in 26 s, one flag crossed in 0.2 s, and memory was about 73 MB.
What is left to do is in `TODO.md`.

**Fetching** (`mail/fetch`) copies mail from IMAP and POP3 accounts, and never changes them. Accounts are in `config/mail/`,
passwords in `secrets/mail/`, both synced, so any device can fetch.

- **Several devices fetch the same mail.** A message is named after its account, folder and headers, not the server's
  numbering. Each device creates exactly the same first version of it (`store.Import`). Whatever was done with it since
  counts as newer, so a device that was off does not bring back what was moved or deleted elsewhere.
- Headers are looked at first. A message another device already brought is not downloaded again.
- IMAP servers tell when there is new mail in the first folder (IDLE). Everything is also checked at least every 5
  minutes.
- TLS is required, except to 127.0.0.1. After a refused login it waits 30 minutes, as accounts can get locked.

Tested on 2026-12-30 with mox as the provider and two devices: 1,500 messages with four sudden stops while fetching, a device
that was off, and a provider that went away; also a test IMAP server with TLS and STARTTLS, and a small POP3 one. Not
tried with a real provider.

**Sending** (`mail/send`, `mail/account`, `mail/sign`). Programs hand mail to a local SMTP server, which puts it in a synced
outbox before it says yes.

- **Which provider.** The From address decides: an exact match, then the address without what follows `+`, `-`, `_` or `=`,
  then a whole domain (`*@example.org`). If none or several fit, the message is held and the user is asked through a
  message in the inbox on all devices. A graphical program can ask with the same files later.
- **Which device.** The one it was written on, or a fixed one for that account.
- **Never two devices.** Settings reach devices at different times, so they could disagree on who sends. The writing device
  therefore records the account and device in a `.route` file, and only the device named there sends. An answer from the user
  replaces it.
- **Failures.** Each recipient is tracked separately. Temporary failures are tried again for 3 days, refusals are reported.
- **At least once.** SMTP cannot tell whether a message was taken if the connection or program stops right then, so it is
  sent again, with the same Message-ID.
- Mail for an account that always leaves from one device is still signed by the device it was written on.

Tested on 2026-12-30 with two mox providers and two devices: choosing, asking on one and answering on the other, a fixed device
that was off, a provider that was away, and Thunderbird 153 sending. In each of four runs with 100
messages and 28 sudden stops, none were lost and at most two were sent twice.

## 4. Transport interface

Built in `link/`, `transport/tcp/` and `transport/tor/`. Tested between two copies on one machine, over local TCP and
over the real Tor network. Accepting links uses `gliderlabs/ssh`; dialling uses the library it wraps, because it
only covers the accepting side.

```go
type Transport interface {
	Name() string // "tcp", "tor"
	Dial(ctx context.Context, peer identity.ID) (net.Conn, error)
	Listen(ctx context.Context) (net.Listener, error)
}
```

- **Hello:** the dialling side sends a short hello once connected. This gives the accepting side its handle on
  the link, so that it can open channels too.
- **Lost connections:** each side checks the other every 30 seconds and closes a link that stops answering.
- **Tor:** `Dial` turns the device ID into an onion address and uses go-arti. `Listen` returns its onion service.
- **One key for both:** the SSH key, converted to Tor's format, gives the same public key and so a fixed address.
- **LAN:** arranged over the Tor link, as shown below. Nothing is announced on the local network.
- **Both dial at once:** keep the session dialled by the device with the lower ID.
- **Slow Tor:** the interface reads local files and never waits for the network.

### Moving to the LAN

Built in `lan/`.

```
   Device A (dialled over Tor)                    Device B
        |<============ trusted link over Tor =============>|
        |----- open "lan@personalsync.v1" ------------------->|
        |                                                  | opens a random high port
        |<---- my LAN addresses and that port -------------|
        |                                                  |
        |===== direct LAN connection =====================>|
        |<==== SSH: both prove their keys again ==========>|
        |----- done -------------------------------------->| closes the port
        |                                                  |
        |  If that fails, A opens a port and B connects:   |
        |----- my LAN addresses and port ----------------->|
        |<==== direct LAN connection ======================|
        |<---- done, or no direct route -------------------|
```

- The port accepts only the expected device, only from this device's own networks, and closes afterwards.
- Offered addresses are tried only if they are on one of the device's own networks, so a direct link never goes out
  over the internet. Networks joined by a router are therefore not used yet.
- The Tor link stays open. New channels prefer the direct link and fall back to Tor.
- If the direct link drops, or never worked, A tries again after 30 seconds, then less often, up to every 5 minutes. It tries
  at once if its own network changes.
- **Limit:** with no internet there is no Tor, so two devices on the same LAN cannot find each other. Remembering
  the last address and port, or a manually entered address, could cover this later.

## 5. Peer link and channels

```
   Device A (dialled)                             Device B (listened)
        |                                                  |
        |===== Tor circuit or LAN connection =============>|
        |<---- B proves its key ---------------------------|  A: is this who I dialled?
        |----- A proves its key -------------------------->|  B: is this a trusted device?
        |<=========== encrypted link, now equal ==========>|
        |                                                  |
        |----- open "sync@v1" ---------------------------->|
        |<---- accept -------------------------------------|
        |<==== compare versions, exchange changes ========>|
        |                                                  |
        |<---- open "notify@v1" ---------------------------|
        |----- accept ------------------------------------>|
        |                                                  |
        |<---- open "tunnel@v1" ---------------------------|
        |----- refuse: not allowed ----------------------->|
        |                                                  |
        |----- open "clipboard@v1" ----------------------->|
        |<---- refuse: unknown service --------------------|  link stays up
```

Each device has a rule for every peer and service. New services, such as clipboard sharing, need a new
channel name and a handler, not a change to the link. Channels share one connection, so large transfers
are sent in small pieces to keep others responsive.

### Notifications and tunnels

Both are channels that either side can open, and the other side can refuse. Each device decides for itself, in `rules.json`, which is
not synced: otherwise a stolen device could write itself a permission.

- `notify@personalsync.v1`: the request has a title and a text, and the answer says whether it was shown. Allowed until muted. Text is
  shortened, and characters that hide or reorder text are removed. It is not kept for devices that are away.
- `tunnel@personalsync.v1`: the request has an address, the answer is "ok" or a reason, and then the data follows. Refused unless that exact
  address is allowed for that device, or for all. The permission is checked again every second.
- Data in a tunnel goes in pieces with a length, and an empty piece is the end. So when a link breaks, the program sees
  an error, and does not take half a file for a whole one.
- Removing a device also forgets its rules, so that they do not come back if it is paired again.

### Features

`features.json` says what a device does: mail, sending, calendars, LDAP and TLS for its own programs, fetching mail, local links and Tor. Each
can be stopped and started while the rest goes on. It is not synced, as a phone and a server need different things.

## 6. Pairing and introductions

The code holds a version, the device's `.onion` address and a random one-time secret. It expires after 5 minutes or one
use. Either device may show it, and either may be the existing member.

```
  Desktop (shows QR)                               Phone (scans)
        |                                                  |
        | pairing mode on                                  |
        | . . . . . . . . . camera . . . . . . . . . . . .>|
        |<============ connect over Tor ===================|
        |----- proves key -------------------------------->|  must match the QR code
        |<---- proves key ---------------------------------|
        | unknown device: may only open "pair@v1"          |
        |<---- proof that it knows the secret -------------|
        |----- proof in return --------------------------->|
        | secret destroyed, pairing mode off               |
        |<========= each records the other's key =========>|
        |                                                  |
        |<==== member shares its list of trusted devices =>|
        |<=================== first sync =================>|


  Phone (now a member)        Laptop (new)         Desktop            Raspberry Pi
        |<==== pair as above ====>|                    |                    |
        |-- trusted devices ----->|                    |                    |
        |-- signed "laptop joined" ------------------->|                    |
        |                         |                    |    (was offline)   |
        |                         |                    |-- passes it on --->|
        |                         |<=== can connect ==>|                    |
        |                         |<================ can connect ==========>|
```

**Built.** What differs from the first plan or adds to it:

- The code also holds a few local addresses, so that pairing on one network does not wait for Tor.
- Introductions and removals are signed files, `self/devices/DEVICE/SIGNER.json`, so ordinary syncing passes them on. The newest
  statement counts, and a removal wins a tie. When a device vouches for one that it learned about, it keeps the original
  time, so that it cannot bring back a removed one by accident.
- A removed device that is paired again brings its group along, and the user is asked.
- Introductions are signed by an existing member, so any member can pass them on.
- No camera on either device: show the same details as text to copy.
- **Risk:** any member can introduce others, so a stolen, unlocked device can too, until it is revoked.
  A master key could later be required for introductions or revocations.
- **Already in different groups:** nothing is shared automatically. The user is warned that merging exposes each group's
  data to the other. A large **REJECT** button is the default, and merging needs a deliberate choice on both devices.

### Profiles

A profile is one data folder with its own device key, Tor address, group and data. Running a second copy with a
different folder gives a second, separate identity. The core must therefore take its folder as a setting and keep
no global state. Each folder is locked while in use, and each profile needs its own local ports for mail and calendar apps.

## 7. Architecture map

```
 +----------------+  +----------------+  +----------------------------+
 | Linux desktop  |  | Linux headless |  | Android                    |
 | Qt app, tray   |  | command line   |  | the same Qt app            |
 +-------+--------+  +-------+--------+  +-------------+--------------+
         | built in          | built in                | built in
         v                   v                         v
 +---------------------------------------------------------------------+
 | CORE (MIT, Go): the `app` package; a C library for the Qt app       |
 |                                                                     |
 |  For standard apps                         To outside providers     |
 |  +-----------+ +---------+ +-------------+ +---------------------+  |
 |  | IMAP      | | LDAP    | | CalDAV and  | | fetch: go-imap,     |  |
 |  | mox trial | | (built) | | CardDAV     | |        go-pop3      |  |
 |  | SMTP      | |         | | (built)     | | send:  go-smtp      |  |
 |  | go-smtp   | |         | | go-webdav   | |                     |  |
 |  +-----+-----+ +----+----+ +------+------+ +----------+----------+  |
 |        |            |             |                   |             |
 |  +-----+-----+      |             |                   |             |
 |  | mox store |      |             |                   |             |
 |  | (local)   |      |             |                   |             |
 |  +-----+-----+      |             |                   |             |
 |        v            v             v                   v             |
 |  +---------------------------------------------------------------+  |
 |  | Synced files + version records + merging                      |  |
 |  +-------------------------------+-------------------------------+  |
 |  +-------------------------------+-------------------------------+  |
 |  | Channels: sync | notify | tunnel | pair | later: clipboard... |  |
 |  +-------------------------------+-------------------------------+  |
 |  +-------------------------------+-------------------------------+  |
 |  | SSH link: identity, encryption, channels (x/crypto/ssh)       |  |
 |  +---------------+-------------------------------+---------------+  |
 |  | Tor: go-arti                  | LAN: TCP, arranged over Tor   |  |
 +--+---------------+---------------+---------------+---------------+--+
                    v                               v
                      the user's other devices
```

The application is one program with the core inside it, not a window for a separate service. Closing it hides it in the
tray. `src/gui/core` wraps the core as a C library: JSON requests in, JSON answers and "something changed" out. The same requests
are accepted on the socket `control` in the profile, for the command line. Only the user's own account can open it.

### Android's calendar and contacts

`phone/` keeps Android's shared calendar and contacts the same as the files, so that all apps on the phone can show and edit them. It is off
until the user switches it on, and Android then asks for permission.

- All decisions are made in Go, and tested against imitated tables. `PhoneData.java` only passes on queries and changes, and says when an app changed something.
- The existing libraries for this (ical4android, vcard4android) are GPL, so the mapping is our own.
- Everything belongs to an Android account named PersonalSync, without a password. Other accounts on the phone are not touched.
- Each row remembers which version of the file it shows. An edit only changes the fields it is about. What another device changed meanwhile is
  merged, using a small copy of each file as the phone last got it, in the state folder.
- Android marks what apps change or delete. If a row is just gone, such as when the user removed the account, that is not a deletion, and it comes back.
  A change made on another device goes before a deletion on the phone.
- Switching it off sends the last edits, and then removes the account with all it has.
- Android keeps this data in its own database, readable by any app the user allows, also if our files are encrypted.

### Android

- A foreground service owns the core, and the window attaches to it. Its type is `connectedDevice`, as Android 15 stops `dataSync` after 6 hours a day.
- Qt ends its process when the window is swiped away. So the window has a process of its own, and the core with its links goes on in another (`:core` in the manifest). `src/gui/far` connects the two over a socket in the app's private folder.
- The profile is in the app's private storage, and Tor's data where backups never look. Shared storage would need broad
  permissions, and lets other apps read everything. A documents provider (`SyncedFiles.java`) gives other apps what the user picks.
- Hard links are not allowed there, and Go cannot list the network addresses, so the service passes them on.

## 8. Shortlist: what to reuse

| Need | Best candidate | Plan |
|---|---|---|
| File scanning and safe writes | Go's `os.Root`, fsnotify (BSD) | **Used.** Mutagen (MIT) was considered, but its code is tied to syncing two sides, permissions and symbolic links. |
| Multi-device version tracking | Our own, small | **Built** in `store/`. |
| Merging long text | diff3 (MIT) | **Used.** |
| Calendar and contact serving | go-webdav, go-ical, go-vcard (MIT) | **Used.** tokidoki (MIT) was a guide to the structure; its file storage does not cover syncing or creating calendars. |
| IMAP server | mox (MIT) | In use behind `mail.Server`; go-imap (MIT) is the fallback. |
| Trusting local certificates | smallstep/truststore (Apache-2.0) | Use as a library. mkcert (BSD) is the original. |
| LDAP | glauth/ldap (BSD), from GLAuth | **Used**, with a small fix. GLAuth and authentik (both MIT) were checked: their gateways are mostly logins and groups, which are not needed. gldap (MIT) has had no changes since 2024 and leaves filtering to us. |
| QR codes | go-qrcode (MIT), ZXing-C++ (Apache-2.0) | **Used.** To show and to read. |
| Clipboard and notifications, later | kcd (MIT) | Go KDE Connect daemon; look at its desktop integration. |

**Not usable as code:** jsync (GPL-3.0). **Avoid:** Syncthing (MPL-2.0, but useful for design ideas).

## 9. Parked ideas

| Idea | Why parked | Look again when |
|---|---|---|
| SQLite as the synced store | Files are easier to inspect, back up and merge | Many small files prove slow, especially on Android |
| `go-ds-crdt` | Brings in much of the IPFS stack | Our own sync proves inadequate |
| `go-imap` as the IMAP server | mox is more complete | The mox trial fails |
| Separate mail-signing key | Device keys as identity are intended | Exposing device addresses becomes a problem |
| Storing a cleaned copy of each mail | Only needed while checking | Checking proves slow |
| Short typed pairing codes (`go-codepair`, `cpace`) | A QR code holds a strong secret already | Pairing without cameras is awkward |
| mox `smtpclient` and `dkim` | Sending goes through existing providers | Direct delivery is wanted |
| LAN discovery with `zeroconf` | Devices swap LAN addresses over Tor instead | Syncing on a LAN without internet is wanted |
| Requiring a master key to add or revoke devices | Optional; not in the first version | Protection from stolen devices is needed |
| Windows and macOS | Not a current target | Before a public release |

## 10. Proposed build order

1. **(Done)** Git repository, licence checks, profiles, device keys, SSH links and channels, tested with fixed local addresses
2. **(Done)** Tor, then moving to the LAN
3. **(Done)** Synced files: versions, deletions, conflicts and offline changes
4. **(Done)** Calendars, todos, notes and contacts, including merging separate edits, and LDAP
5. **(Done)** Mail: synced mail, the local IMAP server, fetching, sending and signing. Optional TLS
   for local programs is done too
6. **(Done)** QR pairing, introductions and revocation
7. **(Done)** The application, for Linux and Android
8. **(Done)** Notifications and tunnels between devices
9. **(Done)** Encryption and the key store, leaving out folders and large files, switching features off, a system service for headless
   machines, and adding and changing contacts over LDAP
10. **(Done)** Android's own calendar and contacts
11. **(Next)** Tests on real devices and with real mail providers, before anything is released

Tor comes early because LAN links and pairing both
depend on it. It has been tested in an Android emulator, but not on a real phone, behind a restrictive network, or between separate machines.

## 11. Decisions

| Question | Decision |
|---|---|
| MPL-2.0 dependencies | Accepted, as long as the project's own code stays permissive |
| Project licence | MIT for now; Apache-2.0 is also acceptable |
| Pairing devices from different groups | Optional, with REJECT as the default |
| Separate identities | Profiles: one folder each |
| Where files go on Linux | The XDG standard folders. The records of what was synced stay beside the synced files, as losing only one of the two could look like deletions |
| Repositories | One, with our code in `src/`. Split off a part when another project uses it, or when it needs its own releases. The core has no knowledge of the application, so that stays easy |
| Master key for adding or revoking devices | Not at first; may be added later |
