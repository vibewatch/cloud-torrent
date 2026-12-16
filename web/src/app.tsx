import { t, language, initializeLanguage } from './i18n.js';
import { awaitingArchive, buildSparklinePaths, bytes, canSeedTransfer, clamp, compactDuration, computeQueueSummary, defaultSortDirection, diskSortFor, downloadFinished, errorMessage, fileComplete, fileKind, fileReadiness, fileURL, isMedia, isTorrentActive, isTorrentPaused, isTorrentQueued, isVolatileTransferSort, normalizeLibrarySort, request, RequestError, sortTransferItems, torrentAttentionReason, type LibrarySortKey, type SortDirection } from './utils.js';
import { Player } from './player.js';
import { Fragment, type ButtonHTMLAttributes, type ReactNode } from 'react';
import { LibraryTree, type ActiveFileInfo, type UnifiedEntry } from './LibraryTree';
import { renderInto } from './render';
import { SettingsDomainPanels, type AdvancedSettingsDomain } from './SettingsDomainPanels';
import { DownloadsWorkbench } from './DownloadsWorkbench';
import { CommandPalette, ProfileSwitcherPopover } from './CommandPalette';
import { SavedViewsBar } from './SavedViewsBar';
import { $ } from './elements';
import { element as nativeElement } from './dom';
import type { AcquisitionTitleStatus, AppState, Torrent, TorrentFile, LibraryFile, Configuration, NetworkStatusResponse } from './types';
import { LibraryStore } from './library-store.js';
import { SearchView } from './search.js';
import { MovieView, validTitleStatus } from './movies.js';
import { setChineseMetadataActive } from './catalog-language.js';
import { MediaLibraryView } from './media-library.js';
import { enhanceUIControls, initializeActionMenus, positionPopover } from './ui-controls.js';
import { attachSearchHistory } from './search-history.js';
import { trackAction, trackPageView } from './telemetry.js';
import { MediaDirectorySettings, mediaSettings, sameMediaSettings } from './media-settings';
import { SettingsIntegrations, type SettingsTab } from './SettingsIntegrations';

initializeLanguage();
const reviewToolbars = new Map<Element, number>();
function updateReviewOffset() {
  const style = document.documentElement.style;
  const height = `${Math.max(0, ...reviewToolbars.values())}px`;
  if (style.getPropertyValue('--review-actions-height') !== height) style.setProperty('--review-actions-height', height);
}
const headerObserver = new ResizeObserver(entries => {
  for (const { target } of entries) {
    if (target.classList.contains('review-actions')) {
      if (reviewToolbars.has(target)) reviewToolbars.set(target, target.getBoundingClientRect().height);
      continue;
    }
    const property = target.classList.contains('app-header') ? '--app-header-height' :
      target.classList.contains('settings-actions') ? '--settings-actions-height' : '--library-heading-height';
    document.documentElement.style.setProperty(property, `${target.getBoundingClientRect().height}px`);
  }
  updateReviewOffset();
});
headerObserver.observe(document.querySelector('.app-header')!);
headerObserver.observe(document.querySelector('.library-heading')!);
headerObserver.observe(document.querySelector('.settings-actions')!);
const instanceStatus = $('instance-status'), instanceStatusToggle = $('instance-status-toggle');
function positionInstanceStatus() {
  if (instanceStatus.matches(':popover-open')) {
    positionPopover(instanceStatus, instanceStatusToggle, { align: 'end', prefer: 'below', maxWidth: 360 });
  }
}
function closeInstanceStatus() {
  if (instanceStatus.matches(':popover-open')) instanceStatus.hidePopover();
}
instanceStatus.addEventListener('toggle', event => {
  instanceStatusToggle.setAttribute('aria-expanded', String(event.newState === 'open'));
  if (event.newState === 'open') {
    positionInstanceStatus();
    $('instance-status-close').focus({ preventScroll: true });
  }
});
$('instance-status-close').addEventListener('click', () => {
  closeInstanceStatus();
  instanceStatusToggle.focus({ preventScroll: true });
});
function renderNetworkStatus() {
  const p2p = state.P2P;
  if (!p2p) {
    text('instance-p2p-bt', '—');
    text('instance-p2p-kad', '—');
    text('instance-p2p-ed2k', '—');
  } else {
    const liveNodes = p2p.btDhtNodesLive || 0;
    const btPortPart = p2p.btPort ? ` · :${p2p.btPort}` : '';
    text('instance-p2p-bt', liveNodes > 0 ? `${t`${liveNodes} nodes`}${btPortPart}` : `${t('Bootstrapping')}${btPortPart}`);
    const kadContacts = p2p.kadContacts || 0;
    const kadNat = p2p.kadFirewalled ? t('Firewalled') : (p2p.kadExternalIp ? t('Open') : t('Checking'));
    text('instance-p2p-kad', kadContacts > 0 ? `${t`${kadContacts} nodes`} · ${kadNat}` : t('Bootstrapping'));
    const totalSrv = p2p.ed2kServersTotal || 0;
    const healthySrv = p2p.ed2kServersHealthy || 0;
    const idTag = p2p.ed2kHighId ? ' · HighID' : '';
    text('instance-p2p-ed2k', totalSrv > 0 ? `${healthySrv}/${totalSrv} ${t('Healthy')}${idTag}` : '—');
  }
  const rl = state.RateLimit;
  if (rl?.active) {
    text('instance-rate-schedule', `${t('Active')} (${rl.window || ''})`);
  } else if (rl?.scheduled) {
    text('instance-rate-schedule', `${t('Scheduled')} (${rl.window || ''})`);
  } else {
    text('instance-rate-schedule', t('Off'));
  }
}
let networkRefreshing = false;
$('instance-network-refresh').addEventListener('click', () => {
  if (networkRefreshing) return;
  networkRefreshing = true;
  const btn = $('instance-network-refresh');
  btn.disabled = true;
  btn.textContent = t('Refreshing…');
  void (async () => {
    try {
      const resp = await request('/api/network/refresh', { method: 'POST', signal: AbortSignal.timeout(15000) });
      const body = await resp.json() as { started?: boolean; network?: NetworkStatusResponse };
      if (body.network?.p2p) state.P2P = body.network.p2p;
      if (body.network?.rateLimit) state.RateLimit = body.network.rateLimit;
      renderNetworkStatus();
      notice(body.started ? t('Network bootstrap refreshed.') : t('Network refresh is cooling down.'));
    } catch (error) {
      notice(t`Network refresh failed: ${errorMessage(error)}`, true);
    } finally {
      networkRefreshing = false;
      btn.disabled = false;
      btn.textContent = t('Refresh network');
    }
  })();
});
instanceStatus.addEventListener('keydown', event => {
  if (event.key !== 'Escape') return;
  event.preventDefault();
  closeInstanceStatus();
  instanceStatusToggle.focus({ preventScroll: true });
});
window.addEventListener('resize', positionInstanceStatus);
document.addEventListener('scroll', positionInstanceStatus, { capture: true, passive: true });
window.visualViewport?.addEventListener('resize', positionInstanceStatus);
window.visualViewport?.addEventListener('scroll', positionInstanceStatus);
new ResizeObserver(positionInstanceStatus).observe(instanceStatus);
let state: AppState = { Torrents: {}, Config: {}, Stats: {}, Media: {} };
let folder: string[] = [], pollTask: Promise<void> | null, pollTimer: ReturnType<typeof setTimeout> | undefined, configDraft: Configuration | undefined;
let settingsRevision = 0;
let settingsSaving = false;
let settingsSaved = false;
let mediaDraft = mediaSettings({});
let settingsReturn: { view: string; scroll: number } | undefined;
type View = 'library' | 'media' | 'movies' | 'discover' | 'settings';
type LibraryScope = 'all' | 'downloading' | 'completed' | 'attention' | 'seeding' | 'incomplete';
type UnfinishedSubfilter = 'all' | 'active' | 'queued' | 'paused';
let activeView: View = 'movies', libraryScope: LibraryScope = 'all', unfinishedSubfilter: UnfinishedSubfilter = 'all', stateLoaded = false, libraryOpenToken = 0, libraryResolvedPath: string | undefined, libraryRestoring = false;
let libraryNeedsRefresh = false;
let libraryRefreshedAt = 0;
let manualLibraryRefresh = false;
let lastRenderedTorrentsSignature = '';
let transferRequestSequence = 0;
let readiness: Map<string, boolean> | undefined;
function computeFileReadiness() {
  const ready = fileReadiness(state.Torrents);
  for (const [key, torrent] of Object.entries(state.Torrents || {})) {
    if (torrent.Review) continue;
    const hash = torrent.InfoHash || key;
    for (const file of torrentFiles(hash, torrent)) {
      ready.set(file.Path, ready.get(file.Path) !== false && fileComplete(file));
    }
  }
  return ready;
}
function fileReady(path: string, fallback = true) {
  readiness ??= computeFileReadiness();
  return readiness.get(path) ?? fallback;
}
const library = new LibraryStore(() => { if (activeView === 'library') renderLibrary(); });
const folderPositions = new Map<string, { scroll: number; query: string; sort: string; dir?: SortDirection }>();
const selectedFiles = new Set<string>();
const selectedTransfers = new Set<string>();
let selectingFiles = false, fileSearchTimer: ReturnType<typeof setTimeout> | undefined;
let librarySortDir: SortDirection = 'asc';
let stableTransferOrder = new Map<string, number>();
let lastVolatileSortAt = 0;
let lastSortContext = '';
let libraryHovered = false;
const SPEED_HISTORY_MAX = 60;
const speedHistory: number[] = [];
let lastSpeedSampleAt = 0;
let pendingMovePaths: string[] = [];

function currentLibrarySort(): LibrarySortKey {
  return normalizeLibrarySort($('library-sort').value);
}

function syncSortDirectionUI() {
  const btn = document.getElementById('library-sort-dir') as HTMLButtonElement | null;
  if (!btn) return;
  btn.dataset.dir = librarySortDir;
  const label = librarySortDir === 'asc' ? t('Ascending order (click to reverse)') : t('Descending order (click to reverse)');
  btn.setAttribute('aria-label', label);
  btn.title = label;
  btn.querySelector<HTMLElement>('[data-sort-icon="asc"]')?.toggleAttribute('hidden', librarySortDir !== 'asc');
  btn.querySelector<HTMLElement>('[data-sort-icon="desc"]')?.toggleAttribute('hidden', librarySortDir !== 'desc');
}

function resetSortJitter() {
  stableTransferOrder.clear();
  lastVolatileSortAt = 0;
  lastSortContext = '';
}

function saveScopeSortPreference(scope: LibraryScope, sort: LibrarySortKey, dir: SortDirection) {
  try {
    localStorage.setItem(`cloud-torrent:library-sort:${scope}`, JSON.stringify({ sort, dir }));
  } catch { /* ignore storage errors */ }
}

function loadScopeSortPreference(scope: LibraryScope): { sort: LibrarySortKey; dir: SortDirection } | null {
  try {
    const raw = localStorage.getItem(`cloud-torrent:library-sort:${scope}`);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as { sort?: string; dir?: string };
    const sort = normalizeLibrarySort(parsed.sort);
    const dir: SortDirection = parsed.dir === 'asc' || parsed.dir === 'desc' ? parsed.dir : defaultSortDirection(sort);
    return { sort, dir };
  } catch {
    return null;
  }
}

function applyTransferSortWithJitter(entries: UnifiedEntry[], sort: LibrarySortKey, dir: SortDirection, contextKey: string): UnifiedEntry[] {
  if (entries.length <= 1) {
    stableTransferOrder = new Map(entries.map((entry, idx) => [entry.key, idx]));
    lastSortContext = contextKey;
    return entries;
  }
  const now = Date.now();
  const keysChanged = entries.length !== stableTransferOrder.size || entries.some(entry => !stableTransferOrder.has(entry.key));
  const volatile = isVolatileTransferSort(sort);
  const shouldResort =
    !volatile ||
    contextKey !== lastSortContext ||
    keysChanged ||
    lastVolatileSortAt === 0 ||
    (!libraryHovered && now - lastVolatileSortAt >= 3000);
  if (!shouldResort) {
    return [...entries].sort((a, b) => (stableTransferOrder.get(a.key) ?? 0) - (stableTransferOrder.get(b.key) ?? 0));
  }
  const decorated = entries.map(entry => ({
    key: entry.key,
    name: entry.file?.Name || entry.torrent?.Name || entry.hash || entry.key,
    size: Number(entry.file?.Size) || 0,
    modified: entry.file?.Modified ? (Date.parse(entry.file.Modified) || 0) : 0,
    torrent: entry.torrent,
    entry,
  }));
  const sorted = sortTransferItems(decorated, sort, dir).map(item => item.entry);
  stableTransferOrder = new Map(sorted.map((entry, idx) => [entry.key, idx]));
  lastSortContext = contextKey;
  if (volatile) lastVolatileSortAt = now;
  return sorted;
}
interface TransferFiles {
  files: TorrentFile[]; signature?: string; loaded: boolean; loading: boolean;
  error: string; promise: Promise<void> | null; requestId: number;
}
const transferFiles = new Map<string, TransferFiles>();
const expandedTransfers = new Set<string>();
const reviewSelections = new Map<string, Set<string>>();
const reviewAutoExpanded = new Set<string>();
const pending = new Set<string>();
const retryable = (torrent: Torrent | undefined) => !!torrent?.Error || torrent?.Status === 'error';
const torrentFiles = (hash: string, _torrent?: Torrent) => transferFiles.get(hash)?.files || [];
type Action = { action?: string; hash?: string; path?: string; source?: string };
const operationKey = ({ action, hash, path, source }: Action) => hash ? `torrent:${hash}` :
  action?.startsWith('bulk-') ? 'bulk' : action?.startsWith('search-') ? `search:${source || ''}` : `${action}:${path || source || ''}`;
const busy = (data: Action) => pending.has(operationKey(data)) || (!!(data.hash || data.action?.startsWith('bulk-')) && pending.has('bulk'));
let playbackReturnScroll = 0;
let playerHostView: 'media' | 'library' | null = null;
const viewScrolls = new Map<View, number>();
let previousUnfinished = new Map<string, string>();
let lastTitleSpeed = '';
function syncMiniResumePill() {
  const pill = $('mini-resume-pill');
  const summary = playerHostView && playerHostView !== activeView ? player.activePlaybackSummary() : null;
  if (!summary) {
    pill.hidden = true;
    return;
  }
  text('mini-resume-title', summary.title);
  text('mini-resume-time', summary.time);
  pill.hidden = false;
}
function updateDocumentTitle(speedPrefix = lastTitleSpeed) {
  lastTitleSpeed = speedPrefix;
  const pageTitle = $('page-title').textContent || t('Cloud Torrent');
  const appTitle = state.Stats.Title || t('Cloud Torrent');
  document.title = speedPrefix ? `${speedPrefix} · ${pageTitle} · ${appTitle}` : `${pageTitle} · ${appTitle}`;
}
const player = new Player(() => state, open => {
  const review = activeView === 'media' || mediaLibraryView.inspection;
  const panel = $('player-dialog');
  const host = review && open ? $('media-player-slot') : $('library-workspace');
  if (panel.parentElement !== host) host.prepend(panel);
  playerHostView = open ? (activeView === 'media' ? 'media' : 'library') : null;
  if (open && !review && !$('library-workspace').classList.contains('playing')) playbackReturnScroll = scrollY;
  $('library-workspace').classList.toggle('playing', open && !review);
  $('library-workspace').hidden = activeView !== 'library' && (review || !open || playerHostView !== 'library');
  mediaLibraryView.renderDetail();
  syncMiniResumePill();
  if (!open && !review && matchMedia('(max-width: 700px)').matches && activeView === 'library') {
    requestAnimationFrame(() => window.scrollTo({ top: playbackReturnScroll, behavior: 'instant' }));
  }
});
const text = (id: string, value: unknown) => { if ($(id).textContent !== String(value)) $(id).textContent = String(value); };
type ButtonData = Record<string, string | number | boolean | undefined>;
const dataAttributes = (data: ButtonData) => Object.fromEntries(Object.entries(data).filter(([, value]) => value != null).map(([key, value]) => [`data-${key}`, String(value)]));
const button = (label: ReactNode, action: string, data: ButtonData = {}, style = 'small', props: ButtonHTMLAttributes<HTMLButtonElement> = {}) =>
  <button type="button" {...props} className={style} disabled={Boolean(props.disabled) || busy({ action, ...data })} data-action={action} {...dataAttributes(data)}>{label}</button>;
