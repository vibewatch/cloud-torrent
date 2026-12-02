import type { ButtonHTMLAttributes, ReactNode } from 'react';
import { t, language } from './i18n.js';
import { actionIcon } from './icons.js';
import { bytes, isDirectHTTPSourceUrl, request } from './utils.js';
import { renderInto, requiredElement } from './render.js';
import { searchCategoryMaps, searchCategoryLabel, searchResultCategoryLabels } from './search-categories.js';
import type { ActionData, Torrent } from './types.js';

const RESULT_BATCH_SIZE = 40;
const BASE32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';

interface SearchResult {
  magnet?: string;
  ed2k?: string;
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
interface SearchOptions { categories: SearchCategory[]; providers: SearchProvider[]; healthyTrackers?: number }
type SearchButton = (label: ReactNode, action: string, data?: ActionData, className?: string, props?: ButtonHTMLAttributes<HTMLButtonElement>) => ReactNode;
interface SearchFilters { providers: string[]; category: string }
type SearchDomainPreset = '' | 'all' | 'video' | 'archive' | 'games' | 'anime' | 'software';

const DOMAIN_FALLBACK_CATEGORIES: Record<Exclude<SearchDomainPreset, '' | 'all'>, number[]> = {
  video: [2000, 5000, 9000],
  archive: [7000, 8000, 11000, 12000],
  games: [1000],
  anime: [5070],
  software: [4000],
};

function domainDisplayLabel(domain: string): string {
  switch (domain) {
    case 'video': return t('Film & TV');
    case 'archive': return t('Books & Archives');
    case 'games': return t('Games');
    case 'anime': return t('Anime');
    case 'software': return t('Software & OS');
    default: return '';
  }
}

function providerMatchesDomain(provider: SearchProvider, domain: Exclude<SearchDomainPreset, '' | 'all'>): boolean {
  if (Array.isArray(provider.domains) && provider.domains.length) return provider.domains.includes(domain);
  const categories = provider.categories || [];
  return DOMAIN_FALLBACK_CATEGORIES[domain].some(id => categories.includes(id));
}

function errorMessage(error: unknown): string { return error instanceof Error ? error.message : String(error); }
function record(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null; }
function isSearchResult(value: unknown): value is SearchResult {
  return record(value) &&
    ['magnet', 'ed2k', 'torrent', 'url', 'name', 'provider', 'indexer', 'published'].every(key => value[key] == null || typeof value[key] === 'string') &&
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

function sha1HexASCII(input: string): string {
  const bytes = new TextEncoder().encode(input);
  const bitLen = bytes.length * 8;
  const totalLen = ((bytes.length + 9 + 63) >> 6) << 6;
  const padded = new Uint8Array(totalLen);
  padded.set(bytes);
  padded[bytes.length] = 0x80;
  const view = new DataView(padded.buffer);
  view.setUint32(totalLen - 8, Math.floor(bitLen / 0x100000000), false);
  view.setUint32(totalLen - 4, bitLen >>> 0, false);
  let h0 = 0x67452301, h1 = 0xefcdab89, h2 = 0x98badcfe, h3 = 0x10325476, h4 = 0xc3d2e1f0;
  const w = new Uint32Array(80);
  const rotl = (x: number, n: number) => ((x << n) | (x >>> (32 - n))) >>> 0;
  for (let offset = 0; offset < totalLen; offset += 64) {
    for (let i = 0; i < 16; i++) w[i] = view.getUint32(offset + i * 4, false);
    for (let i = 16; i < 80; i++) w[i] = rotl(w[i - 3] ^ w[i - 8] ^ w[i - 14] ^ w[i - 16], 1);
    let a = h0, b = h1, c = h2, d = h3, e = h4;
    for (let i = 0; i < 80; i++) {
      const f = i < 20 ? ((b & c) | (~b & d)) : i < 40 ? (b ^ c ^ d) : i < 60 ? ((b & c) | (b & d) | (c & d)) : (b ^ c ^ d);
      const k = i < 20 ? 0x5a827999 : i < 40 ? 0x6ed9eba1 : i < 60 ? 0x8f1bbcdc : 0xca62c1d6;
      const temp = (rotl(a, 5) + (f >>> 0) + e + k + w[i]) >>> 0;
      e = d; d = c; c = rotl(b, 30); b = a; a = temp;
    }
    h0 = (h0 + a) >>> 0; h1 = (h1 + b) >>> 0; h2 = (h2 + c) >>> 0; h3 = (h3 + d) >>> 0; h4 = (h4 + e) >>> 0;
  }
  return [h0, h1, h2, h3, h4].map(v => v.toString(16).padStart(8, '0')).join('');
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
  if (typeof result.ed2k === 'string' && /^ed2k:\/\//i.test(result.ed2k)) {
    const match = result.ed2k.match(/^ed2k:\/\/\|file\|[^|]+\|(\d+)\|([0-9a-f]{32})\|/i);
    if (match) keys.push(`ed2k:${match[2].toLowerCase()}:${match[1]}`);
    else keys.push(`ed2k:${result.ed2k.toLowerCase()}`);
  }
  if (typeof result.torrent === 'string' && result.torrent) keys.push(`torrent:${result.torrent}`);
  if (!keys.length && typeof result.url === 'string' && /^https?:\/\//i.test(result.url)) keys.push(`url:${result.url}`);
  if (!keys.length) {
    const size = Number.isFinite(result.size) ? result.size : 0;
    keys.push(`title:${String(result.provider || '').trim().toLowerCase()}\0${String(result.indexer || '').trim().toLowerCase()}\0${String(result.name || '').trim().toLowerCase()}\0${size}`);
  }
  return keys;
}

export function sourceTransferHashes(source: string, torrents: Record<string, Torrent>, knownHashes: string[] = []): string[] {
  const known = knownHashes.map(hash => hash.trim().toLowerCase()).filter(Boolean);
  if (known.length) {
    const matched = Object.entries(torrents)
      .filter(([key, torrent]) => known.includes((torrent.InfoHash || key).toLowerCase()))
      .map(([hash]) => hash);
    if (matched.length) return matched;
  }
  const ed2kMatch = source.match(/^ed2k:\/\/\|file\|([^|]+)\|(\d+)\|([0-9a-f]{32})\|/i);
  if (ed2kMatch) {
    const md4Hex = ed2kMatch[3].toLowerCase();
    const sizeStr = String(Number(ed2kMatch[2]));
    const canonicalID = sha1HexASCII(`ed2k-file\0${md4Hex}\0${sizeStr}`);
    const legacyHash = `ed2k-${md4Hex}`;
    const byHash = Object.entries(torrents).filter(([key, torrent]) => {
      const id = (torrent.InfoHash || key).toLowerCase();
      return id === canonicalID || id === legacyHash;
    }).map(([hash]) => hash);
    if (byHash.length) return byHash;
    let expectedName = ed2kMatch[1];
    try { expectedName = decodeURIComponent(expectedName); } catch { /* keep raw */ }
    const expectedBase = expectedName.split(/[\\/]/).pop() || expectedName;
    const expectedSize = Number(ed2kMatch[2]);
    return Object.entries(torrents).filter(([, torrent]) =>
      torrent.Protocol === 'ed2k' && Number(torrent.Size) === expectedSize &&
      (!torrent.Name || torrent.Name === expectedName || torrent.Name === expectedBase)).map(([hash]) => hash);
  }
  if (/^https?:\/\//i.test(source)) {
    try {
      const parsed = new URL(source.trim());
      parsed.hash = '';
      const canonicalHTTPID = sha1HexASCII(`http-file\0${parsed.toString()}`);
      const byHTTPID = Object.entries(torrents).filter(([key, torrent]) =>
        (torrent.InfoHash || key).toLowerCase() === canonicalHTTPID).map(([hash]) => hash);
      if (byHTTPID.length) return byHTTPID;
      const rawLeaf = parsed.pathname.split('/').filter(Boolean).pop() || '';
      const decodedLeaf = decodeURIComponent(rawLeaf);
      if (decodedLeaf && !/\.torrent$/i.test(decodedLeaf)) {
        const httpMatches = Object.entries(torrents).filter(([, torrent]) =>
          torrent.Protocol === 'http' && torrent.Name === decodedLeaf).map(([hash]) => hash);
        if (httpMatches.length === 1) return httpMatches;
      }
    } catch { /* ignore malformed URL */ }
  }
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
  activeDomain: SearchDomainPreset = 'all';
  probing = false;
  readonly form = requiredElement<HTMLFormElement>('search-form');
  readonly status = requiredElement('search-status');
  readonly list = requiredElement('search-results');
  readonly providerList = requiredElement('search-provider-list');
  readonly domainSwitch = requiredElement('search-domain-switch');
  readonly healthSummary = requiredElement('search-health-summary');
  readonly probeButton = requiredElement<HTMLButtonElement>('search-provider-probe');
  readonly healthyButton = requiredElement<HTMLButtonElement>('search-provider-healthy');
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
    this.domainSwitch.addEventListener('click', event => {
      const target = (event.target as Element | null)?.closest<HTMLButtonElement>('button[data-search-domain]');
      const domain = target?.dataset.searchDomain as SearchDomainPreset | undefined;
      if (domain) this.applyDomainPreset(domain);
    });
    this.category.addEventListener('change', () => { this.syncDomainButtons(); this.updateCategoryAvailability(); this.filtersChanged(); });
    this.sort.addEventListener('change', () => this.renderResults());
    this.providerList.addEventListener('change', () => { this.syncDomainButtons(); this.updateProviderSummary(); this.updateCategoryAvailability(); this.filtersChanged(); });
    requiredElement('search-provider-all').addEventListener('click', () => this.selectProviders(true, true));
    requiredElement('search-provider-none').addEventListener('click', () => this.selectProviders(false, true));
    this.healthyButton.addEventListener('click', () => { void this.selectHealthyProviders(); });
    this.probeButton.addEventListener('click', () => { void this.probeProviders(); });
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
      this.setActiveDomain('all');
      this.selectProviders(true);
    });
  }

