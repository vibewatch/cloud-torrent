import { AdaptiveSkipButton, VideoJS10Player, type ProgressControlBridge } from './videojs.js';
import { t, language } from './i18n.js';
import { assToVtt, computeAutoSubtitleLayout, computeSubtitleFontPx, decodeSubtitleBuffer, extension, fileKind, fileURL, isTopAlignedCue, mediaLanguageName, mediaStreamLabel, parseWebVttCues, type AutoSubtitleLayout, type ParsedVttCue, request, seekStep, srtToVtt, streamURL, subtitleFontProfile, subtitleLanguagePriority, subtitleTrackSortWeight, timeLabel, videoResolutionLabel } from './utils.js';
import { element } from './dom.js';
import { requiredElement } from './render.js';
import { positionPopover } from './ui-controls.js';
import { trackPlayback } from './telemetry.js';
import { checkAudioCodecSupport, getBrowserMediaCapabilities, probeBrowserMediaCapabilities, subscribeBrowserMediaCapabilities } from './codec-capabilities.js';
import { AmbilightRenderer, inspectHardwareVideoFrame, type DecodedFrameMetadata, type VideoProjectionMode, VideoGpuRenderer } from './gpu-renderer.js';
import { PgsOverlayRenderer, parsePgsSup, type PgsCue } from './pgs-renderer.js';
import type { AppState, MediaChapter, MediaInfo, MediaJob, MediaStream, OnlineSubtitleResult, SidecarSubtitle } from './types.js';

type StudioTab = 'stream' | 'audio' | 'subtitles' | 'chapters';
type AspectMode = 'contain' | 'cover' | '16:9' | '21:9' | '4:3';
type PicturePreset = 'standard' | 'warm' | 'vivid' | 'night';
type AudioPreset = 'standard' | 'dialogue' | 'night' | 'bass';
type AudioChannelMode = 'stereo' | 'mono' | 'left' | 'right';
type EndMode = 'next' | 'loop' | 'pause';
type SleepChoice = '0' | '15' | '30' | '60' | 'end';
interface SubtitleStyle {
  size: 'small' | 'normal' | 'large' | 'xlarge';
  lift: 'auto' | number;
  bg: 'dim' | 'outline' | 'solid' | 'yellow';
}
type ParsedCue = ParsedVttCue;
interface PlayerBookmark {
  time: number;
  label: string;
}
interface WebAudioGraph {
  ctx: AudioContext;
  downmix: GainNode;
  splitter: ChannelSplitterNode;
  connectedEl: HTMLMediaElement | null;
  connectedSource: MediaElementAudioSourceNode | null;
  gainLL: GainNode;
  gainLR: GainNode;
  gainRL: GainNode;
  gainRR: GainNode;
  delay: DelayNode;
  hp: BiquadFilterNode;
  low: BiquadFilterNode;
  mid: BiquadFilterNode;
  high: BiquadFilterNode;
  eq: [BiquadFilterNode, BiquadFilterNode, BiquadFilterNode, BiquadFilterNode, BiquadFilterNode];
  spatialDry: GainNode;
  spatialWet: GainNode;
  comp: DynamicsCompressorNode;
  boost: GainNode;
  analyser: AnalyserNode;
  meterBuf: Uint8Array<ArrayBuffer>;
}

interface PlayerElements {
  dialog: HTMLElement;
  tools: HTMLElement;
  close: HTMLButtonElement;
  prev: HTMLButtonElement;
  next: HTMLButtonElement;
  'quick-screenshot': HTMLButtonElement;
  'quick-skip-intro': HTMLButtonElement;
  'quick-airplay': HTMLButtonElement;
  'quick-pip': HTMLButtonElement;
  compatible: HTMLButtonElement;
  audio: HTMLSelectElement;
  subtitle: HTMLSelectElement;
  'caption-upload': HTMLInputElement;
  status: HTMLElement;
  'audio-option': HTMLElement;
  'subtitle-option': HTMLElement;
  'caption-upload-option': HTMLElement;
  tracks: HTMLElement;
  title: HTMLElement;
  badges: HTMLElement;
  download: HTMLAnchorElement;
  ambilight: HTMLCanvasElement;
  'bitmap-captions': HTMLCanvasElement;
  'secondary-captions': HTMLElement;
  'action-feedback': HTMLElement;
  hud: HTMLElement;
  'nerd-stats': HTMLElement;
  'nerd-stats-body': HTMLElement;
  'nerd-stats-close': HTMLButtonElement;
  'stats-toggle': HTMLButtonElement;
  'skip-chapter': HTMLButtonElement;
  'up-next': HTMLElement;
  'up-next-kicker': HTMLElement;
  'up-next-title': HTMLElement;
  'up-next-fill': HTMLElement;
  'up-next-play': HTMLButtonElement;
  'up-next-dismiss': HTMLButtonElement;
  studio: HTMLElement;
  'studio-toggle': HTMLButtonElement;
  'studio-close': HTMLButtonElement;
  'studio-tab-stream': HTMLButtonElement;
  'studio-tab-audio': HTMLButtonElement;
  'studio-tab-subtitles': HTMLButtonElement;
  'studio-tab-chapters': HTMLButtonElement;
  'studio-panel-stream': HTMLElement;
  'studio-panel-audio': HTMLElement;
  'studio-panel-subtitles': HTMLElement;
  'studio-panel-chapters': HTMLElement;
  'quality-group': HTMLElement;
  'aspect-group': HTMLElement;
  'projection-group': HTMLElement;
  'vr-reset': HTMLButtonElement;
  rotate: HTMLButtonElement;
  mirror: HTMLButtonElement;
  'picture-group': HTMLElement;
  'ambilight-toggle': HTMLButtonElement;
  sharpen: HTMLButtonElement;
  deband: HTMLButtonElement;
  'hdr-tonemap': HTMLButtonElement;
  'super-res': HTMLButtonElement;
  'fine-picture-reset': HTMLButtonElement;
  brightness: HTMLInputElement;
  'brightness-value': HTMLElement;
  contrast: HTMLInputElement;
  'contrast-value': HTMLElement;
  saturation: HTMLInputElement;
  'saturation-value': HTMLElement;
  'end-mode-group': HTMLElement;
  'sleep-group': HTMLElement;
  'sleep-status': HTMLElement;
  'picture-in-picture': HTMLButtonElement;
  screenshot: HTMLButtonElement;
  'ab-loop': HTMLButtonElement;
  'external-links': HTMLElement;
  'audio-meter-fill': HTMLElement;
  'audio-boost-group': HTMLElement;
  'audio-preset-group': HTMLElement;
  'spatial-audio': HTMLButtonElement;
  'eq-reset': HTMLButtonElement;
  'eq-sliders': HTMLElement;
  'audio-channel-group': HTMLElement;
  'audio-delay-value': HTMLElement;
  'audio-delay-reset': HTMLButtonElement;
  'secondary-subtitle': HTMLSelectElement;
  'sub-offset-value': HTMLElement;
  'sub-offset-reset': HTMLButtonElement;
  'sub-size-group': HTMLElement;
  'sub-lift-group': HTMLElement;
  'sub-bg-group': HTMLElement;
  'cue-browser': HTMLElement;
  'cue-search': HTMLInputElement;
  'cue-list': HTMLElement;
  'bookmark-add': HTMLButtonElement;
  'bookmark-clear': HTMLButtonElement;
  'bookmarks-list': HTMLElement;
  'chapters-list': HTMLElement;
  shortcuts: HTMLElement;
  'shortcuts-toggle': HTMLButtonElement;
  'shortcuts-close': HTMLButtonElement;
  'online-subtitles': HTMLElement;
  'online-subtitles-toggle': HTMLButtonElement;
  'online-subtitles-close': HTMLButtonElement;
  'online-subtitles-form': HTMLFormElement;
  'online-subtitles-query': HTMLInputElement;
  'online-subtitles-submit': HTMLButtonElement;
  'online-subtitles-status': HTMLElement;
  'online-subtitles-results': HTMLElement;
  'seek-help': HTMLElement;
  'skip-help': HTMLElement;
}
const $ = <K extends keyof PlayerElements>(id: K): PlayerElements[K] => requiredElement<PlayerElements[K]>(`player-${id}`);
const missingTools = (): string => t('Install ffmpeg and ffprobe on the server for compatible playback, or download the original to open in VLC.');
const SUBTITLE_STYLE_KEY = 'cloud-torrent:subtitle-style';
const PLAYER_PREFS_KEY = 'cloud-torrent:player-prefs:v1';
const BOOKMARKS_STORAGE_KEY = 'cloud-torrent:bookmarks:v1';
const TRACK_PREF_PREFIX = 'cloud-torrent:track-pref:';
const ASPECT_MODES: AspectMode[] = ['contain', 'cover', '16:9', '21:9', '4:3'];
const AUDIO_PRESETS: AudioPreset[] = ['standard', 'dialogue', 'night', 'bass'];
type CaptionElement = HTMLTrackElement & { track: TextTrack };
interface Caption { value: string; label: string; url: string; element: CaptionElement | null }
export interface PlaybackItem {
  itemId?: string;
  title: string;
  contentURL: string;
  fileName?: string;
  mediaType?: 'audio' | 'video';
  streamMode?: boolean;
  resumePosition?: number;
  subtitleKey?: string;
  audioTrack?: number;
  playlistTitles?: Record<string, string>;
  onNavigate?: (itemId: string, autoplay: boolean) => void;
}
interface Preparation {
  path?: string;
  itemId?: string;
  mode: 'auto' | 'transcode';
  audio?: number;
  multiAudio?: boolean;
  start?: number;
  allowHevc?: boolean;
  allowHevc10?: boolean;
  allowDolbyVision?: boolean;
  allowAv1?: boolean;
  maxHeight?: number;
  stream?: boolean;
}
const nativeMediaTypes: Record<string, string> = {
  mp4: 'video/mp4', m4v: 'video/mp4', webm: 'video/webm', ogv: 'video/ogg',
  mov: 'video/quicktime', mkv: 'video/x-matroska',
  mp3: 'audio/mpeg', mp2: 'audio/mpeg', m4a: 'audio/mp4', m4b: 'audio/mp4', aac: 'audio/aac',
  ogg: 'audio/ogg', oga: 'audio/ogg', opus: 'audio/ogg', wav: 'audio/wav', flac: 'audio/flac',
  weba: 'audio/webm', mka: 'audio/x-matroska', aiff: 'audio/aiff', aif: 'audio/aiff',
};

function errorMessage(error: unknown): string { return error instanceof Error ? error.message : String(error); }
function errorStatus(error: unknown): unknown { return typeof error === 'object' && error !== null && 'status' in error ? error.status : undefined; }

export class Player {
  readonly getState: () => AppState;
  readonly onVisibilityChange: (visible: boolean) => void;
  readonly video: HTMLVideoElement;
  readonly playbackRates = [0.5, 0.75, 1, 1.25, 1.5, 2];
  readonly media: VideoJS10Player;
  readonly panel: HTMLElement;
  readonly heading: HTMLElement;
  readonly progress: ProgressControlBridge;
  readonly skipButtons: AdaptiveSkipButton[];
  readonly menuObserver: MutationObserver;
  readonly menuResizeObserver: ResizeObserver;
  readonly gpu: VideoGpuRenderer;
  readonly ambilight: AmbilightRenderer;
  readonly pgs: PgsOverlayRenderer;
  generation = 0;
  captionURLs: string[] = [];
  captionTracks: Caption[] = [];
  captionTexts = new Map<string, string>();
  pgsCueCache = new Map<string, PgsCue[]>();
  localPgsLabels = new Map<string, string>();
  partialSubtitles = new Map<string, { start: number; end: number }>();
  subtitleUpgradeTimer: ReturnType<typeof setTimeout> | undefined;
  subtitleUpgradeController: AbortController | undefined;
  subtitleWindowControllers = new Map<string, AbortController>();
  subtitleWindowLoading = new Set<string>();
  captionGeneration = 0;
  captionController: AbortController | undefined;
  secondaryCaptionController: AbortController | undefined;
  captionLoading = '';
  secondaryCaptionLoading = '';
  captionError = '';
  nextLocalCaption = 0;
  subtitleStreams: MediaStream[] = [];
  sidecarSubtitles: SidecarSubtitle[] = [];
  selectedSubtitle = '';
  secondarySubtitle = '';
  lastNonEmptySubtitle = '';
  subtitleOffset = 0;
  primaryCues: ParsedCue[] = [];
  secondaryCues: ParsedCue[] = [];
  lastHighlightedCueIdx = -1;
  cueBaseTimes = new WeakMap<TextTrackCue, { start: number; end: number }>();
  subtitleStyle: SubtitleStyle = { size: 'normal', lift: 'auto', bg: 'outline' };
  subtitleLayout: AutoSubtitleLayout | null = null;
  videoStream: MediaStream | undefined;
  audioStreams: MediaStream[] = [];
  chapters: MediaChapter[] = [];
  chapterTicksEl: HTMLElement;
  loopBarEl: HTMLElement;
  studioTab: StudioTab = 'stream';
  maxHeight = 0;
  aspectMode: AspectMode = 'contain';
  projectionMode: VideoProjectionMode = 'flat';
  vrYaw = 0;
  vrPitch = 0;
  vrFov = 90;
  ambilightEnabled = false;
  picturePreset: PicturePreset = 'standard';
  sharpenEnabled = false;
  debandEnabled = false;
  hdrTonemapEnabled = false;
  hdrTonemapManual = false;
  superResEnabled = false;
  decodedFrame: DecodedFrameMetadata | null = null;
  diagnosticReported = false;
  playbackOpenStartedAt = 0;
  containerAutoRemuxed = false;
  healthCheckAnchorTime: number | null = null;
  brightness = 100;
  contrast = 100;
  saturation = 100;
  rotation = 0;
  mirrored = false;
  zoomLevel = 1;
  endMode: EndMode = 'next';
  sleepChoice: SleepChoice = '0';
  sleepDeadline = 0;
  sleepTimer: ReturnType<typeof setInterval> | undefined;
  audioGraph: WebAudioGraph | null = null;
  mediaElementSources = new WeakMap<HTMLMediaElement, MediaElementAudioSourceNode>();
  audioBoost = 100;
  audioPreset: AudioPreset = 'standard';
  spatialEnabled = false;
  eqGains: [number, number, number, number, number] = [0, 0, 0, 0, 0];
  audioChannel: AudioChannelMode = 'stereo';
  audioDelay = 0;
  audioMeterTimer: ReturnType<typeof setInterval> | undefined;
  transcodeEscalated = false;
  holdTimer: ReturnType<typeof setTimeout> | undefined;
  holdSpeedActive = false;
  holdPrevRate = 1;
  suppressRateHUDCount = 0;
  suppressNextVideoClick = false;
  lastTouchTapTime = 0;
  lastTouchTapSide: -1 | 0 | 1 = 0;
  loopA: number | null = null;
  loopB: number | null = null;
  hudTimer: ReturnType<typeof setTimeout> | undefined;
  feedbackTimer: ReturnType<typeof setTimeout> | undefined;
  telemetryTimer: ReturnType<typeof setInterval> | undefined;
  nerdStatsTimer: ReturnType<typeof setInterval> | undefined;
  fullscreenIdleTimer: ReturnType<typeof setTimeout> | undefined;
  nerdStatsOpen = false;
  onlineSubtitlesController: AbortController | undefined;
  onlineSubtitleDownloadController: AbortController | undefined;
  onlineSubtitleResults: OnlineSubtitleResult[] = [];
  onlineSubtitlesSearched = false;
  onlineSubtitleLoading = '';
  onlineSubtitleSaving = '';
  onlineSubtitleSaved = new Set<string>();
  initialSubtitleKey = '';
  initialAudioTrack = '';
  transientConversionStatus = false;
  pendingReleases = new Set<string>();
  releasing = new Map<string, Promise<boolean>>();
  path: string | null = null;
  playlist: string[] = [];
  playlistTitles: Record<string, string> = {};
  itemId: string | null = null;
  itemNavigator: ((itemId: string, autoplay: boolean) => void) | null = null;
  opener: HTMLElement | null = null;
  rawSourceURL = '';
  sourceType: string | undefined;
  probedFormat = '';
  activeNativeAudioParam = '';
  streamMode = false;
  upNextDismissed = false;
  preparing = false;
  compatible = false;
  hlsStartOffset = 0;
  autoplayRequested = false;
  pendingResume = 0;
  lastSaved = 0;
  lastServerSaved = 0;
  storageWarned = false;
  seekWarned = false;
  menuFrame = 0;
  job: MediaJob | null = null;
  jobTimer: ReturnType<typeof setTimeout> | undefined;
  jobPollFailures = 0;
  nativeAudioSwitchTimer: ReturnType<typeof setTimeout> | undefined;
  probeController: AbortController | undefined;
  preparation: Promise<void> | undefined;
  sourceDuration: number | undefined;

