import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/app_state.dart';
import '../../core/utils/formatters.dart';
import '../servers/server_connect_screen.dart';

class SettingsScreen extends StatefulWidget {
  const SettingsScreen({super.key, required this.controller});

  final AppController controller;

  @override
  State<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends State<SettingsScreen> {
  NetworkStatusResponse? _network;
  bool _refreshingNet = false;

  @override
  void initState() {
    super.initState();
    unawaited(_loadNetwork());
  }

  Future<void> _loadNetwork() async {
    final api = widget.controller.client;
    if (api == null) return;
    try {
      final net = await api.getNetworkStatus();
      if (mounted) setState(() => _network = net);
    } catch (_) {}
  }

  Future<void> _triggerRefreshNetwork() async {
    final api = widget.controller.client;
    if (api == null) return;
    setState(() => _refreshingNet = true);
    try {
      final net = await api.refreshNetwork();
      if (mounted) setState(() => _network = net);
      unawaited(widget.controller.refreshState());
    } finally {
      if (mounted) setState(() => _refreshingNet = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);
    final srv = widget.controller.activeServer;
    final state = widget.controller.appState;
    final p2p = _network?.p2p ?? state?.p2p;
    final rl = _network?.rateLimit ?? state?.rateLimit;

    return RefreshIndicator(
      color: CinemaColors.accent,
      onRefresh: () async {
        await Future.wait([widget.controller.refreshState(), _loadNetwork()]);
      },
      child: ListView(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
        children: [
          // Active Server card
          Text(s.serverInfo, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
          const SizedBox(height: 8),
          Card(
            child: Column(
              children: [
                ListTile(
                  leading: const Icon(Icons.dns_rounded, color: CinemaColors.accent),
                  title: Text(srv?.name ?? 'Cloud Torrent', style: const TextStyle(fontWeight: FontWeight.w700)),
                  subtitle: Text(srv?.baseUrl ?? ''),
                  trailing: FilledButton.tonal(
                    onPressed: () {
                      unawaited(
                        Navigator.of(context).push(
                          MaterialPageRoute<void>(
                            builder: (_) => ServerConnectScreen(
                              controller: widget.controller,
                              allowDismiss: true,
                            ),
                          ),
                        ),
                      );
                    },
                    child: Text(s.switchServer),
                  ),
                ),
                if (state != null) ...[
                  const Divider(height: 1),
                  ListTile(
                    dense: true,
                    title: Text(s.version),
                    trailing: Text('v${state.version} (Go ${state.runtime})'),
                  ),
                  ListTile(
                    dense: true,
                    title: Text(s.diskFree),
                    trailing: Text(
                      state.diskTotal > 0
                          ? '${formatBytes(state.diskFree)} / ${formatBytes(state.diskTotal)}'
                          : formatBytes(state.diskFree),
                    ),
                  ),
                  ListTile(
                    dense: true,
                    title: Text(s.rateLimit),
                    trailing: Text(
                      (rl != null && (rl.downloadRateLimit > 0 || rl.uploadRateLimit > 0))
                          ? '↓ ${rl.downloadRateLimit} / ↑ ${rl.uploadRateLimit} KiB/s'
                          : s.unlimited,
                    ),
                  ),
                ],
              ],
            ),
          ),

          const SizedBox(height: 20),

          // P2P Network Health
          Row(
            children: [
              Expanded(
                child: Text(s.p2pNetworkStatus, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
              ),
              TextButton.icon(
                onPressed: _refreshingNet ? null : _triggerRefreshNetwork,
                icon: _refreshingNet
                    ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2))
                    : const Icon(Icons.refresh_rounded, size: 18),
                label: Text(s.refreshNetwork),
              ),
            ],
          ),
          Card(
            child: Padding(
              padding: const EdgeInsets.all(14),
              child: p2p == null
                  ? const Center(child: Padding(padding: EdgeInsets.all(12), child: CircularProgressIndicator(strokeWidth: 2)))
                  : Column(
                      children: [
                        _KeyVal('BitTorrent DHT', '${p2p.btDhtNodesLive} live · ${p2p.btDhtNodesCached} cached (:${p2p.btPort})'),
                        const Divider(height: 16),
                        _KeyVal(
                          'eD2K Server',
                          '${p2p.ed2kHighId ? s.highId : s.lowId} · ${p2p.ed2kServersHealthy}/${p2p.ed2kServersTotal} (:${p2p.ed2kTcpPort})',
                        ),
                        const Divider(height: 16),
                        _KeyVal(
                          'KAD v2 UDP DHT',
                          '${p2p.kadContacts} contacts · ${p2p.kadVerified} verified (:${p2p.kadUdpPort})',
                        ),
                        if (_network != null && _network!.providersTotal > 0) ...[
                          const Divider(height: 16),
                          _KeyVal(
                            'Indexers',
                            '${_network!.providersHealthy} / ${_network!.providersTotal} healthy',
                          ),
                        ],
                      ],
                    ),
            ),
          ),

          const SizedBox(height: 20),

          // Appearance & Language
          Text(s.appearance, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
          const SizedBox(height: 8),
          Card(
            child: Padding(
              padding: const EdgeInsets.all(14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(s.themeMode, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                  const SizedBox(height: 8),
                  SegmentedButton<ThemeMode>(
                    segments: [
                      ButtonSegment(value: ThemeMode.dark, label: Text(s.themeDark)),
                      ButtonSegment(value: ThemeMode.light, label: Text(s.themeLight)),
                      ButtonSegment(value: ThemeMode.system, label: Text(s.themeSystem)),
                    ],
                    selected: {widget.controller.themeMode},
                    onSelectionChanged: (sel) => unawaited(widget.controller.setThemeMode(sel.first)),
                  ),
                  const SizedBox(height: 16),
                  Text(s.language, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                  const SizedBox(height: 8),
                  SegmentedButton<String>(
                    segments: [
                      ButtonSegment(value: '', label: Text(s.languageAuto)),
                      const ButtonSegment(value: 'zh', label: Text('简体中文')),
                      const ButtonSegment(value: 'en', label: Text('English')),
                    ],
                    selected: {widget.controller.locale?.languageCode ?? ''},
                    onSelectionChanged: (sel) {
                      final code = sel.first;
                      unawaited(widget.controller.setLocaleCode(code.isEmpty ? null : code));
                    },
                  ),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _KeyVal extends StatelessWidget {
  const _KeyVal(this.k, this.v);

  final String k;
  final String v;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        Expanded(child: Text(k, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13))),
        Flexible(
          child: Text(
            v,
            textAlign: TextAlign.end,
            style: TextStyle(
              fontSize: 12.5,
              color: Theme.of(context).colorScheme.onSurface.withValues(alpha: 0.78),
              fontFeatures: const [FontFeature.tabularFigures()],
            ),
          ),
        ),
      ],
    );
  }
}
