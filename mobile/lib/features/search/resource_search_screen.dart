import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/search.dart';
import '../../core/utils/formatters.dart';

enum _ProtocolFilter { all, bt, p2p }
enum _SearchSort { health, size, name }

class ResourceSearchScreen extends StatefulWidget {
  const ResourceSearchScreen({super.key, required this.controller});

  final AppController controller;

  @override
  State<ResourceSearchScreen> createState() => _ResourceSearchScreenState();
}

class _ResourceSearchScreenState extends State<ResourceSearchScreen> {
  static const _historyKey = 'cloud_torrent_search_history_v1';
  final _queryCtrl = TextEditingController();
  _ProtocolFilter _protocol = _ProtocolFilter.all;
  _SearchSort _sort = _SearchSort.health;
  int _minSizeGb = 0; // 0 = any, 1 = >= 1 GiB, 5 = >= 5 GiB
  List<String> _history = const [];
  List<SearchResultItem> _results = const [];
  bool _hasMore = false;
  int _page = 1;
  String _lastQuery = '';
  bool _searching = false;
  bool _loadingMore = false;
  String? _error;
  String? _busyLink;

  @override
  void initState() {
    super.initState();
    unawaited(_loadHistory());
  }

  Future<void> _loadHistory() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final saved = prefs.getStringList(_historyKey);
      if (mounted && saved != null) setState(() => _history = saved);
    } catch (_) {}
  }

  Future<void> _recordHistory(String query) async {
    final updated = [query, ..._history.where((e) => e.toLowerCase() != query.toLowerCase())].take(8).toList();
    setState(() => _history = updated);
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setStringList(_historyKey, updated);
    } catch (_) {}
  }

  @override
  void dispose() {
    _queryCtrl.dispose();
    super.dispose();
  }

  Future<void> _runSearch({bool append = false}) async {
    final q = _queryCtrl.text.trim();
    if (q.isEmpty) return;
    final api = widget.controller.client;
    if (api == null) return;

    final nextPage = append ? _page + 1 : 1;
    setState(() {
      if (append) {
        _loadingMore = true;
      } else {
        _searching = true;
        _error = null;
      }
    });

    try {
      if (!append) unawaited(_recordHistory(q));
      final resp = await api.searchResources(q, page: nextPage);
      if (!mounted) return;
      setState(() {
        _lastQuery = q;
        _page = nextPage;
        _hasMore = resp.more;
        _results = append ? [..._results, ...resp.results] : resp.results;
        _searching = false;
        _loadingMore = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _searching = false;
        _loadingMore = false;
      });
    }
  }

  // Non-destructive client-side protocol + size filter + sort so switching never drops results.
  List<SearchResultItem> _visibleResults() {
    final minBytes = _minSizeGb * 1024 * 1024 * 1024;
    final filtered = switch (_protocol) {
      _ProtocolFilter.all => _results,
      _ProtocolFilter.bt => _results.where((r) => r.isBitTorrent).toList(),
      _ProtocolFilter.p2p => _results.where((r) => r.isP2pEd2k).toList(),
    }.where((r) => minBytes == 0 || r.size >= minBytes).toList();

    switch (_sort) {
      case _SearchSort.health:
        filtered.sort((a, b) => b.healthCount.compareTo(a.healthCount));
      case _SearchSort.size:
        filtered.sort((a, b) => b.size.compareTo(a.size));
      case _SearchSort.name:
        filtered.sort((a, b) => a.name.toLowerCase().compareTo(b.name.toLowerCase()));
    }
    return filtered;
  }

  Future<void> _download(SearchResultItem item) async {
    final link = item.bestLink;
    if (link == null) return;
    final s = AppStrings.of(context);
    setState(() => _busyLink = link);
    try {
      await widget.controller.client!.addUrl(link);
      unawaited(widget.controller.refreshState());
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.downloadStarted)));
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    } finally {
      if (mounted) setState(() => _busyLink = null);
    }
  }

  Future<void> _subscribe() async {
    final q = _lastQuery.isNotEmpty ? _lastQuery : _queryCtrl.text.trim();
    if (q.isEmpty) return;
    final s = AppStrings.of(context);
    final proto = switch (_protocol) {
      _ProtocolFilter.all => 'all',
      _ProtocolFilter.bt => 'bt',
      _ProtocolFilter.p2p => 'p2p',
    };
    try {
      await widget.controller.client!.createSearchSubscription(
        name: q,
        query: q,
        protocol: proto,
      );
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.subscriptionCreated)));
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);
    final visible = _visibleResults();

    return Column(
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _queryCtrl,
                      textInputAction: TextInputAction.search,
                      onSubmitted: (_) => unawaited(_runSearch()),
                      decoration: InputDecoration(
                        hintText: s.searchResourcesHint,
                        prefixIcon: const Icon(Icons.search_rounded),
                        suffixIcon: _queryCtrl.text.isNotEmpty
                            ? IconButton(
                                onPressed: () {
                                  _queryCtrl.clear();
                                  setState(() {});
                                },
                                icon: const Icon(Icons.clear_rounded),
                              )
                            : null,
                      ),
                      onChanged: (_) => setState(() {}),
                    ),
                  ),
                  const SizedBox(width: 8),
                  FilledButton(
                    onPressed: _searching ? null : () => unawaited(_runSearch()),
                    child: Text(s.search),
                  ),
                ],
              ),
              const SizedBox(height: 10),
              Row(
                children: [
                  Expanded(
                    child: SingleChildScrollView(
                      scrollDirection: Axis.horizontal,
                      child: Row(
                        children: [
                          ChoiceChip(
                            label: Text('${s.protocolAll} (${_results.length})'),
                            selected: _protocol == _ProtocolFilter.all,
                            onSelected: (_) => setState(() => _protocol = _ProtocolFilter.all),
                          ),
                          const SizedBox(width: 8),
                          ChoiceChip(
                            label: Text('${s.protocolBT} (${_results.where((r) => r.isBitTorrent).length})'),
                            selected: _protocol == _ProtocolFilter.bt,
                            onSelected: (_) => setState(() => _protocol = _ProtocolFilter.bt),
                          ),
                          const SizedBox(width: 8),
                          ChoiceChip(
                            label: Text('${s.protocolP2P} (${_results.where((r) => r.isP2pEd2k).length})'),
                            selected: _protocol == _ProtocolFilter.p2p,
                            onSelected: (_) => setState(() => _protocol = _ProtocolFilter.p2p),
                          ),
                          const SizedBox(width: 8),
                          ChoiceChip(
                            label: Text(_minSizeGb == 0 ? (s.isZh ? '体积不限' : 'Any size') : '≥ $_minSizeGb GiB'),
                            selected: _minSizeGb > 0,
                            onSelected: (_) => setState(() => _minSizeGb = _minSizeGb == 0 ? 1 : (_minSizeGb == 1 ? 5 : 0)),
                          ),
                          const SizedBox(width: 8),
                          PopupMenuButton<_SearchSort>(
                            onSelected: (v) => setState(() => _sort = v),
                            itemBuilder: (_) => [
                              PopupMenuItem(value: _SearchSort.health, child: Text(s.isZh ? '按健康度' : 'Seeders / Sources')),
                              PopupMenuItem(value: _SearchSort.size, child: Text(s.isZh ? '按体积' : 'Size')),
                              PopupMenuItem(value: _SearchSort.name, child: Text(s.isZh ? '按名称' : 'Name')),
                            ],
                            child: Chip(
                              avatar: const Icon(Icons.sort_rounded, size: 16),
                              label: Text(s.isZh ? '排序' : 'Sort'),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                  if (_lastQuery.isNotEmpty)
                    IconButton(
                      tooltip: s.subscribeSearch,
                      onPressed: () => unawaited(_subscribe()),
                      icon: const Icon(Icons.rss_feed_rounded, color: CinemaColors.accent),
                    ),
                ],
              ),
              if (_lastQuery.isEmpty && _history.isNotEmpty) ...[
                const SizedBox(height: 8),
                Wrap(
                  spacing: 6,
                  runSpacing: 6,
                  children: [
                    for (final h in _history)
                      ActionChip(
                        avatar: const Icon(Icons.history_rounded, size: 15),
                        label: Text(h),
                        onPressed: () {
                          _queryCtrl.text = h;
                          unawaited(_runSearch());
                        },
                      ),
                  ],
                ),
              ],
            ],
          ),
        ),
        Expanded(
          child: _searching
              ? const Center(child: CircularProgressIndicator(color: CinemaColors.accent))
              : _error != null
                  ? Center(
                      child: Padding(
                        padding: const EdgeInsets.all(24),
                        child: Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Text(_error!, textAlign: TextAlign.center),
                            const SizedBox(height: 12),
                            FilledButton(onPressed: () => unawaited(_runSearch()), child: Text(s.retry)),
                          ],
                        ),
                      ),
                    )
                  : _lastQuery.isEmpty
                      ? Center(
                          child: Padding(
                            padding: const EdgeInsets.all(28),
                            child: Column(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Icon(Icons.travel_explore_rounded, size: 48, color: theme.colorScheme.onSurface.withValues(alpha: 0.35)),
                                const SizedBox(height: 12),
                                Text(
                                  s.searchEmptyPrompt,
                                  textAlign: TextAlign.center,
                                  style: theme.textTheme.bodyMedium?.copyWith(color: theme.colorScheme.onSurface.withValues(alpha: 0.68)),
                                ),
                              ],
                            ),
                          ),
                        )
                      : visible.isEmpty
                          ? Center(child: Text(s.noSearchResults))
                          : ListView.separated(
                              padding: const EdgeInsets.fromLTRB(16, 4, 16, 24),
                              itemCount: visible.length + (_hasMore ? 1 : 0),
                              separatorBuilder: (_, _) => const SizedBox(height: 8),
                              itemBuilder: (_, index) {
                                if (index == visible.length) {
                                  return Center(
                                    child: OutlinedButton(
                                      onPressed: _loadingMore ? null : () => unawaited(_runSearch(append: true)),
                                      child: _loadingMore
                                          ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2))
                                          : Text(s.loadMore),
                                    ),
                                  );
                                }
                                final item = visible[index];
                                final link = item.bestLink;
                                final busy = link != null && _busyLink == link;
                                return Card(
                                  child: Padding(
                                    padding: const EdgeInsets.all(12),
                                    child: Column(
                                      crossAxisAlignment: CrossAxisAlignment.start,
                                      children: [
                                        Text(
                                          item.name,
                                          maxLines: 2,
                                          overflow: TextOverflow.ellipsis,
                                          style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13.5),
                                        ),
                                        const SizedBox(height: 8),
                                        Row(
                                          children: [
                                            Expanded(
                                              child: Wrap(
                                                spacing: 6,
                                                runSpacing: 4,
                                                children: [
                                                  _ProtoTag(protocolDisplayLabel(item.protocol), isEd2k: item.isP2pEd2k),
                                                  if (item.size > 0) _MetaText(formatBytes(item.size)),
                                                  if (item.healthCount > 0) _MetaText('↑ ${item.healthCount}'),
                                                  if (item.provider.isNotEmpty) _MetaText(item.provider),
                                                ],
                                              ),
                                            ),
                                            if (link != null)
                                              IconButton(
                                                tooltip: s.copyLink,
                                                icon: const Icon(Icons.copy_rounded, size: 18),
                                                onPressed: () {
                                                  unawaited(Clipboard.setData(ClipboardData(text: link)));
                                                  ScaffoldMessenger.of(context).showSnackBar(
                                                    SnackBar(content: Text(s.linkCopied)),
                                                  );
                                                },
                                              ),
                                            FilledButton(
                                              onPressed: link == null || busy ? null : () => unawaited(_download(item)),
                                              style: FilledButton.styleFrom(
                                                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                                              ),
                                              child: busy
                                                  ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white))
                                                  : Text(s.download),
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
      ],
    );
  }
}

class _ProtoTag extends StatelessWidget {
  const _ProtoTag(this.label, {required this.isEd2k});

  final String label;
  final bool isEd2k;

  @override
  Widget build(BuildContext context) {
    final c = isEd2k ? CinemaColors.info : CinemaColors.accent;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: c.withValues(alpha: 0.16),
        borderRadius: BorderRadius.circular(5),
      ),
      child: Text(label, style: TextStyle(fontSize: 11, fontWeight: FontWeight.w700, color: c)),
    );
  }
}

class _MetaText extends StatelessWidget {
  const _MetaText(this.text);

  final String text;

  @override
  Widget build(BuildContext context) {
    return Text(
      text,
      style: TextStyle(
        fontSize: 11.5,
        color: Theme.of(context).colorScheme.onSurface.withValues(alpha: 0.68),
      ),
    );
  }
}