  constructor(getState: () => AppState, onVisibilityChange: (visible: boolean) => void = () => {}) {
    this.getState = getState;
    this.onVisibilityChange = onVisibilityChange;
    this.media = new VideoJS10Player(requiredElement('video-host'), {
      language: language(),
      playbackRates: this.playbackRates,
      onTextTrackDisplayUpdate: () => this.tagActiveCuePositions(),
      onStageClick: () => !this.suppressNextVideoClick,
      onStageToggle: playing => this.triggerActionFeedback(playing ? 'play' : 'pause'),
    });
    this.video = this.media.videoEl;
    this.media.onAudioTracksChange(() => {
      if (this.path) this.trySwitchClientAudioTrack(false);
    });
    const root = this.media.el();
    root.tabIndex = 0;
    root.setAttribute('aria-describedby', 'player-keyboard-help');
    root.setAttribute('aria-keyshortcuts', 'Space k j l ArrowLeft ArrowRight ArrowUp ArrowDown Comma Period Shift+Comma Shift+Period BracketLeft BracketRight c a p s v r b Home End 0 1 2 3 4 5 6 7 8 9 m f Shift+/ Escape');
    this.panel = $('dialog');
    const heading = this.panel.querySelector<HTMLElement>('.player-heading');
    if (!heading) throw new Error('Required player heading not found.');
    this.heading = heading;
    this.gpu = new VideoGpuRenderer(root, () => this.techVideo, () => {
      this.renderBadges();
    });
    this.ambilight = new AmbilightRenderer($('ambilight'), () => this.techVideo);
    this.pgs = new PgsOverlayRenderer($('bitmap-captions'));
    subscribeBrowserMediaCapabilities(() => {
      this.gpu.refreshDisplayColorSpace();
      if (this.path && !this.panel.hidden) {
        this.syncAutoHdrToneMap();
        this.renderBadges();
      }
    });
    void probeBrowserMediaCapabilities();
    root.prepend($('ambilight'));
    root.append($('bitmap-captions'), $('secondary-captions'), $('action-feedback'), $('hud'), $('nerd-stats'), $('skip-chapter'), $('up-next'), $('studio'), $('online-subtitles'), $('shortcuts'));
    this.loadSubtitleStyle();
    this.applySubtitleStyle();
    this.loadPlayerPrefs();
    $('stats-toggle').addEventListener('click', () => this.toggleNerdStats());
    $('nerd-stats-close').addEventListener('click', () => this.toggleNerdStats(false));
    this.media.controlBarEl.querySelector('.vjs-volume-panel')?.addEventListener('wheel', event => {
      const we = event as WheelEvent;
      we.preventDefault();
      const step = we.deltaY < 0 ? 0.05 : -0.05;
      const next = Math.max(0, Math.min(1, (this.media.volume() ?? 1) + step));
      if (next > 0 && this.media.muted()) this.media.muted(false);
      this.media.volume(next);
      this.flashHUD(t`Volume ${Math.round(next * 100)}%`);
    }, { passive: false });
    this.media.on('volumechange', () => this.savePlayerPrefs());
    $('quick-screenshot').addEventListener('click', () => this.captureScreenshot());
    $('quick-skip-intro').addEventListener('click', () => this.skipIntro());
    $('quick-airplay').addEventListener('click', () => this.showAirPlayPicker());
    $('quick-pip').addEventListener('click', () => { void this.togglePiP(); });
    $('shortcuts-toggle').addEventListener('click', () => this.showShortcuts(Boolean($('shortcuts').hidden)));
    $('shortcuts-close').addEventListener('click', () => this.showShortcuts(false));
    $('studio-toggle').addEventListener('click', () => this.showStudio(Boolean($('studio').hidden)));
    $('studio-close').addEventListener('click', () => this.showStudio(false));
    $('badges').addEventListener('click', () => this.showStudio(true, 'stream'));
    for (const tab of ['stream', 'audio', 'subtitles', 'chapters'] as const) {
      $(`studio-tab-${tab}`).addEventListener('click', () => this.selectStudioTab(tab));
    }
    $('quality-group').addEventListener('click', event => {
      const btn = (event.target as HTMLElement).closest<HTMLButtonElement>('[data-quality]');
      if (btn) void this.setQuality(Number(btn.dataset.quality) || 0);
    });
    $('aspect-group').addEventListener('click', event => {
      const btn = (event.target as HTMLElement).closest<HTMLButtonElement>('[data-aspect]');
      if (btn?.dataset.aspect) this.setAspect(btn.dataset.aspect as AspectMode, true);
    });
    $('projection-group').addEventListener('click', event => {
      const btn = (event.target as HTMLElement).closest<HTMLButtonElement>('[data-projection]');
      if (btn?.dataset.projection) this.setProjection(btn.dataset.projection as VideoProjectionMode, true);
    });
    $('vr-reset').addEventListener('click', () => this.resetVrView(true));
    $('rotate').addEventListener('click', () => this.cycleRotation(true));
    $('mirror').addEventListener('click', () => this.toggleMirror(true));
    $('picture-group').addEventListener('click', event => {
      const btn = (event.target as HTMLElement).closest<HTMLButtonElement>('[data-picture]');
      if (btn?.dataset.picture) this.setPicturePreset(btn.dataset.picture as PicturePreset, true);
    });
    $('ambilight-toggle').addEventListener('click', () => this.toggleAmbilight(true));
    $('sharpen').addEventListener('click', () => this.toggleSharpen(true));
    $('deband').addEventListener('click', () => this.toggleDeband(true));
    $('hdr-tonemap').addEventListener('click', () => this.toggleHdrTonemap(true));
    $('super-res').addEventListener('click', () => this.toggleSuperRes(true));
    $('fine-picture-reset').addEventListener('click', () => this.resetFinePicture(true));
    for (const key of ['brightness', 'contrast', 'saturation'] as const) {
      $(key).addEventListener('input', () => {
        this[key] = Number($(key).value) || 100;
        $(`${key}-value`).textContent = `${this[key]}%`;
        this.applyVideoVisuals();
      });
    }
    $('end-mode-group').addEventListener('click', event => {
      const btn = (event.target as HTMLElement).closest<HTMLButtonElement>('[data-end-mode]');
      if (btn?.dataset.endMode) this.setEndMode(btn.dataset.endMode as EndMode, true);
    });
    $('sleep-group').addEventListener('click', event => {
      const btn = (event.target as HTMLElement).closest<HTMLButtonElement>('[data-sleep]');
      if (btn?.dataset.sleep) this.setSleepTimer(btn.dataset.sleep as SleepChoice, true);
    });
    $('picture-in-picture').addEventListener('click', () => { void this.togglePiP(); });
    $('screenshot').addEventListener('click', () => this.captureScreenshot());
    $('ab-loop').addEventListener('click', () => this.cycleABLoop());
    $('audio-boost-group').addEventListener('click', event => {
      const btn = (event.target as HTMLElement).closest<HTMLButtonElement>('[data-audio-boost]');
      if (btn?.dataset.audioBoost) this.setAudioBoost(Number(btn.dataset.audioBoost) || 100, true);
    });
    $('audio-preset-group').addEventListener('click', event => {
      const btn = (event.target as HTMLElement).closest<HTMLButtonElement>('[data-audio-preset]');
      if (btn?.dataset.audioPreset) this.setAudioPreset(btn.dataset.audioPreset as AudioPreset, true);
    });
    $('spatial-audio').addEventListener('click', () => this.toggleSpatialAudio(true));
    $('eq-reset').addEventListener('click', () => this.resetEqualizer(true));
    $('eq-sliders').addEventListener('input', event => {
      const input = (event.target as HTMLElement).closest<HTMLInputElement>('[data-eq-band]');
      if (!input) return;
      const band = Number(input.dataset.eqBand);
      if (band >= 0 && band < 5) this.setEqBand(band as 0 | 1 | 2 | 3 | 4, Number(input.value) || 0);
    });
    $('audio-channel-group').addEventListener('click', event => {
      const btn = (event.target as HTMLElement).closest<HTMLButtonElement>('[data-audio-channel]');
      if (btn?.dataset.audioChannel) this.setAudioChannel(btn.dataset.audioChannel as AudioChannelMode, true);
    });
    $('audio-delay-reset').addEventListener('click', () => this.setAudioDelay(0, true));
    $('secondary-subtitle').addEventListener('change', () => {
      void this.selectSecondarySubtitle($('secondary-subtitle').value);
    });
    $('cue-search').addEventListener('input', () => this.renderCueBrowser());
    $('bookmark-add').addEventListener('click', () => this.addBookmark(true));
    $('bookmark-clear').addEventListener('click', () => this.clearBookmarks(true));
    $('studio').addEventListener('click', event => {
      const target = event.target as HTMLElement;
      const zoomBtn = target.closest<HTMLButtonElement>('[data-zoom]');
      if (zoomBtn?.dataset.zoom) {
        this.setZoom(Number(zoomBtn.dataset.zoom) || 1, true);
        return;
      }
      const audioShift = target.closest<HTMLButtonElement>('[data-audio-delay]');
      if (audioShift) {
        this.setAudioDelay(this.audioDelay + (Number(audioShift.dataset.audioDelay) || 0), true);
        return;
      }
      const shift = target.closest<HTMLButtonElement>('[data-sub-offset]');
      if (shift) { this.adjustSubtitleOffset(Number(shift.dataset.subOffset) || 0); return; }
      const sizeBtn = target.closest<HTMLButtonElement>('[data-sub-size]');
      if (sizeBtn?.dataset.subSize) {
        this.subtitleStyle.size = sizeBtn.dataset.subSize as SubtitleStyle['size'];
        this.saveAndApplySubtitleStyle(); return;
      }
      const liftBtn = target.closest<HTMLButtonElement>('[data-sub-lift]');
      if (liftBtn?.dataset.subLift != null) {
        this.subtitleStyle.lift = liftBtn.dataset.subLift === 'auto' ? 'auto' : (Number(liftBtn.dataset.subLift) || 0);
        this.saveAndApplySubtitleStyle(); return;
      }
      const bgBtn = target.closest<HTMLButtonElement>('[data-sub-bg]');
      if (bgBtn?.dataset.subBg) {
        this.subtitleStyle.bg = bgBtn.dataset.subBg as SubtitleStyle['bg'];
        this.saveAndApplySubtitleStyle();
      }
    });
    $('sub-offset-reset').addEventListener('click', () => this.resetSubtitleOffset(true));
    $('studio').addEventListener('keydown', event => {
      if (event.key === 'Escape' && !event.defaultPrevented) {
        event.preventDefault();
        event.stopPropagation();
        this.showStudio(false);
      }
    });
    $('skip-chapter').addEventListener('click', () => {
      const target = Number($('skip-chapter').dataset.skipTo);
      if (Number.isFinite(target) && target > 0) {
        void this.safely(() => {
          this.seek(target);
          this.flashHUD(t('Skipped chapter'));
        });
      }
    });
    $('up-next-play').addEventListener('click', () => this.navigate(1, true));
    $('up-next-dismiss').addEventListener('click', () => {
      this.upNextDismissed = true;
      $('up-next').hidden = true;
    });
    $('online-subtitles-toggle').addEventListener('click', () => this.showOnlineSubtitles(Boolean($('online-subtitles').hidden)));
    $('online-subtitles-close').addEventListener('click', () => this.showOnlineSubtitles(false));
    $('online-subtitles-form').addEventListener('submit', event => {
      event.preventDefault();
      void this.searchOnlineSubtitles($('online-subtitles-query').value.trim());
    });
    $('online-subtitles').addEventListener('keydown', event => {
      if (event.key === 'Escape' && !event.defaultPrevented) {
        event.preventDefault();
        event.stopPropagation();
        this.showOnlineSubtitles(false);
      }
    });
    const barEl = this.media.controlBarEl;
    this.progress = this.media.progress;
    this.chapterTicksEl = element('div', { id: 'player-chapter-ticks', class: 'player-chapter-ticks', 'aria-hidden': 'true' });
    this.loopBarEl = element('div', { id: 'player-loop-bar', class: 'player-loop-bar', 'aria-hidden': 'true', hidden: true });
    this.progress.holderEl().append(this.loopBarEl, this.chapterTicksEl);
    this.progress.el().addEventListener('pointermove', event => this.updateTimelineHoverChapter(event), { passive: true });
    const skipBackward = new AdaptiveSkipButton(-1, () => {
      const step = this.seekSeconds() * 2;
      void this.safely(() => {
        this.seek(this.playbackTime() - step);
        this.triggerActionFeedback('seek-back', `-${step}s`);
      });
    });
    const skipForward = new AdaptiveSkipButton(1, () => {
      const step = this.seekSeconds() * 2;
      void this.safely(() => {
        this.seek(this.playbackTime() + step);
        this.triggerActionFeedback('seek-forward', `+${step}s`);
      });
    });
    const playToggle = this.media.playButtonEl;
    barEl.insertBefore(skipBackward.el, playToggle.nextSibling);
    barEl.insertBefore(skipForward.el, skipBackward.el.nextSibling);
    barEl.insertBefore($('prev'), skipForward.el.nextSibling);
    barEl.insertBefore($('next'), $('prev').nextSibling);
    this.skipButtons = [skipBackward, skipForward];
    barEl.insertBefore($('tools'), this.media.fullscreenButtonEl);
    const manualSeek = (): void => { if (this.progress.enabled()) this.cancelResume(); };
    this.progress.el().addEventListener('pointerdown', manualSeek, true);
    this.progress.el().addEventListener('touchstart', manualSeek, { capture: true, passive: true });
    this.progress.el().addEventListener('keydown', event => {
      if (!event.ctrlKey && !event.altKey && !event.metaKey &&
        (['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End', 'PageUp', 'PageDown'].includes(event.key) ||
          /^[0-9]$/.test(event.key))) manualSeek();
    }, true);
    document.addEventListener('pointerdown', event => {
      if (event.target instanceof Node) this.closeControlMenus(event.target);
    }, true);
    $('tools').addEventListener('click', event => {
      if (event.target instanceof Node) this.closeControlMenus(event.target);
    });
    const hasBlockingOverlay = (): boolean => Boolean(
      root.querySelector('.vjs-lock-showing, [aria-expanded="true"]') ||
      !$('studio').hidden || !$('shortcuts').hidden || !$('online-subtitles').hidden,
    );
    const scheduleFullscreenIdle = (): void => {
      clearTimeout(this.fullscreenIdleTimer);
      this.fullscreenIdleTimer = undefined;
      if (!this.media.isFullscreen() || this.media.paused() || this.panel.classList.contains('audio-only')) return;
      this.fullscreenIdleTimer = setTimeout(() => {
        this.fullscreenIdleTimer = undefined;
        if (!this.media.isFullscreen() || this.media.paused() || this.panel.classList.contains('audio-only')) return;
        if (hasBlockingOverlay()) return;
        this.media.userActive(false);
        this.panel.classList.add('controls-idle');
        this.updateBitmapCaptions();
      }, 2500);
    };
    const activateControls = (): void => {
      const wasIdle = this.panel.classList.contains('controls-idle');
      this.panel.classList.remove('controls-idle');
      this.media.userActive(true);
      scheduleFullscreenIdle();
      if (wasIdle) this.updateBitmapCaptions();
    };
    const isKeyboardFocusIn = (container: HTMLElement): boolean => {
      const active = document.activeElement;
      if (!(active instanceof HTMLElement) || !container.contains(active)) return false;
      return active.matches(':focus-visible, input, select, textarea, [contenteditable="true"]');
    };
    this.media.on('useractive', activateControls);
    this.media.on('userinactive', () => {
      if (hasBlockingOverlay() || (!this.media.isFullscreen() && (isKeyboardFocusIn(barEl) || this.heading.matches(':hover')))) {
        this.media.userActive(true); return;
      }
      if (!this.media.paused() && !this.panel.classList.contains('audio-only') && (this.media.isFullscreen() || !isKeyboardFocusIn(this.heading))) {
        this.panel.classList.add('controls-idle');
        this.updateBitmapCaptions();
      }
    });
    this.media.on('play', () => {
      if (this.audioGraph && this.audioGraph.ctx.state === 'suspended') {
        void this.audioGraph.ctx.resume().catch(() => {});
      }
      scheduleFullscreenIdle();
      this.syncMediaSessionState('playing');
      this.gpu.notifyVideoEvent();
      this.ambilight.notifyVideoEvent();
    });
    this.media.on('playing', () => {
      if (this.playbackOpenStartedAt > 0) {
        trackPlayback('start', performance.now() - this.playbackOpenStartedAt);
        this.playbackOpenStartedAt = 0;
      }
      scheduleFullscreenIdle();
      this.gpu.notifyVideoEvent();
      this.ambilight.notifyVideoEvent();
    });
    this.media.on('waiting', () => {
      this.healthCheckAnchorTime = null;
    });
    this.media.on('seeking', () => {
      this.healthCheckAnchorTime = null;
    });
    this.media.on('emptied', () => {
      this.healthCheckAnchorTime = null;
      this.gpu.resetForSourceChange();
    });
    this.media.on('pause', () => {
      clearTimeout(this.fullscreenIdleTimer);
      this.fullscreenIdleTimer = undefined;
      this.healthCheckAnchorTime = null;
      this.endPointerHold();
      this.panel.classList.remove('controls-idle');
      this.updateBitmapCaptions();
      this.syncMediaSessionState('paused');
      this.syncServerWatchHistory(true);
      this.gpu.notifyVideoEvent();
      this.ambilight.notifyVideoEvent();
    });
    this.media.on('ratechange', () => {
      if (this.suppressRateHUDCount > 0) {
        this.suppressRateHUDCount--;
        return;
      }
      if (!this.holdSpeedActive && !this.preparing && this.path && !this.panel.hidden) {
        this.flashHUD(`${this.media.playbackRate()}×`);
      }
    });
    this.panel.addEventListener('pointermove', activateControls, { passive: true });
    this.panel.addEventListener('focusin', activateControls);
    this.bindGestureAndDropHandlers(root);
    $('close').addEventListener('click', () => this.close());
    $('prev').addEventListener('click', () => this.navigate(-1));
    $('next').addEventListener('click', () => this.navigate(1));
    $('compatible').addEventListener('click', () => { void this.prepare(this.compatible && this.job?.directVideo ? 'transcode' : 'auto'); });
    $('caption-upload-option').addEventListener('click', () => $('caption-upload').click());
    $('audio').addEventListener('change', () => {
      this.saveTrackPref();
      this.syncToolStates();
      if (this.trySwitchClientAudioTrack() || this.trySwitchNativeContainerAudioTrack()) return;
      void this.prepare(this.compatible && !this.job?.directVideo ? 'transcode' : 'auto');
    });
    $('subtitle').addEventListener('change', () => { void this.selectSubtitle($('subtitle').value, true); });
    $('caption-upload').addEventListener('change', () => { void this.addCaption($('caption-upload').files?.[0]); });
    this.media.on('loadedmetadata', () => {
      if (this.path) {
        this.syncNativeAudioStreams();
        this.trySwitchClientAudioTrack(false);
        if (this.rotation === 90 || this.rotation === 270) this.applyVideoVisuals();
        this.applyAudioDSP();
        this.syncVirtualTimeline();
        this.applyResume();
        this.syncMediaSessionMetadata();
        this.renderBadges();
        this.updateSubtitleLayout();
        this.renderChapterTicks();
        this.updateLoopBar();
        this.gpu.notifyVideoEvent();
      }
    });
    this.media.on('loadeddata', () => {
      if (this.path) {
        this.decodedFrame = inspectHardwareVideoFrame(this.techVideo);
        this.syncAutoHdrToneMap();
        this.gpu.notifyVideoEvent();
        this.ambilight.notifyVideoEvent();
        this.updateBitmapCaptions();
        if (this.selectedSubtitle) this.refreshTextTrackDisplay();
        this.renderBadges();
        if (!this.diagnosticReported) {
          this.diagnosticReported = true;
          this.reportPlaybackDiagnostic('playback-ready');
        }
      }
    });
    this.media.on('durationchange', () => {
      this.syncVirtualTimeline();
      this.applyResume();
      this.renderChapterTicks();
      this.updateLoopBar();
    });
    this.media.on('progress', () => this.applyResume());
    this.media.on('canplay', () => {
      this.applyResume();
      if (!this.pendingResume && !this.media.seeking()) this.clearNativeAudioSwitchTimer();
      this.autoPlay();
    });
    this.media.on('seeked', () => {
      if (!this.pendingResume && this.media.readyState() >= 2) this.clearNativeAudioSwitchTimer();
      this.updateBitmapCaptions();
      this.updateSecondaryCaptions();
      if (this.selectedSubtitle) this.refreshTextTrackDisplay();
      this.refreshSubtitleWindowsForPosition();
      this.gpu.notifyVideoEvent();
      this.ambilight.notifyVideoEvent();
    });
    this.media.on('timeupdate', () => {
      this.savePosition();
      this.updatePlaybackOverlays();
      this.updateBitmapCaptions();
      this.updateSecondaryCaptions();
      this.refreshSubtitleWindowsForPosition();
      this.checkContainerDecodeHealth();
    });
    this.media.on(['loadedmetadata', 'durationchange', 'progress', 'timeupdate', 'emptied'], () => this.updateSeeking());
    this.updateSeeking();
    this.media.on('ended', () => {
      this.endPointerHold();
      this.panel.classList.remove('controls-idle');
      if (this.sleepChoice === 'end') {
        this.setSleepTimer('0');
        this.status(t('Sleep timer paused playback at the end of this video.'));
        return;
      }
      if (this.endMode === 'loop') {
        if (this.compatible && this.hlsStartOffset > 0) {
          this.seek(0);
        } else {
          this.media.currentTime(0);
          void Promise.resolve(this.media.play()).catch(() => {});
        }
        return;
      }
      this.storage(() => localStorage.removeItem(`cloud-torrent:resume:${this.path}`));
      this.deleteServerWatchHistory();
      if (this.endMode === 'pause') return;
      if (this.path && this.playlist.indexOf(this.path) < this.playlist.length - 1) this.navigate(1, true);
    });
    this.media.on('error', () => {
      if (!this.path || this.preparing) return;
      const errDetail = this.media.error()?.message || '';
      trackPlayback('error', undefined, errDetail || 'media_error');
      this.reportPlaybackDiagnostic('playback-error', errDetail);
      if (this.compatible) {
        if (this.job?.directVideo && !this.transcodeEscalated) {
          this.transcodeEscalated = true;
          void this.prepare('transcode');
          return;
        }
        const detail = errDetail || t('unknown playback error');
        this.status(t`Compatible playback could not continue (${detail}). Retry conversion or download the original.`, 'warning');
        return;
      }
      if (!this.compatible && this.activeNativeAudioParam) {
        this.containerAutoRemuxed = true;
      }
      if (this.getState().Media?.Available) void this.prepare('auto');
      else this.status(t`Your browser cannot play this file. ${missingTools()}`, 'warning');
    });
    this.panel.addEventListener('keydown', event => this.handleKeyDown(event), true);
    const positionMenus = (): void => {
      cancelAnimationFrame(this.menuFrame);
      this.menuFrame = requestAnimationFrame(() => this.positionMenus());
    };
    // Video.js rebuilds menus after source resets and caption changes.
    this.menuObserver = new MutationObserver(records => {
      if (records.some(record => record.target instanceof Element && record.target.matches('.vjs-menu, .vjs-menu-button-popup'))) {
        this.positionMenus();
      } else if (records.some(record => record.type === 'childList')) {
        positionMenus();
      }
    });
    this.menuObserver.observe(root, { subtree: true, childList: true, attributes: true, attributeFilter: ['class'] });
    window.addEventListener('resize', positionMenus);
    document.addEventListener('scroll', positionMenus, { capture: true, passive: true });
    window.visualViewport?.addEventListener('resize', positionMenus);
    window.visualViewport?.addEventListener('scroll', positionMenus);
    const onFullscreenChange = () => {
      const active = document.activeElement;
      if (active instanceof HTMLElement && root.contains(active) && !active.matches(':focus-visible, input, select, textarea')) {
        active.blur();
      }
      if (this.media.isFullscreen()) {
        scheduleFullscreenIdle();
      } else {
        clearTimeout(this.fullscreenIdleTimer);
        this.fullscreenIdleTimer = undefined;
      }
      this.syncHeadingHost();
      this.positionMenus();
      this.updateSubtitleLayout();
      this.updateBitmapCaptions();
      this.gpu.notifyVideoEvent();
      requestAnimationFrame(() => {
        this.updateSubtitleLayout();
        this.updateBitmapCaptions();
      });
    };
    document.addEventListener('fullscreenchange', onFullscreenChange);
    this.media.on('fullscreenchange', onFullscreenChange);
    this.menuResizeObserver = new ResizeObserver(() => {
      positionMenus();
      this.updateSubtitleLayout();
    });
    this.menuResizeObserver.observe(root);
    this.media.on('playerresize', () => {
      positionMenus();
      if (this.rotation === 90 || this.rotation === 270) this.applyVideoVisuals();
      this.updateSubtitleLayout();
      this.updateBitmapCaptions();
      this.gpu.notifyVideoEvent();
      this.ambilight.notifyVideoEvent();
    });
    document.addEventListener('enterpictureinpicture', event => {
      if (event.target === this.techVideo) this.gpu.setPictureInPicture(true);
    }, true);
    document.addEventListener('leavepictureinpicture', event => {
      if (event.target === this.techVideo) this.gpu.setPictureInPicture(false);
    }, true);
    window.addEventListener('pagehide', () => this.cleanup());
  }

  private syncHeadingHost(): void {
    const root = this.media.el();
    const inFullscreen = !this.panel.hidden && (document.fullscreenElement === root || this.media.isFullscreen());
    const target = inFullscreen ? root : this.panel;
    if (this.heading.parentElement !== target) target.prepend(this.heading);
  }

  private syncToolStates(): void {
    $('audio-option').dataset.active = String($('audio').value !== '');
    $('subtitle-option').dataset.active = String(this.selectedSubtitle !== '');
    $('subtitle-option').dataset.loading = String(this.captionLoading !== '');
    $('tracks').hidden = $('audio-option').hidden && $('subtitle-option').hidden;
  }

  private closeControlMenus(except?: Node): void {
    if (this.media.speedMenu.isOpen() && (!except || !this.media.speedMenu.root.contains(except))) {
      this.media.speedMenu.close();
    }
  }

  private hideMenus(): void {
    for (const control of this.media.el().querySelectorAll('.vjs-menu-button-popup')) {
      const menu = control.querySelector<HTMLElement>('.vjs-menu-content');
      if (menu?.matches(':popover-open')) menu.hidePopover();
    }
  }

  positionMenus(): void {
    this.syncHeadingHost();
    if (this.panel.hidden) { this.hideMenus(); return; }
    const root = this.media.el();
    const audioOnly = this.panel.classList.contains('audio-only');
    const tracksVisible = !$('tracks').hidden;
    const visibleTools = [
      tracksVisible && !$('audio-option').hidden,
      tracksVisible && !$('subtitle-option').hidden,
      !$('studio-toggle').hidden,
    ].filter(Boolean).length;
    const transportButtons = $('prev').hidden ? 0 : 2;
    const layout = root.clientWidth <= 480 ? 'narrow' : root.clientWidth <= 720 ? 'compact' : 'wide';
    const minSingleRowWidth = audioOnly && visibleTools <= 1 && transportButtons === 0 ? 0 :
      (audioOnly ? 240 : layout === 'narrow' ? 230 : 356) + (visibleTools + transportButtons + (audioOnly ? 0 : 1)) * 44;
    root.dataset.controlLayout = layout;
    root.dataset.controlRows = root.clientWidth < minSingleRowWidth ? '2' : '1';
    this.updateSubtitleLayout();
    for (const control of this.media.el().querySelectorAll('.vjs-menu-button-popup')) {
      const menu = control.querySelector<HTMLElement>('.vjs-menu-content');
      if (!menu) continue;
      if (!menu.parentElement?.classList.contains('vjs-lock-showing')) {
        if (menu.matches(':popover-open')) menu.hidePopover();
        continue;
      }
      if (menu.popover !== 'manual') menu.popover = 'manual';
      if (!menu.matches(':popover-open')) menu.showPopover();
      positionPopover(menu, control, { align: 'center', maxHeight: 280 });
    }
  }

  status(message: string, tone: 'info' | 'warning' = 'info', transientConversion = false): void {
    const node = $('status');
    this.transientConversionStatus = Boolean(message) && transientConversion;
    node.textContent = message;
    if (message) node.dataset.tone = tone;
    else delete node.dataset.tone;
  }

  updateSeeking(): void {
    const duration = this.media.duration();
    if (this.sourceDuration === undefined && !this.compatible && !this.preparing && duration != null && Number.isFinite(duration) && duration > 0) this.sourceDuration = duration;
    const seconds = this.seekSeconds();
    const available = this.canSeek();
    this.progress.setStepSeconds(seconds);
    for (const button of this.skipButtons) button.update(seconds * 2, available);
    const normalHelp = t`Seek ${seconds} seconds`, fastHelp = t`Seek ${seconds * 2} seconds`;
    if ($('seek-help').textContent !== normalHelp) $('seek-help').textContent = normalHelp;
    if ($('skip-help').textContent !== fastHelp) $('skip-help').textContent = fastHelp;
    if (available !== this.progress.enabled()) {
      if (available) this.progress.enable();
      else this.progress.disable();
    }
    this.progress.el().setAttribute('aria-disabled', String(!available));
  }

  seekSeconds(): number {
    const duration = this.media.duration();
    return seekStep(this.compatible || duration == null || !Number.isFinite(duration) || duration <= 0 ? this.sourceDuration : duration);
  }

  private canSeek(): boolean {
    if (this.preparing) return false;
    if (this.compatible && !this.streamMode && (this.sourceDuration ?? 0) > 0) return true;
    const ranges = this.media.seekable();
    return Array.from({ length: ranges.length }, (_, index) =>
      Number.isFinite(ranges.end(index)) && ranges.end(index) > ranges.start(index)).some(Boolean);
  }

  private playbackTime(): number {
    const raw = this.media.currentTime() ?? 0;
    const offset = this.compatible ? this.hlsStartOffset : 0;
    return offset + (Number.isFinite(raw) && raw > 0 ? raw : 0);
  }

  private syncVirtualTimeline(): void {
    const fullDuration = this.sourceDuration ?? 0;
    const rawDur = this.media.duration();
    // Preserve native growing-window seeking when HTML5 signals a live/growing stream
    // with duration === Infinity; only fall back to sourceDuration when duration is
    // truly missing (NaN / <= 0) or during compatible FFmpeg EVENT HLS playback.
    const nativeDurationMissing = !this.compatible && this.media.readyState() >= 1 && fullDuration > 0 &&
      (rawDur == null || Number.isNaN(rawDur) || rawDur <= 0);
    const compatibleVirtual = this.compatible && !this.streamMode && fullDuration > 0 &&
      (this.hlsStartOffset > 0 || this.job?.status !== 'complete');
    if (compatibleVirtual || nativeDurationMissing) {
      this.media.setVirtualTimeline({
        duration: fullDuration,
        offset: this.compatible ? this.hlsStartOffset : 0,
        onSeek: target => {
          void this.safely(() => this.seek(target, true));
        },
      });
    } else {
      this.media.setVirtualTimeline(null);
    }
  }

  suspendForTabSwitch(): void {
    if (!this.path || this.panel.hidden) return;
    if (document.fullscreenElement === this.media.el()) void document.exitFullscreen().catch(() => {});
    else if (this.media.isFullscreen()) void Promise.resolve(this.media.exitFullscreen()).catch(() => {});
    this.endPointerHold();
    this.autoplayRequested = false;
    if (!this.media.paused()) this.media.pause();
    this.lastSaved = 0;
    this.savePosition();
    this.syncServerWatchHistory(true);
  }

  activePlaybackSummary(): { title: string; time: string } | null {
    if (!this.path || this.panel.hidden) return null;
    const title = ($('title').textContent || this.path).trim();
    const pos = this.playbackTime();
    const dur = this.contentDuration();
    const time = dur > 0 ? `${timeLabel(pos)} / ${timeLabel(dur)}` : timeLabel(pos);
    return { title, time };
  }

  private loadPlayerPrefs(): void {
    const raw = this.storage(() => localStorage.getItem(PLAYER_PREFS_KEY));
    if (!raw) return;
    try {
      const parsed = JSON.parse(raw) as { volume?: number; muted?: boolean; endMode?: EndMode };
      if (typeof parsed.volume === 'number' && Number.isFinite(parsed.volume)) {
        this.media.volume(Math.max(0, Math.min(1, parsed.volume)));
      }
      if (typeof parsed.muted === 'boolean') this.media.muted(parsed.muted);
      if (parsed.endMode && ['next', 'loop', 'pause'].includes(parsed.endMode)) {
        this.endMode = parsed.endMode;
      }
    } catch { /* ignore invalid json */ }
  }

  private savePlayerPrefs(): void {
    this.storage(() => localStorage.setItem(PLAYER_PREFS_KEY, JSON.stringify({
      volume: this.media.volume(),
      muted: this.media.muted(),
      endMode: this.endMode,
    })));
  }

  private syncMediaSessionMetadata(): void {
    const ms = navigator.mediaSession;
    if (!ms || !this.path || typeof MediaMetadata !== 'function') return;
    try {
      const title = ($('title').textContent || this.path).trim();
      const artwork: MediaImage[] = this.itemId
        ? [{ src: `/api/media-library/${encodeURIComponent(this.itemId)}/previews/1`, sizes: '512x288', type: 'image/webp' }]
        : [{ src: '/cloud-favicon.png', sizes: '192x192', type: 'image/png' }];
      ms.metadata = new MediaMetadata({ title, artist: t('Cloud Torrent'), artwork });
      ms.setActionHandler('play', () => { void Promise.resolve(this.media.play()).catch(() => {}); });
      ms.setActionHandler('pause', () => this.media.pause());
      ms.setActionHandler('seekbackward', details => {
        const offset = details.seekOffset || this.seekSeconds();
        void this.safely(() => this.seek(this.playbackTime() - offset));
      });
      ms.setActionHandler('seekforward', details => {
        const offset = details.seekOffset || this.seekSeconds();
        void this.safely(() => this.seek(this.playbackTime() + offset));
      });
      ms.setActionHandler('seekto', details => {
        if (typeof details.seekTime === 'number') {
          void this.safely(() => this.seek(details.seekTime!, true));
        }
      });
      ms.setActionHandler('previoustrack', this.playlist.indexOf(this.path) > 0 ? () => this.navigate(-1, true) : null);
      ms.setActionHandler('nexttrack', this.playlist.indexOf(this.path) < this.playlist.length - 1 ? () => this.navigate(1, true) : null);
    } catch { /* ignore unsupported MediaSession actions */ }
  }

  private syncMediaSessionState(state: 'none' | 'paused' | 'playing'): void {
    const ms = navigator.mediaSession;
    if (!ms) return;
    try {
      ms.playbackState = state;
      if (state === 'none') {
        ms.metadata = null;
        return;
      }
      const duration = this.contentDuration();
      const position = Math.max(0, Math.min(duration || 0, this.playbackTime()));
      if (duration > 0 && Number.isFinite(duration) && typeof ms.setPositionState === 'function') {
        ms.setPositionState({ duration, playbackRate: this.media.playbackRate() || 1, position });
      }
    } catch { /* ignore */ }
  }

  toggleNerdStats(force?: boolean): void {
    const next = force ?? !this.nerdStatsOpen;
    this.nerdStatsOpen = next && !this.panel.classList.contains('audio-only');
    $('nerd-stats').hidden = !this.nerdStatsOpen;
    $('stats-toggle').classList.toggle('active', this.nerdStatsOpen);
    $('stats-toggle').setAttribute('aria-pressed', String(this.nerdStatsOpen));
    clearInterval(this.nerdStatsTimer);
    this.nerdStatsTimer = undefined;
    if (this.nerdStatsOpen) {
      this.renderNerdStats();
      this.nerdStatsTimer = setInterval(() => this.renderNerdStats(), 1000);
    }
  }

