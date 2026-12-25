import 'dart:convert';
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../screens/common.dart';
import '../storage/password_store.dart';

/// Asks for the password in a plain dialog over [navigator]'s screens.
AskPassword askInDialog(GlobalKey<NavigatorState> navigator) => (p) async {
  final context = navigator.currentContext;
  if (context == null) return null;
  return showDialog<Uint8List>(
    context: context,
    barrierDismissible: false,
    builder: (_) => _PasswordDialog(p),
  );
};

class _PasswordDialog extends StatefulWidget {
  const _PasswordDialog(this.prompt);
  final PasswordPrompt prompt;
  @override
  State<_PasswordDialog> createState() => _PasswordDialogState();
}

class _PasswordDialogState extends State<_PasswordDialog> {
  final _text = TextEditingController();

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  void _done() => Navigator.of(context).pop(utf8.encode(_text.text));

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final p = widget.prompt;
    return AlertDialog(
      title: Text(p.reason.isEmpty ? l.passwordLabel : p.reason),
      content: TextField(
        controller: _text,
        obscureText: true,
        autofocus: true,
        decoration: InputDecoration(
          labelText: p.choose ? l.passwordNew : l.passwordLabel,
          helperText: p.choose ? l.errPasswordShort : null,
          errorText: p.wrong ? l.errVaultPassword : null,
          errorMaxLines: 3,
        ),
        onSubmitted: (_) => _done(),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: Text(l.cancel),
        ),
        TextButton(onPressed: _done, child: Text(l.continueLabel)),
      ],
    );
  }
}
