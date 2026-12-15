import type { ButtonHTMLAttributes, ReactNode } from 'react';
import { t, language } from './i18n.js';
import { actionIcon } from './icons.js';
import { bytes, isDirectHTTPSourceUrl, request } from './utils.js';
import { renderInto, requiredElement } from './render.js';
import { searchCategoryMaps, searchCategoryLabel, searchResultCategoryLabels } from './search-categories.js';
import { EmptyState, SkeletonRows } from './ui-primitives.js';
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
  protocol?: string;
  protocols?: string[];
  size?: number;
  seeders?: number;
  leechers?: number;
  sources?: number;
  completeSources?: number;
  published?: string;
  categories?: number[];
}

interface SearchResponse { results: SearchResult[]; warnings?: string[]; more?: boolean }
type CategoryMaps = ReturnType<typeof searchCategoryMaps>;
type SearchCategory = CategoryMaps['categories'] extends Map<number, infer C> ? C : never;
type SearchProvider = CategoryMaps['providers'] extends Map<string, infer P> ? P : never;
interface SearchOptions {
  categories: SearchCategory[];
  providers: SearchProvider[];
  healthyTrackers?: number;
  kadContacts?: number;
  kadVerifiedContacts?: number;
  ed2kServers?: number;
}
type SearchButton = (label: ReactNode, action: string, data?: ActionData, className?: string, props?: ButtonHTMLAttributes<HTMLButtonElement>) => ReactNode;
interface SearchFilters { providers: string[]; category: string }
type SearchDomainPreset = '' | 'all' | 'video' | 'archive' | 'games' | 'anime' | 'software';
type SearchProtocolPreset = '' | 'all' | 'bt' | 'p2p';
type ResultProtocolFilter = 'all' | 'bt' | 'p2p';
type ResultSizeFilter = 'all' | 'under500m' | 'over500m' | 'over1g' | 'over5g';

const MB = 1024 * 1024;
const GB = 1024 * MB;

function matchesResultSize(size: number | undefined, filter: ResultSizeFilter): boolean {
  if (filter === 'all') return true;
  if (typeof size !== 'number' || !Number.isFinite(size) || size <= 0) return false;
  switch (filter) {
    case 'under500m': return size < 500 * MB;
    case 'over500m': return size >= 500 * MB;
    case 'over1g': return size >= GB;
    case 'over5g': return size >= 5 * GB;
  }
}

function providerProtocol(provider: SearchProvider): 'bt' | 'ed2k' | 'kad' {
  const proto = (provider.protocol || '').toLowerCase();
  if (proto === 'ed2k' || proto === 'kad' || proto === 'bt') return proto;
  if (provider.id === 'kad') return 'kad';
  if (provider.id === 'ed2k') return 'ed2k';
  return 'bt';
}

function isP2PProvider(provider: SearchProvider): boolean {
  const proto = providerProtocol(provider);
  return proto === 'ed2k' || proto === 'kad';
}

function resultProtocols(result: SearchResult, isDirectHTTP: boolean): string[] {
  const set = new Set<string>();
  for (const proto of result.protocols || []) {
    const clean = proto.trim().toLowerCase();
    if (clean) set.add(clean);
  }
  if (result.protocol) set.add(result.protocol.trim().toLowerCase());
  if (!set.size) {
    if (result.ed2k && !result.magnet) set.add(result.provider?.toLowerCase().includes('kad') ? 'kad' : 'ed2k');
    else if (isDirectHTTP) set.add('http');
    else set.add('bt');
  }
  const ordered: string[] = [];
  for (const proto of ['ed2k', 'kad', 'bt', 'http']) {
    if (set.has(proto)) ordered.push(proto);
  }
  return ordered.length ? ordered : ['bt'];
}

function isP2PResult(result: SearchResult): boolean {
  if (result.ed2k && !result.magnet) return true;
  if (result.protocol === 'ed2k' || result.protocol === 'kad') return true;
  return (result.protocols || []).some(p => p === 'ed2k' || p === 'kad');
}

