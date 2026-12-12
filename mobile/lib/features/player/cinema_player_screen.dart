import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:media_kit/media_kit.dart';
import 'package:media_kit_video/media_kit_video.dart';
import 'package:wakelock_plus/wakelock_plus.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/media.dart';
import '../../core/network/api_client.dart';
import '../../core/utils/formatters.dart';

class CinemaPlayerScreen extends StatefulWidget {
  const CinemaPlayerScreen({
    super.key,
    required this.controller,
    required this.item,
    this.playlist = const [],
    this.initialPositionSeconds,
  });

  final AppController controller;
  final MediaItem item;
  final List<MediaItem> playlist;
  final double? initialPositionSeconds;

  @override
  State<CinemaPlayerScreen> createState() => _CinemaPlayerScreenState();
}

class _CinemaPlayerScreenState extends State<CinemaPlayerScreen> {
  late final Player _player;
  late final VideoController _videoController;
  late MediaItem _currentItem;

  MediaInfo? _mediaInfo;
  bool _showOverlay = true;
  bool _fillScreen = false;
  bool _isLongPress2x = false;
  double _baseSpeed = 1.0;
  double? _dragSeekSeconds;
  String? _hudNotice;
  Timer? _overlayTimer;
  Timer? _syncTimer;
  Timer? _hudTimer;
  bool _appliedInitialSeek = false;
  String _activeSubtitleLabel = '';

  final List<StreamSubscription<dynamic>> _subs = [];
  bool _playing = false;
  bool _buffering = true;
  Duration _position = Duration.zero;
  Duration _duration = Duration.zero;
  Tracks _tracks = const Tracks();
  Track _activeTrack = const Track();

  CloudTorrentApiClient get _api => widget.controller.client!;

  int get _currentIndex => widget.playlist.indexWhere((e) => e.id == _currentItem.id);
  MediaItem? get _nextEpisode {
    final idx = _currentIndex;
    if (idx < 0 || idx + 1 >= widget.playlist.length) return null;
    return widget.playlist[idx + 1];
  }

