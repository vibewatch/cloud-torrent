import { t, language } from './i18n.js';
import { bytes, request } from './utils.js';
import { element, reconcile } from './dom.js';
import { searchCategoryMaps, searchCategoryLabel, searchResultCategoryLabels } from './search-categories.js';

const RESULT_BATCH_SIZE = 40;
const BASE32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';

function canonicalBTIH(value) {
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

function searchResultKeys(result) {
  const keys = [];
  if (typeof result.magnet === 'string' && /^magnet:\?/i.test(result.magnet)) {
    const query = result.magnet.indexOf('?');
    const params = new URLSearchParams(result.magnet.slice(query + 1));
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

export class SearchView {
  constructor(button) {
    this.button = button;
    this.options = null;
    this.optionsTask = null;
    this.controller = null;
    this.results = [];
    this.page = 0;
    this.query = '';
    this.filters = null;
    this.categoryMaps = { categories: new Map(), providers: new Map() };
    this.more = false;
    this.loadingMore = false;
    this.pageError = '';
    this.pageMessage = '';
    this.visibleResults = RESULT_BATCH_SIZE;
    this.addedSources = new Map();
    this.catalogContext = null;
    this.form = document.getElementById('search-form');
    this.status = document.getElementById('search-status');
    this.list = document.getElementById('search-results');
    this.providerList = document.getElementById('search-provider-list');
    this.category = document.getElementById('search-category');
    this.categoryHelp = document.getElementById('search-category-help');
    this.sort = document.getElementById('search-sort');
    this.resultActions = document.getElementById('search-result-actions');
    this.showMoreButton = document.getElementById('search-show-more');
    this.moreButton = document.getElementById('search-more');
    this.pageStatus = document.getElementById('search-page-status');
    this.form.addEventListener('submit', event => { event.preventDefault(); this.search(); });
    this.showMoreButton.addEventListener('click', () => {
      const previous = new Set(this.list.children);
      const focus = document.activeElement === this.showMoreButton;
      this.visibleResults += RESULT_BATCH_SIZE;
      this.renderResults();
      if (focus) this.focusNewResults(previous);
    });
    this.moreButton.addEventListener('click', () => this.search(true));
    this.category.addEventListener('change', () => { this.updateCategoryAvailability(); this.filtersChanged(); });
    this.sort.addEventListener('change', () => this.renderResults());
    this.providerList.addEventListener('change', () => { this.updateProviderSummary(); this.updateCategoryAvailability(); this.filtersChanged(); });
    document.getElementById('search-provider-all').addEventListener('click', () => this.selectProviders(true, true));
    document.getElementById('search-provider-none').addEventListener('click', () => this.selectProviders(false, true));
    document.getElementById('search-provider-filter').addEventListener('input', () => this.filterProviders());
    document.getElementById('search-provider-clear').addEventListener('click', () => {
      const input = document.getElementById('search-provider-filter');
      input.value = '';
      this.filterProviders();
      input.focus();
    });
    document.getElementById('search-options-retry').addEventListener('click', () => this.loadOptions({ refresh: true }));
    document.getElementById('search-reset').addEventListener('click', () => {
      this.category.value = '';
      this.category.dispatchEvent(new Event('custom-select-sync'));
      document.getElementById('search-provider-filter').value = '';
      this.filterProviders();
      this.selectProviders(true);
    });
  }

  loadOptions({ refresh = false } = {}) {
    if (this.optionsTask || this.options && !refresh) return this.optionsTask;
    const state = document.getElementById('search-options-state');
    const status = document.getElementById('search-options-status');
    const retry = document.getElementById('search-options-retry');
    state.hidden = false;
    retry.hidden = true;
    status.textContent = this.options ? t('Updating category choices\u2026') : t('Loading search filters\u2026');
    this.optionsTask = (async () => {
      try {
        const data = await (await request('/api/search/options', { signal: AbortSignal.timeout(10000) })).json();
        const maps = searchCategoryMaps(data);
        const categoryValue = this.category.value, selected = this.options ? new Set(this.selectedProviders()) : null;
        if (categoryValue && !maps.categories.has(Number(categoryValue))) {
          throw new Error(t('The selected category is no longer available. Choose All categories and retry filters.'));
        }
        this.categoryMaps = maps;
        const option = category => element('option', { value: category.id }, searchCategoryLabel(this.categoryMaps.categories, category.id));
        this.category.replaceChildren(element('option', { value: '' }, t('All categories')),
          element('optgroup', { label: t('Common categories') }, ...data.categories.filter(category => !category.provider).map(option)));
        for (const provider of data.providers) {
          const categories = data.categories.filter(category => category.provider === provider.id);
          if (categories.length) this.category.append(element('optgroup', { label: provider.name, 'data-provider': provider.id }, ...categories.map(option)));
        }
        this.category.value = categoryValue;
        const choices = document.createDocumentFragment();
        choices.append(...data.providers.map(provider => {
          const categories = (provider.categories || []).map(id => this.categoryMaps.categories.get(id));
          const common = categories.filter(category => !category.provider && !category.parent);
          const native = categories.filter(category => category.provider).length;
          const summary = [];
          if (common.length) summary.push(common.length > 4 ? t`${common.length} common categories` : common.map(category => t(category.name)).join(', '));
          if (native) summary.push(t`${native} provider ${native === 1 ? 'category' : 'categories'}`);
          return element('label', { class: 'search-provider-choice', 'data-key': provider.id, 'data-name': provider.name.toLowerCase() },
            element('input', { type: 'checkbox', value: provider.id, checked: selected ? selected.has(provider.id) : true, 'aria-label': provider.name }),
            element('span', {}, provider.name, element('small', {}, summary.join(' \u00b7 ') ||
              (provider.categoryFiltering === 'metadata' ? t('Categories appear after searching') : t('Unfiltered search')))));
        }));
        reconcile(this.providerList, choices);
        this.options = data;
        this.updateProviderSummary();
        this.updateCategoryAvailability();
        this.filterProviders();
        this.renderResults();
        document.getElementById('search-filters').disabled = false;
        document.getElementById('search-submit').disabled = false;
        state.hidden = true;
      } catch (error) {
        status.textContent = `${this.options ? t('Category list refresh failed') : t('Search filters unavailable')}: ${error.message}`;
        retry.hidden = false;
      } finally {
        this.optionsTask = null;
      }
    })();
    return this.optionsTask;
  }

  async refreshResultCategories() {
    if (this.optionsTask) await this.optionsTask;
    if (this.results.some(result => (result.categories || []).some(id => !this.categoryMaps.categories.has(id)))) {
      await this.loadOptions({ refresh: true });
    }
  }

  async searchFor(query, category, catalogContext = null) {
    this.catalogContext = catalogContext;
    this.catalogQuery = query.trim();
    await this.loadOptions();
    document.getElementById('search-query').value = query;
    this.category.value = this.categoryMaps.categories.has(Number(category)) ? String(category) : '';
    this.category.dispatchEvent(new Event('custom-select-sync'));
    this.selectProviders(true);
    await this.search();
  }

  selectedProviders() {
    return [...this.providerList.querySelectorAll('input:checked')].map(input => input.value);
  }

  updateProviderSummary() {
    const count = this.selectedProviders().length, total = this.options?.providers.length || 0;
    document.getElementById('search-provider-summary').textContent =
      count === total ? t`Providers \u00b7 All ${total}` : t`Providers \u00b7 ${count} of ${total}`;
    this.filterProviders();
  }

  selectProviders(checked, shownOnly = false) {
    for (const choice of this.providerList.children) {
      if (!shownOnly || !choice.hidden) choice.querySelector('input').checked = checked;
    }
    this.updateProviderSummary();
    this.updateCategoryAvailability();
    this.filtersChanged();
  }

  updateCategoryAvailability() {
    const selected = new Set(this.selectedProviders());
    for (const group of this.category.querySelectorAll('optgroup[data-provider]')) group.disabled = !selected.has(group.dataset.provider);
    const category = this.categoryMaps.categories.get(Number(this.category.value));
    const provider = this.categoryMaps.providers.get(category?.provider);
    this.categoryHelp.hidden = !provider;
    this.categoryHelp.textContent = provider ? selected.has(provider.id) ?
      t`${provider.name}: ${searchCategoryLabel(this.categoryMaps.categories, category.id)}. Only this provider uses this category.` :
      t`Select ${provider.name} in Providers to use this category, or choose another category.` : '';
  }

  filterProviders() {
    const query = document.getElementById('search-provider-filter').value.trim().toLowerCase();
    for (const choice of this.providerList.children) choice.hidden = !choice.dataset.name.includes(query);
    const shown = [...this.providerList.children].filter(choice => !choice.hidden).map(choice => choice.querySelector('input'));
    const all = document.getElementById('search-provider-all'), none = document.getElementById('search-provider-none');
    all.textContent = query ? t('Select matches') : t('Select all');
    none.textContent = query ? t('Clear matches') : t('Clear all');
    all.disabled = shown.every(input => input.checked);
    none.disabled = shown.every(input => !input.checked);
    document.getElementById('search-provider-clear').hidden = !query;
    const status = document.getElementById('search-provider-match-status');
    const message = !query ? '' : shown.length ? t`${shown.length} of ${this.options?.providers.length || 0} providers shown.` : t('No providers match this filter.');
    if (status.textContent !== message) status.textContent = message;
    status.hidden = !query;
  }

  focusProvider(id) {
    document.getElementById('search-providers').open = true;
    const choice = [...this.providerList.children].find(choice => id ? choice.querySelector('input').value === id : !choice.hidden);
    if (choice?.hidden) {
      document.getElementById('search-provider-filter').value = '';
      this.filterProviders();
    }
    const clear = document.getElementById('search-provider-clear');
    (choice?.querySelector('input') || (clear.hidden ? document.getElementById('search-provider-filter') : clear)).focus();
  }

  filtersChanged() {
    this.controller?.abort();
    this.controller = null;
    this.results = [];
    this.page = 0;
    this.more = false;
    this.loadingMore = false;
    this.pageError = '';
    this.pageMessage = '';
    this.visibleResults = RESULT_BATCH_SIZE;
    this.renderResults();
    this.status.textContent = this.query ? t('Filters changed. Search to apply them.') : '';
  }

  mergeResults(results) {
    const seen = new Set(this.results.flatMap(searchResultKeys));
    let added = 0;
    for (const result of results) {
      const keys = searchResultKeys(result);
      const duplicate = keys.some(key => seen.has(key));
      for (const key of keys) seen.add(key);
      if (duplicate) continue;
      this.results.push(result);
      added++;
    }
    return added;
  }

  async search(more = false) {
    if (!this.options || more && this.controller) return;
    const previous = new Set(this.list.children);
    const focusMore = more && document.activeElement === this.moreButton;
    let repeatedSearch = false;
    if (!more) {
      const query = document.getElementById('search-query').value.trim();
      const providers = this.selectedProviders();
      if (query.length < 2 || query.length > 200) {
        this.status.textContent = t('Enter a search of 2-200 characters.');
        return;
      }
      if (!providers.length) {
        this.status.textContent = t('Select at least one provider.');
        this.focusProvider();
        return;
      }
      const category = this.categoryMaps.categories.get(Number(this.category.value));
      if (category?.provider && !providers.includes(category.provider)) {
        this.status.textContent = this.categoryHelp.textContent;
        this.focusProvider(category.provider);
        return;
      }
      repeatedSearch = this.query === query && this.filters?.category === this.category.value &&
        this.filters.providers.length === providers.length &&
        providers.every(provider => this.filters.providers.includes(provider));
      if (query !== this.catalogQuery) this.catalogContext = null;
      this.query = query;
      this.filters = { providers, category: this.category.value };
      if (!repeatedSearch) {
        this.page = 0;
        this.results = [];
        this.more = false;
        this.visibleResults = RESULT_BATCH_SIZE;
        this.renderResults();
      }
    } else if (!this.more || !this.filters) {
      return;
    }
    this.controller?.abort();
    const controller = new AbortController();
    this.controller = controller;
    this.loadingMore = more;
    this.pageError = '';
    this.pageMessage = '';
    if (!more) this.status.textContent = t('Searching\u2026');
    this.renderResults();
    const scroll = window.scrollY;
    const page = more ? this.page + 1 : 1;
    const params = new URLSearchParams({ q: this.query, page });
    if (this.filters.providers.length !== this.options.providers.length) {
      for (const id of this.filters.providers) params.append('provider', id);
    }
    if (this.filters.category) params.append('category', this.filters.category);
    try {
      const data = await (await request(`/api/search?${params}`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(20000)]),
      })).json();
      if (controller !== this.controller) return;
      if (!Array.isArray(data.results) || !data.results.every(result => result &&
        (result.categories == null || Array.isArray(result.categories) && result.categories.every(Number.isSafeInteger))) ||
        data.warnings != null && (!Array.isArray(data.warnings) || !data.warnings.every(warning => typeof warning === 'string'))) {
        throw new Error(t('Invalid search response.'));
      }
      const previousCount = this.results.length;
      const added = this.mergeResults(data.results);
      if (more) this.visibleResults = Math.max(this.visibleResults, previousCount + RESULT_BATCH_SIZE);
      if (more && !added) this.pageMessage = data.more === true ?
        t('No new results on this page. You can load the next page.') : t('No new results. All pages have been loaded.');
      if (more || !repeatedSearch) {
        this.page = page;
        this.more = data.more === true;
      } else {
        this.page = 1;
        this.more = data.more === true;
      }
      const category = this.categoryMaps.categories.get(Number(this.filters.category));
      const categoryName = searchCategoryLabel(this.categoryMaps.categories, category?.id);
      const providerName = this.categoryMaps.providers.get(category?.provider)?.name;
      const count = this.filters.providers.length;
      const scope = t`${count} provider${count === 1 ? '' : 's'} selected${categoryName ? ` \u00b7 ${providerName ? `${providerName}: ` : ''}${categoryName}` : ''}`;
      const update = repeatedSearch ? ` \u00b7 ${added ? t`${added} new` : t('No new results')}` : '';
      this.status.textContent = t`${this.results.length} results${update} \u00b7 ${scope}.`;
      if (data.warnings?.length) {
        this.status.append(element('details', { class: 'search-notices', open: this.results.length === 0 },
          element('summary', {}, t`Provider notices \u00b7 ${data.warnings.length}`),
          ...data.warnings.map(warning => element('p', {}, warning))));
      }
      this.refreshResultCategories();
    } catch (error) {
      if (controller === this.controller) {
        if (more) this.pageError = t`Could not load more results: ${error.message}`;
        else this.status.textContent = t`Search unavailable: ${error.message}`;
      }
    } finally {
      if (controller === this.controller) {
        const focus = focusMore && this.list.getClientRects().length && Math.abs(window.scrollY - scroll) < 2 &&
          (document.activeElement === this.moreButton || document.activeElement === document.body);
        this.controller = null;
        this.loadingMore = false;
        this.renderResults();
        if (focus) {
          if (this.pageError) this.moreButton.focus({ preventScroll: true });
          else this.focusNewResults(previous);
        }
      }
    }
  }

  focusNewResults(previous) {
    if (!this.list.getClientRects().length) return;
    const row = [...this.list.children].find(candidate => !previous.has(candidate));
    if (row) {
      row.scrollIntoView({ block: 'start', behavior: 'instant' });
      (row.querySelector('button:not(:disabled), a[href]') || row).focus({ preventScroll: true });
    } else {
      const destination = [this.showMoreButton, this.moreButton, this.pageStatus].find(control => !control.hidden) || this.status;
      if (destination === this.status || destination === this.pageStatus) destination.tabIndex = -1;
      destination.focus({ preventScroll: true });
    }
  }

  markAdded(source, torrents = {}) {
    const keys = new Set(searchResultKeys({ magnet: source }));
    const hashes = Object.entries(torrents).filter(([key, torrent]) => {
      const hash = (torrent.InfoHash || key).toLowerCase();
      return keys.has(`hash:urn:btih:${hash}`) || keys.has(`hash:urn:btmh:1220${hash}`);
    }).map(([hash]) => hash);
    this.addedSources.set(source, hashes);
    this.renderResults();
  }

  updateTransfers(previous, current) {
    const removed = new Set(Object.keys(previous).filter(hash => !current[hash]));
    if (!removed.size || !this.addedSources.size) return;
    let changed = false;
    for (const [source, hashes] of this.addedSources) {
      // URL-only additions have no identity in the add response. Re-enable them
      // conservatively when transfers disappear rather than leave a stale lock.
      if (!hashes.length || hashes.every(hash => !current[hash])) {
        this.addedSources.delete(source);
        changed = true;
      }
    }
    if (changed) this.renderResults();
  }

  renderResults() {
    const rows = this.results.map((result, index) => ({ result, index }));
    const numeric = value => Number.isFinite(value) ? value : -Infinity;
    rows.sort((a, b) => {
      if (this.sort.value === 'name') return String(a.result.name).localeCompare(String(b.result.name)) || a.index - b.index;
      if (this.sort.value === 'provider') return a.index - b.index;
      const value = result => this.sort.value === 'newest' ? Date.parse(result.published) : result[this.sort.value];
      return numeric(value(b.result)) - numeric(value(a.result)) || a.index - b.index;
    });
    const visibleRows = rows.slice(0, this.visibleResults);
    const fragment = document.createDocumentFragment();
    for (const { result, index } of visibleRows) {
      const source = result.magnet || result.torrent;
      const actions = element('div', { class: 'row-actions' });
      if (source && /^(magnet:\?|https?:\/\/)/i.test(source)) {
        if (this.addedSources.has(source)) {
          actions.append(
            element('button', { type: 'button', class: 'small', disabled: true }, t('Added')),
            this.button(t('View transfers'), 'view-transfers', {}, 'small primary'),
          );
        } else {
          actions.append(
            this.button(t('Add torrent'), 'search-add', { source, ...(this.catalogContext || {}) }, 'small primary'),
            this.button(t('Choose files'), 'search-review', { source, ...(this.catalogContext || {}) }, 'small secondary'),
          );
        }
      }
      if (result.url && /^https?:\/\//i.test(result.url)) actions.append(element('a', { class: 'button small secondary', href: result.url, target: '_blank', rel: 'noopener noreferrer' }, t('View source')));
      const metadata = [result.provider || t('Search provider')];
      if (result.indexer) metadata.push(result.indexer);
      metadata.push(...searchResultCategoryLabels(this.categoryMaps.categories, result.categories));
      if (typeof result.size === 'number' && result.size > 0) metadata.push(bytes(result.size));
      if (Number.isInteger(result.seeders)) metadata.push(t`${result.seeders} seeders`);
      if (Number.isInteger(result.leechers)) metadata.push(t`${result.leechers} leechers`);
      const date = Date.parse(result.published);
      if (Number.isFinite(date)) metadata.push(new Date(date).toLocaleDateString(language()));
      fragment.append(element('div', { class: 'row', 'data-key': String(index), tabindex: '-1' },
        element('div', { class: 'row-main' }, element('span', { class: 'row-title' }, result.name || t('Untitled')),
          element('div', { class: 'row-meta' }, ...metadata)), actions));
    }
    reconcile(this.list, fragment);
    const remaining = rows.length - visibleRows.length;
    this.showMoreButton.hidden = remaining === 0;
    this.showMoreButton.textContent = remaining ?
      t`Show ${Math.min(RESULT_BATCH_SIZE, remaining)} more` : t('Show more results');
    this.moreButton.hidden = !this.more || remaining > 0;
    this.moreButton.disabled = !!this.controller;
    this.moreButton.textContent = this.loadingMore ? t('Loading\u2026') : this.pageError ? t('Retry loading more') : t('Load more results');
    this.pageStatus.hidden = !this.loadingMore && !this.pageError && !this.pageMessage;
    this.pageStatus.setAttribute('role', this.pageError ? 'alert' : 'status');
    this.pageStatus.textContent = this.loadingMore ? t('Loading more results\u2026') : this.pageError || this.pageMessage;
    this.resultActions.hidden = this.showMoreButton.hidden && this.moreButton.hidden && this.pageStatus.hidden;
  }
}
