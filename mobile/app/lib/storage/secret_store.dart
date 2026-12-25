import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:local_auth/local_auth.dart';

/// Thrown when the user did not pass the device's biometric or passcode check.
class NotAuthenticated implements Exception {
  const NotAuthenticated();
}

/// The phone has no screen lock (PIN, pattern, password or biometrics): the
/// phrase could not be protected, so the wallet does not work without one.
class NoDeviceLock implements Exception {
  const NoDeviceLock();
}

/// The phone's keystore destroyed the key that sealed the phrase (the screen
/// lock was removed, or the store was damaged): the app's copy of the phrase
/// cannot be read any more. The wallet stays; the phrase is entered again.
class PhraseLost implements Exception {
  const PhraseLost();
}

/// The vault was written by a newer version of this program.
class VaultNewer implements Exception {
  const VaultNewer();
}

/// The sealed store did not give back what was written to it.
class VaultFault implements Exception {
  const VaultFault();
}

/// Where the recovery phrase - the wallet's only stored secret - is kept.
abstract class SecretStore {
  Future<bool> hasPhrase();

  /// Whether the phone has a screen lock the checks below can use.
  Future<bool> deviceLockSet();

  /// Stores the phrase; may ask for the device's lock check ([reason]).
  Future<void> savePhrase(Uint8List phrase, {String reason = ''});

  /// Asks for the device's biometrics or passcode first ([reason] is shown).
  Future<Uint8List> readPhrase(String reason);

  /// The stored copy can never be read again (see [PhraseLost]).
  Future<bool> phraseLost();

  /// The device's biometric or passcode check alone.
  Future<void> authenticate(String reason);
  Future<void> delete();
}

/// A [SecretStore] that protects the phrase with a password (the desktop's,
/// password_store.dart).
abstract class PasswordSecrets implements SecretStore {
  /// Asks for the current password, then seals the phrase under a new one.
  Future<void> changePassword(String reason);

  /// Ends every request made so far: it asks for no further password and is
  /// answered as cancelled. What the file is already doing is finished.
  void endRequests();

  /// True while the stored file is being read, opened or sealed.
  ValueListenable<bool> get working;
}

enum VaultState { empty, sealed, lost }

/// The phrase sealed by a key of the phone's keystore that works only after
/// the device's lock check. [seal] and [open] ask for that check themselves.
abstract class PhraseVault {
  Future<VaultState> state();
  Future<void> seal(Uint8List phrase, String reason);
  Future<Uint8List> open(String reason);
  Future<void> clear();
}

/// The copy an earlier version of the app stored (encrypted, but readable
/// without the lock check).
abstract class LegacyPhrase {
  Future<Uint8List?> read();
  Future<void> delete();
}

bool _equal(Uint8List a, Uint8List b) {
  if (a.length != b.length) return false;
  var d = 0;
  for (var i = 0; i < a.length; i++) {
    d |= a[i] ^ b[i];
  }
  return d == 0;
}

/// A [SecretStore] over a [PhraseVault], moving an earlier copy into it at
/// the first read: read old, seal, open and compare, and only then delete
/// the old copy - whatever interrupts it, one readable copy remains.
class VaultSecretStore implements SecretStore {
  VaultSecretStore(
    this._vault,
    this._legacy,
    this._authenticate,
    this._lockSet,
  );
  final PhraseVault _vault;
  final LegacyPhrase _legacy;
  final Future<void> Function(String reason) _authenticate;
  final Future<bool> Function() _lockSet;

  @override
  Future<bool> hasPhrase() async =>
      await _vault.state() != VaultState.empty || await _old() != null;

  @override
  Future<bool> phraseLost() async =>
      await _vault.state() == VaultState.lost && await _old() == null;

  /// The earlier copy, or null: a store that cannot be read holds nothing
  /// the app can use, and must not stand in the way of the sealed copy.
  Future<Uint8List?> _old() async {
    try {
      return await _legacy.read();
    } catch (_) {
      return null;
    }
  }

  @override
  Future<bool> deviceLockSet() => _lockSet();

  @override
  Future<void> authenticate(String reason) => _authenticate(reason);

  @override
  Future<void> savePhrase(Uint8List phrase, {String reason = ''}) async {
    await _vault.seal(phrase, reason);
    await _legacy.delete();
  }

