#!/usr/bin/env bash
# On a Mac with Xcode and Go: binds mobile/bind for the iPhone and the
# simulator into mobile/app/ios/QwidCore/Qwidmobile.xcframework, which the
# Runner project links through the local Swift package beside it. Run after
# liboqs-ios.sh.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
export MOBILE_SDK=${MOBILE_SDK:-$HOME/mobile-sdk}
# The gomobile commit of go.mod's golang.org/x/mobile (as setup.sh).
GOMOBILE_COMMIT=${GOMOBILE_COMMIT:-b994778512bb}
command -v xcodebuild >/dev/null || { echo "needs a Mac with Xcode" >&2; exit 1; }
mkdir -p "$MOBILE_SDK/bin"; export PATH="$MOBILE_SDK/bin:$PATH"
if [ ! -x "$MOBILE_SDK/bin/gomobile" ]; then
  GOBIN="$MOBILE_SDK/bin" go install "golang.org/x/mobile/cmd/gomobile@$GOMOBILE_COMMIT" "golang.org/x/mobile/cmd/gobind@$GOMOBILE_COMMIT"
fi
out="$repo/mobile/app/ios/QwidCore/Qwidmobile.xcframework"
rm -rf "$out"
cd "$repo"
# The node's desktop CGO flags (RocksDB, a desktop liboqs) must not leak in.
env -u CGO_CFLAGS -u CGO_LDFLAGS -u CGO_CPPFLAGS -u PKG_CONFIG_PATH \
  PKG_CONFIG="$here/pkg-config-ios.sh" GOFLAGS=-buildvcs=false \
  gomobile bind -target=ios,iossimulator -iosversion "${IOS_MIN:-15.0}" \
    -ldflags="-s -w" -o "$out" ./mobile/bind

# gomobile makes a static framework: cgo's -loqs is not in it, so liboqs's
# symbols are undefined there and the app's link would fail. Put each
# target's liboqs.a into its slice of the framework binary.
oqs="$MOBILE_SDK/liboqs/ios"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
merge() { # <framework binary> <kind: device|simulator>
  local bin=$1 kind=$2 parts=() arch
  for arch in $(lipo -archs "$bin"); do
    lib="$oqs/$kind-$arch/lib/liboqs.a"
    [ -f "$lib" ] || { echo "no liboqs at $lib - run liboqs-ios.sh" >&2; exit 1; }
    lipo "$bin" -thin "$arch" -output "$tmp/go-$kind-$arch.a" 2>/dev/null || cp "$bin" "$tmp/go-$kind-$arch.a"
    libtool -static -no_warning_for_no_symbols -o "$tmp/$kind-$arch.a" "$tmp/go-$kind-$arch.a" "$lib"
    parts+=("$tmp/$kind-$arch.a")
  done
  lipo -create "${parts[@]}" -output "$bin"
  for arch in $(lipo -archs "$bin"); do
    nm -arch "$arch" "$bin" 2>/dev/null | grep ' T _OQS_SIG_new$' >/dev/null || { echo "liboqs not in the $arch slice of $bin" >&2; exit 1; }
  done
}
merge "$out/ios-arm64/Qwidmobile.framework/Qwidmobile" device
merge "$out/ios-arm64_x86_64-simulator/Qwidmobile.framework/Qwidmobile" simulator
ls "$out"
