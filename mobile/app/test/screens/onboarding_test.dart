import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/storage/app_store.dart';

import '../fakes.dart';
import 'pump.dart';

void main() {
  testWidgets('create: the phrase is shown on a secure screen and typed back before it is stored', (t) async {
    final h = Harness(withWallet: false);
    await pumpApp(t, h);
    await tapKey(t, 'create');
    expect(h.core.secure, true, reason: 'the phrase screen is kept out of screenshots');
    expect(find.text('7. w7'), findsOneWidget);
    expect(h.secrets.stored, isNull);
    await tapKey(t, 'phrase-written');

    final fields = t.widgetList(find.byWidgetPredicate((w) => w.key is ValueKey<String> && (w.key as ValueKey<String>).value.startsWith('word-'))).toList();
    expect(fields.length, 3);
    final positions = [for (final f in fields) int.parse((f.key as ValueKey<String>).value.substring(5))];
    expect(positions.toSet().length, 3);
    expect(find.text('7. w7'), findsNothing, reason: 'the words are not visible while they are typed back');

    // A wrong word: nothing is stored.
    for (final p in positions) {
      await t.enterText(find.byKey(Key('word-$p')), p == positions.last ? 'wrong' : 'w$p');
    }
    await tapKey(t, 'confirm-continue');
    expect(find.byKey(const Key('error')), findsOneWidget);
    expect(h.secrets.stored, isNull);

    await t.enterText(find.byKey(Key('word-${positions.last}')), ' W${positions.last} ');
    await tapKey(t, 'confirm-continue');
    expect(String.fromCharCodes(h.secrets.stored!), FakeCore.phrase);
    expect(find.byKey(const Key('address')), findsOneWidget);
    expect(find.text('abababab…abababab'), findsOneWidget);
    expect(h.core.secure, false);
    await endApp(t);
  });

  testWidgets('restore: a bad phrase shows the core error; a good one opens the wallet', (t) async {
    final h = Harness(withWallet: false);
    await pumpApp(t, h);
    await tapKey(t, 'restore');
    await t.enterText(find.byKey(const Key('restore-field')), 'only three words');
    await tapKey(t, 'restore-action');
    expect(find.text('A recovery phrase has exactly 24 words.'), findsOneWidget);
    await t.enterText(find.byKey(const Key('restore-field')), FakeCore.phrase.replaceFirst('w3', 'bad'));
    await tapKey(t, 'restore-action');
    expect(find.textContaining('do not form a valid recovery phrase'), findsOneWidget);
    expect(h.secrets.stored, isNull);
    await t.enterText(find.byKey(const Key('restore-field')), FakeCore.phrase);
    await tapKey(t, 'restore-action');
    expect(find.byKey(const Key('balance')), findsOneWidget);
    expect(find.text('5 QWD'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a failed self-test blocks the app with its reason', (t) async {
    final h = Harness()..core.selfTestError = 'selftest_vectors';
    await pumpApp(t, h);
    expect(find.byKey(const Key('blocked-reason')), findsOneWidget);
    expect(find.textContaining('self-check failed'), findsOneWidget);
    expect(find.byKey(const Key('unlock')), findsNothing);
    h.core.selfTestError = null;
    await tapKey(t, 'retry');
    expect(find.byKey(const Key('unlock')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a server on another network blocks the app', (t) async {
    final h = Harness();
    h.store.values[keyChainTag] = 'ff' * 32;
    await pumpApp(t, h);
    expect(find.textContaining('another network'), findsOneWidget);
    expect(find.byKey(const Key('unlock')), findsNothing);
    await endApp(t);
  });

  testWidgets('a blocked app offers a way to change the server', (t) async {
    final h = Harness()..api.fail = 'unreachable';
    await pumpApp(t, h);
    expect(find.byKey(const Key('blocked-reason')), findsOneWidget);
    await tapKey(t, 'change-server');
    expect(find.byKey(const Key('api-field')), findsOneWidget);
    h.api.fail = null;
    await t.enterText(find.byKey(const Key('api-field')), 'https://good.example');
    await tapKey(t, 'api-save');
    expect(find.byKey(const Key('unlock')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('a stored wallet asks for the lock check; locking hides it again', (t) async {
    final h = Harness();
    await pumpApp(t, h);
    expect(find.byKey(const Key('balance')), findsNothing);
    h.secrets.allow = false;
    await tapKey(t, 'unlock');
    expect(find.byKey(const Key('error')), findsOneWidget);
    h.secrets.allow = true;
    await tapKey(t, 'unlock');
    expect(find.byKey(const Key('balance')), findsOneWidget);
    await tapKey(t, 'lock');
    expect(find.byKey(const Key('balance')), findsNothing);
    expect(find.byKey(const Key('unlock')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('two minutes in the background lock the wallet and close what was open', (t) async {
    final h = Harness();
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    await tapKey(t, 'send');
    expect(find.byKey(const Key('recipient')), findsOneWidget);
    toBackground(t);
    h.now = h.now.add(const Duration(seconds: 119));
    toFront(t);
    await t.pumpAndSettle();
    expect(find.byKey(const Key('recipient')), findsOneWidget, reason: 'not yet');
    toBackground(t);
    h.now = h.now.add(const Duration(seconds: 120));
    toFront(t);
    await t.pumpAndSettle();
    expect(find.byKey(const Key('unlock')), findsOneWidget);
    expect(find.byKey(const Key('recipient')), findsNothing);
    await endApp(t);
  });
}
