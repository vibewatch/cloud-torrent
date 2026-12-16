import { test, expect } from '@playwright/test';
import { readFile } from 'node:fs/promises';
import {
  fixture,
  initialState,
  initialSearchOptions,
  mediaTech,
  requestMediaDeletion,
  nativeSearchOptions,
  observedSearchOptions,
  wavFixture,
  fulfillRange,
  trackUIWork,
  longWorkspaceState,
  expectRenderedChineseFont,
  designSearchResults,
  reviewFixture,
  mediaConfig,
  browseReleases,
  previewFixture,
  stagedMediaFixture,
  longLibrary,
  emptyFolderFixture,
  keyboardPlayer,
} from './ui-helpers.mjs';

test('built-in search shows provider metadata and adds magnets directly', async ({ page }) => {
  const f = await fixture(page, {
    search: {
      results: [{ name: 'Public release', magnet: 'magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567', provider: 'Nyaa', size: 2048, seeders: 12, leechers: 2, published: '2025-09-01T12:00:00Z' }],
      more: false,
      warnings: ['Internet Archive search is unavailable'],
    },
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('public release');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results')).toContainText('Nyaa');
  await expect(page.locator('#search-results')).toContainText('12 seeders');
  await expect(page.locator('#search-status')).toContainText('Internet Archive search is unavailable');
  await expect(page.locator('.search-notices')).not.toHaveAttribute('open');
  await page.locator('.search-notices summary').click();
  await expect(page.locator('.search-notices p')).toBeVisible();
  await page.getByRole('button', { name: 'Add torrent', exact: true }).click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/magnet' && call.body.startsWith('magnet:?xt=urn:btih:'))).toBeTruthy();
  await expect(page.getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
  await page.getByRole('button', { name: 'Open Downloads', exact: true }).click();
  await expect(page.locator('.main-nav').getByRole('button', { name: 'Downloads', exact: true })).toHaveAttribute('aria-current', 'page');
  expect(f.errors).toEqual([]);
});
test('movie catalog shows metadata and searches torrent providers on demand', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const f = await fixture(page, {
    movies: {
      movies: [{
        id: 'tt1234567', kind: 'movie', name: 'New Film', year: new Date().getUTCFullYear(), rating: 7.8,
        runtime: 108, genres: ['Drama', 'Mystery'], summary: 'A newly released mystery.',
        director: ['Example Director'], stars: ['First Star', 'Second Star'],
        published: new Date().toISOString(), released: new Date().toISOString(),
        sources: ['YTS', 'Knaben'], sourceUrl: 'https://yts.gg/movies/new-film',
        searchQuery: 'New Film 2026', variants: 3,
      }],
      updatedAt: new Date().toISOString(),
    },
    catalogDownloads: {
      downloads: [{
        name: 'New Film 2026 1080p WEB-DL', provider: 'Knaben',
        magnet: 'magnet:?xt=urn:btih:1234567890abcdef1234567890abcdef12345678',
        quality: '1080p', size: 2147483648, seeders: 42,
      }],
      searchQuery: 'New Film 2026',
    },
  });
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  const card = page.locator('.movie-card');
  await expect(card).toContainText('New Film');
  await expect(card).toContainText('7.8');
  const [cardBox, posterBox] = await Promise.all([card.boundingBox(), card.locator('.movie-poster').boundingBox()]);
  expect(posterBox.height / cardBox.height).toBeGreaterThan(0.95);
  expect(f.calls.some(call => call.path === '/api/catalog/downloads')).toBe(false);
  await card.getByRole('button').click();
  const dialog = page.getByRole('dialog', { name: 'New Film' });
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('Seen in 3 releases');
  await expect(dialog).toContainText('Discovery sources · YTS + Knaben');
  await expect(dialog.getByText(/Example Director/)).toBeVisible();
  await expect(dialog.getByText(/First Star/)).toBeVisible();
  await expect(dialog).toContainText('New Film 2026 1080p WEB-DL');
  await expect(dialog).toContainText('Knaben · 1080p · 2.0 GB · 42 seeders');
  await dialog.getByRole('button', { name: 'Download', exact: true }).click();
  expect(f.calls.some(call => call.path === '/api/acquisitions' && call.body?.includes('"catalogId":"tt1234567"'))).toBe(true);
  await expect(dialog.getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
  await expect(dialog).toContainText('Added to Downloads');
  await dialog.getByRole('button', { name: 'Search all providers', exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true })).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('#search-query')).toHaveValue('New Film 2026');
  const searchCall = f.calls.find(call => call.path === '/api/search');
  expect(new URLSearchParams(searchCall.query).get('category')).toBe('2000');
  await page.locator('#search-form button[type="submit"]').click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/search').length).toBe(2);
  await page.getByRole('button', { name: 'Add torrent', exact: true }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/acquisitions' && call.method === 'POST').length).toBe(2);
  const acquisition = JSON.parse(f.calls.filter(call => call.path === '/api/acquisitions' && call.method === 'POST').at(-1).body);
  expect(acquisition.catalogId).toBe('tt1234567');
  expect(acquisition.kind).toBe('movie');
  const geometry = await page.evaluate(() => ({
    width: document.documentElement.scrollWidth, viewport: innerWidth,
    overflow: [...document.querySelectorAll('body *')].filter(node => node.getBoundingClientRect().right > innerWidth)
      .map(node => ({ tag: node.tagName, id: node.id, className: node.className, right: node.getBoundingClientRect().right })),
  }));
  expect(geometry.width, JSON.stringify(geometry.overflow)).toBeLessThanOrEqual(geometry.viewport);
  expect(f.errors).toEqual([]);
});
test('release wall opens a TV season dialog with the latest episode selected', async ({ page }) => {
  const f = await fixture(page, {
    series: {
      series: [{
        id: 'tt1234567', kind: 'series', name: 'Example Show', year: 2026, rating: 8.2,
        runtime: 52, genres: ['Drama'], summary: 'A current television series.',
        director: ['Series Creator'], stars: ['Lead Actor'], metadata: true,
        season: 2, episode: 3, episodeName: 'Third Episode',
        published: new Date().toISOString(), poster: '/api/movies/poster?id=tt1234567&kind=series',
        searchQuery: 'Example Show S02E03', variants: 2, sources: ['EZTV'],
      }],
      updatedAt: new Date().toISOString(),
    },
  });
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  await page.getByRole('button', { name: 'TV Series', exact: true }).click();
  const card = page.locator('.movie-card');
  await expect(card).toContainText('Example Show');
  await expect(card).toContainText('Season 2 · 1 episode');
  await card.getByRole('button').click();
  const dialog = page.getByRole('dialog', { name: 'Example Show' });
  await expect(dialog.getByRole('button', { name: 'Episode 3', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(dialog).toContainText('S02E03 · Third Episode');
  await expect(dialog).toContainText('Seen in 2 releases');
  await expect(dialog).toContainText('Discovery sources · EZTV');
  await expect(dialog.getByText(/Series Creator/)).toBeVisible();
  await expect(dialog).toContainText('No download options are available');
  await dialog.getByRole('button', { name: 'Search all providers', exact: true }).click();
  await expect(page.locator('#search-query')).toHaveValue('Example Show S02E03');
  await expect.poll(() => f.calls.some(call => call.path === '/api/search')).toBeTruthy();
  await expect.poll(() => f.calls.some(call => call.path === '/api/series')).toBeTruthy();
  expect(f.errors).toEqual([]);
});
for (const language of ['en', 'zh-CN']) test(`title protection opens kept content and requires another-version intent (${language})`, async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const movie = browseReleases(1)[0], hash = 'a'.repeat(40);
  const item = { id: 'kept-title', fileName: 'owned.mp4', contentState: 'ready', previewState: 'pending',
    decision: 'kept', deleteState: 'active', catalog: movie };
  const titles = [{ catalogId: movie.id, kind: 'movie', state: 'library', itemId: item.id }];
  const f = await fixture(page, { language, url: '/?view=movies',
    movies: { movies: [movie], updatedAt: new Date().toISOString() },
    acquisitions: route => route.fulfill({ json: { titles } }),
    catalogDownloads: { downloads: [{ name: 'Different release', magnet: `magnet:?xt=urn:btih:${hash}` }] },
    mediaLibrary: (route, url) => route.fulfill({ json: url.pathname === '/api/media-library' ?
      { items: [item] } : { status: 'pending', images: [] } }),
  });
  await expect(page.locator('.movie-card')).toContainText(language === 'en' ? 'In library' : '已入库');
  await expect(page.locator('.movie-card .movie-search-action')).toHaveCount(0);
  await page.locator('.movie-card-open').click();
  await expect(page.locator('#movie-dialog [data-action="catalog-existing"]')).toBeVisible();
  await expect(page.locator('#movie-dialog [data-action="catalog-add"]')).toHaveCount(0);
  await page.locator('#movie-dialog [data-action="catalog-existing"]').click();
  await expect(page.locator('#media-view')).toBeVisible();
  await expect(page.locator('#media-detail')).toContainText(movie.name);
  expect(f.calls.some(call => call.path === '/api/media-library')).toBe(true);
  expect(f.calls.filter(call => call.path === '/api/acquisitions' && call.method === 'POST')).toHaveLength(0);
  await page.locator('.main-nav [data-view="movies"]').click();
  await page.locator('.movie-card-open').click();
  await expect(page.locator('#movie-dialog [data-action="catalog-existing"]')).toBeVisible();
  await expect(page.locator('#movie-dialog [data-action="catalog-add"]')).toHaveCount(0);
  await page.locator('#movie-dialog [data-action="catalog-another"]').click();
  await page.locator('#movie-dialog [data-action="catalog-review"]').click();
  await expect(page.locator('#library-view')).toBeVisible();
  const posts = f.calls.filter(call => call.path === '/api/acquisitions' && call.method === 'POST');
  expect(posts).toHaveLength(1);
  expect(JSON.parse(posts[0].body)).toMatchObject({ catalogId: movie.id, kind: 'movie', anotherVersion: true, review: true });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(f.errors).toEqual([]);
});

test('title protection routes stale-client conflicts to existing transfers without claiming an add', async ({ page }) => {
  const movie = browseReleases(1)[0], hash = 'b'.repeat(40);
  const f = await fixture(page, { url: '/?view=movies',
    movies: { movies: [movie], updatedAt: new Date().toISOString() },
    catalogDownloads: { downloads: [{ name: 'Stale choice', magnet: `magnet:?xt=urn:btih:${'c'.repeat(40)}` }] },
    mutation: route => route.fulfill({ status: 409, json: {
      code: 'title_exists', message: 'This title already has a download or library item.',
      existing: { catalogId: movie.id, kind: 'movie', state: 'downloading', infoHash: hash },
    } }),
  });
  await page.locator('.movie-card-open').click();
  await page.locator('[data-action="catalog-add"]').click();
  await expect(page.locator('#library-view')).toBeVisible();
  await expect(page.locator('#notice')).toContainText('Opened the existing title');
  expect(f.calls.filter(call => call.path === '/api/acquisitions' && call.method === 'POST')).toHaveLength(1);
  expect(JSON.parse(f.calls.find(call => call.method === 'POST').body).anotherVersion).toBe(false);
  expect(f.errors).toEqual([]);
});

test('title protection never substitutes an unrelated video when the selected content disappears', async ({ page }) => {
  const movie = browseReleases(1)[0];
  const f = await fixture(page, { url: '/?view=movies',
    movies: { movies: [movie], updatedAt: new Date().toISOString() },
    acquisitions: route => route.fulfill({ json: { titles: [{
      catalogId: movie.id, kind: 'movie', state: 'library', itemId: 'disappeared',
    }] } }),
    mediaLibrary: route => route.fulfill({ json: { items: [{
      id: 'unrelated', fileName: 'Unrelated video.mp4', contentState: 'ready', previewState: 'pending',
      decision: 'undecided', deleteState: 'active',
    }] } }),
  });
  await expect(page.locator('.movie-card')).toContainText('In library');
  await page.locator('.movie-card-open').click();
  await page.locator('#movie-dialog [data-action="catalog-existing"]').click();
  await expect(page.locator('#media-status')).toContainText('This title is no longer available');
  await expect(page.locator('#media-detail')).toContainText('Title unavailable');
  await expect(page.locator('[data-media-action="play"]')).toHaveCount(0);
  await expect(page.locator('.media-list-card[aria-pressed="true"]')).toHaveCount(0);
  await page.waitForTimeout(3300);
  await expect(page.locator('#media-detail')).toContainText('Title unavailable');
  await page.locator('[data-media-action="back"]').click();
  await expect(page.locator('#media-status')).toBeHidden();
  await page.locator('.media-list-card').click();
  await expect(page.locator('#media-detail')).toContainText('Unrelated video');
  expect(f.errors).toEqual([]);
});

test('title protection keeps episode IDs separate and carries explicit intent through provider search', async ({ page }) => {
  const episodes = [1, 2].map(episode => ({ ...browseReleases(1)[0], id: `tt1:1:${episode}`, kind: 'series',
    name: 'Same Show', season: 1, episode, searchQuery: `Same Show S01E0${episode}` }));
  const f = await fixture(page, { url: '/?view=movies',
    series: { series: episodes, updatedAt: new Date().toISOString() },
    acquisitions: route => route.fulfill({ json: { titles: [{
      catalogId: episodes[0].id, kind: 'series', state: 'downloading', infoHash: 'a'.repeat(40),
    }] } }),
    catalogDownloads: { downloads: [{ name: 'Episode release', magnet: `magnet:?xt=urn:btih:${'b'.repeat(40)}` }] },
  });
  await page.locator('#movies-kind-series').click();
  await page.locator('.movie-card-open').click();
  await expect(page.locator('[data-action="catalog-add"]')).toBeVisible();
  await page.getByRole('button', { name: 'Episode 1', exact: true }).click();
  await expect(page.locator('[data-action="catalog-add"]')).toHaveCount(0);
  await expect(page.locator('#movie-dialog')).toContainText('Downloading');
  await page.locator('[data-action="catalog-another"]').click();
  await page.locator('[data-action="catalog-search"]').click();
  await page.getByRole('button', { name: 'Download another version', exact: true }).click();
  const acquisition = JSON.parse(f.calls.find(call => call.path === '/api/acquisitions' && call.method === 'POST').body);
  expect(acquisition).toMatchObject({ catalogId: episodes[0].id, kind: 'series', anotherVersion: true });
  expect(f.errors).toEqual([]);
});

test('title protection recovers availability errors and permits redownload after disappearance', async ({ page }) => {
  const movie = browseReleases(1)[0], hash = 'a'.repeat(40);
  let fail = true, titles = [];
  const f = await fixture(page, { url: '/?view=movies',
    movies: { movies: [movie], updatedAt: new Date().toISOString() },
    acquisitions: route => route.fulfill(fail ? { status: 503, body: 'Availability offline' } : { json: { titles } }),
    catalogDownloads: { downloads: [{ name: 'Release', magnet: `magnet:?xt=urn:btih:${hash}` }] },
    mutation: route => {
      titles = [{ catalogId: movie.id, kind: 'movie', state: 'downloading', infoHash: hash }];
      return route.fulfill({ body: 'OK' });
    },
  });
  await page.locator('.movie-card-open').click();
  await expect(page.locator('[data-action="catalog-add"]')).toHaveCount(0);
  await expect(page.locator('#movie-dialog')).toContainText('Availability offline');
  fail = false;
  await page.locator('[data-action="catalog-status"]').click();
  await expect(page.locator('[data-action="catalog-add"]')).toBeEnabled({ timeout: 2000 });
  await expect(page.locator('#notice')).not.toContainText('Catalog action is missing');
  await page.locator('[data-action="catalog-add"]').click();
  await expect(page.locator('[data-action="catalog-another"]')).toBeVisible();
  titles = [];
  await expect(page.locator('[data-action="catalog-add"]')).toBeEnabled({ timeout: 10000 });
  await page.locator('[data-action="catalog-add"]').click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/acquisitions' && call.method === 'POST').length).toBe(2);
  expect(f.calls.filter(call => call.path === '/api/acquisitions' && call.method === 'POST')
    .every(call => JSON.parse(call.body).anotherVersion === false)).toBe(true);
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) for (const width of [1440, 390, 320]) test(`Browse compact header preserves filter disclosure at ${width}px in ${language}`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const f = await fixture(page, { language, url: '/?view=movies', movies: { movies: browseReleases(4), updatedAt: new Date().toISOString() } });
  await page.evaluate(() => document.fonts.ready);
  await expect(page.locator('#movie-count')).toHaveText('4');
  await expect(page.locator('#movies-filter-options')).toBeHidden();
  await expect(page.locator('#movies-filter-reset')).toBeHidden();
  await expect(page.locator('#movies-status')).toBeHidden();
  await expect(page.locator('#movies-description')).toBeHidden();
  await expect(page.locator('.movies-heading .eyebrow')).toHaveCount(0);
  await expect(page.locator('#movies-results')).toHaveClass('sr-only');
  const wall = await page.locator('#movie-wall').boundingBox();
  expect(wall.y).toBeLessThanOrEqual(width > 680 ? 200 : 285);
  const search = await page.locator('#movies-filter-query').boundingBox();
  expect(Math.abs(search.x - wall.x)).toBeLessThanOrEqual(4);
  await page.screenshot({ path: test.info().outputPath(`browse-compact-${language}-${width}.png`), animations: 'disabled' });
  const toggle = page.locator('#movies-more-filters');
  await toggle.focus();
  await page.keyboard.press('Enter');
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('#movies-filter-options')).toBeVisible();
  await expect(page.locator('#movies-updated')).not.toBeEmpty();
  await page.locator('[aria-controls="custom-movies-filter-genre-list"]').click();
  await page.getByRole('option', { name: language === 'en' ? 'Drama' : '剧情', exact: true }).click();
  await expect(page.locator('#movie-count')).toHaveText('2');
  await expect(toggle).toContainText('1');
  await toggle.click();
  await expect(page.locator('#movies-filter-options')).toBeHidden();
  await expect(page.locator('#movie-count')).toHaveText('2');
  await page.locator('#movies-filter-reset').click();
  await expect(page.locator('#movie-count')).toHaveText('4');
  await expect(page.locator('#movies-filter-query')).toBeFocused();
  await expect(page.locator('#movies-filter-reset')).toBeHidden();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) test(`Browse checks providers, retains filters and refreshes download options (${language})`, async ({ page }) => {
  const movies = { movies: browseReleases(2), updatedAt: new Date(Date.now() - 3600000).toISOString() };
  let state = { available: true, running: false, queued: false, outcome: '' };
  let requests = 0, optionRequests = 0, version = 1;
  const f = await fixture(page, {
    language, url: '/?view=movies', movies,
    catalogDownloads: route => {
      optionRequests++;
      return route.fulfill({ json: { downloads: [{ name: version === 1 ? 'Old option' : 'New option',
        magnet: `magnet:?xt=urn:btih:${'a'.repeat(40)}` }], searchQuery: 'Film' } });
    },
    catalogRefresh: route => {
      if (route.request().method() === 'POST') {
        requests++;
        state = { ...state, running: true, startedAt: new Date().toISOString(),
          nextManualAt: new Date(Date.now() + 300000).toISOString() };
      }
      return route.fulfill({ status: route.request().method() === 'POST' ? 202 : 200, json: state });
    },
  });
  await expect(page.locator('.movie-card')).toHaveCount(2);
  await page.locator('.movie-card-open').first().click();
  await expect(page.locator('#movie-detail-body')).toContainText('Old option');
  await page.locator('#movie-detail-close').click();
  await page.locator('#movies-filter-query').fill('Film 00');
  await page.locator('#movies-refresh').click();
  await expect(page.locator('#movies-status')).toContainText(language === 'en' ? 'Checking for new releases' : '正在检查新作品');
  await expect(page.locator('#movies-refresh')).toBeDisabled();
  await expect(page.locator('.movie-card')).toHaveCount(2);
  movies.movies = browseReleases(3);
  movies.updatedAt = new Date().toISOString();
  version = 2;
  state = { ...state, running: false, outcome: 'ok', finishedAt: new Date().toISOString(),
    nextAttemptAt: new Date(Date.now() + 86400000).toISOString() };
  await expect(page.locator('.movie-card')).toHaveCount(3, { timeout: 12000 });
  await expect(page.locator('#movies-filter-query')).toHaveValue('Film 00');
  await expect(page.locator('#movies-status')).toBeHidden();
  await expect(page.locator('#movies-refresh')).toHaveAttribute('aria-busy', 'false');
  await expect(page.locator('#movies-refresh')).toBeDisabled();
  await page.locator('.movie-card-open').first().click();
  await expect(page.locator('#movie-detail-body')).toContainText('New option');
  expect(requests).toBe(1);
  expect(optionRequests).toBe(2);
  expect(f.errors).toEqual([]);
});

test('Browse exposes partial refresh failures and keeps the last catalog usable', async ({ page }) => {
  const f = await fixture(page, {
    url: '/?view=movies', movies: { movies: browseReleases(2), updatedAt: new Date().toISOString() },
    catalogRefresh: route => route.fulfill({ json: { available: true, running: false, queued: false,
      outcome: 'partial', message: 'Some catalog sources are unavailable. Available updates were saved; automatic retry is scheduled.',
      finishedAt: new Date(Date.now() - 10000).toISOString(), nextAttemptAt: new Date(Date.now() + 900000).toISOString() } }),
  });
  await expect(page.locator('.movie-card')).toHaveCount(2);
  await expect(page.locator('#movies-status')).toHaveAttribute('role', 'alert');
  await expect(page.locator('#movies-status')).toContainText('automatic retry is scheduled');
  await expect(page.locator('#movies-status')).toContainText('Next check:');
  await page.locator('.movie-card-open').first().click();
  await expect(page.locator('#movie-dialog')).toBeVisible();
  expect(f.errors).toEqual([]);
});

test('Browse reconciles an ambiguous refresh without replaying the POST', async ({ page }) => {
  let posts = 0, state = { available: true, running: false, queued: false, outcome: '' };
  const f = await fixture(page, {
    url: '/?view=movies', movies: { movies: browseReleases(2), updatedAt: new Date().toISOString() },
    catalogRefresh: route => {
      if (route.request().method() === 'POST') {
        posts++;
        state = { ...state, running: true, startedAt: new Date().toISOString() };
        return route.abort('connectionreset');
      }
      return route.fulfill({ json: state });
    },
  });
  await expect(page.locator('.movie-card')).toHaveCount(2);
  await page.locator('#movies-refresh').click();
  await expect(page.locator('#movies-status')).toContainText('Checking for new releases');
  state = { ...state, running: false, outcome: 'error', finishedAt: new Date().toISOString(),
    message: 'Torrent sources are unavailable. Existing releases are retained; automatic retry is scheduled.' };
  await expect(page.locator('#movies-status')).toContainText('automatic retry is scheduled', { timeout: 12000 });
  expect(posts).toBe(1);
  await expect(page.locator('.movie-card')).toHaveCount(2);
  expect(f.errors).toEqual([]);
});

test('Browse ignores a stale status response after starting a refresh', async ({ page }) => {
  const idle = { available: true, running: false, queued: false, outcome: '' };
  let state = idle, reads = 0, releaseFirst, releaseNext;
  const f = await fixture(page, {
    url: '/?view=movies', movies: { movies: browseReleases(2), updatedAt: new Date().toISOString() },
    catalogRefresh: async route => {
      if (route.request().method() === 'POST') {
        state = { ...idle, running: true, startedAt: new Date().toISOString() };
        return route.fulfill({ status: 202, json: state });
      }
      const read = ++reads;
      if (read === 1) await new Promise(resolve => { releaseFirst = resolve; });
      if (read === 2) await new Promise(resolve => { releaseNext = resolve; });
      return route.fulfill({ json: read === 1 ? idle : state });
    },
  });
  await expect(page.locator('.movie-card')).toHaveCount(2);
  await expect.poll(() => typeof releaseFirst).toBe('function');
  await page.locator('#movies-refresh').click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/catalog/refresh' && call.method === 'POST').length).toBe(1);
  releaseFirst();
  await expect.poll(() => typeof releaseNext).toBe('function');
  await expect(page.locator('#movies-status')).toContainText('Checking for new releases');
  await expect(page.locator('#movies-refresh')).toBeDisabled();
  releaseNext();
  expect(f.errors).toEqual([]);
});

test('Browse reloads after collection even when an older feed response is still pending', async ({ page }) => {
  const oldFeed = { movies: browseReleases(2), updatedAt: new Date(Date.now() - 3600000).toISOString() };
  const newFeed = { movies: browseReleases(3), updatedAt: new Date().toISOString() };
  let reads = 0, releaseOld, state = { available: true, running: true, queued: false, outcome: '', startedAt: new Date().toISOString() };
  const f = await fixture(page, {
    url: '/?view=movies',
    movies: async route => {
      const old = ++reads === 1;
      if (old) await new Promise(resolve => { releaseOld = resolve; });
      return route.fulfill({ json: old ? oldFeed : newFeed });
    },
    catalogRefresh: route => route.fulfill({ json: state }),
  });
  await expect.poll(() => typeof releaseOld).toBe('function');
  await expect(page.locator('#movies-status')).toContainText('Checking for new releases');
  state = { ...state, running: false, outcome: 'ok', finishedAt: new Date().toISOString() };
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect(page.locator('#movies-status')).not.toContainText('Checking for new releases');
  releaseOld();
  await expect(page.locator('#movie-count')).toHaveText('3');
  expect(reads).toBe(2);
  expect(f.errors).toEqual([]);
});

test('Browse pauses refresh monitoring offscreen and observes completion on return', async ({ page }) => {
  const movies = { movies: browseReleases(2), updatedAt: new Date(Date.now() - 3600000).toISOString() };
  let reads = 0, state = { available: true, running: true, queued: false, outcome: '', startedAt: new Date().toISOString() };
  const f = await fixture(page, { url: '/?view=movies', movies, catalogRefresh: route => {
    reads++;
    return route.fulfill({ json: state });
  } });
  await expect(page.locator('#movies-status')).toContainText('Checking for new releases');
  await page.locator('.main-nav [data-view="library"]').click();
  const before = reads;
  await page.waitForTimeout(5500);
  expect(reads).toBe(before);
  movies.movies = browseReleases(3);
  movies.updatedAt = new Date().toISOString();
  state = { ...state, running: false, outcome: 'ok', finishedAt: new Date().toISOString() };
  await page.locator('.main-nav [data-view="movies"]').click();
  await expect(page.locator('.movie-card')).toHaveCount(3);
  expect(reads).toBeGreaterThan(before);
  expect(f.errors).toEqual([]);
});

test('Browse quiet refresh preserves space but exposes errors and recovery', async ({ page }) => {
  const movies = { movies: browseReleases(4), updatedAt: new Date().toISOString() };
  await fixture(page, { url: '/?view=movies', movies });
  await expect(page.locator('#movie-count')).toHaveText('4');
  const before = await page.locator('#movie-wall').boundingBox();
  let release;
  await page.route('**/api/movies', async route => {
    await new Promise(resolve => { release = resolve; });
    await route.fulfill({ status: 503, body: 'Catalog offline' });
  });
  await page.locator('#movies-refresh').click();
  await expect(page.locator('#movies-refresh')).toHaveAttribute('aria-busy', 'true');
  await expect(page.locator('#movies-status')).toBeHidden();
  expect((await page.locator('#movie-wall').boundingBox()).y).toBe(before.y);
  await expect.poll(() => typeof release).toBe('function');
  release();
  await expect(page.locator('#movies-status')).toBeVisible();
  await expect(page.locator('#movies-status')).toHaveAttribute('role', 'alert');
  await expect(page.locator('#movies-status')).toContainText('Catalog offline');
  await expect(page.locator('.movie-card')).toHaveCount(4);
  await page.route('**/api/movies', route => route.fulfill({ json: movies }));
  await page.locator('#movies-refresh').click();
  await expect(page.locator('#movies-refresh')).toHaveAttribute('aria-busy', 'false');
  await expect(page.locator('#movies-status')).toBeHidden();
  expect((await page.locator('#movie-wall').boundingBox()).y).toBe(before.y);
});

for (const width of [1440, 390, 320]) test(`Browse filters the entire catalog and automatically appends compact cards at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const f = await fixture(page, { movies: { movies: browseReleases(), updatedAt: new Date().toISOString() } });
  await page.route('**/api/movies/poster?**', route => route.fulfill({ contentType: 'image/svg+xml',
    body: '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="450"><rect width="300" height="450" fill="#39465c"/><circle cx="150" cy="180" r="100" fill="#677089"/></svg>' }));
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  await expect(page.locator('#movie-count')).toHaveText('120');
  await expect(page.locator('.movie-card').first()).toContainText('Film 000');
  await expect(page.locator('#movies-view')).not.toContainText('rated 6+');
  const before = await page.locator('.movie-card').count();
  expect(before).toBeGreaterThanOrEqual(24);
  expect(before).toBeLessThan(120);
  const focused = await page.evaluateHandle(() => document.activeElement);
  await page.locator('#movies-show-more').scrollIntoViewIfNeeded();
  await expect.poll(() => page.locator('.movie-card').count()).toBeGreaterThan(before);
  expect(await page.evaluate(node => document.activeElement === node, focused)).toBe(true);
  expect(await page.locator('.movie-card').evaluateAll(cards => new Set(cards.map(card => card.dataset.key)).size === cards.length)).toBe(true);
  await page.locator('#movies-filter-query').fill('Director 119');
  await expect(page.locator('.movie-card')).toHaveCount(1);
  await expect(page.locator('.movie-card')).toContainText('Film 119');
  await page.locator('#movies-filter-reset').click();
  await page.locator('#movies-filter-genre').selectOption('Drama', { force: true });
  await expect(page.locator('#movie-count')).toHaveText('60');
  await page.locator('#movies-more-filters').click();
  await page.locator('#movies-filter-source').selectOption('YTS', { force: true });
  await page.locator('#movies-filter-period').selectOption('7', { force: true });
  await page.locator('#movies-filter-runtime').selectOption('short', { force: true });
  await expect(page.locator('.movie-card')).toHaveCount(4);
  await expect(page.locator('#movies-more-filters')).toContainText('Filters (4)');
  await page.locator('#movies-filter-source').selectOption('Knaben', { force: true });
  await expect(page.locator('#movies-empty')).toContainText('No matching releases');
  await page.locator('#movies-filter-reset').click();
  await page.locator('#movies-more-filters').click();
  await page.locator('#movies-filter-query').fill('Film 00');
  await page.locator('#movies-filter-sort').selectOption('title', { force: true });
  await expect(page.locator('.movie-card')).toHaveCount(10);
  await expect(page.locator('.movie-card').first()).toContainText('Film 000');
  const card = page.locator('.movie-card').first();
  const imageBox = await card.locator('.movie-poster').boundingBox(), cardBox = await card.boundingBox();
  expect(imageBox.height / cardBox.height).toBeGreaterThan(0.98);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: test.info().outputPath(`browse-wall-${width}.png`), fullPage: true });
  expect(f.errors).toEqual([]);
});
for (const width of [1440, 390]) test(`Browse details preserve scroll, trap focus and recover failed options at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  let attempts = 0;
  const f = await fixture(page, {
    movies: { movies: browseReleases(), updatedAt: new Date().toISOString() },
    catalogDownloads: route => ++attempts === 1 ? route.fulfill({ status: 503, body: 'Provider unavailable' }) :
      route.fulfill({ json: { downloads: [], searchQuery: 'Film 10' } }),
  });
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  const target = page.locator('.movie-card-open').nth(10);
  await target.scrollIntoViewIfNeeded();
  const scroll = await page.evaluate(() => scrollY);
  await target.click();
  const dialog = page.locator('#movie-dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Close movie details' })).toBeFocused();
  await expect(dialog).toContainText('Torrent options unavailable');
  await expect(dialog.getByRole('button', { name: 'Search all providers' })).toBeEnabled();
  for (let index = 0; index < 8; index++) {
    await page.keyboard.press('Tab');
    expect(await dialog.evaluate(node => node.contains(document.activeElement))).toBe(true);
  }
  await dialog.getByRole('button', { name: 'Reload torrent options' }).click();
  await expect(dialog).toContainText('No download options are available');
  expect(attempts).toBe(2);
  expect(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth)).toBe(true);
  await page.screenshot({ path: test.info().outputPath(`browse-details-${width}.png`) });
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(target).toBeFocused();
  expect(Math.abs(await page.evaluate(() => scrollY) - scroll)).toBeLessThan(3);
  await target.click();
  await page.mouse.click(1, 1);
  await expect(dialog).toBeHidden();
  await expect(target).toBeFocused();
  expect(attempts).toBe(2);
  expect(f.errors).toEqual([]);
});
test('Browse keeps manual loading usable without IntersectionObserver and preserves cards on refresh failure', async ({ page }) => {
  await page.addInitScript(() => { delete window.IntersectionObserver; });
  let fail = false;
  const f = await fixture(page, {
    movies: route => fail ? route.fulfill({ status: 503, body: 'Catalog offline' }) :
      route.fulfill({ json: { movies: browseReleases(60), updatedAt: new Date().toISOString() } }),
  });
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  await expect(page.locator('.movie-card')).toHaveCount(24);
  await page.locator('#movies-show-more').click();
  await expect(page.locator('.movie-card')).toHaveCount(48);
  await expect(page.locator('.movie-card-open').nth(24)).toBeFocused();
  fail = true;
  await page.locator('#movies-refresh').click();
  await expect(page.locator('#movies-status')).toContainText('Catalog offline');
  await expect(page.locator('.movie-card')).toHaveCount(48);
  expect(f.errors).toEqual([]);
});
test('Browse keeps filters by kind and ignores late movie responses while viewing TV', async ({ page }) => {
  let release;
  const series = { ...browseReleases(1)[0], id: 'tt1234567:2:3', kind: 'series', name: 'A Series', season: 2, episode: 3, searchQuery: 'A Series S02E03', sources: ['EZTV'] };
  const f = await fixture(page, {
    movies: async route => {
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: { movies: browseReleases(3), updatedAt: new Date().toISOString() } });
    },
    series: { series: [series], updatedAt: new Date().toISOString() },
  });
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  await expect.poll(() => !!release).toBe(true);
  await page.locator('#movies-filter-query').fill('Film 002');
  await page.getByRole('button', { name: 'TV Series', exact: true }).click();
  await expect(page.locator('.movie-card')).toContainText('A Series');
  release();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/movies').length).toBe(1);
  await expect(page.locator('#movies-filter-query')).toHaveValue('');
  await expect(page.locator('.movie-card')).toContainText('A Series');
  await page.getByRole('button', { name: 'Movies', exact: true }).click();
  await expect(page.locator('#movies-filter-query')).toHaveValue('Film 002');
  await expect(page.locator('.movie-card')).toHaveCount(1);
  await expect(page.locator('.movie-card')).toContainText('Film 002');
  expect(f.errors).toEqual([]);
});
test('Browse pending downloads stay disabled across dialog reopen and report errors inline', async ({ page }) => {
  let release, attempts = 0;
  const source = 'magnet:?xt=urn:btih:1234567890abcdef1234567890abcdef12345678';
  const f = await fixture(page, {
    movies: { movies: browseReleases(1), updatedAt: new Date().toISOString() },
    catalogDownloads: { downloads: [{ name: '1080p', magnet: source }], searchQuery: 'Film 0' },
    mutation: async route => {
      attempts++;
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ status: 503, body: 'Disk is full' });
    },
  });
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  await page.locator('.movie-card-open').click();
  const dialog = page.locator('#movie-dialog');
  await dialog.getByRole('button', { name: 'Download', exact: true }).click();
  await expect.poll(() => !!release).toBe(true);
  await page.keyboard.press('Escape');
  await page.locator('.movie-card-open').click();
  await expect(dialog.getByRole('button', { name: 'Adding…', exact: true })).toBeDisabled();
  await expect(dialog.getByRole('button', { name: 'Choose files' })).toBeDisabled();
  release();
  await expect(dialog.getByRole('alert')).toContainText('Disk is full');
  await expect(dialog.getByRole('button', { name: 'Download', exact: true })).toBeEnabled();
  expect(attempts).toBe(1);
  expect(f.errors).toEqual([]);
});
for (const mode of ['review', 'download']) test(`Browse can re-add a removed ${mode} without unlocking another release`, async ({ page }) => {
  const hashes = ['1'.repeat(40), '2'.repeat(40)];
  const f = await fixture(page, {
    movies: { movies: browseReleases(1), updatedAt: new Date().toISOString() },
    catalogDownloads: { downloads: hashes.map((hash, index) => ({ name: `Release ${index}`, magnet: `magnet:?xt=urn:btih:${hash}` })) },
    mutation: (route, url, state) => {
      if (url.pathname === '/api/acquisitions') {
        const { source, review } = JSON.parse(route.request().postData());
        const hash = hashes.find(hash => source.includes(hash));
        state.Torrents[hash] = { InfoHash: hash, Name: `Release ${hashes.indexOf(hash)}`, Review: review, Loaded: true, Files: [] };
      } else if (url.pathname === '/api/torrent') {
        delete state.Torrents[route.request().postData().replace(/^(delete|purge):/, '')];
      }
      return route.fulfill({ body: 'OK' });
    },
  });
  const open = async () => {
    await page.locator('.main-nav [data-view="movies"]').click();
    await page.locator('.movie-card-open').click();
  };
  const rows = page.locator('.movie-download-row');
  await open();
  await rows.nth(1).getByRole('button', { name: 'Download', exact: true }).click();
  await expect(rows.nth(1).getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
  await rows.nth(0).getByRole('button', { name: mode === 'review' ? 'Choose files' : 'Download', exact: true }).click();
  if (mode === 'download') {
    await expect(rows.nth(0).getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
    await page.keyboard.press('Escape');
    await page.locator('.main-nav [data-view="library"]').click();
  }
  const transfer = page.locator(`#library .library-entry[data-hash="${hashes[0]}"]`);
  await transfer.getByRole('button', { name: 'Cancel download', exact: true }).first().click();
  await page.locator('#confirm-delete').click();
  await expect(transfer).toHaveCount(0);
  await open();
  await expect(rows.nth(0).getByRole('button', { name: 'Download', exact: true })).toBeEnabled();
  await expect(rows.nth(0).getByRole('button', { name: 'Choose files', exact: true })).toBeEnabled();
  await expect(rows.nth(1).getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
  await expect(page.locator('.movie-detail-message')).toBeHidden();
  await rows.nth(0).getByRole('button', { name: 'Download', exact: true }).click();
  await expect(rows.nth(0).getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
  expect(f.calls.filter(call => call.path === '/api/acquisitions' && call.method === 'POST')).toHaveLength(3);
  expect(f.errors).toEqual([]);
});

test('Browse isolates TV episode choices and download-response races between dialogs', async ({ page }) => {
  let release;
  const episodes = [1, 2].map(episode => ({
    ...browseReleases(1)[0], id: `tt1234567:1:${episode}`, kind: 'series', name: 'Same Show',
    season: 1, episode, searchQuery: `Same Show S01E0${episode}`,
  }));
  const f = await fixture(page, {
    series: { series: episodes, updatedAt: new Date().toISOString() },
    catalogDownloads: async (route, url) => {
      const id = url.searchParams.get('id');
      if (id.endsWith(':1')) await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: { downloads: [{ name: id.endsWith(':1') ? 'First episode download' : 'Second episode download',
        magnet: `magnet:?xt=urn:btih:${id.endsWith(':1') ? '1'.repeat(40) : '2'.repeat(40)}` }] } });
    },
  });
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  await page.getByRole('button', { name: 'TV Series', exact: true }).click();
  await expect(page.locator('.movie-card')).toHaveCount(1);
  await page.getByRole('button', { name: 'Episodes for Same Show Season 1' }).click();
  await expect(page.locator('#movie-dialog')).toContainText('Second episode download');
  await page.getByRole('button', { name: 'Episode 1', exact: true }).click();
  await expect.poll(() => !!release).toBe(true);
  await page.getByRole('button', { name: 'Episode 2', exact: true }).click();
  await expect(page.locator('#movie-dialog')).toContainText('Second episode download');
  release();
  await expect(page.locator('#movie-dialog')).not.toContainText('First episode download');
  await page.locator('#movie-dialog').getByRole('button', { name: 'Choose files' }).click();
  await expect(page.locator('#movie-dialog')).toBeHidden();
  await expect(page.locator('#library-view')).toBeVisible();
  const acquisition = JSON.parse(f.calls.find(call => call.path === '/api/acquisitions' && call.method === 'POST').body);
  expect(acquisition.catalogId).toBe('tt1234567:1:2');
  expect(acquisition.review).toBe(true);
  expect(f.errors).toEqual([]);
});
test('catalog refresh updates an open TV season without changing the selected episode', async ({ page }) => {
  const episode = number => ({ ...browseReleases(1)[0], id: `tt1234567:1:${number}`, kind: 'series',
    name: 'Growing Show', season: 1, episode: number, searchQuery: `Growing Show S01E0${number}` });
  const series = { series: [episode(1)], updatedAt: new Date(Date.now() - 3600000).toISOString() };
  let state = { available: true, running: true, queued: false, outcome: '', startedAt: new Date().toISOString() };
  const f = await fixture(page, { url: '/?view=movies', series,
    catalogRefresh: route => route.fulfill({ json: state }) });
  await page.getByRole('button', { name: 'TV Series', exact: true }).click();
  await page.getByRole('button', { name: 'Episodes for Growing Show Season 1' }).click();
  const picker = page.locator('#movie-dialog .movie-episode-picker');
  await expect(picker.getByRole('button', { name: 'Episode 1', exact: true })).toHaveAttribute('aria-pressed', 'true');
  series.series.push(episode(2));
  series.updatedAt = new Date().toISOString();
  state = { ...state, running: false, outcome: 'ok', finishedAt: new Date().toISOString() };
  await expect(picker.getByRole('button', { name: 'Episode 2', exact: true })).toBeVisible({ timeout: 12000 });
  await expect(picker.getByRole('button', { name: 'Episode 1', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('#movie-dialog')).toBeVisible();
  expect(f.errors).toEqual([]);
});

for (const width of [1440, 390, 320]) test(`TV season dialog selects episodes and preserves wall filters at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const episode = (season, number, name = 'Same Show', imdb = 'tt1234567') => ({
    ...browseReleases(1)[0], id: `${imdb}:${season}:${number}`, kind: 'series', name,
    season, episode: number, episodeName: number === 2 ? 'Finding the answer' : `Chapter ${number}`,
    searchQuery: `${name} S${String(season).padStart(2, '0')}E${String(number).padStart(2, '0')}`,
  });
  let episodes = [episode(1, 10), episode(1, 2), episode(2, 1), episode(0, 1), episode(1, 1, 'Other Show', 'tt7654321')];
  const f = await fixture(page, {
    series: route => route.fulfill({ json: { series: episodes, updatedAt: new Date().toISOString() } }),
  });
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  await page.getByRole('button', { name: 'TV Series', exact: true }).click();
  await expect(page.locator('.movie-card')).toHaveCount(4);
  await expect(page.getByRole('button', { name: 'Episodes for Same Show Specials' })).toBeVisible();
  await page.locator('#movies-filter-query').fill('Finding the answer');
  await expect(page.locator('.movie-card')).toHaveCount(1);
  const season = page.getByRole('button', { name: 'Episodes for Same Show Season 1' });
  await expect(season).toContainText('2 episodes');
  await season.click();
  const dialog = page.locator('#movie-dialog'), picker = dialog.getByRole('group', { name: 'Episodes', exact: true });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Close movie details' })).toBeFocused();
  await expect(picker.getByRole('button')).toHaveText(['2', '10']);
  await expect(picker.getByRole('button', { name: 'Episode 10', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => f.calls.filter(call => call.path === '/api/catalog/downloads').length).toBe(1);
  expect(f.calls.find(call => call.path === '/api/catalog/downloads').query).toContain('1%3A10');
  await picker.getByRole('button', { name: 'Episode 2', exact: true }).click();
  await expect(picker.getByRole('button', { name: 'Episode 2', exact: true })).toBeFocused();
  await expect(picker.getByRole('button', { name: 'Episode 2', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(dialog).toContainText('S01E02 · Finding the answer');
  await expect(dialog.getByRole('button', { name: 'Search all providers', exact: true })).toHaveAttribute('data-query', 'Same Show S01E02');
  await page.screenshot({ path: test.info().outputPath(`season-dialog-${width}.png`) });
  await page.keyboard.press('Escape');
  await expect(season).toBeFocused();
  await expect(page.locator('#movies-filter-query')).toHaveValue('Finding the answer');
  await expect(page.locator('.movie-card')).toHaveCount(1);
  episodes = [...episodes, episode(1, 3)];
  await page.getByRole('button', { name: 'Check for new releases', exact: true }).click();
  await expect(season).toContainText('3 episodes');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await season.click();
  await expect(picker.getByRole('button')).toHaveText(['2', '3', '10']);
  await expect(picker.getByRole('button', { name: 'Episode 10', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Movies', exact: true }).click();
  await expect(page.locator('.movie-filters')).toBeVisible();
  expect(f.errors).toEqual([]);
});
test('TV season dialog keeps a large episode selector bounded and keyboard accessible', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 720 });
  const episodes = Array.from({ length: 100 }, (_, i) => ({
    ...browseReleases(1)[0], id: `tt1234567:1:${i + 1}`, kind: 'series', name: 'Daily Show',
    season: 1, episode: i + 1, searchQuery: `Daily Show S01E${i + 1}`,
  }));
  const f = await fixture(page, { series: { series: episodes, updatedAt: new Date().toISOString() } });
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  await page.getByRole('button', { name: 'TV Series', exact: true }).click();
  await page.getByRole('button', { name: 'Episodes for Daily Show Season 1' }).click();
  const dialog = page.locator('#movie-dialog'), picker = dialog.locator('.movie-episode-picker');
  await expect(picker.getByRole('button')).toHaveCount(100);
  await expect(picker.getByRole('button', { name: 'Episode 100', exact: true })).toHaveAttribute('aria-pressed', 'true');
  expect((await picker.boundingBox()).height).toBeLessThanOrEqual(144);
  await expect(picker.getByRole('button', { name: 'Episode 100', exact: true })).toBeInViewport();
  await page.keyboard.press('Tab');
  await expect(picker.getByRole('button', { name: 'Episode 1', exact: true })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(picker.getByRole('button', { name: 'Episode 1', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(dialog).toContainText('S01E01');
  expect(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth)).toBe(true);
  await page.keyboard.press('Escape');
  expect(f.errors).toEqual([]);
});
for (const language of ['en', 'zh-CN']) test(`existing library videos link to preparing reviews without catalog metadata in ${language}`, async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const item = {
    id: 'existing-video', origin: 'library', fileName: 'existing.mp4', size: 2000,
    contentState: 'ready', previewState: 'running', previewCount: 2,
    decision: 'undecided', deleteState: 'active',
  };
  const f = await fixture(page, {
    language, url: '/?view=library', state: { Capabilities: { Library: true } },
    library: route => route.fulfill({ json: { path: '', total: 1, nextCursor: '', items: [
      { Name: item.fileName, Path: item.fileName, Size: item.size, Ready: true,
        Review: { ID: item.id, State: item.previewState === 'ready' ? 'ready' : 'preparing', Decision: item.decision } },
    ] } }),
    mediaLibrary: (route, url) => {
      if (url.pathname === '/api/media-library') return route.fulfill({ json: { items: [item] } });
      if (url.pathname.endsWith('/previews')) return route.fulfill({ json: {
        status: item.previewState, images: Array.from({ length: item.previewCount }, (_, index) =>
          ({ index: index + 1, url: `/api/media-library/${item.id}/previews/${index + 1}` })),
      } });
      if (url.pathname.endsWith('/decision')) {
        item.decision = 'kept';
        return route.fulfill({ json: { decision: 'kept' } });
      }
      return route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="160" height="90"><rect width="160" height="90" fill="gray"/></svg>' });
    },
  });
  await expect(page.locator('#library')).toContainText(language === 'en' ? 'Previews not ready' : '截图尚未就绪');
  await expect(page.locator('button.library-file-target[data-path="existing.mp4"]')).toHaveAttribute('data-ready', 'true');
  await page.locator('.file-actions-toggle').click();
  await page.getByRole('menuitem', { name: language === 'en' ? 'Inspect media' : '检查影音' }).click();
  await expect(page.locator('.media-detail-header h2')).toHaveText('existing.mp4');
  await expect(page.locator('#media-detail .eyebrow')).toHaveText(language === 'en' ? 'VIDEO' : '视频');
  await expect(page.locator('[data-preview-status]')).toContainText(language === 'en' ? '2 of 12 ready' : '2 / 12 张已就绪');
  await expect(page.locator('.preview-frame')).toHaveCount(12);
  await expect(page.locator('.preview-frame img')).toHaveCount(2);
  await expect(page.locator('[data-media-action="play"]')).toBeEnabled();
  expect(f.calls.some(call => call.path === '/api/media-library')).toBe(true);
  item.previewState = 'ready'; item.previewCount = 12;
  f.state.Media.ReviewRevision = 1;
  await expect(page.locator('.preview-frame img')).toHaveCount(12, { timeout: 10000 });
  await expect(page.locator('[data-preview-status]')).toHaveText(language === 'en' ? '12 of 12 ready' : '12 / 12 张已就绪');
  await expect(page.locator('[data-media-action="keep"]')).toHaveCount(0);
  await requestMediaDeletion(page);
  await expect(page.locator('#media-detail .inline-alert')).toContainText(language === 'en' ? 'media and its associated files' : '此媒体及关联文件');
  await page.locator('[data-media-action="cancel-delete"]').click();
  await page.locator('.main-nav [data-view="library"]').click();
  await expect(page.locator('#library')).not.toContainText(language === 'en' ? 'Previews not ready' : '截图尚未就绪');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(f.errors).toEqual([]);
});

for (const width of [320, 390, 1024, 1440]) for (const language of ['en', 'zh-CN']) {
  test(`media details disclose information and safely consolidate actions at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 600 });
    const items = Array.from({ length: 8 }, (_, index) => ({
      id: `member-${index}`, fileName: `feature-${index}.mp4`, groupMemberName: `extras/feature-${index}.mp4`,
      groupId: 'collection', groupName: 'A collection', groupFolder: true,
      contentState: 'ready', previewState: 'pending', decision: 'undecided', deleteState: 'active',
      storageState: 'stored', keepImports: false, locationId: 'library-root', location: 'Downloads',
      catalog: { name: 'Shared title', genres: ['Drama'], summary: 'Secondary introduction', stars: ['An actor'], director: ['A director'] },
    }));
    const f = await fixture(page, { language, url: '/?view=media', mediaLibrary: (route, url) =>
      route.fulfill({ json: url.pathname === '/api/media-library' ? { items } : { status: 'pending', images: [] } }) });
    await page.locator('.media-list-card').first().click();
    const more = page.locator('#media-actions-toggle'), menu = page.locator('#media-actions-menu');
    const members = page.locator('.media-folder-files'), storage = page.locator('.media-file-details');
    const metadata = page.locator('.media-description');
    await expect(more).toHaveCount(1);
    await expect(page.locator('[data-media-action="delete-member"]')).toHaveCount(0);
    await expect(page.locator('#media-detail button.danger:visible')).toHaveCount(0);
    await expect(page.locator('.media-selected-file strong')).toHaveText('extras/feature-0.mp4');
    await expect(members).not.toHaveAttribute('open', '');
    await expect(storage).not.toHaveAttribute('open', '');
    await expect(metadata).not.toHaveAttribute('open', '');
    await expect(page.locator('#media-storage-description')).toBeHidden();
    await expect(page.locator('.media-detail-summary')).toBeHidden();
    await more.click();
    await expect(more).toHaveAttribute('aria-expanded', 'true');
    await expect(menu).toBeVisible();
    await expect(page.locator('[data-media-action="request-delete"]')).toBeFocused();
    const bounds = await menu.boundingBox();
    expect(bounds.x).toBeGreaterThanOrEqual(7);
    expect(bounds.x + bounds.width).toBeLessThanOrEqual(width - 7);
    expect(bounds.y).toBeGreaterThanOrEqual(7);
    expect(bounds.y + bounds.height).toBeLessThanOrEqual(593);
    await page.keyboard.press('End');
    await expect(page.locator('[data-media-action="request-delete-group"]')).toBeFocused();
    await page.keyboard.press('Home');
    await expect(page.locator('[data-media-action="request-delete"]')).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(page.locator('[data-media-action="request-delete-group"]')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(more).toBeFocused();
    await expect(more).toHaveAttribute('aria-expanded', 'false');
    await requestMediaDeletion(page);
    await expect(page.locator('[data-media-action="cancel-delete"]')).toBeFocused();
    await expect(page.locator('.media-delete-confirmation strong')).toHaveText('extras/feature-0.mp4');
    await requestMediaDeletion(page);
    await expect(page.locator('[data-media-action="delete"]')).toBeVisible();
    await requestMediaDeletion(page, 'group');
    await expect(page.locator('.media-delete-confirmation strong')).toHaveText('A collection');
    await expect(page.locator('[data-media-action="delete"]')).toHaveCount(0);
    await requestMediaDeletion(page, 'group');
    await expect(page.locator('[data-media-action="delete-group"]')).toBeVisible();
    await page.locator('[data-media-action="cancel-group-delete"]').click();
    await expect(more).toBeFocused();
    await storage.locator('summary').click();
    await metadata.locator('summary').click();
    await expect(page.locator('.media-detail-summary')).toBeVisible();
    await members.locator('summary').click();
    await page.locator('[data-media-action="select-member"][data-media-target="member-1"]').click();
    await expect(members).toHaveAttribute('open', '');
    await expect(page.locator('.media-selected-file strong')).toHaveText('extras/feature-1.mp4');
    await expect(storage).not.toHaveAttribute('open', '');
    await expect(metadata).not.toHaveAttribute('open', '');
    items[1].storageState = 'error';
    items[1].storageError = 'Disk full';
    await expect(page.locator('.media-storage-details [role="alert"]')).toHaveText('Disk full', { timeout: 10000 });
    await expect(page.locator('.media-storage-details [role="alert"]')).toBeVisible();
    await expect(members).toHaveAttribute('open', '');
    await members.locator('summary').click();
    const polls = () => f.calls.filter(call => call.path === '/api/media-library').length;
    const before = polls();
    await expect.poll(polls, { timeout: 10000 }).toBeGreaterThan(before);
    await expect(members).not.toHaveAttribute('open', '');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await more.click();
    await page.locator('[data-view="movies"]').click();
    await expect(menu).toBeHidden();
    expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
    expect(f.errors).toEqual([]);
  });
}

for (const width of [390, 1440]) for (const language of ['en', 'zh-CN']) {
  test(`folder-based media separates member and whole-folder operations at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    let items = [
      { id: 'one', fileName: 'one.mp4', groupId: 'bundle', groupName: 'Bundle', groupFolder: true },
      { id: 'two', fileName: 'two.flac', groupId: 'bundle', groupName: 'Bundle', groupFolder: true, groupMemberName: 'extras/two.flac', mediaType: 'audio' },
      { id: 'single', fileName: 'single.mp4', groupId: 'standalone', groupName: 'single.mp4' },
    ].map(item => ({ ...item, contentState: 'ready', previewState: item.mediaType === 'audio' ? 'not-applicable' : 'pending',
      decision: item.id === 'one' ? 'kept' : 'undecided', deleteState: 'active', storageState: 'stored', keepImports: false }));
    const mutations = [];
    const f = await fixture(page, {
      language, url: '/?view=media',
      mediaLibrary: (route, url) => {
        if (route.request().method() !== 'GET') {
          mutations.push({ path: url.pathname, scope: url.searchParams.get('scope') });
          const id = url.pathname.split('/')[3], current = items.find(item => item.id === id);
          if (url.pathname.endsWith('/decision')) {
            items.filter(item => item.groupId === current.groupId).forEach(item => { item.decision = 'kept'; item.storageState = 'importing'; });
            return route.fulfill({ json: { decision: 'kept' } });
          }
          items = items.filter(item => url.searchParams.get('scope') === 'group' ? item.groupId !== current.groupId : item.id !== id);
          return route.fulfill({ status: 204 });
        }
        return route.fulfill({ json: url.pathname === '/api/media-library' ? { items } : { status: 'pending', images: [] } });
      },
    });
    await expect(page.locator('.media-list-card')).toHaveCount(2);
    await expect(page.locator('.media-list-card strong').first()).toHaveText('Bundle');
    await page.locator('.media-list-card').first().click();
    await expect(page.locator('.media-members .media-member')).toHaveCount(2);
    await expect(page.locator('[data-media-action="select-member"][data-media-target="two"]')).toHaveText('extras/two.flac');
    await page.locator('#media-filter').fill('extras');
    await expect(page.locator('.media-list-card')).toHaveCount(1);
    await expect(page.locator('.media-members .media-member')).toHaveCount(2);
    await page.locator('#media-filter-clear').click();
    await page.locator('[data-media-action="select-member"][data-media-target="two"]').click();
    await expect(page.locator('.media-detail-header h2')).toHaveText('two.flac');
    await expect(page.locator('.media-list-card')).toHaveCount(2);
    await requestMediaDeletion(page);
    await expect(page.locator('#media-detail .inline-alert')).toContainText(language === 'en' ? 'Other media in this folder will stay' : '文件夹内的其他音视频会保留');
    await page.locator('[data-media-action="cancel-delete"]').click();
    expect(mutations).toHaveLength(0);
    await requestMediaDeletion(page);
    await page.locator('[data-media-action="delete"]').click();
    await expect(page.locator('.media-members .media-member')).toHaveCount(1);
    await expect(page.locator('.media-detail-header h2')).toHaveText('one.mp4');
    await expect(page.locator('[data-media-action="keep-group"]')).toHaveCount(0);
    expect(mutations[0]).toEqual({ path: '/api/media-library/two/delete', scope: 'file' });
    await requestMediaDeletion(page, 'group');
    await expect(page.locator('#media-detail .inline-alert')).toContainText(language === 'en' ? 'images and documents' : '图片和文档');
    await page.locator('[data-media-action="cancel-group-delete"]').click();
    expect(mutations).toHaveLength(1);
    await requestMediaDeletion(page, 'group');
    await page.locator('[data-media-action="delete-group"]').click();
    await expect(page.locator('.media-list-card')).toHaveCount(1);
    await expect(page.locator('.media-detail-header h2')).toHaveText('single.mp4');
    expect(mutations[1]).toEqual({ path: '/api/media-library/one/delete', scope: 'group' });
    await requestMediaDeletion(page);
    await page.locator('[data-media-action="delete"]').click();
    await expect(page.locator('.media-list-card')).toHaveCount(0);
    expect(mutations[2]).toEqual({ path: '/api/media-library/single/delete', scope: 'file' });
    expect(f.calls.filter(call => call.path === '/api/media-library').every(call => call.query.includes('grouped=1'))).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
}

for (const width of [320, 390, 1440]) for (const language of ['en', 'zh-CN']) {
  test(`media search finds names locally and preserves context at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const items = [
      { id: 'film', fileName: 'original.mp4', catalog: { name: 'The Quiet Sea' }, locationId: 'cinema' },
      { id: 'audio', fileName: 'Concert.FLAC', mediaType: 'audio', locationId: 'cinema' },
      { id: 'other', fileName: 'Other.mkv', locationId: 'stored' },
    ].map(item => ({ contentState: 'ready', previewState: 'pending', decision: 'undecided', deleteState: 'active', ...item }));
    const f = await fixture(page, { language, url: '/?view=media',
      mediaLibrary: (route, url) => route.fulfill({ json: url.pathname === '/api/media-library' ?
        { items, locations: [{ id: 'cinema', name: 'Cinema' }, { id: 'stored', name: 'Stored' }] } :
        { status: 'pending', images: [] } }),
    });
    const search = page.getByRole('searchbox', { name: language === 'en' ? 'Search media' : '搜索媒体', exact: true });
    await expect(page.locator('.media-list-card')).toHaveCount(3);
    await search.fill('  QUIET ');
    await expect(page.locator('.media-list-card')).toHaveCount(1);
    await expect(page.locator('#media-count')).toHaveText('1');
    await expect(page.locator('.media-detail-header h2')).toHaveText('The Quiet Sea');
    await search.fill('original.mp4');
    await expect(page.locator('.media-detail-header h2')).toHaveText('The Quiet Sea');
    await search.fill('CONCERT');
    await expect(page.locator('.media-detail-header h2')).toHaveText('Concert.FLAC');
    const before = f.polls();
    await expect.poll(f.polls).toBeGreaterThan(before + 1);
    await expect(search).toHaveValue('CONCERT');
    await expect(page.locator('.media-list-card')).toHaveCount(1);
    await page.locator('#media-location').selectOption('stored');
    await expect(page.locator('.media-list-card')).toHaveCount(0);
    await expect(page.locator('#media-detail-content')).toContainText(language === 'en' ? 'No matching media' : '没有匹配的媒体');
    await page.locator('[data-media-action="clear-search"]').click();
    await expect(search).toBeFocused();
    await expect(search).toHaveValue('');
    await expect(page.locator('#media-location')).toHaveValue('stored');
    await expect(page.locator('.media-detail-header h2')).toHaveText('Other.mkv');
    await page.locator('#media-location').selectOption('');
    await search.fill('nothing matches');
    await page.locator('#media-filter-clear').click();
    await expect(page.locator('.media-list-card')).toHaveCount(3);
    await expect(search).toBeFocused();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
    expect(f.calls.filter(call => call.path === '/api/media-library').every(call => !call.query.includes('q='))).toBe(true);
    expect(f.errors).toEqual([]);
  });
}

