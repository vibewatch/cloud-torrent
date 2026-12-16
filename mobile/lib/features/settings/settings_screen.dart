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

  Widget _sectionLabel(ThemeData theme, String text) {
    return Padding(
      padding: const EdgeInsets.only(left: 4, bottom: 8),
      child: Text(
        text,
        style: theme.textTheme.labelMedium?.copyWith(
          fontWeight: FontWeight.w700,
          letterSpacing: 0.4,
          color: theme.colorScheme.onSurface.withValues(alpha: 0.65),
        ),
      ),
    );
  }

  void _openSubPage(Widget page) {
    unawaited(
      Navigator.of(context).push(
        MaterialPageRoute<void>(builder: (_) => page),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);
    final srv = widget.controller.activeServer;
    final state = widget.controller.appState;
    final p2p = _network?.p2p ?? state?.p2p;
    final rl = _network?.rateLimit ?? state?.rateLimit;
    final prefs = widget.controller.playerPrefs;

    final qualityLabel = prefs.defaultQuality == 0 ? (s.isZh ? '原画' : 'Original') : '${prefs.defaultQuality}p';
    final rateLabel = (rl != null && (rl.downloadRateLimit > 0 || rl.uploadRateLimit > 0))
        ? '↓ ${rl.downloadRateLimit > 0 ? formatSpeed(rl.downloadRateLimit) : '∞'}'
        : s.unlimited;
    final diskLabel = state != null ? formatBytes(state.diskFree) : '—';
    final p2pSummary = p2p == null
        ? (s.isZh ? '检测中…' : 'Checking…')
        : 'DHT ${p2p.btDhtNodesLive} · eD2K ${p2p.ed2kHighId ? s.highId : s.lowId}';
    final langCode = widget.controller.locale?.languageCode ?? '';
    final langSummary = langCode == 'zh'
        ? '简体中文'
        : langCode == 'en'
            ? 'English'
            : s.languageAuto;
    final themeSummary = widget.controller.themeMode == ThemeMode.dark
        ? s.themeDark
        : widget.controller.themeMode == ThemeMode.light
            ? s.themeLight
            : s.themeSystem;

    return RefreshIndicator(
      color: CinemaColors.accent,
      onRefresh: () async {
        await Future.wait([widget.controller.refreshState(), _loadAll()]);
      },
      child: ListView(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
        children: [
          // Hero Server & Active Profile Card
          Card(
            child: Column(
              children: [
                ListTile(
                  leading: const CircleAvatar(
                    backgroundColor: CinemaColors.accent,
                    foregroundColor: Colors.white,
                    child: Icon(Icons.dns_rounded, size: 20),
                  ),
                  title: Text(srv?.name ?? 'Cloud Torrent', style: const TextStyle(fontWeight: FontWeight.w700)),
                  subtitle: Text(
                    state != null
                        ? '${srv?.baseUrl ?? ''} · v${state.version}'
                        : (srv?.baseUrl ?? ''),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  trailing: FilledButton.tonal(
                    onPressed: () => _openSubPage(
                      ServerConnectScreen(controller: widget.controller, allowDismiss: true),
                    ),
                    child: Text(s.switchServer),
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  dense: true,
                  leading: const Icon(Icons.group_outlined, size: 20, color: CinemaColors.accent),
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
                if (srv != null) ...[
                  const Divider(height: 1),
                  ListTile(
                    dense: true,
                    leading: const Icon(Icons.qr_code_2_rounded, size: 20),
                    title: Text(s.exportPairing),
                    trailing: const Icon(Icons.copy_rounded, size: 18),
                    onTap: () {
                      unawaited(Clipboard.setData(ClipboardData(text: srv.toPairingUri().toString())));
                      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.linkCopied)));
                    },
                  ),
                ],
              ],
            ),
          ),

          const SizedBox(height: 18),
          _sectionLabel(theme, s.isZh ? '观影与存储' : 'PLAYBACK & STORAGE'),
          Card(
            child: Column(
              children: [
                AnimatedBuilder(
                  animation: widget.controller.offline,
                  builder: (_, _) => ListTile(
                    leading: const Icon(Icons.play_circle_outline_rounded, color: CinemaColors.accent),
                    title: Text(s.isZh ? '播放与离线缓存' : 'Playback & Offline'),
                    subtitle: Text(
                      '$qualityLabel · ${prefs.wifiOnlyOffline ? (s.isZh ? '仅 Wi-Fi 缓存' : 'Wi-Fi only') : (s.isZh ? '不限网络' : 'Any network')} · ${widget.controller.offline.completedItems.length} ${s.isZh ? '部离线' : 'offline'}',
                    ),
                    trailing: const Icon(Icons.chevron_right_rounded),
                    onTap: () => _openSubPage(
                      _PlaybackOfflineSettingsPage(controller: widget.controller),
                    ),
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.storage_rounded, color: CinemaColors.info),
                  title: Text(s.isZh ? '存储管家、限速与历史' : 'Storage, Bandwidth & History'),
                  subtitle: Text('$diskLabel ${s.isZh ? '可用' : 'free'} · $rateLabel'),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => _openSubPage(
                    _StorageBandwidthSettingsPage(
                      controller: widget.controller,
                      rateLabel: rateLabel,
                      diskLabel: state != null && state.diskTotal > 0
                          ? '${formatBytes(state.diskFree)} / ${formatBytes(state.diskTotal)}'
                          : diskLabel,
                      onEditRateLimits: _editBandwidthLimits,
                    ),
                  ),
                ),
              ],
            ),
          ),

          const SizedBox(height: 18),
          _sectionLabel(theme, s.isZh ? '自动化与生态协同' : 'AUTOMATION & ECOSYSTEM'),
          Card(
            child: Column(
              children: [
                ListTile(
                  leading: const Icon(Icons.rss_feed_rounded, color: CinemaColors.accent),
                  title: Text(s.isZh ? '订阅、同步与多机集群' : 'Subscriptions, Sync & Fleet'),
                  subtitle: Text('${s.subscriptions} · ${s.watchSync} · ${s.fleetNodes}'),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => _openSubPage(
                    _EcosystemSettingsPage(controller: widget.controller),
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.lan_outlined, color: CinemaColors.success),
                  title: Text(s.isZh ? '网络健康与集成测试' : 'Network Health & Integrations'),
                  subtitle: Text(p2pSummary),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => _openSubPage(
                    _NetworkIntegrationsSettingsPage(
                      controller: widget.controller,
                      network: _network,
                      integrations: _integrations,
                      refreshingNet: _refreshingNet,
                      testingKey: _testingKey,
                      onRefreshNetwork: _triggerRefreshNetwork,
                      onRunTest: _runTest,
                    ),
                  ),
                ),
              ],
            ),
          ),

          const SizedBox(height: 18),
          _sectionLabel(theme, s.isZh ? '偏好、安全与系统' : 'PREFERENCES, SECURITY & SYSTEM'),
          Card(
            child: Column(
              children: [
                ListTile(
                  leading: const Icon(Icons.palette_outlined),
                  title: Text(s.appearance),
                  subtitle: Text('$themeSummary · $langSummary'),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => _openSubPage(
                    _AppearanceSettingsPage(controller: widget.controller),
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.security_rounded),
                  title: Text(s.isZh ? '隐私安全与系统诊断' : 'Security & Diagnostics'),
                  subtitle: Text(
                    prefs.biometricLockEnabled
                        ? (s.isZh ? '生物识别锁已开启 · 审计日志 · 诊断' : 'Biometric lock on · Audit · Diagnostics')
                        : (s.isZh ? '审计日志 · 诊断报告 · 检查更新' : 'Audit log · Diagnostics · Updates'),
                  ),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => _openSubPage(
                    _SecurityDiagnosticsSettingsPage(
                      controller: widget.controller,
                      onShowDiagnostics: _showDiagnostics,
                    ),
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _PlaybackOfflineSettingsPage extends StatelessWidget {
  const _PlaybackOfflineSettingsPage({required this.controller});
  final AppController controller;

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return Scaffold(
      appBar: AppBar(title: Text(s.isZh ? '播放与离线缓存' : 'Playback & Offline')),
      body: AnimatedBuilder(
        animation: Listenable.merge([controller.prefsVersion, controller.offline]),
        builder: (context, _) {
          final prefs = controller.playerPrefs;
          return ListView(
            padding: const EdgeInsets.all(16),
            children: [
              Card(
                child: Padding(
                  padding: const EdgeInsets.all(14),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(s.quality, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                      const SizedBox(height: 8),
                      SegmentedButton<int>(
                        segments: [
                          ButtonSegment(value: 0, label: Text(s.originalQualityShort)),
                          const ButtonSegment(value: 1080, label: Text('1080p')),
                          const ButtonSegment(value: 720, label: Text('720p')),
                          const ButtonSegment(value: 480, label: Text('480p')),
                        ],
                        selected: {prefs.defaultQuality},
                        onSelectionChanged: (sel) => unawaited(
                          controller.updatePlayerPrefs(prefs.copyWith(defaultQuality: sel.first)),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
              const SizedBox(height: 12),
              Card(
                child: Column(
                  children: [
                    ListTile(
                      leading: const Icon(Icons.offline_pin_rounded, color: CinemaColors.success),
                      title: Text(s.offlineDownloads),
                      subtitle: Text('${controller.offline.completedItems.length} · ${formatBytes(controller.offline.totalBytesUsed)}'),
                      trailing: const Icon(Icons.chevron_right_rounded),
                      onTap: () => unawaited(
                        Navigator.of(context).push(
                          MaterialPageRoute<void>(builder: (_) => OfflineDownloadsScreen(controller: controller)),
                        ),
                      ),
                    ),
                    const Divider(height: 1),
                    SwitchListTile(
                      secondary: const Icon(Icons.wifi_lock_rounded),
                      title: Text(s.wifiOnlyOfflineLabel),
                      value: prefs.wifiOnlyOffline,
                      onChanged: (v) => unawaited(controller.updatePlayerPrefs(prefs.copyWith(wifiOnlyOffline: v))),
                    ),
                    const Divider(height: 1),
                    SwitchListTile(
                      secondary: const Icon(Icons.signal_cellular_alt_rounded),
                      title: Text(s.warnCellularLabel),
                      value: prefs.warnCellularOriginal,
                      onChanged: (v) => unawaited(controller.updatePlayerPrefs(prefs.copyWith(warnCellularOriginal: v))),
                    ),
                    const Divider(height: 1),
                    SwitchListTile(
                      secondary: const Icon(Icons.auto_delete_outlined),
                      title: Text(s.smartCleanupLabel),
                      value: prefs.smartDeleteWatchedOffline,
                      onChanged: (v) => unawaited(controller.updatePlayerPrefs(prefs.copyWith(smartDeleteWatchedOffline: v))),
                    ),
                    const Divider(height: 1),
                    SwitchListTile(
                      secondary: const Icon(Icons.tv_rounded),
                      title: Text(s.tvFocusModeLabel),
                      value: prefs.tvFocusMode,
                      onChanged: (v) => unawaited(controller.updatePlayerPrefs(prefs.copyWith(tvFocusMode: v))),
                    ),
                  ],
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}

class _StorageBandwidthSettingsPage extends StatelessWidget {
  const _StorageBandwidthSettingsPage({
    required this.controller,
    required this.rateLabel,
    required this.diskLabel,
    required this.onEditRateLimits,
  });

  final AppController controller;
  final String rateLabel;
  final String diskLabel;
  final Future<void> Function() onEditRateLimits;

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return Scaffold(
      appBar: AppBar(title: Text(s.isZh ? '存储管家、限速与历史' : 'Storage, Bandwidth & History')),
      body: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          Card(
            child: Column(
              children: [
                ListTile(
                  leading: const Icon(Icons.sd_storage_outlined),
                  title: Text(s.diskFree),
                  trailing: Text(diskLabel),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.speed_rounded),
                  title: Text(s.rateLimit),
                  trailing: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(rateLabel),
                      const SizedBox(width: 4),
                      const Icon(Icons.edit_outlined, size: 16),
                    ],
                  ),
                  onTap: () => unawaited(onEditRateLimits()),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.storage_rounded, color: CinemaColors.info),
                  title: Text(s.storageGuardian),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => unawaited(
                    showModalBottomSheet<void>(
                      context: context,
                      isScrollControlled: true,
                      backgroundColor: Theme.of(context).colorScheme.surface,
                      builder: (_) => StorageGuardianSheet(controller: controller),
                    ),
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.history_rounded),
                  title: Text(s.transferHistory),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => unawaited(
                    showModalBottomSheet<void>(
                      context: context,
                      isScrollControlled: true,
                      backgroundColor: Theme.of(context).colorScheme.surface,
                      builder: (_) => TransferHistorySheet(controller: controller),
                    ),
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.subtitles_outlined, color: CinemaColors.accent),
                  title: Text(s.batchFillSubtitles),
                  trailing: const Icon(Icons.play_arrow_rounded),
                  onTap: () async {
                    final messenger = ScaffoldMessenger.of(context);
                    try {
                      final st = await controller.client!.startBatchEnrichSubtitles();
                      if (!context.mounted) return;
                      messenger.showSnackBar(
                        SnackBar(content: Text('${s.batchFillSubtitles}: ${st['processed']}/${st['total']}')),
                      );
                    } catch (e) {
                      if (context.mounted) messenger.showSnackBar(SnackBar(content: Text(e.toString())));
                    }
                  },
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _EcosystemSettingsPage extends StatelessWidget {
  const _EcosystemSettingsPage({required this.controller});
  final AppController controller;

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return Scaffold(
      appBar: AppBar(title: Text(s.isZh ? '订阅、同步与多机集群' : 'Subscriptions, Sync & Fleet')),
      body: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          Card(
            child: Column(
              children: [
                ListTile(
                  leading: const Icon(Icons.rss_feed_rounded, color: CinemaColors.accent),
                  title: Text(s.subscriptions),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => unawaited(
                    Navigator.of(context).push(
                      MaterialPageRoute<void>(builder: (_) => SubscriptionsScreen(controller: controller)),
                    ),
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.sync_rounded),
                  title: Text(s.watchSync),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => unawaited(
                    showModalBottomSheet<void>(
                      context: context,
                      isScrollControlled: true,
                      backgroundColor: Theme.of(context).colorScheme.surface,
                      builder: (_) => WatchSyncSheet(controller: controller),
                    ),
                  ),
                ),
                const Divider(height: 1),
                ListTile(
                  leading: const Icon(Icons.hub_outlined, color: CinemaColors.info),
                  title: Text(s.fleetNodes),
                  trailing: const Icon(Icons.chevron_right_rounded),
                  onTap: () => unawaited(
                    showModalBottomSheet<void>(
                      context: context,
                      isScrollControlled: true,
                      backgroundColor: Theme.of(context).colorScheme.surface,
                      builder: (_) => FleetNodesSheet(controller: controller),
                    ),
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _NetworkIntegrationsSettingsPage extends StatelessWidget {
  const _NetworkIntegrationsSettingsPage({
    required this.controller,
    required this.network,
    required this.integrations,
    required this.refreshingNet,
    required this.testingKey,
    required this.onRefreshNetwork,
    required this.onRunTest,
  });

  final AppController controller;
  final NetworkStatusResponse? network;
  final IntegrationsOverviewModel? integrations;
  final bool refreshingNet;
  final String? testingKey;
  final Future<void> Function() onRefreshNetwork;
  final Future<void> Function(String key, Future<String> Function() fn) onRunTest;

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);
    final p2p = network?.p2p ?? controller.appState?.p2p;
    final integ = integrations;

    return Scaffold(
      appBar: AppBar(title: Text(s.isZh ? '网络健康与集成测试' : 'Network Health & Integrations')),
      body: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          Row(
            children: [
              Expanded(
                child: Text(s.p2pNetworkStatus, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
              ),
              TextButton.icon(
                onPressed: refreshingNet ? null : () => unawaited(onRefreshNetwork()),
                icon: refreshingNet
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
                        if (network != null && network!.providersTotal > 0) ...[
                          const Divider(height: 16),
                          _KeyVal('Indexers', '${network!.providersHealthy} / ${network!.providersTotal} healthy'),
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
                    busy: testingKey == 'tmdb',
                    onTest: () => unawaited(onRunTest('tmdb', () => controller.client!.testIntegration('tmdb'))),
                  ),
                  const Divider(height: 1),
                  _IntegrationRow(
                    title: 'ASSRT / OpenSubtitles',
                    configured: integ.assrt.configured || integ.openSubtitles.configured,
                    busy: testingKey == 'assrt',
                    onTest: () => unawaited(onRunTest('assrt', () => controller.client!.testIntegration('assrt'))),
                  ),
                  const Divider(height: 1),
                  _IntegrationRow(
                    title: s.isZh ? '出站代理' : 'Outbound Proxy',
                    configured: integ.outboundProxy.configured,
                    busy: testingKey == 'proxy',
                    onTest: () => unawaited(onRunTest('proxy', () => controller.client!.testIntegration('proxy'))),
                  ),
                  const Divider(height: 1),
                  _IntegrationRow(
                    title: s.isZh ? '消息推送通知' : 'Push Notifications',
                    configured: integ.notificationsEnabled,
                    busy: testingKey == 'notifications',
                    onTest: () => unawaited(onRunTest('notifications', () => controller.client!.testNotifications())),
                  ),
                ],
              ),
            ),
          ],
        ],
      ),
    );
  }
}

class _AppearanceSettingsPage extends StatelessWidget {
  const _AppearanceSettingsPage({required this.controller});
  final AppController controller;

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return Scaffold(
      appBar: AppBar(title: Text(s.appearance)),
      body: ValueListenableBuilder<int>(
        valueListenable: controller.chromeVersion,
        builder: (context, _, _) => ListView(
          padding: const EdgeInsets.all(16),
          children: [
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
                      selected: {controller.themeMode},
                      onSelectionChanged: (sel) => unawaited(controller.setThemeMode(sel.first)),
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
                      selected: {controller.locale?.languageCode ?? ''},
                      onSelectionChanged: (sel) {
                        final code = sel.first;
                        unawaited(controller.setLocaleCode(code.isEmpty ? null : code));
                      },
                    ),
                  ],
                ),
              ),
            ),
            const SizedBox(height: 12),
            Card(
              child: ListTile(
                leading: const Icon(Icons.cleaning_services_outlined),
                title: Text(s.clearCache),
                onTap: () {
                  PaintingBinding.instance.imageCache.clear();
                  PaintingBinding.instance.imageCache.clearLiveImages();
                  ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.cacheCleared)));
                },
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _SecurityDiagnosticsSettingsPage extends StatelessWidget {
  const _SecurityDiagnosticsSettingsPage({
    required this.controller,
    required this.onShowDiagnostics,
  });

  final AppController controller;
  final Future<void> Function() onShowDiagnostics;

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return Scaffold(
      appBar: AppBar(title: Text(s.isZh ? '隐私安全与系统诊断' : 'Security & Diagnostics')),
      body: ValueListenableBuilder<int>(
        valueListenable: controller.prefsVersion,
        builder: (context, _, _) => ListView(
          padding: const EdgeInsets.all(16),
          children: [
            Card(
              child: Column(
                children: [
                  SwitchListTile(
                    secondary: const Icon(Icons.fingerprint_rounded),
                    title: Text(s.biometricLock),
                    value: controller.playerPrefs.biometricLockEnabled,
                    onChanged: (v) => unawaited(
                      controller.updatePlayerPrefs(controller.playerPrefs.copyWith(biometricLockEnabled: v)),
                    ),
                  ),
                  const Divider(height: 1),
                  ListTile(
                    leading: const Icon(Icons.security_rounded),
                    title: Text(s.securityAuditLog),
                    trailing: const Icon(Icons.chevron_right_rounded),
                    onTap: () => unawaited(
                      showModalBottomSheet<void>(
                        context: context,
                        isScrollControlled: true,
                        backgroundColor: Theme.of(context).colorScheme.surface,
                        builder: (_) => SecurityAuditSheet(controller: controller),
                      ),
                    ),
                  ),
                  const Divider(height: 1),
                  ListTile(
                    leading: const Icon(Icons.health_and_safety_outlined),
                    title: Text(s.isZh ? '查看脱敏诊断报告' : 'View sanitized diagnostics'),
                    trailing: const Icon(Icons.chevron_right_rounded),
                    onTap: () => unawaited(onShowDiagnostics()),
                  ),
                  const Divider(height: 1),
                  ListTile(
                    leading: const Icon(Icons.system_update_outlined),
                    title: Text(s.checkAppUpdates),
                    trailing: const Icon(Icons.chevron_right_rounded),
                    onTap: () async {
                      final messenger = ScaffoldMessenger.of(context);
                      final rel = await controller.client!.checkLatestAppRelease();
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
                ],
              ),
            ),
          ],
        ),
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
            : Text(AppStrings.of(context).testLabel),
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
