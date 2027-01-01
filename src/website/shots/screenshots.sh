#!/bin/sh
# Takes the pictures for the website into OUT: screenshots.sh OUT [PROGRAM [LANGUAGE]]
# The programs run in a network of their own, with made-up people.
here=$(cd "$(dirname "$0")" && pwd); app=$(realpath "${2:-$here/../../../bin/kothawoc-app}")
out=${1:?where to}; mkdir -p "$out"; out=$(cd "$out" && pwd)
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
unset WAYLAND_DISPLAY DISPLAY
unshare -rn sh -c 'ip link set lo up; ip link add d0 type dummy; ip addr add 192.168.77.1/24 dev d0; ip link set d0 up; exec python3 -u "$@"' - "$here/screenshots.py" "$app" "$work" "$out" "${3:-en}"
