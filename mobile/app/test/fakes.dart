import 'dart:math';
import 'dart:typed_data';

import 'package:qwidchain/api/api_client.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/core/qwid_core.dart';
import 'package:qwidchain/storage/app_store.dart';
import 'package:qwidchain/storage/secret_store.dart';
import 'package:qwidchain/wallet/send_planner.dart';
import 'package:qwidchain/wallet/session.dart';

/// An API whose answers a test scripts.
class FakeApi implements ApiClient {
  /// Answers of submit, in order; the last one repeats.
  List<SubmitResult> submits = [const Accepted()];
  final List<Uint8List> posted = [];
  void Function()? onSubmit;

  /// hash -> status; absent = 404. [statusFails] makes status throw.
  final Map<String, TxInfo> statuses = {};
  bool statusFails = false;

  /// A slow server: the answer to a status waits for it.
  Future<void>? statusWait;

  NetworkInfo net = netInfo();
  AccountInfo acct = const AccountInfo(
    address: 'aa',
    balance: 0,
    height: 1,
    hasPolicy: false,
  );
  KeyState? keyState;
  List<HistoryPage> pages = [const HistoryPage([], '')];
  String? fail;

  @override
  Future<SubmitResult> submit(Uint8List bytes) async {
    onSubmit?.call();
    posted.add(bytes);
    final i = posted.length - 1;
    return submits[i < submits.length ? i : submits.length - 1];
  }

  @override
  Future<TxInfo?> status(String hash) async {
    if (statusFails) throw const ApiException('unreachable');
    await statusWait;
    return statuses[hash];
  }

  @override
  Future<NetworkInfo> network() async {
    networkCalls++;
    if (fail != null) throw ApiException(fail!);
    return net;
  }

  @override
  Future<AccountInfo> account(String address) async {
    if (fail != null) throw ApiException(fail!);
    final b = balanceByAddress[address];
    return b == null
        ? acct
        : AccountInfo(address: address, balance: b, height: 100, hasPolicy: false);
  }

  /// Answers for single addresses, before the defaults [acct] and [keyState].
  final balanceByAddress = <String, int>{};
  final keysByAddress = <String, KeyState?>{};

  int networkCalls = 0;
  final keyIdsAsked = <List<String>>[];
  @override
  Future<KeyState?> keys(String address, List<String> keyIds) async {
    keyIdsAsked.add(List.of(keyIds));
    return keysByAddress.containsKey(address) ? keysByAddress[address] : keyState;
  }

  ValidatorList validatorList = const ValidatorList(
    height: 1,
    indexedHeight: 1,
    window: 1000,
    validators: [],
  );
  StakingInfo stakingInfo = const StakingInfo(
    height: 1,
    pacingBlocks: 36,
    minStake: 100000000000,
    positions: [],
  );
  bool stakingFails = false;
  int validatorCalls = 0, stakingCalls = 0;
  @override
  Future<ValidatorList> validators() async {
    validatorCalls++;
    if (stakingFails) throw const ApiException('unreachable');
    return validatorList;
  }

  @override
  Future<StakingInfo> staking(String address) async {
    stakingCalls++;
    if (stakingFails) throw const ApiException('unreachable');
    return stakingInfo;
  }

  /// Answers of a contract read and of trial runs, in order; the last one
  /// repeats, and an [ApiException] among them is thrown.
  List<Object> contractAnswers = [const ContractAnswer(ok: true, gas: 50000)];
  final contractAsks = <String>[];
  Future<ContractAnswer> _contract(String ask) async {
    contractAsks.add(ask);
    final a =
        contractAnswers[min(contractAsks.length, contractAnswers.length) - 1];
    if (a is ApiException) throw a;
    return a as ContractAnswer;
  }

  @override
  Future<ContractAnswer> readContract(String contract, String data) =>
      _contract('read $contract $data');
  @override
  Future<ContractAnswer> simulate({
    required String from,
    required String? to,
    required int amount,
    required String data,
  }) => _contract('try ${to ?? 'new'} $amount $data');

