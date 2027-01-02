import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/screens/receive.dart';

import '../fakes.dart';
import 'pump.dart';

void main() {
  testWidgets('home shows the balance, the address and the history; refreshes while in front', (t) async {
    final h = Harness();
    h.api.pages = [HistoryPage([tx('h1', 'confirmed', direction: 'received', amount: 250000000, confirmations: 3)], '')];
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    expect(find.text('5 QWD'), findsOneWidget);
    expect(find.text('+2.5 QWD'), findsOneWidget);
    expect(find.text('Received'), findsOneWidget);
    h.api.acct = AccountInfo(address: h.core.info.address, balance: 750000000, height: 101, hasPolicy: false);
    await t.pump(const Duration(seconds: 10));
    await t.pump();
    expect(find.text('7.5 QWD'), findsOneWidget);
    // In the background nothing is asked.
    toBackground(t);
    h.api.acct = AccountInfo(address: h.core.info.address, balance: 1, height: 102, hasPolicy: false);
    await t.pump(const Duration(seconds: 30));
    expect(find.text('7.5 QWD'), findsOneWidget);
    toFront(t);
    await t.pumpAndSettle();
    await tapKey(t, 'tx-h1');
    expect(find.text('h1'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a confirmed transaction whose execution failed reads as failed, not final', (t) async {
    final h = Harness();
    h.api.pages = [
      HistoryPage([
        tx('h1', 'confirmed', direction: 'sent', kind: 'contract', isFinal: true, confirmations: 200, executionStatus: 'failed'),
        tx('h2', 'confirmed', direction: 'sent', kind: 'contract', isFinal: true, confirmations: 200, executionStatus: 'completed'),
      ], ''),
    ];
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    expect(find.text('FAILED'), findsOneWidget);
    expect(find.text('FINAL'), findsOneWidget);
    await tapKey(t, 'tx-h1');
    expect(find.text('Failed'), findsOneWidget);
    expect(find.text('The transaction is in a block, but its execution failed. The fee was charged.'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('no server at start: the wallet still opens, shows its address, and says it is offline', (t) async {
    final h = Harness()..api.fail = 'unreachable';
    await pumpApp(t, h);
    expect(find.byKey(const Key('unlock')), findsOneWidget, reason: 'not blocked');
    await tapKey(t, 'unlock');
    expect(find.byKey(const Key('address')), findsOneWidget);
    expect(find.byKey(const Key('error')), findsOneWidget);
    await tapKey(t, 'receive');
    expect(find.textContaining(fakeAddressText(h.core.info.address)), findsWidgets);
    await t.pageBack();
    await t.pumpAndSettle();
    // The server is back: the next refresh shows the balance, and sending works.
    h.api.fail = null;
    await h.session.refresh();
    await t.pumpAndSettle();
    expect(find.text('5 QWD'), findsOneWidget);
    expect(h.core.networkSet, true, reason: 'the core learned the network before anything is signed');
    await endApp(t);
  });

  testWidgets('no server at start and no wallet yet: blocked, as before', (t) async {
    final h = Harness(withWallet: false)..api.fail = 'unreachable';
    await pumpApp(t, h);
    expect(find.byKey(const Key('unlock')), findsNothing);
    expect(find.byKey(const Key('create')), findsNothing);
    await endApp(t);
  });

  testWidgets('a refused send can be removed from the home screen', (t) async {
    final h = Harness();
    h.api.submits = [const Refused('pool_full')];
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    await tapKey(t, 'send');
    await t.enterText(find.byKey(const Key('recipient')), fakeAddressText('cd' * 20));
    await t.enterText(find.byKey(const Key('amount')), '1');
    await tapKey(t, 'review');
    await tapKey(t, 'confirm-send');
    await t.pageBack();
    await t.pumpAndSettle();
    await t.pageBack();
    await t.pumpAndSettle();
    final hash = h.session.tracker!.sends.single.hash;
    await tapKey(t, 'pending-$hash');
    await tapKey(t, 'dismiss');
    expect(find.byKey(Key('pending-$hash')), findsNothing);
    expect(h.session.tracker!.sends, isEmpty);
    expect(h.session.tracker!.earlier(to: 'cd' * 20), hasLength(1), reason: 'kept to warn before the next payment');
    await endApp(t);
  });

  testWidgets('a server that stops answering keeps the last balance and says so', (t) async {
    final h = Harness();
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    h.api.fail = 'unreachable';
    await t.pump(const Duration(seconds: 10));
    await t.pump();
    expect(find.text('5 QWD'), findsOneWidget);
    expect(find.textContaining('cannot be reached'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('receive shows the whole address; settings: phrase behind the lock check, delete needs the word', (t) async {
    final h = Harness();
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    await tapKey(t, 'receive');
    // The address as people write it: on screen, in the QR and on the
    // clipboard - never the bare hex the app keeps inside.
    final text = fakeAddressText('ab' * 20);
    expect(find.text(text), findsOneWidget);
    expect(find.text('ab' * 20), findsNothing);
    expect(t.widget<ReceiveScreen>(find.byType(ReceiveScreen)).address, text);
    expect(receiveQrData(text), text);
    String? copied;
    t.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.setData') copied = (call.arguments as Map)['text'] as String?;
      return null;
    });
    addTearDown(() => t.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null));
    await tapKey(t, 'copy');
    expect(copied, text);
    await t.pageBack();
    await t.pumpAndSettle();
    await tapKey(t, 'settings');
    h.secrets.allow = false;
    await tapKey(t, 'show-phrase');
    expect(find.text('7. w7'), findsNothing);
    h.secrets.allow = true;
    await tapKey(t, 'show-phrase');
    expect(find.text('7. w7'), findsOneWidget);
    expect(h.core.secure, true);
    await t.pageBack();
    await t.pumpAndSettle();
    await tapKey(t, 'delete-wallet');
    await t.enterText(find.byKey(const Key('delete-word')), 'delete');
    await t.pump();
    await tapKey(t, 'delete-confirm');
    expect(h.secrets.stored, isNotNull, reason: 'the exact word is needed');
    await t.enterText(find.byKey(const Key('delete-word')), 'DELETE');
    await t.pump();
    await tapKey(t, 'delete-confirm');
    expect(h.secrets.stored, isNull);
    expect(find.byKey(const Key('create')), findsOneWidget);
    await endApp(t);
  });
}