for (const language of ['en', 'zh-CN']) test(`file-to-media navigation clears stale location filters and never substitutes another file in ${language}`, async ({ page }) => {
  const wanted = { id: 'wanted', fileName: 'Wanted.mp4', locationId: 'downloads',
    contentState: 'ready', previewState: 'pending', decision: 'undecided', deleteState: 'active' };
  const other = { ...wanted, id: 'other', fileName: 'Other.mp4', locationId: 'other-root' };
  let items = [wanted, other];
  const f = await fixture(page, { language, url: '/?view=media',
    state: { Capabilities: { Library: true } },
    library: route => route.fulfill({ json: { total: 1, items: [{
      Name: wanted.fileName, Path: wanted.fileName, Ready: true,
      Review: { ID: wanted.id, State: 'preparing', Decision: 'undecided' },
    }] } }),
    mediaLibrary: (route, url) => route.fulfill({ json: url.pathname === '/api/media-library' ?
      { items, locations: [{ id: 'downloads', name: 'Downloads' }, { id: 'other-root', name: 'Other location' }] } :
      { status: 'pending', images: [] } }),
  });
  await expect(page.locator('.media-list-card')).toHaveCount(1);
  await page.locator('#media-filter').fill('Other');
  await page.locator('#media-location').selectOption('other-root');
  await expect(page.locator('.media-detail-header h2')).toHaveText(other.fileName);
  async function openFromFiles() {
    await page.locator('.main-nav [data-view="library"]').click();
    await page.locator('#library .file-actions-toggle').click();
    await page.locator('[role="menuitem"][data-action="file-review"]').click();
  }
  await openFromFiles();
  await expect(page.locator('.media-detail-header h2')).toHaveText(wanted.fileName);
  await expect(page.locator('#media-location')).toHaveValue('');
  await expect(page.locator('#media-filter')).toHaveValue('');
  await page.locator('.main-nav [data-view="library"]').click();
  items = [other];
  await page.locator('#library .file-actions-toggle').click();
  await page.locator('[role="menuitem"][data-action="file-review"]').click();
  await expect(page.locator('#media-status')).toHaveAttribute('role', 'alert');
  await expect(page.locator('#media-detail')).toContainText(language === 'en' ? 'Title unavailable' : '作品不可用');
  await expect(page.locator('.media-list-card.active')).toHaveCount(0);
  await expect(page.locator('[data-media-action="play"]')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});



for (const language of ['en', 'zh-CN']) for (const width of [320, 1440]) {

  test(`staged audio plays without video previews or preview requests at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const f = await stagedMediaFixture(page, { language, audio: true });
    await expect(page.locator('#media-storage-description')).toContainText(language === 'en' ? 'Only a confirmed import moves and renames media' : '只有确认入库才会移动和重命名影音');
    await expect(page.locator('.media-import-editor')).toBeVisible();
    await expect(page.locator('#media-preview-content')).toBeHidden();
    await expect(page.locator('.preview-frame, .preview-heading, .preview-error')).toHaveCount(0);
    await page.route('**/api/media-library/staged-media/content*', route => fulfillRange(route, wavFixture(30), 'audio/wav'));
    await page.locator('[data-media-action="play"]').click();
    await expect(page.locator('#player-dialog')).toHaveClass(/audio-only/);
    await expect.poll(() => mediaTech(page).evaluate(media => media.readyState)).toBeGreaterThanOrEqual(2);
    await expect.poll(() => mediaTech(page).evaluate(media => media.currentTime)).toBeGreaterThan(0);
    expect(await page.evaluate(() => document.getElementById('video').vjs10.currentSource().type)).toBe('audio/wav');
    expect((await page.locator('#video').boundingBox()).height).toBeLessThanOrEqual(116);
    await expect(page.locator('#player-caption-upload-option')).toBeHidden();
    await expect(page.locator('[data-media-action="play"]')).toHaveText(language === 'en' ? 'Close player' : '关闭播放器');
    await mediaTech(page).evaluate(media => { media.dataset.identity = 'staged-audio'; });
    const before = f.polls();
    await expect.poll(f.polls).toBeGreaterThan(before);
    await expect(mediaTech(page)).toHaveAttribute('data-identity', 'staged-audio');
    await page.locator('[data-media-action="play"]').click();
    await expect(page.locator('#player-dialog')).toBeHidden();
    await expect(page.locator('.preview-heading, .preview-frame')).toHaveCount(0);
    expect(f.calls.filter(call => call.path.endsWith('/previews') || call.path === '/api/media/prepare')).toHaveLength(0);
    expect(f.calls.filter(call => call.method === 'POST')).toHaveLength(0);
    await page.locator('.main-nav [data-view="library"]').click();
    await expect(page.locator('#library > article')).toHaveCount(0);
    expect(f.errors).toEqual([]);
  });
}

for (const language of ['en', 'zh-CN']) test(`media location filter is optional, local, and preserves selection across polling in ${language}`, async ({ page }) => {
  const locations = [{ id: 'opaque-a', name: 'Cinema' }, { id: 'opaque-b', name: 'Series' }];
  const item = { contentState: 'ready', previewState: 'ready', decision: 'undecided', deleteState: 'active' };
  let response = { locations: locations.slice(0, 1), items: [
    { ...item, id: 'film-a', fileName: 'Film A', locationId: 'opaque-a', location: 'Cinema' },
    { ...item, id: 'film-b', fileName: 'Film B', locationId: 'opaque-b', location: 'Series' },
  ] };
  let failed = false;
  const f = await fixture(page, { language, url: '/?view=media', mediaLibrary: (route, url) => {
    if (url.pathname === '/api/media-library') return route.fulfill(failed ? { status: 503, body: 'Location storage unavailable' } : { json: response });
    return route.fulfill({ json: { status: 'ready', images: [] } });
  } });
  const field = page.locator('#media-location-field'), select = page.locator('#media-location');
  await expect(page.locator('.media-list-card')).toHaveCount(2);
  await expect(field).toBeHidden();
  response.locations = locations;
  await expect(field).toBeVisible();
  await expect(field.getByRole('combobox')).toHaveAccessibleName(language === 'en' ? 'Storage location: All locations' : '存储位置: 所有位置');
  await select.selectOption('opaque-b');
  await expect(page.locator('.media-list-card')).toHaveCount(1);
  await expect(page.locator('.media-list-card')).toHaveAttribute('data-media-id', 'film-b');
  await expect(page.locator('#media-count')).toHaveText('1');
  await page.locator('[data-media-id="film-b"]').click();
  await expect(page.locator('.media-detail-header h2')).toHaveText('Film B');
  await select.selectOption('');
  await expect(page.locator('.media-list-card[aria-pressed="true"]')).toHaveAttribute('data-media-id', 'film-b');
  await select.selectOption('opaque-b');
  const calls = () => f.calls.filter(call => call.path === '/api/media-library').length;
  const before = calls();
  response.locations = [{ ...locations[0] }, { ...locations[1], name: 'Renamed series' }];
  await expect.poll(calls).toBeGreaterThan(before);
  await expect(select).toHaveValue('opaque-b');
  await expect(field.getByRole('combobox')).toContainText('Renamed series');
  failed = true;
  await expect(page.locator('#media-status')).toContainText('Location storage unavailable');
  await expect(select).toHaveValue('opaque-b');
  await expect(page.locator('.media-detail-header h2')).toHaveText('Film B');
  failed = false;
  response.items = [response.items[0]];
  await page.locator('#media-retry').click();
  await expect(page.locator('#media-list')).toBeEmpty();
  await expect(page.locator('#media-detail-content')).toContainText(language === 'en' ? 'No media in this location' : '此位置暂无媒体');
  response.locations = locations.slice(0, 1);
  await expect(field).toBeHidden();
  await expect(select).toHaveValue('');
  await expect(page.locator('.media-detail-header h2')).toHaveText('Film A');
  expect(f.calls.filter(call => call.path === '/api/media-library').every(call => !call.query.includes('location='))).toBe(true);
  expect(f.errors).toEqual([]);
});

test('media location changes ignore stale preview responses and preserve the chosen root across decision filters', async ({ page }) => {
  const item = { contentState: 'ready', previewState: 'running', decision: 'undecided', deleteState: 'active' };
  let release;
  const f = await fixture(page, { url: '/?view=media', mediaLibrary: async (route, url) => {
    if (url.pathname === '/api/media-library') return route.fulfill({ json: {
      locations: [{ id: 'a', name: 'Cinema' }, { id: 'b', name: 'Series' }],
      items: [{ ...item, id: 'a-film', fileName: 'Film A', locationId: 'a' }, { ...item, id: 'b-film', fileName: 'Film B', locationId: 'b' }],
    } });
    if (url.pathname === '/api/media-library/a-film/previews') {
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: { status: 'ready', images: [{ index: 1, url: '/old-preview.jpg' }] } });
    }
    return route.fulfill({ json: { status: 'running', images: [] } });
  } });
  await page.locator('.media-list-card').first().click();
  await expect.poll(() => typeof release).toBe('function');
  await page.locator('#media-location').selectOption('b');
  await expect(page.locator('.media-detail-header h2')).toHaveText('Film B');
  release();
  await expect(page.locator('#media-detail img[src="/old-preview.jpg"]')).toHaveCount(0);
  await page.locator('[data-media-filter="movie"]').click();
  await expect(page.locator('#media-location')).toHaveValue('b');
  await expect(page.locator('.media-list-card')).toHaveCount(1);
  await expect(page.locator('.media-list-card')).toHaveAttribute('data-media-id', 'b-film');
  expect(f.errors).toEqual([]);
});

for (const width of [1440, 390, 320]) for (const language of ['en', 'zh-CN']) {
  test(`review toolbar and enlarged previews fit ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await previewFixture(page, language);
    await expect(page.locator('#media-count')).toHaveText('1');
    await expect(page.locator('.media-detail-header h2')).toHaveCSS('font-weight', '700');
    await expect(page.locator('.media-list-copy small').first()).toHaveCSS('font-weight', '400');
    await expect(page.locator('.media-list-copy strong').first()).toHaveCSS('font-weight', '600');
    for (const button of await page.locator('.media-review-filters button, .media-detail-actions button').all()) {
      await expect(button).toHaveCSS('font-weight', '600');
      await expect(button).toHaveCSS('font-size', '14px');
    }
    await expect(page.locator('#media-status')).toBeHidden();
    await expect(page.locator('.media-detail-summary')).toBeVisible();
    await expect(page.locator('.media-detail-credits').last()).toContainText('Film Director');
    const header = await page.locator('.app-header').boundingBox();
    expect((await page.locator('.media-review-layout').boundingBox()).y - header.y - header.height).toBeLessThan(140);
    await page.locator('.media-description summary').click();
    await expect(page.locator('.media-detail-summary')).toBeHidden();
    await page.locator('.media-description summary').click();
    await expect(page.locator('.media-detail-summary')).toBeVisible();
    await page.locator('.media-description summary').click();
    await page.screenshot({ path: test.info().outputPath(`review-${width}-${language}.png`) });
    const opener = page.locator('[data-preview-index="4"] button');
    await opener.click();
    const viewer = page.locator('.preview-viewer');
    await expect(viewer).toBeVisible();
    await expect(viewer.locator('button').first()).toHaveAccessibleName(language === 'en' ? 'Close preview' : '关闭预览图');
    await expect(viewer.locator('button').first()).toBeFocused();
    await expect(viewer.locator('.preview-viewer-controls span')).toHaveText('4 / 12');
    await expect.poll(() => viewer.locator('img').evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
    const box = await viewer.boundingBox(), imageBox = await viewer.locator('img').boundingBox();
    expect(box.width).toBeLessThanOrEqual(width);
    expect(box.height).toBeLessThanOrEqual(844);
    expect(imageBox.width).toBeGreaterThan(width > 900 ? 900 : 240);
    expect(imageBox.y + imageBox.height).toBeLessThanOrEqual((await viewer.locator('footer').boundingBox()).y);
    expect(await viewer.evaluate(node => node.scrollWidth <= node.clientWidth && node.scrollHeight <= node.clientHeight)).toBe(true);
    await page.screenshot({ path: test.info().outputPath(`preview-${width}-${language}.png`) });
    await page.keyboard.press('ArrowRight');
    await expect(viewer.locator('.preview-viewer-controls span')).toHaveText('12 / 12');
    await expect(viewer.locator('footer button').last()).toBeDisabled();
    await page.keyboard.press('Home');
    await expect(viewer.locator('.preview-viewer-controls span')).toHaveText('1 / 12');
    await expect(viewer.locator('footer button').first()).toBeDisabled();
    await page.keyboard.press('End');
    await page.keyboard.press('ArrowLeft');
    await expect(viewer.locator('.preview-viewer-controls span')).toHaveText('4 / 12');
    await page.keyboard.press('Shift+Tab');
    await expect(viewer.locator('footer button').last()).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(viewer.locator('button').first()).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(viewer).toBeHidden();
    await expect(opener).toBeFocused();
    expect(await page.locator('html').getAttribute('class')).not.toContain('preview-viewer-open');
    await opener.click();
    await expect(viewer).toBeVisible();
    await viewer.locator('button').first().click();
    await expect(opener).toBeFocused();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
}

for (const width of [390, 1440]) for (const language of ['en', 'zh-CN']) {
  test(`preview boundary buttons preserve keyboard navigation at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const f = await previewFixture(page, language);
    await page.locator('[data-preview-index="4"] button').click();
    const viewer = page.locator('.preview-viewer'), previous = viewer.locator('footer button').first(), next = viewer.locator('footer button').last();
    await next.click();
    await expect(next).toBeDisabled();
    await expect(previous).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(viewer.locator('footer [role="status"]')).toHaveText('4 / 12');
    await previous.click();
    await expect(previous).toBeDisabled();
    await expect(next).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(viewer.locator('footer [role="status"]')).toHaveText('4 / 12');
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-preview-index="4"] button')).toBeFocused();
    expect(f.errors).toEqual([]);
  });
}

test('preview viewer preserves selection as frames arrive, supports swipes, and closes on navigation and removal', async ({ page }) => {
  const f = await previewFixture(page);
  const viewer = page.locator('.preview-viewer');
  await page.locator('[data-preview-index="4"] button').click();
  const current = await viewer.locator('img').elementHandle();
  f.preview.indices = [1, 4, 7, 12];
  await expect(page.locator('.preview-open')).toHaveCount(4, { timeout: 10000 });
  await expect(viewer).toBeVisible();
  await expect(viewer.locator('.preview-viewer-controls span')).toHaveText('4 / 12');
  expect(await current.evaluate(image => image === document.querySelector('.preview-viewer img'))).toBe(true);
  const stage = viewer.locator('.preview-viewer-stage');
  await stage.dispatchEvent('pointerdown', { pointerType: 'touch', isPrimary: true, clientX: 200, clientY: 200 });
  await stage.dispatchEvent('pointerup', { pointerType: 'touch', isPrimary: true, clientX: 100, clientY: 210 });
  await expect(viewer.locator('.preview-viewer-controls span')).toHaveText('7 / 12');
  await stage.dispatchEvent('pointerdown', { pointerType: 'touch', isPrimary: true, clientX: 100, clientY: 200 });
  await stage.dispatchEvent('pointerup', { pointerType: 'touch', isPrimary: true, clientX: 200, clientY: 210 });
  await expect(viewer.locator('.preview-viewer-controls span')).toHaveText('4 / 12');
  await page.setViewportSize({ width: 844, height: 390 });
  expect(await viewer.evaluate(node => node.scrollHeight <= node.clientHeight)).toBe(true);
  await page.evaluate(() => document.querySelector('.main-nav [data-view="movies"]').click());
  await expect(viewer).toBeHidden();
  await expect(page.locator('html')).not.toHaveClass(/preview-viewer-open/);
  await page.locator('.main-nav [data-view="library"]').click();
  await page.locator('[data-view="media"]').click();
  await page.locator('[data-preview-index="1"] button').click();
  f.preview.items = [];
  await expect(viewer).toHaveCount(0, { timeout: 10000 });
  await expect(page.locator('#media-count')).toHaveText('0');
  await expect(page.locator('html')).not.toHaveClass(/preview-viewer-open/);
  expect(f.errors).toEqual([]);
});

test('preview viewer reports image failures and retries without losing its selected frame', async ({ page }) => {
  let failed = true;
  const f = await previewFixture(page, 'en', (route, url) => failed && url.pathname.endsWith('/4') ?
    route.fulfill({ status: 503, body: 'Unavailable' }) :
    route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="160" height="90"/>' }));
  await page.locator('[data-preview-index="4"] button').click();
  const viewer = page.locator('.preview-viewer');
  await expect(viewer.getByRole('alert')).toContainText('Preview image could not be loaded.');
  failed = false;
  await viewer.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(viewer.getByRole('alert')).toHaveCount(0);
  await expect.poll(() => viewer.locator('img').evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
  await expect(viewer.locator('.preview-viewer-controls span')).toHaveText('4 / 12');
  await page.keyboard.press('Escape');
  expect(f.errors).toEqual([]);
});

for (const [width, height] of [[1440, 900], [1440, 600], [1440, 420], [2560, 720], [980, 520], [390, 844], [320, 568], [740, 320]]) for (const language of ['en', 'zh-CN']) {
  test(`review playback stays fully visible above the right pane at ${width}x${height} in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    const f = await previewFixture(page, language);
    const original = { ...f.preview.items[0], groupId: 'large-folder', groupName: 'Film collection', groupFolder: true };
    f.preview.items = [original, ...Array.from({ length: 28 }, (_, index) => ({
      ...original, id: `folder-member-${index}`, fileName: `extras/interview-${index}.mp4`, previewState: 'pending',
    }))];
    await expect(page.locator('.media-members .media-member')).toHaveCount(29);
    const wav = wavFixture(60);
    await page.route('**/api/media-library/preview-film/content*', route => fulfillRange(route, wav, 'audio/wav'));
    const play = page.locator('[data-media-action="play"]');
    await play.click();
    await expect.poll(() => mediaTech(page).evaluate(video => video.readyState)).toBeGreaterThanOrEqual(2);
    await page.evaluate(() => {
      window.reviewTech = document.querySelector('#video_html5_api');
      window.reviewPreview = document.querySelector('[data-preview-index="4"] button');
      document.getElementById('video').vjs10.pause();
      document.getElementById('video').vjs10.currentTime(20);
    });
    await expect(page.locator('#media-player-slot #player-dialog')).toBeVisible();
    await expect(page.locator('#media-preview-content')).toBeHidden();
    await expect(page.locator('#library-workspace')).toBeHidden();
    await expect(play).toHaveText(language === 'en' ? 'Previews' : '预览');
    await expect(page.locator('#video')).toBeFocused();
    await expect.poll(async () => {
      const box = await page.locator('#player-dialog').boundingBox();
      return !!box && box.y >= 0 && box.y + box.height <= height;
    }).toBe(true);
    const playerBox = await page.locator('#player-dialog').boundingBox();
    const detailBox = await page.locator('#media-detail').boundingBox();
    await expect(page.locator('#media-list')).toBeHidden();
    expect(playerBox.x).toBeGreaterThanOrEqual(detailBox.x);
    expect(playerBox.x + playerBox.width).toBeLessThanOrEqual(detailBox.x + detailBox.width);
    expect(playerBox.y).toBeGreaterThanOrEqual(0);
    expect(playerBox.y + playerBox.height).toBeLessThanOrEqual(height);
    if (width > 900) {
      expect(playerBox.y).toBeLessThanOrEqual(detailBox.y + 24);
      expect(playerBox.y + playerBox.height).toBeLessThanOrEqual(height);
      await page.evaluate(() => { window.scrollBy(0, 160); });
      await expect.poll(async () => (await page.locator('#player-dialog').boundingBox()).y).toBeGreaterThanOrEqual(0);
    }
    const headingBox = await page.locator('.player-heading').boundingBox();
    const controlsBox = await page.locator('#video .vjs-control-bar').boundingBox();
    expect(headingBox.y + headingBox.height).toBeLessThanOrEqual(controlsBox.y);
    expect(controlsBox.y + controlsBox.height).toBeLessThanOrEqual(Math.min(height, playerBox.y + playerBox.height));
    const before = f.polls();
    await expect.poll(f.polls).toBeGreaterThan(before + 1);
    expect(await page.evaluate(() => window.reviewTech === document.querySelector('#video_html5_api'))).toBe(true);
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(20, 0);
    await page.keyboard.press('ArrowRight');
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(25, 0);
    await expect(mediaTech(page)).toHaveCSS('object-fit', 'contain');
    if (width === 1440 && height === 600) {
      await page.keyboard.press('f');
      await expect(page.locator('#video')).toHaveClass(/vjs-fullscreen/);
      await expect(page.locator('#player-close')).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(page.locator('#video')).not.toHaveClass(/vjs-fullscreen/);
      await expect(page.locator('#player-dialog')).toBeVisible();
      expect((await page.locator('#player-dialog').boundingBox()).y + (await page.locator('#player-dialog').boundingBox()).height).toBeLessThanOrEqual(height);
    }
    await page.screenshot({ path: test.info().outputPath(`review-player-${language}-${width}.png`), animations: 'disabled' });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.keyboard.press('Escape');
    await expect(page.locator('#player-dialog')).toBeHidden();
    await expect(page.locator('#media-preview-content')).toBeVisible();
    await expect(play).toBeFocused();
    expect(await page.evaluate(() => window.reviewPreview === document.querySelector('[data-preview-index="4"] button'))).toBe(true);
    await expect(page.locator('#video')).toHaveCount(1);
    expect(f.errors).toEqual([]);
  });
}

for (const [width, height, language] of [[1440, 520, 'en'], [390, 568, 'zh-CN']]) {
  test(`review playback keeps long recovery messages and controls inside ${width}x${height}`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    const f = await previewFixture(page, language);
    f.state.Media.Available = true;
    const before = f.polls();
    await expect.poll(f.polls).toBeGreaterThan(before);
    await page.route('**/api/media/info?*', route => route.fulfill({
      json: { format: 'mp4', duration: 60, streams: [{ index: 2, type: 'subtitle', codec: 'subrip', language: 'en', browserCaptions: true }] },
    }));
    await page.route('**/api/media/subtitles?*', route => route.fulfill({ status: 503, body: 'Track information temporarily unavailable. '.repeat(100) }));
    await page.route('**/api/media-library/preview-film/content*', route => fulfillRange(route, wavFixture(60), 'audio/wav'));
    await page.evaluate(() => localStorage.setItem('cloud-torrent:track-pref:item:preview-film', JSON.stringify({ subtitle: '2' })));
    await page.locator('[data-media-action="play"]').click();
    await expect.poll(() => mediaTech(page).evaluate(video => video.readyState)).toBeGreaterThanOrEqual(2);
    await expect(page.locator('#player-status')).toContainText('Track information temporarily unavailable.');
    await expect.poll(async () => {
      const panel = await page.locator('#player-dialog').boundingBox();
      return panel.y + panel.height;
    }).toBeLessThanOrEqual(height);
    const panel = await page.locator('#player-dialog').boundingBox();
    const status = await page.locator('#player-status').boundingBox();
    const controls = await page.locator('#video .vjs-control-bar').boundingBox();
    expect(panel.y + panel.height).toBeLessThanOrEqual(height);
    expect(controls.y + controls.height).toBeLessThanOrEqual(status.y);
    expect(await page.locator('#player-status').evaluate(node => node.scrollHeight > node.clientHeight)).toBe(true);
    await page.locator('#player-close').click();
    await expect(page.locator('#media-preview-content')).toBeVisible();
    expect(f.errors).toEqual([]);
  });
}

test('review selection, filters, removal and navigation never leave mismatched playback running', async ({ page }) => {
  const f = await previewFixture(page);
  f.preview.items.push({ ...f.preview.items[0], id: 'second-film', fileName: 'second.mp4' });
  await expect(page.locator('.media-list-card')).toHaveCount(2);
  const wav = wavFixture(60);
  await page.route('**/api/media-library/*/content*', route => fulfillRange(route, wav, 'audio/wav'));
  const play = async () => { if (!(await page.locator('#media-detail').isVisible())) await page.locator('.media-list-card').first().click(); await page.locator('[data-media-action="play"]').click(); };
  const closed = async () => {
    await expect(page.locator('#player-dialog')).toBeHidden();
    await expect(mediaTech(page)).not.toHaveAttribute('src');
    await expect(page.locator('#media-preview-content')).toBeVisible();
  };
  await play();
  await page.locator('[data-media-action="back"]').click();
  await page.locator('[data-media-id="second-film"]').click();
  await closed();
  await play();
  await page.locator('[data-media-filter="movie"]').click();
  await page.locator('[data-media-id="second-film"]').click();
  await closed();
  await play();
  f.preview.items = [f.preview.items[0]];
  await expect(page.locator('.media-list-card')).toHaveCount(1);
  await closed();
  await play();
  await page.locator('.main-nav [data-view="library"]').click();
  await expect(page.locator('#player-dialog')).toBeHidden();
  await expect(page.locator('#library-view')).toBeVisible();
  await expect.poll(() => mediaTech(page).evaluate(video => video.paused)).toBe(true);
  await page.locator('.main-nav [data-view="media"]').click();
  await expect(page.locator('#media-player-slot #player-dialog')).toBeVisible();
  await page.locator('[data-media-action="play"]').click();
  await closed();
  expect(f.errors).toEqual([]);
});

test('review item IDs play and seek native video without FFmpeg or a URL extension', async ({ page }) => {
  const f = await previewFixture(page);
  const wav = wavFixture(60);
  await page.route('**/api/media-library/preview-film/content', route => fulfillRange(route, wav, 'audio/wav'));
  await page.locator('[data-media-action="play"]').click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.readyState)).toBeGreaterThanOrEqual(2);
  expect(await page.evaluate(() => document.getElementById('video').vjs10.currentSource().type)).toBe('video/mp4');
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThan(.1);
  await page.evaluate(() => document.getElementById('video').vjs10.pause());
  const timeline = page.locator('#video .vjs-progress-holder');
  await timeline.hover();
  const box = await timeline.boundingBox();
  await page.mouse.click(box.x + box.width * .6, box.y + box.height / 2);
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(36, 0);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);
  await expect(page.locator('#player-compatible')).toBeHidden();
  expect(f.errors).toEqual([]);
});

