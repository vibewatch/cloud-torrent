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
  bool _inForeground = true;
  bool _locked = false;
  final Set<String> _knownIncompleteHashes = {};
  final Set<String> _notifiedCompletedHashes = {};

  bool get initialized => _initialized;
  bool get inForeground => _inForeground;
  bool get isPollingActive => _pollTimer != null;
  bool get isLocked => _locked;
  bool get isUsingLan => _client?.isUsingLan == true;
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
    notifyListeners();
  }

  Future<bool> unlockWithBiometrics(String reason) async {
    final ok = await NativePlatformBridge.instance.authenticateBiometric(reason);
    if (ok) {
      _locked = false;
      notifyListeners();
    }
    return ok;
  }

  void lockAppIfEnabled() {
    if (_playerPrefs.biometricLockEnabled && !_locked) {
      _locked = true;
      notifyListeners();
    }
  }

  Future<bool> resolveBestEndpoint() async {
    final api = _client;
    final srv = _activeServer;
    if (api == null || srv == null || !srv.hasLanUrl) {
      api?.setEffectiveBaseUrl(null);
      return false;
    }
    final lanOk = await api.probeHealthUrl(srv.lanUrl);
    api.setEffectiveBaseUrl(lanOk ? srv.lanUrl : null);
    notifyListeners();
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
    _watchHistory = const {};
    _connectionError = null;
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
        _pollTimer?.cancel();
        _client?.close();
        _client = null;
        _activeServer = null;
        _appState = null;
        _watchHistory = const {};
        await _store.saveActiveServerId(null);
        notifyListeners();
      }
    } else {
      notifyListeners();
    }
  }

  Future<void> setThemeMode(ThemeMode mode) async {
    _themeMode = mode;
    await _store.saveThemeMode(mode);
    notifyListeners();
  }

  Future<void> setLocaleCode(String? code) async {
    _locale = code != null && code.isNotEmpty ? Locale(code) : null;
    await _store.saveLocaleCode(code);
    notifyListeners();
  }

  Future<void> updatePlayerPrefs(PlayerPrefs prefs) async {
    _playerPrefs = prefs;
    await _store.savePlayerPrefs(prefs);
    notifyListeners();
  }

  Future<void> refreshState() async {
    final api = _client;
    if (api == null) return;
    try {
      final state = await api.getState();
      if (_client != api) return;
      for (final t in state.torrents) {
        if (!t.isCompleted) {
          _knownIncompleteHashes.add(t.infoHash);
        } else if (_knownIncompleteHashes.remove(t.infoHash) &&
            _notifiedCompletedHashes.add(t.infoHash)) {
          unawaited(
            NativePlatformBridge.instance.showNotification(
              title: 'Download Complete',
              body: t.name,
            ),
          );
        }
      }
      _appState = state;
      _connectionError = null;
      if (offline.pendingSyncCount > 0) {
        unawaited(offline.flushPendingProgress(api));
      }
      notifyListeners();
    } catch (e) {
      if (_client != api) return;
      _connectionError = e.toString();
      notifyListeners();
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
      _watchHistory = map;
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
      _pollTimer?.cancel();
      _pollTimer = null;
      return;
    }
    if (_activeServer != null) {
      _startPollingIfAllowed();
      unawaited(resolveBestEndpoint().then((_) => refreshState()));
      unawaited(refreshWatchHistory());
    }
  }

  void _startPollingIfAllowed() {
    _pollTimer?.cancel();
    _pollTimer = null;
    if (!enablePolling || !_inForeground || _activeServer == null) return;
    _pollTimer = Timer.periodic(const Duration(seconds: 4), (_) {
      unawaited(refreshState());
    });
  }

  void _setActiveServerInternal(ServerProfile profile) {
    _pollTimer?.cancel();
    _client?.close();
    _activeServer = profile;
    _knownIncompleteHashes.clear();
    _client = _clientFactory(profile)..activeProfileId = _playerPrefs.activeProfileId;
    _startPollingIfAllowed();
  }

  @override
  void dispose() {
    _pollTimer?.cancel();
    _client?.close();
    audio.dispose();
    offline.dispose();
    super.dispose();
  }
}
