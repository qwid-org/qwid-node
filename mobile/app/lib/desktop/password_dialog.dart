import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../screens/common.dart';
import '../storage/password_store.dart';
import '../theme.dart';

/// Asks for a password in a dialog over [nav]'s screens, one at a time: a
/// request made while one is open is answered as cancelled. So is an open one
/// when its dialog is closed from outside, as the app does when the wallet
/// locks (app.dart).
AskPassword passwordDialog(GlobalKey<NavigatorState> nav) {
  var open = false;
  return (p) async {
    final context = nav.currentContext;
    if (open || context == null) return null;
    open = true;
    try {
      return await showDialog<Uint8List>(
        context: context,
        barrierDismissible: false,
        // Gone at once: the next one, or the progress, takes its place.
        animationStyle: AnimationStyle.noAnimation,
        builder: (_) => _PasswordDialog(p),
      );
    } finally {
      open = false;
    }
  };
}

class _PasswordDialog extends StatefulWidget {
  const _PasswordDialog(this.prompt);
  final PasswordPrompt prompt;
  @override
  State<_PasswordDialog> createState() => _PasswordDialogState();
}

class _PasswordDialogState extends State<_PasswordDialog> {
  /// The vault's rule, which it applies itself to the password's NFC form.
  static const _shortest = 10;

  final _password = TextEditingController();
  final _again = TextEditingController();
  final _passwordFocus = FocusNode();
  final _againFocus = FocusNode();
  bool _shown = false;

  bool get _choose => widget.prompt.choose;
  bool get _ok => _choose
      ? _password.text.runes.length >= _shortest &&
            _password.text == _again.text
      : _password.text.isNotEmpty;

  @override
  void dispose() {
    // What was typed cannot be wiped from memory, only let go.
    for (final c in [_password, _again]) {
      c.clear();
      c.dispose();
    }
    _passwordFocus.dispose();
    _againFocus.dispose();
    super.dispose();
  }

  void _confirm() {
    if (_ok) Navigator.of(context).pop(utf8.encode(_password.text));
  }

  void _cancel() => Navigator.of(context).pop();

  Widget _field(
    Key key,
    TextEditingController controller,
    FocusNode focus, {
    required String label,
    required VoidCallback onEnter,
    String? helper,
    String? error,
    Widget? suffix,
  }) => TextField(
    key: key,
    controller: controller,
    focusNode: focus,
    autofocus: controller == _password,
    obscureText: !_shown,
    autocorrect: false,
    enableSuggestions: false,
    enableIMEPersonalizedLearning: false,
    // While shown it is still a password: typed as it is, never completed.
    smartDashesType: SmartDashesType.disabled,
    smartQuotesType: SmartQuotesType.disabled,
    autofillHints: null,
    decoration: InputDecoration(
      labelText: label,
      helperText: helper,
      errorText: error,
      errorMaxLines: 3,
      suffixIcon: suffix,
    ),
    onChanged: (_) => setState(() {}),
    // Without this, Enter would take the focus away.
    onEditingComplete: () {},
    onSubmitted: (_) => onEnter(),
  );

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final p = widget.prompt;
    final differs = _again.text.isNotEmpty && _again.text != _password.text;
    return CallbackShortcuts(
      bindings: {const SingleActivator(LogicalKeyboardKey.escape): _cancel},
      // Holds the focus when no field has it, so that Esc still arrives.
      child: FocusScope(
        autofocus: true,
        child: AlertDialog(
          scrollable: true,
          title: Text(p.reason.isEmpty ? l.passwordLabel : p.reason),
          content: SizedBox(
            width: 420,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (_choose) ...[Text(l.passwordChooseNote), gap],
                _field(
                  const Key('password'),
                  _password,
                  _passwordFocus,
                  label: _choose ? l.passwordNew : l.passwordLabel,
                  helper: _choose ? l.errPasswordShort : null,
                  error: p.wrong ? l.errVaultPassword : null,
                  onEnter: _choose ? _againFocus.requestFocus : _confirm,
                  suffix: IconButton(
                    key: const Key('password-show'),
                    tooltip: _shown ? l.passwordHide : l.passwordShow,
                    icon: Icon(
                      _shown ? Icons.visibility_off : Icons.visibility,
                    ),
                    onPressed: () => setState(() => _shown = !_shown),
                  ),
                ),
                if (_choose) ...[
                  gap,
                  _field(
                    const Key('password-again'),
                    _again,
                    _againFocus,
                    label: l.passwordAgain,
                    error: differs ? l.passwordMismatch : null,
                    onEnter: _confirm,
                  ),
                ],
              ],
            ),
          ),
          actions: [
            TextButton(
              key: const Key('password-cancel'),
              onPressed: _cancel,
              child: Text(l.cancel),
            ),
            FilledButton(
              key: const Key('password-ok'),
              // Beside Cancel: the theme's buttons fill the line.
              style: FilledButton.styleFrom(minimumSize: const Size(96, 44)),
              onPressed: _ok ? _confirm : null,
              child: Text(l.continueLabel),
            ),
          ],
        ),
      ),
    );
  }
}
