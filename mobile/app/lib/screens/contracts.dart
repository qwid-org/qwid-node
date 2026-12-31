import 'package:material_ui/material_ui.dart';

import '../l10n/app_localizations.dart';
import '../theme.dart';
import '../wallet/session.dart';
import 'common.dart';
import 'confirm_send.dart';

enum ContractAct { read, call, deploy }

String contractActText(AppLocalizations l, ContractAct a) => switch (a) {
  ContractAct.read => l.contractRead,
  ContractAct.call => l.contractActCall,
  ContractAct.deploy => l.contractActDeploy,
};

/// Asks a contract something for free, calls it, or deploys a new one. A
/// transaction is tried by the server before its review shows what it costs.
class ContractsScreen extends StatefulWidget {
  const ContractsScreen(this.session, {super.key});
  final Session session;
  @override
  State<ContractsScreen> createState() => _ContractsScreenState();
}

class _ContractsScreenState extends State<ContractsScreen> {
  final _contract = TextEditingController();
  final _function = TextEditingController();
  final _code = TextEditingController();
  final _types = TextEditingController();
  final _arguments = TextEditingController();
  final _amount = TextEditingController();
  final _gasPrice = TextEditingController();
  final _gas = TextEditingController();
  ContractAct _act = ContractAct.read;
  ({String values, String data})? _answer;
  String _error = '';
  bool _busy = false;

  @override
  void dispose() {
    for (final c in [
      _contract,
      _function,
      _code,
      _types,
      _arguments,
      _amount,
      _gasPrice,
      _gas,
    ]) {
      c.dispose();
    }
    super.dispose();
  }

  Future<void> _go() async {
    final l = tr(context);
    final s = widget.session;
    final act = _act;
    setState(() {
      _busy = true;
      _error = '';
      _answer = null;
    });
    try {
      if (act == ContractAct.read) {
        final a = await s.readContract(
          _contract.text,
          _function.text,
          _arguments.text,
        );
        if (mounted) setState(() => _answer = a);
        return;
      }
      final deploy = act == ContractAct.deploy;
      final q = await s.quoteContract(
        contract: deploy ? null : _contract.text,
        function: deploy ? _code.text : _function.text,
        types: _types.text,
        arguments: _arguments.text,
        amountText: normalAmount(_amount.text),
        gasPriceText: _gasPrice.text,
        gasText: _gas.text,
      );
      if (!mounted) return;
      setState(() => _busy = false);
      await Navigator.of(
        context,
      ).push(MaterialPageRoute<void>(builder: (_) => ConfirmSendScreen(s, q)));
    } catch (e) {
      if (mounted) setState(() => _error = errorText(l, e));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final l = tr(context);
    final small = Theme.of(context).textTheme.bodySmall;
    final read = _act == ContractAct.read;
    final deploy = _act == ContractAct.deploy;
    Widget field(
      String key,
      TextEditingController c,
      String label, {
      String? note,
      int lines = 1,
      TextInputType? keyboard,
    }) => Padding(
      padding: const EdgeInsets.only(top: 12),
      child: TextField(
        key: Key(key),
        controller: c,
        enabled: !_busy,
        minLines: 1,
        maxLines: lines,
        autocorrect: false,
        enableSuggestions: false,
        keyboardType: lines > 1 ? TextInputType.multiline : keyboard,
        decoration: InputDecoration(
          labelText: label,
          helperText: note,
          helperMaxLines: 4,
        ),
      ),
    );
    return Scaffold(
      appBar: AppBar(title: Text(l.contractsTitle)),
      body: ListView(
        padding: pagePadding,
        children: [
          SegmentedButton<ContractAct>(
            segments: [
              for (final a in ContractAct.values)
                ButtonSegment(
                  value: a,
                  label: Text(
                    contractActText(l, a),
                    key: Key('contract-${a.name}'),
                  ),
                ),
            ],
            selected: {_act},
            showSelectedIcon: false,
            onSelectionChanged: _busy
                ? null
                : (v) => setState(() {
                    _act = v.single;
                    _answer = null;
                    _error = '';
                  }),
          ),
          if (deploy) ...[
            field(
              'contract-code',
              _code,
              l.contractCode,
              note: l.contractCodeNote,
              lines: 4,
            ),
            field(
              'contract-types',
              _types,
              l.contractTypes,
              note: l.contractTypesNote,
            ),
          ] else ...[
            field('contract-address', _contract, l.contractAddress),
            field(
              'contract-function',
              _function,
              l.contractFunction,
              note: read ? l.contractFunctionReadNote : l.contractFunctionNote,
              lines: 4,
            ),
          ],
          field(
            'contract-arguments',
            _arguments,
            l.contractArguments,
            note: l.contractArgumentsNote,
            lines: 8,
          ),
          if (!read) ...[
            field(
              'contract-amount',
              _amount,
              l.contractAmount,
              keyboard: const TextInputType.numberWithOptions(decimal: true),
            ),
            field(
              'contract-gas',
              _gas,
              l.contractGas,
              note: l.contractGasNote,
              keyboard: TextInputType.number,
            ),
            GasPriceField(
              _gasPrice,
              hint: '${widget.session.net?.defaultGasPrice ?? ''}',
            ),
          ],
          ErrorLine(_error),
          gap,
          FilledButton(
            key: const Key('contract-go'),
            onPressed: _busy ? null : _go,
            child: Text(read ? l.contractRead : l.review),
          ),
          if (_answer case final a?) ...[
            gap,
            Panel(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(l.contractAnswer, style: eyebrow(color: muted)),
                  const SizedBox(height: 8),
                  SelectableText(
                    a.data.isEmpty
                        ? l.contractNoData
                        : a.values.isEmpty
                        ? '0x${a.data}'
                        : a.values,
                    key: const Key('contract-answer'),
                    style: mono,
                  ),
                  if (a.data.isNotEmpty && a.values.isEmpty) ...[
                    const SizedBox(height: 8),
                    Text(l.contractRawNote, style: small),
                  ],
                ],
              ),
            ),
          ],
          gap,
          Text(read ? l.contractReadNote : l.contractTrialNote, style: small),
        ],
      ),
    );
  }
}
