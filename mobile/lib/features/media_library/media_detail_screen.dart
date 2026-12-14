import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/media.dart';
import '../../core/platform/native_bridge.dart';
import '../../core/utils/formatters.dart';
import '../../core/widgets/poster_image.dart';
import '../player/cinema_player_screen.dart';
import 'metadata_matcher_sheet.dart';

class MediaDetailScreen extends StatefulWidget {
  const MediaDetailScreen({
    super.key,
    required this.controller,
    required this.primaryItem,
    required this.episodes,
  });

  final AppController controller;
  final MediaItem primaryItem;
  final List<MediaItem> episodes;

  @override
  State<MediaDetailScreen> createState() => _MediaDetailScreenState();
}

class _MediaDetailScreenState extends State<MediaDetailScreen> {
  MediaInfo? _info;
  late MediaItem _primary;
  late MediaItem _selected;

  @override
  void initState() {
    super.initState();
    _primary = widget.primaryItem;
    _selected = _pickBestResumeEpisode();
    unawaited(_loadMediaInfo(_selected.id));
  }

  MediaItem _pickBestResumeEpisode() {
    if (widget.episodes.length <= 1) return widget.primaryItem;
    // Prefer the most recently watched in-progress episode, else first unwatched.
    WatchHistoryItem? latestInProgress;
    MediaItem? latestItem;
    for (final ep in widget.episodes) {
      final hist = widget.controller.historyForMediaItem(ep.id);
      if (hist != null && hist.isInProgress) {
        if (latestInProgress == null || hist.updatedAt > latestInProgress.updatedAt) {
          latestInProgress = hist;
          latestItem = ep;
        }
      }
    }
    if (latestItem != null) return latestItem;
    for (final ep in widget.episodes) {
      final hist = widget.controller.historyForMediaItem(ep.id);
      if (hist == null || !hist.completed) return ep;
    }
    return widget.episodes.first;
  }

  Future<void> _loadMediaInfo(String itemId) async {
    final api = widget.controller.client;
    if (api == null) return;
    try {
      final info = await api.getMediaInfo(itemId);
      if (mounted && _selected.id == itemId) {
        setState(() => _info = info);
      }
    } catch (_) {}
  }

  void _launchPlayer(MediaItem target, {double? position}) {
    if (target.effectiveCategory == 'music' || target.mediaType == 'audio') {
      final list = widget.episodes.isNotEmpty ? widget.episodes : [target];
      final idx = list.indexWhere((e) => e.id == target.id);
      unawaited(widget.controller.audio.playQueue(widget.controller.client!, list, idx < 0 ? 0 : idx));
      return;
    }
    final offlineItem = widget.controller.offline.itemFor(target.id);
    unawaited(
      Navigator.of(context).push(
        MaterialPageRoute<void>(
          builder: (_) => CinemaPlayerScreen(
            controller: widget.controller,
            item: target,
            playlist: widget.episodes.isNotEmpty ? widget.episodes : [target],
            initialPositionSeconds: position,
            localFilePath: offlineItem != null && offlineItem.isCompleted ? offlineItem.filePath : null,
            localSubtitles: offlineItem != null && offlineItem.isCompleted
                ? offlineItem.subtitles
                    .map((sc) => LocalSubtitleSource(label: sc.label, filePath: sc.filePath, language: sc.language))
                    .toList()
                : const [],
          ),
        ),
      ),
    );
  }

