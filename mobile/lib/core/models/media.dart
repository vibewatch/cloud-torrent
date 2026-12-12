import 'catalog.dart';

class MediaOrganization {
  const MediaOrganization({
    required this.category,
    required this.title,
    this.year,
    this.season,
    this.episode,
    this.episodeTitle,
    this.resolution,
    this.source,
    this.codec,
    this.audio,
    this.artist,
    this.album,
    this.track,
  });

  final String category; // 'movie' | 'series' | 'music'
  final String title;
  final int? year;
  final int? season;
  final int? episode;
  final String? episodeTitle;
  final String? resolution;
  final String? source;
  final String? codec;
  final String? audio;
  final String? artist;
  final String? album;
  final int? track;

  factory MediaOrganization.fromJson(Map<String, dynamic> json) {
    return MediaOrganization(
      category: (json['category'] as String?) ?? 'movie',
      title: (json['title'] as String?) ?? '',
      year: (json['year'] as num?)?.toInt(),
      season: (json['season'] as num?)?.toInt(),
      episode: (json['episode'] as num?)?.toInt(),
      episodeTitle: json['episodeTitle'] as String?,
      resolution: json['resolution'] as String?,
      source: json['source'] as String?,
      codec: json['codec'] as String?,
      audio: json['audio'] as String?,
      artist: json['artist'] as String?,
      album: json['album'] as String?,
      track: (json['track'] as num?)?.toInt(),
    );
  }
}

class MediaItem {
  const MediaItem({
    required this.id,
    required this.fileName,
    this.size = 0,
    this.libraryCategory,
    this.libraryTitle,
    this.organization,
    this.mediaType = 'video',
    this.storageState,
    this.groupId,
    this.groupName,
    this.groupMemberName,
    this.locationId,
    this.location,
    this.previewThumbnail,
    this.contentState = 'ready',
    this.previewState = 'pending',
    this.previewCount = 0,
    this.deleteState = 'active',
    this.catalog,
  });

  final String id;
  final String fileName;
  final int size;
  final String? libraryCategory;
  final String? libraryTitle;
  final MediaOrganization? organization;
  final String mediaType;
  final String? storageState;
  final String? groupId;
  final String? groupName;
  final String? groupMemberName;
  final String? locationId;
  final String? location;
  final String? previewThumbnail;
  final String contentState;
  final String previewState;
  final int previewCount;
  final String deleteState;
  final Release? catalog;

  String get displayTitle {
    if (catalog != null && catalog!.name.trim().isNotEmpty) {
      return catalog!.name.trim();
    }
    if (libraryTitle != null && libraryTitle!.trim().isNotEmpty) {
      return libraryTitle!.trim();
    }
    if (organization != null && organization!.title.trim().isNotEmpty) {
      return organization!.title.trim();
    }
    return fileName;
  }

  String get effectiveCategory {
    if (libraryCategory != null && libraryCategory!.isNotEmpty) {
      return libraryCategory!;
    }
    if (organization != null && organization!.category.isNotEmpty) {
      return organization!.category;
    }
    if (mediaType == 'audio') return 'music';
    if (catalog?.kind == 'series') return 'series';
    return 'movie';
  }

  int? get season => organization?.season ?? catalog?.season;
  int? get episode => organization?.episode ?? catalog?.episode;
  int get year => organization?.year ?? catalog?.year ?? 0;

  String? get posterPath {
    if (catalog != null && catalog!.poster != null && catalog!.poster!.isNotEmpty) {
      return catalog!.poster;
    }
    if (previewThumbnail != null && previewThumbnail!.isNotEmpty) {
      return previewThumbnail;
    }
    return null;
  }

  factory MediaItem.fromJson(Map<String, dynamic> json) {
    final rawCatalog = json['catalog'];
    Release? catalog;
    if (rawCatalog is Map<String, dynamic> &&
        ((rawCatalog['id'] as String?)?.isNotEmpty == true ||
            (rawCatalog['name'] as String?)?.isNotEmpty == true)) {
      catalog = Release.fromJson(rawCatalog);
    }
    return MediaItem(
      id: (json['id'] as String?) ?? '',
      fileName: (json['fileName'] as String?) ?? '',
      size: (json['size'] as num?)?.toInt() ?? 0,
      libraryCategory: json['libraryCategory'] as String?,
      libraryTitle: json['libraryTitle'] as String?,
      organization: json['organization'] is Map<String, dynamic>
          ? MediaOrganization.fromJson(json['organization'] as Map<String, dynamic>)
          : null,
      mediaType: (json['mediaType'] as String?) ?? 'video',
      storageState: json['storageState'] as String?,
      groupId: json['groupId'] as String?,
      groupName: json['groupName'] as String?,
      groupMemberName: json['groupMemberName'] as String?,
      locationId: json['locationId'] as String?,
      location: json['location'] as String?,
      previewThumbnail: json['previewThumbnail'] as String?,
      contentState: (json['contentState'] as String?) ?? 'ready',
      previewState: (json['previewState'] as String?) ?? 'pending',
      previewCount: (json['previewCount'] as num?)?.toInt() ?? 0,
      deleteState: (json['deleteState'] as String?) ?? 'active',
      catalog: catalog,
    );
  }
}

