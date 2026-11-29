import videojs from 'video.js';
import type VideoJSPlayer from 'video.js/dist/types/player';
import type Component from 'video.js/dist/types/component';
import type VideoJSButton from 'video.js/dist/types/button';
import type ProgressControl from 'video.js/dist/types/control-bar/progress-control/progress-control';
import type VideoJSLiveTracker from 'video.js/dist/types/live-tracker';
import { t, language } from './i18n.js';
import { assToVtt, extension, fileKind, fileURL, mediaLanguageName, mediaStreamLabel, request, seekStep, srtToVtt, subtitleLanguagePriority, timeLabel } from './utils.js';
import { element } from './dom.js';
import { requiredElement } from './render.js';
import { positionPopover } from './ui-controls.js';
import type { AppState, MediaInfo, MediaJob, MediaStream, OnlineSubtitleResult, SidecarSubtitle } from './types.js';

interface PlayerElements {
  dialog: HTMLElement;
  tools: HTMLElement;
  close: HTMLButtonElement;
  prev: HTMLButtonElement;
  next: HTMLButtonElement;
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
  download: HTMLAnchorElement;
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
const missingTools = t('Install ffmpeg and ffprobe on the server for compatible playback, or download the original to open in VLC.');
const convertingStatus = t('Converting… You can seek within the ready portion.');
type CaptionElement = ReturnType<VideoJSPlayer['addRemoteTextTrack']> & { track: TextTrack };
interface Caption { value: string; label: string; url: string; element: CaptionElement | null }
interface PlaybackItem {
  itemId: string;
  title: string;
  contentURL: string;
  fileName?: string;
  mediaType?: 'audio' | 'video';
  onNavigate?: (itemId: string, autoplay: boolean) => void;
}
interface Preparation { path?: string; itemId?: string; mode: 'auto' | 'transcode'; audio?: number }
const nativeMediaTypes: Record<string, string> = {
  mp4: 'video/mp4', m4v: 'video/mp4', webm: 'video/webm', ogv: 'video/ogg',
  mov: 'video/quicktime', mkv: 'video/x-matroska',
  mp3: 'audio/mpeg', mp2: 'audio/mpeg', m4a: 'audio/mp4', m4b: 'audio/mp4', aac: 'audio/aac',
  ogg: 'audio/ogg', oga: 'audio/ogg', opus: 'audio/ogg', wav: 'audio/wav', flac: 'audio/flac',
  weba: 'audio/webm', mka: 'audio/x-matroska', aiff: 'audio/aiff', aif: 'audio/aiff',
};

function componentElement(component: Component): HTMLElement {
  const node = component.el();
  if (!(node instanceof HTMLElement)) throw new Error('Video.js control is missing its HTML element.');
  return node;
}
function errorMessage(error: unknown): string { return error instanceof Error ? error.message : String(error); }
function errorStatus(error: unknown): unknown { return typeof error === 'object' && error !== null && 'status' in error ? error.status : undefined; }

class OnDemandTracker extends (videojs.getComponent('LiveTracker') as typeof VideoJSLiveTracker) {
  constructor(player: VideoJSPlayer, options: NonNullable<ConstructorParameters<typeof Component>[1]> &
    NonNullable<ConstructorParameters<typeof VideoJSLiveTracker>[1]> = {}) {
    super(player, options);
  }
  // Growing conversion playlists are not broadcasts: no automatic edge jumps or time extrapolation.
  override handlePlay(): void {}
  override liveCurrentTime(): number { return this.seekableEnd(); }
}
videojs.registerComponent('LiveTracker', OnDemandTracker);

class AdaptiveSkip extends (videojs.getComponent('Button') as typeof VideoJSButton) {
  readonly value: HTMLElement;
  constructor(player: VideoJSPlayer, readonly direction: -1 | 1, readonly jump: () => void) {
    super(player, {});
    this.addClass('vjs-adaptive-skip');
    this.addClass(direction === -1 ? 'vjs-adaptive-backward' : 'vjs-adaptive-forward');
    this.setIcon('replay');
    this.value = element('span', { class: 'vjs-adaptive-skip-value', 'aria-hidden': 'true' });
    componentElement(this).append(this.value);
  }
  update(seconds: number, available: boolean): void {
    if (this.value.textContent !== String(seconds)) {
      this.value.textContent = String(seconds);
      const label = this.direction === -1 ? t`Skip backward ${seconds} seconds` : t`Skip forward ${seconds} seconds`;
      this.controlText(label);
    }
    if (available) this.enable(); else this.disable();
  }
  override handleClick(): void { this.jump(); }
}

export class Player {
  readonly getState: () => AppState;
  readonly onVisibilityChange: (visible: boolean) => void;
  readonly video: HTMLVideoElement;
  readonly playbackRates = [0.5, 0.75, 1, 1.25, 1.5, 2];
  readonly media: VideoJSPlayer;
  readonly panel: HTMLElement;
  readonly heading: HTMLElement;
  readonly progress: ProgressControl;
  readonly skipButtons: AdaptiveSkip[];
  readonly menuObserver: MutationObserver;
  readonly menuResizeObserver: ResizeObserver;
  generation = 0;
  captionURLs: string[] = [];
  captionTracks: Caption[] = [];
  captionGeneration = 0;
  captionController: AbortController | undefined;
  captionLoading = '';
  captionError = '';
  nextLocalCaption = 0;
  subtitleStreams: MediaStream[] = [];
  sidecarSubtitles: SidecarSubtitle[] = [];
  selectedSubtitle = '';
  onlineSubtitlesController: AbortController | undefined;
  onlineSubtitlesSearched = false;
  onlineSubtitleLoading = '';
  pendingReleases = new Set<string>();
  releasing = new Map<string, Promise<boolean>>();
  path: string | null = null;
  playlist: string[] = [];
  itemId: string | null = null;
  itemNavigator: ((itemId: string, autoplay: boolean) => void) | null = null;
  opener: HTMLElement | null = null;
  preparing = false;
  compatible = false;
  autoplayRequested = false;
  pendingResume = 0;
  lastSaved = 0;
  storageWarned = false;
  seekWarned = false;
  menuFrame = 0;
  job: MediaJob | null = null;
  jobTimer: ReturnType<typeof setTimeout> | undefined;
  probeController: AbortController | undefined;
  preparation: Promise<void> | undefined;
  sourceDuration: number | undefined;

