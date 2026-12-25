import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';

/// Removes the wallet once the user typed DELETE. The text of what went
/// wrong; '' when it is done or the user changed their mind.
Future<String> removeWallet(BuildContext context, Session session) async {
  final l = tr(context);
  final c = TextEditingController();
  final ok = await showDialog<bool>(
    context: context,
    builder: (context) => StatefulBuilder(
      builder: (context, set) => AlertDialog(
        title: Text(l.deleteWallet),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(l.deleteWarning),
            gap,
            TextField(
              key: const Key('delete-word'),
              controller: c,
              onChanged: (_) => set(() {}),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(false),
            child: Text(l.cancel),
          ),
          FilledButton(
            key: const Key('delete-confirm'),
            onPressed: c.text == l.deleteWord
                ? () => Navigator.of(context).pop(true)
                : null,
            child: Text(l.deleteAction),
          ),
        ],
      ),
    ),
  );
  if (ok != true) return '';
  try {
    await session.deleteWallet();
    return '';
  } catch (e) {
    return errorText(l, e);
  }
}

/// The desktop's way to [removeWallet] outside Settings.
class RemoveWalletButton extends StatelessWidget {
  const RemoveWalletButton(
    this.session, {
    super.key,
    this.enabled = true,
    required this.onError,
  });
  final Session session;
  final bool enabled;
  final ValueChanged<String> onError;

  @override
  Widget build(BuildContext context) => TextButton(
    key: const Key('remove-wallet'),
    onPressed: enabled
        ? () async {
            final error = await removeWallet(context, session);
            if (context.mounted) onError(error);
          }
        : null,
    child: Text(tr(context).removeWallet),
  );
}
