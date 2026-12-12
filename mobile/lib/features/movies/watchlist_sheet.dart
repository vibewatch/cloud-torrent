import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/catalog.dart';
import '../../core/widgets/poster_image.dart';

class WatchlistScreen extends StatefulWidget {
  const WatchlistScreen({super.key, required this.controller});

  final AppController controller;

  @override
  State<WatchlistScreen> createState() => _WatchlistScreenState();
}

class _WatchlistScreenState extends State<WatchlistScreen> {
  List<WatchlistItem> _items = const [];
  bool _loading = true;
  String? _error;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final api = widget.controller.client;
    if (api == null) return;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final list = await api.getWatchlist();
      if (!mounted) return;
      setState(() {
        _items = list;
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
    final s = AppStrings.of(context);
    final api = widget.controller.client!;
    final theme = Theme.of(context);

    return Scaffold(
      appBar: AppBar(title: Text(s.watchlist)),
      body: RefreshIndicator(
        color: CinemaColors.accent,
        onRefresh: _load,
        child: _loading
            ? const Center(child: CircularProgressIndicator(color: CinemaColors.accent))
            : _error != null
                ? Center(child: Text(_error!))
                : _items.isEmpty
                    ? Center(child: Text(s.isZh ? '还没有追剧关注条目' : 'Your Watchlist is empty'))
                    : ListView.separated(
                        padding: const EdgeInsets.all(16),
                        itemCount: _items.length,
                        separatorBuilder: (_, _) => const SizedBox(height: 10),
                        itemBuilder: (_, idx) {
                          final item = _items[idx];
                          return Card(
                            child: ListTile(
                              contentPadding: const EdgeInsets.all(10),
                              leading: SizedBox(
                                width: 48,
                                height: 70,
                                child: AuthenticatedPoster(
                                  client: api,
                                  path: item.poster,
                                  fallbackTitle: item.name,
                                  borderRadius: BorderRadius.circular(6),
                                ),
                              ),
                              title: Text(item.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700)),
                              subtitle: Text(
                                [
                                  if ((item.year ?? 0) > 0) '${item.year}',
                                  item.kind == 'series' ? s.tvSeries : s.movies,
                                  if (item.minQuality != null && item.minQuality!.isNotEmpty) item.minQuality!,
                                  if (item.preferChineseSub) s.chineseSub,
                                ].join(' · '),
                              ),
                              trailing: IconButton(
                                icon: Icon(Icons.delete_outline_rounded, color: theme.colorScheme.error),
                                onPressed: () async {
                                  await api.removeFromWatchlist(item.id);
                                  unawaited(_load());
                                },
                              ),
                            ),
                          );
                        },
                      ),
      ),
    );
  }
}
