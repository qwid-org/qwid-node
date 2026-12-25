import 'dart:io';

/// The program's hold on its data folder: a system lock on a file in it,
/// which the system drops when the process ends, however it ends. Two copies
/// would each keep their own list of pending payments.
///
/// The lock is on the file, not on its name: on Linux and macOS whoever
/// deletes qwidchain.lock while a copy runs lets another copy start, on a new
/// file. Windows deletes no open file.
class InstanceLock {
  InstanceLock._(this._folder, this._file);
  final String _folder;
  final RandomAccessFile _file;

  /// The locks this process holds. An open file nothing refers to is closed
  /// by the garbage collector, and its lock would go with it.
  static final List<InstanceLock> held = [];

  /// The folders this process holds or is taking. On Linux and macOS a lock
  /// belongs to the process: the system would grant it a second one on the
  /// same file, and closing either file would drop both.
  static final Set<String> _folders = {};

  /// Takes the lock of [dir], which exists; null when another copy, or this
  /// process, holds it. Anything else that stops it is a
  /// [FileSystemException].
  static Future<InstanceLock?> take(Directory dir) async {
    // One name for the folder, however [dir] writes it.
    final folder = dir.resolveSymbolicLinksSync();
    if (!_folders.add(folder)) return null;
    InstanceLock? lock;
    try {
      final file = await _open(dir);
      if (file != null) held.add(lock = InstanceLock._(folder, file));
      return lock;
    } finally {
      if (lock == null) _folders.remove(folder);
    }
  }

  /// The lock file, locked; null when another process holds it.
  static Future<RandomAccessFile?> _open(Directory dir) async {
    final path = '${dir.path}${Platform.pathSeparator}qwidchain.lock';
    final file = await File(path).open(mode: FileMode.append);
    try {
      await file.lock(FileLock.exclusive);
    } on FileSystemException catch (e) {
      await file.close();
      if (_heldByAnother.contains(e.osError?.errorCode)) return null;
      rethrow;
    }
    return file;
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
    _folders.remove(_folder);
  }
}
