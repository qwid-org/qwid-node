#!/usr/bin/env bash
# Builds liboqs 0.13.0 (the commit CI pins) as a static, position independent
# library for the desktop system it runs on - Linux, macOS (arm64 and x86_64)
# or Windows (an MSYS2 UCRT64 shell) - into
# $MOBILE_SDK/liboqs/desktop/<os>-<arch>/. Only the signature schemes of the
# protocol's roster, as liboqs-android.sh; no KEM, no OpenSSL. A library is
# rebuilt whenever it was built from another commit or with other options
# (its BUILD stamp). Needs git, cmake, ninja, a C compiler and Go. Then:
# bind-desktop.sh.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); . "$here/env.sh"
LIBOQS_VERSION=0.13.0
LIBOQS_COMMIT=21b3f8b0fadbb19e2c6a5df0f165c953ead164e1
MACOS_MIN=12.0
# The roster, in liboqs's option names. mobile/core's TestRosterBuiltForDesktop
# keeps this list equal to oqs.ProtocolSchemes.
ALGS="SIG_cross_rsdp_128_fast;SIG_cross_rsdp_128_small;SIG_cross_rsdp_192_fast;SIG_cross_rsdp_192_small;SIG_cross_rsdp_256_fast;SIG_cross_rsdp_256_small;SIG_cross_rsdpg_128_fast;SIG_cross_rsdpg_192_fast;SIG_cross_rsdpg_256_fast;SIG_dilithium_2;SIG_dilithium_3;SIG_dilithium_5;SIG_falcon_padded_1024;SIG_falcon_padded_512;SIG_mayo_1;SIG_mayo_2;SIG_mayo_3;SIG_mayo_5;SIG_ml_dsa_44;SIG_ml_dsa_65;SIG_ml_dsa_87;SIG_sphincs_sha2_128s_simple;SIG_sphincs_shake_128s_simple"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=macos ;;
  MINGW* | MSYS*) os=windows; export CC=gcc ;;
  *) echo "liboqs-desktop: unknown system $(uname -s)" >&2; exit 1 ;;
esac
src="$MOBILE_SDK/liboqs/src"; out="$MOBILE_SDK/liboqs/desktop"
# cmake is a native program on Windows: it needs C:/... paths.
if [ "$os" = windows ]; then src=$(cygpath -m "$src"); out=$(cygpath -m "$out"); fi

if [ ! -d "$src/.git" ]; then
  mkdir -p "$(dirname "$src")"
  git clone -q --depth=1 --branch "$LIBOQS_VERSION" https://github.com/open-quantum-safe/liboqs.git "$src"
fi
got=$(git -C "$src" rev-parse HEAD)
[ "$got" = "$LIBOQS_COMMIT" ] || { echo "liboqs tag $LIBOQS_VERSION is commit $got, not the pinned $LIBOQS_COMMIT" >&2; exit 1; }

# quiet <command>...: its output is shown only when it fails - ninja prints
# the compiler's errors on stdout.
log=$(mktemp); trap 'rm -f "$log"' EXIT
quiet() { "$@" >"$log" 2>&1 || { cat "$log" >&2; echo "liboqs-desktop: failed: $*" >&2; exit 1; }; }

# build <os>-<arch> [cmake options]
build() {
  local name=$1; shift
  local options=(-DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF -DCMAKE_POSITION_INDEPENDENT_CODE=ON
    -DOQS_BUILD_ONLY_LIB=ON -DOQS_USE_OPENSSL=OFF -DOQS_DIST_BUILD=ON -DOQS_MINIMAL_BUILD="$ALGS" "$@")
  local stamp="$LIBOQS_COMMIT ${options[*]}"
  if [ -f "$out/$name/lib/liboqs.a" ] && [ "$(cat "$out/$name/BUILD" 2>/dev/null)" = "$stamp" ]; then echo "== $name: built"; return; fi
  echo "== liboqs for $name"
  rm -rf "$src/build-desktop-$name" "$out/$name"
  quiet cmake -S "$src" -B "$src/build-desktop-$name" -GNinja \
    -DCMAKE_INSTALL_PREFIX="$out/$name" -DCMAKE_INSTALL_LIBDIR=lib "${options[@]}"
  quiet cmake --build "$src/build-desktop-$name"
  quiet cmake --install "$src/build-desktop-$name"
  echo "$stamp" > "$out/$name/BUILD"
}

if [ "$os" = macos ]; then
  # Both kinds of Mac, whichever this one is: cmake is told it cross-builds.
  for target in arm64:arm64 amd64:x86_64; do
    arch=${target%%:*}; cpu=${target##*:}
    build "$os-$arch" \
      -DCMAKE_SYSTEM_NAME=Darwin -DCMAKE_SYSTEM_PROCESSOR="$cpu" \
      -DCMAKE_OSX_ARCHITECTURES="$cpu" -DCMAKE_OSX_DEPLOYMENT_TARGET="$MACOS_MIN"
  done
else
  arch=$(go env GOHOSTARCH)
  build "$os-$arch"
fi
ls -l "$out"/"$os"-*/lib/liboqs.a
