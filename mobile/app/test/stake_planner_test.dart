import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/api/models.dart';
import 'package:qwidchain/wallet/send_planner.dart';

import 'fakes.dart';

const w = WalletInfo(address: 'me', primaryKeyId: 'p1', secondaryKeyId: 's1');
const min = 1000;

StakePosition pos({
  int staked = 5000,
  int withdrawable = 70,
  int locked = 0,
  int nextChangeAt = 0,
  bool operational = false,
}) => StakePosition(
  id: 1,
  staked: staked,
  withdrawable: withdrawable,
  locked: locked,
  lastStakeHeight: 0,
  nextChangeAt: nextChangeAt,
  operational: operational,
);

SendPlan plan(
  StakeKind kind,
  int amount, {
  int balance = 100000,
  StakePosition? position,
  int? minStake = min,
  KeyState? keys = opened,
  int nextHeight = 500,
  bool policy = false,
}) => planStakeOp(
  net: netInfo(),
  kind: kind,
  amount: amount,
  fee: 30,
  openingFee: 400,
  acct: AccountInfo(
    address: 'me',
    balance: balance,
    height: 9,
    hasPolicy: policy,
  ),
  keys: keys,
  wallet: w,
  position: position,
  staking: StakingInfo(
    height: 499,
    pacingBlocks: 36,
    minStake: minStake,
    positions: [?position],
  ),
  nextHeight: nextHeight,
  openingPending: false,
);

String reason(SendPlan p) => (p as CannotSend).reason;

void main() {
  test('a stake at the minimum from an opened account is sent', () {
    expect(plan(StakeKind.stake, min), isA<Send>());
  });
  test('a stake below the minimum is refused; not judged when the minimum is unknown', () {
    expect(reason(plan(StakeKind.stake, min - 1)), 'stake_minimum');
    expect(plan(StakeKind.stake, min - 1, minStake: null), isA<Send>());
  });
  test('a stake needs amount and fee', () {
    expect(reason(plan(StakeKind.stake, 2000, balance: 2029)), 'insufficient');
    expect(plan(StakeKind.stake, 2000, balance: 2030), isA<Send>());
  });
  test('stake from an unopened account is OpenThenSend and needs the opening fee too', () {
    expect(
      plan(StakeKind.stake, 2000, keys: unopened, balance: 2430),
      isA<OpenThenSend>(),
    );
    expect(
      reason(plan(StakeKind.stake, 2000, keys: unopened, balance: 2429)),
      'insufficient',
    );
  });
  test('a paced position refuses stake and unstake until its block, not a withdrawal', () {
    final p = pos(nextChangeAt: 501);
    expect(
      reason(plan(StakeKind.stake, min, position: p, nextHeight: 500)),
      'stake_paced',
    );
    expect(
      reason(plan(StakeKind.unstake, 5000, position: p, nextHeight: 500)),
      'stake_paced',
    );
    expect(
      plan(StakeKind.withdraw, 70, position: p, nextHeight: 500),
      isA<Send>(),
    );
    expect(
      plan(StakeKind.stake, min, position: p, nextHeight: 501),
      isA<Send>(),
    );
    expect(
      plan(StakeKind.unstake, 5000, position: p, nextHeight: 501),
      isA<Send>(),
    );
  });
  test('unstake: needs a position, at most the unlocked stake, leaves nothing or the minimum', () {
    expect(reason(plan(StakeKind.unstake, 10)), 'no_position');
    expect(
      reason(plan(StakeKind.unstake, 10, position: pos(staked: 0))),
      'no_position',
    );
    expect(
      reason(plan(StakeKind.unstake, 5001, position: pos())),
      'unstake_locked',
    );
    expect(
      reason(plan(StakeKind.unstake, 4500, position: pos(locked: 600))),
      'unstake_locked',
    );
    expect(
      reason(plan(StakeKind.unstake, 4001, position: pos())),
      'unstake_remainder',
    );
    expect(plan(StakeKind.unstake, 4000, position: pos()), isA<Send>());
    expect(plan(StakeKind.unstake, 5000, position: pos()), isA<Send>());
    expect(
      plan(StakeKind.unstake, 4001, position: pos(), minStake: null),
      isA<Send>(),
    );
  });
  test('an operational position follows the same remainder rule', () {
    // The node's minimum for an operational entry is never above the user's.
    expect(
      plan(StakeKind.unstake, 100, position: pos(operational: true)),
      isA<Send>(),
    );
    expect(
      reason(plan(StakeKind.unstake, 4500, position: pos(operational: true))),
      'unstake_remainder',
    );
    expect(
      plan(StakeKind.unstake, 5000, position: pos(operational: true)),
      isA<Send>(),
    );
  });
  test('a release from an unopened account needs the opening fee in the balance first', () {
    // The opening is a transaction of its own, paid before anything is released.
    for (final k in [StakeKind.unstake, StakeKind.withdraw]) {
      final amount = k == StakeKind.unstake ? 5000 : 70;
      expect(
        reason(plan(k, amount, position: pos(), keys: unopened, balance: 399)),
        'insufficient',
        reason: '$k',
      );
      expect(
        plan(k, amount, position: pos(), keys: unopened, balance: 400),
        isA<OpenThenSend>(),
        reason: '$k',
      );
    }
    // The release must still cover its own fee after the opening.
    expect(
      reason(
        plan(
          StakeKind.withdraw,
          29,
          position: pos(),
          keys: unopened,
          balance: 400,
        ),
      ),
      'insufficient',
    );
  });
  test('unstake with zero balance pays its fee from the release', () {
    expect(
      plan(StakeKind.unstake, 5000, position: pos(), balance: 0),
      isA<Send>(),
    );
    // ...but not when what is released is less than the fee.
    expect(
      reason(
        plan(
          StakeKind.unstake,
          20,
          position: pos(staked: 20),
          balance: 9,
          minStake: null,
        ),
      ),
      'insufficient',
    );
    expect(
      plan(
        StakeKind.unstake,
        20,
        position: pos(staked: 20),
        balance: 10,
        minStake: null,
      ),
      isA<Send>(),
    );
  });
  test(
    'withdraw: at most the rewards, with zero balance, fee from the release',
    () {
      expect(
        reason(plan(StakeKind.withdraw, 71, position: pos())),
        'withdraw_too_much',
      );
      expect(reason(plan(StakeKind.withdraw, 5)), 'no_position');
      expect(
        plan(StakeKind.withdraw, 70, position: pos(), balance: 0),
        isA<Send>(),
      );
      expect(
        reason(plan(StakeKind.withdraw, 29, position: pos(), balance: 0)),
        'insufficient',
      );
    },
  );
  test(
    'the account rules of a transfer hold: unknown keys, policy account',
    () {
      expect(plan(StakeKind.stake, min, keys: null), isA<TryAgain>());
      expect(
        reason(plan(StakeKind.withdraw, 70, position: pos(), policy: true)),
        'policy_account',
      );
    },
  );
}
