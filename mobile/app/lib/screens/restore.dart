import 'package:material_ui/material_ui.dart';

import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';

class RestoreScreen extends StatefulWidget {
  const RestoreScreen(this.session, {super.key});
  final Session session;
  @override
  State<RestoreScreen> createState() => _RestoreScreenState();
}

class _RestoreScreenState extends State<RestoreScreen> {
  final _c = TextEditingController();
  String _error = '';
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    widget.session.s.core.setSecure(true);
  }

  @override
  void dispose() {
    widget.session.s.core.setSecure(false);
    _c.dispose();
    super.dispose();
  }

  Future<void> _restore() async {
    final l = tr(context);
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      await widget.session.adoptPhrase(_c.text);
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
    return Scaffold(
      appBar: AppBar(title: Text(l.restoreTitle)),
      body: SafeArea(
        child: ListView(
          padding: pagePadding,
          children: [
            TextField(
              key: const Key('restore-field'),
              controller: _c,
              minLines: 4,
              maxLines: 6,
              autocorrect: false,
              enableSuggestions: false,
              keyboardType: TextInputType.visiblePassword,
              decoration: InputDecoration(hintText: l.restoreHint),
            ),
            ErrorLine(_error),
            gap,
            FilledButton(
              key: const Key('restore-action'),
              onPressed: _busy ? null : _restore,
              child: Text(l.restoreAction),
            ),
          ],
        ),
      ),
    );
  }
}
