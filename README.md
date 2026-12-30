# selfgroup (working name)

Private, peer-to-peer syncing between your own devices, with no central server.

**Early version.** Devices can trust each other, link over Tor, move to the local network when they
share one, and keep a folder of files the same on each. Ordinary programs can use the calendars, todos, notes,
contacts and mail in it. Mail can be fetched from and sent through other accounts, but has not been tried with a real provider yet. Keep backups: this is new code.
See `docs/phase-1-design.md` for the plan, `docs/TODO.md` for known gaps and `docs/CREDITS.md` for the projects this builds on.

## Build

Needs Go, a C compiler and Rust. The first build compiles Tor and takes several minutes.

    git submodule update --init
    make
    make test

## Link two devices

On each device, show its key:

    bin/selfgroup id

On each device, trust the other one, using the key line it showed:

    bin/selfgroup trust 'ssh-ed25519 AAAA...' laptop

Then on both:

    bin/selfgroup run

The first start over Tor can take several minutes, and each link often takes 30 seconds or more. "Not reachable yet" is
normal while the other device is starting; it keeps trying. Look for `ping answered` in the output.

If both devices are on the same local network, they then connect directly as well, shown as `via=lan`. A firewall may
need to allow incoming connections on high ports on at least one of them. Use `run -lan=false` to turn this off.

To try two devices on one machine, give each its own folder with `-profile`:

    bin/selfgroup -profile profiles/a id
    bin/selfgroup -profile profiles/b id

## Synced files

Everything in the profile's `self/` folder is kept the same on all your devices. `run` prints where it is. By default that is
`~/.config/selfgroup/default/self/`.

If two devices change the same file while apart, the latest version wins. The other is saved in `self/.conflicts/`,
which is synced too. Copy back anything you want from it, and delete the rest.

## Calendars, todos, notes and contacts

While `run` is going, programs on the same device can use these through CalDAV and CardDAV. To see the address, user
name and password:

    bin/selfgroup apps

In Thunderbird, choose New Calendar, On the Network, and enter that user name and address. For contacts, choose New
Address Book, Add CardDAV Address Book. Other CalDAV and CardDAV programs should work too, but only Thunderbird has been tried.

Different changes to the same event or contact on two devices are combined. If both changed the same detail, the
latest wins and the other version is saved in `self/.conflicts/`.

Programs that only support LDAP can look up and delete contacts that way, but not add or edit them. In Thunderbird use CardDAV, or
choose New Address Book, Add LDAP Address Book, and enter the host `127.0.0.1`, port 5389, and the base DN and bind DN shown.

Only programs on this device can connect. A second profile running at the same time needs its own addresses, such as
`run -dav 127.0.0.1:5234 -ldap 127.0.0.1:5390`.

### Programs that insist on encryption

Start with `run -tls`. Everything then also listens with TLS on a port 10000 higher: 15143 (IMAP), 15587 (SMTP), 15233
(`https://`) and 15389 (`ldaps://`). In mail programs choose SSL/TLS, not STARTTLS. `bin/selfgroup tls` shows the certificate and how to
make programs trust it. Leave this off if you do not need it: these connections never leave the device.

## Mail

While `run` is going, mail programs on the same device can read and file mail through IMAP, and send through SMTP. `bin/selfgroup apps` shows the
server, user name and password. Choose no encryption: the connection stays on this device. Folders, flags, moves and
deletions are the same on all your devices.

Only Thunderbird has been tried. A second profile needs its own address: `run -imap 127.0.0.1:5144 -smtp 127.0.0.1:5588`.

### Fetching from other accounts

    bin/selfgroup mail add work ann@example.org imap.example.org
    bin/selfgroup mail check work

This asks for the password, then logs in and lists the folders without fetching anything. While `run` is going, all mail in the
inbox is copied, and new mail as it arrives. Add folders with `-folder 'Sent Items=Sent'` (then also `-folder INBOX`). For POP3 add `-pop3`.

- **Nothing changes at the provider.** Mail is not deleted or marked as read there, and what you do with it here is not
  sent back. Some providers do their own thing after POP3 access; check their settings.
- **The account and password are synced** to all your devices and stored unencrypted in `self/`. Every running device fetches;
  a message is still stored once. Use `run -fetch=false` on a device that should not.
- **Many providers need an app password**, made in their settings. Those that only accept their own login page (OAuth), such as
  Outlook.com, do not work yet.
- **Connections go directly** to the provider, not through Tor.
- Only tested with local test servers so far, not with any real provider.

### Sending

Add `-smtp` to an account, and say which addresses it is for. Repeat this for each provider:

    bin/selfgroup mail add -smtp smtp.example.org -address ann@example.org work ann@example.org imap.example.org
    bin/selfgroup mail add -smtp smtp.example.net -address '*@ann.example' own ann

The first also fetches; the second only sends. The sender address (From) of each message decides which account is used. `ann+shop@`,
`ann-shop@` and `ann_shop@` count as `ann@`.

If no account fits, or several do, the message is held. A note in the inbox on all your devices says what to type, and any of
them can answer:

    bin/selfgroup mail outbox
    bin/selfgroup mail send -always ID work    # -always remembers it for this address
    bin/selfgroup mail drop ID

Mail normally leaves from the device it was written on. To let it always leave from one device, such as a desktop at home:

    bin/selfgroup mail via desktop             # for all accounts, or name some; "any" undoes it

`desktop` is a name that `peers` shows. Mail written elsewhere then waits until that device is on and connected.

- **Mail is signed with the device's key.** The signature contains that device's Tor address. Anyone who gets mail from
  two of your addresses can see that both come from the same device. Use `-unsigned` for accounts where that matters.
- `selfgroup mail verify FILE` checks a saved message. Mail programs do not show the result yet.
- Mail that cannot be sent is tried again for 3 days. You are told if it is refused.
- If the program is stopped at just the wrong moment, a message can be sent twice, but it is not lost.

## Files in a profile

| File | Contents |
|---|---|
| `device_key` | This device's private key, unencrypted. Never copy it to another device. |
| `app_password` | The password for mail, calendar and contact programs. Delete it and restart to get a new one. |
| `tls_ca.pem`, `tls_key.pem` | Only after using `-tls`: the certificate for programs to trust, and the private key. Delete both to get new ones |
| `trusted_devices` | One trusted key per line, with a name. Removing a line stops new links from that device; restart to end a current one. |
| `self/` | Your synced files, unencrypted |
| `mailserver/` | The mail server's own copy of your mail, unencrypted. While the program is stopped it can be deleted; it is filled again |
| `sync/` | What has been synced. If you delete `self/` on purpose, delete this too |
| `tor/` | Tor's own state |

## Licence

MIT. Libraries keep their own licences; see `LICENSES/`.