test('slow review media inspection does not lock selection or restart closed playback', async ({ page }) => {
  const f = await previewFixture(page);
  f.state.Media = { Available: true };
  f.preview.items.push({ ...f.preview.items[0], id: 'other-film' });
  const before = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(before + 1);
  await expect(page.locator('.media-list-card')).toHaveCount(2);
  let release;
  await page.route('**/api/media/info*', async route => {
    await new Promise(resolve => { release = resolve; });
    await route.fulfill({ json: { duration: 60, streams: [] } });
  });
  await page.route('**/api/media-library/preview-film/content*', route => fulfillRange(route, wavFixture(60), 'audio/wav'));
  await page.locator('[data-media-action="play"]').click();
  await expect.poll(() => typeof release).toBe('function');
  await expect(page.locator('[data-media-action="back"]')).toBeEnabled();
  await page.locator('[data-media-action="back"]').click();
  await page.locator('[data-media-id="other-film"]').click();
  await expect(page.locator('#player-dialog')).toBeHidden();
  release();
  const after = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(after);
  await expect(page.locator('#player-dialog')).toBeHidden();
  await expect(mediaTech(page)).not.toHaveAttribute('src');
  expect(f.errors).toEqual([]);
});
test('compact review status keeps failures and discovery warnings visible until recovery', async ({ page }) => {
  const f = await previewFixture(page);
  f.preview.warning = 'Discovery needs attention';
  await page.locator('[data-media-filter="all"]').click();
  await expect(page.locator('#media-status')).toBeVisible();
  await expect(page.locator('#media-status')).toHaveAttribute('role', 'alert');
  await expect(page.locator('#media-status')).toContainText('Discovery needs attention');
  f.preview.fail = true;
  await page.locator('[data-media-filter="movie"]').click();
  await expect(page.locator('#media-status')).toContainText('Library unavailable');
  await expect(page.locator('.media-list-card')).toHaveCount(1);
  f.preview.fail = false; f.preview.warning = '';
  await page.locator('[data-media-filter="all"]').click();
  await expect(page.locator('#media-status')).toBeHidden();
  expect(f.errors).toEqual([]);
});

