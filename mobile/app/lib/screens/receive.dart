import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../theme.dart';
import 'common.dart';

class ReceiveScreen extends StatelessWidget {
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
                    data: address,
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
