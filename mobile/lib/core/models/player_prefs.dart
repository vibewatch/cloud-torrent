class PlayerPrefs {
  const PlayerPrefs({
    this.subtitleSize = 'normal',
    this.subtitleBg = 'outline',
    this.subtitleLift = 28,
    this.defaultQuality = 0, // 0 = Original Direct Play, 1080, 720, 480
    this.autoPlayNext = true,
    this.skipIntroSeconds = 85,
  });

  final String subtitleSize; // 'small' | 'normal' | 'large' | 'xlarge'
  final String subtitleBg; // 'outline' | 'dim' | 'solid'
  final double subtitleLift;
  final int defaultQuality;
  final bool autoPlayNext;
  final int skipIntroSeconds;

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
  }) {
    return PlayerPrefs(
      subtitleSize: subtitleSize ?? this.subtitleSize,
      subtitleBg: subtitleBg ?? this.subtitleBg,
      subtitleLift: subtitleLift ?? this.subtitleLift,
      defaultQuality: defaultQuality ?? this.defaultQuality,
      autoPlayNext: autoPlayNext ?? this.autoPlayNext,
      skipIntroSeconds: skipIntroSeconds ?? this.skipIntroSeconds,
    );
  }

  Map<String, dynamic> toJson() => {
    'subtitleSize': subtitleSize,
    'subtitleBg': subtitleBg,
    'subtitleLift': subtitleLift,
    'defaultQuality': defaultQuality,
    'autoPlayNext': autoPlayNext,
    'skipIntroSeconds': skipIntroSeconds,
  };

  factory PlayerPrefs.fromJson(Map<String, dynamic> json) {
    return PlayerPrefs(
      subtitleSize: (json['subtitleSize'] as String?) ?? 'normal',
      subtitleBg: (json['subtitleBg'] as String?) ?? 'outline',
      subtitleLift: (json['subtitleLift'] as num?)?.toDouble() ?? 28,
      defaultQuality: (json['defaultQuality'] as num?)?.toInt() ?? 0,
      autoPlayNext: json['autoPlayNext'] != false,
      skipIntroSeconds: (json['skipIntroSeconds'] as num?)?.toInt() ?? 85,
    );
  }
}
