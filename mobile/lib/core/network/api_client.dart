import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:http/http.dart' as http;

import '../models/app_state.dart';
import '../models/catalog.dart';
import '../models/management.dart';
import '../models/media.dart';
import '../models/search.dart';
import '../models/server_profile.dart';

class ApiException implements Exception {
  const ApiException(this.message, {this.statusCode});

  final String message;
  final int? statusCode;

  bool get isUnauthorized => statusCode == 401 || statusCode == 403;

  @override
  String toString() => statusCode != null ? 'HTTP $statusCode: $message' : message;
}

class CloudTorrentApiClient {
  CloudTorrentApiClient({
    required this.profile,
    http.Client? httpClient,
    this.timeout = const Duration(seconds: 20),
    String? activeBaseUrlOverride,
    String activeProfileId = 'default',
  }) : _client = httpClient ?? http.Client(),
       _ownsClient = httpClient == null,
       _activeBaseUrl = activeBaseUrlOverride {
    _activeProfileId = activeProfileId;
  }

  final ServerProfile profile;
  final http.Client _client;
  final bool _ownsClient;
  final Duration timeout;
  String? _activeBaseUrl;
  String _activeProfileId = 'default';
  String? _activeProfileToken;

  String get effectiveBaseUrl =>
      (_activeBaseUrl != null && _activeBaseUrl!.isNotEmpty) ? _activeBaseUrl! : profile.baseUrl;
  bool get isUsingLan =>
      _activeBaseUrl != null && _activeBaseUrl!.isNotEmpty && _activeBaseUrl == profile.lanUrl;
  String get activeProfileId => _activeProfileId;

  set activeProfileId(String value) {
    final next = value.trim().isEmpty ? 'default' : value.trim();
    if (next != _activeProfileId) {
      _activeProfileToken = null;
    }
    _activeProfileId = next;
  }

  void setActiveProfileSession(String profileId, String? token) {
    _activeProfileId = profileId.trim().isEmpty ? 'default' : profileId.trim();
    _activeProfileToken = (token != null && token.trim().isNotEmpty) ? token.trim() : null;
  }

  void setEffectiveBaseUrl(String? url) {
    _activeBaseUrl = (url != null && url.trim().isNotEmpty) ? url.trim() : null;
  }

  Uri _uri(String path, [Map<String, String>? query]) =>
      profile.resolveUri(path, query, _activeBaseUrl);

  void close() {
    if (_ownsClient) {
      _client.close();
    }
  }

  Map<String, String> get authHeaders => {
    ...profile.authHeaders,
    if (_activeProfileId.isNotEmpty && _activeProfileId != 'default') 'X-Profile-Id': _activeProfileId,
    if (_activeProfileToken != null && _activeProfileToken!.isNotEmpty) 'X-Profile-Token': _activeProfileToken!,
  };

  String resolveAssetUrl(String rawPath) {
    if (rawPath.startsWith('http://') || rawPath.startsWith('https://')) {
      return rawPath;
    }
    return _uri(rawPath).toString();
  }

  String mediaContentUrl(String itemId) {
    return _uri('/api/media-library/${Uri.encodeComponent(itemId)}/content').toString();
  }

  String torrentStreamUrl(String infoHash, {String? file}) {
    return _uri(
      '/api/torrents/${Uri.encodeComponent(infoHash)}/stream',
      file != null && file.isNotEmpty ? {'file': file} : null,
    ).toString();
  }

  String trickplayVttUrl(String itemId) {
    return _uri('/api/media/trickplay/${Uri.encodeComponent(itemId)}/vtt').toString();
  }

  String sidecarSubtitleUrl(String itemId, String sidecarId) {
    return _uri('/api/media/sidecar', {
      'itemId': itemId,
      'id': sidecarId,
    }).toString();
  }

  Future<bool> probeHealthUrl(String candidateBaseUrl, {Duration probeTimeout = const Duration(milliseconds: 650)}) async {
    try {
      final uri = profile.resolveUri('/healthz', null, candidateBaseUrl);
      final resp = await _client.get(uri, headers: authHeaders).timeout(probeTimeout);
      return resp.statusCode >= 200 && resp.statusCode < 300;
    } catch (_) {
      return false;
    }
  }

