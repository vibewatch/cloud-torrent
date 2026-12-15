import { test, expect } from '@playwright/test';
import { createServer } from 'node:http';
import { fixture, initialSearchOptions } from './fixtures.mjs';
import { organizedFixture } from './organized-fixtures.mjs';

for (const width of [320, 1440]) for (const language of ['en', 'zh-CN']) {
  test(`failed file inspection keeps a working Back action at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await organizedFixture(page, { language });
    await page.route('**/api/media-library?*', route => route.fulfill({ status: 503, body: 'Inspection unavailable' }));
    const file = page.locator('#library .library-file-target');
    await file.click();
    await expect(page.locator('#media-status')).toContainText('Inspection unavailable');
    const back = page.locator('#file-media-inspector [data-media-action="back"]');
    await expect(back).toBeVisible();
    await back.click();
    await expect(page.locator('#library-view')).toBeVisible();
    await expect(file).toBeFocused();
    expect(f.calls.filter(call => call.method !== 'GET')).toEqual([]);
    expect(f.errors).toEqual([]);
  });

  test(`slow inspection refresh preserves an active naming draft at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await organizedFixture(page, { language, metadata: true });
    await page.locator('#library .library-file-target').click();
    await expect(page.locator('.preview-frame img')).toHaveCount(12);
    await page.locator('[data-media-action="back"]').click();
    let release;
    await page.route('**/api/media-library?*', async route => {
      await new Promise(resolve => { release = resolve; });
      await route.fulfill({ json: { items: f.items, locations: [{ id: 'library-root', name: 'Main library' }] } });
    });
    await page.locator('#library .library-file-target').click();
    await expect.poll(() => typeof release).toBe('function');
    const title = page.locator('.media-import-editor input').first();
    await title.fill('My carefully edited title');
    release();
    await expect(page.locator('#media-list')).toHaveAttribute('aria-busy', 'false');
    await expect(title).toHaveValue('My carefully edited title');
    await expect(title).toBeFocused();
    expect(f.calls.filter(call => call.method !== 'GET')).toEqual([]);
    expect(f.errors).toEqual([]);
  });

  test(`language changes cannot discard an import naming draft at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await organizedFixture(page, { language });
    await page.locator('#library .library-file-target').click();
    const title = page.locator('.media-import-editor input').first();
    await title.fill('My carefully edited title');
    const next = language === 'en' ? 'zh-CN' : 'en';
    await page.locator(`.language-switch input[value="${next}"]`).click();
    await expect(page.locator('html')).toHaveAttribute('lang', language);
    await expect(title).toHaveValue('My carefully edited title');
    await expect(page.locator('#notice')).toBeVisible();
    await page.locator('[data-media-action="back"]').click();
    await page.locator(`.language-switch input[value="${next}"]`).click();
    await expect(page.locator('html')).toHaveAttribute('lang', next);
    expect(f.calls.filter(call => call.method !== 'GET')).toEqual([]);
    expect(f.errors).toEqual([]);
  });

  test(`library polling preserves keyboard navigation in an open location menu at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    let loads = 0;
    const f = await fixture(page, { language, url: '/?view=media', mediaLibrary: (route, url) => {
      if (url.pathname !== '/api/media-library') return route.fulfill({ json: { status: 'pending', images: [] } });
      loads++;
      return route.fulfill({ json: {
        items: [{ id: 'movie', fileName: 'Movie.2026.mp4', storageState: 'stored', locationId: 'main',
          contentState: 'ready', previewState: 'pending', decision: 'kept', deleteState: 'active' }],
        locations: [{ id: 'main', name: 'Main library' }, { id: 'second', name: 'Second library' }],
      } });
    } });
    const control = page.locator('[aria-controls="custom-media-location-list"]');
    await expect(control).toBeVisible();
    await control.click();
    await control.press('End');
    const active = await control.getAttribute('aria-activedescendant');
    const before = loads;
    await expect.poll(() => loads, { timeout: 10000 }).toBeGreaterThan(before);
    await expect(page.locator('#media-list')).toHaveAttribute('aria-busy', 'false');
    await expect(control).toHaveAttribute('aria-activedescendant', active);
    await control.press('Enter');
    await expect(page.locator('#media-location')).toHaveValue('second');
    await expect(control).toBeFocused();
    expect(f.errors).toEqual([]);
  });

  test(`confirmed imports block competing deletion until the move finishes at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    let finishImport;
    const f = await organizedFixture(page, { language, importRequest: async (route, url, item) => {
      const naming = item.organization;
      const plan = { naming, scope: 'file', destination: '/media',
        files: [{ id: item.id, source: item.fileName, target: 'Movies/The Matrix (1999)/The.Matrix.1999.mkv', category: 'movie' }],
        token: 'a'.repeat(64) };
      if (route.request().method() === 'POST') {
        await new Promise(resolve => { finishImport = resolve; });
        Object.assign(item, { storageState: 'stored', locationId: 'library-root', decision: 'kept' });
      }
      return route.fulfill({ json: plan });
    } });
    await page.locator('#library .library-file-target').click();
    await page.locator('.media-import-editor button[type="submit"]').click();
    await page.locator('.media-import-plan button').click();
    await expect.poll(() => typeof finishImport).toBe('function');
    await page.locator('#media-actions-toggle').click();
    await expect(page.locator('[data-media-action="request-delete"]')).toBeDisabled();
    await page.keyboard.press('Escape');
    const next = language === 'en' ? 'zh-CN' : 'en';
    await page.locator(`.language-switch input[value="${next}"]`).click();
    await expect(page.locator('#notice')).toContainText(language === 'en' ? 'Wait for the import to finish' : '请等待入库完成');
    await expect(page.locator('html')).toHaveAttribute('lang', language);
    finishImport();
    await expect(page.locator('.media-import-editor')).toHaveCount(0);
    await expect(page.locator('#file-media-inspector .inline-alert.success')).toBeVisible();
    await page.locator('#media-actions-toggle').click();
    await expect(page.locator('[data-media-action="request-delete"]')).toBeEnabled();
    expect(f.calls.filter(call => call.method === 'DELETE')).toEqual([]);
    expect(f.calls.filter(call => call.method === 'POST')).toHaveLength(1);
    expect(f.errors).toEqual([]);
  });

  test(`loading inspection can be left before a delayed error at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await organizedFixture(page, { language });
    let release;
    await page.route('**/api/media-library?*', async route => {
      await new Promise(resolve => { release = resolve; });
      await route.fulfill({ status: 503, body: 'Obsolete inspection error' });
    });
    await page.locator('#library .library-file-target').click();
    await expect.poll(() => typeof release).toBe('function');
    const back = page.locator('#file-media-inspector [data-media-action="back"]');
    await expect(back).toBeVisible();
    await back.click();
    release();
    await expect(page.locator('#library-view')).toBeVisible();
    await expect(page.locator('#library .library-file-target')).toBeFocused();
    await expect(page.locator('#notice')).not.toContainText('Obsolete inspection error');
    expect(f.errors).toEqual([]);
  });

  test(`pending naming preview blocks language reload without losing the request at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    let release;
    const f = await organizedFixture(page, { language, importRequest: async (route, url, item) => {
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: { naming: item.organization, scope: 'file', destination: '/media',
        files: [{ id: item.id, source: item.fileName, target: 'Movies/The Matrix (1999)/The.Matrix.1999.mkv', category: 'movie' }],
        token: 'a'.repeat(64) } });
    } });
    await page.locator('#library .library-file-target').click();
    await page.locator('.media-import-editor button[type="submit"]').click();
    await expect.poll(() => typeof release).toBe('function');
    const next = language === 'en' ? 'zh-CN' : 'en';
    await page.locator(`.language-switch input[value="${next}"]`).click();
    await expect(page.locator('#notice')).toContainText(language === 'en' ? 'Finish or leave media inspection' : '请先完成或离开影音检查');
    await expect(page.locator('html')).toHaveAttribute('lang', language);
    release();
    await expect(page.locator('.media-import-plan')).toBeVisible();
    expect(f.calls.filter(call => call.method !== 'GET')).toEqual([]);
    expect(f.errors).toEqual([]);
  });
}

test('failed imports retain mutation blocking until library recovery confirms the state', async ({ page }) => {
  let failLibrary = false;
  const f = await organizedFixture(page, { importRequest: (route, url, item) => {
    if (route.request().method() === 'POST') {
      failLibrary = true;
      return route.fulfill({ status: 409, body: 'The move collided with another file' });
    }
    return route.fulfill({ json: { naming: item.organization, scope: 'file', destination: '/media',
      files: [{ id: item.id, source: item.fileName, target: 'Movies/The Matrix (1999)/The.Matrix.1999.mkv', category: 'movie' }],
      token: 'a'.repeat(64) } });
  } });
  await page.route('**/api/media-library?*', route => route.fulfill(failLibrary ?
    { status: 503, body: 'Library reconciliation offline' } : { json: { items: f.items } }));
  await page.locator('#library .library-file-target').click();
  await page.locator('.media-import-editor button[type="submit"]').click();
  await page.locator('.media-import-plan button').click();
  await expect(page.locator('.media-import-editor [role="alert"]')).toContainText('move collided');
  await expect(page.locator('#media-status')).toContainText('Library reconciliation offline');
  await expect(page.locator('.media-import-editor button[type="submit"]')).toBeDisabled();
  await page.locator('#media-actions-toggle').click();
  await expect(page.locator('[data-media-action="request-delete"]')).toBeDisabled();
  await page.keyboard.press('Escape');
  failLibrary = false;
  await page.locator('#media-retry').click();
  await expect(page.locator('.media-import-editor button[type="submit"]')).toBeEnabled();
  await page.locator('#media-actions-toggle').click();
  await expect(page.locator('[data-media-action="request-delete"]')).toBeEnabled();
  expect(f.main.storageState).toBe('staged');
  expect(f.calls.filter(call => call.method === 'DELETE')).toEqual([]);
  expect(f.errors).toEqual([]);
});

test('import blockers follow stable item identities when polling reveals the new storage group', async ({ page }) => {
  let finishImport;
  const f = await organizedFixture(page, { importRequest: async (route, url, item) => {
    const plan = { naming: item.organization, scope: 'file', destination: '/media',
      files: [{ id: item.id, source: item.fileName, target: 'Movies/The Matrix (1999)/The.Matrix.1999.mkv', category: 'movie' }],
      token: 'a'.repeat(64) };
    if (route.request().method() === 'POST') {
      Object.assign(item, { storageState: 'stored', locationId: 'library-root', groupId: 'organized-movie',
        groupFolder: true, groupName: 'The Matrix (1999)', decision: 'kept' });
      await new Promise(resolve => { finishImport = resolve; });
    }
    return route.fulfill({ json: plan });
  } });
  Object.assign(f.items.find(item => item.id === 'stored-0'), {
    groupId: 'organized-movie', groupFolder: true, groupName: 'The Matrix (1999)',
  });
  await page.locator('#library .library-file-target').click();
  await page.locator('.media-import-editor button[type="submit"]').click();
  await page.locator('.media-import-plan button').click();
  await expect.poll(() => typeof finishImport).toBe('function');
  await expect(page.locator('#file-media-inspector .inline-alert.success')).toBeVisible({ timeout: 10000 });
  await page.locator('[data-media-action="select-member"][data-media-target="stored-0"]').click();
  await page.locator('#media-actions-toggle').click();
  await expect(page.locator('[data-media-action="request-delete"]')).toBeDisabled();
  await expect(page.locator('[data-media-action="request-delete-group"]')).toBeDisabled();
  await page.keyboard.press('Escape');
  await page.locator('.language-switch input[value="zh-CN"]').click();
  await expect(page.locator('#notice')).toContainText('Wait for the import to finish');
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  finishImport();
  await expect(page.locator('#notice')).toContainText('Library import requested.');
  await page.locator('#media-actions-toggle').click();
  await expect(page.locator('[data-media-action="request-delete"]')).toBeEnabled();
  await expect(page.locator('[data-media-action="request-delete-group"]')).toBeEnabled();
  expect(f.calls.filter(call => call.method === 'DELETE')).toEqual([]);
  expect(f.errors).toEqual([]);
});

for (const failed of [false, true]) {
  test(`leaving inspection retains confirmed import tracking and its ${failed ? 'failure' : 'completion'} notice`, async ({ page }) => {
    let finishImport;
    const f = await organizedFixture(page, { importRequest: async (route, url, item) => {
      const plan = { naming: item.organization, scope: 'file', destination: '/media',
        files: [{ id: item.id, source: item.fileName, target: 'Movies/The Matrix (1999)/The.Matrix.1999.mkv', category: 'movie' }],
        token: 'a'.repeat(64) };
      if (route.request().method() === 'POST') {
        await new Promise(resolve => { finishImport = resolve; });
        if (failed) return route.fulfill({ status: 409, body: 'The import could not move the file' });
        Object.assign(item, { storageState: 'stored', locationId: 'library-root', decision: 'kept' });
      }
      return route.fulfill({ json: plan });
    } });
    await page.locator('#library .library-file-target').click();
    await page.locator('.media-import-editor button[type="submit"]').click();
    await page.locator('.media-import-plan button').click();
    await expect.poll(() => typeof finishImport).toBe('function');
    await page.locator('[data-media-action="back"]').click();
    await expect(page.locator('#library-view')).toBeVisible();
    await page.locator('.language-switch input[value="zh-CN"]').click();
    await expect(page.locator('#notice')).toContainText('Wait for the import to finish');
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    finishImport();
    await expect(page.locator('#notice')).toContainText(failed ? 'The import could not move the file' : 'Library import requested.');
    await page.locator('.language-switch input[value="zh-CN"]').click();
    await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
    expect(f.calls.filter(call => call.method === 'POST')).toHaveLength(1);
    expect(f.errors).toEqual([]);
  });
}

test('import completion replaces an older in-flight library poll before unlocking mutations', async ({ page }) => {
  let finishImport, releasePoll;
  const f = await organizedFixture(page, { importRequest: async (route, url, item) => {
    const plan = { naming: item.organization, scope: 'file', destination: '/media',
      files: [{ id: item.id, source: item.fileName, target: 'Movies/The Matrix (1999)/The.Matrix.1999.mkv', category: 'movie' }],
      token: 'a'.repeat(64) };
    if (route.request().method() === 'POST') {
      await new Promise(resolve => { finishImport = resolve; });
      Object.assign(item, { storageState: 'stored', locationId: 'library-root', decision: 'kept' });
    }
    return route.fulfill({ json: plan });
  } });
  await page.locator('#library .library-file-target').click();
  await page.locator('.media-import-editor button[type="submit"]').click();
  await page.locator('.media-import-plan button').click();
  await expect.poll(() => typeof finishImport).toBe('function');
  const previous = structuredClone(f.items);
  let loads = 0;
  await page.route('**/api/media-library?*', async route => {
    if (++loads === 1) {
      await new Promise(resolve => { releasePoll = resolve; });
      return route.fulfill({ json: { items: previous } });
    }
    return route.fulfill({ json: { items: f.items } });
  });
  await expect.poll(() => typeof releasePoll, { timeout: 10000 }).toBe('function');
  finishImport();
  await expect(page.locator('.media-import-editor')).toHaveCount(0);
  await expect(page.locator('#file-media-inspector .inline-alert.success')).toBeVisible();
  releasePoll();
  await page.locator('#media-actions-toggle').click();
  await expect(page.locator('[data-media-action="request-delete"]')).toBeEnabled();
  expect(f.calls.filter(call => call.method === 'DELETE')).toEqual([]);
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) for (const details of [false, true]) {
  test(`leaving slow movie posters frees HTTP connections for search filters (${language}, details: ${details})`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width: 1440, height: 844 });
    let posterRequests = 0, searchRequests = 0, releasePosters = false;
    const posters = new Set();
    const image = '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="450"><rect width="300" height="450" fill="#30405a"/></svg>';
    const server = createServer(async (request, response) => {
      const url = new URL(request.url, baseURL);
      if (url.pathname === '/api/movies/poster') {
        posterRequests++;
        if (releasePosters) {
          response.writeHead(200, { 'Content-Type': 'image/svg+xml' }).end(image);
        } else {
          posters.add(response);
          response.on('close', () => posters.delete(response));
        }

        return;
      }
      if (url.pathname === '/api/search/options') {
        searchRequests++;
        response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(initialSearchOptions()));
        return;
      }
      if (url.pathname === '/api/catalog/downloads') {
        response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({
          downloads: [{ name: 'Film 1080p', magnet: `magnet:?xt=urn:btih:${'a'.repeat(40)}`, provider: 'Fixture' }],
        }));
        return;
      }
      try {
        const upstream = await fetch(url);
        response.writeHead(upstream.status, { 'Content-Type': upstream.headers.get('content-type') || 'application/octet-stream' });
        response.end(Buffer.from(await upstream.arrayBuffer()));
      } catch (error) {
        response.writeHead(500).end(String(error));
      }
    });
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    try {
      const movies = Array.from({ length: 12 }, (_, index) => ({
        id: `poster-${index}`, name: `Film ${index}`, year: 2026, searchQuery: `Film ${index}`, published: new Date().toISOString(),
        poster: `/api/movies/poster?id=poster-${index}&kind=movie`,
      }));
      const f = await fixture(page, { language, url: `http://127.0.0.1:${server.address().port}/?view=movies`,
        movies: { movies, updatedAt: new Date().toISOString() }, posters: route => route.continue(),
        catalogDownloads: route => route.continue(),
        searchOptions: route => route.continue() });
      await expect.poll(() => posters.size).toBe(6);
      if (details) {
        await page.locator('.movie-card-open').first().click();
        await expect(page.locator('#movie-dialog')).toBeVisible();
        await expect(page.locator('.movie-download-row')).toContainText('Film 1080p', { timeout: 3000 });
        await expect(page.locator('.movie-download-row [data-action="catalog-add"]')).toBeEnabled();
        await page.locator('#movie-detail-close').click();
        await expect(page.locator('#movie-dialog')).toBeHidden();
        await expect(page.locator('#movie-detail-body img')).toHaveCount(0);
      }
      const before = posterRequests;
      await page.locator('[data-view="discover"]').click();
      await expect(page.locator('[aria-controls="custom-search-category-list"]')).toBeEnabled({ timeout: 5000 });
      await expect.poll(() => posters.size).toBe(0);
      expect(searchRequests).toBe(1);
      await expect(page.locator('#search-options-retry')).toBeHidden();
      releasePosters = true;
      await page.locator('[data-view="movies"]').click();
      await expect(page.locator('#movie-wall img[data-poster]')).toHaveCount(12);
      await expect.poll(() => posterRequests).toBeGreaterThan(before);
      await expect.poll(() => page.locator('#movie-wall img[data-poster]').evaluateAll(images =>
        images.every(image => image.complete && image.naturalWidth > 0))).toBe(true);
      expect(f.calls.filter(call => call.method !== 'GET')).toEqual([]);
      expect(f.errors).toEqual([]);
    } finally {
      server.closeAllConnections();
      await new Promise(resolve => server.close(resolve));
    }
  });
}

