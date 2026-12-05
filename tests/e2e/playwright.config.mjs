import { defineConfig } from '@playwright/test';
import { mkdirSync } from 'node:fs';

const browserWork = new URL('../.browser-work/', import.meta.url).pathname;
mkdirSync(browserWork, { recursive: true });
process.env.TMPDIR = browserWork;

export default defineConfig({
  testDir: '.',
  testMatch: '**/*.spec.mjs',
  fullyParallel: true,
  workers: 2,
  retries: process.env.CI ? 1 : 0,
  timeout: 30000,
  outputDir: '../../test-results',
  reporter: 'list',
  use: {
    baseURL: process.env.E2E_BASE_URL || process.env.E2E_REAL_URL || 'http://127.0.0.1:4178',
    headless: true,
    launchOptions: {
      executablePath: process.env.CHROME_PATH || '/usr/bin/google-chrome',
      // Avoid hardware codec probing deadlocks on headless hosts without a GPU.
      args: ['--no-sandbox', '--disable-gpu', '--disable-accelerated-video-decode'],
    },
    screenshot: 'only-on-failure',
  },
  webServer: process.env.E2E_BASE_URL || process.env.E2E_REAL_URL ? undefined : {
    command: 'node tests/e2e/server.mjs',
    url: 'http://127.0.0.1:4178',
    reuseExistingServer: false,
    cwd: new URL('../..', import.meta.url).pathname,
  },
});
