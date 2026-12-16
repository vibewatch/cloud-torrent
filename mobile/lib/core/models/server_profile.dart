import 'dart:convert';

import '../utils/formatters.dart';

class ServerProfile {
  const ServerProfile({
    required this.id,
    required this.name,
    required this.baseUrl,
    this.lanUrl = '',
    this.username = '',
    this.password = '',
    this.bearerToken = '',
    this.pairingCode = '',
    this.customHeaders = const {},
    this.serverVersion,
    this.serverTitle,
  });

  final String id;
  final String name;
  final String baseUrl;
  final String lanUrl;
  final String username;
  final String password;
  final String bearerToken;
  final String pairingCode;
  final Map<String, String> customHeaders;
  final String? serverVersion;
  final String? serverTitle;

  bool get hasAuth => bearerToken.trim().isNotEmpty || username.isNotEmpty || password.isNotEmpty;
  bool get hasBearerToken => bearerToken.trim().isNotEmpty;
  bool get hasLanUrl => lanUrl.trim().isNotEmpty;

  Map<String, String> get authHeaders {
    final headers = <String, String>{};
    for (final entry in customHeaders.entries) {
      final k = entry.key.trim();
      final v = entry.value.trim();
      if (k.isNotEmpty && v.isNotEmpty) {
        headers[k] = v;
      }
    }
    if (bearerToken.trim().isNotEmpty) {
      headers['Authorization'] = 'Bearer ${bearerToken.trim()}';
    } else if (username.isNotEmpty || password.isNotEmpty) {
      final token = base64Encode(utf8.encode('$username:$password'));
      headers['Authorization'] = 'Basic $token';
    }
    return headers;
  }

  Uri resolveUri(String path, [Map<String, String>? queryParameters, String? baseOverride]) {
    final activeBase = (baseOverride != null && baseOverride.trim().isNotEmpty) ? baseOverride : baseUrl;
    final normalizedBase = activeBase.replaceAll(RegExp(r'/+$'), '');
    final normalizedPath = path.startsWith('/') ? path : '/$path';
    final uri = Uri.parse('$normalizedBase$normalizedPath');
    if (queryParameters == null || queryParameters.isEmpty) {
      return uri;
    }
    return uri.replace(
      queryParameters: {
        ...uri.queryParameters,
        ...queryParameters,
      },
    );
  }

  ServerProfile copyWith({
    String? id,
    String? name,
    String? baseUrl,
    String? lanUrl,
    String? username,
    String? password,
    String? bearerToken,
    String? pairingCode,
    Map<String, String>? customHeaders,
    String? serverVersion,
    String? serverTitle,
  }) {
    return ServerProfile(
      id: id ?? this.id,
      name: name ?? this.name,
      baseUrl: baseUrl ?? this.baseUrl,
      lanUrl: lanUrl ?? this.lanUrl,
      username: username ?? this.username,
      password: password ?? this.password,
      bearerToken: bearerToken ?? this.bearerToken,
      pairingCode: pairingCode ?? this.pairingCode,
      customHeaders: customHeaders ?? this.customHeaders,
      serverVersion: serverVersion ?? this.serverVersion,
      serverTitle: serverTitle ?? this.serverTitle,
    );
  }

  Uri toPairingUri({bool includeCredentials = false}) {
    return Uri(
      scheme: 'cloudtorrent',
      host: 'connect',
      queryParameters: {
        'url': baseUrl,
        if (lanUrl.trim().isNotEmpty) 'lan': lanUrl.trim(),
        'name': name,
        if (includeCredentials && username.isNotEmpty) 'user': username,
        if (includeCredentials && password.isNotEmpty) 'pass': password,
      },
    );
  }

  static ServerProfile? tryParsePairingUri(String raw) {
    final uri = Uri.tryParse(raw.trim());
    if (uri == null || uri.scheme.toLowerCase() != 'cloudtorrent') return null;
    final rawUrl = uri.queryParameters['url'] ?? '';
    final normalized = normalizeServerUrl(rawUrl);
    if (normalized == null) return null;
    final rawLan = uri.queryParameters['lan'] ?? '';
    final normalizedLan = rawLan.trim().isEmpty ? '' : (normalizeServerUrl(rawLan) ?? '');
    final name = (uri.queryParameters['name'] ?? '').trim();
    return ServerProfile(
      id: 'srv_${DateTime.now().microsecondsSinceEpoch}',
      name: name.isEmpty ? Uri.parse(normalized).host : name,
      baseUrl: normalized,
      lanUrl: normalizedLan,
      username: (uri.queryParameters['user'] ?? '').trim(),
      password: uri.queryParameters['pass'] ?? '',
      pairingCode: (uri.queryParameters['code'] ?? '').trim(),
    );
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'name': name,
    'baseUrl': baseUrl,
    if (lanUrl.trim().isNotEmpty) 'lanUrl': lanUrl.trim(),
    'username': username,
    'password': password,
    if (bearerToken.trim().isNotEmpty) 'bearerToken': bearerToken.trim(),
    if (customHeaders.isNotEmpty) 'customHeaders': customHeaders,
    'serverVersion': ?serverVersion,
    'serverTitle': ?serverTitle,
  };

  factory ServerProfile.fromJson(Map<String, dynamic> json) {
    final rawHeaders = json['customHeaders'];
    final parsedHeaders = <String, String>{};
    if (rawHeaders is Map) {
      for (final entry in rawHeaders.entries) {
        final k = entry.key.toString().trim();
        final v = entry.value?.toString().trim() ?? '';
        if (k.isNotEmpty && v.isNotEmpty) {
          parsedHeaders[k] = v;
        }
      }
    }
    return ServerProfile(
      id: (json['id'] as String?) ?? '',
      name: (json['name'] as String?) ?? 'Cloud Torrent',
      baseUrl: (json['baseUrl'] as String?) ?? '',
      lanUrl: (json['lanUrl'] as String?) ?? '',
      username: (json['username'] as String?) ?? '',
      password: (json['password'] as String?) ?? '',
      bearerToken: (json['bearerToken'] as String?) ?? '',
      customHeaders: parsedHeaders,
      serverVersion: json['serverVersion'] as String?,
      serverTitle: json['serverTitle'] as String?,
    );
  }
}
