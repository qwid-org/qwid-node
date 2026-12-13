import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../l10n/app_localizations.dart';
import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'validators.dart';

String stakeKindText(AppLocalizations l, StakeKind k) => switch (k) {
  StakeKind.stake => l.opStake,
  StakeKind.unstake => l.opUnstake,
  StakeKind.withdraw => l.opWithdraw,
};

/// A share in per mille as a percentage: 200 -> "20", 125 -> "12.5".
String perMille(int p) => p % 10 == 0 ? '${p ~/ 10}' : '${p / 10}';

/// When a paced position can be changed again, or '' when it can now.
String pacedText(AppLocalizations l, Session s, StakePosition p) {
  final next = (s.net?.nodeHeight ?? s.staking?.height ?? 0) + 1;
  if (p.nextChangeAt <= 0 || next >= p.nextChangeAt) return '';
  final seconds = (p.nextChangeAt - next + 1) * (s.net?.blockInterval ?? 10);
  return l.pacedUntil(p.nextChangeAt, (seconds / 60).ceil());
}

/// The wallet's stakes, and the way to the list of delegated accounts.
class StakingScreen extends StatefulWidget {
  const StakingScreen(this.session, {super.key});
  final Session session;
  @override
  State<StakingScreen> createState() => _StakingScreenState();
}

class _StakingScreenState extends State<StakingScreen> {
  @override
  void initState() {
    super.initState();
    widget.session.refreshStaking();
  }

  void _go(Widget w) =>
      Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => w));

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final s = widget.session;
    return ListenableBuilder(
      listenable: s,
      builder: (context, _) {
        final positions = [
          for (final p in s.staking?.positions ?? const <StakePosition>[])
            if (p.staked > 0 || p.withdrawable > 0) p,
        ];
        return Scaffold(
          appBar: AppBar(title: Text(l.stakingTitle)),
          body: RefreshIndicator(
            onRefresh: s.refreshStaking,
            child: ListView(
              padding: pagePadding,
              children: [
                Eyebrow(l.yourStakes, dot: true),
                const SizedBox(height: 8),
                ErrorLine(
                  s.stakingError.isEmpty
                      ? ''
                      : errorText(l, AppError(s.stakingError)),
                ),
                if (s.staking == null && s.stakingError.isEmpty)
                  const Padding(
                    padding: EdgeInsets.all(24),
                    child: Center(child: CircularProgressIndicator()),
                  ),
                if (s.staking != null && positions.isEmpty)
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: 12),
                    child: Text(l.noStakes),
                  ),
                for (final p in positions)
                  Padding(
                    padding: const EdgeInsets.only(bottom: 8),
                    child: InkWell(
                      key: Key('position-${p.id}'),
                      borderRadius: BorderRadius.circular(16),
                      onTap: () => _go(ValidatorDetailScreen(s, p.id)),
                      child: Panel(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              l.accountN(p.id),
                              style: Theme.of(context).textTheme.titleMedium,
                            ),
                            LabeledRow(
                              l.stakedLabel,
                              qwd(l, p.staked),
                              selectable: false,
                            ),
                            LabeledRow(
                              l.rewardsLabel,
                              qwd(l, p.withdrawable),
                              selectable: false,
                            ),
                            if (pacedText(l, s, p).isNotEmpty)
                              Text(
                                pacedText(l, s, p),
                                style: Theme.of(context).textTheme.bodySmall,
                              ),
                          ],
                        ),
                      ),
                    ),
                  ),
                gap,
                FilledButton(
                  key: const Key('validators'),
                  onPressed: () => _go(ValidatorsScreen(s)),
                  child: Text(l.chooseAccount),
                ),
                gap,
                Text(
                  l.noteRewardsFromBlock,
                  style: Theme.of(context).textTheme.bodySmall,
                ),
                const SizedBox(height: 6),
                Text(
                  l.notePacing,
                  style: Theme.of(context).textTheme.bodySmall,
                ),
              ],
            ),
          ),
        );
      },
    );
  }
}
