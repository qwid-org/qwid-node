import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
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

  Future<PendingSend> start({bool opening = false}) =>
      t.start(bytes: bytes, hash: 'h1', height: 100, amount: 5, fee: 300000, to: 'r', isOpening: opening);
  void later(int seconds) => now = now.add(Duration(seconds: seconds));

  test('storedBeforeFirstPost', () async {
    var storedAtPost = -1;
    api.onSubmit = () => storedAtPost = store.saves;
    await start();
    expect(storedAtPost, 1, reason: 'the send must be on disk before its bytes leave');
    expect((await store.load()).single.hash, 'h1');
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
    api.statuses['h1'] = tx('h1', 'confirmed', confirmations: 129, isFinal: true);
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
    expect(api.posted.length, 1, reason: 'the node holds it: nothing more is posted');
  });

  test('refusalOnFirstPostIsRefused', () async {
    api.submits = [const Refused('insufficient_funds')];
    final p = await start();
    expect(p.state, SendState.refused);
    expect(p.reason, 'insufficient_funds');
    expect(p.unresolved, false);
    expect(t.blocksNewSendTo('r', 5), false);
  });

  test('refusalAfterUnknownStaysUnresolved', () async {
    api.submits = [const Unknown(), const Refused('height_window')];
    final p = await start();
    later(5);
    await t.tick(101);
    expect(api.posted.length, 2);
    expect(p.state, SendState.pending, reason: 'the first post may have gone through');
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
    await t.tick(100 + 8768);
    expect(p.unresolved, true);
    await t.tick(100 + 8769);
    expect(p.state, SendState.expired);
    expect(t.blocksNewSendTo('r', 5), false);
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
    expect(api.posted.length, 1, reason: 'the same bytes are posted when the app is back');
    expect(t2.sends.single.everUnanswered, true, reason: 'the lost post may have gone through');
    expect(t2.sends.single.state, SendState.pending);
  });

  test('killedDuringFirstPostExpiresPastBound', () async {
    api.onSubmit = () => throw StateError('killed');
    await expectLater(start(opening: true), throwsStateError);
    api.onSubmit = null;
    api.submits = [const Refused('height_window')];
    final t2 = SendTracker(api, store, now: () => now);
    await t2.tick(100 + 8769);
    await t2.tick(100 + 8769);
    expect(t2.sends.single.state, SendState.expired);
    expect(t2.pendingOpening, isNull);
  });

  test('sameUnresolvedPaymentIsNotStartedTwice', () async {
    await start();
    await expectLater(
        t.start(bytes: Uint8List.fromList([9]), hash: 'h2', height: 100, amount: 5, fee: 300000, to: 'r'),
        throwsA(isA<DuplicateSend>()));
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
}
