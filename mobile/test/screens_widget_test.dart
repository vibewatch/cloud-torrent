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

http.Client _screenMockClient({List<String>? calls}) {
  return MockClient((req) async {
    calls?.add('${req.method} ${req.url.path}');
    switch (req.url.path) {
      case '/api/state':
        return http.Response(
          jsonEncode({
            'Stats': {'Title': 'Cinema NAS', 'Version': '0.1.116', 'Runtime': '1.27.5'},
            'Media': {'Available': true},
            'Health': {'Warnings': <String>[]},
            'P2P': {
              'btPort': 50007,
              'btDhtNodesLive': 120,
              'ed2kTcpPort': 50008,
              'ed2kHighId': true,
              'kadUdpPort': 50008,
              'kadContacts': 64,
            },
            'Torrents': {
              'active-1': {
                'InfoHash': 'active-1',
                'Protocol': 'bittorrent',
                'Name': 'Dune.Part.Two.2024.1080p.mkv',
                'Started': true,
                'Active': true,
                'Status': 'downloading',
                'Percent': 48.5,
                'Size': 4294967296,
                'Downloaded': 2083059712,
                'DownloadRate': 8388608,
                'ActivePeers': 22,
                'TotalPeers': 35,
                'ETASeconds': 260,
                'QueueOrder': 1,
              },
              'queued-2': {
                'InfoHash': 'queued-2',
                'Protocol': 'bittorrent',
                'Name': 'Arrival.2016.Criterion.1080p.mkv',
                'Started': true,
                'Active': false,
                'Status': 'queued',
                'Percent': 0.0,
                'Size': 3221225472,
                'Downloaded': 0,
                'DownloadRate': 0,
                'ActivePeers': 0,
                'TotalPeers': 12,
                'QueueOrder': 2,
              },
            },
          }),
          200,
        );
      case '/api/torrents/queued-2/prioritize':
        return http.Response(jsonEncode({'ok': true, 'infoHash': 'queued-2'}), 200);
      case '/api/movies':
        return http.Response(
          jsonEncode({
            'movies': [
              {
                'id': 'tt15239678',
                'kind': 'movie',
                'name': 'Dune: Part Two',
                'year': 2024,
                'rating': 8.6,
                'genres': ['Sci-Fi', 'Adventure'],
                'summary': 'Paul Atreides unites with the Fremen.',
                'published': '2026-12-10T00:00:00Z',
              },
              {
                'id': 'tt2543164',
                'kind': 'movie',
                'name': 'Arrival',
                'year': 2016,
                'rating': 7.9,
                'genres': ['Sci-Fi', 'Drama'],
                'summary': 'A linguist works to communicate with extraterrestrials.',
                'published': '2026-12-09T00:00:00Z',
              },
            ],
          }),
          200,
        );
      case '/api/series':
        return http.Response(
          jsonEncode({
            'series': [
              {
                'id': 'tt0903747',
                'kind': 'series',
                'name': 'Breaking Bad',
                'year': 2008,
                'rating': 9.5,
                'genres': ['Crime', 'Drama'],
                'published': '2026-12-08T00:00:00Z',
              },
            ],
          }),
          200,
        );
      case '/api/watch-history':
      case '/api/watchlist':
        return http.Response(jsonEncode({'items': <dynamic>[]}), 200);
      case '/api/media-library':
        return http.Response(jsonEncode({'items': <dynamic>[], 'locations': <dynamic>[]}), 200);
      case '/api/acquisitions':
        return http.Response(jsonEncode({'statuses': <dynamic>[]}), 200);
      case '/api/network/status':
        return http.Response(jsonEncode({'p2p': {'btPort': 50007, 'ed2kHighId': true}}), 200);
      case '/api/search':
        return http.Response(jsonEncode({'more': false, 'results': <dynamic>[]}), 200);
      default:
        return http.Response(jsonEncode({}), 200);
    }
  });
}

Future<AppController> _buildController(List<String> calls) async {
  const srv = ServerProfile(id: 'nas', name: 'Cinema NAS', baseUrl: 'https://nas.local');
  final mockHttp = _screenMockClient(calls: calls);
  final controller = AppController(
    store: InMemoryServerStore(
      initialServers: const [srv],
      initialActiveId: 'nas',
      initialLocale: 'en',
    ),
    clientFactory: (p) => CloudTorrentApiClient(profile: p, httpClient: mockHttp),
    offlineManager: OfflineDownloadManager(enabled: false),
    enablePolling: false,
  );
  await controller.init();
  return controller;
}

void main() {
  testWidgets('DownloadsScreen displays active and queued transfers, sort modes, and prioritize action', (tester) async {
    final calls = <String>[];
    final controller = await _buildController(calls);
    addTearDown(controller.dispose);

    await tester.pumpWidget(CloudTorrentApp(controller: controller, enableDeepLinks: false));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Downloads'));
    await tester.pumpAndSettle();

    expect(find.text('Dune.Part.Two.2024.1080p.mkv'), findsOneWidget);
    expect(find.text('Arrival.2016.Criterion.1080p.mkv'), findsOneWidget);

    // Open sort menu and switch to Queue order.
    final sortBtn = find.byIcon(Icons.sort_rounded);
    expect(sortBtn, findsOneWidget);
    await tester.tap(sortBtn);
    await tester.pumpAndSettle();
    expect(find.text('Queue order'), findsWidgets);
    await tester.tap(find.text('Queue order').last);
    await tester.pumpAndSettle();

    // Open action menu on queued transfer and invoke Prioritize (POST /api/torrents/queued-2/prioritize).
    final menuBtns = find.byType(PopupMenuButton<String>);
    expect(menuBtns, findsWidgets);
    await tester.tap(menuBtns.last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Prioritize'));
    await tester.pumpAndSettle();
    expect(calls, contains('POST /api/torrents/queued-2/prioritize'));
  });

  testWidgets('DiscoverScreen renders movies and switches to TV Series cleanly', (tester) async {
    final calls = <String>[];
    final controller = await _buildController(calls);
    addTearDown(controller.dispose);

    await tester.pumpWidget(CloudTorrentApp(controller: controller, enableDeepLinks: false));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Movies & TV'));
    await tester.pumpAndSettle();

    expect(find.text('Dune: Part Two'), findsWidgets);
    expect(find.text('Arrival'), findsWidgets);

    await tester.tap(find.text('TV Series'));
    await tester.pumpAndSettle();
    expect(find.text('Breaking Bad'), findsWidgets);
  });

  testWidgets('ResourceSearchScreen renders clean empty state when search returns no hits', (tester) async {
    final calls = <String>[];
    final controller = await _buildController(calls);
    addTearDown(controller.dispose);

    await tester.pumpWidget(CloudTorrentApp(controller: controller, enableDeepLinks: false));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Resource search'));
    await tester.pumpAndSettle();

    await tester.enterText(find.byType(TextField).last, 'nonexistent-film-xyz');
    await tester.tap(find.text('Search'));
    await tester.pumpAndSettle();

    expect(calls, contains('GET /api/search'));
  });
}
