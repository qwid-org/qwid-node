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

  test('a missing file is an empty store; a damaged one is an error, never empty', () async {
    final f = File('${dir.path}/s.json');
    expect(await FileAppStore(f).get('wallet'), isNull);
    f.writeAsStringSync('{"wallet": "x"');
    await expectLater(FileAppStore(f).get('wallet'), throwsA(isA<StoreUnreadable>()));
    await expectLater(FileAppStore(f).set('a', 'b'), throwsA(isA<StoreUnreadable>()));
    expect(f.readAsStringSync(), '{"wallet": "x"', reason: 'the damaged file is not overwritten');
  });
}
