import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:cached_network_image/cached_network_image.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';
import 'package:media_kit_video/media_kit_video.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:wakelock_plus/wakelock_plus.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/media.dart';
import '../../core/models/player_prefs.dart';
import '../../core/network/api_client.dart';
import '../../core/platform/native_bridge.dart';
import '../../core/utils/formatters.dart';
import 'player_sheets.dart';

class LocalSubtitleSource {
  const LocalSubtitleSource({required this.label, required this.filePath, this.language});

  final String label;
  final String filePath;
  final String? language;
}

class CinemaPlayerScreen extends StatefulWidget {
  const CinemaPlayerScreen({
    super.key,
    required this.controller,
    required this.item,
    this.playlist = const [],
    this.initialPositionSeconds,
    this.localFilePath,
    this.localSubtitles = const [],
    this.directStreamUrl,
  });

  final AppController controller;
  final MediaItem item;
  final List<MediaItem> playlist;
  final double? initialPositionSeconds;
  final String? localFilePath;
  final List<LocalSubtitleSource> localSubtitles;
  final String? directStreamUrl;

  @override
  State<CinemaPlayerScreen> createState() => _CinemaPlayerScreenState();
}

class _CinemaPlayerScreenState extends State<CinemaPlayerScreen> {
  late final Player _player;
  late final VideoController _videoController;
  late MediaItem _currentItem;

  MediaInfo? _mediaInfo;
  bool _showOverlay = true;
  bool _screenLocked = false;
  bool _fillScreen = false;
  bool _isLongPress2x = false;
  double _baseSpeed = 1.0;
  double _brightness = 1.0;
  double _volumePercent = 100.0;
  double _audioBoostPercent = 100.0;
  double _audioDelaySec = 0.0;
  double _subDelaySec = 0.0;
  int _activeMaxHeight = 0; // 0 = Original Direct Play
  double _hlsStartOffset = 0.0;
  String? _activeJobId;
  bool _preparingHls = false;
  double? _dragSeekSeconds;
  double? _horizontalStartSec;
  double _horizontalAccumDx = 0;
  bool _upNextDismissed = false;
  List<PlayerBookmark> _bookmarks = const [];
  String? _hudNotice;
  Timer? _overlayTimer;
  Timer? _syncTimer;
  Timer? _hudTimer;
  bool _appliedInitialSeek = false;
  bool _restoredSavedAudio = false;
  int? _preferredAudioIndex;
  String? _preferredSubtitleKey;
  double? _pendingResumeSeconds;
  String _activeSubtitleLabel = '';
  bool _pipSupported = false;
  bool _inPip = false;
  bool _hasNativeBrightness = false;
  String? _playbackError;
  StreamSubscription<bool>? _pipSub;
  StreamSubscription<String>? _mediaCmdSub;
  Timer? _sleepTimer;
  bool _sleepAtEndOfVideo = false;
  DateTime? _sleepDeadline;
  String _secondarySubId = 'no';
  bool _warnedCellular = false;
  List<({double start, double end, String url, int x, int y, int w, int h})> _trickplayCues = const [];

  final List<StreamSubscription<dynamic>> _subs = [];
  bool _playing = false;
  bool _wakelockHeld = false;
  bool _buffering = true;
  Duration _position = Duration.zero;
  Duration _duration = Duration.zero;
  int _lastRenderedSec = -1;
  bool _lastIntroVisible = false;
  bool _lastUpNextVisible = false;
  double _lastSyncedSec = -100;
  Tracks _tracks = const Tracks();
  Track _activeTrack = const Track();

  bool get _isOffline => widget.localFilePath != null && widget.localFilePath!.isNotEmpty;
  CloudTorrentApiClient? get _api => widget.controller.client;
  PlayerPrefs get _prefs => widget.controller.playerPrefs;

  int get _currentIndex => widget.playlist.indexWhere((e) => e.id == _currentItem.id);
  MediaItem? get _nextEpisode {
    if (_isOffline) return null;
    final idx = _currentIndex;
    if (idx < 0 || idx + 1 >= widget.playlist.length) return null;
    return widget.playlist[idx + 1];
  }

  double get _contentDurationSec {
    final probed = _mediaInfo?.duration ?? 0;
    final native = _duration.inMilliseconds / 1000.0;
    if (_activeMaxHeight > 0 && probed > 0) return probed > native ? probed : native;
    return native > 0 ? native : probed;
  }

  double get _contentPositionSec {
    if (_dragSeekSeconds != null) return _dragSeekSeconds!;
    final raw = _position.inMilliseconds / 1000.0;
    return (_activeMaxHeight > 0 ? _hlsStartOffset : 0.0) + raw;
  }

  MediaChapter? get _activeIntroChapter {
    final chapters = _mediaInfo?.chapters ?? const [];
    final sec = _contentPositionSec;
    for (final ch in chapters) {
      final isIntro = ch.kind == 'intro' ||
          ch.title.toLowerCase().contains('intro') ||
          ch.title.toLowerCase().contains('opening') ||
          ch.title.contains('片头');
      if (isIntro && sec >= ch.start && sec < ch.end - 1) {
        return ch;
      }
    }
    return null;
  }

  bool get _shouldShowUpNext {
    final next = _nextEpisode;
    if (next == null || _upNextDismissed || !_prefs.autoPlayNext) return false;
    final dur = _contentDurationSec;
    final pos = _contentPositionSec;
    return dur > 30 && (dur - pos) <= 15 && (dur - pos) > 0.5;
  }

  @override
  void initState() {
    super.initState();
    _currentItem = widget.item;
    _activeMaxHeight = _isOffline ? 0 : _prefs.defaultQuality;
    // Pause background /api/state radio polling while fullscreen playback is active.
    widget.controller.setMediaPlaybackActive(true);
    // 24 MiB buffer + explicit hardware acceleration minimizes RAM churn and CPU software decode.
    _player = Player(
      configuration: const PlayerConfiguration(bufferSize: 24 * 1024 * 1024),
    );
    _videoController = VideoController(
      _player,
      configuration: const VideoControllerConfiguration(enableHardwareAcceleration: true),
    );
    _enterImmersiveLandscape();
    _syncWakelock(true);
    unawaited(_initPip());
    _bindStreams();
    unawaited(_loadBookmarks(_currentItem.id));
    unawaited(_openItem(_currentItem, resumeSeconds: widget.initialPositionSeconds));
    // Sync every 30s only while actively playing and position moved >= 5s (cuts radio wakeups >70%).
    _syncTimer = Timer.periodic(const Duration(seconds: 30), (_) {
      if (_playing) unawaited(_syncProgress());
    });
    _resetOverlayTimer();
  }

  void _syncWakelock(bool shouldKeepAwake) {
    if (_wakelockHeld == shouldKeepAwake) return;
    _wakelockHeld = shouldKeepAwake;
    unawaited(shouldKeepAwake ? WakelockPlus.enable() : WakelockPlus.disable());
  }

  void _enterImmersiveLandscape() {
    unawaited(SystemChrome.setEnabledSystemUIMode(SystemUiMode.immersiveSticky));
    unawaited(
      SystemChrome.setPreferredOrientations(const [
        DeviceOrientation.landscapeLeft,
        DeviceOrientation.landscapeRight,
      ]),
    );
  }

  void _restoreOrientations() {
    unawaited(SystemChrome.setEnabledSystemUIMode(SystemUiMode.edgeToEdge));
    unawaited(
      SystemChrome.setPreferredOrientations(const [
        DeviceOrientation.portraitUp,
        DeviceOrientation.portraitDown,
        DeviceOrientation.landscapeLeft,
        DeviceOrientation.landscapeRight,
      ]),
    );
  }

