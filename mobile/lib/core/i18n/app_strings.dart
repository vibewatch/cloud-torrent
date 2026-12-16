import 'package:flutter/widgets.dart';

class AppStrings {
  const AppStrings._(this.isZh);

  final bool isZh;

  static AppStrings of(BuildContext context) {
    final code = Localizations.localeOf(context).languageCode.toLowerCase();
    return AppStrings._(code.startsWith('zh'));
  }

  static AppStrings forLocale(Locale? locale) {
    final code = (locale?.languageCode ?? 'en').toLowerCase();
    return AppStrings._(code.startsWith('zh'));
  }

  String _t(String en, String zh) => isZh ? zh : en;

  String get appTitle => 'Cloud Torrent';

  // Tabs
  String get tabMedia => _t('Media library', '媒体库');
  String get tabDiscover => _t('Movies & TV', '影视发现');
  String get tabSearch => _t('Resource search', '资源搜索');
  String get tabDownloads => _t('Downloads', '下载');
  String get tabSettings => _t('Settings', '设置');

  // Server connection & onboarding
  String get connectServer => _t('Connect to Server', '连接服务器');
  String get connectSubtitle => _t(
    'Connect to your self-hosted Cloud Torrent server to stream 4K/HDR media natively and manage BitTorrent, eD2K/KAD, and HTTP downloads.',
    '连接您自托管的 Cloud Torrent 服务器，原画硬解播放 4K/HDR 影音并管理 BitTorrent、eD2K/KAD 与 HTTP 下载。',
  );
  String get savedServers => _t('Saved servers', '已保存的服务器');
  String get addServer => _t('Add server', '添加服务器');
  String get editServer => _t('Edit server', '编辑服务器');
  String get serverName => _t('Server name', '服务器名称');
  String get serverNameHint => _t('Home NAS / Cloud VPS', '家庭 NAS / 云端服务器');
  String get serverUrl => _t('Server URL', '服务器地址');
  String get serverUrlHint => _t('https://media.example.com or http://192.168.1.50:3000', 'https://media.example.com 或 http://192.168.1.50:3000');
  String get usernameOptional => _t('Username (optional)', '用户名（可选）');
  String get passwordOptional => _t('Password (optional)', '密码（可选）');
  String get testAndSave => _t('Test & Connect', '测试并连接');
  String get testingConnection => _t('Testing connection…', '正在测试连接…');
  String get connectedTo => _t('Connected', '已连接');
  String get switchServer => _t('Switch server', '切换服务器');
  String get invalidServerUrl => _t('Enter a valid http:// or https:// server address.', '请输入有效的 http:// 或 https:// 服务器地址。');
  String get authRequiredError => _t('Authentication failed. Check username and password.', '认证失败，请检查用户名和密码。');
  String get serverUnreachable => _t('Could not reach server. Check URL and network.', '无法连接服务器，请检查地址与网络。');
  String get deleteServer => _t('Remove server', '删除服务器');
  String get activeBadge => _t('Active', '当前');

  // Common actions
  String get retry => _t('Retry', '重试');
  String get refresh => _t('Refresh', '刷新');
  String get cancel => _t('Cancel', '取消');
  String get confirm => _t('Confirm', '确认');
  String get save => _t('Save', '保存');
  String get delete => _t('Delete', '删除');
  String get close => _t('Close', '关闭');
  String get play => _t('Play', '播放');
  String get resume => _t('Resume', '继续播放');
  String get pause => _t('Pause', '暂停');
  String get start => _t('Start', '开始');
  String get copyLink => _t('Copy link', '复制链接');
  String get linkCopied => _t('Link copied', '链接已复制');
  String get download => _t('Download', '下载');
  String get downloadStarted => _t('Added to download queue', '已加入下载队列');
  String get search => _t('Search', '搜索');
  String get all => _t('All', '全部');
  String get clear => _t('Clear', '清除');

