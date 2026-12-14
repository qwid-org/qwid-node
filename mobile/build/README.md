# Building the QWIDChain app's native core

The app (`mobile/app`, Flutter) signs with the Go core in `mobile/core`, bound
for the phone by gomobile from `mobile/bind`, linked against a static liboqs
0.13.0 (the commit the node's CI pins).

```bash
mobile/build/setup.sh            # once: Flutter, Android SDK + NDK, gomobile into ~/mobile-sdk (no sudo, several GB)
mobile/build/liboqs-android.sh   # liboqs.a for arm64-v8a, armeabi-v7a, x86_64
mobile/build/bind-android.sh     # mobile/app/android/app/libs/qwidmobile.aar
. mobile/build/env.sh
cd mobile/app && flutter test && flutter build apk --debug
```

`MOBILE_SDK` moves the tool directory. `qwidmobile.aar` is a build product and
is not committed: run the three scripts after cloning and after any change
under `mobile/core` or `mobile/bind`.

On a Mac with Xcode: `liboqs-ios.sh` then `bind-ios.sh` make
`mobile/app/ios/QwidCore/Qwidmobile.xcframework` (liboqs merged into each
slice); docs/mobile-wallet.md, "iOS".

The node's desktop `CGO_CFLAGS`/`CGO_LDFLAGS` (RocksDB) are removed from the
environment by `bind-android.sh`; the core links liboqs only.
