import 'dart:typed_data';

import 'package:qwidchain/api/api_client.dart';
import 'package:qwidchain/api/models.dart';

/// An API whose answers a test scripts.
class FakeApi implements ApiClient {
  /// Answers of submit, in order; the last one repeats.
  List<SubmitResult> submits = [const Accepted()];
  final List<Uint8List> posted = [];
  void Function()? onSubmit;

  /// hash -> status; absent = 404. [statusFails] makes status throw.
  final Map<String, TxInfo> statuses = {};
  bool statusFails = false;

  NetworkInfo net = netInfo();
  AccountInfo acct = const AccountInfo(address: 'aa', balance: 0, height: 1, hasPolicy: false);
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
    return statuses[hash];
  }


  @override
  Future<NetworkInfo> network() async {
    if (fail != null) throw ApiException(fail!);
    return net;
  }

  @override
  Future<AccountInfo> account(String address) async {
    if (fail != null) throw ApiException(fail!);
    return acct;
  }

  @override
  Future<KeyState?> keys(String address, List<String> keyIds) async => keyState;

  @override
  Future<HistoryPage> history(String address, {String? cursor, int limit = 50}) async {
    if (fail != null) throw ApiException(fail!);
    return pages[cursor == null || cursor.isEmpty ? 0 : int.parse(cursor)];
  }

  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);
}

NetworkInfo netInfo({String tag = 'aa', bool primaryPaused = false, int height = 100, int maxGasPrice = 100000}) =>
    NetworkInfo(
      chainTag: tag * 32,
      chainId: 23,
      nodeHeight: height,
      indexedHeight: height,
      defaultGasPrice: 10,
      maxGasPrice: maxGasPrice,
      primary: SchemeInfo('Falcon-padded-512', primaryPaused),
      secondary: SchemeInfo('MAYO-2', !primaryPaused),
      blockInterval: 10,
    );

TxInfo tx(String hash, String state, {int confirmations = 0, bool isFinal = false, String direction = '', int amount = 5}) =>
    TxInfo(
      hash: hash,
      kind: 'transfer',
      state: state,
      sender: 's',
      recipient: 'r',
      amount: amount,
      fee: 300000,
      height: state == 'pending' ? -1 : 10,
      confirmations: confirmations,
      isFinal: isFinal,
      direction: direction,
    );
