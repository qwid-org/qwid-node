import 'package:flutter/widgets.dart';

import '../desktop/services.dart' show publicApi;
import 'app_localizations.dart';
import 'app_localizations_en.dart';

/// The texts of the Windows, macOS and Linux program where they differ from
/// the phone's: a computer, a password instead of a screen lock, a mouse.
/// test/desktop_texts_test.dart finds a phone's text that is missing here.
class DesktopTextsEn extends AppLocalizationsEn {
  DesktopTextsEn() : super('en');

  @override
  String get welcomeEyebrow => 'Keys stay on this computer';
  @override
  String get welcomeBody =>
      'Your keys are created on this computer and never leave it.';
  @override
  String get phraseWarning =>
      'Write these 24 words down on paper, in order. Anyone who has them can '
      'spend your coins. If you lose this computer and the words, nobody can '
      'recover the wallet.';
  @override
  String get protectPhraseReason =>
      'Choose a password to protect the recovery phrase';

  @override
  String get apiAddressHint => publicApi;

  @override
  String get scanQr => '';
  @override
  String get errAddressChecksum =>
      'This address is mistyped: its checksum does not match. Check every '
      'character, or paste it again.';

  @override
  String get deleteWallet => 'Delete wallet from this computer';
  @override
  String get deleteWarning =>
      'This removes the keys from this computer. Without your recovery phrase '
      'the coins are lost for good. Type DELETE to confirm.';

  @override
  String get errNotAuthenticated =>
      'Nothing was done, because no password was entered.';
  @override
  String get errNoDeviceLock =>
      'Choose a password first. The wallet protects your recovery phrase '
      'with it.';
  @override
  String get errWalletExists =>
      'There is already a wallet on this computer. To use another one, delete '
      'it in Settings first.';
  @override
  String get errWalletMismatch =>
      'This recovery phrase does not give the keys of the wallet on this '
      'computer.';
  @override
  String get errSelftestLiboqs =>
      "This computer cannot run the wallet's signature library correctly. "
      'Nothing can be signed.';
  @override
  String get errSelftestVectors =>
      "The wallet's self-check failed on this computer. Nothing can be signed.";
  @override
  String get errStoreUnreadable =>
      "The program's settings file on this computer is damaged. Close the "
      'program, move the file qwidchain.json out of its folder and start the '
      'program again: it then finds your wallet and opens it with your '
      'password.';

  @override
  String get errPhraseLost =>
      'The file with your recovery phrase is missing or damaged. Your coins '
      'are safe. Enter your recovery phrase again.';
  @override
  String get phraseLostNotice =>
      'The file with your recovery phrase is missing or damaged. Click to '
      'enter the phrase again; until then the wallet cannot sign.';
  @override
  String get reenterBody =>
      'Enter the 24 words of this wallet and choose a new password. Your '
      'wallet and coins are untouched.';

  @override
  String get keyNoticeRefresh =>
      'The network changed its signature scheme. Click to prepare your '
      "wallet's keys for it.";
  @override
  String get keyNoticeSpare =>
      'The network paused the signature scheme of your key. Click to register '
      'your spare key and send again.';
  @override
  String get keyNoticeNewKey =>
      'The network uses a new signature scheme. Click to register your '
      "wallet's key for it.";
  @override
  String get keyNoticeStuck =>
      "This wallet cannot sign under the network's current signature scheme. "
      'Click for details.';
  @override
  String get keyRefreshBody =>
      'The network changed one of its signature schemes since this wallet last '
      'signed. Your recovery phrase gives a key for the new scheme too. '
      'Confirm with your password to prepare it. Nothing is sent, and your '
      'address does not change.';

  @override
  String get clockNote =>
      "This computer's clock differs from the server's by more than a minute. "
      'Set its date and time to automatic.';
}

class _DesktopDelegate extends LocalizationsDelegate<AppLocalizations> {
  const _DesktopDelegate();
  @override
  bool isSupported(Locale locale) => locale.languageCode == 'en';
  @override
  Future<AppLocalizations> load(Locale locale) async => DesktopTextsEn();
  @override
  bool shouldReload(_DesktopDelegate old) => false;
}

/// [AppLocalizations.localizationsDelegates] with the desktop's texts.
final List<LocalizationsDelegate<dynamic>> desktopTexts = [
  const _DesktopDelegate(),
  for (final d in AppLocalizations.localizationsDelegates)
    if (d is! LocalizationsDelegate<AppLocalizations>) d,
];
