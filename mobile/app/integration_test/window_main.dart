// The program with fake services in its real window, for the desktop workflow:
// what the system tells it when the window is minimised, and that the window's
// close button is refused while a payment is sent and ends the program
// afterwards; and that the window can be kept out of screenshots. It writes what it saw to the file QWID_WINDOW_REPORT names;
// success is "OK" on the last line and the exit code 0.
//
//   flutter build linux --debug -t integration_test/window_main.dart
import 'dart:async';
import 'dart:convert';
import 'dart:ffi';
import 'dart:io';

import 'package:ffi/ffi.dart';
import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:qwidchain/app.dart';
import 'package:qwidchain/storage/password_store.dart';
import 'package:qwidchain/wallet/session.dart';

import '../test/fakes.dart';
import '../test/password_store_test.dart' show FakeVault, good;

final _report = File(Platform.environment['QWID_WINDOW_REPORT']!);
void say(String line) =>
    _report.writeAsStringSync('$line\n', mode: FileMode.append, flush: true);

void main() {
  runZonedGuarded(run, (e, st) {
    say('FAILED: $e\n$st');
    exit(1);
  });
}

class _States with WidgetsBindingObserver {
  final List<String> seen = [];
  @override
  void didChangeAppLifecycleState(AppLifecycleState state) =>
      seen.add(state.name);
}

Future<void> run() async {
  WidgetsFlutterBinding.ensureInitialized();
  final states = _States();
  WidgetsBinding.instance.addObserver(states);
  final h = Harness(keys: unopened);
  final s = Session(
    Services(
      core: h.core,
      secrets: PasswordSecretStore(
        FakeVault(),
        (_) async => Uint8List.fromList(utf8.encode(good)),
      ),
      store: h.store,
      apiFor: (_) => h.api,
      defaultApi: 'https://api.example',
      desktop: true,
      pollInterval: const Duration(seconds: 1),
      now: () => h.now,
    ),
  );
  runApp(QwidChainApp(s));
  await until('the locked screen', () => s.stage == Stage.locked);
  await Future<void>.delayed(const Duration(seconds: 3));
  await s.unlock('r');
  if (!Platform.isLinux) {
    const window = MethodChannel('qwidchain/window');
    await window.invokeMethod<void>('setSecure', true);
    await window.invokeMethod<void>('setSecure', false);
    say('kept out of screenshots, and let in again');
  }

  final q = await s.quote(fakeAddressText('ef' * 20), '1');
  final sent = s.send(q, 'r');
  await until('the activation', () => h.api.posted.isNotEmpty);
  final closes = h.core.closes;
  const said = 'A payment is being sent. Wait until it finishes.';
  for (var i = 1; i <= 2; i++) {
    _window.close();
    await until('the refusal', () => count(said) == 1);
    await Future<void>.delayed(const Duration(seconds: 1));
    check(count(said) == 1, 'the refusal is shown ${count(said)} times');
    check(h.core.closes == closes && s.sending, 'the send was cut');
    say('close button while sending: refused');
  }

  states.seen.clear();
  _window.minimise();
  await until('hidden', () => states.seen.contains('hidden'));
  say('minimised: ${states.seen}');
  h.api.statuses['open1'] = tx('open1', 'confirmed', confirmations: 1);
  h.api.keyState = opened;
  await sent.timeout(const Duration(seconds: 20));
  // The activation is posted again while the server does not know it.
  final payments = h.core.calls.where((c) => c.startsWith('transfer'));
  check(payments.length == 1, 'payments: ${h.core.calls}');
  check(!states.seen.contains('resumed'), 'the window came back by itself');
  say('the payment was sent from the minimised window');
  states.seen.clear();
  _window.restore();
  await until('visible', () => states.seen.contains('inactive'));
  await Future<void>.delayed(const Duration(seconds: 1));
  say('restored: ${states.seen}');

  h.core.closes = 0;
  h.core.onClose = () async {
    check(h.core.closes == 1, 'closed ${h.core.closes} times');
    say('close button afterwards: the wallet is closed');
    say('OK');
  };
  _window.close();
  await Future<void>.delayed(const Duration(seconds: 20));
  say('FAILED: the program is still there');
  exit(1);
}

void check(bool ok, String what) {
  if (!ok) throw StateError(what);
}

Future<void> until(String what, bool Function() ok) async {
  for (var i = 0; i < 200; i++) {
    if (ok()) return;
    await Future<void>.delayed(const Duration(milliseconds: 100));
  }
  throw StateError('no $what');
}

