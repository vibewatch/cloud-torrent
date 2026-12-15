class TorrentFile {
  const TorrentFile({
    required this.path,
    required this.size,
    this.percent = 0,
    this.started = false,
    this.selected = true,
    this.ready = false,
  });

  final String path;
  final int size;
  final double percent;
  final bool started;
  final bool selected;
  final bool ready;

  factory TorrentFile.fromJson(Map<String, dynamic> json) {
    return TorrentFile(
      path: (json['Path'] as String?) ?? '',
      size: _asInt(json['Size']),
      percent: _asDouble(json['Percent']),
      started: json['Started'] == true,
      selected: json['Selected'] != false,
      ready: json['Ready'] == true,
    );
  }
}

class TorrentItem {
  const TorrentItem({
    required this.infoHash,
    this.protocol = 'bittorrent',
    this.name = '',
    this.loaded = false,
    this.downloaded = 0,
    this.size = 0,
    this.started = false,
    this.percent = 0,
    this.downloadRate = 0,
    this.uploadRate = 0,
    this.uploaded = 0,
    this.activePeers = 0,
    this.totalPeers = 0,
    this.active = false,
    this.queueOrder = 0,
    this.selectedSize = 0,
    this.selectedDownloaded = 0,
    this.status = '',
    this.error,
    this.review = false,
    this.ready = false,
    this.selectedReady = false,
    this.etaSeconds = 0,
    this.fileCount = 0,
  });

  final String infoHash;
  final String protocol;
  final String name;
  final bool loaded;
  final int downloaded;
  final int size;
  final bool started;
  final double percent;
  final double downloadRate;
  final double uploadRate;
  final int uploaded;
  final int activePeers;
  final int totalPeers;
  final bool active;
  final int queueOrder;
  final int selectedSize;
  final int selectedDownloaded;
  final String status;
  final String? error;
  final bool review;
  final bool ready;
  final bool selectedReady;
  final double etaSeconds;
  final int fileCount;

  bool get isCompleted => ready || selectedReady || status == 'seeding' || status == 'completed';
  bool get isSeeding => status == 'seeding' || (isCompleted && started);
  int get effectiveSize => selectedSize > 0 ? selectedSize : size;
  int get effectiveDownloaded => selectedSize > 0 ? selectedDownloaded : downloaded;

  factory TorrentItem.fromJson(Map<String, dynamic> json, [String? fallbackHash]) {
    return TorrentItem(
      infoHash: (json['InfoHash'] as String?) ?? fallbackHash ?? '',
      protocol: (json['Protocol'] as String?) ?? 'bittorrent',
      name: (json['Name'] as String?) ?? fallbackHash ?? '',
      loaded: json['Loaded'] == true,
      downloaded: _asInt(json['Downloaded']),
      size: _asInt(json['Size']),
      started: json['Started'] == true,
      percent: _asDouble(json['Percent']),
      downloadRate: _asDouble(json['DownloadRate']),
      uploadRate: _asDouble(json['UploadRate']),
      uploaded: _asInt(json['Uploaded']),
      activePeers: _asInt(json['ActivePeers']),
      totalPeers: _asInt(json['TotalPeers']),
      active: json['Active'] == true,
      queueOrder: _asInt(json['QueueOrder']),
      selectedSize: _asInt(json['SelectedSize']),
      selectedDownloaded: _asInt(json['SelectedDownloaded']),
      status: (json['Status'] as String?) ?? '',
      error: json['Error'] as String?,
      review: json['Review'] == true,
      ready: json['Ready'] == true,
      selectedReady: json['SelectedReady'] == true,
      etaSeconds: _asDouble(json['ETASeconds']),
      fileCount: _asInt(json['FileCount']),
    );
  }
}

class P2PStats {
  const P2PStats({
    this.btPort = 0,
    this.btDhtNodesLive = 0,
    this.btDhtNodesCached = 0,
    this.ed2kTcpPort = 0,
    this.ed2kHighId = false,
    this.ed2kServersTotal = 0,
    this.ed2kServersHealthy = 0,
    this.kadUdpPort = 0,
    this.kadContacts = 0,
    this.kadVerified = 0,
    this.kadExternalIp = '',
    this.kadFirewalled = false,
    this.kadLookups = 0,
    this.kadSourcesFound = 0,
  });

