import 'dart:io';

/// The program's hold on its data folder: a system lock on a file in it,
/// which the system drops when the process ends, however it ends. Two copies
/// would each keep their own list of pending payments.
class InstanceLock {
  InstanceLock._(this._file);
  final RandomAccessFile _file;

  /// The locks this process holds. An open file nothing refers to is closed
  /// by the garbage collector, and its lock would go with it.
  static final List<InstanceLock> held = [];

  /// Takes the lock of [dir], which exists; null when another copy holds it.
  /// Anything else that stops it is a [FileSystemException].
  static Future<InstanceLock?> take(Directory dir) async {
    final path = '${dir.path}${Platform.pathSeparator}qwidchain.lock';
    final file = await File(path).open(mode: FileMode.append);
    try {
      await file.lock(FileLock.exclusive);
    } on FileSystemException catch (e) {
      await file.close();
      if (_heldByAnother.contains(e.osError?.errorCode)) return null;
      rethrow;
    }
    final lock = InstanceLock._(file);
    held.add(lock);
    return lock;
  }

  /// What the system answers for a lock another process holds.
  static final Set<int> _heldByAnother = Platform.isWindows
      ? const {32, 33} // ERROR_SHARING_VIOLATION, ERROR_LOCK_VIOLATION
      : Platform.isMacOS
      ? const {13, 35} // EACCES, EAGAIN
      : const {11, 13}; // EAGAIN, EACCES

  /// The program itself never gives it back: it ends.
  Future<void> release() async {
    held.remove(this);
    await _file.close();
  }
}
