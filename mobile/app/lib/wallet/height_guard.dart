import 'dart:convert';

import '../api/models.dart';
import '../storage/app_store.dart';

/// Bounds the block height a server names by the time that passed.
///
/// The height is stamped into what the wallet signs, and no block takes a
/// transaction before its stamp. A server that names a height far ahead could
/// keep the signed bytes and use them weeks later. The first height seen is
/// believed; from then on heights may grow 5% faster than one per block
/// interval, and [slack] on top.
class HeightGuard {
  HeightGuard(this._store, this._now);
  final AppStore _store;
  final DateTime Function() _now;

  /// Two hours of 10-second blocks.
  static const slack = 720;
  static const _pace = 1.05;
  static const _moveAfter = Duration(minutes: 10);

  /// The highest height believed now, for the network [n] is of. Above it
  /// nothing may be signed.
  Future<int> bound(NetworkInfo n) async {
    final now = _now().toUtc();
    final a = _read(await _store.get(keyHeightAnchor), n.chainTag);
    if (a == null) {
      await _write(n.chainTag, n.nodeHeight, now, n.blockInterval);
      return n.nodeHeight + slack;
    }
    if (now.isBefore(a.at)) {
      // The clock went back: count on from now, else no height would be
      // believed until it is where it was.
      await _write(n.chainTag, a.height, now, a.interval);
      return a.height + slack;
    }
    final passed = now.difference(a.at);
    final grown = passed.inSeconds * _pace ~/ a.interval;
    final line = a.height + grown;
    // Down only: a chain slower than the line lowers it, or the room would
    // grow for good. A server far behind the chain does not count, and a
    // height above the line never raises it, or small steps would add up.
    if (n.nodeHeight <= line &&
        line - n.nodeHeight <= slack + grown ~/ 10 &&
        passed >= _moveAfter) {
      await _write(n.chainTag, n.nodeHeight, now, a.interval);
      return n.nodeHeight + slack;
    }
    return line + slack;
  }

  /// The user chose a server: the next height is believed again.
  static Future<void> forget(AppStore store) =>
      store.set(keyHeightAnchor, null);

  /// A note that cannot be stored (a full disk) stops nothing: it is only
  /// missing, as before the first height.
  Future<void> _write(String tag, int height, DateTime at, int interval) =>
      _store
          .set(
            keyHeightAnchor,
            jsonEncode({
              'tag': tag,
              'height': height,
              'at': at.toIso8601String(),
              'interval': interval < 1 ? 1 : interval,
            }),
          )
          .catchError((_) {});

  static ({int height, DateTime at, int interval})? _read(
    String? text,
    String tag,
  ) {
    if (text == null) return null;
    try {
      final j = jsonDecode(text) as Map<String, dynamic>;
      if (j['tag'] != tag) return null;
      return (
        height: j['height'] as int,
        at: DateTime.parse(j['at'] as String),
        interval: j['interval'] as int,
      );
    } catch (_) {
      return null; // unreadable: as if never seen
    }
  }
}
