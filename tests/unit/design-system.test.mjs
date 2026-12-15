import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdir, readFile } from 'node:fs/promises';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { SegmentedControl, SwitchField } from '../../web/src/controls.tsx';
import { actionIcon, fileIcon } from '../../web/src/icons.tsx';

test('application typography uses semantic tokens rather than per-component sizes', async () => {
  const css = await readFile(new URL('../../web/src/app.css', import.meta.url), 'utf8');
  for (const [, size] of css.matchAll(/font-size:\s*([^;}]+)/g)) {
    assert.match(size, /^(?:var\(--(?:text|glyph)-[\w-]+\)|var\(--control-input-size\)|0)$/, `Nonstandard size: ${size}`);
  }
  assert.doesNotMatch(css, /font:\s*\d/);
});

test('visual roles come from the shared specification, not component literals', async () => {
  const source = await readFile(new URL('../../web/src/app.css', import.meta.url), 'utf8');
  const css = source.replace(/@font-face\s*\{[^}]+\}/g, '');
  for (const [, property, value] of css.matchAll(/(?:^|[;{])\s*([\w-]+):\s*([^;}]+)/g)) {
    assert.doesNotMatch(value, /#[\da-f]{3,8}\b|rgba?\(/i, `Local color in ${property}: ${value}`);
    if (['font-weight', 'line-height', 'letter-spacing', 'font'].includes(property)) {
      assert.match(value, /^var\(--[\w-]+\)$/, `Local typography in ${property}: ${value}`);
    }
    if (property === 'font-weight') {
      assert.doesNotMatch(value, /--weight-(normal|medium|semibold|bold)\b/, 'Use semantic weight roles');
    }
    if (property === 'border-radius') {
      assert.doesNotMatch(value.replace(/var\(--radius-[\w-]+\)/g, ''), /[1-9]|px|%/, `Local radius: ${value}`);
    }
    if (['box-shadow', 'text-shadow'].includes(property)) {
      assert.match(value, /^(?:none|var\(--[\w-]+\))$/, `Local shadow: ${value}`);
    }
  }
  assert.doesNotMatch(css, /(?:active|selected|aria-pressed)[^{]*\{[^}]*font-weight:/, 'Selection must not change typography');
  const tokens = await readFile(new URL('../../web/src/tokens.css', import.meta.url), 'utf8');
  const declarations = new Set([...`${css}\n${tokens}`.matchAll(/(--[\w-]+):/g)].map(match => match[1]));
  for (const [, token] of `${css}\n${tokens}`.matchAll(/var\((--[\w-]+)\)/g)) {
    assert.ok(declarations.has(token), `Undefined design token: ${token}`);
  }
});

test('typography has explicit input, metadata and shared control weight roles', async () => {
  const tokens = await readFile(new URL('../../web/src/tokens.css', import.meta.url), 'utf8');
  assert.match(tokens, /--weight-control:\s*var\(--weight-semibold\)/);
  assert.match(tokens, /--weight-body:\s*var\(--weight-normal\)/);
  assert.match(tokens, /--weight-label:\s*var\(--weight-medium\)/);
  assert.match(tokens, /--type-control:\s*var\(--weight-control\) var\(--text-control\)\/var\(--leading-control\) var\(--font-sans\)/);
  assert.match(tokens, /--font-sans:\s*"Mona Sans", "Noto Sans SC Variable"/);
  assert.match(tokens, /--font-synthesis:\s*none/);
});

test('Chinese font subsets and redistribution license are self-hosted', async () => {
  const entry = await readFile(new URL('../../web/src/main.tsx', import.meta.url), 'utf8');
  const build = await readFile(new URL('../../scripts/build-web.mjs', import.meta.url), 'utf8');
  const fonts = await readFile(new URL('../../node_modules/@fontsource-variable/noto-sans-sc/index.css', import.meta.url), 'utf8');
  assert.match(entry, /import '@fontsource-variable\/noto-sans-sc'/);
  assert.match(build, /noto-sans-sc\/LICENSE/);
  assert.match(build, /noto-sans-sc\.LICENSE/);
  assert.match(fonts, /unicode-range:/);
  assert.match(fonts, /font-weight: 100 900/);
  assert.match(fonts, /font-display: swap/);
  assert.doesNotMatch(fonts, /https?:\/\//);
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

test('all action and file SVG icon subpaths start inside the 24x24 viewBox', () => {
  const actions = ['folder', 'browse', 'library', 'search', 'preferences', 'close', 'previous', 'next', 'prevTrack', 'nextTrack',
    'audio', 'audioTrack', 'captions', 'addCaptions', 'compatible', 'settings', 'studio', 'play', 'download', 'delete', 'pause', 'resume', 'retry', 'plus',
    'pip', 'camera', 'help', 'sparkles', 'globe', 'picture', 'bookmark', 'rotate', 'loop',
    'back', 'up', 'priority', 'sortAsc', 'sortDesc', 'moveFolder', 'checklist', 'check', 'external', 'film', 'tv', 'music', 'star', 'activity',
    'copy', 'airplay', 'skipForward', 'eye', 'sun', 'moon'];
  const files = ['folder', 'movie.mkv', 'song.flac', 'cover.jpg', 'pack.zip', 'sub.srt', 'item.torrent', 'readme.txt', 'data.bin'];
  const markups = [
    ...actions.map(name => [name, renderToStaticMarkup(actionIcon(name))]),
    ...files.map(name => [name, renderToStaticMarkup(fileIcon(name, name === 'folder'))]),
    ['folder-open', renderToStaticMarkup(fileIcon('folder', true, true))],
  ];
  for (const [name, svg] of markups) {
    const subpaths = [...svg.matchAll(/<path d="([^"]+)"/g)].map(match => match[1]);
    assert.ok(subpaths.length > 0, `Missing paths for ${name}`);
    for (const path of subpaths) {
      const start = path.match(/^[Mm]\s*(-?\d+(?:\.\d+)?)[ ,](-?\d+(?:\.\d+)?)/);
      assert.ok(start, `Unparseable path start in ${name}: ${path}`);
      const x = Number(start[1]), y = Number(start[2]);
      assert.ok(x >= 0 && x <= 24 && y >= 0 && y <= 24, `Out-of-bounds subpath start (${x}, ${y}) in ${name}: ${path}`);
    }
  }
});

test('Web UI components never invoke browser-native prompt, alert, or confirm dialogs (#54, #60)', async () => {
  const dir = new URL('../../web/src/', import.meta.url);
  const files = (await readdir(dir)).filter(f => /\.(ts|tsx)$/.test(f));
  for (const file of files) {
    const raw = await readFile(new URL(file, dir), 'utf8');
    // Strip the user-copied external browser bookmarklet string literal.
    const sanitized = raw.replace(/`javascript:\(function\(\)\{[\s\S]*?\}\)\(\);`/g, '""');
    assert.doesNotMatch(sanitized, /\bwindow\.(?:prompt|confirm|alert)\s*\(/, `Native browser dialog used in ${file}`);
  }
});

test('responsive width breakpoints in app.css follow the canonical scale (#56, #60)', async () => {
  const css = await readFile(new URL('../../web/src/app.css', import.meta.url), 'utf8');
  const allowed = new Set(['1024px', '901px', '900px', '700px', '460px']);
  for (const [, width] of css.matchAll(/@media\s*\((?:max|min)-width:\s*(\d+px)\)/g)) {
    assert.ok(allowed.has(width), `Non-canonical responsive width breakpoint in app.css: ${width}`);
  }
});

test('React TSX close and dismiss buttons use SVG icons instead of raw × text (#55, #60)', async () => {
  const dir = new URL('../../web/src/', import.meta.url);
  const files = (await readdir(dir)).filter(f => f.endsWith('.tsx'));
  for (const file of files) {
    const src = await readFile(new URL(file, dir), 'utf8');
    assert.doesNotMatch(src, /<button\b[^>]*>\s*×\s*<\/button>/, `Raw × close button found in ${file}`);
  }
});

test('Web tokens.css and Flutter theme.dart maintain cross-platform color & radius parity (#58, #59)', async () => {
  const tokens = await readFile(new URL('../../web/src/tokens.css', import.meta.url), 'utf8');
  const flutterTheme = await readFile(new URL('../../mobile/lib/app/theme.dart', import.meta.url), 'utf8');
  assert.match(tokens, /:root\[data-theme="light"\]/);
  assert.match(tokens, /--accent:\s*#e50914/i);
  assert.match(flutterTheme, /accent\s*=\s*Color\(0xFFE50914\)/);
  assert.match(flutterTheme, /darkBg\s*=\s*Color\(0xFF0B0B0D\)/);
  assert.match(flutterTheme, /darkSurface\s*=\s*Color\(0xFF17171B\)/);
  assert.match(flutterTheme, /panel\s*=\s*12\.0/);
});

