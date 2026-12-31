# Phase 2 design: people, groups and sharing (draft 1)

Phase 1 connects one person's own devices. Phase 2 connects people: they talk, post in groups, and share calendars and address books.

Scope: `brief-pt-2-of-3.txt`, changed by what the user decided on 2026-12-31. Part 3 has not been read. **Nothing here is built yet.**
Points marked **(proposal)** were not decided by the user. Open questions are in section 13.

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

**Links between people.** Two people need one link, not one between all of their devices. A device tries the other's in the order of `PREF`, and
stops at the first that answers. Own devices then pass things on to each other. A phone can leave links to friends to an
always-on device **(proposal)**.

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
Path: ...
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

**Accepting a post.** A device drops it unless all of these hold: the signature and statement are valid; the device was not removed; the author may post
there; it is not too large, not from the future, not too old, not deleted, and not here already. The Message-ID counts together with the author, so
nobody can block or replace another's post by using its ID.

**First plain text.** Then Markdown, shown with formatting in the app and as it is in other programs. Remote pictures are not loaded, as that would
tell others who reads. An editor with buttons later.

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

**Tracing.** Each post is signed by its author's device and names the person. How much of the way it took is shown is question 1 in section 13.

## 8. Conversations

A conversation between two people is a private group with exactly these two as members, so it needs nothing new. Neither owns the other's posts: each can
delete only their own.

- Its name follows from both IDs, so both make the same one, even if they start at the same time.
- Messages go to whichever device of the other can be reached, and that one passes them to the rest. An always-on headless device makes this reliable.
- If none can be reached, the message waits. As it is synced between the sender's own devices, any of them can deliver it.
- Shown for each message: waiting, or arrived at a device. Whether it was read is not told **(proposal)**.
- Several people: a private group.
- In a newsreader it is a slow chat: the other side has a message at once, but most newsreaders only look every few minutes.

**Direct mail.** Each person gets a mail address that only works here, on their card, so that mail programs complete it. Such mail is signed, goes straight to
a device of the other, and lands in their inbox. It is never sent through a provider, and waits in the outbox until it can be delivered.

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

## 10. For other programs

**NNTP** at `127.0.0.1:1119`, only on the device itself and with the password from phase 1: list and subscribe, read, post, answer, and delete own posts. `go-nntp` is
kept, with fixes. Those found by reading: asking for one article by number gives all up to it; single overviews lack the first line of the answer; new groups are never
listed; and whole posts are loaded to list subjects.

The server signs what a program posts. It accepts `cancel` and `newgroup` from the user's own programs, so a newsreader that can send them can manage groups.

**Matrix and XMPP** come later, as gateways. Conversations and people are kept apart from how they are shown, so that a gateway needs no change to the rest.

## 11. The app

Two new pages. On the phone the bar at the bottom then has six places, which is too many, so Calendars and Mail move together **(proposal)**.

```
 Feed            newest posts in subscribed groups, with answers below them
   | Groups      by person: mine, friends', all that can be browsed
   |             make, settings, subscribe, delete
   ` New post
 People          Me (devices, backup) | friends | known | requests
   ` A person    conversation, connect directly, order of devices,
                 what is shared with them, ignore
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
| 8 | Direct mail | |
| 9 | Markdown | |

Phase 1 profiles are converted at the first start of step 1. Devices with the old version should be updated at the same time.

## 13. Open questions

1. **The way a post took.** `Path` lists who passed a post on. If everyone can see it, it can be followed at once, but it also shows all readers who is friends with whom.
   The other way: each device only remembers which friend a post came from, and it is followed by asking one after another. *Suggested: the second.* The author's
   signature is there either way.
2. **Mail to friends at their normal address.** Should it go directly when both are linked, or only if the special address is used? *Suggested: only the special one, so
   that it is clear which way mail goes.*
3. **Joining as a friend's guest.** Should friends of friends be able to read all public groups, or should an owner be able to limit a group to direct friends?
   *Suggested: add "friends only" as a third kind.*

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
| Moderation | By the people themselves. Ignoring only hides |
| Chat | In the app first, also with NNTP programs. Matrix and XMPP later as gateways |
| kothawoc | Ideas only; `go-nntp` is kept |
| tokidoki's CRDT | Not used. Our own store does this since phase 1 |
