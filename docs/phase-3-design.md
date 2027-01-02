# Phase 3 design: the mail gateway, Windows and macOS (draft 1)

Phase 1 connects one person's devices, phase 2 connects people. Phase 3 connects both to ordinary internet mail, and brings the app to Windows and macOS.

Scope: `brief-pt-3-of-3.txt`, changed by what the user said on 2027-01-02. **Nothing here is built yet.** Points marked **(proposal)** were not
decided by the user. Open questions are in section 13.

What the user decided:

- A Kothawoc node is the SMTP gateway itself. No other mail server is needed beside it.
- The gateway has a public key of each recipient, and encrypts mail for them at once.
- For recipients that are always on, a rule can pass SMTP through: after `RCPT TO` the gateway connects to the recipient's node and hands the commands
  on. That node does with the mail what it likes, and can refuse it. If it cannot be reached, the gateway gives the fitting "unavailable" answer.

## 1. Principles

- **The gateway is not one of the user's devices.** It gets nothing of what they sync, and none of their keys.
- **Who keeps the mail says yes.** `250` is only sent once the mail is safely on a disk of whoever is responsible from then on.
- **Refuse during the conversation, never afterwards.** A later bounce goes to whoever was forged as the sender.
- **Nothing readable on the gateway's disk.** That holds for mail, not for the list of addresses it has to know.
- **The sender's server is the best queue.** It already has the mail, and has to try for days. We only keep what we must.
- **The user's node decides what is spam**, not the gateway.

## 2. Parts

```
                              the gateway (public address, port 25)
                   +----------------------------------------------------------+
                   |  checks the connection                                   |
  Internet         |     |                                                    |
  sender --TCP 25->|  MAIL FROM, RCPT TO --> table of addresses               |
                   |                            |                             |
                   |            +---------------+---------------+             |
                   |            | "pass through"                | "keep"      |
                   |            |                               v             |
                   |            |                 spam rules, then encrypted  |
                   |            |                 for the recipient --> disk  |
                   +------------|-------------------------------|-------------+
                                | the same conversation,        | fetched when a
                                | over the link                 | device is there
                                v                               v
                   +----------------------------------------------------------+
                   |  the recipient's node: checks, spam filter, rules        |
                   |     |              |                |                    |
                   |  refuse 5xx    later 4xx     250: folder in the synced   |
                   |                              files --> all own devices   |
                   +----------------------------------------------------------+
```

| Part | What it does | Runs on |
|---|---|---|
| Gateway | Speaks SMTP with the internet, knows who has which address | A machine with a fixed public address |
| Mail node | Judges and keeps the mail of one person | One or more always-on devices of that person |
| Other devices | Get the mail through the normal syncing | Everywhere |

Both are features of the same program, off by default. A machine can be both **(proposal: allowed, with a warning)**, but then a break-in through
port 25 is a break-in on one's own device.

**Pairing.** "Gateway" is a third kind of link, beside own devices and friends. It is made with the same code or QR code, and only allows the
services below. One that says nothing about gateways is refused, as it is for friends.

| Service | Opened by | For |
|---|---|---|
| `mail-in` | gateway | Passing an SMTP conversation through |
| `mail-kept` | node | Fetching kept mail, and confirming it |
| `mail-out` | node | A connection from the gateway's address to a mail server on the internet |
| `mail-dns` | node | DNS questions. Tor itself only answers for addresses, not for the `TXT` and `MX` records that checks need |
| `mail-setup` | node | Handing over the table of addresses and the public keys |

The link is the usual one: Tor, and the direct path where it exists. As the gateway has a public address, a node can also connect to it directly.
That is faster, but shows the gateway's host the node's address, so it is a choice.

## 3. Passing through

```
  Sender                     Gateway                          Recipient's node
    |--- EHLO, STARTTLS ------->|                                     |
    |--- MAIL FROM:<s> -------->| remembers it                        |
    |<-- 250 -------------------|                                     |
    |--- RCPT TO:<anna@..> ---->| table: Anna, pass through           |
    |                           |--- opens "mail-in": address, name,  |
    |                           |    TLS, MAIL FROM, RCPT TO -------->| may refuse here:
    |<-- the same answer -------|<-- 250 / 4xx / 5xx -----------------| address, sender, SPF
    |--- DATA ----------------->|------------------------------------>|
    |--- the message ---------->|---- in pieces, as it comes -------->| DKIM, DMARC, spam, rules
    |                           |                                     | writes it to disk
    |<-- the same answer -------|<-- 250 / 4xx / 5xx -----------------|
```

