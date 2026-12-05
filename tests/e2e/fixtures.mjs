import { expect } from '@playwright/test';

export const initialState = () => ({
  Config: { AutoStart: true, DisableEncryption: false, DownloadDirectory: './downloads', EnableUpload: true, EnableSeeding: false, IncomingPort: 50007, MaxActiveDownloads: 0, CompletedRetentionHours: 0 },
  Torrents: {
    abc: { InfoHash: 'abc', Name: 'Open movie <img src=x onerror=alert(1)>', Loaded: true, Downloaded: 500, Size: 1000, Started: true, Percent: 50, DownloadRate: 1024, Files: [{ Path: 'films/unfinished.mkv', Size: 1000, Started: true, Percent: 50 }] },
  },
  Downloads: { Name: 'downloads', Directory: true, Children: [
    { Name: 'films', Directory: true, Children: [{ Name: 'unfinished.mkv', Size: 500 }, { Name: 'movie #1.mp4', Size: 2000 }] },
    { Name: 'song.mp3', Size: 2000 }, { Name: 'notes.txt', Size: 100 },
  ] },
  Stats: { Title: 'Test cloud', Version: '1.0', Runtime: 'go1.26', System: { set: true, cpu: 4.5, diskUsed: 1024, diskTotal: 4096, memoryUsed: 1024, memoryTotal: 4096, goMemory: 200, goRoutines: 12 } },
  Storage: { ConfigDirectory: '/server/config' },
  Media: { Available: false },
});

export const initialSearchOptions = () => ({
  providers: [
    { id: 'archive', name: 'Internet Archive', categories: [2000, 3000, 8000] },
    { id: 'nyaa', name: 'Nyaa', categories: [5070] },
    { id: 'yts', name: 'YTS', categories: [2000] },
  ],
  categories: [{ id: 2000, name: 'Movies' }, { id: 3000, name: 'Audio' }, { id: 5070, name: 'Anime' }, { id: 8000, name: 'Other' }],
});

function isTorrentFinished(torrent) {
  if (!torrent) return false;
  if (torrent.ArchiveState === 'pending' || torrent.ArchiveState === 'error') return false;
  if (typeof torrent.Ready === 'boolean' || typeof torrent.SelectedReady === 'boolean') {
    return torrent.Ready === true || torrent.SelectedReady === true;
  }
  if (torrent.Status === 'checking') return false;
  if (['complete', 'seeding', 'selected-complete'].includes(torrent.Status || '')) return true;
  const size = Number(torrent.SelectedSize) > 0 ? torrent.SelectedSize : torrent.Size;
  const downloaded = Number(torrent.SelectedSize) > 0 ? torrent.SelectedDownloaded : torrent.Downloaded;
  return !!torrent.Loaded && Number(size) > 0 && Number(downloaded) >= Number(size);
}

