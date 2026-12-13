import 'package:material_ui/material_ui.dart';

import '../core/qwid_core.dart';
import '../l10n/app_localizations.dart';
import '../l10n/error_texts.dart';
import '../theme.dart';
import '../wallet/session.dart';

AppLocalizations tr(BuildContext c) => AppLocalizations.of(c)!;

/// The text for whatever a call threw.
String errorText(AppLocalizations l, Object e) => switch (e) {
  AppError(:final code, :final refusal) =>
    refusal ? refusalText(l, code) : coreErrorText(l, code),
  CoreError(:final code) => coreErrorText(l, code),
  _ => l.errGeneric,
};

String qwd(AppLocalizations l, int units) => l.amountQwd(formatAmount(units));

/// "1a78b81c…6dbce63e"
String shortAddress(String a) =>
    a.length <= 20 ? a : '${a.substring(0, 8)}…${a.substring(a.length - 8)}';

class ErrorLine extends StatelessWidget {
  const ErrorLine(this.text, {super.key});
  final String text;
  @override
  Widget build(BuildContext context) => text.isEmpty
      ? const SizedBox.shrink()
      : Padding(
          padding: const EdgeInsets.symmetric(vertical: 8),
          child: Text(
            text,
            key: const Key('error'),
            style: ui(
              14,
              weight: 500,
              color: Theme.of(context).colorScheme.error,
            ),
          ),
        );
}

class LabeledRow extends StatelessWidget {
  const LabeledRow(
    this.label,
    this.value, {
    super.key,
    this.strong = false,
    this.selectable = true,
  });
  final String label;
  final String value;
  final bool strong;

  /// False inside a card that is itself tapped: selectable text takes the tap.
  final bool selectable;
  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(vertical: 6),
    child: Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Expanded(
          flex: 2,
          child: Padding(
            padding: const EdgeInsets.only(top: 3),
            child: Text(label.toUpperCase(), style: eyebrow(color: muted)),
          ),
        ),
        Expanded(
          flex: 3,
          child: selectable
              ? SelectableText(
                  value,
                  textAlign: TextAlign.end,
                  style: strong
                      ? Theme.of(context).textTheme.titleMedium
                      : null,
                )
              : Text(
                  value,
                  textAlign: TextAlign.end,
                  style: strong
                      ? Theme.of(context).textTheme.titleMedium
                      : null,
                ),
        ),
      ],
    ),
  );
}
