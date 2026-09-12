import { fileKind, fileURL, mediaStreamLabel, request, srtToVtt, timeLabel } from './utils.js';

const $ = id => document.getElementById(`player-${id}`);
const missingTools = 'Install ffmpeg and ffprobe on the server for compatible playback, or download the original to open in VLC.';
export class Player {
  constructor(getState, onVisibilityChange = () => {}) {
    this.getState = getState;
    this.onVisibilityChange = onVisibilityChange;
    this.video = document.getElementById('video');
    this.playbackRates = [0.5, 0.75, 1, 1.25, 1.5, 2];
    this.media = globalThis.videojs(this.video, {
      controls: true,
      fluid: true,
      responsive: true,
      liveui: true,
      enableSmoothSeeking: true,
      preload: 'metadata',
      playbackRates: this.playbackRates,
      disablePictureInPicture: true,
      experimentalSvgIcons: true,
      userActions: { hotkeys: false },
      controlBar: {
        pictureInPictureToggle: false,
        skipButtons: { backward: 10, forward: 10 },
      },
    });
    this.media.el().tabIndex = 0;
    this.media.el().setAttribute('aria-describedby', 'player-keyboard-help');
    this.media.el().setAttribute('aria-keyshortcuts', 'Space k j l ArrowLeft ArrowRight ArrowUp ArrowDown Home End 0 1 2 3 4 5 6 7 8 9 m f Escape');
    this.panel = $('dialog');
    this.heading = this.panel.querySelector('.player-heading');
    this.generation = 0;
    this.captionURLs = [];
    this.captionTracks = [];
    this.pendingReleases = new Set();
    this.releasing = new Map();
    const activateControls = () => {
      this.panel.classList.remove('controls-idle');
      this.media.userActive(true);
    };
    this.media.on('useractive', activateControls);
    this.media.on('userinactive', () => {
      if (!this.media.paused() && !this.panel.classList.contains('audio-only') && !this.heading.contains(document.activeElement)) this.panel.classList.add('controls-idle');
    });
    this.media.on('pause', () => this.panel.classList.remove('controls-idle'));
    this.panel.addEventListener('pointermove', activateControls, { passive: true });
    this.panel.addEventListener('focusin', activateControls);
    $('close').addEventListener('click', () => this.close());
    $('prev').addEventListener('click', () => this.navigate(-1));
    $('next').addEventListener('click', () => this.navigate(1));
    $('compatible').addEventListener('click', () => this.prepare('transcode'));
    for (const id of ['audio', 'subtitle']) $(id).addEventListener('change', () => this.prepare('auto'));
    $('caption-upload').addEventListener('change', event => this.addCaption(event.target.files[0]));
    this.media.on('loadedmetadata', () => {
      if (!this.path) return;
      this.applyResume();
    });
    this.media.on('durationchange', () => this.applyResume());
    this.media.on('progress', () => this.applyResume());
    this.media.on('canplay', () => { this.applyResume(); this.autoPlay(); });
    this.media.on('timeupdate', () => this.savePosition());
    this.media.on('ended', () => {
      this.panel.classList.remove('controls-idle');
      this.storage(() => localStorage.removeItem(`cloud-torrent:resume:${this.path}`));
      if (this.playlist?.indexOf(this.path) < this.playlist.length - 1) this.navigate(1, true);
    });
    this.media.on('error', () => {
      if (!this.path || this.preparing) return;
      if (this.compatible) {
        const detail = this.media.error()?.message || 'unknown playback error';
        this.status(`Compatible playback could not continue (${detail}). Retry conversion or download the original.`);
        return;
      }
      if (this.getState().Media?.Available) this.prepare('transcode');
      else this.status(`Your browser cannot play this file. ${missingTools}`);
    });
    this.panel.addEventListener('keydown', event => this.handleKeyDown(event), true);
    window.addEventListener('pagehide', () => this.cleanup());
  }
  status(message) { $('status').textContent = message; }
  handleKeyDown(event) {
    if (!this.path || this.panel.hidden || event.defaultPrevented || event.isComposing ||
      event.ctrlKey || event.altKey || event.metaKey) return;
    const target = event.target;
    if (target.isContentEditable || target.closest('input, select, textarea, [role="textbox"], [role="combobox"], .vjs-menu, .vjs-menu-button.vjs-hover')) return;
    const key = event.key.toLowerCase();
    if (event.shiftKey && !['k', 'j', 'l', 'm', 'f'].includes(key)) return;
    const arrows = { arrowleft: -5, arrowright: 5, j: -10, l: 10 };
    const digit = /^[0-9]$/.test(key);
    if (!(key in arrows) && !digit && ![' ', 'k', 'm', 'f', 'arrowup', 'arrowdown', 'home', 'end', 'escape'].includes(key)) return;
    // Leave activation and navigation keys to focused controls, menus and sliders.
    if ((key === ' ' || key.startsWith('arrow') || key === 'home' || key === 'end' || digit) &&
      target.closest('button, a, summary, [role="button"], [role="slider"], .vjs-control')) return;
    event.preventDefault();
    event.stopPropagation();
    this.media.userActive(true);
    if (event.repeat && [' ', 'k', 'm', 'f', 'escape'].includes(key)) return;
    this.safely(() => {
      if (key === ' ' || key === 'k') {
        this.autoplayRequested = false;
        return this.media.paused() ? this.media.play() : this.media.pause();
      }
      if (key === 'm') return this.media.muted(!this.media.muted());
      if (key === 'f') return this.media.isFullscreen() ? this.media.exitFullscreen() : this.media.requestFullscreen();
      if (key === 'escape') return this.media.isFullscreen() ? this.media.exitFullscreen() : this.close();
      if (key === 'arrowup' || key === 'arrowdown') {
        const volume = Math.max(0, Math.min(1, this.media.volume() + (key === 'arrowup' ? 0.05 : -0.05)));
        this.media.volume(volume);
        if (key === 'arrowup' && volume > 0) this.media.muted(false);
        return;
      }
      if (key in arrows) return this.seek(this.media.currentTime() + arrows[key]);
      if (key === 'home' || key === 'end') return this.seek(key === 'home' ? -Infinity : Infinity);
      const duration = this.media.duration();
      if (!Number.isFinite(duration) || duration <= 0) throw new Error('the duration is not available yet');
      this.seek(duration * Number(key) / 10);
    });
  }
  seek(position) {
    const ranges = this.media.seekable();
    if (this.preparing || !ranges.length || Number.isNaN(position)) throw new Error('seeking is not available yet');
    const bounded = Math.max(ranges.start(0), Math.min(ranges.end(ranges.length - 1), position));
    let closest = bounded, distance = Infinity;
    // A converting stream can expose only part of the file, with gaps.
    for (let index = 0; index < ranges.length; index++) {
      const candidate = Math.max(ranges.start(index), Math.min(ranges.end(index), bounded));
      if (Math.abs(candidate - bounded) < distance) {
        closest = candidate;
        distance = Math.abs(candidate - bounded);
      }
    }
    this.pendingResume = 0;
    this.media.currentTime(closest);
  }
  close(restoreFocus = true) {
    if (this.panel.hidden && !this.path) return;
    const opener = this.opener;
    this.panel.hidden = true;
    this.cleanup();
    this.onVisibilityChange(false);
    if (!restoreFocus) return;
    const destination = opener?.isConnected && !opener.disabled && opener.getClientRects().length ? opener :
      document.querySelector('[data-view][aria-current="page"]');
    destination?.focus();
  }
  storage(callback) {
    try { return callback(); }
    catch (error) {
      if (!this.storageWarned) { console.warn('Playback position cannot be saved or restored: browser storage is unavailable.', error); this.storageWarned = true; }
    }
  }
  autoPlay() {
    if (!this.autoplayRequested || this.preparing) return;
    this.autoplayRequested = false;
    const generation = this.generation;
    Promise.resolve(this.media.play()).catch(error => {
      if (generation === this.generation && !this.preparing) this.status(`Automatic playback was blocked: ${error.message}. Press play in the player to continue.`);
    });
  }
  async safely(callback) {
    const previous = $('status').textContent, generation = this.generation;
    try {
      await callback();
      if (generation === this.generation && previous.startsWith('Playback action unavailable:') && $('status').textContent === previous) this.status('');
    } catch (error) {
      if (generation === this.generation) this.status(`Playback action unavailable: ${error.message}. Try the player controls or download the original.`);
    }
  }
  savePosition() {
    if (!this.path || this.media.currentTime() < 1 || this.media.ended() || this.pendingResume) return;
    const now = Date.now();
    if (now - (this.lastSaved || 0) < 2000) return;
    this.lastSaved = now;
    this.storage(() => localStorage.setItem(`cloud-torrent:resume:${this.path}`, String(this.media.currentTime())));
  }
  applyResume() {
    if (!this.pendingResume) return;
    const duration = this.media.duration();
    if (this.media.readyState() < 1 || !Number.isFinite(duration) || duration <= this.pendingResume + 1) return;
    const ranges = this.media.seekable();
    if (![...Array(ranges.length).keys()].some(index => ranges.start(index) <= this.pendingResume && ranges.end(index) >= this.pendingResume)) return;
    try {
      this.media.currentTime(this.pendingResume);
      this.pendingResume = 0;
      if ($('status').textContent.startsWith('Resuming at ')) this.status('');
    }
    catch (error) {
      if (!this.seekWarned) { console.warn('Resume seeking is not yet available; playback will retry when more media is ready.', error); this.seekWarned = true; }
    }
  }
  async release(id) {
    if (!id) return true;
    if (this.releasing.has(id)) return this.releasing.get(id);
    this.pendingReleases.add(id);
    const operation = (async () => {
      try {
        await request(`/api/media/jobs/${encodeURIComponent(id)}`, { method: 'DELETE', keepalive: true, signal: AbortSignal.timeout(12000) });
        this.pendingReleases.delete(id); return true;
      } catch (error) {
        if (error.status === 404) { this.pendingReleases.delete(id); return true; }
        const message = `Could not release the playback conversion: ${error.message}. Server capacity may remain occupied. Check the connection, then retry browser conversion to release it.`;
        console.warn(message);
        this.status(message);
        document.dispatchEvent(new CustomEvent('player-notice', { detail: message }));
        return false;
      } finally { this.releasing.delete(id); }
    })();
    this.releasing.set(id, operation);
    return operation;
  }
  clearCaptions(revoke = true) {
    for (const caption of this.captionTracks) {
      if (caption.element) this.media.removeRemoteTextTrack(caption.element);
      caption.element = null;
    }
    if (!revoke) return;
    for (const url of this.captionURLs) URL.revokeObjectURL(url);
    this.captionURLs = [];
    this.captionTracks = [];
    $('caption-upload').value = '';
  }
  attachCaptions() {
    for (const caption of this.captionTracks) {
      if (caption.element) continue;
      caption.element = this.media.addRemoteTextTrack({ kind: 'subtitles', label: caption.label, src: caption.url }, true);
      caption.element.track.mode = 'showing';
      caption.element.addEventListener('error', () => {
        if (this.captionURLs.includes(caption.url)) this.status('The subtitle file could not be read. Check that it contains valid WebVTT or SRT captions.');
      });
    }
  }
  clearMedia(preserveCaptions = false) {
    clearTimeout(this.jobTimer);
    const preferences = { volume: this.media.volume(), muted: this.media.muted(), rate: this.media.playbackRate() };
    this.media.pause();
    this.clearCaptions(!preserveCaptions);
    this.media.reset();
    this.media.playbackRates(this.playbackRates);
    this.media.volume(preferences.volume);
    this.media.muted(preferences.muted);
    this.media.playbackRate(preferences.rate);
  }
  cleanup() {
    this.lastSaved = 0; this.savePosition();
    ++this.generation;
    this.probeController?.abort();
    this.clearMedia();
    this.release(this.job?.id); this.job = null;
    this.path = null; this.preparing = false; this.compatible = false;
    this.autoplayRequested = false;
    this.panel.classList.remove('controls-idle');
  }
  setOptions(id, streams, initial) {
    const select = $(id);
    select.replaceChildren(new Option(initial, ''));
    for (const stream of streams) select.add(new Option(mediaStreamLabel(stream), String(stream.index)));
    select.disabled = streams.length === 0;
  }
  async open(path, playlist, autoplay = false, opener = this.opener) {
    this.cleanup();
    this.panel.querySelector('.player-more').open = false;
    this.opener = opener;
    this.path = path; this.playlist = playlist;
    const kind = fileKind(path), conversionAvailable = this.getState().Media?.Available === true;
    this.media.audioOnlyMode(kind === 'audio');
    this.panel.classList.toggle('audio-only', kind === 'audio');
    $('audio-option').hidden = !conversionAvailable;
    $('subtitle-option').hidden = !conversionAvailable || kind !== 'video';
    $('caption-upload-option').hidden = kind !== 'video';
    $('compatible').hidden = !conversionAvailable;
    $('conversion-help').hidden = !conversionAvailable;
    $('tracks').hidden = kind === 'audio' && !conversionAvailable;
    this.pendingResume = 0;
    this.pendingResume = Math.max(0, Number(this.storage(() => localStorage.getItem(`cloud-torrent:resume:${path}`))) || 0);
    this.autoplayRequested = autoplay;
    this.setOptions('audio', [], 'Original audio');
    this.setOptions('subtitle', [], 'Off');
    $('title').textContent = path.split('/').pop();
    $('title').title = $('title').textContent;
    $('download').href = `${fileURL(path)}?save=1`;
    $('prev').disabled = playlist.indexOf(path) <= 0;
    $('next').disabled = playlist.indexOf(path) >= playlist.length - 1;
    $('compatible').disabled = false;
    this.panel.hidden = false;
    this.onVisibilityChange(true);
    this.panel.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    this.media.el().focus({ preventScroll: true });
    this.status(this.pendingResume ? `Resuming at ${timeLabel(this.pendingResume)}.` : '');
    this.media.src(fileURL(path));
    this.media.load();
    // Keep native playback usable even without FFmpeg or a successful metadata probe.
    if (this.getState().Media?.Available) {
      const controller = new AbortController(); this.probeController = controller;
      try {
        const info = await (await request(`/api/media/info?path=${encodeURIComponent(path)}`, {
          signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
        })).json();
        if (controller.signal.aborted || path !== this.path) return;
        this.setOptions('audio', (info.streams || []).filter(stream => stream.type === 'audio'), 'Original audio');
        this.setOptions('subtitle', (info.streams || []).filter(stream => stream.type === 'subtitle'), 'Off');
      } catch (error) {
        if (!controller.signal.aborted && path === this.path && error.name !== 'AbortError' && !this.compatible && !this.preparing) this.status(`Original playback is available. Track information unavailable: ${error.message}`);
      }
    }
  }
  navigate(direction, autoplay = !this.media.paused()) {
    const path = this.playlist?.[this.playlist.indexOf(this.path) + direction];
    if (path) this.open(path, this.playlist, autoplay);
  }
  async prepare(mode) {
    if (!this.path) return;
    if (!this.getState().Media?.Available) { this.status(missingTools); return; }
    const previousPreparation = this.preparation;
    let finishPreparation;
    this.preparation = new Promise(resolve => { finishPreparation = resolve; });
    const path = this.path, generation = ++this.generation;
    const position = this.media.currentTime() || this.pendingResume || 0;
    this.autoplayRequested ||= !this.media.paused();
    this.preparing = true; this.compatible = true;
    this.clearMedia(true); this.pendingResume = position;
    const previous = this.job; this.job = null;
    $('compatible').disabled = true;
    this.status('Preparing compatible playback… Seeking becomes available as conversion proceeds.');
    const payload = { path, mode };
    if ($('audio').value !== '') payload.audio = Number($('audio').value);
    if ($('subtitle').value !== '') payload.subtitle = Number($('subtitle').value);
    try {
      // A superseded request may still own a server job until its response arrives.
      await previousPreparation;
      // Wait for ownership release before asking the bounded worker pool for another job.
      if (!await this.release(previous?.id)) throw new Error('The previous conversion could not be released. Check your connection and retry');
      for (const id of [...this.pendingReleases]) {
        if (!await this.release(id)) throw new Error('An earlier conversion still needs to be released. Check your connection and retry');
      }
      if (generation !== this.generation) return;
      const job = await (await request('/api/media/prepare', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) })).json();
      // A prepare response can arrive after close/switch; release that stale job too.
      if (generation !== this.generation) { await this.release(job.id); return; }
      this.job = job;
      this.checkJob(generation);
    } catch (error) {
      if (generation === this.generation) { this.preparing = false; $('compatible').disabled = false; this.status(`Compatible playback failed: ${error.message}. Download the original to open in VLC.`); }
    } finally { finishPreparation(); }
  }
  async checkJob(generation) {
    if (generation !== this.generation || !this.job) return;
    const job = this.job;
    if (job.status === 'failed') {
      this.preparing = false; $('compatible').disabled = false;
      this.status(`Conversion failed: ${job.error || 'Unknown server error'}. Download the original to open in VLC.`);
      this.release(job.id); this.job = null; return;
    }
    if ((job.status === 'ready' || job.status === 'complete') && this.preparing) {
      this.preparing = false; $('compatible').disabled = false;
      this.loadHLS(job.url);
    }
    if (job.status === 'complete') return;
    this.jobTimer = setTimeout(async () => {
      try {
        const update = await (await request(`/api/media/jobs/${encodeURIComponent(job.id)}`, { signal: AbortSignal.timeout(12000), cache: 'no-store' })).json();
        if (generation !== this.generation) return;
        this.job = { ...job, ...update };
        this.checkJob(generation);
      } catch (error) {
        if (generation === this.generation) { this.preparing = false; $('compatible').disabled = false; this.status(`Conversion status unavailable: ${error.message}. Retry compatible playback or download the original.`); }
      }
    }, 1000);
  }
  loadHLS(url) {
    let resolved;
    try { resolved = new URL(url, location.origin); if (resolved.origin !== location.origin || !resolved.pathname.startsWith('/media/')) throw new Error(); }
    catch { this.status('The server returned an invalid playback URL. Download the original instead.'); return; }
    this.status('Compatible playback · seeking becomes available as conversion proceeds. Press play to begin.');
    this.media.src({ src: resolved.href, type: 'application/x-mpegURL' });
    this.attachCaptions();
    this.media.load();
  }
  async addCaption(file) {
    if (!file || !this.path) return;
    const generation = this.generation;
    try {
      if (!/\.(srt|vtt)$/i.test(file.name)) throw new Error('Choose a .vtt or .srt subtitle file');
      if (file.size > 5 * 1024 * 1024) throw new Error('Subtitle files must be smaller than 5 MB');
      const content = await file.text();
      if (generation !== this.generation) return;
      const url = URL.createObjectURL(new Blob([srtToVtt(content)], { type: 'text/vtt' }));
      this.captionURLs.push(url);
      const caption = { label: file.name, url, element: null };
      this.captionTracks.push(caption);
      this.attachCaptions();
      for (const textTrack of Array.from(this.media.textTracks())) textTrack.mode = textTrack === caption.element.track ? 'showing' : 'disabled';
      this.status(`Local captions loaded: ${file.name}`);
    } catch (error) { if (generation === this.generation) this.status(error.message); }
    $('caption-upload').value = '';
  }
}