for (const language of ['en', 'zh-CN']) {
  test(`failed covers can be retried without losing download choices (${language})`, async ({ page }) => {
    let recover = false;
    const image = '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="450"><rect width="300" height="450" fill="#30405a"/></svg>';
    const movie = { id: 'tt0000001', name: 'Recoverable cover', year: 2026, published: new Date().toISOString(),
      searchQuery: 'Recoverable cover 2026', poster: '/api/movies/poster?id=tt0000001&kind=movie' };
    const f = await fixture(page, { language, url: '/?view=movies',
      movies: { movies: [movie], updatedAt: new Date().toISOString() },
      posters: route => route.fulfill(recover ? { contentType: 'image/svg+xml', body: image } :
        { status: 502, body: 'Movie poster is unavailable' }),
      catalogDownloads: { downloads: [{ name: 'Recovered movie 1080p', magnet: `magnet:?xt=urn:btih:${'a'.repeat(40)}` }] },
    });
    const retry = page.locator('#movies-posters-retry');
    await expect(retry).toBeVisible();
    await expect(page.locator('#movies-status')).toContainText(language === 'en' ? 'Some covers could not be loaded.' : '部分封面加载失败。');
    recover = true;
    await retry.click();
    const cover = page.locator('#movie-wall img');
    await expect.poll(() => cover.evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
    await expect(retry).toBeHidden();
    await page.locator('.movie-card-open').click();
    await expect(page.locator('.movie-download-row')).toContainText('Recovered movie 1080p');
    await expect(page.locator('.movie-download-row [data-action="catalog-add"]')).toBeEnabled();
    await expect.poll(() => page.locator('#movie-detail-body img').evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
    await page.locator('#movie-detail-close').click();
    await expect.poll(() => cover.evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
    expect(f.calls.filter(call => call.method !== 'GET')).toEqual([]);
    expect(f.errors).toEqual([]);
  });
}

test('opening and closing movie detail dialog does not unload or refresh loaded discovery posters', async ({ page }) => {
  const image = '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="450"><rect width="300" height="450" fill="#30405a"/></svg>';
  let posterRequests = 0;
  const movies = Array.from({ length: 4 }, (_, index) => ({
    id: `tt800000${index}`, name: `Stable Film ${index}`, year: 2026, published: new Date().toISOString(),
    searchQuery: `Stable Film ${index} 2026`, poster: `/api/movies/poster?id=tt800000${index}&kind=movie`,
  }));
  const f = await fixture(page, { language: 'en', url: '/?view=movies',
    movies: { movies, updatedAt: new Date().toISOString() },
    posters: route => {
      posterRequests++;
      return route.fulfill({ contentType: 'image/svg+xml', body: image });
    },
    catalogDownloads: { downloads: [{ name: 'Stable Film 1080p', magnet: `magnet:?xt=urn:btih:${'b'.repeat(40)}` }] },
  });
  await expect.poll(() => page.locator('#movie-wall img[data-poster]').evaluateAll(images =>
    images.length === 4 && images.every(img => img.complete && img.naturalWidth > 0))).toBe(true);
  await page.evaluate(() => {
    window.__wallMutations = 0;
    const wall = document.getElementById('movie-wall');
    const observer = new MutationObserver(records => { window.__wallMutations += records.length; });
    observer.observe(wall, { childList: true, subtree: true, attributes: true, attributeFilter: ['src'] });
  });
  await page.locator('.movie-card-open').first().click();
  await expect(page.locator('#movie-dialog')).toBeVisible();
  await expect(page.locator('.movie-download-row')).toContainText('Stable Film 1080p');
  await page.locator('#movie-detail-close').click();
  await expect(page.locator('#movie-dialog')).toBeHidden();
  expect(await page.evaluate(() => window.__wallMutations)).toBe(0);
  expect(posterRequests).toBeLessThanOrEqual(5);
  expect(f.errors).toEqual([]);
});

test('leaving slow Chinese metadata frees HTTP connections and owned movie dialog hides empty torrent heading', async ({ page, baseURL }) => {
  const hangingMetadata = new Set();
  let searchRequests = 0;
  const movies = Array.from({ length: 12 }, (_, index) => ({
    id: `tt90000${String(index + 1).padStart(2, '0')}`,
    name: `Film ${index + 1}`,
    year: 2026,
    published: new Date(Date.now() - index * 60_000).toISOString(),
    searchQuery: `Film ${index + 1} 2026`,
  }));
  const server = createServer(async (req, res) => {
    const url = new URL(req.url, baseURL);
    if (url.pathname === '/api/catalog/metadata') {
      hangingMetadata.add(res);
      res.on('close', () => hangingMetadata.delete(res));
      return;
    }
    if (url.pathname === '/api/search/options') {
      searchRequests++;
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(initialSearchOptions()));
      return;
    }
    try {
      const upstream = await fetch(url);
      res.writeHead(upstream.status, { 'Content-Type': upstream.headers.get('content-type') || 'application/octet-stream' });
      res.end(Buffer.from(await upstream.arrayBuffer()));
    } catch (error) {
      res.writeHead(500).end(String(error));
    }
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    const f = await fixture(page, {
      language: 'zh-CN',
      url: `http://127.0.0.1:${server.address().port}/?view=movies`,
      movies: { movies, updatedAt: new Date().toISOString() },
      catalogMetadata: route => route.continue(),
      acquisitions: route => route.fulfill({ json: { titles: [{
        catalogId: movies[0].id, kind: 'movie', state: 'library', storageState: 'stored', itemId: 'owned-1',
      }] } }),
      catalogDownloads: { downloads: [{ name: 'Alt 2160p', magnet: `magnet:?xt=urn:btih:${'c'.repeat(40)}` }] },
      searchOptions: route => route.continue(),
    });
    await expect.poll(() => hangingMetadata.size).toBe(3);
    await page.locator('.movie-card-open').first().click();
    await expect(page.locator('#movie-dialog')).toBeVisible();
    await expect(page.locator('#movie-dialog .movie-detail-owned')).toContainText('已入库');
    await expect(page.locator('#movie-dialog h3', { hasText: '种子资源' })).toHaveCount(0);
    await page.locator('#movie-dialog [data-action="catalog-another"]').click();
    await expect(page.locator('#movie-dialog h3', { hasText: '种子资源' })).toBeVisible();
    await page.locator('#movie-detail-close').click();
    await page.locator('[data-view="discover"]').click();
    await expect(page.locator('[aria-controls="custom-search-category-list"]')).toBeEnabled({ timeout: 5000 });
    await expect.poll(() => hangingMetadata.size).toBe(0);
    expect(searchRequests).toBe(1);
    expect(f.errors).toEqual([]);
  } finally {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
  }
});

test('Downloads supports transfer sorting, direction toggle, prioritize, bulk transfer actions, sparkline/ETA, and completed move (#48-#52)', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 844 });
  const prioritized = [];
  const moveRequests = [];
  const torrentCommands = [];
  const state = {
    Capabilities: { Library: true },
    Config: { DownloadDirectory: '/downloads', MaxActiveDownloads: 2 },
    Stats: { Title: 'Cloud Torrent', Version: 'v0.1.107', System: { set: true, diskFree: 50_000_000_000, diskTotal: 100_000_000_000 } },
    Torrents: {
      slowhash: {
        InfoHash: 'slowhash', Name: 'Alpha Slow Film', Loaded: true, Started: true, Active: true,
        Status: 'downloading', Size: 4_000_000_000, Downloaded: 1_000_000_000, Percent: 25,
        DownloadRate: 1_000_000, ActivePeers: 3, TotalPeers: 10, ETASeconds: 3000, QueueOrder: 2,
      },
      fasthash: {
        InfoHash: 'fasthash', Name: 'Zeta Fast Film', Loaded: true, Started: true, Active: true,
        Status: 'downloading', Size: 2_000_000_000, Downloaded: 1_000_000_000, Percent: 50,
        DownloadRate: 20_000_000, ActivePeers: 35, TotalPeers: 50, ETASeconds: 50, QueueOrder: 1,
      },
      queuedhash: {
        InfoHash: 'queuedhash', Name: 'Middle Queued Film', Loaded: true, Started: true, Active: false, Queued: true,
        Status: 'queued', Size: 3_000_000_000, Downloaded: 0, Percent: 0,
        DownloadRate: 0, ActivePeers: 0, TotalPeers: 12, ETASeconds: 0, QueueOrder: 3,
      },
    },
  };
  const f = await fixture(page, {
    url: '/?view=library',
    state,
    library: (route, url) => {
      const status = url.searchParams.get('status') || '';
      const completedItems = [
        { Name: 'Finished One (2025)', Path: 'Finished One (2025)', Directory: true, Size: 2_500_000_000, Ready: true, Modified: '2026-12-10T10:00:00Z' },
        { Name: 'Finished Two.mkv', Path: 'Finished Two.mkv', Directory: false, Size: 1_800_000_000, Ready: true, Modified: '2026-12-11T10:00:00Z' },
      ];
      return route.fulfill({
        json: {
          path: '',
          total: completedItems.length,
          nextCursor: '',
          items: status === 'incomplete' ? [] : completedItems,
          summary: { completed: completedItems.length, incomplete: 0 },
        },
      });
    },
  });
  await page.route('**/api/torrents/*/prioritize', async route => {
    const hash = route.request().url().split('/api/torrents/')[1].split('/prioritize')[0];
    prioritized.push(hash);
    if (state.Torrents[hash]) {
      state.Torrents[hash].QueueOrder = 1;
      state.Torrents[hash].Active = true;
      state.Torrents[hash].Queued = false;
      state.Torrents[hash].Status = 'downloading';
    }
    return route.fulfill({ json: { ok: true, infoHash: hash, queueOrder: 1 } });
  });
  await page.route('**/api/torrent', async route => {
    torrentCommands.push(route.request().postData() || '');
    return route.fulfill({ body: 'OK' });
  });
  await page.route('**/api/library/move', async route => {
    const payload = JSON.parse(route.request().postData() || '{}');
    moveRequests.push(payload);
    return route.fulfill({
      json: {
        destination: payload.destination,
        moved: (payload.paths || []).map(p => ({ from: p, to: `${payload.destination}/${p}` })),
        skipped: [],
      },
    });
  });

  // #51: Header queue remaining + ETA readout visible.
  await expect(page.locator('#stat-queue-eta')).toBeVisible();
  await expect(page.locator('#stat-queue-eta')).toContainText('left');
  await expect.poll(f.polls).toBeGreaterThanOrEqual(2);
  await expect(page.locator('#stat-sparkline')).toBeVisible();

  // #48 + #61: Verify all visible transfer rows anchor actions flush-right without Finder table columns.
  await expect(page.locator('.library-columns')).toHaveCount(0);
  const rightDeltas = await page.evaluate(() =>
    [...document.querySelectorAll('#library .library-row')].map(row => {
      const rr = row.getBoundingClientRect();
      const end = row.querySelector('.library-row-end')?.getBoundingClientRect();
      const padRight = parseFloat(getComputedStyle(row).paddingRight) || 0;
      return end ? Math.abs((rr.right - padRight) - end.right) : 999;
    }),
  );
  expect(rightDeltas.length).toBeGreaterThanOrEqual(3);
  for (const delta of rightDeltas) {
    expect(delta).toBeLessThanOrEqual(2);
  }

  // #48: Switch to Unfinished scope and sort by Download speed (desc default) then reverse (asc).
  await page.locator('[data-library-scope="downloading"]').click();
  await page.locator('.library-sort-field [role="combobox"]').click();
  await page.getByRole('option', { name: 'Download speed', exact: true }).click();
  const titles = () => page.locator('#library .library-transfer-entry .row-title').allTextContents();
  await expect.poll(titles).toEqual(['Zeta Fast Film', 'Alpha Slow Film', 'Middle Queued Film']);
  await page.locator('#library-sort-dir').click();
  await expect.poll(titles).toEqual(['Middle Queued Film', 'Alpha Slow Film', 'Zeta Fast Film']);

  // #49: One-click Prioritize on the queued transfer.
  const queuedRow = page.locator('#library .library-entry[data-hash="queuedhash"]');
  await queuedRow.locator('[data-action="torrent-prioritize"]').click();
  await expect.poll(() => prioritized.includes('queuedhash')).toBe(true);
  await expect(page.locator('#notice')).toContainText('Moved to top of download queue');

  // #50: Bulk selection mode on transfers with contextual Pause button.
  await page.locator('#library-select').click();
  await page.locator('#library-select-all').click();
  await expect(page.locator('#library-selected-count')).toContainText('3 selected');
  await expect(page.locator('#library-bulk-pause')).toBeVisible();
  await page.locator('#library-bulk-pause').click();
  await expect.poll(() => torrentCommands.filter(cmd => cmd.startsWith('stop:')).length).toBe(3);
  await page.locator('#library-select').click();

  // #52: Completed scope quick Move to folder ("done") + Batch import trigger.
  await page.locator('[data-library-scope="completed"]').click();
  await expect(page.locator('#library-completed-actions')).toBeVisible();
  await page.locator('#library-quick-move-completed').click();
  await expect(page.locator('#library-move-dialog')).toBeVisible();
  await expect(page.locator('#library-move-dest')).toHaveValue('done');
  await page.locator('#library-move-submit').click();
  await expect.poll(() => moveRequests.length).toBe(1);
  expect(moveRequests[0]).toEqual({
    paths: ['Finished One (2025)', 'Finished Two.mkv'],
    destination: 'done',
  });
  await expect(page.locator('#notice')).toContainText('Moved 2 item(s) to done');
  await page.locator('#library-quick-batch-import').click();
  await expect(page.locator('.workbench-sheet')).toBeVisible();
  expect(f.errors).toEqual([]);
});