  private renderNerdStats(): void {
    if (!this.nerdStatsOpen || !this.path) return;
    const el = this.techVideo;
    const delivery = !this.compatible
      ? t('Direct Play')
      : (this.job?.directVideo ? t('Lossless fMP4 Remux') : t('Transcode'));
    const videoRes = el.videoWidth && el.videoHeight ? `${el.videoWidth}×${el.videoHeight}` : (this.videoStream?.width ? `${this.videoStream.width}×${this.videoStream.height}` : '—');
    const videoDesc = [this.videoStream?.codec?.toUpperCase(), videoRes, this.videoStream?.hdr].filter(Boolean).join(' · ') || '—';
    const audioStream = this.audioStreams.find(a => String(a.index) === $('audio').value) || this.audioStreams[0];
    const audioDesc = audioStream ? [audioStream.codec?.toUpperCase(), audioStream.channelLayout || (audioStream.channels ? `${audioStream.channels}ch` : '')].filter(Boolean).join(' · ') : '—';
    let bufferedAhead = 0;
    const rawPos = this.media.currentTime() ?? 0;
    for (let i = 0; i < el.buffered.length; i++) {
      if (el.buffered.start(i) <= rawPos + 0.5 && el.buffered.end(i) >= rawPos) {
        bufferedAhead = Math.max(0, el.buffered.end(i) - rawPos);
        break;
      }
    }
    const quality = typeof el.getVideoPlaybackQuality === 'function' ? el.getVideoPlaybackQuality() : null;
    const dropped = quality ? `${quality.droppedVideoFrames} / ${quality.totalVideoFrames}` : '—';
    const rows: [string, string][] = [
      [t('Delivery'), delivery],
      [t('Video'), videoDesc],
      [t('Audio'), audioDesc],
      [t('Renderer'), this.gpu.backend === 'webgpu' ? 'WebGPU' : this.gpu.backend === 'webgl2' ? 'WebGL2' : t('OS HW Overlay')],
      [t('Position'), `${timeLabel(this.playbackTime())} / ${timeLabel(this.contentDuration())}`],
      [t('Buffer ahead'), `+${bufferedAhead.toFixed(1)}s`],
      [t('Dropped frames'), dropped],
    ];
    $('nerd-stats-body').replaceChildren(...rows.map(([k, v]) => element('div', {}, element('dt', {}, k), element('dd', {}, v))));
  }

  handleKeyDown(event: KeyboardEvent): void {
    if (!this.path || this.panel.hidden || event.defaultPrevented || event.isComposing || event.ctrlKey || event.altKey || event.metaKey) return;
    const target = event.target;
    if (!(target instanceof HTMLElement) || target.isContentEditable ||
      target.closest('input, select, textarea, [role="textbox"], [role="combobox"], .vjs-menu, .vjs-menu-button.vjs-hover')) return;
    const key = event.key.toLowerCase();
    if (!$('studio').hidden && key === 'escape') {
      event.preventDefault(); event.stopPropagation();
      if (!event.repeat) this.showStudio(false);
      return;
    }
    if (!$('studio').hidden) return;
    if (!$('online-subtitles').hidden && key === 'escape') {
      event.preventDefault(); event.stopPropagation();
      if (!event.repeat) this.showOnlineSubtitles(false);
      return;
    }
    if (!$('online-subtitles').hidden) return;
    if (key === '?' || !$('shortcuts').hidden && key === 'escape') {
      event.preventDefault(); event.stopPropagation();
      if (!event.repeat) this.showShortcuts(key === '?' && Boolean($('shortcuts').hidden));
      return;
    }
    if (!$('shortcuts').hidden) return;
    if (key === 'escape') {
      if (this.media.speedMenu.isOpen()) {
        event.preventDefault(); event.stopPropagation();
        this.media.speedMenu.close(true);
        return;
      }
    }
    const audioOnly = this.panel.classList.contains('audio-only');
    if (['f', ',', '.', '<', '>', '[', ']', 'c', 'a', 'p', 's', 'v', 'r', 'b', 'i', 'd'].includes(key) && audioOnly) return;
    if (event.shiftKey && !['k', 'j', 'l', 'm', 'f', 'c', 'a', 'p', 's', 'v', 'r', 'b', 'd', '<', '>'].includes(key)) return;
    const seconds = this.seekSeconds();
    const arrows: Record<string, number> = { arrowleft: -seconds, arrowright: seconds, j: -seconds * 2, l: seconds * 2 };
    const digit = /^[0-9]$/.test(key);
    const proKeys = [',', '.', '<', '>', '[', ']', 'c', 'a', 'p', 's', 'v', 'r', 'b', 'i', 'd'];
    if (!(key in arrows) && !digit && !proKeys.includes(key) && ![' ', 'k', 'm', 'f', 'arrowup', 'arrowdown', 'home', 'end', 'escape'].includes(key)) return;
    if (key === 'd' && !event.shiftKey) return;
    // Focused controls retain their own activation and navigation keys.
    if ((key === ' ' || key.startsWith('arrow') || key === 'home' || key === 'end' || digit) &&
      target.closest('button, a, summary, [role="button"], [role="slider"], .vjs-control')) return;
    event.preventDefault(); event.stopPropagation(); this.media.userActive(true);
    if (event.repeat && [' ', 'k', 'm', 'f', 'c', 'a', 'p', 's', 'v', 'r', 'b', 'escape'].includes(key)) return;
    void this.safely(() => {
      if (key === ' ' || key === 'k') {
        this.autoplayRequested = false;
        const willPlay = this.media.paused();
        this.triggerActionFeedback(willPlay ? 'play' : 'pause');
        return willPlay ? this.media.play() : this.media.pause();
      }
      if (key === 'm') {
        const nextMuted = !this.media.muted();
        this.media.muted(nextMuted);
        this.flashHUD(nextMuted ? t('Muted') : t('Unmuted'));
        return;
      }
      if (key === 'f') {
        const res = this.media.isFullscreen() ? this.media.exitFullscreen() : this.media.requestFullscreen();
        return Promise.resolve(res).finally(() => { this.syncHeadingHost(); this.positionMenus(); });
      }
      if (key === 'escape') {
        if (!this.media.isFullscreen()) { this.close(); return; }
        return Promise.resolve(this.media.exitFullscreen()).finally(() => { this.syncHeadingHost(); this.positionMenus(); });
      }
      if (key === '<' || key === '>') {
        this.stepPlaybackRate(key === '>' ? 0.25 : -0.25);
        return;
      }
      if (key === ',' || key === '.') {
        if (!this.media.paused()) this.media.pause();
        const fps = this.videoStream?.frameRate && this.videoStream.frameRate > 1 ? this.videoStream.frameRate : 24;
        const delta = (key === '.' ? 1 : -1) / fps;
        this.seek(this.playbackTime() + delta);
        this.flashHUD(key === '.' ? t('Next frame') : t('Previous frame'));
        return;
      }
      if (key === '[' || key === ']') {
        this.adjustSubtitleOffset(key === ']' ? 0.1 : -0.1);
        return;
      }
      if (key === 'c') {
        this.toggleSubtitlesQuick();
        return;
      }
      if (key === 'a') {
        const nextAspect = ASPECT_MODES[(ASPECT_MODES.indexOf(this.aspectMode) + 1) % ASPECT_MODES.length];
        this.setAspect(nextAspect, true);
        return;
      }
      if (key === 'v') {
        const nextAudio = AUDIO_PRESETS[(AUDIO_PRESETS.indexOf(this.audioPreset) + 1) % AUDIO_PRESETS.length];
        this.setAudioPreset(nextAudio, true);
        return;
      }
      if (key === 'r') {
        this.cycleRotation(true);
        return;
      }
      if (key === 'b') {
        this.addBookmark(true);
        return;
      }
      if (key === 'i') {
        this.skipIntro();
        return;
      }
      if (event.shiftKey && key === 'd') {
        this.toggleNerdStats();
        return;
      }
      if (key === 'p') return this.togglePiP();
      if (key === 's') { this.captureScreenshot(); return; }
      if (key === 'arrowup' || key === 'arrowdown') {
        const volume = Math.max(0, Math.min(1, (this.media.volume() ?? 1) + (key === 'arrowup' ? 0.05 : -0.05)));
        this.media.volume(volume);
        if (key === 'arrowup' && volume > 0) this.media.muted(false);
        this.flashHUD(t`Volume ${Math.round(volume * 100)}%`);
        return;
      }
      if (key in arrows) {
        const delta = arrows[key];
        this.seek(this.playbackTime() + delta);
        this.triggerActionFeedback(delta < 0 ? 'seek-back' : 'seek-forward', `${delta > 0 ? '+' : ''}${delta}s`);
        return;
      }
      if (key === 'home' || key === 'end') return this.seek(key === 'home' ? -Infinity : Infinity, true);
      const duration = this.compatible ? this.contentDuration() : this.media.duration();
      if (duration == null || !Number.isFinite(duration) || duration <= 0) throw new Error(t('the duration is not available yet'));
      this.seek(duration * Number(key) / 10, true);
    });
  }

  showShortcuts(open: boolean): void {
    if (open) {
      this.closeControlMenus();
      this.showOnlineSubtitles(false, false);
      this.showStudio(false, this.studioTab, false);
    }
    $('shortcuts').hidden = !open;
    $('shortcuts-toggle').setAttribute('aria-expanded', String(open));
    this.media.userActive(true);
    if (open) $('shortcuts-close').focus({ preventScroll: true });
    else this.media.el().focus({ preventScroll: true });
  }

  showOnlineSubtitles(open: boolean, restoreFocus = true): void {
    if (open) {
      this.closeControlMenus();
      $('shortcuts').hidden = true;
      $('shortcuts-toggle').setAttribute('aria-expanded', 'false');
      this.showStudio(false, this.studioTab, false);
    }
    $('online-subtitles').hidden = !open;
    $('online-subtitles-toggle').setAttribute('aria-expanded', String(open));
    this.media.userActive(true);
    if (open) {
      this.renderOnlineSubtitleResults();
      $('online-subtitles-query').focus({ preventScroll: true });
      if (!this.onlineSubtitlesSearched) {
        void this.searchOnlineSubtitles($('online-subtitles-query').value.trim());
      }
    } else if (restoreFocus) {
      if (!$('studio-toggle').hidden) $('studio-toggle').focus({ preventScroll: true });
      else this.media.el().focus({ preventScroll: true });
    }
  }

  showStudio(open: boolean, tab: StudioTab = this.studioTab, restoreFocus = true): void {
    clearInterval(this.telemetryTimer);
    this.telemetryTimer = undefined;
    clearInterval(this.audioMeterTimer);
    this.audioMeterTimer = undefined;
    const effectiveTab: StudioTab = this.panel.classList.contains('audio-only') ? 'audio' : tab;
    if (open) {
      this.closeControlMenus();
      $('shortcuts').hidden = true;
      $('shortcuts-toggle').setAttribute('aria-expanded', 'false');
      $('online-subtitles').hidden = true;
      $('online-subtitles-toggle').setAttribute('aria-expanded', 'false');
      this.selectStudioTab(effectiveTab);
      this.renderExternalLinks();
      this.renderBookmarks();
      this.renderCueBrowser();
    }
    $('studio').hidden = !open;
    $('studio-toggle').setAttribute('aria-expanded', String(open));
    this.media.userActive(true);
    if (open) $('studio-close').focus({ preventScroll: true });
    else if (restoreFocus) {
      if (!$('studio-toggle').hidden) $('studio-toggle').focus({ preventScroll: true });
      else this.media.el().focus({ preventScroll: true });
    }
  }

  selectStudioTab(tab: StudioTab): void {
    this.studioTab = tab;
    for (const name of ['stream', 'audio', 'subtitles', 'chapters'] as const) {
      const btn = $(`studio-tab-${name}`);
      const panel = $(`studio-panel-${name}`);
      const active = name === tab;
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-selected', String(active));
      panel.hidden = !active;
    }
    clearInterval(this.audioMeterTimer);
    this.audioMeterTimer = undefined;
    if (tab === 'audio') {
      this.updateAudioMeter();
      this.audioMeterTimer = setInterval(() => this.updateAudioMeter(), 110);
    }
  }

  flashHUD(message: string): void {
    if (!message || this.panel.hidden || this.panel.classList.contains('audio-only')) return;
    const hud = $('hud');
    hud.textContent = message;
    hud.hidden = false;
    clearTimeout(this.hudTimer);
    this.hudTimer = setTimeout(() => { hud.hidden = true; }, 950);
  }

  triggerActionFeedback(kind: 'play' | 'pause' | 'seek-back' | 'seek-forward', label = ''): void {
    if (this.panel.hidden || this.panel.classList.contains('audio-only')) return;
    const el = $('action-feedback');
    const iconName = kind === 'play' ? 'play' : kind === 'pause' ? 'pause' : 'seek';
    const icon = document.createElement('media-icon');
    icon.setAttribute('family', 'neutral');
    icon.setAttribute('name', iconName);
    icon.setAttribute('aria-hidden', 'true');
    icon.className = `player-feedback-icon${kind === 'seek-forward' ? ' is-forward' : ''}`;
    const children: HTMLElement[] = [icon];
    if (label) {
      children.push(element('span', { class: 'player-feedback-label' }, label));
    }
    el.dataset.side = kind === 'seek-back' ? 'left' : kind === 'seek-forward' ? 'right' : 'center';
    el.replaceChildren(...children);
    el.hidden = false;
    el.classList.remove('is-pulsing');
    void el.offsetWidth;
    el.classList.add('is-pulsing');
    clearTimeout(this.feedbackTimer);
    this.feedbackTimer = setTimeout(() => {
      el.hidden = true;
      el.classList.remove('is-pulsing');
    }, 560);
  }

  renderBadges(): void {
    const host = $('badges');
    if (this.panel.classList.contains('audio-only') || !this.path) {
      host.hidden = true;
      host.replaceChildren();
      return;
    }
    const items: { text: string; tone?: string }[] = [];
    const el = this.techVideo;
    const width = this.videoStream?.width || el.videoWidth || 0;
    const height = this.videoStream?.height || el.videoHeight || 0;
    const downscaled = this.compatible && !this.job?.directVideo && this.maxHeight > 0;
    const resLabel = downscaled
      ? videoResolutionLabel(
          !this.preparing && el.videoWidth ? el.videoWidth : 0,
          !this.preparing && el.videoHeight ? el.videoHeight : (height > 0 ? Math.min(height, this.maxHeight) : this.maxHeight),
        )
      : videoResolutionLabel(width, height);
    if (resLabel) items.push({ text: resLabel });
    if (this.videoStream?.hdr) items.push({ text: this.videoStream.hdr, tone: 'hdr' });
    else if (this.decodedFrame?.isHdr) items.push({ text: 'HDR', tone: 'hdr' });
    const selectedAudioIdx = $('audio').value !== '' ? Number($('audio').value) : undefined;
    const aStream = (selectedAudioIdx != null ? this.audioStreams.find(s => s.index === selectedAudioIdx) : undefined) || this.audioStreams[0];
    if (aStream) {
      const ch = aStream.channels || 0;
      const chText = ch >= 8 ? '7.1' : ch >= 6 ? '5.1' : '';
      if (chText) items.push({ text: chText });
    }
    if (this.streamMode) {
      items.push({ text: t('Live piece stream'), tone: 'direct' });
    }
    if (this.preparing) {
      items.push({ text: t('Optimizing…') });
    }
    host.replaceChildren(...items.map(item => {
      const pill = element('span', { class: 'player-tech-badge' }, item.text);
      if (item.tone) pill.dataset.tone = item.tone;
      return pill;
    }));
    host.hidden = items.length === 0;
  }

  get techVideo(): HTMLVideoElement {
    return this.media.videoEl;
  }

