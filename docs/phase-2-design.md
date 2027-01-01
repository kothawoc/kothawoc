# Phase 2 design: people, groups and sharing (draft 2)

Phase 1 connects one person's own devices. Phase 2 connects people: they talk, post in groups, and share calendars and address books.

Scope: `brief-pt-2-of-3.txt`, changed by what the user decided on 2026-12-31. Part 3 has not been read. **Nothing here is built yet.**
Points marked **(proposal)** were not decided by the user. Smaller points still to settle are in section 13.

## 1. Principles

Those of phase 1 still hold. New ones:

- **A contact is a person, not a device.** People have several devices, and replace them.
- **Friends are not own devices.** A friend's device gets nothing but what is listed for friends. See section 4.
- **Nothing is shared by default.**
- **Few keys, and none to look after.** The user sees people and devices, never keys. See section 2.
- **Private means private.** What is private is only ever on devices of the people in it.
- **People moderate themselves.** Everyone is a friend, or a friend of a friend. There is no central authority.
- **Normal programs can take part**, through NNTP, CardDAV, CalDAV and IMAP on the device itself.

## 2. Identity

There are two kinds of key, and no more:

| Key | Where | For |
|---|---|---|
| Device key (exists) | On that device only | Links, the Tor address, signing posts and mail |
| Identity key (new) | On the devices the user picks | Saying which devices belong to this person |

- The user sees one tick for each device: **"This device can add and remove my devices"**. That is the identity key.
- The key is kept in the system's key store, or on the disk if there is none, as the vault does now. It is not in the synced files.
  It moves between two own devices over their link, when the user ticks the box.
- The app offers a printed backup, a QR code with the same as text. Without it, losing all devices with the key means starting
  again as a new person.
- It is made when the first device is set up. A device that joins takes over the identity of its group. If both already have one, that is the
  merging of groups from phase 1, with the same big **REJECT**.
- The "master key" in `vault.json` is something else: it only encrypts the data on one device. It is called the vault key from now on.

**Naming a person.** The person's ID is the identity's public key, written in the same 56 small letters and digits as a Tor address. It is
not a Tor address, so the app never shows it with `.onion`. People see names.

**Statements.** The identity key signs a statement for each device: "this device is mine", or "no longer". `group/` already does this with device
keys; the newest counts, and a removal wins a tie. Once there is an identity, only statements signed by it count.

- Without the key at hand, a device that joins has to wait until a device with the key is online. The app says so.
- A lost device can only be removed from a device that has the key. That is the reason to tick two, or to print the backup.
- **(proposal)** Statements are SSH certificates, which `x/crypto/ssh` supports. A friend's device can then accept your new phone
  at the first try, because it shows a certificate by someone it knows. To be tried first; otherwise the format of `group/` is kept.

**If the identity key is stolen**, the thief is that person until friends remove the contact. Nothing can repair that without a central authority.

## 3. Address book and the "me" card

There is a card for the user in the address book, marked **Me**. It is an ordinary contact, `contacts/personal/me.vcf`, so other programs see it too.

```
BEGIN:VCARD
VERSION:4.0
UID:...
FN:Anna
X-PERSONALSYNC-ID:<the person's ID>
KEY;PREF=1;X-NAME=Server:<device key, with the statement about it>
KEY;PREF=2;X-NAME=Laptop:<device key, with the statement about it>
END:VCARD
```

- **The app looks after the keys.** They are worked out from the statements. If another program changes or removes them, they are put back.
  Name, picture, numbers and so on are the user's to edit anywhere.
- **`PREF` is the order in which others should try the devices**, from vCard itself. An always-on server goes first. Whoever has the card can choose
  another order for themselves.
- **What others get** is a copy with only the chosen details. By default that is the name, the ID and the devices **(proposal)**.
- A friend's card is updated over the link when their name or devices change. What the user wrote on it, such as a nickname, stays.
- Keys on a card only count with a valid statement by that person's ID. A program that edits contacts can therefore not add a device to a friend.

**Trust is not in the vCard.** The app shows the tick **"Connect directly"** on the contact, but stores it in
`self/people/<id>.json`, together with what is shared with that person. Any program with the address book's password can edit cards, and none of
them should be able to let somebody in.

