import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../desktop/shell.dart';
import '../l10n/app_localizations.dart';
import '../theme.dart';
import '../wallet/pending_store.dart';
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

  /// The earlier sends the user agreed to sign beside, by hash.
  Set<String> _confirmed = const {};

  /// The user agreed to a fee far above the usual.
  bool _feeAgreed = false;

  /// What was sent is the activation again, not what this screen reviews.
  bool _activation = false;

  String _stepText(AppLocalizations l, SendStep s) => switch (s) {
    SendStep.activating => l.stepActivating,
    SendStep.waitingActivation => l.stepWaitingActivation,
    SendStep.sending => l.stepSending,
  };

  Future<void> _send() {
    final reason = tr(context).signReason;
    _activation = false;
    return _run(
      () => widget.session.send(
        widget.quote,
        reason,
        onStep: (s) {
          if (mounted) setState(() => _step = s);
        },
        confirmed: _confirmed,
      ),
    );
  }

  Future<void> _resend(PendingSend p) async {
    _activation = p.isOpening;
    await _run(() => widget.session.resend(p));
  }

  Future<void> _run(Future<void> Function() act) async {
    final l = tr(context);
    final shell = DesktopShell.maybeOf(context);
    shell?.busy = true;
    setState(() {
      _error = '';
      _step = SendStep.sending;
    });
    try {
      await act();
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
          _confirmed = const {}; // each further one is a decision of its own
        });
      }
    } finally {
      shell?.busy = false;
    }
  }

  static TextStyle _warning(BuildContext context) => TextStyle(
    color: Theme.of(context).colorScheme.error,
    fontWeight: FontWeight.w600,
  );

  /// One earlier transaction this one may repeat.
  List<Widget> _repeat(AppLocalizations l, PendingSend p) => [
    gap,
    Text(
      (p.failed
          ? l.repeatFailed
          : p.unresolved
          ? l.repeatPending
          : l.repeatRefused)(
        MaterialLocalizations.of(context)
            .formatShortDate(p.createdAt.toLocal()),
      ),
      key: Key('repeat-${p.hash}'),
    ),
    for (final k in StakeKind.values)
      if (k.name == p.kind) ...[
        LabeledRow(l.operationRow, stakeKindText(l, k)),
        LabeledRow(l.accountRow, l.accountN(p.account!)),
      ],
    if (p.amount != 0) LabeledRow(l.amountRow, qwd(l, p.amount.abs())),
    LabeledRow(l.feeRow, qwd(l, p.fee), key: Key('repeat-fee-${p.hash}')),
    if (Session.canResend(p, widget.quote)) ...[
      gap,
      OutlinedButton(
        key: Key('resend-${p.hash}'),
        onPressed: () => _resend(p),
        child: Text(p.isOpening ? l.resendActivation : l.resendSame),
      ),
      Text(l.resendNote, style: Theme.of(context).textTheme.bodySmall),
    ],
  ];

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
    final earlier = _sent || _step != null || !q.canSend
        ? const <PendingSend>[]
        : widget.session.earlierOf(q);
    final agreed = earlier.every((p) => _confirmed.contains(p.hash));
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
                    if (!q.recovery)
                      Text(
                        l.activationNoRecovery,
                        key: const Key('no-recovery-note'),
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
            if (q.highFee && !_sent) ...[
              gap,
              Text(
                l.highFeeNote('$usualGasPrice'),
                key: const Key('high-fee-note'),
                style: _warning(context),
              ),
              if (q.canSend && _step == null)
                CheckboxListTile(
                  key: const Key('high-fee-confirm'),
                  contentPadding: EdgeInsets.zero,
                  controlAffinity: ListTileControlAffinity.leading,
                  value: _feeAgreed,
                  onChanged: (v) => setState(() => _feeAgreed = v == true),
                  title: Text(l.highFeeConfirm),
                ),
            ],
            if (earlier.isNotEmpty) ...[
              gap,
              Text(l.repeatTitle, style: _warning(context)),
              for (final p in earlier) ..._repeat(l, p),
              CheckboxListTile(
                key: const Key('repeat-confirm'),
                contentPadding: EdgeInsets.zero,
                controlAffinity: ListTileControlAffinity.leading,
                value: agreed,
                onChanged: (v) => setState(
                  () => _confirmed = v == true
                      ? {for (final p in earlier) p.hash}
                      : const {},
                ),
                title: Text(l.repeatConfirm),
              ),
            ],
            if (_sent && _activation) ...[
              gap,
              Text(l.resentActivation, key: const Key('resent-activation')),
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
            else if (q.canSend)
              FilledButton(
                key: const Key('confirm-send'),
                onPressed: agreed && (!q.highFee || _feeAgreed) ? _send : null,
                child: Text(l.confirmSend),
              ),
          ],
        ),
      ),
    );
  }
}
