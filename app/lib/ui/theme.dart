import 'package:material_ui/material_ui.dart';

import '../state/comfort.dart';

/// Provides [ComfortPreferences] down the widget tree.
final class ComfortScope extends InheritedNotifier<ComfortPreferences> {
  const ComfortScope({
    super.key,
    required ComfortPreferences comfort,
    required super.child,
  }) : super(notifier: comfort);

  static ComfortPreferences? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<ComfortScope>()?.notifier;
}

/// Resolves [ThemeMode] for [palette].
ThemeMode themeModeFor(CalmPalette palette) => switch (palette) {
  CalmPalette.system => ThemeMode.system,
  CalmPalette.day || CalmPalette.softDay => ThemeMode.light,
  CalmPalette.night ||
  CalmPalette.softNight ||
  CalmPalette.highContrast => ThemeMode.dark,
};

/// Builds a calm, contrast-verified [ThemeData] for [palette].
ThemeData buildCalmTheme({
  required CalmPalette palette,
  required Brightness brightness,
  bool spacious = false,
  bool highContrast = false,
}) {
  final isDark = brightness == Brightness.dark;
  final effectiveHighContrast =
      highContrast || palette == CalmPalette.highContrast;
  final scheme = _schemeFor(
    palette: palette,
    isDark: isDark,
    highContrast: effectiveHighContrast,
  );
  final base = ThemeData(
    useMaterial3: true,
    colorScheme: scheme,
    scaffoldBackgroundColor: scheme.surface,
  );
  final textTheme = spacious
      ? _spaciousTextTheme(base.textTheme)
      : base.textTheme;
  return base.copyWith(
    textTheme: textTheme,
    cardTheme: CardThemeData(
      elevation: 0,
      color: scheme.surfaceContainerLow,
      shape: RoundedRectangleBorder(
        borderRadius: const BorderRadius.all(Radius.circular(14)),
        side: BorderSide(
          color: effectiveHighContrast
              ? scheme.onSurface
              : scheme.outlineVariant,
          width: effectiveHighContrast ? 1.5 : 1,
        ),
      ),
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: scheme.surfaceContainerLowest,
      contentPadding: EdgeInsets.symmetric(
        horizontal: 14,
        vertical: spacious ? 16 : 12,
      ),
      border: OutlineInputBorder(
        borderRadius: const BorderRadius.all(Radius.circular(12)),
        borderSide: BorderSide(color: scheme.outline),
      ),
    ),
  );
}

ColorScheme _schemeFor({
  required CalmPalette palette,
  required bool isDark,
  required bool highContrast,
}) {
  if (highContrast) {
    return isDark
        ? const ColorScheme.highContrastDark(
            primary: Color(0xFFFFD60A),
            onPrimary: Color(0xFF000000),
            secondary: Color(0xFF64D2FF),
            onSecondary: Color(0xFF000000),
            surface: Color(0xFF000000),
            onSurface: Color(0xFFFFFFFF),
          )
        : const ColorScheme.highContrastLight(
            primary: Color(0xFF003870),
            onPrimary: Color(0xFFFFFFFF),
            secondary: Color(0xFF5A2800),
            onSecondary: Color(0xFFFFFFFF),
            surface: Color(0xFFFFFFFF),
            onSurface: Color(0xFF000000),
          );
  }
  final seed = const Color(0xFFB3541E);
  if (isDark) {
    final soft = palette == CalmPalette.softNight;
    final bg = soft ? const Color(0xFF212225) : const Color(0xFF111113);
    final low = soft ? const Color(0xFF2A2C30) : const Color(0xFF1A1B1E);
    return ColorScheme.fromSeed(
      seedColor: seed,
      brightness: Brightness.dark,
    ).copyWith(
      surface: bg,
      surfaceContainerLowest: bg,
      surfaceContainerLow: low,
      onSurface: const Color(0xFFECEAE1),
    );
  }
  final soft = palette == CalmPalette.softDay;
  final bg = soft ? const Color(0xFFE6E4D9) : const Color(0xFFFFFCF0);
  final low = soft ? const Color(0xFFDCDAD0) : const Color(0xFFF4F1E3);
  return ColorScheme.fromSeed(
    seedColor: seed,
    brightness: Brightness.light,
  ).copyWith(
    surface: bg,
    surfaceContainerLowest: const Color(0xFFFFFFFF),
    surfaceContainerLow: low,
    onSurface: const Color(0xFF141312),
  );
}

TextTheme _spaciousTextTheme(TextTheme base) => base.copyWith(
  bodyLarge: base.bodyLarge?.copyWith(height: 1.6, letterSpacing: 0.2),
  bodyMedium: base.bodyMedium?.copyWith(height: 1.6, letterSpacing: 0.2),
  bodySmall: base.bodySmall?.copyWith(height: 1.5, letterSpacing: 0.2),
);
