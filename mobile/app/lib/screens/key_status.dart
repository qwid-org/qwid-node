import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../l10n/app_localizations.dart';
import '../theme.dart';
import '../wallet/send_planner.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'confirm_send.dart';

/// What a key registration's record or quote is called.
String registrationText(AppLocalizations l, {required bool vouched}) =>
    vouched ? l.kindRegisterKey : l.kindRegisterSpare;

/// Whether the home screen has something to say about the wallet's keys.
bool keyNotice(Session s) => s.needsKeyRefresh || s.keyOffer is! NoOffer;

/// The one-line notice for the home screen.
String keyNoticeText(AppLocalizations l, Session s) => s.needsKeyRefresh
    ? l.keyNoticeRefresh
    : switch (s.keyOffer) {
        OfferSpare() => l.keyNoticeSpare,
        OfferNewKey() => l.keyNoticeNewKey,
        Stuck() => l.keyNoticeStuck,
        NoOffer() => '',
      };

/// The wallet's keys against the network's signature schemes, and the one
/// thing to do about them, if any.
class KeyStatusScreen extends StatefulWidget {
  const KeyStatusScreen(this.session, {super.key});
  final Session session;
  @override
  State<KeyStatusScreen> createState() => _KeyStatusScreenState();
}

class _KeyStatusScreenState extends State<KeyStatusScreen> {
  String _error = '';
  bool _busy = false;
  Session get s => widget.session;

  Future<void> _run(Future<void> Function(AppLocalizations l) f) async {
    final l = tr(context);
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      await f(l);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(l, e));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _refreshKeys() => _run((l) async {
    await s.ensureKeys(l.refreshKeysReason);
    await s.refresh();
  });

  Future<void> _register() => _run((l) async {
    final q = await s.quoteRegistration();
    if (!mounted) return;
    await Navigator.of(context)
        .push(MaterialPageRoute<void>(builder: (_) => ConfirmSendScreen(s, q)));
  });

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    return ListenableBuilder(
      listenable: s,
      builder: (context, _) {
        final w = s.wallet;
        final n = s.net;
        final k = s.keyState;
        final offer = s.keyOffer;
        final inForce = k == null
            ? l.noValue
            : l.keysInForceValue(
                '${k.primaryKeys.length}',
                '${k.secondaryKeys.length}',
              );
        return Scaffold(
          appBar: AppBar(title: Text(l.keyStatusTitle)),
          body: ListView(
            padding: pagePadding,
            children: [
              Panel(
                child: Column(
                  children: [
                    LabeledRow(
                      l.walletPrimaryScheme,
                      w?.primaryScheme ?? l.noValue,
                    ),
                    LabeledRow(
                      l.walletSecondaryScheme,
                      w?.secondaryScheme ?? l.noValue,
                    ),
                    const Divider(),
                    LabeledRow(
                      l.networkPrimaryScheme,
                      n == null ? l.noValue : _scheme(l, n.primary),
                    ),
                    LabeledRow(
                      l.networkSecondaryScheme,
                      n == null ? l.noValue : _scheme(l, n.secondary),
                    ),
                    const Divider(),
                    LabeledRow(
                      l.keysInForce,
                      inForce,
                      key: const Key('keys-in-force'),
                    ),
                  ],
                ),
              ),
              gap,
              if (s.needsKeyRefresh) ...[
                Text(l.keyRefreshBody),
                gap,
                FilledButton(
                  key: const Key('refresh-keys'),
                  onPressed: _busy ? null : _refreshKeys,
                  child: Text(l.refreshKeysAction),
                ),
              ] else
                ...switch (offer) {
                  OfferSpare() => [
                    Text(l.keySpareBody),
                    gap,
                    FilledButton(
                      key: const Key('key-action'),
                      onPressed: _busy ? null : _register,
                      child: Text(l.kindRegisterSpare),
                    ),
                  ],
                  OfferNewKey() => [
                    Text(l.keyNewKeyBody),
                    gap,
                    FilledButton(
                      key: const Key('key-action'),
                      onPressed: _busy ? null : _register,
                      child: Text(l.kindRegisterKey),
                    ),
                  ],
                  Stuck(:final reason) => [
                    if (reason != 'stuck') Text(errorText(l, AppError(reason))),
                    Text(l.errStuck),
                  ],
                  NoOffer() => [Text(l.keysFine)],
                },
              ErrorLine(_error),
            ],
          ),
        );
      },
    );
  }

  String _scheme(AppLocalizations l, SchemeInfo scheme) =>
      scheme.paused ? l.schemePaused(scheme.name) : scheme.name;
}
