import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/wallet/send_planner.dart';

const fp = 'Falcon-padded-512', mayo = 'MAYO-2', mldsa = 'ML-DSA-44', mldsa65 = 'ML-DSA-65';

/// The wallet of an identity created under Falcon/MAYO, knowing its keys
/// under a replaced primary (n1) and a replaced secondary (n2).
const w = WalletInfo(
  address: 'me',
  primaryKeyId: 'p1',
  secondaryKeyId: 's1',
  primaryScheme: fp,
  secondaryScheme: mayo,
  current: {
    '$mldsa/$mayo': ['n1', 's1'],
    '$fp/$mldsa65': ['p1', 'n2'],
  },
);

NetworkInfo net({String primary = fp, String secondary = mayo, bool paused = false}) => NetworkInfo(
  chainTag: 'aa' * 32,
  chainId: 23,
  nodeHeight: 100,
  indexedHeight: 100,
  defaultGasPrice: 10,
  maxGasPrice: 100000,
  primary: SchemeInfo(primary, paused, 897),
  secondary: SchemeInfo(secondary, !paused, 4912),
  blockInterval: 10,
);

KeyState ks({List<String> p = const [], List<String> s = const [], String spare = 's1', List<String> bound = const []}) =>
    KeyState(primaryKeys: p, secondaryKeys: s, hasCommitments: true, boundElsewhere: bound, spareCommit: spare);

const acct = AccountInfo(address: 'me', balance: 1000000, height: 9, hasPolicy: false);

KeyOffer offer(NetworkInfo n, KeyState? k, {WalletInfo wallet = w, AccountInfo a = acct, bool pending = false}) =>
    planKeys(net: n, keys: k, wallet: wallet, acct: a, registrationPending: pending);

SendPlan send(NetworkInfo n, KeyState? k, {WalletInfo wallet = w}) => planSend(
  net: n,
  acct: acct,
  keys: k,
  wallet: wallet,
  amount: 5,
  fee: 30,
  openingFee: 400,
  openingPending: false,
);

String why(SendPlan p) => (p as CannotSend).reason;

