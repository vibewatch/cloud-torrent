#!/usr/bin/env node
/**
 * Reproducible documentation screenshot generator for docs/images/*.png.
 *
 * Usage:
 *   BASE_URL=http://127.0.0.1:3000 CHROME_PATH=/path/to/chrome node scripts/capture-docs-screenshots.mjs
 */
import { chromium } from '@playwright/test';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const outDir = join(repoRoot, 'docs', 'images');
const baseURL = process.env.BASE_URL || 'http://127.0.0.1:3000';
const executablePath = process.env.CHROME_PATH || '/usr/bin/google-chrome';

const browser = await chromium.launch({
  executablePath,
  args: ['--no-sandbox', '--disable-gpu', '--disable-accelerated-video-decode'],
});

try {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();

  // 1. Movies & TV release wall (desktop)
  await page.goto(`${baseURL}/?view=movies`, { waitUntil: 'domcontentloaded' });
  await page.waitForSelector('#movie-wall .movie-card', { timeout: 15000 }).catch(() => {});
  await page.waitForTimeout(800);
  await page.screenshot({ path: join(outDir, 'movies-discovery.png') });
  console.log('Captured docs/images/movies-discovery.png');

  // 2. Movie detail modal
  const firstCard = page.locator('#movie-wall .movie-card').first();
  if (await firstCard.count()) {
    await firstCard.click();
    await page.waitForSelector('#movie-dialog[open]', { timeout: 8000 }).catch(() => {});
    await page.waitForTimeout(600);
    await page.screenshot({ path: join(outDir, 'movie-detail.png') });
    console.log('Captured docs/images/movie-detail.png');
    await page.keyboard.press('Escape');
    await page.waitForTimeout(200);
  }

  // 3. Resource search (single-row sticky header + custom recent-search combobox)
  await page.locator('.main-nav [data-view="discover"]').click();
  await page.waitForSelector('#discover-view:not([hidden])');
  await page.waitForTimeout(400);
  await page.screenshot({ path: join(outDir, 'search-torrents.png') });
  console.log('Captured docs/images/search-torrents.png');

  // 4. Unified Downloads workspace (self-contained rows + flush-right controls + sparkline)
  await page.locator('.main-nav [data-view="library"]').click();
  await page.waitForSelector('#library-view:not([hidden])');
  await page.waitForTimeout(600);
  await page.screenshot({ path: join(outDir, 'files-downloads.png') });
  console.log('Captured docs/images/files-downloads.png');

  // 5. Curated Media library gallery
  await page.locator('.main-nav [data-view="media"]').click();
  await page.waitForSelector('#media-view:not([hidden])');
  await page.waitForTimeout(800);
  await page.screenshot({ path: join(outDir, 'media-library.png') });
  console.log('Captured docs/images/media-library.png');

  // 6. Settings + live Diagnostics observability panel
  await page.locator('#settings-button').click();
  await page.waitForSelector('#settings-dialog:not([hidden])');
  await page.waitForTimeout(400);
  await page.screenshot({ path: join(outDir, 'settings.png') });
  console.log('Captured docs/images/settings.png');

  // 7. Mobile responsive view (390x844)
  const mobilePage = await browser.newPage({ viewport: { width: 390, height: 844 } });
  await mobilePage.goto(`${baseURL}/?view=movies`, { waitUntil: 'domcontentloaded' });
  await mobilePage.waitForSelector('#movie-wall .movie-card', { timeout: 15000 }).catch(() => {});
  await mobilePage.waitForTimeout(700);
  await mobilePage.screenshot({ path: join(outDir, 'mobile-view.png') });
  console.log('Captured docs/images/mobile-view.png');
  await mobilePage.close();
} finally {
  await browser.close();
}
