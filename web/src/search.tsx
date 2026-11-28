import type { ReactNode } from 'react';
import { t, language } from './i18n.js';
import { bytes, request } from './utils.js';
import { renderInto, requiredElement } from './render.js';
import { searchCategoryMaps, searchCategoryLabel, searchResultCategoryLabels } from './search-categories.js';
import type { ActionData, Torrent } from './types.js';

const RESULT_BATCH_SIZE = 40;
const BASE32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';

interface SearchResult {
  magnet?: string;
  torrent?: string;
  url?: string;
  name?: string;
  provider?: string;
  indexer?: string;
  size?: number;
  seeders?: number;
  leechers?: number;
  published?: string;
  categories?: number[];
}

interface SearchResponse { results: SearchResult[]; warnings?: string[]; more?: boolean }
type CategoryMaps = ReturnType<typeof searchCategoryMaps>;
type SearchCategory = CategoryMaps['categories'] extends Map<number, infer C> ? C : never;
type SearchProvider = CategoryMaps['providers'] extends Map<string, infer P> ? P : never;
interface SearchOptions { categories: SearchCategory[]; providers: SearchProvider[] }
type SearchButton = (label: string, action: string, data?: ActionData, className?: string) => ReactNode;
interface SearchFilters { providers: string[]; category: string }

function errorMessage(error: unknown): string { return error instanceof Error ? error.message : String(error); }
function record(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null; }
function isSearchResult(value: unknown): value is SearchResult {
  return record(value) &&
    ['magnet', 'torrent', 'url', 'name', 'provider', 'indexer', 'published'].every(key => value[key] == null || typeof value[key] === 'string') &&
    ['size', 'seeders', 'leechers'].every(key => value[key] == null || typeof value[key] === 'number') &&
    (value.categories == null || Array.isArray(value.categories) && value.categories.every(Number.isSafeInteger));
}
function isSearchResponse(value: unknown): value is SearchResponse {
  return record(value) && Array.isArray(value.results) && value.results.every(isSearchResult) &&
    (value.warnings == null || Array.isArray(value.warnings) && value.warnings.every(warning => typeof warning === 'string'));
}

function canonicalBTIH(value: string): string {
  const hash = value.trim();
  if (/^[a-f0-9]{40}$/i.test(hash)) return hash.toLowerCase();
  if (!/^[a-z2-7]{32}$/i.test(hash)) return hash.toLowerCase();
  let buffer = 0, bits = 0, hex = '';
  for (const character of hash.toUpperCase()) {
    buffer = (buffer << 5) | BASE32.indexOf(character);
    bits += 5;
    while (bits >= 8) {
      bits -= 8;
      hex += ((buffer >> bits) & 0xff).toString(16).padStart(2, '0');
    }
    buffer &= (1 << bits) - 1;
  }
  return hex;
}

