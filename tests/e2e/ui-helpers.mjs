import { fixture, initialState, initialSearchOptions } from './fixtures.mjs';
import { expect } from '@playwright/test';

export { fixture, initialState, initialSearchOptions };

export const mediaTech = page => page.locator('#video .vjs-tech');

export async function requestMediaDeletion(page, scope = 'file') {
  await page.locator('#media-actions-toggle').click();
  await page.locator(`[data-media-action="${scope === 'group' ? 'request-delete-group' : 'request-delete'}"]`).click();
}

export function nativeSearchOptions() {
  const options = initialSearchOptions();
  options.categories.push(
    { id: 6000, name: 'Adult' },
    { id: 9000, name: 'Video' },
    { id: 100400, name: 'Live Action', provider: 'nyaa', parent: 9000 },
    { id: 100401, name: 'English', provider: 'nyaa', parent: 100400 },
    { id: 100402, name: 'Raw', provider: 'nyaa', parent: 100400 },
    { id: 200500, name: 'Adult', provider: 'apibay', parent: 6000 },
    { id: 200501, name: 'Movies', provider: 'apibay', parent: 200500 },
  );
  options.providers[1].categories.push(9000, 100400, 100401, 100402);
  options.providers.push({ id: 'apibay', name: 'APIBay', categories: [6000, 200500, 200501] });
  return options;
}

export function observedSearchOptions(ids = []) {
  const options = nativeSearchOptions();
  options.providers.push({ id: 'bitsearch', name: 'BitSearch', categories: ids, categoryFiltering: 'metadata' });
  options.categories.push(...ids.map(id => ({ id, name: `Category ${id - 18000000}`, provider: 'bitsearch' })));
  return options;
}

const wavFixtureCache = new Map();

export function wavFixture(seconds = 8) {
  const cached = wavFixtureCache.get(seconds);
  if (cached) return cached;
  const sampleRate = 8000, sampleCount = sampleRate * seconds;
  const wav = Buffer.alloc(44 + sampleCount * 2);
  wav.write('RIFF', 0); wav.writeUInt32LE(wav.length - 8, 4); wav.write('WAVEfmt ', 8);
  wav.writeUInt32LE(16, 16); wav.writeUInt16LE(1, 20); wav.writeUInt16LE(1, 22);
  wav.writeUInt32LE(sampleRate, 24); wav.writeUInt32LE(sampleRate * 2, 28);
  wav.writeUInt16LE(2, 32); wav.writeUInt16LE(16, 34); wav.write('data', 36); wav.writeUInt32LE(sampleCount * 2, 40);
  for (let i = 0; i < sampleCount; i++) wav.writeInt16LE(Math.round(Math.sin(i * 440 * Math.PI * 2 / sampleRate) * 1000), 44 + i * 2);
  wavFixtureCache.set(seconds, wav);
  return wav;
}

export function fulfillRange(route, body, contentType) {
  const range = route.request().headers().range?.match(/^bytes=(\d+)-(\d*)$/);
  const start = range ? Number(range[1]) : 0, end = range?.[2] ? Number(range[2]) : body.length - 1;
  return route.fulfill({ status: range ? 206 : 200, contentType, body: body.subarray(start, end + 1), headers: { 'Accept-Ranges': 'bytes', ...(range ? { 'Content-Range': `bytes ${start}-${end}/${body.length}` } : {}) } });
}

export async function trackUIWork(page) {
  await page.addInitScript(() => {
    window.uiCommits = {};
    window.__REACT_DEVTOOLS_GLOBAL_HOOK__ = {
      supportsFiber: true,
      inject: () => 1,
      onCommitFiberRoot: (_id, root) => {
        const id = root.containerInfo?.id;
        if (id) window.uiCommits[id] = (window.uiCommits[id] || 0) + 1;
      },
      onCommitFiberUnmount: () => {},
    };
  });
}

export function longWorkspaceState() {
  const state = initialState();
  state.Torrents = Object.fromEntries(Array.from({ length: 20 }, (_, index) => [`transfer-${index}`, {
    ...state.Torrents.abc, InfoHash: `transfer-${index}`, Name: `Transfer ${index + 1}`,
  }]));
  state.Downloads.Children = Array.from({ length: 60 }, (_, index) => ({
    Name: `Document ${String(index + 1).padStart(2, '0')}.txt`, Size: 2000,
  }));
  return state;
}

export async function expectRenderedChineseFont(page, selectors) {
  await page.evaluate(() => document.fonts.ready);
  const client = await page.context().newCDPSession(page);
  try {
    await client.send('DOM.enable');
    await client.send('CSS.enable');
    const { root } = await client.send('DOM.getDocument', { depth: -1 });
    for (const selector of selectors) {
      const { nodeId } = await client.send('DOM.querySelector', { nodeId: root.nodeId, selector });
      const { fonts } = await client.send('CSS.getPlatformFontsForNode', { nodeId });
      expect(fonts.some(font => font.isCustomFont && /Noto Sans SC/.test(font.familyName) && font.glyphCount > 0), selector).toBe(true);
    }
  } finally {
    await client.detach();
  }
}

