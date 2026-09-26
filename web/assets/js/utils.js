import { t, language as uiLanguage } from './i18n.js';
export const clamp = (value, min = 0, max = 100) => Math.min(max, Math.max(min, Number(value) || 0));
const mediaCodecNames = {
  aac: 'AAC', ac3: 'Dolby Digital', eac3: 'Dolby Digital Plus', flac: 'FLAC',
  h264: 'H.264', hevc: 'H.265 / HEVC', mp3: 'MP3', mov_text: t('Timed text'),
  opus: 'Opus', pcm_s16le: 'PCM', subrip: 'SRT', vorbis: 'Vorbis',
};
export function bytes(value) {
  let size = Math.max(0, Number(value) || 0), unit = 0;
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  while (size >= 1024 && unit < units.length - 1) { size /= 1024; unit++; }
  return `${size.toFixed(unit && size < 10 ? 1 : 0)} ${units[unit]}`;
}
export const fileURL = path => `/download/${path.split('/').map(encodeURIComponent).join('/')}`;
export const extension = path => path.split('/').pop().split('.').pop().toLowerCase();
export function fileKind(path) {
  const ext = extension(path);
  if (/^(mp4|m4v|mov|webm|mkv|avi|ts|mts|m2ts|mpg|mpeg|ogv|3gp|3g2|wmv|flv|vob)$/.test(ext)) return 'video';
  if (/^(mp3|mp2|m4a|m4b|mka|weba|aac|ac3|ogg|oga|opus|wav|flac|aiff|aif|aifc|wma|amr|ape)$/.test(ext)) return 'audio';
  if (/^(jpg|jpeg|png|gif|webp|avif|svg|bmp|heic|tif|tiff)$/.test(ext)) return 'image';
  if (/^(zip|rar|7z|tar|gz|bz2|xz)$/.test(ext)) return 'archive';
  if (/^(srt|vtt|ass|ssa|sub)$/.test(ext)) return 'subtitle';
  if (ext === 'torrent') return 'torrent';
  if (/^(txt|md|pdf|doc|docx|odt|rtf|epub|csv|xls|xlsx|ppt|pptx)$/.test(ext)) return 'document';
  return 'file';
}
export const isMedia = path => ['video', 'audio'].includes(fileKind(path));
export function flattenFiles(root, prefix = '') {
  return (root?.Children || []).flatMap(file => {
    const path = prefix ? `${prefix}/${file.Name}` : file.Name;
    return file.Directory ? flattenFiles(file, path) : [{ ...file, path }];
  });
}
export function fileComplete(file) {
  return file.Ready === true;
}
export function fileReadiness(torrents) {
  const ready = new Map();
  for (const torrent of Object.values(torrents || {})) {
    for (const file of torrent.Files || []) {
      ready.set(file.Path, ready.get(file.Path) !== false && fileComplete(file));
    }
  }
  return ready;
}
const torrentStatusLabels = { error: t('Error'), paused: t('Paused'), metadata: t('Fetching metadata'), 'review-metadata': t('Getting file list'), review: t('Choose files'), queued: t('Queued'), waiting: t('Waiting for peers'), downloading: t('Downloading'), checking: t('Verifying files'), seeding: t('Seeding'), complete: t('Complete'), 'selected-complete': t('Selected files complete') };
export function torrentStatusCode(torrent, config = {}) {
  if (torrent.Error) return 'error';
  if (Object.hasOwn(torrentStatusLabels, torrent.Status)) return torrent.Status === 'seeding' && config.EnableSeeding === false ? 'complete' : torrent.Status;
  if (!torrent.Loaded) return 'metadata';
  if (!torrent.Started) return 'paused';
  if (Number(torrent.Percent) >= 100) {
    if (torrent.Ready === false && torrent.SelectedReady !== true) return 'checking';
    return config.EnableSeeding ? 'seeding' : 'complete';
  }
  return 'downloading';
}
export const torrentStatus = (torrent, config = {}) => torrentStatusLabels[torrentStatusCode(torrent, config)];
export function downloadFinished(torrent) {
  if (torrent.Review || torrent.Error || torrent.Status === 'checking') return false;
  if (typeof torrent.Ready === 'boolean' || typeof torrent.SelectedReady === 'boolean') {
    return torrent.Ready === true || torrent.SelectedReady === true;
  }
  return ['complete', 'selected-complete', 'seeding'].includes(torrent.Status);
}
export function etaLabel(seconds) {
  if (typeof seconds !== 'number' || !Number.isFinite(seconds) || seconds < 0) return t('ETA unknown');
  if (seconds < 60) return t`ETA ${Math.ceil(seconds)}s`;
  if (seconds < 3600) return t`ETA ${Math.ceil(seconds / 60)}m`;
  return t`ETA ${Math.floor(seconds / 3600)}h ${Math.ceil(seconds % 3600 / 60)}m`;
}
export function srtToVtt(text) {
  const normalized = text.replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
  if (normalized.trimStart().startsWith('WEBVTT')) return normalized;
  return `WEBVTT\n\n${normalized.replace(/(\d{2}:\d{2}:\d{2}),(\d{3})/g, '$1.$2')}`;
}
export function timeLabel(seconds) {
  seconds = Math.max(0, Math.floor(Number(seconds) || 0));
  const hours = Math.floor(seconds / 3600), minutes = Math.floor(seconds / 60) % 60;
  return `${hours ? `${hours}:` : ''}${hours ? String(minutes).padStart(2, '0') : minutes}:${String(seconds % 60).padStart(2, '0')}`;
}
export function mediaStreamLabel(stream) {
  const language = String(stream.language || '').trim().toLowerCase();
  let name = String(stream.title || '').trim();
  if (!name && language && language !== 'und') {
    name = language.toUpperCase();
    try {
      const displayName = typeof Intl.DisplayNames === 'function' ? new Intl.DisplayNames([uiLanguage()], { type: 'language' }).of(language) : '';
      if (displayName && displayName.toLowerCase() !== language) name = displayName;
    } catch {}
  }
  if (!name) name = t`Track ${Number(stream.index) + 1}`;
  const codec = String(stream.codec || stream.type || '').trim().toLowerCase();
  return codec ? `${name} · ${mediaCodecNames[codec] || codec.toUpperCase()}` : name;
}
export async function request(url, { body, method = 'GET', ...options } = {}) {
  const response = await fetch(url, { method, body, credentials: 'same-origin', ...options });
  if (!response.ok) {
    const original = (await response.text()).trim().slice(0, 500);
    const translated = t(original);
    const error = new Error(original ? uiLanguage() === 'zh-CN' && translated === original ?
      t`Request failed (${response.status}): ${original}` : translated : t`Request failed (${response.status})`);
    error.status = response.status;
    throw error;
  }
  return response;
}
