import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mediaIsAudio, mediaImportPending, mediaItemStatus, mediaStorageStatus, mediaWatchState, validItem } from '../../web/src/media-library.tsx';
import { downloadFinished } from '../../web/src/utils.ts';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { LibraryTree } from '../../web/src/LibraryTree.tsx';

const item = {
  id: 'staged', fileName: 'Album/disc/track.flac', contentState: 'ready', previewState: 'not-applicable',
  mediaType: 'audio', storageState: 'staged', locationId: 'downloads', location: 'Downloads',
  importGroupCount: 3, deleteState: 'active',
};

test('media review validates optional audio and import metadata', () => {
  assert.equal(validItem(item), true);
  assert.equal(validItem({ ...item, mediaType: undefined, storageState: undefined, importGroupCount: undefined }), true);
  for (const override of [
    { mediaType: 'image' }, { storageState: 'auto-import' }, { storageState: {} },
    { storageError: 1 }, { importGroupCount: -1 }, { importGroupCount: 1.5 },
  ]) assert.equal(validItem({ ...item, ...override }), false);
});

test('audio detection honors explicit media type and falls back to filename or inapplicable previews', () => {
  assert.equal(mediaIsAudio(item), true);
  assert.equal(mediaIsAudio({ ...item, mediaType: 'video' }), false);
  assert.equal(mediaIsAudio({ ...item, mediaType: undefined, previewState: 'pending' }), true);
  assert.equal(mediaIsAudio({ ...item, mediaType: undefined, fileName: 'opaque', previewState: 'not-applicable' }), true);
  assert.equal(mediaIsAudio({ ...item, mediaType: undefined, fileName: 'film.mp4', previewState: 'ready' }), false);
});

test('media import pending tracks importing and failed storage states', () => {
  assert.equal(mediaImportPending(item), false);
  assert.equal(mediaStorageStatus(item), 'Staged');
  assert.equal(mediaImportPending({ ...item, storageState: 'importing' }), true);
  assert.equal(mediaImportPending({ ...item, storageState: 'error' }), true);
  assert.equal(mediaImportPending({ ...item, storageState: 'stored' }), false);
  assert.equal(mediaStorageStatus({ ...item, storageState: 'stored' }), 'Stored');
  assert.equal(mediaStorageStatus({ ...item, storageState: 'error' }), 'Import failed');
  assert.equal(mediaStorageStatus({ ...item, storageState: 'importing' }), 'Importing');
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

test('awaiting an explicit queued import keeps a download active', () => {
  const transfer = { InfoHash: 'staged', Ready: true, Status: 'complete' };
  assert.equal(downloadFinished(transfer), true);
  assert.equal(downloadFinished({ ...transfer, ArchiveState: 'pending' }), false);
  assert.equal(downloadFinished({ ...transfer, ArchiveState: 'error' }), false);
});

test('file-manager audio labels do not promise video previews or another torrent download', () => {
  const render = ready => renderToStaticMarkup(createElement(LibraryTree, {
    path: '', query: '', paginated: false, selecting: false, selected: new Set(),
    library: { page: () => ({}), expanded: new Set() },
    items: () => [{ Name: 'track.flac', Path: 'track.flac', Ready: ready,
      Review: { ID: 'audio', State: 'preparing' } }],
    ready: (_path, fallback) => fallback, busy: () => false,
  }));
  assert.match(render(true), /Inspect media/);
  assert.match(render(true), /Save to device/);
  assert.doesNotMatch(render(true), /Previews|Downloading or verifying/);
  assert.match(render(false), /Downloading or verifying/);
  assert.doesNotMatch(render(false), /Audio ready|Save to device/);
});
