import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/management.dart';
import '../../core/models/media.dart';
import '../../core/network/api_client.dart';
import '../../core/widgets/poster_image.dart';

class MetadataMatcherSheet extends StatefulWidget {
  const MetadataMatcherSheet({
    super.key,
    required this.api,
    required this.item,
    required this.onBound,
  });

  final CloudTorrentApiClient api;
  final MediaItem item;
  final VoidCallback onBound;

  @override
  State<MetadataMatcherSheet> createState() => _MetadataMatcherSheetState();
}

class _MetadataMatcherSheetState extends State<MetadataMatcherSheet> {
  late final TextEditingController _queryCtrl;
  late final TextEditingController _yearCtrl;
  late String _kind;
  List<MetadataCandidateModel> _candidates = const [];
  bool _loading = true;
  String? _bindingId;
  String? _error;

  @override
  void initState() {
    super.initState();
    _queryCtrl = TextEditingController(text: widget.item.displayTitle);
    _yearCtrl = TextEditingController(text: widget.item.year > 0 ? '${widget.item.year}' : '');
    _kind = widget.item.effectiveCategory == 'series' ? 'series' : 'movie';
    unawaited(_search());
  }

  @override
  void dispose() {
    _queryCtrl.dispose();
    _yearCtrl.dispose();
    super.dispose();
  }

  Future<void> _search() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final list = await widget.api.searchMetadataCandidates(
        itemId: widget.item.id,
        query: _queryCtrl.text.trim(),
        kind: _kind,
        year: int.tryParse(_yearCtrl.text.trim()),
      );
      if (!mounted) return;
      setState(() {
        _candidates = list;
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

  Future<void> _bind(MetadataCandidateModel c) async {
    setState(() {
      _bindingId = c.id;
      _error = null;
    });
    try {
      await widget.api.bindMediaMetadata(
        itemId: widget.item.id,
        candidateId: c.id,
        kind: c.kind,
        scope: 'group',
      );
      widget.onBound();
      if (mounted) Navigator.pop(context);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _bindingId = null;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);

    return SafeArea(
      child: DraggableScrollableSheet(
        initialChildSize: 0.82,
        minChildSize: 0.5,
        maxChildSize: 0.95,
        expand: false,
        builder: (_, scrollCtrl) => Column(
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 14, 16, 8),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(s.matchMetadata, style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w800)),
                  const SizedBox(height: 10),
                  SegmentedButton<String>(
                    segments: [
                      ButtonSegment(value: 'movie', label: Text(s.movies)),
                      ButtonSegment(value: 'series', label: Text(s.tvSeries)),
                    ],
                    selected: {_kind},
                    onSelectionChanged: (sel) {
                      setState(() => _kind = sel.first);
                      unawaited(_search());
                    },
                  ),
                  const SizedBox(height: 10),
                  Row(
                    children: [
                      Expanded(
                        flex: 3,
                        child: TextField(
                          controller: _queryCtrl,
                          textInputAction: TextInputAction.search,
                          onSubmitted: (_) => unawaited(_search()),
                          decoration: InputDecoration(
                            isDense: true,
                            hintText: s.isZh ? '片名 / IMDb (tt...) / 豆瓣 (db...)' : 'Title, IMDb (tt...), or Douban ID',
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: TextField(
                          controller: _yearCtrl,
                          keyboardType: TextInputType.number,
                          decoration: InputDecoration(isDense: true, hintText: s.isZh ? '年份' : 'Year'),
                        ),
                      ),
                      const SizedBox(width: 8),
                      FilledButton(onPressed: _loading ? null : _search, child: Text(s.search)),
                    ],
                  ),
                ],
              ),
            ),
            if (_error != null)
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 16),
                child: Text(_error!, style: TextStyle(color: theme.colorScheme.error, fontSize: 13)),
              ),
            Expanded(
              child: _loading
                  ? const Center(child: CircularProgressIndicator(color: CinemaColors.accent))
                  : _candidates.isEmpty
                      ? Center(child: Text(s.noSearchResults))
                      : ListView.separated(
                          controller: scrollCtrl,
                          padding: const EdgeInsets.fromLTRB(16, 4, 16, 20),
                          itemCount: _candidates.length,
                          separatorBuilder: (_, _) => const SizedBox(height: 8),
                          itemBuilder: (_, idx) {
                            final c = _candidates[idx];
                            final busy = _bindingId == c.id;
                            return Card(
                              child: ListTile(
                                contentPadding: const EdgeInsets.all(10),
                                leading: SizedBox(
                                  width: 48,
                                  height: 70,
                                  child: AuthenticatedPoster(
                                    client: widget.api,
                                    path: c.poster,
                                    fallbackTitle: c.name,
                                    borderRadius: BorderRadius.circular(6),
                                  ),
                                ),
                                title: Text(c.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700)),
                                subtitle: Text(
                                  [
                                    if (c.year > 0) '${c.year}',
                                    c.id,
                                    if (c.rating != null && c.rating! > 0) '★ ${c.rating!.toStringAsFixed(1)}',
                                  ].join(' · '),
                                  maxLines: 2,
                                ),
                                trailing: busy
                                    ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2))
                                    : FilledButton(
                                        onPressed: _bindingId != null ? null : () => unawaited(_bind(c)),
                                        child: Text(s.confirm),
                                      ),
                              ),
                            );
                          },
                        ),
            ),
          ],
        ),
      ),
    );
  }
}
