import 'package:material_ui/material_ui.dart';

class CinemaColors {
  CinemaColors._();

  static const Color accent = Color(0xFFE5484D);
  static const Color accentDark = Color(0xFFDC3E42);
  static const Color darkBg = Color(0xFF0B0D12);
  static const Color darkSurface = Color(0xFF131722);
  static const Color darkSurfaceHigh = Color(0xFF1B2130);
  static const Color darkBorder = Color(0xFF262E40);
  static const Color success = Color(0xFF30A46C);
  static const Color warning = Color(0xFFF5A524);
  static const Color info = Color(0xFF3B82F6);
}

ThemeData buildCinemaDarkTheme() {
  const scheme = ColorScheme.dark(
    primary: CinemaColors.accent,
    onPrimary: Colors.white,
    secondary: Color(0xFF5B8DEF),
    onSecondary: Colors.white,
    surface: CinemaColors.darkSurface,
    onSurface: Color(0xFFF3F5F8),
    surfaceContainerLowest: CinemaColors.darkBg,
    surfaceContainerLow: Color(0xFF10141D),
    surfaceContainer: CinemaColors.darkSurface,
    surfaceContainerHigh: CinemaColors.darkSurfaceHigh,
    surfaceContainerHighest: Color(0xFF232B3D),
    outline: CinemaColors.darkBorder,
    outlineVariant: Color(0xFF1F2636),
    error: Color(0xFFFF6369),
  );

  return ThemeData(
    useMaterial3: true,
    brightness: Brightness.dark,
    colorScheme: scheme,
    scaffoldBackgroundColor: CinemaColors.darkBg,
    appBarTheme: const AppBarTheme(
      backgroundColor: CinemaColors.darkBg,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      centerTitle: false,
      titleTextStyle: TextStyle(
        fontSize: 19,
        fontWeight: FontWeight.w700,
        letterSpacing: -0.2,
        color: Color(0xFFF3F5F8),
      ),
    ),
    cardTheme: CardThemeData(
      color: CinemaColors.darkSurface,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(14),
        side: const BorderSide(color: CinemaColors.darkBorder, width: 1),
      ),
      margin: EdgeInsets.zero,
    ),
    navigationBarTheme: NavigationBarThemeData(
      height: 64,
      backgroundColor: const Color(0xFF0E1118),
      surfaceTintColor: Colors.transparent,
      indicatorColor: CinemaColors.accent.withValues(alpha: 0.18),
      labelTextStyle: WidgetStateProperty.resolveWith((states) {
        final selected = states.contains(WidgetState.selected);
        return TextStyle(
          fontSize: 11.5,
          fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
          color: selected ? CinemaColors.accent : const Color(0xFF94A0B8),
        );
      }),
      iconTheme: WidgetStateProperty.resolveWith((states) {
        final selected = states.contains(WidgetState.selected);
        return IconThemeData(
          size: 22,
          color: selected ? CinemaColors.accent : const Color(0xFF94A0B8),
        );
      }),
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: CinemaColors.darkSurfaceHigh,
      contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(12),
        borderSide: const BorderSide(color: CinemaColors.darkBorder),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(12),
        borderSide: const BorderSide(color: CinemaColors.darkBorder),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(12),
        borderSide: const BorderSide(color: CinemaColors.accent, width: 1.5),
      ),
    ),
    chipTheme: ChipThemeData(
      backgroundColor: CinemaColors.darkSurfaceHigh,
      selectedColor: CinemaColors.accent.withValues(alpha: 0.22),
      side: const BorderSide(color: CinemaColors.darkBorder),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
      labelStyle: const TextStyle(fontSize: 13, fontWeight: FontWeight.w500),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: CinemaColors.accent,
        foregroundColor: Colors.white,
        padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 13),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
        textStyle: const TextStyle(fontSize: 14, fontWeight: FontWeight.w600),
      ),
    ),
    snackBarTheme: SnackBarThemeData(
      behavior: SnackBarBehavior.floating,
      backgroundColor: CinemaColors.darkSurfaceHigh,
      contentTextStyle: const TextStyle(color: Colors.white, fontSize: 13.5),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
    ),
    dividerTheme: const DividerThemeData(color: CinemaColors.darkBorder, thickness: 1),
  );
}

ThemeData buildCinemaLightTheme() {
  final scheme = ColorScheme.fromSeed(
    seedColor: CinemaColors.accent,
    primary: CinemaColors.accentDark,
    brightness: Brightness.light,
  );
  return ThemeData(
    useMaterial3: true,
    colorScheme: scheme,
    scaffoldBackgroundColor: const Color(0xFFF6F7FA),
    appBarTheme: const AppBarTheme(
      backgroundColor: Color(0xFFF6F7FA),
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      centerTitle: false,
      titleTextStyle: TextStyle(
        fontSize: 19,
        fontWeight: FontWeight.w700,
        letterSpacing: -0.2,
        color: Color(0xFF141824),
      ),
    ),
    cardTheme: CardThemeData(
      color: Colors.white,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(14),
        side: const BorderSide(color: Color(0xFFE3E7F0), width: 1),
      ),
      margin: EdgeInsets.zero,
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: Colors.white,
      contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(12),
        borderSide: const BorderSide(color: Color(0xFFD6DCE8)),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(12),
        borderSide: const BorderSide(color: Color(0xFFD6DCE8)),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(12),
        borderSide: const BorderSide(color: CinemaColors.accentDark, width: 1.5),
      ),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: CinemaColors.accentDark,
        foregroundColor: Colors.white,
        padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 13),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
        textStyle: const TextStyle(fontSize: 14, fontWeight: FontWeight.w600),
      ),
    ),
    snackBarTheme: SnackBarThemeData(
      behavior: SnackBarBehavior.floating,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
    ),
  );
}
