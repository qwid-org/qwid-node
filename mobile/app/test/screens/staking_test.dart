import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';

import '../fakes.dart';
import 'pump.dart';

ValidatorInfo val(int id, int total, {int blocks = 0, int att = 0, int? share, int? shareMin, bool op = true, String? pendingOp}) => ValidatorInfo(
    id: id,
    address: '${id.toRadixString(16).padLeft(4, '0')}${'0' * 36}',
    operator: op ? 'cc' * 20 : '',
    hasOperator: op,
    totalStaked: total,
    totalApproximate: false,
    stakerCount: 3,
    blocksProduced: blocks,
    attestations: att,
    lastBlockHeight: blocks > 0 ? 99 : 0,
    lastBlockTime: 0,
    lastAttestationHeight: att > 0 ? 98 : 0,
    shareBlocks: share == null ? null : 50,
    shareLast: share,
    shareMin: shareMin ?? share,
    shareMax: share,
    pendingOperator: pendingOp,
    pendingOperatorFrom: pendingOp == null ? null : 8740);

Harness harness({int balance = 250000000000, int nextChangeAt = 0}) {
  final h = Harness(balance: balance);
  h.api.validatorList = ValidatorList(height: 100, indexedHeight: 100, window: 1000, validators: [
    val(1, 100000000000000, blocks: 600, share: 200),
    val(2, 300000000000000, blocks: 390, share: 250, shareMin: 100),
    val(7, 200000000000, att: 41, op: false),
  ]);
  h.api.stakingInfo = StakingInfo(height: 100, pacingBlocks: 36, minStake: 100000000000, positions: [
    StakePosition(id: 2, staked: 300000000000, withdrawable: 4140000, locked: 0, lastStakeHeight: 90, nextChangeAt: nextChangeAt, operational: false),
  ]);
  return h;
}

Future<void> openStaking(WidgetTester t, Harness h) async {
  await pumpApp(t, h);
  await tapKey(t, 'unlock');
  await tapKey(t, 'staking');
}

