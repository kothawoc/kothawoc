# Guides

Each explains one thing, step by step. Words in **bold** are what the window says.

- [Pair your devices](pairing.md): start here
- [Mail](mail.md): fetch it from your accounts, send it, and read it in a mail program
- [Calendars and contacts](calendars.md): in the phone's own apps, Thunderbird and others
- [Contacts through LDAP](ldap.md): for programs that know nothing else
- [Newsreaders](newsreaders.md): the groups in a program such as Thunderbird
- [Matrix and XMPP programs](chat.md): conversations and groups in a chat program
- [Remote control](remote-control.md): a phone as touchpad, or one mouse for several computers
- [Screen sharing](screen-sharing.md): help a friend, or reach your own computer
- [Tunnels](tunnels.md): use a program or server that another device can reach
- [Syncthing](syncthing.md): let it reach your other devices through Kothawoc

## Connecting other programs

Programs on the same device can use your mail, calendars, contacts and groups. What they need is in **Settings**, under **Connect other programs**: the
address, the user name, and **Show password**. One password is for all of them. It is another one on each device.

| For | Protocol | Port | Port with encryption |
|---|---|---|---|
| Incoming mail | IMAP | 5143 | 15143 |
| Outgoing mail | SMTP | 5587 | 15587 |
| Calendars, notes, contacts | CalDAV, CardDAV | 5233 | 15233 |
| Looking up contacts | LDAP | 5389 | 15389 |
| Groups | NNTP | 1119 | 11119 |
| Chat | Matrix | 8008 | 18008 |
| Chat | XMPP | 5222 | 15222 |
| Syncthing | Its relay protocol | 22067 | |

- The server is always `127.0.0.1`, which is the device itself. Nothing else can connect, so choose no encryption in the program.
- If a program insists on encryption, switch on **Encryption for programs that insist on it**. Choose SSL/TLS there, not STARTTLS. The program
  then has to trust Kothawoc's own certificate: `kothawoc tls` shows it, and how.
- If another program already uses a port, choose others with **Change the ports**.
- If a program cannot connect, see whether that service is on, under **What this device does**.