  // Media Library
  String get continueWatching => _t('Continue watching', '继续观看');
  String get favorites => _t('Favorites', '收藏');
  String get movies => _t('Movies', '电影');
  String get tvSeries => _t('TV Series', '剧集');
  String get music => _t('Music', '音乐');
  String get searchLibraryHint => _t('Filter library by title or filename…', '按片名或文件名筛选媒体库…');
  String get emptyLibraryTitle => _t('Your Media Library is empty', '媒体库暂无内容');
  String get emptyLibraryBody => _t(
    'Import completed downloads from your server or grab new releases from Movies & TV.',
    '您可以在下载完成后整理入库，或前往“影视发现”下载最新电影与剧集。',
  );
  String get episodes => _t('Episodes', '选集');
  String get previews => _t('12-Frame Previews', '12 帧画质预览');
  String get mediaTracks => _t('Audio & Subtitles', '音轨与字幕');
  String get synopsis => _t('Synopsis', '剧情简介');
  String get castAndCrew => _t('Cast & Crew', '演职员');
  String get director => _t('Director', '导演');
  String get stars => _t('Stars', '主演');
  String get watched => _t('Watched', '已看完');
  String get addToFavorites => _t('Favorite', '收藏');
  String get removeFromFavorites => _t('Favorited', '已收藏');

  // Cinema Player
  String get audioTracks => _t('Audio tracks', '音轨');
  String get subtitles => _t('Subtitles', '字幕');
  String get subtitleOff => _t('Off', '关闭字幕');
  String get onlineSubtitles => _t('Online subtitles', '在线字幕');
  String get searchingSubtitles => _t('Searching Shooter, ASSRT & OpenSubtitles…', '正在搜索射手、伪射手与 OpenSubtitles…');
  String get noSubtitlesFound => _t('No online subtitles found.', '未找到匹配的在线字幕。');
  String get saveSubtitlePermanently => _t('Save beside video', '永久保存至片库');
  String get subtitleSaved => _t('Saved UTF-8 subtitle beside video', '已保存 UTF-8 外挂字幕至视频同目录');
  String get subtitleApplied => _t('Subtitle loaded', '已加载字幕');
  String get playbackSpeed => _t('Speed', '倍速');
  String get chapters => _t('Chapters', '章节');
  String get skipIntro => _t('Skip Intro', '跳过片头');
  String get nextEpisode => _t('Next Episode', '下一集');
  String get aspectRatio => _t('Aspect', '画面比例');
  String get fitScreen => _t('Fit', '适应');
  String get fillScreen => _t('Fill', '铺满');
  String get originalQuality => _t('Original · Direct Play', '原画 · 硬解直连');
  String get hardwareDecoded => _t('libmpv Hardware Decode', 'libmpv 硬件解码');
  String get quality => _t('Quality', '画质');
  String get qualityOriginal => _t('Original (Direct Play)', '原画（硬解直连）');
  String get qualitySaver => _t('480p Saver', '480p 省流');
  String get preparingStream => _t('Preparing transcoded stream…', '正在准备转码流…');
  String get screenLocked => _t('Screen locked', '屏幕已锁定');
  String get screenUnlocked => _t('Screen unlocked', '已解锁屏幕');
  String get brightness => _t('Brightness', '亮度');
  String get volume => _t('Volume', '音量');
  String get subtitleStyle => _t('Subtitle style', '字幕样式');
  String get subtitleDelay => _t('Subtitle sync', '字幕时间偏移');
  String get audioDelay => _t('Audio sync', '音画同步偏移');
  String get audioBoost => _t('Audio boost', '音量增益');
  String get sizeSmall => _t('Small', '小');
  String get sizeNormal => _t('Normal', '标准');
  String get sizeLarge => _t('Large', '大');
  String get sizeXLarge => _t('XL', '特大');
  String get bgOutline => _t('Clean', '纯净无框');
  String get bgDim => _t('Dim', '半透明底');
  String get bgSolid => _t('Solid', '深黑底');
  String get reset => _t('Reset', '重置');
  String get bookmarks => _t('Bookmarks', '书签');
  String get addBookmark => _t('Add bookmark', '添加书签');
  String get upNextIn => _t('Next episode in', '即将播放下一集');
  String get offlineDownloads => _t('Offline downloads', '离线缓存');
  String get downloadOffline => _t('Save offline', '离线缓存');
  String get offlineMode => _t('Offline playback', '本地离线播放');
  String get chooseFiles => _t('Choose files', '选择文件');
  String get organizeAndImport => _t('Organize & import', '整理并入库');
  String get matchMetadata => _t('Match metadata', '匹配影视信息');
  String get subscriptions => _t('Subscriptions', '自动订阅');
  String get runNow => _t('Run now', '立即运行');
  String get markWatched => _t('Mark watched', '标记已看');
  String get markUnwatched => _t('Mark unwatched', '标记未看');
  String get dismissContinue => _t('Remove from Continue', '移出继续观看');
  String get unwatched => _t('Unwatched', '未看');
  String get pairViaUri => _t('Import pairing link', '导入配对链接');
  String get exportPairing => _t('Copy pairing link', '复制服务器配对链接');
  String get clearCache => _t('Clear image cache', '清理海报缓存');
  String get cacheCleared => _t('Image cache cleared', '海报缓存已清理');
  String get pictureInPicture => _t('Picture-in-Picture', '画中画');
  String get playbackErrorTitle => _t('Playback could not continue', '播放中断');
  String get tryTranscodeFallback => _t('Try 1080p HLS', '切换 1080p 兼容流');
  String get sharedLinkAdded => _t('Shared link sent to download queue', '已将分享的链接加入下载队列');

