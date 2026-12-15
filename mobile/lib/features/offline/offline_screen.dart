import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/utils/formatters.dart';
import '../player/cinema_player_screen.dart';

class OfflineDownloadsScreen extends StatelessWidget {
  const OfflineDownloadsScreen({super.key, required this.controller});

  final AppController controller;

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);

    return Scaffold(
      appBar: AppBar(
        title: Text(s.offlineDownloads),
        actions: [
          AnimatedBuilder(
            animation: controller.offline,
            builder: (_, _) {
              final used = controller.offline.totalBytesUsed;
              return Padding(
                padding: const EdgeInsets.only(right: 16),
                child: Center(
                  child: Text(
                    formatBytes(used),
                    style: theme.textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w600),
                  ),
                ),
              );
            },
          ),
        ],
      ),
      body: AnimatedBuilder(
        animation: controller.offline,
        builder: (_, _) {
          final items = controller.offline.items;
          if (items.isEmpty) {
            return Center(
              child: Padding(
                padding: const EdgeInsets.all(28),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(Icons.offline_pin_outlined, size: 48, color: theme.colorScheme.onSurface.withValues(alpha: 0.35)),
                    const SizedBox(height: 12),
                    Text(s.noDownloads, style: theme.textTheme.bodyMedium),
                  ],
                ),
              ),
            );
          }

          return ListView.separated(
            padding: const EdgeInsets.all(16),
            itemCount: items.length,
            separatorBuilder: (_, _) => const SizedBox(height: 10),
            itemBuilder: (_, idx) {
              final item = items[idx];
              return RepaintBoundary(
                child: Card(
                child: Padding(
                  padding: const EdgeInsets.all(14),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        children: [
                          Icon(
                            item.isCompleted ? Icons.offline_pin_rounded : Icons.downloading_rounded,
                            color: item.isCompleted ? CinemaColors.success : CinemaColors.accent,
                          ),
                          const SizedBox(width: 10),
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(
                                  item.title,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: const TextStyle(fontWeight: FontWeight.w700),
                                ),
                                Text(
                                  '${formatBytes(item.downloadedBytes)} / ${formatBytes(item.totalBytes)}',
                                  style: theme.textTheme.bodySmall,
                                ),
                              ],
                            ),
                          ),
                          if (item.isCompleted)
                            FilledButton.icon(
                              onPressed: () {
                                unawaited(
                                  Navigator.of(context).push(
                                    MaterialPageRoute<void>(
                                      builder: (_) => CinemaPlayerScreen(
                                        controller: controller,
                                        item: item.toMediaItem(),
                                        localFilePath: item.filePath,
                                        localSubtitles: item.subtitles
                                            .map(
                                              (sc) => LocalSubtitleSource(
                                                label: sc.label,
                                                filePath: sc.filePath,
                                                language: sc.language,
                                              ),
                                            )
                                            .toList(),
                                      ),
                                    ),
                                  ),
                                );
                              },
                              icon: const Icon(Icons.play_arrow_rounded, size: 18),
                              label: Text(s.play),
                            )
                          else if (item.isDownloading)
                            IconButton(
                              onPressed: () => controller.offline.pauseDownload(item.itemId),
                              icon: const Icon(Icons.pause_circle_outline_rounded),
                            )
                          else if (controller.client != null)
                            IconButton(
                              onPressed: () => unawaited(
                                controller.offline.enqueueDownload(controller.client!, item.toMediaItem()),
                              ),
                              icon: const Icon(Icons.play_circle_outline_rounded),
                            ),
                          IconButton(
                            onPressed: () => unawaited(controller.offline.removeOfflineItem(item.itemId)),
                            icon: Icon(Icons.delete_outline_rounded, color: theme.colorScheme.error),
                          ),
                        ],
                      ),
                      if (!item.isCompleted) ...[
                        const SizedBox(height: 8),
                        ClipRRect(
                          borderRadius: BorderRadius.circular(4),
                          child: LinearProgressIndicator(
                            value: item.progress,
                            minHeight: 5,
                            color: CinemaColors.accent,
                          ),
                        ),
                      ],
                      if (item.error != null && item.error!.isNotEmpty) ...[
                        const SizedBox(height: 4),
                        Text(item.error!, style: TextStyle(color: theme.colorScheme.error, fontSize: 12)),
                      ],
                    ],
                  ),
                ),
              ),
              );
            },
          );
        },
      ),
    );
  }
}
