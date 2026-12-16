import 'dart:async';
import 'dart:math';

import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';

import '../../core/models/media.dart';
import '../../core/network/api_client.dart';
import '../../core/platform/native_bridge.dart';

class AudioPlayerController extends ChangeNotifier {
  Player? _player;
  final List<StreamSubscription<dynamic>> _subs = [];
  StreamSubscription<String>? _mediaCmdSub;
  Timer? _sleepTimer;
  DateTime? _sleepDeadline;

  List<MediaItem> _queue = const [];
  int _index = -1;
  bool _playing = false;
  bool _repeatOne = false;
  bool _shuffle = false;
  Duration _position = Duration.zero;
  Duration _duration = Duration.zero;
  CloudTorrentApiClient? _api;

  /// Whole-second throttled position notifier so MiniAudioBar updates its
  /// progress bar & clock at 1 Hz without rebuilding the bar or queue sheet 20x/sec.
  final ValueNotifier<Duration> positionNotifier = ValueNotifier<Duration>(Duration.zero);

  MediaItem? get currentTrack => (_index >= 0 && _index < _queue.length) ? _queue[_index] : null;
  List<MediaItem> get queue => _queue;
  int get currentIndex => _index;
  bool get hasTrack => currentTrack != null;
  bool get playing => _playing;
  bool get repeatOne => _repeatOne;
  bool get shuffle => _shuffle;
  Duration get position => _position;
  Duration get duration => _duration;
  Duration? get sleepRemaining {
    final d = _sleepDeadline;
    if (d == null) return null;
    final rem = d.difference(DateTime.now());
    return rem.isNegative ? Duration.zero : rem;
  }

  void _syncMediaSession() {
    final track = currentTrack;
    unawaited(
      NativePlatformBridge.instance.updateMediaSession(
        active: track != null,
        title: track?.displayTitle ?? '',
        artist: 'Cloud Torrent Music',
        playing: _playing,
        positionMs: _position.inMilliseconds,
        durationMs: _duration.inMilliseconds,
      ),
    );
  }

  Player _ensurePlayer() {
    if (_player != null) return _player!;
    final p = Player();
    _player = p;
    NativePlatformBridge.instance.ensureInitialized();
    _mediaCmdSub ??= NativePlatformBridge.instance.mediaCommandStream.listen((cmd) {
      if (!hasTrack) return;
      switch (cmd) {
        case 'play':
          unawaited(_player?.play());
        case 'pause':
          unawaited(_player?.pause());
        case 'next':
          unawaited(next());
        case 'previous':
          unawaited(previous());
        case 'stop':
          unawaited(stop());
      }
    });
    _subs.add(p.stream.playing.listen((v) {
      if (_playing == v) return;
      _playing = v;
      _syncMediaSession();
      notifyListeners();
    }));
    _subs.add(p.stream.position.listen((v) {
      final prevSec = _position.inSeconds;
      _position = v;
      if (v.inSeconds != prevSec) {
        positionNotifier.value = v;
      }
    }));
    _subs.add(p.stream.duration.listen((v) {
      if (_duration == v) return;
      _duration = v;
      _syncMediaSession();
      notifyListeners();
    }));
    _subs.add(p.stream.completed.listen((done) {
      if (!done) return;
      if (_repeatOne && currentTrack != null && _api != null) {
        unawaited(_openAt(_index));
      } else if (_index + 1 < _queue.length || _shuffle) {
        unawaited(next());
      }
    }));
    return p;
  }

  Future<void> playQueue(CloudTorrentApiClient api, List<MediaItem> tracks, int startIndex) async {
    if (tracks.isEmpty) return;
    _api = api;
    _queue = List.of(tracks);
    _index = startIndex.clamp(0, _queue.length - 1);
    await _openAt(_index);
  }

  void setQueueForTest(List<MediaItem> tracks, int startIndex) {
    _queue = List.of(tracks);
    _index = tracks.isEmpty ? -1 : startIndex.clamp(0, tracks.length - 1);
    notifyListeners();
  }

  void toggleShuffle() {
    _shuffle = !_shuffle;
    notifyListeners();
  }

  void setSleepTimer(Duration? duration) {
    _sleepTimer?.cancel();
    _sleepTimer = null;
    _sleepDeadline = null;
    if (duration != null && duration > Duration.zero) {
      _sleepDeadline = DateTime.now().add(duration);
      _sleepTimer = Timer(duration, () {
        _sleepDeadline = null;
        unawaited(_player?.pause());
        notifyListeners();
      });
    }
    notifyListeners();
  }

  Future<void> _openAt(int idx) async {
    final api = _api;
    if (api == null || idx < 0 || idx >= _queue.length) return;
    _index = idx;
    final track = _queue[idx];
    final p = _ensurePlayer();
    await p.open(Media(api.mediaContentUrl(track.id), httpHeaders: api.authHeaders), play: true);
    _syncMediaSession();
    notifyListeners();
  }

  Future<void> togglePlayPause() async {
    await _player?.playOrPause();
  }

  Future<void> playIndex(int idx) async {
    if (idx < 0 || idx >= _queue.length) return;
    await _openAt(idx);
  }

  Future<void> next() async {
    if (_queue.isEmpty) return;
    final nextIdx = _shuffle && _queue.length > 1
        ? Random().nextInt(_queue.length)
        : (_index + 1) % _queue.length;
    if (_api == null) {
      _index = nextIdx;
      notifyListeners();
      return;
    }
    await _openAt(nextIdx);
  }

  Future<void> previous() async {
    if (_queue.isEmpty) return;
    final prevIdx = (_index - 1 + _queue.length) % _queue.length;
    if (_api == null) {
      _index = prevIdx;
      notifyListeners();
      return;
    }
    await _openAt(prevIdx);
  }

  void toggleRepeatOne() {
    _repeatOne = !_repeatOne;
    notifyListeners();
  }

  Future<void> stop() async {
    setSleepTimer(null);
    for (final s in _subs) {
      unawaited(s.cancel());
    }
    _subs.clear();
    final oldPlayer = _player;
    _player = null;
    if (oldPlayer != null) {
      await oldPlayer.stop();
      await oldPlayer.dispose();
    }
    _queue = const [];
    _index = -1;
    _playing = false;
    _position = Duration.zero;
    _duration = Duration.zero;
    positionNotifier.value = Duration.zero;
    _syncMediaSession();
    notifyListeners();
  }

  @override
  void dispose() {
    _sleepTimer?.cancel();
    unawaited(_mediaCmdSub?.cancel());
    for (final s in _subs) {
      unawaited(s.cancel());
    }
    _subs.clear();
    positionNotifier.dispose();
    unawaited(_player?.dispose());
    super.dispose();
  }
}
