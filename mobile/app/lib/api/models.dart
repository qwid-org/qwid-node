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

    // One spelling only: the core reads capitals too, and a tag it takes for
    // the mainnet's must compare equal to it here.
    final tag = j['chainTag'] as String;
    if (!RegExp(r'^[0-9a-f]{64}$').hasMatch(tag)) {
      throw const FormatException('chainTag');
    }
    return NetworkInfo(
      chainTag: tag,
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

    // The API shows an address as text ("address") beside its hex
    // ("addressHex", docs/api-v1.md); the app keeps the hex.
    return AccountInfo(
      address: j['addressHex'] as String,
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
    this.spareCommit = '',
  });

  /// Key ids in force, by slot.
  final List<String> primaryKeys;
  final List<String> secondaryKeys;

  /// A spare or recovery commitment, in force or pending.
  final bool hasCommitments;
  final List<String> boundElsewhere;

  /// The id of the spare key the account committed to (in force), or ''.
  final String spareCommit;

  bool get unopened =>
      primaryKeys.isEmpty && secondaryKeys.isEmpty && !hasCommitments;

  factory KeyState.fromJson(Map<String, dynamic> j) {
    // Every field must be there with its type: an answer that is not the key
    // state throws (the client then answers "unknown"), it never reads as an
    // account without keys.
    final keys = (j['keys'] as List<dynamic>).cast<Map<String, dynamic>>();
    List<String> slot(bool primary) => [
      for (final k in keys)
        if ((k['primary'] as bool) == primary) k['keyIdHex'] as String,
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
        for (final b in j['boundElsewhereHex'] as List<dynamic>) b as String,
      ],
      spareCommit: j['spareCommitHex'] as String,
    );
  }
}

/// One delegated account of GET /v1/validators.
class ValidatorInfo {
  const ValidatorInfo({
    required this.id,
    required this.address,
    required this.operator,
    this.operatorText = '',
    required this.hasOperator,
    required this.totalStaked,
    required this.totalApproximate,
    required this.stakerCount,
    required this.blocksProduced,
    required this.attestations,
    required this.lastBlockHeight,
    required this.lastBlockTime,
    required this.lastAttestationHeight,
    this.shareBlocks,
    this.shareLast,
    this.shareMin,
    this.shareMax,
    this.pendingOperator,
    this.pendingOperatorText = '',
    this.pendingOperatorFrom,
  });
  final int id;

  /// Addresses as 40 hex digits; the Text fields as the API writes them for
  /// people ("qwd2…").
  final String address;
  final String operator;
  final String operatorText;
  final bool hasOperator;
  final int totalStaked;
  final bool totalApproximate;
  final int stakerCount;

  /// Over the list's window of blocks.
  final int blocksProduced;
  final int attestations;
  final int lastBlockHeight;
  final int lastBlockTime;
  final int lastAttestationHeight;

  /// The operator's share, per mille, in the account's recent blocks; null
  /// when it produced none in the window.
  final int? shareBlocks;
  final int? shareLast;
  final int? shareMin;
  final int? shareMax;
  /// Null when no change is pending; '' when the change is to no operator.
  final String? pendingOperator;
  final String pendingOperatorText;
  final int? pendingOperatorFrom;

  factory ValidatorInfo.fromJson(Map<String, dynamic> j) {
    final st = j['stats'] as Map<String, dynamic>;
    final sh = st['rewardShare'] as Map<String, dynamic>?;
    return ValidatorInfo(
      id: j['id'] as int,
      address: j['addressHex'] as String,
      operator: j['operatorHex'] as String,
      operatorText: j['operator'] as String,
      hasOperator: j['hasOperator'] as bool,
      totalStaked: int.parse(j['totalStaked'] as String),
      totalApproximate: j['totalStakedApproximate'] as bool,
      stakerCount: j['stakerCount'] as int,
      blocksProduced: st['blocksProduced'] as int,
      attestations: st['attestations'] as int,
      lastBlockHeight: st['lastBlockHeight'] as int,
      lastBlockTime: st['lastBlockTime'] as int,
      lastAttestationHeight: st['lastAttestationHeight'] as int,
      shareBlocks: sh == null ? null : sh['blocks'] as int,
      shareLast: sh == null ? null : sh['last'] as int,
      shareMin: sh == null ? null : sh['min'] as int,
      shareMax: sh == null ? null : sh['max'] as int,
      pendingOperator: j['pendingOperatorHex'] as String?,
      pendingOperatorText: (j['pendingOperator'] as String?) ?? '',
      pendingOperatorFrom: j['pendingOperatorFrom'] as int?,
    );
  }
}

class ValidatorList {
  const ValidatorList({
    required this.height,
    required this.indexedHeight,
    required this.window,
    required this.validators,
  });
  final int height;
  final int indexedHeight;
  final int window;
  final List<ValidatorInfo> validators;

  factory ValidatorList.fromJson(Map<String, dynamic> j) => ValidatorList(
    height: j['height'] as int,
    indexedHeight: j['indexedHeight'] as int,
    window: j['window'] as int,
    validators: [
      for (final v in j['validators'] as List<dynamic>)
        ValidatorInfo.fromJson(v as Map<String, dynamic>),
    ],
  );
}

