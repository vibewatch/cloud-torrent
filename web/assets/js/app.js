import { t, language, initializeLanguage } from './i18n.js';
import { bytes, clamp, fileURL, fileReadiness, fileComplete, fileKind, isMedia, request, torrentStatus, torrentStatusCode, downloadFinished, etaLabel } from './utils.js';
import { Player } from './player.js';
import { element, reconcile } from './dom.js';
import { actionIcon, fileIcon } from './icons.js';
import { LibraryStore } from './library-store.js';
import { SearchView } from './search.js';
import { MovieView } from './movies.js';
import { MediaLibraryView } from './media-library.js';
import { enhanceUIControls, positionPopover } from './ui-controls.js';

initializeLanguage();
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
let activeView = 'movies', stateLoaded = false, libraryOpenToken = 0, libraryResolvedPath, libraryRestoring = false;
let libraryNeedsRefresh = false;
let transferRequestSequence = 0;
let readiness;
function fileReady(path, fallback = true) {
  readiness ??= fileReadiness(state.Torrents);
  return readiness.get(path) ?? fallback;
}
const library = new LibraryStore(() => { if (activeView === 'library') renderLibrary(); });
const folderPositions = new Map();
const selectedFiles = new Set();
let selectingFiles = false, fileSearchTimer;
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
let playbackReturnScroll = 0;
const player = new Player(() => state, open => {
  if (open && !$('library-workspace').classList.contains('playing')) playbackReturnScroll = scrollY;
  $('library-workspace').classList.toggle('playing', open);
  $('library-workspace').hidden = !open && activeView !== 'library';
  if (!open && matchMedia('(max-width: 700px)').matches && ['library', 'media'].includes(activeView)) {
    requestAnimationFrame(() => window.scrollTo({ top: playbackReturnScroll, behavior: 'instant' }));
  }
});
const text = (id, value) => { if ($(id).textContent !== String(value)) $(id).textContent = value; };
const button = (label, action, data = {}, style = 'small') => element('button', { type: 'button', class: style, disabled: busy({ action, ...data }), 'data-action': action, ...Object.fromEntries(Object.entries(data).map(([key, value]) => [`data-${key}`, String(value)])) }, label);
function iconButton(label, icon, action, data = {}, style = '') {
  return element('button', {
    type: 'button', class: `row-action-icon ${style}`.trim(), disabled: busy({ action, ...data }),
    title: label, 'aria-label': label, 'data-action': action, 'data-key': `action:${action}`,
    ...Object.fromEntries(Object.entries(data).map(([key, value]) => [`data-${key}`, String(value)])),
  }, actionIcon(icon));
}
function playButton(path, ready, style = '') {
  const play = iconButton(ready ? t('Play') : t('Not ready'), 'play', 'play', { path, ready }, ready ? style : '');
  play.disabled ||= !ready;
  if (!ready) play.title = t('Available after downloading and verification finish.');
  return play;
}
const download = (path, label = t('Download')) => element('a', {
  class: 'row-action-icon', href: `${fileURL(path)}?save=1`, title: label, 'aria-label': label, 'data-key': 'action:download',
}, actionIcon('download'));
const searchView = new SearchView(button);
const movieView = new MovieView(button);
let mediaLibraryView;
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
mediaLibraryView = new MediaLibraryView(player, notice, report);
function renderTorrents() {
  if (activeView !== 'overview') return;
  const entries = Object.entries(state.Torrents || {}).filter(([, torrent]) => !downloadFinished(torrent));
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
      !torrent.Loaded || ['metadata', 'review-metadata'].includes(torrent.Status) ? t('Size unknown') : `${bytes(hasSelection ? torrent.SelectedDownloaded : torrent.Downloaded)} / ${bytes(hasSelection ? torrent.SelectedSize : torrent.Size)}${hasSelection ? t(' selected') : ''}`,
      !torrent.Loaded || ['metadata', 'review-metadata'].includes(torrent.Status) ? null : `${progress.toFixed(1)}%`,
      `↓ ${bytes(torrent.DownloadRate)}/s`);
    if (torrent.UploadRate != null) metrics.append(element('span', {}, `↑ ${bytes(torrent.UploadRate)}/s`));
    if (torrent.Uploaded != null) metrics.append(element('span', {}, t`${bytes(torrent.Uploaded)} uploaded`));
    if (torrent.ActivePeers != null || torrent.TotalPeers != null) metrics.append(element('span', {}, t`${torrent.ActivePeers ?? '—'} / ${torrent.TotalPeers ?? '—'} peers`));
    if (['downloading', 'waiting', 'metadata', 'queued'].includes(torrent.Status) || (!torrent.Status && torrent.Started && progress < 100)) metrics.append(element('span', {}, etaLabel(torrent.ETASeconds)));
    const toggleLabel = retryable(torrent) ? t('Retry') : torrent.Started ? t('Pause') : t('Resume');
    const primaryAction = torrent.Review ?
      (fileState?.error ? iconButton(t('Retry file list'), 'retry', 'review-open', { hash }, 'primary') : null) :
      iconButton(toggleLabel, retryable(torrent) ? 'retry' : torrent.Started ? 'pause' : 'resume', 'torrent-toggle', { hash }, 'primary');
    const row = element('div', { class: 'row' },
      element('div', { class: 'row-icon', 'data-status': statusCode, 'aria-hidden': 'true' }, marker),
      element('div', { class: 'row-main' },
        element('span', { class: 'row-title' }, torrent.Name || hash),
        metrics,
        element('progress', { max: 100, value: progress, 'aria-label': t`${torrent.Name || t('Torrent')} progress` }),
        torrent.Error ? element('p', { class: 'torrent-error', role: 'alert', 'data-key': 'torrent-error' }, torrent.Error) : null),
      element('div', { class: 'row-actions' }, primaryAction,
        iconButton(torrent.Review ? t('Cancel review') : t('Remove'), 'delete', 'torrent-delete', { hash }, 'danger')));
    const fileCount = torrent.FileCount ?? torrent.Files?.length ?? filesForTorrent.length;
    const files = element('details', { class: 'torrent-files', open: expanded.has(hash) }, element('summary', {}, !torrent.Loaded ? t('Getting file list…') : t`${fileCount} file${fileCount === 1 ? '' : 's'}`));
    if (expanded.has(hash) && fileState?.loading && !fileState.loaded && !fileState.error) files.append(element('p', { class: 'muted', role: 'status', 'data-key': 'files-loading' }, t('Loading files…')));
    if (expanded.has(hash) && fileState?.error) files.append(element('p', { class: 'torrent-error', role: 'alert', 'data-key': 'files-error' }, fileState.error));
    if (torrent.Review && filesForTorrent.length) {
      if (!reviewSelections.has(hash)) reviewSelections.set(hash, new Set(filesForTorrent.filter(file => file.Selected !== false).map(file => file.Path)));
      const selected = reviewSelections.get(hash);
      const selectedSize = filesForTorrent.reduce((size, file) => size + (selected.has(file.Path) ? Number(file.Size) || 0 : 0), 0);
      const confirm = button(t('Download selected'), 'review-confirm', { hash }, 'small primary');
      confirm.disabled ||= selected.size === 0;
      files.append(element('div', { class: 'review-actions', 'data-key': 'review-actions', 'aria-busy': String(busy({ hash })) },
        element('span', { class: 'muted' }, t`${selected.size} of ${filesForTorrent.length} selected · ${bytes(selectedSize)}`),
        element('div', { class: 'review-selection-actions' },
          button(t('Select all'), 'review-all', { hash }, 'small secondary'),
          button(t('Clear'), 'review-none', { hash }, 'small secondary')),
        element('div', { class: 'review-submit-actions' },
          button(t('Cancel review'), 'torrent-delete', { hash }, 'small secondary'), confirm)));
    }
    for (const file of expanded.has(hash) ? filesForTorrent : []) {
      let name = element('span', {}, file.Path);
      const controls = element('div', {}, element('span', { class: 'muted' }, `${clamp(file.Percent).toFixed(0)}% · ${bytes(file.Size)}`));
      if (torrent.Review) {
        name = element('label', { class: 'torrent-file-select' },
          element('input', { type: 'checkbox', class: 'review-file-checkbox', 'data-hash': hash, 'data-path': file.Path, disabled: busy({ hash }) }),
          element('span', {}, file.Path));
      } else {
        controls.append(button(file.Started ? t('Stop') : t('Start'), 'file-toggle', { hash, path: file.Path }));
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
  text('torrent-empty-title', entries.length ? t('No matching transfers') : t('Nothing downloading yet'));
  text('torrent-empty-description', entries.length ? t('Try a different filter or clear it to see all transfers.') : t('Paste a link, choose a .torrent file, or search public indexes.'));
  $('empty-search').hidden = entries.length > 0;
  $('torrent-filter-clear').hidden = !query;
  text('torrent-count', query ? t`${shown} of ${entries.length}` : entries.length);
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
      if (!Array.isArray(files)) throw new Error(t('Invalid torrent file response.'));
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
  return [...items].sort((a, b) => Number(!!b.Directory) - Number(!!a.Directory) ||
    (sort === 'size' ? Number(b.Size) - Number(a.Size) :
      sort === 'newest' ? (Date.parse(b.Modified) || 0) - (Date.parse(a.Modified) || 0) :
        a.Name.localeCompare(b.Name, undefined, { numeric: true, sensitivity: 'base' })) || a.Name.localeCompare(b.Name, undefined, { numeric: true }));
}
function libraryFiles(path) {
  const parent = path.split('/').slice(0, -1).join('/');
  return sortedLibraryItems(libraryItems(parent)).filter(file => !file.Directory)
    .map(file => ({ ...file, path: file.Path ?? `${parent}/${file.Name}`.replace(/^\//, '') }));
}
function closeFileMenus() {
  for (const menu of $('library').querySelectorAll('.file-action-list:popover-open')) menu.hidePopover();
}
function positionFileMenus() {
  for (const menu of $('library').querySelectorAll('.file-action-list:popover-open'))
    positionPopover(menu, menu.previousElementSibling);
}
$('library').addEventListener('toggle', event => {
  if (!event.target.matches('.file-action-list') || event.newState !== 'open') return;
  positionFileMenus();
  event.target.querySelector('[role="menuitem"]:not(:disabled)')?.focus({ preventScroll: true });
}, true);
$('library').addEventListener('keydown', event => {
  const menu = event.target.closest('.file-action-list');
  if (!menu) return;
  const controls = [...menu.querySelectorAll('[role="menuitem"]:not(:disabled)')];
  const index = controls.indexOf(document.activeElement);
  if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
    event.preventDefault();
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? controls.length - 1 :
      (index + (event.key === 'ArrowDown' ? 1 : -1) + controls.length) % controls.length;
    controls[next]?.focus();
  } else if (event.key === 'Escape' || event.key === 'Tab') {
    if (event.key === 'Escape') event.preventDefault();
    menu.hidePopover();
    menu.previousElementSibling.focus({ preventScroll: true });
  }
});
$('library').addEventListener('click', event => {
  if (event.target.closest('.file-action-list [role="menuitem"]')) closeFileMenus();
});
window.addEventListener('resize', positionFileMenus);
document.addEventListener('scroll', positionFileMenus, { capture: true, passive: true });
window.visualViewport?.addEventListener('resize', positionFileMenus);
window.visualViewport?.addEventListener('scroll', positionFileMenus);
function renderLibrary() {
  const path = folder.join('/'), paginated = paginatedLibrary(), query = $('library-filter').value.trim().toLowerCase();
  const page = libraryPage(path), loading = paginated && page.loading;
  const firstError = paginated && page.error;
  $('library-truncated').hidden = paginated || !state.Downloads?.Truncated;
  $('library-refresh').hidden = !paginated;
  $('library-refresh').disabled = loading || libraryRestoring;
  $('library-up').disabled = !path;
  $('library-filter-clear').hidden = !query;
  $('library-filter-help').hidden = !query;
  $('library-filter-help').textContent = paginated ?
    t('Searches names in this folder, including items not yet loaded. Subfolders are not searched.') :
    t('Filters names in this folder. This legacy server may provide only a partial listing.');
  $('library').setAttribute('aria-busy', String(paginated && loading));
  const crumbs = document.createDocumentFragment();
  crumbs.append(button(t('Downloads'), 'folder-toggle', { path: '' }, 'text-button'));
  if (folder.length > 2) crumbs.append(element('span', { 'aria-label': t('Earlier folders') }, '/ …'));
  folder.slice(-2).forEach((segment, offset) => {
    const index = Math.max(0, folder.length - 2) + offset;
    crumbs.append(element('span', { 'aria-hidden': 'true' }, '/'),
      index === folder.length - 1 ? element('span', { 'aria-current': 'location' }, segment) :
        button(segment, 'folder-toggle', { path: folder.slice(0, index + 1).join('/') }, 'text-button'));
  });
  reconcile($('library-breadcrumbs'), crumbs);
  const fragment = document.createDocumentFragment();
  const visible = new Set();
  let shown = 0;
  function appendFolder(container, path, depth = 0) {
    const page = libraryPage(path), search = depth === 0 ? query : '';
    for (const file of paginated ? libraryItems(path) : sortedLibraryItems(libraryItems(path))) {
      const itemPath = file.Path ?? `${path}/${file.Name}`.replace(/^\//, '');
      if (search && !file.Name.toLowerCase().includes(search)) continue;
      visible.add(itemPath);
      if (depth === 0) shown++;
      const ready = fileReady(itemPath, file.Ready !== false);
      const menuID = `file-menu-${encodeURIComponent(itemPath)}`;
      const actions = element('div', { class: 'file-actions', 'data-key': 'actions' },
        element('button', { type: 'button', class: 'file-actions-toggle', 'aria-label': t`Actions for ${file.Name}`, 'aria-haspopup': 'menu', popovertarget: menuID }, '⋯'));
      const menu = element('div', { id: menuID, class: 'file-action-list', popover: 'auto', role: 'menu', 'aria-label': t`Actions for ${file.Name}` });
      if (file.Directory) menu.append(button(t('Open folder'), 'folder-toggle', { path: itemPath }, 'small secondary'));
      menu.append(button(t('Details'), 'file-details', { path: itemPath }, 'small secondary'), !ready ?
        element('span', { class: 'not-ready row-action-status', title: t('Available after downloading and verification finish.'), 'data-key': 'status:download' }, file.Directory ? t('ZIP not ready') : t('Download not ready')) :
        element('a', { class: 'button small', href: `${fileURL(itemPath)}?save=1` }, file.Directory ? t('Download ZIP') : t('Download')),
      button(t('Delete'), 'download-delete', { path: itemPath, directory: !!file.Directory }, 'small danger'));
      for (const control of menu.querySelectorAll('button, a')) control.setAttribute('role', 'menuitem');
      actions.append(menu);
      const date = Date.parse(file.Modified);
      const title = element('span', { class: 'row-title', title: file.Name }, file.Name);
      const kind = file.Directory ? t('Folder') : language() === 'en' ? fileKind(itemPath) : t(fileKind(itemPath).replace(/^./, character => character.toUpperCase()));
      const size = file.Directory ? '—' : bytes(file.Size);
      const modified = Number.isFinite(date) ? new Date(date).toLocaleDateString(language()) : '—';
      const metadata = file.Directory ? kind : `${kind} · ${size}`;
      const playable = !file.Directory && isMedia(itemPath);
      const icon = element('div', { class: 'row-icon library-file-icon', 'aria-hidden': 'true' },
        fileIcon(itemPath, file.Directory, library.expanded.has(itemPath)),
        playable ? element('span', { class: 'library-play-indicator' }, actionIcon('play')) : null);
      const details = element('div', { class: 'row-main' }, title,
        element('span', { class: 'row-meta library-compact-meta' }, metadata),
        !ready ? element('span', { class: 'not-ready library-readiness' }, t('Downloading or verifying')) : null);
      const name = element('span', { class: 'library-name' },
        element('span', { class: 'tree-chevron', 'aria-hidden': 'true' }, file.Directory ? library.expanded.has(itemPath) ? '▾' : '▸' : ''),
        selectingFiles ? element('span', { class: 'file-selection-mark', 'aria-hidden': 'true' }, selectedFiles.has(itemPath) ? '✓' : '○') : null,
        icon, details);
      const action = selectingFiles ? 'file-select' : file.Directory ? 'folder-expand' : playable && ready ? 'play' : 'file-details';
      const target =
        element('button', {
          type: 'button', class: `library-file-target${file.Directory ? ' library-folder-toggle' : ''}`,
          'aria-label': file.Directory && !selectingFiles ? file.Name : `${selectingFiles ? t('Select') : playable && ready ? t('Play') : t('Details for')} ${file.Name}`,
          'aria-pressed': selectingFiles ? String(selectedFiles.has(itemPath)) : null,
          'aria-expanded': file.Directory && !selectingFiles ? String(library.expanded.has(itemPath)) : null,
          'data-action': action, 'data-key': 'target', 'data-path': itemPath, 'data-ready': String(ready),
        }, name,
        element('span', { class: 'library-column library-modified' }, modified),
        element('span', { class: 'library-column library-kind' }, kind),
        element('span', { class: 'library-column library-size' }, size));
      const row = element('div', { class: `row library-row${file.Directory ? ' library-folder-row' : ''}`, style: `--tree-depth:${depth}` },
      target, selectingFiles ? null : actions);
      const entry = element('div', { class: 'library-entry', 'data-key': itemPath }, row);
      if (file.Directory && library.expanded.has(itemPath)) {
        const children = element('div', { class: 'library-children', role: 'group', 'aria-label': file.Name, 'data-key': 'children' });
        appendFolder(children, itemPath, depth + 1);
        entry.append(children);
      }
      container.append(entry);
    }
    if (paginated && page.loading) container.append(element('p', { class: 'library-node-status', role: 'status' }, t('Loading files…')));
    if (paginated && page.error) container.append(element('p', { class: 'library-node-status torrent-error', role: 'alert' }, page.error),
      button(t('Retry'), 'folder-retry', { path }, 'small secondary library-node-more'));
    else if (paginated && page.nextCursor) container.append(button(t('Load more'), 'library-more', { path }, 'small secondary library-node-more'));
    if (depth > 0 && !(paginated ? page.loading || page.error || !page.loaded : false) && !libraryItems(path).length)
      container.append(element('p', { class: 'library-node-status' }, t('Empty folder')));
  }
  appendFolder(fragment, path);
  reconcile($('library'), fragment);
  positionFileMenus();
  for (const selected of selectedFiles) if (!visible.has(selected)) selectedFiles.delete(selected);
  text('library-count', paginated ? `${shown} / ${page.total}` : shown);
  const libraryStatus = loading ? t('Loading files…') : firstError ? t`Could not load folder: ${firstError}` : '';
  text('library-status', libraryStatus);
  $('library-status').hidden = !paginated || !libraryStatus;
  $('library-empty').hidden = shown > 0 || loading || !!firstError;
  text('library-empty-title', query ? t('No matching files in this folder') : path ? t('This folder is empty') : t('No downloaded files yet'));
  text('library-empty-description', query ? t('Try another name or clear the search. Subfolders are not included.') : t('Your downloaded files appear here automatically.'));
  $('library-selection').hidden = !selectingFiles;
  $('library-select').setAttribute('aria-pressed', String(selectingFiles));
  text('library-select', selectingFiles ? t('Done') : t('Select'));
  text('library-selected-count', t`${selectedFiles.size} selected`);
  $('library-delete-selected').disabled = !selectedFiles.size;
}
function invalidateLibrary() {
  library.invalidate({ preserve: true });
}
async function loadLibrary(path = '', more = false) {
  if (!paginatedLibrary() || activeView !== 'library') return;
  return library.load(path, more, $('library-sort').value, path === folder.join('/') ? $('library-filter').value.trim() : '');
}
async function reloadLibrary() {
  libraryNeedsRefresh = false;
  invalidateLibrary();
  return resumeLibrary();
}
function removeLibraryEntry(path) {
  if ($('library-details').dataset.path === path) $('library-details').hidden = true;
  const parent = path.split('/').slice(0, -1).join('/');
  const page = library.nodes.get(parent);
  if (page) {
    const remaining = page.items.filter(file => file.Path !== path);
    page.total = Math.max(0, page.total - (page.items.length - remaining.length));
    page.items = remaining;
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
  library.cancel();
  library.expanded.clear();
  library.expanded.add(path);
  folder = path ? path.split('/').filter(Boolean) : [];
  selectedFiles.clear();
  selectingFiles = false;
  $('library-details').hidden = true;
  try {
    renderLibrary();
    if (paginatedLibrary() && !libraryPage(path).loaded) await loadLibrary(path);
    if (token === libraryOpenToken) libraryResolvedPath = path;
  } finally {
    if (token === libraryOpenToken) {
      libraryRestoring = false;
      renderLibrary();
      window.scrollTo({ top: folderPositions.get(path)?.scroll || 0, behavior: 'instant' });
    }
  }
}
async function resumeLibrary() {
  const path = folder.join('/'), revision = library.revision;
  async function resume(path) {
    if (activeView !== 'library' || revision !== library.revision) return;
    if (!libraryPage(path).loaded && !libraryPage(path).error) await loadLibrary(path);
    if (activeView !== 'library' || revision !== library.revision) return;
    for (const file of libraryItems(path)) {
      const child = file.Path ?? `${path}/${file.Name}`.replace(/^\//, '');
      if (file.Directory && library.expanded.has(child)) await resume(child);
    }
  }
  await resume(path);
  renderLibrary();
}
function rememberFolder() {
  folderPositions.set(folder.join('/'), { scroll: scrollY, query: $('library-filter').value, sort: $('library-sort').value });
  if (folderPositions.size > 32) folderPositions.delete(folderPositions.keys().next().value);
}
async function toggleLibraryFolder(path) {
  rememberFolder();
  restoreFolderControls(path);
  setLibraryURL(path);
  await openLibraryPath(path);
}
async function expandLibraryFolder(path) {
  if (library.expanded.has(path)) library.collapse(path);
  else {
    library.expanded.add(path);
    if (paginatedLibrary() && !libraryPage(path).loaded) await loadLibrary(path);
  }
  renderLibrary();
}
function restoreFolderControls(path) {
  clearTimeout(fileSearchTimer);
  const position = folderPositions.get(path);
  const query = position?.query || '', sort = position?.sort || $('library-sort').value;
  if ($('library-filter').value !== query || $('library-sort').value !== sort) library.invalidate();
  $('library-filter').value = query;
  $('library-sort').value = sort;
  $('library-sort').dispatchEvent(new Event('custom-select-sync'));
}
function navigate(view, path = folder.join('/'), push = true) {
  closeFileMenus();
  closeConfirmation(false);
  movieView.closeDetails(false);
  if (activeView === 'library') rememberFolder();
  if (view === 'settings' && activeView !== 'settings') settingsReturn = { view: activeView, scroll: scrollY };
  activeView = ['overview', 'library', 'media', 'movies', 'discover', 'settings'].includes(view) ? view : 'movies';
  if (activeView !== 'library' && activeView !== 'media') player.close(false);
  const changed = folder.join('/') !== path;
  if (activeView === 'library') restoreFolderControls(path);
  folder = path ? path.split('/').filter(Boolean) : [];
  for (const nav of document.querySelectorAll('[data-view]')) {
    const selected = nav.dataset.view === activeView || nav.closest('.main-nav') && nav.dataset.view === 'library' && activeView === 'media';
    nav.classList.toggle('active', selected);
    if (selected) nav.setAttribute('aria-current', 'page'); else nav.removeAttribute('aria-current');
  }
  for (const view of ['overview', 'movies', 'discover', 'media', 'library']) $(`${view}-view`).hidden = activeView !== view;
  $('settings-dialog').hidden = activeView !== 'settings';
  $('settings-button').classList.toggle('active', activeView === 'settings');
  if (activeView === 'settings') {
    $('settings-button').setAttribute('aria-current', 'page');
    if (!configDraft && stateLoaded) initializeSettings();
  } else $('settings-button').removeAttribute('aria-current');
  $('collection-heading').hidden = activeView !== 'library' && activeView !== 'media';
  $('library-workspace').hidden = activeView !== 'library' && activeView !== 'media';
  $('library-view').hidden = activeView !== 'library';
  text('page-title', { overview: t('Downloads'), library: t('Library files'), media: t('Library review'), movies: t('Browse Movies and TV'), discover: t('Search torrents'), settings: t('Settings') }[activeView]);
  for (const id of ['add-dialog', 'status-strip']) $(id).hidden = activeView !== 'overview';
  if (activeView === 'discover') searchView.loadOptions();
  if (activeView === 'movies') movieView.load();
  if (activeView === 'media') mediaLibraryView.load();
  if (push) {
    const url = new URL(location.href);
    url.searchParams.set('view', activeView);
    if (folder.length) url.searchParams.set('path', folder.join('/')); else url.searchParams.delete('path');
    if (url.href !== location.href) history.pushState(null, '', url);
  }
  if (activeView === 'library') {
    if (paginatedLibrary() && libraryNeedsRefresh) reloadLibrary();
    else if (changed || libraryResolvedPath !== path) openLibraryPath(path);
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
  navigate(params.get('view') || 'movies', params.get('path') || '', false);
}
function renderAdd() {
  text('add-submit', $('add-review').checked ? t('Review files') :
    !stateLoaded ? t('Add torrent') : state.Config.AutoStart ? t('Start download') : t('Add paused'));
}
function render() {
  renderAdd();
  if (activeView === 'settings' && !configDraft) initializeSettings();
  const torrents = Object.values(state.Torrents || {}), stats = state.Stats || {}, sys = stats.System || {};
  text('stat-speed', `${bytes(torrents.reduce((sum, torrent) => sum + (Number(torrent.DownloadRate) || 0), 0))}/s`);
  text('stat-active', torrents.filter(torrent => torrent.Active === true ||
    (torrent.Active == null && (torrent.Status ? ['metadata', 'waiting', 'downloading'].includes(torrent.Status) : torrent.Started && Number(torrent.Percent) < 100))).length);
  text('stat-total', t`${torrents.filter(torrent => !downloadFinished(torrent)).length} unfinished downloads`);
  text('stat-storage', '—');
  text('stat-disk', t('Statistics unavailable'));
  text('stat-cpu', sys.set ? `${clamp(sys.cpu).toFixed(1)}% CPU` : '—');
  text('stat-memory', sys.set ? t`${bytes(sys.memoryUsed)} / ${bytes(sys.memoryTotal)} memory` : t('Statistics unavailable'));
  const diskFree = sys.diskFree ?? state.Health?.DiskFree ?? (sys.set ? Math.max(0, sys.diskTotal - sys.diskUsed) : null);
  if (diskFree != null) {
    text('stat-storage', bytes(diskFree));
    text('stat-disk', sys.set ? t`of ${bytes(sys.diskTotal)}` : 'available');
  }
  const warnings = state.Health?.Warnings || [];
  text('health-warning', warnings.join(' · ') || (state.Health?.Status === 'degraded' ? t('Server health is degraded.') : ''));
  $('health-warning').hidden = !$('health-warning').textContent;
  const caps = [[t('Download'), state.Config?.DownloadRateLimit], [t('Upload'), state.Config?.UploadRateLimit]].filter(([, value]) => Number(value) > 0);
  const rateCap = $('rate-cap'), capDescription = caps.map(([name, value]) => `${name}: ${value / 1024} KiB/s`).join(' · ');
  rateCap.hidden = !caps.length;
  if (capDescription) rateCap.title = capDescription;
  else {
    rateCap.removeAttribute('title');
    rateCap.removeAttribute('data-tooltip');
  }
  text('version', `Cloud Torrent ${stats.Version || ''}`);
  const uptime = typeof stats.Uptime === 'string' ? Math.max(0, Math.floor((Date.now() - Date.parse(stats.Uptime)) / 3600000)) : null;
  text('system-details', `${stats.Runtime || ''}${sys.set ? t` · ${sys.goRoutines || 0} goroutines · ${bytes(sys.goMemory)} Go memory` : ''}${Number.isFinite(uptime) ? t` · Up ${uptime}h` : ''}`);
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
    const root = paginatedLibrary() ? libraryPage(path) : null;
    if (root && !root.loaded && !root.loading && !root.error && !libraryRestoring) loadLibrary(path);
  }
}
function updateLibraryState(previous) {
  if (!stateLoaded) return;
  if (previous.Config?.DownloadDirectory !== state.Config?.DownloadDirectory) {
    libraryOpenToken++; libraryRestoring = false; libraryNeedsRefresh = false;
    library.invalidate(); library.expanded.clear(); folderPositions.clear(); selectedFiles.clear();
    $('library-filter').value = '';
    $('library-details').hidden = true;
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
      text('connection', t('Connected')); $('connection').classList.add('online'); $('retry').hidden = true;
    } catch (error) {
      text('connection', t('Offline')); $('connection').classList.remove('online'); $('retry').hidden = false;
      $('connection').title = t`Retrying automatically. ${error.message}`;
    } finally {
      pollTask = null;
      if (!document.hidden) pollTimer = setTimeout(poll, 2000);
    }
  })();
  return pollTask;
}
async function mutate(url, body, method = 'POST', onSuccess) {
  const response = await request(url, { method, body, signal: AbortSignal.timeout(60000) });
  onSuccess?.();
  await poll(true);
  if (paginatedLibrary() && activeView === 'library') await reloadLibrary();
  return response;
}
let confirmation;
function focusLibraryControl(control) {
  control.focus({ preventScroll: true });
  const bounds = control.getBoundingClientRect(), heading = document.querySelector('.library-heading').getBoundingClientRect();
  if (bounds.top < Math.max(0, heading.bottom) || bounds.bottom > innerHeight) control.scrollIntoView({ block: 'nearest' });
}
function libraryEntryControl(entry) {
  return entry?.querySelector(':scope > .library-row .library-folder-toggle, :scope > .library-row button.library-file-target:not(:disabled), :scope > .library-row .row-action-icon:not(:disabled)');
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
  if (anchor.closest('.file-action-list')) anchor = anchor.closest('.file-actions').querySelector('.file-actions-toggle');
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
  text('confirm-delete', t('Working…'));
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
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) throw new Error(t('Use a magnet link or an HTTP(S) torrent URL without embedded credentials.'));
  return mutate(`/api/url${suffix}`, url.href);
}
async function upload(files) {
  const errors = [];
  const review = $('add-review').checked;
  const suffix = review ? '?review=1' : '';
  for (const file of files) {
    if (!file.name.toLowerCase().endsWith('.torrent')) { errors.push(t`${file.name}: choose a .torrent file.`); continue; }
    try { await mutate(`/api/torrentfile${suffix}`, file); } catch (error) { errors.push(`${file.name}: ${error.message}`); }
  }
  $('torrent-upload').value = '';
  if (errors.length) report(new Error(errors.join(' ')), $('add-dialog'));
  else {
    $('add-dialog').querySelector('.dialog-error')?.remove();
    notice(review ?
      t`Added ${files.length} torrent file${files.length === 1 ? '' : 's'}. Choose files when ready.` :
      t`Added ${files.length} torrent file${files.length === 1 ? '' : 's'}.`);
  }
}
document.addEventListener('click', async event => {
  const target = event.target.closest('[data-action]');
  if (!target || target.disabled || busy(target.dataset)) return;
  const { action, hash, path, source } = target.dataset;
  if (action === 'open-library') { navigate('library'); return; }
  if (action === 'file-select') {
    if (selectedFiles.has(path)) selectedFiles.delete(path); else selectedFiles.add(path);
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
    $('library-details').replaceChildren(
      element('div', { class: 'panel-heading' }, element('h3', {}, file.Name), button(t('Close details'), 'file-details-close')),
      element('p', {}, path),
      element('p', { class: 'muted' }, file.Directory ? t('Folder') : `${language() === 'en' ? fileKind(path) : t(fileKind(path).replace(/^./, character => character.toUpperCase()))} · ${bytes(file.Size)}`),
      !ready ? element('p', { class: 'not-ready' }, t('Downloading or verifying. Available when verification finishes.')) :
        element('a', { class: 'button', href: `${fileURL(path)}?save=1` }, file.Directory ? t('Download ZIP') : t('Download')),
      ready && !file.Directory && /\.(png|jpe?g|webp|gif|avif)$/i.test(path) ?
        element('img', { src: fileURL(path), alt: file.Name, class: 'file-image-preview' }) : null);
    $('library-details').hidden = false;
    $('library-details').scrollIntoView({ block: 'nearest' });
    $('library-details').querySelector('button').focus({ preventScroll: true });
    return;
  }
  if (action === 'view-transfers') {
    navigate('overview');
    return;
  }
  if (action === 'catalog-search') {
    navigate('discover');
    try {
      await searchView.searchFor(target.dataset.query, target.dataset.category, {
        id: target.dataset.id,
        kind: target.dataset.kind,
      });
    } catch (error) {
      report(error);
    }
    return;
  }
  if (action === 'catalog-downloads') {
    await movieView.loadDownloads(target.dataset.id, target.dataset.kind);
    return;
  }
  if (action === 'catalog-details') {
    movieView.openDetails(target.dataset.id, target.dataset.kind, target);
    return;
  }
  if (action === 'catalog-season') {
    movieView.openSeason(target.dataset.id, target);
    return;
  }
  if (action === 'catalog-episode') {
    movieView.selectEpisode(target.dataset.id);
    return;
  }
  if (action === 'folder-toggle') {
    await toggleLibraryFolder(path);
    return;
  }
  if (action === 'folder-expand') { await expandLibraryFolder(path); return; }
  const key = operationKey(target.dataset);
  pending.add(key);
  target.disabled = true;
  if (hash || action.startsWith('bulk-')) renderTorrents();
  if (action === 'search-add' || action === 'search-review') {
    searchView.renderResults();
  }
  if (action === 'catalog-add' || action === 'catalog-review') movieView.setPending(source, true);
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
      if (target.dataset.ready === 'false' || !fileReady(path)) throw new Error(t('This file is not ready. Wait for the download and verification to finish.'));
      const playlist = libraryFiles(path).filter(file => isMedia(file.path) && fileReady(file.path, file.Ready !== false)).map(file => file.path);
      if (!playlist.includes(path)) playlist.push(path);
      if (activeView !== 'library') navigate('library', path.split('/').slice(0, -1).join('/'));
      await player.open(path, playlist, true, target);
    } else if (action.startsWith('bulk-')) await mutate('/api/torrents?unfinished=1', action === 'bulk-start' ? 'start' : 'stop');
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
      notice(t('Download started with the selected files.'));
    }
    else if (action === 'torrent-toggle') await mutate('/api/torrent', `${state.Torrents[hash]?.Started && !retryable(state.Torrents[hash]) ? 'stop' : 'start'}:${hash}`);
    else if (action === 'file-toggle') {
      const file = torrentFiles(hash, state.Torrents[hash]).find(file => file.Path === path);
      let newerThan;
      await mutate('/api/file', `${file?.Started ? 'stop' : 'start'}:${hash}:${path}`, 'POST', () => { newerThan = transferRequestSequence; });
      await loadTorrentFiles(hash, { refresh: true, newerThan });
    } else if (action === 'torrent-delete') {
      await confirmAction(t('Remove torrent?'), t('This stops the torrent and removes it from transfers. Downloaded files stay in your library.'), t('Remove torrent'), target, () => mutate('/api/torrent', `delete:${hash}`));
    } else if (action === 'download-delete') {
      await confirmAction(t('Delete from your library?'), t`Permanently delete “${path}”${target.dataset.directory === 'true' ? t(' and all its contents') : ''}? Any transfer using these files will also be removed. This cannot be undone.`, t('Delete permanently'), target, async () => {
        await player.closeForDelete(path);
        try {
          const response = await mutate(`${fileURL(path)}?removeTorrents=1`, undefined, 'DELETE', () => {
            libraryOpenToken++; libraryRestoring = false;
            library.cancel();
            removeLibraryEntry(path);
            pruneLibraryPath(path);
          });
          if (response.status === 202) notice(t('Removed from the library. The server will retry reclaiming its disk space.'));
        }
        catch (error) {
          if (error.status === 409) throw new Error(t`${error.message}. Wait for pending torrent metadata or close other players before retrying.`);
          throw error;
        }
      });
    } else if (action === 'search-add' || action === 'catalog-add') {
      if (target.dataset.id && target.dataset.kind) {
        await mutate('/api/acquisitions', JSON.stringify({
          source, catalogId: target.dataset.id, kind: target.dataset.kind, review: false,
        }));
      } else await addSource(source, false);
      if (action === 'search-add') searchView.markAdded(source, state.Torrents);
      else movieView.markAdded(source, target.dataset.id, target.dataset.kind);
      notice(t('Torrent added to transfers.'));
    } else if (action === 'search-review' || action === 'catalog-review') {
      if (target.dataset.id && target.dataset.kind) {
        await mutate('/api/acquisitions', JSON.stringify({
          source, catalogId: target.dataset.id, kind: target.dataset.kind, review: true,
        }));
      } else await addSource(source, true);
      if (action === 'search-review') searchView.markAdded(source, state.Torrents);
      else movieView.markAdded(source, target.dataset.id, target.dataset.kind);
      navigate('overview');
      notice(t('Torrent added. Choose files when the file list is ready.'));
    }
  } catch (error) {
    if (action === 'catalog-add' || action === 'catalog-review') movieView.showError(error, target.dataset.id, target.dataset.kind);
    else report(error);
  }
  finally {
    pending.delete(key); target.disabled = false;
    if (action === 'catalog-add' || action === 'catalog-review') movieView.setPending(source, false);
    renderTorrents();
    if (activeView === 'library') renderLibrary();
    if (activeView === 'library' && ['library-more', 'folder-retry'].includes(action) && libraryPage(path).error && libraryPage(path).retryMore &&
      (document.activeElement === target || document.activeElement === document.body)) {
      const retry = [...$('library').querySelectorAll('[data-action="folder-retry"]')].find(control => control.dataset.path === path);
      if (retry) focusLibraryControl(retry);
    }
    if (action === 'search-add' || action === 'search-review') {
      searchView.renderResults();
    }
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
function searchLibrary() {
  clearTimeout(fileSearchTimer);
  library.invalidate();
  selectedFiles.clear();
  if (paginatedLibrary()) resumeLibrary();
  renderLibrary();
}
$('library-filter').addEventListener('input', () => {
  library.cancel();
  clearTimeout(fileSearchTimer);
  fileSearchTimer = setTimeout(searchLibrary, 250);
});
$('library-filter-clear').addEventListener('click', () => {
  $('library-filter').value = ''; searchLibrary(); $('library-filter').focus();
});
$('library-up').addEventListener('click', () => toggleLibraryFolder(folder.slice(0, -1).join('/')));
$('library-select').addEventListener('click', () => {
  selectingFiles = !selectingFiles;
  selectedFiles.clear();
  renderLibrary();
});
$('library-select-all').addEventListener('click', () => {
  for (const entry of $('library').querySelectorAll('.library-entry')) selectedFiles.add(entry.dataset.key);
  renderLibrary();
});
$('library-delete-selected').addEventListener('click', async event => {
  const paths = [...selectedFiles].filter(path => ![...selectedFiles].some(parent => parent !== path && path.startsWith(parent + '/')));
  if (!paths.length) return;
  await confirmAction(t('Delete selected items?'), t`Permanently delete ${paths.length} items and any folder contents? Associated torrents will be removed. This cannot be undone.`, t('Delete permanently'), event.currentTarget, async () => {
    for (const path of paths) {
      if (!selectedFiles.has(path)) continue;
      await player.closeForDelete(path);
      await request(`${fileURL(path)}?removeTorrents=1`, { method: 'DELETE', signal: AbortSignal.timeout(60000) });
      selectedFiles.delete(path);
      removeLibraryEntry(path);
      library.forget(path);
      renderLibrary();
    }
    await poll(true);
    await reloadLibrary();
  });
});
$('library-sort').addEventListener('change', searchLibrary);
$('library-refresh').addEventListener('click', reloadLibrary);
$('add-form').addEventListener('submit', async event => {
  event.preventDefault(); const submit = event.submitter; submit.disabled = true;
  const source = $('torrent-source').value;
  try {
    const review = $('add-review').checked;
    await addSource(source, review);
    if ($('torrent-source').value === source) $('torrent-source').value = '';
    $('add-dialog').querySelector('.dialog-error')?.remove();
    notice(review ? t('Torrent added. Choose files when the file list is ready.') : t('Torrent added to transfers.'));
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
  $('settings-dialog').querySelector('.dialog-error')?.remove();
  configDraft = undefined;
  navigate(settingsReturn?.view || 'movies');
  window.scrollTo({ top: settingsReturn?.scroll || 0, behavior: 'instant' });
  $('settings-button').focus({ preventScroll: true });
  settingsReturn = undefined;
}
function initializeSettings() {
  configDraft = structuredClone({ DownloadRateLimit: 0, UploadRateLimit: 0, MaxActiveDownloads: 0, CompletedRetentionHours: 0, ...state.Config });
  for (const field of $('settings-form').elements) if (field.name in configDraft) {
    showSetting(field, configDraft[field.name]);
  }
  $('settings-dialog').querySelector('.dialog-error')?.remove();
}
$('settings-button').addEventListener('click', () => {
  navigate('settings');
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
    notice(sameDraft && settingsRevision !== revision && !$('settings-dialog').hidden ?
      t('Server settings saved. Your newer edits are still unsaved.') : t('Server settings saved.'));
  }
  catch (error) { report(error, configDraft === draft ? $('settings-dialog') : undefined); }
  finally { submit.disabled = false; }
});
$('settings-form').addEventListener('input', () => { settingsRevision++; });
document.addEventListener('before-language-change', event => {
  if (!configDraft || $('settings-dialog').hidden) return;
  const dirty = [...$('settings-form').elements].some(field => {
    if (!(field.name in configDraft)) return false;
    const value = field.type === 'checkbox' ? field.checked : field.type === 'number' ?
      Number(field.value) * (field.name.endsWith('RateLimit') ? 1024 : 1) : field.value;
    return value !== configDraft[field.name];
  });
  if (dirty) {
    event.preventDefault();
    notice(t('Save or discard your settings before changing language.'));
  }
});
$('settings-form').addEventListener('invalid', event => {
  const details = event.target.closest('details');
  if (details) details.open = true;
}, true);
enhanceUIControls();
restoreNavigation();
poll();
