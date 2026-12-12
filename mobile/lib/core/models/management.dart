import 'media.dart';

class MediaImportFileEntry {
  const MediaImportFileEntry({
    required this.id,
    required this.source,
    required this.target,
    required this.category,
  });

  final String id;
  final String source;
  final String target;
  final String category;

  factory MediaImportFileEntry.fromJson(Map<String, dynamic> json) => MediaImportFileEntry(
    id: (json['id'] as String?) ?? '',
    source: (json['source'] as String?) ?? '',
    target: (json['target'] as String?) ?? '',
    category: (json['category'] as String?) ?? '',
  );
}

class MediaImportSkipEntry {
  const MediaImportSkipEntry({required this.source, required this.reason});

  final String source;
  final String reason;

  factory MediaImportSkipEntry.fromJson(Map<String, dynamic> json) => MediaImportSkipEntry(
    source: (json['source'] as String?) ?? '',
    reason: (json['reason'] as String?) ?? '',
  );
}

class MediaImportPlanModel {
  const MediaImportPlanModel({
    required this.naming,
    required this.scope,
    required this.destination,
    required this.token,
    this.files = const [],
    this.subtitles = const [],
    this.skipped = const [],
  });

  final MediaOrganization naming;
  final String scope;
  final String destination;
  final String token;
  final List<MediaImportFileEntry> files;
  final List<MediaImportFileEntry> subtitles;
  final List<MediaImportSkipEntry> skipped;

  factory MediaImportPlanModel.fromJson(Map<String, dynamic> json) {
    final rawFiles = json['files'];
    final rawSubs = json['subtitles'];
    final rawSkipped = json['skipped'];
    return MediaImportPlanModel(
      naming: json['naming'] is Map<String, dynamic>
          ? MediaOrganization.fromJson(json['naming'] as Map<String, dynamic>)
          : const MediaOrganization(category: 'movie', title: ''),
      scope: (json['scope'] as String?) ?? 'parent',
      destination: (json['destination'] as String?) ?? '',
      token: (json['token'] as String?) ?? '',
      files: rawFiles is List
          ? rawFiles.whereType<Map<String, dynamic>>().map(MediaImportFileEntry.fromJson).toList()
          : const [],
      subtitles: rawSubs is List
          ? rawSubs.whereType<Map<String, dynamic>>().map(MediaImportFileEntry.fromJson).toList()
          : const [],
      skipped: rawSkipped is List
          ? rawSkipped.whereType<Map<String, dynamic>>().map(MediaImportSkipEntry.fromJson).toList()
          : const [],
    );
  }
}

class MetadataCandidateModel {
  const MetadataCandidateModel({
    required this.id,
    required this.kind,
    required this.name,
    this.originalName,
    this.year = 0,
    this.rating,
    this.poster,
    this.summary,
    this.source,
  });

  final String id;
  final String kind;
  final String name;
  final String? originalName;
  final int year;
  final double? rating;
  final String? poster;
  final String? summary;
  final String? source;

  factory MetadataCandidateModel.fromJson(Map<String, dynamic> json) => MetadataCandidateModel(
    id: (json['id'] as String?) ?? '',
    kind: (json['kind'] as String?) ?? 'movie',
    name: (json['name'] as String?) ?? '',
    originalName: json['originalName'] as String?,
    year: (json['year'] as num?)?.toInt() ?? 0,
    rating: (json['rating'] as num?)?.toDouble(),
    poster: json['poster'] as String?,
    summary: json['summary'] as String?,
    source: json['source'] as String?,
  );
}

class SubscriptionRuleModel {
  const SubscriptionRuleModel({
    required this.id,
    required this.name,
    required this.kind,
    this.feedUrl = '',
    this.query = '',
    this.protocol = 'all',
    this.minQuality = 'any',
    this.preferChineseSub = false,
    this.intervalMinutes = 60,
    this.enabled = true,
    this.autoDownload = true,
    this.lastRunAt,
    this.lastMatchTitle,
    this.lastError,
    this.matchCount = 0,
  });

  final String id;
  final String name;
  final String kind; // 'rss' | 'search'
  final String feedUrl;
  final String query;
  final String protocol;
  final String minQuality;
  final bool preferChineseSub;
  final int intervalMinutes;
  final bool enabled;
  final bool autoDownload;
  final String? lastRunAt;
  final String? lastMatchTitle;
  final String? lastError;
  final int matchCount;

  Map<String, dynamic> toPayload() => {
    if (id.isNotEmpty) 'id': id,
    'name': name,
    'kind': kind,
    if (kind == 'rss') 'feedUrl': feedUrl,
    if (kind == 'search') 'query': query,
    if (kind == 'search') 'protocol': protocol,
    'minQuality': minQuality,
    'preferChineseSub': preferChineseSub,
    'intervalMinutes': intervalMinutes,
    'enabled': enabled,
    'autoDownload': autoDownload,
  };

