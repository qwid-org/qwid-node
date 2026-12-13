# The Go wallet core (gomobile): its native library looks these classes and
# their members up by name through JNI.
-keep class go.** { *; }
-keep class org.qwid.core.** { *; }
# The store of app versions before the phrase vault (flutter_secure_storage,
# which ships no rules of its own) and the Tink library it encrypts with: a
# phrase stored by an earlier version must still be readable to be moved.
-keep class com.it_nomads.fluttersecurestorage.** { *; }
-keep class com.google.crypto.tink.** { *; }
-dontwarn com.google.crypto.tink.**
-dontwarn com.google.errorprone.annotations.**
-dontwarn javax.annotation.**
# The app's own classes reached from the Flutter engine by name.
-keep class org.qwid.qwidchain.** { *; }
