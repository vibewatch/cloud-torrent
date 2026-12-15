import { fixture, initialState, initialSearchOptions } from './fixtures.mjs';
import { test, expect } from '@playwright/test';
import { readFile } from 'node:fs/promises';

const mediaTech = page => page.locator('#video .vjs-tech');
async function requestMediaDeletion(page, scope = 'file') {
  await page.locator('#media-actions-toggle').click();
  await page.locator(`[data-media-action="${scope === 'group' ? 'request-delete-group' : 'request-delete'}"]`).click();
}

function nativeSearchOptions() {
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
function observedSearchOptions(ids = []) {
  const options = nativeSearchOptions();
  options.providers.push({ id: 'bitsearch', name: 'BitSearch', categories: ids, categoryFiltering: 'metadata' });
  options.categories.push(...ids.map(id => ({ id, name: `Category ${id - 18000000}`, provider: 'bitsearch' })));
  return options;
}
const wavFixtureCache = new Map();
function wavFixture(seconds = 8) {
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
function fulfillRange(route, body, contentType) {
  const range = route.request().headers().range?.match(/^bytes=(\d+)-(\d*)$/);
  const start = range ? Number(range[1]) : 0, end = range?.[2] ? Number(range[2]) : body.length - 1;
  return route.fulfill({ status: range ? 206 : 200, contentType, body: body.subarray(start, end + 1), headers: { 'Accept-Ranges': 'bytes', ...(range ? { 'Content-Range': `bytes ${start}-${end}/${body.length}` } : {}) } });
}

async function trackUIWork(page) {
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

for (const language of ['en', 'zh-CN']) test(`diagnostics download preserves settings drafts and recovers after errors (${language})`, async ({ page }) => {
  const f = await fixture(page, { language });
  const reference = 'abcd'.repeat(8);
  let attempts = 0;
  const report = { version: 'test-version', health: { Ready: true }, http: { Total: 5 } };
  await page.route('**/api/diagnostics', route => ++attempts === 1 ?
    route.fulfill({ status: 503, body: 'Internal server error', headers: { 'X-Request-ID': reference } }) :
    route.fulfill({ json: report }));
  await page.locator('#settings-button').click();
  await page.locator('#config-directory').fill('./unsaved-downloads');
  const disclosure = page.locator('#settings-dialog details').filter({
    has: page.locator('summary', { hasText: language === 'zh-CN' ? /^诊断$/ : /^Diagnostics$/ }),
  });
  await disclosure.locator('summary').click();
  const button = disclosure.getByRole('button');
  await button.click();
  await expect(disclosure.getByRole('status')).toContainText(reference);
  await expect(disclosure.getByRole('status')).toContainText(language === 'zh-CN' ? '服务器内部错误' : 'Internal server error');
  await expect(button).toBeEnabled();
  const downloaded = page.waitForEvent('download');
  await button.click();
  const download = await downloaded;
  expect(download.suggestedFilename()).toBe('cloud-torrent-diagnostics.json');
  expect(JSON.parse(await readFile(await download.path(), 'utf8'))).toEqual(report);
  await expect(page.locator('#config-directory')).toHaveValue('./unsaved-downloads');
  expect(f.calls.filter(call => call.path === '/api/configure')).toEqual([]);
  expect(f.errors).toEqual([]);
});

test('diagnostics timeout releases its button and leaves an inline error', async ({ page }) => {
  await page.addInitScript(() => {
    const timeout = AbortSignal.timeout.bind(AbortSignal);
    AbortSignal.timeout = ms => timeout(ms === 15000 ? 100 : ms);
  });
  const f = await fixture(page);
  await page.route('**/api/diagnostics', async route => {
    await new Promise(resolve => setTimeout(resolve, 500));
    await route.fulfill({ json: {} }).catch(() => {});
  });
  await page.locator('#settings-button').click();
  const disclosure = page.locator('#settings-dialog details').filter({ has: page.locator('summary', { hasText: /^Diagnostics$/ }) });
  await disclosure.locator('summary').click();
  await disclosure.getByRole('button').click();
  await expect(disclosure.getByRole('status')).toContainText('Unable to download diagnostics');
  await expect(disclosure.getByRole('button')).toBeEnabled();
  expect(f.errors).toEqual([]);
});

for (const view of ['library', 'media']) test(`unchanged ${view} polling avoids rebuilding a large list`, async ({ page }) => {
  await trackUIWork(page);
  const items = Array.from({ length: 300 }, (_, index) => ({
    id: `performance-${index}`, fileName: `Video ${index}.mp4`, contentState: 'ready',
    previewState: 'ready', previewCount: 12, decision: 'undecided', deleteState: 'active',
  }));
  const f = await fixture(page, {
    url: `/?view=${view}`,
    state: { Capabilities: { Library: true }, Downloads: null, Torrents: {} },
    library: (route, url) => {
      const start = Number(url.searchParams.get('cursor') || 0);
      return route.fulfill({ json: {
        items: items.slice(start, start + 100).map(item => ({ Name: item.fileName, Path: item.fileName, Ready: true })),
        total: items.length, nextCursor: start < 200 ? String(start + 100) : '',
      } });
    },
    mediaLibrary: (route, url) => route.fulfill({ json: url.pathname === '/api/media-library' ?
      { items } : { status: 'ready', images: [] } }),
  });
  if (view === 'library') {
    await page.getByRole('button', { name: 'Load more', exact: true }).click();
    await page.getByRole('button', { name: 'Load more', exact: true }).click();
    await expect(page.locator('#library .library-entry')).toHaveCount(300);
  } else await expect(page.locator('.media-list-card')).toHaveCount(300);
  const root = view === 'library' ? 'library' : 'media-list';
  const commits = () => page.evaluate(id => window.uiCommits[id] || 0, root);
  expect(await commits()).toBeGreaterThan(0);
  const before = await commits(), polls = f.polls();
  await expect.poll(f.polls, { timeout: 12000 }).toBeGreaterThan(polls + 3);
  console.log(`UI performance ${view}: ${await commits() - before} list commits across ${f.polls() - polls} state polls (300 rows)`);
  expect(await commits()).toBe(before);
  items[0].fileName = 'Updated video.mp4';
  if (view === 'library') await page.locator('#library-refresh').click();
  await expect(view === 'library' ? page.locator('#library .row-title').first() :
    page.locator('.media-list-card strong').first()).toHaveText('Updated video.mp4', { timeout: 10000 });
  expect(await commits()).toBeGreaterThan(before);
  expect(f.errors).toEqual([]);
});

test('large file review does not rebuild unchanged file rows during progress polling', async ({ page }) => {
  await trackUIWork(page);
  await page.addInitScript(() => {
    window.fileClassificationCalls = 0;
    const split = String.prototype.split;
    String.prototype.split = function (...args) {
      if (args[0] === '.' && /^file-\d+\.bin$/.test(this)) window.fileClassificationCalls++;
      return split.apply(this, args);
    };
  });
  const review = reviewFixture(1000);
  const f = await fixture(page, review);
  await expect(page.locator('.review-file-checkbox')).toHaveCount(1000);
  const client = await page.context().newCDPSession(page);
  await client.send('Performance.enable');
  const scriptTime = async () => (await client.send('Performance.getMetrics')).metrics.find(metric => metric.name === 'ScriptDuration').value;
  const before = await scriptTime(), polls = f.polls();
  const classifications = () => page.evaluate(() => window.fileClassificationCalls);
  const classifiedBefore = await classifications();
  f.state.Torrents.abc.DownloadRate = 2000;
  await expect.poll(f.polls, { timeout: 12000 }).toBeGreaterThan(polls + 3);
  const elapsed = await scriptTime() - before;
  const classifiedAfter = await classifications();
  const toggle = await page.locator('.review-file-checkbox').last().evaluate(input => {
    const start = performance.now();
    input.click();
    return performance.now() - start;
  });
  console.log(`UI performance 1000 review files: ${(elapsed * 1000).toFixed(1)}ms script across ${f.polls() - polls} state polls, ${toggle.toFixed(1)}ms selection`);
  console.log(`File row classifications: ${classifiedAfter - classifiedBefore} during polling, ${await classifications() - classifiedAfter} after selecting one file`);
  expect(classifiedAfter - classifiedBefore).toBe(0);
  expect(await classifications() - classifiedAfter).toBe(1);
  await expect(page.locator('.review-actions')).toContainText('999 of 1000 selected');
  review.transferFiles.abc[0].Percent = 42;
  await expect(page.locator('.torrent-file').first()).toContainText('42%', { timeout: 10000 });
  expect(await classifications() - classifiedAfter).toBe(2);
  expect(f.errors).toEqual([]);
});

function longWorkspaceState() {
  const state = initialState();
  state.Torrents = Object.fromEntries(Array.from({ length: 20 }, (_, index) => [`transfer-${index}`, {
    ...state.Torrents.abc, InfoHash: `transfer-${index}`, Name: `Transfer ${index + 1}`,
  }]));
  state.Downloads.Children = Array.from({ length: 60 }, (_, index) => ({
    Name: `Document ${String(index + 1).padStart(2, '0')}.txt`, Size: 2000,
  }));
  return state;
}

test('React render surfaces preserve the player and native controls across polling and navigation', async ({ page }) => {
  const renderingErrors = [];
  page.on('console', message => {
    if (message.type() === 'error' && /React|flushSync|Each child|DOM nesting/i.test(message.text())) renderingErrors.push(message.text());
  });
  const f = await fixture(page);
  await expect(page.locator('#root > .app-header')).toHaveCount(1);
  await expect(page.locator('script[type="module"][src^="/app/index-"]')).toHaveCount(1);
  await expect(page.locator('script[src="/js/app.js"]')).toHaveCount(0);
  const player = await page.evaluateHandle(() => document.getElementById('video').vjs10);
  f.state.Torrents.abc.Percent = 85;
  await expect(page.locator('#library progress')).toHaveAttribute('value', '85', { timeout: 10000 });
  await expect(page.locator('.library-sort-field .custom-select > #library-sort')).toHaveCount(1);
  await page.locator('#library .library-folder-toggle').click();
  await expect(page.locator('#library .library-children')).toContainText('movie #1.mp4');
  await page.locator('.main-nav [data-view="movies"]').click();
  await page.locator('.main-nav [data-view="library"]').click();
  expect(await page.evaluate(previous => document.getElementById('video').vjs10 === previous, player)).toBe(true);
  await expect(page.locator('#video-host #video')).toHaveCount(1);
  expect(renderingErrors).toEqual([]);
  expect(f.errors).toEqual([]);
  await player.dispose();
});

test('Chinese interface switch persists, preserves filenames and protects unsaved settings', async ({ page }) => {
  const f = await fixture(page);
  await page.getByRole('radio', { name: '中文', exact: true }).check();
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
  await expect(page.locator('#connection')).toHaveText('已连接');
  await expect(page.locator('[data-view="movies"]')).toHaveAccessibleName('影视发现');
  await page.locator('.main-nav [data-view="library"]').click();
  await expect(page.locator('#library')).toContainText('notes.txt');
  await expect(page.locator('#library')).toContainText('文档');
  expect(await page.evaluate(() => document.getElementById('video').vjs10.language())).toBe('zh-cn');
  await page.locator('#settings-button').click();
  await expect(page.locator('#settings-form')).toContainText('下载文件夹');
  await page.locator('#config-directory').fill('./other-downloads');
  await page.getByRole('radio', { name: 'English', exact: true }).click();
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
  await expect(page.locator('#config-directory')).toHaveValue('./other-downloads');
  await expect(page.locator('#notice')).toContainText('请先保存或放弃');
  await expect(page.getByRole('radio', { name: '中文', exact: true })).toBeChecked();
  await page.locator('.main-nav [data-view="movies"]').click();
  await expect(page.locator('#settings-dialog')).toBeHidden();
  await page.getByRole('radio', { name: 'English', exact: true }).click();
  await expect(page.locator('#settings-dialog')).toBeVisible();
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
  await expect(page.locator('#config-directory')).toHaveValue('./other-downloads');
  await expect(page.locator('#notice')).toContainText('请先保存或放弃');
  await page.getByRole('button', { name: '放弃修改', exact: true }).click();
  await page.getByRole('radio', { name: 'English', exact: true }).check();
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  await expect(page.locator('#connection')).toHaveText('Connected');
  expect(await page.evaluate(() => localStorage.getItem('cloud-torrent.language'))).toBe('en');
  expect(f.errors).toEqual([]);
});

test('language changes wait for an in-flight settings save even without a dirty draft', async ({ page }) => {
  let release;
  const f = await fixture(page, { mutation: async (route, url) => {
    if (url.pathname === '/api/configure') await new Promise(resolve => { release = resolve; });
    return route.fulfill({ body: 'OK' });
  } });
  await page.locator('#settings-button').click();
  await page.getByRole('button', { name: 'Save settings', exact: true }).click();
  await expect.poll(() => !!release).toBe(true);
  await page.locator('.main-nav [data-view="movies"]').click();
  await page.getByRole('radio', { name: '中文', exact: true }).click();
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  await expect(page.locator('#settings-dialog')).toBeVisible();
  await expect(page.locator('#notice')).toContainText('Wait for settings to finish saving');
  release();
  await expect(page.getByRole('button', { name: 'Save settings', exact: true })).toBeEnabled();
  await page.getByRole('radio', { name: '中文', exact: true }).click();
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
  expect(f.errors).toEqual([]);
});

test('language segmented control supports keyboard, preserves URL and reports storage failure', async ({ page }) => {
  await fixture(page, { url: '/?view=library&path=films' });
  const url = page.url();
  await page.getByRole('radio', { name: 'English', exact: true }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
  await expect(page.getByRole('radio', { name: '中文', exact: true })).toBeChecked();
  expect(page.url()).toBe(url);
  await page.evaluate(() => {
    const save = Storage.prototype.setItem;
    Storage.prototype.setItem = function (key, value) {
      if (key === 'cloud-torrent.language') throw new DOMException('Storage denied', 'SecurityError');
      return save.call(this, key, value);
    };
  });
  await page.getByRole('radio', { name: 'English', exact: true }).click();
  await expect(page.getByRole('radio', { name: '中文', exact: true })).toBeChecked();
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
  await expect(page.locator('#notice')).toContainText('语言偏好');
  expect(await page.evaluate(() => localStorage.getItem('cloud-torrent.language'))).toBe('zh-CN');
});

for (const width of [1440, 390, 320]) test(`design system keeps typography and controls consistent at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  await fixture(page, { url: '/?view=movies', movies: { movies: browseReleases(3), updatedAt: new Date().toISOString() } });
  for (const selector of ['#movies-kind-movie', '#movies-refresh', '#movies-filter-reset', '.language-switch .segmented-choice > span']) {
    await expect(page.locator(selector).first()).toHaveCSS('font-size', '14px');
    await expect(page.locator(selector).first()).toHaveCSS('font-weight', '600');
  }
  await expect(page.locator('.movies-heading h2')).toHaveCSS('font-size', '20px');
  await expect(page.locator('.movie-filters label').first()).toHaveCSS('font-size', '13px');
  await expect(page.locator('#movies-filter-query')).toHaveCSS('font-size', width <= 680 ? '16px' : '14px');
  await page.locator('#movies-more-filters').click();
  const trigger = page.locator('[aria-controls="custom-movies-filter-sort-list"]');
  await trigger.click();
  await expect(trigger).toHaveCSS('font-size', '14px');
  await expect(page.getByRole('option', { name: 'Newest torrent' })).toHaveCSS('font-size', '14px');
  await expect(page.getByRole('option', { name: 'Newest torrent' })).toHaveCSS('line-height', '19.6px');
  await page.keyboard.press('Escape');
  await page.locator('.movie-card button').first().click();
  await expect(page.locator('#movie-detail-title')).toHaveCSS('font-size', '24px');
  await page.screenshot({ path: test.info().outputPath(`design-dialog-${width}.png`), animations: 'disabled' });
  await page.keyboard.press('Escape');
  await page.locator('#settings-button').click();
  await expect(page.locator('.settings-grid > label').first()).toHaveCSS('font-size', '13px');
  // Option B: Save/Discard bar stays hidden while clean and appears on edit.
  await expect(page.locator('#settings-form .settings-actions')).toBeHidden();
  const upload = page.getByRole('switch', { name: 'Upload to peers' });
  await expect(upload).toBeChecked();
  await upload.focus();
  await page.keyboard.press('Space');
  await expect(upload).not.toBeChecked();
  await expect(page.getByRole('button', { name: 'Save settings' })).toHaveCSS('font-size', '14px');
  await expect(page.locator('.switch-control input:focus-visible')).toHaveCount(1);
  await page.screenshot({ path: test.info().outputPath(`design-settings-${width}.png`), animations: 'disabled' });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.getByRole('button', { name: 'Discard changes' }).click();
  await page.locator('#settings-button').click();
  await expect(upload).toBeChecked();
  await page.evaluate(() => { document.documentElement.style.fontSize = '150%'; });
  await expect(page.locator('#settings-dialog [data-close]').first()).toHaveCSS('font-size', '21px');
});

async function expectRenderedChineseFont(page, selectors) {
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

for (const language of ['en', 'zh-CN']) for (const width of [1440, 390, 320]) {
  test(`shared UI roles and real fonts stay consistent at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const fontRequests = [];
    page.on('request', request => { if (request.resourceType() === 'font') fontRequests.push(request.url()); });
    const movies = browseReleases(2);
    if (language === 'zh-CN') {
      movies[0].name = '中文电影标题';
      movies[0].summary = '这是一段用于展示电影内容的中文介绍。';
    }
    const f = await fixture(page, { language, url: '/?view=movies', movies: { movies, updatedAt: new Date().toISOString() } });
    for (const selector of ['#movies-kind-movie', '#movies-kind-series', '#movies-refresh', '#movies-more-filters', '.language-switch .segmented-choice > span']) {
      const controls = page.locator(selector);
      expect(await controls.count()).toBeGreaterThan(0);
      for (const control of await controls.all()) {
        await expect(control).toHaveCSS('font-size', '14px');
        await expect(control).toHaveCSS('font-weight', '600');
        await expect(control).toHaveCSS('line-height', '19.6px');
      }
    }
    await expect(page.locator('.movie-card-facts').first()).toHaveCSS('font-weight', '400');
    await expect(page.locator('.movie-overlay h3').first()).toHaveCSS('font-weight', '600');
    await page.locator('#movies-more-filters').click();
    await page.locator('[aria-controls="custom-movies-filter-sort-list"]').click();
    for (const option of await page.locator('#custom-movies-filter-sort-list [role="option"]').all()) {
      await expect(option).toHaveCSS('font-weight', '600');
      await expect(option).toHaveCSS('font-size', '14px');
    }
    await page.keyboard.press('Escape');
    await page.locator('.movie-card button').first().click();
    await expect(page.locator('#movie-detail-title')).toHaveCSS('font-weight', '700');
    await expect(page.locator('.movie-dialog .movie-summary')).toHaveCSS('font-weight', '400');
    if (language === 'zh-CN') await expectRenderedChineseFont(page, ['#movie-detail-title', '.movie-dialog .movie-summary']);
    await page.keyboard.press('Escape');
    await page.locator('#settings-button').click();
    await expect(page.locator('.settings-grid label').first()).toHaveCSS('font-weight', '500');
    await expect(page.locator('#config-directory')).toHaveCSS('font-weight', '400');
    await expect(page.locator('.settings-grid small').first()).toHaveCSS('font-weight', '400');
    const save = page.locator('#settings-form [type="submit"]');
    await expect(save).toHaveCSS('font-weight', '600');
    await expect(page.locator('#settings-form [data-close]').last()).toHaveCSS('font-weight', '600');
    await expect(page.locator('#config-directory')).toHaveCSS('font-size', width <= 680 ? '16px' : '14px');
    if (language === 'zh-CN') await expectRenderedChineseFont(page, [
      '#settings-form [type="submit"]', '.settings-grid label', '#rate-help',
    ]);
    await page.evaluate(() => { document.documentElement.style.setProperty('--weight-control', '500'); });
    await expect(save).toHaveCSS('font-weight', '500');
    await expect(page.locator('.language-switch .segmented-choice > span').first()).toHaveCSS('font-weight', '500');
    await page.evaluate(() => { document.documentElement.style.removeProperty('--weight-control'); });
    await page.screenshot({ path: test.info().outputPath(`shared-roles-${language}-${width}.png`), animations: 'disabled' });
    await page.evaluate(() => { document.documentElement.style.fontSize = '150%'; });
    await expect(save).toHaveCSS('font-size', '21px');
    await expect(save).toHaveCSS('font-weight', '600');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.evaluate(() => { document.documentElement.style.fontSize = ''; });
    await page.locator('#settings-form [data-close]').last().click();
    await page.locator('.main-nav [data-view="library"]').click();
    await expect(page.locator('.library-file-target .row-title').first()).toHaveCSS('font-weight', '600');
    await expect(page.locator('.library-column').first()).toHaveCSS('font-weight', '400');
    await expect(page.locator('.library-compact-meta').first()).toHaveCSS('font-weight', '400');
    await page.locator('.file-actions-toggle').first().click();
    for (const item of await page.getByRole('menuitem').all()) {
      await expect(item).toHaveCSS('font-size', '14px');
      await expect(item).toHaveCSS('font-weight', '600');
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(fontRequests.length).toBeGreaterThan(0);
    expect(fontRequests.every(url => new URL(url).origin === new URL(page.url()).origin)).toBe(true);
    expect(f.errors).toEqual([]);
  });
}

test('Chinese font download failure retains usable system fallback controls', async ({ page }) => {
  await page.route('**/*.woff2', route => route.abort());
  const f = await fixture(page, { language: 'zh-CN' });
  await page.locator('#settings-button').click();
  const save = page.locator('#settings-form [type="submit"]');
  await expect(save).toHaveText('保存设置');
  await expect(save).toHaveCSS('font-weight', '600');
  await expect(save).toBeEnabled();
  expect((await save.boundingBox()).height).toBeGreaterThanOrEqual(40);
  await page.locator('#config-directory').fill('./downloads');
  await save.click();
  await expect(page.locator('#notice')).toContainText('服务器设置已保存');
  expect(f.calls.some(call => call.path === '/api/configure' && call.method === 'POST')).toBe(true);
  await page.locator('#settings-form [data-close]').last().click();
  await expect(page.locator('#settings-dialog')).toBeHidden();
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) for (const width of [1440, 390, 320]) {
  test(`settings actions and unsaved state stay reachable at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    let finishSave;
    const f = await fixture(page, { language, mutation: async (route, url, state) => {
      await new Promise(resolve => { finishSave = resolve; });
      state.Config = { ...state.Config, ...JSON.parse(route.request().postData()) };
      return route.fulfill({ body: 'OK' });
    } });
    await page.locator('#settings-button').click();
    const status = page.locator('#settings-save-status'), save = page.locator('#settings-form [type="submit"]');
    await page.locator('#config-directory').fill('./edited');
    await expect(status).toHaveText(language === 'en' ? 'Unsaved changes' : '有未保存的修改');
    await page.evaluate(() => scrollTo(0, 0));
    const saveBox = await save.boundingBox();
    expect(saveBox.y).toBeGreaterThanOrEqual(0);
    expect(saveBox.y + saveBox.height).toBeLessThanOrEqual(width <= 680 ?
      (await page.locator('.main-nav').boundingBox()).y : 900);
    expect(await save.evaluate(node => {
      const box = node.getBoundingClientRect();
      return node.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
    })).toBe(true);
    await save.click();
    await expect(status).toHaveText(language === 'en' ? 'Saving…' : '正在保存…');
    await expect(save).toBeDisabled();
    await page.locator('#config-directory').fill('./newer-edit');
    finishSave();
    await expect(save).toBeEnabled();
    await expect(status).toHaveText(language === 'en' ? 'Unsaved changes' : '有未保存的修改');
    await expect(page.locator('#config-directory')).toHaveValue('./newer-edit');
    await page.locator('#config-directory').fill('./edited');
    await expect(status).toHaveText(language === 'en' ? 'Saved' : '已保存');
    const noticeBox = await page.locator('#notice').boundingBox(), actionsBox = await page.locator('.settings-actions').boundingBox();
    expect(noticeBox.y + noticeBox.height).toBeLessThanOrEqual(actionsBox.y);
    const cancelBox = await page.locator('.settings-actions [data-close]').boundingBox(), savedBox = await save.boundingBox();
    expect(Math.abs(cancelBox.y - savedBox.y)).toBeLessThan(10);
    await page.locator('#notice button').click();
    await expect(page).toHaveTitle(language === 'en' ? 'Settings · Test cloud' : '设置 · Test cloud');
    await page.screenshot({ path: test.info().outputPath(`settings-actions-${width}-${language}.png`), animations: 'disabled' });
    await page.locator('#config-directory').focus();
    for (const id of ['config-storage-directory', 'add-media-directory', 'config-download-limit', 'config-upload-limit', 'config-active-limit', 'config-retention']) {
      await page.keyboard.press('Tab');
      const field = page.locator(`#${id}`);
      await expect(field).toBeFocused();
      await expect.poll(() => field.evaluate(node => {
        const box = node.getBoundingClientRect(), actions = document.querySelector('.settings-actions').getBoundingClientRect();
        return box.bottom <= actions.top && node.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
      })).toBe(true);
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
}

test('skip navigation focuses content and browser titles retain the current page across polling', async ({ page }) => {
  const f = await fixture(page, { url: '/?view=movies' });
  await page.locator('.skip-link').focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('#main')).toBeFocused();
  await page.keyboard.press('Tab');
  expect(await page.locator('#main').evaluate(node => node.contains(document.activeElement))).toBe(true);
  await page.locator('.main-nav [data-view="discover"]').click();
  await expect(page).toHaveTitle('Resource search · Test cloud');
  const before = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(before);
  await expect(page).toHaveTitle('Resource search · Test cloud');
  await expect(page.locator('.main-nav .nav-icon svg')).toHaveCount(4);
  await expect(page.getByRole('button', { name: 'Media library', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Downloads', exact: true })).toBeVisible();
  await expect(page.locator('#settings-button')).toHaveAccessibleName('Settings');
  expect(f.errors).toEqual([]);
});

for (const motion of ['reduce', 'no-preference']) test(`UI motion respects ${motion} without changing popup geometry`, async ({ page }) => {
  await page.emulateMedia({ reducedMotion: motion });
  await fixture(page, { url: '/?view=movies', movies: { movies: browseReleases(1), updatedAt: new Date().toISOString() } });
  await expect(page.locator('.movie-card')).toHaveCSS('animation-name', motion === 'reduce' ? 'none' : 'card-in');
  const card = await page.locator('.movie-card').elementHandle();
  await page.evaluate(() => {
    window.cardEntrances = 0;
    document.querySelector('.movie-card').addEventListener('animationstart', () => { window.cardEntrances++; });
  });
  await page.locator('#movies-refresh').click();
  expect(await page.locator('.movie-card').evaluate((element, previous) => element === previous, card)).toBe(true);
  expect(await page.evaluate(() => window.cardEntrances)).toBe(0);
  await page.locator('#movies-more-filters').click();
  const trigger = page.locator('[aria-controls="custom-movies-filter-sort-list"]');
  await trigger.click();
  const menu = page.locator('#custom-movies-filter-sort-list');
  await expect(menu).toHaveCSS('animation-name', motion === 'reduce' ? 'none' : 'popup-in');
  await expect(menu).toHaveCSS('transform', 'none');
  const bounds = await menu.boundingBox();
  expect(bounds.x).toBeGreaterThanOrEqual(8);
  expect(bounds.x + bounds.width).toBeLessThanOrEqual(page.viewportSize().width - 8);
  await page.keyboard.press('Escape');
  await page.locator('.movie-card button').click();
  await expect(page.locator('#movie-dialog')).toHaveCSS('animation-name', motion === 'reduce' ? 'none' : 'dialog-in');
  if (motion === 'reduce') {
    expect(await page.evaluate(() => document.getAnimations().filter(animation => animation.playState === 'running').length)).toBe(0);
  }
  await page.keyboard.press('Escape');
  await page.locator('#movies-kind-series').click();
  await expect.poll(() => page.locator('.movie-kind-switch').evaluate(element =>
    new DOMMatrix(getComputedStyle(element, '::before').transform).m41)).toBeGreaterThan(20);
  expect(await page.locator('.movie-kind-switch').evaluate(element =>
    getComputedStyle(element, '::before').transitionDuration)).toBe(motion === 'reduce' ? '0s' : '0.24s');
});

for (const width of [1440, 390, 320]) test(`Chinese TV dialog localizes metadata without changing episode identity at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const episodes = [2, 10].map(episode => ({
    id: `tt1234567:1:${episode}`, kind: 'series', name: 'Original Show', season: 1, episode,
    year: 2026, genres: ['Drama'], summary: 'Original introduction', published: new Date().toISOString(),
    searchQuery: `Original Show S01E${String(episode).padStart(2, '0')}`,
  }));
  const f = await fixture(page, {
    language: 'zh-CN', series: { series: episodes, updatedAt: new Date().toISOString() }, url: '/?view=movies',
    catalogMetadata: { available: true, metadata: { name: '中文剧集', summary: '中文剧情简介 <b>不是 HTML</b>',
      director: ['中文导演'], stars: ['中文演员'], sourceName: 'Wikidata', sourceUrl: 'https://www.wikidata.org/wiki/Q1' } },
    catalogDownloads: { downloads: [{ name: 'Original.Show.S01E10.1080p', magnet: `magnet:?xt=urn:btih:${'a'.repeat(40)}` }] },
  });
  await page.locator('#movies-kind-series').click();
  await expect(page.locator('.movie-card')).toContainText('中文剧集');
  await page.locator('#movies-filter-query').fill('中文');
  await expect(page.locator('.movie-card')).toHaveCount(1);
  await page.locator('.movie-card button').click();
  const dialog = page.locator('#movie-dialog');
  await expect(page.locator('#movie-detail-title')).toHaveText('中文剧集');
  await expect(dialog).toContainText('中文剧情简介 <b>不是 HTML</b>');
  await expect(dialog.locator('.movie-summary b')).toHaveCount(0);
  await expect(dialog).toContainText('中文导演');
  await expect(dialog).toContainText('中文演员');
  await expect(dialog.getByRole('link', { name: '维基数据' })).toBeVisible();
  await expect(dialog.getByRole('button', { name: '第 10 集', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(dialog.locator('[data-action="catalog-search"]')).toHaveAttribute('data-query', 'Original Show S01E10');
  await dialog.getByRole('button', { name: '第 2 集', exact: true }).click();
  await expect(dialog.locator('[data-action="catalog-search"]')).toHaveAttribute('data-query', 'Original Show S01E02');
  expect(f.calls.filter(call => call.path === '/api/catalog/metadata')).toHaveLength(1);
  expect(f.calls.find(call => call.path === '/api/catalog/metadata').query).toContain('id=tt1234567%3A1%3A10');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: test.info().outputPath(`chinese-season-${width}.png`) });
  await page.keyboard.press('Escape');
  await page.locator('#movies-filter-query').fill('Original');
  await expect(page.locator('.movie-card')).toHaveCount(1);
  expect(f.errors).toEqual([]);
});

for (const width of [1440, 320]) test(`TMDB Chinese episode details are lazy and isolated across selection at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const episodes = [2, 10].map(episode => ({
    ...browseReleases(1)[0], id: `tt1234567:1:${episode}`, kind: 'series', name: 'Original Show',
    season: 1, episode, episodeName: `Original episode ${episode}`, searchQuery: `Original Show S01E${String(episode).padStart(2, '0')}`,
  }));
  let releaseLast;
  const f = await fixture(page, {
    language: 'zh-CN', url: '/?view=movies',
    series: { series: episodes, updatedAt: new Date().toISOString() },
    catalogMetadata: async (route, url) => {
      if (url.searchParams.get('scope') === 'episode') {
        const last = url.searchParams.get('id').endsWith(':10');
        if (last) await new Promise(resolve => { releaseLast = resolve; });
        return route.fulfill({ json: { available: true, metadata: {
          episodeName: last ? '第十集中文标题' : '第二集中文标题',
          episodeSummary: last ? '第十集中文内容' : '第二集中文内容',
          sourceName: 'TMDB', sourceUrl: 'https://www.themoviedb.org/tv/42/season/1/episode/2',
        } } });
      }
      return route.fulfill({ json: { available: true, episodeDetails: true, metadata: {
        name: '中文剧名', summary: '整剧中文简介', sources: [
          { name: 'TMDB', url: 'https://www.themoviedb.org/tv/42' },
          { name: 'Bangumi', url: 'https://bgm.tv/subject/253' },
        ],
      } } });
    },
  });
  await page.locator('#movies-kind-series').click();
  await expect(page.locator('.movie-card')).toContainText('中文剧名');
  expect(f.calls.filter(call => call.query.includes('scope=episode'))).toHaveLength(0);
  await page.locator('.movie-card button').click();
  await expect.poll(() => typeof releaseLast).toBe('function');
  const dialog = page.locator('#movie-dialog');
  await expect(dialog).toContainText('Original episode 10');
  await expect(dialog).toContainText('整剧中文简介');
  await dialog.getByRole('button', { name: '第 2 集', exact: true }).click();
  await expect(dialog).toContainText('第二集中文标题');
  await expect(dialog).toContainText('本集简介');
  await expect(dialog).toContainText('第二集中文内容');
  await expect(dialog).not.toContainText('整剧中文简介');
  releaseLast();
  await expect.poll(() => f.calls.filter(call => call.query.includes('scope=episode')).length).toBe(2);
  await expect(dialog).not.toContainText('第十集中文内容');
  await expect(page.locator('#movie-detail-title')).toHaveText('中文剧名');
  await expect(dialog.locator('[data-action="catalog-search"]')).toHaveAttribute('data-query', 'Original Show S01E02');
  await expect(dialog.getByRole('link', { name: '番组计划' })).toBeVisible();
  await dialog.getByRole('button', { name: '第 10 集', exact: true }).click();
  await expect(dialog).toContainText('第十集中文内容');
  expect(f.calls.filter(call => call.query.includes('scope=episode'))).toHaveLength(2);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.keyboard.press('Escape');
  await expect(page.locator('.movie-card')).toContainText('中文剧名');
  await expect(page.locator('.movie-card')).not.toContainText('第十集中文标题');
  expect(f.errors).toEqual([]);
});

test('TMDB Chinese episode failures retry silently without error banners or discarding series/original episode titles', async ({ page }) => {
  let attempts = 0;
  const warnings = [];
  page.on('console', msg => { if (msg.type() === 'warning') warnings.push(msg.text()); });
  const f = await fixture(page, {
    language: 'zh-CN', url: '/?view=movies',
    series: { series: [{ ...browseReleases(1)[0], id: 'tt1234567:1:2', kind: 'series',
      season: 1, episode: 2, episodeName: 'Original episode' }], updatedAt: new Date().toISOString() },
    catalogMetadata: (route, url) => {
      if (url.searchParams.get('scope') === 'episode') {
        return ++attempts === 1 ? route.fulfill({ status: 502, body: 'TMDB temporarily unavailable' }) :
          route.fulfill({ json: { available: false, metadata: {} } });
      }
      return route.fulfill({ json: { available: true, episodeDetails: true, warning: 'Some Chinese metadata sources are unavailable; available fields are shown.',
        metadata: { name: '中文剧名', summary: '整剧简介', sourceName: 'TMDB', sourceUrl: 'https://www.themoviedb.org/tv/42' } } });
    },
  });
  await page.locator('#movies-kind-series').click();
  await page.locator('.movie-card button').click();
  const dialog = page.locator('#movie-dialog');
  await expect(page.locator('#movie-detail-title')).toHaveText('中文剧名');
  await expect(dialog).toContainText('整剧简介');
  await expect(dialog).toContainText('Original episode');
  await expect.poll(() => attempts, { timeout: 5000 }).toBe(2);
  await expect(dialog).not.toContainText('本集中文资料加载失败');
  await expect(dialog).not.toContainText('部分中文资料源暂不可用');
  await expect(dialog).not.toContainText('暂无本集中文资料');
  await expect(dialog.locator('[data-metadata-retry]')).toHaveCount(0);
  expect(warnings.some(text => text.includes('[catalog-metadata]'))).toBe(true);
  expect(f.calls.filter(call => call.path === '/api/catalog/metadata' && !call.query.includes('scope=episode'))).toHaveLength(1);
  expect(f.errors).toEqual([]);
});

test('Chinese catalog metadata transient errors retry automatically in background and missing translations keep originals silently', async ({ page }) => {
  let attempts = 0;
  const warnings = [];
  page.on('console', msg => { if (msg.type() === 'warning') warnings.push(msg.text()); });
  const f = await fixture(page, {
    language: 'zh-CN', url: '/?view=movies',
    movies: { movies: [{ ...browseReleases(1)[0], id: 'tt1234567', kind: 'movie', name: 'Original Movie' }], updatedAt: new Date().toISOString() },
    catalogMetadata: route => ++attempts === 1 ? route.fulfill({ status: 503, body: 'Provider unavailable' }) :
      route.fulfill({ json: { available: false, metadata: {} } }),
  });
  await page.locator('.movie-card button').click();
  const dialog = page.locator('#movie-dialog');
  await expect(page.locator('#movie-detail-title')).toHaveText('Original Movie');
  await expect.poll(() => attempts, { timeout: 5000 }).toBe(2);
  await expect(dialog.locator('[data-metadata-retry]')).toHaveCount(0);
  await expect(dialog).not.toContainText('中文资料加载失败');
  await expect(dialog).not.toContainText('暂无中文资料');
  expect(warnings.some(text => text.includes('[catalog-metadata]'))).toBe(true);
  expect(f.errors).toEqual([]);
});

test('Chinese metadata late responses preserve the selected movie and original acquisition', async ({ page }) => {
  const movies = browseReleases(2);
  let releaseFirst;
  const f = await fixture(page, {
    language: 'zh-CN', url: '/?view=movies',
    movies: { movies, updatedAt: new Date().toISOString() },
    catalogMetadata: async (route, url) => {
      if (url.searchParams.get('id') === movies[0].id) await new Promise(resolve => { releaseFirst = resolve; });
      return route.fulfill({ json: { available: true, metadata: {
        name: url.searchParams.get('id') === movies[0].id ? '第一部电影' : '第二部电影',
        sourceName: 'Wikidata', sourceUrl: 'https://www.wikidata.org/wiki/Q1',
      } } });
    },
    catalogDownloads: { downloads: [{ name: 'Original.Release.Name', magnet: `magnet:?xt=urn:btih:${'b'.repeat(40)}` }] },
  });
  await page.locator('.movie-card button').first().click();
  await page.keyboard.press('Escape');
  await page.locator('.movie-card button').nth(1).click();
  await expect(page.locator('#movie-detail-title')).toHaveText('第二部电影');
  await expect.poll(() => typeof releaseFirst).toBe('function');
  releaseFirst();
  await expect(page.locator('.movie-card').first()).toContainText('第一部电影');
  await expect(page.locator('#movie-detail-title')).toHaveText('第二部电影');
  const download = page.locator('#movie-dialog [data-action="catalog-add"]');
  await expect(download).toHaveAttribute('data-id', movies[1].id);
  await expect(page.locator('#movie-dialog [data-action="catalog-search"]')).toHaveAttribute('data-query', movies[1].searchQuery);
  expect(f.errors).toEqual([]);
});

test('Chinese library loads selected episode details without changing its ownership ID', async ({ page }) => {
  const item = { id: 'review-episode', fileName: 'Original.S01E02.mp4', contentState: 'ready',
    previewState: 'ready', decision: 'undecided', deleteState: 'active',
    catalog: { id: 'tt1234567:1:2', kind: 'series', name: 'Original show', year: 2026, season: 1, episode: 2 } };
  const f = await fixture(page, {
    language: 'zh-CN', url: '/?view=media',
    catalogMetadata: (route, url) => route.fulfill({ json: url.searchParams.has('scope') ?
      { available: true, metadata: { episodeName: '第二集', episodeSummary: '第二集中文内容', sourceName: 'TMDB', sourceUrl: 'https://www.themoviedb.org/tv/42/season/1/episode/2' } } :
      { available: true, episodeDetails: true, metadata: { name: '中文剧集', summary: '整剧介绍', sourceName: 'TMDB', sourceUrl: 'https://www.themoviedb.org/tv/42' } } }),
    mediaLibrary: (route, url) => {
      if (url.pathname === '/api/media-library') return route.fulfill({ json: { items: [item] } });
      if (url.pathname.endsWith('/previews')) return route.fulfill({ json: { status: 'ready', images: [] } });
      if (url.pathname.endsWith('/decision')) { item.decision = 'kept'; return route.fulfill({ json: { decision: 'kept' } }); }
      return route.fulfill({ status: 404 });
    },
  });
  await page.locator('.media-list-card').first().click();
  await expect(page.locator('.media-detail-header h2')).toHaveText('中文剧集');
  await page.locator('.media-description summary').click();
  await expect(page.locator('#media-detail')).toContainText('第二集中文内容');
  await expect(page.locator('#media-detail')).toContainText('本集简介');
  await expect(page.locator('.media-list-card')).toContainText('中文剧集');
  await expect(page.locator('[data-media-action="keep"]')).toHaveCount(0);
  expect(f.calls.filter(call => call.query.includes('scope=episode'))).toHaveLength(1);
  expect(f.errors).toEqual([]);
});

test('media search selects a newly translated match without waiting for library polling', async ({ page }) => {
  await page.clock.install();
  let releaseMetadata;
  const item = { id: 'late-title', fileName: 'original.mp4', contentState: 'ready', previewState: 'ready',
    decision: 'undecided', deleteState: 'active',
    catalog: { id: 'tt1234567', kind: 'movie', name: 'Original Film', year: 2026 } };
  const f = await fixture(page, {
    language: 'zh-CN', url: '/?view=media',
    catalogMetadata: async route => {
      await new Promise(resolve => { releaseMetadata = resolve; });
      return route.fulfill({ json: { available: true, metadata: { name: '中文电影' } } });
    },
    mediaLibrary: (route, url) => route.fulfill({ json: url.pathname === '/api/media-library' ?
      { items: [item] } : { status: 'ready', images: [] } }),
  });
  await page.locator('.media-list-card').first().click();
  await expect(page.locator('.media-detail-header h2')).toHaveText('Original Film');
  await expect.poll(() => typeof releaseMetadata).toBe('function');
  await page.clock.pauseAt(new Date(Date.now() + 1000));
  await page.locator('#media-filter').fill('中文');
  await expect(page.locator('.media-list-card')).toHaveCount(0);
  const polls = f.calls.filter(call => call.path === '/api/media-library').length;
  releaseMetadata();
  await expect(page.locator('.media-list-card')).toHaveCount(1);
  await expect(page.locator('.media-detail-header h2')).toHaveText('中文电影');
  await expect(page.locator('.media-list-card.active')).toHaveAttribute('data-media-id', item.id);
  expect(f.calls.filter(call => call.path === '/api/media-library')).toHaveLength(polls);
  await page.locator('#media-filter').fill('original film');
  await expect(page.locator('.media-detail-header h2')).toHaveText('中文电影');
  expect(f.errors).toEqual([]);
});

test('Chinese library metadata preserves previews and shows offline cache attribution', async ({ page }) => {
  let releaseMetadata;
  const item = { id: 'media-zh', fileName: 'original.mp4', contentState: 'ready', previewState: 'ready',
    decision: 'undecided', deleteState: 'active',
    catalog: { id: 'tt1234567', kind: 'movie', name: 'Original Film', year: 2026 } };
  const f = await fixture(page, {
    language: 'zh-CN', url: '/?view=media',
    catalogMetadata: async route => {
      await new Promise(resolve => { releaseMetadata = resolve; });
      return route.fulfill({ json: { available: true, stale: true, metadata: {
        name: '中文电影', summary: '中文简介', stars: ['演员'], director: ['导演'],
        sourceName: 'Wikidata / Chinese Wikipedia', sourceUrl: 'https://zh.wikipedia.org/wiki/电影',
      } } });
    },
    mediaLibrary: (route, url) => {
      if (url.pathname === '/api/media-library') return route.fulfill({ json: { items: [item] } });
      if (url.pathname.endsWith('/previews')) return route.fulfill({ json: {
        status: 'ready', images: Array.from({ length: 12 }, (_, i) => ({ index: i + 1, url: `/preview-${i}.webp` })),
      } });
      if (url.pathname.endsWith('/decision')) {
        item.decision = 'kept';
        return route.fulfill({ json: { decision: 'kept' } });
      }
      return route.fulfill({ status: 404 });
    },
  });
  await page.locator('.media-list-card').first().click();
  await expect(page.locator('.preview-frame img')).toHaveCount(12);
  await expect(page.locator('[data-preview-status]')).toContainText('12');
  await page.evaluate(() => { window.originalPreview = document.querySelector('.preview-frame img'); });
  await expect.poll(() => typeof releaseMetadata).toBe('function');
  releaseMetadata();
  await expect(page.locator('.media-detail-header h2')).toHaveText('中文电影');
  await expect(page.locator('#media-detail')).not.toContainText('当前显示缓存的中文资料');
  await expect(page.locator('#media-detail')).toContainText('维基数据／中文维基百科');
  await expect(page.locator('[data-preview-status]')).not.toContainText('加载');
  expect(await page.evaluate(() => window.originalPreview === document.querySelector('.preview-frame img'))).toBe(true);
  await expect(page.locator('[data-media-action="keep"]')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});

const designSearchResults = (count, start = 0) => Array.from({ length: count }, (_, index) => ({
  name: `Result ${start + index + 1}`,
  magnet: `magnet:?xt=urn:btih:${String(start + index + 1).padStart(40, '0')}`,
  provider: 'Archive',
}));
function reviewFixture(count) {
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
test('native checkboxes show token-based keyboard focus across task screens', async ({ page }) => {
  const f = await fixture(page, reviewFixture(2));
  const checkFocus = async control => {
    await control.focus();
    await page.keyboard.press('Shift+Tab');
    await page.keyboard.press('Tab');
    await expect(control).toBeFocused();
    expect(await control.evaluate(node => node.matches(':focus-visible'))).toBe(true);
    await expect(control).toHaveCSS('outline-style', 'solid');
    await expect(control).toHaveCSS('outline-width', '2px');
    await expect(control).toHaveCSS('outline-offset', '3px');
  };
  await checkFocus(page.locator('#add-review'));
  await checkFocus(page.locator('.review-file-checkbox').first());
  await page.locator('.main-nav [data-view="discover"]').click();
  await page.locator('#search-providers summary').click();
  await checkFocus(page.locator('#search-providers input[type="checkbox"]').first());
  await page.locator('#settings-button').click();
  const toggle = page.locator('.switch-control input').first();
  await toggle.focus();
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Tab');
  await expect(toggle).toBeFocused();
  await expect(toggle.locator('+ .switch-track')).toHaveCSS('outline-style', 'solid');
  expect(f.errors).toEqual([]);
});

test.describe('UI task clarity', () => {
  for (const width of [1440, 390, 320]) test(`file review controls and selected size remain reachable at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await fixture(page, reviewFixture(120));
    const boxes = page.locator('.review-file-checkbox'), toolbar = page.locator('.review-actions');
    await expect(boxes).toHaveCount(120);
    await boxes.last().focus();
    await page.keyboard.press('Space');
    await expect(toolbar).toContainText('119 of 120 selected');
    await page.screenshot({ path: test.info().outputPath(`review-${width}.png`) });
    await expect(toolbar).toBeInViewport({ ratio: 1 });
    await expect(toolbar).toContainText('119 MB');
    const box = await boxes.last().boundingBox(), tools = await toolbar.boundingBox();
    expect(box.y).toBeGreaterThanOrEqual(tools.y + tools.height);
    const polls = f.polls();
    await expect.poll(f.polls).toBeGreaterThan(polls);
    await expect(toolbar).toBeInViewport({ ratio: 1 });
    for (let index = 0; index < 20; index++) await page.keyboard.press('Shift+Tab');
    const focused = page.locator('.review-file-checkbox:focus');
    await expect(focused).toHaveCount(1);
    expect((await focused.boundingBox()).y).toBeGreaterThanOrEqual((await toolbar.boundingBox()).y + (await toolbar.boundingBox()).height);
    const position = await page.evaluate(() => scrollY);
    await toolbar.getByRole('button', { name: 'Cancel download', exact: true }).click();
    await expect(page.locator('#confirm-dialog')).toBeVisible();
    await page.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(toolbar.getByRole('button', { name: 'Cancel download', exact: true })).toBeFocused();
    expect(Math.abs(await page.evaluate(() => scrollY) - position)).toBeLessThan(2);
    await expect(toolbar).toContainText('119 of 120 selected');
    await toolbar.getByRole('button', { name: 'Clear', exact: true }).click();
    await expect(toolbar).toContainText('0 B');
    await expect(toolbar.getByRole('button', { name: 'Download selected' })).toBeDisabled();
    await boxes.last().check();
    await expect(toolbar).toContainText('1 of 120 selected');
    await expect(toolbar).toContainText('1.0 MB');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
  test('file selection freezes while confirming and survives failure for retry', async ({ page }) => {
    let release, attempts = 0;
    const f = await fixture(page, {
      ...reviewFixture(3),
      mutation: async (route, url, state) => {
        expect(url.pathname).toBe('/api/selection');
        if (++attempts === 1) {
          await new Promise(resolve => { release = resolve; });
          return route.fulfill({ status: 503, body: 'Unable to save the selection' });
        }
        Object.assign(state.Torrents.abc, { Review: false, Started: true, Status: 'downloading' });
        return route.fulfill({ body: 'OK' });
      },
    });
    const boxes = page.locator('.review-file-checkbox');
    await expect(boxes).toHaveCount(3);
    await boxes.nth(1).uncheck();
    await page.getByRole('button', { name: 'Download selected' }).click();
    await expect.poll(() => !!release).toBeTruthy();
    await expect(page.locator('.review-actions')).toHaveAttribute('aria-busy', 'true');
    for (let index = 0; index < 3; index++) await expect(boxes.nth(index)).toBeDisabled();
    release();
    await expect(page.locator('#notice')).toContainText('Unable to save');
    await expect(boxes.first()).toBeEnabled();
    await expect(page.locator('.review-actions')).toHaveAttribute('aria-busy', 'false');
    await expect(boxes.first()).toBeChecked();
    await expect(boxes.nth(1)).not.toBeChecked();
    await page.getByRole('button', { name: 'Download selected' }).click();
    await expect(page.locator('.review-actions')).toHaveCount(0);
    await expect.poll(() => page.evaluate(() => document.documentElement.style.getPropertyValue('--review-actions-height'))).toBe('0px');
    expect(f.calls.filter(call => call.path === '/api/selection').map(call => JSON.parse(call.body))).toEqual([
      { infoHash: 'abc', all: true, excludeIndices: [1] },
      { infoHash: 'abc', all: true, excludeIndices: [1] },
    ]);
    expect(f.errors).toEqual([]);
  });
  for (const auto of [true, false]) for (const review of [false, true]) test(`quick add describes auto=${auto} review=${review} accurately`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    const state = initialState();
    state.Config.AutoStart = auto;
    const f = await fixture(page, { state });
    await page.locator('#add-review').setChecked(review);
    const submit = page.locator('#add-form button[type="submit"]');
    await expect(submit).toHaveText(review ? 'Choose files' : 'Add torrent');
    await page.locator('#torrent-source').fill('magnet:?xt=urn:btih:1111111111111111111111111111111111111111');
    await submit.click();
    await expect.poll(() => f.calls.some(call => call.path === '/api/magnet')).toBe(true);
    expect(f.calls.find(call => call.path === '/api/magnet').query).toBe(review ? '?review=1' : '');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
  test('filtered transfers show the visible count and honest global bulk scope', async ({ page }) => {
    const f = await fixture(page, {
      state: longWorkspaceState(),
      mutation: (route, url, state) => {
        expect(url.pathname).toBe('/api/torrents');
        for (const torrent of Object.values(state.Torrents)) Object.assign(torrent, { Started: false, Status: 'paused' });
        return route.fulfill({ body: 'OK' });
      },
    });
    await page.locator('[data-library-scope="downloading"]').click();
    await page.locator('#library-filter').fill('  Transfer 20  ');
    await expect(page.locator('#library article')).toHaveCount(1);
    await expect(page.locator('#library-count')).toHaveText('1 of 20');
    await expect(page.locator('#library-filter-help')).toContainText('hidden');
    await expect(page.locator('#pause-all')).toHaveAttribute('aria-describedby', 'library-filter-help');
    await page.locator('#pause-all').click();
    expect(f.calls.filter(call => call.path === '/api/torrents').map(call => call.body)).toEqual(['stop']);
    await page.locator('#library-filter-clear').click();
    await expect(page.locator('#library-count')).toHaveText('20');
    await expect(page.locator('#library-filter-help')).toBeHidden();
    await expect(page.locator('#library .status-pill').filter({ hasText: 'Paused' })).toHaveCount(20);
    expect(f.errors).toEqual([]);
  });
  test('transfer state markers do not claim completion while checking or failing', async ({ page }) => {
    const state = initialState(), base = state.Torrents.abc;
    state.Downloads = { Name: 'downloads', Directory: true, Children: [] };
    state.Torrents = Object.fromEntries(['downloading', 'checking', 'paused', 'complete', 'error'].map(status => [status, {
      ...base, InfoHash: status, Name: status, Status: status, Started: status !== 'paused',
      Percent: 100, Ready: status === 'complete', Error: status === 'error' ? 'Disk is full' : '',
    }]));
    const f = await fixture(page, { state });
    await page.locator('[data-library-scope="downloading"]').click();
    for (const status of ['downloading', 'checking', 'paused', 'error']) {
      await expect(page.locator(`#library .library-entry[data-hash="${status}"] .row-icon`)).not.toHaveText('✓');
    }
    await expect(page.locator('#library .library-entry[data-hash="complete"]')).toHaveCount(0);
    const pillStyles = await page.locator('#library .status-pill').evaluateAll(nodes => nodes.map(node => ({
      color: getComputedStyle(node).color,
      backgroundColor: getComputedStyle(node).backgroundColor,
    })));
    expect(pillStyles.every(style => style.color === 'rgb(255, 255, 255)')).toBe(true);
    expect(new Set(pillStyles.map(style => style.backgroundColor)).size).toBeGreaterThanOrEqual(4);
    const polls = f.polls();
    Object.assign(f.state.Torrents.error, { Status: 'downloading', Error: 'Disk remains full' });
    await expect.poll(f.polls).toBeGreaterThan(polls);
    await expect(page.locator('#library .library-entry[data-hash="error"] .torrent-error')).toHaveText('Disk remains full');
    await expect(page.locator('#library .library-entry[data-hash="error"] .status-pill')).toHaveText('Error');
    expect(f.errors).toEqual([]);
  });
  test('file disclosure uses a singular count and explains pending metadata', async ({ page }) => {
    const state = initialState();
    state.Downloads = { Name: 'downloads', Directory: true, Children: [] };
    const f = await fixture(page, { state });
    await expect(page.locator('.torrent-files summary')).toHaveText('1 file');
    Object.assign(f.state.Torrents.abc, { Loaded: false, Status: 'metadata', Files: [] });
    await expect(page.locator('.torrent-files summary')).toHaveText('Getting file list…');
    expect(f.errors).toEqual([]);
  });
  test('provider selection buttons affect matches without changing hidden choices', async ({ page }) => {
    const f = await fixture(page, { searchOptions: nativeSearchOptions() });
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-provider-summary').click();
    await page.locator('#search-provider-filter').fill('nyaa');
    await expect(page.locator('#search-provider-none')).toHaveText('Clear matches');
    await page.locator('#search-provider-none').click();
    await expect(page.getByRole('checkbox', { name: 'Nyaa', exact: true })).not.toBeChecked();
    expect(await page.locator('#search-provider-list input:checked').evaluateAll(inputs => inputs.map(input => input.value))).toEqual(['archive', 'yts', 'apibay']);
    await expect(page.locator('#search-provider-match-status')).toContainText('1 of 4');
    await page.locator('#search-provider-all').click();
    expect(await page.locator('#search-provider-list input:checked').count()).toBe(4);
    await expect(page.locator('#search-provider-all')).toBeDisabled();
    await page.locator('#search-provider-clear').click();
    await expect(page.locator('#search-provider-filter')).toBeFocused();
    await expect(page.locator('#search-provider-filter')).toHaveValue('');
    await expect(page.locator('#search-provider-none')).toHaveText('Clear all');
    await page.locator('#search-category').selectOption('100401');
    await page.locator('#search-sort').selectOption('seeders');
    await page.locator('#search-provider-filter').fill('nyaa');
    await page.locator('#search-provider-none').click();
    await page.locator('#search-reset').click();
    await expect(page.locator('#search-category')).toHaveValue('');
    await expect(page.locator('#search-sort')).toHaveValue('provider');
    await expect(page.locator('#search-provider-filter')).toHaveValue('');
    expect(await page.locator('#search-provider-list input:checked').count()).toBe(4);
    expect(f.errors).toEqual([]);
  });
  test('empty provider matches explain recovery without offering ineffective buttons', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    const f = await fixture(page);
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-provider-summary').click();
    await page.locator('#search-provider-filter').fill('no such provider');
    await expect(page.locator('#search-provider-match-status')).toContainText('No providers match');
    await expect(page.locator('#search-provider-all')).toBeDisabled();
    await expect(page.locator('#search-provider-none')).toBeDisabled();
    await page.locator('#search-provider-clear').click();
    await expect(page.locator('.search-provider-choice:visible')).toHaveCount(3);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
  test('invalid native category selection reveals and focuses the required provider', async ({ page }) => {
    const f = await fixture(page, { searchOptions: nativeSearchOptions() });
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-category').selectOption('100401');
    await page.locator('#search-provider-summary').click();
    await page.getByRole('checkbox', { name: 'Nyaa', exact: true }).uncheck();
    await page.locator('#search-provider-filter').fill('archive');
    await page.locator('#search-query').fill('release');
    await page.locator('#search-submit').click();
    await expect(page.getByRole('checkbox', { name: 'Nyaa', exact: true })).toBeFocused();
    await expect(page.locator('#search-category')).toHaveValue('100401');
    expect(f.calls.filter(call => call.path === '/api/search')).toHaveLength(0);
    expect(f.errors).toEqual([]);
  });
  for (const filtered of [false, true]) test(`missing provider selection focuses a recovery control with empty matches=${filtered}`, async ({ page }) => {
    const f = await fixture(page);
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-provider-summary').click();
    await page.locator('#search-provider-none').click();
    if (filtered) await page.locator('#search-provider-filter').fill('no matching provider');
    await page.locator('#search-query').fill('release');
    await page.locator('#search-submit').click();
    await expect(page.locator('#search-status')).toHaveText('Select at least one provider.');
    await expect(filtered ? page.locator('#search-provider-clear') : page.getByRole('checkbox', { name: 'Internet Archive', exact: true })).toBeFocused();
    expect(f.calls.filter(call => call.path === '/api/search')).toHaveLength(0);
    expect(f.errors).toEqual([]);
  });
  test('domain server channels, health badges, healthy filter, and live server probing work cleanly', async ({ page }) => {
    const channelOptions = {
      healthyTrackers: 9,
      categories: [
        { id: 1000, name: 'Console / Games' },
        { id: 2000, name: 'Movies', parent: 9000 },
        { id: 4000, name: 'PC / Software' },
        { id: 5000, name: 'TV', parent: 9000 },
        { id: 5070, name: 'Anime', parent: 5000 },
        { id: 7000, name: 'Books' },
        { id: 9000, name: 'Video / Live Action' },
      ],
      providers: [
        { id: 'therarbg', name: 'TheRARBG', categories: [1000, 2000, 4000, 5000, 7000, 9000], domains: ['video', 'games', 'archive', 'software'], weight: 92, status: 'healthy', latencyMs: 185, preferredHost: 'therarbg.to' },
        { id: 'kiwix', name: 'Kiwix Library', categories: [7000], domains: ['archive'], weight: 88, status: 'healthy', latencyMs: 210 },
        { id: 'fitgirl', name: 'FitGirl Repacks', categories: [1000, 4000], domains: ['games'], weight: 86, status: 'degraded', latencyMs: 1450 },
        { id: 'dmhy', name: 'DMHY', categories: [5070], domains: ['anime', 'games'], weight: 84, status: 'healthy', latencyMs: 160 },
        { id: 'deadvideo', name: 'Blocked Video Index', categories: [2000, 9000], domains: ['video'], weight: 22, status: 'unavailable' },
      ],
    };
    const probedOptions = {
      ...channelOptions,
      healthyTrackers: 14,
      providers: channelOptions.providers.map(provider =>
        provider.id === 'fitgirl' ? { ...provider, status: 'healthy', weight: 94, latencyMs: 240 } : provider),
    };
    const f = await fixture(page, { searchOptions: channelOptions, searchProbe: probedOptions });
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-provider-summary').click();
    await expect(page.locator('#search-health-summary')).toContainText('3 healthy');
    await expect(page.locator('#search-health-summary')).toContainText('9 fast trackers active');
    await expect(page.locator('.search-provider-choice[data-key="therarbg"]')).toContainText('Healthy · W92 · 185 ms');
    await expect(page.locator('.search-provider-choice[data-key="therarbg"]')).toContainText('therarbg.to');
    await expect(page.locator('.search-provider-choice[data-key="deadvideo"]')).toContainText('Unavailable');

    await page.locator('[data-search-domain="video"]').click();
    await expect(page.locator('[data-search-domain="video"]')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#search-category')).toHaveValue('9000');
    expect(await page.locator('#search-provider-list input:checked').evaluateAll(inputs => inputs.map(i => i.value))).toEqual(['therarbg']);

    await page.locator('[data-search-domain="archive"]').click();
    await expect(page.locator('#search-category')).toHaveValue('');
    expect(await page.locator('#search-provider-list input:checked').evaluateAll(inputs => inputs.map(i => i.value))).toEqual(['therarbg', 'kiwix']);

    await page.locator('[data-search-domain="games"]').click();
    expect(await page.locator('#search-provider-list input:checked').evaluateAll(inputs => inputs.map(i => i.value))).toEqual(['therarbg', 'fitgirl', 'dmhy']);

    await page.locator('#search-reset').click();
    await expect(page.locator('[data-search-domain="all"]')).toHaveAttribute('aria-pressed', 'true');
    expect(await page.locator('#search-provider-list input:checked').count()).toBe(5);

    await page.locator('#search-provider-healthy').click();
    expect(await page.locator('#search-provider-list input:checked').evaluateAll(inputs => inputs.map(i => i.value))).toEqual(['therarbg', 'kiwix', 'fitgirl', 'dmhy']);

    await page.locator('#search-provider-probe').click();
    await expect(page.locator('#search-status')).toContainText('Tested 5 servers · 4 reachable · 14 fast trackers active.');
    await expect(page.locator('.search-provider-choice[data-key="fitgirl"]')).toContainText('Healthy · W94 · 240 ms');
    expect(f.calls.some(call => call.path === '/api/search/probe' && call.method === 'POST')).toBe(true);
    expect(f.errors).toEqual([]);
  });
});
test.describe('UI design review', () => {
  for (const width of [1440, 390]) test(`notifications stay visible without moving a long list at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await fixture(page, {
      state: longWorkspaceState(),
      mutation: (route, url) => route.fulfill(url.pathname === '/api/torrent' ?
        { status: 503, body: 'Storage is temporarily unavailable. Retry this transfer later.' } : { body: 'OK' }),
    });
    const action = page.locator('[data-action="torrent-toggle"]').last();
    await action.scrollIntoViewIfNeeded();
    const before = await action.boundingBox();
    await action.click();
    const notice = page.locator('#notice');
    await expect(notice).toContainText('Storage is temporarily unavailable');
    await expect(notice).toHaveAttribute('role', 'alert');
    await expect(notice).toBeInViewport({ ratio: 1 });
    expect(Math.abs((await action.boundingBox()).y - before.y)).toBeLessThan(2);
    if (width < 680) {
      const box = await notice.boundingBox(), nav = await page.locator('.main-nav').boundingBox();
      expect(box.y + box.height).toBeLessThanOrEqual(nav.y);
    }
    await notice.getByRole('button', { name: 'Dismiss notification' }).click();
    await expect(notice).toBeHidden();
    await page.locator('#torrent-upload').setInputFiles({
      name: 'sample.torrent', mimeType: 'application/x-bittorrent', buffer: Buffer.from('fixture'),
    });
    await expect(notice).toContainText('Added 1 torrent file');
    await expect(notice).toHaveAttribute('role', 'status');
    await expect(notice).toBeInViewport({ ratio: 1 });
    await page.screenshot({ path: test.info().outputPath(`notification-${width}.png`) });
    expect(f.errors).toEqual([]);
  });
  for (const close of ['close', 'cancel']) test(`settings ${close} returns to the same browsing position`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const f = await fixture(page, { state: longWorkspaceState() });
    await page.locator('.main-nav [data-view="library"]').click();
    const row = page.locator('.library-row').nth(40);
    await row.scrollIntoViewIfNeeded();
    const before = await row.boundingBox();
    await page.locator('#settings-button').click();
    await expect(page.locator('#config-directory')).toBeFocused();
    await expect(page.locator('#config-directory')).toBeInViewport();
    if (close === 'close') await page.getByRole('button', { name: 'Back from settings' }).click();
    if (close === 'cancel') {
      await page.locator('#config-directory').fill('./cancel-draft');
      await page.getByRole('button', { name: 'Discard changes', exact: true }).click();
    }
    await expect(page.locator('#settings-dialog')).toBeHidden();
    await expect(page.locator('#settings-button')).toBeFocused();
    await expect.poll(async () => Math.abs((await row.boundingBox()).y - before.y)).toBeLessThan(2);
    expect(f.errors).toEqual([]);
  });
  test('transfer errors do not appear inside unrelated open settings', async ({ page }) => {
    const f = await fixture(page, {
      mutation: route => route.fulfill({ status: 503, body: 'Unable to pause this transfer' }),
    });
    await page.locator('[data-action="torrent-toggle"]').click();
    await page.locator('#settings-button').click();
    await expect(page.locator('#notice')).toContainText('Unable to pause');
    await expect(page.locator('#settings-dialog .dialog-error')).toHaveCount(0);
    expect(f.errors).toEqual([]);
  });
  test('a failed older settings save does not mark a reopened draft as invalid', async ({ page }) => {
    let release;
    const f = await fixture(page, {
      mutation: async route => {
        await new Promise(resolve => { release = resolve; });
        return route.fulfill({ status: 503, body: 'Earlier settings could not be saved' });
      },
    });
    await page.locator('#settings-button').click();
    await page.locator('#config-directory').fill('/earlier-draft');
    await page.getByRole('button', { name: 'Save settings' }).click();
    await expect.poll(() => !!release).toBeTruthy();
    await page.getByRole('button', { name: 'Discard changes', exact: true }).click();
    await page.locator('#settings-button').click();
    await page.locator('#config-directory').fill('/new-draft');
    release();
    await expect(page.locator('#notice')).toContainText('Earlier settings');
    await expect(page.locator('#settings-dialog .dialog-error')).toHaveCount(0);
    await expect(page.locator('#config-directory')).toHaveValue('/new-draft');
    await expect(page.locator('#config-directory')).toBeFocused();
    expect(f.errors).toEqual([]);
  });
  for (const width of [320, 390]) test(`mobile navigation remains reachable below long lists at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await fixture(page, { state: longWorkspaceState() });
    await page.locator('.main-nav [data-view="library"]').click();
    await page.locator('.library-row').last().scrollIntoViewIfNeeded();
    const nav = page.locator('.main-nav');
    await expect(nav).toBeInViewport({ ratio: 1 });
    const last = await page.locator('.library-row').last().boundingBox(), box = await nav.boundingBox();
    expect(last.y + last.height).toBeLessThanOrEqual(box.y);
    await page.screenshot({ path: test.info().outputPath(`mobile-navigation-${width}.png`) });
    await page.locator('.main-nav [data-view="discover"]').click();
    await page.locator('.main-nav [data-view="library"]').click();
    await expect(page.locator('#torrent-source')).toBeInViewport({ ratio: 1 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
  test('switching to cached search starts at its controls instead of another view offset', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const f = await fixture(page, { state: longWorkspaceState(), search: { results: designSearchResults(45), more: false } });
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-query').fill('release');
    await page.locator('#search-submit').click();
    await expect(page.locator('#search-results .row')).toHaveCount(40);
    await page.locator('.main-nav [data-view="library"]').click();
    await page.locator('.library-row').nth(40).scrollIntoViewIfNeeded();
    await page.locator('[data-view="discover"]').click();
    await expect(page.locator('#search-query')).toBeInViewport({ ratio: 1 });
    await expect(page.locator('#search-results .row')).toHaveCount(40);
    await expect(page.locator('#search-query')).toHaveValue('release');
    expect(f.errors).toEqual([]);
  });
  for (const width of [1440, 390]) test(`revealing search results keeps keyboard focus on the new rows at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await fixture(page, { search: { results: designSearchResults(45), more: false } });
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-query').fill('release');
    await page.locator('#search-submit').click();
    await expect(page.locator('#search-results .row')).toHaveCount(40);
    await page.locator('#search-show-more').focus();
    await page.keyboard.press('Enter');
    await expect(page.locator('#search-results .row')).toHaveCount(45);
    const next = page.locator('#search-results .row').nth(40);
    await expect(next.getByRole('button', { name: 'Add torrent', exact: true })).toBeFocused();
    await expect(next).toBeInViewport({ ratio: 1 });
    await page.keyboard.press('Tab');
    await expect(next.getByRole('button', { name: 'Choose files', exact: true })).toBeFocused();
    expect(f.errors).toEqual([]);
  });
  for (const interruption of ['none', 'focus', 'view', 'scroll']) test(`loading search results reveals new rows without stealing ${interruption} context`, async ({ page }) => {
    let release;
    const f = await fixture(page, {
      search: async (route, url) => {
        const more = url.searchParams.get('page') === '2';
        if (more) await new Promise(resolve => { release = resolve; });
        return route.fulfill({ json: { results: designSearchResults(more ? 5 : 40, more ? 40 : 0), more: !more } });
      },
    });
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-query').fill('release');
    await page.locator('#search-submit').click();
    await expect(page.locator('#search-results .row')).toHaveCount(40);
    await page.locator('#search-more').click();
    await expect.poll(() => !!release).toBeTruthy();
    await expect(page.locator('#search-page-status')).toHaveText('Loading more results…');
    await expect(page.locator('#search-page-status')).toBeInViewport();
    if (interruption === 'focus') await page.locator('#search-query').fill('another query');
    if (interruption === 'view') await page.locator('.main-nav [data-view="library"]').click();
    if (interruption === 'scroll') await page.evaluate(() => scrollBy(0, -500));
    const scroll = await page.evaluate(() => scrollY);
    release();
    await expect(page.locator('#search-results .row')).toHaveCount(45);
    if (interruption === 'none') await expect(page.locator('#search-results .row').nth(40).getByRole('button', { name: 'Add torrent', exact: true })).toBeFocused();
    if (interruption === 'focus') await expect(page.locator('#search-query')).toBeFocused();
    if (interruption === 'view') await expect(page.locator('.main-nav [data-view="library"]')).toBeFocused();
    if (interruption === 'scroll') expect(Math.abs(await page.evaluate(() => scrollY) - scroll)).toBeLessThan(2);
    expect(f.errors).toEqual([]);
  });
  for (const more of [true, false]) test(`duplicate-only search pages preserve focus with more=${more}`, async ({ page }) => {
    const f = await fixture(page, {
      search: (route, url) => route.fulfill({ json: {
        results: designSearchResults(40),
        more: url.searchParams.get('page') === '1' || more,
      } }),
    });
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-query').fill('release');
    await page.locator('#search-submit').click();
    await page.locator('#search-more').click();
    await expect(page.locator('#search-results .row')).toHaveCount(40);
    const status = page.locator('#search-page-status');
    await expect(status).toContainText('No new results');
    await expect(status).toBeInViewport({ ratio: 1 });
    if (more) await expect(page.locator('#search-more')).toBeFocused();
    else await expect(status).toBeFocused();
    expect(f.errors).toEqual([]);
  });
  test('search pagination errors and retry stay beside the loaded results', async ({ page }) => {
    let pages = 0;
    const f = await fixture(page, {
      search: (route, url) => {
        if (url.searchParams.get('page') === '2') {
          if (++pages === 1) return route.fulfill({ status: 503, body: 'Provider temporarily unavailable' });
          return route.fulfill({ json: { results: designSearchResults(5, 40), more: false } });
        }
        return route.fulfill({ json: { results: designSearchResults(40), more: true } });
      },
    });
    await page.locator('[data-view="discover"]').click();
    await page.locator('#search-query').fill('release');
    await page.locator('#search-submit').click();
    await page.locator('#search-more').click();
    const error = page.locator('#search-page-status');
    await expect(error).toHaveAttribute('role', 'alert');
    await expect(error).toContainText('Provider temporarily unavailable');
    await expect(error).toBeInViewport({ ratio: 1 });
    await expect(page.locator('#search-results .row')).toHaveCount(40);
    await page.getByRole('button', { name: 'Retry loading more', exact: true }).click();
    await expect(page.locator('#search-results .row')).toHaveCount(45);
    await expect(error).toBeHidden();
    expect(f.errors).toEqual([]);
  });
});
test('Transfers stays compact and accepts multiple dropped torrent files', async ({ page }) => {
  const f = await fixture(page);
  await expect(page.getByText('Download. Open. Play.', { exact: true })).toHaveCount(0);
  await expect(page.getByText('Live progress and simple controls.', { exact: true })).toHaveCount(0);
  expect((await page.locator('#library .library-entry').first().boundingBox()).y).toBeLessThan(380);
  await expect(page.locator('#add-button')).toHaveCount(0);
  expect((await page.locator('#status-strip').boundingBox()).height).toBeLessThan(40);
  const dataTransfer = await page.evaluateHandle(() => {
    const transfer = new DataTransfer();
    transfer.items.add(new File(['first'], 'first.torrent', { type: 'application/x-bittorrent' }));
    transfer.items.add(new File(['second'], 'second.torrent', { type: 'application/x-bittorrent' }));
    return transfer;
  });
  await page.locator('#main').dispatchEvent('dragenter', { dataTransfer });
  await expect(page.locator('#drop-overlay')).toBeVisible();
  await page.locator('#main').dispatchEvent('drop', { dataTransfer });
  await expect(page.locator('#drop-overlay')).toBeHidden();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/torrentfile').length).toBe(2);
  await expect(page.locator('#notice')).toHaveAttribute('role', 'status');
  await expect(page.locator('#notice')).toContainText('Added 2 torrent files');
  expect(await page.evaluate(() => {
    const transfer = new DataTransfer();
    transfer.setData('text/plain', 'magnet:?xt=example');
    return document.getElementById('torrent-source').dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: transfer }));
  })).toBe(true);
  expect(f.errors).toEqual([]);
  await dataTransfer.dispose();
});
test('review mode selects files inline before starting a download', async ({ page }) => {
  const state = initialState();
  state.Capabilities = { TransferFiles: true };
  state.Torrents = {
    abc: {
      InfoHash: 'abc', Name: 'Choose this download', Loaded: true, Started: false, Review: true,
      Active: false, Status: 'review', Size: 3000, Downloaded: 0, Percent: 0, FileCount: 2,
    },
  };
  const f = await fixture(page, {
    state,
    transferFiles: {
      abc: [
        { Path: 'movie.mkv', Size: 2000, Percent: 0, Selected: true },
        { Path: 'extras.txt', Size: 1000, Percent: 0, Selected: true },
      ],
    },
  });
  await expect(page.getByText('Choose files', { exact: true }).first()).toBeVisible();
  const checkboxes = page.locator('.review-file-checkbox');
  await expect(checkboxes).toHaveCount(2);
  await expect(checkboxes.first()).toBeChecked();
  const details = page.locator('.torrent-files');
  await details.locator('summary').click();
  await expect(details).not.toHaveAttribute('open', '');
  await page.waitForTimeout(2200);
  await expect(details).not.toHaveAttribute('open', '');
  await details.locator('summary').click();
  await checkboxes.nth(1).uncheck();
  await expect(page.getByText('1 of 2 selected')).toBeVisible();
  await page.getByRole('button', { name: 'Download selected' }).click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/selection')).toBeTruthy();
  expect(JSON.parse(f.calls.find(call => call.path === '/api/selection').body)).toEqual({
    infoHash: 'abc', all: false, fileIndices: [0],
  });
  await page.getByRole('button', { name: 'Select all' }).click();
  await page.getByRole('button', { name: 'Download selected' }).click();
  const selections = f.calls.filter(call => call.path === '/api/selection');
  expect(JSON.parse(selections.at(-1).body)).toEqual({ infoHash: 'abc', all: true, excludeIndices: [] });
  expect(f.errors).toEqual([]);
});
test('quick add and search can request file review without changing one-click add', async ({ page }) => {
  const f = await fixture(page);
  await page.getByLabel('Choose files first').check();
  await page.locator('#torrent-source').fill('magnet:?xt=urn:btih:abc');
  await page.getByRole('button', { name: 'Choose files' }).click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/magnet' && call.query === '?review=1')).toBeTruthy();
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('open movie');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await page.getByRole('button', { name: 'Choose files', exact: true }).last().click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/url' && call.query === '?review=1')).toBeTruthy();
  expect(f.errors).toEqual([]);
});
test('queue and cleanup settings are saved and queued transfers are not counted active', async ({ page }) => {
  const state = initialState();
  state.Config.MaxActiveDownloads = 1;
  state.Config.CompletedRetentionHours = 24;
  state.Torrents.abc.Active = false;
  state.Torrents.abc.Queued = true;
  state.Torrents.abc.Status = 'queued';
  const f = await fixture(page, { state });
  await expect(page.locator('#stat-active')).toHaveText('0');
  await expect(page.getByText('Queued', { exact: true })).toBeVisible();
  await page.locator('#settings-button').click();
  await expect(page.getByLabel('Maximum simultaneous downloads')).toHaveValue('1');
  await expect(page.getByLabel('Retain completed torrent records (hours)')).toHaveValue('24');
  await page.getByLabel('Maximum simultaneous downloads').fill('2');
  await page.getByLabel('Retain completed torrent records (hours)').fill('48');
  await page.getByRole('button', { name: 'Save settings' }).click();
  const config = JSON.parse(f.calls.find(call => call.path === '/api/configure').body);
  expect(config).toMatchObject({ MaxActiveDownloads: 2, CompletedRetentionHours: 48 });
});
test('empty transfers lead directly to torrent search', async ({ page }) => {
  const state = initialState();
  state.Torrents = {};
  state.Downloads.Children = [];
  await fixture(page, { state });
  await page.getByRole('button', { name: 'Search resources', exact: true }).click();
  await expect(page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('searchbox', { name: 'Resource search', exact: true })).toBeFocused();
});
test('dashboard renders safe text, preserves focus and expanded files while polling', async ({ page }) => {
  const f = await fixture(page);
  await expect(page.getByText('Open movie <img src=x onerror=alert(1)>')).toBeVisible();
  await expect(page.locator('#instance-title')).toHaveText('Test cloud');
  await expect(page).toHaveTitle('Downloads · Test cloud');
  await expect(page.locator('#library img')).toHaveCount(0);
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  await expect(page.locator('#confirm-dialog')).toBeHidden();
  await expect(page.locator('#add-dialog')).toBeVisible();
  expect(await page.evaluate(() => getComputedStyle(document.body).fontFamily)).toContain('Mona Sans');
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Search this folder' }).fill('film');
  await page.getByRole('searchbox', { name: 'Search this folder' }).focus();
  f.state.Torrents.abc.Percent = 70;
  await expect(page.locator('#library progress')).toHaveAttribute('value', '70', { timeout: 5000 });
  await expect(page.getByRole('searchbox', { name: 'Search this folder' })).toBeFocused();
  await expect(page.getByRole('button', { name: 'films', exact: true })).toHaveAttribute('aria-expanded', 'true');
  expect(f.errors).toEqual([]);
  await page.evaluate(() => { document.activeElement?.blur(); scrollTo(0, 0); });
  await page.screenshot({ path: test.info().outputPath('desktop.png'), fullPage: true });
});
test('received but unverified files stay unplayable until verification completes', async ({ page }) => {
  const state = initialState();
  Object.assign(state.Torrents.abc, { Status: 'checking', Downloaded: 1000, Percent: 100 });
  Object.assign(state.Torrents.abc.Files[0], { Downloaded: 1000, Percent: 100, Ready: false });
  const f = await fixture(page, { state });
  await expect(page.getByText('Verifying files', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Play unfinished.mkv', exact: true })).toHaveCount(0);
  await expect(page.locator('[data-key="films/unfinished.mkv"]')).toContainText('Downloading or verifying · 100%');
  f.state.Torrents.abc.Status = 'complete';
  f.state.Torrents.abc.Files[0].Ready = true;
  await expect(page.getByRole('button', { name: 'Play unfinished.mkv', exact: true })).toBeEnabled();
  expect(f.errors).toEqual([]);
});
test('large collapsed file lists stay out of the DOM and hidden views avoid reconciliation', async ({ page }) => {
  const state = initialState();
  state.Torrents.abc.Files = Array.from({ length: 1000 }, (_, i) => ({
    Path: `large/file-${i}.bin`, Size: 1000, Downloaded: 0, Percent: 0, Started: true,
  }));
  const f = await fixture(page, { state });
  await expect(page.locator('.torrent-files summary')).toHaveText('1000 files');
  await expect(page.locator('.torrent-file')).toHaveCount(0);
  await page.locator('.torrent-files summary').click();
  await expect(page.locator('.torrent-file')).toHaveCount(1000);
  await page.locator('.torrent-file').first().getByRole('button', { name: 'Stop', exact: true }).focus();
  f.state.Torrents.abc.Downloaded = 700;
  await expect(page.locator('#library .library-transfer-meta')).toContainText('700 B');
  await expect(page.locator('.torrent-file').first().getByRole('button', { name: 'Stop', exact: true })).toBeFocused();
  await page.locator('.torrent-files summary').click();
  await expect(page.locator('.torrent-file')).toHaveCount(0);
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  const polls = f.polls();
  f.state.Torrents.abc.Downloaded = 800;
  await expect.poll(f.polls).toBeGreaterThan(polls);
  await expect(page.locator('#library .library-transfer-meta')).toContainText('700 B');
  await page.locator('.main-nav').getByRole('button', { name: 'Downloads', exact: true }).click();
  await expect(page.locator('#library .library-transfer-meta')).toContainText('800 B');
  expect(f.errors).toEqual([]);
});
test('capability-based transfer files load only while expanded', async ({ page }) => {
  const torrent = initialState().Torrents.abc;
  delete torrent.Files;
  torrent.FileCount = 2;
  const files = [
    { Path: 'large/one.bin', Size: 1000, Downloaded: 500, Percent: 50, Started: true },
    { Path: 'large/two.bin', Size: 1000, Downloaded: 1000, Percent: 100, Started: true, Ready: true },
  ];
  const f = await fixture(page, {
    state: { Capabilities: { TransferFiles: true }, Torrents: { abc: torrent } },
    transferFiles: { abc: files },
  });
  expect(f.calls.filter(call => call.path === '/api/torrent/files')).toHaveLength(0);
  await expect(page.locator('.torrent-files summary')).toHaveText('2 files');
  await page.locator('.torrent-files summary').click();
  await expect(page.locator('.torrent-file')).toHaveCount(2);
  await expect.poll(() => f.calls.filter(call => call.path === '/api/torrent/files').length).toBeGreaterThanOrEqual(1);
  await page.locator('.torrent-file').first().getByRole('button', { name: 'Stop' }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/file').length).toBe(1);
  await expect.poll(() => f.calls.filter(call => call.path === '/api/torrent/files').length).toBeGreaterThanOrEqual(2);
  await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
  const hiddenCount = f.calls.filter(call => call.path === '/api/torrent/files').length;
  await page.waitForTimeout(2200);
  expect(f.calls.filter(call => call.path === '/api/torrent/files')).toHaveLength(hiddenCount);
  await page.locator('.main-nav').getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.locator('.torrent-files summary').click();
  await expect(page.locator('.torrent-file')).toHaveCount(0);
  const count = f.calls.filter(call => call.path === '/api/torrent/files').length;
  await page.waitForTimeout(2200);
  expect(f.calls.filter(call => call.path === '/api/torrent/files')).toHaveLength(count);
  expect(f.errors).toEqual([]);
});
test('transfer file refreshes stay quiet and mutations fetch fresh file state', async ({ page }) => {
  const torrent = initialState().Torrents.abc;
  delete torrent.Files;
  torrent.FileCount = 1;
  const files = [{ Path: 'movie.mp4', Size: 1000, Downloaded: 500, Percent: 50, Started: true, Ready: false }];
  let fileCalls = 0, release;
  const f = await fixture(page, {
    state: { Capabilities: { TransferFiles: true }, Torrents: { abc: torrent } },
    transferFilesRequest: async route => {
      const response = structuredClone(files);
      if (++fileCalls === 2) await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: response });
    },
  });
  await page.locator('.torrent-files summary').click();
  await expect(page.locator('.torrent-file')).toHaveCount(1);
  await page.evaluate(() => {
    window.loadingFlashes = 0;
    new MutationObserver(records => {
      for (const record of records) for (const node of record.addedNodes) {
        if (node.textContent?.includes('Loading files')) window.loadingFlashes++;
      }
    }).observe(document.querySelector('#library .torrent-files'), { childList: true, subtree: true });
  });
  await expect.poll(() => !!release).toBeTruthy();
  await expect(page.locator('.torrent-files [data-key="files-loading"]')).toHaveCount(0);
  await expect(page.locator('.torrent-file')).toHaveCount(1);
  files[0].Started = false;
  await page.locator('.torrent-file').getByRole('button', { name: 'Stop', exact: true }).click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/file')).toBe(true);
  release();
  await expect.poll(() => fileCalls, { timeout: 1000 }).toBeGreaterThanOrEqual(3);
  await expect(page.locator('.torrent-file').getByRole('button', { name: 'Start', exact: true })).toBeEnabled();
  expect(await page.evaluate(() => window.loadingFlashes)).toBe(0);
  expect(f.errors).toEqual([]);
});
test('failed file-list retries keep the error visible without flashing loading text', async ({ page }) => {
  const torrent = initialState().Torrents.abc;
  delete torrent.Files;
  torrent.FileCount = 1;
  let calls = 0, release;
  const f = await fixture(page, {
    state: { Capabilities: { TransferFiles: true }, Torrents: { abc: torrent } },
    transferFilesRequest: async route => {
      if (++calls === 1) return route.fulfill({ status: 503, body: 'Files temporarily unavailable' });
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ json: [{ Path: 'file.bin', Size: 1, Percent: 0, Ready: false }] });
    },
  });
  await page.locator('.torrent-files summary').click();
  await expect(page.locator('.torrent-files').getByRole('alert')).toHaveText('Files temporarily unavailable');
  await expect.poll(() => !!release).toBeTruthy();
  await expect(page.locator('.torrent-files [data-key="files-loading"]')).toHaveCount(0);
  await expect(page.locator('.torrent-files').getByRole('alert')).toBeVisible();
  release();
  await expect(page.locator('.torrent-file')).toHaveCount(1);
  await expect(page.locator('.torrent-files').getByRole('alert')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});
test('polling preserves focused review cancellation when a retry action appears', async ({ page }) => {
  let release;
  const f = await fixture(page, {
    ...reviewFixture(1),
    transferFilesRequest: async route => {
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ status: 503, body: 'Files temporarily unavailable' });
    },
  });
  const cancel = page.locator('#library > article .row-actions').getByRole('button', { name: 'Cancel download', exact: true });
  await cancel.focus();
  await expect.poll(() => !!release).toBeTruthy();
  release();
  await expect(page.getByRole('button', { name: 'Retry file list', exact: true })).toBeVisible();
  await expect(cancel).toBeFocused();
  expect(f.errors).toEqual([]);
});
test('background tabs suspend state polling and refresh immediately on return', async ({ page }) => {
  const f = await fixture(page);
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => window.testHidden });
    window.testHidden = true;
    document.dispatchEvent(new Event('visibilitychange'));
  });
  const polls = f.polls();
  f.state.Torrents.abc.Downloaded = 900;
  await page.waitForTimeout(2400);
  expect(f.polls()).toBe(polls);
  await page.evaluate(() => {
    window.testHidden = false;
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await expect(page.locator('#library .library-transfer-meta')).toContainText('900 B');
  expect(f.errors).toEqual([]);
});
test('asynchronous torrent errors remain accessible, safe, and update with state', async ({ page }) => {
  const f = await fixture(page);
  f.state.Torrents.abc.Error = 'Cannot persist metadata <img src=x onerror=alert(1)>';
  const error = page.locator('#library').getByRole('alert');
  await expect(error).toHaveText(f.state.Torrents.abc.Error, { timeout: 5000 });
  await expect(error.locator('img')).toHaveCount(0);
  f.state.Torrents.abc.Downloaded = 600;
  await expect(page.locator('#library .library-transfer-meta')).toContainText('600 B', { timeout: 5000 });
  await expect(error).toHaveCount(1);
  f.state.Torrents.abc.Error = '';
  await expect(error).toHaveCount(0, { timeout: 5000 });
  expect(f.errors).toEqual([]);
});
test('magnet, URL, multiple files, torrent controls, and per-file controls use API contract', async ({ page }) => {
  const f = await fixture(page);
  for (const source of ['magnet:?xt=urn:btih:abc', 'https://example.org/a.torrent']) {
    await page.getByLabel('Magnet link or HTTP(S) torrent URL').fill(source);
    await page.getByRole('button', { name: 'Add torrent', exact: true }).click();
    await expect(page.locator('#add-dialog')).toBeVisible();
    await expect(page.getByLabel('Magnet link or HTTP(S) torrent URL')).toHaveValue('');
  }
  await page.locator('#torrent-upload').setInputFiles([{ name: 'one.torrent', mimeType: 'application/x-bittorrent', buffer: Buffer.from('one') }, { name: 'two.torrent', mimeType: 'application/x-bittorrent', buffer: Buffer.from('two') }]);
  await expect(page.locator('#add-dialog')).toBeVisible();
  await page.getByRole('button', { name: 'Pause', exact: true }).click();
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await page.getByRole('button', { name: 'Stop', exact: true }).click();
  const remove = page.getByRole('button', { name: 'Cancel download', exact: true });
  await remove.click();
  await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(remove).toBeFocused();
  await remove.click();
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(remove).toBeFocused();
  await remove.click();
  await page.locator('#confirm-dialog').getByRole('button', { name: 'Keep incomplete files', exact: true }).click();
  await expect.poll(() => f.calls.some(call => call.body === 'delete:abc')).toBeTruthy();
  expect(f.calls.some(call => call.path === '/api/magnet' && call.body === 'magnet:?xt=urn:btih:abc')).toBeTruthy();
  expect(f.calls.some(call => call.path === '/api/url' && call.body === 'https://example.org/a.torrent')).toBeTruthy();
  expect(f.calls.filter(call => call.path === '/api/torrentfile')).toHaveLength(2);
  expect(f.calls.some(call => call.body === 'stop:abc:films/unfinished.mkv')).toBeTruthy();
  expect(f.calls.some(call => call.body === 'stop:abc')).toBeTruthy();
  expect(f.errors).toEqual([]);
});
test('nested library, encoded links, incomplete playback, search and deletion conflict', async ({ page }) => {
  const f = await fixture(page);
  await expect(page.locator('[data-key="films"] .library-icon-folder')).toBeVisible();
  await expect(page.locator('[data-key="song.mp3"] .library-icon-audio')).toBeVisible();
  await expect(page.locator('[data-key="notes.txt"] .library-icon-document')).toBeVisible();
  await page.locator('[data-key="films"] > .library-row .file-actions-toggle').click();
  await expect(page.locator('[data-key="films"]').getByRole('menuitem', { name: 'Save ZIP to device', exact: true })).toHaveAttribute('href', '/download/films?save=1');
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await expect(page.getByRole('button', { name: 'films', exact: true })).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('[data-key="films/movie #1.mp4"] .library-icon-video')).toBeVisible();
  await expect(page.locator('[data-key="films/movie #1.mp4"] a')).toHaveAttribute('href', '/download/films/movie%20%231.mp4?save=1');
  await expect(page.getByRole('button', { name: 'Play unfinished.mkv', exact: true })).toHaveCount(0);
  await page.route('**/download/films/movie*', route => route.fulfill({ status: 409, body: 'File in use' }));
  await page.locator('[data-key="films/movie #1.mp4"] > .library-row .file-actions-toggle').click();
  await page.locator('[data-key="films/movie #1.mp4"]').getByRole('menuitem', { name: 'Delete', exact: true }).click();
  await page.getByRole('button', { name: 'Delete permanently' }).click();
  await expect(page.locator('#confirm-error')).toContainText('Wait for pending torrent metadata');
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Search this folder' }).fill('nothing');
  await expect(page.locator('#library-empty')).toBeVisible();
  await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Resource search', exact: true }).fill('open movie');
  await page.locator('#search-form').getByRole('button', { name: 'Search', exact: true }).click();
  await page.getByRole('button', { name: 'Add torrent', exact: true }).last().click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/url' && call.body === 'https://archive.org/movie.torrent')).toBeTruthy();
  expect(f.errors).toEqual([]);
});
const mediaConfig = () => ({
  ...initialState().Config,
  MediaDirectories: [{ Name: 'Films', Path: '/media/films' }, { Name: 'Series', Path: '/media/series' }],
  DefaultMediaDirectory: '/media/films',
});

for (const language of ['en', 'zh-CN']) test(`archive-only downloads remain visible without restart controls and disappear after import in ${language}`, async ({ page }) => {
  const completed = { Loaded: true, Ready: true, Status: 'seeding', Started: true, Active: true, Percent: 100, Downloaded: 100, Size: 100, Files: [{ Path: 'movie.mp4', Size: 100, Percent: 100, Ready: true, Started: true }] };
  const f = await fixture(page, { language, state: { Downloads: { Name: 'downloads', Directory: true, Children: [] }, Torrents: {
    pending: { ...completed, InfoHash: 'pending', Name: 'Pending movie', ArchiveState: 'pending' },
    failed: { ...completed, InfoHash: 'failed', Name: 'Failed movie', Started: false, ArchiveState: 'error', ArchiveError: 'Media disk is full <img>' },
    done: { ...completed, InfoHash: 'done', Name: 'Archived movie', Active: false },
  } } });
  await page.locator('[data-library-scope="downloading"]').click();
  await expect(page.locator('#library > article')).toHaveCount(2);
  await expect(page.locator('#library')).not.toContainText('Archived movie');
  await expect(page.locator('[data-key="pending"] .status-pill')).toHaveText(language === 'en' ? 'Waiting for library' : '等待导入媒体库');
  await expect(page.locator('[data-key="failed"] .status-pill')).toHaveText(language === 'en' ? 'Library import failed' : '入库失败');
  await expect(page.locator('[data-key="failed"] [role="alert"]')).toHaveText('Media disk is full <img>');
  await expect(page.locator('#stat-active')).toHaveText('0');
  await expect(page.locator('#resume-all')).toBeDisabled();
  await expect(page.locator('#pause-all')).toBeDisabled();
  for (const hash of ['pending', 'failed']) {
    const row = page.locator(`#library article[data-key="${hash}"]`);
    await row.locator('summary').click();
    await expect(row.locator('[data-action="torrent-toggle"], [data-action="file-toggle"]')).toHaveCount(0);
    await expect(row.locator('[data-action="torrent-delete"]')).toBeEnabled();
  }
  const before = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(before);
  expect(f.calls.filter(call => call.method === 'POST')).toEqual([]);
  delete f.state.Torrents.pending.ArchiveState;
  delete f.state.Torrents.failed.ArchiveState;
  delete f.state.Torrents.failed.ArchiveError;
  await expect(page.locator('#library > article')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});

test('archive-only downloads do not enable bulk actions, while unfinished transfers retain the bulk endpoint', async ({ page }) => {
  const f = await fixture(page, { state: { Torrents: {
    pending: { InfoHash: 'pending', Loaded: true, Ready: true, Status: 'seeding', Started: true, ArchiveState: 'pending' },
    paused: { InfoHash: 'paused', Loaded: true, Ready: false, Status: 'paused', Started: false },
  } }, mutation: (route, url, state) => {
    expect(url.pathname).toBe('/api/torrents');
    expect(url.searchParams.get('unfinished')).toBe('1');
    const started = route.request().postData() === 'start';
    Object.assign(state.Torrents.paused, { Started: started, Status: started ? 'downloading' : 'paused' });
    return route.fulfill({ body: 'OK' });
  } });
  await expect(page.locator('#resume-all')).toBeEnabled();
  await expect(page.locator('#pause-all')).toBeDisabled();
  await page.locator('#resume-all').click();
  await expect(page.locator('#pause-all')).toBeEnabled();
  await expect(page.locator('#resume-all')).toBeDisabled();
  await page.locator('#pause-all').click();
  await expect(page.locator('#pause-all')).toBeDisabled();
  expect(f.calls.filter(call => call.method === 'POST').map(call => [call.path, call.body])).toEqual([
    ['/api/torrents', 'start'], ['/api/torrents', 'stop'],
  ]);
  await expect(page.locator('[data-key="pending"] .status-pill')).toHaveText('Waiting for library');
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) for (const width of [320, 390, 1440]) {
  test(`media location settings save multiple paths and remove locations without deleting files at ${width}px in ${language}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const f = await fixture(page, { language, state: { Config: mediaConfig() }, url: '/?view=settings',
      mutation: (route, url, state) => {
        state.Config = JSON.parse(route.request().postData());
        return route.fulfill({ body: 'OK' });
      },
    });
    const rows = page.locator('.media-directory-row'), status = page.locator('#settings-save-status');
    const save = page.locator('#settings-form [type="submit"]');
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(0).getByRole('radio')).toBeChecked();
    await expect(status).toHaveAttribute('data-dirty', 'false');
    await rows.nth(0).locator('input[id^="media-name"]').fill('Cinema');
    await rows.nth(1).getByRole('radio').check();
    await page.locator('#add-media-directory').click();
    await rows.nth(2).locator('input[id^="media-name"]').fill('Animation');
    await rows.nth(2).locator('input[id^="media-path"]').fill('/media/animation');
    await expect(status).toHaveAttribute('data-dirty', 'true');
    await save.click();
    await expect(status).toHaveText(language === 'en' ? 'Saved' : '已保存');
    expect(f.state.Config).toMatchObject({
      MediaDirectories: [{ Name: 'Cinema', Path: '/media/films' }, { Name: 'Series', Path: '/media/series' }, { Name: 'Animation', Path: '/media/animation' }],
      DefaultMediaDirectory: '/media/series',
    });
    await rows.nth(1).getByRole('button').click();
    await expect(rows.getByRole('radio', { checked: true })).toHaveCount(0);
    await save.click();
    expect(f.calls.filter(call => call.path === '/api/configure')).toHaveLength(1);
    await rows.nth(1).getByRole('radio').check();
    await save.click();
    await expect(status).toHaveAttribute('data-dirty', 'false');
    expect(f.state.Config.DefaultMediaDirectory).toBe('/media/animation');
    await rows.nth(1).getByRole('button').click();
    await rows.nth(0).getByRole('button').click();
    await expect(page.locator('#add-media-directory')).toBeFocused();
    await save.click();
    await expect(status).toHaveAttribute('data-dirty', 'false');
    expect(f.state.Config).toMatchObject({ MediaDirectories: [], DefaultMediaDirectory: '' });
    expect(f.calls.filter(call => call.method !== 'GET').map(call => call.path)).toEqual(['/api/configure', '/api/configure', '/api/configure']);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
}

test('media location settings leave absent legacy fields untouched until edited', async ({ page }) => {
  const f = await fixture(page, { url: '/?view=settings' });
  await expect(page.locator('.media-directory-row')).toHaveCount(0);
  await page.locator('#config-directory').fill('/new-downloads');
  await page.locator('#settings-form [type="submit"]').click();
  await expect(page.locator('#settings-save-status')).toHaveAttribute('data-dirty', 'false');
  const config = JSON.parse(f.calls.find(call => call.path === '/api/configure').body);
  expect(config).not.toHaveProperty('MediaDirectories');
  expect(config).not.toHaveProperty('DefaultMediaDirectory');
});

test('media location settings preserve a legacy null array when saving unrelated fields', async ({ page }) => {
  const f = await fixture(page, { url: '/?view=settings', state: { Config: { ...initialState().Config, MediaDirectories: null } } });
  await expect(page.locator('.media-directory-row')).toHaveCount(0);
  await page.locator('#config-active-limit').fill('2');
  await page.locator('#settings-form [type="submit"]').click();
  await expect(page.locator('#settings-save-status')).toHaveAttribute('data-dirty', 'false');
  const config = JSON.parse(f.calls.find(call => call.path === '/api/configure').body);
  expect(config.MediaDirectories).toBeNull();
  expect(config).not.toHaveProperty('DefaultMediaDirectory');
});

test('media location settings require an explicit default when adding the first destination', async ({ page }) => {
  const f = await fixture(page, { url: '/?view=settings' });
  await page.locator('#add-media-directory').click();
  await expect(page.locator('#media-name-0')).toBeFocused();
  await page.locator('#media-name-0').fill('Movies');
  await page.locator('#media-path-0').fill('/media/movies');
  const radio = page.locator('.media-directory-row').getByRole('radio');
  await expect(radio).not.toBeChecked();
  await page.locator('#settings-form [type="submit"]').click();
  expect(f.calls.filter(call => call.path === '/api/configure')).toHaveLength(0);
  await radio.check();
  await page.locator('#settings-form [type="submit"]').click();
  await expect(page.locator('#settings-save-status')).toHaveAttribute('data-dirty', 'false');
  const config = JSON.parse(f.calls.find(call => call.path === '/api/configure').body);
  expect(config).toMatchObject({ MediaDirectories: [{ Name: 'Movies', Path: '/media/movies' }], DefaultMediaDirectory: '/media/movies' });
});

test('media location settings show normalized saved paths and preserve concurrent unedited locations', async ({ page }) => {
  const f = await fixture(page, { state: { Config: mediaConfig() }, url: '/?view=settings',
    mutation: (route, url, state) => {
      state.Config = JSON.parse(route.request().postData());
      state.Config.MediaDirectories[0].Path = '/media/normalized';
      state.Config.DefaultMediaDirectory = '/media/normalized';
      return route.fulfill({ body: 'OK' });
    },
  });
  f.state.Config.MediaDirectories[1].Name = 'Updated externally';
  f.state.Config.UploadRateLimit = 4096;
  await expect(page.locator('#rate-cap')).toHaveAttribute('data-tooltip', /Upload: 4 KiB\/s/);
  await page.locator('#config-active-limit').fill('3');
  await page.locator('#settings-form [type="submit"]').click();
  await expect(page.locator('#settings-save-status')).toHaveAttribute('data-dirty', 'false');
  const config = JSON.parse(f.calls.find(call => call.path === '/api/configure').body);
  expect(config.MediaDirectories[1].Name).toBe('Updated externally');
  await expect(page.locator('#media-name-1')).toHaveValue('Updated externally');
  await expect(page.locator('#media-path-0')).toHaveValue('/media/normalized');
  await expect(page.locator('.media-directory-row').nth(0).getByRole('radio')).toBeChecked();
});

for (const reopen of [false, true]) test(`media location settings retain newer drafts after an in-flight save${reopen ? ' across reopening' : ''}`, async ({ page }) => {
  let release;
  const f = await fixture(page, { state: { Config: mediaConfig() }, url: '/?view=settings',
    mutation: async (route, url, state) => {
      await new Promise(resolve => { release = resolve; });
      state.Config = JSON.parse(route.request().postData());
      return route.fulfill({ body: 'OK' });
    },
  });
  const name = page.locator('#media-name-0'), save = page.locator('#settings-form [type="submit"]');
  await name.fill('Submitted');
  await save.click();
  await expect.poll(() => !!release).toBe(true);
  if (reopen) {
    await page.getByRole('button', { name: 'Discard changes', exact: true }).click();
    await page.locator('#settings-button').click();
  }
  await name.fill('Newer draft');
  await page.locator('#media-path-0').fill('/media/newer');
  release();
  await expect(save).toBeEnabled();
  await expect(name).toHaveValue('Newer draft');
  await expect(page.locator('#media-path-0')).toHaveValue('/media/newer');
  await expect(page.locator('#settings-save-status')).toHaveAttribute('data-dirty', 'true');
  expect(f.state.Config.MediaDirectories[0].Name).toBe('Submitted');
  expect(f.errors).toEqual([]);
});

test('media location settings retain failed drafts, polling does not overwrite them, and discard restores saved locations', async ({ page }) => {
  const f = await fixture(page, { state: { Config: mediaConfig() }, url: '/?view=settings',
    mutation: route => route.fulfill({ status: 400, body: 'Media directories must not overlap' }),
  });
  await page.locator('#media-name-0').fill('Unsaved');
  await page.locator('#media-path-0').fill('/media/series/nested');
  await page.locator('#settings-form [type="submit"]').click();
  await expect(page.locator('#settings-dialog .dialog-error')).toContainText('must not overlap');
  await expect(page.locator('#media-name-0')).toHaveValue('Unsaved');
  await expect(page.locator('#media-path-0')).toHaveValue('/media/series/nested');
  const polls = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(polls);
  await expect(page.locator('#media-name-0')).toHaveValue('Unsaved');
  await expect(page.locator('#settings-save-status')).toHaveAttribute('data-dirty', 'true');
  await page.getByRole('button', { name: 'Discard changes', exact: true }).click();
  await page.locator('#settings-button').click();
  await expect(page.locator('#media-name-0')).toHaveValue('Films');
  await expect(page.locator('#settings-dialog .dialog-error')).toHaveCount(0);
  expect(f.calls.filter(call => call.method === 'DELETE')).toEqual([]);
});

test('settings are a draft, survive polling, and cancel does not mutate live configuration', async ({ page }) => {
  const f = await fixture(page);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await page.getByLabel('Server download folder', { exact: true }).fill('/changed');
  await page.waitForTimeout(2200);
  await expect(page.getByLabel('Server download folder', { exact: true })).toHaveValue('/changed');
  await page.getByRole('button', { name: 'Discard changes', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Settings', exact: true })).toBeFocused();
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await expect(page.getByLabel('Server download folder', { exact: true })).toHaveValue('./downloads');
  await page.getByLabel('Server download folder', { exact: true }).fill('/saved');
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.locator('#settings-dialog')).toBeVisible();
  await expect(page.locator('#notice')).toContainText('saved');
  expect(JSON.parse(f.calls.find(call => call.path === '/api/configure').body).DownloadDirectory).toBe('/saved');
  expect(f.state.Config.DownloadDirectory).toBe('./downloads');
});
for (const language of ['en', 'zh-CN']) test(`quick add explains invalid input without sending a request in ${language}`, async ({ page }) => {
  const f = await fixture(page, { language, url: '/?view=library' });
  for (const source of ['not a torrent link', '   ', 'ftp://example.test/movie.torrent', 'https://user:password@example.test/movie.torrent']) {
    await page.locator('#torrent-source').fill(source);
    await page.locator('#add-submit').click();
    await expect(page.locator('#add-dialog .dialog-error')).toContainText(language === 'en' ?
      'Use a magnet link, eD2K link, or HTTP(S) URL without embedded credentials.' : '请输入磁力链接、电驴 eD2K 链接或不含用户名、密码的 HTTP(S) 下载地址。');
    await expect(page.locator('#torrent-source')).toHaveValue(source);
    await expect(page.locator('#add-submit')).toBeEnabled();
  }
  expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});

test('quick add preserves a newer source typed while adding', async ({ page }) => {
  let release;
  const f = await fixture(page, {
    mutation: async route => {
      await new Promise(resolve => { release = resolve; });
      return route.fulfill({ body: 'OK' });
    },
  });
  const source = page.locator('#torrent-source');
  const first = 'magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567';
  const next = 'https://example.test/next.torrent';
  await source.fill(first);
  await page.locator('#add-form button[type="submit"]').click();
  await expect.poll(() => !!release).toBeTruthy();
  await source.fill(next);
  release();
  await expect(page.locator('#notice')).toContainText('Torrent added');
  await expect(page.locator('#add-form button[type="submit"]')).toBeEnabled();
  await expect(source).toHaveValue(next);
  expect(f.calls.filter(call => call.path === '/api/magnet').map(call => call.body)).toEqual([first]);
  expect(f.errors).toEqual([]);
});
test('upload recovery clears stale errors and keeps the submitted review mode', async ({ page }) => {
  let release;
  const f = await fixture(page);
  const valid = { name: 'release.torrent', mimeType: 'application/x-bittorrent', buffer: Buffer.from('fixture') };
  await page.locator('#torrent-upload').setInputFiles([
    { name: 'wrong.txt', mimeType: 'text/plain', buffer: Buffer.from('not a torrent') }, valid,
  ]);
  await expect(page.locator('#add-dialog .dialog-error')).toContainText('wrong.txt');
  await page.route('**/api/torrentfile*', async route => {
    expect(new URL(route.request().url()).searchParams.get('review')).toBe('1');
    await new Promise(resolve => { release = resolve; });
    return route.fulfill({ body: 'OK' });
  });
  await page.locator('#add-review').check();
  await page.locator('#torrent-upload').setInputFiles(valid);
  await expect.poll(() => !!release).toBeTruthy();
  await page.locator('#add-review').uncheck();
  release();
  await expect(page.locator('#notice')).toContainText('Choose files when ready');
  await expect(page.locator('#add-dialog .dialog-error')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});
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
function browseReleases(count = 120) {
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
  expect(wall.y).toBeLessThanOrEqual(width > 680 ? 190 : 220);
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
  await expect(page.locator('.library-file-target')).toHaveAttribute('data-ready', 'true');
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

async function previewFixture(page, language = 'en', imageResponse) {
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

async function stagedMediaFixture(page, { language = 'en', audio = false, group = 1, mutation } = {}) {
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
  await page.getByRole('button', { name: 'Reset filters', exact: true }).click();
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
  if (width >= 800) {
    await expect(page.locator('.library-columns')).toBeVisible();
    expect((await folder.boundingBox()).height).toBeLessThanOrEqual(48);
    for (const [index, selector] of ['.library-name', '.library-modified', '.library-kind', '.library-size'].entries()) {
      const heading = await page.locator('.library-columns > span').nth(index).boundingBox();
      const cell = await folder.locator(selector).boundingBox();
      expect(Math.abs(heading.x - cell.x)).toBeLessThanOrEqual(1);
      expect(Math.abs(heading.width - cell.width)).toBeLessThanOrEqual(1);
    }
  } else {
    await expect(page.locator('.library-columns')).toBeHidden();
    await expect(file.locator('.library-compact-meta')).toBeVisible();
    expect((await folder.boundingBox()).height).toBeGreaterThanOrEqual(44);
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
  await expect(page.locator('.library-columns')).toBeHidden();
  const target = page.getByRole('button', { name: 'Play song.mp3', exact: true });
  await expect(target.locator('.library-compact-meta')).toBeVisible();
  await expect(target.locator('.library-size')).toBeHidden();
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
async function longLibrary(page) {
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

async function emptyFolderFixture(page, language = 'en', count = 1) {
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
test('conversion waits for readiness, supports track selection and releases jobs', async ({ page }) => {
  const f = await fixture(page, { media: true });
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await page.locator('[data-key="films/movie #1.mp4"]').getByRole('button', { name: 'Play' }).click();
  await expect(page.getByLabel('Audio track', { exact: true })).toBeEnabled();
  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  await expect(page.locator('#player-status')).toContainText('Preparing compatible playback');
  await expect.poll(() => page.evaluate(() => document.getElementById('video').vjs10.currentSource().src)).toContain('/media/job1/index.m3u8');
  expect(f.calls.some(call => call.path === '/api/media/prepare' && JSON.parse(call.body).audio === 2)).toBeTruthy();
  const preparations = f.calls.filter(call => call.path === '/api/media/prepare').length;
  await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
  await expect.poll(() => page.evaluate(() => Array.from(document.getElementById('video').vjs10.textTracks()).some(track => track.mode === 'showing' && track.cues?.length > 0))).toBe(true);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(preparations);
  expect(f.calls.filter(call => call.path === '/api/media/prepare').every(call => JSON.parse(call.body).subtitle === undefined)).toBe(true);
  await page.getByLabel('Close player').click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/jobs/job1' && call.method === 'DELETE').length).toBeGreaterThanOrEqual(1);
  expect(f.errors).toEqual([]);
});
test('a late prepare response after player close releases its orphaned job', async ({ page }) => {
  const f = await fixture(page, { media: true });
  let finish;
  await page.route('**/api/media/prepare', async route => {
    await new Promise(resolve => { finish = resolve; });
    await route.fulfill({ json: { id: 'late', status: 'starting', url: '/media/late/index.m3u8' } });
  });
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => !!finish).toBeTruthy();
  await page.getByLabel('Close player').click();
  finish();
  await expect.poll(() => f.calls.some(call => call.path === '/api/media/jobs/late' && call.method === 'DELETE')).toBeTruthy();
  await expect(mediaTech(page)).not.toHaveAttribute('src');
});
test('closing during media inspection focuses the active visible navigation', async ({ page }) => {
  await fixture(page, { media: true });
  let finish;
  await page.route('**/api/media/info*', async route => {
    await new Promise(resolve => { finish = resolve; });
    await route.fulfill({ json: { duration: 30, streams: [] } }).catch(() => {});
  });
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => !!finish).toBeTruthy();
  await page.getByLabel('Close player').click();
  await expect(page.getByRole('button', { name: 'Downloads', exact: true })).toBeFocused();
  finish();
});
test('mobile layout stays within viewport and navigation remains usable', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const f = await fixture(page);
  f.state.Stats.Title = 'A very long personalized cloud instance title <safe text>';
  f.state.Config.DownloadRateLimit = 1024;
  f.state.Health = { Status: 'degraded', Warnings: ['Low disk space: delete unused files to continue downloading.'] };
  await expect(page.locator('#instance-title')).toHaveText(f.state.Stats.Title, { timeout: 5000 });
  await expect(page.locator('#instance-status')).toBeHidden();
  await page.locator('#instance-status-toggle').click();
  await expect(page.locator('#connection')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByLabel('Magnet link or HTTP(S) torrent URL')).toBeVisible();
  expect(await page.evaluate(() => document.querySelector('#add-dialog').getBoundingClientRect().width <= innerWidth)).toBeTruthy();
  await page.locator('#torrent-upload').focus();
  await expect(page.locator('.upload-button')).toHaveCSS('outline-style', 'solid');
  await page.getByRole('button', { name: 'Actions for films', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Open folder', exact: true }).click();
  await expect(page.locator('#add-dialog')).toBeHidden();
  expect(await page.evaluate(() => [...document.querySelectorAll('body *')].filter(node => node.getBoundingClientRect().right > innerWidth).map(node => `${node.tagName}.${node.className}: ${node.getBoundingClientRect().right}`))).toEqual([]);
  await page.screenshot({ path: test.info().outputPath('mobile.png'), fullPage: true });
});
test('long names wrap in deletion dialog and player without horizontal overflow', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const longName = `${'very-long-name-'.repeat(14)}.mp4`;
  const state = initialState();
  state.Downloads.Children = [{ Name: longName, Size: 2000 }];
  await fixture(page, { state });
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  const row = page.locator(`[data-key="${longName}"]`);
  await row.locator('.file-actions-toggle').click();
  await row.getByRole('menuitem', { name: 'Delete', exact: true }).click();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await page.locator('[data-action="play"]').click();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await expect(page.locator('#player-title')).toHaveAttribute('data-tooltip', longName);
  const [playerBox, videoBox, headingBox, titleBox, closeBox] = await Promise.all([
    page.locator('#player-dialog').boundingBox(),
    page.locator('#video').boundingBox(),
    page.locator('.player-heading').boundingBox(),
    page.locator('#player-title').boundingBox(),
    page.getByLabel('Close player').boundingBox(),
  ]);
  expect(titleBox.height).toBeLessThan(55);
  expect(headingBox.y).toBeGreaterThanOrEqual(videoBox.y);
  expect(headingBox.y + headingBox.height).toBeLessThan(videoBox.y + videoBox.height);
  expect(closeBox.y + closeBox.height).toBeLessThanOrEqual(headingBox.y + headingBox.height);
  await expect(page.locator('#library-view')).toBeHidden();
  await expect(page.locator('#video')).toHaveClass(/vjs-layout-(small|x-small|tiny)/);
  await expect(page.locator('#video .vjs-current-time')).toHaveCSS('display', 'block');
  await expect(page.locator('#video .vjs-duration')).toHaveCSS('display', 'block');
  await expect(page.locator('#video .vjs-remaining-time')).toBeHidden();
});
test('offline polling is single flight and retry reconnects without losing entered text', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 720 });
  await fixture(page);
  let calls = 0, inFlight = 0, maxInFlight = 0;
  await page.route('**/api/state*', async route => {
    calls++; inFlight++; maxInFlight = Math.max(maxInFlight, inFlight);
    await new Promise(resolve => setTimeout(resolve, 300));
    inFlight--;
    await route.fulfill(calls === 1 ? { status: 503, body: 'Maintenance' } : { json: initialState() });
  });
  await page.getByRole('searchbox', { name: 'Search this folder' }).fill('Open');
  await expect(page.locator('#connection')).toHaveText('Offline', { timeout: 5000 });
  await page.locator('#instance-status-toggle').click();
  await expect(page.locator('#connection')).toBeVisible();
  await expect(page.locator('#connection')).not.toHaveCSS('font-size', '0px');
  await expect(page.getByRole('button', { name: 'Retry', exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.locator('#connection')).toHaveText('Connected');
  await expect(page.getByRole('searchbox', { name: 'Search this folder' })).toHaveValue('Open');
  expect(maxInFlight).toBe(1);
});
test('unfinished downloads expose Stream now sequential piece streaming without claiming verified Play', async ({ page }) => {
  await fixture(page, { media: true });
  await page.getByRole('button', { name: 'films', exact: true }).click();
  const row = page.locator('[data-key="films/unfinished.mkv"]');
  await expect(row.getByRole('button', { name: 'Play', exact: true })).toHaveCount(0);
  const streamButton = row.getByRole('button', { name: 'Stream now', exact: true });
  await expect(streamButton).toBeVisible();
  await streamButton.click();
  await expect(page.locator('#player-dialog')).toBeVisible();
  await expect(page.locator('#player-badges')).toContainText('Live piece stream');
});
test('progress alone never enables playback before verification completes', async ({ page }) => {
  const f = await fixture(page);
  f.state.Torrents.abc.Files[0].Percent = 100;
  f.state.Torrents.abc.Files[0].Downloaded = 999;
  await page.getByRole('button', { name: 'films', exact: true }).click();
  const row = page.locator('[data-key="films/unfinished.mkv"]');
  await expect(row).toContainText('100%', { timeout: 5000 });
  await expect(row.getByRole('button', { name: 'Details for unfinished.mkv', exact: true })).toBeVisible();
  await expect(row.getByRole('button', { name: 'Play' })).toHaveCount(0);
  f.state.Torrents.abc.Files[0].Downloaded = 1000;
  f.state.Torrents.abc.Files[0].Ready = true;
  await expect(row.getByRole('button', { name: 'Play' })).toBeVisible({ timeout: 5000 });
});
test('form API errors remain visible beside the inline form', async ({ page }) => {
  await fixture(page);
  await page.route('**/api/magnet', route => route.fulfill({ status: 400, body: 'Invalid magnet hash' }));
  await page.getByLabel('Magnet link or HTTP(S) torrent URL').fill('magnet:?bad');
  await page.getByRole('button', { name: 'Add torrent', exact: true }).click();
  await expect(page.locator('#add-dialog').getByRole('alert')).toHaveText('Invalid magnet hash');
  await expect(page.getByRole('button', { name: 'Add torrent', exact: true })).toBeEnabled();
});
test('HLS fatal errors are explicit and never trigger a fallback loop', async ({ page }) => {
  const f = await fixture(page, { media: true });
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/prepare').length).toBe(1);
  await expect.poll(() => page.evaluate(() => document.getElementById('video').vjs10.currentSource().src)).toContain('/media/job1/index.m3u8');
  await expect(page.locator('#player-status')).toContainText('Compatible playback could not continue');
  await page.evaluate(() => document.getElementById('video').vjs10.error({ code: 3, message: 'manifestParsingError' }));
  await expect(page.locator('#player-status')).toContainText('manifestParsingError', { timeout: 5000 });
  await page.waitForTimeout(2200);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(1);
  await page.locator('#video').focus();
  await page.keyboard.press('m');
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(true);
  expect(f.errors).toEqual([]);
});
test('native audio actually plays, restores position, and keyboard controls work', async ({ page }) => {
  const f = await fixture(page);
  const wav = wavFixture();
  await page.route('**/download/song.mp3', route => fulfillRange(route, wav, 'audio/wav'));
  await page.evaluate(() => localStorage.setItem('cloud-torrent:resume:song.mp3', '2'));
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.duration)).toBe(8);
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThan(2.1);
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(false);
  await page.locator('#video').focus();
  await page.keyboard.press('k');
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  const paused = await mediaTech(page).evaluate(video => video.currentTime);
  await page.keyboard.press('k');
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThan(paused + .1);
  await page.keyboard.press('k');
  await page.keyboard.press('m');
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(true);
  await page.getByLabel('Close player').click();
  await expect.poll(async () => Number(await page.evaluate(() => localStorage.getItem('cloud-torrent:resume:song.mp3')))).toBeGreaterThan(2);
  expect(f.calls.filter(call => call.path.startsWith('/api/media/'))).toHaveLength(0);
  expect(f.errors).toEqual([]);
});
async function keyboardPlayer(page, options = {}) {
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
for (const width of [1440, 390]) for (const language of ['en', 'zh-CN']) test(`player keyboard help is local, accessible and available fullscreen at ${width}px in ${language}`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const f = await keyboardPlayer(page, { language });
  const help = page.locator('#player-shortcuts');
  await page.keyboard.press('?');
  await expect(help).toBeVisible();
  await expect(page.locator('#player-shortcuts-close')).toBeFocused();
  await expect(help).toContainText(language === 'en' ? 'Seek 10 seconds' : '后退 / 前进 10 秒');
  await page.keyboard.press('k');
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  await page.keyboard.press('Escape');
  await expect(help).toBeHidden();
  await expect(page.locator('#video')).toBeFocused();
  await expect(page.locator('#player-dialog')).toBeVisible();
  await page.keyboard.press('f');
  await expect.poll(() => page.evaluate(() => !!document.fullscreenElement)).toBe(true);
  await page.keyboard.press('?');
  await expect(help).toBeVisible();
  expect(await help.evaluate(node => document.fullscreenElement.contains(node))).toBe(true);
  await page.locator('#player-shortcuts-close').click();
  await page.keyboard.press('f');
  await expect.poll(() => page.evaluate(() => !!document.fullscreenElement)).toBe(false);
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-shortcuts-toggle').click();
  await expect(help).toBeVisible();
  await page.locator('#player-shortcuts-close').click();
  await page.locator('.main-nav [data-view="library"]').focus();
  await page.keyboard.press('k');
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  expect(f.errors).toEqual([]);
});

test('audio keyboard help remains readable and Escape closes menus before playback', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const f = await keyboardPlayer(page, { path: 'keyboard.mp3' });
  await page.keyboard.press('?');
  await expect(page.locator('#player-shortcuts')).toBeVisible();
  expect((await page.locator('#player-shortcuts').boundingBox()).height).toBeGreaterThan(250);
  await page.locator('#player-shortcuts-close').click();
  const speed = page.locator('#video .vjs-playback-rate.vjs-control');
  await speed.locator('button').click();
  await expect(speed.locator('.vjs-menu')).toHaveClass(/vjs-lock-showing/);
  await page.keyboard.press('Escape');
  await expect(speed.locator('.vjs-menu')).not.toHaveClass(/vjs-lock-showing/);
  await expect(page.locator('#player-dialog')).toBeVisible();
  await page.locator('#video').focus();
  await page.keyboard.press('Escape');
  await expect(page.locator('#player-dialog')).toBeHidden();
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) test(`player text and every speed option use shared control roles in ${language}`, async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const f = await keyboardPlayer(page, { language, media: true });
  await expect(page.locator('#video .vjs-playback-rate-value')).toHaveCSS('font-weight', '600');
  await expect(page.locator('#video .vjs-current-time')).toHaveCSS('font-weight', '400');
  const options = page.locator('#video .vjs-playback-rate .vjs-menu-item');
  expect(await options.count()).toBeGreaterThan(2);
  for (const option of await options.all()) {
    await expect(option).toHaveCSS('font-size', '14px');
    await expect(option).toHaveCSS('font-weight', '600');
    await expect(option).toHaveCSS('line-height', '19.6px');
  }
  await page.locator('#player-subtitle-option .custom-select-button').click();
  await expect(page.locator('#custom-player-subtitle-list [role="option"]').first()).toHaveCSS('font-weight', '600');
  await expect(page.locator('#custom-player-subtitle-list [role="option"]').first()).toHaveCSS('font-size', '14px');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(f.errors).toEqual([]);
});
test('player timeline handles short growing HLS windows and disables empty seek ranges', async ({ page }) => {
  const f = await keyboardPlayer(page);
  await page.evaluate(() => {
    const player = document.getElementById('video').vjs10;
    player.duration = () => Infinity;
    player.seekable = () => ({ length: 1, start: () => 0, end: () => 0 });
    player.trigger('durationchange');
    player.trigger('progress');
  });
  const progress = page.locator('#video .vjs-progress-control');
  await expect(progress).toHaveAttribute('aria-disabled', 'true');
  await progress.click();
  expect(await mediaTech(page).evaluate(video => video.currentTime)).toBe(20);
  await page.evaluate(() => {
    const player = document.getElementById('video').vjs10;
    player.seekable = () => ({ length: 1, start: () => 0, end: () => 12 });
    player.trigger('durationchange');
    player.trigger('progress');
  });
  await expect(progress).toHaveAttribute('aria-disabled', 'false');
  const timeline = page.locator('#video .vjs-progress-holder');
  await timeline.hover();
  const box = await timeline.boundingBox();
  await page.mouse.click(box.x + box.width * .7, box.y + box.height / 2);
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(8.4, 0);
  expect(f.errors).toEqual([]);
});
for (const manual of [false, true]) test(`growing streams restore saved positions without overriding manual seeks (${manual})`, async ({ page }) => {
  const f = await fixture(page, { state: { Torrents: {}, Downloads: { Children: [{ Name: 'resume.mp4', Size: 960044 }] } } });
  const wav = wavFixture(60);
  await page.route('**/download/resume.mp4', route => fulfillRange(route, wav, 'audio/wav'));
  await page.evaluate(() => {
    localStorage.setItem('cloud-torrent:resume:resume.mp4', '30');
    const player = document.getElementById('video').vjs10;
    window.readyUntil = 10;
    player.duration = () => Infinity;
    player.seekable = () => ({ length: 1, start: () => 0, end: () => window.readyUntil });
  });
  await page.locator('.main-nav [data-view="library"]').click();
  await page.locator('[data-key="resume.mp4"] .library-file-target').click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.readyState)).toBeGreaterThanOrEqual(2);
  await page.evaluate(() => { document.getElementById('video').vjs10.pause(); document.getElementById('video').vjs10.trigger('durationchange'); });
  await expect(page.locator('#player-status')).toContainText('Resuming at');
  if (manual) {
    const timeline = page.locator('#video .vjs-progress-holder');
    await timeline.hover();
    const box = await timeline.boundingBox();
    await page.mouse.click(box.x + box.width * .7, box.y + box.height / 2);
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(7, 0);
  }
  await page.evaluate(() => { window.readyUntil = 60; document.getElementById('video').vjs10.trigger('progress'); });
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(manual ? 7 : 30, 0);
  await expect(page.locator('#player-status')).toBeEmpty();
  expect(f.errors).toEqual([]);
});
test('growing on-demand streams start at the beginning and never extrapolate past converted media', async ({ page }) => {
  const f = await keyboardPlayer(page);
  await page.evaluate(() => {
    const player = document.getElementById('video').vjs10;
    player.currentTime(0);
    player.duration = () => Infinity;
    player.seekable = () => ({ length: 1, start: () => 0, end: () => 12 });
    player.trigger('durationchange');
    player.trigger('progress');
  });
  await page.locator('#video .vjs-play-control').click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThan(.2);
  expect(await mediaTech(page).evaluate(video => video.currentTime)).toBeLessThan(3);
  expect(await page.evaluate(() => document.getElementById('video').vjs10.seekable().end(0))).toBe(12);
  expect(f.errors).toEqual([]);
});
test.describe('touch player timeline', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });
  test('tap and drag seek without scrolling or changing paused state', async ({ page, context }) => {
    const f = await keyboardPlayer(page);
    const box = await page.locator('#video .vjs-progress-holder').boundingBox();
    const y = box.y + box.height / 2, before = await page.evaluate(() => scrollY);
    await page.touchscreen.tap(box.x + box.width * .7, y);
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(42, 0);
    const cdp = await context.newCDPSession(page);
    await cdp.send('Input.synthesizeScrollGesture', {
      x: Math.round(box.x + box.width * .7),
      y: Math.round(y),
      xDistance: -Math.round(box.width * .45),
      yDistance: 0,
      preventFling: true,
      gestureSourceType: 'touch',
    });
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeLessThan(20);
    expect(await mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThan(5);
    expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
    expect(await page.evaluate(() => scrollY)).toBe(before);
    await page.locator('#video .vjs-play-control').tap();
    await page.touchscreen.tap(box.x + box.width * .4, y);
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThanOrEqual(23.5);
    expect(await mediaTech(page).evaluate(video => video.paused)).toBe(false);
    expect(f.errors).toEqual([]);
  });
});
for (const width of [1440, 390]) test(`player timeline seeks with clicks and drags at ${width}px`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  const f = await keyboardPlayer(page);
  const timeline = page.locator('#video .vjs-progress-holder');
  await timeline.hover();
  const box = await timeline.boundingBox();
  await page.mouse.click(box.x + box.width * .7, box.y + box.height / 2);
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(42, 0);
  await expect.poll(() => page.locator('#video .vjs-play-progress').evaluate(bar =>
    bar.getBoundingClientRect().width / bar.parentElement.getBoundingClientRect().width)).toBeCloseTo(.7, 1);
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  await page.mouse.move(box.x + box.width * .7, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width * .3, box.y + box.height / 2, { steps: 10 });
  await page.mouse.up();
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(18, 0);
  await expect.poll(() => page.locator('#video .vjs-play-progress').evaluate(bar =>
    bar.getBoundingClientRect().width / bar.parentElement.getBoundingClientRect().width)).toBeCloseTo(.3, 1);
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  expect(f.errors).toEqual([]);
});
for (const { width, height, audio = false } of [
  { width: 1440, height: 900 }, { width: 390, height: 900 }, { width: 320, height: 900 },
  { width: 667, height: 320 }, { width: 1440, height: 900, audio: true }, { width: 320, height: 700, audio: true },
]) test(`player speed menu stays readable and selectable at ${width}x${height}${audio ? ' audio' : ''}`, async ({ page }) => {
  await page.setViewportSize({ width, height });
  const f = await keyboardPlayer(page, { path: audio ? 'keyboard.mp3' : 'keyboard.mp4' });
  await expect(page.locator('#video .vjs-progress-control')).toBeVisible();
  if (!audio) await expect.poll(async () => {
    const box = await page.locator('#video .vjs-fullscreen-control').boundingBox();
    return box && box.x + box.width <= width - 8;
  }).toBe(true);
  const rate = page.locator('#video .vjs-playback-rate > button');
  const menu = page.locator('#video .vjs-playback-rate .vjs-menu-content');
  await rate.hover();
  await expect(menu).toBeHidden();
  await rate.click();
  await expect(menu).toBeVisible();
  await page.mouse.move(1, 1);
  await page.waitForTimeout(400);
  await expect(menu).toBeVisible();
  const items = menu.locator('.vjs-menu-item');
  await expect(items).toHaveCount(6);
  const bounds = await menu.boundingBox();
  expect(bounds.x).toBeGreaterThanOrEqual(0);
  expect(bounds.y).toBeGreaterThanOrEqual(0);
  expect(bounds.x + bounds.width).toBeLessThanOrEqual(width);
  expect(bounds.y + bounds.height).toBeLessThanOrEqual(height);
  for (const item of await items.all()) {
    await item.scrollIntoViewIfNeeded();
    const box = await item.boundingBox();
    expect(box.width).toBeGreaterThanOrEqual(60);
    expect(box.width).toBeLessThan(130);
    expect(box.height).toBeGreaterThanOrEqual(36);
    expect(await item.evaluate(node => {
      const box = node.getBoundingClientRect();
      return node.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
    })).toBe(true);
  }
  await page.screenshot({ path: test.info().outputPath(`player-speed-${width}.png`) });
  await menu.getByRole('menuitemradio', { name: '1.5x', exact: true }).click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.playbackRate)).toBe(1.5);
  await expect(menu).toBeHidden();
  await rate.click();
  await expect(menu.getByRole('menuitemradio', { name: /1\.5x/, checked: true })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(menu).toBeHidden();
  await expect(page.locator('#player-dialog')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(f.errors).toEqual([]);
});
test('popup sizing follows changing text rather than trigger width and flips at viewport edges', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 700 });
  const f = await fixture(page, { url: '/?view=library' });
  const trigger = page.locator('.library-sort-field [role="combobox"]');
  await trigger.evaluate(button => {
    button.style.width = '280px';
    button.style.position = 'fixed';
    button.style.left = '8px';
    button.style.top = '8px';
    button.style.zIndex = '300';
  });
  await trigger.click();
  const menu = page.locator('#custom-library-sort-list');
  await expect(menu).toBeVisible();
  const initial = await menu.boundingBox(), button = await trigger.boundingBox();
  expect(initial.width).toBeLessThan(180);
  expect(initial.width).toBeLessThan(button.width - 60);
  expect(initial.y).toBeGreaterThanOrEqual(button.y + button.height);
  await page.locator('#library-sort').evaluate(select => {
    select.options[0].textContent = 'A longer sorting option with descriptive words';
  });
  await expect.poll(async () => (await menu.boundingBox()).width).toBeGreaterThan(initial.width + 60);
  expect(await menu.evaluate(node => node.scrollWidth <= node.clientWidth)).toBe(true);
  await page.locator('#library-sort').evaluate(select => {
    select.replaceChildren(...['一', '二'].map(text => new Option(text, text)));
  });
  await expect.poll(async () => (await menu.boundingBox()).width).toBeLessThan(80);
  await trigger.evaluate(button => { button.style.top = '630px'; button.style.left = '100px'; });
  await page.evaluate(() => window.dispatchEvent(new Event('resize')));
  await expect.poll(async () => {
    const box = await menu.boundingBox(), button = await trigger.boundingBox();
    return box.y + box.height <= button.y && box.x >= 8 && box.x + box.width <= 382;
  }).toBe(true);
  await page.locator('#library-sort').evaluate(select => {
    select.options[0].textContent = '超长分类名称'.repeat(70);
  });
  await expect.poll(() => menu.evaluate(node => node.offsetWidth)).toBeGreaterThan(300);
  expect(await menu.evaluate(node => node.scrollWidth <= node.clientWidth + 1)).toBe(true);
  const long = await menu.boundingBox();
  expect(long.width).toBeLessThanOrEqual(374);
  expect(long.y).toBeGreaterThanOrEqual(8);
  await page.keyboard.press('Escape');
  expect(f.errors).toEqual([]);
});

test('player popup widths grow and shrink with labels without losing menu selection', async ({ page }) => {
  const f = await keyboardPlayer(page);
  const rate = page.locator('#video .vjs-playback-rate > button');
  const menu = page.locator('#video .vjs-playback-rate .vjs-menu-content');
  await rate.click();
  const initial = await menu.boundingBox();
  await menu.locator('.vjs-menu-item').first().evaluate(item => {
    item.querySelector('.vjs-menu-item-text').textContent = 'A longer playback rate label';
  });
  await expect.poll(async () => (await menu.boundingBox()).width).toBeGreaterThan(initial.width + 70);
  await menu.locator('.vjs-menu-item').first().evaluate(item => {
    item.querySelector('.vjs-menu-item-text').textContent = '2x';
  });
  await expect.poll(async () => Math.abs((await menu.boundingBox()).width - initial.width)).toBeLessThan(2);
  await menu.getByRole('menuitemradio', { name: '1.5x', exact: true }).click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.playbackRate)).toBe(1.5);
  expect(f.errors).toEqual([]);
});

test('Chinese popup labels stay compact and preserve keyboard navigation', async ({ page }) => {
  const f = await fixture(page, { language: 'zh-CN', url: '/?view=library' });
  const sort = page.locator('.library-sort-field [role="combobox"]');
  await sort.click();
  const list = page.locator('#custom-library-sort-list');
  await expect(list).toBeVisible();
  expect((await list.boundingBox()).width).toBeLessThan(120);
  await sort.press('End');
  await sort.press('Enter');
  await expect(page.locator('#library-sort')).toHaveValue('size');
  await page.locator('[data-key="song.mp3"] > .library-row .file-actions-toggle').click();
  const menu = page.locator('.file-action-list:popover-open');
  await expect(menu).toBeVisible();
  expect((await menu.boundingBox()).width).toBeLessThan(130);
  await page.keyboard.press('End');
  await expect(menu.getByRole('menuitem', { name: '删除', exact: true })).toBeFocused();
  await page.keyboard.press('Escape');
  expect(f.errors).toEqual([]);
});

test('popup placement respects a reduced visual viewport and retains scrolling', async ({ page }) => {
  await fixture(page);
  const result = await page.evaluate(async () => {
    const { positionPopover } = await import('/app/controls.js');
    const anchor = document.createElement('button'), panel = document.createElement('div');
    anchor.style.cssText = 'position:fixed;left:260px;top:220px;width:40px;height:40px';
    panel.style.cssText = 'position:fixed;overflow:auto;padding:5px;border:1px solid;box-sizing:border-box';
    panel.replaceChildren(...Array.from({ length: 30 }, (_, index) => {
      const row = document.createElement('div'); row.textContent = `Choice ${index}`; row.style.height = '40px'; return row;
    }));
    document.body.append(anchor, panel);
    const descriptor = Object.getOwnPropertyDescriptor(window, 'visualViewport');
    try {
      Object.defineProperty(window, 'visualViewport', { configurable: true, value: { offsetLeft: 120, offsetTop: 100, width: 240, height: 220 } });
      positionPopover(panel, anchor);
      panel.scrollTop = 160;
      positionPopover(panel, anchor);
      const bounds = panel.getBoundingClientRect();
      return { x: bounds.x, y: bounds.y, right: bounds.right, bottom: bounds.bottom, width: bounds.width, scroll: panel.scrollTop };
    } finally {
      if (descriptor) Object.defineProperty(window, 'visualViewport', descriptor);
      else delete window.visualViewport;
      panel.remove(); anchor.remove();
    }
  });
  expect(result.x).toBeGreaterThanOrEqual(128);
  expect(result.y).toBeGreaterThanOrEqual(108);
  expect(result.right).toBeLessThanOrEqual(352);
  expect(result.bottom).toBeLessThanOrEqual(312);
  expect(result.width).toBeLessThan(160);
  expect(result.scroll).toBe(160);
});

test('player menus reposition on resize and keep caption and speed choices usable in fullscreen', async ({ page }) => {
  const f = await keyboardPlayer(page);
  const rate = page.locator('#video .vjs-playback-rate > button');
  const menu = page.locator('#video .vjs-playback-rate .vjs-menu-content');
  await rate.click();
  await page.setViewportSize({ width: 320, height: 700 });
  await expect.poll(async () => {
    const box = await menu.boundingBox();
    return box && box.x >= 0 && box.x + box.width <= 320 && box.y >= 0 && box.y + box.height <= 700;
  }).toBe(true);
  await menu.getByRole('menuitemradio', { name: '2x', exact: true }).click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.playbackRate)).toBe(2);
  await page.locator('#player-caption-upload').setInputFiles({
    name: 'English.vtt', mimeType: 'text/vtt', buffer: Buffer.from('WEBVTT\n\n00:00:00.000 --> 00:01:00.000\nCaption example\n'),
  });
  await page.locator('#video').focus();
  await page.keyboard.press('f');
  await expect.poll(() => page.evaluate(() => !!document.fullscreenElement)).toBe(true);
  await rate.click();
  await menu.getByRole('menuitemradio', { name: '0.75x', exact: true }).click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.playbackRate)).toBe(.75);
  await page.getByRole('combobox', { name: /^Subtitles:/ }).click();
  const captions = page.getByRole('listbox');
  await expect(captions).toBeVisible();
  const off = captions.getByRole('option', { name: 'Off', exact: true });
  await off.click();
  await expect.poll(() => page.evaluate(() => Array.from(document.getElementById('video').vjs10.textTracks()).filter(track => track.kind === 'subtitles').every(track => track.mode === 'disabled'))).toBe(true);
  await rate.click();
  await page.keyboard.press('Escape');
  await expect(menu).toBeHidden();
  await expect.poll(() => page.evaluate(() => !!document.fullscreenElement)).toBe(true);
  await page.locator('#video').focus();
  await page.keyboard.press('f');
  await expect.poll(() => page.evaluate(() => !!document.fullscreenElement)).toBe(false);
  expect(f.errors).toEqual([]);
});
test('one subtitle chooser switches local captions without conversion and preserves embedded choices', async ({ page }) => {
  const f = await keyboardPlayer(page, { media: true });
  for (const name of ['English.vtt', 'Chinese.vtt']) {
    await page.locator('#player-caption-upload').setInputFiles({
      name, mimeType: 'text/vtt', buffer: Buffer.from(`WEBVTT\n\n00:00:00.000 --> 00:01:00.000\n${name}\n`),
    });
    await expect(page.getByLabel('Subtitles', { exact: true })).toContainText(name);
  }
  await expect(page.locator('#video .vjs-subs-caps-button')).toHaveCount(0);
  await expect(page.getByLabel('Subtitles', { exact: true })).toContainText(/English · SRT/i);
  const showing = () => page.evaluate(() => Array.from(document.getElementById('video').vjs10.textTracks())
    .filter(track => track.mode === 'showing').map(track => track.label));
  await expect.poll(showing).toEqual(['Chinese.vtt']);
  await page.getByLabel('Subtitles', { exact: true }).selectOption('local:0');
  await expect.poll(showing).toEqual(['English.vtt']);
  const source = await mediaTech(page).evaluate(video => video.currentSrc);
  await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
  await expect.poll(showing).toEqual([expect.stringMatching(/^English · SRT$/i)]);
  await expect(page.locator('#video .vjs-text-track-display')).toContainText('Embedded subtitle fixture');
  await page.getByLabel('Subtitles', { exact: true }).selectOption('');
  await expect.poll(showing).toEqual([]);
  await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
  await expect.poll(showing).toEqual([expect.stringMatching(/^English · SRT$/i)]);
  expect(f.calls.filter(call => call.path === '/api/media/subtitles')).toHaveLength(1);
  expect(await mediaTech(page).evaluate(video => video.currentSrc)).toBe(source);
  await page.getByLabel('Subtitles', { exact: true }).selectOption('');
  await expect.poll(showing).toEqual([]);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);
  await page.getByLabel('Close player').click();
  await page.locator('[data-key="keyboard.mp4"]').getByRole('button', { name: 'Play' }).click();
  await expect(page.getByLabel('Subtitles', { exact: true })).not.toContainText('.vtt');
  expect(f.errors).toEqual([]);
});
test('embedded subtitle failures preserve native playback and support retry without conversion', async ({ page }) => {
  let failed = true;
  const f = await keyboardPlayer(page, { media: true, subtitles: route => failed ?
    route.fulfill({ status: 503, body: 'Subtitle extraction unavailable' }) :
    route.fulfill({ contentType: 'text/vtt', body: 'WEBVTT\n\n00:00:00.000 --> 00:01:00.000\nRecovered subtitles\n' }) });
  await page.locator('#player-caption-upload').setInputFiles({
    name: 'Previous.vtt', mimeType: 'text/vtt', buffer: Buffer.from('WEBVTT\n\n00:00:00.000 --> 00:01:00.000\nPrevious subtitles\n'),
  });
  const source = await mediaTech(page).evaluate(video => video.currentSrc);
  await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
  await expect(page.locator('#player-status')).toContainText('Subtitle extraction unavailable');
  await expect(page.getByLabel('Subtitles', { exact: true })).toHaveValue('local:0');
  await expect(page.locator('#video .vjs-text-track-display')).toContainText('Previous subtitles');
  failed = false;
  await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
  await expect(page.locator('#video .vjs-text-track-display')).toContainText('Recovered subtitles');
  await expect(page.locator('#player-status')).not.toContainText('Subtitle extraction unavailable');
  expect(await mediaTech(page).evaluate(video => video.currentSrc)).toBe(source);
  expect(await mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(20, 0);
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});

test('late embedded subtitle responses cannot override Off or restart a closed player', async ({ page }) => {
  let release;
  const f = await keyboardPlayer(page, { media: true, subtitles: async route => {
    await new Promise(resolve => { release = resolve; });
    return route.fulfill({ contentType: 'text/vtt', body: 'WEBVTT\n\n00:00:00.000 --> 00:01:00.000\nStale subtitles\n' });
  } });
  await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
  await expect(page.getByLabel('Subtitles', { exact: true })).toContainText('loading');
  await expect.poll(() => typeof release).toBe('function');
  await page.getByLabel('Subtitles', { exact: true }).selectOption('');
  release();
  await expect(page.getByLabel('Subtitles', { exact: true })).not.toContainText('loading');
  await expect.poll(() => page.evaluate(() => Array.from(document.getElementById('video').vjs10.textTracks()).some(track => track.mode === 'showing'))).toBe(false);
  release = undefined;
  await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
  await expect.poll(() => typeof release).toBe('function');
  await page.getByLabel('Close player').click();
  release();
  await expect(page.locator('#player-dialog')).toBeHidden();
  await expect(mediaTech(page)).not.toHaveAttribute('src');
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});

test('bitmap subtitle choices explain the browser limitation without automatic conversion', async ({ page }) => {
  const f = await keyboardPlayer(page, { media: true, mediaInfo: route => route.fulfill({ json: {
    duration: 60, streams: [{ index: 0, type: 'video', codec: 'h264' },
      { index: 3, type: 'subtitle', codec: 'hdmv_pgs_subtitle', language: 'English', browserCaptions: false }],
  } }) });
  const option = page.locator('#player-subtitle option[value="3"]');
  await expect(option).toHaveText(/not supported in browser/);
  await expect(option).toBeDisabled();
  await page.locator('#player-subtitle-option .custom-select-button').click();
  await expect(page.locator('#custom-player-subtitle-list [role="option"]').last()).toHaveAttribute('aria-disabled', 'true');
  expect(f.calls.filter(call => call.path === '/api/media/prepare' || call.path === '/api/media/subtitles')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) test(`direct player controls fit desktop, mobile and fullscreen in ${language}`, async ({ page }) => {
  const f = await keyboardPlayer(page, { media: true, language });
  for (const width of [1440, 900, 480, 390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await page.locator('#video').hover();
    await expect.poll(() => page.locator('#video .vjs-control-bar').evaluate(bar => {
      const bounds = bar.getBoundingClientRect();
      return [...bar.querySelectorAll('button, a[href]')].filter(node => node.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }))
        .every(node => {
          const r = node.getBoundingClientRect();
          return r.width >= 44 && r.height >= 44 && r.left >= bounds.left - 1 && r.right <= bounds.right + 1 &&
            r.top >= bounds.top - 1 && r.bottom <= bounds.bottom + 1 &&
            node.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
        });
    })).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.screenshot({ path: test.info().outputPath(`player-direct-${language}-${width}.png`) });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.locator('#video .vjs-fullscreen-control').click();
  await expect.poll(() => page.evaluate(() => document.fullscreenElement?.id)).toBe('video');
  await expect(page.locator('#video')).toHaveAttribute('data-control-rows', '1');
  await expect(page.locator('#video .vjs-control-bar #player-studio-toggle')).toBeVisible();
  await page.screenshot({ path: test.info().outputPath(`player-fullscreen-${language}.png`) });
  await page.locator('#video .vjs-fullscreen-control').click();
  expect(f.errors).toEqual([]);
});
test('player controls expose useful actions directly and adapt to narrow screens', async ({ page }) => {
  const f = await keyboardPlayer(page, { media: true });
  await expect(page.locator('#player-prev')).toBeHidden();
  await expect(page.locator('#player-next')).toBeHidden();
  await expect(page.locator('#video .vjs-control-bar #player-tools')).toBeVisible();
  await expect(page.locator('#player-more, #player-settings')).toHaveCount(0);
  await expect(page.locator('#player-shortcuts')).toBeHidden();
  await expect(page.getByRole('combobox', { name: /^Audio track:/ })).toBeVisible();
  await expect(page.locator('#player-audio-option .custom-select-button')).toHaveCSS('display', 'inline-flex');
  await expect(page.getByRole('combobox', { name: /^Subtitles:/ })).toBeVisible();
  await expect(page.locator('#player-studio-toggle')).toBeVisible();
  await page.locator('#player-studio-toggle').click();
  await expect(page.locator('#player-compatible')).toBeVisible();
  await expect(page.locator('#player-compatible')).toHaveAttribute('aria-pressed', 'false');
  await page.locator('#player-studio-tab-subtitles').click();
  await expect(page.locator('#player-caption-upload-option')).toBeVisible();
  await page.locator('#player-studio-close').click();
  await page.setViewportSize({ width: 320, height: 700 });
  await expect(page.locator('#video')).toHaveClass(/vjs-layout-x-small/);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: test.info().outputPath('player-options-mobile.png'), fullPage: true });
  for (const selector of ['#player-audio-option .custom-select-button', '#player-subtitle-option .custom-select-button', '#player-studio-toggle']) {
    const control = page.locator(selector), box = await control.boundingBox();
    expect(box.width).toBeGreaterThanOrEqual(44);
    expect(box.height).toBeGreaterThanOrEqual(44);
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(320);
    expect(await control.evaluate(node => {
      const r = node.getBoundingClientRect();
      return node.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
    })).toBe(true);
  }
  await page.locator('#player-studio-toggle').click();
  for (const selector of ['#player-compatible', '#player-download', '#player-shortcuts-toggle', '#player-studio-close']) {
    const control = page.locator(selector), box = await control.boundingBox();
    expect(box.width).toBeGreaterThanOrEqual(44);
    expect(box.height).toBeGreaterThanOrEqual(44);
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(320);
    expect(await control.evaluate(node => {
      const r = node.getBoundingClientRect();
      return node.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
    })).toBe(true);
  }
  await page.locator('#player-studio-close').click();
  await page.getByLabel('Close player').click();
  await page.route('**/api/media/info*', route => route.fulfill({ json: { streams: [{ index: 1, type: 'audio', codec: 'aac' }] } }));
  await page.locator('[data-key="keyboard.mp4"]').getByRole('button', { name: 'Play' }).click();
  await expect(page.locator('#player-audio-option')).toBeHidden();
  await expect(page.locator('#player-subtitle-option')).toBeHidden();
  await expect(page.locator('#player-studio-toggle')).toBeVisible();
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-studio-tab-subtitles').click();
  await expect(page.locator('#player-caption-upload-option')).toBeVisible();
  expect(f.errors).toEqual([]);
});
test('fullscreen player keeps direct track menus usable without an intermediate settings popup', async ({ page }) => {
  const f = await keyboardPlayer(page, { media: true });
  await page.locator('#video').focus();
  await page.keyboard.press('f');
  await expect.poll(() => page.evaluate(() => document.fullscreenElement?.id)).toBe('video');
  const audio = page.getByRole('combobox', { name: /^Audio track:/ });
  await audio.click();
  await expect(page.getByRole('listbox')).toBeVisible();
  const option = page.getByRole('option', { name: /French/i });
  await expect(option).toBeVisible();
  expect(await option.evaluate(node => {
    const box = node.getBoundingClientRect();
    return node.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
  })).toBe(true);
  await audio.press('Escape');
  await expect(page.getByRole('listbox')).toBeHidden();
  await expect(audio).toBeFocused();
  await expect.poll(() => page.evaluate(() => document.fullscreenElement?.id)).toBe('video');
  await page.locator('#video').focus();
  await page.keyboard.press('f');
  expect(f.errors).toEqual([]);
});
for (const language of ['en', 'zh-CN']) test(`adaptive seeking shares duration-based steps across keys, timeline and buttons in ${language}`, async ({ page }) => {
  const f = await keyboardPlayer(page, { language });
  const position = () => page.evaluate(() => window.seekPosition);
  for (const [duration, step] of [[60, 5], [1800, 10], [7200, 35], [86400, 60]]) {
    await page.evaluate(duration => {
      const player = document.getElementById('video').vjs10;
      window.seekPosition = 0;
      player.duration = () => duration;
      player.seekable = () => ({ length: 1, start: () => 0, end: () => duration });
      player.currentTime = value => value === undefined ? window.seekPosition : (window.seekPosition = value);
      player.trigger('durationchange');
    }, duration);
    const play = page.locator('#video .vjs-play-control');
    const forward = page.locator('#video .vjs-adaptive-forward'), backward = page.locator('#video .vjs-adaptive-backward');
    const [playBox, backBox, forwardBox] = await Promise.all([play.boundingBox(), backward.boundingBox(), forward.boundingBox()]);
    expect(playBox.x).toBeLessThan(backBox.x);
    expect(backBox.x).toBeLessThan(forwardBox.x);
    await expect(forward).toHaveAccessibleName(language === 'en' ? `Skip forward ${step * 2} seconds` : `前进 ${step * 2} 秒`);
    await expect(forward.locator('.vjs-adaptive-skip-value')).toHaveText(String(step * 2));
    await page.locator('#video').focus();
    await page.keyboard.press('ArrowRight');
    await expect.poll(position).toBe(step);
    await expect(page.locator('#player-action-feedback')).toHaveAttribute('data-side', 'right');
    await page.keyboard.press('ArrowLeft');
    await expect.poll(position).toBe(0);
    await page.keyboard.press('l');
    await expect.poll(position).toBe(step * 2);
    await page.keyboard.press('j');
    await expect.poll(position).toBe(0);
    await forward.click();
    await expect.poll(position).toBe(step * 2);
    await backward.focus();
    await page.keyboard.press('Space');
    await expect.poll(position).toBe(0);
    await page.locator('#video .vjs-progress-holder').focus();
    await page.keyboard.press('ArrowRight');
    await expect.poll(position).toBe(step);
    await page.keyboard.press('ArrowLeft');
    await expect.poll(position).toBe(0);
    await page.locator('#video').focus();
    await page.keyboard.press('?');
    await expect(page.locator('#player-seek-help')).toHaveText(language === 'en' ? `Seek ${step} seconds` : `后退 / 前进 ${step} 秒`);
    await expect(page.locator('#player-skip-help')).toHaveText(language === 'en' ? `Seek ${step * 2} seconds` : `后退 / 前进 ${step * 2} 秒`);
    await page.keyboard.press('Escape');
  }
  await page.screenshot({ path: test.info().outputPath(`adaptive-seek-${language}.png`) });
  await page.evaluate(() => {
    const player = document.getElementById('video').vjs10;
    player.seekable = () => ({ length: 0 });
    player.trigger('progress');
  });
  await expect(page.locator('.vjs-adaptive-forward')).toBeDisabled();
  await expect(page.locator('.vjs-adaptive-backward')).toBeDisabled();
  expect(f.errors).toEqual([]);
});

test('adaptive seeking uses original duration during conversion and resets for another file', async ({ page }) => {
  const f = await fixture(page, { media: true, state: { Torrents: {}, Downloads: { Children: [{ Name: 'long.mp4', Size: 960044 }, { Name: 'short.mp4', Size: 960044 }] } } });
  const wav = wavFixture(60);
  await page.route('**/download/*.mp4', route => fulfillRange(route, wav, 'audio/wav'));
  await page.route('**/api/media/info*', route => route.fulfill({ json: { duration: route.request().url().includes('long.mp4') ? 7200 : 60, streams: [] } }));
  await page.locator('.main-nav [data-view="library"]').click();
  await page.locator('[data-key="long.mp4"] .library-file-target').click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.readyState)).toBeGreaterThanOrEqual(2);
  await page.evaluate(() => document.getElementById('video').vjs10.pause());
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-compatible').click();
  await page.locator('#player-studio-close').click();
  await expect.poll(() => page.evaluate(() => document.getElementById('video').vjs10.currentSource().src)).toContain('/media/job1/index.m3u8');
  await page.evaluate(() => {
    const player = document.getElementById('video').vjs10;
    window.originalDuration = player.duration;
    window.originalSeekable = player.seekable;
    window.originalCurrentTime = player.currentTime;
    window.convertedUntil = 120;
    window.seekPosition = 100;
    player.duration = () => Infinity;
    player.seekable = () => ({ length: 1, start: () => 0, end: () => window.convertedUntil });
    player.currentTime = value => value === undefined ? window.seekPosition : (window.seekPosition = value);
    player.trigger('durationchange');
  });
  await expect(page.locator('.vjs-adaptive-forward .vjs-adaptive-skip-value')).toHaveText('70');
  await page.locator('.vjs-adaptive-forward').click();
  expect(await page.evaluate(() => window.seekPosition)).toBe(120);
  await page.evaluate(() => {
    window.convertedUntil = 300;
    document.getElementById('video').vjs10.duration = () => 300;
    document.getElementById('video').vjs10.trigger('durationchange');
  });
  await expect(page.locator('.vjs-adaptive-forward .vjs-adaptive-skip-value')).toHaveText('70');
  await page.locator('.vjs-adaptive-forward').click();
  expect(await page.evaluate(() => window.seekPosition)).toBe(190);
  await page.evaluate(() => {
    const player = document.getElementById('video').vjs10;
    player.duration = window.originalDuration;
    player.seekable = window.originalSeekable;
    player.currentTime = window.originalCurrentTime;
  });
  await page.locator('#player-close').click();
  await page.locator('[data-key="short.mp4"] .library-file-target').click();
  await expect(page.locator('.vjs-adaptive-forward .vjs-adaptive-skip-value')).toHaveText('10');
  expect(f.errors).toEqual([]);
});

test('player keyboard shortcuts seek, adjust volume and toggle playback without scrolling', async ({ page }) => {
  const f = await keyboardPlayer(page);
  const position = () => mediaTech(page).evaluate(video => video.currentTime);
  const volume = () => mediaTech(page).evaluate(video => video.volume);
  const scroll = await page.evaluate(() => scrollY);
  for (const [key, seconds] of [['ArrowLeft', 15], ['ArrowRight', 20], ['j', 10], ['l', 20], ['Home', 0], ['5', 30]]) {
    await page.keyboard.press(key);
    await expect.poll(position).toBe(seconds);
  }
  await page.keyboard.press('ArrowUp');
  expect(await volume()).toBeCloseTo(0.55);
  await page.keyboard.press('ArrowDown');
  expect(await volume()).toBeCloseTo(0.5);
  await page.keyboard.press('m');
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(true);
  await page.keyboard.press('ArrowUp');
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(false);
  expect(await volume()).toBeCloseTo(0.55);
  await page.keyboard.press('Space');
  await expect.poll(position).toBeGreaterThan(30.1);
  await page.keyboard.press('k');
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  const paused = await position();
  await page.locator('#video').dispatchEvent('keydown', { key: 'k', repeat: true });
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  await expect.poll(position).toBe(paused);
  await page.keyboard.press('End');
  await expect.poll(position).toBe(60);
  expect(await page.evaluate(() => scrollY)).toBe(scroll);
  await expect(page.locator('#video')).toHaveAttribute('aria-describedby', 'player-keyboard-help');
  await page.setViewportSize({ width: 320, height: 700 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: test.info().outputPath('player-keyboard-help-mobile.png'), fullPage: true });
  expect(f.errors).toEqual([]);
});
test('player shortcuts preserve focused controls, typing, browser shortcuts and menu navigation', async ({ page }) => {
  const f = await keyboardPlayer(page);
  const mute = page.locator('#video .vjs-mute-control');
  await mute.focus();
  await page.keyboard.press('Space');
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(true);
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  await page.keyboard.press('l');
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBe(30);
  await page.keyboard.press('Control+m');
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(true);
  await page.keyboard.press('m');
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(false);
  await page.locator('#video').focus();
  await page.locator('#video').dispatchEvent('keydown', { key: 'm', isComposing: true });
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(false);
  await page.locator('#video').dispatchEvent('keydown', { key: 'm', repeat: true });
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(false);
  await page.locator('#video .vjs-volume-bar').focus();
  await page.keyboard.press('ArrowUp');
  expect(await mediaTech(page).evaluate(video => video.volume)).toBeCloseTo(0.6);
  await page.locator('[data-tooltip="Playback Rate"]').focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('#video .vjs-playback-rate .vjs-menu-content')).toBeVisible();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Escape');
  await expect(page.locator('#video .vjs-playback-rate .vjs-menu-content')).toBeHidden();
  await expect(page.locator('#player-dialog')).toBeVisible();
  await page.getByLabel('Search this folder', { exact: true }).fill('klmf 5');
  await page.keyboard.press('Home');
  expect(await mediaTech(page).evaluate(video => video.currentTime)).toBe(30);
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  await page.locator('#player-dialog').evaluate(panel => {
    const editor = document.createElement('div');
    editor.contentEditable = 'true'; editor.id = 'keyboard-editor'; panel.append(editor);
  });
  await page.locator('#keyboard-editor').fill('typing');
  await page.keyboard.press('m');
  await page.keyboard.press('Escape');
  await expect(page.locator('#keyboard-editor')).toHaveText('typingm');
  await expect(page.locator('#player-dialog')).toBeVisible();
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(false);
  await page.locator('#keyboard-editor').evaluate(editor => editor.remove());
  expect(f.errors).toEqual([]);
});
test('player keyboard seeking respects partial ranges, volume bounds and unavailable actions', async ({ page }) => {
  const f = await keyboardPlayer(page);
  await page.evaluate(() => {
    const player = document.getElementById('video').vjs10;
    player.seekable = () => ({ length: 2, start: index => [5, 20][index], end: index => [15, 25][index] });
    player.currentTime(14);
  });
  const position = () => mediaTech(page).evaluate(video => video.currentTime);
  for (const [key, seconds] of [['ArrowRight', 20], ['l', 25], ['9', 25], ['Home', 5], ['End', 25]]) {
    await page.keyboard.press(key);
    await expect.poll(position).toBe(seconds);
  }
  await page.locator('#video').dispatchEvent('keydown', { key: 'ArrowLeft', repeat: true });
  await expect.poll(position).toBe(20);
  await page.evaluate(() => document.getElementById('video').vjs10.volume(0.98));
  await page.keyboard.press('ArrowUp');
  expect(await mediaTech(page).evaluate(video => video.volume)).toBe(1);
  await page.evaluate(() => document.getElementById('video').vjs10.volume(0.02));
  await page.keyboard.press('ArrowDown');
  expect(await mediaTech(page).evaluate(video => video.volume)).toBe(0);
  await page.evaluate(() => { document.getElementById('video').vjs10.seekable = () => ({ length: 0 }); });
  await page.keyboard.press('j');
  await expect(page.locator('#player-status')).toContainText('seeking is not available yet');
  expect(await position()).toBe(20);
  await page.evaluate(() => { document.getElementById('video').vjs10.duration = () => Infinity; });
  await page.keyboard.press('5');
  await expect(page.locator('#player-status')).toContainText('duration is not available yet');
  expect(await position()).toBe(20);
  await page.evaluate(() => {
    document.getElementById('video').vjs10.requestFullscreen = () => Promise.reject(new Error('Fullscreen denied'));
  });
  await page.keyboard.press('f');
  await expect(page.locator('#player-status')).toContainText('Fullscreen denied');
  await page.keyboard.press('m');
  await expect(page.locator('#player-status')).toBeEmpty();
  await page.keyboard.press('Escape');
  await expect(page.locator('#player-dialog')).toBeHidden();
  await expect(page.locator('[data-key="keyboard.mp4"]').getByRole('button', { name: 'Play' })).toBeFocused();
  await page.getByLabel('Search this folder', { exact: true }).focus();
  await page.keyboard.press('k');
  await expect(page.locator('#player-dialog')).toBeHidden();
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  expect(f.errors).toEqual([]);
});
test('player keyboard shortcuts leave track selection and caption input unchanged', async ({ page }) => {
  const f = await keyboardPlayer(page, { media: true });
  await expect(page.getByLabel('Audio track', { exact: true })).toBeEnabled();
  await page.getByRole('combobox', { name: /^Audio track:/ }).focus();
  await page.keyboard.press('m');
  await page.keyboard.press('Escape');
  await expect(page.locator('#player-dialog')).toBeVisible();
  expect(await mediaTech(page).evaluate(video => video.muted)).toBe(false);
  await expect(page.locator('#player-more')).toHaveCount(0);
  await page.locator('#player-caption-upload').dispatchEvent('keydown', { key: 'k' });
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-studio-tab-subtitles').click();
  const chooserPromise = page.waitForEvent('filechooser');
  await page.locator('#player-caption-upload-option').focus();
  await page.keyboard.press('Space');
  const chooser = await chooserPromise;
  await chooser.setFiles([]);
  expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
  expect(f.errors).toEqual([]);
});
test('late keyboard action failures cannot overwrite a reopened player', async ({ page }) => {
  const f = await keyboardPlayer(page);
  await page.evaluate(() => {
    const player = document.getElementById('video').vjs10;
    const play = player.play;
    player.play = () => {
      player.play = play;
      return new Promise((resolve, reject) => { window.rejectKeyboardPlay = reject; });
    };
  });
  await page.keyboard.press('k');
  await page.keyboard.press('Escape');
  await page.locator('[data-key="keyboard.mp4"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => mediaTech(page).evaluate(video => video.duration)).toBe(60);
  await expect.poll(() => mediaTech(page).evaluate(video => video.paused)).toBe(false);
  const status = await page.locator('#player-status').textContent();
  await page.evaluate(() => window.rejectKeyboardPlay(new Error('Late playback rejection')));
  await expect(page.locator('#player-status')).toHaveText(status);
  expect(f.errors).toEqual([]);
});
test('unavailable local storage warns once without breaking the player', async ({ page }) => {
  const warnings = [];
  page.on('console', message => { if (message.type() === 'warning') warnings.push(message.text()); });
  await page.addInitScript(() => { Storage.prototype.getItem = () => { throw new Error('Storage disabled'); }; });
  const f = await fixture(page);
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  for (let i = 0; i < 2; i++) {
    await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
    await expect(page.locator('#player-dialog')).toBeVisible();
    await page.getByLabel('Close player').click();
  }
  expect(warnings.filter(message => message.includes('browser storage is unavailable'))).toHaveLength(1);
  expect(f.errors).toEqual([]);
});
test('failed job release is visible and blocks additional conversion capacity until retry', async ({ page }) => {
  const f = await fixture(page, { media: true });
  let releasesFail = true;
  await page.route('**/api/media/jobs/job1', route => route.request().method() === 'DELETE'
    ? route.fulfill({ status: releasesFail ? 503 : 200, body: releasesFail ? 'Server offline' : 'OK' })
    : route.fulfill({ json: { id: 'job1', status: 'starting', url: '/media/job1/index.m3u8' } }));
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/prepare').length).toBe(1);
  await expect(page.getByLabel('Audio track', { exact: true })).toBeEnabled();
  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  await expect(page.locator('#player-status')).toContainText(/release|released/);
  await page.locator('#player-studio-toggle').click();
  await expect(page.getByRole('button', { name: 'Compatible playback', exact: true })).toBeEnabled();
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(1);
  releasesFail = false;
  await page.getByRole('button', { name: 'Compatible playback', exact: true }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/prepare').length).toBe(2);
  expect(f.errors).toEqual([]);
});
test('playlist stays in the current folder and reports blocked automatic playback', async ({ page }) => {
  const f = await fixture(page);
  f.state.Downloads.Children[0].Children.push({ Name: 'movie #2.mp4', Size: 2000 });
  const polls = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(polls);
  const wav = wavFixture(2);
  await page.route('**/download/**', route => fulfillRange(route, wav, 'audio/wav'));
  await page.evaluate(() => { HTMLMediaElement.prototype.play = () => Promise.reject(new Error('Autoplay denied')); });
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await page.locator('[data-key="films/movie #1.mp4"]').getByRole('button', { name: 'Play' }).click();
  await mediaTech(page).evaluate(video => video.dispatchEvent(new Event('ended')));
  await expect(page.locator('#player-title')).toHaveText('movie #2.mp4');
  await mediaTech(page).evaluate(video => video.dispatchEvent(new Event('canplay')));
  await expect(page.locator('#player-status')).toContainText('Automatic playback was blocked');
  await expect(page.locator('#player-next')).toBeDisabled();
  await mediaTech(page).evaluate(video => video.dispatchEvent(new Event('ended')));
  await expect(page.locator('#player-title')).toHaveText('movie #2.mp4');
});
test('an already expired conversion does not block compatible playback', async ({ page }) => {
  const f = await fixture(page, { media: true });
  await page.route('**/api/media/jobs/job1', route => route.request().method() === 'DELETE'
    ? route.fulfill({ status: 404, body: 'Job expired' })
    : route.fulfill({ json: { id: 'job1', status: 'starting', url: '/media/job1/index.m3u8' } }));
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/prepare').length).toBe(1);
  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/prepare').length).toBe(2);
  expect(f.errors).toEqual([]);
});

test('fullscreen player keeps top heading interactive, lifts captions above controls, and styles single timeline tooltip', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const f = await keyboardPlayer(page, { media: true });
  await expect(page.locator('#video')).toHaveAttribute('data-control-rows', '1');
  const timeline = page.locator('#video .vjs-progress-holder');
  await timeline.hover();
  await expect(page.locator('#video .vjs-play-progress .vjs-time-tooltip')).toBeHidden();
  await expect(page.locator('#player-subtitle-option')).toHaveAttribute('data-active', 'false');
  await page.locator('#player-caption-upload').setInputFiles({
    name: 'dialogue.vtt',
    mimeType: 'text/vtt',
    buffer: Buffer.from('WEBVTT\n\n00:00:00.000 --> 00:00:30.000\nReadable cinema subtitle\n'),
  });
  await expect(page.locator('#player-subtitle-option')).toHaveAttribute('data-active', 'true');
  const activeTrackBottom = await page.locator('#video .vjs-text-track-display').evaluate(node => parseFloat(getComputedStyle(node).bottom));
  expect(activeTrackBottom).toBeGreaterThanOrEqual(72);
  await page.evaluate(() => document.getElementById('player-dialog').classList.add('controls-idle'));
  await expect.poll(() => page.locator('#video .vjs-text-track-display').evaluate(node => parseFloat(getComputedStyle(node).bottom))).toBeLessThanOrEqual(30);
  await page.evaluate(() => document.getElementById('player-dialog').classList.remove('controls-idle'));

  await page.locator('#video').focus();
  await page.keyboard.press('f');
  await expect.poll(() => page.evaluate(() => document.fullscreenElement?.id)).toBe('video');
  await expect.poll(() => page.evaluate(() => document.getElementById('video')?.contains(document.querySelector('.player-heading')))).toBe(true);
  const closeHit = await page.locator('#player-close').evaluate(button => {
    const box = button.getBoundingClientRect();
    return button.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
  });
  expect(closeHit).toBe(true);
  await page.locator('#player-close').click();
  await expect(page.locator('#player-dialog')).toBeHidden();
  await expect.poll(() => page.evaluate(() => document.fullscreenElement)).toBeNull();
  expect(await page.evaluate(() => document.getElementById('player-dialog')?.contains(document.querySelector('.player-heading')))).toBe(true);
  expect(f.errors).toEqual([]);
});

test('subtitles force transparent emulated cues, persist style choices, and pick language-aware fonts', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  const f = await keyboardPlayer(page, { media: true });
  expect(await page.evaluate(() => Boolean(document.querySelector('#video .vjs-text-track-display')))).toBe(true);

  await page.locator('#player-caption-upload').setInputFiles({
    name: 'movie.zh.vtt',
    mimeType: 'text/vtt',
    buffer: Buffer.from('WEBVTT\n\n00:00:00.000 --> 00:00:30.000\n<i>中文透明背景测试</i>\n'),
  });
  const cueBox = page.locator('#video .vjs-text-track-cue > div').first();
  await expect(cueBox).toContainText('中文透明背景测试');
  const styles = await cueBox.evaluate(el => {
    const cs = getComputedStyle(el);
    const inner = el.querySelector('i');
    return {
      bg: cs.backgroundColor,
      innerBg: inner ? getComputedStyle(inner).backgroundColor : null,
      fontFamily: cs.fontFamily,
      fontSize: parseFloat(cs.fontSize),
    };
  });
  expect(styles.bg).toBe('rgba(0, 0, 0, 0)');
  expect(styles.innerBg).toBe('rgba(0, 0, 0, 0)');
  expect(styles.fontFamily).toContain('Noto Sans SC Variable');
  expect(styles.fontSize).toBeGreaterThanOrEqual(20);

  // Explicit user selection of Semi-dark persists cleanly.
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-studio-tab-subtitles').click();
  await page.locator('#player-sub-bg-group button[data-sub-bg="dim"]').click();
  await expect.poll(() => cueBox.evaluate(el => getComputedStyle(el).backgroundColor)).not.toBe('rgba(0, 0, 0, 0)');
  expect(await page.evaluate(() => JSON.parse(localStorage.getItem('cloud-torrent:subtitle-style') || '{}'))).toEqual({
    size: 'normal', lift: 'auto', bg: 'dim',
  });
  expect(f.errors).toEqual([]);
});

test('media library multi-episode group supports previous, next, seamless member switching, and landscape mobile clearance', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const items = [
    {
      id: 'ep-1',
      fileName: 'Show.S01E01.mp4',
      mediaType: 'video',
      contentState: 'ready',
      previewState: 'ready',
      previewCount: 1,
      decision: 'kept',
      deleteState: 'active',
      storageState: 'stored',
      groupId: 'show-s1',
      groupName: 'Show (Season 1)',
      groupFolder: true,
      groupMemberName: 'Show.S01E01.mp4',
      libraryCategory: 'series',
      libraryTitle: 'Show',
      organization: { category: 'series', title: 'Show', season: 1, episode: 1 },
      catalog: { name: 'Show', kind: 'series', year: 2026, season: 1, episode: 1 },
    },
    {
      id: 'ep-2',
      fileName: 'Show.S01E02.mp4',
      mediaType: 'video',
      contentState: 'ready',
      previewState: 'ready',
      previewCount: 1,
      decision: 'kept',
      deleteState: 'active',
      storageState: 'stored',
      groupId: 'show-s1',
      groupName: 'Show (Season 1)',
      groupFolder: true,
      groupMemberName: 'Show.S01E02.mp4',
      libraryCategory: 'series',
      libraryTitle: 'Show',
      organization: { category: 'series', title: 'Show', season: 1, episode: 2 },
      catalog: { name: 'Show', kind: 'series', year: 2026, season: 1, episode: 2 },
    },
  ];
  const f = await fixture(page, {
    url: '/?view=media',
    mediaLibrary: (route, url) => {
      if (url.pathname === '/api/media-library') return route.fulfill({ json: { items } });
      if (url.pathname.endsWith('/previews')) return route.fulfill({ json: { status: 'ready', images: [{ index: 1, url: '/api/media-library/ep-1/previews/1' }] } });
      return route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="900"><rect width="1600" height="900" fill="#30405a"/></svg>' });
    },
  });
  await page.route('**/api/media-library/*/content*', route => fulfillRange(route, wavFixture(12), 'audio/wav'));
  await page.locator('.media-list-card').first().click();
  await page.locator('[data-media-action="play"]').click();
  await expect(page.locator('#player-title')).toHaveText('Show · S01E01');
  await expect(page.locator('#player-prev')).toBeVisible();
  await expect(page.locator('#player-prev')).toBeDisabled();
  await expect(page.locator('#player-next')).toBeEnabled();

  await page.locator('#player-next').click();
  await expect(page.locator('#player-title')).toHaveText('Show · S01E02');
  await expect(page.locator('.media-selected-file strong')).toHaveText('Show.S01E02.mp4');
  await expect(page.locator('#player-prev')).toBeEnabled();
  await expect(page.locator('#player-next')).toBeDisabled();

  await page.locator('[data-media-action="select-member"][data-media-target="ep-1"]').click();
  await expect(page.locator('#player-dialog')).toBeVisible();
  await expect(page.locator('#player-title')).toHaveText('Show · S01E01');
  await mediaTech(page).evaluate(video => video.dispatchEvent(new Event('ended')));
  await expect(page.locator('#player-title')).toHaveText('Show · S01E02');

  await page.setViewportSize({ width: 667, height: 320 });
  await page.evaluate(() => document.getElementById('player-dialog').scrollIntoView({ behavior: 'instant', block: 'start' }));
  const [playerBox, navBox] = await Promise.all([
    page.locator('#player-dialog').boundingBox(),
    page.locator('.main-nav').boundingBox(),
  ]);
  expect(playerBox.y).toBeGreaterThanOrEqual(0);
  expect(playerBox.y + playerBox.height).toBeLessThanOrEqual(navBox.y);
  expect(f.errors).toEqual([]);
});

test('file manager action menu offers direct side-by-side playback when primary row opens inspection', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const f = await fixture(page, {
    url: '/?view=library',
    state: { Capabilities: { Library: true }, Torrents: {} },
    library: route => route.fulfill({ json: {
      path: '',
      total: 1,
      items: [{
        Name: 'Cinema.Sample.mp4',
        Path: 'Cinema.Sample.mp4',
        Size: 1024 * 1024,
        Ready: true,
        Directory: false,
        Review: { ID: 'staged-cinema', State: 'ready', Decision: 'undecided' },
      }],
    } }),
  });
  await page.route('**/download/Cinema.Sample.mp4*', route => fulfillRange(route, wavFixture(10), 'audio/wav'));
  const row = page.locator('#library [data-key="Cinema.Sample.mp4"]');
  await expect(row.locator('.library-file-target')).toHaveAttribute('data-action', 'file-review');
  const toggle = row.locator('.file-actions-toggle');
  await toggle.click();
  await page.getByRole('menuitem', { name: 'Play', exact: true }).click();
  await expect(page.locator('#library-workspace')).toHaveClass(/playing/);
  await expect(page.locator('#player-dialog')).toBeVisible();
  await expect(page.locator('#player-title')).toHaveText('Cinema.Sample.mp4');
  await page.locator('#player-close').click();
  await expect(page.locator('#player-dialog')).toBeHidden();
  await expect(toggle).toBeFocused();
  expect(f.errors).toEqual([]);
});

test('empty discovery filter reset, completed downloads CTA, active media tab exit, and audio-only player controls stay ergonomic', async ({ page }) => {
  const f = await fixture(page, {
    url: '/?view=movies',
    state: {
      Torrents: {
        done: {
          InfoHash: 'done',
          Name: 'Completed.Film.2026',
          Loaded: true,
          Downloaded: 1000,
          Size: 1000,
          Started: false,
          Percent: 100,
          Ready: true,
          Status: 'complete',
          Files: [{ Path: 'Completed.Film.2026.mkv', Size: 1000, Started: false, Percent: 100, Ready: true }],
        },
      },
    },
    movies: { movies: browseReleases(2), updatedAt: new Date().toISOString() },
    mediaLibrary: (route, url) => {
      if (url.pathname === '/api/media-library') {
        return route.fulfill({ json: { items: [{
          id: 'song-1',
          fileName: ' Nocturne.wav ',
          mediaType: 'audio',
          contentState: 'ready',
          previewState: 'not-applicable',
          previewCount: 0,
          decision: 'kept',
          deleteState: 'active',
          storageState: 'stored',
          libraryCategory: 'music',
          libraryTitle: 'Nocturne',
          organization: { category: 'music', title: 'Nocturne', artist: 'Soloist', album: 'Recital' },
        }] } });
      }
      return route.fulfill({ json: { status: 'not-applicable', images: [] } });
    },
  });
  await page.route('**/api/media-library/*/content*', route => fulfillRange(route, wavFixture(10), 'audio/wav'));

  // 1. Movies & TV empty filter reset
  await expect(page.locator('#movie-wall .movie-card')).toHaveCount(2);
  await page.locator('#movies-filter-query').fill('zzzz-no-match-query');
  await expect(page.locator('#movies-empty')).toBeVisible();
  await expect(page.locator('#movies-empty-reset')).toBeVisible();
  await page.locator('#movies-empty-reset').click();
  await expect(page.locator('#movies-empty')).toBeHidden();
  await expect(page.locator('#movie-wall .movie-card')).toHaveCount(2);

  // 2. Unified Downloads scopes: Downloading (0) -> Seeding shows verified completed file without Stop button
  await page.locator('.main-nav [data-view="library"]').click();
  await page.locator('[data-library-scope="downloading"]').click();
  await expect(page.locator('#library-empty')).toBeVisible();
  await expect(page.locator('#library-empty-title')).toHaveText('No active downloads');
  await page.locator('[data-library-scope="seeding"]').click();
  await expect(page.locator('[data-library-scope="seeding"]')).toHaveAttribute('aria-pressed', 'true');
  const completedRow = page.locator('#library article[data-key="done"]');
  await expect(completedRow).toBeVisible();
  await completedRow.locator('.torrent-files summary').click();
  await expect(completedRow.locator('.torrent-file')).toHaveCount(1);
  await expect(completedRow.locator('[data-action="file-toggle"]')).toHaveCount(0);

  // 3. Media library active category tab exits detail view + audio-only player polish
  await page.locator('.main-nav [data-view="media"]').click();
  await page.locator('[data-media-filter="music"]').click();
  await page.locator('.media-list-card').first().click();
  await expect(page.locator('#media-detail')).toBeVisible();

  await page.locator('[data-media-action="play"]').click();
  await expect(page.locator('#player-dialog')).toHaveClass(/audio-only/);
  await expect(page.locator('#video .vjs-fullscreen-control')).toBeHidden();
  await page.locator('#player-studio-toggle').click();
  await expect(page.locator('#player-studio')).toBeVisible();
  await expect(page.locator('#player-studio .player-video-only').first()).toBeHidden();
  await page.locator('#player-shortcuts-toggle').click();
  await expect(page.locator('#player-shortcuts')).toBeVisible();
  await expect(page.locator('#player-shortcuts .player-video-only')).toBeHidden();
  const [shortcutsBox, barBox] = await Promise.all([
    page.locator('#player-shortcuts').boundingBox(),
    page.locator('#video .vjs-control-bar').boundingBox(),
  ]);
  expect(shortcutsBox.y + shortcutsBox.height).toBeLessThanOrEqual(barBox.y + 1);
  await page.locator('#player-close').click();

  await page.locator('[data-media-filter="music"]').click();
  await expect(page.locator('#media-detail')).toBeHidden();
  await expect(page.locator('#media-list')).toBeVisible();

  // 4. 320px mobile bottom navigation fits without horizontal text overflow
  await page.setViewportSize({ width: 320, height: 568 });
  const navOverflows = await page.locator('.main-nav .nav').evaluateAll(buttons =>
    buttons.some(btn => btn.scrollWidth > btn.clientWidth + 1));
  expect(navOverflows).toBe(false);
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) test(`auto-completed downloads refresh catalog availability and stay directly accessible in unified Downloads (${language})`, async ({ page }) => {
  const movie = browseReleases(1)[0], hash = 'a'.repeat(40);
  let titles = [{ catalogId: movie.id, kind: 'movie', state: 'downloading', infoHash: hash }];
  const state = initialState();
  state.Torrents[hash] = { ...state.Torrents.abc, InfoHash: hash };
  delete state.Torrents.abc;
  state.Config.EnableUpload = false;
  state.Config.EnableSeeding = false;
  state.Config.CompletedRetentionHours = 0;
  const f = await fixture(page, {
    language,
    url: '/?view=movies',
    state,
    movies: { movies: [movie], updatedAt: new Date().toISOString() },
    acquisitions: route => route.fulfill({ json: { titles } }),
  });

  await expect(page.locator('#movie-wall .movie-card').first()).toContainText(language === 'zh-CN' ? '正在下载' : 'Downloading');
  titles = [{ catalogId: movie.id, kind: 'movie', state: 'library', storageState: 'staged', itemId: 'item-1' }];
  delete f.state.Torrents[hash];
  await expect(page.locator('#movie-wall .movie-card').first()).toContainText(language === 'zh-CN' ? '待入库' : 'Staged');

  await page.locator('.main-nav [data-view="library"]').click();
  await expect(page.locator('#library-workspace')).toBeVisible();
  await expect(page.locator('#library')).toContainText('song.mp3');
  await page.locator('[data-library-scope="downloading"]').click();
  await expect(page.locator('#library-empty-title')).toHaveText(language === 'zh-CN' ? '当前没有进行中的下载' : 'No active downloads');
  await page.locator('[data-library-scope="completed"]').click();
  await expect(page.locator('#library')).toContainText('song.mp3');

  await page.locator('#settings-button').click();
  await expect(page.locator('#rate-help')).toHaveText(
    language === 'zh-CN'
      ? '限速仅影响 BitTorrent 流量。未开启保留时间或持续做种时，已完成的下载任务会自动结束并保留已下载文件。'
      : 'Limits affect BitTorrent traffic only. Completed download tasks finish automatically while keeping files unless retention or seeding is enabled.',
  );
  expect(f.errors).toEqual([]);
});

test('unified Downloads fuses folder transfers with completed, active, and pending child files', async ({ page }) => {
  const state = initialState();
  state.Torrents.abc.Files.push({ Path: 'films/bonus-trailer.mkv', Size: 500, Downloaded: 0, Percent: 0, Started: true, Ready: false });
  const f = await fixture(page, { state });
  const folder = page.locator('#library .library-entry[data-key="films"][data-hash="abc"]');
  await expect(folder).toBeVisible();
  await expect(folder.locator('progress')).toBeVisible();
  await expect(folder).toContainText('50.0%');

  await page.getByRole('button', { name: 'films', exact: true }).click();
  const completedChild = page.locator('[data-key="films/movie #1.mp4"]');
  const activeChild = page.locator('[data-key="films/unfinished.mkv"]');
  const pendingChild = page.locator('[data-key="films/bonus-trailer.mkv"]');
  await expect(completedChild.getByRole('button', { name: 'Play' })).toBeVisible();
  await expect(activeChild.getByRole('button', { name: 'Stop', exact: true })).toBeVisible();
  await expect(pendingChild).toHaveClass(/library-pending-child/);
  await expect(pendingChild.getByRole('button', { name: 'Stop', exact: true })).toBeVisible();
  expect(f.errors).toEqual([]);
});

test('cancelling unfinished downloads supports both keeping incomplete leftovers and purging unshared files', async ({ page }) => {
  let incompletePaths = new Set();
  const state = initialState();
  state.Capabilities = { ...state.Capabilities, Library: true };
  state.Downloads = null;
  let diskItems = [
    { Name: 'Partial.Show.S01', Path: 'Partial.Show.S01', Directory: true, Ready: false, Incomplete: false, Size: 800 },
    { Name: 'song.mp3', Path: 'song.mp3', Ready: true, Size: 2000 },
  ];
  state.Torrents = {
    keepme: {
      InfoHash: 'keepme',
      Name: 'Partial.Show.S01',
      RootPath: 'Partial.Show.S01',
      Loaded: true,
      Started: true,
      Downloaded: 400,
      Size: 1000,
      Percent: 40,
      Status: 'downloading',
      Files: [{ Path: 'Partial.Show.S01/E01.mkv', Size: 1000, Downloaded: 400, Percent: 40, Started: true, Ready: false }],
    },
  };
  const f = await fixture(page, {
    state,
    library: (route, url) => {
      const status = url.searchParams.get('status') || '';
      const all = diskItems.map(item => ({
        ...item,
        Incomplete: incompletePaths.has(item.Path),
        Ready: !incompletePaths.has(item.Path) && !state.Torrents.keepme,
      }));
      const items = status === 'incomplete'
        ? all.filter(item => item.Incomplete)
        : status === 'completed'
          ? all.filter(item => item.Ready && !item.Incomplete)
          : all;
      return route.fulfill({
        json: {
          path: '',
          items,
          total: items.length,
          summary: {
            completed: all.filter(item => item.Ready && !item.Incomplete).length,
            incomplete: all.filter(item => item.Incomplete).length,
          },
        },
      });
    },
    mutation: (route, url, s) => {
      if (url.pathname === '/api/torrent') {
        const body = route.request().postData();
        const [action, hash] = body.split(':');
        delete s.Torrents[hash];
        if (action === 'delete') {
          incompletePaths.add('Partial.Show.S01');
        } else if (action === 'purge') {
          incompletePaths.delete('Partial.Show.S01');
          diskItems = diskItems.filter(item => item.Path !== 'Partial.Show.S01');
        }
      }
      return route.fulfill({ body: 'OK' });
    },
  });

  const fusedRow = page.locator('#library .library-entry[data-key="Partial.Show.S01"][data-hash="keepme"]');
  await expect(fusedRow).toBeVisible();
  await fusedRow.locator('[data-action="torrent-delete"]').click();
  await expect(page.locator('#confirm-dialog')).toBeVisible();
  await expect(page.locator('#confirm-delete')).toHaveText('Cancel & delete files');
  await expect(page.locator('#confirm-secondary')).toHaveText('Keep incomplete files');

  await page.locator('#confirm-secondary').click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/torrent' && call.body === 'delete:keepme')).toBe(true);
  await expect(page.locator('[data-library-scope="incomplete"]')).toContainText('1');
  await page.locator('[data-library-scope="incomplete"]').click();
  await expect(page.locator('#library .library-entry[data-key="Partial.Show.S01"]')).toContainText('Incomplete');
  await expect(page.locator('#library')).not.toContainText('song.mp3');

  // Re-add and choose Cancel & delete files -> purge:<hash>
  await page.locator('[data-library-scope="all"]').click();
  f.state.Torrents.keepme = {
    InfoHash: 'keepme',
    Name: 'Partial.Show.S01',
    RootPath: 'Partial.Show.S01',
    Loaded: true,
    Started: true,
    Downloaded: 400,
    Size: 1000,
    Percent: 40,
    Status: 'downloading',
    Files: [{ Path: 'Partial.Show.S01/E01.mkv', Size: 1000, Downloaded: 400, Percent: 40, Started: true, Ready: false }],
  };
  await expect(fusedRow).toBeVisible();
  await fusedRow.locator('[data-action="torrent-delete"]').click();
  await page.locator('#confirm-delete').click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/torrent' && call.body === 'purge:keepme')).toBe(true);
  await expect(page.locator('#library .library-entry[data-key="Partial.Show.S01"]')).toHaveCount(0);
  await expect(page.locator('#library .library-entry[data-key="song.mp3"]')).toBeVisible();
  expect(f.errors).toEqual([]);
});

test('seeding scope isolates active shares and Stop seeding keeps completed files in place', async ({ page }) => {
  const state = initialState();
  state.Config.EnableSeeding = true;
  state.Torrents = {
    seed1: {
      InfoHash: 'seed1',
      Name: 'song.mp3',
      RootPath: 'song.mp3',
      Loaded: true,
      Started: true,
      Ready: true,
      SelectedReady: true,
      Downloaded: 2000,
      Size: 2000,
      Uploaded: 4096,
      UploadRate: 512,
      Percent: 100,
      Status: 'seeding',
      Files: [{ Path: 'song.mp3', Size: 2000, Downloaded: 2000, Percent: 100, Started: false, Ready: true }],
    },
  };
  const f = await fixture(page, {
    state,
    mutation: (route, url, s) => {
      if (url.pathname === '/api/torrent') {
        const [action, hash] = route.request().postData().split(':');
        if (action === 'delete') delete s.Torrents[hash];
      }
      return route.fulfill({ body: 'OK' });
    },
  });

  await page.locator('[data-library-scope="seeding"]').click();
  const seedRow = page.locator('#library .library-entry[data-key="song.mp3"][data-hash="seed1"]');
  await expect(seedRow).toBeVisible();
  await expect(page.locator('#library .library-entry[data-key="films"]')).toHaveCount(0);
  await seedRow.getByRole('button', { name: 'Stop seeding', exact: true }).click();
  await expect(page.locator('#confirm-delete')).toHaveText('Stop seeding');
  await expect(page.locator('#confirm-secondary')).toBeHidden();
  await page.locator('#confirm-delete').click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/torrent' && call.body === 'delete:seed1')).toBe(true);
  await expect(page.locator('#library-empty')).toBeVisible();
  await page.locator('[data-library-scope="completed"]').click();
  await expect(page.locator('#library .library-entry[data-key="song.mp3"]')).toBeVisible();
  expect(f.errors).toEqual([]);
});

test('pasting a magnet link anywhere in Downloads adds the transfer unless typing in an input', async ({ page }) => {
  const magnet = 'magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=GlobalPaste';
  const f = await fixture(page);
  await page.locator('#library-filter').focus();
  await page.evaluate(text => {
    const dt = new DataTransfer();
    dt.setData('text/plain', text);
    document.activeElement.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
  }, magnet);
  expect(f.calls.filter(call => call.path === '/api/magnet')).toHaveLength(0);

  await page.locator('#library-heading-title').click();
  await page.evaluate(text => {
    const dt = new DataTransfer();
    dt.setData('text/plain', text);
    document.body.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
  }, magnet);
  await expect.poll(() => f.calls.filter(call => call.path === '/api/magnet' && call.body === magnet).length).toBe(1);
  expect(f.errors).toEqual([]);
});

test('expanded downloading folder keeps desktop columns aligned, sorts pending episodes naturally, and plays finished episodes directly', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const state = initialState();
  state.Capabilities = { ...state.Capabilities, Library: true };
  state.Downloads = null;
  state.Torrents = {
    landman1: {
      InfoHash: 'landman1',
      Name: 'Landman.S02',
      RootPath: 'Landman.S02',
      Loaded: true,
      Started: true,
      Downloaded: 2000,
      Size: 3000,
      Percent: 66.7,
      DownloadRate: 1024,
      Status: 'downloading',
      Files: [
        { Path: 'Landman.S02/Landman.S02E01.mp4', Size: 1000, Downloaded: 1000, Percent: 100, Started: true, Ready: true },
        { Path: 'Landman.S02/Landman.S02E02.mp4', Size: 1000, Downloaded: 0, Percent: 0, Started: true, Ready: false },
        { Path: 'Landman.S02/Landman.S02E10.mp4', Size: 1000, Downloaded: 1000, Percent: 100, Started: true, Ready: true },
      ],
    },
  };
  const pages = {
    '': [{ Name: 'Landman.S02', Path: 'Landman.S02', Directory: true, Size: 2000, Ready: false }],
    'Landman.S02': [
      {
        Name: 'Landman.S02E01.mp4', Path: 'Landman.S02/Landman.S02E01.mp4', Directory: false, Size: 1000, Ready: true,
        Review: { ID: 'ep1', Decision: 'pending', State: 'ready' },
      },
      {
        Name: 'Landman.S02E10.mp4', Path: 'Landman.S02/Landman.S02E10.mp4', Directory: false, Size: 1000, Ready: true,
        Review: { ID: 'ep10', Decision: 'pending', State: 'ready' },
      },
    ],
  };
  const f = await fixture(page, {
    state,
    library: (route, url) => {
      const path = url.searchParams.get('path') || '';
      const items = pages[path] || [];
      return route.fulfill({ json: { path, items, total: items.length, summary: { total: 1, completed: 0, incomplete: 0 } } });
    },
  });

  await page.locator('#library .library-entry[data-key="Landman.S02"] .library-folder-toggle').click();
  const childNames = page.locator('#library .library-children .row-title');
  await expect(childNames).toHaveText(['Landman.S02E01.mp4', 'Landman.S02E02.mp4', 'Landman.S02E10.mp4']);
  await expect(page.locator('#library .library-children')).not.toContainText('Ready to import');

  const columns = await page.evaluate(() => {
    const header = [...document.querySelectorAll('.library-columns > span')].map(el => el.getBoundingClientRect().x);
    const rows = [...document.querySelectorAll('#library .library-row')].map(row => {
      const cells = ['.library-name', '.library-modified', '.library-kind', '.library-size']
        .map(sel => row.querySelector(sel)?.getBoundingClientRect().x ?? -1);
      return cells;
    });
    return { header, rows };
  });
  for (const row of columns.rows) {
    for (let i = 0; i < 4; i++) {
      expect(Math.abs(row[i] - columns.header[i])).toBeLessThanOrEqual(1.5);
    }
  }
  expect(f.errors).toEqual([]);
});

test('player prioritizes Chinese subtitles, loads sidecars and ASS files, and fetches online subtitles', async ({ page }) => {
  const f = await keyboardPlayer(page, {
    media: true,
    mediaInfo: route => route.fulfill({
      json: {
        duration: 60,
        streams: [
          { index: 0, type: 'video', codec: 'hevc' },
          { index: 1, type: 'audio', codec: 'truehd', language: 'eng', channels: 8, channelLayout: '7.1' },
          { index: 2, type: 'audio', codec: 'eac3', language: 'chi', title: '国语配音', channels: 6 },
          { index: 3, type: 'subtitle', codec: 'subrip', language: 'eng', browserCaptions: true },
          { index: 4, type: 'subtitle', codec: 'ass', language: 'chs', title: '简繁双语', browserCaptions: true },
        ],
        sidecars: [
          { id: 'Subs/Film.chs.srt', label: 'Film.chs.srt', language: 'chs', format: 'srt' },
        ],
      },
    }),
    sidecar: route => route.fulfill({
      contentType: 'text/vtt',
      body: 'WEBVTT\n\n00:00:00.000 --> 00:01:00.000\n外挂简中字幕测试\n',
    }),
    subtitleSearch: route => route.fulfill({
      json: {
        query: 'keyboard',
        results: [
          { id: 'os-zh-1', name: 'Keyboard.2026.2160p.WEB-DL.简繁双语.ass', language: 'Simplified Chinese', langCode: 'zh-cn', format: 'ass', downloads: 1280, hashMatched: true },
        ],
      },
    }),
    subtitleDownload: route => route.fulfill({
      contentType: 'text/vtt',
      body: 'WEBVTT\n\n00:00:00.000 --> 00:01:00.000\n在线匹配双语字幕\n',
    }),
  });

  // Audio channel layout labels appear cleanly
  await expect(page.locator('#player-audio')).toContainText('English · Dolby TrueHD · 7.1');
  await expect(page.locator('#player-audio')).toContainText('Dolby Digital Plus · 5.1');

  // Chinese embedded subtitle sorts ahead of English embedded subtitle, and sidecar is available
  const subtitleValues = await page.locator('#player-subtitle option').evaluateAll(opts => opts.map(opt => opt.value));
  expect(subtitleValues).toEqual(['', 'sidecar:Subs/Film.chs.srt', '4', '3']);

  // Select sidecar subtitle -> renders in browser without conversion
  await page.getByLabel('Subtitles', { exact: true }).selectOption('sidecar:Subs/Film.chs.srt');
  await expect(page.locator('#video .vjs-text-track-display')).toContainText('外挂简中字幕测试');

  // Upload local .ass subtitle -> converts to WebVTT in browser
  const assSample = `[Script Info]\nTitle: Local ASS\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:00.00,0:01:00.00,Default,,0,0,0,,{\\b1}本地ASS特效清理字幕\n`;
  await page.locator('#player-caption-upload').setInputFiles({
    name: 'bilingual.ass',
    mimeType: 'text/plain',
    buffer: Buffer.from(assSample),
  });
  await expect(page.locator('#video .vjs-text-track-display')).toContainText('本地ASS特效清理字幕');

  // Open online subtitle search overlay via Settings -> Subtitles, verify hash match badge, 1-click load
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-studio-tab-subtitles').click();
  await page.locator('#player-online-subtitles-toggle').click();
  await expect(page.locator('#player-online-subtitles')).toBeVisible();
  await expect(page.locator('#player-online-subtitles')).toContainText('Exact file match');
  await page.locator('#player-online-subtitles-results button').first().click();
  await expect(page.locator('#player-online-subtitles')).toBeHidden();
  await expect(page.locator('#video .vjs-text-track-display')).toContainText('在线匹配双语字幕');
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});

test('movie detail dialog displays release quality/subtitle/CAM badges and persists watchlist auto-upgrade toggle', async ({ page }) => {
  const watched = new Map();
  const f = await fixture(page, {
    url: '/?view=movies',
    movies: {
      movies: [{
        id: 'tt9988776', kind: 'movie', name: 'Project Hail Mary', year: 2026, rating: 8.6, runtime: 156,
        genres: ['Sci-Fi', 'Adventure'], published: new Date().toISOString(),
        summary: 'An astronaut wakes up alone on a spacecraft.',
        poster: '/api/movies/poster?id=tt9988776&kind=movie',
        sources: ['YTS', 'TheRARBG'], searchQuery: 'Project Hail Mary 2026', variants: 2,
      }],
      updatedAt: new Date().toISOString(),
    },
    catalogDownloads: {
      downloads: [
        {
          name: 'Project.Hail.Mary.2026.2160p.UHD.BluRay.REMUX.DV.HDR.TrueHD.7.1.Atmos.HEVC-GRP.简繁中字',
          provider: 'TheRARBG',
          magnet: `magnet:?xt=urn:btih:${'d'.repeat(40)}`,
          quality: '2160p',
          type: 'REMUX',
          codec: 'HEVC',
          hdr: 'DV · HDR',
          audio: 'TrueHD Atmos',
          subtitles: '简繁中字',
          size: 42949672960,
          seeders: 128,
        },
        {
          name: 'Project.Hail.Mary.2026.1080p.HDCAM',
          provider: 'Knaben',
          magnet: `magnet:?xt=urn:btih:${'e'.repeat(40)}`,
          quality: '1080p',
          type: 'CAM',
          cam: true,
          size: 2147483648,
          seeders: 15,
        },
      ],
      searchQuery: 'Project Hail Mary 2026',
    },
    watchlist: (route, url, req) => {
      if (req.method() === 'GET') return route.fulfill({ json: { items: [...watched.values()] } });
      if (req.method() === 'DELETE') {
        watched.delete(url.searchParams.get('id'));
        return route.fulfill({ status: 204, body: '' });
      }
      const body = JSON.parse(req.postData() || '{}');
      const saved = { id: `${body.kind}:${body.catalogId}`, ...body, status: 'watching' };
      watched.set(saved.id, saved);
      return route.fulfill({ json: saved });
    },
  });

  await page.locator('.movie-card').first().getByRole('button').click();
  const dialog = page.getByRole('dialog', { name: 'Project Hail Mary' });
  await expect(dialog).toBeVisible();
  await expect(dialog.locator('.movie-release-badge-sub')).toContainText('简繁中字');
  await expect(dialog.locator('.movie-release-badge-hdr').first()).toContainText('DV · HDR');
  await expect(dialog.locator('.movie-release-badge-cam')).toContainText('CAM / Telesync');

  await dialog.getByRole('combobox', { name: /Minimum quality/ }).click();
  await page.getByRole('option', { name: '4K (2160p)' }).click();
  await dialog.getByRole('button', { name: 'Watch & auto-upgrade', exact: true }).click();
  await expect(dialog).toContainText('Watching');
  expect(watched.get('movie:tt9988776')?.minQuality).toBe('2160p');

  await dialog.getByRole('button', { name: 'Remove watchlist', exact: true }).click();
  await expect(dialog.getByRole('button', { name: 'Watch & auto-upgrade', exact: true })).toBeVisible();
  expect(watched.size).toBe(0);
  expect(f.errors).toEqual([]);
});

test('video player studio renders cinema tech badges, adaptive quality, aspect/picture presets, subtitle sync/style, and MKV chapters', async ({ page }) => {
  let lastPrepareBody = null;
  const f = await keyboardPlayer(page, {
    media: true,
    mediaInfo: route => route.fulfill({
      json: {
        duration: 120,
        width: 3840,
        height: 2160,
        frameRate: 23.976,
        hdr: 'HDR10',
        streams: [
          { index: 0, type: 'video', codec: 'hevc', width: 3840, height: 2160, hdr: 'HDR10' },
          { index: 1, type: 'audio', codec: 'truehd', language: 'eng', channels: 8, channelLayout: '7.1' },
          { index: 2, type: 'subtitle', codec: 'subrip', language: 'chs', title: '简体中字', browserCaptions: true },
        ],
        chapters: [
          { start: 0, end: 25, title: 'Opening Credits', kind: 'intro' },
          { start: 25, end: 120, title: 'Act I: Arrival', kind: 'scene' },
        ],
      },
    }),
  });
  await page.route('**/api/media/prepare', async route => {
    lastPrepareBody = JSON.parse(route.request().postData() || '{}');
    return route.fulfill({ json: { id: 'job1', status: 'starting', url: '/media/job1/index.m3u8' } });
  });

  // Consumer-clean cinema badges render 4K, HDR10, 7.1 without raw codec jargon
  await expect(page.locator('#player-badges')).toBeVisible();
  await expect(page.locator('#player-badges')).toContainText('4K');
  await expect(page.locator('#player-badges')).toContainText('HDR10');
  await expect(page.locator('#player-badges')).toContainText('7.1');
  await expect(page.locator('#player-badges')).not.toContainText('HEVC');
  await expect(page.locator('#player-badges')).not.toContainText('TRUEHD');

  // Skip intro prompt appears during Opening Credits chapter (0..25s)
  await expect(page.locator('#player-skip-chapter')).toBeVisible();
  await expect(page.locator('#player-skip-chapter')).toContainText('Skip intro');

  // Open Playback & Subtitle Studio
  await page.locator('#player-studio-toggle').click();
  const studio = page.locator('#player-studio');
  await expect(studio).toBeVisible();
  await expect(page.locator('#player-studio-tab-chapters')).toBeVisible();

  // Aspect & Picture presets apply directly to #video dataset
  await studio.locator('[data-aspect="cover"]').click();
  await expect(page.locator('#video')).toHaveAttribute('data-aspect', 'cover');
  await studio.locator('[data-picture="warm"]').click();
  await expect(page.locator('#video')).toHaveAttribute('data-picture', 'warm');

  // Switch quality to 720p -> triggers /api/media/prepare with maxHeight: 720
  await studio.locator('[data-quality="720"]').click();
  await expect.poll(() => lastPrepareBody?.maxHeight).toBe(720);

  // Subtitles tab: live timing sync & style customization
  await page.locator('#player-studio-tab-subtitles').click();
  await expect(page.locator('#player-studio-panel-subtitles')).toBeVisible();
  await studio.locator('[data-sub-offset="0.5"]').click();
  await expect(page.locator('#player-sub-offset-value')).toHaveText('+0.5s');
  await studio.locator('[data-sub-size="large"]').click();
  await studio.locator('[data-sub-bg="yellow"]').click();

  // Chapters tab lists chapters cleanly
  await page.locator('#player-studio-tab-chapters').click();
  await expect(page.locator('#player-chapters-list')).toContainText('Opening Credits');
  await expect(page.locator('#player-chapters-list')).toContainText('Act I: Arrival');
  expect(f.errors).toEqual([]);
});

test('tabbed settings configure API keys, Jackett-free custom HTML magnet indexers, and playback automation', async ({ page }) => {
  let stateData = {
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
    ],
    customIndexers: [],
  };
  const f = await fixture(page, {
    media: true,
    integrations: (route, _url, req) => {
      if (req.method() === 'POST') {
        const patch = JSON.parse(req.postData() || '{}');
        if (typeof patch.tmdbApiKey === 'string') {
          stateData = { ...stateData, tmdb: { configured: !!patch.tmdbApiKey, preview: 'abcd…1234', source: patch.tmdbApiKey ? 'saved' : 'none' } };
        }
        if (patch.upsertCustomIndexer) {
          const item = { id: patch.upsertCustomIndexer.id || 'custom-bt4g', ...patch.upsertCustomIndexer };
          stateData = { ...stateData, customIndexers: [...stateData.customIndexers.filter(x => x.id !== item.id), item] };
        }
        if (patch.deleteCustomIndexerId) {
          stateData = { ...stateData, customIndexers: stateData.customIndexers.filter(x => x.id !== patch.deleteCustomIndexerId) };
        }
        if (typeof patch.preferHardwareAccel === 'boolean') {
          stateData = { ...stateData, preferHardwareAccel: patch.preferHardwareAccel };
        }
      }
      return route.fulfill({ json: stateData });
    },
  });

  await page.locator('#settings-button').click();
  await expect(page.locator('#settings-tabs')).toBeVisible();

  // Tab 2: API keys & metadata
  await page.locator('#settings-tabs [data-settings-tab="providers"]').click();
  await expect(page.locator('#settings-integrations-root')).toBeVisible();
  await page.locator('[data-provider-card="tmdb"] input[type="password"]').fill('tmdb_secret_123456');
  await page.locator('#settings-integrations-root').getByRole('button', { name: 'Save settings', exact: true }).click();
  await expect(page.locator('[data-provider-card="tmdb"]')).toContainText('Saved key');

  // Tab 3: Jackett-free custom HTML magnet scraper
  await page.locator('#settings-tabs [data-settings-tab="indexers"]').click();
  await page.getByLabel('Indexer name').fill('BT4G Magnet Mirror');
  await page.getByLabel('Search or feed URL').fill('https://bt4gprx.com/search?q={q}');
  await page.getByRole('button', { name: 'Test URL', exact: true }).click();
  await expect(page.locator('#settings-integrations-root')).toContainText('Verified');
  await page.getByRole('button', { name: 'Add custom indexer', exact: true }).click();
  await expect(page.locator('[data-custom-indexer]')).toContainText('BT4G Magnet Mirror');

  // Tab 4: Playback & automation (plain-language status without raw encoder names)
  await page.locator('#settings-tabs [data-settings-tab="playback"]').click();
  await expect(page.locator('[data-settings-playback="true"]')).toContainText('Hardware accelerated');
  await expect(page.locator('[data-settings-playback="true"]')).not.toContainText('NVENC');
  await page.locator('input[name="preferHardwareAccel"]').click();
  await expect(page.locator('[data-settings-playback="true"]')).toContainText('Hardware acceleration preference saved.');
  expect(f.errors).toEqual([]);
});

test('watchlist tab renders tracked titles and media library displays cross-device Continue watching shelf', async ({ page }) => {
  const watched = new Map([
    ['movie:tt9988776', {
      id: 'movie:tt9988776',
      kind: 'movie',
      catalogId: 'tt9988776',
      name: 'Project Hail Mary',
      year: 2026,
      poster: '/api/movies/poster?id=tt9988776&kind=movie',
      minQuality: '2160p',
      preferChineseSub: true,
      status: 'watching',
    }],
  ]);
  const history = [
    {
      key: 'm1',
      itemId: 'm1',
      path: 'Movies/Dune.Part.Two.2024.mp4',
      title: 'Dune: Part Two',
      position: 1800,
      duration: 3600,
      updatedAt: new Date().toISOString(),
    },
  ];
  const f = await fixture(page, {
    url: '/?view=movies',
    media: true,
    watchlist: (route, url, req) => {
      if (req.method() === 'GET') return route.fulfill({ json: { items: [...watched.values()] } });
      if (req.method() === 'DELETE') {
        watched.delete(url.searchParams.get('id'));
        return route.fulfill({ status: 204, body: '' });
      }
      return route.fulfill({ json: {} });
    },
    watchHistory: (route, url, req) => {
      if (req.method() === 'DELETE') {
        const key = url.searchParams.get('key');
        const idx = history.findIndex(entry => entry.key === key);
        if (idx >= 0) history.splice(idx, 1);
        return route.fulfill({ status: 204, body: '' });
      }
      return route.fulfill({ json: { items: history } });
    },
    mediaLibrary: (route, url) => route.fulfill({
      json: url.pathname === '/api/media-library' ? {
        items: [{
          id: 'm1',
          fileName: 'Dune.Part.Two.2024.mp4',
          relativePath: 'Movies/Dune.Part.Two.2024.mp4',
          contentURL: '/api/media-library/m1/file',
          fileSize: 4096,
          modifiedAt: new Date().toISOString(),
          contentState: 'ready',
          mediaType: 'video',
          decision: 'keep',
          deleteState: 'active',
          importState: 'stored',
          locationId: 'loc1',
          locationName: 'Cinema Vault',
          organization: { category: 'movie', title: 'Dune: Part Two', year: 2024 },
          previewCount: 0,
          previewState: 'ready',
        }],
      } : { status: 'ready', images: [] },
    }),
  });

  // Switch to Watchlist tab in Movies & TV
  await page.locator('#movies-kind-watchlist').click();
  await expect(page.locator('.watchlist-card')).toContainText('Project Hail Mary');
  await page.locator('.watchlist-card-remove').click();
  await expect(page.locator('#movies-empty-title')).toHaveText('Your watchlist is empty');

  // Switch to Media Library -> Continue watching lives compactly in the filter bar (0 extra vertical height)
  await page.getByRole('button', { name: 'Media library', exact: true }).click();
  await expect(page.locator('#media-continue-watching')).toHaveCount(0);
  await expect(page.locator('#media-filter-continue')).toBeVisible();
  await expect(page.locator('#media-filter-continue-count')).toHaveText('1');
  await page.locator('#media-filter-continue').click();
  await expect(page.locator('#media-list .media-list-card')).toHaveCount(1);
  await expect(page.locator('#media-list .media-list-card')).toContainText('Dune: Part Two');
  await expect(page.locator('#media-list .media-card-progress')).toBeVisible();
  await page.locator('#media-list .media-list-card').first().click();
  await page.locator('#media-actions-toggle').click();
  await page.locator('[data-media-action="dismiss-continue"]').click();
  await expect(page.locator('#media-filter-continue')).toBeHidden();
  expect(f.errors).toEqual([]);
});

test('client-first player handles native audioTracks, Web Audio DSP, dual subtitles, GB18030 SRT, cue search, GPU geometry, bookmarks, and hold 2x without server transcoding', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const f = await keyboardPlayer(page, {
    media: true,
    mediaInfo: route => route.fulfill({
      json: {
        duration: 60,
        streams: [
          { index: 0, type: 'video', codec: 'h264', width: 1920, height: 1080, frameRate: 24 },
          { index: 1, type: 'audio', codec: 'aac', language: 'eng', channels: 2 },
          { index: 2, type: 'audio', codec: 'aac', language: 'zho', title: '国语', channels: 2 },
          { index: 3, type: 'subtitle', codec: 'subrip', language: 'eng', browserCaptions: true },
        ],
        sidecars: [
          { id: 'keyboard.zh.srt', label: '简体中文', language: 'zh' },
        ],
      },
    }),
    subtitles: route => route.fulfill({
      contentType: 'text/vtt',
      body: 'WEBVTT\n\n00:00:00.000 --> 00:00:25.000\nWelcome aboard the Odyssey\n\n00:00:26.000 --> 00:00:55.000\nEngage hyperdrive now\n',
    }),
  });
  await page.route('**/api/media/sidecar**', route => route.fulfill({
    contentType: 'text/vtt',
    body: 'WEBVTT\n\n00:00:00.000 --> 00:00:25.000\n欢迎登上奥德赛号\n\n00:00:26.000 --> 00:00:55.000\n立即启动超空间引擎\n',
  }));

  // 1. Client-side native audioTracks switching executes in 0ms without calling /api/media/prepare
  await mediaTech(page).evaluate(video => {
    const fakeTracks = [
      { id: '0', language: 'eng', enabled: true },
      { id: '1', language: 'zho', enabled: false },
    ];
    Object.defineProperty(video, 'audioTracks', { configurable: true, value: fakeTracks });
  });
  await expect(page.getByLabel('Audio track', { exact: true })).toBeEnabled();
  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  expect(await mediaTech(page).evaluate(video => [video.audioTracks[0].enabled, video.audioTracks[1].enabled])).toEqual([false, true]);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);

  // 2. Client-side Dual Subtitles + Live Cue Search + GB18030 local SRT decoding
  await page.getByLabel('Subtitles', { exact: true }).selectOption('sidecar:keyboard.zh.srt');
  await expect(page.locator('#video .vjs-text-track-display')).toContainText('欢迎登上奥德赛号');

  await page.locator('#player-studio-toggle').click();
  const studio = page.locator('#player-studio');
  await page.locator('#player-studio-tab-subtitles').click();
  await page.getByLabel('Secondary subtitle (bilingual)', { exact: true }).selectOption('3');
  await expect(page.locator('#player-secondary-captions')).toBeVisible();
  await expect(page.locator('#player-secondary-captions')).toContainText('Welcome aboard the Odyssey');

  // Cue search filters lines and jumps directly on click
  await expect(page.locator('#player-cue-browser')).toBeVisible();
  await page.locator('#player-cue-search').fill('超空间');
  await expect(page.locator('#player-cue-list button')).toHaveCount(1);
  await page.locator('#player-cue-list button').first().click();
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentTime)).toBeGreaterThanOrEqual(25.5);
  await expect(page.locator('#player-secondary-captions')).toContainText('Engage hyperdrive now');

  // Upload GB18030-encoded Chinese .srt file -> decoded purely in browser without garbling
  // "你好世界" in GB18030: C4 E3 BA C3 CA C0 BD E7
  const gbkSrt = Buffer.concat([
    Buffer.from('1\r\n00:00:00,000 --> 00:00:59,000\r\n', 'ascii'),
    Buffer.from([0xc4, 0xe3, 0xba, 0xc3, 0xca, 0xc0, 0xbd, 0xe7]),
    Buffer.from('\r\n\r\n', 'ascii'),
  ]);
  await page.locator('#player-caption-upload').setInputFiles({
    name: 'gbk-chinese.srt',
    mimeType: 'application/x-subrip',
    buffer: gbkSrt,
  });
  await expect(page.locator('#video .vjs-text-track-display')).toContainText('你好世界');

  // 3. Client Web Audio DSP tab (Volume boost, Sound mode, Channel routing, Audio lip-sync delay)
  await page.locator('#player-studio-tab-audio').click();
  await expect(page.locator('#player-studio-panel-audio')).toBeVisible();
  await studio.locator('[data-audio-boost="200"]').click();
  await expect(studio.locator('[data-audio-boost="200"]')).toHaveAttribute('aria-pressed', 'true');
  await studio.locator('[data-audio-preset="dialogue"]').click();
  await expect(studio.locator('[data-audio-preset="dialogue"]')).toHaveAttribute('aria-pressed', 'true');
  await studio.locator('[data-audio-channel="mono"]').click();
  await expect(studio.locator('[data-audio-channel="mono"]')).toHaveAttribute('aria-pressed', 'true');
  await studio.locator('[data-audio-delay="0.25"]').click();
  await expect(page.locator('#player-audio-delay-value')).toHaveText('+0.25s');

  // 4. Client GPU video engine toggles (Clarity boost, Smooth gradients, HDR balance, Detail upscale), geometry, sliders, Sleep timer, and End mode
  await page.locator('#player-studio-tab-stream').click();
  await expect(page.locator('#player-sharpen-filter')).toHaveCount(0);
  await expect(page.locator('#player-telemetry')).toHaveCount(0);
  await studio.locator('[data-aspect="21:9"]').click();
  await expect(page.locator('#video')).toHaveAttribute('data-aspect', '21:9');
  await page.locator('#player-advanced-picture summary').click();
  await page.locator('#player-rotate').click();
  await page.locator('#player-mirror').click();
  await studio.locator('[data-zoom="1.25"]').click();
  await page.locator('#player-sharpen').click();
  await page.locator('#player-deband').click();
  await page.locator('#player-hdr-tonemap').click();
  await page.locator('#player-super-res').click();
  for (const id of ['#player-sharpen', '#player-deband', '#player-hdr-tonemap', '#player-super-res']) {
    await expect(page.locator(id)).toHaveAttribute('aria-pressed', 'true');
  }
  await page.locator('#player-brightness').fill('115');
  await page.locator('#player-brightness').dispatchEvent('input');
  await expect(page.locator('#video')).toHaveAttribute('data-custom-filter', 'true');
  const videoVars = await page.locator('#video').evaluate(el => ({
    filter: el.style.getPropertyValue('--player-video-filter'),
    transform: el.style.getPropertyValue('--player-video-transform'),
  }));
  expect(videoVars.filter).toContain('brightness(1.15)');
  expect(videoVars.filter).not.toContain('player-sharpen-filter');
  expect(videoVars.transform).toContain('rotate(90deg)');
  await studio.locator('[data-sleep="end"]').click();
  await expect(page.locator('#player-sleep-status')).toHaveText('End of video');
  await studio.locator('[data-end-mode="loop"]').click();
  await page.locator('#player-studio-close').click();

  // 5. Keyboard shortcuts: B adds bookmark, > increases speed, and long-press holds 2.0x speed
  await page.locator('#video').focus();
  await page.keyboard.press('b');
  await expect.poll(() => page.locator('#player-chapter-ticks .player-bookmark-tick').count()).toBe(1);
  await page.keyboard.press('>');
  expect(await mediaTech(page).evaluate(v => v.playbackRate)).toBe(1.25);

  await mediaTech(page).evaluate(v => v.play());
  await expect.poll(() => mediaTech(page).evaluate(v => v.paused)).toBe(false);
  const videoBox = await page.locator('#video').boundingBox();
  await page.mouse.move(videoBox.x + videoBox.width / 2, videoBox.y + videoBox.height / 3);
  await page.mouse.down();
  await expect.poll(() => mediaTech(page).evaluate(v => v.playbackRate), { timeout: 2000 }).toBe(2);
  await expect(page.locator('#player-hud')).toHaveText('2.0× Hold speed');
  await page.mouse.up();
  await expect.poll(() => mediaTech(page).evaluate(v => v.playbackRate)).toBe(1.25);
  expect(await mediaTech(page).evaluate(v => v.paused)).toBe(false);

  // Zero server transcode jobs were needed for the entire cinema session!
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});

test('browser HEVC capability negotiation reports 8-bit/10-bit MSE support, surfaces live GPU capabilities in Settings, and auto-enables client HDR tone-map on SDR displays', async ({ page }) => {
  await page.addInitScript(() => {
    window.MediaSource = window.MediaSource || function () {};
    window.MediaSource.isTypeSupported = mime => {
      if (mime.includes('hvc1.1.6') || mime.includes('hev1.1.6')) return true;
      if (mime.includes('hvc1.2.4') || mime.includes('hev1.2.4')) return false;
      if (mime.includes('av01')) return true;
      return false;
    };
  });

  let prepareBody = null;
  const f = await keyboardPlayer(page, {
    media: true,
    mediaInfo: route => route.fulfill({
      json: {
        duration: 60,
        streams: [
          { index: 0, type: 'video', codec: 'hevc', width: 3840, height: 2160, frameRate: 23.976, hdr: 'HDR10' },
          { index: 1, type: 'audio', codec: 'eac3', language: 'eng', channels: 6 },
          { index: 2, type: 'audio', codec: 'dts', language: 'zho', channels: 6 },
        ],
      },
    }),
  });
  await page.route('**/api/media/prepare', async route => {
    prepareBody = JSON.parse(route.request().postData() || '{}');
    await route.fulfill({
      json: {
        id: 'hevc-job-1',
        status: 'complete',
        url: '/files/keyboard.mp4',
        directVideo: true,
        videoCodec: 'hevc',
      },
    });
  });
  await page.route('**/api/media/jobs/hevc-job-1', route => route.fulfill({ status: 204, body: '' }));
  await page.route('**/api/integrations', route => route.fulfill({
    json: {
      tmdb: { configured: false, source: 'none', preview: '' },
      omdb: { configured: false, source: 'none', preview: '' },
      openSubtitles: { configured: false, source: 'none', preview: '' },
      openSubtitlesUserAgent: 'CloudTorrent v1.0',
      builtinIndexers: [],
      customIndexers: [],
      autoImportCatalog: false,
      autoFetchSubtitles: false,
      preferDirectStream: true,
      preferHardwareAccel: true,
      hardwareEncoder: 'h264_nvenc',
    },
  }));

  // Simulate real decoded 4K HDR10 video frame arriving on SDR display -> client GPU HDR tone-map auto-activates
  await mediaTech(page).evaluate(video => {
    Object.defineProperty(video, 'videoWidth', { configurable: true, value: 3840 });
    Object.defineProperty(video, 'videoHeight', { configurable: true, value: 2160 });
    video.dispatchEvent(new Event('loadeddata'));
  });
  await expect(page.locator('#player-hdr-tonemap')).toHaveAttribute('aria-pressed', 'true');
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);

  // Selecting an EAC3/DTS audio track triggers fMP4 auto-remux with allowHevc=true, allowHevc10=false, allowAv1=true
  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  await expect.poll(() => prepareBody).not.toBeNull();
  expect(prepareBody).toMatchObject({
    mode: 'auto',
    audio: 2,
    allowHevc: true,
    allowHevc10: false,
    allowAv1: true,
  });

  // Check Settings -> Playback & automation surfaces plain-language capability summary without raw codec jargon
  await page.locator('#player-close').click();
  await page.locator('#settings-button').click();
  await page.locator('#settings-tabs [data-settings-tab="playback"]').click();
  const playbackCard = page.locator('[data-settings-playback="true"]');
  await expect(playbackCard).toContainText('Original playback');
  await expect(playbackCard).toContainText('4K & HDR ready');
  await expect(playbackCard).toContainText('Compatible fallback');
  await expect(playbackCard).toContainText('Enhancements');
  await expect(playbackCard).not.toContainText('Browser HEVC (H.265) decode');
  expect(f.errors).toEqual([]);
});

test('mkv seek/resume avoids false silent-audio remux before continuous playback, and Original/Direct preserves remuxed audio', async ({ page }) => {
  const prepares = [];
  let jobCounter = 0;
  const f = await keyboardPlayer(page, {
    path: 'cinema.mkv',
    media: true,
    mediaInfo: route => route.fulfill({
      json: {
        duration: 60,
        streams: [
          { index: 0, type: 'video', codec: 'hevc', width: 3840, height: 2160, frameRate: 24, hdr: 'HDR10' },
          { index: 1, type: 'audio', codec: 'eac3', language: 'eng', channels: 6 },
        ],
      },
    }),
  });
  await page.route('**/api/media/prepare', async route => {
    const body = JSON.parse(route.request().postData() || '{}');
    prepares.push(body);
    const id = `mkv-job-${++jobCounter}`;
    await route.fulfill({
      json: {
        id,
        status: 'complete',
        url: '/download/cinema.mkv',
        directVideo: body.mode === 'auto' && !body.maxHeight,
        videoCodec: body.maxHeight ? 'H.264' : 'HEVC',
      },
    });
  });
  await page.route('**/api/media/jobs/**', route => route.fulfill({ status: 204, body: '' }));

  // Simulate an immediate resume at t=35s (>0.7s) AND a seek jump to t=120s with zero decoded audio bytes:
  // neither must false-trigger prepare('auto') before 0.85s of continuous unpaused playback!
  await mediaTech(page).evaluate(video => {
    let mockTime = 35.0;
    (window).__setMockVideoTime = (next, seeking = false) => {
      mockTime = next;
      if (seeking) video.dispatchEvent(new Event('seeking'));
      video.dispatchEvent(new Event('timeupdate'));
    };
    Object.defineProperty(video, 'currentTime', { configurable: true, get: () => mockTime, set: v => { mockTime = Number(v) || 0; } });
    Object.defineProperty(video, 'videoWidth', { configurable: true, value: 3840 });
    Object.defineProperty(video, 'videoHeight', { configurable: true, value: 2160 });
    Object.defineProperty(video, 'paused', { configurable: true, get: () => false });
    Object.defineProperty(video, 'seeking', { configurable: true, get: () => false });
    Object.defineProperty(video, 'readyState', { configurable: true, get: () => 4 });
    Object.defineProperty(video, 'webkitAudioDecodedByteCount', { configurable: true, get: () => 0 });
    (window).__setMockVideoTime(35.0);
    (window).__setMockVideoTime(35.4);
    (window).__setMockVideoTime(120.0, true);
    (window).__setMockVideoTime(120.5);
  });
  expect(prepares).toHaveLength(0);

  // Once continuous unpaused playback advances >= 0.85s from the post-seek anchor (120.0 -> 121.0) with silent audio, auto-remux triggers cleanly.
  await page.evaluate(() => {
    (window).__setMockVideoTime(121.0);
  });
  await expect.poll(() => prepares.length).toBe(1);
  expect(prepares[0]).toMatchObject({ path: 'cinema.mkv', mode: 'auto' });

  // Switching to 720p transcode and back to Original / Direct (0) keeps remuxed audio instead of raw silent .mkv.
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-quality-group [data-quality="720"]').click();
  await expect.poll(() => prepares.length).toBe(2);
  expect(prepares[1]).toMatchObject({ mode: 'transcode', maxHeight: 720 });
  await page.locator('#player-quality-group [data-quality="0"]').click();
  await expect.poll(() => prepares.length).toBe(3);
  expect(prepares[2]).toMatchObject({ mode: 'auto' });
  expect(prepares[2].maxHeight).toBeUndefined();
  expect(f.errors).toEqual([]);
});

test('mp4 with undecodable 10-bit HEVC video auto-escalates to compatible playback when videoWidth stays 0', async ({ page }) => {
  const prepares = [];
  const f = await keyboardPlayer(page, {
    path: 'hevc10-sdr.mp4',
    media: true,
    mediaInfo: route => route.fulfill({
      json: {
        format: 'mov,mp4,m4a,3gp,3g2,mj2',
        duration: 3600,
        streams: [
          { index: 0, type: 'video', codec: 'hevc', width: 1920, height: 804, pixelFormat: 'yuv420p10le' },
          { index: 1, type: 'audio', codec: 'aac', channels: 6, language: 'chi', default: true },
        ],
      },
    }),
  });
  await page.route('**/api/media/prepare', async route => {
    const payload = JSON.parse(route.request().postData() || '{}');
    prepares.push(payload);
    await route.fulfill({
      json: {
        id: 'mp4-hevc-job',
        status: 'complete',
        url: '/download/hevc10-sdr.mp4',
        directVideo: false,
        videoCodec: 'H.264',
      },
    });
  });
  await page.route('**/api/media/jobs/**', route => route.fulfill({ status: 204, body: '' }));

  await mediaTech(page).evaluate(video => {
    let mockTime = 1.0;
    Object.defineProperty(video, 'currentTime', { configurable: true, get: () => mockTime, set: v => { mockTime = Number(v) || 0; } });
    Object.defineProperty(video, 'videoWidth', { configurable: true, value: 0 });
    Object.defineProperty(video, 'videoHeight', { configurable: true, value: 0 });
    Object.defineProperty(video, 'paused', { configurable: true, get: () => false });
    Object.defineProperty(video, 'seeking', { configurable: true, get: () => false });
    Object.defineProperty(video, 'readyState', { configurable: true, get: () => 4 });
    Object.defineProperty(video, 'webkitAudioDecodedByteCount', { configurable: true, get: () => 64000 });
    video.dispatchEvent(new Event('timeupdate'));
    mockTime = 2.0;
    video.dispatchEvent(new Event('timeupdate'));
  });

  await expect.poll(() => prepares.length).toBe(1);
  expect(prepares[0]).toMatchObject({ path: 'hevc10-sdr.mp4', mode: 'auto' });
  expect(f.errors).toEqual([]);
});

test('windowed subtitles display immediately and upgrade from background cache while compatible button escalates cleanly', async ({ page }) => {
  const wav = wavFixture(60);
  const subtitleQueries = [];
  const prepares = [];
  let warmComplete = false;
  let jobCounter = 0;

  const f = await fixture(page, {
    media: true,
    state: {
      Torrents: {},
      Downloads: { Children: [{ Name: 'feature.mp4', Size: 2048000 }] },
    },
    mediaInfo: route => route.fulfill({
      json: {
        duration: 3600,
        streams: [
          { index: 0, type: 'video', codec: 'h264', width: 1920, height: 1080, pixelFormat: 'yuvj420p' },
          { index: 1, type: 'audio', codec: 'aac', channels: 6, language: 'yue', default: true },
          { index: 2, type: 'audio', codec: 'aac', channels: 6, language: 'cmn' },
          { index: 3, type: 'subtitle', codec: 'subrip', language: 'zho', title: 'Simplified', browserCaptions: true },
        ],
      },
    }),
    subtitles: async (route, url) => {
      subtitleQueries.push(url.search);
      if (url.searchParams.get('cached') === '1') {
        if (!warmComplete) {
          await route.fulfill({ status: 204, body: '' });
          return;
        }
        await route.fulfill({
          status: 200,
          headers: { 'Content-Type': 'text/vtt; charset=utf-8', 'X-Subtitle-Complete': '1' },
          body: 'WEBVTT\n\n00:00:01.000 --> 00:00:03.000\n开场对白\n\n00:40:00.000 --> 00:40:03.000\n后半段完整对白\n\n',
        });
        return;
      }
      await route.fulfill({
        status: 200,
        headers: {
          'Content-Type': 'text/vtt; charset=utf-8',
          'X-Subtitle-Complete': '0',
          'X-Subtitle-Window': '0-900',
        },
        body: 'WEBVTT\n\n00:00:01.000 --> 00:00:03.000\n开场对白\n\n',
      });
    },
  });
  await page.route('**/download/feature.mp4', route => fulfillRange(route, wav, 'video/mp4'));
  await page.route('**/api/media/prepare', async route => {
    const body = JSON.parse(route.request().postData() || '{}');
    prepares.push(body);
    const id = `compat-job-${++jobCounter}`;
    await route.fulfill({
      json: {
        id,
        status: 'complete',
        url: '/download/feature.mp4',
        directVideo: body.mode === 'auto',
        videoCodec: 'H.264',
        audioTracks: [1, 2],
      },
    });
  });
  await page.route('**/api/media/jobs/**', route => route.fulfill({ status: 204, body: '' }));

  await page.locator('.main-nav [data-view="library"]').click();
  await page.locator('[data-key="feature.mp4"] .library-file-target').click();
  await expect(page.locator('#video .vjs-audio-button')).toBeHidden();

  // Select embedded Chinese subtitle: windowed response displays immediately without sticking on (loading…).
  await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
  await expect(page.locator('#player-subtitle-option .custom-select-button')).not.toContainText(/loading|加载中/);
  expect(subtitleQueries[0]).toContain('at=');

  // Open Studio -> Subtitles tab to verify initial windowed cue is live, then flip warmComplete=true and verify seamless upgrade.
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-studio [data-studio-tab="subtitles"]').click();
  await expect(page.locator('#player-cue-list')).toContainText('开场对白');
  warmComplete = true;
  await expect(page.locator('#player-cue-list')).toContainText('后半段完整对白', { timeout: 10000 });

  // First click on Compatible playback tries lossless auto remux (directVideo: true -> aria-pressed stays false);
  // second click escalates to full transcode (directVideo: false -> aria-pressed becomes true).
  expect(prepares).toHaveLength(0);
  await expect(page.locator('#player-compatible')).toHaveAttribute('aria-pressed', 'false');
  await page.locator('#player-compatible').click();
  await expect.poll(() => prepares.length).toBe(1);
  expect(prepares[0]).toMatchObject({ path: 'feature.mp4', mode: 'auto' });
  await expect(page.locator('#player-compatible')).toHaveAttribute('aria-pressed', 'false');
  await expect(page.locator('#player-badges')).toContainText('1080p');
  await expect(page.locator('#player-badges')).not.toContainText('Direct stream');

  await page.locator('#player-compatible').click();
  await expect.poll(() => prepares.length).toBe(2);
  expect(prepares[1]).toMatchObject({ path: 'feature.mp4', mode: 'transcode' });
  await expect(page.locator('#player-compatible')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('#player-badges')).not.toContainText('Compatible HLS');
  await page.locator('#player-studio-close').click();
  await expect.poll(() => f.diagnostics.some(d => d.event === 'playback-ready')).toBe(true);
  expect(f.errors).toEqual([]);
});

test('WebAssembly Blu-ray PGS bitmap subtitles, 360° VR pan, Ambilight, Spatial Sound + 5-band EQ, crisp icon buttons, and decluttered library work end-to-end', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  const seg = (ptsSec, segType, body) => {
    const pts = Math.round(ptsSec * 90000) >>> 0;
    const out = Buffer.alloc(13 + body.length);
    out[0] = 0x50; out[1] = 0x47;
    out.writeUInt32BE(pts, 2);
    out.writeUInt32BE(0, 6);
    out[10] = segType;
    out.writeUInt16BE(body.length, 11);
    Buffer.from(body).copy(out, 13);
    return out;
  };
  const pcsShow = [0x07, 0x80, 0x04, 0x38, 0x10, 0x00, 0x01, 0x80, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x02, 0x58, 0x03, 0x20];
  const pds = [0x00, 0x00, 0x00, 16, 128, 128, 0, 0x01, 235, 128, 128, 255];
  // 60x12 solid opaque white rectangle in PGS RLE (12 rows of 60 px color 1 + EOL)
  const rowRle = [0x00, 0x80 | 60, 0x01, 0x00, 0x00];
  const rle = Array.from({ length: 12 }, () => rowRle).flat();
  const dataLen = 4 + rle.length;
  const ods = [0x00, 0x00, 0x00, 0xc0, (dataLen >> 16) & 0xff, (dataLen >> 8) & 0xff, dataLen & 0xff, 0x00, 60, 0x00, 12, ...rle];
  const pcsClear = [0x07, 0x80, 0x04, 0x38, 0x10, 0x00, 0x02, 0x00, 0x00, 0x00, 0x00];
  const pgsSupBuffer = Buffer.concat([
    seg(1.0, 0x16, pcsShow),
    seg(1.0, 0x14, pds),
    seg(1.0, 0x15, ods),
    seg(1.0, 0x80, []),
    seg(4.0, 0x16, pcsClear),
    seg(4.0, 0x80, []),
  ]);

  const f = await keyboardPlayer(page, {
    media: true,
    mediaInfo: route => route.fulfill({
      json: {
        duration: 60,
        streams: [
          { index: 0, type: 'video', codec: 'h264', width: 1920, height: 1080, frameRate: 24 },
          { index: 1, type: 'audio', codec: 'aac', language: 'eng', channels: 2 },
          { index: 2, type: 'subtitle', codec: 'hdmv_pgs_subtitle', language: 'zho', title: 'Blu-ray PGS 简中', browserCaptions: true, subtitleFormat: 'pgs' },
        ],
      },
    }),
    subtitles: route => route.fulfill({
      status: 200,
      headers: { 'Content-Type': 'application/x-pgs-sup', 'X-Subtitle-Complete': '1' },
      body: pgsSupBuffer,
    }),
    mediaLibrary: (route, url) => route.fulfill({
      json: url.pathname === '/api/media-library' ? {
        items: [{
          id: 'bluray-1', fileName: 'Dune.Part.Two.2024.mp4', size: 8_589_934_592,
          contentState: 'ready', previewState: 'ready', decision: 'undecided', deleteState: 'active', storageState: 'stored',
          catalog: { id: 'tt15239678', kind: 'movie', name: 'Dune: Part Two', year: 2024, rating: 8.5, runtime: 166, summary: 'Paul Atreides unites with the Fremen.', stars: ['Timothée Chalamet'], director: ['Denis Villeneuve'] },
        }],
      } : { status: 'ready', images: [] },
    }),
  });

  // 1. Minimal Plex OSD: top bar shows only PiP + Close; secondary icon buttons live inside Settings
  await expect(page.locator('.player-heading-actions > button')).toHaveCount(2);
  await expect(page.locator('#player-quick-pip')).toBeVisible();
  await expect(page.locator('#player-tools > :visible')).toHaveCount(2);
  await page.locator('#player-studio-toggle').click();
  await expect(page.locator('#player-quick-screenshot')).toBeVisible();
  const iconFill = await page.locator('#player-quick-screenshot svg.action-icon').evaluate(el => getComputedStyle(el).fill);
  expect(iconFill).toBe('none');
  await page.locator('#player-studio-close').click();

  // 2. Select Blu-ray PGS subtitle track -> WASM decodes .sup and paints RGBA bitmap onto #player-bitmap-captions at t=2.0s, then clears at t=5.0s
  await page.getByLabel('Subtitles', { exact: true }).selectOption('2');
  await mediaTech(page).evaluate(v => { v.currentTime = 2.0; v.dispatchEvent(new Event('timeupdate')); });
  await expect(page.locator('#player-bitmap-captions')).toBeVisible();
  await expect.poll(async () => page.locator('#player-bitmap-captions').evaluate(canvas => {
    const ctx = canvas.getContext('2d');
    if (!ctx || canvas.width === 0 || canvas.height === 0) return 0;
    const data = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
    let opaque = 0;
    for (let i = 3; i < data.length; i += 4) if (data[i] > 200) opaque++;
    return opaque;
  })).toBeGreaterThan(20);

  await mediaTech(page).evaluate(v => { v.currentTime = 5.0; v.dispatchEvent(new Event('timeupdate')); });
  await expect(page.locator('#player-bitmap-captions')).toBeHidden();

  // 3. Studio: Ambilight, 360° VR drag-pan + reset, and Spatial Sound + 5-band Equalizer
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-advanced-picture summary').click();
  await page.locator('#player-ambilight-toggle').click();
  await expect(page.locator('#player-ambilight-toggle')).toHaveAttribute('aria-pressed', 'true');

  await page.locator('#player-projection-group [data-projection="vr360"]').click();
  await expect(page.locator('#video')).toHaveAttribute('data-vr', 'true');
  await expect(page.locator('#player-vr-reset')).toBeVisible();
  await page.locator('#player-studio-close').click();
  const box = await page.locator('#video').boundingBox();
  await page.mouse.move(box.x + box.width * 0.5, box.y + box.height * 0.5);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width * 0.65, box.y + box.height * 0.4);
  await page.mouse.up();
  await page.locator('#player-studio-toggle').click();
  await page.locator('#player-vr-reset').click();
  await expect(page.locator('#player-hud')).toContainText('View centered');
  await page.locator('#player-projection-group [data-projection="flat"]').click();
  await expect(page.locator('#player-vr-reset')).toBeHidden();

  await page.locator('#player-studio-tab-audio').click();
  await page.locator('#player-spatial-audio').click();
  await expect(page.locator('#player-spatial-audio')).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#player-advanced-audio summary').click();
  await page.locator('#player-eq-0').fill('6');
  await page.locator('#player-eq-0').dispatchEvent('input');
  await expect(page.locator('#player-eq-value-0')).toHaveText('+6 dB');
  await page.locator('#player-eq-reset').click();
  await expect(page.locator('#player-eq-value-0')).toHaveText('0 dB');
  await page.locator('#player-studio-close').click();

  // 4. Silent diagnostic logging records technical pipeline/codec on backend without showing geek strings in UI
  await expect.poll(() => f.diagnostics.some(d => d.event === 'playback-ready' && d.videoCodec === 'h264')).toBe(true);

  // 5. Decluttered Media Library cards omit byte sizes while elevating Story & Cast above File & storage details
  await page.locator('#player-close').click();
  await page.locator('.main-nav [data-view="media"]').click();
  const cardCopy = await page.locator('.media-list-card .media-list-copy small').first().textContent();
  expect(cardCopy).toContain('2024');
  expect(cardCopy).toContain('8.5');
  expect(cardCopy).not.toMatch(/GB|MB/i);
  await page.locator('.media-list-card').first().click();
  const detailFacts = await page.locator('.media-detail-facts').textContent();
  expect(detailFacts).not.toMatch(/GB|MB/i);
  const orderOk = await page.evaluate(() => {
    const desc = document.querySelector('.media-description');
    const storage = document.querySelector('.media-storage-details');
    return !!(desc && storage && (desc.compareDocumentPosition(storage) & Node.DOCUMENT_POSITION_FOLLOWING));
  });
  expect(orderOk).toBe(true);
  await page.locator('.media-file-details summary').click();
  await expect(page.locator('.media-file-details')).toContainText('8.0 GB');
  expect(f.errors).toEqual([]);
});

test('native HEVC multi-audio switching normalizes default track, switches via ?audio= without transcode, and suppresses transient probe/abort warnings', async ({ page }) => {
  const wav = wavFixture(120);
  const prepares = [];
  const requestedURLs = [];
  await page.addInitScript(() => {
    const origIsTypeSupported = window.MediaSource?.isTypeSupported?.bind(window.MediaSource);
    if (window.MediaSource) {
      window.MediaSource.isTypeSupported = mime => {
        if (/hvc1|hev1/i.test(mime)) return true;
        return origIsTypeSupported ? origIsTypeSupported(mime) : true;
      };
    }
  });

  const f = await fixture(page, {
    media: true,
    state: {
      Torrents: {},
      Downloads: { Children: [{ Name: 'Back.to.the.Past.2025.mkv', Size: 2_164_341_360 }, { Name: 'probe-hiccup.mp4', Size: 1048576 }] },
    },
    mediaInfo: (route, url) => {
      if (url.searchParams.get('path') === 'probe-hiccup.mp4') {
        return route.fulfill({ status: 503, body: 'Temporary ffprobe timeout' });
      }
      return route.fulfill({
        json: {
          format: 'matroska,webm',
          duration: 6420,
          streams: [
            { index: 0, type: 'video', codec: 'hevc', width: 1920, height: 804, pixelFormat: 'yuv420p' },
            { index: 1, type: 'audio', codec: 'aac', channels: 6, language: 'yue', title: 'Cantonese 5.1', default: true },
            { index: 2, type: 'audio', codec: 'aac', channels: 6, language: 'cmn', title: 'Mandarin 5.1' },
          ],
        },
      });
    },
  });
  await page.route('**/download/**', route => {
    requestedURLs.push(route.request().url());
    return fulfillRange(route, wav, 'video/x-matroska');
  });
  await page.route('**/api/media/prepare', async route => {
    prepares.push(JSON.parse(route.request().postData() || '{}'));
    await route.fulfill({ json: { id: 'unexpected-job', status: 'ready', url: '/media/unexpected-job/index.m3u8' } });
  });

  await page.locator('.main-nav [data-view="library"]').click();
  await page.locator('[data-key="Back.to.the.Past.2025.mkv"] .library-file-target').click();
  await expect(page.locator('#player-audio-option')).toBeVisible();
  await expect.poll(() => mediaTech(page).evaluate(v => v.readyState)).toBeGreaterThanOrEqual(2);

  const initialLoads = requestedURLs.length;
  // Selecting stream 1 (already default) is an instant no-op without reloading ?audio=1.
  await page.getByLabel('Audio track', { exact: true }).selectOption('1');
  expect(requestedURLs.some(u => u.includes('audio=1'))).toBe(false);
  expect(requestedURLs.length).toBe(initialLoads);

  // Switching to stream 2 (Mandarin) switches via ?audio=2 with zero /api/media/prepare calls,
  // persists across closing/reopening the file, and switching back to stream 1 restores clean base URL.
  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentSrc || v.getAttribute('src') || '')).toContain('audio=2');
  expect(prepares).toHaveLength(0);

  await page.locator('#player-close').click();
  await page.locator('[data-key="Back.to.the.Past.2025.mkv"] .library-file-target').click();
  await expect(page.locator('#player-audio-option')).toBeVisible();
  await expect(page.getByLabel('Audio track', { exact: true })).toHaveValue('2');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentSrc || v.getAttribute('src') || '')).toContain('audio=2');
  expect(prepares).toHaveLength(0);

  await page.getByLabel('Audio track', { exact: true }).selectOption('1');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentSrc || v.getAttribute('src') || '')).not.toContain('audio=');
  expect(prepares).toHaveLength(0);

  // Transient media/info failure on native playback logs probe-warning without displaying an error banner.
  await page.locator('#player-close').click();
  await page.locator('[data-key="probe-hiccup.mp4"] .library-file-target').click();
  await expect.poll(() => f.diagnostics.some(d => d.event === 'probe-warning')).toBe(true);
  await expect(page.locator('#player-status')).toBeHidden();
  expect(f.errors).toEqual([]);
});

test('eD2K and direct HTTP downloads support multi-line paste, protocol badges, non-seeding completion, and search results', async ({ page }) => {
  const ed2k1 = 'ed2k://|file|Classic.Film.2025.1080p.mkv|104857600|31D6CFE0D16AE931B73C59D7E0C089C0|/';
  const ed2k2 = 'ed2k://|file|Classic.Film.2025.zh.srt|40960|D41D8CD98F00B204E9800998ECF8427E|/';
  const httpUrl = 'https://cdn.example.test/releases/Ubuntu.Demo.mp4';
  const state = initialState();
  state.Config.EnableSeeding = true;
  state.Torrents = {};
  state.Downloads = { Name: 'downloads', Directory: true, Children: [] };

  const f = await fixture(page, {
    state,
    search: {
      results: [{
        name: 'Classic Film 2025 eD2K Release',
        ed2k: ed2k1,
        provider: 'eD2K Network',
        size: 104857600,
        seeders: 18,
      }],
      more: false,
    },
    mutation: (route, url, s) => {
      if (url.pathname === '/api/ed2k') {
        s.Torrents.ed2khash1 = {
          InfoHash: 'ed2khash1',
          Protocol: 'ed2k',
          Name: 'Classic.Film.2025.1080p.mkv',
          RootPath: 'Classic.Film.2025.1080p.mkv',
          Loaded: true,
          Started: url.searchParams.get('review') !== '1',
          Ready: false,
          Downloaded: 10485760,
          Size: 104857600,
          Percent: 10,
          DownloadRate: 524288,
          Peers: 4,
          Status: url.searchParams.get('review') === '1' ? 'review' : 'downloading',
          Files: [{ Path: 'Classic.Film.2025.1080p.mkv', Size: 104857600, Downloaded: 10485760, Percent: 10, Started: true, Ready: false }],
        };
        return route.fulfill({ status: 200, headers: { 'X-Transfer-Protocol': 'ed2k' }, body: 'OK' });
      }
      if (url.pathname === '/api/url') {
        s.Torrents.httphash1 = {
          InfoHash: 'httphash1',
          Protocol: 'http',
          Name: 'Ubuntu.Demo.mp4',
          RootPath: 'Ubuntu.Demo.mp4',
          Loaded: true,
          Started: true,
          Ready: true,
          SelectedReady: true,
          Downloaded: 52428800,
          Size: 52428800,
          Percent: 100,
          Status: 'complete',
          Files: [{ Path: 'Ubuntu.Demo.mp4', Size: 52428800, Downloaded: 52428800, Percent: 100, Started: true, Ready: true }],
        };
        s.Downloads.Children = [{ Name: 'Ubuntu.Demo.mp4', Size: 52428800 }];
        return route.fulfill({ status: 200, headers: { 'X-Transfer-Protocol': 'http' }, body: 'OK' });
      }
      if (url.pathname === '/api/torrent') {
        const [action, hash] = (route.request().postData() || '').split(':');
        if (action === 'delete') delete s.Torrents[hash];
      }
      return route.fulfill({ body: 'OK' });
    },
  });

  // 1. Multi-line ed2k:// paste in Quick Add flattens links and posts to /api/ed2k
  await page.locator('#torrent-source').focus();
  await page.evaluate(text => {
    const dt = new DataTransfer();
    dt.setData('text/plain', text);
    document.activeElement.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
  }, `${ed2k1}\n${ed2k2}`);
  await expect(page.locator('#torrent-source')).toHaveValue(`${ed2k1} ${ed2k2}`);
  await page.locator('#add-submit').click();
  await expect.poll(() => f.calls.some(c => c.path === '/api/ed2k' && c.body.includes(ed2k1) && c.body.includes(ed2k2))).toBe(true);
  await expect(page.locator('#notice')).toContainText('eD2K download added to transfers.');
  const ed2kRow = page.locator('#library .library-entry[data-hash="ed2khash1"]');
  await expect(ed2kRow).toBeVisible();
  await expect(ed2kRow.locator('.badge', { hasText: 'eD2K' })).toBeVisible();

  // 2. Direct HTTP URL posts to /api/url, surfaces HTTP badge + Complete (non-seeding) status, and uses "Remove download task"
  await page.locator('#torrent-source').fill(httpUrl);
  await page.locator('#add-submit').click();
  await expect.poll(() => f.calls.some(c => c.path === '/api/url' && c.body === httpUrl)).toBe(true);
  await expect(page.locator('#notice')).toContainText('HTTP download added to transfers.');
  const httpRow = page.locator('#library .library-entry[data-hash="httphash1"]');
  await expect(httpRow).toBeVisible();
  await expect(httpRow.locator('.badge', { hasText: 'HTTP' })).toBeVisible();
  await expect(httpRow).toContainText('Complete');
  await expect(httpRow).not.toContainText('Seeding');
  await expect(httpRow).not.toContainText('peers');
  await expect(httpRow.locator('[data-action="torrent-toggle"]')).toHaveCount(0);
  await httpRow.getByRole('button', { name: 'Remove download task', exact: true }).click();
  await expect(page.locator('#confirm-title')).toHaveText('Remove download task?');
  await page.locator('#confirm-delete').click();
  await expect.poll(() => f.calls.some(c => c.path === '/api/torrent' && c.body === 'delete:httphash1')).toBe(true);

  // 3. Resource search renders eD2K results with Add torrent and Choose files actions
  await page.locator('.main-nav [data-view="discover"]').click();
  await page.locator('#search-query').fill('Classic Film');
  await page.locator('#search-query').press('Enter');
  const searchRow = page.locator('#search-results .row').first();
  await expect(searchRow).toContainText('Classic Film 2025 eD2K Release');
  await searchRow.getByRole('button', { name: 'Choose files', exact: true }).click();
  await expect.poll(() => f.calls.some(c => c.path === '/api/ed2k' && c.query === '?review=1' && c.body === ed2k1)).toBe(true);
  expect(f.errors).toEqual([]);
});

test('eD2K spaced filenames, serverlist notices, HTTP seeding exclusion, and indexer Test payloads work in English and zh-CN', async ({ page }) => {
  const spacedEd2k = 'ed2k://|file|My Classic Film 2025.mkv|104857600|31D6CFE0D16AE931B73C59D7E0C089C0|/';
  const serverList = 'ed2k://|serverlist|https://upd.emule-security.org/server.met|/';
  const testPayloads = [];
  const state = initialState();
  state.Config.EnableUpload = true;
  state.Config.EnableSeeding = true;
  state.Torrents = {
    httpdone: {
      InfoHash: 'httpdone',
      Protocol: 'http',
      Name: 'Direct.Archive.mp4',
      RootPath: 'Direct.Archive.mp4',
      Loaded: true,
      Started: true,
      Ready: true,
      SelectedReady: true,
      Downloaded: 52428800,
      Size: 52428800,
      Percent: 100,
      Status: 'complete',
      Files: [{ Path: 'Direct.Archive.mp4', Size: 52428800, Downloaded: 52428800, Percent: 100, Started: true, Ready: true }],
    },
  };
  const f = await fixture(page, {
    url: '/?view=library',
    state,
    integrations: route => route.fulfill({
      json: {
        tmdb: { configured: false, source: 'none' },
        omdb: { configured: false, source: 'none' },
        openSubtitles: { configured: false, source: 'none' },
        openSubtitlesUserAgent: 'CloudTorrent v2.0',
        preferDirectStream: true,
        preferHardwareAccel: true,
        autoImportCatalog: true,
        autoFetchChineseSubs: true,
        hardwareEncoder: '',
        builtinIndexers: [
          { id: 'yts', name: 'YTS', enabled: true, weightBoost: 1, effectiveScore: 95, status: 'healthy', mirrorHost: '', defaultMirrors: ['yts.mx'] },
          { id: 'ed2k', name: 'eD2K Network', enabled: true, weightBoost: 1, effectiveScore: 90, status: 'healthy', mirrorHost: '', defaultMirrors: [] },
        ],
        customIndexers: [
          { id: 'cust-1', name: 'My eD2K Feed', kind: 'html', url: 'https://feed.example.org/?q={q}', enabled: true },
        ],
      },
    }),
    integrationsTest: (route, _url, req) => {
      testPayloads.push(JSON.parse(req.postData() || '{}'));
      return route.fulfill({ json: { ok: true, detail: 'Connected · 8 results returned.' } });
    },
    mutation: (route, url) => {
      if (url.pathname === '/api/ed2k') {
        return route.fulfill({ status: 200, headers: { 'X-Transfer-Protocol': 'ed2k' }, body: 'OK' });
      }
      return route.fulfill({ body: 'OK' });
    },
  });

  // 1. Finished HTTP task is excluded from Seeding count & Seeding scope even when EnableSeeding is true
  const seedingScope = page.locator('[data-library-scope="seeding"]');
  await expect(seedingScope).toBeVisible();
  await expect(seedingScope).toContainText('0');
  await seedingScope.click();
  await expect(page.locator('#library .library-entry[data-hash="httpdone"]')).toHaveCount(0);

  // 2. Spaced ed2k://|file| link stays intact instead of splitting on internal spaces, and serverlist shows dedicated notice
  await page.locator('#torrent-source').fill(spacedEd2k);
  await page.locator('#add-submit').click();
  await expect.poll(() => f.calls.some(c => c.path === '/api/ed2k' && c.body === spacedEd2k)).toBe(true);
  await page.locator('#torrent-source').fill(serverList);
  await page.locator('#add-submit').click();
  await expect(page.locator('#notice')).toContainText('eD2K server list updated.');

  // 3. Settings -> Indexers: built-in ed2k hides Mirror host, supports Test, and custom indexer Test sends provider: 'custom-indexer'
  await page.locator('#settings-button').click();
  await page.locator('#settings-tab-indexers').click();
  const ed2kIndexer = page.locator('[data-builtin-indexer="ed2k"]');
  await expect(ed2kIndexer).toContainText('eD2K Network');
  await expect(ed2kIndexer.locator('input')).toHaveCount(0);
  await ed2kIndexer.getByRole('button', { name: 'Test', exact: true }).click();
  await expect.poll(() => testPayloads.some(p => p.provider === 'builtin-indexer' && p.id === 'ed2k')).toBe(true);

  await page.locator('[data-custom-indexer="cust-1"]').getByRole('button', { name: 'Test', exact: true }).click();
  await expect.poll(() => testPayloads.some(p => p.provider === 'custom-indexer' && p.id === 'cust-1')).toBe(true);
  expect(f.errors).toEqual([]);
});

test('Settings tablist roving keyboard navigation, .met.gz serverlist import, Douban attribution, and eD2K/HTTP catalog options work in zh-CN', async ({ page }) => {
  const ed2kLink = 'ed2k://|file|Back.To.The.Past.2026.1080p.mkv|2147483648|31D6CFE0D16AE931B73C59D7E0C089C0|/';
  const httpLink = 'https://cdn.example.org/movies/Back.To.The.Past.2026.1080p.mp4';
  const metGzUrl = 'https://upd.emule-security.org/server.met.gz';
  const state = initialState();
  const f = await fixture(page, {
    language: 'zh-CN',
    url: '/?view=library',
    state,
    movies: {
      movies: [{
        id: 'tt8877665', kind: 'movie', name: 'Back to the Past', year: 2026, rating: 8.2, runtime: 124,
        genres: ['Action', 'Sci-Fi'], published: new Date().toISOString(),
        summary: 'A time traveler returns to ancient Qin.',
        poster: '/api/movies/poster?id=tt8877665&kind=movie',
        sources: ['YTS', 'eD2K Network'], searchQuery: 'Back to the Past 2026', variants: 2,
      }],
      updatedAt: new Date().toISOString(),
    },
    catalogMetadata: {
      available: true,
      metadata: {
        name: '寻秦记',
        summary: '项少龙重返秦代的历史科幻冒险。',
        director: ['吴炫辉'],
        stars: ['古天乐', '林峯'],
        sourceName: 'Douban',
        sourceUrl: 'https://movie.douban.com/subject/3541415/',
      },
    },
    catalogDownloads: {
      downloads: [
        {
          name: 'Back.To.The.Past.2026.1080p.mkv',
          provider: 'eD2K Network',
          ed2k: ed2kLink,
          quality: '1080p',
          size: 2147483648,
          seeders: 42,
        },
        {
          name: 'Back.To.The.Past.2026.1080p.mp4',
          provider: 'Direct Mirror',
          torrent: httpLink,
          quality: '1080p',
          size: 1610612736,
          seeders: 1,
        },
      ],
      searchQuery: 'Back to the Past 2026',
    },
    mutation: (route, url) => {
      const body = route.request().postData() || '';
      if (url.pathname === '/api/ed2k' || (url.pathname === '/api/url' && body.includes('.met'))) {
        return route.fulfill({ status: 200, headers: { 'X-Transfer-Protocol': 'ed2k' }, body: 'OK' });
      }
      if (url.pathname === '/api/acquisitions') {
        state.Torrents = {
          ed2k_31d6cfe0d16ae931b73c59d7e0c089c0: {
            InfoHash: 'ed2k_31d6cfe0d16ae931b73c59d7e0c089c0',
            Protocol: 'ed2k',
            Name: 'Back.To.The.Past.2026.1080p.mkv',
            RootPath: 'Back.To.The.Past.2026.1080p.mkv',
            Loaded: true,
            Started: true,
            Ready: false,
            SelectedReady: false,
            Downloaded: 104857600,
            Size: 2147483648,
            Percent: 4.88,
            Status: 'downloading',
            Files: [{ Path: 'Back.To.The.Past.2026.1080p.mkv', Size: 2147483648, Downloaded: 104857600, Percent: 4.88, Started: true, Ready: false }],
          },
        };
        return route.fulfill({ status: 200, headers: { 'X-Transfer-Protocol': 'ed2k' }, json: { ok: true } });
      }
      return route.fulfill({ body: 'OK' });
    },
  });

  // 1. .met.gz server list URL routes through /api/url smart probe and shows localized server-list notice
  await page.locator('#torrent-source').fill(metGzUrl);
  await page.locator('#add-submit').click();
  await expect.poll(() => f.calls.some(c => c.path === '/api/url' && c.body === metGzUrl)).toBe(true);
  await expect(page.locator('#notice')).toContainText('电驴服务器列表已更新。');

  // 2. Settings WAI-ARIA tablist supports roving tabIndex + ArrowRight / ArrowDown / End / Home keyboard navigation
  await page.locator('#settings-button').click();
  const generalTab = page.locator('#settings-tab-general');
  const storageTab = page.locator('#settings-tab-storage');
  const securityTab = page.locator('#settings-tab-security');
  await expect(generalTab).toHaveAttribute('tabindex', '0');
  await expect(storageTab).toHaveAttribute('tabindex', '-1');
  await generalTab.focus();
  await page.keyboard.press('ArrowRight');
  await expect(storageTab).toBeFocused();
  await expect(storageTab).toHaveAttribute('aria-selected', 'true');
  await expect(storageTab).toHaveAttribute('tabindex', '0');
  await expect(generalTab).toHaveAttribute('tabindex', '-1');
  await page.keyboard.press('End');
  await expect(securityTab).toBeFocused();
  await expect(securityTab).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Home');
  await expect(generalTab).toBeFocused();
  await expect(generalTab).toHaveAttribute('aria-selected', 'true');

  // 3. Catalog movie detail shows Douban Chinese metadata link and tracks active eD2K option as Added
  await page.locator('[data-view="movies"]').click();
  await expect(page.locator('.movie-card').first()).toContainText('寻秦记');
  await page.locator('.movie-card').first().getByRole('button').click();
  const dialog = page.locator('#movie-dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('项少龙重返秦代的历史科幻冒险。');
  await expect(dialog.locator('a[href="https://movie.douban.com/subject/3541415/"]')).toBeVisible();
  const rows = dialog.locator('.movie-download-row');
  await expect(rows).toHaveCount(2);
  await expect(rows.nth(1)).toContainText('Direct Mirror · HTTP · 1080p');
  await rows.nth(0).locator('[data-action="catalog-add"]').click();
  await expect(rows.nth(0).locator('[data-action="catalog-add"]')).toBeDisabled();
  await expect(rows.nth(0).locator('[data-action="catalog-add"]')).toHaveAttribute('aria-label', '已添加');
  await expect(rows.nth(1).locator('[data-action="catalog-add"]')).toBeEnabled();
  expect(f.errors).toEqual([]);
});

test('Watchlist preloads cross-kind series details without marking TV seen, indexer Test refreshes status pills, and Search handles HTTP ISO/archive links', async ({ page }) => {
  let indexerTested = false;
  const isoUrl = 'https://dl-cdn.example.org/releases/Alpine.Linux.Live.x86_64.iso';
  const f = await fixture(page, {
    language: 'zh-CN',
    url: '/?view=movies',
    watchlist: route => route.fulfill({
      json: {
        items: [{
          id: 'series:tt9911223',
          catalogId: 'tt9911223',
          kind: 'series',
          name: 'Severance',
          year: 2025,
          poster: '/api/movies/poster?id=tt9911223&kind=series',
          status: 'watching',
          minQuality: '1080p',
          preferChineseSub: true,
          autoUpgrade: true,
          updatedAt: new Date().toISOString(),
        }],
      },
    }),
    series: {
      series: [{
        id: 'tt9911223',
        kind: 'series',
        name: 'Severance',
        year: 2025,
        rating: 8.7,
        genres: ['Drama', 'Sci-Fi'],
        published: new Date().toISOString(),
        summary: 'Mark leads a team of office workers whose memories have been surgically divided.',
        poster: '/api/movies/poster?id=tt9911223&kind=series',
        sources: ['EZTV'],
        searchQuery: 'Severance S02',
        seasonCount: 2,
        episodeCount: 19,
        seasons: [{ season: 2, episodeCount: 10, episodes: [] }],
      }],
      updatedAt: new Date().toISOString(),
    },
    integrations: route => route.fulfill({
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
          {
            id: 'therarbg',
            name: 'TheRARBG',
            enabled: true,
            weightBoost: 1.0,
            effectiveScore: indexerTested ? 96 : 12,
            status: indexerTested ? 'healthy' : 'unavailable',
            mirrorHost: 'https://therarbg.to',
          },
        ],
        customIndexers: [],
      },
    }),
    integrationsTest: route => {
      indexerTested = true;
      return route.fulfill({ json: { ok: true, detail: 'Verified · 8 releases discovered.' } });
    },
    search: {
      results: [{
        name: 'Alpine.Linux.Live.x86_64.iso',
        torrent: isoUrl,
        url: 'https://dl-cdn.example.org/releases/',
        provider: 'Direct Mirror',
        size: 671088640,
      }],
      more: false,
    },
  });

  // 1. Switching to Watchlist preloads both movies and series so clicking a tracked TV series opens its detail dialog without marking TV tab seen
  await page.locator('#movies-kind-watchlist').click();
  const seriesCard = page.locator('.watchlist-card').first();
  await expect(seriesCard).toContainText('Severance');
  await expect.poll(() => f.calls.some(c => c.path === '/api/series')).toBe(true);
  expect(await page.evaluate(() => localStorage.getItem('cloud-torrent.series-seen'))).toBeNull();
  await expect(seriesCard.locator('button.movie-card-open')).toBeVisible();
  await seriesCard.locator('button.movie-card-open').click();
  await expect(page.locator('#movie-dialog')).toBeVisible();
  await expect(page.locator('#movie-dialog')).toContainText('Mark leads a team of office workers');
  await page.keyboard.press('Escape');

  // 2. Settings built-in indexer renders unavailable error status pill and refreshes live after Test succeeds
  await page.locator('#settings-button').click();
  await page.locator('#settings-tabs [data-settings-tab="indexers"]').click();
  const indexerRow = page.locator('.settings-indexer-row[data-builtin-indexer="therarbg"]');
  await expect(indexerRow.locator('.status-pill')).toHaveAttribute('data-status', 'error');
  await expect(indexerRow.locator('.status-pill')).toContainText('健康分 12');
  await indexerRow.getByRole('button', { name: '测试' }).click();
  await expect(indexerRow.locator('.status-pill')).toHaveAttribute('data-status', 'complete');
  await expect(indexerRow.locator('.status-pill')).toContainText('健康分 96');
  await page.locator('#settings-dialog [data-close]').first().click();

  // 3. Search classifies .iso HTTP URLs as direct HTTP downloads
  await page.locator('.main-nav [data-view="discover"]').click();
  await page.locator('#search-query').fill('Alpine');
  await page.locator('#search-query').press('Enter');
  const resultRow = page.locator('#search-results .row').first();
  await expect(resultRow).toContainText('HTTP');
  await expect(resultRow.locator('[data-action="search-add"]')).toBeVisible();
  expect(f.errors).toEqual([]);
});

test('multi-magnet batch submit, non-uploading seeding completion labels, and live Search indexer invalidation work end-to-end', async ({ page }) => {
  const magnetA = 'magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Release.One';
  const magnetB = 'magnet:?xt=urn:btih:fedcba9876543210fedcba9876543210fedcba98&dn=Release.Two';
  const customIndexers = [];
  const state = initialState();
  state.Config.EnableSeeding = true;
  state.Config.EnableUpload = false;
  state.Torrents = {
    doneBt: {
      InfoHash: 'doneBt',
      Name: 'Finished.No.Upload.mkv',
      Loaded: true,
      Started: true,
      Ready: true,
      SelectedReady: true,
      Downloaded: 4096,
      Size: 4096,
      Percent: 100,
      Status: 'seeding',
    },
  };

  const f = await fixture(page, {
    url: '/?view=library',
    state,
    integrations: async (route, _url, req) => {
      if (req.method() === 'POST') {
        const patch = JSON.parse(req.postData() || '{}');
        if (patch.upsertCustomIndexer) {
          customIndexers.push({
            id: 'custom-new',
            name: patch.upsertCustomIndexer.name,
            kind: patch.upsertCustomIndexer.kind,
            url: patch.upsertCustomIndexer.url,
            enabled: true,
          });
        }
      }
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
          hardwareEncoder: '',
          builtinIndexers: [
            { id: 'yts', name: 'YTS', enabled: true, weightBoost: 1.5, effectiveScore: 94, status: 'healthy', mirrorHost: '' },
          ],
          customIndexers,
        },
      });
    },
    searchOptions: route => route.fulfill({
      json: {
        providers: [
          { id: 'archive', name: 'Internet Archive', categories: [2000] },
          { id: 'yts', name: 'YTS', categories: [2000] },
          ...customIndexers.map(item => ({ id: `custom:${item.id}`, name: item.name, categories: [2000] })),
        ],
        categories: [{ id: 2000, name: 'Movies' }],
      },
    }),
  });

  // 1. Multi-magnet paste flattens space-joined magnets and submits newline-joined batch to /api/magnet
  await page.locator('#torrent-source').fill(`${magnetA} ${magnetB}`);
  await page.locator('#add-submit').click();
  await expect.poll(() => f.calls.some(c => c.path === '/api/magnet' && c.body === `${magnetA}\n${magnetB}`)).toBe(true);

  // 2. When EnableUpload is false, finished BitTorrent task displays Complete and "Remove download task" instead of Seeding
  await page.locator('[data-library-scope="seeding"]').click();
  const doneRow = page.locator('#library .library-entry[data-hash="doneBt"]');
  await expect(doneRow).toBeVisible();
  await expect(doneRow).toContainText('Complete');
  await expect(doneRow).not.toContainText('Seeding');
  await expect(doneRow.getByRole('button', { name: 'Remove download task', exact: true })).toBeVisible();

  // 3. Unchecking one Search provider, adding a custom indexer in Settings, and returning to Search refreshes options & checks the new indexer
  await page.locator('.main-nav [data-view="discover"]').click();
  await page.locator('#search-providers summary').click();
  const archiveCheckbox = page.locator('#search-providers input[value="archive"]');
  await expect(archiveCheckbox).toBeChecked();
  await archiveCheckbox.uncheck({ force: true });

  await page.locator('#settings-button').click();
  await page.locator('#settings-tabs [data-settings-tab="indexers"]').click();
  await page.locator('#custom-indexer-name').fill('Fresh Magnet Feed');
  await page.locator('#custom-indexer-url').fill('https://fresh.example.org/search?q={q}');
  await page.getByRole('button', { name: 'Add custom indexer' }).click();
  await expect(page.locator('.settings-indexer-row[data-custom-indexer="custom-new"]')).toBeVisible();
  await page.locator('#settings-dialog [data-close]').first().click();

  await page.locator('.main-nav [data-view="discover"]').click();
  await expect(page.locator('#search-providers input[value="custom:custom-new"]')).toBeChecked();
  await expect(page.locator('#search-providers input[value="archive"]')).not.toBeChecked();
  expect(f.errors).toEqual([]);
});

test('chunked HTTP unknown-length transfer displays Size unknown and Original/Direct quality preserves ?audio= selection', async ({ page }) => {
  const wav = wavFixture(120);
  const state = initialState();
  state.Torrents = {
    chunkedHttpInit: {
      InfoHash: 'chunkedHttpInit',
      Protocol: 'http',
      Name: 'Connecting.Stream.mkv',
      Loaded: true,
      Started: true,
      Ready: false,
      SelectedReady: false,
      Downloaded: 0,
      Size: 0,
      Percent: 0,
      Status: 'downloading',
    },
    chunkedHttp: {
      InfoHash: 'chunkedHttp',
      Protocol: 'http',
      Name: 'Live.Stream.Archive.mkv',
      Loaded: true,
      Started: true,
      Ready: false,
      SelectedReady: false,
      Downloaded: 524288,
      Size: 0,
      Percent: 0,
      Status: 'downloading',
      DownloadRate: 131072,
    },
  };
  state.Downloads = {
    Children: [{ Name: 'Back.to.the.Past.2025.mkv', Size: 2_164_341_360 }],
  };

  await page.addInitScript(() => {
    const origIsTypeSupported = window.MediaSource?.isTypeSupported?.bind(window.MediaSource);
    if (window.MediaSource) {
      window.MediaSource.isTypeSupported = mime => {
        if (/hvc1|hev1/i.test(mime)) return true;
        return origIsTypeSupported ? origIsTypeSupported(mime) : true;
      };
    }
  });

  const f = await fixture(page, {
    url: '/?view=library',
    media: true,
    state,
    mediaInfo: route => route.fulfill({
      json: {
        format: 'matroska,webm',
        duration: 6420,
        streams: [
          { index: 0, type: 'video', codec: 'hevc', width: 1920, height: 804, pixelFormat: 'yuv420p' },
          { index: 1, type: 'audio', codec: 'aac', channels: 6, language: 'yue', title: 'Cantonese 5.1', default: true },
          { index: 2, type: 'audio', codec: 'aac', channels: 6, language: 'cmn', title: 'Mandarin 5.1' },
        ],
      },
    }),
  });
  let prepares = 0;
  await page.route('**/download/**', route => fulfillRange(route, wav, 'video/x-matroska'));
  await page.route('**/api/media/prepare', route => {
    prepares++;
    return route.fulfill({
      json: { id: 'q720-job', status: 'ready', url: '/download/Back.to.the.Past.2025.mkv' },
    });
  });
  await page.route('**/api/media/jobs/**', route => route.fulfill({ status: 204, body: '' }));

  // 1. Chunked HTTP unknown-size transfers show "Size unknown" at 0 B and downloaded bytes + indeterminate progress while streaming
  await page.locator('[data-library-scope="downloading"]').click();
  const initRow = page.locator('#library .library-entry[data-hash="chunkedHttpInit"]');
  await expect(initRow).toContainText('Size unknown');
  const httpRow = page.locator('#library .library-entry[data-hash="chunkedHttp"]');
  await expect(httpRow).toBeVisible();
  await expect(httpRow).toContainText('Downloading');
  await expect(httpRow).toContainText('512 KB');
  await expect(httpRow).not.toContainText('/ 0 B');
  await expect(httpRow).not.toContainText('100');
  await expect(httpRow).not.toContainText('Verifying files');
  expect(await httpRow.locator('progress').evaluate(el => el.hasAttribute('value'))).toBe(false);

  // 2. Switching audio to ?audio=2, stepping quality to 720p, returning to Original / Direct (0),
  // and then switching back to default audio (1) preserves and clears ?audio=2 cleanly.
  await page.locator('[data-library-scope="all"]').click();
  await page.locator('[data-key="Back.to.the.Past.2025.mkv"] .library-file-target').click();
  await expect(page.locator('#player-audio-option')).toBeVisible();
  await expect.poll(() => mediaTech(page).evaluate(v => v.readyState)).toBeGreaterThanOrEqual(2);

  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentSrc || v.getAttribute('src') || '')).toContain('audio=2');

  await page.locator('#player-studio-toggle').click();
  const studio = page.locator('#player-studio');
  await expect(studio).toBeVisible();
  await studio.locator('[data-quality="720"]').click();
  await expect.poll(() => prepares).toBe(1);

  if (!(await studio.isVisible())) await page.locator('#player-studio-toggle').click();
  await studio.locator('[data-quality="0"]').click();
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentSrc || v.getAttribute('src') || '')).toContain('audio=2');

  await page.getByLabel('Audio track', { exact: true }).selectOption('1');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentSrc || v.getAttribute('src') || '')).not.toContain('audio=');
  expect(f.errors).toEqual([]);
});

test('Video.js 10 runtime updates locale labels, preserves caption DOM nodes across timeupdate, and resets state across video/HLS/audio transitions', async ({ page }) => {
  const wav = wavFixture(60);
  const state = initialState();
  state.Downloads = {
    Children: [
      { Name: 'Clip.mp4', Size: wav.length },
      { Name: 'Clip.en.srt', Size: 80 },
      { Name: 'Track.flac', Size: wav.length },
      { Name: 'Legacy.mkv', Size: wav.length },
    ],
  };
  const f = await fixture(page, {
    url: '/?view=library',
    media: true,
    state,
    sidecar: route => route.fulfill({
      contentType: 'text/vtt; charset=utf-8',
      body: 'WEBVTT\n\n00:00:00.000 --> 00:00:30.000\nStable caption cue\n',
    }),
    mediaInfo: route => {
      const target = new URL(route.request().url()).searchParams.get('path') || '';
      if (target === 'Track.flac') {
        return route.fulfill({ json: { format: 'flac', duration: 60, streams: [{ index: 0, type: 'audio', codec: 'flac', channels: 2 }] } });
      }
      if (target === 'Legacy.mkv') {
        return route.fulfill({ json: { format: 'matroska', duration: 60, streams: [{ index: 0, type: 'video', codec: 'mpeg4', width: 1280, height: 720 }, { index: 1, type: 'audio', codec: 'pcm_s16le', channels: 2 }] } });
      }
      return route.fulfill({
        json: {
          format: 'mov,mp4',
          duration: 60,
          streams: [
            { index: 0, type: 'video', codec: 'h264', width: 1280, height: 720 },
            { index: 1, type: 'audio', codec: 'aac', channels: 2 },
          ],
          sidecars: [{ id: 'Clip.en.srt', label: 'English · SRT', language: 'en', format: 'srt' }],
        },
      });
    },
  });
  await page.route('**/download/**', route => fulfillRange(route, wav, route.request().url().endsWith('.flac') ? 'audio/flac' : 'audio/wav'));
  await page.route('**/api/media/prepare', route => route.fulfill({
    json: { id: 'hls-job-1', status: 'ready', url: '/api/media/jobs/hls-job-1/master.m3u8' },
  }));
  await page.route('**/api/media/jobs/hls-job-1/master.m3u8', route => route.fulfill({
    contentType: 'application/vnd.apple.mpegurl',
    body: '#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:6\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:6.0,\nseg0.ts\n#EXT-X-ENDLIST\n',
  }));
  await page.route('**/api/media/jobs/**', route => route.fulfill({ status: 204, body: '' }));

  // 1. Open video with sidecar captions and verify Video.js 10 custom elements & locale state.
  await page.locator('[data-key="Clip.mp4"] .library-file-target').click();
  await expect(page.locator('#video')).toBeVisible();
  await expect(page.locator('media-i18n')).toHaveAttribute('lang', 'en');
  await expect(page.locator('#video button.vjs-playback-rate')).toHaveAttribute('aria-label', 'Playback Rate');
  await page.locator('#player-subtitle').evaluate(sel => {
    const opt = Array.from(sel.options).find(o => o.value.includes('Clip.en.srt'));
    if (opt) { sel.value = opt.value; sel.dispatchEvent(new Event('change', { bubbles: true })); }
  });
  await expect(page.locator('#video .vjs-text-track-display')).toContainText('Stable caption cue');

  // 2. Memoized caption display preserves exact DOM element across repeated timeupdate events and clears past endTime.
  const cuePreserved = await page.evaluate(() => {
    const v = document.querySelector('#video video.vjs-tech');
    const firstCue = document.querySelector('#video .vjs-text-track-cue');
    if (!v || !firstCue) return false;
    v.dispatchEvent(new Event('timeupdate'));
    v.dispatchEvent(new Event('timeupdate'));
    return document.querySelector('#video .vjs-text-track-cue') === firstCue;
  });
  expect(cuePreserved).toBe(true);

  await page.evaluate(() => { document.getElementById('video').vjs10.currentTime(45); });
  await expect(page.locator('#video .vjs-text-track-cue')).toHaveCount(0);

  // 3. Live language setter updates media-i18n lang and reports normalized language().
  const langState = await page.evaluate(() => {
    const p = document.getElementById('video').vjs10;
    p.language('zh-CN');
    return { api: p.language(), attr: document.querySelector('media-i18n')?.getAttribute('lang') };
  });
  expect(langState).toEqual({ api: 'zh-cn', attr: 'zh-CN' });

  // 4. Transition to audio-only mode sets vjs-audio-only-mode & always-visible controls, then returning to video clears them.
  await page.locator('#player-close').click();
  await page.locator('[data-key="Track.flac"] .library-file-target').click();
  await expect(page.locator('#video')).toHaveClass(/vjs-audio-only-mode/);
  await expect(page.locator('#video media-controls')).toHaveAttribute('visibility', 'always');

  await page.locator('#player-close').click();
  await page.locator('[data-key="Clip.mp4"] .library-file-target').click();
  await expect(page.locator('#video')).not.toHaveClass(/vjs-audio-only-mode/);
  await expect(page.locator('#video media-controls')).not.toHaveAttribute('visibility', 'always');
  await page.locator('#player-close').click();
  await expect(mediaTech(page).locator('track')).toHaveCount(0);
  expect(f.errors).toEqual([]);
});

test('Video.js 10 sliders, speed menu, and stage click guards handle keyboard and pointer interactions', async ({ page }) => {
  const wav = wavFixture(120);
  const state = initialState();
  state.Downloads = { Children: [{ Name: 'SliderTest.mp4', Size: wav.length }] };
  const f = await fixture(page, {
    url: '/?view=library',
    media: true,
    state,
    mediaInfo: route => route.fulfill({
      json: { format: 'mov,mp4', duration: 120, streams: [{ index: 0, type: 'video', codec: 'h264' }, { index: 1, type: 'audio', codec: 'aac' }] },
    }),
  });
  await page.route('**/download/**', route => fulfillRange(route, wav, 'audio/wav'));

  await page.locator('[data-key="SliderTest.mp4"] .library-file-target').click();
  await expect.poll(() => mediaTech(page).evaluate(v => v.readyState)).toBeGreaterThanOrEqual(2);
  await page.evaluate(() => { document.getElementById('video').vjs10.pause(); });

  // 1. Time slider direct keyboard controls (Home, ArrowRight, PageUp, PageDown, End) using adaptive 5s step for 120s clip.
  const timeSlider = page.locator('#video media-time-slider');
  await timeSlider.focus();
  await page.keyboard.press('Home');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentTime)).toBeCloseTo(0, 1);
  await page.keyboard.press('ArrowRight');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentTime)).toBeCloseTo(5, 1);
  await page.keyboard.press('PageUp');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentTime)).toBeCloseTo(15, 1);
  await page.keyboard.press('PageDown');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentTime)).toBeCloseTo(5, 1);
  await page.keyboard.press('End');
  await expect.poll(() => mediaTech(page).evaluate(v => v.currentTime)).toBeCloseTo(120, 0);

  // 2. Volume slider direct keyboard controls unmute automatically and clamp to [0, 1].
  await page.evaluate(() => {
    const p = document.getElementById('video').vjs10;
    p.volume(0.5);
    p.muted(true);
  });
  const volSlider = page.locator('#video media-volume-slider');
  await volSlider.focus();
  await page.keyboard.press('ArrowUp');
  expect(await mediaTech(page).evaluate(v => ({ muted: v.muted, vol: v.volume }))).toEqual({ muted: false, vol: 0.1 });
  await page.keyboard.press('PageUp');
  expect(await mediaTech(page).evaluate(v => v.volume)).toBeCloseTo(0.3, 2);
  await page.keyboard.press('End');
  expect(await mediaTech(page).evaluate(v => v.volume)).toBeCloseTo(1, 2);
  await page.keyboard.press('ArrowDown');
  expect(await mediaTech(page).evaluate(v => v.volume)).toBeCloseTo(0.9, 2);
  await page.keyboard.press('Home');
  expect(await mediaTech(page).evaluate(v => v.volume)).toBeCloseTo(0, 2);

  // 3. Speed menu opens, selects rate, and closes with Escape without closing player dialog.
  const speedBtn = page.locator('#video button.vjs-playback-rate');
  await speedBtn.click();
  await expect(speedBtn).toHaveAttribute('aria-expanded', 'true');
  await page.locator('#video .vjs-playback-rate .vjs-menu-item', { hasText: '1.5x' }).click();
  expect(await mediaTech(page).evaluate(v => v.playbackRate)).toBe(1.5);
  await expect(speedBtn).toHaveAttribute('aria-expanded', 'false');

  await speedBtn.focus();
  await page.keyboard.press('Enter');
  await expect(speedBtn).toHaveAttribute('aria-expanded', 'true');
  await page.keyboard.press('Escape');
  await expect(speedBtn).toHaveAttribute('aria-expanded', 'false');
  await expect(page.locator('#player-dialog')).toBeVisible();

  // 4. Clicking control bar does not trigger stage play toggle; mouseleave on video does not hide #player-close.
  await page.evaluate(() => { document.getElementById('video').vjs10.pause(); });
  await page.locator('#video .vjs-control-bar').click({ position: { x: 8, y: 8 } });
  expect(await mediaTech(page).evaluate(v => v.paused)).toBe(true);
  await page.evaluate(async () => {
    const p = document.getElementById('video').vjs10;
    await p.play();
    document.getElementById('video').dispatchEvent(new MouseEvent('mouseleave', { bubbles: false }));
  });
  await expect(page.locator('#player-dialog')).not.toHaveClass(/controls-idle/);
  await page.locator('#player-close').click();
  await expect(page.locator('#player-dialog')).toBeHidden();
  expect(f.errors).toEqual([]);
});

test('Video.js 10 emits media errors once and clears video src synchronously on reset', async ({ page }) => {
  const wav = wavFixture(6);
  const state = initialState();
  state.Downloads = {
    Children: [
      { Name: 'Good.mp4', Size: wav.length },
      { Name: 'Broken.mp4', Size: 128 },
    ],
  };
  const f = await fixture(page, {
    url: '/?view=library',
    media: false,
    state,
    mediaInfo: route => route.fulfill({
      json: { format: 'mov,mp4', duration: 6, streams: [{ index: 0, type: 'video', codec: 'h264', pixelFormat: 'yuv420p' }] },
    }),
  });
  await page.route('**/download/Good.mp4*', route => fulfillRange(route, wav, 'audio/wav'));
  await page.route('**/download/Broken.mp4*', route => route.fulfill({ status: 404, body: 'missing' }));

  // 1. Open valid file, attach error counter, then call reset() and verify src attribute clears synchronously.
  await page.locator('[data-key="Good.mp4"] .library-file-target').click();
  await expect.poll(() => mediaTech(page).evaluate(v => v.readyState)).toBeGreaterThanOrEqual(2);
  const resetResult = await page.evaluate(() => {
    const p = document.getElementById('video').vjs10;
    window.__vjsErrorCount = 0;
    p.on('error', () => { window.__vjsErrorCount += 1; });
    p.reset();
    return {
      hasSrcAttr: p.videoEl.hasAttribute('src'),
      currentSrcProp: p.src(),
    };
  });
  expect(resetResult).toEqual({ hasSrcAttr: false, currentSrcProp: '' });
  await page.waitForTimeout(200);
  expect(await page.evaluate(() => window.__vjsErrorCount)).toBe(0);
  await page.locator('#player-close').click();

  // 2. Open broken file and verify error fires exactly once (not duplicated by videoEl + hlsjsEl).
  await page.locator('[data-key="Broken.mp4"] .library-file-target').click();
  await expect(page.locator('#player-status')).toContainText('cannot play this file');
  await page.waitForTimeout(200);
  expect(await page.evaluate(() => window.__vjsErrorCount)).toBe(1);
  expect(f.errors).toEqual([]);
});

test('unified BT, eD2K and KAD search groups providers, switches protocol presets, renders badges and filters results locally', async ({ page }) => {
  const ed2kMerged = 'ed2k://|file|Interstellar.2014.1080p.mkv|2147483648|0123456789abcdef0123456789abcdef|/';
  const kadOnly = 'ed2k://|file|Interstellar.OST.flac|524288000|fedcba9876543210fedcba9876543210|/';
  const searchOptions = {
    kadContacts: 42,
    kadVerifiedContacts: 18,
    ed2kServers: 5,
    healthyTrackers: 8,
    categories: [
      { id: 2000, name: 'Movies' },
      { id: 3000, name: 'Audio' },
    ],
    providers: [
      { id: 'yts', name: 'YTS', protocol: 'bt', categories: [2000], domains: ['video'], status: 'healthy', weight: 92, latencyMs: 140 },
      { id: 'ed2k', name: 'eD2K Network', protocol: 'ed2k', categories: [2000, 3000], domains: ['video', 'archive'] },
      { id: 'kad', name: 'KAD Network', protocol: 'kad', categories: [2000, 3000], domains: ['video', 'archive'] },
    ],
  };
  let searchCalls = 0;
  const f = await fixture(page, {
    url: '/?view=discover',
    searchOptions,
    search: route => {
      searchCalls++;
      const url = new URL(route.request().url());
      const q = url.searchParams.get('q') || '';
      const providers = url.searchParams.getAll('provider');
      const allResults = [
        {
          name: 'Interstellar.2014.2160p.BluRay',
          magnet: 'magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&dn=Interstellar',
          provider: 'YTS',
          protocol: 'bt',
          protocols: ['bt'],
          size: 4294967296,
          seeders: 120,
          leechers: 15,
        },
        {
          name: 'Interstellar.2014.1080p.mkv',
          ed2k: ed2kMerged,
          provider: 'eD2K Network',
          protocol: 'ed2k',
          protocols: ['ed2k', 'kad'],
          size: 2147483648,
          seeders: 19,
          sources: 48,
          completeSources: 19,
        },
        {
          name: 'Interstellar.OST.flac',
          ed2k: kadOnly,
          provider: 'KAD Network',
          protocol: 'kad',
          protocols: ['kad'],
          size: 524288000,
          seeders: 11,
          sources: 11,
          completeSources: 0,
        },
      ];
      let results = allResults;
      if (q === 'BTOnly') {
        results = allResults.filter(r => r.protocol === 'bt');
      } else if (providers.length > 0) {
        const allowBT = providers.includes('yts');
        const allowP2P = providers.includes('ed2k') || providers.includes('kad');
        results = allResults.filter(r => (r.protocol === 'bt' ? allowBT : allowP2P));
      }
      return route.fulfill({ json: { results } });
    },
  });

  // 1. Provider panel groups P2P networks separately and shows live KAD nodes + eD2K server counts.
  await page.locator('#search-provider-summary').click();
  await expect(page.locator('#search-provider-list .search-provider-group')).toHaveCount(2);
  await expect(page.locator('#search-health-summary')).toContainText('KAD · 42 nodes');
  await expect(page.locator('#search-health-summary')).toContainText('5 eD2K servers');
  await expect(page.locator('.search-provider-choice[data-key="kad"]')).toContainText('42 nodes');
  await expect(page.locator('.search-provider-choice[data-key="ed2k"]')).toContainText('5 servers');

  // 2. Protocol preset switch selects only eD2K/KAD or BT providers and updates sort label.
  await page.locator('#search-protocol-switch [data-search-protocol="p2p"]').click();
  expect(await page.locator('#search-provider-list input:checked').evaluateAll(inputs => inputs.map(i => i.value))).toEqual(['ed2k', 'kad']);
  await expect(page.locator('#search-sort option[value="seeders"]')).toHaveText('Most sources');

  await page.locator('#search-protocol-switch [data-search-protocol="bt"]').click();
  expect(await page.locator('#search-provider-list input:checked').evaluateAll(inputs => inputs.map(i => i.value))).toEqual(['yts']);
  await expect(page.locator('#search-sort option[value="seeders"]')).toHaveText('Most seeders');

  await page.locator('#search-protocol-switch [data-search-protocol="all"]').click();
  expect(await page.locator('#search-provider-list input:checked')).toHaveCount(3);

  // 3. Search results render protocol badges, accurate eD2K/KAD source metrics, and filter locally without extra requests.
  await page.locator('#search-query').fill('Interstellar');
  await page.locator('#search-query').press('Enter');
  await expect(page.locator('#search-results .row')).toHaveCount(3);
  await expect(page.locator('#search-results .row').nth(0).locator('.search-proto-badge')).toHaveText('BT');
  await expect(page.locator('#search-results .row').nth(0)).toContainText('120 seeders');
  await expect(page.locator('#search-results .row').nth(1).locator('.search-proto-badge')).toHaveText('eD2K · KAD');
  await expect(page.locator('#search-results .row').nth(1)).toContainText('19 complete');
  await expect(page.locator('#search-results .row').nth(1)).toContainText('48 sources');
  await expect(page.locator('#search-results .row').nth(2).locator('.search-proto-badge')).toHaveText('KAD');
  await expect(page.locator('#search-results .row').nth(2)).toContainText('11 sources');

  const callsBeforeFilter = searchCalls;
  await expect(page.locator('#search-result-protocol-bar')).toBeVisible();
  await page.locator('#search-result-protocol-bar [data-result-protocol="p2p"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  await page.locator('#search-result-protocol-bar [data-result-protocol="bt"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  await page.locator('#search-result-protocol-bar [data-result-protocol="all"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(3);
  expect(searchCalls).toBe(callsBeforeFilter);

  // 4. Top network protocol switch also filters loaded All-network results in place without wiping them.
  await page.locator('#search-protocol-switch [data-search-protocol="bt"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  await expect(page.locator('#search-result-protocol-bar [data-result-protocol="bt"]')).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#search-protocol-switch [data-search-protocol="p2p"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  await expect(page.locator('#search-result-protocol-bar [data-result-protocol="p2p"]')).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#search-protocol-switch [data-search-protocol="all"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(3);
  expect(searchCalls).toBe(callsBeforeFilter);

  // 5. When All-network search returns only BT results, switching to eD2K/KAD preserves BT results on return.
  await page.locator('#search-query').fill('BTOnly');
  await page.locator('#search-query').press('Enter');
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  const callsAfterBTOnly = searchCalls;
  await page.locator('#search-protocol-switch [data-search-protocol="p2p"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(0);
  await expect(page.locator('#search-results .search-empty-filter')).toContainText('No results match the current filter.');
  await page.locator('#search-protocol-switch [data-search-protocol="all"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  expect(searchCalls).toBe(callsAfterBTOnly);

  // 6. Searching BT-only and then switching to eD2K/KAD automatically fetches P2P results.
  await page.locator('#search-query').fill('Interstellar');
  await page.locator('#search-protocol-switch [data-search-protocol="bt"]').click();
  await page.locator('#search-query').press('Enter');
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  const callsAfterScopedBT = searchCalls;
  await page.locator('#search-protocol-switch [data-search-protocol="p2p"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  expect(searchCalls).toBe(callsAfterScopedBT + 1);
  expect(f.errors).toEqual([]);
});

test('inline errors clear on edit, dismiss, and navigation, and subscriptions round-trip cleanly', async ({ page }) => {
  const subscriptions = [];
  const f = await fixture(page, {
    url: '/?view=library',
    searchOptions: {
      categories: [{ id: 2000, name: 'Movies' }, { id: 5070, name: 'Anime' }],
      providers: [
        { id: 'yts', name: 'YTS', protocol: 'bt', categories: [2000], domains: ['video'] },
        { id: 'nyaa', name: 'Nyaa', protocol: 'bt', categories: [5070], domains: ['anime'] },
      ],
    },
    search: route => route.fulfill({
      json: {
        results: [
          {
            name: 'Dune.2026.2160p.WEB-DL',
            magnet: 'magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb&dn=Dune',
            provider: 'YTS',
            protocol: 'bt',
            size: 6442450944,
            seeders: 80,
          },
        ],
      },
    }),
  });
  await page.route('**/api/subscriptions', async route => {
    const req = route.request();
    if (req.method() === 'GET') {
      return route.fulfill({ json: { items: subscriptions } });
    }
    if (req.method() === 'POST') {
      const body = req.postDataJSON();
      const idx = subscriptions.findIndex(item => item.id === body.id);
      const saved = {
        id: body.id || `sub_${subscriptions.length + 1}`,
        name: body.name,
        kind: body.kind,
        feedUrl: body.feedUrl || '',
        query: body.query || '',
        protocol: body.protocol || '',
        includeKeywords: typeof body.includeKeywords === 'string' ? body.includeKeywords : '',
        excludeKeywords: typeof body.excludeKeywords === 'string' ? body.excludeKeywords : '',
        minQuality: body.minQuality || 'any',
        intervalMinutes: body.intervalMinutes || 30,
        enabled: body.enabled !== false,
        autoDownload: body.autoDownload !== false,
        lastMatchCount: idx >= 0 ? subscriptions[idx].lastMatchCount : 0,
        lastMatchTitle: idx >= 0 ? subscriptions[idx].lastMatchTitle : '',
      };
      if (idx >= 0) subscriptions[idx] = saved;
      else subscriptions.push(saved);
      return route.fulfill({ json: saved });
    }
    return route.fulfill({ status: 204 });
  });
  await page.route('**/api/subscriptions/run', async route => {
    for (const rule of subscriptions) {
      rule.lastMatchCount = 2;
      rule.lastMatchTitle = 'Dune.2026.2160p.WEB-DL';
    }
    return route.fulfill({ json: { checked: subscriptions.length, matched: 2, added: 1, results: [] } });
  });

  // 1. Quick-add inline error is dismissible and clears on input or navigation.
  await page.locator('#torrent-source').fill('not-a-valid-link');
  await page.locator('#add-submit').click();
  await expect(page.locator('#add-dialog .dialog-error')).toBeVisible();
  await page.locator('#add-dialog .dialog-error-dismiss').click();
  await expect(page.locator('#add-dialog .dialog-error')).toHaveCount(0);

  await page.locator('#add-submit').click();
  await expect(page.locator('#add-dialog .dialog-error')).toBeVisible();
  await page.locator('#torrent-source').fill('magnet:?xt=urn:btih:1234');
  await expect(page.locator('#add-dialog .dialog-error')).toHaveCount(0);

  await page.locator('#torrent-source').fill('bad-again');
  await page.locator('#add-submit').click();
  await expect(page.locator('#add-dialog .dialog-error')).toBeVisible();
  await page.locator('.main-nav [data-view="discover"]').click();
  await page.locator('.main-nav [data-view="library"]').click();
  await expect(page.locator('#add-dialog .dialog-error')).toHaveCount(0);

  // 2. Resource search validation clears on edit and domain preset switches re-query instead of clearing results.
  await page.locator('.main-nav [data-view="discover"]').click();
  await page.locator('#search-query').fill('   ');
  await page.locator('#search-submit').click();
  await expect(page.locator('#search-status')).toContainText('2-200');
  await page.locator('#search-query').fill('Dune');
  await expect(page.locator('#search-status')).toHaveText('');
  await page.locator('#search-submit').click();
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  await page.locator('#search-domain-switch [data-search-domain="anime"]').click();
  await expect(page.locator('#search-results .row')).toHaveCount(1);

  // 3. Subscriptions form creates, displays, edits, and runs using canonical feedUrl/keywords/lastMatchTitle contract.
  await page.locator('#settings-button').click();
  await page.locator('[data-settings-tab="playback"]').click();
  await page.locator('#sub-name').fill('4K Sci-Fi RSS');
  await page.locator('#sub-url').fill('https://feeds.example.org/scifi.xml');
  await page.locator('#sub-include').fill('2160p, WEB-DL');
  await page.locator('#sub-exclude').fill('CAM');
  await page.locator('[data-settings-subscriptions="true"] button[type="submit"]').click();
  await expect(page.locator('[data-settings-subscriptions="true"]')).toContainText('https://feeds.example.org/scifi.xml');

  await page.locator('[data-settings-subscriptions="true"] button', { hasText: 'Edit' }).click();
  await expect(page.locator('#sub-url')).toHaveValue('https://feeds.example.org/scifi.xml');
  await expect(page.locator('#sub-include')).toHaveValue('2160p, WEB-DL');
  await page.locator('[data-settings-subscriptions="true"] button', { hasText: 'Cancel' }).click();

  await page.locator('[data-settings-subscriptions="true"] button', { hasText: 'Run now' }).click();
  await expect(page.locator('[data-settings-subscriptions="true"]')).toContainText('Checked 1 rules · 2 matched · 1 added.');
  await expect(page.locator('[data-settings-subscriptions="true"]')).toContainText('Latest match: Dune.2026.2160p.WEB-DL');
  await expect(page.locator('[data-settings-subscriptions="true"]')).toContainText('2 matched');
  expect(f.errors).toEqual([]);
});

test('settings tab errors stay isolated, diagnostics errors clear on collapse, subscriptions sync across views, and idle media polls avoid aria-busy flicker', async ({ page }) => {
  const subscriptions = [];
  let mediaPolls = 0;
  let previewPolls = 0;
  const mediaItem = {
    id: 'steady-film',
    fileName: 'Steady.Film.2026.mkv',
    size: 2147483648,
    contentState: 'ready',
    previewState: 'ready',
    previewCount: 1,
    decision: 'kept',
    deleteState: 'active',
    catalog: { id: 'tt7777777', kind: 'movie', name: 'Steady Film', year: 2026 },
  };
  const f = await fixture(page, {
    url: '/?view=settings',
    searchOptions: nativeSearchOptions(),
    search: route => route.fulfill({
      json: {
        results: [{
          name: 'Arrival.2026.2160p.WEB-DL',
          magnet: 'magnet:?xt=urn:btih:cccccccccccccccccccccccccccccccccccccccc&dn=Arrival',
          provider: 'YTS',
          protocol: 'bt',
          size: 6442450944,
          seeders: 42,
        }],
      },
    }),
    mutation: (route, url) => {
      if (url.pathname === '/api/configure') {
        return route.fulfill({ status: 400, body: 'Download directory must not overlap' });
      }
      return route.fulfill({ body: 'OK' });
    },
    mediaLibrary: (route, url) => {
      if (url.pathname === '/api/media-library') {
        mediaPolls++;
        return route.fulfill({ json: { items: [mediaItem] } });
      }
      if (url.pathname.endsWith('/previews')) {
        previewPolls++;
        return route.fulfill({ json: { status: 'ready', images: [{ index: 1, url: '/api/media-library/steady-film/previews/1' }] } });
      }
      return route.fulfill({ contentType: 'image/webp', body: '' });
    },
  });
  await page.route('**/api/diagnostics', route => route.fulfill({ status: 503, body: 'Diagnostics unavailable' }));
  await page.route('**/api/subscriptions*', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (req.method() === 'GET') {
      return route.fulfill({ json: { items: subscriptions } });
    }
    if (req.method() === 'POST') {
      const body = req.postDataJSON();
      const saved = {
        id: body.id || `sub_${subscriptions.length + 1}`,
        name: body.name,
        kind: body.kind,
        query: body.query || '',
        protocol: body.protocol || 'all',
        intervalMinutes: body.intervalMinutes || 30,
        enabled: body.enabled !== false,
        autoDownload: body.autoDownload !== false,
      };
      subscriptions.push(saved);
      return route.fulfill({ json: saved });
    }
    if (req.method() === 'DELETE') {
      const id = url.searchParams.get('id');
      const idx = subscriptions.findIndex(item => item.id === id);
      if (idx >= 0) subscriptions.splice(idx, 1);
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ status: 204 });
  });

  // 1. General settings save error stays inside #settings-panel-general and clears when switching tabs.
  await page.getByRole('button', { name: 'Save settings', exact: true }).click();
  await expect(page.locator('#settings-panel-general .dialog-error')).toContainText('must not overlap');
  await page.locator('[data-settings-tab="playback"]').click();
  await expect(page.locator('#settings-dialog .dialog-error')).toHaveCount(0);
  await page.locator('[data-settings-tab="general"]').click();
  await expect(page.locator('#settings-dialog .dialog-error')).toHaveCount(0);

  // 2. Diagnostics download failure uses error styling and clears when collapsing <details>.
  const diagnostics = page.locator('#settings-dialog details').filter({ has: page.locator('summary', { hasText: /^Diagnostics$/ }) });
  await diagnostics.locator('summary').click();
  await diagnostics.getByRole('button').click();
  await expect(diagnostics.getByRole('status')).toHaveClass(/torrent-error/);
  await expect(diagnostics.getByRole('status')).toContainText('Unable to download diagnostics');
  await diagnostics.locator('summary').click();
  await diagnostics.locator('summary').click();
  await expect(diagnostics.getByRole('status')).toHaveText('');

  // 3. Subscriptions created in Resource Search appear in Settings -> Playback without reload, and deleting syncs back.
  await page.locator('.main-nav [data-view="discover"]').click();
  await page.locator('#search-query').fill('Arrival');
  await page.locator('#search-submit').click();
  await expect(page.locator('#search-subscribe')).toBeVisible();
  await page.locator('#search-subscribe').click();
  await expect(page.locator('#search-subscribe')).toHaveText('Subscribed');

  await page.locator('#settings-button').click();
  await page.locator('[data-settings-tab="playback"]').click();
  await expect(page.locator('[data-settings-subscriptions="true"]')).toContainText('Arrival');
  await page.locator('[data-settings-subscriptions="true"] button', { hasText: 'Remove' }).click();
  await expect(page.locator('[data-settings-subscriptions="true"]')).not.toContainText('Arrival');

  await page.locator('.main-nav [data-view="discover"]').click();
  await expect(page.locator('#search-subscribe')).toHaveText('Subscribe');

  // 4. Media Library background polling with unchanged payload does not toggle aria-busy or re-fetch ready previews.
  await page.locator('.main-nav [data-view="media"]').click();
  await expect(page.locator('.media-list-card')).toContainText('Steady Film');
  await page.locator('.media-list-card').click();
  await expect.poll(() => previewPolls).toBe(1);
  const busyChanges = await page.evaluate(() => {
    window.__mediaBusyChanges = 0;
    const list = document.getElementById('media-list');
    new MutationObserver(records => {
      for (const r of records) {
        if (r.type === 'attributes' && r.attributeName === 'aria-busy') window.__mediaBusyChanges++;
      }
    }).observe(list, { attributes: true });
    return window.__mediaBusyChanges;
  });
  expect(busyChanges).toBe(0);
  const pollsBefore = mediaPolls;
  await expect.poll(() => mediaPolls, { timeout: 10000 }).toBeGreaterThan(pollsBefore);
  expect(await page.evaluate(() => window.__mediaBusyChanges)).toBe(0);
  expect(previewPolls).toBe(1);
  expect(f.errors).toEqual([]);
});

test('switching top tabs pauses and preserves active movie playback without restarting from 0:00', async ({ page }) => {
  const f = await previewFixture(page);
  const wav = wavFixture(60);
  await page.route('**/api/media-library/preview-film/content*', route => fulfillRange(route, wav, 'audio/wav'));
  await page.locator('[data-media-action="play"]').click();
  await expect(page.locator('#media-player-slot #player-dialog')).toBeVisible();
  await expect.poll(() => mediaTech(page).evaluate(video => video.readyState)).toBeGreaterThanOrEqual(2);
  await page.evaluate(() => {
    const v = document.querySelector('#video video');
    v.currentTime = 24;
  });
  await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThanOrEqual(23.5);

  // Switch away to Movies & TV, then Resource search, then back to Media library.
  await page.locator('.main-nav [data-view="movies"]').click();
  await expect(page.locator('#player-dialog')).toBeHidden();
  await expect.poll(() => mediaTech(page).evaluate(video => video.paused)).toBe(true);

  await page.locator('.main-nav [data-view="discover"]').click();
  await expect(page.locator('#player-dialog')).toBeHidden();

  await page.locator('.main-nav [data-view="media"]').click();
  await expect(page.locator('#media-player-slot #player-dialog')).toBeVisible();
  const resumedAt = await mediaTech(page).evaluate(video => video.currentTime);
  expect(resumedAt).toBeGreaterThanOrEqual(23.5);
  expect(f.errors).toEqual([]);
});

test('compatible HLS playback resumes via server startOffset and scrubs across full movie duration', async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('cloud-torrent:resume:item:preview-film', '1800');
  });
  const f = await previewFixture(page);
  f.state.Media = { Available: true };
  f.preview.items[0].fileName = 'Running.Man.2025.1080p.mkv';
  const pollsBefore = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(pollsBefore);
  await page.route('**/api/media/info*', route => route.fulfill({
    json: {
      duration: 7200,
      format: 'matroska,webm',
      streams: [
        { index: 0, type: 'video', codec: 'h264', width: 1920, height: 800 },
        { index: 1, type: 'audio', codec: 'ac3', language: 'ita', channels: 6 },
        { index: 2, type: 'audio', codec: 'ac3', language: 'eng', channels: 6, default: true },
      ],
    },
  }));
  await page.route('**/api/media-library/preview-film/content*', route => route.fulfill({ status: 415, body: 'unsupported' }));

  const prepareRequests = [];
  let jobCounter = 0;
  await page.route('**/api/media/prepare', async route => {
    const body = route.request().postDataJSON();
    prepareRequests.push(body);
    const id = `hls-job-${++jobCounter}`;
    await route.fulfill({
      json: {
        id,
        status: 'ready',
        url: `/media/${id}/index.m3u8`,
        startOffset: body.start || 0,
        directVideo: true,
        videoCodec: 'H264',
        audioCodec: 'AAC Cinema Stereo',
      },
    });
  });
  await page.route('**/api/media/jobs/*', async route => {
    if (route.request().method() === 'DELETE') return route.fulfill({ status: 204 });
    const id = route.request().url().split('/').pop();
    const req = prepareRequests[prepareRequests.length - 1] || {};
    return route.fulfill({
      json: {
        id,
        status: 'ready',
        url: `/media/${id}/index.m3u8`,
        startOffset: req.start || 0,
        directVideo: true,
      },
    });
  });
  await page.route('**/media/*/index.m3u8', route => route.fulfill({
    contentType: 'application/vnd.apple.mpegurl',
    body: '#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:4\n#EXT-X-PLAYLIST-TYPE:EVENT\n#EXTINF:4.0,\nseg0.ts\n',
  }));

  await page.locator('[data-media-action="play"]').click();
  await expect(page.locator('#media-player-slot #player-dialog')).toBeVisible();
  await expect.poll(() => prepareRequests.length).toBeGreaterThanOrEqual(1);
  expect(prepareRequests[0].start).toBe(1800);

  // Virtual timeline displays full 2:00:00 duration and 30:00 start offset.
  await expect(page.locator('#video .vjs-virtual-time-group')).toBeVisible();
  await expect(page.locator('#video .vjs-virtual-current')).toHaveText('30:00');
  await expect(page.locator('#video .vjs-virtual-duration')).toHaveText('2:00:00');

  // Hover at 65% and verify virtual tooltip displays the real movie timestamp (never overwritten by media-slider-value).
  const timeline = page.locator('#video .vjs-progress-holder');
  const box = await timeline.boundingBox();
  await page.mouse.move(box.x + box.width * 0.65, box.y + box.height / 2);
  await expect(page.locator('#video .vjs-virtual-tooltip')).toBeVisible();
  await expect(page.locator('#video .vjs-virtual-tooltip')).toContainText('1:1');

  // Click at 65% along the progress bar (~4680s = 1:18:00) to trigger server-side keyframe seek.
  await page.mouse.click(box.x + box.width * 0.65, box.y + box.height / 2);

  await expect.poll(() => prepareRequests.length).toBeGreaterThanOrEqual(2);
  expect(prepareRequests[1].start).toBeGreaterThan(4400);
  expect(prepareRequests[1].start).toBeLessThan(4950);
  await expect(page.locator('#video .vjs-virtual-current')).toContainText('1:1');
  expect(f.errors).toEqual([]);
});

test('web commercial features: mini-resume pill, global shortcuts, nerd stats, search refine & mobile pairing', async ({ page }) => {
  const f = await previewFixture(page);
  f.preview.items.push({
    ...f.preview.items[0],
    id: 'second-film',
    fileName: 'Alpha.2026.2160p.mkv',
    size: 4000000000,
    catalog: { ...f.preview.items[0].catalog, id: 'tt9999999', name: 'Alpha', year: 2026, rating: 9.2 },
  });
  const wav = wavFixture(60);
  await page.route('**/api/media-library/*/content*', route => fulfillRange(route, wav, 'audio/wav'));
  await page.route('**/api/search/options', route => route.fulfill({
    json: {
      categories: [{ id: 2000, name: 'Movies' }],
      providers: [{ id: 'p1', name: 'SiteA', categories: [2000], protocol: 'bt', status: 'healthy' }],
    },
  }));
  await page.route('**/api/search?*', route => route.fulfill({
    json: {
      results: [
        { name: 'Arrival.2016.2160p.HEVC.mkv', provider: 'SiteA', magnet: 'magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', size: 12_000_000_000, seeders: 40 },
        { name: 'Arrival.2016.720p.x264.mp4', provider: 'SiteA', magnet: 'magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', size: 1_200_000_000, seeders: 15 },
      ],
      more: false,
    },
  }));

  // 1. Media Library sorting & Surprise Me
  await page.locator('[data-media-action="back"]').click();
  await expect(page.locator('.media-list-card')).toHaveCount(2);
  await page.locator('#media-sort').selectOption('rating');
  await expect(page.locator('.media-list-card').first()).toContainText('Alpha');

  // 2. Play video -> toggle Stats for Nerds (Shift+D) -> switch tab -> verify Mini-Resume Pill & return
  await page.locator('.media-list-card').first().click();
  await page.locator('[data-media-action="play"]').click();
  await expect(page.locator('#media-player-slot #player-dialog')).toBeVisible();
  await expect.poll(() => mediaTech(page).evaluate(v => v.readyState)).toBeGreaterThanOrEqual(2);
  await page.locator('#video').focus();
  await page.keyboard.press('Shift+D');
  await expect(page.locator('#player-nerd-stats')).toBeVisible();
  await expect(page.locator('#player-nerd-stats-body')).toContainText('Direct Play');

  // Alt+2 switches to Resource search and reveals Mini-Resume Pill
  await page.locator('#player-nerd-stats-close').click();
  await page.locator('.main-nav [data-view="discover"]').click();
  await expect(page.locator('#mini-resume-pill')).toBeVisible();
  await expect(page.locator('#mini-resume-title')).toContainText('Alpha');

  // 3. Resource search: history chips + 0ms local refine + smallest-first sort
  await page.keyboard.press('/');
  await expect(page.locator('#search-query')).toBeFocused();
  await page.locator('#search-query').fill('Arrival');
  await page.locator('#search-submit').click();
  await expect(page.locator('#search-results .row')).toHaveCount(2);
  await expect(page.locator('#search-history-bar')).toContainText('Arrival');

  await page.locator('#search-sort').selectOption('size-asc');
  await expect(page.locator('#search-results .row').first()).toContainText('720p');

  await page.locator('#search-result-refine').fill('2160p hevc');
  await expect(page.locator('#search-results .row')).toHaveCount(1);
  await expect(page.locator('#search-results .row').first()).toContainText('2160p');

  // 4. Settings: Mobile App Pairing link lives solely under Ecosystem and never exposes credentials (#45)
  await page.locator('#settings-button').click();
  await page.locator('#settings-tab-ecosystem').click();
  const pairingVal = await page.locator('#mobile-pairing-uri').inputValue();
  expect(pairingVal).toMatch(/^cloudtorrent:\/\/connect\?url=http/);
  expect(pairingVal).not.toContain('pass=');

  // 5. Clicking Mini-Resume Pill returns directly to the active player in Media Library
  await page.locator('#mini-resume-return').click();
  await expect(page.locator('#media-player-slot #player-dialog')).toBeVisible();
  await expect(page.locator('#mini-resume-pill')).toBeHidden();

  // 6. Fullscreen playback hides mouse cursor when idle and restores it on mouse movement
  await page.evaluate(() => {
    const v = document.getElementById('video');
    v.classList.add('vjs-fullscreen', 'vjs-playing');
    v.vjs10.userActive(false);
    document.getElementById('player-dialog').classList.add('controls-idle');
  });
  await expect(page.locator('#video')).toHaveCSS('cursor', 'none');
  await expect(mediaTech(page)).toHaveCSS('cursor', 'none');
  await page.locator('#video').dispatchEvent('pointermove', { bubbles: true, clientX: 200, clientY: 200 });
  await expect(page.locator('#player-dialog')).not.toHaveClass(/controls-idle/);
  await expect(page.locator('#video')).not.toHaveCSS('cursor', 'none');
  expect(f.errors).toEqual([]);
});

test('commercial UI refactor: grouped settings search, downloads workbench, Cmd+K palette, profile switcher & continue rail', async ({ page }) => {
  const f = await fixture(page, {
    url: '/?view=media',
    media: true,
    watchHistory: route => route.fulfill({
      json: {
        items: [{ key: 'm-alpha', itemId: 'm-alpha', path: 'Movies/Alpha.2024.1080p.mkv', title: 'Alpha Cinema', position: 600, duration: 1200, completed: false, updatedAt: Date.now() }],
      },
    }),
    mediaLibrary: (route, url) => route.fulfill({
      json: url.pathname === '/api/media-library' ? {
        items: [{
          id: 'm-alpha',
          fileName: 'Alpha.2024.1080p.mkv',
          relativePath: 'Movies/Alpha.2024.1080p.mkv',
          contentURL: '/api/media-library/m-alpha/file',
          fileSize: 1_500_000_000,
          modifiedAt: new Date().toISOString(),
          libraryTitle: 'Alpha Cinema',
          libraryCategory: 'movie',
          storageState: 'stored',
          contentState: 'ready',
          mediaType: 'video',
          decision: 'keep',
          deleteState: 'active',
          previewState: 'ready',
          catalog: { name: 'Alpha Cinema', year: 2024, kind: 'movie', poster: '/cloud-favicon.png' },
        }],
        locations: [{ id: 'media-1', name: 'Movies', path: '/srv/media' }],
      } : { status: 'ready', images: [] },
    }),
  });
  await page.route('**/api/profiles', route => route.fulfill({
    status: 200,
    contentType: 'application/json',
    body: JSON.stringify({
      profiles: [
        { id: 'default', name: 'Admin', avatar: '🎬', role: 'admin', hasPin: false },
        { id: 'kids', name: 'Kids', avatar: '🧸', role: 'kid', hasPin: false },
      ],
    }),
  }));
  await page.route('**/api/media-library/batch-import/preview', route => route.fulfill({
    status: 200,
    contentType: 'application/json',
    body: JSON.stringify({ ready: [], skipped: [] }),
  }));
  await page.route('**/api/transfer-history*', route => route.fulfill({
    status: 200,
    contentType: 'application/json',
    body: JSON.stringify({ items: [{ id: 'h1', name: 'Alpha.2024.1080p.mkv', size: 1_500_000_000, outcome: 'completed', finishedAt: Date.now() }] }),
  }));

  // 1. Media Library Continue Watching filter + collapsible Filter Drawer + Active Filter Chips (#33, #37)
  await expect(page.locator('#media-filter-continue')).toBeVisible();
  await expect(page.locator('#media-filter-continue-count')).toHaveText('1');
  await expect(page.locator('#media-filter-options')).toBeHidden();
  await page.locator('#media-more-filters').click();
  await expect(page.locator('#media-filter-options')).toBeVisible();
  await expect(page.locator('#media-filter-missing-sub')).toBeVisible();
  await page.locator('#media-filter-favorites').click();
  await expect(page.locator('#media-active-chips')).toBeVisible();
  await expect(page.locator('#media-filter-badge')).toHaveText('1');
  await page.locator('#media-active-chips [data-clear-facet="all"]').click();
  await expect(page.locator('#media-active-chips')).toBeHidden();

  // 2. Topbar Profile Switcher (#32)
  await page.locator('#profile-switcher-btn').click();
  await expect(page.locator('#profile-switcher-menu')).toBeVisible();
  await page.locator('#profile-switcher-menu button', { hasText: 'Kids' }).click();
  await expect(page.locator('#profile-switcher-avatar')).toHaveText('🧸');

  // 3. Global Ctrl+K Command Palette navigates directly to Settings section (#32, #35)
  await page.keyboard.press('Control+k');
  await expect(page.locator('.cmdk-panel')).toBeVisible();
  await page.locator('.cmdk-input').fill('Disk guardian');
  await page.locator('.cmdk-item', { hasText: 'Disk guardian & cleanup' }).click();
  await expect(page.locator('#settings-dialog')).toBeVisible();
  await expect(page.locator('#settings-overview-strip')).toBeVisible();
  await expect(page.locator('#settings-tab-storage')).toHaveAttribute('aria-selected', 'true');

  // 4. Settings live search filters sidebar tabs & single dirty-state indicator highlights unsaved edits (#30, #35, #45)
  await page.locator('#settings-search').fill('audit');
  await expect(page.locator('#settings-tab-security')).toBeVisible();
  await expect(page.locator('#settings-tab-general')).toBeHidden();
  await page.locator('#settings-search').fill('');
  await page.locator('#settings-tab-general').click();
  await page.locator('#config-directory').fill('/tmp/custom-downloads');
  await expect(page.locator('#settings-save-status')).toHaveAttribute('data-dirty', 'true');
  await expect(page.locator('#settings-save-status')).toHaveText('Unsaved changes');
  await page.locator('#settings-dialog [data-close]').first().click();

  // 5. Downloads Workbench opens right-side slide-over sheet drawer with single consolidated trigger (#31, #36, #41, #46)
  await page.locator('.main-nav [data-view="library"]').click();
  await expect(page.locator('#downloads-workbench-trigger')).toBeVisible();
  await page.locator('#downloads-workbench-trigger').click();
  await expect(page.locator('.workbench-sheet')).toBeVisible();
  await page.locator('.workbench-sheet-tabs button', { hasText: 'Transfer history' }).click();
  await expect(page.locator('.workbench-drawer')).toContainText('Alpha.2024.1080p.mkv');
  await page.keyboard.press('Escape');
  await expect(page.locator('.workbench-sheet')).toHaveCount(0);

  // 6. Mobile bottom navigation bar sits flush against viewport bottom with zero floating gap
  await page.setViewportSize({ width: 390, height: 844 });
  const navBox = await page.locator('.main-nav').boundingBox();
  expect(navBox.x).toBe(0);
  expect(Math.round(navBox.width)).toBe(390);
  expect(Math.round(navBox.y + navBox.height)).toBe(844);
  expect(f.errors).toEqual([]);
});





