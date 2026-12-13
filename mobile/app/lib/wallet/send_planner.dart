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
