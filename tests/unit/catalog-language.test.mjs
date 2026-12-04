import { test } from 'node:test';
import assert from 'node:assert/strict';

test('Chinese display overlays coalesce episodes, bound concurrency and prioritize details without altering identity', async () => {
  const previousWindow = globalThis.window, previousFetch = globalThis.fetch;
  const pending = new Map(), calls = [];
  let active = 0, maximum = 0, updates = 0;
  globalThis.window = { localStorage: { getItem: () => 'zh-CN' }, navigator: { language: 'en' } };
  globalThis.fetch = async address => {
    const query = new URL(address, 'http://localhost').searchParams;
    const id = query.get('id') + (query.has('scope') ? ':episode' : '');
    calls.push(id); maximum = Math.max(maximum, ++active);
    const data = await new Promise(resolve => pending.set(id, resolve));
    active--;
    return new Response(JSON.stringify(data), { headers: { 'Content-Type': 'application/json' } });
  };
  try {
    const { loadChineseMetadata, loadChineseEpisode, localizedRelease } = await import('../../web/src/catalog-language.tsx');
    const episodes = [1, 2].map(episode => ({ kind: 'series', id: `tt0000001:1:${episode}`, episode,
      name: 'Original title', director: ['Original director'], searchQuery: `Original S01E0${episode}`,
      episodeName: `Episode title ${episode}`, summary: 'Original introduction' }));
    const movies = [2, 3, 4, 5].map(id => ({ kind: 'movie', id: `tt000000${id}`, name: 'Original movie' }));
    const update = () => { updates++; };
    loadChineseMetadata([...episodes, ...movies], update);
    assert.deepEqual(calls, [episodes[0].id, movies[0].id, movies[1].id]);
    loadChineseMetadata([movies[3]], update, false, true);
    pending.get(episodes[0].id)({ available: true, episodeDetails: true, metadata: {
      name: '中文剧名', summary: '剧集介绍', director: ['导演'], episodeName: 'Must not override',
    } });
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(calls[3], movies[3].id);
    const localized = localizedRelease(episodes[1]);
    assert.equal(localized.name, '中文剧名');
    assert.equal(localized.originalName, 'Original title');
    assert.deepEqual(localized.originalCredits, ['Original director']);
    assert.equal(localized.episodeName, episodes[1].episodeName);
    assert.equal(localized.id, episodes[1].id);
    assert.equal(localized.searchQuery, episodes[1].searchQuery);
    assert.equal(episodes[1].name, 'Original title');
    for (const movie of [movies[0], movies[1], movies[3]]) pending.get(movie.id)({ available: false, metadata: {} });
    await new Promise(resolve => setImmediate(resolve));
    pending.get(movies[2].id)({ available: false, metadata: {} });
    await new Promise(resolve => setImmediate(resolve));
    loadChineseMetadata([...episodes, ...movies], update);
    assert.equal(calls.length, 5);
    assert.equal(maximum, 3);
    assert.equal(updates, 5);
    assert.equal(localizedRelease(movies[0]).name, 'Original movie');
    loadChineseEpisode(episodes[0], update);
    loadChineseEpisode(episodes[1], update);
    pending.get(episodes[1].id + ':episode')({ available: true, metadata: { episodeName: '第二集', episodeSummary: '第二集内容' } });
    await new Promise(resolve => setImmediate(resolve));
    pending.get(episodes[0].id + ':episode')({ available: true, metadata: { episodeName: '第一集', episodeSummary: '第一集内容' } });
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(localizedRelease(episodes[1], true).summary, '第二集内容');
    assert.equal(localizedRelease(episodes[1], true).episodeName, '第二集');
    assert.equal(localizedRelease(episodes[1], true).localizedSummary, false);
    assert.equal(localizedRelease(episodes[0], true).summary, '第一集内容');
    assert.equal(localizedRelease(episodes[1]).summary, '剧集介绍');
    assert.equal(localizedRelease(episodes[1]).episodeName, 'Episode title 2');
    assert.equal(episodes[1].summary, 'Original introduction');
    loadChineseEpisode(episodes[1], update);
    assert.equal(calls.length, 7);

    // Inactive views abort in-flight metadata requests without marking permanent errors,
    // freeing connections immediately and allowing clean reload on return.
    const { setChineseMetadataActive } = await import('../../web/src/catalog-language.tsx');
    const aborted = [];
    globalThis.fetch = async (address, options) => {
      const query = new URL(address, 'http://localhost').searchParams;
      const id = query.get('id');
      calls.push(id);
      return new Promise((resolve, reject) => {
        options?.signal?.addEventListener('abort', () => {
          aborted.push(id);
          reject(Object.assign(new Error('aborted'), { name: 'AbortError' }));
        }, { once: true });
        pending.set(id, resolve);
      });
    };
    const bgMovies = [6, 7, 8].map(id => ({ kind: 'movie', id: `tt000000${id}`, name: `Background ${id}` }));
    loadChineseMetadata(bgMovies, update);
    assert.deepEqual(calls.slice(-3), ['tt0000006', 'tt0000007', 'tt0000008']);
    setChineseMetadataActive(false);
    await new Promise(resolve => setImmediate(resolve));
    assert.deepEqual(aborted, ['tt0000006', 'tt0000007', 'tt0000008']);
    setChineseMetadataActive(true);
    loadChineseMetadata([bgMovies[0]], update);
    assert.equal(calls.at(-1), 'tt0000006');
    pending.get('tt0000006')(new Response(JSON.stringify({ available: true, metadata: { name: '恢复作品' } }),
      { headers: { 'Content-Type': 'application/json' } }));
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(localizedRelease(bgMovies[0]).name, '恢复作品');
  } finally {
    globalThis.fetch = previousFetch;
    if (previousWindow === undefined) delete globalThis.window;
    else globalThis.window = previousWindow;
  }
});