test('video filters show loading immediately and restore the last valid view on failure', async ({ page }) => {
  const f = await previewFixture(page);
  await page.locator('[data-media-action="back"]').click();
  let release, fail = true;
  await page.route('**/api/media-library?*', async route => {
    if (fail) {
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ status: 503, body: 'Temporarily unavailable' });
    }
    return route.fulfill({ json: { items: [{ ...f.preview.items[0], id: 'kept-video', decision: 'kept' }] } });
  });
  const kept = page.locator('[data-media-filter="movie"]');
  await kept.click();
  await expect(kept).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('#media-status')).toContainText('Loading your library');
  await expect(page.locator('#media-list')).toBeHidden();
  await expect(page.locator('#media-detail')).toBeHidden();
  await expect.poll(() => typeof release).toBe('function');
  release();
  await expect(page.locator('#media-status')).toContainText('Temporarily unavailable');
  await expect(page.locator('[data-media-filter="all"]')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.media-list-card')).toBeVisible();
  await expect(page.locator('.media-list-card')).toHaveAttribute('aria-pressed', 'false');
  const before = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(before + 1);
  await expect(page.locator('#media-retry')).toBeVisible();
  await expect(page.locator('#media-status')).toContainText('Temporarily unavailable');
  fail = false;
  await page.locator('#media-retry').click();
  await expect(kept).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.media-list-card')).toHaveAttribute('data-media-id', 'kept-video');
  await expect(page.locator('#media-retry')).toBeHidden();
  expect(f.errors).toEqual([]);
});

