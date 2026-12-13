#!/usr/bin/env bash
# Builds liboqs 0.13.0 (the commit CI pins) as a static library for each
# Android ABI into $MOBILE_SDK/liboqs/android/<abi>/. Signature schemes only;
# no OpenSSL. Run after setup.sh.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); . "$here/env.sh"
LIBOQS_VERSION=0.13.0
LIBOQS_COMMIT=21b3f8b0fadbb19e2c6a5df0f165c953ead164e1
ABIS=${ABIS:-"arm64-v8a armeabi-v7a x86_64"}
API=${ANDROID_API:-26}
src="$MOBILE_SDK/liboqs/src"; out="$MOBILE_SDK/liboqs/android"

if [ ! -d "$src/.git" ]; then
  mkdir -p "$(dirname "$src")"
  git clone -q --depth=1 --branch "$LIBOQS_VERSION" https://github.com/open-quantum-safe/liboqs.git "$src"
fi
got=$(git -C "$src" rev-parse HEAD)
[ "$got" = "$LIBOQS_COMMIT" ] || { echo "liboqs tag $LIBOQS_VERSION is commit $got, not the pinned $LIBOQS_COMMIT" >&2; exit 1; }

for abi in $ABIS; do
  [ -f "$out/$abi/lib/liboqs.a" ] && { echo "== $abi: built"; continue; }
  echo "== liboqs for $abi"
  cmake -S "$src" -B "$src/build-$abi" -GNinja \
    -DCMAKE_TOOLCHAIN_FILE="$ANDROID_NDK_HOME/build/cmake/android.toolchain.cmake" \
    -DANDROID_ABI="$abi" -DANDROID_PLATFORM="android-$API" \
    -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$out/$abi" \
    -DBUILD_SHARED_LIBS=OFF -DOQS_BUILD_ONLY_LIB=ON -DOQS_USE_OPENSSL=OFF \
    -DOQS_DIST_BUILD=ON -DOQS_PERMIT_UNSUPPORTED_ARCHITECTURE=ON >/dev/null
  cmake --build "$src/build-$abi" >/dev/null
  cmake --install "$src/build-$abi" >/dev/null
  # cmake may install under lib64: one layout for the pkg-config wrapper.
  [ -d "$out/$abi/lib" ] || ln -s lib64 "$out/$abi/lib"
done
ls -l "$out"/*/lib/liboqs.a