  private setStatus(content: ReactNode, error = false): void {
    this.status.setAttribute('role', error ? 'alert' : 'status');
    renderInto(this.status, content);
  }

  private setActiveDomain(domain: SearchDomainPreset): void {
    this.activeDomain = domain;
    for (const button of this.domainSwitch.querySelectorAll<HTMLButtonElement>('button[data-search-domain]')) {
      const active = button.dataset.searchDomain === domain;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', active ? 'true' : 'false');
    }
  }

  private syncDomainButtons(): void {
    const total = this.options?.providers.length || 0;
    const allChecked = total > 0 && this.selectedProviders().length === total && !this.category.value;
    this.setActiveDomain(allChecked ? 'all' : '');
  }

  applyDomainPreset(domain: SearchDomainPreset): void {
    if (!this.options || !domain) return;
    if (domain === 'all') {
      this.category.value = '';
      this.category.dispatchEvent(new Event('custom-select-sync'));
      this.setActiveDomain('all');
      this.selectProviders(true);
      return;
    }
    const matching = this.options.providers.filter(provider => providerMatchesDomain(provider, domain));
    const healthyMatching = matching.filter(provider => provider.status !== 'unavailable');
    const chosen = new Set((healthyMatching.length ? healthyMatching : matching.length ? matching : this.options.providers).map(provider => provider.id));
    for (const choice of this.providerList.querySelectorAll<HTMLElement>(':scope > .search-provider-choice')) {
      const input = choice.querySelector('input');
      if (input) input.checked = chosen.has(input.value);
    }
    let nextCategory = '';
    if (domain === 'video') {
      if (this.categoryMaps.categories.has(9000)) nextCategory = '9000';
      else if (this.categoryMaps.categories.has(2000) && !this.categoryMaps.categories.has(5000)) nextCategory = '2000';
    } else if (domain === 'anime' && this.categoryMaps.categories.has(5070)) {
      nextCategory = '5070';
    } else if (domain === 'software' && this.categoryMaps.categories.has(4000)) {
      nextCategory = '4000';
    }
    this.category.value = nextCategory;
    this.category.dispatchEvent(new Event('custom-select-sync'));
    this.setActiveDomain(domain);
    this.updateProviderSummary();
    this.updateCategoryAvailability();
    this.filtersChanged();
  }

