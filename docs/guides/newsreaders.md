# Newsreaders

The groups of Kothawoc work like newsgroups, so a newsreader can show them, and post. Thunderbird was tried.

1. In Kothawoc, open **Feed** and then **Groups**, and subscribe to what you want to read. Only groups that are on this device appear in the newsreader. Those that were removed by their owner do not.
2. In Thunderbird, open Account Settings, and choose Newsgroup Account under Add Account.
3. Enter any name and mail address. They are not passed on: your posts carry the name of your card.
4. Enter the server `127.0.0.1`.
5. Open the settings of that server. Set the port to 1119, and tick "Always request authentication".
6. Subscribe to the groups there. The user is `me`, and the password is in **Settings**, with **Show password**.

<img src="pictures/thunderbird-groups.webp" width="600" alt="">

Good to know:

- Posts are written in Markdown in Kothawoc. The newsreader gets them as plain text and as formatted text, and shows the one you prefer.
- Write plain text. A post that is only HTML is refused, and so is one to several groups at once.
- Your replies appear in the same thread for everyone. You can delete your own posts, for everybody.
- A post that you open there counts as read in Kothawoc, too, but not the other way round.
- The list shows the long names of groups. Their titles are in the description.