  final int btPort;
  final int btDhtNodesLive;
  final int btDhtNodesCached;
  final int ed2kTcpPort;
  final bool ed2kHighId;
  final int ed2kServersTotal;
  final int ed2kServersHealthy;
  final int kadUdpPort;
  final int kadContacts;
  final int kadVerified;
  final String kadExternalIp;
  final bool kadFirewalled;
  final int kadLookups;
  final int kadSourcesFound;

  factory P2PStats.fromJson(Map<String, dynamic> json) {
    return P2PStats(
      btPort: _asInt(json['btPort']),
      btDhtNodesLive: _asInt(json['btDhtNodesLive']),
      btDhtNodesCached: _asInt(json['btDhtNodesCached']),
      ed2kTcpPort: _asInt(json['ed2kTcpPort']),
      ed2kHighId: json['ed2kHighId'] == true,
      ed2kServersTotal: _asInt(json['ed2kServersTotal']),
      ed2kServersHealthy: _asInt(json['ed2kServersHealthy']),
      kadUdpPort: _asInt(json['kadUdpPort']),
      kadContacts: _asInt(json['kadContacts']),
      kadVerified: _asInt(json['kadVerified']),
      kadExternalIp: (json['kadExternalIp'] as String?) ?? '',
      kadFirewalled: json['kadFirewalled'] == true,
      kadLookups: _asInt(json['kadLookups']),
      kadSourcesFound: _asInt(json['kadSourcesFound']),
    );
  }
}

class RateLimitRuntime {
  const RateLimitRuntime({
    this.scheduled = false,
    this.active = false,
    this.window = '',
    this.downloadRateLimit = 0,
    this.uploadRateLimit = 0,
  });

  final bool scheduled;
  final bool active;
  final String window;
  final int downloadRateLimit;
  final int uploadRateLimit;

  factory RateLimitRuntime.fromJson(Map<String, dynamic> json) {
    return RateLimitRuntime(
      scheduled: json['scheduled'] == true,
      active: json['active'] == true,
      window: (json['window'] as String?) ?? '',
      downloadRateLimit: _asInt(json['downloadRateLimit']),
      uploadRateLimit: _asInt(json['uploadRateLimit']),
    );
  }
}

class NetworkStatusResponse {
  const NetworkStatusResponse({
    this.p2p = const P2PStats(),
    this.rateLimit = const RateLimitRuntime(),
    this.trackersHealthy = 0,
    this.trackersTotal = 0,
    this.providersHealthy = 0,
    this.providersTotal = 0,
    this.generatedAt = '',
  });

  final P2PStats p2p;
  final RateLimitRuntime rateLimit;
  final int trackersHealthy;
  final int trackersTotal;
  final int providersHealthy;
  final int providersTotal;
  final String generatedAt;

  factory NetworkStatusResponse.fromJson(Map<String, dynamic> json) {
    return NetworkStatusResponse(
      p2p: json['p2p'] is Map<String, dynamic>
          ? P2PStats.fromJson(json['p2p'] as Map<String, dynamic>)
          : const P2PStats(),
      rateLimit: json['rateLimit'] is Map<String, dynamic>
          ? RateLimitRuntime.fromJson(json['rateLimit'] as Map<String, dynamic>)
          : const RateLimitRuntime(),
      trackersHealthy: _asInt(json['trackersHealthy']),
      trackersTotal: _asInt(json['trackersTotal']),
      providersHealthy: _asInt(json['providersHealthy']),
      providersTotal: _asInt(json['providersTotal']),
      generatedAt: (json['generatedAt'] as String?) ?? '',
    );
  }
}

class ServerConfigSummary {
  const ServerConfigSummary({
    this.downloadDirectory = '',
    this.downloadRateLimit = 0,
    this.uploadRateLimit = 0,
    this.enableSeeding = false,
    this.maxActiveDownloads = 0,
    this.incomingPort = 50007,
  });

  final String downloadDirectory;
  final int downloadRateLimit;
  final int uploadRateLimit;
  final bool enableSeeding;
  final int maxActiveDownloads;
  final int incomingPort;