class MediaLocation {
  const MediaLocation({required this.id, required this.name});

  final String id;
  final String name;

  factory MediaLocation.fromJson(Map<String, dynamic> json) {
    return MediaLocation(
      id: (json['id'] as String?) ?? '',
      name: (json['name'] as String?) ?? '',
    );
  }
}

class MediaLibraryResponse {
  const MediaLibraryResponse({
    this.items = const [],
    this.locations = const [],
    this.warning,
  });

  final List<MediaItem> items;
  final List<MediaLocation> locations;
  final String? warning;

  factory MediaLibraryResponse.fromJson(Map<String, dynamic> json) {
    final rawItems = json['items'];
    final rawLocations = json['locations'];
    return MediaLibraryResponse(
      items: rawItems is List
          ? rawItems.whereType<Map<String, dynamic>>().map(MediaItem.fromJson).toList()
          : const [],
      locations: rawLocations is List
          ? rawLocations.whereType<Map<String, dynamic>>().map(MediaLocation.fromJson).toList()
          : const [],
      warning: json['warning'] as String?,
    );
  }
}

class MediaChapter {
  const MediaChapter({
    required this.start,
    required this.end,
    this.title = '',
    this.kind,
  });

  final double start;
  final double end;
  final String title;
  final String? kind;

  factory MediaChapter.fromJson(Map<String, dynamic> json) {
    return MediaChapter(
      start: (json['start'] as num?)?.toDouble() ?? 0,
      end: (json['end'] as num?)?.toDouble() ?? 0,
      title: (json['title'] as String?) ?? '',
      kind: json['kind'] as String?,
    );
  }
}

class MediaStream {
  const MediaStream({
    required this.index,
    required this.type,
    this.codec,
    this.language,
    this.title,
    this.width,
    this.height,
    this.hdr,
    this.channels,
    this.channelLayout,
    this.isDefault = false,
    this.forced = false,
  });

  final int index;
  final String type; // 'video' | 'audio' | 'subtitle'
  final String? codec;
  final String? language;
  final String? title;
  final int? width;
  final int? height;
  final String? hdr;
  final int? channels;
  final String? channelLayout;
  final bool isDefault;
  final bool forced;

  String get displayLabel {
    final parts = <String>[];
    if (title != null && title!.trim().isNotEmpty) {
      parts.add(title!.trim());
    } else if (language != null && language!.trim().isNotEmpty) {
      parts.add(language!.toUpperCase());
    } else {
      parts.add('Track #$index');
    }
    if (codec != null && codec!.isNotEmpty) {
      parts.add(codec!.toUpperCase());
    }
    if (channelLayout != null && channelLayout!.isNotEmpty) {
      parts.add(channelLayout!);
    } else if (channels != null && channels! > 0) {
      parts.add('${channels}ch');
    }
    if (forced) parts.add('Forced');
    return parts.join(' · ');
  }

  factory MediaStream.fromJson(Map<String, dynamic> json) {
    return MediaStream(
      index: (json['index'] as num?)?.toInt() ?? 0,
      type: (json['type'] as String?) ?? '',
      codec: json['codec'] as String?,
      language: json['language'] as String?,
      title: json['title'] as String?,
      width: (json['width'] as num?)?.toInt(),
      height: (json['height'] as num?)?.toInt(),
      hdr: json['hdr'] as String?,
      channels: (json['channels'] as num?)?.toInt(),
      channelLayout: json['channelLayout'] as String?,
      isDefault: json['default'] == true,
      forced: json['forced'] == true,
    );
  }
}

class SidecarSubtitle {
  const SidecarSubtitle({
    required this.id,
    required this.label,
    this.language,
    this.format,
  });

  final String id;
  final String label;
  final String? language;
  final String? format;

  factory SidecarSubtitle.fromJson(Map<String, dynamic> json) {
    return SidecarSubtitle(
      id: (json['id'] as String?) ?? '',
      label: (json['label'] as String?) ?? '',
      language: json['language'] as String?,
      format: json['format'] as String?,
    );
  }
}

class MediaInfo {
  const MediaInfo({
    this.duration = 0,
    this.format = '',
    this.streams = const [],
    this.sidecars = const [],
    this.chapters = const [],
  });

  final double duration;
  final String format;
  final List<MediaStream> streams;
  final List<SidecarSubtitle> sidecars;
  final List<MediaChapter> chapters;

  List<MediaStream> get audioStreams => streams.where((s) => s.type == 'audio').toList();
  List<MediaStream> get subtitleStreams => streams.where((s) => s.type == 'subtitle').toList();
  MediaStream? get primaryVideo {
    for (final s in streams) {
      if (s.type == 'video') return s;
    }
    return null;
  }

