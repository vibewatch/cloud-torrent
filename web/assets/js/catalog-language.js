import { language, t } from './i18n.js';
import { request } from './utils.js';
import { element } from './dom.js';

const entries = new Map(), queue = [];
let active = 0;
const keyFor = (release, episode = false) => episode ? `episode:${release.id}` : `${release.kind}:${release.id?.split(':')[0]}`;

export function localizedRelease(release, episode = false) {
  if (!release || language() !== 'zh-CN') return release;
  const metadata = entries.get(keyFor(release))?.metadata;
  if (!metadata) return release;
  const result = { ...release, originalName: release.name,
    originalCredits: [...(release.director || []), ...(release.stars || [])],
    localizedSummary: Boolean(metadata.summary) };
  for (const key of ['name', 'summary', 'director', 'stars']) {
    if (metadata[key]?.length) result[key] = metadata[key];
  }
  if (episode && release.kind === 'series') {
    const detail = entries.get(keyFor(release, true))?.metadata;
    if (detail?.episodeName) result.episodeName = detail.episodeName;
    if (detail?.episodeSummary) {
      result.summary = detail.episodeSummary;
      result.localizedSummary = false;
      result.localizedEpisodeSummary = true;
    }
  }
  return result;
}

export function loadChineseEpisode(release, onUpdate, retry = false) {
  if (release?.kind === 'series' && entries.get(keyFor(release))?.episodeDetails) {
    loadChineseMetadata([release], onUpdate, retry, true, true);
  }
}

export function loadChineseMetadata(releases, onUpdate, retry = false, priority = false, episode = false) {
  if (language() !== 'zh-CN') return;
  for (const candidate of releases) {
    const release = candidate?.episodes?.at(-1) || candidate;
    if (!release?.id || !['movie', 'series'].includes(release.kind)) continue;
    const key = keyFor(release, episode);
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
    if (priority) queue.unshift({ release, entry, episode });
    else queue.push({ release, entry, episode });
  }
  drain();
}

function drain() {
  while (active < 3 && queue.length) {
    const { release, entry, episode } = queue.shift();
    active++;
    (async () => {
      try {
        const response = await request(`/api/catalog/metadata?kind=${encodeURIComponent(release.kind)}&id=${encodeURIComponent(release.id)}&language=zh-CN${episode ? '&scope=episode' : ''}`, {
          signal: AbortSignal.timeout(20000), cache: 'no-store',
        });
        const data = await response.json();
        if (!data || typeof data.available !== 'boolean' || !data.metadata || typeof data.metadata !== 'object' || Array.isArray(data.metadata) ||
          ['name', 'summary', 'sourceUrl', 'sourceName', 'episodeName', 'episodeSummary'].some(key => data.metadata[key] != null && typeof data.metadata[key] !== 'string') ||
          data.metadata.sources != null && (!Array.isArray(data.metadata.sources) || data.metadata.sources.length > 12 ||
            data.metadata.sources.some(source => !source || typeof source.url !== 'string' || typeof source.name !== 'string')) ||
          ['director', 'stars'].some(key => data.metadata[key] != null && (!Array.isArray(data.metadata[key]) || data.metadata[key].some(value => typeof value !== 'string')))) {
          throw new Error('Invalid Chinese metadata response');
        }
        entry.metadata = data.metadata;
        entry.available = data.available;
        entry.stale = data.stale === true;
        entry.warning = typeof data.warning === 'string' ? data.warning : '';
        entry.episodeDetails = data.episodeDetails === true;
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
  return element('div', { class: 'movie-metadata' },
    entryNotice(entry, retry, false),
    release.kind === 'series' && entry?.episodeDetails ? entryNotice(entries.get(keyFor(release, true)), retry, true) : null);
}

function entryNotice(entry, retry, episode) {
  if (!entry || entry.loading) return element('p', { class: 'movie-source', role: 'status' },
    episode ? t('Loading Chinese episode details…') : t('Loading Chinese metadata…'));
  if (entry.error) {
    const button = element('button', { type: 'button', class: 'text-button', 'data-metadata-retry': '' }, t('Retry Chinese metadata'));
    // Reconciled dialog buttons use delegated handling; standalone review notices
    // retain this handler because they are inserted without reconciliation.
    button.addEventListener('click', retry);
    return element('p', { class: 'movie-source' }, episode ? t('Chinese episode details could not be loaded.') : t('Chinese metadata could not be loaded.'), ' ', button);
  }
  if (!entry.available) return element('p', { class: 'movie-source' },
    episode ? t('Chinese episode details unavailable; original episode information is retained.') : t('Chinese metadata unavailable; original information is shown.'));
  const source = entry.metadata;
  const sources = source.sources?.length ? source.sources : [{ url: source.sourceUrl, name: source.sourceName }];
  return element('p', { class: 'movie-source' },
    entry.stale ? `${t('Showing cached Chinese metadata while the source is unavailable.')} ` : '',
    entry.warning ? `${t(entry.warning)} ` : '',
    `${episode ? t('Episode metadata source') : t('Metadata source')} · `,
    ...sources.flatMap(source => {
      const link = sourceLink(source);
      return link ? [link, ' '] : [];
    }));
}

function sourceLink(source) {
  let url;
  try { url = new URL(source.url); } catch { return null; }
  if (url.protocol !== 'https:' || url.username || url.password ||
    !['www.wikidata.org', 'zh.wikipedia.org', 'www.themoviedb.org', 'bgm.tv'].includes(url.hostname)) return null;
  return element('a', { href: url.href, target: '_blank', rel: 'noopener noreferrer' }, t(source.name || url.hostname));
}
