import { test } from 'node:test';
import assert from 'node:assert/strict';
import { MediaLibraryView, mediaDisplayTitle, mediaGroups, validItem } from '../../web/src/media-library.tsx';
import { validNaming, validPlan } from '../../web/src/MediaImportEditor.tsx';
import { validMetadataCandidate, validMetadataSearchResponse } from '../../web/src/MediaMetadataMatcher.tsx';

test('gallery categories separate movies, TV and music without changing records', () => {
  const items = [
    { id: 'movie', fileName: 'Film.mp4', libraryCategory: 'movie' },
    { id: 'series', fileName: 'Show.S01E01.mkv', libraryCategory: 'series' },
    { id: 'music', fileName: 'Song.flac', mediaType: 'audio', libraryCategory: 'music' },
  ];
  for (const category of ['movie', 'series', 'music']) {
    const visible = MediaLibraryView.prototype.visibleItems.call({ items, filter: category, locationFilter: '', query: '' });
    assert.equal(visible.length, 1);
    assert.equal(visible[0].libraryCategory, category);
  }
  assert.equal(MediaLibraryView.prototype.visibleItems.call({ items, filter: 'all', locationFilter: '', query: '' }), items);
});

test('file inspection stays within the selected file ownership group', () => {
  const items = [
    { id: 'one', groupId: 'folder', fileName: 'one.mp4' },
    { id: 'two', groupId: 'folder', fileName: 'two.flac' },
    { id: 'other', groupId: 'other', fileName: 'other.mp4' },
  ];
  assert.deepEqual(MediaLibraryView.prototype.visibleItems.call({
    items, inspection: true, inspectionId: 'one',
  }), items.slice(0, 2));
});

test('gallery rejects staged rows even when a response includes them', () => {
  const items = [
    { id: 'staged', fileName: 'Download.mp4', storageState: 'staged' },
    { id: 'importing', fileName: 'Pending.mp4', storageState: 'importing', locationId: 'downloads' },
    { id: 'stored', fileName: 'Film.Name.mp4', libraryTitle: 'Film Name', storageState: 'stored' },
  ];
  assert.deepEqual(MediaLibraryView.prototype.visibleItems.call({ items, filter: 'all', locationFilter: '', query: '' }), [items[2]]);
  assert.deepEqual(MediaLibraryView.prototype.visibleItems.call({ items, filter: 'all', locationFilter: '', query: 'film name' }), [items[2]]);
});

test('organization metadata rejects malformed category and numeric fields', () => {
  assert.equal(validNaming({ category: 'movie', title: 'Film', year: 2026, codec: 'x264' }), true);
  for (const naming of [
    { category: 'invalid', title: 'Film' }, { category: 'movie', title: 5 },
    { category: 'series', title: 'Show', season: '1' },
    { category: 'music', title: 'Song', track: 1.5 },
  ]) assert.equal(validNaming(naming), false);
  const item = { id: 'one', fileName: 'Film.mp4', contentState: 'ready', previewState: 'pending', decision: 'kept', deleteState: 'active' };
  assert.equal(validItem({ ...item, organization: { category: 'movie', title: 'Film', year: '2026' } }), false);
  assert.equal(validItem({ ...item, libraryCategory: ['movie'] }), false);
  assert.equal(validItem({ ...item, organization: { category: ['movie'], title: 'Film' } }), false);
});

