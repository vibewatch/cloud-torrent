import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:http/http.dart' as http;

import '../features/audio/audio_controller.dart';
import '../core/models/app_state.dart';
import '../core/models/media.dart';
import '../core/models/player_prefs.dart';
import '../core/models/server_profile.dart';
import '../core/network/api_client.dart';
import '../core/offline/offline_manager.dart';
import '../core/platform/native_bridge.dart';
import '../core/storage/server_store.dart';

typedef ApiClientFactory = CloudTorrentApiClient Function(ServerProfile profile);

class AppController extends ChangeNotifier {
  AppController({
    ServerVault? store,
    ApiClientFactory? clientFactory,
    OfflineDownloadManager? offlineManager,
    AudioPlayerController? audioController,
    this.enablePolling = true,
  }) : _store = store ?? SecureServerStore(),
       _clientFactory = clientFactory ?? ((p) => CloudTorrentApiClient(profile: p)),
       offline = offlineManager ?? OfflineDownloadManager(),
       audio = audioController ?? AudioPlayerController();

  final ServerVault _store;
  final ApiClientFactory _clientFactory;
  final OfflineDownloadManager offline;
  final AudioPlayerController audio;
  final bool enablePolling;

  bool _initialized = false;
  List<ServerProfile> _servers = const [];
  ServerProfile? _activeServer;
  CloudTorrentApiClient? _client;
  ThemeMode _themeMode = ThemeMode.dark;
  Locale? _locale;
  PlayerPrefs _playerPrefs = const PlayerPrefs();
  AppStateModel? _appState;
  Map<String, WatchHistoryItem> _watchHistory = const {};
  String? _connectionError;
  Timer? _pollTimer;
  Duration? _currentPollInterval;
  Future<void>? _refreshFuture;
  int _consecutiveErrors = 0;
  int _activeTabIndex = 0;
  bool _mediaPlaybackActive = false;
  bool _inForeground = true;
  bool _locked = false;
  String? _lastStateSignature;
  String _lastWatchHistorySignature = '';
  final Set<String> _knownIncompleteHashes = {};
  final Set<String> _notifiedCompletedHashes = {};

  /// Fine-grained notifier that fires ONLY when app-level chrome changes
  /// (init, lock state, active server presence, theme, or locale) so
  /// MaterialApp never rebuilds on 4-second state polls.
  final ValueNotifier<int> chromeVersion = ValueNotifier<int>(0);
  final ValueNotifier<int> stateVersion = ValueNotifier<int>(0);
  final ValueNotifier<int> watchHistoryVersion = ValueNotifier<int>(0);
  final ValueNotifier<int> prefsVersion = ValueNotifier<int>(0);

  bool get initialized => _initialized;
  bool get inForeground => _inForeground;
  bool get isPollingActive => _pollTimer != null;
  Duration? get currentPollInterval => _currentPollInterval;
  bool get isLocked => _locked;
  bool get isUsingLan => _client?.isUsingLan == true;
  int get activeTabIndex => _activeTabIndex;
  bool get mediaPlaybackActive => _mediaPlaybackActive;
  String get activeProfileId => _playerPrefs.activeProfileId;
  List<ServerProfile> get servers => _servers;
  ServerProfile? get activeServer => _activeServer;
  CloudTorrentApiClient? get client => _client;
  ThemeMode get themeMode => _themeMode;
  Locale? get locale => _locale;
  PlayerPrefs get playerPrefs => _playerPrefs;
  AppStateModel? get appState => _appState;
  Map<String, WatchHistoryItem> get watchHistory => _watchHistory;
  String? get connectionError => _connectionError;

  void _bumpChrome() => chromeVersion.value++;
  void _bumpState() => stateVersion.value++;
  void _bumpWatchHistory() => watchHistoryVersion.value++;

