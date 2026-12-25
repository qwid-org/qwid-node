import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import '../wallet/send_planner.dart';
import 'native_library.dart';
import 'qwid_core.dart';

/// [QwidCore] on Windows, macOS and Linux, served by the shared library: JSON
/// arguments, a phrase beside them.
class FfiQwidCore extends CallingQwidCore {
  FfiQwidCore(this._lib);
  final NativeLibrary _lib;

  /// The JSON answer of [method]; null when it has nothing to say.
  @override
  Future<T> invoke<T>(String method, [Object? args, Uint8List? phrase]) async {
    final bytes = await _lib.call(method, args: args, secret1: phrase);
    return (bytes.isEmpty ? null : jsonDecode(utf8.decode(bytes))) as T;
  }

  @override
  Future<SignedTx> invokeTx(String method, Map<String, Object> args) async {
    final m = await invoke<Map<String, dynamic>>(method, args);
    return signedTxOf(m, base64Decode(m['bytes'] as String));
  }

  @override
  Future<Uint8List> newPhrase() => _lib.call('newPhrase');

  @override
  Future<void> checkPhrase(Uint8List phrase) =>
      invoke<void>('checkPhrase', null, phrase);

  @override
  Future<WalletInfo> openWallet(
    Uint8List phrase, {
    String? identityPrimary,
    String? identitySecondary,
  }) async => walletInfoOf(
    await invoke<Map<String, dynamic>>('openWallet', {
      'identityPrimary': identityPrimary ?? '',
      'identitySecondary': identitySecondary ?? '',
    }, phrase),
  );

  @override
  Future<(String, String)> findIdentitySchemes(
    Uint8List phrase,
    String primaryKeyId,
    String secondaryKeyId,
  ) async => schemePairOf(
    await invoke<String>('findIdentitySchemes', {
      'primaryKeyId': primaryKeyId,
      'secondaryKeyId': secondaryKeyId,
    }, phrase),
  );

  static const _window = MethodChannel('qwidchain/window');

  /// The window's own code does it (windows/runner, macos/Runner). Linux has
  /// no such flag, and the screen says so ([ScreenshotNote]). A window that
  /// cannot do it does not keep the user from the words.
  @override
  Future<void> setSecure(bool on) async {
    if (defaultTargetPlatform == TargetPlatform.linux) return;
    try {
      await _window.invokeMethod<void>('setSecure', on);
    } catch (_) {}
  }
}