## 4. Trust

| State | Meaning |
|---|---|
| Unknown | Posts from them may be seen in groups. Connections are refused |
| Known | They have a card in the address book. Connections are refused |
| Trusted | Both have the other's card, and both ticked "Connect directly". Devices link |

One tick alone does nothing but show "waiting for Anna".

**Getting there:**

- **Out of band:** one shows a QR code or text, as when pairing devices, and the other reads it. Both confirm. The secret in it lets the other in
  once, so both cards are exchanged in one go. A card sent by mail works too, but then each has to add the other.
- **In band:** "Ask to connect" on a post or on a card in a group. The request holds the asker's card and a short text, is signed, and is encrypted for the
  device that wrote the post. It goes back the way the post came, from friend to friend. They only see that a request passes.
  Requests expire, are limited for each friend, and never open a connection by themselves **(proposal)**.

```
  Anna                       Ben                        Carl
   |<======= linked =========>|<======= linked =========>|
   |                          |<------ post by Carl -----|
   |<----- post by Carl ------|                          |
   | checks Carl's signature  |                          |
   |                          |                          |
   | "Ask to connect": adds   |                          |
   | Carl, ticks the box      |                          |
   |---- sealed request ----->|---- passes it on ------->|
   |                          |                          | "Anna wants to connect"
   |                          |                          | Carl adds her, ticks the box
   |<--------------- connects over Tor ------------------|
   |---- proves: a device of Anna ---------------------->|
   |<--- proves: a device of Carl -----------------------|
   |<================ linked directly ==================>|
```

**What trust allows.** At the moment every trusted device may use every service, which was right for own devices. **So the first step of phase 2 is
to split this**, before any friend can connect:

| Service | Own devices | Friends |
|---|---|---|
| Syncing of `self/`, records and content | yes | **never** |
| Clipboard, remote control, calls, phone notifications, commands, sound, tunnels | as in phase 1 | **never**, unless added one by one later |
| Cards, conversations, direct mail | yes | yes |
| Groups | yes | public ones, and private ones both are in |
| Calendars and address books | yes | those shared with that person |
| Arranging a LAN link | yes | yes **(proposal)** |

- Each service says for whom it is. One that says nothing is for own devices only.
- A friend's device that asks for anything else gets the same answer as for an unknown service.
- Taking the tick away closes the links at once.

**Links between people.** Two people need one lasting link, not one between all of their devices. A device that comes online asks each of the other's
devices once for what is waiting, in the order of `PREF`, and keeps the first link that works. Own devices then pass things on to each other. A phone
can leave links to friends to an always-on device **(proposal)**.

## 5. Groups

Based on ideas of kothawoc, and on netnews: a group is a newsgroup, a post is an article (RFC 5536), and managing is done with control messages (RFC 5537).

**Names.** `<owner's ID>.<name>`, such as `abc...xyz.holidays`. So nobody can take another's name, and the owner of a group is known from its name. The app shows
"Holidays, by Anna".

**The owner can do anything in their group**, including deleting posts of others. All the owner's devices can, as they are certified.

| Setting | Values | Default **(proposal)** |
|---|---|---|
| Kind, fixed when made | public, private | asked |
| Who can post | everyone, replies only, named people, only the owner | everyone |
| Largest post | bytes | 256 kB |
| How long posts are kept | days, or for good | 1 year |
| Members (private only) | people | |
| Name to show, description | text | |

A group for friends only is a private group with those friends as members. When making one, "add all my friends" fills in the list. Friends who are
added later are not put in by themselves **(proposal)**.

The kind is fixed, because making a private group public would expose what was said in it.

**Control messages** are signed posts with a `Control` field:

| Message | Who | Does |
|---|---|---|
| `newgroup` | Owner | Makes a group, or changes its settings. The newest counts |
| `rmgroup` | Owner | Removes the group and all its posts |
| `cancel <message-id>` | Author, or owner of the group | Deletes a post |

