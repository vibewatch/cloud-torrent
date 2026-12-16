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

  const alignment = await page.evaluate(() => {
    const rows = [...document.querySelectorAll('#library .library-row')].map(row => {
      const rr = row.getBoundingClientRect();
      const end = row.querySelector('.library-row-end')?.getBoundingClientRect();
      const padRight = parseFloat(getComputedStyle(row).paddingRight) || 0;
      return end ? Math.abs((rr.right - padRight) - end.right) : 0;
    });
    return rows;
  });
  for (const delta of alignment) {
    expect(delta).toBeLessThanOrEqual(2);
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
  await page.locator('#player-advanced-audio summary').click();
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
  await page.locator('#config-directory').fill('./downloads-overlap');
  await page.getByRole('button', { name: 'Save settings', exact: true }).click();
  await expect(page.locator('#settings-panel-general .dialog-error')).toContainText('must not overlap');
  await page.locator('[data-settings-tab="playback"]').click();
  await expect(page.locator('#settings-dialog .dialog-error')).toHaveCount(0);
  await page.locator('[data-settings-tab="general"]').click();
  await expect(page.locator('#settings-dialog .dialog-error')).toHaveCount(0);

  // 2. Diagnostics download failure uses error styling and clears when collapsing <details>.
  const diagnostics = page.locator('#settings-dialog details').filter({ has: page.locator('summary', { hasText: /^Diagnostics$/ }) });
  await diagnostics.locator('summary').click();
  await diagnostics.getByRole('button', { name: /^Download diagnostics$/ }).click();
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





