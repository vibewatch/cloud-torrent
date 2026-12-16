import { test } from 'node:test';
import assert from 'node:assert/strict';
import { awaitingArchive, downloadFinished, torrentStatus, torrentStatusCode } from '../../web/src/utils.ts';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Transfers } from '../../web/src/Transfers.tsx';
import { LibraryTree } from '../../web/src/LibraryTree.tsx';
import { LibraryStore } from '../../web/src/library-store.ts';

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

test('unified LibraryTree renders virtual transfers, fused downloading folders, and incomplete leftovers', () => {
  const store = new LibraryStore(() => {}, async () => ({ items: [] }));
  store.expanded.add('Show.S01');
  const activeTorrent = {
    InfoHash: 'active1',
    Name: 'Show.S01',
    RootPath: 'Show.S01',
    Loaded: true,
    Started: true,
    Percent: 45,
    Downloaded: 450,
    Size: 1000,
    DownloadRate: 512,
    Status: 'downloading',
    Files: [
      { Path: 'Show.S01/ep1.mkv', Size: 500, Percent: 90, Ready: false, Started: true },
      { Path: 'Show.S01/ep2.mkv', Size: 500, Percent: 0, Ready: false, Started: true },
    ],
  };
  const reviewTorrent = {
    InfoHash: 'review1',
    Name: 'Pack.2026',
    Loaded: true,
    Review: true,
    Status: 'review',
    FileCount: 1,
    Files: [{ Path: 'Pack.2026/film.mkv', Size: 2000, Percent: 0, Ready: false, Started: false }],
  };
  const folderItem = { Name: 'Show.S01', Path: 'Show.S01', Directory: true, Size: 450, Ready: false };
  const childItem = { Name: 'ep1.mkv', Path: 'Show.S01/ep1.mkv', Directory: false, Size: 450, Ready: false };
  const incompleteItem = {
    Name: 'Cancelled.Movie', Path: 'Cancelled.Movie', Directory: true, Size: 120, Ready: true, Incomplete: true,
    Review: { ID: 'ignored-id', Decision: 'pending', State: 'ready' },
  };

  const html = renderToStaticMarkup(createElement(LibraryTree, {
    path: '',
    query: '',
    paginated: false,
    library: store,
    rootEntries: [
      { key: 'transfer:review1', hash: 'review1', torrent: reviewTorrent },
      { key: 'Show.S01', file: folderItem, hash: 'active1', torrent: activeTorrent },
      { key: 'Cancelled.Movie', file: incompleteItem },
    ],
    items: path => path === 'Show.S01' ? [childItem] : [],
    ready: (_path, fallback) => fallback,
    activeFile: path => path === 'Show.S01/ep1.mkv' ? { hash: 'active1', torrent: activeTorrent, file: activeTorrent.Files[0] } : undefined,
    unmatchedTorrentFiles: path => path === 'Show.S01' ? [{ hash: 'active1', torrent: activeTorrent, file: activeTorrent.Files[1] }] : [],
    expandedTransfers: new Set(['review1']),
    selections: new Map([['review1', new Set(['Pack.2026/film.mkv'])]]),
    selecting: false,
    selected: new Set(),
    busy: () => false,
  }));

  // Virtual transfer row has data-hash, review toolbar, and no disk data-file-path
  assert.match(html, /data-key="review1"[^>]*data-hash="review1"/);
  assert.doesNotMatch(html, /data-key="review1"[^>]*data-file-path=/);
  assert.match(html, /data-action="review-confirm"/);

  // Fused active folder has both data-file-path and data-hash, external progressbar, pause toggle, child file-toggle, and pending child
  assert.match(html, /data-key="Show\.S01"[^>]*data-file-path="Show\.S01"[^>]*data-hash="active1"/);
  assert.match(html, /<progress class="library-row-progress library-fused-progress" max="100" value="45"/);
  assert.match(html, /data-action="torrent-toggle"[^>]*data-hash="active1"/);
  assert.match(html, /data-action="file-toggle"[^>]*data-hash="active1"[^>]*data-path="Show\.S01\/ep1\.mkv"/);
  assert.match(html, /library-pending-child[^>]*>[\s\S]*?ep2\.mkv/);

  // Incomplete leftover shows Incomplete status pill and suppresses Organize & import
  assert.match(html, /data-status="incomplete">Incomplete</);
});

