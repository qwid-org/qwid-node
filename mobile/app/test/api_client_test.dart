import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:qwidchain/api/api_client.dart';
import 'package:qwidchain/api/models.dart';

const networkJson = '''
{"chainTag":"ed237cb38880f6761413a7245a5516a2f4e7ece72ecb54498efe5b5f32edf809","chainId":23,"nodeHeight":1200,"indexedHeight":1199,
 "tipHash":"00","finalityDepth":128,"defaultGasPrice":"10",
 "schemes":{"primary":{"name":"Falcon-padded-512","publicKeyBytes":897,"signatureBytes":666,"paused":false},
            "secondary":{"name":"MAYO-2","publicKeyBytes":4912,"signatureBytes":186,"paused":true}},
 "blockInterval":10,"maxGasPrice":"100000"}''';

ApiClient client(MockClientHandler h, {String base = 'https://api.example', bool debug = false}) =>
    ApiClient(Uri.parse(base), client: MockClient(h), debug: debug, timeout: const Duration(milliseconds: 200));

http.Response err(int status, String code, {String? reason, Map<String, String> headers = const {}}) => http.Response(
    jsonEncode({
      'error': {'code': code, 'message': 'm', 'reason': ?reason}
    }),
    status,
    headers: headers);

void main() {
  final bytes = Uint8List.fromList([0xde, 0xad, 0x01]);

  test('network parses the reference example', () async {
    final c = client((r) async {
      expect(r.url.toString(), 'https://api.example/v1/network');
      return http.Response(networkJson, 200, headers: {'date': 'Sun, 13 Dec 2026 06:51:11 GMT'});
    });
    final n = await c.network();
    expect(n.chainId, 23);
    expect(n.nodeHeight, 1200);
    expect(n.defaultGasPrice, 10);
    expect(n.maxGasPrice, 100000);
    expect(n.primary.name, 'Falcon-padded-512');
    expect(n.primary.paused, false);
    expect(n.secondary.paused, true);
    expect(n.serverTime, DateTime.utc(2026, 12, 13, 6, 51, 11));
  });

  test('network without the genesis values', () async {
    final j = jsonDecode(networkJson) as Map<String, dynamic>..remove('maxGasPrice')..remove('blockInterval');
    final n = await client((r) async => http.Response(jsonEncode(j), 200)).network();
    expect(n.maxGasPrice, 0);
    expect(n.blockInterval, 10);
  });

  test('a base path is kept', () async {
    final c = client((r) async {
      expect(r.url.toString(), 'https://api.example/qwid/v1/accounts/ab');
      return http.Response('{"address":"ab","balance":"1500000000","height":7,"policy":{"escrowDelay":0,"multisigThreshold":0,"multisigSigners":[]}}', 200);
    }, base: 'https://api.example/qwid/');
    final a = await c.account('ab');
    expect(a.balance, 1500000000);
    expect(a.hasPolicy, false);
  });

  test('a policy, in force or pending, is seen', () async {
    Future<AccountInfo> acct(String extra) =>
        client((r) async => http.Response('{"address":"ab","balance":"0","height":7,$extra}', 200)).account('ab');
    expect((await acct('"policy":{"escrowDelay":8640,"multisigThreshold":0,"multisigSigners":[]}')).hasPolicy, true);
    expect((await acct('"policy":{"escrowDelay":0,"multisigThreshold":2,"multisigSigners":["a","b"]}')).hasPolicy, true);
    expect(
        (await acct('"policy":{"escrowDelay":0,"multisigThreshold":0,"multisigSigners":[]},'
                '"pendingPolicy":{"escrowDelay":10,"multisigThreshold":0,"multisigSigners":[],"takesForceAt":9}'))
            .hasPolicy,
        true);
  });

  test('keys: parsed, and null whenever the API cannot tell', () async {
    final ok = await client((r) async {
      expect(r.url.queryParametersAll['keyId'], ['p1', 's1']);
      return http.Response(
          '{"hasPrimary":true,"hasSecondary":false,"recoveryCommit":"","recoveryPending":"cc","spareCommit":"s1","sparePending":"",'
          '"keys":[{"keyId":"p1","primary":true}],"boundElsewhere":[]}',
          200);
    }).keys('me', ['p1', 's1']);
    expect(ok!.primaryKeys, ['p1']);
    expect(ok.hasCommitments, true);
    expect(ok.unopened, false);
    final unopened = await client((r) async => http.Response(
        '{"recoveryCommit":"","recoveryPending":"","spareCommit":"","sparePending":"","keys":[],"boundElsewhere":["s1"]}', 200)).keys('me', []);
    expect(unopened!.unopened, true);
    expect(unopened.boundElsewhere, ['s1']);
    // A 200 that is not the key state must never read as "unopened".
    for (final body in [
      '{}',
      '{"keys":[]}',
      '{"keys":[],"recoveryCommit":"","recoveryPending":"","spareCommit":""}',
      '{"keys":[],"recoveryCommit":"","recoveryPending":"","spareCommit":"","sparePending":""}',
      '{"keys":[{"keyId":"p1"}],"recoveryCommit":"","recoveryPending":"","spareCommit":"","sparePending":"","boundElsewhere":[]}',
      '{"error":{"code":"x"}}',
    ]) {
      expect(await client((r) async => http.Response(body, 200)).keys('me', []), isNull, reason: body);
    }
    expect(await client((r) async => err(503, 'node_unavailable')).keys('me', []), isNull);
    expect(await client((r) async => http.Response('<html>', 200)).keys('me', []), isNull);
    expect(await client((r) async => http.Response('{"keys":"x"}', 200)).keys('me', []), isNull);
    expect(await client((r) async => throw http.ClientException('down')).keys('me', []), isNull);
  });

  test('submit maps every answer', () async {
    Future<SubmitResult> post(Future<http.Response> Function(http.Request) h) => client(h).submit(bytes);
    expect(
        await post((r) async {
          expect(r.method, 'POST');
          expect(jsonDecode(r.body), {'raw': 'dead01'});
          return http.Response('{"hash":"h","state":"pending"}', 202);
        }),
        isA<Accepted>());
    final refused = await post((r) async => err(422, 'tx_rejected', reason: 'insufficient_funds'));
    expect((refused as Refused).reason, 'insufficient_funds');
    expect(((await post((r) async => err(422, 'tx_rejected'))) as Refused).reason, 'refused');
    expect(((await post((r) async => err(400, 'bad_request'))) as Refused).reason, 'malformed');
    expect(((await post((r) async => err(413, 'body_too_large'))) as Refused).reason, 'malformed');
    final busy = await post((r) async => err(429, 'rate_limited', headers: {'retry-after': '17'}));
    expect((busy as Busy).retryAfter, const Duration(seconds: 17));
    expect(((await post((r) async => err(429, 'rate_limited'))) as Busy).retryAfter, const Duration(seconds: 30));
    expect(await post((r) async => err(504, 'outcome_unknown')), isA<Unknown>());
    expect(await post((r) async => err(503, 'node_unavailable')), isA<Unknown>());
    expect(await post((r) async => err(500, 'internal_error')), isA<Unknown>());
    expect(await post((r) async => http.Response('gateway', 502)), isA<Unknown>());
    expect(await post((r) async => throw http.ClientException('reset')), isA<Unknown>());
    expect(
        await post((r) async {
          await Future<void>.delayed(const Duration(seconds: 1));
          return http.Response('', 202);
        }),
        isA<Unknown>(),
        reason: 'a timeout is not an answer');
  });

  test('status: found, 404 is null, anything else throws', () async {
    final s = await client((r) async => http.Response(
        '{"hash":"h","kind":"transfer","state":"confirmed","sender":"a","recipient":"b","amount":"5","fee":"300000",'
        '"height":10,"creditHeight":10,"confirmations":129,"final":true}',
        200)).status('h');
    expect(s!.state, 'confirmed');
    expect(s.isFinal, true);
    expect(s.amount, 5);
    final pending = await client((r) async => http.Response('{"hash":"h","state":"pending","amount":"5","fee":"1"}', 200)).status('h');
    expect(pending!.height, -1);
    expect(await client((r) async => err(404, 'not_found')).status('h'), isNull);
    expect(() => client((r) async => err(503, 'node_unavailable')).status('h'), throwsA(isA<ApiException>()));
    expect(() => client((r) async => err(429, 'rate_limited')).status('h'),
        throwsA(isA<ApiException>().having((e) => e.code, 'code', 'busy')));
  });

  test('history pages', () async {
    final p = await client((r) async {
      expect(r.url.queryParameters, {'limit': '50', 'cursor': 'c1'});
      return http.Response(
          '{"transactions":[{"hash":"h","kind":"transfer","state":"confirmed","sender":"a","recipient":"b","amount":"5","fee":"1",'
          '"height":3,"confirmations":2,"final":false,"direction":"received","counterparty":"a"}],"next":"c2","indexedHeight":9}',
          200);
    }).history('b', cursor: 'c1');
    expect(p.transactions.single.direction, 'received');
    expect(p.next, 'c2');
  });

  test('only https, except this machine in a debug build', () {
    bool ok(String u, bool debug) => baseUrlAllowed(Uri.parse(u), debug: debug);
    expect(ok('https://api.qwid.org', false), true);
    expect(ok('http://api.qwid.org', false), false);
    expect(ok('http://api.qwid.org', true), false);
    expect(ok('http://localhost:8091', false), false);
    expect(ok('http://localhost:8091', true), true);
    expect(ok('http://10.0.2.2:8091', true), true);
    expect(ok('ftp://x', true), false);
    expect(ok('https://', false), false);
    expect(() => client((r) async => http.Response('', 200), base: 'http://api.qwid.org'),
        throwsA(isA<ApiException>().having((e) => e.code, 'code', 'insecure_address')));
  });
}
