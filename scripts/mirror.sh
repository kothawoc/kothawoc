#!/bin/bash
# Copies or updates the repositories of all Go modules that are linked in, and
# those of the other libraries, in case one disappears. Then checks that each
# has the commit that is used here. The Rust crates of Tor, and the source of Qt and
# FFmpeg for the Android package, are kept as files.
#
# To use a copy: git clone mirrors/github.com/emersion/go-imap.git
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p mirrors
list=$(mktemp); trap 'rm -f "$list"' EXIT

(cd src && go list -deps -f '{{with .Module}}{{if .Version}}{{.Path}}@{{.Version}}{{end}}{{end}}' ./cmd/kothawoc ./gui/core) |
    sort -u | grep -v '^github.com/bounce-chat/go-arti@' |
    (cd src && xargs go mod download -json) | python3 -I -c '
import json, re, sys
text, d, at = sys.stdin.read(), json.JSONDecoder(), 0
while text[at:].strip():
    at += len(text[at:]) - len(text[at:].lstrip())
    m, at = d.raw_decode(text, at)
    o = m.get("Origin") or {}
    # Some have no origin; then the path is the address, and the version ends in the commit.
    commit = o.get("Hash") or (re.search(r"-([0-9a-f]{12})$", m["Version"]) or [0, "refs/tags/" + m["Version"]])[1]
    print(o.get("URL") or "https://" + m["Path"], commit)' >"$list"
{
    echo "https://github.com/bounce-chat/go-arti 276c07a983156ac522a2494d4137cf3bcb89e088"
    echo "https://github.com/zxing-cpp/zxing-cpp refs/tags/v2.3.0"
    echo "https://github.com/webmproject/libvpx refs/tags/v1.17.0"
    echo "https://gitlab.torproject.org/tpo/core/arti refs/tags/arti-v2.8.0" # also at github.com/kothawoc/arti
} >>"$list"

mirror() { # URL COMMIT
    local dir="mirrors/${1#https://}.git"
    [ -d "$dir" ] || git init -q --bare "$dir"
    # Without the pull requests, which can be larger than the rest. Nothing
    # that was fetched before is removed.
    git -C "$dir" fetch -q "$1" '+refs/heads/*:refs/heads/*' '+refs/tags/*:refs/tags/*' &&
        git -C "$dir" cat-file -e "$2^{commit}" && echo "ok      $1" || { echo "FAILED  $1 $2"; return 1; }
}
export -f mirror
bad=0
xargs -P 6 -L 1 bash -c 'mirror "$1" "$2"' - <"$list" || bad=1

(cd third_party/go-arti/rust/arti-ffi && cargo vendor -q --locked --versioned-dirs "$OLDPWD/mirrors/crates" >"$OLDPWD/mirrors/crates.toml") &&
    echo "ok      $(ls mirrors/crates | wc -l) Rust crates" || { echo "FAILED  Rust crates"; bad=1; }

# Who gets the Android package or the AppImage must be able to get the source of these, by their
# licence (LGPL). On other systems they come with the system.
mkdir -p mirrors/qt-6.8.3
keep() { # URL SHA256
    local f="mirrors/qt-6.8.3/${1##*/}"
    [ -f "$f" ] || curl -sSfL -o "$f.part" "$1" && { [ -f "$f" ] || mv "$f.part" "$f"; } &&
        echo "$2  $f" | sha256sum -c --quiet && echo "ok      $1" || { echo "FAILED  $1"; bad=1; }
}
qt=https://download.qt.io/archive/qt/6.8/6.8.3/submodules
keep $qt/qtbase-everywhere-src-6.8.3.tar.xz 56001b905601bb9023d399f3ba780d7fa940f3e4861e496a7c490331f49e0b80
keep $qt/qtdeclarative-everywhere-src-6.8.3.tar.xz 1f03a2b8f5588b4face7da87926e9b2c1372b3a32157c52df07a75067a9db1af
keep $qt/qtmultimedia-everywhere-src-6.8.3.tar.xz 32e82307d783172a3b984cc3c47c5e4e8b819cee3cbfc702c7012c47f15f6b01
keep $qt/qtsvg-everywhere-src-6.8.3.tar.xz 35eb516460f00f264eb504baa253432384351cf23fb9980a5857190e8deef438
keep $qt/qtwayland-everywhere-src-6.8.3.tar.xz 20fe385887d21190165a3180c17dcfc8b9a0e1da4ec76865b6334bdc709994b0
keep https://ffmpeg.org/releases/ffmpeg-7.1.tar.xz 40973d44970dbc83ef302b0609f2e74982be2d85916dd2ee7472d30678a7abe6
exit $bad