  @override
  Future<HistoryPage> history(
    String address, {
    String? cursor,
    int limit = 50,
  }) async {
    if (fail != null) throw ApiException(fail!);
    return pages[cursor == null || cursor.isEmpty ? 0 : int.parse(cursor)];
  }

  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);
}

NetworkInfo netInfo({
  String tag = 'aa',
  bool primaryPaused = false,
  int height = 100,
  int maxGasPrice = 100000,
  DateTime? serverTime,
}) => NetworkInfo(
  serverTime: serverTime,
  chainTag: tag.length == 2 ? tag * 32 : tag,
  chainId: 23,
  nodeHeight: height,
  indexedHeight: height,
  defaultGasPrice: 10,
  maxGasPrice: maxGasPrice,
  primary: SchemeInfo('Falcon-padded-512', primaryPaused, 897),
  secondary: SchemeInfo('MAYO-2', !primaryPaused, 4912),
  blockInterval: 10,
);

TxInfo tx(
  String hash,
  String state, {
  int confirmations = 0,
  bool isFinal = false,
  String direction = '',
  int amount = 5,
  String kind = 'transfer',
  String recipient = 'r',
  String executionStatus = 'unknown',
  String executionReason = '',
  String contractAddress = '',
}) => TxInfo(
  hash: hash,
  kind: kind,
  state: state,
  sender: 's',
  recipient: recipient,
  amount: amount,
  fee: 300000,
  height: state == 'pending' ? -1 : 10,
  confirmations: confirmations,
  isFinal: isFinal,
  direction: direction,
  executionStatus: executionStatus,
  executionReason: executionReason,
  contractAddress: contractAddress,
);

/// A core that signs nothing real and records what it was asked.
class FakeCore implements QwidCore {
  String? selfTestError;
  static const phrase =
      'w1 w2 w3 w4 w5 w6 w7 w8 w9 w10 w11 w12 w13 w14 w15 w16 w17 w18 w19 w20 w21 w22 w23 w24';
  WalletInfo info = WalletInfo(
    address: 'ab' * 20,
    primaryKeyId: 'p1',
    secondaryKeyId: 's1',
  );
  final List<String> calls = [];
  bool open = false;
  int openingFee_ = (30000 + 100 * (897 + 4 + 17 + 40)) * 10;

  @override
  Future<void> selfTest() async {
    if (selfTestError != null) throw CoreError(selfTestError!);
  }

  @override
  Future<int> setNetwork(NetworkInfo n) async {
    net = n;
    networkSet = true;
    open = false;
    return n.maxGasPrice;
  }

  @override
  Future<Uint8List> newPhrase() async =>
      Uint8List.fromList(phrase.codeUnits).asUnmodifiableView();

  @override
  Future<void> checkPhrase(Uint8List p) async {
    final words = String.fromCharCodes(p).split(' ');
    if (words.length != 24) throw const CoreError('phrase_word_count');
    if (words.contains('bad')) throw const CoreError('phrase_checksum');
  }

  @override
  Future<WalletInfo> openWallet(
    Uint8List p, {
    String? identityPrimary,
    String? identitySecondary,
  }) async {
    calls.add('open');
    open = true;
    await onOpen?.call();
    final n = net ?? netInfo();
    final ip = identityPrimary ?? n.primary.name;
    final isec = identitySecondary ?? n.secondary.name;
    identities.add('$ip/$isec');
    final own = ip == defaultPrimary && isec == defaultSecondary && !foreign;
    final w = WalletInfo(
      address: own ? info.address : 'addr-$ip-$isec',
      primaryKeyId: keyId(ip, true),
      secondaryKeyId: keyId(isec, false),
      primaryScheme: ip,
      secondaryScheme: isec,
    );
    return ip == n.primary.name && isec == n.secondary.name
        ? w
        : w.withCurrent(
            n.primary.name,
            n.secondary.name,
            keyId(n.primary.name, true),
            keyId(n.secondary.name, false),
          );
  }

