import 'dart:io';

import 'package:flutter/foundation.dart';

import '../api/api_client.dart';
import '../core/ffi_core.dart';
import '../core/native_library.dart';
import '../core/qwid_core.dart';
import '../storage/app_store.dart';
import '../storage/password_store.dart';
import '../wallet/session.dart';

export 'instance_lock.dart';

/// The folder of the settings, the vault and the lock. macOS and Linux:
/// [support], the application support folder. Windows: %LOCALAPPDATA%\
/// QWIDChain, since its support folder is the roaming one a company network
/// copies to its server. Fixed from the first release: another place would
/// mean moving wallets.
Directory desktopDataDir(
  Map<String, String> env,
  Directory support, {
  bool? windows,
}) {
  if (!(windows ?? Platform.isWindows)) return support;
  final local = env['LOCALAPPDATA'] ?? '';
  if (local.isEmpty) {
    throw const FileSystemException('LOCALAPPDATA is not set');
  }
  return Directory('$local\\QWIDChain');
}

/// The server a new wallet talks to unless the build names another
/// (QWID_API); the user can change it in the settings.
const publicApi = 'https://wallet.qwid.org';

/// The services over the core library and the files of [dir], which exists
/// and whose lock this copy holds. [library] is the bundled one unless a test
/// names another.
Future<Services> desktopServices(
  AskPassword ask,
  Directory dir, {
  String? library,
  String defaultApi = '',
}) async {
  // Every path first: setHome changes HOME for the whole process, and a
  // folder looked up afterwards would be another one.
  final settings = File('${dir.path}${Platform.pathSeparator}qwidchain.json');
  final vault = '${dir.path}${Platform.pathSeparator}phrase.vault';
  final native = NativeLibrary(library ?? NativeLibrary.defaultPath());
  await native.call('setHome', args: {'dir': dir.path});
  return Services(
    core: FfiQwidCore(native),
    secrets: PasswordSecretStore(NativeVault(native, vault), ask),
    store: FileAppStore(settings),
    apiFor: (u) => ApiClient(u, debug: kDebugMode),
    defaultApi: defaultApi.isEmpty ? publicApi : defaultApi,
    desktop: true,
  );
}

/// The core's self-test as the packaged program runs it, after [start] (what
/// comes before it): writes "OK" to [report] and gives 0, else the error
/// and 1.
Future<int> packagedSelfTest(
  File report, {
  String? library,
  Future<void> Function()? start,
}) async {
  var said = 'OK';
  try {
    await start?.call();
    await FfiQwidCore(NativeLibrary(library ?? NativeLibrary.defaultPath()))
        .selfTest();
  } catch (e) {
    said = problemDetail(e);
  }
  await report.parent.create(recursive: true);
  await report.writeAsString(said, flush: true);
  return said == 'OK' ? 0 : 1;
}

/// [e] for a report or the small print of a window: a core error with its
/// detail, which its toString leaves out.
String problemDetail(Object e) =>
    e is CoreError ? '${e.code}: ${e.detail}' : '$e';
