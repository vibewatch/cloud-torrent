import { test } from 'node:test';
import assert from 'node:assert/strict';
import { chmod, mkdtemp, mkdir, readFile, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { execFileSync, spawnSync } from 'node:child_process';
import { classifyChanges } from '../../scripts/ci-changes.mjs';

test('release workflow is driven by successful merged PRs and uses dev as integration branch', async () => {
  const [ci, release, dependabot] = await Promise.all([
    readFile('.github/workflows/ci.yml', 'utf8'),
    readFile('.github/workflows/release.yml', 'utf8'),
    readFile('.github/dependabot.yml', 'utf8'),
  ]);

  assert.match(ci, /push:\s*\n\s+branches: \[main, dev\]/);
  assert.match(ci, /sync-dev-release-pr/);
  assert.match(ci, /gh pr create --base main --head dev/);
  assert.match(ci, /needs\.changes\.outputs\.web == 'true'/);
  assert.match(ci, /needs\.changes\.outputs\.go == 'true'/);
  assert.match(ci, /name: CI gate/);
  assert.match(ci, /--shard="\$SHARD\/2"/);
  assert.match(ci, /needs: release_draft/);
  assert.match(ci, /needs: \[release_draft, release_binaries, release_mobile, build_docker\]/);
  assert.match(ci, /gh release edit "\$RELEASE_TAG" --repo "\$GITHUB_REPOSITORY" --draft=false/);
  assert.match(release, /workflows: \["CI"\]/);
  assert.match(release, /commits\/\$\{TESTED_SHA\}\/pulls/);
  assert.match(release, /merged_at != null/);
  assert.match(release, /RANGE="\$\{TESTED_SHA\}\^\.\.\$\{TESTED_SHA\}"/);
  assert.match(release, /git push origin HEAD:main/);
  assert.match(release, /gh workflow run ci\.yml --ref "\$\{NEXT_TAG\}"/);
  assert.match(release, /gh pr merge --auto --merge "release\/sync-\$\{NEXT_TAG\}"/);
  assert.match(release, /REMOTE_SYNC=.*git ls-remote/);
  assert.match(release, /actions\/runs\/\$\{run\}\/approve/);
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
  assert.match(goreleaser, /release:\n  disable: true/);
  assert.match(mobile, /cloud-torrent_\$\{RELEASE_VERSION\}_android_arm64-v8a\.apk/);
  assert.match(mobile, /cloud-torrent_\$\{RELEASE_VERSION\}_android_universal\.apk/);
  assert.match(mobile, /cloud-torrent_\$\{RELEASE_VERSION\}_ios_unsigned\.ipa/);
  assert.doesNotMatch(mobile, /dist\/android\/\*\.apk/);
  assert.match(mobile, /--split-per-abi --target-platform android-arm64/);
});

test('CI selects changed layers and always runs full checks on main and tags', () => {
  assert.deepEqual(classifyChanges(['docs/guide/getting-started.md']), { web: true, go: false, e2e: false, integration: false, docker: false });
  assert.deepEqual(classifyChanges(['internal/server/search_health.go']), { web: false, go: true, e2e: false, integration: true, docker: true });
  assert.deepEqual(classifyChanges(['web/src/app.tsx']), { web: true, go: false, e2e: true, integration: false, docker: false });
  assert.deepEqual(classifyChanges(['mobile/lib/main.dart']), { web: false, go: false, e2e: false, integration: false, docker: false });
  assert.deepEqual(classifyChanges(['package-lock.json']), { web: true, go: true, e2e: true, integration: true, docker: true });
  assert.deepEqual(classifyChanges([], true), { web: true, go: true, e2e: true, integration: true, docker: true });
});

test('fleet rolls back earlier successful nodes when a later node fails', async () => {
  const root = await mkdtemp(join(tmpdir(), 'cloud-torrent-fleet-'));
  const binary = join(root, 'cloud-torrent');
  const inventory = join(root, 'fleet.conf');
  const log = join(root, 'calls.log');
  await writeFile(binary, '#!/usr/bin/env bash\necho 0.1.125\n');
  await chmod(binary, 0o755);
  await writeFile(inventory, 'first|ssh|first@example.test|22|/tmp/test-key\nsecond|ssh|second@example.test|22|/tmp/test-key\n');
  await writeFile(join(root, 'scp'), '#!/usr/bin/env bash\nexit 0\n');
  await chmod(join(root, 'scp'), 0o755);
  await writeFile(join(root, 'ssh'), `#!/usr/bin/env bash
for arg in "$@"; do
  case "$arg" in
    first@example.test) node=first ;;
    second@example.test) node=second ;;
  esac
done
cmd="$*"
if [[ "$cmd" == *"bash -s 30"* ]]; then
  echo "deploy:$node" >> "$CALL_LOG"
  [[ "$node" != "second" ]]
else
  echo "rollback:$node" >> "$CALL_LOG"
fi
`);
  await chmod(join(root, 'ssh'), 0o755);
  const result = spawnSync('bash', ['scripts/deploy-fleet.sh', '--binary', binary, '--inventory', inventory], {
    env: { ...process.env, PATH: `${root}:${process.env.PATH}`, CALL_LOG: log },
    encoding: 'utf8',
  });
  assert.equal(result.status, 1);
  assert.equal(await readFile(log, 'utf8'), 'deploy:first\ndeploy:second\nrollback:first\n');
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
