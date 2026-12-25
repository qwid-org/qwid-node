import 'dart:async';
import 'dart:convert';
import 'dart:ffi';
import 'dart:io';
import 'dart:isolate';
import 'dart:typed_data';

import 'package:ffi/ffi.dart';
import 'package:flutter/foundation.dart' show visibleForTesting;

import 'qwid_core.dart';

/// QwidCall of mobile/desktop/main.go.
typedef QwidCallNative = Pointer<Utf8> Function(
  Pointer<Utf8> method,
  Pointer<Uint8> args,
  Int64 argsLen,
  Pointer<Uint8> secret1,
  Int64 len1,
  Pointer<Uint8> secret2,
  Int64 len2,
  Pointer<Pointer<Uint8>> out,
  Pointer<Int64> outLen,
);
typedef QwidCallDart = Pointer<Utf8> Function(
  Pointer<Utf8> method,
  Pointer<Uint8> args,
  int argsLen,
  Pointer<Uint8> secret1,
  int len1,
  Pointer<Uint8> secret2,
  int len2,
  Pointer<Pointer<Uint8>> out,
  Pointer<Int64> outLen,
);
typedef _FreeNative = Void Function(Pointer<Void>);

/// A buffer in native memory.
typedef _Buffer = ({Pointer<Uint8> data, int length});

/// The wallet core as the desktop's shared library (mobile/desktop). Calls
/// run off the calling isolate, one at a time, in the order they were made.
class NativeLibrary {
  NativeLibrary(String path, {@visibleForTesting Allocator allocator = calloc})
    : _memory = allocator {
    try {
      final library = DynamicLibrary.open(path);
      _qwidCall = library
          .lookup<NativeFunction<QwidCallNative>>('QwidCall')
          .address;
      _qwidFree = library
          .lookup<NativeFunction<_FreeNative>>('QwidFree')
          .address;
    } on ArgumentError catch (e) {
      throw CoreError('internal', 'the wallet core does not load: $e');
    }
  }

  /// Where the built app keeps the library.
  static String defaultPath() {
    final dir = File(Platform.resolvedExecutable).parent.path;
    if (Platform.isWindows) return '$dir\\qwidcore.dll';
    if (Platform.isMacOS) return '$dir/../Frameworks/libqwidcore.dylib';
    return '$dir/lib/libqwidcore.so';
  }

  final Allocator _memory;
  late final int _qwidCall;
  late final int _qwidFree;
  Future<void> _last = Future.value();

  /// Runs [method] with [args] as JSON. The secrets are copied into native
  /// memory before this returns, and only those copies are overwritten: the
  /// caller's buffers stay as they are. The answer is the library's bytes.
  Future<Uint8List> call(
    String method, {
    Object? args,
    Uint8List? secret1,
    Uint8List? secret2,
  }) async {
    final buffers = <_Buffer>[];
    _Buffer copy(List<int>? bytes) {
      if (bytes == null || bytes.isEmpty) return (data: nullptr, length: 0);
      final data = _memory.allocate<Uint8>(bytes.length);
      buffers.add((data: data, length: bytes.length));
      data.asTypedList(bytes.length).setAll(0, bytes);
      return (data: data, length: bytes.length);
    }

    final previous = _last;
    final done = Completer<void>();
    try {
      // Everything up to the first await runs inside the caller's call.
      final name = copy([...utf8.encode(method), 0]);
      final json = copy(args == null ? null : utf8.encode(jsonEncode(args)));
      final first = copy(secret1);
      final second = copy(secret2);
      // The two cells the library answers into.
      final out = copy(Uint8List(sizeOf<Pointer<Uint8>>()));
      final outLen = copy(Uint8List(sizeOf<Int64>()));
      _last = done.future;
      await previous;
      final (failure, result) = await _inBackground(_qwidCall, _qwidFree, [
        name.data.address,
        json.data.address,
        json.length,
        first.data.address,
        first.length,
        second.data.address,
        second.length,
        out.data.address,
        outLen.data.address,
      ]);
      if (failure != null) {
        final i = failure.indexOf(': ');
        throw i < 0
            ? CoreError(failure)
            : CoreError(failure.substring(0, i), failure.substring(i + 2));
      }
      return result;
    } on CoreError {
      rethrow;
    } catch (e) {
      throw CoreError('internal', 'the call to the wallet core failed: $e');
    } finally {
      for (final b in buffers) {
        b.data.asTypedList(b.length).fillRange(0, b.length, 0);
        _memory.free(b.data);
      }
      done.complete();
    }
  }
}

// Outside the class, so that the closure sent to the other isolate holds
// numbers only.
Future<(String?, Uint8List)> _inBackground(
  int qwidCall,
  int qwidFree,
  List<int> a,
) => Isolate.run(() {
  final call = Pointer<NativeFunction<QwidCallNative>>.fromAddress(qwidCall)
      .asFunction<QwidCallDart>();
  final free = Pointer<NativeFunction<_FreeNative>>.fromAddress(qwidFree)
      .asFunction<void Function(Pointer<Void>)>();
  final out = Pointer<Pointer<Uint8>>.fromAddress(a[7]);
  final outLen = Pointer<Int64>.fromAddress(a[8]);
  final failure = call(
    Pointer.fromAddress(a[0]),
    Pointer.fromAddress(a[1]),
    a[2],
    Pointer.fromAddress(a[3]),
    a[4],
    Pointer.fromAddress(a[5]),
    a[6],
    out,
    outLen,
  );
  if (failure != nullptr) {
    try {
      return (failure.toDartString(), Uint8List(0));
    } finally {
      free(failure.cast());
    }
  }
  return (null, takeResult(out.value, outLen.value, free));
});

/// Copies a result out of the library's memory, overwrites it there (it may
/// be the words of a phrase) and frees it.
@visibleForTesting
Uint8List takeResult(
  Pointer<Uint8> data,
  int length,
  void Function(Pointer<Void>) free,
) {
  if (data == nullptr) return Uint8List(0);
  final native = data.asTypedList(length);
  try {
    return Uint8List.fromList(native);
  } finally {
    native.fillRange(0, length, 0);
    free(data.cast());
  }
}