  static const defaultPrimary = 'Falcon-padded-512';
  static const defaultSecondary = 'MAYO-2';

  /// The network last set, the identity schemes of every open, and whether
  /// the phrase is one that gives the stored keys under no scheme.
  NetworkInfo? net;
  bool networkSet = false;

  @override
  Future<List<String>> wordsWithPrefix(String prefix) async => [
    for (final w in const ['abandon', 'ability', 'able', 'zone', 'zoo'])
      if (prefix.length >= 2 && w.startsWith(prefix.toLowerCase())) w,
  ];
  final identities = <String>[];
  bool foreign = false;

  /// The key id the fake phrase gives for a scheme and slot.
  String keyId(String scheme, bool primary) => scheme == defaultPrimary && primary
      ? info.primaryKeyId
      : scheme == defaultSecondary && !primary
      ? info.secondaryKeyId
      : 'kid-$scheme-${primary ? 'p' : 's'}';

  @override
  Future<(String, String)> findIdentitySchemes(
    Uint8List p,
    String primaryKeyId,
    String secondaryKeyId,
  ) async {
    if (foreign ||
        primaryKeyId != info.primaryKeyId ||
        secondaryKeyId != info.secondaryKeyId) {
      throw const CoreError('wallet_mismatch');
    }
    return (defaultPrimary, defaultSecondary);
  }

  @override
  Future<SignedTx> buildRegistration({
    required bool vouched,
    required bool slotPrimary,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) async {
    if (!open) throw const CoreError('wallet_closed');
    calls.add(
      '${vouched ? 'register_key' : 'register_spare'} ${slotPrimary ? 'primary' : 'secondary'} @$height',
    );
    gasPrices.add(gasPrice);
    return SignedTx(
      bytes: Uint8List.fromList([4, vouched ? 1 : 0]),
      hash: vouched ? 'regkey1' : 'regspare1',
      fee: await registrationFee(
        vouched: vouched,
        slotPrimary: slotPrimary,
        gasPrice: gasPrice,
      ),
      gas: 0,
      height: height,
    );
  }

  @override
  Future<int> registrationFee({
    required bool vouched,
    required bool slotPrimary,
    required int gasPrice,
    String? identityPrimary,
    String? identitySecondary,
  }) async => (vouched ? 250000 : 500000) * gasPrice;

  @override
  Future<SignedTx> buildTransfer({
    required String to,
    required int amount,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) async {
    if (!open) throw const CoreError('wallet_closed');
    calls.add('transfer $to $amount @$height');
    gasPrices.add(gasPrice);
    return SignedTx(
      bytes: Uint8List.fromList([2, amount % 256]),
      hash: 'tx1',
      fee: 30000 * gasPrice,
      gas: 30000,
      height: height,
    );
  }

  @override
  Future<SignedTx> buildOpening({
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
    bool recovery = true,
  }) async {
    if (!open) throw const CoreError('wallet_closed');
    calls.add('opening${recovery ? '' : ' without recovery'} @$height');
    gasPrices.add(gasPrice);
    return SignedTx(
      bytes: Uint8List.fromList([1]),
      hash: 'open1',
      fee: openingFee_ - (recovery ? 0 : 2000 * gasPrice),
      gas: 0,
      height: height,
    );
  }

  @override
  Future<SignedTx> buildStakeOp({
    required StakeKind kind,
    required int account,
    required int amount,
    required int gasPrice,
    required int height,
    required int sendingTime,
    required int nonce,
  }) async {
    if (!open) throw const CoreError('wallet_closed');
    calls.add('${kind.name} $account $amount @$height');
    gasPrices.add(gasPrice);
    return SignedTx(
      bytes: Uint8List.fromList([3, kind.index, account]),
      hash: '${kind.name}$account',
      fee: 30000 * gasPrice,
      gas: 30000,
      height: height,
    );
  }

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
  }) async {
    if (!open) throw const CoreError('wallet_closed');
    calls.add('${to ?? 'new'} $data $amount gas $gas @$height');
    gasPrices.add(gasPrice);
    return SignedTx(
      bytes: Uint8List.fromList([5]),
      hash: to == null ? 'deploy1' : 'call1',
      fee: gas * gasPrice,
      gas: gas,
      height: height,
      contract: to == null ? 'qwd2computed' : '',
    );
  }

