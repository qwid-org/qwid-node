import 'package:flutter/services.dart';

import '../api/models.dart';
import '../wallet/send_planner.dart';

/// An error of the Go core: [code] is one of its codes (mobile/core), which
/// the app has a text for.
class CoreError implements Exception {
  const CoreError(this.code, [this.detail = '']);
  final String code;
  final String detail;
  @override
  String toString() => 'CoreError($code)';
}

class SignedTx {
  const SignedTx({
    required this.bytes,
    required this.hash,
    required this.fee,
    required this.gas,
    required this.height,
  });
  final Uint8List bytes;
  final String hash;
  final int fee;
  final int gas;
  final int height;
}

/// The wallet core: keys from a phrase, signed transfers and openings. The
/// keys stay inside it; the app never sees them.
abstract class QwidCore {
  /// Checks liboqs and the built-in known answers on this device.
  Future<void> selfTest();

  /// Sets the network every later call signs for; returns the highest gas
  /// price the core signs at. Closes an open wallet.
  Future<int> setNetwork(NetworkInfo n);
  Future<Uint8List> newPhrase();
  Future<void> checkPhrase(Uint8List phrase);

  /// Derives the keys. The caller overwrites [phrase] afterwards.
  Future<WalletInfo> openWallet(Uint8List phrase);
  Future<SignedTx> buildTransfer({
    required String to,
    required int amount,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  });
  Future<SignedTx> buildOpening({
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  });

  /// A stake into, an unstake from or a reward withdrawal from delegated
  /// account [account] (1..255); [amount] is positive. Its fee is
  /// [transferFee].
  Future<SignedTx> buildStakeOp({
    required StakeKind kind,
    required int account,
    required int amount,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  });
  Future<int> transferFee(int gasPrice);
  Future<int> openingFee(int gasPrice);
  Future<void> closeWallet();

  /// "1.5" -> base units.
  Future<int> parseAmount(String text);

  /// '' when coins may go from [from] to [to], else the code of the reason.
  Future<String> validRecipient(String to, String from);

  /// Keeps the screen out of screenshots and the app switcher.
  Future<void> setSecure(bool on);
}

class ChannelQwidCore implements QwidCore {
  static const _ch = MethodChannel('qwidchain/core');

  Future<T> _call<T>(String method, [Object? args]) async {
    try {
      return (await _ch.invokeMethod<T>(method, args)) as T;
    } on PlatformException catch (e) {
      throw CoreError(e.code, e.message ?? '');
    } on MissingPluginException {
      throw const CoreError(
        'internal',
        'the wallet core is not part of this build',
      );
    }
  }

  SignedTx _tx(Map<Object?, Object?> m) => SignedTx(
    bytes: m['bytes'] as Uint8List,
    hash: m['hash'] as String,
    fee: m['fee'] as int,
    gas: m['gas'] as int,
    height: m['height'] as int,
  );

  @override
  Future<void> selfTest() => _call<void>('selfTest');

  @override
  Future<int> setNetwork(NetworkInfo n) => _call<int>('setNetwork', {
    'chainTag': n.chainTag,
    'chainId': n.chainId,
    'primary': n.primary.name,
    'secondary': n.secondary.name,
    'primaryPaused': n.primary.paused,
    'maxGasPrice': n.maxGasPrice,
  });

  @override
  Future<Uint8List> newPhrase() => _call<Uint8List>('newPhrase');

  @override
  Future<void> checkPhrase(Uint8List phrase) =>
      _call<void>('checkPhrase', phrase);

  @override
  Future<WalletInfo> openWallet(Uint8List phrase) async {
    final m = await _call<Map<Object?, Object?>>('openWallet', phrase);
    return WalletInfo(
      address: m['address'] as String,
      primaryKeyId: m['primaryKeyId'] as String,
      secondaryKeyId: m['secondaryKeyId'] as String,
    );
  }

  @override
  Future<SignedTx> buildTransfer({
    required String to,
    required int amount,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) async => _tx(
    await _call<Map<Object?, Object?>>('buildTransfer', {
      'to': to,
      'amount': amount,
      'gasPrice': gasPrice,
      'height': height,
      'sendingTime': sendingTime,
      'nonce': nonce,
    }),
  );

  @override
  Future<SignedTx> buildOpening({
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) async => _tx(
    await _call<Map<Object?, Object?>>('buildOpening', {
      'gasPrice': gasPrice,
      'height': height,
      'sendingTime': sendingTime,
      'nonce': nonce,
    }),
  );

  @override
  Future<SignedTx> buildStakeOp({
    required StakeKind kind,
    required int account,
    required int amount,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) async => _tx(
    await _call<Map<Object?, Object?>>(
      switch (kind) {
        StakeKind.stake => 'buildStake',
        StakeKind.unstake => 'buildUnstake',
        StakeKind.withdraw => 'buildWithdraw',
      },
      {
        'account': account,
        'amount': amount,
        'gasPrice': gasPrice,
        'height': height,
        'sendingTime': sendingTime,
        'nonce': nonce,
      },
    ),
  );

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
  Future<void> setSecure(bool on) => _call<void>('setSecure', on);
}

/// Base units as QWD without trailing zeros (display only; the core parses).
String formatAmount(int units) {
  final neg = units < 0;
  final u = BigInt.from(units).abs();
  final one = BigInt.from(100000000);
  var s = (u ~/ one).toString();
  final frac = (u % one)
      .toString()
      .padLeft(8, '0')
      .replaceFirst(RegExp(r'0+$'), '');
  if (frac.isNotEmpty) s = '$s.$frac';
  return neg ? '-$s' : s;
}
