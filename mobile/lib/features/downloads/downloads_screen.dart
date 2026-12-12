import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/app_state.dart';
import '../../core/utils/formatters.dart';

enum _DownloadFilter { all, active, completed, seeding }

class DownloadsScreen extends StatefulWidget {
  const DownloadsScreen({super.key, required this.controller});

  final AppController controller;

  @override
  State<DownloadsScreen> createState() => _DownloadsScreenState();
}

class _DownloadsScreenState extends State<DownloadsScreen> {
  _DownloadFilter _filter = _DownloadFilter.all;
  String? _busyHash;

  List<TorrentItem> _filtered(List<TorrentItem> all) {
    return switch (_filter) {
      _DownloadFilter.all => all,
      _DownloadFilter.active => all.where((t) => !t.isCompleted).toList(),
      _DownloadFilter.completed => all.where((t) => t.isCompleted).toList(),
      _DownloadFilter.seeding => all.where((t) => t.isSeeding).toList(),
    };
  }

  Future<void> _control(String cmd, TorrentItem item) async {
    setState(() => _busyHash = item.infoHash);
    try {
      await widget.controller.client!.controlTorrent(cmd, item.infoHash);
      await widget.controller.refreshState();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _busyHash = null);
    }
  }

  Future<void> _showFilesSheet(TorrentItem item) async {
    final s = AppStrings.of(context);
    final api = widget.controller.client!;
    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Theme.of(context).colorScheme.surface,
      builder: (_) => SafeArea(
        child: DraggableScrollableSheet(
          initialChildSize: 0.65,
          minChildSize: 0.4,
          maxChildSize: 0.9,
          expand: false,
          builder: (_, scrollCtrl) => FutureBuilder<List<TorrentFile>>(
            future: api.getTorrentFiles(item.infoHash),
            builder: (ctx, snap) {
              if (!snap.hasData) {
                return const Center(child: CircularProgressIndicator(color: CinemaColors.accent));
              }
              final files = snap.data!;
              return ListView.separated(
                controller: scrollCtrl,
                padding: const EdgeInsets.all(16),
                itemCount: files.length + 1,
                separatorBuilder: (_, _) => const Divider(height: 1),
                itemBuilder: (_, idx) {
                  if (idx == 0) {
                    return Padding(
                      padding: const EdgeInsets.only(bottom: 10),
                      child: Text(
                        '${s.torrentFiles} (${files.length})',
                        style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700),
                      ),
                    );
                  }
                  final f = files[idx - 1];
                  return ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: Icon(
                      f.ready ? Icons.check_circle_rounded : Icons.insert_drive_file_outlined,
                      color: f.ready ? CinemaColors.success : null,
                    ),
                    title: Text(f.path, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 13)),
                    subtitle: Text('${formatBytes(f.size)} · ${f.percent.toStringAsFixed(0)}%'),
                  );
                },
              );
            },
          ),
        ),
      ),
    );
  }

  Future<void> _showQuickAddDialog() async {
    final s = AppStrings.of(context);
    final textCtrl = TextEditingController();
    String? inlineError;
    await showDialog<void>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDialogState) => AlertDialog(
          title: Text(s.quickAdd),
          content: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              TextField(
                controller: textCtrl,
                maxLines: 4,
                autofocus: true,
                onChanged: (_) {
                  if (inlineError != null) setDialogState(() => inlineError = null);
                },
                decoration: InputDecoration(
                  hintText: s.quickAddHint,
                  errorText: inlineError,
                ),
              ),
            ],
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx), child: Text(s.cancel)),
            FilledButton(
              onPressed: () async {
                final payload = textCtrl.text.trim();
                if (payload.isEmpty) {
                  setDialogState(() => inlineError = s.quickAddHint);
                  return;
                }
                try {
                  await widget.controller.client!.addUrl(payload);
                  unawaited(widget.controller.refreshState());
                  if (ctx.mounted) Navigator.pop(ctx);
                  if (mounted) {
                    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.downloadStarted)));
                  }
                } catch (e) {
                  setDialogState(() => inlineError = e.toString());
                }
              },
              child: Text(s.quickAddSubmit),
            ),
          ],
        ),
      ),
    );
    textCtrl.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);
    final state = widget.controller.appState;
    final all = state?.torrents ?? const <TorrentItem>[];
    final items = _filtered(all);
    final p2p = state?.p2p;

    return RefreshIndicator(
      color: CinemaColors.accent,
      onRefresh: widget.controller.refreshState,
      child: Column(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (p2p != null)
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                    decoration: BoxDecoration(
                      color: theme.colorScheme.surfaceContainer,
                      borderRadius: BorderRadius.circular(10),
                      border: Border.all(color: theme.colorScheme.outline),
                    ),
                    child: Wrap(
                      spacing: 12,
                      runSpacing: 4,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        _StatusDot(
                          label: 'BT DHT ${p2p.btDhtNodesLive}',
                          ok: p2p.btDhtNodesLive > 0,
                        ),
                        _StatusDot(
                          label: 'eD2K ${p2p.ed2kHighId ? s.highId : s.lowId}',
                          ok: p2p.ed2kHighId,
                        ),
                        _StatusDot(
                          label: 'KAD ${p2p.kadContacts}',
                          ok: p2p.kadContacts > 0,
                        ),
                      ],
                    ),
                  ),
                const SizedBox(height: 10),
                Row(
                  children: [
                    Expanded(
                      child: SingleChildScrollView(
                        scrollDirection: Axis.horizontal,
                        child: Row(
                          children: [
                            _Chip(s.all, _filter == _DownloadFilter.all, () => setState(() => _filter = _DownloadFilter.all)),
                            _Chip(s.filterActive, _filter == _DownloadFilter.active, () => setState(() => _filter = _DownloadFilter.active)),
                            _Chip(s.filterCompleted, _filter == _DownloadFilter.completed, () => setState(() => _filter = _DownloadFilter.completed)),
                            _Chip(s.filterSeeding, _filter == _DownloadFilter.seeding, () => setState(() => _filter = _DownloadFilter.seeding)),
                          ],
                        ),
                      ),
                    ),
                    const SizedBox(width: 8),
                    FilledButton.icon(
                      onPressed: _showQuickAddDialog,
                      icon: const Icon(Icons.add_rounded, size: 18),
                      label: Text(s.quickAdd),
                      style: FilledButton.styleFrom(padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8)),
                    ),
                  ],
                ),
              ],
            ),
          ),
          Expanded(
            child: items.isEmpty
                ? ListView(
                    children: [
                      const SizedBox(height: 110),
                      Center(
                        child: Column(
                          children: [
                            Icon(Icons.download_done_rounded, size: 46, color: theme.colorScheme.onSurface.withValues(alpha: 0.35)),
                            const SizedBox(height: 10),
                            Text(s.noDownloads, style: theme.textTheme.bodyMedium?.copyWith(color: theme.colorScheme.onSurface.withValues(alpha: 0.65))),
                          ],
                        ),
                      ),
                    ],
                  )
                : ListView.separated(
                    padding: const EdgeInsets.fromLTRB(16, 4, 16, 24),
                    itemCount: items.length,
                    separatorBuilder: (_, _) => const SizedBox(height: 10),
                    itemBuilder: (_, idx) {
                      final t = items[idx];
                      final busy = _busyHash == t.infoHash;
                      final pct = (t.percent / 100.0).clamp(0.0, 1.0);
                      return Card(
                        child: Padding(
                          padding: const EdgeInsets.all(14),
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Row(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Container(
                                    padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                    decoration: BoxDecoration(
                                      color: (t.protocol == 'ed2k' ? CinemaColors.info : CinemaColors.accent).withValues(alpha: 0.16),
                                      borderRadius: BorderRadius.circular(5),
                                    ),
                                    child: Text(
                                      protocolDisplayLabel(t.protocol),
                                      style: TextStyle(
                                        fontSize: 10.5,
                                        fontWeight: FontWeight.w700,
                                        color: t.protocol == 'ed2k' ? CinemaColors.info : CinemaColors.accent,
                                      ),
                                    ),
                                  ),
                                  const SizedBox(width: 8),
                                  Expanded(
                                    child: Text(
                                      t.name.isNotEmpty ? t.name : t.infoHash,
                                      maxLines: 2,
                                      overflow: TextOverflow.ellipsis,
                                      style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13.5),
                                    ),
                                  ),
                                  PopupMenuButton<String>(
                                    enabled: !busy,
                                    onSelected: (action) {
                                      if (action == 'files') {
                                        unawaited(_showFilesSheet(t));
                                      } else {
                                        unawaited(_control(action, t));
                                      }
                                    },
                                    itemBuilder: (_) => [
                                      PopupMenuItem(value: 'files', child: Text(s.torrentFiles)),
                                      PopupMenuItem(
                                        value: t.started ? 'stop' : 'start',
                                        child: Text(t.started ? s.pause : s.start),
                                      ),
                                      PopupMenuItem(value: 'delete', child: Text(s.deleteTaskOnly)),
                                      PopupMenuItem(
                                        value: 'purge',
                                        child: Text(s.purgeTaskAndFiles, style: TextStyle(color: theme.colorScheme.error)),
                                      ),
                                    ],
                                  ),
                                ],
                              ),
                              const SizedBox(height: 10),
                              ClipRRect(
                                borderRadius: BorderRadius.circular(4),
                                child: LinearProgressIndicator(
                                  value: t.isCompleted ? 1.0 : pct,
                                  minHeight: 5,
                                  color: t.isCompleted ? CinemaColors.success : CinemaColors.accent,
                                  backgroundColor: theme.colorScheme.surfaceContainerHigh,
                                ),
                              ),
                              const SizedBox(height: 8),
                              Row(
                                children: [
                                  Expanded(
                                    child: Text(
                                      [
                                        '${t.percent.toStringAsFixed(1)}%',
                                        '${formatBytes(t.effectiveDownloaded)} / ${formatBytes(t.effectiveSize)}',
                                        if (t.downloadRate > 0) '↓ ${formatSpeed(t.downloadRate)}',
                                        if (t.uploadRate > 0) '↑ ${formatSpeed(t.uploadRate)}',
                                        if (!t.isCompleted && t.etaSeconds > 0) formatEta(t.etaSeconds),
                                        if (t.activePeers > 0) '${t.activePeers} peers',
                                      ].join(' · '),
                                      style: theme.textTheme.bodySmall?.copyWith(
                                        fontSize: 11.5,
                                        color: theme.colorScheme.onSurface.withValues(alpha: 0.7),
                                        fontFeatures: const [FontFeature.tabularFigures()],
                                      ),
                                    ),
                                  ),
                                  IconButton(
                                    visualDensity: VisualDensity.compact,
                                    onPressed: busy ? null : () => unawaited(_control(t.started ? 'stop' : 'start', t)),
                                    icon: busy
                                        ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2))
                                        : Icon(t.started ? Icons.pause_circle_outline_rounded : Icons.play_circle_outline_rounded),
                                  ),
                                ],
                              ),
                              if (t.error != null && t.error!.isNotEmpty) ...[
                                const SizedBox(height: 4),
                                Text(
                                  t.error!,
                                  style: TextStyle(color: theme.colorScheme.error, fontSize: 12),
                                ),
                              ],
                            ],
                          ),
                        ),
                      );
                    },
                  ),
          ),
        ],
      ),
    );
  }
}

class _StatusDot extends StatelessWidget {
  const _StatusDot({required this.label, required this.ok});

  final String label;
  final bool ok;

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Container(
          width: 7,
          height: 7,
          decoration: BoxDecoration(
            color: ok ? CinemaColors.success : CinemaColors.warning,
            shape: BoxShape.circle,
          ),
        ),
        const SizedBox(width: 5),
        Text(label, style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w600)),
      ],
    );
  }
}

class _Chip extends StatelessWidget {
  const _Chip(this.label, this.selected, this.onTap);

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(right: 8),
      child: ChoiceChip(label: Text(label), selected: selected, onSelected: (_) => onTap()),
    );
  }
}
