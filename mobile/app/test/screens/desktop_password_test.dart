// The desktop's passwords on screen: the dialog, the locked screen's two ways
// out, a lost or a found vault file, and what Settings adds.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/gestures.dart' show PointerDeviceKind;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/app.dart';
import 'package:qwidchain/desktop/about.dart';
import 'package:qwidchain/desktop/password_dialog.dart';
import 'package:qwidchain/l10n/desktop_texts.dart';
import 'package:qwidchain/screens/restore.dart';
import 'package:qwidchain/storage/app_store.dart';
import 'package:qwidchain/storage/password_store.dart';
import 'package:qwidchain/wallet/pending_store.dart';
import 'package:qwidchain/wallet/send_planner.dart' show WalletInfo;
import 'package:qwidchain/wallet/session.dart';

import '../fakes.dart';
import '../password_store_test.dart' show FakeVault, good;
import 'pump.dart';

final l = DesktopTextsEn();
final to = 'cd' * 20;
const fresh = 'a new password';

/// A vault whose calls wait while [gate] is set, as Argon2id makes them.
class SlowVault extends FakeVault {
  Completer<void>? gate;

  @override
  Future<Uint8List> open(Uint8List p) async {
    await gate?.future;
    return super.open(p);
  }

  @override
  Future<void> seal(Uint8List w, Uint8List p) async {
    await gate?.future;
    return super.seal(w, p);
  }

  /// Calls that change the file.
  Iterable<String> get writes =>
      calls.where((c) => c == 'seal' || c == 'change' || c == 'clear');
}

/// The server's answers, the network's held back while [gate] is set.
class SlowApi extends FakeApi {
  SlowApi(this._api);
  final FakeApi _api;
  Completer<void>? gate;

  @override
  Future<NetworkInfo> network() async {
    await gate?.future;
    return _api.network();
  }

  @override
  Future<SubmitResult> submit(Uint8List bytes) => _api.submit(bytes);
  @override
  Future<TxInfo?> status(String hash) => _api.status(hash);
  @override
  Future<AccountInfo> account(String address) => _api.account(address);
  @override
  Future<KeyState?> keys(String address, List<String> keyIds) =>
      _api.keys(address, keyIds);
  @override
  Future<HistoryPage> history(
    String address, {
    String? cursor,
    int limit = 50,
  }) => _api.history(address, cursor: cursor, limit: limit);
}

/// The program on a desktop over fakes.
class Desk {
  Desk({
    bool withWallet = true,
    FileVaultState vaultState = FileVaultState.sealed,
  }) {
    h = Harness(withWallet: withWallet);
    vault.st = vaultState;
    api = SlowApi(h.api);
    ask = passwordDialog(navigator);
    session = Session(
      Services(
        otherSchemes: true,
        core: h.core,
        secrets: PasswordSecretStore(vault, (p) => ask(p)),
        store: h.store,
        apiFor: (_) => api,
        defaultApi: 'https://api.example',
        desktop: true,
        now: () => h.now,
        random: h.services.random,
      ),
    );
  }
  late final Harness h;
  late final SlowApi api;
  final vault = SlowVault();
  final navigator = GlobalKey<NavigatorState>();
  late final AskPassword ask;
  late final Session session;

  Future<void> pump(WidgetTester t) async {
    t.view.physicalSize = const Size(1100, 900);
    t.view.devicePixelRatio = 1.0;
    addTearDown(t.view.reset);
    await t.pumpWidget(QwidChainApp(session, navigator: navigator));
    await t.pumpAndSettle();
  }

  Future<void> unlock(WidgetTester t) async {
    await tapKey(t, 'unlock');
    await enter(t, good);
    expect(session.stage, Stage.ready);
  }
}

Finder key(String k) => find.byKey(Key(k));
TextField field(WidgetTester t, String k) => t.widget<TextField>(key(k));
String errorShown(WidgetTester t) => t.widget<Text>(key('error')).data!;
bool enabled(WidgetTester t, String k) =>
    t.widget<ButtonStyleButton>(key(k)).enabled;

/// Types the password into the open dialog and confirms with Enter.
Future<void> enter(WidgetTester t, String password) async {
  await t.enterText(key('password'), password);
  await t.testTextInput.receiveAction(TextInputAction.done);
  await t.pumpAndSettle();
}

Future<void> choose(WidgetTester t, String password) async {
  await t.enterText(key('password'), password);
  await t.enterText(key('password-again'), password);
  await t.pump();
  await tapKey(t, 'password-ok');
}

final otherWords = [for (var i = 1; i <= 24; i++) 'x$i'].join(' ');

/// From the start screen to the created words typed back, not yet confirmed.
Future<void> createAndConfirm(WidgetTester t) async {
  await tapKey(t, 'create');
  await tapKey(t, 'phrase-written');
  for (var i = 1; i <= 24; i++) {
    if (key('word-$i').evaluate().isNotEmpty) {
      await t.enterText(key('word-$i'), 'w$i');
    }
  }
}

Future<void> typeWords(WidgetTester t, [String words = FakeCore.phrase]) async {
  await t.enterText(key('restore-field'), words);
  await t.pump();
  await tapKey(t, 'restore-action');
}

Future<void> typeDelete(WidgetTester t) async {
  expect(enabled(t, 'delete-confirm'), isFalse);
  await t.enterText(key('delete-word'), l.deleteWord);
  await t.pump();
  await tapKey(t, 'delete-confirm');
}

