import 'dart:convert';
import 'dart:io';

import '../wallet/pending_store.dart';
import '../wallet/send_planner.dart';
import '../wallet/send_tracker.dart';

/// The settings file exists and cannot be read or parsed.
class StoreUnreadable implements Exception {
  const StoreUnreadable();
}

/// The app's settings that are not secret, as one JSON file.
abstract class AppStore {
  Future<String?> get(String key);
  Future<void> set(String key, String? value);
}

class MemoryAppStore implements AppStore {
  final Map<String, String> values = {};
  @override
  Future<String?> get(String key) async => values[key];
  @override
  Future<void> set(String key, String? value) async =>
      value == null ? values.remove(key) : values[key] = value;
}

class FileAppStore implements AppStore {
  FileAppStore(this._file);
  final File _file;
  Map<String, dynamic>? _cache;

  Future<void> _queue = Future.value();

  // One call at a time: reads and writes never overlap on the file.
  Future<T> _serial<T>(Future<T> Function() f) {
    final r = _queue.then((_) => f());
    _queue = r.then((_) {}, onError: (_) {});
    return r;
  }

  // A file that is not there is an empty store. One that is there and does
  // not parse is an error: read as empty, the next write would replace the
  // wallet, its network binding and its pending sends with nothing.
  Future<Map<String, dynamic>> _load() async {
    if (_cache != null) return _cache!;
    if (!await _file.exists()) return _cache = {};
    try {
      return _cache =
          jsonDecode(await _file.readAsString()) as Map<String, dynamic>;
    } catch (_) {
      throw const StoreUnreadable();
    }
  }

  @override
  Future<String?> get(String key) =>
      _serial(() async => (await _load())[key] as String?);

  @override
  Future<void> set(String key, String? value) => _serial(() async {
    final m = await _load();
    final next = Map<String, dynamic>.of(m);
    value == null ? next.remove(key) : next[key] = value;
    final tmp = File('${_file.path}.tmp');
    await tmp.writeAsString(jsonEncode(next), flush: true);
    await tmp.rename(_file.path);
    _cache = next;
  });
}

const keyChainTag = 'chainTag';
const keyApiBase = 'apiBase';
const keyWallet = 'wallet';
const keyPending = 'pending';
const keyHeightAnchor = 'heightAnchor';

/// With the address: this app made the wallet and its account has not been
/// seen open. Absent for a restored one.
const keyCreated = 'created';

/// With the address and a chain tag: its account was seen open on that network.
const keyOpened = 'opened';

Future<WalletInfo?> loadWalletInfo(AppStore s) async {
  final v = await s.get(keyWallet);
  if (v == null) return null;
  final j = jsonDecode(v) as Map<String, dynamic>;
  return WalletInfo(
    address: j['address'] as String,
    primaryKeyId: j['primaryKeyId'] as String,
    secondaryKeyId: j['secondaryKeyId'] as String,
    primaryScheme: j['primaryScheme'] as String?,
    secondaryScheme: j['secondaryScheme'] as String?,
    current: {
      for (final e
          in ((j['current'] as Map<String, dynamic>?) ?? const {}).entries)
        e.key: [for (final id in e.value as List<dynamic>) id as String],
    },
  );
}

Future<void> saveWalletInfo(AppStore s, WalletInfo? w) => s.set(
  keyWallet,
  w == null
      ? null
      : jsonEncode({
          'address': w.address,
          'primaryKeyId': w.primaryKeyId,
          'secondaryKeyId': w.secondaryKeyId,
          if (w.primaryScheme != null) 'primaryScheme': w.primaryScheme,
          if (w.secondaryScheme != null) 'secondaryScheme': w.secondaryScheme,
          if (w.current.isNotEmpty) 'current': w.current,
        }),
);

/// One wallet's pending sends on one network in the app store, under its
/// address and the chain tag: neither deleting the wallet from the phone nor
/// moving it to another network and back forgets what it may still pay, so no
/// unresolved payment is signed again.
class StoredPendingStore implements PendingStore {
  StoredPendingStore(this._s, String address, String tag)
    : _key = '$keyPending.$address.$tag';
  final AppStore _s;
  final String _key;

  /// Earlier versions kept the sends without the chain tag. The network bound
  /// first after the upgrade takes them over. That it is the one they were made
  /// on is the server's word, so any other starts with them as refused ones:
  /// they warn there, and neither block a payment nor are posted. A final
  /// activation stays with the first: it says nothing of an account elsewhere.
  static Future<void> migrate(AppStore s, String address, String tag) async {
    final old = await s.get('$keyPending.$address');
    final key = '$keyPending.$address.$tag';
    if (old == null) return;
    if (await s.get(key) == null) await s.set(key, old);
    final all = [
      for (final j in jsonDecode(old) as List<dynamic>)
        PendingSend.fromJson(j as Map<String, dynamic>),
    ];
    final count = all.length;
    all.removeWhere((p) => p.isOpening && p.state == SendState.finalized);
    final live = all.where((p) => !SendTracker.ended(p)).toList();
    if (live.isEmpty && all.length == count) return;
    for (final p in live) {
      p
        ..state = SendState.refused
        ..nextPostAt = null;
    }
    await s.set(
      '$keyPending.$address',
      jsonEncode([for (final p in all) p.toJson()]),
    );
  }

  @override
  Future<List<PendingSend>> load() async {
    final v = await _s.get(_key);
    if (v == null) return [];
    return [
      for (final j in jsonDecode(v) as List<dynamic>)
        PendingSend.fromJson(j as Map<String, dynamic>),
    ];
  }

  @override
  Future<void> save(List<PendingSend> all) =>
      _s.set(_key, jsonEncode([for (final p in all) p.toJson()]));
}
