import test from 'node:test';
import assert from 'node:assert/strict';
import {
  buildSparklinePaths,
  computeQueueSummary,
  diskSortFor,
  isRecentFilmRelease,
  isTorrentActive,
  isTorrentPaused,
  isTorrentQueued,
  parseVerifiedReleaseDate,
  sortTransferItems,
  torrentAttentionReason,
} from '../../web/src/utils.ts';
import { mediaPosterStatus } from '../../web/src/media-library.tsx';
import {
  clearSearchHistory,
  filterSearchHistory,
  loadSearchHistory,
  recordSearchHistory,
  removeSearchHistoryItem,
} from '../../web/src/search-history.tsx';
import {
  normalizeTelemetryRoute,
  sanitizeClientMessage,
} from '../../web/src/telemetry.ts';

test('parseVerifiedReleaseDate and isRecentFilmRelease reject partial, missing, and future dates (#39)', () => {
  const now = Date.parse('2026-12-15T00:00:00Z');
  assert.equal(parseVerifiedReleaseDate('', now).verified, false);
  assert.equal(parseVerifiedReleaseDate('2026', now).verified, false);
  assert.equal(parseVerifiedReleaseDate('2027-06-01', now).future, true);
  assert.equal(isRecentFilmRelease('2027-06-01', 90, now), false);
  assert.equal(isRecentFilmRelease('2026-11-01', 90, now), true);
  assert.equal(isRecentFilmRelease('2020-05-01', 90, now), false);
});

test('torrent status helpers distinguish active, queued, manual pause, disk pause and chronic stalls (#42)', () => {
  const manualPaused = { InfoHash: 'a', Started: false, PausedReason: 'manual', Status: 'paused', Percent: 20 };
  const diskPaused = { InfoHash: 'b', Started: false, PausedReason: 'disk', Status: 'paused', Percent: 20 };
  const queued = { InfoHash: 'c', Started: true, Active: false, Status: 'queued', Percent: 0 };
  const singleStall = { InfoHash: 'd', Started: true, Active: true, Status: 'downloading', StallCount: 1, Percent: 10 };
  const chronicStall = { InfoHash: 'e', Started: true, Active: true, Status: 'downloading', StallCount: 3, Percent: 10 };
  const importErr = { InfoHash: 'f', Started: false, SelectedReady: true, Percent: 100, ArchiveState: 'error', ArchiveError: 'Target exists' };

  assert.equal(isTorrentPaused(manualPaused), true);
  assert.equal(torrentAttentionReason(manualPaused), null);
  assert.equal(isTorrentQueued(queued), true);
  assert.equal(isTorrentActive(queued), false);
  assert.equal(torrentAttentionReason(queued), null);
  assert.equal(torrentAttentionReason(singleStall), null);
  assert.equal(torrentAttentionReason(diskPaused)?.code, 'disk-paused');
  assert.equal(torrentAttentionReason(chronicStall)?.code, 'stalled');
  assert.equal(torrentAttentionReason(importErr)?.code, 'import-error');
});

test('mediaPosterStatus prioritizes watch progress and hides default Ready and preview errors on playable items (#40)', () => {
  const playableWithFailedPreview = {
    id: 'm1', fileName: 'Film.2024.mp4', contentState: 'ready', deleteState: 'active',
    storageState: 'stored', previewState: 'error',
  };
  const missingItem = {
    id: 'm2', fileName: 'Gone.2024.mp4', contentState: 'missing', deleteState: 'active',
    storageState: 'stored', previewState: 'ready',
  };
  assert.equal(mediaPosterStatus([playableWithFailedPreview], undefined), null);
  assert.equal(mediaPosterStatus([playableWithFailedPreview], 'watching')?.label, 'In progress');
  assert.equal(mediaPosterStatus([playableWithFailedPreview], 'watched')?.label, 'Watched');
  assert.equal(mediaPosterStatus([missingItem], undefined)?.label, 'Missing');
  // Mixed-availability group must not mark the entire group unavailable when a playable member exists.
  assert.equal(mediaPosterStatus([missingItem, playableWithFailedPreview], 'watching')?.label, 'In progress');
});