export const designSearchResults = (count, start = 0) => Array.from({ length: count }, (_, index) => ({
  name: `Result ${start + index + 1}`,
  magnet: `magnet:?xt=urn:btih:${String(start + index + 1).padStart(40, '0')}`,
  provider: 'Archive',
}));

export function reviewFixture(count) {
  const state = initialState();
  state.Capabilities = { TransferFiles: true };
  state.Torrents = { abc: {
    InfoHash: 'abc', Name: 'Review sample', Loaded: true, Started: false, Review: true,
    Status: 'review', Size: count * 1048576, Downloaded: 0, Percent: 0, FileCount: count,
  } };
  return { state, transferFiles: { abc: Array.from({ length: count }, (_, index) => ({
    Path: `sample/file-${String(index + 1).padStart(3, '0')}.bin`,
    Size: 1048576, Percent: 0, Selected: true, Ready: false,
  })) } };
}

export const mediaConfig = () => ({
  ...initialState().Config,
  MediaDirectories: [{ Name: 'Films', Path: '/media/films' }, { Name: 'Series', Path: '/media/series' }],
  DefaultMediaDirectory: '/media/films',
});

export function browseReleases(count = 120) {
  return Array.from({ length: count }, (_, index) => ({
    id: `tt${String(index + 1).padStart(7, '0')}`, kind: 'movie', name: `Film ${String(index).padStart(3, '0')}`,
    year: new Date().getUTCFullYear(), rating: index % 3 ? 3.2 : 0,
    runtime: index % 2 ? 160 : 80, genres: [index % 2 ? 'Comedy' : 'Drama'],
    sources: [index % 2 ? 'Knaben' : 'YTS'], director: [`Director ${index}`], stars: ['Example Actor'],
    summary: 'A full introduction with enough detail to read in the dialog.',
    searchQuery: `Film ${index} ${new Date().getUTCFullYear()}`,
    published: new Date(Date.now() - index * 86400000).toISOString(),
    poster: `/api/movies/poster?id=tt${String(index + 1).padStart(7, '0')}&kind=movie`,
  }));
}

export async function previewFixture(page, language = 'en', imageResponse) {
  const item = {
    id: 'preview-film', fileName: 'film.mp4', contentState: 'ready', previewState: 'running',
    decision: 'undecided', deleteState: 'active',
    catalog: { name: 'Preview Film', kind: 'movie', year: 2026, summary: 'A short film introduction.', stars: ['Film Star'], director: ['Film Director'] },
  };
  const state = { indices: [1, 4, 12], items: [item], warning: '', fail: false };
  const f = await fixture(page, {
    language, url: '/?view=media',
    mediaLibrary: (route, url) => {
      if (url.pathname === '/api/media-library') return route.fulfill(state.fail ?
        { status: 503, body: 'Library offline' } : { json: { items: state.items, warning: state.warning } });
      if (url.pathname.endsWith('/previews')) return route.fulfill({ json: {
        status: 'running', images: state.indices.map(index => ({ index, url: `/api/media-library/preview-film/previews/${index}` })),
      } });
      if (imageResponse && url.pathname.includes('/previews/')) return imageResponse(route, url);
      return route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="900"><rect width="1600" height="900" fill="#30405a"/><circle cx="800" cy="450" r="180" fill="#a0b8dc"/></svg>' });
    },
  });
  await page.locator('.media-list-card').first().click();
  await expect(page.locator('.preview-open')).toHaveCount(3);
  return { ...f, preview: state };
}

export async function stagedMediaFixture(page, { language = 'en', audio = false, group = 1, mutation } = {}) {
  const item = {
    id: 'staged-media', fileName: audio ? 'Album/disc/track.wav' : 'category/Film/movie.mkv',
    mediaType: audio ? 'audio' : 'video', origin: 'library',
    contentState: 'ready', previewState: audio ? 'not-applicable' : 'ready', previewCount: audio ? 0 : 12,
    storageState: 'staged', storageError: '', decision: 'undecided', deleteState: 'active',
    locationId: 'downloads', location: 'Downloads', importGroupCount: group,
  };
  const f = await fixture(page, { language, url: '/?view=library',
    state: { Capabilities: { Library: true }, Torrents: { completed: { InfoHash: 'completed', Ready: true, Status: 'complete' } } },
    library: route => route.fulfill({ json: { total: 1, items: [{
      Name: item.fileName, Path: item.fileName, Ready: true, Review: { ID: item.id, State: 'ready', Decision: item.decision },
    }] } }),
    mediaLibrary: async (route, url) => {
      if (url.pathname === '/api/media-library') return route.fulfill({ json: {
        locations: [{ id: 'downloads', name: 'Downloads' }, { id: 'library-root', name: 'My library' }],
        items: [item],
      } });
      if (url.pathname.endsWith('/decision')) {
        if (mutation) return mutation(route, item);
        item.decision = JSON.parse(route.request().postData()).decision;
        if (item.decision === 'kept' && item.storageState !== 'stored') item.storageState = 'importing';
        return route.fulfill({ body: 'OK' });
      }
      if (url.pathname.endsWith('/previews')) return route.fulfill({ json: { status: 'ready', images: [] } });
      if (url.pathname.endsWith('/import')) return route.fulfill({ json: { category: 'music', title: 'Track', artist: 'Artist', album: 'Album' } });
      return route.fulfill({ body: 'OK' });
    },
  });
  await page.locator('#library .library-file-target').click();
  await expect(page.locator('.media-detail-header h2')).toHaveText(item.fileName);
  return { ...f, item };
}

