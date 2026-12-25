import 'dart:async';
import 'dart:ui' show AppExitResponse;

import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'desktop/shell.dart';
import 'desktop/vault_progress.dart';
import 'l10n/app_localizations.dart';
import 'l10n/desktop_texts.dart';
import 'screens/found_wallet.dart';
import 'screens/home.dart';
import 'screens/restore.dart';
import 'screens/settings.dart';
import 'screens/unlock.dart';
import 'screens/welcome.dart';
import 'storage/secret_store.dart';
import 'theme.dart';
import 'wallet/elapsed.dart';
import 'wallet/session.dart';

/// Locks the wallet's screens after this long in the background; on a desktop,
/// minimised.
const backgroundLock = Duration(minutes: 2);

/// Locks a desktop after this long without keyboard or mouse input.
const desktopIdleLock = Duration(minutes: 5);

/// Balance and pending sends are refreshed this often, only while the app is
/// in front.
const refreshEvery = Duration(seconds: 10);

class QwidChainApp extends StatefulWidget {
  const QwidChainApp(
    this.session, {
    super.key,
    this.navigator,
    this.locale,
    this.delegates,
    this.locales,
  });
  final Session session;

  /// The navigator's key, for one who shows dialogs over the app's screens.
  final GlobalKey<NavigatorState>? navigator;

  /// For tests: another locale and the delegate that serves it.
  final Locale? locale;
  final List<LocalizationsDelegate<dynamic>>? delegates;
  final List<Locale>? locales;

  @override
  State<QwidChainApp> createState() => _QwidChainAppState();
}

