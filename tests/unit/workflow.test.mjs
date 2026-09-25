import { test } from 'node:test';
import assert from 'node:assert/strict';
import { downloadFinished } from '../../web/assets/js/utils.js';

test('only verified completed downloads leave the activity list', () => {
  for (const torrent of [
    { Ready: true, Status: 'seeding' },
    { SelectedReady: true, Ready: false, Status: 'selected-complete' },
    { Ready: true, Status: 'paused' },
    { Status: 'complete' },
  ]) assert.equal(downloadFinished(torrent), true);
  for (const torrent of [
    { Percent: 100, Downloaded: 100, Size: 100 },
    { Ready: false, SelectedReady: false, Status: 'complete' },
    { Ready: true, Review: true },
    { Ready: true, Error: 'Disk unavailable' },
    { Ready: true, Status: 'checking' },
    { Status: 'queued' },
  ]) assert.equal(downloadFinished(torrent), false);
});
