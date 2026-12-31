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

ApiClient client(
  MockClientHandler h, {
  String base = 'https://api.example',
  bool debug = false,
}) => ApiClient(
  Uri.parse(base),
  client: MockClient(h),
  debug: debug,
  timeout: const Duration(milliseconds: 200),
);

http.Response err(
  int status,
  String code, {
  String? reason,
  Map<String, String> headers = const {},
}) => http.Response(
  jsonEncode({
    'error': {'code': code, 'message': 'm', 'reason': ?reason},
  }),
  status,
  headers: headers,
);

void main() {
  final bytes = Uint8List.fromList([0xde, 0xad, 0x01]);

  test('network parses the reference example', () async {
    final c = client((r) async {
      expect(r.url.toString(), 'https://api.example/v1/network');
      return http.Response(
        networkJson,
        200,
        headers: {'date': 'Sun, 13 Dec 2026 06:51:11 GMT'},
      );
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
    final j = jsonDecode(networkJson) as Map<String, dynamic>
      ..remove('maxGasPrice')
      ..remove('blockInterval');
    final n = await client((r) async => http.Response(jsonEncode(j), 200))
        .network();
    expect(n.maxGasPrice, 0);
    expect(n.blockInterval, 10);
  });

  test('a base path is kept', () async {
    final c = client((r) async {
      expect(r.url.toString(), 'https://api.example/qwid/v1/accounts/0xab');
      return http.Response(
        '{"address":"qwd2ab","addressHex":"ab","balance":"1500000000","height":7,"policy":{"escrowDelay":0,"multisigThreshold":0,"multisigSigners":[]}}',
        200,
      );
    }, base: 'https://api.example/qwid/');
    final a = await c.account('ab');
    expect(a.balance, 1500000000);
    expect(a.hasPolicy, false);
  });

  test('a policy, in force or pending, is seen', () async {
    Future<AccountInfo> acct(String extra) => client(
      (r) async => http.Response(
        '{"address":"qwd2ab","addressHex":"ab","balance":"0","height":7,$extra}',
        200,
      ),
    ).account('ab');
    expect(
      (await acct(
        '"policy":{"escrowDelay":8640,"multisigThreshold":0,"multisigSigners":[]}',
      )).hasPolicy,
      true,
    );
    expect(
      (await acct(
        '"policy":{"escrowDelay":0,"multisigThreshold":2,"multisigSigners":["a","b"]}',
      )).hasPolicy,
      true,
    );
    expect(
      (await acct(
        '"policy":{"escrowDelay":0,"multisigThreshold":0,"multisigSigners":[]},'
        '"pendingPolicy":{"escrowDelay":10,"multisigThreshold":0,"multisigSigners":[],"takesForceAt":9}',
      )).hasPolicy,
      true,
    );
  });

  test('keys: parsed, and null whenever the API cannot tell', () async {
    final ok = await client((r) async {
      expect(r.url.queryParametersAll['keyId'], ['0xp1', '0xs1']);
      return http.Response(
        '{"hasPrimary":true,"hasSecondary":false,"recoveryCommit":"","recoveryPending":"cc","spareCommit":"qwdkey2s1","spareCommitHex":"s1","sparePending":"",'
        '"keys":[{"keyId":"qwdkey2p1","keyIdHex":"p1","primary":true}],"boundElsewhere":[],"boundElsewhereHex":[]}',
        200,
      );
    }).keys('me', ['p1', 's1']);
    // The app keeps the hex siblings: key ids are compared with the core's.
    expect(ok!.primaryKeys, ['p1']);
    expect(ok.spareCommit, 's1');
    expect(ok.hasCommitments, true);
    expect(ok.unopened, false);
    final unopened = await client(
      (r) async => http.Response(
        '{"recoveryCommit":"","recoveryPending":"","spareCommit":"","spareCommitHex":"","sparePending":"","keys":[],'
        '"boundElsewhere":["qwdkey2s1"],"boundElsewhereHex":["s1"]}',
        200,
      ),
    ).keys('me', []);
    expect(unopened!.unopened, true);
    expect(unopened.boundElsewhere, ['s1']);
    // A 200 that is not the key state must never read as "unopened".
    for (final body in [
      '{}',
      '{"keys":[]}',
      '{"keys":[],"recoveryCommit":"","recoveryPending":"","spareCommit":""}',
      '{"keys":[],"recoveryCommit":"","recoveryPending":"","spareCommit":"","sparePending":""}',
      // An answer in the form of before address text (no hex siblings).
      '{"keys":[],"recoveryCommit":"","recoveryPending":"","spareCommit":"","sparePending":"","boundElsewhere":[]}',
      '{"keys":[{"keyId":"p1","primary":true}],"recoveryCommit":"","recoveryPending":"","spareCommit":"","spareCommitHex":"","sparePending":"","boundElsewhere":[],"boundElsewhereHex":[]}',
      '{"keys":[{"keyId":"p1"}],"recoveryCommit":"","recoveryPending":"","spareCommit":"","sparePending":"","boundElsewhere":[]}',
      '{"error":{"code":"x"}}',
    ]) {
      expect(
        await client((r) async => http.Response(body, 200)).keys('me', []),
        isNull,
        reason: body,
      );
    }
    expect(
      await client((r) async => err(503, 'node_unavailable')).keys('me', []),
      isNull,
    );
    expect(
      await client((r) async => http.Response('<html>', 200)).keys('me', []),
      isNull,
    );
    expect(
      await client((r) async => http.Response('{"keys":"x"}', 200))
          .keys('me', []),
      isNull,
    );
    expect(
      await client((r) async => throw http.ClientException('down'))
          .keys('me', []),
      isNull,
    );
  });

  test('submit maps every answer', () async {
    Future<SubmitResult> post(Future<http.Response> Function(http.Request) h) =>
        client(h).submit(bytes);
    expect(
      await post((r) async {
        expect(r.method, 'POST');
        expect(jsonDecode(r.body), {'raw': 'dead01'});
        return http.Response('{"hash":"h","state":"pending"}', 202);
      }),
      isA<Accepted>(),
    );
    final refused = await post(
      (r) async => err(422, 'tx_rejected', reason: 'insufficient_funds'),
    );
    expect((refused as Refused).reason, 'insufficient_funds');
    expect(
      ((await post((r) async => err(422, 'tx_rejected'))) as Refused).reason,
      'refused',
    );
    expect(
      ((await post((r) async => err(400, 'bad_request'))) as Refused).reason,
      'malformed',
    );
    expect(
      ((await post((r) async => err(413, 'body_too_large'))) as Refused).reason,
      'malformed',
    );
    final busy = await post(
      (r) async => err(429, 'rate_limited', headers: {'retry-after': '17'}),
    );
    expect((busy as Busy).retryAfter, const Duration(seconds: 17));
    for (final s in ['301', '3153600000', '9223372036854775807']) {
      final long = await post((r) async => err(429, 'rate_limited', headers: {'retry-after': s}));
      expect((long as Busy).retryAfter, maxBusyWait, reason: s);
    }
    expect(
      ((await post((r) async => err(429, 'rate_limited'))) as Busy).retryAfter,
      const Duration(seconds: 30),
    );
    expect(
      await post((r) async => err(504, 'outcome_unknown')),
      isA<Unknown>(),
    );
    expect(
      await post((r) async => err(503, 'node_unavailable')),
      isA<Unknown>(),
    );
    expect(await post((r) async => err(500, 'internal_error')), isA<Unknown>());
    expect(
      await post((r) async => http.Response('gateway', 502)),
      isA<Unknown>(),
    );
    expect(
      await post((r) async => throw http.ClientException('reset')),
      isA<Unknown>(),
    );
    expect(
      await post((r) async {
        await Future<void>.delayed(const Duration(seconds: 1));
        return http.Response('', 202);
      }),
      isA<Unknown>(),
      reason: 'a timeout is not an answer',
    );
  });

  test('status: found, 404 is null, anything else throws', () async {
    final s = await client(
      (r) async => http.Response(
        '{"hash":"h","kind":"transfer","state":"confirmed","sender":"qwd2a","senderHex":"a","recipient":"qwd2b","recipientHex":"b","amount":"5","fee":"300000",'
        '"height":10,"creditHeight":10,"confirmations":129,"final":true}',
        200,
      ),
    ).status('h');
    expect(s!.state, 'confirmed');
    expect([s.sender, s.senderText, s.recipient, s.recipientText], ['a', 'qwd2a', 'b', 'qwd2b']);
    expect(s.isFinal, true);
    expect(s.amount, 5);
    expect(s.executionStatus, 'unknown', reason: 'an answer without the field is unknown');
    final failed = await client(
      (r) async => http.Response(
        '{"hash":"h","kind":"contract","state":"confirmed","executionStatus":"failed","amount":"5","fee":"1","final":true}',
        200,
      ),
    ).status('h');
    expect(failed!.executionStatus, 'failed');
    final pending = await client(
      (r) async => http.Response(
        '{"hash":"h","state":"pending","amount":"5","fee":"1"}',
        200,
      ),
    ).status('h');
    expect(pending!.height, -1);
    expect(
      await client((r) async => err(404, 'not_found')).status('h'),
      isNull,
    );
    expect(
      () => client((r) async => err(503, 'node_unavailable')).status('h'),
      throwsA(isA<ApiException>()),
    );
    expect(
      () => client((r) async => err(429, 'rate_limited')).status('h'),
      throwsA(isA<ApiException>().having((e) => e.code, 'code', 'busy')),
    );
  });

  test('contract reads and trial runs: what is asked, every answer', () async {
    final asked = <String>[];
    var reply = http.Response('', 500);
    final c = client((r) async {
      asked.add('${r.method} ${r.url.path} ${r.body}');
      return reply;
    });
    http.Response answer(String status, [String extra = '']) => http.Response(
      '{"chainId":1,"status":"$status","output":"0x2a","reason":"why"$extra}',
      200,
    );
    reply = answer('ok', ',"gasUsed":"5"');
    final read = await c.readContract('cd', '01');
    expect((read.ok, read.output, read.gas), (true, '2a', 0));
    reply = answer('ok', ',"gas":"559947"');
    final call = await c.simulate(from: 'ab', to: 'cd', amount: 7, data: '01');
    expect((call.ok, call.gas), (true, 559947));
    await c.simulate(from: 'ab', to: null, amount: 0, data: '01');
    expect(asked, [
      'POST /v1/contracts/0xcd/read {"data":"0x01"}',
      'POST /v1/contracts/simulate {"sender":"0xab","recipient":"0xcd","amount":"7","data":"0x01"}',
      'POST /v1/contracts/simulate {"sender":"0xab","amount":"0","data":"0x01"}',
    ]);
    for (final s in ['reverted', 'failed']) {
      reply = answer(s, ',"gas":"0"');
      final a = await c.readContract('cd', '01');
      expect((a.ok, a.reason), (false, 'why'));
    }
    for (final (r, code, status) in [
      (answer('other'), 'bad_answer', 200),
      (http.Response('{"status":"ok"}', 200), 'bad_answer', 200),
      (err(404, 'disabled'), 'disabled', 404),
      (err(503, 'too_slow'), 'too_slow', 503),
      (err(503, 'busy'), 'busy', 503),
      (err(429, 'rate_limited'), 'busy', 429),
    ]) {
      reply = r;
      await expectLater(
        c.readContract('cd', '01'),
        throwsA(predicate((e) => '$e' == 'ApiException($code, $status)')),
      );
    }
  });

  test('history pages', () async {
    final p = await client((r) async {
      expect(r.url.queryParameters, {'limit': '50', 'cursor': 'c1'});
      return http.Response(
        '{"transactions":[{"hash":"h","kind":"transfer","state":"confirmed","sender":"qwd2a","senderHex":"a","recipient":"qwd2b","recipientHex":"b","amount":"5","fee":"1",'
        '"height":3,"confirmations":2,"final":false,"direction":"received","counterparty":"a"}],"next":"c2","indexedHeight":9}',
        200,
      );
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
    expect(
      () => client(
        (r) async => http.Response('', 200),
        base: 'http://api.qwid.org',
      ),
      throwsA(
        isA<ApiException>().having((e) => e.code, 'code', 'insecure_address'),
      ),
    );
  });

  const validatorsJson =
      '{"height":5600,"indexedHeight":5599,"window":1000,"validators":['
      '{"id":1,"address":"qwd2delegated1","addressHex":"0001000000000000000000000000000000000000","operator":"qwd2operator","operatorHex":"9c00000000000000000000000000000000000000","hasOperator":true,'
      '"totalStaked":"9007199254740993","totalStakedApproximate":false,"stakerCount":3,"pendingOperator":"qwd2next","pendingOperatorHex":"0b00000000000000000000000000000000000000","pendingOperatorFrom":9000,'
      '"stats":{"blocksProduced":998,"attestations":0,"lastBlockHeight":5599,"lastBlockTime":1797000000,"lastAttestationHeight":0,'
      '"rewardShare":{"blocks":50,"last":200,"min":150,"max":250}}},'
      '{"id":7,"address":"qwd2delegated7","addressHex":"0007000000000000000000000000000000000000","operator":"","operatorHex":"","hasOperator":false,'
      '"totalStaked":"100000000000","totalStakedApproximate":true,"stakerCount":1,'
      '"stats":{"blocksProduced":0,"attestations":41,"lastBlockHeight":0,"lastBlockTime":0,"lastAttestationHeight":5590}}]}';

  test('validators parses', () async {
    final c = client((r) async {
      expect(r.url.toString(), 'https://api.example/v1/validators');
      return http.Response(validatorsJson, 200);
    });
    final l = await c.validators();
    expect([l.height, l.indexedHeight, l.window], [5600, 5599, 1000]);
    final a = l.validators[0], b = l.validators[1];
    expect(a.id, 1);
    expect(a.totalStaked, 9007199254740993); // above 2^53: a string on the wire
    expect(
      [a.stakerCount, a.blocksProduced, a.attestations, a.lastBlockHeight],
      [3, 998, 0, 5599],
    );
    expect(
      [a.shareBlocks, a.shareLast, a.shareMin, a.shareMax],
      [50, 200, 150, 250],
    );
    expect(a.hasOperator, true);
    expect(a.pendingOperatorFrom, 9000);
    expect([a.address, a.operator, a.operatorText], ['0001${'0' * 36}', '9c${'0' * 38}', 'qwd2operator']);
    expect([a.pendingOperator, a.pendingOperatorText], ['0b${'0' * 38}', 'qwd2next']);
    expect([b.operator, b.operatorText, b.pendingOperator], ['', '', null]);
    expect(a.totalApproximate, false);
    expect(b.hasOperator, false);
    expect(b.shareLast, null);
    expect([b.attestations, b.lastAttestationHeight], [41, 5590]);
    expect(b.totalApproximate, true);
    expect(b.pendingOperator, null);
  });

  test('validators refuses a total that is not a decimal string, and a missing field', () async {
    for (final bad in [
      validatorsJson.replaceFirst(
        '"totalStaked":"9007199254740993"',
        '"totalStaked":90071992547.5',
      ),
      validatorsJson.replaceFirst('"stakerCount":3,', ''),
      validatorsJson.replaceFirst('"blocksProduced":998,', ''),
      '{"height":1}',
    ]) {
      await expectLater(
        client((r) async => http.Response(bad, 200)).validators(),
        throwsA(
          isA<ApiException>().having((e) => e.code, 'code', 'bad_answer'),
        ),
      );
    }
  });

  const stakingJson =
      '{"height":5600,"pacingBlocks":36,"minStake":"100000000000","positions":['
      '{"id":1,"address":"0001000000000000000000000000000000000000","staked":"200000000000","withdrawable":"4140000","locked":"50",'
      '"lastStakeHeight":5500,"nextChangeAt":5536,"operational":false,"locks":[]}]}';

  test('staking parses, minStake optional', () async {
    final c = client((r) async {
      expect(r.url.toString(), 'https://api.example/v1/accounts/0xaa/staking');
      return http.Response(stakingJson, 200);
    });
    final s = await c.staking('aa');
    expect([s.height, s.pacingBlocks, s.minStake], [5600, 36, 100000000000]);
    final p = s.positions.single;
    expect(
      [
        p.id,
        p.staked,
        p.withdrawable,
        p.locked,
        p.lastStakeHeight,
        p.nextChangeAt,
      ],
      [1, 200000000000, 4140000, 50, 5500, 5536],
    );
    expect(p.operational, false);
    final t = await client(
      (r) async => http.Response(
        stakingJson.replaceFirst('"minStake":"100000000000",', ''),
        200,
      ),
    ).staking('aa');
    expect(t.minStake, null);
  });

  test('staking refuses a missing field and passes a 503 on', () async {
    await expectLater(
      client(
        (r) async => http.Response(
          stakingJson.replaceFirst('"withdrawable":"4140000",', ''),
          200,
        ),
      ).staking('aa'),
      throwsA(isA<ApiException>().having((e) => e.code, 'code', 'bad_answer')),
    );
    await expectLater(
      client(
        (r) async => http.Response(
          '{"positions":null,"height":1,"pacingBlocks":36}',
          200,
        ),
      ).staking('aa'),
      throwsA(isA<ApiException>()),
    );
    await expectLater(
      client((r) async => err(503, 'node_unavailable')).staking('aa'),
      throwsA(
        isA<ApiException>().having((e) => e.code, 'code', 'node_unavailable'),
      ),
    );
  });

  test('a chain tag in another spelling is no answer', () async {
    const tag =
        'ed237cb38880f6761413a7245a5516a2f4e7ece72ecb54498efe5b5f32edf809';
    for (final bad in [tag.toUpperCase(), '0x$tag', '$tag\\n', tag.substring(2)]) {
      final c = client(
        (_) async => http.Response(networkJson.replaceFirst(tag, bad), 200),
      );
      await expectLater(
        c.network(),
        throwsA(isA<ApiException>().having((e) => e.code, 'code', 'bad_answer')),
        reason: bad,
      );
    }
  });
}
