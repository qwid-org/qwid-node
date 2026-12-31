import '../storage/app_store.dart';
import 'api_client.dart';
import 'models.dart';

/// The API serves another network than the wallet was set up on.
class OtherNetwork implements Exception {
  const OtherNetwork(this.expected, this.got);
  final String expected;
  final String got;
}

/// The mainnet and the date of its first block, as cmd/qwid pins them
/// (TestAppPinsTheSameMainnet).
const mainnetTag =
    '67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5';
const mainnetStart = 1798145481;

/// Whether the mainnet cannot have reached [height] by [now]. Blocks take
/// 10 s on average; the room above that is 1% and a day, as in cmd/qwid.
bool heightAhead(int height, DateTime now) {
  final age = now.millisecondsSinceEpoch ~/ 1000 - mainnetStart;
  return height > age ~/ 10 * 101 ~/ 100 + 8640;
}

/// Whether the mainnet, making its blocks on time, has passed [height] by
/// [now]. [surely]: also when it is as far behind as [heightAhead] lets it be
/// ahead.
bool heightPassed(int height, DateTime now, {bool surely = false}) {
  final onTime = (now.millisecondsSinceEpoch ~/ 1000 - mainnetStart) ~/ 10;
  return (surely ? onTime * 99 ~/ 100 - 8640 : onTime) > height;
}

/// Binds the wallet to the network it first saw: the chain tag of the first
/// answer is stored, and an API that later answers another tag is never
/// signed for - a signature is valid on one network only, and balances of
/// another network are not this wallet's.
///
/// It also refuses a mainnet height that cannot be true. A transaction is
/// valid from the height stamped into it, so one stamped far ahead could be
/// kept by the server and sent months later; and a payment on its way
/// would look expired by a false height, and could be paid twice.
class NetworkGuard {
  NetworkGuard(this._api, this._store, {DateTime Function()? now})
    : _now = now ?? DateTime.now;
  final ApiClient _api;
  final AppStore _store;
  final DateTime Function() _now;

  /// The network, checked. Throws [OtherNetwork], `height_ahead`, or the
  /// API's exception.
  Future<NetworkInfo> check() async {
    final n = await _api.network();
    final known = await _store.get(keyChainTag);
    if (known == null) {
      await _store.set(keyChainTag, n.chainTag);
    } else if (known != n.chainTag) {
      throw OtherNetwork(known, n.chainTag);
    }
    if (n.chainTag == mainnetTag && heightAhead(n.nodeHeight, _now())) {
      throw const ApiException('height_ahead');
    }
    return n;
  }
}