function serveLibraryFromDownloads(state, url) {
  const relPath = (url.searchParams.get('path') || '').replace(/^\/+|\/+$/g, '');
  let node = state.Downloads || { Name: 'downloads', Directory: true, Children: [] };
  for (const segment of relPath.split('/').filter(Boolean)) {
    node = (node.Children || []).find(child => child.Directory && child.Name === segment);
    if (!node) return { status: 404, body: 'Not found' };
  }
  const activeFileReady = new Map();
  const activeRoots = new Set();
  for (const torrent of Object.values(state.Torrents || {})) {
    if (torrent.Review) continue;
    const finished = isTorrentFinished(torrent);
    const rootName = torrent.RootPath || (torrent.Files?.[0]?.Path ? torrent.Files[0].Path.split('/')[0] : '');
    if (!finished && rootName) activeRoots.add(rootName);
    for (const file of torrent.Files || []) {
      if (!file.Path) continue;
      activeFileReady.set(file.Path, activeFileReady.get(file.Path) !== false && file.Ready === true);
    }
  }
  const rawChildren = (node.Children || []).map(child => {
    const itemPath = child.Path ?? (relPath ? `${relPath}/${child.Name}` : child.Name);
    const { Children: _children, ...rest } = child;
    const ready = child.Directory ? child.Ready !== false : (activeFileReady.get(itemPath) ?? (child.Ready !== false && !child.Incomplete));
    return { ...rest, Path: itemPath, Ready: ready };
  });
  let summary;
  if (!relPath) {
    let completed = 0, incomplete = 0;
    for (const item of rawChildren) {
      if (activeRoots.has(item.Name)) continue;
      if (item.Incomplete) incomplete++;
      else if (item.Ready !== false) completed++;
    }
    summary = { completed, incomplete };
  }
  const status = url.searchParams.get('status') || '';
  const q = (url.searchParams.get('q') || '').trim().toLowerCase();
  const sort = url.searchParams.get('sort') || 'name';
  let filtered = rawChildren;
  if (!relPath && status === 'completed') {
    filtered = filtered.filter(item => !item.Incomplete && item.Ready !== false && !activeRoots.has(item.Name));
  } else if (!relPath && status === 'incomplete') {
    filtered = filtered.filter(item => !!item.Incomplete && !activeRoots.has(item.Name));
  }
  if (q) filtered = filtered.filter(item => item.Name.toLowerCase().includes(q));
  const sorted = [...filtered].sort((a, b) => Number(!!b.Directory) - Number(!!a.Directory) ||
    (sort === 'size' ? (Number(b.Size) || 0) - (Number(a.Size) || 0) :
      sort === 'newest' ? (Date.parse(b.Modified || '') || 0) - (Date.parse(a.Modified || '') || 0) :
        a.Name.localeCompare(b.Name, undefined, { numeric: true, sensitivity: 'base' })) ||
    a.Name.localeCompare(b.Name, undefined, { numeric: true }));
  const cursor = Math.max(0, Number(url.searchParams.get('cursor') || 0) || 0);
  const limit = Math.max(1, Number(url.searchParams.get('limit') || 100) || 100);
  const items = sorted.slice(cursor, cursor + limit);
  const nextCursor = cursor + items.length < sorted.length ? String(cursor + items.length) : '';
  return { json: { path: relPath, items, total: sorted.length, nextCursor, ...(summary ? { summary } : {}) } };
}

