import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { AppShell } from '../../web/src/AppShell.tsx';
import chinese from '../../web/src/zh-CN.ts';

test('language follows saved preference then browser locale and preserves interpolated data', async () => {
  const previous = globalThis.window;
  try {
    for (const [index, [saved, browser, expected]] of [
      [null, 'zh-TW', 'zh-CN'], ['en', 'zh-CN', 'en'], ['zh-CN', 'en-US', 'zh-CN'], [null, 'en-US', 'en'],
    ].entries()) {
      globalThis.window = { localStorage: { getItem: () => saved }, navigator: { language: browser } };
      const { t, language } = await import(`../../web/src/i18n.ts?case=${index}`);
      assert.equal(language(), expected);
      assert.equal(t('Browse'), expected === 'zh-CN' ? '浏览' : 'Browse');
      assert.equal(t`Episode ${12}`, expected === 'zh-CN' ? '第 12 集' : 'Episode 12');
      assert.equal(t('User file <img>.mkv'), 'User file <img>.mkv');
      const data = '{1}<img src=x>';
      assert.equal(t`Season ${data}`, expected === 'zh-CN' ? `第 ${data} 季` : `Season ${data}`);
    }
  } finally {
    if (previous === undefined) delete globalThis.window;
    else globalThis.window = previous;
  }
});

test('initial HTML interface text and accessibility labels have Chinese translations', async () => {
  const html = renderToStaticMarkup(createElement(AppShell));
  const allowed = new Set(['Cloud Torrent', 'EN', 'C', 'K', 'J', 'L', 'Home', 'End', 'M', 'F', 'Esc']);
  const strings = [...html.matchAll(/>([^<>]+)</g)].map(match => match[1].trim());
  strings.push(...[...html.matchAll(/(?:aria-label|placeholder|title)="([^"]+)"/g)].map(match => match[1]));
  for (const text of strings) {
    const decoded = text.replaceAll('&amp;', '&').replaceAll('&#x27;', "'").replaceAll('&quot;', '"').replaceAll('&lt;', '<').replaceAll('&gt;', '>');
    if (!/[A-Za-z]/.test(decoded) || allowed.has(decoded)) continue;
    assert.ok(Object.hasOwn(chinese, decoded), `Missing translation: ${decoded}`);
  }
});