test('UI unification: in-app prompt dialog, search active chips, global Esc/slash shortcuts & theme switch (#53-#58)', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 844 });
  const savedViews = [];
  const f = await fixture(page, {
    url: '/?view=discover',
    searchOptions: initialSearchOptions(),
  });
  await page.route('**/api/saved-views*', async route => {
    if (route.request().method() === 'POST') {
      const body = JSON.parse(route.request().postData() || '{}');
      const item = { id: 'sv-1', ...body };
      savedViews.push(item);
      return route.fulfill({ json: { item } });
    }
    return route.fulfill({ json: { items: savedViews } });
  });

  // #57: Resource search active filter chips appear when changing sort/category and clear cleanly.
  await page.locator('#search-sort').selectOption('seeders');
  await expect(page.locator('#search-active-chips')).toBeVisible();
  await expect(page.locator('#search-active-chips')).toContainText('Most seeders');
  await page.locator('#search-active-chips [data-search-chip="sort"]').click();
  await expect(page.locator('#search-sort')).toHaveValue('provider');
  await expect(page.locator('#search-active-chips')).toBeHidden();

  // #54: Saved view uses in-app themed <dialog id="prompt-dialog"> instead of window.prompt().
  await page.locator('.main-nav [data-view="movies"]').click();
  await page.locator('#movies-more-filters').click();
  await page.locator('[data-action-save-view="discovery"]').click();
  await expect(page.locator('#prompt-dialog')).toBeVisible();
  await page.locator('#prompt-input').fill('Weekend Picks');
  await page.locator('#prompt-submit').click();
  await expect(page.locator('#prompt-dialog')).toBeHidden();
  await expect.poll(() => savedViews.length).toBe(1);
  expect(savedViews[0].name).toBe('Weekend Picks');

  // #57: Esc exits Downloads selection mode cleanly.
  await page.locator('.main-nav [data-view="library"]').click();
  await page.locator('#library-select').click();
  await expect(page.locator('#library-selection')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('#library-selection')).toBeHidden();

  // #57 + #58: '/' focuses Settings search and Light/Dark theme switch sets html[data-theme].
  await page.locator('#settings-button').click();
  await page.locator('#settings-title').click();
  await page.keyboard.press('/');
  await expect(page.locator('#settings-search')).toBeFocused();
  await page.locator('#settings-tabs [data-settings-tab="ecosystem"]').click();
  await page.locator('#settings-integrations-root').getByRole('radio', { name: 'Light', exact: true }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  // Light theme active controls must never render near-black blocks or black-on-black text (wait for 180ms color transition).
  await expect.poll(() => page.evaluate(() => {
    const parseLum = bg => {
      const m = (bg || '').match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/);
      return m ? (0.2126 * +m[1] + 0.7152 * +m[2] + 0.0722 * +m[3]) / 255 : 1;
    };
    const activeTab = document.querySelector('#settings-tabs button.active');
    return activeTab ? parseLum(getComputedStyle(activeTab).backgroundColor) : 1;
  })).toBeGreaterThan(0.75);
  await expect.poll(() => page.evaluate(() => {
    const parseLum = bg => {
      const m = (bg || '').match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/);
      return m ? (0.2126 * +m[1] + 0.7152 * +m[2] + 0.0722 * +m[3]) / 255 : 1;
    };
    const segThumb = document.querySelector('.language-switch .segmented-control');
    return segThumb ? parseLum(getComputedStyle(segThumb, '::before').backgroundColor) : 1;
  })).toBeGreaterThan(0.85);

  // All 5 primary views must expose a visible Row-1 h2 aligned at the same top-left coordinates.
  const headers = [];
  for (const [view, sel] of [
    ['movies', '#movies-title'],
    ['discover', '#discover-view .page-top-bar h2'],
    ['library', '#library-heading-title'],
    ['media', '#media-view .page-top-bar h2'],
    ['settings', '#settings-title'],
  ]) {
    if (view === 'settings') await page.locator('#settings-button').click();
    else await page.locator(`.main-nav [data-view="${view}"]`).click();
    const box = await page.locator(sel).boundingBox();
    expect(box, `Visible Row-1 h2 missing on ${view}`).not.toBeNull();
    headers.push({ view, x: box.x, y: box.y });
  }
  for (const h of headers.slice(1)) {
    expect(Math.abs(h.x - headers[0].x), `${h.view} h2 x mismatch`).toBeLessThanOrEqual(4);
    expect(Math.abs(h.y - headers[0].y), `${h.view} h2 y mismatch`).toBeLessThanOrEqual(12);
  }

  // All 4 primary browsing views (Movies, Resource search, Downloads, Media library) must keep sticky headers pinned below .app-header on scroll.
  for (const [view, sel] of [
    ['movies', '#movies-view .movies-heading.page-top-bar'],
    ['discover', '#discover-view .discover-heading.page-top-bar'],
    ['library', '#library-view .library-heading'],
    ['media', '#media-view .media-review-heading.page-top-bar'],
  ]) {
    await page.locator(`.main-nav [data-view="${view}"]`).click();
    const stickyCheck = await page.evaluate(selector => {
      const el = document.querySelector(selector);
      const appHeader = document.querySelector('.app-header');
      const section = el?.closest('section');
      if (!el || !appHeader || !section) return null;
      const prevMinHeight = section.style.minHeight;
      section.style.minHeight = '2200px';
      window.scrollTo(0, 600);
      const pos = getComputedStyle(el).position;
      const top = el.getBoundingClientRect().top;
      const headerBottom = appHeader.getBoundingClientRect().bottom;
      window.scrollTo(0, 0);
      section.style.minHeight = prevMinHeight;
      return { pos, top, headerBottom };
    }, sel);
    expect(stickyCheck, `Sticky header missing on ${view}`).not.toBeNull();
    expect(stickyCheck.pos, `${view} header should be position: sticky`).toBe('sticky');
    expect(Math.abs(stickyCheck.top - stickyCheck.headerBottom), `${view} sticky header did not stay pinned under app-header`).toBeLessThanOrEqual(3);
  }

  // Custom themed recent-search combobox replaces native browser autocomplete on all primary search inputs.
  await page.evaluate(() => {
    localStorage.setItem('cloud-torrent:search-history:v1', JSON.stringify(['Arrival 2160p', 'Dune Part Two']));
    localStorage.setItem('cloud-torrent:library-search-history:v1', JSON.stringify(['Interstellar', 'Inception']));
  });
  await page.locator('.main-nav [data-view="discover"]').click();
  await expect(page.locator('#search-query')).toHaveAttribute('autocomplete', 'off');
  await page.locator('#search-query').click();
  const discoverMenu = page.locator('#search-query-history-menu');
  await expect(discoverMenu).toBeVisible();
  await expect(discoverMenu).toContainText('Arrival 2160p');
  await expect(discoverMenu).toContainText('Dune Part Two');
  // Live filtering + highlight + remove single entry
  await page.locator('#search-query').fill('dune');
  await expect(discoverMenu.locator('.search-history-match')).toHaveText('Dune');
  await page.locator('#search-query').fill('');
  await discoverMenu.locator('[data-history-remove="Arrival 2160p"]').click();
  await expect(discoverMenu).not.toContainText('Arrival 2160p');
  await expect(discoverMenu).toContainText('Dune Part Two');
  await page.keyboard.press('Escape');
  await expect(discoverMenu).toBeHidden();
  // Downloads search box also opens custom themed history dropdown and supports keyboard ArrowDown + Enter
  await page.locator('.main-nav [data-view="library"]').click();
  await expect(page.locator('#library-filter')).toHaveAttribute('autocomplete', 'off');
  await page.locator('#library-filter').click();
  const libMenu = page.locator('#library-filter-history-menu');
  await expect(libMenu).toBeVisible();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page.locator('#library-filter')).toHaveValue('Interstellar');
  await expect(libMenu).toBeHidden();
  await page.locator('#library-filter').fill('');

  await page.locator('#settings-button').click();
  // Live production observability panel in Settings → Diagnostics (mocked diagnostics snapshot).
  await page.route('**/api/diagnostics', route => route.fulfill({
    json: {
      version: '0.1.115',
      runtime: 'go1.27.5',
      goroutines: 42,
      uptimeSeconds: 3665,
      memory: { heapAllocBytes: 24 * 1024 * 1024, heapInuseBytes: 32 * 1024 * 1024, gcCycles: 18 },
      http: {
        Total: 250, Active: 1, Failed: 1, Panics: 0, Slow: 0,
        routes: [{ method: 'GET', route: '/api/state', count: 120, errors4xx: 0, errors5xx: 0, p50Ms: 3.2, p95Ms: 11.4 }],
      },
      telemetry: {
        totalEvents: 12,
        totalErrors: 0,
        vitals: { fcp: { samples: 2, p50Ms: 280, p95Ms: 410 } },
        recentErrors: [],
      },
    },
  }));
  await page.locator('#settings-tab-general').click();
  await page.locator('#settings-panel-general details.settings-advanced summary', { hasText: 'Diagnostics' }).click();
  await expect(page.locator('.obs-kpi-grid')).toBeVisible();
  await expect(page.locator('.obs-kpi-grid')).toContainText('1h 1m');
  await expect(page.locator('.obs-kpi-grid')).toContainText('FCP 410ms');
  await expect(page.locator('.obs-table')).toContainText('GET /api/state');
  await expect(page.locator('a[href="/metrics"]')).toBeVisible();

  await page.locator('#settings-tabs [data-settings-tab="ecosystem"]').click();
  await page.locator('#settings-integrations-root').getByRole('radio', { name: 'Dark', exact: true }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  expect(f.errors).toEqual([]);
});


