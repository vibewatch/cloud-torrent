import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/app_state.dart';
import '../../core/models/media.dart';
import '../../core/network/api_client.dart';
import '../../core/platform/native_bridge.dart';
import '../../core/utils/formatters.dart';
import '../media_library/media_import_sheet.dart';
import '../player/cinema_player_screen.dart';

enum _DownloadFilter { all, active, completed, seeding, staged }

enum _DownloadSort { speed, progress, eta, peers, queue, name, size }

class DownloadsScreen extends StatefulWidget {
  const DownloadsScreen({super.key, required this.controller});

  final AppController controller;

  @override
  State<DownloadsScreen> createState() => _DownloadsScreenState();
}

class _DownloadsScreenState extends State<DownloadsScreen> {
  _DownloadFilter _filter = _DownloadFilter.all;
  _DownloadSort _sort = _DownloadSort.speed;
  String? _busyHash;
  List<MediaItem> _stagedItems = const [];
  bool _loadingStaged = false;

  Future<void> _loadStaged() async {
    final api = widget.controller.client;
    if (api == null) return;
    setState(() => _loadingStaged = true);
    try {
      final resp = await api.getMediaLibrary(storage: 'staged');
      if (mounted) {
        setState(() {
          _stagedItems = resp.items;
          _loadingStaged = false;
        });
      }
    } catch (_) {
      if (mounted) setState(() => _loadingStaged = false);
    }
  }

  List<TorrentItem> _filtered(List<TorrentItem> all) {
    final base = switch (_filter) {
      _DownloadFilter.all => List<TorrentItem>.of(all),
      _DownloadFilter.active => all.where((t) => !t.isCompleted).toList(),
      _DownloadFilter.completed => all.where((t) => t.isCompleted).toList(),
      _DownloadFilter.seeding => all.where((t) => t.isSeeding).toList(),
      _DownloadFilter.staged => <TorrentItem>[],
    };
    base.sort((a, b) {
      switch (_sort) {
        case _DownloadSort.speed:
          final cmp = b.downloadRate.compareTo(a.downloadRate);
          if (cmp != 0) return cmp;
          final pct = b.percent.compareTo(a.percent);
          if (pct != 0) return pct;
        case _DownloadSort.progress:
          final cmp = b.percent.compareTo(a.percent);
          if (cmp != 0) return cmp;
          final rate = b.downloadRate.compareTo(a.downloadRate);
          if (rate != 0) return rate;
        case _DownloadSort.eta:
          final validA = a.etaSeconds > 0;
          final validB = b.etaSeconds > 0;
          if (validA != validB) return validA ? -1 : 1;
          if (validA && validB) {
            final cmp = a.etaSeconds.compareTo(b.etaSeconds);
            if (cmp != 0) return cmp;
          }
        case _DownloadSort.peers:
          final cmp = b.activePeers.compareTo(a.activePeers);
          if (cmp != 0) return cmp;
          final tot = b.totalPeers.compareTo(a.totalPeers);
          if (tot != 0) return tot;
        case _DownloadSort.queue:
          final hasA = a.queueOrder > 0;
          final hasB = b.queueOrder > 0;
          if (hasA != hasB) return hasA ? -1 : 1;
          if (hasA && hasB) {
            final cmp = a.queueOrder.compareTo(b.queueOrder);
            if (cmp != 0) return cmp;
          }
        case _DownloadSort.size:
          final cmp = b.effectiveSize.compareTo(a.effectiveSize);
          if (cmp != 0) return cmp;
        case _DownloadSort.name:
          break;
      }
      return a.name.toLowerCase().compareTo(b.name.toLowerCase());
    });
    return base;
  }