  Future<void> uploadTorrentBytes(Uint8List torrentBytes, {bool review = false}) async {
    final uri = _uri('/api/torrentfile', review ? const {'review': '1'} : null);
    await _send(
      () => _client.post(
        uri,
        headers: _headers({'Content-Type': 'application/x-bittorrent'}),
        body: torrentBytes,
      ),
    );
  }

  Future<Map<String, dynamic>> createShareLink(String itemId, {int ttlSeconds = 86400, int maxViews = 0}) async {
    return _postJson('/api/media/share', {
      'itemId': itemId,
      'ttlSeconds': ttlSeconds,
      if (maxViews > 0) 'maxViews': maxViews,
    });
  }

  Future<Map<String, dynamic>> getStorageOverview({int days = 30}) {
    return _getJson('/api/storage/overview', {'days': days.toString()});
  }

  Future<Map<String, dynamic>> runStorageCleanup(List<String> itemIds) {
    return _postJson('/api/storage/cleanup', {
      'confirm': true,
      'itemIds': itemIds,
    });
  }

  Future<List<Map<String, dynamic>>> listProfiles() async {
    final json = await _getJson('/api/profiles');
    final raw = json['profiles'];
    if (raw is List) return raw.whereType<Map<String, dynamic>>().toList();
    return const [];
  }

  Future<Map<String, dynamic>> saveProfile({
    String? id,
    required String name,
    String role = 'viewer',
    String avatar = '🍿',
    String? pin,
  }) {
    return _postJson('/api/profiles', {
      if (id != null && id.isNotEmpty) 'id': id,
      'name': name,
      'role': role,
      'avatar': avatar,
      if (pin != null && pin.isNotEmpty) 'pin': pin,
    });
  }

  Future<bool> verifyProfilePin(String profileId, String pin) async {
    try {
      final resp = await _postJson('/api/profiles/${Uri.encodeComponent(profileId)}/verify', {'pin': pin});
      final token = resp['token']?.toString();
      setActiveProfileSession(profileId, token);
      return true;
    } catch (_) {
      return false;
    }
  }

  Future<String> exchangeDevicePairingCode(String code, {String deviceName = 'Cloud Torrent Mobile'}) async {
    final resp = await _postJson('/api/auth/device/exchange', {
      'code': code.trim(),
      'deviceName': deviceName,
    });
    final token = resp['token']?.toString().trim() ?? '';
    if (token.isEmpty) {
      throw const ApiException('Server did not return a device token');
    }
    return token;
  }

  Future<void> deleteProfile(String profileId) async {
    final uri = _uri('/api/profiles/${Uri.encodeComponent(profileId)}');
    await _send(() => _client.delete(uri, headers: _headers()));
  }

  Future<List<Map<String, dynamic>>> listCastDevices() async {
    final json = await _getJson('/api/cast/devices');
    final raw = json['devices'];
    if (raw is List) return raw.whereType<Map<String, dynamic>>().toList();
    return const [];
  }

  Future<Map<String, dynamic>> addCastDevice(String location) {
    return _postJson('/api/cast/devices', {'location': location});
  }

  Future<Map<String, dynamic>> castPlay({
    required String deviceId,
    required String itemId,
    int startSeconds = 0,
  }) {
    return _postJson('/api/cast/play', {
      'deviceId': deviceId,
      'itemId': itemId,
      'baseUrl': effectiveBaseUrl,
      if (startSeconds > 0) 'startSeconds': startSeconds,
    });
  }

  Future<void> castControl({required String deviceId, required String action, int seconds = 0}) async {
    await _postJson('/api/cast/control', {
      'deviceId': deviceId,
      'action': action,
      if (seconds > 0) 'seconds': seconds,
    });
  }

  Future<Map<String, dynamic>> getSyncConfig() => _getJson('/api/sync/config');

  Future<void> saveSyncConfig({String? traktClientId, String? traktAccessToken, String? doubanUserId}) async {
    await _postJson('/api/sync/config', {
      'traktClientId': ?traktClientId,
      if (traktAccessToken != null && traktAccessToken.isNotEmpty) 'traktAccessToken': traktAccessToken,
      'doubanUserId': ?doubanUserId,
    });
  }

