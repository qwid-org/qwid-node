#!/usr/bin/env bash
# Packs the built QWIDChain.app (flutter build macos --release) into
# mobile/app/build/package/QWIDChain-<version>-macos.dmg, with a link to the
# Applications folder. MACOS_SIGN_IDENTITY names a "Developer ID Application"
# certificate in the keychain; without it the program is signed ad hoc and
# macOS blocks its first start until the user allows it.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); app="$here/../../app"
version=$(sed -nE 's/^version: ([0-9.]+).*/\1/p' "$app/pubspec.yaml")
built="$app/build/macos/Build/Products/Release/QWIDChain.app"
identity=${MACOS_SIGN_IDENTITY:--}
out="$app/build/package"; mkdir -p "$out"
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
mkdir "$work/disk"
ditto "$built" "$work/disk/QWIDChain.app"
packed="$work/disk/QWIDChain.app"

# The hardened runtime keeps debuggers and planted libraries out.
rights="$work/rights.plist"; cp "$app/macos/Runner/Release.entitlements" "$rights"
stamp=(--timestamp)
if [ "$identity" = - ]; then
  # It takes libraries of the program's own team only, and an ad-hoc signature
  # names no team: the program's own would be refused.
  /usr/libexec/PlistBuddy -c "Add :com.apple.security.cs.disable-library-validation bool true" "$rights"
  stamp=(--timestamp=none)
fi
# From the inside out.
for f in "$packed"/Contents/Frameworks/*; do
  codesign --force --sign "$identity" --options runtime "${stamp[@]}" "$f"
done
codesign --force --sign "$identity" --options runtime "${stamp[@]}" --entitlements "$rights" "$packed"
codesign --verify --deep --strict "$packed"

ln -s /Applications "$work/disk/Applications"
dmg="$out/QWIDChain-$version-macos.dmg"
# hdiutil fails now and then with "Resource busy".
for try in 1 2 3; do
  if hdiutil create -volname QWIDChain -srcfolder "$work/disk" -fs HFS+ -format UDZO -ov "$dmg"; then break; fi
  [ "$try" -lt 3 ] || exit 1
  sleep 5
done
if [ "$identity" != - ]; then codesign --sign "$identity" --timestamp "$dmg"; fi
echo "$dmg"
