import 'package:flutter/foundation.dart' show protected;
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
    this.contract = '',
  });
  final Uint8List bytes;
  final String hash;
  final int fee;
  final int gas;
  final int height;

  /// The address a deployment will create, computed by the core; else ''.
  final String contract;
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

  /// A few words of the phrase word list starting with [prefix].
  Future<List<String>> wordsWithPrefix(String prefix);

  /// Derives the keys of the identity the phrase gives under the named
  /// schemes (null: the network's), for the network set. The answer names
  /// the identity's schemes and, when the network runs others, the key ids
  /// of the network's. The caller overwrites [phrase] afterwards.
  Future<WalletInfo> openWallet(
    Uint8List phrase, {
    String? identityPrimary,
    String? identitySecondary,
  });

  /// The schemes under which the phrase gives the two key ids, as
  /// (primary, secondary); wallet_mismatch when none of the protocol's does.
  Future<(String, String)> findIdentitySchemes(
    Uint8List phrase,
    String primaryKeyId,
    String secondaryKeyId,
  );

  /// A key registration: the identity key of the slot signed by itself
  /// ([vouched] false: the committed spare), or the slot's key of the
  /// network's scheme vouched for by the other slot's key.
  Future<SignedTx> buildRegistration({
    required bool vouched,
    required bool slotPrimary,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  });

  /// Its fee, without the keys: for an identity of the named schemes.
  Future<int> registrationFee({
    required bool vouched,
    required bool slotPrimary,
    required int gasPrice,
    String? identityPrimary,
    String? identitySecondary,
  });
  Future<SignedTx> buildTransfer({
    required String to,
    required int amount,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  });

  /// The account's activation. Without [recovery] it leaves the recovery
  /// commitment out and costs 2,000 gas less than [openingFee].
  Future<SignedTx> buildOpening({
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
    bool recovery = true,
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

  /// The deployment of [data], or its call at contract [to] (40 hex digits;
  /// null deploys). [data] is hex digits from [encodeDeploy] or [encodeCall];
  /// the fee is [gas] x [gasPrice], whatever the code uses.
  Future<SignedTx> buildContractTx({
    required String? to,
    required String data,
    required int amount,
    required int gas,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  });

  /// The least gas such a transaction may declare, a guess from its size
  /// alone (it can be too low), and the most.
  Future<({int min, int estimate, int max})> contractGas({
    required bool deploy,
    required String data,
  });

  /// The call data (hex digits) of a function as a person writes it,
  /// "transfer(address,uint256)", with its [arguments] one per line; or
  /// [function] itself when it is ready call data (0x…). Throws [CoreError]
  /// with abi_function, abi_arguments or contract_data.
  Future<String> encodeCall(String function, String arguments);

  /// The initcode (hex digits) of a contract's bytecode and its constructor's
  /// arguments, one per line, by the constructor's [types]. As [encodeCall].
  Future<String> encodeDeploy(String code, String types, String arguments);

  /// What a call of [function] returned, one value per line, by the types in
  /// its second pair of brackets, "balanceOf(address)(uint256)"; '' when it
  /// names none. Throws contract_result when the data does not match them.
  Future<String> decodeResult(String function, String output);
  Future<int> transferFee(int gasPrice);
  Future<int> openingFee(int gasPrice);
  Future<void> closeWallet();

  /// "1.5" -> base units.
  Future<int> parseAmount(String text);

  /// '' when coins may go from [from] (40 hex digits) to the address a
  /// person gave as [to] ("qwd2…" or 0x and 40 hex digits), else the code
  /// of the reason.
  Future<String> validRecipient(String to, String from);

  /// The text form ("qwd2…") of an address held as 40 hex digits. The app
  /// keeps addresses as hex and never computes the text or its checksum.
  Future<String> addressText(String hex);

  /// The text form ("qwdkey2…") of a key id held as 40 hex digits.
  Future<String> keyIdText(String hex);

  /// The 40 hex digits of an address a person typed, pasted or scanned;
  /// throws [CoreError] with address_bare_hex, address_checksum,
  /// address_key_id, address_version or recipient_format.
  Future<String> parseAddress(String text);

  /// Keeps the screen out of screenshots and the app switcher.
  Future<void> setSecure(bool on);
}

// What the two cores, the phone's and the desktop's, send and read alike.

Map<String, Object> networkArgs(NetworkInfo n) => {
  'chainTag': n.chainTag,
  'chainId': n.chainId,
  'primary': n.primary.name,
  'secondary': n.secondary.name,
  'primaryPaused': n.primary.paused,
  'maxGasPrice': n.maxGasPrice,
};

String stakeMethod(StakeKind kind) => switch (kind) {
  StakeKind.stake => 'buildStake',
  StakeKind.unstake => 'buildUnstake',
  StakeKind.withdraw => 'buildWithdraw',
};

/// The answer of wordsWithPrefix: comma-separated, '' for none.
List<String> wordsOf(String v) => v.isEmpty ? const [] : v.split(',');

/// The answer of findIdentitySchemes: "primary,secondary".
(String, String) schemePairOf(String v) {
  final i = v.indexOf(',');
  return (v.substring(0, i), v.substring(i + 1));
}

/// The answer of a build call, with its bytes as the core at hand carries them.
SignedTx signedTxOf(Map<Object?, Object?> m, Uint8List bytes) => SignedTx(
  bytes: bytes,
  hash: m['hash'] as String,
  fee: m['fee'] as int,
  gas: m['gas'] as int,
  height: m['height'] as int,
  contract: m['contract'] as String,
);

/// The answer of openWallet.
WalletInfo walletInfoOf(Map<Object?, Object?> m) {
  final w = WalletInfo(
    address: m['address'] as String,
    primaryKeyId: m['primaryKeyId'] as String,
    secondaryKeyId: m['secondaryKeyId'] as String,
    primaryScheme: m['primaryScheme'] as String,
    secondaryScheme: m['secondaryScheme'] as String,
  );
  final np = m['networkPrimary'] as String;
  final ns = m['networkSecondary'] as String;
  return np == w.primaryScheme && ns == w.secondaryScheme
      ? w
      : w.withCurrent(
          np,
          ns,
          m['currentPrimaryKeyId'] as String,
          m['currentSecondaryKeyId'] as String,
        );
}

/// The calls both cores make alike: the phone's over its method channel, the
/// desktop's into the shared library. Each core adds the calls that carry a
/// phrase, which travels differently.
abstract class CallingQwidCore implements QwidCore {
  /// The answer of [method]; throws [CoreError].
  @protected
  Future<T> invoke<T>(String method, [Object? args]);

  /// A build method's answer, its bytes decoded as the transport carries them.
  @protected
  Future<SignedTx> invokeTx(String method, Map<String, Object> args);

  @override
  Future<void> selfTest() => invoke<void>('selfTest');

  @override
  Future<int> setNetwork(NetworkInfo n) =>
      invoke<int>('setNetwork', networkArgs(n));

  @override
  Future<List<String>> wordsWithPrefix(String prefix) async =>
      wordsOf(await invoke<String>('wordsWithPrefix', prefix));

  @override
  Future<SignedTx> buildRegistration({
    required bool vouched,
    required bool slotPrimary,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) => invokeTx(vouched ? 'buildRegisterVouched' : 'buildRegisterSpare', {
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
  }) => invoke<int>('registrationFee', {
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
  }) => invokeTx('buildTransfer', {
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
    bool recovery = true,
    // A method of its own: a core that does not have it fails.
  }) => invokeTx(recovery ? 'buildOpening' : 'buildOpeningWithoutRecovery', {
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
  }) => invokeTx(stakeMethod(kind), {
    'account': account,
    'amount': amount,
    'gasPrice': gasPrice,
    'height': height,
    'sendingTime': sendingTime,
    'nonce': nonce,
  });

  @override
  Future<SignedTx> buildContractTx({
    required String? to,
    required String data,
    required int amount,
    required int gas,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) => invokeTx(to == null ? 'buildDeploy' : 'buildContractCall', {
    'to': ?to,
    'data': data,
    'amount': amount,
    'gas': gas,
    'gasPrice': gasPrice,
    'height': height,
    'sendingTime': sendingTime,
    'nonce': nonce,
  });

  @override
  Future<({int min, int estimate, int max})> contractGas({
    required bool deploy,
    required String data,
  }) async {
    final m = await invoke<Map<Object?, Object?>>('contractGas', {
      'deploy': deploy,
      'data': data,
    });
    return (
      min: m['min'] as int,
      estimate: m['estimate'] as int,
      max: m['max'] as int,
    );
  }

  @override
  Future<String> encodeCall(String function, String arguments) =>
      invoke<String>('encodeCall', {
        'function': function,
        'arguments': arguments,
      });

  @override
  Future<String> encodeDeploy(String code, String types, String arguments) =>
      invoke<String>('encodeDeploy', {
        'code': code,
        'types': types,
        'arguments': arguments,
      });

  @override
  Future<String> decodeResult(String function, String output) =>
      invoke<String>('decodeResult', {'function': function, 'output': output});

  @override
  Future<int> transferFee(int gasPrice) => invoke<int>('transferFee', gasPrice);

  @override
  Future<int> openingFee(int gasPrice) => invoke<int>('openingFee', gasPrice);

  @override
  Future<void> closeWallet() => invoke<void>('closeWallet');

  @override
  Future<int> parseAmount(String text) => invoke<int>('parseAmount', text);

  @override
  Future<String> validRecipient(String to, String from) =>
      invoke<String>('validRecipient', {'to': to, 'from': from});

  @override
  Future<String> addressText(String hex) => invoke<String>('addressText', hex);

  @override
  Future<String> keyIdText(String hex) => invoke<String>('keyIdText', hex);

  @override
  Future<String> parseAddress(String text) =>
      invoke<String>('parseAddress', text);
}

class ChannelQwidCore extends CallingQwidCore {
  static const _ch = MethodChannel('qwidchain/core');

  @override
  Future<T> invoke<T>(String method, [Object? args]) async {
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

  @override
  Future<SignedTx> invokeTx(String method, Map<String, Object> args) async {
    final m = await invoke<Map<Object?, Object?>>(method, args);
    return signedTxOf(m, m['bytes'] as Uint8List);
  }

  @override
  Future<Uint8List> newPhrase() => invoke<Uint8List>('newPhrase');

  @override
  Future<void> checkPhrase(Uint8List phrase) =>
      invoke<void>('checkPhrase', phrase);

  @override
  Future<WalletInfo> openWallet(
    Uint8List phrase, {
    String? identityPrimary,
    String? identitySecondary,
  }) async {
    final m = await invoke<Map<Object?, Object?>>('openWallet', {
      'phrase': phrase,
      'identityPrimary': identityPrimary ?? '',
      'identitySecondary': identitySecondary ?? '',
    });
    return walletInfoOf(m);
  }

  @override
  Future<(String, String)> findIdentitySchemes(
    Uint8List phrase,
    String primaryKeyId,
    String secondaryKeyId,
  ) async {
    return schemePairOf(
      await invoke<String>('findIdentitySchemes', {
        'phrase': phrase,
        'primaryKeyId': primaryKeyId,
        'secondaryKeyId': secondaryKeyId,
      }),
    );
  }

  @override
  Future<void> setSecure(bool on) => invoke<void>('setSecure', on);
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
