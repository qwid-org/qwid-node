import 'package:material_ui/material_ui.dart';
import 'package:mobile_scanner/mobile_scanner.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'confirm_send.dart';

/// Recipient and amount; "Review" asks the session what it would cost.
class SendScreen extends StatefulWidget {
  const SendScreen(this.session, {super.key});
  final Session session;
  @override
  State<SendScreen> createState() => _SendScreenState();
}

class _SendScreenState extends State<SendScreen> {
  final _to = TextEditingController();
  final _amount = TextEditingController();
  final _gas = TextEditingController();
  String _error = '';
  bool _busy = false;

  @override
  void dispose() {
    _to.dispose();
    _amount.dispose();
    _gas.dispose();
    super.dispose();
  }

  Future<void> _review() async {
    final l = tr(context);
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      final q = await widget.session.quote(
        _to.text,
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

  Future<void> _scan() async {
    final v = await Navigator.of(context)
        .push(MaterialPageRoute<String>(builder: (_) => const ScanScreen()));
    if (v != null) _to.text = scannedRecipient(v);
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return Scaffold(
      appBar: AppBar(title: Text(l.sendTitle)),
      body: ListView(
        padding: pagePadding,
        children: [
          LabeledRow(l.balanceLabel, qwd(l, widget.session.available)),
          gap,
          TextField(
            key: const Key('recipient'),
            controller: _to,
            autocorrect: false,
            enableSuggestions: false,
            style: mono,
            decoration: InputDecoration(
              labelText: l.recipientLabel,
              suffixIcon: widget.session.s.desktop
                  ? null
                  : IconButton(
                      key: const Key('scan'),
                      tooltip: l.scanQr,
                      icon: const Icon(Icons.qr_code_scanner),
                      onPressed: _scan,
                    ),
            ),
          ),
          gap,
          TextField(
            key: const Key('amount'),
            controller: _amount,
            keyboardType: const TextInputType.numberWithOptions(decimal: true),
            decoration: InputDecoration(labelText: l.amountLabel),
          ),
          GasPriceField(
            _gas,
            hint: '${widget.session.net?.defaultGasPrice ?? ''}',
          ),
          ErrorLine(_error),
          gap,
          FilledButton(
            key: const Key('review'),
            onPressed: _busy ? null : _review,
            child: Text(l.review),
          ),
        ],
      ),
    );
  }
}

/// Reads one QR code and returns its text.
/// A scanned code as the recipient field takes it: as scanned. The core
/// reads "qwd2…" in either case (a QR may hold capitals) and 0x…, and says
/// what is wrong with anything else - an old QR of bare hex among them.
String scannedRecipient(String raw) => raw.trim();

class ScanScreen extends StatefulWidget {
  const ScanScreen({super.key});
  @override
  State<ScanScreen> createState() => _ScanScreenState();
}

class _ScanScreenState extends State<ScanScreen> {
  bool _done = false;
  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(title: Text(tr(context).scanQr)),
    body: MobileScanner(
      onDetect: (capture) {
        final v = capture.barcodes.isEmpty
            ? null
            : capture.barcodes.first.rawValue;
        if (v != null && !_done) {
          _done = true;
          Navigator.of(context).pop(v);
        }
      },
    ),
  );
}
