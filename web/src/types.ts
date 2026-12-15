export type ReleaseKind = 'movie' | 'series';
export interface AcquisitionTitleStatus {
  catalogId: string;
  kind: ReleaseKind;
  state: 'downloading' | 'library' | 'deleting' | 'other-directory';
  itemId?: string;
  infoHash?: string;
  storageState?: 'staged' | 'stored';
}
export interface Release {
  id: string;
  kind: ReleaseKind;
  name: string;
  year: number;
  region?: string;
  searchQuery: string;
  published: string;
  released?: string;
  episodeName?: string;
  season?: number;
  episode?: number;
  rating?: number;
  runtime?: number;
  genres?: string[];
  sources?: string[];
  director?: string[];
  stars?: string[];
  summary?: string;
  poster?: string;
  sourceUrl?: string;
  originalName?: string;
  originalCredits?: string[];
  localizedSummary?: boolean;
  localizedEpisodeSummary?: boolean;
}
export interface TorrentFile {
  Path: string;
  Size: number;
  Percent?: number;
  Started?: boolean;
  Selected?: boolean;
  Ready?: boolean;
}
export interface Torrent {
  InfoHash: string;
  Protocol?: 'bittorrent' | 'ed2k' | 'http';
  Name?: string;
  Loaded?: boolean;
  Downloaded?: number;
  Size?: number;
  Started?: boolean;
  Percent?: number;
  DownloadRate?: number;
  UploadRate?: number;
  Uploaded?: number;
  ActivePeers?: number;
  TotalPeers?: number;
  Active?: boolean;
  Queued?: boolean;
  QueueOrder?: number;
  SelectedSize?: number;
  SelectedDownloaded?: number;
  Status?: string;
  PausedReason?: string;
  StallCount?: number;
  Error?: string;
  ArchiveState?: 'pending' | 'error';
  ArchiveError?: string;
  Review?: boolean;
  Ready?: boolean;
  SelectedReady?: boolean;
  ETASeconds?: number;
  RootPath?: string;
  Files?: TorrentFile[];
  FileCount?: number;
}
export interface LibrarySummary {
  completed: number;
  incomplete: number;
}
export interface LibraryFile {
  Review?: { ID: string; State: string };
  Name: string;
  Path?: string;
  path?: string;
  Directory?: boolean;
  Size?: number;
  Ready?: boolean;
  Incomplete?: boolean;
  Modified?: string;
}
export interface Configuration {
  DownloadDirectory?: string;
  MediaDirectories?: { Name: string; Path: string }[] | null;
  AutoImportCompleted?: boolean;
  AutoFetchSubtitles?: boolean;
  AutoReplaceStalled?: boolean;
  DiskLowWarningGiB?: number;
  DiskAutoPauseGiB?: number;
  DefaultMediaDirectory?: string;
  DownloadRateLimit?: number;
  UploadRateLimit?: number;
  AutoStart?: boolean;
  EnableUpload?: boolean;
  EnableSeeding?: boolean;
  DisableEncryption?: boolean;
  IncomingPort?: number;
  MaxActiveDownloads?: number;
  CompletedRetentionHours?: number;
}
export interface P2PStats {
  btPort?: number;
  btDhtNodesLive?: number;
  btDhtNodesCached?: number;
  ed2kTcpPort?: number;
  ed2kHighId?: boolean;
  ed2kServersTotal?: number;
  ed2kServersHealthy?: number;
  kadUdpPort?: number;
  kadContacts?: number;
  kadVerified?: number;
  kadExternalIp?: string;
  kadFirewalled?: boolean;
  kadLookups?: number;
  kadSourcesFound?: number;
}
export interface RateLimitRuntime {
  scheduled?: boolean;
  active?: boolean;
  window?: string;
  downloadRateLimit?: number;
  uploadRateLimit?: number;
}
export interface NetworkStatusResponse {
  p2p?: P2PStats;
  rateLimit?: RateLimitRuntime;
  trackersHealthy?: number;
  trackersTotal?: number;
  providersHealthy?: number;
  providersTotal?: number;
  generatedAt?: string;
}
export interface AppState {
  Storage?: { ConfigDirectory?: string };
  Torrents: Record<string, Torrent>;
  Config: Configuration;
  Stats: {
    Title?: string; Version?: string; Runtime?: string; Uptime?: string;
    System?: { set?: boolean; cpu?: number; diskFree?: number; diskUsed?: number; diskTotal?: number; memoryUsed?: number; memoryTotal?: number; goMemory?: number; goRoutines?: number };
  };
  Media: { Available?: boolean; ReviewRevision?: number };
  Health?: { Warnings?: string[]; Status?: string; DiskFree?: number };
  P2P?: P2PStats;
  RateLimit?: RateLimitRuntime;
}
export interface MediaItem {
  libraryCategory?: 'movie' | 'series' | 'music';
  libraryTitle?: string;
  organization?: MediaOrganization;
  mediaType?: 'audio' | 'video';
  storageState?: 'staged' | 'importing' | 'stored' | 'error';
  storageError?: string;
  importGroupCount?: number;
  importBlocked?: boolean;
  groupId?: string;
  groupName?: string;
  groupMemberName?: string;
  groupFolder?: boolean;
  locationId?: string;
  location?: string;
  previewThumbnail?: string;
  origin?: string;
  id: string;
  fileName: string;
  size?: number;
  contentState: string;
  previewState: string;
  previewCount?: number;
  hasChineseSub?: boolean;
  deleteState: string;
  catalog?: Release;
}
export interface MediaOrganization {
  category: 'movie' | 'series' | 'music';
  title: string;
  year?: number;
  season?: number;
  episode?: number;
  episodeTitle?: string;
  resolution?: string;
  source?: string;
  codec?: string;
  audio?: string;
  artist?: string;
  album?: string;
  track?: number;
  disc?: number;
}
export interface MediaImportPlan {
  naming: MediaOrganization;
  scope: 'file' | 'parent' | 'folder';
  destination: string;
  files: { id: string; source: string; target: string; category: string }[];
  subtitles?: MediaImportPlan['files'];
  skipped?: { source: string; reason: string }[];
  token: string;
}
export interface MediaLocation { id: string; name: string }
export interface MediaChapter {
  start: number;
  end: number;
  title?: string;
  kind?: 'intro' | 'recap' | 'credits' | string;
}
export interface MediaStream {
  index: number;
  type: string;
  codec?: string;
  language?: string;
  title?: string;
  width?: number;
  height?: number;
  frameRate?: number;
  pixelFormat?: string;
  hdr?: string;
  doviProfile?: number;
  bitRate?: number;
  channels?: number;
  channelLayout?: string;
  default?: boolean;
  forced?: boolean;
  browserCaptions?: boolean;
}
export interface SidecarSubtitle {
  id: string;
  label: string;
  language?: string;
  format?: string;
}
export interface MediaInfo {
  duration?: number;
  format?: string;
  streams?: MediaStream[];
  sidecars?: SidecarSubtitle[];
  chapters?: MediaChapter[];
}
export interface OnlineSubtitleResult {
  id: string;
  name: string;
  language: string;
  langCode: string;
  format: string;
  downloads?: number;
  rating?: number;
  hashMatched?: boolean;
  provider?: string;
}
export interface WatchlistItem {
  id: string;
  catalogId: string;
  kind: ReleaseKind;
  imdbId?: string;
  name: string;
  year?: number;
  poster?: string;
  minQuality?: string;
  preferChineseSub?: boolean;
  excludeCam?: boolean;
  autoDownload?: boolean;
  startSeason?: number;
  startEpisode?: number;
  lastSeason?: number;
  lastEpisode?: number;
  bestQualityGrab?: string;
  bestHasChsGrab?: boolean;
  grabbedEpisodes?: string[];
  lastGrabbedName?: string;
  lastGrabbedAt?: string;
  acquiredQuality?: string;
  acquiredHasZhSub?: boolean;
  status?: string;
  createdAt?: string;
  updatedAt?: string;
}
export interface WatchHistoryItem {
  key: string;
  path?: string;
  itemId?: string;
  title: string;
  seriesTitle?: string;
  season?: number;
  episode?: number;
  position: number;
  duration?: number;
  completed?: boolean;
  favorite?: boolean;
  dismissedContinue?: boolean;
  audioTrack?: number;
  subtitleKey?: string;
  updatedAt: number;
}
export interface KeyCredentialStatus {
  configured: boolean;
  source: 'saved' | 'env' | 'none' | string;
  preview?: string;
}
export interface BuiltinIndexerStatus {
  id: string;
  name: string;
  domains?: string[];
  defaultMirrors?: string[];
  mirrorHost?: string;
  preferredHost?: string;
  enabled: boolean;
  weightBoost: number;
  effectiveScore: number;
  status: string;
  latencyMs?: number;
}
export interface CustomIndexer {
  id: string;
  name: string;
  kind: 'rss' | 'torznab' | 'html';
  url: string;
  hasApiKey: boolean;
  apiKeyPreview?: string;
  hasCookie: boolean;
  cookiePreview?: string;
  categories?: number[];
  enabled: boolean;
  status?: string;
  latencyMs?: number;
}
export interface RateScheduleSettings {
  enabled: boolean;
  startTime: string;
  endTime: string;
  daysOfWeek?: number[];
  downloadRateLimit: number;
  uploadRateLimit: number;
}
export interface NotificationStatus {
  enabled: boolean;
  webhookUrl: KeyCredentialStatus;
  webhookSecret: KeyCredentialStatus;
  telegramBotToken: KeyCredentialStatus;
  telegramChatId: string;
  barkUrl: KeyCredentialStatus;
  feishuWebhookUrl: KeyCredentialStatus;
  wecomWebhookUrl: KeyCredentialStatus;
  onDownloadDone: boolean;
  onImportDone: boolean;
  onWatchlistMatch: boolean;
  onLowDisk: boolean;
  lowDiskThresholdGb: number;
}
export interface SubscriptionRule {
  id: string;
  name: string;
  kind: 'rss' | 'search';
  feedUrl?: string;
  url?: string;
  query?: string;
  protocol?: 'all' | 'bt' | 'p2p' | string;
  includeKeywords?: string | string[];
  excludeKeywords?: string | string[];
  minQuality?: string;
  preferChineseSub?: boolean;
  minSizeMb?: number;
  maxSizeMb?: number;
  intervalMinutes: number;
  enabled: boolean;
  autoDownload?: boolean;
  lastRunAt?: string;
  lastCheckedAt?: string;
  lastMatchedAt?: string;
  lastMatchTitle?: string;
  lastMatchedName?: string;
  lastMatchCount?: number;
  lastError?: string;
  matchCount?: number;
}
export interface IntegrationsState {
  tmdb: KeyCredentialStatus;
  omdb: KeyCredentialStatus;
  openSubtitles: KeyCredentialStatus;
  openSubtitlesUserAgent: string;
  assrt?: KeyCredentialStatus;
  outboundProxy?: KeyCredentialStatus;
  preferHardwareAccel: boolean;
  preferDirectStream: boolean;
  autoImportCatalog: boolean;
  autoImportAllMedia?: boolean;
  autoFetchChineseSubs: boolean;
  hardwareEncoder?: string;
  rateSchedule?: RateScheduleSettings;
  rateLimitRuntime?: RateLimitRuntime;
  notifications?: NotificationStatus;
  builtinIndexers: BuiltinIndexerStatus[];
  customIndexers: CustomIndexer[];
}
export interface MediaJob {
  id: string;
  status: string;
  url?: string;
  startOffset?: number;
  error?: string;
  videoCodec?: string;
  audioCodec?: string;
  resolution?: string;
  directVideo?: boolean;
  hwAccel?: string;
  audioTracks?: number[];
}
export type ActionData = Record<string, string | number | boolean | undefined>;
