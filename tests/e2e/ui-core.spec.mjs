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

for (const language of ['en', 'zh-CN']) test(`diagnostics download preserves settings drafts and recovers after errors (${language})`, async ({ page }) => {
  const f = await fixture(page, { language });
  const reference = 'abcd'.repeat(8);
  let attempts = 0;
  const report = { version: 'test-version', health: { Ready: true }, http: { Total: 5 } };
  await page.route('**/api/diagnostics', route => ++attempts <= 2 ?
    route.fulfill({ status: 503, body: 'Internal server error', headers: { 'X-Request-ID': reference } }) :
    route.fulfill({ json: report }));
  await page.locator('#settings-button').click();
  await page.locator('#config-directory').fill('./unsaved-downloads');
  const disclosure = page.locator('#settings-dialog details').filter({
    has: page.locator('summary', { hasText: language === 'zh-CN' ? /^诊断$/ : /^Diagnostics$/ }),
  });
  await disclosure.locator('summary').click();
  const button = disclosure.getByRole('button', { name: language === 'zh-CN' ? /^下载诊断报告$/ : /^Download diagnostics$/ });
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
  const downloadBtn = disclosure.getByRole('button', { name: /^Download diagnostics$/ });
  await downloadBtn.click();
  await expect(disclosure.getByRole('status')).toContainText('Unable to download diagnostics');
  await expect(downloadBtn).toBeEnabled();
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
  await page.locator('#config-directory').fill('./downloads-saving');
  await page.getByRole('button', { name: 'Save settings', exact: true }).click();
  await expect.poll(() => !!release).toBe(true);
  await page.locator('.main-nav [data-view="movies"]').click();
  await page.getByRole('radio', { name: '中文', exact: true }).click();
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  await expect(page.locator('#settings-dialog')).toBeVisible();
  await expect(page.locator('#notice')).toContainText('Wait for settings to finish saving');
  release();
  await expect(page.locator('#notice')).toContainText('Server settings saved');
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
    await page.locator('#config-directory').fill('./downloads-font-check');
    await expect(page.locator('.settings-grid label').first()).toHaveCSS('font-weight', '500');
    await expect(page.locator('#config-directory')).toHaveCSS('font-weight', '400');
    await expect(page.locator('.settings-grid small').first()).toHaveCSS('font-weight', '400');
    const save = page.locator('#settings-form [type="submit"]');
    await expect(save).toBeVisible();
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
    await expect(page.locator('#library .row-meta').first()).toHaveCSS('font-weight', '400');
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
  await page.locator('#config-directory').fill('./downloads-fallback');
  const save = page.locator('#settings-form [type="submit"]');
  await expect(save).toHaveText('保存设置');
  await expect(save).toHaveCSS('font-weight', '600');
  await expect(save).toBeEnabled();
  expect((await save.boundingBox()).height).toBeGreaterThanOrEqual(40);
  await save.click();
  await expect(page.locator('#notice')).toContainText('服务器设置已保存');
  expect(f.calls.some(call => call.path === '/api/configure' && call.method === 'POST')).toBe(true);
  await page.locator('#settings-dialog .settings-page-heading [data-close]').click();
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
