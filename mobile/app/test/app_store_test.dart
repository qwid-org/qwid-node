import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/storage/app_store.dart';

void main() {
  late Directory dir;
  setUp(() => dir = Directory.systemTemp.createTempSync('qwidstore'));
  tearDown(() => dir.deleteSync(recursive: true));

  test('overlapping writes all land', () async {
    final s = FileAppStore(File('${dir.path}/s.json'));
    await Future.wait([for (var i = 0; i < 100; i++) s.set('k$i', 'v$i')]);
    final again = FileAppStore(File('${dir.path}/s.json'));
    for (var i = 0; i < 100; i++) {
      expect(await again.get('k$i'), 'v$i');
    }
    await s.set('k1', null);
    expect(await FileAppStore(File('${dir.path}/s.json')).get('k1'), isNull);
  });

  test('the wallet record: one from before scheme names loads; names and current keys round-trip', () async {
    final s = FileAppStore(File('${dir.path}/s.json'));
    await s.set(keyWallet, '{"address":"aa","primaryKeyId":"p1","secondaryKeyId":"s1"}');
    final old = (await loadWalletInfo(s))!;
    expect(old.primaryScheme, isNull);
    expect(old.current, isEmpty);
    final w = old.withIdentity('Falcon-padded-512', 'MAYO-2').withCurrent('ML-DSA-44', 'MAYO-2', 'n1', 's1');
    await saveWalletInfo(s, w);
    final again = (await loadWalletInfo(FileAppStore(File('${dir.path}/s.json'))))!;
    expect(again.address, 'aa');
    expect(again.primaryScheme, 'Falcon-padded-512');
    expect(again.secondaryScheme, 'MAYO-2');
    expect(again.current['ML-DSA-44/MAYO-2'], ['n1', 's1']);
    // The identity's own pair needs no cache; an unknown pair has no ids yet.
    expect(again.currentIds('Falcon-padded-512', 'MAYO-2'), ['p1', 's1']);
    expect(again.currentIds('ML-DSA-44', 'MAYO-2'), ['n1', 's1']);
    expect(again.currentIds('ML-DSA-65', 'MAYO-2'), isNull);
    // A record without names is taken as the network's until a phrase read says otherwise.
    expect(old.currentIds('ML-DSA-44', 'MAYO-2'), ['p1', 's1']);
    expect(again.keyIdsFor('ML-DSA-44', 'MAYO-2'), ['p1', 's1', 'n1']);
  });

  test('a missing file is an empty store; a damaged one is an error, never empty', () async {
    final f = File('${dir.path}/s.json');
    expect(await FileAppStore(f).get('wallet'), isNull);
    f.writeAsStringSync('{"wallet": "x"');
    await expectLater(FileAppStore(f).get('wallet'), throwsA(isA<StoreUnreadable>()));
    await expectLater(FileAppStore(f).set('a', 'b'), throwsA(isA<StoreUnreadable>()));
    expect(f.readAsStringSync(), '{"wallet": "x"', reason: 'the damaged file is not overwritten');
  });
}
