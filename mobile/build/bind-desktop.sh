#!/usr/bin/env bash
# Builds mobile/desktop, the wallet core as the C shared library the desktop
# app loads, for the system it runs on:
#   mobile/app/native/linux/libqwidcore.so
#   mobile/app/native/macos/libqwidcore.dylib  (arm64 and x86_64, macOS 12 on)
#   mobile/app/native/windows/qwidcore.dll     (from an MSYS2 UCRT64 shell)
# Run after liboqs-desktop.sh. Needs Go, a C compiler and pkg-config.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); . "$here/env.sh"
repo=$(cd "$here/../.." && pwd)
extld=""
case "$(uname -s)" in
  Linux) os=linux; lib=libqwidcore.so ;;
  Darwin) os=macos; lib=libqwidcore.dylib ;;
  # One file: the compiler's own libraries are linked into the dll.
  MINGW* | MSYS*) os=windows; lib=qwidcore.dll; extld="-extldflags=-static"; export CC=gcc ;;
  *) echo "bind-desktop: unknown system $(uname -s)" >&2; exit 1 ;;
esac
oqs="$MOBILE_SDK/liboqs/desktop"
if [ "$os" = windows ]; then oqs=$(cygpath -m "$oqs"); fi
cd "$repo"
out="mobile/app/native/$os"; mkdir -p "$out"
rm -f "$out/$lib"

# build <arch> <file>
build() {
  local pc="$oqs/$os-$1/lib/pkgconfig"
  [ -f "$pc/liboqs.pc" ] || { echo "no liboqs at $oqs/$os-$1 - run liboqs-desktop.sh" >&2; exit 1; }
  # Only the liboqs built for this: the node's CGO flags (RocksDB, a desktop
  # liboqs) must not leak in, nor a liboqs installed on the system.
  env -u CGO_CFLAGS -u CGO_LDFLAGS -u CGO_CPPFLAGS -u PKG_CONFIG_PATH \
    PKG_CONFIG_LIBDIR="$pc" CGO_ENABLED=1 GOARCH="$1" GOFLAGS=-buildvcs=false \
    go build -buildmode=c-shared -trimpath -ldflags "-s -w $extld" -o "$2" ./mobile/desktop
}

if [ "$os" = macos ]; then
  tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
  export MACOSX_DEPLOYMENT_TARGET=12.0
  CC="clang -arch arm64" build arm64 "$tmp/arm64.dylib"
  CC="clang -arch x86_64" build amd64 "$tmp/amd64.dylib"
  lipo -create "$tmp/arm64.dylib" "$tmp/amd64.dylib" -output "$out/$lib"
else
  arch=$(go env GOHOSTARCH)
  build "$arch" "$out/$lib"
  rm -f "$out/${lib%.*}.h" # cgo's header: the app declares the two functions itself
fi
ls -l "$out/$lib"
