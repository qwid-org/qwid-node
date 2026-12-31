// Adopting a wallet when a part of it fails or comes too late, on a phone and
// on a desktop.
import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/storage/app_store.dart';
import 'package:qwidchain/storage/password_store.dart';
import 'package:qwidchain/wallet/session.dart';

import 'fakes.dart';
import 'password_store_test.dart' show FakeVault;
import 'screens/desktop_password_test.dart'
    show SlowApi, codeOf, fresh, otherWords, pending, twoWallets;

/// Fails to read the pending sends while [broken].
class _Store extends MemoryAppStore {
  bool broken = false;
  @override
  Future<String?> get(String key) async {
    if (broken && key.startsWith(keyPending)) throw const StoreUnreadable();
    return super.get(key);
  }
}

/// Answers for an account's keys wait while [keysGate] is set.
class _Api extends SlowApi {
  _Api(super.api);
  Completer<void>? keysGate;
  @override
  Future<KeyState?> keys(String address, List<String> keyIds) async {
    await keysGate?.future;
    return super.keys(address, keyIds);
  }
}

class _Rig {
  _Rig({required this.desktop, bool withWallet = false})
    : h = Harness(withWallet: withWallet) {
    store.values.addAll(h.store.values);
    vault.st = withWallet ? FileVaultState.sealed : FileVaultState.empty;
    api = _Api(h.api);
    s = Session(
      Services(
        core: h.core,
        secrets: desktop
            ? PasswordSecretStore(vault, (p) async {
                final typed = p.choose ? fresh : vault.password;
                return Uint8List.fromList(utf8.encode(typed));
              })
            : h.secrets,
        store: store,
        apiFor: (_) => api,
        defaultApi: 'https://api.example',
        desktop: desktop,
        now: () => h.now,
        random: h.services.random,
      ),
    );
  }
  final bool desktop;
  final Harness h;
  final store = _Store();
  final vault = FakeVault();
  late final _Api api;
  late final Session s;
}

void main() {
  for (final desktop in [false, true]) {
    group(desktop ? 'desktop' : 'phone', () {
      test('the pending sends cannot be read: no wallet, and the next try '
          'works', () async {
        final r = _Rig(desktop: desktop);
        final s = r.s;
        await s.boot();
        r.store.broken = true;
        expect(await codeOf(s.adoptPhrase(FakeCore.phrase)), 'internal');
        expect(s.wallet, isNull);
        expect(s.stage, Stage.noWallet);
        r.store.broken = false;
        // A desktop's words are sealed by now: it opens those.
        expect(s.foundVault, desktop ? FoundVault.sealed : FoundVault.none);
        desktop
            ? await s.openFoundVault('r')
            : await s.adoptPhrase(FakeCore.phrase);
        expect(s.stage, Stage.ready);
        expect(s.wallet!.address, 'ab' * 20);
        expect(s.tracker, isNotNull);
        expect(r.store.values[keyWallet], isNotNull);
      });

      test('ended while the server was asked: its words never reach the core, '
          "and another's wallet stays open", () async {
        final r = _Rig(desktop: desktop);
        final s = r.s;
        await s.boot();
        final slow = r.api.gate = Completer();
        final first = codeOf(s.adoptPhrase(FakeCore.phrase));
        await pumpEventQueue();
        r.api.gate = null;
        await s.adoptPhrase(otherWords);
        r.h.core.calls.clear();
        await r.h.core.openWallet(Uint8List(0)); // as a send does
        slow.complete();
        expect(await first, 'not_authenticated');
        expect(r.h.core.calls, ['open']);
        expect(r.h.core.open, isTrue);
      });

      test('ended between two of its wallets: it opens no other, and closes '
          'none that is not its own', () async {
        final r = _Rig(desktop: desktop);
        final s = r.s;
        await s.boot();
        twoWallets(r.h);
        final slow = r.api.keysGate = Completer();
        final first = codeOf(s.adoptPhrase(FakeCore.phrase));
        await pumpEventQueue();
        expect(r.h.core.calls, ['open']);
        r.api.keysGate = null;
        r.h.api.keysByAddress.clear();
        r.h.api.balanceByAddress.clear();
        r.h.api.net = netInfo();
        await s.adoptPhrase(otherWords);
        // Another act holds the core's wallet when the late answer comes.
        r.h.core.calls.clear();
        final hold = Completer<void>();
        r.h.core.onOpen = () => hold.future;
        final keys = codeOf(s.ensureKeys('r'));
        await pumpEventQueue();
        slow.complete();
        expect(await first, 'not_authenticated');
        expect(r.h.core.calls, ['open']);
        expect(r.h.core.open, isTrue);
        hold.complete();
        expect(await keys, '');
      });

      test('it closes the wallet it opened when it fails', () async {
        final r = _Rig(desktop: desktop);
        final s = r.s;
        await s.boot();
        twoWallets(r.h);
        r.h.api.keysByAddress['addr-ML-DSA-44-MAYO-2'] = null;
        expect(
          await codeOf(s.adoptPhrase(FakeCore.phrase)),
          'keys_unavailable',
        );
        expect(r.h.core.calls, ['open', 'close']);
      });

      test('removed on another network: the pending sends stay with the network '
          'they were made on', () async {
        final r = _Rig(desktop: desktop, withWallet: true);
        final s = r.s;
        final sends = '$keyPending.${'ab' * 20}';
        r.store.values[sends] = jsonEncode([pending().toJson()]);
        r.store.values[keyChainTag] = 'bb' * 32;
        await s.boot();
        expect(s.blockCode, 'other_network');
        await s.deleteWallet();
        expect(r.store.values[sends], isNull);
        expect(r.store.values['$sends.${'bb' * 32}'], isNotNull);
        expect(s.stage, Stage.noWallet);
      });
    });
  }
}
