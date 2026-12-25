// The desktop's SecretStore: the recovery words in a file sealed with a
// password. Its rules over a fake vault, what Session makes of its errors,
// and NativeVault over the real shared library.
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/core/native_library.dart';
import 'package:qwidchain/core/qwid_core.dart';
import 'package:qwidchain/l10n/app_localizations_en.dart';
import 'package:qwidchain/l10n/error_texts.dart';
import 'package:qwidchain/storage/password_store.dart';
import 'package:qwidchain/storage/secret_store.dart';
import 'package:qwidchain/wallet/session.dart';

import 'fakes.dart';

Uint8List bytesOf(String s) => Uint8List.fromList(utf8.encode(s));

const good = 'correct password';

/// The vault as the library behaves, without the file: it copies what it is
/// given, as NativeLibrary.call does, and never changes the caller's buffers.
class FakeVault implements VaultCalls {
  FileVaultState st = FileVaultState.sealed;
  String password = good;
  String words = FakeCore.phrase;

  /// Thrown by the method of this name instead of doing it.
  final Map<String, String> errors = {};
  final List<String> calls = [];

  /// Every words buffer [open] handed out.
  final List<Uint8List> opened = [];

  void _did(String method) {
    calls.add(method);
    final code = errors[method];
    if (code != null) throw CoreError(code);
  }

  void _check(Uint8List given) {
    if (utf8.decode(given) != password) throw CoreError('vault_password');
  }

  @override
  Future<FileVaultState> state() async {
    _did('state');
    return st;
  }

  @override
  Future<void> seal(Uint8List w, Uint8List p) async {
    _did('seal');
    if (p.length < 10) throw CoreError('password_short');
    words = utf8.decode(w);
    password = utf8.decode(p);
    st = FileVaultState.sealed;
  }

  @override
  Future<Uint8List> open(Uint8List p) async {
    _did('open');
    _check(p);
    final out = bytesOf(words);
    opened.add(out);
    return out;
  }

  @override
  Future<void> change(Uint8List old, Uint8List next) async {
    _did('change');
    if (next.length < 10) throw CoreError('password_short');
    _check(old);
    password = utf8.decode(next);
  }

  @override
  Future<void> clear() async {
    _did('clear');
    st = FileVaultState.empty;
  }
}

/// The user at the password prompt: types the answers in turn, null cancels.
class Prompts {
  Prompts(this.answers);
  final List<String?> answers;
  final List<PasswordPrompt> asked = [];
  final List<Uint8List> typed = [];

  Future<Uint8List?> ask(PasswordPrompt p) async {
    asked.add(p);
    final a = answers.removeAt(0);
    if (a == null) return null;
    final b = bytesOf(a);
    typed.add(b);
    return b;
  }

  List<(String, bool, bool)> get seen => [
    for (final p in asked) (p.reason, p.choose, p.wrong),
  ];

  void expectAllOverwritten() {
    expect(typed, isNotEmpty);
    for (final b in typed) {
      expect(b, everyElement(0), reason: 'a password left in memory');
    }
  }
}

(PasswordSecretStore, FakeVault, Prompts) store(List<String?> answers) {
  final vault = FakeVault();
  final prompts = Prompts(answers);
  return (PasswordSecretStore(vault, prompts.ask), vault, prompts);
}

Matcher coreError(String code) =>
    throwsA(isA<CoreError>().having((e) => e.code, 'code', code));
Matcher appError(String code) =>
    throwsA(isA<AppError>().having((e) => e.code, 'code', code));
final cancelled = throwsA(isA<NotAuthenticated>());
final lost = throwsA(isA<PhraseLost>());
final newer = throwsA(isA<VaultNewer>());