test('a movie group opens its main feature ahead of nested extras and orders numbered episodes and tracks', () => {
  const extra = { id: 'extra', groupId: 'movie', groupFolder: true, fileName: 'interview.mp4', groupMemberName: 'extras/interview.mp4' };
  const main = { ...extra, id: 'main', fileName: 'Film.2026.mp4', groupMemberName: 'Film.2026.mp4' };
  assert.deepEqual(mediaGroups([extra, main])[0].members.map(item => item.id), ['main', 'extra']);

  const ep10 = { id: 'ep10', groupId: 'show', groupFolder: true, groupName: 'Show', fileName: 'Show.S01E10.mkv', organization: { category: 'series', title: 'Show', season: 1, episode: 10 } };
  const ep2 = { id: 'ep2', groupId: 'show', groupFolder: true, groupName: 'Show', fileName: 'Show.S01E02.mkv', organization: { category: 'series', title: 'Show', season: 1, episode: 2 } };
  assert.deepEqual(mediaGroups([ep10, ep2])[0].members.map(item => item.id), ['ep2', 'ep10']);

  const trk10 = { id: 't10', groupId: 'album', groupFolder: true, groupName: 'Album', fileName: '10.flac', organization: { category: 'music', title: 'Ten', disc: 1, track: 10 } };
  const trk2 = { id: 't2', groupId: 'album', groupFolder: true, groupName: 'Album', fileName: '02.flac', organization: { category: 'music', title: 'Two', disc: 1, track: 2 } };
  assert.deepEqual(mediaGroups([trk10, trk2])[0].members.map(item => item.id), ['t2', 't10']);
});

test('import preview validates explicit exclusions rather than ignoring malformed reasons', () => {
  const plan = { naming: { category: 'movie', title: 'Film', year: 2026 }, scope: 'folder', destination: '/media',
    files: [{ id: 'film', source: 'Film.mp4', target: 'Movies/Film (2026)/Film.2026.mp4', category: 'movie' }],
    token: 'a'.repeat(64) };
  assert.equal(validPlan(plan), true);
  assert.equal(validPlan({ ...plan, skipped: [{ source: 'extras/trailer.mp4', reason: 'Left in downloads' }] }), true);
  for (const skipped of [{}, [null], [{ source: 'clip.mp4' }], [{ source: 'clip.mp4', reason: 42 }]])
    assert.equal(validPlan({ ...plan, skipped }), false);
});

test('media display title shows localized catalog title across punctuation variants while preserving custom titles', () => {
  const previousLang = globalThis.document?.documentElement?.lang;
  assert.equal(mediaDisplayTitle({
    id: 'custom',
    fileName: 'Show.S01E01.mkv',
    libraryTitle: 'Edited show',
    catalog: { id: 'tt1', kind: 'series', name: 'Original show', localizedName: '原版剧名', metadataLanguage: 'zh-CN' },
  }), 'Edited show');
  const localizedItem = {
    id: 'punct',
    fileName: 'Fall.2.Deadpoint.2026.mkv',
    libraryTitle: 'Fall 2- Deadpoint',
    catalog: { id: 'tt29567915', kind: 'movie', name: 'Fall 2: Deadpoint', localizedName: '坠落2：死点', metadataLanguage: 'zh-CN' },
  };
  const titleText = mediaDisplayTitle(localizedItem);
  assert.ok(titleText === 'Fall 2: Deadpoint' || titleText === '坠落2：死点');
  if (previousLang !== undefined && globalThis.document?.documentElement) {
    globalThis.document.documentElement.lang = previousLang;
  }
});

test('metadata matcher validates search candidates and rejects malformed fields', () => {
  const valid = {
    id: 'tt29567915',
    name: 'Fall 2: Deadpoint',
    year: 2026,
    kind: 'movie',
    summary: 'Two climbers face a deadly ridge.',
    genres: ['Thriller'],
    director: ['Michael Spierig'],
    stars: ['Harriet Slater'],
    rating: 6.8,
    runtime: 104,
    poster: '/api/movies/poster?id=tt29567915&kind=movie',
    source: 'Cinemeta',
  };
  assert.equal(validMetadataCandidate(valid), true);
  assert.equal(validMetadataSearchResponse({ candidates: [valid] }), true);
  for (const invalid of [
    null,
    { ...valid, id: '' },
    { ...valid, kind: 'music' },
    { ...valid, year: '2026' },
    { ...valid, stars: [42] },
  ]) {
    assert.equal(validMetadataCandidate(invalid), false);
    assert.equal(validMetadataSearchResponse({ candidates: [invalid] }), false);
  }
});