- **Author** means the same person, not the same device: what was posted from the phone can be deleted from the desktop.
- Devices check the signature, the statement about the device, and that this person is the author or owner. Otherwise it is ignored.
- Deletions are remembered, so that a post does not come back from a device that was away, or arrive after its own deletion.
- A delete also removes copies that somebody keeps for longer. It cannot force a changed program, or undo a copy. The app says so.
- Letting others help with a group is left for later. The settings leave room for it.

**Each device picks which groups it carries**, and its own limits: post size, total space, and how long. A device may keep posts for longer than the
owner set. A phone can carry less than the server at home.

**Browsing.** Any device can list the groups on devices it is linked to, and read in them without carrying them: posts are then fetched as they are
opened. Friends see public groups, and private ones that both are in. A group can be left out of the list, for who does not want to show that they read it
**(proposal)**.

## 6. Posts

```
Path: <Ben's laptop>!<Ben's server>!<Anna's phone>!.POSTED
From: Anna <abc...xyz@personalsync.invalid>
Newsgroups: abc...xyz.holidays
Subject: Where to go?
Date: Thu, 31 Dec 2026 12:00:00 +0000
Message-ID: <random@abc...xyz>
References: <the posts this answers>
Content-Type: text/plain; charset=utf-8
X-Personalsync-Device: <statement: this device is Anna's>
X-Personalsync-Signature: <by the device key>
```

- **Signing** uses what mail has now, with more fields: `Newsgroups`, `Message-ID`, `References`, `Control`, `Expires` and the statement. Fields that change on the way,
  such as `Path`, are not signed.
- The statement travels with the post, so anybody can check that it is Anna's without having her card.
- **No extra key for posts.** The device key signs, to keep the number of keys down. The cost: readers can work out the Tor address of the
  device that posted, and may see when it is online. They are refused if they try to connect. Tor has a way to hide this from strangers (client
  authorization), which would not trouble the user; whether go-arti can do it has to be found out.
- `.invalid` is reserved for addresses that never work, so answering one by mail by mistake reaches nobody.

**`Path`** is that of ordinary netnews (RFC 5536 and 5537): each device that passes a post on puts its ID in front, so everyone can see which devices it went
through. A post is not offered to a device that is in its `Path` already.

- The device that hands over a post is known for certain from the link. The receiver checks that it is the first one in `Path`, and otherwise adds the
  `.MISMATCH` mark that the standard has for this. So a dishonest device can invent what came before it, but cannot leave itself out unnoticed.
- The author's signature does not depend on this.
- The cost: readers of a public group see who is connected to whom, and the Tor addresses of the devices that passed a post on. In private groups only members do.
  The app says so when a device is set to carry a public group.

**Accepting a post.** A device drops it unless all of these hold: the signature and statement are valid; the device was not removed; the author may post
there; it is not too large, not from the future, not too old, not deleted, and not here already. The Message-ID counts together with the author, so
nobody can block or replace another's post by using its ID.

**First plain text.** Then Markdown, shown with formatting in the app and as it is in other programs. Remote pictures are not loaded, as that would
tell others who reads. An editor with buttons later.
Writing is graphical (`gui/qml/Editor.qml`): people see the formatted text, and never the signs. `gui/rich.cpp` changes the formats and gives the text as Markdown, with signs that people typed themselves marked as text. A test compares the look of each letter in random texts with what `markdown/` makes of them. As built, `markdown/` turns the text into a few harmless tags for Qt. HTML in a post stays text, a picture becomes a link, and before any link is opened the app shows
the real address. Posts stay `text/plain`, so newsreaders show the marks as written. Conversations do the same. Texts over 20 kB are shown without formatting.

**Files** (`post/file.go`, `app/attach.go`). Pictures, videos and others are parts of the post (`multipart/mixed`, base64), so newsreaders show and save them too. A post is at
most 32 MB, or less if the owner of the group says so. A file that does not fit goes in posts of its own, in several parts if it is larger than one: they answer the post they
belong to, their subject is `name (2/5)`, as in groups for binaries, and `PersonalSync-Part: 2/5 <size> <SHA-256>` says the same for the app. That shows them as one file with the
first post, checks the sum, and neither counts nor lists them as answers. Deleting the post deletes them. Photos are made smaller (2560 points), which also leaves out the place;
in MP4 and MOV files the fields with the place are blanked. The window only gets pictures that the core has made again. Conversations work the same.