const searchView = new SearchView(button);
const movieView = new MovieView(button);
let mediaLibraryView: MediaLibraryView;
let noticeTimer: ReturnType<typeof setTimeout> | undefined;
let noticeRemaining = 0, noticeStarted = 0, noticeHovered = false;
function pauseNotice() {
  if (noticeTimer === undefined) return;
  clearTimeout(noticeTimer);
  noticeTimer = undefined;
  noticeRemaining = Math.max(0, noticeRemaining - (performance.now() - noticeStarted));
}
function dismissNotice() {
  pauseNotice();
  $('notice').hidden = true;
  noticeRemaining = 0;
  noticeHovered = false;
}
function resumeNotice() {
  const panel = $('notice');
  if (panel.hidden || noticeHovered || document.hidden || panel.contains(document.activeElement) || noticeTimer !== undefined) return;
  noticeStarted = performance.now();
  noticeTimer = setTimeout(dismissNotice, noticeRemaining);
}
function notice(message: string, error = false) {
  pauseNotice();
  const panel = $('notice');
  panel.classList.toggle('error', error);
  panel.setAttribute('role', error ? 'alert' : 'status');
  panel.firstElementChild!.textContent = message;
  panel.hidden = false;
  noticeRemaining = error ? 10000 : 5000;
  resumeNotice();
}
document.addEventListener('player-notice', event => notice((event as CustomEvent<string>).detail));
function clearPanelError(panel?: HTMLElement | null) {
  panel?.querySelector('.dialog-error')?.remove();
}
function report(error: unknown, panel?: HTMLElement) {
  const message = errorMessage(error);
  notice(message, true);
  if (panel && !panel.hidden) {
    let local = panel.querySelector<HTMLElement>('.dialog-error');
    if (!local) {
      local = nativeElement('div', { class: 'dialog-error' });
      const textEl = nativeElement('span', { class: 'dialog-error-text', role: 'alert' });
      const dismiss = nativeElement('button', {
        type: 'button',
        class: 'dialog-error-dismiss',
        'aria-label': t('Dismiss error'),
        'data-tooltip': t('Dismiss error'),
      }, '\u00d7');
      dismiss.addEventListener('click', () => local?.remove());
      local.append(textEl, dismiss);
      panel.append(local);
    }
    const textEl = local.querySelector('.dialog-error-text');
    if (textEl) textEl.textContent = message;
    else local.textContent = message;
  }
}
mediaLibraryView = new MediaLibraryView(player, notice, report, response =>
  confirmEmptyParents([response], document.querySelector<HTMLElement>('.main-nav [data-view="media"]')!));
