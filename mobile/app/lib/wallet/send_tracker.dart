import 'dart:typed_data';

import '../api/api_client.dart';
import '../api/models.dart';
import 'pending_store.dart';

/// No block can include a transaction more than this many blocks above the
/// height stamped into it, and no fork can bring such a block back
/// (MaxTransactionAgeBlocks + MaxForkRewindDepth).
const neverIncludableAfter = 8768;

const _firstRepost = Duration(seconds: 5);
const _maxRepost = Duration(minutes: 2);

/// The same payment (recipient and amount) is already on its way.
class DuplicateSend implements Exception {
  const DuplicateSend();
}

/// The server said that an earlier payment to this recipient (or operation on
/// this position) was refused or has expired, but a block can still take it.
class MayStillLand implements Exception {
  const MayStillLand();
}

/// Follows every send from its first post to its end.
///
/// The rule it exists for: bytes that were posted once without an answer may
/// have reached the network. Until they are confirmed or can no longer be
/// included, the SAME bytes are posted again and no replacement is signed -
/// a second transaction would pay twice.
class SendTracker {
  SendTracker(this._api, this._store, {DateTime Function()? now})
    : _now = now ?? DateTime.now;

  final ApiClient _api;
  final PendingStore _store;
  final DateTime Function() _now;
  List<PendingSend> _all = [];
  bool _loaded = false;
  Future<void> _queue = Future.value();

  // start and tick never overlap: one post of a record at a time, one writer
  // of the list.
  Future<T> _serial<T>(Future<T> Function() f) {
    final r = _queue.then((_) => f());
    _queue = r.then((_) {}, onError: (_) {});
    return r;
  }

  int _height = -1;

  /// The chain's height, as far as the wallet believes the server.
  void noteHeight(int height) => _height = height;

  /// Only the server says that this one ended, and the network can still take
  /// its bytes: a dishonest server could keep them and send them later.
  bool mayStillLand(PendingSend p) =>
      (p.state == SendState.refused || p.state == SendState.expired) &&
      _height <= p.height + neverIncludableAfter;

  /// The user must be told before signing this payment, staking operation or
  /// transaction of contract [to] ('' for a deployment): an earlier one like it
  /// may still land, and both would count. The amount does not matter: after a
  /// refusal people often change it.
  bool needsRepeatConsent({
    required String to,
    StakeKind? kind,
    int? account,
    bool contract = false,
  }) => _all.any(
    (p) =>
        mayStillLand(p) &&
        !p.isOpening &&
        (contract
            ? contractKinds.contains(p.kind) && p.to == to
            : kind == null
            ? p.kind == null && p.to == to
            : _samePosition(p, kind, account!)),
  );

  List<PendingSend> get sends => List.unmodifiable(_all);

  Future<void> load() async {
    if (!_loaded) {
      _all = await _store.load();
      _loaded = true;
      // Records that ended long ago leave; one that may still land never
      // leaves by age, and a confirmed one stays until it is final.
      final kept = [
        for (final p in _all)
          if (!ended(p) || _now().difference(p.createdAt) <= keepEnded) p,
      ];
      if (kept.length != _all.length) {
        _all = kept;
        await _store.save(_all);
      }
    }
  }

  /// How long a record that reached its end is kept.
  static const keepEnded = Duration(days: 7);

  /// The record reached an end no fork can undo: only such a one leaves the
  /// list (by age or by the user). A confirmed one may still be rewound, and
  /// the tracker must then send its bytes again.
  static bool ended(PendingSend p) =>
      p.state == SendState.finalized ||
      p.state == SendState.refused ||
      p.state == SendState.expired;

  /// Removes a record the user no longer wants to see. One that may still
  /// land stays: forgetting it would let the same payment be signed twice.
  Future<bool> dismiss(String hash) => _serial(() async {
    await load();
    final i = _all.indexWhere((p) => p.hash == hash);
    if (i < 0 || !ended(_all[i])) return false;
    if (mayStillLand(_all[i])) {
      _all[i].hidden = true;
    } else {
      _all.removeAt(i);
    }
    await _store.save(_all);
    return true;
  });

