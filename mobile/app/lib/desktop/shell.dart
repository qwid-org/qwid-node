import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../l10n/app_localizations.dart';
import '../screens/common.dart';
import '../screens/contracts.dart';
import '../screens/history.dart';
import '../screens/home.dart';
import '../screens/receive.dart';
import '../screens/send.dart';
import '../screens/settings.dart';
import '../screens/staking.dart';
import '../theme.dart';
import '../wallet/session.dart';

/// From this width the navigation stands beside the content.
const wideFrom = 900.0;

/// The content's widest column.
const contentWidth = 720.0;

/// What the navigation opens. [name] is also the route's.
enum ShellEntry {
  home(Icons.home_outlined),
  send(Icons.north_east),
  receive(Icons.south_west),
  staking(Icons.savings_outlined),
  contracts(Icons.description_outlined),
  history(Icons.schedule),
  settings(Icons.settings_outlined);

  const ShellEntry(this.icon);
  final IconData icon;

  String text(AppLocalizations l) => switch (this) {
    home => l.home,
    send => l.send,
    receive => l.receive,
    staking => l.stakingTitle,
    contracts => l.contractsTitle,
    history => l.history,
    settings => l.settings,
  };

  Widget screen(Session s) => switch (this) {
    home => HomeScreen(s),
    send => SendScreen(s),
    receive => ReceiveScreen(s.addressText),
    staking => StakingScreen(s),
    contracts => ContractsScreen(s),
    history => HistoryScreen(s),
    settings => SettingsScreen(s),
  };
}

/// [child] in the content's column, on the paper it stands on.
class ContentColumn extends StatelessWidget {
  const ContentColumn({super.key, required this.child});
  final Widget child;
  @override
  Widget build(BuildContext context) => ColoredBox(
    color: paper,
    child: Center(
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: contentWidth),
        child: child,
      ),
    ),
  );
}

/// The look on a desktop: a screen opens at once, in the content's column.
ThemeData desktopTheme() => qwidTheme().copyWith(
  pageTransitionsTheme: PageTransitionsTheme(
    builders: {for (final p in TargetPlatform.values) p: const _InColumn()},
  ),
);

class _InColumn extends PageTransitionsBuilder {
  const _InColumn();
  @override
  Widget buildTransitions<T>(
    PageRoute<T> route,
    BuildContext context,
    Animation<double> animation,
    Animation<double> secondaryAnimation,
    Widget child,
  ) =>
      // The app's first screen may be the shell, which has the whole window.
      route.isFirst ? child : ContentColumn(child: child);
}

/// An open wallet on a desktop: the phone's screens in one readable column,
/// with a fixed navigation beside it in a wide window. The screens keep their
/// state when the window is resized.
class DesktopShell extends StatefulWidget {
  const DesktopShell(this.session, {super.key});
  final Session session;

  /// Null on a phone. The caller is built again when [DesktopShellState.wide]
  /// changes.
  static DesktopShellState? maybeOf(BuildContext c) =>
      c.dependOnInheritedWidgetOfExactType<_Scope>()?.state;

  @override
  State<DesktopShell> createState() => DesktopShellState();
}

class _Scope extends InheritedWidget {
  const _Scope(this.state, this.wide, {required super.child});
  final DesktopShellState state;
  final bool wide;
  @override
  bool updateShouldNotify(_Scope old) => wide != old.wide;
}

