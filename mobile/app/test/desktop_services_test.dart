// The desktop's start: its data folder, one copy at a time, the services it
// runs with, the packaged self-test and what a failed start shows.
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:path_provider/path_provider.dart';
import 'package:qwidchain/app.dart';
import 'package:qwidchain/core/ffi_core.dart';
import 'package:qwidchain/core/qwid_core.dart';
import 'package:qwidchain/desktop/ask_password.dart';
import 'package:qwidchain/desktop/services.dart';
import 'package:qwidchain/desktop/start.dart';
import 'package:qwidchain/l10n/app_localizations_en.dart';
import 'package:qwidchain/main.dart';
import 'package:qwidchain/storage/app_store.dart';
import 'package:qwidchain/storage/password_store.dart';
import 'package:qwidchain/storage/secret_store.dart';

import 'fakes.dart';

final built = File(
  Platform.isWindows
      ? 'native/windows/qwidcore.dll'
      : Platform.isMacOS
      ? 'native/macos/libqwidcore.dylib'
      : 'native/linux/libqwidcore.so',
);

Future<Uint8List?> never(PasswordPrompt p) async =>
    fail('no password is asked for here');

/// Another process holding, or refused, the lock of [dir].
Future<(Process, String)> anotherCopy(Directory dir) async {
  final name = Platform.isWindows ? 'dart.exe' : 'dart';
  final p = await Process.start(
    '${Platform.environment['FLUTTER_ROOT']}/bin/cache/dart-sdk/bin/$name',
    [
      '--packages=.dart_tool/package_config.json',
      'test/instance_lock_holder.dart',
      dir.path,
    ],
  );
  addTearDown(() async {
    p.kill(ProcessSignal.sigkill);
    await p.exitCode;
  });
  final errors = p.stderr.transform(utf8.decoder).join();
  final said = await p.stdout
      .transform(utf8.decoder)
      .transform(const LineSplitter())
      .firstWhere((_) => true, orElse: () => '');
  if (said.isEmpty) fail('the other copy said nothing: ${await errors}');
  return (p, said);
}

