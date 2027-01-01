#!/bin/bash
# Tests the clipboard with a GNOME of its own, without a screen, in a container.
# scripts/test-gnome.sh [debian:13 | ubuntu:26.04 | another image with apt]
set -euo pipefail
cd "$(dirname "$0")/.."
from=${1:-debian:13} work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
(cd src && CGO_ENABLED=0 go test -c -o "$work/clipboard.test" ./clipboard)

cat >"$work/keyboard.js" <<'E2'
// Gives GNOME a keyboard for as long as this runs, or no window could copy, and leaves the overview.
const {Gio, GLib} = imports.gi;
const call = (path, iface, m, a) => Gio.DBus.session.call_sync('org.gnome.Mutter.RemoteDesktop', path, iface, m, a, null, 0, 5000, null);
const [s] = call('/org/gnome/Mutter/RemoteDesktop', 'org.gnome.Mutter.RemoteDesktop', 'CreateSession', null).deepUnpack();
const I = 'org.gnome.Mutter.RemoteDesktop.Session';
const key = k => { for (const d of [true, false]) call(s, I, 'NotifyKeyboardKeycode', new GLib.Variant('(ub)', [k, d])); };
call(s, I, 'Start', null);
key(42); GLib.usleep(700000); key(1); GLib.usleep(300000);
print('ready');
new GLib.MainLoop(null, false).run();
E2
cat >"$work/session.sh" <<'E2'
until_has() { for _ in $(seq 80); do grep -qs "$2" "$1" && return; sleep .25; done; cat "$1"; exit 1; }
export XDG_RUNTIME_DIR=$HOME/run XDG_SESSION_TYPE=wayland && mkdir -m700 "$XDG_RUNTIME_DIR"
gnome-shell --version
gnome-shell --headless --virtual-monitor 1024x768 --wayland-display w >/tmp/shell.log 2>&1 &
until_has /tmp/shell.log 'GNOME Shell started'
sleep 1
gjs /work/keyboard.js >/tmp/keyboard.log 2>&1 &
until_has /tmp/keyboard.log ready
export WAYLAND_DISPLAY=w DISPLAY=:0 CLIPBOARD_TEST_GNOME=1
XAUTHORITY=$(ls "$XDG_RUNTIME_DIR"/.mutter-Xwaylandauth*) timeout 50 /work/clipboard.test -test.v -test.run GNOME
E2
printf 'FROM %s\nRUN apt-get update -qq && apt-get install -y -qq --no-install-recommends %s >/dev/null && apt-get clean && useradd -m u\n' "$from" \
    'gnome-shell xwayland dbus-daemon dbus-bin wl-clipboard gsettings-desktop-schemas libgl1-mesa-dri gjs pipewire wireplumber' |
    docker build -q -t "kothawoc-gnome-${from//[:\/]/-}" - >/dev/null
chmod 755 "$work"
# Without /run/systemd/seats GNOME does not ask for the service for logins.
docker run --rm --init -v "$work:/work:ro" "kothawoc-gnome-${from//[:\/]/-}" sh -c '
    mkdir -m1777 /tmp/.X11-unix; mkdir -p /run/dbus; rm -rf /run/systemd/seats; dbus-daemon --system --fork
    exec su u -c "HOME=/home/u dbus-run-session -- bash /work/session.sh"' 2>"$work/log" || { tail -20 "$work/log"; exit 1; }
