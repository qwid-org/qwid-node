import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../desktop/shell.dart';
import '../theme.dart';
import '../wallet/pending_store.dart';
import '../wallet/send_tracker.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'contracts.dart';
import 'history.dart';
import 'key_status.dart';
import 'receive.dart';
import 'restore.dart';
import 'send.dart';
import 'settings.dart';
import 'staking.dart';
import 'tx_detail.dart';

class HomeScreen extends StatelessWidget {
  const HomeScreen(this.session, {super.key});
  final Session session;

  /// [name]: the entry of the desktop's navigation that [w] belongs to.
  void _go(BuildContext c, Widget w, {String? name}) => Navigator.of(c).push(
    MaterialPageRoute<void>(
      settings: RouteSettings(name: name),
      builder: (_) => w,
    ),
  );

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final s = session;
    // The navigation beside this screen has the rest of the buttons.
    final wide = DesktopShell.maybeOf(context)?.wide ?? false;
    final unresolved = [
      for (final p in s.tracker?.sends ?? const <PendingSend>[])
        if (p.unresolved || (p.state == SendState.refused && !p.hidden)) p,
    ];
    return Scaffold(
      appBar: AppBar(
        title: wide ? Text(l.home) : const QwidLogo(size: 18),
        actions: wide
            ? null
            : [
                IconButton(
                  key: const Key('lock'),
                  tooltip: l.lockNow,
                  icon: const Icon(Icons.lock_outline),
                  onPressed: s.lock,
                ),
                IconButton(
                  key: const Key('settings'),
                  tooltip: l.settings,
                  icon: const Icon(Icons.settings_outlined),
                  onPressed: () =>
                      _go(context, SettingsScreen(s), name: 'settings'),
                ),
              ],
      ),
      body: RefreshIndicator(
        onRefresh: s.refresh,
        child: ListView(
          padding: pagePadding,
          children: [
            Plate(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: Eyebrow(
                          l.balanceLabel,
                          dot: true,
                          color: const Color(0xFF624A37),
                        ),
                      ),
                      if (s.net != null)
                        Text(
                          l.blockHeight(s.net!.nodeHeight).toUpperCase(),
                          style: eyebrow(color: const Color(0xFF624A37)),
                        ),
                    ],
                  ),
                  const SizedBox(height: 26),
                  FittedBox(
                    fit: BoxFit.scaleDown,
                    alignment: Alignment.centerLeft,
                    child: Text(
                      s.account == null
                          ? l.noValue
                          : qwd(l, s.account!.balance),
                      key: const Key('balance'),
                      style: display(46),
                    ),
                  ),
                  const SizedBox(height: 22),
                  Row(
                    children: [
                      Expanded(
                        child: Text(
                          shortAddress(s.addressText),
                          key: const Key('address'),
                          style: mono,
                        ),
                      ),
                      if (s.account != null &&
                          s.available != s.account!.balance)
                        Text(
                          '${l.availableLabel.toUpperCase()} ${qwd(l, s.available)}',
                          style: eyebrow(color: const Color(0xFF624A37)),
                        ),
                    ],
                  ),
                ],
              ),
            ),
            ErrorLine(
              s.refreshError.isEmpty
                  ? ''
                  : errorText(l, AppError(s.refreshError)),
            ),
            gap,
            Row(
              children: [
                Expanded(
                  child: FilledButton(
                    key: const Key('send'),
                    onPressed: () => _go(context, SendScreen(s), name: 'send'),
                    child: Text(l.send),
                  ),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: OutlinedButton(
                    key: const Key('receive'),
                    onPressed: () => _go(
                      context,
                      ReceiveScreen(s.addressText),
                      name: 'receive',
                    ),
                    child: Text(l.receive),
                  ),
                ),
              ],
            ),
            if (s.phraseLost) ...[
              const SizedBox(height: 12),
              InkWell(
                key: const Key('reenter-phrase'),
                borderRadius: BorderRadius.circular(16),
                onTap: () => _go(context, RestoreScreen(s, reenter: true)),
                child: Panel(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 14,
                    vertical: 12,
                  ),
                  child: Row(
                    children: [
                      const Icon(Icons.lock_reset_outlined, size: 20),
                      const SizedBox(width: 12),
                      Expanded(child: Text(l.phraseLostNotice)),
                    ],
                  ),
                ),
              ),
            ],
            if (keyNotice(s)) ...[
              const SizedBox(height: 12),
              InkWell(
                key: const Key('key-banner'),
                borderRadius: BorderRadius.circular(16),
                onTap: () => _go(context, KeyStatusScreen(s)),
                child: Panel(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 14,
                    vertical: 12,
                  ),
                  child: Row(
                    children: [
                      const Icon(Icons.key_outlined, size: 20),
                      const SizedBox(width: 12),
                      Expanded(child: Text(keyNoticeText(l, s))),
                    ],
                  ),
                ),
              ),
            ],
            if (!wide) ...[
              const SizedBox(height: 12),
              OutlinedButton.icon(
                key: const Key('staking'),
                onPressed: () =>
                    _go(context, StakingScreen(s), name: 'staking'),
                icon: const Icon(Icons.savings_outlined, size: 18),
                label: Text(l.stakingTitle),
              ),
              const SizedBox(height: 12),
              OutlinedButton.icon(
                key: const Key('contracts'),
                onPressed: () =>
                    _go(context, ContractsScreen(s), name: 'contracts'),
                icon: const Icon(Icons.description_outlined, size: 18),
                label: Text(l.contractsTitle),
              ),
            ],
            const SizedBox(height: 24),
            Eyebrow(l.recentActivity),
            const SizedBox(height: 8),
            for (final p in unresolved)
              PendingTile(
                p,
                onTap: () => _go(context, PendingDetailScreen(s, p.hash)),
              ),
            if (s.history.isEmpty && unresolved.isEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 12),
                child: Text(l.noActivity),
              ),
            for (final t in s.history.take(5))
              TxTile(t, onTap: () => _go(context, TxDetailScreen(s, t))),
            if (!wide && (s.history.length > 5 || s.historyNext.isNotEmpty))
              TextButton(
                key: const Key('history'),
                onPressed: () =>
                    _go(context, HistoryScreen(s), name: 'history'),
                child: Text(l.history),
              ),
          ],
        ),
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
    // A staking release (negative amount) comes back to the balance.
    final sent = t.kind == 'staking' && ownStakeOp(t.recipient)
        ? t.amount > 0 && t.direction != 'received'
        : t.direction == 'sent';
    return _ActivityRow(
      key: Key('tx-${t.hash}'),
      onTap: onTap,
      icon: sent ? Icons.north_east : Icons.south_west,
      title: directionText(l, t),
      subtitle: txStateText(l, t),
      amount: '${sent ? '−' : '+'}${qwd(l, t.amount.abs())}',
      positive: !sent,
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
    return _ActivityRow(
      key: Key('pending-${p.hash}'),
      onTap: onTap,
      icon: Icons.schedule,
      title: SendTracker.registrationKinds.contains(p.kind)
          ? registrationText(l, vouched: p.kind == 'register_key')
          : SendTracker.contractKinds.contains(p.kind)
          ? (p.kind == 'deploy' ? l.contractDeploy : l.contractCall)
          : p.kind != null
          ? stakingText(l, p.amount, p.to)
          : p.isOpening
          ? l.kindOpening
          : l.directionSent,
      subtitle: sendStateText(l, p.state),
      // A release moves nothing out: it costs its fee.
      amount: '−${qwd(l, p.amount < 0 ? p.fee : p.spend)}',
      positive: false,
    );
  }
}

class _ActivityRow extends StatelessWidget {
  const _ActivityRow({
    super.key,
    this.onTap,
    required this.icon,
    required this.title,
    required this.subtitle,
    required this.amount,
    required this.positive,
  });
  final VoidCallback? onTap;
  final IconData icon;
  final String title;
  final String subtitle;
  final String amount;
  final bool positive;
  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.only(bottom: 8),
    child: InkWell(
      borderRadius: BorderRadius.circular(16),
      onTap: onTap,
      child: Panel(
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
        child: Row(
          children: [
            Container(
              width: 36,
              height: 36,
              decoration: BoxDecoration(
                color: positive ? highlight : paper,
                shape: BoxShape.circle,
                border: Border.all(color: line),
              ),
              child: Icon(icon, size: 18, color: ink),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(title, style: ui(15, weight: 600)),
                  Text(subtitle.toUpperCase(), style: eyebrow(color: muted)),
                ],
              ),
            ),
            Text(
              amount,
              style: ui(15, weight: 600, color: positive ? ink : clay),
            ),
          ],
        ),
      ),
    ),
  );
}
