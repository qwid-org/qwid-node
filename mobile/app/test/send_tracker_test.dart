import 'dart:async';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/api/network_guard.dart';
import 'package:qwidchain/wallet/pending_store.dart';
import 'package:qwidchain/wallet/send_tracker.dart';

import 'fakes.dart';

void main() {
  late FakeApi api;
  late MemoryPendingStore store;
  late DateTime now;
  late SendTracker t;
  final bytes = Uint8List.fromList([1, 2, 3, 4]);

  setUp(() {
    api = FakeApi();
    store = MemoryPendingStore();
    now = DateTime.utc(2026, 12, 13, 12);
    t = SendTracker(api, store, now: () => now);
  });

  Future<PendingSend> start({bool opening = false}) => t.start(
    bytes: bytes,
    hash: 'h1',
    height: 100,
    amount: 5,
    fee: 300000,
    to: 'r',
    isOpening: opening,
  );
  void later(int seconds) => now = now.add(Duration(seconds: seconds));

  test('storedBeforeFirstPost', () async {
    var storedAtPost = -1;
    api.onSubmit = () => storedAtPost = store.saves;
    await start();
    expect(
      storedAtPost,
      1,
      reason: 'the send must be on disk before its bytes leave',
    );
    expect((await store.load()).single.hash, 'h1');
  });

  test('a contract that failed in its block is kept as failed', () async {
    final p = await t.start(
      bytes: bytes,
      hash: 'h1',
      height: 100,
      amount: 0,
      fee: 1,
      to: '',
      kind: 'deploy',
    );
    expect(t.blocksContract(''), isTrue);
    expect(t.blocksContract('r'), isFalse);
    api.statuses['h1'] = tx('h1', 'confirmed', executionStatus: 'failed');
    await t.tick(101);
    expect((p.state, p.failed), (SendState.confirmed, true));
    expect(t.blocksContract(''), isFalse);
    expect((await store.load()).single.failed, isTrue);
    // A fork undoes the block: a second one could be carried out beside it.
    api.statuses['h1'] = tx('h1', 'pending');
    await t.tick(102);
    expect(p.state, SendState.pending);
    expect(t.blocksContract(''), isTrue);
    api.statuses['h1'] = tx('h1', 'confirmed');
    await t.tick(103);
    expect((p.state, p.failed), (SendState.confirmed, false));
  });

  test('acceptedIsPendingThenConfirmedThenFinal', () async {
    final p = await start();
    expect(p.state, SendState.pending);
    api.statuses['h1'] = tx('h1', 'pending');
    await t.tick(101);
    expect(p.state, SendState.pending);
    api.statuses['h1'] = tx('h1', 'confirmed', confirmations: 3);
    await t.tick(104);
    expect(p.state, SendState.confirmed);
    expect(p.confirmations, 3);
    api.statuses['h1'] = tx(
      'h1',
      'confirmed',
      confirmations: 129,
      isFinal: true,
    );
    await t.tick(230);
    expect(p.state, SendState.finalized);
    expect(api.posted.length, 1);
  });

  test('unknownRepostsSameBytes', () async {
    api.submits = [const Unknown()];
    final p = await start();
    expect(p.state, SendState.sending);
    expect(p.everUnanswered, true);
    for (final wait in [5, 10, 20, 40, 80, 120, 120]) {
      later(wait - 1);
      final before = api.posted.length;
      await t.tick(101);
      expect(api.posted.length, before, reason: 'not before $wait s');
      later(1);
      await t.tick(101);
      expect(api.posted.length, before + 1, reason: 'after $wait s');
    }
    expect(api.posted.every((b) => b.toString() == bytes.toString()), true);
    expect(p.state, SendState.sending);
  });

  test('unansweredBytesFoundByStatusBecomePending', () async {
    api.submits = [const Unknown()];
    final p = await start();
    api.statuses['h1'] = tx('h1', 'pending');
    await t.tick(101);
    expect(p.state, SendState.pending);
    later(600);
    await t.tick(102);
    expect(
      api.posted.length,
      1,
      reason: 'the node holds it: nothing more is posted',
    );
  });

  test('refusalOnFirstPostIsRefused', () async {
    api.submits = [const Refused('insufficient_funds')];
    final p = await start();
    expect(p.state, SendState.refused);
    expect(p.reason, 'insufficient_funds');
    expect(p.unresolved, false);
    expect(t.blocksNewSendTo('r', 5), false);
  });

  // A dishonest server can answer "refused", keep the signed bytes and send
  // them after the user paid again.
  test('after a refusal the same recipient is paid again only with consent', () async {
    api.submits = [const Refused('refused'), const Accepted()];
    await start();
    Future<PendingSend> again({String to = 'r', int amount = 5, Set<String> confirmed = const {}}) =>
        t.start(bytes: bytes, hash: 'h2', height: 101, amount: amount, fee: 1, to: to, confirmed: confirmed);
    await expectLater(again(), throwsA(isA<RepeatSend>()));
    await expectLater(again(amount: 6), throwsA(isA<RepeatSend>()), reason: 'another amount pays twice too');
    expect(api.posted.length, 1);
    // Also after a restart, before any height is known.
    t = SendTracker(api, store, now: () => now);
    await t.load();
    await expectLater(again(), throwsA(isA<RepeatSend>()));
    expect((await again(to: 'other')).unresolved, true);
    expect((await again(confirmed: {'h1'})).unresolved, true);
  });

  test('a send removed from the list in 1.1.0 stays out of it and still warns', () async {
    api.submits = [const Refused('refused')];
    final old = (await start()).toJson()
      ..remove('dismissed')
      ..['hidden'] = true;
    await store.save([PendingSend.fromJson(old)]);
    t = SendTracker(api, store, now: () => now);
    await t.load();
    expect(t.sends, isEmpty);
    expect(t.earlier(to: 'r'), hasLength(1));
  });

  test('a refused contract transaction asks for consent for that contract only', () async {
    api.submits = [const Refused('refused'), const Refused('refused'), const Accepted()];
    Future<PendingSend> send(String hash, String to, String kind, {Set<String> confirmed = const {}}) =>
        t.start(bytes: bytes, hash: hash, height: 100, amount: 5, fee: 1, to: to, kind: kind, confirmed: confirmed);
    await send('c1', 'r', 'call');
    await expectLater(send('c2', 'r', 'call'), throwsA(isA<RepeatSend>()));
    await send('d1', '', 'deploy');
    await expectLater(send('d2', '', 'deploy'), throwsA(isA<RepeatSend>()));
    expect(api.posted.length, 2);
    expect((await send('c3', 'r', 'call', confirmed: {'c1'})).unresolved, true);
  });

  test('refusalAfterUnknownStaysUnresolved', () async {
    api.submits = [const Unknown(), const Refused('height_window')];
    final p = await start();
    later(5);
    await t.tick(101);
    expect(api.posted.length, 2);
    expect(
      p.state,
      SendState.pending,
      reason: 'the first post may have gone through',
    );
    expect(p.unresolved, true);
    expect(p.reason, 'height_window');
    expect(t.blocksNewSendTo('r', 5), true);
    later(3600);
    await t.tick(500);
    expect(api.posted.length, 2, reason: 'refused bytes are not posted again');
    expect(p.unresolved, true);
    // It did go through after all.
    api.statuses['h1'] = tx('h1', 'confirmed', confirmations: 1);
    await t.tick(501);
    expect(p.state, SendState.confirmed);
  });

  test('expiresOnlyPastBound', () async {
    api.submits = [const Unknown(), const Refused('height_window')];
    final p = await start();
    later(5);
    await t.tick(101);
    await t.tick(100 + 8769);
    expect(p.unresolved, true, reason: 'no day has passed: a false height');
    later(25 * 3600);
    await t.tick(100 + 8768);
    expect(p.unresolved, true);
    await t.tick(100 + 8769);
    expect(p.state, SendState.expired);
    expect(t.blocksNewSendTo('r', 5), false);
  });

  test('a server cannot call a fresh send cancelled or expired', () async {
    for (final said in ['cancelled', 'expired']) {
      final p = await start();
      api.statuses['h1'] = tx('h1', said);
      await t.tick(101);
      expect(p.unresolved, true, reason: said);
      later(25 * 3600);
      await t.tick(9200);
      expect(p.state, SendState.expired, reason: said);
    }
  });

  test('notFoundAfterAcceptReposts', () async {
    final p = await start();
    await t.tick(101); // 404: the node lost it
    await t.tick(101);
    expect(api.posted.length, 2);
    expect(api.posted[1].toString(), bytes.toString());
    expect(p.state, SendState.pending);
  });

  test('confirmedThenOrphanedIsPostedAgain', () async {
    final p = await start();
    api.statuses['h1'] = tx('h1', 'confirmed', confirmations: 2);
    await t.tick(103);
    expect(p.state, SendState.confirmed);
    api.statuses.clear(); // a fork removed its block
    await t.tick(104);
    expect(p.state, SendState.pending);
    await t.tick(104);
    expect(api.posted.length, 2);
  });

  test('busyHonoursRetryAfter', () async {
    api.submits = [const Busy(Duration(seconds: 40)), const Accepted()];
    final p = await start();
    expect(p.state, SendState.sending);
    expect(p.everUnanswered, false);
    later(39);
    await t.tick(101);
    expect(api.posted.length, 1);
    later(1);
    await t.tick(101);
    expect(api.posted.length, 2);
    expect(p.state, SendState.pending);
  });

  test('a stored wait of years does not hold the send', () async {
    api.submits = [const Busy(Duration(days: 36500)), const Accepted()];
    final p = await start();
    later(1);
    await t.tick(101);
    expect(api.posted.length, 2);
    expect(p.state, SendState.pending);
  });

  test('unreadableStatusDecidesNothing', () async {
    final p = await start();
    api.statusFails = true;
    await t.tick(100 + 9000);
    expect(p.state, SendState.pending);
    expect(api.posted.length, 1);
  });

  test('blocksNewSendWhileUnresolved', () async {
    await start();
    expect(t.blocksNewSendTo('r', 5), true);
    expect(t.blocksNewSendTo('r', 6), false);
    expect(t.blocksNewSendTo('other', 5), false);
  });

  test('pendingOpeningIsTracked', () async {
    await start(opening: true);
    expect(t.pendingOpening?.hash, 'h1');
    expect(t.blocksNewSendTo('r', 5), false);
    api.statuses['h1'] = tx('h1', 'confirmed', confirmations: 1);
    await t.tick(102);
    expect(t.pendingOpening, isNull);
  });

  test('killedDuringFirstPostResumes', () async {
    // The app dies while the first post is in flight: the record is on disk,
    // nothing is known about the post.
    api.onSubmit = () => throw StateError('killed');
    await expectLater(start(), throwsStateError);
    api.onSubmit = null;
    api.posted.clear();
    final t2 = SendTracker(api, store, now: () => now);
    await t2.load();
    expect(t2.sends.single.state, SendState.sending);
    await t2.tick(101);
    expect(
      api.posted.length,
      1,
      reason: 'the same bytes are posted when the app is back',
    );
    expect(
      t2.sends.single.everUnanswered,
      true,
      reason: 'the lost post may have gone through',
    );
    expect(t2.sends.single.state, SendState.pending);
  });

  test('killedDuringFirstPostExpiresPastBound', () async {
    api.onSubmit = () => throw StateError('killed');
    await expectLater(start(opening: true), throwsStateError);
    api.onSubmit = null;
    api.submits = [const Refused('height_window')];
    final t2 = SendTracker(api, store, now: () => now);
    later(25 * 3600);
    await t2.tick(100 + 8769);
    await t2.tick(100 + 8769);
    expect(t2.sends.single.state, SendState.expired);
    expect(t2.pendingOpening, isNull);
  });

  test('sameUnresolvedPaymentIsNotStartedTwice', () async {
    await start();
    await expectLater(
      t.start(
        bytes: Uint8List.fromList([9]),
        hash: 'h2',
        height: 100,
        amount: 5,
        fee: 300000,
        to: 'r',
      ),
      throwsA(isA<DuplicateSend>()),
    );
    expect(api.posted.length, 1);
    expect(t.sends.length, 1);
  });

  test('overlappingTicksPostOnce', () async {
    api.submits = [const Busy(Duration(seconds: 1)), const Accepted()];
    await start();
    api.statuses['h1'] = tx('h1', 'pending');
    later(2);
    await Future.wait([t.tick(101), t.tick(101), t.tick(101)]);
    expect(api.posted.length, 2);
  });

  test('anUndoneBlockForgetsTheOldRefusal', () async {
    await start();
    api.statuses['h1'] = tx('h1', 'confirmed', confirmations: 1);
    later(5);
    await t.tick(101);
    t.sends.single.reason = 'fee_too_low';
    api.statuses['h1'] = tx('h1', 'pending');
    await t.tick(102);
    expect(t.sends.single.state, SendState.pending);
    expect(t.sends.single.reason, isNull);
  });

  test('survivesRestart', () async {
    api.submits = [const Unknown()];
    await start();
    final t2 = SendTracker(api, store, now: () => now);
    await t2.load();
    expect(t2.sends.single.everUnanswered, true);
    expect(t2.sends.single.bytes.toString(), bytes.toString());
    later(5);
    await t2.tick(101);
    expect(api.posted.length, 2);
  });

  Future<PendingSend> op(
    String kind,
    int account,
    String hash, {
    int amount = 5,
  }) => t.start(
    bytes: bytes,
    hash: hash,
    height: 100,
    amount: amount,
    fee: 300000,
    to: 'd$account',
    kind: kind,
    account: account,
  );

  test('a second stake or unstake on an account is refused while the first is unresolved', () async {
    await op('stake', 1, 's1');
    expect(t.blocksStakeOp(StakeKind.stake, 1), true);
    expect(t.blocksStakeOp(StakeKind.unstake, 1), true);
    await expectLater(
      op('unstake', 1, 's2', amount: -5),
      throwsA(isA<DuplicateSend>()),
    );
    expect(api.posted.length, 1);
    // Another account, and a withdrawal on the same one, are other positions.
    expect(t.blocksStakeOp(StakeKind.stake, 2), false);
    expect(t.blocksStakeOp(StakeKind.withdraw, 1), false);
    await op('withdraw', 1, 'w1', amount: -3);
    expect(t.blocksStakeOp(StakeKind.withdraw, 1), true);
    await expectLater(
      op('withdraw', 1, 'w2', amount: -3),
      throwsA(isA<DuplicateSend>()),
    );
  });

  test(
    'an unanswered stake still blocks the next one; a confirmed one does not',
    () async {
      api.submits = [const Unknown()];
      final p = await op('stake', 1, 's1');
      expect(p.state, SendState.sending);
      await expectLater(
        op('unstake', 1, 's2', amount: -5),
        throwsA(isA<DuplicateSend>()),
      );
      api.statuses['s1'] = tx('s1', 'confirmed', confirmations: 2);
      await t.tick(103);
      expect(t.blocksStakeOp(StakeKind.unstake, 1), false);
    },
  );

  test('a staking record does not block a transfer of the same amount, nor the reverse', () async {
    await op('stake', 1, 's1');
    expect(t.blocksNewSendTo('d1', 5), false);
    await start();
    expect(t.blocksStakeOp(StakeKind.stake, 1), true);
    expect(t.blocksStakeOp(StakeKind.stake, 3), false);
  });

  test('a key registration: one at a time while unresolved; it blocks no transfer and no stake', () async {
    Future<PendingSend> reg(String kind, String hash) =>
        t.start(bytes: bytes, hash: hash, height: 100, amount: 0, fee: 7, to: 'me', kind: kind);
    final r = await reg('register_spare', 'g1');
    expect(r.unresolved, true);
    expect(r.spend, 7);
    expect(t.blocksRegistration, true);
    await expectLater(reg('register_key', 'g2'), throwsA(isA<DuplicateSend>()));
    await expectLater(reg('register_spare', 'g3'), throwsA(isA<DuplicateSend>()));
    expect(t.blocksNewSendTo('me', 0), false);
    expect(t.blocksStakeOp(StakeKind.stake, 1), false);
    await t.start(bytes: bytes, hash: 's1', height: 100, amount: 5, fee: 7, to: 'd', kind: 'stake', account: 1);
    // After a restart the record is still a registration.
    final t2 = SendTracker(api, store, now: () => now);
    await t2.load();
    expect(t2.blocksRegistration, true);
    expect(t2.sends.firstWhere((p) => p.hash == 'g1').kind, 'register_spare');
  });

  test('a refused record can be dismissed; one that may still land cannot', () async {
    api.submits = [const Refused('insufficient_funds')];
    final r = await start();
    expect(r.state, SendState.refused);
    // Out of the list, but kept: a block can still take it.
    expect(await t.dismiss(r.hash), true);
    expect(t.sends, isEmpty);
    expect((await store.load()).single.dismissed, true, reason: 'kept to warn before a repeat');
    api.submits = [const Accepted()];
    final p = await t.start(bytes: bytes, hash: 'h2', height: 100, amount: 5, fee: 1, to: 'r2');
    expect(p.unresolved, true);
    expect(await t.dismiss('h2'), false);
    expect(t.sends, hasLength(1));
    // Confirmed but not final: a fork may still undo it, and the tracker
    // must be there to send it again. Not dismissable either.
    api.statuses['h2'] = tx('h2', 'confirmed', confirmations: 1);
    await t.tick(101);
    expect(p.state, SendState.confirmed);
    expect(SendTracker.ended(p), false);
    expect(await t.dismiss('h2'), false);
    expect(t.sends, hasLength(1));
    api.statuses['h2'] = tx('h2', 'confirmed', confirmations: 200, isFinal: true);
    await t.tick(400);
    expect(p.state, SendState.finalized);
    expect(await t.dismiss('h2'), true);
  });

  test('records that ended more than a week ago leave at load; open and recent ones stay', () async {
    api.submits = [const Refused('insufficient_funds'), const Refused('pool_full'), const Accepted()];
    await start();
    later(8 * 24 * 3600);
    await t.start(bytes: bytes, hash: 'recent', height: 100, amount: 5, fee: 1, to: 'r3');
    final open = await t.start(bytes: bytes, hash: 'open', height: 100, amount: 6, fee: 1, to: 'r4');
    expect(open.unresolved, true);
    later(60);
    final t2 = SendTracker(api, store, now: () => now);
    await t2.load();
    expect([for (final p in t2.sends) p.hash], containsAll(['recent', 'open']));
    expect([for (final p in t2.sends) p.hash], isNot(contains('h1')));
    later(30 * 24 * 3600);
    final t3 = SendTracker(api, store, now: () => now);
    await t3.load();
    expect([for (final p in t3.sends) p.hash], ['open'], reason: 'an unresolved record never leaves by age');
  });

  test('a record of the earlier app, without kind and account, loads as a transfer', () async {
    final old =
        PendingSend(
            hash: 'o',
            bytes: bytes,
            height: 1,
            amount: 9,
            fee: 1,
            to: 'r',
            isOpening: false,
            createdAt: now,
          ).toJson()
          ..remove('kind')
          ..remove('account');
    final p = PendingSend.fromJson(old);
    expect([p.kind, p.account], [null, null]);
    final q = PendingSend.fromJson(
      PendingSend(
        hash: 'n',
        bytes: bytes,
        height: 1,
        amount: -9,
        fee: 1,
        to: 'd7',
        isOpening: false,
        createdAt: now,
        kind: 'unstake',
        account: 7,
      ).toJson(),
    );
    expect([q.kind, q.account, q.amount], ['unstake', 7, -9]);
  });

  group('what may be carried out twice', () {
    Future<PendingSend> pay(String hash, {Set<String> confirmed = const {}}) => t.start(
      bytes: bytes,
      hash: hash,
      height: 100,
      amount: 5,
      fee: 1,
      to: 'r',
      confirmed: confirmed,
    );
    List<String> before() => [for (final p in t.earlier(to: 'r')) p.hash];

    test('a refused payment is not signed again without the user knowing, dismissed or not', () async {
      api.submits = [const Refused('pool_full'), const Accepted()];
      await pay('a');
      expect(before(), ['a']);
      await expectLater(pay('b'), throwsA(isA<RepeatSend>()));
      await t.dismiss('a');
      expect(t.sends, isEmpty);
      t = SendTracker(api, store, now: () => now);
      await t.load();
      expect(before(), ['a']);
      await expectLater(pay('b'), throwsA(isA<RepeatSend>()));
      expect(api.posted, hasLength(1));
      // Another recipient is not held up, and the user may insist.
      expect(t.earlier(to: 'x'), isEmpty);
      expect((await pay('b', confirmed: {'a'})).state, SendState.pending);
    });

    test('a dismissed one is forgotten once it can no longer land', () async {
      api.submits = [const Refused('pool_full')];
      await pay('a');
      await t.dismiss('a');
      later(25 * 3600);
      expect(before(), isEmpty);
      final t2 = SendTracker(api, store, now: () => now);
      await t2.load();
      expect(await store.load(), isEmpty);
    });

    test('one that failed, says the server, counts; one carried out does not', () async {
      await pay('a');
      api.statuses['a'] = tx('a', 'confirmed', isFinal: true, executionStatus: 'failed');
      await t.tick(101);
      expect(before(), ['a']);
      await expectLater(t.resend('a'), throwsA(isA<DuplicateSend>()), reason: 'its block has it');
      api.statuses['b'] = tx('b', 'confirmed', isFinal: true);
      await pay('b', confirmed: {'a'});
      await t.tick(102);
      expect(before(), ['a']);
    });

    test('stakes, contracts, registrations and activations by their own purpose', () async {
      api.submits = [const Refused('pool_full')];
      Future<void> refused(String hash, {String? kind, bool opening = false}) => t.start(
        bytes: bytes,
        hash: hash,
        height: 100,
        amount: 7,
        fee: 1,
        to: 'c',
        kind: kind,
        account: 3,
        isOpening: opening,
      );
      await refused('stake', kind: 'stake');
      await refused('call', kind: 'call');
      await refused('key', kind: 'register_key');
      await refused('open', opening: true);
      String? found({String to = 'c', String? kind, bool opening = false}) => t
          .earlier(to: to, kind: kind, isOpening: opening)
          .map((p) => p.hash)
          .join(',');
      expect(found(kind: 'unstake'), 'stake');
      expect(found(kind: 'withdraw'), '');
      expect(found(kind: 'call'), 'call');
      expect(found(kind: 'call', to: 'd'), '');
      expect(found(kind: 'register_spare'), 'key');
      expect(found(opening: true), 'open');
      expect(found(), '');
    });

    test('sending again posts the same bytes, and never beside another one on its way', () async {
      api.submits = [const Refused('pool_full'), const Accepted()];
      await pay('a');
      await t.dismiss('a');
      final p = await t.resend('a');
      expect((p.state, p.reason, p.dismissed), (SendState.pending, null, false));
      expect([for (final b in api.posted) b.toString()], [bytes.toString(), bytes.toString()]);
      expect(t.blocksNewSendTo('r', 5), true);

      api.submits = [const Refused('pool_full'), const Accepted()];
      api.posted.clear();
      Future<void> six(String hash, Set<String> confirmed) => t.start(
        bytes: bytes, hash: hash, height: 100, amount: 6, fee: 1, to: 'r', confirmed: confirmed,
      );
      await six('c', {'a'});
      await six('d', {'a', 'c'});
      await expectLater(t.resend('c'), throwsA(isA<DuplicateSend>()));
      expect(api.posted, hasLength(2));
    });

    test('one on its way: another amount to the same recipient is said too', () async {
      for (final first in [const Accepted(), const Unknown()]) {
        final own = SendTracker(api, MemoryPendingStore(), now: () => now);
        api.submits = [first];
        Future<void> send(String hash, int amount, Set<String> confirmed) => own.start(
          bytes: bytes, hash: hash, height: 100, amount: amount, fee: 1, to: 'r', confirmed: confirmed,
        );
        await send('a', 5, {});
        await expectLater(send('b', 5, {'a'}), throwsA(isA<DuplicateSend>()));
        await expectLater(send('b', 6, {}), throwsA(isA<RepeatSend>()));
        await send('b', 6, {'a'});
        expect(own.sends, hasLength(2));
      }
    });

    test('a record that could not be saved is not posted later', () async {
      final broken = _FailingStore();
      final own = SendTracker(api, broken, now: () => now);
      api.posted.clear();
      broken.fails = true;
      await expectLater(
        own.start(bytes: bytes, hash: 'a', height: 100, amount: 5, fee: 1, to: 'r'),
        throwsA(isA<StateError>()),
      );
      broken.fails = false;
      await own.tick(100);
      expect(own.sends, isEmpty);
      expect(api.posted, isEmpty);
    });

    test('a retired tracker writes nothing and starts nothing', () async {
      final shared = MemoryPendingStore();
      final old = SendTracker(api, shared, now: () => now);
      await old.start(bytes: bytes, hash: 'a', height: 100, amount: 5, fee: 1, to: 'r');
      final slow = Completer<void>();
      api.statusWait = slow.future;
      final tick = old.tick(100);
      await pumpEventQueue();
      await old.retire();
      api.statusWait = null;
      final next = SendTracker(api, shared, now: () => now);
      await next.start(bytes: bytes, hash: 'b', height: 100, amount: 5, fee: 1, to: 'x');
      slow.complete();
      await tick;
      expect([for (final p in await shared.load()) p.hash], ['b', 'a']);
      final posted = api.posted.length;
      await expectLater(
        old.start(bytes: bytes, hash: 'c', height: 100, amount: 5, fee: 1, to: 'y'),
        throwsA(isA<StateError>()),
      );
      expect(api.posted, hasLength(posted));
    });

    test('on the mainnet the clock must pass the window of the stamped height', () async {
      DateTime at(int blocks) => DateTime.fromMillisecondsSinceEpoch((mainnetStart + blocks * 10) * 1000);
      // Signed at block 100,000, stamped 9,000 ahead, as the guard lets pass.
      now = at(100000);
      expect(heightAhead(109000, now), false);
      t = SendTracker(api, store, now: () => now, mainnet: true);
      final p = await t.start(bytes: bytes, hash: 'm', height: 109000, amount: 5, fee: 1, to: 'r');
      now = at(110000); // 27 hours later
      await t.tick(200000);
      expect(p.unresolved, true, reason: 'it can be included for another day');
      api.statuses['m'] = tx('m', 'expired');
      await t.tick(200000);
      expect(p.unresolved, true);
      now = at(109000 + 8768 + 1);
      await t.tick(200000);
      expect(p.state, SendState.expired);
      // The chain may be a little behind: a repeat is warned of for longer.
      expect(before(), ['m']);
      now = at(130000);
      expect(before(), isEmpty);
    });
  });
}

class _FailingStore extends MemoryPendingStore {
  bool fails = false;
  @override
  Future<void> save(List<PendingSend> all) =>
      fails ? Future.error(StateError('disk full')) : super.save(all);
}
