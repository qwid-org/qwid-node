/// What the public API (docs/api-v1.md) answers, as the wallet uses it.
/// Amounts are integers of base units (1 QWD = 100,000,000).
library;

int _amount(Object? v) => v == null ? 0 : int.parse(v as String);

class SchemeInfo {
  const SchemeInfo(this.name, this.paused, [this.publicKeyBytes = 0]);
  final String name;
  final bool paused;
  final int publicKeyBytes;
}

class NetworkInfo {
  const NetworkInfo({
    required this.chainTag,
    required this.chainId,
    required this.nodeHeight,
    required this.indexedHeight,
    required this.defaultGasPrice,
    required this.maxGasPrice,
    required this.primary,
    required this.secondary,
    required this.blockInterval,
    this.serverTime,
  });

  final String chainTag;
  final int chainId;
  final int nodeHeight;
  final int indexedHeight;
  final int defaultGasPrice;

  /// 0 when the API was started without the genesis file.
  final int maxGasPrice;
  final SchemeInfo primary;
  final SchemeInfo secondary;

  /// Seconds; 10 when the API does not serve it.
  final int blockInterval;

  /// The answer's HTTP Date, to notice a wrong phone clock.
  final DateTime? serverTime;

  factory NetworkInfo.fromJson(Map<String, dynamic> j, {DateTime? serverTime}) {
    SchemeInfo s(String k) {
      final m =
          (j['schemes'] as Map<String, dynamic>)[k] as Map<String, dynamic>;
      return SchemeInfo(
        m['name'] as String,
        m['paused'] as bool,
        (m['publicKeyBytes'] as int?) ?? 0,
      );
    }

    return NetworkInfo(
      chainTag: j['chainTag'] as String,
      chainId: j['chainId'] as int,
      nodeHeight: j['nodeHeight'] as int,
      indexedHeight: j['indexedHeight'] as int,
      defaultGasPrice: _amount(j['defaultGasPrice']),
      maxGasPrice: _amount(j['maxGasPrice']),
      primary: s('primary'),
      secondary: s('secondary'),
      blockInterval: (j['blockInterval'] as int?) ?? 10,
      serverTime: serverTime,
    );
  }
}

class AccountInfo {
  const AccountInfo({
    required this.address,
    required this.balance,
    required this.height,
    required this.hasPolicy,
  });
  final String address;
  final int balance;
  final int height;

  /// An escrow or multisig policy in force or waiting to take force.
  final bool hasPolicy;

  factory AccountInfo.fromJson(Map<String, dynamic> j) {
    bool active(Object? p) {
      if (p is! Map<String, dynamic>) return false;
      return ((p['escrowDelay'] as int?) ?? 0) > 0 ||
          ((p['multisigThreshold'] as int?) ?? 0) > 0;
    }

    return AccountInfo(
      address: j['address'] as String,
      balance: _amount(j['balance']),
      height: (j['height'] as int?) ?? 0,
      hasPolicy: active(j['policy']) || active(j['pendingPolicy']),
    );
  }
}

class KeyState {
  const KeyState({
    required this.primaryKeys,
    required this.secondaryKeys,
    required this.hasCommitments,
    required this.boundElsewhere,
  });

  /// Key ids in force, by slot.
  final List<String> primaryKeys;
  final List<String> secondaryKeys;

  /// A spare or recovery commitment, in force or pending.
  final bool hasCommitments;
  final List<String> boundElsewhere;

  bool get unopened =>
      primaryKeys.isEmpty && secondaryKeys.isEmpty && !hasCommitments;

  factory KeyState.fromJson(Map<String, dynamic> j) {
    // Every field must be there with its type: an answer that is not the key
    // state throws (the client then answers "unknown"), it never reads as an
    // account without keys.
    final keys = (j['keys'] as List<dynamic>).cast<Map<String, dynamic>>();
    List<String> slot(bool primary) => [
      for (final k in keys)
        if ((k['primary'] as bool) == primary) k['keyId'] as String,
    ];
    bool set(String k) => (j[k] as String).isNotEmpty;
    return KeyState(
      primaryKeys: slot(true),
      secondaryKeys: slot(false),
      hasCommitments:
          set('recoveryCommit') |
          set('recoveryPending') |
          set('spareCommit') |
          set('sparePending'),
      boundElsewhere: [
        for (final b in j['boundElsewhere'] as List<dynamic>) b as String,
      ],
    );
  }
}

/// A transaction of the history or a status answer.
class TxInfo {
  const TxInfo({
    required this.hash,
    required this.kind,
    required this.state,
    required this.sender,
    required this.recipient,
    required this.amount,
    required this.fee,
    required this.height,
    required this.confirmations,
    required this.isFinal,
    required this.direction,
  });

  final String hash;
  final String kind;

  /// pending, held, confirmed, cancelled, expired.
  final String state;
  final String sender;
  final String recipient;
  final int amount;
  final int fee;

  /// -1 while no block includes it.
  final int height;
  final int confirmations;
  final bool isFinal;

  /// sent, received, self; empty in a status answer.
  final String direction;

  factory TxInfo.fromJson(Map<String, dynamic> j) => TxInfo(
    hash: j['hash'] as String,
    kind: (j['kind'] as String?) ?? '',
    state: j['state'] as String,
    sender: (j['sender'] as String?) ?? '',
    recipient: (j['recipient'] as String?) ?? '',
    amount: _amount(j['amount']),
    fee: _amount(j['fee']),
    height: (j['height'] as int?) ?? -1,
    confirmations: (j['confirmations'] as int?) ?? 0,
    isFinal: (j['final'] as bool?) ?? false,
    direction: (j['direction'] as String?) ?? '',
  );
}

class HistoryPage {
  const HistoryPage(this.transactions, this.next);
  final List<TxInfo> transactions;

  /// Empty at the end.
  final String next;
}

/// The outcome of one POST /v1/transactions.
sealed class SubmitResult {
  const SubmitResult();
}

/// 202: the node took it or already had it.
class Accepted extends SubmitResult {
  const Accepted();
}

/// The node refused these bytes and did not take them (400, 413, 422).
class Refused extends SubmitResult {
  const Refused(this.reason);

  /// One of the API's reasons, or `malformed` for a 400/413.
  final String reason;
}

/// 429: too many requests from this address.
class Busy extends SubmitResult {
  const Busy(this.retryAfter);
  final Duration retryAfter;
}

/// No answer, a 5xx, or 504 outcome_unknown: it may have been taken.
class Unknown extends SubmitResult {
  const Unknown();
}

class ApiException implements Exception {
  const ApiException(this.code, [this.status = 0]);

  /// The API's error code, or `unreachable`, `busy`, `bad_answer`.
  final String code;
  final int status;
  @override
  String toString() => 'ApiException($code, $status)';
}
