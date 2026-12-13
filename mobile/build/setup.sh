#!/usr/bin/env bash
# Installs what building QWIDChain needs into $MOBILE_SDK (default
# ~/mobile-sdk), without sudo: Flutter (stable), the Android command-line
# tools, platform, build-tools and NDK, and gomobile. Needs Java 17, curl,
# unzip, xz, git and the node's Go toolchain. Safe to run again.
#
# Afterwards: source mobile/build/env.sh
set -euo pipefail
SDK=${MOBILE_SDK:-$HOME/mobile-sdk}
FLUTTER_VERSION=${FLUTTER_VERSION:-3.50.3}
CMDLINE_TOOLS=${CMDLINE_TOOLS:-13114758}
ANDROID_PLATFORM=${ANDROID_PLATFORM:-android-36}
BUILD_TOOLS=${BUILD_TOOLS:-36.0.0}
NDK_VERSION=${NDK_VERSION:-28.2.13676358}
# The gomobile commit of go.mod's golang.org/x/mobile.
GOMOBILE_COMMIT=${GOMOBILE_COMMIT:-b994778512bb}

mkdir -p "$SDK/android/cmdline-tools" "$SDK/bin"
cd "$SDK"

if [ ! -x flutter/bin/flutter ]; then
  echo "== Flutter $FLUTTER_VERSION"
  curl -fL --retry 3 -o flutter.tar.xz \
    "https://storage.googleapis.com/flutter_infra_release/releases/stable/linux/flutter_linux_${FLUTTER_VERSION}-stable.tar.xz"
  tar xf flutter.tar.xz && rm flutter.tar.xz
fi

if [ ! -x android/cmdline-tools/latest/bin/sdkmanager ]; then
  echo "== Android command-line tools $CMDLINE_TOOLS"
  curl -fL --retry 3 -o cmdline.zip "https://dl.google.com/android/repository/commandlinetools-linux-${CMDLINE_TOOLS}_latest.zip"
  rm -rf android/cmdline-tools/latest android/cmdline-tools/cmdline-tools
  unzip -q cmdline.zip -d android/cmdline-tools && mv android/cmdline-tools/cmdline-tools android/cmdline-tools/latest && rm cmdline.zip
fi

export ANDROID_HOME="$SDK/android" ANDROID_SDK_ROOT="$SDK/android"
SM="$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager"
echo "== Android packages"
yes | "$SM" --licenses >/dev/null 2>&1 || true
"$SM" --install "platform-tools" "platforms;$ANDROID_PLATFORM" "build-tools;$BUILD_TOOLS" "ndk;$NDK_VERSION" >/dev/null

echo "== gomobile ($GOMOBILE_COMMIT)"
GOBIN="$SDK/bin" go install "golang.org/x/mobile/cmd/gomobile@$GOMOBILE_COMMIT" "golang.org/x/mobile/cmd/gobind@$GOMOBILE_COMMIT"

"$SDK/flutter/bin/flutter" config --no-analytics --android-sdk "$ANDROID_HOME" >/dev/null
"$SDK/flutter/bin/flutter" --version
echo "done: source $(dirname "$0")/env.sh"
