class PlayerPrefs {
  const PlayerPrefs({
    this.subtitleSize = 'normal',
    this.subtitleBg = 'outline',
    this.subtitleLift = 28,
    this.defaultQuality = 0, // 0 = Original Direct Play, 1080, 720, 480
    this.autoPlayNext = true,
    this.skipIntroSeconds = 85,
    this.wifiOnlyOffline = true,
    this.warnCellularOriginal = true,
    this.smartDeleteWatchedOffline = false,
    this.biometricLockEnabled = false,
    this.tvFocusMode = false,
    this.activeProfileId = 'default',
  });

  final String subtitleSize; // 'small' | 'normal' | 'large' | 'xlarge'
  final String subtitleBg; // 'outline' | 'dim' | 'solid'
  final double subtitleLift;
  final int defaultQuality;
  final bool autoPlayNext;
  final int skipIntroSeconds;
  final bool wifiOnlyOffline;
  final bool warnCellularOriginal;
  final bool smartDeleteWatchedOffline;
  final bool biometricLockEnabled;
  final bool tvFocusMode;
  final String activeProfileId;

  double get subtitleFontPx => switch (subtitleSize) {
    'small' => 17,
    'large' => 26,
    'xlarge' => 31,
    _ => 22,
  };

  PlayerPrefs copyWith({
    String? subtitleSize,
    String? subtitleBg,
    double? subtitleLift,
    int? defaultQuality,
    bool? autoPlayNext,
    int? skipIntroSeconds,
    bool? wifiOnlyOffline,
    bool? warnCellularOriginal,
    bool? smartDeleteWatchedOffline,
    bool? biometricLockEnabled,
    bool? tvFocusMode,
    String? activeProfileId,
  }) {
    return PlayerPrefs(
      subtitleSize: subtitleSize ?? this.subtitleSize,
      subtitleBg: subtitleBg ?? this.subtitleBg,
      subtitleLift: subtitleLift ?? this.subtitleLift,
      defaultQuality: defaultQuality ?? this.defaultQuality,
      autoPlayNext: autoPlayNext ?? this.autoPlayNext,
      skipIntroSeconds: skipIntroSeconds ?? this.skipIntroSeconds,
      wifiOnlyOffline: wifiOnlyOffline ?? this.wifiOnlyOffline,
      warnCellularOriginal: warnCellularOriginal ?? this.warnCellularOriginal,
      smartDeleteWatchedOffline: smartDeleteWatchedOffline ?? this.smartDeleteWatchedOffline,
      biometricLockEnabled: biometricLockEnabled ?? this.biometricLockEnabled,
      tvFocusMode: tvFocusMode ?? this.tvFocusMode,
      activeProfileId: activeProfileId ?? this.activeProfileId,
    );
  }

  Map<String, dynamic> toJson() => {
    'subtitleSize': subtitleSize,
    'subtitleBg': subtitleBg,
    'subtitleLift': subtitleLift,
    'defaultQuality': defaultQuality,
    'autoPlayNext': autoPlayNext,
    'skipIntroSeconds': skipIntroSeconds,
    'wifiOnlyOffline': wifiOnlyOffline,
    'warnCellularOriginal': warnCellularOriginal,
    'smartDeleteWatchedOffline': smartDeleteWatchedOffline,
    'biometricLockEnabled': biometricLockEnabled,
    'tvFocusMode': tvFocusMode,
    'activeProfileId': activeProfileId,
  };

  factory PlayerPrefs.fromJson(Map<String, dynamic> json) {
    return PlayerPrefs(
      subtitleSize: (json['subtitleSize'] as String?) ?? 'normal',
      subtitleBg: (json['subtitleBg'] as String?) ?? 'outline',
      subtitleLift: (json['subtitleLift'] as num?)?.toDouble() ?? 28,
      defaultQuality: (json['defaultQuality'] as num?)?.toInt() ?? 0,
      autoPlayNext: json['autoPlayNext'] != false,
      skipIntroSeconds: (json['skipIntroSeconds'] as num?)?.toInt() ?? 85,
      wifiOnlyOffline: json['wifiOnlyOffline'] != false,
      warnCellularOriginal: json['warnCellularOriginal'] != false,
      smartDeleteWatchedOffline: json['smartDeleteWatchedOffline'] == true,
      biometricLockEnabled: json['biometricLockEnabled'] == true,
      tvFocusMode: json['tvFocusMode'] == true,
      activeProfileId: (json['activeProfileId'] as String?) ?? 'default',
    );
  }
}
