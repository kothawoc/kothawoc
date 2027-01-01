# Downloads

There is nothing to download yet. This is what is planned for the first release. Until then, you can build it from the [source](SOURCE).

| For | File | Needs |
|---|---|---|
| Linux, any recent desktop | AppImage: one file that runs without installing | A system from about 2024 or later, with 64-bit Intel or AMD |
| Debian 13 | `.deb` package | Takes Qt from Debian, and its security updates |
| Linux without a screen | The `personalsync` command alone | The same systems. No Qt |
| Android | `.apk` | 64-bit ARM. Tried with Android 11 and 15 |

Each file will come with a checksum and a signature, and this page will say how to check them.

## Licence

PersonalSync's own source is under the MIT licence. You may use, change and pass it on, also as a part of programs under other licences such as the GPL, as long as you keep the
copyright notice.

Some packages also have libraries by others in them, under their own licences:

| Package | Has in it |
|---|---|
| Debian package, and the command alone | Only parts with permissive licences, and a few files under the MPL-2.0. Qt is not in them |
| AppImage | Also Qt, under the LGPL-3.0, as separate shared libraries |
| Android | Also Qt (LGPL-3.0) and FFmpeg (LGPL-2.1 or later), as separate shared libraries |

For the last two, the complete source of Qt and FFmpeg will be offered next to the download. You may put your own builds of them into the package, and the source comes with the
steps for that. All licence texts are in the application: **Settings**, **Licences**.

## Found a problem, or missing something?

Please [report what does not work](SOURCE/issues). It helps to say what you did, what you expected, and which version, desktop or phone you have. Ideas are welcome there as well. This
is a small project, so not every wish comes true.

- Reports are public. Leave out names, mail addresses, keys and pairing codes, and look through a log before you add it.
- For a weakness in security, use [a private report](SOURCE/security/advisories/new).
