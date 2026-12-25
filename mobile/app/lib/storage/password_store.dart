import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/foundation.dart' show ValueListenable, ValueNotifier;

import '../core/native_library.dart';
import '../core/qwid_core.dart';
import 'secret_store.dart';

/// Why the password is asked for.
class PasswordPrompt {
  const PasswordPrompt({
    required this.reason,
    this.choose = false,
    this.wrong = false,
  });
  final String reason;

  /// A new password is being chosen.
  final bool choose;

  /// The one just typed did not open the vault.
  final bool wrong;
}

/// The password as the user typed it, or null if they cancelled. The buffer
/// becomes the caller's, which overwrites it.
typedef AskPassword = Future<Uint8List?> Function(PasswordPrompt p);

/// What is at the vault's path (mobile/vault).
enum FileVaultState { empty, sealed, unreadable, newer }

/// The vault file of mobile/vault. No method changes the buffers given to it;
/// errors are [CoreError]s.
abstract class VaultCalls {
  Future<FileVaultState> state();
  Future<void> seal(Uint8List words, Uint8List password);

  /// The words, which the caller overwrites.
  Future<Uint8List> open(Uint8List password);
  Future<void> change(Uint8List old, Uint8List next);
  Future<void> clear();
}

/// The desktop's [SecretStore]: the phrase in a file sealed with a password.
/// The desktop has no lock check of its own, so opening the file is the check.
class PasswordSecretStore implements PasswordSecrets {
  PasswordSecretStore(this._vault, this._ask);
  final VaultCalls _vault;
  final AskPassword _ask;
  final _working = ValueNotifier(false);
  var _calls = 0;

  /// Counts [endRequests]; a request works only under the number it began
  /// with.
  var _period = 0;

  @override
  void endRequests() => _period++;

  @override
  ValueListenable<bool> get working => _working;

  @override
  Future<bool> hasPhrase() async => await _state() != FileVaultState.empty;

  @override
  Future<bool> phraseLost() async =>
      await _state() == FileVaultState.unreadable;

  /// There is always a way to protect the phrase: a password.
  @override
  Future<bool> deviceLockSet() async => true;

  @override
  Future<void> savePhrase(Uint8List phrase, {String reason = ''}) async {
    final period = _period;
    await _state();
    final password = await _prompt(
      PasswordPrompt(reason: reason, choose: true),
      period,
    );
    try {
      // [phrase] stays as it is: the caller goes on using it.
      await _guard(() => _vault.seal(phrase, password));
    } finally {
      _wipe(password);
    }
  }

  @override
  Future<Uint8List> readPhrase(String reason) async {
    final (password, words) = await _unlock(reason, _period);
    _wipe(password);
    return words;
  }

  @override
  Future<void> authenticate(String reason) async {
    _wipe(await readPhrase(reason));
  }

  @override
  Future<void> changePassword(String reason) async {
    final period = _period;
    final (old, words) = await _unlock(reason, period);
    _wipe(words);
    try {
      final next = await _prompt(
        PasswordPrompt(reason: reason, choose: true),
        period,
      );
      try {
        await _guard(() => _vault.change(old, next));
      } finally {
        _wipe(next);
      }
    } finally {
      _wipe(old);
    }
  }

  @override
  Future<void> delete() async {
    await _state();
    await _guard(_vault.clear);
  }

  /// Asks until the password opens the vault: it, and the words. Both are the
  /// caller's to overwrite.
  Future<(Uint8List, Uint8List)> _unlock(String reason, int period) async {
    final st = await _state();
    if (st != FileVaultState.sealed) throw const PhraseLost();
    var wrong = false;
    while (true) {
      final password = await _prompt(
        PasswordPrompt(reason: reason, wrong: wrong),
        period,
      );
      try {
        final words = await _guard(() => _vault.open(password));
        if (period == _period) return (password, words);
        _wipe(words);
        throw const NotAuthenticated();
      } on CoreError catch (e) {
        _wipe(password);
        if (e.code != 'vault_password') rethrow;
        wrong = true;
      } catch (_) {
        _wipe(password);
        rethrow;
      }
    }
  }

  Future<Uint8List> _prompt(PasswordPrompt p, int period) async {
    if (period != _period) throw const NotAuthenticated();
    final password = await _ask(p);
    if (password != null && period != _period) {
      _wipe(password);
      throw const NotAuthenticated();
    }
    if (password == null) throw const NotAuthenticated();
    return password;
  }

  /// Looked at before anything is asked of the user.
  Future<FileVaultState> _state() async {
    final st = await _guard(_vault.state);
    if (st == FileVaultState.newer) throw const VaultNewer();
    return st;
  }

  /// The vault's errors as the wallet knows them. The others, a file the
  /// system refuses to read among them, stay what they are.
  Future<T> _guard<T>(Future<T> Function() call) async {
    _calls++;
    _working.value = true;
    try {
      return await call();
    } on CoreError catch (e) {
      if (e.code == 'vault_newer') throw const VaultNewer();
      if (e.code == 'vault_missing') throw const PhraseLost();
      rethrow;
    } finally {
      _working.value = --_calls > 0;
    }
  }

  static void _wipe(Uint8List secret) => secret.fillRange(0, secret.length, 0);
}

/// The vault at [path], through the desktop's core library.
class NativeVault implements VaultCalls {
  NativeVault(this._library, this.path);
  final NativeLibrary _library;
  final String path;

  Future<Uint8List> _call(
    String method, [
    Uint8List? secret1,
    Uint8List? secret2,
  ]) => _library.call(
    method,
    args: {'path': path},
    secret1: secret1,
    secret2: secret2,
  );

  @override
  Future<FileVaultState> state() async => FileVaultState.values.byName(
    jsonDecode(utf8.decode(await _call('vaultState'))) as String,
  );

  @override
  Future<void> seal(Uint8List words, Uint8List password) =>
      _call('vaultSeal', words, password);

  @override
  Future<Uint8List> open(Uint8List password) => _call('vaultOpen', password);

  @override
  Future<void> change(Uint8List old, Uint8List next) =>
      _call('vaultChange', old, next);

  @override
  Future<void> clear() => _call('vaultClear');
}
