import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { episodeLabel, filterReleases, groupSeasons, releaseBadges, seasonLabel, seasonTitleStatus, validTitleStatus } from '../../web/src/movies.tsx';
import { forgetRemovedSources, sourceTransferHashes } from '../../web/src/search.tsx';

const now = Date.parse('2026-09-24T12:00:00Z');
const defaults = { query: '', genre: '', source: '', period: '', runtime: '', sort: 'newest' };
const movies = [
  { id: 'a', kind: 'movie', name: 'Alpha', rating: 0, genres: ['Drama'], sources: ['YTS', 'Knaben'], director: ['Director One'], stars: ['Actor One'], runtime: 85, published: '2026-09-23', released: '2026-01-01' },
  { id: 'b', kind: 'movie', name: 'Beta', rating: 2, genres: ['Comedy'], sources: ['Knaben'], runtime: 150, published: '2026-09-01', released: '2026-08-01' },
  { id: 'c', kind: 'movie', name: 'Charlie', rating: 9, genres: ['Drama'], sources: ['YTS'], runtime: 151, published: '2026-05-01', released: '2026-02-01' },
  { id: 'd', kind: 'movie', name: 'Delta', genres: [], sources: [], published: '2026-03-01' },
];
const filter = patch => filterReleases(movies, { ...defaults, ...patch }, now).map(movie => movie.id);

test('title availability requires exact catalog identity and a safe navigation destination', () => {
  const status = { catalogId: 'tt1:1:2', kind: 'series', state: 'downloading', infoHash: 'a'.repeat(40) };
  assert.equal(validTitleStatus(status), true);
  assert.equal(validTitleStatus({ ...status, infoHash: 'b'.repeat(64) }), true);
  assert.equal(validTitleStatus({ ...status, infoHash: `ed2k-${'c'.repeat(32)}` }), true);
  assert.equal(validTitleStatus({ ...status, infoHash: `http-${'d'.repeat(40)}` }), true);
  assert.equal(validTitleStatus({ catalogId: 'tt1', kind: 'movie', state: 'library', itemId: 'item' }), true);
  assert.equal(validTitleStatus({ catalogId: 'tt1', kind: 'movie', state: 'deleting' }), true);
  assert.equal(validTitleStatus({ catalogId: 'tt1', kind: 'movie', state: 'other-directory' }), true);
  for (const value of [null, [], {}, { ...status, catalogId: '' }, { ...status, kind: 'season' },
    { ...status, state: 'ready' }, { ...status, infoHash: undefined }, { ...status, infoHash: 'magnet:?private' },
    { ...status, state: 'library' }, { ...status, state: 'library', itemId: '' }]) {
    assert.equal(validTitleStatus(value), false, JSON.stringify(value));
  }
});

test('sourceTransferHashes tracks BitTorrent, eD2K, and direct HTTP transfers across removals', () => {
  const httpHash = '1'.repeat(40);
  const ed2kHash = '2'.repeat(40);
  const otherHash = '3'.repeat(40);
  const torrents = {
    [httpHash]: { InfoHash: httpHash, Protocol: 'http', Name: 'Film.2026.1080p.mp4', Size: 1048576 },
    [ed2kHash]: { InfoHash: ed2kHash, Protocol: 'ed2k', Name: 'Classic.1999.mkv', Size: 2097152 },
    [otherHash]: { InfoHash: otherHash, Protocol: 'bittorrent', Name: 'Other.Torrent' },
  };
  const httpURL = 'https://cdn.example.org/releases/Film.2026.1080p.mp4?token=abc';
  const ed2kURI = 'ed2k://|file|folder%2FClassic.1999.mkv|2097152|0123456789abcdef0123456789abcdef|/';
  assert.deepEqual(sourceTransferHashes(httpURL, torrents), [httpHash]);
  assert.deepEqual(sourceTransferHashes(ed2kURI, torrents), [ed2kHash]);
  assert.deepEqual(sourceTransferHashes('https://cdn.example.org/download?id=99', torrents, [httpHash]), [httpHash]);

  // Canonical SHA-1 matching resolves eD2K and HTTP transfers even when display Name differs from URL filename
  const canonicalEd2kURI = 'ed2k://|file|Original.File.mkv|4096|fedcba9876543210fedcba9876543210|/';
  const canonicalEd2kHash = createHash('sha1').update('ed2k-file\x00fedcba9876543210fedcba9876543210\x004096').digest('hex');
  const canonicalHttpURL = 'https://cdn.example.org/dl/98765#frag';
  const canonicalHttpHash = createHash('sha1').update('http-file\x00https://cdn.example.org/dl/98765').digest('hex');
  const renamedTorrents = {
    [canonicalEd2kHash]: { InfoHash: canonicalEd2kHash, Protocol: 'ed2k', Name: 'Renamed Catalog Title', Size: 4096 },
    [canonicalHttpHash]: { InfoHash: canonicalHttpHash, Protocol: 'http', Name: 'Server-Disposition-Name.mkv', Size: 0 },
  };
  assert.deepEqual(sourceTransferHashes(canonicalEd2kURI, renamedTorrents), [canonicalEd2kHash]);
  assert.deepEqual(sourceTransferHashes(canonicalHttpURL, renamedTorrents), [canonicalHttpHash]);

  const added = new Map([[httpURL, sourceTransferHashes(httpURL, torrents)]]);
  // Removing an unrelated transfer must not prematurely unlock an active HTTP download.
  const afterOtherRemoved = { [httpHash]: torrents[httpHash], [ed2kHash]: torrents[ed2kHash] };
  assert.deepEqual(forgetRemovedSources(added, torrents, afterOtherRemoved), []);
  assert.equal(added.has(httpURL), true);
  // Once the HTTP transfer itself finishes/disappears, unlock it.
  assert.deepEqual(forgetRemovedSources(added, afterOtherRemoved, { [ed2kHash]: torrents[ed2kHash] }), [httpURL]);
  assert.equal(added.has(httpURL), false);
});

