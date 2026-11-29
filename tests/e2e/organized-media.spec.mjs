import { test, expect } from '@playwright/test';
import { organizedFixture } from './organized-fixtures.mjs';
async function inspect(page, folder = false) {
  if (folder) {
    await page.locator('#library .file-actions-toggle').click();
    await page.locator('[data-action="file-review"]').click();
  } else await page.locator('#library .library-file-target').click();
  await expect(page.locator('#file-media-inspector')).toBeVisible();
  await expect(page.locator('#library-view')).toBeHidden();
}

for (const width of [390, 1440]) for (const language of ['en', 'zh-CN']) for (const folder of [false, true]) {
  test(`file manager has one selected import workflow, not repeated ${folder ? 'folder' : 'file'} prompts at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await organizedFixture(page, { language, folder, downloadCount: 6, metadata: true });
    const importTitle = language === 'en' ? 'Organize & import' : '整理并入库';
    const inspectLabel = language === 'en' ? 'Inspect media' : '检查影音';
    const menus = page.locator('#library .file-action-list');
    await expect(page.locator('#library > .library-entry')).toHaveCount(6);
    await expect(page.locator('[data-action="file-import"]')).toHaveCount(0);
    await expect(page.getByText(importTitle, { exact: true })).toHaveCount(0);
    await expect(page.locator('.file-action-list:visible')).toHaveCount(0);
    // Closed menus also stay hidden without the browser's native popover styling.
    await menus.evaluateAll(nodes => nodes.forEach(node => node.removeAttribute('popover')));
    await expect(page.locator('.file-action-list:visible')).toHaveCount(0);
    await menus.evaluateAll(nodes => nodes.forEach(node => node.setAttribute('popover', 'auto')));
    const triggers = page.locator('#library .file-actions-toggle');
    await triggers.first().click();
    await expect(page.locator('.file-action-list:visible')).toHaveCount(1);
    await expect(page.getByRole('menuitem', { name: inspectLabel, exact: true })).toBeVisible();
    await expect(page.getByText(importTitle, { exact: true })).toHaveCount(0);
    await triggers.nth(1).focus();
    await triggers.nth(1).press('Enter');
    await expect(page.locator('.file-action-list:visible')).toHaveCount(1);
    await page.getByRole('menuitem', { name: inspectLabel, exact: true }).click();
    await expect(page.locator('#file-media-inspector')).toBeVisible();
    await expect(page.locator('.preview-frame img')).toHaveCount(12);
    await expect(page.locator('.media-import-editor')).toHaveCount(1);
    await expect(page.getByRole('heading', { name: importTitle, exact: true })).toHaveCount(1);
    await expect(page.locator('.media-import-fields select').last()).toHaveValue(folder ? 'folder' : 'file');
    await expect(page.locator('.file-action-list:visible')).toHaveCount(0);
    const title = page.locator('.media-import-editor input').first();
    await title.fill('User edited title');
    for (let attempt = 0; attempt < 2; attempt++) {
      await page.locator('#media-actions-toggle').click();
      await page.locator('[data-media-action="request-delete"]').click();
      await page.locator('[data-media-action="cancel-delete"]').click();
      await expect(page.locator('.media-import-editor')).toHaveCount(1);
      await expect(page.locator('.media-description')).toHaveCount(1);
      await expect(title).toHaveValue('User edited title');
    }
    expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
}

for (const language of ['en', 'zh-CN']) {
  test(`import scope and shared subtitle hint explain selective movement (${language})`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 844 });
    const f = await organizedFixture(page, { language, folder: true, importRequest: (route, url, main) =>
      route.fulfill({ json: { naming: main.organization, scope: 'folder', destination: '/media',
        files: [{ id: main.id, source: main.fileName, target: 'Movies/The Matrix (1999)/The.Matrix.1999.mkv', category: 'movie' }],
        subtitles: [{ id: main.id, source: 'The.Matrix.en.srt', target: 'Movies/The Matrix (1999)/The.Matrix.1999.en.srt', category: 'movie' }],
        token: 'a'.repeat(64) } }) });
    await inspect(page, true);
    const scope = page.locator('.media-import-fields select').last();
    await expect(scope.locator('option[value="folder"]')).toHaveText(language === 'en' ?
      'Eligible media in the whole download folder' : '整个下载文件夹中符合条件的影音');
    await page.locator('.media-import-editor button[type="submit"]').click();
    await expect(page.locator('.media-import-plan')).toContainText(language === 'en' ?
      'Shared copies stay in downloads' : '原字幕副本会保留');
    await expect(page.locator('.media-import-plan > ul li')).toHaveCount(2);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
    expect(f.errors).toEqual([]);
  });

  test(`folder preview explains excluded files without importing them (${language})`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 844 });
    const f = await organizedFixture(page, { language, folder: true, importRequest: (route, url, main) =>
      route.fulfill({ json: { naming: main.organization, scope: 'folder', destination: '/media',
        files: [{ id: main.id, source: main.fileName, target: 'Movies/The Matrix (1999)/The.Matrix.1999.mkv', category: 'movie' }],
        skipped: [
          { source: 'extras/trailer.mp4', reason: 'Clips, samples, trailers and featurettes stay in downloads.' },
          { source: 'soundtrack.flac', reason: 'Not a movie or TV episode; left in downloads.' },
          { source: 'holiday.mp4', reason: 'Movie or TV identity is unconfirmed; left in downloads.' },
        ], token: 'a'.repeat(64) } }) });
    await inspect(page, true);
    await page.locator('.media-import-editor button[type="submit"]').click();
    await expect(page.locator('.media-import-plan > ul li')).toHaveCount(1);
    const skipped = page.locator('.media-import-skipped');
    await expect(skipped.locator('li')).toHaveCount(3);
    await expect(skipped.locator('h4')).toHaveText(language === 'en' ? 'Left in downloads' : '留在下载目录');
    await expect(skipped).toContainText(language === 'en' ? 'identity is unconfirmed' : '电影或剧集信息未确认');
    expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
    const layout = await page.evaluate(() => ({
      fits: document.documentElement.scrollWidth <= innerWidth,
      overflow: [...document.querySelectorAll('body *')].filter(node => node.getBoundingClientRect().right > innerWidth + 1)
        .slice(0, 12).map(node => ({ tag: node.tagName, class: node.className, right: node.getBoundingClientRect().right })),
    }));
    expect(layout.fits, JSON.stringify(layout.overflow)).toBe(true);
    expect(f.errors).toEqual([]);
  });

  test(`known clip rejection stays inline and cannot be confirmed (${language})`, async ({ page }) => {
    const f = await organizedFixture(page, { language, importRequest: route =>
      route.fulfill({ status: 409, body: 'Clips, samples, trailers and featurettes stay in downloads.' }) });
    await inspect(page);
    await page.locator('.media-import-editor button[type="submit"]').click();
    await expect(page.locator('.media-import-editor [role="alert"]'))
      .toHaveText(language === 'en' ? 'Clips, samples, trailers and featurettes stay in downloads.' : '片段、样片、预告片和花絮留在下载目录。');
    await expect(page.locator('.media-import-plan')).toHaveCount(0);
    expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
    expect(f.main.storageState).toBe('staged');
    expect(f.errors).toEqual([]);
  });
}

for (const width of [320, 390, 1440]) for (const language of ['en', 'zh-CN']) {
  test(`stored-only categorized gallery and full-page details at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await organizedFixture(page, { language });
    await page.locator('.main-nav [data-view="media"]').click();
    await expect(page.locator('.media-list-card')).toHaveCount(3);
    await expect(page.locator('.media-list-card .media-status-badge')).toHaveText([
      language === 'en' ? 'Ready' : '已就绪',
      language === 'en' ? 'Ready' : '已就绪',
      language === 'en' ? 'Ready' : '已就绪',
    ]);
    const cardBadgeStyles = await page.locator('.media-list-card .media-status-badge').evaluateAll(nodes => nodes.map(node => ({
      color: getComputedStyle(node).color,
      backgroundColor: getComputedStyle(node).backgroundColor,
    })));
    expect(cardBadgeStyles.every(style => style.color === 'rgb(255, 255, 255)' && style.backgroundColor !== 'rgba(0, 0, 0, 0)')).toBe(true);
    await expect(page.locator('#media-detail')).toBeHidden();
    await expect(page.locator('[data-media-id="staged"]')).toHaveCount(0);
    expect(f.calls.filter(call => call.path === '/api/media-library').every(call => call.query.includes('storage=stored'))).toBe(true);
    for (const [category, id] of [['movie', 'stored-0'], ['series', 'stored-1'], ['music', 'stored-2']]) {
      await page.locator(`[data-media-filter="${category}"]`).click();
      await expect(page.locator('.media-list-card')).toHaveCount(1);
      await page.locator(`[data-media-id="${id}"]`).click();
      await expect(page.locator('#media-list')).toBeHidden();
      await expect(page.locator('#media-detail')).toBeVisible();
      await expect(page.locator('#media-detail .media-storage-state')).toHaveText(language === 'en' ? 'Stored' : '已入库');
      const detailBadgeColors = await page.locator('#media-detail .media-storage-state, #media-detail .media-storage-overview .media-status-badge')
        .evaluateAll(nodes => nodes.map(node => getComputedStyle(node).color));
      expect(detailBadgeColors.every(color => color === 'rgb(255, 255, 255)')).toBe(true);
      await expect(page.locator('.media-import-editor, [data-media-action="keep"], [data-media-action="keep-group"]')).toHaveCount(0);
      await page.locator('[data-media-action="back"]').click();
      await expect(page.locator(`[data-media-id="${id}"]`)).toBeFocused();
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });

  test(`file inspection previews names and explicitly imports at ${width}px (${language})`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await organizedFixture(page, { language });
    await inspect(page);
    const editor = page.locator('.media-import-editor');
    await expect(editor).toBeVisible();
    await expect(editor.locator('select').first().locator('option')).toHaveCount(2);
    expect(await editor.locator('select').first().locator('option')
      .evaluateAll(options => options.map(option => option.value))).toEqual(['movie', 'series']);
    const scope = editor.locator('select').last();
    const scopeControl = scope.locator('..').locator('.custom-select-button');
    await scope.evaluate(select => select.focus());
    await expect(scopeControl).toBeFocused();
    await scope.locator('..').click({ position: { x: 10, y: 8 } });
    await expect(scopeControl).toBeFocused();
    await expect(page.getByRole('listbox')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('.preview-frame img')).toHaveCount(12);
    await expect(page.locator('.main-nav [data-view="library"]')).toHaveAttribute('aria-current', 'page');
    const year = editor.getByLabel(language === 'en' ? 'Release year' : '发行年份', { exact: true });
    await expect(year).toHaveValue('1999');
    await editor.locator('button[type="submit"]').click();
    await expect(page.locator('.media-import-plan')).toContainText('The.Matrix.1999.1080p.BluRay.x264.mkv');
    await expect(page.locator('.media-import-plan li strong')).not.toContainText('SPARKS');
    expect(f.calls.filter(call => call.method === 'POST')).toHaveLength(0);
    await year.fill('2000');
    await expect(page.locator('.media-import-plan')).toHaveCount(0);
    await year.fill('1999');
    await editor.locator('button[type="submit"]').click();
    const confirming = editor.locator('.media-import-plan button');
    await confirming.click();
    await expect(page.locator('#file-media-inspector .inline-alert.success')).toBeVisible();
    await expect(editor).toHaveCount(0);
    await expect(page.locator('.preview-frame img')).toHaveCount(12);
    const posted = f.calls.find(call => call.method === 'POST' && call.path.endsWith('/import'));
    expect(JSON.parse(posted.body)).toMatchObject({ scope: 'file', naming: { title: 'The Matrix', year: 1999, codec: 'x264' }, token: 'a'.repeat(64) });
    await page.locator('[data-media-action="open-stored"]').click();
    await expect(page.locator('#media-detail')).toContainText('The Matrix');
    await expect(page.locator('#file-media-inspector')).toBeHidden();
    await expect(page.locator('.media-import-editor')).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    expect(f.errors).toEqual([]);
  });
}

