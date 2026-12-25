import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'desktop/vault_progress.dart';
import 'l10n/app_localizations.dart';
import 'screens/found_wallet.dart';
import 'screens/home.dart';
import 'screens/restore.dart';
import 'screens/settings.dart';
import 'screens/unlock.dart';
import 'screens/welcome.dart';
import 'storage/secret_store.dart';
import 'theme.dart';
import 'wallet/session.dart';

/// Locks the wallet's screens after this long in the background.
const backgroundLock = Duration(minutes: 2);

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

  Session get s => widget.session;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    s.addListener(_stageChanged);
    _timer = Timer.periodic(refreshEvery, (_) {
      if (_leftAt == null && s.stage == Stage.ready) s.refresh();
    });
    s.boot();
  }

  @override
  void dispose() {
    _timer?.cancel();
    s.removeListener(_stageChanged);
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  // A stage change replaces whatever was open: a locked or blocked wallet
  // leaves no send or phrase screen behind it.
  void _stageChanged() {
    if (_shown != s.stage) {
      _shown = s.stage;
      _nav.currentState?.popUntil((r) => r.isFirst);
    }
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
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

  @override
  Widget build(BuildContext context) => MaterialApp(
    navigatorKey: _nav,
    onGenerateTitle: (c) => AppLocalizations.of(c)!.appTitle,
    theme: qwidTheme(),
    locale: widget.locale,
    localizationsDelegates:
        widget.delegates ?? AppLocalizations.localizationsDelegates,
    supportedLocales: widget.locales ?? AppLocalizations.supportedLocales,
    // Dark status and navigation icons on the paper ground, on every screen.
    builder: (context, child) => AnnotatedRegion<SystemUiOverlayStyle>(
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
    home: ListenableBuilder(
      listenable: s,
      builder: (context, _) => switch (s.stage) {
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
        Stage.ready => HomeScreen(s),
      },
    ),
  );
}
