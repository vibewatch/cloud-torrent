import 'dart:convert';

import 'package:cloud_torrent_mobile/app/app.dart';
import 'package:cloud_torrent_mobile/app/app_controller.dart';
import 'package:cloud_torrent_mobile/core/models/server_profile.dart';
import 'package:cloud_torrent_mobile/core/network/api_client.dart';
import 'package:cloud_torrent_mobile/core/offline/offline_manager.dart';
import 'package:cloud_torrent_mobile/core/storage/server_store.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

http.Client _mockBackendClient() {
  return MockClient((req) async {
    switch (req.url.path) {
      case '/api/state':
        return http.Response(
          jsonEncode({
            'Stats': {'Title': 'Home Cinema', 'Version': '0.1.86', 'Runtime': '1.26.5'},
            'Media': {'Available': true},
            'Health': {'Warnings': <String>[]},
            'P2P': {
              'btPort': 50007,
              'btDhtNodesLive': 85,
              'ed2kTcpPort': 50008,
              'ed2kHighId': true,
              'kadUdpPort': 50008,
              'kadContacts': 42,
            },
            'Torrents': {
              'h1': {
                'InfoHash': 'h1',
                'Protocol': 'bittorrent',
                'Name': 'Ubuntu-24.04.iso',
                'Started': true,
                'Percent': 64.0,
                'Size': 5368709120,
                'Downloaded': 3435973836,
                'DownloadRate': 12582912,
                'ActivePeers': 14,
              },
            },
          }),
          200,
        );
      case '/api/watch-history':
        return http.Response(jsonEncode({'items': <dynamic>[]}), 200);
      case '/api/media-library':
        return http.Response(jsonEncode({'items': <dynamic>[], 'locations': <dynamic>[]}), 200);
      case '/api/movies':
        return http.Response(jsonEncode({'movies': <dynamic>[]}), 200);
      case '/api/series':
        return http.Response(jsonEncode({'series': <dynamic>[]}), 200);
      case '/api/acquisitions':
        return http.Response(jsonEncode({'statuses': <dynamic>[]}), 200);
      case '/api/watchlist':
        return http.Response(jsonEncode({'items': <dynamic>[]}), 200);
      case '/api/network/status':
        return http.Response(
          jsonEncode({
            'p2p': {
              'btPort': 50007,
              'btDhtNodesLive': 85,
              'ed2kTcpPort': 50008,
              'ed2kHighId': true,
              'kadUdpPort': 50008,
              'kadContacts': 42,
            },
          }),
          200,
        );
      case '/api/search':
        return http.Response(
          jsonEncode({
            'more': false,
            'results': [
              {
                'name': 'Sample BT Release',
                'provider': '1337x',
                'protocol': 'bittorrent',
                'magnet': 'magnet:?xt=urn:btih:1111',
                'size': 2147483648,
                'seeders': 30,
              },
              {
                'name': 'Sample eD2K Release',
                'provider': 'eD2K Network',
                'protocol': 'ed2k',
                'ed2k': 'ed2k://|file|Sample.mkv|1048576|AABB|/',
                'size': 1048576,
                'sources': 9,
              },
            ],
          }),
          200,
        );
      default:
        return http.Response(jsonEncode({}), 200);
    }
  });
}

void main() {
  testWidgets('shows onboarding screen when no servers are configured and supports zh-CN', (tester) async {
    final controller = AppController(
      store: InMemoryServerStore(initialLocale: 'zh'),
      offlineManager: OfflineDownloadManager(enabled: false),
      enablePolling: false,
    );
    await controller.init();

    await tester.pumpWidget(CloudTorrentApp(controller: controller, enableDeepLinks: false));
    await tester.pumpAndSettle();

    expect(find.text('Cloud Torrent'), findsOneWidget);
    expect(find.text('连接服务器'), findsOneWidget);
    expect(find.text('测试并连接'), findsOneWidget);

    controller.dispose();
  });

  testWidgets('navigates shell tabs and preserves non-destructive protocol filters in search', (tester) async {
    const srv = ServerProfile(
      id: 'home',
      name: 'Home NAS',
      baseUrl: 'https://nas.example.com',
    );
    final mockHttp = _mockBackendClient();
    final controller = AppController(
      store: InMemoryServerStore(
        initialServers: const [srv],
        initialActiveId: 'home',
        initialLocale: 'en',
      ),
      clientFactory: (p) => CloudTorrentApiClient(profile: p, httpClient: mockHttp),
      offlineManager: OfflineDownloadManager(enabled: false),
      enablePolling: false,
    );
    await controller.init();

    await tester.pumpWidget(CloudTorrentApp(controller: controller, enableDeepLinks: false));
    await tester.pumpAndSettle();

    // Media Library tab is active initially and exposes the Filter & Sort bottom sheet
    expect(find.text('Media library'), findsWidgets);
    await tester.tap(find.byIcon(Icons.tune_rounded));
    await tester.pumpAndSettle();
    expect(find.text('Filter & Sort'), findsOneWidget);
    Navigator.of(tester.element(find.text('Filter & Sort'))).pop();
    await tester.pumpAndSettle();

    // Switch to Downloads tab and verify live transfer & P2P badge render
    await tester.tap(find.text('Downloads'));
    await tester.pumpAndSettle();
    expect(find.text('Ubuntu-24.04.iso'), findsOneWidget);
    expect(find.text('eD2K HighID'), findsOneWidget);

    // Switch to Resource search tab, search, and verify protocol tabs filter without clearing results
    await tester.tap(find.text('Resource search'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField).last, 'sample');
    await tester.tap(find.text('Search'));
    await tester.pumpAndSettle();

    expect(find.text('Sample BT Release'), findsOneWidget);
    expect(find.text('Sample eD2K Release'), findsOneWidget);

    await tester.ensureVisible(find.text('eD2K / KAD (1)'));
    await tester.tap(find.text('eD2K / KAD (1)'));
    await tester.pumpAndSettle();
    expect(find.text('Sample eD2K Release'), findsOneWidget);
    expect(find.text('Sample BT Release'), findsNothing);

    await tester.ensureVisible(find.text('All networks (2)'));
    await tester.tap(find.text('All networks (2)'));
    await tester.pumpAndSettle();
    expect(find.text('Sample BT Release'), findsOneWidget);
    expect(find.text('Sample eD2K Release'), findsOneWidget);

    // Open grouped 2-level Settings Hub and drill into Playback & Offline sub-page
    await tester.tap(find.text('Settings'));
    await tester.pumpAndSettle();
    expect(find.text('Playback & Offline'), findsOneWidget);
    expect(find.text('Storage, Bandwidth & History'), findsOneWidget);
    expect(find.text('Network Health & Integrations'), findsOneWidget);

    await tester.tap(find.text('Playback & Offline'));
    await tester.pumpAndSettle();
    expect(find.text('1080p'), findsOneWidget);

    controller.dispose();
  });
}