/// The words give two wallets with something on chain.
void twoWallets(Harness h) {
  h.api.net = NetworkInfo(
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
  for (final (a, b) in [
    ('addr-ML-DSA-44-MAYO-2', 200000000),
    (h.core.info.address, 700000000),
  ]) {
    h.api.keysByAddress[a] = unopened;
    h.api.balanceByAddress[a] = b;
  }
}

/// The code of the [AppError] [f] ends with, '' when it succeeds.
Future<String> codeOf(Future<void> f) async {
  try {
    await f;
    return '';
  } on AppError catch (e) {
    return e.code;
  }
}

PendingSend pending() => PendingSend(
  bytes: Uint8List.fromList([2, 5]),
  hash: 'tx1',
  height: 100,
  amount: 5,
  fee: 300000,
  to: to,
  isOpening: false,
  createdAt: DateTime.utc(2026, 12, 13, 12),
);

void main() {
  group('the dialog', () {
    Future<Uint8List?>? answer;
    Future<Desk> asked(WidgetTester t, PasswordPrompt p) async {
      final d = Desk();
      await d.pump(t);
      answer = d.ask(p);
      await t.pumpAndSettle();
      return d;
    }

    testWidgets('entering: obscured, nothing remembered, Enter confirms', (
      t,
    ) async {
      await asked(t, const PasswordPrompt(reason: 'Unlock it'));
      expect(find.text('Unlock it'), findsOneWidget);
      expect(key('password-again'), findsNothing);
      final f = field(t, 'password');
      expect(f.obscureText, isTrue);
      expect(f.enableSuggestions, isFalse);
      expect(f.autocorrect, isFalse);
      expect(f.enableIMEPersonalizedLearning, isFalse);
      expect(f.restorationId, isNull);
      expect(f.autofillHints, isNull);
      expect(enabled(t, 'password-ok'), isFalse);
      final typed = f.controller!;
      await enter(t, 'zażółć gęślą');
      expect(utf8.decode((await answer!)!), 'zażółć gęślą');
      expect(key('password'), findsNothing);
      expect(() => typed.addListener(() {}), throwsFlutterError);
      expect(typed.text, isEmpty);
      await endApp(t);
    });

    testWidgets('a short password can be entered, not chosen', (t) async {
      await asked(t, const PasswordPrompt(reason: 'r'));
      await enter(t, 'short');
      expect(utf8.decode((await answer!)!), 'short');
      await endApp(t);
    });

    testWidgets('Enter on an empty field does nothing', (t) async {
      final d = await asked(t, const PasswordPrompt(reason: 'r'));
      await t.testTextInput.receiveAction(TextInputAction.done);
      await t.pumpAndSettle();
      expect(key('password'), findsOneWidget);
      d.navigator.currentState!.pop();
      await t.pumpAndSettle();
      expect(await answer, isNull);
      await endApp(t);
    });

    testWidgets('Esc cancels, also after a click beside the field', (t) async {
      for (final click in [false, true]) {
        await asked(t, const PasswordPrompt(reason: 'Unlock it'));
        await t.enterText(key('password'), 'typed');
        if (click) {
          await t.tap(find.text('Unlock it'), kind: PointerDeviceKind.mouse);
          await t.pump();
        }
        await t.sendKeyEvent(LogicalKeyboardKey.escape);
        await t.pumpAndSettle();
        expect(await answer, isNull, reason: 'click: $click');
        expect(key('password'), findsNothing);
        await endApp(t);
      }
    }, variant: TargetPlatformVariant.desktop());

    testWidgets('Cancel cancels; a wrong password is said', (t) async {
      await asked(t, const PasswordPrompt(reason: 'r', wrong: true));
      expect(find.text(l.errVaultPassword), findsOneWidget);
      await tapKey(t, 'password-cancel');
      expect(await answer, isNull);
      await endApp(t);
    });

    testWidgets('choosing: ten characters, twice the same', (t) async {
      await asked(t, const PasswordPrompt(reason: 'r', choose: true));
      expect(find.text(l.passwordChooseNote), findsOneWidget);
      expect(l.passwordChooseNote, contains('Nobody can recover it'));
      expect(l.passwordChooseNote, contains('24 words'));
      for (final k in ['password', 'password-again']) {
        expect(field(t, k).obscureText, isTrue);
        expect(field(t, k).enableSuggestions, isFalse);
        expect(field(t, k).enableIMEPersonalizedLearning, isFalse);
      }
      for (final (a, b, ok) in [
        ('123456789', '123456789', false),
        ('1234567890', '', false),
        ('1234567890', '1234567891', false),
        ('1234567890', '1234567890 ', false),
        // Characters, not UTF-16 units: nine, though of two units each.
        ('😀' * 9, '😀' * 9, false),
        ('żółćżółćżó', 'żółćżółćżó', true),
      ]) {
        await t.enterText(key('password'), a);
        await t.enterText(key('password-again'), b);
        await t.pump();
        expect(enabled(t, 'password-ok'), ok, reason: '"$a" "$b"');
        expect(
          find.text(l.passwordMismatch),
          b.isEmpty || a == b ? findsNothing : findsOneWidget,
        );
        if (!ok) {
          await t.testTextInput.receiveAction(TextInputAction.done);
          await t.pumpAndSettle();
          expect(key('password'), findsOneWidget);
        }
      }
      await t.testTextInput.receiveAction(TextInputAction.done);
      await t.pumpAndSettle();
      expect(utf8.decode((await answer!)!), 'żółćżółćżó');
      await endApp(t);
    });

    testWidgets('choosing: Enter in the first field goes to the second', (
      t,
    ) async {
      final d = await asked(t, const PasswordPrompt(reason: 'r', choose: true));
      await enter(t, fresh);
      expect(field(t, 'password-again').focusNode!.hasPrimaryFocus, isTrue);
      d.navigator.currentState!.pop();
      await t.pumpAndSettle();
      await endApp(t);
    });

    testWidgets('the eye shows what was typed and hides it again', (t) async {
      await asked(t, const PasswordPrompt(reason: 'r', choose: true));
      await tapKey(t, 'password-show');
      expect(field(t, 'password').obscureText, isFalse);
      expect(field(t, 'password-again').obscureText, isFalse);
      expect(field(t, 'password').smartQuotesType, SmartQuotesType.disabled);
      expect(field(t, 'password').smartDashesType, SmartDashesType.disabled);
      await tapKey(t, 'password-show');
      expect(field(t, 'password').obscureText, isTrue);
      expect(field(t, 'password-again').obscureText, isTrue);
      await tapKey(t, 'password-cancel');
      await endApp(t);
    });

    testWidgets('a second request while one is open is cancelled', (t) async {
      final d = await asked(t, const PasswordPrompt(reason: 'first'));
      expect(await d.ask(const PasswordPrompt(reason: 'second')), isNull);
      await t.pumpAndSettle();
      expect(find.text('first'), findsOneWidget);
      expect(find.text('second'), findsNothing);
      await enter(t, 'for the first');
      expect(utf8.decode((await answer!)!), 'for the first');
      // And then another may ask.
      answer = d.ask(const PasswordPrompt(reason: 'third'));
      await t.pumpAndSettle();
      expect(find.text('third'), findsOneWidget);
      await tapKey(t, 'password-cancel');
      await endApp(t);
    });

    testWidgets('locking closes it as cancelled', (t) async {
      final d = Desk();
      await d.pump(t);
      await d.unlock(t);
      answer = d.ask(const PasswordPrompt(reason: 'r'));
      await t.pumpAndSettle();
      await t.enterText(key('password'), good);
      d.session.lock();
      await t.pumpAndSettle();
      expect(await answer, isNull);
      expect(key('password'), findsNothing);
      expect(key('unlock'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('no window: cancelled', (t) async {
      final ask = passwordDialog(GlobalKey<NavigatorState>());
      expect(await ask(const PasswordPrompt(reason: 'r')), isNull);
    });
  });

  group('while the vault works', () {
    testWidgets('it is shown, and nothing can be clicked or typed', (t) async {
      final d = Desk();
      await d.pump(t);
      d.vault.gate = Completer();
      await tapKey(t, 'unlock');
      await t.enterText(key('password'), good);
      await t.testTextInput.receiveAction(TextInputAction.done);
      await t.pump();
      await t.pump(const Duration(seconds: 1));
      expect(key('password'), findsNothing);
      expect(key('vault-working'), findsOneWidget);
      expect(find.text(l.pleaseWait), findsOneWidget);
      final states = d.vault.calls.length;
      await t.tap(key('unlock'), warnIfMissed: false);
      Focus.of(t.element(find.text(l.unlockAction))).requestFocus();
      await t.pump();
      await t.sendKeyEvent(LogicalKeyboardKey.enter);
      await t.pump(const Duration(seconds: 1));
      expect(d.vault.calls, hasLength(states), reason: 'started twice');
      expect(key('password'), findsNothing);
      d.vault.gate!.complete();
      await t.pumpAndSettle();
      expect(key('vault-working'), findsNothing);
      expect(key('balance'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('after a wrong password it asks again and says so', (t) async {
      final d = Desk();
      await d.pump(t);
      await tapKey(t, 'unlock');
      await enter(t, 'wrong password');
      expect(key('vault-working'), findsNothing);
      expect(find.text(l.errVaultPassword), findsOneWidget);
      expect(field(t, 'password').controller!.text, isEmpty);
      await enter(t, good);
      expect(key('balance'), findsOneWidget);
      await endApp(t);
    });
  });

  group('locked, the password forgotten', () {
    testWidgets('the words and a new password open the wallet', (t) async {
      final d = Desk();
      await StoredPendingStore(
        d.h.store,
        d.h.core.info.address,
        'aa' * 32,
      ).save([pending()]);
      await d.pump(t);
      await tapKey(t, 'forgot-password');
      expect(
        t.widget<RestoreScreen>(find.byType(RestoreScreen)).reenter,
        isTrue,
      );
      await typeWords(t);
      expect(find.text(l.passwordChooseNote), findsOneWidget);
      await choose(t, fresh);
      expect(d.session.stage, Stage.ready);
      expect(d.vault.password, fresh);
      expect(find.byType(RestoreScreen), findsNothing);
      expect(key('balance'), findsOneWidget);
      expect(d.session.tracker!.sends.single.hash, 'tx1');
      // The app is whole: it locks and opens with the new password.
      await tapKey(t, 'nav-lock');
      await tapKey(t, 'unlock');
      await enter(t, fresh);
      expect(key('balance'), findsOneWidget);
      await endApp(t);
    });

    testWidgets("another wallet's words are refused, nothing sealed", (
      t,
    ) async {
      final d = Desk();
      d.h.core.foreign = true;
      await d.pump(t);
      await tapKey(t, 'forgot-password');
      await typeWords(t);
      expect(errorShown(t), l.errWalletMismatch);
      expect(d.vault.writes, isEmpty);
      expect(d.session.stage, Stage.locked);
      await endApp(t);
    });

    testWidgets('a cancelled or refused new password changes nothing', (
      t,
    ) async {
      final d = Desk();
      await d.pump(t);
      await tapKey(t, 'forgot-password');
      await typeWords(t);
      await tapKey(t, 'password-cancel');
      expect(errorShown(t), l.errNotAuthenticated);
      expect(d.vault.password, good);
      expect(d.session.stage, Stage.locked);
      // The library has the last word on the length.
      d.vault.errors['seal'] = 'password_short';
      await tapKey(t, 'restore-action');
      await choose(t, fresh);
      expect(errorShown(t), l.errPasswordShort);
      expect(d.session.stage, Stage.locked);
      expect(enabled(t, 'restore-action'), isTrue);
      await endApp(t);
    });

    testWidgets('no way back while the new password is being sealed', (
      t,
    ) async {
      final d = Desk();
      await d.pump(t);
      await tapKey(t, 'forgot-password');
      await t.enterText(key('restore-field'), FakeCore.phrase);
      await t.pump();
      await t.tap(key('restore-action'));
      await t.pumpAndSettle();
      await d.navigator.currentState!.maybePop();
      await t.pumpAndSettle();
      // maybePop closed the dialog, which is on top; the screen stays.
      expect(key('restore-field'), findsOneWidget);
      d.vault.gate = Completer();
      await t.tap(key('restore-action'));
      await t.pumpAndSettle();
      await t.enterText(key('password'), fresh);
      await t.enterText(key('password-again'), fresh);
      await t.pump();
      await t.tap(key('password-ok'));
      await t.pump();
      await d.navigator.currentState!.maybePop();
      await t.pump(const Duration(seconds: 1));
      expect(key('restore-field'), findsOneWidget);
      d.vault.gate!.complete();
      await t.pumpAndSettle();
      expect(key('balance'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('locking meanwhile is not undone by the words', (t) async {
      final d = Desk();
      await d.pump(t);
      await d.unlock(t);
      d.vault.gate = Completer();
      final done = d.session.reenterPhrase(FakeCore.phrase);
      await t.pumpAndSettle();
      await t.enterText(key('password'), fresh);
      await t.enterText(key('password-again'), fresh);
      await t.pump();
      await t.tap(key('password-ok'));
      await t.pump();
      d.session.lock();
      d.vault.gate!.complete();
      await t.pumpAndSettle();
      await done;
      expect(d.vault.password, fresh);
      expect(d.session.stage, Stage.locked);
      await endApp(t);
    });
  });

  group('locked, the wallet removed', () {
    testWidgets('after DELETE; pending sends stay under the address', (
      t,
    ) async {
      final d = Desk();
      final sends = StoredPendingStore(d.h.store, d.h.core.info.address, 'aa' * 32);
      await sends.save([pending()]);
      await d.pump(t);
      await tapKey(t, 'remove-wallet');
      await t.tap(find.text(l.cancel));
      await t.pumpAndSettle();
      expect(d.vault.writes, isEmpty);
      await tapKey(t, 'remove-wallet');
      await typeDelete(t);
      expect(d.session.stage, Stage.noWallet);
      expect(d.vault.writes, ['clear']);
      expect(d.h.store.values[keyWallet], isNull);
      expect(key('create'), findsOneWidget);
      expect((await sends.load()).single.hash, 'tx1');
      await endApp(t);
    });

    testWidgets('an error is shown and the wallet stays', (t) async {
      final d = Desk();
      await d.pump(t);
      // The file became a newer one while the program was open.
      d.vault.st = FileVaultState.newer;
      await tapKey(t, 'remove-wallet');
      await typeDelete(t);
      expect(errorShown(t), l.errVaultNewer);
      expect(d.vault.writes, isEmpty);
      expect(d.session.wallet, isNotNull);
      expect(d.h.store.values[keyWallet], isNotNull);
      await endApp(t);
    });
  });

  group('the vault is missing or unreadable at start', () {
    for (final st in [FileVaultState.empty, FileVaultState.unreadable]) {
      testWidgets('$st: the words at once, without a password', (t) async {
        final d = Desk(vaultState: st);
        await d.pump(t);
        expect(key('unlock'), findsNothing);
        expect(key('password'), findsNothing);
        expect(key('restore-field'), findsOneWidget);
        await typeWords(t);
        await choose(t, fresh);
        expect(d.session.stage, Stage.ready);
        expect(d.vault.password, fresh);
        expect(key('balance'), findsOneWidget);
        await endApp(t);
      });
    }

    testWidgets('without a server: its error, and nothing changes', (t) async {
      final d = Desk(vaultState: FileVaultState.empty);
      d.h.api.fail = 'unreachable';
      await d.pump(t);
      await typeWords(t);
      expect(errorShown(t), l.errUnreachable);
      expect(key('password'), findsNothing);
      expect(d.vault.writes, isEmpty);
      expect(d.h.store.values[keyWallet], isNotNull);
      await endApp(t);
    });

    testWidgets('who has no words can remove the wallet', (t) async {
      final d = Desk(vaultState: FileVaultState.unreadable);
      await d.pump(t);
      await tapKey(t, 'remove-wallet');
      await typeDelete(t);
      expect(d.session.stage, Stage.noWallet);
      expect(d.vault.writes, ['clear']);
      expect(key('create'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('gone while the program runs: the words at once too', (
      t,
    ) async {
      final d = Desk();
      await d.pump(t);
      d.vault.st = FileVaultState.empty;
      await tapKey(t, 'unlock');
      expect(key('restore-field'), findsOneWidget);
      expect(key('password'), findsNothing);
      await endApp(t);
    });
  });

  testWidgets('a newer vault at start: blocked, no words and no removal', (
    t,
  ) async {
    for (final withWallet in [true, false]) {
      final d = Desk(withWallet: withWallet, vaultState: FileVaultState.newer);
      await d.pump(t);
      expect(t.widget<Text>(key('blocked-reason')).data, l.errVaultNewer);
      for (final k in [
        'forgot-password',
        'remove-wallet',
        'restore-field',
        'create',
        'restore',
        'found-open',
      ]) {
        expect(key(k), findsNothing, reason: k);
      }
      expect(d.vault.writes, isEmpty);
      await endApp(t);
    }
  });

  group('a vault without a wallet record', () {
    void closed(WidgetTester t) {
      expect(key('create'), findsNothing);
      expect(key('restore'), findsNothing);
      expect(key('remove-wallet'), findsOneWidget);
    }

    testWidgets('opens with its password, sealed only once', (t) async {
      final d = Desk(withWallet: false);
      await d.pump(t);
      expect(find.text(l.foundTitle), findsOneWidget);
      expect(l.foundBody, contains('forgot the password'));
      expect(l.foundBody, contains('24 words'));
      closed(t);
      expect(key('found-restore'), findsNothing);
      await tapKey(t, 'found-open');
      expect(key('password-again'), findsNothing);
      await enter(t, good);
      expect(d.session.stage, Stage.ready);
      expect(d.session.wallet!.address, d.h.core.info.address);
      expect(d.h.store.values[keyWallet], isNotNull);
      expect(d.vault.writes, isEmpty);
      expect(d.vault.opened.single, everyElement(0));
      expect(key('balance'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('a cancelled password or no server changes nothing', (t) async {
      final d = Desk(withWallet: false);
      await d.pump(t);
      await tapKey(t, 'found-open');
      await tapKey(t, 'password-cancel');
      expect(errorShown(t), l.errNotAuthenticated);
      closed(t);
      d.h.api.fail = 'unreachable';
      await tapKey(t, 'found-open');
      await enter(t, good);
      expect(errorShown(t), l.errUnreachable);
      closed(t);
      expect(d.vault.writes, isEmpty);
      expect(d.h.store.values[keyWallet], isNull);
      expect(d.vault.opened.single, everyElement(0));
      // The server answers again.
      d.h.api.fail = null;
      await tapKey(t, 'found-open');
      await enter(t, good);
      expect(d.session.stage, Stage.ready);
      await endApp(t);
    });

    testWidgets('two wallets of the words: the user chooses', (t) async {
      final d = Desk(withWallet: false);
      final own = d.h.core.info.address;
      twoWallets(d.h);
      await d.pump(t);
      await tapKey(t, 'found-open');
      await enter(t, good);
      expect(find.text('7 QWD'), findsOneWidget);
      expect(find.text('2 QWD'), findsOneWidget);
      expect(d.session.wallet, isNull);
      // Back: nothing was taken, the found wallet is still there.
      await t.pageBack();
      await t.pumpAndSettle();
      expect(d.session.candidates, isEmpty);
      closed(t);
      await tapKey(t, 'found-open');
      await enter(t, good);
      final i = d.session.candidates.indexWhere((c) => c.wallet.address == own);
      await tapKey(t, 'candidate-$i');
      expect(d.session.stage, Stage.ready);
      expect(d.session.wallet!.address, own);
      expect(key('password'), findsNothing);
      expect(d.vault.writes, isEmpty);
      expect(key('balance'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('is removed after DELETE; then a wallet can be made', (
      t,
    ) async {
      final d = Desk(withWallet: false);
      await d.pump(t);
      await tapKey(t, 'remove-wallet');
      await typeDelete(t);
      expect(d.vault.writes, ['clear']);
      expect(key('create'), findsOneWidget);
      expect(key('restore'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('unreadable: not opened, but restored from words', (t) async {
      final d = Desk(withWallet: false, vaultState: FileVaultState.unreadable);
      await d.pump(t);
      closed(t);
      expect(key('found-open'), findsNothing);
      expect(find.text(l.foundDamagedBody), findsOneWidget);
      await tapKey(t, 'found-restore');
      await typeWords(t);
      await choose(t, fresh);
      expect(d.session.stage, Stage.ready);
      expect(d.vault.writes, ['seal']);
      await endApp(t);
    });

    testWidgets('damaged while it is found: opening is not offered any more', (
      t,
    ) async {
      final d = Desk(withWallet: false);
      await d.pump(t);
      d.vault.st = FileVaultState.unreadable;
      await tapKey(t, 'found-open');
      expect(key('found-open'), findsNothing);
      expect(key('found-restore'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('a vault that cannot be read blocks, never "no wallet"', (
      t,
    ) async {
      final d = Desk(withWallet: false);
      d.vault.errors['state'] = 'vault_fault';
      await d.pump(t);
      expect(t.widget<Text>(key('blocked-reason')).data, l.errVaultFault);
      expect(key('create'), findsNothing);
      await endApp(t);
    });

    testWidgets('other words are never sealed over it', (t) async {
      // Sealed, but the record could not be written.
      final d = Desk(withWallet: false, vaultState: FileVaultState.empty);
      final store = _FullStore();
      final s = Session(
        Services(
          otherSchemes: true,
          core: d.h.core,
          secrets: d.session.s.secrets,
          store: store,
          apiFor: d.h.services.apiFor,
          defaultApi: 'https://api.example',
          desktop: true,
        ),
      );
      await t.pumpWidget(QwidChainApp(s, navigator: d.navigator));
      await t.pumpAndSettle();
      await tapKey(t, 'restore');
      store.full = true;
      await typeWords(t);
      await choose(t, fresh);
      expect(errorShown(t), l.errGeneric);
      expect(d.vault.writes, ['seal']);
      expect(s.foundVault, FoundVault.sealed, reason: 'known at once');
      store.full = false;
      await tapKey(t, 'restore-action');
      expect(key('password'), findsNothing);
      expect(errorShown(t), l.errWalletFound);
      expect(d.vault.writes, ['seal']);
      await t.pageBack();
      await t.pumpAndSettle();
      expect(key('found-open'), findsOneWidget);
      await tapKey(t, 'found-open');
      await enter(t, fresh);
      expect(s.stage, Stage.ready);
      await endApp(t);
    });
  });

  group('an act the user has left', () {
    testWidgets('created words never replace a wallet restored meanwhile', (
      t,
    ) async {
      final d = Desk(withWallet: false, vaultState: FileVaultState.empty);
      await d.pump(t);
      final slow = d.api.gate = Completer();
      await createAndConfirm(t);
      await t.tap(key('confirm-continue'));
      await t.pumpAndSettle();
      // pop() passes what keeps the user on the screen (below).
      d.navigator.currentState!.pop();
      await t.pumpAndSettle();
      d.navigator.currentState!.pop();
      await t.pumpAndSettle();
      d.api.gate = null;
      await tapKey(t, 'restore');
      await typeWords(t, otherWords);
      await choose(t, fresh);
      expect(d.session.stage, Stage.ready);
      final record = d.h.store.values[keyWallet];

      slow.complete();
      await t.pumpAndSettle();
      expect(key('password'), findsNothing);
      expect(d.vault.words, otherWords);
      expect(d.vault.writes, ['seal']);
      expect(d.h.store.values[keyWallet], record);
      await endApp(t);
    });

    testWidgets('no way back while created words are being adopted', (t) async {
      final d = Desk(withWallet: false, vaultState: FileVaultState.empty);
      await d.pump(t);
      d.api.gate = Completer();
      await createAndConfirm(t);
      await t.tap(key('confirm-continue'));
      await t.pumpAndSettle();
      await d.navigator.currentState!.maybePop();
      await t.pumpAndSettle();
      expect(key('confirm-continue'), findsOneWidget);
      d.api.gate!.complete();
      await t.pumpAndSettle();
      await choose(t, fresh);
      expect(d.vault.words, FakeCore.phrase);
      expect(key('balance'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('no way back while a chosen wallet is being sealed', (t) async {
      final d = Desk(withWallet: false, vaultState: FileVaultState.empty);
      twoWallets(d.h);
      await d.pump(t);
      await tapKey(t, 'restore');
      await typeWords(t);
      d.vault.gate = Completer();
      await tapKey(t, 'candidate-0');
      await t.enterText(key('password'), fresh);
      await t.enterText(key('password-again'), fresh);
      await t.pump();
      await t.tap(key('password-ok'));
      await t.pump();
      await d.navigator.currentState!.maybePop();
      await t.pump();
      await t.pump(const Duration(seconds: 1));
      expect(key('candidate-0'), findsOneWidget);
      d.vault.gate!.complete();
      await t.pumpAndSettle();
      expect(d.vault.words, FakeCore.phrase);
      expect(key('balance'), findsOneWidget);
      await endApp(t);
    });

    // Session alone, its passwords answered by [answer].
    late List<String> asked;
    late Future<Uint8List?> Function(PasswordPrompt) answer;
    Future<(Session, Desk)> alone({
      bool withWallet = false,
      FileVaultState vaultState = FileVaultState.empty,
    }) async {
      final d = Desk(withWallet: withWallet, vaultState: vaultState);
      asked = [];
      answer = (p) async =>
          Uint8List.fromList(utf8.encode(p.choose ? fresh : good));
      final s = Session(
        Services(
          otherSchemes: true,
          core: d.h.core,
          secrets: PasswordSecretStore(d.vault, (p) {
            asked.add(p.choose ? 'new' : 'old');
            return answer(p);
          }),
          store: d.h.store,
          apiFor: (_) => d.api,
          defaultApi: 'https://api.example',
          desktop: true,
        ),
      );
      await s.boot();
      return (s, d);
    }

    test('Session: the later adoption stays, the earlier one stops', () async {
      final (s, d) = await alone();
      final slow = d.api.gate = Completer();
      final first = codeOf(s.adoptPhrase(FakeCore.phrase));
      await pumpEventQueue();
      d.api.gate = null;
      await s.adoptPhrase(otherWords);
      final record = d.h.store.values[keyWallet];
      d.h.core.info = WalletInfo(
        address: 'ef' * 20,
        primaryKeyId: 'p2',
        secondaryKeyId: 's2',
      );
      slow.complete();
      expect(await first, 'not_authenticated');
      expect(asked, ['new']);
      expect(d.vault.words, otherWords);
      expect(d.vault.writes, ['seal']);
      expect(d.h.store.values[keyWallet], record);
      expect(s.wallet!.address, 'ab' * 20);
      expect(s.stage, Stage.ready);
    });

    test('Session: nothing is adopted over a wallet', () async {
      final (s, d) = await alone(
        withWallet: true,
        vaultState: FileVaultState.sealed,
      );
      expect(await codeOf(s.adoptPhrase(otherWords)), 'wallet_found');
      expect(await codeOf(s.openFoundVault('r')), 'wallet_found');
      expect(d.vault.writes, isEmpty);
      expect(asked, isEmpty);
      expect(s.stage, Stage.locked);
    });

    test('Session: left at its password, it seals nothing', () async {
      final (s, d) = await alone();
      final gate = Completer<Uint8List?>();
      answer = (_) => gate.future;
      final first = codeOf(s.adoptPhrase(FakeCore.phrase));
      await pumpEventQueue();
      expect(asked, ['new']);
      await s.deleteWallet();
      final typed = Uint8List.fromList(utf8.encode(fresh));
      gate.complete(typed);
      expect(await first, 'not_authenticated');
      expect(typed, everyElement(0));
      expect(d.vault.writes, ['clear']);
      expect(d.h.store.values[keyWallet], isNull);
      expect(s.stage, Stage.noWallet);
    });

    test('Session: sealed but left: found, not recorded', () async {
      final (s, d) = await alone();
      d.vault.gate = Completer();
      final first = codeOf(s.adoptPhrase(FakeCore.phrase));
      await pumpEventQueue();
      final second = codeOf(s.adoptPhrase(otherWords));
      await pumpEventQueue();
      d.vault.gate!.complete();
      expect(await first, 'not_authenticated');
      expect(await second, 'wallet_found');
      expect(d.vault.words, FakeCore.phrase);
      expect(d.vault.writes, ['seal']);
      expect(s.wallet, isNull);
      expect(s.foundVault, FoundVault.sealed);
    });

    test(
      'Session: a choice cancelled while it is made seals no zeros',
      () async {
        final (s, d) = await alone();
        twoWallets(d.h);
        await s.adoptPhrase(FakeCore.phrase);
        expect(s.candidates, hasLength(2));
        d.vault.gate = Completer();
        final chosen = codeOf(s.chooseCandidate(0));
        await pumpEventQueue();
        s.cancelRestore();
        d.vault.gate!.complete();
        expect(await chosen, 'not_authenticated');
        expect(d.vault.words, FakeCore.phrase);
        expect(s.wallet, isNull);
        expect(s.foundVault, FoundVault.sealed);
      },
    );

    test(
      'Session: a found vault removed while it opens stays removed',
      () async {
        final (s, d) = await alone(vaultState: FileVaultState.sealed);
        final slow = d.api.gate = Completer();
        final opened = codeOf(s.openFoundVault('r'));
        await pumpEventQueue();
        d.api.gate = null;
        await s.deleteWallet();
        slow.complete();
        expect(await opened, 'not_authenticated');
        expect(s.wallet, isNull);
        expect(d.h.store.values[keyWallet], isNull);
        expect(s.stage, Stage.noWallet);
        expect(s.foundVault, FoundVault.none);
      },
    );

    // What a slow server delays must not ask, or write, after a lock or a
    // removal.
    for (final remove in [false, true]) {
      for (final (name, act) in [
        (
          'words entered again',
          (Session s) => s.reenterPhrase(FakeCore.phrase),
        ),
        ('reading the keys', (Session s) => s.ensureKeys('r')),
      ]) {
        test('Session: $name, then ${remove ? 'removed' : 'locked'}', () async {
          final (s, d) = await alone(
            withWallet: true,
            vaultState: FileVaultState.sealed,
          );
          await s.unlock('r');
          asked.clear();
          final slow = d.api.gate = Completer();
          final done = codeOf(act(s));
          await pumpEventQueue();
          d.api.gate = null;
          remove ? await s.deleteWallet() : s.lock();
          slow.complete();
          expect(await done, 'not_authenticated');
          expect(asked, isEmpty);
          expect(s.stage, remove ? Stage.noWallet : Stage.locked);
          expect(d.h.store.values[keyWallet], remove ? isNull : isNotNull);
          expect(d.vault.password, good);
        });
      }
    }

    test('Session: another network is not taken after a lock', () async {
      final (s, d) = await alone(
        withWallet: true,
        vaultState: FileVaultState.sealed,
      );
      await s.unlock('r');
      asked.clear();
      final bound = d.h.store.values[keyChainTag];
      d.h.api.net = netInfo(tag: 'bb');
      final slow = d.api.gate = Completer();
      final moved = codeOf(
        s.setApiAddress('https://other.example', newNetwork: 'r'),
      );
      await pumpEventQueue();
      s.lock();
      slow.complete();
      expect(await moved, 'not_authenticated');
      expect(asked, isEmpty);
      expect(d.h.store.values[keyChainTag], bound);
    });

    for (final wrong in [false, true]) {
      testWidgets('locked while a password is checked (wrong: $wrong): '
          'no further dialog', (t) async {
        final d = Desk();
        await d.pump(t);
        await d.unlock(t);
        await tapKey(t, 'nav-settings');
        await tapKey(t, 'change-password');
        d.vault.gate = Completer();
        await t.enterText(key('password'), wrong ? 'wrong password' : good);
        await t.testTextInput.receiveAction(TextInputAction.done);
        await t.pump();
        d.session.lock();
        d.vault.gate!.complete();
        await t.pumpAndSettle();
        expect(key('password'), findsNothing);
        expect(key('unlock'), findsOneWidget);
        expect(d.vault.password, good);
        expect(d.vault.opened, everyElement(everyElement(0)));
        // Unlocking is a request of its own.
        d.vault.gate = null;
        await tapKey(t, 'unlock');
        await enter(t, good);
        expect(key('balance'), findsOneWidget);
        await endApp(t);
      });
    }
  });

  testWidgets('another network: removed without the password, then restored', (
    t,
  ) async {
    final d = Desk();
    await StoredPendingStore(
      d.h.store,
      d.h.core.info.address,
      'ff' * 32,
    ).save([pending()]);
    d.h.store.values[keyChainTag] = 'ff' * 32;
    await d.pump(t);
    expect(d.session.blockCode, 'other_network');
    await tapKey(t, 'remove-wallet');
    await typeDelete(t);
    expect(d.session.stage, Stage.noWallet);
    await tapKey(t, 'restore');
    await typeWords(t);
    await choose(t, fresh);
    expect(d.session.stage, Stage.ready);
    expect(d.h.store.values[keyChainTag], 'aa' * 32);
    // As when the new network is accepted: signed for the old one, it can
    // never be included here.
    expect(d.session.tracker!.sends, isEmpty);
    await endApp(t);
  });

  testWidgets('a phone on another network is offered no removal', (t) async {
    final h = Harness();
    h.store.values[keyChainTag] = 'ff' * 32;
    await pumpApp(t, h);
    expect(key('switch-network'), findsOneWidget);
    expect(key('remove-wallet'), findsNothing);
    await endApp(t);
  });

  group('Settings', () {
    testWidgets('the password is changed after the old one', (t) async {
      final d = Desk();
      await d.pump(t);
      await d.unlock(t);
      await tapKey(t, 'nav-settings');
      await tapKey(t, 'change-password');
      expect(key('password-again'), findsNothing);
      await enter(t, good);
      expect(find.text(l.passwordChooseNote), findsOneWidget);
      await choose(t, fresh);
      expect(d.vault.password, fresh);
      expect(find.text(l.passwordChanged), findsOneWidget);
      expect(key('error'), findsNothing);
      await tapKey(t, 'change-password');
      await tapKey(t, 'password-cancel');
      expect(errorShown(t), l.errNotAuthenticated);
      expect(d.vault.password, fresh);
      await endApp(t);
    });

    testWidgets('the version, and the releases address to copy', (t) async {
      final d = Desk();
      await d.pump(t);
      await d.unlock(t);
      await tapKey(t, 'nav-settings');
      expect(find.text(appVersion), findsOneWidget);
      expect(
        find.text('https://github.com/qwid-org/qwid-node/releases'),
        findsOneWidget,
      );
      String? copied;
      t.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        SystemChannels.platform,
        (c) async {
          if (c.method == 'Clipboard.setData') {
            copied = (c.arguments as Map)['text'] as String;
          }
          return null;
        },
      );
      addTearDown(
        () => t.binding.defaultBinaryMessenger.setMockMethodCallHandler(
          SystemChannels.platform,
          null,
        ),
      );
      await tapKey(t, 'copy-releases');
      expect(copied, 'https://github.com/qwid-org/qwid-node/releases');
      expect(find.text(l.copied), findsOneWidget);
      await endApp(t);
    });

    test('the version is the one of pubspec.yaml', () {
      final version = RegExp(
        r'^version: ([0-9.]+)',
        multiLine: true,
      ).firstMatch(File('pubspec.yaml').readAsStringSync())!.group(1);
      expect(appVersion, version);
    });

    testWidgets('a removal that fails is shown there too', (t) async {
      final d = Desk();
      await d.pump(t);
      await d.unlock(t);
      await tapKey(t, 'nav-settings');
      d.vault.errors['clear'] = 'vault_fault';
      await tapKey(t, 'delete-wallet');
      await typeDelete(t);
      expect(errorShown(t), l.errVaultFault);
      expect(d.session.wallet, isNotNull);
      await endApp(t);
    });
  });

  testWidgets('a phone has none of it', (t) async {
    final h = Harness();
    await pumpApp(t, h);
    expect(
      find.byWidgetPredicate((w) => w is ButtonStyleButton),
      findsOneWidget,
    );
    expect(h.session.canForgetPassword, isFalse);
    await tapKey(t, 'unlock');
    await tapKey(t, 'settings');
    expect(find.byType(ListTile), findsNWidgets(4));
    for (final k in ['change-password', 'app-version', 'copy-releases']) {
      expect(key(k), findsNothing, reason: k);
    }
    await endApp(t);

    // A lost phrase: the locked screen first, and no removal by the words.
    final lost = Harness()..secrets.lost = true;
    await pumpApp(t, lost);
    expect(key('unlock'), findsOneWidget);
    await tapKey(t, 'unlock');
    await tapKey(t, 'reenter-phrase');
    expect(key('remove-wallet'), findsNothing);
    await endApp(t);

    // A phrase without a record: the start as it was.
    final left = Harness(withWallet: false);
    left.secrets.stored = Uint8List.fromList(FakeCore.phrase.codeUnits);
    await pumpApp(t, left);
    expect(key('create'), findsOneWidget);
    expect(key('restore'), findsOneWidget);
    await endApp(t);
  });

  testWidgets('sending asks over the review; cancelling sends nothing', (
    t,
  ) async {
    final d = Desk();
    await d.pump(t);
    await d.unlock(t);
    await tapKey(t, 'send');
    await t.enterText(key('recipient'), fakeAddressText(to));
    await t.enterText(key('amount'), '1.5');
    await tapKey(t, 'review');
    // Not settled: the screen shows its progress under the dialog.
    Future<void> confirm() async {
      await t.tap(key('confirm-send'));
      await t.pump();
      await t.pump(const Duration(seconds: 1));
    }

    await confirm();
    expect(find.text(l.signReason), findsOneWidget);
    expect(key('total-row'), findsOneWidget);
    await tapKey(t, 'password-cancel');
    expect(d.h.api.posted, isEmpty);
    expect(d.h.core.calls.where((c) => c.startsWith('transfer')), isEmpty);
    expect(errorShown(t), l.errNotAuthenticated);
    expect(key('confirm-send'), findsOneWidget);

    await confirm();
    await enter(t, good);
    expect(d.h.api.posted, hasLength(1));
    expect(key('done'), findsOneWidget);
    await endApp(t);
  });
}

/// Settings on a disk that is full while [full].
class _FullStore extends MemoryAppStore {
  bool full = false;
  @override
  Future<void> set(String key, String? value) async {
    if (full) throw const FileSystemException('no space');
    return super.set(key, value);
  }
}
