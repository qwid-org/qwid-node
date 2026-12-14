import '../storage/app_store.dart';
import 'api_client.dart';
import 'models.dart';

/// The API serves another network than the wallet was set up on.
class OtherNetwork implements Exception {
  const OtherNetwork(this.expected, this.got);
  final String expected;
  final String got;
}

/// Binds the wallet to the network it first saw: the chain tag of the first
/// answer is stored, and an API that later answers another tag is never
/// signed for - a signature is valid on one network only, and balances of
/// another network are not this wallet's.
class NetworkGuard {
  NetworkGuard(this._api, this._store);
  final ApiClient _api;
  final AppStore _store;

  /// The network, checked. Throws [OtherNetwork], or the API's exception.
  Future<NetworkInfo> check() async {
    final n = await _api.network();
    final known = await _store.get(keyChainTag);
    if (known == null) {
      await _store.set(keyChainTag, n.chainTag);
    } else if (known != n.chainTag) {
      throw OtherNetwork(known, n.chainTag);
    }
    return n;
  }
}