  Future<void> init() async {
    await offline.init();
    _servers = await _store.loadServers();
    _themeMode = await _store.loadThemeMode();
    _playerPrefs = await _store.loadPlayerPrefs();
    _locked = _playerPrefs.biometricLockEnabled;
    final localeCode = await _store.loadLocaleCode();
    _locale = localeCode != null && localeCode.isNotEmpty ? Locale(localeCode) : null;
    final activeId = await _store.loadActiveServerId();
    if (_servers.isNotEmpty) {
      final matched = _servers.where((s) => s.id == activeId);
      final target = matched.isNotEmpty ? matched.first : _servers.first;
      _setActiveServerInternal(target);
      unawaited(resolveBestEndpoint());
      unawaited(refreshState());
      unawaited(refreshWatchHistory());
    }
    _initialized = true;
    _bumpChrome();
    notifyListeners();
  }

  Future<bool> unlockWithBiometrics(String reason) async {
    final ok = await NativePlatformBridge.instance.authenticateBiometric(reason);
    if (ok) {
      _locked = false;
      _scheduleNextPoll();
      _bumpChrome();
      notifyListeners();
    }
    return ok;
  }

  void lockAppIfEnabled() {
    if (_playerPrefs.biometricLockEnabled && !_locked) {
      _locked = true;
      _stopPolling();
      _bumpChrome();
      notifyListeners();
    }
  }

  static const int downloadsTabIndex = 3;

  /// Updates the currently visible tab so polling can back off when the user
  /// is not watching live transfer speeds on the Downloads tab.
  void setActiveTabIndex(int index) {
    if (_activeTabIndex == index) return;
    _activeTabIndex = index;
    _scheduleNextPoll();
    if (index == downloadsTabIndex && _inForeground && !_locked && !_mediaPlaybackActive) {
      unawaited(refreshState());
    }
  }

  /// Suspends background /api/state polling during fullscreen cinema playback
  /// to avoid waking the radio and main isolate while hardware video decodes.
  void setMediaPlaybackActive(bool playing) {
    if (_mediaPlaybackActive == playing) return;
    _mediaPlaybackActive = playing;
    if (playing) {
      _stopPolling();
    } else {
      _scheduleNextPoll();
    }
  }

  Future<bool> resolveBestEndpoint() async {
    final api = _client;
    final srv = _activeServer;
    final prevLan = api?.isUsingLan == true;
    if (api == null || srv == null || !srv.hasLanUrl) {
      api?.setEffectiveBaseUrl(null);
      if (prevLan) {
        _bumpState();
        notifyListeners();
      }
      return false;
    }
    final lanOk = await api.probeHealthUrl(srv.lanUrl);
    api.setEffectiveBaseUrl(lanOk ? srv.lanUrl : null);
    if (prevLan != lanOk) {
      _bumpState();
      notifyListeners();
    }
    return lanOk;
  }

  Future<void> setActiveProfile(String profileId) async {
    final clean = profileId.trim().isEmpty ? 'default' : profileId.trim();
    _client?.activeProfileId = clean;
    await updatePlayerPrefs(_playerPrefs.copyWith(activeProfileId: clean));
    await refreshWatchHistory();
  }

  Future<AppStateModel> testServer(ServerProfile candidate, {http.Client? httpClient}) async {
    final testClient = httpClient != null
        ? CloudTorrentApiClient(profile: candidate, httpClient: httpClient)
        : _clientFactory(candidate);
    try {
      return await testClient.getState();
    } finally {
      if (httpClient == null) {
        testClient.close();
      }
    }
  }

  Future<ServerProfile> resolvePairingProfile(
    ServerProfile candidate, {
    String deviceName = 'Cloud Torrent Mobile',
    http.Client? httpClient,
  }) async {
    final code = candidate.pairingCode.trim();
    if (code.isEmpty) return candidate;
    final temp = httpClient != null
        ? CloudTorrentApiClient(profile: candidate, httpClient: httpClient)
        : _clientFactory(candidate);
    try {
      final token = await temp.exchangeDevicePairingCode(code, deviceName: deviceName);
      return candidate.copyWith(bearerToken: token, pairingCode: '');
    } finally {
      if (httpClient == null) {
        temp.close();
      }
    }
  }

