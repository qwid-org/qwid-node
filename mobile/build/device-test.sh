#!/usr/bin/env bash
# Runs mobile/app/integration_test on an Android emulator (needs KVM) against
# a QWID API on this machine's port 8091 (cmd/api; the emulator reaches it as
# 10.0.2.2). The test reads from the API and submits nothing.
# First use installs the emulator and one system image (about 2 GB).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); . "$here/env.sh"
IMG="system-images;android-34;default;x86_64"; AVD=qwidtest
SM="$ANDROID_HOME/cmdline-tools/latest/bin"
[ -d "$ANDROID_HOME/emulator" ] && [ -d "$ANDROID_HOME/system-images/android-34" ] || yes | "$SM/sdkmanager" emulator "$IMG" >/dev/null
export ANDROID_AVD_HOME="$MOBILE_SDK/avd"; mkdir -p "$ANDROID_AVD_HOME"
"$SM/avdmanager" list avd -c | grep -qx "$AVD" || echo no | "$SM/avdmanager" create avd -n "$AVD" -k "$IMG" -d pixel_6 >/dev/null
PORT=${QWID_API_PORT:-8091}   # QWID_API_PORT=<port>: an API on another local port
curl -fsS -m 5 localhost:$PORT/v1/validators >/dev/null || { echo "no QWID API with the staking routes on localhost:$PORT (go run ./cmd/api)" >&2; exit 1; }
"$ANDROID_HOME/emulator/emulator" -avd "$AVD" -no-window -no-audio -no-boot-anim -gpu swiftshader_indirect -no-snapshot -wipe-data >"$MOBILE_SDK/emulator.log" 2>&1 &
emu=$!; trap 'adb emu kill >/dev/null 2>&1 || true; kill $emu 2>/dev/null || true' EXIT
adb wait-for-device
until [ "$(adb shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do sleep 2; done
# A fresh device each run (-wipe-data): one that boots with a PIN set shows its
# lock screen and the test never comes to the front.
adb shell locksettings set-pin 1234 >/dev/null 2>&1 || true   # the wallet needs a screen lock
cd "$here/../app"
flutter test integration_test -d emulator-5554 --dart-define=QWID_API=http://10.0.2.2:$PORT