test('initial video load failures never claim that review is complete', async ({ page }) => {
  let fail = true, release;
  const f = await fixture(page, { url: '/?view=media', mediaLibrary: async route => {
    if (fail) await new Promise(resolve => { release = resolve; });
    return route.fulfill(fail ? { status: 503, body: 'Offline' } : { json: { items: [] } });
  } });
  await expect(page.locator('.media-review').getByText('Loading your library…', { exact: true })).toHaveCount(1);
  await expect(page.locator('#media-list')).toHaveAttribute('aria-busy', 'true');
  await expect(page.locator('#media-detail')).not.toContainText('Nothing to review');
  await expect.poll(() => typeof release).toBe('function');
  release();
  await expect(page.locator('#media-status')).toHaveAttribute('role', 'alert');
  await expect(page.locator('#media-detail')).toContainText('Could not load media');
  await expect(page.locator('#media-detail')).not.toContainText('Nothing to review');
  fail = false;
  await page.locator('#media-retry').click();
  await expect(page.locator('#media-status')).toBeHidden();
  await expect(page.locator('#media-detail')).toContainText('No media here yet');
  expect(f.errors).toEqual([]);
});

test('preview request failures retain frames and offer an inline GET retry', async ({ page }) => {
  const f = await previewFixture(page);
  let fail = true;
  const methods = [];
  await page.route('**/api/media-library/preview-film/previews', route => {
    methods.push(route.request().method());
    return route.fulfill(fail ? { status: 503, body: 'Preview service offline' } : { json: {
      status: 'ready', images: [{ index: 1, url: '/api/media-library/preview-film/previews/1' }],
    } });
  });
  await expect(page.locator('.preview-error')).toContainText('Preview service offline', { timeout: 10000 });
  await expect(page.locator('.preview-open')).toHaveCount(3);
  await expect(page.locator('#notice')).toBeHidden();
  fail = false;
  await page.locator('[data-media-action="reload-previews"]').click();
  await expect(page.locator('.preview-error')).toHaveCount(0);
  await expect(page.locator('.preview-open')).toHaveCount(3);
  expect(methods.length).toBeGreaterThanOrEqual(2);
  expect(methods.every(method => method === 'GET')).toBe(true);
  expect(f.errors).toEqual([]);
});

