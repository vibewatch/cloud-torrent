import test from 'node:test';
import assert from 'node:assert/strict';
import {
  isRecentFilmRelease,
  isTorrentActive,
  isTorrentPaused,
  isTorrentQueued,
  parseVerifiedReleaseDate,
  torrentAttentionReason,
} from '../../web/src/utils.ts';
import { mediaPosterStatus } from '../../web/src/media-library.tsx';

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
