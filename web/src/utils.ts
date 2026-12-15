import { t, language as uiLanguage } from './i18n.js';
import { trackApiOutcome } from './telemetry.js';
import type { Torrent, TorrentFile, LibraryFile, Configuration, MediaStream } from './types';
export const clamp = (value: unknown, min = 0, max = 100) => Math.min(max, Math.max(min, Number(value) || 0));
export function seekStep(duration?: number): number {
  return duration != null && Number.isFinite(duration) && duration > 0 ?
    Math.min(60, Math.max(5, Math.round(duration / 1000) * 5)) : 5;
}
const mediaCodecNames: Record<string, () => string> = {
  aac: () => 'AAC', ac3: () => 'Dolby Digital', alac: () => 'ALAC', ass: () => 'ASS', dts: () => 'DTS', dvb_subtitle: () => 'DVB',
  dvd_subtitle: () => 'DVD', eac3: () => 'Dolby Digital Plus', flac: () => 'FLAC', h264: () => 'H.264',
  hdmv_pgs_subtitle: () => 'Blu-ray PGS', hevc: () => 'H.265 / HEVC', mp2: () => 'MP2', mp3: () => 'MP3',
  mov_text: () => t('Timed text'), opus: () => 'Opus', pcm_s16le: () => 'PCM', ssa: () => 'SSA', subrip: () => 'SRT',
  truehd: () => 'Dolby TrueHD', vorbis: () => 'Vorbis', webvtt: () => 'WebVTT', xsub: () => 'XSUB',
};
export function bytes(value: unknown) {
  let size = Math.max(0, Number(value) || 0), unit = 0;
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  while (size >= 1024 && unit < units.length - 1) { size /= 1024; unit++; }
  return `${size.toFixed(unit && size < 10 ? 1 : 0)} ${units[unit]}`;
}
export const fileURL = (path: string) => `/download/${path.split('/').map(encodeURIComponent).join('/')}`;
export const streamURL = (path: string) => `/api/stream/${path.split('/').map(encodeURIComponent).join('/')}`;
export const extension = (path: string) => path.split('/').pop()!.split('.').pop()!.toLowerCase();
export function fileKind(path: string) {
  const ext = extension(path);
  if (/^(mp4|m4v|mov|webm|mkv|avi|ts|mts|m2ts|mpg|mpeg|ogv|3gp|3g2|wmv|flv|vob|rmvb|rm|divx)$/.test(ext)) return 'video';
  if (/^(mp3|mp2|m4a|m4b|mka|weba|aac|ac3|ogg|oga|opus|wav|flac|aiff|aif|aifc|wma|amr|ape)$/.test(ext)) return 'audio';
  if (/^(jpg|jpeg|png|gif|webp|avif|svg|bmp|heic|tif|tiff)$/.test(ext)) return 'image';
  if (/^(zip|rar|7z|tar|gz|bz2|xz)$/.test(ext)) return 'archive';
  if (/^(srt|vtt|ass|ssa|sub|sup)$/.test(ext)) return 'subtitle';
  if (ext === 'torrent') return 'torrent';
  if (/^(txt|md|pdf|doc|docx|odt|rtf|epub|csv|xls|xlsx|ppt|pptx)$/.test(ext)) return 'document';
  return 'file';
}
export const isMedia = (path: string) => ['video', 'audio'].includes(fileKind(path));
export function fileComplete(file: TorrentFile) {
  return file.Ready === true;
}
export function fileReadiness(torrents: Record<string, Torrent>) {
  const ready = new Map<string, boolean>();
  for (const torrent of Object.values(torrents || {})) {
    for (const file of torrent.Files || []) {
      ready.set(file.Path, ready.get(file.Path) !== false && fileComplete(file));
    }
  }
  return ready;
}
const torrentStatusLabels = {
  'archive-pending': () => t('Waiting for library'),
  'archive-error': () => t('Library import failed'),
  error: () => t('Error'),
  paused: () => t('Paused'),
  metadata: () => t('Fetching metadata'),
  'review-metadata': () => t('Getting file list'),
  review: () => t('Choose files'),
  queued: () => t('Queued'),
  waiting: () => t('Waiting for peers'),
  downloading: () => t('Downloading'),
  checking: () => t('Verifying files'),
  seeding: () => t('Seeding'),
  complete: () => t('Complete'),
  'selected-complete': () => t('Selected files complete'),
};
export function protocolBadgeLabel(protocol?: string): string {
  if (protocol === 'ed2k') return 'eD2K';
  if (protocol === 'http') return 'HTTP';
  return '';
}
export function awaitingArchive(torrent: Torrent | undefined): boolean {
  return torrent?.ArchiveState === 'pending' || torrent?.ArchiveState === 'error';
}
export function canSeedTransfer(torrent: Torrent | undefined, config: Configuration = {}): boolean {
  return !!torrent && torrent.Protocol !== 'http' && !!config.EnableSeeding && config.EnableUpload !== false;
}
export function isDirectHTTPSourceUrl(url?: string | null): boolean {
  return !!url && /^https?:\/\//i.test(url) &&
    !/\.torrent(?:$|[?#])/i.test(url) &&
    /\.(mp4|m4v|mkv|webm|ogv|avi|mov|mpg|mpeg|ts|m2ts|rmvb|rm|divx|mp3|flac|m4a|m4b|aac|wma|mka|ogg|opus|wav|zip|rar|7z|tar|tgz|gz|bz2|xz|iso)(?:$|[?#])/i.test(url);
}
export function torrentStatusCode(torrent: Torrent, config: Configuration = {}): keyof typeof torrentStatusLabels {
  if (awaitingArchive(torrent)) return torrent.ArchiveState === 'error' ? 'archive-error' : 'archive-pending';
  if (torrent.Error) return 'error';
  if (torrent.Status && Object.hasOwn(torrentStatusLabels, torrent.Status)) {
    return torrent.Status === 'seeding' && !canSeedTransfer(torrent, config) ? 'complete' : torrent.Status as keyof typeof torrentStatusLabels;
  }
  if (!torrent.Loaded) return 'metadata';
  if (!torrent.Started) return 'paused';
  if (Number(torrent.Percent) >= 100) {
    if (torrent.Ready === false && torrent.SelectedReady !== true) return 'checking';
    return canSeedTransfer(torrent, config) ? 'seeding' : 'complete';
  }
  return 'downloading';
}
export const torrentStatus = (torrent: Torrent, config: Configuration = {}) => torrentStatusLabels[torrentStatusCode(torrent, config)]();
export function downloadFinished(torrent: Torrent) {
  if (awaitingArchive(torrent) || torrent.Review || torrent.Error || torrent.Status === 'checking') return false;
  if (typeof torrent.Ready === 'boolean' || typeof torrent.SelectedReady === 'boolean') {
    return torrent.Ready === true || torrent.SelectedReady === true;
  }
  return ['complete', 'selected-complete', 'seeding'].includes(torrent.Status || '');
}
export function etaLabel(seconds: unknown) {
  if (typeof seconds !== 'number' || !Number.isFinite(seconds) || seconds < 0) return t('ETA unknown');
  if (seconds < 60) return t`ETA ${Math.ceil(seconds)}s`;
  if (seconds < 3600) return t`ETA ${Math.ceil(seconds / 60)}m`;
  return t`ETA ${Math.floor(seconds / 3600)}h ${Math.ceil(seconds % 3600 / 60)}m`;
}
export function srtToVtt(text: string) {
  const normalized = text.replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
  const trimmedStart = normalized.trimStart();
  const alreadyVtt = /^WEBVTT(?:\s|$)/.test(trimmedStart);
  const lines = (alreadyVtt ? trimmedStart : normalized).split('\n');
  let lastTimingIdx = -1;
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].includes('-->')) {
      lines[i] = lines[i].replace(
        /\b(\d{1,3}):(\d{2}:\d{2}),(\d{1,3})\b/g,
        (_, h: string, ms: string, frac: string) => `${h.padStart(2, '0')}:${ms}.${frac.padEnd(3, '0')}`,
      );
      lastTimingIdx = i;
      continue;
    }
    if (!lines[i].trim()) {
      lastTimingIdx = -1;
      continue;
    }
    if (lastTimingIdx >= 0 && /\{\\/.test(lines[i])) {
      if (/\{\\an[789]\b/i.test(lines[i]) && !/\bline:/.test(lines[lastTimingIdx])) {
        lines[lastTimingIdx] = `${lines[lastTimingIdx].trimEnd()} line:8%`;
      }
      lines[i] = lines[i].replace(/\{\\[^}]*\}/g, '');
    }
  }
  return alreadyVtt ? lines.join('\n') : `WEBVTT\n\n${lines.join('\n')}`;
}
function assTimestampToVtt(raw: string): { vtt: string; ms: number } | null {
  const match = String(raw || '').trim().match(/^(\d+):(\d{2}):(\d{2})[.:](\d{1,3})$/);
  if (!match) return null;
  const hNum = Number(match[1]);
  const mNum = Number(match[2]);
  const sNum = Number(match[3]);
  const millisStr = match[4].length === 1 ? `${match[4]}00` : match[4].length === 2 ? `${match[4]}0` : match[4].slice(0, 3);
  const msNum = Number(millisStr);
  if (!Number.isFinite(hNum) || !Number.isFinite(mNum) || !Number.isFinite(sNum) || !Number.isFinite(msNum)) return null;
  const hours = match[1].padStart(2, '0');
  return {
    vtt: `${hours}:${match[2]}:${match[3]}.${millisStr}`,
    ms: ((hNum * 3600 + mNum * 60 + sNum) * 1000) + msNum,
  };
}
function escapeVttInlineText(raw: string): string {
  return raw.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

interface AssInlineState {
  italic: boolean;
  bold: boolean;
  underline: boolean;
  drawing: boolean;
}

function formatAssCueLineToVtt(rawLine: string, state: AssInlineState): string {
  const openStack: ('i' | 'b' | 'u')[] = [];
  let out = '';
  const syncStyle = (wantI: boolean, wantB: boolean, wantU: boolean) => {
    const mismatch = openStack.findIndex(tag =>
      (tag === 'i' && !wantI) || (tag === 'b' && !wantB) || (tag === 'u' && !wantU));
    if (mismatch >= 0) {
      for (let k = openStack.length - 1; k >= mismatch; k--) out += `</${openStack[k]}>`;
      openStack.length = mismatch;
    }
    const ensure = (tag: 'i' | 'b' | 'u', want: boolean) => {
      if (want && !openStack.includes(tag)) {
        out += `<${tag}>`;
        openStack.push(tag);
      }
    };
    ensure('i', wantI);
    ensure('b', wantB);
    ensure('u', wantU);
  };

  let idx = 0;
  while (idx < rawLine.length) {
    const braceStart = rawLine.indexOf('{', idx);
    const plainChunk = braceStart < 0 ? rawLine.slice(idx) : rawLine.slice(idx, braceStart);
    const trimmedChunk = !out ? plainChunk.replace(/^\s+/, '') : plainChunk;
    if (trimmedChunk && !state.drawing) {
      syncStyle(state.italic, state.bold, state.underline);
      out += escapeVttInlineText(trimmedChunk);
    }
    if (braceStart < 0) break;
    const braceEnd = rawLine.indexOf('}', braceStart + 1);
    if (braceEnd < 0) break;
    const tagBlock = rawLine.slice(braceStart + 1, braceEnd);
    let pos = 0;
    while (pos < tagBlock.length) {
      const slash = tagBlock.indexOf('\\', pos);
      if (slash < 0) break;
      const rest = tagBlock.slice(slash + 1);
      if (rest.startsWith('fn')) {
        const nextSlash = rest.indexOf('\\', 2);
        pos = nextSlash < 0 ? tagBlock.length : slash + 1 + nextSlash;
        continue;
      }
      if (rest.startsWith('t(')) {
        const closeParen = rest.indexOf(')');
        pos = closeParen < 0 ? tagBlock.length : slash + 1 + closeParen + 1;
        continue;
      }
      if (rest.startsWith('r') && (rest.length === 1 || !/[a-z]/i.test(rest[1]))) {
        state.italic = false; state.bold = false; state.underline = false;
      } else {
        const drawMatch = rest.match(/^p(\d+)/);
        if (drawMatch) {
          state.drawing = Number(drawMatch[1]) > 0;
        } else {
          const styleMatch = rest.match(/^([ibu])(\d+)/);
          if (styleMatch) {
            const flag = styleMatch[1];
            const num = Number(styleMatch[2]);
            if (flag === 'i') state.italic = num > 0;
            else if (flag === 'b') state.bold = num === 1 || num >= 600;
            else if (flag === 'u') state.underline = num > 0;
          }
        }
      }
      const nextSlash = rest.indexOf('\\', 1);
      pos = nextSlash < 0 ? tagBlock.length : slash + 1 + nextSlash;
    }
    idx = braceEnd + 1;
  }
  for (let k = openStack.length - 1; k >= 0; k--) out += `</${openStack[k]}>`;
  return out.trim();
}

export function assToVtt(text: string): string {
  const clean = String(text || '').replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
  if (clean.trimStart().startsWith('WEBVTT')) return srtToVtt(clean);
  let section: 'none' | 'styles-v4' | 'styles-v4p' | 'events' = 'none';
  let styleNameIdx = 0, styleAlignIdx = -1;
  const topAlignedStyles = new Set<string>();
  let startIdx = 1, endIdx = 2, styleIdx = 3, textIdx = 9, fieldCount = 10;
  const cues: { startMs: number; endMs: number; order: number; block: string }[] = [];
  for (const rawLine of clean.split('\n')) {
    const line = rawLine.trim();
    if (!line || line.startsWith(';')) continue;
    if (/^\[.*\]$/.test(line)) {
      if (/^\[events\]$/i.test(line)) section = 'events';
      else if (/^\[v4\+\s*styles\]$/i.test(line)) { section = 'styles-v4p'; styleNameIdx = 0; styleAlignIdx = -1; }
      else if (/^\[v4\s*styles\]$/i.test(line)) { section = 'styles-v4'; styleNameIdx = 0; styleAlignIdx = -1; }
      else section = 'none';
      continue;
    }
    if (section === 'styles-v4p' || section === 'styles-v4') {
      if (/^format\s*:/i.test(line)) {
        const fields = line.slice(line.indexOf(':') + 1).split(',').map(field => field.trim().toLowerCase());
        const n = fields.indexOf('name'), a = fields.indexOf('alignment');
        if (n >= 0) styleNameIdx = n;
        if (a >= 0) styleAlignIdx = a;
        continue;
      }
      if (/^style\s*:/i.test(line) && styleAlignIdx >= 0) {
        const cols = rawLine.slice(rawLine.indexOf(':') + 1).split(',');
        if (cols.length > Math.max(styleNameIdx, styleAlignIdx)) {
          const name = cols[styleNameIdx].trim().toLowerCase();
          const align = Number(cols[styleAlignIdx].trim());
          const isTopStyle = section === 'styles-v4p'
            ? (align === 7 || align === 8 || align === 9)
            : (align === 5 || align === 6 || align === 7);
          if (name && isTopStyle) topAlignedStyles.add(name);
        }
      }
      continue;
    }
    if (section !== 'events') continue;
    if (/^format\s*:/i.test(line)) {
      const fields = line.slice(line.indexOf(':') + 1).split(',').map(field => field.trim().toLowerCase());
      const s = fields.indexOf('start'), e = fields.indexOf('end'), st = fields.indexOf('style'), tx = fields.indexOf('text');
      if (s >= 0 && e >= 0 && tx >= 0) {
        startIdx = s; endIdx = e; styleIdx = st >= 0 ? st : 3; textIdx = tx; fieldCount = fields.length;
      }
      continue;
    }
    if (!/^dialogue\s*:/i.test(line)) continue;
    const body = rawLine.slice(rawLine.indexOf(':') + 1);
    const parts: string[] = [];
    let rest = body;
    for (let i = 0; i < fieldCount - 1; i++) {
      const comma = rest.indexOf(',');
      if (comma < 0) break;
      parts.push(rest.slice(0, comma).trim());
      rest = rest.slice(comma + 1);
    }
    parts.push(rest);
    if (parts.length <= Math.max(startIdx, endIdx, textIdx)) continue;
    const start = assTimestampToVtt(parts[startIdx]), end = assTimestampToVtt(parts[endIdx]);
    if (!start || !end || end.ms <= start.ms) continue;
    const inlineState: AssInlineState = { italic: false, bold: false, underline: false, drawing: false };
    const inlineAlignMatch = parts[textIdx].match(/\{\\[^}]*\\?an([1-9])\b/i);
    const styleName = (parts[styleIdx] || '').trim().toLowerCase();
    const isTopAligned = inlineAlignMatch
      ? ['7', '8', '9'].includes(inlineAlignMatch[1])
      : topAlignedStyles.has(styleName);
    const caption = parts[textIdx]
      .replace(/\\[Nn]/g, '\n')
      .replace(/\\h/g, ' ')
      .split('\n')
      .map(row => formatAssCueLineToVtt(row, inlineState))
      .filter(Boolean)
      .join('\n');
    if (caption) {
      const cueSettings = isTopAligned ? ' line:8%' : '';
      cues.push({
        startMs: start.ms,
        endMs: end.ms,
        order: cues.length,
        block: `${start.vtt} --> ${end.vtt}${cueSettings}\n${caption}`,
      });
    }
  }
  cues.sort((a, b) => a.startMs - b.startMs || a.endMs - b.endMs || a.order - b.order);
  return cues.length ? `WEBVTT\n\n${cues.map(cue => cue.block).join('\n\n')}\n` : 'WEBVTT\n\n';
}
export function subtitleLanguagePriority(value?: string): number {
  const normalized = String(value || '').trim().toLowerCase();
  if (!normalized) return 2;
  if (/^(?:zh|zho|chi|chs|cht|cmn|yue)(?:[-_]|$)|chinese|中文|简体|繁体|繁體|简繁|双语|雙語|中字|国语|粤语/.test(normalized)) return 0;
  if (/^(?:en|eng)(?:[-_]|$)|english|英文|英语/.test(normalized)) return 1;
  return 2;
}
export function audioChannelLabel(channels?: number, channelLayout?: string): string {
  const layout = String(channelLayout || '').trim().toLowerCase();
  if (layout.includes('7.1')) return '7.1';
  if (layout.includes('5.1')) return '5.1';
  if (layout.includes('2.1')) return '2.1';
  if (layout === 'stereo') return t('Stereo');
  if (layout === 'mono') return t('Mono');
  if (channels === 8) return '7.1';
  if (channels === 6) return '5.1';
  if (channels === 2) return t('Stereo');
  if (channels === 1) return t('Mono');
  if (channels && channels > 2) return `${channels}ch`;
  return '';
}
const streamLanguageAliases: Record<string, string> = {
  chi: 'zh', zho: 'zh', eng: 'en', fra: 'fr', fre: 'fr', deu: 'de', ger: 'de',
  jpn: 'ja', kor: 'ko', spa: 'es', rus: 'ru', ita: 'it', por: 'pt',
};
export function mediaLanguageName(rawCode?: string): string {
  const raw = String(rawCode || '').trim();
  const lower = raw.toLowerCase();
  if (!raw || lower === 'und' || lower === 'unk' || lower === 'unknown' || lower === 'mul' || lower === 'zxx') return '';
  if (lower === 'chs') return uiLanguage() === 'zh-CN' ? '简体中文' : 'Simplified Chinese';
  if (lower === 'cht') return uiLanguage() === 'zh-CN' ? '繁体中文' : 'Traditional Chinese';
  const lookup = streamLanguageAliases[lower] || lower;
  try {
    const displayName = typeof Intl.DisplayNames === 'function' ? new Intl.DisplayNames([uiLanguage()], { type: 'language' }).of(lookup) : '';
    if (displayName && displayName.toLowerCase() !== lookup && displayName.toLowerCase() !== lower) return displayName;
  } catch {}
  return raw.length <= 3 ? raw.toUpperCase() : raw;
}
export function timeLabel(seconds: number | undefined) {
  seconds = Math.max(0, Math.floor(Number(seconds) || 0));
  const hours = Math.floor(seconds / 3600), minutes = Math.floor(seconds / 60) % 60;
  return `${hours ? `${hours}:` : ''}${hours ? String(minutes).padStart(2, '0') : minutes}:${String(seconds % 60).padStart(2, '0')}`;
}
export function mediaStreamLabel(stream: MediaStream) {
  const title = String(stream.title || '').trim();
  const langName = mediaLanguageName(stream.language);
  let name = title;
  if (!name && langName) name = langName;
  else if (title && langName && !title.toLowerCase().includes(langName.toLowerCase())) name = `${langName} (${title})`;
  if (!name) name = t`Track ${Number(stream.index) + 1}`;
  const codec = String(stream.codec || stream.type || '').trim().toLowerCase();
  const codecLabel = codec.startsWith('pcm_') ? 'PCM' : (codec ? mediaCodecNames[codec]?.() || codec.toUpperCase() : '');
  const channels = audioChannelLabel(stream.channels, stream.channelLayout);
  const forced = stream.forced && !/forced|强制/i.test(name) ? t('Forced') : '';
  return [name, codecLabel, channels, forced].filter(Boolean).join(' · ');
}
export function videoResolutionLabel(width?: number, height?: number): string {
  const w = Number(width) || 0;
  const h = Number(height) || 0;
  if (w <= 0 && h <= 0) return '';
  if (w > 0 && h > 0) {
    const longEdge = Math.max(w, h);
    const shortEdge = Math.min(w, h);
    if (longEdge >= 3600 || shortEdge >= 2000) return '4K';
    if (longEdge >= 2400 || shortEdge >= 1400) return '1440p';
    if (longEdge >= 1800 || shortEdge >= 1000) return '1080p';
    if (longEdge >= 1200 || shortEdge >= 700) return '720p';
    return '';
  }
  if (w > 0) {
    if (w >= 3600) return '4K';
    if (w >= 2400) return '1440p';
    if (w >= 1800) return '1080p';
    if (w >= 1200) return '720p';
    return '';
  }
  if (h >= 2000) return '4K';
  if (h >= 1400) return '1440p';
  if (h >= 1000) return '1080p';
  if (h >= 700) return '720p';
  return '';
}

export type SubtitleSizePreset = 'small' | 'normal' | 'large' | 'xlarge';

export interface AutoSubtitleLayoutOptions {
  containerWidth: number;
  containerHeight: number;
  videoWidth: number;
  videoHeight: number;
  aspectMode?: string;
  zoomLevel?: number;
  isFullscreen?: boolean;
  fontSize?: SubtitleSizePreset;
  lift?: 'auto' | number;
  hasSecondary?: boolean;
  controlBarHeight?: number;
  headingHeight?: number;
}

export interface AutoSubtitleLayout {
  fontPx: number;
  secondaryFontPx: number;
  liftPx: number;
  idleBottom: number;
  controlsBottom: number;
  controls2Bottom: number;
  topSafe: number;
  topSafeControls: number;
  inlineSafe: number;
  secondaryGap: number;
  letterboxBottom: number;
  letterboxInline: number;
}

export function isTopAlignedCue(cue: { line?: number | string; snapToLines?: boolean } | null | undefined): boolean {
  if (!cue || typeof cue.line !== 'number' || !Number.isFinite(cue.line)) return false;
  if (cue.snapToLines === false) return cue.line >= 0 && cue.line <= 25;
  // When snapToLines is true (default WebVTT integer line grid), only top grid rows (0..2) are top-aligned;
  // positive bottom-area row numbers (e.g. line:14) must stay bottom-anchored.
  return cue.line >= 0 && cue.line <= 2;
}

export function computeSubtitleFontPx(
  containerWidth: number,
  containerHeight: number,
  fontSize: SubtitleSizePreset = 'normal',
): { fontPx: number; secondaryFontPx: number; refHeight: number } {
  const cw = Math.max(0, Number(containerWidth) || 0);
  const ch = Math.max(0, Number(containerHeight) || 0);
  // Use the stage's 16:9 reference height so perceived subtitle size stays identical across
  // 16:9, 1.85:1, 2.00:1, 2.39:1 (cropped or hard-matted), and 4:3 videos in the same stage.
  const refHeight = cw > 0 && ch > 0
    ? Math.min(ch, cw * (9 / 16))
    : (ch > 0 ? ch : (cw > 0 ? cw * (9 / 16) : 720));
  let fontPx: number;
  if (fontSize === 'small') fontPx = Math.round(clamp(refHeight * 0.026, 16, 52));
  else if (fontSize === 'large') fontPx = Math.round(clamp(refHeight * 0.043, 24, 84));
  else if (fontSize === 'xlarge') fontPx = Math.round(clamp(refHeight * 0.052, 28, 102));
  else fontPx = Math.round(clamp(refHeight * 0.035, 20, 68));
  const secondaryFontPx = Math.round(clamp(fontPx * 0.80, 15, 54));
  return { fontPx, secondaryFontPx, refHeight };
}

export function computeAutoSubtitleLayout(opts: AutoSubtitleLayoutOptions): AutoSubtitleLayout {
  const cw = Number(opts.containerWidth) || 0;
  const ch = Number(opts.containerHeight) || 0;
  const fontSize = opts.fontSize || 'normal';
  const ctrlBase = Math.max(76, Math.round((opts.controlBarHeight || 56) + 28));
  const headingClear = Math.max(64, Math.round((opts.headingHeight || 64) + 12));
  const { fontPx, secondaryFontPx, refHeight } = computeSubtitleFontPx(cw || 1280, ch || 720, fontSize);
  const secondaryGap = Math.round(fontPx * 1.55 + 10);
  const liftPx = opts.lift && opts.lift !== 'auto'
    ? Math.round((Number(opts.lift) || 0) * clamp(refHeight / 1080, 0.45, 2.5))
    : 0;

  if (cw <= 0 || ch <= 0) {
    return {
      fontPx,
      secondaryFontPx,
      liftPx,
      idleBottom: 20,
      controlsBottom: ctrlBase,
      controls2Bottom: ctrlBase + 44,
      topSafe: 12,
      topSafeControls: headingClear,
      inlineSafe: 0,
      secondaryGap,
      letterboxBottom: 0,
      letterboxInline: 0,
    };
  }

  const aspectMode = opts.aspectMode || 'contain';
  let vw = Number(opts.videoWidth) || 0;
  let vh = Number(opts.videoHeight) || 0;
  if (aspectMode === '16:9') { vw = 16; vh = 9; }
  else if (aspectMode === '21:9') { vw = 21; vh = 9; }
  else if (aspectMode === '4:3') { vw = 4; vh = 3; }

  const zoom = Math.max(1, Number(opts.zoomLevel) || 1);
  let renderedW = cw;
  let renderedH = ch;
  let letterboxBottom = 0;
  let letterboxInline = 0;
  if (aspectMode !== 'cover' && vw > 0 && vh > 0) {
    const scale = Math.min(cw / vw, ch / vh) * zoom;
    renderedW = Math.min(cw, vw * scale);
    renderedH = Math.min(ch, vh * scale);
    letterboxBottom = Math.max(0, (ch - renderedH) / 2);
    letterboxInline = Math.max(0, (cw - renderedW) / 2);
  }

  // Single smooth, video-aspect-invariant baseline anchored to the stage's 16:9 reference frame.
  // At 1080p fullscreen this places captions ~35px from the bottom: cleanly centered inside the
  // 140px bottom black bar of BOTH cropped (1920x800) AND hard-matted (1920x1080) 2.39:1 films,
  // and at a consistent cinema lower margin for 16:9 / 1.85:1 / 2.00:1 films with zero cliff jumps.
  const twoLineHeight = Math.round(fontPx * 2.8 + 10);
  const captionStackHeight = opts.hasSecondary ? twoLineHeight + Math.round(secondaryGap * 0.65) : twoLineHeight;
  const baseIdleBottom = Math.round(clamp(refHeight * 0.032, 14, 42));
  const stageLetterbox = Math.max(0, (ch - refHeight) / 2);
  let idleBottom = baseIdleBottom;
  if (letterboxBottom > baseIdleBottom + captionStackHeight + 24 && stageLetterbox > baseIdleBottom + captionStackHeight + 24) {
    // Tall/portrait viewport with actual letterboxing (not cover-zoomed): keep captions close below
    // the 16:9 picture instead of stranding them hundreds of pixels away at the screen bottom.
    idleBottom = Math.round(Math.max(baseIdleBottom, stageLetterbox - captionStackHeight - 16));
  }

  const topSafe = (letterboxBottom >= 64 && stageLetterbox >= 64) ? Math.max(12, Math.round(stageLetterbox * 0.2)) : 12;
  const topSafeControls = Math.max(topSafe, headingClear);
  const inlineSafe = letterboxInline >= 40 ? Math.min(Math.round(cw * 0.28), Math.max(0, Math.round(letterboxInline - 16))) : 0;

  return {
    fontPx,
    secondaryFontPx,
    liftPx,
    idleBottom,
    controlsBottom: Math.max(ctrlBase, idleBottom),
    controls2Bottom: Math.max(ctrlBase + 44, idleBottom),
    topSafe,
    topSafeControls,
    inlineSafe,
    secondaryGap,
    letterboxBottom: Math.round(letterboxBottom),
    letterboxInline: Math.round(letterboxInline),
  };
}

export function computeAutoSubtitleBottom(
  containerWidth: number,
  containerHeight: number,
  videoWidth: number,
  videoHeight: number,
  aspectMode = 'contain',
): number {
  return computeAutoSubtitleLayout({
    containerWidth,
    containerHeight,
    videoWidth,
    videoHeight,
    aspectMode,
    isFullscreen: containerHeight >= 900,
  }).idleBottom;
}

export function subtitleTrackSortWeight(stream: { language?: string; title?: string; codec?: string; forced?: boolean }): number {
  const lang = subtitleLanguagePriority(`${stream.language || ''} ${stream.title || ''}`);
  const isForced = Boolean(stream.forced) || /\bforced\b/i.test(stream.title || '');
  const isBitmap = (stream.codec || '').toLowerCase() === 'hdmv_pgs_subtitle';
  return lang * 10 + (isForced ? 4 : 0) + (isBitmap ? 1 : 0);
}

export type SubtitleFontToken = 'latin' | 'zh-hans' | 'zh-hant' | 'ja' | 'ko' | 'ar' | 'he' | 'th' | 'hi';

const TRADITIONAL_CHINESE_CHARS = /[這們為說來時個國會沒對過還點給讓從開關體學見話請謝問經現實動進種無機發電頭車門長間題網書畫聽]/;
const SIMPLIFIED_CHINESE_CHARS = /[这们为说来时个国会没对过还点给让从开关体学见话请谢问经现实动进种无机发电头车门长间题网书画听]/;

export function subtitleFontProfile(
  language?: string,
  label?: string,
  sampleText?: string,
): { token: SubtitleFontToken; lang: string } {
  const rawLang = (language || '').trim().toLowerCase().replace(/_/g, '-');
  const combined = `${rawLang} ${(label || '').trim().toLowerCase()}`;
  const sample = (sampleText || '').slice(0, 600);

  if (/\b(zh-hant|zh-tw|zh-hk|zh-mo|cht|big5)\b|繁[體体]|正[體体]|traditional|cantonese|粵|粤/.test(combined)) {
    return { token: 'zh-hant', lang: 'zh-TW' };
  }
  if (/\b(zh-hans|zh-cn|zh-sg|chs|gb|gbk|gb18030)\b|简[体體]|simplified/.test(combined)) {
    return { token: 'zh-hans', lang: 'zh-CN' };
  }
  if (/\b(ja|jpn|jp|japanese)\b|日[语語文]/.test(combined)) {
    return { token: 'ja', lang: 'ja' };
  }
  if (/\b(ko|kor|kr|korean)\b|[韩韓][语語文]|한국어/.test(combined)) {
    return { token: 'ko', lang: 'ko' };
  }
  if (/\b(ar|ara|fa|per|fas|ur|urd|arabic|persian|urdu)\b/.test(combined)) {
    return { token: 'ar', lang: rawLang.startsWith('fa') ? 'fa' : rawLang.startsWith('ur') ? 'ur' : 'ar' };
  }
  if (/\b(he|heb|iw|hebrew)\b/.test(combined)) {
    return { token: 'he', lang: 'he' };
  }
  if (/\b(th|tha|thai)\b/.test(combined)) {
    return { token: 'th', lang: 'th' };
  }
  if (/\b(hi|hin|mr|mar|ne|nep|hindi)\b/.test(combined)) {
    return { token: 'hi', lang: 'hi' };
  }
  if (/\b(zh|chi|zho|chinese)\b|中[文语語]|国[语語]|國[語语]|华[语語]|華[語语]|双[语語]|雙[語语]/.test(combined)) {
    if (sample && TRADITIONAL_CHINESE_CHARS.test(sample) && !SIMPLIFIED_CHINESE_CHARS.test(sample)) {
      return { token: 'zh-hant', lang: 'zh-TW' };
    }
    return { token: 'zh-hans', lang: 'zh-CN' };
  }

  // Fallback to Unicode script detection on cue text when metadata is missing or generic ("und").
  if (sample) {
    if (/[\u3040-\u30FF]/.test(sample)) return { token: 'ja', lang: 'ja' };
    if (/[\uAC00-\uD7AF\u1100-\u11FF]/.test(sample)) return { token: 'ko', lang: 'ko' };
    if (/[\u0600-\u06FF]/.test(sample)) return { token: 'ar', lang: 'ar' };
    if (/[\u0590-\u05FF]/.test(sample)) return { token: 'he', lang: 'he' };
    if (/[\u0E00-\u0E7F]/.test(sample)) return { token: 'th', lang: 'th' };
    if (/[\u0900-\u097F]/.test(sample)) return { token: 'hi', lang: 'hi' };
    if (/[\u4E00-\u9FFF]/.test(sample)) {
      if (TRADITIONAL_CHINESE_CHARS.test(sample) && !SIMPLIFIED_CHINESE_CHARS.test(sample)) {
        return { token: 'zh-hant', lang: 'zh-TW' };
      }
      return { token: 'zh-hans', lang: 'zh-CN' };
    }
  }
  return { token: 'latin', lang: rawLang && rawLang !== 'und' ? rawLang : 'en' };
}
export class RequestError extends Error {
  constructor(message: string, public status: number, public requestID = '', public data?: unknown) {
    super(requestID ? `${message} (${t`Reference: ${requestID}`})` : message);
  }
}
export const errorMessage = (error: unknown) => error instanceof Error ? error.message : String(error);
const PROFILE_STORAGE_KEY = 'ct.profileId';
export function activeProfileId(): string {
  try {
    const val = localStorage.getItem(PROFILE_STORAGE_KEY)?.trim() || 'default';
    return /^[a-zA-Z0-9_-]{1,40}$/.test(val) ? val : 'default';
  } catch {
    return 'default';
  }
}
export function setActiveProfileId(id: string): void {
  try {
    const clean = /^[a-zA-Z0-9_-]{1,40}$/.test(id.trim()) ? id.trim() : 'default';
    localStorage.setItem(PROFILE_STORAGE_KEY, clean);
  } catch { /* ignore storage errors */ }
}

export function isTorrentActive(torrent: Torrent | undefined): boolean {
  if (!torrent || awaitingArchive(torrent) || downloadFinished(torrent)) return false;
  if (torrent.Active === true) return true;
  if (torrent.Active == null) {
    return torrent.Status
      ? ['metadata', 'waiting', 'downloading'].includes(torrent.Status)
      : !!torrent.Started && Number(torrent.Percent) < 100;
  }
  return false;
}

export function isTorrentQueued(torrent: Torrent | undefined): boolean {
  if (!torrent || awaitingArchive(torrent) || downloadFinished(torrent) || torrent.Review) return false;
  if (torrent.Error || torrent.Status === 'error') return false;
  return torrent.Status === 'queued' || (!!torrent.Started && torrent.Active === false);
}

export function isTorrentPaused(torrent: Torrent | undefined): boolean {
  if (!torrent || awaitingArchive(torrent) || downloadFinished(torrent) || torrent.Review) return false;
  if (torrent.Error || torrent.Status === 'error') return false;
  return !torrent.Started;
}

export interface TorrentAttention {
  code: 'import-error' | 'disk-paused' | 'error' | 'stalled';
  reason: string;
  actionLabel: string;
  action: 'open-storage' | 'torrent-replace-source' | 'torrent-toggle';
}

export function torrentAttentionReason(torrent: Torrent | undefined): TorrentAttention | null {
  if (!torrent || torrent.Review) return null;
  if (torrent.ArchiveState === 'error' || torrent.ArchiveError) {
    return {
      code: 'import-error',
      reason: torrent.ArchiveError || t('Import conflict or failure'),
      actionLabel: t('Check storage'),
      action: 'open-storage',
    };
  }
  if (downloadFinished(torrent)) return null;
  if (torrent.PausedReason === 'disk') {
    return {
      code: 'disk-paused',
      reason: t('Paused automatically to protect low disk space'),
      actionLabel: t('Check storage'),
      action: 'open-storage',
    };
  }
  // Never flag manual pauses, intentional replacements, or normal queueing as failures (#42).
  if (torrent.PausedReason === 'manual' || torrent.PausedReason === 'replaced') return null;
  if (torrent.Error || torrent.Status === 'error') {
    return {
      code: 'error',
      reason: torrent.Error ? t(torrent.Error) : t('Download error'),
      actionLabel: t('Swap source'),
      action: 'torrent-replace-source',
    };
  }
  if (torrent.Started && (torrent.StallCount ?? 0) >= 3 && !isTorrentQueued(torrent)) {
    return {
      code: 'stalled',
      reason: t`Stalled (${torrent.StallCount} zero-speed checks)`,
      actionLabel: t('Swap source'),
      action: 'torrent-replace-source',
    };
  }
  return null;
}

export function parseVerifiedReleaseDate(raw?: string, now = Date.now()): { dateMs: number; verified: boolean; future: boolean } {
  const s = (raw || '').trim();
  // Require full YYYY-MM-DD (reject year-only "2024" or empty) so partial dates are not misclassified (#39).
  if (!/^\d{4}-\d{2}-\d{2}/.test(s)) return { dateMs: NaN, verified: false, future: false };
  const ms = Date.parse(s.slice(0, 10) + 'T00:00:00Z');
  if (!Number.isFinite(ms)) return { dateMs: NaN, verified: false, future: false };
  if (ms > now + 86400000) return { dateMs: ms, verified: false, future: true };
  return { dateMs: ms, verified: true, future: false };
}

export function isRecentFilmRelease(raw?: string, windowDays = 90, now = Date.now()): boolean {
  const parsed = parseVerifiedReleaseDate(raw, now);
  if (!parsed.verified) return false;
  return parsed.dateMs >= now - windowDays * 86400000;
}

export type LibrarySortKey = 'name' | 'newest' | 'size' | 'speed' | 'progress' | 'eta' | 'peers' | 'queue';
export type SortDirection = 'asc' | 'desc';

const VALID_LIBRARY_SORTS = new Set<LibrarySortKey>(['name', 'newest', 'size', 'speed', 'progress', 'eta', 'peers', 'queue']);

export function normalizeLibrarySort(raw: string | null | undefined): LibrarySortKey {
  const value = (raw || '').trim() as LibrarySortKey;
  return VALID_LIBRARY_SORTS.has(value) ? value : 'name';
}

export function defaultSortDirection(sort: LibrarySortKey): SortDirection {
  return sort === 'name' || sort === 'eta' || sort === 'queue' ? 'asc' : 'desc';
}

export function diskSortFor(sort: LibrarySortKey): 'name' | 'newest' | 'size' {
  if (sort === 'name' || sort === 'newest' || sort === 'size') return sort;
  return 'newest';
}

export function isVolatileTransferSort(sort: LibrarySortKey): boolean {
  return sort === 'speed' || sort === 'eta' || sort === 'peers';
}

export function torrentTargetBytes(torrent: Torrent | undefined): number {
  if (!torrent) return 0;
  const sel = Number(torrent.SelectedSize) || 0;
  const total = Number(torrent.Size) || 0;
  return sel > 0 && sel < total ? sel : total;
}

export function torrentDownloadedBytes(torrent: Torrent | undefined): number {
  if (!torrent) return 0;
  const sel = Number(torrent.SelectedSize) || 0;
  const total = Number(torrent.Size) || 0;
  return sel > 0 && sel < total ? (Number(torrent.SelectedDownloaded) || 0) : (Number(torrent.Downloaded) || 0);
}

export function torrentProgressPercent(torrent: Torrent | undefined): number {
  if (!torrent) return 0;
  if (downloadFinished(torrent)) return 100;
  const sel = Number(torrent.SelectedSize) || 0;
  const total = Number(torrent.Size) || 0;
  if (sel > 0 && sel < total) return clamp((Number(torrent.SelectedDownloaded) || 0) / sel * 100);
  return clamp(torrent.Percent);
}

export function torrentRemainingBytes(torrent: Torrent | undefined): number {
  if (!torrent || downloadFinished(torrent)) return 0;
  const target = torrentTargetBytes(torrent);
  if (target <= 0) return 0;
  return Math.max(0, target - torrentDownloadedBytes(torrent));
}

export interface SortableTransferItem {
  key: string;
  name: string;
  size: number;
  modified: number;
  torrent?: Torrent;
}

const transferNameCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

function transferStatusRank(torrent: Torrent | undefined): number {
  if (!torrent) return 5;
  if (isTorrentActive(torrent)) return 0;
  if (isTorrentQueued(torrent)) return 1;
  if (torrent.Error || torrent.Status === 'error') return 2;
  if (isTorrentPaused(torrent)) return 3;
  return 4;
}

export function sortTransferItems<T extends SortableTransferItem>(
  items: T[],
  sort: LibrarySortKey,
  dir: SortDirection,
): T[] {
  const mult = dir === 'asc' ? 1 : -1;
  return [...items].sort((a, b) => {
    const ta = a.torrent, tb = b.torrent;
    if (sort === 'speed') {
      const ra = Number(ta?.DownloadRate) || 0;
      const rb = Number(tb?.DownloadRate) || 0;
      if (ra !== rb) return (ra - rb) * mult;
      const sa = transferStatusRank(ta), sb = transferStatusRank(tb);
      if (sa !== sb) return sa - sb;
      const pa = torrentProgressPercent(ta), pb = torrentProgressPercent(tb);
      if (pa !== pb) return pb - pa;
    } else if (sort === 'progress') {
      const pa = torrentProgressPercent(ta), pb = torrentProgressPercent(tb);
      if (pa !== pb) return (pa - pb) * mult;
      const ra = Number(ta?.DownloadRate) || 0, rb = Number(tb?.DownloadRate) || 0;
      if (ra !== rb) return rb - ra;
    } else if (sort === 'eta') {
      const ea = Number(ta?.ETASeconds) || 0;
      const eb = Number(tb?.ETASeconds) || 0;
      const validA = ea > 0 && Number.isFinite(ea);
      const validB = eb > 0 && Number.isFinite(eb);
      if (validA !== validB) return validA ? -1 : 1;
      if (validA && validB && ea !== eb) return (ea - eb) * mult;
    } else if (sort === 'peers') {
      const pa = Number(ta?.ActivePeers) || 0, pb = Number(tb?.ActivePeers) || 0;
      if (pa !== pb) return (pa - pb) * mult;
      const tpa = Number(ta?.TotalPeers) || 0, tpb = Number(tb?.TotalPeers) || 0;
      if (tpa !== tpb) return (tpa - tpb) * mult;
    } else if (sort === 'queue') {
      const qa = Number(ta?.QueueOrder) || 0;
      const qb = Number(tb?.QueueOrder) || 0;
      const hasA = qa > 0, hasB = qb > 0;
      if (hasA !== hasB) return hasA ? -1 : 1;
      if (hasA && hasB && qa !== qb) return (qa - qb) * mult;
    } else if (sort === 'size') {
      const sa = torrentTargetBytes(ta) || a.size || 0;
      const sb = torrentTargetBytes(tb) || b.size || 0;
      if (sa !== sb) return (sa - sb) * mult;
    } else if (sort === 'newest') {
      const ma = a.modified || (Number(ta?.QueueOrder) || 0);
      const mb = b.modified || (Number(tb?.QueueOrder) || 0);
      if (ma !== mb) return (ma - mb) * mult;
    } else if (sort === 'name') {
      const cmp = transferNameCollator.compare(a.name, b.name);
      if (cmp !== 0) return cmp * mult;
    }
    const fallback = transferNameCollator.compare(a.name, b.name);
    if (fallback !== 0) return fallback;
    return a.key < b.key ? -1 : a.key > b.key ? 1 : 0;
  });
}

export interface QueueSummary {
  remainingBytes: number;
  totalDownloadRate: number;
  etaSeconds: number;
  unfinishedCount: number;
}

export function computeQueueSummary(torrents: Torrent[]): QueueSummary {
  let remainingBytes = 0;
  let totalDownloadRate = 0;
  let unfinishedCount = 0;
  for (const torrent of torrents) {
    const rate = Number(torrent.DownloadRate) || 0;
    if (rate > 0) totalDownloadRate += rate;
    if (!downloadFinished(torrent)) {
      unfinishedCount++;
      remainingBytes += torrentRemainingBytes(torrent);
    }
  }
  const etaSeconds = remainingBytes > 0 && totalDownloadRate >= 1024
    ? Math.round(remainingBytes / totalDownloadRate)
    : 0;
  return { remainingBytes, totalDownloadRate, etaSeconds, unfinishedCount };
}

export function compactDuration(seconds: number): string {
  const s = Math.max(0, Math.round(Number(seconds) || 0));
  if (s <= 0) return '';
  if (s < 60) return t`${s}s`;
  const mins = Math.round(s / 60);
  if (mins < 60) return t`${mins}m`;
  const hrs = Math.floor(mins / 60);
  const remMins = mins % 60;
  if (hrs < 24) return remMins > 0 ? t`${hrs}h ${remMins}m` : t`${hrs}h`;
  const days = Math.floor(hrs / 24);
  const remHrs = hrs % 24;
  return remHrs > 0 ? t`${days}d ${remHrs}h` : t`${days}d`;
}

export function buildSparklinePaths(samples: number[], width = 64, height = 20): { linePath: string; areaPath: string; peak: number } {
  if (!samples.length) return { linePath: '', areaPath: '', peak: 0 };
  const clean = samples.map(v => Math.max(0, Number(v) || 0));
  const peak = Math.max(...clean);
  if (peak <= 0) {
    const y = (height - 1).toFixed(1);
    return {
      linePath: `M0,${y} L${width},${y}`,
      areaPath: '',
      peak: 0,
    };
  }
  const padTop = 2;
  const usableHeight = Math.max(1, height - padTop - 1);
  const n = clean.length;
  const pts: [number, number][] = clean.map((v, idx) => {
    const x = n === 1 ? width : (idx / (n - 1)) * width;
    const y = padTop + usableHeight * (1 - v / peak);
    return [Number(x.toFixed(1)), Number(y.toFixed(1))];
  });
  const linePath = pts.map(([x, y], i) => `${i === 0 ? 'M' : 'L'}${x},${y}`).join(' ');
  const firstX = pts[0][0];
  const lastX = pts[pts.length - 1][0];
  const areaPath = `${linePath} L${lastX},${height} L${firstX},${height} Z`;
  return { linePath, areaPath, peak };
}

export async function request(url: string, { body, method = 'GET', headers, ...options }: RequestInit = {}) {
  const merged = new Headers(headers);
  const pid = activeProfileId();
  if (pid && pid !== 'default' && !merged.has('X-Profile-Id')) {
    merged.set('X-Profile-Id', pid);
  }
  const started = typeof performance !== 'undefined' ? performance.now() : Date.now();
  let response: Response;
  try {
    response = await fetch(url, { method, body, headers: merged, credentials: 'same-origin', ...options });
  } catch (err) {
    if (!(err && typeof err === 'object' && 'name' in err && (err as { name?: unknown }).name === 'AbortError')) {
      const elapsed = (typeof performance !== 'undefined' ? performance.now() : Date.now()) - started;
      trackApiOutcome(url, 0, elapsed, err instanceof Error ? err.message : 'Network error');
    }
    throw err;
  }
  const elapsed = (typeof performance !== 'undefined' ? performance.now() : Date.now()) - started;
  if (!response.ok) {
    const original = (await response.text()).trim().slice(0, 500);
    let data: unknown;
    if (response.headers.get('Content-Type')?.includes('application/json')) {
      try { data = JSON.parse(original); } catch { /* Non-JSON error bodies remain readable below. */ }
    }
    const message = data && typeof data === 'object' && 'message' in data && typeof data.message === 'string' ? data.message : original;
    trackApiOutcome(url, response.status, elapsed, message);
    const translated = t(message);
    const reference = response.headers.get('X-Request-ID') || '';
    const requestID = /^[0-9a-f]{32}$/.test(reference) ? reference : '';
    const error = new RequestError(message ? uiLanguage() === 'zh-CN' && translated === message ?
      t`Request failed (${response.status}): ${message}` : translated : t`Request failed (${response.status})`, response.status, requestID, data);
    throw error;
  }
  trackApiOutcome(url, response.status, elapsed);
  return response;
}
export interface ParsedVttCue { start: number; end: number; text: string }
function parseVttTimestamp(raw: string): number {
  const parts = raw.trim().split(':');
  if (parts.length < 2 || parts.length > 3) return NaN;
  const seconds = Number(parts[parts.length - 1].replace(',', '.'));
  const minutes = Number(parts[parts.length - 2]);
  const hours = parts.length === 3 ? Number(parts[0]) : 0;
  if (!Number.isFinite(seconds) || !Number.isFinite(minutes) || !Number.isFinite(hours)) return NaN;
  return hours * 3600 + minutes * 60 + seconds;
}
export function parseWebVttCues(vtt: string): ParsedVttCue[] {
  const blocks = String(vtt || '').replace(/\r\n?/g, '\n').split(/\n{2,}/);
  const cues: ParsedVttCue[] = [];
  for (const block of blocks) {
    const lines = block.trim().split('\n');
    if (!lines.length || /^(WEBVTT|NOTE\b|STYLE\b|REGION\b)/.test(lines[0])) continue;
    const arrowIdx = lines.findIndex(line => line.includes('-->'));
    if (arrowIdx < 0) continue;
    const [rawStart, rawRest] = lines[arrowIdx].split('-->');
    const rawEnd = (rawRest || '').trim().split(/\s+/)[0] || '';
    const start = parseVttTimestamp(rawStart);
    const end = parseVttTimestamp(rawEnd);
    if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) continue;
    const text = lines
      .slice(arrowIdx + 1)
      .join('\n')
      .replace(/<[^>]+>/g, '')
      .replace(/&nbsp;/gi, ' ')
      .replace(/&lt;/gi, '<')
      .replace(/&gt;/gi, '>')
      .replace(/&amp;/gi, '&')
      .trim();
    if (text) cues.push({ start, end, text });
  }
  return cues;
}
export function decodeSubtitleBuffer(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer);
  if (bytes.length >= 3 && bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf) {
    return new TextDecoder('utf-8').decode(bytes.subarray(3));
  }
  if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xfe) {
    return new TextDecoder('utf-16le').decode(bytes.subarray(2));
  }
  if (bytes.length >= 2 && bytes[0] === 0xfe && bytes[1] === 0xff) {
    return new TextDecoder('utf-16be').decode(bytes.subarray(2));
  }
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes);
  } catch {
    for (const enc of ['gb18030', 'big5', 'windows-1252']) {
      try {
        return new TextDecoder(enc, { fatal: true }).decode(bytes);
      } catch { /* try next */ }
    }
    return new TextDecoder('utf-8').decode(bytes);
  }
}
