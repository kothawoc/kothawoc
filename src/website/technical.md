# How it works

This page is for those who want to know what happens inside, and whom they have to trust.

## Devices and keys

Each device makes its own key (Ed25519) at the first start. The key is the device's identity, and its address too: a Tor onion address is made from it. So
there is nothing to register, and whoever connects to that address knows that the right device answers.

Pairing exchanges these keys with a code that works once, for five minutes. Devices that you paired are equal, and tell each other about new and removed ones. There is no main
device and no account.

<figure>
<svg viewBox="0 0 720 250" role="img" aria-label="Your laptop, phone and home computer are all linked with each other. Programs such as Thunderbird connect to the laptop from inside it. A friend's device is linked with yours and gets only what you share.">
<g class="line"><path d="M150 95 L300 50 M150 105 L285 185 M345 75 V170"/><path class="dashed" d="M395 50 L545 112"/></g>
<rect class="area" x="10" y="10" width="420" height="230" rx="14"/>
<g class="box"><rect x="40" y="70" width="110" height="60" rx="8"/><rect x="295" y="25" width="100" height="50" rx="8"/><rect x="280" y="170" width="130" height="50" rx="8"/><rect x="545" y="85" width="150" height="60" rx="8"/></g>
<g class="name"><text x="95" y="96">Laptop</text><text x="95" y="115" class="small">with Thunderbird</text><text x="345" y="55">Phone</text><text x="345" y="200">Home computer</text><text x="620" y="111">A friend</text><text x="620" y="130" class="small">gets what you share</text></g>
<text class="small" x="26" y="230">Your devices: each has everything</text>
</svg>
</figure>

## Links

Two devices are connected by SSH, each checking the key of the other. All that they do for each other is a named service inside that one
connection: syncing, notifications, the clipboard, and so on. A service that is not allowed is refused, and a stranger's key gets nowhere at all.

The connection goes through Tor at first, which works behind any router and does not tell anyone where you are. Over it, the devices tell each other their
addresses in the local network. If they can reach each other there, they move to a direct connection, with the same keys.

For screen sharing only, and only if both sides have switched it on, a direct path through the internet can be tried (WebRTC, with STUN and TURN servers). The devices, and those
servers, then learn your internet address.

## Syncing

Everything is a file: an event, a contact, a message. Each has a record that counts the changes by each device. From that, two devices see whether one version follows the other, or both were changed
while apart. They do not rely on clocks for this, and every device comes to the same result, whatever the order.

- Events and contacts that were changed on two devices are merged, detail by detail.
- If both changed the same thing, the later one wins, and the other is kept in `.conflicts`.
- If one device deleted a file and another changed it, the change stays.
- Deleted files can be brought back for 30 days.

## Other programs

Programs reach your data through small servers in the application: IMAP and SMTP, CalDAV and CardDAV, LDAP, NNTP, and the sides of Matrix and XMPP that programs see. They only listen on the
device itself, and need a password. None of them can be reached from the network.

## People and groups

A person is a card in your address book with the keys of their devices, signed by a key that stands for the person. Devices that you choose hold that key, so you stay the same
person when you lose one of them, and can take the lost one off your card.

Friends are linked only if both of them want that. It gives no access to anything by itself: each calendar or address book is shared one by one.

Posts are signed by whoever wrote them, and passed from friend to friend, much like in Usenet. Nobody on the way can change one. Private groups only pass between their members. In
public groups, each post shows which devices it came through, so others can see who is connected with whom.

## What is stored, and how

| What | How |
|---|---|
| Between devices | Always encrypted, by SSH, and by Tor below that |
| Keys and passwords on a device | Encrypted with a key from the system's wallet or key store (XChaCha20-Poly1305) |
| All files on a device, if you choose | Encrypted, names too (ChaCha20-Poly1305). The index of the mail server uses AES-XTS |
| If the wallet is lost | A recovery code opens it. Without either, nobody can |

On Android, the system encrypts the storage of apps, and keys are in its key store.

## What it does not protect against

- **A device that is taken over.** Programs that run as you can read what you can. All your devices have everything, so the weakest one counts.
- **A device that you lost** keeps what it already has. Removing it stops anything new. Encrypt it beforehand.
- **Friends** can keep what you shared with them.
- **Your mail provider** still sees the mail that goes through it. Only mail between connected friends goes straight from device to device.
- **Traffic.** Somebody who watches your line can see that you use Tor, but not for what.

The code has not been examined by independent experts.

## Built on the work of others

It is written in [Go](https://go.dev), with a window in [Qt](https://www.qt.io). Tor is there through [Arti](https://gitlab.torproject.org/tpo/core/arti), its own new implementation, and
[go-arti](https://github.com/bounce-chat/go-arti). The mail server inside is [mox](https://github.com/mjl-/mox). Much of the mail and calendars is the work of
[emersion](https://github.com/emersion), and direct connections are that of [Pion](https://github.com/pion/webrtc).

The idea, the decisions and the trials on real devices are by [kothawoc](https://github.com/kothawoc). The code that joins all of it, the window and these pages
were written by [Claude](https://claude.com/product/claude-code), an AI model by [Anthropic](https://www.anthropic.com).

[Everything that is in it, or helped to make it](credits.html)
