import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';

import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/media.dart';
import '../../core/models/player_prefs.dart';
import '../../core/network/api_client.dart';
import '../../core/utils/formatters.dart';

class PlayerBookmark {
  const PlayerBookmark({required this.seconds, required this.label});

  final double seconds;
  final String label;

  Map<String, dynamic> toJson() => {'seconds': seconds, 'label': label};

  factory PlayerBookmark.fromJson(Map<String, dynamic> json) => PlayerBookmark(
    seconds: (json['seconds'] as num?)?.toDouble() ?? 0,
    label: (json['label'] as String?) ?? '',
  );
}

class OnlineSubtitlesSheet extends StatefulWidget {
  const OnlineSubtitlesSheet({
    super.key,
    required this.api,
    required this.itemId,
    required this.strings,
    required this.onApply,
    required this.onSaved,
  });

  final CloudTorrentApiClient api;
  final String itemId;
  final AppStrings strings;
  final Future<void> Function(OnlineSubtitleResult sub, String vttContent) onApply;
  final VoidCallback onSaved;

  @override
  State<OnlineSubtitlesSheet> createState() => _OnlineSubtitlesSheetState();
}

class _OnlineSubtitlesSheetState extends State<OnlineSubtitlesSheet> {
  final _queryCtrl = TextEditingController();
  List<OnlineSubtitleResult> _results = const [];
  bool _loading = true;
  String? _error;
  String? _busyId;

  @override
  void initState() {
    super.initState();
    unawaited(_search());
  }

  @override
  void dispose() {
    _queryCtrl.dispose();
    super.dispose();
  }

