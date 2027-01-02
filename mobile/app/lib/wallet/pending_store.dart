import 'dart:convert';
import 'dart:typed_data';

enum SendState { sending, pending, confirmed, finalized, refused, expired }

/// A send (or an account opening) the wallet signed and has not seen final.
/// It holds no secret: the bytes are a signed transaction, public once sent.
class PendingSend {
  PendingSend({
    required this.hash,
    required this.bytes,
    required this.height,
    required this.amount,
    required this.fee,
    required this.to,
    required this.isOpening,
    required this.createdAt,
    this.state = SendState.sending,
    this.everUnanswered = false,
    this.everAccepted = false,
    this.reason,
    this.confirmations = 0,
    this.attempts = 0,
    this.nextPostAt,
    this.kind,
    this.account,
    this.failed = false,
    this.contract = '',
    this.data = '',
    this.dismissed = false,
    this.recovery,
  });

  final String hash;
  final Uint8List bytes;

  /// The height stamped into it: it cannot be included more than 8,768
  /// blocks later.
  final int height;

  /// Signed for a staking operation: negative for an unstake and a reward
  /// withdrawal, which release coins instead of spending them.
  final int amount;
  final int fee;
  final String to;

  /// 'stake', 'unstake' or 'withdraw' with the delegated [account]; 'call' or
  /// 'deploy' ([to] is then ''); a registration's; null for a transfer or an
  /// opening (and for records of the app before staking).
  final String? kind;
  final int? account;

  /// The address a deployment creates, computed by the wallet; else ''.
  final String contract;

  /// The call data or the initcode of a contract transaction, hex digits; ''
  /// for any other and for records of the app before it was kept.
  final String data;

  /// An activation's: it sets the wallet's recovery commitment. Null for any
  /// other and for records of the app before it was kept.
  final bool? recovery;

  /// The user removed it from the list. It is kept until it can no longer
  /// land, to warn before the same is signed again.
  bool dismissed;

  /// What it may still take from the balance: a release takes nothing, as
  /// the node's pool counts it.
  int get spend => amount + fee < 0 ? 0 : amount + fee;
  final bool isOpening;
  final DateTime createdAt;

  SendState state;

  /// A post of these bytes ended without an answer: they may be anywhere.
  bool everUnanswered;
  bool everAccepted;

  /// The API's refusal reason, kept also when the send stays unresolved.
  String? reason;
  int confirmations;

  /// A block holds it and its contract failed: it did nothing but pay.
  bool failed;
  int attempts;

  /// When the bytes are posted next; null: no post is due.
  DateTime? nextPostAt;

  /// Still able to end up in a block, as far as the wallet knows.
  bool get unresolved =>
      state == SendState.sending || state == SendState.pending;

  Map<String, dynamic> toJson() => {
    'hash': hash,
    'bytes': base64Encode(bytes),
    'height': height,
    'amount': amount,
    'fee': fee,
    'to': to,
    'isOpening': isOpening,
    'createdAt': createdAt.toUtc().toIso8601String(),
    'state': state.name,
    'everUnanswered': everUnanswered,
    'everAccepted': everAccepted,
    'reason': reason,
    'confirmations': confirmations,
    'attempts': attempts,
    'nextPostAt': nextPostAt?.toUtc().toIso8601String(),
    'kind': kind,
    'account': account,
    'failed': failed,
    'contract': contract,
    'data': data,
    'dismissed': dismissed,
    'recovery': recovery,
  };

  factory PendingSend.fromJson(Map<String, dynamic> j) => PendingSend(
    hash: j['hash'] as String,
    bytes: base64Decode(j['bytes'] as String),
    height: j['height'] as int,
    amount: j['amount'] as int,
    fee: j['fee'] as int,
    to: j['to'] as String,
    isOpening: j['isOpening'] as bool,
    createdAt: DateTime.parse(j['createdAt'] as String),
    state: SendState.values.byName(j['state'] as String),
    everUnanswered: j['everUnanswered'] as bool,
    everAccepted: j['everAccepted'] as bool,
    reason: j['reason'] as String?,
    confirmations: j['confirmations'] as int,
    attempts: j['attempts'] as int,
    nextPostAt: j['nextPostAt'] == null
        ? null
        : DateTime.parse(j['nextPostAt'] as String),
    kind: j['kind'] as String?,
    account: j['account'] as int?,
    failed: (j['failed'] as bool?) ?? false,
    contract: (j['contract'] as String?) ?? '',
    data: (j['data'] as String?) ?? '',
    // 1.1.0 wrote 'hidden'.
    dismissed: ((j['dismissed'] ?? j['hidden']) as bool?) ?? false,
    recovery: j['recovery'] as bool?,
  );
}

/// Where pending sends are kept across restarts.
abstract class PendingStore {
  Future<List<PendingSend>> load();
  Future<void> save(List<PendingSend> all);
}

class MemoryPendingStore implements PendingStore {
  String _json = '[]';
  int saves = 0;
  @override
  Future<List<PendingSend>> load() async => [
    for (final j in jsonDecode(_json) as List<dynamic>)
      PendingSend.fromJson(j as Map<String, dynamic>),
  ];
  @override
  Future<void> save(List<PendingSend> all) async {
    saves++;
    _json = jsonEncode([for (final p in all) p.toJson()]);
  }
}
