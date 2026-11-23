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
  const result = { ...release, originalName: release.name,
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
    if (!release?.id || release.kind !== 'movie' && release.kind !== 'series') continue;
    const key = keyFor(release, episode);
    let entry = entries.get(key);
    if (retry && entry?.error) {
      entries.delete(key);
      entry = undefined;
    }
    if (entry) {
      if (entry.loading) entry.listeners.add(onUpdate);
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
      entries.set(key, { loading: false, listeners: new Set(), error: lastOutageError });
      continue;
    }
    entry = { loading: true, listeners: new Set([onUpdate]) };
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
        entry.metadata = data.metadata;
        entry.available = data.available;
        entry.stale = data.stale === true;
        entry.warning = typeof data.warning === 'string' ? data.warning : '';
        entry.episodeDetails = data.episodeDetails === true;
      } catch (error) {
        if (state.canceledByLifecycle) {
          entries.delete(job.key);
        } else {
          entry.error = error;
          consecutiveOutages++;
          if (consecutiveOutages >= 3) {
            outageUntil = Date.now() + 60000;
            lastOutageError = error;
          }
          console.warn('Chinese catalog metadata:', errorMessage(error));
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

export function metadataNotice(release: MetadataRelease | undefined | null, retry: () => void): ReactNode {
  if (language() !== 'zh-CN' || !release) return null;
  const entry = entries.get(keyFor(release));
  return <div className="movie-metadata">
    <EntryNotice entry={entry} retry={retry} episode={false} />
    {release.kind === 'series' && entry?.episodeDetails &&
      <EntryNotice entry={entries.get(keyFor(release, true))} retry={retry} episode />}
  </div>;
}

function EntryNotice({ entry, retry, episode }: { entry?: Entry; retry: () => void; episode: boolean }): ReactNode {
  if (!entry || entry.loading) return <p className="movie-source" role="status">
    {episode ? t('Loading Chinese episode details…') : t('Loading Chinese metadata…')}
  </p>;
  if (entry.error) return <p className="movie-source">
    {episode ? t('Chinese episode details could not be loaded.') : t('Chinese metadata could not be loaded.')}
    {' '}<button type="button" className="text-button" data-metadata-retry="" onClick={retry}>{t('Retry Chinese metadata')}</button>
  </p>;
  if (!entry.available) return <p className="movie-source">
    {episode ? t('Chinese episode details unavailable; original episode information is retained.') :
      t('Chinese metadata unavailable; original information is shown.')}
  </p>;
  const source = entry.metadata;
  const sources = source?.sources?.length ? source.sources : [{ url: source?.sourceUrl, name: source?.sourceName }];
  return <p className="movie-source">
    {entry.stale ? `${t('Showing cached Chinese metadata while the source is unavailable.')} ` : ''}
    {entry.warning ? `${t(entry.warning)} ` : ''}
    {`${episode ? t('Episode metadata source') : t('Metadata source')} · `}
    {sources.map((source, index) => <SourceLink key={`${source.url}:${index}`} source={source} />)}
  </p>;
}

function SourceLink({ source }: { source: MetadataSource }): ReactNode {
  if (!source.url) return null;
  let url: URL;
  try { url = new URL(source.url); } catch { return null; }
  if (url.protocol !== 'https:' || url.username || url.password ||
    !['www.wikidata.org', 'zh.wikipedia.org', 'www.themoviedb.org', 'bgm.tv'].includes(url.hostname)) return null;
  return <><a href={url.href} target="_blank" rel="noopener noreferrer">{t(source.name || url.hostname)}</a>{' '}</>;
}