  Future<void> _search() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final list = await widget.api.searchOnlineSubtitles(
        itemId: widget.itemId,
        query: _queryCtrl.text.trim().isEmpty ? null : _queryCtrl.text.trim(),
      );
      if (!mounted) return;
      setState(() {
        _results = list;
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

  @override
  Widget build(BuildContext context) {
    final s = widget.strings;
    return SafeArea(
      child: DraggableScrollableSheet(
        initialChildSize: 0.76,
        minChildSize: 0.45,
        maxChildSize: 0.94,
        expand: false,
        builder: (_, scrollCtrl) => Column(
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 14, 16, 8),
              child: Row(
                children: [
                  Expanded(
                    child: Text(s.onlineSubtitles, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
                  ),
                  IconButton(onPressed: _search, icon: const Icon(Icons.refresh_rounded)),
                ],
              ),
            ),
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
              child: Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _queryCtrl,
                      textInputAction: TextInputAction.search,
                      onSubmitted: (_) => unawaited(_search()),
                      decoration: InputDecoration(
                        isDense: true,
                        hintText: s.searchCatalogHint,
                        prefixIcon: const Icon(Icons.search_rounded, size: 18),
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  FilledButton(onPressed: _search, child: Text(s.search)),
                ],
              ),
            ),
            if (_loading)
              Expanded(
                child: Center(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      const CircularProgressIndicator(color: CinemaColors.accent),
                      const SizedBox(height: 12),
                      Text(s.searchingSubtitles, style: const TextStyle(color: Colors.white70)),
                    ],
                  ),
                ),
              )
            else if (_error != null)
              Expanded(
                child: Center(
                  child: Padding(
                    padding: const EdgeInsets.all(20),
                    child: Text(_error!, style: TextStyle(color: Theme.of(context).colorScheme.error)),
                  ),
                ),
              )
            else if (_results.isEmpty)
              Expanded(
                child: Center(child: Text(s.noSubtitlesFound, style: const TextStyle(color: Colors.white70))),
              )
            else
              Expanded(
                child: ListView.separated(
                  controller: scrollCtrl,
                  padding: const EdgeInsets.fromLTRB(16, 4, 16, 16),
                  itemCount: _results.length,
                  separatorBuilder: (_, _) => const Divider(height: 1),
                  itemBuilder: (_, i) {
                    final sub = _results[i];
                    final busy = _busyId == sub.id;
                    return ListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(sub.name, maxLines: 2, overflow: TextOverflow.ellipsis),
                      subtitle: Text(
                        [
                          sub.language,
                          if (sub.provider.isNotEmpty) sub.provider,
                          if (sub.hashMatched) 'HASH MATCH',
                        ].join(' · '),
                      ),
                      trailing: busy
                          ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2))
                          : Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                IconButton(
                                  tooltip: s.saveSubtitlePermanently,
                                  icon: const Icon(Icons.save_alt_rounded),
                                  onPressed: () async {
                                    setState(() => _busyId = sub.id);
                                    try {
                                      await widget.api.saveOnlineSubtitle(
                                        token: sub.id,
                                        itemId: widget.itemId,
                                        language: sub.langCode,
                                      );
                                      widget.onSaved();
                                    } finally {
                                      if (mounted) setState(() => _busyId = null);
                                    }
                                  },
                                ),
                                IconButton(
                                  tooltip: s.play,
                                  icon: const Icon(Icons.play_circle_outline_rounded, color: CinemaColors.accent),
                                  onPressed: () async {
                                    setState(() => _busyId = sub.id);
                                    try {
                                      final vtt = await widget.api.downloadOnlineSubtitleVtt(sub.id);
                                      await widget.onApply(sub, vtt);
                                      if (context.mounted) Navigator.pop(context);
                                    } finally {
                                      if (mounted) setState(() => _busyId = null);
                                    }
                                  },
                                ),
                              ],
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

class PlayerAudioSheet extends StatefulWidget {
  const PlayerAudioSheet({
    super.key,
    required this.strings,
    required this.tracks,
    required this.activeTrackId,
    required this.audioBoostPercent,
    required this.audioDelaySec,
    required this.onSelectTrack,
    required this.onChangeBoost,
    required this.onChangeDelay,
  });

  final AppStrings strings;
  final List<AudioTrack> tracks;
  final String activeTrackId;
  final double audioBoostPercent;
  final double audioDelaySec;
  final ValueChanged<AudioTrack> onSelectTrack;
  final ValueChanged<double> onChangeBoost;
  final ValueChanged<double> onChangeDelay;

  @override
  State<PlayerAudioSheet> createState() => _PlayerAudioSheetState();
}

class _PlayerAudioSheetState extends State<PlayerAudioSheet> {
  late double _boost;
  late double _delay;

  @override
  void initState() {
    super.initState();
    _boost = widget.audioBoostPercent;
    _delay = widget.audioDelaySec;
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.strings;
    return SafeArea(
      child: ListView(
        shrinkWrap: true,
        padding: const EdgeInsets.all(16),
        children: [
          Text(s.audioTracks, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
          const SizedBox(height: 8),
          if (widget.tracks.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 8),
              child: Text(s.originalQuality, style: const TextStyle(color: Colors.white70)),
            ),
          for (final track in widget.tracks)
            ListTile(
              dense: true,
              leading: Icon(
                widget.activeTrackId == track.id ? Icons.check_circle_rounded : Icons.audiotrack_rounded,
                color: widget.activeTrackId == track.id ? CinemaColors.accent : Colors.white70,
              ),
              title: Text(
                [
                  if (track.title != null && track.title!.isNotEmpty) track.title!,
                  if (track.language != null && track.language!.isNotEmpty) track.language!.toUpperCase(),
                  if (track.codec != null && track.codec!.isNotEmpty) track.codec!.toUpperCase(),
                  if (track.channels != null && track.channels!.isNotEmpty) track.channels!,
                ].join(' · ').ifEmpty('Track #${track.id}'),
              ),
              onTap: () {
                widget.onSelectTrack(track);
                Navigator.pop(context);
              },
            ),
          const Divider(height: 20),
          Text('${s.audioBoost}: ${_boost.round()}%', style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            children: [
              for (final pct in const [100.0, 125.0, 150.0, 200.0])
                ChoiceChip(
                  label: Text('${pct.round()}%'),
                  selected: (_boost - pct).abs() < 1,
                  onSelected: (_) {
                    setState(() => _boost = pct);
                    widget.onChangeBoost(pct);
                  },
                ),
            ],
          ),
          const SizedBox(height: 14),
          Row(
            children: [
              Expanded(
                child: Text(
                  '${s.audioDelay}: ${_delay >= 0 ? '+' : ''}${_delay.toStringAsFixed(1)}s',
                  style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13),
                ),
              ),
              IconButton(
                onPressed: () {
                  final next = (_delay - 0.1).clamp(-5.0, 5.0);
                  setState(() => _delay = next);
                  widget.onChangeDelay(next);
                },
                icon: const Icon(Icons.remove_circle_outline_rounded),
              ),
              TextButton(
                onPressed: () {
                  setState(() => _delay = 0);
                  widget.onChangeDelay(0);
                },
                child: Text(s.reset),
              ),
              IconButton(
                onPressed: () {
                  final next = (_delay + 0.1).clamp(-5.0, 5.0);
                  setState(() => _delay = next);
                  widget.onChangeDelay(next);
                },
                icon: const Icon(Icons.add_circle_outline_rounded),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class PlayerSubtitleStylePanel extends StatefulWidget {
  const PlayerSubtitleStylePanel({
    super.key,
    required this.strings,
    required this.prefs,
    required this.subDelaySec,
    required this.onUpdatePrefs,
    required this.onChangeDelay,
  });

  final AppStrings strings;
  final PlayerPrefs prefs;
  final double subDelaySec;
  final ValueChanged<PlayerPrefs> onUpdatePrefs;
  final ValueChanged<double> onChangeDelay;

  @override
  State<PlayerSubtitleStylePanel> createState() => _PlayerSubtitleStylePanelState();
}

class _PlayerSubtitleStylePanelState extends State<PlayerSubtitleStylePanel> {
  late PlayerPrefs _prefs;
  late double _delay;

  @override
  void initState() {
    super.initState();
    _prefs = widget.prefs;
    _delay = widget.subDelaySec;
  }

  void _apply(PlayerPrefs next) {
    setState(() => _prefs = next);
    widget.onUpdatePrefs(next);
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.strings;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Divider(height: 20),
        Text(s.subtitleStyle, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 14)),
        const SizedBox(height: 8),
        Wrap(
          spacing: 8,
          runSpacing: 6,
          children: [
            for (final opt in [
              ('small', s.sizeSmall),
              ('normal', s.sizeNormal),
              ('large', s.sizeLarge),
              ('xlarge', s.sizeXLarge),
            ])
              ChoiceChip(
                label: Text(opt.$2),
                selected: _prefs.subtitleSize == opt.$1,
                onSelected: (_) => _apply(_prefs.copyWith(subtitleSize: opt.$1)),
              ),
          ],
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 8,
          runSpacing: 6,
          children: [
            for (final opt in [
              ('outline', s.bgOutline),
              ('dim', s.bgDim),
              ('solid', s.bgSolid),
            ])
              ChoiceChip(
                label: Text(opt.$2),
                selected: _prefs.subtitleBg == opt.$1,
                onSelected: (_) => _apply(_prefs.copyWith(subtitleBg: opt.$1)),
              ),
          ],
        ),
        const SizedBox(height: 12),
        Row(
          children: [
            Expanded(
              child: Text(
                '${s.subtitleDelay}: ${_delay >= 0 ? '+' : ''}${_delay.toStringAsFixed(1)}s',
                style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13),
              ),
            ),
            TextButton(
              onPressed: () {
                final next = (_delay - 0.5).clamp(-30.0, 30.0);
                setState(() => _delay = next);
                widget.onChangeDelay(next);
              },
              child: const Text('-0.5s'),
            ),
            IconButton(
              visualDensity: VisualDensity.compact,
              onPressed: () {
                final next = (_delay - 0.1).clamp(-30.0, 30.0);
                setState(() => _delay = next);
                widget.onChangeDelay(next);
              },
              icon: const Icon(Icons.remove_circle_outline_rounded, size: 20),
            ),
            TextButton(
              onPressed: () {
                setState(() => _delay = 0);
                widget.onChangeDelay(0);
              },
              child: Text(s.reset),
            ),
            IconButton(
              visualDensity: VisualDensity.compact,
              onPressed: () {
                final next = (_delay + 0.1).clamp(-30.0, 30.0);
                setState(() => _delay = next);
                widget.onChangeDelay(next);
              },
              icon: const Icon(Icons.add_circle_outline_rounded, size: 20),
            ),
            TextButton(
              onPressed: () {
                final next = (_delay + 0.5).clamp(-30.0, 30.0);
                setState(() => _delay = next);
                widget.onChangeDelay(next);
              },
              child: const Text('+0.5s'),
            ),
          ],
        ),
      ],
    );
  }
}

class PlayerQualitySheet extends StatelessWidget {
  const PlayerQualitySheet({
    super.key,
    required this.strings,
    required this.activeMaxHeight,
    required this.onSelectQuality,
  });

  final AppStrings strings;
  final int activeMaxHeight;
  final ValueChanged<int> onSelectQuality;

  @override
  Widget build(BuildContext context) {
    final s = strings;
    final options = [
      (0, s.qualityOriginal, s.hardwareDecoded),
      (1080, '1080p HD (HLS)', '≤ 9 Mbps · H.264/AAC'),
      (720, '720p (HLS)', '≤ 4.5 Mbps · Cellular friendly'),
      (480, s.qualitySaver, '≤ 2 Mbps · Low bandwidth'),
    ];
    return SafeArea(
      child: ListView(
        shrinkWrap: true,
        padding: const EdgeInsets.all(16),
        children: [
          Text(s.quality, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700)),
          const SizedBox(height: 8),
          for (final opt in options)
            ListTile(
              leading: Icon(
                activeMaxHeight == opt.$1 ? Icons.check_circle_rounded : Icons.high_quality_outlined,
                color: activeMaxHeight == opt.$1 ? CinemaColors.accent : Colors.white70,
              ),
              title: Text(opt.$2, style: const TextStyle(fontWeight: FontWeight.w600)),
              subtitle: Text(opt.$3),
              onTap: () {
                Navigator.pop(context);
                onSelectQuality(opt.$1);
              },
            ),
        ],
      ),
    );
  }
}

class PlayerChaptersBookmarksSheet extends StatefulWidget {
  const PlayerChaptersBookmarksSheet({
    super.key,
    required this.strings,
    required this.chapters,
    required this.bookmarks,
    required this.currentPositionSec,
    required this.onJump,
    required this.onAddBookmark,
    required this.onDeleteBookmark,
  });

  final AppStrings strings;
  final List<MediaChapter> chapters;
  final List<PlayerBookmark> bookmarks;
  final double currentPositionSec;
  final ValueChanged<double> onJump;
  final Future<void> Function(PlayerBookmark bm) onAddBookmark;
  final Future<void> Function(int index) onDeleteBookmark;

  @override
  State<PlayerChaptersBookmarksSheet> createState() => _PlayerChaptersBookmarksSheetState();
}

class _PlayerChaptersBookmarksSheetState extends State<PlayerChaptersBookmarksSheet> {
  late List<PlayerBookmark> _bookmarks;

  @override
  void initState() {
    super.initState();
    _bookmarks = List.of(widget.bookmarks);
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.strings;
    return SafeArea(
      child: DraggableScrollableSheet(
        initialChildSize: 0.68,
        minChildSize: 0.4,
        maxChildSize: 0.9,
        expand: false,
        builder: (_, scrollCtrl) => ListView(
          controller: scrollCtrl,
          padding: const EdgeInsets.all(16),
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(
                    '${s.chapters} & ${s.bookmarks}',
                    style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700),
                  ),
                ),
                FilledButton.tonalIcon(
                  onPressed: () async {
                    final bm = PlayerBookmark(
                      seconds: widget.currentPositionSec,
                      label: '${s.bookmarks} ${formatDuration(widget.currentPositionSec)}',
                    );
                    await widget.onAddBookmark(bm);
                    setState(() {
                      _bookmarks.add(bm);
                      _bookmarks.sort((a, b) => a.seconds.compareTo(b.seconds));
                    });
                  },
                  icon: const Icon(Icons.bookmark_add_outlined, size: 18),
                  label: Text(s.addBookmark),
                ),
              ],
            ),
            if (_bookmarks.isNotEmpty) ...[
              const SizedBox(height: 12),
              Text(s.bookmarks, style: const TextStyle(fontWeight: FontWeight.w600, color: Colors.white70)),
              for (var i = 0; i < _bookmarks.length; i++)
                ListTile(
                  dense: true,
                  leading: const Icon(Icons.bookmark_rounded, color: CinemaColors.warning),
                  title: Text(_bookmarks[i].label),
                  trailing: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(formatDuration(_bookmarks[i].seconds), style: const TextStyle(color: Colors.white70)),
                      IconButton(
                        icon: const Icon(Icons.delete_outline_rounded, size: 18),
                        onPressed: () async {
                          await widget.onDeleteBookmark(i);
                          setState(() => _bookmarks.removeAt(i));
                        },
                      ),
                    ],
                  ),
                  onTap: () {
                    Navigator.pop(context);
                    widget.onJump(_bookmarks[i].seconds);
                  },
                ),
            ],
            if (widget.chapters.isNotEmpty) ...[
              const SizedBox(height: 12),
              Text(s.chapters, style: const TextStyle(fontWeight: FontWeight.w600, color: Colors.white70)),
              for (final ch in widget.chapters)
                ListTile(
                  dense: true,
                  title: Text(ch.title.isNotEmpty ? ch.title : formatDuration(ch.start)),
                  trailing: Text(formatDuration(ch.start), style: const TextStyle(color: Colors.white70)),
                  onTap: () {
                    Navigator.pop(context);
                    widget.onJump(ch.start);
                  },
                ),
            ],
          ],
        ),
      ),
    );
  }
}

extension _StringOrFallback on String {
  String ifEmpty(String fallback) => trim().isEmpty ? fallback : this;
}
