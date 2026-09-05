import { bytes, clamp, fileURL, fileReadiness, fileComplete, flattenFiles, isMedia, request, torrentStatus, etaLabel } from './utils.js';
import { Player } from './player.js';

const $ = id => document.getElementById(id);
let state = { Torrents: {}, Downloads: { Children: [] }, Config: {}, Stats: {}, Media: {} };
let folder = [], pollTask, pollTimer, configDraft, searchPage = 0, searchQuery = '', searchController;
let activeView = 'overview', libraryController, libraryTimer, stateLoaded = false, folderReady;
let readiness;
function fileReady(path, fallback = true) {
  readiness ??= fileReadiness(state.Torrents);
  return readiness.get(path) ?? fallback;
}
const library = { items: [], nextCursor: '', total: 0, loaded: false, loading: false, error: '' };
const transferFiles = new Map();
const pending = new Set();
const retryable = torrent => !!torrent?.Error || torrent?.Status === 'error';
const paginatedLibrary = () => state.Capabilities?.Library === true;
const lazyTransferFiles = () => state.Capabilities?.TransferFiles === true;
const torrentFiles = (hash, torrent) => lazyTransferFiles() ? transferFiles.get(hash)?.files || [] : torrent.Files || [];
const operationKey = ({ action, hash, path, source }) => hash ? `torrent:${hash}` : action?.startsWith('bulk-') ? 'bulk' : `${action}:${path || source || ''}`;
const busy = data => pending.has(operationKey(data)) || ((data.hash || data.action?.startsWith('bulk-')) && pending.has('bulk'));
const player = new Player(() => state);
const text = (id, value) => { if ($(id).textContent !== String(value)) $(id).textContent = value; };
function element(tag, attributes = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(attributes)) if (value !== false && value != null) node.setAttribute(key, value === true ? '' : value);
  if (attributes.class === 'row-meta') children = children.map(child => typeof child === 'string' ? element('span', {}, child) : child);
  node.append(...children.filter(child => child != null));
  return node;
}
const button = (label, action, data = {}, style = 'small') => element('button', { type: 'button', class: style, disabled: busy({ action, ...data }), 'data-action': action, ...Object.fromEntries(Object.entries(data).map(([key, value]) => [`data-${key}`, String(value)])) }, label);
const download = (path, label = 'Download') => element('a', { class: 'button small', href: `${fileURL(path)}?save=1` }, label);
function notice(message) { $('notice').hidden = false; $('notice').firstElementChild.textContent = message; }
document.addEventListener('player-notice', event => notice(event.detail));
function report(error, panel) {
  const message = error.message || String(error);
  notice(message);
  panel ??= document.activeElement?.closest('.inline-panel, .quick-add') ||
    [...document.querySelectorAll('.inline-panel:not([hidden])')].at(-1);
  if (panel) {
    let local = panel.querySelector('.dialog-error');
    if (!local) { local = element('p', { class: 'dialog-error', role: 'alert' }); panel.append(local); }
    local.textContent = message;
  }
}
// Patch keyed DOM in place: polling must not remove focused controls or collapse file lists.
function reconcile(parent, fresh) {
  let cursor = parent.firstChild;
  let keyed;
  for (const incoming of [...fresh.childNodes]) {
    let current = cursor;
    const key = incoming.nodeType === 1 && incoming.getAttribute('data-key');
    if (key) {
      keyed ??= new Map([...parent.children].filter(child => child.hasAttribute('data-key')).map(child => [child.getAttribute('data-key'), child]));
      current = keyed.get(key);
    }
    if (!current || current.nodeType !== incoming.nodeType || current.nodeName !== incoming.nodeName ||
      (!key && current.nodeType === 1 && current.hasAttribute('data-key'))) {
      parent.insertBefore(incoming, cursor); cursor = incoming.nextSibling; continue;
    }
    if (current !== cursor) parent.insertBefore(current, cursor);
    if (incoming.nodeType === 3) {
      if (current.nodeValue !== incoming.nodeValue) current.nodeValue = incoming.nodeValue;
    } else {
      for (const attr of [...current.attributes]) if (!incoming.hasAttribute(attr.name) && attr.name !== 'open') current.removeAttribute(attr.name);
      for (const attr of [...incoming.attributes]) if (current.getAttribute(attr.name) !== attr.value) current.setAttribute(attr.name, attr.value);
      reconcile(current, incoming);
    }
    cursor = current.nextSibling;
  }
  while (cursor) { const next = cursor.nextSibling; cursor.remove(); cursor = next; }
}
function renderTorrents() {
  if (activeView !== 'overview') return;
  const entries = Object.entries(state.Torrents || {});
  const expanded = new Set([...$('torrents').children].filter(row => row.querySelector('.torrent-files')?.open).map(row => row.getAttribute('data-key')));
  const bulkBusy = pending.has('bulk') || [...pending].some(key => key.startsWith('torrent:'));
  $('resume-all').disabled = bulkBusy || !entries.some(([, torrent]) => !torrent.Started || retryable(torrent));
  $('pause-all').disabled = bulkBusy || !entries.some(([, torrent]) => torrent.Started);
  text('torrent-count', entries.length);
  const query = $('torrent-filter').value.toLowerCase();
  const fragment = document.createDocumentFragment();
  let shown = 0;
  for (const [key, torrent] of entries) {
    if (!(torrent.Name || key).toLowerCase().includes(query)) continue;
    shown++;
    const hash = torrent.InfoHash || key;
    const fileState = transferFiles.get(hash);
    const filesForTorrent = torrentFiles(hash, torrent);
    const hasSelection = Number(torrent.SelectedSize) > 0 && Number(torrent.SelectedSize) < Number(torrent.Size);
    const progress = !torrent.Loaded || torrent.Status === 'metadata' || (torrent.Status === 'waiting' && !torrent.SelectedSize) ? 0 : hasSelection ? clamp(torrent.SelectedDownloaded / torrent.SelectedSize * 100) : clamp(torrent.Percent);
    const status = torrentStatus(torrent, state.Config);
    const metrics = element('div', { class: 'row-meta' }, element('span', { class: 'status-pill' }, status),
      !torrent.Loaded || torrent.Status === 'metadata' ? 'Size unknown' : `${bytes(hasSelection ? torrent.SelectedDownloaded : torrent.Downloaded)} / ${bytes(hasSelection ? torrent.SelectedSize : torrent.Size)}${hasSelection ? ' selected' : ''}`,
      !torrent.Loaded || torrent.Status === 'metadata' ? null : `${progress.toFixed(1)}%`,
      `↓ ${bytes(torrent.DownloadRate)}/s`);
    if (torrent.UploadRate != null) metrics.append(element('span', {}, `↑ ${bytes(torrent.UploadRate)}/s`));
    if (torrent.Uploaded != null) metrics.append(element('span', {}, `${bytes(torrent.Uploaded)} uploaded`));
    if (torrent.ActivePeers != null || torrent.TotalPeers != null) metrics.append(element('span', {}, `${torrent.ActivePeers ?? '—'} / ${torrent.TotalPeers ?? '—'} peers`));
    if (['downloading', 'waiting', 'metadata'].includes(torrent.Status) || (!torrent.Status && torrent.Started && progress < 100)) metrics.append(element('span', {}, etaLabel(torrent.ETASeconds)));
    const row = element('div', { class: 'row' },
      element('div', { class: 'row-icon', 'aria-hidden': 'true' }, progress >= 100 ? '✓' : '↓'),
      element('div', { class: 'row-main' },
        element('span', { class: 'row-title' }, torrent.Name || hash),
        metrics,
        element('progress', { max: 100, value: progress, 'aria-label': `${torrent.Name || 'Torrent'} progress` }),
        torrent.Error ? element('p', { class: 'torrent-error', role: 'alert', 'data-key': 'torrent-error' }, torrent.Error) : null),
      element('div', { class: 'row-actions' }, button(retryable(torrent) ? 'Retry' : torrent.Started ? 'Pause' : 'Resume', 'torrent-toggle', { hash }), button('Remove', 'torrent-delete', { hash }, 'small secondary')));
    const files = element('details', { class: 'torrent-files' }, element('summary', {}, `${torrent.FileCount ?? torrent.Files?.length ?? filesForTorrent.length} files`));
    if (expanded.has(hash) && fileState?.loading) files.append(element('p', { class: 'muted' }, 'Loading files…'));
    if (expanded.has(hash) && fileState?.error) files.append(element('p', { class: 'torrent-error', role: 'alert' }, fileState.error));
    for (const file of expanded.has(hash) ? filesForTorrent : []) {
      const controls = element('div', {}, element('span', { class: 'muted' }, `${clamp(file.Percent).toFixed(0)}% · ${bytes(file.Size)}`),
        button(file.Started ? 'Stop' : 'Start', 'file-toggle', { hash, path: file.Path }));
      if (isMedia(file.Path)) controls.append(button(fileComplete(file) ? 'Play' : 'Not ready', 'play', { path: file.Path, ready: fileComplete(file) }));
      files.append(element('div', { class: 'torrent-file', 'data-key': file.Path }, element('span', {}, file.Path), controls));
    }
    fragment.append(element('article', { 'data-key': hash }, row, files));
  }
  reconcile($('torrents'), fragment);
  $('torrent-empty').hidden = shown > 0;
}
async function loadTorrentFiles(hash, refresh = false) {
  if (!lazyTransferFiles() || !state.Torrents?.[hash]) return;
  const current = transferFiles.get(hash);
  if (current?.loading || current?.loaded && !refresh) return current?.promise;
  const entry = { files: current?.files || [], loaded: current?.loaded || false, loading: true, error: '', promise: null };
  transferFiles.set(hash, entry);
  renderTorrents();
  entry.promise = (async () => {
    try {
      const files = await (await request(`/api/torrent/files?hash=${encodeURIComponent(hash)}`, {
        signal: AbortSignal.timeout(12000), cache: 'no-store',
      })).json();
      if (!Array.isArray(files)) throw new Error('Invalid torrent file response.');
      entry.files = files;
      entry.loaded = true;
    } catch (error) {
      entry.error = error.message;
    } finally {
      entry.loading = false;
      entry.promise = null;
      renderTorrents();
    }
  })();
  return entry.promise;
}
function currentFolder() {
  let node = state.Downloads;
  for (const segment of folder) {
    node = node?.Children?.find(child => child.Directory && child.Name === segment);
    if (!node) { folder = []; return state.Downloads; }
  }
  return node;
}
function renderLibrary() {
  const paginated = paginatedLibrary(), node = paginated ? null : currentFolder();
  $('library-truncated').hidden = paginated || !state.Downloads?.Truncated;
  $('library-controls').hidden = !paginated;
  $('library-refresh').disabled = library.loading;
  $('library-more').hidden = !paginated || !library.nextCursor;
  $('library-more').disabled = library.loading;
  $('library').setAttribute('aria-busy', String(paginated && library.loading));
  text('library-status', library.loading ? 'Loading files…' : library.error ? `Could not load folder: ${library.error}` : `${library.items.length} of ${library.total} items`);
  const crumb = document.createDocumentFragment();
  crumb.append(button('Library', 'folder', { path: '' }, 'text-button'));
  folder.forEach((name, index) => crumb.append(element('span', { 'aria-hidden': 'true' }, '/'), button(name, 'folder', { path: folder.slice(0, index + 1).join('/') }, 'text-button')));
  reconcile($('breadcrumbs'), crumb);
  $('folder-download').hidden = folder.length === 0;
  const query = $('library-filter').value.toLowerCase(), sort = $('library-sort').value;
  const children = paginated ? library.items : [...(node?.Children || [])].filter(file => file.Name.toLowerCase().includes(query)).sort((a, b) =>
    Number(b.Directory) - Number(a.Directory) ||
    (sort === 'size' ? Number(b.Size) - Number(a.Size) : sort === 'newest' ? (Date.parse(b.Modified) || 0) - (Date.parse(a.Modified) || 0) : a.Name.localeCompare(b.Name)));
  const incompleteFolder = paginated && (folderReady === false || children.some(file => !fileReady(file.Path, file.Ready !== false)));
  if (incompleteFolder) $('folder-download').removeAttribute('href');
  else $('folder-download').href = `${fileURL(folder.join('/'))}?save=1`;
  $('folder-download').setAttribute('aria-disabled', String(incompleteFolder));
  text('folder-download', incompleteFolder ? 'Folder ZIP not ready' : 'Download folder ZIP');
  $('folder-download').title = incompleteFolder ? 'Wait for every file to finish, then refresh this folder.' : '';
  const fragment = document.createDocumentFragment();
  for (const file of children) {
    const path = file.Path ?? [...folder, file.Name].join('/'), ready = fileReady(path, file.Ready !== false);
    const actions = element('div', { class: 'row-actions' });
    if (!file.Directory && isMedia(path)) actions.append(button(ready ? '▶ Play' : 'Not ready', 'play', { path, ready }));
    actions.append(file.Directory && !ready ? element('span', { class: 'not-ready small', title: 'Wait for all files to finish before downloading a ZIP.' }, 'ZIP not ready') : download(path, file.Directory ? 'ZIP' : 'Download'), button('Delete', 'download-delete', { path, directory: !!file.Directory }, 'small secondary'));
    const date = Date.parse(file.Modified);
    fragment.append(element('div', { class: 'row', 'data-key': path },
      element('div', { class: 'row-icon', 'aria-hidden': 'true' }, file.Directory ? '▤' : isMedia(path) ? '▷' : '≡'),
      element('div', { class: 'row-main' },
        file.Directory ? button(file.Name, 'folder', { path }, 'row-title text-button') : element('span', { class: 'row-title' }, file.Name),
        element('div', { class: 'row-meta' }, file.Directory ? paginated ? 'Folder' : `${file.Children?.length || 0} items` : bytes(file.Size), Number.isFinite(date) ? new Date(date).toLocaleDateString() : '', !ready ? element('span', { class: 'not-ready' }, 'Download in progress') : null)),
      actions));
  }
  reconcile($('library'), fragment);
  text('library-count', paginated ? `${children.length} / ${library.total}` : children.length);
  $('library-empty').hidden = children.length > 0 || (paginated && (library.loading || !!library.error));
}
function invalidateLibrary() {
  clearTimeout(libraryTimer);
  libraryController?.abort(); libraryController = null;
  Object.assign(library, { items: [], nextCursor: '', total: 0, loaded: false, loading: false, error: '' });
}
async function loadLibrary(more = false) {
  if (!paginatedLibrary() || activeView !== 'library') return;
  clearTimeout(libraryTimer);
  libraryController?.abort();
  const controller = new AbortController(); libraryController = controller;
  library.loading = true; library.error = '';
  const params = new URLSearchParams({ path: folder.join('/'), q: $('library-filter').value.trim(), sort: $('library-sort').value, limit: '100' });
  if (more && library.nextCursor) params.set('cursor', library.nextCursor);
  renderLibrary();
  try {
    const data = await (await request(`/api/library?${params}`, { signal: AbortSignal.any([controller.signal, AbortSignal.timeout(12000)]), cache: 'no-store' })).json();
    if (controller !== libraryController) return;
    if (!Array.isArray(data.items)) throw new Error('Invalid library response. Try refreshing.');
    library.items = more ? [...new Map([...library.items, ...data.items].map(file => [file.Path, file])).values()] : data.items;
    library.nextCursor = data.nextCursor || ''; library.total = data.total; library.loaded = true;
    if (!library.nextCursor && !params.get('q')) folderReady = library.items.every(file => fileReady(file.Path, file.Ready !== false));
  } catch (error) {
    if (controller !== libraryController) return;
    library.error = error.message;
  } finally {
    if (controller === libraryController) { library.loading = false; renderLibrary(); }
  }
}
function navigate(view, path = folder.join('/'), push = true) {
  activeView = ['overview', 'library', 'discover'].includes(view) ? view : 'overview';
  const changed = folder.join('/') !== path;
  if (changed) folderReady = library.items.find(file => file.Directory && file.Path === path)?.Ready;
  folder = path ? path.split('/').filter(Boolean) : [];
  if (changed) { $('library-filter').value = ''; invalidateLibrary(); }
  for (const nav of document.querySelectorAll('[data-view]')) {
    const selected = nav.dataset.view === activeView;
    nav.classList.toggle('active', selected);
    if (selected) nav.setAttribute('aria-current', 'page'); else nav.removeAttribute('aria-current');
    $(`${nav.dataset.view}-view`).hidden = !selected;
  }
  const copy = {
    overview: ['TRANSFERS', 'Download. Open. Play.', 'Everything important is one tap away.'],
    library: ['MY LIBRARY', 'Your files, ready to play.', 'Open, download, or organize without leaving the page.'],
    discover: ['DISCOVER', 'Find something worth keeping.', 'Search open collections and add a download in one tap.'],
  }[activeView];
  text('page-title', copy[1]); text('page-description', copy[2]);
  for (const id of ['hero', 'add-dialog', 'status-strip']) $(id).hidden = activeView !== 'overview';
  if (push) {
    const url = new URL(location.href);
    url.searchParams.set('view', activeView);
    if (folder.length) url.searchParams.set('path', folder.join('/')); else url.searchParams.delete('path');
    if (url.href !== location.href) history.pushState(null, '', url);
  }
  if (activeView === 'library') {
    if (paginatedLibrary()) { renderLibrary(); if (!library.loaded && !library.loading) loadLibrary(); }
    else if (stateLoaded) renderLibrary();
  } else {
    libraryController?.abort(); libraryController = null; library.loading = false;
    if (activeView === 'overview' && stateLoaded) renderTorrents();
  }
}
function restoreNavigation() {
  const params = new URLSearchParams(location.search);
  navigate(params.get('view') || 'overview', params.get('path') || '', false);
}
function render() {
  const torrents = Object.values(state.Torrents || {}), stats = state.Stats || {}, sys = stats.System || {};
  text('stat-speed', `${bytes(torrents.reduce((sum, torrent) => sum + (Number(torrent.DownloadRate) || 0), 0))}/s`);
  text('stat-active', torrents.filter(torrent => torrent.Status ? ['metadata', 'waiting', 'downloading'].includes(torrent.Status) : torrent.Started && Number(torrent.Percent) < 100).length);
  text('stat-total', `${torrents.length} total transfers`);
  text('stat-storage', sys.set ? bytes(sys.diskUsed) : '—');
  text('stat-disk', sys.set ? `${bytes(sys.diskTotal)} total capacity` : 'Statistics unavailable');
  text('stat-cpu', sys.set ? `${clamp(sys.cpu).toFixed(1)}% CPU` : '—');
  text('stat-memory', sys.set ? `${bytes(sys.memoryUsed)} / ${bytes(sys.memoryTotal)} memory` : 'Statistics unavailable');
  const diskFree = sys.diskFree ?? state.Health?.DiskFree ?? (sys.set ? Math.max(0, sys.diskTotal - sys.diskUsed) : null);
  text('storage-label', diskFree != null ? `${bytes(diskFree)} available` : 'Statistics unavailable');
  if (diskFree != null) text('stat-disk', `${bytes(diskFree)} available${sys.set ? ` · ${bytes(sys.diskTotal)} total` : ''}`);
  const warnings = state.Health?.Warnings || [];
  text('health-warning', warnings.join(' · ') || (state.Health?.Status === 'degraded' ? 'Server health is degraded.' : ''));
  $('health-warning').hidden = !$('health-warning').textContent;
  const caps = [['Download', state.Config?.DownloadRateLimit], ['Upload', state.Config?.UploadRateLimit]].filter(([, value]) => Number(value) > 0);
  $('rate-cap').hidden = !caps.length;
  $('rate-cap').title = caps.map(([name, value]) => `${name}: ${value / 1024} KiB/s`).join(' · ');
  $('storage-progress').value = sys.diskTotal ? clamp(sys.diskUsed / sys.diskTotal * 100) : 0;
  text('version', `Cloud Torrent ${stats.Version || ''}`);
  const uptime = typeof stats.Uptime === 'string' ? Math.max(0, Math.floor((Date.now() - Date.parse(stats.Uptime)) / 3600000)) : null;
  text('system-details', `${stats.Runtime || ''}${sys.set ? ` · ${sys.goRoutines || 0} goroutines · ${bytes(sys.goMemory)} Go memory` : ''}${Number.isFinite(uptime) ? ` · Up ${uptime}h` : ''}`);
  document.title = stats.Title || 'Cloud Torrent';
  text('instance-title', stats.Title || 'Cloud Torrent');
  $('instance-title').title = stats.Title || 'Cloud Torrent';
  renderTorrents();
  if (activeView === 'library') {
    renderLibrary();
    if (paginatedLibrary() && !library.loaded && !library.loading && !library.error) loadLibrary();
  }
}
function poll(fresh = false) {
  if (document.hidden && fresh !== true) return Promise.resolve();
  // A mutation needs a snapshot requested after it finished, not an older in-flight poll.
  if (pollTask) return fresh === true ? pollTask.then(() => pollTask || poll(true)) : pollTask;
  clearTimeout(pollTimer);
  pollTask = (async () => {
    try {
      const result = await request('/api/state?files=0&torrentFiles=0', { signal: AbortSignal.timeout(12000), cache: 'no-store' });
      state = await result.json();
      for (const hash of transferFiles.keys()) if (!state.Torrents?.[hash]) transferFiles.delete(hash);
      readiness = undefined;
      stateLoaded = true;
      render();
      if (activeView === 'overview') {
        for (const details of document.querySelectorAll('#torrents article[data-key] .torrent-files[open]')) {
          loadTorrentFiles(details.closest('article').dataset.key, true);
        }
      }
      text('connection', 'Connected'); $('connection').classList.add('online'); $('retry').hidden = true;
    } catch (error) {
      text('connection', 'Offline · retrying'); $('connection').classList.remove('online'); $('retry').hidden = false;
      $('connection').title = error.message;
    } finally {
      pollTask = null;
      if (!document.hidden) pollTimer = setTimeout(poll, 2000);
    }
  })();
  return pollTask;
}
async function mutate(url, body, method = 'POST') {
  await request(url, { method, body, signal: AbortSignal.timeout(60000) });
  await poll(true);
  if (paginatedLibrary() && activeView === 'library') await loadLibrary();
}
let confirmResolve;
let confirmAnchor;
function liveControl(anchor) {
  if (!anchor) return null;
  if (anchor.isConnected) return anchor;
  return [...document.querySelectorAll(`[data-action="${anchor.dataset.action}"]`)].find(candidate =>
    ['hash', 'path', 'directory'].every(key => candidate.dataset[key] === anchor.dataset[key]));
}
function closeConfirmation(result) {
  $('confirm-dialog').hidden = true;
  const resolve = confirmResolve;
  const anchor = confirmAnchor;
  confirmResolve = null;
  confirmAnchor = null;
  resolve?.(result);
  if (resolve || anchor) setTimeout(() => {
    if (!result && anchor) liveControl(anchor)?.focus();
    else document.querySelector('[data-view][aria-current="page"]')?.focus();
  }, 0);
}
function confirmAction(title, message, label, anchor) {
  closeConfirmation(false);
  const panel = $('confirm-dialog');
  confirmAnchor = liveControl(anchor) || anchor;
  text('confirm-title', title); text('confirm-message', message); text('confirm-delete', label);
  anchor?.closest('.panel')?.before(panel);
  panel.hidden = false;
  panel.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  $('confirm-cancel').focus({ preventScroll: true });
  return new Promise(resolve => { confirmResolve = resolve; });
}
async function addSource(source) {
  source = source.trim();
  if (/^magnet:\?/i.test(source)) return mutate('/api/magnet', source);
  const url = new URL(source);
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) throw new Error('Use a magnet link or an HTTP(S) torrent URL without embedded credentials.');
  return mutate('/api/url', url.href);
}
async function upload(files) {
  const errors = [];
  for (const file of files) {
    if (!file.name.toLowerCase().endsWith('.torrent')) { errors.push(`${file.name}: choose a .torrent file.`); continue; }
    try { await mutate('/api/torrentfile', file); } catch (error) { errors.push(`${file.name}: ${error.message}`); }
  }
  $('torrent-upload').value = '';
  if (errors.length) report(new Error(errors.join(' ')), $('add-dialog'));
  else notice(`Added ${files.length} torrent file${files.length === 1 ? '' : 's'}.`);
}
document.addEventListener('click', async event => {
  const target = event.target.closest('[data-action]');
  if (!target || target.disabled || busy(target.dataset)) return;
  const { action, hash, path } = target.dataset;
  const key = operationKey(target.dataset);
  pending.add(key);
  target.disabled = true;
  if (hash || action.startsWith('bulk-')) renderTorrents();
  try {
    if (action === 'folder') { navigate('library', path); }
    else if (action === 'play') {
      if (target.dataset.ready === 'false' || !fileReady(path)) throw new Error('This file is not ready. Wait for its download to reach 100%.');
      const playlist = (paginatedLibrary() ? library.items.filter(file => !file.Directory).map(file => ({ ...file, path: file.Path })) : flattenFiles(state.Downloads)).filter(file => isMedia(file.path) && fileReady(file.path, file.Ready !== false)).map(file => file.path);
      if (!playlist.includes(path)) playlist.push(path);
      await player.open(path, playlist, false, target);
    } else if (action.startsWith('bulk-')) await mutate('/api/torrents', action === 'bulk-start' ? 'start' : 'stop');
    else if (action === 'torrent-toggle') await mutate('/api/torrent', `${state.Torrents[hash]?.Started && !retryable(state.Torrents[hash]) ? 'stop' : 'start'}:${hash}`);
    else if (action === 'file-toggle') {
      const file = torrentFiles(hash, state.Torrents[hash]).find(file => file.Path === path);
      await mutate('/api/file', `${file?.Started ? 'stop' : 'start'}:${hash}:${path}`);
      await loadTorrentFiles(hash, true);
    } else if (action === 'torrent-delete') {
      if (await confirmAction('Remove torrent?', 'This stops the torrent and removes it from transfers. Downloaded files stay in your library.', 'Remove torrent', target)) await mutate('/api/torrent', `delete:${hash}`);
    } else if (action === 'download-delete') {
      if (await confirmAction('Delete from your library?', `Permanently delete “${path}”${target.dataset.directory === 'true' ? ' and all its contents' : ''}? Remove any torrent referencing these files first.`, 'Delete permanently', target)) {
        try { await mutate(fileURL(path), undefined, 'DELETE'); }
        catch (error) { throw new Error(`${error.message} Remove the torrent from Transfers first if it still references this file.`); }
      }
    } else if (action === 'search-add') { await addSource(target.dataset.source); notice('Torrent added to transfers.'); }
  } catch (error) { report(error); }
  finally {
    pending.delete(key); target.disabled = false;
    renderTorrents();
    if (activeView === 'library') renderLibrary();
  }
});
for (const target of document.querySelectorAll('[data-view]')) target.addEventListener('click', () => navigate(target.dataset.view));
window.addEventListener('popstate', restoreNavigation);
for (const button of document.querySelectorAll('[data-close]')) button.addEventListener('click', () => {
  const panel = button.closest('.inline-panel');
  panel.querySelector('.dialog-error')?.remove();
  panel.hidden = true;
  if (panel.id === 'settings-dialog') {
    $('settings-button').setAttribute('aria-expanded', 'false');
    $('settings-button').focus();
  }
});
for (const id of ['add-button', 'empty-add']) $(id).addEventListener('click', () => {
  if (activeView !== 'overview') navigate('overview');
  $('add-dialog').scrollIntoView({ behavior: 'smooth', block: 'center' });
  $('torrent-source').focus({ preventScroll: true });
});
$('confirm-cancel').addEventListener('click', () => closeConfirmation(false));
$('confirm-delete').addEventListener('click', () => closeConfirmation(true));
$('notice').lastElementChild.addEventListener('click', () => { $('notice').hidden = true; });
$('retry').addEventListener('click', poll);
$('torrents').addEventListener('toggle', event => {
  if (!event.target.matches('.torrent-files')) return;
  const hash = event.target.closest('article')?.dataset.key;
  if (event.target.open && hash) loadTorrentFiles(hash);
  renderTorrents();
}, true);
document.addEventListener('visibilitychange', () => {
  clearTimeout(pollTimer);
  if (!document.hidden) poll(true);
});
$('torrent-filter').addEventListener('input', renderTorrents);
$('library-filter').addEventListener('input', () => {
  if (!paginatedLibrary()) return renderLibrary();
  invalidateLibrary(); library.loading = true; renderLibrary();
  libraryTimer = setTimeout(() => loadLibrary(), 300);
});
$('library-sort').addEventListener('change', () => {
  if (!paginatedLibrary()) return renderLibrary();
  invalidateLibrary(); loadLibrary();
});
$('library-more').addEventListener('click', () => loadLibrary(true));
$('library-refresh').addEventListener('click', () => loadLibrary());
$('add-form').addEventListener('submit', async event => {
  event.preventDefault(); const submit = event.submitter; submit.disabled = true;
  try { await addSource($('torrent-source').value); $('torrent-source').value = ''; $('add-dialog').querySelector('.dialog-error')?.remove(); notice('Torrent added to transfers.'); }
  catch (error) { report(error, $('add-dialog')); }
  finally { submit.disabled = false; }
});
$('torrent-upload').addEventListener('change', event => upload([...event.target.files]));
let dragDepth = 0;
document.addEventListener('dragenter', event => { if (event.dataTransfer.types.includes('Files')) { event.preventDefault(); dragDepth++; $('drop-overlay').hidden = false; } });
document.addEventListener('dragover', event => { if (event.dataTransfer.types.includes('Files')) event.preventDefault(); });
document.addEventListener('dragleave', () => { if (--dragDepth <= 0) { dragDepth = 0; $('drop-overlay').hidden = true; } });
document.addEventListener('drop', event => {
  event.preventDefault(); dragDepth = 0; $('drop-overlay').hidden = true;
  if (event.dataTransfer.files.length) upload([...event.dataTransfer.files]);
});
$('settings-button').addEventListener('click', () => {
  if (!$('settings-dialog').hidden) {
    $('settings-dialog').hidden = true;
    $('settings-button').setAttribute('aria-expanded', 'false');
    return;
  }
  configDraft = structuredClone({ DownloadRateLimit: 0, UploadRateLimit: 0, ...state.Config });
  for (const field of $('settings-form').elements) if (field.name in configDraft) {
    if (field.type === 'checkbox') field.checked = !!configDraft[field.name];
    else field.value = field.name.endsWith('RateLimit') ? configDraft[field.name] / 1024 : configDraft[field.name];
  }
  $('settings-dialog').querySelector('.dialog-error')?.remove();
  $('settings-dialog').hidden = false;
  $('settings-button').setAttribute('aria-expanded', 'true');
  $('settings-dialog').scrollIntoView({ behavior: 'smooth', block: 'nearest' });
});
$('settings-form').addEventListener('submit', async event => {
  event.preventDefault(); const submit = event.submitter; submit.disabled = true;
  const config = { ...state.Config };
  for (const field of event.target.elements) if (field.name) {
    const value = field.type === 'checkbox' ? field.checked : field.type === 'number' ? (field.name.endsWith('RateLimit') ? Math.round(Number(field.value) * 1024) : Number(field.value)) : field.value;
    if (value !== configDraft[field.name] || !(field.name in config)) config[field.name] = value;
  }
  try {
    await mutate('/api/configure', JSON.stringify(config));
    $('settings-dialog').hidden = true;
    $('settings-button').setAttribute('aria-expanded', 'false');
    $('settings-button').focus();
    notice('Server settings saved.');
  }
  catch (error) { report(error, $('settings-dialog')); }
  finally { submit.disabled = false; }
});
async function search(more = false) {
  searchController?.abort(); const controller = new AbortController(); searchController = controller;
  if (!more) { searchQuery = $('search-query').value.trim(); searchPage = 0; $('search-results').replaceChildren(); }
  if (!searchQuery) return;
  text('search-status', 'Searching Internet Archive…'); $('search-more').hidden = true;
  const page = searchPage + 1;
  try {
    const data = await (await request(`/api/search?q=${encodeURIComponent(searchQuery)}&page=${page}`, { signal: controller.signal })).json();
    if (controller !== searchController) return;
    searchPage = page;
    for (const result of data.results || []) {
      const source = result.magnet || result.torrent;
      const actions = element('div', { class: 'row-actions' });
      if (source && /^(magnet:\?|https?:\/\/)/i.test(source)) actions.append(button('Add torrent', 'search-add', { source }));
      if (result.url && /^https?:\/\//i.test(result.url)) actions.append(element('a', { class: 'button small secondary', href: result.url, target: '_blank', rel: 'noopener noreferrer' }, 'View source'));
      $('search-results').append(element('div', { class: 'row' }, element('div', { class: 'row-main' }, element('span', { class: 'row-title' }, result.name || 'Untitled'), element('div', { class: 'row-meta' }, 'Internet Archive', typeof result.size === 'number' ? bytes(result.size) : result.size || '')), actions));
    }
    text('search-status', `${$('search-results').children.length} results from Internet Archive.`);
    $('search-more').hidden = !data.more;
  } catch (error) { if (controller === searchController) { text('search-status', `Search unavailable: ${error.message}`); $('search-more').hidden = !more; } }
}
$('search-form').addEventListener('submit', event => { event.preventDefault(); search(); });
$('search-more').addEventListener('click', () => search(true));
restoreNavigation();
poll();
