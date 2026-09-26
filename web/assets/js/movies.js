import { t, language } from './i18n.js';
import { bytes, request } from './utils.js';
import { element, reconcile } from './dom.js';
import { localizedRelease, loadChineseMetadata, loadChineseEpisode, metadataNotice } from './catalog-language.js';

const REFRESH_INTERVAL = 5 * 60 * 1000;
const SEEN_KEY = 'cloud-torrent.movies.seen';
const RELEASE_BATCH_SIZE = 24;
const filterDefaults = () => ({ query: '', genre: '', source: '', period: '', runtime: '', sort: 'newest' });
const releaseKey = movie => `${movie.kind}:${movie.id}`;
const episodeLabel = movie => `S${String(movie.season).padStart(2, '0')}E${String(movie.episode).padStart(2, '0')}`;
const seasonKey = movie => `${movie.id.split(':')[0]}:${movie.season}`;
const seasonLabel = movie => movie.season === 0 ? t('Specials') : t`Season ${movie.season}`;

export function groupSeasons(episodes) {
  const seasons = new Map();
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
  for (const season of seasons.values()) season.episodes.sort((a, b) => a.episode - b.episode);
  return [...seasons.values()];
}

export function filterReleases(movies, filters, now = Date.now()) {
  const query = filters.query.trim().toLocaleLowerCase();
  const result = movies.filter(movie => {
    const searchable = [movie.name, movie.originalName, movie.episodeName, ...(movie.originalCredits || []), ...(movie.director || []), ...(movie.stars || [])].join(' ').toLocaleLowerCase();
    if (query && !searchable.includes(query)) return false;
    if (filters.genre && !movie.genres?.includes(filters.genre)) return false;
    if (filters.source && !movie.sources?.includes(filters.source)) return false;
    if (filters.period && !(Date.parse(movie.published) >= now - Number(filters.period) * 86400000)) return false;
    if (filters.runtime === 'short' && !(movie.runtime > 0 && movie.runtime < 90)) return false;
    if (filters.runtime === 'standard' && !(movie.runtime >= 90 && movie.runtime <= 150)) return false;
    if (filters.runtime === 'long' && !(movie.runtime > 150)) return false;
    return true;
  });
  return result.sort((a, b) => {
    if (filters.sort === 'title') return a.name.localeCompare(b.name, undefined, { numeric: true }) || releaseKey(a).localeCompare(releaseKey(b));
    const date = filters.sort === 'released' ? 'released' : 'published';
    return (Date.parse(b[date]) || 0) - (Date.parse(a[date]) || 0) || releaseKey(a).localeCompare(releaseKey(b));
  });
}

function movieDate(value) {
  const timestamp = Date.parse(value);
  if (!Number.isFinite(timestamp)) return '';
  const days = Math.max(0, Math.floor((Date.now() - timestamp) / 86400000));
  if (days === 0) return t('Today');
  if (days === 1) return t('Yesterday');
  if (days < 7) return t`${days} days ago`;
  return new Date(timestamp).toLocaleDateString(language());
}

function validMovie(movie) {
  return movie && typeof movie.id === 'string' && typeof movie.name === 'string' &&
    Number.isInteger(movie.year) && typeof movie.published === 'string' &&
    typeof movie.searchQuery === 'string' && movie.searchQuery.length >= 2 &&
    ['genres', 'sources', 'director', 'stars'].every(key => movie[key] == null ||
      Array.isArray(movie[key]) && movie[key].every(value => typeof value === 'string'));
}