  private renderProviderHealthBadge(provider: SearchProvider): ReactNode {
    const status = provider.status || '';
    const hasWeight = typeof provider.weight === 'number' && provider.weight > 0;
    if (!status && !hasWeight) return null;
    const weightPart = hasWeight ? ` \u00b7 ${t`W${Math.round(provider.weight!)}`}` : '';
    const latencyPart = typeof provider.latencyMs === 'number' && provider.latencyMs > 0 ? ` \u00b7 ${Math.round(provider.latencyMs)} ms` : '';
    if (status === 'healthy') {
      return <span className="search-provider-health healthy">{`${t('Healthy')}${weightPart}${latencyPart}`}</span>;
    }
    if (status === 'degraded') {
      return <span className="search-provider-health degraded">{`${t('Slow')}${weightPart}${latencyPart}`}</span>;
    }
    if (status === 'unavailable') {
      return <span className="search-provider-health unavailable">{t('Unavailable')}</span>;
    }
    return hasWeight ? <span className="search-provider-health untested">{t`Weight ${Math.round(provider.weight!)}`}</span> : null;
  }

  private updateHealthSummary(): void {
    if (!this.options) {
      this.healthSummary.hidden = true;
      this.healthSummary.textContent = '';
      return;
    }
    let healthy = 0, slow = 0, unavailable = 0;
    for (const provider of this.options.providers) {
      if (provider.status === 'healthy') healthy++;
      else if (provider.status === 'degraded') slow++;
      else if (provider.status === 'unavailable') unavailable++;
    }
    const tested = healthy + slow + unavailable;
    const trackers = this.options.healthyTrackers || 0;
    const parts: string[] = [];
    if (tested > 0) {
      parts.push(t`${healthy} healthy`);
      if (slow > 0) parts.push(t`${slow} slow`);
      if (unavailable > 0) parts.push(t`${unavailable} unavailable`);
    }
    if (trackers > 0) parts.push(t`${trackers} fast trackers active`);
    this.healthSummary.textContent = parts.join(' \u00b7 ');
    this.healthSummary.hidden = parts.length === 0;
  }

