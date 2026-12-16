import { spawn } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import { createSocket } from 'node:dgram';
import { copyFile, mkdir, readFile, rm, stat, writeFile } from 'node:fs/promises';
import { createServer } from 'node:net';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout as sleep } from 'node:timers/promises';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const work = join(root, 'tests', '.browser-work', `integration-${randomUUID()}`);
const downloads = join(work, 'downloads');
const configuration = join(work, 'config');
const library = join(work, 'library');
const secondLibrary = join(work, 'second-library');
const binary = join(work, 'cloud-torrent');
const controller = new AbortController();
const children = new Set();
let server, serverLog = '', reservations = [];
const environment = { ...process.env, TMPDIR: work, GOTMPDIR: work };
const interrupt = () => controller.abort(new Error('Integration run interrupted'));
process.once('SIGINT', interrupt);
process.once('SIGTERM', interrupt);

function start(command, args, options = {}) {
  controller.signal.throwIfAborted();
  const child = spawn(command, args, { cwd: root, env: environment, stdio: 'inherit', ...options });
  children.add(child);
  child.finished = new Promise((resolve, reject) => {
    child.once('error', reject);
    child.once('close', (code, signal) => resolve({ code, signal }));
  });
  // Shutdown must also be safe if spawning fails before a caller starts awaiting.
  child.finished.catch(() => {});
  child.once('close', () => children.delete(child));
  return child;
}
async function stop(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  child.kill('SIGTERM');
  const exited = await Promise.race([child.finished.then(() => true, () => true), sleep(8000, undefined, { ref: false }).then(() => false)]);
  if (!exited) {
    child.kill('SIGKILL');
    await Promise.race([child.finished.catch(() => {}), sleep(3000, undefined, { ref: false })]);
  }
}
async function run(command, args, timeout = 120000, options = {}) {
  const child = start(command, args, options);
  let timer, onAbort;
  try {
    const result = await Promise.race([
      child.finished,
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error(`${command} exceeded ${timeout / 1000}s`)), timeout);
        onAbort = () => reject(controller.signal.reason);
        controller.signal.addEventListener('abort', onAbort, { once: true });
      }),
    ]);
    if (result.code !== 0) throw new Error(`${command} failed (${result.signal || `exit ${result.code}`})`);
  } finally {
    clearTimeout(timer);
    controller.signal.removeEventListener('abort', onAbort);
    await stop(child);
  }
}
async function reservePort(withUDP = false) {
  for (let attempt = 0; attempt < 20; attempt++) {
    const tcp = createServer();
    await new Promise((resolve, reject) => { tcp.once('error', reject); tcp.listen(0, '127.0.0.1', resolve); });
    const port = tcp.address().port;
    const udp = withUDP ? createSocket('udp4') : null;
    if (udp) {
      try { await new Promise((resolve, reject) => { udp.once('error', reject); udp.bind(port, '127.0.0.1', resolve); }); }
      catch {
        udp.close();
        await new Promise(resolve => tcp.close(resolve));
        continue;
      }
    }
    reservations.push(async () => {
      if (udp) await new Promise(resolve => udp.close(resolve));
      await new Promise(resolve => tcp.close(resolve));
    });
    return port;
  }
  throw new Error('Could not reserve an available loopback TCP/UDP port');
}
async function releasePorts() {
  const held = reservations; reservations = [];
  await Promise.all(held.map(close => close()));
}
async function waitForServer(url) {
  for (let attempt = 0; attempt < 150; attempt++) {
    controller.signal.throwIfAborted();
    if (server.exitCode !== null || server.signalCode !== null) throw new Error(`Integration server exited before becoming ready.\n${serverLog}`);
    try {
      const response = await fetch(`${url}/api/state`, { signal: AbortSignal.timeout(1000) });
      if (response.ok) {
        const state = await response.json();
        if (!state.Media?.Available) throw new Error('FFmpeg and ffprobe must be installed for media integration');
        const libraryResponse = await fetch(`${url}/api/library?limit=10`, { signal: AbortSignal.timeout(1000) });
        if (libraryResponse.ok) {
          const listing = await libraryResponse.json();
          if (listing.items?.length >= 3) return;
        }
      }
    } catch (error) {
      if (error.message.includes('must be installed')) throw error;
    }
    await sleep(200, undefined, { signal: controller.signal });
  }
  throw new Error(`Integration server did not become ready.\n${serverLog}`);
}