  Future<void> pushTraktHistory() async {
    await _postJson('/api/sync/trakt/push', const {});
  }

  Future<String> downloadTrickplayVtt(String itemId) async {
    final uri = _uri('/api/media/trickplay/${Uri.encodeComponent(itemId)}/vtt');
    final resp = await _send(() => _client.get(uri, headers: _headers()));
    return utf8.decode(resp.bodyBytes);
  }

  Future<Map<String, dynamic>> replaceTorrentSource(String infoHash) {
    return _postJson('/api/torrents/${Uri.encodeComponent(infoHash)}/replace-source', const {});
  }

  Future<Map<String, dynamic>> prioritizeTorrent(String infoHash) {
    return _postJson('/api/torrents/${Uri.encodeComponent(infoHash)}/prioritize', const {});
  }

  Future<Map<String, dynamic>> previewBatchImport() {
    return _getJson('/api/media-library/batch-import/preview');
  }

  Future<Map<String, dynamic>> confirmBatchImport(
    List<Map<String, String>> items, {
    bool fetchSubtitles = true,
  }) {
    return _postJson('/api/media-library/batch-import/confirm', {
      'items': items,
      'fetchSubtitles': fetchSubtitles,
    });
  }

  Future<List<Map<String, dynamic>>> searchBatchFilmList(
    String text, {
    String quality = '1080p',
    String codec = 'x265',
    double maxSizeGiB = 3.0,
    bool preferYts = true,
  }) async {
    final json = await _postJson('/api/batch-list/search', {
      'text': text,
      'rules': {
        'quality': quality,
        'codec': codec,
        'maxSizeGiB': maxSizeGiB,
        'preferYts': preferYts,
        'excludeForeignDubs': true,
      },
    });
    final raw = json['results'];
    if (raw is List) return raw.whereType<Map<String, dynamic>>().toList();
    return const [];
  }

  Future<Map<String, dynamic>> enqueueBatchFilmList(List<Map<String, dynamic>> items) {
    return _postJson('/api/batch-list/enqueue', {'items': items});
  }

  Future<List<Map<String, dynamic>>> getFleetOverview() async {
    final json = await _getJson('/api/fleet/overview');
    final raw = json['nodes'];
    if (raw is List) return raw.whereType<Map<String, dynamic>>().toList();
    return const [];
  }

  Future<Map<String, dynamic>> saveFleetNode({
    required String name,
    required String baseUrl,
    String? username,
    String? password,
  }) {
    return _postJson('/api/fleet/nodes', {
      'name': name,
      'baseUrl': baseUrl,
      if (username != null && username.isNotEmpty) 'username': username,
      if (password != null && password.isNotEmpty) 'password': password,
    });
  }

  Future<void> deleteFleetNode(String id) async {
    final uri = _uri('/api/fleet/nodes/${Uri.encodeComponent(id)}');
    await _send(() => _client.delete(uri, headers: _headers()));
  }

  Future<List<Map<String, dynamic>>> getAuditLog() async {
    final json = await _getJson('/api/audit-log');
    final raw = json['items'];
    if (raw is List) return raw.whereType<Map<String, dynamic>>().toList();
    return const [];
  }

  Future<Map<String, dynamic>> previewJunk() => _getJson('/api/storage/junk-preview');

  Future<Map<String, dynamic>> cleanJunk(List<String> paths) {
    return _postJson('/api/storage/junk-clean', {'confirm': true, 'paths': paths});
  }

  Future<List<Map<String, dynamic>>> getTransferHistory({String? outcome}) async {
    final json = await _getJson(
      '/api/transfer-history',
      outcome != null && outcome.isNotEmpty ? {'outcome': outcome} : null,
    );
    final raw = json['items'];
    if (raw is List) return raw.whereType<Map<String, dynamic>>().toList();
    return const [];
  }

  Future<void> clearTransferHistory() async {
    final uri = _uri('/api/transfer-history');
    await _send(() => _client.delete(uri, headers: _headers()));
  }

  Future<Map<String, dynamic>> startBatchEnrichSubtitles() {
    return _postJson('/api/media-library/batch-enrich', const {});
  }