test('source replacement controls stay in transfer icon actions and notices stay with progress metadata', () => {
  const store = new LibraryStore(() => {}, async () => ({ items: [] }));
  const stalled = {
    InfoHash: 'stalled1', Name: 'Stalled.Movie', Loaded: true, Started: true, Active: true,
    Percent: 25, Downloaded: 250, Size: 1000, Status: 'downloading', StallCount: 3, Files: [],
  };
  const replaced = {
    InfoHash: 'replaced1', Name: 'Replacement.Backup', Loaded: true, Started: false,
    Percent: 40, Downloaded: 400, Size: 1000, Status: 'paused', PausedReason: 'replaced', Files: [],
  };
  const html = renderToStaticMarkup(createElement(LibraryTree, {
    path: '', query: '', paginated: false, library: store, selecting: false, selected: new Set(),
    rootEntries: [
      { key: 'transfer:stalled1', hash: 'stalled1', torrent: stalled },
      { key: 'transfer:replaced1', hash: 'replaced1', torrent: replaced },
    ],
    items: () => [], ready: (_path, fallback) => fallback, busy: () => false,
  }));

  assert.match(html, /data-action="torrent-replace-source"[^>]*data-hash="stalled1"[\s\S]*?<svg class="action-icon"/);
  assert.match(html, /library-transfer-notice[^>]*>Stalled \(3 zero-speed checks\)</);
  assert.match(html, /data-action="torrent-rollback-source"[^>]*data-hash="replaced1"[\s\S]*?<svg class="action-icon"/);
  assert.match(html, /library-transfer-notice[^>]*>Original task preserved after source swap</);
  assert.doesNotMatch(html, /transfer-attention-bar/);

  stalled.Error = 'Disk remains full';
  const failedHtml = renderToStaticMarkup(createElement(LibraryTree, {
    path: '', query: '', paginated: false, library: store, selecting: false, selected: new Set(),
    rootEntries: [{ key: 'transfer:stalled1', hash: 'stalled1', torrent: stalled }],
    items: () => [], ready: (_path, fallback) => fallback, busy: () => false,
  }));
  assert.match(failedHtml, /role="alert"[^>]*data-key="torrent-error"[^>]*>Disk remains full</);
  assert.doesNotMatch(failedHtml, /library-transfer-notice/);
  assert.doesNotMatch(html, /data-id="ignored-id"/);
});

test('expanded downloading folder strips pending prefix, natural-sorts episodes, and plays finished child episodes directly', () => {
  const store = new LibraryStore();
  store.expanded.add('Landman.S02');
  const activeTorrent = {
    InfoHash: 'landman1',
    Name: 'Landman.S02',
    Loaded: true,
    Started: true,
    Status: 'downloading',
    Percent: 60,
    Size: 10000,
    Downloaded: 6000,
    DownloadRate: 512000,
    Files: [
      { Path: 'Landman.S02/Landman.S02E01.mkv', Size: 1000, Percent: 100, Ready: true, Started: true },
      { Path: 'Landman.S02/Landman.S02E02.mkv', Size: 1000, Percent: 0, Ready: false, Started: true },
      { Path: 'Landman.S02/Landman.S02E10.mkv', Size: 1000, Percent: 100, Ready: true, Started: true },
    ],
  };
  const folderItem = { Name: 'Landman.S02', Path: 'Landman.S02', Directory: true, Size: 2000, Ready: false };
  const ep1 = {
    Name: 'Landman.S02E01.mkv', Path: 'Landman.S02/Landman.S02E01.mkv', Directory: false, Size: 1000, Ready: true,
    Review: { ID: 'ep1-media', Decision: 'pending', State: 'ready' },
  };
  const ep10 = {
    Name: 'Landman.S02E10.mkv', Path: 'Landman.S02/Landman.S02E10.mkv', Directory: false, Size: 1000, Ready: true,
    Review: { ID: 'ep10-media', Decision: 'pending', State: 'ready' },
  };

  const html = renderToStaticMarkup(createElement(LibraryTree, {
    path: '',
    query: '',
    sort: 'name',
    paginated: false,
    library: store,
    rootEntries: [{ key: 'Landman.S02', file: folderItem, hash: 'landman1', torrent: activeTorrent }],
    items: path => path === 'Landman.S02' ? [ep10, ep1] : [],
    ready: (_path, fallback) => fallback,
    activeFile: path => {
      const f = activeTorrent.Files.find(entry => entry.Path === path);
      return f ? { hash: 'landman1', torrent: activeTorrent, file: f } : undefined;
    },
    unmatchedTorrentFiles: path => path === 'Landman.S02' ? [{ hash: 'landman1', torrent: activeTorrent, file: activeTorrent.Files[1] }] : [],
    expandedTransfers: new Set(),
    selections: new Map(),
    selecting: false,
    selected: new Set(),
    busy: () => false,
  }));

  const i1 = html.indexOf('>Landman.S02E01.mkv<');
  const i2 = html.indexOf('>Landman.S02E02.mkv<');
  const i10 = html.indexOf('>Landman.S02E10.mkv<');
  assert.ok(i1 > 0 && i2 > i1 && i10 > i2, 'expected S02E01 -> pending S02E02 -> S02E10 natural order');
  assert.doesNotMatch(html, />Landman\.S02\/Landman\.S02E02\.mkv</);
  assert.doesNotMatch(html, /Ready to import/);
  assert.match(html, /data-action="play"[^>]*data-path="Landman\.S02\/Landman\.S02E01\.mkv"/);
});

