#!/usr/bin/env bash
# Opens an Android emulator window with the QWIDChain app, talking to a QWID
# API on this machine's port 8091 (cmd/api; the emulator reaches it as
# 10.0.2.2). The emulated phone keeps its data between runs; its screen-lock
# PIN is 1234. Close the emulator window to stop it.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); . "$here/env.sh"
IMG="system-images;android-34;default;x86_64"; AVD=qwidchain
SM="$ANDROID_HOME/cmdline-tools/latest/bin"
[ -d "$ANDROID_HOME/emulator" ] && [ -d "$ANDROID_HOME/system-images/android-34" ] || yes | "$SM/sdkmanager" emulator "$IMG" >/dev/null
export ANDROID_AVD_HOME="$MOBILE_SDK/avd"; mkdir -p "$ANDROID_AVD_HOME"
"$SM/avdmanager" list avd -c | grep -qx "$AVD" || echo no | "$SM/avdmanager" create avd -n "$AVD" -k "$IMG" -d pixel_6 >/dev/null
[ -f "$here/../app/android/app/libs/qwidmobile.aar" ] || { "$here/liboqs-android.sh"; "$here/bind-android.sh"; }
curl -fsS -m 5 localhost:8091/v1/health >/dev/null || echo "WARNING: no QWID API on localhost:8091 - the app will say the server cannot be reached" >&2
if ! adb devices | grep -q "^emulator-"; then
  nohup "$ANDROID_HOME/emulator/emulator" -avd "$AVD" -no-audio -no-boot-anim -gpu swiftshader_indirect -no-snapshot >"$MOBILE_SDK/emulator-ui.log" 2>&1 &
fi
adb wait-for-device
until [ "$(adb shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do sleep 2; done
adb shell locksettings set-pin 1234 >/dev/null 2>&1 || true   # the wallet needs a screen lock
cd "$here/../app"
flutter build apk --debug --dart-define=QWID_API=http://10.0.2.2:8091
adb install -r build/app/outputs/flutter-apk/app-debug.apk
# Right after an install the package manager may not know the activity yet
# ("Activity class ... does not exist"): try for a few seconds.
for _ in 1 2 3 4 5 6; do
  out=$(adb shell am start -n org.qwid.qwidchain/.MainActivity 2>&1)
  case "$out" in *Error*) sleep 2;; *) echo "$out"; exit 0;; esac
done
echo "$out" >&2; exit 1
