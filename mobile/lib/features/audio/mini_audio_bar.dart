import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/utils/formatters.dart';
import 'audio_controller.dart';

class MiniAudioBar extends StatelessWidget {
  const MiniAudioBar({super.key, required this.audio});

  final AudioPlayerController audio;

  void _openQueueSheet(BuildContext context) {
    final s = AppStrings.of(context);
    unawaited(
      showModalBottomSheet<void>(
        context: context,
        backgroundColor: CinemaColors.darkSurface,
        builder: (ctx) => AnimatedBuilder(
          animation: audio,
          builder: (ctx, _) => SafeArea(
            child: Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Expanded(child: Text(s.musicQueue, style: const TextStyle(fontSize: 16, fontWeight: FontWeight.w700))),
                      IconButton(
                        tooltip: s.shuffle,
                        onPressed: audio.toggleShuffle,
                        icon: Icon(Icons.shuffle_rounded, color: audio.shuffle ? CinemaColors.accent : Colors.white70),
                      ),
                      IconButton(
                        tooltip: s.repeat,
                        onPressed: audio.toggleRepeatOne,
                        icon: Icon(Icons.repeat_one_rounded, color: audio.repeatOne ? CinemaColors.accent : Colors.white70),
                      ),
                    ],
                  ),
                  Wrap(
                    spacing: 8,
                    children: [
                      ChoiceChip(
                        label: Text(s.sleepTimerOff),
                        selected: audio.sleepRemaining == null,
                        onSelected: (_) => audio.setSleepTimer(null),
                      ),
                      for (final min in const [15, 30, 45, 60])
                        ChoiceChip(
                          label: Text('${min}m'),
                          selected: audio.sleepRemaining != null &&
                              (audio.sleepRemaining!.inMinutes - min).abs() <= 1,
                          onSelected: (_) => audio.setSleepTimer(Duration(minutes: min)),
                        ),
                    ],
                  ),
                  const SizedBox(height: 10),
                  Flexible(
                    child: ListView.builder(
                      shrinkWrap: true,
                      itemCount: audio.queue.length,
                      itemBuilder: (_, idx) {
                        final track = audio.queue[idx];
                        final active = idx == audio.currentIndex;
                        return ListTile(
                          dense: true,
                          leading: Icon(
                            active ? Icons.equalizer_rounded : Icons.music_note_rounded,
                            color: active ? CinemaColors.accent : Colors.white60,
                          ),
                          title: Text(
                            track.displayTitle,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontWeight: active ? FontWeight.w700 : FontWeight.w500,
                              color: active ? CinemaColors.accent : null,
                            ),
                          ),
                          onTap: () => unawaited(audio.playIndex(idx)),
                        );
                      },
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: audio,
      builder: (context, _) {
        final track = audio.currentTrack;
        if (track == null) return const SizedBox.shrink();
        final theme = Theme.of(context);
        final dur = audio.duration.inMilliseconds / 1000.0;
        final sleep = audio.sleepRemaining;

        return RepaintBoundary(
          child: Material(
            color: theme.colorScheme.surfaceContainerHigh,
            elevation: 4,
            child: InkWell(
              onTap: () => _openQueueSheet(context),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  ValueListenableBuilder<Duration>(
                    valueListenable: audio.positionNotifier,
                    builder: (_, posDur, _) {
                      final pos = posDur.inMilliseconds / 1000.0;
                      final pct = dur > 0 ? (pos / dur).clamp(0.0, 1.0) : 0.0;
                      return LinearProgressIndicator(
                        value: pct,
                        minHeight: 2.5,
                        color: CinemaColors.accent,
                        backgroundColor: theme.colorScheme.outline,
                      );
                    },
                  ),
                  Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
                    child: Row(
                      children: [
                        const Icon(Icons.music_note_rounded, color: CinemaColors.accent),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Text(
                                track.displayTitle,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 13),
                              ),
                              ValueListenableBuilder<Duration>(
                                valueListenable: audio.positionNotifier,
                                builder: (_, posDur, _) {
                                  final pos = posDur.inMilliseconds / 1000.0;
                                  return Text(
                                    [
                                      '${formatDuration(pos)} / ${formatDuration(dur)}',
                                      if (sleep != null) '⏰ ${sleep.inMinutes}m',
                                    ].join(' · '),
                                    style: theme.textTheme.bodySmall?.copyWith(fontSize: 11),
                                  );
                                },
                              ),
                            ],
                          ),
                        ),
                      IconButton(
                        visualDensity: VisualDensity.compact,
                        onPressed: () => unawaited(audio.previous()),
                        icon: const Icon(Icons.skip_previous_rounded),
                      ),
                      IconButton(
                        visualDensity: VisualDensity.compact,
                        onPressed: () => unawaited(audio.togglePlayPause()),
                        icon: Icon(audio.playing ? Icons.pause_rounded : Icons.play_arrow_rounded, color: CinemaColors.accent),
                      ),
                      IconButton(
                        visualDensity: VisualDensity.compact,
                        onPressed: () => unawaited(audio.next()),
                        icon: const Icon(Icons.skip_next_rounded),
                      ),
                      IconButton(
                        visualDensity: VisualDensity.compact,
                        onPressed: audio.toggleRepeatOne,
                        icon: Icon(
                          audio.repeatOne ? Icons.repeat_one_rounded : Icons.repeat_rounded,
                          size: 18,
                          color: audio.repeatOne ? CinemaColors.accent : null,
                        ),
                      ),
                      IconButton(
                        visualDensity: VisualDensity.compact,
                        onPressed: () => unawaited(audio.stop()),
                        icon: const Icon(Icons.close_rounded, size: 18),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
          ),
        );
      },
    );
  }
}
