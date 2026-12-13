import 'dart:math' as math;

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

/// The look of the QWID website (www2/design.css): warm paper, cream cards
/// with a hairline border, ink text, clay for what matters, pill buttons,
/// Bricolage Grotesque headlines, Inter for reading, JetBrains Mono for
/// small upper-case labels.
const paper = Color(0xFFEFE6D6);
const cream = Color(0xFFFAF5EB);
const ink = Color(0xFF24201D);
const clay = Color(0xFF98472F);
const clayDark = Color(0xFF7D3928);
const line = Color(0xFFCFC1AB);
const muted = Color(0xFF65594B);
const highlight = Color(0xFFECCF99);
const plate = Color(0xFFF1DFC2);
const plateLine = Color(0xFFC8B59B);
const logoGround = Color(0xFF020810);
const logoAccent = Color(0xFF00E5FF);

TextStyle _f(
  String family,
  double size,
  int weight, {
  double height = 1.3,
  double spacing = 0,
  Color color = ink,
}) => TextStyle(
  fontFamily: family,
  fontSize: size,
  height: height,
  letterSpacing: spacing,
  color: color,
  fontWeight: FontWeight.values[(weight ~/ 100) - 1],
  fontVariations: [FontVariation('wght', weight.toDouble())],
);

TextStyle display(double size, {Color color = ink}) => TextStyle(
  fontFamily: 'Bricolage Grotesque',
  fontSize: size,
  height: 1.0,
  letterSpacing: -0.03 * size,
  color: color,
  fontWeight: FontWeight.w700,
  // The face has an optical-size axis: large type uses its display cut.
  fontVariations: [
    const FontVariation('wght', 700),
    FontVariation('opsz', size.clamp(12, 96).toDouble()),
  ],
);

TextStyle ui(double size, {int weight = 400, Color color = ink}) =>
    _f('Inter', size, weight, height: 1.45, color: color);

/// Small upper-case label, as the site's eyebrows and stat labels.
TextStyle eyebrow({Color color = clay}) =>
    _f('JetBrains Mono', 11, 500, height: 1.5, spacing: 0.8, color: color);
final mono = _f('JetBrains Mono', 13, 500, height: 1.5);

ThemeData qwidTheme() {
  final scheme =
      ColorScheme.fromSeed(
        seedColor: clay,
        brightness: Brightness.light,
      ).copyWith(
        primary: clay,
        onPrimary: Colors.white,
        surface: paper,
        onSurface: ink,
        surfaceContainerHighest: cream,
        outline: line,
        outlineVariant: line,
        error: const Color(0xFF8A1C1C),
      );
  const pill = StadiumBorder();
  OutlineInputBorder field(Color c, [double w = 1]) => OutlineInputBorder(
    borderRadius: BorderRadius.circular(14),
    borderSide: BorderSide(color: c, width: w),
  );
  return ThemeData(
    useMaterial3: true,
    colorScheme: scheme,
    scaffoldBackgroundColor: paper,
    fontFamily: 'Inter',
    textTheme: TextTheme(
      headlineMedium: display(40),
      headlineSmall: display(30),
      titleLarge: display(24),
      titleMedium: ui(16, weight: 600),
      bodyLarge: ui(16),
      bodyMedium: ui(15, color: const Color(0xFF504336)),
      bodySmall: ui(13, color: muted),
      labelLarge: ui(15, weight: 600),
    ),
    appBarTheme: AppBarTheme(
      backgroundColor: paper,
      foregroundColor: ink,
      elevation: 0,
      scrolledUnderElevation: 0,
      centerTitle: false,
      titleTextStyle: display(24),
      systemOverlayStyle: SystemUiOverlayStyle.dark.copyWith(
        statusBarColor: const Color(0x00000000),
        systemNavigationBarColor: paper,
        systemNavigationBarIconBrightness: Brightness.dark,
      ),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: clay,
        foregroundColor: Colors.white,
        disabledBackgroundColor: line,
        shape: pill,
        minimumSize: const Size.fromHeight(52),
        textStyle: ui(15, weight: 600),
        elevation: 0,
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        foregroundColor: ink,
        side: const BorderSide(color: ink),
        shape: pill,
        minimumSize: const Size.fromHeight(52),
        textStyle: ui(15, weight: 600),
      ),
    ),
    textButtonTheme: TextButtonThemeData(
      style: TextButton.styleFrom(
        foregroundColor: clay,
        textStyle: ui(14, weight: 600),
      ),
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: cream,
      border: field(line),
      enabledBorder: field(line),
      focusedBorder: field(clay, 2),
      errorBorder: field(scheme.error),
      labelStyle: ui(14, color: muted),
      floatingLabelStyle: ui(14, weight: 600, color: clay),
    ),
    chipTheme: ChipThemeData(
      backgroundColor: cream,
      side: const BorderSide(color: line),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
      padding: const EdgeInsets.symmetric(horizontal: 4),
    ),
    dividerTheme: const DividerThemeData(color: line, thickness: 1),
    listTileTheme: ListTileThemeData(
      iconColor: clay,
      titleTextStyle: ui(15, weight: 600),
      subtitleTextStyle: ui(12, color: muted),
    ),
    dialogTheme: DialogThemeData(
      backgroundColor: cream,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(22),
        side: const BorderSide(color: line),
      ),
      titleTextStyle: display(24),
    ),
    snackBarTheme: SnackBarThemeData(
      backgroundColor: ink,
      contentTextStyle: ui(14, color: cream),
      behavior: SnackBarBehavior.floating,
    ),
    progressIndicatorTheme: const ProgressIndicatorThemeData(color: clay),
    iconTheme: const IconThemeData(color: ink),
  );
}