  Future<Map<String, dynamic>> getBatchEnrichStatus() {
    return _getJson('/api/media-library/batch-enrich');
  }

  Future<Map<String, dynamic>> requestOfflinePack(String itemId, {int maxHeight = 720}) {
    return _postJson('/api/media/offline-pack', {'itemId': itemId, 'maxHeight': maxHeight});
  }

  Future<Map<String, dynamic>> getOfflinePackStatus(String itemId, {int maxHeight = 720}) {
    return _getJson('/api/media/offline-pack/${Uri.encodeComponent(itemId)}', {'maxHeight': maxHeight.toString()});
  }

  Future<Map<String, dynamic>?> checkLatestAppRelease({
    String repo = 'vibewatch/cloud-torrent',
  }) async {
    try {
      final uri = Uri.parse('https://api.github.com/repos/$repo/releases/latest');
      final resp = await _client
          .get(uri, headers: const {'Accept': 'application/vnd.github+json', 'User-Agent': 'CloudTorrentMobile'})
          .timeout(const Duration(seconds: 8));
      if (resp.statusCode != 200) return null;
      final decoded = jsonDecode(utf8.decode(resp.bodyBytes));
      if (decoded is Map<String, dynamic>) return decoded;
      return null;
    } catch (_) {
      return null;
    }
  }

  Future<String> downloadSidecarSubtitleVtt(String itemId, String sidecarId) async {
    final uri = profile.resolveUri('/api/media/sidecar', {
      'itemId': itemId,
      'id': sidecarId,
    });
    final resp = await _send(() => _client.get(uri, headers: _headers()));
    return utf8.decode(resp.bodyBytes, allowMalformed: true);
  }

  Future<MediaJobModel> prepareMedia({
    required String itemId,
    String mode = 'transcode',
    int? maxHeight,
    double? start,
    int? audio,
  }) async {
    final json = await _postJson('/api/media/prepare', {
      'itemId': itemId,
      'mode': mode,
      if (maxHeight != null && maxHeight > 0) 'maxHeight': maxHeight,
      if (start != null && start >= 2) 'start': start.floor(),
      'audio': ?audio,
    });
    return MediaJobModel.fromJson(json);
  }

  Future<MediaJobModel> getMediaJob(String jobId) async {
    final json = await _getJson('/api/media/jobs/${Uri.encodeComponent(jobId)}');
    return MediaJobModel.fromJson(json);
  }

  Future<void> releaseMediaJob(String jobId) async {
    final uri = profile.resolveUri('/api/media/jobs/${Uri.encodeComponent(jobId)}');
    try {
      await _send(() => _client.delete(uri, headers: _headers()));
    } catch (_) {}
  }

  String onlineSubtitleUrl(String token) {
    return profile.resolveUri('/api/subtitles/download', {'id': token}).toString();
  }

  String previewImageUrl(String itemId, int index) {
    return profile
        .resolveUri('/api/media-library/${Uri.encodeComponent(itemId)}/previews/$index')
        .toString();
  }

  Future<AppStateModel> getState() async {
    final json = await _getJson('/api/state');
    return AppStateModel.fromJson(json);
  }

  Future<NetworkStatusResponse> getNetworkStatus() async {
    final json = await _getJson('/api/network/status');
    return NetworkStatusResponse.fromJson(json);
  }

  Future<NetworkStatusResponse> refreshNetwork() async {
    final json = await _postJson('/api/network/refresh', const {});
    return NetworkStatusResponse.fromJson(json);
  }

  Future<List<TorrentFile>> getTorrentFiles(String infoHash) async {
    final uri = _uri('/api/torrent/files', {'hash': infoHash});
    final resp = await _send(() => _client.get(uri, headers: _headers()));
    final decoded = jsonDecode(utf8.decode(resp.bodyBytes));
    if (decoded is List) {
      return decoded.whereType<Map<String, dynamic>>().map(TorrentFile.fromJson).toList();
    }
    return const [];
  }

  Future<void> addUrl(String payload, {bool review = false}) async {
    final uri = _uri('/api/url', review ? {'review': '1'} : null);
    await _send(
      () => _client.post(
        uri,
        headers: _headers({'Content-Type': 'text/plain; charset=utf-8'}),
        body: payload,
      ),
    );
  }