test('sortTransferItems sorts by speed, progress, ETA, peers, and queue order with direction support (#48)', () => {
  const items = [
    { key: 'slow', name: 'Slow.mkv', size: 3000, modified: 100, torrent: { InfoHash: '1', Name: 'Slow', Started: true, Active: true, DownloadRate: 500_000, Percent: 80, ETASeconds: 600, ActivePeers: 2, TotalPeers: 5, QueueOrder: 3, Size: 3000, Downloaded: 2400 } },
    { key: 'fast', name: 'Fast.mkv', size: 2000, modified: 200, torrent: { InfoHash: '2', Name: 'Fast', Started: true, Active: true, DownloadRate: 12_000_000, Percent: 25, ETASeconds: 120, ActivePeers: 28, TotalPeers: 40, QueueOrder: 1, Size: 2000, Downloaded: 500 } },
    { key: 'queued', name: 'Queued.mkv', size: 5000, modified: 50, torrent: { InfoHash: '3', Name: 'Queued', Started: true, Active: false, Status: 'queued', DownloadRate: 0, Percent: 0, ETASeconds: 0, ActivePeers: 0, TotalPeers: 10, QueueOrder: 2, Size: 5000, Downloaded: 0 } },
  ];
  assert.deepEqual(sortTransferItems(items, 'speed', 'desc').map(i => i.key), ['fast', 'slow', 'queued']);
  assert.deepEqual(sortTransferItems(items, 'progress', 'desc').map(i => i.key), ['slow', 'fast', 'queued']);
  // Unknown ETA (0) must always stay at the bottom even when sorted asc or desc.
  assert.deepEqual(sortTransferItems(items, 'eta', 'asc').map(i => i.key), ['fast', 'slow', 'queued']);
  assert.deepEqual(sortTransferItems(items, 'eta', 'desc').map(i => i.key), ['slow', 'fast', 'queued']);
  assert.deepEqual(sortTransferItems(items, 'peers', 'desc').map(i => i.key), ['fast', 'slow', 'queued']);
  assert.deepEqual(sortTransferItems(items, 'queue', 'asc').map(i => i.key), ['fast', 'queued', 'slow']);
  assert.equal(diskSortFor('speed'), 'newest');
  assert.equal(diskSortFor('size'), 'size');
});

test('computeQueueSummary and buildSparklinePaths compute aggregate queue ETA and valid SVG paths (#51)', () => {
  const summary = computeQueueSummary([
    { InfoHash: 'a', Started: true, Active: true, Size: 10_000_000, Downloaded: 4_000_000, DownloadRate: 2_000_000 },
    { InfoHash: 'b', Started: true, Active: false, Size: 6_000_000, Downloaded: 0, DownloadRate: 0 },
    { InfoHash: 'c', Started: false, Ready: true, SelectedReady: true, Percent: 100, Size: 5_000_000, Downloaded: 5_000_000, DownloadRate: 0 },
  ]);
  assert.equal(summary.unfinishedCount, 2);
  assert.equal(summary.remainingBytes, 12_000_000);
  assert.equal(summary.totalDownloadRate, 2_000_000);
  assert.equal(summary.etaSeconds, 6);

  const spark = buildSparklinePaths([0, 1_000_000, 4_000_000, 2_000_000], 64, 20);
  assert.equal(spark.peak, 4_000_000);
  assert.ok(spark.linePath.startsWith('M0,'));
  assert.ok(spark.areaPath.endsWith('Z'));
});

test('custom search history helpers deduplicate, cap, filter with prefix priority, and support remove/clear', () => {
  const store = new Map();
  const storage = {
    getItem: k => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => { store.set(k, v); },
    removeItem: k => { store.delete(k); },
  };
  const key = 'test:search-history';
  assert.deepEqual(loadSearchHistory(key, storage), []);
  // Ignore 1-char noise
  assert.deepEqual(recordSearchHistory(key, 'a', storage), []);
  recordSearchHistory(key, 'Arrival 2160p', storage);
  recordSearchHistory(key, 'Dune Part Two', storage);
  recordSearchHistory(key, 'The Dune Messiah', storage);
  // Case-insensitive dedupe promotes latest casing to top
  const items = recordSearchHistory(key, 'arrival 2160p', storage);
  assert.deepEqual(items, ['arrival 2160p', 'The Dune Messiah', 'Dune Part Two']);
  // Prefix matches rank ahead of substring matches; exact query match is omitted
  assert.deepEqual(filterSearchHistory(items, 'dune'), ['Dune Part Two', 'The Dune Messiah']);
  assert.deepEqual(filterSearchHistory(items, 'Dune Part Two'), []);
  // Remove single entry and clear all
  assert.deepEqual(removeSearchHistoryItem(key, 'The Dune Messiah', storage), ['arrival 2160p', 'Dune Part Two']);
  assert.deepEqual(clearSearchHistory(key, storage), []);
  assert.equal(storage.getItem(key), null);
});

test('frontend telemetry normalizes API routes and strips PII from client error messages', () => {
  assert.equal(normalizeTelemetryRoute('/api/library?path=SecretMovie&sort=name'), '/api/library');
  assert.equal(normalizeTelemetryRoute('/api/torrents/deadbeef1234/prioritize'), '/api/torrents/{resource}');
  assert.equal(normalizeTelemetryRoute('https://host.local/download/Private/Film.mkv?token=abc'), '/download/{resource}');
  const cleaned = sanitizeClientMessage('Failed playing /data/private/Movie.mkv via magnet:?xt=urn:btih:abc123?secret=1');
  assert.equal(cleaned.includes('Movie.mkv'), false);
  assert.equal(cleaned.includes('btih:abc123'), false);
  assert.equal(cleaned.includes('secret=1'), false);
});

