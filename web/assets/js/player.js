import { fileKind, fileURL, request, srtToVtt, timeLabel } from './utils.js';

const $ = id => document.getElementById(`player-${id}`);
const missingTools = 'Install ffmpeg and ffprobe on the server for compatible playback, or download the original to open in VLC.';
export class Player {
  constructor(getState, onVisibilityChange = () => {}) {
    this.getState = getState;
    this.onVisibilityChange = onVisibilityChange;
    this.video = document.getElementById('video');
    this.panel = $('dialog');
    this.generation = 0;
    this.captionURLs = [];
    this.pendingReleases = new Set();
    this.releasing = new Map();
    $('close').addEventListener('click', () => this.close());
    $('prev').addEventListener('click', () => this.navigate(-1));
    $('next').addEventListener('click', () => this.navigate(1));
    $('speed').addEventListener('change', () => { this.video.playbackRate = Number($('speed').value); });
    $('compatible').addEventListener('click', () => this.prepare('transcode'));
    for (const id of ['audio', 'subtitle']) $(id).addEventListener('change', () => this.prepare('auto'));
    $('caption-upload').addEventListener('change', event => this.addCaption(event.target.files[0]));
    $('captions').addEventListener('change', () => {
      for (let index = 0; index < this.video.textTracks.length; index++) this.video.textTracks[index].mode = String(index) === $('captions').value ? 'showing' : 'disabled';
    });
    this.video.addEventListener('loadedmetadata', () => {
      if (!this.path) return;
      this.video.playbackRate = Number($('speed').value);
      this.applyResume();
    });
    this.video.addEventListener('durationchange', () => this.applyResume());
    this.video.addEventListener('progress', () => this.applyResume());
    this.video.addEventListener('canplay', () => { this.applyResume(); this.autoPlay(); });
    this.video.addEventListener('timeupdate', () => this.savePosition());
    this.video.addEventListener('ended', () => {
      this.storage(() => localStorage.removeItem(`cloud-torrent:resume:${this.path}`));
      if (this.playlist?.indexOf(this.path) < this.playlist.length - 1) this.navigate(1, true);
    });
    this.video.addEventListener('error', () => {
      if (!this.path || this.preparing) return;
      if (this.compatible) {
        if (!this.hls) this.status('Compatible playback failed in this browser. Retry conversion or download the original to open in VLC.');
        return;
      }
      if (this.getState().Media?.Available) this.prepare('transcode');
      else this.status(`Your browser cannot play this file. ${missingTools}`);
    });
    this.panel.addEventListener('keydown', event => {
      if (event.ctrlKey || event.altKey || event.metaKey || event.target.closest('input, select, textarea, button, a, summary')) return;
      const key = event.key.toLowerCase();
      if (![' ', 'k', 'j', 'l', 'm', 'f'].includes(key)) return;
      event.preventDefault();
      if (key === ' ' || key === 'k') this.video.paused ? this.safely(() => this.video.play()) : this.video.pause();
      if (key === 'j' || key === 'l') this.safely(() => { this.video.currentTime = Math.max(0, Math.min(Number.isFinite(this.video.duration) ? this.video.duration : Infinity, this.video.currentTime + (key === 'j' ? -10 : 10))); });
      if (key === 'm') this.video.muted = !this.video.muted;
      if (key === 'f') this.fullscreen();
    });
    window.addEventListener('pagehide', () => this.cleanup());
  }
  status(message) { $('status').textContent = message; }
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
    this.video.play().catch(error => {
      if (generation === this.generation && !this.preparing) this.status(`Automatic playback was blocked: ${error.message}. Press play in the player to continue.`);
    });
  }
  async safely(callback) {
    try { await callback(); } catch (error) { this.status(`Playback action unavailable: ${error.message}. Try the native player controls or download the original.`); }
  }
  fullscreen() {
    this.safely(async () => {
      if (document.fullscreenElement) await document.exitFullscreen();
      else if (document.fullscreenEnabled) await this.video.requestFullscreen();
      else this.status('Fullscreen is not supported in this browser.');
    });
  }
  savePosition() {
    if (!this.path || this.video.currentTime < 1 || this.video.ended || this.pendingResume) return;
    const now = Date.now();
    if (now - (this.lastSaved || 0) < 2000) return;
    this.lastSaved = now;
    this.storage(() => localStorage.setItem(`cloud-torrent:resume:${this.path}`, String(this.video.currentTime)));
  }
  applyResume() {
    if (!this.pendingResume) return;
    const duration = this.video.duration;
    if (this.video.readyState < 1 || !Number.isFinite(duration) || duration <= this.pendingResume + 1) return;
    const ranges = this.video.seekable;
    if (![...Array(ranges.length).keys()].some(index => ranges.start(index) <= this.pendingResume && ranges.end(index) >= this.pendingResume)) return;
    try {
      this.video.currentTime = this.pendingResume;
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
  clearMedia() {
    clearTimeout(this.jobTimer);
    this.hls?.destroy(); this.hls = null;
    this.video.pause();
    this.video.removeAttribute('src'); this.video.load();
  }
  cleanup() {
    this.lastSaved = 0; this.savePosition();
    ++this.generation;
    this.probeController?.abort();
    this.clearMedia();
    this.release(this.job?.id); this.job = null;
    this.path = null; this.preparing = false; this.compatible = false;
    this.autoplayRequested = false;
    this.video.querySelectorAll('track').forEach(track => track.remove());
    for (const url of this.captionURLs) URL.revokeObjectURL(url);
    this.captionURLs = [];
    $('caption-upload').value = '';
  }
  setOptions(id, streams, initial) {
    const select = $(id);
    select.replaceChildren(new Option(initial, ''));
    for (const stream of streams) select.add(new Option(`${stream.title || stream.language || `Track ${stream.index + 1}`} (${stream.codec || stream.type})`, String(stream.index)));
    select.disabled = streams.length === 0;
  }
  async open(path, playlist, autoplay = false, opener = this.opener) {
    this.cleanup();
    this.panel.querySelector('.player-more').open = false;
    this.opener = opener;
    this.path = path; this.playlist = playlist;
    const kind = fileKind(path), conversionAvailable = this.getState().Media?.Available === true;
    this.panel.classList.toggle('audio-only', kind === 'audio');
    $('audio-option').hidden = !conversionAvailable;
    $('subtitle-option').hidden = !conversionAvailable || kind !== 'video';
    $('caption-option').hidden = kind !== 'video';
    $('caption-upload-option').hidden = kind !== 'video';
    $('compatible').hidden = !conversionAvailable;
    $('conversion-help').hidden = !conversionAvailable;
    $('more').hidden = kind === 'audio' && !conversionAvailable;
    this.pendingResume = 0;
    this.pendingResume = Math.max(0, Number(this.storage(() => localStorage.getItem(`cloud-torrent:resume:${path}`))) || 0);
    this.autoplayRequested = autoplay;
    this.setOptions('audio', [], 'Original audio');
    this.setOptions('subtitle', [], 'Off');
    this.setOptions('captions', [], 'Off');
    $('title').textContent = path.split('/').pop();
    $('download').href = `${fileURL(path)}?save=1`;
    $('prev').disabled = playlist.indexOf(path) <= 0;
    $('next').disabled = playlist.indexOf(path) >= playlist.length - 1;
    $('compatible').disabled = false;
    this.panel.hidden = false;
    this.onVisibilityChange(true);
    this.panel.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    this.video.focus({ preventScroll: true });
    this.status(this.pendingResume ? `Resuming at ${timeLabel(this.pendingResume)}.` : '');
    this.video.src = fileURL(path);
    this.video.load();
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
  navigate(direction, autoplay = !this.video.paused) {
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
    const position = this.video.currentTime || this.pendingResume || 0;
    this.autoplayRequested ||= !this.video.paused;
    this.preparing = true; this.compatible = true;
    this.clearMedia(); this.pendingResume = position;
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
      this.loadHLS(job.url, generation);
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
  loadHLS(url, generation) {
    let resolved;
    try { resolved = new URL(url, location.origin); if (resolved.origin !== location.origin || !resolved.pathname.startsWith('/media/')) throw new Error(); }
    catch { this.status('The server returned an invalid playback URL. Download the original instead.'); return; }
    this.status('Compatible playback · seeking becomes available as conversion proceeds. Press play to begin.');
    if (globalThis.Hls?.isSupported()) {
      const hls = this.hls = new Hls({ startPosition: this.pendingResume || 0 });
      hls.on(Hls.Events.ERROR, (_event, data) => {
        if (generation !== this.generation || !data.fatal) return;
        hls.destroy(); if (this.hls === hls) this.hls = null;
        this.status(`Compatible playback could not continue (${data.details || data.type}). Retry compatible playback or download the original. Browser support is not guaranteed.`);
      });
      hls.loadSource(resolved.href); hls.attachMedia(this.video);
    } else if (this.video.canPlayType('application/vnd.apple.mpegurl')) {
      this.video.src = resolved.href; this.video.load();
    } else this.status('This browser does not support HLS playback. Use a current browser, or download the original to open in VLC.');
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
      const track = document.createElement('track');
      track.kind = 'subtitles'; track.label = file.name; track.src = url;
      this.video.append(track);
      const index = this.video.textTracks.length - 1;
      $('captions').add(new Option(file.name, String(index)));
      $('captions').disabled = false; $('captions').value = String(index);
      for (const textTrack of this.video.textTracks) textTrack.mode = textTrack === track.track ? 'showing' : 'disabled';
      track.addEventListener('error', () => {
        if (this.captionURLs.includes(url)) this.status('The subtitle file could not be read. Check that it contains valid WebVTT or SRT captions.');
      });
      this.status(`Local captions loaded: ${file.name}`);
    } catch (error) { if (generation === this.generation) this.status(error.message); }
    $('caption-upload').value = '';
  }
}
