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
}
