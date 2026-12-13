import 'package:material_ui/material_ui.dart';

const _accent = Color(0xFF00D4FF);
const _ground = Color(0xFF1A1A2E);

ThemeData qwidTheme() => ThemeData(
      useMaterial3: true,
      colorScheme: ColorScheme.fromSeed(seedColor: _accent, brightness: Brightness.dark, surface: _ground),
      scaffoldBackgroundColor: _ground,
      inputDecorationTheme: const InputDecorationTheme(border: OutlineInputBorder()),
    );

const pagePadding = EdgeInsets.all(20);
const gap = SizedBox(height: 16);
const mono = TextStyle(fontFamily: 'monospace', letterSpacing: 0.5);
