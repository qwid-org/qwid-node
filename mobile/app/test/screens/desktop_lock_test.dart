// When a desktop locks by itself, what it takes off the screen, and what it
// does when it is told to close.
import 'dart:async';
import 'dart:ui' show AppExitResponse;

import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:qwidchain/api/api_client.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/app.dart';
import 'package:qwidchain/storage/app_store.dart';
import 'package:qwidchain/storage/password_store.dart';
import 'package:qwidchain/wallet/session.dart';

import '../fakes.dart';
import '../password_store_test.dart' show good;
import 'desktop_password_test.dart'
    show Desk, SlowApi, choose, codeOf, createAndConfirm, enter, key, l, to;
import 'pump.dart';

const second = Duration(seconds: 1);
const minute = Duration(minutes: 1);

/// The clock moves on by [time], then the app's timer ticks once.
Future<void> later(WidgetTester t, Harness h, Duration time) async {
  h.now = h.now.add(time);
  await t.pump(refreshEvery);
  await t.pumpAndSettle();
}

/// As [later], for screens that show a spinner.
Future<void> laterBusy(WidgetTester t, Harness h, Duration time) async {
  h.now = h.now.add(time);
  await t.pump(refreshEvery);
  await t.pump(second);
}

Future<Desk> unlocked(WidgetTester t) async {
  final d = Desk();
  await d.pump(t);
  await d.unlock(t);
  return d;
}

/// Sends 1 QWD from an account not activated yet: the send goes on until the
/// server shows the activation ([activated]).
Future<Desk> sending(WidgetTester t) async {
  final d = Desk();
  d.h.api.keyState = unopened;
  await d.pump(t);
  await d.unlock(t);
  await confirmSend(t);
  await t.enterText(key('password'), good);
  await t.testTextInput.receiveAction(TextInputAction.done);
  await t.pump(second);
  await t.pump(second);
  expect(d.h.core.calls, ['open', 'opening @100']);
  expect(d.session.sending, isTrue);
  return d;
}

Future<void> confirmSend(WidgetTester t) async {
  await tapKey(t, 'send');
  await t.enterText(key('recipient'), fakeAddressText(to));
  await t.enterText(key('amount'), '1');
  await tapKey(t, 'review');
  // Not settled: the screen shows its progress under the dialog.
  await t.tap(key('confirm-send'));
  await t.pump();
  await t.pump(second);
}

void activated(Desk d) {
  d.h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
  d.h.api.keyState = opened;
}

Iterable<String> transfers(Desk d) =>
    d.h.core.calls.where((c) => c.startsWith('transfer'));

void state(WidgetTester t, List<AppLifecycleState> states) =>
    states.forEach(t.binding.handleAppLifecycleStateChanged);

/// What Flutter's engines send when a desktop window is minimised, and when it
/// comes back.
void minimise(WidgetTester t) =>
    state(t, [AppLifecycleState.inactive, AppLifecycleState.hidden]);
void restoreWindow(WidgetTester t) =>
    state(t, [AppLifecycleState.inactive, AppLifecycleState.resumed]);

Future<TestPointer> mouse(WidgetTester t) async {
  final p = TestPointer(1, PointerDeviceKind.mouse);
  await t.sendEventToBinding(p.hover(const Offset(300, 300)));
  return p;
}

