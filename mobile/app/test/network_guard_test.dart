import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/api/network_guard.dart';
import 'package:qwidchain/storage/app_store.dart';

import 'fakes.dart';

void main() {
  test('the first answer binds the wallet to its network', () async {
    final api = FakeApi()..net = netInfo(tag: 'aa');
    final store = MemoryAppStore();
    final n = await NetworkGuard(api, store).check();
    expect(n.chainTag, 'aa' * 32);
    expect(store.values[keyChainTag], 'aa' * 32);
    await NetworkGuard(api, store).check();
  });

  test('otherNetworkBlocksSigning', () async {
    final api = FakeApi()..net = netInfo(tag: 'aa');
    final store = MemoryAppStore();
    final g = NetworkGuard(api, store);
    await g.check();
    api.net = netInfo(tag: 'bb');
    for (var i = 0; i < 3; i++) {
      await expectLater(
          g.check(), throwsA(isA<OtherNetwork>().having((e) => e.expected, 'expected', 'aa' * 32).having((e) => e.got, 'got', 'bb' * 32)));
    }
    expect(store.values[keyChainTag], 'aa' * 32, reason: 'the stored network never follows the server');
    api.net = netInfo(tag: 'aa');
    await g.check();
  });

  test('an unreachable API binds nothing', () async {
    final api = FakeApi()..fail = 'unreachable';
    final store = MemoryAppStore();
    await expectLater(NetworkGuard(api, store).check(), throwsA(isA<ApiException>()));
    expect(store.values.containsKey(keyChainTag), false);
  });

  test('a mainnet height the chain cannot have reached is refused', () async {
    DateTime at(int age) => DateTime.fromMillisecondsSinceEpoch((mainnetStart + age) * 1000);
    const year = 365 * 24 * 3600;
    for (final (age, height, ok) in [
      (0, 8640, true),
      (0, 8641, false),
      (year, year ~/ 10 + 8640, true),
      (year, year ~/ 10 + 50000, false),
      (-year, 1, false),
    ]) {
      expect(heightAhead(height, at(age)), !ok, reason: 'height $height after $age s');
    }

    final api = FakeApi()..net = netInfo(tag: mainnetTag, height: 9000000);
    final g = NetworkGuard(api, MemoryAppStore(), now: () => at(3600));
    await expectLater(g.check(), throwsA(isA<ApiException>().having((e) => e.code, 'code', 'height_ahead')));
    api.net = netInfo(tag: mainnetTag, height: 360);
    expect((await g.check()).nodeHeight, 360);
    // Another network's age is not known.
    final other = FakeApi()..net = netInfo(height: 9000000);
    expect((await NetworkGuard(other, MemoryAppStore(), now: () => at(3600)).check()).nodeHeight, 9000000);
  });
}