- **The gateway keeps nothing**, neither on disk nor as a whole in memory. If it crashes, the sender has no `250` and tries again.
- **It speaks SMTP itself on both sides**, rather than copying bytes. Commands are read, checked and written anew, and the message travels in pieces with a
  length. So nobody can smuggle a second message in with odd line ends, and the node always knows if a message is whole.
- **The node learns what a mail server would see:** the sender's address and name, and whether TLS was used. Otherwise SPF and block lists would
  only see the gateway.
- **The node can also hand it on to a mail server of the user's own**, such as Postfix or Dovecot, at an address that only the node reaches. Then
  Kothawoc is only the way in. With `XCLIENT` Postfix gets the sender's real address. **(proposal)**

**Time.** The standard has senders wait 5 minutes for the answer to `RCPT TO`, and 10 minutes after the message (RFC 5321, 4.5.3.2). Some wait less. Links
to the nodes are kept open, so a conversation normally only opens a channel. Limits: 45 s for reaching the node, which leaves time for a new Tor
connection, and 2 minutes for its verdict. To be measured. **(proposal)**

**If something is wrong:**

| Case | Answer to the sender |
|---|---|
| Node not reachable, or too slow | `451 4.4.1` mailbox temporarily unavailable. The sender tries again, generally for 4 to 5 days |
| Link breaks during the message | `451 4.3.0` |
| Node says no | Its own code and text, word for word |
| Unknown address | `550 5.1.1`, by the gateway if it has the list, otherwise by the node |
| Node's disk full | `452 4.3.1` |

Retries are the sender's choice, often after 30 minutes or more. So a short outage can delay mail, and a few senders give up early. Those who do not want
that have two or more mail nodes, tried one after the other, or choose "pass through, otherwise keep".

**If the `250` gets lost** after the node has stored the message, the sender brings it again. The node recognises it by its header, without the
gateway's own line, and does not keep a second one. Fetched mail is handled the same way today.

### One message for several people

After the message, SMTP has one answer for all recipients. If Anna's node says yes and Ben's says no, neither answer is right.

- **Recipients with the same node** are one conversation. The node answers for all of them, and follows each one's rules inside.
- **Recipients elsewhere** get `452 4.5.3`, too many recipients. The sender brings the message again for them. Many servers do so at once, others only at their next
  attempt, so the second person may get it half an hour later. The standard asks for room for 100 recipients, which we then do not always
  give. To be tried with Postfix, Exim, and large providers.
- **"Keep" has no such problem**, as the gateway itself answers for all.

The alternative is to say yes to all if one node does, and to keep the mail encrypted for the others. Then those can no longer refuse. Not the default. **(proposal)**

## 4. Keeping, encrypted

For people without an always-on device, or as the second choice after passing through.

1. The gateway checks SPF, DKIM and DMARC and follows the simple rules the person gave it, as nobody else can while the sender waits.
2. It encrypts the message for the recipient **while it arrives**, so that the readable text is only ever in memory. The results of the checks, the sender and the
   address go inside.
3. Once that is on the disk, it says `250`. From then on the gateway is responsible.
4. The next of the person's devices that connects gets it, decrypts it, checks it once more, puts it into the synced files, and confirms.
5. Only then does the gateway delete it.

**The key.** Each person has one key pair for this. Their devices make it, and share the private part as they share mail passwords. The gateway gets the
public part, signed by a device it knows. The user never sees any of it. A new pair is made every month, and the old private key is deleted once nothing is
left that needs it, so that an old copy of the gateway's disk becomes useless. **(proposal)**