  MediaChapter? get _activeIntroChapter {
    final chapters = _mediaInfo?.chapters ?? const [];
    final sec = _position.inMilliseconds / 1000.0;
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

  @override
  void initState() {
    super.initState();
    _currentItem = widget.item;
    _player = Player(
      configuration: const PlayerConfiguration(
        bufferSize: 64 * 1024 * 1024,
      ),
    );
    _videoController = VideoController(_player);
    _enterImmersiveLandscape();
    unawaited(WakelockPlus.enable());
    _bindStreams();
    unawaited(_openItem(_currentItem, resumeSeconds: widget.initialPositionSeconds));
    _syncTimer = Timer.periodic(const Duration(seconds: 10), (_) {
      unawaited(_syncProgress());
    });
    _resetOverlayTimer();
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

  void _restorePortrait() {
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

  void _bindStreams() {
    _subs.add(
      _player.stream.playing.listen((v) {
        if (!mounted) return;
        setState(() => _playing = v);
        if (!v) {
          unawaited(_syncProgress());
        }
      }),
    );
    _subs.add(
      _player.stream.buffering.listen((v) {
        if (!mounted) return;
        setState(() => _buffering = v);
      }),
    );
    _subs.add(
      _player.stream.position.listen((v) {
        if (!mounted) return;
        setState(() => _position = v);
      }),
    );
    _subs.add(
      _player.stream.duration.listen((v) {
        if (!mounted) return;
        setState(() => _duration = v);
        if (!_appliedInitialSeek && v.inSeconds > 0) {
          _appliedInitialSeek = true;
          final target = _pendingResumeSeconds;
          if (target != null && target > 5 && target < v.inSeconds - 10) {
            unawaited(_player.seek(Duration(milliseconds: (target * 1000).round())));
          }
        }
      }),
    );
    _subs.add(
      _player.stream.tracks.listen((t) {
        if (!mounted) return;
        setState(() => _tracks = t);
      }),
    );
    _subs.add(
      _player.stream.track.listen((t) {
        if (!mounted) return;
        setState(() => _activeTrack = t);
      }),
    );
  }

  double? _pendingResumeSeconds;

  Future<void> _openItem(MediaItem item, {double? resumeSeconds}) async {
    setState(() {
      _currentItem = item;
      _mediaInfo = null;
      _appliedInitialSeek = false;
      _position = Duration.zero;
      _duration = Duration.zero;
      _buffering = true;
      _activeSubtitleLabel = '';
    });

    final hist = widget.controller.historyForMediaItem(item.id);
    _pendingResumeSeconds = resumeSeconds ?? (hist != null && hist.isInProgress ? hist.position : null);

    final streamUrl = _api.mediaContentUrl(item.id);
    await _player.open(
      Media(streamUrl, httpHeaders: _api.authHeaders),
      play: true,
    );

    try {
      final info = await _api.getMediaInfo(item.id);
      if (!mounted || _currentItem.id != item.id) return;
      setState(() => _mediaInfo = info);
      // Auto-load preferred Chinese sidecar if present.
      if (info.sidecars.isNotEmpty) {
        final preferred = info.sidecars.firstWhere(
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

  Future<void> _loadSidecar(SidecarSubtitle sidecar, {bool silent = false}) async {
    try {
      final url = _api.sidecarSubtitleUrl(_currentItem.id, sidecar.id);
      await _player.setSubtitleTrack(
        SubtitleTrack.uri(
          url,
          title: sidecar.label,
          language: sidecar.language,
        ),
      );
      if (!mounted) return;
      setState(() => _activeSubtitleLabel = sidecar.label);
      if (!silent) {
        _flashHud('${AppStrings.of(context).subtitleApplied}: ${sidecar.label}');
      }
    } catch (_) {}
  }

  Future<void> _syncProgress() async {
    final posSec = _position.inMilliseconds / 1000.0;
    final durSec = _duration.inMilliseconds / 1000.0;
    if (posSec < 2 || durSec <= 0) return;
    final completed = durSec > 30 && (posSec / durSec) >= 0.94;
    try {
      await _api.upsertWatchHistory(
        key: 'item:${_currentItem.id}',
        itemId: _currentItem.id,
        title: _currentItem.displayTitle,
        seriesTitle: _currentItem.effectiveCategory == 'series' ? _currentItem.displayTitle : null,
        season: _currentItem.season,
        episode: _currentItem.episode,
        position: posSec,
        duration: durSec,
        completed: completed,
        subtitleKey: _activeSubtitleLabel.isNotEmpty ? _activeSubtitleLabel : null,
      );
    } catch (_) {}
  }

  void _resetOverlayTimer() {
    _overlayTimer?.cancel();
    if (_showOverlay) {
      _overlayTimer = Timer(const Duration(seconds: 4), () {
        if (mounted && _playing) {
          setState(() => _showOverlay = false);
        }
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

  Future<void> _seekBy(int deltaSeconds) async {
    final target = (_position.inSeconds + deltaSeconds).clamp(0, _duration.inSeconds > 0 ? _duration.inSeconds : 1 << 30);
    await _player.seek(Duration(seconds: target));
    _flashHud(deltaSeconds > 0 ? '+${deltaSeconds}s' : '${deltaSeconds}s');
  }

  Future<void> _openAudioSheet() async {
    final s = AppStrings.of(context);
    final tracks = _tracks.audio.where((t) => t.id != 'auto' && t.id != 'no').toList();
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      builder: (ctx) => SafeArea(
        child: ListView(
          shrinkWrap: true,
          padding: const EdgeInsets.all(16),
          children: [
            Text(s.audioTracks, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
            const SizedBox(height: 10),
            if (tracks.isEmpty)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 16),
                child: Text(s.originalQuality, style: const TextStyle(color: Colors.white70)),
              ),
            for (final track in tracks)
              ListTile(
                leading: Icon(
                  _activeTrack.audio.id == track.id ? Icons.check_circle_rounded : Icons.audiotrack_rounded,
                  color: _activeTrack.audio.id == track.id ? CinemaColors.accent : Colors.white70,
                ),
                title: Text(
                  [
                    if (track.title != null && track.title!.isNotEmpty) track.title!,
                    if (track.language != null && track.language!.isNotEmpty) track.language!.toUpperCase(),
                    if (track.codec != null && track.codec!.isNotEmpty) track.codec!.toUpperCase(),
                    if (track.channels != null && track.channels!.isNotEmpty) track.channels!,
                  ].join(' · ').ifEmpty('Track #${track.id}'),
                ),
                onTap: () {
                  unawaited(_player.setAudioTrack(track));
                  Navigator.pop(ctx);
                },
              ),
          ],
        ),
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
          initialChildSize: 0.65,
          minChildSize: 0.4,
          maxChildSize: 0.9,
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
              for (final sc in sidecars)
                ListTile(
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
            ],
          ),
        ),
      ),
    );
  }

  Future<void> _openOnlineSubtitlesSheet() async {
    final s = AppStrings.of(context);
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      isScrollControlled: true,
      builder: (ctx) => _OnlineSubtitlesSheet(
        api: _api,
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
          if (mounted) {
            _flashHud(s.subtitleSaved);
          }
        },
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

  Future<void> _openChaptersSheet() async {
    final s = AppStrings.of(context);
    final chapters = _mediaInfo?.chapters ?? const <MediaChapter>[];
    if (chapters.isEmpty) return;
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: CinemaColors.darkSurface,
      builder: (ctx) => SafeArea(
        child: ListView(
          shrinkWrap: true,
          padding: const EdgeInsets.all(16),
          children: [
            Text(s.chapters, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
            const SizedBox(height: 8),
            for (final ch in chapters)
              ListTile(
                title: Text(ch.title.isNotEmpty ? ch.title : formatDuration(ch.start)),
                trailing: Text(formatDuration(ch.start), style: const TextStyle(color: Colors.white70)),
                onTap: () {
                  unawaited(_player.seek(Duration(milliseconds: (ch.start * 1000).round())));
                  Navigator.pop(ctx);
                },
              ),
          ],
        ),
      ),
    );
  }

  @override
  void dispose() {
    _overlayTimer?.cancel();
    _syncTimer?.cancel();
    _hudTimer?.cancel();
    for (final sub in _subs) {
      unawaited(sub.cancel());
    }
    unawaited(_syncProgress().then((_) => widget.controller.refreshWatchHistory()));
    unawaited(WakelockPlus.disable());
    _restorePortrait();
    unawaited(_player.dispose());
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final probedDur = _mediaInfo?.duration ?? 0;
    final durSec = _duration.inMilliseconds > 0
        ? _duration.inMilliseconds / 1000.0
        : (probedDur > 0 ? probedDur : 0.0);
    final posSec = _dragSeekSeconds ?? (_position.inMilliseconds / 1000.0);
    final intro = _activeIntroChapter;
    final nextEp = _nextEpisode;
    final epCode = formatEpisodeCode(_currentItem.season, _currentItem.episode);

    return Scaffold(
      backgroundColor: Colors.black,
      body: Stack(
        fit: StackFit.expand,
        children: [
          Center(
            child: Video(
              controller: _videoController,
              fit: _fillScreen ? BoxFit.cover : BoxFit.contain,
              controls: NoVideoControls,
              subtitleViewConfiguration: const SubtitleViewConfiguration(
                style: TextStyle(
                  fontSize: 22,
                  height: 1.35,
                  color: Colors.white,
                  fontWeight: FontWeight.w600,
                  shadows: [
                    Shadow(blurRadius: 6, color: Colors.black, offset: Offset(0, 1.5)),
                    Shadow(blurRadius: 12, color: Colors.black87),
                  ],
                ),
                padding: EdgeInsets.fromLTRB(24, 0, 24, 28),
              ),
            ),
          ),

          // Gesture layer: tap overlay, double-tap ±10s, long-press 2x speed
          Positioned.fill(
            child: Row(
              children: [
                Expanded(
                  child: GestureDetector(
                    behavior: HitTestBehavior.translucent,
                    onTap: _toggleOverlay,
                    onDoubleTap: () => _seekBy(-10),
                    onLongPressStart: (_) {
                      setState(() => _isLongPress2x = true);
                      unawaited(_player.setRate(2.0));
                    },
                    onLongPressEnd: (_) {
                      setState(() => _isLongPress2x = false);
                      unawaited(_player.setRate(_baseSpeed));
                    },
                  ),
                ),
                Expanded(
                  child: GestureDetector(
                    behavior: HitTestBehavior.translucent,
                    onTap: _toggleOverlay,
                    onDoubleTap: () => _seekBy(10),
                    onLongPressStart: (_) {
                      setState(() => _isLongPress2x = true);
                      unawaited(_player.setRate(2.0));
                    },
                    onLongPressEnd: (_) {
                      setState(() => _isLongPress2x = false);
                      unawaited(_player.setRate(_baseSpeed));
                    },
                  ),
                ),
              ],
            ),
          ),

          if (_buffering)
            const Center(
              child: CircularProgressIndicator(color: CinemaColors.accent),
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
                    color: Colors.black.withValues(alpha: 0.72),
                    borderRadius: BorderRadius.circular(20),
                  ),
                  child: Text(
                    _isLongPress2x ? '2.0x ⏩' : _hudNotice!,
                    style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w600, fontSize: 13),
                  ),
                ),
              ),
            ),

          if (intro != null)
            Positioned(
              right: 24,
              bottom: _showOverlay ? 104 : 28,
              child: FilledButton.icon(
                onPressed: () => unawaited(_player.seek(Duration(milliseconds: (intro.end * 1000).round()))),
                icon: const Icon(Icons.skip_next_rounded),
                label: Text(s.skipIntro),
              ),
            ),

          // Cinema Controls Overlay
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
                                    s.originalQuality,
                                    style: const TextStyle(color: Colors.white70, fontSize: 11.5),
                                  ),
                                ],
                              ),
                            ),
                            if ((_mediaInfo?.chapters.isNotEmpty ?? false))
                              TextButton.icon(
                                onPressed: _openChaptersSheet,
                                icon: const Icon(Icons.bookmarks_outlined, color: Colors.white, size: 18),
                                label: Text(s.chapters, style: const TextStyle(color: Colors.white)),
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

                      // Bottom Seekbar + Track Actions
                      Padding(
                        padding: const EdgeInsets.fromLTRB(16, 0, 16, 10),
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
                                  child: SliderTheme(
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
                                        unawaited(_player.seek(Duration(milliseconds: (v * 1000).round())));
                                        _resetOverlayTimer();
                                      },
                                    ),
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
                            Row(
                              children: [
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
                                const Spacer(),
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
    );
  }
}

class _OnlineSubtitlesSheet extends StatefulWidget {
  const _OnlineSubtitlesSheet({
    required this.api,
    required this.itemId,
    required this.strings,
    required this.onApply,
    required this.onSaved,
  });

  final CloudTorrentApiClient api;
  final String itemId;
  final AppStrings strings;
  final Future<void> Function(OnlineSubtitleResult sub, String vttContent) onApply;
  final VoidCallback onSaved;

  @override
  State<_OnlineSubtitlesSheet> createState() => _OnlineSubtitlesSheetState();
}

class _OnlineSubtitlesSheetState extends State<_OnlineSubtitlesSheet> {
  List<OnlineSubtitleResult> _results = const [];
  bool _loading = true;
  String? _error;
  String? _busyId;

  @override
  void initState() {
    super.initState();
    unawaited(_search());
  }

  Future<void> _search() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final list = await widget.api.searchOnlineSubtitles(itemId: widget.itemId);
      if (!mounted) return;
      setState(() {
        _results = list;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.strings;
    return SafeArea(
      child: DraggableScrollableSheet(
        initialChildSize: 0.72,
        minChildSize: 0.45,
        maxChildSize: 0.92,
        expand: false,
        builder: (_, scrollCtrl) => Column(
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
              child: Row(
                children: [
                  Expanded(
                    child: Text(s.onlineSubtitles, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
                  ),
                  IconButton(onPressed: _search, icon: const Icon(Icons.refresh_rounded)),
                ],
              ),
            ),
            if (_loading)
              Expanded(
                child: Center(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      const CircularProgressIndicator(color: CinemaColors.accent),
                      const SizedBox(height: 12),
                      Text(s.searchingSubtitles, style: const TextStyle(color: Colors.white70)),
                    ],
                  ),
                ),
              )
            else if (_error != null)
              Expanded(
                child: Center(
                  child: Padding(
                    padding: const EdgeInsets.all(20),
                    child: Text(_error!, style: TextStyle(color: Theme.of(context).colorScheme.error)),
                  ),
                ),
              )
            else if (_results.isEmpty)
              Expanded(
                child: Center(child: Text(s.noSubtitlesFound, style: const TextStyle(color: Colors.white70))),
              )
            else
              Expanded(
                child: ListView.separated(
                  controller: scrollCtrl,
                  padding: const EdgeInsets.fromLTRB(16, 4, 16, 16),
                  itemCount: _results.length,
                  separatorBuilder: (_, _) => const Divider(height: 1),
                  itemBuilder: (_, i) {
                    final sub = _results[i];
                    final busy = _busyId == sub.id;
                    return ListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(sub.name, maxLines: 2, overflow: TextOverflow.ellipsis),
                      subtitle: Text(
                        [
                          sub.language,
                          if (sub.provider.isNotEmpty) sub.provider,
                          if (sub.hashMatched) 'HASH MATCH',
                        ].join(' · '),
                      ),
                      trailing: busy
                          ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2))
                          : Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                IconButton(
                                  tooltip: s.saveSubtitlePermanently,
                                  icon: const Icon(Icons.save_alt_rounded),
                                  onPressed: () async {
                                    setState(() => _busyId = sub.id);
                                    try {
                                      await widget.api.saveOnlineSubtitle(
                                        token: sub.id,
                                        itemId: widget.itemId,
                                        language: sub.langCode,
                                      );
                                      widget.onSaved();
                                    } finally {
                                      if (mounted) setState(() => _busyId = null);
                                    }
                                  },
                                ),
                                IconButton(
                                  tooltip: s.play,
                                  icon: const Icon(Icons.play_circle_outline_rounded, color: CinemaColors.accent),
                                  onPressed: () async {
                                    setState(() => _busyId = sub.id);
                                    try {
                                      final vtt = await widget.api.downloadOnlineSubtitleVtt(sub.id);
                                      await widget.onApply(sub, vtt);
                                      if (context.mounted) Navigator.pop(context);
                                    } finally {
                                      if (mounted) setState(() => _busyId = null);
                                    }
                                  },
                                ),
                              ],
                            ),
                    );
                  },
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
