import 'dart:convert';
import 'dart:io';

import '../wallet/pending_store.dart';
import '../wallet/send_planner.dart';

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
  Future<void> set(String key, String? value) async => value == null ? values.remove(key) : values[key] = value;
}

class FileAppStore implements AppStore {
  FileAppStore(this._file);
  final File _file;
  Map<String, dynamic>? _cache;

  Future<Map<String, dynamic>> _load() async {
    if (_cache != null) return _cache!;
    try {
      _cache = jsonDecode(await _file.readAsString()) as Map<String, dynamic>;
    } catch (_) {
      _cache = {};
    }
    return _cache!;
  }

  @override
  Future<String?> get(String key) async => (await _load())[key] as String?;

  @override
  Future<void> set(String key, String? value) async {
    final m = await _load();
    value == null ? m.remove(key) : m[key] = value;
    final tmp = File('${_file.path}.tmp');
    await tmp.writeAsString(jsonEncode(m), flush: true);
    await tmp.rename(_file.path);
  }
}

const keyChainTag = 'chainTag';
const keyApiBase = 'apiBase';
const keyWallet = 'wallet';
const keyPending = 'pending';

Future<WalletInfo?> loadWalletInfo(AppStore s) async {
  final v = await s.get(keyWallet);
  if (v == null) return null;
  final j = jsonDecode(v) as Map<String, dynamic>;
  return WalletInfo(
      address: j['address'] as String, primaryKeyId: j['primaryKeyId'] as String, secondaryKeyId: j['secondaryKeyId'] as String);
}

Future<void> saveWalletInfo(AppStore s, WalletInfo? w) => s.set(
    keyWallet,
    w == null ? null : jsonEncode({'address': w.address, 'primaryKeyId': w.primaryKeyId, 'secondaryKeyId': w.secondaryKeyId}));

/// Pending sends in the app store.
class StoredPendingStore implements PendingStore {
  StoredPendingStore(this._s);
  final AppStore _s;
  @override
  Future<List<PendingSend>> load() async {
    final v = await _s.get(keyPending);
    if (v == null) return [];
    return [for (final j in jsonDecode(v) as List<dynamic>) PendingSend.fromJson(j as Map<String, dynamic>)];
  }

  @override
  Future<void> save(List<PendingSend> all) => _s.set(keyPending, jsonEncode([for (final p in all) p.toJson()]));
}
