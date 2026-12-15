import { cloneElement, isValidElement, type ButtonHTMLAttributes, type ReactNode } from 'react';
import { t, language } from './i18n.js';
import { actionIcon } from './icons.js';
import { bytes, errorMessage, isDirectHTTPSourceUrl, isRecentFilmRelease, parseVerifiedReleaseDate, request } from './utils.js';
import type { SavedFilterView } from './SavedViewsBar.js';
import { renderInto, requiredElement } from './render.js';
import type { AcquisitionTitleStatus, ActionData, Release, ReleaseKind, Torrent, WatchlistItem } from './types.js';
import { sourceTransferHashes, forgetRemovedSources } from './search.js';
import { attachSearchHistory } from './search-history.js';
import { localizedRelease, loadChineseMetadata, loadChineseEpisode, metadataNotice } from './catalog-language.js';
import { CatalogRefresh } from './catalog-refresh';

const REFRESH_INTERVAL = 5 * 60 * 1000;
const SEEN_KEY = 'cloud-torrent.movies.seen';
const RELEASE_BATCH_SIZE = 24;
interface Filters { query: string; region?: string; genre: string; source: string; releasePeriod?: string; period: string; runtime: string; sort: string }
interface CatalogRelease extends Release { variants?: number }
interface Season extends CatalogRelease { episodes: CatalogRelease[] }
interface DownloadOption {
  name: string;
  magnet?: string;
  ed2k?: string;
  torrent?: string;
  provider?: string;
  quality?: string;
  type?: string;
  codec?: string;
  hdr?: string;
  audio?: string;
  subtitles?: string;
  cam?: boolean;
  size?: number;
  seeders?: number;
  leechers?: number;
}
interface DownloadState { loading: boolean; items: DownloadOption[]; error: string }
export type MovieButton = (label: ReactNode, action: string, data?: ActionData, className?: string,
  props?: ButtonHTMLAttributes<HTMLButtonElement>) => ReactNode;
const filterDefaults = (): Filters => ({ query: '', region: '', genre: '', source: '', releasePeriod: '', period: '', runtime: '', sort: 'newest' });
const filterKeys: (keyof Filters)[] = ['query', 'genre', 'source', 'period', 'runtime', 'sort'];
const releaseKinds: ReleaseKind[] = ['movie', 'series'];
const releaseKey = (movie: Release) => `${movie.kind}:${movie.id}`;
const seasonNumber = (movie: Release) => movie.season ?? 0;
const episodeNumber = (movie: Release) => movie.episode ?? 0;
export const episodeLabel = (movie: Release) => seasonNumber(movie) === 0 && episodeNumber(movie) === 0 ?
  t('Special') : `S${String(seasonNumber(movie)).padStart(2, '0')}E${String(episodeNumber(movie)).padStart(2, '0')}`;
const seasonKey = (movie: Release) => `${movie.id.split(':')[0]}:${seasonNumber(movie)}`;
export const seasonLabel = (movie: Release) => seasonNumber(movie) === 0 ? t('Specials') : t`Season ${seasonNumber(movie)}`;

export function groupSeasons(episodes: CatalogRelease[]): Season[] {
  const seasons = new Map<string, Season>();
  for (const episode of episodes) {
    const key = seasonKey(episode);
    let season = seasons.get(key);
    if (!season) {
      season = { ...episode, id: key, episodes: [] };
      seasons.set(key, season);
    }
    if (!season.episodes.some(item => item.id === episode.id)) season.episodes.push(episode);
    if (Date.parse(episode.published) > Date.parse(season.published)) season.published = episode.published;
  }
  for (const season of seasons.values()) {
    season.episodes.sort((a, b) => episodeNumber(a) - episodeNumber(b));
    season.poster = season.episodes.at(-1)?.poster || season.poster;
  }
  return [...seasons.values()];
}

export function releaseRegion(movie: Pick<Release, 'region' | 'name'>): string {
  if (movie.region) return movie.region;
  return /[\u3400-\u9fff]/.test(movie.name || '') ? 'zh' : 'west';
}

export function filterReleases<T extends Release>(movies: T[], filters: Filters, now = Date.now()): T[] {
  const query = filters.query.trim().toLocaleLowerCase();
  const region = filters.region || '';
  const result = movies.filter(movie => {
    const searchable = [movie.name, movie.originalName, movie.episodeName, ...(movie.originalCredits || []),
      ...(movie.director || []), ...(movie.stars || [])].join(' ').toLocaleLowerCase();
    if (query && !searchable.includes(query)) return false;
    if (region && releaseRegion(movie) !== region) return false;
    if (filters.genre && !movie.genres?.includes(filters.genre)) return false;
    if (filters.source && !movie.sources?.includes(filters.source)) return false;
    if (filters.releasePeriod && !isRecentFilmRelease(movie.released, Number(filters.releasePeriod), now)) return false;
    if (filters.period && !(Date.parse(movie.published) >= now - Number(filters.period) * 86400000)) return false;
    const runtime = movie.runtime || 0;
    if (filters.runtime === 'short' && !(runtime > 0 && runtime < 90)) return false;
    if (filters.runtime === 'standard' && !(runtime >= 90 && runtime <= 150)) return false;
    if (filters.runtime === 'long' && !(runtime > 150)) return false;
    return true;
  });
  return result.sort((a, b) => {
    if (filters.sort === 'title') return a.name.localeCompare(b.name, undefined, { numeric: true }) || releaseKey(a).localeCompare(releaseKey(b));
    if (filters.sort === 'rating') return (b.rating || 0) - (a.rating || 0) || (Date.parse(b.published || '') || 0) - (Date.parse(a.published || '') || 0) || releaseKey(a).localeCompare(releaseKey(b));
    if (filters.sort === 'released') {
      const pa = parseVerifiedReleaseDate(a.released, now);
      const pb = parseVerifiedReleaseDate(b.released, now);
      const ma = pa.verified ? pa.dateMs : 0;
      const mb = pb.verified ? pb.dateMs : 0;
      return mb - ma || (Date.parse(b.published || '') || 0) - (Date.parse(a.published || '') || 0) || releaseKey(a).localeCompare(releaseKey(b));
    }
    return (Date.parse(b.published || '') || 0) - (Date.parse(a.published || '') || 0) || releaseKey(a).localeCompare(releaseKey(b));
  });
}