  constructor(getState: () => AppState, onVisibilityChange: (visible: boolean) => void = () => {}) {
    this.getState = getState;
    this.onVisibilityChange = onVisibilityChange;
    this.video = element('video', {
      id: 'video', class: 'video-js vjs-big-play-centered', playsinline: true,
      preload: 'metadata', tabindex: 0, disablepictureinpicture: true, disableremoteplayback: true,
    });
    requiredElement('video-host').append(this.video);
    this.media = videojs(this.video, {
      language: language(),
      controls: true, fluid: true, responsive: true, liveui: true,
      // Keep platform/VHS defaults; report errors without hiding recovery settings.
      errorDisplay: false, enableSmoothSeeking: true, preload: 'metadata',
      // EVENT playlists are seekable before they reach Video.js's 20-second live threshold.
      liveTracker: { trackingThreshold: 0 },
      playbackRates: this.playbackRates, disablePictureInPicture: true, experimentalSvgIcons: true,
      userActions: { hotkeys: false },
      controlBar: { pictureInPictureToggle: false, subsCapsButton: false, liveDisplay: false, seekToLive: false },
    });
    const root = componentElement(this.media);
    root.tabIndex = 0;
    root.setAttribute('aria-describedby', 'player-keyboard-help');
    root.setAttribute('aria-keyshortcuts', 'Space k j l ArrowLeft ArrowRight ArrowUp ArrowDown Home End 0 1 2 3 4 5 6 7 8 9 m f Shift+/ Escape');
    this.panel = $('dialog');
    const heading = this.panel.querySelector<HTMLElement>('.player-heading');
    if (!heading) throw new Error('Required player heading not found.');
    this.heading = heading;
    root.append($('online-subtitles'), $('shortcuts'));
    $('shortcuts-toggle').addEventListener('click', () => this.showShortcuts($('shortcuts').hidden));
    $('shortcuts-close').addEventListener('click', () => this.showShortcuts(false));
    $('online-subtitles-toggle').addEventListener('click', () => this.showOnlineSubtitles($('online-subtitles').hidden));
    $('online-subtitles-close').addEventListener('click', () => this.showOnlineSubtitles(false));
    $('online-subtitles-form').addEventListener('submit', event => {
      event.preventDefault();
      void this.searchOnlineSubtitles($('online-subtitles-query').value.trim());
    });
    $('online-subtitles').addEventListener('keydown', event => {
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        this.showOnlineSubtitles(false);
      }
    });
    const controls = this.media.getChild('ControlBar');
    if (!controls) throw new Error('Video.js control bar not found.');
    const progress = controls.getChild('ProgressControl');
    if (!(progress instanceof videojs.getComponent('ProgressControl'))) throw new Error('Video.js progress control not found.');
    this.progress = progress as ProgressControl;
    this.skipButtons = ([-1, 1] as const).map((direction, index) => {
      const button = new AdaptiveSkip(this.media, direction, () => {
        void this.safely(() => this.seek((this.media.currentTime() ?? 0) + direction * this.seekSeconds() * 2));
      });
      controls.addChild(button, {}, index + 1);
      return button;
    });
    const fullscreen = controls.getChild('FullscreenToggle');
    componentElement(controls).insertBefore($('tools'), fullscreen ? componentElement(fullscreen) : null);
    const manualSeek = (): void => { if (this.progress.enabled()) this.cancelResume(); };
    componentElement(this.progress).addEventListener('pointerdown', manualSeek);
    componentElement(this.progress).addEventListener('touchstart', manualSeek, { passive: true });
    componentElement(this.progress).addEventListener('keydown', event => {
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
    const activateControls = (): void => { this.panel.classList.remove('controls-idle'); this.media.userActive(true); };
    this.media.on('useractive', activateControls);
    this.media.on('userinactive', () => {
      if (root.querySelector('.vjs-lock-showing, [aria-expanded="true"]') || componentElement(controls).contains(document.activeElement)) {
        this.media.userActive(true); return;
      }
      if (!this.media.paused() && !this.panel.classList.contains('audio-only') && !this.heading.contains(document.activeElement)) this.panel.classList.add('controls-idle');
    });
    this.media.on('pause', () => this.panel.classList.remove('controls-idle'));
    this.panel.addEventListener('pointermove', activateControls, { passive: true });
    this.panel.addEventListener('focusin', activateControls);
    $('close').addEventListener('click', () => this.close());
    $('prev').addEventListener('click', () => this.navigate(-1));
    $('next').addEventListener('click', () => this.navigate(1));
    $('compatible').addEventListener('click', () => { void this.prepare('transcode'); });
    $('caption-upload-option').addEventListener('click', () => $('caption-upload').click());
    $('audio').addEventListener('change', () => { this.syncToolStates(); void this.prepare('auto'); });
    $('subtitle').addEventListener('change', () => { void this.selectSubtitle($('subtitle').value); });
    $('caption-upload').addEventListener('change', () => { void this.addCaption($('caption-upload').files?.[0]); });
    this.media.on('loadedmetadata', () => { if (this.path) this.applyResume(); });
    this.media.on('durationchange', () => this.applyResume());
    this.media.on('progress', () => this.applyResume());
    this.media.on('canplay', () => { this.applyResume(); this.autoPlay(); });
    this.media.on('timeupdate', () => this.savePosition());
    this.media.on(['loadedmetadata', 'durationchange', 'progress', 'timeupdate', 'emptied'], () => this.updateSeeking());
    this.updateSeeking();
    this.media.on('ended', () => {
      this.panel.classList.remove('controls-idle');
      this.storage(() => localStorage.removeItem(`cloud-torrent:resume:${this.path}`));
      if (this.path && this.playlist.indexOf(this.path) < this.playlist.length - 1) this.navigate(1, true);
    });
    this.media.on('error', () => {
      if (!this.path || this.preparing) return;
      if (this.compatible) {
        const detail = this.media.error()?.message || t('unknown playback error');
        this.status(t`Compatible playback could not continue (${detail}). Retry conversion or download the original.`, 'warning');
        return;
      }
      if (this.getState().Media?.Available) void this.prepare('transcode');
      else this.status(t`Your browser cannot play this file. ${missingTools}`, 'warning');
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
    document.addEventListener('fullscreenchange', () => { this.syncHeadingHost(); this.positionMenus(); });
    this.media.on('fullscreenchange', () => { this.syncHeadingHost(); this.positionMenus(); });
    this.menuResizeObserver = new ResizeObserver(positionMenus);
    this.menuResizeObserver.observe(root);
    this.media.on('playerresize', positionMenus);
    window.addEventListener('pagehide', () => this.cleanup());
  }

  private syncHeadingHost(): void {
    const root = componentElement(this.media);
    const inFullscreen = !this.panel.hidden && (document.fullscreenElement === root || this.media.isFullscreen());
    const target = inFullscreen ? root : this.panel;
    if (this.heading.parentElement !== target) target.prepend(this.heading);
  }

  private syncToolStates(): void {
    $('audio-option').dataset.active = String($('audio').value !== '');
    $('subtitle-option').dataset.active = String(this.selectedSubtitle !== '');
    $('subtitle-option').dataset.loading = String(this.captionLoading !== '');
  }

  private closeControlMenus(except?: Node): void {
    const controls = this.media.getChild('ControlBar');
    if (!controls) return;
    for (const control of controls.children()) {
      if (control instanceof videojs.getComponent('MenuButton') && (!except || !control.el().contains(except)) &&
        'unpressButton' in control && typeof control.unpressButton === 'function') {
        control.unpressButton();
      }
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
    const root = componentElement(this.media);
    const audioOnly = this.panel.classList.contains('audio-only');
    const tracksVisible = !$('tracks').hidden;
    const visibleTools = [
      !$('compatible').hidden,
      tracksVisible && !$('audio-option').hidden,
      tracksVisible && !$('subtitle-option').hidden,
      tracksVisible && !$('caption-upload-option').hidden,
      true,
    ].filter(Boolean).length;
    const minSingleRowWidth = audioOnly && visibleTools <= 1 ? 0 :
      (audioOnly ? 240 : 356) + (visibleTools + (audioOnly ? 0 : 1)) * 44;
    root.dataset.controlLayout = root.clientWidth <= 480 ? 'narrow' : root.clientWidth <= 720 ? 'compact' : 'wide';
    root.dataset.controlRows = root.clientWidth < minSingleRowWidth ? '2' : '1';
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

  status(message: string, tone: 'info' | 'warning' = 'info'): void {
    const node = $('status');
    node.textContent = message;
    if (message) node.dataset.tone = tone;
    else delete node.dataset.tone;
  }

  updateSeeking(): void {
    const duration = this.media.duration();
    if (this.sourceDuration === undefined && !this.compatible && !this.preparing && duration != null && Number.isFinite(duration) && duration > 0) this.sourceDuration = duration;
    const seconds = this.seekSeconds();
    const available = this.canSeek();
    this.progress.getChild('SeekBar')?.options({ stepSeconds: seconds });
    for (const button of this.skipButtons) button.update(seconds * 2, available);
    const normalHelp = t`Seek ${seconds} seconds`, fastHelp = t`Seek ${seconds * 2} seconds`;
    if ($('seek-help').textContent !== normalHelp) $('seek-help').textContent = normalHelp;
    if ($('skip-help').textContent !== fastHelp) $('skip-help').textContent = fastHelp;
    if (available !== this.progress.enabled()) {
      if (available) this.progress.enable();
      else this.progress.disable();
    }
    componentElement(this.progress).setAttribute('aria-disabled', String(!available));
  }

  seekSeconds(): number {
    const duration = this.media.duration();
    return seekStep(this.compatible || duration == null || !Number.isFinite(duration) || duration <= 0 ? this.sourceDuration : duration);
  }

  private canSeek(): boolean {
    const ranges = this.media.seekable();
    return !this.preparing && Array.from({ length: ranges.length }, (_, index) =>
      Number.isFinite(ranges.end(index)) && ranges.end(index) > ranges.start(index)).some(Boolean);
  }

  handleKeyDown(event: KeyboardEvent): void {
    if (!this.path || this.panel.hidden || event.defaultPrevented || event.isComposing || event.ctrlKey || event.altKey || event.metaKey) return;
    const target = event.target;
    if (!(target instanceof HTMLElement) || target.isContentEditable ||
      target.closest('input, select, textarea, [role="textbox"], [role="combobox"], .vjs-menu, .vjs-menu-button.vjs-hover')) return;
    const key = event.key.toLowerCase();
    if (!$('online-subtitles').hidden && key === 'escape') {
      event.preventDefault(); event.stopPropagation();
      if (!event.repeat) this.showOnlineSubtitles(false);
      return;
    }
    if (!$('online-subtitles').hidden) return;
    if (key === '?' || !$('shortcuts').hidden && key === 'escape') {
      event.preventDefault(); event.stopPropagation();
      if (!event.repeat) this.showShortcuts(key === '?' && $('shortcuts').hidden);
      return;
    }
    if (!$('shortcuts').hidden) return;
    if (key === 'escape') {
      const menus = this.media.getChild('ControlBar')?.children().filter(control =>
        control instanceof videojs.getComponent('MenuButton') &&
        componentElement(control).querySelector('.vjs-lock-showing'));
      if (menus?.length) {
        event.preventDefault(); event.stopPropagation();
        for (const menu of menus) {
          if ('unpressButton' in menu && typeof menu.unpressButton === 'function') menu.unpressButton();
        }
        return;
      }
    }
    if (key === 'f' && this.panel.classList.contains('audio-only')) return;
    if (event.shiftKey && !['k', 'j', 'l', 'm', 'f'].includes(key)) return;
    const seconds = this.seekSeconds();
    const arrows: Record<string, number> = { arrowleft: -seconds, arrowright: seconds, j: -seconds * 2, l: seconds * 2 };
    const digit = /^[0-9]$/.test(key);
    if (!(key in arrows) && !digit && ![' ', 'k', 'm', 'f', 'arrowup', 'arrowdown', 'home', 'end', 'escape'].includes(key)) return;
    // Focused controls retain their own activation and navigation keys.
    if ((key === ' ' || key.startsWith('arrow') || key === 'home' || key === 'end' || digit) &&
      target.closest('button, a, summary, [role="button"], [role="slider"], .vjs-control')) return;
    event.preventDefault(); event.stopPropagation(); this.media.userActive(true);
    if (event.repeat && [' ', 'k', 'm', 'f', 'escape'].includes(key)) return;
    void this.safely(() => {
      if (key === ' ' || key === 'k') {
        this.autoplayRequested = false;
        return this.media.paused() ? this.media.play() : this.media.pause();
      }
      if (key === 'm') return this.media.muted(!this.media.muted());
      if (key === 'f') return this.media.isFullscreen() ? this.media.exitFullscreen() : this.media.requestFullscreen();
      if (key === 'escape') return this.media.isFullscreen() ? this.media.exitFullscreen() : this.close();
      if (key === 'arrowup' || key === 'arrowdown') {
        const volume = Math.max(0, Math.min(1, (this.media.volume() ?? 1) + (key === 'arrowup' ? 0.05 : -0.05)));
        this.media.volume(volume);
        if (key === 'arrowup' && volume > 0) this.media.muted(false);
        return;
      }
      if (key in arrows) return this.seek((this.media.currentTime() ?? 0) + arrows[key]);
      if (key === 'home' || key === 'end') return this.seek(key === 'home' ? -Infinity : Infinity);
      const duration = this.media.duration();
      if (duration == null || !Number.isFinite(duration) || duration <= 0) throw new Error(t('the duration is not available yet'));
      this.seek(duration * Number(key) / 10);
    });
  }

  showShortcuts(open: boolean): void {
    if (open) {
      this.closeControlMenus();
      this.showOnlineSubtitles(false, false);
    }
    $('shortcuts').hidden = !open;
    $('shortcuts-toggle').setAttribute('aria-expanded', String(open));
    this.media.userActive(true);
    if (open) $('shortcuts-close').focus({ preventScroll: true });
    else componentElement(this.media).focus({ preventScroll: true });
  }

  showOnlineSubtitles(open: boolean, restoreFocus = true): void {
    if (open) {
      this.closeControlMenus();
      $('shortcuts').hidden = true;
      $('shortcuts-toggle').setAttribute('aria-expanded', 'false');
    }
    $('online-subtitles').hidden = !open;
    $('online-subtitles-toggle').setAttribute('aria-expanded', String(open));
    this.media.userActive(true);
    if (open) {
      $('online-subtitles-query').focus({ preventScroll: true });
      if (!this.onlineSubtitlesSearched) {
        void this.searchOnlineSubtitles($('online-subtitles-query').value.trim());
      }
    } else if (restoreFocus) {
      if (!$('online-subtitles-toggle').hidden) $('online-subtitles-toggle').focus({ preventScroll: true });
      else componentElement(this.media).focus({ preventScroll: true });
    }
  }

  private sidecarLabel(sidecar: SidecarSubtitle): string {
    const lang = mediaLanguageName(sidecar.language);
    if (lang && !sidecar.label.toLowerCase().includes(lang.toLowerCase())) {
      return `${lang} · ${sidecar.label}`;
    }
    return sidecar.label;
  }

  async searchOnlineSubtitles(queryOverride = ''): Promise<void> {
    if (!this.path) return;
    this.onlineSubtitlesController?.abort();
    const controller = new AbortController();
    this.onlineSubtitlesController = controller;
    this.onlineSubtitlesSearched = true;
    const statusNode = $('online-subtitles-status');
    const resultsNode = $('online-subtitles-results');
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
      resultsNode.replaceChildren(...results.map(item => {
        const value = `online:${item.id}`;
        const loaded = this.captionTracks.some(track => track.value === value);
        const active = this.selectedSubtitle === value;
        const meta = [
          item.language || item.langCode,
          item.format ? item.format.toUpperCase() : '',
          item.hashMatched ? t('Exact file match') : '',
          item.downloads ? t`${item.downloads} downloads` : '',
        ].filter(Boolean).join(' · ');
        const btn = element('button', {
          type: 'button',
          class: 'small secondary',
          disabled: this.onlineSubtitleLoading === item.id || active,
        }, active ? t('In use') : this.onlineSubtitleLoading === item.id ? t('Loading…') : loaded ? t('Use') : t('Load'));
        btn.addEventListener('click', () => { void this.loadOnlineSubtitle(item); });
        return element('div', { class: 'player-online-subtitle-row' },
          element('div', { class: 'player-online-subtitle-copy' },
            element('strong', {}, item.name),
            element('span', {}, meta),
          ),
          btn,
        );
      }));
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
      this.showOnlineSubtitles(false);
      this.status(t`Online subtitles loaded: ${item.name}`);
      return;
    }
    const generation = this.captionGeneration;
    this.onlineSubtitleLoading = item.id;
    const statusNode = $('online-subtitles-status');
    statusNode.hidden = false;
    statusNode.textContent = t('Downloading subtitle…');
    try {
      const response = await request(`/api/subtitles/download?id=${encodeURIComponent(item.id)}`, {
        signal: AbortSignal.timeout(25000),
      });
      const text = await response.text();
      if (generation !== this.captionGeneration || !this.path) return;
      if (!text.trimStart().startsWith('WEBVTT') || new Blob([text]).size > 5 * 1024 * 1024) {
        throw new Error(t('The server returned invalid or oversized subtitles.'));
      }
      const url = URL.createObjectURL(new Blob([text], { type: 'text/vtt' }));
      this.captionURLs.push(url);
      const label = [item.language || item.langCode, item.name].filter(Boolean).join(' · ');
      this.captionTracks.push({ value, label, url, element: null });
      await this.selectSubtitle(value);
      this.showOnlineSubtitles(false);
      if (!this.preparing && this.selectedSubtitle === value) {
        this.status(t`Online subtitles loaded: ${item.name}`);
      }
    } catch (error) {
      statusNode.hidden = false;
      statusNode.textContent = t`Could not download subtitle: ${errorMessage(error)}`;
    } finally {
      this.onlineSubtitleLoading = '';
    }
  }

  seek(position: number): void {
    const ranges = this.media.seekable();
    if (!this.canSeek() || Number.isNaN(position)) throw new Error(t('seeking is not available yet'));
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
    if (document.fullscreenElement === componentElement(this.media)) void document.exitFullscreen().catch(() => {});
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
    if (!this.path || (this.media.currentTime() ?? 0) < 1 || this.media.ended() || this.pendingResume) return;
    const now = Date.now();
    if (now - this.lastSaved < 2000) return;
    this.lastSaved = now;
    this.storage(() => localStorage.setItem(`cloud-torrent:resume:${this.path}`, String(this.media.currentTime())));
  }

  applyResume(): void {
    if (!this.pendingResume) return;
    const duration = this.media.duration();
    if (this.media.readyState() < 1 || duration == null || Number.isNaN(duration) || duration <= this.pendingResume + 1) return;
    const ranges = this.media.seekable();
    if (![...Array(ranges.length).keys()].some(index => ranges.start(index) <= this.pendingResume && ranges.end(index) >= this.pendingResume)) return;
    try {
      this.media.currentTime(this.pendingResume); this.cancelResume();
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

  clearCaptions(revoke = true): void {
    for (const caption of this.captionTracks) {
      if (caption.element) this.media.removeRemoteTextTrack(caption.element);
      caption.element = null;
    }
    if (!revoke) return;
    this.captionController?.abort();
    this.captionController = undefined;
    this.captionLoading = '';
    this.captionError = '';
    ++this.captionGeneration;
    for (const url of this.captionURLs) URL.revokeObjectURL(url);
    this.captionURLs = []; this.captionTracks = []; $('caption-upload').value = '';
    this.selectedSubtitle = ''; this.subtitleStreams = []; this.sidecarSubtitles = [];
    this.nextLocalCaption = 0;
  }

  attachCaptions(): void {
    if (this.preparing) return;
    // Video.js's declarations omit the standard numeric track-list access.
    const tracks = this.media.textTracks() as ReturnType<VideoJSPlayer['textTracks']> & ArrayLike<TextTrack>;
    for (let index = 0; index < tracks.length; index++) {
      const track = tracks[index];
      if (track && (track.kind === 'subtitles' || track.kind === 'captions')) track.mode = 'disabled';
    }
    for (const caption of this.captionTracks) {
      if (!caption.element) {
        // Video.js exposes .track at runtime, but its generated declaration omits it.
        const remote = this.media.addRemoteTextTrack({ kind: 'subtitles', label: caption.label, src: caption.url }, true) as CaptionElement;
        caption.element = remote;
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
    }
  }

  syncSubtitles(): void {
    const select = $('subtitle');
    const supportedStreams = this.subtitleStreams
      .filter(stream => stream.browserCaptions !== false)
      .slice()
      .sort((a, b) => subtitleLanguagePriority(`${a.language || ''} ${a.title || ''}`) - subtitleLanguagePriority(`${b.language || ''} ${b.title || ''}`) || a.index - b.index);
    const unsupportedStreams = this.subtitleStreams.filter(stream => stream.browserCaptions === false);
    const sortedSidecars = this.sidecarSubtitles
      .slice()
      .sort((a, b) => subtitleLanguagePriority(`${a.language || ''} ${a.label}`) - subtitleLanguagePriority(`${b.language || ''} ${b.label}`));
    select.replaceChildren(new Option(t('Off'), ''),
      ...sortedSidecars.map(sidecar => {
        const value = `sidecar:${sidecar.id}`;
        const base = this.sidecarLabel(sidecar);
        const label = value === this.captionLoading ? t('{0} (loading…)', base) : base;
        return new Option(label, value);
      }),
      ...supportedStreams.map(stream => {
        const label = String(stream.index) === this.captionLoading ? t('{0} (loading…)', mediaStreamLabel(stream)) : mediaStreamLabel(stream);
        return new Option(label, String(stream.index));
      }),
      ...this.captionTracks.filter(caption => caption.value.startsWith('local:') || caption.value.startsWith('online:')).map(caption => new Option(caption.label, caption.value)),
      ...unsupportedStreams.map(stream => {
        const option = new Option(t('{0} (not supported in browser)', mediaStreamLabel(stream)), String(stream.index));
        option.disabled = true;
        return option;
      }));
    select.value = this.selectedSubtitle;
    select.disabled = select.options.length === 1;
    $('subtitle-option').hidden = this.panel.classList.contains('audio-only') || select.disabled;
    select.dispatchEvent(new Event('custom-select-sync'));
    this.syncToolStates();
    this.positionMenus();
  }

  async selectSubtitle(value: string): Promise<void> {
    if (!this.path) return;
    const stream = this.subtitleStreams.find(stream => String(stream.index) === value);
    const sidecar = value.startsWith('sidecar:') ? this.sidecarSubtitles.find(item => `sidecar:${item.id}` === value) : undefined;
    if (value && !stream && !sidecar && !this.captionTracks.some(caption => caption.value === value) || stream?.browserCaptions === false) {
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
    const needsFetch = Boolean((stream || sidecar) && !this.captionTracks.some(caption => caption.value === value));
    this.captionLoading = needsFetch ? value : '';
    this.selectedSubtitle = value;
    this.syncSubtitles();
    this.attachCaptions();
    if (!needsFetch) return;
    const controller = new AbortController();
    this.captionController = controller;
    try {
      const query = new URLSearchParams(this.itemId ? { itemId: this.itemId } : { path: this.path });
      const endpoint = sidecar ? '/api/media/sidecar' : '/api/media/subtitles';
      if (sidecar) query.set('file', sidecar.id);
      else query.set('stream', value);
      const response = await request(`${endpoint}?${query}`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(100000)]),
      });
      const text = await response.text();
      if (controller.signal.aborted || generation !== this.captionGeneration) return;
      if (!text.trimStart().startsWith('WEBVTT') || new Blob([text]).size > 5 * 1024 * 1024) throw new Error(t('The server returned invalid or oversized subtitles.'));
      const url = URL.createObjectURL(new Blob([text], { type: 'text/vtt' }));
      this.captionURLs.push(url);
      const label = sidecar ? this.sidecarLabel(sidecar) : mediaStreamLabel(stream!);
      this.captionTracks.push({ value, label, url, element: null });
      this.attachCaptions();
    } catch (error) {
      if (controller.signal.aborted || generation !== this.captionGeneration) return;
      this.selectedSubtitle = this.captionTracks.some(caption => caption.value === previous) ? previous : '';
      this.syncSubtitles();
      this.attachCaptions();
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

  clearMedia(preserveCaptions = false): void {
    clearTimeout(this.jobTimer);
    const preferences = { volume: this.media.volume(), muted: this.media.muted(), rate: this.media.playbackRate() };
    this.media.pause(); this.clearCaptions(!preserveCaptions); this.media.reset();
    this.media.playbackRates(this.playbackRates);
    this.media.volume(preferences.volume); this.media.muted(preferences.muted); this.media.playbackRate(preferences.rate);
  }

  cleanup(): void {
    this.hideMenus();
    $('shortcuts').hidden = true;
    $('shortcuts-toggle').setAttribute('aria-expanded', 'false');
    $('online-subtitles').hidden = true;
    $('online-subtitles-toggle').setAttribute('aria-expanded', 'false');
    this.onlineSubtitlesController?.abort();
    this.onlineSubtitlesController = undefined;
    this.onlineSubtitlesSearched = false;
    this.onlineSubtitleLoading = '';
    $('online-subtitles-results').replaceChildren();
    $('online-subtitles-status').hidden = true;
    $('online-subtitles-status').textContent = '';
    this.lastSaved = 0; this.savePosition(); ++this.generation;
    this.probeController?.abort(); this.clearMedia();
    void this.release(this.job?.id); this.job = null;
    this.path = null; this.preparing = false; this.compatible = false; this.itemId = null; this.itemNavigator = null; this.autoplayRequested = false;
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
    this.path = path; this.playlist = playlist; this.itemId = item?.itemId || null; this.itemNavigator = item?.onNavigate || null;
    const displayName = item?.title || path.split('/').pop() || path;
    const sourceURL = item?.contentURL || fileURL(path);
    const kind = item?.mediaType || fileKind(item?.fileName || (item ? `${displayName}.mp4` : path));
    const conversionAvailable = this.getState().Media?.Available === true;
    this.media.audioOnlyMode(kind === 'audio'); this.panel.classList.toggle('audio-only', kind === 'audio');
    $('audio-option').hidden = true; $('subtitle-option').hidden = true;
    $('caption-upload-option').hidden = kind !== 'video'; $('compatible').hidden = !conversionAvailable;
    $('online-subtitles-toggle').hidden = kind !== 'video';
    $('online-subtitles-query').value = displayName.replace(/\.[a-z0-9]{2,4}$/i, '').replace(/[._]+/g, ' ').trim();
    $('tracks').hidden = kind === 'audio' && !conversionAvailable;
    this.pendingResume = Math.max(0, Number(this.storage(() => localStorage.getItem(`cloud-torrent:resume:${path}`))) || 0);
    this.autoplayRequested = autoplay;
    this.setOptions('audio', [], t('Original audio')); this.syncSubtitles();
    $('title').textContent = displayName; $('title').title = displayName; $('download').href = `${sourceURL}?save=1`;
    $('prev').disabled = playlist.indexOf(path) <= 0; $('next').disabled = playlist.indexOf(path) >= playlist.length - 1;
    $('prev').hidden = $('next').hidden = playlist.length < 2; $('compatible').disabled = false;
    $('compatible').setAttribute('aria-pressed', 'false');
    this.panel.hidden = false; this.onVisibilityChange(true);
    this.positionMenus();
    const inMediaLibrary = !!this.panel.closest('#media-player-slot');
    if (!inMediaLibrary || window.matchMedia('(max-width: 900px)').matches) {
      this.panel.scrollIntoView({ behavior: 'smooth', block: inMediaLibrary ? 'start' : 'nearest' });
    }
    componentElement(this.media).focus({ preventScroll: true });
    this.status(this.pendingResume ? t`Resuming at ${timeLabel(this.pendingResume)}.` : '');
    // Item-ID URLs have no extension for Video.js's source-handler detection.
    const sourceType = item?.fileName ? nativeMediaTypes[extension(item.fileName)] : undefined;
    this.media.src(sourceType ? { src: sourceURL, type: sourceType } : sourceURL); this.media.load();
    // Native playback remains usable without FFmpeg or a successful probe.
    if (conversionAvailable || kind === 'video') {
      const controller = new AbortController(); this.probeController = controller;
      try {
        const infoQuery = item ? `itemId=${encodeURIComponent(item.itemId)}` : `path=${encodeURIComponent(path)}`;
        const info: MediaInfo = await (await request(`/api/media/info?${infoQuery}`, {
          signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
        })).json();
        if (controller.signal.aborted || path !== this.path) return;
        this.sidecarSubtitles = Array.isArray(info.sidecars) ? info.sidecars : [];
        if (conversionAvailable) {
          if (typeof info.duration === 'number' && Number.isFinite(info.duration) && info.duration > 0) this.sourceDuration = info.duration;
          this.updateSeeking();
          this.setOptions('audio', (info.streams || []).filter(stream => stream.type === 'audio'), t('Original audio'));
          this.subtitleStreams = (info.streams || []).filter(stream => stream.type === 'subtitle');
          $('audio-option').hidden = $('audio').options.length < 3;
        }
        this.syncSubtitles();
        $('subtitle-option').hidden = kind !== 'video' || $('subtitle').disabled;
        this.positionMenus();
      } catch (error) {
        if (conversionAvailable && !controller.signal.aborted && path === this.path && !(error instanceof Error && error.name === 'AbortError') && !this.compatible && !this.preparing) {
          this.status(t`Original playback is available. Track information unavailable: ${errorMessage(error)}`, 'warning');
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
    groupPlaylist?: { itemIds: string[]; onSelect: (nextItemId: string, autoplay: boolean) => void },
  ): Promise<void> {
    const key = `item:${itemId}`;
    const keys = groupPlaylist && groupPlaylist.itemIds.length > 1 ? groupPlaylist.itemIds.map(id => `item:${id}`) : [key];
    if (!keys.includes(key)) keys.push(key);
    await this.open(key, keys, autoplay, opener, {
      itemId,
      title,
      fileName,
      mediaType,
      contentURL: `/api/media-library/${encodeURIComponent(itemId)}/content`,
      onNavigate: groupPlaylist && keys.length > 1 ? groupPlaylist.onSelect : undefined,
    });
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

  async prepare(mode: 'auto' | 'transcode'): Promise<void> {
    if (!this.path) return;
    if (!this.getState().Media?.Available) { this.status(missingTools, 'warning'); return; }
    const previousPreparation = this.preparation;
    let finishPreparation!: () => void;
    this.preparation = new Promise<void>(resolve => { finishPreparation = resolve; });
    const path = this.path, generation = ++this.generation;
    const position = this.media.currentTime() || this.pendingResume || 0;
    this.autoplayRequested ||= !this.media.paused();
    this.preparing = true; this.compatible = true; this.clearMedia(true); this.pendingResume = position;
    const previous = this.job; this.job = null; $('compatible').disabled = true;
    $('compatible').setAttribute('aria-pressed', 'true');
    this.status(t('Preparing compatible playback… Seeking becomes available as conversion proceeds.'));
    const payload: Preparation = this.itemId ? { itemId: this.itemId, mode } : { path, mode };
    if ($('audio').value !== '') payload.audio = Number($('audio').value);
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
      this.job = job; void this.checkJob(generation);
    } catch (error) {
      if (generation === this.generation) {
        this.preparing = false; $('compatible').disabled = false;
        this.status(t`Compatible playback failed: ${errorMessage(error)}. Download the original to open in VLC.`, 'warning');
      }
    } finally { finishPreparation(); }
  }

  async checkJob(generation: number): Promise<void> {
    if (generation !== this.generation || !this.job) return;
    const job = this.job;
    if (job.status === 'failed') {
      this.preparing = false; $('compatible').disabled = false;
      this.status(t`Conversion failed: ${job.error || t('Unknown server error')}. Download the original to open in VLC.`, 'warning');
      void this.release(job.id); this.job = null; return;
    }
    if ((job.status === 'ready' || job.status === 'complete') && this.preparing) {
      this.preparing = false; $('compatible').disabled = false; this.loadHLS(job.url || '');
    }
    if (job.status === 'complete') {
      if ($('status').textContent === convertingStatus) this.status('');
      return;
    }
    this.jobTimer = setTimeout(async () => {
      try {
        const update: Partial<MediaJob> = await (await request(`/api/media/jobs/${encodeURIComponent(job.id)}`, {
          signal: AbortSignal.timeout(12000), cache: 'no-store',
        })).json();
        if (generation !== this.generation) return;
        this.job = { ...job, ...update }; void this.checkJob(generation);
      } catch (error) {
        if (generation === this.generation) {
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
    this.status(this.job?.status === 'complete' ? '' : convertingStatus);
    this.media.src({ src: resolved.href, type: 'application/x-mpegURL' });
    this.attachCaptions(); this.media.load();
  }

  async addCaption(file?: File): Promise<void> {
    if (!file || !this.path) return;
    let generation = this.captionGeneration;
    try {
      if (!/\.(srt|vtt|ass|ssa)$/i.test(file.name)) throw new Error(t('Choose a .vtt, .srt, or .ass subtitle file'));
      if (file.size > 5 * 1024 * 1024) throw new Error(t('Subtitle files must be smaller than 5 MB'));
      const content = await file.text();
      if (generation !== this.captionGeneration) return;
      const vtt = /\.(ass|ssa)$/i.test(file.name) ? assToVtt(content) : srtToVtt(content);
      const url = URL.createObjectURL(new Blob([vtt], { type: 'text/vtt' }));
      this.captionURLs.push(url);
      const caption: Caption = { value: `local:${this.nextLocalCaption++}`, label: file.name, url, element: null };
      this.captionTracks.push(caption);
      const selection = this.selectSubtitle(caption.value);
      generation = this.captionGeneration;
      await selection;
      if (generation === this.captionGeneration && !this.preparing && this.selectedSubtitle === caption.value) this.status(t`Local captions loaded: ${file.name}`);
    } catch (error) { if (generation === this.captionGeneration) this.status(errorMessage(error), 'warning'); }
    $('caption-upload').value = '';
  }
}
