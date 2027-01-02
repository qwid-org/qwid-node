import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/screens/common.dart';

import '../fakes.dart';
import 'pump.dart';

final to = 'cd' * 20;

Future<void> review(WidgetTester t, Harness h, String amount) async {
  await pumpApp(t, h);
  await tapKey(t, 'unlock');
  await tapKey(t, 'send');
  await t.enterText(find.byKey(const Key('recipient')), fakeAddressText(to));
  await t.enterText(find.byKey(const Key('amount')), amount);
  await tapKey(t, 'review');
}

void main() {
  testWidgets('send: fee and total are shown before anything is signed; confirm signs once', (t) async {
    final h = Harness();
    await review(t, h, '1.5');
    expect(find.text('1.5 QWD'), findsOneWidget);
    expect(find.text('0.003 QWD'), findsOneWidget);
    expect(find.text('1.503 QWD'), findsOneWidget);
    expect(find.byKey(const Key('activation-row')), findsNothing);
    expect(h.core.calls, isEmpty);
    final prompts = h.secrets.prompts;
    await tapKey(t, 'confirm-send');
    expect(h.secrets.prompts, prompts + 1);
    expect(h.core.calls, ['open', 'transfer $to 150000000 @100', 'close']);
    expect(find.byKey(const Key('done')), findsOneWidget);
    expect(find.byKey(const Key('confirm-send')), findsNothing, reason: 'no second tap can sign again');
    await tapKey(t, 'done');
    expect(find.byKey(const Key('pending-tx1')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('first send of a restored wallet: the review says that no recovery commitment is set', (t) async {
    await review(t, Harness(created: false, keys: unopened), '1');
    expect(find.byKey(const Key('no-recovery-note')), findsOneWidget);
    expect(find.text('0.01238 QWD'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('first send: the activation fee is shown too; the transfer waits for the key', (t) async {
    final h = Harness(keys: unopened);
    await review(t, h, '1');
    expect(find.byKey(const Key('activation-row')), findsOneWidget);
    expect(find.byKey(const Key('no-recovery-note')), findsNothing);
    expect(find.text('0.01258 QWD'), findsOneWidget);
    expect(find.text('1.01558 QWD'), findsOneWidget);
    await t.tap(find.byKey(const Key('confirm-send')));
    await t.pump();
    await t.pump(const Duration(seconds: 6));
    expect(find.text('Waiting for the activation to be included…'), findsOneWidget);
    expect(h.core.calls, ['open', 'opening @100']);
    await t.binding.handlePopRoute();
    await t.pump();
    expect(find.byKey(const Key('step')), findsOneWidget, reason: 'back does not leave a send in progress');
    h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
    h.api.keyState = opened;
    await t.pump(const Duration(seconds: 5));
    await t.pumpAndSettle();
    expect(h.core.calls, ['open', 'opening @100', 'transfer $to 100000000 @100', 'close']);
    expect(find.byKey(const Key('done')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('the recipient is shown as text on the confirmation; an old bare-hex address is told so', (t) async {
    final h = Harness();
    await review(t, h, '1');
    expect(find.text(fakeAddressText(to)), findsOneWidget, reason: 'the confirmation names the recipient as people write it');
    expect(find.text(to), findsNothing);
    await endApp(t);

    final h2 = Harness();
    await pumpApp(t, h2);
    await tapKey(t, 'unlock');
    await tapKey(t, 'send');
    await t.enterText(find.byKey(const Key('recipient')), to);
    await t.enterText(find.byKey(const Key('amount')), '1');
    await tapKey(t, 'review');
    expect(find.textContaining('old form'), findsOneWidget);
    expect(find.byKey(const Key('total-row')), findsNothing);
    expect(h2.core.calls, isEmpty, reason: 'nothing is signed for a refused recipient');
    await endApp(t);
  });

  testWidgets('a decimal comma is read as a point; other comma forms are refused', (t) async {
    final h = Harness();
    await review(t, h, '1,5');
    expect(find.text('1.5 QWD'), findsOneWidget);
    expect(h.core.calls, isNot(contains('close')), reason: 'nothing signed yet');
    await endApp(t);
    expect(normalAmount(' 1,5 '), '1.5');
    expect(normalAmount('0,125'), '0.125');
    expect(normalAmount('12,25'), '12.25');
    expect(normalAmount('1,5000'), '1.5000');
    // A thousand or one and a half? Not guessed: left as typed and refused.
    expect(normalAmount('1,000'), '1,000');
    expect(normalAmount('25,500'), '25,500');
    expect(normalAmount('1.5'), '1.5');
    // Not rewritten: the core refuses them as it does today.
    expect(normalAmount('1.234,5'), '1.234,5');
    expect(normalAmount('1,2,3'), '1,2,3');
    // Rewritten, and refused by the core as '.5' and '5.' are today.
    expect(normalAmount(',5'), '.5');
    expect(normalAmount('5,'), '5.');
  });

  testWidgets('a comma form that is not a number never reaches the review', (t) async {
    final h = Harness();
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    await tapKey(t, 'send');
    await t.enterText(find.byKey(const Key('recipient')), fakeAddressText(to));
    await t.enterText(find.byKey(const Key('amount')), '1,2,3');
    await tapKey(t, 'review');
    expect(find.byKey(const Key('confirm-send')), findsNothing);
    expect(find.byKey(const Key('error')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('the phone clock is more than a minute off the server: the review says so', (t) async {
    final h = Harness();
    h.api.net = netInfo(serverTime: h.now.add(const Duration(seconds: 61)));
    await review(t, h, '1');
    expect(find.byKey(const Key('clock-note')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('59 seconds off: no note; no server time: no note', (t) async {
    final h = Harness();
    h.api.net = netInfo(serverTime: h.now.subtract(const Duration(seconds: 59)));
    await review(t, h, '1');
    expect(find.byKey(const Key('clock-note')), findsNothing);
    await endApp(t);
    final h2 = Harness();
    await review(t, h2, '1');
    expect(find.byKey(const Key('clock-note')), findsNothing);
    await endApp(t);
  });

  testWidgets('in the background the activation wait asks the server nothing and signs nothing; it goes on in front', (t) async {
    final h = Harness(keys: unopened);
    await review(t, h, '1');
    await t.tap(find.byKey(const Key('confirm-send')));
    await t.pump();
    await t.pump(const Duration(seconds: 6));
    expect(h.core.calls, ['open', 'opening @100']);
    toBackground(t);
    h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
    h.api.keyState = opened;
    final asked = h.api.networkCalls;
    await t.pump(const Duration(seconds: 5));
    await t.pump(const Duration(seconds: 5));
    await t.pump(const Duration(seconds: 5));
    expect(h.api.networkCalls, asked, reason: 'no call while the app is not in front');
    expect(h.core.calls, ['open', 'opening @100']);
    toFront(t);
    await t.pump(const Duration(seconds: 5));
    await t.pumpAndSettle();
    expect(h.core.calls.where((c) => c.startsWith('transfer')), hasLength(1));
    await endApp(t);
  });

  testWidgets('away past the activation wait: the send ends, the keys close, and nothing is signed on return', (t) async {
    final h = Harness(keys: unopened);
    await review(t, h, '1');
    await t.tap(find.byKey(const Key('confirm-send')));
    await t.pump();
    await t.pump(const Duration(seconds: 6));
    toBackground(t);
    h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
    h.api.keyState = opened;
    final asked = h.api.networkCalls;
    h.now = h.now.add(const Duration(minutes: 10));
    await t.pump(const Duration(seconds: 5));
    await t.pump(const Duration(seconds: 5));
    expect(h.api.networkCalls, asked);
    expect(h.core.calls.last, 'close', reason: 'the keys do not stay in memory while away');
    toFront(t);
    await t.pump(const Duration(seconds: 5));
    await t.pumpAndSettle();
    expect(h.core.calls.where((c) => c.startsWith('transfer')), isEmpty);
    await endApp(t);
  });

  testWidgets('not enough QWD: the reason is shown and there is no confirm button', (t) async {
    final h = Harness(balance: 100000000);
    await review(t, h, '1');
    expect(find.text('Not enough QWD for the amount and the fees.'), findsOneWidget);
    expect(find.byKey(const Key('confirm-send')), findsNothing);
    await endApp(t);
  });

  testWidgets('advanced: a higher gas price shows its fee before signing and is the price signed', (t) async {
    final h = Harness();
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    await tapKey(t, 'send');
    await t.enterText(find.byKey(const Key('recipient')), fakeAddressText(to));
    await t.enterText(find.byKey(const Key('amount')), '1');
    expect(find.byKey(const Key('gas-price')), findsNothing, reason: 'hidden until asked for');
    await tapKey(t, 'advanced');
    await t.enterText(find.byKey(const Key('gas-price')), '0');
    await tapKey(t, 'review');
    expect(find.text('The network fee price is out of range.'), findsOneWidget);
    expect(find.byKey(const Key('total-row')), findsNothing);
    await t.enterText(find.byKey(const Key('gas-price')), '50');
    await tapKey(t, 'review');
    expect(find.descendant(of: find.byKey(const Key('fee-row')), matching: find.text('0.015 QWD')), findsOneWidget);
    expect(find.descendant(of: find.byKey(const Key('total-row')), matching: find.text('1.015 QWD')), findsOneWidget);
    await tapKey(t, 'confirm-send');
    expect(h.core.gasPrices, [50]);
    await endApp(t);
  });

  testWidgets('a bad address or amount never reaches the review', (t) async {
    final h = Harness();
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    await tapKey(t, 'send');
    await t.enterText(find.byKey(const Key('recipient')), 'nonsense');
    await t.enterText(find.byKey(const Key('amount')), '1');
    await tapKey(t, 'review');
    expect(find.textContaining('not a QWD address'), findsOneWidget);
    expect(find.byKey(const Key('total-row')), findsNothing);
    await endApp(t);
  });

  testWidgets('a refusal shows the reason and leaves the confirm button', (t) async {
    final h = Harness()..api.submits = [const Refused('pool_full')];
    await review(t, h, '1');
    await tapKey(t, 'confirm-send');
    expect(find.text('The network is full right now. Try again later.'), findsOneWidget);
    expect(find.byKey(const Key('done')), findsNothing);
    await endApp(t);
  });

  testWidgets('after a refusal nothing is signed again until the user accepts that both may count', (t) async {
    final h = Harness()..api.submits = [const Refused('refused'), const Refused('refused'), const Accepted()];
    await review(t, h, '1');
    expect(find.byKey(const Key('repeat-confirm')), findsNothing);
    await tapKey(t, 'confirm-send');
    expect(h.api.posted.length, 1);
    expect(find.byKey(const Key('repeat-tx1')), findsOneWidget);
    await tapKey(t, 'confirm-send');
    expect(h.api.posted.length, 1, reason: 'the button waits for the consent');
    await tapKey(t, 'repeat-confirm');
    await tapKey(t, 'confirm-send');
    expect(h.api.posted.length, 2);
    await tapKey(t, 'confirm-send');
    expect(h.api.posted.length, 2, reason: 'a consent counts once');
    await tapKey(t, 'repeat-confirm');
    await tapKey(t, 'confirm-send');
    expect(h.api.posted.length, 3);
    expect(find.byKey(const Key('done')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('an unanswered send is shown as unresolved and cannot be signed again', (t) async {
    final h = Harness()..api.submits = [const Unknown()];
    await review(t, h, '1');
    await tapKey(t, 'confirm-send');
    await tapKey(t, 'done');
    await tapKey(t, 'pending-tx1');
    expect(find.byKey(const Key('unresolved-note')), findsOneWidget);
    await t.pageBack();
    await t.pumpAndSettle();
    await tapKey(t, 'send');
    await t.enterText(find.byKey(const Key('recipient')), fakeAddressText(to));
    await t.enterText(find.byKey(const Key('amount')), '1');
    await tapKey(t, 'review');
    expect(find.textContaining('still unresolved'), findsOneWidget);
    expect(find.byKey(const Key('confirm-send')), findsNothing);
    await endApp(t);
  });

  Future<void> again(WidgetTester t) async {
    await t.pageBack();
    await t.pumpAndSettle();
    await tapKey(t, 'review');
  }

  testWidgets('a refused payment: a new one needs the user\'s word that both may be carried out', (t) async {
    final h = Harness()..api.submits = [const Refused('pool_full'), const Accepted()];
    await review(t, h, '1');
    expect(find.byKey(const Key('repeat-confirm')), findsNothing);
    await tapKey(t, 'confirm-send');
    await again(t);
    expect(find.byKey(const Key('repeat-tx1')), findsOneWidget);
    expect(t.widget<ButtonStyleButton>(find.byKey(const Key('confirm-send'))).enabled, false);
    expect(h.api.posted, hasLength(1));
    await tapKey(t, 'repeat-confirm');
    await tapKey(t, 'confirm-send');
    expect(h.api.posted, hasLength(2));
    expect(h.core.calls.where((c) => c.startsWith('transfer')), hasLength(2));
    expect(find.byKey(const Key('done')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a refused payment: the same transaction again, without the keys', (t) async {
    final h = Harness()..api.submits = [const Refused('pool_full'), const Accepted()];
    await review(t, h, '1');
    await tapKey(t, 'confirm-send');
    await again(t);
    expect(find.byKey(const Key('repeat-fee-tx1')), findsOneWidget);
    final prompts = h.secrets.prompts;
    await tapKey(t, 'resend-tx1');
    expect(h.api.posted[1], h.api.posted[0]);
    expect(h.secrets.prompts, prompts);
    expect(h.core.calls.where((c) => c.startsWith('transfer')), hasLength(1));
    expect(find.byKey(const Key('done')), findsOneWidget);
    expect(find.byKey(const Key('resent-activation')), findsNothing);
    await endApp(t);
  });

  testWidgets('a refused activation can be sent again; the payment is said not to be', (t) async {
    final h = Harness(keys: unopened)..api.submits = [const Refused('pool_full'), const Accepted()];
    await review(t, h, '1');
    await tapKey(t, 'confirm-send');
    await again(t);
    await tapKey(t, 'resend-open1');
    expect(h.api.posted.map((b) => b[0]), [1, 1]);
    expect(find.byKey(const Key('resent-activation')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a fee far above the usual is pointed out', (t) async {
    final h = Harness();
    await review(t, h, '1');
    expect(find.byKey(const Key('high-fee-note')), findsNothing);
    await endApp(t);
    // The server's own default price.
    final n = netInfo();
    final dear = Harness()
      ..api.net = NetworkInfo(
        chainTag: n.chainTag,
        chainId: n.chainId,
        nodeHeight: n.nodeHeight,
        indexedHeight: n.indexedHeight,
        defaultGasPrice: 101,
        maxGasPrice: n.maxGasPrice,
        primary: n.primary,
        secondary: n.secondary,
        blockInterval: 10,
      );
    await review(t, dear, '1');
    expect(find.byKey(const Key('high-fee-note')), findsOneWidget);
    await tapKey(t, 'confirm-send');
    expect(dear.api.posted, isEmpty, reason: 'one tap does not agree to the fee');
    await tapKey(t, 'high-fee-confirm');
    await tapKey(t, 'confirm-send');
    expect(dear.api.posted.length, 1);
    await endApp(t);
  });
}
