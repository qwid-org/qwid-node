import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../core/qwid_core.dart';
import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'confirm_send.dart';
import 'staking.dart';

/// The amount of a stake, an unstake or a reward withdrawal; "Review" asks
/// the session what it costs and whether the chain's rules allow it.
class StakeFormScreen extends StatefulWidget {
  const StakeFormScreen(this.session, this.kind, this.account, {super.key});
  final Session session;
  final StakeKind kind;
  final int account;
  @override
  State<StakeFormScreen> createState() => _StakeFormScreenState();
}

class _StakeFormScreenState extends State<StakeFormScreen> {
  final _amount = TextEditingController();
  final _gas = TextEditingController();
  String _error = '';
  bool _busy = false;

  @override
  void dispose() {
    _amount.dispose();
    _gas.dispose();
    super.dispose();
  }

  /// The most this operation can take, or null for a stake.
  int? get _max {
    final p = widget.session.staking?.position(widget.account);
    if (p == null) return null;
    return switch (widget.kind) {
      StakeKind.stake => null,
      StakeKind.unstake => p.staked - p.locked,
      StakeKind.withdraw => p.withdrawable,
    };
  }

  Future<void> _review() async {
    final l = tr(context);
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      final q = await widget.session.quoteStakeOp(
        widget.kind,
        widget.account,
        normalAmount(_amount.text),
        gasPriceText: _gas.text,
      );
      if (!mounted) return;
      setState(() => _busy = false);
      await Navigator.of(context).push(
        MaterialPageRoute<void>(
          builder: (_) => ConfirmSendScreen(widget.session, q),
        ),
      );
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
    final s = widget.session;
    final p = s.staking?.position(widget.account);
    final min = s.staking?.minStake;
    final max = _max;
    final small = Theme.of(context).textTheme.bodySmall;
    return Scaffold(
      appBar: AppBar(title: Text(stakeKindText(l, widget.kind))),
      body: ListView(
        padding: pagePadding,
        children: [
          Panel(
            child: Column(
              children: [
                LabeledRow(l.accountRow, l.accountN(widget.account)),
                if (widget.kind == StakeKind.stake)
                  LabeledRow(l.balanceLabel, qwd(l, s.available)),
                if (p != null && widget.kind != StakeKind.withdraw)
                  LabeledRow(l.stakedLabel, qwd(l, p.staked)),
                if (p != null && widget.kind == StakeKind.withdraw)
                  LabeledRow(l.rewardsLabel, qwd(l, p.withdrawable)),
              ],
            ),
          ),
          gap,
          TextField(
            key: const Key('stake-amount'),
            controller: _amount,
            keyboardType: const TextInputType.numberWithOptions(decimal: true),
            decoration: InputDecoration(
              labelText: l.amountLabel,
              suffixIcon: max == null
                  ? null
                  : TextButton(
                      key: const Key('stake-max'),
                      onPressed: () =>
                          setState(() => _amount.text = formatAmount(max)),
                      child: Text(l.maxLabel),
                    ),
            ),
          ),
          if (min != null && widget.kind != StakeKind.withdraw)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(l.minStakeNote(qwd(l, min)), style: small),
            ),
          GasPriceField(_gas, hint: '${s.net?.defaultGasPrice ?? ''}'),
          ErrorLine(_error),
          gap,
          FilledButton(
            key: const Key('stake-review'),
            onPressed: _busy ? null : _review,
            child: Text(l.review),
          ),
          gap,
          Text(
            widget.kind == StakeKind.stake
                ? l.noteRewardsFromBlock
                : l.notePacing,
            style: small,
          ),
        ],
      ),
    );
  }
}