  Future<void> _initPip() async {
    final bridge = NativePlatformBridge.instance;
    final supported = await bridge.isPipSupported();
    final sysBright = await bridge.getBrightness();
    final sysVol = await bridge.getVolume();
    if (!mounted) return;
    setState(() {
      _pipSupported = supported;
      _inPip = bridge.isInPip;
      if (sysBright != null) {
        _hasNativeBrightness = true;
        _brightness = sysBright.clamp(0.1, 1.0);
      }
      if (sysVol != null) _volumePercent = (sysVol * 100).clamp(0.0, 100.0);
    });
    _pipSub = bridge.pipModeStream.listen((active) {
      if (!mounted) return;
      setState(() {
        _inPip = active;
        if (active) _showOverlay = false;
      });
    });
    _mediaCmdSub = bridge.mediaCommandStream.listen((cmd) {
      if (!mounted) return;
      switch (cmd) {
        case 'play':
          unawaited(_player.play());
        case 'pause':
          unawaited(_player.pause());
        case 'next':
          final n = _nextEpisode;
          if (n != null) unawaited(_openItem(n, resumeSeconds: 0));
        case 'previous':
          if (_contentPositionSec > 5) {
            unawaited(_seekToContentSec(0));
          } else {
            final idx = widget.playlist.indexWhere((e) => e.id == _currentItem.id);
            if (idx > 0) unawaited(_openItem(widget.playlist[idx - 1], resumeSeconds: 0));
          }
        case 'stop':
          unawaited(_player.pause());
      }
    });
  }

  void _syncMediaSession() {
    unawaited(
      NativePlatformBridge.instance.updateMediaSession(
        active: true,
        title: _currentItem.displayTitle,
        artist: 'Cloud Torrent',
        playing: _playing,
        positionMs: (_contentPositionSec * 1000).round(),
        durationMs: (_contentDurationSec * 1000).round(),
      ),
    );
  }

  void _setSleepTimer({Duration? duration, bool atEnd = false}) {
    _sleepTimer?.cancel();
    _sleepTimer = null;
    _sleepDeadline = null;
    _sleepAtEndOfVideo = atEnd;
    if (duration != null && duration > Duration.zero) {
      _sleepDeadline = DateTime.now().add(duration);
      _sleepTimer = Timer(duration, () {
        if (!mounted) return;
        setState(() => _sleepDeadline = null);
        unawaited(_player.pause());
        _flashHud(AppStrings.of(context).sleepTimer);
      });
    }
    if (mounted) setState(() {});
  }

