# To do later

Known gaps and ideas that were put off on purpose. The next steps are in `phase-1-design.md`, section 10.

## Encryption

- The mail index is kept in memory as a whole. Measured with a few thousand messages; try it with 100,000.
- Show encrypted files as an ordinary folder with FUSE. WebDAV needs a file manager or program that knows it.
- If the key store and recovery code are both lost, the application only says that it is locked. It could offer to start afresh
  with a new identity.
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
- LDAP: renaming a contact's entry (its `uid`), making address books, photos, and fields that LDAP has no name for here.
- A calendar request (PROPFIND) without a body gets an error. The standard says to answer as if all was asked for. No program
  that does this has turned up yet.
- Deletions are remembered for good, and cannot be undone.
- Records are not signed.
- Leaving out files: showing which files exist elsewhere, and fetching a single one on request.
- Large files start again if a transfer is interrupted.
- Android has only been tried in an emulator (Android 15), with a picture in front of its camera. Not tried: a real phone, direct
  links on the local network, older Android versions, and how much battery it uses.
- On Android, the service could be a process of its own, so that swiping the window away does not interrupt links.
- On Android, nothing warns when the phone's storage is nearly full.
- Android's own calendar and contacts: todos and notes have no place there. New contacts go to one address book ("personal", if there is one).
  Contact groups, relations and phonetic names are not shown. An answer to an invitation is saved but not sent. Alarms after the start of an event are not shown.
  An event with an unknown time zone is left out, with a line in the log. Contacts already on the phone, in other accounts, are not taken over.
- The Calendar app in Android's bare emulator crashes on any event that does not repeat (it reads a missing rule as text). Etar works.
- The application has no translations, no packages for distributions, and has not been tried with a screen reader.
- On a phone, a Qt release has to follow the LGPL: offer Qt's source and let people replace the libraries.
- Notes have not been tried in a real program, and nothing between two separate machines.
- Collect the licences of the Rust libraries before a release.
- Offer our fixes to go-vcard and glauth/ldap.
