import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { SegmentedControl, SwitchField } from '../../web/src/controls.tsx';

test('application typography uses semantic tokens rather than per-component sizes', async () => {
  const css = await readFile(new URL('../../web/src/app.css', import.meta.url), 'utf8');
  for (const [, size] of css.matchAll(/font-size:\s*([^;}]+)/g)) {
    assert.match(size, /^(?:var\(--(?:text|glyph)-[\w-]+\)|0)$/, `Nonstandard size: ${size}`);
  }
  assert.doesNotMatch(css, /font:\s*\d/);
});

test('segmented controls render native mutually exclusive choices and checked state', () => {
  const html = renderToStaticMarkup(createElement(SegmentedControl, {
    label: 'Language', value: 'en', choices: [{ value: 'en', label: 'English' }, { value: 'zh-CN', label: '中文' }],
    onChange: () => {},
  }));
  assert.match(html, /role="radiogroup" aria-label="Language"/);
  assert.equal([...html.matchAll(/type="radio"/g)].length, 2);
  assert.equal([...html.matchAll(/checked=""/g)].length, 1);
  const names = [...html.matchAll(/name="([^"]+)"/g)].map(match => match[1]);
  assert.equal(names[0], names[1]);
});

test('setting switches retain native checkbox form semantics and label association', () => {
  const html = renderToStaticMarkup(createElement(SwitchField, { name: 'AutoStart' }, 'Start automatically'));
  assert.match(html, /^<label/);
  assert.match(html, /type="checkbox" role="switch" name="AutoStart"/);
  assert.match(html, /aria-hidden="true"/);
});