  Future<void> controlTorrent(String command, String infoHash) async {
    final uri = _uri('/api/torrent');
    await _send(
      () => _client.post(
        uri,
        headers: _headers({'Content-Type': 'text/plain; charset=utf-8'}),
        body: '$command:$infoHash',
      ),
    );
  }

  Future<void> confirmFileSelection({
    required String infoHash,
    bool all = false,
    List<String> files = const [],
  }) async {
    await _postJson('/api/selection', {
      'infoHash': infoHash,
      'all': all,
      if (!all) 'files': files,
    });
  }

  Future<void> controlTorrentFile(String command, String infoHash, String filePath) async {
    final uri = _uri('/api/file');
    await _send(
      () => _client.post(
        uri,
        headers: _headers({'Content-Type': 'text/plain; charset=utf-8'}),
        body: '$command:$infoHash:$filePath',
      ),
    );
  }

  Future<MediaOrganization> suggestMediaImport(String itemId) async {
    final json = await _getJson(
      '/api/media-library/${Uri.encodeComponent(itemId)}/import',
      {'suggest': '1'},
    );
    return MediaOrganization.fromJson(json);
  }

  Future<MediaImportPlanModel> previewMediaImport({
    required String itemId,
    required MediaOrganization naming,
    String scope = 'parent',
  }) async {
    final params = <String, String>{
      'scope': scope,
      'category': naming.category,
      'title': naming.title,
      if (naming.year != null && naming.year! > 0) 'year': naming.year.toString(),
      if (naming.season != null && naming.season! > 0) 'season': naming.season.toString(),
      if (naming.episode != null && naming.episode! > 0) 'episode': naming.episode.toString(),
      if (naming.artist != null && naming.artist!.isNotEmpty) 'artist': naming.artist!,
      if (naming.album != null && naming.album!.isNotEmpty) 'album': naming.album!,
    };
    final json = await _getJson('/api/media-library/${Uri.encodeComponent(itemId)}/import', params);
    return MediaImportPlanModel.fromJson(json);
  }

  Future<MediaImportPlanModel> commitMediaImport({
    required String itemId,
    required MediaOrganization naming,
    required String token,
    String scope = 'parent',
  }) async {
    final json = await _postJson('/api/media-library/${Uri.encodeComponent(itemId)}/import', {
      'scope': scope,
      'token': token,
      'naming': {
        'category': naming.category,
        'title': naming.title,
        if (naming.year != null && naming.year! > 0) 'year': naming.year,
        if (naming.season != null && naming.season! > 0) 'season': naming.season,
        if (naming.episode != null && naming.episode! > 0) 'episode': naming.episode,
        if (naming.artist != null && naming.artist!.isNotEmpty) 'artist': naming.artist,
        if (naming.album != null && naming.album!.isNotEmpty) 'album': naming.album,
      },
    });
    return MediaImportPlanModel.fromJson(json);
  }

  Future<List<MetadataCandidateModel>> searchMetadataCandidates({
    required String itemId,
    String? query,
    String? kind,
    int? year,
  }) async {
    final params = <String, String>{
      if (query != null && query.trim().isNotEmpty) 'q': query.trim(),
      if (kind != null && kind.isNotEmpty) 'kind': kind,
      if (year != null && year > 1888) 'year': year.toString(),
    };
    final json = await _getJson('/api/media-library/${Uri.encodeComponent(itemId)}/metadata', params);
    final raw = json['candidates'];
    if (raw is List) {
      return raw.whereType<Map<String, dynamic>>().map(MetadataCandidateModel.fromJson).toList();
    }
    return const [];
  }

  Future<void> bindMediaMetadata({
    required String itemId,
    required String candidateId,
    required String kind,
    String scope = 'group',
  }) async {
    await _postJson('/api/media-library/${Uri.encodeComponent(itemId)}/metadata', {
      'id': candidateId,
      'kind': kind,
      'scope': scope,
    });
  }

  Future<List<SubscriptionRuleModel>> getSubscriptions() async {
    final json = await _getJson('/api/subscriptions');
    final raw = json['items'];
    if (raw is List) {
      return raw.whereType<Map<String, dynamic>>().map(SubscriptionRuleModel.fromJson).toList();
    }
    return const [];
  }

