# Mail

Kothawoc copies the mail of your accounts to all your devices. You read and write it with a mail program, which connects to Kothawoc on the same device.

So far this was only tried with test servers, not with real providers. Keep your mail at the provider, too.

## 1. Add your account

You need the names of your provider's servers, which are in its help pages. Many want an *app password*, which you make in your account there. Providers
that only allow their own login page (OAuth), such as Outlook.com, do not work yet.

1. Open **Settings**, and choose **Add account** under **Mail accounts**.
2. Enter a short name such as "work", the user name (often the mail address), and the password.
3. Choose **IMAP** if the provider has it, or **POP3**, and enter the server for incoming mail.
4. Enter the SMTP server if you also want to send from this account.
5. Choose **Add**. It logs in once, to see whether everything is right.

| Choice | What it means |
|---|---|
| **Fetch all mail**, or only the last days | With a lot of mail, begin with **Only of the last 30 days** |
| **Connect only through Tor (some providers refuse that)** | The provider does not learn your internet address |
| **Keep the password on this device** | Only this device fetches and sends. The others get the mail from it |

Nothing changes at the provider. To have what you read, move and delete done there too, tick **Read, move and delete at the provider too** under the
account. That needs IMAP.

## 2. Connect your mail program

In Thunderbird, add a mail account with your name and mail address. If it finds your provider, choose to change the settings by hand. Enter these:

| | Incoming | Outgoing |
|---|---|---|
| Protocol | IMAP | SMTP |
| Server | `127.0.0.1` | `127.0.0.1` |
| Port | 5143 | 5587 |
| Encryption | None | None |
| Login | Normal password | Normal password |

<img src="pictures/thunderbird-mail.webp" width="500" alt="">

At the outgoing server, press Test. Thunderbird only continues after that.

The user name and the password are in **Settings**, under **Connect other programs**. Only Thunderbird was tried, but others that know IMAP and SMTP should do. Thunderbird warns
that the connection is not encrypted. That is all right here, as it never leaves the device.

## 3. Send

The address that you send from decides which of your accounts is used. If none fits, or several do, the message waits under **Mail**, until you choose
with **Send with…**.

Mail is normally sent by the device it was written on. To have it always leave from one, such as a computer at home, choose that device under **Send from**,
for the account. Mail from elsewhere waits until it is online.

Mail to a friend whom you are connected to goes straight to their devices. This can be changed on the page about them, under **Mail to them**.

Mail is signed with the key of the device. Whoever gets mail from two of your addresses could see that they belong together. To avoid
that, add the account with `kothawoc mail add -unsigned`.
