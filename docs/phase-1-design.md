# Phase 1 design: the Self Group foundation (draft 4)

Scope: `brief-pt-1-of-3.txt` plus later clarifications. Parts 2 and 3 have not been read or designed for.
Status: steps 1 to 4 of section 10 are built. Everything else is design only. Code sources and licences are in `CREDITS.md`.

## 1. Principles

- **A device is its key.** The device's public key is its identity, and its Tor address comes from that key.
- **Links are peer to peer.** Once connected, neither side is the server. Each service gets its own channel.
- **Refuse by default.** Unknown devices are rejected unless a pairing code is being shown. Unknown services
  are refused without dropping the link.
- **Files are the truth.** Synced data is ordinary files. Databases are only local copies that can be rebuilt.
- **Reuse first.** Search for suitable code before writing each part, and record it in `CREDITS.md`.
- **Park, don't discard.** Ideas set aside go in section 9 with the reason.
- **Core is MIT.** No GPL or AGPL code. Unmodified MPL-2.0 dependencies are accepted, because MPL covers only its own
  files. The GUI is a separate program. Linux and Android come first, but
  portable choices are preferred where they cost nothing.

## 2. Data model

The syncing described here is built, in `store/` and `filesync/`. `calendars/` and `contacts/` are
in use; the other folders are still a plan.

```
<profile>/
|-- device_key, trusted_devices, tor/     never synced
|-- app_password                          never synced: for calendar and contact programs on this device
|-- sync/index                            never synced: versions, and how far each device has got
`-- self/                                 synced between the user's own devices
    |-- members/<device-id>               name, who introduced it, revoked or not
    |-- config/<service>/                 server settings
    |-- secrets/<account>                 mail credentials
    |-- calendars/<collection>/           events, todos and notes, one .ics file each
    |-- contacts/<collection>/            one .vcf file each (also the LDAP view)
    |-- mail/<account>/                   messages, their state, and the outbox
    |-- .conflicts/                       losing versions, synced like everything else
    `-- .sync/                            not synced: temporary files, recent versions for merging, and shows
                                          that the folder is really there
```

One file per item matches the existing "vdir" convention for calendars and contacts, used by tools such as
vdirsyncer.

### Encryption at rest

Not done yet, but there is one place to add it. The synced folder, its temporary files, old versions and the index are only
touched through the small `disk.FS` interface. `disk.Plain` stores files as they are. The store's tests also pass
on a stand-in that scrambles everything, which checks that no content gets round it. Things to know when adding it:

- File and folder names, and rough sizes, still show unless the new version hides them too.
- Other programs could no longer open the files directly, only through CalDAV and the like.
- `device_key`, `trusted_devices` and `app_password` are outside it. The key would normally be what unlocks the rest, so
  it needs a passphrase or the system's keyring.
- Tor keeps its own files, which cannot go through it.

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

Each device pulls from the others. It asks for records after the last one it saw, using `changes@selfgroup.v1`, and leaves
that open to hear about new changes. It fetches missing content with `content@selfgroup.v1`, up to 32 files at once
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

`ldap/` offers the same contacts, to look up or delete, at `ldap://127.0.0.1:5389/` under `dc=selfgroup`, with an `ou` for each address
book. It uses the same password, and only this device can connect. CardDAV is the better choice where a program has both,
because it can also make changes and work offline.

- Tested with `ldapsearch` and Thunderbird 153: searching the address book, and completing addresses when writing mail.
- Names follow `inetOrgPerson`, plus the ones Thunderbird uses for home addresses and second email addresses.
- Contacts are kept in memory once read, because programs search on every key press.
- glauth/ldap shortened filters such as `a*b` to `a*`, and dropped the connection for text with brackets.
  `third_party/glauth-ldap` has a fix, which should be offered to that project.
- Every search and deletion needs the password. Without it, a program can only see that this is an LDAP server.
- Missing: adding and editing (Thunderbird cannot do either over LDAP), photos, contact groups, a schema for programs that ask for one, and encryption (not needed on one device).

### TLS for local programs

Planned. Traffic stays on the device, but some programs insist on `https`, `ldaps` or `imaps`. Go can make the
certificates; getting them trusted is the harder part, and has been solved before:

