import 'dart:io';

import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/app.dart';
import 'package:qwidchain/l10n/app_localizations.dart';
import 'package:qwidchain/l10n/app_localizations_en.dart';
import 'package:qwidchain/l10n/error_texts.dart';

import 'fakes.dart';

/// A second language, as a new app_<code>.arb would generate it.
class _TestLanguage extends AppLocalizationsEn {
  _TestLanguage() : super('pl');
  @override
  String get welcomeTitle => 'TWOJ PORTFEL QWD';
  @override
  String get createWallet => 'UTWORZ';
}

class _TestDelegate extends LocalizationsDelegate<AppLocalizations> {
  const _TestDelegate();
  @override
  bool isSupported(Locale locale) => true;
  @override
  Future<AppLocalizations> load(Locale locale) async => locale.languageCode == 'pl' ? _TestLanguage() : AppLocalizationsEn();
  @override
  bool shouldReload(_TestDelegate old) => false;
}

void main() {
  final l = AppLocalizationsEn();

  test('noLiteralTextInScreens', () {
    final literal = [
      // A literal that starts with an interpolation or a sign is a value, not text.
      RegExp(r'''\bText\(\s*['"](?![$−])'''),
      RegExp(r'''(labelText|hintText|helperText|title|tooltip|label|semanticLabel|message|content):\s*['"]'''),
      RegExp(r'''SnackBar\(content:\s*Text\(\s*['"]'''),
    ];
    final files = [...Directory('lib/screens').listSync(), File('lib/app.dart')].whereType<File>();
    expect(files.length, greaterThan(10));
    for (final f in files) {
      final src = f.readAsStringSync();
      for (final re in literal) {
        expect(re.firstMatch(src)?.group(0), isNull, reason: '${f.path} shows text that is not in app_en.arb');
      }
    }
  });

  test('everyRefusalReasonHasText', () {
    // docs/api-v1.md, POST /v1/transactions.
    const reasons = ['pool_full', 'insufficient_funds', 'height_window', 'not_verified', 'banned', 'hold_fee', 'stake_rule', 'busy', 'refused'];
    for (final r in reasons) {
      expect(knownRefusalReasons, contains(r));
      if (r != 'refused') expect(refusalText(l, r), isNot(l.refRefused), reason: r);
      if (r.contains('_')) expect(refusalText(l, r), isNot(contains(r)));
    }
  });

  test('every code of the Go core has a text of its own', () {
    final src = File('../core/encoding.go').readAsStringSync();
    final codes = RegExp(r'Code\s*=\s*"([a-z_]+)"').allMatches(src).map((m) => m.group(1)!).toSet();
    expect(codes.length, greaterThan(10));
    for (final c in codes.where((c) => c != 'internal')) {
      expect(coreErrorText(l, c), isNot(l.errGeneric), reason: 'no text for the core code $c');
    }
    for (final c in knownErrorCodes) {
      expect(coreErrorText(l, c), isNot(l.errGeneric), reason: c);
    }
  });

  test('unknownCodeGetsGenericText', () {
    expect(coreErrorText(l, 'some_new_code'), l.errGeneric);
    expect(coreErrorText(l, 'internal'), l.errGeneric);
    expect(refusalText(l, 'some_new_reason'), l.refRefused);
  });

  testWidgets('another language file changes what the app shows', (t) async {
    final h = Harness(withWallet: false);
    await t.pumpWidget(QwidChainApp(
      h.session,
      locale: const Locale('pl'),
      locales: const [Locale('en'), Locale('pl')],
      delegates: [const _TestDelegate(), ...AppLocalizations.localizationsDelegates.where((d) => d != AppLocalizations.delegate)],
    ));
    await t.pumpAndSettle();
    expect(find.text('TWOJ PORTFEL QWD'), findsOneWidget);
    expect(find.text('UTWORZ'), findsOneWidget);
    expect(find.text(l.welcomeTitle), findsNothing);
    await t.pumpWidget(const SizedBox());
  });

  test('the app takes its languages from the generated list', () {
    final src = File('lib/app.dart').readAsStringSync();
    expect(src, contains('AppLocalizations.supportedLocales'));
    expect(src, contains('AppLocalizations.localizationsDelegates'));
  });
}
