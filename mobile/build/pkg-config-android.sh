#!/usr/bin/env bash
# PKG_CONFIG for gomobile's Android builds: cgo asks "pkg-config liboqs" once
# per target, and GOARCH says which. Answers from the liboqs built for it.
case "${GOARCH:-}" in
  arm64) abi=arm64-v8a ;; arm) abi=armeabi-v7a ;; amd64) abi=x86_64 ;; 386) abi=x86 ;;
  *) echo "pkg-config-android: unexpected GOARCH '${GOARCH:-}'" >&2; exit 1 ;;
esac
PKG_CONFIG_LIBDIR="${MOBILE_SDK:-$HOME/mobile-sdk}/liboqs/android/$abi/lib/pkgconfig" exec pkg-config "$@"