for (const language of ['en', 'zh-CN']) {
  test(`organized titles and TV facts use the confirmed naming (${language})`, async ({ page }) => {
    const f = await organizedFixture(page, { language });
    Object.assign(f.items[2], {
      libraryTitle: 'Edited show', catalog: { name: 'Original show', kind: 'series', season: 1, episode: 2 },
      organization: { category: 'series', title: 'Edited show', season: 0, episode: 1, episodeTitle: 'Special', year: 2026 },
    });
    await page.locator('.main-nav [data-view="media"]').click();
    await page.locator('[data-media-filter="series"]').click();
    await page.locator('[data-media-id="stored-1"]').click();
    await expect(page.locator('.media-detail-header h2')).toHaveText('Edited show');
    await expect(page.locator('.media-detail-facts')).toContainText('2026 · S00E01 · Special');
    await expect(page.locator('.media-detail-header .eyebrow')).toHaveText(language === 'en' ? 'TV SERIES' : '电视剧');
    expect(f.errors).toEqual([]);
  });

  test(`folder action opens inline whole-folder naming rather than library (${language})`, async ({ page }) => {
    const f = await organizedFixture(page, { language, folder: true });
    await inspect(page, true);
    const scope = page.locator('.media-import-fields select').last();
    await expect(scope).toHaveValue('folder');
    await page.locator('.media-import-editor button[type="submit"]').click();
    expect(f.calls.find(call => call.path.endsWith('/import')).query).toContain('scope=folder');
    await scope.selectOption('parent');
    await expect(page.locator('.media-import-plan')).toHaveCount(0);
    await page.locator('[data-media-action="back"]').click();
    await expect(page.locator('#library-view')).toBeVisible();
    await expect(page.locator('#library .file-actions-toggle')).toBeFocused();
    await expect(page.locator('#media-view')).toBeHidden();
    expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
    expect(f.errors).toEqual([]);
  });

  test(`audio suggestions use tags and make failures recoverable (${language})`, async ({ page }) => {
    let fail = true;
    const f = await organizedFixture(page, { language, audio: true, suggest: route =>
      route.fulfill(fail ? { status: 503, body: 'Tag reader offline' } :
        { json: { category: 'music', title: 'Tagged song', artist: 'Tagged artist', album: 'Tagged album', track: 2, disc: 1 } }) });
    await inspect(page);
    await expect(page.locator('.media-import-editor [role="alert"]')).toContainText('Tag reader offline');
    await expect(page.locator('.media-import-editor select').first()).toBeDisabled();
    await expect(page.locator('.media-import-editor')).not.toContainText(language === 'en' ? 'Video filenames' : '视频文件名');
    await expect(page.locator('.media-import-editor')).toContainText(language === 'en' ? 'Music is organized by artist and album' : '音乐按艺术家和专辑整理');
    expect(await page.locator('.media-import-editor select').first().locator('option')
      .evaluateAll(options => options.map(option => option.value))).toEqual(['music']);
    await expect(page.locator('.preview-frame')).toHaveCount(0);
    await expect(page.locator('.media-import-editor button[type="submit"]')).toBeEnabled();
    await page.locator('[data-media-action="back"]').click();
    fail = false;
    await inspect(page);
    await expect(page.locator('.media-import-editor input').nth(0)).toHaveValue('Tagged song');
    await expect(page.locator('.media-import-editor input').nth(1)).toHaveValue('Tagged artist');
    await expect(page.locator('.media-import-editor input').nth(2)).toHaveValue('Tagged album');
    expect(f.suggested()).toBe(true);
    expect(f.calls.filter(call => call.path.endsWith('/previews'))).toHaveLength(0);
    expect(f.errors).toEqual([]);
  });

  test(`import conflicts and stale plans require a fresh preview (${language})`, async ({ page }) => {
    let failPreview = true, previewCount = 0;
    const f = await organizedFixture(page, { language, importRequest: (route, url) => {
      if (route.request().method() === 'POST') return route.fulfill({ status: 409, body: 'The import plan changed; preview again' });
      previewCount++;
      if (failPreview) return route.fulfill({ status: 409, body: 'Destination already exists' });
      return route.fulfill({ json: { naming: f.main.organization, scope: 'file', destination: '/media', files: [
        { id: 'staged', source: f.main.fileName, target: 'Movies/The Matrix (1999)/The.Matrix.1999.mkv', category: 'movie' },
      ], token: 'a'.repeat(64) } });
    } });
    await inspect(page);
    const editor = page.locator('.media-import-editor');
    await editor.locator('button[type="submit"]').click();
    await expect(editor.getByRole('alert')).toContainText('Destination already exists');
    await expect(page.locator('.media-import-plan')).toHaveCount(0);
    failPreview = false;
    await editor.locator('button[type="submit"]').click();
    await editor.locator('.media-import-plan button').click();
    await expect(editor.getByRole('alert')).toContainText('plan changed');
    await expect(page.locator('.media-import-plan')).toHaveCount(0);
    expect(previewCount).toBe(2);
    expect(f.main.storageState).toBe('staged');
    expect(f.errors).toEqual([]);
  });
}