  private reportPlaybackDiagnostic(event: string, detail = ''): void {
    if (!this.path) return;
    const el = this.techVideo;
    const width = el.videoWidth || this.videoStream?.width || 0;
    const height = el.videoHeight || this.videoStream?.height || 0;
    const selectedAudioIdx = $('audio').value !== '' ? Number($('audio').value) : undefined;
    const aStream = (selectedAudioIdx != null ? this.audioStreams.find(s => s.index === selectedAudioIdx) : undefined) || this.audioStreams[0];
    const quality = typeof el.getVideoPlaybackQuality === 'function' ? el.getVideoPlaybackQuality() : undefined;
    const pipeline = this.compatible ? (this.job?.directVideo ? 'remux-fmp4' : 'transcode-hls') : 'native';
    const gpuInfo = this.gpu.describeRenderer();
    const videoCodec = this.job?.videoCodec || this.videoStream?.codec || '';
    const audioCodec = aStream?.codec || '';
    const resolution = width && height ? `${width}x${height}` : '';
    const activeCaption = this.captionTracks.find(c => c.value === $('subtitle').value);
    const payload = {
      event,
      itemId: this.itemId || undefined,
      path: this.itemId ? undefined : this.path,
      mode: pipeline,
      gpu: gpuInfo.kind,
      video: videoCodec && resolution ? `${videoCodec}(${resolution})` : (videoCodec || resolution),
      audio: audioCodec,
      subtitle: activeCaption ? `${activeCaption.value}:${activeCaption.label}` : '',
      pipeline,
      gpuBackend: gpuInfo.kind,
      videoCodec,
      audioCodec,
      resolution,
      droppedFrames: quality?.droppedVideoFrames ?? 0,
      totalFrames: quality?.totalVideoFrames ?? 0,
      detail: detail || undefined,
    };
    void fetch('/api/media/diagnostic', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      keepalive: true,
    }).catch(() => {});
  }

  async setQuality(height: number): Promise<void> {
    const alreadyOriginal = height === 0 && this.maxHeight === 0 && (!this.compatible || Boolean(this.job?.directVideo));
    if (!this.path || alreadyOriginal || (height > 0 && this.maxHeight === height && this.compatible)) return;
    this.maxHeight = height;
    this.syncPillGroup($('quality-group'), 'quality', String(height));
    if (height === 0 && !this.containerAutoRemuxed && this.rawSourceURL
      && !(this.streamMode && !this.canSeek())
      && (!this.videoStream || this.canPlayVideoStreamNatively())) {
      const selectedVal = $('audio').value;
      const defaultStream = this.audioStreams.find(stream => stream.default) ?? this.audioStreams[0];
      const targetStream = selectedVal === ''
        ? defaultStream
        : this.audioStreams.find(stream => String(stream.index) === selectedVal);
      const canUseNativeAudio = (!targetStream?.codec || checkAudioCodecSupport(targetStream.codec))
        && (selectedVal === '' || this.supportsNativeContainerAudioSelection());
      if (canUseNativeAudio) {
        let nativeURL = this.rawSourceURL;
        let nextAudioParam = '';
        if (selectedVal !== '' && targetStream && targetStream.index !== defaultStream?.index) {
          try {
            const parsed = new URL(this.rawSourceURL, location.origin);
            nextAudioParam = String(targetStream.index);
            parsed.searchParams.set('audio', nextAudioParam);
            nativeURL = parsed.href;
          } catch {
            nextAudioParam = '';
          }
        }
        const position = this.playbackTime() || this.pendingResume || 0;
        const wasPlaying = !this.media.paused() || this.autoplayRequested;
        const rate = this.media.playbackRate() || 1;
        const volume = this.media.volume();
        const muted = this.media.muted();
        const prevJob = this.job?.id;
        this.clearNativeAudioSwitchTimer();
        this.healthCheckAnchorTime = null;
        this.gpu.resetForSourceChange();
        this.job = null;
        this.preparing = false;
        this.compatible = false;
        this.hlsStartOffset = 0;
        this.media.setVirtualTimeline(null);
        $('compatible').setAttribute('aria-pressed', 'false');
        this.clearMedia(true);
        this.activeNativeAudioParam = nextAudioParam;
        this.pendingResume = position;
        this.autoplayRequested = wasPlaying;
        void this.release(prevJob);
        this.media.src(this.sourceType ? { src: nativeURL, type: this.sourceType } : nativeURL);
        this.attachCaptions();
        this.media.load();
        this.media.playbackRate(rate);
        this.media.volume(volume);
        this.media.muted(muted);
        this.renderBadges();
        this.flashHUD(t('Original'));
        return;
      }
    }
    if (!this.getState().Media?.Available) {
      this.maxHeight = 0;
      this.syncPillGroup($('quality-group'), 'quality', '0');
      this.status(missingTools(), 'warning');
      return;
    }
    this.flashHUD(height > 0 ? `${height}p` : t('Original'));
    await this.prepare(height > 0 ? 'transcode' : 'auto');
  }

  setAspect(mode: AspectMode, notify = false): void {
    this.aspectMode = mode;
    const root = this.media.el();
    if (mode === 'contain') delete root.dataset.aspect;
    else root.dataset.aspect = mode;
    this.syncPillGroup($('aspect-group'), 'aspect', mode);
    this.updateSubtitleLayout();
    if (notify) {
      const labels: Record<AspectMode, string> = {
        contain: t('Aspect: Fit'),
        cover: t('Aspect: Fill crop'),
        '16:9': 'Aspect: 16:9',
        '21:9': 'Aspect: 21:9',
        '4:3': 'Aspect: 4:3',
      };
      this.flashHUD(labels[mode]);
    }
  }

  setPicturePreset(preset: PicturePreset, notify = false): void {
    this.picturePreset = preset;
    const root = this.media.el();
    if (preset === 'standard') delete root.dataset.picture;
    else root.dataset.picture = preset;
    this.syncPillGroup($('picture-group'), 'picture', preset);
    this.applyVideoVisuals();
    if (notify) {
      const labels: Record<PicturePreset, string> = {
        standard: t('Picture: Standard'),
        warm: t('Picture: Cinema warm'),
        vivid: t('Picture: Vivid'),
        night: t('Picture: Night comfort'),
      };
      this.flashHUD(labels[preset]);
    }
  }

  toggleAmbilight(notify = false): void {
    this.ambilightEnabled = !this.ambilightEnabled;
    $('ambilight-toggle').classList.toggle('active', this.ambilightEnabled);
    $('ambilight-toggle').setAttribute('aria-pressed', String(this.ambilightEnabled));
    if (this.ambilightEnabled) this.panel.dataset.ambilight = 'true';
    else delete this.panel.dataset.ambilight;
    this.ambilight.setEnabled(this.ambilightEnabled && !this.panel.classList.contains('audio-only'));
    if (notify) this.flashHUD(this.ambilightEnabled ? t('Ambient glow on') : t('Ambient glow off'));
  }

  setProjection(mode: VideoProjectionMode, notify = false): void {
    this.projectionMode = mode;
    if (mode === 'flat') {
      this.vrYaw = 0;
      this.vrPitch = 0;
      this.vrFov = 90;
    }
    this.syncPillGroup($('projection-group'), 'projection', mode);
    $('vr-reset').hidden = mode === 'flat';
    const root = this.media.el();
    if (mode === 'flat') delete root.dataset.vr;
    else root.dataset.vr = 'true';
    this.applyVideoVisuals();
    if (notify) {
      const labels: Record<VideoProjectionMode, string> = {
        flat: t('Standard'),
        vr180: t('180° Panorama'),
        vr360: t('360° VR'),
      };
      this.flashHUD(labels[mode]);
    }
  }

  resetVrView(notify = false): void {
    this.vrYaw = 0;
    this.vrPitch = 0;
    this.vrFov = 90;
    this.applyVideoVisuals();
    if (notify) this.flashHUD(t('View centered'));
  }

  toggleSharpen(notify = false): void {
    this.sharpenEnabled = !this.sharpenEnabled;
    $('sharpen').classList.toggle('active', this.sharpenEnabled);
    $('sharpen').setAttribute('aria-pressed', String(this.sharpenEnabled));
    this.applyVideoVisuals();
    if (notify) this.flashHUD(this.sharpenEnabled ? t('Clarity boost on') : t('Clarity boost off'));
  }

  toggleDeband(notify = false): void {
    this.debandEnabled = !this.debandEnabled;
    $('deband').classList.toggle('active', this.debandEnabled);
    $('deband').setAttribute('aria-pressed', String(this.debandEnabled));
    this.applyVideoVisuals();
    if (notify) this.flashHUD(this.debandEnabled ? t('Smooth gradients on') : t('Smooth gradients off'));
  }

  toggleHdrTonemap(notify = false): void {
    this.hdrTonemapManual = true;
    this.hdrTonemapEnabled = !this.hdrTonemapEnabled;
    $('hdr-tonemap').classList.toggle('active', this.hdrTonemapEnabled);
    $('hdr-tonemap').setAttribute('aria-pressed', String(this.hdrTonemapEnabled));
    this.applyVideoVisuals();
    if (notify) this.flashHUD(this.hdrTonemapEnabled ? t('HDR balance on') : t('HDR balance off'));
  }

  private syncAutoHdrToneMap(): void {
    if (this.hdrTonemapManual || this.panel.classList.contains('audio-only')) return;
    const el = this.techVideo;
    if (el.videoWidth <= 0) return;
    const isHdrStream = Boolean(this.videoStream?.hdr || this.decodedFrame?.isHdr);
    const isDirectVideo = !this.compatible || Boolean(this.job?.directVideo);
    const shouldAutoToneMap = isHdrStream && isDirectVideo && !getBrowserMediaCapabilities().hdrDisplay;
    if (shouldAutoToneMap !== this.hdrTonemapEnabled) {
      this.hdrTonemapEnabled = shouldAutoToneMap;
      $('hdr-tonemap').classList.toggle('active', this.hdrTonemapEnabled);
      $('hdr-tonemap').setAttribute('aria-pressed', String(this.hdrTonemapEnabled));
      this.applyVideoVisuals();
    }
  }

  private checkContainerDecodeHealth(): void {
    if (!this.path || this.compatible || this.preparing || this.containerAutoRemuxed || !this.getState().Media?.Available) {
      return;
    }
    if (this.panel.classList.contains('audio-only')) return;
    if (this.videoStream?.doviProfile === 5 && !getBrowserMediaCapabilities().dolbyVision.supported) {
      this.containerAutoRemuxed = true;
      this.healthCheckAnchorTime = null;
      this.reportPlaybackDiagnostic('auto-remux', 'dovi-profile-5');
      void this.prepare('auto');
      return;
    }
    const ext = this.sourceType === 'video/x-matroska' ? 'mkv' : extension(this.path);
    const fmt = this.probedFormat.toLowerCase();
    const isFlexContainer = ['mkv', 'ts', 'm2ts', 'avi'].includes(ext)
      || fmt.includes('matroska') || fmt.includes('mpegts') || fmt.includes('avi');
    const el = this.techVideo as HTMLVideoElement & { webkitAudioDecodedByteCount?: number };
    if (el.paused || el.seeking || el.readyState < 2) {
      this.healthCheckAnchorTime = null;
      return;
    }
    const now = this.media.currentTime() ?? 0;
    if (this.healthCheckAnchorTime === null || now < this.healthCheckAnchorTime || now - this.healthCheckAnchorTime > 4.0) {
      this.healthCheckAnchorTime = now;
      return;
    }
    if (now - this.healthCheckAnchorTime < 0.85) return;
    const missingVideo = Boolean(this.videoStream) && el.videoWidth === 0
      && (isFlexContainer || !this.canPlayVideoStreamNatively());
    const silentAudio = this.audioStreams.length > 0 && el.videoWidth > 0
      && typeof el.webkitAudioDecodedByteCount === 'number'
      && el.webkitAudioDecodedByteCount === 0;
    if (missingVideo || silentAudio) {
      this.containerAutoRemuxed = true;
      this.healthCheckAnchorTime = null;
      this.reportPlaybackDiagnostic('auto-remux', missingVideo ? 'missing-video' : 'silent-audio');
      void this.prepare('auto');
    }
  }

  toggleSuperRes(notify = false): void {
    this.superResEnabled = !this.superResEnabled;
    $('super-res').classList.toggle('active', this.superResEnabled);
    $('super-res').setAttribute('aria-pressed', String(this.superResEnabled));
    this.applyVideoVisuals();
    if (notify) this.flashHUD(this.superResEnabled ? t('Detail upscale on') : t('Detail upscale off'));
  }

  resetFinePicture(notify = false): void {
    this.brightness = 100;
    this.contrast = 100;
    this.saturation = 100;
    for (const key of ['brightness', 'contrast', 'saturation'] as const) {
      $(key).value = '100';
      $(`${key}-value`).textContent = '100%';
    }
    this.applyVideoVisuals();
    if (notify) this.flashHUD(t('Picture tuning reset'));
  }

  cycleRotation(notify = false): void {
    this.rotation = (this.rotation + 90) % 360;
    $('rotate').classList.toggle('active', this.rotation !== 0);
    this.applyVideoVisuals();
    this.updateSubtitleLayout();
    if (notify) this.flashHUD(t('Rotate {0}°', this.rotation));
  }

  toggleMirror(notify = false): void {
    this.mirrored = !this.mirrored;
    $('mirror').classList.toggle('active', this.mirrored);
    $('mirror').setAttribute('aria-pressed', String(this.mirrored));
    this.applyVideoVisuals();
    if (notify) this.flashHUD(this.mirrored ? t('Mirrored') : t('Mirror off'));
  }

  setZoom(zoom: number, notify = false): void {
    this.zoomLevel = zoom;
    for (const btn of $('studio-panel-stream').querySelectorAll<HTMLButtonElement>('[data-zoom]')) {
      const match = Number(btn.dataset.zoom) === zoom;
      btn.classList.toggle('active', match);
      btn.setAttribute('aria-pressed', String(match));
    }
    this.applyVideoVisuals();
    this.updateSubtitleLayout();
    if (notify) this.flashHUD(t('Zoom {0}%', Math.round(zoom * 100)));
  }

  private computeQuarterTurnScale(root: HTMLElement): number {
    const el = this.techVideo;
    const vidW = el.videoWidth || this.videoStream?.width || 0;
    const vidH = el.videoHeight || this.videoStream?.height || 0;
    const rect = root.getBoundingClientRect();
    const boxW = rect.width || root.clientWidth || 0;
    const boxH = rect.height || root.clientHeight || 0;
    if (vidW <= 0 || vidH <= 0 || boxW <= 0 || boxH <= 0) return 0.5625;
    const fit = Math.min(boxW / vidW, boxH / vidH);
    const contentW = vidW * fit;
    const contentH = vidH * fit;
    if (contentW <= 0 || contentH <= 0) return 0.5625;
    const scale = Math.min(boxW / contentH, boxH / contentW);
    return Math.max(0.25, Math.min(4, scale));
  }

  private applyVideoVisuals(): void {
    const root = this.media.el();
    const presetParams: Record<PicturePreset, { b: number; c: number; s: number; w: number }> = {
      standard: { b: 1, c: 1, s: 1, w: 0 },
      warm: { b: 1, c: 1.03, s: 1.12, w: 0.35 },
      vivid: { b: 1, c: 1.08, s: 1.28, w: 0 },
      night: { b: 0.84, c: 0.96, s: 0.96, w: 0.45 },
    };
    const p = presetParams[this.picturePreset];
    if (!this.panel.classList.contains('audio-only')) {
      this.gpu.setParams({
        casStrength: this.sharpenEnabled ? 0.72 : 0,
        deband: this.debandEnabled,
        hdrToneMap: this.hdrTonemapEnabled,
        superRes: this.superResEnabled,
        brightness: p.b * this.brightness,
        contrast: p.c * this.contrast,
        saturation: p.s * this.saturation,
        warmth: p.w,
        projection: this.projectionMode,
        yaw: this.vrYaw,
        pitch: this.vrPitch,
        fov: this.vrFov,
      });
    } else {
      this.gpu.stop();
    }

    const presetFilter: Record<PicturePreset, string> = {
      standard: '',
      warm: 'sepia(0.12) saturate(1.12) contrast(1.03)',
      vivid: 'saturate(1.28) contrast(1.08)',
      night: 'brightness(0.84) sepia(0.16) contrast(0.96)',
    };
    const hasCssGrading = this.brightness !== 100 || this.contrast !== 100 || this.saturation !== 100;
    if (hasCssGrading) {
      const parts: string[] = [];
      if (presetFilter[this.picturePreset]) parts.push(presetFilter[this.picturePreset]);
      if (this.brightness !== 100) parts.push(`brightness(${(this.brightness / 100).toFixed(2)})`);
      if (this.contrast !== 100) parts.push(`contrast(${(this.contrast / 100).toFixed(2)})`);
      if (this.saturation !== 100) parts.push(`saturate(${(this.saturation / 100).toFixed(2)})`);
      root.dataset.customFilter = 'true';
      root.style.setProperty('--player-video-filter', parts.join(' '));
    } else {
      delete root.dataset.customFilter;
      root.style.removeProperty('--player-video-filter');
    }
    const transforms: string[] = [];
    const quarterTurnScale = this.rotation === 90 || this.rotation === 270
      ? this.computeQuarterTurnScale(root)
      : 1;
    const totalScale = this.zoomLevel * quarterTurnScale;
    const sx = (this.mirrored ? -1 : 1) * totalScale;
    const sy = totalScale;
    // Apply scale in screen space before rotation so horizontal mirror stays horizontal even at 90°/270°.
    if (Math.abs(sx - 1) > 0.001 || Math.abs(sy - 1) > 0.001) {
      transforms.push(`scale(${sx.toFixed(4)}, ${sy.toFixed(4)})`);
    }
    if (this.rotation !== 0) transforms.push(`rotate(${this.rotation}deg)`);
    if (transforms.length) {
      root.style.setProperty('--player-video-transform', transforms.join(' '));
    } else {
      root.style.removeProperty('--player-video-transform');
    }
  }

  stepPlaybackRate(delta: number): void {
    const current = this.media.playbackRate() || 1;
    const next = Math.round(Math.max(0.25, Math.min(3, current + delta)) * 100) / 100;
    this.media.playbackRate(next);
    this.flashHUD(`${next}×`);
  }

  setEndMode(mode: EndMode, notify = false): void {
    this.endMode = mode;
    this.syncPillGroup($('end-mode-group'), 'endMode', mode);
    this.savePlayerPrefs();
    if (notify) {
      const labels: Record<EndMode, string> = {
        next: t('Auto-play next'),
        loop: t('Loop video'),
        pause: t('Pause at end'),
      };
      this.flashHUD(labels[mode]);
    }
  }

  setSleepTimer(choice: SleepChoice, notify = false): void {
    this.sleepChoice = choice;
    clearInterval(this.sleepTimer);
    this.sleepTimer = undefined;
    this.sleepDeadline = 0;
    this.syncPillGroup($('sleep-group'), 'sleep', choice);
    const statusEl = $('sleep-status');
    if (choice === '0') {
      statusEl.hidden = true;
      statusEl.textContent = '';
      if (notify) this.flashHUD(t('Sleep timer off'));
      return;
    }
    if (choice === 'end') {
      statusEl.hidden = false;
      statusEl.textContent = t('End of video');
      if (notify) this.flashHUD(t('Sleep at end of video'));
      return;
    }
    const minutes = Number(choice) || 0;
    this.sleepDeadline = Date.now() + minutes * 60_000;
    const updateRemaining = (): void => {
      const remainingMs = this.sleepDeadline - Date.now();
      if (remainingMs <= 0) {
        this.setSleepTimer('0');
        if (!this.media.paused()) this.media.pause();
        this.status(t('Sleep timer paused playback.'));
        return;
      }
      statusEl.hidden = false;
      statusEl.textContent = timeLabel(Math.ceil(remainingMs / 1000));
    };
    updateRemaining();
    this.sleepTimer = setInterval(updateRemaining, 1000);
    if (notify) this.flashHUD(t('Sleep timer: {0} min', minutes));
  }

  private ensureAudioGraph(): WebAudioGraph | null {
    const el = this.techVideo;
    if (!this.audioGraph) {
      const Ctor = window.AudioContext || (window as Window & { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
      if (!Ctor) return null;
      try {
        const ctx = new Ctor();
        // ChannelSplitterNode(2) has fixed 'discrete' channelInterpretation, which drops channels 2..N
        // (including Channel 2 = Front Center dialogue on 5.1/7.1 surround tracks!). Downmix upstream
        // through a 2-channel 'speakers' GainNode so ITU-R BS.775 folds Center/Surround into L/R cleanly.
        const downmix = ctx.createGain();
        downmix.gain.value = 1;
        downmix.channelCount = 2;
        downmix.channelCountMode = 'explicit';
        downmix.channelInterpretation = 'speakers';
        const splitter = ctx.createChannelSplitter(2);
        downmix.connect(splitter);
        const merger = ctx.createChannelMerger(2);
        const gainLL = ctx.createGain();
        const gainLR = ctx.createGain();
        const gainRL = ctx.createGain();
        const gainRR = ctx.createGain();
        gainLL.gain.value = 1;
        gainLR.gain.value = 0;
        gainRL.gain.value = 0;
        gainRR.gain.value = 1;
        splitter.connect(gainLL, 0);
        splitter.connect(gainLR, 0);
        splitter.connect(gainRL, 1);
        splitter.connect(gainRR, 1);
        gainLL.connect(merger, 0, 0);
        gainRL.connect(merger, 0, 0);
        gainLR.connect(merger, 0, 1);
        gainRR.connect(merger, 0, 1);

        const delay = ctx.createDelay(2.5);
        delay.delayTime.value = 0;

        const hp = ctx.createBiquadFilter();
        hp.type = 'highpass';
        hp.frequency.value = 20;

        const low = ctx.createBiquadFilter();
        low.type = 'lowshelf';
        low.frequency.value = 120;
        low.gain.value = 0;

        const mid = ctx.createBiquadFilter();
        mid.type = 'peaking';
        mid.frequency.value = 2600;
        mid.Q.value = 0.9;
        mid.gain.value = 0;

        const high = ctx.createBiquadFilter();
        high.type = 'highshelf';
        high.frequency.value = 6500;
        high.gain.value = 0;

        const eqFreqs: [number, number, number, number, number] = [60, 230, 910, 3600, 14000];
        const eqTypes: [BiquadFilterType, BiquadFilterType, BiquadFilterType, BiquadFilterType, BiquadFilterType] = [
          'lowshelf', 'peaking', 'peaking', 'peaking', 'highshelf',
        ];
        const eq = eqFreqs.map((freq, idx) => {
          const band = ctx.createBiquadFilter();
          band.type = eqTypes[idx];
          band.frequency.value = freq;
          band.Q.value = 1.05;
          band.gain.value = 0;
          return band;
        }) as [BiquadFilterNode, BiquadFilterNode, BiquadFilterNode, BiquadFilterNode, BiquadFilterNode];

        // Mid-Side + asymmetric Haas acoustic widener: keeps center dialogue (L == R) 100% untouched
        // while widening stereo music and surround ambience into an enveloping cinema soundstage.
        const spatialDry = ctx.createGain();
        spatialDry.gain.value = 1;
        const spatialWet = ctx.createGain();
        spatialWet.gain.value = 0;
        const spatialSplitter = ctx.createChannelSplitter(2);
        const spatialMerger = ctx.createChannelMerger(2);
        const sideLL = ctx.createGain(); sideLL.gain.value = 1;
        const sideRL = ctx.createGain(); sideRL.gain.value = -1;
        const sideRR = ctx.createGain(); sideRR.gain.value = 1;
        const sideLR = ctx.createGain(); sideLR.gain.value = -1;
        const haasL = ctx.createDelay(0.05); haasL.delayTime.value = 0.009;
        const haasR = ctx.createDelay(0.05); haasR.delayTime.value = 0.013;
        const lpL = ctx.createBiquadFilter(); lpL.type = 'lowpass'; lpL.frequency.value = 5600;
        const lpR = ctx.createBiquadFilter(); lpR.type = 'lowpass'; lpR.frequency.value = 5600;
        spatialSplitter.connect(sideLL, 0);
        spatialSplitter.connect(sideRL, 1);
        sideLL.connect(haasL);
        sideRL.connect(haasL);
        haasL.connect(lpL);
        lpL.connect(spatialMerger, 0, 0);
        spatialSplitter.connect(sideRR, 1);
        spatialSplitter.connect(sideLR, 0);
        sideRR.connect(haasR);
        sideLR.connect(haasR);
        haasR.connect(lpR);
        lpR.connect(spatialMerger, 0, 1);
        spatialMerger.connect(spatialWet);

        const comp = ctx.createDynamicsCompressor();
        comp.threshold.value = 0;
        comp.ratio.value = 1;
        comp.knee.value = 12;
        comp.attack.value = 0.005;
        comp.release.value = 0.18;

        const boost = ctx.createGain();
        boost.gain.value = 1;

        const limiter = ctx.createDynamicsCompressor();
        limiter.threshold.value = -1.5;
        limiter.knee.value = 0;
        limiter.ratio.value = 20;
        limiter.attack.value = 0.002;
        limiter.release.value = 0.08;

        const analyser = ctx.createAnalyser();
        analyser.fftSize = 256;
        analyser.smoothingTimeConstant = 0.78;
        const meterBuf = new Uint8Array(analyser.fftSize);

        merger.connect(delay);
        delay.connect(hp);
        hp.connect(low);
        low.connect(mid);
        mid.connect(high);
        high.connect(eq[0]);
        eq[0].connect(eq[1]);
        eq[1].connect(eq[2]);
        eq[2].connect(eq[3]);
        eq[3].connect(eq[4]);
        eq[4].connect(spatialDry);
        eq[4].connect(spatialSplitter);
        spatialDry.connect(comp);
        spatialWet.connect(comp);
        comp.connect(boost);
        boost.connect(limiter);
        limiter.connect(analyser);
        analyser.connect(ctx.destination);

        this.audioGraph = {
          ctx, downmix, splitter, connectedEl: null, connectedSource: null,
          gainLL, gainLR, gainRL, gainRR, delay, hp, low, mid, high,
          eq, spatialDry, spatialWet, comp, boost, analyser, meterBuf,
        };
      } catch {
        return null;
      }
    }
    const graph = this.audioGraph;
    if (graph.connectedEl !== el) {
      try {
        graph.connectedSource?.disconnect();
        let src = this.mediaElementSources.get(el);
        if (!src) {
          src = graph.ctx.createMediaElementSource(el);
          this.mediaElementSources.set(el, src);
        }
        src.connect(graph.downmix);
        graph.connectedEl = el;
        graph.connectedSource = src;
      } catch {
        return null;
      }
    }
    if (graph.ctx.state === 'suspended' && !this.media.paused()) {
      void graph.ctx.resume().catch(() => {});
    }
    return graph;
  }

  private applyAudioDSP(): void {
    const hasCustomEq = this.eqGains.some(v => v !== 0);
    const isDefault = this.audioBoost === 100 && this.audioPreset === 'standard' && !this.spatialEnabled && !hasCustomEq && this.audioChannel === 'stereo' && this.audioDelay === 0;
    if (isDefault && !this.audioGraph) return;
    const graph = this.ensureAudioGraph();
    if (!graph) return;
    const matrix: Record<AudioChannelMode, [number, number, number, number]> = {
      stereo: [1, 0, 0, 1],
      mono: [0.5, 0.5, 0.5, 0.5],
      left: [1, 1, 0, 0],
      right: [0, 0, 1, 1],
    };
    const [ll, lr, rl, rr] = matrix[this.audioChannel];
    graph.gainLL.gain.value = ll;
    graph.gainLR.gain.value = lr;
    graph.gainRL.gain.value = rl;
    graph.gainRR.gain.value = rr;
    graph.delay.delayTime.value = Math.max(0, Math.min(2.5, this.audioDelay));

    if (this.audioPreset === 'dialogue') {
      graph.hp.frequency.value = 110;
      graph.low.gain.value = -4;
      graph.mid.gain.value = 5.5;
      graph.high.gain.value = 2;
      graph.comp.threshold.value = -22;
      graph.comp.ratio.value = 3.2;
    } else if (this.audioPreset === 'night') {
      graph.hp.frequency.value = 85;
      graph.low.gain.value = -3;
      graph.mid.gain.value = 3.5;
      graph.high.gain.value = 0;
      graph.comp.threshold.value = -30;
      graph.comp.ratio.value = 6;
    } else if (this.audioPreset === 'bass') {
      graph.hp.frequency.value = 24;
      graph.low.gain.value = 6.5;
      graph.mid.gain.value = 0.5;
      graph.high.gain.value = 2;
      graph.comp.threshold.value = -16;
      graph.comp.ratio.value = 2;
    } else {
      graph.hp.frequency.value = 20;
      graph.low.gain.value = 0;
      graph.mid.gain.value = 0;
      graph.high.gain.value = 0;
      graph.comp.threshold.value = 0;
      graph.comp.ratio.value = 1;
    }
    for (let i = 0; i < 5; i++) {
      graph.eq[i].gain.value = Math.max(-12, Math.min(12, this.eqGains[i]));
    }
    graph.spatialDry.gain.value = this.spatialEnabled ? 0.84 : 1;
    graph.spatialWet.gain.value = this.spatialEnabled ? 0.44 : 0;
    graph.boost.gain.value = Math.max(0.5, Math.min(3, this.audioBoost / 100));
  }

  toggleSpatialAudio(notify = false): void {
    this.spatialEnabled = !this.spatialEnabled;
    $('spatial-audio').classList.toggle('active', this.spatialEnabled);
    $('spatial-audio').setAttribute('aria-pressed', String(this.spatialEnabled));
    this.applyAudioDSP();
    if (notify) this.flashHUD(this.spatialEnabled ? t('Spatial sound on') : t('Spatial sound off'));
  }

  setEqBand(band: 0 | 1 | 2 | 3 | 4, gainDb: number): void {
    const clamped = Math.max(-12, Math.min(12, Math.round(gainDb)));
    this.eqGains[band] = clamped;
    const input = document.getElementById(`player-eq-${band}`) as HTMLInputElement | null;
    if (input) input.value = String(clamped);
    const valEl = document.getElementById(`player-eq-value-${band}`);
    if (valEl) valEl.textContent = `${clamped > 0 ? '+' : ''}${clamped} dB`;
    this.applyAudioDSP();
  }

  resetEqualizer(notify = false): void {
    this.eqGains = [0, 0, 0, 0, 0];
    for (let i = 0; i < 5; i++) {
      const input = document.getElementById(`player-eq-${i}`) as HTMLInputElement | null;
      if (input) input.value = '0';
      const valEl = document.getElementById(`player-eq-value-${i}`);
      if (valEl) valEl.textContent = '0 dB';
    }
    this.applyAudioDSP();
    if (notify) this.flashHUD(t('Equalizer reset'));
  }

  private updateAudioMeter(): void {
    const fill = $('audio-meter-fill');
    if (this.panel.hidden || this.media.paused() || this.media.muted()) {
      fill.style.width = '0%';
      return;
    }
    const graph = this.ensureAudioGraph();
    if (!graph) {
      fill.style.width = '0%';
      return;
    }
    graph.analyser.getByteTimeDomainData(graph.meterBuf);
    let sumSq = 0;
    for (let i = 0; i < graph.meterBuf.length; i++) {
      const norm = (graph.meterBuf[i] - 128) / 128;
      sumSq += norm * norm;
    }
    const rms = Math.sqrt(sumSq / graph.meterBuf.length);
    const pct = Math.max(0, Math.min(100, Math.round(Math.pow(rms * 3.4, 0.65) * 100)));
    fill.style.width = `${pct}%`;
  }

  setAudioBoost(pct: number, notify = false): void {
    this.audioBoost = pct;
    this.syncPillGroup($('audio-boost-group'), 'audioBoost', String(pct));
    this.applyAudioDSP();
    if (notify) this.flashHUD(t('Audio boost {0}%', pct));
  }

  setAudioPreset(preset: AudioPreset, notify = false): void {
    this.audioPreset = preset;
    this.syncPillGroup($('audio-preset-group'), 'audioPreset', preset);
    this.applyAudioDSP();
    if (notify) {
      const labels: Record<AudioPreset, string> = {
        standard: t('Audio: Standard'),
        dialogue: t('Audio: Clear dialogue'),
        night: t('Audio: Night mode'),
        bass: t('Audio: Cinema bass'),
      };
      this.flashHUD(labels[preset]);
    }
  }

  setAudioChannel(mode: AudioChannelMode, notify = false): void {
    this.audioChannel = mode;
    this.syncPillGroup($('audio-channel-group'), 'audioChannel', mode);
    this.applyAudioDSP();
    if (notify) {
      const labels: Record<AudioChannelMode, string> = {
        stereo: t('Stereo'),
        mono: t('Mono mix'),
        left: t('Left channel'),
        right: t('Right channel'),
      };
      this.flashHUD(labels[mode]);
    }
  }

  setAudioDelay(seconds: number, notify = false): void {
    this.audioDelay = Math.round(Math.max(0, Math.min(2.5, seconds)) * 100) / 100;
    const formatted = `${this.audioDelay > 0 ? '+' : ''}${this.audioDelay.toFixed(this.audioDelay * 10 % 1 !== 0 ? 2 : 1)}s`;
    $('audio-delay-value').textContent = formatted;
    this.applyAudioDSP();
    if (notify) this.flashHUD(t('Audio delay {0}', formatted));
  }

  private syncNativeAudioStreams(): void {
    if (this.compatible || this.audioStreams.length > 0) return;
    const el = this.techVideo as HTMLVideoElement & {
      audioTracks?: { length: number; [index: number]: { id?: string; label?: string; language?: string; enabled: boolean } };
    };
    const nativeTracks = el.audioTracks;
    if (!nativeTracks || nativeTracks.length < 2) return;
    this.audioStreams = Array.from({ length: nativeTracks.length }, (_, idx) => ({
      index: idx,
      type: 'audio',
      language: nativeTracks[idx]?.language || '',
      title: nativeTracks[idx]?.label || '',
    }));
    this.setOptions('audio', this.audioStreams, t('Original audio'));
    $('tracks').hidden = false;
    $('audio-option').hidden = $('audio').options.length < 3;
    if (!this.panel.classList.contains('audio-only')) this.restoreTrackPref();
    this.positionMenus();
  }

  private trySwitchClientAudioTrack(notify = true): boolean {
    const el = this.techVideo as HTMLVideoElement & {
      audioTracks?: { length: number; [index: number]: { id?: string; label?: string; enabled: boolean } };
    };
    const vjsTracks = (this.media as unknown as {
      audioTracks?: () => { length: number; [index: number]: { id?: string; label?: string; enabled: boolean } };
    }).audioTracks?.();
    const selectedVal = $('audio').value;

    if (this.compatible) {
      const packaged = this.job?.audioTracks;
      if (!packaged || packaged.length < 2) return false;
      const defaultPackaged = (
        this.audioStreams.find(stream => stream.default && packaged.includes(stream.index))
        ?? this.audioStreams.find(stream => packaged.includes(stream.index))
      )?.index ?? packaged[0];
      const targetStreamIndex = selectedVal === ''
        ? defaultPackaged
        : Number(selectedVal);
      const ordinal = packaged.indexOf(targetStreamIndex);
      if (ordinal < 0) return false;
      const trackList = vjsTracks && vjsTracks.length >= packaged.length
        ? vjsTracks
        : el.audioTracks && el.audioTracks.length >= packaged.length
          ? el.audioTracks
          : undefined;
      if (!trackList) return false;
      const expectedLabel = `audio_${ordinal + 1}`;
      let matchIdx = -1;
      for (let i = 0; i < trackList.length; i++) {
        if (trackList[i]?.label === expectedLabel) {
          matchIdx = i;
          break;
        }
      }
      if (matchIdx < 0) {
        if (ordinal >= trackList.length) return false;
        matchIdx = ordinal;
      }
      if (trackList[matchIdx] && !trackList[matchIdx].enabled) {
        trackList[matchIdx].enabled = true;
      }
      for (let i = 0; i < trackList.length; i++) {
        if (i !== matchIdx && trackList[i]?.enabled) trackList[i].enabled = false;
      }
      if (notify) {
        this.renderBadges();
        const label = $('audio').selectedOptions[0]?.textContent || t('Original audio');
        this.flashHUD(label);
      }
      return true;
    }

    if (this.activeNativeAudioParam) return false;
    const nativeTracks = el.audioTracks && el.audioTracks.length >= 2
      ? el.audioTracks
      : vjsTracks && vjsTracks.length >= 2 ? vjsTracks : undefined;
    if (!nativeTracks || nativeTracks.length < 2) return false;
    const defaultOrdinal = Math.max(0, this.audioStreams.findIndex(stream => stream.default));
    const ordinal = selectedVal === ''
      ? defaultOrdinal
      : this.audioStreams.findIndex(stream => String(stream.index) === selectedVal);
    if (ordinal < 0 || ordinal >= nativeTracks.length) return false;
    const targetStream = this.audioStreams[ordinal];
    if (targetStream?.codec && !checkAudioCodecSupport(targetStream.codec)) return false;
    if (nativeTracks[ordinal] && !nativeTracks[ordinal].enabled) {
      nativeTracks[ordinal].enabled = true;
    }
    for (let i = 0; i < nativeTracks.length; i++) {
      if (i !== ordinal && nativeTracks[i]?.enabled) nativeTracks[i].enabled = false;
    }
    if (notify) {
      this.renderBadges();
      const label = $('audio').selectedOptions[0]?.textContent || t('Original audio');
      this.flashHUD(label);
    }
    return true;
  }

  private canPlayVideoStreamNatively(): boolean {
    if (!this.videoStream) return true;
    const codec = (this.videoStream.codec || '').toLowerCase();
    const isHighBitDepth = /(?:p10|p12|10le|10be|12le|12be|p010|p012)/i.test(this.videoStream.pixelFormat || '');
    const caps = getBrowserMediaCapabilities();
    if (this.videoStream.doviProfile === 5 && !caps.dolbyVision.supported) return false;
    if (codec === 'h264' || codec === 'avc1') return !isHighBitDepth;
    if (codec === 'vp8' || codec === 'vp9') return true;
    if (codec === 'av1') return caps.av1.supported;
    if (codec === 'hevc' || codec === 'h265' || codec === 'hvc1' || codec === 'hev1') {
      return (Boolean(this.videoStream.hdr) || isHighBitDepth) ? caps.hevc10.supported : caps.hevc8.supported;
    }
    return false;
  }

  private supportsNativeContainerAudioSelection(): boolean {
    if (this.sourceType === 'video/x-matroska' || this.sourceType === 'video/webm'
      || this.sourceType === 'video/mp4' || this.sourceType === 'video/quicktime') {
      return true;
    }
    const ext = extension(this.path || '');
    if (['mkv', 'webm', 'mka', 'mp4', 'm4v', 'mov'].includes(ext)) return true;
    const fmt = this.probedFormat.toLowerCase();
    return fmt.includes('matroska') || fmt.includes('webm') || fmt.includes('mp4') || fmt.includes('mov');
  }

  private trySwitchNativeContainerAudioTrack(notify = true): boolean {
    if (this.compatible || this.preparing || this.containerAutoRemuxed || !this.rawSourceURL || this.panel.classList.contains('audio-only')
      || (this.streamMode && !this.canSeek())
      || this.audioStreams.length < 2 || Boolean(this.media.error()) || this.maxHeight > 0) {
      return false;
    }
    if ((this.videoStream?.doviProfile === 5 && !getBrowserMediaCapabilities().dolbyVision.supported)
      || (this.techVideo.videoWidth === 0 && !this.canPlayVideoStreamNatively())) {
      return false;
    }
    if (!this.supportsNativeContainerAudioSelection()) return false;

    const selectedVal = $('audio').value;
    const defaultStream = this.audioStreams.find(stream => stream.default) ?? this.audioStreams[0];
    const targetStream = selectedVal === ''
      ? defaultStream
      : this.audioStreams.find(stream => String(stream.index) === selectedVal);
    if (!targetStream?.codec || !checkAudioCodecSupport(targetStream.codec)) return false;

    let nextURL: URL;
    try {
      nextURL = new URL(this.rawSourceURL, location.origin);
    } catch {
      return false;
    }
    const nextParam = selectedVal === '' || targetStream.index === defaultStream?.index ? '' : String(targetStream.index);
    if (nextParam) nextURL.searchParams.set('audio', nextParam);
    else nextURL.searchParams.delete('audio');

    if (nextParam === this.activeNativeAudioParam) {
      this.renderBadges();
      if (notify) {
        const label = $('audio').selectedOptions[0]?.textContent || t('Original audio');
        this.flashHUD(label);
      }
      return true;
    }

    const rawPos = this.playbackTime() || this.pendingResume || 0;
    const dur = this.contentDuration();
    const resumePos = rawPos >= 0.05 ? (dur > 1.2 ? Math.min(rawPos, dur - 1.05) : rawPos) : 0;
    const wasPlaying = !this.media.paused() || this.autoplayRequested;
    const rate = this.media.playbackRate() || 1;
    const volume = this.media.volume();
    const muted = this.media.muted();

    this.clearNativeAudioSwitchTimer();
    this.activeNativeAudioParam = nextParam;
    this.healthCheckAnchorTime = null;
    this.decodedFrame = null;
    this.gpu.resetForSourceChange();
    this.pendingResume = resumePos;
    this.autoplayRequested = wasPlaying;
    this.clearCaptions(false);
    this.media.src(this.sourceType ? { src: nextURL.href, type: this.sourceType } : nextURL.href);
    this.attachCaptions();
    this.media.load();
    this.media.playbackRate(rate);
    this.media.volume(volume);
    this.media.muted(muted);
    if (this.getState().Media?.Available) {
      const generation = this.generation;
      this.nativeAudioSwitchTimer = setTimeout(() => {
        this.nativeAudioSwitchTimer = undefined;
        if (generation !== this.generation || !this.path || this.compatible || this.preparing) return;
        if (this.pendingResume > 0 || this.media.seeking() || this.media.readyState() < 2) {
          console.warn('[player] native audio switch stalled; falling back to lossless remux');
          this.reportPlaybackDiagnostic('auto-remux', 'native-audio-switch-timeout');
          this.containerAutoRemuxed = true;
          void this.prepare('auto');
        }
      }, 8000);
    }
    this.renderBadges();
    if (notify) {
      const label = $('audio').selectedOptions[0]?.textContent || t('Original audio');
      this.flashHUD(label);
    }
    return true;
  }

  private bindGestureAndDropHandlers(root: HTMLElement): void {
    let startX = 0;
    let startY = 0;
    let vrDragActive = false;
    let vrMoved = false;
    let vrBaseYaw = 0;
    let vrBasePitch = 0;
    const isInteractiveTarget = (target: EventTarget | null): boolean =>
      target instanceof HTMLElement && Boolean(target.closest(
        '.vjs-control-bar, .player-heading, #player-studio, #player-shortcuts, #player-online-subtitles, #player-skip-chapter, #player-up-next, button, a, input, select, label',
      ));

    root.addEventListener('pointerdown', event => {
      if (!this.path || this.panel.hidden || this.panel.classList.contains('audio-only')) return;
      if (event.pointerType === 'mouse' && event.button !== 0) return;
      if (isInteractiveTarget(event.target)) return;
      startX = event.clientX;
      startY = event.clientY;
      if (this.projectionMode !== 'flat') {
        vrDragActive = true;
        vrMoved = false;
        vrBaseYaw = this.vrYaw;
        vrBasePitch = this.vrPitch;
        root.dataset.vrDragging = 'true';
        return;
      }
      clearTimeout(this.holdTimer);
      if (!this.media.paused()) {
        this.holdTimer = setTimeout(() => {
          if (!this.path || this.media.paused() || this.panel.hidden) return;
          this.holdPrevRate = this.media.playbackRate() || 1;
          this.holdSpeedActive = true;
          if (this.holdPrevRate !== 2) this.suppressRateHUDCount++;
          this.media.playbackRate(2);
          clearTimeout(this.hudTimer);
          $('hud').textContent = t('2.0× Hold speed');
          $('hud').hidden = false;
        }, 420);
      }
    });

    root.addEventListener('pointermove', event => {
      if (vrDragActive && this.projectionMode !== 'flat') {
        const dx = event.clientX - startX;
        const dy = event.clientY - startY;
        if (Math.hypot(dx, dy) > 4) vrMoved = true;
        const rect = root.getBoundingClientRect();
        const scale = this.vrFov / Math.max(240, rect.width || 640);
        let nextYaw = vrBaseYaw - dx * scale;
        if (this.projectionMode === 'vr360') {
          nextYaw = ((nextYaw + 180) % 360 + 360) % 360 - 180;
        } else {
          nextYaw = Math.max(-90, Math.min(90, nextYaw));
        }
        const nextPitch = Math.max(-85, Math.min(85, vrBasePitch + dy * scale));
        this.vrYaw = Math.round(nextYaw * 100) / 100;
        this.vrPitch = Math.round(nextPitch * 100) / 100;
        this.applyVideoVisuals();
        return;
      }
      if (!this.holdTimer) return;
      if (Math.hypot(event.clientX - startX, event.clientY - startY) > 18) {
        clearTimeout(this.holdTimer);
        this.holdTimer = undefined;
      }
    }, { passive: true });

    root.addEventListener('wheel', event => {
      if (this.projectionMode === 'flat' || this.panel.hidden || isInteractiveTarget(event.target)) return;
      event.preventDefault();
      const delta = event.deltaY > 0 ? 5 : -5;
      this.vrFov = Math.max(40, Math.min(120, this.vrFov + delta));
      this.applyVideoVisuals();
    }, { passive: false });

    const releasePointer = (event?: PointerEvent): void => {
      if (vrDragActive) {
        vrDragActive = false;
        delete root.dataset.vrDragging;
        if (vrMoved) {
          vrMoved = false;
          this.suppressNextVideoClick = true;
          setTimeout(() => { this.suppressNextVideoClick = false; }, 260);
          return;
        }
      }
      clearTimeout(this.holdTimer);
      this.holdTimer = undefined;
      if (this.holdSpeedActive) {
        this.endPointerHold();
        this.suppressNextVideoClick = true;
        setTimeout(() => { this.suppressNextVideoClick = false; }, 260);
        return;
      }
      if (event && event.pointerType === 'touch' && !isInteractiveTarget(event.target) && this.canSeek()) {
        const rect = root.getBoundingClientRect();
        if (rect.width > 0) {
          const rel = (event.clientX - rect.left) / rect.width;
          const side: -1 | 0 | 1 = rel <= 0.32 ? -1 : rel >= 0.68 ? 1 : 0;
          const now = Date.now();
          if (side !== 0 && side === this.lastTouchTapSide && now - this.lastTouchTapTime <= 300) {
            this.lastTouchTapTime = 0;
            this.lastTouchTapSide = 0;
            const jump = side * this.seekSeconds() * 2;
            void this.safely(() => {
              this.seek(this.playbackTime() + jump);
              this.triggerActionFeedback(jump < 0 ? 'seek-back' : 'seek-forward', `${jump > 0 ? '+' : ''}${jump}s`);
            });
            return;
          }
          this.lastTouchTapTime = now;
          this.lastTouchTapSide = side;
        }
      }
    };

    root.addEventListener('pointerup', event => releasePointer(event));
    root.addEventListener('pointercancel', () => releasePointer());
    root.addEventListener('pointerleave', () => {
      if (vrDragActive) {
        vrDragActive = false;
        delete root.dataset.vrDragging;
      }
      if (this.holdTimer && !this.holdSpeedActive) {
        clearTimeout(this.holdTimer);
        this.holdTimer = undefined;
      }
    });
    root.addEventListener('click', event => {
      if (this.suppressNextVideoClick) {
        this.suppressNextVideoClick = false;
        event.preventDefault();
        event.stopPropagation();
      }
    }, true);

    const hasSubtitleFile = (dt: DataTransfer | null): boolean =>
      Boolean(dt && Array.from(dt.types).includes('Files'));

    this.panel.addEventListener('dragover', event => {
      if (!this.path || this.panel.classList.contains('audio-only') || !hasSubtitleFile(event.dataTransfer)) return;
      event.preventDefault();
      this.panel.classList.add('subtitle-drop-target');
    });
    this.panel.addEventListener('dragleave', event => {
      if (event.relatedTarget instanceof Node && this.panel.contains(event.relatedTarget)) return;
      this.panel.classList.remove('subtitle-drop-target');
    });
    this.panel.addEventListener('drop', event => {
      this.panel.classList.remove('subtitle-drop-target');
      if (!this.path || this.panel.classList.contains('audio-only')) return;
      const file = Array.from(event.dataTransfer?.files || []).find(f => /\.(srt|vtt|ass|ssa|sup)$/i.test(f.name));
      if (!file) return;
      event.preventDefault();
      event.stopPropagation();
      void this.addCaption(file);
    });
  }

  private endPointerHold(): void {
    clearTimeout(this.holdTimer);
    this.holdTimer = undefined;
    if (!this.holdSpeedActive) return;
    this.holdSpeedActive = false;
    if (this.media.playbackRate() !== this.holdPrevRate) this.suppressRateHUDCount++;
    this.media.playbackRate(this.holdPrevRate);
    $('hud').hidden = true;
  }

  private skipIntroSeconds(): number {
    const raw = this.storage(() => localStorage.getItem('cloud-torrent:intro-skip'));
    const parsed = raw ? Number(raw) : NaN;
    return Number.isFinite(parsed) && parsed >= 10 && parsed <= 300 ? Math.round(parsed) : 85;
  }

  skipIntro(): void {
    if (this.panel.classList.contains('audio-only')) return;
    const now = this.playbackTime();
    const skippable = this.chapters.find(ch =>
      (ch.kind === 'intro' || ch.kind === 'recap') && now >= ch.start && now < ch.end - 1.5);
    if (skippable) {
      this.seek(skippable.end);
      this.triggerActionFeedback('seek-forward', skippable.kind === 'recap' ? t('Skipped recap') : t('Skipped intro'));
      return;
    }
    const delta = this.skipIntroSeconds();
    this.seek(now + delta);
    this.triggerActionFeedback('seek-forward', `+${delta}s`);
  }

  showAirPlayPicker(): void {
    const el = this.techVideo as HTMLVideoElement & { webkitShowPlaybackTargetPicker?: () => void };
    if (typeof el.webkitShowPlaybackTargetPicker === 'function') {
      try {
        el.webkitShowPlaybackTargetPicker();
      } catch {
        this.status(t('AirPlay is unavailable on this device.'), 'warning');
      }
    } else {
      this.status(t('AirPlay is unavailable on this device.'), 'warning');
    }
  }

  async togglePiP(): Promise<void> {
    if (this.panel.classList.contains('audio-only')) return;
    if (document.pictureInPictureElement) {
      try {
        await document.exitPictureInPicture();
        this.flashHUD(t('Exited Picture in Picture'));
      } catch { /* ignore */ }
      return;
    }
    const el = this.techVideo;
    if (!document.pictureInPictureEnabled || typeof el.requestPictureInPicture !== 'function') {
      this.status(t('Picture in Picture is not supported in this browser.'), 'warning');
      return;
    }
    const lockPiP = (): void => {
      el.setAttribute('disablepictureinpicture', '');
      el.disablePictureInPicture = true;
    };
    el.removeAttribute('disablepictureinpicture');
    el.disablePictureInPicture = false;
    el.addEventListener('leavepictureinpicture', lockPiP, { once: true });
    try {
      await el.requestPictureInPicture();
      this.flashHUD(t('Picture in Picture'));
    } catch {
      el.removeEventListener('leavepictureinpicture', lockPiP);
      lockPiP();
      this.status(t('Picture in Picture is not supported in this browser.'), 'warning');
    }
  }

  captureScreenshot(): void {
    const el = this.techVideo;
    if (this.panel.classList.contains('audio-only') || !el.videoWidth || !el.videoHeight) {
      this.status(t('Video frame is not ready to capture yet.'), 'warning');
      return;
    }
    const stamp = timeLabel(this.playbackTime()).replace(/:/g, '-');
    const base = ($('title').textContent || 'frame').replace(/[^\w\u4e00-\u9fa5.-]+/g, '_').replace(/^_+|_+$/g, '') || 'frame';
    const saveBlob = (blob: Blob | null): void => {
      if (!blob) return;
      const url = URL.createObjectURL(blob);
      const link = element('a', { href: url, download: `${base}-${stamp}.png` });
      document.body.append(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 2000);
      this.flashHUD(t('Frame captured'));
    };
    if (this.gpu.captureProcessedBlob(saveBlob)) return;
    const canvas = document.createElement('canvas');
    canvas.width = el.videoWidth;
    canvas.height = el.videoHeight;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.drawImage(el, 0, 0, canvas.width, canvas.height);
    canvas.toBlob(saveBlob, 'image/png');
  }

  cycleABLoop(): void {
    const now = this.playbackTime();
    const btn = $('ab-loop');
    if (this.loopA === null) {
      this.loopA = now;
      this.loopB = null;
      btn.textContent = `A: ${timeLabel(now)} → B`;
      btn.classList.add('active');
      this.updateLoopBar();
      this.flashHUD(`Loop A · ${timeLabel(now)}`);
      return;
    }
    if (this.loopB === null && now > this.loopA + 0.4) {
      this.loopB = now;
      btn.textContent = `${timeLabel(this.loopA)}–${timeLabel(now)} ×`;
      btn.classList.add('active');
      this.updateLoopBar();
      this.flashHUD(`Loop ${timeLabel(this.loopA)} → ${timeLabel(now)}`);
      return;
    }
    this.clearABLoop(true);
  }

  private clearABLoop(notify = false): void {
    this.loopA = null;
    this.loopB = null;
    $('ab-loop').textContent = t('Loop A–B');
    $('ab-loop').classList.remove('active');
    this.updateLoopBar();
    if (notify) this.flashHUD(t('Loop cleared'));
  }

  private updateLoopBar(): void {
    const duration = this.effectiveDuration();
    if (this.loopA === null || !duration || duration <= 0) {
      this.loopBarEl.hidden = true;
      return;
    }
    const startPct = Math.max(0, Math.min(100, (this.loopA / duration) * 100));
    const endPct = this.loopB !== null ? Math.max(startPct + 0.5, Math.min(100, (this.loopB / duration) * 100)) : Math.min(100, startPct + 0.8);
    this.loopBarEl.style.left = `${startPct}%`;
    this.loopBarEl.style.width = `${endPct - startPct}%`;
    this.loopBarEl.hidden = false;
  }

  renderExternalLinks(): void {
    const host = $('external-links');
    if (!this.rawSourceURL) { host.replaceChildren(); return; }
    const absURL = new URL(this.rawSourceURL, location.origin).href;
    const m3uHref = this.itemId
      ? `/api/media-library/${encodeURIComponent(this.itemId)}/playlist.m3u?scope=series`
      : `data:audio/x-mpegurl;charset=utf-8,${encodeURIComponent(`#EXTM3U\n#EXTINF:-1,${$('title').textContent || 'Stream'}\n${absURL}\n`)}`;
    const iina = element('a', { class: 'button small secondary', href: `iina://weblink?url=${encodeURIComponent(absURL)}` }, 'IINA');
    const vlc = element('a', { class: 'button small secondary', href: `vlc://${absURL}` }, 'VLC');
    const pot = element('a', { class: 'button small secondary', href: `potplayer://${absURL}` }, 'PotPlayer');
    const m3u = element('a', { class: 'button small secondary', href: m3uHref, download: this.itemId ? undefined : 'stream.m3u' }, '.m3u');
    const copy = element('button', { type: 'button', class: 'small secondary' }, t('Copy stream URL'));
    copy.addEventListener('click', () => {
      void navigator.clipboard?.writeText(absURL).then(() => this.flashHUD(t('Stream URL copied')));
    });
    host.replaceChildren(iina, vlc, pot, m3u, copy);
  }

  private toggleSubtitlesQuick(): void {
    const select = $('subtitle');
    if (select.options.length <= 1) {
      this.showOnlineSubtitles(true);
      return;
    }
    if (this.selectedSubtitle) {
      this.lastNonEmptySubtitle = this.selectedSubtitle;
      void this.selectSubtitle('');
      this.flashHUD(t('Subtitles off'));
      return;
    }
    const restore = this.lastNonEmptySubtitle && [...select.options].some(o => o.value === this.lastNonEmptySubtitle && !o.disabled)
      ? this.lastNonEmptySubtitle
      : [...select.options].find(o => o.value !== '' && !o.disabled)?.value || '';
    if (restore) {
      void this.selectSubtitle(restore);
      const opt = [...select.options].find(o => o.value === restore);
      this.flashHUD(opt?.textContent || t('Subtitles on'));
    }
  }

  adjustSubtitleOffset(delta: number): void {
    this.subtitleOffset = Math.round(Math.max(-30, Math.min(30, this.subtitleOffset + delta)) * 10) / 10;
    this.updateSubtitleOffsetUI(true);
  }

  resetSubtitleOffset(notify = false): void {
    this.subtitleOffset = 0;
    this.updateSubtitleOffsetUI(notify);
  }

  private updateSubtitleOffsetUI(notify = false): void {
    const formatted = `${this.subtitleOffset > 0 ? '+' : ''}${this.subtitleOffset.toFixed(1)}s`;
    $('sub-offset-value').textContent = formatted;
    this.applyCueOffsets();
    this.refreshTextTrackDisplay();
    this.updateBitmapCaptions();
    this.updateSecondaryCaptions();
    if (notify) this.flashHUD(t`Subtitle sync ${formatted}`);
  }

  private refreshTextTrackDisplay(): void {
    this.media.refreshTextTrackDisplay();
    this.media.trigger('texttrackchange');
  }

  private tagActiveCuePositions(): void {
    const tracks = this.media.textTracks();
    for (let i = 0; i < tracks.length; i++) {
      const track = tracks[i];
      if (!track || track.mode !== 'showing') continue;
      const activeCues = track.activeCues;
      if (!activeCues) continue;
      for (let j = 0; j < activeCues.length; j++) {
        const cue = activeCues[j] as TextTrackCue & { line?: number | string; snapToLines?: boolean; displayState?: HTMLElement };
        const el = cue?.displayState;
        if (!(el instanceof HTMLElement)) continue;
        if (el.style.font) el.style.font = '';
        if (isTopAlignedCue(cue)) el.setAttribute('data-cue-top', '1');
        else el.removeAttribute('data-cue-top');
      }
    }
    this.syncSecondaryCaptionGap();
  }

  private syncSecondaryCaptionGap(): void {
    const root = this.media.el();
    const fallbackGap = this.subtitleLayout?.secondaryGap ?? 48;
    const bottomCues = root.querySelectorAll<HTMLElement>('.vjs-text-track-display .vjs-text-track-cue:not([data-cue-top="1"])');
    if (bottomCues.length === 0) {
      const pgsHeight = !$('bitmap-captions').hidden ? this.pgs.bottomCueHeightCssPx : 0;
      const gap = pgsHeight > 0 ? Math.max(fallbackGap, Math.ceil(pgsHeight) + 10) : 0;
      root.style.setProperty('--subtitle-secondary-gap', `${gap}px`);
      return;
    }
    let measured = 0;
    for (const cueEl of bottomCues) {
      const h = cueEl.getBoundingClientRect().height || cueEl.offsetHeight || 0;
      if (h > 0) measured += h;
    }
    const gap = measured > 0
      ? Math.max(fallbackGap, Math.ceil(measured) + 10)
      : fallbackGap;
    root.style.setProperty('--subtitle-secondary-gap', `${gap}px`);
  }

  private applyCueOffsets(): void {
    const shift = this.subtitleOffset - (this.compatible ? this.hlsStartOffset : 0);
    const tracks = this.media.textTracks();
    for (let i = 0; i < tracks.length; i++) {
      const track = tracks[i];
      const cues = track?.cues;
      if (!cues) continue;
      for (let j = 0; j < cues.length; j++) {
        const cue = cues[j];
        if (!cue) continue;
        let base = this.cueBaseTimes.get(cue);
        if (!base) {
          base = { start: cue.startTime, end: cue.endTime };
          this.cueBaseTimes.set(cue, base);
        }
        const shiftedEnd = base.end + shift;
        const nextStart = shiftedEnd <= 0 ? 0 : Math.max(0, base.start + shift);
        const nextEnd = shiftedEnd <= 0 ? 0 : Math.max(nextStart + 0.1, shiftedEnd);
        if (Math.abs(cue.startTime - nextStart) > 0.005) cue.startTime = nextStart;
        if (Math.abs(cue.endTime - nextEnd) > 0.005) cue.endTime = nextEnd;
      }
    }
  }

  private loadSubtitleStyle(): void {
    const raw = this.storage(() => localStorage.getItem(SUBTITLE_STYLE_KEY));
    if (!raw) return;
    try {
      const parsed = JSON.parse(raw) as Partial<SubtitleStyle>;
      if (parsed.size && ['small', 'normal', 'large', 'xlarge'].includes(parsed.size)) this.subtitleStyle.size = parsed.size;
      if (parsed.lift === 'auto' || (typeof parsed.lift === 'number' && [0, 36, 76].includes(parsed.lift))) {
        this.subtitleStyle.lift = parsed.lift;
      }
      if (parsed.bg && ['dim', 'outline', 'solid', 'yellow'].includes(parsed.bg)) {
        this.subtitleStyle.bg = parsed.bg;
      }
    } catch { /* ignore invalid json */ }
  }

  private saveAndApplySubtitleStyle(): void {
    this.storage(() => localStorage.setItem(SUBTITLE_STYLE_KEY, JSON.stringify(this.subtitleStyle)));
    this.applySubtitleStyle();
  }

  private applySubtitleStyle(): void {
    const root = this.media.el();
    const transparentBg = this.subtitleStyle.bg === 'outline' || this.subtitleStyle.bg === 'yellow';
    root.dataset.subBg = this.subtitleStyle.bg;
    root.style.setProperty('--subtitle-fg', this.subtitleStyle.bg === 'yellow' ? 'var(--subtitle-yellow)' : 'var(--subtitle-color)');
    root.style.setProperty('--subtitle-bg',
      transparentBg ? 'var(--subtitle-bg-clear)' :
      this.subtitleStyle.bg === 'solid' ? 'var(--subtitle-bg-solid)' : 'var(--subtitle-bg-dim)');
    root.style.setProperty('--subtitle-shadow',
      transparentBg ? 'var(--shadow-subtitle-outline)' : 'var(--shadow-text)');
    this.pgs.setScale(this.subtitleStyle.size);
    this.updateSubtitleLayout();
    this.updateSubtitleTypography();
    this.syncPillGroup($('sub-size-group'), 'subSize', this.subtitleStyle.size);
    this.syncPillGroup($('sub-lift-group'), 'subLift', String(this.subtitleStyle.lift));
    this.syncPillGroup($('sub-bg-group'), 'subBg', this.subtitleStyle.bg);
  }

  private updateSubtitleLayout(): void {
    const root = this.media.el();
    const rect = root.getBoundingClientRect();
    const cw = rect.width || root.clientWidth || 0;
    const ch = rect.height || root.clientHeight || 0;
    const el = this.techVideo;
    const vw = el.videoWidth || this.videoStream?.width || 0;
    const vh = el.videoHeight || this.videoStream?.height || 0;
    const quarterTurn = this.rotation === 90 || this.rotation === 270;
    const isFullscreen = document.fullscreenElement === root || this.media.isFullscreen();
    const controlBarEl = root.querySelector<HTMLElement>('.vjs-control-bar');
    const controlBarHeight = controlBarEl?.offsetHeight || 56;
    const headingHeight = this.heading.offsetHeight || 64;
    const layout = computeAutoSubtitleLayout({
      containerWidth: cw,
      containerHeight: ch,
      videoWidth: quarterTurn ? vh : vw,
      videoHeight: quarterTurn ? vw : vh,
      aspectMode: this.aspectMode,
      zoomLevel: this.zoomLevel,
      isFullscreen,
      fontSize: this.subtitleStyle.size,
      lift: this.subtitleStyle.lift,
      hasSecondary: Boolean(this.secondarySubtitle && this.secondaryCues.length),
      controlBarHeight,
      headingHeight,
    });
    this.subtitleLayout = layout;
    root.style.setProperty('--text-subtitle', `${layout.fontPx}px`);
    root.style.setProperty('--text-subtitle-secondary', `${layout.secondaryFontPx}px`);
    root.style.setProperty('--subtitle-lift', `${layout.liftPx}px`);
    root.style.setProperty('--subtitle-top-safe', `${layout.topSafe}px`);
    root.style.setProperty('--subtitle-top-safe-controls', `${layout.topSafeControls}px`);
    root.style.setProperty('--subtitle-inline-safe', `${layout.inlineSafe}px`);
    root.style.setProperty('--subtitle-bottom-idle', `${layout.idleBottom}px`);
    root.style.setProperty('--subtitle-bottom-controls', `${layout.controlsBottom}px`);
    root.style.setProperty('--subtitle-bottom-controls-2', `${layout.controls2Bottom}px`);
    this.syncSecondaryCaptionGap();
    this.updateBitmapCaptions();
  }

  private subtitleTrackMeta(value: string, cues: ParsedCue[]): { language?: string; label?: string; sampleText?: string } {
    if (!value) return {};
    const stream = this.subtitleStreams.find(s => String(s.index) === value);
    const sidecar = value.startsWith('sidecar:') ? this.sidecarSubtitles.find(item => `sidecar:${item.id}` === value) : undefined;
    const caption = this.captionTracks.find(item => item.value === value);
    const language = stream?.language || sidecar?.language || '';
    const label = stream ? `${stream.title || ''} ${stream.language || ''}` : (sidecar?.label || caption?.label || this.localPgsLabels.get(value) || '');
    const sampleText = cues.slice(0, 12).map(c => c.text).join(' ');
    return { language, label, sampleText };
  }

  private updateSubtitleTypography(): void {
    const root = this.media.el();
    const primaryMeta = this.subtitleTrackMeta(this.selectedSubtitle, this.primaryCues);
    const primary = subtitleFontProfile(primaryMeta.language, primaryMeta.label, primaryMeta.sampleText);
    root.style.setProperty('--subtitle-font', `var(--font-subtitle-${primary.token})`);
    const trackDisplay = root.querySelector<HTMLElement>('.vjs-text-track-display');
    if (trackDisplay) trackDisplay.lang = primary.lang;

    const secondaryMeta = this.subtitleTrackMeta(this.secondarySubtitle, this.secondaryCues);
    const secondary = subtitleFontProfile(secondaryMeta.language, secondaryMeta.label, secondaryMeta.sampleText);
    root.style.setProperty('--subtitle-secondary-font', `var(--font-subtitle-${secondary.token})`);
    $('secondary-captions').lang = secondary.lang;
  }

  private syncPillGroup(container: HTMLElement, dataKey: string, activeVal: string): void {
    for (const btn of container.querySelectorAll<HTMLButtonElement>('button')) {
      const match = btn.dataset[dataKey] === activeVal;
      btn.classList.toggle('active', match);
      btn.setAttribute('aria-pressed', String(match));
    }
  }

  private effectiveDuration(): number {
    const d = this.media.duration();
    const nativeDur = d != null && Number.isFinite(d) && d > 0 ? d : 0;
    if (this.compatible && (this.sourceDuration ?? 0) > 0) {
      return Math.max(nativeDur, this.sourceDuration!);
    }
    return nativeDur > 0 ? nativeDur : (this.sourceDuration || 0);
  }

  private contentDuration(): number {
    return Math.max(this.effectiveDuration(), this.sourceDuration || 0);
  }

  private bookmarkStorageMap(): Record<string, PlayerBookmark[]> {
    const raw = this.storage(() => localStorage.getItem(BOOKMARKS_STORAGE_KEY));
    if (!raw) return {};
    try {
      const parsed = JSON.parse(raw) as Record<string, PlayerBookmark[]>;
      return parsed && typeof parsed === 'object' ? parsed : {};
    } catch {
      return {};
    }
  }

  private currentBookmarks(): PlayerBookmark[] {
    if (!this.path) return [];
    const list = this.bookmarkStorageMap()[this.path];
    return Array.isArray(list) ? list : [];
  }

  private saveCurrentBookmarks(items: PlayerBookmark[]): void {
    if (!this.path) return;
    const all = this.bookmarkStorageMap();
    if (items.length) all[this.path] = items;
    else delete all[this.path];
    this.storage(() => localStorage.setItem(BOOKMARKS_STORAGE_KEY, JSON.stringify(all)));
  }

  addBookmark(notify = false): void {
    if (!this.path || this.panel.classList.contains('audio-only')) return;
    const now = Math.max(0, Math.round(this.playbackTime() * 10) / 10);
    const items = this.currentBookmarks().filter(b => Math.abs(b.time - now) > 1.2);
    const activeCue = this.primaryCues.find(c => now >= c.start + this.subtitleOffset && now <= c.end + this.subtitleOffset);
    const chapter = this.chapters.find(ch => now >= ch.start && now < ch.end);
    const snippet = activeCue?.text.split('\n')[0]?.slice(0, 42) || chapter?.title || t('Bookmark {0}', items.length + 1);
    items.push({ time: now, label: snippet });
    items.sort((a, b) => a.time - b.time);
    this.saveCurrentBookmarks(items);
    this.renderBookmarks();
    this.renderChapterTicks();
    if (notify) this.flashHUD(`${t('Bookmarked')} · ${timeLabel(now)}`);
  }

  clearBookmarks(notify = false): void {
    if (!this.path) return;
    this.saveCurrentBookmarks([]);
    this.renderBookmarks();
    this.renderChapterTicks();
    if (notify) this.flashHUD(t('Bookmarks cleared'));
  }

  renderBookmarks(): void {
    const items = this.currentBookmarks();
    const listEl = $('bookmarks-list');
    $('bookmark-clear').hidden = items.length === 0;
    if (!items.length) {
      listEl.hidden = true;
      listEl.replaceChildren();
      return;
    }
    listEl.hidden = false;
    listEl.replaceChildren(...items.map((bm, idx) => {
      const jumpBtn = element('button', {
        type: 'button',
        class: 'player-chapter-row',
      },
        element('span', { class: 'player-chapter-time' }, timeLabel(bm.time)),
        element('span', { class: 'player-chapter-title' }, bm.label),
      );
      jumpBtn.addEventListener('click', () => {
        void this.safely(() => {
          this.seek(bm.time, true);
          this.showStudio(false);
          this.flashHUD(bm.label);
        });
      });
      const delBtn = element('button', {
        type: 'button',
        class: 'small secondary',
        'aria-label': t('Remove bookmark'),
      }, '×');
      delBtn.addEventListener('click', () => {
        const next = this.currentBookmarks().filter((_, i) => i !== idx);
        this.saveCurrentBookmarks(next);
        this.renderBookmarks();
        this.renderChapterTicks();
      });
      return element('div', { class: 'player-bookmark-item' }, jumpBtn, delBtn);
    }));
  }

  renderChapters(): void {
    const isVideo = !this.panel.classList.contains('audio-only');
    $('studio-tab-chapters').hidden = !isVideo;
    const list = $('chapters-list');
    this.renderBookmarks();
    if (!isVideo || !this.chapters.length) {
      list.replaceChildren();
      this.renderChapterTicks();
      return;
    }
    list.replaceChildren(...this.chapters.map((ch, idx) => {
      const titleText = ch.title || t('Chapter {0}', idx + 1);
      const badge = ch.kind === 'intro' ? t('Intro') : ch.kind === 'recap' ? t('Recap') : ch.kind === 'credits' ? t('Credits') : '';
      const row = element('button', {
        type: 'button',
        class: 'player-chapter-row',
        'data-chapter-index': String(idx),
      },
        element('span', { class: 'player-chapter-time' }, timeLabel(ch.start)),
        element('span', { class: 'player-chapter-title' }, titleText),
        badge ? element('span', { class: 'player-chapter-kind' }, badge) : '',
      );
      row.addEventListener('click', () => {
        void this.safely(() => {
          this.seek(ch.start, true);
          this.showStudio(false);
          this.flashHUD(titleText);
        });
      });
      return row;
    }));
    this.renderChapterTicks();
  }

  private renderChapterTicks(): void {
    const duration = this.effectiveDuration();
    const bookmarks = this.currentBookmarks();
    if ((!this.chapters.length && !bookmarks.length) || !duration || duration <= 0 || this.panel.classList.contains('audio-only')) {
      this.chapterTicksEl.replaceChildren();
      return;
    }
    const chapterSpans = this.chapters
      .filter(ch => ch.start > 1 && ch.start < duration - 1)
      .map(ch => {
        const tick = element('span', { class: 'player-chapter-tick' });
        tick.style.left = `${(ch.start / duration) * 100}%`;
        return tick;
      });
    const bookmarkSpans = bookmarks
      .filter(bm => bm.time >= 0 && bm.time <= duration)
      .map(bm => {
        const tick = element('span', { class: 'player-bookmark-tick' });
        tick.style.left = `${Math.max(0.5, Math.min(99.5, (bm.time / duration) * 100))}%`;
        return tick;
      });
    this.chapterTicksEl.replaceChildren(...chapterSpans, ...bookmarkSpans);
  }

  private updateTimelineHoverChapter(event: PointerEvent): void {
    const bookmarks = this.currentBookmarks();
    if (!this.chapters.length && !bookmarks.length) return;
    const holder = this.progress.holderEl();
    const tooltip = holder.hasAttribute('data-virtual')
      ? this.progress.el().querySelector<HTMLElement>('.vjs-mouse-display .vjs-virtual-tooltip')
      : this.progress.el().querySelector<HTMLElement>('.vjs-mouse-display .vjs-time-tooltip');
    if (!holder || !tooltip) return;
    const rect = holder.getBoundingClientRect();
    if (rect.width <= 0) return;
    const duration = this.effectiveDuration();
    if (!duration || duration <= 0) return;
    const ratio = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
    const hoverTime = ratio * duration;
    const tol = Math.max(1.5, duration * 0.012);
    const nearBookmark = bookmarks.find(bm => Math.abs(bm.time - hoverTime) <= tol);
    const chapter = this.chapters.find(ch => hoverTime >= ch.start && hoverTime < ch.end);
    const baseTime = timeLabel(hoverTime);
    if (nearBookmark) tooltip.textContent = `${baseTime} · ★ ${nearBookmark.label}`;
    else tooltip.textContent = chapter?.title ? `${baseTime} · ${chapter.title}` : baseTime;
  }

  private updatePlaybackOverlays(): void {
    if (!this.path || this.panel.classList.contains('audio-only')) return;
    const now = this.playbackTime();
    // 1. A-B repeat loop
    if (this.loopA !== null && this.loopB !== null && now >= this.loopB) {
      this.seek(this.loopA);
      return;
    }
    // 2. Skip Intro / Recap pill + active chapter/cue highlight
    const skippable = this.chapters.find(ch =>
      (ch.kind === 'intro' || ch.kind === 'recap') && now >= ch.start && now < ch.end - 1.5);
    const skipBtn = $('skip-chapter');
    if (skippable) {
      skipBtn.textContent = skippable.kind === 'recap' ? t('Skip recap →') : t('Skip intro →');
      skipBtn.dataset.skipTo = String(skippable.end);
      skipBtn.hidden = false;
    } else {
      skipBtn.hidden = true;
    }
    if (!$('studio').hidden && this.studioTab === 'chapters' && this.chapters.length) {
      const activeIdx = this.chapters.findIndex(ch => now >= ch.start && now < ch.end);
      for (const row of $('chapters-list').querySelectorAll<HTMLElement>('[data-chapter-index]')) {
        row.classList.toggle('active', Number(row.dataset.chapterIndex) === activeIdx);
      }
    }
    if (!$('studio').hidden && this.studioTab === 'subtitles' && this.primaryCues.length) {
      const activeCueIdx = this.primaryCues.findIndex(c => now >= c.start + this.subtitleOffset && now <= c.end + this.subtitleOffset);
      let activeRow: HTMLElement | null = null;
      for (const row of $('cue-list').querySelectorAll<HTMLElement>('[data-cue-index]')) {
        const isMatch = Number(row.dataset.cueIndex) === activeCueIdx;
        row.classList.toggle('active', isMatch);
        if (isMatch) activeRow = row;
      }
      if (activeCueIdx >= 0 && activeCueIdx !== this.lastHighlightedCueIdx && activeRow && document.activeElement !== $('cue-search')) {
        this.lastHighlightedCueIdx = activeCueIdx;
        activeRow.scrollIntoView({ block: 'nearest' });
      }
    }
    // 3. Up Next episode card in final 15s of playlist items
    const duration = this.contentDuration();
    const endKnown = !this.compatible || this.job?.status === 'complete' || (this.sourceDuration ?? 0) > 0;
    const nextIdx = this.playlist.indexOf(this.path) + 1;
    const nextKey = nextIdx > 0 && nextIdx < this.playlist.length ? this.playlist[nextIdx] : '';
    if (this.endMode === 'next' && !this.upNextDismissed && nextKey && endKnown && duration > 30 && duration - now <= 15 && duration - now > 0.4) {
      const nextLabel = this.playlistTitles[nextKey] || nextKey.replace(/^item:/, '').split('/').pop() || nextKey;
      const remaining = Math.max(1, Math.ceil(duration - now));
      const pct = Math.max(0, Math.min(100, ((15 - (duration - now)) / 15) * 100));
      $('up-next-kicker').textContent = t`Up next in ${remaining}s`;
      $('up-next-title').textContent = nextLabel;
      $('up-next-fill').style.width = `${pct.toFixed(1)}%`;
      $('up-next').hidden = false;
    } else {
      $('up-next').hidden = true;
    }
  }

  private sidecarLabel(sidecar: SidecarSubtitle): string {
    const lang = mediaLanguageName(sidecar.language);
    if (lang && !sidecar.label.toLowerCase().includes(lang.toLowerCase())) {
      return `${lang} · ${sidecar.label}`;
    }
    return sidecar.label;
  }

  private renderOnlineSubtitleResults(): void {
    const resultsNode = $('online-subtitles-results');
    resultsNode.replaceChildren(...this.onlineSubtitleResults.map(item => {
      const value = `online:${item.id}`;
      const loaded = this.captionTracks.some(track => track.value === value);
      const active = this.selectedSubtitle === value;
      const loading = this.onlineSubtitleLoading === item.id;
      const saving = this.onlineSubtitleSaving === item.id;
      const saved = this.onlineSubtitleSaved.has(item.id);
      const meta = [
        item.language || item.langCode,
        item.format ? item.format.toUpperCase() : '',
        item.provider || '',
        item.hashMatched ? t('Exact file match') : '',
        item.downloads ? t`${item.downloads} downloads` : '',
      ].filter(Boolean).join(' · ');
      const busy = Boolean(this.onlineSubtitleLoading || this.onlineSubtitleSaving);
      const btn = element('button', {
        type: 'button',
        class: 'small secondary',
        disabled: busy || active,
      }, active ? t('In use') : loading ? t('Loading…') : loaded ? t('Use') : t('Load'));
      btn.addEventListener('click', () => { void this.loadOnlineSubtitle(item); });
      const saveBtn = element('button', {
        type: 'button',
        class: 'small secondary',
        disabled: busy || saved,
        title: t('Save subtitle file next to video'),
      }, saving ? t('Saving…') : saved ? t('Saved') : t('Save'));
      saveBtn.addEventListener('click', () => { void this.saveOnlineSubtitle(item); });
      return element('div', { class: 'player-online-subtitle-row' },
        element('div', { class: 'player-online-subtitle-copy' },
          element('strong', {}, item.name),
          element('span', {}, meta),
        ),
        element('div', { class: 'player-online-subtitle-actions' }, btn, saveBtn),
      );
    }));
  }

  async saveOnlineSubtitle(item: OnlineSubtitleResult): Promise<void> {
    if (!this.path || this.onlineSubtitleSaving || this.onlineSubtitleLoading) return;
    this.onlineSubtitleSaving = item.id;
    this.renderOnlineSubtitleResults();
    const statusNode = $('online-subtitles-status');
    statusNode.hidden = false;
    statusNode.textContent = t('Saving subtitle next to video…');
    try {
      const response = await request('/api/subtitles/save', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          id: item.id,
          itemId: this.itemId || '',
          path: this.path,
          langCode: item.langCode || '',
        }),
        signal: AbortSignal.timeout(25000),
      });
      const data = await response.json() as { fileName?: string };
      this.onlineSubtitleSaved.add(item.id);
      const savedName = data?.fileName || item.name;
      statusNode.hidden = false;
      statusNode.textContent = t`Saved subtitle: ${savedName}`;
      this.status(t`Saved subtitle: ${savedName}`);
    } catch (error) {
      statusNode.hidden = false;
      statusNode.textContent = t`Could not save subtitle: ${errorMessage(error)}`;
    } finally {
      this.onlineSubtitleSaving = '';
      if (this.path) this.renderOnlineSubtitleResults();
    }
  }

  async searchOnlineSubtitles(queryOverride = ''): Promise<void> {
    if (!this.path) return;
    this.onlineSubtitlesController?.abort();
    const controller = new AbortController();
    this.onlineSubtitlesController = controller;
    this.onlineSubtitlesSearched = true;
    const statusNode = $('online-subtitles-status');
    $('online-subtitles-submit').disabled = true;
    statusNode.hidden = false;
    statusNode.textContent = t('Searching online subtitles…');
    try {
      const params = new URLSearchParams(this.itemId ? { itemId: this.itemId } : { path: this.path });
      if (queryOverride) params.set('query', queryOverride);
      const response = await request(`/api/subtitles/search?${params}`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(20000)]),
      });
      const payload = await response.json() as { results?: OnlineSubtitleResult[]; query?: string };
      if (controller.signal.aborted) return;
      const results = Array.isArray(payload?.results) ? payload.results : [];
      if (payload?.query && !$('online-subtitles-query').value.trim()) {
        $('online-subtitles-query').value = payload.query;
      }
      this.onlineSubtitleResults = results;
      this.renderOnlineSubtitleResults();
      statusNode.hidden = results.length > 0;
      statusNode.textContent = results.length ? '' : t('No matching online subtitles found. Try editing the title above.');
    } catch (error) {
      if (controller.signal.aborted) return;
      statusNode.hidden = false;
      statusNode.textContent = t`Online subtitle search failed: ${errorMessage(error)}`;
    } finally {
      if (this.onlineSubtitlesController === controller) {
        this.onlineSubtitlesController = undefined;
        $('online-subtitles-submit').disabled = false;
      }
    }
  }

  async loadOnlineSubtitle(item: OnlineSubtitleResult): Promise<void> {
    if (!this.path || this.onlineSubtitleLoading) return;
    const value = `online:${item.id}`;
    const existing = this.captionTracks.find(track => track.value === value);
    if (existing) {
      await this.selectSubtitle(value);
      this.renderOnlineSubtitleResults();
      this.showOnlineSubtitles(false);
      this.status(t`Online subtitles loaded: ${item.name}`);
      return;
    }
    const generation = this.captionGeneration;
    this.onlineSubtitleDownloadController?.abort();
    const controller = new AbortController();
    this.onlineSubtitleDownloadController = controller;
    this.onlineSubtitleLoading = item.id;
    this.renderOnlineSubtitleResults();
    const statusNode = $('online-subtitles-status');
    statusNode.hidden = false;
    statusNode.textContent = t('Downloading subtitle…');
    try {
      const response = await request(`/api/subtitles/download?id=${encodeURIComponent(item.id)}`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(25000)]),
      });
      const text = await response.text();
      if (controller.signal.aborted || generation !== this.captionGeneration || !this.path) return;
      if (!text.trimStart().startsWith('WEBVTT') || new Blob([text]).size > 5 * 1024 * 1024) {
        throw new Error(t('The server returned invalid or oversized subtitles.'));
      }
      const url = URL.createObjectURL(new Blob([text], { type: 'text/vtt' }));
      this.captionURLs.push(url);
      const label = [item.language || item.langCode, item.name].filter(Boolean).join(' · ');
      this.captionTexts.set(value, text);
      this.captionTracks.push({ value, label, url, element: null });
      await this.selectSubtitle(value, true);
      this.showOnlineSubtitles(false);
      if (!this.preparing && this.selectedSubtitle === value) {
        this.status(t`Online subtitles loaded: ${item.name}`);
      }
    } catch (error) {
      if (controller.signal.aborted) return;
      statusNode.hidden = false;
      statusNode.textContent = t`Could not download subtitle: ${errorMessage(error)}`;
    } finally {
      if (this.onlineSubtitleDownloadController === controller) {
        this.onlineSubtitleDownloadController = undefined;
      }
      this.onlineSubtitleLoading = '';
      if (this.path) this.renderOnlineSubtitleResults();
    }
  }

  seek(position: number, allowServerSeek = false): void {
    if (!this.canSeek() || Number.isNaN(position)) throw new Error(t('seeking is not available yet'));
    if (this.compatible) {
      const fullDuration = this.contentDuration();
      const clampedContent = fullDuration > 0
        ? Math.max(0, Math.min(fullDuration - 0.5, position))
        : Math.max(0, position);
      const localTarget = clampedContent - this.hlsStartOffset;
      const ranges = this.media.seekable();
      const insideConverted = localTarget >= -0.25 && Array.from({ length: ranges.length }, (_, i) =>
        localTarget >= ranges.start(i) - 0.25 && localTarget <= ranges.end(i) + 0.25).some(Boolean);
      if (insideConverted) {
        const bounded = Math.max(ranges.start(0), Math.min(ranges.end(ranges.length - 1), Math.max(0, localTarget)));
        this.cancelResume();
        this.media.currentTime(bounded);
        this.media.syncVirtualTimelineUI();
        return;
      }
      if ((allowServerSeek || localTarget < -0.25 || !ranges.length) && !this.streamMode && (this.sourceDuration ?? 0) > 0) {
        this.cancelResume();
        const mode: 'auto' | 'transcode' = this.job && !this.job.directVideo ? 'transcode' : 'auto';
        void this.prepare(mode, clampedContent);
        return;
      }
      if (ranges.length) {
        const bounded = Math.max(ranges.start(0), Math.min(ranges.end(ranges.length - 1), Math.max(0, localTarget)));
        this.cancelResume();
        this.media.currentTime(bounded);
        this.media.syncVirtualTimelineUI();
        return;
      }
    }
    const ranges = this.media.seekable();
    if (!ranges.length) throw new Error(t('seeking is not available yet'));
    const bounded = Math.max(ranges.start(0), Math.min(ranges.end(ranges.length - 1), position));
    let closest = bounded, distance = Infinity;
    // Converting streams can expose only part of a file, with gaps.
    for (let index = 0; index < ranges.length; index++) {
      const candidate = Math.max(ranges.start(index), Math.min(ranges.end(index), bounded));
      if (Math.abs(candidate - bounded) < distance) { closest = candidate; distance = Math.abs(candidate - bounded); }
    }
    this.cancelResume(); this.media.currentTime(closest);
  }

  close(restoreFocus = true): void {
    if (this.panel.hidden && !this.path) return;
    if (document.fullscreenElement === this.media.el()) void document.exitFullscreen().catch(() => {});
    else if (this.media.isFullscreen()) void Promise.resolve(this.media.exitFullscreen()).catch(() => {});
    const opener = this.opener;
    this.panel.hidden = true; this.syncHeadingHost(); this.cleanup(); this.onVisibilityChange(false);
    if (!restoreFocus) return;
    const destination = opener?.isConnected && !opener.matches(':disabled') && opener.getClientRects().length ? opener :
      document.querySelector<HTMLElement>('[data-view][aria-current="page"]');
    destination?.focus();
  }

  async closeForDelete(path: string): Promise<void> {
    if (this.path !== path && !this.path?.startsWith(path + '/')) return;
    const jobID = this.job?.id;
    this.close(false); await this.release(jobID);
  }

  storage<T>(callback: () => T): T | undefined {
    try { return callback(); }
    catch (error) {
      if (!this.storageWarned) { console.warn(t('Playback position cannot be saved or restored: browser storage is unavailable.'), error); this.storageWarned = true; }
    }
  }

  autoPlay(): void {
    if (!this.autoplayRequested || this.preparing) return;
    this.autoplayRequested = false;
    const generation = this.generation;
    Promise.resolve(this.media.play()).catch((error: unknown) => {
      if ((error instanceof DOMException && error.name === 'AbortError') || (error instanceof Error && error.name === 'AbortError')) {
        console.debug('[player] autoplay interrupted by load or pause');
        return;
      }
      if (generation === this.generation && !this.preparing) this.status(t`Automatic playback was blocked: ${errorMessage(error)}. Press play in the player to continue.`, 'warning');
    });
  }

  async safely(callback: () => unknown): Promise<void> {
    const previous = $('status').textContent || '', generation = this.generation;
    try {
      await callback();
      if (generation === this.generation && previous.startsWith(t('Playback action unavailable:')) && $('status').textContent === previous) this.status('');
    } catch (error) {
      if (generation === this.generation) this.status(t`Playback action unavailable: ${errorMessage(error)}. Try the player controls or download the original.`, 'warning');
    }
  }

  savePosition(): void {
    const position = this.playbackTime();
    if (!this.path || this.preparing || position < 1 || this.media.ended() || this.pendingResume) return;
    const now = Date.now();
    if (now - this.lastSaved < 2000) return;
    this.lastSaved = now;
    this.storage(() => localStorage.setItem(`cloud-torrent:resume:${this.path}`, String(position)));
    if (now - this.lastServerSaved >= 15000) this.syncServerWatchHistory(false);
  }

  private syncServerWatchHistory(force: boolean): void {
    const position = this.playbackTime();
    if (!this.path || this.preparing || position < 5 || this.media.ended() || this.pendingResume) return;
    const now = Date.now();
    if (!force && now - this.lastServerSaved < 15000) return;
    this.lastServerSaved = now;
    const fullDuration = this.contentDuration();
    const reportDuration = (!this.compatible || this.job?.status === 'complete' || (this.sourceDuration ?? 0) > 0) && fullDuration > 0
      ? fullDuration
      : undefined;
    const persistedSub = this.selectedSubtitle && !this.selectedSubtitle.startsWith('local:') && !this.selectedSubtitle.startsWith('online:')
      ? this.selectedSubtitle
      : undefined;
    const payload: Record<string, unknown> = {
      path: this.itemId ? undefined : this.path,
      itemId: this.itemId || undefined,
      title: $('title').textContent || '',
      position,
      duration: reportDuration,
      subtitleKey: persistedSub,
    };
    if ($('audio').value !== '') payload.audioTrack = Number($('audio').value);
    void fetch('/api/watch-history', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      keepalive: true,
    }).catch(() => {});
  }

  private deleteServerWatchHistory(): void {
    if (!this.path) return;
    const q = this.itemId ? `itemId=${encodeURIComponent(this.itemId)}` : `path=${encodeURIComponent(this.path)}`;
    void fetch(`/api/watch-history?${q}`, { method: 'DELETE', keepalive: true }).catch(() => {});
  }

  applyResume(): void {
    if (!this.pendingResume) return;
    const targetLocal = this.compatible ? Math.max(0, this.pendingResume - this.hlsStartOffset) : this.pendingResume;
    if (this.compatible && this.hlsStartOffset > 0 && targetLocal < 1.5) {
      this.cancelResume();
      return;
    }
    const duration = this.media.duration();
    if (this.media.readyState() < 1 || duration == null || Number.isNaN(duration) || duration <= targetLocal + 1) return;
    const ranges = this.media.seekable();
    if (![...Array(ranges.length).keys()].some(index => ranges.start(index) <= targetLocal && ranges.end(index) >= targetLocal)) return;
    try {
      this.media.currentTime(targetLocal); this.cancelResume();
    } catch (error) {
      if (!this.seekWarned) { console.warn(t('Resume seeking is not yet available; playback will retry when more media is ready.'), error); this.seekWarned = true; }
    }
  }

  private cancelResume(): void {
    this.pendingResume = 0;
    if ($('status').textContent?.startsWith(t('Resuming at '))) this.status('');
  }

  release(id?: string): Promise<boolean> {
    if (!id) return Promise.resolve(true);
    const releasing = this.releasing.get(id);
    if (releasing) return releasing;
    this.pendingReleases.add(id);
    const operation = (async () => {
      try {
        await request(`/api/media/jobs/${encodeURIComponent(id)}`, { method: 'DELETE', keepalive: true, signal: AbortSignal.timeout(12000) });
        this.pendingReleases.delete(id); return true;
      } catch (error) {
        if (errorStatus(error) === 404) { this.pendingReleases.delete(id); return true; }
        const message = t`Could not release the playback conversion: ${errorMessage(error)}. Server capacity may remain occupied. Check the connection, then retry browser conversion to release it.`;
        console.warn(message); this.status(message, 'warning');
        document.dispatchEvent(new CustomEvent('player-notice', { detail: message }));
        return false;
      } finally { this.releasing.delete(id); }
    })();
    this.releasing.set(id, operation);
    return operation;
  }

  private isPgsTrackValue(value: string): boolean {
    if (!value) return false;
    if (this.pgsCueCache.has(value) || this.localPgsLabels.has(value)) return true;
    if (value.startsWith('sidecar:')) {
      const sidecar = this.sidecarSubtitles.find(item => `sidecar:${item.id}` === value);
      return sidecar?.format?.toLowerCase() === 'sup';
    }
    const stream = this.subtitleStreams.find(s => String(s.index) === value);
    const codec = (stream?.codec || '').toLowerCase();
    return codec === 'hdmv_pgs_subtitle' || codec === 'pgssub' || codec.includes('pgs');
  }

  updateBitmapCaptions(): void {
    const prevHeight = this.pgs.bottomCueHeightCssPx;
    if (!this.path || !this.selectedSubtitle || !this.pgsCueCache.has(this.selectedSubtitle) || this.panel.classList.contains('audio-only')) {
      this.pgs.clearScreen();
      if (prevHeight !== 0) this.syncSecondaryCaptionGap();
      return;
    }
    const layout = this.subtitleLayout;
    const root = this.media.el();
    const rect = root.getBoundingClientRect();
    const cw = rect.width || root.clientWidth || 0;
    const ch = rect.height || root.clientHeight || 0;
    const targetNormalFontPx = computeSubtitleFontPx(cw || 1280, ch || 720, 'normal').fontPx;
    const controlsHidden = this.panel.classList.contains('controls-idle') ||
      (root.classList.contains('vjs-user-inactive') && !this.media.paused());
    const twoRowControls = root.getAttribute('data-control-rows') === '2';
    const bottomSafePx = layout
      ? (controlsHidden ? layout.idleBottom : (twoRowControls ? layout.controls2Bottom : layout.controlsBottom))
      : (controlsHidden ? 20 : 84);
    const topSafePx = layout
      ? (controlsHidden ? layout.topSafe : layout.topSafeControls)
      : (controlsHidden ? 12 : 76);
    this.pgs.renderAt(this.playbackTime(), this.techVideo, this.subtitleOffset, {
      bottomSafePx,
      topSafePx,
      liftPx: layout?.liftPx ?? 0,
      targetNormalFontPx,
      normalizePosition: true,
    });
    if (Math.abs(this.pgs.bottomCueHeightCssPx - prevHeight) >= 1) {
      this.syncSecondaryCaptionGap();
    }
  }

  clearCaptions(revoke = true): void {
    for (const caption of this.captionTracks) {
      if (caption.element) this.media.removeRemoteTextTrack(caption.element);
      caption.element = null;
    }
    if (!revoke) return;
    clearTimeout(this.subtitleUpgradeTimer);
    this.subtitleUpgradeTimer = undefined;
    this.subtitleUpgradeController?.abort();
    this.subtitleUpgradeController = undefined;
    this.onlineSubtitleDownloadController?.abort();
    this.onlineSubtitleDownloadController = undefined;
    for (const ctrl of this.subtitleWindowControllers.values()) ctrl.abort();
    this.subtitleWindowControllers.clear();
    this.subtitleWindowLoading.clear();
    this.partialSubtitles.clear();
    this.captionController?.abort();
    this.captionController = undefined;
    this.secondaryCaptionController?.abort();
    this.secondaryCaptionController = undefined;
    this.captionLoading = '';
    this.secondaryCaptionLoading = '';
    this.captionError = '';
    ++this.captionGeneration;
    for (const url of this.captionURLs) URL.revokeObjectURL(url);
    this.captionURLs = []; this.captionTracks = []; this.captionTexts.clear();
    this.pgsCueCache.clear(); this.localPgsLabels.clear(); this.pgs.clear();
    $('caption-upload').value = '';
    this.selectedSubtitle = ''; this.secondarySubtitle = '';
    this.primaryCues = []; this.secondaryCues = []; this.lastHighlightedCueIdx = -1;
    $('secondary-captions').hidden = true;
    $('secondary-captions').replaceChildren();
    $('cue-search').value = '';
    $('cue-browser').hidden = true;
    $('cue-list').replaceChildren();
    this.subtitleStreams = []; this.sidecarSubtitles = [];
    this.nextLocalCaption = 0;
  }

  attachCaptions(): void {
    if (this.preparing) return;
    const tracks = this.media.textTracks();
    for (let index = 0; index < tracks.length; index++) {
      const track = tracks[index];
      if (track && (track.kind === 'subtitles' || track.kind === 'captions')) track.mode = 'disabled';
    }
    for (const caption of this.captionTracks) {
      if (!caption.element) {
        const remote = this.media.addRemoteTextTrack({ kind: 'subtitles', label: caption.label, src: caption.url }, true) as CaptionElement;
        caption.element = remote;
        remote.track.addEventListener('cuechange', () => {
          if (caption.element === remote && this.selectedSubtitle === caption.value) {
            this.applyCueOffsets();
          }
        });
        remote.addEventListener('load', () => {
          if (caption.element !== remote || this.selectedSubtitle !== caption.value) return;
          this.applyCueOffsets();
          this.refreshTextTrackDisplay();
        });
        remote.addEventListener('error', () => {
          if (caption.element !== remote || !this.captionTracks.includes(caption)) return;
          this.media.removeRemoteTextTrack(remote);
          URL.revokeObjectURL(caption.url);
          this.captionURLs = this.captionURLs.filter(url => url !== caption.url);
          this.captionTracks = this.captionTracks.filter(track => track !== caption);
          if (this.selectedSubtitle === caption.value) this.selectedSubtitle = '';
          this.syncSubtitles();
          this.captionError = t('Subtitles could not be displayed. Try the track again or add an SRT/VTT file.');
          this.status(this.captionError, 'warning');
        });
      }
      caption.element.track.mode = this.selectedSubtitle === caption.value ? 'showing' : 'disabled';
      if (this.selectedSubtitle === caption.value) {
        this.lastNonEmptySubtitle = caption.value;
        setTimeout(() => {
          if (this.selectedSubtitle === caption.value) {
            this.applyCueOffsets();
            this.refreshTextTrackDisplay();
          }
        }, 60);
      }
    }
    const pgsCues = this.selectedSubtitle ? this.pgsCueCache.get(this.selectedSubtitle) : undefined;
    if (pgsCues) {
      this.lastNonEmptySubtitle = this.selectedSubtitle;
      this.pgs.setCues(pgsCues);
      this.updateBitmapCaptions();
    } else {
      this.pgs.setCues([]);
    }
    this.applyCueOffsets();
    this.refreshTextTrackDisplay();
  }

  syncSubtitles(): void {
    const select = $('subtitle');
    const secondary = $('secondary-subtitle');
    const supportedStreams = this.subtitleStreams
      .filter(stream => stream.browserCaptions !== false)
      .slice()
      .sort((a, b) => subtitleTrackSortWeight(a) - subtitleTrackSortWeight(b) || a.index - b.index);
    const unsupportedStreams = this.subtitleStreams.filter(stream => stream.browserCaptions === false);
    const sortedSidecars = this.sidecarSubtitles
      .slice()
      .sort((a, b) => subtitleLanguagePriority(`${a.language || ''} ${a.label}`) - subtitleLanguagePriority(`${b.language || ''} ${b.label}`));
    const buildSupportedOptions = (loadingValue: string, textOnly = false): HTMLOptionElement[] => [
      ...sortedSidecars
        .filter(sidecar => !textOnly || sidecar.format?.toLowerCase() !== 'sup')
        .map(sidecar => {
          const value = `sidecar:${sidecar.id}`;
          const base = this.sidecarLabel(sidecar);
          const label = value === loadingValue ? t('{0} (loading…)', base) : base;
          return new Option(label, value);
        }),
      ...supportedStreams
        .filter(stream => !textOnly || !this.isPgsTrackValue(String(stream.index)))
        .map(stream => {
          const label = String(stream.index) === loadingValue ? t('{0} (loading…)', mediaStreamLabel(stream)) : mediaStreamLabel(stream);
          return new Option(label, String(stream.index));
        }),
      ...this.captionTracks
        .filter(caption => caption.value.startsWith('local:') || caption.value.startsWith('online:'))
        .map(caption => new Option(caption.label, caption.value)),
      ...(textOnly ? [] : [...this.localPgsLabels.entries()].map(([val, name]) => new Option(name, val))),
    ];
    select.replaceChildren(new Option(t('Off'), ''),
      ...buildSupportedOptions(this.captionLoading, false),
      ...unsupportedStreams.map(stream => {
        const option = new Option(t('{0} (not supported in browser)', mediaStreamLabel(stream)), String(stream.index));
        option.disabled = true;
        return option;
      }));
    select.value = this.selectedSubtitle;
    select.disabled = select.options.length === 1;
    $('subtitle-option').hidden = this.panel.classList.contains('audio-only') || select.disabled;
    select.dispatchEvent(new Event('custom-select-sync'));

    secondary.replaceChildren(
      new Option(t('Off'), ''),
      ...buildSupportedOptions(this.secondaryCaptionLoading, true).filter(opt => opt.value !== this.selectedSubtitle),
    );
    if (this.secondarySubtitle && this.secondarySubtitle === this.selectedSubtitle) {
      this.secondarySubtitle = '';
      this.secondaryCues = [];
      this.updateSecondaryCaptions();
    }
    secondary.value = [...secondary.options].some(o => o.value === this.secondarySubtitle) ? this.secondarySubtitle : '';
    secondary.disabled = secondary.options.length <= 1;
    secondary.dispatchEvent(new Event('custom-select-sync'));

    this.syncToolStates();
    this.positionMenus();
  }

  private parseSubtitleWindowHeader(raw: string | null): { start: number; end: number } | null {
    if (!raw) return null;
    const match = /^(\d+)-(\d+)$/.exec(raw.trim());
    if (!match) return null;
    const start = Number(match[1]);
    const end = Number(match[2]);
    return Number.isFinite(start) && Number.isFinite(end) && end > start ? { start, end } : null;
  }

  private currentSubtitleAnchorTime(): number {
    const pos = this.playbackTime() || this.pendingResume || 0;
    return Number.isFinite(pos) && pos > 0 ? pos : 0;
  }

  private async fetchSubtitleData(
    value: string,
    signal: AbortSignal,
    options?: { at?: number; cachedOnly?: boolean },
  ): Promise<
    | { kind: 'vtt'; text: string; label: string; complete: boolean; window: { start: number; end: number } | null }
    | { kind: 'pgs'; buffer: ArrayBuffer; label: string; complete: boolean; window: { start: number; end: number } | null }
    | null
  > {
    const stream = this.subtitleStreams.find(s => String(s.index) === value);
    const sidecar = value.startsWith('sidecar:') ? this.sidecarSubtitles.find(item => `sidecar:${item.id}` === value) : undefined;
    if (!this.path || (!stream && !sidecar)) throw new Error(t('This subtitle track cannot be displayed in the browser. Add an SRT/VTT file instead.'));
    const query = new URLSearchParams(this.itemId ? { itemId: this.itemId } : { path: this.path });
    if (this.streamMode) query.set('streamMode', '1');
    const endpoint = sidecar ? '/api/media/sidecar' : '/api/media/subtitles';
    if (sidecar) {
      query.set('file', sidecar.id);
    } else {
      query.set('stream', value);
      if (options?.cachedOnly) {
        query.set('cached', '1');
      } else if (options?.at !== undefined && Number.isFinite(options.at) && options.at >= 0) {
        query.set('at', String(Math.floor(options.at)));
      }
    }
    const response = await request(`${endpoint}?${query}`, {
      signal: AbortSignal.any([signal, AbortSignal.timeout(100000)]),
    });
    if (response.status === 204) return null;
    const label = sidecar ? this.sidecarLabel(sidecar) : mediaStreamLabel(stream!);
    const complete = sidecar ? true : response.headers.get('X-Subtitle-Complete') !== '0';
    const anchor = options?.at ?? 0;
    const contentType = (response.headers.get('Content-Type') || '').toLowerCase();
    const buffer = await response.arrayBuffer();
    const isPgs = contentType.includes('application/x-pgs-sup')
      || (buffer.byteLength >= 2 && new Uint8Array(buffer, 0, 2)[0] === 0x50 && new Uint8Array(buffer, 0, 2)[1] === 0x47);
    const defaultSpan = isPgs ? 180 : 900;
    const window = complete ? null : (this.parseSubtitleWindowHeader(response.headers.get('X-Subtitle-Window')) ?? {
      start: Math.max(0, Math.floor(anchor - 15)),
      end: Math.max(0, Math.floor(anchor + defaultSpan)),
    });
    if (isPgs) {
      if (buffer.byteLength > 32 * 1024 * 1024) {
        throw new Error(t('The server returned invalid or oversized subtitles.'));
      }
      return { kind: 'pgs', buffer, label, complete, window };
    }
    const text = new TextDecoder('utf-8').decode(buffer);
    if (!text.trimStart().startsWith('WEBVTT') || buffer.byteLength > 5 * 1024 * 1024) {
      throw new Error(t('The server returned invalid or oversized subtitles.'));
    }
    return { kind: 'vtt', text, label, complete, window };
  }

  private replacePgsContent(value: string, buffer: ArrayBuffer, win: { start: number; end: number } | null): void {
    let cues: PgsCue[];
    if (this.selectedSubtitle === value) {
      cues = win ? this.pgs.mergeWindowBuffer(buffer, win.start, win.end) : this.pgs.replaceBuffer(buffer);
      this.pgsCueCache.set(value, [...cues]);
      this.updateBitmapCaptions();
    } else {
      cues = parsePgsSup(buffer);
      this.pgsCueCache.set(value, cues);
    }
  }

  private replaceCaptionContent(value: string, text: string): void {
    this.captionTexts.set(value, text);
    const caption = this.captionTracks.find(item => item.value === value);
    if (caption) {
      const nextUrl = URL.createObjectURL(new Blob([text], { type: 'text/vtt' }));
      this.captionURLs.push(nextUrl);
      const prevUrl = caption.url;
      if (caption.element) {
        this.media.removeRemoteTextTrack(caption.element);
        caption.element = null;
      }
      caption.url = nextUrl;
      URL.revokeObjectURL(prevUrl);
      this.captionURLs = this.captionURLs.filter(url => url !== prevUrl);
      this.attachCaptions();
    }
    if (this.selectedSubtitle === value) {
      this.syncPrimaryCuesFromSelected();
    }
    if (this.secondarySubtitle === value) {
      this.secondaryCues = parseWebVttCues(text);
      this.updateSecondaryCaptions();
    }
  }

  private scheduleSubtitleUpgrade(): void {
    if (!this.path || !this.partialSubtitles.size || this.subtitleUpgradeTimer) return;
    const openPath = this.path;
    this.subtitleUpgradeTimer = setTimeout(() => {
      this.subtitleUpgradeTimer = undefined;
      if (!this.path || this.path !== openPath || !this.partialSubtitles.size) return;
      void (async () => {
        for (const value of [...this.partialSubtitles.keys()]) {
          if (!this.path || this.path !== openPath || !this.partialSubtitles.has(value)) break;
          this.subtitleUpgradeController?.abort();
          const controller = new AbortController();
          this.subtitleUpgradeController = controller;
          try {
            const upgraded = await this.fetchSubtitleData(value, controller.signal, { cachedOnly: true });
            if (!upgraded || controller.signal.aborted || this.path !== openPath) continue;
            this.partialSubtitles.delete(value);
            if (upgraded.kind === 'pgs') this.replacePgsContent(value, upgraded.buffer, null);
            else this.replaceCaptionContent(value, upgraded.text);
          } catch {
            // Keep displaying the active window while background extraction completes.
          } finally {
            if (this.subtitleUpgradeController === controller) {
              this.subtitleUpgradeController = undefined;
            }
          }
        }
        if (this.path === openPath && this.partialSubtitles.size) {
          this.scheduleSubtitleUpgrade();
        }
      })();
    }, 3000);
  }

  private refreshSubtitleWindowsForPosition(): void {
    if (!this.path || !this.partialSubtitles.size) return;
    const pos = this.currentSubtitleAnchorTime();
    const openPath = this.path;
    for (const value of [this.selectedSubtitle, this.secondarySubtitle]) {
      if (!value) continue;
      const win = this.partialSubtitles.get(value);
      if (!win || this.subtitleWindowLoading.has(value)) continue;
      const margin = this.isPgsTrackValue(value) ? 20 : 45;
      if (pos >= win.start && pos <= Math.max(win.start, win.end - margin)) continue;
      this.subtitleWindowLoading.add(value);
      this.subtitleWindowControllers.get(value)?.abort();
      const controller = new AbortController();
      this.subtitleWindowControllers.set(value, controller);
      void (async () => {
        try {
          const result = await this.fetchSubtitleData(value, controller.signal, { at: pos });
          if (!result || controller.signal.aborted || this.path !== openPath) return;
          if (result.complete || !result.window) {
            this.partialSubtitles.delete(value);
          } else {
            this.partialSubtitles.set(value, result.window);
            this.scheduleSubtitleUpgrade();
          }
          if (result.kind === 'pgs') this.replacePgsContent(value, result.buffer, result.window);
          else this.replaceCaptionContent(value, result.text);
        } catch {
          // Ignore transient window refresh errors during rapid scrubbing.
        } finally {
          this.subtitleWindowLoading.delete(value);
          if (this.subtitleWindowControllers.get(value) === controller) {
            this.subtitleWindowControllers.delete(value);
          }
          if (this.path === openPath && this.partialSubtitles.has(value) &&
            Math.abs(this.currentSubtitleAnchorTime() - pos) > 5) {
            this.refreshSubtitleWindowsForPosition();
          }
        }
      })();
    }
  }

  private saveTrackPref(): void {
    if (!this.path) return;
    const key = `${TRACK_PREF_PREFIX}${this.path}`;
    const sub = this.selectedSubtitle && !this.selectedSubtitle.startsWith('local:') && !this.selectedSubtitle.startsWith('online:') ? this.selectedSubtitle : '';
    const sec = this.secondarySubtitle && !this.secondarySubtitle.startsWith('local:') && !this.secondarySubtitle.startsWith('online:') ? this.secondarySubtitle : '';
    const aud = $('audio').value;
    if (!sub && !sec && !aud) {
      this.storage(() => localStorage.removeItem(key));
      return;
    }
    this.storage(() => localStorage.setItem(key, JSON.stringify({ subtitle: sub, secondary: sec, audio: aud || undefined })));
  }

  private restoreTrackPref(): void {
    if (!this.path) return;
    const availableSubs = new Set(
      [...$('subtitle').options].filter(opt => opt.value !== '' && !opt.disabled).map(opt => opt.value),
    );
    const availableAudio = new Set(
      [...$('audio').options].filter(opt => opt.value !== '' && !opt.disabled).map(opt => opt.value),
    );
    let desiredSub = '';
    let desiredSec = '';
    let desiredAudio = '';
    let hasLocalAudioPref = false;
    const raw = this.storage(() => localStorage.getItem(`${TRACK_PREF_PREFIX}${this.path}`));
    if (raw) {
      try {
        const parsed = JSON.parse(raw) as { subtitle?: string; secondary?: string; audio?: string };
        if (parsed.subtitle && availableSubs.has(parsed.subtitle)) {
          desiredSub = parsed.subtitle;
        }
        if (parsed.secondary && availableSubs.has(parsed.secondary)) {
          desiredSec = parsed.secondary;
        }
        if (typeof parsed.audio === 'string') {
          hasLocalAudioPref = true;
          if (parsed.audio && availableAudio.has(parsed.audio)) {
            desiredAudio = parsed.audio;
          }
        }
      } catch { /* ignore invalid json */ }
    }
    if (!desiredSub && this.initialSubtitleKey && availableSubs.has(this.initialSubtitleKey)) {
      desiredSub = this.initialSubtitleKey;
    }
    if (!hasLocalAudioPref && this.initialAudioTrack && availableAudio.has(this.initialAudioTrack)) {
      desiredAudio = this.initialAudioTrack;
    }
    if (!this.selectedSubtitle && desiredSub) {
      void this.selectSubtitle(desiredSub, false);
    }
    if (!this.secondarySubtitle && desiredSec && desiredSec !== (desiredSub || this.selectedSubtitle)) {
      void this.selectSecondarySubtitle(desiredSec, false);
    }
    if ($('audio').value === '' && desiredAudio && $('audio').options.length >= 3) {
      $('audio').value = desiredAudio;
      $('audio').dispatchEvent(new Event('custom-select-sync'));
      this.syncToolStates();
      if (!this.preparing && !(this.trySwitchClientAudioTrack(false) || this.trySwitchNativeContainerAudioTrack(false))) {
        if (this.getState().Media?.Available) {
          this.containerAutoRemuxed = true;
          void this.prepare('auto');
        }
      }
    }
  }

  private syncPrimaryCuesFromSelected(): void {
    const vtt = this.selectedSubtitle ? this.captionTexts.get(this.selectedSubtitle) : undefined;
    this.primaryCues = vtt ? parseWebVttCues(vtt) : [];
    this.updateSubtitleTypography();
    this.renderCueBrowser();
  }

  renderCueBrowser(): void {
    const host = $('cue-browser');
    const list = $('cue-list');
    if (!this.primaryCues.length || this.panel.classList.contains('audio-only')) {
      host.hidden = true;
      list.replaceChildren();
      return;
    }
    host.hidden = false;
    const query = $('cue-search').value.trim().toLowerCase();
    const matches: { cue: ParsedCue; idx: number }[] = [];
    for (let i = 0; i < this.primaryCues.length; i++) {
      const cue = this.primaryCues[i];
      if (!query || cue.text.toLowerCase().includes(query)) {
        matches.push({ cue, idx: i });
        if (matches.length >= 160) break;
      }
    }
    if (!matches.length) {
      list.replaceChildren(element('p', { class: 'muted' }, t('No matching subtitle lines.')));
      return;
    }
    list.replaceChildren(...matches.map(({ cue, idx }) => {
      const targetTime = Math.max(0, cue.start + this.subtitleOffset);
      const row = element('button', {
        type: 'button',
        class: 'player-chapter-row',
        'data-cue-index': String(idx),
      },
        element('span', { class: 'player-chapter-time' }, timeLabel(targetTime)),
        element('span', { class: 'player-chapter-title' }, cue.text.replace(/\n+/g, ' ')),
      );
      row.addEventListener('click', () => {
        void this.safely(() => {
          this.seek(targetTime, true);
          this.flashHUD(timeLabel(targetTime));
        });
      });
      return row;
    }));
  }

  async selectSecondarySubtitle(value: string, persist = true): Promise<void> {
    if (!this.path) return;
    if (!value || value === this.selectedSubtitle || this.isPgsTrackValue(value)) {
      this.secondaryCaptionController?.abort();
      this.secondaryCaptionController = undefined;
      this.secondaryCaptionLoading = '';
      this.secondarySubtitle = '';
      this.secondaryCues = [];
      this.syncSubtitles();
      this.updateSubtitleTypography();
      this.updateSubtitleLayout();
      this.updateSecondaryCaptions();
      if (persist) this.saveTrackPref();
      return;
    }
    this.secondarySubtitle = value;
    const cached = this.captionTexts.get(value);
    if (cached) {
      this.secondaryCues = parseWebVttCues(cached);
      this.syncSubtitles();
      this.updateSubtitleTypography();
      this.updateSubtitleLayout();
      this.updateSecondaryCaptions();
      this.refreshSubtitleWindowsForPosition();
      if (persist) this.saveTrackPref();
      return;
    }
    this.secondaryCaptionController?.abort();
    const controller = new AbortController();
    this.secondaryCaptionController = controller;
    this.secondaryCaptionLoading = value;
    this.syncSubtitles();
    try {
      const loaded = await this.fetchSubtitleData(value, controller.signal, { at: this.currentSubtitleAnchorTime() });
      if (!loaded || loaded.kind !== 'vtt' || controller.signal.aborted || this.secondarySubtitle !== value) return;
      const { text, label, complete, window } = loaded;
      this.captionTexts.set(value, text);
      if (!this.captionTracks.some(track => track.value === value)) {
        const url = URL.createObjectURL(new Blob([text], { type: 'text/vtt' }));
        this.captionURLs.push(url);
        this.captionTracks.push({ value, label, url, element: null });
      }
      if (!complete && window) {
        this.partialSubtitles.set(value, window);
        this.scheduleSubtitleUpgrade();
      } else {
        this.partialSubtitles.delete(value);
      }
      this.secondaryCues = parseWebVttCues(text);
      this.updateSubtitleTypography();
      this.updateSubtitleLayout();
      this.updateSecondaryCaptions();
      if (persist) this.saveTrackPref();
    } catch (error) {
      if (controller.signal.aborted) return;
      this.secondarySubtitle = '';
      this.secondaryCues = [];
      this.updateSubtitleTypography();
      this.updateSecondaryCaptions();
      this.status(t`Subtitles could not be loaded: ${errorMessage(error)}. Video playback has not changed.`, 'warning');
    } finally {
      if (this.secondaryCaptionController === controller) {
        this.secondaryCaptionController = undefined;
        this.secondaryCaptionLoading = '';
        this.syncSubtitles();
      }
    }
  }

  updateSecondaryCaptions(): void {
    const box = $('secondary-captions');
    if (!this.path || !this.secondarySubtitle || !this.secondaryCues.length || this.panel.classList.contains('audio-only')) {
      box.hidden = true;
      box.replaceChildren();
      return;
    }
    const now = this.playbackTime();
    const active = this.secondaryCues.filter(c => now >= c.start + this.subtitleOffset && now <= c.end + this.subtitleOffset);
    if (!active.length) {
      box.hidden = true;
      box.replaceChildren();
      return;
    }
    const text = active.map(c => c.text).join('\n');
    box.replaceChildren(element('span', { class: 'player-secondary-captions-box' }, text));
    box.hidden = false;
  }

  async selectSubtitle(value: string, persist = false): Promise<void> {
    if (!this.path) return;
    const stream = this.subtitleStreams.find(stream => String(stream.index) === value);
    const sidecar = value.startsWith('sidecar:') ? this.sidecarSubtitles.find(item => `sidecar:${item.id}` === value) : undefined;
    const isKnownTrack = this.captionTracks.some(caption => caption.value === value) || this.pgsCueCache.has(value);
    if (value && !stream && !sidecar && !isKnownTrack || stream?.browserCaptions === false) {
      this.status(t('This subtitle track cannot be displayed in the browser. Add an SRT/VTT file instead.'), 'warning');
      this.syncSubtitles();
      return;
    }
    const previous = this.selectedSubtitle;
    if (this.captionError && $('status').textContent === this.captionError) this.status('');
    this.captionError = '';
    const generation = ++this.captionGeneration;
    this.captionController?.abort();
    this.captionController = undefined;
    const needsFetch = Boolean((stream || sidecar) && !isKnownTrack);
    this.captionLoading = needsFetch ? value : '';
    this.selectedSubtitle = value;
    if (value && value === this.secondarySubtitle) {
      this.secondaryCaptionController?.abort();
      this.secondaryCaptionController = undefined;
      this.secondaryCaptionLoading = '';
      this.secondarySubtitle = '';
      this.secondaryCues = [];
      this.updateSubtitleLayout();
      this.updateSecondaryCaptions();
    }
    this.syncSubtitles();
    this.attachCaptions();
    if (!needsFetch) {
      this.syncPrimaryCuesFromSelected();
      this.refreshSubtitleWindowsForPosition();
      if (persist) this.saveTrackPref();
      return;
    }
    const controller = new AbortController();
    this.captionController = controller;
    try {
      const loaded = await this.fetchSubtitleData(value, controller.signal, { at: this.currentSubtitleAnchorTime() });
      if (!loaded || controller.signal.aborted || generation !== this.captionGeneration) return;
      if (!completeOrWindow(loaded, value, this.partialSubtitles)) {
        this.scheduleSubtitleUpgrade();
      }
      if (loaded.kind === 'pgs') {
        const cues = this.pgs.replaceBuffer(loaded.buffer);
        this.pgsCueCache.set(value, [...cues]);
      } else if (this.captionTracks.some(track => track.value === value)) {
        this.replaceCaptionContent(value, loaded.text);
      } else {
        const url = URL.createObjectURL(new Blob([loaded.text], { type: 'text/vtt' }));
        this.captionURLs.push(url);
        this.captionTexts.set(value, loaded.text);
        this.captionTracks.push({ value, label: loaded.label, url, element: null });
      }
      this.attachCaptions();
      this.syncPrimaryCuesFromSelected();
      if (persist) this.saveTrackPref();
    } catch (error) {
      if (controller.signal.aborted || generation !== this.captionGeneration) return;
      const canRestore = this.captionTracks.some(caption => caption.value === previous) || this.pgsCueCache.has(previous);
      this.selectedSubtitle = canRestore ? previous : '';
      this.syncSubtitles();
      this.attachCaptions();
      this.syncPrimaryCuesFromSelected();
      this.captionError = t`Subtitles could not be loaded: ${errorMessage(error)}. Video playback has not changed.`;
      this.status(this.captionError, 'warning');
    } finally {
      if (this.captionController === controller) {
        this.captionController = undefined;
        this.captionLoading = '';
        this.syncSubtitles();
      }
    }
  }

  private clearNativeAudioSwitchTimer(): void {
    clearTimeout(this.nativeAudioSwitchTimer);
    this.nativeAudioSwitchTimer = undefined;
  }

  clearMedia(preserveCaptions = false): void {
    clearTimeout(this.jobTimer);
    this.clearNativeAudioSwitchTimer();
    this.activeNativeAudioParam = '';
    this.healthCheckAnchorTime = null;
    this.decodedFrame = null;
    this.gpu.resetForSourceChange();
    if (!preserveCaptions) this.ambilight.stop();
    const preferences = { volume: this.media.volume(), muted: this.media.muted(), rate: this.media.playbackRate() };
    this.media.pause(); this.clearCaptions(!preserveCaptions); this.media.reset();
    this.media.playbackRates(this.playbackRates);
    this.media.volume(preferences.volume); this.media.muted(preferences.muted); this.media.playbackRate(preferences.rate);
  }

  cleanup(): void {
    this.endPointerHold();
    this.panel.classList.remove('subtitle-drop-target');
    this.hideMenus();
    clearInterval(this.telemetryTimer);
    this.telemetryTimer = undefined;
    clearInterval(this.audioMeterTimer);
    this.audioMeterTimer = undefined;
    $('audio-meter-fill').style.width = '0%';
    clearTimeout(this.hudTimer);
    clearTimeout(this.feedbackTimer);
    this.setSleepTimer('0');
    $('hud').hidden = true;
    $('action-feedback').hidden = true;
    $('action-feedback').classList.remove('is-pulsing');
    $('secondary-captions').hidden = true;
    $('secondary-captions').replaceChildren();
    this.pgs.clear();
    $('skip-chapter').hidden = true;
    $('up-next').hidden = true;
    $('badges').hidden = true;
    $('badges').replaceChildren();
    $('studio').hidden = true;
    $('studio-toggle').setAttribute('aria-expanded', 'false');
    $('shortcuts').hidden = true;
    $('shortcuts-toggle').setAttribute('aria-expanded', 'false');
    $('online-subtitles').hidden = true;
    $('online-subtitles-toggle').setAttribute('aria-expanded', 'false');
    const el = this.techVideo;
    if (document.pictureInPictureElement === el) void document.exitPictureInPicture().catch(() => {});
    el.setAttribute('disablepictureinpicture', '');
    el.disablePictureInPicture = true;
    this.onlineSubtitlesController?.abort();
    this.onlineSubtitlesController = undefined;
    this.onlineSubtitleDownloadController?.abort();
    this.onlineSubtitleDownloadController = undefined;
    this.onlineSubtitleResults = [];
    this.onlineSubtitlesSearched = false;
    this.onlineSubtitleLoading = '';
    this.onlineSubtitleSaving = '';
    this.onlineSubtitleSaved.clear();
    this.lastNonEmptySubtitle = '';
    this.initialSubtitleKey = '';
    this.initialAudioTrack = '';
    this.transientConversionStatus = false;
    $('online-subtitles-results').replaceChildren();
    $('online-subtitles-status').hidden = true;
    $('online-subtitles-status').textContent = '';
    this.lastSaved = 0; this.savePosition(); this.syncServerWatchHistory(true); ++this.generation;
    this.probeController?.abort(); this.clearMedia();
    void this.release(this.job?.id); this.job = null; this.jobPollFailures = 0;
    this.path = null; this.preparing = false; this.compatible = false; this.hlsStartOffset = 0; this.transcodeEscalated = false;
    this.media.setVirtualTimeline(null);
    this.media.setTrickplayUrl(null);
    this.itemId = null; this.itemNavigator = null; this.autoplayRequested = false;
    this.rawSourceURL = ''; this.sourceType = undefined; this.probedFormat = ''; this.activeNativeAudioParam = '';
    this.streamMode = false; this.upNextDismissed = false;
    this.playlistTitles = {};
    this.videoStream = undefined; this.audioStreams = []; this.chapters = [];
    this.maxHeight = 0; this.syncPillGroup($('quality-group'), 'quality', '0');
    this.ambilightEnabled = false;
    delete this.panel.dataset.ambilight;
    this.ambilight.setEnabled(false);
    this.sharpenEnabled = false;
    this.debandEnabled = false;
    this.hdrTonemapEnabled = false;
    this.hdrTonemapManual = false;
    this.superResEnabled = false;
    this.decodedFrame = null;
    this.diagnosticReported = false;
    this.containerAutoRemuxed = false;
    for (const id of ['ambilight-toggle', 'sharpen', 'deband', 'hdr-tonemap', 'super-res'] as const) {
      $(id).classList.remove('active');
      $(id).setAttribute('aria-pressed', 'false');
    }
    this.setProjection('flat');
    this.gpu.stop();
    this.rotation = 0;
    $('rotate').classList.remove('active');
    this.mirrored = false;
    $('mirror').classList.remove('active');
    $('mirror').setAttribute('aria-pressed', 'false');
    this.setZoom(1);
    this.resetFinePicture();
    this.setAspect('contain'); this.setPicturePreset('standard');
    clearTimeout(this.fullscreenIdleTimer);
    this.fullscreenIdleTimer = undefined;
    this.toggleNerdStats(false);
    this.syncMediaSessionState('none');
    this.spatialEnabled = false;
    $('spatial-audio').classList.remove('active');
    $('spatial-audio').setAttribute('aria-pressed', 'false');
    this.resetEqualizer();
    this.setAudioBoost(100);
    this.setAudioPreset('standard');
    this.setAudioChannel('stereo');
    this.setAudioDelay(0);
    if (this.audioGraph && this.audioGraph.ctx.state === 'running') {
      void this.audioGraph.ctx.suspend().catch(() => {});
    }
    this.clearABLoop(); this.resetSubtitleOffset();
    this.renderChapters();
    this.sourceDuration = undefined;
    this.syncToolStates();
    this.updateSeeking();
    this.panel.classList.remove('controls-idle');
  }

  setOptions(id: 'audio' | 'subtitle', streams: MediaStream[], initial: string): void {
    const select = $(id);
    select.replaceChildren(new Option(initial, ''));
    for (const stream of streams) select.add(new Option(mediaStreamLabel(stream), String(stream.index)));
    select.disabled = streams.length === 0;
    select.dispatchEvent(new Event('custom-select-sync'));
    this.syncToolStates();
  }

  async open(path: string, playlist: string[], autoplay = false, opener = this.opener, item: PlaybackItem | null = null): Promise<void> {
    this.cleanup(); this.opener = opener;
    this.playbackOpenStartedAt = performance.now();
    this.path = path; this.playlist = playlist; this.itemId = item?.itemId || null; this.itemNavigator = item?.onNavigate || null;
    this.playlistTitles = item?.playlistTitles || {};
    this.streamMode = Boolean(item?.streamMode);
    const displayName = item?.title || path.split('/').pop() || path;
    const sourceURL = item?.contentURL || (this.streamMode ? streamURL(path) : fileURL(path));
    this.rawSourceURL = sourceURL;
    const kind = item?.mediaType || fileKind(item?.fileName || (item ? `${displayName}.mp4` : path));
    const conversionAvailable = this.getState().Media?.Available === true;
    this.media.audioOnlyMode(kind === 'audio'); this.panel.classList.toggle('audio-only', kind === 'audio');
    this.studioTab = kind === 'audio' ? 'audio' : 'stream';
    $('audio-option').hidden = true; $('subtitle-option').hidden = true;
    $('caption-upload-option').hidden = kind !== 'video'; $('compatible').hidden = !conversionAvailable;
    $('online-subtitles-toggle').hidden = kind !== 'video';
    $('studio-toggle').hidden = false;
    $('quick-screenshot').hidden = kind !== 'video';
    $('quick-skip-intro').hidden = kind !== 'video';
    const rawVideo = this.media.el().querySelector('video') as (HTMLVideoElement & { webkitShowPlaybackTargetPicker?: () => void }) | null;
    $('quick-airplay').hidden = kind !== 'video' || typeof rawVideo?.webkitShowPlaybackTargetPicker !== 'function';
    $('quick-pip').hidden = kind !== 'video';
    $('online-subtitles-query').value = displayName.replace(/\.[a-z0-9]{2,4}$/i, '').replace(/[._]+/g, ' ').trim();
    $('tracks').hidden = true;
    const savedLocal = Math.max(0, Number(this.storage(() => localStorage.getItem(`cloud-torrent:resume:${path}`))) || 0);
    this.pendingResume = item?.resumePosition && item.resumePosition > savedLocal ? item.resumePosition : savedLocal;
    this.initialSubtitleKey = item?.subtitleKey || '';
    this.initialAudioTrack = item?.audioTrack != null && Number.isFinite(item.audioTrack) ? String(item.audioTrack) : '';
    this.autoplayRequested = autoplay;
    this.setOptions('audio', [], t('Original audio')); this.syncSubtitles();
    $('title').textContent = displayName; $('title').title = displayName;
    try {
      const dlURL = new URL(this.streamMode ? fileURL(path) : sourceURL, location.origin);
      dlURL.searchParams.set('save', '1');
      $('download').href = dlURL.origin === location.origin ? `${dlURL.pathname}${dlURL.search}` : dlURL.href;
    } catch {
      $('download').href = this.streamMode ? `${fileURL(path)}?save=1` : `${sourceURL}?save=1`;
    }
    $('prev').disabled = playlist.indexOf(path) <= 0; $('next').disabled = playlist.indexOf(path) >= playlist.length - 1;
    $('prev').hidden = $('next').hidden = playlist.length < 2; $('compatible').disabled = false;
    $('compatible').setAttribute('aria-pressed', 'false');
    this.panel.hidden = false; this.onVisibilityChange(true);
    this.media.userActive(true);
    this.renderBadges();
    this.renderExternalLinks();
    this.positionMenus();
    const inMediaLibrary = !!this.panel.closest('#media-player-slot');
    if (!inMediaLibrary || window.matchMedia('(max-width: 900px)').matches) {
      const behavior: ScrollBehavior = window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth';
      this.panel.scrollIntoView({ behavior, block: inMediaLibrary ? 'start' : 'nearest' });
    }
    this.media.el().focus({ preventScroll: true });
    this.status(this.pendingResume ? t`Resuming at ${timeLabel(this.pendingResume)}.` : this.streamMode ? t('Streaming active download sequentially…') : '');
    // Item-ID URLs have no extension for Video.js's source-handler detection.
    const sourceType = item?.fileName ? nativeMediaTypes[extension(item.fileName)] : this.streamMode ? nativeMediaTypes[extension(path)] : undefined;
    this.sourceType = sourceType;
    this.media.src(sourceType ? { src: sourceURL, type: sourceType } : sourceURL); this.media.load();
    // Native playback remains usable without FFmpeg or a successful probe.
    if (conversionAvailable || kind === 'video') {
      const controller = new AbortController(); this.probeController = controller;
      try {
        const baseQuery = item?.itemId ? `itemId=${encodeURIComponent(item.itemId)}` : `path=${encodeURIComponent(path)}`;
        const infoQuery = this.streamMode ? `${baseQuery}&streamMode=1` : baseQuery;
        const info: MediaInfo = await (await request(`/api/media/info?${infoQuery}`, {
          signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
        })).json();
        if (controller.signal.aborted || path !== this.path) return;
        this.probedFormat = info.format || '';
        this.sidecarSubtitles = Array.isArray(info.sidecars) ? info.sidecars : [];
        this.videoStream = (info.streams || []).find(stream => stream.type === 'video');
        this.audioStreams = (info.streams || []).filter(stream => stream.type === 'audio');
        this.chapters = Array.isArray(info.chapters) ? info.chapters : [];
        if (conversionAvailable || this.audioStreams.length >= 2) {
          if (typeof info.duration === 'number' && Number.isFinite(info.duration) && info.duration > 0) this.sourceDuration = info.duration;
          this.syncVirtualTimeline();
          this.updateSeeking();
          this.setOptions('audio', this.audioStreams, t('Original audio'));
          this.subtitleStreams = (info.streams || []).filter(stream => stream.type === 'subtitle');
          $('audio-option').hidden = $('audio').options.length < 3;
        }
        this.syncAutoHdrToneMap();
        this.renderBadges();
        this.renderChapters();
        this.syncSubtitles();
        if (kind === 'video') this.restoreTrackPref();
        $('subtitle-option').hidden = kind !== 'video' || $('subtitle').disabled;
        this.syncToolStates();
        this.positionMenus();
        if (conversionAvailable && !this.compatible && !this.preparing && !this.containerAutoRemuxed
          && this.videoStream?.doviProfile === 5 && !getBrowserMediaCapabilities().dolbyVision.supported) {
          this.containerAutoRemuxed = true;
          void this.prepare('auto');
        }
      } catch (error) {
        if (conversionAvailable && !controller.signal.aborted && path === this.path && !(error instanceof Error && error.name === 'AbortError') && !this.compatible && !this.preparing && !this.streamMode) {
          console.warn('[player] media info probe unavailable:', errorMessage(error));
          this.reportPlaybackDiagnostic('probe-warning', errorMessage(error));
        }
      }
    }
  }

  async openItem(
    itemId: string,
    title: string,
    autoplay = false,
    opener = this.opener,
    fileName?: string,
    mediaType?: 'audio' | 'video',
    groupPlaylist?: { itemIds: string[]; titles?: Record<string, string>; resumePosition?: number; onSelect: (nextItemId: string, autoplay: boolean) => void },
    resumePosition?: number,
    subtitleKey?: string,
    audioTrack?: number,
  ): Promise<void> {
    const key = `item:${itemId}`;
    const keys = groupPlaylist && groupPlaylist.itemIds.length > 1 ? groupPlaylist.itemIds.map(id => `item:${id}`) : [key];
    if (!keys.includes(key)) keys.push(key);
    const playlistTitles: Record<string, string> = {};
    if (groupPlaylist?.titles) {
      for (const [id, name] of Object.entries(groupPlaylist.titles)) playlistTitles[`item:${id}`] = name;
    }
    await this.open(key, keys, autoplay, opener, {
      itemId,
      title,
      fileName,
      mediaType,
      resumePosition: resumePosition ?? groupPlaylist?.resumePosition,
      subtitleKey,
      audioTrack,
      playlistTitles,
      contentURL: `/api/media-library/${encodeURIComponent(itemId)}/content`,
      onNavigate: groupPlaylist && keys.length > 1 ? groupPlaylist.onSelect : undefined,
    });
    if (mediaType !== 'audio') {
      this.media.setTrickplayUrl(`/api/media/trickplay/${encodeURIComponent(itemId)}/vtt`);
    } else {
      this.media.setTrickplayUrl(null);
    }
  }

  navigate(direction: number, autoplay = !this.media.paused()): void {
    const path = this.path ? this.playlist[this.playlist.indexOf(this.path) + direction] : undefined;
    if (!path) return;
    if (this.itemNavigator && path.startsWith('item:')) {
      this.itemNavigator(path.slice('item:'.length), autoplay);
      return;
    }
    void this.open(path, this.playlist, autoplay);
  }

  async prepare(mode: 'auto' | 'transcode', explicitStart?: number): Promise<void> {
    if (!this.path) return;
    if (!this.getState().Media?.Available) { this.status(missingTools(), 'warning'); return; }
    const previousPreparation = this.preparation;
    let finishPreparation!: () => void;
    this.preparation = new Promise<void>(resolve => { finishPreparation = resolve; });
    const path = this.path, generation = ++this.generation;
    const wasCompatible = this.compatible;
    const prevStartOffset = this.hlsStartOffset;
    const rawTarget = explicitStart !== undefined
      ? Math.max(0, explicitStart)
      : (this.pendingResume > 0 ? this.pendingResume : this.playbackTime());
    const clampedTarget = (this.sourceDuration ?? 0) > 2
      ? Math.min(rawTarget, Math.max(0, this.sourceDuration! - 2))
      : rawTarget;
    const requestedStart = !this.streamMode && clampedTarget >= 2 ? Math.floor(clampedTarget) : 0;
    this.autoplayRequested ||= !this.media.paused() || explicitStart !== undefined;
    this.preparing = true; this.compatible = true; this.hlsStartOffset = requestedStart;
    this.jobPollFailures = 0; this.clearMedia(true);
    this.pendingResume = requestedStart > 0 ? 0 : clampedTarget;
    const previous = this.job; this.job = null; $('compatible').disabled = true;
    $('compatible').setAttribute('aria-pressed', 'true');
    this.renderBadges();
    this.status(requestedStart > 0
      ? t`Seeking to ${timeLabel(requestedStart)}…`
      : t('Preparing compatible playback… Seeking becomes available as conversion proceeds.'));
    const payload: Preparation = this.itemId ? { itemId: this.itemId, mode } : { path, mode };
    if (requestedStart > 0) payload.start = requestedStart;
    if ($('audio').value !== '') payload.audio = Number($('audio').value);
    if (!this.panel.classList.contains('audio-only')
      && (this.audioStreams.length >= 2 || Boolean(this.probeController && !this.probedFormat))) {
      payload.multiAudio = true;
    }
    const caps = getBrowserMediaCapabilities();
    if (caps.hevc8.mseSupported) {
      payload.allowHevc = true;
      payload.allowHevc10 = caps.hevc10.mseSupported;
    }
    if (caps.dolbyVision.mseSupported) payload.allowDolbyVision = true;
    if (caps.av1.mseSupported) payload.allowAv1 = true;
    if (this.maxHeight > 0) payload.maxHeight = this.maxHeight;
    if (this.streamMode) payload.stream = true;
    try {
      // Superseded requests can still own jobs until their response arrives.
      await previousPreparation;
      if (!await this.release(previous?.id)) throw new Error(t('The previous conversion could not be released. Check your connection and retry'));
      for (const id of [...this.pendingReleases]) {
        if (!await this.release(id)) throw new Error(t('An earlier conversion still needs to be released. Check your connection and retry'));
      }
      if (generation !== this.generation) return;
      const job: MediaJob = await (await request('/api/media/prepare', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) })).json();
      if (generation !== this.generation) { await this.release(job.id); return; }
      this.job = job;
      this.hlsStartOffset = typeof job.startOffset === 'number' && Number.isFinite(job.startOffset) && job.startOffset > 0
        ? job.startOffset
        : 0;
      if (requestedStart > 0 && this.hlsStartOffset === 0) {
        // Fallback if server/mock ignored start: keep pendingResume so applyResume seeks once ready.
        this.pendingResume = clampedTarget;
      }
      $('compatible').setAttribute('aria-pressed', String(!job.directVideo));
      this.syncAutoHdrToneMap(); this.renderBadges(); void this.checkJob(generation);
    } catch (error) {
      if (generation === this.generation) {
        this.preparing = false;
        this.compatible = wasCompatible && !!this.job;
        this.hlsStartOffset = this.compatible ? prevStartOffset : 0;
        this.syncVirtualTimeline();
        $('compatible').disabled = false;
        $('compatible').setAttribute('aria-pressed', String(!!this.job && !this.job.directVideo));
        this.renderBadges();
        this.status(t`Compatible playback failed: ${errorMessage(error)}. Download the original to open in VLC.`, 'warning');
      }
    } finally { finishPreparation(); }
  }

  async checkJob(generation: number): Promise<void> {
    if (generation !== this.generation || !this.job) return;
    const job = this.job;
    if (job.status === 'failed') {
      this.preparing = false; $('compatible').disabled = false;
      this.renderBadges();
      this.status(t`Conversion failed: ${job.error || t('Unknown server error')}. Download the original to open in VLC.`, 'warning');
      void this.release(job.id); this.job = null; return;
    }
    if ((job.status === 'ready' || job.status === 'complete') && this.preparing) {
      this.preparing = false; $('compatible').disabled = false;
      $('compatible').setAttribute('aria-pressed', String(!job.directVideo));
      this.renderBadges();
      this.loadHLS(job.url || '');
    }
    if (job.status === 'complete') {
      $('compatible').setAttribute('aria-pressed', String(!job.directVideo));
      this.syncVirtualTimeline();
      this.updateSeeking();
      if (this.transientConversionStatus) {
        this.status('');
      }
      return;
    }
    this.jobTimer = setTimeout(async () => {
      try {
        const update: Partial<MediaJob> = await (await request(`/api/media/jobs/${encodeURIComponent(job.id)}`, {
          signal: AbortSignal.timeout(12000), cache: 'no-store',
        })).json();
        if (generation !== this.generation) return;
        this.jobPollFailures = 0;
        this.job = { ...job, ...update };
        $('compatible').setAttribute('aria-pressed', String(!this.job.directVideo));
        void this.checkJob(generation);
      } catch (error) {
        if (generation === this.generation) {
          if (++this.jobPollFailures < 3) {
            console.warn('[player] transient conversion status check failed:', errorMessage(error));
            void this.checkJob(generation);
            return;
          }
          this.preparing = false; $('compatible').disabled = false;
          this.status(t`Conversion status unavailable: ${errorMessage(error)}. Retry compatible playback or download the original.`, 'warning');
        }
      }
    }, 1000);
  }

  loadHLS(url: string): void {
    let resolved: URL;
    try {
      resolved = new URL(url, location.origin);
      if (resolved.origin !== location.origin || !resolved.pathname.startsWith('/media/')) throw new Error();
    } catch { this.status(t('The server returned an invalid playback URL. Download the original instead.'), 'warning'); return; }
    // Clear pre-playback preparation text once media is ready; background remux/transcode
    // progress stays in server logs so viewers see a clean player unless intervention is needed.
    this.status('');
    this.media.src({ src: resolved.href, type: 'application/x-mpegURL' });
    this.syncVirtualTimeline();
    this.updateSeeking();
    this.attachCaptions(); this.media.load();
    this.refreshSubtitleWindowsForPosition();
  }

  async addCaption(file?: File): Promise<void> {
    if (!file || !this.path) return;
    let generation = this.captionGeneration;
    try {
      if (!/\.(srt|vtt|ass|ssa|sup)$/i.test(file.name)) throw new Error(t('Choose a .vtt, .srt, .ass, or .sup subtitle file'));
      const isSup = /\.sup$/i.test(file.name);
      const maxSize = isSup ? 32 * 1024 * 1024 : 5 * 1024 * 1024;
      if (file.size > maxSize) throw new Error(isSup ? t('Subtitle files must be smaller than 32 MB') : t('Subtitle files must be smaller than 5 MB'));
      const buffer = await file.arrayBuffer();
      if (generation !== this.captionGeneration) return;
      const value = `local:${this.nextLocalCaption++}`;
      if (isSup) {
        const cues = parsePgsSup(buffer);
        if (!cues.length) throw new Error(t('The subtitle file could not be read. Check that it contains valid Blu-ray PGS (.sup) captions.'));
        this.pgsCueCache.set(value, cues);
        this.localPgsLabels.set(value, file.name);
      } else {
        const content = decodeSubtitleBuffer(buffer);
        const vtt = /\.(ass|ssa)$/i.test(file.name) ? assToVtt(content) : srtToVtt(content);
        const url = URL.createObjectURL(new Blob([vtt], { type: 'text/vtt' }));
        this.captionURLs.push(url);
        const caption: Caption = { value, label: file.name, url, element: null };
        this.captionTexts.set(caption.value, vtt);
        this.captionTracks.push(caption);
      }
      const selection = this.selectSubtitle(value);
      generation = this.captionGeneration;
      await selection;
      if (generation === this.captionGeneration && !this.preparing && this.selectedSubtitle === value) this.status(t`Local captions loaded: ${file.name}`);
    } catch (error) { if (generation === this.captionGeneration) this.status(errorMessage(error), 'warning'); }
    $('caption-upload').value = '';
  }
}

function completeOrWindow(
  loaded: { complete: boolean; window: { start: number; end: number } | null },
  value: string,
  partialMap: Map<string, { start: number; end: number }>,
): boolean {
  if (!loaded.complete && loaded.window) {
    partialMap.set(value, loaded.window);
    return false;
  }
  partialMap.delete(value);
  return true;
}