class _QwidChainAppState extends State<QwidChainApp>
    with WidgetsBindingObserver {
  DateTime? _leftAt;
  Timer? _timer;
  late final _nav = widget.navigator ?? GlobalKey<NavigatorState>();
  Stage? _shown;

  // On a desktop: the time without input and, while the window is minimised,
  // the time it has been.
  late final _idle = Elapsed(s.s.now);
  Elapsed? _hidden;

  /// A lock is due and waits for the send in progress.
  bool _lockDue = false;

  /// The key now handled locked the wallet, and does nothing else.
  bool _keySpent = false;

  /// The first screen is taken away for a frame, with what was typed in it.
  bool _blank = false;

  AppLifecycleListener? _exits;
  final _messages = GlobalKey<ScaffoldMessengerState>();

  Session get s => widget.session;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    s.addListener(_stageChanged);
    _timer = Timer.periodic(refreshEvery, (_) {
      if (s.s.desktop) _lockIfDue();
      final inFront = _leftAt == null && _hidden == null;
      if (inFront && s.stage == Stage.ready) s.refresh();
    });
    if (s.s.desktop) {
      _idle.restart();
      _exits = AppLifecycleListener(onExitRequested: _exitAsked);
      HardwareKeyboard.instance.addHandler(_key);
      FocusManager.instance.addEarlyKeyEventHandler(_spentKey);
    }
    s.boot();
  }

  @override
  void dispose() {
    _timer?.cancel();
    if (_exits != null) {
      _exits!.dispose();
      HardwareKeyboard.instance.removeHandler(_key);
      FocusManager.instance.removeEarlyKeyEventHandler(_spentKey);
    }
    s.removeListener(_stageChanged);
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  // A stage change replaces whatever was open: a locked or blocked wallet
  // leaves no send or phrase screen behind it.
  void _stageChanged() {
    if (_shown != s.stage) {
      _shown = s.stage;
      _lockDue = false;
      _nav.currentState?.popUntil((r) => r.isFirst);
    }
  }

  /// Locks a desktop left alone, or minimised, for too long; true when it did.
  /// Without an open wallet nothing the user typed or was shown stays, the
  /// recovery words above all: the first screen is back.
  bool _lockIfDue() {
    final idle = _idle.time >= desktopIdleLock;
    if (s.stage == Stage.ready) {
      final hidden = _hidden?.time ?? Duration.zero;
      _lockDue = _lockDue || idle || hidden >= backgroundLock;
      if (!_lockDue) return false;
      s.lock();
      if (s.stage == Stage.ready) return false;
      _idle.restart();
      return true;
    }
    if (!idle || s.stage == Stage.starting) return false;
    // A wallet being sealed is recorded first; then it is locked.
    if (s.s.secrets case PasswordSecrets(:final working) when working.value) {
      return false;
    }
    _idle.restart();
    s.abandon();
    _nav.currentState?.popUntil((r) => r.isFirst);
    setState(() => _blank = true);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) setState(() => _blank = false);
    });
    return true;
  }

  /// The user is there; true when that comes too late.
  bool _input() {
    if (_lockIfDue()) return true;
    _idle.restart();
    return false;
  }

  void _pointer(PointerEvent e) {
    // Windows repeats the mouse's position when windows change under it.
    if (e is PointerHoverEvent && e.delta == Offset.zero) return;
    if (_input() && e is PointerDownEvent) {
      GestureBinding.instance.cancelPointer(e.pointer);
    }
  }

  bool _key(KeyEvent e) => _keySpent = !e.synthesized && _input();

  // The focused widget gets a key whatever [_key] answers.
  KeyEventResult _spentKey(KeyEvent _) =>
      _keySpent ? KeyEventResult.handled : KeyEventResult.ignored;

  Future<AppExitResponse> _exitAsked() async {
    if (s.sending) {
      final l = AppLocalizations.of(_nav.currentContext!)!;
      _messages.currentState!
        ..removeCurrentSnackBar()
        ..showSnackBar(SnackBar(content: Text(l.closeWhileSending)));
      return AppExitResponse.cancel;
    }
    await s.close();
    return AppExitResponse.exit;
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (s.s.desktop) {
      // Inactive is only without the focus.
      if (state == AppLifecycleState.hidden) {
        _hidden ??= Elapsed(s.s.now);
      } else if (state != AppLifecycleState.paused &&
          state != AppLifecycleState.detached) {
        final locked = _hidden != null && _lockIfDue();
        _hidden = null;
        if (state == AppLifecycleState.resumed &&
            !locked &&
            s.stage == Stage.ready) {
          s.refresh();
        }
      }
      return;
    }
    if (state == AppLifecycleState.resumed) {
      s.inFront = true;
      final left = _leftAt;
      _leftAt = null;
      if (left != null && s.s.now().difference(left) >= backgroundLock) {
        s.lock();
      } else if (s.stage == Stage.ready) {
        s.refresh();
      }
    } else if (state == AppLifecycleState.paused ||
        state == AppLifecycleState.hidden) {
      s.inFront = false;
      _leftAt ??= s.s.now();
    }
  }

  /// On a desktop, [_input] from the mouse over every screen and dialog.
  Widget _watched(Widget child) => s.s.desktop
      ? Listener(
          behavior: HitTestBehavior.translucent,
          onPointerDown: _pointer,
          onPointerMove: _pointer,
          onPointerHover: _pointer,
          onPointerSignal: _pointer,
          onPointerPanZoomStart: _pointer,
          onPointerPanZoomUpdate: _pointer,
          child: child,
        )
      : child;

  @override
  Widget build(BuildContext context) => MaterialApp(
    navigatorKey: _nav,
    scaffoldMessengerKey: _messages,
    onGenerateTitle: (c) => AppLocalizations.of(c)!.appTitle,
    theme: s.s.desktop ? desktopTheme() : qwidTheme(),
    locale: widget.locale,
    localizationsDelegates:
        widget.delegates ??
        (s.s.desktop ? desktopTexts : AppLocalizations.localizationsDelegates),
    supportedLocales: widget.locales ?? AppLocalizations.supportedLocales,
    // Dark status and navigation icons on the paper ground, on every screen.
    builder: (context, child) => _watched(
      AnnotatedRegion<SystemUiOverlayStyle>(
        value: const SystemUiOverlayStyle(
          statusBarColor: Color(0x00000000),
          statusBarIconBrightness: Brightness.dark,
          statusBarBrightness: Brightness.light,
          systemNavigationBarColor: paper,
          systemNavigationBarIconBrightness: Brightness.dark,
        ),
        child: switch (s.s.secrets) {
          PasswordSecrets(:final working) => VaultProgress(
            working,
            child: child!,
          ),
          _ => child!,
        },
      ),
    ),
    home: ListenableBuilder(
      listenable: s,
      builder: (context, _) => _placed(s, switch (s.stage) {
        _ when _blank => const Scaffold(),
        Stage.starting => const Scaffold(
          body: Center(child: CircularProgressIndicator()),
        ),
        Stage.needsApi => ApiAddressScreen(s),
        Stage.blocked => BlockedScreen(s),
        Stage.noWallet =>
          s.foundVault == FoundVault.none
              ? WelcomeScreen(s)
              : FoundWalletScreen(s),
        // No password opens a vault that is not there: the words at once.
        Stage.locked =>
          s.canForgetPassword && s.phraseLost
              ? RestoreScreen(s, reenter: true)
              : UnlockScreen(s),
        Stage.ready => s.s.desktop ? DesktopShell(s) : HomeScreen(s),
      }),
    ),
  );
}

/// On a desktop every screen but the open wallet's stands in one column.
Widget _placed(Session s, Widget screen) =>
    s.s.desktop && screen is! DesktopShell
    ? ContentColumn(child: screen)
    : screen;
