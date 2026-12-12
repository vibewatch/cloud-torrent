import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../models/player_prefs.dart';
import '../models/server_profile.dart';

abstract class ServerVault {
  Future<List<ServerProfile>> loadServers();
  Future<void> saveServers(List<ServerProfile> servers);
  Future<String?> loadActiveServerId();
  Future<void> saveActiveServerId(String? id);
  Future<ThemeMode> loadThemeMode();
  Future<void> saveThemeMode(ThemeMode mode);
  Future<String?> loadLocaleCode();
  Future<void> saveLocaleCode(String? code);
  Future<PlayerPrefs> loadPlayerPrefs();
  Future<void> savePlayerPrefs(PlayerPrefs prefs);
}

class SecureServerStore implements ServerVault {
  SecureServerStore({
    FlutterSecureStorage? secureStorage,
  }) : _secure = secureStorage ?? const FlutterSecureStorage();

  static const _serversKey = 'cloud_torrent_servers_v1';
  static const _activeServerKey = 'cloud_torrent_active_server_v1';
  static const _themeKey = 'cloud_torrent_theme_v1';
  static const _localeKey = 'cloud_torrent_locale_v1';
  static const _playerPrefsKey = 'cloud_torrent_player_prefs_v1';

  final FlutterSecureStorage _secure;

  @override
  Future<List<ServerProfile>> loadServers() async {
    try {
      final raw = await _secure.read(key: _serversKey);
      if (raw == null || raw.isEmpty) return const [];
      final decoded = jsonDecode(raw);
      if (decoded is! List) return const [];
      return decoded
          .whereType<Map<String, dynamic>>()
          .map(ServerProfile.fromJson)
          .where((s) => s.id.isNotEmpty && s.baseUrl.isNotEmpty)
          .toList();
    } catch (_) {
      return const [];
    }
  }

  @override
  Future<void> saveServers(List<ServerProfile> servers) async {
    final encoded = jsonEncode(servers.map((e) => e.toJson()).toList());
    await _secure.write(key: _serversKey, value: encoded);
  }

  @override
  Future<String?> loadActiveServerId() async {
    final prefs = await SharedPreferences.getInstance();
    return prefs.getString(_activeServerKey);
  }

  @override
  Future<void> saveActiveServerId(String? id) async {
    final prefs = await SharedPreferences.getInstance();
    if (id == null || id.isEmpty) {
      await prefs.remove(_activeServerKey);
    } else {
      await prefs.setString(_activeServerKey, id);
    }
  }

  @override
  Future<ThemeMode> loadThemeMode() async {
    final prefs = await SharedPreferences.getInstance();
    switch (prefs.getString(_themeKey)) {
      case 'light':
        return ThemeMode.light;
      case 'system':
        return ThemeMode.system;
      case 'dark':
      default:
        return ThemeMode.dark;
    }
  }

  @override
  Future<void> saveThemeMode(ThemeMode mode) async {
    final prefs = await SharedPreferences.getInstance();
    final value = switch (mode) {
      ThemeMode.light => 'light',
      ThemeMode.system => 'system',
      ThemeMode.dark => 'dark',
    };
    await prefs.setString(_themeKey, value);
  }

  @override
  Future<String?> loadLocaleCode() async {
    final prefs = await SharedPreferences.getInstance();
    return prefs.getString(_localeKey);
  }

  @override
  Future<void> saveLocaleCode(String? code) async {
    final prefs = await SharedPreferences.getInstance();
    if (code == null || code.isEmpty) {
      await prefs.remove(_localeKey);
    } else {
      await prefs.setString(_localeKey, code);
    }
  }

  @override
  Future<PlayerPrefs> loadPlayerPrefs() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final raw = prefs.getString(_playerPrefsKey);
      if (raw == null || raw.isEmpty) return const PlayerPrefs();
      final decoded = jsonDecode(raw);
      if (decoded is Map<String, dynamic>) {
        return PlayerPrefs.fromJson(decoded);
      }
    } catch (_) {}
    return const PlayerPrefs();
  }

  @override
  Future<void> savePlayerPrefs(PlayerPrefs playerPrefs) async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(_playerPrefsKey, jsonEncode(playerPrefs.toJson()));
  }
}

class InMemoryServerStore implements ServerVault {
  InMemoryServerStore({
    List<ServerProfile>? initialServers,
    String? initialActiveId,
    ThemeMode initialTheme = ThemeMode.dark,
    String? initialLocale,
    PlayerPrefs initialPlayerPrefs = const PlayerPrefs(),
  }) : _servers = List.of(initialServers ?? const []),
       _activeId = initialActiveId,
       _theme = initialTheme,
       _locale = initialLocale,
       _playerPrefs = initialPlayerPrefs;

  List<ServerProfile> _servers;
  String? _activeId;
  ThemeMode _theme;
  String? _locale;
  PlayerPrefs _playerPrefs;

  @override
  Future<List<ServerProfile>> loadServers() async => List.of(_servers);

  @override
  Future<void> saveServers(List<ServerProfile> servers) async {
    _servers = List.of(servers);
  }

  @override
  Future<String?> loadActiveServerId() async => _activeId;

  @override
  Future<void> saveActiveServerId(String? id) async {
    _activeId = id;
  }

  @override
  Future<ThemeMode> loadThemeMode() async => _theme;

  @override
  Future<void> saveThemeMode(ThemeMode mode) async {
    _theme = mode;
  }

  @override
  Future<String?> loadLocaleCode() async => _locale;

  @override
  Future<void> saveLocaleCode(String? code) async {
    _locale = code;
  }

  @override
  Future<PlayerPrefs> loadPlayerPrefs() async => _playerPrefs;

  @override
  Future<void> savePlayerPrefs(PlayerPrefs prefs) async {
    _playerPrefs = prefs;
  }
}
