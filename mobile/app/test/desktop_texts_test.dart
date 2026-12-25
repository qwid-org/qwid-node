// The desktop's texts, and what a desktop has or lacks beside the phone.
import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/core/ffi_core.dart';
import 'package:qwidchain/core/native_library.dart';
import 'package:qwidchain/l10n/app_localizations_en.dart';
import 'package:qwidchain/l10n/desktop_texts.dart';

import 'fakes.dart';
import 'screens/desktop_password_test.dart' show Desk, key;
import 'screens/pump.dart';

final phoneWords = RegExp(
  r'phone|screen lock|fingerprint|\bPIN\b|[Tt]ap |[Ss]can',
);

class _NoLibrary implements NativeLibrary {
  @override
  dynamic noSuchMethod(Invocation i) => throw StateError('not called');
}

void main() {
  test('every text that speaks of a phone has one for a computer', () {
    final texts = jsonDecode(
      File('lib/l10n/app_en.arb').readAsStringSync(),
    ) as Map<String, dynamic>;
    final source = File('lib/l10n/desktop_texts.dart').readAsStringSync();
    final overridden = {
      for (final m in RegExp(r'get (\w+) =>\s*([^;]*);').allMatches(source))
        m[1]!: m[2]!,
    };
    for (final MapEntry(key: k, value: v) in texts.entries) {
      if (k.startsWith('@') || !phoneWords.hasMatch('$v')) continue;
      expect(overridden, contains(k), reason: '$v');
    }
    expect(overridden, isNotEmpty);
    for (final MapEntry(key: k, value: v) in overridden.entries) {
      expect(texts, contains(k));
      expect(v, isNot(matches(phoneWords)), reason: k);
    }
  });

  testWidgets('a desktop shows its own texts', (t) async {
    final d = Desk(withWallet: false, vaultState: .empty);
    await d.pump(t);
    expect(find.text(DesktopTextsEn().welcomeBody), findsOne);
    expect(find.text(AppLocalizationsEn().welcomeBody), findsNothing);
    await endApp(t);
  });

  testWidgets('a phone shows the phone\'s', (t) async {
    await pumpApp(t, Harness(withWallet: false));
    expect(find.text(AppLocalizationsEn().welcomeBody), findsOne);
    await endApp(t);
  });

  testWidgets('a desktop has no scanner, a phone has', (t) async {
    final d = Desk();
    await d.pump(t);
    await d.unlock(t);
    await tapKey(t, 'send');
    expect(key('recipient'), findsOne);
    expect(key('scan'), findsNothing);
    await endApp(t);

    final h = Harness();
    await pumpApp(t, h);
    await tapKey(t, 'unlock');
    await tapKey(t, 'send');
    expect(key('scan'), findsOne);
    await endApp(t);
  });

  for (final (system, noted) in [
    (TargetPlatform.linux, true),
    (TargetPlatform.windows, false),
    (TargetPlatform.macOS, false),
  ]) {
    testWidgets('the words screens on $system', (t) async {
      debugDefaultTargetPlatformOverride = system;
      final d = Desk(withWallet: false, vaultState: .empty);
      await d.pump(t);
      final note = noted ? findsOne : findsNothing;
      await tapKey(t, 'create');
      expect(key('phrase-word-24'), findsOne);
      expect(find.text(DesktopTextsEn().noScreenshotBlock), note);
      await t.pageBack();
      await t.pumpAndSettle();
      await tapKey(t, 'restore');
      expect(key('no-screenshot-block'), note);
      await endApp(t);
      debugDefaultTargetPlatformOverride = null;
    });

    testWidgets('setSecure on $system', (t) async {
      const channel = MethodChannel('qwidchain/window');
      final calls = <Object?>[];
      final messenger = t.binding.defaultBinaryMessenger;
      messenger.setMockMethodCallHandler(channel, (c) async {
        calls.add((c.method, c.arguments));
        return null;
      });
      debugDefaultTargetPlatformOverride = system;
      final core = FfiQwidCore(_NoLibrary());
      await core.setSecure(true);
      await core.setSecure(false);
      expect(calls, noted ? [] : [('setSecure', true), ('setSecure', false)]);
      // A window without it does not stop the words screen.
      messenger.setMockMethodCallHandler(
        channel,
        (_) async => throw PlatformException(code: 'window'),
      );
      await core.setSecure(true);
      debugDefaultTargetPlatformOverride = null;
    });
  }
}
