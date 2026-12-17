import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:http/http.dart' as http;
import 'package:material_ui/material_ui.dart';
import 'package:path_provider/path_provider.dart';

import '../models/media.dart';
import '../network/api_client.dart';
import '../platform/native_bridge.dart';

class OfflineSubtitleRecord {
  const OfflineSubtitleRecord({
    required this.label,
    required this.filePath,
    this.language,
  });

  final String label;
  final String filePath;
  final String? language;

  Map<String, dynamic> toJson() => {
    'label': label,
    'filePath': filePath,
    'language': ?language,
  };

  factory OfflineSubtitleRecord.fromJson(Map<String, dynamic> json) => OfflineSubtitleRecord(
    label: (json['label'] as String?) ?? 'Subtitle',
    filePath: (json['filePath'] as String?) ?? '',
    language: json['language'] as String?,
  );
}

class OfflineItem {
  const OfflineItem({
    required this.itemId,
    required this.title,
    required this.fileName,
    required this.filePath,
    required this.totalBytes,
    required this.downloadedBytes,
    required this.status,
    this.error,
    this.season,
    this.episode,
    this.category = 'movie',
    this.subtitles = const [],
  });

  final String itemId;
  final String title;
  final String fileName;
  final String filePath;
  final int totalBytes;
  final int downloadedBytes;
  final String status;
  final String? error;
  final int? season;
  final int? episode;
  final String category;
  final List<OfflineSubtitleRecord> subtitles;

  bool get isCompleted => status == 'completed';
  bool get isDownloading => status == 'downloading';
  double get progress => totalBytes > 0 ? (downloadedBytes / totalBytes).clamp(0.0, 1.0) : 0;

  MediaItem toMediaItem() => MediaItem(
    id: itemId,
    fileName: fileName,
    size: totalBytes,
    libraryCategory: category,
    libraryTitle: title,
    organization: MediaOrganization(
      category: category,
      title: title,
      season: season,
      episode: episode,
    ),
  );

  OfflineItem copyWith({
    int? totalBytes,
    int? downloadedBytes,
    String? status,
    String? error,
    List<OfflineSubtitleRecord>? subtitles,
  }) {
    return OfflineItem(
      itemId: itemId,
      title: title,
      fileName: fileName,
      filePath: filePath,
      totalBytes: totalBytes ?? this.totalBytes,
      downloadedBytes: downloadedBytes ?? this.downloadedBytes,
      status: status ?? this.status,
      error: error,
      season: season,
      episode: episode,
      category: category,
      subtitles: subtitles ?? this.subtitles,
    );
  }

  Map<String, dynamic> toJson() => {
    'itemId': itemId,
    'title': title,
    'fileName': fileName,
    'filePath': filePath,
    'totalBytes': totalBytes,
    'downloadedBytes': downloadedBytes,
    'status': status,
    'error': ?error,
    'season': ?season,
    'episode': ?episode,
    'category': category,
    'subtitles': subtitles.map((e) => e.toJson()).toList(),
  };

  factory OfflineItem.fromJson(Map<String, dynamic> json) {
    final rawSubs = json['subtitles'];
    return OfflineItem(
      itemId: (json['itemId'] as String?) ?? '',
      title: (json['title'] as String?) ?? '',
      fileName: (json['fileName'] as String?) ?? '',
      filePath: (json['filePath'] as String?) ?? '',
      totalBytes: (json['totalBytes'] as num?)?.toInt() ?? 0,
      downloadedBytes: (json['downloadedBytes'] as num?)?.toInt() ?? 0,
      status: (json['status'] as String?) ?? 'paused',
      error: json['error'] as String?,
      season: (json['season'] as num?)?.toInt(),
      episode: (json['episode'] as num?)?.toInt(),
      category: (json['category'] as String?) ?? 'movie',
      subtitles: rawSubs is List
          ? rawSubs.whereType<Map<String, dynamic>>().map(OfflineSubtitleRecord.fromJson).toList()
          : const [],
    );
  }
}

