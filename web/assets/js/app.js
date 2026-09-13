import { bytes, clamp, fileURL, fileReadiness, fileComplete, isMedia, request, torrentStatus, torrentStatusCode, etaLabel } from './utils.js';
import { Player } from './player.js';
import { element, reconcile } from './dom.js';
import { fileIcon } from './icons.js';
import { LibraryStore } from './library-store.js';
import { SearchView } from './search.js';

const $ = id => document.getElementById(id);
const reviewToolbars = new Map();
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
    const property = target.classList.contains('app-header') ? '--app-header-height' : '--library-heading-height';
    document.documentElement.style.setProperty(property, `${target.getBoundingClientRect().height}px`);
  }
  updateReviewOffset();
});
headerObserver.observe(document.querySelector('.app-header'));
headerObserver.observe(document.querySelector('.library-heading'));
let state = { Torrents: {}, Downloads: { Children: [] }, Config: {}, Stats: {}, Media: {} };
let folder = [], pollTask, pollTimer, configDraft;
let settingsRevision = 0;
let settingsReturn;
let activeView = 'overview', stateLoaded = false, libraryOpenToken = 0, libraryResolvedPath, libraryRestoring = false;
let libraryNeedsRefresh = false;
let transferRequestSequence = 0;
let readiness;
function fileReady(path, fallback = true) {
  readiness ??= fileReadiness(state.Torrents);
  return readiness.get(path) ?? fallback;
}
const library = new LibraryStore(() => { if (activeView === 'library') renderLibrary(); });
const filteredClosedFolders = new Set();
const transferFiles = new Map();
const reviewSelections = new Map();
const reviewAutoExpanded = new Set();
const pending = new Set();
const retryable = torrent => !!torrent?.Error || torrent?.Status === 'error';
const paginatedLibrary = () => state.Capabilities?.Library === true;
const lazyTransferFiles = () => state.Capabilities?.TransferFiles === true;
const torrentFiles = (hash, torrent) => lazyTransferFiles() ? transferFiles.get(hash)?.files || [] : torrent.Files || [];
const operationKey = ({ action, hash, path, source }) => hash ? `torrent:${hash}` :
  action?.startsWith('bulk-') ? 'bulk' : action?.startsWith('search-') ? `search:${source || ''}` : `${action}:${path || source || ''}`;
const busy = data => pending.has(operationKey(data)) || ((data.hash || data.action?.startsWith('bulk-')) && pending.has('bulk'));
const player = new Player(() => state, open => $('library-workspace').classList.toggle('playing', open));
const text = (id, value) => { if ($(id).textContent !== String(value)) $(id).textContent = value; };
const button = (label, action, data = {}, style = 'small') => element('button', { type: 'button', class: style, disabled: busy({ action, ...data }), 'data-action': action, ...Object.fromEntries(Object.entries(data).map(([key, value]) => [`data-${key}`, String(value)])) }, label);
function playButton(path, ready, style = 'small') {
  const play = button(ready ? 'Play' : 'Not ready', 'play', { path, ready }, ready ? style : 'small');
  play.disabled ||= !ready;
  if (!ready) play.title = 'Available after downloading and verification finish.';
  return play;
}
const download = (path, label = 'Download') => element('a', { class: 'button small', href: `${fileURL(path)}?save=1` }, label);
const moreActions = (name, ...actions) => element('details', { class: 'row-more', 'data-key': 'more-actions' },
  element('summary', { 'aria-label': `More actions for ${name}` }, 'More'), element('div', { class: 'row-more-actions' }, ...actions));