test('slow preview requests survive background Library refreshes without being restarted', async ({ page }) => {
  const f = await previewFixture(page);
  let release, requests = 0;
  await page.route('**/api/media-library/preview-film/previews', async route => {
    requests++;
    await new Promise(resolve => { release = resolve; });
    return route.fulfill({ json: { status: 'ready', images: [{ index: 7, url: '/api/media-library/preview-film/previews/7' }] } });
  });
  await expect.poll(() => requests, { timeout: 10000 }).toBe(1);
  const listCalls = () => f.calls.filter(call => call.path === '/api/media-library').length;
  const before = listCalls();
  await expect.poll(listCalls, { timeout: 10000 }).toBeGreaterThan(before + 1);
  expect(requests).toBe(1);
  release();
  await expect(page.locator('[data-preview-index="7"] button')).toBeVisible();
  await expect(page.locator('.preview-open')).toHaveCount(4);
  expect(f.errors).toEqual([]);
});

test('search loading and errors are exposed without leaving a busy result region', async ({ page }) => {
  let release, fail = true;
  const f = await fixture(page, { url: '/?view=discover', search: async route => {
    if (fail) await new Promise(resolve => { release = resolve; });
    return route.fulfill(fail ? { status: 503, body: 'Provider offline' } : { json: { results: [], more: false } });
  } });
  await page.locator('#search-query').fill('example');
  await page.locator('#search-submit').click();
  await expect(page.locator('#search-results')).toHaveAttribute('aria-busy', 'true');
  await expect.poll(() => typeof release).toBe('function');
  release();
  await expect(page.locator('#search-status')).toHaveAttribute('role', 'alert');
  await expect(page.locator('#search-status')).toContainText('Provider offline');
  await expect(page.locator('#search-results')).toHaveAttribute('aria-busy', 'false');
  fail = false;
  await page.locator('#search-submit').click();
  await expect(page.locator('#search-status')).toHaveAttribute('role', 'status');
  await expect(page.locator('#search-results')).toHaveAttribute('aria-busy', 'false');
  expect(f.errors).toEqual([]);
});

test('broken preview thumbnails have a readable fallback and retry in the viewer', async ({ page }) => {
  let fail = true;
  const f = await previewFixture(page, 'en', (route, url) => fail && url.pathname.endsWith('/4') ?
    route.fulfill({ status: 503 }) :
    route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="160" height="90"/>' }));
  await expect(page.locator('[data-preview-index="4"] .preview-thumbnail-error')).toHaveText('Preview unavailableOpen to retry');
  fail = false;
  await page.locator('[data-preview-index="4"] button').click();
  await expect.poll(() => page.locator('.preview-viewer img').evaluate(img => img.complete && img.naturalWidth > 0)).toBe(true);
  expect(f.errors).toEqual([]);
});

test('Library shows only one loading message and no play badge on unfinished files', async ({ page }) => {
  let release;
  const f = await fixture(page, { url: '/?view=library', state: { Capabilities: { Library: true }, Downloads: null },
    library: async route => {
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: { path: '', items: [{ Name: 'unfinished.mkv', Path: 'unfinished.mkv', Size: 100, Ready: false }], total: 1 } });
    } });
  await expect(page.locator('#library-view').getByText('Loading files…', { exact: true })).toHaveCount(1);
  await expect(page.locator('#library')).toHaveAttribute('aria-busy', 'true');
  await expect.poll(() => typeof release).toBe('function');
  release();
  await expect(page.locator('#library')).toHaveAttribute('aria-busy', 'false');
  await expect(page.locator('.library-readiness')).toHaveText('Downloading or verifying');
  await expect(page.locator('.library-play-indicator')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});

test('notifications expire, replace old timers, and pause while hovered or keyboard focused', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const f = await fixture(page);
  await page.clock.install({ time: new Date('2026-01-01T00:00:00Z') });
  await page.clock.pauseAt(new Date('2026-01-01T00:01:00Z'));
  const notice = page.locator('#notice');
  const notify = text => page.evaluate(message =>
    document.dispatchEvent(new CustomEvent('player-notice', { detail: message })), text);
  await notify('First notification');
  await page.clock.runFor(4000);
  await expect(notice).toBeVisible();
  await notify('Second notification');
  await page.clock.runFor(1100);
  await expect(notice).toBeVisible();
  await expect(notice).toContainText('Second notification');
  await notice.hover();
  await page.clock.runFor(10000);
  await expect(notice).toBeVisible();
  await notice.locator('button').focus();
  await page.mouse.move(0, 0);
  await page.clock.runFor(10000);
  await expect(notice).toBeVisible();
  await page.locator('#instance-title').focus();
  await page.clock.runFor(3800);
  await expect(notice).toBeVisible();
  await page.clock.runFor(200);
  await expect(notice).toBeHidden();
  await notify('Manual dismissal');
  await notice.locator('button').click();
  await expect(notice).toBeHidden();
  await page.mouse.move(0, 0);
  await page.locator('#instance-title').focus();
  await notify('Fresh notification');
  await page.clock.runFor(5001);
  await expect(notice).toBeHidden();
  await notify('Background notification');
  await page.clock.runFor(2000);
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.clock.runFor(10000);
  await expect(notice).toBeVisible();
  await page.evaluate(() => {
    delete document.hidden;
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.clock.runFor(2900);
  await expect(notice).toBeVisible();
  await page.clock.runFor(200);
  await expect(notice).toBeHidden();
  expect(f.errors).toEqual([]);
});

test('error notifications last longer without dismissing inline errors or health warnings', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const f = await fixture(page, {
    state: { Health: { Status: 'degraded', Warnings: ['Persistent storage warning'] } },
    mutation: route => route.fulfill({ status: 503, body: 'Storage is temporarily unavailable' }),
  });
  await page.clock.install({ time: new Date('2026-01-01T00:00:00Z') });
  await page.clock.pauseAt(new Date('2026-01-01T00:01:00Z'));
  await page.locator('#settings-button').click();
  await page.locator('#config-directory').fill('./downloads-err');
  await page.getByRole('button', { name: 'Save settings' }).click();
  const notice = page.locator('#notice');
  await expect(notice).toHaveAttribute('role', 'alert');
  await expect(notice).toContainText('Storage is temporarily unavailable');
  await expect(page.locator('#settings-dialog .dialog-error')).toBeVisible();
  await page.clock.runFor(5001);
  await expect(notice).toBeVisible();
  await page.clock.runFor(5000);
  await expect(notice).toBeHidden();
  await expect(page.locator('#settings-dialog .dialog-error')).toBeVisible();
  await expect(page.locator('#health-warning')).toBeVisible();
  expect(f.errors).toEqual([]);
});

for (const width of [1440, 390]) test(`video review preserves order and advances to neighbors after deletion at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  let items = Array.from({ length: 24 }, (_, index) => ({
    id: `video-${index}`, fileName: `Video ${String(index).padStart(2, '0')}.mp4`,
    contentState: 'ready', previewState: 'pending', previewCount: 0,
    decision: 'undecided', deleteState: 'active',
  }));
  const f = await fixture(page, { url: '/?view=media', mediaLibrary: (route, url) => {
    if (url.pathname === '/api/media-library') return route.fulfill({ json: {
      items: items.filter(item => url.searchParams.get('decision') !== 'pending' || item.decision === 'undecided'),
    } });
    const id = url.pathname.split('/')[3];
    if (url.pathname.endsWith('/delete')) {
      items = items.filter(item => item.id !== id);
      return route.fulfill({ status: 204 });
    }
    if (url.pathname.endsWith('/decision')) {
      items.find(item => item.id === id).decision = 'kept';
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: { status: 'pending', images: [] } });
  } });
  const cards = page.locator('.media-list-card');
  const order = () => cards.evaluateAll(nodes => nodes.map(node => node.dataset.mediaId));
  await expect(cards).toHaveCount(24);
  await page.locator('[data-media-id="video-18"]').click();
  await page.locator('#media-list').evaluate(list => {
    window.listScroll = { top: list.scrollTop, left: list.scrollLeft };
    window.selectedCard = list.querySelector('[data-media-id="video-18"]');
  });
  items[0].previewState = 'ready';
  const libraryPolls = () => f.calls.filter(call => call.path === '/api/media-library').length;
  const before = libraryPolls();
  await expect.poll(libraryPolls, { timeout: 10000 }).toBeGreaterThan(before + 1);
  expect(await order()).toEqual(items.map(item => item.id));
  expect(await page.locator('#media-list').evaluate(list => ({
    same: window.selectedCard === list.querySelector('[data-media-id="video-18"]'),
    scroll: Math.abs(list.scrollTop - window.listScroll.top) + Math.abs(list.scrollLeft - window.listScroll.left),
  }))).toEqual({ same: true, scroll: 0 });
  const remove = async expected => {
    await requestMediaDeletion(page);
    await page.locator('[data-media-action="delete"]').click();
    await expect(page.locator('.media-list-card[aria-pressed="true"]')).toHaveAttribute('data-media-id', expected);
    expect(await order()).toEqual(items.filter(item => item.decision === 'undecided').map(item => item.id));
  };
  await remove('video-19');
  await remove('video-20');
  await page.locator('[data-media-action="back"]').click();
  await page.locator('[data-media-id="video-23"]').click();
  await remove('video-22');
  await page.locator('[data-media-action="back"]').click();
  await page.locator('[data-media-id="video-0"]').click();
  await remove('video-1');
  await page.reload();
  await expect(cards).toHaveCount(items.filter(item => item.decision === 'undecided').length);
  expect(await order()).toEqual(items.filter(item => item.decision === 'undecided').map(item => item.id));
  expect(f.errors).toEqual([]);
});

for (const width of [1440, 390]) test(`video list artwork falls back without shifting rows during wheel scrolling at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const image = '<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="900"><rect width="1600" height="900" fill="#30405a"/></svg>';
  let releasePoster;
  const posterGate = new Promise(resolve => { releasePoster = resolve; });
  let brokenPosterRequests = 0;
  const items = Array.from({ length: 48 }, (_, index) => ({
    id: `art-${index}`, fileName: `Video ${index}.mp4`, contentState: 'ready',
    previewState: 'running', previewCount: index < 3 ? 1 : 0, decision: 'undecided', deleteState: 'active',
    previewThumbnail: index < 3 ? `/api/media-library/art-${index}/previews/4` : undefined,
    catalog: index < 2 ? { poster: `/api/movies/poster?id=${index === 0 ? 'film' : 'broken'}&kind=movie` } : undefined,
  }));
  let listPolls = 0;
  const f = await fixture(page, { url: '/?view=library', mediaLibrary: (route, url) => {
    if (url.pathname === '/api/media-library') {
      listPolls++;
      return route.fulfill({ json: { items } });
    }
    if (url.pathname.includes('/previews/')) return url.pathname.includes('/art-4/') ?
      route.fulfill({ status: 404 }) : route.fulfill({ contentType: 'image/svg+xml', body: image });
    return route.fulfill({ json: { status: 'running', images: [] } });
  } });
  await page.route('**/api/movies/poster?*', async route => {
    if (route.request().url().includes('id=broken')) {
      brokenPosterRequests++;
      return route.fulfill({ status: 404 });
    }
    await posterGate;
    return route.fulfill({ contentType: 'image/svg+xml', body: image });
  });
  await page.locator('[data-view="media"]').click();
  const cards = page.locator('.media-list-card');
  await expect(cards).toHaveCount(48);
  const rowSizes = () => cards.evaluateAll(nodes => nodes.map(node => ({
    id: node.dataset.mediaId, width: node.offsetWidth, height: node.offsetHeight,
  })));
  expect(await cards.evaluateAll(nodes => nodes.every(card => {
    const bounds = card.getBoundingClientRect(), poster = card.querySelector('.media-list-poster').getBoundingClientRect();
    return Math.abs(poster.height - poster.width * 1.5) <= 1 && poster.bottom <= bounds.bottom + 1 &&
      card.querySelector('.media-list-copy').getBoundingClientRect().bottom <= bounds.bottom + 1;
  }))).toBe(true);
  const before = await rowSizes();
  releasePoster();
  for (let index = 0; index < 3; index++) {
    const card = cards.nth(index);
    await card.scrollIntoViewIfNeeded();
    const artwork = card.locator('img');
    await expect(artwork).toHaveAttribute('src', index === 0 ? items[0].catalog.poster : items[index].previewThumbnail);
    await expect.poll(() => artwork.evaluate(img => img.complete && img.naturalWidth > 0)).toBe(true);
  }
  expect(await rowSizes()).toEqual(before);
  await expect(cards.nth(3).locator('.media-list-placeholder')).toBeVisible();
  // A later polling response adds a preview without remounting or resizing the row.
  items[3].previewThumbnail = '/api/media-library/art-3/previews/7';
  items[4].previewThumbnail = '/api/media-library/art-4/previews/1';
  await cards.nth(3).scrollIntoViewIfNeeded();
  await expect(cards.nth(3).locator('img')).toHaveAttribute('src', items[3].previewThumbnail);
  await expect.poll(() => cards.nth(3).locator('img').evaluate(img => img.complete && img.naturalWidth > 0)).toBe(true);
  await cards.nth(4).scrollIntoViewIfNeeded();
  await expect(cards.nth(4).locator('.media-list-placeholder')).toHaveAttribute('data-tooltip', 'Preview unavailable');
  await cards.nth(12).scrollIntoViewIfNeeded();
  await page.evaluate(() => scrollTo(0, 0));
  await cards.first().hover();
  const scrollPosition = () => page.evaluate(() => scrollY);
  const scrollBefore = await scrollPosition();
  const available = await page.evaluate(() => document.documentElement.scrollHeight - innerHeight - scrollY);
  expect(available).toBeGreaterThan(300);
  await page.mouse.wheel(0, 300);
  await expect.poll(scrollPosition).toBeGreaterThanOrEqual(scrollBefore + 299);
  const pollsBefore = listPolls;
  await page.locator('#media-list').evaluate(list => {
    window.artScroll = { top: window.scrollY, left: window.scrollX };
    window.artCard = list.querySelector('[data-media-id="art-12"]');
  });
  await expect.poll(() => listPolls, { timeout: 10000 }).toBeGreaterThan(pollsBefore + 1);
  expect(await rowSizes()).toEqual(before);
  expect(await page.locator('#media-list').evaluate(list => ({
    same: window.artCard === list.querySelector('[data-media-id="art-12"]'),
    scroll: Math.abs(window.scrollY - window.artScroll.top) + Math.abs(window.scrollX - window.artScroll.left),
  }))).toEqual({ same: true, scroll: 0 });
  await expect(cards.nth(12)).toHaveAttribute('aria-pressed', 'false');
  expect(brokenPosterRequests).toBe(1);
  expect(f.calls.some(call => call.path === '/api/media-library/art-0/previews/4')).toBe(false);
  expect(f.errors).toEqual([]);
});

