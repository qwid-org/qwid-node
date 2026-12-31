// The desktop core: the real shared library, built by
// mobile/build/bind-desktop.sh, through dart:ffi.
import 'dart:async';
import 'dart:convert';
import 'dart:ffi';
import 'dart:io';
import 'dart:typed_data';

import 'package:ffi/ffi.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/core/ffi_core.dart';
import 'package:qwidchain/core/native_library.dart';
import 'package:qwidchain/core/qwid_core.dart';
import 'package:qwidchain/wallet/send_planner.dart';

final String libraryName = Platform.isWindows
    ? 'qwidcore.dll'
    : Platform.isMacOS
    ? 'libqwidcore.dylib'
    : 'libqwidcore.so';
final File built = File(
  'native/${Platform.isWindows
      ? 'windows'
      : Platform.isMacOS
      ? 'macos'
      : 'linux'}/$libraryName',
);

final Map<String, dynamic> vectors = jsonDecode(
  File('../core/testdata/vectors.json').readAsStringSync(),
) as Map<String, dynamic>;
final Map<String, dynamic> wallet =
    (vectors['wallets'] as List).first as Map<String, dynamic>;

Uint8List bytesOf(String s) => Uint8List.fromList(utf8.encode(s));
Uint8List phrase() => bytesOf(wallet['phrase'] as String);

final NetworkInfo network = NetworkInfo(
  chainTag: vectors['chainTag'] as String,
  chainId: vectors['chainId'] as int,
  nodeHeight: 0,
  indexedHeight: 0,
  defaultGasPrice: 10,
  maxGasPrice: 1000,
  blockInterval: 10,
  primary: SchemeInfo(vectors['primary'] as String, false, 0),
  secondary: SchemeInfo(vectors['secondary'] as String, false, 0),
);

Matcher coreError(String code) =>
    throwsA(isA<CoreError>().having((e) => e.code, 'code', code));

/// calloc, remembering what each buffer held when it was freed.
class Watched implements Allocator {
  final Map<int, int> live = {};
  final List<List<int>> freed = [];
  int allocations = 0;

  /// The allocation that fails, counting from one.
  int? failAt;

  @override
  Pointer<T> allocate<T extends NativeType>(int byteCount, {int? alignment}) {
    if (++allocations == failAt) throw StateError('no memory');
    final p = calloc.allocate<T>(byteCount);
    live[p.address] = byteCount;
    return p;
  }

  @override
  void free(Pointer<NativeType> pointer) {
    final n = live.remove(pointer.address)!;
    freed.add(List.of(pointer.cast<Uint8>().asTypedList(n)));
    calloc.free(pointer);
  }

  void expectAllFreedAndZero() {
    expect(live, isEmpty, reason: 'every native buffer is freed');
    expect(freed, isNotEmpty);
    for (final b in freed) {
      expect(b.every((v) => v == 0), isTrue, reason: 'freed with contents');
    }
    freed.clear();
  }
}