  Future<SubscriptionRuleModel> saveSubscription(SubscriptionRuleModel rule) async {
    final json = await _postJson('/api/subscriptions', rule.toPayload());
    final item = json['item'] is Map<String, dynamic> ? json['item'] as Map<String, dynamic> : json;
    return SubscriptionRuleModel.fromJson(item);
  }

  Future<void> deleteSubscription(String id) async {
    final uri = _uri('/api/subscriptions', {'id': id});
    await _send(() => _client.delete(uri, headers: _headers()));
  }

  Future<void> runSubscriptions({String? id}) async {
    await _postJson('/api/subscriptions/run', {
      if (id != null && id.isNotEmpty) 'id': id,
    });
  }

  Future<void> refreshCatalog() async {
    await _postJson('/api/catalog/refresh', const {});
  }

  Future<IntegrationsOverviewModel> getIntegrations() async {
    final json = await _getJson('/api/integrations');
    return IntegrationsOverviewModel.fromJson(json);
  }

  Future<void> saveRateSchedule(RateScheduleModel schedule) async {
    await _postJson('/api/integrations', {'rateSchedule': schedule.toJson()});
  }

  Future<String> testIntegration(String provider) async {
    final json = await _postJson('/api/integrations/test', {'provider': provider});
    return (json['detail'] as String?) ??
        (json['message'] as String?) ??
        (json['status'] as String?) ??
        'OK';
  }

  Future<String> testNotifications() async {
    final json = await _postJson('/api/integrations/notifications/test', const {});
    final results = json['results'];
    if (results is List && results.isNotEmpty) {
      final summary = results.whereType<Map<String, dynamic>>().map((r) {
        final ch = (r['channel'] as String?) ?? 'channel';
        final ok = r['ok'] == true;
        return '$ch: ${ok ? 'OK' : (r['error'] ?? 'failed')}';
      }).join(', ');
      if (summary.isNotEmpty) return summary;
    }
    return (json['detail'] as String?) ?? (json['message'] as String?) ?? 'OK';
  }

  Future<void> updateServerRateLimits({
    required int downloadKiB,
    required int uploadKiB,
  }) async {
    final dlBytes = downloadKiB > 0 ? downloadKiB * 1024 : 0;
    final ulBytes = uploadKiB > 0 ? uploadKiB * 1024 : 0;
    await _postJson('/api/configure', {
      'DownloadRateLimit': dlBytes,
      'UploadRateLimit': ulBytes,
    });
  }

  Future<Map<String, dynamic>> getDiagnostics() async {
    return _getJson('/api/diagnostics');
  }

  Future<List<Release>> getMovies() async {
    final json = await _getJson('/api/movies');
    final raw = json['movies'];
    if (raw is List) {
      return raw.whereType<Map<String, dynamic>>().map(Release.fromJson).toList();
    }
    return const [];
  }

  Future<List<Release>> getSeries() async {
    final json = await _getJson('/api/series');
    final raw = json['series'];
    if (raw is List) {
      return raw.whereType<Map<String, dynamic>>().map(Release.fromJson).toList();
    }
    return const [];
  }

  Future<Map<String, AcquisitionStatus>> getAcquisitions() async {
    final json = await _getJson('/api/acquisitions');
    final raw = json['statuses'] ?? json['items'] ?? json;
    final result = <String, AcquisitionStatus>{};
    if (raw is List) {
      for (final item in raw.whereType<Map<String, dynamic>>()) {
        final status = AcquisitionStatus.fromJson(item);
        if (status.catalogId.isNotEmpty) {
          result['${status.kind}:${status.catalogId}'] = status;
        }
      }
    } else if (raw is Map<String, dynamic>) {
      raw.forEach((key, value) {
        if (value is Map<String, dynamic>) {
          final status = AcquisitionStatus.fromJson(value);
          if (status.catalogId.isNotEmpty) {
            result['${status.kind}:${status.catalogId}'] = status;
          }
        }
      });
    }
    return result;
  }

