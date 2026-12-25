import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:path_provider/path_provider.dart';

import '../app.dart';
import '../core/qwid_core.dart';
import '../l10n/app_localizations.dart';
import '../screens/common.dart';
import '../storage/password_store.dart';
import '../theme.dart';
import '../wallet/session.dart';
import 'password_dialog.dart';
import 'services.dart';

/// Starts the program on Windows, macOS and Linux. With QWID_SELFTEST
/// (a file's path) in the environment it opens no window: it starts as always, runs the
/// core's self-test, writes the result to the file and ends (0: "OK"). On
/// macOS the file must lie in the app's container, as the sandbox lets it
/// write nowhere else.
Future<void> startDesktop(String defaultApi) async {
  final report = Platform.environment['QWID_SELFTEST'] ?? '';
  if (report.isNotEmpty) exit(await _selfTest(File(report)));
  runApp(await desktopApp(_dataDir, defaultApi: defaultApi));
}

Future<int> _selfTest(File report) async {
  try {
    return await packagedSelfTest(
      report,
      start: () async {
        if (await _open((_) async => null, _dataDir) == null) {
          throw StateError('another copy is open');
        }
      },
    );
  } catch (e) {
    stderr.writeln('self-test: $e');
    return 1;
  }
}

Future<Directory> _dataDir() async => desktopDataDir(
  Platform.environment,
  // Not asked for on Windows: asking makes the roaming folder.
  Platform.isWindows ? Directory('') : await getApplicationSupportDirectory(),
);

/// The services on the folder [dir] gives, made if it is not there; null when
/// another copy is open. Nothing in it is touched before its lock is held.
Future<Services?> _open(
  AskPassword ask,
  Future<Directory> Function() dir, {
  String? library,
  String defaultApi = '',
}) async {
  final d = await dir();
  await d.create(recursive: true);
  if (await InstanceLock.take(d) == null) return null;
  return desktopServices(ask, d, library: library, defaultApi: defaultApi);
}

/// The wallet, or the window that says why it cannot start.
Future<Widget> desktopApp(
  Future<Directory> Function() dir, {
  String? library,
  String defaultApi = '',
}) async {
  final navigator = GlobalKey<NavigatorState>();
  try {
    final services = await _open(
      passwordDialog(navigator),
      dir,
      library: library,
      defaultApi: defaultApi,
    );
    if (services == null) return const StartProblem.alreadyOpen();
    return QwidChainApp(Session(services), navigator: navigator);
  } catch (e) {
    return StartProblem(e);
  }
}

/// The whole program when it cannot start: why, and a Close button.
class StartProblem extends StatelessWidget {
  const StartProblem(Object this.error, {super.key, this.close = _exit});
  const StartProblem.alreadyOpen({super.key, this.close = _exit})
    : error = null;

  /// Null: another copy is open.
  final Object? error;
  final VoidCallback close;

  static void _exit() => exit(0);

  @override
  Widget build(BuildContext context) => MaterialApp(
    onGenerateTitle: (c) => tr(c).appTitle,
    theme: qwidTheme(),
    localizationsDelegates: AppLocalizations.localizationsDelegates,
    supportedLocales: AppLocalizations.supportedLocales,
    home: Builder(builder: _body),
  );

  Widget _body(BuildContext context) {
    final l = tr(context);
    final e = error;
    return Scaffold(
      body: Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 520),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              spacing: 16,
              children: [
                Text(
                  e == null ? l.alreadyOpen : l.startFailed,
                  style: Theme.of(context).textTheme.headlineSmall,
                ),
                if (e != null) ...[
                  Text(switch (e) {
                    CoreError() => l.startNoCore,
                    FileSystemException() => l.startNoFolder,
                    _ => l.errGeneric,
                  }),
                  SelectableText(
                    problemDetail(e),
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                ],
                FilledButton(onPressed: close, child: Text(l.close)),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
