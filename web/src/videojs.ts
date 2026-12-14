import '@videojs/html/i18n';
import '@videojs/html/i18n/locales/zh-CN/register';
import '@videojs/html/video/player';
import '@videojs/html/media/hlsjs-video';
import '@videojs/html/ui/container';
import '@videojs/html/ui/controls';
import '@videojs/html/ui/controls-content';
import '@videojs/html/ui/play-button';
import '@videojs/html/ui/mute-button';
import '@videojs/html/ui/volume-slider';
import '@videojs/html/ui/time-slider';
import '@videojs/html/ui/slider-track';
import '@videojs/html/ui/slider-buffer';
import '@videojs/html/ui/slider-fill';
import '@videojs/html/ui/slider-thumb';
import '@videojs/html/ui/slider-preview';
import '@videojs/html/ui/slider-value';
import '@videojs/html/ui/time-group';
import '@videojs/html/ui/time';
import '@videojs/html/ui/time-separator';
import '@videojs/html/ui/fullscreen-button';
import '@videojs/html/ui/buffering-indicator';
import { registerIcons } from '@videojs/html/icons/element/register';
import type { HlsJsVideoElement } from '@videojs/html/media/hlsjs-video';
import type { VideoPlayerElement } from '@videojs/html/video';
import { element } from './dom';
import { t } from './i18n';
import { isTopAlignedCue, timeLabel } from './utils';

const CINEMA_ICONS = {
  play: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M7.6 5.45c0-1.18 1.28-1.92 2.31-1.33l9.94 5.74c1.02.59 1.02 2.07 0 2.66l-9.94 5.74c-1.03.59-2.31-.15-2.31-1.33V5.45Z"/></svg>',
  pause: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><rect x="6" y="4.5" width="4.4" height="15" rx="1.7"/><rect x="13.6" y="4.5" width="4.4" height="15" rx="1.7"/></svg>',
  restart: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.5 12a7.5 7.5 0 1 0 2.2-5.3L4.5 8.9"/><path d="M4.5 4.2v4.7h4.7"/></svg>',
  seek: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 28 28" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5.4 11A9.5 9.5 0 1 0 14 5.5"/><path d="M16.7 2.8 13.7 5.5 16.7 8.2"/></svg>',
  spinner: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" aria-hidden="true"><circle cx="12" cy="12" r="9" opacity="0.22"/><path d="M12 3a9 9 0 0 1 9 9"/></svg>',
  'volume-high': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.95" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M11 5.6 6.7 9.2H3.8A1.3 1.3 0 0 0 2.5 10.5v3a1.3 1.3 0 0 0 1.3 1.3h2.9L11 18.4V5.6Z" fill="currentColor" stroke="none"/><path d="M15.1 8.8a4.6 4.6 0 0 1 0 6.4"/><path d="M18.1 6.1a8.4 8.4 0 0 1 0 11.8"/></svg>',
  'volume-low': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.95" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M11 5.6 6.7 9.2H3.8A1.3 1.3 0 0 0 2.5 10.5v3a1.3 1.3 0 0 0 1.3 1.3h2.9L11 18.4V5.6Z" fill="currentColor" stroke="none"/><path d="M15.4 8.8a4.6 4.6 0 0 1 0 6.4"/></svg>',
  'volume-off': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M11 5.6 6.7 9.2H3.8A1.3 1.3 0 0 0 2.5 10.5v3a1.3 1.3 0 0 0 1.3 1.3h2.9L11 18.4V5.6Z" fill="currentColor" stroke="none"/><path d="m16 9.2 5.4 5.6M21.4 9.2 16 14.8"/></svg>',
  'fullscreen-enter': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.05" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.5 9V5.8A1.3 1.3 0 0 1 5.8 4.5H9"/><path d="M15 4.5h3.2a1.3 1.3 0 0 1 1.3 1.3V9"/><path d="M19.5 15v3.2a1.3 1.3 0 0 1-1.3 1.3H15"/><path d="M9 19.5H5.8a1.3 1.3 0 0 1-1.3-1.3V15"/></svg>',
  'fullscreen-exit': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.05" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9 4.5v3.2A1.3 1.3 0 0 1 7.7 9H4.5"/><path d="M19.5 9h-3.2A1.3 1.3 0 0 1 15 7.7V4.5"/><path d="M15 19.5v-3.2a1.3 1.3 0 0 1 1.3-1.3h3.2"/><path d="M4.5 15h3.2A1.3 1.3 0 0 1 9 16.3v3.2"/></svg>',
} as const;

registerIcons('neutral', CINEMA_ICONS);

export interface PlayerSource {
  src: string;
  type?: string;
}

export interface PlayerError {
  code?: number;
  message?: string;
}

export interface AudioTrackItem {
  id?: string;
  label?: string;
  language?: string;
  enabled: boolean;
}

export interface AudioTrackListLike extends ArrayLike<AudioTrackItem> {
  addEventListener?: (type: string, listener: () => void) => void;
  removeEventListener?: (type: string, listener: () => void) => void;
}

export interface TimeSliderControlElement extends HTMLElement {
  disabled: boolean;
  step: number;
  largeStep: number;
}

export interface ProgressControlBridge {
  el(): HTMLElement;
  holderEl(): TimeSliderControlElement;
  enabled(): boolean;
  enable(): void;
  disable(): void;
  setStepSeconds(seconds: number): void;
}

export interface VirtualTimelineConfig {
  duration: number;
  offset: number;
  onSeek: (targetSeconds: number) => void;
}

export interface ControlMenuBridge {
  root: HTMLElement;
  button: HTMLButtonElement;
  menu: HTMLElement;
  content: HTMLUListElement;
  isOpen(): boolean;
  open(): void;
  close(fromKeyboard?: boolean): void;
}

const HLS_TYPES = new Set([
  'application/x-mpegurl',
  'application/vnd.apple.mpegurl',
  'application/mpegurl',
  'audio/mpegurl',
  'audio/x-mpegurl',
]);

const MEDIA_EVENTS = new Set([
  'abort', 'canplay', 'canplaythrough', 'durationchange', 'emptied', 'ended',
  'loadeddata', 'loadedmetadata', 'loadstart', 'pause', 'play', 'playing', 'progress',
  'ratechange', 'seeked', 'seeking', 'stalled', 'suspend', 'timeupdate', 'volumechange', 'waiting',
]);

