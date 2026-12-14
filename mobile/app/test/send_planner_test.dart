import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/wallet/send_planner.dart';

import 'fakes.dart';

const w = WalletInfo(address: 'me', primaryKeyId: 'p1', secondaryKeyId: 's1');

AccountInfo acct(int balance, {bool policy = false}) =>
    AccountInfo(address: 'me', balance: balance, height: 9, hasPolicy: policy);

SendPlan plan({
  KeyState? keys = opened,
  int balance = 1000,
  bool policy = false,
  bool primaryPaused = false,
  bool openingPending = false,
  int amount = 100,
}) =>
    planSend(
      net: netInfo(primaryPaused: primaryPaused),
      acct: acct(balance, policy: policy),
      keys: keys,
      wallet: w,
      amount: amount,
      fee: 30,
      openingFee: 400,
      openingPending: openingPending,
    );

void main() {
  test('keysUnavailablePlansNothing', () {
    final p = plan(keys: null);
    expect(p, isA<TryAgain>());
    expect((p as TryAgain).reason, 'keys_unavailable');
  });

  test('openedAccountSends', () => expect(plan(), isA<Send>()));

  test('unopenedPlansOpening', () {
    final p = plan(keys: unopened);
    expect(p, isA<OpenThenSend>());
    expect((p as OpenThenSend).openingFee, 400);
  });

  test('pendingOpeningPlansNoSecondOpening', () {
    final p = plan(keys: unopened, openingPending: true);
    expect((p as TryAgain).reason, 'opening_pending');
  });

  test('insufficientForSend', () {
    expect((plan(balance: 129) as CannotSend).reason, 'insufficient');
    expect(plan(balance: 130), isA<Send>());
  });

  test('amountNearInt64MaxIsInsufficientNotWrapped', () {
    const max = 9223372036854775807;
    expect((plan(amount: max) as CannotSend).reason, 'insufficient');
    expect((plan(amount: max - 10) as CannotSend).reason, 'insufficient');
    expect((plan(keys: unopened, amount: max - 300) as CannotSend).reason, 'insufficient');
  });

  test('insufficientForOpeningAndSend', () {
    // amount 100 + fee 30 + opening 400
    expect((plan(keys: unopened, balance: 529) as CannotSend).reason, 'insufficient');
    expect(plan(keys: unopened, balance: 530), isA<OpenThenSend>());
  });

  test('pausedKeyCannotSend', () {
    // Opened with the primary key; the chain paused the primary scheme.
    expect((plan(primaryPaused: true) as CannotSend).reason, 'key_not_registered');
  });

  test('secondaryKeySendsWhilePrimaryPaused', () {
    const k = KeyState(primaryKeys: [], secondaryKeys: ['s1'], hasCommitments: true, boundElsewhere: []);
    expect(plan(keys: k, primaryPaused: true), isA<Send>());
    expect((plan(keys: k) as CannotSend).reason, 'key_not_registered');
  });

  test('accountOpenedWithOtherKeysCannotSend', () {
    const k = KeyState(primaryKeys: ['zz'], secondaryKeys: [], hasCommitments: true, boundElsewhere: []);
    expect((plan(keys: k) as CannotSend).reason, 'other_keys');
    const onlyCommit = KeyState(primaryKeys: [], secondaryKeys: [], hasCommitments: true, boundElsewhere: []);
    expect((plan(keys: onlyCommit) as CannotSend).reason, 'other_keys');
  });

  test('policyAccountCannotSend', () {
    expect((plan(policy: true) as CannotSend).reason, 'policy_account');
    expect((plan(keys: unopened, policy: true) as CannotSend).reason, 'policy_account');
  });

  test('boundElsewhereCannotSend', () {
    const k = KeyState(primaryKeys: [], secondaryKeys: [], hasCommitments: false, boundElsewhere: ['s1']);
    expect((plan(keys: k) as CannotSend).reason, 'bound_elsewhere');
    const other = KeyState(primaryKeys: [], secondaryKeys: [], hasCommitments: false, boundElsewhere: ['qq']);
    expect(plan(keys: other), isA<OpenThenSend>());
  });
}
