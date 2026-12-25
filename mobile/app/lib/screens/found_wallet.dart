import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'remove_wallet.dart';
import 'restore.dart';

/// The desktop's start when a vault lies there without a wallet record. No
/// wallet is created or restored over words that can still be opened.
class FoundWalletScreen extends StatefulWidget {
  const FoundWalletScreen(this.session, {super.key});
  final Session session;
  @override
  State<FoundWalletScreen> createState() => _FoundWalletScreenState();
}

class _FoundWalletScreenState extends State<FoundWalletScreen> {
  String _error = '';
  bool _busy = false;
  Session get s => widget.session;

  Future<void> _go(Widget screen) =>
      Navigator.of(context)
          .push(MaterialPageRoute<void>(builder: (_) => screen));

  Future<void> _open() async {
    final l = tr(context);
    setState(() {
      _busy = true;
      _error = '';
    });
    var error = '';
    try {
      await s.openFoundVault(l.foundOpenReason);
    } catch (e) {
      error = errorText(l, e);
    }
    if (!mounted) return;
    setState(() {
      _busy = false;
      _error = error;
    });
    if (s.candidates.isEmpty) return;
    await _go(ChooseWalletScreen(s));
    s.cancelRestore();
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final damaged = s.foundVault == FoundVault.unreadable;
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
              Text(l.foundTitle, style: display(38)),
              gap,
              Text(damaged ? l.foundDamagedBody : l.foundBody),
              ErrorLine(_error),
              gap,
              if (damaged)
                FilledButton(
                  key: const Key('found-restore'),
                  onPressed: () => _go(RestoreScreen(s)),
                  child: Text(l.restoreWallet),
                )
              else
                FilledButton(
                  key: const Key('found-open'),
                  onPressed: _busy ? null : _open,
                  child: Text(l.foundOpen),
                ),
              gap,
              RemoveWalletButton(
                s,
                enabled: !_busy,
                onError: (e) => setState(() => _error = e),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
