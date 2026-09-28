import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { mediaSettings, sameMediaSettings, MediaDirectorySettings } from '../../web/src/media-settings.tsx';

test('old configurations display empty media storage without mutating or adding fields', () => {
  const old = { DownloadDirectory: './downloads' };
  const value = mediaSettings(old);
  assert.deepEqual(value, { MediaDirectories: [], DefaultMediaDirectory: '' });
  assert.ok(sameMediaSettings(old, value));
  assert.deepEqual(old, { DownloadDirectory: './downloads' });
  const legacy = { MediaDirectories: null };
  assert.ok(sameMediaSettings(legacy, value));
  assert.deepEqual(legacy, { MediaDirectories: null });
});

test('media storage drafts are independent and compare names, paths and explicit default', () => {
  const config = { MediaDirectories: [{ Name: 'Films', Path: '/media/films' }, { Name: 'TV', Path: '/media/tv' }], DefaultMediaDirectory: '/media/tv' };
  const draft = mediaSettings(config);
  assert.ok(sameMediaSettings(config, draft));
  draft.MediaDirectories[0].Name = 'Movies';
  assert.equal(config.MediaDirectories[0].Name, 'Films');
  assert.equal(sameMediaSettings(config, draft), false);
  assert.equal(sameMediaSettings(config, { ...config, DefaultMediaDirectory: '/media/films' }), false);
  assert.equal(sameMediaSettings(config, { ...config, MediaDirectories: config.MediaDirectories.slice(1) }), false);
});

test('media storage controls require an explicit destination without choosing the first row', () => {
  const config = { MediaDirectories: [{ Name: 'Films', Path: '/media/films' }, { Name: 'TV', Path: '/media/tv' }] };
  const render = value => renderToStaticMarkup(createElement(MediaDirectorySettings, { value: mediaSettings(value), onChange: () => {} }));
  assert.doesNotMatch(render(config), /checked=""/);
  const html = render({ ...config, DefaultMediaDirectory: '/media/tv' });
  assert.equal([...html.matchAll(/checked=""/g)].length, 1);
  assert.match(html, /Default import destination: TV/);
  assert.match(html, /Remove location Films/);
  assert.doesNotMatch(html, /<dialog/);
});
