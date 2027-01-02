import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/app.dart';
import 'package:qwidchain/l10n/app_localizations_en.dart';
import 'package:qwidchain/l10n/error_texts.dart';
import 'package:qwidchain/storage/app_store.dart';
import 'package:qwidchain/storage/secret_store.dart';
import 'package:qwidchain/wallet/send_planner.dart' show WalletInfo;
import 'package:qwidchain/wallet/session.dart';

import '../fakes.dart';
import '../secret_store_test.dart' show FakeLegacy, FakeVault;
import 'desktop_password_test.dart'
    show
        SlowApi,
        codeOf,
        createAndConfirm,
        key,
        otherWords,
        twoWallets,
        typeWords;
import 'pump.dart';

/// Holds sealing back while [gate] is set.
class SlowSecrets extends FakeSecrets {
  Completer<void>? gate;

  @override
  Future<void> savePhrase(Uint8List phrase, {String reason = ''}) async {
    await gate?.future;
    await super.savePhrase(phrase, reason: reason);
  }
}

/// The app on a phone, with a slow server and a slow lock check.
class Phone {
  Phone({bool withWallet = false, SecretStore? store})
    : h = Harness(withWallet: withWallet) {
    api = SlowApi(h.api);
    if (withWallet) secrets.stored = h.secrets.stored;
    session = Session(
      Services(
        otherSchemes: true,
        core: h.core,
        secrets: store ?? secrets,
        store: h.store,
        apiFor: (_) => api,
        defaultApi: 'https://api.example',
        now: () => h.now,
      ),
    );
  }
  final Harness h;
  final secrets = SlowSecrets();
  late final SlowApi api;
  late final Session session;

  String get words => String.fromCharCodes(secrets.stored!);
  String? get record => h.store.values[keyWallet];

  /// From now on words give the wallet at [address].
  void gives(String address) => h.core.info = WalletInfo(
    address: address,
    primaryKeyId: 'p-$address',
    secondaryKeyId: 's-$address',
  );

  Future<void> pump(WidgetTester t) async {
    t.view.physicalSize = const Size(1080, 2600);
    t.view.devicePixelRatio = 2.0;
    addTearDown(t.view.reset);
    await t.pumpWidget(QwidChainApp(session));
    await t.pumpAndSettle();
  }
}

/// Leaves the screen past what holds the user on it.
Future<void> leave(WidgetTester t) async {
  t.state<NavigatorState>(find.byType(Navigator).first).pop();
  await t.pumpAndSettle();
}

/// The back gesture or button.
Future<void> back(WidgetTester t) async {
  await t.binding.handlePopRoute();
  await t.pumpAndSettle();
}

final first = 'ab' * 20, second = 'ef' * 20;

