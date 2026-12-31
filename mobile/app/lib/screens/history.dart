import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'home.dart';
import 'tx_detail.dart';

class HistoryScreen extends StatelessWidget {
  const HistoryScreen(this.session, {super.key});
  final Session session;
  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: session,
    builder: (context, _) {
      final l = tr(context);
      final s = session;
      return Scaffold(
        appBar: AppBar(title: Text(l.history)),
        body: ListView(
          padding: pagePadding,
          children: [
            if (s.history.isEmpty) Text(l.noActivity),
            for (final t in s.history)
              TxTile(
                t,
                onTap: () => Navigator.of(context).push(
                  MaterialPageRoute<void>(builder: (_) => TxDetailScreen(s, t)),
                ),
              ),
            ErrorLine(
              s.refreshError.isEmpty
                  ? ''
                  : errorText(l, AppError(s.refreshError)),
            ),
            if (s.historyNext.isNotEmpty)
              TextButton(
                key: const Key('load-more'),
                onPressed: s.loadMoreHistory,
                child: Text(l.loadMore),
              ),
          ],
        ),
      );
    },
  );
}
