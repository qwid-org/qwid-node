#!/usr/bin/env bash
# Builds liboqs 0.13.0 (the commit CI pins) as a static library for each
# Android ABI into $MOBILE_SDK/liboqs/android/<abi>/. Only the signature
# schemes of the protocol's roster (oqs.ProtocolSchemes: the ones a chain can
# run, so the ones a wallet may ever need); no KEM, no OpenSSL. A library is
# rebuilt whenever it was built from another commit or with other options
# (its BUILD stamp). Run after setup.sh.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); . "$here/env.sh"
LIBOQS_VERSION=0.13.0
LIBOQS_COMMIT=21b3f8b0fadbb19e2c6a5df0f165c953ead164e1
ABIS=${ABIS:-"arm64-v8a armeabi-v7a x86_64"}
API=${ANDROID_API:-26}
src="$MOBILE_SDK/liboqs/src"; out="$MOBILE_SDK/liboqs/android"
# The roster, in liboqs's option names. mobile/core's TestRosterBuiltForPhones
# keeps this list equal to oqs.ProtocolSchemes.
ALGS="SIG_cross_rsdp_128_fast;SIG_cross_rsdp_128_small;SIG_cross_rsdp_192_fast;SIG_cross_rsdp_192_small;SIG_cross_rsdp_256_fast;SIG_cross_rsdp_256_small;SIG_cross_rsdpg_128_fast;SIG_cross_rsdpg_192_fast;SIG_cross_rsdpg_256_fast;SIG_dilithium_2;SIG_dilithium_3;SIG_dilithium_5;SIG_falcon_padded_1024;SIG_falcon_padded_512;SIG_mayo_1;SIG_mayo_2;SIG_mayo_3;SIG_mayo_5;SIG_ml_dsa_44;SIG_ml_dsa_65;SIG_ml_dsa_87;SIG_sphincs_sha2_128s_simple;SIG_sphincs_shake_128s_simple"

if [ ! -d "$src/.git" ]; then
  mkdir -p "$(dirname "$src")"
  git clone -q --depth=1 --branch "$LIBOQS_VERSION" https://github.com/open-quantum-safe/liboqs.git "$src"
fi
got=$(git -C "$src" rev-parse HEAD)
[ "$got" = "$LIBOQS_COMMIT" ] || { echo "liboqs tag $LIBOQS_VERSION is commit $got, not the pinned $LIBOQS_COMMIT" >&2; exit 1; }

for abi in $ABIS; do
  stamp="$LIBOQS_COMMIT api=$API algs=$ALGS"
  if [ -f "$out/$abi/lib/liboqs.a" ] && [ "$(cat "$out/$abi/BUILD" 2>/dev/null)" = "$stamp" ]; then echo "== $abi: built"; continue; fi
  echo "== liboqs for $abi"
  rm -rf "$src/build-$abi" "$out/$abi"
  cmake -S "$src" -B "$src/build-$abi" -GNinja \
    -DCMAKE_TOOLCHAIN_FILE="$ANDROID_NDK_HOME/build/cmake/android.toolchain.cmake" \
    -DANDROID_ABI="$abi" -DANDROID_PLATFORM="android-$API" \
    -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$out/$abi" \
    -DBUILD_SHARED_LIBS=OFF -DOQS_BUILD_ONLY_LIB=ON -DOQS_USE_OPENSSL=OFF \
    -DOQS_MINIMAL_BUILD="$ALGS" \
    -DOQS_DIST_BUILD=ON -DOQS_PERMIT_UNSUPPORTED_ARCHITECTURE=ON >/dev/null
  cmake --build "$src/build-$abi" >/dev/null
  cmake --install "$src/build-$abi" >/dev/null
  # cmake may install under lib64: one layout for the pkg-config wrapper.
  [ -d "$out/$abi/lib" ] || ln -s lib64 "$out/$abi/lib"
  echo "$stamp" > "$out/$abi/BUILD"
done
ls -l "$out"/*/lib/liboqs.a
