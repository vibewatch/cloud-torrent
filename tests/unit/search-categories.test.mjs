import test from 'node:test';
import assert from 'node:assert/strict';
import { searchCategoryMaps, searchCategoryLabel, searchResultCategoryLabels } from '../../web/src/search-categories.ts';

const options = () => ({
  providers: [
    { id: 'nyaa', name: 'Nyaa', categories: [9000, 100400, 100401, 100402] },
    { id: 'apibay', name: 'APIBay', categories: [2000, 2040, 6000, 200501] },
  ],
  categories: [
    { id: 2000, name: 'Movies' },
    { id: 2040, name: 'Movies / HD', parent: 2000 },
    { id: 6000, name: 'Adult' },
    { id: 9000, name: 'Video' },
    { id: 100400, name: 'Live Action', provider: 'nyaa', parent: 9000 },
    { id: 100401, name: 'English', provider: 'nyaa', parent: 100400 },
    { id: 100402, name: 'Live Action / Raw', provider: 'nyaa', parent: 100400 },
    { id: 200500, name: 'Adult', provider: 'apibay', parent: 6000 },
    { id: 200501, name: 'Movies', provider: 'apibay', parent: 200500 },
  ],
});

test('search category metadata retains every common and provider-native category', () => {
  const data = options(), maps = searchCategoryMaps(data);
  assert.equal(maps.categories.size, data.categories.length);
  assert.equal(maps.providers.size, data.providers.length);
  assert.equal(maps.categories.get(6000).name, 'Adult');
  assert.equal(maps.categories.get(100401).provider, 'nyaa');
});

test('category labels preserve hierarchy without repeating existing paths', () => {
  const { categories } = searchCategoryMaps(options());
  assert.equal(searchCategoryLabel(categories, 2040), 'Movies / HD');
  assert.equal(searchCategoryLabel(categories, 100401), 'Live Action / English');
  assert.equal(searchCategoryLabel(categories, 100402), 'Live Action / Raw');
  assert.equal(searchCategoryLabel(categories, 100400), 'Live Action');
  assert.equal(searchCategoryLabel(categories, 200501), 'Adult / Movies');
});

test('result category labels prefer native leaf categories without duplicated ancestors', () => {
  const { categories } = searchCategoryMaps(options());
  assert.deepEqual(searchResultCategoryLabels(categories, [9000, 100400, 100401, 100401]), ['Live Action / English']);
  assert.deepEqual(searchResultCategoryLabels(categories, [2000, 2040]), ['Movies / HD']);
  assert.deepEqual(searchResultCategoryLabels(categories, [100401, 100402]), ['Live Action / English', 'Live Action / Raw']);
  assert.deepEqual(searchResultCategoryLabels(categories, [987654321]), []);
  assert.deepEqual(searchResultCategoryLabels(categories), []);
});

test('search category metadata rejects duplicate identities and unavailable references', () => {
  for (const mutate of [
    data => data.categories.push({ id: 6000, name: 'Duplicate' }),
    data => data.providers.push(data.providers[0]),
    data => { data.categories[4].provider = 'unknown'; },
    data => { data.categories[4].parent = 123; },
    data => { data.categories[4].id = Number.MAX_SAFE_INTEGER + 1; },
    data => { data.providers[0].categories.push(123); },
    data => { data.categories[4].parent = 200501; },
  ]) {
    const data = options();
    mutate(data);
    assert.throws(() => searchCategoryMaps(data), /Invalid search filter response/);
  }
});

test('search category metadata rejects parent cycles rather than hanging the UI', () => {
  const data = options();
  data.categories[4].parent = 100401;
  assert.throws(() => searchCategoryMaps(data), /Invalid search filter response/);
  data.categories[4].parent = 100400;
  assert.throws(() => searchCategoryMaps(data), /Invalid search filter response/);
});

test('providers without category metadata remain available for unfiltered search', () => {
  const data = options();
  data.providers.push({
    id: 'plain',
    name: 'Plain index',
    categories: [],
    domains: ['archive', 'games'],
    weight: 88,
    status: 'healthy',
    latencyMs: 145,
    preferredHost: 'mirror.example.org',
  });
  data.healthyTrackers = 12;
  const { providers } = searchCategoryMaps(data);
  assert.equal(providers.get('plain')?.weight, 88);
  assert.deepEqual(providers.get('plain')?.domains, ['archive', 'games']);
});

test('search category metadata rejects malformed provider health or tracker fields', () => {
  for (const mutate of [
    data => { data.healthyTrackers = -1; },
    data => { data.providers[0].domains = [42]; },
    data => { data.providers[0].weight = Number.NaN; },
    data => { data.providers[0].latencyMs = 'fast'; },
  ]) {
    const data = options();
    mutate(data);
    assert.throws(() => searchCategoryMaps(data), /Invalid search filter response/);
  }
});
