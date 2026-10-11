import { test, expect } from '@playwright/test';
import { fixture } from './fixtures.mjs';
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
