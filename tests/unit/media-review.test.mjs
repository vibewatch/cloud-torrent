import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mediaIsAudio, mediaImportPending, mediaItemStatus, mediaKeepDecision, mediaKeepLabel, mediaStorageStatus, mediaWatchState, validItem } from '../../web/src/media-library.tsx';
import { downloadFinished } from '../../web/src/utils.ts';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { LibraryTree } from '../../web/src/LibraryTree.tsx';

const item = {
  id: 'staged', fileName: 'Album/disc/track.flac', contentState: 'ready', previewState: 'not-applicable',
  mediaType: 'audio', storageState: 'staged', locationId: 'downloads', location: 'Downloads',
  importGroupCount: 3, decision: 'undecided', deleteState: 'active',
};

test('media review validates optional audio and Keep-import metadata without rejecting legacy items', () => {
  assert.equal(validItem(item), true);
  assert.equal(validItem({ ...item, mediaType: undefined, storageState: undefined, importGroupCount: undefined }), true);
  for (const override of [
    { mediaType: 'image' }, { storageState: 'auto-import' }, { storageState: {} },
    { storageError: 1 }, { importGroupCount: -1 }, { importGroupCount: 1.5 }, { keepImports: 'false' },
  ]) assert.equal(validItem({ ...item, ...override }), false);
});

test('audio detection honors explicit media type and supports legacy filenames and inapplicable previews', () => {
  assert.equal(mediaIsAudio(item), true);
  assert.equal(mediaIsAudio({ ...item, mediaType: 'video' }), false);
  assert.equal(mediaIsAudio({ ...item, mediaType: undefined, previewState: 'pending' }), true);
  assert.equal(mediaIsAudio({ ...item, mediaType: undefined, fileName: 'opaque', previewState: 'not-applicable' }), true);
  assert.equal(mediaIsAudio({ ...item, mediaType: undefined, fileName: 'film.mp4', previewState: 'ready' }), false);
});

test('only requested imports lock Keep; legacy kept decisions alone never imply a queued move', () => {
  assert.equal(mediaImportPending(item), false);
  assert.equal(mediaStorageStatus(item), 'Staged');
  for (const storageState of ['importing', 'error']) {
    assert.equal(mediaImportPending({ ...item, decision: 'kept', storageState }), true);
  }
  assert.equal(mediaImportPending({ ...item, storageState: 'importing' }), true);
  assert.equal(mediaImportPending({ ...item, storageState: 'error' }), false);
  assert.equal(mediaImportPending({ ...item, decision: 'kept', storageState: 'stored' }), false);
  assert.equal(mediaStorageStatus({ ...item, storageState: 'stored' }), 'Stored');
  assert.equal(mediaStorageStatus({ ...item, storageState: 'error' }), 'Import failed');
  assert.equal(mediaStorageStatus({ ...item, storageState: 'importing' }), 'Importing');
  assert.equal(mediaImportPending({ ...item, decision: 'kept' }), false);
  assert.equal(mediaStorageStatus({ ...item, decision: 'kept' }), 'Staged');
});

