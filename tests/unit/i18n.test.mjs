import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { AppShell } from '../../web/src/AppShell.tsx';
import chinese from '../../web/src/zh-CN.ts';
import { readdir, readFile } from 'node:fs/promises';
import { parseSync, Visitor } from 'vite';

test('language follows saved preference then browser locale and preserves interpolated data', async () => {
  const previous = globalThis.window;
  try {
    for (const [index, [saved, browser, expected]] of [
      [null, 'zh-TW', 'zh-CN'], ['en', 'zh-CN', 'en'], ['zh-CN', 'en-US', 'zh-CN'], [null, 'en-US', 'en'],
    ].entries()) {
      globalThis.window = { localStorage: { getItem: () => saved }, navigator: { language: browser } };
      const { t, language } = await import(`../../web/src/i18n.ts?case=${index}`);
      assert.equal(language(), expected);
      assert.equal(t('Movies & TV'), expected === 'zh-CN' ? '影视发现' : 'Movies & TV');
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

test('UI terminology distinguishes discovery, storage, decisions and device downloads', () => {
  for (const [key, value] of Object.entries({
    'Movies & TV': '影视发现', 'Resource search': '资源搜索', 'File manager': '文件管理器',
    'Download folder': '下载文件夹', 'To review': '待整理', 'Kept': '已保留',
    'Stored in library': '已入库', 'Keep & import': '保留并入库', 'Mark as kept': '标记为保留',
    'Review again': '重新整理', 'Cancel': '取消', 'Remove download task': '移除下载任务',
    'Delete files': '删除文件', 'Save to device': '下载到本机', 'Video snapshots': '视频截图',
  })) assert.equal(chinese[key], value, key);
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

test('all translated frontend messages have Chinese strings with valid placeholders', async () => {
  const directory = new URL('../../web/src/', import.meta.url);
  const missing = [];
  const checkMessage = (file, message) => {
    const translated = chinese[message] ?? chinese[message.trim()];
    if (!translated) missing.push(`${file}: ${message}`);
    else for (const [placeholder] of translated.matchAll(/\{\d+\}/g)) {
      assert.ok(message.includes(placeholder), `Unexpected placeholder: ${file}: ${message}: ${placeholder}`);
    }
  };
  for (const file of await readdir(directory)) {
    if (!/\.tsx?$/.test(file) || file === 'i18n.ts') continue;
    const parsed = parseSync(file, await readFile(new URL(file, directory), 'utf8'));
    assert.deepEqual(parsed.errors, [], `Parse errors in ${file}`);
    const visitor = new Visitor({
      CallExpression(node) {
        if (node.callee?.type !== 'Identifier' || node.callee.name !== 't') return;
        const arg = node.arguments[0];
        if (!arg) return;
        if (arg.type === 'Literal' && typeof arg.value === 'string') {
          checkMessage(file, arg.value);
        } else if (arg.type === 'TemplateLiteral' && arg.expressions.length === 0) {
          checkMessage(file, arg.quasis[0]?.value.cooked ?? arg.quasis[0]?.value.raw ?? '');
        }
      },
      TaggedTemplateExpression(node) {
        if (node.tag?.type !== 'Identifier' || node.tag.name !== 't') return;
        const message = node.quasi.quasis
          .map((quasi, index) => (index > 0 ? `{${index - 1}}` : '') + (quasi.value.cooked ?? quasi.value.raw))
          .join('');
        checkMessage(file, message);
      },
    });
    visitor.visit(parsed.program);
  }
  assert.deepEqual(missing, []);
});

test('server-originated static and dynamic health/search warnings translate to zh-CN', async () => {
  const { translateForLanguage } = await import('../../web/src/i18n.ts');
  assert.equal(
    translateForLanguage('zh-CN', 'Low disk space: less than 1 GiB or 5% is available. Free space before adding large downloads.'),
    '磁盘剩余空间不足：可用空间低于 1 GiB 或 5%，添加大型下载任务前请先清理磁盘。',
  );
  assert.equal(
    translateForLanguage('zh-CN', 'Downloads auto-paused: free disk space (20.0 GiB) dropped below 20 GiB safety threshold.'),
    '已自动暂停下载：磁盘剩余空间（20.0 GiB）低于 20 GiB 安全阈值。',
  );
  assert.equal(
    translateForLanguage('zh-CN', 'Media location "Main NAS" is unavailable. Downloads are retained until library import succeeds.'),
    '媒体库位置“Main NAS”暂不可用，已下载文件会保留直至成功入库。',
  );
  assert.equal(
    translateForLanguage('zh-CN', 'YTS search is unavailable'),
    'YTS 搜索暂不可用',
  );
  assert.equal(
    translateForLanguage('zh-CN', 'Skipped providers without matching category support: YTS, Nyaa'),
    '已跳过不支持当前分类的搜索源：YTS, Nyaa',
  );
  // English mode preserves original server text verbatim.
  assert.equal(
    translateForLanguage('en', 'Downloads auto-paused: free disk space (20.0 GiB) dropped below 20 GiB safety threshold.'),
    'Downloads auto-paused: free disk space (20.0 GiB) dropped below 20 GiB safety threshold.',
  );
});