function movieDate(value: string): string {
  const timestamp = Date.parse(value);
  if (!Number.isFinite(timestamp)) return '';
  const days = Math.max(0, Math.floor((Date.now() - timestamp) / 86400000));
  if (days === 0) return t('Today');
  if (days === 1) return t('Yesterday');
  if (days < 7) return t`${days} days ago`;
  return new Date(timestamp).toLocaleDateString(language());
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function validTitleStatus(value: unknown): value is AcquisitionTitleStatus {
  return isRecord(value) && typeof value.catalogId === 'string' && !!value.catalogId &&
    (value.kind === 'movie' || value.kind === 'series') &&
    (value.state === 'library' && typeof value.itemId === 'string' && !!value.itemId ||
      value.state === 'downloading' && typeof value.infoHash === 'string' && /^(?:[a-f0-9]{40}|[a-f0-9]{64}|ed2k-[a-f0-9]{32}|http-[a-f0-9]{40})$/.test(value.infoHash) ||
      value.state === 'deleting' || value.state === 'other-directory') &&
    (value.itemId === undefined || typeof value.itemId === 'string') &&
    (value.infoHash === undefined || typeof value.infoHash === 'string') &&
    (value.storageState == null || value.storageState === 'staged' || value.storageState === 'stored');
}

type StatusTone = 'new' | 'ready' | 'active' | 'watched' | 'warning' | 'danger' | 'neutral';

function titleStatusTone(status: AcquisitionTitleStatus): StatusTone {
  if (status.state === 'library') return status.storageState === 'staged' ? 'warning' : 'ready';
  if (status.state === 'downloading') return 'active';
  return 'neutral';
}

function titleStatusLabel(status: AcquisitionTitleStatus): string {
  return status.state === 'library' ? status.storageState === 'staged' ? t('Staged') : t('In library') : status.state === 'deleting' ? t('Deleting') :
    status.state === 'other-directory' ? t('Unmounted') : t('Downloading');
}

function statusPriority(status: AcquisitionTitleStatus): number {
  if (status.state === 'deleting') return 4;
  if (status.state === 'library') return status.storageState === 'staged' ? 2.5 : 3;
  if (status.state === 'downloading') return 2;
  return 1;
}

export function seasonTitleStatus(
  season: Pick<Season, 'episodes'>,
  titles: ReadonlyMap<string, AcquisitionTitleStatus>,
): { status: AcquisitionTitleStatus; label: string } | undefined {
  let best: AcquisitionTitleStatus | undefined;
  let libraryCount = 0;
  for (const episode of season.episodes) {
    const epStatus = titles.get(releaseKey(episode));
    if (!epStatus) continue;
    if (epStatus.state === 'library') libraryCount++;
    if (!best || statusPriority(epStatus) > statusPriority(best)) best = epStatus;
  }
  if (!best) return undefined;
  const baseLabel = titleStatusLabel(best);
  if (best.state === 'library' && season.episodes.length > 1 && libraryCount > 0 && libraryCount < season.episodes.length) {
    return { status: best, label: `${baseLabel} ${libraryCount}/${season.episodes.length}` };
  }
  return { status: best, label: baseLabel };
}

function validMovie(movie: unknown): movie is Omit<CatalogRelease, 'kind'> {
  return isRecord(movie) && typeof movie.id === 'string' && typeof movie.name === 'string' &&
    Number.isInteger(movie.year) && typeof movie.published === 'string' &&
    typeof movie.searchQuery === 'string' && movie.searchQuery.length >= 2 &&
    ['genres', 'sources', 'director', 'stars'].every(key => movie[key] == null ||
      Array.isArray(movie[key]) && movie[key].every((value: unknown) => typeof value === 'string')) &&
    ['rating', 'runtime', 'season', 'episode', 'variants'].every(key => movie[key] == null || typeof movie[key] === 'number') &&
    ['released', 'episodeName', 'summary', 'poster', 'sourceUrl', 'region', 'originalName'].every(key => movie[key] == null || typeof movie[key] === 'string');
}

function validDownload(option: unknown): option is DownloadOption {
  return isRecord(option) && typeof option.name === 'string' &&
    ['magnet', 'ed2k', 'torrent', 'provider', 'quality', 'type', 'codec', 'hdr', 'audio', 'subtitles'].every(key => option[key] == null || typeof option[key] === 'string') &&
    ['size', 'seeders', 'leechers'].every(key => option[key] == null || typeof option[key] === 'number') &&
    (option.cam == null || typeof option.cam === 'boolean') &&
    (typeof option.magnet === 'string' && /^magnet:\?/i.test(option.magnet) ||
      typeof option.ed2k === 'string' && /^ed2k:\/\//i.test(option.ed2k) ||
      typeof option.torrent === 'string' && /^https?:\/\//i.test(option.torrent));
}

export function releaseBadges(option: DownloadOption): { label: string; tone: 'cam' | 'sub' | 'hdr' | 'tech' }[] {
  const badges: { label: string; tone: 'cam' | 'sub' | 'hdr' | 'tech' }[] = [];
  if (option.cam) badges.push({ label: t('CAM / Telesync'), tone: 'cam' });
  if (option.subtitles) badges.push({ label: option.subtitles, tone: 'sub' });
  if (option.hdr) badges.push({ label: option.hdr, tone: 'hdr' });
  if (option.type && !option.cam && !['TORRENT', 'MAGNET'].includes(option.type.toUpperCase())) {
    badges.push({ label: option.type, tone: option.type.toUpperCase() === 'REMUX' ? 'hdr' : 'tech' });
  }
  if (option.codec) badges.push({ label: option.codec, tone: 'tech' });
  if (option.audio) badges.push({ label: option.audio, tone: 'tech' });
  return badges;
}

function isSeason(movie: CatalogRelease | Season): movie is Season {
  return 'episodes' in movie && Array.isArray(movie.episodes);
}

export class MovieView {
  button: MovieButton;
  kind: ReleaseKind = 'movie';
  feeds: Record<ReleaseKind, CatalogRelease[]> = { movie: [], series: [] };
  filters: Record<ReleaseKind, Filters> = { movie: filterDefaults(), series: filterDefaults() };
  seenSince: Record<ReleaseKind, number> = { movie: 0, series: 0 };
  loadedKinds = new Set<ReleaseKind>();
  visible = { movie: RELEASE_BATCH_SIZE, series: RELEASE_BATCH_SIZE };
  season: Season | null = null;
  selected: CatalogRelease | null = null;
  anchor?: HTMLElement;
  tasks = new Map<ReleaseKind, Promise<void>>();
  updated = new Map<ReleaseKind, string>();
  errors = new Map<ReleaseKind, string>();
  downloads = new Map<string, DownloadState>();
  addedSources = new Map<string, string[]>();
  pendingSources = new Set<string>();
  messages = new Map<string, { text: string; error: boolean }>();
  titles = new Map<string, AcquisitionTitleStatus>();
  titlesLoaded = false;
  titlesError = '';
  titlesTask?: Promise<void>;
  watchlist = new Map<string, WatchlistItem>();
  watchlistLoaded = false;
  watchlistLoading = false;
  watchlistError = '';
  hideOwned = false;
  watchlistActive = false;
  watchlistPending = new Set<string>();
  watchlistDraftQuality = new Map<string, string>();
  watchlistDraftZhSub = new Map<string, boolean>();
  anotherVersions = new Set<string>();
  failedPosters = new Set<string>();
  loadedPosters = new Set<string>();
  private postersVisible = false;
  private pausedPendingPosters = false;
  storageWarning = '';
  status = requiredElement('movies-status');
  wall = requiredElement('movie-wall');
  empty = requiredElement('movies-empty');
  more = requiredElement<HTMLButtonElement>('movies-show-more');
  dialog = requiredElement<HTMLDialogElement>('movie-dialog');
  detailBody = requiredElement('movie-detail-body');
  observer?: IntersectionObserver;
  frame: number | null = null;
  metadataUpdated = (): void => { this.render(); this.renderDetails(); };
  catalogRefresh = new CatalogRefresh(
    () => !document.hidden && !requiredElement('movies-view').hidden,
    () => this.render(),
    () => { void this.collectionFinished(); },
  );

  constructor(button: MovieButton) {
    this.button = (label, action, data, className, props = {}) => {
      const node = button(label, action, data, className);
      if (!isValidElement<ButtonHTMLAttributes<HTMLButtonElement>>(node)) {
        throw new Error('Movie button factory must return a React element.');
      }
      return cloneElement(node, { ...props, disabled: node.props.disabled || props.disabled });
    };
    requiredElement('movies-refresh').addEventListener('click', () => { void this.refreshCatalog(); });
    requiredElement('movies-retry').addEventListener('click', () => {
      if (this.watchlistActive) void this.loadWatchlist();
      else void this.load(true);
    });
    requiredElement('movies-posters-retry').addEventListener('click', () => {
      this.failedPosters.clear();
      this.render();
      this.renderDetails();
    });
    requiredElement('movies-more-filters').addEventListener('click', () => {
      const options = requiredElement('movies-filter-options');
      options.hidden = !options.hidden;
      requiredElement('movies-more-filters').setAttribute('aria-expanded', String(!options.hidden));
    });
    for (const kind of releaseKinds) {
      requiredElement(`movies-kind-${kind}`).addEventListener('click', () => this.setKind(kind));
    }
    requiredElement('movies-kind-watchlist').addEventListener('click', () => this.setWatchlistMode());
    requiredElement('movies-region-pills').addEventListener('click', event => {
      const button = (event.target as Element | null)?.closest<HTMLButtonElement>('button[data-region]');
      if (!button) return;
      const nextRegion = button.dataset.region || '';
      if ((this.filters[this.kind].region || '') === nextRegion) return;
      this.filters[this.kind].region = nextRegion;
      this.visible[this.kind] = RELEASE_BATCH_SIZE;
      this.syncRegionPills();
      this.render();
    });
    for (const key of filterKeys) {
      const control = requiredElement<HTMLInputElement | HTMLSelectElement>(`movies-filter-${key}`);
      control.addEventListener(key === 'query' ? 'input' : 'change', () => {
        this.filters[this.kind][key] = control.value;
        this.visible[this.kind] = RELEASE_BATCH_SIZE;
        this.render();
      });
    }
    attachSearchHistory(requiredElement<HTMLInputElement>('movies-filter-query'), {
      storageKey: 'cloud-torrent:movies-search-history:v1',
      recordOnCommit: true,
    });
    const releasePeriodControl = document.getElementById('movies-filter-release-period') as HTMLSelectElement | null;
    releasePeriodControl?.addEventListener('change', () => {
      this.filters[this.kind].releasePeriod = releasePeriodControl.value;
      this.visible[this.kind] = RELEASE_BATCH_SIZE;
      this.render();
    });
    const resetFilters = (): void => {
      this.filters[this.kind] = filterDefaults();
      this.hideOwned = false;
      requiredElement<HTMLInputElement>('movies-hide-owned').checked = false;
      this.visible[this.kind] = RELEASE_BATCH_SIZE;
      this.syncFilters();
      this.render();
      requiredElement('movies-filter-query').focus();
    };
    requiredElement('movies-filter-reset').addEventListener('click', resetFilters);
    requiredElement('movies-empty-reset').addEventListener('click', resetFilters);
    document.getElementById('movies-active-chips')?.addEventListener('click', event => {
      const chip = (event.target as Element | null)?.closest<HTMLElement>('[data-clear-movie-facet]');
      const facet = chip?.dataset.clearMovieFacet;
      if (!facet) return;
      if (facet === 'all') { resetFilters(); return; }
      if (facet === 'hideOwned') {
        this.hideOwned = false;
        requiredElement<HTMLInputElement>('movies-hide-owned').checked = false;
      } else if (facet === 'region') {
        this.filters[this.kind].region = '';
      } else if (facet === 'releasePeriod') {
        this.filters[this.kind].releasePeriod = '';
      } else if (facet in this.filters[this.kind]) {
        const k = facet as keyof Filters;
        this.filters[this.kind][k] = filterDefaults()[k] ?? '';
      }
      this.visible[this.kind] = RELEASE_BATCH_SIZE;
      this.syncFilters();
      this.render();
    });
    requiredElement<HTMLInputElement>('movies-hide-owned').addEventListener('change', () => {
      this.hideOwned = requiredElement<HTMLInputElement>('movies-hide-owned').checked;
      this.visible[this.kind] = RELEASE_BATCH_SIZE;
      this.render();
    });
    this.more.addEventListener('click', () => this.showMore(true));
    if ('IntersectionObserver' in window) {
      this.observer = new IntersectionObserver(entries => {
        if (entries.some(entry => entry.isIntersecting) &&
          !requiredElement('movies-view').hidden && !this.dialog.open) this.showMore();
      }, { rootMargin: '400px 0px' });
      this.observer.observe(this.more);
    }
    requiredElement('movie-detail-close').addEventListener('click', () => this.closeDetails());
    this.dialog.addEventListener('cancel', event => { event.preventDefault(); this.closeDetails(); });
    this.dialog.addEventListener('keydown', event => {
      if (event.key !== 'Tab') return;
      const controls = [...this.dialog.querySelectorAll<HTMLElement>(
        'button:not(:disabled):not([tabindex="-1"]), a[href]:not([tabindex="-1"]), input:not(:disabled):not([type="hidden"]):not([tabindex="-1"]), select:not(:disabled):not([tabindex="-1"])',
      )].filter(control => control.getClientRects().length);
      const destination = event.shiftKey ? controls.at(-1) : controls[0];
      const boundary = event.shiftKey ? controls[0] : controls.at(-1);
      if (document.activeElement === boundary || !this.dialog.contains(document.activeElement)) {
        event.preventDefault();
        destination?.focus();
      }
    });
    this.dialog.addEventListener('click', event => {
      const bounds = this.dialog.getBoundingClientRect();
      if (event.target === this.dialog && (event.clientX < bounds.left || event.clientX > bounds.right ||
        event.clientY < bounds.top || event.clientY > bounds.bottom)) this.closeDetails();
    });
    window.setInterval(() => {
      if (!document.hidden && !requiredElement('movies-view').hidden) void this.load(true, true);
    }, REFRESH_INTERVAL);
    window.setInterval(() => {
      if (!document.hidden && !requiredElement('movies-view').hidden) void this.refreshTitles();
    }, 5000);
    this.syncFilters();
    this.render();
  }

  setKind(kind: ReleaseKind): void {
    if (!this.watchlistActive && kind === this.kind) return;
    this.closeDetails(false);
    this.season = null;
    this.watchlistActive = false;
    this.kind = kind;
    if (this.loadedKinds.has(kind)) this.markKindSeen(kind);
    this.syncFilters();
    this.render();
    void this.load();
  }

  setWatchlistMode(): void {
    if (this.watchlistActive) return;
    this.closeDetails(false);
    this.season = null;
    this.watchlistActive = true;
    this.render();
    void this.loadWatchlist();
    for (const kind of releaseKinds) {
      if (!this.loadedKinds.has(kind)) void this.load(false, true, kind);
    }
  }

  setVisible(visible: boolean): void {
    if (visible === this.postersVisible) return;
    this.postersVisible = visible;
    this.render();
    this.renderDetails();
  }

  getFilterSnapshot(): { filters: Record<string, unknown>; sort: string } {
    const f = this.filters[this.kind];
    return {
      filters: {
        kind: this.kind,
        query: f.query,
        region: f.region || '',
        genre: f.genre,
        source: f.source,
        releasePeriod: f.releasePeriod || '',
        period: f.period,
        runtime: f.runtime,
        hideOwned: this.hideOwned,
      },
      sort: f.sort,
    };
  }

  applySavedView(view: SavedFilterView): void {
    const f = view.filters || {};
    const targetKind: ReleaseKind = f.kind === 'series' ? 'series' : 'movie';
    if (targetKind !== this.kind || this.watchlistActive) {
      this.setKind(targetKind);
    }
    this.filters[this.kind] = {
      query: typeof f.query === 'string' ? f.query : '',
      region: typeof f.region === 'string' ? f.region : '',
      genre: typeof f.genre === 'string' ? f.genre : '',
      source: typeof f.source === 'string' ? f.source : '',
      releasePeriod: typeof f.releasePeriod === 'string' ? f.releasePeriod : '',
      period: typeof f.period === 'string' ? f.period : '',
      runtime: typeof f.runtime === 'string' ? f.runtime : '',
      sort: typeof view.sort === 'string' && view.sort ? view.sort : 'newest',
    };
    this.hideOwned = Boolean(f.hideOwned);
    requiredElement<HTMLInputElement>('movies-hide-owned').checked = this.hideOwned;
    this.visible[this.kind] = RELEASE_BATCH_SIZE;
    this.syncFilters();
    this.render();
  }

  syncFilters(): void {
    for (const key of filterKeys) {
      const value = this.filters[this.kind][key];
      const control = requiredElement<HTMLInputElement | HTMLSelectElement>(`movies-filter-${key}`);
      if (key === 'genre' || key === 'source') {
        const values = new Set(this.feeds[this.kind].flatMap(movie => movie[key === 'genre' ? 'genres' : 'sources'] || []));
        if (value) values.add(value);
        renderInto(control, <>
          <option value="">{key === 'genre' ? t('All genres') : t('All sources')}</option>
          {[...values].sort().map(name => <option key={name} value={name}>{key === 'genre' ? t(name) : name}</option>)}
        </>);
      }
      control.value = value || '';
      control.dispatchEvent(new Event('custom-select-sync'));
    }
    this.syncRegionPills();
  }

  private syncRegionPills(): void {
    const selected = this.filters[this.kind].region || '';
    const container = requiredElement('movies-region-pills');
    for (const button of container.querySelectorAll<HTMLButtonElement>('button[data-region]')) {
      const active = (button.dataset.region || '') === selected;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
    }
  }

  private markKindSeen(kind: ReleaseKind): void {
    const releases = this.feeds[kind];
    if (!releases.length) return;
    try {
      if (!this.seenSince[kind]) this.seenSince[kind] = Number(localStorage.getItem(`${SEEN_KEY}.${kind}`)) || Date.now() - 86400000;
      const newest = releases.reduce((value, movie) => Math.max(value, Date.parse(movie.published) || 0), 0);
      if (newest) localStorage.setItem(`${SEEN_KEY}.${kind}`, String(newest));
    } catch {
      this.storageWarning = t('New-release markers cannot be saved because browser storage is unavailable.');
    }
  }

  load(refresh = false, background = false, targetKind: ReleaseKind = this.kind): Promise<void> {
    void this.refreshTitles();
    void this.catalogRefresh.check();
    const kind = targetKind, existing = this.tasks.get(kind);
    if (existing) return existing;
    if (this.loadedKinds.has(kind) && !refresh) return Promise.resolve();
    const silentBackground = background && this.feeds[kind].length > 0;
    const hadError = this.errors.has(kind);
    if (!background) this.errors.delete(kind);
    let shouldRender = !silentBackground || hadError;
    const task = (async () => {
      try {
        const response = await request(kind === 'movie' ? '/api/movies' : '/api/series', {
          cache: 'no-store', signal: AbortSignal.timeout(20000),
        });
        const data: unknown = await response.json();
        const releases: unknown = isRecord(data) ? kind === 'movie' ? data.movies : data.series : undefined;
        if (!isRecord(data) || !Array.isArray(releases) || !releases.every(validMovie) ||
          typeof data.updatedAt !== 'string' || !Number.isFinite(Date.parse(data.updatedAt))) {
          throw new Error(t('Invalid release feed response.'));
        }
        const hadUpdated = this.updated.has(kind);
        const changed = hadUpdated && this.updated.get(kind) !== data.updatedAt;
        if (!hadUpdated || changed || hadError || releases.length !== this.feeds[kind].length) shouldRender = true;
        this.feeds[kind] = releases.map(movie => ({ ...movie, kind }));
        this.loadedKinds.add(kind);
        this.errors.delete(kind);
        this.updated.set(kind, data.updatedAt);
        if (changed) {
          for (const key of this.downloads.keys()) if (key.startsWith(`${kind}:`)) this.downloads.delete(key);
          if (kind === 'series' && this.season) {
            this.season = groupSeasons(this.feeds.series).find(season => season.id === this.season?.id) || this.season;
          }
          if (this.selected?.kind === kind) {
            this.selected = this.feeds[kind].find(movie => movie.id === this.selected?.id) || this.selected;
            void this.loadDownloads(this.selected.id, kind);
          }
        }
        try {
          if (!this.seenSince[kind]) this.seenSince[kind] = Number(localStorage.getItem(`${SEEN_KEY}.${kind}`)) || Date.now() - 86400000;
        } catch {
          this.storageWarning = t('New-release markers cannot be saved because browser storage is unavailable.');
        }
        if (kind === this.kind && !this.watchlistActive) this.markKindSeen(kind);
        if (kind === this.kind && shouldRender) this.syncFilters();
      } catch (error) {
        if (background && this.feeds[kind].length > 0) {
          console.warn('[movies] background feed refresh failed:', errorMessage(error));
        } else {
          this.errors.set(kind, t`Release feed unavailable: ${errorMessage(error)}`);
          shouldRender = true;
        }
      } finally {
        this.tasks.delete(kind);
        if (shouldRender) this.render();
      }
    })();
    this.tasks.set(kind, task);
    if (!silentBackground) this.render();
    return task;
  }

  refreshTitles(): Promise<void> {
    if (this.titlesTask) return this.titlesTask;
    this.titlesTask = (async () => {
      try {
        const response = await request('/api/acquisitions', { cache: 'no-store', signal: AbortSignal.timeout(12000) });
        const data: unknown = await response.json();
        if (!isRecord(data) || !Array.isArray(data.titles) || !data.titles.every(validTitleStatus)) {
          throw new Error(t('Invalid title availability response.'));
        }
        const next = new Map(data.titles.map(status => [`${status.kind}:${status.catalogId}`, status]));
        for (const key of this.titles.keys()) if (!next.has(key)) {
          for (const option of this.downloads.get(key)?.items || []) this.addedSources.delete(option.magnet || option.ed2k || option.torrent || '');
          this.messages.delete(key);
          this.anotherVersions.delete(key);
        }
        const changed = !this.titlesLoaded || !!this.titlesError || JSON.stringify([...next]) !== JSON.stringify([...this.titles]);
        this.titles = next;
        this.titlesLoaded = true;
        this.titlesError = '';
        if (changed) { this.render(); this.renderDetails(); }
      } catch (error) {
        if (this.titlesLoaded) {
          console.warn('[movies] background title availability poll failed:', errorMessage(error));
        } else {
          this.titlesError = t`Title availability unavailable: ${errorMessage(error)}`;
          this.render();
          this.renderDetails();
        }
      } finally {
        this.titlesTask = undefined;
      }
    })();
    return this.titlesTask;
  }

  allowAnotherVersion(id: string, kind: ReleaseKind): void {
    this.anotherVersions.add(`${kind}:${id}`);
    this.renderDetails();
    void this.loadDownloads(id, kind);
  }

  async refreshCatalog(): Promise<void> {
    await this.catalogRefresh.start();
    if (this.watchlistActive) {
      await Promise.all([
        this.loadWatchlist(),
        ...releaseKinds.map(kind => this.load(true, true, kind)),
      ]);
      return;
    }
    await this.load(true);
  }

  async collectionFinished(): Promise<void> {
    await Promise.all(this.tasks.values());
    this.loadedKinds.clear();
    if (!document.hidden && !requiredElement('movies-view').hidden) {
      if (this.watchlistActive) {
        await Promise.all([
          this.loadWatchlist(),
          ...releaseKinds.map(kind => this.load(true, true, kind)),
        ]);
      } else {
        await this.load(true, true);
      }
    }
  }

  showMore(focus = false): void {
    if (this.more.hidden) return;
    const previous = this.wall.children.length;
    this.visible[this.kind] += RELEASE_BATCH_SIZE;
    this.render();
    if (focus) this.wall.children[previous]?.querySelector('button')?.focus({ preventScroll: true });
  }

  openSeason(id: string, anchor?: HTMLElement): void {
    const season = groupSeasons(this.feeds.series).find(item => item.id === id);
    const episode = season?.episodes.at(-1);
    if (!season || !episode) return;
    this.season = season;
    this.openDetails(episode.id, 'series', anchor);
    this.detailBody.querySelector('.movie-episode-picker [aria-pressed="true"]')?.scrollIntoView({ block: 'nearest' });
  }

  selectEpisode(id: string): void {
    const episode = this.season?.episodes.find(item => item.id === id);
    if (!episode) return;
    this.selected = episode;
    this.renderDetails();
    void this.loadDownloads(id, 'series');
  }

  private hasUnloadedWallPosters(): boolean {
    let pending = false;
    const viewportLimit = (typeof innerHeight === 'number' ? innerHeight : 900) + 1500;
    for (const img of this.wall.querySelectorAll<HTMLImageElement>('img[data-poster]')) {
      const poster = img.dataset.poster || '';
      if (!poster || this.failedPosters.has(poster)) continue;
      if (img.complete && img.naturalWidth > 0) {
        this.loadedPosters.add(poster);
        continue;
      }
      const rect = img.getBoundingClientRect();
      if (!this.loadedPosters.has(poster) && rect.bottom >= -200 && rect.top <= viewportLimit) pending = true;
    }
    return pending;
  }

  openDetails(id: string, kind: ReleaseKind, anchor?: HTMLElement): void {
    const movie = this.feeds[kind]?.find(item => item.id === id);
    if (!movie) return;
    this.selected = movie;
    loadChineseMetadata([movie], this.metadataUpdated, false, true);
    this.anchor = anchor;
    const hasPendingPosters = this.hasUnloadedWallPosters();
    this.pausedPendingPosters = hasPendingPosters;
    document.documentElement.style.setProperty('--movie-scrollbar-width', `${innerWidth - document.documentElement.clientWidth}px`);
    document.documentElement.classList.add('movie-dialog-open');
    this.dialog.showModal();
    if (hasPendingPosters) this.render();
    else if (this.failedPosters.size > 0) requiredElement('movies-posters-feedback').hidden = true;
    this.renderDetails();
    this.dialog.scrollTop = 0;
    requiredElement('movie-detail-close').focus({ preventScroll: true });
    void this.loadDownloads(id, kind);
    if (!this.watchlistLoaded) void this.loadWatchlist();
  }

  private watchlistIdFor(movie: Release): string {
    const base = movie.kind === 'series' ? movie.id.split(':')[0] : movie.id;
    return `${movie.kind}:${base}`;
  }

  async loadWatchlist(): Promise<void> {
    if (this.watchlistLoading) return;
    this.watchlistLoading = true;
    this.watchlistError = '';
    if (this.watchlistActive) this.render();
    try {
      const response = await request('/api/watchlist', { cache: 'no-store', signal: AbortSignal.timeout(10000) });
      const text = await response.text();
      if (!text.trim().startsWith('{')) return;
      const data: unknown = JSON.parse(text);
      if (!isRecord(data) || !Array.isArray(data.items)) return;
      this.watchlist.clear();
      for (const item of data.items) {
        if (isRecord(item) && typeof item.id === 'string' && typeof item.catalogId === 'string') {
          this.watchlist.set(item.id, item as unknown as WatchlistItem);
        }
      }
      this.watchlistLoaded = true;
    } catch (error) {
      console.warn('[watchlist] load failed:', errorMessage(error));
      if (this.watchlistActive && !this.watchlistLoaded) {
        this.watchlistError = errorMessage(error);
      }
    } finally {
      this.watchlistLoading = false;
      if (this.watchlistActive) this.render();
      if (this.dialog.open) this.renderDetails();
    }
  }

  async toggleWatchlist(movie: Release): Promise<void> {
    const watchId = this.watchlistIdFor(movie);
    if (this.watchlistPending.has(watchId)) return;
    const existing = this.watchlist.get(watchId);
    const catalogId = movie.kind === 'series' ? movie.id.split(':')[0] : movie.id;
    const minQuality = this.watchlistDraftQuality.get(watchId) ?? existing?.minQuality ?? '1080p';
    const preferChineseSub = this.watchlistDraftZhSub.get(watchId) ?? existing?.preferChineseSub ?? (language() === 'zh-CN');
    this.watchlistPending.add(watchId);
    this.renderDetails();
    try {
      if (existing) {
        await request(`/api/watchlist?id=${encodeURIComponent(watchId)}`, { method: 'DELETE', signal: AbortSignal.timeout(10000) });
        this.watchlist.delete(watchId);
        this.messages.set(releaseKey(movie), { text: t('Removed from watchlist.'), error: false });
      } else {
        const response = await request('/api/watchlist', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            catalogId,
            kind: movie.kind,
            name: movie.name,
            year: movie.year,
            poster: movie.poster || '',
            minQuality,
            preferChineseSub,
            excludeCam: true,
            autoDownload: true,
          }),
          signal: AbortSignal.timeout(15000),
        });
        const saved = await response.json() as WatchlistItem;
        if (saved && typeof saved.id === 'string') {
          this.watchlist.set(saved.id, saved);
        }
        this.messages.set(releaseKey(movie), {
          text: movie.kind === 'series' ?
            t('Added to auto-follow. New episodes will download automatically.') :
            t('Added to watchlist. Verified HD releases will download automatically.'),
          error: false,
        });
      }
    } catch (error) {
      this.messages.set(releaseKey(movie), { text: errorMessage(error), error: true });
    } finally {
      this.watchlistPending.delete(watchId);
      this.renderDetails();
    }
  }

  watchlistPanel(movie: Release): ReactNode {
    const watchId = this.watchlistIdFor(movie);
    const existing = this.watchlist.get(watchId);
    const pending = this.watchlistPending.has(watchId);
    const minQuality = this.watchlistDraftQuality.get(watchId) ?? existing?.minQuality ?? '1080p';
    const preferZh = this.watchlistDraftZhSub.get(watchId) ?? existing?.preferChineseSub ?? (language() === 'zh-CN');
    const isSeries = movie.kind === 'series';
    return <div className="movie-watchlist-bar" data-watching={existing ? 'true' : 'false'}>
      <div className="movie-watchlist-copy">
        <div className="movie-watchlist-title">
          <strong>{isSeries ? t('Auto-follow series') : t('Auto-download & upgrade')}</strong>
          {existing && <span className="movie-release-badge movie-release-badge-sub">{isSeries ? t('Following') : t('Watching')}</span>}
        </div>
        <span>{isSeries ?
          t('Automatically downloads new episodes when verified sources appear.') :
          t('Skips CAM releases and upgrades when higher quality or Chinese subtitles arrive.')}</span>
      </div>
      <div className="movie-watchlist-controls">
        <select aria-label={t('Minimum quality')} value={minQuality} disabled={pending || !!existing}
          onChange={event => { this.watchlistDraftQuality.set(watchId, event.currentTarget.value); this.renderDetails(); }}>
          <option value="2160p">4K (2160p)</option>
          <option value="1080p">1080p</option>
          <option value="720p">720p</option>
          <option value="any">{t('Any quality')}</option>
        </select>
        <label className="movie-watchlist-check">
          <input type="checkbox" checked={preferZh} disabled={pending || !!existing}
            onChange={event => { this.watchlistDraftZhSub.set(watchId, event.currentTarget.checked); this.renderDetails(); }} />
          <span>{t('Chinese subs preferred')}</span>
        </label>
        <button type="button" className={existing ? 'small secondary' : 'small secondary'} disabled={pending}
          onClick={() => { void this.toggleWatchlist(movie); }}>
          {pending ? t('Saving…') : existing ? (isSeries ? t('Stop following') : t('Remove watchlist')) :
            (isSeries ? t('Follow new episodes') : t('Watch & auto-upgrade'))}
        </button>
      </div>
    </div>;
  }

  closeDetails(restore = true): void {
    if (!this.dialog.open) return;
    if (this.selected) this.messages.delete(releaseKey(this.selected));
    this.dialog.close();
    this.renderDetails();
    this.selected = null;
    renderInto(this.detailBody, null);
    this.season = null;
    this.anotherVersions.clear();
    if (this.pausedPendingPosters) {
      this.pausedPendingPosters = false;
      this.render();
    } else if (this.failedPosters.size > 0) {
      requiredElement('movies-posters-feedback').hidden = false;
    }
    document.documentElement.classList.remove('movie-dialog-open');
    document.documentElement.style.removeProperty('--movie-scrollbar-width');
    if (restore && this.anchor?.isConnected) this.anchor.focus({ preventScroll: true });
    this.observer?.unobserve(this.more);
    this.observer?.observe(this.more);
  }

  async loadDownloads(id: string, kind: ReleaseKind): Promise<void> {
    const key = `${kind}:${id}`, existing = this.downloads.get(key);
    if (existing?.loading || existing && !existing.error) return;
    const state: DownloadState = { loading: true, items: [], error: '' };
    this.downloads.set(key, state);
    this.renderDetails();
    try {
      const response = await request(`/api/catalog/downloads?id=${encodeURIComponent(id)}&kind=${encodeURIComponent(kind)}`, {
        cache: 'no-store', signal: AbortSignal.timeout(15000),
      });
      const data: unknown = await response.json();
      if (!isRecord(data) || !Array.isArray(data.downloads)) throw new Error(t('Invalid download options response.'));
      state.items = data.downloads.filter(validDownload).slice(0, 8);
    } catch (error) {
      state.error = errorMessage(error);
    } finally {
      state.loading = false;
      this.renderDetails();
    }
  }

  setPending(source: string, pending: boolean): void {
    if (pending) this.pendingSources.add(source); else this.pendingSources.delete(source);
    this.renderDetails();
  }

  markAdded(source: string, id: string, kind: ReleaseKind, torrents: Record<string, Torrent>, knownHashes: string[] = []): void {
    this.anotherVersions.delete(`${kind}:${id}`);
    this.addedSources.set(source, sourceTransferHashes(source, torrents, knownHashes));
    this.messages.set(`${kind}:${id}`, { text: t('Added to Downloads. You can keep browsing.'), error: false });
    this.renderDetails();
  }

  updateTransfers(previous: Record<string, Torrent>, current: Record<string, Torrent>): void {
    const anyRemoved = Object.keys(previous).some(hash => !(hash in current));
    if (anyRemoved && !requiredElement('movies-view').hidden) void this.refreshTitles();
    const removed = forgetRemovedSources(this.addedSources, previous, current);
    if (!removed.length) return;
    for (const [key, state] of this.downloads) {
      if (state.items.some(option => removed.includes(option.magnet || option.ed2k || option.torrent || '')) && !this.messages.get(key)?.error) {
        this.messages.delete(key);
      }
    }
    this.renderDetails();
  }

  showError(error: unknown, id: string, kind: ReleaseKind): void {
    this.messages.set(`${kind}:${id}`, { text: errorMessage(error), error: true });
    this.renderDetails();
  }

  poster(movie: Release, lazy = true, children?: ReactNode): ReactNode {
    const poster = movie.poster || '';
    const visible = this.postersVisible && (lazy ? (!this.dialog.open || this.loadedPosters.has(poster)) : this.dialog.open);
    const hasImage = /^\/api\/movies\/poster\?id=/.test(poster) && !this.failedPosters.has(poster);
    const posterState = hasImage ? (this.loadedPosters.has(poster) ? ' is-loaded' : ' is-loading') : '';
    return <div className={`movie-poster${posterState}`}>
      <div className="movie-poster-placeholder" aria-hidden="true">
        <span>{movie.kind === 'series' ? t('TV') : t('Film')}</span>
        {!children && <strong>{movie.name}</strong>}
      </div>
      {hasImage &&
        <img src={visible ? poster : undefined} alt="" loading={lazy ? 'lazy' : 'eager'} referrerPolicy="no-referrer" data-poster={poster}
          onLoad={event => {
            if (event.currentTarget.getAttribute('src') !== poster) return;
            this.loadedPosters.add(poster);
            event.currentTarget.parentElement?.classList.add('is-loaded');
            event.currentTarget.parentElement?.classList.remove('is-loading');
          }}
          onError={event => {
            if (event.currentTarget.getAttribute('src') !== poster) return;
            this.loadedPosters.delete(poster);
            this.failedPosters.add(poster); this.render(); this.renderDetails();
          }} />}
      {children}
    </div>;
  }

  downloadPanel(movie: Release): ReactNode {
    const status = this.titles.get(releaseKey(movie));
    if (!this.titlesLoaded || this.titlesError) return <p role={this.titlesError ? 'alert' : 'status'}>
      {this.titlesError || t('Checking title availability…')}
      {this.titlesError && this.button(t('Retry'), 'catalog-status', {}, 'small secondary')}
    </p>;
    if (status && !this.anotherVersions.has(releaseKey(movie))) return null;
    const state = this.downloads.get(releaseKey(movie));
    return <div className="movie-downloads">
      {!state || state.loading ? <p className="muted" role="status">{t('Loading torrent options…')}</p> :
        state.error ? <>
          <p className="inline-error" role="alert">{t`Torrent options unavailable: ${state.error}`}</p>
          {this.button(t('Reload torrent options'), 'catalog-downloads', { id: movie.id, kind: movie.kind }, 'small secondary')}
        </> : !state.items.length ?
          <p className="muted">{t('No download options are available for this title. Search all sources instead.')}</p> :
          state.items.map(option => {
            const source = option.magnet || option.ed2k || option.torrent || '', pending = this.pendingSources.has(source), added = this.addedSources.has(source);
            const isDirectHTTP = option.type?.toUpperCase() === 'HTTP' || (!option.magnet && !option.ed2k && isDirectHTTPSourceUrl(option.torrent));
            const metadata = [option.provider || t('Torrent source')];
            if (option.ed2k && !option.magnet && !/ed2k/i.test(option.provider || '')) metadata.push('eD2K');
            else if (isDirectHTTP && !/\bhttp\b/i.test(option.provider || '')) metadata.push('HTTP');
            if (option.quality) metadata.push(option.quality);
            if (option.size && option.size > 0) metadata.push(bytes(option.size));
            if (Number.isInteger(option.seeders) && (!isDirectHTTP || (option.seeders ?? 0) > 0)) metadata.push(t`${option.seeders} seeders`);
            const badges = releaseBadges(option);
            return <div className="movie-download-row" data-key={source} key={source}>
              <div className="movie-download-copy">
                <strong>{option.name || t('Torrent release')}</strong>
                {badges.length > 0 && <div className="movie-download-badges">
                  {badges.map(badge => <span key={`${badge.tone}:${badge.label}`} className={`movie-release-badge movie-release-badge-${badge.tone}`}>{badge.label}</span>)}
                </div>}
                <span>{metadata.join(' · ')}</span>
              </div>
              <div className="movie-download-actions">
                {this.button(actionIcon(added ? 'check' : 'download'), 'catalog-add',
                  { source, id: movie.id, kind: movie.kind, 'another-version': this.anotherVersions.has(releaseKey(movie)) },
                  added ? 'row-action-icon' : 'row-action-icon primary',
                  { disabled: added || pending, 'aria-label': added ? t('Added') : pending ? t('Adding…') : t('Download'), title: added ? t('Added') : pending ? t('Adding…') : t('Download') })}
                {this.button(actionIcon('checklist'), 'catalog-review',
                  { source, id: movie.id, kind: movie.kind, 'another-version': this.anotherVersions.has(releaseKey(movie)) },
                  'row-action-icon', { disabled: added || pending, 'aria-label': t('Choose files'), title: t('Choose files') })}
              </div>
            </div>;
          })}
    </div>;
  }

  renderDetails(): void {
    const movie = localizedRelease(this.selected, true);
    if (!movie) return;
    loadChineseEpisode(this.selected, this.metadataUpdated);
    requiredElement('movie-detail-title').textContent = movie.name;
    const facts = [String(movie.year)];
    if (movie.kind === 'series') facts.push(episodeLabel(movie), movie.episodeName || '');
    if (movie.rating && movie.rating > 0) facts.push(`★ ${movie.rating.toFixed(1)}`);
    if (movie.runtime && movie.runtime > 0) facts.push(t`${movie.runtime} min`);
    facts.push(...(movie.genres || []).map(name => t(name)));
    const message = this.messages.get(releaseKey(movie));
    const titleStatus = this.titles.get(releaseKey(movie));
    const anotherVersion = this.anotherVersions.has(releaseKey(movie));
    renderInto(this.detailBody, <>
      {this.season && movie.kind === 'series' && <div className="movie-season-selector" data-key="episodes" key="episodes">
        <h3>{seasonLabel(this.season)}</h3>
        <div className="movie-episode-picker" role="group" aria-label={t('Episodes')}>
          {this.season.episodes.map(episode => {
            const epStatus = this.titles.get(releaseKey(episode));
            return <span key={episode.id}>
              <EpisodeButton button={this.button} episode={episode} selected={movie.id} status={epStatus} />
              {epStatus && <span className="sr-only">{titleStatusLabel(epStatus)}</span>}
            </span>;
          })}
        </div>
      </div>}
      <div className="movie-detail-layout" data-key={releaseKey(movie)} key={releaseKey(movie)}>
        {this.poster(this.season && movie.kind === 'series' ? { ...movie, poster: this.season.poster || movie.poster } : movie, false)}
        <div className="movie-detail-copy">
          <p className="movie-detail-facts">{facts.filter(Boolean).join(' · ')}</p>
          {movie.kind === 'series' && movie.localizedSummary && <h3>{t('Series introduction')}</h3>}
          {movie.localizedEpisodeSummary && <h3>{t('Episode introduction')}</h3>}
          <p className="movie-summary">{movie.summary || t('No introduction is available yet.')}</p>
          <div className="movie-credits">
            {!!movie.director?.length && <p><strong>{movie.kind === 'series' ? t('Creator ') : t('Director ')}</strong>{movie.director.join(', ')}</p>}
            {!!movie.stars?.length && <p><strong>{t('Stars ')}</strong>{movie.stars.join(', ')}</p>}
          </div>
          <p className="movie-source">{t`Discovery sources · ${(movie.sources || []).join(' + ') || t('Movies & TV')}`}</p>
          <p className="movie-source">{t`Torrent published ${movieDate(movie.published)}${movie.variants ? t` · Seen in ${movie.variants} ${movie.variants === 1 ? 'release' : 'releases'}` : ''}`}</p>
          {/^https?:\/\//i.test(movie.sourceUrl || '') && <a href={movie.sourceUrl} target="_blank" rel="noopener noreferrer" className="row-action-icon movie-source-icon" aria-label={t('View source')} title={t('View source')}>{actionIcon('external')}</a>}
          {metadataNotice(movie, () => {
            loadChineseMetadata([this.selected], this.metadataUpdated, true, true);
            loadChineseEpisode(this.selected, this.metadataUpdated, true);
          })}
        </div>
      </div>
      <div className="movie-detail-downloads" data-key="downloads" key="downloads">
        {this.watchlistPanel(movie)}
        {titleStatus && <div className="movie-detail-owned">
          <div className="movie-detail-owned-copy">
            <strong className="media-status-badge" data-tone={titleStatusTone(titleStatus)} role="status">{titleStatusLabel(titleStatus)}</strong>
            {titleStatus.state === 'other-directory' && <p className="muted">{t('Enable the original download or library folder in Settings to open this title.')}</p>}
          </div>
          <div className="movie-detail-owned-buttons">
            {this.button(titleStatus.state === 'library' ?
              (titleStatus.storageState === 'staged' ? t('Inspect downloaded file') : t('Open in media library')) :
              t('View download'), 'catalog-existing',
              { id: movie.id, kind: movie.kind }, 'primary', { disabled: !['library', 'downloading'].includes(titleStatus.state) })}
            {!anotherVersion && this.button(t('Download another version'), 'catalog-another',
              { id: movie.id, kind: movie.kind }, 'secondary', { disabled: titleStatus.state === 'deleting' })}
          </div>
        </div>}
        {(!titleStatus || anotherVersion) && <div className="movie-detail-actions"><h3>{t('Torrent options')}</h3>
          {this.button(actionIcon('search'), 'catalog-search', {
            query: movie.searchQuery, category: movie.kind === 'series' ? 5000 : 2000, id: movie.id, kind: movie.kind, 'another-version': anotherVersion,
          }, 'row-action-icon', { disabled: !this.titlesLoaded || !!this.titlesError, 'aria-label': t('Search all providers'), title: t('Search all providers') })}
        </div>}
        <p className="movie-detail-message" role={message?.error ? 'alert' : 'status'} hidden={!message}>{message?.text || ''}</p>
        {this.downloadPanel(movie)}
      </div>
    </>);
  }

  render(): void {
    const movies = this.feeds[this.kind].map(movie => localizedRelease(movie));
    const matching = filterReleases(movies, this.filters[this.kind]);
    const seasons = this.kind === 'series' ? groupSeasons(movies) : [];
    const matchingSeasons = new Set(matching.map(seasonKey));
    const rawFiltered = this.kind === 'series' ? filterReleases(seasons.filter(item => matchingSeasons.has(item.id)),
      { ...filterDefaults(), sort: this.filters.series.sort }) : matching;
    const filtered = this.hideOwned ? rawFiltered.filter(item => {
      if (this.kind === 'series' && 'episodes' in item) {
        return seasonTitleStatus(item as Season, this.titles)?.status.state !== 'library';
      }
      return this.titles.get(releaseKey(item))?.state !== 'library';
    }) : rawFiltered;
    const visible = this.visible[this.kind];
    const refreshing = this.catalogRefresh.active;
    const loading = this.tasks.has(this.kind);
    const error = this.catalogRefresh.error || (!refreshing ? this.errors.get(this.kind) : '');
    const refreshState = this.catalogRefresh.state;
    const refreshWarning = !refreshing && refreshState?.message ? t(refreshState.message) : '';
    const nextAttempt = refreshState?.nextAttemptAt ? new Date(refreshState.nextAttemptAt).toLocaleString(language()) : '';
    this.wall.setAttribute('aria-busy', String(loading));
    for (const value of releaseKinds) {
      const button = requiredElement(`movies-kind-${value}`), selected = !this.watchlistActive && value === this.kind;
      button.classList.toggle('active', selected);
      button.setAttribute('aria-pressed', String(selected));
    }
    const watchlistBtn = requiredElement('movies-kind-watchlist');
    watchlistBtn.classList.toggle('active', this.watchlistActive);
    watchlistBtn.setAttribute('aria-pressed', String(this.watchlistActive));
    requiredElement('movies-region-pills').hidden = this.watchlistActive;
    if (this.watchlistActive) {
      this.renderWatchlist();
      return;
    }
    requiredElement('movies-description').textContent = this.kind === 'movie' ?
      `${new Date().getUTCFullYear()} · ${t('Movies')}` : t('Last 12 months');
    const updated = this.updated.get(this.kind);
    requiredElement('movies-updated').textContent = updated ?
      t`Catalog updated ${new Date(updated).toLocaleString(language())} · refreshed daily` : '';
    this.status.textContent = [this.titlesError, error || (refreshing ? t('Checking for new releases…') :
      refreshWarning ? `${refreshWarning}${nextAttempt ? ` ${t`Next check: ${nextAttempt}`}` : ''}` :
      !this.loadedKinds.has(this.kind) ? t('Loading new releases…') : ''), this.storageWarning,
      this.failedPosters.size ? t('Some covers could not be loaded.') : ''].filter(Boolean).join(' ');
    this.status.hidden = !this.status.textContent;
    this.status.setAttribute('role', error || refreshWarning || this.storageWarning ? 'alert' : 'status');
    this.status.classList.toggle('catalog-warning', !!error || !!refreshWarning || !!this.storageWarning);
    const refresh = requiredElement<HTMLButtonElement>('movies-refresh');
    refresh.disabled = loading || this.catalogRefresh.busy || refreshing || this.catalogRefresh.coolingDown;
    refresh.setAttribute('aria-busy', String(loading || this.catalogRefresh.busy || refreshing));
    refresh.dataset.tooltip = this.catalogRefresh.coolingDown && refreshState?.nextManualAt ?
      t`Check again after ${new Date(refreshState.nextManualAt).toLocaleTimeString(language())}` : t('Check for new releases');
    requiredElement('movies-retry').hidden = !error;
    requiredElement('movies-posters-feedback').hidden = !this.failedPosters.size || this.dialog.open;
    requiredElement('movies-cover-credit').hidden = this.kind !== 'series' || !filtered.length;
    const activeFilters = filterKeys.some(key => this.filters[this.kind][key] !== filterDefaults()[key]) ||
      (this.filters[this.kind].region || '') !== '' || (this.filters[this.kind].releasePeriod || '') !== '' || this.hideOwned;
    const extraFilters = filterKeys.filter(key => key !== 'query' && this.filters[this.kind][key] !== filterDefaults()[key]).length +
      ((this.filters[this.kind].region || '') !== '' ? 1 : 0) +
      ((this.filters[this.kind].releasePeriod || '') !== '' ? 1 : 0) +
      (this.hideOwned ? 1 : 0);
    const filterLabel = extraFilters ? t`Filters (${extraFilters})` : t('Filters');
    requiredElement('movies-filter-label').textContent = filterLabel;
    const moreFilters = requiredElement('movies-more-filters');
    moreFilters.title = filterLabel;
    moreFilters.classList.toggle('has-filters', extraFilters > 0);
    const filterBadge = requiredElement('movies-filter-badge');
    filterBadge.textContent = extraFilters ? String(extraFilters) : '';
    filterBadge.hidden = extraFilters === 0;
    const reset = requiredElement<HTMLButtonElement>('movies-filter-reset');
    reset.disabled = !activeFilters;
    reset.hidden = !activeFilters;
    requiredElement('movies-empty-reset').hidden = !activeFilters || !!error;
    const movieChipsHost = document.getElementById('movies-active-chips');
    if (movieChipsHost) {
      const f = this.filters[this.kind];
      const chips: { key: string; label: string }[] = [];
      if (f.releasePeriod) chips.push({ key: 'releasePeriod', label: t`Released in last ${f.releasePeriod} days` });
      if (this.hideOwned) chips.push({ key: 'hideOwned', label: t('Hide titles in library') });
      if (f.region) chips.push({ key: 'region', label: `${t('Region')}: ${f.region.toUpperCase()}` });
      if (f.genre) chips.push({ key: 'genre', label: `${t('Genre')}: ${t(f.genre)}` });
      if (f.source) chips.push({ key: 'source', label: `${t('Discovery source')}: ${f.source}` });
      if (f.period) chips.push({ key: 'period', label: t`Torrent published: ${f.period}d` });
      if (f.runtime) chips.push({ key: 'runtime', label: `${t('Runtime')}: ${f.runtime}` });
      movieChipsHost.hidden = chips.length === 0;
      if (chips.length > 0) {
        renderInto(movieChipsHost, <>
          {chips.map(c => <button key={c.key} type="button" className="small media-active-chip" data-clear-movie-facet={c.key}>
            <span>{c.label}</span><span aria-hidden="true">×</span>
          </button>)}
          <button type="button" className="text-button small" data-clear-movie-facet="all">{t('Reset filters')}</button>
        </>);
      }
    }
    const releasePeriodEl = document.getElementById('movies-filter-release-period') as HTMLSelectElement | null;
    if (releasePeriodEl) {
      releasePeriodEl.value = this.filters[this.kind].releasePeriod || '';
      releasePeriodEl.dispatchEvent(new Event('custom-select-sync'));
    }
    renderInto(this.wall, filtered.slice(0, visible).map(movie => {
      const facts = [String(movie.year)];
      if (movie.rating && movie.rating > 0) facts.push(`★ ${movie.rating.toFixed(1)}`);
      if (movie.runtime && movie.runtime > 0) facts.push(t`${movie.runtime}m`);
      const season = isSeason(movie) ? movie : undefined;
      const seasonBadge = season ? seasonTitleStatus(season, this.titles) : undefined;
      const titleStatus = season ? seasonBadge?.status : this.titles.get(releaseKey(movie));
      const titleLabel = season ? seasonBadge?.label : (titleStatus ? titleStatusLabel(titleStatus) : undefined);
      // Distinguish verified recent film releases from fresh uploads of older films (#39).
      const isNewRelease = isRecentFilmRelease(movie.released, 90);
      const isNewUpload = !isNewRelease && Date.parse(movie.published) > this.seenSince[this.kind];
      const poster = this.poster(movie, true, <>
        <div className="movie-card-badges">
          {titleStatus && titleLabel ? <span className={`movie-new${titleStatus.state === 'library' && titleStatus.storageState !== 'staged' ? ' movie-owned' : ''}`} data-tone={titleStatusTone(titleStatus)}>{titleLabel}</span> :
            isNewRelease ? <span className="movie-new" data-tone="new">{t('New release')}</span> :
            isNewUpload ? <span className="movie-new" data-tone="neutral">{t('New upload')}</span> : null}
          {!titleStatus && <span className="movie-published">{movieDate(movie.published)}</span>}
        </div>
        <div className="movie-overlay">
          <h3>{movie.name}</h3>
          <p className="movie-card-facts">{facts.join(' · ')}</p>
          <p className="movie-card-genre">{season ?
            `${seasonLabel(season)} · ${season.episodes.length} ${season.episodes.length === 1 ? t('episode') : t('episodes')}` :
            (movie.genres || []).slice(0, 2).map(name => t(name)).join(' · ')}</p>
        </div>
      </>);
      const label = `${movie.name}${movie.kind === 'series' ? ` ${seasonLabel(movie)}` : ` (${movie.year})`}`;
      const statusSuffix = titleLabel ? ` · ${titleLabel}` : '';
      return <article className="movie-card" data-key={releaseKey(movie)} key={releaseKey(movie)}>
        {this.button(poster, movie.kind === 'series' ? 'catalog-season' : 'catalog-details', { id: movie.id, kind: movie.kind }, 'movie-card-open',
          { 'aria-label': `${movie.kind === 'series' ? t('Episodes for') : t('Details for')} ${label}${statusSuffix}`, 'aria-haspopup': 'dialog' })}
      </article>;
    }));
    loadChineseMetadata(filtered.slice(0, visible), this.metadataUpdated);
    requiredElement('movie-count').textContent = String(filtered.length);
    requiredElement('movies-results').textContent = t`Showing ${Math.min(filtered.length, visible)} of ${filtered.length} ${this.kind === 'series' ? t('seasons') : t('films')}${activeFilters ? t` matching · ${this.kind === 'series' ? seasons.length : movies.length} in catalog` : ''}`;
    this.more.hidden = filtered.length <= visible;
    this.more.textContent = t`Load ${Math.min(RELEASE_BATCH_SIZE, Math.max(0, filtered.length - this.visible[this.kind]))} more`;
    this.empty.hidden = filtered.length > 0 || loading || refreshing;
    requiredElement('movies-empty-title').textContent = activeFilters ? t('No matching releases') : t('No releases available yet');
    requiredElement('movies-empty-description').textContent = activeFilters ?
      t('Try a different filter or reset filters to see the full catalog.') :
      error ? t('The catalog could not be loaded. Try again.') : t('The daily catalog refresh will add verified releases as providers publish them.');
    if (this.observer && !this.frame) this.frame = requestAnimationFrame(() => {
      this.frame = null;
      if (this.more.hidden || this.dialog.open || document.hidden || requiredElement('movies-view').hidden) return;
      const bounds = this.more.getBoundingClientRect();
      if (bounds.top <= innerHeight + 400 && bounds.bottom >= 0) this.showMore();
    });
  }

  private renderWatchlist(): void {
    const query = this.filters[this.kind].query.trim().toLowerCase();
    const entries = [...this.watchlist.values()].map(item => {
      const matchingFeed = (this.feeds[item.kind] || []).filter(entry => entry.id === item.catalogId || entry.id.startsWith(`${item.catalogId}:`));
      matchingFeed.sort((a, b) => (Date.parse(b.published) || 0) - (Date.parse(a.published) || 0));
      const inFeed = matchingFeed[0];
      const baseRelease: Release = inFeed || {
        id: item.catalogId,
        kind: item.kind,
        name: item.name,
        year: item.year || new Date().getUTCFullYear(),
        published: item.updatedAt || new Date().toISOString(),
        poster: item.poster || '',
        summary: '',
        genres: [],
        stars: [],
        director: [],
        sources: [],
        searchQuery: item.name,
      };
      return { item, inFeed, baseRelease, cardRelease: localizedRelease(baseRelease) };
    });
    const items = entries.filter(({ item, cardRelease }) =>
      !query || item.name.toLowerCase().includes(query) ||
      cardRelease.name.toLowerCase().includes(query) ||
      (item.catalogId || item.imdbId || '').toLowerCase().includes(query));
    this.wall.setAttribute('aria-busy', String(this.watchlistLoading && !this.watchlistLoaded));
    requiredElement('movies-description').textContent = t('Tracked movies & series · auto-grabs verified HD releases');
    requiredElement('movies-updated').textContent = '';
    const statusText = this.watchlistError || (!this.watchlistLoaded && this.watchlistLoading ? t('Loading…') : '');
    this.status.textContent = statusText;
    this.status.hidden = !statusText;
    this.status.setAttribute('role', this.watchlistError ? 'alert' : 'status');
    this.status.classList.toggle('catalog-warning', !!this.watchlistError);
    requiredElement('movies-retry').hidden = !this.watchlistError;
    requiredElement('movies-posters-feedback').hidden = true;
    requiredElement('movies-cover-credit').hidden = true;
    requiredElement('movies-empty-reset').hidden = !query || !!this.watchlistError;
    this.more.hidden = true;
    requiredElement('movie-count').textContent = String(items.length);
    requiredElement('movies-results').textContent = t('{0} tracked titles', items.length);
    this.empty.hidden = items.length > 0 || (!this.watchlistLoaded && this.watchlistLoading) || !!this.watchlistError;
    requiredElement('movies-empty-title').textContent = query ? t('No matching watchlist items') : t('Your watchlist is empty');
    requiredElement('movies-empty-description').textContent = query
      ? t('Try another title or clear the search filter.')
      : t('Open any movie or TV series and add it to your watchlist to automatically grab verified HD releases.');

    renderInto(this.wall, items.map(({ item, inFeed, cardRelease }) => {
      const qualityText = item.minQuality === 'any' ? t('Any quality') : (item.minQuality || '1080p');
      const facts = [item.year ? String(item.year) : '', qualityText, item.preferChineseSub ? t('Chinese subs') : ''].filter(Boolean);
      let liveStatus: AcquisitionTitleStatus | undefined;
      if (item.kind === 'movie') {
        liveStatus = this.titles.get(`movie:${item.catalogId}`);
      } else {
        const prefix = `series:${item.catalogId}:`;
        for (const [k, st] of this.titles) {
          if ((k === `series:${item.catalogId}` || k.startsWith(prefix)) && (!liveStatus || statusPriority(st) > statusPriority(liveStatus))) {
            liveStatus = st;
          }
        }
      }
      const acquired = Boolean(item.bestQualityGrab || item.grabbedEpisodes?.length || item.status === 'acquired');
      const statusBadge = liveStatus ? titleStatusLabel(liveStatus) : acquired ? t('Acquired') : t('Watching');
      const statusTone: StatusTone = liveStatus ? titleStatusTone(liveStatus) : acquired ? 'ready' : 'active';
      const isOwned = liveStatus ? (liveStatus.state === 'library' && liveStatus.storageState !== 'staged') : acquired;
      const poster = this.poster(cardRelease, true, <>
        <div className="movie-card-badges">
          <span className={`movie-new${isOwned ? ' movie-owned' : ''}`} data-tone={statusTone}>{statusBadge}</span>
          {item.minQuality && <span className="movie-published">{qualityText}</span>}
        </div>
        <div className="movie-overlay">
          <h3>{cardRelease.name}</h3>
          <p className="movie-card-facts">{facts.join(' · ')}</p>
        </div>
      </>);
      return <article className="movie-card watchlist-card" data-watchlist-id={item.id} key={item.id}>
        {inFeed
          ? this.button(poster, inFeed.kind === 'series' ? 'catalog-season' : 'catalog-details',
              { id: inFeed.kind === 'series' ? groupSeasons(this.feeds.series).find(s => s.episodes.some(e => e.id === inFeed.id))?.id || inFeed.id : inFeed.id, kind: inFeed.kind },
              'movie-card-open', { 'aria-label': `${t('Details for')} ${cardRelease.name}`, 'aria-haspopup': 'dialog' })
          : <div className="movie-card-open">{poster}</div>}
        <button
          type="button"
          className="small secondary watchlist-card-remove"
          disabled={this.watchlistPending.has(item.id)}
          aria-label={`${t('Remove watchlist')}: ${cardRelease.name}`}
          onClick={async () => {
            this.watchlistPending.add(item.id);
            this.watchlistError = '';
            this.render();
            try {
              await request(`/api/watchlist?id=${encodeURIComponent(item.id)}`, { method: 'DELETE', signal: AbortSignal.timeout(10000) });
              this.watchlist.delete(item.id);
            } catch (error) {
              this.watchlistError = errorMessage(error);
            } finally {
              this.watchlistPending.delete(item.id);
              this.render();
            }
          }}>
          {t('Remove')}
        </button>
      </article>;
    }));
    loadChineseMetadata(items.map(({ baseRelease }) => baseRelease), this.metadataUpdated);
  }
}

function EpisodeButton({ button, episode, selected, status }: {
  button: MovieButton; episode: Release; selected: string; status?: AcquisitionTitleStatus;
}): ReactNode {
  const number = episodeNumber(episode);
  const label = number > 0 ? String(number) : t('Special');
  const ariaLabel = number > 0 ? t`Episode ${number}` : t('Special');
  const statusKind = status ? (status.state === 'library' ? (status.storageState === 'staged' ? 'staged' : 'stored') : 'active') : undefined;
  return button(label, 'catalog-episode', { id: episode.id, key: episode.id }, 'movie-episode-choice', {
    'aria-label': ariaLabel,
    'aria-pressed': episode.id === selected,
    title: status ? `${ariaLabel} · ${titleStatusLabel(status)}` : undefined,
    ...(statusKind ? { 'data-episode-status': statusKind } : {}),
  });
}