  private applyLoadedOptions(data: SearchOptions, { selectHealthy = false }: { selectHealthy?: boolean } = {}): void {
    const maps = searchCategoryMaps(data);
    const options: SearchOptions = {
      categories: [...maps.categories.values()],
      providers: [...maps.providers.values()],
      healthyTrackers: typeof data.healthyTrackers === 'number' ? data.healthyTrackers : undefined,
    };
    const categoryValue = this.category.value;
    const previousKnown = this.options ? new Set(this.options.providers.map(p => p.id)) : null;
    const previousSelected = this.options ? new Set(this.selectedProviders()) : null;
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
    const reachableIds = selectHealthy ? new Set(options.providers.filter(p => p.status !== 'unavailable').map(p => p.id)) : null;
    renderInto(this.providerList, options.providers.map(provider => {
      const categories = (provider.categories || []).flatMap(id => {
        const category = this.categoryMaps.categories.get(id);
        return category ? [category] : [];
      });
      const common = categories.filter(category => !category.provider && !category.parent);
      const native = categories.filter(category => category.provider).length;
      const summary: string[] = [];
      const domains = (provider.domains || []).map(domainDisplayLabel).filter(Boolean);
      if (domains.length) summary.push(domains.slice(0, 3).join(', '));
      if (provider.preferredHost) summary.push(provider.preferredHost);
      if (common.length) summary.push(common.length > 4 ? t`${common.length} common categories` : common.map(category => t(category.name)).join(', '));
      if (native) summary.push(t`${native} provider ${native === 1 ? 'category' : 'categories'}`);
      const checked = reachableIds && reachableIds.size > 0 ? reachableIds.has(provider.id) :
        previousSelected ? (previousKnown?.has(provider.id) ? previousSelected.has(provider.id) : previousSelected.size > 0) : true;
      return <label key={provider.id} className="search-provider-choice" data-key={provider.id} data-name={provider.name.toLowerCase()} data-status={provider.status || 'untested'}>
        <input type="checkbox" value={provider.id} defaultChecked={checked} aria-label={provider.name}
          ref={input => { if (input) input.checked = checked; }} />
        <span>
          <span className="search-provider-head">
            <span className="search-provider-name">{provider.name}</span>
            {this.renderProviderHealthBadge(provider)}
          </span>
          <small>{summary.join(' \u00b7 ') ||
            ('categoryFiltering' in provider && provider.categoryFiltering === 'metadata' ? t('Categories appear after searching') : t('Unfiltered search'))}</small>
        </span>
      </label>;
    }));
    this.options = options;
    this.updateProviderSummary();
    this.updateHealthSummary();
    this.updateCategoryAvailability();
    this.syncDomainButtons();
    this.category.dispatchEvent(new Event('custom-select-sync'));
    this.filterProviders();
    this.renderResults();
  }

