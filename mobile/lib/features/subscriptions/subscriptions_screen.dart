import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/management.dart';

class SubscriptionsScreen extends StatefulWidget {
  const SubscriptionsScreen({super.key, required this.controller});

  final AppController controller;

  @override
  State<SubscriptionsScreen> createState() => _SubscriptionsScreenState();
}

class _SubscriptionsScreenState extends State<SubscriptionsScreen> {
  List<SubscriptionRuleModel> _rules = const [];
  bool _loading = true;
  bool _running = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final api = widget.controller.client;
    if (api == null) return;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final list = await api.getSubscriptions();
      if (!mounted) return;
      setState(() {
        _rules = list;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  Future<void> _runAll({String? id}) async {
    final api = widget.controller.client;
    if (api == null) return;
    setState(() => _running = true);
    try {
      await api.runSubscriptions(id: id);
      await _load();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _running = false);
    }
  }

  Future<void> _openEditor([SubscriptionRuleModel? existing]) async {
    final s = AppStrings.of(context);
    final nameCtrl = TextEditingController(text: existing?.name ?? '');
    final targetCtrl = TextEditingController(
      text: existing == null ? '' : (existing.kind == 'rss' ? existing.feedUrl : existing.query),
    );
    var kind = existing?.kind ?? 'search';
    var protocol = existing?.protocol ?? 'all';
    var minQuality = existing?.minQuality ?? 'any';
    var preferZh = existing?.preferChineseSub ?? true;
    final interval = existing?.intervalMinutes ?? 60;

    await showDialog<void>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDialogState) => AlertDialog(
          title: Text(existing == null ? (s.isZh ? '新建订阅规则' : 'New subscription') : (s.isZh ? '编辑订阅规则' : 'Edit subscription')),
          content: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (existing == null)
                  SegmentedButton<String>(
                    segments: [
                      ButtonSegment(value: 'search', label: Text(s.isZh ? '关键词搜索' : 'Search')),
                      const ButtonSegment(value: 'rss', label: Text('RSS / Atom')),
                    ],
                    selected: {kind},
                    onSelectionChanged: (sel) => setDialogState(() => kind = sel.first),
                  ),
                const SizedBox(height: 10),
                TextField(
                  controller: nameCtrl,
                  decoration: InputDecoration(labelText: s.isZh ? '规则名称' : 'Rule name'),
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: targetCtrl,
                  decoration: InputDecoration(
                    labelText: kind == 'rss' ? 'RSS / Atom URL' : (s.isZh ? '搜索关键词' : 'Search query'),
                  ),
                ),
                if (kind == 'search') ...[
                  const SizedBox(height: 10),
                  SegmentedButton<String>(
                    segments: [
                      ButtonSegment(value: 'all', label: Text(s.all)),
                      const ButtonSegment(value: 'bt', label: Text('BT')),
                      const ButtonSegment(value: 'p2p', label: Text('eD2K')),
                    ],
                    selected: {protocol},
                    onSelectionChanged: (sel) => setDialogState(() => protocol = sel.first),
                  ),
                ],
                const SizedBox(height: 10),
                DropdownButtonFormField<String>(
                  initialValue: minQuality,
                  decoration: InputDecoration(labelText: s.isZh ? '最低画质' : 'Minimum quality'),
                  items: const [
                    DropdownMenuItem(value: 'any', child: Text('Any')),
                    DropdownMenuItem(value: '720p', child: Text('720p')),
                    DropdownMenuItem(value: '1080p', child: Text('1080p')),
                    DropdownMenuItem(value: '2160p', child: Text('2160p (4K)')),
                  ],
                  onChanged: (v) => setDialogState(() => minQuality = v ?? 'any'),
                ),
                const SizedBox(height: 8),
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: Text(s.chineseSub),
                  value: preferZh,
                  onChanged: (v) => setDialogState(() => preferZh = v),
                ),
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx), child: Text(s.cancel)),
            FilledButton(
              onPressed: () async {
                final rule = SubscriptionRuleModel(
                  id: existing?.id ?? '',
                  name: nameCtrl.text.trim(),
                  kind: kind,
                  feedUrl: kind == 'rss' ? targetCtrl.text.trim() : '',
                  query: kind == 'search' ? targetCtrl.text.trim() : '',
                  protocol: protocol,
                  minQuality: minQuality,
                  preferChineseSub: preferZh,
                  intervalMinutes: interval,
                  enabled: existing?.enabled ?? true,
                );
                try {
                  await widget.controller.client!.saveSubscription(rule);
                  if (ctx.mounted) Navigator.pop(ctx);
                  unawaited(_load());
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
      ),
    );
    nameCtrl.dispose();
    targetCtrl.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);

    return Scaffold(
      appBar: AppBar(
        title: Text(s.subscriptions),
        actions: [
          IconButton(
            tooltip: s.runNow,
            onPressed: _running ? null : () => unawaited(_runAll()),
            icon: _running
                ? const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2))
                : const Icon(Icons.play_arrow_rounded),
          ),
          IconButton(
            onPressed: () => unawaited(_openEditor()),
            icon: const Icon(Icons.add_rounded),
          ),
        ],
      ),
      body: RefreshIndicator(
        color: CinemaColors.accent,
        onRefresh: _load,
        child: _loading
            ? const Center(child: CircularProgressIndicator(color: CinemaColors.accent))
            : _error != null
                ? Center(child: Text(_error!))
                : _rules.isEmpty
                    ? Center(child: Text(s.isZh ? '暂无自动订阅规则' : 'No subscription rules yet'))
                    : ListView.separated(
                        padding: const EdgeInsets.all(16),
                        itemCount: _rules.length,
                        separatorBuilder: (_, _) => const SizedBox(height: 10),
                        itemBuilder: (_, idx) {
                          final r = _rules[idx];
                          return Card(
                            child: Padding(
                              padding: const EdgeInsets.all(12),
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Row(
                                    children: [
                                      Expanded(
                                        child: Text(r.name, style: const TextStyle(fontWeight: FontWeight.w700)),
                                      ),
                                      Switch(
                                        value: r.enabled,
                                        onChanged: (v) async {
                                          await widget.controller.client!.saveSubscription(r.copyWith(enabled: v));
                                          unawaited(_load());
                                        },
                                      ),
                                    ],
                                  ),
                                  Text(
                                    '${r.kind.toUpperCase()} · ${r.kind == 'rss' ? r.feedUrl : r.query} · ${r.minQuality}',
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: theme.textTheme.bodySmall,
                                  ),
                                  if (r.lastMatchTitle != null && r.lastMatchTitle!.isNotEmpty) ...[
                                    const SizedBox(height: 4),
                                    Text(
                                      '✓ ${r.lastMatchTitle}',
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      style: const TextStyle(fontSize: 12, color: CinemaColors.success),
                                    ),
                                  ],
                                  if (r.lastError != null && r.lastError!.isNotEmpty) ...[
                                    const SizedBox(height: 4),
                                    Text(r.lastError!, style: TextStyle(fontSize: 12, color: theme.colorScheme.error)),
                                  ],
                                  const SizedBox(height: 6),
                                  Row(
                                    mainAxisAlignment: MainAxisAlignment.end,
                                    children: [
                                      TextButton(onPressed: () => unawaited(_runAll(id: r.id)), child: Text(s.runNow)),
                                      TextButton(onPressed: () => unawaited(_openEditor(r)), child: Text(s.isZh ? '编辑' : 'Edit')),
                                      TextButton(
                                        onPressed: () async {
                                          await widget.controller.client!.deleteSubscription(r.id);
                                          unawaited(_load());
                                        },
                                        child: Text(s.delete, style: TextStyle(color: theme.colorScheme.error)),
                                      ),
                                    ],
                                  ),
                                ],
                              ),
                            ),
                          );
                        },
                      ),
      ),
    );
  }
}
