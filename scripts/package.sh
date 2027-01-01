#!/bin/bash
# Builds Kothawoc and makes a package for the distribution that this runs on, in
# bin/packages. It installs what that needs, as root, so use a container:
#   docker run --rm -v "$PWD:/src" -w /src debian:13 scripts/package.sh
# The Tor library (make tor) has to be there already. Without Go 1.26, Go fetches it.
set -euo pipefail
cd "$(dirname "$0")/.."
. /etc/os-release
export GOTOOLCHAIN=auto GOFLAGS=-buildvcs=false DEBIAN_FRONTEND=noninteractive
case $ID in
debian | ubuntu)
    apt-get -qq update
    apt-get -qq install -y --no-install-recommends ca-certificates golang-go g++ make cmake pkgconf dpkg-dev fakeroot \
        qt6-base-dev qt6-declarative-dev qt6-l10n-tools qt6-multimedia-dev libzxing-dev libvpx-dev libxkbcommon-dev libpipewire-0.3-dev >/dev/null
    ;;
fedora)
    dnf -q -y install golang gcc-c++ make cmake pkgconf rpm-build qt6-qtbase-devel qt6-qtdeclarative-devel qt6-qttools-devel \
        qt6-qtmultimedia-devel zxing-cpp-devel libvpx-devel libxkbcommon-devel pipewire-devel >/dev/null
    ;;
arch)
    pacman -Syu --noconfirm --needed go gcc make cmake pkgconf fakeroot binutils debugedit qt6-base qt6-declarative qt6-tools qt6-multimedia \
        zxing-cpp libvpx libxkbcommon pipewire >/dev/null
    ;;
*)
    echo "not prepared for $ID" >&2
    exit 1
    ;;
esac
[ -f "third_party/go-arti/lib/linux_$(go env GOARCH)/libarti_ffi.a" ] || { echo 'run "make tor" first' >&2; exit 1; }
make build app
ldd bin/kothawoc-app | grep -q ZXing || { echo "built without the camera" >&2; exit 1; }

version=$(bin/kothawoc version) arch=$(uname -m) out=$PWD/bin/packages
mkdir -p "$out"
case $ID in
debian | ubuntu)
    mv "$(scripts/deb.sh)" "$out/kothawoc-$version-$ID$VERSION_ID-$(dpkg --print-architecture).deb"
    ;;
fedora)
    top=$(mktemp -d)
    rpmbuild -bb --quiet --define "_topdir $top" --define "source $PWD" --define "version_ ${version//-/\~}" src/packaging/kothawoc.spec
    mv "$top"/RPMS/*/*.rpm "$out/kothawoc-$version-fedora$VERSION_ID-$arch.rpm"
    ;;
arch)
    # makepkg does not run as root.
    top=$(mktemp -d)
    cp src/packaging/PKGBUILD "$top/"
    chown -R nobody "$top"
    (cd "$top" && SOURCE=$OLDPWD VERSION=${version//-/} HOME=$top PKGEXT=.pkg.tar.zst setpriv --reuid=nobody --clear-groups makepkg --nodeps)
    mv "$top"/*.pkg.tar.zst "$out/kothawoc-$version-arch-$arch.pkg.tar.zst"
    ;;
esac
ls -l "$out"
