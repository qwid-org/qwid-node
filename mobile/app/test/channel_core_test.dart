// What the phone's core sends over its method channel and makes of the
// answers: the contract with MainActivity.kt.
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/core/qwid_core.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('qwidchain/core');
  final messenger =
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
  final core = ChannelQwidCore();

  final sent = <(String, Object?)>[];
  Object? Function(MethodCall) answer = (_) => null;

  setUp(() {
    sent.clear();
    messenger.setMockMethodCallHandler(channel, (c) async {
      sent.add((c.method, c.arguments));
      return answer(c);
    });
  });
  tearDown(() => messenger.setMockMethodCallHandler(channel, null));

  /// Runs [call] against [reply]; it must send exactly [method] with [args].
  Future<T> expectSent<T>(
    Future<T> Function() call,
    String method,
    Object? args, [
    Object? reply,
  ]) async {
    sent.clear();
    answer = (_) => reply;
    final result = await call();
    expect(sent, hasLength(1), reason: method);
    expect(sent.single.$1, method);
    expect(sent.single.$2, args, reason: method);
    return result;
  }

  final phrase = Uint8List.fromList([119, 111, 114, 100]);

  /// The phrase crosses as raw bytes.
  void expectRawPhrase() {
    final args = sent.single.$2;
    final p = args is Map ? args['phrase'] : args;
    expect(p, isA<Uint8List>());
    expect(p, phrase);
  }

  test('calls without a transaction', () async {
    await expectSent(core.selfTest, 'selfTest', null);
    const network = NetworkInfo(
      chainTag: 'ab',
      chainId: 23,
      nodeHeight: 1,
      indexedHeight: 1,
      defaultGasPrice: 10,
      maxGasPrice: 1000,
      primary: SchemeInfo('P', true, 0),
      secondary: SchemeInfo('S', false, 0),
      blockInterval: 10,
    );
    expect(
      await expectSent(() => core.setNetwork(network), 'setNetwork', {
        'chainTag': 'ab',
        'chainId': 23,
        'primary': 'P',
        'secondary': 'S',
        'primaryPaused': true,
        'maxGasPrice': 1000,
      }, 500),
      500,
    );
    expect(await expectSent(core.newPhrase, 'newPhrase', null, phrase), phrase);
    await expectSent(() => core.checkPhrase(phrase), 'checkPhrase', phrase);
    expectRawPhrase();
    expect(
      await expectSent(
        () => core.wordsWithPrefix('zo'),
        'wordsWithPrefix',
        'zo',
        'zone,zoo',
      ),
      ['zone', 'zoo'],
    );
    expect(
      await expectSent(
        () => core.wordsWithPrefix('q'),
        'wordsWithPrefix',
        'q',
        '',
      ),
      isEmpty,
    );
    expect(
      await expectSent(
        () => core.findIdentitySchemes(phrase, 'p1', 's1'),
        'findIdentitySchemes',
        {'phrase': phrase, 'primaryKeyId': 'p1', 'secondaryKeyId': 's1'},
        'A,B',
      ),
      ('A', 'B'),
    );
    expectRawPhrase();
    for (final vouched in [false, true]) {
      expect(
        await expectSent(
          () => core.registrationFee(
            vouched: vouched,
            slotPrimary: true,
            gasPrice: 10,
          ),
          'registrationFee',
          {
            'vouched': vouched,
            'slotPrimary': true,
            'gasPrice': 10,
            'identityPrimary': '',
            'identitySecondary': '',
          },
          5,
        ),
        5,
      );
    }
    await expectSent(
      () => core.registrationFee(
        vouched: false,
        slotPrimary: false,
        gasPrice: 10,
        identityPrimary: 'A',
        identitySecondary: 'B',
      ),
      'registrationFee',
      {
        'vouched': false,
        'slotPrimary': false,
        'gasPrice': 10,
        'identityPrimary': 'A',
        'identitySecondary': 'B',
      },
      5,
    );
    expect(
      await expectSent(() => core.transferFee(10), 'transferFee', 10, 3),
      3,
    );
    expect(await expectSent(() => core.openingFee(11), 'openingFee', 11, 4), 4);
    await expectSent(core.closeWallet, 'closeWallet', null);
    expect(
      await expectSent(
        () => core.parseAmount('1.5'),
        'parseAmount',
        '1.5',
        150,
      ),
      150,
    );
    expect(
      await expectSent(
        () => core.validRecipient('to', 'from'),
        'validRecipient',
        {'to': 'to', 'from': 'from'},
        '',
      ),
      '',
    );
    expect(
      await expectSent(
        () => core.addressText('ab'),
        'addressText',
        'ab',
        'qwd',
      ),
      'qwd',
    );
    expect(
      await expectSent(() => core.keyIdText('cd'), 'keyIdText', 'cd', 'key'),
      'key',
    );
    expect(
      await expectSent(
        () => core.parseAddress('qwd'),
        'parseAddress',
        'qwd',
        'ab',
      ),
      'ab',
    );
    await expectSent(() => core.setSecure(true), 'setSecure', true);
  });

  test('contracts', () async {
    const gas = {'min': 1, 'estimate': 2, 'max': 3};
    expect(
      await expectSent(
        () => core.contractGas(deploy: true, data: 'aa'),
        'contractGas',
        {'deploy': true, 'data': 'aa'},
        gas,
      ),
      (min: 1, estimate: 2, max: 3),
    );
    await expectSent(() => core.encodeCall('f()', 'x'), 'encodeCall', {
      'function': 'f()',
      'arguments': 'x',
    }, 'aa');
    await expectSent(() => core.encodeDeploy('60', 't', 'x'), 'encodeDeploy', {
      'code': '60',
      'types': 't',
      'arguments': 'x',
    }, 'aa');
    await expectSent(() => core.decodeResult('f()', 'aa'), 'decodeResult', {
      'function': 'f()',
      'output': 'aa',
    }, '1');
    for (final to in [null, 'cd']) {
      final t = await expectSent(
        () => core.buildContractTx(
          to: to,
          data: 'aa',
          amount: 1,
          gas: 2,
          gasPrice: 3,
          height: 4,
          sendingTime: 5,
          nonce: 6,
        ),
        to == null ? 'buildDeploy' : 'buildContractCall',
        {
          'to': ?to,
          'data': 'aa',
          'amount': 1,
          'gas': 2,
          'gasPrice': 3,
          'height': 4,
          'sendingTime': 5,
          'nonce': 6,
        },
        {'bytes': phrase, 'hash': 'h', 'fee': 6, 'gas': 2, 'height': 4, 'contract': 'c'},
      );
      expect((t.hash, t.fee, t.contract), ('h', 6, 'c'));
      expect(t.bytes, phrase);
    }
  });

  test('openWallet', () async {
    Map<String, Object> reply(String network) => {
      'address': 'a',
      'primaryKeyId': 'p',
      'secondaryKeyId': 's',
      'currentPrimaryKeyId': 'cp',
      'currentSecondaryKeyId': 'cs',
      'primaryScheme': 'P',
      'secondaryScheme': 'S',
      'networkPrimary': network,
      'networkSecondary': 'S',
    };
    final same = await expectSent(() => core.openWallet(phrase), 'openWallet', {
      'phrase': phrase,
      'identityPrimary': '',
      'identitySecondary': '',
    }, reply('P'));
    expectRawPhrase();
    expect(
      (same.address, same.primaryKeyId, same.secondaryKeyId),
      ('a', 'p', 's'),
    );
    expect((same.primaryScheme, same.secondaryScheme), ('P', 'S'));
    expect(same.current, isEmpty);
    final other = await expectSent(
      () =>
          core.openWallet(phrase, identityPrimary: 'P', identitySecondary: 'S'),
      'openWallet',
      {'phrase': phrase, 'identityPrimary': 'P', 'identitySecondary': 'S'},
      reply('N'),
    );
    expect(other.current, {
      'N/S': ['cp', 'cs'],
    });
  });

  test('transactions', () async {
    final bytes = Uint8List.fromList([1, 2, 3]);
    final reply = {
      'bytes': bytes,
      'hash': 'h',
      'fee': 1,
      'gas': 2,
      'height': 3,
      'contract': '',
    };
    Future<void> check(
      Future<SignedTx> Function() call,
      String method,
      Map<String, Object> args,
    ) async {
      final tx = await expectSent(call, method, args, reply);
      expect(tx.bytes, bytes);
      expect((tx.hash, tx.fee, tx.gas, tx.height), ('h', 1, 2, 3));
    }

    const common = {
      'gasPrice': 10,
      'height': 20,
      'sendingTime': 30,
      'nonce': 40,
    };
    for (final (vouched, method) in [
      (false, 'buildRegisterSpare'),
      (true, 'buildRegisterVouched'),
    ]) {
      await check(
        () => core.buildRegistration(
          vouched: vouched,
          slotPrimary: true,
          gasPrice: 10,
          height: 20,
          sendingTime: 30,
          nonce: 40,
        ),
        method,
        {'slotPrimary': true, ...common},
      );
    }
    await check(
      () => core.buildTransfer(
        to: 't',
        amount: 5,
        gasPrice: 10,
        height: 20,
        sendingTime: 30,
        nonce: 40,
      ),
      'buildTransfer',
      {'to': 't', 'amount': 5, ...common},
    );
    await check(
      () => core.buildOpening(
        gasPrice: 10,
        height: 20,
        sendingTime: 30,
        nonce: 40,
      ),
      'buildOpening',
      common,
    );
    await check(
      () => core.buildOpening(
        gasPrice: 10,
        height: 20,
        sendingTime: 30,
        nonce: 40,
        recovery: false,
      ),
      'buildOpeningWithoutRecovery',
      common,
    );
    for (final (kind, method) in [
      (StakeKind.stake, 'buildStake'),
      (StakeKind.unstake, 'buildUnstake'),
      (StakeKind.withdraw, 'buildWithdraw'),
    ]) {
      await check(
        () => core.buildStakeOp(
          kind: kind,
          account: 7,
          amount: 5,
          gasPrice: 10,
          height: 20,
          sendingTime: 30,
          nonce: 40,
        ),
        method,
        {'account': 7, 'amount': 5, ...common},
      );
    }
  });

  test('errors', () async {
    answer = (_) =>
        throw PlatformException(code: 'wallet_closed', message: 'm');
    await expectLater(
      core.transferFee(1),
      throwsA(
        isA<CoreError>()
            .having((e) => e.code, 'code', 'wallet_closed')
            .having((e) => e.detail, 'detail', 'm'),
      ),
    );
    messenger.setMockMethodCallHandler(channel, null);
    await expectLater(
      core.selfTest(),
      throwsA(isA<CoreError>().having((e) => e.code, 'code', 'internal')),
    );
  });
}
