#!/usr/bin/env node
// Extracts the curated release notes section for a given version tag (e.g. v0.1.123)
// from CHANGELOG.md so GitHub Releases ship human-curated notes instead of raw commits.
import { readFile, writeFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const args = process.argv.slice(2);
let tag = '';
let outPath = '';
for (let i = 0; i < args.length; i++) {
  if (args[i] === '--out' && args[i + 1]) {
    outPath = args[++i];
  } else if (!tag) {
    tag = args[i];
  }
}

const version = tag.trim().replace(/^v/i, '');
if (!/^\d+\.\d+\.\d+([-.][0-9A-Za-z.]+)?$/.test(version)) {
  console.error(`Usage: node scripts/extract-changelog.mjs <vX.Y.Z> [--out path]`);
  process.exit(1);
}

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const raw = await readFile(resolve(root, 'CHANGELOG.md'), 'utf8');
const lines = raw.split(/\r?\n/);
const headerPrefix = `## [${version}]`;
const startIdx = lines.findIndex(line => line.startsWith(headerPrefix));
if (startIdx < 0) {
  console.error(`CHANGELOG.md does not contain a section starting with "${headerPrefix}"`);
  process.exit(1);
}

let endIdx = lines.length;
for (let i = startIdx + 1; i < lines.length; i++) {
  if (lines[i].startsWith('## [') || lines[i].trim() === '---') {
    endIdx = i;
    break;
  }
}

const section = lines.slice(startIdx, endIdx).join('\n').trim() + '\n';
if (outPath) {
  await writeFile(outPath, section, 'utf8');
} else {
  process.stdout.write(section);
}