test('single-file, folder, and queued downloads share one 4-column anatomy with target size, queue rank, and clean queued UI (#61)', () => {
  const store = new LibraryStore();
  const singleFileTorrent = {
    InfoHash: 'single1', Name: 'Solo.2025.mkv', RootPath: 'Solo.2025.mkv',
    Loaded: true, Started: true, Active: true, Status: 'downloading',
    Size: 2_000_000_000, Downloaded: 500_000_000, Percent: 25, DownloadRate: 4_000_000, ETASeconds: 375, FileCount: 1,
  };
  const queuedFresh = {
    InfoHash: 'qfresh', Name: 'Queued.Fresh.2024.mkv', RootPath: 'Queued.Fresh.2024.mkv',
    Loaded: true, Started: true, Active: false, Queued: true, Status: 'queued',
    Size: 1_500_000_000, Downloaded: 0, Percent: 0, DownloadRate: 0, ETASeconds: -1, QueueOrder: 4, FileCount: 1,
  };
  const queuedPartial = {
    InfoHash: 'qpart', Name: 'Queued.Partial.2024', RootPath: 'Queued.Partial.2024',
    Loaded: true, Started: true, Active: false, Queued: true, Status: 'queued',
    Size: 3_000_000_000, Downloaded: 1_200_000_000, Percent: 40, DownloadRate: 0, ETASeconds: -1, QueueOrder: 5, FileCount: 4,
  };
  const singleDisk = { Name: 'Solo.2025.mkv', Path: 'Solo.2025.mkv', Directory: false, Size: 0, Ready: false };

  const html = renderToStaticMarkup(createElement(LibraryTree, {
    path: '',
    query: '',
    paginated: false,
    library: store,
    rootEntries: [
      { key: 'Solo.2025.mkv', file: singleDisk, hash: 'single1', torrent: singleFileTorrent },
      { key: 'qfresh', hash: 'qfresh', torrent: queuedFresh },
      { key: 'qpart', hash: 'qpart', torrent: queuedPartial },
    ],
    items: () => [],
    ready: (_p, fb) => fb,
    selecting: false,
    selected: new Set(),
    busy: () => false,
  }));

  // Single-file fused row shows target total size (~1.9 GB) inline, offers Stream now, and anchors actions flush-right in .library-row-end.
  assert.match(html, /data-file-path="Solo\.2025\.mkv"[\s\S]*?477 MB \/ 1\.9 GB · 25\.0%[\s\S]*?<div class="library-row-end">[\s\S]*?data-action="stream"[^>]*data-path="Solo\.2025\.mkv"/);

  // Unfused queued rows render inferred SVG icons (Video vs Folder) and inline kind + size inside the item.
  assert.match(html, /data-hash="qfresh"[\s\S]*?library-icon-video[\s\S]*?Queue #1[\s\S]*?Video · 1\.4 GB/);
  assert.match(html, /data-hash="qpart"[\s\S]*?library-icon-folder[\s\S]*?Queue #2[\s\S]*?1\.1 GB \/ 2\.8 GB · 40\.0%[\s\S]*?Folder/);

  // Queued rows suppress ETA unknown and make Prioritize primary inside .library-row-end.
  assert.doesNotMatch(html, /ETA unknown/);
  assert.match(html, /class="library-row-end"[\s\S]*?class="row-action-icon primary"[^>]*data-action="torrent-prioritize"[^>]*data-hash="qfresh"/);

  // 0% fresh queued row omits empty progress bar; 40% partial queued row keeps its 4px progress bar.
  const qfreshBlock = html.slice(html.indexOf('data-hash="qfresh"'), html.indexOf('data-hash="qpart"'));
  const qpartBlock = html.slice(html.indexOf('data-hash="qpart"'));
  assert.doesNotMatch(qfreshBlock, /<progress/);
  assert.match(qpartBlock, /<progress class="library-row-progress library-fused-progress" max="100" value="40"/);
});



