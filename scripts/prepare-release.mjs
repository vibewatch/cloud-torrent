#!/usr/bin/env node
import { execFileSync } from 'node:child_process';
import { readFile, writeFile } from 'node:fs/promises';
import { resolve } from 'node:path';

function option(name) {
  const index = process.argv.indexOf(name);
  return index >= 0 ? process.argv[index + 1] : '';
}

const version = (option('--version') || '').replace(/^v/, '');
const root = resolve(option('--root') || process.cwd());
const range = option('--range');
const suppliedNotes = option('--notes');
if (!/^0\.1\.(0|[1-9][0-9]*)$/.test(version)) {
  console.error('Usage: node scripts/prepare-release.mjs --version 0.1.N [--range v0.1.N..SHA] [--notes text] [--root path]');
  process.exit(1);
}

const mainPath = resolve(root, 'cmd/cloud-torrent/main.go');
const mobilePath = resolve(root, 'mobile/pubspec.yaml');
const composePath = resolve(root, 'deploy/docker-compose.yml');
const changelogPath = resolve(root, 'CHANGELOG.md');
const [mainSource, mobileSource, composeSource, changelog] = await Promise.all(
  [mainPath, mobilePath, composePath, changelogPath].map(path => readFile(path, 'utf8')),
);

const currentMatch = mainSource.match(/^var version = "([^"]+)"/m);
if (!currentMatch) throw new Error(`Cannot find application version in ${mainPath}`);
const currentVersion = currentMatch[1];
const currentParts = currentVersion.split('.').map(Number);
const nextParts = version.split('.').map(Number);
if (nextParts[2] <= currentParts[2]) {
  throw new Error(`Release ${version} does not advance current version ${currentVersion}`);
}

const mobileMatch = mobileSource.match(/^version:\s*(\S+)\+([0-9]+)$/m);
if (!mobileMatch) throw new Error(`Cannot find Flutter version in ${mobilePath}`);
const mobileBuild = Number(mobileMatch[2]) + 1;

if (changelog.includes(`## [${version}]`)) {
  throw new Error(`CHANGELOG.md already contains ${version}`);
}
const notes = suppliedNotes || (range
  ? execFileSync('git', ['log', '--no-merges', '--pretty=format:- %s (`%h`)', range], { cwd: root, encoding: 'utf8' }).trim()
  : '');
const today = new Date().toISOString().slice(0, 10);
const releaseSection = `## [${version}] — Automated Release (${today})\n\n${notes || '- Maintenance release'}\n\n---\n\n`;
const changelogMarker = '---\n\n## ';
if (!changelog.includes(changelogMarker)) throw new Error('Cannot locate first CHANGELOG.md release section');

await Promise.all([
  writeFile(mainPath, mainSource.replace(/^var version = "[^"]+"/m, `var version = "${version}"`)),
  writeFile(mobilePath, mobileSource.replace(/^version:\s*\S+\+[0-9]+$/m, `version: ${version}+${mobileBuild}`)),
  writeFile(composePath, composeSource.replace(
    /image: ghcr\.io\/vibewatch\/cloud-torrent:\S+/,
    `image: ghcr.io/vibewatch/cloud-torrent:${version}`,
  )),
  writeFile(changelogPath, changelog.replace(changelogMarker, `---\n\n${releaseSection}## `)),
]);

console.log(JSON.stringify({ currentVersion, version, tag: `v${version}`, mobileBuild, notes: Boolean(notes) }));