## 7. Passing on

- Posts pass between linked devices that both carry the group. Each device numbers what arrives; another asks for "everything in these groups after number n" and
  leaves that open, as the syncing of files does now. So they arrive at once, and a device that was away catches up.
- Own devices do the same with each other.
- **Public groups** go on to every friend who carries them, so to friends of friends, and so on. Only over links that exist. No device connects to a stranger.
- **Private groups** pass between members only. The device checks before sending *and* when receiving that the other person is a member. Others do not see that
  the group exists.
  - Members need not all be connected to each other, because every member passes on all posts to other members.
  - But each needs a link to at least one other. The app warns a member who has none.
  - Whoever is removed gets nothing new, but keeps what they have.
- If a friend carries no group that connects two people, posts do not get through. Asking friends to fetch a group on demand, as kothawoc planned, is for later.

**Ignoring** a person hides their posts for you, in the app and in newsreaders on your devices. It is private, synced between your own devices, and does not stop
your device passing their posts on.

**Tracing.** The signature names the device and person that wrote a post, and `Path` the devices it came through.

## 8. Conversations

A conversation between two people is a private group with exactly these two as members, so it needs nothing new. Neither owns the other's posts: each can
delete only their own.

- Its name follows from both IDs, so both make the same one, even if they start at the same time.
- Messages go to whichever device of the other can be reached, and that one passes them to the rest. 
- If none can be reached, the message waits. As it is synced between the sender's own devices, any of them can deliver it.
- **One always-on device between the two is enough.** Messages to and from its owner meet there: the other person's devices fetch what waits, and leave
  their own, whenever they come online.
- Shown for each message: waiting, or arrived at a device. Whether it was read is not told **(proposal)**.
- Several people: a private group.
- In a newsreader it is a slow chat: the other side has a message at once, but most newsreaders only look every few minutes.

**Direct mail.** Mail to a trusted friend goes straight to them, without a provider, also if it is written to their normal address. It is signed, and lands in
their inbox.

| Rule for a person | Does |
|---|---|
| Direct if possible (default) | Goes to any of their devices. If none is reached within 10 minutes, it goes through the provider **(proposal)** |
| Only direct | Waits until one is reached, and never goes through a provider |
| Never direct | Always through the provider, for example for who reads mail elsewhere |

- With several recipients, friends get theirs directly and the provider gets the others. `To` and `Cc` stay as they were written.
- **Whose address is it?** A friend's card could claim the address of someone else, and so receive their mail. So an address only counts for this once the user has
  written or confirmed it for that contact, and not if two contacts have it.
- If it is not certain whether mail arrived directly, it is sent again with the same Message-ID, and the receiver keeps one.
- The app shows which way a message went.

As built:

- Any of the user's own devices that has a link to the friend brings the mail. The provider part is still sent by one device only.
- A friend's device only takes mail that is signed by one of the sender's devices, and whose `From` address is theirs in the receiver's address book and nobody else's.
  Otherwise a friend could write in the name of anybody. If it is not taken, the mail goes through the provider at once, or the user is asked if it may only go directly.
- Addresses that came with a friend's card, from mail, or from somebody who may change a shared address book have to be ticked in the app before they count.
- One and the same signature is one and the same message. So a copy from the provider is left out if the direct one is here, and the reverse.
- It works without any mail account, as long as all recipients are friends. Up to 30 MB; larger mail goes through the provider.
- Friends can leave 500 MB or 2000 messages a day.

**Learning keys from mail.** Signed mail also says whose device signed it, covered by the signature. The app shows people who are known in this way under "Known from
mail". Adding them makes them a contact, or fills in the contact with that address, and connects nobody. If the address belongs to somebody else in the address book, or
different people have signed with it, the app warns and replaces nothing. Junk teaches nothing. Both saying who one is and remembering others can be switched off.

## 9. Sharing calendars and address books

Each calendar and address book has, for each person:

| Level | Calendar | Address book |
|---|---|---|
| Nothing (default) | | |
| Free/busy | Only when, not what | - |
| Read only | All of it | All of it |
| Full | Can also change it | Can also change it |