  // Discover
  String get discoverMovies => _t('Movies', '电影');
  String get discoverSeries => _t('TV Series', '剧集');
  String get searchCatalogHint => _t('Search title, director, actor…', '搜索片名、导演、主演…');
  String get availableDownloads => _t('Available editions', '可用下载版本');
  String get loadingEditions => _t('Fetching live torrent & eD2K editions…', '正在获取实时 BT 与 eD2K 片源…');
  String get noEditions => _t('No download editions found yet.', '暂未找到可用片源。');
  String get inLibrary => _t('In Library', '已入库');
  String get downloading => _t('Downloading', '下载中');
  String get watchlist => _t('Watchlist', '追剧关注');
  String get addToWatchlist => _t('Add to Watchlist', '加入追剧关注');
  String get inWatchlist => _t('Watching', '已关注');
  String get removedFromWatchlist => _t('Removed from Watchlist', '已取消追剧关注');
  String get addedToWatchlist => _t('Added to Watchlist', '已加入追剧关注');
  String get camWarning => _t('CAM / TS', '枪版');
  String get chineseSub => _t('CN Sub', '中字');

  // Resource Search
  String get searchResourcesHint => _t('Search magnet, BT, eD2K, KAD, IMDb ID…', '搜索电影、剧集、IMDb 编号、eD2K/KAD…');
  String get protocolAll => _t('All networks', '全部网络');
  String get protocolBT => _t('BitTorrent', 'BT 种子');
  String get protocolP2P => _t('eD2K / KAD', 'eD2K / KAD');
  String get loadMore => _t('Load more', '加载更多');
  String get subscribeSearch => _t('Subscribe to search', '订阅当前搜索');
  String get subscriptionCreated => _t('Search subscription saved', '搜索订阅已创建');
  String get searchEmptyPrompt => _t('Search across 33+ BitTorrent sites, eD2K servers, and KAD DHT.', '一键跨 33+ BT 站点、eD2K 服务器与 KAD DHT 搜索资源。');
  String get noSearchResults => _t('No results matched this filter.', '当前筛选条件下没有匹配结果。');