Format: [age](https://github.com/FiloSottile/age), which encrypts in a stream and has keys that also withstand quantum computers since 1.3. Its licence looks like BSD; to be
confirmed before use.

**Limits.** The gateway's disk shows how much mail is waiting for whom, and when it came. A quota for each person; when it is full, or nobody has fetched for
30 days, new mail gets `452`. What was accepted is never thrown away or bounced. **(proposal)**

## 5. What the gateway can see

Internet mail is readable when it arrives. Encrypting at once protects what is stored, not what passes through.

| If somebody breaks into the gateway, they can | They cannot |
|---|---|
| read and change mail that passes from then on | read mail that is waiting, or that came earlier |
| send mail as the domains, from an address that SPF allows | sign it with DKIM, as it does not have the keys |
| see who writes to whom, and when | reach calendars, files, posts or the devices themselves |
| refuse or drop mail | pass as one of the user's devices |

Since SPF alone is enough to pass DMARC, forged mail from the gateway would be believed. Leaving the gateway out of SPF would prevent that, but
makes delivery worse. So: take the gateway out of the DNS if it is lost.

**Blind gateway, perhaps later.** If a gateway serves only one node, it can pass on the whole connection from the first byte, with TLS ending on the
node. Then it can read nothing at all. Without the node it can only say `421`, and several people on one address are not possible, as the recipient is only
known once TLS has begun. It is small to build, and could be a third choice beside "pass through" and "keep". **(proposal)**

**On the machine itself:** the gateway runs as its own user without rights, with access to its own folder only; port 25 is given to it by systemd. It is
offered as a package and a container for servers, without the window.

## 6. Sending

```
  any own device --> outbox (synced, as now) --> the device that sends
                                                      |
        friend? --> straight to their device          | internet address
                                                      v
                                  "mail-out" through the gateway
                                                      |
                                                      v
                                        recipient's server, port 25
```

- **The gateway is only a way out with a good address.** The sending device looks up the recipient's server, and speaks SMTP and TLS with it
  itself, through the gateway. So the gateway cannot read outgoing mail if the other server has TLS, and keeps none.
- **DKIM keys stay on the user's devices.** The sending device signs. Our own signature for friends stays as it is.
- **TLS:** checked with MTA-STS and DANE where the recipient's domain has them, otherwise used if offered, as is usual. Without TLS the gateway can read it.
- **It is one more kind of account**, beside those at providers. The From address decides, as now.
- **The gateway only connects to port 25 of mail servers**, never to private addresses, and limits how much each person sends. Its public port 25 never relays for anybody.
- **Waiting for a device:** a phone that writes a mail and goes away leaves it to an always-on device through the outbox. Without such a device it goes out when one
  is there again. Keeping outgoing mail on the gateway instead would mean that it can read it, so that is left out at first. **(proposal)**

## 7. Queues

| Queue | Where | Who can read it | Until |
|---|---|---|---|
| Incoming, passed through | The sender's server | – | They give up, generally after 4 to 5 days |
| Incoming, kept | The gateway's disk | Only the recipient | Fetched and confirmed |
| Outgoing | The synced outbox (exists) | The user's devices | Sent, or given up after 3 days as now **(proposal: 5)** |

For outgoing mail to be a good citizen, the existing queue needs more:

- **Waiting times that grow**, as now, but with some chance in them, so that not everything is tried again at the same moment.
- **By destination:** if one server is away, everything for it waits together. At most a few connections to one server, and several messages in one connection.
- **Each recipient by itself**, as now, with a word to the user after an hour and a report at the end.
- **Mail servers in the order of `MX`**, the next one on temporary failures only.
- **Only one device sends**, by the `.route` file, as now.

Reports about mail that could not be delivered are made on the user's own device. The gateway itself never writes mail.

## 8. Several domains

One gateway can serve several domains and people. The DNS name and the certificate of the gateway are its own, for instance `mx.example.net`, and the `MX` of every domain
points there. One public address is enough.

**Who may use what:**

1. The gateway's owner allows a person a domain, or single addresses in it, with a quota.
2. A domain only works once its DNS names the gateway and the person, in a `TXT` record `_kothawoc.example.org`. So nobody can claim a domain that is not theirs.
3. The person decides what happens with their addresses. That table is in their synced files, and their devices hand it to each of their gateways.

**Finding the recipient**, the best fit first. It is the same rule as for choosing the account when sending:

| Order | Example | Goes to |
|---|---|---|
| 1 | `anna@example.org` | That address |
| 2 | `anna+shop@example.org` | `anna`, and rules can use `shop` |
| 3 | `*@example.org` | Whoever has the rest of the domain |
| 4 | none | `550 5.1.1` |

- Subdomains are domains of their own. Capitals do not matter.
- `postmaster@` has to work for every domain. It and `abuse@` go to the person with the domain, or else to the gateway's owner.
- Two people can share a domain: `anna@` with Anna's node, `ben@` with Ben's.

An example of a person's table:

```
anna@example.org      pass through, otherwise keep    folder Inbox
*@work.example        pass through                    folder Work
shop@example.org      keep                            folder Shopping
old@example.org       refuse "this address is closed"
```

**Sketch of the two decisions:**

```go
// Incoming: whose is an address, and what happens there?
func (t Table) Find(rcpt string) (Entry, error) {
	e, ok := t.best(rcpt) // exact, then without "+shop", then "*@domain"
	if !ok {
		return Entry{}, &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "No such address here"}
	}
	return e, nil
}

// Outgoing: each recipient by itself.
func (r Router) Way(from, to string) Way {
	if p, ok := r.people.ByAddress(to); ok && p.Trusted() && r.rule(p) != send.Never {
		return Friend{p} // over the link. If not there in time, as below, unless the rule is "only"
	}
	a, ok := r.accounts.Choose(from)
	switch {
	case !ok:
		return Ask{} // hold it, and ask the user
	case a.Gateway != "":
		return Out{a.Gateway} // straight to the recipient's server, from there
	default:
		return Provider{a}
	}
}
```

## 9. Checks, spam and rules

| When | Check | Where |
|---|---|---|
| Connection | Number and speed of connections, block lists (DNSBL, as a choice), name of the address | Gateway |
| `RCPT TO` | Address exists, sender blocked, SPF | Node, or gateway when keeping |
| Message | DKIM, DMARC, size, spam filter, the person's rules | Node, or gateway when keeping |
| After fetching kept mail | Spam filter and rules once more, as only the devices have learned from the user | Device |

- **SPF, DKIM and DMARC:** mox's packages (MIT), part of which we already have. If the domain's DMARC policy says refuse, the mail is refused.
  Mailing lists break this at times, so known lists can be excepted.
- **Spam filter:** the learning one from mox. It learns from what the user moves into and out of the spam folder, on any device. What it has learned is made again on each
  device from the mail itself, so it does not have to be synced.
- **Others plug in** through a small interface: message and facts in, points and reasons out. Rspamd (Apache-2.0) can be used this way, if the user runs one.
  It needs a service of its own, so it is not the default.
- **Friends first:** mail signed by a contact's device skips the spam filter.
- **Rules** are a list, and the first that fits counts. They look at the address, the domain, the sender, words in the subject, size, the results of the checks and the spam
  points. They can choose a folder, set a tag, refuse, ask to come back later (greylisting), or only let contacts in.

**What is stored**, where this differs from the brief:

- The mail as received, with the results in an `Authentication-Results` line. Such lines from outside that claim to be ours are removed.
- Tags like `[External]` stay, as decided in phase 1. They are only ignored while checking signatures.
- **The gateway does not sign incoming mail.** Our signature says "this person wrote it", which would make a stranger look vouched for.

## 10. DNS

For the domain `example.org` and the gateway `mx.example.net`, with the address 192.0.2.10:

| Record | Value | For |
|---|---|---|
| `mx.example.net` A, AAAA | `192.0.2.10` | The gateway |
| `192.0.2.10` PTR | `mx.example.net` | Set at the provider of the address. Without it many servers refuse our mail. The brief leaves it out |
| `example.org` MX | `10 mx.example.net` | Incoming mail. A second gateway gets `20` |
| `example.org` TXT | `v=spf1 mx -all` | Who may send |
| `<selector>._domainkey.example.org` TXT | `v=DKIM1; k=rsa; p=…` | The public key. RSA with 2048 bits, as many servers still do not know Ed25519; that can be a second one |
| `_dmarc.example.org` TXT | `v=DMARC1; p=none; rua=mailto:…` | Begin with `none`, later `quarantine` or `reject` |
| `_kothawoc.example.org` TXT | the gateway and the person | See section 8 |
| `_mta-sts`, `_smtp._tls` TXT | as a choice | Encryption that cannot be stripped, and reports. MTA-STS also needs a small web page |
| `_25._tcp.mx.example.net` TLSA | as a choice | The same with DANE. Needs DNSSEC |

What the server does with the sender's records:

1. **SPF:** is the address that connects allowed to send for the domain in `MAIL FROM`? If that is empty, for the name in `EHLO`.
2. **DKIM:** is there a valid signature, and of which domain?
3. **DMARC:** did at least one of the two pass **and** belong to the domain in the visible `From`? If not, the policy of that domain counts.

The app shows the records to copy, and checks them from outside. Setting them through the DNS provider's interface is left out. Certificates come from Let's Encrypt, which needs
port 80 or 443 on the gateway, or a certificate that the user brings.

## 11. What to reuse

| For | Use | Note |
|---|---|---|
| SMTP server | go-smtp (MIT) | **Already used.** It asks our code at `MAIL`, `RCPT` and `DATA`, and passes our answer on, as needed for passing through |
| SPF, DKIM, DMARC, block lists, spam filter, DANE, MTA-STS | mox (MIT) | `spf`, `dkim`, `junk` and `mtasts` are already in `third_party/mox`; `dmarc`, `dnsbl`, `iprev`, `dane` and `smtpclient` would be added |
| Encryption of kept mail | age | New. Licence to be confirmed |
| Outbox, choosing an account, mail to friends, checking signatures | Our own | Exist |
| Links, rights, pairing | Our own | A third kind of link is new |

All of mox as a separate program was considered: it has nearly everything here, except for passing through, encrypting at once, and a gateway that
cannot read what it stores. Those are the point, so its parts are used instead.

## 12. The rest of phase 3

**Windows and macOS.** See `ports.md` for what was found, the steps, and how to give it out. **Not to be started before the user says so.**

- **The core is a library already:** `gui/core` is built as a C library that the Qt window loads on Linux and Android. On Windows it becomes a `.dll`, on macOS a
  `.dylib` inside the app, built for both kinds of processor and joined. The window stays the same code.
- **What is tied to a system** is behind Go's file names (`_linux.go`, `_windows.go`), so that the core has no idea of it.
- Windows: an installer, Scoop or winget. macOS: a disk image, and a Homebrew tap of our own. Direct downloads with a warning about signing.
- Windows first, then macOS.
- The gateway only has to run on Linux. **(proposal)**

**Licences.** The brief speaks of a window under the GPL. Qt is used under the LGPL with shared libraries, so the window can stay under the MIT licence, as decided in phase 1.

**Build order of the gateway:**

| Step | What | Done when |
|---|---|---|
| 1 | The third kind of link: pairing with a gateway, and its rights | A gateway is refused every other service, tested one by one |
| 2 | Passing through, for one person and one domain | Postfix and mox bring mail in; refusals arrive word for word; the node is stopped at every point, and nothing is lost or doubled |
| 3 | SPF, DKIM, DMARC, spam filter and rules on the node | Mail from good, forged and broken senders ends up where it should |
| 4 | Keeping, encrypted | No readable text on the disk, also after sudden stops |
| 5 | Sending through the gateway, with DKIM and the better queue | Postfix and mox accept it, with SPF, DKIM and DMARC passed |
| 6 | Several domains and people, and the `TXT` proof | Nobody can claim or send as another's domain |
| 7 | Pages in the app, check of the DNS, packages for servers, a guide | Set up from nothing by following the guide |

Steps 1 to 6 can be tested on one computer, with made-up domains, a DNS server of our own and containers as "the internet". What cannot be tested that way:
whether Gmail, Outlook.com and others accept our mail, and how soon they try again. That needs a real domain and address.

## 13. Open questions

1. **Node away:** is "unavailable" right as the default for passing through, and keeping the mail instead a choice for each address?
2. **Several recipients on different nodes:** is it fine that the sender has to bring the mail again for the second one (section 3)?
3. **Other people:** should one gateway serve friends as well from the start, or first only its owner with several domains?
4. **Outgoing mail** waits on the user's own devices, and not on the gateway. Is that enough?
5. **Handing on to an existing mail server**, such as Postfix: wanted early, as a way to try it beside the one that runs now?
6. **The blind gateway** (section 5): wanted?
