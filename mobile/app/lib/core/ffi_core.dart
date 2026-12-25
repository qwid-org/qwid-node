import 'dart:convert';
import 'dart:typed_data';

import '../api/models.dart';
import '../wallet/send_planner.dart';
import 'native_library.dart';
import 'qwid_core.dart';

/// [QwidCore] on Windows, macOS and Linux: the calls of [ChannelQwidCore],
/// served by the shared library. Every argument is sent every time.
class FfiQwidCore implements QwidCore {
  FfiQwidCore(this._lib);
  final NativeLibrary _lib;

  /// The JSON answer of [method]; null when it has nothing to say.
  Future<T> _call<T>(String method, [Object? args, Uint8List? phrase]) async {
    final bytes = await _lib.call(method, args: args, secret1: phrase);
    return (bytes.isEmpty ? null : jsonDecode(utf8.decode(bytes))) as T;
  }

  Future<SignedTx> _tx(String method, Map<String, Object> args) async {
    final m = await _call<Map<String, dynamic>>(method, args);
    return signedTxOf(m, base64Decode(m['bytes'] as String));
  }

  @override
  Future<void> selfTest() => _call<void>('selfTest');

  @override
  Future<int> setNetwork(NetworkInfo n) =>
      _call<int>('setNetwork', networkArgs(n));

  @override
  Future<Uint8List> newPhrase() => _lib.call('newPhrase');

  @override
  Future<void> checkPhrase(Uint8List phrase) =>
      _call<void>('checkPhrase', null, phrase);

  @override
  Future<List<String>> wordsWithPrefix(String prefix) async =>
      wordsOf(await _call<String>('wordsWithPrefix', prefix));

  @override
  Future<WalletInfo> openWallet(
    Uint8List phrase, {
    String? identityPrimary,
    String? identitySecondary,
  }) async => walletInfoOf(
    await _call<Map<String, dynamic>>('openWallet', {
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
    await _call<String>('findIdentitySchemes', {
      'primaryKeyId': primaryKeyId,
      'secondaryKeyId': secondaryKeyId,
    }, phrase),
  );

  @override
  Future<SignedTx> buildRegistration({
    required bool vouched,
    required bool slotPrimary,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) => _tx(vouched ? 'buildRegisterVouched' : 'buildRegisterSpare', {
    'slotPrimary': slotPrimary,
    'gasPrice': gasPrice,
    'height': height,
    'sendingTime': sendingTime,
    'nonce': nonce,
  });

  @override
  Future<int> registrationFee({
    required bool vouched,
    required bool slotPrimary,
    required int gasPrice,
    String? identityPrimary,
    String? identitySecondary,
  }) => _call<int>('registrationFee', {
    'vouched': vouched,
    'slotPrimary': slotPrimary,
    'gasPrice': gasPrice,
    'identityPrimary': identityPrimary ?? '',
    'identitySecondary': identitySecondary ?? '',
  });

  @override
  Future<SignedTx> buildTransfer({
    required String to,
    required int amount,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) => _tx('buildTransfer', {
    'to': to,
    'amount': amount,
    'gasPrice': gasPrice,
    'height': height,
    'sendingTime': sendingTime,
    'nonce': nonce,
  });

  @override
  Future<SignedTx> buildOpening({
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) => _tx('buildOpening', {
    'gasPrice': gasPrice,
    'height': height,
    'sendingTime': sendingTime,
    'nonce': nonce,
  });

  @override
  Future<SignedTx> buildStakeOp({
    required StakeKind kind,
    required int account,
    required int amount,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) => _tx(stakeMethod(kind), {
    'account': account,
    'amount': amount,
    'gasPrice': gasPrice,
    'height': height,
    'sendingTime': sendingTime,
    'nonce': nonce,
  });

  @override
  Future<int> transferFee(int gasPrice) => _call<int>('transferFee', gasPrice);

  @override
  Future<int> openingFee(int gasPrice) => _call<int>('openingFee', gasPrice);

  @override
  Future<void> closeWallet() => _call<void>('closeWallet');

  @override
  Future<int> parseAmount(String text) => _call<int>('parseAmount', text);

  @override
  Future<String> validRecipient(String to, String from) =>
      _call<String>('validRecipient', {'to': to, 'from': from});

  @override
  Future<String> addressText(String hex) => _call<String>('addressText', hex);

  @override
  Future<String> keyIdText(String hex) => _call<String>('keyIdText', hex);

  @override
  Future<String> parseAddress(String text) =>
      _call<String>('parseAddress', text);

  // Nothing yet: a desktop window has no such flag here.
  @override
  Future<void> setSecure(bool on) async {}
}