  // Downloads
  String get quickAdd => _t('Add link', '添加下载');
  String get quickAddHint => _t('Paste magnet:, ed2k://, or https:// link(s)', '粘贴磁力链接、ed2k:// 或 HTTP(S) 下载地址');
  String get quickAddSubmit => _t('Start download', '开始下载');
  String get filterActive => _t('Active', '进行中');
  String get filterCompleted => _t('Completed', '已完成');
  String get filterSeeding => _t('Seeding', '做种中');
  String get noDownloads => _t('No transfers in this view.', '当前视图下没有任务。');
  String get deleteTaskOnly => _t('Remove task (keep files)', '仅移除任务（保留文件）');
  String get purgeTaskAndFiles => _t('Cancel & delete files', '取消并删除文件');
  String get torrentFiles => _t('Files', '文件列表');
  String get seeding => _t('Seeding', '做种中');
  String get queued => _t('Queued', '排队中');
  String get paused => _t('Paused', '已暂停');
  String get completed => _t('Completed', '已完成');

  // Settings & Network
  String get appearance => _t('Appearance & Language', '外观与语言');
  String get themeMode => _t('Theme', '主题外观');
  String get themeDark => _t('Cinema Dark', '影院深色');
  String get themeLight => _t('Light', '浅色');
  String get themeSystem => _t('System', '跟随系统');
  String get language => _t('Language', '界面语言');
  String get languageAuto => _t('System default', '跟随系统');
  String get p2pNetworkStatus => _t('P2P Network Health', 'P2P 网络健康状态');
  String get refreshNetwork => _t('Refresh P2P', '刷新网络');
  String get highId => _t('HighID', 'HighID');
  String get lowId => _t('LowID', 'LowID');
  String get diskFree => _t('Disk free', '剩余空间');
  String get version => _t('Version', '版本');
  String get rateLimit => _t('Rate limit', '限速状态');
  String get unlimited => _t('Unlimited', '不限速');
  String get deepLinkAdded => _t('Received link and sent to server', '已拦截链接并发送至服务器下载');