  factory MediaInfo.fromJson(Map<String, dynamic> json) {
    final rawStreams = json['streams'];
    final rawSidecars = json['sidecars'];
    final rawChapters = json['chapters'];
    return MediaInfo(
      duration: (json['duration'] as num?)?.toDouble() ?? 0,
      format: (json['format'] as String?) ?? '',
      streams: rawStreams is List
          ? rawStreams.whereType<Map<String, dynamic>>().map(MediaStream.fromJson).toList()
          : const [],
      sidecars: rawSidecars is List
          ? rawSidecars.whereType<Map<String, dynamic>>().map(SidecarSubtitle.fromJson).toList()
          : const [],
      chapters: rawChapters is List
          ? rawChapters.whereType<Map<String, dynamic>>().map(MediaChapter.fromJson).toList()
          : const [],
    );
  }
}

class OnlineSubtitleResult {
  const OnlineSubtitleResult({
    required this.id,
    required this.name,
    required this.language,
    required this.langCode,
    required this.format,
    this.downloads = 0,
    this.rating = 0,
    this.hashMatched = false,
    this.provider = '',
  });

  final String id;
  final String name;
  final String language;
  final String langCode;
  final String format;
  final int downloads;
  final double rating;
  final bool hashMatched;
  final String provider;

  factory OnlineSubtitleResult.fromJson(Map<String, dynamic> json) {
    return OnlineSubtitleResult(
      id: (json['id'] as String?) ?? '',
      name: (json['name'] as String?) ?? '',
      language: (json['language'] as String?) ?? '',
      langCode: (json['langCode'] as String?) ?? '',
      format: (json['format'] as String?) ?? 'vtt',
      downloads: (json['downloads'] as num?)?.toInt() ?? 0,
      rating: (json['rating'] as num?)?.toDouble() ?? 0,
      hashMatched: json['hashMatched'] == true,
      provider: (json['provider'] as String?) ?? '',
    );
  }
}

class MediaJobModel {
  const MediaJobModel({
    required this.id,
    required this.status,
    this.url = '',
    this.startOffset = 0,
    this.directVideo = false,
    this.hwAccel = '',
    this.maxHeight = 0,
    this.videoCodec = '',
    this.audioCodec = '',
    this.resolution = '',
    this.error,
  });

  final String id;
  final String status;
  final String url;
  final double startOffset;
  final bool directVideo;
  final String hwAccel;
  final int maxHeight;
  final String videoCodec;
  final String audioCodec;
  final String resolution;
  final String? error;

  factory MediaJobModel.fromJson(Map<String, dynamic> json) {
    return MediaJobModel(
      id: (json['id'] as String?) ?? '',
      status: (json['status'] as String?) ?? '',
      url: (json['url'] as String?) ?? '',
      startOffset: (json['startOffset'] as num?)?.toDouble() ?? 0,
      directVideo: json['directVideo'] == true,
      hwAccel: (json['hwAccel'] as String?) ?? '',
      maxHeight: (json['maxHeight'] as num?)?.toInt() ?? 0,
      videoCodec: (json['videoCodec'] as String?) ?? '',
      audioCodec: (json['audioCodec'] as String?) ?? '',
      resolution: (json['resolution'] as String?) ?? '',
      error: json['error'] as String?,
    );
  }
}

class WatchHistoryItem {
  const WatchHistoryItem({
    required this.key,
    required this.title,
    required this.position,
    required this.updatedAt,
    this.itemId,
    this.path,
    this.seriesTitle,
    this.season,
    this.episode,
    this.duration = 0,
    this.completed = false,
    this.favorite = false,
    this.dismissedContinue = false,
    this.audioTrack,
    this.subtitleKey,
  });

  final String key;
  final String? itemId;
  final String? path;
  final String title;
  final String? seriesTitle;
  final int? season;
  final int? episode;
  final double position;
  final double duration;
  final bool completed;
  final bool favorite;
  final bool dismissedContinue;
  final int? audioTrack;
  final String? subtitleKey;
  final int updatedAt;

  double get progressFraction {
    if (duration <= 0) return 0;
    return (position / duration).clamp(0.0, 1.0);
  }

  bool get isInProgress => !completed && !dismissedContinue && position >= 5 && progressFraction < 0.95;

  factory WatchHistoryItem.fromJson(Map<String, dynamic> json) {
    return WatchHistoryItem(
      key: (json['key'] as String?) ?? '',
      itemId: json['itemId'] as String?,
      path: json['path'] as String?,
      title: (json['title'] as String?) ?? '',
      seriesTitle: json['seriesTitle'] as String?,
      season: (json['season'] as num?)?.toInt(),
      episode: (json['episode'] as num?)?.toInt(),
      position: (json['position'] as num?)?.toDouble() ?? 0,
      duration: (json['duration'] as num?)?.toDouble() ?? 0,
      completed: json['completed'] == true,
      favorite: json['favorite'] == true,
      dismissedContinue: json['dismissedContinue'] == true,
      audioTrack: (json['audioTrack'] as num?)?.toInt(),
      subtitleKey: json['subtitleKey'] as String?,
      updatedAt: (json['updatedAt'] as num?)?.toInt() ?? 0,
    );
  }
}
