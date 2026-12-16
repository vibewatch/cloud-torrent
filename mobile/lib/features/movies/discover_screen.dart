import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/catalog.dart';
import '../../core/utils/formatters.dart';
import '../../core/widgets/cinema_widgets.dart';
import '../../core/widgets/poster_image.dart';
import 'watchlist_sheet.dart';

class DiscoverScreen extends StatefulWidget {
  const DiscoverScreen({super.key, required this.controller});

  final AppController controller;

  @override
  State<DiscoverScreen> createState() => _DiscoverScreenState();
}

class _DiscoverScreenState extends State<DiscoverScreen> {
  final _searchCtrl = TextEditingController();
  Timer? _searchDebounce;
  String _debouncedQuery = '';
  String _kind = 'movie';
  String _region = 'all';
  String _sort = 'latest';
  bool _refreshingCatalog = false;
  List<Release> _movies = const [];
  List<Release> _series = const [];
  Map<String, AcquisitionStatus> _statuses = const {};
  List<WatchlistItem> _watchlist = const [];
  Map<String, WatchlistItem> _watchlistByKey = const {};
  bool _loading = true;
  String? _error;

  List<Release>? _cachedFiltered;
  Object? _cachedFilteredKey;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _searchDebounce?.cancel();
    _searchCtrl.dispose();
    super.dispose();
  }

  void _onSearchChanged(String raw) {
    _searchDebounce?.cancel();
    _searchDebounce = Timer(const Duration(milliseconds: 160), () {
      if (!mounted) return;
      final next = raw.trim().toLowerCase();
      if (next != _debouncedQuery) {
        setState(() => _debouncedQuery = next);
      }
    });
  }

  Future<void> _load() async {
    final api = widget.controller.client;
    if (api == null) return;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final results = await Future.wait([
        api.getMovies(),
        api.getSeries(),
        api.getAcquisitions().catchError((_) => const <String, AcquisitionStatus>{}),
        api.getWatchlist().catchError((_) => const <WatchlistItem>[]),
      ]);
      if (!mounted) return;
      final wl = results[3] as List<WatchlistItem>;
      setState(() {
        _movies = results[0] as List<Release>;
        _series = results[1] as List<Release>;
        _statuses = results[2] as Map<String, AcquisitionStatus>;
        _watchlist = wl;
        _watchlistByKey = {for (final w in wl) '${w.kind}:${w.catalogId}': w};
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

  List<Release> _filtered() {
    final base = _kind == 'movie' ? _movies : _series;
    final q = _debouncedQuery;
    final key = (base, _region, _sort, q);
    if (_cachedFiltered != null && _cachedFilteredKey == key) {
      return _cachedFiltered!;
    }
    final list = base.where((r) {
      if (_region != 'all' && (r.region ?? '').toLowerCase() != _region) {
        return false;
      }
      if (q.isEmpty) return true;
      return r.name.toLowerCase().contains(q) ||
          (r.originalName?.toLowerCase().contains(q) ?? false) ||
          r.director.any((d) => d.toLowerCase().contains(q)) ||
          r.stars.any((st) => st.toLowerCase().contains(q));
    }).toList();
    if (_sort == 'rating') {
      list.sort((a, b) => (b.rating ?? 0).compareTo(a.rating ?? 0));
    } else if (_sort == 'year') {
      list.sort((a, b) => b.year.compareTo(a.year));
    }
    _cachedFiltered = list;
    _cachedFilteredKey = key;
    return list;
  }

  Future<void> _triggerCatalogRefresh() async {
    final api = widget.controller.client;
    if (api == null) return;
    setState(() => _refreshingCatalog = true);
    try {
      await api.refreshCatalog();
      await _load();
    } finally {
      if (mounted) setState(() => _refreshingCatalog = false);
    }
  }

  WatchlistItem? _watchlistEntryFor(Release release) {
    return _watchlistByKey['${release.kind}:${release.id}'];
  }

  Future<void> _openReleaseDetail(Release release) async {
    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Theme.of(context).colorScheme.surface,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(20)),
      ),
      builder: (_) => _ReleaseDetailSheet(
        controller: widget.controller,
        release: release,
        initialWatchlistItem: _watchlistEntryFor(release),
        onChanged: () => unawaited(_load()),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final api = widget.controller.client!;
    final theme = Theme.of(context);
    final list = _filtered();

    return RefreshIndicator(
      color: CinemaColors.accent,
      onRefresh: _load,
      child: CustomScrollView(
        slivers: [
          SliverPadding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 10),
            sliver: SliverToBoxAdapter(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: SegmentedButton<String>(
                          segments: [
                            ButtonSegment(value: 'movie', label: Text(s.discoverMovies), icon: const Icon(Icons.movie_outlined)),
                            ButtonSegment(value: 'series', label: Text(s.discoverSeries), icon: const Icon(Icons.tv_rounded)),
                          ],
                          selected: {_kind},
                          onSelectionChanged: (sel) => setState(() => _kind = sel.first),
                        ),
                      ),
                      const SizedBox(width: 8),
                      IconButton.filledTonal(
                        tooltip: s.watchlist,
                        onPressed: () {
                          unawaited(
                            Navigator.of(context).push(
                              MaterialPageRoute<void>(
                                builder: (_) => WatchlistScreen(controller: widget.controller),
                              ),
                            ),
                          );
                        },
                        icon: Badge.count(
                          isLabelVisible: _watchlist.isNotEmpty,
                          count: _watchlist.length,
                          child: const Icon(Icons.bookmarks_outlined),
                        ),
                      ),
                      const SizedBox(width: 4),
                      IconButton.filledTonal(
                        tooltip: s.refresh,
                        onPressed: _refreshingCatalog ? null : () => unawaited(_triggerCatalogRefresh()),
                        icon: _refreshingCatalog
                            ? const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2))
                            : const Icon(Icons.sync_rounded),
                      ),
                    ],
                  ),
                  const SizedBox(height: 10),
                  SingleChildScrollView(
                    scrollDirection: Axis.horizontal,
                    child: Row(
                      children: [
                        for (final reg in [
                          ('all', s.all),
                          ('chinese', s.isZh ? '华语' : 'Chinese'),
                          ('western', s.isZh ? '欧美' : 'Western'),
                          ('japanese', s.isZh ? '日本' : 'Japanese'),
                          ('korean', s.isZh ? '韩国' : 'Korean'),
                        ])
                          Padding(
                            padding: const EdgeInsets.only(right: 6),
                            child: ChoiceChip(
                              label: Text(reg.$2),
                              selected: _region == reg.$1,
                              onSelected: (_) => setState(() => _region = reg.$1),
                            ),
                          ),
                        PopupMenuButton<String>(
                          onSelected: (v) => setState(() => _sort = v),
                          itemBuilder: (_) => [
                            PopupMenuItem(value: 'latest', child: Text(s.isZh ? '最新发布' : 'Latest')),
                            PopupMenuItem(value: 'rating', child: Text(s.isZh ? '评分最高' : 'Highest rated')),
                            PopupMenuItem(value: 'year', child: Text(s.isZh ? '按年份' : 'Newest year')),
                          ],
                          child: Chip(
                            avatar: const Icon(Icons.sort_rounded, size: 16),
                            label: Text(s.isZh ? '排序' : 'Sort'),
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(height: 10),
                  TextField(
                    controller: _searchCtrl,
                    onChanged: _onSearchChanged,
                    decoration: InputDecoration(
                      hintText: s.searchCatalogHint,
                      prefixIcon: const Icon(Icons.search_rounded),
                      suffixIcon: ValueListenableBuilder<TextEditingValue>(
                        valueListenable: _searchCtrl,
                        builder: (_, val, _) => val.text.isNotEmpty
                            ? IconButton(
                                onPressed: () {
                                  _searchDebounce?.cancel();
                                  _searchCtrl.clear();
                                  setState(() => _debouncedQuery = '');
                                },
                                icon: const Icon(Icons.clear_rounded),
                              )
                            : const SizedBox.shrink(),
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
          if (_loading)
            const SliverFillRemaining(
              child: Center(child: CircularProgressIndicator(color: CinemaColors.accent)),
            )
          else if (_error != null)
            SliverFillRemaining(
              child: Center(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(_error!, textAlign: TextAlign.center),
                    const SizedBox(height: 12),
                    FilledButton(onPressed: _load, child: Text(s.retry)),
                  ],
                ),
              ),
            )
          else
            SliverPadding(
              padding: const EdgeInsets.fromLTRB(16, 4, 16, 24),
              sliver: SliverGrid(
                gridDelegate: const SliverGridDelegateWithMaxCrossAxisExtent(
                  maxCrossAxisExtent: 175,
                  mainAxisSpacing: 14,
                  crossAxisSpacing: 12,
                  childAspectRatio: 0.56,
                ),
                delegate: SliverChildBuilderDelegate(
                  (_, index) {
                    final r = list[index];
                    final status = _statuses['${r.kind}:${r.id}'];
                    final watched = _watchlistEntryFor(r) != null;
                    return RepaintBoundary(
                      child: InkWell(
                        borderRadius: BorderRadius.circular(12),
                        onTap: () => unawaited(_openReleaseDetail(r)),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Expanded(
                            child: Stack(
                              fit: StackFit.expand,
                              children: [
                                AuthenticatedPoster(
                                  client: api,
                                  path: r.poster,
                                  fallbackTitle: r.name,
                                ),
                                if (r.rating != null && r.rating! > 0)
                                  Positioned(
                                    top: 6,
                                    left: 6,
                                    child: Container(
                                      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                      decoration: BoxDecoration(
                                        color: Colors.black.withValues(alpha: 0.76),
                                        borderRadius: BorderRadius.circular(6),
                                      ),
                                      child: Text(
                                        '★ ${r.rating!.toStringAsFixed(1)}',
                                        style: const TextStyle(
                                          color: Color(0xFFFFD166),
                                          fontSize: 11,
                                          fontWeight: FontWeight.w700,
                                        ),
                                      ),
                                    ),
                                  ),
                                if (status != null && (status.state == 'library' || status.state == 'downloading'))
                                  Positioned(
                                    bottom: 6,
                                    left: 6,
                                    child: Container(
                                      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                      decoration: BoxDecoration(
                                        color: status.state == 'library' ? CinemaColors.success : CinemaColors.info,
                                        borderRadius: BorderRadius.circular(6),
                                      ),
                                      child: Text(
                                        status.state == 'library' ? s.inLibrary : s.downloading,
                                        style: const TextStyle(color: Colors.white, fontSize: 10.5, fontWeight: FontWeight.w700),
                                      ),
                                    ),
                                  ),
                                if (watched)
                                  const Positioned(
                                    top: 6,
                                    right: 6,
                                    child: Icon(Icons.bookmark_rounded, color: CinemaColors.accent, size: 19),
                                  ),
                              ],
                            ),
                          ),
                          const SizedBox(height: 6),
                          Text(
                            r.name,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13),
                          ),
                          Text(
                            [
                              if (r.year > 0) '${r.year}',
                              if (r.kind == 'series' && (r.season ?? 0) > 0)
                                formatEpisodeCode(r.season, r.episode),
                              if (r.genres.isNotEmpty) r.genres.first,
                            ].where((e) => e.isNotEmpty).join(' · '),
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: theme.textTheme.bodySmall?.copyWith(
                              fontSize: 11.5,
                              color: theme.colorScheme.onSurface.withValues(alpha: 0.62),
                            ),
                          ),
                        ],
                      ),
                    ),
                    );
                  },
                  childCount: list.length,
                  addAutomaticKeepAlives: false,
                ),
              ),
            ),
        ],
      ),
    );
  }
}

