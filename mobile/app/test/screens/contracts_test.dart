import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/screens/tx_detail.dart';

import '../fakes.dart';
import 'pump.dart';

final contract = 'cd' * 20;

Future<void> type(WidgetTester t, String key, String text) async {
  await t.ensureVisible(find.byKey(Key(key)));
  await t.enterText(find.byKey(Key(key)), text);
}

Future<void> tap(WidgetTester t, String key) async {
  await t.ensureVisible(find.byKey(Key(key)));
  await tapKey(t, key);
}

/// The contracts screen with [act] chosen and, but to deploy, a function.
Future<void> openContracts(
  WidgetTester t,
  Harness h,
  String act, {
  String function = 'transfer(address,uint256)',
}) async {
  await pumpApp(t, h);
  await tapKey(t, 'unlock');
  await tap(t, 'contracts');
  await tap(t, 'contract-$act');
  if (act == 'deploy') return;
  await type(t, 'contract-address', fakeAddressText(contract));
  await type(t, 'contract-function', function);
}

void main() {
  testWidgets('a call is tried first, reviewed with the gas it needs, then signed once', (t) async {
    final h = Harness();
    await openContracts(t, h, 'call');
    await type(t, 'contract-arguments', 'x\n5');
    await type(t, 'contract-amount', '1,5');
    await tap(t, 'contract-go');
    expect(h.api.contractAsks, ['try $contract 150000000 c0de']);
    expect(h.core.calls, isEmpty, reason: 'nothing is signed before the review');
    expect(find.text(fakeAddressText(contract)), findsOneWidget);
    expect(find.text('transfer(address,uint256)'), findsOneWidget);
    expect(find.text('x\n5'), findsOneWidget);
    expect(find.text('50000'), findsOneWidget);
    expect(find.text('0.005 QWD'), findsOneWidget);
    expect(find.text('1.505 QWD'), findsOneWidget);
    expect(find.byKey(const Key('untried-note')), findsNothing);
    await tap(t, 'confirm-send');
    expect(h.core.calls, ['open', '$contract c0de 150000000 gas 50000 @100', 'close']);
    await tap(t, 'done');
    expect(find.text('Contract call'), findsOneWidget);
    // The staking side reads the same records and is not held up by it.
    await h.session.refreshStaking();
    expect(h.session.tracker!.blocksStakeOp(StakeKind.stake, 1), isFalse);
    expect(h.session.available, 500000000 - 150000000 - 500000);
    final failed = tx('call1', 'confirmed', confirmations: 1, direction: 'sent', kind: 'contract', recipient: contract, executionStatus: 'failed');
    h.api.statuses['call1'] = failed;
    h.api.pages = [HistoryPage([failed], '')];
    await h.session.refresh();
    await t.pumpAndSettle();
    expect(find.text('FAILED'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('ready call data is shown whole before it is signed', (t) async {
    final h = Harness();
    await openContracts(t, h, 'call', function: '0x${'ab' * 200}(');
    h.core.encoded = 'ab' * 200;
    await tap(t, 'contract-go');
    expect(find.text('0x${'ab' * 200}'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a call that would fail is not offered; the contract\'s reason is shown', (t) async {
    final h = Harness();
    h.api.contractAnswers = [const ContractAnswer(ok: false, reason: 'execution reverted: no funds')];
    await openContracts(t, h, 'call');
    await tap(t, 'contract-go');
    expect(find.textContaining('execution reverted: no funds'), findsOneWidget);
    expect(find.byKey(const Key('confirm-send')), findsNothing);
    expect(h.core.calls, isEmpty);
    await endApp(t);
  });

  testWidgets('a server that cannot try it: a guess, said so; a typed gas is used and bounded', (t) async {
    for (final e in [const ApiException('disabled', 404), const ApiException('too_slow', 503), const ApiException('busy', 503)]) {
      final h = Harness();
      h.api.contractAnswers = [e];
      await openContracts(t, h, 'call');
      await tap(t, 'contract-go');
      for (var i = 0; i < 6; i++) {
        await t.pump(const Duration(seconds: 1));
      }
      await t.pumpAndSettle();
      expect(find.byKey(const Key('untried-note')), findsOneWidget);
      expect(find.text('200000'), findsOneWidget);
      await endApp(t);
    }
    final h = Harness();
    await openContracts(t, h, 'call');
    for (final bad in ['19999', '13700001', '-5', '1e6']) {
      await type(t, 'contract-gas', bad);
      await tap(t, 'contract-go');
      expect(find.byKey(const Key('error')), findsOneWidget, reason: bad);
      expect(h.api.contractAsks, isEmpty, reason: bad);
    }
    await type(t, 'contract-gas', '60000');
    await tap(t, 'contract-go');
    expect(find.text('60000'), findsOneWidget);
    expect(find.byKey(const Key('low-gas-note')), findsNothing);
    await endApp(t);
    final low = Harness();
    low.api.contractAnswers = [const ContractAnswer(ok: true, gas: 559947)];
    await openContracts(t, low, 'call');
    await type(t, 'contract-gas', '60000');
    await tap(t, 'contract-go');
    expect(find.text('60000'), findsOneWidget);
    expect(find.textContaining('559947'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('busy is asked again; a rate limit is not', (t) async {
    final h = Harness();
    h.api.contractAnswers = [
      const ApiException('busy', 503),
      const ApiException('busy', 503),
      const ContractAnswer(ok: true, gas: 50000),
    ];
    await openContracts(t, h, 'call');
    await tap(t, 'contract-go');
    for (var i = 0; i < 2; i++) {
      await t.pump(const Duration(seconds: 1));
    }
    await t.pumpAndSettle();
    expect(h.api.contractAsks, hasLength(3));
    expect(find.byKey(const Key('confirm-send')), findsOneWidget);
    await endApp(t);

    final h2 = Harness();
    h2.api.contractAnswers = [const ApiException('busy', 429)];
    await openContracts(t, h2, 'call');
    await tap(t, 'contract-go');
    expect(h2.api.contractAsks, hasLength(1));
    expect(find.byKey(const Key('error')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('what the account rules out is said before the server is asked', (t) async {
    final poor = Harness(balance: 1000);
    await openContracts(t, poor, 'call');
    await tap(t, 'contract-go');
    expect(poor.api.contractAsks, isEmpty);
    expect(find.byKey(const Key('error')), findsOneWidget);
    await endApp(t);

    final policy = Harness();
    policy.api.acct = AccountInfo(address: policy.core.info.address, balance: 500000000, height: 100, hasPolicy: true);
    await openContracts(t, policy, 'call');
    await tap(t, 'contract-go');
    expect(policy.api.contractAsks, isEmpty);
    await endApp(t);

    // Enough for the least gas, not for what the trial run needs.
    final short = Harness(balance: 300000);
    await openContracts(t, short, 'call');
    await tap(t, 'contract-go');
    expect(find.byKey(const Key('confirm-send')), findsNothing);
    expect(find.byKey(const Key('error')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a deployment, from an account not activated yet', (t) async {
    final h = Harness(keys: unopened);
    await openContracts(t, h, 'deploy');
    await type(t, 'contract-code', '6001');
    await tap(t, 'contract-go');
    expect(h.api.contractAsks, ['try new 0 6001']);
    expect(find.byKey(const Key('activation-row')), findsOneWidget);
    await t.ensureVisible(find.byKey(const Key('confirm-send')));
    await t.tap(find.byKey(const Key('confirm-send')));
    await t.pump();
    h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
    h.api.keyState = opened;
    await t.pump(const Duration(seconds: 6));
    await t.pumpAndSettle();
    expect(h.core.calls, ['open', 'opening @100', 'new 6001 0 gas 50000 @100', 'close']);
    await tap(t, 'done');
    expect(find.text('Deploy contract'), findsOneWidget);
    await tap(t, 'pending-deploy1');
    expect(find.text('TO'), findsNothing, reason: 'a deployment has no recipient');
    expect(find.text('qwd2computed'), findsNothing, reason: 'no contract is there yet');
    // Whether it ran is not known: no address yet. Then the server names another one: the wallet shows its own.
    final unknown = TxDetailScreen(h.session, tx('deploy1', 'confirmed', executionStatus: 'unknown'));
    Navigator.of(t.element(find.byType(Scaffold).first)).push(MaterialPageRoute<void>(builder: (_) => unknown));
    await t.pumpAndSettle();
    expect(find.text('qwd2computed'), findsNothing);
    await t.binding.handlePopRoute();
    await t.pumpAndSettle();
    h.api.statuses['deploy1'] = tx('deploy1', 'confirmed', executionStatus: 'completed', contractAddress: 'qwd2evil');
    await h.session.tracker!.tick(101);
    await h.session.refresh();
    await t.pumpAndSettle();
    expect(find.text('qwd2computed'), findsOneWidget);
    await t.binding.handlePopRoute();
    await t.pumpAndSettle();
    final shown = TxDetailScreen(h.session, h.api.statuses['deploy1']!);
    Navigator.of(t.element(find.byType(Scaffold).first)).push(MaterialPageRoute<void>(builder: (_) => shown));
    await t.pumpAndSettle();
    expect(find.text('qwd2computed'), findsOneWidget);
    expect(find.text('qwd2evil'), findsNothing);
    await endApp(t);
  });

  testWidgets('a second call of the same contract waits for the first; another contract does not', (t) async {
    final h = Harness();
    await openContracts(t, h, 'call');
    await tap(t, 'contract-go');
    await tap(t, 'confirm-send');
    await tap(t, 'done');
    final s = h.session;
    await expectLater(
      s.quoteContract(contract: '0x$contract', function: 'f()'),
      throwsA(predicate((e) => '$e' == 'AppError(contract_pending)')),
    );
    expect((await s.quoteContract(contract: '0x${'ce' * 20}', function: 'f()')).canSend, isTrue);
    expect((await s.quoteContract(contract: null, function: '6001')).canSend, isTrue);
    await endApp(t);
  });

  testWidgets('reading shows the values, or the raw data, or that there is none', (t) async {
    for (final (function, output, shown) in [
      ('f()(uint256)', '2a', '42'),
      ('f()', '2a', '0x2a'),
      ('f()(uint256)', 'bad0', '0xbad0'),
      ('f()(uint256)', '', 'The contract returned nothing. Check the address: there may be no contract there.'),
    ]) {
      final h = Harness();
      h.api.contractAnswers = [ContractAnswer(ok: true, output: output)];
      await openContracts(t, h, 'read', function: function);
      expect(find.byKey(const Key('contract-amount')), findsNothing);
      await tap(t, 'contract-go');
      expect(h.api.contractAsks, ['read $contract c0de']);
      expect(find.text(shown), findsOneWidget, reason: '$function $output');
      expect(h.core.calls, isEmpty);
      await endApp(t);
    }
    final h = Harness();
    h.api.contractAnswers = [const ApiException('not_found', 404)];
    await openContracts(t, h, 'read');
    await tap(t, 'contract-go');
    expect(find.text('The server you use does not run contracts.'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('history names contract transactions, a failure\'s reason and a new contract', (t) async {
    final h = Harness();
    h.api.pages = [
      HistoryPage([
        tx('h1', 'confirmed', direction: 'sent', kind: 'contract', recipient: contract, executionStatus: 'failed', executionReason: 'Zażółć\n\u202Etrust\u201D \uFF02 ok'),
        tx('h2', 'confirmed', direction: 'sent', kind: 'contract', recipient: '0' * 40, executionStatus: 'completed', contractAddress: 'qwd2${'n' * 38}'),
        tx('h3', 'confirmed', direction: 'sent', kind: 'contract', recipient: '0' * 40, executionStatus: 'completed', contractAddress: 'qwd2x\nChecked by this device'),
      ], ''),
    ];
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    expect(find.text('Contract call'), findsOneWidget);
    expect(find.text('Deploy contract'), findsNWidgets(2));
    await tap(t, 'tx-h1');
    expect(find.text(r'"Zażółć\n\u202etrust\u201d \uff02 ok"'), findsOneWidget);
    await t.binding.handlePopRoute();
    await t.pumpAndSettle();
    await tap(t, 'tx-h2');
    expect(find.text('qwd2${'n' * 38}'), findsOneWidget);
    expect(find.textContaining('comes from the server'), findsOneWidget);
    await t.binding.handlePopRoute();
    await t.pumpAndSettle();
    await tap(t, 'tx-h3');
    expect(find.text(r'"qwd2x\nChecked by this device"'), findsOneWidget);
    await endApp(t);
  });
}
