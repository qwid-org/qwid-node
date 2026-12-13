#!/usr/bin/env bash
# Binds mobile/bind for iOS on a Mac with Xcode: mobile/app/ios/Frameworks/
# Qwidmobile.xcframework. NOT verified: it was written on Linux and never run.
# Needs liboqs 0.13.0 built static for iOS (device and simulator) with a
# liboqs.pc per target, and PKG_CONFIG pointing at a wrapper like
# pkg-config-android.sh that picks by GOOS/GOARCH.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
: "${PKG_CONFIG:?set PKG_CONFIG to a wrapper that answers for the iOS liboqs builds}"
cd "$repo"
env -u CGO_CFLAGS -u CGO_LDFLAGS gomobile bind -target=ios,iossimulator -iosversion 15.0 \
  -o "$repo/mobile/app/ios/Frameworks/Qwidmobile.xcframework" ./mobile/bind
