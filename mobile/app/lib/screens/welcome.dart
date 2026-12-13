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
          child: Column(mainAxisAlignment: MainAxisAlignment.center, crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            Text(l.welcomeTitle, key: const Key('welcome-title'), style: Theme.of(context).textTheme.headlineMedium),
            gap,
            Text(l.welcomeBody),
            const SizedBox(height: 40),
            FilledButton(
              key: const Key('create'),
              onPressed: () => Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => CreatePhraseScreen(session))),
              child: Text(l.createWallet),
            ),
            gap,
            OutlinedButton(
              key: const Key('restore'),
              onPressed: () => Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => RestoreScreen(session))),
              child: Text(l.restoreWallet),
            ),
          ]),
        ),
      ),
    );
  }
}
