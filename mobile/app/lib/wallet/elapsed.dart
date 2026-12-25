/// The time a clock went forward since the start, looked at often enough. A
/// clock set back takes nothing away, and so cannot hold a time limit off.
class Elapsed {
  Elapsed(this._now) : _seen = _now();
  final DateTime Function() _now;
  DateTime _seen;
  Duration _sum = Duration.zero;

  Duration get time {
    final n = _now();
    if (n.isAfter(_seen)) _sum += n.difference(_seen);
    _seen = n;
    return _sum;
  }

  void restart() {
    _seen = _now();
    _sum = Duration.zero;
  }
}
