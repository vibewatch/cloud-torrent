import { test } from 'node:test';
import assert from 'node:assert/strict';
import { LibraryStore } from '../../web/src/library-store.ts';

test('directory search and pagination always carry the same server query', async () => {
  const calls = [];
  const store = new LibraryStore(() => {}, async params => {
    calls.push(new URLSearchParams(params));
    return { items: [{ Name: 'match.txt', Path: 'Shelf/match.txt' }], total: 2, nextCursor: calls.length === 1 ? 'next' : '' };
  });
  await store.load('Shelf', false, 'name', 'match');
  await store.load('Shelf', true, 'name', 'match');
  assert.deepEqual(calls.map(params => params.get('q')), ['match', 'match']);
  assert.equal(calls[1].get('cursor'), 'next');
  assert.equal(calls[1].get('path'), 'Shelf');
});

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
};
const response = (path, name = 'file.txt', nextCursor = '') => ({
  items: [{ Name: name, Path: `${path}/${name}`, Ready: true }], nextCursor, total: 2,
});

test('collapsing a branch cancels descendants without canceling sibling loads', async () => {
  const delayed = deferred(), started = [];
  let aborted;
  const store = new LibraryStore(() => {}, async (params, signal) => {
    const path = params.get('path');
    started.push(path);
    if (path === 'A') { aborted = signal; return delayed.promise; }
    return response(path);
  });
  store.expanded = new Set(['A', 'A/nested', 'B']);
  const a = store.load('A'), nested = store.load('A/nested'), b = store.load('B');
  await Promise.resolve();
  store.collapse('A');
  assert.equal(aborted.aborted, true);
  delayed.resolve(response('A', 'stale.txt'));
  await Promise.all([a, nested, b]);
  assert.deepEqual(started, ['A', 'B']);
  assert.deepEqual([...store.expanded], ['B']);
  assert.equal(store.page('A').loaded, false);
  assert.equal(store.page('B').loaded, true);
});

test('folder scans are serialized and callers share a pending load', async () => {
  const first = deferred(), started = [];
  const store = new LibraryStore(() => {}, async params => {
    const path = params.get('path');
    started.push(path);
    return path === 'A' ? first.promise : response(path);
  });
  const a = store.load('A'), again = store.load('A'), b = store.load('B');
  assert.equal(a, again);
  await Promise.resolve();
  assert.deepEqual(started, ['A']);
  first.resolve(response('A'));
  await Promise.all([a, b]);
  assert.deepEqual(started, ['A', 'B']);
  assert.equal(store.page('A').loaded, true);
  assert.equal(store.page('B').loading, false);
});

test('canceling a view ignores late results and permits later retries', async () => {
  const delayed = deferred();
  let calls = 0, lastSignal;
  const store = new LibraryStore(() => {}, async (_params, signal) => {
    lastSignal = signal;
    return ++calls === 1 ? delayed.promise : response('A', 'new.txt');
  });
  const previous = store.load('A');
  await Promise.resolve();
  store.cancel();
  assert.equal(lastSignal.aborted, true);
  const fresh = store.load('A');
  delayed.resolve(response('A', 'old.txt'));
  await Promise.all([previous, fresh]);
  assert.equal(store.page('A').items[0].Name, 'new.txt');
  assert.equal(store.page('A').error, '');
});

test('invalidating a refresh prevents queued old-sort requests and stale writes', async () => {
  const delayed = deferred(), calls = [];
  const store = new LibraryStore(() => {}, async params => {
    calls.push(params.toString());
    return calls.length === 1 ? delayed.promise : response('A', 'latest.txt');
  });
  const old = store.load('A'), queued = store.load('B');
  await Promise.resolve();
  store.invalidate();
  const newest = store.load('A', false, 'size');
  delayed.resolve(response('A', 'old.txt'));
  await Promise.all([old, queued, newest]);
  assert.equal(calls.length, 2);
  assert.equal(new URLSearchParams(calls[1]).get('sort'), 'size');
  assert.equal(store.nodes.has('B'), false);
  assert.equal(store.page('A').items[0].Name, 'latest.txt');
});

test('folder pagination retains previous results on error and retries the same cursor', async () => {
  let calls = 0;
  const store = new LibraryStore(() => {}, async params => {
    calls++;
    if (calls > 1) assert.equal(params.get('cursor'), 'opaque +/?=&');
    if (calls === 2) throw Object.assign(new Error('Folder busy'), { status: 429 });
    return calls === 1 ? response('A', 'first.txt', 'opaque +/?=&') : response('A', 'second.txt');
  });
  await store.load('A');
  await store.load('A', true);
  assert.equal(store.page('A').status, 429);
  assert.equal(store.page('A').items.length, 1);
  assert.equal(store.page('A').retryMore, true);
  await store.load('A', store.page('A').retryMore);
  assert.equal(store.page('A').items.length, 2);
  assert.equal(store.page('A').nextCursor, '');
  assert.equal(store.page('A').retryMore, false);
});

test('closed folder caches are bounded while expanded folders remain available', async () => {
  const store = new LibraryStore(() => {}, async params => response(params.get('path')));
  store.expanded.add('pinned');
  await store.load('');
  await store.load('pinned');
  for (let index = 0; index < 40; index++) await store.load(`folder-${index}`);
  assert.equal(store.nodes.size, 18);
  assert.equal(store.page('pinned').loaded, true);
  assert.equal(store.page('').loaded, true);
  store.forget('pinned');
  assert.equal(store.nodes.has('pinned'), false);
  assert.equal(store.expanded.has('pinned'), false);
});

