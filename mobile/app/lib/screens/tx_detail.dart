import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../l10n/app_localizations.dart';
import '../l10n/error_texts.dart';
import '../theme.dart';
import '../wallet/pending_store.dart';
import '../wallet/send_tracker.dart';
import '../wallet/session.dart';
import 'common.dart';

/// The state a person reads: an execution that failed reads as failed, also
/// when the block that holds it is final.
String txStateText(AppLocalizations l, TxInfo t) =>
    t.executionStatus == 'failed' && t.state == 'confirmed'
    ? l.stateFailed
    : stateText(l, t.state, t.isFinal);

String stateText(AppLocalizations l, String state, bool isFinal) =>
    switch (state) {
      'confirmed' => isFinal ? l.stateFinal : l.stateConfirmed,
      'pending' => l.statePending,
      'held' => l.stateHeld,
      'cancelled' => l.stateCancelled,
      'expired' => l.stateExpired,
      _ => state,
    };

String sendStateText(AppLocalizations l, SendState s) => switch (s) {
  SendState.sending => l.stateSending,
  SendState.pending => l.statePending,
  SendState.confirmed => l.stateConfirmed,
  SendState.finalized => l.stateFinal,
  SendState.refused => l.stateRefused,
  SendState.expired => l.stateExpired,
};

/// The delegated account id an address names, or -1.
int delegatedId(String address) =>
    address.length == 40 && address.substring(4) == '0' * 36
    ? int.tryParse(address.substring(0, 4), radix: 16) ?? -1
    : -1;

/// Whether a staking transaction is one of the wallet's own operations on a
/// position (to a delegated or reward account); otherwise it is a lock paid
/// into an address's stake.
bool ownStakeOp(String recipient) {
  final id = delegatedId(recipient);
  return id >= 1 && id < 512;
}

/// What a staking transaction did, from its sign and recipient.
String stakingText(AppLocalizations l, int amount, String recipient) =>
    amount > 0
    ? l.histStaked
    : delegatedId(recipient) >= 256
    ? l.histRewards
    : l.histUnstaked;

String directionText(AppLocalizations l, TxInfo t) => t.kind != 'staking'
    ? _directionText(l, t)
    : ownStakeOp(t.recipient) && t.direction != 'received'
    ? stakingText(l, t.amount, t.recipient)
    : t.direction == 'received'
    ? l.histLockReceived
    : l.histLockSent;

String _directionText(AppLocalizations l, TxInfo t) => switch (t.direction) {
  'sent' || 'self' when t.kind == 'contract' =>
    t.deploys ? l.contractDeploy : l.contractCall,
  'sent' =>
    t.kind == 'transfer' || t.kind.isEmpty ? l.directionSent : l.kindOpening,
  'received' => l.directionReceived,
  'self' => t.kind == 'transfer' ? l.directionSelf : l.kindOpening,
  _ => l.txTitle,
};

/// A transaction of the history.
class TxDetailScreen extends StatelessWidget {
  const TxDetailScreen(this.session, this.t, {super.key});
  final Session session;
  final TxInfo t;
  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    // The address this device computed when it signed the deployment.
    final own = (session.tracker?.sends ?? const [])
        .where((p) => p.hash == t.hash)
        .map((p) => p.contract)
        .firstWhere((_) => true, orElse: () => '');
    return Scaffold(
      appBar: AppBar(title: Text(l.txTitle)),
      body: ListView(
        padding: pagePadding,
        children: [
          LabeledRow(l.stateLabel, txStateText(l, t), strong: true),
          if (t.executionStatus == 'failed' && t.state == 'confirmed')
            Text(l.failedNote),
          if (t.executionReason.isNotEmpty)
            LabeledRow(l.contractReason, quoted(t.executionReason)),
          if (own.isNotEmpty &&
              t.state == 'confirmed' &&
              t.executionStatus == 'completed')
            LabeledRow(l.contractAddress, own)
          else if (own.isEmpty && t.contractAddress.isNotEmpty) ...[
            LabeledRow(
              l.contractAddress,
              RegExp(r'^qwd2[a-z0-9]{38}$').hasMatch(t.contractAddress)
                  ? t.contractAddress
                  : quoted(t.contractAddress),
            ),
            Text(l.contractAddressUnchecked),
          ],
          LabeledRow(l.amountRow, qwd(l, t.amount)),
          LabeledRow(l.feeRow, qwd(l, t.fee)),
          LabeledRow(
            l.fromLabel,
            t.senderText.isEmpty ? t.sender : t.senderText,
          ),
          if (!t.deploys)
            LabeledRow(
              l.toLabel,
              t.recipientText.isEmpty ? t.recipient : t.recipientText,
            ),
          if (t.height >= 0) LabeledRow(l.heightLabel, '${t.height}'),
          LabeledRow(l.confirmationsLabel, '${t.confirmations}'),
          LabeledRow(l.hashLabel, t.hash),
        ],
      ),
    );
  }
}

/// A send this phone made that is not final yet (or was not sent).
class PendingDetailScreen extends StatelessWidget {
  const PendingDetailScreen(this.session, this.hash, {super.key});
  final Session session;
  final String hash;
  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: session,
    builder: (context, _) {
      final l = tr(context);
      final p = session.tracker!.sends.where((x) => x.hash == hash).firstOrNull;
      // A fork can undo the block the call failed in.
      final failed =
          p != null &&
          p.failed &&
          (p.state == SendState.confirmed || p.state == SendState.finalized);
      return Scaffold(
        appBar: AppBar(title: Text(l.txTitle)),
        body: p == null
            ? const SizedBox.shrink()
            : ListView(
                padding: pagePadding,
                children: [
                  LabeledRow(
                    l.stateLabel,
                    failed ? l.stateFailed : sendStateText(l, p.state),
                    strong: true,
                  ),
                  if (failed) Text(l.failedNote),
                  if (p.reason != null) ErrorLine(refusalText(l, p.reason!)),
                  if (p.unresolved && p.everUnanswered)
                    Text(l.unresolvedNote, key: const Key('unresolved-note')),
                  if (session.tracker!.mayStillLand(p))
                    Text(l.mayStillLandNote, key: const Key('may-land-note')),
                  LabeledRow(l.amountRow, qwd(l, p.amount)),
                  LabeledRow(l.feeRow, qwd(l, p.fee)),
                  if (p.contract.isNotEmpty &&
                      !failed &&
                      (p.state == SendState.confirmed ||
                          p.state == SendState.finalized))
                    LabeledRow(l.contractAddress, p.contract),
                  if (p.to.isNotEmpty)
                    LabeledRow(l.toLabel, session.textOf(p.to)),
                  LabeledRow(l.confirmationsLabel, '${p.confirmations}'),
                  LabeledRow(l.hashLabel, p.hash),
                  if (SendTracker.ended(p)) ...[
                    gap,
                    OutlinedButton(
                      key: const Key('dismiss'),
                      onPressed: () async {
                        final nav = Navigator.of(context);
                        // Leave first: a second tap then finds no button.
                        nav.pop();
                        await session.dismissPending(p.hash);
                      },
                      child: Text(l.dismissRecord),
                    ),
                  ],
                ],
              ),
      );
    },
  );
}
