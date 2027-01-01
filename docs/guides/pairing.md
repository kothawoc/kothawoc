# Pair your devices

Paired devices are all equal, and keep your mail, calendars, contacts and files the same. Use this only for devices that are your own. For
other people, see the end of this page.

1. Start Kothawoc on both devices.
2. On one, open **Devices** and choose **Show code**.
3. On the other, choose **Read code** and point its camera at the code. Without a camera, use **Copy as text** on the first one, and paste it on the other.
4. Wait for "Paired with …". Over Tor this often takes 30 seconds or more, and the very first start can take several minutes. Two devices on the same
   local network find a faster way by themselves.

<img class="shot" src="pictures/pair.webp" width="300" alt="">

A code works once, for five minutes. Whoever reads it gets access to everything, so do not send it to anybody.

Any further device needs to be paired with only one of them. The others learn about it by themselves.

## If you are asked about joining groups

Both devices then belong to a group of devices already. If all of them are yours, tick **Both groups are mine** and choose **Join the groups**. If not, or
if you are not sure, choose **REJECT**: all devices of both groups would share everything.

## If a device is lost

On another device, choose ⋮ on its card, and then **Remove device**. None of your devices then connects to it any longer. It keeps what it already has,
so also change the passwords of your mail accounts at the provider.

Before that happens, look under **Protection** in **Settings**. It encrypts what is stored on a device. Write down the recovery code, and
keep it away from the device.

## Without a screen

    kothawoc pair                        # shows a code
    kothawoc pair KOTHAWOC:1:...         # reads one

## Connect with other people

This is something else: a friend gets none of your files, calendars or mail, unless you share something later.

1. Open **People**. The first time, enter your name and choose **Make my card**.
2. Choose **Show code** there, and let your friend read it with **Read code** in their **People**. A code for a friend can also be sent as text.
3. Both of you are asked. Agree only if you know that the code came from them, as anyone can use any name.

Both devices have to be online for this. You can then talk, make groups, and share calendars.
