export const clamp = (value, min = 0, max = 100) => Math.min(max, Math.max(min, Number(value) || 0));
export function bytes(value) {
  let size = Math.max(0, Number(value) || 0), unit = 0;
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  while (size >= 1024 && unit < units.length - 1) { size /= 1024; unit++; }
  return `${size.toFixed(unit && size < 10 ? 1 : 0)} ${units[unit]}`;
}
export const fileURL = path => `/download/${path.split('/').map(encodeURIComponent).join('/')}`;
export const extension = path => path.split('.').pop().toLowerCase();
export const isMedia = path => /^(mp4|m4v|mov|webm|mkv|avi|ts|mts|m2ts|mpg|mpeg|ogv|3gp|3g2|wmv|flv|vob|mp3|mp2|m4a|m4b|mka|weba|aac|ac3|ogg|oga|opus|wav|flac|aiff|aif|aifc|wma|amr|ape)$/.test(extension(path));
export function flattenFiles(root, prefix = '') {
  return (root?.Children || []).flatMap(file => {
    const path = prefix ? `${prefix}/${file.Name}` : file.Name;
    return file.Directory ? flattenFiles(file, path) : [{ ...file, path }];
  });
}
export function fileComplete(file) {
  if (Number(file.Size) === 0) return true;
  return file.Downloaded != null ? Number(file.Downloaded) >= Number(file.Size) : Number(file.Percent) >= 100;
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
export function torrentStatus(torrent, config = {}) {
  const labels = { error: 'Error', paused: 'Paused', metadata: 'Fetching metadata', waiting: 'Waiting for peers', downloading: 'Downloading', seeding: 'Seeding', complete: 'Complete', 'selected-complete': 'Selected files complete' };
  if (labels[torrent.Status]) return torrent.Status === 'seeding' && config.EnableSeeding === false ? 'Complete' : labels[torrent.Status];
  return torrent.Error ? 'Error' : !torrent.Loaded ? 'Fetching metadata' : !torrent.Started ? 'Paused' : Number(torrent.Percent) >= 100 ? (config.EnableSeeding ? 'Seeding' : 'Complete') : 'Downloading';
}
export function etaLabel(seconds) {
  if (typeof seconds !== 'number' || !Number.isFinite(seconds) || seconds < 0) return 'ETA unknown';
  if (seconds < 60) return `ETA ${Math.ceil(seconds)}s`;
  if (seconds < 3600) return `ETA ${Math.ceil(seconds / 60)}m`;
  return `ETA ${Math.floor(seconds / 3600)}h ${Math.ceil(seconds % 3600 / 60)}m`;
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
export async function request(url, { body, method = 'GET', ...options } = {}) {
  const response = await fetch(url, { method, body, credentials: 'same-origin', ...options });
  if (!response.ok) {
    const error = new Error((await response.text()).slice(0, 500) || `Request failed (${response.status})`);
    error.status = response.status;
    throw error;
  }
  return response;
}
