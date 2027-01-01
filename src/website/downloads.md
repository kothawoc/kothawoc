# Downloads

The alpha releases are on [GitHub](REPORTS/releases). So far there are files for Debian 13, for Linux without a screen and for Android. The others are planned.

| For | File | Needs |
|---|---|---|
| Arch, CachyOS, Manjaro | A package for `pacman` | An up-to-date system |
| Ubuntu 26.04, Kubuntu and its other variants | `.deb` package | |
| Debian 13 | `.deb` package | |
| Fedora | `.rpm` package | A release that Fedora still supports |
| Linux Mint 22, Ubuntu 24.04, SteamOS, Bazzite and others | AppImage: one file that runs without installing | 64-bit Intel or AMD |
| Linux without a screen | The `kothawoc` command alone | Almost any system from 2019 or later, but not Alpine |
| Android | `.apk` | 64-bit ARM. Tried with Android 11 and 15 |

The packages take Qt from the system, along with its security updates. The AppImage brings its own.

The checksums are in `SHA256SUMS`, beside the files. To compare them: `sha256sum -c --ignore-missing SHA256SUMS`

## Licence

Kothawoc's own source is under the MIT licence. You may use, change and pass it on, also as a part of programs under other licences such as the GPL, as long as you keep the
copyright notice.

Some packages also have libraries by others in them, under their own licences:

| Package | Has in it |
|---|---|
| Packages for a distribution, and the command alone | Only parts with permissive licences, and a few files under the MPL-2.0. Qt is not in them |
| AppImage | Also Qt, under the LGPL-3.0, as separate shared libraries |
| Android | Also Qt (LGPL-3.0) and FFmpeg (LGPL-2.1 or later), as separate shared libraries |

For the last two, the complete source of Qt and FFmpeg will be offered next to the download. You may put your own builds of them into the package, and the source comes with the
steps for that. All licence texts are in the application: **Settings**, **Licences**.

## Found a problem, or missing something?

Please [report what does not work](REPORTS/issues). It helps to say what you did, what you expected, and which version, desktop or phone you have. Ideas are welcome there as well. This
is a small project, so not every wish comes true.

- Reports are public. Leave out names, mail addresses, keys and pairing codes, and look through a log before you add it.
- For a weakness in security, use [a private report](REPORTS/security/advisories/new).
