import 'dart:convert';
import 'dart:typed_data';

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

/// Where the recovery phrase - the wallet's only stored secret - is kept.
abstract class SecretStore {
  Future<bool> hasPhrase();

  /// Whether the phone has a screen lock the checks below can use.
  Future<bool> deviceLockSet();
  Future<void> savePhrase(Uint8List phrase);

  /// Asks for the device's biometrics or passcode first ([reason] is shown).
  Future<Uint8List> readPhrase(String reason);

  /// The device's biometric or passcode check alone.
  Future<void> authenticate(String reason);
  Future<void> delete();
}

/// The platform's secure store: the iOS Keychain (this device only, readable
/// while unlocked) or Android Keystore-encrypted preferences. Every read is
/// gated by the device's own biometric or passcode prompt. The item is in no
/// cloud or device backup.
class DeviceSecretStore implements SecretStore {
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
  final _auth = LocalAuthentication();

  @override
  Future<bool> hasPhrase() => _storage.containsKey(key: _key);

  @override
  Future<void> savePhrase(Uint8List phrase) =>
      _storage.write(key: _key, value: base64Encode(phrase));

  @override
  Future<bool> deviceLockSet() async {
    try {
      return await _auth.isDeviceSupported();
    } catch (_) {
      return false;
    }
  }

  @override
  Future<void> authenticate(String reason) async {
    if (!await deviceLockSet()) throw const NoDeviceLock();
    bool ok;
    try {
      ok = await _auth.authenticate(localizedReason: reason);
    } catch (_) {
      ok = false;
    }
    if (!ok) throw const NotAuthenticated();
  }

  @override
  Future<Uint8List> readPhrase(String reason) async {
    await authenticate(reason);
    final v = await _storage.read(key: _key);
    if (v == null) throw const NotAuthenticated();
    return base64Decode(v);
  }

  @override
  Future<void> delete() => _storage.delete(key: _key);
}