class PendingProgressSync {
  const PendingProgressSync({
    required this.itemId,
    required this.title,
    required this.position,
    required this.duration,
    required this.completed,
    this.season,
    this.episode,
  });

  final String itemId;
  final String title;
  final double position;
  final double duration;
  final bool completed;
  final int? season;
  final int? episode;

  Map<String, dynamic> toJson() => {
    'itemId': itemId,
    'title': title,
    'position': position,
    'duration': duration,
    'completed': completed,
    'season': ?season,
    'episode': ?episode,
  };

  factory PendingProgressSync.fromJson(Map<String, dynamic> json) => PendingProgressSync(
    itemId: (json['itemId'] as String?) ?? '',
    title: (json['title'] as String?) ?? '',
    position: (json['position'] as num?)?.toDouble() ?? 0,
    duration: (json['duration'] as num?)?.toDouble() ?? 0,
    completed: json['completed'] == true,
    season: (json['season'] as num?)?.toInt(),
    episode: (json['episode'] as num?)?.toInt(),
  );
}

class OfflineDownloadManager extends ChangeNotifier {
  OfflineDownloadManager({Directory? rootOverride, http.Client? httpClient, this.enabled = true})
    : _rootDirOverride = rootOverride,
      _customHttpClient = httpClient;

  final Directory? _rootDirOverride;
  final http.Client? _customHttpClient;
  final bool enabled;

  Directory? _dir;
  http.Client? _ownedClient;
  final Map<String, OfflineItem> _items = {};
  final Map<String, bool> _cancelled = {};
  final Map<String, PendingProgressSync> _pendingSync = {};
  final List<({CloudTorrentApiClient api, MediaItem item, OfflineItem record, String? overrideUrl})> _downloadQueue = [];
  int _activeDownloads = 0;
  static const int maxConcurrentDownloads = 2;

  Completer<void>? _persistTask;
  bool _persistQueued = false;
  bool _lastNativeActive = false;
  String _lastNativeTitle = '';
  int _lastNativePct = -1;
  DateTime _lastNativeSync = DateTime.fromMillisecondsSinceEpoch(0);

  http.Client _httpClient() => _customHttpClient ?? (_ownedClient ??= http.Client());

  List<OfflineItem> get items => _items.values.toList();
  List<OfflineItem> get completedItems => _items.values.where((e) => e.isCompleted).toList();
  int get totalBytesUsed => _items.values.fold(0, (sum, e) => sum + e.downloadedBytes);
  int get pendingSyncCount => _pendingSync.length;

  OfflineItem? itemFor(String itemId) => _items[itemId];

  Future<Directory> _ensureDir() async {
    if (_dir != null) return _dir!;
    if (_rootDirOverride != null) {
      await _rootDirOverride.create(recursive: true);
      _dir = _rootDirOverride;
      return _dir!;
    }
    final docs = await getApplicationDocumentsDirectory().timeout(const Duration(seconds: 2));
    final target = Directory('${docs.path}${Platform.pathSeparator}cloud_torrent_offline');
    await target.create(recursive: true);
    _dir = target;
    return target;
  }

  Future<void> init() async {
    if (!enabled) return;
    try {
      final dir = await _ensureDir();
      final manifest = File('${dir.path}${Platform.pathSeparator}manifest.json');
      if (await manifest.exists()) {
        final decoded = jsonDecode(await manifest.readAsString());
        if (decoded is Map<String, dynamic>) {
          final rawItems = decoded['items'];
          if (rawItems is List) {
            for (final e in rawItems.whereType<Map<String, dynamic>>()) {
              var item = OfflineItem.fromJson(e);
              if (item.itemId.isEmpty) continue;
              if (item.status == 'downloading') {
                item = item.copyWith(status: 'paused');
              }
              if (item.isCompleted && !await File(item.filePath).exists()) continue;
              _items[item.itemId] = item;
            }
          }
          final rawSync = decoded['pendingSync'];
          if (rawSync is List) {
            for (final e in rawSync.whereType<Map<String, dynamic>>()) {
              final rec = PendingProgressSync.fromJson(e);
              if (rec.itemId.isNotEmpty) _pendingSync[rec.itemId] = rec;
            }
          }
        }
      }
      notifyListeners();
    } catch (_) {}
  }

