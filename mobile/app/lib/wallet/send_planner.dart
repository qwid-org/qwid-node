import '../api/models.dart';
import '../api/network_guard.dart';

/// The wallet as the core gives it.
///
/// The address is the identity of the two IDENTITY keys - the phrase's keys
/// of the schemes the wallet was created under - and never moves. Where the
/// network replaced a scheme since, the phrase gives another key for that
/// slot, the CURRENT one, which is the one that signs.
class WalletInfo {
  const WalletInfo({
    required this.address,
    required this.primaryKeyId,
    required this.secondaryKeyId,
    this.primaryScheme,
    this.secondaryScheme,
    this.current = const {},
  });
  final String address;
  final String primaryKeyId;
  final String secondaryKeyId;

  /// The schemes of the identity keys; null in a record written before they
  /// were stored, until an authenticated phrase read learns them.
  final String? primaryScheme;
  final String? secondaryScheme;

  /// The phrase's key ids [primary, secondary] under other scheme pairs the
  /// network has run, by "primary/secondary".
  final Map<String, List<String>> current;

  List<String> get keyIds => [primaryKeyId, secondaryKeyId];

  bool get hasSchemes => primaryScheme != null && secondaryScheme != null;

  /// The key ids of the network's schemes, or null when they are not known
  /// yet (a phrase read derives them). A record without scheme names is
  /// taken as created under the network's.
  List<String>? currentIds(String primary, String secondary) {
    if (!hasSchemes) return keyIds;
    if (primary == primaryScheme && secondary == secondaryScheme) return keyIds;
    return current['$primary/$secondary'];
  }

  /// What to ask the API's key state about: the identity's keys and the
  /// current ones, each once (the node answers for at most four).
  List<String> keyIdsFor(String primary, String secondary) =>
      <String>{...keyIds, ...?currentIds(primary, secondary)}.toList();

  WalletInfo withIdentity(String primary, String secondary) => WalletInfo(
    address: address,
    primaryKeyId: primaryKeyId,
    secondaryKeyId: secondaryKeyId,
    primaryScheme: primary,
    secondaryScheme: secondary,
    current: current,
  );

  WalletInfo withCurrent(
    String primary,
    String secondary,
    String primaryId,
    String secondaryId,
  ) => WalletInfo(
    address: address,
    primaryKeyId: primaryKeyId,
    secondaryKeyId: secondaryKeyId,
    primaryScheme: primaryScheme,
    secondaryScheme: secondaryScheme,
    current: {
      ...current,
      '$primary/$secondary': [primaryId, secondaryId],
    },
  );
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
/// see [planSend].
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

/// The wallet's keys against the chain's key state, on network [net]: which
/// slot is live, the key ids of the network's schemes, and whether the live
/// one can sign (it is the newest key in force of its slot - the node
/// verifies under that one).
class _Keys {
  _Keys(NetworkInfo net, this.keys, this.wallet)
    : live = net.primary.paused ? 1 : 0,
      cur = wallet.currentIds(net.primary.name, net.secondary.name);
  final KeyState keys;
  final WalletInfo wallet;
  final int live;
  final List<String>? cur;

  List<String> inForce(int slot) =>
      slot == 0 ? keys.primaryKeys : keys.secondaryKeys;

  /// The network replaced that slot's scheme since the identity was made.
  bool replaced(int slot) => cur![slot] != wallet.keyIds[slot];
  bool get canSign =>
      inForce(live).isNotEmpty && inForce(live).last == cur![live];
  bool get anyOurs => [...wallet.keyIds, ...cur!].any(
    (id) => keys.primaryKeys.contains(id) || keys.secondaryKeys.contains(id),
  );
}

/// Decides from what the API answered. Signs nothing.
///
/// Reasons of [CannotSend] beside the balance: policy_account,
/// bound_elsewhere, key_not_registered (the wallet's key of the live scheme
/// is not in force: see [planKeys]), other_keys, scheme_replaced. Of
/// [TryAgain]: keys_unavailable, keys_refresh (the key ids of the network's
/// schemes need a phrase read), opening_pending.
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
  final k = _Keys(net, keys, wallet);
  if (k.cur == null) return const TryAgain('keys_refresh');
  if (keys.boundElsewhere.any({...wallet.keyIds, ...k.cur!}.contains)) {
    return const CannotSend('bound_elsewhere');
  }
  if (acct.hasPolicy) return const CannotSend('policy_account');
  if (keys.unopened) {
    // The opening carries the identity key of the live slot, and the node
    // takes a key only of that slot's scheme as it is now.
    if (k.replaced(k.live)) return const CannotSend('scheme_replaced');
    if (openingPending) return const TryAgain('opening_pending');
    if (!_covers(acct.balance, [amount, fee, openingFee])) {
      return const CannotSend('insufficient');
    }
    return OpenThenSend(openingFee);
  }
  if (!k.canSign) {
    final inForceNotNewest = k.inForce(k.live).contains(k.cur![k.live]);
    return CannotSend(
      !inForceNotNewest && k.anyOurs ? 'key_not_registered' : 'other_keys',
    );
  }
  if (!_covers(acct.balance, [amount, fee])) {
    return const CannotSend('insufficient');
  }
  return const Send();
}

