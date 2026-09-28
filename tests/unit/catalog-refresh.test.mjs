import { test } from 'node:test';
import assert from 'node:assert/strict';
import { validCatalogRefresh } from '../../web/src/catalog-refresh.ts';

test('catalog refresh status validates states and timestamps without accepting coercions', () => {
  const idle = { available: true, running: false, queued: false, outcome: '' };
  assert.equal(validCatalogRefresh(idle), true);
  assert.equal(validCatalogRefresh({ ...idle, outcome: 'partial', message: 'Retry scheduled',
    startedAt: '2026-09-28T01:00:00Z', finishedAt: '2026-09-28T01:01:00Z',
    nextAttemptAt: '2026-09-28T01:16:00Z', nextManualAt: '2026-09-28T01:05:00Z' }), true);
  for (const value of [null, [], {}, { ...idle, running: 1 }, { ...idle, outcome: ['ok'] },
    { ...idle, outcome: 'unknown' }, { ...idle, startedAt: 'not-a-date' }, { ...idle, nextManualAt: null },
    { ...idle, message: { error: true } }]) {
    assert.equal(validCatalogRefresh(value), false, JSON.stringify(value));
  }
});
