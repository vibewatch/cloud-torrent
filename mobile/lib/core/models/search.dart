class SearchResultItem {
  const SearchResultItem({
    required this.name,
    required this.provider,
    this.magnet,
    this.ed2k,
    this.torrent,
    this.url,
    this.protocol = 'bittorrent',
    this.protocols = const [],
    this.size = 0,
    this.seeders,
    this.leechers,
    this.sources,
    this.completeSources,
    this.published,
  });

  final String name;
  final String provider;
  final String? magnet;
  final String? ed2k;
  final String? torrent;
  final String? url;
  final String protocol;
  final List<String> protocols;
  final int size;
  final int? seeders;
  final int? leechers;
  final int? sources;
  final int? completeSources;
  final String? published;

  String? get bestLink {
    if (magnet != null && magnet!.isNotEmpty) return magnet;
    if (ed2k != null && ed2k!.isNotEmpty) return ed2k;
    if (torrent != null && torrent!.isNotEmpty) return torrent;
    if (url != null && url!.isNotEmpty) return url;
    return null;
  }

  bool get isP2pEd2k {
    final p = protocol.toLowerCase();
    if (p == 'ed2k' || p == 'kad') return true;
    if (ed2k != null && ed2k!.isNotEmpty) return true;
    return protocols.any((e) => e.toLowerCase() == 'ed2k' || e.toLowerCase() == 'kad');
  }

  bool get isBitTorrent {
    final p = protocol.toLowerCase();
    if (p == 'bittorrent' || p == 'bt') return true;
    if ((magnet != null && magnet!.isNotEmpty) || (torrent != null && torrent!.isNotEmpty)) {
      return true;
    }
    return protocols.any((e) => e.toLowerCase() == 'bittorrent' || e.toLowerCase() == 'bt');
  }

  int get healthCount => seeders ?? completeSources ?? sources ?? 0;

  factory SearchResultItem.fromJson(Map<String, dynamic> json) {
    final rawProtocols = json['protocols'];
    return SearchResultItem(
      name: (json['name'] as String?) ?? '',
      provider: (json['provider'] as String?) ?? '',
      magnet: json['magnet'] as String?,
      ed2k: json['ed2k'] as String?,
      torrent: json['torrent'] as String?,
      url: json['url'] as String?,
      protocol: (json['protocol'] as String?) ??
          ((json['ed2k'] as String?)?.isNotEmpty == true ? 'ed2k' : 'bittorrent'),
      protocols: rawProtocols is List ? rawProtocols.whereType<String>().toList() : const [],
      size: (json['size'] as num?)?.toInt() ?? 0,
      seeders: (json['seeders'] as num?)?.toInt(),
      leechers: (json['leechers'] as num?)?.toInt(),
      sources: (json['sources'] as num?)?.toInt(),
      completeSources: (json['completeSources'] as num?)?.toInt(),
      published: json['published'] as String?,
    );
  }
}

class SearchResponseModel {
  const SearchResponseModel({
    this.results = const [],
    this.more = false,
    this.warnings = const [],
  });

  final List<SearchResultItem> results;
  final bool more;
  final List<String> warnings;

  factory SearchResponseModel.fromJson(Map<String, dynamic> json) {
    final rawResults = json['results'];
    final rawWarnings = json['warnings'];
    return SearchResponseModel(
      results: rawResults is List
          ? rawResults.whereType<Map<String, dynamic>>().map(SearchResultItem.fromJson).toList()
          : const [],
      more: json['more'] == true,
      warnings: rawWarnings is List ? rawWarnings.whereType<String>().toList() : const [],
    );
  }
}