/// The one key registration the app offers now, if any.
sealed class KeyOffer {
  const KeyOffer();
}

class NoOffer extends KeyOffer {
  const NoOffer();
}

/// The wallet cannot sign: the live scheme's key is the spare the account
/// committed to and was never published. Its own registration, signed by
/// itself, is valid whatever is paused and cannot be voided.
class OfferSpare extends KeyOffer {
  const OfferSpare(this.slotPrimary);
  final bool slotPrimary;
}

/// The wallet can sign, and its key of the OTHER slot's (new) scheme is not
/// in force: the signing key vouches for it. [voidable]: a new secondary
/// key is voided by a pause of the primary within a week of its registration.
class OfferNewKey extends KeyOffer {
  const OfferNewKey(this.slotPrimary, {required this.voidable});
  final bool slotPrimary;
  final bool voidable;
}

/// The wallet cannot sign and no registration can work now: recovery from
/// the phrase is the way. [reason]: stuck, other_keys, bound_elsewhere,
/// scheme_replaced.
class Stuck extends KeyOffer {
  const Stuck(this.reason);
  final String reason;
}

/// The schemes a chain starts with: a wallet made before any replacement is
/// an identity of these.
const defaultPrimaryScheme = 'Falcon-padded-512';
const defaultSecondaryScheme = 'MAYO-2';

/// The scheme pairs a phrase's identity may have been made under, as seen
/// from network [net]: each slot's current scheme or its default. One pair
/// on a network that never replaced a scheme, at most four.
List<(String, String)> identityCandidates(NetworkInfo net) => [
  for (final p in {net.primary.name, defaultPrimaryScheme})
    for (final s in {net.secondary.name, defaultSecondaryScheme}) (p, s),
];

/// Whether a wallet may be made or restored on [net]: only under the schemes
/// this release names. An identity made under others would be another address,
/// on the word of the server alone. Which network it is, is the server's word
/// too, so only a build for test networks ([others]) takes other schemes, and
/// never on the mainnet.
bool knownSchemes(NetworkInfo net, {bool others = false}) =>
    others && net.chainTag != mainnetTag ||
    net.primary.name == defaultPrimaryScheme &&
    net.secondary.name == defaultSecondaryScheme;

/// Decides which registration, if any, is on offer. Signs nothing.
///
/// The spare is not offered while the wallet can sign: it stays unpublished
/// until it is needed.
KeyOffer planKeys({
  required NetworkInfo net,
  required KeyState? keys,
  required WalletInfo wallet,
  required AccountInfo acct,
  required bool registrationPending,
}) {
  if (keys == null || acct.hasPolicy || registrationPending) {
    return const NoOffer();
  }
  final k = _Keys(net, keys, wallet);
  if (k.cur == null) return const NoOffer();
  if (keys.unopened) {
    return k.replaced(k.live)
        ? const Stuck('scheme_replaced')
        : const NoOffer();
  }
  final live = k.live, other = 1 - k.live;
  bool bound(String id) => keys.boundElsewhere.contains(id);
  if (!k.canSign) {
    final mine = k.cur![live];
    if (k.inForce(live).contains(mine)) return const Stuck('other_keys');
    if (!k.replaced(live) && keys.spareCommit == mine) {
      return bound(mine)
          ? const Stuck('bound_elsewhere')
          : OfferSpare(live == 0);
    }
    return Stuck(k.anyOurs ? 'stuck' : 'other_keys');
  }
  final mine = k.cur![other];
  if (k.inForce(other).contains(mine)) return const NoOffer();
  if (!k.replaced(other) && keys.spareCommit == mine) return const NoOffer();
  if (bound(mine)) return const Stuck('bound_elsewhere');
  return OfferNewKey(other == 0, voidable: other == 1);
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
