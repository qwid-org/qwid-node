// Runs ON a phone or emulator (mobile/build/device-test.sh): the real Go
// core through the method channel, the real secure store, and the app's
// start-up against a QWID API given with --dart-define=QWID_API=...
// It reads from that API and submits nothing.
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:qwidchain/api/api_client.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/app.dart';
import 'package:qwidchain/core/qwid_core.dart';
import 'package:qwidchain/main.dart';
import 'package:qwidchain/storage/secret_store.dart';
import 'package:qwidchain/wallet/session.dart';

/// The test phrase of cmd/api/e2e/run.sh and, under the default schemes
/// (Falcon-padded-512, MAYO-2), the address the desktop core derives from it.
const phrase =
    'letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic bless';
const address = '38c23251f12afb91a6e56f4b2338fe5143a4c69d';

/// The same address as people write it (go run ./mobile/cmd/qwidcore address).
const addressText = 'qwd28rpry5039taerfh9da9jxw8729p6f35aqwfa7w';

Uint8List bytesOf(String s) => Uint8List.fromList(utf8.encode(s));

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  final core = ChannelQwidCore();

  testWidgets('the core passes its self-test on this device', (t) async {
    // Also proves this device's liboqs holds the whole protocol roster.
    await core.selfTest();
    expect(await core.wordsWithPrefix('zo'), ['zone', 'zoo']);
  });

  testWidgets('keys, address and signed transactions on this device', (t) async {
    expect(defaultApi, isNotEmpty, reason: 'run with --dart-define=QWID_API=<address>');
    final net = await ApiClient(Uri.parse(defaultApi), debug: kDebugMode).network();
    expect(net.primary.name, 'Falcon-padded-512');
    expect(net.secondary.name, 'MAYO-2');
    await core.setNetwork(net);

    await core.checkPhrase(bytesOf(phrase));
    await expectLater(core.checkPhrase(bytesOf(phrase.replaceFirst('bless', 'letter'))),
        throwsA(isA<CoreError>().having((e) => e.code, 'code', 'phrase_checksum')));
    expect(utf8.decode(await core.newPhrase()).split(' ').length, 24);

    final w = await core.openWallet(bytesOf(phrase));
    expect(w.address, address, reason: 'the phone derives the address the desktop core derives');

    final to = 'cd' * 20;
    final gp = net.defaultGasPrice;
    final tx = await core.buildTransfer(
        to: to, amount: 125000000, gasPrice: gp, height: net.nodeHeight, sendingTime: 1797145200, nonce: 7);
    expect(tx.hash, matches(RegExp(r'^[0-9a-f]{64}$')));
    expect(tx.fee, await core.transferFee(gp));
    expect(tx.bytes.length, greaterThan(600));
    expect(tx.height, net.nodeHeight);

    final o = await core.buildOpening(gasPrice: gp, height: net.nodeHeight, sendingTime: 1797145200, nonce: 8);
    expect(o.fee, Session.openingFeeFor(net, gp), reason: 'the fee the app quotes is the fee the core signs');

    // Address text: the device's core writes and reads what the desktop
    // core does - the app itself never computes it.
    expect(await core.addressText(address), addressText);
    expect(await core.parseAddress(addressText), address);
    expect(await core.parseAddress(addressText.toUpperCase()), address);
    expect(await core.parseAddress('0x$address'), address);
    final keyText = await core.keyIdText(w.primaryKeyId);
    expect(keyText, matches(RegExp(r'^qwdkey2[a-z0-9]{38}$')));
    Future<void> refused(String typed, String code) => expectLater(
        core.parseAddress(typed), throwsA(isA<CoreError>().having((e) => e.code, 'code', code)), reason: typed);
    await refused(address, 'address_bare_hex');
    await refused(keyText, 'address_key_id');
    await refused('${addressText.substring(0, 41)}${addressText.endsWith('q') ? 'p' : 'q'}', 'address_checksum');
    final toText = await core.addressText(to);
    expect(await core.validRecipient(toText, w.address), '');
    expect(await core.validRecipient('0x$to', w.address), '');
    expect(await core.validRecipient(to, w.address), 'address_bare_hex');
    expect(await core.validRecipient(addressText, w.address), 'recipient_self');
    expect(await core.parseAmount('1.25'), 125000000);

    await core.closeWallet();
    await expectLater(
        core.buildTransfer(to: to, amount: 1, gasPrice: gp, height: 1, sendingTime: 1, nonce: 1),
        throwsA(isA<CoreError>().having((e) => e.code, 'code', 'wallet_closed')));
  });

  testWidgets('staking transactions build on this device at the quoted fee; the validators list loads', (t) async {
    final api = ApiClient(Uri.parse(defaultApi), debug: kDebugMode);
    final net = await api.network();
    await core.setNetwork(net);
    await core.openWallet(bytesOf(phrase));
    final gp = net.defaultGasPrice;
    final hashes = <String>{};
    for (final kind in StakeKind.values) {
      final tx = await core.buildStakeOp(
          kind: kind, account: 1, amount: 100000000000, gasPrice: gp, height: net.nodeHeight, sendingTime: 1797145200, nonce: 9);
      expect(tx.hash, matches(RegExp(r'^[0-9a-f]{64}$')));
      expect(tx.fee, await core.transferFee(gp), reason: 'the fee the app quotes is the fee the core signs');
      hashes.add(tx.hash);
    }
    expect(hashes.length, 3, reason: 'three different transactions');
    await expectLater(
        core.buildStakeOp(kind: StakeKind.stake, account: 0, amount: 1, gasPrice: gp, height: 1, sendingTime: 1, nonce: 1),
        throwsA(isA<CoreError>().having((e) => e.code, 'code', 'stake_account_range')));
    await core.closeWallet();
    // Reads only: nothing is submitted.
    final list = await api.validators();
    expect(list.window, 1000);
    expect(list.validators, isNotEmpty);
    expect(list.validators.first.totalStaked, greaterThan(0));
    final st = await api.staking(address);
    expect(st.pacingBlocks, 36);
  });

  testWidgets('a new phrase comes back from the session as 24 words', (t) async {
    final session = Session(await deviceServices());
    final words = await session.newPhrase();
    expect(words.split(' ').length, 24);
  });

  testWidgets('the secure store keeps and deletes the phrase', (t) async {
    // The device's lock check is a system prompt: device-test.sh types the
    // emulator's PIN into it (see its "pin" loop).
    final store = deviceSecretStore();
    final vault = ChannelPhraseVault();
    await store.delete();
    expect(await store.hasPhrase(), false);
    expect(await vault.state(), VaultState.empty);
    await store.savePhrase(bytesOf(phrase), reason: 'device test: seal');
    expect(await store.hasPhrase(), true);
    expect(await store.phraseLost(), false);
    final info = await vault.keyInfo();
    expect(info['exists'], true);
    expect(info['authRequired'], true, reason: 'the key works only after the lock check');
    expect(info['invalidatedByEnrollment'], false);
    if (info['perUse'] == true) {
      expect(info['validitySeconds'], 0, reason: 'Android 11+: every use needs its own check');
    }
    expect(await store.readPhrase('device test: open'), bytesOf(phrase));
    await store.delete();
    expect(await store.hasPhrase(), false);
    expect((await vault.keyInfo())['exists'], false);

    // A phrase stored by the earlier app moves into the vault at first read.
    // Only Android ever shipped that earlier store (deviceSecretStore).
    if (defaultTargetPlatform != TargetPlatform.android) return;
    final old = StoredLegacyPhrase();
    await old.write(bytesOf(phrase));
    expect(await store.hasPhrase(), true);
    expect(await store.readPhrase('device test: move'), bytesOf(phrase));
    expect(await old.read(), isNull);
    expect(await vault.state(), VaultState.sealed);
    await store.delete();
  });

  testWidgets('the app starts, restores the wallet and shows its balance from the API', (t) async {
    final services = await deviceServices();
    await services.secrets.delete();
    expect(await services.secrets.deviceLockSet(), true, reason: 'set a screen lock on the device first');
    final session = Session(services);
    await t.pumpWidget(QwidChainApp(session));
    for (var i = 0; i < 100 && session.stage == Stage.starting; i++) {
      await t.pump(const Duration(milliseconds: 200));
    }
    if (session.stage == Stage.locked) await session.deleteWallet();
    await t.pumpAndSettle();
    expect(session.stage, Stage.noWallet, reason: 'blocked: ${session.blockCode}');
    await t.tap(find.byKey(const Key('restore')));
    await t.pumpAndSettle();
    await t.enterText(find.byKey(const Key('restore-field')), phrase);
    await t.tap(find.byKey(const Key('restore-action')));
    for (var i = 0; i < 100 && session.account == null; i++) {
      await t.pump(const Duration(milliseconds: 200));
    }
    expect(session.stage, Stage.ready);
    expect(session.wallet!.address, address);
    expect(session.account, isNotNull, reason: session.refreshError);
    expect(find.byKey(const Key('balance')), findsOneWidget);
    await session.deleteWallet();
    await t.pumpWidget(const SizedBox());
  });
}
