import videojs from 'video.js';
import type VideoJSPlayer from 'video.js/dist/types/player';
import type Component from 'video.js/dist/types/component';
import { t, language } from './i18n.js';
import { fileKind, fileURL, mediaStreamLabel, request, srtToVtt, timeLabel } from './utils.js';
import { actionIcon } from './icons.js';
import { element } from './dom.js';
import { renderInto, requiredElement } from './render.js';
import { positionPopover } from './ui-controls.js';
import type { AppState, MediaInfo, MediaJob, MediaStream } from './types.js';

interface PlayerElements {
  dialog: HTMLElement;
  more: HTMLElement;
  close: HTMLButtonElement;
  prev: HTMLButtonElement;
  next: HTMLButtonElement;
  compatible: HTMLButtonElement;
  audio: HTMLSelectElement;
  subtitle: HTMLSelectElement;
  'caption-upload': HTMLInputElement;
  status: HTMLElement;
  shortcuts: HTMLDetailsElement;
  'audio-option': HTMLElement;
  'subtitle-option': HTMLElement;
  'caption-upload-option': HTMLElement;
  tracks: HTMLElement;
  title: HTMLElement;
  download: HTMLAnchorElement;
}
const $ = <K extends keyof PlayerElements>(id: K): PlayerElements[K] => requiredElement<PlayerElements[K]>(`player-${id}`);
const missingTools = t('Install ffmpeg and ffprobe on the server for compatible playback, or download the original to open in VLC.');
type CaptionElement = ReturnType<VideoJSPlayer['addRemoteTextTrack']> & { track: TextTrack };
interface Caption { label: string; url: string; element: CaptionElement | null }
interface PlaybackItem { itemId: string; title: string; contentURL: string }
interface Preparation { path?: string; itemId?: string; mode: 'auto' | 'transcode'; audio?: number; subtitle?: number }

function componentElement(component: Component): HTMLElement {
  const node = component.el();
  if (!(node instanceof HTMLElement)) throw new Error('Video.js control is missing its HTML element.');
  return node;
}
function errorMessage(error: unknown): string { return error instanceof Error ? error.message : String(error); }
function errorStatus(error: unknown): unknown { return typeof error === 'object' && error !== null && 'status' in error ? error.status : undefined; }

