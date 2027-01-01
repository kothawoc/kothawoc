#!/bin/bash
# Makes the archive with the command alone, in bin/packages. In an AlmaLinux 8
# container, so that it runs on all newer systems, and after tor-library.sh:
#   docker run --rm -v "$PWD:/src" -w /src almalinux:8 scripts/command.sh
set -euo pipefail
cd "$(dirname "$0")/.."
dnf -q -y install gcc make golang tar gzip >/dev/null
export GOTOOLCHAIN=auto GOFLAGS=-buildvcs=false
(cd src && go build -trimpath -buildmode=pie -ldflags=-s -o ../bin/kothawoc ./cmd/kothawoc)
name=kothawoc-$(bin/kothawoc version)-linux-$(go env GOARCH) out=$PWD/bin/packages
top=$(mktemp -d)
mkdir -p "$out" "$top/$name"
sed 's|@BIN@|%h/.local/bin|' src/packaging/kothawoc.service >"$top/$name/kothawoc.service"
cp -r bin/kothawoc LICENSE LICENSES README.md "$top/$name/"
tar -C "$top" --owner=0 --group=0 -czf "$out/$name.tar.gz" "$name"
ls -l "$out"
