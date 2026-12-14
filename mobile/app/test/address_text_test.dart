import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/l10n/app_localizations_en.dart';
import 'package:qwidchain/l10n/error_texts.dart';
import 'package:qwidchain/screens/send.dart';
import 'package:qwidchain/wallet/session.dart';

import 'fakes.dart';

final toHex = 'cd' * 20;

void main() {
  openingFeeTests();
  test('the fake address text is the real shape and round-trips', () {
    final t = fakeAddressText(toHex);
    expect(t.length, 42);
    expect(t.startsWith('qwd2'), true);
    expect(fakeParseAddress(t), toHex);
    expect(fakeKeyIdText(toHex).length, 45);
  });

  test('quote: a recipient is read as text, in capitals, or as 0x and hex - the same address', () async {
    final s = await Harness().ready();
    final text = fakeAddressText(toHex);
    for (final typed in [text, text.toUpperCase(), '0x$toHex', '  $text\n']) {
      final q = await s.quote(typed, '1');
      expect(q.to, toHex, reason: typed);
      expect(q.toText, text, reason: typed);
    }
  });

  test('quote: bare hex, a key id, a typo and a later version each have their own refusal', () async {
    final s = await Harness().ready();
    final text = fakeAddressText(toHex);
    Future<void> bad(String typed, String code) => expectLater(
      s.quote(typed, '1'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', code)),
      reason: typed,
    );
    await bad(toHex, 'address_bare_hex');
    await bad(fakeKeyIdText(toHex), 'address_key_id');
    await bad('${text.substring(0, 41)}q', 'address_checksum');
    await bad('qwd3${text.substring(4)}', 'address_version');
    await bad('nonsense', 'recipient_format');
    await bad('0x${'ab' * 20}', 'recipient_self');
  });

  test('a scanned code goes to the core as scanned: capitals and 0x are read, an old bare-hex QR is told so', () async {
    final s = await Harness().ready();
    final text = fakeAddressText(toHex);
    expect(scannedRecipient(' ${text.toUpperCase()}\n'), text.toUpperCase());
    expect((await s.quote(scannedRecipient(text.toUpperCase()), '1')).to, toHex);
    expect((await s.quote(scannedRecipient('0x$toHex'), '1')).to, toHex);
    await expectLater(
      s.quote(scannedRecipient(toHex), '1'),
      throwsA(isA<AppError>().having((e) => e.code, 'code', 'address_bare_hex')),
    );
  });

  test('the four address refusals have texts of their own, and none says "40 characters"', () {
    final l = AppLocalizationsEn();
    final texts = <String>{};
    for (final c in ['address_bare_hex', 'address_checksum', 'address_key_id', 'address_version']) {
      expect(knownErrorCodes, contains(c));
      final t = coreErrorText(l, c);
      expect(t, isNot(l.errRecipientFormat), reason: c);
      expect(t, isNot(contains(c)));
      texts.add(t);
    }
    expect(texts.length, 4);
    expect(l.errRecipientFormat, isNot(contains('40 characters')));
    expect(l.errRecipientFormat, contains('qwd2'));
  });

  test('the wallet shows its own address as text and keeps hex inside', () async {
    final h = Harness();
    final s = await h.ready();
    expect(s.wallet!.address, h.core.info.address);
    expect(s.addressText, fakeAddressText(h.core.info.address));
    expect(s.textOf(toHex), anyOf('0x$toHex', fakeAddressText(toHex)));
    await Future<void>.delayed(Duration.zero);
    expect(s.textOf(toHex), fakeAddressText(toHex), reason: 'resolved by the core');
  });
}

// Found by the device test: since protocol 3G-1 the key of an opening
// travels with its scheme's name (4 bytes of length and the name), which is
// priced like the key. The app's quote must be the fee the core signs, or
// [Session.send] refuses every activation.
void openingFeeTests() {
  test('the activation fee counts the scheme name that travels with the key', () {
    expect(Session.openingFeeFor(netInfo(), 10), 1258000, reason: 'Falcon-padded-512: 897 + 4 + 17 + 40 bytes');
    expect(Session.openingFeeFor(netInfo(primaryPaused: true), 10), 5262000, reason: 'MAYO-2: 4912 + 4 + 6 + 40 bytes');
  });
}