export class Player {
  readonly getState: () => AppState;
  readonly onVisibilityChange: (visible: boolean) => void;
  readonly video: HTMLVideoElement;
  readonly playbackRates = [0.5, 0.75, 1, 1.25, 1.5, 2];
  readonly media: VideoJSPlayer;
  readonly panel: HTMLElement;
  readonly heading: HTMLElement;
  readonly settings: Component;
  readonly menuObserver: MutationObserver;
  readonly menuResizeObserver: ResizeObserver;
  generation = 0;
  captionURLs: string[] = [];
  captionTracks: Caption[] = [];
  pendingReleases = new Set<string>();
  releasing = new Map<string, Promise<boolean>>();
  path: string | null = null;
  playlist: string[] = [];
  itemId: string | null = null;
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
      playbackRates: this.playbackRates, disablePictureInPicture: true, experimentalSvgIcons: true,
      userActions: { hotkeys: false },
      controlBar: { pictureInPictureToggle: false, skipButtons: { backward: 10, forward: 10 } },
    });
    const root = componentElement(this.media);
    root.tabIndex = 0;
    root.setAttribute('aria-describedby', 'player-keyboard-help');
    root.setAttribute('aria-keyshortcuts', 'Space k j l ArrowLeft ArrowRight ArrowUp ArrowDown Home End 0 1 2 3 4 5 6 7 8 9 m f Escape');
    this.panel = $('dialog');
    const heading = this.panel.querySelector<HTMLElement>('.player-heading');
    if (!heading) throw new Error('Required player heading not found.');
    this.heading = heading;
    const controls = this.media.getChild('ControlBar');
    if (!controls) throw new Error('Video.js control bar not found.');
    this.settings = controls.addChild('Button', { controlText: t('Playback settings') }, controls.children().indexOf(controls.getChild('FullscreenToggle')));
    const settings = componentElement(this.settings);
    settings.id = 'player-settings';
    const icon = element('span');
    settings.append(icon);
    renderInto(icon, actionIcon('settings'));
    settings.setAttribute('popovertarget', 'player-more');
    settings.setAttribute('aria-expanded', 'false');
    root.append($('more'));
    $('more').addEventListener('toggle', event => {
      if (!(event instanceof ToggleEvent)) return;
      settings.setAttribute('aria-expanded', String(event.newState === 'open'));
      if (event.newState === 'open') { this.media.userActive(true); positionPopover($('more'), settings); }
    });
    $('more').addEventListener('click', event => event.stopPropagation());
    $('more').addEventListener('keydown', event => {
      if (event.key === 'Escape' && !event.defaultPrevented &&
        !(event.target instanceof Element && event.target.closest('[role="combobox"]'))) {
        event.preventDefault(); $('more').hidePopover(); settings.focus();
      }
      event.stopPropagation();
    });
    document.addEventListener('pointerdown', event => {
      const children: Component[] = controls.children();
      for (const control of children) {
        if (control instanceof videojs.getComponent('MenuButton') && event.target instanceof Node &&
          !control.el().contains(event.target) && 'unpressButton' in control && typeof control.unpressButton === 'function') {
          control.unpressButton();
        }
      }
    }, true);
    const activateControls = (): void => { this.panel.classList.remove('controls-idle'); this.media.userActive(true); };
    this.media.on('useractive', activateControls);
    this.media.on('userinactive', () => {
      if (root.querySelector('.vjs-lock-showing, :popover-open')) { this.media.userActive(true); return; }
      if (!this.media.paused() && !this.panel.classList.contains('audio-only') && !this.heading.contains(document.activeElement)) this.panel.classList.add('controls-idle');
    });
    this.media.on('pause', () => this.panel.classList.remove('controls-idle'));
    this.panel.addEventListener('pointermove', activateControls, { passive: true });
    this.panel.addEventListener('focusin', activateControls);
    $('close').addEventListener('click', () => this.close());
    $('prev').addEventListener('click', () => this.navigate(-1));
    $('next').addEventListener('click', () => this.navigate(1));
    $('compatible').addEventListener('click', () => { void this.prepare('transcode'); });
    for (const id of ['audio', 'subtitle'] as const) $(id).addEventListener('change', () => { void this.prepare('auto'); });
    $('caption-upload').addEventListener('change', () => { void this.addCaption($('caption-upload').files?.[0]); });
    this.media.on('loadedmetadata', () => { if (this.path) this.applyResume(); });
    this.media.on('durationchange', () => this.applyResume());
    this.media.on('progress', () => this.applyResume());
    this.media.on('canplay', () => { this.applyResume(); this.autoPlay(); });
    this.media.on('timeupdate', () => this.savePosition());
    this.media.on('ended', () => {
      this.panel.classList.remove('controls-idle');
      this.storage(() => localStorage.removeItem(`cloud-torrent:resume:${this.path}`));
      if (this.path && this.playlist.indexOf(this.path) < this.playlist.length - 1) this.navigate(1, true);
    });
    this.media.on('error', () => {
      if (!this.path || this.preparing) return;
      if (this.compatible) {
        const detail = this.media.error()?.message || t('unknown playback error');
        this.status(t`Compatible playback could not continue (${detail}). Retry conversion or download the original.`);
        return;
      }
      if (this.getState().Media?.Available) void this.prepare('transcode');
      else this.status(t`Your browser cannot play this file. ${missingTools}`);
    });
    this.panel.addEventListener('keydown', event => this.handleKeyDown(event), true);
    const positionMenus = (): void => {
      cancelAnimationFrame(this.menuFrame);
      this.menuFrame = requestAnimationFrame(() => this.positionMenus());
    };
    // Video.js rebuilds menus after source resets and caption changes.
    this.menuObserver = new MutationObserver(records => {
      if (records.some(record => record.type === 'childList' ||
        record.target instanceof Element && record.target.matches('.vjs-menu, .vjs-menu-button-popup'))) positionMenus();
    });
    this.menuObserver.observe(root, { subtree: true, childList: true, attributes: true, attributeFilter: ['class'] });
    window.addEventListener('resize', positionMenus);
    document.addEventListener('scroll', positionMenus, { capture: true, passive: true });
    window.visualViewport?.addEventListener('resize', positionMenus);
    window.visualViewport?.addEventListener('scroll', positionMenus);
    document.addEventListener('fullscreenchange', positionMenus);
    this.menuResizeObserver = new ResizeObserver(positionMenus);
    this.menuResizeObserver.observe(root); this.menuResizeObserver.observe($('more'));
    $('shortcuts').addEventListener('toggle', positionMenus);
    this.media.on('playerresize', positionMenus);
    window.addEventListener('pagehide', () => this.cleanup());
  }

  positionMenus(): void {
    if (this.panel.hidden) return;
    if ($('more').matches(':popover-open')) positionPopover($('more'), componentElement(this.settings));
    for (const control of this.media.el().querySelectorAll('.vjs-menu-button-popup')) {
      const menu = control.querySelector<HTMLElement>('.vjs-menu-content');
      if (!menu || (!control.classList.contains('vjs-hover') && !menu.parentElement?.classList.contains('vjs-lock-showing'))) continue;
      positionPopover(menu, control, { align: 'center', maxHeight: 280 });
    }
  }

  status(message: string): void { $('status').textContent = message; }

  handleKeyDown(event: KeyboardEvent): void {
    if (!this.path || this.panel.hidden || event.defaultPrevented || event.isComposing || event.ctrlKey || event.altKey || event.metaKey) return;
    const target = event.target;
    if (!(target instanceof HTMLElement) || target.isContentEditable ||
      target.closest('input, select, textarea, [role="textbox"], [role="combobox"], .vjs-menu, #player-more, .vjs-menu-button.vjs-hover')) return;
    const key = event.key.toLowerCase();
    if (event.shiftKey && !['k', 'j', 'l', 'm', 'f'].includes(key)) return;
    const arrows: Record<string, number> = { arrowleft: -5, arrowright: 5, j: -10, l: 10 };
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

  seek(position: number): void {
    const ranges = this.media.seekable();
    if (this.preparing || !ranges.length || Number.isNaN(position)) throw new Error(t('seeking is not available yet'));
    const bounded = Math.max(ranges.start(0), Math.min(ranges.end(ranges.length - 1), position));
    let closest = bounded, distance = Infinity;
    // Converting streams can expose only part of a file, with gaps.
    for (let index = 0; index < ranges.length; index++) {
      const candidate = Math.max(ranges.start(index), Math.min(ranges.end(index), bounded));
      if (Math.abs(candidate - bounded) < distance) { closest = candidate; distance = Math.abs(candidate - bounded); }
    }
    this.pendingResume = 0; this.media.currentTime(closest);
  }

  close(restoreFocus = true): void {
    if (this.panel.hidden && !this.path) return;
    const opener = this.opener;
    this.panel.hidden = true; this.cleanup(); this.onVisibilityChange(false);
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
      if (generation === this.generation && !this.preparing) this.status(t`Automatic playback was blocked: ${errorMessage(error)}. Press play in the player to continue.`);
    });
  }

  async safely(callback: () => unknown): Promise<void> {
    const previous = $('status').textContent || '', generation = this.generation;
    try {
      await callback();
      if (generation === this.generation && previous.startsWith(t('Playback action unavailable:')) && $('status').textContent === previous) this.status('');
    } catch (error) {
      if (generation === this.generation) this.status(t`Playback action unavailable: ${errorMessage(error)}. Try the player controls or download the original.`);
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
    if (this.media.readyState() < 1 || duration == null || !Number.isFinite(duration) || duration <= this.pendingResume + 1) return;
    const ranges = this.media.seekable();
    if (![...Array(ranges.length).keys()].some(index => ranges.start(index) <= this.pendingResume && ranges.end(index) >= this.pendingResume)) return;
    try {
      this.media.currentTime(this.pendingResume); this.pendingResume = 0;
      if ($('status').textContent?.startsWith(t('Resuming at '))) this.status('');
    } catch (error) {
      if (!this.seekWarned) { console.warn(t('Resume seeking is not yet available; playback will retry when more media is ready.'), error); this.seekWarned = true; }
    }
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
        console.warn(message); this.status(message);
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
    for (const url of this.captionURLs) URL.revokeObjectURL(url);
    this.captionURLs = []; this.captionTracks = []; $('caption-upload').value = '';
  }

  attachCaptions(): void {
    for (const caption of this.captionTracks) {
      if (caption.element) continue;
      // Video.js exposes .track at runtime, but its generated declaration omits it.
      caption.element = this.media.addRemoteTextTrack({ kind: 'subtitles', label: caption.label, src: caption.url }, true) as CaptionElement;
      caption.element.track.mode = 'showing';
      caption.element.addEventListener('error', () => {
        if (this.captionURLs.includes(caption.url)) this.status(t('The subtitle file could not be read. Check that it contains valid WebVTT or SRT captions.'));
      });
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
    if ($('more').matches(':popover-open')) $('more').hidePopover();
    this.lastSaved = 0; this.savePosition(); ++this.generation;
    this.probeController?.abort(); this.clearMedia();
    void this.release(this.job?.id); this.job = null;
    this.path = null; this.preparing = false; this.compatible = false; this.itemId = null; this.autoplayRequested = false;
    this.panel.classList.remove('controls-idle');
  }

  setOptions(id: 'audio' | 'subtitle', streams: MediaStream[], initial: string): void {
    const select = $(id);
    select.replaceChildren(new Option(initial, ''));
    for (const stream of streams) select.add(new Option(mediaStreamLabel(stream), String(stream.index)));
    select.disabled = streams.length === 0;
    select.dispatchEvent(new Event('custom-select-sync'));
  }

  async open(path: string, playlist: string[], autoplay = false, opener = this.opener, item: PlaybackItem | null = null): Promise<void> {
    this.cleanup(); $('shortcuts').open = false; this.opener = opener;
    this.path = path; this.playlist = playlist; this.itemId = item?.itemId || null;
    const displayName = item?.title || path.split('/').pop() || path;
    const sourceURL = item?.contentURL || fileURL(path);
    const kind = fileKind(item ? `${displayName}.mp4` : path), conversionAvailable = this.getState().Media?.Available === true;
    this.media.audioOnlyMode(kind === 'audio'); this.panel.classList.toggle('audio-only', kind === 'audio');
    $('audio-option').hidden = true; $('subtitle-option').hidden = true;
    $('caption-upload-option').hidden = kind !== 'video'; $('compatible').hidden = !conversionAvailable;
    $('tracks').hidden = kind === 'audio' && !conversionAvailable;
    this.pendingResume = Math.max(0, Number(this.storage(() => localStorage.getItem(`cloud-torrent:resume:${path}`))) || 0);
    this.autoplayRequested = autoplay;
    this.setOptions('audio', [], t('Original audio')); this.setOptions('subtitle', [], t('Off'));
    $('title').textContent = displayName; $('title').title = displayName; $('download').href = `${sourceURL}?save=1`;
    $('prev').disabled = playlist.indexOf(path) <= 0; $('next').disabled = playlist.indexOf(path) >= playlist.length - 1;
    $('prev').hidden = $('next').hidden = playlist.length < 2; $('compatible').disabled = false;
    this.panel.hidden = false; this.onVisibilityChange(true);
    this.panel.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    componentElement(this.media).focus({ preventScroll: true });
    this.status(this.pendingResume ? t`Resuming at ${timeLabel(this.pendingResume)}.` : '');
    this.media.src(sourceURL); this.media.load();
    // Native playback remains usable without FFmpeg or a successful probe.
    if (this.getState().Media?.Available) {
      const controller = new AbortController(); this.probeController = controller;
      try {
        const infoQuery = item ? `itemId=${encodeURIComponent(item.itemId)}` : `path=${encodeURIComponent(path)}`;
        const info: MediaInfo = await (await request(`/api/media/info?${infoQuery}`, {
          signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
        })).json();
        if (controller.signal.aborted || path !== this.path) return;
        this.setOptions('audio', (info.streams || []).filter(stream => stream.type === 'audio'), t('Original audio'));
        this.setOptions('subtitle', (info.streams || []).filter(stream => stream.type === 'subtitle'), t('Off'));
        $('audio-option').hidden = $('audio').options.length < 3;
        $('subtitle-option').hidden = kind !== 'video' || $('subtitle').disabled;
      } catch (error) {
        if (!controller.signal.aborted && path === this.path && !(error instanceof Error && error.name === 'AbortError') && !this.compatible && !this.preparing) {
          this.status(t`Original playback is available. Track information unavailable: ${errorMessage(error)}`);
        }
      }
    }
  }

  async openItem(itemId: string, title: string, autoplay = false, opener = this.opener): Promise<void> {
    const key = `item:${itemId}`;
    await this.open(key, [key], autoplay, opener, { itemId, title, contentURL: `/api/media-library/${encodeURIComponent(itemId)}/content` });
  }

  navigate(direction: number, autoplay = !this.media.paused()): void {
    const path = this.path ? this.playlist[this.playlist.indexOf(this.path) + direction] : undefined;
    if (path) void this.open(path, this.playlist, autoplay);
  }

  async prepare(mode: 'auto' | 'transcode'): Promise<void> {
    if (!this.path) return;
    if (!this.getState().Media?.Available) { this.status(missingTools); return; }
    const previousPreparation = this.preparation;
    let finishPreparation!: () => void;
    this.preparation = new Promise<void>(resolve => { finishPreparation = resolve; });
    const path = this.path, generation = ++this.generation;
    const position = this.media.currentTime() || this.pendingResume || 0;
    this.autoplayRequested ||= !this.media.paused();
    this.preparing = true; this.compatible = true; this.clearMedia(true); this.pendingResume = position;
    const previous = this.job; this.job = null; $('compatible').disabled = true;
    this.status(t('Preparing compatible playback… Seeking becomes available as conversion proceeds.'));
    const payload: Preparation = this.itemId ? { itemId: this.itemId, mode } : { path, mode };
    if ($('audio').value !== '') payload.audio = Number($('audio').value);
    if ($('subtitle').value !== '') payload.subtitle = Number($('subtitle').value);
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
        this.status(t`Compatible playback failed: ${errorMessage(error)}. Download the original to open in VLC.`);
      }
    } finally { finishPreparation(); }
  }

  async checkJob(generation: number): Promise<void> {
    if (generation !== this.generation || !this.job) return;
    const job = this.job;
    if (job.status === 'failed') {
      this.preparing = false; $('compatible').disabled = false;
      this.status(t`Conversion failed: ${job.error || t('Unknown server error')}. Download the original to open in VLC.`);
      void this.release(job.id); this.job = null; return;
    }
    if ((job.status === 'ready' || job.status === 'complete') && this.preparing) {
      this.preparing = false; $('compatible').disabled = false; this.loadHLS(job.url || '');
    }
    if (job.status === 'complete') return;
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
          this.status(t`Conversion status unavailable: ${errorMessage(error)}. Retry compatible playback or download the original.`);
        }
      }
    }, 1000);
  }

  loadHLS(url: string): void {
    let resolved: URL;
    try {
      resolved = new URL(url, location.origin);
      if (resolved.origin !== location.origin || !resolved.pathname.startsWith('/media/')) throw new Error();
    } catch { this.status(t('The server returned an invalid playback URL. Download the original instead.')); return; }
    this.status(t('Compatible playback · seeking becomes available as conversion proceeds. Press play to begin.'));
    this.media.src({ src: resolved.href, type: 'application/x-mpegURL' });
    this.attachCaptions(); this.media.load();
  }

  async addCaption(file?: File): Promise<void> {
    if (!file || !this.path) return;
    const generation = this.generation;
    try {
      if (!/\.(srt|vtt)$/i.test(file.name)) throw new Error(t('Choose a .vtt or .srt subtitle file'));
      if (file.size > 5 * 1024 * 1024) throw new Error(t('Subtitle files must be smaller than 5 MB'));
      const content = await file.text();
      if (generation !== this.generation) return;
      const url = URL.createObjectURL(new Blob([srtToVtt(content)], { type: 'text/vtt' }));
      this.captionURLs.push(url);
      const caption: Caption = { label: file.name, url, element: null };
      this.captionTracks.push(caption); this.attachCaptions();
      const tracks = this.media.textTracks();
      // Video.js declares the length but omits the list's numeric properties.
      for (let index = 0; index < tracks.length; index++) {
        const textTrack: unknown = Reflect.get(tracks, String(index));
        if (typeof textTrack !== 'object' || textTrack === null || !('mode' in textTrack)) {
          throw new Error(t('The subtitle file could not be read. Check that it contains valid WebVTT or SRT captions.'));
        }
        textTrack.mode = textTrack === caption.element?.track ? 'showing' : 'disabled';
      }
      this.status(t`Local captions loaded: ${file.name}`);
    } catch (error) { if (generation === this.generation) this.status(errorMessage(error)); }
    $('caption-upload').value = '';
  }
}
