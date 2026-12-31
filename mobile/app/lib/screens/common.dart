import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';

import '../core/qwid_core.dart';
import '../l10n/app_localizations.dart';
import '../l10n/error_texts.dart';
import '../theme.dart';
import '../wallet/session.dart';

AppLocalizations tr(BuildContext c) => AppLocalizations.of(c)!;

/// The text for whatever a call threw.
String errorText(AppLocalizations l, Object e) => switch (e) {
  AppError(code: 'contract_refused', :final detail) =>
    detail.isEmpty
        ? l.errContractRefused
        : l.errContractRefusedBecause(quoted(detail)),
  AppError(:final code, :final refusal) =>
    refusal ? refusalText(l, code) : coreErrorText(l, code),
  CoreError(:final code) => coreErrorText(l, code),
  _ => l.errGeneric,
};

String qwd(AppLocalizations l, int units) => l.amountQwd(formatAmount(units));

/// Text a contract or the server wrote: in quotes, on one line, with everything
/// but plain ASCII and Latin, Greek and Cyrillic letters as \uXXXX (the core's
/// quoteText). Other characters can look like the closing quote, be invisible or
/// reorder the line, and so pass for the app's own words.
String quoted(String s) {
  final cut = s.length > 256;
  final text = jsonEncode(cut ? s.substring(0, 256) : s).replaceAllMapped(
    RegExp(
      r'[^\x20-\x7E\p{Lu}\p{Ll}]|[\u0590-\u1DFF\u2000-\u{10FFFF}]',
      unicode: true,
    ),
    (m) => m[0]!.codeUnits
        .map((c) => '\\u${c.toRadixString(16).padLeft(4, '0')}')
        .join(),
  );
  return cut ? '$text...' : text;
}

/// "1a78b81c…6dbce63e"
String shortAddress(String a) =>
    a.length <= 20 ? a : '${a.substring(0, 8)}…${a.substring(a.length - 8)}';

/// Beside the recovery words where the system cannot keep the window out of
/// screenshots ([QwidCore.setSecure]).
class ScreenshotNote extends StatelessWidget {
  const ScreenshotNote({super.key});
  @override
  Widget build(BuildContext context) =>
      defaultTargetPlatform == TargetPlatform.linux
      ? Padding(
          padding: const EdgeInsets.only(top: 12),
          child: Text(
            tr(context).noScreenshotBlock,
            key: const Key('no-screenshot-block'),
          ),
        )
      : const SizedBox.shrink();
}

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

/// "Advanced": the gas price, hidden until asked for. Empty means the
/// network's default; the fee it gives is shown on the review screen.
class GasPriceField extends StatefulWidget {
  const GasPriceField(this.controller, {super.key, required this.hint});
  final TextEditingController controller;

  /// The network's default price, shown while the field is empty.
  final String hint;
  @override
  State<GasPriceField> createState() => _GasPriceFieldState();
}

class _GasPriceFieldState extends State<GasPriceField> {
  bool _open = false;
  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    if (!_open) {
      return Align(
        alignment: Alignment.centerLeft,
        child: TextButton(
          key: const Key('advanced'),
          onPressed: () => setState(() => _open = true),
          child: Text(l.advanced),
        ),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        TextField(
          key: const Key('gas-price'),
          controller: widget.controller,
          keyboardType: TextInputType.number,
          decoration: InputDecoration(
            labelText: l.gasPriceLabel,
            hintText: widget.hint,
          ),
        ),
        Padding(
          padding: const EdgeInsets.only(top: 8),
          child: Text(
            l.gasPriceNote,
            style: Theme.of(context).textTheme.bodySmall,
          ),
        ),
      ],
    );
  }
}

/// An amount as typed, with a decimal comma read as a decimal point: "1,5"
/// is "1.5". Only a single comma in a text without a point is rewritten;
/// anything else ("1.234,5", "1,2,3") goes on unchanged and is refused as
/// not an amount - never guessed at.
String normalAmount(String text) {
  final t = text.trim();
  if (t.contains('.') || ','.allMatches(t).length != 1) return t;
  // "1,000": a thousand, or one with three decimals? Not guessed. "0,125"
  // can only be a fraction.
  final i = t.indexOf(',');
  if (t.length - i - 1 == 3 && t.substring(0, i) != '0') return t;
  return t.replaceFirst(',', '.');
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