test('Chinese metadata outage circuit breaker isolates episode failures and recovers skipped titles after cooldown', async () => {
  const previousWindow = globalThis.window, previousFetch = globalThis.fetch, previousNow = Date.now;
  let now = 1_000_000;
  Date.now = () => now;
  globalThis.window = { localStorage: { getItem: () => 'zh-CN' }, navigator: { language: 'en' } };
  const fetched = [];
  let shouldFail = true;
  globalThis.fetch = async address => {
    const query = new URL(address, 'http://localhost').searchParams;
    const id = query.get('id') + (query.has('scope') ? ':episode' : '');
    fetched.push(id);
    if (shouldFail) return new Response('upstream unavailable', { status: 502 });
    return new Response(JSON.stringify({ available: true, episodeDetails: true, metadata: { name: `译名-${id}` } }), {
      headers: { 'Content-Type': 'application/json' },
    });
  };
  try {
    const { loadChineseMetadata, loadChineseEpisode, localizedRelease } = await import('../../web/src/catalog-language.tsx');
    // Reset any prior outage state via retry=true on a seed series that succeeds.
    shouldFail = false;
    const series = [1, 2, 3].map(ep => ({ kind: 'series', id: `tt9000001:1:${ep}`, episode: ep, name: `Show ${ep}` }));
    loadChineseMetadata([series[0]], () => {}, true);
    await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(localizedRelease(series[0]).name, '译名-tt9000001:1:1');

    // 3 consecutive episode failures must NOT trip the global outage breaker for normal movies.
    shouldFail = true;
    for (const ep of series) loadChineseEpisode(ep, () => {});
    await new Promise(resolve => setTimeout(resolve, 10));

    shouldFail = false;
    const probeMovie = { kind: 'movie', id: 'tt9000099', name: 'Probe' };
    loadChineseMetadata([probeMovie], () => {});
    await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(localizedRelease(probeMovie).name, '译名-tt9000099');

    // Trigger real global outage with 3 consecutive movie failures, then skip a 4th movie during outageUntil.
    shouldFail = true;
    const failing = [10, 11, 12].map(n => ({ kind: 'movie', id: `tt90000${n}`, name: `Fail ${n}` }));
    loadChineseMetadata(failing, () => {});
    await new Promise(resolve => setTimeout(resolve, 10));
    const skippedMovie = { kind: 'movie', id: 'tt9000013', name: 'Skipped During Outage' };
    const callsBeforeSkip = fetched.length;
    loadChineseMetadata([skippedMovie], () => {});
    await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(fetched.length, callsBeforeSkip, 'movie requested during outageUntil should be skipped without fetching');

    // After the 60s outage window expires, the skipped movie must automatically recover on next load.
    now += 61_000;
    shouldFail = false;
    loadChineseMetadata([skippedMovie], () => {});
    await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(localizedRelease(skippedMovie).name, '译名-tt9000013');
    const { setChineseMetadataActive } = await import('../../web/src/catalog-language.tsx');
    setChineseMetadataActive(false);
    setChineseMetadataActive(true);
  } finally {
    Date.now = previousNow;
    globalThis.fetch = previousFetch;
    if (previousWindow === undefined) delete globalThis.window;
    else globalThis.window = previousWindow;
  }
});