  // Strong-scenario additions (#2-#13)
  String get streamNow => _t('Stream now', '边下边播');
  String get uploadTorrentFile => _t('Upload .torrent', '上传 .torrent 种子');
  String get torrentUploaded => _t('Torrent uploaded', '种子已上传并加入下载');
  String get clipboardLinkFound => _t('Download link found in clipboard', '检测到剪贴板中有下载链接');
  String get clipboardPairingFound => _t('Server pairing link in clipboard', '检测到剪贴板中有服务器配对链接');
  String get scanQrCode => _t('Scan QR code', '扫码配对');
  String get qrUnavailableHint => _t('QR scanner unavailable; paste pairing URI instead.', '未检测到相机扫码器，请直接粘贴配对链接。');
  String get lanUrlOptional => _t('Local LAN URL (optional, auto-fast at home)', '局域网内网地址（可选，在家自动满速直连）');
  String get shareGuestLink => _t('Share link', '限时分享');
  String get createGuestLink => _t('Create expiring guest link', '生成免密限时分享链接');
  String get castToTv => _t('Cast to TV', '投屏到电视');
  String get airPlay => _t('AirPlay', '隔空播放 (AirPlay)');
  String get externalPlayer => _t('Open in external player', '用外部播放器打开');
  String get dualSubtitle => _t('Secondary subtitle (bilingual)', '副字幕（双语同屏）');
  String get sleepTimer => _t('Sleep timer', '睡眠定时');
  String get sleepTimerOff => _t('Off', '关闭');
  String get connect => _t('Connect', '连接');
  String get copy => _t('Copy', '复制');
  String get add => _t('Add', '添加');
  String get downloadSeason => _t('Download season', '整季缓存');
  String get seasonQueued => _t('Season episodes queued for offline', '已将整季分集加入离线缓存');
  String get wifiOnlyBlocked => _t('Blocked by Wi-Fi only offline setting', '已开启仅 Wi-Fi 缓存，蜂窝网络下已暂停');
  String get cellularOriginalWarn => _t('Streaming original quality on cellular data', '当前正使用蜂窝网络播放原画，建议切换 720p 省流');
  String get switch720p => _t('Switch 720p', '切至 720p');
  String get versions => _t('Versions', '画质版本');
  String get familyProfiles => _t('Family profiles', '家庭成员 Profile');
  String get storageGuardian => _t('NAS Storage Guardian', 'NAS 磁盘管家与清理');
  String get watchSync => _t('Trakt & Douban Sync', 'Trakt / 豆瓣观影同步');
  String get appLockedTitle => _t('Cloud Torrent is locked', 'Cloud Torrent 已锁定');
  String get unlockNow => _t('Unlock', '验证解锁');
  String get biometricLock => _t('Biometric / Device Lock', '生物识别 / 设备锁屏保护');
  String get wifiOnlyOfflineLabel => _t('Wi-Fi only offline downloads', '仅在 Wi-Fi 下进行离线缓存');
  String get warnCellularLabel => _t('Warn on cellular original playback', '蜂窝网络播放原画时提醒');
  String get smartCleanupLabel => _t('Auto-delete watched offline episodes', '看完后自动清理本地离线缓存');
  String get tvFocusModeLabel => _t('Android TV / D-Pad high-contrast focus', '电视 / 遥控器高亮焦点模式');
  String get musicQueue => _t('Play queue', '播放队列');
  String get swapSource => _t('Swap source', '一键换源');
  String get batchImportAll => _t('Batch import all ready', '一键批量入库');
  String get batchFilmList => _t('Batch film list', '片单批量找片');
  String get fleetNodes => _t('Multi-node fleet', '多节点集群协同');
  String get securityAuditLog => _t('Security audit log', '安全审计日志');
  String get checkAppUpdates => _t('Check for app updates', '检查客户端更新');
  String get transferHistory => _t('Transfer history', '下载历史账本');
  String get sweepJunk => _t('Sweep post-import junk', '清理残留 Sample 与空目录');
  String get batchFillSubtitles => _t('Batch fill missing Chinese subtitles', '批量补齐缺失中文字幕');
  String get compact720pOffline => _t('720p Compact (~600 MB)', '720p 省流版（约 600 MB）');
  String get prioritize => _t('Prioritize', '优先下载');
  String get prioritizedNotice => _t('Moved to top of download queue', '已置顶并优先开始下载');
  String get sortDownloads => _t('Sort downloads', '排序方式');
  String get sortBySpeed => _t('Download speed', '下载速率');
  String get sortByProgress => _t('Progress', '完成进度');
  String get sortByEta => _t('Shortest ETA', '预计剩余时间');
  String get sortByPeers => _t('Peers', '节点数');
  String get sortByQueue => _t('Queue order', '队列顺序');
  String get sortByName => _t('Name', '名称');
  String get sortBySize => _t('Largest first', '体积从大到小');
  String get shuffle => _t('Shuffle', '随机播放');
  String get repeat => _t('Repeat', '单曲循环');
  String get videoOnly => _t('Video only', '仅视频');
  String get castingStarted => _t('Casting started', '已开始投屏播放');
  String get packFailed => _t('Pack failed', '打包失败');
  String get canonicalTitle => _t('Canonical title', '规范片名');
  String get previewTargetPaths => _t('Preview target paths', '预览目标入库路径');
  String get confirmImport => _t('Confirm import', '确认入库');
  String get sortBy => _t('Sort by', '排序方式');
  String get recentlyAdded => _t('Recently added', '最近入库');
  String get storageLocation => _t('Storage location', '存储位置');
  String get highestRated => _t('Highest rated', '评分最高');
  String get newestYear => _t('Newest year', '年份最新');
  String get watchlistEmpty => _t('Your Watchlist is empty', '追剧单还是空的');
  String get endOfEpisode => _t('End of episode', '本集播完');
  String get pauseAtEndOfEpisode => _t('Pause at end of episode', '本集播完后自动暂停');
  String get transcodeFailed => _t('Transcode failed', '转码失败');
  String get anySize => _t('Any size', '不限体积');
  String get newProfileName => _t('New profile name', '新成员名称');
  String get optionalPin => _t('Optional PIN', '可选 PIN 码');
  String get traktClientId => _t('Trakt Client ID', 'Trakt 客户端 ID');
  String get traktAccessToken => _t('Trakt Access Token', 'Trakt 访问令牌');
  String get doubanUserId => _t('Douban User ID', '豆瓣用户 ID');
  String get traktSyncComplete => _t('Trakt sync complete', 'Trakt 同步完成');
  String get pushTrakt => _t('Push Trakt', '推送至 Trakt');
  String get nodeNameHint => _t('Node name (e.g. HKPXY)', '节点名称（如 HKPXY）');
  String get nodeUrlHint => _t('Node URL (https://...)', '节点地址（https://...）');
  String get downloadLimitLabel => _t('Download limit (KiB/s, 0 = unlimited)', '下载限速（KiB/s，0 为不限速）');
  String get uploadLimitLabel => _t('Upload limit (KiB/s, 0 = unlimited)', '上传限速（KiB/s，0 为不限速）');
  String get sanitizedDiagnostics => _t('Sanitized Diagnostics', '脱敏诊断报告');
  String get networkHealthIntegrations => _t('Network Health & Integrations', '网络健康与外部集成');
  String get securitySubBiometric => _t('Biometric lock on · Audit · Diagnostics', '已开启生物锁 · 审计日志 · 诊断');
  String get securitySubDefault => _t('Audit log · Diagnostics · Updates', '审计日志 · 诊断 · 客户端更新');
  String get outboundProxy => _t('Outbound Proxy', '出站代理');
  String get pushNotifications => _t('Push Notifications', '消息推送通知');
  String get viewSanitizedDiagnostics => _t('View sanitized diagnostics', '查看脱敏诊断报告');
  String latestGithubRelease(String tag) => _t('Latest GitHub release: $tag', 'GitHub 最新版本：$tag');
  String get couldNotReachReleases => _t('Could not reach GitHub Releases', '暂时无法连接 GitHub Releases');
  String get originalQualityShort => _t('Orig', '原画');
  String get testLabel => _t('Test', '测试');
  String get newSubscription => _t('New subscription', '新建订阅规则');
  String get editSubscription => _t('Edit subscription', '编辑订阅规则');
  String get ruleName => _t('Rule name', '规则名称');
  String get searchQuery => _t('Search query', '搜索关键词');
  String get minimumQuality => _t('Minimum quality', '最低画质');
  String get anyOption => _t('Any', '不限');
  String get deviceTokenOptional => _t('Device / API Token (optional, for OAuth/SSO)', '设备 / API 令牌（可选，适配 OAuth/反代 SSO）');
  String get confirmPairServerTitle => _t('Connect to new server?', '确认连接新服务器？');
  String get confirmAddLinkTitle => _t('Add incoming download?', '确认添加外部下载链接？');
  String get confirmAddTorrentTitle => _t('Upload incoming torrent?', '确认上传外部种子文件？');
  String get insecureHttpWarning => _t(
    'Warning: This server uses unencrypted HTTP over a non-local address. Use HTTPS before sending passwords.',
    '警告：该服务器在非局域网地址上使用明文 HTTP，发送密码前建议启用 HTTPS。',
  );
  String get unlockFirstHint => _t('Unlock app to review pending external link', '请先解锁应用再确认外部链接');
  String confirmPairServerBody(String name, String url, String lanUrl) => _t(
    'A deep link wants to switch your active server:\n\nName: $name\nURL: $url${lanUrl.isNotEmpty ? '\nLAN: $lanUrl' : ''}\n\nOnly confirm if you initiated this pairing.',
    '检测到外部配对链接，是否切换当前服务器：\n\n名称：$name\n地址：$url${lanUrl.isNotEmpty ? '\n局域网：$lanUrl' : ''}\n\n仅在你本人发起配对时点击确认。',
  );
  String confirmAddLinkBody(String preview) => _t(
    'Add this link to your active Cloud Torrent server?\n\n$preview',
    '确认将以下链接添加到当前 Cloud Torrent 服务器？\n\n$preview',
  );
  String confirmAddTorrentBody(String filename) => _t(
    'Upload "$filename" to your active Cloud Torrent server?',
    '确认将种子文件“$filename”上传到当前 Cloud Torrent 服务器？',
  );

