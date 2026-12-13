#!/usr/bin/env bash
# On a Mac with Xcode and cmake: builds liboqs 0.13.0 (the commit CI pins) as
# a static library for the iPhone and for the simulator (Apple silicon and
# Intel) into $MOBILE_SDK/liboqs/ios/<device|simulator>-<arch>/. The same
# schemes as liboqs-android.sh, whose list it reads: the protocol's roster,
# no KEM, no OpenSSL. NOT verified: written on Linux and never run.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
MOBILE_SDK=${MOBILE_SDK:-$HOME/mobile-sdk}
LIBOQS_VERSION=0.13.0
LIBOQS_COMMIT=21b3f8b0fadbb19e2c6a5df0f165c953ead164e1
IOS_MIN=${IOS_MIN:-15.0}
src="$MOBILE_SDK/liboqs/src"; out="$MOBILE_SDK/liboqs/ios"
ALGS=$(sed -n 's/^ALGS="\(.*\)"$/\1/p' "$here/liboqs-android.sh")
[ -n "$ALGS" ] || { echo "no ALGS list in liboqs-android.sh" >&2; exit 1; }
command -v xcodebuild >/dev/null || { echo "needs a Mac with Xcode" >&2; exit 1; }
command -v cmake >/dev/null || { echo "needs cmake (brew install cmake)" >&2; exit 1; }

if [ ! -d "$src/.git" ]; then
  mkdir -p "$(dirname "$src")"
  git clone -q --depth=1 --branch "$LIBOQS_VERSION" https://github.com/open-quantum-safe/liboqs.git "$src"
fi
got=$(git -C "$src" rev-parse HEAD)
[ "$got" = "$LIBOQS_COMMIT" ] || { echo "liboqs tag $LIBOQS_VERSION is commit $got, not the pinned $LIBOQS_COMMIT" >&2; exit 1; }

# name : the toolchain's PLATFORM (liboqs's .CMake/apple.cmake)
for target in device-arm64:OS64 simulator-arm64:SIMULATORARM64 simulator-x86_64:SIMULATOR64; do
  name=${target%%:*}; platform=${target##*:}
  stamp="$LIBOQS_COMMIT ios=$IOS_MIN platform=$platform algs=$ALGS"
  if [ -f "$out/$name/lib/liboqs.a" ] && [ "$(cat "$out/$name/BUILD" 2>/dev/null)" = "$stamp" ]; then echo "== $name: built"; continue; fi
  echo "== liboqs for $name"
  rm -rf "$src/build-ios-$name" "$out/$name"
  cmake -S "$src" -B "$src/build-ios-$name" \
    -DCMAKE_TOOLCHAIN_FILE="$src/.CMake/apple.cmake" -DPLATFORM="$platform" -DDEPLOYMENT_TARGET="$IOS_MIN" \
    -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$out/$name" \
    -DBUILD_SHARED_LIBS=OFF -DOQS_BUILD_ONLY_LIB=ON -DOQS_USE_OPENSSL=OFF \
    -DOQS_MINIMAL_BUILD="$ALGS" \
    -DOQS_DIST_BUILD=ON -DOQS_PERMIT_UNSUPPORTED_ARCHITECTURE=ON >/dev/null
  cmake --build "$src/build-ios-$name" -j >/dev/null
  cmake --install "$src/build-ios-$name" >/dev/null
  echo "$stamp" > "$out/$name/BUILD"
done
ls -l "$out"/*/lib/liboqs.a
