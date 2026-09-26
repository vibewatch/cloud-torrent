import { language, t } from './i18n.js';
import { request } from './utils.js';
import { element } from './dom.js';

const entries = new Map(), queue = [];
let active = 0;
const keyFor = release => `${release.kind}:${release.id?.split(':')[0]}`;

export function localizedRelease(release) {
  if (!release || language() !== 'zh-CN') return release;
  const metadata = entries.get(keyFor(release))?.metadata;
  if (!metadata) return release;
  const result = { ...release, originalName: release.name,
    originalCredits: [...(release.director || []), ...(release.stars || [])],
    localizedSummary: Boolean(metadata.summary) };
  for (const key of ['name', 'summary', 'director', 'stars']) {
    if (metadata[key]?.length) result[key] = metadata[key];
  }
  return result;
}

export function loadChineseMetadata(releases, onUpdate, retry = false, priority = false) {
  if (language() !== 'zh-CN') return;
  for (const candidate of releases) {
    const release = candidate?.episodes?.at(-1) || candidate;
    if (!release?.id || !['movie', 'series'].includes(release.kind)) continue;
    const key = keyFor(release);
    let entry = entries.get(key);
    if (retry && entry?.error) {
      entries.delete(key);
      entry = null;
    }
    if (entry) {
      if (entry.loading) entry.listeners.add(onUpdate);
      if (priority) {
        const index = queue.findIndex(job => job.entry === entry);
        if (index > 0) queue.unshift(...queue.splice(index, 1));
      }
      continue;
    }
    entry = { loading: true, listeners: new Set([onUpdate]) };
    entries.set(key, entry);
    if (priority) queue.unshift({ release, entry });
    else queue.push({ release, entry });
  }
  drain();
}

function drain() {
  while (active < 3 && queue.length) {
    const { release, entry } = queue.shift();
    active++;
    (async () => {
      try {
        const response = await request(`/api/catalog/metadata?kind=${encodeURIComponent(release.kind)}&id=${encodeURIComponent(release.id)}&language=zh-CN`, {
          signal: AbortSignal.timeout(20000), cache: 'no-store',
        });
        const data = await response.json();
        if (!data || typeof data.available !== 'boolean' || !data.metadata || typeof data.metadata !== 'object' || Array.isArray(data.metadata) ||
          ['name', 'summary', 'sourceUrl', 'sourceName'].some(key => data.metadata[key] != null && typeof data.metadata[key] !== 'string') ||
          ['director', 'stars'].some(key => data.metadata[key] != null && (!Array.isArray(data.metadata[key]) || data.metadata[key].some(value => typeof value !== 'string')))) {
          throw new Error('Invalid Chinese metadata response');
        }
        entry.metadata = data.metadata;
        entry.available = data.available;
        entry.stale = data.stale === true;
      } catch (error) {
        entry.error = error;
        console.warn('Chinese catalog metadata:', error.message);
      } finally {
        entry.loading = false;
        active--;
        for (const listener of entry.listeners) listener();
        entry.listeners.clear();
        drain();
      }
    })();
  }
}

export function metadataNotice(release, retry) {
  if (language() !== 'zh-CN' || !release) return null;
  const entry = entries.get(keyFor(release));
  if (!entry || entry.loading) return element('p', { class: 'movie-source', role: 'status' }, t('Loading Chinese metadata…'));
  if (entry.error) {
    const button = element('button', { type: 'button', class: 'text-button', 'data-metadata-retry': '' }, t('Retry Chinese metadata'));
    // Reconciled dialog buttons use delegated handling; standalone review notices
    // retain this handler because they are inserted without reconciliation.
    button.addEventListener('click', retry);
    return element('p', { class: 'movie-source' }, t('Chinese metadata could not be loaded.'), ' ', button);
  }
  if (!entry.available) return element('p', { class: 'movie-source' }, t('Chinese metadata unavailable; original information is shown.'));
  const source = entry.metadata;
  let url;
  try { url = new URL(source.sourceUrl); } catch { return null; }
  if (url.protocol !== 'https:' || !['www.wikidata.org', 'zh.wikipedia.org', 'www.themoviedb.org'].includes(url.hostname)) return null;
  return element('p', { class: 'movie-source' },
    entry.stale ? `${t('Showing cached Chinese metadata while the source is unavailable.')} ` : '',
    `${t('Metadata source')} · `,
    element('a', { href: url.href, target: '_blank', rel: 'noopener noreferrer' }, t(source.sourceName || url.hostname)));
}
