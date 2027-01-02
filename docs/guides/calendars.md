# Calendars and contacts

Calendars (with tasks and notes) and address books are the same on all your devices. Make and name them under **Settings**, **Calendars and address books**,
**Show them**. To see and change what is in them, use the phone's apps, or a program on the computer.

## On an Android phone

1. Open **Settings**, and choose **Show them** under **Calendars and address books**.
2. Tick **Show them in the phone's apps**, and allow what Android asks for.
3. In the phone's calendar app, look for the account "Kothawoc" in the list of calendars, and tick its calendars.

Entries can then be added and changed there. New contacts belong to Kothawoc if you choose that account when you save one. Tasks and notes do not appear, as
Android has no place for them.

To take over contacts that are in another account on the phone, use **Copy contacts from other accounts** on the same page.

## In Thunderbird

The address, user name and password are in **Settings**, under **Connect other programs**.

For calendars:

1. Choose Add Calendar… below the list of calendars, and then On the Network.
2. Enter the user name, and the address `http://127.0.0.1:5233`.
3. Enter the password, and tick the calendars that you want.

<img src="pictures/thunderbird-calendars.webp" width="400" alt="">

For contacts:

1. In the address book, click on the icon beside New Contact, and choose Add remote Address Book.
2. Enter the same user name, address and password, and tick the address books.

## In Evolution

Open the menu beside New, and choose Collection Account. Enter the user name, and the address as the server under Advanced Options. Choose Look Up, and enter the password. This brings calendars, tasks, notes and address books at once.

## Other programs

Any that knows CalDAV or CardDAV should do. Most find everything from the address above. Programs that insist on `https://` need
encryption switched on, see [Connecting other programs](README.md#connecting-other-programs).

## Share a calendar

Open the page about a person, under **People**, and look for **What you share**. For each calendar, choose **only when I am busy**, **to read**, or **to read and change**. The
first one shows times and nothing else. You have to be connected directly. To share with all members of a private group, do the same on the page of that group.

## If something was changed twice

Different changes to one entry on two devices are combined. If both changed the same detail, the later one wins, and the other version is kept in the folder
`.conflicts` among the synced files. Deleted entries can be brought back for 30 days, with **Deleted and changed files…** in **Settings**.
