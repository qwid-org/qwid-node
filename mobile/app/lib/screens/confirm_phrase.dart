import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';

/// Three randomly chosen positions are typed back before the phrase becomes
/// the wallet.
class ConfirmPhraseScreen extends StatefulWidget {
  const ConfirmPhraseScreen(this.session, this.words, {super.key});
  final Session session;
  final String words;
  @override
  State<ConfirmPhraseScreen> createState() => _ConfirmPhraseScreenState();
}

class _ConfirmPhraseScreenState extends State<ConfirmPhraseScreen> {
  late final List<String> _words = widget.words.split(' ');
  late final List<int> _positions;
  final _fields = <int, TextEditingController>{};
  String _error = '';
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    final all = List<int>.generate(_words.length, (i) => i)
      ..shuffle(widget.session.s.random);
    _positions = all.take(3).toList()..sort();
    for (final p in _positions) {
      _fields[p] = TextEditingController();
    }
  }

  @override
  void dispose() {
    for (final c in _fields.values) {
      c.dispose();
    }
    super.dispose();
  }

  Future<void> _continue() async {
    final l = tr(context);
    final ok = _positions.every(
      (p) => _fields[p]!.text.trim().toLowerCase() == _words[p],
    );
    if (!ok) return setState(() => _error = l.confirmWrong);
    setState(() => _busy = true);
    try {
      await widget.session.adoptPhrase(
        widget.words,
        reason: l.protectPhraseReason,
        created: true,
      );
    } catch (e) {
      if (mounted) {
        setState(() {
          _busy = false;
          _error = errorText(l, e);
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    // Left now, these words could still become the wallet later.
    return PopScope(
      canPop: !_busy,
      child: Scaffold(
        appBar: AppBar(title: Text(l.confirmTitle)),
        body: SafeArea(
          child: ListView(
            padding: pagePadding,
            children: [
              Text(l.confirmBody),
              gap,
              for (final p in _positions) ...[
                TextField(
                  key: Key('word-${p + 1}'),
                  controller: _fields[p],
                  autocorrect: false,
                  enableSuggestions: false,
                  decoration: InputDecoration(labelText: l.wordNumber(p + 1)),
                ),
                gap,
              ],
              ErrorLine(_error),
              FilledButton(
                key: const Key('confirm-continue'),
                onPressed: _busy ? null : _continue,
                child: Text(l.continueLabel),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
