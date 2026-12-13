#!/usr/bin/env bash
# On a Mac with Xcode and Go: binds mobile/bind for the iPhone and the
# simulator into mobile/app/ios/QwidCore/Qwidmobile.xcframework, which the
# Runner project links through the local Swift package beside it. Run after
# liboqs-ios.sh. NOT verified: written on Linux and never run.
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
ls "$out"