test('TV seasons group by series identity and season with ordered, unique episodes', () => {
  const episode = (id, season, number, published = '2026-09-01') => ({
    id: `${id}:${season}:${number}`, kind: 'series', name: 'Same title', season, episode: number, published,
  });
  const episodes = [episode('tt1', 1, 10), episode('tt1', 1, 2, '2026-09-20'),
    episode('tt1', 2, 1), episode('tt2', 1, 1), episode('tt1', 0, 1)];
  const seasons = groupSeasons([...episodes, episodes[0]]);
  assert.equal(seasons.length, 4);
  assert.deepEqual(seasons[0].episodes.map(item => item.episode), [2, 10]);
  assert.equal(seasons[0].published, '2026-09-20');
  assert.equal(seasons[0].episodes[0], episodes[1]);
  assert.deepEqual(episodes.map(item => item.episode), [10, 2, 1, 1, 1]);
});

test('catalog filters include unrated and low-rated films and combine metadata dimensions', () => {
  assert.deepEqual(filter({}), ['a', 'b', 'c', 'd']);
  assert.deepEqual(filter({ genre: 'Drama', source: 'Knaben', runtime: 'short', period: '7' }), ['a']);
  assert.deepEqual(filter({ query: ' DIRECTOR ONE ' }), ['a']);
  assert.deepEqual(filter({ query: 'Actor One' }), ['a']);
  assert.deepEqual(filter({ genre: 'Comedy', source: 'YTS' }), []);
  assert.deepEqual(filter({ period: '30' }), ['a', 'b']);
});

test('runtime filters have inclusive boundaries and exclude unknown durations', () => {
  assert.deepEqual(filter({ runtime: 'short' }), ['a']);
  assert.deepEqual(filter({ runtime: 'standard' }), ['b']);
  assert.deepEqual(filter({ runtime: 'long' }), ['c']);
  assert.deepEqual(filterReleases([{ ...movies[0], runtime: 90 }], { ...defaults, runtime: 'standard' }, now).map(movie => movie.id), ['a']);
});

test('sorting uses full catalog without mutating provider ordering', () => {
  assert.deepEqual(filter({ sort: 'released' }), ['b', 'c', 'a', 'd']);
  assert.deepEqual(filter({ sort: 'title' }), ['a', 'b', 'c', 'd']);
  assert.deepEqual(movies.map(movie => movie.id), ['a', 'b', 'c', 'd']);
});

test('unnumbered TV specials format cleanly without undefined labels and align season covers with latest episode', () => {
  const unnumbered = { id: 'tt0057765:0:0', kind: 'series', name: 'Match of the Day', published: '2026-09-20',
    poster: '/api/movies/poster?id=tt0057765%3A0%3A0&kind=series' };
  const numbered = [
    { id: 'tt1:1:1', kind: 'series', name: 'Show', season: 1, episode: 1, published: '2026-09-01', poster: '/api/movies/poster?id=tt1%3A1%3A1&kind=series' },
    { id: 'tt1:1:3', kind: 'series', name: 'Show', season: 1, episode: 3, published: '2026-09-10', poster: '/api/movies/poster?id=tt1%3A1%3A3&kind=series' },
  ];
  assert.equal(seasonLabel(unnumbered), 'Specials');
  assert.equal(episodeLabel(unnumbered), 'Special');
  assert.equal(episodeLabel({ ...unnumbered, episode: 2 }), 'S00E02');
  const seasons = groupSeasons([unnumbered, ...numbered]);
  assert.equal(seasons[0].id, 'tt0057765:0');
  assert.equal(seasonLabel(seasons[0]), 'Specials');
  assert.equal(seasons[1].poster, '/api/movies/poster?id=tt1%3A1%3A3&kind=series');
});