function isHlsSource(src: string, type?: string): boolean {
  if (type) return HLS_TYPES.has((type.split(';')[0] ?? '').trim().toLowerCase());
  return /\.m3u8(?:[?#]|$)/i.test(src);
}

function mediaIcon(name: string, className: string): HTMLElement {
  const icon = document.createElement('media-icon');
  icon.setAttribute('family', 'neutral');
  icon.setAttribute('name', name);
  icon.setAttribute('aria-hidden', 'true');
  icon.className = className;
  return icon;
}

export class AdaptiveSkipButton {
  readonly el: HTMLButtonElement;
  readonly value: HTMLElement;
  private available = true;
  private seconds = 0;

  constructor(readonly direction: -1 | 1, readonly jump: () => void) {
    this.el = element('button', {
      type: 'button',
      class: `vjs-control vjs-button vjs-adaptive-skip ${direction === -1 ? 'vjs-adaptive-backward' : 'vjs-adaptive-forward'}`,
    });
    this.el.append(mediaIcon('seek', 'vjs-svg-icon'));
    this.value = element('span', { class: 'vjs-adaptive-skip-value', 'aria-hidden': 'true' });
    this.el.append(this.value);
    this.el.addEventListener('click', () => {
      if (this.available) this.jump();
    });
  }

  update(seconds: number, available: boolean): void {
    this.available = available;
    this.seconds = seconds;
    if (this.value.textContent !== String(seconds)) {
      this.value.textContent = String(seconds);
    }
    this.refreshLabel();
    this.el.disabled = !available;
    this.el.setAttribute('aria-disabled', String(!available));
  }

  refreshLabel(): void {
    if (this.seconds <= 0) return;
    const label = this.direction === -1 ? t`Skip backward ${this.seconds} seconds` : t`Skip forward ${this.seconds} seconds`;
    if (this.el.getAttribute('aria-label') !== label) {
      this.el.setAttribute('aria-label', label);
      this.el.setAttribute('data-tooltip', label);
    }
  }
}

export interface VideoJS10Options {
  language: string;
  playbackRates: number[];
  onTextTrackDisplayUpdate?: () => void;
  onStageClick?: (event: MouseEvent) => boolean;
  onStageToggle?: (playing: boolean) => void;
}

type PlayerEventHandler = (event?: Event) => void;

export class VideoJS10Player {
  readonly i18nEl: HTMLElement;
  readonly playerEl: VideoPlayerElement;
  readonly containerEl: HTMLElement;
  readonly hlsjsEl: HlsJsVideoElement;
  readonly videoEl: HTMLVideoElement;
  readonly controlsEl: HTMLElement;
  readonly controlBarEl: HTMLElement;
  readonly playButtonEl: HTMLElement;
  readonly muteButtonEl: HTMLElement;
  readonly fullscreenButtonEl: HTMLElement;
  readonly timeGroupEl: HTMLElement;
  readonly textTrackDisplayEl: HTMLElement;
  readonly textTrackInnerEl: HTMLElement;
  readonly progress: ProgressControlBridge;
  readonly speedMenu: ControlMenuBridge;

  private readonly timeSliderEl: TimeSliderControlElement;
  private readonly sliderBufferEl: HTMLElement;
  private readonly sliderFillEl: HTMLElement;
  private readonly sliderThumbEl: HTMLElement;
  private readonly sliderPreviewEl: HTMLElement;
  private readonly sliderThumbPreviewEl: HTMLElement;
  private readonly sliderTooltipEl: HTMLElement;
  private trickplayCues: { start: number; end: number; url: string; x: number; y: number; w: number; h: number }[] = [];
  private trickplayLoadId = 0;
  private readonly virtualTimeGroupEl: HTMLElement;
  private readonly virtualCurrentTimeEl: HTMLElement;
  private readonly virtualDurationEl: HTMLElement;
  private readonly progressControlEl: HTMLElement;
  private readonly speedValueEl: HTMLElement;
  private readonly listeners = new Map<string, Set<PlayerEventHandler>>();
  private readonly audioTrackCallbacks = new Set<() => void>();
  private readonly boundMediaEvents = new Set<string>();
  private readonly resizeObserver: ResizeObserver;
  private readonly storeUnsubscribe: () => void;
  private readonly onTextTrackDisplayUpdate?: () => void;
  private readonly onStageClick?: (event: MouseEvent) => boolean;
  private readonly onStageToggle?: (playing: boolean) => void;

  private rates: number[];
  private currentSourceState: PlayerSource = { src: '', type: '' };
  private customError: PlayerError | null = null;
  private audioOnly = false;
  private userActiveState = true;
  private fullscreenState = false;
  private progressEnabled = true;
  private progressStepSeconds = 5;
  private virtualTimeline: VirtualTimelineConfig | null = null;
  private virtualDraggingPointerId: number | null = null;
  private virtualDragTarget: number | null = null;
  private lastRenderedCueSignature = '';
  private wiredAudioTrackList: AudioTrackListLike | null = null;
  private readonly handleAudioTrackAdded = (): void => {
    for (const cb of this.audioTrackCallbacks) cb();
  };
  private readonly handleDocumentFullscreenChange = (): void => {
    const inFs = document.fullscreenElement === this.containerEl || document.fullscreenElement === this.playerEl;
    if (inFs !== this.fullscreenState) {
      this.fullscreenState = inFs;
      this.containerEl.classList.toggle('vjs-fullscreen', inFs);
      this.emit('fullscreenchange');
    }
  };

  constructor(host: HTMLElement, options: VideoJS10Options) {
    this.rates = [...options.playbackRates];
    this.onTextTrackDisplayUpdate = options.onTextTrackDisplayUpdate;
    this.onStageClick = options.onStageClick;
    this.onStageToggle = options.onStageToggle;

    this.i18nEl = document.createElement('media-i18n');
    this.i18nEl.setAttribute('lang', options.language);

    this.playerEl = document.createElement('video-player') as VideoPlayerElement;
    this.playerEl.setAttribute('keep-alive', '');

    this.containerEl = document.createElement('media-container');
    this.containerEl.id = 'video';
    this.containerEl.className = 'video-js vjs10-player vjs-fluid vjs-paused vjs-user-active';
    this.containerEl.tabIndex = 0;

    this.hlsjsEl = document.createElement('hlsjs-video') as HlsJsVideoElement;
    this.hlsjsEl.setAttribute('keep-alive', '');
    this.hlsjsEl.setAttribute('preload', 'metadata');
    this.hlsjsEl.setAttribute('stream-type', 'on-demand');

    this.videoEl = element('video', {
      slot: 'media',
      class: 'vjs-tech',
      playsinline: true,
      preload: 'metadata',
      disablepictureinpicture: true,
      disableremoteplayback: true,
    });
    this.hlsjsEl.append(this.videoEl);

    this.textTrackInnerEl = element('div');
    this.textTrackDisplayEl = element('div', { class: 'vjs-text-track-display', 'aria-hidden': 'true' }, this.textTrackInnerEl);

    const buffering = document.createElement('media-buffering-indicator');
    buffering.className = 'vjs10-buffering';
    buffering.setAttribute('aria-hidden', 'true');
    buffering.append(mediaIcon('spinner', 'vjs10-spinner-icon'));

    const bigPlay = document.createElement('media-play-button');
    bigPlay.className = 'vjs-big-play-button';
    bigPlay.append(
      mediaIcon('play', 'vjs10-icon vjs10-play-icon'),
      mediaIcon('restart', 'vjs10-icon vjs10-restart-icon'),
    );

    this.controlsEl = document.createElement('media-controls');
    this.controlsEl.className = 'vjs10-controls';
    this.controlBarEl = document.createElement('media-controls-content');
    this.controlBarEl.className = 'vjs-control-bar';

    this.timeSliderEl = document.createElement('media-time-slider') as TimeSliderControlElement;
    this.timeSliderEl.className = 'vjs-progress-holder vjs-slider';
    this.timeSliderEl.tabIndex = -1;
    this.timeSliderEl.step = 5;
    this.timeSliderEl.largeStep = 10;

    const sliderTrack = document.createElement('media-slider-track');
    sliderTrack.className = 'vjs10-slider-track';
    const sliderBuffer = document.createElement('media-slider-buffer');
    sliderBuffer.className = 'vjs-load-progress';
    const sliderFill = document.createElement('media-slider-fill');
    sliderFill.className = 'vjs-play-progress';
    sliderTrack.append(sliderBuffer, sliderFill);
    this.sliderBufferEl = sliderBuffer;
    this.sliderFillEl = sliderFill;

    const sliderThumb = document.createElement('media-slider-thumb');
    sliderThumb.className = 'vjs10-slider-thumb';
    this.sliderThumbEl = sliderThumb;

    const sliderPreview = document.createElement('media-slider-preview');
    sliderPreview.className = 'vjs-mouse-display';
    sliderPreview.setAttribute('overflow', 'clamp');
    const sliderValue = document.createElement('media-slider-value');
    sliderValue.setAttribute('type', 'pointer');
    sliderValue.className = 'vjs-time-tooltip';
    const thumbPreview = element('div', { class: 'vjs-trickplay-thumb', hidden: true });
    const virtualTooltip = element('span', { class: 'vjs-time-tooltip vjs-virtual-tooltip', hidden: true }, '0:00');
    sliderPreview.append(thumbPreview, sliderValue, virtualTooltip);
    this.sliderPreviewEl = sliderPreview;
    this.sliderThumbPreviewEl = thumbPreview;
    this.sliderTooltipEl = virtualTooltip;

    this.timeSliderEl.append(sliderTrack, sliderThumb, sliderPreview);
    this.progressControlEl = element('div', {
      class: 'vjs-progress-control vjs-control',
      'aria-disabled': 'false',
    }, this.timeSliderEl);

    const fractionForClientX = (clientX: number): number | null => {
      const rect = this.timeSliderEl.getBoundingClientRect();
      if (rect.width <= 0) return null;
      return Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
    };

    const seekGrowingWindow = (clientX: number): boolean => {
      if (!this.progressEnabled) return true;
      const dur = this.duration();
      if (Number.isFinite(dur) && dur > 0) return false;
      const ranges = this.seekable();
      let start = Infinity;
      let end = -Infinity;
      for (let i = 0; i < ranges.length; i++) {
        const s = ranges.start(i);
        const e = ranges.end(i);
        if (Number.isFinite(s) && Number.isFinite(e) && e > s) {
          if (s < start) start = s;
          if (e > end) end = e;
        }
      }
      if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return true;
      const fraction = fractionForClientX(clientX);
      if (fraction === null) return true;
      this.currentTime(start + fraction * (end - start));
      return true;
    };
    let growingPointerId: number | null = null;
    this.timeSliderEl.addEventListener('pointerdown', event => {
      if (event.button !== 0) return;
      if (this.virtualTimeline) {
        event.preventDefault();
        event.stopImmediatePropagation();
        if (!this.progressEnabled) return;
        const fraction = fractionForClientX(event.clientX);
        if (fraction === null) return;
        this.virtualDraggingPointerId = event.pointerId;
        this.virtualDragTarget = fraction * this.virtualTimeline.duration;
        this.timeSliderEl.setAttribute('data-dragging', '');
        this.timeSliderEl.setPointerCapture?.(event.pointerId);
        this.paintVirtualDrag(fraction, this.virtualDragTarget);
        return;
      }
      if (seekGrowingWindow(event.clientX)) {
        event.preventDefault();
        event.stopImmediatePropagation();
        growingPointerId = event.pointerId;
        this.timeSliderEl.setPointerCapture?.(event.pointerId);
      }
    }, true);
    this.timeSliderEl.addEventListener('pointermove', event => {
      const fraction = fractionForClientX(event.clientX);
      if (this.virtualTimeline) {
        if (fraction !== null) {
          const previewSec = fraction * this.virtualTimeline.duration;
          this.sliderPreviewEl.style.left = `${(fraction * 100).toFixed(3)}%`;
          this.sliderTooltipEl.textContent = timeLabel(previewSec);
          this.paintTrickplayAt(previewSec);
          this.timeSliderEl.setAttribute('data-pointing', '');
          if (this.virtualDraggingPointerId === event.pointerId) {
            event.preventDefault();
            event.stopImmediatePropagation();
            this.virtualDragTarget = previewSec;
            this.paintVirtualDrag(fraction, previewSec);
          }
        }
        return;
      }
      if (fraction !== null) {
        const dur = this.duration();
        if (Number.isFinite(dur) && dur > 0) {
          this.paintTrickplayAt(fraction * dur);
        }
      }
      if (growingPointerId !== event.pointerId) return;
      if (seekGrowingWindow(event.clientX)) {
        event.preventDefault();
        event.stopImmediatePropagation();
      }
    }, true);
    this.timeSliderEl.addEventListener('pointerleave', () => {
      if (this.virtualTimeline && this.virtualDraggingPointerId === null) {
        this.timeSliderEl.removeAttribute('data-pointing');
      }
    }, true);
    const endVirtualDrag = (event: PointerEvent, commit: boolean) => {
      if (this.virtualDraggingPointerId !== event.pointerId) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      const target = this.virtualDragTarget;
      this.virtualDraggingPointerId = null;
      this.virtualDragTarget = null;
      this.timeSliderEl.removeAttribute('data-dragging');
      if (commit && target !== null && this.virtualTimeline) {
        this.virtualTimeline.onSeek(target);
      } else {
        this.syncVirtualTimelineUI();
      }
    };
    const endGrowingDrag = (event: PointerEvent) => {
      if (this.virtualDraggingPointerId === event.pointerId) {
        endVirtualDrag(event, event.type === 'pointerup');
        return;
      }
      if (growingPointerId === event.pointerId) {
        growingPointerId = null;
      }
    };
    this.timeSliderEl.addEventListener('pointerup', endGrowingDrag, true);
    this.timeSliderEl.addEventListener('pointercancel', endGrowingDrag, true);
    this.timeSliderEl.addEventListener('click', event => {
      if (this.virtualTimeline || !this.progressEnabled || !Number.isFinite(this.duration())) {
        event.preventDefault();
        event.stopImmediatePropagation();
      }
    }, true);
    this.timeSliderEl.addEventListener('keydown', event => {
      if (event.altKey || event.ctrlKey || event.metaKey) return;
      const step = this.progressStepSeconds > 0 ? this.progressStepSeconds : 5;
      let delta: number | null = null;
      let targetEdge: 'start' | 'end' | null = null;
      if (event.key === 'ArrowRight' || event.key === 'ArrowUp') delta = step;
      else if (event.key === 'ArrowLeft' || event.key === 'ArrowDown') delta = -step;
      else if (event.key === 'PageUp') delta = step * 2;
      else if (event.key === 'PageDown') delta = -step * 2;
      else if (event.key === 'Home') targetEdge = 'start';
      else if (event.key === 'End') targetEdge = 'end';
      else return;
      event.preventDefault();
      event.stopImmediatePropagation();
      if (!this.progressEnabled) return;
      if (this.virtualTimeline) {
        const current = this.currentTime();
        const base = this.virtualTimeline.offset + (Number.isFinite(current) ? current : 0);
        const next = targetEdge === 'start' ? 0 : targetEdge === 'end' ? this.virtualTimeline.duration : base + (delta ?? 0);
        this.virtualTimeline.onSeek(Math.max(0, Math.min(this.virtualTimeline.duration, next)));
        return;
      }
      const ranges = this.seekable();
      let start = Infinity;
      let end = -Infinity;
      for (let i = 0; i < ranges.length; i++) {
        const s = ranges.start(i);
        const e = ranges.end(i);
        if (Number.isFinite(s) && Number.isFinite(e) && e >= s) {
          if (s < start) start = s;
          if (e > end) end = e;
        }
      }
      if (!Number.isFinite(start) || !Number.isFinite(end)) {
        const dur = this.duration();
        if (!Number.isFinite(dur) || dur <= 0) return;
        start = 0;
        end = dur;
      }
      if (end <= start) return;
      const current = this.currentTime();
      const base = Number.isFinite(current) ? current : start;
      const next = targetEdge === 'start' ? start : targetEdge === 'end' ? end : base + (delta ?? 0);
      this.currentTime(Math.max(start, Math.min(end, next)));
    }, true);

    this.progress = {
      el: () => this.progressControlEl,
      holderEl: () => this.timeSliderEl,
      enabled: () => this.progressEnabled,
      enable: () => {
        this.progressEnabled = true;
        this.timeSliderEl.disabled = false;
        this.progressControlEl.setAttribute('aria-disabled', 'false');
      },
      disable: () => {
        this.progressEnabled = false;
        this.timeSliderEl.disabled = true;
        this.progressControlEl.setAttribute('aria-disabled', 'true');
      },
      setStepSeconds: (seconds: number) => {
        this.progressStepSeconds = seconds;
        this.timeSliderEl.step = seconds;
        this.timeSliderEl.largeStep = seconds * 2;
      },
    };

    this.playButtonEl = document.createElement('media-play-button');
    this.playButtonEl.className = 'vjs-play-control vjs-control vjs-button';
    this.playButtonEl.setAttribute('data-tooltip', t('Play / Pause'));
    this.playButtonEl.append(
      mediaIcon('play', 'vjs10-icon vjs10-play-icon'),
      mediaIcon('pause', 'vjs10-icon vjs10-pause-icon'),
      mediaIcon('restart', 'vjs10-icon vjs10-restart-icon'),
    );

    const muteBtn = document.createElement('media-mute-button');
    this.muteButtonEl = muteBtn;
    muteBtn.className = 'vjs-mute-control vjs-control vjs-button';
    muteBtn.setAttribute('data-tooltip', t('Mute / Unmute'));
    muteBtn.append(
      mediaIcon('volume-off', 'vjs10-icon vjs10-volume-off-icon'),
      mediaIcon('volume-low', 'vjs10-icon vjs10-volume-low-icon'),
      mediaIcon('volume-high', 'vjs10-icon vjs10-volume-high-icon'),
    );

    const volumeSlider = document.createElement('media-volume-slider') as HTMLElement & {
      step: number;
      largeStep: number;
    };
    volumeSlider.className = 'vjs-volume-bar vjs-slider vjs-slider-horizontal';
    volumeSlider.tabIndex = -1;
    volumeSlider.step = 10;
    volumeSlider.largeStep = 20;
    volumeSlider.addEventListener('keydown', event => {
      if (event.altKey || event.ctrlKey || event.metaKey) return;
      let next: number | null = null;
      const current = this.muted() ? 0 : this.volume();
      if (event.key === 'ArrowUp' || event.key === 'ArrowRight') next = Math.min(1, Math.round((current + 0.1) * 100) / 100);
      else if (event.key === 'ArrowDown' || event.key === 'ArrowLeft') next = Math.max(0, Math.round((current - 0.1) * 100) / 100);
      else if (event.key === 'PageUp') next = Math.min(1, Math.round((current + 0.2) * 100) / 100);
      else if (event.key === 'PageDown') next = Math.max(0, Math.round((current - 0.2) * 100) / 100);
      else if (event.key === 'Home') next = 0;
      else if (event.key === 'End') next = 1;
      else return;
      event.preventDefault();
      event.stopImmediatePropagation();
      if (next > 0 && this.muted()) this.muted(false);
      this.volume(next);
    }, true);
    const volumeTrack = document.createElement('media-slider-track');
    volumeTrack.className = 'vjs10-volume-track';
    const volumeFill = document.createElement('media-slider-fill');
    volumeFill.className = 'vjs-volume-level';
    volumeTrack.append(volumeFill);
    const volumeThumb = document.createElement('media-slider-thumb');
    volumeThumb.className = 'vjs10-volume-thumb';
    volumeSlider.append(volumeTrack, volumeThumb);

    const volumeControl = element('div', { class: 'vjs-volume-control vjs-control vjs-volume-horizontal' }, volumeSlider);
    const volumePanel = element('div', { class: 'vjs-volume-panel vjs-control vjs-volume-panel-horizontal' }, muteBtn, volumeControl);

    const timeGroup = document.createElement('media-time-group');
    this.timeGroupEl = timeGroup;
    timeGroup.className = 'vjs10-time-group';
    timeGroup.setAttribute('data-tooltip', t('Click duration to toggle remaining time'));
    const currentTimeEl = document.createElement('media-time');
    currentTimeEl.setAttribute('type', 'current');
    currentTimeEl.className = 'vjs-current-time vjs-time-control vjs-control';
    const timeSep = document.createElement('media-time-separator');
    timeSep.className = 'vjs-time-divider';
    timeSep.textContent = '/';
    const durationEl = document.createElement('media-time');
    durationEl.setAttribute('type', 'duration');
    durationEl.setAttribute('toggle', '');
    durationEl.className = 'vjs-duration vjs-time-control vjs-control';
    this.virtualCurrentTimeEl = element('span', { class: 'vjs-virtual-current vjs-time-control vjs-control' }, '0:00');
    this.virtualDurationEl = element('span', { class: 'vjs-virtual-duration vjs-time-control vjs-control' }, '0:00');
    this.virtualTimeGroupEl = element(
      'span',
      { class: 'vjs-virtual-time-group', hidden: true },
      this.virtualCurrentTimeEl,
      element('span', { class: 'vjs-time-divider' }, '/'),
      this.virtualDurationEl,
    );
    timeGroup.append(currentTimeEl, timeSep, durationEl, this.virtualTimeGroupEl);

    this.speedValueEl = element('span', { class: 'vjs-playback-rate-value', 'aria-hidden': 'true' }, '1x');
    const speedBtn = element('button', {
      type: 'button',
      class: 'vjs-playback-rate vjs-menu-button vjs-menu-button-popup vjs-button',
      'aria-haspopup': 'true',
      'aria-expanded': 'false',
      'aria-label': t('Playback Rate'),
      'data-tooltip': t('Playback Rate'),
    }, this.speedValueEl);
    const speedList = element('ul', { class: 'vjs-menu-content', role: 'menu' });
    const speedMenuEl = element('div', { class: 'vjs-menu' }, speedList);
    const speedRoot = element('div', {
      class: 'vjs-playback-rate vjs-menu-button vjs-menu-button-popup vjs-control vjs-button',
    }, speedBtn, speedMenuEl);

    let speedOpenedByKeyboard = false;
    this.speedMenu = {
      root: speedRoot,
      button: speedBtn,
      menu: speedMenuEl,
      content: speedList,
      isOpen: () => speedMenuEl.classList.contains('vjs-lock-showing'),
      open: () => {
        speedOpenedByKeyboard = speedBtn.matches(':focus-visible');
        speedMenuEl.classList.add('vjs-lock-showing');
        speedBtn.setAttribute('aria-expanded', 'true');
        this.userActive(true);
      },
      close: (fromKeyboard = false) => {
        speedMenuEl.classList.remove('vjs-lock-showing');
        speedBtn.setAttribute('aria-expanded', 'false');
        if (speedList.matches(':popover-open')) speedList.hidePopover();
        if (fromKeyboard) {
          if (speedOpenedByKeyboard) {
            if (speedMenuEl.contains(document.activeElement)) speedBtn.focus({ preventScroll: true });
          } else if (speedRoot.contains(document.activeElement) && document.activeElement instanceof HTMLElement) {
            document.activeElement.blur();
          }
        }
        speedOpenedByKeyboard = false;
      },
    };
    speedBtn.addEventListener('click', event => {
      event.stopPropagation();
      if (this.speedMenu.isOpen()) this.speedMenu.close();
      else this.speedMenu.open();
    });
    speedRoot.addEventListener('keydown', event => {
      if (event.key === 'Escape' && this.speedMenu.isOpen()) {
        event.preventDefault();
        event.stopPropagation();
        this.speedMenu.close(true);
      }
    });
    this.renderSpeedMenu();

    this.fullscreenButtonEl = document.createElement('media-fullscreen-button');
    this.fullscreenButtonEl.className = 'vjs-fullscreen-control vjs-control vjs-button';
    this.fullscreenButtonEl.setAttribute('data-tooltip', t('Fullscreen'));
    this.fullscreenButtonEl.append(
      mediaIcon('fullscreen-enter', 'vjs10-icon vjs10-fs-enter-icon'),
      mediaIcon('fullscreen-exit', 'vjs10-icon vjs10-fs-exit-icon'),
    );

    this.controlBarEl.append(
      this.progressControlEl,
      this.playButtonEl,
      volumePanel,
      timeGroup,
      speedRoot,
      this.fullscreenButtonEl,
    );
    this.controlsEl.append(this.controlBarEl);

    this.containerEl.append(
      this.hlsjsEl,
      this.textTrackDisplayEl,
      buffering,
      bigPlay,
      this.controlsEl,
    );
    // Prevent Video.js 10's immediate mouseleave auto-hide from dismissing
    // sibling player overlays (such as .player-heading / #player-close) or
    // hiding controls during smooth scrollIntoView; the 2s inactivity timer
    // still fades controls cleanly during playback.
    this.containerEl.addEventListener('mouseleave', event => {
      event.stopImmediatePropagation();
    });

    this.playerEl.append(this.containerEl);
    this.i18nEl.append(this.playerEl);
    host.append(this.i18nEl);

    // Expose typed reference directly on the Video.js 10 container for inspection.
    (this.containerEl as HTMLElement & { vjs10?: VideoJS10Player }).vjs10 = this;

    // Bind core playback state classes and caption refreshes.
    this.videoEl.addEventListener('play', () => {
      this.containerEl.classList.add('vjs-has-started', 'vjs-playing');
      this.containerEl.classList.remove('vjs-paused', 'vjs-ended');
      this.userActive(true);
    });
    this.videoEl.addEventListener('playing', () => {
      this.containerEl.classList.add('vjs-has-started', 'vjs-playing');
      this.containerEl.classList.remove('vjs-paused', 'vjs-ended');
    });
    this.videoEl.addEventListener('pause', () => {
      this.containerEl.classList.remove('vjs-playing');
      this.containerEl.classList.add('vjs-paused');
    });
    this.videoEl.addEventListener('ended', () => {
      this.containerEl.classList.remove('vjs-playing');
      this.containerEl.classList.add('vjs-paused', 'vjs-ended');
    });
    this.videoEl.addEventListener('ratechange', () => this.renderSpeedMenu());
    this.videoEl.addEventListener('timeupdate', () => {
      this.refreshTextTrackDisplay();
      this.syncVirtualTimelineUI();
    });
    this.videoEl.addEventListener('progress', () => this.syncVirtualTimelineUI());
    this.videoEl.addEventListener('durationchange', () => this.syncVirtualTimelineUI());
    this.videoEl.addEventListener('loadedmetadata', () => this.syncVirtualTimelineUI());
    this.videoEl.addEventListener('seeked', () => {
      this.refreshTextTrackDisplay();
      this.syncVirtualTimelineUI();
    });
    this.videoEl.addEventListener('emptied', () => {
      this.containerEl.classList.remove('vjs-has-started', 'vjs-playing', 'vjs-ended');
      this.containerEl.classList.add('vjs-paused');
      this.refreshTextTrackDisplay();
    });
    this.videoEl.addEventListener('error', () => {
      this.containerEl.classList.add('vjs-error');
    });
    this.hlsjsEl.addEventListener('error', event => {
      this.containerEl.classList.add('vjs-error');
      this.emit('error', event);
    });
    this.hlsjsEl.addEventListener('loadedmetadata', () => this.wireAudioTrackList());
    this.hlsjsEl.addEventListener('sourcechange', () => this.wireAudioTrackList());

    // Click on stage toggles playback unless handled by overlays/controls/VR/hold.
    this.containerEl.addEventListener('click', event => {
      if (event.defaultPrevented || event.button !== 0) return;
      const target = event.target instanceof Element ? event.target : null;
      if (target && target.closest('.vjs-control-bar, .vjs-big-play-button, .player-heading, #player-studio, #player-shortcuts, #player-online-subtitles, #player-skip-chapter, #player-up-next, button, a, input, select, label, [role="menu"]')) {
        return;
      }
      if (this.onStageClick?.(event) === false) return;
      if (this.paused()) {
        this.onStageToggle?.(true);
        void Promise.resolve(this.play()).catch(() => {});
      } else {
        this.onStageToggle?.(false);
        this.pause();
      }
    });

    // Double-click on stage toggles fullscreen (except in audio-only mode).
    this.containerEl.addEventListener('dblclick', event => {
      if (this.audioOnly) return;
      const target = event.target instanceof Element ? event.target : null;
      if (target && target.closest('.vjs-control-bar, .vjs-big-play-button, .player-heading, #player-studio, #player-shortcuts, #player-online-subtitles, #player-skip-chapter, #player-up-next, button, a, input, select, label')) {
        return;
      }
      if (this.isFullscreen()) void Promise.resolve(this.exitFullscreen()).catch(() => {});
      else void Promise.resolve(this.requestFullscreen()).catch(() => {});
    });

    // Track Video.js 10 store user activity & fullscreen state.
    this.storeUnsubscribe = this.playerEl.store.subscribe(() => {
      const state = this.playerEl.store.state as {
        userActive?: boolean;
        isFullscreen?: boolean;
      };
      if (typeof state.userActive === 'boolean' && state.userActive !== this.userActiveState) {
        this.applyUserActive(state.userActive, true);
      }
      if (typeof state.isFullscreen === 'boolean' && state.isFullscreen !== this.fullscreenState) {
        this.fullscreenState = state.isFullscreen;
        this.containerEl.classList.toggle('vjs-fullscreen', this.fullscreenState);
        this.emit('fullscreenchange');
      }
    });

    document.addEventListener('fullscreenchange', this.handleDocumentFullscreenChange);

    this.resizeObserver = new ResizeObserver(() => this.updateLayoutClasses());
    this.resizeObserver.observe(this.containerEl);
    this.updateLayoutClasses();
  }

  get engine(): unknown {
    return (this.hlsjsEl as unknown as { engine?: unknown }).engine ?? null;
  }

  get engineName(): string | undefined {
    return (this.hlsjsEl as unknown as { engineName?: string }).engineName;
  }

  el(): HTMLElement {
    return this.containerEl;
  }

  language(): string;
  language(lang: string): void;
  language(lang?: string): string | void {
    if (lang === undefined) return (this.i18nEl.getAttribute('lang') || 'en').toLowerCase();
    this.setLanguage(lang);
  }

  setLanguage(lang: string): void {
    this.i18nEl.setAttribute('lang', lang);
    this.playButtonEl.setAttribute('data-tooltip', t('Play / Pause'));
    this.muteButtonEl.setAttribute('data-tooltip', t('Mute / Unmute'));
    this.timeGroupEl.setAttribute('data-tooltip', t('Click duration to toggle remaining time'));
    this.speedMenu.button.setAttribute('aria-label', t('Playback Rate'));
    this.speedMenu.button.setAttribute('data-tooltip', t('Playback Rate'));
    this.fullscreenButtonEl.setAttribute('data-tooltip', t('Fullscreen'));
  }

  on(events: string | string[], handler: PlayerEventHandler): void {
    const names = Array.isArray(events) ? events : events.split(/\s+/).filter(Boolean);
    for (const name of names) {
      let set = this.listeners.get(name);
      if (!set) {
        set = new Set();
        this.listeners.set(name, set);
      }
      set.add(handler);
      if (MEDIA_EVENTS.has(name) && !this.boundMediaEvents.has(name)) {
        this.boundMediaEvents.add(name);
        this.videoEl.addEventListener(name, event => this.emit(name, event));
      }
    }
  }

  trigger(name: string): void {
    if (name === 'useractive') {
      this.applyUserActive(true, false);
      this.emit('useractive');
      return;
    }
    if (name === 'userinactive') {
      this.applyUserActive(false, false);
      this.emit('userinactive');
      return;
    }
    if (name === 'texttrackchange') {
      this.refreshTextTrackDisplay();
    }
    this.emit(name);
  }

  private emit(name: string, event?: Event): void {
    const set = this.listeners.get(name);
    if (!set) return;
    for (const handler of [...set]) handler(event);
  }

  private applyUserActive(active: boolean, emitEvent: boolean): void {
    this.userActiveState = active;
    this.containerEl.classList.toggle('vjs-user-active', active);
    this.containerEl.classList.toggle('vjs-user-inactive', !active);
    if (emitEvent) this.emit(active ? 'useractive' : 'userinactive');
  }

  private updateLayoutClasses(): void {
    const width = this.containerEl.getBoundingClientRect().width || this.containerEl.clientWidth;
    if (!width) return;
    const classes = ['vjs-layout-tiny', 'vjs-layout-x-small', 'vjs-layout-small', 'vjs-layout-medium', 'vjs-layout-large'];
    let active = 'vjs-layout-large';
    if (width <= 210) active = 'vjs-layout-tiny';
    else if (width <= 320) active = 'vjs-layout-x-small';
    else if (width <= 425) active = 'vjs-layout-small';
    else if (width <= 768) active = 'vjs-layout-medium';
    for (const cls of classes) this.containerEl.classList.toggle(cls, cls === active);
    this.emit('playerresize');
  }

  private wireAudioTrackList(): void {
    const list = this.audioTracks();
    if (!list || list === this.wiredAudioTrackList) return;
    this.wiredAudioTrackList?.removeEventListener?.('addtrack', this.handleAudioTrackAdded);
    this.wiredAudioTrackList = list;
    list.addEventListener?.('addtrack', this.handleAudioTrackAdded);
    if (list.length > 0) this.handleAudioTrackAdded();
  }

  onAudioTracksChange(callback: () => void): void {
    this.audioTrackCallbacks.add(callback);
  }

  audioTracks(): AudioTrackListLike | undefined {
    const hlsTracks = (this.hlsjsEl as unknown as { audioTracks?: AudioTrackListLike }).audioTracks;
    if (hlsTracks) return hlsTracks;
    return (this.videoEl as HTMLVideoElement & { audioTracks?: AudioTrackListLike }).audioTracks;
  }

  src(source?: string | PlayerSource): string | void {
    if (source === undefined) return this.currentSourceState.src;
    const normalized: PlayerSource = typeof source === 'string' ? { src: source } : { src: source.src, type: source.type };
    this.currentSourceState = { src: normalized.src, type: normalized.type ?? '' };
    this.customError = null;
    this.containerEl.classList.remove('vjs-error');

    if (!normalized.src) {
      this.reset();
      return;
    }

    if (isHlsSource(normalized.src, normalized.type)) {
      this.hlsjsEl.streamType = 'on-demand';
      this.hlsjsEl.source = {
        src: normalized.src,
        type: 'application/x-mpegURL',
        engine: {
          hlsJs: {
            liveDurationInfinity: false,
            startPosition: 0,
            // Growing FFmpeg EVENT conversion playlists are on-demand encodings,
            // never live broadcasts; anchor liveSyncPosition to the start so
            // playback never jumps ahead to the live edge.
            liveSyncDuration: 1e9,
            backBufferLength: 60,
          },
        },
      };
    } else {
      // Force native HTMLMediaElement playback for non-HLS sources (including
      // extensionless /api/media-library/<id>/content URLs) so HlsJsAdapter
      // never falls back to M3U8 inference or emits unrecognized MIME warnings.
      this.hlsjsEl.source = {
        src: normalized.src,
        preferPlayback: 'native',
      };
    }
  }

  currentSource(): PlayerSource {
    return { ...this.currentSourceState };
  }

  load(): void {
    void this.hlsjsEl.load();
    this.wireAudioTrackList();
  }

  reset(): void {
    this.pause();
    this.setVirtualTimeline(null);
    this.currentSourceState = { src: '', type: '' };
    this.customError = null;
    this.containerEl.classList.remove('vjs-error', 'vjs-has-started', 'vjs-playing', 'vjs-ended');
    this.containerEl.classList.add('vjs-paused');
    // Switching to an empty native source tears down any active hls.js MSE instance.
    this.hlsjsEl.source = { src: '', preferPlayback: 'native' };
    const clearVideoAttr = () => {
      if (this.currentSourceState.src) return;
      this.videoEl.removeAttribute('src');
      this.videoEl.load();
    };
    const loadPromise = this.hlsjsEl.load();
    clearVideoAttr();
    void loadPromise.then(clearVideoAttr).catch(() => {});
    this.refreshTextTrackDisplay();
  }

  play(): Promise<void> | undefined {
    return this.videoEl.play();
  }

  pause(): void {
    this.videoEl.pause();
  }

  paused(): boolean {
    return this.videoEl.paused;
  }

  ended(): boolean {
    return this.videoEl.ended;
  }

  seeking(): boolean {
    return this.videoEl.seeking;
  }

  readyState(): number {
    return this.videoEl.readyState;
  }

  currentTime(): number;
  currentTime(seconds: number): void;
  currentTime(seconds?: number): number | void {
    if (seconds === undefined) return this.videoEl.currentTime;
    this.videoEl.currentTime = seconds;
  }

  duration(): number {
    return this.videoEl.duration;
  }

  setTrickplayUrl(vttUrl: string | null): void {
    this.trickplayLoadId++;
    const loadId = this.trickplayLoadId;
    this.trickplayCues = [];
    this.sliderThumbPreviewEl.hidden = true;
    this.sliderThumbPreviewEl.style.backgroundImage = '';
    if (!vttUrl) return;
    void fetch(vttUrl, { credentials: 'same-origin' })
      .then(res => (res.ok ? res.text() : ''))
      .then(text => {
        if (!text || loadId !== this.trickplayLoadId) return;
        const cues: typeof this.trickplayCues = [];
        const lines = text.replace(/\r\n?/g, '\n').split('\n');
        const parseTs = (s: string) => {
          const p = s.trim().split(':').map(Number);
          return p.length === 3 ? p[0] * 3600 + p[1] * 60 + p[2] : p.length === 2 ? p[0] * 60 + p[1] : NaN;
        };
        for (let i = 0; i < lines.length; i++) {
          const line = lines[i].trim();
          if (!line.includes('-->')) continue;
          const [a, b] = line.split('-->');
          const start = parseTs(a);
          const end = parseTs(b);
          const next = (lines[i + 1] || '').trim();
          const m = next.match(/^(.+)#xywh=(\d+),(\d+),(\d+),(\d+)$/);
          if (m && Number.isFinite(start) && Number.isFinite(end)) {
            cues.push({ start, end, url: m[1], x: Number(m[2]), y: Number(m[3]), w: Number(m[4]), h: Number(m[5]) });
          }
        }
        this.trickplayCues = cues;
      })
      .catch(() => { /* optional thumbnail storyboard */ });
  }

  private paintTrickplayAt(seconds: number): void {
    if (this.trickplayCues.length === 0 || !Number.isFinite(seconds)) {
      this.sliderThumbPreviewEl.hidden = true;
      return;
    }
    const cue = this.trickplayCues.find(c => seconds >= c.start && seconds < c.end) ?? this.trickplayCues[this.trickplayCues.length - 1];
    if (!cue) {
      this.sliderThumbPreviewEl.hidden = true;
      return;
    }
    this.sliderThumbPreviewEl.hidden = false;
    this.sliderThumbPreviewEl.style.width = `${cue.w}px`;
    this.sliderThumbPreviewEl.style.height = `${cue.h}px`;
    this.sliderThumbPreviewEl.style.backgroundImage = `url("${cue.url}")`;
    this.sliderThumbPreviewEl.style.backgroundPosition = `-${cue.x}px -${cue.y}px`;
  }

  setVirtualTimeline(config: VirtualTimelineConfig | null): void {
    this.virtualTimeline = config && Number.isFinite(config.duration) && config.duration > 0 ? config : null;
    this.virtualDraggingPointerId = null;
    this.virtualDragTarget = null;
    this.timeSliderEl.removeAttribute('data-dragging');
    if (!this.virtualTimeline) {
      this.timeSliderEl.removeAttribute('data-virtual');
      this.sliderTooltipEl.hidden = true;
      this.timeGroupEl.removeAttribute('data-virtual');
      this.virtualTimeGroupEl.hidden = true;
      this.sliderFillEl.style.width = '';
      this.sliderBufferEl.style.width = '';
      this.sliderThumbEl.style.left = '';
      this.sliderPreviewEl.style.left = '';
      return;
    }
    this.timeSliderEl.setAttribute('data-virtual', '1');
    this.sliderTooltipEl.hidden = false;
    this.timeGroupEl.setAttribute('data-virtual', '1');
    this.virtualTimeGroupEl.hidden = false;
    this.syncVirtualTimelineUI();
  }

  private paintVirtualDrag(fraction: number, targetSec: number): void {
    const pct = `${(Math.max(0, Math.min(1, fraction)) * 100).toFixed(3)}%`;
    this.sliderFillEl.style.width = pct;
    this.sliderThumbEl.style.left = pct;
    this.sliderPreviewEl.style.left = pct;
    this.sliderTooltipEl.textContent = timeLabel(targetSec);
    this.virtualCurrentTimeEl.textContent = timeLabel(targetSec);
  }

  syncVirtualTimelineUI(): void {
    const vt = this.virtualTimeline;
    if (!vt || vt.duration <= 0) return;
    if (this.virtualDraggingPointerId !== null) return;
    const raw = this.videoEl.currentTime;
    const realTime = Math.max(0, Math.min(vt.duration, vt.offset + (Number.isFinite(raw) ? raw : 0)));
    let maxBuf = 0;
    const ranges = this.videoEl.seekable;
    for (let i = 0; i < ranges.length; i++) {
      const end = ranges.end(i);
      if (Number.isFinite(end) && end > maxBuf) maxBuf = end;
    }
    if (maxBuf === 0) {
      const buf = this.videoEl.buffered;
      for (let i = 0; i < buf.length; i++) {
        const end = buf.end(i);
        if (Number.isFinite(end) && end > maxBuf) maxBuf = end;
      }
    }
    const realBuffer = Math.max(realTime, Math.min(vt.duration, vt.offset + maxBuf));
    const fillPct = `${((realTime / vt.duration) * 100).toFixed(3)}%`;
    const bufPct = `${((realBuffer / vt.duration) * 100).toFixed(3)}%`;
    this.sliderFillEl.style.width = fillPct;
    this.sliderThumbEl.style.left = fillPct;
    this.sliderBufferEl.style.width = bufPct;
    this.virtualCurrentTimeEl.textContent = timeLabel(realTime);
    this.virtualDurationEl.textContent = timeLabel(vt.duration);
  }

  seekable(): TimeRanges {
    return this.videoEl.seekable;
  }

  volume(): number;
  volume(level: number): void;
  volume(level?: number): number | void {
    if (level === undefined) return this.videoEl.volume;
    this.videoEl.volume = Math.max(0, Math.min(1, level));
  }

  muted(): boolean;
  muted(muted: boolean): void;
  muted(muted?: boolean): boolean | void {
    if (muted === undefined) return this.videoEl.muted;
    this.videoEl.muted = muted;
  }

  playbackRate(): number;
  playbackRate(rate: number): void;
  playbackRate(rate?: number): number | void {
    if (rate === undefined) return this.videoEl.playbackRate;
    this.videoEl.playbackRate = rate;
    this.renderSpeedMenu();
  }

  playbackRates(rates?: number[]): number[] {
    if (rates) {
      this.rates = [...rates];
      this.renderSpeedMenu();
    }
    return [...this.rates];
  }

  audioOnlyMode(): boolean;
  audioOnlyMode(enabled: boolean): void;
  audioOnlyMode(enabled?: boolean): boolean | void {
    if (enabled === undefined) return this.audioOnly;
    this.audioOnly = enabled;
    this.containerEl.classList.toggle('vjs-audio-only-mode', enabled);
    if (enabled) this.controlsEl.setAttribute('visibility', 'always');
    else this.controlsEl.removeAttribute('visibility');
  }

  isFullscreen(): boolean {
    if ('fullscreenElement' in document) {
      return document.fullscreenElement === this.containerEl || document.fullscreenElement === this.playerEl;
    }
    return this.fullscreenState;
  }

  requestFullscreen(): Promise<void> {
    const storeState = this.playerEl.store.state as { requestFullscreen?: () => Promise<void> };
    if (storeState.requestFullscreen) return Promise.resolve(storeState.requestFullscreen());
    if (this.containerEl.requestFullscreen) return Promise.resolve(this.containerEl.requestFullscreen());
    return Promise.resolve();
  }

  exitFullscreen(): Promise<void> {
    const storeState = this.playerEl.store.state as { exitFullscreen?: () => Promise<void> };
    if (storeState.exitFullscreen) return Promise.resolve(storeState.exitFullscreen());
    if (document.fullscreenElement && document.exitFullscreen) return Promise.resolve(document.exitFullscreen());
    return Promise.resolve();
  }

  userActive(): boolean;
  userActive(active: boolean): void;
  userActive(active?: boolean): boolean | void {
    if (active === undefined) return this.userActiveState;
    const storeState = this.playerEl.store.state as { toggleControls?: (forceShow?: boolean) => boolean };
    storeState.toggleControls?.(active);
    this.containerEl.classList.toggle('vjs-user-active', active);
    this.containerEl.classList.toggle('vjs-user-inactive', !active);
    if (active !== this.userActiveState) {
      this.applyUserActive(active, true);
    }
  }

  error(): PlayerError | null;
  error(err: PlayerError | null): void;
  error(err?: PlayerError | null): PlayerError | null | void {
    if (err === undefined) {
      if (this.customError) return this.customError;
      const adapterErr = (this.hlsjsEl as unknown as { error?: PlayerError | null }).error;
      if (adapterErr) return adapterErr;
      return this.videoEl.error;
    }
    this.customError = err;
    this.containerEl.classList.toggle('vjs-error', Boolean(err));
    if (err) this.emit('error');
  }

  textTracks(): TextTrackList {
    return this.videoEl.textTracks;
  }

  remoteTextTrackEls(): HTMLTrackElement[] {
    return Array.from(this.videoEl.querySelectorAll<HTMLTrackElement>('track'));
  }

  addRemoteTextTrack(options: { kind: string; label: string; src: string }, _manualCleanup?: boolean): HTMLTrackElement {
    const trackEl = document.createElement('track');
    trackEl.kind = options.kind;
    trackEl.label = options.label;
    trackEl.src = options.src;
    this.videoEl.append(trackEl);
    trackEl.track.addEventListener('cuechange', () => this.refreshTextTrackDisplay());
    trackEl.addEventListener('load', () => this.refreshTextTrackDisplay());
    return trackEl;
  }

  removeRemoteTextTrack(trackEl: HTMLTrackElement): void {
    if (trackEl.track) trackEl.track.mode = 'disabled';
    trackEl.remove();
    this.refreshTextTrackDisplay();
  }

  refreshTextTrackDisplay(): void {
    const active: Array<VTTCue & { displayState?: HTMLElement }> = [];
    const signatureParts: string[] = [];
    const tracks = this.videoEl.textTracks;
    for (let i = 0; i < tracks.length; i++) {
      const track = tracks[i];
      if (!track || track.mode !== 'showing') continue;
      if (track.kind !== 'subtitles' && track.kind !== 'captions') continue;
      const activeCues = track.activeCues;
      if (!activeCues) continue;
      for (let j = 0; j < activeCues.length; j++) {
        const cue = activeCues[j] as VTTCue & { displayState?: HTMLElement };
        if (!cue) continue;
        active.push(cue);
        signatureParts.push(`${i}:${cue.startTime}:${cue.endTime}:${String(cue.line)}:${cue.text ?? ''}`);
      }
    }
    const signature = signatureParts.join('\u001f');
    if (signature !== this.lastRenderedCueSignature) {
      this.lastRenderedCueSignature = signature;
      const fragment = document.createDocumentFragment();
      const topBoxes: HTMLElement[] = [];
      const bottomBoxes: HTMLElement[] = [];
      for (const cue of active) {
        const cueBox = element('div', { class: 'vjs-text-track-cue' });
        const cueInner = element('div');
        if (typeof cue.getCueAsHTML === 'function') {
          const dom = cue.getCueAsHTML();
          for (const node of dom.querySelectorAll<HTMLElement>('*')) {
            node.removeAttribute('size');
            if (node.style.fontSize) node.style.fontSize = '';
            if (node.style.lineHeight) node.style.lineHeight = '';
          }
          cueInner.append(dom);
        } else {
          cueInner.textContent = cue.text ?? '';
        }
        const isTop = isTopAlignedCue(cue);
        if (isTop) cueBox.setAttribute('data-cue-top', '1');
        cueBox.append(cueInner);
        cue.displayState = cueBox;
        if (isTop) topBoxes.push(cueBox);
        else bottomBoxes.push(cueBox);
      }
      if (topBoxes.length > 0) {
        const topStack = element('div', { class: 'vjs-text-track-top-stack' });
        topStack.append(...topBoxes);
        fragment.append(topStack);
      }
      fragment.append(...bottomBoxes);
      this.textTrackInnerEl.replaceChildren(fragment);
    }
    this.onTextTrackDisplayUpdate?.();
  }

  private renderSpeedMenu(): void {
    const current = this.videoEl.playbackRate || 1;
    this.speedValueEl.textContent = `${current}x`;
    this.speedMenu.root.dataset.active = String(Math.abs(current - 1) > 0.001);
    const items = this.rates.map(rate => {
      const selected = Math.abs(rate - current) < 0.001;
      const label = element('span', { class: 'vjs-menu-item-text' }, `${rate}x`);
      const li = element('li', {
        class: `vjs-menu-item${selected ? ' vjs-selected' : ''}`,
        role: 'menuitemradio',
        tabindex: -1,
        'aria-checked': String(selected),
      }, label);
      li.addEventListener('click', event => {
        event.stopPropagation();
        this.playbackRate(rate);
        this.speedMenu.close();
        this.speedMenu.button.focus({ preventScroll: true });
      });
      return li;
    });
    this.speedMenu.content.replaceChildren(...items);
  }

  destroy(): void {
    this.storeUnsubscribe();
    this.resizeObserver.disconnect();
    document.removeEventListener('fullscreenchange', this.handleDocumentFullscreenChange);
    this.wiredAudioTrackList?.removeEventListener?.('addtrack', this.handleAudioTrackAdded);
  }
}

