import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../theme.dart';
import '../wallet/pending_store.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'history.dart';
import 'receive.dart';
import 'send.dart';
import 'settings.dart';
import 'tx_detail.dart';

class HomeScreen extends StatelessWidget {
  const HomeScreen(this.session, {super.key});
  final Session session;

  void _go(BuildContext c, Widget w) => Navigator.of(c).push(MaterialPageRoute<void>(builder: (_) => w));

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final s = session;
    final unresolved = [for (final p in s.tracker?.sends ?? const <PendingSend>[]) if (p.unresolved || p.state == SendState.refused) p];
    return Scaffold(
      appBar: AppBar(title: Text(l.appTitle), actions: [
        IconButton(key: const Key('lock'), tooltip: l.lockNow, icon: const Icon(Icons.lock_outline), onPressed: s.lock),
        IconButton(key: const Key('settings'), tooltip: l.settings, icon: const Icon(Icons.settings_outlined), onPressed: () => _go(context, SettingsScreen(s))),
      ]),
      body: RefreshIndicator(
        onRefresh: s.refresh,
        child: ListView(padding: pagePadding, children: [
          Text(l.balanceLabel, style: Theme.of(context).textTheme.bodySmall),
          Text(s.account == null ? '—' : qwd(l, s.account!.balance),
              key: const Key('balance'), style: Theme.of(context).textTheme.headlineMedium),
          Text(shortAddress(s.wallet!.address), key: const Key('address'), style: mono),
          ErrorLine(s.refreshError.isEmpty ? '' : errorText(l, AppError(s.refreshError))),
          gap,
          Row(children: [
            Expanded(child: FilledButton(key: const Key('send'), onPressed: () => _go(context, SendScreen(s)), child: Text(l.send))),
            const SizedBox(width: 12),
            Expanded(child: OutlinedButton(key: const Key('receive'), onPressed: () => _go(context, ReceiveScreen(s.wallet!.address)), child: Text(l.receive))),
          ]),
          const SizedBox(height: 24),
          Text(l.recentActivity, style: Theme.of(context).textTheme.titleMedium),
          for (final p in unresolved) PendingTile(p, onTap: () => _go(context, PendingDetailScreen(s, p.hash))),
          if (s.history.isEmpty && unresolved.isEmpty) Padding(padding: const EdgeInsets.only(top: 12), child: Text(l.noActivity)),
          for (final t in s.history.take(5)) TxTile(t, onTap: () => _go(context, TxDetailScreen(t))),
          if (s.history.length > 5 || s.historyNext.isNotEmpty)
            TextButton(key: const Key('history'), onPressed: () => _go(context, HistoryScreen(s)), child: Text(l.history)),
        ]),
      ),
    );
  }
}

class TxTile extends StatelessWidget {
  const TxTile(this.t, {super.key, this.onTap});
  final TxInfo t;
  final VoidCallback? onTap;
  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final sent = t.direction == 'sent';
    return ListTile(
      key: Key('tx-${t.hash}'),
      contentPadding: EdgeInsets.zero,
      onTap: onTap,
      leading: Icon(sent ? Icons.north_east : Icons.south_west),
      title: Text(directionText(l, t)),
      subtitle: Text(stateText(l, t.state, t.isFinal)),
      trailing: Text('${sent ? '−' : '+'}${qwd(l, t.amount)}'),
    );
  }
}

class PendingTile extends StatelessWidget {
  const PendingTile(this.p, {super.key, this.onTap});
  final PendingSend p;
  final VoidCallback? onTap;
  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return ListTile(
      key: Key('pending-${p.hash}'),
      contentPadding: EdgeInsets.zero,
      onTap: onTap,
      leading: const Icon(Icons.schedule),
      title: Text(p.isOpening ? l.kindOpening : l.directionSent),
      subtitle: Text(sendStateText(l, p.state)),
      trailing: Text('−${qwd(l, p.amount + p.fee)}'),
    );
  }
}
