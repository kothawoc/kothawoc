#!/bin/bash
# Puts the files of a release into bin/release. "make", "make app", "make mirror" and
# "make sources" have to be done. Needs Docker, what deb.sh and android.sh need, and
# the key of the phone app in ANDROID_KEYSTORE and ANDROID_KEYSTORE_PASS.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${ANDROID_KEYSTORE:?}" "${ANDROID_KEYSTORE_PASS:?}"
[ -z "$(git status --porcelain)" ] || { echo 'there are changes that are not committed' >&2; exit 1; }
version=$(sed -n 's/.*Version = "\(.*\)"/\1/p' src/app/version.go)
[ "$(bin/kothawoc version)" = "$version" ] || { echo "bin/kothawoc is not $version" >&2; exit 1; }
out=$PWD/bin/release
rm -rf "$out" && mkdir -p "$out/old" bin/old-cache

# The command alone is linked on an old system, so that it runs on all newer ones.
goroot=$(cd src && go env GOROOT) modules=$(go env GOMODCACHE)
docker run --rm -v "$goroot:/go:ro" -v "$modules:/modules:ro" -v "$PWD:/src:ro" -v "$PWD/bin/old-cache:/cache" -v "$out/old:/out" \
    -e GOROOT=/go -e GOMODCACHE=/modules -e GOCACHE=/cache -e GOPROXY=off -e GOTOOLCHAIN=local -e GOFLAGS=-buildvcs=false -e HOME=/tmp almalinux:8 \
    sh -ec "dnf -q -y install gcc >/dev/null 2>&1; cd /src/src; /go/bin/go build -trimpath -buildmode=pie -ldflags=-s -o /out/kothawoc ./cmd/kothawoc; chown -R $(id -u):$(id -g) /out /cache"
name=kothawoc-$version-linux-$(dpkg --print-architecture)
mkdir "$out/$name"
mv "$out/old/kothawoc" "$out/$name/"
sed 's|@BIN@|%h/.local/bin|' src/packaging/kothawoc.service >"$out/$name/kothawoc.service"
cp LICENSE README.md "$out/$name/" && cp -r LICENSES "$out/$name/"
tar -C "$out" --owner=0 --group=0 -czf "$out/$name.tar.gz" "$name"
rm -r "$out/$name" "$out/old"

. /etc/os-release
mv "$(scripts/deb.sh)" "$out/kothawoc-$version-$ID$VERSION_ID-$(dpkg --print-architecture).deb" # GitHub allows no ~ in a name
rm -rf bin/android-arm64/build/android-build # or what is no longer used stays in it
scripts/android.sh arm64 >"$out/android.log"
mv bin/kothawoc-arm64.apk "$out/kothawoc-$version-android-arm64.apk"
cp bin/qt-ffmpeg-source.tar "$out/"
rm "$out/android.log"

# Nothing may tell who built it, or where.
look=$(mktemp -d)
for f in "$out"/*; do
    case $f in
    *.deb) dpkg-deb -c "$f" && dpkg-deb -R "$f" "$look/deb" ;;
    *.apk) unzip -q "$f" -d "$look/apk" ;;
    *) tar tvf "$f" && mkdir -p "$look/tar" && tar xf "$f" -C "$look/tar" ;;
    esac
done >"$look/owners"
if grep -rlaF "$HOME" "$look" || grep -wF "$(id -un)" "$look/owners"; then
    echo 'these name the person who built them' >&2
    exit 1
fi
rm -rf "$look"

cd "$out" && sha256sum -- * >SHA256SUMS && cat SHA256SUMS
