import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:cloud_torrent_mobile/app/app.dart';
import 'package:cloud_torrent_mobile/app/app_controller.dart';
import 'package:cloud_torrent_mobile/core/models/server_profile.dart';
import 'package:cloud_torrent_mobile/core/network/api_client.dart';
import 'package:cloud_torrent_mobile/core/offline/offline_manager.dart';
import 'package:cloud_torrent_mobile/core/storage/server_store.dart';

void main() {
  group('Mobile Security Hardening (#3, #6, #12, Bearer/Pairing)', () {
    test('verifyProfilePin stores signed token and sends X-Profile-Token header', () async {
      String? observedProfileToken;
      String? observedProfileId;
      final mockHttp = MockClient((req) async {
        if (req.url.path == '/api/profiles/p_admin/verify') {
          return http.Response(
            jsonEncode({'ok': true, 'token': 'signed_profile_tok_abc'}),
            200,
          );
        }
        observedProfileToken = req.headers['X-Profile-Token'];
        observedProfileId = req.headers['X-Profile-Id'];
        return http.Response(
          jsonEncode({'Stats': {'Title': 'NAS', 'Version': '0.1.121'}, 'Torrents': <String, dynamic>{}}),
          200,
        );
      });

      const srv = ServerProfile(id: 'nas', name: 'NAS', baseUrl: 'https://nas.example.com');
      final client = CloudTorrentApiClient(profile: srv, httpClient: mockHttp);
      final ok = await client.verifyProfilePin('p_admin', '9876');
      expect(ok, isTrue);

      await client.getState();
      expect(observedProfileId, 'p_admin');
      expect(observedProfileToken, 'signed_profile_tok_abc');
      client.close();
    });

    test('isInsecurePublicHttpUrl flags public cleartext HTTP while allowing HTTPS and RFC1918 LAN', () {
      expect(CloudTorrentApp.isInsecurePublicHttpUrl('http://nas.example.com:3000'), isTrue);
      expect(CloudTorrentApp.isInsecurePublicHttpUrl('http://203.0.113.10:3000'), isTrue);
      expect(CloudTorrentApp.isInsecurePublicHttpUrl('https://nas.example.com'), isFalse);
      expect(CloudTorrentApp.isInsecurePublicHttpUrl('http://192.168.1.50:3000'), isFalse);
      expect(CloudTorrentApp.isInsecurePublicHttpUrl('http://10.0.0.5:3000'), isFalse);
      expect(CloudTorrentApp.isInsecurePublicHttpUrl('http://172.16.4.2:3000'), isFalse);
      expect(CloudTorrentApp.isInsecurePublicHttpUrl('http://localhost:3000'), isFalse);
      expect(CloudTorrentApp.isInsecurePublicHttpUrl('http://home-nas.local:3000'), isFalse);
    });

    test('ServerProfile supports Bearer token, custom proxy headers, and 60s pairing code exchange', () async {
      const pairingUri =
          'cloudtorrent://connect?url=https%3A%2F%2Fcinema.example.com&lan=http%3A%2F%2F192.168.1.10%3A3000&name=Home&code=onetimecode123456';
      final parsed = ServerProfile.tryParsePairingUri(pairingUri);
      expect(parsed, isNotNull);
      expect(parsed!.pairingCode, 'onetimecode123456');
      expect(parsed.toJson().containsKey('pairingCode'), isFalse);

      String? observedAuth;
      final mockHttp = MockClient((req) async {
        if (req.url.path == '/api/auth/device/exchange') {
          final body = jsonDecode(req.body) as Map<String, dynamic>;
          expect(body['code'], 'onetimecode123456');
          return http.Response(jsonEncode({'ok': true, 'token': 'ct_dev_abc.secret999'}), 200);
        }
        observedAuth = req.headers['Authorization'];
        return http.Response(
          jsonEncode({'Stats': {'Title': 'Home', 'Version': '0.1.122'}, 'Torrents': <String, dynamic>{}}),
          200,
        );
      });

      final ctrl = AppController(
        store: InMemoryServerStore(),
        clientFactory: (p) => CloudTorrentApiClient(profile: p, httpClient: mockHttp),
        offlineManager: OfflineDownloadManager(enabled: false),
        enablePolling: false,
      );
      final resolved = await ctrl.resolvePairingProfile(parsed);
      expect(resolved.bearerToken, 'ct_dev_abc.secret999');
      expect(resolved.pairingCode, isEmpty);
      expect(resolved.authHeaders['Authorization'], 'Bearer ct_dev_abc.secret999');

      final withProxyHeaders = resolved.copyWith(
        customHeaders: const {'CF-Access-Client-Id': 'cf-id', 'CF-Access-Client-Secret': 'cf-sec'},
      );
      final roundTrip = ServerProfile.fromJson(withProxyHeaders.toJson());
      expect(roundTrip.bearerToken, 'ct_dev_abc.secret999');
      expect(roundTrip.authHeaders['CF-Access-Client-Id'], 'cf-id');

      await ctrl.testServer(resolved);
      expect(observedAuth, 'Bearer ct_dev_abc.secret999');
      ctrl.dispose();
    });
  });
}
