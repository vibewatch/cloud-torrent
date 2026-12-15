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
