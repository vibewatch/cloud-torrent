import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { copyFile, mkdtemp, readFile, rm, stat, unlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const server = process.env.E2E_REAL_URL;
const mediaTech = page => page.locator('#video .vjs-tech');
test.describe('real integrated media server', () => {
  test.skip(!server, 'Set E2E_REAL_URL to an integrated server with the documented media fixtures.');
  test.describe.configure({ mode: 'serial', timeout: 90000 });
  let consoleErrors, pageErrors, externalRequests;
  test.beforeEach(async ({ page }) => {
    consoleErrors = []; pageErrors = []; externalRequests = [];
    page.on('console', message => { if (message.type() === 'error' && /content security|refused to|csp/i.test(message.text())) consoleErrors.push(message.text()); });
    page.on('pageerror', error => pageErrors.push(error.message));
    page.on('request', request => {
      const url = new URL(request.url());
      if (!['blob:', 'data:'].includes(url.protocol) && url.origin !== new URL(server).origin) externalRequests.push(request.url());
    });
    await page.goto(server);
    await expect(page.locator('#connection')).toHaveText('Connected');
    await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  });
  test.afterEach(async ({ page }) => {
    if (await page.locator('#player-dialog').isVisible()) await page.locator('#player-close').click();
    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
    expect(externalRequests).toEqual([]);
  });
  async function open(page, name) {
    const row = page.locator('#library .row').filter({ has: page.getByText(name, { exact: true }) });
    const directPlay = row.getByRole('button', { name: `Play ${name}`, exact: true });
    if (await directPlay.count()) {
      await directPlay.click();
    } else {
      const target = row.locator('.library-file-target');
      const inspection = await target.getAttribute('data-action') === 'file-review';
      await target.locator('.row-title').click();
      if (inspection) {
        await expect(page.locator('#file-media-inspector')).toBeVisible();
        await page.locator('[data-media-action="play"]').click();
      }
    }
    const stem = name.replace(/\.[^.]+$/, '');
    await expect.poll(async () => (await page.locator('#player-title').textContent())?.trim()).toMatch(
      new RegExp(`^(${name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}|${stem.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')})$`),
    );
  }
  async function playAndAdvance(page) {
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentSrc), { timeout: 45000 }).not.toBe('');
    await page.evaluate(() => document.getElementById('video').vjs10.play());
    await expect.poll(() => mediaTech(page).evaluate(video => video.readyState), { timeout: 45000 }).toBeGreaterThanOrEqual(2);
    const start = await mediaTech(page).evaluate(video => video.currentTime);
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime), { timeout: 15000 }).toBeGreaterThan(start + 0.3);
  }
  test('title protection uses real persisted content, explicit versions and concurrent acquisitions', async ({ page, request }) => {
    test.skip(!process.env.E2E_TITLE_FIXTURE, 'Requires the isolated title fixture created by test-integration.mjs.');
    const fixture = JSON.parse(process.env.E2E_TITLE_FIXTURE);
    const titles = async () => (await (await request.get(`${server}/api/acquisitions`)).json()).titles;
    expect(await titles()).toContainEqual({ catalogId: fixture.id, kind: 'movie', state: 'library', itemId: fixture.itemId });
    const posts = [];
    page.on('request', req => { if (req.method() === 'POST' && req.url().endsWith('/api/acquisitions')) posts.push(req.postDataJSON()); });
    await page.locator('.main-nav [data-view="movies"]').click();
    const card = page.locator(`.movie-card[data-key="movie:${fixture.id}"]`);
    await expect(card).toContainText('In library');
    await card.locator('.movie-card-open').click();
    await expect(page.locator('#movie-dialog')).toBeVisible();
    await page.locator('[data-action="catalog-existing"]').click();
    await expect(page.locator('#media-detail')).toContainText('Title protection fixture');
    expect(posts).toHaveLength(0);
    await page.locator('.main-nav [data-view="movies"]').click();
    await card.locator('.movie-card-open').click();
    await expect(page.locator('[data-action="catalog-add"]')).toHaveCount(0);
    await page.locator('[data-action="catalog-another"]').click();
    await page.locator('[data-action="catalog-review"]').click();
    await expect(page.locator('#library-view')).toBeVisible();
    expect(posts).toHaveLength(1);
    expect(posts[0]).toMatchObject({ catalogId: fixture.id, anotherVersion: true, review: true });
    const add = hash => request.post(`${server}/api/acquisitions`, { data: {
      catalogId: fixture.id, kind: 'movie', source: `magnet:?xt=urn:btih:${hash}`, review: true,
    } });
    const duplicate = await add(fixture.hashes[1]);
    expect(duplicate.status()).toBe(409);
    expect((await duplicate.json()).existing.itemId).toBe(fixture.itemId);
    // Remove only this test's pending transfer before deleting its separate video.
    expect((await request.post(`${server}/api/torrent`, { data: `delete:${fixture.hashes[0]}` })).status()).toBe(200);
    expect([202, 204]).toContain((await request.delete(`${server}/api/media-library/${fixture.itemId}/delete`)).status());
    expect((await titles()).some(title => title.catalogId === fixture.id)).toBe(false);
    const simultaneous = await Promise.all(fixture.hashes.map(add));
    expect(simultaneous.map(response => response.status()).sort()).toEqual([200, 409]);
    const status = (await titles()).find(title => title.catalogId === fixture.id);
    expect(status.state).toBe('downloading');
    expect(status.itemId).toBeUndefined();
    await page.locator('.main-nav [data-view="movies"]').click();
    await expect(card).toContainText('Downloading');
    await card.locator('.movie-card-open').click();
    await page.locator('[data-action="catalog-existing"]').click();
    await expect(page.locator('#library-view')).toBeVisible();
    expect((await request.post(`${server}/api/torrent`, { data: `delete:${status.infoHash}` })).status()).toBe(200);
  });
  test('real diagnostics downloads report durable storage health without media names', async ({ page, request }) => {
    const response = await request.get(`${server}/api/diagnostics`);
    expect(response.status()).toBe(200);
    expect(response.headers()['x-request-id']).toMatch(/^[0-9a-f]{32}$/);
    expect(response.headers().traceparent).toMatch(/^00-[0-9a-f]{32}-[0-9a-f]{16}-01$/);
    expect(response.headers()['cache-control']).toBe('no-store');
    const report = await response.json();
    expect(report.health.Ready).toBe(true);
    for (const check of ['state', 'configuration', 'catalog', 'media-library', 'previews']) expect(report.health.Checks[check]).toBe(true);
    if (process.env.E2E_SYNC_FIXTURE) {
      const { configuration } = JSON.parse(process.env.E2E_SYNC_FIXTURE);
      const state = await (await request.get(`${server}/api/state`)).json();
      expect(state.Config.StateDirectory).toBeUndefined();
      const saved = JSON.parse(await readFile(join(configuration, 'state', 'state.json'), 'utf8'));
      expect(saved.downloadDirectory).toBe(state.Config.DownloadDirectory);
      await expect(stat(join(state.Config.DownloadDirectory, '.cloud-torrent', 'state.json'))).rejects.toMatchObject({ code: 'ENOENT' });
    }
    expect(report.http.Total).toBeGreaterThan(0);
    expect(report.http.Panics).toBe(0);
    expect(report.playback.Available).toBe(true);
    expect(report.catalog.Refresh.available).toBe(true);
    const catalog = await request.get(`${server}/api/catalog/refresh`);
    expect(catalog.status()).toBe(200);
    const refresh = await catalog.json();
    expect(refresh.available).toBe(true);
    expect(typeof refresh.running).toBe('boolean');
    expect(typeof refresh.queued).toBe('boolean');
    expect(['', 'ok', 'partial', 'error', 'canceled']).toContain(refresh.outcome);
    expect(JSON.stringify(report)).not.toMatch(/native movie|compatible movie|music\.flac|magnet:|DownloadDirectory|previewRoot/);
    await page.locator('#settings-button').click();
    await page.getByText('Diagnostics', { exact: true }).click();
    const downloading = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Download diagnostics', exact: true }).click();
    expect((await downloading).suggestedFilename()).toBe('cloud-torrent-diagnostics.json');
  });
  test('embedded frontend compresses initial assets and reuses them on reload', async ({ page, request }) => {
    const resources = () => page.evaluate(() => performance.getEntriesByType('resource')
      .filter(entry => /\.(js|css)$/.test(new URL(entry.name).pathname))
      .map(entry => ({ name: new URL(entry.name).pathname, wire: entry.transferSize,
        encoded: entry.encodedBodySize, decoded: entry.decodedBodySize })));
    const cold = await resources();
    const runtime = cold.find(entry => /^\/app\/videojs-.*\.js$/.test(entry.name));
    expect(runtime).toBeTruthy();
    expect(runtime.decoded).toBeGreaterThan(500000);
    expect(runtime.encoded).toBeLessThan(runtime.decoded / 2);
    const response = await request.get(`${server}${runtime.name}`, { headers: { 'Accept-Encoding': 'gzip' } });
    expect(response.headers()['content-encoding']).toBe('gzip');
    expect(response.headers()['cache-control']).toBe('public, max-age=31536000, immutable');
    const unchanged = await request.get(`${server}${runtime.name}`, {
      headers: { 'Accept-Encoding': 'gzip', 'If-None-Match': response.headers().etag },
    });
    expect(unchanged.status()).toBe(304);
    expect((await unchanged.body()).length).toBe(0);
    const entry = await request.get(`${server}/`);
    expect(entry.headers()['cache-control']).toBe('no-cache');
    const state = await request.get(`${server}/api/state`);
    expect(state.headers()['cache-control']).toBe('no-store');
    expect(state.headers()['content-encoding']).toBeUndefined();
    await page.reload();
    await expect(page.locator('#connection')).toHaveText('Connected');
    const warm = await resources();
    expect(warm.map(entry => entry.name).sort()).toEqual(cold.map(entry => entry.name).sort());
    const coldBytes = cold.reduce((sum, entry) => sum + entry.wire, 0);
    const warmBytes = warm.reduce((sum, entry) => sum + entry.wire, 0);
    expect(warmBytes).toBeLessThan(coldBytes / 4);
    console.log(`Browser script/style transfer: cold ${coldBytes} bytes, reload ${warmBytes} bytes`);
  });

  test('native video plays, seeks, changes speed and resumes without conversion', async ({ page }) => {
    const prepares = [];
    page.on('request', request => { if (request.url().endsWith('/api/media/prepare')) prepares.push(request.postData()); });
    await open(page, 'native movie #1.mp4');
    await expect.poll(() => mediaTech(page).evaluate(video => video.duration)).toBeGreaterThan(15);
    await page.locator('#video').hover();
    await expect(page.locator('#video .vjs-current-time')).toBeVisible();
    await expect(page.locator('#video .vjs-duration')).toBeVisible();
    await expect(page.locator('#video .vjs-remaining-time')).toBeHidden();
    await expect(page.locator('[data-tooltip="Skip backward 10 seconds"]')).toBeVisible();
    await expect(page.locator('[data-tooltip="Skip forward 10 seconds"]')).toBeVisible();
    const [panelBox, videoBox, headingBox] = await Promise.all([
      page.locator('#player-dialog').boundingBox(),
      page.locator('#video').boundingBox(),
      page.locator('.player-heading').boundingBox(),
    ]);
    expect(videoBox.y - panelBox.y).toBeLessThan(3);
    expect(headingBox.y).toBeGreaterThanOrEqual(videoBox.y);
    expect(headingBox.y + headingBox.height).toBeLessThan(videoBox.y + videoBox.height);
    await page.locator('#video .vjs-volume-panel').hover();
    await page.locator('#video .vjs-mute-control').focus();
    await expect(page.locator('#video .vjs-mute-control')).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
    await expect(page.locator('#video .vjs-volume-control')).toBeVisible();
    await expect.poll(async () => (await page.locator('#video .vjs-volume-bar').boundingBox()).width).toBeGreaterThanOrEqual(64);
    await expect(page.locator('#video .vjs-playback-rate-value')).toHaveCSS('font-size', '14px');
    await page.screenshot({ path: test.info().outputPath('real-volume-control.png'), fullPage: true });
    await page.locator('[data-tooltip="Playback Rate"]').click();
    await expect(page.locator('#video .vjs-playback-rate .vjs-menu-content')).toBeVisible();
    await expect(page.locator('#video .vjs-playback-rate .vjs-menu-item').first()).toHaveCSS('font-size', '14px');
    await page.screenshot({ path: test.info().outputPath('real-speed-menu.png'), fullPage: true });
    await page.keyboard.press('Escape');
    await expect(page.locator('#player-dialog')).toBeVisible();
    await expect(page.locator('#video .vjs-playback-rate .vjs-menu-content')).toBeHidden();
    expect(await page.evaluate(() => Boolean(document.querySelector('video-player #video media-time-slider')))).toBe(true);
    await playAndAdvance(page);
    await page.evaluate(() => document.getElementById('video').vjs10.trigger('userinactive'));
    await expect(page.locator('#player-dialog')).toHaveClass(/controls-idle/);
    await expect(page.locator('.player-heading')).toHaveCSS('opacity', '0');
    await expect(page.locator('.player-heading-actions')).toHaveCSS('pointer-events', 'none');
    await page.getByLabel('Close player').focus();
    await expect(page.locator('#player-dialog')).not.toHaveClass(/controls-idle/);
    await expect(page.locator('.player-heading')).toHaveCSS('opacity', '1');
    await page.evaluate(() => document.getElementById('video').vjs10.trigger('useractive'));
    await expect(page.locator('.player-heading')).toHaveCSS('opacity', '1');
    await page.locator('#video').focus(); await page.keyboard.press('k');
    expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
    const timeline = page.locator('#video .vjs-progress-holder');
    await timeline.hover();
    const seekBox = await timeline.boundingBox();
    await page.mouse.click(seekBox.x + seekBox.width * .7, seekBox.y + seekBox.height / 2);
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(11.2, 0);
    await expect.poll(() => mediaTech(page).evaluate(video => !video.seeking && video.readyState >= 2)).toBe(true);
    await mediaTech(page).evaluate(video => { video.currentTime = 12; });
    await page.locator('[data-tooltip="Skip backward 10 seconds"]').click();
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeLessThan(3);
    await page.locator('[data-tooltip="Skip forward 10 seconds"]').click();
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThan(11);
    await expect(page.locator('[data-tooltip="Playback Rate"]')).toBeVisible();
    await page.evaluate(() => document.getElementById('video').vjs10.playbackRate(1.5));
    expect(await mediaTech(page).evaluate(video => video.playbackRate)).toBe(1.5);
    const nativeSource = await mediaTech(page).evaluate(video => video.currentSrc);
    const nativePosition = await mediaTech(page).evaluate(video => video.currentTime);
    await page.getByLabel('Subtitles', { exact: true }).selectOption('2');
    await expect(page.locator('#video .vjs-text-track-display')).toContainText('Cloud Torrent playback integration');
    expect(await mediaTech(page).evaluate(video => video.currentSrc)).toBe(nativeSource);
    expect(await mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(nativePosition, 0);
    expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
    await page.getByLabel('Subtitles', { exact: true }).selectOption('');
    await expect.poll(() => page.evaluate(() => Array.from(document.getElementById('video').vjs10.textTracks()).every(track => track.mode !== 'showing'))).toBe(true);
    // Verify client GPU shader engine preserves hardware overlay when idle, renders real decoded frames on WebGPU/WebGL2 when active without technical UI clutter, and returns to overlay when disabled.
    await page.locator('#player-studio-toggle').click();
    await expect(page.locator('#player-telemetry')).toHaveCount(0);
    await expect(page.locator('#video')).not.toHaveAttribute('data-gpu-active', 'true');
    await page.locator('#player-advanced-picture summary').click();
    await page.locator('#player-sharpen').click();
    await page.locator('#player-deband').click();
    await expect.poll(async () => ({
      gpuActive: await page.locator('#video').getAttribute('data-gpu-active'),
      techOpacity: await mediaTech(page).evaluate(v => getComputedStyle(v).opacity),
      canvasReady: await page.locator('#video .player-gpu-canvas').evaluate(c => !c.hidden && c.width > 0 && c.height > 0),
      backend: await page.locator('#video .player-gpu-canvas').evaluate(c => c.dataset.gpuBackend || ''),
    })).toEqual({
      gpuActive: 'true',
      techOpacity: '0.001',
      canvasReady: true,
      backend: expect.stringMatching(/^(webgpu|webgl2)$/),
    });
    // Verify continuous active playback keeps advancing rVFC shader frame count without zero-opacity decoder suspension.
    const readRenderedFrames = () => page.locator('#video .player-gpu-canvas').evaluate(c => Number(c.dataset.gpuFrames || '0'));
    const initialFrames = await readRenderedFrames();
    await mediaTech(page).evaluate(v => v.play());
    await expect.poll(readRenderedFrames, { timeout: 8000 })
      .toBeGreaterThan(initialFrames + 2);
    await mediaTech(page).evaluate(v => v.pause());
    await page.locator('#player-sharpen').click();
    await page.locator('#player-deband').click();
    await expect(page.locator('#video')).not.toHaveAttribute('data-gpu-active', 'true');
    await expect(page.locator('#video .player-gpu-canvas')).toBeHidden();
    await page.locator('#player-studio-close').click();
    await page.getByLabel('Close player').click();
    await expect(mediaTech(page)).not.toHaveAttribute('src');
    await open(page, 'native movie #1.mp4');
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThanOrEqual(5);
    await expect(page.locator('#player-status')).toBeEmpty();
    expect(prepares).toEqual([]);
    await page.screenshot({ path: test.info().outputPath('real-native-player.png'), fullPage: true });
  });
  test('video keyboard controls work in normal and fullscreen playback', async ({ page }) => {
    await open(page, 'native movie #1.mp4');
    await playAndAdvance(page);
    await page.locator('#video').focus();
    await page.keyboard.press('k');
    expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
    const position = () => mediaTech(page).evaluate(video => video.currentTime);
    for (const [key, seconds] of [['Home', 0], ['ArrowRight', 5], ['j', 0], ['l', 10]]) {
      await page.keyboard.press(key);
      await expect.poll(position).toBeCloseTo(seconds, 1);
    }
    await page.keyboard.press('5');
    const duration = await mediaTech(page).evaluate(video => video.duration);
    await expect.poll(position).toBeCloseTo(duration / 2, 1);
    await page.evaluate(() => document.getElementById('video').vjs10.volume(0.5));
    await page.keyboard.press('ArrowUp');
    expect(await mediaTech(page).evaluate(video => video.volume)).toBeCloseTo(0.55);
    await page.keyboard.press('m');
    expect(await mediaTech(page).evaluate(video => video.muted)).toBe(true);
    await page.keyboard.press('f');
    await expect.poll(() => page.evaluate(() => document.fullscreenElement?.id)).toBe('video');
    await page.keyboard.press('ArrowLeft');
    await expect.poll(position).toBeCloseTo(duration / 2 - 5, 1);
    await page.keyboard.press('Space');
    await expect.poll(position).toBeGreaterThan(duration / 2 - 4.8);
    await page.keyboard.press('k');
    await page.keyboard.press('Escape');
    await expect.poll(() => page.evaluate(() => document.fullscreenElement)).toBeNull();
    await expect(page.locator('#player-dialog')).toBeVisible();
    await page.keyboard.press('f');
    await expect.poll(() => page.evaluate(() => document.fullscreenElement?.id)).toBe('video');
    await page.keyboard.press('f');
    await expect.poll(() => page.evaluate(() => document.fullscreenElement)).toBeNull();
    await page.keyboard.press('Escape');
    await expect(page.locator('#player-dialog')).toBeHidden();
    await expect(page.locator('#library .row').filter({ hasText: 'native movie #1.mp4' }).getByRole('button', { name: 'Play native movie #1.mp4', exact: true })).toBeFocused();
  });
  test('MKV fallback decodes HLS, switches absolute audio/subtitle tracks and releases jobs', async ({ page, request }) => {
    const prepared = [], deleted = [];
    page.on('response', async response => {
      if (response.url().endsWith('/api/media/prepare') && response.ok()) prepared.push(await response.json());
    });
    page.on('request', request => { if (request.method() === 'DELETE' && request.url().includes('/api/media/jobs/')) deleted.push(request.url().split('/').pop()); });
    await open(page, 'compatible movie.mkv');
    await mediaTech(page).evaluate(video => { video.play().catch(() => {}); });
    await page.waitForTimeout(1500);
    // Chromium can accept Matroska metadata/audio despite an unsupported video codec.
    if (prepared.length === 0) {
      await page.locator('#player-studio-toggle').click();
      const convert = page.getByRole('button', { name: 'Compatible playback', exact: true });
      if (await convert.isEnabled()) await convert.click();
    }
    await expect.poll(() => prepared.length, { timeout: 45000 }).toBe(1);
    await playAndAdvance(page);
    expect(await page.evaluate(() => Boolean(document.querySelector('#video hlsjs-video')?.engine))).toBe(true);
    expect(await mediaTech(page).evaluate(video => video.videoWidth)).toBeGreaterThan(0);
    await expect(page.locator('#video .vjs-progress-control')).toHaveAttribute('aria-disabled', 'false', { timeout: 45000 });
    await page.locator('#video').focus();
    await page.keyboard.press('k');
    expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
    await page.keyboard.press('Home');
    const seekableStart = await page.evaluate(() => document.getElementById('video').vjs10.seekable().start(0));
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(seekableStart, 1);
    await page.keyboard.press('ArrowRight');
    const seekableEnd = await page.evaluate(() => {
      const ranges = document.getElementById('video').vjs10.seekable();
      return ranges.end(ranges.length - 1);
    });
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(Math.min(seekableStart + 5, seekableEnd), 1);
    await expect.poll(() => page.evaluate(() => {
      const ranges = document.getElementById('video').vjs10.seekable();
      return ranges.length ? ranges.end(ranges.length - 1) : 0;
    }), { timeout: 25000 }).toBeGreaterThanOrEqual(12);
    const timeline = page.locator('#video .vjs-progress-holder');
    await timeline.hover();
    const seekBox = await timeline.boundingBox();
    await page.mouse.click(seekBox.x + seekBox.width * .7, seekBox.y + seekBox.height / 2);
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThan(seekableStart);
    await expect.poll(() => mediaTech(page).evaluate(video => !video.seeking && video.readyState >= 2)).toBe(true);
    expect(await mediaTech(page).evaluate(video => Number.isFinite(video.currentTime))).toBe(true);
    await page.locator('#video').focus();
    await page.keyboard.press('Space');
    await expect.poll(() => mediaTech(page).evaluate(video => video.paused)).toBe(false);
    expect(await page.evaluate(() => document.getElementById('video').vjs10.currentSource().src)).toMatch(/\/master\.m3u8$/);
    await expect(page.getByLabel('Audio track', { exact: true })).toContainText('French · PCM');
    await expect(page.getByLabel('Subtitles', { exact: true })).toContainText('English · SRT');
    await page.getByLabel('Audio track', { exact: true }).selectOption('2');
    await expect.poll(() => page.evaluate(() => {
      const list = document.getElementById('video').vjs10.audioTracks();
      return list.length >= 2 && !list[0].enabled && !!list[1].enabled;
    }), { timeout: 15000 }).toBe(true);
    expect(prepared).toHaveLength(1);
    await playAndAdvance(page);
    await page.evaluate(() => { const player = document.getElementById('video').vjs10; player.pause(); player.currentTime(5); });
    const subtitleSource = await mediaTech(page).evaluate(video => video.currentSrc);
    await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
    await expect(page.locator('#video .vjs-text-track-display')).toContainText('Cloud Torrent playback integration');
    expect(prepared).toHaveLength(1);
    expect(await mediaTech(page).evaluate(video => video.currentSrc)).toBe(subtitleSource);
    expect(await mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(5, 0);
    expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
    const activeCaptionBeforeSwitch = await page.evaluate(() => document.getElementById('video').vjs10.remoteTextTrackEls()[0]?.src);
    await page.getByLabel('Audio track', { exact: true }).selectOption('1');
    await expect.poll(() => page.evaluate(() => {
      const list = document.getElementById('video').vjs10.audioTracks();
      return list.length >= 2 && !!list[0].enabled && !list[1].enabled;
    }), { timeout: 15000 }).toBe(true);
    expect(prepared).toHaveLength(1);
    await playAndAdvance(page);
    expect(await page.evaluate(() => document.getElementById('video').vjs10.remoteTextTrackEls()[0]?.src)).toBe(activeCaptionBeforeSwitch);
    await expect(page.locator('#video .vjs-text-track-display')).toContainText('Cloud Torrent playback integration');
    await page.locator('#player-caption-upload').setInputFiles({ name: 'local.srt', mimeType: 'text/plain', buffer: Buffer.from('1\n00:00:00,000 --> 00:00:15,000\nLocal integration captions') });
    await expect(page.getByRole('combobox', { name: /^Subtitles:/ })).toBeVisible();
    await expect.poll(() => page.evaluate(() => Array.from(document.getElementById('video').vjs10.textTracks()).some(track => track.mode === 'showing' && track.cues?.length > 0))).toBe(true);
    await page.getByLabel('Subtitles', { exact: true }).selectOption('');
    expect(prepared).toHaveLength(1);
    expect(await page.evaluate(() => Array.from(document.getElementById('video').vjs10.textTracks()).every(track => track.mode !== 'showing'))).toBe(true);
    await page.screenshot({ path: test.info().outputPath('real-compatible-player.png'), fullPage: true });
    await page.getByLabel('Close player').click();
    await expect.poll(() => deleted.length).toBeGreaterThanOrEqual(prepared.length);
    for (const job of prepared) {
      const result = await request.get(`${server}/api/media/jobs/${job.id}`);
      expect(result.status()).toBe(404);
    }
    await expect(mediaTech(page).locator('track')).toHaveCount(0);
  });
  test('real audio and desktop/mobile library screenshots', async ({ page }) => {
    await open(page, 'music.flac');
    await playAndAdvance(page);
    await page.locator('#player-close').click();
    if (await page.locator('#file-media-inspector').isVisible()) {
      await page.locator('#file-media-inspector [data-media-action="back"]').click();
      await expect(page.locator('#library-view')).toBeVisible();
    }
    await page.screenshot({ path: test.info().outputPath('real-desktop-library.png'), fullPage: true });
    await page.setViewportSize({ width: 375, height: 812 });
    await page.screenshot({ path: test.info().outputPath('real-mobile-library.png'), fullPage: true });
    const [heading, firstRow] = await Promise.all([page.locator('#library-view .library-heading').boundingBox(), page.locator('#library .row').first().boundingBox()]);
    expect(firstRow.y - heading.y).toBeLessThan(190);
    await open(page, 'native movie #1.mp4');
    await expect(page.locator('#video')).toHaveClass(/vjs-layout-small/);
    await expect(page.locator('[data-tooltip="Skip backward 10 seconds"]')).toBeHidden();
    const [mobileVideoBox, mobileHeadingBox] = await Promise.all([
      page.locator('#video').boundingBox(),
      page.locator('.player-heading').boundingBox(),
    ]);
    expect(mobileHeadingBox.y).toBeGreaterThanOrEqual(mobileVideoBox.y);
    expect(mobileHeadingBox.y + mobileHeadingBox.height).toBeLessThan(mobileVideoBox.y + mobileVideoBox.height);
    await expect(page.locator('#library-view')).toBeHidden();
    await page.screenshot({ path: test.info().outputPath('real-mobile-player.png'), fullPage: true });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.setViewportSize({ width: 320, height: 700 });
    await expect(page.locator('#video')).toHaveClass(/vjs-layout-x-small/);
    await expect(page.locator('[data-tooltip="Skip backward 10 seconds"]')).toBeHidden();
    await expect(page.locator('[data-tooltip="Skip forward 10 seconds"]')).toBeHidden();
    await expect(page.locator('#video .vjs-fullscreen-control')).toBeVisible();
    const [videoBox, fullscreenBox] = await Promise.all([
      page.locator('#video').boundingBox(),
      page.locator('#video .vjs-fullscreen-control').boundingBox(),
    ]);
    expect(fullscreenBox.x + fullscreenBox.width).toBeLessThanOrEqual(videoBox.x + videoBox.width);
    await page.locator('#player-close').click();
    if (await page.locator('#file-media-inspector').isVisible()) {
      await page.locator('#file-media-inspector [data-media-action="back"]').click();
    }
    await expect(page.locator('#library-view')).toBeVisible();
  });
  test('production search options populate inline filters without contacting providers', async ({ page, request }) => {
    const response = await request.get(`${server}/api/search/options`);
    expect(response.ok()).toBe(true);
    const options = await response.json();
    expect(options.providers).toEqual(expect.arrayContaining([
      expect.objectContaining({ id: 'yts', protocol: 'bt' }),
      expect.objectContaining({ id: 'ed2k', name: 'eD2K Network' }),
      expect.objectContaining({ id: 'kad', name: 'KAD Network' }),
    ]));
    expect(options.categories).toEqual(expect.arrayContaining([
      expect.objectContaining({ id: 2000 }), expect.objectContaining({ id: 6000 }),
    ]));
    const nativeCategory = options.categories.find(category => category.provider && category.provider !== 'yts');
    expect(nativeCategory).toBeTruthy();
    await page.locator('.main-nav').getByRole('button', { name: 'Resource search', exact: true }).click();
    await expect(page.getByLabel('Category', { exact: true })).toBeEnabled();
    await expect(page.locator('#search-provider-summary')).toHaveText(`Providers \u00b7 All ${options.providers.length}`);
    await page.locator('#search-provider-summary').click();
    const checkedProviders = page.locator('#search-provider-list input:checked');
    expect(await checkedProviders.evaluateAll(inputs => inputs.map(input => input.value).sort()))
      .toEqual(options.providers.map(provider => provider.id).sort());
    await expect(page.locator('#search-category option')).toHaveCount(options.categories.length + 1);
    const categoryIDs = await page.locator('#search-category option').evaluateAll(nodes => nodes.map(node => Number(node.value)).filter(Boolean));
    expect(categoryIDs.sort((a, b) => a - b)).toEqual(options.categories.map(category => category.id).sort((a, b) => a - b));
    const unavailableCategory = await request.get(`${server}/api/search?q=example&provider=yts&category=${nativeCategory.id}`);
    expect(unavailableCategory.status()).toBe(200);
    expect((await unavailableCategory.json()).results).toEqual([]);
    const adultCategory = await request.get(`${server}/api/search?q=example&provider=yts&category=6000`);
    expect(adultCategory.status()).toBe(200);
    expect((await adultCategory.json()).results).toEqual([]);
    const invalid = await request.get(`${server}/api/search?q=example&provider=unknown-provider`);
    expect(invalid.status()).toBe(400);
    const invalidCategory = await request.get(`${server}/api/search?q=example&category=-1`);
    expect(invalidCategory.status()).toBe(400);
  });
  test('production library contract supports lightweight state, bounded pages, and folder search', async ({ page, request }) => {
    const snapshot = await request.get(`${server}/api/state`);
    expect(snapshot.ok()).toBe(true);
    const state = await snapshot.json();
    expect(state.Downloads).toBeUndefined();
    expect(state.Capabilities).toBeUndefined();
    expect(['ok', 'degraded']).toContain(state.Health.Status);
    expect(Array.isArray(state.Health.Warnings)).toBe(true);
    const first = await request.get(`${server}/api/library?${new URLSearchParams({ path: '', sort: 'name', limit: '1' })}`);
    expect(first.ok()).toBe(true);
    const firstPage = await first.json();
    expect(firstPage.path).toBe('');
    expect(firstPage.items).toHaveLength(1);
    expect(firstPage.total).toBeGreaterThanOrEqual(4);
    expect(firstPage.nextCursor).toBeTruthy();
    const second = await request.get(`${server}/api/library?${new URLSearchParams({ path: '', sort: 'name', limit: '1', cursor: firstPage.nextCursor })}`);
    const secondPage = await second.json();
    expect(secondPage.items).toHaveLength(1);
    expect(secondPage.items[0].Path).not.toBe(firstPage.items[0].Path);
    const filtered = await request.get(`${server}/api/library?${new URLSearchParams({ path: '', q: 'native movie #1', sort: 'name', limit: '100' })}`);
    const filteredPage = await filtered.json();
    expect(filteredPage.items).toHaveLength(1);
    expect(filteredPage.items[0]).toMatchObject({ Name: 'native movie #1.mp4', Path: 'native movie #1.mp4', Directory: false, Ready: true });
    await page.locator('#library-filter').fill('native movie #1');
    await expect(page.locator('#library .row')).toHaveCount(1);
    await expect(page.locator('#library-count')).toHaveText('1 / 1');
    await expect(page.locator('#library .row-title')).toHaveText('native movie #1.mp4');
    await expect(page.locator('#library .library-icon-video')).toBeVisible();
    await page.reload();
    await expect(page.locator('#library-view')).toBeVisible();
    await page.getByRole('button', { name: 'shelf # &', exact: true }).click();
    await page.getByRole('button', { name: 'Actions for shelf # &', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Open folder', exact: true }).click();
    const shelf = page.locator('#library');
    await expect(shelf.locator('.library-entry')).toHaveCount(100);
    await shelf.getByRole('button', { name: 'Load more' }).click();
    await expect(shelf.locator('.library-entry')).toHaveCount(125);
    await expect(shelf.getByRole('button', { name: 'Load more' })).toHaveCount(0);
    expect(new URL(page.url()).searchParams.get('path')).toBe('shelf # &');
    await page.locator('#library-filter').fill('note 124');
    await expect(page.locator('[data-key="shelf # &/note 124.txt"]')).toBeVisible();
    await expect(page.locator('[data-key="shelf # &/note 124.txt"] .row-title')).toHaveText('note 124.txt');
    await page.reload();
    await expect(page.locator('#library > .library-entry')).toHaveCount(100);
  });
  test('stored videos automatically receive twelve real previews and preserve gallery identity', async ({ page, request }) => {
    test.setTimeout(180000);
    await page.getByRole('button', { name: 'Media library', exact: true }).click();
    let stored;
    await expect.poll(async () => {
      const listed = await (await request.get(`${server}/api/media-library`)).json();
      expect(listed.items.every(item => ['ready', 'missing'].includes(item.contentState))).toBe(true);
      stored = listed.items.find(item => item.fileName === 'native movie #1.mp4' && item.location === 'Main library');
      return stored?.contentState;
    }, { timeout: 90000 }).toBe('ready');
    const card = page.locator(`.media-list-card[data-media-id="${stored.id}"]`);
    await expect(card).toBeVisible();
    await card.click();
    await expect(page.locator('.media-detail-header h2')).toHaveText('native movie #1.mp4');
    await expect(page.locator('#media-detail .eyebrow')).toHaveText('MOVIE');
    await expect(page.locator('[data-preview-status]')).toHaveText('12 of 12 ready', { timeout: 95000 });
    await expect(page.locator('.preview-frame img')).toHaveCount(12);
    await expect.poll(() => page.locator('.preview-frame img').evaluateAll(images =>
      images.filter(image => image.complete && image.naturalWidth > 0).length)).toBe(12);
    await page.locator('[data-preview-index="6"] button').click();
    const viewer = page.locator('.preview-viewer');
    await expect(viewer).toBeVisible();
    await expect.poll(() => viewer.locator('img').evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
    await page.keyboard.press('ArrowRight');
    await expect(viewer.locator('.preview-viewer-controls span')).toHaveText('7 / 12');
    await expect.poll(() => viewer.locator('img').evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-preview-index="6"] button')).toBeFocused();
    const id = await card.getAttribute('data-media-id');
    const response = await request.get(`${server}/api/media-library/${id}`);
    const item = await response.json();
    expect(item.origin).toBe('library');
    expect(item.catalog).toBeUndefined();
    expect(item.previewCount).toBe(12);
    const preparations = [];
    page.on('request', request => { if (request.url().endsWith('/api/media/prepare')) preparations.push(request.postData()); });
    await page.locator('[data-media-action="play"]').click();
    await expect(page.locator('#media-player-slot #player-dialog')).toBeVisible();
    await expect(page.locator('#media-preview-content')).toBeHidden();
    await playAndAdvance(page);
    expect(await page.evaluate(() => document.getElementById('video').vjs10.currentSource().type)).toBe('video/mp4');
    await page.evaluate(() => document.getElementById('video').vjs10.pause());
    const timeline = page.locator('#video .vjs-progress-holder');
    await timeline.hover();
    const seekBox = await timeline.boundingBox();
    await page.mouse.click(seekBox.x + seekBox.width * .6, seekBox.y + seekBox.height / 2);
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(9.6, 0);
    await expect.poll(() => mediaTech(page).evaluate(video => !video.seeking && video.readyState >= 2)).toBe(true);
    expect(preparations).toEqual([]);
    await page.locator('#video .vjs-adaptive-backward').click();
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(0, 0);
    await page.locator('#video .vjs-adaptive-forward').click();
    await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeCloseTo(10, 0);
    expect(await mediaTech(page).evaluate(video => video.paused)).toBe(true);
    await page.screenshot({ path: test.info().outputPath('review-player-real-desktop.png') });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.locator('#player-dialog').scrollIntoViewIfNeeded();
    await expect(page.locator('#media-player-slot #video')).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.screenshot({ path: test.info().outputPath('review-player-real-mobile.png') });
    await page.locator('#video').focus();
    await page.keyboard.press('?');
    await expect(page.locator('#player-shortcuts')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('#player-shortcuts')).toBeHidden();
    await expect(page.locator('#player-dialog')).toBeVisible();
    await page.locator('#player-close').click();
    await expect(page.locator('#media-preview-content')).toBeVisible();
    await expect(page.locator('[data-media-action="play"]')).toBeFocused();
    await expect(page.locator('[data-media-action="keep"], .media-import-editor')).toHaveCount(0);
    await page.reload();
    await page.locator('[data-media-filter="movie"]').click();
    await expect(page.locator(`.media-list-card[data-media-id="${id}"]`)).toContainText('native movie #1.mp4');
    expect((await (await request.get(`${server}/api/media-library/${id}`)).json()).previewCount).toBe(12);
  });
  test('production library deletion keeps your position and loaded pages on desktop and mobile', async ({ page, request }) => {
    await page.getByRole('button', { name: 'shelf # &', exact: true }).click();
    const shelf = page.locator('[data-key="shelf # &"] > .library-children');
    await expect(page.getByRole('button', { name: 'shelf # &', exact: true })).toHaveAttribute('aria-expanded', 'true');
    await shelf.getByRole('button', { name: 'Load more', exact: true }).click();
    for (const [index, mobile] of [[120, false], [121, true]]) {
      if (mobile) await page.setViewportSize({ width: 375, height: 812 });
      const row = page.locator(`[data-key="shelf # &/note ${index}.txt"]`);
      await row.locator('.file-actions-toggle').click();
      await row.getByRole('menuitem', { name: 'Delete', exact: true }).scrollIntoViewIfNeeded();
      const before = await page.evaluate(() => scrollY);
      await row.getByRole('menuitem', { name: 'Delete', exact: true }).click();
      await expect(page.locator('#confirm-dialog')).toBeVisible();
      expect(Math.abs(await page.evaluate(() => scrollY) - before)).toBeLessThan(2);
      await page.screenshot({ path: test.info().outputPath(`real-delete-${mobile ? 'mobile' : 'desktop'}.png`) });
      await page.keyboard.press('Escape');
      await expect(row.locator('.file-actions-toggle')).toBeFocused();
      await row.locator('.file-actions-toggle').click();
      await row.getByRole('menuitem', { name: 'Delete', exact: true }).click();
      await page.getByRole('button', { name: 'Delete permanently', exact: true }).click();
      await expect(page.locator('#confirm-dialog')).toBeHidden();
      await expect(row).toHaveCount(0);
      await expect(shelf.locator('.library-entry')).toHaveCount(mobile ? 123 : 124);
      const neighbor = page.locator(`[data-key="shelf # &/note ${index + 1}.txt"]`);
      await expect(neighbor.locator('.library-file-target')).toBeFocused();
      await expect(neighbor).toBeInViewport();
      const deleted = await request.get(`${server}/download/${encodeURIComponent('shelf # &')}/note%20${index}.txt`);
      expect(deleted.status()).toBe(404);
    }
    await page.locator('#library-refresh').click();
    await expect(shelf.locator('.library-entry')).toHaveCount(123);
    await expect(page.locator('#library-refresh')).toBeEnabled();
  });
  test('completed torrent stays staged until File manager organizes and imports without losing playback', async ({ page, request }) => {
    test.setTimeout(120000);
    test.skip(!process.env.E2E_ARCHIVE_FIXTURE, 'Requires isolated archive fixture');
    const fixture = JSON.parse(process.env.E2E_ARCHIVE_FIXTURE);
    const state = await (await request.get(`${server}/api/state`)).json();
    expect(state.Config.MediaDirectories).toHaveLength(2);
    const configured = await request.post(`${server}/api/configure`, { data: {
      ...state.Config, AutoStart: true, DefaultMediaDirectory: fixture.secondLibrary,
    } });
    expect(configured.ok()).toBe(true);
    const added = await request.post(`${server}/api/torrentfile`, {
      data: Buffer.from(fixture.torrent, 'base64'), headers: { 'Content-Type': 'application/octet-stream' },
    });
    expect(added.ok()).toBe(true);
    if (process.env.E2E_SYNC_FIXTURE) {
      const { configuration } = JSON.parse(process.env.E2E_SYNC_FIXTURE);
      const persisted = JSON.parse(await readFile(join(configuration, 'state', 'state.json'), 'utf8'));
      expect(persisted.torrents.some(entry => entry.infoHash === fixture.hash)).toBe(true);
      expect(persisted.downloadDirectory).toBe(state.Config.DownloadDirectory);
    }
    let item;
    await expect.poll(async () => {
      const response = await request.get(`${server}/api/media-library`);
      item = (await response.json()).items.find(entry => entry.fileName === fixture.name);
      return item?.contentState;
    }, { timeout: 70000, intervals: [1000] }).toBe('ready');
    expect(item.locationId).toBe('downloads');
    expect(item.storageState).toBe('staged');
    await expect.poll(async () => {
      const current = await (await request.get(`${server}/api/state`)).json();
      return Boolean(current.Torrents?.[fixture.hash]);
    }, { timeout: 15000, intervals: [250, 500, 1000] }).toBe(false);
    if (process.env.E2E_SYNC_FIXTURE) {
      const { configuration } = JSON.parse(process.env.E2E_SYNC_FIXTURE);
      const persisted = JSON.parse(await readFile(join(configuration, 'state', 'state.json'), 'utf8'));
      expect(persisted.torrents.some(entry => entry.infoHash === fixture.hash)).toBe(false);
    }
    await expect.poll(async () => {
      const response = await request.get(`${server}/download/${encodeURIComponent(fixture.name)}`);
      const status = response.status();
      await response.dispose();
      return status;
    }, { timeout: 30000, intervals: [100, 250, 500] }).toBe(200);
    const id = item.id;
    await page.getByRole('button', { name: 'Media library', exact: true }).click();
    await expect(page.locator(`.media-list-card[data-media-id="${id}"]`)).toHaveCount(0);
    await page.getByRole('button', { name: 'Downloads', exact: true }).click();
    await page.locator(`#library [data-id="${id}"].library-file-target`).click();
    const editor = page.locator('.media-import-editor');
    await editor.getByLabel('Title', { exact: true }).fill('Archive Feature');
    await editor.getByLabel('Release year', { exact: true }).fill('2026');
    await editor.locator('.media-import-tags summary').click();
    await editor.getByLabel('Resolution', { exact: true }).fill('1080p');
    await editor.getByLabel('Source', { exact: true }).fill('WEB-DL');
    await editor.getByLabel('Codec', { exact: true }).fill('x264');
    await editor.getByRole('button', { name: 'Preview destination names', exact: true }).click();
    const target = 'Movies/Archive Feature (2026)/Archive.Feature.2026.1080p.WEB-DL.x264.mp4';
    await expect(page.locator('.media-import-plan')).toContainText(target);
    await expect(stat(join(fixture.secondLibrary, target))).rejects.toMatchObject({ code: 'ENOENT' });
    await editor.getByRole('button', { name: 'Confirm import', exact: true }).click();
    await expect.poll(async () => {
      const response = await request.get(`${server}/api/media-library`);
      item = (await response.json()).items.find(entry => entry.id === id);
      return item?.storageState;
    }, { timeout: 70000, intervals: [1000] }).toBe('stored');
    expect(item.location).toBe('Second library');
    expect(item.fileName).toBe('Archive.Feature.2026.1080p.WEB-DL.x264.mp4');
    expect((await stat(join(fixture.secondLibrary, target))).size).toBeGreaterThan(0);
    const content = await request.get(`${server}/api/media-library/${item.id}/content`, { headers: { Range: 'bytes=0-63' } });
    expect(content.status()).toBe(206);
    expect((await content.body()).length).toBe(64);
    await expect.poll(async () => (await request.get(`${server}/download/${encodeURIComponent(fixture.name)}`)).status(),
      { timeout: 15000 }).toBe(404);
    await page.getByRole('button', { name: 'Media library', exact: true }).click();
    await page.locator('[data-media-filter="movie"]').click();
    await page.locator(`.media-list-card[data-media-id="${item.id}"]`).click();
    await page.locator('[data-media-action="play"]').click();
    await playAndAdvance(page);
    const converting = page.waitForRequest(request => request.url().endsWith('/api/media/prepare'));
    await page.locator('#player-studio-toggle').click();
    await page.getByRole('button', { name: 'Compatible playback', exact: true }).click();
    expect((await converting).postDataJSON().itemId).toBe(item.id);
    await playAndAdvance(page);
    expect(await page.evaluate(() => Boolean(document.querySelector('#video hlsjs-video')?.engine))).toBe(true);
    await page.locator('#player-close').click();
    const removed = await request.delete(`${server}/api/media-library/${item.id}/delete`);
    expect(removed.status()).toBe(204);
    await expect.poll(async () => {
      const data = await (await request.get(`${server}/api/media-library`)).json();
      return data.items.some(entry => entry.id === item.id);
    }).toBe(false);
    expect((await request.get(`${server}/api/media-library/${item.id}/content`)).status()).toBe(404);
  });
  test('movie import leaves extras and audio in Downloads and preserves scoped deletion', async ({ page, request }) => {
    test.setTimeout(120000);
    test.skip(!process.env.E2E_KEEP_FIXTURE, 'Requires isolated parent-folder fixtures');
    const fixture = JSON.parse(process.env.E2E_KEEP_FIXTURE);
    const listed = await (await request.get(`${server}/api/media-library`)).json();
    const video = listed.items.find(item => item.fileName === 'feature.mp4');
    const audio = listed.items.find(item => item.fileName === 'soundtrack.flac');
    expect(video).toMatchObject({ storageState: 'staged', importGroupCount: 3 });
    expect(audio).toMatchObject({ mediaType: 'audio', previewState: 'not-applicable', storageState: 'staged' });
    await expect(stat(fixture.destination)).rejects.toMatchObject({ code: 'ENOENT' });
    await page.locator('#library [data-key="keep folder #1"] > .row .file-actions-toggle').click();
    await page.getByRole('menuitem', { name: 'Inspect media', exact: true }).click();
    await expect(page.locator('.media-members .media-member')).toHaveCount(3);
    await page.locator(`[data-media-action="select-member"][data-media-target="${audio.id}"]`).click();
    await page.locator('[data-media-action="play"]').click();
    await playAndAdvance(page);
    await page.locator('#player-close').click();
    await page.locator(`[data-media-action="select-member"][data-media-target="${video.id}"]`).click();
    const editor = page.locator('.media-import-editor');
    await editor.getByLabel('Title', { exact: true }).fill('Feature');
    await editor.getByLabel('Release year', { exact: true }).fill('2026');
    await editor.getByRole('button', { name: 'Preview destination names', exact: true }).click();
    await expect(page.locator('.media-import-plan > ul li')).toHaveCount(2);
    await expect(page.locator('.media-import-skipped li')).toHaveCount(2);
    await expect(page.locator('.media-import-skipped')).toContainText('extras/interview.mp4');
    await expect(page.locator('.media-import-skipped')).toContainText('soundtrack.flac');
    await editor.getByRole('button', { name: 'Confirm import', exact: true }).click();
    await expect.poll(async () => {
      const list = (await (await request.get(`${server}/api/media-library`)).json()).items;
      return list.some(item => item.id === video.id && item.storageState === 'stored') &&
        list.some(item => item.id === audio.id && item.storageState === 'staged');
    }, { timeout: 70000, intervals: [1000] }).toBe(true);
    const movieFolder = join(fixture.library, 'Movies/Feature (2026)');
    for (const [source, target] of [
      ['feature.mp4', join(movieFolder, 'Feature.2026.mp4')],
      ['feature.en.srt', join(movieFolder, 'Feature.2026.en.srt')],
    ]) {
      expect((await stat(target)).size).toBeGreaterThan(0);
      await expect(stat(join(fixture.source, source))).rejects.toMatchObject({ code: 'ENOENT' });
    }
    expect(await readFile(join(fixture.source, 'notes.txt'), 'utf8')).toBe('This document stays in downloads.');
    for (const source of ['extras/interview.mp4', 'soundtrack.flac']) {
      expect((await stat(join(fixture.source, source))).size).toBeGreaterThan(0);
    }
    const extras = (await (await request.get(`${server}/api/media-library`)).json()).items
      .find(item => item.fileName === 'interview.mp4');
    expect(extras).toMatchObject({ storageState: 'staged' });
    const rejected = await request.get(`${server}/api/media-library/${extras.id}/import?scope=file&category=movie&title=Feature&year=2026`);
    expect(rejected.status()).toBe(409);
    expect(await rejected.text()).toContain('featurettes stay in downloads');
    const removedDecision = await request.post(`${server}/api/media-library/${extras.id}/decision`, { data: { decision: 'kept' } });
    expect(removedDecision.status()).toBe(404);
    await expect(stat(join(movieFolder, 'notes.txt'))).rejects.toMatchObject({ code: 'ENOENT' });
    const content = await request.get(`${server}/api/media-library/${audio.id}/content`);
    expect(content.ok()).toBe(true);
    expect(content.headers()['content-type']).toContain('audio/flac');
    await page.getByRole('button', { name: 'Media library', exact: true }).click();
    await expect(page.locator(`[data-media-id="${audio.id}"]`)).toHaveCount(0);
    await expect(page.locator(`[data-media-id="${extras.id}"]`)).toHaveCount(0);
    expect((await stat(join(movieFolder, 'Feature.2026.mp4'))).size).toBeGreaterThan(0);
    await page.locator('[data-media-filter="movie"]').click();
    await page.locator(`[data-media-id="${video.id}"]`).click();
    await expect(page.locator('.media-members .media-member')).toHaveCount(1);
    await page.locator('#media-actions-toggle').click();
    await page.locator('[data-media-action="request-delete-group"]').click();
    await expect(page.locator('#media-detail .inline-alert')).toContainText('images and documents');
    const [folderDeletion] = await Promise.all([
      page.waitForResponse(response => response.url().includes('/delete?scope=group') && response.request().method() === 'DELETE'),
      page.locator('[data-media-action="delete-group"]').click(),
    ]);
    expect(folderDeletion.ok()).toBe(true);
    await expect(stat(movieFolder)).rejects.toMatchObject({ code: 'ENOENT' });
    if (await page.locator('#confirm-dialog').isVisible()) await page.locator('#confirm-cancel').click();
    expect(await readFile(join(fixture.source, 'notes.txt'), 'utf8')).toBe('This document stays in downloads.');
    for (const source of ['extras/interview.mp4', 'soundtrack.flac']) {
      expect((await stat(join(fixture.source, source))).size).toBeGreaterThan(0);
    }
  });
  test('single-format import copies shared subtitles without taking the remaining download dependency', async ({ request }) => {
    test.setTimeout(120000);
    test.skip(!process.env.E2E_SHARED_FIXTURE, 'Requires isolated shared-subtitle fixtures');
    const fixture = JSON.parse(process.env.E2E_SHARED_FIXTURE);
    const folder = fixture.source, stem = fixture.stem;
    const originalSubtitle = await readFile(join(folder, stem + '.en.srt'));
    let primary, sibling;
    await expect.poll(async () => {
      const listed = (await (await request.get(`${server}/api/media-library`)).json()).items;
      primary = listed.find(item => item.fileName === stem + '.mp4');
      sibling = listed.find(item => item.fileName === stem + '.mkv');
      return primary?.contentState === 'ready' && sibling?.contentState === 'ready';
    }, { timeout: 70000, intervals: [1000] }).toBe(true);
    const preview = await request.get(`${server}/api/media-library/${primary.id}/import?scope=file`);
    expect(preview.ok()).toBe(true);
    const plan = await preview.json();
    expect(plan.files).toHaveLength(1);
    expect(plan.subtitles).toHaveLength(1);
    const imported = await request.post(`${server}/api/media-library/${primary.id}/import`, {
      data: { scope: plan.scope, naming: plan.naming, token: plan.token },
    });
    expect(imported.ok()).toBe(true);
    await expect.poll(async () => {
      const listed = (await (await request.get(`${server}/api/media-library`)).json()).items;
      return listed.find(item => item.id === primary.id)?.storageState;
    }, { timeout: 70000, intervals: [1000] }).toBe('stored');
    await expect.poll(async () => {
      try { await stat(join(folder, stem + '.mp4')); return false; }
      catch (error) { if (error.code !== 'ENOENT') throw error; return true; }
    }, { timeout: 20000 }).toBe(true);
    expect((await stat(join(folder, stem + '.mkv'))).size).toBeGreaterThan(0);
    expect(await readFile(join(folder, stem + '.en.srt'))).toEqual(originalSubtitle);
    expect(await readFile(join(plan.destination, plan.subtitles[0].target))).toEqual(originalSubtitle);
    const deleted = await request.delete(`${server}/api/media-library/${primary.id}/delete?scope=file`);
    expect(deleted.status()).toBe(204);
    expect((await stat(join(folder, stem + '.mkv'))).size).toBeGreaterThan(0);
    expect(await readFile(join(folder, stem + '.en.srt'))).toEqual(originalSubtitle);
    const remaining = (await (await request.get(`${server}/api/media-library`)).json()).items.find(item => item.id === sibling.id);
    expect(remaining).toMatchObject({ storageState: 'staged' });
  });
  test('music inspection reads embedded tags and imports an album track without previews', async ({ page, request }) => {
    test.setTimeout(120000);
    let item;
    await expect.poll(async () => {
      item = (await (await request.get(`${server}/api/media-library?storage=staged`)).json()).items.find(entry => entry.fileName === 'music.flac');
      return item?.contentState;
    }, { timeout: 75000 }).toBe('ready');
    await page.locator(`#library .library-file-target[data-id="${item.id}"]`).click();
    const editor = page.locator('.media-import-editor');
    await expect(editor.getByLabel('Title', { exact: true })).toHaveValue('Tagged Song');
    await expect(editor.getByLabel('Artist', { exact: true })).toHaveValue('Fixture Artist');
    await expect(editor.getByLabel('Album', { exact: true })).toHaveValue('Fixture Album');
    await expect(editor.getByLabel('Track number', { exact: true })).toHaveValue('2');
    await expect(editor.getByLabel('Disc number', { exact: true })).toHaveValue('1');
    await expect(page.locator('.preview-frame')).toHaveCount(0);
    await editor.getByRole('button', { name: 'Preview destination names', exact: true }).click();
    await expect(page.locator('.media-import-plan')).toContainText('Music/Fixture Artist/Fixture Album/Disc 01/02 - Tagged Song.flac');
    await editor.getByRole('button', { name: 'Confirm import', exact: true }).click();
    await expect.poll(async () => (await (await request.get(`${server}/api/media-library/${item.id}`)).json()).storageState,
      { timeout: 75000 }).toBe('stored');
    const stored = await (await request.get(`${server}/api/media-library/${item.id}`)).json();
    expect(stored).toMatchObject({ id: item.id, mediaType: 'audio', libraryCategory: 'music', fileName: '02 - Tagged Song.flac' });
    await page.getByRole('button', { name: 'Media library', exact: true }).click();
    await page.locator('[data-media-filter="music"]').click();
    await expect(page.locator(`[data-media-id="${item.id}"]`)).toContainText('Fixture Album');
  });

  test('TV inspection preserves Season 00 and removes the release group', async ({ page, request }) => {
    test.setTimeout(120000);
    let item;
    await expect.poll(async () => {
      item = (await (await request.get(`${server}/api/media-library?storage=staged`)).json()).items.find(entry => entry.fileName === 'Demo.Show.S00E01.1080p.WEB-DL.x264-GROUP.mp4');
      return item?.contentState;
    }, { timeout: 75000 }).toBe('ready');
    await page.locator(`#library .library-file-target[data-id="${item.id}"]`).click();
    const editor = page.locator('.media-import-editor');
    await expect(editor.getByLabel('Title', { exact: true })).toHaveValue('Demo Show');
    await expect(editor.getByLabel('Season', { exact: true })).toHaveValue('0');
    await expect(editor.getByLabel('Episode', { exact: true })).toHaveValue('1');
    await editor.getByRole('button', { name: 'Preview destination names', exact: true }).click();
    await expect(page.locator('.media-import-plan')).toContainText('TV/Demo Show/Season 00/Demo.Show.S00E01.1080p.WEB-DL.x264.mp4');
    await editor.getByRole('button', { name: 'Confirm import', exact: true }).click();
    await expect.poll(async () => (await (await request.get(`${server}/api/media-library/${item.id}`)).json()).storageState,
      { timeout: 75000 }).toBe('stored');
    await page.getByRole('button', { name: 'Media library', exact: true }).click();
    await page.locator('[data-media-filter="series"]').click();
    await expect(page.locator(`[data-media-id="${item.id}"]`)).toContainText('Demo Show');
  });

  test('background synchronization removes externally deleted media and closes its player', async ({ page, request }) => {
    test.setTimeout(180000);
    test.skip(!process.env.E2E_SYNC_FIXTURE, 'Requires the isolated synchronization fixture.');
    const fixture = JSON.parse(process.env.E2E_SYNC_FIXTURE);
    const listed = async () => (await (await request.get(`${server}/api/media-library`)).json()).items;
    await expect.poll(async () => {
      const items = await listed();
      return ['sync video.mp4', 'sync audio.flac', 'surviving audio.flac']
        .every(name => items.some(item => item.fileName === name && item.contentState === 'ready'));
    }, { timeout: 75000, intervals: [1000] }).toBe(true);
    const items = await listed();
    const video = items.find(item => item.fileName === 'sync video.mp4');
    const audio = items.find(item => item.fileName === 'sync audio.flac');
    const survivor = items.find(item => item.fileName === 'surviving audio.flac');
    await expect.poll(async () => (await listed()).find(item => item.id === video.id)?.previewCount,
      { timeout: 90000, intervals: [1000] }).toBe(12);
    await page.getByRole('button', { name: 'Media library', exact: true }).click();
    await page.locator('.media-list-card').filter({ has: page.getByText('automatic sync fixture', { exact: true }) }).click();
    await page.locator(`[data-media-action="select-member"][data-media-target="${audio.id}"]`).click();
    await page.locator('[data-media-action="play"]').click();
    await playAndAdvance(page);
    await unlink(join(fixture.folder, video.fileName));
    await unlink(join(fixture.folder, audio.fileName));
    await expect.poll(async () => {
      const current = await listed();
      return current.some(item => item.id === video.id || item.id === audio.id);
    }, { timeout: 75000, intervals: [1000] }).toBe(false);
    await expect(page.locator('#player-dialog')).toBeHidden();
    await expect(page.locator('.media-detail-header h2')).toHaveText(survivor.fileName);
    for (const item of [video, audio]) {
      expect((await request.get(`${server}/api/media-library/${item.id}`)).status()).toBe(404);
      expect((await request.get(`${server}/api/media-library/${item.id}/content`)).status()).toBe(404);
      await expect(stat(join(fixture.configuration, 'media-previews', item.id))).rejects.toMatchObject({ code: 'ENOENT' });
    }
    const snapshot = JSON.parse(await readFile(join(fixture.configuration, 'media-library.json'), 'utf8'));
    expect(snapshot.items[video.id]).toBeUndefined();
    expect(snapshot.items[audio.id]).toBeUndefined();
    expect(snapshot.items[survivor.id]).toBeTruthy();
    expect((await stat(join(fixture.folder, survivor.fileName))).size).toBe(survivor.size);
    expect(await readFile(join(fixture.folder, 'notes.txt'), 'utf8')).toBe('Synchronization must preserve this document.');
  });

  test('browser-playable multi-audio MKV switches audio tracks natively via ?audio= without server conversion', async ({ page, request }) => {
    test.setTimeout(90000);
    const state = await (await request.get(`${server}/api/state`)).json();
    const scratch = await mkdtemp(join(tmpdir(), 'ct-dual-mkv-'));
    const mkvName = 'native dual audio.mkv';
    const mkvPath = join(state.Config.DownloadDirectory, mkvName);
    const srtPath = join(scratch, 'captions.srt');
    try {
      await writeFile(srtPath, '1\n00:00:00,000 --> 00:00:08,000\nCloud Torrent native dual audio\n');
      execFileSync('ffmpeg', [
        '-hide_banner', '-loglevel', 'error', '-y',
        '-f', 'lavfi', '-i', 'testsrc=size=320x180:rate=24',
        '-f', 'lavfi', '-i', 'anullsrc=r=48000:cl=stereo',
        '-f', 'lavfi', '-i', 'anoisesrc=d=8:c=pink:r=48000:a=0.5',
        '-i', srtPath,
        '-t', '6',
        '-map', '0:v', '-map', '1:a', '-map', '2:a', '-map', '3:0',
        '-c:v', 'libx264', '-pix_fmt', 'yuv420p',
        '-c:a:0', 'aac', '-b:a:0', '32k', '-metadata:s:a:0', 'language=yue', '-metadata:s:a:0', 'title=Cantonese', '-disposition:a:0', 'default',
        '-c:a:1', 'aac', '-b:a:1', '320k', '-metadata:s:a:1', 'language=cmn', '-metadata:s:a:1', 'title=Mandarin', '-disposition:a:1', '0',
        '-c:s', 'srt', '-metadata:s:s:0', 'language=chi',
        mkvPath,
      ]);

      const prepared = [];
      page.on('request', req => {
        if (req.method() === 'POST' && req.url().endsWith('/api/media/prepare')) prepared.push(req.url());
      });

      await page.goto(server);
      await expect(page.locator('#connection')).toHaveText('Connected');
      await page.getByRole('button', { name: 'Downloads', exact: true }).click();
      await page.locator('#library .row').filter({ hasText: mkvName }).getByRole('button', { name: `Play ${mkvName}`, exact: true }).click();
      await expect(page.locator('#player-title')).toHaveText(mkvName);
      await playAndAdvance(page);
      expect(await mediaTech(page).evaluate(video => video.videoWidth)).toBeGreaterThan(0);
      expect(await page.evaluate(() => Boolean(document.querySelector('#video hlsjs-video')?.engine))).toBe(false);
      expect(prepared).toHaveLength(0);

      await page.getByLabel('Subtitles', { exact: true }).selectOption('3');
      await expect(page.locator('#video .vjs-text-track-display')).toContainText('Cloud Torrent native dual audio');
      await page.evaluate(() => { document.getElementById('video').vjs10.currentTime(2.2); });
      await expect.poll(() => mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThanOrEqual(2);

      await page.getByLabel('Audio track', { exact: true }).selectOption('2');
      await expect.poll(() => mediaTech(page).evaluate(video => video.currentSrc)).toContain('audio=2');
      await playAndAdvance(page);
      await expect.poll(() => mediaTech(page).evaluate(video => video.webkitAudioDecodedByteCount ?? 0), { timeout: 15000 }).toBeGreaterThan(10000);
      expect(await mediaTech(page).evaluate(video => video.currentTime)).toBeGreaterThanOrEqual(2);
      await expect(page.locator('#video .vjs-text-track-display')).toContainText('Cloud Torrent native dual audio');
      expect(prepared).toHaveLength(0);
      await page.getByLabel('Close player').click();
    } finally {
      await unlink(mkvPath).catch(() => {});
      await rm(scratch, { recursive: true, force: true }).catch(() => {});
    }
  });

  test('real watch history and watchlist persist across browser reloads and resume playback', async ({ page, request }) => {
    test.setTimeout(90000);
    const state = await (await request.get(`${server}/api/state`)).json();
    const dlDir = state.Config.DownloadDirectory;
    const clipName = 'watch-resume-fixture.mp4';
    const clipPath = join(dlDir, clipName);
    await copyFile(join(dlDir, 'native movie #1.mp4'), clipPath);
    let watchId = '';
    try {
      // 1. Seed watch progress on real Go server via real playback, reload browser, and verify Video.js 10 resumes cleanly.
      await page.goto(server);
      await expect(page.locator('#connection')).toHaveText('Connected');
      await page.getByRole('button', { name: 'Downloads', exact: true }).click();
      await page.locator('#library .row').filter({ hasText: clipName }).getByRole('button', { name: `Play ${clipName}`, exact: true }).click();
      await playAndAdvance(page);
      await page.evaluate(() => {
        const p = document.getElementById('video').vjs10;
        p.pause();
        p.currentTime(8.5);
      });
      await expect.poll(() => mediaTech(page).evaluate(v => v.currentTime)).toBeCloseTo(8.5, 0);
      await page.getByLabel('Close player').click();
      await expect.poll(async () => {
        const hist = await (await request.get(`${server}/api/watch-history`)).json();
        return (hist.items || []).find(entry => entry.path === clipName)?.position ?? 0;
      }, { timeout: 15000 }).toBeGreaterThanOrEqual(7);

      await page.reload();
      await expect(page.locator('#connection')).toHaveText('Connected');
      await page.getByRole('button', { name: 'Downloads', exact: true }).click();
      await page.locator('#library .row').filter({ hasText: clipName }).getByRole('button', { name: `Play ${clipName}`, exact: true }).click();
      await expect.poll(() => mediaTech(page).evaluate(v => v.currentTime), { timeout: 15000 }).toBeGreaterThanOrEqual(7);
      await page.getByLabel('Close player').click();

      // 2. Real Watchlist CRUD persists on disk across full browser reload and removes via UI.
      const created = await request.post(`${server}/api/watchlist`, {
        data: {
          catalogId: 'tt0133093',
          kind: 'movie',
          name: 'The Matrix',
          year: 1999,
          minQuality: '1080p',
          preferChineseSub: true,
          excludeCam: true,
          autoDownload: false,
        },
      });
      expect(created.ok()).toBe(true);
      const saved = await created.json();
      watchId = saved.item?.id || saved.id;
      expect(watchId).toBeTruthy();

      await page.reload();
      await expect(page.locator('#connection')).toHaveText('Connected');
      await page.getByRole('button', { name: 'Movies & TV', exact: true }).click();
      await page.locator('#movies-kind-watchlist').click();
      const card = page.locator('.watchlist-card').filter({ hasText: 'The Matrix' });
      await expect(card).toBeVisible();
      await card.locator('.watchlist-card-remove').click();
      await expect(card).toHaveCount(0);

      const afterDelete = await (await request.get(`${server}/api/watchlist`)).json();
      expect((afterDelete.items || []).some(item => item.id === watchId)).toBe(false);
      watchId = '';
    } finally {
      if (watchId) await request.delete(`${server}/api/watchlist?id=${encodeURIComponent(watchId)}`).catch(() => {});
      await unlink(clipPath).catch(() => {});
    }
  });

  test('real sidecar SRT/ASS subtitles convert without transcoding and embedded MKV captions hit disk cache', async ({ page, request }) => {
    test.setTimeout(90000);
    const state = await (await request.get(`${server}/api/state`)).json();
    const dlDir = state.Config.DownloadDirectory;
    const clipName = 'sidecar-ass-fixture.mp4';
    const clipPath = join(dlDir, clipName);
    const assSidecar = join(dlDir, 'sidecar-ass-fixture.zh.ass');
    const assContent = [
      '[Script Info]',
      'ScriptType: v4.00+',
      '[Events]',
      'Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text',
      'Dialogue: 0,0:00:00.00,0:00:15.00,Default,,0,0,0,,{\\an2}真实外挂ASS中文字幕',
      '',
    ].join('\n');
    await copyFile(join(dlDir, 'native movie #1.mp4'), clipPath);
    await writeFile(assSidecar, assContent, 'utf8');
    try {
      const prepared = [];
      page.on('request', req => {
        if (req.method() === 'POST' && req.url().endsWith('/api/media/prepare')) prepared.push(req.url());
      });

      await page.goto(server);
      await expect(page.locator('#connection')).toHaveText('Connected');
      await page.getByRole('button', { name: 'Downloads', exact: true }).click();
      await page.locator('#library .row').filter({ hasText: clipName }).getByRole('button', { name: `Play ${clipName}`, exact: true }).click();
      await playAndAdvance(page);
      const subSelect = page.getByLabel('Subtitles', { exact: true });
      const assValue = await subSelect.locator('option').evaluateAll(opts =>
        opts.find(o => o.value.startsWith('sidecar:') && o.value.includes('.zh.ass'))?.value || ''
      );
      expect(assValue).toContain('sidecar:');
      await subSelect.selectOption(assValue);
      await expect(page.locator('#video .vjs-text-track-display')).toContainText('真实外挂ASS中文字幕');
      expect(prepared).toHaveLength(0);
      await page.getByLabel('Close player').click();

      // Verify embedded MKV subtitle extraction succeeds and second request serves identical cached WebVTT cleanly.
      const subUrl = `${server}/api/media/subtitles?path=${encodeURIComponent('compatible movie.mkv')}&stream=3`;
      const firstSub = await request.get(subUrl);
      expect(firstSub.ok()).toBe(true);
      const firstBody = await firstSub.text();
      expect(firstBody).toContain('WEBVTT');
      expect(firstBody).toContain('Cloud Torrent playback integration');

      const secondSub = await request.get(subUrl);
      expect(secondSub.ok()).toBe(true);
      expect(await secondSub.text()).toBe(firstBody);
    } finally {
      await unlink(assSidecar).catch(() => {});
      await unlink(clipPath).catch(() => {});
    }
  });
});