  Future<void> saveAndActivateServer(ServerProfile profile) async {
    final updated = List<ServerProfile>.of(_servers);
    final idx = updated.indexWhere((s) => s.id == profile.id);
    if (idx >= 0) {
      updated[idx] = profile;
    } else {
      updated.add(profile);
    }
    _servers = updated;
    await _store.saveServers(_servers);
    await selectServer(profile.id);
  }

  Future<void> selectServer(String serverId) async {
    final matched = _servers.where((s) => s.id == serverId);
    if (matched.isEmpty) return;
    _setActiveServerInternal(matched.first);
    await _store.saveActiveServerId(serverId);
    _appState = null;
    _lastStateSignature = null;
    _watchHistory = const {};
    _lastWatchHistorySignature = '';
    _connectionError = null;
    _consecutiveErrors = 0;
    _bumpChrome();
    _bumpState();
    _bumpWatchHistory();
    notifyListeners();
    await Future.wait([refreshState(), refreshWatchHistory()]);
  }

  Future<void> removeServer(String serverId) async {
    _servers = _servers.where((s) => s.id != serverId).toList();
    await _store.saveServers(_servers);
    if (_activeServer?.id == serverId) {
      if (_servers.isNotEmpty) {
        await selectServer(_servers.first.id);
      } else {
        _stopPolling();
        _client?.close();
        _client = null;
        _activeServer = null;
        _appState = null;
        _lastStateSignature = null;
        _watchHistory = const {};
        _lastWatchHistorySignature = '';
        await _store.saveActiveServerId(null);
        _bumpChrome();
        _bumpState();
        _bumpWatchHistory();
        notifyListeners();
      }
    } else {
      _bumpChrome();
      notifyListeners();
    }
  }

  Future<void> setThemeMode(ThemeMode mode) async {
    if (_themeMode == mode) return;
    _themeMode = mode;
    await _store.saveThemeMode(mode);
    _bumpChrome();
    notifyListeners();
  }

  Future<void> setLocaleCode(String? code) async {
    final next = code != null && code.isNotEmpty ? Locale(code) : null;
    if (_locale == next) return;
    _locale = next;
    await _store.saveLocaleCode(code);
    _bumpChrome();
    notifyListeners();
  }

  Future<void> updatePlayerPrefs(PlayerPrefs prefs) async {
    _playerPrefs = prefs;
    await _store.savePlayerPrefs(prefs);
    prefsVersion.value++;
    notifyListeners();
  }

  String _computeStateSignature(AppStateModel s) {
    final b = StringBuffer()
      ..write(s.title)
      ..write('|')
      ..write(s.version)
      ..write('|')
      ..write(s.diskFree)
      ..write('|')
      ..write(s.mediaAvailable)
      ..write('|')
      ..write(s.rateLimit.active)
      ..write('|')
      ..write(s.rateLimit.window)
      ..write('|')
      ..write(s.warnings.join(';'))
      ..write('|')
      ..write(s.p2p.btDhtNodesLive)
      ..write(':')
      ..write(s.p2p.ed2kHighId)
      ..write(':')
      ..write(s.p2p.ed2kServersHealthy)
      ..write(':')
      ..write(s.p2p.kadContacts);
    for (final t in s.torrents) {
      b
        ..write('#')
        ..write(t.infoHash)
        ..write(':')
        ..write(t.status)
        ..write(':')
        ..write(t.started)
        ..write(':')
        ..write(t.active)
        ..write(':')
        ..write(t.percent.toStringAsFixed(1))
        ..write(':')
        ..write(t.downloaded)
        ..write(':')
        ..write(t.downloadRate.round())
        ..write(':')
        ..write(t.uploadRate.round())
        ..write(':')
        ..write(t.activePeers)
        ..write(':')
        ..write(t.queueOrder)
        ..write(':')
        ..write(t.etaSeconds)
        ..write(':')
        ..write(t.error ?? '');
    }
    return b.toString();
  }