const searchView = new SearchView(button);
function notice(message, error = false) {
  const panel = $('notice');
  panel.classList.toggle('error', error);
  panel.setAttribute('role', error ? 'alert' : 'status');
  panel.firstElementChild.textContent = message;
  panel.hidden = false;
}
document.addEventListener('player-notice', event => notice(event.detail));
function report(error, panel) {
  const message = error.message || String(error);
  notice(message, true);
  if (panel && !panel.hidden) {
    let local = panel.querySelector('.dialog-error');
    if (!local) { local = element('p', { class: 'dialog-error', role: 'alert' }); panel.append(local); }
    local.textContent = message;
  }
}
function renderTorrents() {
  if (activeView !== 'overview') return;
  const entries = Object.entries(state.Torrents || {});
  const expanded = new Set([...$('torrents').children].filter(row => row.querySelector('.torrent-files')?.open).map(row => row.getAttribute('data-key')));
  const bulkBusy = pending.has('bulk') || [...pending].some(key => key.startsWith('torrent:'));
  $('resume-all').disabled = bulkBusy || !entries.some(([, torrent]) => !torrent.Review && (!torrent.Started || retryable(torrent)));
  $('pause-all').disabled = bulkBusy || !entries.some(([, torrent]) => torrent.Started);
  const query = $('torrent-filter').value.trim().toLowerCase();
  const fragment = document.createDocumentFragment();
  let shown = 0;
  for (const [key, torrent] of entries) {
    if (!(torrent.Name || key).toLowerCase().includes(query)) continue;
    shown++;
    const hash = torrent.InfoHash || key;
    if (torrent.Review && torrent.Loaded && !reviewAutoExpanded.has(hash)) {
      expanded.add(hash);
      reviewAutoExpanded.add(hash);
    }
    const fileState = transferFiles.get(hash);
    const filesForTorrent = torrentFiles(hash, torrent);
    const hasSelection = Number(torrent.SelectedSize) > 0 && Number(torrent.SelectedSize) < Number(torrent.Size);
    const progress = !torrent.Loaded || ['metadata', 'review-metadata'].includes(torrent.Status) || (torrent.Status === 'waiting' && !torrent.SelectedSize) ? 0 : hasSelection ? clamp(torrent.SelectedDownloaded / torrent.SelectedSize * 100) : clamp(torrent.Percent);
    const status = torrentStatus(torrent, state.Config);
    const statusCode = torrentStatusCode(torrent, state.Config);
    const complete = ['complete', 'selected-complete', 'seeding'].includes(statusCode);
    const marker = complete ? '✓' : statusCode === 'error' ? '!' : statusCode === 'paused' ? 'Ⅱ' : statusCode === 'downloading' ? '↓' : '…';
    const metrics = element('div', { class: 'row-meta' }, element('span', { class: 'status-pill', 'data-status': statusCode }, status),
      !torrent.Loaded || ['metadata', 'review-metadata'].includes(torrent.Status) ? 'Size unknown' : `${bytes(hasSelection ? torrent.SelectedDownloaded : torrent.Downloaded)} / ${bytes(hasSelection ? torrent.SelectedSize : torrent.Size)}${hasSelection ? ' selected' : ''}`,
      !torrent.Loaded || ['metadata', 'review-metadata'].includes(torrent.Status) ? null : `${progress.toFixed(1)}%`,
      `↓ ${bytes(torrent.DownloadRate)}/s`);
    if (torrent.UploadRate != null) metrics.append(element('span', {}, `↑ ${bytes(torrent.UploadRate)}/s`));
    if (torrent.Uploaded != null) metrics.append(element('span', {}, `${bytes(torrent.Uploaded)} uploaded`));
    if (torrent.ActivePeers != null || torrent.TotalPeers != null) metrics.append(element('span', {}, `${torrent.ActivePeers ?? '—'} / ${torrent.TotalPeers ?? '—'} peers`));
    if (['downloading', 'waiting', 'metadata', 'queued'].includes(torrent.Status) || (!torrent.Status && torrent.Started && progress < 100)) metrics.append(element('span', {}, etaLabel(torrent.ETASeconds)));
    const primaryAction = torrent.Review ?
      (fileState?.error ? button('Retry file list', 'review-open', { hash }, 'small primary') : null) :
      button(retryable(torrent) ? 'Retry' : torrent.Started ? 'Pause' : 'Resume', 'torrent-toggle', { hash });
    const row = element('div', { class: 'row' },
      element('div', { class: 'row-icon', 'data-status': statusCode, 'aria-hidden': 'true' }, marker),
      element('div', { class: 'row-main' },
        element('span', { class: 'row-title' }, torrent.Name || hash),
        metrics,
        element('progress', { max: 100, value: progress, 'aria-label': `${torrent.Name || 'Torrent'} progress` }),
        torrent.Error ? element('p', { class: 'torrent-error', role: 'alert', 'data-key': 'torrent-error' }, torrent.Error) : null),
      element('div', { class: 'row-actions' }, primaryAction,
        moreActions(torrent.Name || hash, button(torrent.Review ? 'Cancel review' : 'Remove', 'torrent-delete', { hash }, 'small danger'))));
    const fileCount = torrent.FileCount ?? torrent.Files?.length ?? filesForTorrent.length;
    const files = element('details', { class: 'torrent-files', open: expanded.has(hash) }, element('summary', {}, !torrent.Loaded ? 'Getting file list…' : `${fileCount} file${fileCount === 1 ? '' : 's'}`));
    if (expanded.has(hash) && fileState?.loading && !fileState.loaded && !fileState.error) files.append(element('p', { class: 'muted', role: 'status', 'data-key': 'files-loading' }, 'Loading files…'));
    if (expanded.has(hash) && fileState?.error) files.append(element('p', { class: 'torrent-error', role: 'alert', 'data-key': 'files-error' }, fileState.error));
    if (torrent.Review && filesForTorrent.length) {
      if (!reviewSelections.has(hash)) reviewSelections.set(hash, new Set(filesForTorrent.filter(file => file.Selected !== false).map(file => file.Path)));
      const selected = reviewSelections.get(hash);
      const selectedSize = filesForTorrent.reduce((size, file) => size + (selected.has(file.Path) ? Number(file.Size) || 0 : 0), 0);
      const confirm = button('Download selected', 'review-confirm', { hash }, 'small primary');
      confirm.disabled ||= selected.size === 0;
      files.append(element('div', { class: 'review-actions', 'data-key': 'review-actions', 'aria-busy': String(busy({ hash })) },
        element('span', { class: 'muted' }, `${selected.size} of ${filesForTorrent.length} selected · ${bytes(selectedSize)}`),
        element('div', { class: 'review-selection-actions' },
          button('Select all', 'review-all', { hash }, 'small secondary'),
          button('Clear', 'review-none', { hash }, 'small secondary')),
        element('div', { class: 'review-submit-actions' },
          button('Cancel review', 'torrent-delete', { hash }, 'small secondary'), confirm)));
    }
    for (const file of expanded.has(hash) ? filesForTorrent : []) {
      let name = element('span', {}, file.Path);
      const controls = element('div', {}, element('span', { class: 'muted' }, `${clamp(file.Percent).toFixed(0)}% · ${bytes(file.Size)}`));
      if (torrent.Review) {
        name = element('label', { class: 'torrent-file-select' },
          element('input', { type: 'checkbox', class: 'review-file-checkbox', 'data-hash': hash, 'data-path': file.Path, disabled: busy({ hash }) }),
          element('span', {}, file.Path));
      } else {
        controls.append(button(file.Started ? 'Stop' : 'Start', 'file-toggle', { hash, path: file.Path }));
      }
      if (isMedia(file.Path)) controls.append(playButton(file.Path, fileComplete(file)));
      files.append(element('div', { class: 'torrent-file', 'data-key': `file:${file.Path}` }, name, controls));
    }
    fragment.append(element('article', { 'data-key': hash }, row, files));
  }
  reconcile($('torrents'), fragment);
  for (const toolbar of reviewToolbars.keys()) {
    if (toolbar.isConnected) continue;
    headerObserver.unobserve(toolbar);
    reviewToolbars.delete(toolbar);
  }
  for (const toolbar of $('torrents').querySelectorAll('.review-actions')) {
    if (reviewToolbars.has(toolbar)) continue;
    reviewToolbars.set(toolbar, 0);
    headerObserver.observe(toolbar);
  }
  updateReviewOffset();
  for (const checkbox of $('torrents').querySelectorAll('.review-file-checkbox')) {
    checkbox.checked = reviewSelections.get(checkbox.dataset.hash)?.has(checkbox.dataset.path) === true;
  }
  for (const [key, torrent] of entries) {
    const hash = torrent.InfoHash || key;
    if (lazyTransferFiles() && torrent.Review && torrent.Loaded && !transferFiles.has(hash)) loadTorrentFiles(hash);
  }
  $('torrent-empty').hidden = shown > 0;
  text('torrent-empty-title', entries.length ? 'No matching transfers' : 'Nothing downloading yet');
  text('torrent-empty-description', entries.length ? 'Try a different filter or clear it to see all transfers.' : 'Paste a link, choose a .torrent file, or search public indexes.');
  $('empty-search').hidden = entries.length > 0;
  $('torrent-filter-clear').hidden = !query;
  text('torrent-count', query ? `${shown} of ${entries.length}` : entries.length);
  const hiddenTransfers = !!query && shown < entries.length;
  $('torrent-filter-help').hidden = !hiddenTransfers;
  for (const control of [$('resume-all'), $('pause-all')]) {
    if (hiddenTransfers) control.setAttribute('aria-describedby', 'torrent-filter-help');
    else control.removeAttribute('aria-describedby');
  }
}
async function loadTorrentFiles(hash, { refresh = false, newerThan } = {}) {
  if (!lazyTransferFiles() || !state.Torrents?.[hash]) return;
  const current = transferFiles.get(hash);
  // A mutation can reuse a poll only if that request started after it completed.
  if (newerThan != null && current?.requestId > newerThan) return current.promise;
  if (current?.loading) {
    if (newerThan == null) return current.promise;
    await current.promise;
    return loadTorrentFiles(hash, { refresh: true, newerThan });
  }
  if (current?.loaded && !refresh) return;
  const entry = { files: current?.files || [], signature: current?.signature, loaded: current?.loaded || false,
    loading: true, error: current?.error || '', promise: null, requestId: ++transferRequestSequence };
  transferFiles.set(hash, entry);
  if (!entry.loaded) renderTorrents();
  entry.promise = (async () => {
    let changed = !entry.loaded;
    try {
      const files = await (await request(`/api/torrent/files?hash=${encodeURIComponent(hash)}`, {
        signal: AbortSignal.timeout(12000), cache: 'no-store',
      })).json();
      if (!Array.isArray(files)) throw new Error('Invalid torrent file response.');
      const signature = JSON.stringify(files);
      changed = changed || signature !== entry.signature || !!entry.error;
      entry.files = files;
      entry.signature = signature;
      entry.loaded = true;
      entry.error = '';
    } catch (error) {
      changed = changed || entry.error !== error.message;
      entry.error = error.message;
    } finally {
      entry.loading = false;
      entry.promise = null;
      if (changed && transferFiles.get(hash) === entry) renderTorrents();
    }
  })();
  return entry.promise;
}
function currentFolder(path = folder.join('/')) {
  let node = state.Downloads;
  for (const segment of path.split('/').filter(Boolean)) {
    node = node?.Children?.find(child => child.Directory && child.Name === segment);
    if (!node) return null;
  }
  return node;
}
const libraryPage = (path = '') => library.page(path);
function libraryItems(path = '') {
  return paginatedLibrary() ? library.nodes.get(path)?.items || [] : currentFolder(path)?.Children || [];
}
function sortedLibraryItems(items) {
  const sort = $('library-sort').value;
  return [...items].sort((a, b) => Number(b.Directory) - Number(a.Directory) ||
    (sort === 'size' ? Number(b.Size) - Number(a.Size) :
      sort === 'newest' ? (Date.parse(b.Modified) || 0) - (Date.parse(a.Modified) || 0) :
        a.Name.localeCompare(b.Name)));
}
function libraryMatches(file, path, query) {
  if (!query || file.Name.toLowerCase().includes(query)) return true;
  const page = file.Directory && library.nodes.get(path);
  if (page && (library.expanded.has(path) || filteredClosedFolders.has(path)) && (page.nextCursor || page.loading || page.error)) return true;
  return !!file.Directory && libraryItems(path).some(child => libraryMatches(child, child.Path ?? `${path}/${child.Name}`.replace(/^\//, ''), query));
}
function libraryFiles(path) {
  const parent = path.split('/').slice(0, -1).join('/');
  return sortedLibraryItems(libraryItems(parent)).filter(file => !file.Directory)
    .map(file => ({ ...file, path: file.Path ?? `${parent}/${file.Name}`.replace(/^\//, '') }));
}
function renderLibrary() {
  const paginated = paginatedLibrary(), query = $('library-filter').value.trim().toLowerCase();
  const pages = [...library.nodes].filter(([path]) => !path || library.expanded.has(path)).map(([, page]) => page);
  const loading = pages.some(page => page.loading);
  const firstError = library.nodes.get('')?.error || '';
  $('library-truncated').hidden = paginated || !state.Downloads?.Truncated;
  $('library-refresh').hidden = !paginated;
  $('library-refresh').disabled = loading || libraryRestoring;
  const canCollapse = !!library.expanded.size || !!query;
  $('library-collapse').hidden = !canCollapse;
  $('library-collapse').disabled = !canCollapse;
  $('library-filter-clear').hidden = !query;
  $('library-filter-help').hidden = !query;
  $('library').setAttribute('aria-busy', String(paginated && loading));
  const fragment = document.createDocumentFragment();
  let shown = 0;
  function appendItems(parent, path, depth) {
    for (const file of sortedLibraryItems(libraryItems(path))) {
      const itemPath = file.Path ?? `${path}/${file.Name}`.replace(/^\//, '');
      if (!libraryMatches(file, itemPath, query)) continue;
      shown++;
      const ready = fileReady(itemPath, file.Ready !== false);
      const descendantMatch = !!query && file.Directory && libraryItems(itemPath).some(child =>
        libraryMatches(child, child.Path ?? `${itemPath}/${child.Name}`, query));
      const expanded = !!file.Directory && !filteredClosedFolders.has(itemPath) && (library.expanded.has(itemPath) || descendantMatch);
      const actions = element('div', { class: 'row-actions' });
      if (!file.Directory && isMedia(itemPath)) {
        actions.append(playButton(itemPath, ready, 'small primary'));
      }
      actions.append(!ready ?
        element('span', { class: 'not-ready small', title: 'Available after downloading and verification finish.' }, file.Directory ? 'ZIP not ready' : 'Download not ready') :
        download(itemPath, file.Directory ? 'ZIP' : 'Download'),
      moreActions(file.Name, button('Delete', 'download-delete', { path: itemPath, directory: !!file.Directory }, 'small danger')));
      const date = Date.parse(file.Modified);
      const title = file.Directory ?
        button(file.Name, 'folder-toggle', { path: itemPath }, 'row-title text-button library-folder-toggle') :
        element('span', { class: 'row-title' }, file.Name);
      if (file.Directory) {
        title.setAttribute('aria-expanded', String(expanded));
        title.prepend(element('span', { class: 'tree-chevron', 'aria-hidden': 'true' }, expanded ? '⌄' : '›'));
      }
      const childPage = paginated && file.Directory ? library.nodes.get(itemPath) : null;
      const metadata = file.Directory ?
        childPage?.loaded ? `${childPage.items.length} of ${childPage.total} items` :
          paginated ? 'Folder' : `${file.Children?.length || 0} items` :
        bytes(file.Size);
      const row = element('div', { class: `row library-row${file.Directory ? ' library-folder-row' : ''}`, style: `--tree-depth:${depth}` },
      element('div', { class: 'row-icon library-file-icon', 'aria-hidden': 'true' }, fileIcon(itemPath, file.Directory, expanded)),
      element('div', { class: 'row-main' }, title,
        element('div', { class: 'row-meta' }, metadata, Number.isFinite(date) ? new Date(date).toLocaleDateString() : '',
          !ready ? element('span', { class: 'not-ready' }, 'Download in progress') : null)),
      actions);
      const entry = element('div', { class: 'library-entry', 'data-key': itemPath }, row);
      if (file.Directory && expanded) {
        const group = element('div', { class: 'library-children', style: `--tree-depth:${depth + 1}` });
        if (childPage?.loading && !childPage.items.length) group.append(element('p', { class: 'library-node-status muted', role: 'status' }, 'Loading folder…'));
        else if (childPage?.error && !childPage.retryMore) group.append(element('p', { class: 'library-node-status torrent-error', role: 'alert' }, childPage.error),
          button('Retry', 'folder-retry', { path: itemPath }, 'small secondary'));
        appendItems(group, itemPath, depth + 1);
        if (childPage?.error && childPage.retryMore) group.append(element('p', { class: 'library-node-status torrent-error', role: 'alert' }, childPage.error),
          button('Retry', 'folder-retry', { path: itemPath }, 'small secondary library-node-more'));
        else if (childPage?.nextCursor) group.append(button('Load more', 'library-more', { path: itemPath }, 'small secondary library-node-more'));
        const empty = paginated ? childPage?.loaded && !childPage.loading && !childPage.error && !childPage.items.length : !file.Children?.length;
        if (empty) {
          group.append(element('p', { class: 'library-node-status muted' }, 'This folder is empty.'));
        }
        entry.append(group);
      }
      parent.append(entry);
    }
  }
  appendItems(fragment, '', 0);
  const rootPage = paginated ? libraryPage('') : null;
  if (rootPage?.error && rootPage.retryMore) fragment.append(element('p', { class: 'library-node-status torrent-error', role: 'alert' }, rootPage.error),
    button('Retry', 'folder-retry', { path: '' }, 'small secondary library-node-more'));
  else if (rootPage?.nextCursor) fragment.append(button('Load more top-level files', 'library-more', { path: '' }, 'small secondary library-node-more library-root-more'));
  reconcile($('library'), fragment);
  text('library-count', shown);
  const root = rootPage;
  const libraryStatus = loading ? 'Loading files…' : firstError ? `Could not load folder: ${firstError}` :
    root && root.items.length < root.total ? `${root.items.length} of ${root.total} top-level items loaded` : '';
  text('library-status', libraryStatus);
  $('library-status').hidden = !paginated || !libraryStatus;
  $('library-empty').hidden = shown > 0 || loading || !!firstError;
  text('library-empty-title', query ? 'No matching loaded files' : 'No files here yet');
  text('library-empty-description', query ? 'Clear the filter to expand folders or load more files.' : 'Completed downloads appear here automatically.');
}
function invalidateLibrary() {
  library.invalidate({ preserve: true });
}
async function loadLibrary(path = '', more = false) {
  if (!paginatedLibrary() || activeView !== 'library') return;
  return library.load(path, more, $('library-sort').value);
}
async function reloadLibrary() {
  libraryNeedsRefresh = false;
  invalidateLibrary();
  return resumeLibrary();
}
function removeLibraryEntry(path) {
  const parent = path.split('/').slice(0, -1).join('/');
  const page = library.nodes.get(parent);
  if (page) {
    const remaining = page.items.filter(file => file.Path !== path);
    page.total = Math.max(0, page.total - (page.items.length - remaining.length));
    page.items = remaining;
  }
}
function ensureLibraryAncestor(path) {
  const parts = path.split('/'), name = parts.pop(), parent = parts.join('/');
  const page = libraryPage(parent);
  if (!page.items.some(file => file.Directory && (file.Path === path || file.Name === name))) {
    page.items.push({ Name: name, Path: path, Directory: true, Ready: false });
  }
}
function pruneLibraryPath(path, updateURL = true) {
  library.forget(path);
  const activePath = folder.join('/');
  if (activePath === path || activePath.startsWith(path + '/')) {
    const parent = path.split('/').slice(0, -1).join('/');
    folder = parent ? parent.split('/') : [];
    libraryResolvedPath = parent;
    if (updateURL) setLibraryURL(parent, false);
  }
}
function setLibraryURL(path, push = true) {
  const url = new URL(location.href);
  url.searchParams.set('view', 'library');
  if (path) url.searchParams.set('path', path); else url.searchParams.delete('path');
  if (url.href !== location.href) history[push ? 'pushState' : 'replaceState'](null, '', url);
}
async function openLibraryPath(path) {
  const token = ++libraryOpenToken;
  libraryRestoring = true;
  library.expanded.clear();
  filteredClosedFolders.clear();
  folder = path ? path.split('/').filter(Boolean) : [];
  const segments = [...folder];
  try {
    if (paginatedLibrary() && !libraryPage('').loaded) await loadLibrary('');
    if (token !== libraryOpenToken) return;
    let parent = '';
    for (const segment of segments) {
      const current = `${parent}/${segment}`.replace(/^\//, '');
      if (paginatedLibrary()) ensureLibraryAncestor(current);
      library.expanded.add(current);
      renderLibrary();
      if (paginatedLibrary() && !libraryPage(current).loaded) await loadLibrary(current);
      if (token !== libraryOpenToken) return;
      parent = current;
    }
    if (paginatedLibrary()) libraryResolvedPath = path;
  } finally {
    if (token === libraryOpenToken) { libraryRestoring = false; renderLibrary(); }
  }
}
async function resumeLibrary() {
  const token = ++libraryOpenToken;
  libraryRestoring = true;
  try {
    const paths = [...library.expanded].sort((a, b) => a.split('/').length - b.split('/').length);
    for (const path of ['', ...paths]) {
      if (path && !library.expanded.has(path)) continue;
      if (path) ensureLibraryAncestor(path);
      const page = libraryPage(path);
      if (!page.loaded && !page.error) await loadLibrary(path);
      if (token !== libraryOpenToken || activeView !== 'library') return;
      if (!path && libraryPage('').error) break;
      if (path && libraryPage(path).status === 404) {
        removeLibraryEntry(path);
        pruneLibraryPath(path);
      }
    }
    libraryResolvedPath = folder.join('/');
  } finally {
    if (token === libraryOpenToken) { libraryRestoring = false; renderLibrary(); }
  }
}
async function toggleLibraryFolder(path, wasExpanded) {
  const token = ++libraryOpenToken;
  libraryRestoring = false;
  if (wasExpanded) {
    if ($('library-filter').value.trim()) filteredClosedFolders.add(path);
    for (const expanded of [...library.expanded]) if (expanded === path || expanded.startsWith(path + '/')) library.expanded.delete(expanded);
    const parent = path.split('/').slice(0, -1).join('/');
    folder = parent ? parent.split('/') : [];
    libraryResolvedPath = parent;
    setLibraryURL(parent);
    library.trim();
    renderLibrary();
    if (paginatedLibrary()) await resumeLibrary();
    return;
  }
  library.expanded.add(path);
  filteredClosedFolders.delete(path);
  folder = path.split('/').filter(Boolean);
  libraryResolvedPath = path;
  setLibraryURL(path);
  renderLibrary();
  if (paginatedLibrary() && !libraryPage(path).loaded) await loadLibrary(path);
  if (token === libraryOpenToken && activeView === 'library' && paginatedLibrary()) await resumeLibrary();
}
function navigate(view, path = folder.join('/'), push = true) {
  closeConfirmation(false);
  activeView = ['overview', 'library', 'discover'].includes(view) ? view : 'overview';
  if (activeView !== 'library') player.close(false);
  const changed = folder.join('/') !== path;
  folder = path ? path.split('/').filter(Boolean) : [];
  for (const nav of document.querySelectorAll('[data-view]')) {
    const selected = nav.dataset.view === activeView;
    nav.classList.toggle('active', selected);
    if (selected) nav.setAttribute('aria-current', 'page'); else nav.removeAttribute('aria-current');
    if (nav.dataset.view !== 'library') $(`${nav.dataset.view}-view`).hidden = !selected;
  }
  $('library-workspace').hidden = activeView !== 'library';
  text('page-title', { overview: 'Transfers', library: 'My library', discover: 'Search torrents' }[activeView]);
  for (const id of ['add-dialog', 'status-strip']) $(id).hidden = activeView !== 'overview';
  if (activeView === 'discover') searchView.loadOptions();
  if (push) {
    const url = new URL(location.href);
    url.searchParams.set('view', activeView);
    if (folder.length) url.searchParams.set('path', folder.join('/')); else url.searchParams.delete('path');
    if (url.href !== location.href) history.pushState(null, '', url);
  }
  if (activeView === 'library') {
    if (paginatedLibrary() && libraryNeedsRefresh) reloadLibrary();
    else if (changed || path && !library.expanded.has(path)) openLibraryPath(path);
    else if (paginatedLibrary()) { renderLibrary(); resumeLibrary(); }
    else if (stateLoaded) renderLibrary();
  } else {
    libraryOpenToken++;
    libraryRestoring = false;
    library.cancel();
    if (activeView === 'overview' && stateLoaded) renderTorrents();
  }
  if (push) window.scrollTo({ top: 0, behavior: 'instant' });
}
function restoreNavigation() {
  const params = new URLSearchParams(location.search);
  navigate(params.get('view') || 'overview', params.get('path') || '', false);
}
function renderAdd() {
  text('add-submit', $('add-review').checked ? 'Review files' :
    !stateLoaded ? 'Add torrent' : state.Config.AutoStart ? 'Start download' : 'Add paused');
}
function render() {
  renderAdd();
  const torrents = Object.values(state.Torrents || {}), stats = state.Stats || {}, sys = stats.System || {};
  text('stat-speed', `${bytes(torrents.reduce((sum, torrent) => sum + (Number(torrent.DownloadRate) || 0), 0))}/s`);
  text('stat-active', torrents.filter(torrent => torrent.Active === true ||
    (torrent.Active == null && (torrent.Status ? ['metadata', 'waiting', 'downloading'].includes(torrent.Status) : torrent.Started && Number(torrent.Percent) < 100))).length);
  text('stat-total', `${torrents.length} total transfers`);
  text('stat-storage', '—');
  text('stat-disk', 'Statistics unavailable');
  text('stat-cpu', sys.set ? `${clamp(sys.cpu).toFixed(1)}% CPU` : '—');
  text('stat-memory', sys.set ? `${bytes(sys.memoryUsed)} / ${bytes(sys.memoryTotal)} memory` : 'Statistics unavailable');
  const diskFree = sys.diskFree ?? state.Health?.DiskFree ?? (sys.set ? Math.max(0, sys.diskTotal - sys.diskUsed) : null);
  if (diskFree != null) {
    text('stat-storage', bytes(diskFree));
    text('stat-disk', sys.set ? `of ${bytes(sys.diskTotal)}` : 'available');
  }
  const warnings = state.Health?.Warnings || [];
  text('health-warning', warnings.join(' · ') || (state.Health?.Status === 'degraded' ? 'Server health is degraded.' : ''));
  $('health-warning').hidden = !$('health-warning').textContent;
  const caps = [['Download', state.Config?.DownloadRateLimit], ['Upload', state.Config?.UploadRateLimit]].filter(([, value]) => Number(value) > 0);
  $('rate-cap').hidden = !caps.length;
  $('rate-cap').title = caps.map(([name, value]) => `${name}: ${value / 1024} KiB/s`).join(' · ');
  text('version', `Cloud Torrent ${stats.Version || ''}`);
  const uptime = typeof stats.Uptime === 'string' ? Math.max(0, Math.floor((Date.now() - Date.parse(stats.Uptime)) / 3600000)) : null;
  text('system-details', `${stats.Runtime || ''}${sys.set ? ` · ${sys.goRoutines || 0} goroutines · ${bytes(sys.goMemory)} Go memory` : ''}${Number.isFinite(uptime) ? ` · Up ${uptime}h` : ''}`);
  document.title = stats.Title || 'Cloud Torrent';
  text('instance-title', stats.Title || 'Cloud Torrent');
  $('instance-title').title = stats.Title || 'Cloud Torrent';
  renderTorrents();
  if (activeView === 'library') {
    renderLibrary();
    if (paginatedLibrary() && libraryNeedsRefresh && !libraryRestoring) {
      reloadLibrary();
      return;
    }
    const path = folder.join('/');
    if (paginatedLibrary() && libraryResolvedPath !== path && !libraryRestoring) {
      openLibraryPath(path);
      return;
    }
    const root = paginatedLibrary() ? libraryPage('') : null;
    if (root && !root.loaded && !root.loading && !root.error && !libraryRestoring) loadLibrary('');
  }
}
function updateLibraryState(previous) {
  if (!stateLoaded) return;
  if (previous.Config?.DownloadDirectory !== state.Config?.DownloadDirectory) {
    libraryOpenToken++; libraryRestoring = false; libraryNeedsRefresh = false;
    library.invalidate(); library.expanded.clear(); filteredClosedFolders.clear();
    folder = []; libraryResolvedPath = undefined;
    if (activeView === 'library') setLibraryURL('', false);
    return;
  }
  const selectionComplete = torrent => {
    if (typeof torrent.Ready === 'boolean' || typeof torrent.SelectedReady === 'boolean') return torrent.Ready === true || torrent.SelectedReady === true;
    if (torrent.Status === 'checking') return false;
    if (['complete', 'seeding', 'selected-complete'].includes(torrent.Status)) return true;
    const size = Number(torrent.SelectedSize) > 0 ? torrent.SelectedSize : torrent.Size;
    const downloaded = Number(torrent.SelectedSize) > 0 ? torrent.SelectedDownloaded : torrent.Downloaded;
    return !!torrent.Loaded && Number(downloaded) >= Number(size);
  };
  const before = previous.Torrents || {}, after = state.Torrents || {};
  if (Object.entries(after).some(([hash, torrent]) => torrent.Loaded &&
    (!before[hash]?.Loaded || selectionComplete(torrent) !== selectionComplete(before[hash]))) ||
    Object.keys(before).some(hash => !after[hash])) libraryNeedsRefresh = true;
}
function poll(fresh = false) {
  if (document.hidden && fresh !== true) return Promise.resolve();
  // A mutation needs a snapshot requested after it finished, not an older in-flight poll.
  if (pollTask) return fresh === true ? pollTask.then(() => pollTask || poll(true)) : pollTask;
  clearTimeout(pollTimer);
  pollTask = (async () => {
    try {
      const result = await request('/api/state?files=0&torrentFiles=0', { signal: AbortSignal.timeout(12000), cache: 'no-store' });
      const previous = state;
      state = await result.json();
      updateLibraryState(previous);
      searchView.updateTransfers(previous.Torrents || {}, state.Torrents || {});
      for (const hash of transferFiles.keys()) if (!state.Torrents?.[hash]) transferFiles.delete(hash);
      for (const hash of reviewSelections.keys()) if (!state.Torrents?.[hash]?.Review) reviewSelections.delete(hash);
      for (const hash of reviewAutoExpanded) if (!state.Torrents?.[hash]?.Review) reviewAutoExpanded.delete(hash);
      readiness = undefined;
      stateLoaded = true;
      render();
      if (activeView === 'overview') {
        for (const details of document.querySelectorAll('#torrents article[data-key] .torrent-files[open]')) {
          loadTorrentFiles(details.closest('article').dataset.key, { refresh: true });
        }
      }
      text('connection', 'Connected'); $('connection').classList.add('online'); $('retry').hidden = true;
    } catch (error) {
      text('connection', 'Offline'); $('connection').classList.remove('online'); $('retry').hidden = false;
      $('connection').title = `Retrying automatically. ${error.message}`;
    } finally {
      pollTask = null;
      if (!document.hidden) pollTimer = setTimeout(poll, 2000);
    }
  })();
  return pollTask;
}
async function mutate(url, body, method = 'POST', onSuccess) {
  await request(url, { method, body, signal: AbortSignal.timeout(60000) });
  onSuccess?.();
  await poll(true);
  if (paginatedLibrary() && activeView === 'library') await reloadLibrary();
}
let confirmation;
function focusLibraryControl(control) {
  control.focus({ preventScroll: true });
  const bounds = control.getBoundingClientRect(), heading = document.querySelector('.library-heading').getBoundingClientRect();
  if (bounds.top < Math.max(0, heading.bottom) || bounds.bottom > innerHeight) control.scrollIntoView({ block: 'nearest' });
}
function libraryEntryControl(entry) {
  return entry?.querySelector(':scope > .library-row .library-folder-toggle, :scope > .library-row button[data-action="play"]:not(:disabled), :scope > .library-row .row-more > summary');
}
function liveControl(anchor) {
  if (!anchor) return null;
  if (anchor.isConnected) return anchor;
  return [...document.querySelectorAll(`[data-action="${anchor.dataset.action}"]`)].find(candidate =>
    ['hash', 'path', 'directory'].every(key => candidate.dataset[key] === anchor.dataset[key]));
}
function closeConfirmation(result) {
  if (!confirmation || confirmation.working) return;
  const { resolve, anchor, neighbors, view } = confirmation;
  confirmation = null;
  $('confirm-dialog').close();
  document.documentElement.classList.remove('confirming');
  document.documentElement.style.removeProperty('--scrollbar-width');
  resolve(result);
  setTimeout(() => {
    if (confirmation || activeView !== view) return;
    if (!result && liveControl(anchor)) {
      liveControl(anchor).focus({ preventScroll: true });
      return;
    }
    if (neighbors) {
      const entries = new Map([...$('library').querySelectorAll('.library-entry')].map(entry => [entry.dataset.key, entry]));
      const next = neighbors.map(path => entries.get(path)).find(entry => entry?.getClientRects().length);
      focusLibraryControl(libraryEntryControl(next) || $('library-filter'));
    } else document.querySelector('[data-view][aria-current="page"]')?.focus({ preventScroll: true });
  }, 0);
}
function confirmAction(title, message, label, anchor, perform) {
  closeConfirmation(false);
  const panel = $('confirm-dialog');
  const entry = anchor.closest('.library-entry');
  const entries = entry ? [...$('library').querySelectorAll('.library-entry')] : [];
  const index = entries.indexOf(entry);
  const neighbors = entry ? [...entries.slice(index + 1).filter(candidate => !entry.contains(candidate)), ...entries.slice(0, index).reverse()].map(candidate => candidate.dataset.key) : null;
  text('confirm-title', title); text('confirm-message', message); text('confirm-delete', label);
  $('confirm-error').hidden = true;
  text('confirm-error', '');
  $('confirm-delete').disabled = false;
  $('confirm-cancel').disabled = false;
  panel.setAttribute('aria-busy', 'false');
  const promise = new Promise(resolve => { confirmation = { resolve, anchor, neighbors, view: activeView, perform, label, working: false }; });
  document.documentElement.style.setProperty('--scrollbar-width', `${innerWidth - document.documentElement.clientWidth}px`);
  document.documentElement.classList.add('confirming');
  panel.showModal();
  $('confirm-cancel').focus({ preventScroll: true });
  return promise;
}
async function performConfirmation() {
  if (!confirmation || confirmation.working) return;
  const current = confirmation;
  current.working = true;
  $('confirm-delete').disabled = true;
  $('confirm-cancel').disabled = true;
  $('confirm-dialog').setAttribute('aria-busy', 'true');
  $('confirm-error').hidden = true;
  text('confirm-delete', 'Working…');
  try {
    await current.perform();
    current.working = false;
    closeConfirmation(true);
  } catch (error) {
    text('confirm-error', error.message || String(error));
    $('confirm-error').hidden = false;
  } finally {
    current.working = false;
    $('confirm-dialog').setAttribute('aria-busy', 'false');
    $('confirm-delete').disabled = false;
    $('confirm-cancel').disabled = false;
    text('confirm-delete', current.label);
    if (confirmation === current) $('confirm-cancel').focus({ preventScroll: true });
  }
}
async function addSource(source, review = false) {
  source = source.trim();
  const suffix = review ? '?review=1' : '';
  if (/^magnet:\?/i.test(source)) return mutate(`/api/magnet${suffix}`, source);
  const url = new URL(source);
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) throw new Error('Use a magnet link or an HTTP(S) torrent URL without embedded credentials.');
  return mutate(`/api/url${suffix}`, url.href);
}
async function upload(files) {
  const errors = [];
  const review = $('add-review').checked;
  const suffix = review ? '?review=1' : '';
  for (const file of files) {
    if (!file.name.toLowerCase().endsWith('.torrent')) { errors.push(`${file.name}: choose a .torrent file.`); continue; }
    try { await mutate(`/api/torrentfile${suffix}`, file); } catch (error) { errors.push(`${file.name}: ${error.message}`); }
  }
  $('torrent-upload').value = '';
  if (errors.length) report(new Error(errors.join(' ')), $('add-dialog'));
  else {
    $('add-dialog').querySelector('.dialog-error')?.remove();
    notice(review ?
      `Added ${files.length} torrent file${files.length === 1 ? '' : 's'}. Choose files when ready.` :
      `Added ${files.length} torrent file${files.length === 1 ? '' : 's'}.`);
  }
}
document.addEventListener('click', async event => {
  const target = event.target.closest('[data-action]');
  if (!target || target.disabled || busy(target.dataset)) return;
  const { action, hash, path } = target.dataset;
  if (action === 'view-transfers') {
    navigate('overview');
    return;
  }
  if (action === 'folder-toggle') {
    await toggleLibraryFolder(path, target.getAttribute('aria-expanded') === 'true');
    return;
  }
  const key = operationKey(target.dataset);
  pending.add(key);
  target.disabled = true;
  if (hash || action.startsWith('bulk-')) renderTorrents();
  if (action === 'search-add' || action === 'search-review') searchView.renderResults();
  try {
    if (action === 'folder-retry' || action === 'library-more') {
      const more = action === 'library-more' || libraryPage(path).retryMore;
      const previous = new Set(libraryItems(path).map(item => item.Path));
      await loadLibrary(path, more);
      if (action === 'folder-retry' && activeView === 'library') await resumeLibrary();
      if (more && activeView === 'library' && (document.activeElement === target || document.activeElement === document.body)) {
        const added = new Set(libraryItems(path).filter(item => !previous.has(item.Path)).map(item => item.Path));
        const entry = [...$('library').querySelectorAll('.library-entry')].find(node => added.has(node.dataset.key));
        if (entry) focusLibraryControl(libraryEntryControl(entry));
      }
    }
    else if (action === 'play') {
      if (target.dataset.ready === 'false' || !fileReady(path)) throw new Error('This file is not ready. Wait for the download and verification to finish.');
      const playlist = libraryFiles(path).filter(file => isMedia(file.path) && fileReady(file.path, file.Ready !== false)).map(file => file.path);
      if (!playlist.includes(path)) playlist.push(path);
      if (activeView !== 'library') navigate('library');
      await player.open(path, playlist, true, target);
    } else if (action.startsWith('bulk-')) await mutate('/api/torrents', action === 'bulk-start' ? 'start' : 'stop');
    else if (action === 'review-open') {
      const details = target.closest('article')?.querySelector('.torrent-files');
      if (details) details.open = true;
      await loadTorrentFiles(hash);
    } else if (action === 'review-all' || action === 'review-none') {
      const files = torrentFiles(hash, state.Torrents[hash]);
      reviewSelections.set(hash, new Set(action === 'review-all' ? files.map(file => file.Path) : []));
      renderTorrents();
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
      notice('Download started with the selected files.');
    }
    else if (action === 'torrent-toggle') await mutate('/api/torrent', `${state.Torrents[hash]?.Started && !retryable(state.Torrents[hash]) ? 'stop' : 'start'}:${hash}`);
    else if (action === 'file-toggle') {
      const file = torrentFiles(hash, state.Torrents[hash]).find(file => file.Path === path);
      let newerThan;
      await mutate('/api/file', `${file?.Started ? 'stop' : 'start'}:${hash}:${path}`, 'POST', () => { newerThan = transferRequestSequence; });
      await loadTorrentFiles(hash, { refresh: true, newerThan });
    } else if (action === 'torrent-delete') {
      await confirmAction('Remove torrent?', 'This stops the torrent and removes it from transfers. Downloaded files stay in your library.', 'Remove torrent', target, () => mutate('/api/torrent', `delete:${hash}`));
    } else if (action === 'download-delete') {
      await confirmAction('Delete from your library?', `Permanently delete “${path}”${target.dataset.directory === 'true' ? ' and all its contents' : ''}? This cannot be undone.`, 'Delete permanently', target, async () => {
        try {
          await mutate(fileURL(path), undefined, 'DELETE', () => {
            libraryOpenToken++; libraryRestoring = false;
            library.cancel();
            removeLibraryEntry(path);
            pruneLibraryPath(path);
            if (player.path === path || player.path?.startsWith(path + '/')) player.close(false);
          });
        }
        catch (error) {
          if (error.status === 409) throw new Error(`${error.message}. Close its player and remove any torrent referencing these files from Transfers before retrying.`);
          throw error;
        }
      });
    } else if (action === 'search-add') {
      await addSource(target.dataset.source, false);
      searchView.markAdded(target.dataset.source, state.Torrents);
      notice('Torrent added to transfers.');
    } else if (action === 'search-review') {
      await addSource(target.dataset.source, true);
      searchView.markAdded(target.dataset.source, state.Torrents);
      navigate('overview');
      notice('Torrent added. Choose files when the file list is ready.');
    }
  } catch (error) { report(error); }
  finally {
    pending.delete(key); target.disabled = false;
    renderTorrents();
    if (activeView === 'library') renderLibrary();
    if (activeView === 'library' && ['library-more', 'folder-retry'].includes(action) && libraryPage(path).error && libraryPage(path).retryMore &&
      (document.activeElement === target || document.activeElement === document.body)) {
      const retry = [...$('library').querySelectorAll('[data-action="folder-retry"]')].find(control => control.dataset.path === path);
      if (retry) focusLibraryControl(retry);
    }
    if (action === 'search-add' || action === 'search-review') searchView.renderResults();
  }
});
for (const target of document.querySelectorAll('[data-view]')) target.addEventListener('click', () => navigate(target.dataset.view));
window.addEventListener('popstate', restoreNavigation);
for (const button of document.querySelectorAll('[data-close]')) button.addEventListener('click', () => {
  const panel = button.closest('.inline-panel');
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
$('confirm-delete').addEventListener('click', performConfirmation);
$('confirm-dialog').addEventListener('cancel', event => {
  event.preventDefault();
  closeConfirmation(false);
});
$('confirm-dialog').addEventListener('keydown', event => {
  if (event.key !== 'Tab') return;
  const controls = [...$('confirm-dialog').querySelectorAll('button:not(:disabled)')];
  const destination = event.shiftKey ? controls.at(-1) : controls[0];
  const boundary = event.shiftKey ? controls[0] : controls.at(-1);
  if (!controls.length || document.activeElement === boundary) {
    event.preventDefault();
    destination?.focus({ preventScroll: true });
  }
});
$('notice').lastElementChild.addEventListener('click', () => { $('notice').hidden = true; });
$('retry').addEventListener('click', poll);
$('torrents').addEventListener('toggle', event => {
  if (!event.target.matches('.torrent-files')) return;
  const hash = event.target.closest('article')?.dataset.key;
  if (event.target.open && hash) loadTorrentFiles(hash);
  renderTorrents();
}, true);
$('torrents').addEventListener('change', event => {
  if (!event.target.matches('.review-file-checkbox')) return;
  const { hash, path } = event.target.dataset;
  const selected = reviewSelections.get(hash) || new Set();
  if (event.target.checked) selected.add(path); else selected.delete(path);
  reviewSelections.set(hash, selected);
  renderTorrents();
});
document.addEventListener('visibilitychange', () => {
  clearTimeout(pollTimer);
  if (!document.hidden) poll(true);
});
$('torrent-filter').addEventListener('input', renderTorrents);
$('torrent-filter-clear').addEventListener('click', () => { $('torrent-filter').value = ''; renderTorrents(); $('torrent-filter').focus(); });
$('library-filter').addEventListener('input', () => { filteredClosedFolders.clear(); renderLibrary(); });
$('library-filter-clear').addEventListener('click', () => {
  $('library-filter').value = ''; filteredClosedFolders.clear(); renderLibrary(); $('library-filter').focus();
});
$('library-collapse').addEventListener('click', () => {
  libraryOpenToken++; libraryRestoring = false; library.cancel();
  library.expanded.clear(); filteredClosedFolders.clear(); $('library-filter').value = '';
  folder = []; libraryResolvedPath = ''; library.trim(); setLibraryURL(''); renderLibrary();
  $('library-filter').focus({ preventScroll: true });
});
$('library-sort').addEventListener('change', () => {
  if (!paginatedLibrary()) return renderLibrary();
  reloadLibrary();
});
$('library-refresh').addEventListener('click', reloadLibrary);
$('add-form').addEventListener('submit', async event => {
  event.preventDefault(); const submit = event.submitter; submit.disabled = true;
  const source = $('torrent-source').value;
  try {
    const review = $('add-review').checked;
    await addSource(source, review);
    if ($('torrent-source').value === source) $('torrent-source').value = '';
    $('add-dialog').querySelector('.dialog-error')?.remove();
    notice(review ? 'Torrent added. Choose files when the file list is ready.' : 'Torrent added to transfers.');
  }
  catch (error) { report(error, $('add-dialog')); }
  finally { submit.disabled = false; }
});
$('add-review').addEventListener('change', renderAdd);
$('torrent-upload').addEventListener('change', event => upload([...event.target.files]));
let dragDepth = 0;
const draggingFiles = event => event.dataTransfer?.types.includes('Files');
function endFileDrag() { dragDepth = 0; $('drop-overlay').hidden = true; }
document.addEventListener('dragenter', event => { if (draggingFiles(event)) { event.preventDefault(); dragDepth++; $('drop-overlay').hidden = false; } });
document.addEventListener('dragover', event => { if (draggingFiles(event)) { event.preventDefault(); event.dataTransfer.dropEffect = 'copy'; } });
document.addEventListener('dragleave', event => { if (draggingFiles(event) && --dragDepth <= 0) endFileDrag(); });
document.addEventListener('dragend', endFileDrag);
window.addEventListener('blur', endFileDrag);
document.addEventListener('drop', event => {
  if (!draggingFiles(event)) return;
  event.preventDefault(); endFileDrag();
  if (event.dataTransfer.files.length) upload([...event.dataTransfer.files]);
});
function showSetting(field, value) {
  if (field.type === 'checkbox') field.checked = !!value;
  else field.value = field.name.endsWith('RateLimit') ? value / 1024 : value;
}
function closeSettings() {
  const panel = $('settings-dialog');
  const restore = panel.contains(document.activeElement) ||
    document.activeElement === $('settings-button') || document.activeElement === document.body;
  panel.querySelector('.dialog-error')?.remove();
  panel.hidden = true;
  $('settings-button').setAttribute('aria-expanded', 'false');
  if (restore) {
    $('settings-button').focus({ preventScroll: true });
    if (settingsReturn?.view === activeView) window.scrollTo({ top: settingsReturn.scroll, behavior: 'instant' });
  }
  settingsReturn = undefined;
}
$('settings-button').addEventListener('click', () => {
  if (!$('settings-dialog').hidden) {
    closeSettings();
    return;
  }
  settingsReturn = { view: activeView, scroll: scrollY };
  configDraft = structuredClone({ DownloadRateLimit: 0, UploadRateLimit: 0, MaxActiveDownloads: 0, CompletedRetentionHours: 0, ...state.Config });
  for (const field of $('settings-form').elements) if (field.name in configDraft) {
    showSetting(field, configDraft[field.name]);
  }
  $('settings-dialog').querySelector('.dialog-error')?.remove();
  $('settings-dialog').hidden = false;
  $('settings-button').setAttribute('aria-expanded', 'true');
  $('settings-dialog').scrollIntoView({ behavior: 'instant', block: 'start' });
  $('config-directory').focus({ preventScroll: true });
});
$('settings-form').addEventListener('submit', async event => {
  event.preventDefault(); const submit = event.submitter; submit.disabled = true;
  const draft = configDraft, revision = settingsRevision;
  const config = { ...state.Config };
  const submittedFields = new Map();
  for (const field of event.target.elements) if (field.name) {
    submittedFields.set(field, field.type === 'checkbox' ? field.checked : field.value);
    const value = field.type === 'checkbox' ? field.checked : field.type === 'number' ? (field.name.endsWith('RateLimit') ? Math.round(Number(field.value) * 1024) : Number(field.value)) : field.value;
    if (value !== configDraft[field.name] || !(field.name in config)) config[field.name] = value;
  }
  try {
    await mutate('/api/configure', JSON.stringify(config));
    const sameDraft = configDraft === draft;
    if (sameDraft) {
      for (const [field, value] of submittedFields) {
        if ((field.type === 'checkbox' ? field.checked : field.value) === value) showSetting(field, config[field.name]);
      }
      configDraft = config;
      $('settings-dialog').querySelector('.dialog-error')?.remove();
    }
    if (sameDraft && settingsRevision === revision && !$('settings-dialog').hidden) {
      closeSettings();
    }
    notice(sameDraft && settingsRevision !== revision && !$('settings-dialog').hidden ?
      'Server settings saved. Your newer edits are still unsaved.' : 'Server settings saved.');
  }
  catch (error) { report(error, configDraft === draft ? $('settings-dialog') : undefined); }
  finally { submit.disabled = false; }
});
$('settings-form').addEventListener('input', () => { settingsRevision++; });
$('settings-form').addEventListener('invalid', event => {
  const details = event.target.closest('details');
  if (details) details.open = true;
}, true);
restoreNavigation();
poll();
