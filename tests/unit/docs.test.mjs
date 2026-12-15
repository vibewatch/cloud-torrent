import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..');
const docsRoot = join(repoRoot, 'docs');

function walkMarkdown(dir) {
  const out = [];
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry);
    const st = statSync(full);
    if (st.isDirectory()) out.push(...walkMarkdown(full));
    else if (entry.endsWith('.md')) out.push(full);
  }
  return out.sort();
}

test('docs/ maintains strict 1:1 English and Simplified Chinese (.zh-CN.md) parity', () => {
  const files = walkMarkdown(docsRoot);
  const missing = [];
  for (const file of files) {
    if (file.endsWith('.zh-CN.md')) {
      const en = file.slice(0, -'.zh-CN.md'.length) + '.md';
      if (!existsSync(en)) missing.push(`Missing English twin for ${file.slice(repoRoot.length + 1)}`);
    } else {
      const zh = file.slice(0, -'.md'.length) + '.zh-CN.md';
      if (!existsSync(zh)) missing.push(`Missing zh-CN twin for ${file.slice(repoRoot.length + 1)}`);
    }
  }
  assert.deepEqual(missing, [], `Bilingual doc parity violations:\n${missing.join('\n')}`);
});

test('all relative markdown links and image references resolve to existing files', () => {
  const roots = [
    join(repoRoot, 'README.md'),
    join(repoRoot, 'README.zh-CN.md'),
    join(repoRoot, 'CONTRIBUTING.md'),
    join(repoRoot, 'CONTRIBUTING.zh-CN.md'),
    ...walkMarkdown(docsRoot),
  ];
  const broken = [];
  const linkRe = /!?\[[^\]]*\]\(([^)]+)\)/g;
  for (const file of roots) {
    const content = readFileSync(file, 'utf8')
      .replace(/```[\s\S]*?```/g, '') // strip fenced code blocks
      .replace(/`[^`]*`/g, '');       // strip inline code
    for (const match of content.matchAll(linkRe)) {
      const rawTarget = match[1].trim().split(/\s+/)[0];
      if (!rawTarget || rawTarget.startsWith('#') || /^(?:https?:|mailto:|tel:|data:)/i.test(rawTarget)) continue;
      const cleanPath = rawTarget.split('#')[0].split('?')[0];
      if (!cleanPath) continue;
      const resolved = resolve(dirname(file), cleanPath);
      if (!existsSync(resolved)) {
        broken.push(`${file.slice(repoRoot.length + 1)} -> ${rawTarget}`);
      }
    }
  }
  assert.deepEqual(broken, [], `Broken documentation links:\n${broken.join('\n')}`);
});

test('API reference documents key production observability and download endpoints in EN and zh-CN', () => {
  const required = [
    '/healthz',
    '/readyz',
    '/metrics',
    '/api/diagnostics',
    '/api/telemetry',
    '/api/telemetry/summary',
    '/api/library/move',
    '/api/torrents/{hash}/prioritize',
  ];
  for (const rel of ['docs/architecture/api.md', 'docs/architecture/api.zh-CN.md']) {
    const text = readFileSync(join(repoRoot, rel), 'utf8');
    for (const ep of required) {
      assert.ok(text.includes(ep), `${rel} is missing endpoint documentation for ${ep}`);
    }
  }
});