  Future<void> _prioritizeTorrent(TorrentItem t) async {
    final api = widget.controller.client;
    if (api == null) return;
    setState(() => _busyHash = t.infoHash);
    try {
      await api.prioritizeTorrent(t.infoHash);
      unawaited(widget.controller.refreshState());
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text(AppStrings.of(context).prioritizedNotice)),
        );
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _busyHash = null);
    }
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
      builder: (_) => _TorrentFileSelectionSheet(
        api: api,
        item: item,
        strings: s,
        onConfirmed: () => unawaited(widget.controller.refreshState()),
      ),
    );
  }

  Future<void> _showQuickAddDialog() async {
    final s = AppStrings.of(context);
    final textCtrl = TextEditingController();
    String? inlineError;
    var chooseFiles = false;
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
              const SizedBox(height: 8),
              CheckboxListTile(
                contentPadding: EdgeInsets.zero,
                dense: true,
                value: chooseFiles,
                onChanged: (v) => setDialogState(() => chooseFiles = v == true),
                title: Text(s.chooseFiles),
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
                  await widget.controller.client!.addUrl(payload, review: chooseFiles);
                  unawaited(widget.controller.refreshState());
                  if (ctx.mounted) Navigator.pop(ctx);
                  if (mounted) {
                    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.downloadStarted)));
                  }
                } catch (e) {
                  setDialogState(() => inlineError = e.toString());
                }
              },
              child: Text(chooseFiles ? s.chooseFiles : s.quickAddSubmit),
            ),
          ],
        ),
      ),
    );
    textCtrl.dispose();
  }

  Future<void> _uploadLocalTorrent() async {
    final api = widget.controller.client;
    if (api == null) return;
    final picked = await NativePlatformBridge.instance.pickTorrentFile();
    if (picked == null || !mounted) return;
    final s = AppStrings.of(context);
    try {
      await api.uploadTorrentBytes(picked.bytes);
      unawaited(widget.controller.refreshState());
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('${s.torrentUploaded}: ${picked.name}')));
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  Future<void> _swapTorrentSource(TorrentItem t) async {
    final api = widget.controller.client;
    if (api == null) return;
    setState(() => _busyHash = t.infoHash);
    try {
      final res = await api.replaceTorrentSource(t.infoHash);
      final rep = res['replacement'];
      final name = rep is Map ? (rep['name']?.toString() ?? '') : '';
      unawaited(widget.controller.refreshState());
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('${AppStrings.of(context).swapSource}: $name')),
        );
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _busyHash = null);
    }
  }

  Future<void> _openBatchImportSheet() async {
    final api = widget.controller.client;
    if (api == null) return;
    final s = AppStrings.of(context);
    Map<String, dynamic>? preview;
    var loading = true;
    var fetchSubs = true;
    var busy = false;
    String? msg;
    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Theme.of(context).colorScheme.surface,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setSheet) {
          if (loading) {
            loading = false;
            unawaited(
              api.previewBatchImport().then((p) {
                if (ctx.mounted) setSheet(() => preview = p);
              }).catchError((Object e) {
                if (ctx.mounted) setSheet(() => msg = e.toString());
              }),
            );
          }
          final ready = (preview?['ready'] as List?)?.whereType<Map<String, dynamic>>().toList() ?? const [];
          final skipped = (preview?['skipped'] as List?)?.whereType<Map<String, dynamic>>().toList() ?? const [];
          return SafeArea(
            child: Padding(
              padding: const EdgeInsets.all(18),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text('${s.batchImportAll} (${ready.length})', style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
                  const SizedBox(height: 8),
                  if (preview == null && msg == null)
                    const Center(child: Padding(padding: EdgeInsets.all(16), child: CircularProgressIndicator()))
                  else ...[
                    CheckboxListTile(
                      dense: true,
                      value: fetchSubs,
                      onChanged: (v) => setSheet(() => fetchSubs = v == true),
                      title: Text(s.isZh ? '入库后自动匹配中文字幕' : 'Auto-fetch Chinese subtitles'),
                    ),
                    Flexible(
                      child: ListView(
                        shrinkWrap: true,
                        children: [
                          for (final r in ready.take(30))
                            ListTile(
                              dense: true,
                              leading: const Icon(Icons.check_circle_outline_rounded, color: CinemaColors.success, size: 18),
                              title: Text(r['title']?.toString() ?? '', maxLines: 1, overflow: TextOverflow.ellipsis),
                              subtitle: Text(r['target']?.toString() ?? '', maxLines: 1, overflow: TextOverflow.ellipsis),
                            ),
                          for (final sk in skipped.take(8))
                            ListTile(
                              dense: true,
                              leading: const Icon(Icons.skip_next_rounded, size: 18),
                              title: Text(sk['fileName']?.toString() ?? '', maxLines: 1, overflow: TextOverflow.ellipsis),
                              subtitle: Text(sk['reason']?.toString() ?? '', maxLines: 1, overflow: TextOverflow.ellipsis),
                            ),
                        ],
                      ),
                    ),
                    const SizedBox(height: 10),
                    FilledButton(
                      onPressed: busy || ready.isEmpty
                          ? null
                          : () async {
                              setSheet(() => busy = true);
                              try {
                                final payload = ready
                                    .map((r) => {'itemId': r['itemId'].toString(), 'token': r['token'].toString()})
                                    .toList();
                                final resp = await api.confirmBatchImport(payload, fetchSubtitles: fetchSubs);
                                final count = (resp['imported'] as List?)?.length ?? 0;
                                if (ctx.mounted) Navigator.pop(ctx);
                                unawaited(_loadStaged());
                                if (mounted) {
                                  ScaffoldMessenger.of(context).showSnackBar(
                                    SnackBar(content: Text('${s.batchImportAll}: $count')),
                                  );
                                }
                              } catch (e) {
                                setSheet(() { busy = false; msg = e.toString(); });
                              }
                            },
                      child: Text('${s.confirm} (${ready.length})'),
                    ),
                  ],
                  if (msg != null) Padding(padding: const EdgeInsets.only(top: 8), child: Text(msg!)),
                ],
              ),
            ),
          );
        },
      ),
    );
  }

  Future<void> _openBatchFilmListSheet() async {
    final api = widget.controller.client;
    if (api == null) return;
    final s = AppStrings.of(context);
    final textCtrl = TextEditingController();
    var results = <Map<String, dynamic>>[];
    var busy = false;
    String? msg;
    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Theme.of(context).colorScheme.surface,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setSheet) {
          final matched = results.where((r) => r['owned'] != true && r['match'] is Map).toList();
          return SafeArea(
            child: Padding(
              padding: EdgeInsets.fromLTRB(18, 18, 18, MediaQuery.viewInsetsOf(ctx).bottom + 18),
              child: SingleChildScrollView(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Text(s.batchFilmList, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
                    const SizedBox(height: 8),
                    TextField(
                      controller: textCtrl,
                      maxLines: 4,
                      decoration: const InputDecoration(
                        hintText: 'Minari (2020)\nDrive My Car (2021)\nAnora (2024)',
                      ),
                    ),
                    const SizedBox(height: 10),
                    Row(
                      children: [
                        Expanded(
                          child: FilledButton(
                            onPressed: busy
                                ? null
                                : () async {
                                    if (textCtrl.text.trim().isEmpty) return;
                                    setSheet(() { busy = true; msg = null; });
                                    try {
                                      final rows = await api.searchBatchFilmList(textCtrl.text);
                                      setSheet(() {
                                        results = rows;
                                        busy = false;
                                        msg = '${rows.where((r) => r['match'] != null).length}/${rows.length} matched (1080p x265 <3GB)';
                                      });
                                    } catch (e) {
                                      setSheet(() { busy = false; msg = e.toString(); });
                                    }
                                  },
                            child: Text(s.tabSearch),
                          ),
                        ),
                        if (matched.isNotEmpty) ...[
                          const SizedBox(width: 8),
                          Expanded(
                            child: OutlinedButton(
                              onPressed: busy
                                  ? null
                                  : () async {
                                      setSheet(() => busy = true);
                                      try {
                                        final items = matched
                                            .map((r) => {
                                                  'magnet': (r['match'] as Map)['magnet'],
                                                  'size': (r['match'] as Map)['size'],
                                                })
                                            .toList();
                                        final resp = await api.enqueueBatchFilmList(items);
                                        unawaited(widget.controller.refreshState());
                                        if (ctx.mounted) Navigator.pop(ctx);
                                        if (mounted) {
                                          ScaffoldMessenger.of(context).showSnackBar(
                                            SnackBar(content: Text(resp['message']?.toString() ?? s.downloadStarted)),
                                          );
                                        }
                                      } catch (e) {
                                        setSheet(() { busy = false; msg = e.toString(); });
                                      }
                                    },
                              child: Text('${s.download} (${matched.length})'),
                            ),
                          ),
                        ],
                      ],
                    ),
                    if (msg != null) Padding(padding: const EdgeInsets.only(top: 8), child: Text(msg!)),
                  ],
                ),
              ),
            ),
          );
        },
      ),
    );
    textCtrl.dispose();
  }

  void _streamActiveTorrent(TorrentItem t) {
    final api = widget.controller.client;
    if (api == null) return;
    final placeholder = MediaItem(
      id: 'stream_${t.infoHash}',
      fileName: t.name.isNotEmpty ? t.name : t.infoHash,
      size: t.size,
      libraryTitle: t.name.isNotEmpty ? t.name : t.infoHash,
    );
    unawaited(
      Navigator.of(context).push(
        MaterialPageRoute<void>(
          builder: (_) => CinemaPlayerScreen(
            controller: widget.controller,
            item: placeholder,
            directStreamUrl: api.torrentStreamUrl(t.infoHash),
          ),
        ),
      ),
    );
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
                            _Chip(s.organizeAndImport, _filter == _DownloadFilter.staged, () {
                              setState(() => _filter = _DownloadFilter.staged);
                              unawaited(_loadStaged());
                            }),
                          ],
                        ),
                      ),
                    ),
                    const SizedBox(width: 8),
                    PopupMenuButton<_DownloadSort>(
                      tooltip: s.sortDownloads,
                      initialValue: _sort,
                      onSelected: (value) => setState(() => _sort = value),
                      icon: const Icon(Icons.sort_rounded),
                      itemBuilder: (_) => [
                        PopupMenuItem(value: _DownloadSort.speed, child: Text(s.sortBySpeed)),
                        PopupMenuItem(value: _DownloadSort.progress, child: Text(s.sortByProgress)),
                        PopupMenuItem(value: _DownloadSort.eta, child: Text(s.sortByEta)),
                        PopupMenuItem(value: _DownloadSort.peers, child: Text(s.sortByPeers)),
                        PopupMenuItem(value: _DownloadSort.queue, child: Text(s.sortByQueue)),
                        PopupMenuItem(value: _DownloadSort.name, child: Text(s.sortByName)),
                        PopupMenuItem(value: _DownloadSort.size, child: Text(s.sortBySize)),
                      ],
                    ),
                    IconButton(
                      tooltip: s.batchFilmList,
                      onPressed: _openBatchFilmListSheet,
                      icon: const Icon(Icons.playlist_add_check_rounded),
                    ),
                    IconButton(
                      tooltip: s.uploadTorrentFile,
                      onPressed: _uploadLocalTorrent,
                      icon: const Icon(Icons.upload_file_rounded),
                    ),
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
            child: _filter == _DownloadFilter.staged
                ? _loadingStaged
                    ? const Center(child: CircularProgressIndicator(color: CinemaColors.accent))
                    : _stagedItems.isEmpty
                        ? Center(child: Text(s.noDownloads))
                        : ListView.separated(
                            padding: const EdgeInsets.fromLTRB(16, 4, 16, 24),
                            itemCount: _stagedItems.length + 1,
                            separatorBuilder: (_, _) => const SizedBox(height: 8),
                            itemBuilder: (_, idx) {
                              if (idx == 0) {
                                return FilledButton.icon(
                                  onPressed: _openBatchImportSheet,
                                  icon: const Icon(Icons.library_add_check_rounded),
                                  label: Text('${s.batchImportAll} (${_stagedItems.length})'),
                                );
                              }
                              final item = _stagedItems[idx - 1];
                              return Card(
                                child: ListTile(
                                  onTap: () {
                                    unawaited(
                                      Navigator.of(context).push(
                                        MaterialPageRoute<void>(
                                          builder: (_) => CinemaPlayerScreen(
                                            controller: widget.controller,
                                            item: item,
                                          ),
                                        ),
                                      ),
                                    );
                                  },
                                  leading: IconButton(
                                    tooltip: s.play,
                                    onPressed: () {
                                      unawaited(
                                        Navigator.of(context).push(
                                          MaterialPageRoute<void>(
                                            builder: (_) => CinemaPlayerScreen(
                                              controller: widget.controller,
                                              item: item,
                                            ),
                                          ),
                                        ),
                                      );
                                    },
                                    icon: const Icon(Icons.play_circle_outline_rounded, color: CinemaColors.accent),
                                  ),
                                  title: Text(item.displayTitle, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w600)),
                                  subtitle: Text('${item.fileName} · ${formatBytes(item.size)}', maxLines: 1, overflow: TextOverflow.ellipsis),
                                  trailing: FilledButton(
                                    onPressed: () async {
                                      await showModalBottomSheet<void>(
                                        context: context,
                                        isScrollControlled: true,
                                        backgroundColor: Theme.of(context).colorScheme.surface,
                                        builder: (_) => MediaImportSheet(
                                          api: widget.controller.client!,
                                          item: item,
                                          onImported: () => unawaited(_loadStaged()),
                                        ),
                                      );
                                    },
                                    child: Text(s.isZh ? '入库' : 'Import'),
                                  ),
                                ),
                              );
                            },
                          )
                : items.isEmpty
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
                                  if (!t.isCompleted && !t.review && t.loaded && t.started)
                                    IconButton(
                                      tooltip: s.streamNow,
                                      visualDensity: VisualDensity.compact,
                                      onPressed: () => _streamActiveTorrent(t),
                                      icon: const Icon(Icons.play_circle_fill_rounded, color: CinemaColors.accent),
                                    ),
                                  PopupMenuButton<String>(
                                    enabled: !busy,
                                    onSelected: (action) {
                                      if (action == 'files') {
                                        unawaited(_showFilesSheet(t));
                                      } else if (action == 'stream') {
                                        _streamActiveTorrent(t);
                                      } else if (action == 'prioritize') {
                                        unawaited(_prioritizeTorrent(t));
                                      } else if (action == 'swap') {
                                        unawaited(_swapTorrentSource(t));
                                      } else {
                                        unawaited(_control(action, t));
                                      }
                                    },
                                    itemBuilder: (_) => [
                                      if (!t.isCompleted && !t.review && !(t.active && t.queueOrder == 1))
                                        PopupMenuItem(value: 'prioritize', child: Text(s.prioritize)),
                                      if (!t.review && t.loaded)
                                        PopupMenuItem(value: 'stream', child: Text(s.streamNow)),
                                      if (!t.isCompleted)
                                        PopupMenuItem(value: 'swap', child: Text(s.swapSource)),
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
                              if (t.review) ...[
                                const SizedBox(height: 8),
                                Align(
                                  alignment: Alignment.centerRight,
                                  child: FilledButton.tonalIcon(
                                    onPressed: busy ? null : () => unawaited(_showFilesSheet(t)),
                                    icon: const Icon(Icons.checklist_rounded, size: 18),
                                    label: Text(s.chooseFiles),
                                  ),
                                ),
                              ],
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

class _TorrentFileSelectionSheet extends StatefulWidget {
  const _TorrentFileSelectionSheet({
    required this.api,
    required this.item,
    required this.strings,
    required this.onConfirmed,
  });

  final CloudTorrentApiClient api;
  final TorrentItem item;
  final AppStrings strings;
  final VoidCallback onConfirmed;

  @override
  State<_TorrentFileSelectionSheet> createState() => _TorrentFileSelectionSheetState();
}

class _TorrentFileSelectionSheetState extends State<_TorrentFileSelectionSheet> {
  List<TorrentFile> _files = const [];
  final Set<String> _selected = {};
  bool _loading = true;
  bool _saving = false;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final list = await widget.api.getTorrentFiles(widget.item.infoHash);
      if (!mounted) return;
      setState(() {
        _files = list;
        for (final f in list) {
          if (f.selected || !widget.item.review) _selected.add(f.path);
        }
        _loading = false;
      });
    } catch (_) {
      if (mounted) setState(() => _loading = false);
    }
  }

  bool _isVideo(String path) {
    final lower = path.toLowerCase();
    return lower.endsWith('.mkv') || lower.endsWith('.mp4') || lower.endsWith('.avi') || lower.endsWith('.mov') || lower.endsWith('.ts');
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.strings;
    final totalSelectedBytes = _files.where((f) => _selected.contains(f.path)).fold<int>(0, (sum, f) => sum + f.size);

    return SafeArea(
      child: DraggableScrollableSheet(
        initialChildSize: 0.72,
        minChildSize: 0.45,
        maxChildSize: 0.92,
        expand: false,
        builder: (_, scrollCtrl) => Column(
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 14, 16, 8),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      '${s.torrentFiles} (${_selected.length}/${_files.length} · ${formatBytes(totalSelectedBytes)})',
                      style: const TextStyle(fontSize: 15, fontWeight: FontWeight.w700),
                    ),
                  ),
                  TextButton(
                    onPressed: () {
                      setState(() {
                        _selected
                          ..clear()
                          ..addAll(_files.where((f) => _isVideo(f.path)).map((f) => f.path));
                      });
                    },
                    child: Text(s.isZh ? '仅视频' : 'Video only'),
                  ),
                ],
              ),
            ),
            Expanded(
              child: _loading
                  ? const Center(child: CircularProgressIndicator(color: CinemaColors.accent))
                  : ListView.separated(
                      controller: scrollCtrl,
                      padding: const EdgeInsets.symmetric(horizontal: 12),
                      itemCount: _files.length,
                      separatorBuilder: (_, _) => const Divider(height: 1),
                      itemBuilder: (_, idx) {
                        final f = _files[idx];
                        return CheckboxListTile(
                          dense: true,
                          value: _selected.contains(f.path),
                          onChanged: (v) {
                            setState(() {
                              if (v == true) {
                                _selected.add(f.path);
                              } else {
                                _selected.remove(f.path);
                              }
                            });
                          },
                          title: Text(f.path, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 13)),
                          subtitle: Text('${formatBytes(f.size)} · ${f.percent.toStringAsFixed(0)}%'),
                        );
                      },
                    ),
            ),
            Padding(
              padding: const EdgeInsets.all(14),
              child: SizedBox(
                width: double.infinity,
                child: FilledButton(
                  onPressed: _saving || _selected.isEmpty
                      ? null
                      : () async {
                          setState(() => _saving = true);
                          try {
                            await widget.api.confirmFileSelection(
                              infoHash: widget.item.infoHash,
                              all: _selected.length == _files.length,
                              files: _selected.toList(),
                            );
                            widget.onConfirmed();
                            if (context.mounted) Navigator.pop(context);
                          } finally {
                            if (mounted) setState(() => _saving = false);
                          }
                        },
                  child: Text(s.confirm),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
