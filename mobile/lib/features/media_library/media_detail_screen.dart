import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/media.dart';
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
                          onPressed: () => unawaited(widget.controller.offline.enqueueDownload(api, _selected)),
                          icon: const Icon(Icons.download_for_offline_outlined, size: 18),
                          label: Text(s.downloadOffline),
                        );
                      },
                    ),
                  ],
                ),
              ),
            ],
          ),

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
            const SizedBox(height: 6),
            if (catalog.director.isNotEmpty)
              Text(
                '${s.director}: ${catalog.director.join(', ')}',
                style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.onSurface.withValues(alpha: 0.78)),
              ),
            if (catalog.stars.isNotEmpty) ...[
              const SizedBox(height: 4),
              Text(
                '${s.stars}: ${catalog.stars.take(8).join(', ')}',
                style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.onSurface.withValues(alpha: 0.78)),
              ),
            ],
          ],

          if (widget.episodes.length > 1) ...[
            const SizedBox(height: 22),
            Text(
              '${s.episodes} (${widget.episodes.length})',
              style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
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
