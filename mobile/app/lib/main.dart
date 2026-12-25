import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';
import 'package:path_provider/path_provider.dart';

import 'api/api_client.dart';
import 'app.dart';
import 'core/qwid_core.dart';
import 'desktop/start.dart';
import 'storage/app_store.dart';
import 'storage/secret_store.dart';
import 'wallet/session.dart';

/// The server a build talks to unless the user sets another:
/// `flutter build apk --dart-define=QWID_API=https://...`
const defaultApi = String.fromEnvironment('QWID_API');

Future<Services> deviceServices() async {
  final dir = await getApplicationSupportDirectory();
  return Services(
    core: ChannelQwidCore(),
    secrets: deviceSecretStore(),
    store: FileAppStore(File('${dir.path}/qwidchain.json')),
    apiFor: (u) => ApiClient(u, debug: kDebugMode),
    defaultApi: defaultApi,
  );
}

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  if (Platform.isWindows || Platform.isMacOS || Platform.isLinux) {
    return startDesktop(defaultApi);
  }
  runApp(QwidChainApp(Session(await deviceServices())));
}