void main() {
  test('everything in force, primary live: sends, and the spare is not offered', () {
    expect(send(net(), ks(p: ['p1'])), isA<Send>());
    expect(offer(net(), ks(p: ['p1'])), isA<NoOffer>());
    expect(offer(net(), ks(p: ['p1'], s: ['s1'])), isA<NoOffer>());
  });

  test('primary paused, opened with the primary: cannot send; the committed spare is offered', () {
    final n = net(paused: true);
    expect(why(send(n, ks(p: ['p1']))), 'key_not_registered');
    final o = offer(n, ks(p: ['p1']));
    expect(o, isA<OfferSpare>());
    expect((o as OfferSpare).slotPrimary, false);
  });

  test('primary paused, spare registered: sends with the secondary, nothing offered', () {
    final n = net(paused: true);
    expect(send(n, ks(p: ['p1'], s: ['s1'])), isA<Send>());
    expect(offer(n, ks(p: ['p1'], s: ['s1'])), isA<NoOffer>());
  });

  test('opened with the secondary during a pause; after the un-pause the committed primary is offered', () {
    final k = ks(s: ['s1'], spare: 'p1');
    expect(why(send(net(), k)), 'key_not_registered');
    final o = offer(net(), k);
    expect((o as OfferSpare).slotPrimary, true);
  });

  test('primary replaced while paused, spare in force: the new primary key is offered, not voidable in practice', () {
    final n = net(primary: mldsa, paused: true);
    final k = ks(p: ['p1'], s: ['s1']);
    expect(send(n, k), isA<Send>());
    final o = offer(n, k) as OfferNewKey;
    expect(o.slotPrimary, true);
    expect(o.voidable, false);
    // Once it is in force nothing more is offered, and after the un-pause it signs.
    final after = ks(p: ['p1', 'n1'], s: ['s1']);
    expect(offer(n, after), isA<NoOffer>());
    expect(send(net(primary: mldsa), after), isA<Send>());
  });

  test('spare replaced while the primary is live: the new secondary key is offered, voidable for a week', () {
    final n = net(secondary: mldsa65);
    final k = ks(p: ['p1']);
    expect(send(n, k), isA<Send>());
    final o = offer(n, k) as OfferNewKey;
    expect(o.slotPrimary, false);
    expect(o.voidable, true);
  });

  test('absent for the whole pause: primary replaced and live, its new key not in force - stuck', () {
    final n = net(primary: mldsa);
    final k = ks(p: ['p1'], s: ['s1']);
    expect(why(send(n, k)), 'key_not_registered');
    expect(offer(n, k), isA<Stuck>());
  });

  test('the committed spare\'s scheme was replaced before it was registered: stuck when it is needed', () {
    // Primary paused; the secondary scheme is no longer the identity's.
    final n = NetworkInfo(
      chainTag: 'aa' * 32,
      chainId: 23,
      nodeHeight: 100,
      indexedHeight: 100,
      defaultGasPrice: 10,
      maxGasPrice: 100000,
      primary: const SchemeInfo(fp, true, 897),
      secondary: const SchemeInfo(mldsa65, false, 1952),
      blockInterval: 10,
    );
    expect(offer(n, ks(p: ['p1'])), isA<Stuck>());
  });

  test('our key is in force but a later key of its slot is the newest: other_keys, nothing offered to vouch', () {
    final k = ks(p: ['p1', 'x9']);
    expect(why(send(net(), k)), 'other_keys');
    expect(offer(net(secondary: mldsa65), k), isA<Stuck>());
  });

  test('none of the wallet\'s keys is in force: other_keys', () {
    expect(why(send(net(), ks(p: ['x1']))), 'other_keys');
  });

  test('a key bound to another identity blocks, and is never offered', () {
    final n = net(secondary: mldsa65);
    expect(why(send(n, ks(p: ['p1'], bound: ['n2']))), 'bound_elsewhere');
    expect(offer(n, ks(p: ['p1'], bound: ['n2'])), isA<Stuck>());
    expect((offer(n, ks(p: ['p1'], bound: ['n2'])) as Stuck).reason, 'bound_elsewhere');
  });

  test('no offer: keys unknown, policy account, unopened, a registration unresolved', () {
    final paused = net(paused: true);
    expect(offer(paused, null), isA<NoOffer>());
    expect(offer(paused, ks(p: ['p1']), a: const AccountInfo(address: 'me', balance: 1, height: 9, hasPolicy: true)), isA<NoOffer>());
    expect(offer(paused, const KeyState(primaryKeys: [], secondaryKeys: [], hasCommitments: false, boundElsewhere: [])), isA<NoOffer>());
    expect(offer(paused, ks(p: ['p1']), pending: true), isA<NoOffer>());
  });

  test('unopened: opens with the identity key of the live slot; not when that scheme was replaced', () {
    const unopened = KeyState(primaryKeys: [], secondaryKeys: [], hasCommitments: false, boundElsewhere: []);
    expect(send(net(), unopened), isA<OpenThenSend>());
    expect(send(net(secondary: mldsa65), unopened), isA<OpenThenSend>(), reason: 'the other slot was replaced: the node still takes the opening');
    expect(why(send(net(primary: mldsa), unopened)), 'scheme_replaced');
    expect(offer(net(primary: mldsa), unopened), isA<Stuck>());
  });

  test('key ids of the network\'s schemes not derived yet: ask again after a phrase read', () {
    const fresh = WalletInfo(address: 'me', primaryKeyId: 'p1', secondaryKeyId: 's1', primaryScheme: fp, secondaryScheme: mayo);
    final p = send(net(primary: mldsa), ks(p: ['p1']), wallet: fresh);
    expect((p as TryAgain).reason, 'keys_refresh');
    expect(offer(net(primary: mldsa), ks(p: ['p1']), wallet: fresh), isA<NoOffer>());
  });

  test('a record without scheme names is planned as the network\'s', () {
    const old = WalletInfo(address: 'me', primaryKeyId: 'p1', secondaryKeyId: 's1');
    expect(send(net(), ks(p: ['p1']), wallet: old), isA<Send>());
    expect(offer(net(paused: true), ks(p: ['p1']), wallet: old), isA<OfferSpare>());
  });
}