test('refresh preserves rows and loaded page depth through partial failure and retry', async () => {
  let refreshing = false, fail = false;
  const calls = [];
  const store = new LibraryStore(() => {}, async params => {
    const cursor = params.get('cursor') || '';
    calls.push(cursor);
    if (fail && cursor === 'page-two') throw new Error('Storage unavailable');
    return response('A', `${refreshing ? 'new-' : ''}${cursor ? 'second' : 'first'}.txt`, cursor ? 'unopened-page' : 'page-two');
  });
  store.expanded.add('A');
  await store.load('A');
  await store.load('A', true);
  const old = store.page('A').items;
  refreshing = true; fail = true;
  store.invalidate({ preserve: true });
  assert.equal(store.page('A').items, old);
  await store.load('A');
  assert.equal(store.page('A').items, old);
  assert.match(store.page('A').error, /Storage unavailable/);
  assert.equal(store.page('A').retryMore, false);
  fail = false;
  await store.load('A');
  assert.deepEqual(store.page('A').items.map(item => item.Name), ['new-first.txt', 'new-second.txt']);
  assert.equal(store.page('A').pages, 2);
  assert.equal(store.page('A').nextCursor, 'unopened-page');
  assert.deepEqual(calls, ['', 'page-two', '', 'page-two', '', 'page-two']);
});

test('refresh cancellation cannot replace retained rows or start queued pages', async () => {
  let refreshing = false;
  const delayed = deferred(), calls = [];
  const store = new LibraryStore(() => {}, async params => {
    calls.push(params.toString());
    if (refreshing && !params.has('cursor')) return delayed.promise;
    return response('A', params.has('cursor') ? 'second.txt' : 'first.txt', params.has('cursor') ? '' : 'page-two');
  });
  store.expanded.add('A');
  await store.load('A'); await store.load('A', true);
  const old = store.page('A').items;
  refreshing = true;
  store.invalidate({ preserve: true });
  const refresh = store.load('A');
  await Promise.resolve();
  store.cancel();
  delayed.resolve(response('A', 'stale.txt', 'page-two'));
  await refresh;
  assert.equal(store.page('A').items, old);
  assert.equal(calls.length, 3);
  assert.equal(store.page('A').refreshPages, 2);
});

test('refresh drops closed caches and stops when the new listing has fewer pages', async () => {
  let refreshing = false, calls = 0;
  const store = new LibraryStore(() => {}, async params => {
    calls++;
    return response(params.get('path'), 'file.txt', !refreshing && !params.has('cursor') ? 'page-two' : '');
  });
  store.expanded.add('A');
  await store.load('A'); await store.load('A', true); await store.load('closed');
  refreshing = true;
  store.invalidate({ preserve: true });
  assert.equal(store.nodes.has('closed'), false);
  await store.load('A');
  assert.equal(store.page('A').pages, 1);
  assert.equal(store.page('A').nextCursor, '');
  assert.equal(calls, 4);
});

test('root status filters forward status across pagination while preserving unfiltered rootSummary', async () => {
  const calls = [];
  const store = new LibraryStore(() => {}, async params => {
    calls.push(new URLSearchParams(params));
    const status = params.get('status') || '';
    const query = params.get('q') || '';
    if (!status && !query) {
      return {
        items: [{ Name: 'CompleteFolder', Path: 'CompleteFolder', Directory: true, Ready: true }],
        total: 3,
        summary: { completed: 2, incomplete: 1 },
        nextCursor: '',
      };
    }
    if (query) {
      return {
        items: [{ Name: 'Match', Path: 'Match', Directory: true, Ready: true }],
        total: 1,
        summary: { completed: 1, incomplete: 0 },
        nextCursor: '',
      };
    }
    const name = params.has('cursor') ? 'Leftover-2.part' : 'Leftover-1.part';
    return {
      items: [{ Name: name, Path: name, Ready: true, Incomplete: true }],
      total: 2,
      summary: { completed: 2, incomplete: 1 },
      nextCursor: params.has('cursor') ? '' : 'inc-next',
    };
  });
  await store.load('', false, 'name', '', '');
  assert.deepEqual(store.rootSummary, { completed: 2, incomplete: 1 });
  assert.equal(calls[0].has('status'), false);

  await store.load('', false, 'name', 'Match', '');
  assert.deepEqual(store.rootSummary, { completed: 2, incomplete: 1 });

  await store.load('', false, 'name', '', 'incomplete');
  await store.load('', true, 'name', '', 'incomplete');
  assert.equal(calls[2].get('status'), 'incomplete');
  assert.equal(calls[3].get('status'), 'incomplete');
  assert.equal(calls[3].get('cursor'), 'inc-next');
  assert.equal(store.page('').items.length, 2);
});

test('preserved refresh keeps nextCursor, suppresses start/no-op onChange, and notifies on change', async () => {
  let changes = 0;
  let ready = false;
  const store = new LibraryStore(() => { changes++; }, async () => ({
    items: [{ Name: 'film.mkv', Path: 'film.mkv', Ready: ready }],
    total: 2,
    nextCursor: 'page-two',
  }));
  await store.load('');
  assert.equal(changes, 2); // start + finish of initial load
  changes = 0;

  // Identical background refresh should not clear nextCursor or fire onChange.
  store.invalidate({ preserve: true });
  assert.equal(store.page('').refreshing, true);
  assert.equal(store.page('').nextCursor, 'page-two');
  const noopRefresh = store.load('');
  assert.equal(changes, 0);
  await noopRefresh;
  assert.equal(changes, 0);
  assert.equal(store.page('').refreshing, false);
  assert.equal(store.page('').nextCursor, 'page-two');

  // Background refresh with a changed item should stay silent while in flight and notify once on completion.
  ready = true;
  store.invalidate({ preserve: true });
  const changedRefresh = store.load('');
  assert.equal(changes, 0);
  await changedRefresh;
  assert.equal(changes, 1);
  assert.equal(store.page('').items[0].Ready, true);
});