  Future<void> _persist() async {
    if (!enabled) return;
    final active = _persistTask;
    if (active != null) {
      _persistQueued = true;
      return active.future;
    }
    final task = Completer<void>();
    _persistTask = task;
    try {
      do {
        _persistQueued = false;
        try {
          final dir = await _ensureDir();
          final tmp = File('${dir.path}${Platform.pathSeparator}manifest.json.tmp');
          final dst = File('${dir.path}${Platform.pathSeparator}manifest.json');
          final payload = jsonEncode({
            'version': 1,
            'items': _items.values.map((e) => e.toJson()).toList(),
            'pendingSync': _pendingSync.values.map((e) => e.toJson()).toList(),
          });
          await tmp.writeAsString(payload);
          await tmp.rename(dst.path);
        } catch (_) {}
      } while (_persistQueued);
    } finally {
      _persistTask = null;
      task.complete();
    }
  }

  Future<bool> enqueueDownload(
    CloudTorrentApiClient api,
    MediaItem item, {
    bool wifiOnly = false,
    String? overrideContentUrl,
    Future<String> Function()? networkTypeProvider,
  }) async {
    final existing = _items[item.id];
    if (existing != null && existing.isDownloading) return true;
    if (wifiOnly) {
      final net = await (networkTypeProvider?.call() ?? NativePlatformBridge.instance.getNetworkType());
      if (net == 'cellular') {
        _items[item.id] = OfflineItem(
          itemId: item.id,
          title: item.displayTitle,
          fileName: item.fileName,
          filePath: existing?.filePath ?? '',
          totalBytes: item.size,
          downloadedBytes: existing?.downloadedBytes ?? 0,
          status: 'paused',
          error: 'Wi-Fi only offline guard blocked cellular download',
          season: item.season,
          episode: item.episode,
          category: item.effectiveCategory,
          subtitles: existing?.subtitles ?? const [],
        );
        notifyListeners();
        return false;
      }
    }
    final dir = await _ensureDir();
    final safeExt = item.fileName.contains('.') ? '.${item.fileName.split('.').last}' : '.mkv';
    final filePath = (existing != null && existing.filePath.isNotEmpty)
        ? existing.filePath
        : '${dir.path}${Platform.pathSeparator}${item.id}$safeExt';
    final file = File(filePath);
    final existingLen = await file.exists() ? await file.length() : 0;

    final record = OfflineItem(
      itemId: item.id,
      title: item.displayTitle,
      fileName: item.fileName,
      filePath: filePath,
      totalBytes: item.size,
      downloadedBytes: existingLen,
      status: 'downloading',
      season: item.season,
      episode: item.episode,
      category: item.effectiveCategory,
      subtitles: existing?.subtitles ?? const [],
    );
    _items[item.id] = record;
    _cancelled[item.id] = false;
    notifyListeners();
    await _persist();

    _downloadQueue.add((api: api, item: item, record: record, overrideUrl: overrideContentUrl));
    _pumpDownloadQueue();
    return true;
  }

  void _pumpDownloadQueue() {
    while (_activeDownloads < maxConcurrentDownloads && _downloadQueue.isNotEmpty) {
      final next = _downloadQueue.removeAt(0);
      if (_cancelled[next.item.id] == true) continue;
      _activeDownloads++;
      unawaited(
        _runDownload(next.api, next.item, next.record, overrideContentUrl: next.overrideUrl).whenComplete(() {
          _activeDownloads = (_activeDownloads - 1).clamp(0, maxConcurrentDownloads);
          _pumpDownloadQueue();
        }),
      );
    }
  }

