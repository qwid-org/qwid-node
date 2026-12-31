import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/storage/app_store.dart';
import 'package:qwidchain/wallet/height_guard.dart';

import 'fakes.dart';

void main() {
  late MemoryAppStore store;
  late DateTime now;
  setUp(() {
    store = MemoryAppStore();
    now = DateTime.utc(2026, 12, 30, 12);
  });
  Future<bool> believed(int height, {String tag = 'aa'}) async =>
      height <= await HeightGuard(store, () => now).bound(netInfo(height: height, tag: tag));
  void later(Duration d) => now = now.add(d);

  test('a jump ahead of the time that passed is not believed', () async {
    expect(await believed(50000), true, reason: 'the first height is taken');
    expect(await believed(55000), false);
    later(const Duration(hours: 1));
    expect(await believed(50360), true);
    expect(await believed(55000), false);
  });

  test('small steps do not add up to a jump', () async {
    await believed(50000);
    var h = 50000;
    for (var i = 0; i < 200; i++) {
      later(const Duration(minutes: 11));
      h += 66 + 200; // the real growth and 200 more, each time
      if (!await believed(h)) break;
    }
    // Every step is within the room, their sum is not.
    final real = 50000 + now.difference(DateTime.utc(2026, 12, 30, 12)).inSeconds ~/ 10;
    expect(h - real, lessThan(1200));
  });

  test('an honest chain is believed for months, also a slow one after a pause', () async {
    var h = 50000;
    await believed(h);
    for (var day = 0; day < 120; day++) {
      later(const Duration(days: 1));
      h += 8554; // 10.1 s a block, as the mainnet
      expect(await believed(h), true, reason: 'day $day');
    }
    later(const Duration(days: 60)); // the app was not used
    h += 60 * 8554;
    expect(await believed(h), true);
    // The room did not grow with the time: a jump of a day is still seen.
    later(const Duration(hours: 1));
    expect(await believed(h + 360 + 8640), false);
  });

  test('a server behind the chain does not make the right height look wrong', () async {
    await believed(50000);
    later(const Duration(hours: 1));
    expect(await believed(20000), true, reason: 'lower heights are harmless');
    expect(await believed(50360), true);
  });

  test('a clock set back does not stop the wallet for good', () async {
    await believed(50000);
    now = now.subtract(const Duration(days: 365));
    expect(await believed(50001), true);
    later(const Duration(days: 1));
    expect(await believed(58600), true);
  });

  test('another network, a damaged note and a server chosen again start anew', () async {
    await believed(50000);
    expect(await believed(90000, tag: 'bb'), true);
    store.values[keyHeightAnchor] = '{"tag":';
    expect(await believed(50000), true);
    expect(await believed(90000), false);
    await HeightGuard.forget(store);
    expect(await believed(90000), true);
  });
}