try {
  await mkdir(work, { recursive: true, mode: 0o700 });
  await mkdir(downloads, { mode: 0o700 });
  await mkdir(configuration, { mode: 0o700 });
  await writeFile(join(work, 'captions.srt'), '1\n00:00:00,000 --> 00:00:15,900\nCloud Torrent playback integration\n', { mode: 0o600 });
  console.log('Generating local 16-second video/audio fixtures (requires ffmpeg and ffprobe)…');
  await run('ffprobe', ['-v', 'error', '-version'], 10000, { stdio: 'ignore' });
  const ffmpeg = args => run('ffmpeg', ['-hide_banner', '-loglevel', 'error', '-nostdin', '-y', ...args]);
  const video = ['-f', 'lavfi', '-i', 'testsrc2=size=320x180:rate=24'];
  await ffmpeg([...video, '-f', 'lavfi', '-i', 'sine=frequency=440:sample_rate=48000',
    '-i', join(work, 'captions.srt'), '-t', '16', '-map', '0:v', '-map', '1:a', '-map', '2:s',
    '-c:v', 'libx264', '-preset', 'ultrafast', '-pix_fmt', 'yuv420p', '-threads', '1', '-c:a', 'aac',
    '-c:s', 'mov_text', '-metadata:s:s:0', 'language=eng', '-movflags', '+faststart', join(downloads, 'native movie #1.mp4')]);
  await ffmpeg([...video, '-f', 'lavfi', '-i', 'sine=frequency=440:sample_rate=48000',
    '-f', 'lavfi', '-i', 'sine=frequency=660:sample_rate=48000', '-i', join(work, 'captions.srt'),
    '-t', '16', '-map', '0:v', '-map', '1:a', '-map', '2:a', '-map', '3:s',
    '-c:v', 'mpeg4', '-q:v', '4', '-threads', '1', '-c:a', 'pcm_s16le', '-c:s', 'srt',
    '-metadata:s:a:0', 'language=eng', '-metadata:s:a:1', 'language=fra', '-metadata:s:s:0', 'language=eng',
    join(downloads, 'compatible movie.mkv')]);
  await ffmpeg(['-f', 'lavfi', '-i', 'sine=frequency=330:sample_rate=48000', '-t', '16',
    '-c:a', 'flac', '-threads', '1', '-metadata', 'title=Tagged Song', '-metadata', 'artist=Fixture Artist',
    '-metadata', 'album=Fixture Album', '-metadata', 'track=2/10', '-metadata', 'disc=1/2', join(downloads, 'music.flac')]);
  await copyFile(join(downloads, 'native movie #1.mp4'), join(downloads, 'Demo.Show.S00E01.1080p.WEB-DL.x264-GROUP.mp4'));
  const titleFile = 'duplicate title fixture.mp4', titleID = 'tt9999999';
  await mkdir(library);
  await mkdir(secondLibrary);
  for (const name of ['native movie #1.mp4', 'compatible movie.mkv']) {
    await copyFile(join(downloads, name), join(library, name));
  }
  await copyFile(join(downloads, 'native movie #1.mp4'), join(secondLibrary, 'other library video.mp4'));
  const syncFolder = join(library, 'automatic sync fixture');
  await mkdir(syncFolder);
  await copyFile(join(downloads, 'native movie #1.mp4'), join(syncFolder, 'sync video.mp4'));
  await copyFile(join(downloads, 'music.flac'), join(syncFolder, 'sync audio.flac'));
  await copyFile(join(downloads, 'music.flac'), join(syncFolder, 'surviving audio.flac'));
  await writeFile(join(syncFolder, 'notes.txt'), 'Synchronization must preserve this document.');
  environment.E2E_SYNC_FIXTURE = JSON.stringify({ folder: syncFolder, configuration });
  const keepSource = join(downloads, 'keep folder #1');
  await mkdir(join(keepSource, 'extras'), { recursive: true });
  await copyFile(join(downloads, 'native movie #1.mp4'), join(keepSource, 'feature.mp4'));
  await copyFile(join(downloads, 'music.flac'), join(keepSource, 'soundtrack.flac'));
  await copyFile(join(downloads, 'native movie #1.mp4'), join(keepSource, 'extras', 'interview.mp4'));
  await copyFile(join(work, 'captions.srt'), join(keepSource, 'feature.en.srt'));
  await writeFile(join(keepSource, 'notes.txt'), 'This document stays in downloads.');
  environment.E2E_KEEP_FIXTURE = JSON.stringify({ source: keepSource, library: secondLibrary, destination: join(secondLibrary, 'Movies/Feature (2026)') });
  const sharedSource = join(downloads, 'shared subtitle fixture');
  const sharedStem = 'Shared.Film.2026.1080p';
  await mkdir(sharedSource);
  await copyFile(join(downloads, 'native movie #1.mp4'), join(sharedSource, sharedStem + '.mp4'));
  await copyFile(join(downloads, 'compatible movie.mkv'), join(sharedSource, sharedStem + '.mkv'));
  await writeFile(join(sharedSource, sharedStem + '.en.srt'), '1\n00:00:00,000 --> 00:00:15,000\nShared subtitle\n');
  environment.E2E_SHARED_FIXTURE = JSON.stringify({ source: sharedSource, library: secondLibrary, stem: sharedStem });
  const archiveFile = 'archive feature.mp4';
  await copyFile(join(downloads, 'native movie #1.mp4'), join(downloads, archiveFile));
  const archiveBytes = await readFile(join(downloads, archiveFile)), pieceLength = 65536, pieces = [];
  for (let offset = 0; offset < archiveBytes.length; offset += pieceLength) {
    pieces.push(createHash('sha1').update(archiveBytes.subarray(offset, offset + pieceLength)).digest());
  }
  const bstring = value => {
    const bytes = Buffer.isBuffer(value) ? value : Buffer.from(value);
    return Buffer.concat([Buffer.from(`${bytes.length}:`), bytes]);
  };
  const info = Buffer.concat([Buffer.from(`d6:lengthi${archiveBytes.length}e4:name`), bstring(archiveFile),
    Buffer.from(`12:piece lengthi${pieceLength}e6:pieces`), bstring(Buffer.concat(pieces)), Buffer.from('e')]);
  const torrent = Buffer.concat([Buffer.from('d4:info'), info, Buffer.from('e')]);
  environment.E2E_ARCHIVE_FIXTURE = JSON.stringify({
    name: archiveFile, hash: createHash('sha1').update(info).digest('hex'), torrent: torrent.toString('base64'),
    library, secondLibrary,
  });
  const now = new Date().toISOString();
  const title = { id: titleID, kind: 'movie', name: 'Title protection fixture', year: new Date().getUTCFullYear(),
    searchQuery: 'Title protection fixture', published: now, metadata: true };
  const titleHashes = [randomUUID(), randomUUID()].map(value => value.replaceAll('-', '') + '12345678');
  await copyFile(join(downloads, 'native movie #1.mp4'), join(downloads, titleFile));
  await copyFile(join(downloads, titleFile), join(library, titleFile));
  await writeFile(join(configuration, 'media-catalog.json'), JSON.stringify({
    version: 2, moviesUpdated: now, seriesUpdated: now, series: [],
    movies: [{ release: title, downloads: [{ name: 'Another fixture version', magnet: `magnet:?xt=urn:btih:${titleHashes[0]}` }] }],
  }), { mode: 0o600 });
  await writeFile(join(configuration, 'media-library.json'), JSON.stringify({
    version: 1, acquisitions: {}, items: { 'title-fixture': {
      id: 'title-fixture', catalog: title, downloadDirectory: library, path: titleFile, deletePath: titleFile,
      fileName: titleFile, size: (await stat(join(downloads, titleFile))).size, contentState: 'ready',
      previewState: 'pending', deleteState: 'active', createdAt: now, updatedAt: now,
    } },
  }), { mode: 0o600 });
  environment.E2E_TITLE_FIXTURE = JSON.stringify({ id: titleID, itemId: 'title-fixture', hashes: titleHashes });
  const shelf = join(downloads, 'shelf # &');
  await mkdir(shelf);
  await Promise.all(Array.from({ length: 125 }, (_, index) => writeFile(join(shelf, `note ${String(index).padStart(3, '0')}.txt`), `Library fixture ${index}\n`)));
  console.log('Building the current embedded application…');
  await run('go', ['build', '-o', binary, './cmd/cloud-torrent'], 300000);
  const port = await reservePort(), peerPort = await reservePort(true);
  const config = join(configuration, 'cloud-torrent.json');
  await writeFile(config, JSON.stringify({
    DownloadDirectory: downloads, IncomingPort: peerPort, AutoStart: false,
    MediaDirectories: [{ Name: 'Main library', Path: library }, { Name: 'Second library', Path: secondLibrary }],
    DefaultMediaDirectory: library,
    EnableUpload: false, EnableSeeding: false, DisableEncryption: false,
  }), { mode: 0o600 });
  await releasePorts();
  const url = `http://127.0.0.1:${port}`;
  server = start(binary, ['--host', '127.0.0.1', '--port', String(port), '--config-path', config], {
    stdio: ['ignore', 'pipe', 'pipe'],
    env: { ...environment, AUTH: '', TITLE: 'Cloud Torrent integration', PORT: String(port) },
  });
  const collect = chunk => { serverLog = (serverLog + chunk.toString()).slice(-128000); };
  server.stdout.on('data', collect); server.stderr.on('data', collect);
  await waitForServer(url);
  console.log(`Integration server ready at ${url}; verifying production observability endpoints…`);
  const healthRes = await fetch(`${url}/healthz`, { signal: AbortSignal.timeout(5000) });
  if (!healthRes.ok || !(healthRes.headers.get('permissions-policy') || '').includes('camera=()')) {
    throw new Error(`Missing expected Permissions-Policy header on /healthz: ${healthRes.headers.get('permissions-policy')}`);
  }
  const metricsRes = await fetch(`${url}/metrics`, { signal: AbortSignal.timeout(5000) });
  const metricsText = await metricsRes.text();
  if (!metricsRes.ok || !metricsText.includes('cloud_torrent_http_requests_total') || !metricsText.includes('cloud_torrent_go_goroutines')) {
    throw new Error(`Invalid /metrics response (${metricsRes.status})`);
  }
  const telPost = await fetch(`${url}/api/telemetry`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      events: [
        { type: 'page_view', view: 'movies' },
        { type: 'vital', view: 'movies', metric: 'fcp', valueMs: 310 },
        { type: 'js_error', view: 'media', name: 'TestError', message: 'Failed /secret/PrivateFilm.mkv https://example.com/x?token=abc' },
      ],
    }),
    signal: AbortSignal.timeout(5000),
  });
  if (telPost.status !== 202) throw new Error(`POST /api/telemetry expected 202, got ${telPost.status}`);
  const telSummaryRes = await fetch(`${url}/api/telemetry/summary`, { signal: AbortSignal.timeout(5000) });
  const telSummaryText = await telSummaryRes.text();
  if (!telSummaryRes.ok || telSummaryText.includes('PrivateFilm.mkv') || telSummaryText.includes('token=abc')) {
    throw new Error(`GET /api/telemetry/summary failed or leaked PII: ${telSummaryText}`);
  }
  console.log('Observability checks (/metrics, /api/telemetry, Permissions-Policy) passed; running unmocked Chrome tests…');
  environment.E2E_REAL_URL = url;
  environment.E2E_BASE_URL = url;
  await run(process.execPath, ['node_modules/@playwright/test/cli.js', 'test', '--config', 'tests/e2e/playwright.config.mjs',
    'tests/e2e/real-media.spec.mjs', ...process.argv.slice(2)], 360000);
  server.kill('SIGTERM');
  const shutdown = await Promise.race([
    server.finished,
    sleep(15000, undefined, { ref: false }).then(() => { throw new Error('Server did not shut down gracefully within 15 seconds'); }),
  ]);
  if (shutdown.code !== 0 || shutdown.signal) throw new Error(`Ungraceful server shutdown: ${JSON.stringify(shutdown)}`);

  // Phase 2: Real authenticated server browser E2E (First-Run Setup, 60s Mobile Pairing, Admin Invite & Member RBAC).
  console.log('Starting authenticated integration server (--setup-mode) for real browser auth/invite/RBAC E2E…');
  const authWork = join(work, 'auth-server');
  const authConfigDir = join(authWork, 'config');
  const authDownloads = join(authWork, 'downloads');
  const authLibrary = join(authWork, 'media');
  await mkdir(authConfigDir, { recursive: true, mode: 0o700 });
  await mkdir(authDownloads, { recursive: true, mode: 0o700 });
  await mkdir(authLibrary, { recursive: true, mode: 0o700 });
  const authPort = await reservePort(), authPeerPort = await reservePort(true);
  const authConfig = join(authConfigDir, 'cloud-torrent.json');
  await writeFile(authConfig, JSON.stringify({
    DownloadDirectory: authDownloads, IncomingPort: authPeerPort, AutoStart: false,
    MediaDirectories: [{ Name: 'Main', Path: authLibrary }],
    DefaultMediaDirectory: authLibrary,
    EnableUpload: false, EnableSeeding: false, DisableEncryption: false,
  }), { mode: 0o600 });
  await releasePorts();
  const authUrl = `http://127.0.0.1:${authPort}`;
  let authLog = '';
  let capturedSetupToken = '';
  const authProc = start(binary, ['--host', '127.0.0.1', '--port', String(authPort), '--config-path', authConfig, '--setup-mode', '--public-url', authUrl], {
    stdio: ['ignore', 'pipe', 'pipe'],
    env: { ...environment, AUTH: '', TITLE: 'Cloud Torrent Auth E2E', PORT: String(authPort), LOG_FORMAT: 'text' },
  });
  const collectAuth = chunk => {
    const text = chunk.toString();
    authLog = (authLog + text).slice(-64000);
    const m = authLog.match(/setup token:\s*([a-f0-9]{16,})/i);
    if (m) capturedSetupToken = m[1];
  };
  authProc.stdout.on('data', collectAuth);
  authProc.stderr.on('data', collectAuth);
  for (let attempt = 0; attempt < 100; attempt++) {
    controller.signal.throwIfAborted();
    if (authProc.exitCode !== null || authProc.signalCode !== null) {
      throw new Error(`Authenticated server exited prematurely.\n${authLog}`);
    }
    if (capturedSetupToken) {
      try {
        const res = await fetch(`${authUrl}/healthz`, { signal: AbortSignal.timeout(1000) });
        if (res.ok) break;
      } catch { /* retry */ }
    }
    await sleep(200, undefined, { signal: controller.signal });
  }
  if (!capturedSetupToken) throw new Error(`Failed to capture --setup-mode token.\n${authLog}`);
  environment.E2E_AUTH_URL = authUrl;
  environment.E2E_AUTH_SETUP_TOKEN = capturedSetupToken;
  environment.E2E_BASE_URL = authUrl;
  await run(process.execPath, ['node_modules/@playwright/test/cli.js', 'test', '--config', 'tests/e2e/playwright.config.mjs',
    'tests/e2e/auth-rbac.spec.mjs'], 180000);
  authProc.kill('SIGTERM');
  const authShutdown = await Promise.race([
    authProc.finished,
    sleep(15000, undefined, { ref: false }).then(() => { throw new Error('Authenticated server did not shut down gracefully within 15 seconds'); }),
  ]);
  if (authShutdown.code !== 0 || authShutdown.signal) throw new Error(`Ungraceful auth server shutdown: ${JSON.stringify(authShutdown)}`);
  console.log('Real integration (media + authenticated setup/invite/RBAC) passed. Screenshots remain in test-results/.');
} catch (error) {
  console.error(error.message);
  if (serverLog) console.error(`Integration server log:\n${serverLog}`);
  process.exitCode = 1;
} finally {
  await releasePorts();
  await Promise.all([...children].map(stop));
  await rm(work, { recursive: true, force: true });
  process.removeListener('SIGINT', interrupt);
  process.removeListener('SIGTERM', interrupt);
}