function searchResultKeys(result: SearchResult): string[] {
  const keys: string[] = [];
  if (typeof result.magnet === 'string' && /^magnet:\?/i.test(result.magnet)) {
    const params = new URLSearchParams(result.magnet.slice(result.magnet.indexOf('?') + 1));
    for (const topic of params.getAll('xt')) {
      const normalized = topic.trim().toLowerCase();
      if (normalized.startsWith('urn:btih:')) keys.push(`hash:urn:btih:${canonicalBTIH(normalized.slice(9))}`);
      else if (normalized.startsWith('urn:btmh:')) keys.push(`hash:${normalized}`);
    }
  }
  if (typeof result.torrent === 'string' && result.torrent) keys.push(`torrent:${result.torrent}`);
  if (!keys.length && typeof result.url === 'string' && /^https?:\/\//i.test(result.url)) keys.push(`url:${result.url}`);
  if (!keys.length) {
    const size = Number.isFinite(result.size) ? result.size : 0;
    keys.push(`title:${String(result.provider || '').trim().toLowerCase()}\0${String(result.indexer || '').trim().toLowerCase()}\0${String(result.name || '').trim().toLowerCase()}\0${size}`);
  }
  return keys;
}

export function sourceTransferHashes(source: string, torrents: Record<string, Torrent>): string[] {
  const keys = new Set(searchResultKeys({ magnet: source }));
  return Object.entries(torrents).filter(([key, torrent]) => {
    const hash = (torrent.InfoHash || key).toLowerCase();
    return keys.has(`hash:urn:btih:${hash}`) || keys.has(`hash:urn:btmh:1220${hash}`);
  }).map(([hash]) => hash);
}

export function forgetRemovedSources(sources: Map<string, string[]>, previous: Record<string, Torrent>, current: Record<string, Torrent>): string[] {
  if (!Object.keys(previous).some(hash => !current[hash])) return [];
  const removed: string[] = [];
  for (const [source, hashes] of sources) {
    // URL additions lack identity; unlock them conservatively when transfers disappear.
    if (!hashes.length || hashes.every(hash => !current[hash])) {
      sources.delete(source);
      removed.push(source);
    }
  }
  return removed;
}

export class SearchView {
  readonly button: SearchButton;
  options: SearchOptions | null = null;
  optionsTask: Promise<void> | null = null;
  controller: AbortController | null = null;
  results: SearchResult[] = [];
  page = 0;
  query = '';
  filters: SearchFilters | null = null;
  categoryMaps: CategoryMaps = { categories: new Map(), providers: new Map() };
  more = false;
  loadingMore = false;
  pageError = '';
  pageMessage = '';
  visibleResults = RESULT_BATCH_SIZE;
  addedSources = new Map<string, string[]>();
  catalogContext: ActionData | null = null;
  catalogQuery = '';
  readonly form = requiredElement<HTMLFormElement>('search-form');
  readonly status = requiredElement('search-status');
  readonly list = requiredElement('search-results');
  readonly providerList = requiredElement('search-provider-list');
  readonly category = requiredElement<HTMLSelectElement>('search-category');
  readonly categoryHelp = requiredElement('search-category-help');
  readonly sort = requiredElement<HTMLSelectElement>('search-sort');
  readonly resultActions = requiredElement('search-result-actions');
  readonly showMoreButton = requiredElement<HTMLButtonElement>('search-show-more');
  readonly moreButton = requiredElement<HTMLButtonElement>('search-more');
  readonly pageStatus = requiredElement('search-page-status');

  constructor(button: SearchButton) {
    this.button = button;
    this.form.addEventListener('submit', event => { event.preventDefault(); void this.search(); });
    this.showMoreButton.addEventListener('click', () => {
      const previous = new Set(this.list.children), focus = document.activeElement === this.showMoreButton;
      this.visibleResults += RESULT_BATCH_SIZE;
      this.renderResults();
      if (focus) this.focusNewResults(previous);
    });
    this.moreButton.addEventListener('click', () => { void this.search(true); });
    this.category.addEventListener('change', () => { this.updateCategoryAvailability(); this.filtersChanged(); });
    this.sort.addEventListener('change', () => this.renderResults());
    this.providerList.addEventListener('change', () => { this.updateProviderSummary(); this.updateCategoryAvailability(); this.filtersChanged(); });
    requiredElement('search-provider-all').addEventListener('click', () => this.selectProviders(true, true));
    requiredElement('search-provider-none').addEventListener('click', () => this.selectProviders(false, true));
    requiredElement('search-provider-filter').addEventListener('input', () => this.filterProviders());
    requiredElement('search-provider-clear').addEventListener('click', () => {
      const input = requiredElement<HTMLInputElement>('search-provider-filter');
      input.value = '';
      this.filterProviders();
      input.focus();
    });
    requiredElement('search-options-retry').addEventListener('click', () => { void this.loadOptions({ refresh: true }); });
    requiredElement('search-reset').addEventListener('click', () => {
      this.category.value = '';
      this.category.dispatchEvent(new Event('custom-select-sync'));
      this.sort.value = 'provider';
      this.sort.dispatchEvent(new Event('custom-select-sync'));
      requiredElement<HTMLInputElement>('search-provider-filter').value = '';
      this.filterProviders();
      this.selectProviders(true);
    });
  }

  private setStatus(content: ReactNode, error = false): void {
    this.status.setAttribute('role', error ? 'alert' : 'status');
    renderInto(this.status, content);
  }

  loadOptions({ refresh = false } = {}): Promise<void> | null {
    if (this.optionsTask || this.options && !refresh) return this.optionsTask;
    const state = requiredElement('search-options-state'), status = requiredElement('search-options-status');
    const retry = requiredElement('search-options-retry');
    state.hidden = false; retry.hidden = true;
    status.textContent = this.options ? t('Updating category choices\u2026') : t('Loading search filters\u2026');
    this.optionsTask = (async () => {
      try {
        const data: SearchOptions = await (await request('/api/search/options', { signal: AbortSignal.timeout(10000) })).json();
        const maps = searchCategoryMaps(data);
        const options: SearchOptions = { categories: [...maps.categories.values()], providers: [...maps.providers.values()] };
        const categoryValue = this.category.value, selected = this.options ? new Set(this.selectedProviders()) : null;
        if (categoryValue && !maps.categories.has(Number(categoryValue))) {
          throw new Error(t('The selected category is no longer available. Choose All categories and retry filters.'));
        }
        this.categoryMaps = maps;
        const option = (category: SearchCategory): ReactNode =>
          <option key={category.id} value={category.id}>{searchCategoryLabel(this.categoryMaps.categories, category.id)}</option>;
        renderInto(this.category, <>
          <option value="">{t('All categories')}</option>
          <optgroup label={t('Common categories')}>{options.categories.filter(category => !category.provider).map(option)}</optgroup>
          {options.providers.map(provider => {
            const categories = options.categories.filter(category => category.provider === provider.id);
            return categories.length ? <optgroup key={provider.id} label={provider.name} data-provider={provider.id}>
              {categories.map(option)}
            </optgroup> : null;
          })}
        </>);
        this.category.value = categoryValue;
        renderInto(this.providerList, options.providers.map(provider => {
          const categories = (provider.categories || []).flatMap(id => {
            const category = this.categoryMaps.categories.get(id);
            return category ? [category] : [];
          });
          const common = categories.filter(category => !category.provider && !category.parent);
          const native = categories.filter(category => category.provider).length;
          const summary: string[] = [];
          if (common.length) summary.push(common.length > 4 ? t`${common.length} common categories` : common.map(category => t(category.name)).join(', '));
          if (native) summary.push(t`${native} provider ${native === 1 ? 'category' : 'categories'}`);
          const checked = selected ? selected.has(provider.id) : true;
          return <label key={provider.id} className="search-provider-choice" data-key={provider.id} data-name={provider.name.toLowerCase()}>
            <input type="checkbox" value={provider.id} defaultChecked={checked} aria-label={provider.name}
              ref={input => { if (input) input.checked = checked; }} />
            <span>{provider.name}<small>{summary.join(' \u00b7 ') ||
              ('categoryFiltering' in provider && provider.categoryFiltering === 'metadata' ? t('Categories appear after searching') : t('Unfiltered search'))}</small></span>
          </label>;
        }));
        this.options = options;
        this.updateProviderSummary();
        this.updateCategoryAvailability();
        this.category.dispatchEvent(new Event('custom-select-sync'));
        this.filterProviders();
        this.renderResults();
        requiredElement<HTMLFieldSetElement>('search-filters').disabled = false;
        requiredElement<HTMLButtonElement>('search-submit').disabled = false;
        state.hidden = true;
      } catch (error) {
        status.textContent = `${this.options ? t('Category list refresh failed') : t('Search filters unavailable')}: ${errorMessage(error)}`;
        retry.hidden = false;
      } finally { this.optionsTask = null; }
    })();
    return this.optionsTask;
  }

  async refreshResultCategories(): Promise<void> {
    if (this.optionsTask) await this.optionsTask;
    if (this.results.some(result => (result.categories || []).some(id => !this.categoryMaps.categories.has(id)))) {
      await this.loadOptions({ refresh: true });
    }
  }

  async searchFor(query: string, category: string | number, catalogContext: ActionData | null = null): Promise<void> {
    this.catalogContext = catalogContext;
    this.catalogQuery = query.trim();
    await this.loadOptions();
    requiredElement<HTMLInputElement>('search-query').value = query;
    this.category.value = this.categoryMaps.categories.has(Number(category)) ? String(category) : '';
    this.category.dispatchEvent(new Event('custom-select-sync'));
    this.selectProviders(true);
    await this.search();
  }

  selectedProviders(): string[] {
    return [...this.providerList.querySelectorAll<HTMLInputElement>('input:checked')].map(input => input.value);
  }

  updateProviderSummary(): void {
    const count = this.selectedProviders().length, total = this.options?.providers.length || 0;
    requiredElement('search-provider-summary').textContent =
      count === total ? t`Providers \u00b7 All ${total}` : t`Providers \u00b7 ${count} of ${total}`;
    this.filterProviders();
  }

  selectProviders(checked: boolean, shownOnly = false): void {
    for (const choice of this.providerList.querySelectorAll<HTMLElement>(':scope > .search-provider-choice')) {
      const input = choice.querySelector('input');
      if (input && (!shownOnly || !choice.hidden)) input.checked = checked;
    }
    this.updateProviderSummary();
    this.updateCategoryAvailability();
    this.filtersChanged();
  }

  updateCategoryAvailability(): void {
    const selected = new Set(this.selectedProviders());
    for (const group of this.category.querySelectorAll<HTMLOptGroupElement>('optgroup[data-provider]')) {
      group.disabled = !selected.has(group.dataset.provider || '');
    }
    const category = this.categoryMaps.categories.get(Number(this.category.value));
    const provider = category?.provider ? this.categoryMaps.providers.get(category.provider) : undefined;
    this.categoryHelp.hidden = !provider;
    this.categoryHelp.textContent = provider ? selected.has(provider.id) ?
      t`${provider.name}: ${category ? searchCategoryLabel(this.categoryMaps.categories, category.id) : ''}. Only this provider uses this category.` :
      t`Select ${provider.name} in Providers to use this category, or choose another category.` : '';
  }

  filterProviders(): void {
    const query = requiredElement<HTMLInputElement>('search-provider-filter').value.trim().toLowerCase();
    const choices = [...this.providerList.querySelectorAll<HTMLElement>(':scope > .search-provider-choice')];
    for (const choice of choices) choice.hidden = !(choice.dataset.name || '').includes(query);
    const shown = choices.filter(choice => !choice.hidden).flatMap(choice => {
      const input = choice.querySelector('input'); return input ? [input] : [];
    });
    const all = requiredElement<HTMLButtonElement>('search-provider-all'), none = requiredElement<HTMLButtonElement>('search-provider-none');
    all.textContent = query ? t('Select matches') : t('Select all');
    none.textContent = query ? t('Clear matches') : t('Clear all');
    all.disabled = shown.every(input => input.checked); none.disabled = shown.every(input => !input.checked);
    requiredElement('search-provider-clear').hidden = !query;
    const status = requiredElement('search-provider-match-status');
    const message = !query ? '' : shown.length ? t`${shown.length} of ${this.options?.providers.length || 0} providers shown.` : t('No providers match this filter.');
    if (status.textContent !== message) status.textContent = message;
    status.hidden = !query;
  }

  focusProvider(id?: string): void {
    requiredElement<HTMLDetailsElement>('search-providers').open = true;
    const choice = [...this.providerList.querySelectorAll<HTMLElement>(':scope > .search-provider-choice')]
      .find(choice => id ? choice.querySelector('input')?.value === id : !choice.hidden);
    if (choice?.hidden) {
      requiredElement<HTMLInputElement>('search-provider-filter').value = ''; this.filterProviders();
    }
    const clear = requiredElement('search-provider-clear');
    (choice?.querySelector('input') || (clear.hidden ? requiredElement('search-provider-filter') : clear)).focus();
  }

  filtersChanged(): void {
    this.controller?.abort(); this.controller = null; this.results = []; this.page = 0;
    this.more = false; this.loadingMore = false; this.pageError = ''; this.pageMessage = '';
    this.visibleResults = RESULT_BATCH_SIZE;
    this.renderResults();
    this.setStatus(this.query ? t('Filters changed. Search to apply them.') : '');
  }

  mergeResults(results: SearchResult[]): number {
    const seen = new Set(this.results.flatMap(searchResultKeys));
    let added = 0;
    for (const result of results) {
      const keys = searchResultKeys(result), duplicate = keys.some(key => seen.has(key));
      for (const key of keys) seen.add(key);
      if (duplicate) continue;
      this.results.push(result); added++;
    }
    return added;
  }

  async search(more = false): Promise<void> {
    if (!this.options || more && this.controller) return;
    const previous = new Set(this.list.children), focusMore = more && document.activeElement === this.moreButton;
    let repeatedSearch = false;
    if (!more) {
      const query = requiredElement<HTMLInputElement>('search-query').value.trim(), providers = this.selectedProviders();
      if (query.length < 2 || query.length > 200) { this.setStatus(t('Enter a search of 2-200 characters.')); return; }
      if (!providers.length) { this.setStatus(t('Select at least one provider.')); this.focusProvider(); return; }
      const category = this.categoryMaps.categories.get(Number(this.category.value));
      if (category?.provider && !providers.includes(category.provider)) {
        this.setStatus(this.categoryHelp.textContent); this.focusProvider(category.provider); return;
      }
      const filters = this.filters;
      repeatedSearch = this.query === query && filters?.category === this.category.value &&
        filters.providers.length === providers.length && providers.every(provider => filters.providers.includes(provider));
      if (query !== this.catalogQuery) this.catalogContext = null;
      this.query = query; this.filters = { providers, category: this.category.value };
      if (!repeatedSearch) {
        this.page = 0; this.results = []; this.more = false; this.visibleResults = RESULT_BATCH_SIZE; this.renderResults();
      }
    } else if (!this.more || !this.filters) return;
    const filters = this.filters;
    if (!filters) return;
    this.controller?.abort();
    const controller = new AbortController();
    this.controller = controller; this.loadingMore = more; this.pageError = ''; this.pageMessage = '';
    if (!more) this.setStatus(t('Searching\u2026'));
    this.renderResults();
    const scroll = window.scrollY, page = more ? this.page + 1 : 1;
    const params = new URLSearchParams({ q: this.query, page: String(page) });
    if (filters.providers.length !== this.options.providers.length) {
      for (const id of filters.providers) params.append('provider', id);
    }
    if (filters.category) params.append('category', filters.category);
    try {
      const data: unknown = await (await request(`/api/search?${params}`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(20000)]),
      })).json();
      if (controller !== this.controller) return;
      if (!isSearchResponse(data)) throw new Error(t('Invalid search response.'));
      const previousCount = this.results.length, added = this.mergeResults(data.results);
      if (more) this.visibleResults = Math.max(this.visibleResults, previousCount + RESULT_BATCH_SIZE);
      if (more && !added) this.pageMessage = data.more === true ?
        t('No new results on this page. You can load the next page.') : t('No new results. All pages have been loaded.');
      this.page = more || !repeatedSearch ? page : 1;
      this.more = data.more === true;
      const category = this.categoryMaps.categories.get(Number(filters.category));
      const categoryName = category ? searchCategoryLabel(this.categoryMaps.categories, category.id) : '';
      const providerName = category?.provider ? this.categoryMaps.providers.get(category.provider)?.name : undefined;
      const count = filters.providers.length;
      const scope = t`${count} provider${count === 1 ? '' : 's'} selected${categoryName ? ` \u00b7 ${providerName ? `${providerName}: ` : ''}${categoryName}` : ''}`;
      const update = repeatedSearch ? ` \u00b7 ${added ? t`${added} new` : t('No new results')}` : '';
      this.setStatus(<>{t`${this.results.length} results${update} \u00b7 ${scope}.`}
        {!!data.warnings?.length && <details className="search-notices" open={this.results.length === 0}>
          <summary>{t`Provider notices \u00b7 ${data.warnings.length}`}</summary>
          {data.warnings.map((warning, index) => <p key={index}>{warning}</p>)}
        </details>}
      </>);
      void this.refreshResultCategories();
    } catch (error) {
      if (controller === this.controller) {
        if (more) this.pageError = t`Could not load more results: ${errorMessage(error)}`;
        else this.setStatus(t`Search unavailable: ${errorMessage(error)}`, true);
      }
    } finally {
      if (controller === this.controller) {
        const focus = focusMore && this.list.getClientRects().length && Math.abs(window.scrollY - scroll) < 2 &&
          (document.activeElement === this.moreButton || document.activeElement === document.body);
        this.controller = null; this.loadingMore = false; this.renderResults();
        if (focus) {
          if (this.pageError) this.moreButton.focus({ preventScroll: true }); else this.focusNewResults(previous);
        }
      }
    }
  }

  focusNewResults(previous: Set<Element>): void {
    if (!this.list.getClientRects().length) return;
    const row = [...this.list.querySelectorAll<HTMLElement>(':scope > .row')].find(candidate => !previous.has(candidate));
    if (row) {
      row.scrollIntoView({ block: 'start', behavior: 'instant' });
      (row.querySelector<HTMLElement>('button:not(:disabled), a[href]') || row).focus({ preventScroll: true });
    } else {
      const destination = [this.showMoreButton, this.moreButton, this.pageStatus].find(control => !control.hidden) || this.status;
      if (destination === this.status || destination === this.pageStatus) destination.tabIndex = -1;
      destination.focus({ preventScroll: true });
    }
  }

  markAdded(source: string, torrents: Record<string, Torrent> = {}): void {
    this.addedSources.set(source, sourceTransferHashes(source, torrents)); this.renderResults();
  }

  updateTransfers(previous: Record<string, Torrent>, current: Record<string, Torrent>): void {
    if (forgetRemovedSources(this.addedSources, previous, current).length) this.renderResults();
  }

  renderResults(): void {
    this.list.setAttribute('aria-busy', String(!!this.controller));
    const rows = this.results.map((result, index) => ({ result, index }));
    const numeric = (value: number | undefined): number => typeof value === 'number' && Number.isFinite(value) ? value : -Infinity;
    rows.sort((a, b) => {
      if (this.sort.value === 'name') return String(a.result.name).localeCompare(String(b.result.name)) || a.index - b.index;
      if (this.sort.value === 'provider') return a.index - b.index;
      const value = (result: SearchResult): number | undefined => {
        switch (this.sort.value) {
          case 'newest': return Date.parse(result.published || '');
          case 'seeders': return result.seeders;
          case 'leechers': return result.leechers;
          case 'size': return result.size;
          default: return undefined;
        }
      };
      return numeric(value(b.result)) - numeric(value(a.result)) || a.index - b.index;
    });
    const visibleRows = rows.slice(0, this.visibleResults);
    renderInto(this.list, visibleRows.map(({ result, index }) => {
      const source = result.magnet || result.torrent;
      const metadata = [result.provider || t('Search provider')];
      if (result.indexer) metadata.push(result.indexer);
      metadata.push(...searchResultCategoryLabels(this.categoryMaps.categories, result.categories || []));
      if (typeof result.size === 'number' && result.size > 0) metadata.push(bytes(result.size));
      if (Number.isInteger(result.seeders)) metadata.push(t`${result.seeders} seeders`);
      if (Number.isInteger(result.leechers)) metadata.push(t`${result.leechers} leechers`);
      const date = Date.parse(result.published || '');
      if (Number.isFinite(date)) metadata.push(new Date(date).toLocaleDateString(language()));
      return <div key={index} className="row" data-key={String(index)} tabIndex={-1}>
        <div className="row-main">
          <span className="row-title">{result.name || t('Untitled')}</span>
          <div className="row-meta">{metadata.map((value, index) => <span key={index}>{value}</span>)}</div>
        </div>
        <div className="row-actions">
          {source && /^(magnet:\?|https?:\/\/)/i.test(source) && (this.addedSources.has(source) ? <>
            <button type="button" className="small" disabled>{t('Added')}</button>
            {this.button(t('Open Files & downloads'), 'view-transfers', {}, 'small primary')}
          </> : <>
            {this.button(this.catalogContext?.['another-version'] ? t('Download another version') : t('Add torrent'), 'search-add', { source, ...(this.catalogContext || {}) }, 'small primary')}
            {this.button(t('Choose files'), 'search-review', { source, ...(this.catalogContext || {}) }, 'small secondary')}
          </>)}
          {result.url && /^https?:\/\//i.test(result.url) &&
            <a className="button small secondary" href={result.url} target="_blank" rel="noopener noreferrer">{t('View source')}</a>}
        </div>
      </div>;
    }));
    const remaining = rows.length - visibleRows.length;
    this.showMoreButton.hidden = remaining === 0;
    this.showMoreButton.textContent = remaining ? t`Show ${Math.min(RESULT_BATCH_SIZE, remaining)} more` : t('Show more results');
    this.moreButton.hidden = !this.more || remaining > 0;
    this.moreButton.disabled = !!this.controller;
    this.moreButton.textContent = this.loadingMore ? t('Loading\u2026') : this.pageError ? t('Retry loading more') : t('Load more results');
    this.pageStatus.hidden = !this.loadingMore && !this.pageError && !this.pageMessage;
    this.pageStatus.setAttribute('role', this.pageError ? 'alert' : 'status');
    this.pageStatus.textContent = this.loadingMore ? t('Loading more results\u2026') : this.pageError || this.pageMessage;
    this.resultActions.hidden = this.showMoreButton.hidden && this.moreButton.hidden && this.pageStatus.hidden;
  }
}