  @override
  Future<Uint8List> readPhrase(String reason) async {
    final st = await _vault.state();
    final old = await _old();
    if (st == VaultState.sealed) {
      // With both present the sealed one is the newer; the old copy goes
      // only after this read succeeded.
      try {
        final p = await _vault.open(reason);
        if (old != null) await _legacy.delete();
        return p;
      } on PhraseLost {
        // The ciphertext does not open under the key any more: the old
        // copy, if there is one, is moved again below.
        if (old == null) rethrow;
      }
    }
    // Nothing readable is stored: the phrase has to be entered again.
    if (old == null) throw const PhraseLost();
    await _vault.seal(old, reason);
    final back = await _vault.open(reason);
    if (!_equal(back, old)) {
      await _vault.clear();
      throw const VaultFault();
    }
    await _legacy.delete();
    return back;
  }

  @override
  Future<void> delete() async {
    await _vault.clear();
    await _legacy.delete();
  }
}

/// The copy of app versions before the vault: flutter_secure_storage, the
/// iOS Keychain (this device only, readable while unlocked) or Android
/// Keystore-encrypted preferences.
class StoredLegacyPhrase implements LegacyPhrase {
  static const _key = 'qwidchain.phrase.v1';
  final _storage = const FlutterSecureStorage(
    // resetOnError off: the package's default deletes everything when a read
    // fails, and the phrase is the user's only copy inside the app.
    aOptions: AndroidOptions(resetOnError: false),
    iOptions: IOSOptions(
      accessibility: KeychainAccessibility.unlocked_this_device,
      synchronizable: false,
    ),
  );

  @override
  Future<Uint8List?> read() async {
    final v = await _storage.read(key: _key);
    return v == null ? null : base64Decode(v);
  }

  Future<void> write(Uint8List phrase) =>
      _storage.write(key: _key, value: base64Encode(phrase));

  @override
  Future<void> delete() => _storage.delete(key: _key);
}

/// The native vault behind the channel "qwidchain/vault". Android: the
/// phrase encrypted under an AES key of the Android Keystore that needs the
/// device's lock check (PhraseVault.kt). iOS: a Keychain item of this device
/// only that opens after the lock check (AppDelegate.swift). Neither is in
/// a backup or leaves the device.
class ChannelPhraseVault implements PhraseVault {
  static const _ch = MethodChannel('qwidchain/vault');

  Future<T> _call<T>(String method, [Object? args]) async {
    try {
      return (await _ch.invokeMethod<T>(method, args)) as T;
    } on PlatformException catch (e) {
      throw switch (e.code) {
        'phrase_lost' => const PhraseLost(),
        'no_device_lock' => const NoDeviceLock(),
        'not_authenticated' => const NotAuthenticated(),
        _ => const VaultFault(),
      };
    }
  }

  @override
  Future<VaultState> state() async =>
      VaultState.values.byName(await _call<String>('state'));

  @override
  Future<void> seal(Uint8List phrase, String reason) =>
      _call<void>('seal', {'phrase': phrase, 'reason': reason});

  @override
  Future<Uint8List> open(String reason) =>
      _call<Uint8List>('open', {'reason': reason});

  @override
  Future<void> clear() => _call<void>('clear');

  /// The keystore's own description of the key, for the device test.
  Future<Map<String, Object?>> keyInfo() async =>
      (await _call<Map<Object?, Object?>>('keyInfo')).cast<String, Object?>();
}

class _NoLegacy implements LegacyPhrase {
  @override
  Future<Uint8List?> read() async => null;
  @override
  Future<void> delete() async {}
}

final _auth = LocalAuthentication();

Future<bool> _deviceLockSet() async {
  try {
    return await _auth.isDeviceSupported();
  } catch (_) {
    return false;
  }
}

Future<void> _authenticate(String reason) async {
  if (!await _deviceLockSet()) throw const NoDeviceLock();
  bool ok;
  try {
    ok = await _auth.authenticate(localizedReason: reason);
  } catch (_) {
    ok = false;
  }
  if (!ok) throw const NotAuthenticated();
}

/// The store the app runs with.
///
/// Both platforms keep the phrase in the native vault behind the channel
/// "qwidchain/vault" (Android: PhraseVault.kt, iOS: AppDelegate.swift). Only
/// Android ever shipped the earlier copy, so only it has one to move.
SecretStore deviceSecretStore() => VaultSecretStore(
  ChannelPhraseVault(),
  defaultTargetPlatform == TargetPlatform.android
      ? StoredLegacyPhrase()
      : _NoLegacy(),
  _authenticate,
  _deviceLockSet,
);
