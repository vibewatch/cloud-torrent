import { test, expect } from '@playwright/test';

const initialState = () => ({
  Config: { AutoStart: true, DisableEncryption: false, DownloadDirectory: './downloads', EnableUpload: true, EnableSeeding: false, IncomingPort: 50007 },
  Torrents: {
    abc: { InfoHash: 'abc', Name: 'Open movie <img src=x onerror=alert(1)>', Loaded: true, Downloaded: 500, Size: 1000, Started: true, Percent: 50, DownloadRate: 1024, Files: [{ Path: 'films/unfinished.mkv', Size: 1000, Started: true, Percent: 50 }] },
  },
  Downloads: { Name: 'downloads', Directory: true, Children: [
    { Name: 'films', Directory: true, Children: [{ Name: 'unfinished.mkv', Size: 500 }, { Name: 'movie #1.mp4', Size: 2000 }] },
    { Name: 'song.mp3', Size: 2000 }, { Name: 'notes.txt', Size: 100 },
  ] },
  Stats: { Title: 'Test cloud', Version: '1.0', Runtime: 'go1.26', System: { set: true, cpu: 4.5, diskUsed: 1024, diskTotal: 4096, memoryUsed: 1024, memoryTotal: 4096, goMemory: 200, goRoutines: 12 } },
  Media: { Available: false },
});
function wavFixture(seconds = 8) {
  const sampleRate = 8000, sampleCount = sampleRate * seconds;
  const wav = Buffer.alloc(44 + sampleCount * 2);
  wav.write('RIFF', 0); wav.writeUInt32LE(wav.length - 8, 4); wav.write('WAVEfmt ', 8);
  wav.writeUInt32LE(16, 16); wav.writeUInt16LE(1, 20); wav.writeUInt16LE(1, 22);
  wav.writeUInt32LE(sampleRate, 24); wav.writeUInt32LE(sampleRate * 2, 28);
  wav.writeUInt16LE(2, 32); wav.writeUInt16LE(16, 34); wav.write('data', 36); wav.writeUInt32LE(sampleCount * 2, 40);
  for (let i = 0; i < sampleCount; i++) wav.writeInt16LE(Math.round(Math.sin(i * 440 * Math.PI * 2 / sampleRate) * 1000), 44 + i * 2);
  return wav;
}
function fulfillRange(route, body, contentType) {
  const range = route.request().headers().range?.match(/^bytes=(\d+)-(\d*)$/);
  const start = range ? Number(range[1]) : 0, end = range?.[2] ? Number(range[2]) : body.length - 1;
  return route.fulfill({ status: range ? 206 : 200, contentType, body: body.subarray(start, end + 1), headers: { 'Accept-Ranges': 'bytes', ...(range ? { 'Content-Range': `bytes ${start}-${end}/${body.length}` } : {}) } });
}
async function fixture(page, options = {}) {
  const state = initialState(), calls = [], errors = [];
  Object.assign(state, options.state);
  if (options.media) state.Media.Available = true;
  let polls = 0;
  page.on('pageerror', error => errors.push(error.message));
  await page.route('**/api/**', async route => {
    const req = route.request(), url = new URL(req.url());
    calls.push({ path: url.pathname, query: url.search, method: req.method(), body: req.postData() });
    if (url.pathname === '/api/state') { polls++; return route.fulfill({ json: state }); }
    if (url.pathname === '/api/torrent/files') {
      const hash = url.searchParams.get('hash');
      return route.fulfill({ json: options.transferFiles?.[hash] || state.Torrents?.[hash]?.Files || [] });
    }
    if (url.pathname === '/api/library' && options.library) return options.library(route, url);
    if (url.pathname === '/api/media/info') return route.fulfill({ json: { duration: 30, streams: [{ index: 0, type: 'video', codec: 'h264' }, { index: 1, type: 'audio', codec: 'aac', language: 'English' }, { index: 2, type: 'audio', codec: 'ac3', language: 'French' }, { index: 3, type: 'subtitle', codec: 'subrip', language: 'English' }] } });
    if (url.pathname === '/api/media/prepare') return route.fulfill({ json: { id: 'job1', status: 'starting', url: '/media/job1/index.m3u8' } });
    if (url.pathname === '/api/media/jobs/job1') return route.fulfill(req.method() === 'DELETE' ? { body: 'OK' } : { json: { id: 'job1', status: 'ready', url: '/media/job1/index.m3u8' } });
    if (url.pathname === '/api/search') return route.fulfill({ json: { results: [{ name: 'Archive movie', torrent: 'https://archive.org/movie.torrent', url: 'https://archive.org/details/movie', size: 1024 }], more: false } });
    return route.fulfill({ body: 'OK' });
  });
  await page.route('**/download/**', route => route.fulfill({ status: 200, body: '', contentType: 'video/mp4' }));
  await page.goto(options.url || '/');
  await expect(page.locator('#connection')).toHaveText('Connected');
  return { state, calls, errors, polls: () => polls };
}
test('dashboard renders safe text, preserves focus and expanded files while polling', async ({ page }) => {
  const f = await fixture(page);
  await expect(page.getByText('Open movie <img src=x onerror=alert(1)>')).toBeVisible();
  await expect(page.locator('#instance-title')).toHaveText('Test cloud');
  await expect(page).toHaveTitle('Test cloud');
  await expect(page.locator('#torrents img')).toHaveCount(0);
  await expect(page.locator('dialog')).toHaveCount(0);
  await expect(page.locator('#add-dialog')).toBeVisible();
  expect(await page.evaluate(() => getComputedStyle(document.body).fontFamily)).toContain('Mona Sans');
  await page.locator('.torrent-files summary').click();
  await page.getByRole('searchbox', { name: 'Filter torrents' }).fill('Open');
  await page.getByRole('searchbox', { name: 'Filter torrents' }).focus();
  f.state.Torrents.abc.Percent = 70;
  await expect(page.locator('#torrents progress')).toHaveAttribute('value', '70', { timeout: 5000 });
  await expect(page.getByRole('searchbox', { name: 'Filter torrents' })).toBeFocused();
  await expect(page.locator('.torrent-files')).toHaveAttribute('open', '');
  expect(f.errors).toEqual([]);
  await page.evaluate(() => { document.activeElement?.blur(); scrollTo(0, 0); });
  await page.screenshot({ path: test.info().outputPath('desktop.png'), fullPage: true });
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
  await expect(page.locator('#torrents .row-meta')).toContainText('700 B');
  await expect(page.locator('.torrent-file').first().getByRole('button', { name: 'Stop', exact: true })).toBeFocused();
  await page.locator('.torrent-files summary').click();
  await expect(page.locator('.torrent-file')).toHaveCount(0);
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  const polls = f.polls();
  f.state.Torrents.abc.Downloaded = 800;
  await expect.poll(f.polls).toBeGreaterThan(polls);
  await expect(page.locator('#torrents .row-meta')).toContainText('700 B');
  await page.getByRole('button', { name: 'Transfers', exact: true }).click();
  await expect(page.locator('#torrents .row-meta')).toContainText('800 B');
  expect(f.errors).toEqual([]);
});
test('capability-based transfer files load only while expanded', async ({ page }) => {
  const torrent = initialState().Torrents.abc;
  delete torrent.Files;
  torrent.FileCount = 2;
  const files = [
    { Path: 'large/one.bin', Size: 1000, Downloaded: 500, Percent: 50, Started: true },
    { Path: 'large/two.bin', Size: 1000, Downloaded: 1000, Percent: 100, Started: true },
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
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  const hiddenCount = f.calls.filter(call => call.path === '/api/torrent/files').length;
  await page.waitForTimeout(2200);
  expect(f.calls.filter(call => call.path === '/api/torrent/files')).toHaveLength(hiddenCount);
  await page.getByRole('button', { name: 'Transfers', exact: true }).click();
  await page.locator('.torrent-files summary').click();
  await expect(page.locator('.torrent-file')).toHaveCount(0);
  const count = f.calls.filter(call => call.path === '/api/torrent/files').length;
  await page.waitForTimeout(2200);
  expect(f.calls.filter(call => call.path === '/api/torrent/files')).toHaveLength(count);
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
  await expect(page.locator('#torrents .row-meta')).toContainText('900 B');
  expect(f.errors).toEqual([]);
});
test('asynchronous torrent errors remain accessible, safe, and update with state', async ({ page }) => {
  const f = await fixture(page);
  f.state.Torrents.abc.Error = 'Cannot persist metadata <img src=x onerror=alert(1)>';
  const error = page.locator('#torrents').getByRole('alert');
  await expect(error).toHaveText(f.state.Torrents.abc.Error, { timeout: 5000 });
  await expect(error.locator('img')).toHaveCount(0);
  f.state.Torrents.abc.Downloaded = 600;
  await expect(page.locator('#torrents .row-meta')).toContainText('600 B', { timeout: 5000 });
  await expect(error).toHaveCount(1);
  f.state.Torrents.abc.Error = '';
  await expect(error).toHaveCount(0, { timeout: 5000 });
  expect(f.errors).toEqual([]);
});
test('magnet, URL, multiple files, torrent controls, and per-file controls use API contract', async ({ page }) => {
  const f = await fixture(page);
  for (const source of ['magnet:?xt=urn:btih:abc', 'https://example.org/a.torrent']) {
    await page.locator('#add-button').click();
    await page.getByLabel('Magnet link or HTTP(S) torrent URL').fill(source);
    await page.getByRole('button', { name: 'Start download', exact: true }).click();
    await expect(page.locator('#add-dialog')).toBeVisible();
    await expect(page.getByLabel('Magnet link or HTTP(S) torrent URL')).toHaveValue('');
  }
  await page.locator('#add-button').click();
  await page.locator('#torrent-upload').setInputFiles([{ name: 'one.torrent', mimeType: 'application/x-bittorrent', buffer: Buffer.from('one') }, { name: 'two.torrent', mimeType: 'application/x-bittorrent', buffer: Buffer.from('two') }]);
  await expect(page.locator('#add-dialog')).toBeVisible();
  await page.getByRole('button', { name: 'Pause', exact: true }).click();
  await page.locator('.torrent-files summary').click();
  await page.getByRole('button', { name: 'Stop', exact: true }).click();
  const remove = page.getByRole('button', { name: 'Remove', exact: true });
  await remove.click();
  await expect(page.getByRole('button', { name: 'Keep it', exact: true })).toBeFocused();
  await page.getByRole('button', { name: 'Keep it', exact: true }).click();
  await expect(remove).toBeFocused();
  await remove.click();
  await page.getByRole('button', { name: 'Remove torrent', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Transfers', exact: true })).toBeFocused();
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
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await expect(page.locator('#folder-download')).toBeHidden();
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await expect(page.locator('#folder-download')).toHaveAttribute('href', '/download/films?save=1');
  await expect(page.locator('[data-key="films/movie #1.mp4"] a')).toHaveAttribute('href', '/download/films/movie%20%231.mp4?save=1');
  await page.getByRole('button', { name: 'Not ready', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText('not ready');
  await page.route('**/download/films/movie*', route => route.fulfill({ status: 409, body: 'File in use' }));
  await page.locator('[data-key="films/movie #1.mp4"]').getByRole('button', { name: 'Delete', exact: true }).click();
  await page.getByRole('button', { name: 'Delete permanently' }).click();
  await expect(page.getByRole('alert')).toContainText('Remove the torrent');
  await page.getByRole('searchbox', { name: 'Search library' }).fill('nothing');
  await expect(page.locator('#library-empty')).toBeVisible();
  await page.getByRole('button', { name: 'Discover', exact: true }).click();
  await page.getByLabel('Search Internet Archive', { exact: true }).fill('open movie');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await page.getByRole('button', { name: 'Add torrent', exact: true }).last().click();
  await expect.poll(() => f.calls.some(call => call.path === '/api/url' && call.body === 'https://archive.org/movie.torrent')).toBeTruthy();
  expect(f.errors).toEqual([]);
});
test('settings are a draft, survive polling, and cancel does not mutate live configuration', async ({ page }) => {
  const f = await fixture(page);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await page.getByLabel('Download directory', { exact: true }).fill('/changed');
  await page.waitForTimeout(2200);
  await expect(page.getByLabel('Download directory', { exact: true })).toHaveValue('/changed');
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Settings', exact: true })).toBeFocused();
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await expect(page.getByLabel('Download directory', { exact: true })).toHaveValue('./downloads');
  await page.getByLabel('Download directory', { exact: true }).fill('/saved');
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.locator('#settings-dialog')).not.toBeVisible();
  await expect(page.getByRole('button', { name: 'Settings', exact: true })).toBeFocused();
  expect(JSON.parse(f.calls.find(call => call.path === '/api/configure').body).DownloadDirectory).toBe('/saved');
  expect(f.state.Config.DownloadDirectory).toBe('./downloads');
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
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  f.state.Config.DownloadRateLimit = 1536;
  f.state.Config.UploadRateLimit = 2048;
  await expect(page.locator('#rate-cap')).toBeVisible();
  await page.locator('#settings-button').click();
  await expect(down).toHaveValue('1.5');
  await expect(up).toHaveValue('2');
  await down.fill('12.5');
  f.state.Config.UploadRateLimit = 4096;
  f.state.Config.ExtraOption = 'preserved';
  await expect(page.locator('#rate-cap')).toHaveAttribute('title', /Upload: 4 KiB\/s/);
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.locator('#settings-dialog')).not.toBeVisible();
  const config = JSON.parse(f.calls.find(call => call.path === '/api/configure').body);
  expect(config).toMatchObject({ DownloadRateLimit: 12800, UploadRateLimit: 4096, ExtraOption: 'preserved' });
});
test('bulk and per-file pending controls remain disabled across polling and failures recover', async ({ page }) => {
  const f = await fixture(page);
  await expect(page.locator('#resume-all')).toBeDisabled();
  let release, requests = 0;
  await page.route('**/api/torrents', async route => {
    requests++;
    expect(route.request().postData()).toBe('stop');
    await new Promise(resolve => { release = resolve; });
    await route.fulfill({ status: 503, body: 'Bulk update failed' });
  });
  await page.locator('#pause-all').click();
  await expect.poll(() => !!release).toBeTruthy();
  f.state.Torrents.abc.Downloaded = 650;
  await expect(page.locator('#torrents .row-meta')).toContainText('650 B');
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
  await page.locator('.torrent-files summary').click();
  await page.getByRole('button', { name: 'Stop', exact: true }).click();
  f.state.Torrents.abc.Downloaded = 700;
  await expect(page.locator('#torrents .row-meta')).toContainText('700 B');
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeDisabled();
  await expect(page.locator('#pause-all')).toBeDisabled();
  fileRelease();
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeEnabled();
  await expect(page.locator('.torrent-files')).toHaveAttribute('open', '');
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
  await page.route('**/api/torrents', async route => {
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
  await expect(page.locator('#torrents .row-meta')).toContainText('Waiting for peers');
  await expect(page.locator('#torrents .row-meta')).toContainText('ETA unknown');
  await expect(page.locator('#torrents .row-meta')).toContainText('↑ 2.0 KB/s');
  await expect(page.locator('#torrents .row-meta')).toContainText('4.0 KB uploaded');
  await expect(page.locator('#torrents .row-meta')).toContainText('0 / 5 peers');
  await expect(page.locator('#storage-label')).toHaveText('256 B available');
  await expect(page.locator('#health-warning')).toHaveText('Disk space is running low <safe>');
  await page.locator('#health-warning').evaluate(node => {
    window.warningMutations = 0;
    new MutationObserver(() => window.warningMutations++).observe(node, { childList: true, characterData: true, subtree: true });
  });
  Object.assign(f.state.Torrents.abc, { Status: 'downloading', ETASeconds: 90 });
  await expect(page.locator('#torrents .row-meta')).toContainText('ETA 2m');
  Object.assign(f.state.Torrents.abc, { Status: 'selected-complete', SelectedSize: 500, SelectedDownloaded: 500 });
  await expect(page.locator('#torrents .row-meta')).toContainText('Selected files complete');
  await expect(page.locator('#torrents .row-meta')).toContainText('500 B / 500 B selected');
  await expect(page.locator('#torrents .row-meta')).not.toContainText('ETA');
  await page.locator('.torrent-files summary').click();
  await page.getByRole('button', { name: 'Not ready', exact: true }).click();
  await page.getByRole('button', { name: 'Dismiss notification' }).click();
  await expect(page.locator('#health-warning')).toBeVisible();
  expect(await page.evaluate(() => window.warningMutations)).toBe(0);
  Object.assign(f.state.Torrents.abc, { Status: 'metadata', Percent: 100 });
  await expect(page.locator('#torrents .row-meta')).toContainText('Fetching metadata');
  await expect(page.locator('#torrents .row-meta')).not.toContainText('100.0%');
});
test('resume all sends one start command and disables itself when all transfers resume', async ({ page }) => {
  const state = initialState();
  state.Torrents.abc.Started = false;
  state.Torrents.other = { InfoHash: 'other', Name: 'Another transfer', Loaded: true, Started: false, Percent: 0 };
  await fixture(page, { state });
  let calls = 0;
  await page.route('**/api/torrents', async route => {
    calls++;
    expect(route.request().method()).toBe('POST');
    expect(route.request().postData()).toBe('start');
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
  await expect(page.locator('#torrents').getByRole('button', { name: 'Retry', exact: true })).toBeVisible();
  await expect(page.locator('#resume-all')).toBeEnabled();
  await page.locator('#torrents').getByRole('button', { name: 'Retry', exact: true }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/torrent' && call.body === 'start:abc').length).toBe(1);
  f.state.Torrents.abc.Error = '';
  f.state.Torrents.abc.Status = 'error';
  await expect(page.locator('#torrents .torrent-error')).toHaveCount(0);
  await expect(page.locator('#torrents').getByRole('button', { name: 'Retry', exact: true })).toBeVisible();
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
  await expect(page.locator('#settings-dialog')).not.toBeVisible();
  expect(JSON.parse(f.calls.find(call => call.path === '/api/configure').body)).toMatchObject({ DownloadRateLimit: 1, UploadRateLimit: 2 });
});
test('paginated library is bounded, cursor-safe, readiness-aware, and stable across polling', async ({ page }) => {
  const name = 'folder #? &';
  const f = await fixture(page, {
    state: { Capabilities: { Library: true }, Downloads: null },
    library: (route, url) => {
      const path = url.searchParams.get('path'), cursor = url.searchParams.get('cursor');
      if (!path) return route.fulfill({ json: { path: '', items: [{ Name: name, Path: name, Directory: true, Ready: false }], nextCursor: '', total: 1 } });
      expect(path).toBe(name);
      expect(url.searchParams.get('limit')).toBe('100');
      if (cursor) expect(cursor).toBe('opaque +/?=&');
      const items = cursor ? [{ Name: 'last.mp4', Path: `${name}/last.mp4`, Size: 50, Ready: false }] :
        Array.from({ length: 100 }, (_, i) => ({ Name: `file ${i}.mp4`, Path: `${name}/file ${i}.mp4`, Size: 10, Ready: true }));
      return route.fulfill({ json: { path, items, total: 10001, nextCursor: cursor ? '' : 'opaque +/?=&' } });
    },
  });
  expect(f.calls.filter(call => call.path === '/api/library')).toHaveLength(0);
  expect(new URLSearchParams(f.calls.find(call => call.path === '/api/state').query).toString()).toBe('files=0&torrentFiles=0');
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await expect(page.locator('#library .row-meta')).toContainText('Folder');
  await expect(page.locator('#library')).toContainText('ZIP not ready');
  await page.getByRole('button', { name, exact: true }).focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('#library .row')).toHaveCount(100);
  await expect(page.locator('#folder-download')).toHaveAttribute('aria-disabled', 'true');
  await expect(page.locator('#folder-download')).not.toHaveAttribute('href');
  expect(new URL(page.url()).searchParams.get('path')).toBe(name);
  await page.locator('#library-more').click();
  await expect(page.locator('#library .row')).toHaveCount(101);
  await expect(page.locator('#library-count')).toHaveText('101 / 10001');
  await expect(page.locator('#library-more')).toBeHidden();
  await page.getByRole('button', { name: 'Not ready', exact: true }).click();
  await expect(page.locator('#notice')).toContainText('not ready');
  await page.locator('#library-filter').focus();
  const count = f.calls.filter(call => call.path === '/api/library').length;
  const polls = f.polls();
  await expect.poll(f.polls).toBeGreaterThan(polls);
  expect(f.calls.filter(call => call.path === '/api/library')).toHaveLength(count);
  await expect(page.locator('#library .row')).toHaveCount(101);
  await expect(page.locator('#library-filter')).toBeFocused();
  await page.goBack();
  await expect(page.locator('#library .row')).toHaveCount(1);
  await page.goForward();
  await expect(page.locator('#library .row')).toHaveCount(100);
  await page.reload();
  await expect(page.locator('#library .row')).toHaveCount(100);
  await expect(page.locator('#library-view')).toBeVisible();
  expect(f.errors).toEqual([]);
});
test('library filters suppress stale results and errors, show local retry, and restore deep links', async ({ page }) => {
  let delayed, fail = false;
  const f = await fixture(page, {
    url: '/?view=library&path=films',
    state: { Capabilities: { Library: true }, Downloads: null },
    library: async (route, url) => {
      const q = url.searchParams.get('q');
      expect(url.searchParams.get('path')).toBe('films');
      if (q === 'old') { await new Promise(resolve => { delayed = resolve; }); return route.fulfill({ status: 500, body: 'Stale error' }).catch(() => {}); }
      if (fail) return route.fulfill({ status: 503, body: 'Disk unavailable' });
      return route.fulfill({ json: { path: 'films', items: [{ Name: q || 'unfinished.mkv', Path: `films/${q || 'unfinished.mkv'}`, Ready: true, Size: 1000 }], nextCursor: '', total: 1 } });
    },
  });
  await expect(page.locator('#library')).toContainText('unfinished.mkv');
  await expect(page.locator('#library')).toContainText('Not ready');
  await page.locator('#library-filter').fill('old');
  await expect(page.locator('#library-status')).toHaveText('Loading files…');
  await expect.poll(() => !!delayed).toBeTruthy();
  await page.locator('#library-filter').fill('new # &');
  await expect(page.locator('#library')).toContainText('new # &');
  delayed();
  await expect(page.locator('#library-status')).toHaveText('1 of 1 items');
  await expect(page.locator('#library-filter')).toBeFocused();
  expect(new URLSearchParams(f.calls.filter(call => call.path === '/api/library').at(-1).query).get('q')).toBe('new # &');
  fail = true;
  await page.locator('#library-refresh').click();
  await expect(page.locator('#library-status')).toContainText('Disk unavailable');
  await expect(page.locator('#notice')).toBeHidden();
  await expect(page.locator('#library-refresh')).toBeEnabled();
  fail = false;
  await page.locator('#library-sort').selectOption('size');
  await expect(page.locator('#library-status')).toHaveText('1 of 1 items');
  expect(new URLSearchParams(f.calls.filter(call => call.path === '/api/library').at(-1).query).get('sort')).toBe('size');
  await page.goto('/?view=unsupported');
  await expect(page.locator('#overview-view')).toBeVisible();
  expect(f.errors).toEqual([]);
});
test('native player is stable across polling and offers actionable codec guidance without FFmpeg', async ({ page }) => {
  const f = await fixture(page);
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect(page.locator('#player-dialog')).toBeVisible();
  await expect(page.locator('#video')).toBeFocused();
  const [headerBox, titleBox] = await Promise.all([page.locator('.app-header').boundingBox(), page.locator('#player-title').boundingBox()]);
  expect(titleBox.y).toBeGreaterThanOrEqual(headerBox.y + headerBox.height);
  await expect(page.locator('#video')).toHaveAttribute('src', '/download/song.mp3');
  await page.locator('#video').evaluate(video => { video.dataset.identity = 'retained'; });
  await page.waitForTimeout(2200);
  await expect(page.locator('#video')).toHaveAttribute('data-identity', 'retained');
  await page.locator('.player-more summary').click();
  await page.getByRole('button', { name: 'Compatible playback', exact: true }).click();
  await expect(page.locator('#player-status')).toContainText('Install ffmpeg and ffprobe');
  await page.locator('#player-caption-upload').setInputFiles({ name: 'captions.srt', mimeType: 'text/plain', buffer: Buffer.from('1\n00:00:00,000 --> 00:00:02,000\nHello') });
  await expect(page.locator('#player-captions')).toHaveValue('0');
  await page.getByLabel('Close player').click();
  await expect(page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' })).toBeFocused();
  await expect(page.locator('#video')).not.toHaveAttribute('src');
  await expect(page.locator('#video track')).toHaveCount(0);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(0);
  expect(f.errors).toEqual([]);
});
test('conversion waits for readiness, supports track selection and releases jobs', async ({ page }) => {
  const f = await fixture(page, { media: true });
  await page.addScriptTag({ content: `window.Hls = class { static isSupported(){return true} static Events={ERROR:'error'}; constructor(){ window.testHls=this; } on(){} loadSource(url){window.loadedHlsURL=url} attachMedia(){} destroy(){window.hlsDestroyed=true} }` });
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await page.locator('.player-more summary').click();
  await expect(page.getByLabel('Audio track', { exact: true })).toBeEnabled();
  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  await expect(page.locator('#player-status')).toContainText('Preparing compatible playback');
  await expect.poll(() => page.evaluate(() => window.loadedHlsURL)).toContain('/media/job1/index.m3u8');
  expect(f.calls.some(call => call.path === '/api/media/prepare' && JSON.parse(call.body).audio === 2)).toBeTruthy();
  await page.getByLabel('Embedded subtitles', { exact: true }).selectOption('3');
  await expect.poll(() => f.calls.some(call => call.path === '/api/media/prepare' && JSON.parse(call.body).subtitle === 3)).toBeTruthy();
  await page.getByLabel('Close player').click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/jobs/job1' && call.method === 'DELETE').length).toBeGreaterThanOrEqual(2);
  expect(f.errors).toEqual([]);
});
test('a late prepare response after player close releases its orphaned job', async ({ page }) => {
  const f = await fixture(page, { media: true });
  let finish;
  await page.route('**/api/media/prepare', async route => {
    await new Promise(resolve => { finish = resolve; });
    await route.fulfill({ json: { id: 'late', status: 'starting', url: '/media/late/index.m3u8' } });
  });
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => !!finish).toBeTruthy();
  await page.getByLabel('Close player').click();
  finish();
  await expect.poll(() => f.calls.some(call => call.path === '/api/media/jobs/late' && call.method === 'DELETE')).toBeTruthy();
  await expect(page.locator('#video')).not.toHaveAttribute('src');
});
test('closing during media inspection focuses the active visible navigation', async ({ page }) => {
  await fixture(page, { media: true });
  let finish;
  await page.route('**/api/media/info*', async route => {
    await new Promise(resolve => { finish = resolve; });
    await route.fulfill({ json: { duration: 30, streams: [] } }).catch(() => {});
  });
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => !!finish).toBeTruthy();
  await page.getByLabel('Close player').click();
  await expect(page.getByRole('button', { name: 'My library', exact: true })).toBeFocused();
  finish();
});
test('mobile layout stays within viewport and navigation remains usable', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const f = await fixture(page);
  f.state.Stats.Title = 'A very long personalized cloud instance title <safe text>';
  f.state.Config.DownloadRateLimit = 1024;
  f.state.Health = { Status: 'degraded', Warnings: ['Low disk space: delete unused files to continue downloading.'] };
  await expect(page.locator('#instance-title')).toHaveText(f.state.Stats.Title, { timeout: 5000 });
  await expect(page.locator('#connection')).toBeVisible();
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await expect(page.locator('#add-dialog')).toBeHidden();
  expect(await page.evaluate(() => [...document.querySelectorAll('body *')].filter(node => node.getBoundingClientRect().right > innerWidth).map(node => `${node.tagName}.${node.className}: ${node.getBoundingClientRect().right}`))).toEqual([]);
  await page.screenshot({ path: test.info().outputPath('mobile.png'), fullPage: true });
  await page.locator('#add-button').click();
  await expect(page.getByLabel('Magnet link or HTTP(S) torrent URL')).toBeVisible();
  expect(await page.evaluate(() => document.querySelector('#add-dialog').getBoundingClientRect().width <= innerWidth)).toBeTruthy();
  await page.locator('#torrent-upload').focus();
  await expect(page.locator('.upload-button')).toHaveCSS('outline-style', 'solid');
});
test('long names wrap in inline confirmation and player without horizontal overflow', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const longName = `${'very-long-name-'.repeat(14)}.mp4`;
  const state = initialState();
  state.Downloads.Children = [{ Name: longName, Size: 2000 }];
  await fixture(page, { state });
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  const row = page.locator(`[data-key="${longName}"]`);
  await row.getByRole('button', { name: 'Delete', exact: true }).click();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.getByRole('button', { name: 'Keep it', exact: true }).click();
  await page.locator('[data-action="play"]').click();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});
test('offline polling is single flight and retry reconnects without losing entered text', async ({ page }) => {
  await fixture(page);
  let calls = 0, inFlight = 0, maxInFlight = 0;
  await page.route('**/api/state*', async route => {
    calls++; inFlight++; maxInFlight = Math.max(maxInFlight, inFlight);
    await new Promise(resolve => setTimeout(resolve, 300));
    inFlight--;
    await route.fulfill(calls === 1 ? { status: 503, body: 'Maintenance' } : { json: initialState() });
  });
  await page.getByRole('searchbox', { name: 'Filter torrents' }).fill('Open');
  await expect(page.locator('#connection')).toHaveText('Offline · retrying', { timeout: 5000 });
  await expect(page.locator('#connection')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Retry', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.locator('#connection')).toHaveText('Connected');
  await expect(page.getByRole('searchbox', { name: 'Filter torrents' })).toHaveValue('Open');
  expect(maxInFlight).toBe(1);
});
test('truncated download trees show an honest incomplete-listing hint', async ({ page }) => {
  const f = await fixture(page);
  f.state.Downloads.Truncated = true;
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await expect(page.locator('#library-truncated')).toBeVisible({ timeout: 5000 });
  await expect(page.locator('#library-truncated')).toContainText('Library enumeration limit reached');
});
test('rounded completion never enables playback before exact bytes arrive', async ({ page }) => {
  const f = await fixture(page);
  f.state.Torrents.abc.Files[0].Percent = 100;
  f.state.Torrents.abc.Files[0].Downloaded = 999;
  await page.locator('.torrent-files summary').click();
  await expect(page.locator('.torrent-files')).toContainText('100%', { timeout: 5000 });
  await expect(page.locator('.torrent-files').getByRole('button', { name: 'Not ready', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await expect(page.locator('[data-key="films/unfinished.mkv"]').getByRole('button', { name: 'Not ready', exact: true })).toBeVisible();
  f.state.Torrents.abc.Files[0].Downloaded = 1000;
  await expect(page.locator('[data-key="films/unfinished.mkv"]').getByRole('button', { name: 'Play' })).toBeVisible({ timeout: 5000 });
});
test('form API errors remain visible beside the inline form', async ({ page }) => {
  await fixture(page);
  await page.route('**/api/magnet', route => route.fulfill({ status: 400, body: 'Invalid magnet hash' }));
  await page.locator('#add-button').click();
  await page.getByLabel('Magnet link or HTTP(S) torrent URL').fill('magnet:?bad');
  await page.getByRole('button', { name: 'Start download', exact: true }).click();
  await expect(page.locator('#add-dialog').getByRole('alert')).toHaveText('Invalid magnet hash');
  await expect(page.getByRole('button', { name: 'Start download', exact: true })).toBeEnabled();
});
test('HLS fatal errors are explicit and never trigger a fallback loop', async ({ page }) => {
  const f = await fixture(page, { media: true });
  await page.addScriptTag({ content: `window.Hls = class { static isSupported(){return true} static Events={ERROR:'error'}; constructor(){window.testHls=this} on(event, fn){this.error=fn} loadSource(){} attachMedia(){this.error('error',{fatal:true,details:'manifestParsingError'})} destroy(){window.hlsDestroyed=true} }` });
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect(page.locator('#player-status')).toContainText('manifestParsingError', { timeout: 5000 });
  await page.waitForTimeout(2200);
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(1);
  await page.locator('#video').focus();
  await page.keyboard.press('m');
  expect(await page.locator('#video').evaluate(video => video.muted)).toBe(true);
  await page.locator('#player-speed').selectOption('1.5');
  expect(await page.locator('#video').evaluate(video => video.playbackRate)).toBe(1.5);
  expect(f.errors).toEqual([]);
});
test('native audio actually plays, restores position, and keyboard controls work', async ({ page }) => {
  const f = await fixture(page);
  const wav = wavFixture();
  await page.route('**/download/song.mp3', route => fulfillRange(route, wav, 'audio/wav'));
  await page.evaluate(() => localStorage.setItem('cloud-torrent:resume:song.mp3', '2'));
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => page.locator('#video').evaluate(video => video.duration)).toBe(8);
  await expect.poll(() => page.locator('#video').evaluate(video => video.currentTime)).toBe(2);
  await page.locator('#video').focus();
  await page.keyboard.press('k');
  await expect.poll(() => page.locator('#video').evaluate(video => video.currentTime)).toBeGreaterThan(2.1);
  await page.keyboard.press('k');
  expect(await page.locator('#video').evaluate(video => video.paused)).toBe(true);
  await page.keyboard.press('m');
  expect(await page.locator('#video').evaluate(video => video.muted)).toBe(true);
  await page.getByLabel('Close player').click();
  await expect.poll(async () => Number(await page.evaluate(() => localStorage.getItem('cloud-torrent:resume:song.mp3')))).toBeGreaterThan(2);
  expect(f.calls.filter(call => call.path.startsWith('/api/media/'))).toHaveLength(0);
  expect(f.errors).toEqual([]);
});
test('unavailable local storage warns once without breaking the player', async ({ page }) => {
  const warnings = [];
  page.on('console', message => { if (message.type() === 'warning') warnings.push(message.text()); });
  await page.addInitScript(() => { Storage.prototype.getItem = () => { throw new Error('Storage disabled'); }; });
  const f = await fixture(page);
  await page.getByRole('button', { name: 'My library', exact: true }).click();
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
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await page.locator('.player-more summary').click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/prepare').length).toBe(1);
  await expect(page.getByLabel('Audio track', { exact: true })).toBeEnabled();
  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  await expect(page.locator('#player-status')).toContainText(/release|released/);
  await expect(page.getByRole('button', { name: 'Compatible playback', exact: true })).toBeEnabled();
  expect(f.calls.filter(call => call.path === '/api/media/prepare')).toHaveLength(1);
  releasesFail = false;
  await page.getByRole('button', { name: 'Compatible playback', exact: true }).click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/prepare').length).toBe(2);
  expect(f.errors).toEqual([]);
});
test('playlist advances with autoplay and reports a rejected playback promise', async ({ page }) => {
  await fixture(page);
  const wav = wavFixture(2);
  await page.route('**/download/**', route => fulfillRange(route, wav, 'audio/wav'));
  await page.evaluate(() => { HTMLMediaElement.prototype.play = () => Promise.reject(new Error('Autoplay denied')); });
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.getByRole('button', { name: 'films', exact: true }).click();
  await page.locator('[data-key="films/movie #1.mp4"]').getByRole('button', { name: 'Play' }).click();
  await page.locator('#video').evaluate(video => video.dispatchEvent(new Event('ended')));
  await expect(page.locator('#player-title')).toHaveText('song.mp3');
  await page.locator('#video').evaluate(video => video.dispatchEvent(new Event('canplay')));
  await expect(page.locator('#player-status')).toContainText('Automatic playback was blocked');
});
test('an already expired conversion does not block compatible playback', async ({ page }) => {
  const f = await fixture(page, { media: true });
  await page.route('**/api/media/jobs/job1', route => route.request().method() === 'DELETE'
    ? route.fulfill({ status: 404, body: 'Job expired' })
    : route.fulfill({ json: { id: 'job1', status: 'starting', url: '/media/job1/index.m3u8' } }));
  await page.getByRole('button', { name: 'My library', exact: true }).click();
  await page.locator('[data-key="song.mp3"]').getByRole('button', { name: 'Play' }).click();
  await page.locator('.player-more summary').click();
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/prepare').length).toBe(1);
  await page.getByLabel('Audio track', { exact: true }).selectOption('2');
  await expect.poll(() => f.calls.filter(call => call.path === '/api/media/prepare').length).toBe(2);
  expect(f.errors).toEqual([]);
});
