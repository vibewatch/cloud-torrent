String formatBytes(num? bytes) {
  if (bytes == null || bytes <= 0 || bytes.isNaN || bytes.isInfinite) {
    return '0 B';
  }
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  var value = bytes.toDouble();
  var unitIndex = 0;
  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024;
    unitIndex++;
  }
  final decimals = unitIndex == 0 ? 0 : (value >= 100 ? 0 : (value >= 10 ? 1 : 2));
  return '${value.toStringAsFixed(decimals)} ${units[unitIndex]}';
}

String formatSpeed(num? bytesPerSec) {
  if (bytesPerSec == null || bytesPerSec <= 0) {
    return '0 B/s';
  }
  return '${formatBytes(bytesPerSec)}/s';
}

String formatDuration(double? seconds) {
  if (seconds == null || seconds <= 0 || seconds.isNaN || seconds.isInfinite) {
    return '0:00';
  }
  final total = seconds.round();
  final hours = total ~/ 3600;
  final minutes = (total % 3600) ~/ 60;
  final secs = total % 60;
  if (hours > 0) {
    return '$hours:${minutes.toString().padLeft(2, '0')}:${secs.toString().padLeft(2, '0')}';
  }
  return '$minutes:${secs.toString().padLeft(2, '0')}';
}

String formatEta(num? etaSeconds) {
  if (etaSeconds == null || etaSeconds <= 0 || etaSeconds.isNaN || etaSeconds.isInfinite) {
    return '—';
  }
  final total = etaSeconds.round();
  if (total < 60) return '${total}s';
  final hours = total ~/ 3600;
  final minutes = (total % 3600) ~/ 60;
  if (hours >= 24) {
    final days = hours ~/ 24;
    final remHours = hours % 24;
    return '${days}d ${remHours}h';
  }
  if (hours > 0) {
    return '${hours}h ${minutes}m';
  }
  return '${minutes}m';
}

String formatEpisodeCode(int? season, int? episode) {
  if ((season ?? 0) <= 0 && (episode ?? 0) <= 0) return '';
  final s = (season ?? 0) > 0 ? 'S${season!.toString().padLeft(2, '0')}' : '';
  final e = (episode ?? 0) > 0 ? 'E${episode!.toString().padLeft(2, '0')}' : '';
  return '$s$e';
}

String? normalizeServerUrl(String raw) {
  final trimmed = raw.trim();
  if (trimmed.isEmpty) return null;
  final withScheme = trimmed.contains('://') ? trimmed : 'https://$trimmed';
  final uri = Uri.tryParse(withScheme);
  if (uri == null || (uri.scheme != 'http' && uri.scheme != 'https') || uri.host.isEmpty) {
    return null;
  }
  final normalizedPath = uri.path.replaceAll(RegExp(r'/+$'), '');
  final clean = uri.replace(
    userInfo: '',
    path: normalizedPath,
    query: null,
    fragment: null,
  );
  return clean.toString().replaceAll(RegExp(r'/+$'), '');
}

String protocolDisplayLabel(String? protocol) {
  switch ((protocol ?? '').toLowerCase()) {
    case 'ed2k':
      return 'eD2K';
    case 'kad':
      return 'KAD';
    case 'http':
      return 'HTTP';
    case 'bittorrent':
    case 'bt':
    default:
      return 'BT';
  }
}

bool isSupportedTransferLink(String raw) {
  final lower = raw.trim().toLowerCase();
  return lower.startsWith('magnet:?') ||
      lower.startsWith('ed2k://') ||
      lower.startsWith('http://') ||
      lower.startsWith('https://');
}

/// Extracts the first supported magnet, eD2K, or HTTP(S) link from arbitrary shared text
/// (e.g. a Chrome/Telegram share payload containing a title alongside the URL).
String? extractTransferLinkFromText(String raw) {
  final trimmed = raw.trim();
  if (trimmed.isEmpty) return null;
  if (isSupportedTransferLink(trimmed) && !RegExp(r'\s').hasMatch(trimmed)) {
    return trimmed;
  }
  final pattern = RegExp(r'(?:magnet:\?[^\s]+|ed2k://\|[^\s]+|https?://[^\s]+)', caseSensitive: false);
  final match = pattern.firstMatch(trimmed);
  return match?.group(0);
}
