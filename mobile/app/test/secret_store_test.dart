import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/storage/secret_store.dart';

/// A vault that records what is asked of it, in order.
class FakeVault implements PhraseVault {
  FakeVault(this.log);
  final List<String> log;
  Uint8List? sealed;
  bool keyGone = false;
  bool allow = true;

  /// Fails the n-th open (1-based) as a crash would: nothing returned.
  int? failOpenAt;
  int opens = 0;

  /// The stored ciphertext no longer opens under the key (a key made anew
  /// while an old ciphertext stayed): state says sealed, open says lost.
  bool stale = false;

  /// What a broken seal would store instead of the phrase.
  Uint8List? corrupt;

  @override
  Future<VaultState> state() async =>
      sealed == null ? VaultState.empty : (keyGone ? VaultState.lost : VaultState.sealed);

  @override
  Future<void> seal(Uint8List phrase, String reason) async {
    log.add('seal');
    if (!allow) throw const NotAuthenticated();
    sealed = corrupt ?? Uint8List.fromList(phrase);
    keyGone = false;
    stale = false;
  }

  @override
  Future<Uint8List> open(String reason) async {
    log.add('open');
    opens++;
    if (keyGone || stale) throw const PhraseLost();
    if (!allow) throw const NotAuthenticated();
    if (failOpenAt == opens) throw StateError('killed');
    return Uint8List.fromList(sealed!);
  }

  @override
  Future<void> clear() async {
    log.add('clear');
    sealed = null;
  }
}

class FakeLegacy implements LegacyPhrase {
  FakeLegacy(this.log, [this.value]);
  final List<String> log;
  Uint8List? value;
  bool broken = false;
  @override
  Future<Uint8List?> read() async {
    if (broken) throw StateError('legacy store unreadable');
    if (value != null) log.add('read v1');
    return value == null ? null : Uint8List.fromList(value!);
  }

  @override
  Future<void> delete() async {
    if (value != null) log.add('delete v1');
    value = null;
  }
}

Uint8List b(String s) => Uint8List.fromList(s.codeUnits);

void main() {
  late List<String> log;
  late FakeVault vault;
  late FakeLegacy legacy;
  late VaultSecretStore store;

  void make({String? v1}) {
    log = [];
    vault = FakeVault(log);
    legacy = FakeLegacy(log, v1 == null ? null : b(v1));
    store = VaultSecretStore(vault, legacy, (_) async {}, () async => true);
  }

  test('a phrase of the earlier app moves: read old, write new, read back and compare, only then delete old', () async {
    make(v1: 'old words');
    expect(await store.hasPhrase(), true);
    expect(await store.phraseLost(), false);
    log.clear();
    expect(await store.readPhrase('r'), b('old words'));
    expect(log, ['read v1', 'seal', 'open', 'delete v1']);
    expect(legacy.value, isNull);
    expect(vault.sealed, b('old words'));
  });

  test('interrupted after the new copy was written: the old one stays and the next read finishes the move', () async {
    make(v1: 'old words');
    vault.failOpenAt = 1;
    await expectLater(store.readPhrase('r'), throwsA(isA<StateError>()));
    expect(legacy.value, b('old words'), reason: 'the only verified copy is not deleted');
    expect(await store.hasPhrase(), true);
    // Both present now: the new one is read, and the old one deleted only after.
    log.clear();
    expect(await store.readPhrase('r'), b('old words'));
    expect(log, ['read v1', 'open', 'delete v1']);
  });

  test('the new copy does not read back as written: it is removed, the old one stays', () async {
    make(v1: 'old words');
    vault.corrupt = b('garbage');
    await expectLater(store.readPhrase('r'), throwsA(isA<VaultFault>()));
    expect(legacy.value, b('old words'));
    expect(vault.sealed, isNull);
  });

  test('the lock check refused while moving: nothing is deleted', () async {
    make(v1: 'old words');
    vault.allow = false;
    await expectLater(store.readPhrase('r'), throwsA(isA<NotAuthenticated>()));
    expect(legacy.value, b('old words'));
    expect(log.contains('delete v1'), false);
  });

  test('both present and the new one readable: it wins, the old one is deleted', () async {
    make(v1: 'older');
    vault.sealed = b('newer');
    expect(await store.readPhrase('r'), b('newer'));
    expect(legacy.value, isNull);
  });

  test('both present and the new key is gone: the old copy is moved again', () async {
    make(v1: 'old words');
    vault.sealed = b('x');
    vault.keyGone = true;
    expect(await store.phraseLost(), false, reason: 'the old copy still holds the phrase');
    expect(await store.readPhrase('r'), b('old words'));
    expect(vault.sealed, b('old words'));
    expect(legacy.value, isNull);
  });

  test('the key was destroyed (screen lock removed): the phrase is lost, and says so', () async {
    make();
    await store.savePhrase(b('words'), reason: 'r');
    vault.keyGone = true;
    expect(await store.hasPhrase(), true, reason: 'the wallet is still there');
    expect(await store.phraseLost(), true);
    await expectLater(store.readPhrase('r'), throwsA(isA<PhraseLost>()));
    // Entering the phrase again seals it under a new key.
    await store.savePhrase(b('words'), reason: 'r');
    expect(await store.phraseLost(), false);
    expect(await store.readPhrase('r'), b('words'));
  });

  test('saving a phrase replaces an old-format copy, after the new one is written', () async {
    make(v1: 'old words');
    log.clear();
    await store.savePhrase(b('new words'), reason: 'r');
    expect(log, ['seal', 'delete v1']);
    expect(await store.readPhrase('r'), b('new words'));
  });

  test('a save the lock check refuses keeps what was there', () async {
    make(v1: 'old words');
    vault.allow = false;
    await expectLater(store.savePhrase(b('new'), reason: 'r'), throwsA(isA<NotAuthenticated>()));
    expect(legacy.value, b('old words'));
  });

  test('a sealed copy that no longer opens, old copy present: the old copy is moved again', () async {
    make(v1: 'old words');
    vault.sealed = b('x');
    vault.stale = true;
    expect(await store.readPhrase('r'), b('old words'));
    expect(vault.sealed, b('old words'));
    expect(legacy.value, isNull);
  });

  test('a sealed copy that no longer opens and no old copy: lost', () async {
    make();
    vault.sealed = b('x');
    vault.stale = true;
    await expectLater(store.readPhrase('r'), throwsA(isA<PhraseLost>()));
  });

  test('the old store cannot be read at all: a good sealed phrase is still read', () async {
    make();
    await store.savePhrase(b('words'), reason: 'r');
    legacy.broken = true;
    expect(await store.hasPhrase(), true);
    expect(await store.phraseLost(), false);
    expect(await store.readPhrase('r'), b('words'));
  });

  test('nothing stored: no phrase, not lost; delete clears both', () async {
    make();
    expect(await store.hasPhrase(), false);
    expect(await store.phraseLost(), false);
    await expectLater(store.readPhrase('r'), throwsA(isA<PhraseLost>()));
    make(v1: 'old');
    vault.sealed = b('new');
    await store.delete();
    expect(await store.hasPhrase(), false);
  });
}
