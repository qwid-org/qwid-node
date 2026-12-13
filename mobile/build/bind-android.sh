#!/usr/bin/env bash
# Binds mobile/bind for Android: mobile/app/android/app/libs/qwidmobile.aar
# (with its sources jar). Run after setup.sh and liboqs-android.sh.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); . "$here/env.sh"
repo=$(cd "$here/../.." && pwd)
out="$repo/mobile/app/android/app/libs"; mkdir -p "$out"
targets=${TARGETS:-android/arm64,android/arm,android/amd64}
cd "$repo"
# The node's desktop CGO flags (RocksDB, a desktop liboqs) must not leak in.
env -u CGO_CFLAGS -u CGO_LDFLAGS -u CGO_CPPFLAGS -u PKG_CONFIG_PATH \
  PKG_CONFIG="$here/pkg-config-android.sh" GOFLAGS=-buildvcs=false \
  gomobile bind -target="$targets" -androidapi "${ANDROID_API:-26}" -javapkg org.qwid.core \
    -ldflags="-s -w" -o "$out/qwidmobile.aar" ./mobile/bind
unzip -l "$out/qwidmobile.aar" | grep -E "jni/|classes.jar"