void main() {
  final l = AppLocalizationsEn();
  late Directory temp;
  setUp(() => temp = Directory.systemTemp.createTempSync('qwid Łódź '));
  tearDown(() async {
    // Windows deletes no folder with an open file in it.
    for (final lock in [...InstanceLock.held]) {
      await lock.release();
    }
    temp.deleteSync(recursive: true);
  });

  group('desktopDataDir', () {
    final support = Directory('/home/a/.local/share/org.qwid.qwidchain');

    test('Windows: the local folder, never the roaming one', () {
      const env = {
        'LOCALAPPDATA': r'C:\Users\Żaneta\AppData\Local',
        'APPDATA': r'C:\Users\Żaneta\AppData\Roaming',
      };
      expect(
        desktopDataDir(env, support, windows: true).path,
        r'C:\Users\Żaneta\AppData\Local\QWIDChain',
      );
      for (final missing in [
        {'APPDATA': r'C:\Users\a\AppData\Roaming'},
        {'APPDATA': r'C:\Users\a\AppData\Roaming', 'LOCALAPPDATA': ''},
      ]) {
        expect(
          () => desktopDataDir(missing, support, windows: true),
          throwsA(isA<FileSystemException>()),
        );
      }
    });

    test('macOS and Linux: the application support folder', () {
      const env = {'LOCALAPPDATA': '/elsewhere'};
      expect(desktopDataDir(env, support, windows: false).path, support.path);
    });
  });

  test('one copy at a time, and the next once the first is killed', () async {
    final (first, said) = await anotherCopy(temp);
    expect(said, 'held');
    expect(await InstanceLock.take(temp), isNull);
    final (second, answer) = await anotherCopy(temp);
    expect(answer, 'refused');
    expect(await second.exitCode, 0);

    first.kill(ProcessSignal.sigkill);
    await first.exitCode;
    expect(await InstanceLock.take(temp), isNotNull);
  }, timeout: const Timeout(Duration(minutes: 2)));

  test('a second take in this process is refused, the first kept', () async {
    final taken = await Future.wait([
      InstanceLock.take(temp),
      InstanceLock.take(temp),
    ]);
    expect(taken.nonNulls, hasLength(1));
    expect(await InstanceLock.take(Directory('${temp.path}/.')), isNull);
    final (_, said) = await anotherCopy(temp);
    expect(said, 'refused');

    await taken.nonNulls.single.release();
    expect(await InstanceLock.take(temp), isNotNull);
  }, timeout: const Timeout(Duration(minutes: 2)));

  test('a folder that cannot hold the lock is an error, not a copy', () async {
    final file = File('${temp.path}/file')..createSync();
    await expectLater(
      InstanceLock.take(Directory(file.path)),
      throwsA(isA<FileSystemException>()),
    );
  });

  test('the phone keeps its services', () async {
    TestWidgetsFlutterBinding.ensureInitialized();
    const channel = MethodChannel('plugins.flutter.io/path_provider');
    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(channel, (_) async => temp.path);
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    expect((await getApplicationSupportDirectory()).path, temp.path);

    final s = await deviceServices();
    expect(s.desktop, isFalse);
    expect(s.core, isA<ChannelQwidCore>());
    expect(s.secrets, isA<VaultSecretStore>());
    expect(s.store, isA<FileAppStore>());
    await s.store.set('a', 'b');
    expect(File('${temp.path}/qwidchain.json').existsSync(), isTrue);
    expect(temp.listSync(), hasLength(1));
  });

  if (!built.existsSync()) {
    final why =
        '${built.path} is not built: run mobile/build/bind-desktop.sh first';
    if (Platform.environment.containsKey('CI')) {
      test('the desktop core library is built', () => fail(why));
    } else {
      test('with the desktop core library', () {}, skip: why);
    }
  } else {
    withLibrary(() => temp);
  }

  test('packagedSelfTest reports a library that is not there', () async {
    final report = File('${temp.path}/new/report');
    final code = await packagedSelfTest(
      report,
      library: '${temp.path}/no-library',
    );
    expect(code, 1);
    final said = report.readAsStringSync();
    expect(said, isNot(contains('OK')));
    expect(said, contains('no-library'));
  });

  test('packagedSelfTest reports a start that failed', () async {
    final report = File('${temp.path}/report');
    final code = await packagedSelfTest(
      report,
      start: () async => throw const FileSystemException('no folder'),
    );
    expect(code, 1);
    expect(report.readAsStringSync(), contains('no folder'));
  });

  group('a start that failed', () {
    Future<void> shown(WidgetTester t, Widget app) async {
      await t.pumpWidget(app);
      await t.pumpAndSettle();
    }

    testWidgets('a second copy says so and closes', (t) async {
      var closed = 0;
      await shown(t, StartProblem.alreadyOpen(close: () => closed++));
      expect(find.text('QWIDChain is already open.'), findsOneWidget);
      await t.tap(find.text('Close'));
      expect(closed, 1);
    });

    testWidgets('no library', (t) async {
      const e = CoreError('internal', 'the wallet core does not load: x');
      await shown(t, StartProblem(e));
      expect(find.text(l.startFailed), findsOneWidget);
      expect(find.text(l.startNoCore), findsOneWidget);
      expect(find.textContaining('does not load: x'), findsOneWidget);
    });

    testWidgets('no folder', (t) async {
      await shown(
        t,
        const StartProblem(FileSystemException('denied', '/data/lock')),
      );
      expect(find.text(l.startNoFolder), findsOneWidget);
      expect(find.textContaining('/data/lock'), findsOneWidget);
    });

    testWidgets('desktopApp puts it in a window', (t) async {
      late Widget app;
      await t.runAsync(() async {
        app = await desktopApp(
          () async => Directory('${temp.path}/data'),
          library: '${temp.path}/no-library',
        );
      });
      expect(app, isA<StartProblem>());
      await shown(t, app);
      expect(find.text(l.startNoCore), findsOneWidget);
    });
  });

  group('the password dialog', () {
    late Future<Uint8List?> answer;
    Future<void> ask(WidgetTester t, PasswordPrompt p) async {
      final navigator = GlobalKey<NavigatorState>();
      final h = Harness(withWallet: false);
      await t.pumpWidget(QwidChainApp(h.session, navigator: navigator));
      await t.pumpAndSettle();
      answer = askInDialog(navigator)(p);
      await t.pumpAndSettle();
    }

    testWidgets('gives what was typed, as UTF-8', (t) async {
      await ask(t, const PasswordPrompt(reason: 'Unlock it'));
      expect(find.text('Unlock it'), findsOneWidget);
      final field = t.widget<TextField>(find.byType(TextField));
      expect(field.obscureText, isTrue);
      await t.enterText(find.byType(TextField), 'zażółć gęślą');
      await t.tap(find.text(l.continueLabel));
      await t.pumpAndSettle();
      expect(utf8.decode((await answer)!), 'zażółć gęślą');
      await t.pumpWidget(const SizedBox());
    });

    testWidgets('Cancel gives nothing; a wrong one is said', (t) async {
      await ask(t, const PasswordPrompt(reason: 'Unlock it', wrong: true));
      expect(find.text(l.errVaultPassword), findsOneWidget);
      await t.tap(find.text(l.cancel));
      await t.pumpAndSettle();
      expect(await answer, isNull);
      await t.pumpWidget(const SizedBox());
    });
  });
}

/// What needs the library mobile/build/bind-desktop.sh builds.
void withLibrary(Directory Function() temp) {
  test('desktopServices: everything under the one folder', () async {
    final dir = Directory('${temp().path}/data')..createSync();
    final s = await desktopServices(
      (p) async => Uint8List.fromList(utf8.encode('correct password')),
      dir,
      library: built.absolute.path,
      defaultApi: 'https://api.example',
    );
    expect(s.desktop, isTrue);
    expect(s.core, isA<FfiQwidCore>());
    expect(s.defaultApi, 'https://api.example');
    await s.core.selfTest();
    await s.store.set('a', 'b');
    await s.secrets.savePhrase(Uint8List.fromList(utf8.encode('words')));
    expect(
      [
        for (final f in dir.listSync())
          if (f is File) f.uri.pathSegments.last,
      ]..sort(),
      ['phrase.vault', 'qwidchain.json'],
    );
    expect(utf8.decode(await s.secrets.readPhrase('')), 'words');
  });

  test('packagedSelfTest writes OK', () async {
    final report = File('${temp().path}/new/report');
    var started = false;
    final code = await packagedSelfTest(
      report,
      library: built.absolute.path,
      start: () async => started = true,
    );
    expect(report.readAsStringSync(), 'OK');
    expect(code, 0);
    expect(started, isTrue);
  });

  test('desktopApp: the wallet, behind the lock of a new folder', () async {
    final dir = Directory('${temp().path}/not/there/yet');
    final app = await desktopApp(() async => dir, library: built.absolute.path);
    expect(app, isA<QwidChainApp>());
    final (_, said) = await anotherCopy(dir);
    expect(said, 'refused');
  });

  test('desktopApp: another copy is open', () async {
    final (_, said) = await anotherCopy(temp());
    expect(said, 'held');
    // The library is not even looked for.
    final app = await desktopApp(() async => temp(), library: '/none');
    expect((app as StartProblem).error, isNull);
  });
}