  String _computeWatchHistorySignature(Map<String, WatchHistoryItem> map) {
    if (map.isEmpty) return '';
    final keys = map.keys.toList()..sort();
    final b = StringBuffer();
    for (final k in keys) {
      final it = map[k]!;
      b
        ..write(k)
        ..write(':')
        ..write(it.position.round())
        ..write(':')
        ..write(it.completed)
        ..write(':')
        ..write(it.favorite)
        ..write(':')
        ..write(it.dismissedContinue)
        ..write(':')
        ..write(it.updatedAt)
        ..write(';');
    }
    return b.toString();
  }

  Future<void> refreshState() {
    final existing = _refreshFuture;
    if (existing != null) return existing;
    final future = _performRefreshState();
    _refreshFuture = future;
    return future.whenComplete(() {
      if (identical(_refreshFuture, future)) {
        _refreshFuture = null;
      }
    });
  }

  Future<void> _performRefreshState() async {
    final api = _client;
    if (api == null) return;
    try {
      final state = await api.getState();
      if (_client != api) return;
      _consecutiveErrors = 0;
      for (final t in state.torrents) {
        if (!t.isCompleted) {
          _knownIncompleteHashes.add(t.infoHash);
        } else if (_knownIncompleteHashes.remove(t.infoHash) &&
            _notifiedCompletedHashes.add(t.infoHash)) {
          unawaited(
            NativePlatformBridge.instance.showNotification(
              title: _locale?.languageCode == 'zh' ? '下载已完成' : 'Download Complete',
              body: t.name,
            ),
          );
        }
      }
      final sig = _computeStateSignature(state);
      final changed = sig != _lastStateSignature || _connectionError != null;
      _appState = state;
      _lastStateSignature = sig;
      _connectionError = null;
      if (offline.pendingSyncCount > 0) {
        unawaited(offline.flushPendingProgress(api));
      }
      if (changed) {
        _bumpState();
        notifyListeners();
      }
    } catch (e) {
      if (_client != api) return;
      _consecutiveErrors = (_consecutiveErrors + 1).clamp(1, 5);
      final nextErr = e.toString();
      if (_connectionError != nextErr) {
        _connectionError = nextErr;
        _bumpState();
        notifyListeners();
      }
    } finally {
      _scheduleNextPoll();
    }
  }

  Future<void> refreshWatchHistory() async {
    final api = _client;
    if (api == null) return;
    try {
      final items = await api.getWatchHistory();
      if (_client != api) return;
      final map = <String, WatchHistoryItem>{};
      for (final item in items) {
        map[item.key] = item;
        if (item.itemId != null && item.itemId!.isNotEmpty) {
          map['item:${item.itemId}'] = item;
        }
      }
      final sig = _computeWatchHistorySignature(map);
      if (sig == _lastWatchHistorySignature) return;
      _watchHistory = map;
      _lastWatchHistorySignature = sig;
      _bumpWatchHistory();
      notifyListeners();
    } catch (_) {}
  }

  WatchHistoryItem? historyForMediaItem(String itemId) {
    return _watchHistory['item:$itemId'];
  }

  Future<void> toggleFavorite(MediaItem item) async {
    final api = _client;
    if (api == null) return;
    final key = 'item:${item.id}';
    final existing = _watchHistory[key];
    final nextFav = !(existing?.favorite ?? false);
    await api.upsertWatchHistory(
      key: key,
      itemId: item.id,
      title: item.displayTitle,
      seriesTitle: item.effectiveCategory == 'series' ? item.displayTitle : null,
      season: item.season,
      episode: item.episode,
      favorite: nextFav,
    );
    await refreshWatchHistory();
  }