  Future<void> _openSleepTimerSheet() async {
    final s = AppStrings.of(context);
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      builder: (ctx) => SafeArea(
        child: Padding(
          padding: const EdgeInsets.all(16),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(s.sleepTimer, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
              const SizedBox(height: 12),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  ChoiceChip(
                    label: Text(s.sleepTimerOff),
                    selected: _sleepDeadline == null && !_sleepAtEndOfVideo,
                    onSelected: (_) {
                      _setSleepTimer();
                      Navigator.pop(ctx);
                    },
                  ),
                  for (final min in const [15, 30, 45, 60])
                    ChoiceChip(
                      label: Text('${min}m'),
                      selected: _sleepDeadline != null &&
                          (_sleepDeadline!.difference(DateTime.now()).inMinutes - min).abs() <= 1,
                      onSelected: (_) {
                        _setSleepTimer(duration: Duration(minutes: min));
                        _flashHud('${s.sleepTimer}: ${min}m');
                        Navigator.pop(ctx);
                      },
                    ),
                  ChoiceChip(
                    label: Text(s.endOfEpisode),
                    selected: _sleepAtEndOfVideo,
                    onSelected: (_) {
                      _setSleepTimer(atEnd: true);
                      _flashHud(s.pauseAtEndOfEpisode);
                      Navigator.pop(ctx);
                    },
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  Future<void> _openInExternalPlayer() async {
    final api = _api;
    final s = AppStrings.of(context);
    if (_isOffline && widget.localFilePath != null) {
      await NativePlatformBridge.instance.openExternalVideo(widget.localFilePath!, _currentItem.displayTitle);
      return;
    }
    if (widget.directStreamUrl != null) {
      await NativePlatformBridge.instance.openExternalVideo(widget.directStreamUrl!, _currentItem.displayTitle);
      return;
    }
    if (api == null) return;
    try {
      final resp = await api.createShareLink(_currentItem.id, ttlSeconds: 3600);
      final streamPath = resp['streamPath']?.toString() ?? '';
      if (streamPath.isEmpty) return;
      final fullUrl = api.resolveAssetUrl(streamPath);
      await _player.pause();
      final ok = await NativePlatformBridge.instance.openExternalVideo(fullUrl, _currentItem.displayTitle);
      if (!ok && mounted) _flashHud(s.externalPlayer);
    } catch (e) {
      if (mounted) _flashHud(e.toString());
    }
  }

  Future<void> _loadTrickplay(MediaItem item) async {
    final api = _api;
    if (api == null || _isOffline || widget.directStreamUrl != null) return;
    try {
      final raw = await api.downloadTrickplayVtt(item.id);
      if (!mounted || _currentItem.id != item.id) return;
      final cues = <({double start, double end, String url, int x, int y, int w, int h})>[];
      final lines = raw.replaceAll('\r\n', '\n').split('\n');
      double parseTs(String s) {
        final p = s.trim().split(':').map(double.tryParse).toList();
        if (p.any((e) => e == null)) return -1;
        return p.length == 3 ? p[0]! * 3600 + p[1]! * 60 + p[2]! : p.length == 2 ? p[0]! * 60 + p[1]! : -1;
      }
      final re = RegExp(r'^(.+)#xywh=(\d+),(\d+),(\d+),(\d+)$');
      for (var i = 0; i < lines.length - 1; i++) {
        final line = lines[i].trim();
        if (!line.contains('-->')) continue;
        final parts = line.split('-->');
        final start = parseTs(parts[0]);
        final end = parseTs(parts[1]);
        final m = re.firstMatch(lines[i + 1].trim());
        if (m != null && start >= 0 && end >= 0) {
          cues.add((
            start: start,
            end: end,
            url: api.resolveAssetUrl(m.group(1)!),
            x: int.parse(m.group(2)!),
            y: int.parse(m.group(3)!),
            w: int.parse(m.group(4)!),
            h: int.parse(m.group(5)!),
          ));
        }
      }
      setState(() => _trickplayCues = cues);
    } catch (_) {}
  }

  Future<void> _checkCellularWarning() async {
    if (_isOffline || _warnedCellular || _activeMaxHeight > 0) return;
    if (!_prefs.warnCellularOriginal) return;
    final net = await NativePlatformBridge.instance.getNetworkType();
    if (!mounted || net != 'cellular') return;
    _warnedCellular = true;
    final s = AppStrings.of(context);
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        duration: const Duration(seconds: 5),
        content: Text(s.cellularOriginalWarn),
        action: SnackBarAction(
          label: s.switch720p,
          onPressed: () => unawaited(_switchQuality(720)),
        ),
      ),
    );
  }

  void _syncAutoPip() {
    if (!_pipSupported) return;
    final video = _mediaInfo?.primaryVideo;
    unawaited(
      NativePlatformBridge.instance.setAutoPip(
        enabled: _playing && _playbackError == null,
        width: video?.width ?? 16,
        height: video?.height ?? 9,
      ),
    );
  }

  void _bindStreams() {
    _subs.add(
      _player.stream.playing.listen((v) {
        if (!mounted) return;
        final changed = _playing != v || (v && _playbackError != null);
        _playing = v;
        if (v) _playbackError = null;
        // Release wakelock on pause so paused video does not keep the display awake indefinitely.
        _syncWakelock(v);
        if (changed) setState(() {});
        _syncAutoPip();
        _syncMediaSession();
        if (!v) unawaited(_syncProgress(force: true));
      }),
    );
    _subs.add(
      _player.stream.error.listen((err) {
        if (!mounted || err.trim().isEmpty) return;
        _syncWakelock(false);
        setState(() {
          _playbackError = err.trim();
          _buffering = false;
          _preparingHls = false;
        });
        _syncAutoPip();
      }),
    );
    _subs.add(
      _player.stream.buffering.listen((v) {
        if (!mounted || _buffering == v) return;
        setState(() => _buffering = v);
      }),
    );
    _subs.add(
      _player.stream.position.listen((v) {
        if (!mounted) return;
        _position = v;
        // Avoid 15-30 Hz full-screen setState rebuilds while controls are hidden:
        // only repaint when overlay/seek bar is visible (at 1 Hz) or Skip-Intro/Up-Next toggles.
        final sec = v.inSeconds;
        final introVisible = _activeIntroChapter != null;
        final upNextVisible = _shouldShowUpNext;
        final overlayNeedsTick = (_showOverlay || _dragSeekSeconds != null) && sec != _lastRenderedSec;
        final promptChanged = introVisible != _lastIntroVisible || upNextVisible != _lastUpNextVisible;
        if (overlayNeedsTick || promptChanged) {
          _lastRenderedSec = sec;
          _lastIntroVisible = introVisible;
          _lastUpNextVisible = upNextVisible;
          setState(() {});
        }
      }),
    );
    _subs.add(
      _player.stream.duration.listen((v) {
        if (!mounted) return;
        if (_duration != v) {
          setState(() => _duration = v);
        }
        if (!_appliedInitialSeek && v.inSeconds > 0) {
          _appliedInitialSeek = true;
          final target = _pendingResumeSeconds;
          if (_activeMaxHeight == 0 && target != null && target > 5 && target < v.inSeconds - 10) {
            unawaited(_player.seek(Duration(milliseconds: (target * 1000).round())));
          }
        }
      }),
    );
    _subs.add(
      _player.stream.tracks.listen((t) {
        if (!mounted) return;
        setState(() => _tracks = t);
        if (!_restoredSavedAudio && _preferredAudioIndex != null) {
          final realAudios = t.audio.where((a) => a.id != 'auto' && a.id != 'no').toList();
          if (realAudios.isNotEmpty) {
            _restoredSavedAudio = true;
            final idx = _preferredAudioIndex!;
            if (idx >= 0 && idx < realAudios.length) {
              unawaited(_player.setAudioTrack(realAudios[idx]));
            }
          }
        }
        if (_activeSubtitleLabel.isEmpty && _preferredSubtitleKey != null && _preferredSubtitleKey!.isNotEmpty) {
          final want = _preferredSubtitleKey!.toLowerCase();
          for (final sub in t.subtitle.where((s) => s.id != 'auto' && s.id != 'no')) {
            final label = (sub.title ?? sub.language ?? sub.id).toLowerCase();
            if (label == want) {
              _activeSubtitleLabel = sub.title ?? sub.language ?? sub.id;
              unawaited(_player.setSubtitleTrack(sub));
              break;
            }
          }
        }
      }),
    );
    _subs.add(
      _player.stream.track.listen((t) {
        if (!mounted) return;
        setState(() => _activeTrack = t);
      }),
    );
    _subs.add(
      _player.stream.completed.listen((done) {
        if (!mounted || !done) return;
        unawaited(_syncProgress(forceCompleted: true));
        unawaited(
          widget.controller.offline.smartCleanupIfWatched(
            _currentItem.id,
            enabledFlag: _prefs.smartDeleteWatchedOffline,
          ),
        );
        if (_sleepAtEndOfVideo) {
          setState(() => _sleepAtEndOfVideo = false);
          return;
        }
        final next = _nextEpisode;
        if (next != null && _prefs.autoPlayNext) {
          unawaited(_openItem(next, resumeSeconds: 0));
        }
      }),
    );
  }

  Future<void> _setMpvProperty(String key, String value) async {
    try {
      final platform = _player.platform;
      if (platform is NativePlayer) {
        await platform.setProperty(key, value);
      }
    } catch (_) {}
  }

  Future<void> _releaseActiveJob() async {
    final jobId = _activeJobId;
    _activeJobId = null;
    if (jobId != null && _api != null) {
      await _api!.releaseMediaJob(jobId);
    }
  }

  Future<void> _openItem(MediaItem item, {double? resumeSeconds}) async {
    await _releaseActiveJob();
    setState(() {
      _currentItem = item;
      _mediaInfo = null;
      _appliedInitialSeek = false;
      _restoredSavedAudio = false;
      _position = Duration.zero;
      _duration = Duration.zero;
      _hlsStartOffset = 0;
      _subDelaySec = 0;
      _audioDelaySec = 0;
      _buffering = true;
      _preparingHls = false;
      _playbackError = null;
      _upNextDismissed = false;
      _activeSubtitleLabel = '';
    });
    unawaited(_setMpvProperty('sub-delay', '0'));
    unawaited(_setMpvProperty('audio-delay', '0'));
    unawaited(_loadBookmarks(item.id));

    final hist = widget.controller.historyForMediaItem(item.id);
    _pendingResumeSeconds = resumeSeconds ?? (hist != null && hist.isInProgress ? hist.position : null);
    _preferredAudioIndex = hist?.audioTrack;
    _preferredSubtitleKey = hist?.subtitleKey;

    if (_isOffline) {
      await _player.open(Media(widget.localFilePath!), play: true);
      if (widget.localSubtitles.isNotEmpty) {
        unawaited(_loadLocalSubtitle(widget.localSubtitles.first, silent: true));
      }
      return;
    }

    final api = _api;
    if (api == null) return;

    if (widget.directStreamUrl != null && widget.directStreamUrl!.isNotEmpty) {
      await _player.open(Media(widget.directStreamUrl!, httpHeaders: api.authHeaders), play: true);
      unawaited(_checkCellularWarning());
      return;
    }

    if (_activeMaxHeight > 0) {
      unawaited(_openTranscodedStream(item, _activeMaxHeight, _pendingResumeSeconds ?? 0));
    } else {
      final streamUrl = api.mediaContentUrl(item.id);
      await _player.open(Media(streamUrl, httpHeaders: api.authHeaders), play: true);
      unawaited(_checkCellularWarning());
    }
    unawaited(_loadTrickplay(item));

    try {
      final info = await api.getMediaInfo(item.id);
      if (!mounted || _currentItem.id != item.id) return;
      setState(() => _mediaInfo = info);
      if (info.sidecars.isNotEmpty) {
        final savedSub = _preferredSubtitleKey?.toLowerCase();
        final matchedSaved = savedSub != null && savedSub.isNotEmpty
            ? info.sidecars.where((sc) => sc.label.toLowerCase() == savedSub).firstOrNull
            : null;
        final preferred = matchedSaved ??
            info.sidecars.firstWhere(
              (sc) =>
                  (sc.language ?? '').toLowerCase().contains('zh') ||
                  sc.label.toLowerCase().contains('zh') ||
                  sc.label.contains('中'),
              orElse: () => info.sidecars.first,
            );
        unawaited(_loadSidecar(preferred, silent: true));
      }
    } catch (_) {}
  }

  Future<void> _openTranscodedStream(MediaItem item, int maxHeight, double startSec) async {
    final api = _api;
    if (api == null) return;
    await _releaseActiveJob();
    setState(() {
      _preparingHls = true;
      _buffering = true;
      _playbackError = null;
      _activeMaxHeight = maxHeight;
      _hlsStartOffset = startSec >= 2 ? startSec.floorToDouble() : 0;
    });
    try {
      var job = await api.prepareMedia(
        itemId: item.id,
        mode: 'transcode',
        maxHeight: maxHeight,
        start: _hlsStartOffset > 0 ? _hlsStartOffset : null,
      );
      if (!mounted || _currentItem.id != item.id) {
        await api.releaseMediaJob(job.id);
        return;
      }
      _activeJobId = job.id;
      var attempts = 0;
      while (job.status == 'starting' && attempts < 30 && mounted && _activeJobId == job.id) {
        await Future<void>.delayed(const Duration(milliseconds: 800));
        job = await api.getMediaJob(job.id);
        attempts++;
      }
      if (!mounted || _activeJobId != job.id) return;
      if (job.status == 'failed' || job.url.isEmpty) {
        _flashHud(job.error ?? AppStrings.of(context).transcodeFailed);
        setState(() {
          _preparingHls = false;
          _activeMaxHeight = 0;
          _hlsStartOffset = 0;
        });
        await _player.open(Media(api.mediaContentUrl(item.id), httpHeaders: api.authHeaders), play: true);
        return;
      }
      setState(() {
        _preparingHls = false;
        _hlsStartOffset = job.startOffset;
        _appliedInitialSeek = true;
      });
      await _player.open(
        Media(api.resolveAssetUrl(job.url), httpHeaders: api.authHeaders),
        play: true,
      );
      if (_hlsStartOffset > 0) {
        await _setMpvProperty('sub-delay', (_subDelaySec - _hlsStartOffset).toStringAsFixed(2));
      }
    } catch (e) {
      if (mounted) {
        setState(() => _preparingHls = false);
        _flashHud(e.toString());
      }
    }
  }

  Future<void> _switchQuality(int maxHeight) async {
    if (_isOffline || maxHeight == _activeMaxHeight) return;
    final originalLabel = AppStrings.of(context).originalQuality;
    final pos = _contentPositionSec;
    unawaited(widget.controller.updatePlayerPrefs(_prefs.copyWith(defaultQuality: maxHeight)));
    if (maxHeight == 0) {
      await _releaseActiveJob();
      if (!mounted) return;
      setState(() {
        _activeMaxHeight = 0;
        _hlsStartOffset = 0;
        _appliedInitialSeek = false;
        _pendingResumeSeconds = pos;
      });
      await _setMpvProperty('sub-delay', _subDelaySec.toStringAsFixed(2));
      final api = _api!;
      await _player.open(Media(api.mediaContentUrl(_currentItem.id), httpHeaders: api.authHeaders), play: true);
      if (mounted) _flashHud(originalLabel);
    } else {
      _flashHud('${maxHeight}p HLS');
      await _openTranscodedStream(_currentItem, maxHeight, pos);
    }
  }

  Future<void> _loadLocalSubtitle(LocalSubtitleSource source, {bool silent = false}) async {
    try {
      final text = await File(source.filePath).readAsString();
      await _player.setSubtitleTrack(
        SubtitleTrack.data(text, title: source.label, language: source.language),
      );
      if (!mounted) return;
      setState(() => _activeSubtitleLabel = source.label);
      if (!silent) _flashHud('${AppStrings.of(context).subtitleApplied}: ${source.label}');
    } catch (_) {}
  }

  // Authenticated sidecar fetch via API client so Basic Auth servers work reliably.
  Future<void> _loadSidecar(SidecarSubtitle sidecar, {bool silent = false}) async {
    final api = _api;
    if (api == null) return;
    try {
      final content = await api.downloadSidecarSubtitleVtt(_currentItem.id, sidecar.id);
      if (!mounted) return;
      await _player.setSubtitleTrack(
        SubtitleTrack.data(content, title: sidecar.label, language: sidecar.language),
      );
      if (!mounted) return;
      setState(() => _activeSubtitleLabel = sidecar.label);
      if (!silent) _flashHud('${AppStrings.of(context).subtitleApplied}: ${sidecar.label}');
    } catch (_) {}
  }

  Future<void> _loadBookmarks(String itemId) async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final raw = prefs.getString('cloud_torrent_bookmarks_$itemId');
      if (raw == null || raw.isEmpty) {
        if (mounted) setState(() => _bookmarks = const []);
        return;
      }
      final list = (jsonDecode(raw) as List)
          .whereType<Map<String, dynamic>>()
          .map(PlayerBookmark.fromJson)
          .toList();
      if (mounted) setState(() => _bookmarks = list);
    } catch (_) {}
  }

  Future<void> _saveBookmarks(String itemId, List<PlayerBookmark> items) async {
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setString(
        'cloud_torrent_bookmarks_$itemId',
        jsonEncode(items.map((e) => e.toJson()).toList()),
      );
    } catch (_) {}
  }

