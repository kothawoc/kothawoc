#!/bin/bash
# Runs vet and all tests in a Debian container, as a user without rights:
#   docker run --rm -v "$PWD:/src" -w /src debian:13 scripts/test.sh
# It installs what that needs. The Tor library (make tor) has to be there already.
set -euo pipefail
cd "$(dirname "$0")/.."
if [ "$(id -u)" = 0 ]; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get -qq update
    apt-get -qq install -y --no-install-recommends ca-certificates golang-go gcc libc6-dev make pkgconf libpipewire-0.3-dev libvpx-dev libxkbcommon-dev \
        dbus dbus-daemon xvfb x11-xkb-utils libxkbcommon-tools pipewire pulseaudio procps >/dev/null
    useradd -m tester
    exec setpriv --reuid=tester --regid=tester --clear-groups env HOME=/home/tester "$0"
fi
export GOTOOLCHAIN=auto CGO_CFLAGS_ALLOW=-fno-strict-overflow GOFLAGS='-buildvcs=false -tags=pipewire'
cd src
go vet ./...
# Few at a time, as some tests measure speed.
go test -race -p 2 -timeout 20m ./...
