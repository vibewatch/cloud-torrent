import { test } from 'node:test';
import assert from 'node:assert/strict';
import { LibraryStore } from '../../web/assets/js/library-store.js';

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
};
const response = (path, name = 'file.txt', nextCursor = '') => ({
  items: [{ Name: name, Path: `${path}/${name}`, Ready: true }], nextCursor, total: 2,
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