  Future<void> _syncProgress({bool forceCompleted = false, bool force = false}) async {
    final posSec = _contentPositionSec;
    final durSec = _contentDurationSec;
    if ((posSec < 2 && !forceCompleted) || durSec <= 0) return;
    if (!force && !forceCompleted && (posSec - _lastSyncedSec).abs() < 5.0) return;
    _lastSyncedSec = posSec;
    final completed = forceCompleted || (durSec > 30 && (posSec / durSec) >= 0.94);
    final api = _api;
    if (api == null) {
      await widget.controller.queueOfflineProgress(_currentItem, posSec, durSec, completed);
      return;
    }
    try {
      final realAudios = _tracks.audio.where((a) => a.id != 'auto' && a.id != 'no').toList();
      final activeAudioIdx = realAudios.indexWhere((a) => a.id == _activeTrack.audio.id);
      await api.upsertWatchHistory(
        key: 'item:${_currentItem.id}',
        itemId: _currentItem.id,
        title: _currentItem.displayTitle,
        seriesTitle: _currentItem.effectiveCategory == 'series' ? _currentItem.displayTitle : null,
        season: _currentItem.season,
        episode: _currentItem.episode,
        position: posSec,
        duration: durSec,
        completed: completed,
        audioTrack: activeAudioIdx >= 0 ? activeAudioIdx : null,
        subtitleKey: _activeSubtitleLabel.isNotEmpty ? _activeSubtitleLabel : null,
      );
    } catch (_) {
      await widget.controller.queueOfflineProgress(_currentItem, posSec, durSec, completed);
    }
  }

  void _resetOverlayTimer() {
    _overlayTimer?.cancel();
    if (_showOverlay) {
      _overlayTimer = Timer(const Duration(seconds: 4), () {
        if (mounted && _playing) setState(() => _showOverlay = false);
      });
    }
  }

  void _toggleOverlay() {
    setState(() => _showOverlay = !_showOverlay);
    _resetOverlayTimer();
  }

  void _flashHud(String text) {
    _hudTimer?.cancel();
    setState(() => _hudNotice = text);
    _hudTimer = Timer(const Duration(seconds: 2), () {
      if (mounted) setState(() => _hudNotice = null);
    });
  }

  Future<void> _seekToContentSec(double targetSec) async {
    final dur = _contentDurationSec;
    final clamped = dur > 0 ? targetSec.clamp(0.0, dur - 0.5) : targetSec.clamp(0.0, 1e9);
    if (_activeMaxHeight > 0) {
      final local = clamped - _hlsStartOffset;
      final localDur = _duration.inMilliseconds / 1000.0;
      if (local >= 0 && local <= localDur - 0.5) {
        await _player.seek(Duration(milliseconds: (local * 1000).round()));
      } else {
        await _openTranscodedStream(_currentItem, _activeMaxHeight, clamped);
      }
      return;
    }
    await _player.seek(Duration(milliseconds: (clamped * 1000).round()));
  }

  Future<void> _seekBy(int deltaSeconds) async {
    final target = _contentPositionSec + deltaSeconds;
    await _seekToContentSec(target);
    _flashHud(deltaSeconds > 0 ? '+${deltaSeconds}s' : '${deltaSeconds}s');
  }