test('gallery fills desktop height, cards do not overlap, and Back preserves scrolling', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 600 });
  const f = await organizedFixture(page, { count: 60 });
  await page.locator('.main-nav [data-view="media"]').click();
  const list = page.locator('#media-list');
  await expect(list.locator('.media-list-card')).toHaveCount(60);
  const geometry = await list.evaluate(node => {
    const bounds = node.getBoundingClientRect(), cards = [...node.children].map(card => card.getBoundingClientRect());
    return { width: bounds.width, bottom: bounds.bottom, overflow: node.scrollHeight - node.clientHeight,
      overlaps: cards.some((a, i) => cards.some((b, j) => j > i && a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top)) };
  });
  expect(geometry.width).toBeGreaterThan(1000);
  expect(geometry.bottom).toBeGreaterThan(550);
  expect(geometry.overlaps).toBe(false);
  expect(geometry.overflow).toBeGreaterThan(100);
  await list.evaluate(node => {
    const first = node.firstElementChild.getBoundingClientRect();
    const nextRow = [...node.children].find(card => card.getBoundingClientRect().top > first.top + 1);
    node.scrollTop = Math.floor(nextRow.getBoundingClientRect().top - node.getBoundingClientRect().top);
  });
  const visibleIndex = await list.evaluate(node => {
    const bounds = node.getBoundingClientRect();
    return [...node.children].findIndex(card => {
      const rect = card.getBoundingClientRect();
      return rect.top >= bounds.top && rect.bottom <= bounds.bottom;
    });
  });
  expect(visibleIndex).toBeGreaterThanOrEqual(0);
  const before = await list.evaluate(node => node.scrollTop);
  expect(before).toBeGreaterThan(0);
  await list.locator('.media-list-card').nth(visibleIndex).click();
  await expect(list).toBeHidden();
  await page.locator('[data-media-action="back"]').click();
  expect(await list.evaluate(node => node.scrollTop)).toBe(before);
  expect(await page.evaluate(() => scrollY)).toBe(0);
  expect(f.errors).toEqual([]);
});

