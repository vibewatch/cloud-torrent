import { test } from 'node:test';
import assert from 'node:assert/strict';
import { MediaLibraryView, validMediaLocations, mediaGroups } from '../../web/src/media-library.tsx';

test('media locations require unique opaque IDs and named options', () => {
  assert.equal(validMediaLocations([]), true);
  assert.equal(validMediaLocations([{ id: 'opaque:a', name: 'Movies' }, { id: 'opaque:b', name: 'Series' }]), true);
  for (const value of [null, {}, [{ id: '', name: 'Movies' }], [{ id: 'a', name: ' ' }],
    [{ id: 'a', name: 'Movies' }, { id: 'a', name: 'Series' }], [{ id: 2, name: 'Movies' }]]) {
    assert.equal(validMediaLocations(value), false);
  }
});

test('local media filtering uses IDs, preserves item identity, and includes legacy items in all locations', () => {
  const items = [{ id: 'one', locationId: 'opaque:a', location: 'Same name' },
    { id: 'two', locationId: 'opaque:b', location: 'Same name' }, { id: 'legacy' }];
  const visible = locationFilter => MediaLibraryView.prototype.visibleItems.call({ items, locationFilter });
  assert.equal(visible(''), items);
  assert.deepEqual(visible('opaque:a'), [items[0]]);
  assert.equal(visible('opaque:b')[0], items[1]);
  assert.deepEqual(visible('removed'), []);
  assert.equal(items.length, 3);
});

test('media name search matches titles and filenames within the selected location', () => {
  const items = [
    { id: 'movie', fileName: 'original.mp4', catalog: { name: 'The Quiet Sea' }, locationId: 'download' },
    { id: 'audio', fileName: 'Concert.FLAC', locationId: 'stored' },
    { id: 'chinese', fileName: 'video.mkv', catalog: { name: '海边的故事' }, locationId: 'stored' },
  ];
  const visible = (query, locationFilter = '') => MediaLibraryView.prototype.visibleItems.call({ items, query, locationFilter });
  assert.equal(visible('')[0], items[0]);
  assert.deepEqual(visible('quiet'), [items[0]]);
  assert.deepEqual(visible('original'), [items[0]]);
  assert.deepEqual(visible('concert'), [items[1]]);
  assert.deepEqual(visible('海边'), [items[2]]);
  assert.deepEqual(visible('quiet', 'stored'), []);
  assert.deepEqual(visible('missing'), []);
});

test('media groups retain all members when a folder or member matches local search', () => {
  const items = [
    { id: 'one', fileName: 'one.mp4', groupId: 'folder', groupName: 'Bundle', groupFolder: true },
    { id: 'two', fileName: 'two.flac', groupId: 'folder', groupName: 'Bundle', groupFolder: true },
    { id: 'single', fileName: 'single.mp4', groupId: 'standalone', groupName: 'single.mp4' },
  ];
  const groups = mediaGroups(items);
  assert.equal(groups.length, 2);
  assert.equal(groups[0].name, 'Bundle');
  assert.equal(groups[0].folder, true);
  assert.deepEqual(groups[0].members, items.slice(0, 2));
  assert.equal(groups[1].folder, false);
  for (const query of ['bundle', 'two']) {
    assert.deepEqual(MediaLibraryView.prototype.visibleItems.call({ items, query, locationFilter: '' }), items.slice(0, 2));
  }
});