  PendingSend? get pendingOpening {
    for (final p in _all) {
      if (p.isOpening && p.unresolved) return p;
    }
    return null;
  }

  /// A send to the same recipient of the same amount that is not resolved:
  /// the UI warns before it lets the user sign another.
  bool blocksNewSendTo(String to, int amount) => _all.any(
    (p) =>
        !p.isOpening &&
        p.kind == null &&
        p.unresolved &&
        p.to == to &&
        p.amount == amount,
  );

  /// An unresolved operation on the same staking position: a stake or an
  /// unstake of [account] blocks both, a reward withdrawal blocks a
  /// withdrawal. The node pools one operation per position, and a second
  /// one signed while the first may still land would act twice.
  bool blocksStakeOp(StakeKind kind, int account) =>
      _all.any((p) => p.unresolved && _samePosition(p, kind, account));

  static bool _samePosition(PendingSend p, StakeKind kind, int account) =>
      p.account == account &&
      _stakeKinds.contains(p.kind) &&
      (p.kind == StakeKind.withdraw.name) == (kind == StakeKind.withdraw);

  static final _stakeKinds = {for (final k in StakeKind.values) k.name};

  /// The kinds of a key registration's record.
  static const registrationKinds = {'register_spare', 'register_key'};

  /// A key registration that is not resolved: no second one is signed while
  /// the first may still land (it would register nothing and pay its fee, or
  /// publish a key for no reason).
  bool get blocksRegistration =>
      _all.any((p) => p.unresolved && registrationKinds.contains(p.kind));

  /// The kinds of a contract transaction's record.
  static const contractKinds = {'call', 'deploy'};

  /// A call of contract [to] ('' for a deployment) that is not resolved: a
  /// second one signed now could do the same thing twice.
  bool blocksContract(String to) => _all.any(
    (p) => p.unresolved && contractKinds.contains(p.kind) && p.to == to,
  );

  /// Records the signed transaction, THEN posts it. [repeat]: the user was
  /// told that an earlier one may still land and signs all the same.
  Future<PendingSend> start({
    required Uint8List bytes,
    required String hash,
    required int height,
    required int amount,
    required int fee,
    required String to,
    bool isOpening = false,
    String? kind,
    int? account,
    bool repeat = false,
    String contract = '',
  }) => _serial(() async {
    await load();
    // Checked here, in one step with the insert: two callers cannot both
    // pass.
    final blocked = registrationKinds.contains(kind)
        ? blocksRegistration
        : contractKinds.contains(kind)
        ? blocksContract(to)
        : kind != null
        ? blocksStakeOp(StakeKind.values.byName(kind), account!)
        : isOpening
        ? pendingOpening != null
        : blocksNewSendTo(to, amount);
    if (blocked) throw const DuplicateSend();
    if (!repeat &&
        !isOpening &&
        !registrationKinds.contains(kind) &&
        needsRepeatConsent(
          to: to,
          kind: kind == null || contractKinds.contains(kind)
              ? null
              : StakeKind.values.byName(kind),
          account: account,
          contract: contractKinds.contains(kind),
        )) {
      throw const MayStillLand();
    }
    return _start(
      bytes,
      hash,
      height,
      amount,
      fee,
      to,
      isOpening,
      kind,
      account,
      contract,
    );
  });

  Future<PendingSend> _start(
    Uint8List bytes,
    String hash,
    int height,
    int amount,
    int fee,
    String to,
    bool isOpening,
    String? kind,
    int? account,
    String contract,
  ) async {
    final p = PendingSend(
      hash: hash,
      bytes: bytes,
      height: height,
      amount: amount,
      fee: fee,
      to: to,
      isOpening: isOpening,
      createdAt: _now(),
      kind: kind,
      account: account,
      contract: contract,
    );
    _all.insert(0, p);
    await _store.save(_all);
    await _post(p);
    await _store.save(_all);
    return p;
  }

