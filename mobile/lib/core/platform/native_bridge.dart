import 'dart:async';

import 'package:flutter/services.dart';

class NativePlatformBridge {
  NativePlatformBridge._();

  static final NativePlatformBridge instance = NativePlatformBridge._();

  static const _channel = MethodChannel('org.vibewatch.cloud_torrent_mobile/platform');

  final StreamController<bool> _pipController = StreamController<bool>.broadcast();
  final StreamController<String> _sharedTextController = StreamController<String>.broadcast();
  bool _initialized = false;
  bool _inPip = false;

  Stream<bool> get pipModeStream => _pipController.stream;
  Stream<String> get sharedTextStream => _sharedTextController.stream;
  bool get isInPip => _inPip;

  void ensureInitialized() {
    if (_initialized) return;
    _initialized = true;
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
      }
    });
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
}
