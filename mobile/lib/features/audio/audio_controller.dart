import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';

import '../../core/models/media.dart';
import '../../core/network/api_client.dart';

class AudioPlayerController extends ChangeNotifier {
  Player? _player;
  final List<StreamSubscription<dynamic>> _subs = [];

  List<MediaItem> _queue = const [];
  int _index = -1;
  bool _playing = false;
  bool _repeatOne = false;
  Duration _position = Duration.zero;
  Duration _duration = Duration.zero;
  CloudTorrentApiClient? _api;

  MediaItem? get currentTrack => (_index >= 0 && _index < _queue.length) ? _queue[_index] : null;
  List<MediaItem> get queue => _queue;
  bool get hasTrack => currentTrack != null;
  bool get playing => _playing;
  bool get repeatOne => _repeatOne;
  Duration get position => _position;
  Duration get duration => _duration;

  Player _ensurePlayer() {
    if (_player != null) return _player!;
    final p = Player();
    _player = p;
    _subs.add(p.stream.playing.listen((v) {
      _playing = v;
      notifyListeners();
    }));
    _subs.add(p.stream.position.listen((v) {
      _position = v;
      notifyListeners();
    }));
    _subs.add(p.stream.duration.listen((v) {
      _duration = v;
      notifyListeners();
    }));
    _subs.add(p.stream.completed.listen((done) {
      if (!done) return;
      if (_repeatOne && currentTrack != null && _api != null) {
        unawaited(_openAt(_index));
      } else if (_index + 1 < _queue.length) {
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

  Future<void> _openAt(int idx) async {
    final api = _api;
    if (api == null || idx < 0 || idx >= _queue.length) return;
    _index = idx;
    final track = _queue[idx];
    final p = _ensurePlayer();
    await p.open(Media(api.mediaContentUrl(track.id), httpHeaders: api.authHeaders), play: true);
    notifyListeners();
  }

  Future<void> togglePlayPause() async {
    await _player?.playOrPause();
  }

  Future<void> next() async {
    if (_queue.isEmpty) return;
    await _openAt((_index + 1) % _queue.length);
  }

  Future<void> previous() async {
    if (_queue.isEmpty) return;
    await _openAt((_index - 1 + _queue.length) % _queue.length);
  }

  void toggleRepeatOne() {
    _repeatOne = !_repeatOne;
    notifyListeners();
  }

  Future<void> stop() async {
    await _player?.stop();
    _queue = const [];
    _index = -1;
    _playing = false;
    _position = Duration.zero;
    _duration = Duration.zero;
    notifyListeners();
  }

  @override
  void dispose() {
    for (final s in _subs) {
      unawaited(s.cancel());
    }
    unawaited(_player?.dispose());
    super.dispose();
  }
}
