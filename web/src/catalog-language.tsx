import type { ReactNode } from 'react';
import { language, t } from './i18n.js';
import { errorMessage, request } from './utils.js';
import type { Release } from './types.js';

interface MetadataSource { url?: string; name?: string }
interface ChineseMetadata {
  name?: string;
  summary?: string;
  director?: string[];
  stars?: string[];
  episodeName?: string;
  episodeSummary?: string;
  sourceUrl?: string;
  sourceName?: string;
  sources?: MetadataSource[];
}
interface MetadataResponse {
  available: boolean;
  metadata: ChineseMetadata;
  stale?: boolean;
  warning?: string;
  episodeDetails?: boolean;
}
interface Entry {
  loading: boolean;
  listeners: Set<() => void>;
  metadata?: ChineseMetadata;
  available?: boolean;
  stale?: boolean;
  warning?: string;
  episodeDetails?: boolean;
  error?: unknown;
  failedAt?: number;
  retryCount?: number;
  retryTimer?: ReturnType<typeof setTimeout>;
}
type MetadataRelease = Partial<Release>;
interface Job { key: string; release: MetadataRelease & Pick<Release, 'id' | 'kind'>; entry: Entry; episode: boolean; priority: boolean }
type SeasonCandidate = MetadataRelease & { episodes?: MetadataRelease[] };
const entries = new Map<string, Entry>(), queue: Job[] = [];
const inFlight = new Map<Job, { controller: AbortController; canceledByLifecycle: boolean }>();
let active = 0, backgroundActive = true, consecutiveOutages = 0, outageUntil = 0, lastOutageError: unknown = null;
const keyFor = (release: MetadataRelease, episode = false) =>
  episode ? `episode:${release.id}` : `${release.kind}:${release.id?.split(':')[0]}`;

export function setChineseMetadataActive(enabled: boolean): void {
  if (backgroundActive === enabled) return;
  backgroundActive = enabled;
  if (!enabled) {
    for (const [key, entry] of entries) {
      if (entry.retryTimer) {
        clearTimeout(entry.retryTimer);
        entry.retryTimer = undefined;
        entries.delete(key);
      }
    }
    for (const item of queue) entries.delete(item.key);
    queue.length = 0;
    for (const [, state] of inFlight) {
      state.canceledByLifecycle = true;
      state.controller.abort();
    }
    return;
  }
  drain();
}