function protocolBadge(protocols: string[]): { label: string; className: string } {
  const hasED2K = protocols.includes('ed2k');
  const hasKAD = protocols.includes('kad');
  if (hasED2K && hasKAD) return { label: 'eD2K \u00b7 KAD', className: 'search-proto-badge p2p-merged' };
  if (hasKAD) return { label: 'KAD', className: 'search-proto-badge kad' };
  if (hasED2K) return { label: 'eD2K', className: 'search-proto-badge ed2k' };
  if (protocols.includes('http')) return { label: 'HTTP', className: 'search-proto-badge http' };
  return { label: 'BT', className: 'search-proto-badge bt' };
}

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
    ['magnet', 'ed2k', 'torrent', 'url', 'name', 'provider', 'indexer', 'protocol', 'published'].every(key => value[key] == null || typeof value[key] === 'string') &&
    ['size', 'seeders', 'leechers', 'sources', 'completeSources'].every(key => value[key] == null || typeof value[key] === 'number') &&
    (value.protocols == null || Array.isArray(value.protocols) && value.protocols.every(proto => typeof proto === 'string')) &&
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
    const byHash = Object.entries(torrents).filter(([key, torrent]) =>
      (torrent.InfoHash || key).toLowerCase() === canonicalID).map(([hash]) => hash);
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
  activeProtocol: SearchProtocolPreset = 'all';
  resultProtocolFilter: ResultProtocolFilter = 'all';
  resultSizeFilter: ResultSizeFilter = 'all';
  resultRefineQuery = '';
  recentSearches: string[] = [];
  copiedSource = '';
  private copiedTimer = 0;
  subscribing = false;
  subscribedQueries = new Set<string>();
  probing = false;
  readonly form = requiredElement<HTMLFormElement>('search-form');
  readonly status = requiredElement('search-status');
  readonly historyBar = requiredElement('search-history-bar');
  readonly resultProtocolBar = requiredElement('search-result-protocol-bar');
  readonly resultSizeBar = requiredElement('search-result-size-bar');
  readonly resultRefineField = requiredElement('search-result-refine-field');
  readonly resultRefineInput = requiredElement<HTMLInputElement>('search-result-refine');
  readonly subscribeButton = requiredElement<HTMLButtonElement>('search-subscribe');
  readonly activeChips = requiredElement('search-active-chips');
  readonly list = requiredElement('search-results');
  readonly providerList = requiredElement('search-provider-list');
  readonly protocolSwitch = requiredElement('search-protocol-switch');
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
    requiredElement<HTMLInputElement>('search-query').addEventListener('input', () => {
      if (this.status.getAttribute('role') === 'alert' || (!this.results.length && !this.controller)) {
        this.setStatus('');
      }
    });
    this.loadRecentSearches();
    this.historyBar.addEventListener('click', event => {
      const clearBtn = (event.target as Element | null)?.closest<HTMLButtonElement>('[data-clear-history]');
      if (clearBtn) {
        this.recentSearches = [];
        try { localStorage.removeItem('cloud-torrent:search-history:v1'); } catch { /* ignore */ }
        this.renderHistory();
        return;
      }
      const chip = (event.target as Element | null)?.closest<HTMLButtonElement>('[data-history-query]');
      if (chip?.dataset.historyQuery) {
        requiredElement<HTMLInputElement>('search-query').value = chip.dataset.historyQuery;
        void this.search();
      }
    });
    this.resultRefineInput.addEventListener('input', () => {
      this.resultRefineQuery = this.resultRefineInput.value.trim().toLowerCase();
      this.visibleResults = RESULT_BATCH_SIZE;
      this.renderResults();
    });
    this.showMoreButton.addEventListener('click', () => {
      const previous = new Set(this.list.children), focus = document.activeElement === this.showMoreButton;
      this.visibleResults += RESULT_BATCH_SIZE;
      this.renderResults();
      if (focus) this.focusNewResults(previous);
    });
    this.moreButton.addEventListener('click', () => { void this.search(true); });
    this.protocolSwitch.addEventListener('click', event => {
      const target = (event.target as Element | null)?.closest<HTMLButtonElement>('button[data-search-protocol]');
      const protocol = target?.dataset.searchProtocol as SearchProtocolPreset | undefined;
      if (protocol) this.applyProtocolPreset(protocol);
    });
    this.resultProtocolBar.addEventListener('click', event => {
      const target = (event.target as Element | null)?.closest<HTMLButtonElement>('button[data-result-protocol]');
      const filter = target?.dataset.resultProtocol as ResultProtocolFilter | undefined;
      if (!filter || filter === this.resultProtocolFilter) return;
      if (this.canFilterProtocolLocally(filter)) {
        this.applyProtocolSelectionUI(filter);
      }
      this.resultProtocolFilter = filter;
      this.visibleResults = RESULT_BATCH_SIZE;
      this.renderResults();
    });
    this.resultSizeBar.addEventListener('click', event => {
      const target = (event.target as Element | null)?.closest<HTMLButtonElement>('button[data-result-size]');
      const filter = target?.dataset.resultSize as ResultSizeFilter | undefined;
      if (!filter || filter === this.resultSizeFilter) return;
      this.resultSizeFilter = filter;
      this.visibleResults = RESULT_BATCH_SIZE;
      this.renderResults();
    });
    this.subscribeButton.addEventListener('click', () => { void this.subscribeCurrentSearch(); });
    this.activeChips.addEventListener('click', event => {
      const btn = (event.target as Element | null)?.closest<HTMLButtonElement>('[data-search-chip]');
      const kind = btn?.dataset.searchChip;
      if (!kind) return;
      if (kind === 'reset') {
        requiredElement('search-reset').click();
        this.resultRefineQuery = '';
        this.resultRefineInput.value = '';
        this.renderResults();
      } else if (kind === 'protocol') {
        this.applyProtocolPreset('all');
      } else if (kind === 'domain') {
        this.applyDomainPreset('all');
      } else if (kind === 'category') {
        this.category.value = '';
        this.category.dispatchEvent(new Event('custom-select-sync'));
        this.updateCategoryAvailability();
        this.filtersChanged();
      } else if (kind === 'sort') {
        this.sort.value = 'provider';
        this.sort.dispatchEvent(new Event('custom-select-sync'));
        this.renderResults();
      } else if (kind === 'size') {
        this.resultSizeFilter = 'all';
        this.visibleResults = RESULT_BATCH_SIZE;
        this.renderResults();
      } else if (kind === 'refine') {
        this.resultRefineQuery = '';
        this.resultRefineInput.value = '';
        this.visibleResults = RESULT_BATCH_SIZE;
        this.renderResults();
      }
    });
    this.list.addEventListener('click', event => {
      const copyBtn = (event.target as Element | null)?.closest<HTMLButtonElement>('button[data-copy-source]');
      const source = copyBtn?.dataset.copySource;
      if (!source) return;
      void (async () => {
        try {
          if (navigator.clipboard?.writeText) {
            await navigator.clipboard.writeText(source);
          } else {
            const ta = document.createElement('textarea');
            ta.value = source;
            ta.style.position = 'fixed';
            ta.style.opacity = '0';
            document.body.append(ta);
            ta.select();
            document.execCommand('copy');
            ta.remove();
          }
          this.copiedSource = source;
          window.clearTimeout(this.copiedTimer);
          this.copiedTimer = window.setTimeout(() => {
            if (this.copiedSource === source) {
              this.copiedSource = '';
              this.renderResults();
            }
          }, 1800);
          this.renderResults();
        } catch {
          this.setStatus(t('Could not copy link to clipboard.'), true);
        }
      })();
    });
    this.domainSwitch.addEventListener('click', event => {
      const target = (event.target as Element | null)?.closest<HTMLButtonElement>('button[data-search-domain]');
      const domain = target?.dataset.searchDomain as SearchDomainPreset | undefined;
      if (domain) this.applyDomainPreset(domain);
    });
    this.category.addEventListener('change', () => { this.syncDomainButtons(); this.syncProtocolButtons(); this.updateCategoryAvailability(); this.filtersChanged(); });
    this.sort.addEventListener('change', () => this.renderResults());
    this.providerList.addEventListener('change', () => { this.syncDomainButtons(); this.syncProtocolButtons(); this.updateProviderSummary(); this.updateCategoryAvailability(); this.filtersChanged(); });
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
      this.setActiveProtocol('all');
      this.resultProtocolFilter = 'all';
      this.resultSizeFilter = 'all';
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

  private setActiveProtocol(protocol: SearchProtocolPreset): void {
    this.activeProtocol = protocol;
    for (const button of this.protocolSwitch.querySelectorAll<HTMLButtonElement>('button[data-search-protocol]')) {
      const active = button.dataset.searchProtocol === protocol;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', active ? 'true' : 'false');
    }
    this.updateSortLabels();
  }

  private updateSortLabels(): void {
    const opt = this.sort.querySelector<HTMLOptionElement>('option[value="seeders"]');
    if (!opt) return;
    const hasP2P = (this.options?.providers || []).some(isP2PProvider);
    const nextLabel = this.activeProtocol === 'p2p' ? t('Most sources') :
      hasP2P && this.activeProtocol !== 'bt' ? t('Most seeders / sources') : t('Most seeders');
    if (opt.textContent !== nextLabel) {
      opt.textContent = nextLabel;
      this.sort.dispatchEvent(new Event('custom-select-sync'));
    }
  }

  private syncProtocolButtons(): void {
    const providers = this.options?.providers || [];
    const hasP2P = providers.some(isP2PProvider);
    this.protocolSwitch.hidden = !hasP2P;
    if (!hasP2P) {
      this.setActiveProtocol('bt');
      return;
    }
    const selectedSet = new Set(this.selectedProviders());
    if (!selectedSet.size) {
      this.setActiveProtocol('');
      return;
    }
    let hasSelectedBT = false, hasSelectedP2P = false;
    for (const provider of providers) {
      if (!selectedSet.has(provider.id)) continue;
      if (isP2PProvider(provider)) hasSelectedP2P = true;
      else hasSelectedBT = true;
    }
    if (hasSelectedBT && hasSelectedP2P) this.setActiveProtocol('all');
    else if (hasSelectedP2P) this.setActiveProtocol('p2p');
    else this.setActiveProtocol('bt');
  }

  private protocolProviderIds(protocol: SearchProtocolPreset): string[] {
    const providers = this.options?.providers || [];
    if (protocol === 'all') return providers.map(p => p.id);
    return providers.filter(p => protocol === 'p2p' ? isP2PProvider(p) : !isP2PProvider(p)).map(p => p.id);
  }

  private applyProtocolSelectionUI(protocol: SearchProtocolPreset): void {
    const chosen = new Set(this.protocolProviderIds(protocol));
    for (const choice of this.providerList.querySelectorAll<HTMLElement>('.search-provider-choice')) {
      const input = choice.querySelector('input');
      if (input) input.checked = chosen.has(input.value);
    }
    if (protocol === 'p2p' && this.category.value) {
      const cat = this.categoryMaps.categories.get(Number(this.category.value));
      if (cat?.provider && !chosen.has(cat.provider)) {
        this.category.value = '';
        this.category.dispatchEvent(new Event('custom-select-sync'));
      }
    }
    this.setActiveProtocol(protocol);
    if (protocol === 'all') this.setActiveDomain('all');
    else this.syncDomainButtons();
    this.updateProviderSummary();
    this.updateCategoryAvailability();
  }

  private canFilterProtocolLocally(protocol: SearchProtocolPreset): boolean {
    if (!this.options || !this.query || !this.filters || this.controller) return false;
    const currentQuery = requiredElement<HTMLInputElement>('search-query').value.trim();
    if (this.query !== currentQuery) return false;
    const chosen = this.protocolProviderIds(protocol);
    if (!chosen.length) return false;
    const nextCategory = protocol === 'p2p' && this.category.value &&
      this.categoryMaps.categories.get(Number(this.category.value))?.provider &&
      !chosen.includes(this.categoryMaps.categories.get(Number(this.category.value))!.provider!)
      ? '' : this.category.value;
    if (this.filters.category !== nextCategory) return false;
    const fetched = new Set(this.filters.providers);
    return chosen.every(id => fetched.has(id));
  }

  applyProtocolPreset(protocol: SearchProtocolPreset): void {
    if (!this.options || !protocol) return;
    const filterLocally = this.canFilterProtocolLocally(protocol);
    this.applyProtocolSelectionUI(protocol);
    if (filterLocally) {
      this.resultProtocolFilter = protocol;
      this.visibleResults = RESULT_BATCH_SIZE;
      this.renderResults();
      return;
    }
    const currentQuery = requiredElement<HTMLInputElement>('search-query').value.trim();
    if (this.filters && this.query && this.query === currentQuery && currentQuery.length >= 2 && this.selectedProviders().length > 0) {
      void this.search();
      return;
    }
    this.filtersChanged();
  }

  private syncDomainButtons(): void {
    const total = this.options?.providers.length || 0;
    const allChecked = total > 0 && this.selectedProviders().length === total && !this.category.value;
    this.setActiveDomain(allChecked ? 'all' : '');
  }

  applyDomainPreset(domain: SearchDomainPreset): void {
    if (!this.options || !domain) return;
    let nextCategory = '';
    if (domain === 'all') {
      for (const choice of this.providerList.querySelectorAll<HTMLElement>('.search-provider-choice')) {
        const input = choice.querySelector('input');
        if (input) input.checked = true;
      }
    } else {
      const matching = this.options.providers.filter(provider => providerMatchesDomain(provider, domain));
      const healthyMatching = matching.filter(provider => provider.status !== 'unavailable');
      const chosen = new Set((healthyMatching.length ? healthyMatching : matching.length ? matching : this.options.providers).map(provider => provider.id));
      for (const choice of this.providerList.querySelectorAll<HTMLElement>('.search-provider-choice')) {
        const input = choice.querySelector('input');
        if (input) input.checked = chosen.has(input.value);
      }
      if (domain === 'video') {
        if (this.categoryMaps.categories.has(9000)) nextCategory = '9000';
        else if (this.categoryMaps.categories.has(2000) && !this.categoryMaps.categories.has(5000)) nextCategory = '2000';
      } else if (domain === 'anime' && this.categoryMaps.categories.has(5070)) {
        nextCategory = '5070';
      } else if (domain === 'software' && this.categoryMaps.categories.has(4000)) {
        nextCategory = '4000';
      }
    }
    this.category.value = nextCategory;
    this.category.dispatchEvent(new Event('custom-select-sync'));
    this.setActiveDomain(domain);
    this.syncProtocolButtons();
    this.updateProviderSummary();
    this.updateCategoryAvailability();
    const currentQuery = requiredElement<HTMLInputElement>('search-query').value.trim();
    const selected = this.selectedProviders();
    if (this.filters && this.query && this.query === currentQuery) {
      const sameScope = this.filters.category === nextCategory &&
        this.filters.providers.length === selected.length &&
        selected.every(id => this.filters!.providers.includes(id));
      if (sameScope) return;
      if (currentQuery.length >= 2 && selected.length > 0) {
        void this.search();
        return;
      }
    }
    this.filtersChanged();
  }

  private renderProviderHealthBadge(provider: SearchProvider): ReactNode {
    if (provider.id === 'kad' && this.options && typeof this.options.kadContacts === 'number') {
      if (this.options.kadContacts > 0) {
        return <span className="search-provider-health healthy">{t`${this.options.kadContacts} nodes`}</span>;
      }
      return <span className="search-provider-health degraded">{t('Bootstrapping')}</span>;
    }
    if (provider.id === 'ed2k' && this.options && typeof this.options.ed2kServers === 'number' && this.options.ed2kServers > 0) {
      return <span className="search-provider-health healthy">{t`${this.options.ed2kServers} servers`}</span>;
    }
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
    if (typeof this.options.kadContacts === 'number' && this.options.providers.some(p => p.id === 'kad')) {
      parts.push(this.options.kadContacts > 0 ? t`KAD \u00b7 ${this.options.kadContacts} nodes` : t('KAD bootstrapping'));
    }
    if (typeof this.options.ed2kServers === 'number' && this.options.ed2kServers > 0) {
      parts.push(t`${this.options.ed2kServers} eD2K servers`);
    }
    this.healthSummary.textContent = parts.join(' \u00b7 ');
    this.healthSummary.hidden = parts.length === 0;
  }

  private applyLoadedOptions(data: SearchOptions, { selectHealthy = false }: { selectHealthy?: boolean } = {}): void {
    const maps = searchCategoryMaps(data);
    const options: SearchOptions = {
      categories: [...maps.categories.values()],
      providers: [...maps.providers.values()],
      healthyTrackers: typeof data.healthyTrackers === 'number' ? data.healthyTrackers : undefined,
      kadContacts: typeof data.kadContacts === 'number' ? data.kadContacts : undefined,
      kadVerifiedContacts: typeof data.kadVerifiedContacts === 'number' ? data.kadVerifiedContacts : undefined,
      ed2kServers: typeof data.ed2kServers === 'number' ? data.ed2kServers : undefined,
    };
    const categoryValue = this.category.value;
    const previousKnown = this.options ? new Set(this.options.providers.map(p => p.id)) : null;
    const previousSelected = this.options ? new Set(this.selectedProviders()) : null;
    if (categoryValue && !maps.categories.has(Number(categoryValue))) {
      throw new Error(t('The selected category is no longer available. Choose All categories and retry filters.'));
    }
    this.categoryMaps = maps;
    this.options = options;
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
    const renderChoice = (provider: SearchProvider): ReactNode => {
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
      return <label key={provider.id} className="search-provider-choice" data-key={provider.id} data-protocol={providerProtocol(provider)} data-name={provider.name.toLowerCase()} data-status={provider.status || 'untested'}>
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
    };
    const p2pProviders = options.providers.filter(isP2PProvider);
    const btProviders = options.providers.filter(provider => !isP2PProvider(provider));
    const grouped = p2pProviders.length > 0 && btProviders.length > 0;
    this.providerList.classList.toggle('grouped', grouped);
    if (grouped) {
      renderInto(this.providerList, <>
        <div className="search-provider-group" data-group="p2p">
          <p className="search-provider-group-heading">{t('P2P networks · eD2K / KAD')}</p>
          <div className="search-provider-group-grid">{p2pProviders.map(renderChoice)}</div>
        </div>
        <div className="search-provider-group" data-group="bt">
          <p className="search-provider-group-heading">{t('BitTorrent indexers')}</p>
          <div className="search-provider-group-grid">{btProviders.map(renderChoice)}</div>
        </div>
      </>);
    } else {
      renderInto(this.providerList, options.providers.map(renderChoice));
    }
    this.updateProviderSummary();
    this.updateHealthSummary();
    this.updateCategoryAvailability();
    this.syncDomainButtons();
    this.syncProtocolButtons();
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
    for (const choice of this.providerList.querySelectorAll<HTMLElement>('.search-provider-choice')) {
      const input = choice.querySelector('input');
      if (input) input.checked = reachable.has(input.value);
    }
    this.syncDomainButtons();
    this.syncProtocolButtons();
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

  private async loadSubscribedQueries(): Promise<void> {
    try {
      const resp = await request('/api/subscriptions', { cache: 'no-store', signal: AbortSignal.timeout(8000) });
      const data = await resp.json() as { items?: { kind?: string; query?: string; protocol?: string }[] };
      if (!Array.isArray(data.items)) return;
      this.subscribedQueries.clear();
      for (const item of data.items) {
        if (item.kind !== 'search' || !item.query) continue;
        const proto = item.protocol === 'p2p' ? 'p2p' : item.protocol === 'bt' ? 'bt' : 'all';
        this.subscribedQueries.add(`${proto}:${item.query.trim().toLowerCase()}`);
      }
      this.updateSubscribeButton();
    } catch { /* silent: subscription hydration is best-effort */ }
  }

  refreshSubscriptions(): void {
    void this.loadSubscribedQueries();
  }

  loadOptions({ refresh = false } = {}): Promise<void> | null {
    const shouldRefresh = refresh || this.optionsStale;
    if (this.optionsTask) return this.optionsTask;
    if (this.options && !shouldRefresh) {
      void this.loadSubscribedQueries();
      return null;
    }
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
        void this.loadSubscribedQueries();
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
    for (const choice of this.providerList.querySelectorAll<HTMLElement>('.search-provider-choice')) {
      const input = choice.querySelector('input');
      if (input && (!shownOnly || !choice.hidden)) input.checked = checked;
    }
    this.syncDomainButtons();
    this.syncProtocolButtons();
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
    const choices = [...this.providerList.querySelectorAll<HTMLElement>('.search-provider-choice')];
    for (const choice of choices) choice.hidden = !(choice.dataset.name || '').includes(query);
    for (const group of this.providerList.querySelectorAll<HTMLElement>('.search-provider-group')) {
      group.hidden = [...group.querySelectorAll<HTMLElement>('.search-provider-choice')].every(choice => choice.hidden);
    }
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
    const choice = [...this.providerList.querySelectorAll<HTMLElement>('.search-provider-choice')]
      .find(choice => id ? choice.querySelector('input')?.value === id : !choice.hidden);
    if (choice?.hidden) {
      requiredElement<HTMLInputElement>('search-provider-filter').value = ''; this.filterProviders();
    }
    const clear = requiredElement('search-provider-clear');
    (choice?.querySelector('input') || (clear.hidden ? requiredElement('search-provider-filter') : clear)).focus();
  }

  filtersChanged(): void {
    this.controller?.abort(); this.controller = null; this.filters = null; this.results = []; this.page = 0;
    this.more = false; this.loadingMore = false; this.pageError = ''; this.pageMessage = '';
    this.resultProtocolFilter = 'all';
    this.resultSizeFilter = 'all';
    this.visibleResults = RESULT_BATCH_SIZE;
    this.renderResults();
    this.setStatus(this.query ? t('Filters changed. Search to apply them.') : '');
  }

  mergeResults(results: SearchResult[]): number {
    const byKey = new Map<string, SearchResult>();
    for (const existing of this.results) {
      for (const key of searchResultKeys(existing)) byKey.set(key, existing);
    }
    let added = 0;
    for (const result of results) {
      const keys = searchResultKeys(result);
      const existing = keys.map(key => byKey.get(key)).find((match): match is SearchResult => !!match);
      if (existing) {
        const mergedProtos = new Set<string>([
          ...resultProtocols(existing, !existing.magnet && !existing.ed2k && isDirectHTTPSourceUrl(existing.torrent)),
          ...resultProtocols(result, !result.magnet && !result.ed2k && isDirectHTTPSourceUrl(result.torrent)),
        ]);
        existing.protocols = [...mergedProtos];
        if (typeof result.sources === 'number' && result.sources > (existing.sources || 0)) existing.sources = result.sources;
        if (typeof result.completeSources === 'number' && result.completeSources > (existing.completeSources || 0)) existing.completeSources = result.completeSources;
        if (typeof result.seeders === 'number' && result.seeders > (existing.seeders || 0)) existing.seeders = result.seeders;
        for (const key of keys) byKey.set(key, existing);
        continue;
      }
      for (const key of keys) byKey.set(key, result);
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
      this.recordRecentSearch(query);
      this.resultRefineQuery = '';
      this.resultRefineInput.value = '';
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
        this.page = 0; this.results = []; this.more = false; this.resultProtocolFilter = 'all'; this.resultSizeFilter = 'all'; this.visibleResults = RESULT_BATCH_SIZE; this.renderResults();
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

  private currentSubscribeKey(): string {
    const q = this.query.trim().toLowerCase();
    const proto = this.activeProtocol === 'p2p' ? 'p2p' : this.activeProtocol === 'bt' ? 'bt' : 'all';
    return q ? `${proto}:${q}` : '';
  }

  private updateSubscribeButton(): void {
    const q = this.query.trim();
    const show = Boolean(q) && (this.results.length > 0 || !this.controller);
    this.subscribeButton.hidden = !show;
    if (!show) return;
    const subscribed = this.subscribedQueries.has(this.currentSubscribeKey());
    this.subscribeButton.disabled = this.subscribing || subscribed;
    this.subscribeButton.textContent = this.subscribing
      ? t('Saving…')
      : subscribed
        ? t('Subscribed')
        : t('Subscribe');
    this.subscribeButton.title = subscribed
      ? t('This search is already saved as a subscription')
      : t('Save this search as an automatic subscription');
  }

  async subscribeCurrentSearch(): Promise<void> {
    const q = this.query.trim();
    const key = this.currentSubscribeKey();
    if (!q || this.subscribing || this.subscribedQueries.has(key)) return;
    const protocol = this.activeProtocol === 'p2p' ? 'p2p' : this.activeProtocol === 'bt' ? 'bt' : 'all';
    this.subscribing = true;
    this.updateSubscribeButton();
    try {
      await request('/api/subscriptions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          name: q,
          kind: 'search',
          query: q,
          protocol,
          intervalMinutes: 30,
          enabled: true,
          autoDownload: true,
        }),
        signal: AbortSignal.timeout(10000),
      });
      this.subscribedQueries.add(key);
      this.setStatus(t`Subscribed to "${q}". Manage subscriptions in Settings.`);
    } catch (error) {
      this.setStatus(t`Could not save subscription: ${errorMessage(error)}`, true);
    } finally {
      this.subscribing = false;
      this.updateSubscribeButton();
    }
  }

  private loadRecentSearches(): void {
    try {
      const raw = localStorage.getItem('cloud-torrent:search-history:v1');
      if (raw) {
        const parsed = JSON.parse(raw);
        if (Array.isArray(parsed)) {
          this.recentSearches = parsed.filter((item): item is string => typeof item === 'string' && item.trim().length >= 2).slice(0, 8);
        }
      }
    } catch { /* ignore */ }
    this.renderHistory();
  }

  private recordRecentSearch(query: string): void {
    const clean = query.trim();
    if (clean.length < 2) return;
    this.recentSearches = [clean, ...this.recentSearches.filter(item => item.toLowerCase() !== clean.toLowerCase())].slice(0, 8);
    try { localStorage.setItem('cloud-torrent:search-history:v1', JSON.stringify(this.recentSearches)); } catch { /* ignore */ }
    this.renderHistory();
  }

  private renderHistory(): void {
    this.historyBar.hidden = !this.recentSearches.length;
    if (!this.recentSearches.length) {
      renderInto(this.historyBar, null);
      return;
    }
    renderInto(this.historyBar, <>
      <span className="search-history-label">{t('Recent:')}</span>
      {this.recentSearches.map(term => (
        <button key={term} type="button" className="small secondary search-history-chip" data-history-query={term}>{term}</button>
      ))}
      <button type="button" className="icon-button small secondary" data-clear-history="1" aria-label={t('Clear recent searches')} title={t('Clear recent searches')}>{actionIcon('close')}</button>
    </>);
  }

  private renderActiveChips(): void {
    const chips: { key: string; label: string }[] = [];
    if (!this.protocolSwitch.hidden) {
      if (this.activeProtocol === 'bt') chips.push({ key: 'protocol', label: t('BT / Magnet') });
      else if (this.activeProtocol === 'p2p') chips.push({ key: 'protocol', label: t('eD2K / KAD') });
    }
    if (this.activeDomain && this.activeDomain !== 'all') {
      const domainLabel = domainDisplayLabel(this.activeDomain);
      if (domainLabel) chips.push({ key: 'domain', label: domainLabel });
    }
    if (this.category.value) {
      const cat = this.categoryMaps.categories.get(Number(this.category.value));
      if (cat) chips.push({ key: 'category', label: searchCategoryLabel(this.categoryMaps.categories, cat.id) });
    }
    if (this.sort.value && this.sort.value !== 'provider') {
      const label = this.sort.selectedOptions[0]?.textContent?.trim();
      if (label) chips.push({ key: 'sort', label: `${t('Sort by')}: ${label}` });
    }
    if (this.resultSizeFilter !== 'all') {
      const sizeLabels: Record<ResultSizeFilter, string> = {
        all: '',
        under500m: '< 500 MB',
        over500m: '> 500 MB',
        over1g: '> 1 GB',
        over5g: '> 5 GB',
      };
      if (sizeLabels[this.resultSizeFilter]) chips.push({ key: 'size', label: sizeLabels[this.resultSizeFilter] });
    }
    if (this.resultRefineQuery) {
      chips.push({ key: 'refine', label: `"${this.resultRefineQuery}"` });
    }
    this.activeChips.hidden = chips.length === 0;
    if (chips.length === 0) {
      renderInto(this.activeChips, null);
      return;
    }
    renderInto(this.activeChips, <>
      {chips.map(ch => (
        <button key={ch.key} type="button" className="small secondary media-active-chip" data-search-chip={ch.key} aria-label={t`Clear ${ch.label}`}>
          <span>{ch.label}</span>
          <span className="media-chip-remove" aria-hidden="true">{actionIcon('close')}</span>
        </button>
      ))}
      <button type="button" className="small text-button media-active-chip-clear" data-search-chip="reset">{t('Reset filters')}</button>
    </>);
  }

  renderResults(): void {
    this.list.setAttribute('aria-busy', String(!!this.controller));
    this.updateSubscribeButton();
    this.renderActiveChips();
    let btCount = 0, p2pCount = 0;
    for (const result of this.results) {
      if (isP2PResult(result)) p2pCount++;
      else btCount++;
    }
    const showProtocolBar = this.results.length > 0 && btCount > 0 && p2pCount > 0;
    if (!this.results.length && this.resultProtocolFilter !== 'all') this.resultProtocolFilter = 'all';
    this.resultProtocolBar.hidden = !showProtocolBar;
    if (showProtocolBar) {
      renderInto(this.resultProtocolBar, <>
        <button type="button" className={`small${this.resultProtocolFilter === 'all' ? ' active' : ''}`} data-result-protocol="all" aria-pressed={this.resultProtocolFilter === 'all' ? 'true' : 'false'}>{t`All (${this.results.length})`}</button>
        <button type="button" className={`small${this.resultProtocolFilter === 'bt' ? ' active' : ''}`} data-result-protocol="bt" aria-pressed={this.resultProtocolFilter === 'bt' ? 'true' : 'false'}>{t`BT (${btCount})`}</button>
        <button type="button" className={`small${this.resultProtocolFilter === 'p2p' ? ' active' : ''}`} data-result-protocol="p2p" aria-pressed={this.resultProtocolFilter === 'p2p' ? 'true' : 'false'}>{t`eD2K / KAD (${p2pCount})`}</button>
      </>);
    }
    const hasSizes = this.results.some(result => typeof result.size === 'number' && result.size > 0);
    if (!hasSizes && this.resultSizeFilter !== 'all') this.resultSizeFilter = 'all';
    this.resultSizeBar.hidden = !hasSizes;
    if (hasSizes) {
      const sizeOptions: { id: ResultSizeFilter; label: string }[] = [
        { id: 'all', label: t('Any size') },
        { id: 'under500m', label: '< 500 MB' },
        { id: 'over500m', label: '> 500 MB' },
        { id: 'over1g', label: '> 1 GB' },
        { id: 'over5g', label: '> 5 GB' },
      ];
      renderInto(this.resultSizeBar, <>
        {sizeOptions.map(opt => (
          <button key={opt.id} type="button" className={`small${this.resultSizeFilter === opt.id ? ' active' : ''}`}
            data-result-size={opt.id} aria-pressed={this.resultSizeFilter === opt.id ? 'true' : 'false'}>{opt.label}</button>
        ))}
      </>);
    }
    this.resultRefineField.hidden = this.results.length === 0;
    const refineTokens = this.resultRefineQuery ? this.resultRefineQuery.split(/\s+/).filter(Boolean) : [];
    const rows = this.results
      .map((result, index) => ({ result, index }))
      .filter(({ result }) => {
        if (this.resultProtocolFilter === 'bt' && isP2PResult(result)) return false;
        if (this.resultProtocolFilter === 'p2p' && !isP2PResult(result)) return false;
        if (!matchesResultSize(result.size, this.resultSizeFilter)) return false;
        if (refineTokens.length) {
          const hay = `${result.name || ''} ${result.provider || ''} ${result.indexer || ''}`.toLowerCase();
          if (!refineTokens.every(tok => hay.includes(tok))) return false;
        }
        return true;
      });
    const numeric = (value: number | undefined): number => typeof value === 'number' && Number.isFinite(value) ? value : -Infinity;
    rows.sort((a, b) => {
      if (this.sort.value === 'name') return String(a.result.name).localeCompare(String(b.result.name)) || a.index - b.index;
      if (this.sort.value === 'provider') return a.index - b.index;
      if (this.sort.value === 'size-asc') {
        const av = typeof a.result.size === 'number' && a.result.size > 0 ? a.result.size : Infinity;
        const bv = typeof b.result.size === 'number' && b.result.size > 0 ? b.result.size : Infinity;
        return av - bv || a.index - b.index;
      }
      const value = (result: SearchResult): number | undefined => {
        switch (this.sort.value) {
          case 'newest': return Date.parse(result.published || '');
          case 'seeders': return isP2PResult(result) ? (result.completeSources || result.seeders || result.sources) : result.seeders;
          case 'leechers': return result.leechers;
          case 'size': return result.size;
          default: return undefined;
        }
      };
      return numeric(value(b.result)) - numeric(value(a.result)) || a.index - b.index;
    });
    const visibleRows = rows.slice(0, this.visibleResults);
    renderInto(this.list, this.controller && !this.loadingMore && this.results.length === 0
      ? <SkeletonRows count={5} label={t('Searching…')} />
      : !visibleRows.length && this.results.length > 0
      ? <EmptyState compact icon="search" title={t('No results match the current filter.')}
          action={<button type="button" className="small secondary" onClick={() => {
            this.resultProtocolFilter = 'all';
            this.resultSizeFilter = 'all';
            this.resultRefineQuery = '';
            this.resultRefineInput.value = '';
            this.visibleResults = RESULT_BATCH_SIZE;
            this.renderResults();
          }}>{t('Reset filters')}</button>} />
      : visibleRows.map(({ result, index }) => {
      const source = result.magnet || result.ed2k || result.torrent;
      const isDirectHTTP = !result.magnet && !result.ed2k && isDirectHTTPSourceUrl(result.torrent);
      const protocols = resultProtocols(result, isDirectHTTP);
      const badge = protocolBadge(protocols);
      const p2p = isP2PResult(result);
      const metadata = [result.provider || t('Search provider')];
      if (result.indexer) metadata.push(result.indexer);
      metadata.push(...searchResultCategoryLabels(this.categoryMaps.categories, result.categories || []));
      if (typeof result.size === 'number' && result.size > 0) metadata.push(bytes(result.size));
      if (p2p) {
        const totalSources = Math.max(result.sources || 0, result.seeders || 0);
        const complete = result.completeSources || 0;
        if (complete > 0) metadata.push(t`${complete} complete`);
        if (totalSources > 0) metadata.push(t`${totalSources} sources`);
      } else {
        if (Number.isInteger(result.seeders) && (!isDirectHTTP || (result.seeders ?? 0) > 0)) metadata.push(t`${result.seeders} seeders`);
        if (Number.isInteger(result.leechers) && (!isDirectHTTP || (result.leechers ?? 0) > 0)) metadata.push(t`${result.leechers} leechers`);
      }
      const date = Date.parse(result.published || '');
      if (Number.isFinite(date)) metadata.push(new Date(date).toLocaleDateString(language()));
      return <div key={index} className="row" data-key={String(index)} data-protocol={protocols.join(',')} tabIndex={-1}>
        <div className="row-main">
          <span className="row-title">{result.name || t('Untitled')}</span>
          <div className="row-meta">
            <span className={badge.className}>{badge.label}</span>
            {metadata.map((value, idx) => <span key={idx}>{value}</span>)}
          </div>
        </div>
        <div className="row-actions">
          {source && /^(magnet:\?|ed2k:\/\/|https?:\/\/)/i.test(source) && (this.addedSources.has(source) ? <>
            <button type="button" className="row-action-icon" disabled aria-label={t('Added')} title={t('Added')}>{actionIcon('check')}</button>
            {this.button(actionIcon('download'), 'view-transfers', {}, 'row-action-icon primary', { 'aria-label': t('Open Downloads'), title: t('Open Downloads') })}
          </> : <>
            {this.button(actionIcon('download'), 'search-add', { source, ...(this.catalogContext || {}) }, 'row-action-icon primary', {
              'aria-label': this.catalogContext?.['another-version'] ? t('Download another version') : (p2p || isDirectHTTP ? t('Download') : t('Add torrent')),
              title: this.catalogContext?.['another-version'] ? t('Download another version') : (p2p || isDirectHTTP ? t('Download') : t('Add torrent')),
            })}
            {!isDirectHTTP && this.button(actionIcon('checklist'), 'search-review', { source, ...(this.catalogContext || {}) }, 'row-action-icon', {
              'aria-label': t('Choose files'),
              title: t('Choose files'),
            })}
          </>)}
          {source && /^(magnet:\?|ed2k:\/\/|https?:\/\/)/i.test(source) && (
            <button type="button" className="row-action-icon" data-copy-source={source}
              aria-label={this.copiedSource === source ? t('Link copied') : t('Copy link')}
              title={this.copiedSource === source ? t('Link copied') : t('Copy link')}>
              {actionIcon(this.copiedSource === source ? 'check' : 'copy')}
            </button>
          )}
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
