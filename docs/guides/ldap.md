# Contacts through LDAP

LDAP is how many programs look up addresses at a company, and some devices such as office telephones know nothing else. Use
[CardDAV](calendars.md) where a program has both, as it can do more.

Kothawoc answers programs on the same device only. For a telephone or a printer in your network, it cannot be used so far.

1. Open **Settings**. Under **What this device does**, **Looking up contacts with LDAP** has to be on.
2. Look under **Connect other programs** for **LDAP** and **LDAP user**.
3. Enter in the program:

| Field | Value |
|---|---|
| Server | `127.0.0.1` |
| Port | 5389 |
| Encryption | None |
| Base DN | as `kothawoc apps` shows |
| Bind DN, or user | what stands at **LDAP user** |
| Password | with **Show password** |

In Thunderbird: open the address book, click on the icon beside New Contact, and choose New LDAP Address Book. It asks for the password at the first search. Thunderbird only looks up contacts over LDAP. It shows nothing until you search.

<img src="pictures/thunderbird-ldap.webp" width="500" alt="">

Other programs can also add, change and delete contacts this way, if they know how.