for (const mobile of [false, true]) test(`stored media previews, plays and safely confirms deletion (${mobile ? 'mobile' : 'desktop'})`, async ({ page }) => {
  if (mobile) await page.setViewportSize({ width: 390, height: 844 });
  const item = {
    id: 'media-1', fileName: 'new-film.mkv', size: 2147483648,
    contentState: 'ready', previewState: 'running', previewCount: 2,
    decision: 'undecided', deleteState: 'active',
    catalog: {
      id: 'tt1234567', kind: 'movie', name: 'New Film', year: 2026,
      rating: 7.8, runtime: 108, genres: ['Drama', 'Mystery'],
      summary: 'A newly released mystery.', stars: ['First Star'], director: ['Film Director'],
    },
  };
  let deleted = false;
  const f = await fixture(page, {
    media: true,
    mediaLibrary: (route, url) => {
      if (url.pathname === '/api/media-library') {
        return route.fulfill({ json: { items: deleted ? [] : [item] } });
      }
      if (url.pathname.endsWith('/previews')) {
        return route.fulfill({ json: {
          status: 'running',
          images: [
            { index: 1, url: '/api/media-library/media-1/previews/1' },
            { index: 2, url: '/api/media-library/media-1/previews/2' },
          ],
        } });
      }
      if (url.pathname.endsWith('/decision')) {
        item.decision = 'kept';
        return route.fulfill({ json: { decision: 'kept' } });
      }
      if (url.pathname.endsWith('/delete')) {
        deleted = true;
        return route.fulfill({ status: 204 });
      }
      if (url.pathname.endsWith('/content')) return route.fulfill({ contentType: 'video/mp4', body: '' });
      return route.fulfill({ contentType: 'image/webp', body: '' });
    },
  });
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.getByRole('button', { name: 'Media library', exact: true }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media-library').length).toBeGreaterThan(0);
  await expect(page.locator('.media-list-card')).toContainText('New Film');
  await page.locator('.media-list-card').click();
  await expect(page.locator('.preview-frame')).toHaveCount(12);
  await expect(page.locator('.preview-frame img')).toHaveCount(2);
  await expect(page.locator('#media-detail')).toContainText('Film Director');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.locator('[data-media-action="play"]').focus();
  await page.evaluate(() => { window.originalPreview = document.querySelector('.preview-frame img'); });
  const reads = f.calls.filter(call => call.path === '/api/media-library').length;
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media-library').length).toBeGreaterThan(reads);
  await expect(page.locator('[data-media-action="play"]')).toBeFocused();
  expect(await page.evaluate(() => window.originalPreview === document.querySelector('.preview-frame img'))).toBe(true);
  await page.locator('[data-media-action="play"]').click();
  await expect(page.locator('#player-dialog')).toBeVisible();
  expect(f.calls.some(call => call.path === '/api/media/info' && call.query === '?itemId=media-1')).toBe(true);
  if (mobile) await page.locator('#player-close').click();
  expect(f.calls.some(call => call.path.endsWith('/decision'))).toBe(false);
  await requestMediaDeletion(page);
  await expect(page.getByRole('button', { name: 'Delete permanently', exact: true })).toBeVisible();
  await page.locator('[data-media-action="cancel-delete"]').click();
  await expect(page.getByRole('button', { name: 'Delete permanently', exact: true })).toHaveCount(0);
  expect(f.calls.some(call => call.path.endsWith('/delete'))).toBe(false);
  await requestMediaDeletion(page);
  await page.getByRole('button', { name: 'Delete permanently', exact: true }).click();
  await expect(page.locator('.media-list-card')).toHaveCount(0);
  expect(f.calls.some(call => call.path.endsWith('/delete') && call.method === 'DELETE')).toBe(true);
  await page.getByRole('button', { name: 'Open Downloads', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Downloads', exact: true })).toHaveAttribute('aria-current', 'page');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(f.errors).toEqual([]);
});
test('media library ignores stale filters and locks actions during slow mutations', async ({ page }) => {
  let releaseList, releaseDeletion, first = true, deleted = false;
  const item = { id: 'stored', fileName: 'film.mp4', contentState: 'ready', previewState: 'ready',
    decision: 'kept', deleteState: 'active', catalog: { name: 'Stored film' } };
  const f = await fixture(page, { mediaLibrary: async (route, url) => {
    if (url.pathname === '/api/media-library') {
      if (first) { first = false; await new Promise(resolve => { releaseList = resolve; }); return route.fulfill({ json: { items: [] } }); }
      return route.fulfill({ json: { items: deleted ? [] : [item] } });
    }
    if (url.pathname.endsWith('/delete')) {
      await new Promise(resolve => { releaseDeletion = resolve; });
      deleted = true; return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: { status: 'ready', images: [] } });
  } });
  await page.locator('.main-nav [data-view="media"]').click();
  await expect.poll(() => typeof releaseList).toBe('function');
  await page.locator('[data-media-filter="movie"]').click();
  await expect(page.locator('.media-list-card')).toContainText('Stored film');
  releaseList();
  await page.locator('.media-list-card').click();
  await requestMediaDeletion(page);
  await page.locator('[data-media-action="delete"]').click();
  await expect.poll(() => typeof releaseDeletion).toBe('function');
  await page.waitForTimeout(3300);
  await expect(page.locator('[data-media-action="delete"]')).toBeDisabled();
  await expect(page.locator('[data-media-action="request-delete"]')).toBeDisabled();
  await expect(page.locator('[data-media-filter="all"]')).toBeDisabled();
  expect(f.calls.filter(call => call.path.endsWith('/delete'))).toHaveLength(1);
  releaseDeletion();
  await expect(page.locator('.media-list-card')).toHaveCount(0);
  await expect(page.locator('[data-media-filter="all"]')).toBeEnabled();
  expect(f.errors).toEqual([]);
});
for (const action of ['retry', 'delete']) test(`Videos recovers and reconciles a stalled ${action} without replaying it`, async ({ page }) => {
  await page.addInitScript(() => {
    const timeout = AbortSignal.timeout.bind(AbortSignal);
    AbortSignal.timeout = milliseconds => timeout(milliseconds === 60000 ? 600 : milliseconds);
  });
  let releaseMutation, releaseList, mutated = false;
  let items = [{
    id: 'stalled', fileName: 'film.mp4', contentState: 'ready', previewState: 'error',
    decision: 'undecided', deleteState: 'active',
  }];
  const f = await fixture(page, { url: '/?view=media', mediaLibrary: async (route, url) => {
    if (url.pathname === '/api/media-library') {
      if (mutated && !releaseList) await new Promise(resolve => { releaseList = resolve; });
      return route.fulfill({ json: { items } });
    }
    if (route.request().method() !== 'GET') {
      mutated = true;
      if (action === 'retry') items[0].previewState = 'running';
      else items = [];
      await new Promise(resolve => { releaseMutation = resolve; });
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: { status: items[0]?.previewState || 'ready', error: 'Preview generation failed', images: [] } });
  } });
  await page.locator('.media-list-card').click();
  if (action === 'delete') await requestMediaDeletion(page);
  await page.locator(`[data-media-action="${action}"]`).click();
  await expect.poll(() => !!releaseMutation).toBe(true);
  await expect(page.locator('#notice')).toContainText('request timed out');
  await expect.poll(() => !!releaseList).toBe(true);
  await expect(page.locator('[data-media-filter="all"]')).toBeDisabled();
  releaseList();
  await expect(page.locator('[data-media-filter="all"]')).toBeEnabled();
  if (action === 'retry') await expect(page.locator('[data-media-action="retry"]')).toHaveCount(0);
  if (action === 'delete') await expect(page.locator('.media-list-card')).toHaveCount(0);
  expect(f.calls.filter(call => call.path.startsWith('/api/media-library/') && call.method !== 'GET')).toHaveLength(1);
  releaseMutation();
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) test(`media retry keeps stale mutations locked until a valid snapshot arrives in ${language}`, async ({ page }) => {
  const f = await previewFixture(page, language);
  await page.route('**/api/media-library/preview-film/previews', route =>
    route.fulfill({ json: { status: 'error', error: 'Preview generation failed', images: [] } }));
  await expect(page.locator('[data-media-action="retry"]')).toBeVisible();
  let recovering = false, release;
  await page.route('**/api/media-library?*', async route => {
    if (recovering) await new Promise(resolve => { release = resolve; });
    return route.fulfill(recovering ? { json: { items: null } } : { status: 503, body: 'Library offline' });
  });
  const actions = ['request-delete', 'retry'].map(action => page.locator(`[data-media-action="${action}"]`));
  await expect(page.locator('#media-status')).toContainText('Library offline', { timeout: 10000 });
  for (const action of actions) await expect(action).toBeDisabled();
  recovering = true;
  await page.locator('#media-retry').click();
  await expect.poll(() => typeof release).toBe('function');
  await expect(page.locator('#media-list')).toHaveAttribute('aria-busy', 'true');
  for (const action of actions) {
    await expect(action).toBeDisabled();
    await action.dispatchEvent('click');
  }
  await expect(page.locator('[data-media-action="play"]')).toBeEnabled();
  await expect(page.locator('.preview-open')).toHaveCount(3);
  release();
  await expect(page.locator('#media-status')).toContainText(language === 'en' ? 'Invalid media library response.' : '媒体库响应无效。');
  for (const action of actions) await expect(action).toBeDisabled();
  let acceptSnapshot;
  await page.route('**/api/media-library?*', async route => {
    await new Promise(resolve => { acceptSnapshot = resolve; });
    return route.fulfill({ json: { items: f.preview.items } });
  });
  await page.locator('#media-retry').click();
  await expect.poll(() => typeof acceptSnapshot).toBe('function');
  for (const action of actions) await expect(action).toBeDisabled();
  acceptSnapshot();
  await expect(page.locator('#media-status')).toBeHidden();
  for (const action of actions) await expect(action).toBeEnabled();
  expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});

test('Videos keeps mutations disabled when reconciliation fails but allows explicit recovery', async ({ page }) => {
  await page.addInitScript(() => {
    const timeout = AbortSignal.timeout.bind(AbortSignal);
    AbortSignal.timeout = milliseconds => timeout(milliseconds === 60000 ? 600 : milliseconds);
  });
  let release, failList = false, recovering = false;
  const recoveries = [];
  const item = { id: 'film', fileName: 'film.mp4', contentState: 'ready', previewState: 'error', decision: 'undecided', deleteState: 'active' };
  const f = await fixture(page, { url: '/?view=media', mediaLibrary: async (route, url) => {
    if (url.pathname === '/api/media-library') {
      if (recovering) await new Promise(resolve => { recoveries.push(resolve); });
      return route.fulfill(failList ?
        { status: 503, body: 'Storage unavailable' } : { json: { items: [item] } });
    }
    if (url.pathname.endsWith('/previews') && route.request().method() === 'POST') {
      failList = true;
      item.previewState = 'running';
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: { status: item.previewState, error: 'Preview generation failed', images: [] } });
  } });
  await page.locator('.media-list-card').click();
  await page.locator('[data-media-action="retry"]').click();
  await expect(page.locator('#media-status')).toContainText('Storage unavailable');
  await expect(page.locator('[data-media-filter="all"]')).toBeEnabled();
  await expect(page.locator('[data-media-action="retry"]')).toBeDisabled();
  await expect(page.locator('[data-media-action="request-delete"]')).toBeDisabled();
  failList = false;
  recovering = true;
  await page.locator('#media-retry').click();
  await expect.poll(() => recoveries.length).toBeGreaterThan(0);
  await expect(page.locator('[data-media-action="retry"]')).toBeDisabled();
  recovering = false;
  for (const resume of recoveries) resume();
  await expect(page.locator('[data-media-action="retry"]')).toHaveCount(0);
  release();
  expect(f.errors).toEqual([]);
});

for (const kind of ['base32', 'v2', 'hybrid', 'url']) test(`search can re-add a removed ${kind} torrent without unlocking unrelated magnets`, async ({ page }) => {
  const v1 = '1111111111111111111111111111111111111111', v2 = '2'.repeat(64);
  const hash = kind === 'v2' ? v2 : v1, otherHash = '3333333333333333333333333333333333333333';
  const source = kind === 'base32' ? 'magnet:?xt=urn:btih:CEIRCEIRCEIRCEIRCEIRCEIRCEIRCEIR' :
    kind === 'v2' ? `magnet:?xt=urn:btmh:1220${v2}` :
    kind === 'hybrid' ? `magnet:?xt=urn:btih:${v1}&xt=urn:btmh:1220${v2}` :
    'https://example.test/release.torrent';
  const other = `magnet:?xt=urn:btih:${otherHash}`;
  const f = await fixture(page, {
    search: { results: [
      { name: 'Removable result', [kind === 'url' ? 'torrent' : 'magnet']: source, provider: 'Archive' },
      { name: 'Retained result', magnet: other, provider: 'Archive' },
    ], more: false },
    mutation: (route, url, state) => {
      const body = route.request().postData();
      if (url.pathname === '/api/torrent') delete state.Torrents[body.replace(/^(delete|purge):/, '')];
      else {
        const id = body === other ? otherHash : hash;
        state.Torrents[id] = { InfoHash: id, Name: id === hash ? 'Removable transfer' : 'Retained transfer', Loaded: true, Size: 1000 };
      }
      return route.fulfill({ body: 'OK' });
    },
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('release');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  const removable = page.locator('#search-results .row').filter({ hasText: 'Removable result' });
  const retained = page.locator('#search-results .row').filter({ hasText: 'Retained result' });
  await removable.getByRole('button', { name: 'Add torrent', exact: true }).click();
  await expect(removable.getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
  await retained.getByRole('button', { name: 'Add torrent', exact: true }).click();
  await expect(retained.getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
  await removable.getByRole('button', { name: 'Open Downloads', exact: true }).click();
  await page.locator(`#library .library-entry[data-hash="${hash}"] [data-action="torrent-delete"]`).click();
  await page.locator('#confirm-delete').click();
  await expect(page.locator(`#library .library-entry[data-hash="${hash}"]`)).toHaveCount(0);
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await expect(removable.getByRole('button', { name: 'Add torrent', exact: true })).toBeEnabled();
  await expect(removable.getByRole('button', { name: 'Choose files', exact: true })).toBeEnabled();
  await expect(retained.getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
  await removable.getByRole('button', { name: 'Choose files', exact: true }).click();
  await expect(page.locator(`#library .library-entry[data-hash="${hash}"]`)).toBeVisible();
  expect(f.calls.filter(call => ['/api/magnet', '/api/url'].includes(call.path)).map(call => call.query)).toEqual(['', '', '?review=1']);
  delete f.state.Torrents[hash];
  await expect(page.locator(`#library .library-entry[data-hash="${hash}"]`)).toHaveCount(0);
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await expect(removable.getByRole('button', { name: 'Add torrent', exact: true })).toBeEnabled();
  expect(f.errors).toEqual([]);
});
test('repeating the same search keeps prior results and merges only new torrents', async ({ page }) => {
  const queries = [];
  let firstPageCalls = 0, secondPageCalls = 0;
  const hash = '1111111111111111111111111111111111111111';
  const f = await fixture(page, {
    search: (route, url) => {
      queries.push(url.searchParams);
      if (url.searchParams.get('q') === 'different') {
        return route.fulfill({ json: { results: [{ name: 'Different result', provider: 'Nyaa' }], more: false } });
      }
      if (url.searchParams.get('page') === '2') {
        secondPageCalls++;
        return route.fulfill({ json: { results: [
          {
            name: 'Second page result',
            torrent: 'https://example.test/second.torrent',
            provider: 'Nyaa',
          },
          ...(secondPageCalls > 1 ? [{
            name: 'Shifted page result',
            torrent: 'https://example.test/shifted.torrent',
            provider: 'Nyaa',
          }] : []),
        ], more: secondPageCalls === 1 } });
      }
      firstPageCalls++;
      return route.fulfill({ json: {
        results: firstPageCalls === 1 ? [{
          name: 'Original result',
          magnet: `magnet:?xt=urn:btih:${hash}&dn=Original`,
          provider: 'Nyaa',
        }] : [
          {
            name: 'Renamed duplicate',
            magnet: 'magnet:?dn=Renamed&xt=urn:btih:CEIRCEIRCEIRCEIRCEIRCEIRCEIRCEIR',
            provider: 'Nyaa',
          },
          {
            name: 'Newly discovered result',
            magnet: 'magnet:?xt=urn:btih:2222222222222222222222222222222222222222',
            provider: 'Nyaa',
          },
          {
            name: 'Same title and size',
            url: 'https://example.test/releases/one',
            provider: 'Nyaa',
            size: 1024,
          },
          {
            name: 'Same title and size',
            url: 'https://example.test/releases/two',
            provider: 'Nyaa',
            size: 1024,
          },
        ],
        more: true,
      } });
    },
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('release');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  await page.getByRole('button', { name: 'Load more results', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  await expect(page.locator('#search-more')).toBeVisible();
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(5);
  await expect(page.locator('#search-results')).toContainText('Original result');
  await expect(page.locator('#search-results')).toContainText('Second page result');
  await expect(page.locator('#search-results')).toContainText('Newly discovered result');
  await expect(page.locator('#search-results .row-title').filter({ hasText: 'Same title and size' })).toHaveCount(2);
  await expect(page.locator('#search-results')).not.toContainText('Renamed duplicate');
  await expect(page.locator('#search-status')).toContainText('5 results \u00b7 3 new');
  await expect(page.locator('#search-more')).toBeVisible();
  await page.getByRole('button', { name: 'Load more results', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(6);
  await expect(page.locator('#search-results')).toContainText('Shifted page result');
  await expect(page.locator('#search-more')).toBeHidden();
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(6);
  await expect(page.locator('#search-status')).toContainText('No new results');
  expect(queries.map(query => query.get('page'))).toEqual(['1', '2', '1', '2', '1']);
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('different');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  await expect(page.locator('#search-results')).toContainText('Different result');
  await expect(page.locator('#search-results')).not.toContainText('Original result');
  expect(f.errors).toEqual([]);
});
test('large search results disclose progressively before loading another page', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const results = Array.from({ length: 95 }, (_, index) => ({
    name: `Result ${index + 1}`,
    magnet: `magnet:?xt=urn:btih:${String(index).padStart(40, '0')}`,
    provider: 'Archive',
    seeders: 95 - index,
  }));
  const f = await fixture(page, {
    search: (route, url) => route.fulfill({ json: {
      results: url.searchParams.get('page') === '1' ? results : [{
        name: 'Next page result',
        magnet: 'magnet:?xt=urn:btih:ffffffffffffffffffffffffffffffffffffffff',
        provider: 'Archive',
      }],
      more: url.searchParams.get('page') === '1',
    } }),
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('release');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(40);
  await expect(page.getByRole('button', { name: 'Show 40 more', exact: true })).toBeVisible();
  await expect(page.locator('#search-more')).toBeHidden();
  await page.getByRole('button', { name: 'Show 40 more', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(80);
  await page.getByRole('button', { name: 'Show 15 more', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(95);
  await expect(page.getByRole('button', { name: 'Load more results', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Load more results', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(96);
  await expect(page.locator('#search-result-actions')).toBeHidden();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(f.errors).toEqual([]);
});
for (const fails of [false, true]) test(`search pagination stays single-flight across sorting and adding${fails ? ' and recovers from failure' : ''}`, async ({ page }) => {
  let release, pages = 0;
  const f = await fixture(page, {
    search: async (route, url) => {
      if (url.searchParams.get('page') === '2') {
        pages++;
        if (pages === 1) await new Promise(resolve => { release = resolve; });
        if (fails && pages === 1) return route.fulfill({ status: 503, body: 'Temporary search failure' });
        return route.fulfill({ json: { results: [{ name: 'Next result', torrent: 'https://example.test/next.torrent' }], more: false } });
      }
      return route.fulfill({ json: { results: [{ name: 'First result', torrent: 'https://example.test/first.torrent' }], more: true } });
    },
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('release');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await page.getByRole('button', { name: 'Load more results', exact: true }).click();
  await expect.poll(() => !!release).toBeTruthy();
  await page.locator('#search-sort').selectOption('name');
  await expect(page.locator('#search-more')).toBeDisabled();
  await page.getByRole('button', { name: 'Add torrent', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Added', exact: true })).toBeDisabled();
  await expect(page.locator('#search-more')).toBeDisabled();
  expect(pages).toBe(1);
  release();
  if (fails) {
    await expect(page.locator('#search-page-status')).toContainText('Temporary search failure');
    await expect(page.locator('#search-more')).toBeEnabled();
    await page.locator('#search-more').click();
  }
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  await expect(page.locator('#search-result-actions')).toBeHidden();
  expect(pages).toBe(fails ? 2 : 1);
  expect(f.errors).toEqual([]);
});
test('search filters scope providers and categories and preserve pagination context', async ({ page }) => {
  const queries = [];
  const f = await fixture(page, {
    search: (route, url) => {
      queries.push(url.searchParams.toString());
      return route.fulfill({ json: {
        results: url.searchParams.get('page') === '1' ? [
          { name: 'B release', provider: 'Internet Archive', categories: [2000], seeders: 1, size: 2000 },
          { name: 'A release', provider: 'YTS', categories: [2000], seeders: 9, size: 1000 },
        ] : [{ name: 'C release', provider: 'YTS', categories: [2000], seeders: 6, size: 5000 }],
        more: url.searchParams.get('page') === '1',
      } });
    },
  });
  expect(f.calls.filter(call => call.path === '/api/search/options')).toHaveLength(0);
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await expect(page.getByLabel('Category', { exact: true })).toBeEnabled();
  await page.locator('#search-provider-summary').click();
  await page.getByRole('button', { name: 'Clear all', exact: true }).click();
  await page.getByRole('checkbox', { name: 'Internet Archive', exact: true }).check();
  await page.getByRole('checkbox', { name: 'YTS', exact: true }).check();
  await page.getByLabel('Category', { exact: true }).selectOption('2000');
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('release');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  await expect(page.locator('#search-results')).toContainText('Movies');
  const first = new URLSearchParams(queries[0]);
  expect(first.getAll('provider')).toEqual(['archive', 'yts']);
  expect(first.get('category')).toBe('2000');
  await page.getByLabel('Sort by', { exact: true }).selectOption('seeders');
  await expect(page.locator('#search-results .row-title').first()).toHaveText('A release');
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('unsubmitted query');
  await page.locator('#search-more').click();
  await expect(page.locator('#search-results .row')).toHaveCount(3);
  const next = new URLSearchParams(queries[1]);
  expect(next.get('q')).toBe('release');
  expect(next.get('page')).toBe('2');
  expect(next.get('category')).toBe('2000');
  expect(next.getAll('provider')).toEqual(['archive', 'yts']);
  await expect(page.locator('#search-results .row-title').nth(1)).toHaveText('C release');
  await page.getByLabel('Category', { exact: true }).selectOption('5070');
  await expect(page.locator('#search-results .row')).toHaveCount(0);
  await expect(page.locator('#search-more')).toBeHidden();
  await expect(page.locator('#search-status')).toContainText('Filters changed');
  expect(f.errors).toEqual([]);
});
test('search options recover explicitly and empty provider selections do not run', async ({ page }) => {
  let optionCalls = 0;
  const f = await fixture(page, {
    searchOptions: route => ++optionCalls === 1 ?
      route.fulfill({ status: 503, body: 'Filters temporarily unavailable' }) : route.fulfill({ json: initialSearchOptions() }),
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await expect(page.locator('#search-submit')).toBeDisabled();
  await page.getByRole('button', { name: 'Retry filters', exact: true }).click();
  await expect(page.locator('#search-submit')).toBeEnabled();
  await page.locator('#search-provider-summary').click();
  await page.getByRole('button', { name: 'Clear all', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('release');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-status')).toHaveText('Select at least one provider.');
  expect(f.calls.filter(call => call.path === '/api/search')).toHaveLength(0);
  await page.getByLabel('Filter providers', { exact: true }).fill('nyaa');
  await expect(page.getByRole('checkbox', { name: 'Nyaa', exact: true })).toBeVisible();
  await expect(page.getByRole('checkbox', { name: 'YTS', exact: true })).toBeHidden();
  await page.getByRole('button', { name: 'Reset filters', exact: true }).click();
  await expect(page.getByRole('checkbox', { name: 'YTS', exact: true })).toBeChecked();
  await expect(page.locator('#search-provider-summary')).toContainText('All 3');
  expect(f.errors).toEqual([]);
});
test('changing search filters rejects late responses from the old search', async ({ page }) => {
  let release;
  const f = await fixture(page, {
    search: async (route, url) => {
      const old = !url.searchParams.has('category');
      if (old) await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: { results: [{ name: old ? 'Stale result' : 'Filtered result', provider: 'YTS' }], more: old } });
    },
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('release');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect.poll(() => !!release).toBeTruthy();
  await page.getByLabel('Category', { exact: true }).selectOption('2000');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results')).toContainText('Filtered result');
  release();
  await expect(page.locator('#search-results')).not.toContainText('Stale result');
  await expect(page.locator('#search-more')).toBeHidden();
  expect(f.errors).toEqual([]);
});
test('empty searches expand provider notices instead of hiding the explanation', async ({ page }) => {
  const f = await fixture(page, { search: { results: [], warnings: ['Selected providers do not support this category.'] } });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('example');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('.search-notices p')).toBeVisible();
  await expect(page.locator('#search-status')).toContainText('0 results');
  await page.getByLabel('Category', { exact: true }).selectOption('2000');
  await expect(page.locator('.search-notices')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});
test('all common and native categories remain selectable without losing their hierarchy', async ({ page }) => {
  const options = nativeSearchOptions(), queries = [];
  const f = await fixture(page, {
    searchOptions: options,
    search: (route, url) => {
      queries.push(url.searchParams);
      const categories = url.searchParams.get('category') === '6000' ? [6000, 200500, 200501] : [9000, 100400, 100401];
      return route.fulfill({ json: { results: [{ name: `Example release ${url.searchParams.get('page')}`, provider: 'Example provider', categories }], more: true } });
    },
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await expect(page.locator('#search-category option')).toHaveCount(options.categories.length + 1);
  await expect(page.locator('#search-category optgroup[label="Nyaa"] option')).toHaveCount(3);
  await expect(page.locator('#search-category optgroup[label="APIBay"] option')).toHaveCount(2);
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('example');
  await page.getByLabel('Category', { exact: true }).selectOption('6000');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results')).toContainText('Adult / Movies');
  expect(queries.at(-1).get('category')).toBe('6000');
  await page.getByLabel('Category', { exact: true }).selectOption('100401');
  await expect(page.locator('#search-category-help')).toContainText('Nyaa: Live Action / English');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results')).toContainText('Live Action / English');
  expect(queries.at(-1).get('category')).toBe('100401');
  expect((await page.locator('#search-results .row-meta').innerText()).match(/Live Action/g)).toHaveLength(1);
  await expect(page.locator('#search-status')).toContainText('Nyaa: Live Action / English');
  await page.locator('#search-more').click();
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  expect(queries.at(-1).get('category')).toBe('100401');
  expect(queries.at(-1).get('page')).toBe('2');
  expect(f.errors).toEqual([]);
});
test('deselecting a native category provider never silently falls back to all categories', async ({ page }) => {
  const f = await fixture(page, {
    searchOptions: nativeSearchOptions(),
    search: { results: [
      { name: 'Unclassified example', provider: 'APIBay', categories: [987654321] },
      { name: 'Classified example', provider: 'APIBay', categories: [6000, 200500, 200501] },
    ] },
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByLabel('Category', { exact: true }).selectOption('100401');
  await page.locator('#search-provider-summary').click();
  await page.getByRole('checkbox', { name: 'Nyaa', exact: true }).uncheck();
  await expect(page.getByLabel('Category', { exact: true })).toHaveValue('100401');
  await expect(page.locator('#search-category optgroup[label="Nyaa"]')).toBeDisabled();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('example');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-status')).toContainText('Select Nyaa');
  expect(f.calls.filter(call => call.path === '/api/search')).toHaveLength(0);
  await page.locator('#search-reset').click();
  await expect(page.getByLabel('Category', { exact: true })).toHaveValue('');
  await expect(page.locator('#search-category optgroup[label="Nyaa"]')).toBeEnabled();
  await expect(page.locator('#search-category-help')).toBeHidden();
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  await expect(page.locator('#search-results')).toContainText('Unclassified example');
  const query = new URLSearchParams(f.calls.find(call => call.path === '/api/search').query);
  expect(query.has('category')).toBe(false);
  expect(query.has('provider')).toBe(false);
  expect(f.errors).toEqual([]);
});
test('newly observed categories refresh automatically without losing selection or pagination', async ({ page }) => {
  let optionCalls = 0, release;
  const f = await fixture(page, {
    searchOptions: async route => {
      const call = ++optionCalls;
      if (call === 2) await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: observedSearchOptions(call === 1 ? [] : call === 2 ? [18000010] : [18000010, 18000011]) });
    },
    search: (route, url) => route.fulfill({ json: {
      results: [{ name: `Example page ${url.searchParams.get('page')}`, provider: 'BitSearch', categories: [url.searchParams.get('page') === '1' ? 18000010 : 18000011] }],
      more: url.searchParams.get('page') === '1',
    } }),
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.locator('#search-provider-summary').click();
  await page.getByRole('button', { name: 'Clear all', exact: true }).click();
  await page.getByRole('checkbox', { name: 'BitSearch', exact: true }).check();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('example');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  await expect.poll(() => !!release).toBeTruthy();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('unsubmitted query');
  await page.getByLabel('Filter providers', { exact: true }).fill('bitsearch');
  await page.locator('#search-more').click();
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  expect(optionCalls).toBe(2);
  await page.getByRole('checkbox', { name: 'BitSearch', exact: true }).focus();
  release();
  await expect(page.locator('#search-category option[value="18000011"]')).toHaveCount(1);
  await expect(page.locator('#search-results')).toContainText('Category 10');
  await expect(page.locator('#search-results')).toContainText('Category 11');
  await expect(page.getByRole('checkbox', { name: 'BitSearch', exact: true })).toBeFocused();
  await expect(page.locator('#search-provider-summary')).toHaveText('Providers \u00b7 1 of 5');
  await expect(page.getByRole('checkbox', { name: 'Nyaa', exact: true })).toBeHidden();
  await expect(page.getByRole('searchbox', { name: 'Resource search', exact: true })).toHaveValue('unsubmitted query');
  const query = new URLSearchParams(f.calls.filter(call => call.path === '/api/search')[1].query);
  expect(query.get('q')).toBe('example');
  expect(query.get('page')).toBe('2');
  expect(query.getAll('provider')).toEqual(['bitsearch']);
  await page.getByLabel('Category', { exact: true }).selectOption('18000011');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/search').length).toBe(3);
  expect(new URLSearchParams(f.calls.filter(call => call.path === '/api/search')[2].query).get('category')).toBe('18000011');
  expect(f.errors).toEqual([]);
});
test('category discovery errors preserve results and recover through inline retry', async ({ page }) => {
  let optionCalls = 0;
  const f = await fixture(page, {
    searchOptions: route => {
      const call = ++optionCalls;
      return call === 2 ? route.fulfill({ status: 503, body: 'Category lookup failed' }) :
        route.fulfill({ json: observedSearchOptions(call === 1 ? [] : [18000010]) });
    },
    search: { results: [{ name: 'Example release', provider: 'BitSearch', categories: [18000010] }], more: true },
  });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('example');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.locator('#search-options-status')).toContainText('Category list refresh failed');
  await expect(page.locator('#search-results')).toContainText('Example release');
  await expect(page.locator('#search-submit')).toBeEnabled();
  await expect(page.locator('#search-more')).toBeVisible();
  expect(optionCalls).toBe(2);
  await page.getByRole('button', { name: 'Retry filters', exact: true }).click();
  await expect(page.locator('#search-results')).toContainText('Category 10');
  await expect(page.locator('#search-options-state')).toBeHidden();
  await expect(page.getByLabel('Category', { exact: true })).toHaveValue('');
  expect(f.calls.filter(call => call.path === '/api/search')).toHaveLength(1);
  expect(f.errors).toEqual([]);
});
test('complete native category catalogs remain compact on mobile', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const options = nativeSearchOptions();
  for (let index = 0; index < 160; index++) {
    const id = 110000 + index;
    options.categories.push({ id, name: `Provider category ${index} ${'LongName'.repeat(8)}`, provider: 'nyaa', parent: 100400 });
    options.providers[1].categories.push(id);
  }
  const f = await fixture(page, { searchOptions: options });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await expect(page.locator('#search-category option')).toHaveCount(options.categories.length + 1);
  await page.getByLabel('Category', { exact: true }).selectOption('110159');
  await expect(page.locator('#search-category-help')).toContainText('Provider category 159');
  await page.locator('#search-provider-summary').click();
  await expect(page.getByRole('checkbox', { name: 'Nyaa', exact: true }).locator('..')).toContainText('163 provider categories');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
  await page.screenshot({ path: test.info().outputPath('complete-categories-mobile.png'), fullPage: true });
  expect(f.errors).toEqual([]);
});
test('inline provider selection stays usable on mobile', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const options = initialSearchOptions();
  options.providers.push(...Array.from({ length: 19 }, (_, index) => ({
    id: `source-${index}`, name: `Community provider ${index + 1}`, categories: [2000, 5070],
  })));
  const f = await fixture(page, { searchOptions: options });
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await expect(page.locator('#search-provider-summary')).toContainText('All 22');
  await page.locator('#search-provider-summary').click();
  await expect(page.getByRole('checkbox', { name: 'YTS', exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
  expect(await page.locator('#search-provider-list').evaluate(node => node.scrollHeight > node.clientHeight)).toBe(true);
  await page.screenshot({ path: test.info().outputPath('search-filters-mobile.png'), fullPage: true });
  expect(f.errors).toEqual([]);
});
test('rate limits convert KiB/s, reject negatives, cancel cleanly, and preserve concurrent config changes', async ({ page }) => {
  const f = await fixture(page);
  await page.locator('#settings-button').click();
  const down = page.getByLabel('Download limit (KiB/s)'), up = page.getByLabel('Upload limit (KiB/s)');
  await expect(down).toHaveValue('0');
  await down.fill('-1');
  await page.getByRole('button', { name: 'Save settings' }).click();
  expect(f.calls.filter(call => call.path === '/api/configure')).toHaveLength(0);
  expect(await down.evaluate(input => input.validity.rangeUnderflow)).toBe(true);
  await page.getByRole('button', { name: 'Discard changes', exact: true }).click();
  f.state.Config.DownloadRateLimit = 1536;
  f.state.Config.UploadRateLimit = 2048;
  await page.locator('#instance-status-toggle').click();
  await expect(page.locator('#rate-cap')).toBeVisible();
  await page.locator('#settings-button').click();
  await expect(down).toHaveValue('1.5');
  await expect(up).toHaveValue('2');
  await down.fill('12.5');
  f.state.Config.UploadRateLimit = 4096;
  f.state.Config.ExtraOption = 'preserved';
  await expect(page.locator('#rate-cap')).toHaveAttribute('data-tooltip', /Upload: 4 KiB\/s/);
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.locator('#settings-dialog')).toBeVisible();
  const config = JSON.parse(f.calls.find(call => call.path === '/api/configure').body);
  expect(config).toMatchObject({ DownloadRateLimit: 12800, UploadRateLimit: 4096, ExtraOption: 'preserved' });
});
for (const reopen of [false, true]) test(`settings save preserves newer edits${reopen ? ' in a reopened panel' : ' and rebases unchanged fields'}`, async ({ page }) => {
  let release, saves = 0;
  const f = await fixture(page, {
    mutation: async (route, url, state) => {
      expect(url.pathname).toBe('/api/configure');
      if (++saves === 1) await new Promise(resolve => { release = resolve; });
      state.Config = JSON.parse(route.request().postData());
      return route.fulfill({ body: 'OK' });
    },
  });
  await page.locator('#settings-button').click();
  const active = page.getByRole('spinbutton', { name: 'Maximum simultaneous downloads', exact: true });
  const upload = page.getByRole('spinbutton', { name: 'Upload limit (KiB/s)', exact: true });
  await active.fill('2');
  f.state.Config.UploadRateLimit = 4096;
  await expect(page.locator('#rate-cap')).toHaveAttribute('data-tooltip', /Upload: 4 KiB\/s/);
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect.poll(() => !!release).toBeTruthy();
  if (reopen) {
    await page.getByRole('button', { name: 'Discard changes', exact: true }).click();
    await page.locator('#settings-button').click();
  }
  await active.fill('3');
  release();
  await expect(page.getByRole('button', { name: 'Save settings' })).toBeEnabled();
  await expect(page.locator('#settings-dialog')).toBeVisible();
  await expect(active).toHaveValue('3');
  await expect(upload).toHaveValue('4');
  await expect(page.locator('#settings-button')).toHaveAttribute('aria-current', 'page');
  if (!reopen) await expect(page.locator('#notice')).toContainText('newer edits are still unsaved');
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.locator('#settings-dialog')).toBeVisible();
  const configs = f.calls.filter(call => call.path === '/api/configure').map(call => JSON.parse(call.body));
  expect(configs.map(config => config.MaxActiveDownloads)).toEqual([2, 3]);
  expect(configs.map(config => config.UploadRateLimit)).toEqual([4096, 4096]);
  expect(f.errors).toEqual([]);
});
test('bulk and per-file pending controls remain disabled across polling and failures recover', async ({ page }) => {
  const f = await fixture(page);
  await expect(page.locator('#resume-all')).toBeDisabled();
  let release, requests = 0;
  await page.route('**/api/torrents*', async route => {
    requests++;
    expect(route.request().postData()).toBe('stop');
    await new Promise(resolve => { release = resolve; });
    await route.fulfill({ status: 503, body: 'Bulk update failed' });
  });
  await page.locator('#pause-all').click();
  await expect.poll(() => !!release).toBeTruthy();
  f.state.Torrents.abc.Downloaded = 650;
  await expect(page.locator('#library .library-transfer-meta')).toContainText('650 B');
  await expect(page.locator('#pause-all')).toBeDisabled();
  await expect(page.getByRole('button', { name: 'Pause', exact: true })).toBeDisabled();
  expect(requests).toBe(1);
  release();
  await expect(page.locator('#notice')).toContainText('Bulk update failed');
  await expect(page.locator('#pause-all')).toBeEnabled();
  let fileRelease;
  await page.route('**/api/file', async route => {
    await new Promise(resolve => { fileRelease = resolve; });
    await route.fulfill({ body: 'OK' });
  });
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await page.getByRole('button', { name: 'Stop', exact: true }).click();
  f.state.Torrents.abc.Downloaded = 700;
  await expect(page.locator('#library .library-transfer-meta')).toContainText('700 B');
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeDisabled();
  await expect(page.locator('#pause-all')).toBeDisabled();
  fileRelease();
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeEnabled();
  await expect(page.getByRole('button', { name: 'films', exact: true })).toHaveAttribute('aria-expanded', 'true');
});
for (const hidden of [false, true]) test(`mutations wait for fresh state when an older poll is already in flight${hidden ? ' in a background tab' : ''}`, async ({ page }) => {
  const f = await fixture(page);
  let releaseStale, releaseFresh, polls = 0, mutated = false;
  await page.route('**/api/state*', async route => {
    const snapshot = structuredClone(f.state);
    polls++;
    if (polls === 1) await new Promise(resolve => { releaseStale = resolve; });
    if (polls === 2) await new Promise(resolve => { releaseFresh = resolve; });
    await route.fulfill({ json: snapshot });
  });
  await page.route('**/api/torrents*', async route => {
    f.state.Torrents.abc.Started = false;
    mutated = true;
    await route.fulfill({ body: 'OK' });
  });
  await expect.poll(() => !!releaseStale).toBeTruthy();
  await page.locator('#pause-all').click();
  await expect.poll(() => mutated).toBeTruthy();
  if (hidden) await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    document.dispatchEvent(new Event('visibilitychange'));
  });
  releaseStale();
  await expect.poll(() => !!releaseFresh).toBeTruthy();
  try {
    await expect(page.getByRole('button', { name: 'Pause', exact: true })).toBeDisabled();
    await expect(page.locator('#pause-all')).toBeDisabled();
  } finally {
    releaseFresh();
  }
  await expect(page.getByRole('button', { name: 'Resume', exact: true })).toBeEnabled();
  await expect(page.locator('#resume-all')).toBeEnabled();
  expect(f.errors).toEqual([]);
});
