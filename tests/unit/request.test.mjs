import { test } from 'node:test';
import assert from 'node:assert/strict';
import { request, RequestError } from '../../web/src/utils.ts';

test('request errors preserve HTTP status and only accept server-shaped request references', async t => {
  const id = 'a'.repeat(32);
  for (const reference of [id, '', '<private-html>', 'a'.repeat(33)]) {
    t.mock.method(globalThis, 'fetch', async () => new Response('Internal server error', {
      status: 503, headers: { 'X-Request-ID': reference },
    }));
    await assert.rejects(request('/api/diagnostics'), error => {
      assert.ok(error instanceof RequestError);
      assert.equal(error.status, 503);
      assert.equal(error.requestID, reference === id ? id : '');
      assert.equal(error.message, reference === id ? `Internal server error (Reference: ${id})` : 'Internal server error');
      return true;
    });
    t.mock.restoreAll();
  }
});

test('successful requests retain the original response and do not consume its body', async t => {
  const response = new Response('{"ready":true}', { headers: { 'X-Request-ID': 'a'.repeat(32) } });
  t.mock.method(globalThis, 'fetch', async () => response);
  assert.equal(await request('/api/diagnostics'), response);
  assert.equal(response.bodyUsed, false);
  assert.deepEqual(await response.json(), { ready: true });
});

test('structured title conflicts retain their navigation payload and readable message', async t => {
  const conflict = { code: 'title_exists', message: 'This title already has a download or library item.',
    existing: { catalogId: 'tt1', kind: 'movie', state: 'library', itemId: 'item' } };
  t.mock.method(globalThis, 'fetch', async () => new Response(JSON.stringify(conflict), {
    status: 409, headers: { 'Content-Type': 'application/json' },
  }));
  await assert.rejects(request('/api/acquisitions', { method: 'POST' }), error => {
    assert.ok(error instanceof RequestError);
    assert.equal(error.status, 409);
    assert.equal(error.message, conflict.message);
    assert.deepEqual(error.data, conflict);
    return true;
  });
});