  Future<void> _openShareSheet() async {
    final api = widget.controller.client;
    if (api == null) return;
    final s = AppStrings.of(context);
    var ttl = 86400;
    String? createdUrl;
    var busy = false;
    await showModalBottomSheet<void>(
      context: context,
      backgroundColor: Theme.of(context).colorScheme.surface,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setSheet) => SafeArea(
          child: Padding(
            padding: const EdgeInsets.all(18),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(s.createGuestLink, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
                const SizedBox(height: 12),
                Wrap(
                  spacing: 8,
                  children: [
                    for (final opt in const [(3600, '1h'), (86400, '24h'), (604800, '7d')])
                      ChoiceChip(
                        label: Text(opt.$2),
                        selected: ttl == opt.$1,
                        onSelected: (_) => setSheet(() => ttl = opt.$1),
                      ),
                  ],
                ),
                const SizedBox(height: 12),
                FilledButton.icon(
                  onPressed: busy
                      ? null
                      : () async {
                          setSheet(() => busy = true);
                          try {
                            final resp = await api.createShareLink(_selected.id, ttlSeconds: ttl);
                            final path = resp['sharePath']?.toString() ?? '';
                            if (path.isNotEmpty) {
                              setSheet(() => createdUrl = api.resolveAssetUrl(path));
                            }
                          } finally {
                            setSheet(() => busy = false);
                          }
                        },
                  icon: const Icon(Icons.link_rounded),
                  label: Text(s.shareGuestLink),
                ),
                if (createdUrl != null) ...[
                  const SizedBox(height: 12),
                  SelectableText(createdUrl!, style: const TextStyle(fontSize: 12.5)),
                  const SizedBox(height: 8),
                  Row(
                    children: [
                      Expanded(
                        child: OutlinedButton.icon(
                          onPressed: () {
                            unawaited(Clipboard.setData(ClipboardData(text: createdUrl!)));
                            Navigator.pop(ctx);
                          },
                          icon: const Icon(Icons.copy_rounded, size: 18),
                          label: Text(s.copy),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: FilledButton.icon(
                          onPressed: () {
                            unawaited(
                              NativePlatformBridge.instance.shareText(
                                '${_primary.displayTitle}\n$createdUrl',
                                subject: _primary.displayTitle,
                              ),
                            );
                          },
                          icon: const Icon(Icons.share_rounded, size: 18),
                          label: Text(s.shareGuestLink),
                        ),
                      ),
                    ],
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }

  Future<void> _openCastSheet() async {
    final api = widget.controller.client;
    if (api == null) return;
    final s = AppStrings.of(context);
    var devices = <Map<String, dynamic>>[];
    var loading = true;
    String? activeDevId;
    String? msg;
    final manualCtrl = TextEditingController();

    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Theme.of(context).colorScheme.surface,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setSheet) {
          if (loading) {
            loading = false;
            unawaited(
              api.listCastDevices().then((list) {
                if (ctx.mounted) setSheet(() => devices = list);
              }).catchError((Object e) {
                if (ctx.mounted) setSheet(() => msg = e.toString());
              }),
            );
          }
          return SafeArea(
            child: Padding(
              padding: EdgeInsets.fromLTRB(18, 18, 18, MediaQuery.viewInsetsOf(ctx).bottom + 18),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(
                    children: [
                      Expanded(child: Text(s.castToTv, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700))),
                      TextButton.icon(
                        onPressed: () => unawaited(NativePlatformBridge.instance.showAirPlayPicker()),
                        icon: const Icon(Icons.airplay_rounded, size: 18),
                        label: Text(s.airPlay),
                      ),
                    ],
                  ),
                  if (devices.isEmpty)
                    Padding(
                      padding: const EdgeInsets.symmetric(vertical: 8),
                      child: Text(s.isZh ? '暂未发现局域网 DLNA 电视，可手动填写设备 XML 地址。' : 'No DLNA TVs found yet. You can add a device URL below.'),
                    ),
                  for (final dev in devices)
                    ListTile(
                      dense: true,
                      leading: const Icon(Icons.tv_rounded, color: CinemaColors.accent),
                      title: Text(dev['name']?.toString() ?? 'TV'),
                      subtitle: Text(dev['manufacturer']?.toString() ?? ''),
                      trailing: FilledButton(
                        onPressed: () async {
                          final devId = dev['id']?.toString() ?? '';
                          try {
                            await api.castPlay(deviceId: devId, itemId: _selected.id);
                            setSheet(() {
                              activeDevId = devId;
                              msg = s.isZh ? '已开始投屏播放' : 'Casting started';
                            });
                          } catch (e) {
                            setSheet(() => msg = e.toString());
                          }
                        },
                        child: Text(s.play),
                      ),
                    ),
                  if (activeDevId != null)
                    Row(
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        IconButton(onPressed: () => unawaited(api.castControl(deviceId: activeDevId!, action: 'play')), icon: const Icon(Icons.play_arrow_rounded)),
                        IconButton(onPressed: () => unawaited(api.castControl(deviceId: activeDevId!, action: 'pause')), icon: const Icon(Icons.pause_rounded)),
                        IconButton(onPressed: () => unawaited(api.castControl(deviceId: activeDevId!, action: 'stop')), icon: const Icon(Icons.stop_rounded)),
                      ],
                    ),
                  const SizedBox(height: 8),
                  Row(
                    children: [
                      Expanded(
                        child: TextField(
                          controller: manualCtrl,
                          decoration: const InputDecoration(
                            isDense: true,
                            hintText: 'http://192.168.1.50:49152/desc.xml',
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      OutlinedButton(
                        onPressed: () async {
                          if (manualCtrl.text.trim().isEmpty) return;
                          try {
                            await api.addCastDevice(manualCtrl.text.trim());
                            manualCtrl.clear();
                            final list = await api.listCastDevices();
                            setSheet(() => devices = list);
                          } catch (e) {
                            setSheet(() => msg = e.toString());
                          }
                        },
                        child: Text(s.add),
                      ),
                    ],
                  ),
                  if (msg != null) ...[
                    const SizedBox(height: 8),
                    Text(msg!, style: const TextStyle(fontSize: 12)),
                  ],
                ],
              ),
            ),
          );
        },
      ),
    );
    manualCtrl.dispose();
  }

  Future<void> _openMetadataMatcher() async {
    final savedText = AppStrings.of(context).save;
    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Theme.of(context).colorScheme.surface,
      builder: (_) => MetadataMatcherSheet(
        api: widget.controller.client!,
        item: _selected,
        onBound: () async {
          try {
            final refreshed = await widget.controller.client!.getMediaItem(_selected.id);
            if (!mounted) return;
            setState(() {
              _selected = refreshed;
              if (_primary.id == refreshed.id || _primary.catalog?.id != refreshed.catalog?.id) {
                _primary = refreshed;
              }
            });
          } catch (_) {}
          if (mounted) {
            ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(savedText)));
          }
        },
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final api = widget.controller.client!;
    final theme = Theme.of(context);
    final catalog = _primary.catalog;
    final hist = widget.controller.historyForMediaItem(_selected.id);
    final isFav = hist?.favorite == true;
    final hasResume = hist != null && hist.isInProgress;

    return Scaffold(
      appBar: AppBar(
        title: Text(_primary.displayTitle, maxLines: 1, overflow: TextOverflow.ellipsis),
        actions: [
          IconButton(
            tooltip: isFav ? s.removeFromFavorites : s.addToFavorites,
            onPressed: () async {
              await widget.controller.toggleFavorite(_selected);
              if (mounted) setState(() {});
            },
            icon: Icon(
              isFav ? Icons.favorite_rounded : Icons.favorite_border_rounded,
              color: isFav ? CinemaColors.accent : null,
            ),
          ),
          PopupMenuButton<String>(
            onSelected: (action) async {
              if (action == 'match') {
                await _openMetadataMatcher();
              } else if (action == 'watched') {
                await widget.controller.setWatchedState(_selected, completed: !(hist?.completed == true));
                if (mounted) setState(() {});
              } else if (action == 'dismiss-continue') {
                await widget.controller.dismissContinueWatching(_selected);
                if (mounted) setState(() {});
              } else if (action == 'offline') {
                final startedMsg = s.downloadStarted;
                await widget.controller.offline.enqueueDownload(api, _selected);
                if (mounted) {
                  ScaffoldMessenger.of(this.context).showSnackBar(SnackBar(content: Text(startedMsg)));
                }
              }
            },
            itemBuilder: (_) => [
              if (_selected.effectiveCategory != 'music')
                PopupMenuItem(value: 'match', child: Text(s.matchMetadata)),
              PopupMenuItem(value: 'offline', child: Text(s.downloadOffline)),
              PopupMenuItem(
                value: 'watched',
                child: Text(hist?.completed == true ? s.markUnwatched : s.markWatched),
              ),
              if (hasResume) PopupMenuItem(value: 'dismiss-continue', child: Text(s.dismissContinue)),
            ],
          ),
        ],
      ),
      body: ListView(
        padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
        children: [
          // Hero header
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              SizedBox(
                width: 124,
                height: 184,
                child: AuthenticatedPoster(
                  client: api,
                  path: _primary.posterPath,
                  fallbackTitle: _primary.displayTitle,
                ),
              ),
              const SizedBox(width: 16),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      _primary.displayTitle,
                      style: theme.textTheme.titleLarge?.copyWith(fontWeight: FontWeight.w800),
                    ),
                    if (catalog?.originalName != null &&
                        catalog!.originalName!.isNotEmpty &&
                        catalog.originalName != _primary.displayTitle) ...[
                      const SizedBox(height: 2),
                      Text(
                        catalog.originalName!,
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: theme.colorScheme.onSurface.withValues(alpha: 0.6),
                        ),
                      ),
                    ],
                    const SizedBox(height: 10),
                    Wrap(
                      spacing: 6,
                      runSpacing: 6,
                      children: [
                        if (_primary.year > 0) _MetaPill('${_primary.year}'),
                        if (catalog?.rating != null && catalog!.rating! > 0)
                          _MetaPill('★ ${catalog.rating!.toStringAsFixed(1)}', accent: true),
                        if (catalog?.runtime != null && catalog!.runtime! > 0)
                          _MetaPill('${catalog.runtime} min'),
                        if (_selected.organization?.resolution != null)
                          _MetaPill(_selected.organization!.resolution!),
                        if (_selected.size > 0) _MetaPill(formatBytes(_selected.size)),
                      ],
                    ),
                    const SizedBox(height: 14),
                    SizedBox(
                      width: double.infinity,
                      child: FilledButton.icon(
                        onPressed: () => _launchPlayer(_selected),
                        icon: const Icon(Icons.play_arrow_rounded),
                        label: Text(
                          hasResume
                              ? '${s.resume} (${formatDuration(hist.position)})'
                              : s.play,
                        ),
                      ),
                    ),
                    const SizedBox(height: 8),
                    AnimatedBuilder(
                      animation: widget.controller.offline,
                      builder: (_, _) {
                        final off = widget.controller.offline.itemFor(_selected.id);
                        if (off != null && off.isCompleted) {
                          return OutlinedButton.icon(
                            onPressed: () => _launchPlayer(_selected),
                            icon: const Icon(Icons.offline_pin_rounded, color: CinemaColors.success, size: 18),
                            label: Text(s.offlineMode),
                          );
                        }
                        if (off != null && off.isDownloading) {
                          return OutlinedButton.icon(
                            onPressed: () => widget.controller.offline.pauseDownload(_selected.id),
                            icon: const Icon(Icons.downloading_rounded, size: 18),
                            label: Text('${(off.progress * 100).round()}%'),
                          );
                        }
                        return OutlinedButton.icon(
                          onPressed: () async {
                            final choice = await showModalBottomSheet<String>(
                              context: context,
                              backgroundColor: Theme.of(context).colorScheme.surface,
                              builder: (ctx) => SafeArea(
                                child: Column(
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                    ListTile(
                                      leading: const Icon(Icons.high_quality_outlined),
                                      title: Text('${s.originalQuality} (${formatBytes(_selected.size)})'),
                                      onTap: () => Navigator.pop(ctx, 'original'),
                                    ),
                                    ListTile(
                                      leading: const Icon(Icons.compress_rounded, color: CinemaColors.accent),
                                      title: Text(s.compact720pOffline),
                                      onTap: () => Navigator.pop(ctx, 'compact720'),
                                    ),
                                  ],
                                ),
                              ),
                            );
                            if (choice == null || !context.mounted) return;
                            String? overrideUrl;
                            if (choice == 'compact720') {
                              final messenger = ScaffoldMessenger.of(context);
                              messenger.showSnackBar(SnackBar(content: Text(s.preparingStream)));
                              try {
                                var st = await api.requestOfflinePack(_selected.id, maxHeight: 720);
                                var attempts = 0;
                                while (st['status'] == 'building' && attempts < 120 && mounted) {
                                  await Future<void>.delayed(const Duration(seconds: 2));
                                  st = await api.getOfflinePackStatus(_selected.id, maxHeight: 720);
                                  attempts++;
                                }
                                if (st['status'] != 'ready') {
                                  if (context.mounted) {
                                    messenger.showSnackBar(SnackBar(content: Text(st['error']?.toString() ?? 'Pack failed')));
                                  }
                                  return;
                                }
                                overrideUrl = api.resolveAssetUrl(st['downloadUrl'].toString());
                              } catch (e) {
                                if (context.mounted) messenger.showSnackBar(SnackBar(content: Text(e.toString())));
                                return;
                              }
                            }
                            final ok = await widget.controller.offline.enqueueDownload(
                              api,
                              _selected,
                              wifiOnly: widget.controller.playerPrefs.wifiOnlyOffline,
                              overrideContentUrl: overrideUrl,
                            );
                            if (!ok && context.mounted) {
                              ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.wifiOnlyBlocked)));
                            }
                          },
                          icon: const Icon(Icons.download_for_offline_outlined, size: 18),
                          label: Text(s.downloadOffline),
                        );
                      },
                    ),
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 8,
                      runSpacing: 6,
                      children: [
                        OutlinedButton.icon(
                          onPressed: _openShareSheet,
                          icon: const Icon(Icons.share_outlined, size: 17),
                          label: Text(s.shareGuestLink),
                        ),
                        OutlinedButton.icon(
                          onPressed: _openCastSheet,
                          icon: const Icon(Icons.cast_rounded, size: 17),
                          label: Text(s.castToTv),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            ],
          ),

          if (widget.episodes.length > 1 && _primary.effectiveCategory == 'movie') ...[
            const SizedBox(height: 16),
            Text(s.versions, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final ver in widget.episodes)
                  ChoiceChip(
                    label: Text('${ver.organization?.resolution ?? ver.fileName} · ${formatBytes(ver.size)}'),
                    selected: ver.id == _selected.id,
                    onSelected: (_) {
                      setState(() => _selected = ver);
                      unawaited(_loadMediaInfo(ver.id));
                    },
                  ),
              ],
            ),
          ],

          if (hasResume) ...[
            const SizedBox(height: 12),
            ClipRRect(
              borderRadius: BorderRadius.circular(4),
              child: LinearProgressIndicator(
                value: hist.progressFraction,
                minHeight: 5,
                color: CinemaColors.accent,
                backgroundColor: theme.colorScheme.surfaceContainerHigh,
              ),
            ),
          ],

          if (catalog?.summary != null && catalog!.summary!.trim().isNotEmpty) ...[
            const SizedBox(height: 20),
            Text(s.synopsis, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
            const SizedBox(height: 6),
            Text(
              catalog.summary!.trim(),
              style: theme.textTheme.bodyMedium?.copyWith(
                height: 1.5,
                color: theme.colorScheme.onSurface.withValues(alpha: 0.84),
              ),
            ),
          ],

          if (catalog != null && (catalog.director.isNotEmpty || catalog.stars.isNotEmpty)) ...[
            const SizedBox(height: 16),
            Text(s.castAndCrew, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
            const SizedBox(height: 8),
            Wrap(
              spacing: 6,
              runSpacing: 6,
              children: [
                for (final d in catalog.director)
                  ActionChip(
                    avatar: const Icon(Icons.movie_filter_outlined, size: 15),
                    label: Text(d, style: const TextStyle(fontSize: 12)),
                    onPressed: () => Navigator.of(context).pop(d),
                  ),
                for (final st in catalog.stars.take(8))
                  ActionChip(
                    avatar: const Icon(Icons.person_outline_rounded, size: 15),
                    label: Text(st, style: const TextStyle(fontSize: 12)),
                    onPressed: () => Navigator.of(context).pop(st),
                  ),
              ],
            ),
          ],

          if (widget.episodes.length > 1 && _primary.effectiveCategory != 'movie') ...[
            const SizedBox(height: 22),
            Row(
              children: [
                Expanded(
                  child: Text(
                    '${s.episodes} (${widget.episodes.length})',
                    style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
                  ),
                ),
                TextButton.icon(
                  onPressed: () async {
                    final queued = await widget.controller.offline.enqueueSeason(
                      api,
                      widget.episodes,
                      wifiOnly: widget.controller.playerPrefs.wifiOnlyOffline,
                    );
                    if (!context.mounted) return;
                    ScaffoldMessenger.of(context).showSnackBar(
                      SnackBar(content: Text(queued > 0 ? '${s.seasonQueued} ($queued)' : s.wifiOnlyBlocked)),
                    );
                  },
                  icon: const Icon(Icons.download_for_offline_outlined, size: 18),
                  label: Text(s.downloadSeason),
                ),
              ],
            ),
            const SizedBox(height: 10),
            for (final ep in widget.episodes) ...[
              Builder(
                builder: (_) {
                  final epHist = widget.controller.historyForMediaItem(ep.id);
                  final code = formatEpisodeCode(ep.season, ep.episode);
                  final isSelected = ep.id == _selected.id;
                  return Padding(
                    padding: const EdgeInsets.only(bottom: 8),
                    child: Card(
                      color: isSelected
                          ? CinemaColors.accent.withValues(alpha: 0.12)
                          : null,
                      child: ListTile(
                        leading: CircleAvatar(
                          backgroundColor: isSelected
                              ? CinemaColors.accent
                              : theme.colorScheme.surfaceContainerHigh,
                          child: const Icon(Icons.play_arrow_rounded, color: Colors.white, size: 20),
                        ),
                        title: Text(
                          code.isNotEmpty
                              ? '$code · ${ep.organization?.episodeTitle ?? ep.fileName}'
                              : ep.fileName,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14),
                        ),
                        subtitle: Text(
                          [
                            formatBytes(ep.size),
                            if (epHist != null && epHist.completed) s.watched,
                            if (epHist != null && epHist.isInProgress)
                              '${formatDuration(epHist.position)} / ${formatDuration(epHist.duration)}',
                          ].join(' · '),
                        ),
                        onTap: () {
                          setState(() => _selected = ep);
                          unawaited(_loadMediaInfo(ep.id));
                          _launchPlayer(ep);
                        },
                      ),
                    ),
                  );
                },
              ),
            ],
          ],

          if (_selected.previewCount > 0) ...[
            const SizedBox(height: 20),
            Text(s.previews, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
            const SizedBox(height: 10),
            SizedBox(
              height: 96,
              child: ListView.separated(
                scrollDirection: Axis.horizontal,
                itemCount: _selected.previewCount.clamp(0, 12),
                separatorBuilder: (_, _) => const SizedBox(width: 8),
                itemBuilder: (_, idx) => SizedBox(
                  width: 168,
                  child: AuthenticatedPoster(
                    client: api,
                    path: '/api/media-library/${_selected.id}/previews/${idx + 1}',
                    fallbackTitle: '#${idx + 1}',
                    borderRadius: BorderRadius.circular(10),
                  ),
                ),
              ),
            ),
          ],

          if (_info != null && (_info!.audioStreams.isNotEmpty || _info!.subtitleStreams.isNotEmpty || _info!.sidecars.isNotEmpty)) ...[
            const SizedBox(height: 20),
            Text(s.mediaTracks, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
            const SizedBox(height: 8),
            Card(
              child: Padding(
                padding: const EdgeInsets.all(14),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if (_info!.audioStreams.isNotEmpty) ...[
                      Text(s.audioTracks, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                      const SizedBox(height: 6),
                      Wrap(
                        spacing: 6,
                        runSpacing: 6,
                        children: [
                          for (final a in _info!.audioStreams) _MetaPill(a.displayLabel),
                        ],
                      ),
                    ],
                    if (_info!.subtitleStreams.isNotEmpty || _info!.sidecars.isNotEmpty) ...[
                      if (_info!.audioStreams.isNotEmpty) const SizedBox(height: 12),
                      Text(s.subtitles, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                      const SizedBox(height: 6),
                      Wrap(
                        spacing: 6,
                        runSpacing: 6,
                        children: [
                          for (final sc in _info!.sidecars) _MetaPill(sc.label, accent: true),
                          for (final st in _info!.subtitleStreams.take(8)) _MetaPill(st.displayLabel),
                        ],
                      ),
                    ],
                  ],
                ),
              ),
            ),
          ],
        ],
      ),
    );
  }
}

class _MetaPill extends StatelessWidget {
  const _MetaPill(this.text, {this.accent = false});

  final String text;
  final bool accent;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
      decoration: BoxDecoration(
        color: accent
            ? CinemaColors.accent.withValues(alpha: 0.16)
            : scheme.surfaceContainerHigh,
        borderRadius: BorderRadius.circular(8),
        border: Border.all(
          color: accent ? CinemaColors.accent.withValues(alpha: 0.4) : scheme.outline,
        ),
      ),
      child: Text(
        text,
        style: TextStyle(
          fontSize: 11.5,
          fontWeight: FontWeight.w600,
          color: accent ? CinemaColors.accent : scheme.onSurface.withValues(alpha: 0.85),
        ),
      ),
    );
  }
}