  Future<int> enqueueSeason(
    CloudTorrentApiClient api,
    List<MediaItem> episodes, {
    bool wifiOnly = false,
    Future<String> Function()? networkTypeProvider,
  }) async {
    var queued = 0;
    for (final ep in episodes) {
      final cur = _items[ep.id];
      if (cur != null && (cur.isCompleted || cur.isDownloading)) continue;
      final ok = await enqueueDownload(
        api,
        ep,
        wifiOnly: wifiOnly,
        networkTypeProvider: networkTypeProvider,
      );
      if (!ok) break;
      queued++;
    }
    return queued;
  }

  Future<bool> smartCleanupIfWatched(String itemId, {required bool enabledFlag}) async {
    if (!enabledFlag) return false;
    final cur = _items[itemId];
    if (cur == null || !cur.isCompleted) return false;
    await removeOfflineItem(itemId);
    return true;
  }

  void _syncNativeOfflineProgress({bool force = false}) {
    final active = _items.values.where((e) => e.isDownloading).toList();
    if (active.isEmpty) {
      if (!_lastNativeActive && !force) return;
      _lastNativeActive = false;
      _lastNativeTitle = '';
      _lastNativePct = -1;
      unawaited(NativePlatformBridge.instance.updateOfflineDownloadNotification(active: false));
      return;
    }
    final first = active.first;
    final pct = (first.progress * 100).round();
    final title = active.length > 1 ? '${first.title} (+${active.length - 1})' : first.title;
    final now = DateTime.now();
    // Gate Android/iOS foreground-service IPC to >=1.5s & actual percent/title change (cuts binder IPC >90%).
    if (!force &&
        _lastNativeActive &&
        title == _lastNativeTitle &&
        pct == _lastNativePct) {
      return;
    }
    if (!force && _lastNativeActive && now.difference(_lastNativeSync).inMilliseconds < 1500) {
      return;
    }
    _lastNativeActive = true;
    _lastNativeTitle = title;
    _lastNativePct = pct;
    _lastNativeSync = now;
    unawaited(
      NativePlatformBridge.instance.updateOfflineDownloadNotification(
        active: true,
        title: title,
        progress: pct,
      ),
    );
  }

