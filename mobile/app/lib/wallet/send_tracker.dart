import 'dart:typed_data';

import '../api/api_client.dart';
import '../api/models.dart';
import '../api/network_guard.dart';
import 'pending_store.dart';

/// No block can include a transaction more than this many blocks above the
/// height stamped into it, and no fork can bring such a block back
/// (MaxTransactionAgeBlocks + MaxForkRewindDepth).
const neverIncludableAfter = 8768;

/// Those blocks take a little over a day. Before this time has passed on the
/// device no server is believed that a send can no longer land: the height
/// and the status are its word, and the user would pay again.
const neverIncludableTime = Duration(hours: 25);

const _firstRepost = Duration(seconds: 5);
const _maxRepost = Duration(minutes: 2);

/// The same payment (recipient and amount) is already on its way.
class DuplicateSend implements Exception {
  const DuplicateSend();
}

/// The same was signed before, and that one may still be carried out although
/// the server said it was refused, expired or failed. The user has not
/// confirmed that both may be.
class RepeatSend implements Exception {
  const RepeatSend();
}

/// Follows every send from its first post to its end.
///
/// The rule it exists for: bytes that were posted once without an answer may
/// have reached the network. Until they are confirmed or can no longer be
/// included, the SAME bytes are posted again and no replacement is signed -
/// a second transaction would pay twice.
class SendTracker {
  SendTracker(
    this._api,
    this._store, {
    DateTime Function()? now,
    this.mainnet = false,
    this.tag = '',
  }) : _now = now ?? DateTime.now;

  /// The heights are the mainnet's, so the device's clock can judge them. On
  /// another network only the time since the signing counts.
  final bool mainnet;

  /// The chain tag of the network the sends were made on.
  final String tag;

  final ApiClient _api;
  final PendingStore _store;
  final DateTime Function() _now;
  List<PendingSend> _all = [];
  bool _loaded = false;
  Future<void> _queue = Future.value();

  // start and tick never overlap: one post of a record at a time, one writer
  // of the list.
  bool _retired = false;
  Future<void> _saving = Future.value();

  Future<void> _save() async {
    if (_retired) return;
    final f = _store.save(_all);
    _saving = f.catchError((_) {});
    await f;
  }

  /// Another tracker takes over this one's records: once this returns it
  /// writes nothing more, so a slow answer of an earlier server cannot put an
  /// old list over a new payment. A send is recorded before it is posted, so
  /// what is lost is an answer, which is asked for again.
  Future<void> retire() async {
    _retired = true;
    await _saving;
  }

  Future<T> _serial<T>(Future<T> Function() f) {
    final r = _queue.then((_) => f());
    _queue = r.then((_) {}, onError: (_) {});
    return r;
  }

  /// What the user sees: without the ones they removed.
  List<PendingSend> get sends =>
      List.unmodifiable(_all.where((p) => !p.dismissed));

