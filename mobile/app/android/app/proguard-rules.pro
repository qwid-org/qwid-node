# The Go wallet core (gomobile): its native library looks these classes and
# their members up by name through JNI.
-keep class go.** { *; }
-keep class org.qwid.core.** { *; }
# The app's own classes reached from the Flutter engine by name.
-keep class org.qwid.qwidchain.** { *; }
