import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/storage/app_store.dart';

import '../fakes.dart';
import 'pump.dart';

NetworkInfo netOf(String primary, String secondary, {bool paused = false}) => NetworkInfo(
  chainTag: 'aa' * 32,
  chainId: 23,
  nodeHeight: 100,
  indexedHeight: 100,
  defaultGasPrice: 10,
  maxGasPrice: 100000,
  primary: SchemeInfo(primary, paused, 897),
  secondary: SchemeInfo(secondary, !paused, 4912),
  blockInterval: 10,
);

KeyState ks({List<String> p = const ['p1'], List<String> s = const []}) =>
    KeyState(primaryKeys: p, secondaryKeys: s, hasCommitments: true, boundElsewhere: const [], spareCommit: 's1');

/// A record that knows its schemes and, optionally, its keys under [pair].
void named(Harness h, {String? pair, List<String>? ids}) {
  final cur = pair == null ? '' : ',"current":{"$pair":["${ids![0]}","${ids[1]}"]}';
  h.store.values[keyWallet] =
      '{"address":"${h.core.info.address}","primaryKeyId":"p1","secondaryKeyId":"s1","primaryScheme":"Falcon-padded-512","secondaryScheme":"MAYO-2"$cur}';
}

Future<void> open(WidgetTester t, Harness h) async {
  await pumpApp(t, h);
  await tapKey(t, 'unlock');
}

void main() {
  testWidgets('no notice while the wallet can sign and nothing is to register', (t) async {
    final h = Harness();
    await open(t, h);
    expect(find.byKey(const Key('key-banner')), findsNothing);
    await endApp(t);
  });

  testWidgets('after a pause: the notice leads to the spare key registration, fee shown before signing', (t) async {
    final h = Harness(keys: ks())..api.net = netInfo(primaryPaused: true);
    await open(t, h);
    await tapKey(t, 'key-banner');
    expect(find.textContaining('paused'), findsWidgets);
    await tapKey(t, 'key-action');
    expect(find.text('Register spare key'), findsWidgets);
    expect(find.descendant(of: find.byKey(const Key('fee-row')), matching: find.text('0.05 QWD')), findsOneWidget);
    expect(find.descendant(of: find.byKey(const Key('total-row')), matching: find.text('0.05 QWD')), findsOneWidget);
    expect(find.byKey(const Key('voidable-note')), findsNothing);
    expect(h.core.calls.where((c) => c.startsWith('register')), isEmpty, reason: 'nothing signed before the confirmation');
    await tapKey(t, 'confirm-send');
    expect(h.core.calls, contains('register_spare secondary @100'));
    expect(find.byKey(const Key('done')), findsOneWidget);
    await endApp(t);
  });

  testWidgets('the network changed its scheme: one unlock of the keys, then the new key is on offer', (t) async {
    final h = Harness(keys: ks(s: ['s1']));
    named(h);
    h.api.net = netOf('ML-DSA-44', 'MAYO-2', paused: true);
    await open(t, h);
    await tapKey(t, 'key-banner');
    final prompts = h.secrets.prompts;
    expect(find.byKey(const Key('key-action')), findsNothing);
    await tapKey(t, 'refresh-keys');
    expect(h.secrets.prompts, prompts + 1);
    expect(find.byKey(const Key('refresh-keys')), findsNothing);
    await tapKey(t, 'key-action');
    expect(find.text('Register key for the new scheme'), findsWidgets);
    expect(find.byKey(const Key('voidable-note')), findsNothing, reason: 'a new primary key cannot be voided in practice');
    await tapKey(t, 'confirm-send');
    expect(h.core.calls, contains('register_key primary @100'));
    await endApp(t);
  });

  testWidgets('a new secondary key says for how long a pause would void it', (t) async {
    final h = Harness(keys: ks());
    named(h, pair: 'Falcon-padded-512/ML-DSA-65', ids: ['p1', 'n2']);
    h.api.net = netOf('Falcon-padded-512', 'ML-DSA-65');
    await open(t, h);
    await tapKey(t, 'key-banner');
    await tapKey(t, 'key-action');
    expect(find.byKey(const Key('voidable-note')), findsOneWidget);
    expect(find.textContaining('60480'), findsOneWidget);
    expect(find.textContaining('block 60580'), findsOneWidget, reason: 'the height it holds until: 100 + 60480');
    await endApp(t);
  });

  testWidgets('stuck: says the coins are safe and names recovery on a computer; offers no action', (t) async {
    final h = Harness(keys: ks(s: ['s1']));
    named(h, pair: 'ML-DSA-44/MAYO-2', ids: ['n1', 's1']);
    h.api.net = netOf('ML-DSA-44', 'MAYO-2');
    await open(t, h);
    await tapKey(t, 'key-banner');
    expect(find.textContaining('recoverKey'), findsOneWidget);
    expect(find.textContaining('coins are safe'), findsOneWidget);
    expect(find.byKey(const Key('key-action')), findsNothing);
    await endApp(t);
  });

  testWidgets('a lost phrase: the home notice leads to entering it again; then the notice is gone', (t) async {
    final h = Harness()..secrets.lost = true;
    await open(t, h);
    expect(find.byKey(const Key('balance')), findsOneWidget, reason: 'the wallet is still shown');
    await tapKey(t, 'reenter-phrase');
    await t.enterText(find.byKey(const Key('restore-field')), FakeCore.phrase);
    await tapKey(t, 'restore-action');
    expect(find.byKey(const Key('reenter-phrase')), findsNothing);
    expect(find.byKey(const Key('balance')), findsOneWidget);
    expect(h.secrets.lost, false);
    await endApp(t);
  });

  testWidgets('settings: the key status names the schemes and the keys in force', (t) async {
    final h = Harness(keys: ks(s: ['s1']));
    named(h, pair: 'ML-DSA-44/MAYO-2', ids: ['n1', 's1']);
    h.api.net = netOf('ML-DSA-44', 'MAYO-2', paused: true);
    await open(t, h);
    await tapKey(t, 'settings');
    await tapKey(t, 'key-status');
    expect(find.text('Falcon-padded-512'), findsOneWidget);
    expect(find.text('ML-DSA-44 (paused)'), findsOneWidget);
    expect(find.text('MAYO-2'), findsWidgets);
    expect(find.byKey(const Key('keys-in-force')), findsOneWidget);
    await endApp(t);
  });
}