test('completed catalog title opens staged inspection, not a stored library item', async ({ page }) => {
  const f = await organizedFixture(page);
  await page.route('**/api/movies', route => route.fulfill({ json: { movies: [{
    id: 'tt1234567', name: 'The Matrix', year: 1999, published: new Date().toISOString(), searchQuery: 'The Matrix 1999',
  }], updatedAt: new Date().toISOString() } }));
  await page.route('**/api/acquisitions', route => route.fulfill({ json: { titles: [{
    catalogId: 'tt1234567', kind: 'movie', state: 'library', storageState: 'staged', itemId: f.main.id,
  }] } }));
  await page.locator('.main-nav [data-view="movies"]').click();
  await expect(page.locator('.movie-card')).toContainText('Staged');
  await page.locator('.movie-card-open').click();
  const inspectButton = page.locator('#movie-dialog [data-action="catalog-existing"]');
  await expect(inspectButton).toHaveText('Inspect downloaded file');
  await inspectButton.click();
  await expect(page.locator('#file-media-inspector')).toBeVisible();
  await expect(page.locator('.media-import-editor')).toBeVisible();
  await expect(page.locator('#media-view')).toBeHidden();
  expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});

test('slow naming preview is canceled when inspection is left', async ({ page }) => {
  let release;
  const f = await organizedFixture(page, { importRequest: async route => {
    await new Promise(resolve => { release = resolve; });
    await route.fulfill({ status: 409, body: 'Old preview response' }).catch(() => {});
  } });
  await inspect(page);
  await page.locator('.media-import-editor button[type="submit"]').click();
  await expect.poll(() => typeof release).toBe('function');
  await page.locator('.main-nav [data-view="movies"]').click();
  release();
  await expect(page.locator('#file-media-inspector')).toBeHidden();
  await expect(page.locator('#notice')).not.toContainText('Old preview response');
  expect(f.calls.filter(call => call.method !== 'GET')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});

test('folder ready-to-import pill opens inspection in one click and preserves stored detail CTA hierarchy', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const f = await organizedFixture(page, { folder: true, metadata: true });
  f.main.catalog.poster = '/api/media-library/staged/previews/1';
  const quickInspect = page.locator('#library .library-import-action');
  await expect(quickInspect).toHaveText('Ready to import');
  await expect(quickInspect).toHaveCSS('font-size', '14px');
  await quickInspect.click();
  await expect(page.locator('#file-media-inspector')).toBeVisible();
  await expect(page.locator('.media-import-fields select').last()).toHaveValue('folder');
  await expect(page.locator('#file-media-inspector [data-media-action="play"]')).toHaveClass(/\bsecondary\b/);
  await expect(page.locator('.media-import-editor button[type="submit"]')).toHaveClass(/\bprimary\b/);
  await page.locator('.media-import-editor button[type="submit"]').click();
  await page.getByRole('button', { name: 'Confirm import', exact: true }).click();
  await page.locator('[data-media-action="open-stored"]').click();
  await expect(page.locator('#media-detail .media-detail-poster img')).toBeVisible();
  await expect(page.locator('#media-detail [data-media-action="play"]')).toHaveClass(/\bprimary\b/);
  await page.locator('#media-detail [data-media-action="play"]').click();
  await expect(page.locator('#media-detail [data-media-action="play"]')).toHaveClass(/\bsecondary\b/);
  const rate = page.locator('#video .vjs-playback-rate > button');
  const speedMenu = page.locator('#video .vjs-playback-rate .vjs-menu-content');
  await rate.click();
  await expect(speedMenu).toBeVisible();
  const rateBox = await rate.boundingBox();
  const menuBox = await speedMenu.boundingBox();
  expect(Math.abs((menuBox.x + menuBox.width / 2) - (rateBox.x + rateBox.width / 2))).toBeLessThan(40);
  expect(f.errors).toEqual([]);
});

for (const language of ['en', 'zh-CN']) {
  test(`stored media missing catalog info can search and apply movie & TV metadata (${language})`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const f = await organizedFixture(page, { language, metadata: false });
    await page.locator('.main-nav [data-view="media"]').click();
    await page.locator('#media-list .media-list-card').first().click();
    const matchBtn = page.locator('#media-detail [data-media-action="open-metadata-match"]');
    await expect(matchBtn).toBeVisible();
    await matchBtn.click();
    const matcher = page.locator('#media-detail .media-metadata-matcher');
    await expect(matcher).toBeVisible();
    const candidateBtn = matcher.locator('.media-metadata-candidate button').first();
    await expect(candidateBtn).toBeVisible();
    await candidateBtn.click();
    await expect(matcher).toBeHidden();
    await expect(page.locator('#media-detail .media-description')).toContainText('Hunter and a new climber face a deadly climb.');
    await expect(page.locator('#media-detail .media-description')).toContainText('Harriet Slater');
    await expect(page.locator('#media-detail [data-media-action="open-metadata-match"]')).toBeVisible();
    expect(f.calls.some(call => call.path === '/api/media-library/stored-0/metadata' && call.method === 'POST')).toBe(true);
    expect(f.errors).toEqual([]);
  });
}