class _ReleaseDetailSheet extends StatefulWidget {
  const _ReleaseDetailSheet({
    required this.controller,
    required this.release,
    required this.initialWatchlistItem,
    required this.onChanged,
  });

  final AppController controller;
  final Release release;
  final WatchlistItem? initialWatchlistItem;
  final VoidCallback onChanged;

  @override
  State<_ReleaseDetailSheet> createState() => _ReleaseDetailSheetState();
}

class _ReleaseDetailSheetState extends State<_ReleaseDetailSheet> {
  List<MovieTorrent> _editions = const [];
  bool _loading = true;
  String? _error;
  WatchlistItem? _watchlistItem;
  bool _watchlistBusy = false;
  String? _downloadingName;

  @override
  void initState() {
    super.initState();
    _watchlistItem = widget.initialWatchlistItem;
    unawaited(_loadEditions());
  }

  Future<void> _loadEditions() async {
    try {
      final list = await widget.controller.client!.getCatalogDownloads(
        widget.release.id,
        widget.release.kind,
      );
      if (!mounted) return;
      setState(() {
        _editions = list;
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

  Future<void> _toggleWatchlist() async {
    final s = AppStrings.of(context);
    final api = widget.controller.client!;
    setState(() => _watchlistBusy = true);
    try {
      if (_watchlistItem != null) {
        await api.removeFromWatchlist(_watchlistItem!.id);
        setState(() => _watchlistItem = null);
        if (mounted) {
          ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.removedFromWatchlist)));
        }
      } else {
        final created = await api.addToWatchlist(widget.release);
        setState(() => _watchlistItem = created);
        if (mounted) {
          ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.addedToWatchlist)));
        }
      }
      widget.onChanged();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _watchlistBusy = false);
    }
  }

  Future<void> _downloadEdition(MovieTorrent edition) async {
    final link = edition.bestLink;
    if (link == null) return;
    final s = AppStrings.of(context);
    setState(() => _downloadingName = edition.name);
    try {
      await widget.controller.client!.acquireCatalogTitle(
        catalogId: widget.release.id,
        kind: widget.release.kind,
        source: link,
      );
      unawaited(widget.controller.refreshState());
      widget.onChanged();
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.downloadStarted)));
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _downloadingName = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final api = widget.controller.client!;
    final theme = Theme.of(context);
    final r = widget.release;

    return DraggableScrollableSheet(
      initialChildSize: 0.78,
      minChildSize: 0.5,
      maxChildSize: 0.94,
      expand: false,
      builder: (_, scrollCtrl) => ListView(
        controller: scrollCtrl,
        padding: const EdgeInsets.fromLTRB(18, 14, 18, 28),
        children: [
          Center(
            child: Container(
              width: 38,
              height: 4,
              decoration: BoxDecoration(
                color: theme.colorScheme.onSurface.withValues(alpha: 0.25),
                borderRadius: BorderRadius.circular(2),
              ),
            ),
          ),
          const SizedBox(height: 16),
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              SizedBox(
                width: 106,
                height: 158,
                child: AuthenticatedPoster(client: api, path: r.poster, fallbackTitle: r.name),
              ),
              const SizedBox(width: 14),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(r.name, style: theme.textTheme.titleLarge?.copyWith(fontWeight: FontWeight.w800)),
                    if (r.originalName != null && r.originalName!.isNotEmpty && r.originalName != r.name)
                      Text(
                        r.originalName!,
                        style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.onSurface.withValues(alpha: 0.6)),
                      ),
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 6,
                      runSpacing: 6,
                      children: [
                        if (r.year > 0) CinemaBadge('${r.year}'),
                        if (r.rating != null && r.rating! > 0)
                          CinemaBadge('★ ${r.rating!.toStringAsFixed(1)}', color: CinemaColors.warning),
                        if (r.runtime != null && r.runtime! > 0) CinemaBadge('${r.runtime} min'),
                        for (final g in r.genres.take(3)) CinemaBadge(g),
                      ],
                    ),
                    const SizedBox(height: 12),
                    OutlinedButton.icon(
                      onPressed: _watchlistBusy ? null : _toggleWatchlist,
                      icon: Icon(_watchlistItem != null ? Icons.bookmark_added_rounded : Icons.bookmark_add_outlined),
                      label: Text(_watchlistItem != null ? s.inWatchlist : s.addToWatchlist),
                    ),
                  ],
                ),
              ),
            ],
          ),
          if (r.summary != null && r.summary!.trim().isNotEmpty) ...[
            const SizedBox(height: 16),
            Text(
              r.summary!.trim(),
              style: theme.textTheme.bodyMedium?.copyWith(
                height: 1.48,
                color: theme.colorScheme.onSurface.withValues(alpha: 0.84),
              ),
            ),
          ],
          if (r.director.isNotEmpty || r.stars.isNotEmpty) ...[
            const SizedBox(height: 12),
            if (r.director.isNotEmpty)
              Text('${s.director}: ${r.director.join(', ')}', style: theme.textTheme.bodySmall),
            if (r.stars.isNotEmpty)
              Text('${s.stars}: ${r.stars.take(6).join(', ')}', style: theme.textTheme.bodySmall),
          ],
          const SizedBox(height: 20),
          Text(s.availableDownloads, style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
          const SizedBox(height: 10),
          if (_loading)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 20),
              child: Row(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2, color: CinemaColors.accent)),
                  const SizedBox(width: 10),
                  Text(s.loadingEditions),
                ],
              ),
            )
          else if (_error != null)
            Text(_error!, style: TextStyle(color: theme.colorScheme.error))
          else if (_editions.isEmpty)
            Text(s.noEditions, style: theme.textTheme.bodySmall)
          else
            for (final ed in _editions) ...[
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: Card(
                  child: Padding(
                    padding: const EdgeInsets.all(12),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(ed.name, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                        const SizedBox(height: 8),
                        Row(
                          children: [
                            Expanded(
                              child: Wrap(
                                spacing: 5,
                                runSpacing: 5,
                                children: [
                                  if (ed.quality != null && ed.quality!.isNotEmpty) CinemaBadge(ed.quality!, color: CinemaColors.accent),
                                  if (ed.hdr != null && ed.hdr!.isNotEmpty) CinemaBadge(ed.hdr!, color: CinemaColors.warning),
                                  if (ed.audio != null && ed.audio!.isNotEmpty) CinemaBadge(ed.audio!),
                                  if (ed.hasChineseSub) CinemaBadge(s.chineseSub, color: CinemaColors.success),
                                  if (ed.cam) CinemaBadge(s.camWarning, color: theme.colorScheme.error),
                                  if (ed.size > 0) CinemaBadge(formatBytes(ed.size)),
                                  if (ed.seeders > 0) CinemaBadge('↑ ${ed.seeders}'),
                                ],
                              ),
                            ),
                            const SizedBox(width: 8),
                            FilledButton(
                              onPressed: ed.bestLink == null || _downloadingName == ed.name
                                  ? null
                                  : () => unawaited(_downloadEdition(ed)),
                              style: FilledButton.styleFrom(padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8)),
                              child: _downloadingName == ed.name
                                  ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white))
                                  : Text(s.download),
                            ),
                          ],
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ],
        ],
      ),
    );
  }
}
