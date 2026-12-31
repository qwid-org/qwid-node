// The wide layout: a navigation beside the phone's screens.
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/desktop/shell.dart';
import 'package:qwidchain/screens/contracts.dart';
import 'package:qwidchain/screens/history.dart';
import 'package:qwidchain/screens/home.dart';
import 'package:qwidchain/screens/receive.dart';
import 'package:qwidchain/screens/restore.dart';
import 'package:qwidchain/screens/send.dart';
import 'package:qwidchain/screens/settings.dart';
import 'package:qwidchain/screens/staking.dart';
import 'package:qwidchain/screens/unlock.dart';
import 'package:qwidchain/wallet/session.dart';

import '../fakes.dart';
import '../password_store_test.dart' show good;
import 'desktop_password_test.dart' show Desk, field, key;
import 'pump.dart';

final to = fakeAddressText('cd' * 20);

Future<void> sized(WidgetTester t, double w, double h) async {
  t.view.physicalSize = Size(w, h);
  await t.pumpAndSettle();
}

/// The open wallet at the first window's size.
Future<Desk> open(WidgetTester t, {KeyState keys = opened}) async {
  final d = Desk();
  d.h.api.keyState = keys;
  await d.pump(t);
  await sized(t, 1100, 760);
  await d.unlock(t);
  return d;
}

Future<void> press(WidgetTester t, LogicalKeyboardKey k) async {
  await t.sendKeyEvent(k);
  await t.pumpAndSettle();
}

bool selected(WidgetTester t, String entry) =>
    t
        .getSemantics(key('nav-$entry'))
        .flagsCollection
        .isSelected
        .toBoolOrNull() ??
    false;

bool entryEnabled(WidgetTester t, String entry) => t
    .widget<ButtonStyleButton>(
      find.descendant(
        of: key('nav-$entry'),
        matching: find.bySubtype<ButtonStyleButton>(),
      ),
    )
    .enabled;

/// A filled send form's review screen.
Future<void> review(WidgetTester t) async {
  await tapKey(t, 'nav-send');
  await t.enterText(key('recipient'), to);
  await t.enterText(key('amount'), '1');
  await tapKey(t, 'review');
}

/// Sends it with the password. A send under way never settles.
Future<void> confirm(WidgetTester t) async {
  await t.tap(key('confirm-send'));
  await t.pump();
  await t.pump(const Duration(milliseconds: 400));
  await t.enterText(key('password'), good);
  await t.testTextInput.receiveAction(TextInputAction.done);
  await t.pump();
  await t.pump(const Duration(milliseconds: 400));
}

