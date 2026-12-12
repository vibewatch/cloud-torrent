import 'dart:convert';

import '../utils/formatters.dart';

class ServerProfile {
  const ServerProfile({
    required this.id,
    required this.name,
    required this.baseUrl,
    this.username = '',
    this.password = '',
    this.serverVersion,
    this.serverTitle,
  });

  final String id;
  final String name;
  final String baseUrl;
  final String username;
  final String password;
  final String? serverVersion;
  final String? serverTitle;

  bool get hasAuth => username.isNotEmpty || password.isNotEmpty;

  Map<String, String> get authHeaders {
    if (!hasAuth) return const {};
    final token = base64Encode(utf8.encode('$username:$password'));
    return {'Authorization': 'Basic $token'};
  }

  Uri resolveUri(String path, [Map<String, String>? queryParameters]) {
    final normalizedBase = baseUrl.replaceAll(RegExp(r'/+$'), '');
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
    String? username,
    String? password,
    String? serverVersion,
    String? serverTitle,
  }) {
    return ServerProfile(
      id: id ?? this.id,
      name: name ?? this.name,
      baseUrl: baseUrl ?? this.baseUrl,
      username: username ?? this.username,
      password: password ?? this.password,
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
    final name = (uri.queryParameters['name'] ?? '').trim();
    return ServerProfile(
      id: 'srv_${DateTime.now().microsecondsSinceEpoch}',
      name: name.isEmpty ? Uri.parse(normalized).host : name,
      baseUrl: normalized,
      username: (uri.queryParameters['user'] ?? '').trim(),
      password: uri.queryParameters['pass'] ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'name': name,
    'baseUrl': baseUrl,
    'username': username,
    'password': password,
    if (serverVersion != null) 'serverVersion': serverVersion,
    if (serverTitle != null) 'serverTitle': serverTitle,
  };

  factory ServerProfile.fromJson(Map<String, dynamic> json) {
    return ServerProfile(
      id: (json['id'] as String?) ?? '',
      name: (json['name'] as String?) ?? 'Cloud Torrent',
      baseUrl: (json['baseUrl'] as String?) ?? '',
      username: (json['username'] as String?) ?? '',
      password: (json['password'] as String?) ?? '',
      serverVersion: json['serverVersion'] as String?,
      serverTitle: json['serverTitle'] as String?,
    );
  }
}
