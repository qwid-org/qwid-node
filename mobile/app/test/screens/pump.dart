import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:qwidchain/app.dart';

import '../fakes.dart';

/// Pumps the whole app on a tall phone screen and lets its start-up finish.
Future<void> pumpApp(WidgetTester t, Harness h) async {
  t.view.physicalSize = const Size(1080, 2600);
  t.view.devicePixelRatio = 2.0;
  addTearDown(t.view.reset);
  await t.pumpWidget(QwidChainApp(h.session));
  await t.pumpAndSettle();
}

Future<void> tapKey(WidgetTester t, String key) async {
  await t.tap(find.byKey(Key(key)));
  await t.pumpAndSettle();
}

/// Ends the app so its refresh timer does not outlive the test.
Future<void> endApp(WidgetTester t) async {
  await t.pumpWidget(const SizedBox());
  await t.pump();
}

/// The app goes to the background / comes back, through the states a phone
/// passes.
void toBackground(WidgetTester t) {
  for (final st in [AppLifecycleState.inactive, AppLifecycleState.hidden, AppLifecycleState.paused]) {
    t.binding.handleAppLifecycleStateChanged(st);
  }
}

void toFront(WidgetTester t) {
  for (final st in [AppLifecycleState.hidden, AppLifecycleState.inactive, AppLifecycleState.resumed]) {
    t.binding.handleAppLifecycleStateChanged(st);
  }
}