void main() {
  testWidgets('every entry opens its screen', (t) async {
    final d = await open(t);
    for (final (entry, screen) in [
      ('send', SendScreen),
      ('receive', ReceiveScreen),
      ('staking', StakingScreen),
      ('contracts', ContractsScreen),
      ('history', HistoryScreen),
      ('settings', SettingsScreen),
      ('home', HomeScreen),
    ]) {
      await tapKey(t, 'nav-$entry');
      expect(find.byType(screen), findsOne, reason: entry);
      expect(t.getSize(find.byType(screen)).width, contentWidth);
      expect(selected(t, entry), isTrue, reason: entry);
    }
    // Home leaves out what the navigation has, but the two it is used for.
    for (final k in ['settings', 'lock', 'staking', 'contracts', 'history']) {
      expect(key(k), findsNothing);
    }
    await tapKey(t, 'send');
    expect(selected(t, 'send'), isTrue);
    await tapKey(t, 'nav-home');
    await tapKey(t, 'receive');
    expect(selected(t, 'receive'), isTrue);

    await tapKey(t, 'nav-lock');
    expect(d.session.stage, Stage.locked);
    expect(find.byType(DesktopShell), findsNothing);
    await endApp(t);
  });

  testWidgets('screens outside the open wallet keep to the column', (t) async {
    final d = Desk();
    await d.pump(t);
    await sized(t, 1600, 760);
    expect(t.getSize(find.byType(UnlockScreen)).width, contentWidth);
    await tapKey(t, 'forgot-password');
    expect(t.getSize(find.byType(RestoreScreen)).width, contentWidth);
    expect(t.getTopLeft(find.byType(RestoreScreen)).dx, 440);
    await endApp(t);
  });

  testWidgets('an entry replaces the screens above another', (t) async {
    await open(t);
    await review(t);
    await tapKey(t, 'nav-settings');
    expect(find.byType(SendScreen, skipOffstage: false), findsNothing);
    await tapKey(t, 'api-address');
    await tapKey(t, 'nav-settings');
    expect(key('api-field'), findsNothing);
    expect(find.byType(SettingsScreen), findsOne);
    await endApp(t);
  });

  testWidgets('a low window scrolls the navigation', (t) async {
    await open(t);
    await sized(t, 1000, 300);
    expect(t.takeException(), isNull);
    await t.ensureVisible(key('nav-lock'));
    await endApp(t);
  });

  testWidgets('a narrow window has the phone\'s layout', (t) async {
    await open(t);
    await sized(t, 899, 760);
    expect(find.byType(HomeScreen), findsOne);
    expect(key('nav-home'), findsNothing);
    for (final k in ['settings', 'lock', 'staking', 'contracts', 'send', 'receive']) {
      expect(key(k), findsOne);
    }
    await sized(t, 420, 640);
    expect(t.takeException(), isNull);
    await sized(t, 900, 760);
    expect(key('nav-home'), findsOne);
    expect(key('settings'), findsNothing);
    await endApp(t);
  });

  testWidgets('a phone has no navigation at any width', (t) async {
    await pumpApp(t, Harness());
    await tapKey(t, 'unlock');
    await sized(t, 2800, 1600);
    expect(find.byType(HomeScreen), findsOne);
    expect(find.byType(DesktopShell), findsNothing);
    expect(key('settings'), findsOne);
    await endApp(t);
  });

  testWidgets('what was typed stays when the window is resized', (t) async {
    await open(t);
    await tapKey(t, 'nav-send');
    await t.enterText(key('recipient'), to);
    // Its own entry again changes nothing either.
    await tapKey(t, 'nav-send');
    for (final w in [899.0, 1100.0]) {
      await sized(t, w, 760);
      expect(field(t, 'recipient').controller!.text, to);
    }
    await endApp(t);
  });

  testWidgets('after a payment Done shows Home and the form is empty', (
    t,
  ) async {
    final d = await open(t);
    await review(t);
    await confirm(t);
    await t.pumpAndSettle();
    expect(d.h.api.posted, hasLength(1));
    await tapKey(t, 'done');
    expect(find.byType(HomeScreen), findsOne);
    expect(selected(t, 'home'), isTrue);
    await tapKey(t, 'nav-send');
    expect(field(t, 'recipient').controller!.text, isEmpty);
    expect(field(t, 'amount').controller!.text, isEmpty);
    await endApp(t);
  });

  testWidgets('while a payment is sent nothing else opens', (t) async {
    // The account's activation is not confirmed: the send waits.
    final d = await open(t, keys: unopened);
    await review(t);
    await confirm(t);
    expect(d.session.sending, isTrue);
    for (final e in [...ShellEntry.values.map((e) => e.name), 'lock']) {
      expect(entryEnabled(t, e), isFalse, reason: e);
    }
    await t.sendKeyEvent(LogicalKeyboardKey.escape);
    await t.pump(const Duration(milliseconds: 400));
    expect(key('step'), findsOne);
    d.h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
    d.h.api.keyState = opened;
    await t.pumpAndSettle();
    expect(d.session.sending, isFalse);
    expect(entryEnabled(t, 'home'), isTrue);
    await endApp(t);
  });

  testWidgets('Esc goes one screen back', (t) async {
    await open(t);
    await review(t);
    expect(key('confirm-send'), findsOne);
    await press(t, LogicalKeyboardKey.escape);
    expect(key('review'), findsOne);
    await press(t, LogicalKeyboardKey.escape);
    expect(find.byType(HomeScreen), findsOne);
    await press(t, LogicalKeyboardKey.escape);
    expect(find.byType(HomeScreen), findsOne);
    await endApp(t);
  });

  testWidgets('Tab goes down the form and on to the navigation', (t) async {
    await open(t);
    await tapKey(t, 'nav-send');
    await t.tap(key('recipient'));
    await t.pump();
    bool has(String k) {
      final focus = FocusManager.instance.primaryFocus!.context!;
      var found = false;
      focus.visitAncestorElements((e) {
        found = e.widget.key == Key(k);
        return !found;
      });
      return found || focus.widget.key == Key(k);
    }

    expect(has('recipient'), isTrue);
    for (final k in ['amount', 'advanced', 'review']) {
      await press(t, LogicalKeyboardKey.tab);
      expect(has(k), isTrue, reason: k);
    }
    final seen = <String>[];
    for (var i = 0; i < 9; i++) {
      await press(t, LogicalKeyboardKey.tab);
      for (final e in [...ShellEntry.values.map((e) => e.name), 'lock']) {
        if (has('nav-$e')) seen.add(e);
      }
    }
    expect(seen, containsAllInOrder(['home', 'send', 'settings', 'lock']));
    await endApp(t);
  });
}
