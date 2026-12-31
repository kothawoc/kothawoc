#!/bin/bash
# Builds the Android app: scripts/android.sh arm64|amd64
# Needs ANDROID_SDK_ROOT, ANDROID_NDK_ROOT, and QT_ROOT, the folder with
# gcc_64 and android_arm64_v8a or android_x86_64. "make mirror" brings ZXing.
set -euo pipefail
cd "$(dirname "$0")/.."
arch=$1 api=28
case $arch in
arm64) abi=arm64-v8a qt=android_arm64_v8a cc=aarch64-linux-android ;;
amd64) abi=x86_64 qt=android_x86_64 cc=x86_64-linux-android ;;
*) echo "arm64 or amd64" >&2; exit 2 ;;
esac
out=$PWD/bin/android-$arch zxing=$PWD/bin/zxing-cpp
export GOOS=android GOARCH=$arch CGO_ENABLED=1
export CC=$ANDROID_NDK_ROOT/toolchains/llvm/prebuilt/linux-x86_64/bin/$cc$api-clang
[ -f third_party/go-arti/lib/android_$arch/libarti_ffi.a ] || make -C third_party/go-arti lib ANDROID_API=$api
[ -d "$zxing" ] || git clone -q --depth 1 -b v2.3.0 "file://$PWD/mirrors/github.com/zxing-cpp/zxing-cpp.git" "$zxing"
mkdir -p "$out"
rm -f "bin/personalsync-$arch.apk" # so that a failure does not leave an old one
# 16 KB pages, for newer phones. checklinkname is for wlynxg/anet, which reads the
# network interfaces where Android does not let Go do so.
(cd src && go build -trimpath -buildmode=c-shared -o "$out/libpersonalsync.so" \
    -ldflags '-checklinkname=0 -s -w -extldflags "-Wl,-soname,libpersonalsync.so -Wl,-z,max-page-size=16384"' ./gui/core)
"$QT_ROOT/$qt/bin/qt-cmake" -S src/gui -B "$out/build" -G Ninja -DCMAKE_BUILD_TYPE=Release -DQT_HOST_PATH="$QT_ROOT/gcc_64" \
    -DANDROID_SDK_ROOT="$ANDROID_SDK_ROOT" -DANDROID_NDK_ROOT="$ANDROID_NDK_ROOT" -DANDROID_ABI=$abi \
    -DCORE_DIR="$out" -DZXING_SOURCE="$zxing"
cmake --build "$out/build" --target apk

# Android only updates an app that has the same signature. Give your own key
# with ANDROID_KEYSTORE and ANDROID_KEYSTORE_PASS. Otherwise a test key is made.
tools=$(ls -d "$ANDROID_SDK_ROOT"/build-tools/* | sort -V | tail -1)
key=${ANDROID_KEYSTORE:-$PWD/bin/android-test.jks}
export KEY_PASS=${ANDROID_KEYSTORE_PASS:-testtest}
if [ -z "${ANDROID_KEYSTORE:-}" ] && [ ! -f "$key" ]; then
    keytool -genkeypair -keystore "$key" -storepass:env KEY_PASS -alias test -keyalg EC -dname CN=test -validity 9999
fi
"$tools/zipalign" -f -P 16 4 "$out/build/android-build/personalsync-app.apk" "$out/aligned.apk"
"$tools/apksigner" sign --ks "$key" --ks-pass env:KEY_PASS --out "bin/personalsync-$arch.apk" "$out/aligned.apk"
rm "$out/aligned.apk"
ls -l "bin/personalsync-$arch.apk"