  async selectHealthyProviders(): Promise<void> {
    if (!this.options || this.probing) return;
    const hasHealthData = this.options.providers.some(provider => provider.status && provider.status !== 'untested');
    if (!hasHealthData) {
      await this.probeProviders({ selectHealthy: true });
      return;
    }
    const reachable = new Set(this.options.providers.filter(provider => provider.status !== 'unavailable').map(provider => provider.id));
    if (!reachable.size) {
      this.setStatus(t('No healthy servers are currently reachable. Try Test servers again.'));
      return;
    }
    for (const choice of this.providerList.querySelectorAll<HTMLElement>(':scope > .search-provider-choice')) {
      const input = choice.querySelector('input');
      if (input) input.checked = reachable.has(input.value);
    }
    this.syncDomainButtons();
    this.updateProviderSummary();
    this.updateCategoryAvailability();
    this.filtersChanged();
  }

  async probeProviders({ selectHealthy = false }: { selectHealthy?: boolean } = {}): Promise<void> {
    if (this.probing) return;
    this.probing = true;
    this.probeButton.disabled = true;
    this.healthyButton.disabled = true;
    this.probeButton.textContent = t('Testing\u2026');
    this.healthSummary.hidden = false;
    this.healthSummary.textContent = t('Testing BT server connectivity and latency\u2026');
    try {
      const data: SearchOptions = await (await request('/api/search/probe', {
        method: 'POST',
        signal: AbortSignal.timeout(40000),
      })).json();
      this.applyLoadedOptions(data, { selectHealthy });
      const healthyCount = (this.options?.providers || []).filter(p => p.status === 'healthy' || p.status === 'degraded').length;
      const total = this.options?.providers.length || 0;
      const trackers = this.options?.healthyTrackers || 0;
      const trackerNote = trackers > 0 ? ` \u00b7 ${t`${trackers} fast trackers active`}` : '';
      this.setStatus(t`Tested ${total} servers \u00b7 ${healthyCount} reachable${trackerNote}.`);
    } catch (error) {
      this.updateHealthSummary();
      this.setStatus(t`Server health check failed: ${errorMessage(error)}`, true);
    } finally {
      this.probing = false;
      this.probeButton.disabled = false;
      this.healthyButton.disabled = false;
      this.probeButton.textContent = t('Test servers');
    }
  }

  private optionsStale = false;

