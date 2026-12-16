import 'dart:convert';

import 'package:cloud_torrent_mobile/app/app_controller.dart';
import 'package:cloud_torrent_mobile/core/i18n/app_strings.dart';
import 'package:cloud_torrent_mobile/core/models/server_profile.dart';
import 'package:cloud_torrent_mobile/core/network/api_client.dart';
import 'package:cloud_torrent_mobile/core/offline/offline_manager.dart';
import 'package:cloud_torrent_mobile/core/storage/server_store.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  group('Battery & UI Rendering Optimizations (Passes 1-10)', () {
    test('adaptive polling backs off by tab visibility, idle state, playback, lock, and errors', () async {
      var activeTransfer = true;
      var failRequests = false;
      const srv = ServerProfile(id: 'nas', name: 'NAS', baseUrl: 'https://nas.local');
      final mockHttp = MockClient((req) async {
        if (req.url.path == '/api/state') {
          if (failRequests) return http.Response('offline', 503);
          return http.Response(
            jsonEncode({
              'Stats': {'Title': 'NAS', 'Version': '0.1.120'},
              'Torrents': activeTransfer
                  ? {
                      'h1': {
                        'InfoHash': 'h1',
                        'Name': 'Movie.mkv',
                        'Started': true,
                        'Active': true,
                        'Status': 'downloading',
                        'Percent': 40.0,
                        'DownloadRate': 1024000,
                      },
                    }
                  : <String, dynamic>{},
            }),
            200,
          );
        }
        return http.Response(jsonEncode({'items': <dynamic>[]}), 200);
      });

      final ctrl = AppController(
        store: InMemoryServerStore(initialServers: const [srv], initialActiveId: 'nas'),
        clientFactory: (p) => CloudTorrentApiClient(profile: p, httpClient: mockHttp),
        offlineManager: OfflineDownloadManager(enabled: false),
        enablePolling: true,
      );
      await ctrl.init();
      await ctrl.refreshState();

      // Media Library tab (index 0) + active download -> 15s (lets cellular/Wi-Fi radio sleep).
      expect(ctrl.isPollingActive, isTrue);
      expect(ctrl.currentPollInterval, const Duration(seconds: 15));

      // Switching to Downloads tab (index 3) + active download -> 4s live cadence.
      ctrl.setActiveTabIndex(AppController.downloadsTabIndex);
      await ctrl.refreshState();
      expect(ctrl.currentPollInterval, const Duration(seconds: 4));

      // Fullscreen cinema playback suspends polling completely.
      ctrl.setMediaPlaybackActive(true);
      expect(ctrl.isPollingActive, isFalse);
      expect(ctrl.currentPollInterval, isNull);
      ctrl.setMediaPlaybackActive(false);
      expect(ctrl.isPollingActive, isTrue);

      // Idle (0 active transfers) backs off to 30s on Downloads and 60s on other tabs.
      activeTransfer = false;
      await ctrl.refreshState();
      expect(ctrl.currentPollInterval, const Duration(seconds: 30));
      ctrl.setActiveTabIndex(0);
      expect(ctrl.currentPollInterval, const Duration(seconds: 60));

      // Offline server errors apply exponential backoff (8s -> 16s -> 32s).
      failRequests = true;
      await ctrl.refreshState();
      expect(ctrl.currentPollInterval, const Duration(seconds: 8));
      await ctrl.refreshState();
      expect(ctrl.currentPollInterval, const Duration(seconds: 16));
      await ctrl.refreshState();
      expect(ctrl.currentPollInterval, const Duration(seconds: 32));

      ctrl.dispose();
    });

    test('identical /api/state polls suppress redundant rebuilds and isolate chromeVersion', () async {
      var rate = 500000;
      const srv = ServerProfile(id: 'nas', name: 'NAS', baseUrl: 'https://nas.local');
      final mockHttp = MockClient((req) async {
        if (req.url.path == '/api/state') {
          return http.Response(
            jsonEncode({
              'Stats': {'Title': 'NAS', 'Version': '0.1.120'},
              'Torrents': {
                'h1': {
                  'InfoHash': 'h1',
                  'Name': 'Film.mkv',
                  'Started': true,
                  'Active': true,
                  'Status': 'downloading',
                  'Percent': 50.0,
                  'DownloadRate': rate,
                },
              },
            }),
            200,
          );
        }
        return http.Response(jsonEncode({'items': <dynamic>[]}), 200);
      });

      final ctrl = AppController(
        store: InMemoryServerStore(initialServers: const [srv], initialActiveId: 'nas'),
        clientFactory: (p) => CloudTorrentApiClient(profile: p, httpClient: mockHttp),
        offlineManager: OfflineDownloadManager(enabled: false),
        enablePolling: false,
      );
      await ctrl.init();
      await ctrl.refreshState();

      final initialChrome = ctrl.chromeVersion.value;
      final initialState = ctrl.stateVersion.value;
      var notifyCount = 0;
      ctrl.addListener(() => notifyCount++);

      // Identical snapshot -> 0 notifications, 0 widget rebuilds.
      await ctrl.refreshState();
      expect(notifyCount, 0);
      expect(ctrl.stateVersion.value, initialState);
      expect(ctrl.chromeVersion.value, initialChrome);

      // Changed transfer speed -> bumps stateVersion only, never chromeVersion (MaterialApp).
      rate = 900000;
      await ctrl.refreshState();
      expect(notifyCount, 1);
      expect(ctrl.stateVersion.value, initialState + 1);
      expect(ctrl.chromeVersion.value, initialChrome);

      ctrl.dispose();
    });

    test('AppStrings.translateServerMessage translates static and dynamic server warnings to zh-CN', () {
      final zh = AppStrings.forLocale(const Locale('zh'));
      final en = AppStrings.forLocale(const Locale('en'));

      const lowDisk = 'Low disk space: less than 1 GiB or 5% is available. Free space before adding large downloads.';
      const autoPaused = 'Downloads auto-paused: free disk space (20.0 GiB) dropped below 20 GiB safety threshold.';
      const mediaUnavailable = 'Media location "Main NAS" is unavailable. Downloads are retained until library import succeeds.';

      expect(zh.translateServerMessage(lowDisk), contains('磁盘剩余空间不足'));
      expect(zh.translateServerMessage(autoPaused), '已自动暂停下载：磁盘剩余空间（20.0 GiB）低于 20 GiB 安全阈值。');
      expect(zh.translateServerMessage(mediaUnavailable), contains('Main NAS'));
      expect(zh.translateServerMessage(mediaUnavailable), contains('暂不可用'));
      expect(zh.translateServerMessage('YTS search is unavailable'), 'YTS 搜索暂不可用');
      expect(en.translateServerMessage(autoPaused), autoPaused);
    });
  });
}