void main() {
  testWidgets('home opens staking: the position with its stake and rewards', (t) async {
    final h = harness();
    await openStaking(t, h);
    expect(find.byKey(const Key('position-2')), findsOneWidget);
    expect(find.text('3000 QWD'), findsOneWidget);
    expect(find.text('0.0414 QWD'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('validators are sorted by stake, searched by number', (t) async {
    final h = harness();
    await openStaking(t, h);
    await tapKey(t, 'validators');
    double y(int id) => t.getTopLeft(find.byKey(Key('validator-$id'))).dy;
    expect(y(2) < y(1) && y(1) < y(7), true, reason: 'largest total first');
    await t.enterText(find.byKey(const Key('validator-search')), '7');
    await t.pumpAndSettle();
    expect(find.byKey(const Key('validator-7')), findsOneWidget);
    expect(find.byKey(const Key('validator-1')), findsNothing);
    await endApp(t);
  });

  testWidgets('a recorded operator change is shown with the block it takes effect at', (t) async {
    final h = harness();
    h.api.validatorList = ValidatorList(height: 100, indexedHeight: 100, window: 1000, validators: [
      val(1, 100000000000000, blocks: 600, share: 200, pendingOp: 'dd' * 20),
      val(2, 300000000000000, blocks: 390, share: 250),
    ]);
    await openStaking(t, h);
    await tapKey(t, 'validators');
    await tapKey(t, 'validator-1');
    expect(find.byKey(const Key('pending-operator')), findsOneWidget);
    expect(find.textContaining('8740'), findsOneWidget);
    await t.pageBack();
    await t.pumpAndSettle();
    await tapKey(t, 'validator-2');
    expect(find.byKey(const Key('pending-operator')), findsNothing);
    await endApp(t);
  });

  testWidgets('a pending unstake shows the fee it costs, not minus zero', (t) async {
    final h = harness();
    h.api.submits = [const Busy(Duration(seconds: 30))];
    await openStaking(t, h);
    await tapKey(t, 'position-2');
    await tapKey(t, 'unstake-action');
    await t.enterText(find.byKey(const Key('stake-amount')), '3000');
    await tapKey(t, 'stake-review');
    await t.tap(find.byKey(const Key('confirm-send')));
    await t.pump();
    await t.pump(const Duration(seconds: 1));
    final rec = h.session.tracker!.sends.single;
    expect(rec.amount, lessThan(0));
    await t.pumpWidget(const SizedBox());
    await t.pump();
    final h2 = h;
    await pumpApp(t, h2);
    expect(find.textContaining('−0 QWD'), findsNothing);
    await endApp(t);
  });

  testWidgets('detail shows blocks, attestations and the share as history', (t) async {
    final h = harness();
    await openStaking(t, h);
    await tapKey(t, 'validators');
    await tapKey(t, 'validator-2');
    expect(find.descendant(of: find.byKey(const Key('stats-blocks')), matching: find.text('390')), findsOneWidget);
    expect(find.descendant(of: find.byKey(const Key('stats-attestations')), matching: find.text('0')), findsOneWidget);
    expect(find.descendant(of: find.byKey(const Key('stats-share')), matching: find.text('10% to 25%')), findsOneWidget);
    expect(find.textContaining('can change with any block'), findsOneWidget);
    expect(find.textContaining('recent blocks'), findsWidgets);
    await endApp(t);
  });

  testWidgets('an account that produced nothing says so, and shows its attestations and no operator', (t) async {
    final h = harness();
    await openStaking(t, h);
    await tapKey(t, 'validators');
    await tapKey(t, 'validator-7');
    expect(find.text('No blocks produced in the last 1000 blocks'), findsOneWidget);
    expect(find.descendant(of: find.byKey(const Key('stats-attestations')), matching: find.text('41')), findsOneWidget);
    expect(find.text('No operator'), findsOneWidget);
    expect(find.byKey(const Key('stats-share')), findsNothing);
    // No stake here: only staking is offered.
    expect(find.byKey(const Key('stake-action')), findsOneWidget);
    expect(find.byKey(const Key('unstake-action')), findsNothing);
    await endApp(t);
  });

  testWidgets('a stake below the minimum is refused with its text; a valid one shows account, fee and total', (t) async {
    final h = harness();
    await openStaking(t, h);
    await tapKey(t, 'validators');
    await tapKey(t, 'validator-1');
    await tapKey(t, 'stake-action');
    await t.enterText(find.byKey(const Key('stake-amount')), '999');
    await tapKey(t, 'stake-review');
    expect(find.text('A stake must be at least the network\'s minimum.'), findsOneWidget);
    expect(find.byKey(const Key('confirm-send')), findsNothing);
    await t.pageBack();
    await t.pumpAndSettle();
    await t.enterText(find.byKey(const Key('stake-amount')), '1000');
    await tapKey(t, 'advanced');
    await t.enterText(find.byKey(const Key('gas-price')), '20');
    await tapKey(t, 'stake-review');
    expect(find.descendant(of: find.byKey(const Key('fee-row')), matching: find.text('0.006 QWD')), findsOneWidget);
    await t.pageBack();
    await t.pumpAndSettle();
    await t.enterText(find.byKey(const Key('gas-price')), '');
    await tapKey(t, 'stake-review');
    expect(find.text('Stake'), findsWidgets);
    expect(find.text('Account 1'), findsOneWidget);
    expect(find.descendant(of: find.byKey(const Key('fee-row')), matching: find.text('0.003 QWD')), findsOneWidget);
    expect(find.descendant(of: find.byKey(const Key('total-row')), matching: find.text('1000.003 QWD')), findsOneWidget);
    await tapKey(t, 'confirm-send');
    expect(h.core.calls, contains('stake 1 100000000000 @100'));
    expect(find.byKey(const Key('done')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a paced position names its block and offers only the withdrawal', (t) async {
    final h = harness(nextChangeAt: 126);
    await openStaking(t, h);
    await tapKey(t, 'position-2');
    expect(find.text('Can be changed from block 126 (in about 5 min)'), findsOneWidget);
    expect(t.widget<ButtonStyleButton>(find.byKey(const Key('unstake-action'))).onPressed, isNull);
    expect(t.widget<ButtonStyleButton>(find.byKey(const Key('stake-action'))).onPressed, isNull);
    expect(t.widget<ButtonStyleButton>(find.byKey(const Key('withdraw-action'))).onPressed, isNotNull);
    await endApp(t);
  });

  testWidgets('unstake everything: Max fills the amount, the total is the fee only', (t) async {
    final h = harness(balance: 0);
    await openStaking(t, h);
    await tapKey(t, 'position-2');
    await tapKey(t, 'unstake-action');
    await tapKey(t, 'stake-max');
    expect(find.text('3000'), findsOneWidget);
    await tapKey(t, 'stake-review');
    expect(find.text('Unstake'), findsWidgets);
    expect(find.descendant(of: find.byKey(const Key('total-row')), matching: find.text('0.003 QWD')), findsOneWidget);
    await tapKey(t, 'confirm-send');
    expect(h.core.calls, contains('unstake 2 300000000000 @100'));
    await endApp(t);
  });

  testWidgets('a refused unstake is named when a stake follows', (t) async {
    final h = harness();
    await openStaking(t, h);
    h.api.submits = [const Refused('pool_full')];
    await h.session
        .send(await h.session.quoteStakeOp(StakeKind.unstake, 2, '100'), 'r')
        .then((_) {}, onError: (_) {});
    await tapKey(t, 'validators');
    await tapKey(t, 'validator-1');
    await tapKey(t, 'stake-action');
    await t.enterText(find.byKey(const Key('stake-amount')), '1000');
    await tapKey(t, 'stake-review');
    expect(find.text('Unstake'), findsOneWidget);
    expect(find.text('Account 2'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('history labels staking rows by what they did', (t) async {
    final h = harness();
    h.api.pages = [
      HistoryPage([
        tx('u1', 'confirmed', direction: 'sent', amount: -100000000000, kind: 'staking', recipient: '0002${'0' * 36}'),
        tx('w1', 'confirmed', direction: 'sent', amount: -4140000, kind: 'staking', recipient: '0102${'0' * 36}'),
        tx('s1', 'confirmed', direction: 'sent', amount: 100000000000, kind: 'staking', recipient: '0002${'0' * 36}'),
      ], '')
    ];
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    expect(find.text('Unstaked'), findsOneWidget);
    expect(find.text('Rewards withdrawn'), findsOneWidget);
    expect(find.text('Staked'), findsOneWidget);
    expect(find.text('+1000 QWD'), findsOneWidget);
    expect(find.text('+0.0414 QWD'), findsOneWidget);
    expect(find.text('−1000 QWD'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a lock someone else paid into this wallet reads as received, not as money leaving', (t) async {
    final h = harness();
    h.api.pages = [
      HistoryPage([
        tx('l1', 'confirmed', direction: 'received', amount: 50000000000, kind: 'staking', recipient: h.core.info.address),
        tx('l2', 'confirmed', direction: 'sent', amount: 20000000000, kind: 'staking', recipient: 'ab' * 20),
        tx('bad', 'confirmed', direction: 'sent', amount: 100000000, kind: 'staking', recipient: 'zzzz${'0' * 36}'),
      ], '')
    ];
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    expect(find.text('Locked stake received'), findsOneWidget);
    expect(find.text('+500 QWD'), findsOneWidget);
    expect(find.text('Locked stake sent'), findsNWidgets(2));
    expect(find.text('−200 QWD'), findsOneWidget);
    expect(find.text('Staked'), findsNothing);
    await endApp(t);
  });

  testWidgets('a server that cannot be read says so on the staking screen', (t) async {
    final h = harness();
    h.api.stakingFails = true;
    await openStaking(t, h);
    expect(find.byKey(const Key('error')), findsOneWidget);
    await endApp(t);
  });
}
