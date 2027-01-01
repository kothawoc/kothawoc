#!/bin/bash
# Builds the Android app: scripts/android.sh arm64|amd64
# Needs ANDROID_SDK_ROOT, ANDROID_NDK_ROOT, and QT_ROOT, the folder with
# gcc_64 and android_arm64_v8a or android_x86_64. "make mirror" brings ZXing
# and libvpx.
set -euo pipefail
cd "$(dirname "$0")/.."
arch=$1 api=28
case $arch in
arm64) abi=arm64-v8a qt=android_arm64_v8a cc=aarch64-linux-android vpx=arm64-android-gcc ;;
amd64) abi=x86_64 qt=android_x86_64 cc=x86_64-linux-android vpx=generic-gnu ;;
*) echo "arm64 or amd64" >&2; exit 2 ;;
esac
out=$PWD/bin/android-$arch zxing=$PWD/bin/zxing-cpp
export GOOS=android GOARCH=$arch CGO_ENABLED=1
ndk=$ANDROID_NDK_ROOT/toolchains/llvm/prebuilt/linux-x86_64/bin
export CC=$ndk/$cc$api-clang
[ -f third_party/go-arti/lib/android_$arch/libarti_ffi.a ] || make -C third_party/go-arti lib ANDROID_API=$api
[ -d "$zxing" ] || git clone -q --depth 1 -b v2.3.0 "file://$PWD/mirrors/github.com/zxing-cpp/zxing-cpp.git" "$zxing"
mkdir -p "$out"
# For pictures of screens. Without assembler for amd64, which only the emulator uses.
if [ ! -f "$out/vpx-1.17.0/lib/libvpx.a" ]; then
    rm -rf "$out/vpx-src" "$out/vpx-build"
    git clone -q --depth 1 -b v1.17.0 "file://$PWD/mirrors/github.com/webmproject/libvpx.git" "$out/vpx-src"
    mkdir "$out/vpx-build"
    (cd "$out/vpx-build" && export CXX=$CC++ LD=$CC AS=$CC AR=$ndk/llvm-ar NM=$ndk/llvm-nm STRIP=$ndk/llvm-strip &&
        ../vpx-src/configure --target=$vpx --prefix="$out/vpx-1.17.0" --enable-pic --disable-vp9 --disable-examples --disable-tools \
            --disable-docs --disable-unit-tests --disable-webm-io --disable-libyuv --enable-realtime-only &&
        make -j"$(nproc)" install) >"$out/vpx.log" 2>&1 || { tail "$out/vpx.log" >&2; exit 1; }
fi
export CGO_CFLAGS="-O2 -I$out/vpx-1.17.0/include" CGO_LDFLAGS="-O2 -L$out/vpx-1.17.0/lib"
rm -f "bin/personalsync-$arch.apk" # so that a failure does not leave an old one
# 16 KB pages, for newer phones. checklinkname is for wlynxg/anet, which reads the
# network interfaces where Android does not let Go do so.
(cd src && go build -trimpath -buildmode=c-shared -o "$out/libpersonalsync.so" \
    -ldflags '-checklinkname=0 -s -w -extldflags "-Wl,-soname,libpersonalsync.so -Wl,-z,max-page-size=16384"' ./gui/core)
# Qt's build file would leave out all languages but English.
rm -rf "$out/package"
cp -a src/gui/android "$out/package"
languages=$(cd src/gui/android/res && printf ", '%s'" values-??)
sed "s/resConfig \"en\"/resConfigs 'en'${languages//values-/}/" "$QT_ROOT/$qt/src/android/templates/build.gradle" >"$out/package/build.gradle"
grep -q resConfigs "$out/package/build.gradle"
"$QT_ROOT/$qt/bin/qt-cmake" -S src/gui -B "$out/build" -G Ninja -DCMAKE_BUILD_TYPE=Release -DQT_HOST_PATH="$QT_ROOT/gcc_64" \
    -DANDROID_SDK_ROOT="$ANDROID_SDK_ROOT" -DANDROID_NDK_ROOT="$ANDROID_NDK_ROOT" -DANDROID_ABI=$abi \
    -DCORE_DIR="$out" -DPACKAGE_DIR="$out/package" -DZXING_SOURCE="$zxing"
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
