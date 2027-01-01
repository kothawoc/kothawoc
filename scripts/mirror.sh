#!/bin/bash
# Copies or updates the repositories of all Go modules that are linked in, and
# those of the other libraries, in case one disappears. Then checks that each
# has the commit that is used here. The Rust crates of Tor are kept as files.
#
# To use a copy: git clone mirrors/github.com/emersion/go-imap.git
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p mirrors
list=$(mktemp); trap 'rm -f "$list"' EXIT

(cd src && go list -deps -f '{{with .Module}}{{if .Version}}{{.Path}}@{{.Version}}{{end}}{{end}}' ./cmd/personalsync ./gui/core) |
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
exit $bad