test('region filters separate Chinese, Korean, Japanese, and Western titles with fallback inference', () => {
  const regional = [
    { id: 'db1', kind: 'movie', name: '寒战1994', originalName: 'Cold War 1994', region: 'zh', published: '2026-09-23' },
    { id: 'db2', kind: 'movie', name: '帕凡舞曲', originalName: 'Pavana', region: 'kr', published: '2026-09-22' },
    { id: 'db3', kind: 'movie', name: '秒速5厘米', region: 'jp', published: '2026-09-21' },
    { id: 'tt1', kind: 'movie', name: 'Alpha', published: '2026-09-20' },
    { id: 'db4', kind: 'movie', name: '欢迎来龙餐馆', published: '2026-09-19' },
  ];
  assert.deepEqual(filterReleases(regional, { ...defaults, region: '' }, now).map(m => m.id), ['db1', 'db2', 'db3', 'tt1', 'db4']);
  assert.deepEqual(filterReleases(regional, { ...defaults, region: 'zh' }, now).map(m => m.id), ['db1', 'db4']);
  assert.deepEqual(filterReleases(regional, { ...defaults, region: 'kr' }, now).map(m => m.id), ['db2']);
  assert.deepEqual(filterReleases(regional, { ...defaults, region: 'jp' }, now).map(m => m.id), ['db3']);
  assert.deepEqual(filterReleases(regional, { ...defaults, region: 'west' }, now).map(m => m.id), ['tt1']);
});

test('release quality badges highlight CAM warnings, Chinese subtitles, HDR, and audio formats', () => {
  assert.deepEqual(releaseBadges({
    name: 'Dune.Part.Two.2024.2160p.UHD.BluRay.REMUX.DV.HDR.TrueHD.7.1.Atmos.HEVC.简繁中字',
    type: 'REMUX', codec: 'HEVC', hdr: 'DV · HDR', audio: 'TrueHD Atmos', subtitles: '简繁中字',
  }), [
    { label: '简繁中字', tone: 'sub' },
    { label: 'DV · HDR', tone: 'hdr' },
    { label: 'REMUX', tone: 'hdr' },
    { label: 'HEVC', tone: 'tech' },
    { label: 'TrueHD Atmos', tone: 'tech' },
  ]);
  assert.deepEqual(releaseBadges({ name: 'Movie.2026.HDCAM', type: 'CAM', cam: true }), [
    { label: 'CAM / Telesync', tone: 'cam' },
  ]);
});

test('seasonTitleStatus aggregates episode library and downloading statuses for TV season cards', () => {
  const season = {
    episodes: [
      { id: 'tt1:1:1', kind: 'series' },
      { id: 'tt1:1:2', kind: 'series' },
    ],
  };
  assert.equal(seasonTitleStatus(season, new Map()), undefined);

  const partial = new Map([
    ['series:tt1:1:1', { catalogId: 'tt1:1:1', kind: 'series', state: 'library', itemId: 'ep1' }],
  ]);
  const partialResult = seasonTitleStatus(season, partial);
  assert.equal(partialResult?.status.state, 'library');
  assert.equal(partialResult?.label, 'In library 1/2');

  const full = new Map([
    ['series:tt1:1:1', { catalogId: 'tt1:1:1', kind: 'series', state: 'library', itemId: 'ep1' }],
    ['series:tt1:1:2', { catalogId: 'tt1:1:2', kind: 'series', state: 'library', itemId: 'ep2' }],
  ]);
  assert.equal(seasonTitleStatus(season, full)?.label, 'In library');

  const mixed = new Map([
    ['series:tt1:1:1', { catalogId: 'tt1:1:1', kind: 'series', state: 'downloading', infoHash: 'a'.repeat(40) }],
    ['series:tt1:1:2', { catalogId: 'tt1:1:2', kind: 'series', state: 'library', itemId: 'ep2' }],
  ]);
  assert.equal(seasonTitleStatus(season, mixed)?.status.state, 'library');
  assert.equal(seasonTitleStatus(season, mixed)?.label, 'In library 1/2');
});

