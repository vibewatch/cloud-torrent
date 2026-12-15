import 'package:cloud_torrent_mobile/app/theme.dart';
import 'package:cloud_torrent_mobile/core/models/app_state.dart';
import 'package:cloud_torrent_mobile/core/models/catalog.dart';
import 'package:cloud_torrent_mobile/core/models/media.dart';
import 'package:cloud_torrent_mobile/core/models/search.dart';
import 'package:cloud_torrent_mobile/core/models/server_profile.dart';
import 'package:cloud_torrent_mobile/core/utils/formatters.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  group('Formatters', () {
    test('formatBytes and formatSpeed format binary units accurately', () {
      expect(formatBytes(0), '0 B');
      expect(formatBytes(1024), '1.00 KiB');
      expect(formatBytes(15 * 1024 * 1024), '15.0 MiB');
      expect(formatBytes(250 * 1024 * 1024 * 1024), '250 GiB');
      expect(formatSpeed(2048), '2.00 KiB/s');
    });

    test('formatDuration, formatEta, and formatEpisodeCode', () {
      expect(formatDuration(75), '1:15');
      expect(formatDuration(3665), '1:01:05');
      expect(formatEta(45), '45s');
      expect(formatEta(3900), '1h 5m');
      expect(formatEpisodeCode(2, 5), 'S02E05');
      expect(formatEpisodeCode(null, null), '');
    });

    test('normalizeServerUrl strips trailing slashes and credentials', () {
      expect(normalizeServerUrl('media.example.com/'), 'https://media.example.com');
      expect(normalizeServerUrl('http://user:pass@192.168.1.50:3000///'), 'http://192.168.1.50:3000');
      expect(normalizeServerUrl('ftp://invalid.host'), isNull);
      expect(normalizeServerUrl(''), isNull);
    });
  });

  group('ServerProfile', () {
    test('generates Basic auth headers and resolves URIs safely', () {
      const srv = ServerProfile(
        id: 'home',
        name: 'Home NAS',
        baseUrl: 'https://nas.example.com/',
        username: 'admin',
        password: 'secret',
      );
      expect(srv.hasAuth, isTrue);
      expect(srv.authHeaders['Authorization'], 'Basic YWRtaW46c2VjcmV0');
      expect(
        srv.resolveUri('/api/media/info', {'itemId': 'abc123'}).toString(),
        'https://nas.example.com/api/media/info?itemId=abc123',
      );
    });
  });

  group('Backend v0.1.86 JSON models', () {
    test('parses AppStateModel including Torrents, P2P, and RateLimit', () {
      final state = AppStateModel.fromJson({
        'Stats': {
          'Title': 'Home Cinema',
          'Version': '0.1.86',
          'Runtime': '1.26.5',
          'System': {'diskFree': 10737418240, 'diskTotal': 107374182400},
        },
        'Media': {'Available': true},
        'Health': {'Warnings': <String>[]},
        'P2P': {
          'btPort': 50007,
          'btDhtNodesLive': 120,
          'ed2kTcpPort': 50008,
          'ed2kHighId': true,
          'ed2kServersHealthy': 3,
          'ed2kServersTotal': 5,
          'kadUdpPort': 50008,
          'kadContacts': 48,
          'kadVerified': 31,
        },
        'RateLimit': {
          'scheduled': true,
          'active': true,
          'window': '23:00-07:00',
          'downloadRateLimit': 5120,
          'uploadRateLimit': 1024,
        },
        'Torrents': {
          'abc': {
            'InfoHash': 'abc',
            'Protocol': 'ed2k',
            'Name': 'Dune.Part.Two.2024.mkv',
            'Started': true,
            'Percent': 42.5,
            'Size': 4000000000,
            'Downloaded': 1700000000,
            'DownloadRate': 2500000,
            'ActivePeers': 7,
          },
        },
      });

      expect(state.version, '0.1.86');
      expect(state.mediaAvailable, isTrue);
      expect(state.p2p.ed2kHighId, isTrue);
      expect(state.p2p.kadUdpPort, 50008);
      expect(state.rateLimit.downloadRateLimit, 5120);
      expect(state.torrents.length, 1);
      expect(state.torrents.first.protocol, 'ed2k');
      expect(state.torrents.first.percent, 42.5);
    });

    test('parses MediaLibraryResponse, MediaInfo, and WatchHistoryItem', () {
      final resp = MediaLibraryResponse.fromJson({
        'locations': [
          {'id': 'loc1', 'name': 'Cinema NAS'},
        ],
        'items': [
          {
            'id': 'item1',
            'fileName': 'Dune.Part.Two.2024.2160p.mkv',
            'size': 21474836480,
            'libraryCategory': 'movie',
            'organization': {'category': 'movie', 'title': 'Dune: Part Two', 'year': 2024, 'resolution': '2160p'},
            'previewCount': 12,
            'previewThumbnail': '/api/media-library/item1/previews/1',
            'catalog': {
              'id': 'tt15239678',
              'kind': 'movie',
              'name': '沙丘2',
              'year': 2024,
              'rating': 8.6,
              'poster': '/api/movies/poster?id=tt15239678&kind=movie',
            },
          },
        ],
      });

      expect(resp.locations.single.name, 'Cinema NAS');
      final item = resp.items.single;
      expect(item.displayTitle, '沙丘2');
      expect(item.effectiveCategory, 'movie');
      expect(item.posterPath, '/api/movies/poster?id=tt15239678&kind=movie');

      final history = WatchHistoryItem.fromJson({
        'key': 'item:item1',
        'itemId': 'item1',
        'title': '沙丘2',
        'position': 1800,
        'duration': 9960,
        'favorite': true,
        'updatedAt': 1730000000,
      });
      expect(history.isInProgress, isTrue);
      expect(history.favorite, isTrue);
      expect(history.progressFraction, closeTo(0.1807, 0.001));
    });

    test('parses SearchResponseModel and distinguishes BT vs eD2K/KAD results', () {
      final resp = SearchResponseModel.fromJson({
        'more': true,
        'results': [
          {
            'name': 'Ubuntu 24.04 ISO',
            'provider': '1337x',
            'protocol': 'bittorrent',
            'magnet': 'magnet:?xt=urn:btih:1234',
            'size': 5000000000,
            'seeders': 42,
          },
          {
            'name': 'Classic Film.mkv',
            'provider': 'eD2K Network',
            'protocol': 'ed2k',
            'ed2k': 'ed2k://|file|Classic.mkv|1024|AABBCC|/',
            'size': 1024,
            'completeSources': 12,
          },
        ],
      });
      expect(resp.more, isTrue);
      expect(resp.results[0].isBitTorrent, isTrue);
      expect(resp.results[0].isP2pEd2k, isFalse);
      expect(resp.results[1].isP2pEd2k, isTrue);
      expect(resp.results[1].healthCount, 12);
    });

    test('parses MovieTorrent Chinese subtitle flag', () {
      final t = MovieTorrent.fromJson({
        'name': 'Film.2026.2160p.WEB-DL.mkv',
        'magnet': 'magnet:?xt=urn:btih:deadbeef',
        'quality': '2160p',
        'subtitles': '中英双字',
        'seeders': 99,
      });
      expect(t.hasChineseSub, isTrue);
      expect(t.bestLink, startsWith('magnet:'));
    });

    test('CinemaColors and AppRadius match Web tokens.css parity (#59)', () {
      expect(CinemaColors.accent.toARGB32(), 0xFFE50914);
      expect(CinemaColors.darkBg.toARGB32(), 0xFF0B0B0D);
      expect(CinemaColors.darkSurface.toARGB32(), 0xFF17171B);
      expect(CinemaColors.darkBorder.toARGB32(), 0xFF303036);
      expect(CinemaColors.success.toARGB32(), 0xFF55CFA1);
      expect(CinemaColors.warning.toARGB32(), 0xFFF29C38);
      expect(AppRadius.small, 4.0);
      expect(AppRadius.item, 6.0);
      expect(AppRadius.control, 8.0);
      expect(AppRadius.panel, 12.0);
      expect(AppRadius.dialog, 16.0);
      final dark = buildCinemaDarkTheme();
      expect(dark.scaffoldBackgroundColor, CinemaColors.darkBg);
      expect(dark.colorScheme.primary, CinemaColors.accent);
    });
  });
}
