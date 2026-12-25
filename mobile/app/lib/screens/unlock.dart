import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'remove_wallet.dart';
import 'restore.dart';
import 'settings.dart';

class UnlockScreen extends StatefulWidget {
  const UnlockScreen(this.session, {super.key});
  final Session session;
  @override
  State<UnlockScreen> createState() => _UnlockScreenState();
}

class _UnlockScreenState extends State<UnlockScreen> {
  String _error = '';

  Future<void> _unlock() async {
    final l = tr(context);
    try {
      await widget.session.unlock(l.unlockReason);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(l, e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return Scaffold(
      body: SafeArea(
        child: Padding(
          padding: pagePadding,
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              const Align(alignment: Alignment.centerLeft, child: QwidLogo()),
              const SizedBox(height: 40),
              Text(l.unlockTitle, style: display(44)),
              ErrorLine(_error),
              gap,
              FilledButton(
                key: const Key('unlock'),
                onPressed: _unlock,
                child: Text(l.unlockAction),
              ),
              if (widget.session.canForgetPassword) ...[
                gap,
                TextButton(
                  key: const Key('forgot-password'),
                  onPressed: () => Navigator.of(context).push(
                    MaterialPageRoute<void>(
                      builder: (_) =>
                          RestoreScreen(widget.session, reenter: true),
                    ),
                  ),
                  child: Text(l.forgotPassword),
                ),
                RemoveWalletButton(
                  widget.session,
                  onError: (e) => setState(() => _error = e),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}

/// The app cannot go on: the reason, and a way to try again.
class BlockedScreen extends StatefulWidget {
  const BlockedScreen(this.session, {super.key});
  final Session session;
  @override
  State<BlockedScreen> createState() => _BlockedScreenState();
}

class _BlockedScreenState extends State<BlockedScreen> {
  String _error = '';
  Session get session => widget.session;

  Future<void> _switch() async {
    final l = tr(context);
    try {
      await session.acceptNewNetwork(l.unlockReason);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(l, e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final code = session.blockCode;
    return Scaffold(
      body: SafeArea(
        child: Padding(
          padding: pagePadding,
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              const Align(alignment: Alignment.centerLeft, child: QwidLogo()),
              const SizedBox(height: 40),
              Text(l.blockedTitle, style: display(38)),
              gap,
              Text(
                errorText(l, AppError(session.blockCode)),
                key: const Key('blocked-reason'),
              ),
              gap,
              ErrorLine(_error),
              FilledButton(
                key: const Key('retry'),
                onPressed: session.boot,
                child: Text(l.retry),
              ),
              if (session.api != null ||
                  code == 'unreachable' ||
                  code == 'insecure_address' ||
                  code == 'bad_answer' ||
                  code == 'other_network') ...[
                gap,
                OutlinedButton(
                  key: const Key('change-server'),
                  onPressed: () => Navigator.of(context).push(
                    MaterialPageRoute<void>(
                      builder: (_) => ApiAddressScreen(session),
                    ),
                  ),
                  child: Text(l.changeServer),
                ),
              ],
              if (code == 'other_network') ...[
                gap,
                Text(
                  l.switchNetworkNote,
                  style: Theme.of(context).textTheme.bodySmall,
                ),
                TextButton(
                  key: const Key('switch-network'),
                  onPressed: _switch,
                  child: Text(l.switchNetwork),
                ),
                // Switching takes the password, which may be forgotten.
                if (session.s.desktop)
                  RemoveWalletButton(
                    session,
                    onError: (e) => setState(() => _error = e),
                  ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
