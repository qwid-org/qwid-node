import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'create_phrase.dart';
import 'key_status.dart';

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

  Future<void> _delete() async {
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
    if (ok == true) await s.deleteWallet();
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

  Future<void> _save({bool newNetwork = false}) async {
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
            onPressed: _save,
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
              onPressed: () => _save(newNetwork: true),
              child: Text(l.switchNetwork),
            ),
          ],
        ],
      ),
    );
  }
}
