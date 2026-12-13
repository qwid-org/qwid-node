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
# Its own emulator on its own port: an emulator the user has open (run-emulator.sh,
# usually emulator-5554) is never touched.
EPORT=${QWID_EMU_PORT:-5580}; S=emulator-$EPORT
if adb devices | grep -q "^$S\b"; then echo "an emulator already runs on port $EPORT (QWID_EMU_PORT=<even port> for another)" >&2; exit 1; fi
"$ANDROID_HOME/emulator/emulator" -avd "$AVD" -port "$EPORT" -no-window -no-audio -no-boot-anim -gpu swiftshader_indirect -no-snapshot -wipe-data >"$MOBILE_SDK/emulator.log" 2>&1 &
emu=$!; pin=
trap '[ -n "$pin" ] && kill $pin 2>/dev/null; adb -s $S emu kill >/dev/null 2>&1 || true; kill $emu 2>/dev/null || true' EXIT
adb -s $S wait-for-device
until [ "$(adb -s $S shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do sleep 2; done
# A fresh device each run (-wipe-data): one that boots with a PIN set shows its
# lock screen and the test never comes to the front.
adb -s $S shell locksettings set-pin 1234 >/dev/null 2>&1 || true   # the wallet needs a screen lock
# The phrase vault's key works only after the device's lock check, which is a
# system prompt: type the PIN whenever that prompt is in front.
( while sleep 1; do
    f=$(adb -s $S shell dumpsys window 2>/dev/null | grep -m1 mCurrentFocus || true)
    case "$f" in *BiometricPrompt*|*ConfirmDeviceCredential*|*ConfirmLock*) adb -s $S shell input text 1234; adb -s $S shell input keyevent 66;; esac
  done ) & pin=$!
cd "$here/../app"
flutter test integration_test -d $S --dart-define=QWID_API=http://10.0.2.2:$PORT
