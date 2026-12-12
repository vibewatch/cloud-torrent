import 'dart:async';
import 'dart:convert';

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
  }) : _client = httpClient ?? http.Client(),
       _ownsClient = httpClient == null;

  final ServerProfile profile;
  final http.Client _client;
  final bool _ownsClient;
  final Duration timeout;

  void close() {
    if (_ownsClient) {
      _client.close();
    }
  }

  Map<String, String> get authHeaders => profile.authHeaders;

  String resolveAssetUrl(String rawPath) {
    if (rawPath.startsWith('http://') || rawPath.startsWith('https://')) {
      return rawPath;
    }
    return profile.resolveUri(rawPath).toString();
  }

  String mediaContentUrl(String itemId) {
    return profile.resolveUri('/api/media-library/${Uri.encodeComponent(itemId)}/content').toString();
  }

  String sidecarSubtitleUrl(String itemId, String sidecarId) {
    return profile
        .resolveUri('/api/media/sidecar', {
          'itemId': itemId,
          'id': sidecarId,
        })
        .toString();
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
    final uri = profile.resolveUri('/api/torrent/files', {'hash': infoHash});
    final resp = await _send(() => _client.get(uri, headers: _headers()));
    final decoded = jsonDecode(utf8.decode(resp.bodyBytes));
    if (decoded is List) {
      return decoded.whereType<Map<String, dynamic>>().map(TorrentFile.fromJson).toList();
    }
    return const [];
  }

  Future<void> addUrl(String payload, {bool review = false}) async {
    final uri = profile.resolveUri('/api/url', review ? {'review': '1'} : null);
    await _send(
      () => _client.post(
        uri,
        headers: _headers({'Content-Type': 'text/plain; charset=utf-8'}),
        body: payload,
      ),
    );
  }

  Future<void> controlTorrent(String command, String infoHash) async {
    final uri = profile.resolveUri('/api/torrent');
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
    final uri = profile.resolveUri('/api/file');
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
    final uri = profile.resolveUri('/api/subscriptions', {'id': id});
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
    final uri = profile.resolveUri('/api/watchlist', {'id': id});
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
    final uri = profile.resolveUri('/api/subtitles/download', {'id': token});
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
      ...profile.authHeaders,
      ...?extra,
    };
  }

  Future<Map<String, dynamic>> _getJson(String path, [Map<String, String>? query]) async {
    final uri = profile.resolveUri(path, query);
    final resp = await _send(() => _client.get(uri, headers: _headers()));
    return _decodeObject(resp);
  }

  Future<Map<String, dynamic>> _postJson(String path, Map<String, dynamic> payload) async {
    final uri = profile.resolveUri(path);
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
    return _decodeObject(resp);
  }

  Map<String, dynamic> _decodeObject(http.Response resp) {
    final text = utf8.decode(resp.bodyBytes).trim();
    if (text.isEmpty) return const {};
    final decoded = jsonDecode(text);
    if (decoded is Map<String, dynamic>) {
      return decoded;
    }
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