  Future<void> load() async {
    if (!_loaded) {
      _all = await _store.load();
      _loaded = true;
      // Records that ended long ago leave; one that may still land never
      // leaves by age, and a confirmed one stays until it is final.
      final kept = [
        for (final p in _all)
          if (!ended(p) ||
              _mayStillLand(p) ||
              (!p.dismissed && _now().difference(p.createdAt) <= keepEnded))
            p,
      ];
      if (kept.length != _all.length) {
        _all = kept;
        await _save();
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

  /// Whether no block can include [p] any more, by the device's clock. The
  /// height stamped into it was the server's word: one ahead of the truth
  /// makes the transaction last longer, so the clock must have passed that
  /// height's window too.
  bool _over(PendingSend p, {bool surely = false}) =>
      _now().difference(p.createdAt) >= neverIncludableTime &&
      (!mainnet ||
          heightPassed(
            p.height + neverIncludableAfter,
            _now(),
            surely: surely,
          ));

  /// [p] did not happen, says the server, and could happen all the same.
  bool _mayStillLand(PendingSend p) =>
      (p.state == SendState.refused ||
          p.state == SendState.expired ||
          (p.failed &&
              (p.state == SendState.confirmed ||
                  p.state == SendState.finalized))) &&
      !_over(p, surely: true);

  /// The records that a new transaction for the same purpose may repeat,
  /// removed ones and those still on their way included, newest first (one on
  /// its way that is the very same is [_blocks]). The amount and the staking account
  /// do not count: a server that says "refused" chooses the reason, and with
  /// it what the user changes before trying again.
  List<PendingSend> earlier({
    required String to,
    bool isOpening = false,
    String? kind,
  }) => [
    for (final p in _all)
      if ((p.unresolved || _mayStillLand(p)) &&
          _same(p, to, p.amount, isOpening, kind, p.account))
        p,
  ];

  /// [p] serves the purpose of a transaction with these fields: two of them
  /// would do the same thing twice.
  static bool _same(
    PendingSend p,
    String to,
    int amount,
    bool isOpening,
    String? kind,
    int? account,
  ) {
    if (isOpening) return p.isOpening;
    if (registrationKinds.contains(kind)) {
      return registrationKinds.contains(p.kind);
    }
    if (contractKinds.contains(kind)) {
      return contractKinds.contains(p.kind) && p.to == to;
    }
    if (kind != null) {
      return p.account == account &&
          _stakeKinds.contains(p.kind) &&
          (p.kind == StakeKind.withdraw.name) ==
              (kind == StakeKind.withdraw.name);
    }
    return !p.isOpening && p.kind == null && p.to == to && p.amount == amount;
  }

  bool _blocks(
    String to,
    int amount,
    bool isOpening,
    String? kind,
    int? account,
  ) => _all.any(
    (p) => p.unresolved && _same(p, to, amount, isOpening, kind, account),
  );

  /// Posts the bytes of an ended send again: whatever became of the earlier
  /// post, they are carried out at most once. Signs nothing.
  Future<PendingSend> resend(String hash) => _serial(() async {
    await load();
    final p = _all.firstWhere((p) => p.hash == hash);
    if (_retired) throw StateError('retired');
    if ((p.state != SendState.refused && p.state != SendState.expired) ||
        _blocks(p.to, p.amount, p.isOpening, p.kind, p.account)) {
      throw const DuplicateSend();
    }
    p
      ..state = SendState.sending
      ..reason = null
      ..dismissed = false
      ..nextPostAt = null;
    await _save();
    await _post(p);
    await _save();
    return p;
  });

  /// Removes a record the user no longer wants to see. One that is not
  /// resolved stays: forgetting it would let the same payment be signed twice.
  Future<bool> dismiss(String hash) => _serial(() async {
    await load();
    final i = _all.indexWhere((p) => p.hash == hash);
    if (i < 0 || !ended(_all[i])) return false;
    if (_mayStillLand(_all[i])) {
      _all[i].dismissed = true;
    } else {
      _all.removeAt(i);
    }
    await _save();
    return true;
  });

  static bool _finalOpening(PendingSend p) =>
      p.isOpening && p.state == SendState.finalized && !p.failed;

  /// An activation is final and went through.
  bool get hasFinalOpening => _all.any(_finalOpening);

  /// The wallet is restored: what its activation showed counts no more.
  Future<void> forgetFinalOpenings() => _serial(() async {
    if (!hasFinalOpening) return;
    _all.removeWhere(_finalOpening);
    await _save();
  });

  /// An activation is on its way or in a block that a fork can still undo.
  bool get openingUnderway => _all.any(
    (p) =>
        p.isOpening &&
        (p.unresolved || p.state == SendState.confirmed && !p.failed),
  );

  PendingSend? get pendingOpening {
    for (final p in _all) {
      if (p.isOpening && p.unresolved) return p;
    }
    return null;
  }

  /// A send to the same recipient of the same amount that is not resolved:
  /// the UI warns before it lets the user sign another.
  bool blocksNewSendTo(String to, int amount) =>
      _blocks(to, amount, false, null, null);

  /// An unresolved operation on the same staking position: a stake or an
  /// unstake of [account] blocks both, a reward withdrawal blocks a
  /// withdrawal. The node pools one operation per position, and a second
  /// one signed while the first may still land would act twice.
  bool blocksStakeOp(StakeKind kind, int account) =>
      _blocks('', 0, false, kind.name, account);

  static final _stakeKinds = {for (final k in StakeKind.values) k.name};

  /// The kinds of a key registration's record.
  static const registrationKinds = {'register_spare', 'register_key'};

  /// A key registration that is not resolved: no second one is signed while
  /// the first may still land (it would register nothing and pay its fee, or
  /// publish a key for no reason).
  bool get blocksRegistration =>
      _blocks('', 0, false, registrationKinds.first, null);

  /// The kinds of a contract transaction's record.
  static const contractKinds = {'call', 'deploy'};

  /// A call of contract [to] ('' for a deployment) that is not resolved: a
  /// second one signed now could do the same thing twice.
  bool blocksContract(String to) =>
      _blocks(to, 0, false, contractKinds.first, null);

  /// Records the signed transaction, THEN posts it. [confirmed]: the hashes of
  /// the [earlier] ones the user was shown and signs beside all the same.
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
    String contract = '',
    String data = '',
    bool? recovery,
    Set<String> confirmed = const {},
  }) => _serial(() async {
    await load();
    if (_retired) throw StateError('retired');
    // Checked here, in one step with the insert: two callers cannot both
    // pass.
    if (_blocks(to, amount, isOpening, kind, account)) {
      throw const DuplicateSend();
    }
    final before = earlier(to: to, isOpening: isOpening, kind: kind);
    if (before.any((p) => !confirmed.contains(p.hash))) {
      throw const RepeatSend();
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
      data,
      recovery,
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
    String data,
    bool? recovery,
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
      data: data,
      recovery: recovery,
    );
    _all.insert(0, p);
    try {
      await _save();
    } catch (_) {
      _all.remove(p); // the user is told it was not sent: never posted later
      rethrow;
    }
    // Retired since: not on disk, unless the save was already under way.
    if (_retired && !(await _store.load()).any((r) => r.hash == hash)) {
      _all.remove(p);
      throw StateError('retired');
    }
    await _post(p);
    await _save();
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
    if (_retired) return;
    await load();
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
      final old = _over(p);
      // A wait longer than any this app sets was stored by an earlier version
      // that took the server's word for it, or the device's clock went back.
      final wait = p.nextPostAt?.difference(_now());
      final due = wait != null && (wait <= Duration.zero || wait > maxBusyWait);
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
        if (old && nodeHeight > p.height + neverIncludableAfter) {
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
        case 'cancelled' || 'expired' when old:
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
    if (changed) await _save();
  }
}
