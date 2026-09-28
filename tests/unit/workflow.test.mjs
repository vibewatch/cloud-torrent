import { test } from 'node:test';
import assert from 'node:assert/strict';
import { awaitingArchive, downloadFinished, torrentStatus, torrentStatusCode } from '../../web/src/utils.ts';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Transfers } from '../../web/src/Transfers.tsx';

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

test('verified videos stay in Downloads until durable library import completes', () => {
  for (const ArchiveState of ['pending', 'error']) for (const Started of [true, false]) {
    const torrent = { InfoHash: 'video', Loaded: true, Ready: false, SelectedReady: true, Status: 'selected-complete', Started, ArchiveState };
    assert.equal(downloadFinished(torrent), false);
    assert.equal(awaitingArchive(torrent), true);
    assert.equal(torrentStatusCode(torrent), ArchiveState === 'error' ? 'archive-error' : 'archive-pending');
    assert.equal(torrentStatus(torrent), ArchiveState === 'error' ? 'Library import failed' : 'Waiting for library');
    delete torrent.ArchiveState;
    assert.equal(downloadFinished(torrent), true);
    assert.equal(awaitingArchive(torrent), false);
  }
});

test('archive-only rows have no torrent or file start/stop actions and expose import errors safely', () => {
  for (const ArchiveState of ['pending', 'error']) {
    const torrent = { InfoHash: 'video', Loaded: true, Ready: true, Status: 'seeding', Started: true, ArchiveState, ArchiveError: ArchiveState === 'error' ? 'Disk full <img>' : undefined };
    const html = renderToStaticMarkup(createElement(Transfers, {
      torrents: [['video', torrent]], config: {}, expanded: new Set(['video']), selections: new Map(),
      files: () => [{ Path: 'video.mp4', Size: 100, Percent: 100, Ready: true, Started: true }],
      fileStates: new Map(), busy: () => false, onSelection: () => {},
    }));
    assert.doesNotMatch(html, /data-action="(?:torrent-toggle|file-toggle|review-confirm)"/);
    assert.match(html, /data-action="torrent-delete"/);
    assert.match(html, /data-action="play"/);
    assert.match(html, ArchiveState === 'error' ? /Library import failed/ : /Waiting for library/);
    if (ArchiveState === 'error') assert.match(html, /role="alert"[^>]*>Disk full &lt;img&gt;/);
  }
});