  Future<void> setWatchedState(MediaItem item, {required bool completed}) async {
    final api = _client;
    if (api == null) return;
    await api.upsertWatchHistory(
      key: 'item:${item.id}',
      itemId: item.id,
      title: item.displayTitle,
      seriesTitle: item.effectiveCategory == 'series' ? item.displayTitle : null,
      season: item.season,
      episode: item.episode,
      position: completed ? 0 : 0,
      completed: completed,
    );
    await refreshWatchHistory();
  }

  Future<void> dismissContinueWatching(MediaItem item) async {
    final api = _client;
    if (api == null) return;
    final key = 'item:${item.id}';
    await api.upsertWatchHistory(
      key: key,
      itemId: item.id,
      title: item.displayTitle,
      dismissedContinue: true,
    );
    await refreshWatchHistory();
  }

  Future<void> queueOfflineProgress(MediaItem item, double position, double duration, bool completed) async {
    await offline.queueProgress(
      PendingProgressSync(
        itemId: item.id,
        title: item.displayTitle,
        position: position,
        duration: duration,
        completed: completed,
        season: item.season,
        episode: item.episode,
      ),
    );
  }

  Future<bool> handleIncomingLink(String rawLink) async {
    final api = _client;
    final trimmed = rawLink.trim();
    if (api == null || trimmed.isEmpty) return false;
    await api.addUrl(trimmed);
    unawaited(refreshState());
    return true;
  }

  void setAppForeground(bool foreground) {
    if (_inForeground == foreground) return;
    _inForeground = foreground;
    if (!foreground) {
      _stopPolling();
      return;
    }
    _consecutiveErrors = 0;
    if (_activeServer != null) {
      _scheduleNextPoll();
      unawaited(resolveBestEndpoint().then((_) => refreshState()));
      unawaited(refreshWatchHistory());
    }
  }

  Duration _computePollInterval() {
    if (_consecutiveErrors > 0) {
      final secs = (8 << (_consecutiveErrors - 1)).clamp(8, 60);
      return Duration(seconds: secs);
    }
    final torrents = _appState?.torrents;
    final hasUnfinished = torrents == null
        ? true
        : torrents.any((t) => !t.isCompleted && (t.started || t.active));
    final onDownloadsTab = _activeTabIndex == downloadsTabIndex;
    if (hasUnfinished) {
      return onDownloadsTab ? const Duration(seconds: 4) : const Duration(seconds: 15);
    }
    return onDownloadsTab ? const Duration(seconds: 30) : const Duration(seconds: 60);
  }

  void _stopPolling() {
    _pollTimer?.cancel();
    _pollTimer = null;
    _currentPollInterval = null;
  }

  void _scheduleNextPoll() {
    _pollTimer?.cancel();
    _pollTimer = null;
    if (!enablePolling || !_inForeground || _activeServer == null || _locked || _mediaPlaybackActive) {
      _currentPollInterval = null;
      return;
    }
    final delay = _computePollInterval();
    _currentPollInterval = delay;
    _pollTimer = Timer(delay, () {
      _pollTimer = null;
      if (!enablePolling || !_inForeground || _activeServer == null || _locked || _mediaPlaybackActive) {
        _currentPollInterval = null;
        return;
      }
      unawaited(refreshState());
    });
  }

  void _setActiveServerInternal(ServerProfile profile) {
    _stopPolling();
    _client?.close();
    _activeServer = profile;
    _knownIncompleteHashes.clear();
    _consecutiveErrors = 0;
    _client = _clientFactory(profile)..activeProfileId = _playerPrefs.activeProfileId;
    _scheduleNextPoll();
  }

  @override
  void dispose() {
    _stopPolling();
    _client?.close();
    audio.dispose();
    offline.dispose();
    chromeVersion.dispose();
    stateVersion.dispose();
    watchHistoryVersion.dispose();
    prefsVersion.dispose();
    super.dispose();
  }
}
