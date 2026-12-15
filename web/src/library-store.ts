import { t } from './i18n.js';
import { request, errorMessage } from './utils.js';
import type { LibraryFile, LibrarySummary } from './types';

export interface LibraryResponse {
  items: LibraryFile[];
  nextCursor?: string;
  total: number;
  summary?: LibrarySummary;
}
interface LibraryPage {
  items: LibraryFile[];
  nextCursor: string;
  total: number;
  pages: number;
  refreshPages: number;
  loaded: boolean;
  loading: boolean;
  refreshing: boolean;
  loadingMore: boolean;
  error: string;
  status: number;
  retryMore: boolean;
  promise: Promise<void> | null;
  controller: AbortController | null;
}

export class LibraryStore {
  nodes = new Map<string, LibraryPage>();
  expanded = new Set<string>();
  rootSummary: LibrarySummary | null = null;
  rootStatus = '';
  revision = 0;
  queue = Promise.resolve();
  constructor(public onChange = () => {}, public fetchPage: (params: URLSearchParams, signal: AbortSignal) => Promise<LibraryResponse> = async (params, signal) =>
    (await request(`/api/library?${params}`, { signal, cache: 'no-store' })).json()) {
  }
  page(path = '') {
    let page = this.nodes.get(path);
    if (!page) {
      page = { items: [], nextCursor: '', total: 0, pages: 0, refreshPages: 0, loaded: false, loading: false, refreshing: false, loadingMore: false, error: '', status: 0, retryMore: false, promise: null, controller: null };
      this.nodes.set(path, page);
    }
    return page;
  }
  cancel() {
    this.revision++;
    for (const page of this.nodes.values()) {
      page.controller?.abort();
      page.controller = null;
      page.promise = null;
      page.loading = false;
      page.loadingMore = false;
    }
  }
  invalidate({ preserve = false } = {}) {
    this.cancel();
    if (!preserve) return this.nodes.clear();
    for (const [path, page] of this.nodes) {
      if (path && !this.expanded.has(path)) { this.nodes.delete(path); continue; }
      page.refreshPages = Math.max(page.pages, page.refreshPages);
      page.refreshing = page.loaded || page.refreshing;
      page.loaded = false;
      page.error = '';
      page.status = 0;
      page.retryMore = false;
    }
  }
  forget(path: string) {
    for (const key of this.nodes.keys()) {
      if (key === path || key.startsWith(path + '/')) {
        this.nodes.get(key)?.controller?.abort();
        this.nodes.delete(key);
      }
    }
    for (const key of this.expanded) if (key === path || key.startsWith(path + '/')) this.expanded.delete(key);
  }
  collapse(path: string) {
    for (const key of this.expanded) if (key === path || key.startsWith(path + '/')) this.expanded.delete(key);
    for (const [key, page] of this.nodes) {
      if (key !== path && !key.startsWith(path + '/')) continue;
      page.controller?.abort();
      page.controller = null;
      page.promise = null;
      page.loading = false;
    }
    this.trim();
  }
  trim() {
    const closed = [...this.nodes.keys()].filter(path => path && !this.expanded.has(path) && !this.nodes.get(path)?.loading);
    for (const path of closed.slice(0, Math.max(0, closed.length - 16))) this.nodes.delete(path);
  }
  load(path = '', more = false, sort = 'name', query = '', status = '', dir = '') {
    const normalizedStatus = !path && status && status !== 'all' ? status : '';
    if (!path && !more && this.rootStatus !== normalizedStatus) {
      this.forget('');
      this.rootStatus = normalizedStatus;
    }
    const page = this.page(path);
    if (page.promise) return page.promise;
    if (more && !page.nextCursor) return Promise.resolve();
    const revision = this.revision;
    const controller = new AbortController();
    const silentRefresh = !more && page.refreshing;
    const prevSignature = silentRefresh
      ? JSON.stringify([page.items, page.nextCursor, page.total, page.error, !path ? this.rootSummary : null])
      : '';
    page.controller = controller;
    page.loading = true;
    page.loadingMore = more;
    page.error = '';
    page.status = 0;
    page.retryMore = false;
    const current = () => revision === this.revision && this.nodes.get(path) === page && page.controller === controller;
    // The API bounds directory scans. Serialize actual requests, not just refresh callers.
    page.promise = this.queue.then(async () => {
      if (!current() || controller.signal.aborted) return;
      const params = new URLSearchParams({ path, sort, limit: '100' });
      if (dir === 'asc' || dir === 'desc') params.set('dir', dir);
      if (query) params.set('q', query);
      if (normalizedStatus) params.set('status', normalizedStatus);
      if (more) params.set('cursor', page.nextCursor);
      let changed = !silentRefresh;
      try {
        const requestedPages = more ? 1 : Math.max(1, page.refreshPages);
        const items = new Map(more ? page.items.map(file => [file.Path, file]) : []);
        const cursors = new Set();
        let data: LibraryResponse, pages = 0;
        do {
          data = await this.fetchPage(params, AbortSignal.any([controller.signal, AbortSignal.timeout(12000)]));
          if (!current() || controller.signal.aborted) return;
          if (!Array.isArray(data.items) || !Number.isInteger(data.total) || data.total < 0) throw new Error(t('Invalid file list response. Try refreshing.'));
          for (const file of data.items) items.set(file.Path, file);
          pages++;
          if (!data.nextCursor || pages >= requestedPages) break;
          if (cursors.has(data.nextCursor)) throw new Error(t('File list pagination did not advance. Try refreshing.'));
          cursors.add(data.nextCursor);
          params.set('cursor', data.nextCursor);
        } while (pages < requestedPages);
        // Replace a refreshed folder atomically, keeping its old rows on failure.
        const nextItems = [...items.values()];
        const nextCursor = data.nextCursor || '';
        const nextSummary = !path && data.summary && (!query || !this.rootSummary) ? data.summary : this.rootSummary;
        if (silentRefresh) {
          const nextSignature = JSON.stringify([nextItems, nextCursor, data.total, '', !path ? nextSummary : null]);
          changed = nextSignature !== prevSignature;
        }
        page.items = nextItems;
        page.nextCursor = nextCursor;
        page.total = data.total;
        if (!path && data.summary && (!query || !this.rootSummary)) this.rootSummary = data.summary;
        page.pages = more ? page.pages + pages : pages;
        page.refreshPages = 0;
        page.loaded = true;
      } catch (error) {
        if (!current() || controller.signal.aborted) return;
        page.error = errorMessage(error);
        page.status = error instanceof Error && 'status' in error && typeof error.status === 'number' ? error.status : 0;
        page.retryMore = more;
        changed = true;
      } finally {
        if (current()) {
          page.loading = false;
          page.loadingMore = false;
          page.refreshing = false;
          page.promise = null;
          page.controller = null;
          this.trim();
          if (changed) this.onChange();
        }
      }
    });
    this.queue = page.promise;
    if (!silentRefresh) this.onChange();
    return page.promise;
  }
}
