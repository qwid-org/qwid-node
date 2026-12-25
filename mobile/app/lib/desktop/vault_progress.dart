import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';

import '../screens/common.dart';
import '../theme.dart';

/// Holds the whole program still while the vault works ([working]): opening
/// or sealing it takes about a second, in which a click or a key could start
/// the same thing again.
class VaultProgress extends StatelessWidget {
  const VaultProgress(this.working, {super.key, required this.child});
  final ValueListenable<bool> working;
  final Widget child;

  @override
  Widget build(BuildContext context) => ValueListenableBuilder<bool>(
    valueListenable: working,
    child: child,
    builder: (context, busy, child) => Stack(
      fit: StackFit.expand,
      children: [
        Focus(
          canRequestFocus: false,
          skipTraversal: true,
          onKeyEvent: (_, _) =>
              busy ? KeyEventResult.handled : KeyEventResult.ignored,
          child: child!,
        ),
        if (busy)
          // Faded in, as many calls end within a frame or two.
          TweenAnimationBuilder<double>(
            key: const Key('vault-working'),
            tween: Tween(begin: 0, end: 1),
            duration: const Duration(milliseconds: 300),
            curve: const Interval(0.3, 1),
            builder: (_, shown, child) => Opacity(opacity: shown, child: child),
            child: Stack(
              alignment: Alignment.center,
              children: [
                const ModalBarrier(dismissible: false, color: Colors.black26),
                Panel(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      const CircularProgressIndicator(),
                      gap,
                      Text(
                        tr(context).pleaseWait,
                        style: Theme.of(context).textTheme.bodyMedium,
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
      ],
    ),
  );
}
