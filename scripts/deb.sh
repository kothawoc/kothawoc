#!/bin/sh
# Makes a Debian package of what "make" and "make app" built: bin/personalsync_VERSION_ARCH.deb.
# It fits the Debian or Ubuntu release that it is made on, as Qt has to be the same.
# Needs dpkg-dev and fakeroot.
set -eu
cd "$(dirname "$0")/.."
BIN=bin
[ -x "$BIN/personalsync" ] && [ -x "$BIN/personalsync-app" ] || { echo 'run "make" and "make app" first' >&2; exit 1; }

arch=$(dpkg --print-architecture)
# No release has a number yet. This one goes up with each change.
version=${VERSION:-0~$(git show -s --format=%cd --date=format:%Y%m%d.%H%M).$(git rev-parse --short=8 HEAD)}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
root=$work/debian/personalsync
umask 022
mkdir -p "$root/DEBIAN"

make -s install DESTDIR="$root" PREFIX=/usr >/dev/null
mkdir -p "$root/usr/lib/systemd"
mv "$root/usr/share/systemd/user" "$root/usr/lib/systemd/user"
rmdir "$root/usr/share/systemd"
strip --strip-unneeded "$root"/usr/lib/personalsync/*
chmod 644 "$root/usr/lib/personalsync/libpersonalsync.so"

doc=$root/usr/share/doc/personalsync
{
	cat "$doc/LICENSES/LICENSE"
	printf '\nThe parts by others that it contains, and their licences, are in\n/usr/share/doc/personalsync/LICENSES. Qt and other libraries are not in this package.\n'
} >"$doc/copyright"
rm "$doc/LICENSES/LICENSE"
gzip -9n "$doc/README.md" "$doc/LICENSES/rust.txt"

# The packages of the libraries. For that the tool wants a source package around it.
printf 'Source: personalsync\n\nPackage: personalsync\nArchitecture: any\n' >"$work/debian/control"
libs=$(cd "$work" && dpkg-shlibdeps -O -l"$root/usr/lib/personalsync" debian/personalsync/usr/lib/personalsync/* 2>/dev/null | sed -n 's/^shlibs:Depends=//p')
[ -n "$libs" ] || { echo 'cannot find out which libraries it needs' >&2; exit 1; }

cat >"$root/DEBIAN/control" <<E
Package: personalsync
Version: $version
Architecture: $arch
Maintainer: The PersonalSync authors <nobody@localhost>
Installed-Size: $(du -sk --exclude=DEBIAN "$root" | cut -f1)
Depends: $libs, qml6-module-qtcore, qml6-module-qtquick, qml6-module-qtquick-controls, qml6-module-qtquick-layouts, qml6-module-qtquick-templates, qml6-module-qtquick-window, qml6-module-qtqml-workerscript
Recommends: qt6-translations-l10n, qml6-module-qtmultimedia, qml6-module-qtquick-dialogs, qt6-wayland, xdg-desktop-portal, xdg-user-dirs
Section: net
Priority: optional
Description: keep your own devices in step without anybody's server
 Calendars, contacts, mail, notes and files are the same on all your devices,
 which reach each other over Tor, or directly on a local network. They also
 share clipboard, notifications, calls, sound, screen, mouse and keyboard.
 .
 Mail and calendar programs use it through the ordinary protocols.
E
(cd "$root" && find usr -type f -print0 | sort -z | xargs -0 md5sum) >"$root/DEBIAN/md5sums"
out=$BIN/personalsync_${version}_$arch.deb
fakeroot dpkg-deb --build -Zxz "$root" "$out" >/dev/null
echo "$out"