  static final RegExp _autoPausedRe = RegExp(
    r'^Downloads auto-paused: free disk space \(([^)]+)\) dropped below (\d+) GiB safety threshold\.?$',
  );
  static final RegExp _mediaLocationRe = RegExp(
    r'^Media location "([^"]+)" is unavailable\. Downloads are retained until library import succeeds\.?$',
  );
  static final RegExp _skippedProvidersRe = RegExp(
    r'^Skipped providers without matching category support: (.+)$',
  );
  static final RegExp _providerUnavailableRe = RegExp(r'^(.+?) search is unavailable$');

  /// Translates server-originated English health/search warnings into zh-CN
  /// when running in Chinese locale (mirrors web/src/i18n.ts dynamic rules).
  String translateServerMessage(String raw) {
    if (!isZh) return raw;
    final trimmed = raw.trim();
    switch (trimmed) {
      case 'Low disk space: less than 1 GiB or 5% is available. Free space before adding large downloads.':
        return '磁盘剩余空间不足：可用空间低于 1 GiB 或 5%，添加大型下载任务前请先清理磁盘。';
      case 'The torrent engine is not running.':
        return '传输引擎未运行。';
      case 'The download directory is missing or not accessible for reading and writing.':
        return '下载目录不存在或无法读写。';
      case "Torrent state cannot be saved. Check the configuration volume's permissions and free space.":
        return '无法保存下载任务状态，请检查配置目录的读写权限与可用空间。';
      case "Server settings cannot be saved. Check the configuration volume's permissions and free space.":
        return '无法保存服务器设置，请检查配置目录的读写权限与可用空间。';
      case 'The catalog storage directory is not accessible for reading and writing.':
        return '影视目录缓存文件夹无法读写。';
      case 'Review decisions cannot be saved. Check the media library volume.':
        return '无法保存媒体库审片状态，请检查媒体库存储卷。';
      case 'Preview storage is not accessible for reading and writing.':
        return '预览截图缓存目录无法读写。';
      case 'No selected providers support these categories on this page; the selection may be exhausted':
        return '当前页没有已选搜索源支持所选分类，结果可能已全部加载。';
      case 'This profile does not have permission for administrative actions':
        return '当前成员身份没有管理员操作权限。';
      case 'Too many incorrect PIN attempts; try again later':
        return 'PIN 码错误次数过多，请稍后再试。';
      case 'Too many share link requests; try again later':
        return '分享链接请求过于频繁，请稍后再试。';
      case 'Offline pack transcoding is busy; try again shortly':
        return '离线打包转码任务繁忙，请稍后再试。';
      case 'Peer node destination is not allowed (only public hosts or configured --allow-private-fleet CIDRs are permitted)':
        return '目标节点地址不被允许（仅支持公网地址或管理员白名单内的内网网段）。';
      case 'changing the download directory is disabled by server storage policy':
        return '服务端存储安全策略已禁止通过 Web/API 修改下载目录。';
      case 'adding or changing media directory paths is disabled by server storage policy':
        return '服务端存储安全策略已禁止通过 Web/API 修改或新增媒体库路径。';
      case 'download directory cannot point to a sensitive system or home directory':
        return '下载目录不能指向系统目录或用户主目录。';
    }
    final m1 = _autoPausedRe.firstMatch(trimmed);
    if (m1 != null) {
      return '已自动暂停下载：磁盘剩余空间（${m1.group(1)}）低于 ${m1.group(2)} GiB 安全阈值。';
    }
    final m2 = _mediaLocationRe.firstMatch(trimmed);
    if (m2 != null) {
      return '媒体库位置“${m2.group(1)}”暂不可用，已下载文件会保留直至成功入库。';
    }
    final m3 = _skippedProvidersRe.firstMatch(trimmed);
    if (m3 != null) {
      return '已跳过不支持当前分类的搜索源：${m3.group(1)}';
    }
    final m4 = _providerUnavailableRe.firstMatch(trimmed);
    if (m4 != null) {
      return '${m4.group(1)} 搜索暂不可用';
    }
    return raw;
  }
}
