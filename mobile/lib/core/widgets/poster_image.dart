import 'package:cached_network_image/cached_network_image.dart';
import 'package:material_ui/material_ui.dart';

import '../network/api_client.dart';

class AuthenticatedPoster extends StatelessWidget {
  const AuthenticatedPoster({
    super.key,
    required this.client,
    required this.path,
    required this.fallbackTitle,
    this.borderRadius = const BorderRadius.all(Radius.circular(12)),
    this.fit = BoxFit.cover,
    this.memCacheWidth = 360,
    this.maxWidthDiskCache = 480,
  });

  final CloudTorrentApiClient client;
  final String? path;
  final String fallbackTitle;
  final BorderRadius borderRadius;
  final BoxFit fit;
  final int memCacheWidth;
  final int maxWidthDiskCache;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final url = (path != null && path!.isNotEmpty) ? client.resolveAssetUrl(path!) : null;
    return RepaintBoundary(
      child: ClipRRect(
        borderRadius: borderRadius,
        child: url == null
            ? _PosterPlaceholder(title: fallbackTitle, scheme: scheme)
            : CachedNetworkImage(
                imageUrl: url,
                httpHeaders: client.authHeaders,
                fit: fit,
                memCacheWidth: memCacheWidth,
                maxWidthDiskCache: maxWidthDiskCache,
                filterQuality: FilterQuality.low,
                fadeInDuration: const Duration(milliseconds: 140),
                fadeOutDuration: Duration.zero,
                placeholder: (_, _) => ColoredBox(
                  color: scheme.surfaceContainerHigh,
                  child: Center(
                    child: Icon(
                      Icons.movie_outlined,
                      color: scheme.onSurface.withValues(alpha: 0.25),
                      size: 32,
                    ),
                  ),
                ),
                errorWidget: (_, _, _) => _PosterPlaceholder(title: fallbackTitle, scheme: scheme),
              ),
      ),
    );
  }
}

class _PosterPlaceholder extends StatelessWidget {
  const _PosterPlaceholder({required this.title, required this.scheme});

  final String title;
  final ColorScheme scheme;

  @override
  Widget build(BuildContext context) {
    return Container(
      decoration: BoxDecoration(
        gradient: LinearGradient(
          begin: Alignment.topLeft,
          end: Alignment.bottomRight,
          colors: [
            scheme.surfaceContainerHigh,
            scheme.surfaceContainerLowest,
          ],
        ),
      ),
      padding: const EdgeInsets.all(10),
      alignment: Alignment.center,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(Icons.local_movies_rounded, size: 30, color: scheme.primary.withValues(alpha: 0.7)),
          const SizedBox(height: 8),
          Text(
            title,
            maxLines: 3,
            overflow: TextOverflow.ellipsis,
            textAlign: TextAlign.center,
            style: TextStyle(
              fontSize: 12,
              fontWeight: FontWeight.w600,
              color: scheme.onSurface.withValues(alpha: 0.78),
            ),
          ),
        ],
      ),
    );
  }
}
