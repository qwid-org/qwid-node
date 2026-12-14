import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../l10n/app_localizations.dart';
import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'stake_form.dart';
import 'staking.dart';

String totalText(AppLocalizations l, ValidatorInfo v) => v.totalApproximate
    ? l.approxAmount(qwd(l, v.totalStaked))
    : qwd(l, v.totalStaked);

/// Every delegated account holding stake, largest first. No recommendation:
/// the facts of the chain, and the choice is the user's.
class ValidatorsScreen extends StatefulWidget {
  const ValidatorsScreen(this.session, {super.key});
  final Session session;
  @override
  State<ValidatorsScreen> createState() => _ValidatorsScreenState();
}

class _ValidatorsScreenState extends State<ValidatorsScreen> {
  String _filter = '';

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final s = widget.session;
    return ListenableBuilder(
      listenable: s,
      builder: (context, _) {
        final list = [
          for (final v in s.validators?.validators ?? const <ValidatorInfo>[])
            if (_filter.isEmpty || '${v.id}'.startsWith(_filter)) v,
        ]..sort((a, b) => b.totalStaked.compareTo(a.totalStaked));
        final window = s.validators?.window ?? 0;
        return Scaffold(
          appBar: AppBar(title: Text(l.validatorsTitle)),
          body: ListView(
            padding: pagePadding,
            children: [
              TextField(
                key: const Key('validator-search'),
                keyboardType: TextInputType.number,
                decoration: InputDecoration(
                  labelText: l.validatorSearch,
                  prefixIcon: const Icon(Icons.search),
                ),
                onChanged: (v) => setState(() => _filter = v.trim()),
              ),
              gap,
              Text(
                l.noteEarnings,
                style: Theme.of(context).textTheme.bodySmall,
              ),
              gap,
              for (final v in list)
                Padding(
                  padding: const EdgeInsets.only(bottom: 8),
                  child: InkWell(
                    key: Key('validator-${v.id}'),
                    borderRadius: BorderRadius.circular(16),
                    onTap: () => Navigator.of(context).push(
                      MaterialPageRoute<void>(
                        builder: (_) => ValidatorDetailScreen(s, v.id),
                      ),
                    ),
                    child: Panel(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 14,
                        vertical: 12,
                      ),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Row(
                            children: [
                              Expanded(
                                child: Text(
                                  l.accountN(v.id),
                                  style: ui(15, weight: 600),
                                ),
                              ),
                              Text(totalText(l, v), style: ui(15, weight: 600)),
                            ],
                          ),
                          const SizedBox(height: 4),
                          Text(
                            '${l.statsBlocks} ${v.blocksProduced} · ${l.statsAttestations} ${v.attestations}'
                                .toUpperCase(),
                            style: eyebrow(color: muted),
                          ),
                          Text(
                            l.statsWindow(window).toUpperCase(),
                            style: eyebrow(color: muted),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
            ],
          ),
        );
      },
    );
  }
}

/// One delegated account: what the chain shows about it, the wallet's stake
/// in it, and the three operations.
class ValidatorDetailScreen extends StatelessWidget {
  const ValidatorDetailScreen(this.session, this.id, {super.key});
  final Session session;
  final int id;

  Widget _stat(BuildContext c, String key, String label, String value) =>
      Padding(
        key: Key(key),
        padding: const EdgeInsets.symmetric(vertical: 2),
        child: LabeledRow(label, value, strong: true),
      );

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final s = session;
    return ListenableBuilder(
      listenable: s,
      builder: (context, _) {
        ValidatorInfo? v;
        for (final x in s.validators?.validators ?? const <ValidatorInfo>[]) {
          if (x.id == id) v = x;
        }
        final p = s.staking?.position(id);
        final window = s.validators?.window ?? 0;
        final paced = p == null ? '' : pacedText(l, s, p);
        final small = Theme.of(context).textTheme.bodySmall;
        void open(StakeKind k) => Navigator.of(context).push(
          MaterialPageRoute<void>(builder: (_) => StakeFormScreen(s, k, id)),
        );
        return Scaffold(
          appBar: AppBar(title: Text(l.accountN(id))),
          body: ListView(
            padding: pagePadding,
            children: [
              if (v != null)
                Panel(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Eyebrow(l.statsWindow(window), dot: true),
                      const SizedBox(height: 6),
                      if (v.blocksProduced == 0)
                        Padding(
                          padding: const EdgeInsets.symmetric(vertical: 6),
                          child: Text(l.statsNoBlocks(window)),
                        )
                      else
                        _stat(
                          context,
                          'stats-blocks',
                          l.statsBlocks,
                          '${v.blocksProduced}',
                        ),
                      _stat(
                        context,
                        'stats-attestations',
                        l.statsAttestations,
                        '${v.attestations}',
                      ),
                      if (v.shareLast != null)
                        _stat(
                          context,
                          'stats-share',
                          l.statsShare,
                          v.shareMin == v.shareMax
                              ? l.shareValue(perMille(v.shareLast!))
                              : l.shareRange(
                                  perMille(v.shareMin!),
                                  perMille(v.shareMax!),
                                ),
                        ),
                      const Divider(),
                      LabeledRow(l.totalStakedLabel, totalText(l, v)),
                      LabeledRow(l.stakersLabel, '${v.stakerCount}'),
                      LabeledRow(
                        l.operatorLabel,
                        v.hasOperator
                            ? shortAddress(
                                v.operatorText.isEmpty
                                    ? v.operator
                                    : v.operatorText,
                              )
                            : l.noOperator,
                      ),
                      if (v.pendingOperator != null)
                        Text(
                          l.pendingOperatorNote(
                            v.pendingOperator!.isEmpty
                                ? l.noOperator
                                : shortAddress(
                                    v.pendingOperatorText.isEmpty
                                        ? v.pendingOperator!
                                        : v.pendingOperatorText,
                                  ),
                            '${v.pendingOperatorFrom ?? 0}',
                          ),
                          key: const Key('pending-operator'),
                        ),
                    ],
                  ),
                ),
              gap,
              if (p != null && (p.staked > 0 || p.withdrawable > 0)) ...[
                Panel(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Eyebrow(l.yourStake, dot: true),
                      LabeledRow(l.stakedLabel, qwd(l, p.staked)),
                      LabeledRow(l.rewardsLabel, qwd(l, p.withdrawable)),
                      if (p.locked > 0)
                        LabeledRow(l.lockedLabel, qwd(l, p.locked)),
                      if (paced.isNotEmpty)
                        Text(paced, key: const Key('stake-note'), style: small),
                    ],
                  ),
                ),
                gap,
              ],
              FilledButton(
                key: const Key('stake-action'),
                onPressed: paced.isEmpty ? () => open(StakeKind.stake) : null,
                child: Text(l.stakeAction),
              ),
              if (p != null && p.staked > 0) ...[
                const SizedBox(height: 10),
                OutlinedButton(
                  key: const Key('unstake-action'),
                  onPressed: paced.isEmpty
                      ? () => open(StakeKind.unstake)
                      : null,
                  child: Text(l.unstakeAction),
                ),
              ],
              if (p != null && p.withdrawable > 0) ...[
                const SizedBox(height: 10),
                OutlinedButton(
                  key: const Key('withdraw-action'),
                  onPressed: () => open(StakeKind.withdraw),
                  child: Text(l.withdrawAction),
                ),
              ],
              gap,
              Text(l.noteShare, style: small),
              const SizedBox(height: 6),
              Text(l.noteEarnings, style: small),
              const SizedBox(height: 6),
              Text(l.notePacing, style: small),
            ],
          ),
        );
      },
    );
  }
}