  Future<List<MovieTorrent>> getCatalogDownloads(String id, String kind) async {
    final json = await _getJson('/api/catalog/downloads', {'id': id, 'kind': kind});
    final raw = json['downloads'];
    if (raw is List) {
      return raw.whereType<Map<String, dynamic>>().map(MovieTorrent.fromJson).toList();
    }
    return const [];
  }

  Future<void> acquireCatalogTitle({
    required String catalogId,
    required String kind,
    required String source,
  }) async {
    await _postJson('/api/acquisitions', {
      'catalogId': catalogId,
      'kind': kind,
      'source': source,
    });
  }

  Future<List<WatchlistItem>> getWatchlist() async {
    final json = await _getJson('/api/watchlist');
    final raw = json['items'];
    if (raw is List) {
      return raw.whereType<Map<String, dynamic>>().map(WatchlistItem.fromJson).toList();
    }
    return const [];
  }

  Future<WatchlistItem> addToWatchlist(Release release, {String minQuality = '1080p'}) async {
    final json = await _postJson('/api/watchlist', {
      'catalogId': release.id,
      'kind': release.kind,
      'name': release.name,
      if (release.year > 0) 'year': release.year,
      if (release.poster != null && release.poster!.isNotEmpty) 'poster': release.poster,
      'minQuality': minQuality,
      'preferChineseSub': true,
      'excludeCam': true,
      'autoDownload': true,
    });
    final item = json['item'] is Map<String, dynamic> ? json['item'] as Map<String, dynamic> : json;
    return WatchlistItem.fromJson(item);
  }

  Future<void> removeFromWatchlist(String id) async {
    final uri = _uri('/api/watchlist', {'id': id});
    await _send(() => _client.delete(uri, headers: _headers()));
  }

  Future<SearchResponseModel> searchResources(String query, {int page = 1}) async {
    final json = await _getJson('/api/search', {
      'query': query,
      'page': page.toString(),
    });
    return SearchResponseModel.fromJson(json);
  }

  Future<void> createSearchSubscription({
    required String name,
    required String query,
    String protocol = 'all',
    int intervalMinutes = 60,
  }) async {
    await _postJson('/api/subscriptions', {
      'name': name,
      'kind': 'search',
      'query': query,
      'protocol': protocol,
      'intervalMinutes': intervalMinutes,
      'enabled': true,
      'autoDownload': true,
    });
  }

  Future<MediaLibraryResponse> getMediaLibrary({
    String storage = 'stored',
    String? query,
    String? locationId,
  }) async {
    final params = <String, String>{'storage': storage};
    if (query != null && query.trim().isNotEmpty) {
      params['q'] = query.trim();
    }
    if (locationId != null && locationId.isNotEmpty) {
      params['location'] = locationId;
    }
    final json = await _getJson('/api/media-library', params);
    return MediaLibraryResponse.fromJson(json);
  }

  Future<MediaItem> getMediaItem(String id) async {
    final json = await _getJson('/api/media-library/${Uri.encodeComponent(id)}');
    return MediaItem.fromJson(json);
  }

  Future<MediaInfo> getMediaInfo(String itemId) async {
    final json = await _getJson('/api/media/info', {'itemId': itemId});
    return MediaInfo.fromJson(json);
  }

  Future<List<OnlineSubtitleResult>> searchOnlineSubtitles({
    required String itemId,
    String? query,
  }) async {
    final params = <String, String>{'itemId': itemId};
    if (query != null && query.trim().isNotEmpty) {
      params['query'] = query.trim();
    }
    final json = await _getJson('/api/subtitles/search', params);
    final raw = json['results'];
    if (raw is List) {
      return raw.whereType<Map<String, dynamic>>().map(OnlineSubtitleResult.fromJson).toList();
    }
    return const [];
  }

  Future<String> downloadOnlineSubtitleVtt(String token) async {
    final uri = _uri('/api/subtitles/download', {'id': token});
    final resp = await _send(() => _client.get(uri, headers: _headers()));
    return utf8.decode(resp.bodyBytes);
  }

  Future<void> saveOnlineSubtitle({
    required String token,
    required String itemId,
    String? language,
  }) async {
    await _postJson('/api/subtitles/save', {
      'id': token,
      'itemId': itemId,
      if (language != null && language.isNotEmpty) 'language': language,
    });
  }