export function localizedRelease<T extends MetadataRelease | undefined | null>(release: T, episode = false): T {
  if (!release || language() !== 'zh-CN') return release;
  const metadata = entries.get(keyFor(release))?.metadata;
  if (!metadata) return release;
  const result = { ...release, originalName: release.originalName || release.name,
    originalCredits: [...(release.director || []), ...(release.stars || [])],
    localizedSummary: Boolean(metadata.summary) };
  if (metadata.name?.length) result.name = metadata.name;
  if (metadata.summary?.length) result.summary = metadata.summary;
  if (metadata.director?.length) result.director = metadata.director;
  if (metadata.stars?.length) result.stars = metadata.stars;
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

export function loadChineseEpisode(release: MetadataRelease | undefined | null, onUpdate: () => void, retry = false): void {
  if (release?.kind === 'series' && entries.get(keyFor(release))?.episodeDetails) {
    loadChineseMetadata([release], onUpdate, retry, true, true);
  }
}

export function loadChineseMetadata(releases: (SeasonCandidate | undefined | null)[], onUpdate: () => void,
  retry = false, priority = false, episode = false): void {
  if (language() !== 'zh-CN') return;
  if (retry) {
    consecutiveOutages = 0;
    outageUntil = 0;
    lastOutageError = null;
  }
  for (const candidate of releases) {
    const release = candidate?.episodes?.at(-1) || candidate;
    if (!release?.id || release.id.startsWith('db') || release.kind !== 'movie' && release.kind !== 'series') continue;
    const key = keyFor(release, episode);
    let entry = entries.get(key);
    let nextRetryCount = 0;
    if (entry?.error && !entry.retryTimer && (retry || (priority && (entry.retryCount ?? 0) < 1) || (entry.failedAt != null && Date.now() - entry.failedAt >= 30000 && (priority || Date.now() >= outageUntil)))) {
      nextRetryCount = retry ? 0 : (entry.retryCount ?? 0) + (priority ? 1 : 0);
      entries.delete(key);
      entry = undefined;
    }
    if (entry) {
      if (entry.loading || entry.retryTimer) entry.listeners.add(onUpdate);
      if (priority) {
        const index = queue.findIndex(job => job.entry === entry);
        if (index >= 0) {
          queue[index].priority = true;
          if (index > 0) queue.unshift(...queue.splice(index, 1));
        }
        for (const [job] of inFlight) if (job.entry === entry) job.priority = true;
      }
      continue;
    }
    if (!priority && !backgroundActive) continue;
    if (!priority && Date.now() < outageUntil && lastOutageError) {
      entries.set(key, { loading: false, listeners: new Set(), error: lastOutageError, failedAt: outageUntil - 30000 });
      continue;
    }
    entry = { loading: true, listeners: new Set([onUpdate]), retryCount: nextRetryCount };
    entries.set(key, entry);
    const job: Job = { key, release: { ...release, id: release.id, kind: release.kind }, entry, episode, priority };
    if (priority) queue.unshift(job);
    else queue.push(job);
  }
  drain();
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function validResponse(data: unknown): data is MetadataResponse {
  if (!isRecord(data) || typeof data.available !== 'boolean' || !isRecord(data.metadata)) return false;
  const metadata = data.metadata;
  return ['name', 'summary', 'sourceUrl', 'sourceName', 'episodeName', 'episodeSummary']
    .every(key => metadata[key] == null || typeof metadata[key] === 'string') &&
    (metadata.sources == null || Array.isArray(metadata.sources) && metadata.sources.length <= 12 &&
      metadata.sources.every((source: unknown) => isRecord(source) && typeof source.url === 'string' && typeof source.name === 'string')) &&
    ['director', 'stars'].every(key => metadata[key] == null ||
      Array.isArray(metadata[key]) && metadata[key].every((value: unknown) => typeof value === 'string'));
}

function drain(): void {
  while (active < 3 && queue.length) {
    const nextIndex = backgroundActive ? 0 : queue.findIndex(item => item.priority);
    if (nextIndex < 0) break;
    const [job] = queue.splice(nextIndex, 1);
    if (!job) break;
    const { release, entry, episode } = job;
    if (!job.priority && Date.now() < outageUntil && lastOutageError) {
      entry.error = lastOutageError;
      entry.failedAt = outageUntil - 30000;
      entry.loading = false;
      for (const listener of entry.listeners) listener();
      entry.listeners.clear();
      continue;
    }
    const state = { controller: new AbortController(), canceledByLifecycle: false };
    inFlight.set(job, state);
    active++;
    void (async () => {
      try {
        const response = await request(`/api/catalog/metadata?kind=${encodeURIComponent(release.kind)}&id=${encodeURIComponent(release.id)}&language=zh-CN${episode ? '&scope=episode' : ''}`, {
          signal: AbortSignal.any([state.controller.signal, AbortSignal.timeout(12000)]), cache: 'no-store',
        });
        const data: unknown = await response.json();
        if (!validResponse(data)) throw new Error('Invalid Chinese metadata response');
        consecutiveOutages = 0;
        outageUntil = 0;
        lastOutageError = null;
        entry.error = undefined;
        entry.failedAt = undefined;
        entry.metadata = data.metadata;
        entry.available = data.available;
        entry.stale = data.stale === true;
        entry.warning = typeof data.warning === 'string' ? data.warning : '';
        entry.episodeDetails = data.episodeDetails === true;
        if (entry.warning) {
          console.warn('[catalog-metadata]', release.id, entry.warning);
        } else if (entry.stale) {
          console.warn('[catalog-metadata]', release.id, 'serving cached Chinese metadata while upstream source is unavailable');
        }
      } catch (error) {
        if (state.canceledByLifecycle) {
          entries.delete(job.key);
        } else {
          entry.error = error;
          entry.failedAt = Date.now();
          if (!episode) {
            consecutiveOutages++;
            if (consecutiveOutages >= 3) {
              outageUntil = Date.now() + 60000;
              lastOutageError = error;
            }
          }
          console.warn('[catalog-metadata]', release.id, errorMessage(error));
          if (job.priority && backgroundActive && (entry.retryCount ?? 0) < 1) {
            entry.retryCount = (entry.retryCount ?? 0) + 1;
            const retryListeners = new Set(entry.listeners);
            entry.retryTimer = setTimeout(() => {
              entry.retryTimer = undefined;
              if (!backgroundActive) {
                entries.delete(job.key);
                return;
              }
              entry.error = undefined;
              entry.loading = true;
              for (const fn of retryListeners) entry.listeners.add(fn);
              queue.unshift({ key: job.key, release: job.release, entry, episode, priority: true });
              drain();
            }, 1000);
          }
        }
      } finally {
        inFlight.delete(job);
        entry.loading = false;
        active--;
        if (!state.canceledByLifecycle) {
          for (const listener of entry.listeners) listener();
        }
        entry.listeners.clear();
        drain();
      }
    })();
  }
}

function validMetadataSources(entry?: Entry): Array<{ href: string; label: string }> {
  if (!entry || entry.loading || entry.error || !entry.available) return [];
  const meta = entry.metadata;
  const candidates = meta?.sources?.length ? meta.sources : [{ url: meta?.sourceUrl, name: meta?.sourceName }];
  const out: Array<{ href: string; label: string }> = [];
  for (const source of candidates) {
    if (!source?.url) continue;
    let url: URL;
    try { url = new URL(source.url); } catch { continue; }
    if (url.protocol !== 'https:' || url.username || url.password ||
      !['www.wikidata.org', 'zh.wikipedia.org', 'www.themoviedb.org', 'bgm.tv', 'movie.douban.com'].includes(url.hostname)) continue;
    out.push({ href: url.href, label: t(source.name || url.hostname) });
  }
  return out;
}

export function metadataNotice(release: MetadataRelease | undefined | null, _retry?: () => void): ReactNode {
  if (language() !== 'zh-CN' || !release) return null;
  const entry = entries.get(keyFor(release));
  const mainSources = validMetadataSources(entry);
  const episodeSources = release.kind === 'series' && entry?.episodeDetails
    ? validMetadataSources(entries.get(keyFor(release, true)))
    : [];
  if (!mainSources.length && !episodeSources.length) return null;
  return <div className="movie-metadata">
    {mainSources.length > 0 && <p className="movie-source">
      {`${t('Metadata source')} · `}
      {mainSources.map((source, index) => <span key={`${source.href}:${index}`}>
        <a href={source.href} target="_blank" rel="noopener noreferrer">{source.label}</a>{' '}
      </span>)}
    </p>}
    {episodeSources.length > 0 && <p className="movie-source">
      {`${t('Episode metadata source')} · `}
      {episodeSources.map((source, index) => <span key={`${source.href}:${index}`}>
        <a href={source.href} target="_blank" rel="noopener noreferrer">{source.label}</a>{' '}
      </span>)}
    </p>}
  </div>;
}
