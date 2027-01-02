import 'dart:async';
import 'dart:typed_data';

import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/api/network_guard.dart';
import 'package:qwidchain/l10n/app_localizations_en.dart';
import 'package:qwidchain/l10n/error_texts.dart';
import 'package:qwidchain/storage/app_store.dart';
import 'package:qwidchain/wallet/pending_store.dart';
import 'package:qwidchain/wallet/send_planner.dart';
import 'package:qwidchain/wallet/session.dart';

import 'fakes.dart';

final to = 'cd' * 20;

/// [to] as a person types it.
final typed = fakeAddressText(to);

class _BrokenStore implements AppStore {
  @override
  Future<String?> get(String key) async => throw const StoreUnreadable();
  @override
  Future<void> set(String key, String? value) async =>
      throw const StoreUnreadable();
}

void main() {
  test('selfTestFailureBlocksBeforeAnyServerCall', () async {
    final h = Harness()..core.selfTestError = 'selftest_liboqs';
    await h.session.boot();
    expect(h.session.stage, Stage.blocked);
    expect(h.session.blockCode, 'selftest_liboqs');
    expect(h.session.api, isNull);
  });

  test('otherNetworkBlocks', () async {
    final h = Harness();
    h.store.values[keyChainTag] = 'ff' * 32;
    await h.session.boot();
    expect(h.session.stage, Stage.blocked);
    expect(h.session.blockCode, 'other_network');
  });

  test('unreachableServerBlocksWithItsReason', () async {
    // Without a wallet there is nothing to show offline: blocked.
    final h = Harness(withWallet: false)..api.fail = 'unreachable';
    await h.session.boot();
    expect(h.session.blockCode, 'unreachable');
    // With one the app opens it offline; another network still blocks.
    final w = Harness()..api.fail = 'unreachable';
    await w.session.boot();
    expect(w.session.stage, Stage.locked);
    final o = Harness()..api.fail = 'bad_answer';
    await o.session.boot();
    expect(o.session.blockCode, 'bad_answer');
  });

  test('a height the mainnet cannot have reached signs nothing and expires nothing', () async {
    final h = Harness()..api.net = netInfo(tag: mainnetTag, height: 360);
    h.now = DateTime.fromMillisecondsSinceEpoch((mainnetStart + 3600) * 1000);
    final s = await h.ready();
    final q = await s.quote(typed, '1');
    final sent = await s.send(q, 'r');
    expect(sent.unresolved, true);
    final built = h.core.calls.length;

    h.api.net = netInfo(tag: mainnetTag, height: 9000000);
    await s.refresh();
    expect(s.refreshError, 'height_ahead');
    expect(sent.unresolved, true, reason: 'it could be paid twice');
    await expectLater(
      s.send(q, 'r'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'height_ahead')),
    );
    expect(h.core.calls, hasLength(built));

    // At the start the wallet still opens, to show its address.
    await s.boot();
    expect(s.stage, Stage.locked);
    expect(s.net, isNull);
  });

  test('noServerAddressAsksForOne; http is refused', () async {
    final h = Harness();
    final s = Session(
      Services(
        core: h.core,
        secrets: h.secrets,
        store: h.store,
        apiFor: h.services.apiFor,
      ),
    );
    await s.boot();
    expect(s.stage, Stage.needsApi);
    await expectLater(
      s.setApiAddress('http://evil.example'),
      throwsA(
        isA<AppError>().having((e) => e.code, 'code', 'insecure_address'),
      ),
    );
    expect(h.store.values.containsKey(keyApiBase), false);
    await s.setApiAddress('https://api.example');
    expect(s.stage, Stage.locked);
  });

  test(
    'a stored wallet starts locked; a failed lock check keeps it locked',
    () async {
      final h = Harness();
      await h.session.boot();
      expect(h.session.stage, Stage.locked);
      h.secrets.allow = false;
      await expectLater(
        h.session.unlock('r'),
        throwsA(
          isA<AppError>().having((e) => e.code, 'code', 'not_authenticated'),
        ),
      );
      expect(h.session.stage, Stage.locked);
      h.secrets.allow = true;
      await h.session.unlock('r');
      expect(h.session.stage, Stage.ready);
      expect(h.session.account!.balance, 500000000);
    },
  );

  test('adoptPhrase stores the phrase, keeps no keys open', () async {
    final h = Harness(withWallet: false);
    await h.session.boot();
    expect(h.session.stage, Stage.noWallet);
    await expectLater(
      h.session.adoptPhrase('one two'),
      throwsA(
        isA<AppError>().having((e) => e.code, 'code', 'phrase_word_count'),
      ),
    );
    expect(h.secrets.stored, isNull);
    await h.session.adoptPhrase(
      '  ${FakeCore.phrase.toUpperCase().replaceAll(' ', '  ')} ',
    );
    expect(String.fromCharCodes(h.secrets.stored!), FakeCore.phrase);
    expect(h.session.stage, Stage.ready);
    expect(h.core.open, false);
    expect(h.session.wallet!.address, h.core.info.address);
  });

  test('a phone without a screen lock stores no phrase and says why', () async {
    final h = Harness(withWallet: false)..secrets.deviceLock = false;
    await h.session.boot();
    await expectLater(
      h.session.adoptPhrase(FakeCore.phrase),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'no_device_lock')),
    );
    expect(h.secrets.stored, isNull);
    expect(h.session.stage, Stage.noWallet);
    final h2 = Harness()..secrets.deviceLock = false;
    await h2.session.boot();
    await expectLater(
      h2.session.unlock('r'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'no_device_lock')),
    );
    expect(
      coreErrorText(AppLocalizationsEn(), 'no_device_lock'),
      contains('screen lock'),
    );
  });

  test('quote: a gas price the user sets is the price signed; empty is the default', () async {
    final h = Harness();
    final s = await h.ready();
    expect((await s.quote(typed, '1')).gasPrice, 10);
    expect((await s.quote(typed, '1', gasPriceText: ' ')).fee, 300000);
    final q = await s.quote(typed, '1', gasPriceText: '50');
    expect(q.gasPrice, 50);
    expect(q.fee, 1500000);
    expect(q.total, 100000000 + 1500000);
    await expectLater(
      s.quoteStakeOp(StakeKind.stake, 1, '1', gasPriceText: '0'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'gas_price_range')),
    );
    Future<void> bad(String text) => expectLater(
      s.quote(typed, '1', gasPriceText: text),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'gas_price_range')),
    );
    for (final t in ['0', '-5', '1.5', '1e3', 'abc', '100001', '0x10', '+5']) {
      await bad(t);
    }
  });

  group('stored identity', () {
    String record(Harness h) => h.store.values[keyWallet]!;
    final replaced = NetworkInfo(
      chainTag: 'aa' * 32,
      chainId: 23,
      nodeHeight: 100,
      indexedHeight: 100,
      defaultGasPrice: 10,
      maxGasPrice: 100000,
      primary: const SchemeInfo('ML-DSA-44', false, 1312),
      secondary: const SchemeInfo('MAYO-2', true, 4912),
      blockInterval: 10,
    );

    test(
      'a record from before scheme names learns them at the first send',
      () async {
        final h = Harness();
        final s = await h.ready();
        expect(s.wallet!.primaryScheme, isNull);
        await s.send(await s.quote(typed, '1'), 'r');
        expect(s.wallet!.primaryScheme, 'Falcon-padded-512');
        expect(s.wallet!.secondaryScheme, 'MAYO-2');
        expect(record(h), contains('"primaryScheme":"Falcon-padded-512"'));
        expect(h.core.identities.last, 'Falcon-padded-512/MAYO-2');
      },
    );

    test('after a scheme replacement the address stays, the schemes are found, nothing is signed yet', () async {
      final h = Harness()..api.net = replaced;
      final s = await h.ready();
      final q = await s.quote(typed, '1');
      await expectLater(
        s.send(q, 'r'),
        throwsA(
          isA<AppError>().having((e) => e.code, 'code', 'scheme_changed'),
        ),
      );
      expect(h.core.calls.where((c) => c.startsWith('transfer')), isEmpty);
      expect(s.wallet!.address, h.core.info.address);
      expect(s.wallet!.primaryScheme, 'Falcon-padded-512');
      expect(s.wallet!.currentIds('ML-DSA-44', 'MAYO-2'), [
        'kid-ML-DSA-44-p',
        's1',
      ]);
      expect(record(h), contains('ML-DSA-44/MAYO-2'));
      expect(s.needsKeyRefresh, false);
    });

    test('a phrase that gives the stored keys under no scheme is wallet_mismatch; the record stays', () async {
      final h = Harness()..api.net = replaced;
      h.core.foreign = true;
      final s = await h.ready();
      final before = record(h);
      await expectLater(
        s.send(await s.quote(typed, '1'), 'r'),
        throwsA(
          isA<AppError>().having((e) => e.code, 'code', 'wallet_mismatch'),
        ),
      );
      expect(record(h), before);
    });

    test('a named identity on a network that replaced a scheme asks for one phrase read', () async {
      final h = Harness();
      h.store.values[keyWallet] =
          '{"address":"${h.core.info.address}","primaryKeyId":"p1","secondaryKeyId":"s1","primaryScheme":"Falcon-padded-512","secondaryScheme":"MAYO-2"}';
      h.api.net = replaced;
      final s = await h.ready();
      expect(s.needsKeyRefresh, true);
      final prompts = h.secrets.prompts;
      await s.ensureKeys('r');
      expect(h.secrets.prompts, prompts + 1);
      expect(s.needsKeyRefresh, false);
      expect(s.wallet!.currentIds('ML-DSA-44', 'MAYO-2'), [
        'kid-ML-DSA-44-p',
        's1',
      ]);
      expect(h.core.open, false, reason: 'the keys are closed again');
      // The keys asked of the API are the identity's and the current ones.
      try {
        await s.quote(typed, '1');
      } catch (_) {}
      expect(h.api.keyIdsAsked.last, ['p1', 's1', 'kid-ML-DSA-44-p']);
    });
  });

  group('the phone destroyed the key that sealed the phrase', () {
    test('the wallet stays, sending says why, and the phrase entered again restores signing', () async {
      final h = Harness()..secrets.lost = true;
      final s = await h.ready();
      expect(s.phraseLost, true);
      expect(s.wallet!.address, h.core.info.address);
      await expectLater(
        s.quote(typed, '1').then((q) => s.send(q, 'r')),
        throwsA(isA<AppError>().having((e) => e.code, 'code', 'phrase_lost')),
      );
      await s.reenterPhrase(FakeCore.phrase, reason: 'protect');
      expect(s.phraseLost, false);
      expect(h.secrets.saveReasons, ['protect']);
      await s.send(await s.quote(typed, '1'), 'r');
      expect(h.core.calls.where((c) => c.startsWith('transfer')), hasLength(1));
    });

    test('another wallet\'s phrase is refused and nothing is stored', () async {
      final h = Harness()..secrets.lost = true;
      final s = await h.ready();
      h.core.foreign = true;
      await expectLater(
        s.reenterPhrase(FakeCore.phrase, reason: 'protect'),
        throwsA(
          isA<AppError>().having((e) => e.code, 'code', 'wallet_mismatch'),
        ),
      );
      expect(s.phraseLost, true);
      expect(h.secrets.saveReasons, isEmpty);
      await expectLater(
        s.reenterPhrase('one two', reason: 'protect'),
        throwsA(
          isA<AppError>().having((e) => e.code, 'code', 'phrase_word_count'),
        ),
      );
    });

    test(
      'a wallet record with no stored phrase at all asks for the phrase again',
      () async {
        final h = Harness()..secrets.stored = null;
        final s = await h.ready();
        expect(s.phraseLost, true);
      },
    );

    test(
      'found only when a send reads the phrase: the flag is raised then',
      () async {
        final h = Harness();
        final s = await h.ready();
        expect(s.phraseLost, false);
        final q = await s.quote(typed, '1');
        h.secrets.lost = true;
        await expectLater(
          s.send(q, 'r'),
          throwsA(isA<AppError>().having((e) => e.code, 'code', 'phrase_lost')),
        );
        expect(s.phraseLost, true);
      },
    );
  });

  group('key registration', () {
    const pausedOpened = KeyState(
      primaryKeys: ['p1'],
      secondaryKeys: [],
      hasCommitments: true,
      boundElsewhere: [],
      spareCommit: 's1',
    );
    Harness paused() =>
        Harness(keys: pausedOpened)..api.net = netInfo(primaryPaused: true);

    test('after a pause the spare is on offer; its registration is quoted, signed once and tracked', () async {
      final h = paused();
      final s = await h.ready();
      expect(s.keyOffer, isA<OfferSpare>());
      await expectLater(
        s.quote(typed, '1').then((q) => s.send(q, 'r')),
        throwsA(
          isA<AppError>().having((e) => e.code, 'code', 'key_not_registered'),
        ),
      );
      final q = await s.quoteRegistration();
      expect(q.fee, 5000000);
      expect(q.total, 5000000);
      expect(q.registration, isA<OfferSpare>());
      final rec = await s.send(q, 'r');
      expect(rec.kind, 'register_spare');
      expect(h.core.calls, contains('register_spare secondary @100'));
      expect(h.core.calls.where((c) => c.startsWith('transfer')), isEmpty);
      expect(
        s.keyOffer,
        isA<NoOffer>(),
        reason: 'none while one is unresolved',
      );
      await expectLater(
        s.quoteRegistration(),
        throwsA(
          isA<AppError>().having((e) => e.code, 'code', 'registration_pending'),
        ),
      );
      // Once the chain shows the key, the wallet sends with the secondary.
      h.api.keyState = const KeyState(
        primaryKeys: ['p1'],
        secondaryKeys: ['s1'],
        hasCommitments: true,
        boundElsewhere: [],
        spareCommit: 's1',
      );
      h.api.statuses['regspare1'] = tx(
        'regspare1',
        'confirmed',
        confirmations: 1,
      );
      await s.refresh();
      expect(s.keyOffer, isA<NoOffer>());
      await s.send(await s.quote(typed, '1'), 'r');
      expect(h.core.calls.where((c) => c.startsWith('transfer')), hasLength(1));
    });

    test('a registration the wallet cannot pay for is refused before the keys are touched', () async {
      final h = Harness(keys: pausedOpened, balance: 4999999)
        ..api.net = netInfo(primaryPaused: true);
      final s = await h.ready();
      await expectLater(
        s.quoteRegistration(),
        throwsA(isA<AppError>().having((e) => e.code, 'code', 'insufficient')),
      );
      expect(h.secrets.prompts, 1, reason: 'only the unlock');
    });

    test(
      'the key state changed between quote and send: nothing is signed',
      () async {
        final h = paused();
        final s = await h.ready();
        final q = await s.quoteRegistration();
        h.api.keyState = const KeyState(
          primaryKeys: ['p1'],
          secondaryKeys: ['s1'],
          hasCommitments: true,
          boundElsewhere: [],
          spareCommit: 's1',
        );
        await expectLater(
          s.send(q, 'r'),
          throwsA(
            isA<AppError>().having((e) => e.code, 'code', 'key_state_changed'),
          ),
        );
        expect(h.core.calls.where((c) => c.startsWith('register')), isEmpty);
      },
    );

    test('nothing on offer: quoteRegistration refuses', () async {
      final s = await Harness().ready();
      expect(s.keyOffer, isA<NoOffer>());
      await expectLater(
        s.quoteRegistration(),
        throwsA(
          isA<AppError>().having((e) => e.code, 'code', 'no_registration'),
        ),
      );
    });
  });

  test('quote: bad input is refused with the core code', () async {
    final s = await Harness().ready();
    Future<void> bad(String to, String amount, String code) => expectLater(
      s.quote(to, amount),
      throwsA(isA<AppError>().having((e) => e.code, 'code', code)),
    );
    await bad('xyz', '1', 'recipient_format');
    await bad('0x${'ab' * 20}', '1', 'recipient_self');
    await bad(typed, 'abc', 'amount_format');
    await bad(typed, '0', 'amount_range');
  });

  test(
    'send from an opened account: one lock check, one transfer, keys closed',
    () async {
      final h = Harness();
      final s = await h.ready();
      final prompts = h.secrets.prompts;
      final q = await s.quote(typed, '1.5');
      expect(q.plan, isA<Send>());
      expect(q.fee, 300000);
      expect(q.openingFee, 0);
      expect(q.total, 150300000);
      expect(h.core.calls, isEmpty, reason: 'a quote opens no keys');
      final rec = await s.send(q, 'r');
      expect(h.secrets.prompts, prompts + 1);
      expect(h.core.calls, ['open', 'transfer $to 150000000 @100', 'close']);
      expect(h.api.posted.length, 1);
      expect(rec.state, SendState.pending);
      expect(s.available, 500000000 - 150300000);
    },
  );

  test('a failed lock check signs nothing', () async {
    final h = Harness();
    final s = await h.ready();
    final q = await s.quote(typed, '1');
    h.secrets.allow = false;
    await expectLater(
      s.send(q, 'r'),
      throwsA(
        isA<AppError>().having((e) => e.code, 'code', 'not_authenticated'),
      ),
    );
    expect(h.core.calls, isEmpty);
    expect(h.api.posted, isEmpty);
  });

  test('keys of another address sign nothing', () async {
    final h = Harness();
    final s = await h.ready();
    final q = await s.quote(typed, '1');
    h.core.info = WalletInfo(
      address: 'ee' * 20,
      primaryKeyId: 'x',
      secondaryKeyId: 'y',
    );
    await expectLater(
      s.send(q, 'r'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'wallet_mismatch')),
    );
    expect(h.api.posted, isEmpty);
    expect(h.core.open, false);
  });

  test('the same payment cannot be signed twice while unresolved', () async {
    final h = Harness();
    final s = await h.ready();
    h.api.submits = [const Unknown()];
    final q = await s.quote(typed, '1');
    await s.send(q, 'r');
    final again = await s.quote(typed, '1');
    expect((again.plan as CannotSend).reason, 'unresolved_same');
    expect(again.canSend, false);
    await expectLater(s.send(again, 'r'), throwsA(isA<AppError>()));
    expect(h.api.posted.length, 1);
    expect((await s.quote(typed, '2')).canSend, true);
  });

  test('two sends at once sign one transfer', () async {
    final h = Harness();
    final s = await h.ready();
    final q = await s.quote(typed, '1');
    final results = await Future.wait([
      s.send(q, 'r').then<Object>((v) => v, onError: (Object e) => e),
      s.send(q, 'r').then<Object>((v) => v, onError: (Object e) => e),
    ]);
    expect(h.core.calls.where((c) => c.startsWith('transfer')).length, 1);
    expect(h.api.posted.length, 1);
    expect(results.whereType<AppError>().single.code, 'send_in_progress');
  });

  test('a second send during the activation wait is refused', () {
    fakeAsync((a) {
      final h = Harness(keys: unopened);
      late Session s;
      h.ready().then((v) => s = v);
      a.flushMicrotasks();
      late Quote q;
      s.quote(typed, '1').then((v) => q = v);
      a.flushMicrotasks();
      PendingSend? first;
      s.send(q, 'r').then((v) => first = v);
      a.flushMicrotasks();
      h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
      h.api.keyState = opened;
      Object? err;
      late Quote q2;
      s.quote(typed, '1').then((v) => q2 = v);
      a.flushMicrotasks();
      s.send(q2, 'r').catchError((Object e) {
        err = e;
        return first ??
            PendingSend(
              hash: '',
              bytes: Uint8List(0),
              height: 0,
              amount: 0,
              fee: 0,
              to: '',
              isOpening: false,
              createdAt: h.now,
            );
      });
      a.elapse(const Duration(seconds: 6));
      expect((err as AppError).code, 'send_in_progress');
      expect(h.core.calls.where((c) => c.startsWith('transfer')).length, 1);
      expect(first!.hash, 'tx1');
    });
  });

  test(
    'a new server address is stored only if it serves the wallet network',
    () async {
      final h = Harness();
      final s = await h.ready();
      h.api.net = netInfo(tag: 'bb');
      await expectLater(
        s.setApiAddress('https://other.example'),
        throwsA(isA<AppError>().having((e) => e.code, 'code', 'other_network')),
      );
      expect(h.store.values.containsKey(keyApiBase), false);
      expect(s.stage, Stage.ready);
      h.api.net = netInfo();
      h.api.fail = 'unreachable';
      await expectLater(
        s.setApiAddress('https://other.example'),
        throwsA(isA<AppError>().having((e) => e.code, 'code', 'unreachable')),
      );
      expect(h.store.values.containsKey(keyApiBase), false);
      h.api.fail = null;
      await s.setApiAddress('https://other.example');
      expect(h.store.values[keyApiBase], 'https://other.example');
    },
  );

  test(
    'the address screen can take a restarted network behind the lock check',
    () async {
      final h = Harness();
      final s = await h.ready();
      h.api.net = netInfo(tag: 'bb');
      h.secrets.allow = false;
      await expectLater(
        s.setApiAddress('https://new.example', newNetwork: 'r'),
        throwsA(isA<AppError>()),
      );
      expect(h.store.values[keyChainTag], 'aa' * 32);
      expect(h.store.values.containsKey(keyApiBase), false);
      h.secrets.allow = true;
      await s.setApiAddress('https://new.example', newNetwork: 'r');
      expect(h.store.values[keyChainTag], 'bb' * 32);
      expect(h.store.values[keyApiBase], 'https://new.example');
      expect(s.stage, Stage.locked);
      expect(h.secrets.stored, isNotNull);
    },
  );

  test('after a network restart the wallet can be moved to the new network behind the lock check', () async {
    final h = Harness();
    final s = await h.ready();
    h.api.net = netInfo(tag: 'bb');
    await s.refresh();
    expect(s.stage, Stage.blocked);
    h.secrets.allow = false;
    await expectLater(s.acceptNewNetwork('r'), throwsA(isA<AppError>()));
    expect(h.store.values[keyChainTag], 'aa' * 32);
    h.secrets.allow = true;
    await s.acceptNewNetwork('r');
    expect(h.store.values[keyChainTag], 'bb' * 32);
    expect(s.stage, Stage.locked);
    expect(h.secrets.stored, isNotNull);
  });

  test(
    'an unreadable settings file blocks instead of starting empty',
    () async {
      final h = Harness();
      final s = Session(
        Services(
          core: h.core,
          secrets: h.secrets,
          store: _BrokenStore(),
          apiFor: h.services.apiFor,
          defaultApi: 'https://api.example',
        ),
      );
      await s.boot();
      expect(s.stage, Stage.blocked);
      expect(s.blockCode, 'store_unreadable');
    },
  );

  test('a refusal is reported with the API reason', () async {
    final h = Harness();
    final s = await h.ready();
    h.api.submits = [const Refused('pool_full')];
    final q = await s.quote(typed, '1');
    await expectLater(
      s.send(q, 'r'),
      throwsA(
        isA<AppError>()
            .having((e) => e.code, 'code', 'pool_full')
            .having((e) => e.refusal, 'refusal', true),
      ),
    );
    expect(s.available, 500000000);
  });

  test('nothing is signed at a height too far ahead; choosing the server again takes it', () async {
    final h = Harness();
    final s = await h.ready();
    await s.quote(typed, '1');
    h.api.net = netInfo(height: 5100);
    final q = await s.quote(typed, '1');
    await expectLater(
      s.send(q, 'r'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'height_ahead')),
    );
    expect(h.core.calls, isEmpty, reason: 'the keys are not touched');
    expect(h.api.posted, isEmpty);
    await s.setApiAddress('https://api.example');
    await s.unlock('r');
    await s.send(await s.quote(typed, '1'), 'r');
    expect(h.api.posted.length, 1);
  });

  test('a false height does not end the warning about a refused payment', () async {
    final h = Harness()..api.submits = [const Refused('refused')];
    final s = await h.ready();
    final q = await s.quote(typed, '1');
    await expectLater(s.send(q, 'r'), throwsA(isA<AppError>()));
    expect(s.earlierOf(q), hasLength(1));
    h.api.net = netInfo(height: 50000);
    await s.refresh();
    expect(s.earlierOf(q), hasLength(1));
    h.api.net = netInfo(height: 100);
    await expectLater(
      s.send(q, 'r'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'repeat_unconfirmed')),
    );
    expect(h.api.posted.length, 1);
  });

  test('unopened: the opening first; the transfer only once the key shows in force', () {
    fakeAsync((a) {
      final h = Harness(keys: unopened);
      late Session s;
      h.ready().then((v) => s = v);
      a.flushMicrotasks();
      late Quote q;
      s.quote(typed, '1').then((v) => q = v);
      a.flushMicrotasks();
      expect(q.plan, isA<OpenThenSend>());
      expect(q.openingFee, 1258000);
      expect(q.total, 100000000 + 300000 + 1258000);

      final steps = <SendStep>[];
      PendingSend? rec;
      s.send(q, 'r', onStep: steps.add).then((v) => rec = v);
      a.flushMicrotasks();
      expect(h.core.calls, ['open', 'opening @100']);
      expect(h.api.posted.length, 1);
      h.api.statuses['open1'] = tx('open1', 'pending');
      a.elapse(const Duration(seconds: 11));
      expect(
        h.core.calls.where((c) => c.startsWith('transfer')),
        isEmpty,
        reason: 'the key is not in force yet',
      );
      expect(h.core.open, true);

      h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
      h.api.keyState = opened;
      h.api.net = netInfo(height: 103);
      h.api.acct = AccountInfo(
        address: h.core.info.address,
        balance: 500000000 - 1258000,
        height: 103,
        hasPolicy: false,
      );
      a.elapse(const Duration(seconds: 5));
      expect(h.core.calls, [
        'open',
        'opening @100',
        'transfer $to 100000000 @103',
        'close',
      ]);
      expect(rec!.hash, 'tx1');
      expect(steps, [
        SendStep.activating,
        SendStep.waitingActivation,
        SendStep.sending,
      ]);
      expect(h.api.posted.length, 2);
      expect(
        h.secrets.prompts,
        2,
        reason: 'unlock + one check for both transactions',
      );
    });
  });

  test('a contract call after an activation is not signed at a height that jumped ahead', () {
    fakeAsync((a) {
      final h = Harness(keys: unopened);
      late Session s;
      h.ready().then((v) => s = v);
      a.flushMicrotasks();
      late Quote q;
      s.quoteContract(contract: typed, function: 'f()').then((v) => q = v);
      a.flushMicrotasks();
      Object? err;
      s.send(q, 'r').then<void>((_) {}, onError: (Object e) { err = e; });
      a.flushMicrotasks();
      h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
      h.api.keyState = opened;
      h.api.net = netInfo(height: 50000);
      a.elapse(const Duration(seconds: 15));
      expect(err, isA<AppError>().having((e) => e.code, 'code', 'height_ahead'));
      expect(h.core.calls.where((c) => c.contains('gas')), isEmpty);
      expect(h.api.posted.length, 1, reason: 'the activation alone');
    });
  });

  test('unopened: an activation that does not show in time sends no transfer and closes the keys', () {
    fakeAsync((a) {
      final h = Harness(keys: unopened);
      late Session s;
      h.ready().then((v) => s = v);
      a.flushMicrotasks();
      late Quote q;
      s.quote(typed, '1').then((v) => q = v);
      a.flushMicrotasks();
      Object? err;
      s.send(q, 'r').catchError((Object e) {
        err = e;
        return PendingSend(
          hash: '',
          bytes: Uint8List(0),
          height: 0,
          amount: 0,
          fee: 0,
          to: '',
          isOpening: false,
          createdAt: h.now,
        );
      });
      for (var i = 0; i < 8; i++) {
        h.now = h.now.add(const Duration(seconds: 5));
        a.elapse(const Duration(seconds: 5));
      }
      expect((err as AppError).code, 'opening_pending');
      expect(h.core.calls.where((c) => c.startsWith('transfer')), isEmpty);
      expect(h.core.open, false);
      // No second opening is planned while the first is on its way.
      late Quote again;
      s.quote(typed, '1').then((v) => again = v);
      a.flushMicrotasks();
      expect((again.plan as TryAgain).reason, 'opening_pending');
    });
  });

  test('unopened: a refused opening stops there', () async {
    final h = Harness(keys: unopened);
    final s = await h.ready();
    h.api.submits = [const Refused('insufficient_funds')];
    final q = await s.quote(typed, '1');
    await expectLater(
      s.send(q, 'r'),
      throwsA(
        isA<AppError>().having((e) => e.code, 'code', 'insufficient_funds'),
      ),
    );
    expect(h.core.calls, ['open', 'opening @100', 'close']);
  });

  group('the activation of a wallet', () {
    Future<Quote> quoted(Harness h) async {
      await h.session.boot();
      if (h.session.stage == Stage.locked) await h.session.unlock('r');
      return h.session.quote(typed, '1');
    }

    Future<void> sends(Harness h, Quote q, String opening) async {
      h.api.submits = [const Refused('insufficient_funds')];
      await expectLater(h.session.send(q, 'r'), throwsA(isA<AppError>()));
      expect(h.core.calls.where((c) => c.startsWith('opening')), [opening]);
    }

    test('made in this app: with its recovery commitment, also after a restart', () async {
      final h = Harness(withWallet: false, keys: unopened);
      await h.session.boot();
      await h.session.adoptPhrase(FakeCore.phrase, created: true);
      expect((await h.session.quote(typed, '1')).recovery, true);
      final again = Session(h.services);
      await again.boot();
      await again.unlock('r');
      final q = await again.quote(typed, '1');
      expect([q.recovery, q.openingFee], [true, 1258000]);
      h.api.submits = [const Refused('insufficient_funds')];
      await expectLater(again.send(q, 'r'), throwsA(isA<AppError>()));
      expect(h.core.calls, contains('opening @100'));
    });

    test('restored: without one, 2,000 gas less', () async {
      final h = Harness(withWallet: false, keys: unopened);
      await h.session.boot();
      await h.session.adoptPhrase(FakeCore.phrase);
      final q = await h.session.quote(typed, '1');
      expect([q.recovery, q.openingFee], [false, 1238000]);
      await sends(h, q, 'opening without recovery @100');
    });

    test('a record that does not say counts as restored', () async {
      final h = Harness(created: false, keys: unopened);
      final q = await quoted(h);
      expect([q.recovery, q.openingFee], [false, 1238000]);
      await sends(h, q, 'opening without recovery @100');
    });

    test('made here, deleted and restored: without one', () async {
      final h = Harness(keys: unopened);
      expect((await quoted(h)).recovery, true);
      await h.session.deleteWallet();
      await h.session.adoptPhrase(FakeCore.phrase);
      expect((await h.session.quote(typed, '1')).recovery, false);
    });

    final wasOpen = throwsA(isA<AppError>().having((e) => e.code, 'code', 'was_open'));

    test('once seen open, no activation again, whatever the server says', () async {
      for (final created in [true, false]) {
        final h = Harness(created: created);
        await quoted(h);
        h.api.keyState = unopened;
        await expectLater(h.session.quote(typed, '1'), wasOpen);
        final again = Session(h.services);
        await again.boot();
        await again.unlock('r');
        await expectLater(again.quote(typed, '1'), wasOpen);
        // The way out when the server was wrong before.
        await again.deleteWallet();
        await again.adoptPhrase(FakeCore.phrase);
        expect((await again.quote(typed, '1')).recovery, false);
      }
      expect(coreErrorText(AppLocalizationsEn(), 'was_open'), contains('Nothing was signed'));
    });

    test('its own activation on its way or undone by a fork: waited for', () async {
      final h = Harness(keys: unopened);
      await quoted(h);
      final t = h.session.tracker!;
      await t.start(bytes: Uint8List.fromList([1]), hash: 'open1', height: 100, amount: 0, fee: 1, to: 'c', isOpening: true);
      for (final state in ['pending', 'confirmed']) {
        h.api.statuses['open1'] = tx('open1', state);
        h.api.keyState = opened;
        await h.session.refresh();
        h.api.keyState = unopened;
        final q = await h.session.quote(typed, '1');
        expect((q.plan as TryAgain).reason, 'opening_pending', reason: state);
      }
      h.api.statuses['open1'] = tx('open1', 'confirmed', isFinal: true);
      await h.session.refresh();
      await expectLater(h.session.quote(typed, '1'), wasOpen);
    });

    test('its own activation in a block, the account said to be unopened: no second one', () async {
      final h = Harness(keys: unopened);
      await quoted(h);
      await h.session.tracker!.start(bytes: Uint8List.fromList([1]), hash: 'open1', height: 100, amount: 0, fee: 1, to: 'c', isOpening: true);
      h.api.statuses['open1'] = tx('open1', 'confirmed');
      await h.session.refresh();
      final q = await h.session.quote(typed, '1');
      expect((q.plan as TryAgain).reason, 'opening_pending');
      h.api.keyState = opened;
      expect((await h.session.quote(typed, '1')).canSend, true);
    });

    test('its own activation final, the account never said to be open: no second one', () async {
      final h = Harness(keys: unopened);
      await quoted(h);
      await h.session.tracker!.start(bytes: Uint8List.fromList([1]), hash: 'open1', height: 100, amount: 0, fee: 1, to: 'c', isOpening: true);
      h.api.statuses['open1'] = tx('open1', 'confirmed', isFinal: true);
      await h.session.refresh();
      await expectLater(h.session.quote(typed, '1'), wasOpen);
      // The way out when the server lied, with the record still there.
      await h.session.deleteWallet();
      await h.session.adoptPhrase(FakeCore.phrase);
      await h.session.refresh();
      expect((await h.session.quote(typed, '1')).openingFee, greaterThan(0));
    });

    test('its own activation final, the app stopped before it was marked: no second one', () async {
      final h = Harness(keys: unopened);
      await quoted(h);
      await h.session.tracker!.start(bytes: Uint8List.fromList([1]), hash: 'open1', height: 100, amount: 0, fee: 1, to: 'c', isOpening: true);
      h.api.statuses['open1'] = tx('open1', 'confirmed', isFinal: true);
      await h.session.tracker!.tick(h.api.net.nodeHeight);
      final again = Session(h.services);
      await again.boot();
      await again.unlock('r');
      await expectLater(again.quote(typed, '1'), wasOpen);
    });

    test('a deleted wallet\'s late answer leaves the next wallet its recovery commitment', () async {
      final h = Harness(keys: unopened);
      await quoted(h);
      await h.session.tracker!.start(bytes: Uint8List.fromList([1]), hash: 'open1', height: 100, amount: 0, fee: 1, to: 'c', isOpening: true);
      h.api.statuses['open1'] = tx('open1', 'confirmed', isFinal: true);
      final slow = Completer<void>();
      h.api.statusWait = slow.future;
      final round = h.session.refresh();
      await pumpEventQueue();
      await h.session.deleteWallet();
      h.core.info = WalletInfo(address: 'ee' * 20, primaryKeyId: 'p2', secondaryKeyId: 's2');
      await h.session.adoptPhrase(FakeCore.phrase, created: true);
      slow.complete();
      await round;
      expect((await h.session.quote(typed, '1')).recovery, true);
    });

    test('an old activation is sent again only when it is the one shown, and never to an open account', () async {
      final h = Harness(keys: unopened);
      h.api.submits = [const Refused('pool_full')];
      final q = await quoted(h);
      await h.session.send(q, 'r').then((_) {}, onError: (_) {});
      final p = h.session.earlierOf(q).firstWhere((p) => p.isOpening);
      expect(Session.canResend(p, q), true);
      final other = PendingSend.fromJson({...p.toJson(), 'fee': p.fee + 20000});
      expect(Session.canResend(other, q), false);
      final commits = PendingSend.fromJson({...p.toJson(), 'recovery': !p.recovery!});
      expect(Session.canResend(commits, q), false, reason: 'the server chose a fee that hides it');
      h.api.keyState = opened;
      await h.session.refresh();
      final posted = h.api.posted.length;
      await expectLater(h.session.resend(p), wasOpen);
      expect(h.api.posted, hasLength(posted));
    });

    test('nor after another network and back', () async {
      final h = Harness();
      await quoted(h);
      for (final tag in ['bb' * 32, 'aa' * 32]) {
        h.api.net = netInfo(tag: tag);
        await h.session.refresh();
        await h.session.acceptNewNetwork('r');
        await h.session.unlock('r');
        if (tag == 'bb' * 32) await h.session.quote(typed, '1'); // open there too
      }
      h.api.keyState = unopened;
      await expectLater(h.session.quote(typed, '1'), wasOpen);
    });

    test('a final activation kept by an earlier version: no word on the account of a new network', () async {
      for (final bound in [true, false]) {
        final h = Harness(keys: unopened);
        final s = await h.ready();
        await s.tracker!.start(bytes: Uint8List.fromList([1]), hash: 'open1', height: 100, amount: 0, fee: 1, to: 'c', isOpening: true);
        h.api.statuses['open1'] = tx('open1', 'confirmed', isFinal: true);
        await s.tracker!.tick(100);
        final key = '$keyPending.${s.wallet!.address}';
        h.store.values[key] = h.store.values.remove('$key.${'aa' * 32}')!;
        final up = Session(h.services); // the upgraded app
        if (bound) {
          await up.boot();
          await up.unlock('r');
        }
        h.api.statuses.clear();
        h.api.net = netInfo(tag: 'bb' * 32);
        bound ? await up.refresh() : await up.boot();
        await up.acceptNewNetwork('r');
        await up.unlock('r');
        await up.refresh();
        expect((await up.quote(typed, '1')).openingFee, greaterThan(0), reason: 'bound $bound');
      }
    });

    test('its own activation final, the first round after a stop still waiting: no second one', () async {
      final h = Harness(keys: unopened);
      final s = await h.ready();
      await s.tracker!.start(bytes: Uint8List.fromList([1]), hash: 'open1', height: 100, amount: 0, fee: 1, to: 'c', isOpening: true);
      h.api.statuses['open1'] = tx('open1', 'confirmed', isFinal: true);
      await s.tracker!.tick(100);
      await s.tracker!.start(bytes: Uint8List.fromList([9]), hash: 'other', height: 100, amount: 1, fee: 1, to: 'zz', isOpening: false);
      final again = Session(h.services);
      await again.boot();
      final slow = Completer<void>();
      h.api.statusWait = slow.future;
      final unlocked = again.unlock('r');
      await pumpEventQueue();
      await expectLater(again.quote(typed, '1'), wasOpen);
      slow.complete();
      await unlocked;
    });

    test('a network started anew: activated again', () async {
      final h = Harness();
      await quoted(h);
      h.api
        ..keyState = unopened
        ..net = netInfo(tag: 'bb' * 32);
      await h.store.set(keyChainTag, null);
      final again = Session(h.services);
      await again.boot();
      await again.unlock('r');
      expect((await again.quote(typed, '1')).openingFee, 1238000);
    });

    test('seen open between the review and the send: that activation is not signed', () async {
      final h = Harness(keys: unopened);
      final q = await quoted(h);
      h.api.keyState = opened;
      await h.session.refresh();
      h.api.keyState = unopened;
      await expectLater(h.session.send(q, 'r'), wasOpen);
      expect(h.api.posted, isEmpty);
    });

    test('seen open while the lock is asked: that activation is not signed', () async {
      final h = Harness(keys: unopened);
      final q = await quoted(h);
      h.secrets.onRead = () async {
        h.api.keyState = opened;
        await h.session.refresh();
      };
      await expectLater(h.session.send(q, 'r'), wasOpen);
      expect(h.core.calls.where((c) => c.startsWith('opening')), isEmpty);
      expect(h.api.posted, isEmpty);
    });
  });

  group('the schemes of a wallet made or restored', () {
    NetworkInfo net(String tag, {String primary = 'ML-DSA-44', String secondary = 'MAYO-2'}) => NetworkInfo(
      chainTag: tag,
      chainId: 1,
      nodeHeight: 100,
      indexedHeight: 100,
      defaultGasPrice: 10,
      maxGasPrice: 100000,
      primary: SchemeInfo(primary, false, 1312),
      secondary: SchemeInfo(secondary, true, 4912),
      blockInterval: 10,
    );

    for (final (name, n) in [
      ('primary', net(mainnetTag)),
      ('secondary', net(mainnetTag, primary: 'Falcon-padded-512', secondary: 'MAYO-3')),
    ]) {
      test('mainnet, another $name: refused before a key is derived', () async {
        final h = Harness(withWallet: false)..now = DateTime.utc(2026, 12, 25)..api.net = n;
        await h.session.boot();
        for (final created in [true, false]) {
          await expectLater(
            h.session.adoptPhrase(FakeCore.phrase, created: created),
            throwsA(isA<AppError>().having((e) => e.code, 'code', 'schemes_unknown')),
          );
        }
        expect(h.secrets.stored, isNull);
        expect(h.session.wallet, isNull);
        expect(h.core.calls, isNot(contains('open')));
        expect(coreErrorText(AppLocalizationsEn(), 'schemes_unknown'), contains('Update the app'));
      });
    }

    test('mainnet, the default schemes: made', () async {
      final h = Harness(withWallet: false)..now = DateTime.utc(2026, 12, 25)..api.net = netInfo(tag: mainnetTag);
      await h.session.boot();
      await h.session.adoptPhrase(FakeCore.phrase, created: true);
      expect(h.session.wallet!.address, h.core.info.address);
    });

    test('another network named by the server: refused all the same', () async {
      final h = Harness(withWallet: false, otherSchemes: false)..api.net = net('aa' * 32);
      await h.session.boot();
      await expectLater(
        h.session.adoptPhrase(FakeCore.phrase, created: true),
        throwsA(isA<AppError>().having((e) => e.code, 'code', 'schemes_unknown')),
      );
      expect(h.core.calls, isNot(contains('open')));
    });

    test('a build for test networks: their own schemes', () async {
      final h = Harness(withWallet: false)..api.net = net('aa' * 32);
      h.api.keysByAddress['addr-ML-DSA-44-MAYO-2'] = unopened;
      h.api.keysByAddress[h.core.info.address] = unopened;
      h.api.balanceByAddress['addr-ML-DSA-44-MAYO-2'] = 0;
      h.api.balanceByAddress[h.core.info.address] = 0;
      await h.session.boot();
      await h.session.adoptPhrase(FakeCore.phrase);
      expect(h.session.wallet!.primaryScheme, 'ML-DSA-44');
    });

    test('mainnet, a wallet already here stays usable', () async {
      final h = Harness()..now = DateTime.utc(2026, 12, 25)..api.net = net(mainnetTag);
      await h.ready();
      expect(h.session.stage, Stage.ready);
      expect(h.session.wallet!.address, h.core.info.address);
    });
  });

  test(
    'an opening whose real fee differs from the quote is not posted',
    () async {
      final h = Harness(keys: unopened);
      final s = await h.ready();
      final q = await s.quote(typed, '1');
      h.core.openingFee_ += 1;
      await expectLater(
        s.send(q, 'r'),
        throwsA(isA<AppError>().having((e) => e.code, 'code', 'fee_changed')),
      );
      expect(h.api.posted, isEmpty);
    },
  );

  test('the server moving to another network mid-run blocks the app', () async {
    final h = Harness();
    final s = await h.ready();
    final q = await s.quote(typed, '1');
    h.api.net = netInfo(tag: 'bb');
    await expectLater(
      s.send(q, 'r'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'other_network')),
    );
    expect(s.stage, Stage.blocked);
    expect(h.core.calls, isEmpty);
    expect(h.api.posted, isEmpty);
  });

  test('deleteWallet removes phrase and wallet; a restored wallet still knows its unresolved sends', () async {
    final h = Harness();
    final s = await h.ready();
    h.api.submits = [const Unknown()];
    await s.send(await s.quote(typed, '1'), 'r');
    await s.deleteWallet();
    expect(h.secrets.stored, isNull);
    expect(h.store.values.containsKey(keyWallet), false);
    expect(s.stage, Stage.noWallet);
    expect(s.tracker, isNull);
    await s.adoptPhrase(FakeCore.phrase);
    expect(
      ((await s.quote(typed, '1')).plan as CannotSend).reason,
      'unresolved_same',
    );
  });

  group('staking', () {
    StakePosition pos({int nextChangeAt = 0}) => StakePosition(
      id: 4,
      staked: 300000000000,
      withdrawable: 4140000,
      locked: 0,
      lastStakeHeight: 0,
      nextChangeAt: nextChangeAt,
      operational: false,
    );

    test('a stake: quoted, signed once with the core, tracked with its kind and account', () async {
      final h = Harness(balance: 250000000000);
      final s = await h.ready();
      final q = await s.quoteStakeOp(StakeKind.stake, 4, '1000');
      expect(
        [q.kind, q.account, q.amount, q.fee, q.total],
        [StakeKind.stake, 4, 100000000000, 300000, 100000300000],
      );
      expect(q.to, '0004${'0' * 36}');
      final rec = await s.sendStakeOp(q, 'r');
      expect(h.core.calls.where((c) => c.startsWith('stake')), [
        'stake 4 100000000000 @${h.api.net.nodeHeight}',
      ]);
      expect(
        [rec.kind, rec.account, rec.amount, rec.to],
        ['stake', 4, 100000000000, '0004${'0' * 36}'],
      );
      expect(h.core.open, false);
      expect(h.secrets.prompts, 2); // unlock, then this send
      // A second operation on the stake is not signed while this one is unresolved.
      await expectLater(
        s
            .quoteStakeOp(StakeKind.unstake, 4, '1000')
            .then((q) => (q.plan as CannotSend).reason),
        completion('stake_pending'),
      );
    });

    test('an unstake with nothing liquid: total is the fee, the pending release is not counted as balance', () async {
      final h = Harness(balance: 0);
      h.api.stakingInfo = StakingInfo(
        height: 100,
        pacingBlocks: 36,
        minStake: 100000000000,
        positions: [pos()],
      );
      final s = await h.ready();
      final q = await s.quoteStakeOp(StakeKind.unstake, 4, '3000');
      expect(q.canSend, true);
      expect(q.total, 300000);
      final rec = await s.sendStakeOp(q, 'r');
      expect(rec.amount, -300000000000);
      expect(
        h.core.calls,
        contains('unstake 4 300000000000 @${h.api.net.nodeHeight}'),
      );
      h.api.acct = AccountInfo(
        address: h.core.info.address,
        balance: 1000000,
        height: 100,
        hasPolicy: false,
      );
      await s.refresh();
      expect(
        s.available,
        1000000,
        reason: 'a pending release adds nothing and takes nothing',
      );
    });

    test('a pending stake is taken off the available balance', () async {
      final h = Harness(balance: 250000000000);
      final s = await h.ready();
      await s.sendStakeOp(
        await s.quoteStakeOp(StakeKind.stake, 4, '1000'),
        'r',
      );
      expect(s.available, 250000000000 - 100000000000 - 300000);
    });

    test('a withdrawal above the rewards and a paced unstake are refused with their codes', () async {
      final h = Harness();
      h.api.stakingInfo = StakingInfo(
        height: 100,
        pacingBlocks: 36,
        minStake: 100000000000,
        positions: [pos(nextChangeAt: 9999)],
      );
      final s = await h.ready();
      expect(
        ((await s.quoteStakeOp(StakeKind.withdraw, 4, '1')).plan as CannotSend)
            .reason,
        'withdraw_too_much',
      );
      expect(
        ((await s.quoteStakeOp(StakeKind.unstake, 4, '3000')).plan
                as CannotSend)
            .reason,
        'stake_paced',
      );
      expect(
        (await s.quoteStakeOp(StakeKind.withdraw, 4, '0.0414')).canSend,
        true,
      );
      await expectLater(
        s.quoteStakeOp(StakeKind.stake, 0, '1000'),
        throwsA(
          isA<AppError>().having((e) => e.code, 'code', 'stake_account_range'),
        ),
      );
    });

    test('the node refusing a staking operation surfaces its reason', () async {
      final h = Harness(balance: 250000000000);
      h.api.submits = [const Refused('stake_rule')];
      final s = await h.ready();
      final q = await s.quoteStakeOp(StakeKind.stake, 4, '1000');
      await expectLater(
        s.sendStakeOp(q, 'r'),
        throwsA(
          isA<AppError>()
              .having((e) => e.code, 'code', 'stake_rule')
              .having((e) => e.refusal, 'refusal', true),
        ),
      );
    });

    test('refreshStaking loads positions and validators; a failure keeps the old data and names the error', () async {
      final h = Harness();
      h.api.stakingInfo = StakingInfo(
        height: 100,
        pacingBlocks: 36,
        positions: [pos()],
      );
      final s = await h.ready();
      await s.refreshStaking();
      expect(s.staking!.positions.single.id, 4);
      expect(s.validators, isNotNull);
      expect(s.stakingError, '');
      h.api.stakingFails = true;
      await s.refreshStaking();
      expect(s.staking!.positions.single.id, 4);
      expect(s.stakingError, 'unreachable');
    });
  });

  test('contract calls: only the very same call can be sent again', () {
    Quote call(String data, {int gas = 1000}) => Quote(
      to: 'c',
      amount: 0,
      gasPrice: 10,
      fee: gas * 10,
      openingFee: 0,
      plan: const Send(),
      contract: ContractTx(deploy: false, data: data, gas: gas),
    );
    PendingSend rec(SendState state, {String data = 'aa', bool failed = false}) => PendingSend(
      hash: 'h',
      bytes: Uint8List(1),
      height: 1,
      amount: 0,
      fee: 1,
      to: 'c',
      isOpening: false,
      createdAt: DateTime.utc(2026),
      state: state,
      kind: 'call',
      data: data,
      failed: failed,
    );
    expect(Session.canResend(rec(SendState.refused), call('aa')), true);
    expect(Session.canResend(rec(SendState.refused), call('bb')), false);
    expect(Session.canResend(rec(SendState.refused, data: ''), call('aa')), false, reason: 'an older record');
    expect(Session.canResend(rec(SendState.finalized, failed: true), call('aa')), false);
    expect(call('aa').highFee, false);
    expect(call('aa', gas: 10000001).highFee, true, reason: 'over 1 QWD of gas at the usual price');
  });

  test('a repeat is refused before the keys are touched', () async {
    final h = Harness();
    final s = await h.ready();
    h.api.submits = [const Refused('pool_full'), const Accepted()];
    await expectLater(s.send(await s.quote(typed, '1'), 'r'), throwsA(isA<AppError>()));
    final opens = h.core.calls.length;
    final q = await s.quote(typed, '1');
    await expectLater(
      s.send(q, 'r'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'repeat_unconfirmed')),
    );
    expect(h.core.calls, hasLength(opens));
    await s.send(q, 'r', confirmed: {for (final p in s.earlierOf(q)) p.hash});
    expect(h.api.posted, hasLength(2));
  });

  final unconfirmed = throwsA(isA<AppError>().having((e) => e.code, 'code', 'repeat_unconfirmed'));

  test('refused, then a smaller amount to the same recipient: said all the same', () async {
    final h = Harness();
    final s = await h.ready();
    h.api.submits = [const Refused('insufficient_funds'), const Accepted()];
    await expectLater(s.send(await s.quote(typed, '1'), 'r'), throwsA(isA<AppError>()));
    final q = await s.quote(typed, '0.99');
    await expectLater(s.send(q, 'r'), unconfirmed);
    expect(h.api.posted, hasLength(1));
    expect(Session.canResend(s.earlierOf(q).single, q), false, reason: 'it pays another amount');
  });

  for (final unresolved in [true, false]) {
    for (final how in ['accepted', 'by its address', 'after a removal']) {
      test('another network and back, $how (unresolved: $unresolved): the earlier payment is known', () async {
        final h = Harness();
        final s = await h.ready();
        h.api.submits = [unresolved ? const Accepted() : const Refused('pool_full')];
        await s.send(await s.quote(typed, '1'), 'r').then((_) {}, onError: (_) {});
        for (final tag in ['bb' * 32, 'aa' * 32]) {
          h.api.net = netInfo(tag: tag);
          await s.refresh();
          expect(s.blockCode, 'other_network');
          if (how == 'accepted') await s.acceptNewNetwork('r');
          if (how == 'by its address') await s.setApiAddress('https://new.example', newNetwork: 'r');
          if (how == 'after a removal') {
            await s.deleteWallet();
            await s.adoptPhrase(FakeCore.phrase);
          } else {
            await s.unlock('r');
          }
          expect(h.store.values[keyChainTag], tag);
          expect(s.tracker!.sends, hasLength(tag == 'aa' * 32 ? 1 : 0));
        }
        final q = await s.quote(typed, '1');
        if (unresolved) {
          expect((q.plan as CannotSend).reason, 'unresolved_same');
        } else {
          await expectLater(s.send(q, 'r'), unconfirmed);
        }
        expect(h.api.posted, hasLength(1));
      });
    }
  }

  test('sends kept by an earlier version stay with the network it was bound to', () async {
    final h = Harness();
    final s = await h.ready();
    h.api.submits = [const Refused('pool_full')];
    await s.send(await s.quote(typed, '1'), 'r').then((_) {}, onError: (_) {});
    final key = '$keyPending.${s.wallet!.address}';
    h.store.values[key] = h.store.values.remove('$key.${'aa' * 32}')!;
    // Deleted under that version, too: the server names the network anew.
    h.store.values.remove(keyChainTag);
    h.api.net = netInfo(tag: 'bb' * 32);
    final again = Session(h.services);
    await again.boot();
    expect(h.store.values[keyChainTag], 'bb' * 32);
    h.api.net = netInfo(tag: 'aa' * 32);
    await again.refresh();
    await again.acceptNewNetwork('r');
    expect(again.tracker!.sends, hasLength(1));
    // Not copied over what was recorded since.
    h.store.values['$key.${'aa' * 32}'] = '[]';
    await again.boot();
    expect(again.tracker!.sends, isEmpty);
  });

  for (final confirmed in [false, true]) {
    test('sends of an earlier version hold nothing up on another network (confirmed: $confirmed)', () async {
      final h = Harness();
      final s = await h.ready();
      await s.send(await s.quote(typed, '4'), 'r');
      if (confirmed) {
        h.api.statuses['tx1'] = tx('tx1', 'confirmed');
        await s.refresh();
      }
      final key = '$keyPending.${s.wallet!.address}';
      h.store.values[key] = h.store.values.remove('$key.${'aa' * 32}')!;
      h.api
        ..statuses.clear()
        ..posted.clear()
        ..net = netInfo(tag: 'bb' * 32);
      final again = Session(h.services);
      await again.boot();
      await again.acceptNewNetwork('r');
      await again.unlock('r');
      await again.refresh();
      expect(h.api.posted, isEmpty);
      expect(again.available, 500000000);
      final q = await again.quote(typed, '4');
      expect(q.canSend, true);
      expect(again.earlierOf(q), hasLength(1), reason: 'said all the same');
      // Where they were made they still block.
      h.api.net = netInfo(tag: 'aa' * 32);
      await again.refresh();
      await again.acceptNewNetwork('r');
      await again.unlock('r');
      expect(((await again.quote(typed, '4')).plan as CannotSend).reason, 'unresolved_same');
    });
  }

  test('another server while the first one hangs: the payment made there stays known', () async {
    final h = Harness();
    final s = await h.ready();
    await s.send(await s.quote(typed, '1'), 'r');
    final slow = Completer<void>();
    h.api.statusWait = slow.future;
    final refresh = s.refresh();
    await pumpEventQueue();
    await s.setApiAddress('https://new.example');
    h.api.statusWait = null;
    await s.unlock('r');
    final q = await s.quote(typed, '2');
    await s.send(q, 'r', confirmed: {for (final p in s.earlierOf(q)) p.hash});
    slow.complete();
    await refresh;
    final again = Session(h.services);
    await again.boot();
    expect(again.tracker!.sends, hasLength(2));
  });

  test('two starts at once: no earlier tracker can write over a new payment', () async {
    for (var gap = 0; gap < 40; gap++) {
      final h = Harness();
      final s = await h.ready();
      await s.send(await s.quote(typed, '1'), 'r');
      final seen = {s.tracker!};
      var starting = true;
      s.boot();
      for (var i = 0; i < gap; i++) {
        await null;
        if (s.tracker != null) seen.add(s.tracker!);
      }
      s.boot().whenComplete(() => starting = false);
      for (var i = 0; starting || i < 200; i++) {
        await null;
        if (s.tracker != null) seen.add(s.tracker!);
      }
      final slow = Completer<void>();
      h.api.statusWait = slow.future;
      final late = [
        for (final t in seen)
          if (t != s.tracker) t.tick(h.api.net.nodeHeight),
      ];
      await pumpEventQueue();
      h.api.statusWait = null;
      await s.unlock('r');
      final q = await s.quote(typed, '2');
      await s.send(q, 'r', confirmed: {for (final p in s.earlierOf(q)) p.hash});
      slow.complete();
      await Future.wait(late);
      final again = Session(h.services);
      await again.boot();
      expect(again.tracker!.sends, hasLength(2), reason: 'gap $gap');
    }
  });

  test('a late refresh of a deleted wallet shows nothing under the next one', () async {
    final h = Harness();
    final s = await h.ready();
    await s.tracker!.start(bytes: Uint8List.fromList([9]), hash: 'other', height: 100, amount: 1, fee: 1, to: 'zz', isOpening: false);
    h.api.balanceByAddress['ee' * 20] = 7;
    final slow = Completer<void>();
    h.api.statusWait = slow.future;
    final round = s.refresh();
    await pumpEventQueue();
    await s.deleteWallet();
    h.core.info = WalletInfo(address: 'ee' * 20, primaryKeyId: 'p2', secondaryKeyId: 's2');
    await s.adoptPhrase(FakeCore.phrase, created: true);
    slow.complete();
    await round;
    expect(s.account?.balance, anyOf(isNull, 7));
  });

  test('a late answer of the server left behind does not block the new network', () async {
    for (final staking in [false, true]) {
      final h = Harness();
      final s = await h.ready();
      final slow = _SlowNetwork(h.api.net);
      s.api = slow;
      final round = staking ? s.refreshStaking() : s.refresh();
      await pumpEventQueue();
      h.api.net = netInfo(tag: 'bb' * 32);
      await s.setApiAddress('https://new.example', newNetwork: 'r');
      await s.unlock('r');
      slow.answer.complete();
      await round;
      expect(s.stage, Stage.ready);
    }
  });

  test('an unreadable record of a send blocks with its reason', () async {
    final h = Harness();
    final s = await h.ready();
    h.store.values['$keyPending.${s.wallet!.address}.${'aa' * 32}'] = '{';
    final again = Session(h.services);
    await again.boot();
    expect(again.blockCode, 'store_unreadable');
  });

  test('a start without server or network: the sends of the network that answers later', () async {
    final h = Harness();
    final s = await h.ready();
    await s.send(await s.quote(typed, '1'), 'r');
    final key = '$keyPending.${s.wallet!.address}.${'aa' * 32}';
    expect(h.store.values[key], isNotNull);
    h.store.values.remove(keyChainTag);
    h.api.fail = 'unreachable';
    final again = Session(h.services);
    await again.boot();
    expect(again.tracker!.sends, isEmpty);
    h.api.fail = null;
    await again.unlock('r');
    await again.refresh();
    expect(again.tracker!.sends, hasLength(1));
  });
}

class _SlowNetwork extends FakeApi {
  _SlowNetwork(this.old);
  final NetworkInfo old;
  final answer = Completer<void>();
  @override
  Future<NetworkInfo> network() async {
    await answer.future;
    return old;
  }
}
