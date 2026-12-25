import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'remove_wallet.dart';

class RestoreScreen extends StatefulWidget {
  const RestoreScreen(this.session, {super.key, this.reenter = false});
  final Session session;

  /// The wallet is already on this phone and only its phrase is entered
  /// again: it must be this wallet's.
  final bool reenter;
  @override
  State<RestoreScreen> createState() => _RestoreScreenState();
}

class _RestoreScreenState extends State<RestoreScreen> {
  final _c = TextEditingController();
  List<String> _words = const [];

  /// The word being typed: the text after the last space, if any.
  String get _partial {
    final t = _c.text;
    return t.isEmpty || t.endsWith(' ') || t.endsWith('\n')
        ? ''
        : t.split(RegExp(r'\s+')).last;
  }

  Future<void> _suggest() async {
    final p = _partial;
    List<String> w = const [];
    try {
      if (p.length >= 2) w = await widget.session.s.core.wordsWithPrefix(p);
    } catch (_) {}
    // A word already whole needs no suggestion of itself.
    if (w.length == 1 && w.first == p.toLowerCase()) w = const [];
    if (mounted && p == _partial) setState(() => _words = w);
  }

  void _complete(String word) {
    final t = _c.text;
    final head = t.substring(0, t.length - _partial.length);
    final v = '$head$word ';
    _c.value = TextEditingValue(
      text: v,
      selection: TextSelection.collapsed(offset: v.length),
    );
    setState(() => _words = const []);
  }

  String _error = '';
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    widget.session.s.core.setSecure(true);
  }

  @override
  void dispose() {
    widget.session.s.core.setSecure(false);
    widget.session.cancelRestore();
    _c.dispose();
    super.dispose();
  }

  Future<void> _restore() async {
    final l = tr(context);
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      if (widget.reenter) {
        await widget.session.reenterPhrase(
          _c.text,
          reason: l.protectPhraseReason,
        );
        if (!mounted) return;
        // Unless this is the first screen, or the app already closed it.
        final route = ModalRoute.of(context)!;
        if (route.isCurrent && !route.isFirst) Navigator.of(context).pop();
        return;
      }
      await widget.session.adoptPhrase(_c.text, reason: l.protectPhraseReason);
      if (mounted && widget.session.candidates.isNotEmpty) {
        setState(() => _busy = false);
      }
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
    if (widget.session.candidates.isNotEmpty) {
      return ChooseWalletScreen(widget.session);
    }
    // Left now, these words could still become the wallet later; and a
    // desktop would ask for a password once the user has gone elsewhere.
    return PopScope(
      canPop: !(_busy && (!widget.reenter || widget.session.s.desktop)),
      child: Scaffold(
        appBar: AppBar(
          title: Text(widget.reenter ? l.reenterTitle : l.restoreTitle),
        ),
        body: SafeArea(
          child: ListView(
            padding: pagePadding,
            children: [
              if (widget.reenter) ...[Text(l.reenterBody), gap],
              TextField(
                key: const Key('restore-field'),
                controller: _c,
                minLines: 4,
                maxLines: 6,
                autocorrect: false,
                enableSuggestions: false,
                keyboardType: TextInputType.visiblePassword,
                decoration: InputDecoration(hintText: l.restoreHint),
                onChanged: (_) => _suggest(),
              ),
              const ScreenshotNote(),
              if (_words.isNotEmpty)
                Wrap(
                  spacing: 8,
                  children: [
                    for (final w in _words)
                      ActionChip(
                        key: Key('word-$w'),
                        label: Text(w),
                        onPressed: () => _complete(w),
                      ),
                  ],
                ),
              ErrorLine(_error),
              gap,
              FilledButton(
                key: const Key('restore-action'),
                onPressed: _busy ? null : _restore,
                child: Text(l.restoreAction),
              ),
              if (widget.reenter && widget.session.canForgetPassword) ...[
                gap,
                RemoveWalletButton(
                  widget.session,
                  enabled: !_busy,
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

/// Which of the wallets a phrase gives, when more than one is on chain
/// ([Session.candidates]). Left without a choice, none is restored.
class ChooseWalletScreen extends StatefulWidget {
  const ChooseWalletScreen(this.session, {super.key});
  final Session session;
  @override
  State<ChooseWalletScreen> createState() => _ChooseWalletScreenState();
}

class _ChooseWalletScreenState extends State<ChooseWalletScreen> {
  String _error = '';
  bool _busy = false;

  Future<void> _choose(int i) async {
    final l = tr(context);
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      await widget.session.chooseCandidate(i);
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
    final found = widget.session.candidates;
    return PopScope(
      canPop: !_busy,
      child: Scaffold(
        appBar: AppBar(title: Text(l.chooseWalletTitle)),
        body: SafeArea(
          child: ListView(
            padding: pagePadding,
            children: [
              Text(l.chooseWalletBody),
              gap,
              for (final (i, c) in found.indexed)
                Padding(
                  padding: const EdgeInsets.only(bottom: 8),
                  child: InkWell(
                    key: Key('candidate-$i'),
                    borderRadius: BorderRadius.circular(16),
                    onTap: _busy ? null : () => _choose(i),
                    child: Panel(
                      child: Column(
                        children: [
                          LabeledRow(
                            l.balanceLabel,
                            qwd(l, c.balance),
                            selectable: false,
                          ),
                          LabeledRow(
                            l.addressLabel,
                            widget.session.textOf(c.wallet.address),
                            selectable: false,
                          ),
                          LabeledRow(
                            l.schemesLabel,
                            l.candidateSchemes(
                              c.wallet.primaryScheme ?? l.noValue,
                              c.wallet.secondaryScheme ?? l.noValue,
                            ),
                            selectable: false,
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ErrorLine(_error),
            ],
          ),
        ),
      ),
    );
  }
}