- A single contact can be sent as a card. That is a copy, and is not updated.
- The other sees it beside their own, "Holidays (Anna)", in the app, on the phone and through CalDAV and CardDAV.
- Changes by others go to a device of the owner, which checks the level and passes them on to everyone. So records need no signatures, and it works with the
  merging from phase 1. If no device of the owner can be reached, changes wait.
- **Free/busy** is a separate calendar made by the owner's device. It has only times: no titles, places, people or notes, and other IDs, so nothing else can leak by mistake.
- **To stop sharing** ends updates. The other keeps what they have, marked as no longer shared. The app says this before sharing, and when stopping.
- Folders of files are left out, as syncing files is not a primary activity. Attachments in conversations come first.

As built:

- What is shared with whom is in `self/people/<id>/shares.json`. At the friend's, each collection is a folder such as `self/calendars/shared-<hash>`, with a small file `shared`
  that says whose it is and how it may be used. So programs, the phone and all of the friend's devices have it without more ado. Read-only ones are read only for programs too.
- Files from the owner have a version that counts by the owner's time, so a friend's devices that fetch the same agree on it. Anything else in such a folder is a change that the
  owner does not have yet. It waits, also when nobody is connected, and is merged as in phase 1. What the owner does not allow is taken back.
- Free/busy covers 7 days back and 100 ahead. Events that touch are one. Repeating events are written out, in UTC, so not even the time zone shows.
- Friends who can change an address book cannot change which person and devices a card is about. Cards in a shared address book do not make anybody known to the friend.
- If the friend deletes the calendar on their side, it is only hidden there. Deletions wait 5 seconds, to tell this apart from deleting single entries.
- Taking away "Connect directly" ends all sharing with that person, both ways, and it does not start again by itself.
- `rrule-go` (MIT), which go-ical uses already, works out repeating events.

## 10. For other programs

**NNTP** at `127.0.0.1:1119`, only on the device itself and with the password from phase 1: list and subscribe, read, post, answer, and delete own posts. `go-nntp` is
kept, with fixes. Those found by reading: asking for one article by number gives all up to it; single overviews lack the first line of the answer; new groups are never
listed; and whole posts are loaded to list subjects.

The server signs what a program posts. It accepts `cancel` and `newgroup` from the user's own programs, so a newsreader that can send them can manage groups.

As built: log in as `me` with the password that `personalsync apps` and the settings show. Only groups that this device carries are listed. Posts of ignored people are left
out. Numbers count up in each group and are never used twice. What the program says about the user (address, name, program, Message-ID) is not passed on, and broken lines are
joined. Text and files are taken; HTML alone, and posts to several groups, are refused. `newgroup` makes a public group with the user's identity in front of the
name; a "moderated" one is where only the owner begins and everyone may answer. Tried with Thunderbird 153 and slrn's `slrnpull`.

**Matrix and XMPP** programs log in to a local server, as newsreaders do (`matrix`, `xmpp`). Neither talks to any other server. Both show what `chat` gives them: rooms, which are
conversations with friends and the groups the user subscribed to, and a `Stream` that puts all that happens since the start into one order, as these programs need a position to go
on from. Names are made from the person's ID or the name of the group. `app/chats.go` fills that from conversations and posts, so neither protocol knows how those are stored. Matrix programs
insist on keys for encryption, so the server keeps these, for each program apart. Files go through HTTP, for XMPP on the same port.

## 11. The app

Two new pages. On the phone the bar at the bottom then has six places, which is too many, so Calendars and Mail move together **(proposal)**.

```
 Feed            newest posts in subscribed groups, with answers below them
   | Groups      by person: mine, friends', all that can be browsed
   |             make, settings, subscribe, delete
   ` New post
 People          Me (devices, backup) | friends | known | requests
   ` A person    conversation, connect directly, order of devices,
                 what is shared with them, rule for mail, ignore
```

- Answers are shown in threads. Whoever may delete a post sees the button; nobody else does.
- Notifications for conversations and answers to own posts. For groups only if switched on.
- Everything can also be done from the command line, for headless devices.

## 12. Storage and build order