/// One staking position of GET /v1/accounts/{address}/staking.
class StakePosition {
  const StakePosition({
    required this.id,
    required this.staked,
    required this.withdrawable,
    required this.locked,
    required this.lastStakeHeight,
    required this.nextChangeAt,
    required this.operational,
  });
  final int id;
  final int staked;

  /// The most a reward withdrawal may take.
  final int withdrawable;

  /// What an unstake may not take now.
  final int locked;
  final int lastStakeHeight;

  /// The first height an own stake or unstake is accepted; 0: not paced.
  final int nextChangeAt;
  final bool operational;

  factory StakePosition.fromJson(Map<String, dynamic> j) => StakePosition(
    id: j['id'] as int,
    staked: int.parse(j['staked'] as String),
    withdrawable: int.parse(j['withdrawable'] as String),
    locked: int.parse(j['locked'] as String),
    lastStakeHeight: j['lastStakeHeight'] as int,
    nextChangeAt: j['nextChangeAt'] as int,
    operational: j['operational'] as bool,
  );
}

class StakingInfo {
  const StakingInfo({
    required this.height,
    required this.pacingBlocks,
    required this.positions,
    this.minStake,
  });
  final int height;
  final int pacingBlocks;

  /// The least a stake stakes and the least an unstake leaves; null when the
  /// API does not know it (it then leaves the rule to the node).
  final int? minStake;
  final List<StakePosition> positions;

  StakePosition? position(int id) {
    for (final p in positions) {
      if (p.id == id) return p;
    }
    return null;
  }

  factory StakingInfo.fromJson(Map<String, dynamic> j) => StakingInfo(
    height: j['height'] as int,
    pacingBlocks: j['pacingBlocks'] as int,
    minStake: j['minStake'] == null ? null : int.parse(j['minStake'] as String),
    positions: [
      for (final p in j['positions'] as List<dynamic>)
        StakePosition.fromJson(p as Map<String, dynamic>),
    ],
  );
}

/// The three staking operations.
enum StakeKind { stake, unstake, withdraw }

/// A transaction of the history or a status answer.
class TxInfo {
  const TxInfo({
    required this.hash,
    required this.kind,
    required this.state,
    required this.sender,
    required this.recipient,
    this.senderText = '',
    this.recipientText = '',
    required this.amount,
    required this.fee,
    required this.height,
    required this.confirmations,
    required this.isFinal,
    required this.direction,
    this.executionStatus = 'unknown',
    this.executionReason = '',
    this.contractAddress = '',
  });

  final String hash;
  final String kind;

  /// pending, held, confirmed, cancelled, expired.
  final String state;
  /// Sender and recipient as 40 hex digits, and as the API writes them for
  /// people ("qwd2…"; '' in a record the app made itself).
  final String sender;
  final String recipient;
  final String senderText;
  final String recipientText;
  final int amount;
  final int fee;

  /// -1 while no block includes it.
  final int height;
  final int confirmations;
  final bool isFinal;

  /// sent, received, self; empty in a status answer.
  final String direction;

  /// The recorded outcome of a contract call, deployment or DEX operation:
  /// completed, failed, or unknown (none recorded, not applicable, pending).
  /// A failed one is in a block and paid its fee, even when [state] is
  /// confirmed and [isFinal] true.
  final String executionStatus;

  /// Why a failed one failed. The contract writes it: plain text, not ours.
  final String executionReason;

  /// The contract a completed deployment created, as the API writes it for
  /// people; '' for anything else.
  final String contractAddress;

  /// A contract transaction to no address: it creates the contract.
  bool get deploys => kind == 'contract' && recipient == '0' * 40;

  factory TxInfo.fromJson(Map<String, dynamic> j) => TxInfo(
    hash: j['hash'] as String,
    kind: (j['kind'] as String?) ?? '',
    state: j['state'] as String,
    sender: (j['senderHex'] as String?) ?? '',
    recipient: (j['recipientHex'] as String?) ?? '',
    senderText: (j['sender'] as String?) ?? '',
    recipientText: (j['recipient'] as String?) ?? '',
    amount: _amount(j['amount']),
    fee: _amount(j['fee']),
    height: (j['height'] as int?) ?? -1,
    confirmations: (j['confirmations'] as int?) ?? 0,
    isFinal: (j['final'] as bool?) ?? false,
    direction: (j['direction'] as String?) ?? '',
    executionStatus: (j['executionStatus'] as String?) ?? 'unknown',
    executionReason: (j['executionReason'] as String?) ?? '',
    contractAddress: (j['contractAddress'] as String?) ?? '',
  );
}

/// What a contract answered to a read, or to a trial run of a transaction.
class ContractAnswer {
  const ContractAnswer({
    required this.ok,
    this.output = '',
    this.reason = '',
    this.gas = 0,
  });

  /// False: it refused or failed, and [reason] says why (the contract's text).
  final bool ok;

  /// The returned data, hex digits.
  final String output;
  final String reason;

  /// The gas to declare, after a trial run that went through; else 0.
  final int gas;

  factory ContractAnswer.fromJson(Map<String, dynamic> j) => ContractAnswer(
    ok: switch (j['status']) {
      'ok' => true,
      'reverted' || 'failed' => false,
      _ => throw const FormatException('status'),
    },
    output: (j['output'] as String).substring(2),
    reason: j['reason'] as String,
    gas: _amount(j['gas']),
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

/// The longest a server can make the app wait before it posts again.
const maxBusyWait = Duration(minutes: 5);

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
