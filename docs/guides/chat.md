# Matrix and XMPP programs

Conversations with friends, and groups, can also be used from a chat program on the same device. Kothawoc is the server for it. It does **not**
connect to matrix.org, or to any other server: only your friends from **People** are there.

Under **What this device does** in **Settings**, **Conversations and groups for Matrix programs** or **The same for XMPP (Jabber) programs** has to be on.

<img class="shot" src="pictures/programs.webp" width="300" alt="">

## Matrix, with Element on the computer

1. Choose to sign in, and change the homeserver to `http://127.0.0.1:8008`.
2. Enter the user name that **Connect other programs** shows, and the password.

You can read, write, reply, delete, and send files. Not possible there: making or leaving groups, adding people, reactions, changing a message, and calls.
Element X does not work.

The rooms are not encrypted by Element. They do not have to be, as Element and Kothawoc are on one device. Between devices everything is encrypted.

## Matrix, with Thunderbird

1. Open Chat in the bar on the left, and choose Get started. Later, that is Show Accounts and then Add Account.
2. Choose Matrix. Enter the user name, and `http://127.0.0.1:8008` as the server.
3. Enter the password, and go on to the end.

<img src="pictures/thunderbird-chat.webp" width="400" alt="">

Friends and groups then appear by themselves. What was written before is not shown there.

Thunderbird also knows XMPP, but does not find the groups that way.

## XMPP, with Dino or Profanity

| Field | Value |
|---|---|
| Address (JID) | `me@localhost` |
| Password | with **Show password** |
| Server | `127.0.0.1`, port 5222 |

- Dino insists on encryption: switch on **Encryption for programs that insist on it**, and let the system trust the certificate that `kothawoc tls` shows. Then click the padlock beside the
  text in each conversation, and choose Unencrypted.
- Profanity connects without it, once told so:

      /connect me@localhost server 127.0.0.1 port 5222 tls disable

Friends are in the contact list. Groups are bookmarks, which programs enter by themselves.