  KeyEventResult _handleKeyEvent(FocusNode _, KeyEvent event) {
    if (event is! KeyDownEvent) return KeyEventResult.ignored;
    final key = event.logicalKey;
    if (key == LogicalKeyboardKey.space ||
        key == LogicalKeyboardKey.select ||
        key == LogicalKeyboardKey.mediaPlayPause) {
      unawaited(_player.playOrPause());
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.arrowRight) {
      unawaited(_seekBy(10));
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.arrowLeft) {
      unawaited(_seekBy(-10));
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.arrowUp) {
      _volumePercent = (_volumePercent + 10).clamp(0, 100);
      unawaited(_player.setVolume(_volumePercent * (_audioBoostPercent / 100)));
      _flashHud('${AppStrings.of(context).volume} ${_volumePercent.round()}%');
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.arrowDown) {
      _volumePercent = (_volumePercent - 10).clamp(0, 100);
      unawaited(_player.setVolume(_volumePercent * (_audioBoostPercent / 100)));
      _flashHud('${AppStrings.of(context).volume} ${_volumePercent.round()}%');
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.keyM) {
      _volumePercent = _volumePercent > 0 ? 0 : 100;
      unawaited(_player.setVolume(_volumePercent * (_audioBoostPercent / 100)));
      _flashHud('${AppStrings.of(context).volume} ${_volumePercent.round()}%');
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.keyC) {
      unawaited(_openSubtitleSheet());
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.keyA) {
      unawaited(_openAudioSheet());
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.escape) {
      Navigator.of(context).pop();
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  Future<void> _openAudioSheet() async {
    final s = AppStrings.of(context);
    final tracks = _tracks.audio.where((t) => t.id != 'auto' && t.id != 'no').toList();
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      isScrollControlled: true,
      builder: (_) => PlayerAudioSheet(
        strings: s,
        tracks: tracks,
        activeTrackId: _activeTrack.audio.id,
        audioBoostPercent: _audioBoostPercent,
        audioDelaySec: _audioDelaySec,
        onSelectTrack: (track) => unawaited(_player.setAudioTrack(track)),
        onChangeBoost: (pct) {
          _audioBoostPercent = pct;
          unawaited(_player.setVolume(_volumePercent * (_audioBoostPercent / 100)));
        },
        onChangeDelay: (sec) {
          _audioDelaySec = sec;
          unawaited(_setMpvProperty('audio-delay', sec.toStringAsFixed(2)));
        },
      ),
    );
  }

  Future<void> _openSubtitleSheet() async {
    final s = AppStrings.of(context);
    final embedded = _tracks.subtitle.where((t) => t.id != 'auto' && t.id != 'no').toList();
    final sidecars = _mediaInfo?.sidecars ?? const <SidecarSubtitle>[];

    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      isScrollControlled: true,
      builder: (ctx) => SafeArea(
        child: DraggableScrollableSheet(
          initialChildSize: 0.72,
          minChildSize: 0.45,
          maxChildSize: 0.94,
          expand: false,
          builder: (_, scrollCtrl) => ListView(
            controller: scrollCtrl,
            padding: const EdgeInsets.all(16),
            children: [
              Row(
                children: [
                  Expanded(
                    child: Text(s.subtitles, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
                  ),
                  if (!_isOffline && _api != null)
                    FilledButton.tonalIcon(
                      onPressed: () {
                        Navigator.pop(ctx);
                        unawaited(_openOnlineSubtitlesSheet());
                      },
                      icon: const Icon(Icons.cloud_download_outlined, size: 18),
                      label: Text(s.onlineSubtitles),
                    ),
                ],
              ),
              const SizedBox(height: 8),
              ListTile(
                dense: true,
                leading: Icon(
                  _activeTrack.subtitle.id == 'no' ? Icons.check_circle_rounded : Icons.subtitles_off_outlined,
                  color: _activeTrack.subtitle.id == 'no' ? CinemaColors.accent : Colors.white70,
                ),
                title: Text(s.subtitleOff),
                onTap: () {
                  unawaited(_player.setSubtitleTrack(SubtitleTrack.no()));
                  setState(() => _activeSubtitleLabel = '');
                  Navigator.pop(ctx);
                },
              ),
              for (final local in widget.localSubtitles)
                ListTile(
                  dense: true,
                  leading: Icon(
                    _activeSubtitleLabel == local.label ? Icons.check_circle_rounded : Icons.closed_caption_rounded,
                    color: _activeSubtitleLabel == local.label ? CinemaColors.accent : Colors.white70,
                  ),
                  title: Text(local.label),
                  onTap: () {
                    Navigator.pop(ctx);
                    unawaited(_loadLocalSubtitle(local));
                  },
                ),
              for (final sc in sidecars)
                ListTile(
                  dense: true,
                  leading: Icon(
                    _activeSubtitleLabel == sc.label ? Icons.check_circle_rounded : Icons.closed_caption_rounded,
                    color: _activeSubtitleLabel == sc.label ? CinemaColors.accent : Colors.white70,
                  ),
                  title: Text(sc.label),
                  subtitle: Text([if (sc.language != null) sc.language!, if (sc.format != null) sc.format!.toUpperCase()].join(' · ')),
                  onTap: () {
                    Navigator.pop(ctx);
                    unawaited(_loadSidecar(sc));
                  },
                ),
              for (final sub in embedded)
                ListTile(
                  dense: true,
                  leading: Icon(
                    _activeTrack.subtitle.id == sub.id ? Icons.check_circle_rounded : Icons.subtitles_rounded,
                    color: _activeTrack.subtitle.id == sub.id ? CinemaColors.accent : Colors.white70,
                  ),
                  title: Text(
                    [
                      if (sub.title != null && sub.title!.isNotEmpty) sub.title!,
                      if (sub.language != null && sub.language!.isNotEmpty) sub.language!.toUpperCase(),
                      if (sub.codec != null && sub.codec!.isNotEmpty) sub.codec!.toUpperCase(),
                    ].join(' · ').ifEmpty('Subtitle #${sub.id}'),
                  ),
                  onTap: () {
                    unawaited(_player.setSubtitleTrack(sub));
                    setState(() => _activeSubtitleLabel = sub.title ?? sub.language ?? sub.id);
                    Navigator.pop(ctx);
                  },
                ),
              PlayerSubtitleStylePanel(
                strings: s,
                prefs: _prefs,
                subDelaySec: _subDelaySec,
                onUpdatePrefs: (next) {
                  unawaited(widget.controller.updatePlayerPrefs(next));
                  if (mounted) setState(() {});
                },
                onChangeDelay: (sec) {
                  _subDelaySec = sec;
                  final effective = sec - (_activeMaxHeight > 0 ? _hlsStartOffset : 0);
                  unawaited(_setMpvProperty('sub-delay', effective.toStringAsFixed(2)));
                },
              ),
              if (embedded.length >= 2) ...[
                const Divider(),
                Padding(
                  padding: const EdgeInsets.fromLTRB(16, 8, 16, 4),
                  child: Text(s.dualSubtitle, style: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w700)),
                ),
                Padding(
                  padding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
                  child: Wrap(
                    spacing: 8,
                    runSpacing: 6,
                    children: [
                      ChoiceChip(
                        label: Text(s.subtitleOff),
                        selected: _secondarySubId == 'no',
                        onSelected: (_) {
                          setState(() => _secondarySubId = 'no');
                          unawaited(_setMpvProperty('secondary-sid', 'no'));
                          Navigator.pop(ctx);
                        },
                      ),
                      for (final sub in embedded)
                        ChoiceChip(
                          label: Text(sub.title ?? sub.language ?? sub.id),
                          selected: _secondarySubId == sub.id,
                          onSelected: (_) {
                            setState(() => _secondarySubId = sub.id);
                            unawaited(_setMpvProperty('secondary-sid', sub.id));
                            Navigator.pop(ctx);
                          },
                        ),
                    ],
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }

  Future<void> _openOnlineSubtitlesSheet() async {
    final api = _api;
    if (api == null) return;
    final s = AppStrings.of(context);
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      isScrollControlled: true,
      builder: (_) => OnlineSubtitlesSheet(
        api: api,
        itemId: _currentItem.id,
        strings: s,
        onApply: (sub, vttContent) async {
          await _player.setSubtitleTrack(
            SubtitleTrack.data(vttContent, title: sub.name, language: sub.langCode),
          );
          if (!mounted) return;
          setState(() => _activeSubtitleLabel = sub.name);
          _flashHud('${s.subtitleApplied}: ${sub.language}');
        },
        onSaved: () {
          if (mounted) _flashHud(s.subtitleSaved);
        },
      ),
    );
  }

  Future<void> _openQualitySheet() async {
    if (_isOffline) return;
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      builder: (_) => PlayerQualitySheet(
        strings: AppStrings.of(context),
        activeMaxHeight: _activeMaxHeight,
        onSelectQuality: (h) => unawaited(_switchQuality(h)),
      ),
    );
  }

  Future<void> _openSpeedSheet() async {
    final s = AppStrings.of(context);
    const speeds = [0.5, 0.75, 1.0, 1.25, 1.5, 1.75, 2.0];
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      builder: (ctx) => SafeArea(
        child: Padding(
          padding: const EdgeInsets.all(16),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(s.playbackSpeed, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
              const SizedBox(height: 12),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  for (final sp in speeds)
                    ChoiceChip(
                      label: Text('${sp}x'),
                      selected: (_baseSpeed - sp).abs() < 0.01,
                      onSelected: (_) {
                        setState(() => _baseSpeed = sp);
                        unawaited(_player.setRate(sp));
                        Navigator.pop(ctx);
                      },
                    ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  Future<void> _openChaptersBookmarksSheet() async {
    final s = AppStrings.of(context);
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      isScrollControlled: true,
      builder: (_) => PlayerChaptersBookmarksSheet(
        strings: s,
        chapters: _mediaInfo?.chapters ?? const [],
        bookmarks: _bookmarks,
        currentPositionSec: _contentPositionSec,
        onJump: (sec) => unawaited(_seekToContentSec(sec)),
        onAddBookmark: (bm) async {
          final updated = [..._bookmarks, bm]..sort((a, b) => a.seconds.compareTo(b.seconds));
          setState(() => _bookmarks = updated);
          await _saveBookmarks(_currentItem.id, updated);
        },
        onDeleteBookmark: (index) async {
          final updated = List<PlayerBookmark>.of(_bookmarks)..removeAt(index);
          setState(() => _bookmarks = updated);
          await _saveBookmarks(_currentItem.id, updated);
        },
      ),
    );
  }

  SubtitleViewConfiguration _buildSubtitleConfig() {
    final bgColor = switch (_prefs.subtitleBg) {
      'dim' => const Color(0x8A000000),
      'solid' => const Color(0xE0000000),
      _ => Colors.transparent,
    };
    return SubtitleViewConfiguration(
      style: TextStyle(
        fontSize: _prefs.subtitleFontPx,
        height: 1.35,
        color: Colors.white,
        backgroundColor: bgColor,
        fontWeight: FontWeight.w600,
        shadows: const [
          Shadow(blurRadius: 6, color: Colors.black, offset: Offset(0, 1.5)),
          Shadow(blurRadius: 12, color: Colors.black87),
        ],
      ),
      padding: EdgeInsets.fromLTRB(24, 0, 24, _prefs.subtitleLift),
    );
  }

  @override
  void dispose() {
    _overlayTimer?.cancel();
    _syncTimer?.cancel();
    _hudTimer?.cancel();
    _sleepTimer?.cancel();
    unawaited(_pipSub?.cancel());
    unawaited(_mediaCmdSub?.cancel());
    unawaited(NativePlatformBridge.instance.updateMediaSession(active: false));
    if (_pipSupported) {
      unawaited(NativePlatformBridge.instance.setAutoPip(enabled: false));
    }
    for (final sub in _subs) {
      unawaited(sub.cancel());
    }
    _syncWakelock(false);
    widget.controller.setMediaPlaybackActive(false);
    unawaited(_syncProgress(force: true).then((_) => widget.controller.refreshWatchHistory()));
    unawaited(_releaseActiveJob());
    unawaited(WakelockPlus.disable());
    _restoreOrientations();
    unawaited(_player.dispose());
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final durSec = _contentDurationSec;
    final posSec = _contentPositionSec;
    final intro = _activeIntroChapter;
    final nextEp = _nextEpisode;
    final epCode = formatEpisodeCode(_currentItem.season, _currentItem.episode);
    final chapters = _mediaInfo?.chapters ?? const <MediaChapter>[];

    return Focus(
      autofocus: true,
      onKeyEvent: _handleKeyEvent,
      child: Scaffold(
        backgroundColor: Colors.black,
        body: Stack(
          fit: StackFit.expand,
          children: [
            Center(
              child: Video(
                controller: _videoController,
                fit: _fillScreen ? BoxFit.cover : BoxFit.contain,
                controls: NoVideoControls,
                subtitleViewConfiguration: _buildSubtitleConfig(),
              ),
            ),

            // Software brightness veil fallback only when native OS brightness is unavailable
            if (!_hasNativeBrightness && _brightness < 0.99)
              IgnorePointer(
                child: Container(
                  color: Colors.black.withValues(alpha: (1.0 - _brightness).clamp(0.0, 0.78)),
                ),
              ),

            // Cinema gesture layer: tap overlay, double-tap ±10s, long-press 2x,
            // left vertical = brightness, right vertical = volume, horizontal = seek.
            if (!_screenLocked && !_inPip)
              Positioned.fill(
                child: LayoutBuilder(
                  builder: (ctx, constraints) {
                    final halfW = constraints.maxWidth / 2;
                    return GestureDetector(
                      behavior: HitTestBehavior.translucent,
                      onTap: _toggleOverlay,
                      onDoubleTapDown: (d) {
                        unawaited(_seekBy(d.localPosition.dx < halfW ? -10 : 10));
                      },
                      onLongPressStart: (_) {
                        setState(() => _isLongPress2x = true);
                        unawaited(_player.setRate(2.0));
                      },
                      onLongPressEnd: (_) {
                        setState(() => _isLongPress2x = false);
                        unawaited(_player.setRate(_baseSpeed));
                      },
                      onVerticalDragUpdate: (details) {
                        final delta = -details.delta.dy / (constraints.maxHeight * 0.65);
                        if (details.localPosition.dx < halfW) {
                          setState(() => _brightness = (_brightness + delta).clamp(0.10, 1.0));
                          unawaited(NativePlatformBridge.instance.setBrightness(_brightness));
                          _flashHud('${s.brightness} ${(_brightness * 100).round()}%');
                        } else {
                          _volumePercent = (_volumePercent + delta * 100).clamp(0.0, 100.0);
                          unawaited(NativePlatformBridge.instance.setVolume(_volumePercent / 100.0));
                          unawaited(_player.setVolume(_volumePercent * (_audioBoostPercent / 100)));
                          _flashHud('${s.volume} ${_volumePercent.round()}%');
                        }
                      },
                      onHorizontalDragStart: (_) {
                        _horizontalStartSec = _contentPositionSec;
                        _horizontalAccumDx = 0;
                      },
                      onHorizontalDragUpdate: (details) {
                        if (_horizontalStartSec == null || durSec <= 0) return;
                        _horizontalAccumDx += details.delta.dx;
                        final deltaSec = (_horizontalAccumDx / constraints.maxWidth) * (durSec > 1800 ? 300 : durSec * 0.4);
                        final target = (_horizontalStartSec! + deltaSec).clamp(0.0, durSec);
                        setState(() => _dragSeekSeconds = target);
                        final diff = (target - _horizontalStartSec!).round();
                        _flashHud('${formatDuration(target)} (${diff >= 0 ? '+' : ''}${diff}s)');
                      },
                      onHorizontalDragEnd: (_) {
                        final target = _dragSeekSeconds;
                        _horizontalStartSec = null;
                        _horizontalAccumDx = 0;
                        setState(() => _dragSeekSeconds = null);
                        if (target != null) unawaited(_seekToContentSec(target));
                      },
                    );
                  },
                ),
              ),

            if (_screenLocked)
              Positioned.fill(
                child: GestureDetector(
                  behavior: HitTestBehavior.opaque,
                  onTap: () => _flashHud(s.screenLocked),
                  child: SafeArea(
                    child: Align(
                      alignment: Alignment.centerLeft,
                      child: Padding(
                        padding: const EdgeInsets.only(left: 16),
                        child: IconButton.filled(
                          style: IconButton.styleFrom(backgroundColor: Colors.black54),
                          onPressed: () {
                            setState(() {
                              _screenLocked = false;
                              _showOverlay = true;
                            });
                            _flashHud(s.screenUnlocked);
                            _resetOverlayTimer();
                          },
                          icon: const Icon(Icons.lock_open_rounded, color: Colors.white),
                        ),
                      ),
                    ),
                  ),
                ),
              ),

            if ((_buffering || _preparingHls) && _playbackError == null)
              Center(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    const CircularProgressIndicator(color: CinemaColors.accent),
                    if (_preparingHls) ...[
                      const SizedBox(height: 10),
                      Container(
                        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 5),
                        decoration: BoxDecoration(color: Colors.black54, borderRadius: BorderRadius.circular(14)),
                        child: Text(s.preparingStream, style: const TextStyle(color: Colors.white, fontSize: 12.5)),
                      ),
                    ],
                  ],
                ),
              ),

            if (_playbackError != null && !_inPip)
              Center(
                child: ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 420),
                  child: Card(
                    color: CinemaColors.darkSurface.withValues(alpha: 0.94),
                    child: Padding(
                      padding: const EdgeInsets.all(18),
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          const Icon(Icons.error_outline_rounded, color: CinemaColors.accent, size: 34),
                          const SizedBox(height: 8),
                          Text(s.playbackErrorTitle, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 15)),
                          const SizedBox(height: 6),
                          Text(
                            _playbackError!,
                            maxLines: 3,
                            overflow: TextOverflow.ellipsis,
                            textAlign: TextAlign.center,
                            style: const TextStyle(color: Colors.white70, fontSize: 12.5),
                          ),
                          const SizedBox(height: 14),
                          Wrap(
                            spacing: 10,
                            runSpacing: 8,
                            alignment: WrapAlignment.center,
                            children: [
                              FilledButton.icon(
                                onPressed: () => unawaited(_openItem(_currentItem, resumeSeconds: _contentPositionSec)),
                                icon: const Icon(Icons.refresh_rounded, size: 18),
                                label: Text(s.retry),
                              ),
                              if (!_isOffline && _activeMaxHeight == 0)
                                OutlinedButton.icon(
                                  onPressed: () => unawaited(_switchQuality(1080)),
                                  icon: const Icon(Icons.high_quality_outlined, size: 18),
                                  label: Text(s.tryTranscodeFallback),
                                ),
                            ],
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),

            if (_isLongPress2x || _hudNotice != null)
              Positioned(
                top: 24,
                left: 0,
                right: 0,
                child: Center(
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 7),
                    decoration: BoxDecoration(
                      color: Colors.black.withValues(alpha: 0.76),
                      borderRadius: BorderRadius.circular(20),
                    ),
                    child: Text(
                      _isLongPress2x ? '2.0x ⏩' : _hudNotice!,
                      style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w600, fontSize: 13),
                    ),
                  ),
                ),
              ),

            if (!_screenLocked && !_inPip && _dragSeekSeconds != null && _trickplayCues.isNotEmpty)
              Positioned(
                bottom: 112,
                left: 0,
                right: 0,
                child: Center(
                  child: Builder(
                    builder: (_) {
                      final target = _dragSeekSeconds!;
                      final cue = _trickplayCues.firstWhere(
                        (c) => target >= c.start && target < c.end,
                        orElse: () => _trickplayCues.last,
                      );
                      return Container(
                        padding: const EdgeInsets.all(4),
                        decoration: BoxDecoration(
                          color: Colors.black87,
                          borderRadius: BorderRadius.circular(8),
                          border: Border.all(color: Colors.white24),
                        ),
                        child: Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            ClipRRect(
                              borderRadius: BorderRadius.circular(5),
                              child: SizedBox(
                                width: cue.w.toDouble(),
                                height: cue.h.toDouble(),
                                child: Stack(
                                  children: [
                                    Positioned(
                                      left: -cue.x.toDouble(),
                                      top: -cue.y.toDouble(),
                                      child: Image(
                                        image: CachedNetworkImageProvider(
                                          cue.url,
                                          headers: _api?.authHeaders,
                                        ),
                                        gaplessPlayback: true,
                                        filterQuality: FilterQuality.low,
                                        fit: BoxFit.none,
                                        errorBuilder: (_, _, _) => const SizedBox.shrink(),
                                      ),
                                    ),
                                  ],
                                ),
                              ),
                            ),
                            const SizedBox(height: 3),
                            Text(
                              formatDuration(target),
                              style: const TextStyle(color: Colors.white, fontSize: 11.5, fontWeight: FontWeight.w600),
                            ),
                          ],
                        ),
                      );
                    },
                  ),
                ),
              ),

            if (!_screenLocked && !_inPip &&
                (intro != null ||
                    (_currentItem.effectiveCategory == 'series' &&
                        _contentPositionSec >= 5 &&
                        _contentPositionSec <= 180)))
              Positioned(
                right: 24,
                bottom: _showOverlay ? 108 : 28,
                child: FilledButton.icon(
                  onPressed: () => unawaited(
                    _seekToContentSec(intro?.end ?? (_contentPositionSec + _prefs.skipIntroSeconds)),
                  ),
                  icon: const Icon(Icons.skip_next_rounded),
                  label: Text(
                    intro != null ? s.skipIntro : '${s.skipIntro} +${_prefs.skipIntroSeconds}s',
                  ),
                ),
              ),

            if (!_screenLocked && _shouldShowUpNext && nextEp != null)
              Positioned(
                right: 20,
                bottom: _showOverlay ? 108 : 24,
                child: Card(
                  color: CinemaColors.darkSurface.withValues(alpha: 0.94),
                  child: Padding(
                    padding: const EdgeInsets.all(12),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Text(
                              '${s.upNextIn} ${(_contentDurationSec - _contentPositionSec).ceil().clamp(1, 15)}s',
                              style: const TextStyle(fontSize: 11.5, color: Colors.white70),
                            ),
                            Text(
                              formatEpisodeCode(nextEp.season, nextEp.episode).ifEmpty(nextEp.displayTitle),
                              style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 13.5),
                            ),
                          ],
                        ),
                        const SizedBox(width: 12),
                        FilledButton(
                          onPressed: () {
                            unawaited(_syncProgress());
                            unawaited(_openItem(nextEp, resumeSeconds: 0));
                          },
                          child: Text(s.nextEpisode),
                        ),
                        IconButton(
                          onPressed: () => setState(() => _upNextDismissed = true),
                          icon: const Icon(Icons.close_rounded, size: 18),
                        ),
                      ],
                    ),
                  ),
                ),
              ),

            // Cinema Controls Overlay
            if (!_screenLocked && !_inPip)
              IgnorePointer(
                ignoring: !_showOverlay,
                child: AnimatedOpacity(
                  opacity: _showOverlay ? 1.0 : 0.0,
                  duration: const Duration(milliseconds: 200),
                  child: Container(
                    decoration: const BoxDecoration(
                      gradient: LinearGradient(
                        begin: Alignment.topCenter,
                        end: Alignment.bottomCenter,
                        colors: [
                          Color(0xB8000000),
                          Color(0x00000000),
                          Color(0x00000000),
                          Color(0xCC000000),
                        ],
                        stops: [0.0, 0.25, 0.68, 1.0],
                      ),
                    ),
                    child: SafeArea(
                      child: Column(
                        children: [
                          // Top Bar
                          Padding(
                            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                            child: Row(
                              children: [
                                IconButton(
                                  onPressed: () => Navigator.of(context).pop(),
                                  icon: const Icon(Icons.arrow_back_ios_new_rounded, color: Colors.white),
                                ),
                                const SizedBox(width: 4),
                                Expanded(
                                  child: Column(
                                    crossAxisAlignment: CrossAxisAlignment.start,
                                    children: [
                                      Text(
                                        epCode.isNotEmpty
                                            ? '${_currentItem.displayTitle} · $epCode'
                                            : _currentItem.displayTitle,
                                        maxLines: 1,
                                        overflow: TextOverflow.ellipsis,
                                        style: const TextStyle(
                                          color: Colors.white,
                                          fontWeight: FontWeight.w700,
                                          fontSize: 15,
                                        ),
                                      ),
                                      Text(
                                        _isOffline
                                            ? s.offlineMode
                                            : (_activeMaxHeight > 0 ? '${_activeMaxHeight}p HLS' : s.originalQuality),
                                        style: const TextStyle(color: Colors.white70, fontSize: 11.5),
                                      ),
                                    ],
                                  ),
                                ),
                                IconButton(
                                  tooltip: s.sleepTimer,
                                  onPressed: _openSleepTimerSheet,
                                  icon: Icon(
                                    Icons.bedtime_outlined,
                                    color: (_sleepDeadline != null || _sleepAtEndOfVideo)
                                        ? CinemaColors.accent
                                        : Colors.white,
                                  ),
                                ),
                                IconButton(
                                  tooltip: s.externalPlayer,
                                  onPressed: _openInExternalPlayer,
                                  icon: const Icon(Icons.open_in_new_rounded, color: Colors.white),
                                ),
                                IconButton(
                                  tooltip: s.chapters,
                                  onPressed: _openChaptersBookmarksSheet,
                                  icon: const Icon(Icons.bookmarks_outlined, color: Colors.white),
                                ),
                                if (_pipSupported)
                                  IconButton(
                                    tooltip: s.pictureInPicture,
                                    onPressed: () {
                                      final video = _mediaInfo?.primaryVideo;
                                      unawaited(
                                        NativePlatformBridge.instance.enterPip(
                                          width: video?.width ?? 16,
                                          height: video?.height ?? 9,
                                        ),
                                      );
                                    },
                                    icon: const Icon(Icons.picture_in_picture_alt_rounded, color: Colors.white),
                                  ),
                                IconButton(
                                  tooltip: s.screenLocked,
                                  onPressed: () {
                                    setState(() {
                                      _screenLocked = true;
                                      _showOverlay = false;
                                    });
                                    _flashHud(s.screenLocked);
                                  },
                                  icon: const Icon(Icons.lock_outline_rounded, color: Colors.white),
                                ),
                                IconButton(
                                  tooltip: s.aspectRatio,
                                  onPressed: () {
                                    setState(() => _fillScreen = !_fillScreen);
                                    _flashHud(_fillScreen ? s.fillScreen : s.fitScreen);
                                  },
                                  icon: Icon(
                                    _fillScreen ? Icons.fit_screen_rounded : Icons.crop_free_rounded,
                                    color: Colors.white,
                                  ),
                                ),
                              ],
                            ),
                          ),

                          const Spacer(),

                          // Center Transport Controls
                          Row(
                            mainAxisAlignment: MainAxisAlignment.center,
                            children: [
                              IconButton(
                                iconSize: 36,
                                color: Colors.white,
                                onPressed: () => _seekBy(-10),
                                icon: const Icon(Icons.replay_10_rounded),
                              ),
                              const SizedBox(width: 28),
                              Container(
                                decoration: BoxDecoration(
                                  color: CinemaColors.accent.withValues(alpha: 0.92),
                                  shape: BoxShape.circle,
                                ),
                                child: IconButton(
                                  iconSize: 42,
                                  color: Colors.white,
                                  onPressed: () {
                                    unawaited(_player.playOrPause());
                                    _resetOverlayTimer();
                                  },
                                  icon: Icon(_playing ? Icons.pause_rounded : Icons.play_arrow_rounded),
                                ),
                              ),
                              const SizedBox(width: 28),
                              IconButton(
                                iconSize: 36,
                                color: Colors.white,
                                onPressed: () => _seekBy(10),
                                icon: const Icon(Icons.forward_10_rounded),
                              ),
                            ],
                          ),

                          const Spacer(),

                          // Bottom Seekbar with Chapter Ticks + Track Actions
                          Padding(
                            padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
                            child: Column(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Row(
                                  children: [
                                    Text(
                                      formatDuration(posSec),
                                      style: const TextStyle(
                                        color: Colors.white,
                                        fontSize: 12,
                                        fontFeatures: [FontFeature.tabularFigures()],
                                      ),
                                    ),
                                    Expanded(
                                      child: Stack(
                                        alignment: Alignment.center,
                                        children: [
                                          if (durSec > 0 && chapters.isNotEmpty)
                                            Positioned.fill(
                                              left: 16,
                                              right: 16,
                                              child: IgnorePointer(
                                                child: LayoutBuilder(
                                                  builder: (_, box) => Stack(
                                                    children: [
                                                      for (final ch in chapters)
                                                        if (ch.start > 1 && ch.start < durSec - 1)
                                                          Positioned(
                                                            left: (ch.start / durSec).clamp(0.0, 1.0) * box.maxWidth,
                                                            top: 14,
                                                            bottom: 14,
                                                            child: Container(width: 2, color: Colors.white70),
                                                          ),
                                                    ],
                                                  ),
                                                ),
                                              ),
                                            ),
                                          SliderTheme(
                                            data: SliderTheme.of(context).copyWith(
                                              activeTrackColor: CinemaColors.accent,
                                              inactiveTrackColor: Colors.white24,
                                              thumbColor: CinemaColors.accent,
                                              trackHeight: 3.5,
                                              thumbShape: const RoundSliderThumbShape(enabledThumbRadius: 7),
                                            ),
                                            child: Slider(
                                              value: durSec > 0 ? posSec.clamp(0, durSec) : 0,
                                              max: durSec > 0 ? durSec : 1,
                                              onChanged: (v) {
                                                setState(() => _dragSeekSeconds = v);
                                                _overlayTimer?.cancel();
                                              },
                                              onChangeEnd: (v) {
                                                setState(() => _dragSeekSeconds = null);
                                                unawaited(_seekToContentSec(v));
                                                _resetOverlayTimer();
                                              },
                                            ),
                                          ),
                                        ],
                                      ),
                                    ),
                                    Text(
                                      formatDuration(durSec),
                                      style: const TextStyle(
                                        color: Colors.white70,
                                        fontSize: 12,
                                        fontFeatures: [FontFeature.tabularFigures()],
                                      ),
                                    ),
                                  ],
                                ),
                                SingleChildScrollView(
                                  scrollDirection: Axis.horizontal,
                                  child: Row(
                                    children: [
                                      if (!_isOffline)
                                        TextButton.icon(
                                          onPressed: _openQualitySheet,
                                          icon: const Icon(Icons.high_quality_outlined, color: Colors.white, size: 18),
                                          label: Text(
                                            _activeMaxHeight > 0 ? '${_activeMaxHeight}p' : s.quality,
                                            style: const TextStyle(color: Colors.white, fontSize: 13),
                                          ),
                                        ),
                                      TextButton.icon(
                                        onPressed: _openAudioSheet,
                                        icon: const Icon(Icons.audiotrack_rounded, color: Colors.white, size: 18),
                                        label: Text(s.audioTracks, style: const TextStyle(color: Colors.white, fontSize: 13)),
                                      ),
                                      TextButton.icon(
                                        onPressed: _openSubtitleSheet,
                                        icon: const Icon(Icons.subtitles_rounded, color: Colors.white, size: 18),
                                        label: Text(s.subtitles, style: const TextStyle(color: Colors.white, fontSize: 13)),
                                      ),
                                      TextButton.icon(
                                        onPressed: _openSpeedSheet,
                                        icon: const Icon(Icons.speed_rounded, color: Colors.white, size: 18),
                                        label: Text('${_baseSpeed}x', style: const TextStyle(color: Colors.white, fontSize: 13)),
                                      ),
                                      if (nextEp != null)
                                        TextButton.icon(
                                          onPressed: () {
                                            unawaited(_syncProgress());
                                            unawaited(_openItem(nextEp, resumeSeconds: 0));
                                          },
                                          icon: const Icon(Icons.skip_next_rounded, color: Colors.white, size: 20),
                                          label: Text(s.nextEpisode, style: const TextStyle(color: Colors.white, fontSize: 13)),
                                        ),
                                    ],
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

extension _EmptyFallback on String {
  String ifEmpty(String fallback) => trim().isEmpty ? fallback : this;
}
