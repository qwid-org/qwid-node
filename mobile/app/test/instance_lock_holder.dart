// Another process of the program, for desktop_services_test.dart: takes the
// lock of the folder it is given, says how that went and, holding it, stays.
import 'dart:io';

import 'package:qwidchain/desktop/instance_lock.dart';

Future<void> main(List<String> args) async {
  final lock = await InstanceLock.take(Directory(args.single));
  stdout.writeln(lock == null ? 'refused' : 'held');
  await stdout.flush();
  if (lock != null) await Future<void>.delayed(const Duration(minutes: 5));
}