test('media library status badges use concise labels and semantic color tones', () => {
  const storedVideo = { ...item, id: 'v1', mediaType: 'video', storageState: 'stored', previewState: 'ready' };
  assert.deepEqual(mediaItemStatus(storedVideo), { label: 'Ready', tone: 'ready' });
  assert.deepEqual(mediaItemStatus(storedVideo, 'watching'), { label: 'In progress', tone: 'active' });
  assert.deepEqual(mediaItemStatus(storedVideo, 'watched'), { label: 'Watched', tone: 'watched' });
  assert.deepEqual(mediaItemStatus({ ...storedVideo, previewState: 'pending' }), { label: 'Queued', tone: 'warning' });
  assert.deepEqual(mediaItemStatus({ ...storedVideo, previewState: 'running' }), { label: 'Generating', tone: 'active' });
  assert.deepEqual(mediaItemStatus({ ...storedVideo, previewState: 'error' }), { label: 'No preview', tone: 'danger' });
  assert.deepEqual(mediaItemStatus({ ...storedVideo, contentState: 'checking' }), { label: 'Checking', tone: 'warning' });
  assert.deepEqual(mediaItemStatus({ ...storedVideo, contentState: 'downloading' }), { label: 'Downloading', tone: 'active' });
  assert.deepEqual(mediaItemStatus({ ...storedVideo, contentState: 'missing' }), { label: 'Missing', tone: 'danger' });

  const ep1 = { ...storedVideo, id: 'ep1' };
  const ep2 = { ...storedVideo, id: 'ep2' };
  assert.equal(mediaWatchState([ep1, ep2], []), undefined);
  assert.equal(mediaWatchState([ep1, ep2], [{ key: 'k1', itemId: 'ep1', title: 'Ep 1', position: 60, completed: false, updatedAt: 1 }]), 'watching');
  assert.equal(mediaWatchState([ep1, ep2], [{ key: 'k1', itemId: 'ep1', title: 'Ep 1', position: 1200, completed: true, updatedAt: 1 }]), 'watching');
  assert.equal(mediaWatchState([ep1, ep2], [
    { key: 'k1', itemId: 'ep1', title: 'Ep 1', position: 1200, completed: true, updatedAt: 1 },
    { key: 'k2', itemId: 'ep2', title: 'Ep 2', position: 1200, completed: true, updatedAt: 2 },
  ]), 'watched');
});

test('awaiting a review decision is not an unfinished download; only an explicit queued import is', () => {
  const transfer = { InfoHash: 'staged', Ready: true, Status: 'complete' };
  assert.equal(downloadFinished(transfer), true);
  assert.equal(downloadFinished({ ...transfer, ArchiveState: 'pending' }), false);
  assert.equal(downloadFinished({ ...transfer, ArchiveState: 'error' }), false);
});

test('Keep action names describe the next operation, not a completed storage state', () => {
  assert.equal(mediaKeepLabel(item), 'Keep & import');
  assert.equal(mediaKeepLabel({ ...item, decision: 'kept' }), 'Keep & import');
  assert.equal(mediaKeepLabel({ ...item, storageState: 'stored' }), 'Mark as kept');
  assert.equal(mediaKeepLabel({ ...item, storageState: undefined }), 'Mark as kept');
  assert.equal(mediaKeepLabel({ ...item, decision: 'kept', storageState: 'stored' }), 'Review again');
  assert.equal(mediaKeepLabel({ ...item, decision: 'kept', storageState: undefined }), 'Review again');
  assert.equal(mediaKeepLabel({ ...item, decision: 'kept', storageState: 'importing' }), 'Importing…');
  assert.equal(mediaKeepLabel({ ...item, decision: 'kept', storageState: 'error' }), 'Waiting to retry');
  const legacy = { ...item, keepImports: false };
  assert.equal(validItem(legacy), true);
  assert.equal(mediaKeepLabel(legacy), 'Mark as kept');
  assert.equal(mediaKeepDecision(legacy), 'kept');
  assert.equal(mediaKeepLabel({ ...legacy, decision: 'kept' }), 'Review again');
  assert.equal(mediaKeepDecision({ ...legacy, decision: 'kept' }), 'undecided');
  assert.equal(mediaKeepDecision({ ...item, decision: 'kept' }), 'kept');
});

test('file-manager audio labels do not promise video previews or another torrent download', () => {
  const render = ready => renderToStaticMarkup(createElement(LibraryTree, {
    path: '', query: '', paginated: false, selecting: false, selected: new Set(),
    library: { page: () => ({}), expanded: new Set() },
    items: () => [{ Name: 'track.flac', Path: 'track.flac', Ready: ready,
      Review: { ID: 'audio', State: 'preparing', Decision: 'undecided' } }],
    ready: (_path, fallback) => fallback, busy: () => false,
  }));
  assert.match(render(true), /Inspect media/);
  assert.match(render(true), /Save to device/);
  assert.doesNotMatch(render(true), /Previews|Downloading or verifying/);
  assert.match(render(false), /Downloading or verifying/);
  assert.doesNotMatch(render(false), /Audio ready|Save to device/);
});
