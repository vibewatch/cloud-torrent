import 'package:material_ui/material_ui.dart';

class CinemaColors {
  CinemaColors._();

  // Aligned 1:1 with web/src/tokens.css
  static const Color accent = Color(0xFFE50914);
  static const Color accentDark = Color(0xFFD90712);
  static const Color accentHover = Color(0xFFFF3440);
  static const Color darkBg = Color(0xFF0B0B0D);
  static const Color darkSurface = Color(0xFF17171B);
  static const Color darkSurfaceSoft = Color(0xFF232329);
  static const Color darkSurfaceHigh = Color(0xFF202024);
  static const Color darkBorder = Color(0xFF303036);
  static const Color darkBorderStrong = Color(0xFF55555F);
  static const Color success = Color(0xFF55CFA1);
  static const Color warning = Color(0xFFF29C38);
  static const Color danger = Color(0xFFFF8193);
  static const Color info = Color(0xFF185ABC);
}

class AppRadius {
  AppRadius._();

  // Aligned 1:1 with web/src/tokens.css (--radius-*)
  static const double small = 4.0;
  static const double item = 6.0;
  static const double control = 8.0;
  static const double panel = 12.0;
  static const double dialog = 16.0;
}

class AppSpacing {
  AppSpacing._();

  static const double xs = 4.0;
  static const double sm = 8.0;
  static const double md = 12.0;
  static const double lg = 16.0;
  static const double xl = 24.0;
}

class AppTextStyles {
  AppTextStyles._();

  static const TextStyle sheetTitle = TextStyle(fontSize: 16, fontWeight: FontWeight.w600);
  static const TextStyle cardTitle = TextStyle(fontSize: 14, fontWeight: FontWeight.w600);
  static const TextStyle label = TextStyle(fontSize: 13, fontWeight: FontWeight.w500);
  static const TextStyle meta = TextStyle(fontSize: 12, fontWeight: FontWeight.w400);
  static const TextStyle badge = TextStyle(fontSize: 11, fontWeight: FontWeight.w600);
}

ThemeData buildCinemaDarkTheme() {
  const scheme = ColorScheme.dark(
    primary: CinemaColors.accent,
    onPrimary: Colors.white,
    secondary: CinemaColors.info,
    onSecondary: Colors.white,
    surface: CinemaColors.darkSurface,
    onSurface: Color(0xFFF5F5F7),
    surfaceContainerLowest: CinemaColors.darkBg,
    surfaceContainerLow: Color(0xFF111114),
    surfaceContainer: CinemaColors.darkSurface,
    surfaceContainerHigh: CinemaColors.darkSurfaceHigh,
    surfaceContainerHighest: CinemaColors.darkSurfaceSoft,
    outline: CinemaColors.darkBorder,
    outlineVariant: Color(0xFF26262C),
    error: CinemaColors.danger,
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
        fontSize: 20,
        fontWeight: FontWeight.w600,
        letterSpacing: 0,
        color: Color(0xFFF5F5F7),
      ),
    ),
    cardTheme: CardThemeData(
      color: CinemaColors.darkSurface,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(AppRadius.panel),
        side: const BorderSide(color: CinemaColors.darkBorder, width: 1),
      ),
      margin: EdgeInsets.zero,
    ),
    navigationBarTheme: NavigationBarThemeData(
      height: 64,
      backgroundColor: CinemaColors.darkBg,
      surfaceTintColor: Colors.transparent,
      indicatorColor: CinemaColors.accent.withValues(alpha: 0.18),
      labelTextStyle: WidgetStateProperty.resolveWith((states) {
        final selected = states.contains(WidgetState.selected);
        return TextStyle(
          fontSize: 12,
          fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
          color: selected ? CinemaColors.accent : const Color(0xFFA4A4AD),
        );
      }),
      iconTheme: WidgetStateProperty.resolveWith((states) {
        final selected = states.contains(WidgetState.selected);
        return IconThemeData(
          size: 22,
          color: selected ? CinemaColors.accent : const Color(0xFFA4A4AD),
        );
      }),
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: CinemaColors.darkSurfaceHigh,
      contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(AppRadius.control),
        borderSide: const BorderSide(color: CinemaColors.darkBorder),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(AppRadius.control),
        borderSide: const BorderSide(color: CinemaColors.darkBorder),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(AppRadius.control),
        borderSide: const BorderSide(color: CinemaColors.accent, width: 1.5),
      ),
    ),
    chipTheme: ChipThemeData(
      backgroundColor: CinemaColors.darkSurfaceHigh,
      selectedColor: CinemaColors.accent.withValues(alpha: 0.22),
      side: const BorderSide(color: CinemaColors.darkBorder),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(AppRadius.control)),
      labelStyle: const TextStyle(fontSize: 14, fontWeight: FontWeight.w500),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: CinemaColors.accent,
        foregroundColor: Colors.white,
        padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 12),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(AppRadius.control)),
        textStyle: const TextStyle(fontSize: 14, fontWeight: FontWeight.w600),
      ),
    ),
    snackBarTheme: SnackBarThemeData(
      behavior: SnackBarBehavior.floating,
      backgroundColor: CinemaColors.darkSurfaceHigh,
      contentTextStyle: const TextStyle(color: Colors.white, fontSize: 14),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(AppRadius.control)),
    ),
    dividerTheme: const DividerThemeData(color: CinemaColors.darkBorder, thickness: 1),
  );
}

ThemeData buildCinemaLightTheme() {
  final scheme = ColorScheme.fromSeed(
    seedColor: CinemaColors.accentDark,
    primary: CinemaColors.accentDark,
    brightness: Brightness.light,
  );
  return ThemeData(
    useMaterial3: true,
    colorScheme: scheme,
    scaffoldBackgroundColor: const Color(0xFFF5F6F9),
    appBarTheme: const AppBarTheme(
      backgroundColor: Color(0xFFF5F6F9),
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      centerTitle: false,
      titleTextStyle: TextStyle(
        fontSize: 20,
        fontWeight: FontWeight.w600,
        letterSpacing: 0,
        color: Color(0xFF12141C),
      ),
    ),
    cardTheme: CardThemeData(
      color: Colors.white,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(AppRadius.panel),
        side: const BorderSide(color: Color(0xFFDCDFE8), width: 1),
      ),
      margin: EdgeInsets.zero,
    ),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: Colors.white,
      contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(AppRadius.control),
        borderSide: const BorderSide(color: Color(0xFFDCDFE8)),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(AppRadius.control),
        borderSide: const BorderSide(color: Color(0xFFDCDFE8)),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(AppRadius.control),
        borderSide: const BorderSide(color: CinemaColors.accentDark, width: 1.5),
      ),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        backgroundColor: CinemaColors.accentDark,
        foregroundColor: Colors.white,
        padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 12),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(AppRadius.control)),
        textStyle: const TextStyle(fontSize: 14, fontWeight: FontWeight.w600),
      ),
    ),
    snackBarTheme: SnackBarThemeData(
      behavior: SnackBarBehavior.floating,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(AppRadius.control)),
    ),
  );
}
