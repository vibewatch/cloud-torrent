import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/media.dart';
import '../../core/utils/formatters.dart';
import '../../core/widgets/poster_image.dart';
import 'media_detail_screen.dart';

enum _LibraryFilter { all, continueWatching, unwatched, favorites, movie, series, music }
enum _LibrarySort { recent, title, rating, year, size }

class _LibraryEntry {
  _LibraryEntry({
    required this.primary,
    required this.members,
  });

  final MediaItem primary;
  final List<MediaItem> members;
}

class MediaLibraryScreen extends StatefulWidget {
  const MediaLibraryScreen({super.key, required this.controller});

  final AppController controller;

  @override
  State<MediaLibraryScreen> createState() => _MediaLibraryScreenState();
}

class _MediaLibraryScreenState extends State<MediaLibraryScreen> {
  final _searchCtrl = TextEditingController();
  Timer? _searchDebounce;
  String _debouncedQuery = '';
  List<MediaItem> _items = const [];
  List<MediaLocation> _locations = const [];
  String? _selectedLocationId;
  String? _selectedGenre;
  int? _selectedYear;
  _LibraryFilter _filter = _LibraryFilter.all;
  _LibrarySort _sort = _LibrarySort.recent;
  bool _loading = true;
  String? _error;

  // Memoized derived entries to avoid O(N log N) re-grouping on unrelated rebuilds.
  List<_LibraryEntry>? _cachedEntries;
  Object? _cachedEntriesKey;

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
        api.getMediaLibrary(storage: 'stored', locationId: _selectedLocationId),
        widget.controller.refreshWatchHistory(),
      ]);
      if (!mounted) return;
      final lib = results[0] as MediaLibraryResponse;
      setState(() {
        _items = lib.items;
        _locations = lib.locations;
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

  List<_LibraryEntry> _buildEntries() {
    final q = _debouncedQuery;
    final key = (
      _items,
      q,
      _selectedGenre,
      _selectedYear,
      _filter,
      _sort,
      widget.controller.watchHistoryVersion.value,
    );
    if (_cachedEntries != null && _cachedEntriesKey == key) {
      return _cachedEntries!;
    }
    final grouped = <String, List<MediaItem>>{};
    for (final item in _items) {
      if (q.isNotEmpty) {
        final inTitle = item.displayTitle.toLowerCase().contains(q) || item.fileName.toLowerCase().contains(q);
        final inCast = item.catalog?.stars.any((p) => p.toLowerCase().contains(q)) == true;
        final inDir = item.catalog?.director.any((p) => p.toLowerCase().contains(q)) == true;
        final inGenre = item.catalog?.genres.any((g) => g.toLowerCase().contains(q)) == true;
        if (!inTitle && !inCast && !inDir && !inGenre) {
          continue;
        }
      }
      final String key;
      if (item.effectiveCategory == 'series') {
        key = 'series:${item.displayTitle.toLowerCase()}';
      } else if (item.effectiveCategory == 'movie') {
        if (item.catalog != null && item.catalog!.id.isNotEmpty) {
          key = 'movie:cat:${item.catalog!.id}';
        } else if (item.year > 1900) {
          key = 'movie:ty:${item.displayTitle.toLowerCase()}:${item.year}';
        } else {
          key = 'single:${item.id}';
        }
      } else {
        key = 'single:${item.id}';
      }
      grouped.putIfAbsent(key, () => []).add(item);
    }

    final entries = <_LibraryEntry>[];
    for (final members in grouped.values) {
      members.sort((a, b) {
        final sCmp = (a.season ?? 0).compareTo(b.season ?? 0);
        if (sCmp != 0) return sCmp;
        final eCmp = (a.episode ?? 0).compareTo(b.episode ?? 0);
        if (eCmp != 0) return eCmp;
        return a.fileName.compareTo(b.fileName);
      });
      final primary = members.first;
      if (_selectedGenre != null && !(primary.catalog?.genres.contains(_selectedGenre) ?? false)) {
        continue;
      }
      if (_selectedYear != null && primary.year != _selectedYear) {
        continue;
      }
      final anyInProgress = members.any((m) => widget.controller.historyForMediaItem(m.id)?.isInProgress == true);
      final anyFavorite = members.any((m) => widget.controller.historyForMediaItem(m.id)?.favorite == true);
      final allWatched = members.every((m) => widget.controller.historyForMediaItem(m.id)?.completed == true);

      final keep = switch (_filter) {
        _LibraryFilter.all => true,
        _LibraryFilter.continueWatching => anyInProgress,
        _LibraryFilter.unwatched => !allWatched,
        _LibraryFilter.favorites => anyFavorite,
        _LibraryFilter.movie => primary.effectiveCategory == 'movie',
        _LibraryFilter.series => primary.effectiveCategory == 'series',
        _LibraryFilter.music => primary.effectiveCategory == 'music',
      };
      if (keep) {
        entries.add(_LibraryEntry(primary: primary, members: members));
      }
    }

    if (_filter == _LibraryFilter.continueWatching) {
      entries.sort((a, b) => _latestUpdatedAt(b.members).compareTo(_latestUpdatedAt(a.members)));
    } else {
      switch (_sort) {
        case _LibrarySort.recent:
          break;
        case _LibrarySort.title:
          entries.sort((a, b) => a.primary.displayTitle.toLowerCase().compareTo(b.primary.displayTitle.toLowerCase()));
        case _LibrarySort.rating:
          entries.sort((a, b) => (b.primary.catalog?.rating ?? 0).compareTo(a.primary.catalog?.rating ?? 0));
        case _LibrarySort.year:
          entries.sort((a, b) => b.primary.year.compareTo(a.primary.year));
        case _LibrarySort.size:
          entries.sort((a, b) => b.primary.size.compareTo(a.primary.size));
      }
    }
    _cachedEntries = entries;
    _cachedEntriesKey = key;
    return entries;
  }

  List<String> _availableGenres() {
    final set = <String>{};
    for (final it in _items) {
      if (it.catalog != null) set.addAll(it.catalog!.genres);
    }
    return set.toList()..sort();
  }

  List<int> _availableYears() {
    final set = <int>{};
    for (final it in _items) {
      if (it.year > 1900) set.add(it.year);
    }
    return set.toList()..sort((a, b) => b.compareTo(a));
  }

  int _latestUpdatedAt(List<MediaItem> members) {
    var latest = 0;
    for (final m in members) {
      final ts = widget.controller.historyForMediaItem(m.id)?.updatedAt ?? 0;
      if (ts > latest) latest = ts;
    }
    return latest;
  }

  double _bestProgress(List<MediaItem> members) {
    for (final m in members) {
      final hist = widget.controller.historyForMediaItem(m.id);
      if (hist != null && hist.isInProgress) {
        return hist.progressFraction;
      }
    }
    return 0;
  }

  int _activeAdvancedFilterCount() {
    var count = 0;
    if (_filter == _LibraryFilter.continueWatching ||
        _filter == _LibraryFilter.unwatched ||
        _filter == _LibraryFilter.favorites) {
      count++;
    }
    if (_selectedGenre != null) count++;
    if (_selectedYear != null) count++;
    if (_selectedLocationId != null) count++;
    if (_sort != _LibrarySort.recent) count++;
    return count;
  }

  Future<void> _openFilterSheet() async {
    final s = AppStrings.of(context);
    final genres = _availableGenres();
    final years = _availableYears();
    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Theme.of(context).colorScheme.surface,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setSheetState) {
          void apply(VoidCallback fn) {
            setState(fn);
            setSheetState(() {});
          }
          return SafeArea(
            child: Padding(
              padding: const EdgeInsets.fromLTRB(20, 16, 20, 24),
              child: SingleChildScrollView(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: Text(
                            s.isZh ? '筛选与排序' : 'Filter & Sort',
                            style: Theme.of(ctx).textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w700),
                          ),
                        ),
                        TextButton(
                          onPressed: () {
                            final locChanged = _selectedLocationId != null;
                            apply(() {
                              if (_filter == _LibraryFilter.continueWatching ||
                                  _filter == _LibraryFilter.unwatched ||
                                  _filter == _LibraryFilter.favorites) {
                                _filter = _LibraryFilter.all;
                              }
                              _selectedGenre = null;
                              _selectedYear = null;
                              _selectedLocationId = null;
                              _sort = _LibrarySort.recent;
                            });
                            if (locChanged) unawaited(_load());
                          },
                          child: Text(s.clear),
                        ),
                      ],
                    ),
                    const SizedBox(height: 12),
                    Text(s.isZh ? '观看状态' : 'Status', style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 8,
                      runSpacing: 8,
                      children: [
                        _FilterChip(
                          label: s.continueWatching,
                          icon: Icons.play_circle_outline_rounded,
                          selected: _filter == _LibraryFilter.continueWatching,
                          onTap: () => apply(() => _filter = _filter == _LibraryFilter.continueWatching ? _LibraryFilter.all : _LibraryFilter.continueWatching),
                        ),
                        _FilterChip(
                          label: s.unwatched,
                          selected: _filter == _LibraryFilter.unwatched,
                          onTap: () => apply(() => _filter = _filter == _LibraryFilter.unwatched ? _LibraryFilter.all : _LibraryFilter.unwatched),
                        ),
                        _FilterChip(
                          label: s.favorites,
                          icon: Icons.favorite_outline_rounded,
                          selected: _filter == _LibraryFilter.favorites,
                          onTap: () => apply(() => _filter = _filter == _LibraryFilter.favorites ? _LibraryFilter.all : _LibraryFilter.favorites),
                        ),
                      ],
                    ),
                    const SizedBox(height: 16),
                    Text(s.isZh ? '排序方式' : 'Sort by', style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 8,
                      runSpacing: 8,
                      children: [
                        for (final entry in [
                          (_LibrarySort.recent, s.isZh ? '最近入库' : 'Recently added'),
                          (_LibrarySort.title, s.isZh ? '按标题' : 'Title'),
                          (_LibrarySort.rating, s.isZh ? '按评分' : 'Rating'),
                          (_LibrarySort.year, s.isZh ? '按年份' : 'Year'),
                          (_LibrarySort.size, s.isZh ? '按体积' : 'Size'),
                        ])
                          _FilterChip(
                            label: entry.$2,
                            selected: _sort == entry.$1,
                            onTap: () => apply(() => _sort = entry.$1),
                          ),
                      ],
                    ),
                    if (genres.isNotEmpty) ...[
                      const SizedBox(height: 16),
                      Text(s.isZh ? '类型' : 'Genre', style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                      const SizedBox(height: 8),
                      Wrap(
                        spacing: 8,
                        runSpacing: 8,
                        children: [
                          for (final g in genres.take(12))
                            _FilterChip(
                              label: g,
                              selected: _selectedGenre == g,
                              onTap: () => apply(() => _selectedGenre = _selectedGenre == g ? null : g),
                            ),
                        ],
                      ),
                    ],
                    if (years.isNotEmpty) ...[
                      const SizedBox(height: 16),
                      Text(s.isZh ? '年份' : 'Year', style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                      const SizedBox(height: 8),
                      Wrap(
                        spacing: 8,
                        runSpacing: 8,
                        children: [
                          for (final y in years.take(10))
                            _FilterChip(
                              label: '$y',
                              selected: _selectedYear == y,
                              onTap: () => apply(() => _selectedYear = _selectedYear == y ? null : y),
                            ),
                        ],
                      ),
                    ],
                    if (_locations.length > 1) ...[
                      const SizedBox(height: 16),
                      Text(s.isZh ? '存储位置' : 'Storage location', style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                      const SizedBox(height: 8),
                      Wrap(
                        spacing: 8,
                        runSpacing: 8,
                        children: [
                          _FilterChip(
                            label: s.all,
                            selected: _selectedLocationId == null,
                            onTap: () {
                              apply(() => _selectedLocationId = null);
                              unawaited(_load());
                            },
                          ),
                          for (final loc in _locations)
                            _FilterChip(
                              label: loc.name,
                              selected: _selectedLocationId == loc.id,
                              onTap: () {
                                apply(() => _selectedLocationId = loc.id);
                                unawaited(_load());
                              },
                            ),
                        ],
                      ),
                    ],
                  ],
                ),
              ),
            ),
          );
        },
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);

    // Listen ONLY to watchHistoryVersion (not global AppController) so 4s download
    // polls never trigger O(N log N) media-library re-grouping or poster repaints.
    return ValueListenableBuilder<int>(
      valueListenable: widget.controller.watchHistoryVersion,
      builder: (context, _, _) {
        final api = widget.controller.client;
        if (api == null) return const SizedBox.shrink();
        final entries = _buildEntries();
        final filterCount = _activeAdvancedFilterCount();

        return RefreshIndicator(
          color: CinemaColors.accent,
          onRefresh: _load,
          child: CustomScrollView(
            slivers: [
              SliverPadding(
                padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
                sliver: SliverToBoxAdapter(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        children: [
                          Expanded(
                            child: TextField(
                              controller: _searchCtrl,
                              onChanged: _onSearchChanged,
                              decoration: InputDecoration(
                                hintText: s.searchLibraryHint,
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
                          ),
                          const SizedBox(width: 8),
                          Badge(
                            isLabelVisible: filterCount > 0,
                            label: Text('$filterCount'),
                            backgroundColor: CinemaColors.accent,
                            child: IconButton.filledTonal(
                              tooltip: s.isZh ? '筛选与排序' : 'Filter & Sort',
                              onPressed: _openFilterSheet,
                              icon: const Icon(Icons.tune_rounded),
                            ),
                          ),
                        ],
                      ),
                      const SizedBox(height: 10),
                      SingleChildScrollView(
                        scrollDirection: Axis.horizontal,
                        child: Row(
                          children: [
                            _FilterChip(
                              label: s.all,
                              selected: _filter == _LibraryFilter.all,
                              onTap: () => setState(() => _filter = _LibraryFilter.all),
                            ),
                            _FilterChip(
                              label: s.movies,
                              selected: _filter == _LibraryFilter.movie,
                              onTap: () => setState(() => _filter = _LibraryFilter.movie),
                            ),
                            _FilterChip(
                              label: s.tvSeries,
                              selected: _filter == _LibraryFilter.series,
                              onTap: () => setState(() => _filter = _LibraryFilter.series),
                            ),
                            _FilterChip(
                              label: s.music,
                              selected: _filter == _LibraryFilter.music,
                              onTap: () => setState(() => _filter = _LibraryFilter.music),
                            ),
                          ],
                        ),
                      ),
                      if (filterCount > 0) ...[
                        const SizedBox(height: 8),
                        Wrap(
                          spacing: 6,
                          runSpacing: 6,
                          children: [
                            if (_filter == _LibraryFilter.continueWatching)
                              InputChip(
                                label: Text(s.continueWatching),
                                onDeleted: () => setState(() => _filter = _LibraryFilter.all),
                              ),
                            if (_filter == _LibraryFilter.unwatched)
                              InputChip(
                                label: Text(s.unwatched),
                                onDeleted: () => setState(() => _filter = _LibraryFilter.all),
                              ),
                            if (_filter == _LibraryFilter.favorites)
                              InputChip(
                                label: Text(s.favorites),
                                onDeleted: () => setState(() => _filter = _LibraryFilter.all),
                              ),
                            if (_selectedGenre != null)
                              InputChip(
                                label: Text(_selectedGenre!),
                                onDeleted: () => setState(() => _selectedGenre = null),
                              ),
                            if (_selectedYear != null)
                              InputChip(
                                label: Text('$_selectedYear'),
                                onDeleted: () => setState(() => _selectedYear = null),
                              ),
                            if (_selectedLocationId != null)
                              InputChip(
                                label: Text(
                                  _locations
                                      .where((l) => l.id == _selectedLocationId)
                                      .map((l) => l.name)
                                      .firstOrNull ??
                                      _selectedLocationId!,
                                ),
                                onDeleted: () {
                                  setState(() => _selectedLocationId = null);
                                  unawaited(_load());
                                },
                              ),
                          ],
                        ),
                      ],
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
                child: Padding(
                  padding: const EdgeInsets.all(24),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(_error!, textAlign: TextAlign.center),
                      const SizedBox(height: 12),
                      FilledButton(onPressed: _load, child: Text(s.retry)),
                    ],
                  ),
                ),
              ),
            )
          else if (entries.isEmpty)
            SliverFillRemaining(
              child: Center(
                child: Padding(
                  padding: const EdgeInsets.all(28),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(Icons.video_library_outlined, size: 48, color: theme.colorScheme.onSurface.withValues(alpha: 0.35)),
                      const SizedBox(height: 12),
                      Text(s.emptyLibraryTitle, style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w700)),
                      const SizedBox(height: 6),
                      Text(
                        s.emptyLibraryBody,
                        textAlign: TextAlign.center,
                        style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.onSurface.withValues(alpha: 0.65)),
                      ),
                    ],
                  ),
                ),
              ),
            )
          else
            SliverPadding(
              padding: const EdgeInsets.fromLTRB(16, 6, 16, 24),
              sliver: SliverGrid(
                gridDelegate: const SliverGridDelegateWithMaxCrossAxisExtent(
                  maxCrossAxisExtent: 175,
                  mainAxisSpacing: 14,
                  crossAxisSpacing: 12,
                  childAspectRatio: 0.57,
                ),
                delegate: SliverChildBuilderDelegate(
                  (_, index) {
                    final entry = entries[index];
                    final item = entry.primary;
                    final progress = _bestProgress(entry.members);
                    final fav = entry.members.any((m) => widget.controller.historyForMediaItem(m.id)?.favorite == true);
                    final tvMode = widget.controller.playerPrefs.tvFocusMode;
                    final card = InkWell(
                      borderRadius: BorderRadius.circular(12),
                      onTap: () async {
                        final filterPerson = await Navigator.of(context).push<String?>(
                          MaterialPageRoute<String?>(
                            builder: (_) => MediaDetailScreen(
                              controller: widget.controller,
                              primaryItem: item,
                              episodes: entry.members,
                            ),
                          ),
                        );
                        if (!mounted) return;
                        if (filterPerson != null && filterPerson.trim().isNotEmpty) {
                          final next = filterPerson.trim();
                          _searchCtrl.text = next;
                          _debouncedQuery = next.toLowerCase();
                        }
                        setState(() {});
                      },
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Expanded(
                            child: Stack(
                              fit: StackFit.expand,
                              children: [
                                AuthenticatedPoster(
                                  client: api,
                                  path: item.posterPath,
                                  fallbackTitle: item.displayTitle,
                                ),
                                if (entry.members.length > 1)
                                  Positioned(
                                    top: 6,
                                    left: 6,
                                    child: Container(
                                      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                      decoration: BoxDecoration(
                                        color: Colors.black.withValues(alpha: 0.72),
                                        borderRadius: BorderRadius.circular(6),
                                      ),
                                      child: Text(
                                        '${entry.members.length} EP',
                                        style: const TextStyle(color: Colors.white, fontSize: 10.5, fontWeight: FontWeight.w700),
                                      ),
                                    ),
                                  ),
                                if (fav)
                                  const Positioned(
                                    top: 6,
                                    right: 6,
                                    child: Icon(Icons.favorite_rounded, color: CinemaColors.accent, size: 18),
                                  ),
                                if (progress > 0)
                                  Positioned(
                                    left: 0,
                                    right: 0,
                                    bottom: 0,
                                    child: ClipRRect(
                                      borderRadius: const BorderRadius.vertical(bottom: Radius.circular(12)),
                                      child: LinearProgressIndicator(
                                        value: progress,
                                        minHeight: 4,
                                        color: CinemaColors.accent,
                                        backgroundColor: Colors.black45,
                                      ),
                                    ),
                                  ),
                              ],
                            ),
                          ),
                          const SizedBox(height: 6),
                          Text(
                            item.displayTitle,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13),
                          ),
                          Text(
                            [
                              if (item.year > 0) '${item.year}',
                              if (item.organization?.resolution != null) item.organization!.resolution!,
                              if (item.size > 0 && entry.members.length == 1) formatBytes(item.size),
                            ].join(' · '),
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: theme.textTheme.bodySmall?.copyWith(
                              fontSize: 11.5,
                              color: theme.colorScheme.onSurface.withValues(alpha: 0.62),
                            ),
                          ),
                        ],
                      ),
                    );
                    if (!tvMode) return RepaintBoundary(child: card);
                    return RepaintBoundary(
                      child: Focus(
                        child: Builder(
                          builder: (focusCtx) {
                            final focused = Focus.of(focusCtx).hasFocus;
                            return Container(
                              decoration: BoxDecoration(
                                borderRadius: BorderRadius.circular(14),
                                border: focused ? Border.all(color: CinemaColors.accent, width: 3.0) : null,
                              ),
                              padding: focused ? const EdgeInsets.all(2) : EdgeInsets.zero,
                              child: card,
                            );
                          },
                        ),
                      ),
                    );
                  },
                  childCount: entries.length,
                  addAutomaticKeepAlives: false,
                ),
              ),
            ),
        ],
      ),
        );
      },
    );
  }
}

class _FilterChip extends StatelessWidget {
  const _FilterChip({
    required this.label,
    required this.selected,
    required this.onTap,
    this.icon,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;
  final IconData? icon;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(right: 8),
      child: ChoiceChip(
        avatar: icon != null ? Icon(icon, size: 16) : null,
        label: Text(label),
        selected: selected,
        onSelected: (_) => onTap(),
      ),
    );
  }
}