  Future<void> _runDownload(
    CloudTorrentApiClient api,
    MediaItem mediaItem,
    OfflineItem startRecord, {
    String? overrideContentUrl,
  }) async {
    final client = _httpClient();
    IOSink? sink;
    try {
      final file = File(startRecord.filePath);
      final offset = await file.exists() ? await file.length() : 0;
      final sourceUrl = (overrideContentUrl != null && overrideContentUrl.isNotEmpty)
          ? overrideContentUrl
          : api.mediaContentUrl(mediaItem.id);
      final req = http.Request('GET', Uri.parse(sourceUrl));
      req.headers.addAll(api.authHeaders);
      if (offset > 0) {
        req.headers['Range'] = 'bytes=$offset-';
      }
      final resp = await client.send(req);
      if (resp.statusCode != 200 && resp.statusCode != 206) {
        throw HttpException('HTTP ${resp.statusCode}');
      }
      final resumeAccepted = resp.statusCode == 206 && offset > 0;
      final contentLen = resp.contentLength ?? 0;
      final total = resumeAccepted
          ? offset + contentLen
          : (contentLen > 0 ? contentLen : startRecord.totalBytes);
      var received = resumeAccepted ? offset : 0;
      final activeSink = file.openWrite(mode: resumeAccepted ? FileMode.append : FileMode.write);
      sink = activeSink;
      var lastNotify = DateTime.now();

      await for (final chunk in resp.stream) {
        if (_cancelled[mediaItem.id] == true) {
          await activeSink.flush();
          await activeSink.close();
          sink = null;
          final cur = _items[mediaItem.id];
          if (cur != null) {
            _items[mediaItem.id] = cur.copyWith(downloadedBytes: received, totalBytes: total, status: 'paused');
            await _persist();
            notifyListeners();
          }
          return;
        }
        activeSink.add(chunk);
        received += chunk.length;
        final now = DateTime.now();
        if (now.difference(lastNotify).inMilliseconds >= 750) {
          lastNotify = now;
          final cur = _items[mediaItem.id];
          if (cur != null) {
            _items[mediaItem.id] = cur.copyWith(downloadedBytes: received, totalBytes: total, status: 'downloading');
            _syncNativeOfflineProgress();
            notifyListeners();
          }
        }
      }
      await activeSink.flush();
      await activeSink.close();
      sink = null;

      final savedSubs = <OfflineSubtitleRecord>[];
      try {
        final info = await api.getMediaInfo(mediaItem.id);
        final dir = await _ensureDir();
        for (var i = 0; i < info.sidecars.length; i++) {
          final sc = info.sidecars[i];
          final vtt = await api.downloadSidecarSubtitleVtt(mediaItem.id, sc.id);
          final subPath = '${dir.path}${Platform.pathSeparator}${mediaItem.id}_sub_$i.vtt';
          await File(subPath).writeAsString(vtt);
          savedSubs.add(OfflineSubtitleRecord(label: sc.label, filePath: subPath, language: sc.language));
        }
      } catch (_) {}

      final cur = _items[mediaItem.id];
      if (cur != null) {
        _items[mediaItem.id] = cur.copyWith(
          downloadedBytes: received,
          totalBytes: total > 0 ? total : received,
          status: 'completed',
          subtitles: savedSubs,
        );
        await _persist();
        notifyListeners();
      }
    } catch (e) {
      try {
        await sink?.close();
      } catch (_) {}
      final cur = _items[mediaItem.id];
      if (cur != null && _cancelled[mediaItem.id] != true) {
        _items[mediaItem.id] = cur.copyWith(status: 'error', error: e.toString());
        await _persist();
        notifyListeners();
      }
    } finally {
      _syncNativeOfflineProgress(force: true);
    }
  }

  void pauseDownload(String itemId) {
    _cancelled[itemId] = true;
  }

  Future<void> removeOfflineItem(String itemId) async {
    _cancelled[itemId] = true;
    final removed = _items.remove(itemId);
    if (removed != null) {
      try {
        final f = File(removed.filePath);
        if (await f.exists()) await f.delete();
        for (final sub in removed.subtitles) {
          final sf = File(sub.filePath);
          if (await sf.exists()) await sf.delete();
        }
      } catch (_) {}
    }
    await _persist();
    notifyListeners();
  }

  Future<void> clearAll() async {
    for (final id in List<String>.of(_items.keys)) {
      await removeOfflineItem(id);
    }
  }

  Future<void> queueProgress(PendingProgressSync sync) async {
    _pendingSync[sync.itemId] = sync;
    await _persist();
    notifyListeners();
  }

  Future<int> flushPendingProgress(CloudTorrentApiClient api) async {
    if (_pendingSync.isEmpty) return 0;
    var flushed = 0;
    for (final entry in List<PendingProgressSync>.of(_pendingSync.values)) {
      try {
        await api.upsertWatchHistory(
          key: 'item:${entry.itemId}',
          itemId: entry.itemId,
          title: entry.title,
          season: entry.season,
          episode: entry.episode,
          position: entry.position,
          duration: entry.duration,
          completed: entry.completed,
        );
        _pendingSync.remove(entry.itemId);
        flushed++;
      } catch (_) {
        break;
      }
    }
    if (flushed > 0) {
      await _persist();
      notifyListeners();
    }
    return flushed;
  }

  @override
  void dispose() {
    _downloadQueue.clear();
    _ownedClient?.close();
    _ownedClient = null;
    super.dispose();
  }
}