void main() {
  if (!built.existsSync()) {
    final why =
        '${built.path} is not built: run mobile/build/bind-desktop.sh first';
    if (Platform.environment.containsKey('CI')) {
      test('the desktop core library is built', () => fail(why));
    } else {
      test('the desktop core library', () {}, skip: why);
    }
    return;
  }

  // Every test loads this one copy: a second file would be a second Go
  // runtime in the process.
  late Directory temp;
  late String path;
  late Directory vaultDir;
  late Watched watched;
  late NativeLibrary lib;
  late FfiQwidCore core;

  setUpAll(() {
    temp = Directory.systemTemp.createTempSync('qwid');
    final dir = Directory('${temp.path}/Żółta Łódź')..createSync();
    path = built.copySync('${dir.path}/$libraryName').path;
  });
  tearDownAll(() {
    // Windows keeps a loaded library's file.
    if (!Platform.isWindows) temp.deleteSync(recursive: true);
  });
  setUp(() {
    // Beside the library: a space and Polish letters in the vault's path too.
    vaultDir = Directory('${temp.path}/Żółta Łódź').createTempSync('vault');
    watched = Watched();
    lib = NativeLibrary(path, allocator: watched);
    core = FfiQwidCore(lib);
  });
  // The wallet and network live in the library, not in the Dart object.
  tearDown(() async {
    watched.failAt = null;
    await core.closeWallet();
    vaultDir.deleteSync(recursive: true);
  });

  Future<WalletInfo> open() async {
    await core.setNetwork(network);
    return core.openWallet(phrase());
  }

  Uint8List vaultArgsPath() => bytesOf('${vaultDir.path}/vault.json');

  test('the library loads from a path with Polish letters', () async {
    expect(path, contains('Żółta Łódź'));
    await core.selfTest();
  });

  test('a library that does not load is an internal error', () {
    expect(() => NativeLibrary('${temp.path}/absent'), coreError('internal'));
  });

  test('the default path is beside the executable', () {
    final dir = File(Platform.resolvedExecutable).parent.path;
    final p = NativeLibrary.defaultPath().replaceAll('\\', '/');
    expect(p, startsWith(dir.replaceAll('\\', '/')));
    expect(
      p,
      endsWith(
        Platform.isMacOS
            ? '/../Frameworks/libqwidcore.dylib'
            : Platform.isLinux
            ? '/lib/libqwidcore.so'
            : '/qwidcore.dll',
      ),
    );
  });

  test('the address and the signed transactions match the vectors', () async {
    expect(await core.setNetwork(network), network.maxGasPrice);
    final w = await core.openWallet(phrase());
    expect(w.address, wallet['address']);
    expect(w.primaryKeyId, wallet['primaryKeyId']);
    expect(w.secondaryKeyId, wallet['secondaryKeyId']);
    expect(w.primaryScheme, vectors['primary']);
    expect(w.secondaryScheme, vectors['secondary']);
    expect(w.current, isEmpty);

    void check(SignedTx tx, Map<String, dynamic> v) {
      final hash = v['hash'] as String;
      if (hash.isNotEmpty) expect(tx.hash, hash);
      expect(
        tx.contract,
        identical(v, wallet['deploy']) ? startsWith('qwd2') : '',
      );
      expect((tx.fee, tx.gas, tx.height), (v['fee'], v['gas'], v['height']));
      final hex = tx.bytes
          .map((b) => b.toRadixString(16).padLeft(2, '0'))
          .join();
      expect(hex, contains(tx.hash), reason: 'the bytes carry the hash');
    }

    Map<String, dynamic> v(String name) => wallet[name] as Map<String, dynamic>;

    final t = v('transfer');
    check(
      await core.buildTransfer(
        to: t['to'] as String,
        amount: t['amount'] as int,
        gasPrice: t['gasPrice'] as int,
        height: t['height'] as int,
        sendingTime: t['sendingTime'] as int,
        nonce: t['nonce'] as int,
      ),
      t,
    );
    final o = v('opening');
    check(
      await core.buildOpening(
        gasPrice: o['gasPrice'] as int,
        height: o['height'] as int,
        sendingTime: o['sendingTime'] as int,
        nonce: o['nonce'] as int,
      ),
      o,
    );
    final bare = await core.buildOpening(
      gasPrice: o['gasPrice'] as int,
      height: o['height'] as int,
      sendingTime: o['sendingTime'] as int,
      nonce: o['nonce'] as int,
      recovery: false,
    );
    expect(bare.hash, isNot(o['hash']));
    expect(bare.fee, (o['fee'] as int) - 2000 * (o['gasPrice'] as int));
    for (final kind in StakeKind.values) {
      final s = v(kind.name);
      check(
        await core.buildStakeOp(
          kind: kind,
          account: s['account'] as int,
          amount: s['amount'] as int,
          gasPrice: s['gasPrice'] as int,
          height: s['height'] as int,
          sendingTime: s['sendingTime'] as int,
          nonce: s['nonce'] as int,
        ),
        s,
      );
    }
    for (final (vouched, name) in [
      (false, 'registerSpare'),
      (true, 'registerVouched'),
    ]) {
      final r = v(name);
      check(
        await core.buildRegistration(
          vouched: vouched,
          slotPrimary: false,
          gasPrice: r['gasPrice'] as int,
          height: r['height'] as int,
          sendingTime: r['sendingTime'] as int,
          nonce: r['nonce'] as int,
        ),
        r,
      );
      expect(
        await core.registrationFee(
          vouched: vouched,
          slotPrimary: false,
          gasPrice: r['gasPrice'] as int,
        ),
        r['fee'],
      );
    }
    for (final name in ['deploy', 'call']) {
      final c = v(name);
      final data = c['data'] as String;
      check(
        await core.buildContractTx(
          to: name == 'call' ? c['to'] as String : null,
          data: data,
          amount: (c['amount'] as int?) ?? 0,
          gas: c['gas'] as int,
          gasPrice: c['gasPrice'] as int,
          height: c['height'] as int,
          sendingTime: c['sendingTime'] as int,
          nonce: c['nonce'] as int,
        ),
        c,
      );
      final gas = await core.contractGas(deploy: name == 'deploy', data: data);
      expect([gas.min, gas.estimate], contains(c['gas']));
      expect(gas.max, 13700000);
    }
    final call = await core.encodeCall('f(uint8,string)', '7\nżółw');
    expect(
      await core.decodeResult('f()(uint8,string)', call.substring(8)),
      '7\n"żółw"',
    );
    expect(await core.encodeDeploy('0x6001', '', ''), '6001');
    expect(await core.transferFee(10), t['fee']);
    expect(await core.openingFee(10), o['fee']);
  });

  test('the calls about words and addresses answer', () async {
    await core.checkPhrase(phrase());
    await expectLater(
      core.checkPhrase(bytesOf('abandon art')),
      throwsA(isA<CoreError>()),
    );
    final fresh = await core.newPhrase();
    expect(utf8.decode(fresh).split(' '), hasLength(24));
    fresh.fillRange(0, fresh.length, 0); // the caller can wipe it
    expect(await core.wordsWithPrefix('zo'), ['zone', 'zoo']);
    expect(await core.wordsWithPrefix('qqq'), isEmpty);
    await core.setNetwork(network);
    expect(
      await core.findIdentitySchemes(
        phrase(),
        wallet['primaryKeyId'] as String,
        wallet['secondaryKeyId'] as String,
      ),
      (vectors['primary'], vectors['secondary']),
    );
    expect(await core.parseAmount('1.25'), 125000000);

    final pair =
        (vectors['addressTexts'] as List).first as Map<String, dynamic>;
    final hex = pair['hex'] as String;
    final text = pair['text'] as String;
    expect(await core.addressText(hex), text);
    expect(await core.keyIdText(hex), pair['keyId']);
    expect(await core.parseAddress(text), hex);
    await expectLater(core.parseAddress(hex), coreError('address_bare_hex'));
    final from = wallet['address'] as String;
    expect(await core.validRecipient('0x${'cd' * 20}', from), '');
    expect(await core.validRecipient('0x$from', from), 'recipient_self');
    await core.setSecure(true);
  });

  test('a transfer on a closed wallet is wallet_closed', () async {
    await open();
    await core.closeWallet();
    await expectLater(
      core.buildTransfer(
        to: 'cd' * 20,
        amount: 1,
        gasPrice: 10,
        height: 1,
        sendingTime: 1,
        nonce: 1,
      ),
      coreError('wallet_closed'),
    );
  });

  test(
    'calls started together finish in the order they were started',
    () async {
      // Many at once: left to themselves, their isolates would overtake each
      // other. One fails, which must not hold up those behind it.
      final done = <int>[];
      final calls = [
        for (var i = 0; i < 200; i++)
          (i == 100 ? core.parseAmount('x') : core.transferFee(10)).then<void>(
            (_) => done.add(i),
            onError: (_) {
              done.add(i);
            },
          ),
      ];
      await Future.wait(calls);
      expect(done, List.generate(200, (i) => i));
    },
  );

  test('a timer keeps ticking while the vault seals', () async {
    var ticks = 0;
    final timer = Timer.periodic(
      const Duration(milliseconds: 1),
      (_) => ticks++,
    );
    await lib.call(
      'vaultSeal',
      args: {'path': utf8.decode(vaultArgsPath())},
      secret1: phrase(),
      secret2: bytesOf('a long password'),
    );
    timer.cancel();
    expect(ticks, greaterThan(5));
  });

  test("the caller's secrets stay, the native copies are wiped", () async {
    final args = {'path': utf8.decode(vaultArgsPath())};
    final words = phrase();
    final password = bytesOf('a long password');
    await lib.call('vaultSeal', args: args, secret1: words, secret2: password);
    expect(words, phrase());
    expect(password, bytesOf('a long password'));
    watched.expectAllFreedAndZero();

    final opened = await lib.call('vaultOpen', args: args, secret1: password);
    expect(opened, words);
    expect(password, bytesOf('a long password'));
    watched.expectAllFreedAndZero();

    final wrong = bytesOf('another password');
    await expectLater(
      lib.call('vaultOpen', args: args, secret1: wrong),
      coreError('vault_password'),
    );
    expect(wrong, bytesOf('another password'));
    watched.expectAllFreedAndZero();
  });

  test('an allocation that fails leaves no secret behind', () async {
    // A call allocates the method's name, the arguments, then the secrets:
    // with the fourth failing the first secret is already in native memory,
    // and the library is never reached to wipe it.
    watched.failAt = 4;
    final words = phrase();
    await expectLater(
      lib.call(
        'vaultSeal',
        args: {'path': utf8.decode(vaultArgsPath())},
        secret1: words,
        secret2: bytesOf('a long password'),
      ),
      coreError('internal'),
    );
    expect(words, phrase());
    watched.expectAllFreedAndZero();
    watched.failAt = null;
    expect(await core.transferFee(10), greaterThan(0));
  });

  test('a failed call overwrites both secrets and returns nothing', () {
    final library = DynamicLibrary.open(path);
    final call = library.lookupFunction<QwidCallNative, QwidCallDart>(
      'QwidCall',
    );
    final free = library
        .lookupFunction<
          Void Function(Pointer<Void>),
          void Function(Pointer<Void>)
        >('QwidFree');
    using((arena) {
      final method = 'noSuchMethod'.toNativeUtf8(allocator: arena);
      final secret1 = arena<Uint8>(8)..asTypedList(8).fillRange(0, 8, 7);
      final secret2 = arena<Uint8>(8)..asTypedList(8).fillRange(0, 8, 9);
      final out = arena<Pointer<Uint8>>()..value = secret1;
      final outLen = arena<Int64>()..value = 99;
      final failure = call(
        method,
        nullptr,
        0,
        secret1,
        8,
        secret2,
        8,
        out,
        outLen,
      );
      expect(failure.toDartString(), startsWith('internal: '));
      free(failure.cast());
      expect(out.value, nullptr);
      expect(outLen.value, 0);
      expect(secret1.asTypedList(8), everyElement(0));
      expect(secret2.asTypedList(8), everyElement(0));
    });
  });

  test('a result is wiped before the library frees it', () {
    final p = calloc<Uint8>(4)..asTypedList(4).setAll(0, [1, 2, 3, 4]);
    List<int>? atFree;
    final result = takeResult(p, 4, (q) {
      atFree = List.of(q.cast<Uint8>().asTypedList(4));
    });
    calloc.free(p);
    expect(result, [1, 2, 3, 4]);
    expect(atFree, [0, 0, 0, 0]);
    expect(takeResult(nullptr, 0, (_) => fail('nothing to free')), isEmpty);
  });
}
