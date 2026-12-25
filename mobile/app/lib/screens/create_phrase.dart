import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'confirm_phrase.dart';

/// The 24 words, numbered, on a screen kept out of screenshots.
class PhraseGrid extends StatelessWidget {
  const PhraseGrid(this.words, {super.key});
  final List<String> words;
  @override
  Widget build(BuildContext context) => Wrap(
    spacing: 8,
    runSpacing: 8,
    children: [
      for (var i = 0; i < words.length; i++)
        Chip(
          label: Text(
            '${i + 1}. ${words[i]}',
            key: Key('phrase-word-${i + 1}'),
            style: mono,
          ),
        ),
    ],
  );
}

/// Shows a fresh phrase once. Nothing is stored until it was typed back.
class CreatePhraseScreen extends StatefulWidget {
  const CreatePhraseScreen(this.session, {super.key});
  final Session session;
  @override
  State<CreatePhraseScreen> createState() => _CreatePhraseScreenState();
}

class _CreatePhraseScreenState extends State<CreatePhraseScreen> {
  String? _words;
  String _error = '';

  @override
  void initState() {
    super.initState();
    widget.session.s.core.setSecure(true);
    widget.session
        .newPhrase()
        .then((w) {
          if (mounted) setState(() => _words = w);
        })
        .catchError((Object e) {
          if (mounted) setState(() => _error = errorText(tr(context), e));
        });
  }

  @override
  void dispose() {
    widget.session.s.core.setSecure(false);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final words = _words;
    return Scaffold(
      appBar: AppBar(title: Text(l.phraseTitle)),
      body: SafeArea(
        child: ListView(
          padding: pagePadding,
          children: [
            Text(l.phraseWarning),
            const ScreenshotNote(),
            gap,
            if (words != null)
              PhraseGrid(words.split(' '))
            else if (_error.isEmpty)
              const Center(child: CircularProgressIndicator()),
            ErrorLine(_error),
            gap,
            FilledButton(
              key: const Key('phrase-written'),
              onPressed: words == null
                  ? null
                  : () => Navigator.of(context).push(
                      MaterialPageRoute<void>(
                        builder: (_) =>
                            ConfirmPhraseScreen(widget.session, words),
                      ),
                    ),
              child: Text(l.phraseWritten),
            ),
          ],
        ),
      ),
    );
  }
}
