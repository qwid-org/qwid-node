import '../api/models.dart';

/// The wallet as the core gives it.
class WalletInfo {
  const WalletInfo({
    required this.address,
    required this.primaryKeyId,
    required this.secondaryKeyId,
  });
  final String address;
  final String primaryKeyId;
  final String secondaryKeyId;
  List<String> get keyIds => [primaryKeyId, secondaryKeyId];
}

/// What the app does when the user asks to send.
sealed class SendPlan {
  const SendPlan();
}

/// The account is open and its live key is ours: sign the transfer.
class Send extends SendPlan {
  const Send();
}

/// The account is unopened: send its opening first, then the transfer.
class OpenThenSend extends SendPlan {
  const OpenThenSend(this.openingFee);
  final int openingFee;
}

/// Nothing can be sent now; [reason] is a code the app has a text for:
/// insufficient, policy_account, bound_elsewhere, scheme_paused, other_keys.
class CannotSend extends SendPlan {
  const CannotSend(this.reason);
  final String reason;
}

/// The state could not be read, or an opening is on its way: ask again later.
/// [reason]: keys_unavailable, opening_pending.
class TryAgain extends SendPlan {
  const TryAgain(this.reason);
  final String reason;
}

/// Whether [balance] pays [parts]; summed without wrapping at 2^63.
bool _covers(int balance, List<int> parts) =>
    parts.every((p) => p >= 0) &&
    parts.fold(BigInt.zero, (BigInt a, int p) => a + BigInt.from(p)) <=
        BigInt.from(balance);

/// Decides from what the API answered. Signs nothing.
SendPlan planSend({
  required NetworkInfo net,
  required AccountInfo acct,
  required KeyState? keys,
  required WalletInfo wallet,
  required int amount,
  required int fee,
  required int openingFee,
  required bool openingPending,
}) {
  if (keys == null) return const TryAgain('keys_unavailable');
  if (keys.boundElsewhere.any(wallet.keyIds.contains)) {
    return const CannotSend('bound_elsewhere');
  }
  if (acct.hasPolicy) return const CannotSend('policy_account');
  if (keys.unopened) {
    if (openingPending) return const TryAgain('opening_pending');
    if (!_covers(acct.balance, [amount, fee, openingFee])) {
      return const CannotSend('insufficient');
    }
    return OpenThenSend(openingFee);
  }
  // Exactly one slot is live: the secondary while the primary is paused.
  final primaryLive = !net.primary.paused;
  final liveKeyOurs = primaryLive
      ? keys.primaryKeys.contains(wallet.primaryKeyId)
      : keys.secondaryKeys.contains(wallet.secondaryKeyId);
  if (!liveKeyOurs) {
    final otherOurs = primaryLive
        ? keys.secondaryKeys.contains(wallet.secondaryKeyId)
        : keys.primaryKeys.contains(wallet.primaryKeyId);
    return CannotSend(otherOurs ? 'scheme_paused' : 'other_keys');
  }
  if (!_covers(acct.balance, [amount, fee])) {
    return const CannotSend('insufficient');
  }
  return const Send();
}

/// The address of delegated account [n] (the reward account of n is n+256):
/// the id as two big-endian bytes, then zeros.
String delegatedAddress(int n) =>
    n.toRadixString(16).padLeft(4, '0') + '0' * 36;

/// Decides a staking operation from what the API answered. Signs nothing.
/// The rules are the chain's; the node stays the judge.
///
/// [amount] is positive. Reasons beside [planSend]'s: stake_minimum,
/// stake_paced, no_position, unstake_locked, unstake_remainder,
/// withdraw_too_much.
/// Whether a release of [amount] can be paid for: the opening, a transaction
/// of its own, comes out of the balance before anything is released; the
/// release's fee may then come out of what it releases.
bool _releaseCovers(int balance, int amount, int fee, int opening) =>
    balance >= opening && _covers(balance - opening + amount, [fee]);

SendPlan planStakeOp({
  required NetworkInfo net,
  required StakeKind kind,
  required int amount,
  required int fee,
  required int openingFee,
  required AccountInfo acct,
  required KeyState? keys,
  required WalletInfo wallet,
  required StakePosition? position,
  required StakingInfo staking,
  required int nextHeight,
  required bool openingPending,
}) {
  // Who may sign at all: the transfer's rules, with nothing to pay yet.
  final base = planSend(
    net: net,
    acct: AccountInfo(
      address: acct.address,
      balance: 1 << 62,
      height: acct.height,
      hasPolicy: acct.hasPolicy,
    ),
    keys: keys,
    wallet: wallet,
    amount: 0,
    fee: 0,
    openingFee: 0,
    openingPending: openingPending,
  );
  if (base is CannotSend || base is TryAgain) return base;
  final opening = base is OpenThenSend ? openingFee : 0;
  final min = staking.minStake;
  final paced =
      position != null &&
      position.nextChangeAt > 0 &&
      nextHeight < position.nextChangeAt;
  switch (kind) {
    case StakeKind.stake:
      if (min != null && amount < min) return const CannotSend('stake_minimum');
      if (paced) return const CannotSend('stake_paced');
      if (!_covers(acct.balance, [amount, fee, opening])) {
        return const CannotSend('insufficient');
      }
    case StakeKind.unstake:
      if (position == null || position.staked <= 0) {
        return const CannotSend('no_position');
      }
      if (paced) return const CannotSend('stake_paced');
      if (amount > position.staked - position.locked) {
        return const CannotSend('unstake_locked');
      }
      final left = position.staked - amount;
      if (left != 0 && min != null && left < min) {
        return const CannotSend('unstake_remainder');
      }
      if (!_releaseCovers(acct.balance, amount, fee, opening)) {
        return const CannotSend('insufficient');
      }
    case StakeKind.withdraw:
      if (position == null) return const CannotSend('no_position');
      if (amount > position.withdrawable) {
        return const CannotSend('withdraw_too_much');
      }
      if (!_releaseCovers(acct.balance, amount, fee, opening)) {
        return const CannotSend('insufficient');
      }
  }
  return base is OpenThenSend ? OpenThenSend(openingFee) : const Send();
}