export class MovieView {
  constructor(button) {
    this.button = button;
    this.kind = 'movie';
    this.feeds = { movie: [], series: [] };
    this.filters = { movie: filterDefaults(), series: filterDefaults() };
    this.seenSince = { movie: 0, series: 0 };
    this.loadedKinds = new Set();
    this.visible = { movie: RELEASE_BATCH_SIZE, series: RELEASE_BATCH_SIZE };
    this.season = null;
    this.tasks = new Map();
    this.updated = new Map();
    this.errors = new Map();
    this.downloads = new Map();
    this.addedSources = new Set();
    this.pendingSources = new Set();
    this.messages = new Map();
    this.failedPosters = new Set();
    this.status = document.getElementById('movies-status');
    this.wall = document.getElementById('movie-wall');
    this.empty = document.getElementById('movies-empty');
    this.more = document.getElementById('movies-show-more');
    this.dialog = document.getElementById('movie-dialog');
    this.detailBody = document.getElementById('movie-detail-body');
    this.metadataUpdated = () => { this.render(); this.renderDetails(); };
    this.detailBody.addEventListener('click', event => {
      if (event.target.closest('[data-metadata-retry]') && this.selected) {
        loadChineseMetadata([this.selected], this.metadataUpdated, true, true);
        loadChineseEpisode(this.selected, this.metadataUpdated, true);
      }
    });
    document.getElementById('movies-refresh').addEventListener('click', () => this.load(true));
    document.getElementById('movies-retry').addEventListener('click', () => this.load(true));
    for (const kind of ['movie', 'series']) {
      document.getElementById(`movies-kind-${kind}`).addEventListener('click', () => this.setKind(kind));
    }
    for (const key of Object.keys(filterDefaults())) {
      const control = document.getElementById(`movies-filter-${key}`);
      control.addEventListener(key === 'query' ? 'input' : 'change', () => {
        this.filters[this.kind][key] = control.value;
        this.visible[this.kind] = RELEASE_BATCH_SIZE;
        this.render();
      });
    }
    document.getElementById('movies-filter-reset').addEventListener('click', () => {
      this.filters[this.kind] = filterDefaults();
      this.visible[this.kind] = RELEASE_BATCH_SIZE;
      this.syncFilters();
      this.render();
    });
    this.more.addEventListener('click', () => this.showMore(true));
    if ('IntersectionObserver' in window) {
      this.observer = new IntersectionObserver(entries => {
        if (entries.some(entry => entry.isIntersecting) &&
          !document.getElementById('movies-view').hidden && !this.dialog.open) this.showMore();
      }, { rootMargin: '400px 0px' });
      this.observer.observe(this.more);
    }
    document.getElementById('movie-detail-close').addEventListener('click', () => this.closeDetails());
    this.dialog.addEventListener('cancel', event => { event.preventDefault(); this.closeDetails(); });
    this.dialog.addEventListener('keydown', event => {
      if (event.key !== 'Tab') return;
      const controls = [...this.dialog.querySelectorAll('button:not(:disabled), a[href]')]
        .filter(control => control.getClientRects().length);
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
    for (const panel of [this.wall, this.dialog]) {
      panel.addEventListener('error', event => {
        if (event.target.matches('img[data-poster]')) {
          this.failedPosters.add(event.target.dataset.poster);
          event.target.hidden = true;
        }
      }, true);
    }
    window.setInterval(() => {
      if (!document.hidden && !document.getElementById('movies-view').hidden) this.load(true);
    }, REFRESH_INTERVAL);
    this.render();
  }

  setKind(kind) {
    if (kind === this.kind) return;
    this.closeDetails(false);
    this.season = null;
    this.kind = kind;
    this.syncFilters();
    this.render();
    this.load();
  }

  syncFilters() {
    for (const [key, value] of Object.entries(this.filters[this.kind])) {
      const control = document.getElementById(`movies-filter-${key}`);
      if (key === 'genre' || key === 'source') {
        const values = new Set(this.feeds[this.kind].flatMap(movie => movie[key === 'genre' ? 'genres' : 'sources'] || []));
        if (value) values.add(value);
        control.replaceChildren(element('option', { value: '' }, key === 'genre' ? t('All genres') : t('All sources')),
          ...[...values].sort().map(name => element('option', { value: name }, key === 'genre' ? t(name) : name)));
      }
      control.value = value;
      control.dispatchEvent(new Event('custom-select-sync'));
    }
  }

  load(refresh = false) {
    const kind = this.kind;
    if (this.tasks.has(kind)) return this.tasks.get(kind);
    if (this.loadedKinds.has(kind) && !refresh) return Promise.resolve();
    this.errors.delete(kind);
    const task = (async () => {
      try {
        const response = await request(kind === 'movie' ? '/api/movies' : '/api/series', {
          cache: 'no-store', signal: AbortSignal.timeout(20000),
        });
        const data = await response.json();
        const releases = kind === 'movie' ? data.movies : data.series;
        if (!Array.isArray(releases) || !releases.every(validMovie) ||
          typeof data.updatedAt !== 'string' || !Number.isFinite(Date.parse(data.updatedAt))) {
          throw new Error(t('Invalid release feed response.'));
        }
        this.feeds[kind] = releases.map(movie => ({ ...movie, kind }));
        this.loadedKinds.add(kind);
        this.updated.set(kind, data.updatedAt);
        try {
          if (!this.seenSince[kind]) this.seenSince[kind] = Number(localStorage.getItem(`${SEEN_KEY}.${kind}`)) || Date.now() - 86400000;
          const newest = releases.reduce((value, movie) => Math.max(value, Date.parse(movie.published) || 0), 0);
          if (newest) localStorage.setItem(`${SEEN_KEY}.${kind}`, String(newest));
        } catch {
          this.storageWarning = t('New-release markers cannot be saved because browser storage is unavailable.');
        }
        if (kind === this.kind) this.syncFilters();
      } catch (error) {
        this.errors.set(kind, t`Release feed unavailable: ${error.message}`);
      } finally {
        this.tasks.delete(kind);
        this.render();
      }
    })();
    this.tasks.set(kind, task);
    this.render();
    return task;
  }

  showMore(focus = false) {
    if (this.more.hidden) return;
    const previous = this.wall.children.length;
    this.visible[this.kind] += RELEASE_BATCH_SIZE;
    this.render();
    if (focus) this.wall.children[previous]?.querySelector('button')?.focus({ preventScroll: true });
  }

  openSeason(id, anchor) {
    const season = groupSeasons(this.feeds.series).find(item => item.id === id);
    if (!season) return;
    this.season = season;
    this.openDetails(season.episodes.at(-1).id, 'series', anchor);
    this.detailBody.querySelector('.movie-episode-picker [aria-pressed="true"]')?.scrollIntoView({ block: 'nearest' });
  }

  selectEpisode(id) {
    const episode = this.season?.episodes.find(item => item.id === id);
    if (!episode) return;
    this.selected = episode;
    this.renderDetails();
    this.loadDownloads(id, 'series');
  }

  openDetails(id, kind, anchor) {
    const movie = this.feeds[kind]?.find(item => item.id === id);
    if (!movie) return;
    this.selected = movie;
    loadChineseMetadata([movie], this.metadataUpdated, false, true);
    this.anchor = anchor;
    this.renderDetails();
    document.documentElement.style.setProperty('--movie-scrollbar-width', `${innerWidth - document.documentElement.clientWidth}px`);
    document.documentElement.classList.add('movie-dialog-open');
    this.dialog.showModal();
    this.dialog.scrollTop = 0;
    document.getElementById('movie-detail-close').focus({ preventScroll: true });
    this.loadDownloads(id, kind);
  }

  closeDetails(restore = true) {
    if (!this.dialog.open) return;
    this.dialog.close();
    this.selected = null;
    this.season = null;
    document.documentElement.classList.remove('movie-dialog-open');
    document.documentElement.style.removeProperty('--movie-scrollbar-width');
    if (restore && this.anchor?.isConnected) this.anchor.focus({ preventScroll: true });
    this.observer?.unobserve(this.more);
    this.observer?.observe(this.more);
  }

  async loadDownloads(id, kind) {
    const key = `${kind}:${id}`, existing = this.downloads.get(key);
    if (existing?.loading || existing && !existing.error) return;
    const state = { loading: true, items: [], error: '' };
    this.downloads.set(key, state);
    this.renderDetails();
    try {
      const response = await request(`/api/catalog/downloads?id=${encodeURIComponent(id)}&kind=${encodeURIComponent(kind)}`, {
        cache: 'no-store', signal: AbortSignal.timeout(15000),
      });
      const data = await response.json();
      if (!Array.isArray(data.downloads)) throw new Error(t('Invalid download options response.'));
      state.items = data.downloads.filter(item => item && typeof item.name === 'string' &&
        (/^magnet:\?/i.test(item.magnet || '') || /^https?:\/\//i.test(item.torrent || ''))).slice(0, 8);
    } catch (error) {
      state.error = error.message || String(error);
    } finally {
      state.loading = false;
      this.renderDetails();
    }
  }

  setPending(source, pending) {
    if (pending) this.pendingSources.add(source); else this.pendingSources.delete(source);
    this.renderDetails();
  }

  markAdded(source, id, kind) {
    this.addedSources.add(source);
    this.messages.set(`${kind}:${id}`, { text: t('Added to Downloads. You can keep browsing.'), error: false });
    this.renderDetails();
  }

  showError(error, id, kind) {
    this.messages.set(`${kind}:${id}`, { text: error.message || String(error), error: true });
    this.renderDetails();
  }

  poster(movie, lazy = true) {
    return element('div', { class: 'movie-poster' },
      element('div', { class: 'movie-poster-placeholder', 'aria-hidden': 'true' }, movie.kind === 'series' ? t('TV') : t('Film')),
      /^\/api\/movies\/poster\?id=/.test(movie.poster || '') && !this.failedPosters.has(movie.poster) ?
        element('img', { src: movie.poster, alt: '', loading: lazy ? 'lazy' : 'eager', referrerpolicy: 'no-referrer', 'data-poster': movie.poster }) : null);
  }

  downloadPanel(movie) {
    const state = this.downloads.get(releaseKey(movie));
    const children = [];
    if (!state || state.loading) {
      children.push(element('p', { class: 'muted', role: 'status' }, t('Loading direct download options…')));
    } else if (state.error) {
      children.push(element('p', { class: 'inline-error', role: 'alert' }, t`Direct options unavailable: ${state.error}`),
        this.button(t('Retry downloads'), 'catalog-downloads', { id: movie.id, kind: movie.kind }, 'small secondary'));
    } else if (!state.items.length) {
      children.push(element('p', { class: 'muted' }, t('No saved direct release is available. Search all providers instead.')));
    } else {
      for (const option of state.items) {
        const source = option.magnet || option.torrent, pending = this.pendingSources.has(source), added = this.addedSources.has(source);
        const metadata = [option.provider || t('Catalog source')];
        if (option.quality) metadata.push(option.quality);
        if (option.size > 0) metadata.push(bytes(option.size));
        if (Number.isInteger(option.seeders)) metadata.push(t`${option.seeders} seeders`);
        const add = this.button(added ? t('Added') : pending ? t('Adding…') : t('Download'), 'catalog-add', { source, id: movie.id, kind: movie.kind }, 'small primary');
        const review = this.button(t('Choose files'), 'catalog-review', { source, id: movie.id, kind: movie.kind }, 'small secondary');
        add.disabled = review.disabled = added || pending;
        children.push(element('div', { class: 'movie-download-row', 'data-key': source },
          element('div', { class: 'movie-download-copy' },
            element('strong', {}, option.name || t('Torrent release')), element('span', {}, metadata.join(' · '))),
          element('div', { class: 'movie-download-actions' }, add, review)));
      }
    }
    return element('div', { class: 'movie-downloads' }, ...children);
  }

  renderDetails() {
    const movie = localizedRelease(this.selected, true);
    if (!movie) return;
    loadChineseEpisode(this.selected, this.metadataUpdated);
    document.getElementById('movie-detail-title').textContent = movie.name;
    const facts = [String(movie.year)];
    if (movie.kind === 'series') facts.push(episodeLabel(movie), movie.episodeName || '');
    if (movie.rating > 0) facts.push(`★ ${movie.rating.toFixed(1)}`);
    if (movie.runtime > 0) facts.push(t`${movie.runtime} min`);
    facts.push(...(movie.genres || []).map(name => t(name)));
    const message = this.messages.get(releaseKey(movie));
    const fresh = document.createDocumentFragment();
    if (this.season && movie.kind === 'series') {
      const buttons = this.season.episodes.map(episode => {
        const button = this.button(String(episode.episode), 'catalog-episode', { id: episode.id }, 'movie-episode-choice');
        button.setAttribute('data-key', episode.id);
        button.setAttribute('aria-label', t`Episode ${episode.episode}`);
        button.setAttribute('aria-pressed', String(episode.id === movie.id));
        return button;
      });
      fresh.append(element('div', { class: 'movie-season-selector', 'data-key': 'episodes' },
        element('h3', {}, seasonLabel(this.season)),
        element('div', { class: 'movie-episode-picker', role: 'group', 'aria-label': t('Episodes') }, ...buttons)));
    }
    fresh.append(element('div', { class: 'movie-detail-layout', 'data-key': releaseKey(movie) },
      this.poster(movie, false),
      element('div', { class: 'movie-detail-copy' },
        element('p', { class: 'movie-detail-facts' }, facts.filter(Boolean).join(' · ')),
        movie.kind === 'series' && movie.localizedSummary ? element('h3', {}, t('Series introduction')) : null,
        movie.localizedEpisodeSummary ? element('h3', {}, t('Episode introduction')) : null,
        element('p', { class: 'movie-summary' }, movie.summary || t('No introduction is available yet.')),
        element('div', { class: 'movie-credits' },
          movie.director?.length ? element('p', {}, element('strong', {}, movie.kind === 'series' ? t('Creator ') : t('Director ')), movie.director.join(', ')) : null,
          movie.stars?.length ? element('p', {}, element('strong', {}, t('Stars ')), movie.stars.join(', ')) : null),
        element('p', { class: 'movie-source' }, t`Discovery sources · ${(movie.sources || []).join(' + ') || t('Catalog')}`),
        element('p', { class: 'movie-source' }, t`Torrent published ${movieDate(movie.published)}${movie.variants ? t` · Seen in ${movie.variants} ${movie.variants === 1 ? 'release' : 'releases'}` : ''}`),
        /^https?:\/\//i.test(movie.sourceUrl || '') ? element('a', { href: movie.sourceUrl, target: '_blank', rel: 'noopener noreferrer', class: 'movie-source' }, t('View source')) : null,
        metadataNotice(movie, () => {}))),
      element('div', { class: 'movie-detail-downloads', 'data-key': 'downloads' },
        element('div', { class: 'movie-detail-actions' }, element('h3', {}, t('Download options')),
          this.button(t('Search all providers'), 'catalog-search', {
            query: movie.searchQuery, category: movie.kind === 'series' ? 5000 : 2000, id: movie.id, kind: movie.kind,
          }, 'secondary')),
        element('p', { class: 'movie-detail-message', role: message?.error ? 'alert' : 'status', hidden: !message }, message?.text || ''),
        this.downloadPanel(movie)));
    reconcile(this.detailBody, fresh);
  }

  render() {
    const movies = this.feeds[this.kind].map(movie => localizedRelease(movie));
    const matching = filterReleases(movies, this.filters[this.kind]);
    const seasons = this.kind === 'series' ? groupSeasons(movies) : [];
    const matchingSeasons = new Set(matching.map(seasonKey));
    const filtered = this.kind === 'series' ? filterReleases(seasons.filter(item => matchingSeasons.has(item.id)),
        { ...filterDefaults(), sort: this.filters.series.sort }) : matching;
    const visible = this.visible[this.kind];
    const loading = this.tasks.has(this.kind), error = this.errors.get(this.kind);
    for (const value of ['movie', 'series']) {
      const button = document.getElementById(`movies-kind-${value}`), selected = value === this.kind;
      button.classList.toggle('active', selected);
      button.setAttribute('aria-pressed', String(selected));
    }
    document.getElementById('movies-description').textContent = this.kind === 'movie' ?
      t`Discover ${new Date().getUTCFullYear()} films with verified torrent releases. All ratings included.` :
      t('TV seasons with releases in the last 12 months. Open a season to browse available episodes. All ratings included.');
    const updated = this.updated.get(this.kind);
    this.status.textContent = (error || (loading ? t('Checking for new releases…') : updated ?
      t`Catalog updated ${new Date(updated).toLocaleString(language())} · refreshed daily` : t('Loading new releases…'))) +
      (this.storageWarning ? ` ${this.storageWarning}` : '');
    document.getElementById('movies-refresh').disabled = loading;
    document.getElementById('movies-retry').hidden = !error;
    const activeFilters = Object.entries(this.filters[this.kind]).some(([key, value]) => value !== filterDefaults()[key]);
    const extraFilters = ['source', 'period', 'runtime'].filter(key => this.filters[this.kind][key]).length;
    document.getElementById('movies-more-filters').textContent = extraFilters ? t`More filters (${extraFilters} active)` : t('More filters');
    document.getElementById('movies-filter-reset').disabled = !activeFilters;
    const fragment = document.createDocumentFragment();
    for (const movie of filtered.slice(0, visible)) {
      const facts = [String(movie.year)];
      if (movie.rating > 0) facts.push(`★ ${movie.rating.toFixed(1)}`);
      if (movie.runtime > 0) facts.push(t`${movie.runtime}m`);
      const poster = this.poster(movie);
      poster.append(element('div', { class: 'movie-card-badges' },
        Date.parse(movie.published) > this.seenSince[this.kind] ? element('span', { class: 'movie-new' }, t('New')) : null,
        element('span', { class: 'movie-published' }, movieDate(movie.published))),
      element('div', { class: 'movie-overlay' },
        element('h3', {}, movie.name),
        element('p', { class: 'movie-card-facts' }, facts.join(' · ')),
        element('p', { class: 'movie-card-genre' }, movie.kind === 'series' ?
          `${seasonLabel(movie)} · ${movie.episodes.length} ${movie.episodes.length === 1 ? t('episode') : t('episodes')}` : (movie.genres || []).slice(0, 2).map(name => t(name)).join(' · '))));
      const label = `${movie.name}${movie.kind === 'series' ? ` ${seasonLabel(movie)}` : ` (${movie.year})`}`;
      const open = this.button('', movie.kind === 'series' ? 'catalog-season' : 'catalog-details', { id: movie.id, kind: movie.kind }, 'movie-card-open');
      open.setAttribute('aria-label', `${movie.kind === 'series' ? t('Episodes for') : t('Details for')} ${label}`);
      open.setAttribute('aria-haspopup', 'dialog');
      open.append(poster);
      fragment.append(element('article', { class: 'movie-card', 'data-key': releaseKey(movie) }, open));
    }
    reconcile(this.wall, fragment);
    loadChineseMetadata(filtered.slice(0, visible), this.metadataUpdated);
    document.getElementById('movie-count').textContent = String(filtered.length);
    document.getElementById('movies-results').textContent = t`Showing ${Math.min(filtered.length, visible)} of ${filtered.length} ${this.kind === 'series' ? t('seasons') : t('films')}${activeFilters ? t` matching · ${this.kind === 'series' ? seasons.length : movies.length} in catalog` : ''}`;
    this.more.hidden = filtered.length <= visible;
    this.more.textContent = t`Load ${Math.min(RELEASE_BATCH_SIZE, Math.max(0, filtered.length - this.visible[this.kind]))} more`;
    this.empty.hidden = filtered.length > 0 || loading;
    document.getElementById('movies-empty-title').textContent = activeFilters ? t('No matching releases') : t('No releases available yet');
    document.getElementById('movies-empty-description').textContent = activeFilters ?
      t('Try a different filter or reset filters to see the full catalog.') :
      error ? t('The catalog could not be loaded. Try again.') : t('The daily catalog refresh will add verified releases as providers publish them.');
    if (this.observer && !this.frame) this.frame = requestAnimationFrame(() => {
      this.frame = null;
      if (this.more.hidden || this.dialog.open || document.hidden || document.getElementById('movies-view').hidden) return;
      const bounds = this.more.getBoundingClientRect();
      if (bounds.top <= innerHeight + 400 && bounds.bottom >= 0) this.showMore();
    });
  }
}
