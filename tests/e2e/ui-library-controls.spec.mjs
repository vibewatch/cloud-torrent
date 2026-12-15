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

test('server statuses, upload metrics and persistent health warnings survive ordinary notifications', async ({ page }) => {
  const f = await fixture(page);
  Object.assign(f.state.Torrents.abc, { Status: 'waiting', ETASeconds: -1, UploadRate: 2048, Uploaded: 4096, ActivePeers: 0, TotalPeers: 5, SelectedSize: 1000 });
  f.state.Health = { Status: 'degraded', Warnings: ['Disk space is running low <safe>'], DiskFree: 512 };
  f.state.Stats.System.diskFree = 256;
  await expect(page.locator('#library .library-entry[data-hash="abc"]')).toContainText('Waiting for peers');
  await expect(page.locator('#library .library-transfer-meta')).toContainText('ETA unknown');
  await expect(page.locator('#library .library-transfer-meta')).toContainText('↑ 2.0 KB/s');
  await expect(page.locator('#library .library-transfer-meta')).toContainText('0 / 5 peers');
  await expect(page.locator('#stat-storage')).toHaveText('256 B');
  await expect(page.locator('#stat-disk')).toHaveText('of 4.0 KB');
  await expect(page.locator('#health-warning')).toHaveText('Disk space is running low <safe>');
  await page.locator('#health-warning').evaluate(node => {
    window.warningMutations = 0;
    new MutationObserver(() => window.warningMutations++).observe(node, { childList: true, characterData: true, subtree: true });
  });
  Object.assign(f.state.Torrents.abc, { Status: 'downloading', ETASeconds: 90 });
  await expect(page.locator('#library .library-transfer-meta')).toContainText('ETA 2m');
  Object.assign(f.state.Torrents.abc, { Status: 'selected-complete', SelectedSize: 500, SelectedDownloaded: 500 });
  await expect(page.locator('#library .library-transfer-meta')).toContainText('4.0 KB uploaded');
  await page.locator('[data-library-scope="downloading"]').click();
  await expect(page.locator('#library .library-entry')).toHaveCount(0);
  await page.locator('[data-library-scope="all"]').click();
  await page.locator('#torrent-source').fill('https://example.test/notification.torrent');
  await page.locator('#add-form button[type="submit"]').click();
  await expect(page.locator('#notice')).toContainText('Torrent added');
  await page.getByRole('button', { name: 'Dismiss notification' }).click();
  await expect(page.locator('#health-warning')).toBeVisible();
  expect(await page.evaluate(() => window.warningMutations)).toBe(0);
  Object.assign(f.state.Torrents.abc, { Status: 'metadata', Percent: 100 });
  await expect(page.locator('#library .library-entry[data-hash="abc"]')).toContainText('Fetching metadata');
  await expect(page.locator('#library .library-transfer-meta')).not.toContainText('100.0%');
});
test('resume all sends one start command and disables itself when all transfers resume', async ({ page }) => {
  const state = initialState();
  state.Torrents.abc.Started = false;
  state.Torrents.other = { InfoHash: 'other', Name: 'Another transfer', Loaded: true, Started: false, Percent: 0 };
  await fixture(page, { state });
  let calls = 0;
  await page.route('**/api/torrents*', async route => {
    calls++;
    expect(route.request().method()).toBe('POST');
    expect(route.request().postData()).toBe('start');
    expect(new URL(route.request().url()).searchParams.get('unfinished')).toBe('1');
    for (const torrent of Object.values(state.Torrents)) torrent.Started = true;
    await route.fulfill({ body: 'OK' });
  });
  await expect(page.locator('#pause-all')).toBeDisabled();
  await page.locator('#resume-all').click();
  await expect(page.locator('#pause-all')).toBeEnabled();
  await expect(page.locator('#resume-all')).toBeDisabled();
  expect(calls).toBe(1);
});
test('recoverable torrent errors offer Retry and Resume all even while Started remains true', async ({ page }) => {
  const f = await fixture(page);
  f.state.Torrents.abc.Error = 'Cannot persist metadata';
  await expect(page.locator('#library').getByRole('button', { name: 'Retry', exact: true })).toBeVisible();
  await expect(page.locator('#resume-all')).toBeEnabled();
  await page.locator('#library').getByRole('button', { name: 'Retry', exact: true }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/torrent' && call.body === 'start:abc').length).toBe(1);
  f.state.Torrents.abc.Error = '';
  f.state.Torrents.abc.Status = 'error';
  await expect(page.locator('#library .torrent-error')).toHaveCount(0);
  await expect(page.locator('#library').getByRole('button', { name: 'Retry', exact: true })).toBeVisible();
  await expect(page.locator('#resume-all')).toBeEnabled();
  await page.locator('#resume-all').click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/torrents' && call.body === 'start').length).toBe(1);
  expect(f.calls.some(call => call.path === '/api/torrent' && call.body === 'stop:abc')).toBe(false);
});
test('arbitrary byte limits load as valid fractional KiB/s and edits round to integer bytes', async ({ page }) => {
  const state = initialState();
  Object.assign(state.Config, { DownloadRateLimit: 1001, UploadRateLimit: 1 });
  const f = await fixture(page, { state });
  await page.locator('#settings-button').click();
  const down = page.getByLabel('Download limit (KiB/s)'), up = page.getByLabel('Upload limit (KiB/s)');
  await expect(down).toHaveValue(String(1001 / 1024));
  await expect(up).toHaveValue(String(1 / 1024));
  expect(await page.locator('#settings-form').evaluate(form => form.checkValidity())).toBe(true);
  await down.fill('0.0014');
  await up.fill('0.0015');
  expect(await page.locator('#settings-form').evaluate(form => form.checkValidity())).toBe(true);
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.locator('#settings-dialog')).toBeVisible();
  expect(JSON.parse(f.calls.find(call => call.path === '/api/configure').body)).toMatchObject({ DownloadRateLimit: 1, UploadRateLimit: 2 });
});
for (const width of [1440, 800, 390, 320]) test(`file explorer has quiet hover and responsive columns at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const longName = 'A very long documentary filename with release and language information '.repeat(4) + '.mp4';
  const f = await fixture(page, { url: '/?view=library', state: { Torrents: {}, Downloads: {
    Directory: true, Children: [
      { Name: 'Documentaries', Directory: true, Modified: '2026-09-20T12:00:00Z', Children: [] },
      { Name: longName, Size: 1024 * 1024, Modified: '2026-09-21T12:00:00Z' },
      { Name: 'notes.txt', Size: 200 },
    ],
  } } });
  const folder = page.getByRole('button', { name: 'Documentaries', exact: true });
  const file = page.getByRole('button', { name: `Play ${longName}`, exact: true });
  await expect(page.locator('#library .row-title').first()).toHaveText('Documentaries');
  for (const target of [folder, file]) {
    const before = await target.boundingBox();
    const icon = target.locator('.library-file-icon');
    const iconBefore = await icon.evaluate(node => {
      const style = getComputedStyle(node);
      return { background: style.backgroundColor, color: style.color, transform: style.transform };
    });
    const titleColor = await target.locator('.row-title').evaluate(node => getComputedStyle(node).color);
    await target.hover();
    await expect(target).toHaveCSS('box-shadow', 'none');
    await expect(target).toHaveCSS('border-top-width', '0px');
    await expect(target).toHaveCSS('outline-style', 'none');
    expect(await target.boundingBox()).toEqual(before);
    expect(await icon.evaluate(node => {
      const style = getComputedStyle(node);
      return { background: style.backgroundColor, color: style.color, transform: style.transform };
    })).toEqual(iconBefore);
    await expect(target.locator('.row-title')).toHaveCSS('color', titleColor);
  }
  expect(await file.locator('.row-title').evaluate(node => node.scrollWidth > node.clientWidth)).toBe(true);
  await expect(page.locator('.library-columns')).toHaveCount(0);
  await expect(file.locator('.library-item-meta')).toBeVisible();
  await expect(file.locator('.library-item-meta')).toContainText('1.0 MB');
  expect((await folder.boundingBox()).height).toBeGreaterThanOrEqual(44);
  if (width >= 800) {
    const endCheck = await page.evaluate(() => {
      const row = document.querySelector('#library .library-row');
      const end = row?.querySelector('.library-row-end');
      if (!row || !end) return 999;
      const rr = row.getBoundingClientRect();
      const er = end.getBoundingClientRect();
      const padRight = parseFloat(getComputedStyle(row).paddingRight) || 0;
      return Math.abs((rr.right - padRight) - er.right);
    });
    expect(endCheck).toBeLessThanOrEqual(2);
  }
  await folder.focus();
  await page.keyboard.press('Tab');
  await page.keyboard.press('Shift+Tab');
  await expect(folder).toBeFocused();
  await expect(folder).toHaveCSS('outline-style', 'solid');
  await page.locator('#library-select').click();
  await page.getByRole('button', { name: 'Select Documentaries', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Select Documentaries', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#library-select').click();
  await page.getByRole('button', { name: 'Actions for notes.txt', exact: true }).click();
  await expect(page.locator('.file-action-list:popover-open')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: test.info().outputPath(`file-explorer-${width}.png`) });
  expect(f.errors).toEqual([]);
});
test('file explorer collapses columns inside a narrow desktop pane', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const f = await fixture(page, { url: '/?view=library' });
  await page.locator('#library-view').evaluate(node => { node.style.width = '540px'; });
  await expect(page.locator('.library-columns')).toHaveCount(0);
  const target = page.getByRole('button', { name: 'Play song.mp3', exact: true });
  await expect(target.locator('.library-item-meta')).toBeVisible();
  expect(await page.locator('#library-view').evaluate(node => node.scrollWidth <= node.clientWidth)).toBe(true);
  expect(f.errors).toEqual([]);
});
for (const width of [1440, 390, 320]) test(`file manager navigates one directory at a time at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 844 });
  const f = await fixture(page, {
    url: '/?view=movies',
    state: { Capabilities: { Library: true }, Downloads: null },
    library: (route, url) => {
      const path = url.searchParams.get('path');
      const items = path ? [{ Name: 'Episode 2.mp4', Path: `${path}/Episode 2.mp4`, Ready: true, Size: 100 }] :
        [{ Name: 'Series & films', Path: 'Series & films', Directory: true, Ready: true }];
      return route.fulfill({ json: { path, items, total: items.length } });
    },
  });
  expect(f.calls.filter(call => call.path === '/api/library')).toHaveLength(0);
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Media library', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Downloads', exact: true })).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('#media-view')).toBeHidden();
  await page.getByRole('button', { name: 'Series & films', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Series & films', exact: true })).toHaveAttribute('aria-expanded', 'true');
  await page.getByRole('button', { name: 'Actions for Series & films', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Open folder', exact: true }).click();
  await expect(page.locator('#library > .library-entry')).toHaveCount(1);
  await expect(page.getByRole('button', { name: 'Play Episode 2.mp4' })).toBeVisible();
  await expect(page.locator('#library-breadcrumbs')).toContainText('Series & films');
  expect(new URL(page.url()).searchParams.get('path')).toBe('Series & films');
  await page.goBack();
  await expect(page.getByRole('button', { name: 'Series & films', exact: true })).toBeVisible();
  await page.goForward();
  await expect(page.getByRole('button', { name: 'Play Episode 2.mp4' })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.reload();
  await expect(page.getByRole('button', { name: 'Play Episode 2.mp4' })).toBeVisible();
  await page.locator('#library-up').click();
  await expect(page.getByRole('button', { name: 'Series & films', exact: true })).toBeVisible();
  expect(f.errors).toEqual([]);
});
for (const width of [1440, 390, 320]) test(`library tree keeps parents and siblings actionable with floating menus at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 820 });
  const pages = {
    '': [{ Name: 'Series', Path: 'Series', Directory: true, Ready: true }, { Name: 'Other', Path: 'Other', Directory: true, Ready: true }],
    Series: [{ Name: 'Season 1', Path: 'Series/Season 1', Directory: true, Ready: true }],
    'Series/Season 1': [{ Name: 'Episode.mp4', Path: 'Series/Season 1/Episode.mp4', Ready: true }],
    Other: [],
  };
  const f = await fixture(page, { url: '/?view=library', state: { Capabilities: { Library: true }, Downloads: null, Torrents: {} },
    library: (route, url) => {
      const items = pages[url.searchParams.get('path')] || [];
      return route.fulfill({ json: { items, total: items.length } });
    },
  });
  await expect(page.getByRole('button', { name: 'Series', exact: true })).toHaveAttribute('aria-expanded', 'false');
  expect(f.calls.filter(call => call.path === '/api/library')).toHaveLength(1);
  await page.getByRole('button', { name: 'Series', exact: true }).click();
  await page.getByRole('button', { name: 'Season 1', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Play Episode.mp4', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Other', exact: true })).toBeVisible();
  expect(new URL(page.url()).searchParams.has('path')).toBe(false);
  const row = page.locator('[data-key="Series"] > .library-row'), sibling = page.locator('[data-key="Other"] > .library-row');
  const before = await row.boundingBox(), siblingBefore = await sibling.boundingBox();
  const trigger = row.getByRole('button', { name: 'Actions for Series', exact: true });
  await trigger.click();
  const menu = row.getByRole('menu');
  await expect(menu).toBeVisible();
  expect(await row.boundingBox()).toEqual(before);
  expect(await sibling.boundingBox()).toEqual(siblingBefore);
  const bounds = await menu.boundingBox();
  expect(bounds.x).toBeGreaterThanOrEqual(0);
  expect(bounds.x + bounds.width).toBeLessThanOrEqual(width);
  expect(bounds.width).toBeLessThan(190);
  expect(await menu.evaluate(node => node.scrollWidth <= node.clientWidth)).toBe(true);
  await page.waitForTimeout(2200);
  await expect(menu).toBeVisible();
  expect(await row.boundingBox()).toEqual(before);
  await page.keyboard.press('End');
  await expect(menu.getByRole('menuitem', { name: 'Delete', exact: true })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(trigger).toBeFocused();
  await expect(menu).toBeHidden();
  await trigger.click();
  await page.mouse.click(2, 2);
  await expect(menu).toBeHidden();
  await trigger.click();
  await menu.getByRole('menuitem', { name: 'Details', exact: true }).click();
  await expect(page.locator('#library-details')).toContainText('Series');
  await page.getByRole('button', { name: 'Close details' }).click();
  await page.getByRole('button', { name: 'Other', exact: true }).click();
  await expect(page.locator('[data-key="Other"]')).toContainText('Empty folder');
  await page.locator('#library-refresh').click();
  await expect(page.getByRole('button', { name: 'Play Episode.mp4', exact: true })).toBeVisible();
  await trigger.click();
  await page.screenshot({ path: test.info().outputPath(`library-tree-menu-${width}.png`), fullPage: true });
  const deletes = [];
  await page.route('**/download/Series*', route => {
    deletes.push(route.request().method());
    pages[''] = pages[''].filter(item => item.Path !== 'Series');
    return route.fulfill({ status: 204 });
  });
  await menu.getByRole('menuitem', { name: 'Delete', exact: true }).click();
  await expect(page.locator('#confirm-message')).toContainText('and all its contents');
  await page.getByRole('button', { name: 'Delete permanently' }).click();
  await expect(page.locator('[data-key="Series"]')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Other', exact: true })).toBeVisible();
  expect(deletes).toEqual(['DELETE']);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(f.errors).toEqual([]);
});
test('tree collapse ignores late children and expanded pagination survives refresh', async ({ page }) => {
  let release, delay = true, failMore = true;
  const f = await fixture(page, { url: '/?view=library', state: { Capabilities: { Library: true }, Downloads: null, Torrents: {} },
    library: async (route, url) => {
      if (!url.searchParams.get('path')) return route.fulfill({ json: { items: [{ Name: 'A', Path: 'A', Directory: true }], total: 1 } });
      if (delay) await new Promise(resolve => { release = resolve; });
      const more = url.searchParams.has('cursor');
      if (more && failMore) return route.fulfill({ status: 503, body: 'Temporary directory error' });
      return route.fulfill({ json: { items: [{ Name: more ? 'second.txt' : 'first.txt', Path: `A/${more ? 'second' : 'first'}.txt` }], total: 2, nextCursor: more ? '' : 'next' } });
    },
  });
  const folder = page.getByRole('button', { name: 'A', exact: true });
  await folder.click();
  await expect.poll(() => !!release).toBe(true);
  await folder.click();
  delay = false;
  release();
  await expect(page.locator('[data-key="A/first.txt"]')).toHaveCount(0);
  await folder.click();
  await page.getByRole('button', { name: 'Load more', exact: true }).click();
  await expect(page.locator('[data-key="A"]')).toContainText('Temporary directory error');
  failMore = false;
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.locator('[data-key="A/second.txt"]')).toBeVisible();
  await page.locator('#library-refresh').click();
  await expect(page.locator('[data-key="A/second.txt"]')).toBeVisible();
  await expect(folder).toHaveAttribute('aria-expanded', 'true');
  await page.locator('#library-select').click();
  await page.locator('#library-select-all').click();
  const deletes = [];
  await page.route('**/download/A*', route => { deletes.push(new URL(route.request().url()).pathname); return route.fulfill({ status: 204 }); });
  await page.locator('#library-delete-selected').click();
  await page.locator('#confirm-delete').click();
  await expect(page.locator('#confirm-dialog')).toBeHidden();
  expect(deletes).toEqual(['/download/A']);
  expect(f.errors).toEqual([]);
});
test('folder search reaches unloaded items and ignores late responses', async ({ page }) => {
  let release;
  const f = await fixture(page, { url: '/?view=library&path=Shelf',
    state: { Capabilities: { Library: true }, Downloads: null },
    library: async (route, url) => {
      const query = url.searchParams.get('q') || '';
      if (query === 'old') await new Promise(resolve => { release = resolve; });
      const name = query ? `${query}.txt` : 'first.txt';
      return route.fulfill({ json: { items: [{ Name: name, Path: `Shelf/${name}`, Ready: true }], total: query ? 1 : 1000, nextCursor: query ? '' : 'next' } });
    },
  });
  await expect(page.locator('#library-count')).toHaveText('1 / 1000');
  await page.locator('#library-filter').fill('old');
  await expect.poll(() => !!release).toBe(true);
  await page.locator('#library-filter').fill('new');
  release();
  await expect(page.locator('#library')).toContainText('new.txt');
  await expect(page.locator('#library')).not.toContainText('old.txt');
  await expect(page.locator('#library-count')).toHaveText('1 / 1');
  await expect(page.locator('#library-filter')).toBeFocused();
  const requests = f.calls.filter(call => call.path === '/api/library');
  expect(requests.every(call => new URLSearchParams(call.query).get('path') === 'Shelf')).toBe(true);
  expect(requests.some(call => new URLSearchParams(call.query).get('q') === 'new')).toBe(true);
  await page.locator('#library-filter-clear').click();
  await expect(page.locator('#library')).toContainText('first.txt');
  expect(f.errors).toEqual([]);
});
test('folder pages preserve cursors and loaded rows through retry and refresh', async ({ page }) => {
  let failed = false, failRefresh = false;
  const f = await fixture(page, { url: '/?view=library&path=Shelf', state: { Capabilities: { Library: true }, Downloads: null },
    library: (route, url) => {
      const cursor = url.searchParams.get('cursor');
      if (failRefresh || cursor && !failed) {
        failed = true;
        return route.fulfill({ status: 503, body: 'Storage unavailable' });
      }
      if (cursor) expect(cursor).toBe('opaque +/?=&');
      return route.fulfill({ json: { items: [{ Name: cursor ? 'second.txt' : 'first.txt', Path: `Shelf/${cursor ? 'second' : 'first'}.txt`, Ready: true }],
        total: 2, nextCursor: cursor ? '' : 'opaque +/?=&' } });
    },
  });
  await page.getByRole('button', { name: 'Load more', exact: true }).click();
  await expect(page.locator('#library .library-entry')).toHaveCount(1);
  await expect(page.getByRole('button', { name: 'Retry', exact: true })).toBeFocused();
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.locator('#library .library-entry')).toHaveCount(2);
  failRefresh = true;
  await page.locator('#library-refresh').click();
  await expect(page.locator('#library')).toContainText('Storage unavailable');
  await expect(page.locator('#library .library-entry')).toHaveCount(2);
  failRefresh = false;
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.locator('#library')).not.toContainText('Storage unavailable');
  await expect(page.locator('#library .library-entry')).toHaveCount(2);
  expect(f.errors).toEqual([]);
});
test('folder navigation cancels slow requests and deep links load only the target', async ({ page }) => {
  let release;
  const f = await fixture(page, { url: '/?view=library&path=A/nested', state: { Capabilities: { Library: true }, Downloads: null },
    library: async (route, url) => {
      const path = url.searchParams.get('path');
      if (path === 'A/nested') await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: { items: [{ Name: 'file.txt', Path: `${path}/file.txt`, Ready: true }], total: 1 } });
    },
  });
  await expect.poll(() => !!release).toBe(true);
  const polls = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(polls);
  expect(f.calls.filter(call => call.path === '/api/library')).toHaveLength(1);
  await page.locator('#library-up').click();
  release();
  await expect(page.locator('[data-key="A/file.txt"]')).toBeVisible();
  await expect(page.locator('[data-key="A/nested/file.txt"]')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});
test('partial audio readiness refreshes loaded pages without cancelling slow scans or moving rows', async ({ page }) => {
  let verified = false, release;
  let scans = 0;
  const f = await fixture(page, { url: '/?view=library&path=Album',
    state: { Capabilities: { Library: true }, Downloads: null,
      Torrents: { abc: { InfoHash: 'abc', Loaded: true, Ready: false, SelectedReady: false, Status: 'downloading' } } },
    library: async (route, url) => {
      scans++;
      const more = !!url.searchParams.get('cursor');
      if (verified && !more && !release) await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: { items: [{ Name: more ? 'track.mp3' : 'notes.txt', Path: `Album/${more ? 'track.mp3' : 'notes.txt'}`, Ready: more ? verified : true }],
        total: 2, nextCursor: more ? '' : 'second-page' } });
    },
  });
  await page.getByRole('button', { name: 'Load more', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Details for track.mp3', exact: true })).toBeVisible();
  await page.locator('[data-key="Album/track.mp3"]').evaluate(row => {
    window.audioRow = row;
    window.audioScroll = scrollY;
    window.libraryLoadingFlashes = 0;
    new MutationObserver(records => {
      for (const record of records) for (const node of record.addedNodes) {
        if (node.textContent?.includes('Loading files')) window.libraryLoadingFlashes++;
      }
    }).observe(document.querySelector('#library'), { childList: true, subtree: true });
  });
  verified = true;
  await expect.poll(() => !!release, { timeout: 10000 }).toBe(true);
  await expect(page.locator('#library-view').getByText('Loading files…', { exact: true })).toHaveCount(0);
  await expect(page.locator('#library')).toHaveAttribute('aria-busy', 'false');
  await expect(page.locator('#library-refresh')).toBeEnabled();
  const before = scans;
  const polls = f.polls();
  await expect.poll(f.polls, { timeout: 10000 }).toBeGreaterThan(polls + 2);
  expect(scans).toBe(before);
  await expect(page.locator('#library .library-entry')).toHaveCount(2);
  release();
  await expect(page.getByRole('button', { name: 'Play track.mp3', exact: true })).toBeVisible();
  expect(await page.evaluate(() => ({
    same: window.audioRow === document.querySelector('[data-key="Album/track.mp3"]'),
    scroll: scrollY - window.audioScroll,
    flashes: window.libraryLoadingFlashes,
  }))).toEqual({ same: true, scroll: 0, flashes: 0 });
  await expect(page.locator('#library-count')).toHaveText('2 / 2');
  await page.locator('.main-nav [data-view="movies"]').click();
  const finished = scans, after = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(after + 1);
  expect(scans).toBe(finished);
  expect(f.errors).toEqual([]);
});

test('file readiness refreshes on verification and changing storage resets navigation', async ({ page }) => {
  let verified = false, moved = false;
  const f = await fixture(page, { url: '/?view=library&path=films',
    state: { Capabilities: { Library: true }, Downloads: null,
      Torrents: { abc: { InfoHash: 'abc', Loaded: true, Ready: false, SelectedReady: false, Status: 'checking' } } },
    library: (route, url) => route.fulfill({ json: { items: moved ?
      [{ Name: 'new.txt', Path: 'new.txt', Ready: true }] :
      [{ Name: 'film.mkv', Path: 'films/film.mkv', Ready: verified }], total: 1 } }),
  });
  await expect(page.getByRole('button', { name: 'Details for film.mkv', exact: true })).toBeVisible();
  verified = true;
  Object.assign(f.state.Torrents.abc, { Ready: true, SelectedReady: true, Status: 'complete' });
  await expect(page.getByRole('button', { name: 'Play film.mkv', exact: true })).toBeVisible();
  moved = true;
  f.state.Config.DownloadDirectory = './new-downloads';
  await expect(page.locator('[data-key="new.txt"]')).toBeVisible();
  expect(new URL(page.url()).searchParams.has('path')).toBe(false);
  expect(f.errors).toEqual([]);
});
test('leaving files cancels an in-flight scan and returning resumes it', async ({ page }) => {
  let release, calls = 0;
  const f = await fixture(page, { url: '/?view=library&path=Shelf', state: { Capabilities: { Library: true }, Downloads: null },
    library: async route => {
      if (++calls === 1) await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: { items: [{ Name: 'file.txt', Path: 'Shelf/file.txt', Ready: true }], total: 1 } });
    },
  });
  await expect.poll(() => !!release).toBe(true);
  await page.locator('.main-nav').getByRole('button', { name: 'Movies & TV', exact: true }).click();
  release();
  await expect(page.locator('#library-view')).toBeHidden();
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await expect(page.locator('[data-key="Shelf/file.txt"]')).toBeVisible();
  expect(calls).toBe(2);
  expect(f.errors).toEqual([]);
});
test('library file details do not trigger downloads and multiselect deletion is retryable', async ({ page }) => {
  const items = ['a.txt', 'b.txt'].map(Name => ({ Name, Path: Name, Ready: true, Size: 42 }));
  const f = await fixture(page, { url: '/?view=library', state: { Capabilities: { Library: true }, Downloads: null, Torrents: {} },
    library: route => route.fulfill({ json: { items: [...items], total: items.length } }),
  });
  let attempts = 0;
  await page.route('**/download/**', route => {
    const name = decodeURIComponent(new URL(route.request().url()).pathname.slice('/download/'.length));
    expect(route.request().method()).toBe('DELETE');
    if (++attempts === 2) return route.fulfill({ status: 503, body: 'Delete failed' });
    items.splice(items.findIndex(item => item.Name === name), 1);
    return route.fulfill({ status: 204 });
  });
  await page.getByRole('button', { name: 'Details for a.txt', exact: true }).click();
  await expect(page.locator('#library-details')).toContainText('42 B');
  expect(attempts).toBe(0);
  await page.getByRole('button', { name: 'Close details', exact: true }).click();
  await page.locator('#library-select').click();
  await page.locator('#library-select-all').click();
  await expect(page.locator('#library-selected-count')).toHaveText('2 selected');
  await page.locator('#library-delete-selected').click();
  await page.locator('#confirm-delete').click();
  await expect(page.locator('#confirm-error')).toContainText('Delete failed');
  await expect(page.locator('#library-selected-count')).toHaveText('1 selected');
  await page.locator('#confirm-delete').click();
  await expect(page.locator('#confirm-dialog')).toBeHidden();
  await expect(page.locator('#library .library-entry')).toHaveCount(0);
  expect(attempts).toBe(3);
  expect(f.errors).toEqual([]);
});
test('completed downloads remain accessible via scope filters without deleting data and verification remains visible', async ({ page }) => {
  const state = initialState();
  state.Downloads.Children.push({ Name: 'Done', Path: 'Done', Size: 1000, Ready: true });
  state.Torrents = {
    done: { InfoHash: 'done', Name: 'Done', RootPath: 'Done', Loaded: true, Started: true, Ready: true, SelectedReady: true, Status: 'seeding' },
    checking: { InfoHash: 'checking', Name: 'Checking', Loaded: true, Started: true, Ready: false, SelectedReady: false, Percent: 100, Status: 'checking' },
  };
  const f = await fixture(page, { state });
  await page.locator('[data-library-scope="downloading"]').click();
  await expect(page.locator('#library-count')).toHaveText('1');
  await expect(page.locator('#library')).not.toContainText('Done');
  await expect(page.locator('#library')).toContainText('Checking');
  await page.locator('[data-library-scope="all"]').click();
  await expect(page.locator('#library-count')).toHaveText('5 / 5');
  await expect(page.locator('#library .library-entry').first()).toContainText('Checking');
  await expect(page.locator('#library')).toContainText('Done');
  await expect(page.locator('#library')).toContainText('song.mp3');
  await page.locator('[data-library-scope="downloading"]').click();
  Object.assign(f.state.Torrents.checking, { Ready: true, SelectedReady: true, Status: 'complete' });
  await expect(page.locator('#library .library-entry')).toHaveCount(0);
  await page.locator('[data-library-scope="seeding"]').click();
  await expect(page.locator('#library-count')).toHaveText('2');
  await expect(page.locator('#library .library-entry')).toHaveCount(2);
  expect(f.calls.some(call => call.method === 'DELETE' || call.path === '/api/torrent')).toBe(false);
  await page.locator('[data-library-scope="completed"]').click();
  await expect(page.locator('#library')).toContainText('song.mp3');
  expect(f.errors).toEqual([]);
});
test('settings is a standalone route and saving stays on the configuration page', async ({ page }) => {
  const f = await fixture(page, { url: '/?view=settings', mutation: (route, url, state) => {
    if (url.pathname === '/api/configure') state.Config = JSON.parse(route.request().postData());
    return route.fulfill({ body: 'OK' });
  } });
  await expect(page.locator('#settings-dialog')).toBeVisible();
  for (const id of ['library-workspace', 'library-view', 'movies-view', 'media-view', 'add-dialog']) await expect(page.locator(`#${id}`)).toBeHidden();
  await page.locator('#config-active-limit').fill('3');
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.locator('#notice')).toContainText('saved');
  await expect(page.locator('#settings-dialog')).toBeVisible();
  expect(new URL(page.url()).searchParams.get('view')).toBe('settings');
  await page.reload();
  await expect(page.locator('#config-active-limit')).toHaveValue('3');
  expect(f.errors).toEqual([]);
});
test('custom selects and tooltips replace native browser controls accessibly', async ({ page }) => {
  const f = await fixture(page, { searchOptions: nativeSearchOptions() });
  await expect(page.locator('select:not(.custom-select-native)')).toHaveCount(0);
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  const librarySort = page.locator('.library-sort-field').getByRole('combobox');
  await expect(librarySort).toBeVisible();
  await expect(librarySort).toHaveAccessibleName('Sort files: Name');
  await librarySort.click();
  await expect(page.getByRole('listbox')).toBeVisible();
  await page.getByRole('option', { name: 'Largest first', exact: true }).click();
  await expect(page.locator('#library-sort')).toHaveValue('size');
  await expect(librarySort).toHaveAccessibleName('Sort files: Largest first');
  await librarySort.press('Enter');
  await librarySort.press('Home');
  await librarySort.press('Enter');
  await expect(page.locator('#library-sort')).toHaveValue('name');
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  const category = page.getByRole('combobox', { name: 'Category: All categories', exact: true });
  await expect(category).toBeEnabled();
  await category.click();
  await expect(page.getByRole('option', { name: 'Movies', exact: true })).toBeVisible();
  await page.getByRole('option', { name: 'Movies', exact: true }).click();
  await expect(page.locator('#search-category')).toHaveValue('2000');
  const settings = page.locator('#settings-button');
  await expect(settings).not.toHaveAttribute('title');
  await expect(settings).toHaveAttribute('data-tooltip', 'Settings');
  await settings.hover();
  await expect(page.getByRole('tooltip')).toHaveText('Settings');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('tooltip')).toBeHidden();
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.locator('[data-key="song.mp3"] > .library-row .file-actions-toggle').click();
  const remove = page.locator('[data-key="song.mp3"]').getByRole('menuitem', { name: 'Delete', exact: true });
  await expect(remove).not.toHaveAttribute('title');
  await expect(remove).toHaveText('Delete');
  await expect(page.locator('[title]')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});
for (const language of ['en', 'zh-CN']) test(`custom select labels focus the visible keyboard control (${language})`, async ({ page }) => {
  const f = await fixture(page, { language, url: '/?view=discover' });
  const control = page.locator('[aria-controls="custom-search-category-list"]');
  await expect(control).toBeEnabled();
  await page.locator('label[for="search-category"]').click();
  await expect(control).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(page.locator('#custom-search-category-list')).toBeVisible();
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await expect(page.locator('#search-category')).toHaveValue('8000');
  await expect(control).toBeFocused();
  await page.locator('#search-category').evaluate(select => select.focus());
  await expect(control).toBeFocused();
  expect(f.errors).toEqual([]);
});
test('custom select typeahead skips hidden choices and retains a valid active option', async ({ page }) => {
  const f = await fixture(page, { url: '/?view=library' });
  await page.locator('#library-sort option[value="name"]').evaluate(option => { option.hidden = true; });
  const control = page.locator('[aria-controls="custom-library-sort-list"]');
  await control.click();
  await control.press('End');
  const active = await control.getAttribute('aria-activedescendant');
  await control.press('n');
  await expect(control).toHaveAttribute('aria-activedescendant', active);
  await control.press('Enter');
  await expect(page.locator('#library-sort')).toHaveValue('size');
  await expect(page.locator('#custom-library-sort-list')).toBeHidden();
  expect(f.errors).toEqual([]);
});
test('deep library folders stay usable on narrow mobile screens', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const state = initialState(), parts = Array.from({ length: 12 }, (_, index) => `Folder ${index}`);
  let children = [{ Name: 'a long video file name.mp4', Size: 2000 }];
  for (const Name of [...parts].reverse()) children = [{ Name, Directory: true, Children: children }];
  state.Downloads.Children = children;
  const f = await fixture(page, { state, url: `/?view=library&path=${encodeURIComponent(parts.join('/'))}` });
  const row = page.locator('.library-entry').filter({ has: page.getByText('a long video file name.mp4', { exact: true }) }).last();
  await expect(row.getByRole('button', { name: 'Play a long video file name.mp4', exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  const title = row.locator('.row-title');
  expect((await title.boundingBox()).width).toBeGreaterThan(100);
  await expect(page.locator('#library-breadcrumbs')).toContainText('Folder 11');
  expect(await page.locator('#library-up').evaluate(node => node.getBoundingClientRect().height)).toBeGreaterThanOrEqual(36);
  await page.screenshot({ path: test.info().outputPath('review-library-deep-mobile.png'), fullPage: true });
  expect(f.errors).toEqual([]);
});
for (const language of ['en', 'zh-CN']) for (const width of [1440, 1100, 1024, 900, 768, 681, 680, 390, 320]) {
  test(`Independent media library and file manager navigation at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const f = await fixture(page, { language, url: '/?view=library&path=films',
      mediaLibrary: route => route.fulfill({ json: { items: [] } }) });
    const nav = page.getByRole('navigation', { name: language === 'en' ? 'Main navigation' : '主导航' });
    const labels = language === 'en' ? ['Movies & TV', 'Resource search', 'Downloads', 'Media library'] :
      ['影视发现', '资源搜索', '下载', '媒体库'];
    await expect(nav.locator('button')).toHaveCount(4);
    await expect(page.locator('.app-header #version, .app-header #connection, .header-status')).toHaveCount(0);
    const status = page.locator('#instance-status');
    await expect(status).toBeHidden();
    await page.locator('#instance-status-toggle').click();
    await expect(status.locator('#version')).toHaveText('Cloud Torrent 1.0');
    await expect(status.locator('#system-details')).toContainText('go1.26');
    await expect(status.locator('#system-details')).toBeVisible();
    await expect(page.locator('main > footer')).toHaveCount(0);
    const statusBounds = await status.boundingBox();
    expect(statusBounds.y).toBeGreaterThanOrEqual(0);
    expect(statusBounds.y + statusBounds.height).toBeLessThanOrEqual(900);
    expect(statusBounds.x).toBeGreaterThanOrEqual(0);
    expect(statusBounds.x + statusBounds.width).toBeLessThanOrEqual(width);
    await page.keyboard.press('Escape');
    await expect(page.locator('#instance-status-toggle')).toBeFocused();
    await page.evaluate(() => document.fonts.ready);
    const geometry = await nav.evaluate(node => {
      const boxes = [...node.querySelectorAll('button')].map(button => {
        const box = button.getBoundingClientRect();
        const spans = [...button.children].filter(child => !child.classList.contains('nav-icon') && getComputedStyle(child).display !== 'none');
        return { x: box.x, right: box.right, text: spans.map(span => {
          const range = document.createRange();
          range.selectNodeContents(span);
          const text = range.getBoundingClientRect();
          return { x: text.x, right: text.right };
        }) };
      });
      const brand = document.querySelector('.brand').getBoundingClientRect();
      const actions = document.querySelector('.header-actions').getBoundingClientRect();
      const nav = node.getBoundingClientRect();
      return { boxes, brandRight: brand.right, actionsLeft: actions.left,
        navLeft: nav.left, navRight: nav.right, sameRow: nav.top < brand.bottom && nav.bottom > brand.top };
    });
    geometry.boxes.forEach((box, index) => {
      for (const text of box.text) {
        expect(text.x).toBeGreaterThanOrEqual(box.x);
        expect(text.right).toBeLessThanOrEqual(box.right);
      }
      if (index) expect(box.x).toBeGreaterThanOrEqual(geometry.boxes[index - 1].right);
    });
    expect(geometry.brandRight).toBeLessThanOrEqual(geometry.actionsLeft);
    if (geometry.sameRow) {
      expect(geometry.brandRight).toBeLessThanOrEqual(geometry.navLeft);
      expect(geometry.navRight).toBeLessThanOrEqual(geometry.actionsLeft);
    }
    for (let index = 0; index < labels.length; index++) {
      const button = nav.locator('button').nth(index);
      await expect(button).toHaveAccessibleName(labels[index]);
      const bounds = await button.boundingBox();
      expect(bounds.x).toBeGreaterThanOrEqual(0);
      expect(bounds.x + bounds.width).toBeLessThanOrEqual(width);
      expect(await button.evaluate(node => {
        const rect = node.getBoundingClientRect();
        return node.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2));
      })).toBe(true);
    }
    await expect(page.locator('.collection-tabs, #collection-heading')).toHaveCount(0);
    await expect(nav.locator('[aria-current="page"]')).toHaveAttribute('data-view', 'library');
    await expect(page).toHaveTitle(`${labels[2]} · Test cloud`);
    await nav.getByRole('button', { name: labels[3], exact: true }).click();
    await expect(page.locator('#media-view')).toBeVisible();
    await expect(page.locator('#library-workspace')).toBeHidden();
    await expect(nav.locator('[aria-current="page"]')).toHaveCount(1);
    await expect(nav.locator('[aria-current="page"]')).toHaveAttribute('data-view', 'media');
    await expect(page).toHaveTitle(`${labels[3]} · Test cloud`);
    await page.goBack();
    await expect(page.locator('#library-view')).toBeVisible();
    await expect(page).toHaveURL(/view=library.*path=films/);
    await expect(page).toHaveTitle(`${labels[2]} · Test cloud`);
    await page.goForward();
    await expect(page.locator('#media-view')).toBeVisible();
    await nav.getByRole('button', { name: labels[0], exact: true }).click();
    await expect(page.locator('#movies-view')).toBeVisible();
    await expect(page).toHaveTitle(`${labels[0]} · Test cloud`);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
}

for (const width of [1440, 980, 390, 320]) for (const language of ['en', 'zh-CN']) {
  test(`logo status popover wraps long versions and updates without moving navigation at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const state = initialState();
    state.Stats.Version = `dev-${'a'.repeat(40)}-local`;
    const f = await fixture(page, { language, state });
    const toggle = page.locator('#instance-status-toggle'), panel = page.locator('#instance-status');
    await expect(panel).toBeHidden();
    const navigation = await page.locator('.main-nav').boundingBox();
    await toggle.focus();
    await page.keyboard.press('Enter');
    await expect(panel).toBeVisible();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await expect(page.locator('#instance-status-close')).toBeFocused();
    const version = panel.locator('#version'), system = panel.locator('#system-details');
    await expect(version).toContainText(state.Stats.Version);
    await expect(system).toContainText('200 B');
    for (const target of [version, system]) {
      expect(await target.evaluate(node => {
        const box = node.getBoundingClientRect();
        return box.left >= 0 && box.right <= innerWidth && node.scrollWidth <= node.clientWidth;
      })).toBe(true);
    }
    state.Stats.System.goMemory = 2048;
    state.Stats.System.goRoutines = 30;
    await expect(system).toContainText('2.0 KB', { timeout: 10000 });
    await expect(system).toContainText('30');
    await expect(panel.locator('#stat-cpu')).toBeVisible();
    await expect(panel.locator('#stat-memory')).toBeVisible();
    await expect(panel.locator('#instance-download-speed')).toHaveText('1.0 KB/s');
    await expect(panel.locator('#instance-free-space')).toHaveText('3.0 KB');
    expect(await page.locator('.main-nav').boundingBox()).toEqual(navigation);
    const bounds = await panel.boundingBox();
    expect(bounds.x).toBeGreaterThanOrEqual(7);
    expect(bounds.x + bounds.width).toBeLessThanOrEqual(width - 7);
    expect(bounds.y + bounds.height).toBeLessThanOrEqual(893);
    await page.locator('#instance-status-close').click();
    await expect(toggle).toBeFocused();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await toggle.click();
    await page.locator('#settings-button').click();
    await expect(panel).toBeHidden();
    await expect(page.locator('#config-storage-directory')).toHaveValue('/server/config');
    await expect(page.locator('#config-storage-directory')).toHaveAttribute('readonly', '');
    await expect(page.locator('#settings-button')).toBeInViewport();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
}


for (const language of ['en', 'zh-CN']) for (const cleanup of [false, true]) {
  test(`deleting the last file asks separately before empty-folder cleanup ${cleanup} in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const f = await emptyFolderFixture(page, language);
    const row = page.locator(`[data-key="${f.parent}/file0.txt"]`);
    await row.locator('.file-actions-toggle').click();
    await row.locator('[data-action="download-delete"]').click();
    await page.locator('#confirm-delete').click();
    await expect(page.locator('#confirm-title')).toHaveText(language === 'en' ? 'Delete empty folder?' : '删除空文件夹？');
    await expect(page.locator('#confirm-message')).toContainText(f.parent);
    await expect(page.locator('#confirm-cancel')).toBeFocused();
    expect(f.deletes).toHaveLength(1);
    await page.locator(cleanup ? '#confirm-delete' : '#confirm-cancel').click();
    await expect(page.locator('#confirm-dialog')).not.toBeVisible();
    expect(f.deletes).toHaveLength(cleanup ? 2 : 1);
    if (cleanup) {
      expect(f.deletes[1]).toEqual({ path: f.parent, emptyOnly: '1', removeTorrents: null });
      await expect(page.locator(`[data-key="${f.parent}"]`)).toHaveCount(0);
    } else {
      await expect(page.locator(`[data-key="${f.parent}"]`)).toBeVisible();
    }
    expect(f.errors).toEqual([]);
  });
}

test('empty-folder cleanup refuses newly added content and keeps the error beside confirmation', async ({ page }) => {
  const f = await emptyFolderFixture(page, 'zh-CN');
  const row = page.locator(`[data-key="${f.parent}/file0.txt"]`);
  await row.locator('.file-actions-toggle').click();
  await row.locator('[data-action="download-delete"]').click();
  await page.locator('#confirm-delete').click();
  await expect(page.locator('#confirm-title')).toHaveText('删除空文件夹？');
  f.conflict();
  await page.locator('#confirm-delete').click();
  await expect(page.locator('#confirm-error')).toHaveText('文件夹已不再为空，未删除其中的内容。');
  await expect(page.locator('#confirm-cancel')).toBeEnabled();
  await page.locator('#confirm-cancel').click();
  expect(f.deletes.filter(call => call.emptyOnly === '1')).toHaveLength(1);
  expect(f.errors).toEqual([]);
});

test('batch deletion offers a single empty-parent confirmation after all selected files', async ({ page }) => {
  const f = await emptyFolderFixture(page, 'en', 2);
  await page.locator('#library-select').click();
  for (const index of [0, 1]) await page.locator(`[data-key="${f.parent}/file${index}.txt"] [data-action="file-select"]`).click();
  await page.locator('#library-delete-selected').click();
  await page.locator('#confirm-delete').click();
  await expect(page.locator('#confirm-title')).toHaveText('Delete empty folder?');
  expect(f.deletes).toHaveLength(2);
  await page.locator('#confirm-delete').click();
  await expect(page.locator('#confirm-dialog')).not.toBeVisible();
  expect(f.deletes).toHaveLength(3);
  expect(f.deletes[2]).toEqual({ path: f.parent, emptyOnly: '1', removeTorrents: null });
  expect(f.errors).toEqual([]);
});

test('Videos deletion also asks before deleting an empty parent', async ({ page }) => {
  const f = await previewFixture(page);
  const deletes = [];
  await page.route('**/api/media-library/preview-film/delete', route => {
    f.preview.items = [];
    return route.fulfill({ status: 204, headers: { 'X-Cloud-Torrent-Empty-Parent': 'folder' } });
  });
  await page.route('**/download/folder?emptyOnly=1', route => {
    deletes.push(route.request().method());
    return route.fulfill({ status: 204 });
  });
  await requestMediaDeletion(page);
  await page.locator('[data-media-action="delete"]').click();
  await expect(page.locator('#confirm-title')).toHaveText('Delete empty folder?');
  expect(deletes).toEqual([]);
  await page.locator('#confirm-delete').click();
  await expect(page.locator('#confirm-dialog')).not.toBeVisible();
  await expect(page.locator('.media-list-card')).toHaveCount(0);
  expect(deletes).toEqual(['DELETE']);
  expect(f.errors).toEqual([]);
});

for (const mobile of [false, true]) test(`library deletion confirmation keeps your place${mobile ? ' on mobile' : ''}`, async ({ page }) => {
  if (mobile) await page.setViewportSize({ width: 375, height: 812 });
  const f = await longLibrary(page);
  const row = page.locator('[data-key="Shelf/note 120.txt"]');
  await row.locator('.file-actions-toggle').click();
  await expect(row.getByRole('menuitem', { name: 'Save to device', exact: true })).toBeVisible();
  const remove = row.getByRole('menuitem', { name: 'Delete', exact: true });
  await remove.scrollIntoViewIfNeeded();
  const before = await page.evaluate(() => scrollY);
  const beforeBox = await row.boundingBox();
  await remove.click();
  await expect(page.getByRole('dialog', { name: 'Delete downloaded files?' })).toBeVisible();
  expect(Math.abs(await page.evaluate(() => scrollY) - before)).toBeLessThan(2);
  const afterBox = await row.boundingBox();
  expect(Math.abs(afterBox.width - beforeBox.width)).toBeLessThan(2);
  expect(Math.abs(afterBox.y - beforeBox.y)).toBeLessThan(2);
  await expect(page.locator('#confirm-message')).toContainText('Shelf/note 120.txt');
  await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeFocused();
  await page.screenshot({ path: test.info().outputPath(`delete-confirmation-${mobile ? 'mobile' : 'desktop'}.png`) });
  await page.keyboard.press('Shift+Tab');
  expect(await page.locator('#confirm-dialog').evaluate(dialog => dialog.contains(document.activeElement))).toBe(true);
  await page.keyboard.press('Escape');
  await expect(row.locator('.file-actions-toggle')).toBeFocused();
  expect(Math.abs(await page.evaluate(() => scrollY) - before)).toBeLessThan(2);
  expect(f.errors).toEqual([]);
});
test('library deletion retains loaded pages and focuses a nearby file', async ({ page }) => {
  const f = await longLibrary(page);
  const row = page.locator('[data-key="Shelf/note 120.txt"]');
  await row.locator('.file-actions-toggle').click();
  await row.getByRole('menuitem', { name: 'Delete', exact: true }).click();
  await page.getByRole('button', { name: 'Delete permanently', exact: true }).click();
  await expect(row).toHaveCount(0);
  await expect(page.locator('#library > .library-entry')).toHaveCount(139);
  const neighbor = page.locator('[data-key="Shelf/note 121.txt"]');
  await expect.poll(() => neighbor.evaluate(node => node.contains(document.activeElement))).toBe(true);
  expect((await neighbor.boundingBox()).y).toBeLessThan(page.viewportSize().height);
  expect(await page.evaluate(() => scrollY)).toBeGreaterThan(500);
  expect(f.errors).toEqual([]);
});
test('library refresh keeps loaded pages on failure and retries without losing your place', async ({ page }) => {
  const f = await longLibrary(page);
  f.failRefresh(true);
  await page.locator('#library-refresh').click();
  await expect(page.locator('#library').getByRole('alert')).toContainText('Storage temporarily unavailable');
  await expect(page.locator('#library > .library-entry')).toHaveCount(140);
  f.failRefresh(false);
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.locator('#library').getByRole('alert')).toHaveCount(0);
  await expect(page.locator('#library > .library-entry')).toHaveCount(140);
  expect(f.errors).toEqual([]);
});
for (const mobile of [false, true]) test(`library browsing controls stay reachable in a long folder${mobile ? ' on mobile' : ''}`, async ({ page }) => {
  if (mobile) await page.setViewportSize({ width: 375, height: 812 });
  const f = await longLibrary(page);
  await page.locator('[data-key="Shelf/note 120.txt"]').scrollIntoViewIfNeeded();
  const box = await page.locator('.library-heading').boundingBox();
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.y + box.height).toBeLessThan(page.viewportSize().height / 2);
  await expect(page.locator('#library-up')).toBeInViewport();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: test.info().outputPath(`library-sticky-toolbar-${mobile ? 'mobile' : 'desktop'}.png`) });
  expect(f.errors).toEqual([]);
});
test('library incomplete files explain readiness without offering broken actions', async ({ page }) => {
  const f = await fixture(page);
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.getByRole('button', { name: 'films', exact: true }).click();
  const row = page.locator('[data-key="films/unfinished.mkv"]');
  await expect(row.getByRole('button', { name: 'Play unfinished.mkv', exact: true })).toHaveCount(0);
  await expect(row.getByRole('menuitem', { name: 'Save to device', exact: true })).toHaveCount(0);
  await expect(row).toContainText('Downloading or verifying');
  await row.locator('.file-actions-toggle').click();
  const remove = row.getByRole('menuitem', { name: 'Delete', exact: true });
  await remove.focus();
  f.state.Torrents.abc.Files[0].Ready = true;
  await expect(row.getByRole('button', { name: 'Play unfinished.mkv', exact: true })).toBeEnabled();
  await expect(row.getByRole('menuitem', { name: 'Save to device', exact: true })).toBeVisible();
  await expect(remove).toBeFocused();
  expect(f.errors).toEqual([]);
});
test('library deletion failures stay in the dialog and retry only once while pending', async ({ page }) => {
  const f = await longLibrary(page);
  let requests = 0, release;
  await page.route('**/download/Shelf/note%20120.txt*', async route => {
    requests++;
    if (requests === 1) return route.fulfill({ status: 409, body: 'File is still in use' });
    await new Promise(resolve => { release = resolve; });
    return route.fallback();
  });
  const row = page.locator('[data-key="Shelf/note 120.txt"]');
  await row.locator('.file-actions-toggle').click();
  await row.getByRole('menuitem', { name: 'Delete', exact: true }).click();
  await page.getByRole('button', { name: 'Delete permanently', exact: true }).click();
  await expect(page.locator('#confirm-error')).toContainText('File is still in use');
  await expect(page.locator('#confirm-dialog')).toBeVisible();
  await expect(page.locator('#notice')).toBeHidden();
  await page.getByRole('button', { name: 'Delete permanently', exact: true }).click();
  await expect.poll(() => !!release).toBe(true);
  await expect(page.locator('#confirm-delete')).toBeDisabled();
  await expect(page.locator('#confirm-cancel')).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(page.locator('#confirm-dialog')).toBeVisible();
  expect(requests).toBe(2);
  release();
  await expect(page.locator('#confirm-dialog')).toBeHidden();
  await expect(row).toHaveCount(0);
  expect(f.errors).toEqual([]);
});
test('library pagination focuses new items and keeps errors beside the retry action', async ({ page }) => {
  const f = await longLibrary(page);
  await expect(page.locator('[data-key="Shelf/note 100.txt"] .library-file-target')).toBeFocused();
  const row = page.locator('#library');
  await page.locator('#library-up').click();
  await page.locator('#library-refresh').click();
  await page.getByRole('button', { name: 'Shelf', exact: true }).click();
  await page.getByRole('button', { name: 'Actions for Shelf', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Open folder', exact: true }).click();
  await expect(row.locator('.library-entry')).toHaveCount(100);
  f.failRefresh(true);
  await page.getByRole('button', { name: 'Load more', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Retry', exact: true })).toBeFocused();
  await expect(row.getByRole('alert')).toBeInViewport();
  expect(await page.evaluate(() => scrollY)).toBeGreaterThan(500);
  f.failRefresh(false);
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.locator('[data-key="Shelf/note 100.txt"] .library-file-target')).toBeFocused();
  expect(f.errors).toEqual([]);
});
test('deleting a playing library file closes its player before requesting deletion', async ({ page }) => {
  const f = await keyboardPlayer(page);
  await page.route('**/download/keyboard.mp4*', async route => {
    if (route.request().method() !== 'DELETE') return route.fallback();
    expect(new URL(route.request().url()).searchParams.get('removeTorrents')).toBe('1');
    await expect(page.locator('#player-dialog')).toBeHidden();
    f.state.Downloads.Children = [];
    return route.fulfill({ status: 204 });
  });
  const row = page.locator('[data-key="keyboard.mp4"]');
  await row.locator('.file-actions-toggle').click();
  await row.getByRole('menuitem', { name: 'Delete', exact: true }).click();
  await page.keyboard.press('Escape');
  await expect(page.locator('#player-dialog')).toBeVisible();
  await row.locator('.file-actions-toggle').click();
  await row.getByRole('menuitem', { name: 'Delete', exact: true }).click();
  await page.getByRole('button', { name: 'Delete permanently', exact: true }).click();
  await expect(page.locator('#player-dialog')).toBeHidden();
  await expect(mediaTech(page)).not.toHaveAttribute('src');
  await expect(page.locator('#library-empty')).toBeVisible();
  expect(f.errors).toEqual([]);
});
test('native audio player is compact and stable across polling without FFmpeg', async ({ page }) => {
  const f = await fixture(page);
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  const playTarget = page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' });
  await playTarget.locator('.library-file-icon').click();
  await expect(page.locator('#player-dialog')).toBeVisible();
  await expect.poll(() => page.evaluate(() => document.querySelector('#video').contains(document.activeElement))).toBe(true);
  await expect(page.locator('#player-dialog')).toHaveClass(/audio-only/);
  expect((await page.locator('#video').boundingBox()).height).toBeLessThanOrEqual(72);
  await expect(mediaTech(page)).toHaveAttribute('disablepictureinpicture', '');
  await expect(page.locator('#player-pip, #player-loop, #player-fullscreen')).toHaveCount(0);
  await expect(page.locator('#player-tools')).toBeVisible();
  await expect(page.locator('#player-more, #player-settings')).toHaveCount(0);
  await expect(page.locator('#player-tracks')).toBeHidden();
  const [headerBox, titleBox, playerBox, libraryBox] = await Promise.all([page.locator('.app-header').boundingBox(), page.locator('#player-title').boundingBox(), page.locator('#player-dialog').boundingBox(), page.locator('#library-view').boundingBox()]);
  expect(titleBox.y).toBeGreaterThanOrEqual(headerBox.y + headerBox.height);
  expect(playerBox.x).toBeLessThan(libraryBox.x);
  expect(playerBox.width).toBeGreaterThan(600);
  await expect(mediaTech(page)).toHaveAttribute('src', /\/download\/song\.mp3$/);
  await mediaTech(page).evaluate(video => { video.dataset.identity = 'retained'; });
  await page.waitForTimeout(2200);
  await expect(mediaTech(page)).toHaveAttribute('data-identity', 'retained');
  await page.keyboard.press('Escape');
  await expect(page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' })).toBeFocused();
  await expect(mediaTech(page)).not.toHaveAttribute('src');
  await expect(mediaTech(page).locator('track')).toHaveCount(0);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});
test('native video keeps local captions available without exposing unavailable conversion', async ({ page }) => {
  const f = await fixture(page);
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await page.locator('[data-key="films/movie #1.mp4"]').getByRole('button', { name: 'Play' }).locator('.row-title').click();
  await expect(page.locator('#player-dialog')).not.toHaveClass(/audio-only/);
  await expect(page.locator('#video .vjs-current-time')).toHaveCSS('display', 'block');
  await expect(page.locator('#video .vjs-duration')).toHaveCSS('display', 'block');
  await expect(page.locator('#video .vjs-remaining-time')).toBeHidden();
  const [panelBox, videoBox, headingBox] = await Promise.all([
    page.locator('#player-dialog').boundingBox(),
    page.locator('#video').boundingBox(),
    page.locator('.player-heading').boundingBox(),
  ]);
  expect(videoBox.y - panelBox.y).toBeLessThan(3);
  expect(headingBox.y).toBeGreaterThanOrEqual(videoBox.y);
  await expect(page.locator('#video .vjs-mute-control')).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
  await expect(page.locator('#video .vjs-playback-rate-value')).toHaveCSS('font-size', '14px');
  await expect(page.locator('#video .vjs-control-bar #player-studio-toggle')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Compatible playback', exact: true })).toBeHidden();
  await page.locator('#player-caption-upload').setInputFiles({ name: 'captions.srt', mimeType: 'text/plain', buffer: Buffer.from('1\n00:00:00,000 --> 00:00:02,000\nHello') });
  await expect.poll(() => page.evaluate(() => Array.from(document.getElementById('video').vjs10.textTracks()).some(track => track.mode === 'showing'))).toBe(true);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});
test('playing a completed transfer file opens the library player workspace', async ({ page }) => {
  const state = initialState();
  Object.assign(state.Torrents.abc, { Downloaded: 1000, Percent: 100 });
  Object.assign(state.Torrents.abc.Files[0], { Downloaded: 1000, Percent: 100, Ready: true });
  const f = await fixture(page, { state });
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await page.locator('[data-key="films/unfinished.mkv"]').getByRole('button', { name: 'Play' }).click();
  await expect(page.getByRole('button', { name: 'Downloads', exact: true })).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('#library-workspace')).toBeVisible();
  await expect(page.locator('#player-title')).toHaveText('unfinished.mkv');
  expect(f.errors).toEqual([]);
});
test('desktop player stays visible while browsing and switching distant library files', async ({ page }) => {
  const state = initialState();
  state.Downloads.Children = Array.from({ length: 45 }, (_, index) => ({ Name: `track-${String(index + 1).padStart(2, '0')}.mp3`, Size: 2000 }));
  const f = await fixture(page, { state });
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.locator('[data-key="track-01.mp3"]').getByRole('button', { name: 'Play' }).click();
  const player = page.locator('#player-dialog');
  await page.locator('[data-key="track-30.mp3"]').scrollIntoViewIfNeeded();
  const playerBox = await player.boundingBox();
  expect(playerBox.y).toBeGreaterThanOrEqual(60);
  expect(playerBox.y).toBeLessThan(page.viewportSize().height);
  await page.locator('[data-key="track-30.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect(page.locator('#player-title')).toHaveText('track-30.mp3');
  expect(f.errors).toEqual([]);
});