- [smallstep/truststore](https://github.com/smallstep/truststore) (Apache-2.0, based on mkcert) adds a certificate to the system's list on
  Linux, macOS and Windows, and to Firefox. It asks for administrator rights, and needs `certutil` for Firefox. It does not
  look for Thunderbird's profiles, so that needs adding.
- A certificate that can sign others is risky if its key is stolen. So limit it to `localhost` and `127.0.0.1`, and
  delete its key after signing, or trust only the one certificate where programs allow that.
- Installing trust must be a separate command that the user chooses to run, with one to undo it. Programs that let the user
  accept a certificate by hand, such as Thunderbird, do not need it.
- On Android, apps ignore certificates added by the user unless they opt in, so this may not help there.

## 3. Mail

- **Stored as received.** Tags such as `[External]` stay in the stored and displayed message.
- **Signing.** The sending device signs with its own key: a version label, `From`, `To`, `Date`, `Subject` and a
  hash of the body. The label stops a mail signature being reused in another protocol.
- **Checking.** Known gateway tags are removed from a temporary copy of the subject. The signer applies
  the same rule before signing, so a subject that really begins with a tag still verifies.
- **Limits.** A gateway that changes the body, for example by adding a footer, breaks the signature. This is
  shown as "changed", not hidden.
- **Master key (optional).** It signs the user's device keys, so contacts see several devices as one person
  and a lost device can be revoked.
- **Accepted trade-off.** Recipients can work out the sending device's Tor address. Strangers are still refused, but
  may be able to tell when it is online.

**IMAP: mox works.** A trial on 2026-12-30 ran mox's IMAP server on two linked devices, with a bridge of about 400 lines
between its local store and our synced files. mox itself was not changed.

- **Synced:** `messages/<hash>.eml`, which never changes, and `state/<id>.json` with the folder, flags and arrival time.
  Separate changes to one message's state are merged.
- **Not synced:** mox's store. It can be deleted and is rebuilt from the synced files. Its record of what has been
  synced is kept in the same database, so both change together.

| Checked | Result |
|---|---|
| Works without a full mox setup | Yes: two small settings files, one account, local address only |
| New mail, flags, moves, copies and deletions, both ways | Yes, typically in about 0.1 s. Message bytes are unchanged |
| Read on one device, starred and moved on the other while apart | All three kept |
| Store deleted and rebuilt | Same mail, mail apps are told to start afresh, other devices see no change |
| Stopped suddenly (10 times) | Nothing lost or doubled, both devices the same |
| Thunderbird 153 | Finds folders, reads, stars, moves, and shows new mail from the other device within 2 s |
| Cost | 42 to 44 MB of memory with 600 messages; starts in under half a second |

Still to solve when building it:

- **Encryption at rest.** mox reads and writes its own files directly, so it cannot use our `disk` layer. Its store holds a
  second, readable copy of all mail. Changing the message files is possible; the database (bbolt) is harder.
- Empty folders, folder renames, subscriptions and which folder is Sent or Trash are not synced yet.
- A move made on one device looks like a delete and a new message to mail apps on the others.
- After a rebuild, messages should be added in order of arrival; the trial used the order of file names.
- Each message is stored twice on disk.
- mox keeps its settings in global variables, so each running profile needs its own process, as now.
- Not tested: large mailboxes (600 messages at most were checked in full), Android, or a slow link.

Each device numbers its messages for IMAP separately, so a mail app should stay connected to the same device. The
`go-imap` server remains the fallback. It would let us use the `disk` layer throughout, but storage, searching and
threading would be ours to write.

**Fetching and sending.** `go-imap` for IMAP accounts, `go-pop3` for POP3, `go-smtp` to send through existing providers.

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
        |----- open "lan@selfgroup.v1" ------------------->|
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
 | Qt GUI         |  | command line   |  | app + ContentProviders     |
 +-------+--------+  +-------+--------+  +-------------+--------------+
         | local socket      | local socket            | gomobile
         +---------+---------+                         |
                   v                                   v
 +---------------------------------------------------------------------+
 | CORE (MIT, Go): daemon on Linux, library on Android                  |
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

## 8. Shortlist: what to reuse

| Need | Best candidate | Plan |
|---|---|---|
| File scanning and safe writes | Go's `os.Root`, fsnotify (BSD) | **Used.** Mutagen (MIT) was considered, but its code is tied to syncing two sides, permissions and symbolic links. |
| Multi-device version tracking | Our own, small | **Built** in `store/`. |
| Merging long text | diff3 (MIT) | **Used.** |
| Calendar and contact serving | go-webdav, go-ical, go-vcard (MIT) | **Used.** tokidoki (MIT) was a guide to the structure; its file storage does not cover syncing or creating calendars. |
| IMAP server | mox (MIT) | **Trial passed**; go-imap (MIT) is the fallback. |
| Trusting local certificates | smallstep/truststore (Apache-2.0) | Use as a library. mkcert (BSD) is the original. |
| LDAP | glauth/ldap (BSD), from GLAuth | **Used**, with a small fix. GLAuth and authentik (both MIT) were checked: their gateways are mostly logins and groups, which are not needed. gldap (MIT) has had no changes since 2024 and leaves filtering to us. |
| QR codes | go-qrcode (MIT) | Old (2020) but small. |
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
5. **(Next)** Mail. The mox trial is done: see section 3. TLS for local programs can be added at any point
6. QR pairing, introductions and revocation
7. Android library, then the Qt GUI

Until step 6, devices are trusted by copying public keys by hand. Tor comes early because LAN links and pairing both
depend on it. It has not been tested on Android, behind a restrictive network, or between separate machines.

## 11. Decisions

| Question | Decision |
|---|---|
| MPL-2.0 dependencies | Accepted, as long as the project's own code stays permissive |
| Project licence | MIT for now; Apache-2.0 is also acceptable |
| Pairing devices from different groups | Optional, with REJECT as the default |
| Separate identities | Profiles: one folder each |
| Master key for adding or revoking devices | Not at first; may be added later |