void main() {
  group('PasswordSecretStore', () {
    test(
      'readPhrase asks again after a wrong password, without limit',
      () async {
        final (s, vault, prompts) = store([
          for (var i = 0; i < 20; i++) 'wrong password $i',
          good,
        ]);
        expect(utf8.decode(await s.readPhrase('why')), FakeCore.phrase);
        expect(prompts.seen, [
          ('why', false, false),
          for (var i = 0; i < 20; i++) ('why', false, true),
        ]);
        prompts.expectAllOverwritten();
        // A later operation starts afresh.
        prompts.answers.add(good);
        await s.readPhrase('again');
        expect(prompts.seen.last, ('again', false, false));
      },
    );

    test('a cancelled prompt is NotAuthenticated', () async {
      final (s, vault, prompts) = store(['wrong password', null]);
      await expectLater(s.readPhrase('why'), cancelled);
      prompts.expectAllOverwritten();
      prompts.answers.add(null);
      await expectLater(s.authenticate('why'), cancelled);
    });

    test('any other error of opening ends it', () async {
      final (s, vault, prompts) = store([good]);
      vault.errors['open'] = 'vault_fault';
      await expectLater(s.readPhrase('why'), coreError('vault_fault'));
      expect(prompts.asked, hasLength(1));
      prompts.expectAllOverwritten();
    });

    test('authenticate opens the vault and overwrites the words', () async {
      final (s, vault, prompts) = store([good]);
      await s.authenticate('why');
      expect(vault.opened.single, isNotEmpty);
      expect(vault.opened.single, everyElement(0));
      prompts.expectAllOverwritten();
    });

    test('nothing stored or damaged: lost, without asking', () async {
      for (final st in [FileVaultState.empty, FileVaultState.unreadable]) {
        final (s, vault, prompts) = store([]);
        vault.st = st;
        await expectLater(s.readPhrase('r'), lost, reason: '$st');
        await expectLater(s.authenticate('r'), lost, reason: '$st');
        await expectLater(s.changePassword('r'), lost, reason: '$st');
        expect(prompts.asked, isEmpty);
      }
    });

    test('a file that vanishes while it is used is a lost phrase', () async {
      final (s, vault, prompts) = store([good, good]);
      vault.errors['open'] = 'vault_missing';
      await expectLater(s.readPhrase('r'), lost);
      vault.errors
        ..remove('open')
        ..['change'] = 'vault_missing';
      prompts.answers.add('another password');
      await expectLater(s.changePassword('r'), lost);
      prompts.expectAllOverwritten();
    });

    test('savePhrase asks for a new password and leaves the words', () async {
      final (s, vault, prompts) = store(['a new password']);
      vault.st = FileVaultState.empty;
      final words = bytesOf('one two');
      await s.savePhrase(words, reason: 'protect');
      expect(prompts.seen, [('protect', true, false)]);
      expect(vault.words, 'one two');
      expect(vault.password, 'a new password');
      expect(words, bytesOf('one two'));
      prompts.expectAllOverwritten();
    });

    test('a cancelled savePhrase seals nothing', () async {
      final (s, vault, prompts) = store([null]);
      final words = bytesOf('one two');
      await expectLater(s.savePhrase(words), cancelled);
      expect(vault.calls, isNot(contains('seal')));
      expect(words, bytesOf('one two'));
    });

    test('a too short new password is its own error', () async {
      final (s, vault, prompts) = store(['short', good, 'short']);
      await expectLater(
        s.savePhrase(bytesOf('one two')),
        coreError('password_short'),
      );
      await expectLater(s.changePassword('r'), coreError('password_short'));
      expect(vault.password, good);
      prompts.expectAllOverwritten();
    });

    test('phraseLost, hasPhrase and deviceLockSet', () async {
      final (s, vault, prompts) = store([]);
      for (final (st, has, isLost) in [
        (FileVaultState.empty, false, false),
        (FileVaultState.sealed, true, false),
        (FileVaultState.unreadable, true, true),
      ]) {
        vault.st = st;
        expect(await s.hasPhrase(), has, reason: '$st');
        expect(await s.phraseLost(), isLost, reason: '$st');
        expect(await s.deviceLockSet(), true);
      }
      expect(prompts.asked, isEmpty);
    });

    test('a newer vault is VaultNewer from every method, unasked', () async {
      final (s, vault, prompts) = store([]);
      vault.st = FileVaultState.newer;
      await expectLater(s.hasPhrase(), newer);
      await expectLater(s.phraseLost(), newer);
      await expectLater(s.readPhrase('r'), newer);
      await expectLater(s.authenticate('r'), newer);
      await expectLater(s.savePhrase(bytesOf('one two')), newer);
      await expectLater(s.changePassword('r'), newer);
      await expectLater(s.delete(), newer);
      expect(prompts.asked, isEmpty);
      expect(vault.calls.toSet(), {'state'});
    });

    test('vault_newer from a later call is VaultNewer too', () async {
      for (final (method, run) in [
        ('state', (PasswordSecretStore s) => s.hasPhrase()),
        ('seal', (PasswordSecretStore s) => s.savePhrase(bytesOf('one two'))),
        ('open', (PasswordSecretStore s) => s.readPhrase('r')),
        ('change', (PasswordSecretStore s) => s.changePassword('r')),
        ('clear', (PasswordSecretStore s) => s.delete()),
      ]) {
        final (s, vault, _) = store([good, 'another password']);
        vault.errors[method] = 'vault_newer';
        await expectLater(run(s), newer, reason: method);
      }
    });

    test('a file the system refuses to read is its own error', () async {
      final (s, vault, prompts) = store([]);
      vault.errors['state'] = 'vault_fault';
      await expectLater(s.hasPhrase(), coreError('vault_fault'));
      await expectLater(s.phraseLost(), coreError('vault_fault'));
      await expectLater(s.readPhrase('r'), coreError('vault_fault'));
      await expectLater(s.savePhrase(bytesOf('x')), coreError('vault_fault'));
      await expectLater(s.delete(), coreError('vault_fault'));
      expect(prompts.asked, isEmpty);
    });

    test('delete clears the vault', () async {
      final (s, vault, _) = store([]);
      await s.delete();
      expect(vault.calls.last, 'clear');
    });

    test('changePassword asks for the current one, then the new', () async {
      final (s, vault, prompts) = store([
        'wrong password',
        good,
        'another password',
      ]);
      await s.changePassword('change');
      expect(prompts.seen, [
        ('change', false, false),
        ('change', false, true),
        ('change', true, false),
      ]);
      expect(vault.password, 'another password');
      expect(vault.opened.single, everyElement(0));
      prompts.expectAllOverwritten();
    });

    test('a cancelled new password changes nothing', () async {
      final (s, vault, prompts) = store([good, null]);
      await expectLater(s.changePassword('r'), cancelled);
      expect(vault.calls, isNot(contains('change')));
      expect(vault.password, good);
      prompts.expectAllOverwritten();
    });
  });

  group('Session', () {
    Session sessionOver(Harness h, SecretStore secrets) => Session(
      Services(
        core: h.core,
        secrets: secrets,
        store: h.store,
        apiFor: h.services.apiFor,
        defaultApi: 'https://api.example',
        now: () => h.now,
      ),
    );

    test('a vault error at start-up blocks with its own reason', () async {
      final l = AppLocalizationsEn();
      for (final (method, code, text) in [
        ('state', 'vault_newer', l.errVaultNewer),
        ('state', 'vault_fault', l.errVaultFault),
      ]) {
        final (secrets, vault, prompts) = store([]);
        vault.errors[method] = code;
        final s = sessionOver(Harness(), secrets);
        await s.boot();
        expect(s.stage, Stage.blocked, reason: code);
        expect(s.blockCode, code);
        expect(s.phraseLost, false);
        expect(coreErrorText(l, s.blockCode), text);
        expect(prompts.asked, isEmpty);
      }
      final (secrets, vault, _) = store([]);
      vault.st = FileVaultState.newer;
      final s = sessionOver(Harness(), secrets);
      await s.boot();
      expect(s.blockCode, 'vault_newer');
    });

    test('creating a wallet over a newer vault says so', () async {
      final (secrets, vault, prompts) = store([]);
      vault.st = FileVaultState.newer;
      final s = sessionOver(Harness(withWallet: false), secrets);
      await s.boot();
      expect(s.stage, Stage.noWallet);
      await expectLater(
        s.adoptPhrase(FakeCore.phrase),
        appError('vault_newer'),
      );
      expect(prompts.asked, isEmpty);
    });

    test('a damaged vault is a lost phrase', () async {
      final (secrets, vault, _) = store([]);
      vault.st = FileVaultState.unreadable;
      final s = sessionOver(Harness(), secrets);
      await s.boot();
      expect(s.stage, Stage.locked);
      expect(s.phraseLost, true);
    });

    test("a phone's store that fails to answer does not block", () async {
      final h = Harness();
      final s = sessionOver(h, _FailingPhoneStore());
      await s.boot();
      expect(s.stage, Stage.locked);
      expect(s.phraseLost, false);
    });
  });

  test('the texts of the vault', () {
    final l = AppLocalizationsEn();
    expect(
      coreErrorText(l, 'vault_newer'),
      'This wallet was saved by a newer version of the program. Install the '
      'latest version.',
    );
    expect(
      coreErrorText(l, 'vault_password'),
      'Wrong password, or the wallet file is damaged.',
    );
    expect(coreErrorText(l, 'password_short'), 'Use at least 10 characters.');
    expect(
      coreErrorText(l, 'vault_fault'),
      'The wallet file could not be read or written. Check the disk and the '
      "file's access rights, then try again.",
    );
  });

  nativeVaultTests();
}

