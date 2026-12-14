import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/app_state.dart';
import '../../core/models/management.dart';
import '../../core/utils/formatters.dart';
import '../offline/offline_screen.dart';
import '../servers/server_connect_screen.dart';
import '../subscriptions/subscriptions_screen.dart';
import 'advanced_sheets.dart';

class SettingsScreen extends StatefulWidget {
  const SettingsScreen({super.key, required this.controller});

  final AppController controller;

  @override
  State<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends State<SettingsScreen> {
  NetworkStatusResponse? _network;
  IntegrationsOverviewModel? _integrations;
  bool _refreshingNet = false;
  String? _testingKey;

  @override
  void initState() {
    super.initState();
    unawaited(_loadAll());
  }

  Future<void> _loadAll() async {
    final api = widget.controller.client;
    if (api == null) return;
    final results = await Future.wait([
      api.getNetworkStatus().then<NetworkStatusResponse?>((v) => v).catchError((_) => null),
      api.getIntegrations().then<IntegrationsOverviewModel?>((v) => v).catchError((_) => null),
    ]);
    if (!mounted) return;
    setState(() {
      if (results[0] is NetworkStatusResponse) _network = results[0] as NetworkStatusResponse;
      if (results[1] is IntegrationsOverviewModel) _integrations = results[1] as IntegrationsOverviewModel;
    });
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

  Future<void> _editBandwidthLimits() async {
    final s = AppStrings.of(context);
    final cfg = widget.controller.appState?.config;
    final dlInit = ((cfg?.downloadRateLimit ?? 0) / 1024).round();
    final ulInit = ((cfg?.uploadRateLimit ?? 0) / 1024).round();
    final dlCtrl = TextEditingController(text: '$dlInit');
    final ulCtrl = TextEditingController(text: '$ulInit');
    await showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(s.rateLimit),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              controller: dlCtrl,
              keyboardType: TextInputType.number,
              decoration: InputDecoration(labelText: s.isZh ? '下载限速 (KiB/s，0 = 不限)' : 'Download limit (KiB/s, 0 = unlimited)'),
            ),
            const SizedBox(height: 10),
            TextField(
              controller: ulCtrl,
              keyboardType: TextInputType.number,
              decoration: InputDecoration(labelText: s.isZh ? '上传限速 (KiB/s，0 = 不限)' : 'Upload limit (KiB/s, 0 = unlimited)'),
            ),
          ],
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx), child: Text(s.cancel)),
          FilledButton(
            onPressed: () async {
              final dl = (int.tryParse(dlCtrl.text.trim()) ?? 0).clamp(0, 1048576);
              final ul = (int.tryParse(ulCtrl.text.trim()) ?? 0).clamp(0, 1048576);
              try {
                await widget.controller.client!.updateServerRateLimits(downloadKiB: dl, uploadKiB: ul);
                unawaited(widget.controller.refreshState());
                if (ctx.mounted) Navigator.pop(ctx);
              } catch (e) {
                if (mounted) {
                  ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
                }
              }
            },
            child: Text(s.save),
          ),
        ],
      ),
    );
    dlCtrl.dispose();
    ulCtrl.dispose();
  }

  Future<void> _runTest(String key, Future<String> Function() fn) async {
    setState(() => _testingKey = key);
    try {
      final msg = await fn();
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('$key: $msg')));
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('$key: $e')));
      }
    } finally {
      if (mounted) setState(() => _testingKey = null);
    }
  }

  Future<void> _showDiagnostics() async {
    final s = AppStrings.of(context);
    try {
      final data = await widget.controller.client!.getDiagnostics();
      final pretty = const JsonEncoder.withIndent('  ').convert(data);
      if (!mounted) return;
      await showDialog<void>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: Text(s.isZh ? '脱敏诊断报告' : 'Sanitized Diagnostics'),
          content: SizedBox(
            width: 440,
            height: 360,
            child: SingleChildScrollView(
              child: SelectableText(pretty, style: const TextStyle(fontSize: 11.5, fontFamily: 'monospace')),
            ),
          ),
          actions: [
            TextButton(
              onPressed: () {
                unawaited(Clipboard.setData(ClipboardData(text: pretty)));
                ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.linkCopied)));
              },
              child: Text(s.copyLink),
            ),
            FilledButton(onPressed: () => Navigator.pop(ctx), child: Text(s.close)),
          ],
        ),
      );
    } catch (e) {
      if (mounted) ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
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
    final integ = _integrations;

    return RefreshIndicator(
      color: CinemaColors.accent,
      onRefresh: () async {
        await Future.wait([widget.controller.refreshState(), _loadAll()]);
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
                if (srv != null) ...[
                  const Divider(height: 1),
                  ListTile(
                    dense: true,
                    leading: const Icon(Icons.qr_code_2_rounded, size: 20),
                    title: Text(s.exportPairing),
                    onTap: () {
                      unawaited(Clipboard.setData(ClipboardData(text: srv.toPairingUri().toString())));
                      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.linkCopied)));
                    },
                  ),
                ],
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
                    trailing: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(
                          (rl != null && (rl.downloadRateLimit > 0 || rl.uploadRateLimit > 0))
                              ? '↓ ${rl.downloadRateLimit > 0 ? formatSpeed(rl.downloadRateLimit) : '∞'} · ↑ ${rl.uploadRateLimit > 0 ? formatSpeed(rl.uploadRateLimit) : '∞'}'
                              : s.unlimited,
                        ),
                        const SizedBox(width: 4),
                        const Icon(Icons.edit_outlined, size: 16),
                      ],
                    ),
                    onTap: _editBandwidthLimits,
                  ),
                ],
              ],
            ),
          ),

          const SizedBox(height: 16),

          // Quick Tools: Offline Downloads, Subscriptions & Diagnostics
          Card(
            child: Column(
              children: [
                AnimatedBuilder(
                  animation: widget.controller.offline,
                  builder: (_, _) => ListTile(
                    leading: const Icon(Icons.offline_pin_rounded, color: CinemaColors.success),
                    title: Text(s.offlineDownloads),
                    subtitle: Text(
                      '${widget.controller.offline.completedItems.length} · ${formatBytes(widget.controller.offline.totalBytesUsed)}',
                    ),
                    trailing: const Icon(Icons.chevron_right_rounded),
                    onTap: () {
                      unawaited(
                        Navigator.of(context).push(
                          MaterialPageRoute<void>(
                            builder: (_) => OfflineDownloadsScreen(controller: widget.controller),
                          ),
                        ),
                      );
                    },
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.rss_feed_rounded, color: CinemaColors.accent),
                  title: Text(s.subscriptions),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () {
                    unawaited(
                      Navigator.of(context).push(
                        MaterialPageRoute<void>(
                          builder: (_) => SubscriptionsScreen(controller: widget.controller),
                        ),
                      ),
                    );
                  },
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.group_outlined, color: CinemaColors.accent),
                  title: Text(s.familyProfiles),
                  subtitle: Text(widget.controller.activeProfileId),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () {
                    unawaited(
                      showModalBottomSheet<void>(
                        context: context,
                        isScrollControlled: true,
                        backgroundColor: Theme.of(context).colorScheme.surface,
                        builder: (_) => FamilyProfilesSheet(controller: widget.controller),
                      ),
                    );
                  },
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.storage_rounded, color: CinemaColors.info),
                  title: Text(s.storageGuardian),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () {
                    unawaited(
                      showModalBottomSheet<void>(
                        context: context,
                        isScrollControlled: true,
                        backgroundColor: Theme.of(context).colorScheme.surface,
                        builder: (_) => StorageGuardianSheet(controller: widget.controller),
                      ),
                    );
                  },
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.sync_rounded),
                  title: Text(s.watchSync),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () {
                    unawaited(
                      showModalBottomSheet<void>(
                        context: context,
                        isScrollControlled: true,
                        backgroundColor: Theme.of(context).colorScheme.surface,
                        builder: (_) => WatchSyncSheet(controller: widget.controller),
                      ),
                    );
                  },
                ),
                const Divider(height: 1),
                SwitchListTile(
                  secondary: const Icon(Icons.wifi_lock_rounded),
                  title: Text(s.wifiOnlyOfflineLabel),
                  value: widget.controller.playerPrefs.wifiOnlyOffline,
                  onChanged: (v) => unawaited(
                    widget.controller.updatePlayerPrefs(widget.controller.playerPrefs.copyWith(wifiOnlyOffline: v)),
                  ),
                ),
                const Divider(height: 1),
                SwitchListTile(
                  secondary: const Icon(Icons.signal_cellular_alt_rounded),
                  title: Text(s.warnCellularLabel),
                  value: widget.controller.playerPrefs.warnCellularOriginal,
                  onChanged: (v) => unawaited(
                    widget.controller.updatePlayerPrefs(widget.controller.playerPrefs.copyWith(warnCellularOriginal: v)),
                  ),
                ),
                const Divider(height: 1),
                SwitchListTile(
                  secondary: const Icon(Icons.auto_delete_outlined),
                  title: Text(s.smartCleanupLabel),
                  value: widget.controller.playerPrefs.smartDeleteWatchedOffline,
                  onChanged: (v) => unawaited(
                    widget.controller.updatePlayerPrefs(widget.controller.playerPrefs.copyWith(smartDeleteWatchedOffline: v)),
                  ),
                ),
                const Divider(height: 1),
                SwitchListTile(
                  secondary: const Icon(Icons.fingerprint_rounded),
                  title: Text(s.biometricLock),
                  value: widget.controller.playerPrefs.biometricLockEnabled,
                  onChanged: (v) => unawaited(
                    widget.controller.updatePlayerPrefs(widget.controller.playerPrefs.copyWith(biometricLockEnabled: v)),
                  ),
                ),
                const Divider(height: 1),
                SwitchListTile(
                  secondary: const Icon(Icons.tv_rounded),
                  title: Text(s.tvFocusModeLabel),
                  value: widget.controller.playerPrefs.tvFocusMode,
                  onChanged: (v) => unawaited(
                    widget.controller.updatePlayerPrefs(widget.controller.playerPrefs.copyWith(tvFocusMode: v)),
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.hub_outlined, color: CinemaColors.info),
                  title: Text(s.fleetNodes),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () {
                    unawaited(
                      showModalBottomSheet<void>(
                        context: context,
                        isScrollControlled: true,
                        backgroundColor: Theme.of(context).colorScheme.surface,
                        builder: (_) => FleetNodesSheet(controller: widget.controller),
                      ),
                    );
                  },
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.history_rounded),
                  title: Text(s.transferHistory),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () {
                    unawaited(
                      showModalBottomSheet<void>(
                        context: context,
                        isScrollControlled: true,
                        backgroundColor: Theme.of(context).colorScheme.surface,
                        builder: (_) => TransferHistorySheet(controller: widget.controller),
                      ),
                    );
                  },
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.subtitles_outlined, color: CinemaColors.accent),
                  title: Text(s.batchFillSubtitles),
                  trailing: const Icon(Icons.play_arrow_rounded),
                  onTap: () async {
                    final messenger = ScaffoldMessenger.of(context);
                    try {
                      final st = await widget.controller.client!.startBatchEnrichSubtitles();
                      if (!context.mounted) return;
                      messenger.showSnackBar(
                        SnackBar(content: Text('${s.batchFillSubtitles}: ${st['processed']}/${st['total']}')),
                      );
                    } catch (e) {
                      if (context.mounted) messenger.showSnackBar(SnackBar(content: Text(e.toString())));
                    }
                  },
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.security_rounded),
                  title: Text(s.securityAuditLog),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () {
                    unawaited(
                      showModalBottomSheet<void>(
                        context: context,
                        isScrollControlled: true,
                        backgroundColor: Theme.of(context).colorScheme.surface,
                        builder: (_) => SecurityAuditSheet(controller: widget.controller),
                      ),
                    );
                  },
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.system_update_outlined),
                  title: Text(s.checkAppUpdates),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () async {
                    final messenger = ScaffoldMessenger.of(context);
                    final rel = await widget.controller.client!.checkLatestAppRelease();
                    if (!context.mounted) return;
                    final tag = rel?['tag_name']?.toString();
                    messenger.showSnackBar(
                      SnackBar(
                        content: Text(
                          tag != null
                              ? (s.isZh ? '最新 GitHub 发布版本：$tag' : 'Latest GitHub release: $tag')
                              : (s.isZh ? '暂无法连接 GitHub Releases' : 'Could not reach GitHub Releases'),
                        ),
                      ),
                    );
                  },
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.health_and_safety_outlined),
                  title: Text(s.isZh ? '查看脱敏诊断报告' : 'View sanitized diagnostics'),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: _showDiagnostics,
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.cleaning_services_outlined),
                  title: Text(s.clearCache),
                  onTap: () {
                    PaintingBinding.instance.imageCache.clear();
                    PaintingBinding.instance.imageCache.clearLiveImages();
                    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.cacheCleared)));
                  },
                ),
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
                          _KeyVal('Indexers', '${_network!.providersHealthy} / ${_network!.providersTotal} healthy'),
                        ],
                      ],
                    ),
            ),
          ),

          if (integ != null) ...[
            const SizedBox(height: 20),
            Text(s.isZh ? '集成、代理与推送测试' : 'Integrations, Proxy & Notifications', style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
            const SizedBox(height: 8),
            Card(
              child: Column(
                children: [
                  _IntegrationRow(
                    title: 'TMDB',
                    configured: integ.tmdb.configured,
                    busy: _testingKey == 'tmdb',
                    onTest: () => unawaited(_runTest('tmdb', () => widget.controller.client!.testIntegration('tmdb'))),
                  ),
                  const Divider(height: 1),
                  _IntegrationRow(
                    title: 'ASSRT / OpenSubtitles',
                    configured: integ.assrt.configured || integ.openSubtitles.configured,
                    busy: _testingKey == 'assrt',
                    onTest: () => unawaited(_runTest('assrt', () => widget.controller.client!.testIntegration('assrt'))),
                  ),
                  const Divider(height: 1),
                  _IntegrationRow(
                    title: s.isZh ? '出站代理' : 'Outbound Proxy',
                    configured: integ.outboundProxy.configured,
                    busy: _testingKey == 'proxy',
                    onTest: () => unawaited(_runTest('proxy', () => widget.controller.client!.testIntegration('proxy'))),
                  ),
                  const Divider(height: 1),
                  _IntegrationRow(
                    title: s.isZh ? '消息推送通知' : 'Push Notifications',
                    configured: integ.notificationsEnabled,
                    busy: _testingKey == 'notifications',
                    onTest: () => unawaited(_runTest('notifications', () => widget.controller.client!.testNotifications())),
                  ),
                ],
              ),
            ),
          ],

          const SizedBox(height: 20),

          // Appearance, Language & Default Player Quality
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
                  const SizedBox(height: 16),
                  Text(s.quality, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                  const SizedBox(height: 8),
                  SegmentedButton<int>(
                    segments: const [
                      ButtonSegment(value: 0, label: Text('Orig')),
                      ButtonSegment(value: 1080, label: Text('1080p')),
                      ButtonSegment(value: 720, label: Text('720p')),
                      ButtonSegment(value: 480, label: Text('480p')),
                    ],
                    selected: {widget.controller.playerPrefs.defaultQuality},
                    onSelectionChanged: (sel) => unawaited(
                      widget.controller.updatePlayerPrefs(
                        widget.controller.playerPrefs.copyWith(defaultQuality: sel.first),
                      ),
                    ),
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

class _IntegrationRow extends StatelessWidget {
  const _IntegrationRow({
    required this.title,
    required this.configured,
    required this.busy,
    required this.onTest,
  });

  final String title;
  final bool configured;
  final bool busy;
  final VoidCallback onTest;

  @override
  Widget build(BuildContext context) {
    return ListTile(
      dense: true,
      leading: Icon(
        Icons.circle,
        size: 10,
        color: configured ? CinemaColors.success : Colors.grey,
      ),
      title: Text(title, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13.5)),
      trailing: TextButton(
        onPressed: busy ? null : onTest,
        child: busy
            ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2))
            : const Text('Test'),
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