class DesktopShellState extends State<DesktopShell> {
  final _nav = GlobalKey<NavigatorState>();
  late final _routes = _Routes(() {
    // Routes also change while the tree is built.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) setState(() {});
    });
  });

  bool _wide = false;
  bool get wide => _wide;

  bool _busy = false;

  /// While a payment is sent nothing else is opened.
  set busy(bool on) {
    if (mounted && on != _busy) setState(() => _busy = on);
  }

  void goHome() => _open(ShellEntry.home);

  void _open(ShellEntry e) {
    // A screen that must not be left (it holds the way back) stays.
    if (_busy ||
        _routes.top?.popDisposition == RoutePopDisposition.doNotPop ||
        (e == _routes.entry &&
            _routes.depth == (e == ShellEntry.home ? 1 : 2))) {
      return;
    }
    final nav = _nav.currentState!;
    if (e == ShellEntry.home) return nav.popUntil((r) => r.isFirst);
    nav.pushAndRemoveUntil(
      PageRouteBuilder<void>(
        settings: RouteSettings(name: e.name),
        pageBuilder: (_, _, _) => e.screen(widget.session),
        transitionDuration: Duration.zero,
        reverseTransitionDuration: Duration.zero,
      ),
      (r) => r.isFirst,
    );
  }

  @override
  Widget build(BuildContext context) {
    _wide = MediaQuery.sizeOf(context).width >= wideFrom;
    return CallbackShortcuts(
      bindings: {
        const SingleActivator(LogicalKeyboardKey.escape): () =>
            _nav.currentState?.maybePop(),
      },
      child: Material(
        color: paper,
        child: Row(
          children: [
            if (_wide) ...[
              FocusTraversalGroup(child: _navigation(context)),
              const VerticalDivider(width: 1, thickness: 1, color: line),
            ],
            Expanded(
              // Of its own: a route hides what was painted before it from
              // screen readers, and that is the navigation.
              child: Semantics(
                container: true,
                explicitChildNodes: true,
                child: ContentColumn(
                  child: FocusTraversalGroup(
                    child: _Scope(
                      this,
                      _wide,
                      child: Navigator(
                        key: _nav,
                        observers: [_routes],
                        // Tab goes on to the navigation.
                        routeTraversalEdgeBehavior:
                            TraversalEdgeBehavior.parentScope,
                        onGenerateRoute: (_) => MaterialPageRoute<void>(
                          builder: (_) => ListenableBuilder(
                            listenable: widget.session,
                            builder: (_, _) => HomeScreen(widget.session),
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _navigation(BuildContext context) {
    final l = tr(context);
    Widget entry(ShellEntry e) => _Entry(
      key: Key('nav-${e.name}'),
      icon: e.icon,
      text: e.text(l),
      selected: e == _routes.entry,
      onPressed: _busy ? null : () => _open(e),
    );
    return SafeArea(
      child: SizedBox(
        width: 220,
        // A low window scrolls; a high one keeps the last two at its foot.
        child: CustomScrollView(
          primary: false,
          slivers: [
            SliverFillRemaining(
              hasScrollBody: false,
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 12,
                  vertical: 20,
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    const Padding(
                      padding: EdgeInsets.only(left: 12, bottom: 24),
                      child: Align(
                        alignment: Alignment.centerLeft,
                        child: QwidLogo(size: 18),
                      ),
                    ),
                    for (final e in ShellEntry.values)
                      if (e != ShellEntry.settings) entry(e),
                    const Spacer(),
                    entry(ShellEntry.settings),
                    _Entry(
                      key: const Key('nav-lock'),
                      icon: Icons.lock_outline,
                      text: l.lockNow,
                      selected: false,
                      onPressed: _busy ? null : widget.session.lock,
                    ),
                  ],
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _Entry extends StatelessWidget {
  const _Entry({
    super.key,
    required this.icon,
    required this.text,
    required this.selected,
    required this.onPressed,
  });
  final IconData icon;
  final String text;
  final bool selected;
  final VoidCallback? onPressed;
  @override
  Widget build(BuildContext context) => MergeSemantics(
    child: Semantics(
      selected: selected,
      child: TextButton.icon(
        onPressed: onPressed,
        icon: Icon(icon, size: 20),
        label: Text(text),
        style: TextButton.styleFrom(
          foregroundColor: selected ? clay : ink,
          backgroundColor: selected ? cream : null,
          alignment: Alignment.centerLeft,
          minimumSize: const Size.fromHeight(46),
          padding: const EdgeInsets.symmetric(horizontal: 12),
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(12),
          ),
        ),
      ),
    ),
  );
}

/// The routes above one another, the first screen lowest.
class _Routes extends NavigatorObserver {
  _Routes(this._changed);
  final VoidCallback _changed;
  final _stack = <Route<dynamic>>[];

  int get depth => _stack.length;
  Route<dynamic>? get top => _stack.lastOrNull;

  /// The entry whose screens are open.
  ShellEntry get entry => depth < 2
      ? ShellEntry.home
      : ShellEntry.values.asNameMap()[_stack[1].settings.name] ??
            ShellEntry.home;

  @override
  void didPush(Route<dynamic> route, Route<dynamic>? previousRoute) {
    _stack.add(route);
    _changed();
  }

  @override
  void didPop(Route<dynamic> route, Route<dynamic>? previousRoute) =>
      didRemove(route, previousRoute);

  @override
  void didRemove(Route<dynamic> route, Route<dynamic>? previousRoute) {
    _stack.remove(route);
    _changed();
  }
}
