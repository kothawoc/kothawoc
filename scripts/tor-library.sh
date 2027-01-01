#!/bin/bash
# Builds the Tor library in an AlmaLinux 8 container, so that it can be linked on
# all newer systems. It installs what that needs, as root:
#   docker run --rm -v "$PWD:/src" -w /src almalinux:8 scripts/tor-library.sh
set -euo pipefail
cd "$(dirname "$0")/.."
dnf -q -y install gcc gcc-c++ make golang binutils >/dev/null
export GOTOOLCHAIN=auto GOFLAGS=-buildvcs=false PATH=$HOME/.cargo/bin:$PATH
command -v cargo >/dev/null || curl --proto '=https' -sSf https://sh.rustup.rs | sh -s -- -y -q --profile minimal --default-toolchain 1.94.1
make tor