export async function fixture(page, options = {}) {
  const state = initialState(), calls = [], diagnostics = [], errors = [];
  if (options.language) await page.addInitScript(language => {
    if (!localStorage.getItem('cloud-torrent.language')) localStorage.setItem('cloud-torrent.language', language);
  }, options.language);
  Object.assign(state, options.state);
  if (options.media) state.Media.Available = true;
  let polls = 0;
  page.on('pageerror', error => errors.push(error.message));
  await page.route('**/api/**', async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.pathname === '/api/media/diagnostic') {
      try { diagnostics.push(JSON.parse(req.postData() || '{}')); } catch { diagnostics.push({}); }
      return route.fulfill({ status: 204, body: '' });
    }
    calls.push({ path: url.pathname, query: url.search, method: req.method(), body: req.postData() });
    if (url.pathname === '/api/state') {
      polls++;
      const { Downloads: _downloads, Capabilities: _caps, Torrents: rawTorrents, ...lean } = state;
      const Torrents = {};
      for (const [hash, torrent] of Object.entries(rawTorrents || {})) {
        const { Files, ...rest } = torrent;
        const rootPath = rest.RootPath || (Array.isArray(Files) && Files[0]?.Path ? Files[0].Path.split('/')[0] : '');
        const fileCount = rest.FileCount ?? (Array.isArray(Files) ? Files.length : undefined);
        Torrents[hash] = {
          ...rest,
          ...(rootPath ? { RootPath: rootPath } : {}),
          ...(fileCount !== undefined ? { FileCount: fileCount } : {}),
        };
      }
      return route.fulfill({ json: { ...lean, Torrents } });
    }
    if (url.pathname === '/api/acquisitions' && req.method() === 'GET') {
      return options.acquisitions ? options.acquisitions(route, url) : route.fulfill({ json: { titles: [] } });
    }
    if (url.pathname === '/api/torrent/files') {
      if (options.transferFilesRequest) return options.transferFilesRequest(route, url);
      const hash = url.searchParams.get('hash');
      return route.fulfill({ json: options.transferFiles?.[hash] || state.Torrents?.[hash]?.Files || [] });
    }
    if (url.pathname === '/api/library') {
      return options.library ? options.library(route, url) : route.fulfill(serveLibraryFromDownloads(state, url));
    }
    if (url.pathname === '/api/media/info') return options.mediaInfo ? options.mediaInfo(route, url) : route.fulfill({ json: { duration: 30, streams: [{ index: 0, type: 'video', codec: 'h264' }, { index: 1, type: 'audio', codec: 'aac', language: 'English' }, { index: 2, type: 'audio', codec: 'ac3', language: 'French' }, { index: 3, type: 'subtitle', codec: 'subrip', language: 'English', browserCaptions: true }] } });
    if (url.pathname === '/api/media/subtitles') return options.subtitles ? options.subtitles(route, url) :
      route.fulfill({ contentType: 'text/vtt', body: 'WEBVTT\n\n00:00:00.000 --> 00:01:00.000\nEmbedded subtitle fixture\n' });
    if (url.pathname === '/api/media/sidecar') return options.sidecar ? options.sidecar(route, url) :
      route.fulfill({ contentType: 'text/vtt', body: 'WEBVTT\n\n00:00:00.000 --> 00:01:00.000\nSidecar subtitle fixture\n' });
    if (url.pathname === '/api/subtitles/search') return options.subtitleSearch ? options.subtitleSearch(route, url) :
      route.fulfill({ json: { results: [], query: url.searchParams.get('query') || '' } });
    if (url.pathname === '/api/subtitles/download') return options.subtitleDownload ? options.subtitleDownload(route, url) :
      route.fulfill({ contentType: 'text/vtt', body: 'WEBVTT\n\n00:00:00.000 --> 00:01:00.000\nOnline subtitle fixture\n' });
    if (url.pathname === '/api/watchlist') {
      if (options.watchlist) return options.watchlist(route, url, req);
      if (req.method() === 'GET') return route.fulfill({ json: { items: [] } });
      if (req.method() === 'DELETE') return route.fulfill({ status: 204, body: '' });
      const body = JSON.parse(req.postData() || '{}');
      return route.fulfill({ json: { id: `${body.kind}:${body.catalogId}`, ...body, status: 'watching' } });
    }
    if (url.pathname === '/api/watch-history') {
      if (options.watchHistory) return options.watchHistory(route, url, req);
      if (req.method() === 'GET') return route.fulfill({ json: { items: [] } });
      if (req.method() === 'DELETE') return route.fulfill({ status: 204, body: '' });
      const body = JSON.parse(req.postData() || '{}');
      return route.fulfill({ json: { key: body.itemId || body.path || 'item', ...body, updatedAt: new Date().toISOString() } });
    }
    if (url.pathname === '/api/integrations') {
      if (options.integrations) return options.integrations(route, url, req);
      return route.fulfill({
        json: {
          tmdb: { configured: false, source: 'none' },
          omdb: { configured: false, source: 'none' },
          openSubtitles: { configured: false, source: 'none' },
          openSubtitlesUserAgent: 'CloudTorrent v2.0',
          preferDirectStream: true,
          preferHardwareAccel: true,
          autoImportCatalog: true,
          autoFetchChineseSubs: true,
          hardwareEncoder: 'h264_nvenc',
          builtinIndexers: [
            { id: 'yts', name: 'YTS', enabled: true, weightBoost: 1.5, effectiveScore: 94, status: 'healthy', mirrorHost: '' },
            { id: 'therarbg', name: 'TheRARBG', enabled: true, weightBoost: 1.3, effectiveScore: 88, status: 'healthy', mirrorHost: '' },
          ],
          customIndexers: [],
        },
      });
    }
    if (url.pathname === '/api/integrations/test') {
      if (options.integrationsTest) return options.integrationsTest(route, url, req);
      return route.fulfill({ json: { ok: true, detail: 'Verified · 12 magnet links discovered.' } });
    }
    if (url.pathname.startsWith('/api/stream/')) {
      return route.fulfill({ status: 200, body: '', contentType: 'video/mp4' });
    }
    if (url.pathname === '/api/media/prepare') return route.fulfill({ json: { id: 'job1', status: 'starting', url: '/media/job1/index.m3u8' } });
    if (url.pathname === '/api/media/jobs/job1') return route.fulfill(req.method() === 'DELETE' ? { body: 'OK' } : { json: { id: 'job1', status: 'ready', url: '/media/job1/index.m3u8' } });
    if (url.pathname === '/api/search/options') {
      if (typeof options.searchOptions === 'function') return options.searchOptions(route);
      return route.fulfill({ json: options.searchOptions || initialSearchOptions() });
    }
    if (url.pathname === '/api/search/probe' && req.method() === 'POST') {
      if (typeof options.searchProbe === 'function') return options.searchProbe(route);
      return route.fulfill({ json: options.searchProbe || options.searchOptions || initialSearchOptions() });
    }
    if (url.pathname === '/api/search') {
      if (typeof options.search === 'function') return options.search(route, url);
      return route.fulfill({ json: options.search || { results: [{ name: 'Archive movie', torrent: 'https://archive.org/movie.torrent', url: 'https://archive.org/details/movie', provider: 'Internet Archive', size: 1024 }], more: false } });
    }
    if (url.pathname === '/api/movies') {
      if (typeof options.movies === 'function') return options.movies(route, url);
      return route.fulfill({ json: options.movies || { movies: [], updatedAt: new Date().toISOString() } });
    }
    if (url.pathname === '/api/movies/poster') {
      if (options.posters) return options.posters(route, url);
      return route.fulfill({ contentType: 'image/svg+xml',
        body: '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="450"><rect width="300" height="450" fill="#30405a"/></svg>' });
    }
    if (url.pathname === '/api/series') {
      if (typeof options.series === 'function') return options.series(route, url);
      return route.fulfill({ json: options.series || { series: [], updatedAt: new Date().toISOString() } });
    }
    if (url.pathname === '/api/catalog/downloads') {
      if (typeof options.catalogDownloads === 'function') return options.catalogDownloads(route, url);
      return route.fulfill({ json: options.catalogDownloads || { downloads: [], searchQuery: '' } });
    }
    if (url.pathname === '/api/catalog/refresh') {
      if (options.catalogRefresh) return options.catalogRefresh(route, url);
      return route.fulfill({ json: { available: true, running: false, queued: false, outcome: '' } });
    }
    if (url.pathname === '/api/catalog/metadata') {
      if (typeof options.catalogMetadata === 'function') return options.catalogMetadata(route, url);
      return route.fulfill({ json: options.catalogMetadata || { available: false, metadata: {} } });
    }
    if (url.pathname.startsWith('/api/media-library') && options.mediaLibrary) {
      return options.mediaLibrary(route, url);
    }
    if (options.mutation && req.method() === 'POST') return options.mutation(route, url, state);
    return route.fulfill({ body: 'OK' });
  });
  await page.route('**/download/**', route => route.fulfill({ status: 200, body: '', contentType: 'video/mp4' }));
  await page.goto(options.url || '/?view=library');
  await expect(page.locator('#connection')).toHaveText(options.language === 'zh-CN' ? '已连接' : 'Connected');
  return { state, calls, diagnostics, errors, polls: () => polls };
}
