#!/bin/bash
# Puts the files of a release into bin/release: the packages that GitHub made and
# tested for this commit, and the phone app, which is built and signed here. Needs gh
# signed in, what android.sh needs, "make mirror" and "make sources" done, and the key
# in ANDROID_KEYSTORE and ANDROID_KEYSTORE_PASS.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${ANDROID_KEYSTORE:?}" "${ANDROID_KEYSTORE_PASS:?}"
[ -z "$(git status --porcelain)" ] || { echo 'there are changes that are not committed' >&2; exit 1; }
version=$(sed -n 's/.*Version = "\(.*\)"/\1/p' src/app/version.go)
out=$PWD/bin/release
rm -rf "$out" && mkdir -p "$out"

run=$(gh run list --workflow build.yml --commit "$(git rev-parse HEAD)" --status success --limit 1 --json databaseId --jq '.[].databaseId')
[ -n "$run" ] || { echo 'GitHub has not built this commit, or something failed there' >&2; exit 1; }
got=$(mktemp -d)
gh run download "$run" --pattern 'kothawoc-*' --dir "$got"
find "$got" -type f -exec mv -t "$out" {} +
rm -r "$got"
[ "$(ls "$out" | grep -c "^kothawoc-$version-")" = 6 ] || { echo 'these are not the six packages of this version:' >&2; ls "$out" >&2; exit 1; }

rm -rf bin/android-arm64/build/android-build # or what is no longer used stays in it
scripts/android.sh arm64 >bin/android.log 2>&1 || { tail bin/android.log >&2; exit 1; }
mv bin/kothawoc-arm64.apk "$out/kothawoc-$version-android-arm64.apk"
cp bin/qt-ffmpeg-source.tar "$out/"

# What was made here may not tell by whom, or where.
look=$(mktemp -d)
unzip -q "$out"/*.apk -d "$look/apk"
tar tvf "$out/qt-ffmpeg-source.tar" >"$look/owners"
if grep -rlaF "$HOME" "$look" || grep -wF "$(id -un)" "$look/owners"; then
    echo 'these name the person who built them' >&2
    exit 1
fi
rm -rf "$look"

chmod 644 "$out"/* && cd "$out" && sha256sum -- * >SHA256SUMS && cat SHA256SUMS
