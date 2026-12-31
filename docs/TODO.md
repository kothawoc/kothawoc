# To do later

Known gaps and ideas that were put off on purpose. The next steps are in `phase-1-design.md`, section 10.

## Encrypting the mail server's copy

mox reads and writes its own files, so it goes around our `disk` layer. If the synced files are encrypted
later, mox's copy of all mail in `mailserver/` would still be readable. Options, from least to most work:

1. Put the profile in an encrypted folder (gocryptfs, fscrypt or LUKS). No changes, also covers Tor's files, but depends on
   the system.
2. Change mox to use a file layer. Estimated from reading the code, not tried: about 300 lines.
   - Message files, 100 to 150 lines: `store.CreateMessageTemp`, `moxio.LinkOrCopy`, `store.MsgReader` and the places that
     remove files.
   - Database, about 150 lines in bbolt: it maps its file into memory. Load and decrypt it into memory instead, and encrypt
     pages in `db.ops.writeAt`. The whole index is then in memory; measure that with a large mailbox.
   - The junk filter has its own files. It is off.
   - These changes would have to be carried along with every mox update. Offer them to the project.
3. Write another `mail.Server` on go-imap's server and our own files. Storage, search and threading would be ours to write.

With 2 or 3 the server could read messages from the synced files, so that each is stored once instead of twice.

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
- Passwords are synced unencrypted. A choice to keep one on a single device could be added.
- If a message is deleted on one device, while another that was off fetches it with a mark set at the provider (such as
  read), it comes back. A change beats a deletion.
- An option to fetch only recent mail, and one to fetch through Tor.
- Moving, reading and deleting are not sent back to the provider.
- Messages over 100 MB are left there, with a warning.
- Deleted mail is recognised by the remembered deletions, so those cannot simply be cleaned up later.

### Sending and signing

- Try it with real providers.
- Show in mail programs whether a signature is good. A header field added on delivery, or a mark, are options.
- Some servers convert 8-bit text on the way, which breaks the signature. Encoding it before signing would avoid that.
- Offer a separate signing key for an account, besides the device key. One key for all links them. Decided on 2026-12-30: both
  are to be possible, the device key comes first. Contacts have to learn each key.
- A master key that signs the device keys, and revoking a lost device.
- If the device that always sends is lost, held mail has to be released by hand (`mail via`, then `mail send`).
- Sending through Tor, or directly between devices that know each other without a provider.
- The list of tags that gateways add is short. Extend it when others turn up.

## Everything else

- Notifications: passing on those of other apps on the phone, which needs a far-reaching Android permission, keeping them for devices that are away, and
  showing them when `personalsync run` has no window.
- Tunnels: only TCP. Nothing limits how many connections a device that is allowed may open.
- Adding and changing contacts over LDAP. Only searching and deleting work.
- A systemd service for `personalsync run`.
- A calendar request (PROPFIND) without a body gets an error. The standard says to answer as if all was asked for. No program
  that does this has turned up yet.
- Deletions are remembered for good, and cannot be undone.
- Records are not signed. The device key is not encrypted.
- Large files start again if a transfer is interrupted.
- Android has only been tried in an emulator (Android 15), with a picture in front of its camera. Not tried: a real phone, direct
  links on the local network, older Android versions, and how much battery it uses.
- On Android, the service could be a process of its own, so that swiping the window away does not interrupt links.
- On Android, nothing warns when the phone's storage is nearly full. Everything is synced to every
  device: a phone may need to leave out large folders.
- Android has no copy of the calendars and contacts in its own apps yet. Programs such as DAVx5 should be able to connect.
- The application has no translations, no installer or menu entry, and has not been tried with a screen reader.
- On a phone, a Qt release has to follow the LGPL: offer Qt's source and let people replace the libraries.
- Notes have not been tried in a real program, and nothing between two separate machines.
- Collect the licences of the Rust libraries before a release.
- Offer our fixes to go-vcard and glauth/ldap.
