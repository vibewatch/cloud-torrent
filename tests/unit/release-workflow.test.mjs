import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, readFile, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { execFileSync } from 'node:child_process';

test('release workflow is driven by successful merged PRs and uses dev as integration branch', async () => {
  const [ci, release, dependabot] = await Promise.all([
    readFile('.github/workflows/ci.yml', 'utf8'),
    readFile('.github/workflows/release.yml', 'utf8'),
    readFile('.github/dependabot.yml', 'utf8'),
  ]);

  assert.match(ci, /push:\s*\n\s+branches: \[main, dev\]/);
  assert.match(ci, /sync-dev-release-pr/);
  assert.match(ci, /gh pr create --base main --head dev/);
  for (const job of ['web-unit-and-assets', 'go-test', 'web-e2e', 'integration', 'build_docker']) {
    assert.match(ci, new RegExp(`  ${job}:\\\\n(?:    .*\\\\n)*?    if: github\\\\.event_name != 'push' \\\\|\\\\| github\\\\.ref != 'refs/heads/dev'`));
  }
  assert.match(release, /workflows: \["CI"\]/);
  assert.match(release, /commits\/\$\{TESTED_SHA\}\/pulls/);
  assert.match(release, /merged_at != null/);
  assert.match(release, /RANGE="\$\{TESTED_SHA\}\^\.\.\$\{TESTED_SHA\}"/);
  assert.match(release, /git push origin HEAD:main "\$\{NEXT_TAG\}"/);
  assert.match(release, /\^chore\\\(release\\\):\\ v0\\\.1\\\.\[0-9\]\+\$/);
  assert.equal((dependabot.match(/target-branch: "dev"/g) || []).length, 5);
});

test('release targets and package names are intentionally compact and consistent', async () => {
  const [goreleaser, mobile] = await Promise.all([
    readFile('.goreleaser.yml', 'utf8'),
    readFile('.github/workflows/mobile.yml', 'utf8'),
  ]);

  assert.match(goreleaser, /goarch:\n\s+- amd64\n\s+- arm64/);
  assert.doesNotMatch(goreleaser, /nfpms:|goarm:|['"]386['"]/);
  assert.match(goreleaser, /name_template: "\{\{ \.ProjectName \}\}_\{\{ \.Version \}\}_\{\{ \.Os \}\}_\{\{ \.Arch \}\}"/);
  assert.match(goreleaser, /name_template: SHA256SUMS-desktop\.txt/);
  assert.match(mobile, /cloud-torrent_\$\{RELEASE_VERSION\}_android_arm64-v8a\.apk/);
  assert.match(mobile, /cloud-torrent_\$\{RELEASE_VERSION\}_android_universal\.apk/);
  assert.match(mobile, /cloud-torrent_\$\{RELEASE_VERSION\}_ios_unsigned\.ipa/);
  assert.doesNotMatch(mobile, /dist\/android\/\*\.apk/);
});

test('release preparation synchronizes all persisted version fields', async () => {
  const root = await mkdtemp(join(tmpdir(), 'cloud-torrent-release-'));
  await mkdir(join(root, 'cmd/cloud-torrent'), { recursive: true });
  await mkdir(join(root, 'mobile'), { recursive: true });
  await mkdir(join(root, 'deploy'), { recursive: true });
  await Promise.all([
    writeFile(join(root, 'cmd/cloud-torrent/main.go'), 'package main\n\nvar version = "0.1.124"\n'),
    writeFile(join(root, 'mobile/pubspec.yaml'), 'name: test\nversion: 1.0.0+1\n'),
    writeFile(join(root, 'deploy/docker-compose.yml'), 'services:\n  cloud-torrent:\n    image: ghcr.io/vibewatch/cloud-torrent:0.1.124\n'),
    writeFile(join(root, 'CHANGELOG.md'), '# Changelog\n\n---\n\n## [0.1.124] — Previous\n\n- Previous\n'),
  ]);

  execFileSync(process.execPath, [
    'scripts/prepare-release.mjs',
    '--version', '0.1.125',
    '--root', root,
    '--notes', '- Test release',
  ]);

  const [main, mobile, compose, changelog] = await Promise.all([
    readFile(join(root, 'cmd/cloud-torrent/main.go'), 'utf8'),
    readFile(join(root, 'mobile/pubspec.yaml'), 'utf8'),
    readFile(join(root, 'deploy/docker-compose.yml'), 'utf8'),
    readFile(join(root, 'CHANGELOG.md'), 'utf8'),
  ]);
  assert.match(main, /var version = "0\.1\.125"/);
  assert.match(mobile, /version: 0\.1\.125\+2/);
  assert.match(compose, /cloud-torrent:0\.1\.125/);
  assert.match(changelog, /## \[0\.1\.125\] — Automated Release.*\n\n- Test release/s);
});