document.addEventListener('file-media-imported', () => {
  libraryNeedsRefresh = true;
  if (activeView === 'library') void reloadLibrary();
});
function currentTorrentsSignature() {
  const cfg = `${Boolean(state.Config?.EnableSeeding)}:${Boolean(state.Config?.EnableUpload)}:${Number(state.Config?.CompletedRetentionHours) || 0}`;
  const torrents = state.Torrents;
  if (!torrents || !Object.keys(torrents).length) return `empty:${cfg}`;
  return `${cfg}|${JSON.stringify(torrents)}`;
}
function statusForScope(scope: LibraryScope) {
  return scope === 'completed' ? 'completed' : scope === 'incomplete' ? 'incomplete' : '';
}
function torrentRootName(hash: string, torrent: Torrent, diskNames?: Set<string>): string {
  if (torrent.RootPath) return torrent.RootPath.split('/')[0];
  const files = torrentFiles(hash, torrent);
  if (files[0]?.Path) return files[0].Path.split('/')[0];
  if (torrent.Name && diskNames?.has(torrent.Name)) return torrent.Name;
  return '';
}
function hashesForRootFolder(rootSegment: string): string[] {
  if (!rootSegment) return [];
  const matches: string[] = [];
  const diskNames = new Set([rootSegment]);
  for (const [key, torrent] of Object.entries(state.Torrents || {})) {
    const hash = torrent.InfoHash || key;
    if (!torrent.Review && torrentRootName(hash, torrent, diskNames) === rootSegment) matches.push(hash);
  }
  return matches;
}
function updateReviewSelection(hash: string, path: string, selected: boolean) {
  const selection = reviewSelections.get(hash) ?? new Set<string>();
  if (selected) selection.add(path); else selection.delete(path);
  reviewSelections.set(hash, selection);
  if (activeView === 'library') renderLibrary();
}
async function loadTorrentFiles(hash: string, { refresh = false, newerThan }: { refresh?: boolean; newerThan?: number } = {}): Promise<void> {
  if (!state.Torrents?.[hash]) return;
  const current = transferFiles.get(hash);
  // A mutation can reuse a poll only if that request started after it completed.
  if (newerThan != null && current && current.requestId > newerThan) { await current.promise; return; }
  if (current?.loading) {
    if (newerThan == null) { await current.promise; return; }
    await current.promise;
    return loadTorrentFiles(hash, { refresh: true, newerThan });
  }
  if (current?.loaded && !refresh) return;
  const entry: TransferFiles = { files: current?.files || [], signature: current?.signature, loaded: current?.loaded || false,
    loading: true, error: current?.error || '', promise: null, requestId: ++transferRequestSequence };
  transferFiles.set(hash, entry);
  if (!entry.loaded && activeView === 'library') renderLibrary();
  entry.promise = (async () => {
    let changed = !entry.loaded;
    try {
      const files = await (await request(`/api/torrent/files?hash=${encodeURIComponent(hash)}`, {
        signal: AbortSignal.timeout(12000), cache: 'no-store',
      })).json();
      if (!Array.isArray(files)) throw new Error(t('Invalid torrent file response.'));
      const signature = JSON.stringify(files);
      changed = changed || signature !== entry.signature || !!entry.error;
      entry.files = files;
      entry.signature = signature;
      entry.loaded = true;
      entry.error = '';
    } catch (error) {
      changed = changed || entry.error !== errorMessage(error);
      entry.error = errorMessage(error);
    } finally {
      entry.loading = false;
      entry.promise = null;
      readiness = undefined;
      if (changed && transferFiles.get(hash) === entry && activeView === 'library') renderLibrary();
    }
  })();
  return entry.promise;
}
const libraryPage = (path = '') => library.page(path);
function libraryItems(path = '') {
  return library.nodes.get(path)?.items || [];
}
function libraryFiles(path: string) {
  const parent = path.split('/').slice(0, -1).join('/');
  return libraryItems(parent).filter(file => !file.Directory)
    .map(file => ({ ...file, path: file.Path ?? `${parent}/${file.Name}`.replace(/^\//, '') }));
}
const fileMenus = initializeActionMenus($('library'));
const closeFileMenus = fileMenus.close;
const positionFileMenus = fileMenus.position;
function syncReviewToolbars() {
  for (const toolbar of reviewToolbars.keys()) {
    if (toolbar.isConnected) continue;
    headerObserver.unobserve(toolbar);
    reviewToolbars.delete(toolbar);
  }
  for (const toolbar of $('library').querySelectorAll('.review-actions')) {
    if (reviewToolbars.has(toolbar)) continue;
    reviewToolbars.set(toolbar, 0);
    headerObserver.observe(toolbar);
  }
  updateReviewOffset();
}
function renderLibrary() {
  lastRenderedTorrentsSignature = currentTorrentsSignature();
  const path = folder.join('/'), atRoot = !path, query = $('library-filter').value.trim().toLowerCase();
  const page = libraryPage(path);
  const loading = page.loading && (!page.refreshing || page.loadingMore);
  const firstError = page.error;
  $('add-dialog').hidden = activeView !== 'library' || !atRoot;
  $('status-strip').hidden = activeView !== 'library' || !atRoot;
  $('library-heading-title').hidden = !atRoot;
  text('library-heading-title', t('Downloads'));
  $('library-breadcrumbs').hidden = atRoot;
  $('library-scope-switch').hidden = !atRoot;
  $('library-up').hidden = atRoot;
  $('library-up').disabled = atRoot;
  $('library-refresh').hidden = false;
  $('library-refresh').disabled = loading || manualLibraryRefresh || libraryRestoring;
  $('library-filter-clear').hidden = !query;
  $('library').setAttribute('aria-busy', String(loading));

  if (!atRoot) {
    renderInto($('library-breadcrumbs'), <>
      {button(t('Download folder'), 'folder-toggle', { path: '' }, 'text-button')}
      {folder.length > 2 && <span aria-label={t('Earlier folders')}>/ …</span>}
      {folder.slice(-2).map((segment, offset) => {
        const index = Math.max(0, folder.length - 2) + offset;
        return <Fragment key={index}><span aria-hidden="true">/</span>
          {index === folder.length - 1 ? <span aria-current="location">{segment}</span> :
            button(segment, 'folder-toggle', { path: folder.slice(0, index + 1).join('/') }, 'text-button')}
        </Fragment>;
      })}
    </>);
  }

  const allTorrents = Object.entries(state.Torrents || {})
    .map(([key, torrent]) => [torrent.InfoHash || key, torrent] as [string, Torrent]);
  const unfinishedTorrents = allTorrents.filter(([, torrent]) => !downloadFinished(torrent));
  const finishedTorrents = allTorrents.filter(([, torrent]) => downloadFinished(torrent));
  const seedingTorrents = finishedTorrents.filter(([, torrent]) => torrent.Protocol !== 'http');

  for (const [hash, torrent] of allTorrents) {
    if (torrent.Review && torrent.Loaded && !reviewAutoExpanded.has(hash)) {
      expandedTransfers.add(hash);
      reviewAutoExpanded.add(hash);
    }
    const tFiles = torrentFiles(hash, torrent);
    if (torrent.Review && tFiles.length && !reviewSelections.has(hash)) {
      reviewSelections.set(hash, new Set(tFiles.filter(file => file.Selected !== false).map(file => file.Path)));
    }
    if (atRoot && torrent.Review && torrent.Loaded && !transferFiles.has(hash)) {
      void loadTorrentFiles(hash);
    }
  }

  const bulkBusy = pending.has('bulk') || [...pending].some(key => key.startsWith('torrent:'));
  const showBulk = atRoot && unfinishedTorrents.length > 0 && (libraryScope === 'all' || libraryScope === 'downloading');
  $('resume-all').hidden = !showBulk;
  $('pause-all').hidden = !showBulk;
  $('resume-all').disabled = bulkBusy || !unfinishedTorrents.some(([, torrent]) => !awaitingArchive(torrent) && !torrent.Review && (!torrent.Started || retryable(torrent)));
  $('pause-all').disabled = bulkBusy || !unfinishedTorrents.some(([, torrent]) => !awaitingArchive(torrent) && torrent.Started);

  const items = (folderPath: string) => libraryItems(folderPath);
  const rawRootItems = atRoot ? items('') : [];
  const diskByName = new Map(rawRootItems.map(file => [file.Name, file]));
  const diskNames = new Set(diskByName.keys());
  const diskKey = (file: LibraryFile) => file.Path ?? file.Name;

  const fusedUnfinishedByDisk = new Map<string, [string, Torrent]>();
  for (const [hash, torrent] of unfinishedTorrents) {
    if (torrent.Review) continue;
    const rootName = torrentRootName(hash, torrent, diskNames);
    if (rootName && diskByName.has(rootName) && !fusedUnfinishedByDisk.has(rootName)) {
      fusedUnfinishedByDisk.set(rootName, [hash, torrent]);
    }
  }
  const fusedFinishedByDisk = new Map<string, [string, Torrent]>();
  const unfusedFinished: [string, Torrent][] = [];
  for (const [hash, torrent] of finishedTorrents) {
    const rootName = torrentRootName(hash, torrent, diskNames);
    if (rootName && diskByName.has(rootName) && !fusedUnfinishedByDisk.has(rootName) && !fusedFinishedByDisk.has(rootName)) {
      fusedFinishedByDisk.set(rootName, [hash, torrent]);
    } else unfusedFinished.push([hash, torrent]);
  }

  const summary = library.rootSummary;
  const completedCount = summary ? summary.completed : (atRoot ? rawRootItems.filter(file => !file.Incomplete && fileReady(diskKey(file), file.Ready !== false) && !fusedUnfinishedByDisk.has(file.Name)).length : 0);
  const incompleteCount = summary ? summary.incomplete : (atRoot ? rawRootItems.filter(file => !!file.Incomplete && !fusedUnfinishedByDisk.has(file.Name)).length : 0);
  const downloadingCount = unfinishedTorrents.length;
  const activeSubCount = unfinishedTorrents.filter(([, torrent]) => isTorrentActive(torrent)).length;
  const queuedSubCount = unfinishedTorrents.filter(([, torrent]) => isTorrentQueued(torrent)).length;
  const pausedSubCount = unfinishedTorrents.filter(([, torrent]) => isTorrentPaused(torrent)).length;
  const attentionTorrents = allTorrents.filter(([, torrent]) => torrentAttentionReason(torrent) !== null);
  const attentionCount = attentionTorrents.length;
  const seedingCount = seedingTorrents.length;
  // Needs attention is an overlapping filter, never added on top of All (#42).
  const allTotalCount = completedCount + incompleteCount + downloadingCount;

  if (atRoot) {
    if (libraryScope === 'attention' && attentionCount === 0) libraryScope = 'all';
    for (const scopeButton of document.querySelectorAll<HTMLButtonElement>('[data-library-scope]')) {
      const scope = scopeButton.dataset.libraryScope as LibraryScope | undefined;
      if (!scope) continue;
      const isSelected = scope === libraryScope;
      if (scope === 'seeding') scopeButton.hidden = seedingCount === 0 && !state.Config?.EnableSeeding && !isSelected;
      if (scope === 'incomplete') scopeButton.hidden = incompleteCount === 0 && !isSelected;
      if (scope === 'attention') scopeButton.hidden = attentionCount === 0 && !isSelected;
      scopeButton.classList.toggle('active', isSelected);
      scopeButton.setAttribute('aria-pressed', String(isSelected));
      const base = scope === 'downloading' ? t('Unfinished') : scope === 'completed' ? t('Completed') :
        scope === 'attention' ? t('Needs attention') :
        scope === 'seeding' ? t('Seeding') : scope === 'incomplete' ? t('Incomplete') : t('All');
      const count = scope === 'downloading' ? downloadingCount : scope === 'completed' ? completedCount :
        scope === 'attention' ? attentionCount :
        scope === 'seeding' ? seedingCount : scope === 'incomplete' ? incompleteCount : allTotalCount;
      scopeButton.setAttribute('aria-label', base);
      scopeButton.textContent = allTotalCount > 0 || !!summary ? `${base} (${count})` : base;
    }
    const subBar = document.getElementById('library-unfinished-subfilters');
    if (subBar) {
      subBar.hidden = libraryScope !== 'downloading' || downloadingCount === 0;
      for (const btn of subBar.querySelectorAll<HTMLButtonElement>('[data-unfinished-sub]')) {
        const sub = btn.dataset.unfinishedSub as UnfinishedSubfilter | undefined;
        if (!sub) continue;
        const selected = sub === unfinishedSubfilter;
        btn.classList.toggle('active', selected);
        btn.setAttribute('aria-pressed', String(selected));
        const label = sub === 'active' ? t('Active') : sub === 'queued' ? t('Queued') : sub === 'paused' ? t('Paused') : t('All');
        const subCount = sub === 'active' ? activeSubCount : sub === 'queued' ? queuedSubCount : sub === 'paused' ? pausedSubCount : downloadingCount;
        btn.textContent = `${label} (${subCount})`;
      }
    }
  } else {
    const subBar = document.getElementById('library-unfinished-subfilters');
    if (subBar) subBar.hidden = true;
  }

  const matchesQuery = (primary?: string, secondary?: string) => !query ||
    (primary || '').toLowerCase().includes(query) || (secondary || '').toLowerCase().includes(query);

  const sortKey = currentLibrarySort();
  syncSortDirectionUI();
  const sortContext = `${libraryScope}:${unfinishedSubfilter}:${sortKey}:${librarySortDir}:${query}`;

  let rootEntries: UnifiedEntry[] | undefined;
  if (atRoot) {
    rootEntries = [];
    if (libraryScope === 'downloading') {
      for (const [hash, torrent] of unfinishedTorrents) {
        if (unfinishedSubfilter === 'active' && !isTorrentActive(torrent)) continue;
        if (unfinishedSubfilter === 'queued' && !isTorrentQueued(torrent)) continue;
        if (unfinishedSubfilter === 'paused' && !isTorrentPaused(torrent)) continue;
        const rootName = !torrent.Review ? torrentRootName(hash, torrent, diskNames) : '';
        const diskFile = rootName && fusedUnfinishedByDisk.get(rootName)?.[0] === hash ? diskByName.get(rootName) : undefined;
        if (!matchesQuery(diskFile?.Name, torrent.Name || hash)) continue;
        rootEntries.push(diskFile ? { key: diskKey(diskFile), file: diskFile, hash, torrent } : { key: hash, hash, torrent });
      }
      rootEntries = applyTransferSortWithJitter(rootEntries, sortKey, librarySortDir, sortContext);
    } else if (libraryScope === 'attention') {
      for (const [hash, torrent] of attentionTorrents) {
        const rootName = !torrent.Review ? torrentRootName(hash, torrent, diskNames) : '';
        const diskFile = rootName && (fusedUnfinishedByDisk.get(rootName)?.[0] === hash || fusedFinishedByDisk.get(rootName)?.[0] === hash)
          ? diskByName.get(rootName) : undefined;
        if (!matchesQuery(diskFile?.Name, torrent.Name || hash)) continue;
        rootEntries.push(diskFile ? { key: diskKey(diskFile), file: diskFile, hash, torrent } : { key: hash, hash, torrent });
      }
      rootEntries = applyTransferSortWithJitter(rootEntries, sortKey, librarySortDir, sortContext);
    } else if (libraryScope === 'seeding') {
      for (const [hash, torrent] of seedingTorrents) {
        const rootName = torrentRootName(hash, torrent, diskNames);
        const diskFile = rootName && fusedFinishedByDisk.get(rootName)?.[0] === hash ? diskByName.get(rootName) : undefined;
        if (!matchesQuery(diskFile?.Name, torrent.Name || hash)) continue;
        rootEntries.push(diskFile ? { key: diskKey(diskFile), file: diskFile, hash, torrent } : { key: hash, hash, torrent });
      }
      rootEntries = applyTransferSortWithJitter(rootEntries, sortKey, librarySortDir, sortContext);
    } else if (libraryScope === 'completed') {
      for (const file of rawRootItems) {
        const fused = fusedFinishedByDisk.get(file.Name);
        if (matchesQuery(file.Name, fused?.[1].Name || fused?.[0])) {
          rootEntries.push({ key: diskKey(file), file, hash: fused?.[0], torrent: fused?.[1] });
        }
      }
    } else if (libraryScope === 'incomplete') {
      for (const file of rawRootItems) {
        if (matchesQuery(file.Name)) rootEntries.push({ key: diskKey(file), file });
      }
    } else {
      const unfinishedEntries: UnifiedEntry[] = [];
      for (const [hash, torrent] of unfinishedTorrents) {
        const rootName = !torrent.Review ? torrentRootName(hash, torrent, diskNames) : '';
        const diskFile = rootName && fusedUnfinishedByDisk.get(rootName)?.[0] === hash ? diskByName.get(rootName) : undefined;
        if (!matchesQuery(diskFile?.Name, torrent.Name || hash)) continue;
        unfinishedEntries.push(diskFile ? { key: diskKey(diskFile), file: diskFile, hash, torrent } : { key: hash, hash, torrent });
      }
      rootEntries.push(...applyTransferSortWithJitter(unfinishedEntries, sortKey, librarySortDir, sortContext));
      for (const file of rawRootItems) {
        if (fusedUnfinishedByDisk.has(file.Name)) continue;
        const fused = fusedFinishedByDisk.get(file.Name);
        if (matchesQuery(file.Name, fused?.[1].Name || fused?.[0])) {
          rootEntries.push({ key: diskKey(file), file, hash: fused?.[0], torrent: fused?.[1] });
        }
      }
      for (const [hash, torrent] of unfusedFinished) {
        if (awaitingArchive(torrent) && matchesQuery(torrent.Name || hash)) {
          rootEntries.push({ key: hash, hash, torrent });
        }
      }
    }
  }

  const activeFilesByPath = new Map<string, ActiveFileInfo>();
  for (const [hash, torrent] of allTorrents) {
    if (torrent.Review) continue;
    for (const file of torrentFiles(hash, torrent)) {
      if (file.Path && (!activeFilesByPath.has(file.Path) || !downloadFinished(torrent))) {
        activeFilesByPath.set(file.Path, { hash, torrent, file });
      }
    }
  }
  const lookupActiveFile = (itemPath: string) => activeFilesByPath.get(itemPath);
  const lookupUnmatchedTorrentFiles = (folderPath: string, diskPaths: Set<string>) => {
    if (!folderPath) return [];
    const prefix = `${folderPath}/`;
    const result: ActiveFileInfo[] = [];
    for (const [filePath, info] of activeFilesByPath) {
      if (downloadFinished(info.torrent) || !filePath.startsWith(prefix)) continue;
      const rest = filePath.slice(prefix.length);
      if (!rest || rest.includes('/') || diskPaths.has(filePath)) continue;
      result.push(info);
    }
    return result;
  };

  const subfolderUnmatched = !atRoot ? lookupUnmatchedTorrentFiles(path,
    new Set(items(path).map(file => file.Path ?? `${path}/${file.Name}`.replace(/^\//, '')))).filter(info =>
    !query || info.file.Path.toLowerCase().includes(query)).length : 0;
  const subfolderShown = !atRoot ? items(path).filter(file => !query || file.Name.toLowerCase().includes(query)).length + subfolderUnmatched : 0;
  const shown = atRoot ? rootEntries!.length : subfolderShown;
  const usesDiskList = !atRoot || (libraryScope !== 'downloading' && libraryScope !== 'seeding');

  const queuePositions = new Map<string, number>();
  unfinishedTorrents
    .filter(([, torrent]) => isTorrentQueued(torrent))
    .sort(([ha, ta], [hb, tb]) =>
      ((Number(ta.QueueOrder) || Number.MAX_SAFE_INTEGER) - (Number(tb.QueueOrder) || Number.MAX_SAFE_INTEGER)) ||
      (ha < hb ? -1 : ha > hb ? 1 : 0))
    .forEach(([hash], idx) => queuePositions.set(hash, idx + 1));

  renderInto($('library'), <LibraryTree path={path} query={query} sort={diskSortFor(sortKey)} paginated={usesDiskList} library={library}
    config={state.Config} rootEntries={rootEntries} items={items} ready={fileReady}
    activeFile={lookupActiveFile} unmatchedTorrentFiles={lookupUnmatchedTorrentFiles}
    expandedTransfers={expandedTransfers} selections={reviewSelections} torrentFiles={torrentFiles}
    fileStates={transferFiles} selecting={selectingFiles} selected={selectedFiles} selectedTransfers={selectedTransfers} queuePositions={queuePositions} busy={busy}
    onSelection={updateReviewSelection} />);
  syncReviewToolbars();

  const visibleEntries = [...$('library').querySelectorAll<HTMLElement>('.library-entry')];
  const visibleDiskPaths = new Set(visibleEntries.map(entry => entry.dataset.filePath).filter((p): p is string => !!p));
  const visibleTransferHashes = new Set(visibleEntries.map(entry => entry.dataset.transferHash).filter((h): h is string => !!h));
  const visibleCompletedPaths = new Set(visibleEntries
    .filter(entry => entry.dataset.filePath && entry.dataset.completed === 'true')
    .map(entry => entry.dataset.filePath!));
  positionFileMenus();
  for (const selected of selectedFiles) if (!visibleDiskPaths.has(selected)) selectedFiles.delete(selected);
  for (const selected of selectedTransfers) if (!visibleTransferHashes.has(selected)) selectedTransfers.delete(selected);

  const hiddenTransfers = showBulk && !!query && unfinishedTorrents.some(([hash, torrent]) => {
    const rootName = !torrent.Review ? torrentRootName(hash, torrent, diskNames) : '';
    return !matchesQuery(rootName, torrent.Name || hash);
  });
  $('library-filter-help').hidden = !query;
  $('library-filter-help').textContent = hiddenTransfers ?
    t('Searches names in this folder. Resume all and Pause all still apply to hidden unfinished downloads.') :
    t('Searches names in this folder, including items not yet loaded. Subfolders are not searched.');
  for (const control of [$('resume-all'), $('pause-all')]) {
    if (hiddenTransfers) control.setAttribute('aria-describedby', 'library-filter-help');
    else control.removeAttribute('aria-describedby');
  }

  if (!atRoot) {
    text('library-count', `${shown} / ${page.total}`);
  } else if (libraryScope === 'downloading') {
    text('library-count', query ? t`${shown} of ${downloadingCount}` : downloadingCount);
  } else if (libraryScope === 'seeding') {
    text('library-count', query ? t`${shown} of ${seedingCount}` : seedingCount);
  } else {
    const scopeDiskTotal = page.total + (libraryScope === 'all' ? unfinishedTorrents.filter(([hash, torrent]) => {
      const rootName = !torrent.Review ? torrentRootName(hash, torrent, diskNames) : '';
      return (!rootName || !diskByName.has(rootName)) && matchesQuery('', torrent.Name || hash);
    }).length : 0);
    text('library-count', `${shown} / ${Math.max(shown, scopeDiskTotal)}`);
  }
  $('library-count').classList.toggle('sr-only', atRoot && !query);

  const listLoading = usesDiskList && loading && shown === 0;
  const listError = usesDiskList && !!firstError && shown === 0;
  $('library-empty').hidden = shown > 0 || listLoading || listError;
  if (!$('library-empty').hidden) {
    if (query) {
      text('library-empty-title', atRoot ? t('No matching files or downloads') : t('No matching files in this folder'));
      text('library-empty-description', t('Try another name or clear the search. Subfolders are not included.'));
      $('empty-search').hidden = true;
    } else if (!atRoot) {
      text('library-empty-title', t('This folder is empty'));
      text('library-empty-description', t('Your downloaded files appear here automatically.'));
      $('empty-search').hidden = true;
    } else if (libraryScope === 'downloading') {
      text('library-empty-title', t('No active downloads'));
      text('library-empty-description', allTotalCount > 0 ? t('Completed files remain available under All and Completed.') : t('Paste a magnet link above, drop a .torrent file, or search public indexes.'));
      $('empty-search').hidden = false;
    } else if (libraryScope === 'completed') {
      text('library-empty-title', t('No completed files yet'));
      text('library-empty-description', downloadingCount > 0 ? t('Active downloads appear here automatically as soon as verification finishes.') : t('Paste a magnet link above, drop a .torrent file, or search public indexes.'));
      $('empty-search').hidden = allTotalCount > 0;
    } else if (libraryScope === 'seeding') {
      const autoCompletes = !(state.Config?.EnableUpload && state.Config?.EnableSeeding) && !(Number(state.Config?.CompletedRetentionHours) > 0);
      text('library-empty-title', t('Nothing seeding right now'));
      text('library-empty-description', autoCompletes ? t('Completed download tasks finish automatically unless seeding or retention is enabled in Settings.') : t('Completed torrents that continue seeding appear here.'));
      $('empty-search').hidden = true;
    } else if (libraryScope === 'incomplete') {
      text('library-empty-title', t('No incomplete leftovers'));
      text('library-empty-description', t('Files kept when cancelling an unfinished download appear here for cleanup.'));
      $('empty-search').hidden = true;
    } else {
      text('library-empty-title', t('No files or downloads yet'));
      text('library-empty-description', t('Paste a magnet link above, drop a .torrent file, or browse Movies & TV to start downloading.'));
      $('empty-search').hidden = false;
    }
  }

  const completedBar = document.getElementById('library-completed-actions');
  if (completedBar) {
    completedBar.hidden = !atRoot || libraryScope !== 'completed' || visibleCompletedPaths.size === 0 || selectingFiles;
  }

  $('library-selection').hidden = !selectingFiles;
  const selectLabel = selectingFiles ? t('Done') : t('Select');
  const selectBtn = $('library-select');
  const hasSelectable = visibleDiskPaths.size > 0 || visibleTransferHashes.size > 0;
  selectBtn.hidden = false;
  selectBtn.disabled = !selectingFiles && !hasSelectable;
  selectBtn.setAttribute('aria-pressed', String(selectingFiles));
  selectBtn.setAttribute('aria-label', selectLabel);
  selectBtn.title = selectLabel;
  selectBtn.querySelector<HTMLElement>('[data-select-icon="select"]')?.toggleAttribute('hidden', selectingFiles);
  selectBtn.querySelector<HTMLElement>('[data-select-icon="done"]')?.toggleAttribute('hidden', !selectingFiles);

  // Deduplicate fused entries so a fused row counts as 1 selected item.
  const fusedSelectedHashes = new Set<string>();
  for (const entry of visibleEntries) {
    if (entry.dataset.filePath && entry.dataset.transferHash && selectedFiles.has(entry.dataset.filePath)) {
      fusedSelectedHashes.add(entry.dataset.transferHash);
    }
  }
  const pureSelectedTransfers = [...selectedTransfers].filter(h => !fusedSelectedHashes.has(h));
  const selectedTotalCount = selectedFiles.size + pureSelectedTransfers.length;
  const selectedTorrentObjs = [...selectedTransfers]
    .map(h => [h, state.Torrents?.[h]] as const)
    .filter((pair): pair is readonly [string, Torrent] => !!pair[1]);
  const unfinishedSelected = selectedTorrentObjs.filter(([, tr]) => !downloadFinished(tr) && !awaitingArchive(tr) && !tr.Review);
  const canBulkPrioritize = unfinishedSelected.some(([, tr]) => !(tr.Active && tr.QueueOrder === 1));
  const canBulkResume = unfinishedSelected.some(([, tr]) => !tr.Started || !!tr.Error || tr.Status === 'error');
  const canBulkPause = unfinishedSelected.some(([, tr]) => !!tr.Started);
  const canBulkReplace = selectedTorrentObjs.some(([, tr]) => !!torrentAttentionReason(tr));
  const selectedCompletedPaths = [...selectedFiles].filter(p => visibleCompletedPaths.has(p));

  text('library-selected-count', t`${selectedTotalCount} selected`);
  const bulkPrioritizeBtn = document.getElementById('library-bulk-prioritize') as HTMLButtonElement | null;
  const bulkResumeBtn = document.getElementById('library-bulk-resume') as HTMLButtonElement | null;
  const bulkPauseBtn = document.getElementById('library-bulk-pause') as HTMLButtonElement | null;
  const bulkReplaceBtn = document.getElementById('library-bulk-replace') as HTMLButtonElement | null;
  const moveSelectedBtn = document.getElementById('library-move-selected') as HTMLButtonElement | null;
  if (bulkPrioritizeBtn) { bulkPrioritizeBtn.hidden = !canBulkPrioritize; bulkPrioritizeBtn.disabled = !canBulkPrioritize; }
  if (bulkResumeBtn) { bulkResumeBtn.hidden = !canBulkResume; bulkResumeBtn.disabled = !canBulkResume; }
  if (bulkPauseBtn) { bulkPauseBtn.hidden = !canBulkPause; bulkPauseBtn.disabled = !canBulkPause; }
  if (bulkReplaceBtn) { bulkReplaceBtn.hidden = !canBulkReplace; bulkReplaceBtn.disabled = !canBulkReplace; }
  if (moveSelectedBtn) { moveSelectedBtn.hidden = selectedCompletedPaths.length === 0; moveSelectedBtn.disabled = selectedCompletedPaths.length === 0; }
  $('library-delete-selected').disabled = selectedTotalCount === 0;
  $('library-delete-selected').textContent = selectedFiles.size > 0 ? t('Delete selected') : t('Remove selected');
}
function invalidateLibrary() {
  library.invalidate({ preserve: true });
}
async function loadLibrary(path = '', more = false) {
  if (activeView !== 'library') return;
  const status = !path ? statusForScope(libraryScope) : '';
  const sort = currentLibrarySort();
  const diskSort = diskSortFor(sort);
  const diskDir = diskSort === sort ? librarySortDir : '';
  return library.load(path, more, diskSort, path === folder.join('/') ? $('library-filter').value.trim() : '', status, diskDir);
}
async function reloadLibrary(manual = false) {
  libraryRefreshedAt = Date.now();
  libraryNeedsRefresh = false;
  if (manual) {
    manualLibraryRefresh = true;
    renderLibrary();
  }
  invalidateLibrary();
  try {
    return await resumeLibrary(!manual);
  } finally {
    if (manual) {
      manualLibraryRefresh = false;
      if (activeView === 'library') renderLibrary();
    }
  }
}
function removeLibraryEntry(path: string) {
  if ($('library-details').dataset.path === path) $('library-details').hidden = true;
  const parent = path.split('/').slice(0, -1).join('/');
  const page = library.nodes.get(parent);
  if (page) {
    const remaining = page.items.filter(file => file.Path !== path);
    page.total = Math.max(0, page.total - (page.items.length - remaining.length));
    page.items = remaining;
  }
}
function pruneLibraryPath(path: string, updateURL = true) {
  library.forget(path);
  const activePath = folder.join('/');
  if (activePath === path || activePath.startsWith(path + '/')) {
    const parent = path.split('/').slice(0, -1).join('/');
    folder = parent ? parent.split('/') : [];
    libraryResolvedPath = parent;
    if (updateURL) setLibraryURL(parent, false);
  }
}
function setLibraryURL(path: string, push = true) {
  const url = new URL(location.href);
  url.searchParams.set('view', 'library');
  if (path) url.searchParams.set('path', path); else url.searchParams.delete('path');
  if (url.href !== location.href) history[push ? 'pushState' : 'replaceState'](null, '', url);
}
async function openLibraryPath(path: string) {
  const token = ++libraryOpenToken;
  libraryRestoring = true;
  library.cancel();
  library.expanded.clear();
  library.expanded.add(path);
  folder = path ? path.split('/').filter(Boolean) : [];
  selectedFiles.clear();
  selectedTransfers.clear();
  selectingFiles = false;
  $('library-details').hidden = true;
  if (folder[0]) {
    for (const hash of hashesForRootFolder(folder[0])) void loadTorrentFiles(hash);
  }
  try {
    renderLibrary();
    if (!libraryPage(path).loaded) await loadLibrary(path);
    if (token === libraryOpenToken) libraryResolvedPath = path;
  } finally {
    if (token === libraryOpenToken) {
      libraryRestoring = false;
      renderLibrary();
      window.scrollTo({ top: folderPositions.get(path)?.scroll || 0, behavior: 'instant' });
    }
  }
}
async function resumeLibrary(silent = false) {
  const path = folder.join('/'), revision = library.revision;
  async function resume(path: string): Promise<void> {
    if (activeView !== 'library' || revision !== library.revision) return;
    if (!libraryPage(path).loaded && !libraryPage(path).error) await loadLibrary(path);
    if (activeView !== 'library' || revision !== library.revision) return;
    for (const file of libraryItems(path)) {
      const child = file.Path ?? `${path}/${file.Name}`.replace(/^\//, '');
      if (file.Directory && library.expanded.has(child)) await resume(child);
    }
  }
  await resume(path);
  if (!silent) renderLibrary();
}
function rememberFolder() {
  folderPositions.set(folder.join('/'), { scroll: scrollY, query: $('library-filter').value, sort: $('library-sort').value, dir: librarySortDir });
  if (folderPositions.size > 32) folderPositions.delete(folderPositions.keys().next().value!);
}
async function toggleLibraryFolder(path: string) {
  rememberFolder();
  restoreFolderControls(path);
  setLibraryURL(path);
  await openLibraryPath(path);
}
async function expandLibraryFolder(path: string) {
  if (library.expanded.has(path)) library.collapse(path);
  else {
    library.expanded.add(path);
    for (const hash of hashesForRootFolder(path.split('/')[0])) void loadTorrentFiles(hash);
    if (!libraryPage(path).loaded) await loadLibrary(path);
  }
  renderLibrary();
}
function restoreFolderControls(path: string) {
  clearTimeout(fileSearchTimer);
  const position = folderPositions.get(path);
  const query = position?.query || '', sort = normalizeLibrarySort(position?.sort || $('library-sort').value);
  const nextDir = position?.dir || defaultSortDirection(sort);
  if ($('library-filter').value !== query || $('library-sort').value !== sort || librarySortDir !== nextDir) {
    library.invalidate();
    resetSortJitter();
  }
  librarySortDir = nextDir;
  $('library-filter').value = query;
  $('library-sort').value = sort;
  $('library-sort').dispatchEvent(new Event('custom-select-sync'));
  syncSortDirectionUI();
}
function navigate(view: string, path = folder.join('/'), push = true) {
  closeInstanceStatus();
  const nextView: View = ['library', 'media', 'movies', 'discover', 'settings'].includes(view) ? view as View : 'movies';
  const switching = nextView !== activeView;
  if (switching) {
    viewScrolls.set(activeView, window.scrollY);
    if (playerHostView === activeView) player.suspendForTabSwitch();
  }
  if ((nextView === 'media' || nextView === 'library') && mediaLibraryView.inspection) mediaLibraryView.leaveInspection();
  mediaLibraryView.closePreview();
  mediaLibraryView.actionMenus.close();
  closeFileMenus();
  closeConfirmation(false);
  movieView.closeDetails(false);
  if (activeView === 'library') rememberFolder();
  if (switching) clearPanelError($('add-dialog'));
  if (nextView === 'settings' && activeView !== 'settings') settingsReturn = { view: activeView, scroll: scrollY };
  const viewChanged = activeView !== nextView;
  activeView = nextView;
  if (viewChanged) trackPageView(activeView);
  const changed = folder.join('/') !== path;
  if (activeView === 'library') restoreFolderControls(path);
  folder = path ? path.split('/').filter(Boolean) : [];
  for (const nav of document.querySelectorAll<HTMLElement>('[data-view]')) {
    const selected = nav.dataset.view === activeView;
    nav.classList.toggle('active', selected);
    if (selected) nav.setAttribute('aria-current', 'page'); else nav.removeAttribute('aria-current');
  }
  for (const viewId of ['movies', 'discover', 'media', 'library']) $(`${viewId}-view`).hidden = activeView !== viewId;
  movieView.setVisible(activeView === 'movies');
  setChineseMetadataActive(activeView === 'movies' || activeView === 'media' || activeView === 'library');
  $('settings-dialog').hidden = activeView !== 'settings';
  $('settings-button').classList.toggle('active', activeView === 'settings');
  if (activeView === 'settings') {
    $('settings-button').setAttribute('aria-current', 'page');
    if (!configDraft && stateLoaded) initializeSettings();
  } else $('settings-button').removeAttribute('aria-current');
  $('library-workspace').hidden = activeView !== 'library';
  $('library-view').hidden = activeView !== 'library' || mediaLibraryView.inspection;
  $('file-media-inspector').hidden = activeView !== 'library' || !mediaLibraryView.inspection;
  text('page-title', { library: t('Downloads'), media: t('Media library'), movies: t('Movies & TV'), discover: t('Resource search'), settings: t('Settings') }[activeView]);
  updateDocumentTitle();
  syncMiniResumePill();
  if (activeView === 'settings') renderSettingsStatus();
  for (const id of ['add-dialog', 'status-strip']) $(id).hidden = activeView !== 'library' || folder.length > 0;
  if (activeView === 'discover') searchView.loadOptions();
  if (activeView === 'movies') movieView.load();
  if (activeView === 'media') mediaLibraryView.load(mediaLibraryView.items.length > 0);
  if (push) {
    const url = new URL(location.href);
    url.searchParams.set('view', activeView);
    if (folder.length) url.searchParams.set('path', folder.join('/')); else url.searchParams.delete('path');
    if (url.href !== location.href) history.pushState(null, '', url);
  }
  if (activeView === 'library') {
    if (libraryNeedsRefresh) reloadLibrary();
    else if (changed || libraryResolvedPath !== path) openLibraryPath(path);
    else { renderLibrary(); resumeLibrary(); }
  } else {
    libraryOpenToken++;
    libraryRestoring = false;
    library.cancel();
  }
  if (push) {
    const restoreForPlayer = switching && playerHostView === activeView && !!player.activePlaybackSummary();
    const restoredScroll = restoreForPlayer ? (viewScrolls.get(activeView) ?? 0) : 0;
    window.scrollTo({ top: restoredScroll, behavior: 'instant' });
  }
}
function restoreNavigation() {
  const params = new URLSearchParams(location.search);
  navigate(params.get('view') || 'movies', params.get('path') || '', false);
}
function renderAdd() {
  text('add-submit', $('add-review').checked ? t('Choose files') : t('Add torrent'));
}
function render() {
  renderAdd();
  if (activeView === 'settings' && !configDraft) initializeSettings();
  const torrents = Object.values(state.Torrents || {}), stats = state.Stats || {}, sys = stats.System || {};
  const queueSummary = computeQueueSummary(torrents);
  const totalDownloadRate = queueSummary.totalDownloadRate;
  const speed = `${bytes(totalDownloadRate)}/s`;
  const nowMs = Date.now();
  if (nowMs - lastSpeedSampleAt >= 900 || speedHistory.length === 0) {
    lastSpeedSampleAt = nowMs;
    speedHistory.push(totalDownloadRate);
    if (speedHistory.length > SPEED_HISTORY_MAX) speedHistory.shift();
  }
  updateDocumentTitle(totalDownloadRate > 0 ? `↓ ${speed}` : '');
  const currentUnfinished = new Map<string, string>();
  for (const torrent of torrents) {
    if (torrent.InfoHash && !downloadFinished(torrent)) {
      currentUnfinished.set(torrent.InfoHash, torrent.Name || torrent.InfoHash);
    }
  }
  if (previousUnfinished.size > 0 && typeof Notification === 'function' && Notification.permission === 'granted' &&
    document.hidden && localStorage.getItem('cloud-torrent:desktop-notify') === '1') {
    for (const [hash, name] of previousUnfinished) {
      if (!currentUnfinished.has(hash)) {
        const finished = state.Torrents?.[hash];
        if (finished && downloadFinished(finished)) {
          try {
            const n = new Notification(t('Download completed'), { body: name, icon: '/cloud-favicon.png' });
            n.onclick = () => { window.focus(); navigate('library', ''); n.close(); };
          } catch { /* ignore notification errors */ }
        }
      }
    }
  }
  previousUnfinished = currentUnfinished;
  const active = torrents.filter(torrent => isTorrentActive(torrent)).length;
  const unfinished = queueSummary.unfinishedCount;
  const completed = torrents.length - unfinished;
  text('stat-speed', speed);
  const queueEtaEl = document.getElementById('stat-queue-eta');
  if (queueEtaEl) {
    if (queueSummary.remainingBytes > 0) {
      const remText = bytes(queueSummary.remainingBytes);
      const durText = queueSummary.etaSeconds > 0 ? compactDuration(queueSummary.etaSeconds) : '';
      queueEtaEl.textContent = durText ? t`${remText} left · ~${durText}` : t`${remText} left`;
      queueEtaEl.hidden = false;
    } else {
      queueEtaEl.hidden = true;
    }
  }
  const sparkSvg = document.getElementById('stat-sparkline');
  const sparkArea = document.getElementById('stat-sparkline-area');
  const sparkLine = document.getElementById('stat-sparkline-line');
  const spark = buildSparklinePaths(speedHistory, 64, 20);
  if (sparkSvg && sparkArea && sparkLine) {
    const showSpark = speedHistory.length >= 2 && (spark.peak > 0 || unfinished > 0);
    sparkSvg.hidden = !showSpark;
    if (showSpark) {
      sparkLine.setAttribute('d', spark.linePath);
      sparkArea.setAttribute('d', spark.areaPath);
    }
  }
  const speedCell = document.getElementById('stat-speed-cell');
  if (speedCell) {
    const parts = [t`Current: ${speed}`];
    if (spark.peak > 0) parts.push(t`60s peak: ${bytes(spark.peak)}/s`);
    if (queueSummary.remainingBytes > 0) parts.push(t`Remaining: ${bytes(queueSummary.remainingBytes)}`);
    if (queueSummary.etaSeconds > 0) parts.push(t`Est. total: ${compactDuration(queueSummary.etaSeconds)}`);
    speedCell.title = parts.join(' · ');
  }
  const dlCap = Number(state.RateLimit?.downloadRateLimit) || Number(state.Config?.DownloadRateLimit) || 0;
  const speedCapBtn = $('stat-speed-cap');
  speedCapBtn.hidden = dlCap <= 0;
  if (dlCap > 0) speedCapBtn.textContent = t`Limit ${bytes(dlCap)}/s`;
  text('instance-download-speed', speed);
  text('stat-active', active);
  text('instance-active-downloads', active);
  text('stat-total', completed > 0 ? t('{0} unfinished · {1} completed', unfinished, completed) : t`${unfinished} unfinished downloads`);
  const navBadge = $('nav-download-badge');
  navBadge.hidden = unfinished === 0;
  text('nav-download-badge', unfinished);
  const statusDot = $('instance-status-dot');
  const degraded = !!(state.Health?.Warnings?.length || state.Health?.Status === 'degraded');
  statusDot.classList.toggle('warning', degraded);
  text('stat-storage', '—');
  text('instance-free-space', '—');
  text('stat-disk', t('Statistics unavailable'));
  text('stat-cpu', sys.set ? `${clamp(sys.cpu).toFixed(1)}%` : '—');
  text('stat-memory', sys.set ? `${bytes(sys.memoryUsed)} / ${bytes(sys.memoryTotal)}` : t('Statistics unavailable'));
  const diskFree = sys.diskFree ?? state.Health?.DiskFree ?? (sys.set ? Math.max(0, Number(sys.diskTotal) - Number(sys.diskUsed)) : null);
  if (diskFree != null) {
    text('stat-storage', bytes(diskFree));
    text('instance-free-space', bytes(diskFree));
    text('stat-disk', sys.set ? t`of ${bytes(sys.diskTotal)}` : 'available');
  }
  const warnings = state.Health?.Warnings || [];
  text('health-warning', warnings.map(w => t(w)).join(' · ') || (state.Health?.Status === 'degraded' ? t('Server health is degraded.') : ''));
  $('health-warning').hidden = !$('health-warning').textContent;
  const effectiveDown = state.RateLimit?.active ? state.RateLimit.downloadRateLimit : state.Config?.DownloadRateLimit;
  const effectiveUp = state.RateLimit?.active ? state.RateLimit.uploadRateLimit : state.Config?.UploadRateLimit;
  const caps = [[t('Download'), effectiveDown], [t('Upload'), effectiveUp]].filter(([, value]) => Number(value) > 0);
  const rateCap = $('rate-cap'), capDescription = caps.map(([name, value]) => `${name}: ${Math.round(Number(value) / 1024)} KiB/s`).join(' · ');
  rateCap.hidden = !caps.length;
  rateCap.textContent = state.RateLimit?.active ? t('Scheduled limit') : t('Speed limited');
  if (capDescription) rateCap.title = capDescription;
  else {
    rateCap.removeAttribute('title');
    rateCap.removeAttribute('data-tooltip');
  }
  renderNetworkStatus();
  text('version', `Cloud Torrent ${stats.Version || ''}`);
  const uptime = typeof stats.Uptime === 'string' ? Math.max(0, Math.floor((Date.now() - Date.parse(stats.Uptime)) / 3600000)) : null;
  text('system-details', `${stats.Runtime || ''}${sys.set ? t` · ${sys.goRoutines || 0} goroutines · ${bytes(sys.goMemory)} Go memory` : ''}${Number.isFinite(uptime) ? t` · Up ${uptime}h` : ''}`);
  document.title = `${$('page-title').textContent} · ${stats.Title || t('Cloud Torrent')}`;
  text('instance-title', stats.Title || 'Cloud Torrent');
  $('instance-title').title = stats.Title || 'Cloud Torrent';
  $('config-storage-directory').value = state.Storage?.ConfigDirectory || t('Set at startup with --config-path');
  const kpiStatus = document.getElementById('settings-kpi-status');
  const kpiDisk = document.getElementById('settings-kpi-disk');
  const kpiActive = document.getElementById('settings-kpi-active');
  const kpiLimit = document.getElementById('settings-kpi-limit');
  const kpiSummary = document.getElementById('settings-kpi-summary');
  const kpiDisclosure = document.getElementById('settings-overview-strip') as HTMLDetailsElement | null;
  const statusText = degraded ? t('Degraded') : t('Healthy');
  const diskText = diskFree != null ? bytes(diskFree) : '—';
  const activeText = `${active} / ${unfinished}`;
  const limitText = dlCap > 0 ? `${bytes(dlCap)}/s` : t('Unlimited');
  if (kpiStatus) kpiStatus.textContent = statusText;
  if (kpiDisk) kpiDisk.textContent = diskText;
  if (kpiActive) kpiActive.textContent = activeText;
  if (kpiLimit) kpiLimit.textContent = limitText;
  if (kpiSummary) kpiSummary.textContent = `${statusText} · ${diskText} ${t('free')} · ${active} ${t('Active')}`;
  if (kpiDisclosure && degraded && !kpiDisclosure.open) kpiDisclosure.open = true;
  positionInstanceStatus();
  if (activeView === 'library') {
    // Paginated rows are rendered by LibraryStore updates and navigation unless active torrent state changed.
    if (currentTorrentsSignature() !== lastRenderedTorrentsSignature) renderLibrary();
    const pages = [...library.nodes.entries()].filter(([path]) => path === folder.join('/') || library.expanded.has(path)).map(([, page]) => page);
    const torrents = Object.values(state.Torrents || {});
    const mayVerifyProgress = torrents.length === 0 || torrents.some(torrent =>
      torrent.Status === 'downloading' || torrent.Status === 'checking' ||
      (!torrent.Status && torrent.Started && !downloadFinished(torrent)));
    const readinessStale = mayVerifyProgress && Date.now() - libraryRefreshedAt >= 5000 &&
      pages.some(page => page.loaded && !page.error && page.items.some(file => file.Ready === false && !file.Incomplete));
    if ((libraryNeedsRefresh || readinessStale) && !libraryRestoring && !pages.some(page => page.loading)) {
      reloadLibrary();
      return;
    }
    const path = folder.join('/');
    if (libraryResolvedPath !== path && !libraryRestoring) {
      openLibraryPath(path);
      return;
    }
    const root = libraryPage(path);
    if (root && !root.loaded && !root.loading && !root.error && !libraryRestoring) loadLibrary(path);
  }
}
function updateLibraryState(previous: AppState) {
  if (!stateLoaded) return;
  if (previous.Media?.ReviewRevision !== state.Media?.ReviewRevision) libraryNeedsRefresh = true;
  if (previous.Config?.DownloadDirectory !== state.Config?.DownloadDirectory) {
    libraryOpenToken++; libraryRestoring = false; libraryNeedsRefresh = false;
    library.invalidate(); library.expanded.clear(); folderPositions.clear(); selectedFiles.clear();
    $('library-filter').value = '';
    $('library-details').hidden = true;
    folder = []; libraryResolvedPath = undefined;
    if (activeView === 'library') setLibraryURL('', false);
    return;
  }
  const selectionComplete = (torrent: Torrent) => {
    if (typeof torrent.Ready === 'boolean' || typeof torrent.SelectedReady === 'boolean') return torrent.Ready === true || torrent.SelectedReady === true;
    if (torrent.Status === 'checking') return false;
    if (['complete', 'seeding', 'selected-complete'].includes(torrent.Status || '')) return true;
    const size = Number(torrent.SelectedSize) > 0 ? torrent.SelectedSize : torrent.Size;
    const downloaded = Number(torrent.SelectedSize) > 0 ? torrent.SelectedDownloaded : torrent.Downloaded;
    return !!torrent.Loaded && Number(size) > 0 && Number(downloaded) >= Number(size);
  };
  const before = previous.Torrents || {}, after = state.Torrents || {};
  if (Object.entries(after).some(([hash, torrent]) => torrent.Loaded &&
    (!before[hash]?.Loaded || selectionComplete(torrent) !== selectionComplete(before[hash]))) ||
    Object.keys(before).some(hash => !after[hash])) libraryNeedsRefresh = true;
}
function poll(fresh = false): Promise<void> {
  if (document.hidden && fresh !== true) return Promise.resolve();
  // A mutation needs a snapshot requested after it finished, not an older in-flight poll.
  if (pollTask) return fresh === true ? pollTask.then(() => pollTask || poll(true)) : pollTask;
  clearTimeout(pollTimer);
  pollTask = (async () => {
    try {
      const result = await request('/api/state', { signal: AbortSignal.timeout(12000), cache: 'no-store' });
      const previous = state;
      state = await result.json();
      updateLibraryState(previous);
      searchView.updateTransfers(previous.Torrents || {}, state.Torrents || {});
      movieView.updateTransfers(previous.Torrents || {}, state.Torrents || {});
      for (const hash of transferFiles.keys()) if (!state.Torrents?.[hash]) transferFiles.delete(hash);
      for (const hash of [...expandedTransfers]) if (!state.Torrents?.[hash]) expandedTransfers.delete(hash);
      for (const hash of reviewSelections.keys()) if (!state.Torrents?.[hash]?.Review) reviewSelections.delete(hash);
      for (const hash of reviewAutoExpanded) if (!state.Torrents?.[hash]?.Review) reviewAutoExpanded.delete(hash);
      readiness = undefined;
      stateLoaded = true;
      render();
      if (activeView === 'library') {
        const refreshHashes = new Set<string>();
        for (const details of document.querySelectorAll<HTMLDetailsElement>('#library .torrent-files[open]')) {
          const hash = details.dataset.hash;
          if (hash) refreshHashes.add(hash);
        }
        for (const expandedPath of library.expanded) {
          if (!expandedPath) continue;
          for (const hash of hashesForRootFolder(expandedPath.split('/')[0])) refreshHashes.add(hash);
        }
        for (const hash of refreshHashes) void loadTorrentFiles(hash, { refresh: true });
      }
      text('connection', t('Connected')); $('connection').classList.add('online'); $('retry').hidden = true;
      $('instance-status-dot').classList.add('online'); $('instance-status-dot').classList.remove('offline');
      $('connection').removeAttribute('title');
      $('connection').removeAttribute('data-tooltip');
    } catch (error) {
      text('connection', t('Offline')); $('connection').classList.remove('online'); $('retry').hidden = false;
      $('instance-status-dot').classList.remove('online'); $('instance-status-dot').classList.add('offline');
      $('connection').title = t`Retrying automatically. ${errorMessage(error)}`;
    } finally {
      pollTask = null;
      if (!document.hidden) pollTimer = setTimeout(poll, 2000);
    }
  })();
  return pollTask;
}
async function mutate(url: string, body?: BodyInit, method = 'POST', onSuccess?: () => void) {
  const response = await request(url, { method, body, signal: AbortSignal.timeout(60000) });
  onSuccess?.();
  await poll(true);
  if (activeView === 'library') await reloadLibrary();
  return response;
}
async function openExistingTitle(status: AcquisitionTitleStatus): Promise<void> {
  if (status.state === 'library' && status.itemId) {
    if (status.storageState === 'staged') {
      navigate('library');
      await mediaLibraryView.inspect(status.itemId);
    } else {
      mediaLibraryView.selectItem(status.itemId);
      navigate('media');
    }
  } else if (status.state === 'downloading') {
    if (libraryScope !== 'all' && libraryScope !== 'downloading') libraryScope = 'all';
    navigate('library', '');
    const transfer = document.querySelector<HTMLElement>(`#library .library-entry[data-hash="${CSS.escape(status.infoHash || '')}"]`);
    transfer?.scrollIntoView({ block: 'nearest' });
    libraryEntryControl(transfer || undefined)?.focus({ preventScroll: true });
  } else notice(status.state === 'other-directory' ?
    t('Restore the original download directory to open this title.') : t('This title is being deleted. Please wait.'));
}
interface SecondaryConfirmation {
  label: string;
  perform: () => Promise<unknown>;
}
interface Confirmation {
  resolve: (result: boolean) => void; anchor: HTMLElement; neighbors: (string | undefined)[] | null;
  view: View; perform: () => Promise<unknown>; label: string;
  secondary?: SecondaryConfirmation; working: boolean;
}
let confirmation: Confirmation | null;
function focusLibraryControl(control: HTMLElement) {
  control.focus({ preventScroll: true });
  const bounds = control.getBoundingClientRect(), heading = document.querySelector('.library-heading')!.getBoundingClientRect();
  if (bounds.top < Math.max(0, heading.bottom) || bounds.bottom > innerHeight) control.scrollIntoView({ block: 'nearest' });
}
function libraryEntryControl(entry: Element | undefined) {
  return entry?.querySelector<HTMLElement>(':scope > .library-row .library-folder-toggle, :scope > .library-row button.library-file-target:not(:disabled), :scope > .library-row .row-action-icon:not(:disabled)');
}
function liveControl(anchor: HTMLElement | null) {
  if (!anchor) return null;
  if (anchor.isConnected) return anchor;
  return [...document.querySelectorAll<HTMLElement>(`[data-action="${anchor.dataset.action}"]`)].find(candidate =>
    ['hash', 'path', 'directory'].every(key => candidate.dataset[key] === anchor.dataset[key]));
}
function closeConfirmation(result: boolean) {
  if (!confirmation || confirmation.working) return;
  const { resolve, anchor, neighbors, view } = confirmation;
  confirmation = null;
  $('confirm-dialog').close();
  document.documentElement.classList.remove('confirming');
  document.documentElement.style.removeProperty('--scrollbar-width');
  resolve(result);
  setTimeout(() => {
    if (confirmation || activeView !== view) return;
    const live = liveControl(anchor);
    if (!result && live) {
      live.focus({ preventScroll: true });
      return;
    }
    if (neighbors) {
      const entries = new Map([...$('library').querySelectorAll<HTMLElement>('.library-entry')].map(entry => [entry.dataset.key, entry]));
      const next = neighbors.map(path => entries.get(path)).find(entry => entry?.getClientRects().length);
      focusLibraryControl(libraryEntryControl(next) || $('library-filter'));
    } else document.querySelector<HTMLElement>('[data-view][aria-current="page"]')?.focus({ preventScroll: true });
  }, 0);
}
function confirmAction(title: string, message: string, label: string, anchor: HTMLElement, perform: () => Promise<unknown>,
  options: { secondary?: SecondaryConfirmation; destructive?: boolean } = {}) {
  const { secondary, destructive = true } = options;
  if (anchor.closest('.file-action-list')) anchor = anchor.closest('.file-actions')?.querySelector<HTMLElement>('.file-actions-toggle') || anchor;
  closeConfirmation(false);
  const panel = $('confirm-dialog');
  const entry = anchor.closest<HTMLElement>('.library-entry');
  const entries = entry ? [...$('library').querySelectorAll<HTMLElement>('.library-entry')] : [];
  const index = entries.findIndex(candidate => candidate === entry);
  const neighbors = entry ? [entry.dataset.key, ...entries.slice(index + 1).filter(candidate => !entry.contains(candidate)).map(candidate => candidate.dataset.key), ...entries.slice(0, index).reverse().map(candidate => candidate.dataset.key)] : null;
  text('confirm-title', title); text('confirm-message', message); text('confirm-delete', label);
  text('confirm-cancel', t('Cancel'));
  $('confirm-delete').classList.toggle('danger', destructive);
  $('confirm-delete').classList.toggle('primary', !destructive);
  $('confirm-secondary').hidden = !secondary;
  $('confirm-secondary').disabled = !secondary;
  if (secondary) text('confirm-secondary', secondary.label);
  $('confirm-error').hidden = true;
  text('confirm-error', '');
  $('confirm-delete').disabled = false;
  $('confirm-cancel').disabled = false;
  panel.setAttribute('aria-busy', 'false');
  const promise = new Promise<boolean>(resolve => { confirmation = { resolve, anchor, neighbors, view: activeView, perform, label, secondary, working: false }; });
  document.documentElement.style.setProperty('--scrollbar-width', `${innerWidth - document.documentElement.clientWidth}px`);
  document.documentElement.classList.add('confirming');
  panel.showModal();
  $('confirm-cancel').focus({ preventScroll: true });
  return promise;
}
async function performConfirmation(choice: 'primary' | 'secondary' = 'primary') {
  if (!confirmation || confirmation.working) return;
  const current = confirmation;
  const actionPerform = choice === 'secondary' ? current.secondary?.perform : current.perform;
  if (!actionPerform) return;
  current.working = true;
  $('confirm-delete').disabled = true;
  $('confirm-secondary').disabled = true;
  $('confirm-cancel').disabled = true;
  $('confirm-dialog').setAttribute('aria-busy', 'true');
  $('confirm-error').hidden = true;
  text(choice === 'secondary' ? 'confirm-secondary' : 'confirm-delete', t('Working…'));
  try {
    await actionPerform();
    current.working = false;
    closeConfirmation(true);
  } catch (error) {
    text('confirm-error', errorMessage(error));
    $('confirm-error').hidden = false;
  } finally {
    current.working = false;
    $('confirm-dialog').setAttribute('aria-busy', 'false');
    $('confirm-delete').disabled = false;
    $('confirm-secondary').disabled = !current.secondary;
    $('confirm-cancel').disabled = false;
    text('confirm-delete', current.label);
    if (current.secondary) text('confirm-secondary', current.secondary.label);
    if (confirmation === current) $('confirm-cancel').focus({ preventScroll: true });
  }
}
async function confirmEmptyParents(responses: Response[], anchor: HTMLElement) {
  const parents = new Map<string, { encoded: string; item: string | null }>();
  for (const response of responses) {
    const encoded = response.headers.get('X-Cloud-Torrent-Empty-Parent');
    if (!encoded) continue;
    const item = response.headers.get('X-Cloud-Torrent-Empty-Parent-Item');
    parents.set(`${item || ''}:${encoded}`, { encoded, item });
  }
  for (const { encoded, item } of parents.values()) {
    const parent = decodeURIComponent(encoded);
    await confirmAction(t('Delete empty folder?'), t`“${parent}” is now empty. Delete this folder too?`, t('Delete folder'), anchor, async () => {
      try {
        await request(item ? `/api/media-library/${encodeURIComponent(item)}/empty-parent` : `${fileURL(parent)}?emptyOnly=1`,
          { method: 'DELETE', signal: AbortSignal.timeout(60000) });
      } catch (error) {
        if (!(error instanceof RequestError && error.status === 404)) throw error;
      }
      if (!item) {
        libraryOpenToken++; libraryRestoring = false;
        library.cancel();
        removeLibraryEntry(parent);
        pruneLibraryPath(parent);
      }
      await poll(true);
      if (activeView === 'library') await reloadLibrary();
    });
  }
}
function splitTransferSources(raw: string): string[] {
  const trimmed = raw.trim();
  if (!trimmed) return [];
  return trimmed.split(/\s+(?=(?:magnet:\?|ed2k:\/\/\||https?:\/\/))/i).map(part => part.trim()).filter(Boolean);
}
function isValidHTTPTransferURL(raw: string): URL | null {
  const url = URL.canParse(raw) ? new URL(raw) : null;
  if (!url || !['http:', 'https:'].includes(url.protocol) || url.username || url.password || /\s/.test(raw)) return null;
  return url;
}
function isSupportedTransferSource(token: string): boolean {
  return /^magnet:\?/i.test(token) || /^ed2k:\/\/\|(?:file|server|serverlist)\|/i.test(token) || !!isValidHTTPTransferURL(token);
}
function isAutoPasteTransferPayload(raw: string): boolean {
  const parts = splitTransferSources(raw);
  return parts.length > 0 && parts.every(part =>
    /^magnet:\?/i.test(part) ||
    /^ed2k:\/\/\|(?:file|server|serverlist)\|/i.test(part) ||
    (/^https?:\/\/\S+\.(?:torrent|met(?:\.gz)?)(?:[?#]\S*)?$/i.test(part) && !!isValidHTTPTransferURL(part)));
}
async function addSource(source: string, review = false) {
  source = source.trim();
  const suffix = review ? '?review=1' : '';
  const parts = splitTransferSources(source);
  if (parts.length > 0 && parts.every(part => /^magnet:\?/i.test(part) && !/\s/.test(part))) {
    return mutate(`/api/magnet${suffix}`, parts.join('\n'));
  }
  if (parts.length > 0 && parts.every(part => /^ed2k:\/\/\|(?:file|server|serverlist)\|/i.test(part))) {
    return mutate(`/api/ed2k${suffix}`, parts.join('\n'));
  }
  if (parts.length === 1) {
    const url = isValidHTTPTransferURL(parts[0]);
    if (url) return mutate(`/api/url${suffix}`, url.href);
  } else if (parts.length > 1 && parts.every(isSupportedTransferSource)) {
    return mutate(`/api/url${suffix}`, parts.join('\n'));
  }
  throw new Error(t('Use a magnet link, eD2K link, or HTTP(S) URL without embedded credentials.'));
}
function transferAddedNotice(protocol: string | null | undefined, review: boolean, rawSource = ''): string {
  if (protocol === 'ed2k') {
    if (!/ed2k:\/\/\|file\|/i.test(rawSource) && (/ed2k:\/\/\|(?:server|serverlist)\|/i.test(rawSource) || /^https?:\/\/\S+\.met(?:\.gz)?(?:[?#]\S*)?$/i.test(rawSource.trim()))) {
      return t('eD2K server list updated.');
    }
    return review ? t('eD2K download added. Choose files when ready.') : t('eD2K download added to transfers.');
  }
  if (protocol === 'http') return review ? t('HTTP download added. Choose files when ready.') : t('HTTP download added to transfers.');
  return review ? t('Torrent added. Choose files when the file list is ready.') : t('Torrent added to transfers.');
}
async function upload(files: File[]) {
  const errors = [];
  const review = $('add-review').checked;
  const suffix = review ? '?review=1' : '';
  for (const file of files) {
    if (!file.name.toLowerCase().endsWith('.torrent')) { errors.push(t`${file.name}: choose a .torrent file.`); continue; }
    try { await mutate(`/api/torrentfile${suffix}`, file); } catch (error) { errors.push(`${file.name}: ${errorMessage(error)}`); }
  }
  $('torrent-upload').value = '';
  if (errors.length) report(new Error(errors.join(' ')), $('add-dialog').hidden ? undefined : $('add-dialog'));
  else {
    clearPanelError($('add-dialog'));
    notice(review ?
      t`Added ${files.length} torrent file${files.length === 1 ? '' : 's'}. Choose files when ready.` :
      t`Added ${files.length} torrent file${files.length === 1 ? '' : 's'}.`);
  }
}
document.addEventListener('click', async event => {
  if (!(event.target instanceof Element)) return;
  const target = event.target.closest<HTMLButtonElement>('[data-action]');
  if (!target || target.disabled || busy(target.dataset)) return;
  const { action = '', hash = '', path = '', source = '' } = target.dataset;
  const catalogId = target.dataset.id;
  const catalogKind = target.dataset.kind === 'series' ? 'series' : 'movie';
  if (action.startsWith('catalog-') && action !== 'catalog-status' && !catalogId) {
    report(new Error('Catalog action is missing its release ID.'));
    return;
  }
  if (action === 'open-library') { navigate('library'); return; }
  if (action === 'open-media-library') { navigate('media'); return; }
  if (action === 'open-storage') { setSettingsTab('storage'); navigate('settings'); return; }
  if (action === 'torrent-replace-source') {
    try {
      const res = await request(`/api/torrents/${encodeURIComponent(hash)}/replace-source`, { method: 'POST' });
      const data = await res.json() as { replacement?: { name?: string }; originalPreserved?: boolean };
      notice(data.originalPreserved
        ? t`Swapped to healthier source: ${data.replacement?.name || hash} (original preserved)`
        : t`Swapped to healthier source: ${data.replacement?.name || hash}`);
      await poll(true);
    } catch (err) {
      report(err);
    }
    return;
  }
  if (action === 'torrent-rollback-source') {
    try {
      await request(`/api/torrents/${encodeURIComponent(hash)}/rollback-source`, { method: 'POST' });
      notice(t('Restored original download task.'));
      await poll(true);
    } catch (err) {
      report(err);
    }
    return;
  }
  if (action === 'torrent-prioritize') {
    try {
      await request(`/api/torrents/${encodeURIComponent(hash)}/prioritize`, { method: 'POST' });
      resetSortJitter();
      notice(t('Moved to top of download queue.'));
      await poll(true);
    } catch (err) {
      report(err);
    }
    return;
  }
  if (action === 'transfer-select') {
    if (selectedTransfers.has(hash)) selectedTransfers.delete(hash); else selectedTransfers.add(hash);
    renderLibrary();
    return;
  }
  if (action === 'torrent-stream') {
    const torrent = state.Torrents?.[hash];
    if (torrent && !transferFiles.get(hash)?.loaded) {
      try { await loadTorrentFiles(hash); } catch { /* fall back */ }
    }
    const files = torrent ? torrentFiles(hash, torrent) : [];
    const playable = files
      .filter(f => isMedia(f.Path))
      .sort((a, b) => (Number(b.Size) || 0) - (Number(a.Size) || 0))[0];
    if (playable) {
      await player.open(playable.Path, [playable.Path], true, target, {
        title: playable.Path.split('/').pop() || torrent?.Name || hash,
        contentURL: `/api/stream/${playable.Path.split('/').map(encodeURIComponent).join('/')}`,
        fileName: playable.Path,
        streamMode: true,
      });
    } else {
      notice(t('No playable audio or video files in this torrent'), true);
    }
    return;
  }
  if (action === 'torrent-open-files') {
    const torrent = state.Torrents?.[hash];
    if (torrent && !transferFiles.get(hash)?.loaded) {
      try { await loadTorrentFiles(hash); } catch { /* fall back to root download folder */ }
    }
    const files = torrent ? torrentFiles(hash, torrent) : [];
    const first = files[0]?.Path || '';
    const candidate = first.includes('/') ? first.split('/')[0] : '';
    let targetPath = '';
    if (candidate) {
      try {
        await request(`/api/library?path=${encodeURIComponent(candidate)}&limit=1`, { signal: AbortSignal.timeout(8000), cache: 'no-store' });
        targetPath = candidate;
      } catch { targetPath = ''; }
    }
    navigate('library', targetPath);
    return;
  }
  if (action === 'file-review' || action === 'folder-review') {
    if (!catalogId) { report(new Error(t('Review item is unavailable. Refresh the library.'))); return; }
    await mediaLibraryView.inspect(catalogId, target.dataset.folder === 'true');
    return;
  }
  if (action === 'file-select') {
    const nextSelected = !selectedFiles.has(path);
    if (nextSelected) {
      selectedFiles.add(path);
      if (hash) selectedTransfers.add(hash);
    } else {
      selectedFiles.delete(path);
      if (hash) selectedTransfers.delete(hash);
    }
    renderLibrary();
    return;
  }
  if (action === 'file-details-close') { $('library-details').hidden = true; return; }
  if (action === 'file-details') {
    const parent = path.split('/').slice(0, -1).join('/');
    const file = libraryItems(parent).find(file => (file.Path ?? `${parent}/${file.Name}`.replace(/^\//, '')) === path);
    if (!file) return;
    const ready = fileReady(path, file.Ready !== false);
    $('library-details').dataset.path = path;
    renderInto($('library-details'), <>
      <div className="panel-heading"><h3>{file.Name}</h3>{button(t('Close details'), 'file-details-close')}</div>
      <p>{path}</p>
      <p className="muted">{file.Directory ? t('Folder') : `${t(fileKind(path).replace(/^./, character => character.toUpperCase()))} · ${bytes(file.Size)}`}</p>
      {!ready ? <p className="not-ready">{t('Downloading or verifying. Available when verification finishes.')}</p> :
        <a className="button" href={`${fileURL(path)}?save=1`}>{file.Directory ? t('Save ZIP to device') : t('Save to device')}</a>}
      {ready && !file.Directory && /\.(png|jpe?g|webp|gif|avif)$/i.test(path) &&
        <img src={fileURL(path)} alt={file.Name} className="file-image-preview" />}
    </>);
    $('library-details').hidden = false;
    $('library-details').scrollIntoView({ block: 'nearest' });
    $('library-details').querySelector('button')?.focus({ preventScroll: true });
    return;
  }
  if (action === 'view-transfers') {
    if (libraryScope !== 'all' && libraryScope !== 'downloading') libraryScope = 'all';
    navigate('library', '');
    return;
  }
  if (action === 'catalog-search') {
    navigate('discover');
    try {
      if (!target.dataset.query) throw new Error('Catalog search query is missing.');
      await searchView.searchFor(target.dataset.query, target.dataset.category || '', {
        id: catalogId,
        kind: target.dataset.kind,
        'another-version': target.dataset.anotherVersion === 'true',
      });
    } catch (error) {
      report(error);
    }
    return;
  }
  if (action === 'catalog-status') {
    await movieView.refreshTitles();
    return;
  }
  if (action === 'catalog-another') {
    movieView.allowAnotherVersion(catalogId!, catalogKind);
    return;
  }
  if (action === 'catalog-existing') {
    await movieView.refreshTitles();
    if (movieView.titlesError) { report(new Error(movieView.titlesError)); return; }
    const status = movieView.titles.get(`${catalogKind}:${catalogId}`);
    if (status) await openExistingTitle(status);
    else movieView.openDetails(catalogId!, catalogKind, target);
    return;
  }
  if (action === 'catalog-downloads') {
    await movieView.loadDownloads(catalogId!, catalogKind);
    return;
  }
  if (action === 'catalog-details') {
    movieView.openDetails(catalogId!, catalogKind, target);
    return;
  }
  if (action === 'catalog-season') {
    movieView.openSeason(catalogId!, target);
    return;
  }
  if (action === 'catalog-episode') {
    movieView.selectEpisode(catalogId!);
    return;
  }
  if (action === 'folder-toggle') {
    await toggleLibraryFolder(path);
    return;
  }
  if (action === 'folder-expand') { await expandLibraryFolder(path); return; }
  const key = operationKey(target.dataset);
  pending.add(key);
  if (activeView === 'library') renderLibrary();
  if (action === 'search-add' || action === 'search-review') {
    searchView.renderResults();
  }
  if (action === 'catalog-add' || action === 'catalog-review') movieView.setPending(source, true);
  try {
    if (action === 'folder-retry' || action === 'library-more') {
      const more = action === 'library-more' || libraryPage(path).retryMore;
      const previous = new Set(libraryItems(path).map(item => item.Path ?? item.Name));
      await loadLibrary(path, more);
      if (action === 'folder-retry' && activeView === 'library') await resumeLibrary();
      if (more && activeView === 'library' && (document.activeElement === target || document.activeElement === document.body)) {
        const added = new Set(libraryItems(path).filter(item => !previous.has(item.Path ?? item.Name)).map(item => item.Path ?? item.Name));
        const entry = [...$('library').querySelectorAll<HTMLElement>('.library-entry')].find(node => node.dataset.key && added.has(node.dataset.key));
        const control = libraryEntryControl(entry);
        if (control) focusLibraryControl(control);
      }
    }
    else if (action === 'play') {
      if (target.dataset.ready === 'false' || !fileReady(path)) throw new Error(t('This file is not ready. Wait for the download and verification to finish.'));
      const playlist = libraryFiles(path).filter(file => isMedia(file.path) && fileReady(file.path, file.Ready !== false)).map(file => file.path);
      if (!playlist.includes(path)) playlist.push(path);
      const opener = target.closest('.file-actions')?.querySelector<HTMLElement>('.file-actions-toggle') || target;
      if (activeView !== 'library') navigate('library', path.split('/').slice(0, -1).join('/'));
      await player.open(path, playlist, true, opener);
    } else if (action === 'stream') {
      const opener = target.closest('.file-actions')?.querySelector<HTMLElement>('.file-actions-toggle') || target;
      if (activeView !== 'library') navigate('library', path.split('/').slice(0, -1).join('/'));
      await player.open(path, [path], true, opener, {
        title: path.split('/').pop() || path,
        contentURL: `/api/stream/${path.split('/').map(encodeURIComponent).join('/')}`,
        fileName: path,
        streamMode: true,
      });
    } else if (action.startsWith('bulk-')) await mutate('/api/torrents?unfinished=1', action === 'bulk-start' ? 'start' : 'stop');
    else if (action === 'files-retry') {
      await loadTorrentFiles(hash, { refresh: true });
    } else if (action === 'review-open') {
      expandedTransfers.add(hash);
      await loadTorrentFiles(hash);
    } else if (action === 'review-all' || action === 'review-none') {
      const files = torrentFiles(hash, state.Torrents[hash]);
      reviewSelections.set(hash, new Set(action === 'review-all' ? files.map(file => file.Path) : []));
      if (activeView === 'library') renderLibrary();
    } else if (action === 'review-confirm') {
      const files = torrentFiles(hash, state.Torrents[hash]);
      const draft = reviewSelections.get(hash) || new Set();
      const selected = files.flatMap((file, index) => draft.has(file.Path) ? [index] : []);
      const excluded = files.flatMap((file, index) => draft.has(file.Path) ? [] : [index]);
      const selection = excluded.length < selected.length ?
        { infoHash: hash, all: true, excludeIndices: excluded } :
        { infoHash: hash, all: false, fileIndices: selected };
      await mutate('/api/selection', JSON.stringify(selection));
      reviewSelections.delete(hash);
      notice(t('Download started with the selected files.'));
    }
    else if (action === 'torrent-toggle') {
      if (awaitingArchive(state.Torrents[hash])) throw new Error(t('Library imports are retried automatically.'));
      await mutate('/api/torrent', `${state.Torrents[hash]?.Started && !retryable(state.Torrents[hash]) ? 'stop' : 'start'}:${hash}`);
    }
    else if (action === 'file-toggle') {
      if (awaitingArchive(state.Torrents[hash])) throw new Error(t('Library imports are retried automatically.'));
      const file = torrentFiles(hash, state.Torrents[hash]).find(file => file.Path === path);
      let newerThan;
      await mutate('/api/file', `${file?.Started ? 'stop' : 'start'}:${hash}:${path}`, 'POST', () => { newerThan = transferRequestSequence; });
      await loadTorrentFiles(hash, { refresh: true, newerThan });
    } else if (action === 'copy-hash' && hash) {
      try {
        await navigator.clipboard.writeText(hash);
        notice(t('Infohash copied'));
      } catch {
        notice(t('Could not copy to clipboard'), true);
      }
    } else if (action === 'torrent-delete') {
      const torrent = state.Torrents?.[hash];
      const name = torrent?.Name || hash;
      const diskNames = new Set(libraryItems('').map(item => item.Name));
      const rootName = torrent && !torrent.Review ? torrentRootName(hash, torrent, diskNames) : '';
      const hasDiskData = !!torrent && !torrent.Review && torrent.Loaded !== false &&
        (Number(torrent.Downloaded) > 0 || (!!rootName && diskNames.has(rootName)));
      if (torrent && downloadFinished(torrent)) {
        const seeding = canSeedTransfer(torrent, state.Config);
        await confirmAction(
          seeding ? t('Stop seeding?') : t('Remove download task?'),
          seeding ? t`Stop seeding “${name}”? Your downloaded files will stay in Downloads.` :
            t`Remove “${name}” from the transfer list? Your downloaded files will stay in Downloads.`,
          seeding ? t('Stop seeding') : t('Remove download task'),
          target,
          () => mutate('/api/torrent', `delete:${hash}`), { destructive: false });
      } else if (hasDiskData) {
        await confirmAction(t('Cancel download?'), t`“${name}” is not finished yet. Delete its incomplete files, or keep them in Downloads?`, t('Cancel & delete files'), target,
          async () => {
            if (rootName) await player.closeForDelete(rootName);
            await mutate('/api/torrent', `purge:${hash}`, 'POST', () => {
              if (rootName) selectedFiles.delete(rootName);
            });
          },
          { secondary: { label: t('Keep incomplete files'), perform: () => mutate('/api/torrent', `delete:${hash}`) } });
      } else {
        await confirmAction(t('Cancel download?'), t`Cancel “${name}” and remove this download?`, t('Cancel download'), target,
          () => mutate('/api/torrent', `purge:${hash}`));
      }
    } else if (action === 'download-delete') {
      const deleted: Response[] = [];
      await confirmAction(t('Delete downloaded files?'), t`Permanently delete “${path}”${target.dataset.directory === 'true' ? t(' and all its contents') : ''}? Any transfer using these files will also be removed. This cannot be undone.`, t('Delete permanently'), target, async () => {
        await player.closeForDelete(path);
        try {
          const response = await mutate(`${fileURL(path)}?removeTorrents=1`, undefined, 'DELETE', () => {
            libraryOpenToken++; libraryRestoring = false;
            library.cancel();
            removeLibraryEntry(path);
            pruneLibraryPath(path);
          });
          deleted.push(response);
          if (response.status === 202) notice(t('Removed from the file list. Disk cleanup will retry automatically.'));
        }
        catch (error) {
          if (error instanceof RequestError && error.status === 409) throw new Error(t`${errorMessage(error)}. Wait for pending torrent metadata or close other players before retrying.`);
          throw error;
        }
      });
      await confirmEmptyParents(deleted, target);
    } else if (action === 'search-add' || action === 'catalog-add') {
      const beforeHashes = new Set(Object.keys(state.Torrents));
      let addedProtocol: string | null = /^ed2k:\/\//i.test(source) ? 'ed2k' : null;
      let addedHash = '';
      if (target.dataset.id && target.dataset.kind) {
        const resp = await mutate('/api/acquisitions', JSON.stringify({
          source, catalogId: target.dataset.id, kind: target.dataset.kind, review: false,
          anotherVersion: target.dataset.anotherVersion === 'true',
        }));
        addedProtocol = resp.headers.get('X-Transfer-Protocol') || addedProtocol;
        try {
          const payload = await resp.clone().json() as { infoHash?: string };
          if (typeof payload?.infoHash === 'string') addedHash = payload.infoHash;
        } catch { /* ignore non-JSON */ }
      } else {
        const resp = await addSource(source, false);
        addedProtocol = resp.headers.get('X-Transfer-Protocol') || addedProtocol;
      }
      const knownHashes = [...(addedHash ? [addedHash] : []), ...Object.keys(state.Torrents).filter(h => !beforeHashes.has(h))];
      if (action === 'search-add') searchView.markAdded(source, state.Torrents, knownHashes);
      else movieView.markAdded(source, catalogId!, catalogKind, state.Torrents, knownHashes);
      if (target.dataset.id && target.dataset.kind) await movieView.refreshTitles();
      notice(transferAddedNotice(addedProtocol, false, source));
    } else if (action === 'search-review' || action === 'catalog-review') {
      const beforeHashes = new Set(Object.keys(state.Torrents));
      let addedProtocol: string | null = /^ed2k:\/\//i.test(source) ? 'ed2k' : null;
      let addedHash = '';
      if (target.dataset.id && target.dataset.kind) {
        const resp = await mutate('/api/acquisitions', JSON.stringify({
          source, catalogId: target.dataset.id, kind: target.dataset.kind, review: true,
          anotherVersion: target.dataset.anotherVersion === 'true',
        }));
        addedProtocol = resp.headers.get('X-Transfer-Protocol') || addedProtocol;
        try {
          const payload = await resp.clone().json() as { infoHash?: string };
          if (typeof payload?.infoHash === 'string') addedHash = payload.infoHash;
        } catch { /* ignore non-JSON */ }
      } else {
        const resp = await addSource(source, true);
        addedProtocol = resp.headers.get('X-Transfer-Protocol') || addedProtocol;
      }
      const knownHashes = [...(addedHash ? [addedHash] : []), ...Object.keys(state.Torrents).filter(h => !beforeHashes.has(h))];
      if (action === 'search-review') searchView.markAdded(source, state.Torrents, knownHashes);
      else movieView.markAdded(source, catalogId!, catalogKind, state.Torrents, knownHashes);
      if (target.dataset.id && target.dataset.kind) await movieView.refreshTitles();
      if (libraryScope !== 'all' && libraryScope !== 'downloading') libraryScope = 'all';
      navigate('library', '');
      notice(transferAddedNotice(addedProtocol, true, source));
    }
  } catch (error) {
    const conflict = error instanceof RequestError && error.status === 409 ? error.data : undefined;
    if (conflict && typeof conflict === 'object' && 'code' in conflict && conflict.code === 'title_exists' &&
      'existing' in conflict && validTitleStatus(conflict.existing)) {
      const status = conflict.existing;
      movieView.titles.set(`${status.kind}:${status.catalogId}`, status);
      movieView.anotherVersions.delete(`${status.kind}:${status.catalogId}`);
      movieView.render();
      movieView.renderDetails();
      await openExistingTitle(status);
      if (status.state === 'library' || status.state === 'downloading') {
        notice(t('Opened the existing title. Use Download another version for a different release.'));
      }
    } else if (action === 'catalog-add' || action === 'catalog-review') movieView.showError(error, catalogId!, catalogKind);
    else report(error);
  }
  finally {
    pending.delete(key);
    if (action === 'catalog-add' || action === 'catalog-review') movieView.setPending(source, false);
    if (activeView === 'library') renderLibrary();
    if (activeView === 'library' && ['library-more', 'folder-retry'].includes(action) && libraryPage(path).error && libraryPage(path).retryMore &&
      (document.activeElement === target || document.activeElement === document.body)) {
      const retry = [...$('library').querySelectorAll<HTMLElement>('[data-action="folder-retry"]')].find(control => control.dataset.path === path);
      if (retry) focusLibraryControl(retry);
    }
    if (action === 'search-add' || action === 'search-review') {
      searchView.renderResults();
    }
  }
});
for (const target of document.querySelectorAll<HTMLElement>('[data-view]')) target.addEventListener('click', () => navigate(target.dataset.view || 'movies'));
window.addEventListener('popstate', restoreNavigation);
for (const button of document.querySelectorAll('[data-close]')) button.addEventListener('click', () => {
  const panel = button.closest<HTMLElement>('.inline-panel');
  if (!panel) return;
  if (panel.id === 'settings-dialog') {
    closeSettings();
    return;
  }
  panel.querySelector('.dialog-error')?.remove();
  panel.hidden = true;
});
$('empty-search').addEventListener('click', () => {
  navigate('discover');
  $('search-query').focus();
});
$('confirm-cancel').addEventListener('click', () => closeConfirmation(false));
$('confirm-secondary').addEventListener('click', () => { void performConfirmation('secondary'); });
$('confirm-delete').addEventListener('click', () => { void performConfirmation('primary'); });
$('confirm-dialog').addEventListener('cancel', event => {
  event.preventDefault();
  closeConfirmation(false);
});
$('confirm-dialog').addEventListener('keydown', event => {
  if (event.key !== 'Tab') return;
  const controls = [...$('confirm-dialog').querySelectorAll<HTMLButtonElement>('button:not(:disabled):not([hidden])')];
  const destination = event.shiftKey ? controls.at(-1) : controls[0];
  const boundary = event.shiftKey ? controls[0] : controls.at(-1);
  if (!controls.length || document.activeElement === boundary) {
    event.preventDefault();
    destination?.focus({ preventScroll: true });
  }
});
$('notice').lastElementChild!.addEventListener('click', dismissNotice);
$('notice').addEventListener('pointerenter', () => { noticeHovered = true; pauseNotice(); });
$('notice').addEventListener('pointerleave', () => { noticeHovered = false; resumeNotice(); });
$('notice').addEventListener('focusin', pauseNotice);
$('notice').addEventListener('focusout', () => { queueMicrotask(resumeNotice); });
document.addEventListener('visibilitychange', () => { if (document.hidden) pauseNotice(); else resumeNotice(); });
$('retry').addEventListener('click', () => { void poll(true); });
$('library').addEventListener('toggle', event => {
  if (!(event.target instanceof HTMLDetailsElement)) return;
  if (!event.target.matches('.torrent-files')) return;
  const hash = event.target.dataset.hash;
  if (!hash) return;
  if (event.target.open) {
    expandedTransfers.add(hash);
    void loadTorrentFiles(hash);
  } else {
    expandedTransfers.delete(hash);
  }
  renderLibrary();
}, true);
document.addEventListener('visibilitychange', () => {
  clearTimeout(pollTimer);
  if (!document.hidden) poll(true);
});
$('library').addEventListener('pointerenter', () => { libraryHovered = true; });
$('library').addEventListener('pointerleave', () => { libraryHovered = false; });
for (const scopeButton of document.querySelectorAll<HTMLButtonElement>('[data-library-scope]')) {
  scopeButton.addEventListener('click', () => {
    const next = scopeButton.dataset.libraryScope as LibraryScope | undefined;
    if (!next || next === libraryScope) return;
    if (!['all', 'downloading', 'completed', 'attention', 'seeding', 'incomplete'].includes(next)) return;
    const prevStatus = statusForScope(libraryScope);
    libraryScope = next;
    unfinishedSubfilter = 'all';
    selectingFiles = false;
    selectedFiles.clear();
    selectedTransfers.clear();
    resetSortJitter();
    const saved = loadScopeSortPreference(next);
    if (saved) {
      librarySortDir = saved.dir;
      if ($('library-sort').value !== saved.sort) {
        $('library-sort').value = saved.sort;
        $('library-sort').dispatchEvent(new Event('custom-select-sync'));
      }
      syncSortDirectionUI();
    }
    if (prevStatus !== statusForScope(next) || saved) {
      void reloadLibrary();
    } else {
      renderLibrary();
    }
  });
}
document.getElementById('library-unfinished-subfilters')?.addEventListener('click', event => {
  const btn = event.target instanceof Element ? event.target.closest<HTMLButtonElement>('[data-unfinished-sub]') : null;
  const next = btn?.dataset.unfinishedSub as UnfinishedSubfilter | undefined;
  if (!next || next === unfinishedSubfilter) return;
  unfinishedSubfilter = next;
  resetSortJitter();
  renderLibrary();
});
function searchLibrary() {
  clearTimeout(fileSearchTimer);
  resetSortJitter();
  library.invalidate();
  selectedFiles.clear();
  selectedTransfers.clear();
  resumeLibrary();
  renderLibrary();
}
attachSearchHistory($('library-filter'), {
  storageKey: 'cloud-torrent:library-search-history:v1',
  recordOnCommit: true,
});
$('library-filter').addEventListener('input', () => {
  library.cancel();
  clearTimeout(fileSearchTimer);
  const usesServerSearch = folder.length > 0 || (libraryScope !== 'downloading' && libraryScope !== 'seeding');
  if (!usesServerSearch) {
    selectedFiles.clear();
    selectedTransfers.clear();
    resetSortJitter();
    renderLibrary();
    return;
  }
  fileSearchTimer = setTimeout(searchLibrary, 250);
});
$('library-filter-clear').addEventListener('click', () => {
  $('library-filter').value = ''; searchLibrary(); $('library-filter').focus();
});
$('library-up').addEventListener('click', () => toggleLibraryFolder(folder.slice(0, -1).join('/')));
$('library-select').addEventListener('click', () => {
  selectingFiles = !selectingFiles;
  selectedFiles.clear();
  selectedTransfers.clear();
  renderLibrary();
});
$('library-select-all').addEventListener('click', () => {
  for (const entry of $('library').querySelectorAll<HTMLElement>('.library-entry')) {
    if (entry.dataset.filePath) selectedFiles.add(entry.dataset.filePath);
    if (entry.dataset.transferHash) selectedTransfers.add(entry.dataset.transferHash);
  }
  renderLibrary();
});
async function runBulkTransferAction(kind: 'prioritize' | 'resume' | 'pause' | 'replace') {
  const hashes = [...selectedTransfers].filter(h => !!state.Torrents?.[h]);
  if (!hashes.length) return;
  pending.add('bulk');
  renderLibrary();
  let okCount = 0;
  const errors: string[] = [];
  try {
    // Prioritize in reverse order so the top-most selected item ends up at QueueOrder 1.
    const ordered = kind === 'prioritize' ? [...hashes].reverse() : hashes;
    for (const h of ordered) {
      const tr = state.Torrents?.[h];
      if (!tr) continue;
      try {
        if (kind === 'prioritize') {
          if (downloadFinished(tr) || awaitingArchive(tr) || tr.Review) continue;
          await request(`/api/torrents/${encodeURIComponent(h)}/prioritize`, { method: 'POST' });
          okCount++;
        } else if (kind === 'resume') {
          if (downloadFinished(tr) || awaitingArchive(tr) || tr.Review || (tr.Started && !tr.Error && tr.Status !== 'error')) continue;
          await request('/api/torrent', { method: 'POST', body: `start:${h}` });
          okCount++;
        } else if (kind === 'pause') {
          if (downloadFinished(tr) || awaitingArchive(tr) || tr.Review || !tr.Started) continue;
          await request('/api/torrent', { method: 'POST', body: `stop:${h}` });
          okCount++;
        } else if (kind === 'replace') {
          if (!torrentAttentionReason(tr)) continue;
          await request(`/api/torrents/${encodeURIComponent(h)}/replace-source`, { method: 'POST' });
          okCount++;
        }
      } catch (err) {
        errors.push(`${tr.Name || h}: ${errorMessage(err)}`);
      }
    }
    resetSortJitter();
    await poll(true);
    if (errors.length) {
      notice(t`${okCount} updated; ${errors.length} failed (${errors[0]})`, true);
    } else if (okCount > 0) {
      const msg = kind === 'prioritize' ? t`Prioritized ${okCount} download(s).`
        : kind === 'resume' ? t`Resumed ${okCount} download(s).`
        : kind === 'pause' ? t`Paused ${okCount} download(s).`
        : t`Swapped source for ${okCount} download(s).`;
      notice(msg);
    }
  } finally {
    pending.delete('bulk');
    renderLibrary();
  }
}
document.getElementById('library-bulk-prioritize')?.addEventListener('click', () => { void runBulkTransferAction('prioritize'); });
document.getElementById('library-bulk-resume')?.addEventListener('click', () => { void runBulkTransferAction('resume'); });
document.getElementById('library-bulk-pause')?.addEventListener('click', () => { void runBulkTransferAction('pause'); });
document.getElementById('library-bulk-replace')?.addEventListener('click', () => { void runBulkTransferAction('replace'); });

function openLibraryMoveDialog(paths: string[]) {
  const unique = [...new Set(paths.map(p => p.trim()).filter(Boolean))];
  if (!unique.length) return;
  pendingMovePaths = unique;
  const dialog = document.getElementById('library-move-dialog') as HTMLDialogElement | null;
  const input = document.getElementById('library-move-dest') as HTMLInputElement | null;
  const errEl = document.getElementById('library-move-error');
  const summaryEl = document.getElementById('library-move-summary');
  if (!dialog || !input) return;
  let savedDest = 'done';
  try {
    savedDest = localStorage.getItem('cloud-torrent:move-dest')?.trim() || 'done';
  } catch { /* ignore */ }
  input.value = savedDest;
  if (errEl) { errEl.hidden = true; errEl.textContent = ''; }
  if (summaryEl) {
    summaryEl.textContent = t`Move ${unique.length} completed item(s) into a subfolder inside Downloads. Active or colliding items are skipped safely.`;
  }
  if (!dialog.open) dialog.showModal();
  input.focus();
  input.select();
}
document.getElementById('library-quick-batch-import')?.addEventListener('click', () => {
  window.dispatchEvent(new CustomEvent('cloud-torrent:open-workbench', { detail: { mode: 'batch-import' } }));
});
document.getElementById('library-quick-move-completed')?.addEventListener('click', () => {
  const paths = [...$('library').querySelectorAll<HTMLElement>('.library-entry[data-file-path][data-completed="true"]')]
    .map(entry => entry.dataset.filePath!)
    .filter(Boolean);
  openLibraryMoveDialog(paths);
});
document.getElementById('library-move-selected')?.addEventListener('click', () => {
  const completedSet = new Set([...$('library').querySelectorAll<HTMLElement>('.library-entry[data-file-path][data-completed="true"]')]
    .map(entry => entry.dataset.filePath!));
  openLibraryMoveDialog([...selectedFiles].filter(p => completedSet.has(p)));
});
document.getElementById('library-move-cancel')?.addEventListener('click', () => {
  const dialog = document.getElementById('library-move-dialog') as HTMLDialogElement | null;
  if (dialog?.open) dialog.close();
  pendingMovePaths = [];
});
document.getElementById('library-move-form')?.addEventListener('submit', async event => {
  event.preventDefault();
  const dialog = document.getElementById('library-move-dialog') as HTMLDialogElement | null;
  const input = document.getElementById('library-move-dest') as HTMLInputElement | null;
  const submitBtn = document.getElementById('library-move-submit') as HTMLButtonElement | null;
  const errEl = document.getElementById('library-move-error');
  const dest = (input?.value || '').trim().replace(/^\/+|\/+$/g, '');
  if (!dest) {
    if (errEl) { errEl.textContent = t('Enter a destination folder name.'); errEl.hidden = false; }
    return;
  }
  // Exclude the destination folder itself if the user clicked "Move all completed".
  const pathsToMove = pendingMovePaths.filter(p => p !== dest && !dest.startsWith(`${p}/`));
  if (!pathsToMove.length) {
    if (errEl) { errEl.textContent = t('No other completed items to move into this folder.'); errEl.hidden = false; }
    return;
  }
  if (submitBtn) submitBtn.disabled = true;
  if (errEl) { errEl.hidden = true; errEl.textContent = ''; }
  try {
    try { localStorage.setItem('cloud-torrent:move-dest', dest); } catch { /* ignore */ }
    const res = await request('/api/library/move', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths: pathsToMove, destination: dest }),
      signal: AbortSignal.timeout(60000),
    });
    const data = await res.json() as { destination: string; moved?: { from: string; to: string }[]; skipped?: { path: string; reason: string }[] };
    const movedCount = Array.isArray(data.moved) ? data.moved.length : 0;
    const skippedCount = Array.isArray(data.skipped) ? data.skipped.length : 0;
    if (dialog?.open) dialog.close();
    pendingMovePaths = [];
    selectedFiles.clear();
    selectedTransfers.clear();
    selectingFiles = false;
    await poll(true);
    await reloadLibrary();
    if (skippedCount > 0) {
      notice(t`Moved ${movedCount} item(s) to ${data.destination}; ${skippedCount} skipped.`, movedCount === 0);
    } else {
      notice(t`Moved ${movedCount} item(s) to ${data.destination}.`);
    }
  } catch (err) {
    if (errEl) { errEl.textContent = errorMessage(err); errEl.hidden = false; }
    else report(err);
  } finally {
    if (submitBtn) submitBtn.disabled = false;
  }
});
let autoPastePending = false;
document.addEventListener('paste', async event => {
  if (autoPastePending) return;
  const active = document.activeElement;
  if (active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement || active instanceof HTMLSelectElement ||
    (active instanceof HTMLElement && active.isContentEditable)) return;
  if (($('confirm-dialog') as HTMLDialogElement).open || ($('movie-dialog') as HTMLDialogElement).open || !$('settings-dialog').hidden || (!$('player-dialog').hidden && playerHostView === activeView)) return;
  const pasted = event.clipboardData?.getData('text/plain')?.trim() || '';
  if (!isAutoPasteTransferPayload(pasted)) return;
  event.preventDefault();
  autoPastePending = true;
  if (activeView !== 'library' || folder.length > 0) navigate('library', '');
  try {
    const review = $('add-review').checked;
    const resp = await addSource(pasted, review);
    clearPanelError($('add-dialog'));
    const proto = resp.headers.get('X-Transfer-Protocol') || (/^ed2k:\/\//i.test(pasted) ? 'ed2k' : null);
    notice(transferAddedNotice(proto, review, pasted));
  } catch (error) { report(error, $('add-dialog')); }
  finally { autoPastePending = false; }
});
$('library-delete-selected').addEventListener('click', async () => {
  const paths = [...selectedFiles].filter(path => ![...selectedFiles].some(parent => parent !== path && path.startsWith(parent + '/')));
  const fusedHashes = new Set<string>();
  for (const entry of $('library').querySelectorAll<HTMLElement>('.library-entry[data-file-path][data-transfer-hash]')) {
    if (entry.dataset.filePath && selectedFiles.has(entry.dataset.filePath) && entry.dataset.transferHash) {
      fusedHashes.add(entry.dataset.transferHash);
    }
  }
  const pureTransfers = [...selectedTransfers].filter(h => !fusedHashes.has(h) && !!state.Torrents?.[h]);
  const totalCount = paths.length + pureTransfers.length;
  if (!totalCount) return;
  const deleted: Response[] = [];
  const title = paths.length > 0 ? t('Delete selected items?') : t('Remove selected downloads?');
  const body = paths.length > 0 && pureTransfers.length > 0
    ? t`Permanently delete ${paths.length} file/folder item(s) and cancel ${pureTransfers.length} download task(s)? This cannot be undone.`
    : paths.length > 0
    ? t`Permanently delete ${paths.length} items and any folder contents? Associated torrents will be removed. This cannot be undone.`
    : t`Cancel and remove ${pureTransfers.length} selected download task(s)?`;
  const confirmLabel = paths.length > 0 ? t('Delete permanently') : t('Remove selected');
  await confirmAction(title, body, confirmLabel, $('library-delete-selected'), async () => {
    for (const path of paths) {
      if (!selectedFiles.has(path)) continue;
      await player.closeForDelete(path);
      deleted.push(await request(`${fileURL(path)}?removeTorrents=1`, { method: 'DELETE', signal: AbortSignal.timeout(60000) }));
      selectedFiles.delete(path);
      removeLibraryEntry(path);
      library.forget(path);
      renderLibrary();
    }
    for (const h of pureTransfers) {
      if (!selectedTransfers.has(h)) continue;
      await request('/api/torrent', { method: 'POST', body: `delete:${h}` });
      selectedTransfers.delete(h);
    }
    await poll(true);
    await reloadLibrary();
  });
  try {
    await confirmEmptyParents(deleted, $('library-delete-selected'));
  } catch (error) { report(error); }
});
$('library-sort').addEventListener('change', () => {
  const sort = currentLibrarySort();
  librarySortDir = defaultSortDirection(sort);
  syncSortDirectionUI();
  if (folder.length === 0) saveScopeSortPreference(libraryScope, sort, librarySortDir);
  searchLibrary();
});
document.getElementById('library-sort-dir')?.addEventListener('click', () => {
  const sort = currentLibrarySort();
  librarySortDir = librarySortDir === 'asc' ? 'desc' : 'asc';
  syncSortDirectionUI();
  if (folder.length === 0) saveScopeSortPreference(libraryScope, sort, librarySortDir);
  searchLibrary();
});
$('library-refresh').addEventListener('click', () => { void reloadLibrary(true); });
$('torrent-source').addEventListener('paste', event => {
  const pasted = event.clipboardData?.getData('text/plain') || '';
  if (/[\r\n]/.test(pasted) && /(?:ed2k:\/\/\||magnet:\?|https?:\/\/)/i.test(pasted)) {
    event.preventDefault();
    const input = $('torrent-source') as HTMLInputElement;
    const flattened = pasted.trim().replace(/\s*\r?\n\s*/g, ' ');
    const start = input.selectionStart ?? input.value.length;
    const end = input.selectionEnd ?? input.value.length;
    input.value = `${input.value.slice(0, start)}${flattened}${input.value.slice(end)}`;
    clearPanelError($('add-dialog'));
  }
});
$('torrent-source').addEventListener('input', () => clearPanelError($('add-dialog')));
$('add-form').addEventListener('submit', async event => {
  event.preventDefault(); const submit = $('add-submit'); submit.disabled = true;
  const source = $('torrent-source').value;
  try {
    const review = $('add-review').checked;
    const resp = await addSource(source, review);
    trackAction('torrent_add', 'library');
    if ($('torrent-source').value === source) $('torrent-source').value = '';
    clearPanelError($('add-dialog'));
    const proto = resp.headers.get('X-Transfer-Protocol') || (/^ed2k:\/\//i.test(source.trim()) ? 'ed2k' : null);
    notice(transferAddedNotice(proto, review, source));
  }
  catch (error) { report(error, $('add-dialog')); }
  finally { submit.disabled = false; }
});
$('add-review').addEventListener('change', () => { clearPanelError($('add-dialog')); renderAdd(); });
$('torrent-upload').addEventListener('change', () => { clearPanelError($('add-dialog')); void upload([...($('torrent-upload').files || [])]); });
let dragDepth = 0;
const draggingFiles = (event: DragEvent) => event.dataTransfer?.types.includes('Files');
function endFileDrag() { dragDepth = 0; $('drop-overlay').hidden = true; }
document.addEventListener('dragenter', event => { if (draggingFiles(event)) { event.preventDefault(); dragDepth++; $('drop-overlay').hidden = false; } });
document.addEventListener('dragover', event => { if (draggingFiles(event) && event.dataTransfer) { event.preventDefault(); event.dataTransfer.dropEffect = 'copy'; } });
document.addEventListener('dragleave', event => { if (draggingFiles(event) && --dragDepth <= 0) endFileDrag(); });
document.addEventListener('dragend', endFileDrag);
window.addEventListener('blur', endFileDrag);
document.addEventListener('drop', event => {
  if (!event.dataTransfer) return;
  if (draggingFiles(event)) {
    event.preventDefault(); endFileDrag();
    if (event.dataTransfer.files.length) upload([...event.dataTransfer.files]);
    return;
  }
  if (event.target instanceof HTMLInputElement || event.target instanceof HTMLTextAreaElement) return;
  const droppedText = (event.dataTransfer.getData('text/uri-list') || event.dataTransfer.getData('text/plain') || '').trim();
  if (droppedText && isAutoPasteTransferPayload(droppedText)) {
    event.preventDefault();
    endFileDrag();
    if (activeView !== 'library' || folder.length > 0) navigate('library', '');
    void addSource(droppedText, $('add-review').checked).then(resp => {
      const proto = resp.headers.get('X-Transfer-Protocol') || (/^ed2k:\/\//i.test(droppedText) ? 'ed2k' : null);
      notice(transferAddedNotice(proto, $('add-review').checked, droppedText));
    }).catch(error => report(error, $('add-dialog')));
  }
});
$('mini-resume-return').addEventListener('click', () => {
  if (playerHostView) navigate(playerHostView);
});
$('mini-resume-close').addEventListener('click', () => {
  player.close(false);
  syncMiniResumePill();
});
$('stat-speed-cap').addEventListener('click', () => { setSettingsTab('general'); navigate('settings'); });
const openActiveDownloadsScope = () => {
  libraryScope = 'downloading';
  unfinishedSubfilter = 'active';
  selectingFiles = false;
  selectedFiles.clear();
  renderLibrary();
};
const openDiskGuardian = () => {
  setSettingsTab('storage');
  navigate('settings');
};
document.getElementById('stat-active-trigger')?.addEventListener('click', openActiveDownloadsScope);
document.getElementById('stat-active-trigger')?.addEventListener('keydown', event => {
  if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); openActiveDownloadsScope(); }
});
document.getElementById('stat-storage-trigger')?.addEventListener('click', openDiskGuardian);
document.getElementById('stat-storage-trigger')?.addEventListener('keydown', event => {
  if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); openDiskGuardian(); }
});
let profileChangeSeq = 0;
function renderSavedViewsBars() {
  const moviesHost = document.getElementById('movies-saved-views-root');
  if (moviesHost) {
    renderInto(moviesHost, <SavedViewsBar
      scope="discovery"
      profileSeq={profileChangeSeq}
      getCurrentSnapshot={() => movieView.getFilterSnapshot()}
      onApplyView={view => movieView.applySavedView(view)}
      onNotice={notice}
    />);
  }
  const mediaHost = document.getElementById('media-saved-views-root');
  if (mediaHost) {
    renderInto(mediaHost, <SavedViewsBar
      scope="library"
      profileSeq={profileChangeSeq}
      getCurrentSnapshot={() => mediaLibraryView.getFilterSnapshot()}
      onApplyView={view => mediaLibraryView.applySavedView(view)}
      onNotice={notice}
    />);
  }
}
const downloadsWorkbenchHost = document.getElementById('downloads-workbench-root');
if (downloadsWorkbenchHost) {
  renderInto(downloadsWorkbenchHost, <DownloadsWorkbench onImported={() => { void poll(true); libraryNeedsRefresh = true; if (activeView === 'library') void reloadLibrary(); }} />);
}
const profileMenu = document.getElementById('profile-switcher-menu');
const profileBtn = document.getElementById('profile-switcher-btn');
let cmdPaletteOpen = false;
function renderCommandPalette() {
  const host = document.getElementById('command-palette-root');
  if (!host) return;
  renderInto(host, <CommandPalette
    open={cmdPaletteOpen}
    onClose={() => { cmdPaletteOpen = false; renderCommandPalette(); }}
    getLibraryEntries={() => mediaLibraryView.items.map(it => ({
      id: it.id,
      title: it.libraryTitle || it.catalog?.name || it.organization?.title || it.fileName,
      year: it.organization?.year || it.catalog?.year,
      category: it.libraryCategory,
    }))}
    onOpenLibraryItem={id => {
      mediaLibraryView.selectItem(id);
      navigate('media');
    }}
    onNavigateView={view => {
      navigate(view);
    }}
    onOpenSettingsSection={tab => {
      setSettingsTab(tab as SettingsTab);
      navigate('settings');
    }}
    onRunGlobalSearch={q => {
      navigate('discover');
      const input = document.getElementById('search-query') as HTMLInputElement | null;
      if (input) { input.value = q; input.focus(); }
      void searchView.searchFor(q, '');
    }}
  />);
}
if (profileMenu && profileBtn) {
  const positionProfileMenu = () => {
    if (profileMenu.matches(':popover-open')) {
      positionPopover(profileMenu, profileBtn, { align: 'end', prefer: 'below', maxWidth: 280 });
    }
  };
  profileMenu.addEventListener('toggle', event => {
    if ((event as ToggleEvent).newState === 'open') positionProfileMenu();
  });
  window.addEventListener('resize', positionProfileMenu);
  renderInto(profileMenu, <ProfileSwitcherPopover
    onProfileChanged={() => {
      profileChangeSeq++;
      renderSavedViewsBars();
      void mediaLibraryView.load(true);
    }}
  />);
}
document.getElementById('cmdk-trigger')?.addEventListener('click', () => {
  cmdPaletteOpen = true;
  renderCommandPalette();
});
renderSavedViewsBars();
document.addEventListener('keydown', event => {
  if (event.defaultPrevented || event.isComposing) return;
  if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === 'k') {
    event.preventDefault();
    cmdPaletteOpen = !cmdPaletteOpen;
    renderCommandPalette();
    return;
  }
  const active = document.activeElement;
  const inField = active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement || active instanceof HTMLSelectElement ||
    (active instanceof HTMLElement && active.isContentEditable);
  const promptDialog = document.getElementById('prompt-dialog') as HTMLDialogElement | null;
  const moveDialog = document.getElementById('library-move-dialog') as HTMLDialogElement | null;
  const modalOpen = ($('confirm-dialog') as HTMLDialogElement).open || ($('movie-dialog') as HTMLDialogElement).open ||
    Boolean(promptDialog?.open) || Boolean(moveDialog?.open);
  if (modalOpen) return;
  if (event.key === 'Escape' && activeView === 'library' && selectingFiles && !cmdPaletteOpen) {
    event.preventDefault();
    selectingFiles = false;
    selectedFiles.clear();
    selectedTransfers.clear();
    renderLibrary();
    $('library-select').focus({ preventScroll: true });
    return;
  }
  if (event.altKey && !event.ctrlKey && !event.metaKey) {
    const viewByKey: Record<string, View> = { '1': 'movies', '2': 'discover', '3': 'library', '4': 'media', ',': 'settings' };
    const targetView = viewByKey[event.key];
    if (targetView) {
      event.preventDefault();
      navigate(targetView);
      return;
    }
  }
  if (!inField && !event.ctrlKey && !event.metaKey && !event.altKey && event.key === '/') {
    if (!$('player-dialog').hidden && playerHostView === activeView) return;
    const targetInputId: Partial<Record<View, string>> = {
      movies: 'movies-filter-query',
      discover: 'search-query',
      library: 'library-filter',
      media: 'media-filter',
      settings: 'settings-search',
    };
    const id = targetInputId[activeView];
    if (id) {
      const input = document.getElementById(id) as HTMLInputElement | null;
      if (input && !input.disabled) {
        event.preventDefault();
        input.focus();
        input.select();
      }
    }
  }
});
window.addEventListener('online', () => { void poll(true); });
function showSetting(field: HTMLInputElement, value: Configuration[keyof Configuration]) {
  if (field.type === 'checkbox') field.checked = !!value;
  else field.value = String(field.name.endsWith('RateLimit') ? Number(value) / 1024 : value ?? '');
}
function closeSettings() {
  $('settings-dialog').querySelector('.dialog-error')?.remove();
  configDraft = undefined;
  navigate(settingsReturn?.view || 'movies');
  window.scrollTo({ top: settingsReturn?.scroll || 0, behavior: 'instant' });
  $('settings-button').focus({ preventScroll: true });
  settingsReturn = undefined;
}
function initializeSettings() {
  settingsSaved = false;
  configDraft = structuredClone({ DownloadRateLimit: 0, UploadRateLimit: 0, MaxActiveDownloads: 0, CompletedRetentionHours: 0, ...state.Config });
  mediaDraft = mediaSettings(configDraft);
  renderMediaSettings();
  for (const field of settingsFields()) if (field.name in configDraft) {
    showSetting(field, configDraft[field.name]);
  }
  $('settings-dialog').querySelector('.dialog-error')?.remove();
  if (activeSettingsTab !== 'general') setSettingsTab(activeSettingsTab);
  renderSettingsStatus();
}
function settingsDirty(): boolean {
  const draft = configDraft;
  return !!draft && (!sameMediaSettings(mediaDraft, draft) || settingsFields().some(field => {
    if (!(field.name in draft)) return false;
    const value = field.type === 'checkbox' ? field.checked : field.type === 'number' ?
      Number(field.value) * (field.name.endsWith('RateLimit') ? 1024 : 1) : field.value;
    return value !== draft[field.name];
  }));
}
function renderMediaSettings() {
  renderInto($('media-directory-settings'), <MediaDirectorySettings value={mediaDraft} onChange={(value, focus) => {
    mediaDraft = value;
    settingsRevision++;
    clearPanelError($('settings-dialog'));
    renderMediaSettings();
    renderSettingsStatus();
    if (focus !== undefined) {
      const field = document.getElementById(`media-name-${Math.min(focus, value.MediaDirectories.length - 1)}`) ||
        document.getElementById('add-media-directory');
      field?.focus();
    }
  }} />);
}
function renderSettingsStatus() {
  const status = $('settings-save-status');
  const dirty = settingsDirty();
  status.textContent = settingsSaving ? t('Saving…') : dirty ? t('Unsaved changes') : settingsSaved ? t('Saved') : '';
  status.dataset.dirty = String(dirty);
  const actions = document.querySelector<HTMLElement>('#settings-form .settings-actions');
  if (actions) {
    actions.hidden = !dirty && !settingsSaving && !settingsSaved;
    actions.classList.toggle('is-dirty', dirty && !settingsSaving);
  }
  $('settings-form').setAttribute('aria-busy', String(settingsSaving));
}
let activeSettingsTab: SettingsTab = 'general';
let settingsRefreshSeq = 0;
const DOMAIN_SETTINGS_TABS = new Set<AdvancedSettingsDomain>(['storage', 'ecosystem', 'security']);
function setSettingsTab(tab: SettingsTab) {
  if (tab !== activeSettingsTab) clearPanelError($('settings-dialog'));
  activeSettingsTab = tab;
  for (const button of $('settings-tabs').querySelectorAll<HTMLButtonElement>('[data-settings-tab]')) {
    const selected = button.dataset.settingsTab === tab;
    button.classList.toggle('active', selected);
    button.setAttribute('aria-selected', String(selected));
    button.tabIndex = selected ? 0 : -1;
  }
  const general = tab === 'general';
  $('settings-panel-general').hidden = !general;
  const integrationsRoot = $('settings-integrations-root');
  integrationsRoot.hidden = general;
  if (!general) {
    settingsRefreshSeq++;
    integrationsRoot.setAttribute('aria-labelledby', `settings-tab-${tab}`);
    if (DOMAIN_SETTINGS_TABS.has(tab as AdvancedSettingsDomain)) {
      renderInto(integrationsRoot, <SettingsDomainPanels
        domain={tab as AdvancedSettingsDomain}
        instanceTitle={state.Stats?.Title || 'Cloud Torrent'}
        onProfileChanged={() => { profileChangeSeq++; renderSavedViewsBars(); void mediaLibraryView.load(true); }}
      />);
    } else {
      renderInto(integrationsRoot, <SettingsIntegrations
        tab={tab}
        refreshSeq={settingsRefreshSeq}
        mediaAvailable={!!state.Media?.Available}
        onNotice={notice}
        onIndexersChanged={() => searchView.invalidateOptions()}
        onSubscriptionsChanged={() => searchView.refreshSubscriptions()}
      />);
    }
  }
}
const settingsSearchInput = document.getElementById('settings-search') as HTMLInputElement | null;
if (settingsSearchInput) {
  settingsSearchInput.addEventListener('input', () => {
    const q = settingsSearchInput.value.trim().toLowerCase();
    const buttons = [...$('settings-tabs').querySelectorAll<HTMLButtonElement>('[data-settings-tab]')];
    let firstMatch: SettingsTab | null = null;
    let activeMatches = false;
    for (const btn of buttons) {
      const hay = `${btn.textContent || ''} ${btn.dataset.keywords || ''}`.toLowerCase();
      const matched = !q || hay.includes(q);
      btn.hidden = !matched;
      if (matched) {
        if (!firstMatch) firstMatch = btn.dataset.settingsTab as SettingsTab;
        if (btn.dataset.settingsTab === activeSettingsTab) activeMatches = true;
      }
    }
    if (q && !activeMatches && firstMatch) setSettingsTab(firstMatch);
  });
}
$('settings-tabs').addEventListener('click', event => {
  const button = event.target instanceof Element ? event.target.closest<HTMLButtonElement>('[data-settings-tab]') : null;
  if (!button?.dataset.settingsTab) return;
  setSettingsTab(button.dataset.settingsTab as SettingsTab);
});
$('settings-tabs').addEventListener('keydown', event => {
  if (!['ArrowRight', 'ArrowLeft', 'ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
  const tabs = [...$('settings-tabs').querySelectorAll<HTMLButtonElement>('[data-settings-tab]:not(:disabled):not([hidden])')];
  if (!tabs.length) return;
  const currentIdx = Math.max(0, tabs.findIndex(btn => btn.dataset.settingsTab === activeSettingsTab));
  const nextIdx = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 :
    (currentIdx + (event.key === 'ArrowRight' || event.key === 'ArrowDown' ? 1 : -1) + tabs.length) % tabs.length;
  event.preventDefault();
  const next = tabs[nextIdx];
  if (next?.dataset.settingsTab) {
    setSettingsTab(next.dataset.settingsTab as SettingsTab);
    next.focus({ preventScroll: true });
  }
});
$('settings-button').addEventListener('click', () => {
  setSettingsTab('general');
  navigate('settings');
  $('config-directory').focus({ preventScroll: true });
});
$('settings-form').addEventListener('submit', async event => {
  event.preventDefault();
  if (!configDraft) { report(new Error(t('Waiting for server')), $('settings-panel-general')); return; }
  if (mediaDraft.MediaDirectories.length && !mediaDraft.MediaDirectories.some(directory => directory.Path && directory.Path === mediaDraft.DefaultMediaDirectory)) {
    report(new Error(t('Choose a default import destination.')), $('settings-panel-general'));
    return;
  }
  const submit = $('settings-form').querySelector<HTMLButtonElement>('button[type="submit"]')!;
  if (settingsSaving) return;
  settingsSaving = true;
  settingsSaved = false;
  renderSettingsStatus();
  submit.disabled = true;
  const draft = configDraft, revision = settingsRevision;
  const config = { ...state.Config };
  const submittedMedia = mediaDraft;
  if (!sameMediaSettings(submittedMedia, draft)) Object.assign(config, mediaSettings(submittedMedia));
  const submittedFields = new Map<SettingsField, string | boolean>();
  for (const field of settingsFields()) {
    submittedFields.set(field, field.type === 'checkbox' ? field.checked : field.value);
    const value = field.type === 'checkbox' ? field.checked : field.type === 'number' ? (field.name.endsWith('RateLimit') ? Math.round(Number(field.value) * 1024) : Number(field.value)) : field.value;
    if (value !== configDraft[field.name] || !(field.name in config)) Object.assign(config, { [field.name]: value });
  }
  try {
    let stateAtSave = state;
    await mutate('/api/configure', JSON.stringify(config), 'POST', () => { stateAtSave = state; });
    if (state !== stateAtSave && state.Config.MediaDirectories !== undefined) {
      Object.assign(config, mediaSettings(state.Config));
    }
    const sameDraft = configDraft === draft;
    if (sameDraft) {
      for (const [field, value] of submittedFields) {
        if ((field.type === 'checkbox' ? field.checked : field.value) === value) showSetting(field, config[field.name]);
      }
      if (sameMediaSettings(mediaDraft, submittedMedia)) {
        mediaDraft = mediaSettings(config);
        renderMediaSettings();
      }
      configDraft = config;
      settingsSaved = true;
      $('settings-dialog').querySelector('.dialog-error')?.remove();
    }
    notice(sameDraft && settingsRevision !== revision && !$('settings-dialog').hidden ?
      t('Server settings saved. Your newer edits are still unsaved.') : t('Server settings saved.'));
  }
  catch (error) { report(error, configDraft === draft ? $('settings-panel-general') : undefined); }
  finally { settingsSaving = false; submit.disabled = false; renderSettingsStatus(); }
});
$('settings-form').addEventListener('input', () => { settingsRevision++; clearPanelError($('settings-dialog')); renderSettingsStatus(); });
$('settings-form').addEventListener('change', () => { clearPanelError($('settings-dialog')); });
document.addEventListener('before-language-change', event => {
  if (!settingsDirty() && !settingsSaving) return;
  event.preventDefault();
  if ($('settings-dialog').hidden) navigate('settings');
  notice(settingsSaving ? t('Wait for settings to finish saving before changing language.') :
    t('Save or discard your settings before changing language.'));
});
$('settings-form').addEventListener('invalid', event => {
  const details = event.target instanceof Element ? event.target.closest('details') : null;
  if (details) details.open = true;
}, true);
type SettingsField = HTMLInputElement & { name: keyof Configuration };
function settingsFields(): SettingsField[] {
  const keys = new Set<keyof Configuration>(['DownloadDirectory', 'DownloadRateLimit', 'UploadRateLimit',
    'AutoStart', 'AutoImportCompleted', 'AutoFetchSubtitles', 'AutoReplaceStalled',
    'DiskLowWarningGiB', 'DiskAutoPauseGiB',
    'EnableUpload', 'EnableSeeding', 'DisableEncryption', 'IncomingPort',
    'MaxActiveDownloads', 'CompletedRetentionHours']);
  return [...$('settings-form').querySelectorAll('input')].filter((field): field is SettingsField =>
    keys.has(field.name as keyof Configuration));
}
enhanceUIControls();
restoreNavigation();
{
  const initialAdd = new URLSearchParams(location.search).get('add')?.trim() || '';
  if (initialAdd && /^(magnet:|ed2k:\/\/|https?:\/\/)/i.test(initialAdd)) {
    const cleanUrl = new URL(location.href);
    cleanUrl.searchParams.delete('add');
    history.replaceState(null, '', cleanUrl.pathname + cleanUrl.search + cleanUrl.hash);
    navigate('library');
    const sourceInput = document.getElementById('torrent-source') as HTMLInputElement | null;
    if (sourceInput) {
      sourceInput.value = initialAdd;
      sourceInput.focus();
    }
  }
}
poll();
