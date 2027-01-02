import 'package:material_ui/material_ui.dart';

import '../desktop/shell.dart';
import '../l10n/app_localizations.dart';
import '../theme.dart';
import '../wallet/send_planner.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'key_status.dart';
import 'staking.dart';

/// Everything the send costs, before the phone's lock check signs it.
class ConfirmSendScreen extends StatefulWidget {
  const ConfirmSendScreen(this.session, this.quote, {super.key});
  final Session session;
  final Quote quote;
  @override
  State<ConfirmSendScreen> createState() => _ConfirmSendScreenState();
}

class _ConfirmSendScreenState extends State<ConfirmSendScreen> {
  final _data = ScrollController();
  SendStep? _step;
  String _error = '';
  bool _sent = false;

  /// The user accepts that an earlier payment like this one may land too.
  bool _repeat = false;

  String _stepText(AppLocalizations l, SendStep s) => switch (s) {
    SendStep.activating => l.stepActivating,
    SendStep.waitingActivation => l.stepWaitingActivation,
    SendStep.sending => l.stepSending,
  };

  Future<void> _send() async {
    final l = tr(context);
    final shell = DesktopShell.maybeOf(context);
    shell?.busy = true;
    setState(() {
      _error = '';
      _step = SendStep.sending;
    });
    try {
      await widget.session.send(
        widget.quote,
        l.signReason,
        repeat: _repeat,
        onStep: (s) {
          if (mounted) setState(() => _step = s);
        },
      );
      if (mounted) {
        setState(() {
          _sent = true;
          _step = null;
        });
      }
      widget.session.refresh();
      if (widget.quote.kind != null) widget.session.refreshStaking();
    } catch (e) {
      if (mounted) {
        setState(() {
          _step = null;
          _error = errorText(l, e);
          _repeat = false; // each further one is a decision of its own
        });
      }
    } finally {
      shell?.busy = false;
    }
  }

  @override
  void dispose() {
    _data.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final q = widget.quote;
    final plan = q.plan;
    final repeats = widget.session.needsRepeatConsent(q);
    final blocked = switch (plan) {
      CannotSend(:final reason) => reason,
      TryAgain(:final reason) => reason,
      _ => '',
    };
    // No way back while a send runs: it would go on unseen.
    return PopScope(
      canPop: _step == null,
      child: Scaffold(
        appBar: AppBar(title: Text(_sent ? l.sentTitle : l.reviewTitle)),
        body: ListView(
          padding: pagePadding,
          children: [
            Panel(
              child: Column(
                children: [
                  if (q.registration != null)
                    LabeledRow(
                      l.operationRow,
                      registrationText(
                        l,
                        vouched: q.registration is OfferNewKey,
                      ),
                    )
                  else if (q.contract case final c?) ...[
                    LabeledRow(
                      l.operationRow,
                      c.deploy ? l.contractDeploy : l.contractCall,
                    ),
                    if (!c.deploy) LabeledRow(l.contractAddress, q.toText),
                    // Ready call data is shown whole below, as it is signed.
                    if (c.function.isNotEmpty && !c.function.startsWith('0x'))
                      LabeledRow(
                        c.deploy ? l.contractTypes : l.contractFunction,
                        c.function,
                      ),
                    if (c.arguments.isNotEmpty)
                      LabeledRow(l.contractArguments, c.arguments),
                    LabeledRow(
                      l.contractDataRow,
                      l.contractBytes(c.data.length ~/ 2),
                    ),
                    ConstrainedBox(
                      constraints: const BoxConstraints(maxHeight: 160),
                      child: Scrollbar(
                        controller: _data,
                        thumbVisibility: true,
                        child: SingleChildScrollView(
                          controller: _data,
                          child: SelectableText(
                            '0x${c.data}',
                            key: const Key('contract-data'),
                            style: mono,
                          ),
                        ),
                      ),
                    ),
                  ] else if (q.kind == null)
                    LabeledRow(l.toLabel, q.toText.isEmpty ? q.to : q.toText)
                  else ...[
                    LabeledRow(l.operationRow, stakeKindText(l, q.kind!)),
                    LabeledRow(l.accountRow, l.accountN(q.account!)),
                  ],
                  if (q.registration == null)
                    LabeledRow(l.amountRow, qwd(l, q.amount)),
                  if (q.contract case final c?)
                    LabeledRow(
                      l.contractGas,
                      '${c.gas}',
                      key: const Key('gas-row'),
                    ),
                  LabeledRow(
                    l.feeRow,
                    qwd(l, q.fee),
                    key: const Key('fee-row'),
                  ),
                  if (q.openingFee > 0) ...[
                    LabeledRow(
                      l.activationRow,
                      qwd(l, q.openingFee),
                      key: const Key('activation-row'),
                    ),
                    Text(
                      l.activationNote,
                      style: Theme.of(context).textTheme.bodySmall,
                    ),
                  ],
                  const Divider(),
                  LabeledRow(
                    l.totalRow,
                    qwd(l, q.total),
                    strong: true,
                    key: const Key('total-row'),
                  ),
                ],
              ),
            ),
            if (q.contract case final c?) ...[
              gap,
              Text(l.contractFeeNote),
              if (c.needed > 0) ...[
                gap,
                Text(
                  l.contractLowGasNote(c.needed),
                  key: const Key('low-gas-note'),
                ),
              ],
              if (!c.tried) ...[
                gap,
                Text(l.contractUntriedNote, key: const Key('untried-note')),
              ],
            ],
            if (q.registration != null) ...[
              gap,
              Text(l.registrationNote),
              if (q.registration case OfferNewKey(voidable: true)) ...[
                gap,
                Text(
                  l.voidableNote(
                    '${(widget.session.net?.nodeHeight ?? 0) + 60480}',
                  ),
                  key: const Key('voidable-note'),
                ),
              ],
            ],
            if (widget.session.clockOff) ...[
              gap,
              Text(l.clockNote, key: const Key('clock-note')),
            ],
            if (blocked.isNotEmpty) ErrorLine(errorText(l, AppError(blocked))),
            ErrorLine(_error),
            gap,
            if (_step != null) ...[
              const Center(child: CircularProgressIndicator()),
              gap,
              Text(
                _stepText(l, _step!),
                key: const Key('step'),
                textAlign: TextAlign.center,
              ),
            ] else if (_sent)
              FilledButton(
                key: const Key('done'),
                onPressed: () =>
                    Navigator.of(context).popUntil((r) => r.isFirst),
                child: Text(l.done),
              )
            else if (q.canSend) ...[
              if (repeats) ...[
                Text(l.repeatNote, key: const Key('repeat-note')),
                CheckboxListTile(
                  key: const Key('repeat-consent'),
                  contentPadding: EdgeInsets.zero,
                  controlAffinity: ListTileControlAffinity.leading,
                  value: _repeat,
                  onChanged: (v) => setState(() => _repeat = v ?? false),
                  title: Text(l.repeatConsent),
                ),
                gap,
              ],
              FilledButton(
                key: const Key('confirm-send'),
                onPressed: repeats && !_repeat ? null : _send,
                child: Text(l.confirmSend),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
