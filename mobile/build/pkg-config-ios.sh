#!/usr/bin/env bash
# PKG_CONFIG for gomobile's iOS builds: cgo asks "pkg-config --cflags liboqs"
# and "--libs liboqs" once per target. Answers from the liboqs built for it by
# liboqs-ios.sh, without needing pkg-config itself on the Mac. gomobile gives
# GOARCH, and its CGO_CFLAGS name the simulator SDK for a simulator build.
case "${CGO_CFLAGS:-} ${CC:-}" in
  *imulator*) kind=simulator ;;
  *) kind=device ;;
esac
case "${GOARCH:-}" in
  arm64) arch=arm64 ;; amd64) arch=x86_64 ;;
  *) echo "pkg-config-ios: unexpected GOARCH '${GOARCH:-}'" >&2; exit 1 ;;
esac
dir="${MOBILE_SDK:-$HOME/mobile-sdk}/liboqs/ios/$kind-$arch"
[ -f "$dir/lib/liboqs.a" ] || { echo "pkg-config-ios: no liboqs at $dir - run liboqs-ios.sh" >&2; exit 1; }
out=""
for a in "$@"; do
  case "$a" in
    --cflags) out="$out -I$dir/include" ;;
    --libs) out="$out -L$dir/lib -loqs" ;;
  esac
done
echo "${out# }"
