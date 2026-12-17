#!/usr/bin/env node
import { execFileSync } from 'node:child_process';
import { appendFileSync } from 'node:fs';

export const ciLayers = ['web', 'go', 'e2e', 'integration', 'docker'];

export function classifyChanges(files, full = false) {
  const result = Object.fromEntries(ciLayers.map(layer => [layer, full || !files.length]));
  for (const path of files) {
    if (/^(\.github\/workflows\/|Dockerfile|\.dockerignore|deploy\/|scripts\/ci-changes\.mjs|go\.mod|go\.sum|package\.json|package-lock\.json)/.test(path)) {
      for (const layer of ciLayers) result[layer] = true;
    } else if (/^(cmd\/|internal\/|third_party\/|scripts\/test-integration\.mjs)/.test(path)) {
      for (const layer of ['go', 'integration', 'docker']) result[layer] = true;
    } else if (/^tests\/unit\//.test(path)) {
      result.web = true;
    } else if (/^(web\/|tests\/e2e\/)/.test(path)) {
      for (const layer of ['web', 'e2e']) result[layer] = true;
      if (/^web\/assets\//.test(path)) result.docker = true;
    } else if (/^docs\/|\.md$/.test(path)) {
      result.web = true;
    } else if (/^mobile\//.test(path)) {
      continue;
    } else {
      for (const layer of ciLayers) result[layer] = true;
    }
  }
  return result;
}

if (process.argv[1] && import.meta.url === new URL(process.argv[1], 'file://').href) {
  const event = process.env.GITHUB_EVENT_NAME || '';
  const ref = process.env.GITHUB_REF || '';
  const base = process.env.BASE_SHA || '';
  const before = process.env.PUSH_BEFORE || '';
  const full = event === 'workflow_dispatch' || ref === 'refs/heads/main' || ref.startsWith('refs/tags/v') ||
    process.env.PR_BASE_REF === 'main';
  let files = [];
  if (!full) {
    let diffBase = base || (before && !/^0+$/.test(before) ? before : '');
    if (!diffBase) {
      try { diffBase = execFileSync('git', ['rev-parse', 'HEAD~1'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim(); } catch {}
    }
    if (diffBase) {
      try { files = execFileSync('git', ['diff', '--name-only', `${diffBase}...HEAD`], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim().split('\n').filter(Boolean); } catch {}
    }
  }
  const selected = classifyChanges(files, full);
  const lines = Object.entries(selected).map(([key, value]) => `${key}=${value}`).join('\n') + '\n';
  if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, lines);
  process.stdout.write(lines);
}
