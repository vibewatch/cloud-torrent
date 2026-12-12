import 'dart:convert';

import 'package:cloud_torrent_mobile/core/models/server_profile.dart';
import 'package:cloud_torrent_mobile/core/network/api_client.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  const profile = ServerProfile(
    id: 'srv1',
    name: 'Test Server',
    baseUrl: 'https://cinema.example.com',
    username: 'alice',
    password: 'pw',
  );

  test('sends Basic Auth header and parses /api/state', () async {
    String? capturedAuth;
    Uri? capturedUri;

    final mock = MockClient((req) async {
      capturedAuth = req.headers['Authorization'];
      capturedUri = req.url;
      return http.Response(
        jsonEncode({
          'Stats': {'Title': 'Cinema', 'Version': '0.1.86', 'Runtime': '1.26.5'},
          'Torrents': <String, dynamic>{},
          'Config': {'IncomingPort': 50007},
          'Media': {'Available': true},
        }),
        200,
      );
    });

    final api = CloudTorrentApiClient(profile: profile, httpClient: mock);
    final state = await api.getState();

    expect(capturedUri.toString(), 'https://cinema.example.com/api/state');
    expect(capturedAuth, profile.authHeaders['Authorization']);
    expect(state.version, '0.1.86');
    expect(state.title, 'Cinema');
  });

  test('throws ApiException with isUnauthorized on 401', () async {
    final mock = MockClient((_) async => http.Response('Authentication required', 401));
    final api = CloudTorrentApiClient(profile: profile, httpClient: mock);

    expect(
      api.getState,
      throwsA(
        isA<ApiException>()
            .having((e) => e.statusCode, 'statusCode', 401)
            .having((e) => e.isUnauthorized, 'isUnauthorized', isTrue),
      ),
    );
  });

  test('posts watch history and saves online subtitle with expected JSON payloads', () async {
    final requests = <(String method, String path, String body)>[];
    final mock = MockClient((req) async {
      requests.add((req.method, req.url.path, req.body));
      return http.Response(jsonEncode({'ok': true}), 200);
    });
    final api = CloudTorrentApiClient(profile: profile, httpClient: mock);

    await api.upsertWatchHistory(
      key: 'item:id1',
      itemId: 'id1',
      title: 'Interstellar',
      position: 120.5,
      duration: 9000,
      favorite: true,
    );
    await api.saveOnlineSubtitle(token: 'tok_abc', itemId: 'id1', language: 'zh');
    await api.controlTorrent('stop', 'hash123');
    await api.addUrl('magnet:?xt=urn:btih:1234');

    expect(requests.length, 4);
    expect(requests[0].$2, '/api/watch-history');
    expect(jsonDecode(requests[0].$3)['position'], 120.5);
    expect(requests[1].$2, '/api/subtitles/save');
    expect(jsonDecode(requests[1].$3)['id'], 'tok_abc');
    expect(requests[2].$2, '/api/torrent');
    expect(requests[2].$3, 'stop:hash123');
    expect(requests[3].$2, '/api/url');
    expect(requests[3].$3, 'magnet:?xt=urn:btih:1234');
  });
}