  Future<void> _post(PendingSend p) async {
    p.attempts++;
    final r = await _api.submit(p.bytes);
    switch (r) {
      case Accepted():
        p.everAccepted = true;
        p.state = SendState.pending;
        p.nextPostAt = null;
      case Refused(:final reason):
        p.reason = reason;
        if (p.everUnanswered || p.everAccepted) {
          // An earlier post may have gone through: this refusal decides
          // nothing. Keep following the hash; post nothing more.
          p.state = SendState.pending;
          p.nextPostAt = null;
        } else {
          p.state = SendState.refused;
          p.nextPostAt = null;
        }
      case Busy(:final retryAfter):
        p.nextPostAt = _now().add(retryAfter);
      case Unknown():
        p.everUnanswered = true;
        p.nextPostAt = _now().add(_backoff(p.attempts));
    }
  }

  static Duration _backoff(int attempts) {
    var d = _firstRepost;
    for (var i = 1; i < attempts && d < _maxRepost; i++) {
      d *= 2;
    }
    return d > _maxRepost ? _maxRepost : d;
  }

  /// One round over every unresolved send. [nodeHeight] is the node's height
  /// from /v1/network.
  Future<void> tick(int nodeHeight) => _serial(() => _tick(nodeHeight));

  Future<void> _tick(int nodeHeight) async {
    await load();
    noteHeight(nodeHeight);
    var changed = false;
    for (final p in _all.where((p) => p.unresolved).toList()) {
      changed = true;
      if (p.state == SendState.sending && p.nextPostAt == null) {
        // Recorded, and the first post never came back (the app was closed
        // in the middle): it may have reached the network. Post the same
        // bytes now and follow the hash.
        p.everUnanswered = true;
        p.nextPostAt = _now();
      }
      final due = p.nextPostAt != null && !_now().isBefore(p.nextPostAt!);
      if (p.state == SendState.sending) {
        if (due) await _post(p);
        // Bytes that were never answered may still be known to the node.
        if (p.state != SendState.sending || !p.everUnanswered) continue;
      } else if (due) {
        await _post(p);
      }
      final TxInfo? s;
      try {
        s = await _api.status(p.hash);
      } on ApiException {
        continue; // unreadable now: decide nothing
      }
      if (s == null) {
        if (nodeHeight > p.height + neverIncludableAfter) {
          p.state = SendState.expired;
          p.nextPostAt = null;
        } else if (p.state == SendState.pending &&
            p.nextPostAt == null &&
            p.reason == null) {
          // Accepted earlier and unknown now (a node restart, a fork): the
          // same bytes again.
          p.nextPostAt = _now();
        }
        continue;
      }
      p.state = SendState.pending;
      p.confirmations = s.confirmations;
      switch (s.state) {
        case 'confirmed':
          p.state = s.isFinal ? SendState.finalized : SendState.confirmed;
          p.failed = s.executionStatus == 'failed';
          p.nextPostAt = null;
        case 'cancelled' || 'expired':
          p.state = SendState.expired;
          p.nextPostAt = null;
        default:
          p.nextPostAt = null; // the node holds it: nothing to post
      }
    }
    // A confirmed send is followed until it is final (a fork can undo it).
    for (final p
        in _all.where((p) => p.state == SendState.confirmed).toList()) {
      try {
        final s = await _api.status(p.hash);
        if (s == null) {
          p.state = SendState.pending;
          p.nextPostAt = _now();
          p.reason = null;
        } else if (s.state == 'confirmed') {
          p.confirmations = s.confirmations;
          p.failed = s.executionStatus == 'failed';
          if (s.isFinal) p.state = SendState.finalized;
        } else {
          // Its block was undone and the node holds it again.
          p.state = SendState.pending;
          p.confirmations = s.confirmations;
          p.reason = null; // an old refusal would stop it being sent again
        }
        changed = true;
      } on ApiException {
        // later
      }
    }
    if (changed) await _store.save(_all);
  }
}
