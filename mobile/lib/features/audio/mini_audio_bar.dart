import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/theme.dart';
import '../../core/utils/formatters.dart';
import 'audio_controller.dart';

class MiniAudioBar extends StatelessWidget {
  const MiniAudioBar({super.key, required this.audio});

  final AudioPlayerController audio;

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: audio,
      builder: (context, _) {
        final track = audio.currentTrack;
        if (track == null) return const SizedBox.shrink();
        final theme = Theme.of(context);
        final pos = audio.position.inMilliseconds / 1000.0;
        final dur = audio.duration.inMilliseconds / 1000.0;
        final pct = dur > 0 ? (pos / dur).clamp(0.0, 1.0) : 0.0;

        return Material(
          color: theme.colorScheme.surfaceContainerHigh,
          elevation: 4,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              LinearProgressIndicator(
                value: pct,
                minHeight: 2.5,
                color: CinemaColors.accent,
                backgroundColor: theme.colorScheme.outline,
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
                          Text(
                            '${formatDuration(pos)} / ${formatDuration(dur)}',
                            style: theme.textTheme.bodySmall?.copyWith(fontSize: 11),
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
        );
      },
    );
  }
}