  factory ServerConfigSummary.fromJson(Map<String, dynamic> json) {
    return ServerConfigSummary(
      downloadDirectory: (json['DownloadDirectory'] as String?) ?? '',
      downloadRateLimit: _asInt(json['DownloadRateLimit']),
      uploadRateLimit: _asInt(json['UploadRateLimit']),
      enableSeeding: json['EnableSeeding'] == true,
      maxActiveDownloads: _asInt(json['MaxActiveDownloads']),
      incomingPort: _asInt(json['IncomingPort'], fallback: 50007),
    );
  }
}

class AppStateModel {
  const AppStateModel({
    this.title = 'Cloud Torrent',
    this.version = '',
    this.runtime = '',
    this.diskFree = 0,
    this.diskTotal = 0,
    this.mediaAvailable = false,
    this.torrents = const [],
    this.config = const ServerConfigSummary(),
    this.p2p = const P2PStats(),
    this.rateLimit = const RateLimitRuntime(),
    this.warnings = const [],
  });

  final String title;
  final String version;
  final String runtime;
  final int diskFree;
  final int diskTotal;
  final bool mediaAvailable;
  final List<TorrentItem> torrents;
  final ServerConfigSummary config;
  final P2PStats p2p;
  final RateLimitRuntime rateLimit;
  final List<String> warnings;

  factory AppStateModel.fromJson(Map<String, dynamic> json) {
    final stats = json['Stats'] is Map<String, dynamic>
        ? json['Stats'] as Map<String, dynamic>
        : const <String, dynamic>{};
    final system = stats['System'] is Map<String, dynamic>
        ? stats['System'] as Map<String, dynamic>
        : const <String, dynamic>{};
    final health = json['Health'] is Map<String, dynamic>
        ? json['Health'] as Map<String, dynamic>
        : const <String, dynamic>{};
    final media = json['Media'] is Map<String, dynamic>
        ? json['Media'] as Map<String, dynamic>
        : const <String, dynamic>{};
    final rawTorrents = json['Torrents'];
    final torrents = <TorrentItem>[];
    if (rawTorrents is Map<String, dynamic>) {
      rawTorrents.forEach((key, value) {
        if (value is Map<String, dynamic>) {
          torrents.add(TorrentItem.fromJson(value, key));
        }
      });
    }
    torrents.sort((a, b) {
      if (a.started != b.started) return a.started ? -1 : 1;
      if (a.isCompleted != b.isCompleted) return a.isCompleted ? 1 : -1;
      return a.name.toLowerCase().compareTo(b.name.toLowerCase());
    });

    final rawWarnings = health['Warnings'];
    final warnings = rawWarnings is List
        ? rawWarnings.whereType<String>().toList()
        : const <String>[];

    return AppStateModel(
      title: (stats['Title'] as String?) ?? 'Cloud Torrent',
      version: (stats['Version'] as String?) ?? '',
      runtime: (stats['Runtime'] as String?) ?? '',
      diskFree: _asInt(system['diskFree'], fallback: _asInt(health['DiskFree'])),
      diskTotal: _asInt(system['diskTotal']),
      mediaAvailable: media['Available'] == true,
      torrents: torrents,
      config: json['Config'] is Map<String, dynamic>
          ? ServerConfigSummary.fromJson(json['Config'] as Map<String, dynamic>)
          : const ServerConfigSummary(),
      p2p: json['P2P'] is Map<String, dynamic>
          ? P2PStats.fromJson(json['P2P'] as Map<String, dynamic>)
          : const P2PStats(),
      rateLimit: json['RateLimit'] is Map<String, dynamic>
          ? RateLimitRuntime.fromJson(json['RateLimit'] as Map<String, dynamic>)
          : const RateLimitRuntime(),
      warnings: warnings,
    );
  }
}

int _asInt(dynamic value, {int fallback = 0}) {
  if (value is int) return value;
  if (value is num) return value.toInt();
  if (value is String) return int.tryParse(value) ?? fallback;
  return fallback;
}

double _asDouble(dynamic value, {double fallback = 0}) {
  if (value is double) return value;
  if (value is num) return value.toDouble();
  if (value is String) return double.tryParse(value) ?? fallback;
  return fallback;
}