/// How often [text] is on the screen.
int count(String text) {
  var n = 0;
  void look(Element e) {
    if (e.widget case Text(:final data) when data == text) n++;
    e.visitChildren(look);
  }

  WidgetsBinding.instance.rootElement!.visitChildren(look);
  return n;
}

/// The program's window, handled as the user's click would be.
final _Window _window = Platform.isWindows
    ? _Win32()
    : Platform.isMacOS
    ? _Cocoa()
    : _Gtk();

abstract class _Window {
  void close();
  void minimise();
  void restore();
}

class _Win32 implements _Window {
  final _lib = DynamicLibrary.open('user32.dll');
  late final _find = _lib
      .lookupFunction<
        Pointer<Void> Function(Pointer<Utf16>, Pointer<Utf16>),
        Pointer<Void> Function(Pointer<Utf16>, Pointer<Utf16>)
      >('FindWindowW');
  late final _post = _lib
      .lookupFunction<
        Int32 Function(Pointer<Void>, Uint32, IntPtr, IntPtr),
        int Function(Pointer<Void>, int, int, int)
      >('PostMessageW');

  // The title bar's buttons send WM_SYSCOMMAND.
  void _command(int command) {
    final w = _find('FLUTTER_RUNNER_WIN32_WINDOW'.toNativeUtf16(), nullptr);
    check(w != nullptr, 'no window');
    check(_post(w, 0x0112, command, 0) != 0, 'the message was not posted');
  }

  @override
  void close() => _command(0xF060);
  @override
  void minimise() => _command(0xF020);
  @override
  void restore() => _command(0xF120);
}

typedef _Obj = Pointer<Void>;

class _Cocoa implements _Window {
  final _lib = DynamicLibrary.process();
  late final _class = _lib
      .lookupFunction<
        _Obj Function(Pointer<Utf8>),
        _Obj Function(Pointer<Utf8>)
      >('objc_getClass');
  late final _sel = _lib
      .lookupFunction<
        _Obj Function(Pointer<Utf8>),
        _Obj Function(Pointer<Utf8>)
      >('sel_registerName');
  late final _get = _lib
      .lookupFunction<_Obj Function(_Obj, _Obj), _Obj Function(_Obj, _Obj)>(
        'objc_msgSend',
      );
  late final _perform = _lib
      .lookupFunction<
        Void Function(_Obj, _Obj, _Obj, _Obj, Bool),
        void Function(_Obj, _Obj, _Obj, _Obj, bool)
      >('objc_msgSend');

  _Obj _ask(_Obj o, String name) => _get(o, _sel(name.toNativeUtf8()));

  // Left to the event loop, where a click comes from: performClose: runs a loop
  // of its own, and the program must not end in it with Dart code beneath.
  void _tell(String name) {
    final app = _ask(
      _class('NSApplication'.toNativeUtf8()),
      'sharedApplication',
    );
    final w = _ask(_ask(app, 'windows'), 'firstObject');
    check(w != nullptr, 'no window');
    final perform = _sel(
      'performSelectorOnMainThread:withObject:waitUntilDone:'.toNativeUtf8(),
    );
    _perform(w, perform, _sel(name.toNativeUtf8()), nullptr, false);
  }

  @override
  void close() => _tell('performClose:');
  @override
  void minimise() => _tell('miniaturize:');
  @override
  void restore() => _tell('deminiaturize:');
}

final class _GList extends Struct {
  external Pointer<Void> data;
  external Pointer<_GList> next;
}

class _Gtk implements _Window {
  final _lib = DynamicLibrary.open('libgtk-3.so.0');
  late final _all = _lib
      .lookupFunction<Pointer<_GList> Function(), Pointer<_GList> Function()>(
        'gtk_window_list_toplevels',
      );
  late final _visible = _lib
      .lookupFunction<Int32 Function(_Obj), int Function(_Obj)>(
        'gtk_widget_get_visible',
      );

  void _call(String name) {
    for (var l = _all(); l != nullptr; l = l.ref.next) {
      if (_visible(l.ref.data) == 0) continue;
      _lib.lookupFunction<Void Function(_Obj), void Function(_Obj)>(name)(
        l.ref.data,
      );
      return;
    }
    throw StateError('no window');
  }

  @override
  void close() => _call('gtk_window_close');
  @override
  void minimise() => _call('gtk_window_iconify');
  @override
  void restore() => _call('gtk_window_deiconify');
}