  @override
  Future<({int min, int estimate, int max})> contractGas({
    required bool deploy,
    required String data,
  }) async => (min: 20000, estimate: 200000, max: 13700000);
  String encoded = 'c0de';
  @override
  Future<String> encodeCall(String function, String arguments) async {
    if (!function.contains('(')) throw const CoreError('abi_function');
    return encoded;
  }

  @override
  Future<String> encodeDeploy(
    String code,
    String types,
    String arguments,
  ) async => code;
  @override
  Future<String> decodeResult(String function, String output) async {
    if (output == 'bad0') throw const CoreError('contract_result');
    return function.endsWith(')(uint256)') ? '42' : '';
  }

  /// The gas price of every transaction built, in order.
  final gasPrices = <int>[];

  @override
  Future<int> transferFee(int gasPrice) async => 30000 * gasPrice;
  @override
  Future<int> openingFee(int gasPrice) async => openingFee_;

  /// Calls of [closeWallet], and what each does besides.
  int closes = 0;
  Future<void> Function()? onClose;

  /// What an open does before it answers.
  Future<void> Function()? onOpen;
  @override
  Future<void> closeWallet() async {
    closes++;
    if (open) calls.add('close');
    open = false;
    await onClose?.call();
  }

  @override
  Future<int> parseAmount(String text) async {
    final v = double.tryParse(text);
    if (v == null) throw const CoreError('amount_format');
    return (v * 100000000).round();
  }

  @override
  Future<String> validRecipient(String to, String from) async {
    try {
      return (await parseAddress(to)) == from ? 'recipient_self' : '';
    } on CoreError catch (e) {
      return e.code;
    }
  }

  @override
  Future<String> addressText(String hex) async => fakeAddressText(hex);
  @override
  Future<String> keyIdText(String hex) async => fakeKeyIdText(hex);
  @override
  Future<String> parseAddress(String text) async => fakeParseAddress(text);

  bool secure = false;
  @override
  Future<void> setSecure(bool on) async => secure = on;
}

class FakeSecrets implements SecretStore {
  Uint8List? stored;
  bool allow = true;
  bool deviceLock = true;
  int prompts = 0;

  /// Runs while the user is asked for the lock.
  Future<void> Function()? onRead;
  @override
  Future<bool> deviceLockSet() async => deviceLock;
  @override
  Future<bool> hasPhrase() async => stored != null;
  @override
  Future<void> savePhrase(Uint8List phrase, {String reason = ''}) async {
    saveReasons.add(reason);
    stored = Uint8List.fromList(phrase);
    lost = false;
  }

  /// The keystore destroyed the key: the stored copy cannot be read.
  bool lost = false;
  final saveReasons = <String>[];
  @override
  Future<bool> phraseLost() async => lost;
  @override
  Future<void> authenticate(String reason) async {
    if (!deviceLock) throw const NoDeviceLock();
    prompts++;
    if (!allow) throw const NotAuthenticated();
  }

  @override
  Future<Uint8List> readPhrase(String reason) async {
    if (lost || stored == null) throw const PhraseLost();
    await authenticate(reason);
    await onRead?.call();
    return Uint8List.fromList(stored!);
  }

  @override
  Future<void> delete() async => stored = null;
}

/// An account opened with its primary key: the other key's id is its spare.
const opened = KeyState(
  primaryKeys: ['p1'],
  secondaryKeys: [],
  hasCommitments: true,
  boundElsewhere: [],
  spareCommit: 's1',
);
const unopened = KeyState(
  primaryKeys: [],
  secondaryKeys: [],
  hasCommitments: false,
  boundElsewhere: [],
);

/// Everything a Session needs, faked; [withWallet] seeds a stored wallet.
class Harness {
  /// The stored server address is one the app may not use.
  bool refuseAddress = false;

