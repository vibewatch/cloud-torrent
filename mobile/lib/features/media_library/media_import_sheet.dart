import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/management.dart';
import '../../core/models/media.dart';
import '../../core/network/api_client.dart';

class MediaImportSheet extends StatefulWidget {
  const MediaImportSheet({
    super.key,
    required this.api,
    required this.item,
    required this.onImported,
  });

  final CloudTorrentApiClient api;
  final MediaItem item;
  final VoidCallback onImported;

  @override
  State<MediaImportSheet> createState() => _MediaImportSheetState();
}

class _MediaImportSheetState extends State<MediaImportSheet> {
  final _titleCtrl = TextEditingController();
  final _yearCtrl = TextEditingController();
  final _seasonCtrl = TextEditingController();
  final _episodeCtrl = TextEditingController();
  String _category = 'movie';
  String _scope = 'parent';
  MediaImportPlanModel? _plan;
  bool _loading = true;
  bool _committing = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    unawaited(_loadSuggestion());
  }

  @override
  void dispose() {
    _titleCtrl.dispose();
    _yearCtrl.dispose();
    _seasonCtrl.dispose();
    _episodeCtrl.dispose();
    super.dispose();
  }

  Future<void> _loadSuggestion() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final suggested = await widget.api.suggestMediaImport(widget.item.id);
      if (!mounted) return;
      _category = suggested.category.isNotEmpty ? suggested.category : 'movie';
      _titleCtrl.text = suggested.title.isNotEmpty ? suggested.title : widget.item.displayTitle;
      if ((suggested.year ?? 0) > 0) _yearCtrl.text = '${suggested.year}';
      if ((suggested.season ?? 0) > 0) _seasonCtrl.text = '${suggested.season}';
      if ((suggested.episode ?? 0) > 0) _episodeCtrl.text = '${suggested.episode}';
      await _preview();
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  MediaOrganization _buildNaming() => MediaOrganization(
    category: _category,
    title: _titleCtrl.text.trim(),
    year: int.tryParse(_yearCtrl.text.trim()),
    season: int.tryParse(_seasonCtrl.text.trim()),
    episode: int.tryParse(_episodeCtrl.text.trim()),
  );

  Future<void> _preview() async {
    setState(() {
      _loading = true;
      _error = null;
      _plan = null;
    });
    try {
      final plan = await widget.api.previewMediaImport(
        itemId: widget.item.id,
        naming: _buildNaming(),
        scope: _scope,
      );
      if (!mounted) return;
      setState(() {
        _plan = plan;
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

  Future<void> _confirmImport() async {
    final plan = _plan;
    if (plan == null || plan.token.isEmpty) return;
    setState(() {
      _committing = true;
      _error = null;
    });
    try {
      await widget.api.commitMediaImport(
        itemId: widget.item.id,
        naming: plan.naming,
        token: plan.token,
        scope: plan.scope,
      );
      widget.onImported();
      if (mounted) Navigator.pop(context);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _committing = false;
      });
    }
  }

  void _invalidatePlan() {
    if (_plan != null) setState(() => _plan = null);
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
        builder: (_, scrollCtrl) => ListView(
          controller: scrollCtrl,
          padding: const EdgeInsets.fromLTRB(18, 16, 18, 28),
          children: [
            Text(s.organizeAndImport, style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w800)),
            const SizedBox(height: 12),
            SegmentedButton<String>(
              segments: [
                ButtonSegment(value: 'movie', label: Text(s.movies)),
                ButtonSegment(value: 'series', label: Text(s.tvSeries)),
                ButtonSegment(value: 'music', label: Text(s.music)),
              ],
              selected: {_category},
              onSelectionChanged: (sel) {
                setState(() => _category = sel.first);
                _invalidatePlan();
              },
            ),
            const SizedBox(height: 12),
            TextField(
              controller: _titleCtrl,
              onChanged: (_) => _invalidatePlan(),
              decoration: InputDecoration(labelText: s.isZh ? '规范片名' : 'Canonical title'),
            ),
            const SizedBox(height: 10),
            Row(
              children: [
                Expanded(
                  child: TextField(
                    controller: _yearCtrl,
                    keyboardType: TextInputType.number,
                    onChanged: (_) => _invalidatePlan(),
                    decoration: InputDecoration(labelText: s.isZh ? '年份' : 'Year'),
                  ),
                ),
                if (_category == 'series') ...[
                  const SizedBox(width: 8),
                  Expanded(
                    child: TextField(
                      controller: _seasonCtrl,
                      keyboardType: TextInputType.number,
                      onChanged: (_) => _invalidatePlan(),
                      decoration: InputDecoration(labelText: s.isZh ? '季 (S)' : 'Season'),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: TextField(
                      controller: _episodeCtrl,
                      keyboardType: TextInputType.number,
                      onChanged: (_) => _invalidatePlan(),
                      decoration: InputDecoration(labelText: s.isZh ? '集 (E)' : 'Episode'),
                    ),
                  ),
                ],
              ],
            ),
            const SizedBox(height: 10),
            SegmentedButton<String>(
              segments: [
                ButtonSegment(value: 'file', label: Text(s.isZh ? '仅当前文件' : 'File')),
                ButtonSegment(value: 'parent', label: Text(s.isZh ? '所在文件夹' : 'Folder')),
                ButtonSegment(value: 'folder', label: Text(s.isZh ? '整个下载目录' : 'Root')),
              ],
              selected: {_scope},
              onSelectionChanged: (sel) {
                setState(() => _scope = sel.first);
                _invalidatePlan();
              },
            ),
            const SizedBox(height: 12),
            OutlinedButton.icon(
              onPressed: _loading ? null : _preview,
              icon: const Icon(Icons.preview_rounded),
              label: Text(s.isZh ? '预览入库路径' : 'Preview target paths'),
            ),
            if (_error != null) ...[
              const SizedBox(height: 10),
              Text(_error!, style: TextStyle(color: theme.colorScheme.error, fontSize: 13)),
            ],
            if (_loading)
              const Padding(
                padding: EdgeInsets.all(20),
                child: Center(child: CircularProgressIndicator(color: CinemaColors.accent)),
              )
            else if (_plan != null) ...[
              const SizedBox(height: 14),
              Card(
                child: Padding(
                  padding: const EdgeInsets.all(12),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        '${s.isZh ? '目标媒体库' : 'Destination'}: ${_plan!.destination}',
                        style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 13),
                      ),
                      const SizedBox(height: 8),
                      for (final f in _plan!.files)
                        Padding(
                          padding: const EdgeInsets.only(bottom: 4),
                          child: Text('→ ${f.target}', style: const TextStyle(fontSize: 12, color: CinemaColors.success)),
                        ),
                      for (final sub in _plan!.subtitles)
                        Padding(
                          padding: const EdgeInsets.only(bottom: 4),
                          child: Text('CC → ${sub.target}', style: const TextStyle(fontSize: 11.5, color: CinemaColors.info)),
                        ),
                      for (final sk in _plan!.skipped)
                        Padding(
                          padding: const EdgeInsets.only(bottom: 4),
                          child: Text('⊘ ${sk.source} (${sk.reason})', style: theme.textTheme.bodySmall),
                        ),
                    ],
                  ),
                ),
              ),
              const SizedBox(height: 14),
              FilledButton.icon(
                onPressed: _committing ? null : _confirmImport,
                icon: _committing
                    ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white))
                    : const Icon(Icons.check_circle_outline_rounded),
                label: Text(s.isZh ? '确认规范入库' : 'Confirm import'),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
