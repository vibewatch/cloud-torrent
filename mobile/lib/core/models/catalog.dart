class Release {
  const Release({
    required this.id,
    required this.kind,
    required this.name,
    this.originalName,
    this.year = 0,
    this.region,
    this.rating,
    this.runtime,
    this.genres = const [],
    this.director = const [],
    this.stars = const [],
    this.summary,
    this.poster,
    this.published = '',
    this.released,
    this.season,
    this.episode,
    this.episodeName,
    this.searchQuery = '',
    this.sources = const [],
  });

  final String id;
  final String kind; // 'movie' | 'series'
  final String name;
  final String? originalName;
  final int year;
  final String? region;
  final double? rating;
  final int? runtime;
  final List<String> genres;
  final List<String> director;
  final List<String> stars;
  final String? summary;
  final String? poster;
  final String published;
  final String? released;
  final int? season;
  final int? episode;
  final String? episodeName;
  final String searchQuery;
  final List<String> sources;

  factory Release.fromJson(Map<String, dynamic> json) {
    return Release(
      id: (json['id'] as String?) ?? '',
      kind: (json['kind'] as String?) ?? 'movie',
      name: (json['name'] as String?) ?? '',
      originalName: json['originalName'] as String?,
      year: (json['year'] as num?)?.toInt() ?? 0,
      region: json['region'] as String?,
      rating: (json['rating'] as num?)?.toDouble(),
      runtime: (json['runtime'] as num?)?.toInt(),
      genres: _stringList(json['genres']),
      director: _stringList(json['director']),
      stars: _stringList(json['stars']),
      summary: json['summary'] as String?,
      poster: json['poster'] as String?,
      published: (json['published'] as String?) ?? '',
      released: json['released'] as String?,
      season: (json['season'] as num?)?.toInt(),
      episode: (json['episode'] as num?)?.toInt(),
      episodeName: json['episodeName'] as String?,
      searchQuery: (json['searchQuery'] as String?) ?? '',
      sources: _stringList(json['sources']),
    );
  }
}

class MovieTorrent {
  const MovieTorrent({
    required this.name,
    this.magnet,
    this.ed2k,
    this.torrent,
    this.provider,
    this.quality,
    this.type,
    this.codec,
    this.hdr,
    this.audio,
    this.subtitles,
    this.cam = false,
    this.size = 0,
    this.seeders = 0,
    this.leechers = 0,
    this.published,
  });

  final String name;
  final String? magnet;
  final String? ed2k;
  final String? torrent;
  final String? provider;
  final String? quality;
  final String? type;
  final String? codec;
  final String? hdr;
  final String? audio;
  final String? subtitles;
  final bool cam;
  final int size;
  final int seeders;
  final int leechers;
  final String? published;

  String? get bestLink {
    if (magnet != null && magnet!.isNotEmpty) return magnet;
    if (ed2k != null && ed2k!.isNotEmpty) return ed2k;
    if (torrent != null && torrent!.isNotEmpty) return torrent;
    return null;
  }

  bool get hasChineseSub =>
      subtitles != null &&
      (subtitles!.toLowerCase().contains('zh') ||
          subtitles!.toLowerCase().contains('cn') ||
          subtitles!.contains('中'));

  factory MovieTorrent.fromJson(Map<String, dynamic> json) {
    return MovieTorrent(
      name: (json['name'] as String?) ?? '',
      magnet: json['magnet'] as String?,
      ed2k: json['ed2k'] as String?,
      torrent: json['torrent'] as String?,
      provider: json['provider'] as String?,
      quality: json['quality'] as String?,
      type: json['type'] as String?,
      codec: json['codec'] as String?,
      hdr: json['hdr'] as String?,
      audio: json['audio'] as String?,
      subtitles: json['subtitles'] as String?,
      cam: json['cam'] == true,
      size: (json['size'] as num?)?.toInt() ?? 0,
      seeders: (json['seeders'] as num?)?.toInt() ?? 0,
      leechers: (json['leechers'] as num?)?.toInt() ?? 0,
      published: json['published'] as String?,
    );
  }
}

class AcquisitionStatus {
  const AcquisitionStatus({
    required this.catalogId,
    required this.kind,
    required this.state,
    this.itemId,
    this.infoHash,
    this.storageState,
  });

  final String catalogId;
  final String kind;
  final String state; // 'downloading' | 'library' | 'deleting' | 'other-directory'
  final String? itemId;
  final String? infoHash;
  final String? storageState;

  factory AcquisitionStatus.fromJson(Map<String, dynamic> json) {
    return AcquisitionStatus(
      catalogId: (json['catalogId'] as String?) ?? '',
      kind: (json['kind'] as String?) ?? 'movie',
      state: (json['state'] as String?) ?? '',
      itemId: json['itemId'] as String?,
      infoHash: json['infoHash'] as String?,
      storageState: json['storageState'] as String?,
    );
  }
}

class WatchlistItem {
  const WatchlistItem({
    required this.id,
    required this.catalogId,
    required this.kind,
    required this.name,
    this.year,
    this.poster,
    this.minQuality,
    this.preferChineseSub = true,
    this.excludeCam = true,
    this.autoDownload = true,
  });

  final String id;
  final String catalogId;
  final String kind;
  final String name;
  final int? year;
  final String? poster;
  final String? minQuality;
  final bool preferChineseSub;
  final bool excludeCam;
  final bool autoDownload;

  factory WatchlistItem.fromJson(Map<String, dynamic> json) {
    return WatchlistItem(
      id: (json['id'] as String?) ?? '',
      catalogId: (json['catalogId'] as String?) ?? '',
      kind: (json['kind'] as String?) ?? 'movie',
      name: (json['name'] as String?) ?? '',
      year: (json['year'] as num?)?.toInt(),
      poster: json['poster'] as String?,
      minQuality: json['minQuality'] as String?,
      preferChineseSub: json['preferChineseSub'] != false,
      excludeCam: json['excludeCam'] != false,
      autoDownload: json['autoDownload'] != false,
    );
  }
}

List<String> _stringList(dynamic value) {
  if (value is List) {
    return value.whereType<String>().where((e) => e.trim().isNotEmpty).toList();
  }
  return const [];
}
