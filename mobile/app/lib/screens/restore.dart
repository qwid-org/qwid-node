import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';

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
        if (mounted) Navigator.of(context).pop();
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
    if (found.isNotEmpty) {
      return Scaffold(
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
                            c.wallet.address,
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
      );
    }
    return Scaffold(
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
            ),
            ErrorLine(_error),
            gap,
            FilledButton(
              key: const Key('restore-action'),
              onPressed: _busy ? null : _restore,
              child: Text(l.restoreAction),
            ),
          ],
        ),
      ),
    );
  }
}
