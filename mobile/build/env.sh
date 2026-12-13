# source this: the environment of the QWIDChain build (see setup.sh).
export MOBILE_SDK=${MOBILE_SDK:-$HOME/mobile-sdk}
export ANDROID_HOME="$MOBILE_SDK/android" ANDROID_SDK_ROOT="$MOBILE_SDK/android"
export NDK_VERSION=${NDK_VERSION:-28.2.13676358}
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/$NDK_VERSION"
export PATH="$MOBILE_SDK/flutter/bin:$MOBILE_SDK/bin:$ANDROID_HOME/platform-tools:$ANDROID_HOME/cmdline-tools/latest/bin:$PATH"