  invalidateOptions(): void {
    if (!this.options && !this.optionsTask) return;
    this.optionsStale = true;
    const discoverView = document.getElementById('discover-view');
    if (discoverView && !discoverView.hidden) void this.loadOptions({ refresh: true });
  }

  loadOptions({ refresh = false } = {}): Promise<void> | null {
    const shouldRefresh = refresh || this.optionsStale;
    if (this.optionsTask || this.options && !shouldRefresh) return this.optionsTask;
    const state = requiredElement('search-options-state'), status = requiredElement('search-options-status');
    const retry = requiredElement('search-options-retry');
    state.hidden = false; retry.hidden = true;
    status.textContent = this.options ? t('Updating category choices\u2026') : t('Loading search filters\u2026');
    this.optionsTask = (async () => {
      try {
        const data: SearchOptions = await (await request('/api/search/options', { signal: AbortSignal.timeout(10000) })).json();
        this.optionsStale = false;
        this.applyLoadedOptions(data);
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
    this.syncDomainButtons();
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

  markAdded(source: string, torrents: Record<string, Torrent> = {}, knownHashes: string[] = []): void {
    this.addedSources.set(source, sourceTransferHashes(source, torrents, knownHashes)); this.renderResults();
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
      const source = result.magnet || result.ed2k || result.torrent;
      const isDirectHTTP = !result.magnet && !result.ed2k && isDirectHTTPSourceUrl(result.torrent);
      const metadata = [result.provider || t('Search provider')];
      if (result.ed2k && !result.magnet && !/ed2k/i.test(result.provider || '')) metadata.push('eD2K');
      else if (isDirectHTTP && !/\bhttp\b/i.test(result.provider || '')) metadata.push('HTTP');
      if (result.indexer) metadata.push(result.indexer);
      metadata.push(...searchResultCategoryLabels(this.categoryMaps.categories, result.categories || []));
      if (typeof result.size === 'number' && result.size > 0) metadata.push(bytes(result.size));
      if (Number.isInteger(result.seeders) && (!isDirectHTTP || (result.seeders ?? 0) > 0)) metadata.push(t`${result.seeders} seeders`);
      if (Number.isInteger(result.leechers) && (!isDirectHTTP || (result.leechers ?? 0) > 0)) metadata.push(t`${result.leechers} leechers`);
      const date = Date.parse(result.published || '');
      if (Number.isFinite(date)) metadata.push(new Date(date).toLocaleDateString(language()));
      return <div key={index} className="row" data-key={String(index)} tabIndex={-1}>
        <div className="row-main">
          <span className="row-title">{result.name || t('Untitled')}</span>
          <div className="row-meta">{metadata.map((value, index) => <span key={index}>{value}</span>)}</div>
        </div>
        <div className="row-actions">
          {source && /^(magnet:\?|ed2k:\/\/|https?:\/\/)/i.test(source) && (this.addedSources.has(source) ? <>
            <button type="button" className="row-action-icon" disabled aria-label={t('Added')} title={t('Added')}>{actionIcon('check')}</button>
            {this.button(actionIcon('folder'), 'view-transfers', {}, 'row-action-icon primary', { 'aria-label': t('Open Files & downloads'), title: t('Open Files & downloads') })}
          </> : <>
            {this.button(actionIcon('download'), 'search-add', { source, ...(this.catalogContext || {}) }, 'row-action-icon primary', {
              'aria-label': this.catalogContext?.['another-version'] ? t('Download another version') : t('Add torrent'),
              title: this.catalogContext?.['another-version'] ? t('Download another version') : t('Add torrent'),
            })}
            {this.button(actionIcon('checklist'), 'search-review', { source, ...(this.catalogContext || {}) }, 'row-action-icon', {
              'aria-label': t('Choose files'),
              title: t('Choose files'),
            })}
          </>)}
          {result.url && /^https?:\/\//i.test(result.url) &&
            <a className="row-action-icon" href={result.url} target="_blank" rel="noopener noreferrer" aria-label={t('View source')} title={t('View source')}>{actionIcon('external')}</a>}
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
