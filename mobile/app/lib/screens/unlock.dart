import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';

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
          child: Column(mainAxisAlignment: MainAxisAlignment.center, crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            Text(l.unlockTitle, style: Theme.of(context).textTheme.headlineSmall, textAlign: TextAlign.center),
            ErrorLine(_error),
            gap,
            FilledButton(key: const Key('unlock'), onPressed: _unlock, child: Text(l.unlockAction)),
          ]),
        ),
      ),
    );
  }
}

/// The app cannot go on: the reason, and a way to try again.
class BlockedScreen extends StatelessWidget {
  const BlockedScreen(this.session, {super.key});
  final Session session;
  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return Scaffold(
      body: SafeArea(
        child: Padding(
          padding: pagePadding,
          child: Column(mainAxisAlignment: MainAxisAlignment.center, crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            Text(l.blockedTitle, style: Theme.of(context).textTheme.headlineSmall),
            gap,
            Text(errorText(l, AppError(session.blockCode)), key: const Key('blocked-reason')),
            gap,
            FilledButton(key: const Key('retry'), onPressed: session.boot, child: Text(l.retry)),
          ]),
        ),
      ),
    );
  }
}