  SubscriptionRuleModel copyWith({
    String? name,
    String? feedUrl,
    String? query,
    String? protocol,
    String? minQuality,
    bool? preferChineseSub,
    int? intervalMinutes,
    bool? enabled,
    bool? autoDownload,
  }) => SubscriptionRuleModel(
    id: id,
    name: name ?? this.name,
    kind: kind,
    feedUrl: feedUrl ?? this.feedUrl,
    query: query ?? this.query,
    protocol: protocol ?? this.protocol,
    minQuality: minQuality ?? this.minQuality,
    preferChineseSub: preferChineseSub ?? this.preferChineseSub,
    intervalMinutes: intervalMinutes ?? this.intervalMinutes,
    enabled: enabled ?? this.enabled,
    autoDownload: autoDownload ?? this.autoDownload,
    lastRunAt: lastRunAt,
    lastMatchTitle: lastMatchTitle,
    lastError: lastError,
    matchCount: matchCount,
  );

  factory SubscriptionRuleModel.fromJson(Map<String, dynamic> json) => SubscriptionRuleModel(
    id: (json['id'] as String?) ?? '',
    name: (json['name'] as String?) ?? '',
    kind: (json['kind'] as String?) ?? 'search',
    feedUrl: (json['feedUrl'] as String?) ?? (json['url'] as String?) ?? '',
    query: (json['query'] as String?) ?? '',
    protocol: (json['protocol'] as String?) ?? 'all',
    minQuality: (json['minQuality'] as String?) ?? 'any',
    preferChineseSub: json['preferChineseSub'] == true,
    intervalMinutes: (json['intervalMinutes'] as num?)?.toInt() ?? 60,
    enabled: json['enabled'] != false,
    autoDownload: json['autoDownload'] != false,
    lastRunAt: (json['lastRunAt'] as String?) ?? (json['lastCheckedAt'] as String?),
    lastMatchTitle: (json['lastMatchTitle'] as String?) ?? (json['lastMatchedName'] as String?),
    lastError: json['lastError'] as String?,
    matchCount: (json['matchCount'] as num?)?.toInt() ?? (json['lastMatchCount'] as num?)?.toInt() ?? 0,
  );
}

class CredentialStatusModel {
  const CredentialStatusModel({
    this.configured = false,
    this.source = 'none',
    this.preview = '',
  });

  final bool configured;
  final String source;
  final String preview;

  factory CredentialStatusModel.fromJson(Map<String, dynamic> json) => CredentialStatusModel(
    configured: json['configured'] == true,
    source: (json['source'] as String?) ?? 'none',
    preview: (json['preview'] as String?) ?? '',
  );
}

class RateScheduleModel {
  const RateScheduleModel({
    this.enabled = false,
    this.startTime = '23:00',
    this.endTime = '07:00',
    this.downloadRateLimit = 0,
    this.uploadRateLimit = 0,
  });

  final bool enabled;
  final String startTime;
  final String endTime;
  final int downloadRateLimit;
  final int uploadRateLimit;

  Map<String, dynamic> toJson() => {
    'enabled': enabled,
    'startTime': startTime,
    'endTime': endTime,
    'downloadRateLimit': downloadRateLimit,
    'uploadRateLimit': uploadRateLimit,
  };

  factory RateScheduleModel.fromJson(Map<String, dynamic> json) => RateScheduleModel(
    enabled: json['enabled'] == true,
    startTime: (json['startTime'] as String?) ?? '23:00',
    endTime: (json['endTime'] as String?) ?? '07:00',
    downloadRateLimit: (json['downloadRateLimit'] as num?)?.toInt() ?? 0,
    uploadRateLimit: (json['uploadRateLimit'] as num?)?.toInt() ?? 0,
  );
}

class IntegrationsOverviewModel {
  const IntegrationsOverviewModel({
    this.tmdb = const CredentialStatusModel(),
    this.omdb = const CredentialStatusModel(),
    this.openSubtitles = const CredentialStatusModel(),
    this.assrt = const CredentialStatusModel(),
    this.outboundProxy = const CredentialStatusModel(),
    this.notificationsEnabled = false,
    this.rateSchedule = const RateScheduleModel(),
    this.autoImportCatalog = false,
    this.autoFetchChineseSubs = false,
    this.hardwareEncoder = '',
  });

  final CredentialStatusModel tmdb;
  final CredentialStatusModel omdb;
  final CredentialStatusModel openSubtitles;
  final CredentialStatusModel assrt;
  final CredentialStatusModel outboundProxy;
  final bool notificationsEnabled;
  final RateScheduleModel rateSchedule;
  final bool autoImportCatalog;
  final bool autoFetchChineseSubs;
  final String hardwareEncoder;

  factory IntegrationsOverviewModel.fromJson(Map<String, dynamic> json) {
    CredentialStatusModel cred(String key) => json[key] is Map<String, dynamic>
        ? CredentialStatusModel.fromJson(json[key] as Map<String, dynamic>)
        : const CredentialStatusModel();
    final notif = json['notifications'];
    return IntegrationsOverviewModel(
      tmdb: cred('tmdb'),
      omdb: cred('omdb'),
      openSubtitles: cred('openSubtitles'),
      assrt: cred('assrt'),
      outboundProxy: cred('outboundProxy'),
      notificationsEnabled: notif is Map<String, dynamic> && notif['enabled'] == true,
      rateSchedule: json['rateSchedule'] is Map<String, dynamic>
          ? RateScheduleModel.fromJson(json['rateSchedule'] as Map<String, dynamic>)
          : const RateScheduleModel(),
      autoImportCatalog: json['autoImportCatalog'] == true,
      autoFetchChineseSubs: json['autoFetchChineseSubs'] == true,
      hardwareEncoder: (json['hardwareEncoder'] as String?) ?? '',
    );
  }
}
