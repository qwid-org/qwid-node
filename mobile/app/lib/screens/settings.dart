import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../desktop/about.dart';
import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'create_phrase.dart';
import 'key_status.dart';
import 'remove_wallet.dart';

class SettingsScreen extends StatefulWidget {
  const SettingsScreen(this.session, {super.key});
  final Session session;
  @override
  State<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends State<SettingsScreen> {
  String _error = '';
  Session get s => widget.session;

  Future<void> _showPhrase() async {
    final l = tr(context);
    try {
      final words = await s.revealPhrase(l.showPhraseReason);
      if (!mounted) return;
      await Navigator.of(context).push(
        MaterialPageRoute<void>(builder: (_) => ShowPhraseScreen(s, words)),
      );
    } catch (e) {
      if (mounted) setState(() => _error = errorText(l, e));
    }
  }

  Future<void> _changePassword() async {
    final l = tr(context);
    var error = '';
    try {
      await s.changePassword(l.changePassword);
    } catch (e) {
      error = errorText(l, e);
    }
    if (!mounted) return;
    setState(() => _error = error);
    if (error.isEmpty) _say(l.passwordChanged);
  }

  void _say(String text) =>
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  Future<void> _delete() async {
    final error = await removeWallet(context, s);
    if (mounted) setState(() => _error = error);
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return Scaffold(
      appBar: AppBar(title: Text(l.settingsTitle)),
      body: ListView(
        padding: pagePadding,
        children: [
          ListTile(
            key: const Key('show-phrase'),
            title: Text(l.showPhrase),
            onTap: _showPhrase,
          ),
          if (s.s.desktop)
            ListTile(
              key: const Key('change-password'),
              title: Text(l.changePassword),
              onTap: _changePassword,
            ),
          ListTile(
            key: const Key('key-status'),
            title: Text(l.keyStatusTitle),
            onTap: () => Navigator.of(
              context,
            ).push(MaterialPageRoute<void>(builder: (_) => KeyStatusScreen(s))),
          ),
          ListTile(
            key: const Key('api-address'),
            title: Text(l.apiAddress),
            subtitle: Text(s.apiAddress),
            onTap: () => Navigator.of(context).push(
              MaterialPageRoute<void>(builder: (_) => ApiAddressScreen(s)),
            ),
          ),
          ListTile(
            key: const Key('delete-wallet'),
            title: Text(l.deleteWallet),
            onTap: _delete,
          ),
          if (s.s.desktop) ...[
            ListTile(
              key: const Key('app-version'),
              title: Text(l.versionLabel),
              subtitle: const Text(appVersion),
            ),
            ListTile(
              title: Text(l.releasesLabel),
              subtitle: const SelectableText(releasesAddress),
              trailing: IconButton(
                key: const Key('copy-releases'),
                tooltip: l.copyAddress,
                icon: const Icon(Icons.copy),
                onPressed: () async {
                  await Clipboard.setData(
                    const ClipboardData(text: releasesAddress),
                  );
                  if (mounted) _say(l.copied);
                },
              ),
            ),
          ],
          ErrorLine(_error),
        ],
      ),
    );
  }
}

class ShowPhraseScreen extends StatefulWidget {
  const ShowPhraseScreen(this.session, this.words, {super.key});
  final Session session;
  final String words;
  @override
  State<ShowPhraseScreen> createState() => _ShowPhraseScreenState();
}

class _ShowPhraseScreenState extends State<ShowPhraseScreen> {
  @override
  void initState() {
    super.initState();
    widget.session.s.core.setSecure(true);
  }

  @override
  void dispose() {
    widget.session.s.core.setSecure(false);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return Scaffold(
      appBar: AppBar(title: Text(l.phraseTitle)),
      body: ListView(
        padding: pagePadding,
        children: [
          Text(l.phraseWarning),
          const ScreenshotNote(),
          gap,
          PhraseGrid(widget.words.split(' ')),
        ],
      ),
    );
  }
}

/// The server the wallet talks to. Only https is taken.
class ApiAddressScreen extends StatefulWidget {
  const ApiAddressScreen(this.session, {super.key});
  final Session session;
  @override
  State<ApiAddressScreen> createState() => _ApiAddressScreenState();
}

class _ApiAddressScreenState extends State<ApiAddressScreen> {
  late final _c = TextEditingController(text: widget.session.apiAddress);
  String _error = '';

  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  // The address just refused as another network's: the user may take it as
  // the network started anew.
  String _otherNetwork = '';
  bool _saving = false;

  Future<void> _save({bool newNetwork = false}) async {
    if (_saving) return;
    setState(() => _saving = true);
    final l = tr(context);
    final text = _c.text;
    try {
      await widget.session.setApiAddress(
        text,
        newNetwork: newNetwork ? l.unlockReason : null,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = errorText(l, e);
        _otherNetwork = e is AppError && e.code == 'other_network' ? text : '';
      });
    } finally {
      if (mounted) setState(() => _saving = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return Scaffold(
      appBar: AppBar(title: Text(l.apiAddress)),
      body: ListView(
        padding: pagePadding,
        children: [
          if (widget.session.stage == Stage.needsApi) ...[
            Text(l.errNoApi),
            gap,
          ],
          TextField(
            key: const Key('api-field'),
            controller: _c,
            autocorrect: false,
            keyboardType: TextInputType.url,
            decoration: InputDecoration(
              labelText: l.apiAddress,
              hintText: l.apiAddressHint,
            ),
          ),
          ErrorLine(_error),
          gap,
          FilledButton(
            key: const Key('api-save'),
            onPressed: _saving ? null : _save,
            child: Text(l.save),
          ),
          if (_otherNetwork.isNotEmpty && _otherNetwork == _c.text) ...[
            gap,
            Text(
              l.switchNetworkNote,
              style: Theme.of(context).textTheme.bodySmall,
            ),
            TextButton(
              key: const Key('api-switch-network'),
              onPressed: _saving ? null : () => _save(newNetwork: true),
              child: Text(l.switchNetwork),
            ),
          ],
        ],
      ),
    );
  }
}
