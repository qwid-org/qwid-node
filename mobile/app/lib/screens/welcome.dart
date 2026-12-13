import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'create_phrase.dart';
import 'restore.dart';

class WelcomeScreen extends StatelessWidget {
  const WelcomeScreen(this.session, {super.key});
  final Session session;

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return Scaffold(
      body: SafeArea(
        child: Padding(
          padding: pagePadding,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              const Align(alignment: Alignment.centerLeft, child: QwidLogo()),
              const Spacer(),
              Eyebrow(l.welcomeEyebrow, dot: true),
              const SizedBox(height: 18),
              Text(
                l.welcomeTitle,
                key: const Key('welcome-title'),
                style: display(56),
              ),
              const SizedBox(height: 6),
              Align(
                alignment: Alignment.centerLeft,
                child: Highlighted(l.welcomeAccent, size: 48),
              ),
              const SizedBox(height: 22),
              Text(
                l.welcomeBody,
                style: ui(16, color: const Color(0xFF504336)),
              ),
              const Spacer(),
              FilledButton(
                key: const Key('create'),
                onPressed: () => Navigator.of(context).push(
                  MaterialPageRoute<void>(
                    builder: (_) => CreatePhraseScreen(session),
                  ),
                ),
                child: Text(l.createWallet),
              ),
              gap,
              OutlinedButton(
                key: const Key('restore'),
                onPressed: () => Navigator.of(context).push(
                  MaterialPageRoute<void>(
                    builder: (_) => RestoreScreen(session),
                  ),
                ),
                child: Text(l.restoreWallet),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