```
<profile>/
|-- groups/<group>/posts/<xx>/<hash>.eml   what this device carries; can be left out of backups
|-- groups/<group>/control/                settings and deletions, as signed
`-- self/                                  as before, and new:
    |-- people/<id>.json                   trusted, order of devices, what is shared, ignored
    |-- groups/                            subscriptions, and what was read
    `-- conversations/                     like groups, but on all own devices
```

One file for each post, and an index that can be rebuilt, as for mail. If encryption is on, it covers `groups/` too.

| Step | Contents | Done when |
|---|---|---|
| 1 | Rights for own devices and friends split; identity key, statements, "Me" card | A friend's device is refused each phase 1 service, tested one by one |
| 2 | People: cards, codes, both ticks, links in order of preference | Two people with two devices each link, and unlink at once |
| 3 | Conversations | Delivered to any device, and after being away |
| 4 | Groups: posts, control messages, passing on, private groups, limits | Random tests with many people: all who should have a post do, and nobody else |
| 5 | The app: feed, threads, browsing, groups, ignoring; requests through friends | |
| 6 | NNTP | Thunderbird and one other newsreader |
| 7 | Sharing calendars and address books | Free/busy checked to hold nothing but times |
| 8 | Direct mail; learning keys from signed mail (see `TODO.md`) | A key from mail never connects anybody by itself |
| 9 | Markdown | |

Steps 6 to 9 are built as well. Steps 1 and 2 are built (2026-12-31) and tested with simulated people, and over Tor between sessions on one laptop and a phone in the emulator. Differences from the above: what is known about a person is in the folder `self/people/<id>/`, and a user's card and identity are made when they ask for them, so phase 1 profiles need no conversion. All devices should still get the new version at the same time.

Step 3 is built as well. Conversations are in `self/conversations/<id>/`, so all own devices have them, with a small file for each message that has arrived. Both sides can delete only what they wrote. A person may leave at most 200 MB there.

Step 4 is built, and step 5 as well. As built:

- A request to connect goes back along `Path`, to any device of the next friend that is linked. It waits up to 7 days on the way. The one who asks is ticked as trusting the other at once, and is let in only when the other agrees.
- What the user picks is in `self/groups/`: a file for each device with the groups it carries, and one for each group with whether it is subscribed and what was read.
- Subscribing puts a group on that device. Others are ticked on the group's page, from any device.
- A group of a stranger is only found at somebody who carries it, so it spreads as friends subscribe.
- Devices ask others only about private groups in which the other person is a member, so that nobody else hears of them.
- A post from a device that its owner has removed counts only if it is dated before that. The settings of a group are signed again if the device that signed them is removed.
- Limits for each device: 1 GB for all groups, which can be changed on the page with the groups, and 1000 posts by one person in a group for one day.

## 13. Still to settle while building

- Whether statements can be SSH certificates (section 2).
- Whether go-arti can hide a device's Tor address from strangers (section 6).
- The defaults marked **(proposal)**: sizes, times, and the pages of the app.

Tests use simulated people: many profiles on one machine, linked in chains, circles and separate islands, with devices that come and go, and dishonest ones.

## 14. Decisions

| Question | Decision (2026-12-31) |
|---|---|
| Is a contact a device or a person? | A person, with several devices and an identity key. The user's own are on a "Me" card |
| Number of keys | As few as possible, and out of sight. No separate key for posts |
| Who holds the identity key | The devices the user picks; in the key store, or on the disk |
| Trust | Both add each other and tick direct connection |
| Owners | Can do anything in their groups, with signed control messages |
| Private groups | Only on devices of members, who pass posts to each other |
| How long posts are kept | Set by the owner; anyone can keep them longer |
| Friends only | A private group with friends as members, not a kind of its own |
| The way a post took | Ordinary `Path`, naming the devices it went through, for everyone to see |
| Mail to friends | Directly, also at their normal address, unless there is a rule against it |
| Testing | Simulated people for now |
| Moderation | By the people themselves. Ignoring only hides |
| Chat | In the app first, also with NNTP programs. Matrix and XMPP later as gateways |
| kothawoc | Ideas only; `go-nntp` is kept |
| tokidoki's CRDT | Not used. Our own store does this since phase 1 |