export async function longLibrary(page) {
  let items = Array.from({ length: 140 }, (_, index) => {
    const Name = `note ${String(index).padStart(3, '0')}.txt`;
    return { Name, Path: `Shelf/${Name}`, Ready: true, Size: 32 };
  });
  let failRefresh = false;
  const f = await fixture(page, {
    state: { Capabilities: { Library: true }, Downloads: null, Torrents: {} },
    library: (route, url) => {
      const path = url.searchParams.get('path'), cursor = Number(url.searchParams.get('cursor') || 0);
      if (!path) return route.fulfill({ json: { path, total: 1, items: [{ Name: 'Shelf', Path: 'Shelf', Directory: true, Ready: true }] } });
      if (failRefresh) return route.fulfill({ status: 503, body: 'Storage temporarily unavailable' });
      return route.fulfill({ json: { path, total: items.length, items: items.slice(cursor, cursor + 100), nextCursor: cursor + 100 < items.length ? String(cursor + 100) : '' } });
    },
  });
  await page.route('**/download/Shelf/**', route => {
    if (route.request().method() === 'DELETE') {
      const path = decodeURIComponent(new URL(route.request().url()).pathname.slice('/download/'.length));
      items = items.filter(item => item.Path !== path);
    }
    return route.fulfill({ status: 204 });
  });
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.getByRole('button', { name: 'Shelf', exact: true }).click();
  await page.getByRole('button', { name: 'Actions for Shelf', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Open folder', exact: true }).click();
  await page.getByRole('button', { name: 'Load more', exact: true }).click();
  await expect(page.locator('#library > .library-entry')).toHaveCount(140);
  return { ...f, failRefresh: value => { failRefresh = value; } };
}

export async function emptyFolderFixture(page, language = 'en', count = 1) {
  const parent = '电影 + folder', deletes = [];
  const folder = { Name: parent, Directory: true, Children: Array.from({ length: count }, (_, index) => ({ Name: `file${index}.txt`, Size: 100 })) };
  const downloads = { Directory: true, Children: [folder] };
  const f = await fixture(page, { language, url: '/?view=library', state: { Torrents: {}, Downloads: downloads } });
  let conflict = false;
  await page.route('**/download/**', async route => {
    const url = new URL(route.request().url()), path = decodeURIComponent(url.pathname.slice('/download/'.length));
    if (route.request().method() !== 'DELETE') return route.fulfill({ body: '' });
    deletes.push({ path, emptyOnly: url.searchParams.get('emptyOnly'), removeTorrents: url.searchParams.get('removeTorrents') });
    if (url.searchParams.get('emptyOnly') === '1') {
      if (conflict) return route.fulfill({ status: 409, body: 'folder is no longer empty; its contents were not deleted' });
      downloads.Children = [];
      return route.fulfill({ status: 204 });
    }
    folder.Children = folder.Children.filter(file => `${parent}/${file.Name}` !== path);
    return route.fulfill({ status: 204, headers: folder.Children.length ? {} : { 'X-Cloud-Torrent-Empty-Parent': encodeURIComponent(parent) } });
  });
  await page.locator('.library-folder-toggle').click();
  return { ...f, parent, deletes, conflict: () => { conflict = true; } };
}

export async function keyboardPlayer(page, options = {}) {
  const path = options.path || 'keyboard.mp4';
  const f = await fixture(page, {
    ...options,
    state: { Torrents: {}, Downloads: { Children: [{ Name: path, Size: 960044 }] } },
  });
  const wav = wavFixture(60);
  await page.route(`**/download/${path}`, route => fulfillRange(route, wav, 'audio/wav'));
  await page.locator('.main-nav [data-view="library"]').click();
  await page.locator(`[data-key="${path}"] .library-file-target`).click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.duration)).toBe(60);
  await page.evaluate(() => {
    const player = document.getElementById('video').vjs10;
    player.pause(); player.currentTime(20); player.volume(0.5); player.muted(false);
  });
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBe(20);
  await page.locator('#video').focus();
  return f;
}