  Future<List<WatchHistoryItem>> getWatchHistory() async {
    final json = await _getJson('/api/watch-history');
    final raw = json['items'];
    if (raw is List) {
      return raw.whereType<Map<String, dynamic>>().map(WatchHistoryItem.fromJson).toList();
    }
    return const [];
  }

  Future<void> upsertWatchHistory({
    required String key,
    required String title,
    String? itemId,
    String? seriesTitle,
    int? season,
    int? episode,
    double? position,
    double? duration,
    bool? completed,
    bool? favorite,
    bool? dismissedContinue,
    int? audioTrack,
    String? subtitleKey,
  }) async {
    final body = <String, dynamic>{
      'key': key,
      'title': title,
      if (itemId != null && itemId.isNotEmpty) 'itemId': itemId,
      if (seriesTitle != null && seriesTitle.isNotEmpty) 'seriesTitle': seriesTitle,
      if (season != null && season > 0) 'season': season,
      if (episode != null && episode > 0) 'episode': episode,
      'position': ?position,
      if (duration != null && duration > 0) 'duration': duration,
      'completed': ?completed,
      'favorite': ?favorite,
      'dismissedContinue': ?dismissedContinue,
      'audioTrack': ?audioTrack,
      'subtitleKey': ?subtitleKey,
    };
    await _postJson('/api/watch-history', body);
  }

  Map<String, String> _headers([Map<String, String>? extra]) {
    return {
      'Accept': 'application/json',
      ...authHeaders,
      ...?extra,
    };
  }

  Future<Map<String, dynamic>> _getJson(String path, [Map<String, String>? query]) async {
    final uri = _uri(path, query);
    final resp = await _send(() => _client.get(uri, headers: _headers()));
    return _decodeObjectAsync(resp);
  }

  Future<Map<String, dynamic>> _postJson(String path, Map<String, dynamic> payload) async {
    final uri = _uri(path);
    final resp = await _send(
      () => _client.post(
        uri,
        headers: _headers({'Content-Type': 'application/json; charset=utf-8'}),
        body: jsonEncode(payload),
      ),
    );
    if (resp.bodyBytes.isEmpty) return const {};
    final text = utf8.decode(resp.bodyBytes).trim();
    if (text.isEmpty || text == 'OK') return const {};
    return _decodeObjectAsync(resp);
  }

  Future<Map<String, dynamic>> _decodeObjectAsync(http.Response resp) async {
    final bytes = resp.bodyBytes;
    if (bytes.isEmpty) return const {};
    // Offload large catalog/library JSON payloads (>= 64 KiB) to a worker isolate
    // to prevent UI thread frame drops and jank during scrolling.
    if (bytes.length >= 65536) {
      final decoded = await compute(_decodeJsonObjectBytes, bytes);
      if (decoded != null) return decoded;
      throw const ApiException('Unexpected response format from server.');
    }
    final decoded = _decodeJsonObjectBytes(bytes);
    if (decoded != null) return decoded;
    throw const ApiException('Unexpected response format from server.');
  }

  Future<http.Response> _send(Future<http.Response> Function() call) async {
    try {
      final resp = await call().timeout(timeout);
      if (resp.statusCode >= 200 && resp.statusCode < 300) {
        return resp;
      }
      final body = utf8.decode(resp.bodyBytes, allowMalformed: true).trim();
      String message = body;
      if (body.startsWith('{')) {
        try {
          final parsed = jsonDecode(body);
          if (parsed is Map<String, dynamic> && parsed['message'] is String) {
            message = parsed['message'] as String;
          }
        } catch (_) {}
      }
      if (message.isEmpty) {
        message = resp.reasonPhrase ?? 'Request failed';
      }
      throw ApiException(message, statusCode: resp.statusCode);
    } on ApiException {
      rethrow;
    } on TimeoutException {
      throw const ApiException('Request timed out.');
    } catch (e) {
      throw ApiException(e.toString());
    }
  }
}

Map<String, dynamic>? _decodeJsonObjectBytes(Uint8List bytes) {
  final text = utf8.decode(bytes).trim();
  if (text.isEmpty) return const {};
  final decoded = jsonDecode(text);
  return decoded is Map<String, dynamic> ? decoded : null;
}
