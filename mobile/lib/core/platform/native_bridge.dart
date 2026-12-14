import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';

class PickedTorrentFile {
  const PickedTorrentFile({required this.name, required this.bytes});

  final String name;
  final Uint8List bytes;
}

class NativePlatformBridge {
  NativePlatformBridge._();

  static final NativePlatformBridge instance = NativePlatformBridge._();

  static const _channel = MethodChannel('org.vibewatch.cloud_torrent_mobile/platform');

  final StreamController<bool> _pipController = StreamController<bool>.broadcast();
  final StreamController<String> _sharedTextController = StreamController<String>.broadcast();
  final StreamController<PickedTorrentFile> _torrentFileController = StreamController<PickedTorrentFile>.broadcast();
  final StreamController<String> _mediaCommandController = StreamController<String>.broadcast();
  bool _initialized = false;
  bool _inPip = false;

  Stream<bool> get pipModeStream => _pipController.stream;
  Stream<String> get sharedTextStream => _sharedTextController.stream;
  Stream<PickedTorrentFile> get incomingTorrentFileStream => _torrentFileController.stream;
  Stream<String> get mediaCommandStream => _mediaCommandController.stream;
  bool get isInPip => _inPip;

  PickedTorrentFile? _decodeTorrentMap(Object? raw) {
    if (raw is! Map) return null;
    final name = raw['name']?.toString() ?? 'upload.torrent';
    final b64 = raw['base64']?.toString() ?? '';
    if (b64.isEmpty) return null;
    try {
      return PickedTorrentFile(name: name, bytes: base64Decode(b64));
    } catch (_) {
      return null;
    }
  }

  void ensureInitialized() {
    if (_initialized) return;
    try {
      _channel.setMethodCallHandler((call) async {
        switch (call.method) {
          case 'onPipModeChanged':
            final active = call.arguments == true;
            _inPip = active;
            _pipController.add(active);
          case 'onSharedText':
            final text = call.arguments;
            if (text is String && text.trim().isNotEmpty) {
              _sharedTextController.add(text.trim());
            }
          case 'onIncomingTorrentFile':
            final file = _decodeTorrentMap(call.arguments);
            if (file != null) _torrentFileController.add(file);
          case 'onMediaCommand':
            final cmd = call.arguments;
            if (cmd is String && cmd.isNotEmpty) {
              _mediaCommandController.add(cmd);
            }
        }
      });
      _initialized = true;
    } catch (_) {}
  }

  Future<bool> isPipSupported() async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<bool>('isPipSupported') ?? false;
    } catch (_) {
      return false;
    }
  }

  Future<bool> enterPip({int width = 16, int height = 9}) async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<bool>('enterPip', {
            'width': width,
            'height': height,
          }) ??
          false;
    } catch (_) {
      return false;
    }
  }

  Future<void> setAutoPip({required bool enabled, int width = 16, int height = 9}) async {
    ensureInitialized();
    try {
      await _channel.invokeMethod<void>('setAutoPip', {
        'enabled': enabled,
        'width': width,
        'height': height,
      });
    } catch (_) {}
  }

  Future<String?> consumePendingSharedText() async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<String>('consumePendingSharedText');
    } catch (_) {
      return null;
    }
  }

  Future<PickedTorrentFile?> consumePendingTorrentFile() async {
    ensureInitialized();
    try {
      final raw = await _channel.invokeMethod<Object?>('consumePendingTorrentFile');
      return _decodeTorrentMap(raw);
    } catch (_) {
      return null;
    }
  }

  Future<PickedTorrentFile?> pickTorrentFile() async {
    ensureInitialized();
    try {
      final raw = await _channel.invokeMethod<Object?>('pickTorrentFile');
      return _decodeTorrentMap(raw);
    } catch (_) {
      return null;
    }
  }

  Future<double?> getBrightness() async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<double>('getBrightness');
    } catch (_) {
      return null;
    }
  }

  Future<void> setBrightness(double level) async {
    ensureInitialized();
    try {
      await _channel.invokeMethod<void>('setBrightness', {'level': level.clamp(0.05, 1.0)});
    } catch (_) {}
  }

  Future<double?> getVolume() async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<double>('getVolume');
    } catch (_) {
      return null;
    }
  }

  Future<void> setVolume(double level) async {
    ensureInitialized();
    try {
      await _channel.invokeMethod<void>('setVolume', {'level': level.clamp(0.0, 1.0)});
    } catch (_) {}
  }

  Future<String> getNetworkType() async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<String>('getNetworkType') ?? 'wifi';
    } catch (_) {
      return 'wifi';
    }
  }

  Future<bool> openExternalVideo(String url, String title) async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<bool>('openExternalVideo', {'url': url, 'title': title}) ?? false;
    } catch (_) {
      return false;
    }
  }

  Future<bool> shareText(String text, {String subject = 'Cloud Torrent'}) async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<bool>('shareText', {'text': text, 'subject': subject}) ?? false;
    } catch (_) {
      return false;
    }
  }

  Future<void> updateOfflineDownloadNotification({
    required bool active,
    String title = '',
    int progress = 0,
  }) async {
    ensureInitialized();
    try {
      await _channel.invokeMethod<void>('updateOfflineDownloadNotification', {
        'active': active,
        'title': title,
        'progress': progress.clamp(0, 100),
      });
    } catch (_) {}
  }

  Future<void> updateMediaSession({
    required bool active,
    String title = '',
    String artist = 'Cloud Torrent',
    bool playing = false,
    int positionMs = 0,
    int durationMs = 0,
  }) async {
    ensureInitialized();
    try {
      await _channel.invokeMethod<void>('updateMediaSession', {
        'active': active,
        'title': title,
        'artist': artist,
        'playing': playing,
        'positionMs': positionMs,
        'durationMs': durationMs,
      });
    } catch (_) {}
  }

  Future<void> showNotification({required String title, required String body}) async {
    ensureInitialized();
    try {
      await _channel.invokeMethod<void>('showNotification', {'title': title, 'body': body});
    } catch (_) {}
  }

  Future<bool> authenticateBiometric(String reason) async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<bool>('authenticateBiometric', {'reason': reason}) ?? true;
    } catch (_) {
      return true;
    }
  }

  Future<String?> scanQrCode() async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<String>('scanQrCode');
    } catch (_) {
      return null;
    }
  }

  Future<bool> showAirPlayPicker() async {
    ensureInitialized();
    try {
      return await _channel.invokeMethod<bool>('showAirPlayPicker') ?? false;
    } catch (_) {
      return false;
    }
  }
}
