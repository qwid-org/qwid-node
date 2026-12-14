import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../theme.dart';
import 'common.dart';

/// What the QR on the receive screen holds: the address as people write it
/// ("qwd2…", lowercase), which every QWID wallet's scanner reads.
String receiveQrData(String addressText) => addressText;

class ReceiveScreen extends StatelessWidget {
  /// [address] is the text form ("qwd2…"), never the hex the app keeps.
  const ReceiveScreen(this.address, {super.key});
  final String address;
  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return Scaffold(
      appBar: AppBar(title: Text(l.receiveTitle)),
      body: ListView(
        padding: pagePadding,
        children: [
          Text(l.receiveBody),
          gap,
          Plate(
            child: Column(
              children: [
                Container(
                  padding: const EdgeInsets.all(10),
                  decoration: BoxDecoration(
                    color: cream,
                    borderRadius: BorderRadius.circular(16),
                    border: Border.all(color: line),
                  ),
                  child: QrImageView(
                    data: receiveQrData(address),
                    size: 220,
                    backgroundColor: cream,
                  ),
                ),
                gap,
                SelectableText(
                  address,
                  key: const Key('full-address'),
                  style: mono,
                  textAlign: TextAlign.center,
                ),
              ],
            ),
          ),
          gap,
          OutlinedButton(
            key: const Key('copy'),
            onPressed: () async {
              await Clipboard.setData(ClipboardData(text: address));
              if (context.mounted) {
                ScaffoldMessenger.of(context)
                    .showSnackBar(SnackBar(content: Text(l.copied)));
              }
            },
            child: Text(l.copyAddress),
          ),
        ],
      ),
    );
  }
}