const pagePadding = EdgeInsets.fromLTRB(20, 12, 20, 28);
const gap = SizedBox(height: 16);

/// A cream card with the site's hairline border.
class Panel extends StatelessWidget {
  const Panel({
    super.key,
    required this.child,
    this.padding = const EdgeInsets.all(18),
  });
  final Widget child;
  final EdgeInsets padding;
  @override
  Widget build(BuildContext context) => Container(
    padding: padding,
    decoration: BoxDecoration(
      color: cream,
      borderRadius: BorderRadius.circular(16),
      border: Border.all(color: line),
    ),
    child: child,
  );
}

/// The site's hero plate: warm ground with a fine grid.
class Plate extends StatelessWidget {
  const Plate({super.key, required this.child});
  final Widget child;
  @override
  Widget build(BuildContext context) => ClipRRect(
    borderRadius: BorderRadius.circular(22),
    child: CustomPaint(
      painter: _GridPainter(),
      child: Container(
        padding: const EdgeInsets.all(20),
        decoration: BoxDecoration(
          borderRadius: BorderRadius.circular(22),
          border: Border.all(color: plateLine),
        ),
        child: child,
      ),
    ),
  );
}

class _GridPainter extends CustomPainter {
  @override
  void paint(Canvas canvas, Size size) {
    final r = Offset.zero & size;
    canvas.drawRect(
      r,
      Paint()
        ..shader = const RadialGradient(
          center: Alignment(0.2, -0.2),
          radius: 1.1,
          colors: [Color(0xFFFAF0DF), Color(0xFFEBCFAB)],
        ).createShader(r),
    );
    final p = Paint()
      ..color = const Color(0x44BFA888)
      ..strokeWidth = 1;
    for (double x = 0; x < size.width; x += 27) {
      canvas.drawLine(Offset(x, 0), Offset(x, size.height), p);
    }
    for (double y = 0; y < size.height; y += 27) {
      canvas.drawLine(Offset(0, y), Offset(size.width, y), p);
    }
  }

  @override
  bool shouldRepaint(covariant CustomPainter oldDelegate) => false;
}

/// An upper-case mono label with the site's clay dot.
class Eyebrow extends StatelessWidget {
  const Eyebrow(this.text, {super.key, this.dot = false, this.color = clay});
  final String text;
  final bool dot;
  final Color color;
  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      if (dot) ...[
        Container(
          width: 8,
          height: 8,
          decoration: const BoxDecoration(color: clay, shape: BoxShape.circle),
        ),
        const SizedBox(width: 10),
      ],
      Flexible(
        child: Text(text.toUpperCase(), style: eyebrow(color: color)),
      ),
    ],
  );
}

/// A word on the site's tilted highlighter stroke.
class Highlighted extends StatelessWidget {
  const Highlighted(this.text, {super.key, this.size = 44});
  final String text;
  final double size;
  @override
  Widget build(BuildContext context) => Transform.rotate(
    angle: -2 * math.pi / 180,
    alignment: Alignment.centerLeft,
    child: Container(
      padding: const EdgeInsets.fromLTRB(6, 0, 8, 4),
      decoration: BoxDecoration(
        color: highlight,
        borderRadius: BorderRadius.circular(5),
      ),
      child: Text(text, style: display(size)),
    ),
  );
}

/// The site's mark: three dots and a larger clay one, joined, tilted.
class BrandMark extends StatelessWidget {
  const BrandMark({super.key, this.size = 22});
  final double size;
  @override
  Widget build(BuildContext context) => Transform.rotate(
    angle: -12 * math.pi / 180,
    child: CustomPaint(size: Size.square(size), painter: _MarkPainter()),
  );
}

class _MarkPainter extends CustomPainter {
  @override
  void paint(Canvas canvas, Size s) {
    final w = s.width;
    final dark = Paint()..color = ink;
    canvas.drawRect(
      Rect.fromLTWH(0.18 * w, 0.14 * w, 0.06 * w, 0.56 * w),
      dark,
    );
    canvas.drawRect(
      Rect.fromLTWH(0.18 * w, 0.65 * w, 0.56 * w, 0.06 * w),
      dark,
    );
    for (final c in const [
      Offset(0.20, 0.20),
      Offset(0.70, 0.20),
      Offset(0.20, 0.70),
    ]) {
      canvas.drawCircle(Offset(c.dx * w, c.dy * w), 0.15 * w, dark);
    }
    canvas.drawCircle(
      Offset(0.75 * w, 0.75 * w),
      0.20 * w,
      Paint()..color = clay,
    );
  }

  @override
  bool shouldRepaint(covariant CustomPainter oldDelegate) => false;
}

/// The QWID word mark of the site's navigation.
class QwidLogo extends StatelessWidget {
  const QwidLogo({super.key, this.size = 22});
  final double size;
  @override
  Widget build(BuildContext context) {
    final st = TextStyle(
      fontFamily: 'Orbitron',
      fontSize: size,
      height: 1,
      letterSpacing: size * 0.08,
      color: Colors.white,
      fontWeight: FontWeight.w900,
    );
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        BrandMark(size: size),
        const SizedBox(width: 9),
        Container(
          padding: EdgeInsets.fromLTRB(
            size * 0.34,
            size * 0.18,
            size * 0.26,
            size * 0.18,
          ),
          decoration: BoxDecoration(
            color: logoGround,
            borderRadius: BorderRadius.circular(size * 0.2),
          ),
          child: Text.rich(
            TextSpan(
              style: st,
              children: [
                const TextSpan(text: 'QW'),
                TextSpan(
                  text: 'ID',
                  style: st.copyWith(color: logoAccent),
                ),
              ],
            ),
          ),
        ),
      ],
    );
  }
}