void main() {
  test('five minutes', () => expect(desktopIdleLock, minute * 5));

  group('no input', () {
    testWidgets('for five minutes locks', (t) async {
      final d = await unlocked(t);
      await later(t, d.h, desktopIdleLock - second);
      expect(d.session.stage, Stage.ready);
      await later(t, d.h, second);
      expect(d.session.stage, Stage.locked);
      expect(key('unlock'), findsOneWidget);
      await d.unlock(t);
      await later(t, d.h, minute);
      expect(d.session.stage, Stage.ready);
      await endApp(t);
    });

    final inputs = <String, Future<void> Function(WidgetTester, TestPointer)>{
      'a key': (t, _) => t.sendKeyEvent(LogicalKeyboardKey.shiftLeft),
      'a mouse move': (t, p) =>
          t.sendEventToBinding(p.hover(p.location! + const Offset(1, 0))),
      'scrolling': (t, p) =>
          t.sendEventToBinding(p.scroll(const Offset(0, 20))),
      'a click': (t, p) async {
        // Dragged away, so that it opens and closes nothing.
        await t.sendEventToBinding(p.down(const Offset(300, 300)));
        await t.sendEventToBinding(p.move(const Offset(400, 300)));
        await t.sendEventToBinding(p.up());
      },
      'two fingers on a touch pad': (t, _) async {
        final pad = TestPointer(2, PointerDeviceKind.trackpad);
        await t.sendEventToBinding(pad.panZoomStart(const Offset(300, 300)));
        await t.sendEventToBinding(pad.panZoomEnd());
      },
    };
    for (final MapEntry(key: name, value: act) in inputs.entries) {
      testWidgets('$name starts the time again, on every screen', (t) async {
        final d = await unlocked(t);
        final p = await mouse(t);
        for (final open in [
          () async {},
          () => tapKey(t, 'nav-settings'),
          () => tapKey(t, 'change-password'), // a dialog
        ]) {
          await open();
          await later(t, d.h, desktopIdleLock - second);
          await act(t, p);
          await later(t, d.h, desktopIdleLock - second);
          expect(d.session.stage, Stage.ready);
        }
        expect(key('password'), findsOneWidget);
        await later(t, d.h, second);
        expect(d.session.stage, Stage.locked);
        await endApp(t);
      });
    }

    testWidgets('what no hand did is no input', (t) async {
      final d = await unlocked(t);
      final p = await mouse(t);
      await later(t, d.h, desktopIdleLock - second);
      // Windows repeats the last position when windows change under the mouse.
      await t.sendEventToBinding(p.hover(const Offset(300, 300)));
      HardwareKeyboard.instance.handleKeyEvent(
        const KeyDownEvent(
          physicalKey: PhysicalKeyboardKey.shiftLeft,
          logicalKey: LogicalKeyboardKey.shiftLeft,
          timeStamp: Duration.zero,
          synthesized: true,
        ),
      );
      await later(t, d.h, second);
      expect(d.session.stage, Stage.locked);
      HardwareKeyboard.instance.clearState();
      await endApp(t);
    });

    testWidgets('eight hours of sleep lock at the next tick', (t) async {
      final d = await unlocked(t);
      await later(t, d.h, const Duration(hours: 8));
      expect(d.session.stage, Stage.locked);
      await endApp(t);
    });

    for (final byKey in [true, false]) {
      testWidgets('after a sleep the first ${byKey ? 'key' : 'click'} locks '
          'and does nothing else', (t) async {
        final d = await unlocked(t);
        if (byKey) {
          await tapKey(t, 'nav-settings');
          Focus.of(t.element(find.text(l.keyStatusTitle))).requestFocus();
          await t.pump();
        }
        d.h.now = d.h.now.add(const Duration(hours: 8));
        if (byKey) {
          await t.sendKeyEvent(LogicalKeyboardKey.enter);
        } else {
          await t.tap(key('send'));
        }
        expect(d.session.stage, Stage.locked);
        await t.pumpAndSettle();
        expect(key('unlock'), findsOneWidget);
        expect(find.text(l.keyStatusTitle), findsNothing);
        expect(key('recipient'), findsNothing);
        await endApp(t);
      });
    }

    testWidgets('a clock set back does not keep it open', (t) async {
      final d = await unlocked(t);
      await later(t, d.h, minute * 3);
      d.h.now = d.h.now.subtract(const Duration(days: 1));
      await later(t, d.h, Duration.zero);
      await later(t, d.h, minute * 3);
      expect(d.session.stage, Stage.locked);
      await endApp(t);
    });

    testWidgets('typing a password is input; an idle dialog closes', (t) async {
      final d = await unlocked(t);
      await tapKey(t, 'nav-settings');
      await tapKey(t, 'change-password');
      await later(t, d.h, minute * 4);
      await t.sendKeyEvent(LogicalKeyboardKey.keyA);
      await later(t, d.h, minute * 4);
      expect(key('password'), findsOneWidget);
      await later(t, d.h, minute);
      expect(key('password'), findsNothing);
      expect(key('unlock'), findsOneWidget);
      expect(d.vault.writes, isEmpty);
      await endApp(t);
    });

    testWidgets('the words shown from Settings disappear', (t) async {
      final d = await unlocked(t);
      await tapKey(t, 'nav-settings');
      await tapKey(t, 'show-phrase');
      await enter(t, good);
      expect(key('phrase-word-1'), findsOneWidget);
      await later(t, d.h, desktopIdleLock);
      expect(key('phrase-word-1'), findsNothing);
      expect(key('unlock'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('a phone never locks by it', (t) async {
      final h = Harness();
      await h.ready();
      await t.pumpWidget(QwidChainApp(h.session));
      await t.pumpAndSettle();
      await h.session.unlock('r');
      await later(t, h, const Duration(hours: 8));
      expect(h.session.stage, Stage.ready);
      await endApp(t);
    });
  });

  group('a window that is not in front', () {
    testWidgets('minimised for two minutes: locked, still minimised', (
      t,
    ) async {
      final d = await unlocked(t);
      minimise(t);
      await later(t, d.h, backgroundLock - second);
      expect(d.session.stage, Stage.ready);
      await later(t, d.h, second);
      expect(d.session.stage, Stage.locked);
      restoreWindow(t);
      await t.pumpAndSettle();
      expect(key('unlock'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('back after two minutes: locked before the next tick', (
      t,
    ) async {
      final d = await unlocked(t);
      minimise(t);
      d.h.now = d.h.now.add(backgroundLock);
      state(t, [AppLifecycleState.inactive]);
      expect(d.session.stage, Stage.locked);
      restoreWindow(t);
      await t.pumpAndSettle();
      await endApp(t);
    });

    testWidgets('minimised with the clock set back: locked all the same', (
      t,
    ) async {
      final d = await unlocked(t);
      minimise(t);
      await later(t, d.h, minute);
      d.h.now = d.h.now.subtract(const Duration(days: 1));
      await later(t, d.h, Duration.zero);
      await later(t, d.h, minute);
      expect(d.session.stage, Stage.locked);
      restoreWindow(t);
      await endApp(t);
    });

    testWidgets('only without the focus, or visible again: not locked', (
      t,
    ) async {
      final d = await unlocked(t);
      state(t, [AppLifecycleState.inactive]);
      await later(t, d.h, minute * 3);
      expect(d.session.stage, Stage.ready);
      state(t, [AppLifecycleState.hidden]);
      await later(t, d.h, minute);
      // Seen again, the focus still elsewhere.
      state(t, [AppLifecycleState.inactive]);
      await later(t, d.h, second * 50);
      expect(d.session.stage, Stage.ready);
      restoreWindow(t);
      await endApp(t);
    });
  });

  group('a send', () {
    testWidgets('is not cut by the idle time; the lock follows it', (t) async {
      final d = await sending(t);
      final p = await mouse(t);
      // While the server is slow, as the send's own wait is the shorter one.
      d.api.gate = Completer();
      await t.pump(const Duration(seconds: 5));
      await laterBusy(t, d.h, desktopIdleLock);
      expect(d.session.stage, Stage.ready);
      expect(d.session.sending, isTrue);
      // The lock is owed, whoever moves the mouse now.
      await t.sendEventToBinding(p.hover(const Offset(301, 300)));
      expect(d.session.stage, Stage.ready);
      activated(d);
      d.api.gate!.complete();
      d.api.gate = null;
      await t.pump(second);
      await t.pump(second);
      expect(transfers(d), hasLength(1));
      expect(d.session.sending, isFalse);
      await later(t, d.h, Duration.zero);
      expect(d.session.stage, Stage.locked);
      await endApp(t);
    });

    testWidgets('finishes while the window is minimised, then it locks', (
      t,
    ) async {
      final d = await sending(t);
      minimise(t);
      activated(d);
      await laterBusy(t, d.h, second * 10);
      expect(transfers(d), hasLength(1));
      expect(d.h.api.posted, hasLength(2));
      expect(d.h.core.open, isFalse);
      expect(d.session.stage, Stage.ready);
      await laterBusy(t, d.h, backgroundLock);
      expect(d.session.stage, Stage.locked);
      restoreWindow(t);
      await endApp(t);
    });

    testWidgets('that only waits for the password is locked away', (t) async {
      final d = await unlocked(t);
      await confirmSend(t);
      expect(key('password'), findsOneWidget);
      expect(d.session.sending, isFalse);
      await laterBusy(t, d.h, desktopIdleLock);
      await t.pumpAndSettle();
      expect(d.session.stage, Stage.locked);
      expect(key('password'), findsNothing);
      expect(d.h.core.calls, isEmpty);
      expect(d.h.api.posted, isEmpty);
      await endApp(t);
    });

    testWidgets('ends its wait though the clock was set back', (t) async {
      final d = await sending(t);
      d.h.now = d.h.now.subtract(const Duration(days: 1));
      for (var i = 0; i < 38; i++) {
        d.h.now = d.h.now.add(const Duration(seconds: 5));
        await t.pump(const Duration(seconds: 5));
      }
      expect(d.session.sending, isFalse);
      expect(d.h.core.open, isFalse);
      expect(transfers(d), isEmpty);
      await endApp(t);
    });

    test('recorded and abandoned before its first post: the same bytes '
        'again, and no new signature', () async {
      final d = Desk();
      Session start(ApiClient api) => Session(
        Services(
          core: d.h.core,
          secrets: PasswordSecretStore(d.vault, (_) async => _typed()),
          store: d.h.store,
          apiFor: (_) => api,
          defaultApi: 'https://api.example',
          desktop: true,
          now: () => d.h.now,
          random: d.h.services.random,
        ),
      );
      // The program ends in the middle of the first post.
      final api = _DeadApi(d.h.api);
      final dying = start(api);
      await dying.boot();
      await dying.unlock('r');
      final q = await dying.quote(fakeAddressText(to), '1');
      unawaited(dying.send(q, 'r').then((_) {}, onError: (_) {}));
      await pumpEventQueue();
      final bytes = api.tried!;
      expect(d.h.api.posted, isEmpty);
      expect(
        d.h.store.values['$keyPending.${dying.wallet!.address}.${'aa' * 32}'],
        isNotNull,
      );

      final next = start(d.h.api);
      await next.boot();
      d.h.core.calls.clear();
      await next.unlock('r');
      expect(d.h.api.posted, [bytes]);
      final again = await next.quote(fakeAddressText(to), '1');
      expect(again.canSend, isFalse);
      expect(await codeOf(next.send(again, 'r')), 'unresolved_same');
      expect(await codeOf(next.send(q, 'r')), 'unresolved_same');
      expect(d.h.core.calls, isEmpty);
    });
  });

  group('words on the screen without an open wallet', () {
    Future<Desk> start(WidgetTester t, {bool withWallet = false}) async {
      final d = Desk(
        withWallet: withWallet,
        vaultState: withWallet ? FileVaultState.sealed : FileVaultState.empty,
      );
      await d.pump(t);
      return d;
    }

    testWidgets('created ones leave after five minutes', (t) async {
      final d = await start(t);
      await tapKey(t, 'create');
      await later(t, d.h, minute * 4);
      expect(key('phrase-word-1'), findsOneWidget);
      await later(t, d.h, minute);
      expect(key('phrase-word-1'), findsNothing);
      expect(key('create'), findsOneWidget);
      // Done once, not at every tick.
      await tapKey(t, 'create');
      await later(t, d.h, minute * 4);
      expect(key('phrase-word-1'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('a phone keeps them', (t) async {
      final h = Harness(withWallet: false);
      await pumpApp(t, h);
      await tapKey(t, 'create');
      await later(t, h, const Duration(hours: 8));
      expect(key('phrase-word-1'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('typed ones leave too, minimised only after five', (t) async {
      final d = await start(t);
      await tapKey(t, 'restore');
      await t.enterText(key('restore-field'), FakeCore.phrase);
      minimise(t);
      await later(t, d.h, minute * 3);
      restoreWindow(t);
      await t.pumpAndSettle();
      expect(find.text(FakeCore.phrase), findsOneWidget);
      await later(t, d.h, minute * 2);
      expect(find.text(FakeCore.phrase), findsNothing);
      expect(key('restore'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('left at the new password: nothing is sealed', (t) async {
      final d = await start(t);
      await createAndConfirm(t);
      await tapKey(t, 'confirm-continue');
      expect(key('password-again'), findsOneWidget);
      await later(t, d.h, desktopIdleLock);
      expect(key('password-again'), findsNothing);
      expect(key('create'), findsOneWidget);
      expect(d.vault.writes, isEmpty);
      await endApp(t);
    });

    testWidgets('left while the server is slow: no password is asked later', (
      t,
    ) async {
      final d = await start(t);
      await createAndConfirm(t);
      d.api.gate = Completer();
      await t.tap(key('confirm-continue'));
      await laterBusy(t, d.h, desktopIdleLock);
      d.api.gate!.complete();
      await t.pumpAndSettle();
      expect(key('create'), findsOneWidget);
      expect(key('password'), findsNothing);
      expect(d.vault.writes, isEmpty);
      await endApp(t);
    });

    testWidgets('being sealed just then: the wallet is kept, then locked', (
      t,
    ) async {
      final d = await start(t);
      await createAndConfirm(t);
      await tapKey(t, 'confirm-continue');
      d.vault.gate = Completer();
      await t.enterText(key('password'), 'a new password');
      await t.enterText(key('password-again'), 'a new password');
      await t.pump();
      await t.tap(key('password-ok'));
      await laterBusy(t, d.h, const Duration(hours: 8));
      d.vault.gate!.complete();
      await t.pumpAndSettle();
      expect(d.session.stage, Stage.ready);
      expect(d.h.store.values[keyWallet], isNotNull);
      await later(t, d.h, Duration.zero);
      expect(d.session.stage, Stage.locked);
      await endApp(t);
    });

    testWidgets('typed for a forgotten password', (t) async {
      final d = await start(t, withWallet: true);
      await tapKey(t, 'forgot-password');
      await t.enterText(key('restore-field'), FakeCore.phrase);
      await later(t, d.h, desktopIdleLock);
      expect(find.text(FakeCore.phrase), findsNothing);
      expect(key('unlock'), findsOneWidget);
      await endApp(t);
    });

    testWidgets('typed on the first screen, as the vault is lost', (t) async {
      final d = Desk(vaultState: FileVaultState.unreadable);
      await d.pump(t);
      await t.enterText(key('restore-field'), FakeCore.phrase);
      await later(t, d.h, desktopIdleLock);
      expect(find.text(FakeCore.phrase), findsNothing);
      expect(key('restore-field'), findsOneWidget);
      expect(d.h.core.secure, isTrue);
      // Entered anew they open the wallet.
      await t.enterText(key('restore-field'), FakeCore.phrase);
      await tapKey(t, 'restore-action');
      await choose(t, 'a new password');
      expect(d.session.stage, Stage.ready);
      await endApp(t);
    });

    testWidgets('an idle password dialog of the locked screen closes', (
      t,
    ) async {
      final d = await start(t, withWallet: true);
      await tapKey(t, 'unlock');
      await later(t, d.h, desktopIdleLock);
      expect(key('password'), findsNothing);
      await d.unlock(t);
      await endApp(t);
    });
  });

  group('told to close', () {
    Future<AppExitResponse> ask(WidgetTester t) =>
        t.binding.handleRequestAppExit();

    testWidgets('while a payment is sent: no, and why, once', (t) async {
      final d = await sending(t);
      final closes = d.h.core.closes;
      for (var i = 0; i < 3; i++) {
        expect(await ask(t), AppExitResponse.cancel);
        await t.pump(const Duration(milliseconds: 400));
      }
      await t.pump(second);
      const said = 'A payment is being sent. Wait until it finishes.';
      expect(find.text(said), findsOneWidget);
      expect(d.h.core.closes, closes);
      expect(d.h.core.open, isTrue);
      await t.pump(const Duration(seconds: 5));
      await t.pump(second);
      expect(find.text(said), findsNothing, reason: 'none waited behind it');
      activated(d);
      await t.pump(const Duration(seconds: 5));
      await t.pumpAndSettle();
      expect(transfers(d), hasLength(1));
      expect(await ask(t), AppExitResponse.exit);
      await endApp(t);
    });

    testWidgets('otherwise the wallet is closed once, then yes', (t) async {
      final d = await unlocked(t);
      d.h.core.closes = 0;
      final hold = Completer<void>();
      d.h.core.onClose = () => hold.future;
      final answers = <AppExitResponse>[];
      unawaited(ask(t).then(answers.add));
      unawaited(ask(t).then(answers.add));
      await t.pump(second);
      expect(answers, isEmpty);
      hold.complete();
      await t.pump();
      expect(answers, [AppExitResponse.exit, AppExitResponse.exit]);
      expect(d.h.core.closes, 1);
      await endApp(t);
    });

    testWidgets('also when closing the wallet fails', (t) async {
      final d = await unlocked(t);
      d.h.core.onClose = () async => throw StateError('no');
      expect(await ask(t), AppExitResponse.exit);
      await endApp(t);
    });

    testWidgets('also when closing the wallet hangs', (t) async {
      final d = await unlocked(t);
      d.h.core.onClose = () => Completer<void>().future;
      AppExitResponse? answer;
      unawaited(ask(t).then((a) => answer = a));
      await t.pump(const Duration(seconds: 9));
      expect(answer, isNull);
      await t.pump(second);
      expect(answer, AppExitResponse.exit);
      await endApp(t);
    });

    testWidgets('waits for what the vault is doing', (t) async {
      final d = await unlocked(t);
      await tapKey(t, 'nav-settings');
      await tapKey(t, 'change-password');
      d.vault.gate = Completer();
      await t.enterText(key('password'), good);
      await t.testTextInput.receiveAction(TextInputAction.done);
      await t.pump();
      AppExitResponse? answer;
      unawaited(ask(t).then((a) => answer = a));
      await t.pump(const Duration(seconds: 5));
      expect(answer, isNull);
      d.vault.gate!.complete();
      await t.pump();
      await t.pump();
      expect(answer, AppExitResponse.exit);
      await endApp(t);
    });

    testWidgets('at the password of a send: yes, and nothing is signed', (
      t,
    ) async {
      final d = await unlocked(t);
      await confirmSend(t);
      final hold = Completer<void>();
      d.h.core.onClose = () => hold.future;
      AppExitResponse? answer;
      unawaited(ask(t).then((a) => answer = a));
      await t.pump();
      await t.enterText(key('password'), good);
      await t.testTextInput.receiveAction(TextInputAction.done);
      await t.pump(second);
      // Begun while the program is closing.
      final late = codeOf(d.session.ensureKeys('r'));
      await t.pump();
      hold.complete();
      await t.pump(second);
      expect(await late, 'not_authenticated');
      expect(answer, AppExitResponse.exit);
      expect(d.h.core.calls, isEmpty);
      expect(d.h.api.posted, isEmpty);
      await endApp(t);
    });

    testWidgets('a phone is not asked about', (t) async {
      final h = Harness();
      await pumpApp(t, h);
      h.core.closes = 0;
      expect(await ask(t), AppExitResponse.exit);
      expect(h.core.closes, 0);
      await endApp(t);
    });
  });
}

Uint8List _typed() => Uint8List.fromList(good.codeUnits);

/// Never answers a post.
class _DeadApi extends SlowApi {
  _DeadApi(super.api);
  Uint8List? tried;
  @override
  Future<SubmitResult> submit(Uint8List bytes) {
    tried = bytes;
    return Completer<SubmitResult>().future;
  }
}
