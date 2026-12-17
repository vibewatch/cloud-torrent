import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:cloud_torrent_mobile/app/app_controller.dart';
import 'package:cloud_torrent_mobile/features/audio/audio_controller.dart';
import 'package:cloud_torrent_mobile/core/models/management.dart';
import 'package:cloud_torrent_mobile/core/models/media.dart';
import 'package:cloud_torrent_mobile/core/models/player_prefs.dart';
import 'package:cloud_torrent_mobile/core/models/server_profile.dart';
import 'package:cloud_torrent_mobile/core/network/api_client.dart';
import 'package:cloud_torrent_mobile/core/offline/offline_manager.dart';
import 'package:cloud_torrent_mobile/core/storage/server_store.dart';
import 'package:cloud_torrent_mobile/core/utils/formatters.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  group('Server pairing URI (Iter 14)', () {
    test('exports and parses cloudtorrent://connect URI cleanly', () {
      const srv = ServerProfile(
        id: 's1',
        name: 'Cinema NAS',
        baseUrl: 'https://cinema.example.com',
        username: 'alice',
        password: 'pw',
      );
      final safeUri = srv.toPairingUri();
      expect(safeUri.scheme, 'cloudtorrent');
      expect(safeUri.queryParameters['pass'], isNull);

      final fullUri = srv.toPairingUri(includeCredentials: true);
      final parsed = ServerProfile.tryParsePairingUri(fullUri.toString());
      expect(parsed, isNotNull);
      expect(parsed!.baseUrl, 'https://cinema.example.com');
      expect(parsed.name, 'Cinema NAS');
      expect(parsed.username, 'alice');
      expect(parsed.password, 'pw');

      expect(ServerProfile.tryParsePairingUri('https://not-pairing.com'), isNull);
    });
  });

  group('PlayerPrefs & Management Models (Iter 1, 3, 7, 8, 9, 13)', () {
    test('PlayerPrefs round-trips JSON and maps subtitle font sizes', () {
      const prefs = PlayerPrefs(
        subtitleSize: 'large',
        subtitleBg: 'dim',
        defaultQuality: 720,
      );
      final restored = PlayerPrefs.fromJson(prefs.toJson());
      expect(restored.subtitleFontPx, 26);
      expect(restored.subtitleBg, 'dim');
      expect(restored.defaultQuality, 720);
    });

    test('parses MediaImportPlanModel, MetadataCandidateModel, SubscriptionRuleModel & IntegrationsOverviewModel', () {
      final plan = MediaImportPlanModel.fromJson({
        'naming': {'category': 'movie', 'title': 'Arrival', 'year': 2016},
        'scope': 'parent',
        'destination': 'Cinema NAS',
        'token': 'tok_import_1',
        'files': [
          {'id': 'f1', 'source': 'Arrival.mkv', 'target': 'Movies/Arrival (2016)/Arrival.2016.mkv', 'category': 'movie'},
        ],
        'subtitles': [
          {'id': 'f1', 'source': 'Arrival.zh.srt', 'target': 'Movies/Arrival (2016)/Arrival.2016.zh.srt', 'category': 'movie'},
        ],
        'skipped': [
          {'source': 'sample.mkv', 'reason': 'Sample clip excluded'},
        ],
      });
      expect(plan.token, 'tok_import_1');
      expect(plan.files.single.target, contains('Arrival.2016.mkv'));
      expect(plan.subtitles.length, 1);
      expect(plan.skipped.single.reason, contains('Sample'));

      final cand = MetadataCandidateModel.fromJson({
        'id': 'tt2543164',
        'kind': 'movie',
        'name': '降临',
        'year': 2016,
        'rating': 7.9,
      });
      expect(cand.id, 'tt2543164');
      expect(cand.rating, 7.9);

      final rule = SubscriptionRuleModel.fromJson({
        'id': 'sub1',
        'name': '4K Sci-Fi',
        'kind': 'search',
        'query': 'Sci-Fi 2160p',
        'protocol': 'all',
        'minQuality': '2160p',
        'preferChineseSub': true,
        'intervalMinutes': 60,
        'enabled': true,
      });
      expect(rule.toPayload()['query'], 'Sci-Fi 2160p');
      expect(rule.copyWith(enabled: false).enabled, isFalse);

      final integ = IntegrationsOverviewModel.fromJson({
        'tmdb': {'configured': true, 'source': 'saved'},
        'assrt': {'configured': true, 'source': 'env'},
        'outboundProxy': {'configured': true, 'source': 'saved'},
        'notifications': {'enabled': true},
      });
      expect(integ.tmdb.configured, isTrue);
      expect(integ.assrt.configured, isTrue);
      expect(integ.outboundProxy.configured, isTrue);
      expect(integ.notificationsEnabled, isTrue);
    });
  });

  group('Extended API Client Endpoints (Iter 1, 3, 6, 7, 8, 9, 13)', () {
    const profile = ServerProfile(
      id: 'srv',
      name: 'NAS',
      baseUrl: 'https://nas.example.com',
      username: 'u',
      password: 'p',
    );

    test('calls sidecar, prepare, selection, import, metadata, subscriptions & configure endpoints accurately', () async {
      final calls = <(String method, String path, String query, String body)>[];
      final mock = MockClient((req) async {
        calls.add((req.method, req.url.path, req.url.query, req.body));
        if (req.url.path == '/api/media/sidecar') {
          return http.Response('WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nHello', 200);
        }
        if (req.url.path == '/api/media/prepare') {
          return http.Response(jsonEncode({'id': 'job1', 'status': 'ready', 'url': '/media/job1/index.m3u8', 'startOffset': 600}), 200);
        }
        if (req.url.path.endsWith('/import')) {
          return http.Response(jsonEncode({'naming': {'category': 'movie', 'title': 'Film', 'year': 2025}, 'scope': 'parent', 'destination': 'NAS', 'token': 't1', 'files': <dynamic>[]}), 200);
        }
        if (req.url.path.endsWith('/metadata') && req.method == 'GET') {
          return http.Response(jsonEncode({'candidates': [{'id': 'tt1234567', 'kind': 'movie', 'name': 'Film', 'year': 2025}]}), 200);
        }
        return http.Response(jsonEncode({'ok': true, 'items': <dynamic>[]}), 200);
      });

      final api = CloudTorrentApiClient(profile: profile, httpClient: mock);
      final vtt = await api.downloadSidecarSubtitleVtt('id1', 'sc1');
      expect(vtt, contains('WEBVTT'));

      final job = await api.prepareMedia(itemId: 'id1', maxHeight: 720, start: 600);
      expect(job.startOffset, 600);

      await api.confirmFileSelection(infoHash: 'h1', files: const ['a.mkv']);
      final preview = await api.previewMediaImport(
        itemId: 'id1',
        naming: const MediaOrganization(category: 'movie', title: 'Film', year: 2025),
      );
      expect(preview.token, 't1');

      final cands = await api.searchMetadataCandidates(itemId: 'id1', query: 'Film');
      expect(cands.single.id, 'tt1234567');

      await api.bindMediaMetadata(itemId: 'id1', candidateId: 'tt1234567', kind: 'movie');
      await api.updateServerRateLimits(downloadKiB: 4096, uploadKiB: 512);

      expect(calls[0].$2, '/api/media/sidecar');
      expect(calls[0].$3, contains('id=sc1'));
      expect(calls[1].$2, '/api/media/prepare');
      expect(jsonDecode(calls[1].$4)['start'], 600);
      expect(calls[2].$2, '/api/selection');
      expect(calls[6].$2, '/api/configure');
      expect(jsonDecode(calls[6].$4)['DownloadRateLimit'], 4096 * 1024);
      expect(jsonDecode(calls[6].$4)['UploadRateLimit'], 512 * 1024);
    });
  });

  group('OfflineDownloadManager (Iter 4)', () {
    test('downloads media + sidecars to disk, persists manifest, and flushes pending watch progress', () async {
      final tmp = await Directory.systemTemp.createTemp('ct_offline_test_');
      addTearDown(() async {
        if (await tmp.exists()) await tmp.delete(recursive: true);
      });

      var syncedCalls = 0;
      final mock = MockClient((req) async {
        if (req.url.path.endsWith('/content')) {
          return http.Response('FAKE_MKV_BYTES_1234567890', 200, headers: {'content-length': '25'});
        }
        if (req.url.path == '/api/media/info') {
          return http.Response(jsonEncode({
            'duration': 3600,
            'sidecars': [{'id': 's1', 'label': 'Chinese', 'language': 'zh'}],
          }), 200);
        }
        if (req.url.path == '/api/media/sidecar') {
          return http.Response.bytes(
            utf8.encode('WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n你好'),
            200,
            headers: {'content-type': 'text/vtt; charset=utf-8'},
          );
        }
        if (req.url.path == '/api/watch-history') {
          syncedCalls++;
          return http.Response(jsonEncode({'ok': true}), 200);
        }
        return http.Response('{}', 200);
      });

      const profile = ServerProfile(id: 's', name: 'S', baseUrl: 'https://s.example.com');
      final api = CloudTorrentApiClient(profile: profile, httpClient: mock);
      final mgr = OfflineDownloadManager(rootOverride: tmp, httpClient: mock);
      await mgr.init();

      const item = MediaItem(id: 'm1', fileName: 'Movie.mkv', size: 25);
      await mgr.enqueueDownload(api, item);
      // Wait briefly for async stream download to finish.
      for (var i = 0; i < 20; i++) {
        if (mgr.itemFor('m1')?.isCompleted == true) break;
        await Future<void>.delayed(const Duration(milliseconds: 25));
      }

      final saved = mgr.itemFor('m1');
      expect(saved, isNotNull);
      expect(saved!.isCompleted, isTrue);
      expect(saved.downloadedBytes, 25);
      expect(saved.subtitles.length, 1);
      expect(await File(saved.filePath).readAsString(), 'FAKE_MKV_BYTES_1234567890');
      expect(await File(saved.subtitles.single.filePath).readAsString(), contains('你好'));

      // Queue offline progress and verify flush to server on reconnect.
      await mgr.queueProgress(const PendingProgressSync(
        itemId: 'm1',
        title: 'Movie',
        position: 900,
        duration: 3600,
        completed: false,
      ));
      expect(mgr.pendingSyncCount, 1);
      final flushed = await mgr.flushPendingProgress(api);
      expect(flushed, 1);
      expect(mgr.pendingSyncCount, 0);
      expect(syncedCalls, 1);

      await mgr.removeOfflineItem('m1');
      expect(mgr.items, isEmpty);
      expect(await File(saved.filePath).exists(), isFalse);
      mgr.dispose();
    });

    test('concurrent manifest writes finish before callers clean up', () async {
      final tmp = await Directory.systemTemp.createTemp('ct_offline_persist_');
      addTearDown(() async {
        if (await tmp.exists()) await tmp.delete(recursive: true);
      });
      final mgr = OfflineDownloadManager(rootOverride: tmp);
      await mgr.init();
      await Future.wait([
        for (var i = 0; i < 30; i++)
          mgr.queueProgress(PendingProgressSync(itemId: 'm$i', title: 'Movie $i', position: i.toDouble(), duration: 100, completed: false)),
      ]);
      final manifest = jsonDecode(await File('${tmp.path}/manifest.json').readAsString()) as Map<String, dynamic>;
      final pending = manifest['pendingSync'] as List<dynamic>;
      expect(pending, hasLength(30));
      expect(mgr.pendingSyncCount, 30);
      mgr.dispose();
    });
  });

  group('Shared Link Extraction & Lifecycle Polling', () {
    test('extractTransferLinkFromText extracts magnet, ed2k, and HTTP URLs from messy share text', () {
      expect(
        extractTransferLinkFromText('Watch this: magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Film'),
        'magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Film',
      );
      expect(
        extractTransferLinkFromText('Check ed2k://|file|Movie.mkv|1024|AABBCCDD|/ from channel'),
        'ed2k://|file|Movie.mkv|1024|AABBCCDD|/',
      );
      expect(
        extractTransferLinkFromText('Download ISO https://releases.example.com/ubuntu.iso now'),
        'https://releases.example.com/ubuntu.iso',
      );
      expect(extractTransferLinkFromText('just plain chat text'), isNull);
    });

    test('AppController pauses polling in background and resumes cleanly on foreground', () async {
      const srv = ServerProfile(id: 's1', name: 'NAS', baseUrl: 'https://nas.example.com');
      var stateCalls = 0;
      final mock = MockClient((req) async {
        if (req.url.path == '/api/state') {
          stateCalls++;
          return http.Response(jsonEncode({'Stats': {'Title': 'NAS', 'Version': '0.1.91'}, 'Torrents': <String, dynamic>{}}), 200);
        }
        return http.Response(jsonEncode({'items': <dynamic>[]}), 200);
      });
      final ctrl = AppController(
        store: InMemoryServerStore(initialServers: const [srv], initialActiveId: 's1'),
        clientFactory: (p) => CloudTorrentApiClient(profile: p, httpClient: mock),
        offlineManager: OfflineDownloadManager(enabled: false),
        enablePolling: true,
      );
      await ctrl.init();
      expect(ctrl.isPollingActive, isTrue);

      ctrl.setAppForeground(false);
      expect(ctrl.inForeground, isFalse);
      expect(ctrl.isPollingActive, isFalse);

      final beforeResume = stateCalls;
      ctrl.setAppForeground(true);
      await Future<void>.delayed(const Duration(milliseconds: 30));
      expect(ctrl.inForeground, isTrue);
      expect(ctrl.isPollingActive, isTrue);
      expect(stateCalls, greaterThan(beforeResume));

      ctrl.dispose();
    });
  });

  group('Strong-Scenario Mobile Features (#2-#13)', () {
    test('ServerProfile preserves lanUrl in JSON and cloudtorrent:// pairing URI (#10)', () {
      const srv = ServerProfile(
        id: 's_lan',
        name: 'Home NAS',
        baseUrl: 'https://nas.example.com',
        lanUrl: 'http://192.168.1.10:3000',
      );
      final uri = srv.toPairingUri();
      expect(uri.queryParameters['lan'], 'http://192.168.1.10:3000');
      final parsed = ServerProfile.tryParsePairingUri(uri.toString());
      expect(parsed, isNotNull);
      expect(parsed!.lanUrl, 'http://192.168.1.10:3000');
      final roundTrip = ServerProfile.fromJson(parsed.toJson());
      expect(roundTrip.lanUrl, 'http://192.168.1.10:3000');
    });

    test('AppController probes LAN endpoint automatically and sends X-Profile-Id header (#7, #10)', () async {
      const srv = ServerProfile(
        id: 's_dual',
        name: 'Dual',
        baseUrl: 'https://wan.example.com',
        lanUrl: 'http://192.168.1.50:3000',
      );
      String? lastProfileHeader;
      String? lastStateHost;
      final mock = MockClient((req) async {
        lastProfileHeader = req.headers['X-Profile-Id'];
        if (req.url.path == '/healthz' && req.url.host == '192.168.1.50') {
          return http.Response('{"status":"ok"}', 200);
        }
        if (req.url.path == '/api/state') {
          lastStateHost = req.url.host;
          return http.Response(jsonEncode({'Stats': {'Title': 'Dual'}, 'Torrents': <String, dynamic>{}}), 200);
        }
        return http.Response(jsonEncode({'items': <dynamic>[]}), 200);
      });
      final ctrl = AppController(
        store: InMemoryServerStore(initialServers: const [srv], initialActiveId: 's_dual'),
        clientFactory: (p) => CloudTorrentApiClient(profile: p, httpClient: mock),
        offlineManager: OfflineDownloadManager(enabled: false),
        enablePolling: false,
      );
      await ctrl.init();
      final lanHit = await ctrl.resolveBestEndpoint();
      expect(lanHit, isTrue);
      expect(ctrl.isUsingLan, isTrue);

      await ctrl.setActiveProfile('p_kids');
      await ctrl.refreshState();
      expect(lastStateHost, '192.168.1.50');
      expect(lastProfileHeader, 'p_kids');
      ctrl.dispose();
    });

    test('API client supports .torrent upload, share links, storage overview, profiles and DLNA cast (#3, #4, #7, #9, #13)', () async {
      final hitPaths = <String>[];
      final mock = MockClient((req) async {
        hitPaths.add('${req.method} ${req.url.path}');
        if (req.url.path == '/api/torrentfile') {
          expect(req.bodyBytes, [100, 56, 58, 101]);
          return http.Response('OK', 200);
        }
        if (req.url.path == '/api/media/share') {
          return http.Response(jsonEncode({'sharePath': '/share/tok123', 'streamPath': '/api/share/tok123/stream'}), 200);
        }
        if (req.url.path == '/api/storage/overview') {
          return http.Response(jsonEncode({'roots': <dynamic>[], 'lowSpace': false}), 200);
        }
        if (req.url.path == '/api/cast/devices') {
          return http.Response(jsonEncode({'devices': [{'id': 'tv1', 'name': 'OLED TV'}]}), 200);
        }
        return http.Response(jsonEncode({'ok': true}), 200);
      });
      const srv = ServerProfile(id: 's1', name: 'NAS', baseUrl: 'https://nas.example.com');
      final api = CloudTorrentApiClient(profile: srv, httpClient: mock);

      await api.uploadTorrentBytes(Uint8List.fromList([100, 56, 58, 101]));
      final share = await api.createShareLink('m1', ttlSeconds: 3600);
      expect(share['sharePath'], '/share/tok123');
      final storage = await api.getStorageOverview();
      expect(storage['lowSpace'], isFalse);
      final devices = await api.listCastDevices();
      expect(devices.first['name'], 'OLED TV');
      expect(api.torrentStreamUrl('abc123'), 'https://nas.example.com/api/torrents/abc123/stream');
      expect(hitPaths, containsAll(['POST /api/torrentfile', 'POST /api/media/share', 'GET /api/storage/overview', 'GET /api/cast/devices']));
      api.close();
    });

    test('OfflineDownloadManager enforces Wi-Fi guard, batch-queues season and smart-cleans watched copy (#11)', () async {
      final tmp = await Directory.systemTemp.createTemp('ct_wifi_test_');
      addTearDown(() async {
        if (await tmp.exists()) await tmp.delete(recursive: true);
      });
      final mock = MockClient((req) async {
        if (req.url.path.endsWith('/content')) {
          return http.Response.bytes([1, 2, 3, 4], 200);
        }
        return http.Response(jsonEncode({'streams': <dynamic>[], 'sidecars': <dynamic>[]}), 200);
      });
      const srv = ServerProfile(id: 's1', name: 'NAS', baseUrl: 'https://nas.example.com');
      final api = CloudTorrentApiClient(profile: srv, httpClient: mock);
      final mgr = OfflineDownloadManager(rootOverride: tmp, httpClient: mock);
      await mgr.init();

      const ep1 = MediaItem(id: 'ep1', fileName: 'Show.S01E01.mkv', size: 4, libraryTitle: 'Show');
      const ep2 = MediaItem(id: 'ep2', fileName: 'Show.S01E02.mkv', size: 4, libraryTitle: 'Show');

      // Cellular must be blocked when wifiOnly is true.
      final blocked = await mgr.enqueueDownload(api, ep1, wifiOnly: true, networkTypeProvider: () async => 'cellular');
      expect(blocked, isFalse);

      // Wi-Fi succeeds for whole season batch.
      final queued = await mgr.enqueueSeason(api, const [ep1, ep2], wifiOnly: true, networkTypeProvider: () async => 'wifi');
      expect(queued, 2);
      await Future<void>.delayed(const Duration(milliseconds: 150));
      expect(mgr.itemFor('ep1')?.isCompleted, isTrue);

      // Smart cleanup removes completed copy when enabled.
      final removed = await mgr.smartCleanupIfWatched('ep1', enabledFlag: true);
      expect(removed, isTrue);
      expect(mgr.itemFor('ep1'), isNull);

      mgr.dispose();
      api.close();
    });

    test('AudioPlayerController manages queue transitions, shuffle and sleep timer (#8, #12)', () async {
      final audio = AudioPlayerController();
      const tracks = [
        MediaItem(id: 't1', fileName: '01.flac', size: 100, libraryTitle: 'Track 1'),
        MediaItem(id: 't2', fileName: '02.flac', size: 100, libraryTitle: 'Track 2'),
      ];
      audio.setQueueForTest(tracks, 0);
      expect(audio.currentTrack?.id, 't1');
      await audio.next();
      expect(audio.currentTrack?.id, 't2');
      audio.setSleepTimer(const Duration(minutes: 30));
      expect(audio.sleepRemaining, isNotNull);
      audio.setSleepTimer(null);
      expect(audio.sleepRemaining, isNull);
      audio.dispose();
    });

    test('API client covers v0.1.94 batch import, film list, swap source, fleet & audit endpoints (#16-#21)', () async {
      final hitPaths = <String>[];
      final mock = MockClient((req) async {
        hitPaths.add('${req.method} ${req.url.path}');
        if (req.url.path == '/api/media-library/batch-import/preview') {
          return http.Response(jsonEncode({'ready': [{'itemId': 'm1', 'token': 't1'}], 'skipped': <dynamic>[]}), 200);
        }
        if (req.url.path == '/api/batch-list/search') {
          return http.Response(jsonEncode({'results': [{'title': 'Anora', 'year': 2024, 'match': {'magnet': 'magnet:?xt=urn:btih:123', 'size': 2000}}]}), 200);
        }
        if (req.url.path == '/api/fleet/overview') {
          return http.Response(jsonEncode({'nodes': [{'id': 'n1', 'name': 'HKPXY', 'online': true}]}), 200);
        }
        if (req.url.path == '/api/audit-log') {
          return http.Response(jsonEncode({'items': [{'action': 'auth_login_success'}]}), 200);
        }
        return http.Response(jsonEncode({'ok': true, 'imported': ['m1']}), 200);
      });
      const srv = ServerProfile(id: 's1', name: 'NAS', baseUrl: 'https://nas.example.com');
      final api = CloudTorrentApiClient(profile: srv, httpClient: mock);

      final prev = await api.previewBatchImport();
      expect((prev['ready'] as List).length, 1);
      await api.confirmBatchImport(const [{'itemId': 'm1', 'token': 't1'}]);
      await api.replaceTorrentSource('deadbeef');
      final listRes = await api.searchBatchFilmList('Anora (2024)');
      expect(listRes.first['title'], 'Anora');
      final fleet = await api.getFleetOverview();
      expect(fleet.first['name'], 'HKPXY');
      final audit = await api.getAuditLog();
      expect(audit.first['action'], 'auth_login_success');
      expect(hitPaths, containsAll([
        'GET /api/media-library/batch-import/preview',
        'POST /api/media-library/batch-import/confirm',
        'POST /api/torrents/deadbeef/replace-source',
        'POST /api/batch-list/search',
        'GET /api/fleet/overview',
        'GET /api/audit-log',
      ]));
      api.close();
    });

    test('API client covers v0.1.95 junk sweeper, transfer history, batch enrich & compact 720p offline pack (#24-#27)', () async {
      final hitPaths = <String>[];
      final mock = MockClient((req) async {
        hitPaths.add('${req.method} ${req.url.path}');
        if (req.url.path == '/api/storage/junk-preview') {
          return http.Response(jsonEncode({'items': [{'path': 'SampleDir', 'size': 1024}], 'count': 1}), 200);
        }
        if (req.url.path == '/api/transfer-history') {
          return http.Response(jsonEncode({'items': [{'id': 'th1', 'name': 'Anora', 'outcome': 'completed', 'size': 2000}]}), 200);
        }
        if (req.url.path == '/api/media/offline-pack') {
          return http.Response(jsonEncode({'status': 'ready', 'downloadUrl': '/api/media/offline-pack/m1?maxHeight=720&download=1'}), 200);
        }
        return http.Response(jsonEncode({'running': false, 'total': 2, 'processed': 2, 'deleted': ['SampleDir'], 'freedBytes': 1024}), 200);
      });
      const srv = ServerProfile(id: 's1', name: 'NAS', baseUrl: 'https://nas.example.com');
      final api = CloudTorrentApiClient(profile: srv, httpClient: mock);

      final junk = await api.previewJunk();
      expect(junk['count'], 1);
      await api.cleanJunk(const ['SampleDir']);
      final hist = await api.getTransferHistory();
      expect(hist.first['name'], 'Anora');
      await api.startBatchEnrichSubtitles();
      final pack = await api.requestOfflinePack('m1', maxHeight: 720);
      expect(pack['status'], 'ready');
      expect(hitPaths, containsAll([
        'GET /api/storage/junk-preview',
        'POST /api/storage/junk-clean',
        'GET /api/transfer-history',
        'POST /api/media-library/batch-enrich',
        'POST /api/media/offline-pack',
      ]));
      api.close();
    });
  });
}
