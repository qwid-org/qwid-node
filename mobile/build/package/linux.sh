#!/usr/bin/env bash
# Packs the built bundle (flutter build linux --release) into
# mobile/app/build/package/: QWIDChain-<version>-linux-x64.deb, which installs
# into /opt/qwidchain, and QWIDChain-<version>-linux-x64.tar.gz, the same bundle.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); app="$here/../../app"
version=$(sed -nE 's/^version: ([0-9.]+).*/\1/p' "$app/pubspec.yaml")
out="$app/build/package"; mkdir -p "$out"
name="QWIDChain-$version-linux-x64"
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
umask 022

root="$work/deb"; mkdir -p "$root/opt" "$root/usr/bin" "$root/DEBIAN"
cp -r "$app/build/linux/x64/release/bundle" "$root/opt/qwidchain"
# It serves Android code only and wants a Java machine.
rm -f "$root/opt/qwidchain/lib/libdartjni.so"
chmod -R u=rwX,go=rX "$root/opt"

folder="$work/tar/$name"; mkdir -p "$work/tar"
cp -r "$root/opt/qwidchain" "$folder"
cat > "$folder/README.txt" <<EOF
QWIDChain $version

The program needs two packages of the system, on Ubuntu 22.04 and Debian 12:
  sudo apt install libgtk-3-0 libsecret-1-0
Ubuntu 24.04 calls the first one libgtk-3-0t64. Start ./qwidchain.

Your wallet is kept in ~/.local/share/org.qwid.qwidchain, not in this folder.
Deleting this folder leaves the wallet in place.
EOF
tar -C "$work/tar" --owner=0 --group=0 --sort=name -czf "$out/$name.tar.gz" "$name"

ln -s /opt/qwidchain/qwidchain "$root/usr/bin/qwidchain"
install -Dm644 "$here/qwidchain.desktop" "$root/usr/share/applications/org.qwid.qwidchain.desktop"
install -Dm644 "$app/linux/runner/resources/app_icon.png" \
  "$root/usr/share/icons/hicolor/256x256/apps/org.qwid.qwidchain.png"
size=$(du -sk --exclude=DEBIAN "$root" | cut -f1)
cat > "$root/DEBIAN/control" <<EOF
Package: qwidchain
Version: $version
Architecture: amd64
Maintainer: QWID Chain <support@qwid.org>
Installed-Size: $size
Depends: libc6 (>= 2.35), libstdc++6, libgtk-3-0t64 | libgtk-3-0, libsecret-1-0
Section: misc
Priority: optional
Homepage: https://qwid.org
Description: QWIDChain wallet
 Keeps the keys of a QWID account on this computer, sends and receives QWD
 and stakes it.
EOF
cat > "$root/DEBIAN/postrm" <<'EOF'
#!/bin/sh
set -e
case "$1" in
  remove | purge)
    echo "QWIDChain: the wallets were not deleted. Each user's is in ~/.local/share/org.qwid.qwidchain" ;;
esac
EOF
chmod 755 "$root/DEBIAN/postrm"
dpkg-deb --root-owner-group -Zxz --build "$root" "$out/$name.deb"
ls -l "$out"
