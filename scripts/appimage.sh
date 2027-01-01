#!/bin/bash
# Makes an AppImage in bin/packages: one file with its own Qt, for systems from 2022
# or later. In an Ubuntu 22.04 container, and after tor-library.sh:
#   docker run --rm -v "$PWD:/src" -w /src ubuntu:22.04 scripts/appimage.sh
# It installs and fetches what that needs. QT_ROOT can be the folder of a Qt 6.8.3.
set -euo pipefail
cd "$(dirname "$0")/.."
export DEBIAN_FRONTEND=noninteractive GOTOOLCHAIN=local GOFLAGS=-buildvcs=false PATH=/opt/go/bin:$PATH
apt-get -qq update
apt-get -qq install -y --no-install-recommends ca-certificates curl git g++ make cmake pkgconf python3-pip squashfs-tools patchelf libgl-dev libegl-dev \
    libpipewire-0.3-dev libvpx-dev libxkbcommon-dev libxkbcommon-x11-0 libxcb-cursor0 libxcb-icccm4 libxcb-image0 libxcb-keysyms1 libxcb-render-util0 \
    libxcb-shape0 libxcb-xinerama0 libxcb-xkb1 libx11-xcb1 libfontconfig1 libdbus-1-3 libglib2.0-0 libwayland-client0 libwayland-cursor0 libwayland-egl1 \
    libpulse0 libxrandr2 libva2 libva-drm2 libva-x11-2 >/dev/null
fetch() { # URL SHA256 FILE
    curl -fsSL -o "$3" "$1"
    echo "$2  $3" | sha256sum -c --quiet -
}
work=$(mktemp -d)
if ! command -v go >/dev/null; then
    fetch https://go.dev/dl/go1.26.12.linux-amd64.tar.gz 625e6b3f7170876645a980a9c5813c1bba8b3182ba2d06f002b8dcbb599b9f1f "$work/go.tar.gz"
    tar -C /opt -xzf "$work/go.tar.gz"
fi
if [ -z "${QT_ROOT:-}" ]; then
    pip3 -q install aqtinstall==3.3.0
    python3 -m aqt install-qt linux desktop 6.8.3 linux_gcc_64 -m qtmultimedia -O /opt/qt >/dev/null
    QT_ROOT=/opt/qt/6.8.3/gcc_64
fi
git -c advice.detachedHead=false clone -q --depth 1 -b v2.3.0 https://github.com/zxing-cpp/zxing-cpp "$work/zxing"
[ "$(git -C "$work/zxing" rev-parse HEAD)" = d6068bcebeb8fd9f0d35a99b00d202be86a14dbe ]
fetch https://github.com/AppImage/type2-runtime/releases/download/20251108/runtime-x86_64 2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d "$work/runtime"

rm -rf bin/gui-build
make build app QT_FLAGS="-DCMAKE_PREFIX_PATH=$QT_ROOT -DZXING_SOURCE=$work/zxing"
version=$(bin/kothawoc version)

# All in the places where Qt's libraries look for each other.
dir=$work/dir usr=$work/dir/usr
mkdir -p "$usr"/{bin,lib,plugins,qml/QtQuick,translations}
cp bin/kothawoc bin/kothawoc-app "$usr/bin/"
cp bin/libkothawoc.so "$usr/lib/"
printf '[Paths]\nPrefix = ..\n' >"$usr/bin/qt.conf"
for p in platforms platformthemes platforminputcontexts imageformats iconengines multimedia networkinformation tls xcbglintegrations \
    wayland-decoration-client wayland-graphics-integration-client wayland-shell-integration; do
    cp -r "$QT_ROOT/plugins/$p" "$usr/plugins/"
done
rm -f "$usr"/plugins/platforms/libq{eglfs,linuxfb,minimalegl,vkkhrdisplay,vnc}.so "$usr/plugins/platformthemes/libqgtk3.so" "$usr/plugins/imageformats/libqpdf.so"
cp -r "$QT_ROOT"/qml/{QtCore,QtMultimedia,QtQml} "$usr/qml/"
cp "$QT_ROOT"/qml/QtQuick/{qmldir,*.so,*.qmltypes} "$usr/qml/QtQuick/"
for m in Controls Dialogs Effects Layouts Shapes Templates Window; do cp -r "$QT_ROOT/qml/QtQuick/$m" "$usr/qml/QtQuick/"; done
cp "$QT_ROOT"/translations/qtbase_{ar,de,es,fr,it,nl,ru,zh_CN}.qm "$usr/translations/" 2>/dev/null || true
find "$usr" \( -name '*.debug' -o -name '*.qmltypes' -o -name objects-RelWithDebInfo \) -prune -exec rm -rf {} +

# The libraries that these need: all of Qt's, and of the system's only those that
# are not always there. The rest, such as OpenGL and PipeWire, have to fit the system.
libraries() { # FOLDER TO SEARCH AS WELL. ldd fails when one file is no program.
    find "$usr" -type f \( -name '*.so*' -o -path '*/bin/koth*' \) -print0 | LD_LIBRARY_PATH=$1 xargs -0 ldd 2>/dev/null || :
}
while :; do
    new=$(libraries "$QT_ROOT/lib" |
        awk '$2 == "=>" && $3 ~ "^/" { print $3 }' | sort -u | while read -r f; do
        n=${f##*/}
        [ -e "$usr/lib/$n" ] && continue
        case $f in
        "$QT_ROOT"/*) echo "$f" ;;
        *) case $n in libvpx.so* | libxcb-cursor.so* | libxcb-icccm.so* | libxcb-image.so* | libxcb-keysyms.so* | libxcb-render-util.so* | libxcb-shape.so* | libxcb-render.so* | libxcb-util.so* | libxcb-xinerama.so*) echo "$f" ;; esac ;;
        esac
    done)
    [ -n "$new" ] || break
    for f in $new; do cp -L "$f" "$usr/lib/"; done
done
strip --strip-unneeded "$usr"/bin/kothawoc* "$usr/lib/libkothawoc.so"
patchelf --set-rpath '$ORIGIN' "$usr"/lib/{libkothawoc,libvpx,libxcb}* # Qt's know already where to look
# Every library has to be found, and those that are in here have to be used from here.
libraries '' | awk -v usr="$usr" '
    /not found/ { print; bad = 1 }
    $2 == "=>" && $3 ~ "^/" && index($3, usr) != 1 { n = $3; sub(".*/", "", n); if (system("test -e " usr "/lib/" n) == 0) { print "not from here: " $0; bad = 1 } }
    END { exit bad }'

cp -r LICENSE LICENSES README.md "$dir/"
sed 's|^Exec=.*|Exec=kothawoc-app %u|' src/packaging/kothawoc.desktop >"$dir/kothawoc.desktop"
cp src/packaging/kothawoc.svg "$dir/" && ln -s kothawoc.svg "$dir/.DirIcon"
cat >"$dir/AppRun" <<'R'
#!/bin/sh
# Without arguments the window, otherwise the command: ./FILE help
here=$(dirname "$(readlink -f "$0")")
case ${1-} in
'' | tel:* | -*) exec "$here/usr/bin/kothawoc-app" "$@" ;;
*) exec "$here/usr/bin/kothawoc" "$@" ;;
esac
R
chmod +x "$dir/AppRun"
mksquashfs "$dir" "$work/fs" -root-owned -noappend -comp zstd -Xcompression-level 19 -quiet -no-progress
mkdir -p bin/packages
out=bin/packages/kothawoc-$version-x86_64.AppImage
cat "$work/runtime" "$work/fs" >"$out"
chmod +x "$out"
ls -l bin/packages