  Harness({
    bool withWallet = true,
    bool created = true,
    int balance = 500000000,
    KeyState? keys = opened,
    bool otherSchemes = true,
  }) {
    api.acct = AccountInfo(
      address: core.info.address,
      balance: balance,
      height: 100,
      hasPolicy: false,
    );
    api.keyState = keys;
    if (withWallet) {
      secrets.stored = Uint8List.fromList(FakeCore.phrase.codeUnits);
      store.values[keyWallet] =
          '{"address":"${core.info.address}","primaryKeyId":"p1","secondaryKeyId":"s1"}';
      if (created) store.values['$keyCreated.${core.info.address}'] = '1';
    }
    services = Services(
      core: core,
      secrets: secrets,
      store: store,
      apiFor: (u) {
        if (refuseAddress || !baseUrlAllowed(u, debug: false)) {
          throw const ApiException('insecure_address');
        }
        return api;
      },
      defaultApi: 'https://api.example',
      now: () => now,
      random: Random(7),
      pollInterval: const Duration(seconds: 5),
      openingWait: const Duration(seconds: 30),
      otherSchemes: otherSchemes,
    );
    session = Session(services);
  }
  final api = FakeApi();
  final core = FakeCore();
  final secrets = FakeSecrets();
  final store = MemoryAppStore();
  DateTime now = DateTime.utc(2026, 12, 13, 12);
  late final Services services;
  late final Session session;

  Future<Session> ready() async {
    await session.boot();
    if (session.stage == Stage.locked) await session.unlock('r');
    return session;
  }
}

// The fake core's address text: the shape of the real one (prefix, version
// "2", 32 characters over bech32's alphabet, 6 more), with a stand-in for
// the checksum - the real codec is the Go core's (mobile/core), which the
// app calls for every conversion and never reimplements.
const _alphabet = 'qpzry9x8gf2tvdw0s3jn54khce6mua7l';
const _fakeSum = 'cccccc';

String _fakeText(String prefix, String hex) {
  final acc = BigInt.parse(hex.isEmpty ? '0' : hex, radix: 16);
  final out = StringBuffer();
  for (var i = 0; i < 32; i++) {
    out.write(_alphabet[((acc >> (5 * (31 - i))) & BigInt.from(31)).toInt()]);
  }
  return '${prefix}2$out$_fakeSum';
}

/// "qwd2…" for 40 hex digits (other test ids pass through as they are).
String fakeAddressText(String hex) =>
    RegExp(r'^[0-9a-f]{40}$').hasMatch(hex) ? _fakeText('qwd', hex) : hex;
String fakeKeyIdText(String hex) =>
    RegExp(r'^[0-9a-f]{40}$').hasMatch(hex) ? _fakeText('qwdkey', hex) : hex;

/// The core's ParseAddress with its codes.
String fakeParseAddress(String typed) {
  final t = typed.trim();
  if (RegExp(r'^0x[0-9a-fA-F]{40}$').hasMatch(t)) return t.substring(2).toLowerCase();
  if (RegExp(r'^[0-9a-fA-F]{40}$').hasMatch(t)) throw const CoreError('address_bare_hex');
  if (t != t.toLowerCase() && t != t.toUpperCase()) throw const CoreError('recipient_format');
  final s = t.toLowerCase();
  if (s.startsWith('qwdkey')) throw const CoreError('address_key_id');
  if (!s.startsWith('qwd') || s.length != 42) throw const CoreError('recipient_format');
  final body = s.substring(4, 36);
  if (body.split('').any((c) => !_alphabet.contains(c))) throw const CoreError('recipient_format');
  if (s.substring(36) != _fakeSum) throw const CoreError('address_checksum');
  if (s[3] != '2') throw const CoreError('address_version');
  var acc = BigInt.zero;
  for (final c in body.split('')) {
    acc = (acc << 5) | BigInt.from(_alphabet.indexOf(c));
  }
  return acc.toRadixString(16).padLeft(40, '0');
}