class _FailingPhoneStore extends FakeSecrets {
  @override
  Future<bool> phraseLost() async => throw const VaultFault();
}

/// NativeVault over the library mobile/build/bind-desktop.sh builds, under
/// the rule of ffi_core_test.dart.
void nativeVaultTests() {
  final built = File(
    Platform.isWindows
        ? 'native/windows/qwidcore.dll'
        : Platform.isMacOS
        ? 'native/macos/libqwidcore.dylib'
        : 'native/linux/libqwidcore.so',
  );
  if (!built.existsSync()) {
    final why =
        '${built.path} is not built: run mobile/build/bind-desktop.sh first';
    if (Platform.environment.containsKey('CI')) {
      test('the desktop core library is built', () => fail(why));
    } else {
      test('NativeVault', () {}, skip: why);
    }
    return;
  }

  test('NativeVault seals, opens, changes and clears a real vault', () async {
    final dir = Directory.systemTemp.createTempSync('qwid vault Łódź');
    addTearDown(() => dir.deleteSync(recursive: true));
    final vault = NativeVault(
      NativeLibrary(built.absolute.path),
      '${dir.path}/vault.json',
    );
    final words = bytesOf(FakeCore.phrase);

    expect(await vault.state(), FileVaultState.empty);
    await expectLater(vault.open(bytesOf(good)), coreError('vault_missing'));
    await expectLater(
      vault.seal(words, bytesOf('short')),
      coreError('password_short'),
    );
    await vault.seal(words, bytesOf(good));
    expect(await vault.state(), FileVaultState.sealed);
    expect(await vault.open(bytesOf(good)), words);
    await expectLater(
      vault.open(bytesOf('wrong password')),
      coreError('vault_password'),
    );

    await vault.change(bytesOf(good), bytesOf('another password'));
    await expectLater(vault.open(bytesOf(good)), coreError('vault_password'));
    expect(await vault.open(bytesOf('another password')), words);

    File('${dir.path}/vault.json').writeAsStringSync('{"version":99}');
    expect(await vault.state(), FileVaultState.newer);
    File('${dir.path}/vault.json').writeAsStringSync('damaged');
    expect(await vault.state(), FileVaultState.unreadable);

    await vault.clear();
    expect(await vault.state(), FileVaultState.empty);
    expect(dir.listSync(), isEmpty);
  });
}
