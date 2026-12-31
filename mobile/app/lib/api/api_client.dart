import 'dart:async';
import 'dart:convert';
import 'dart:io' show HttpDate, SocketException;
import 'dart:typed_data';

import 'package:http/http.dart' as http;

import 'models.dart';

String _hex(Uint8List b) {
  const d = '0123456789abcdef';
  final s = StringBuffer();
  for (final x in b) {
    s
      ..write(d[x >> 4])
      ..write(d[x & 15]);
  }
  return s.toString();
}

/// Whether [base] may be used: https, or plain http to this machine in a
/// debug build (the emulator's 10.0.2.2, or localhost through adb reverse).
bool baseUrlAllowed(Uri base, {required bool debug}) {
  if (base.host.isEmpty) return false;
  if (base.scheme == 'https') return true;
  return debug &&
      base.scheme == 'http' &&
      const {'localhost', '127.0.0.1', '10.0.2.2'}.contains(base.host);
}

class ApiClient {
  ApiClient(
    this.base, {
    http.Client? client,
    required bool debug,
    this.timeout = const Duration(seconds: 15),
  }) : _http = client ?? http.Client() {
    if (!baseUrlAllowed(base, debug: debug)) {
      throw const ApiException('insecure_address');
    }
  }

  final Uri base;
  final Duration timeout;
  final http.Client _http;

  Uri _u(String path, [Map<String, dynamic>? query]) => base.replace(
    path: '${base.path.replaceAll(RegExp(r'/+$'), '')}/v1$path',
    queryParameters: query,
  );

  /// A read: the decoded body of a 200, else an [ApiException].
  Future<(Map<String, dynamic>, http.Response)> _get(Uri u) =>
      _read(() => _http.get(u));

  Future<(Map<String, dynamic>, http.Response)> _read(
    Future<http.Response> Function() ask,
  ) async {
    final http.Response r;
    try {
      r = await ask().timeout(timeout);
    } on TimeoutException {
      throw const ApiException('unreachable');
    } on SocketException {
      throw const ApiException('unreachable');
    } on http.ClientException {
      throw const ApiException('unreachable');
    }
    if (r.statusCode == 200) {
      try {
        return (jsonDecode(r.body) as Map<String, dynamic>, r);
      } catch (_) {
        throw ApiException('bad_answer', r.statusCode);
      }
    }
    if (r.statusCode == 429) throw ApiException('busy', 429);
    throw ApiException(_code(r.body) ?? 'bad_answer', r.statusCode);
  }

  static String? _code(String body, [String field = 'code']) {
    try {
      final e = (jsonDecode(body) as Map<String, dynamic>)['error'];
      return e is Map<String, dynamic> ? e[field] as String? : null;
    } catch (_) {
      return null;
    }
  }

  Future<NetworkInfo> network() async {
    final (j, r) = await _get(_u('/network'));
    DateTime? at;
    final d = r.headers['date'];
    if (d != null) {
      try {
        at = HttpDate.parse(d);
      } catch (_) {}
    }
    try {
      return NetworkInfo.fromJson(j, serverTime: at);
    } catch (_) {
      throw const ApiException('bad_answer', 200);
    }
  }

  Future<AccountInfo> account(String address) async {
    final (j, _) = await _get(_u('/accounts/0x$address'));
    try {
      return AccountInfo.fromJson(j);
    } catch (_) {
      throw const ApiException('bad_answer', 200);
    }
  }

  /// Every delegated account holding stake, with its statistics.
  Future<ValidatorList> validators() async {
    final (j, _) = await _get(_u('/validators'));
    try {
      return ValidatorList.fromJson(j);
    } catch (_) {
      throw const ApiException('bad_answer', 200);
    }
  }

  /// The staking positions of an address.
  Future<StakingInfo> staking(String address) async {
    final (j, _) = await _get(_u('/accounts/0x$address/staking'));
    try {
      return StakingInfo.fromJson(j);
    } catch (_) {
      throw const ApiException('bad_answer', 200);
    }
  }

  /// The key state, or null when the API cannot tell (a 503, any error, an
  /// answer that does not parse): the caller then opens nothing and sends
  /// nothing.
  Future<KeyState?> keys(String address, List<String> keyIds) async {
    try {
      final (j, _) = await _get(
        _u('/accounts/0x$address/keys', {
          'keyId': [for (final k in keyIds) '0x$k'],
        }),
      );
      return KeyState.fromJson(j);
    } catch (_) {
      return null;
    }
  }

  Future<HistoryPage> history(
    String address, {
    String? cursor,
    int limit = 50,
  }) async {
    final (j, _) = await _get(
      _u('/accounts/0x$address/transactions', {
        'limit': '$limit',
        if (cursor != null && cursor.isNotEmpty) 'cursor': cursor,
      }),
    );
    try {
      return HistoryPage([
        for (final t in (j['transactions'] as List<dynamic>))
          TxInfo.fromJson(t as Map<String, dynamic>),
      ], (j['next'] as String?) ?? '');
    } catch (_) {
      throw const ApiException('bad_answer', 200);
    }
  }

  /// Asks [contract] (40 hex digits) to run [data] (hex digits) without a
  /// transaction: nothing changes and nothing is paid.
  Future<ContractAnswer> readContract(String contract, String data) =>
      _contract('/contracts/0x$contract/read', {'data': '0x$data'});

  /// Tries a call, or without [to] a deployment, as the next block would run
  /// it, for the gas to declare. Nothing is sent.
  Future<ContractAnswer> simulate({
    required String from,
    required String? to,
    required int amount,
    required String data,
  }) => _contract('/contracts/simulate', {
    'sender': '0x$from',
    if (to != null) 'recipient': '0x$to',
    'amount': '$amount',
    'data': '0x$data',
  });

  Future<ContractAnswer> _contract(String path, Map<String, String> body) async {
    final (j, _) = await _read(
      () => _http.post(
        _u(path),
        headers: {'content-type': 'application/json'},
        body: jsonEncode(body),
      ),
    );
    try {
      return ContractAnswer.fromJson(j);
    } catch (_) {
      throw const ApiException('bad_answer', 200);
    }
  }

  /// Posts signed bytes once. Never throws: every failure is a [SubmitResult].
  Future<SubmitResult> submit(Uint8List bytes) async {
    final http.Response r;
    try {
      r = await _http
          .post(
            _u('/transactions'),
            headers: {'content-type': 'application/json'},
            body: jsonEncode({'raw': _hex(bytes)}),
          )
          .timeout(timeout);
    } catch (_) {
      return const Unknown();
    }
    switch (r.statusCode) {
      case 202:
        return const Accepted();
      case 422:
        return Refused(_code(r.body, 'reason') ?? 'refused');
      case 400 || 413:
        return const Refused('malformed');
      case 429:
        final s = int.tryParse(r.headers['retry-after'] ?? '');
        return Busy(
          s == null || s < 1
              ? const Duration(seconds: 30)
              : s < maxBusyWait.inSeconds
              ? Duration(seconds: s)
              : maxBusyWait,
        );
      default:
        return const Unknown();
    }
  }

  /// The status of a transaction; null when the API knows no such hash (404).
  /// Throws [ApiException] when it could not be read.
  Future<TxInfo?> status(String hash) async {
    try {
      final (j, _) = await _get(_u('/transactions/$hash'));
      return TxInfo.fromJson(j);
    } on ApiException catch (e) {
      if (e.status == 404) return null;
      rethrow;
    }
  }
}