void main() {
  testWidgets('a create left behind never replaces a restored wallet', (
    t,
  ) async {
    final p = Phone();
    await p.pump(t);
    final slow = p.api.gate = Completer();
    await createAndConfirm(t);
    await t.tap(key('confirm-continue'));
    await t.pumpAndSettle();
    await leave(t);
    await leave(t);
    p.api.gate = null;
    p.gives(second);
    await tapKey(t, 'restore');
    await typeWords(t, otherWords);
    expect(p.session.stage, Stage.ready);
    final record = p.record;
    p.gives(first);

    slow.complete();
    await t.pumpAndSettle();
    expect(p.words, otherWords);
    expect(p.record, record);
    expect(p.session.wallet!.address, second);
    await endApp(t);
  });

  testWidgets('a restore left behind never replaces a created wallet', (
    t,
  ) async {
    final p = Phone();
    await p.pump(t);
    final slow = p.api.gate = Completer();
    await tapKey(t, 'restore');
    await typeWords(t, otherWords);
    await leave(t);
    p.api.gate = null;
    p.gives(second);
    await createAndConfirm(t);
    await tapKey(t, 'confirm-continue');
    expect(p.session.stage, Stage.ready);
    final record = p.record;
    p.gives(first);

    slow.complete();
    await t.pumpAndSettle();
    expect(p.words, FakeCore.phrase);
    expect(p.record, record);
    await endApp(t);
  });

  testWidgets('no way back while a wallet is being adopted', (t) async {
    final p = Phone();
    await p.pump(t);
    // Created.
    p.api.gate = Completer();
    await createAndConfirm(t);
    await t.tap(key('confirm-continue'));
    await t.pumpAndSettle();
    await back(t);
    expect(key('confirm-continue'), findsOneWidget);
    p.h.api.fail = 'unreachable';
    p.api.gate!.complete();
    await t.pumpAndSettle();
    await back(t);
    expect(
      key('confirm-continue'),
      findsNothing,
      reason: 'free after an error',
    );
    await back(t);
    p.h.api.fail = null;
    // Restored, then chosen.
    twoWallets(p.h);
    p.api.gate = Completer();
    await tapKey(t, 'restore');
    await typeWords(t);
    await back(t);
    expect(key('restore-field'), findsOneWidget);
    p.api.gate!.complete();
    await t.pumpAndSettle();
    p.secrets.gate = Completer();
    await tapKey(t, 'candidate-0');
    await back(t);
    expect(key('candidate-0'), findsOneWidget);
    p.secrets.gate!.complete();
    await t.pumpAndSettle();
    expect(p.words, FakeCore.phrase);
    expect(key('balance'), findsOneWidget);
    await endApp(t);
  });

  test('sealed late, the words left behind do not come last', () async {
    final p = Phone();
    await p.session.boot();
    p.gives(first);
    p.secrets.gate = Completer();
    final left = codeOf(p.session.adoptPhrase(FakeCore.phrase));
    await pumpEventQueue();
    final kept = codeOf(p.session.adoptPhrase(otherWords));
    await pumpEventQueue();
    p.gives(second);
    p.secrets.gate!.complete();
    expect(await left, 'not_authenticated');
    expect(await kept, '');
    expect(p.words, otherWords);
    expect(p.session.stage, Stage.ready);
    expect(p.session.wallet, isNotNull);
    expect(p.record, isNotNull);
  });

  test('a choice cancelled while it is made seals no zeros', () async {
    final p = Phone();
    await p.session.boot();
    twoWallets(p.h);
    await p.session.adoptPhrase(FakeCore.phrase);
    p.secrets.gate = Completer();
    final chosen = codeOf(p.session.chooseCandidate(0));
    await pumpEventQueue();
    p.session.cancelRestore();
    p.secrets.gate!.complete();
    expect(await chosen, 'not_authenticated');
    expect(p.words, FakeCore.phrase);
    expect(p.record, isNull);
  });

  test('nothing is adopted over a wallet, and the phone says why', () async {
    final p = Phone(withWallet: true);
    await p.session.boot();
    final record = p.record;
    expect(await codeOf(p.session.adoptPhrase(otherWords)), 'wallet_exists');
    expect(p.words, FakeCore.phrase);
    expect(p.record, record);
    final text = coreErrorText(AppLocalizationsEn(), 'wallet_exists');
    expect(text, contains('on this phone'));
    expect(text, isNot(contains('computer')));
  });

  group('over the phone\'s own store', () {
    Uint8List bytes(String s) => Uint8List.fromList(s.codeUnits);

    test('lost words are entered again', () async {
      final vault = FakeVault([])
        ..sealed = bytes(FakeCore.phrase)
        ..keyGone = true;
      final p = Phone(
        withWallet: true,
        store: VaultSecretStore(
          vault,
          FakeLegacy([]),
          (_) async {},
          () async => true,
        ),
      );
      await p.session.boot();
      expect(p.session.phraseLost, isTrue);
      await p.session.unlock('r');
      await p.session.reenterPhrase(FakeCore.phrase);
      expect(p.session.phraseLost, isFalse);
      expect(vault.keyGone, isFalse);
    });

    test('an old copy moves into the vault', () async {
      final log = <String>[];
      final vault = FakeVault(log);
      final legacy = FakeLegacy(log, bytes(FakeCore.phrase));
      final p = Phone(
        withWallet: true,
        store: VaultSecretStore(vault, legacy, (_) async {}, () async => true),
      );
      await p.session.boot();
      await p.session.unlock('r');
      expect(await p.session.revealPhrase('r'), FakeCore.phrase);
      expect(vault.sealed, bytes(FakeCore.phrase));
      expect(legacy.value, isNull);
    });

    test('words without a wallet record stand in nobody\'s way', () async {
      final vault = FakeVault([])..sealed = bytes(FakeCore.phrase);
      final legacy = FakeLegacy([], bytes(FakeCore.phrase));
      final p = Phone(
        store: VaultSecretStore(vault, legacy, (_) async {}, () async => true),
      );
      await p.session.boot();
      expect(p.session.stage, Stage.noWallet);
      await p.session.adoptPhrase(otherWords);
      expect(p.session.stage, Stage.ready);
      expect(vault.sealed, bytes(otherWords));
      expect(legacy.value, isNull);
    });
  });
}
