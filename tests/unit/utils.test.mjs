import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bytes, canSeedTransfer, clamp, computeAutoSubtitleBottom, computeAutoSubtitleLayout, computeSubtitleFontPx, decodeSubtitleBuffer, fileURL, fileReadiness, fileComplete, isDirectHTTPSourceUrl, isMedia, isTopAlignedCue, fileKind, mediaStreamLabel, parseWebVttCues, protocolBadgeLabel, seekStep, srtToVtt, assToVtt, subtitleFontProfile, subtitleLanguagePriority, subtitleTrackSortWeight, timeLabel, torrentStatus, torrentStatusCode, etaLabel, videoResolutionLabel } from '../../web/src/utils.ts';
import { cleanReleaseTitleHint } from '../../web/src/MediaMetadataMatcher.tsx';
import { DEFAULT_SHADER_PARAMS, inspectHardwareVideoFrame, needsShaderPass } from '../../web/src/gpu-renderer.ts';
import { getBrowserMediaCapabilities, probeBrowserMediaCapabilities } from '../../web/src/codec-capabilities.ts';

const fileReady = (path, torrents, fallback = true) => fileReadiness(torrents).get(path) ?? fallback;

test('seek steps scale with duration, round to five seconds and stay bounded', () => {
  for (const [duration, expected] of [
    [undefined, 5], [NaN, 5], [Infinity, 5], [-1, 5], [0, 5], [60, 5],
    [1499, 5], [1500, 10], [1800, 10], [3600, 20], [5400, 25], [7200, 35],
    [10800, 55], [11500, 60], [86400, 60],
  ]) assert.equal(seekStep(duration), expected, `duration ${duration}`);
});

test('byte formatting and progress are bounded', () => {
  assert.equal(bytes(1024), '1.0 KB');
  assert.equal(bytes(-1), '0 B');
  assert.equal(bytes(1024 ** 4), '1.0 TB');
  assert.equal(clamp(Infinity), 100);
  assert.equal(clamp(-20), 0);
  assert.equal(clamp('bad'), 0);
});
test('file URLs encode each segment without treating names as URLs', () => {
  assert.equal(fileURL('My album/a #1?&%.mp3'), '/download/My%20album/a%20%231%3F%26%25.mp3');
  assert.equal(fileURL(''), '/download/');
});
test('readiness tracks torrent files', () => {
  assert.equal(fileReady('album/a.mp3', { x: { Files: [{ Path: 'album/a.mp3', Percent: 99 }] } }), false);
  assert.equal(fileReady('album/a.mp3', { x: { Files: [{ Path: 'album/a.mp3', Ready: true }] } }), true);
  assert.equal(fileReady('album/a.mp3', { x: { Files: [{ Path: 'album/a.mp3' }] } }), false);
  assert.equal(fileReady('other.mp3', {}), true);
});
test('common audio and video formats are playable candidates, not documents', () => {
  for (const path of ['movie.MKV', 'music.flac', 'voice.opus', 'film.m4v', 'song.mp3', 'audio.m4b', 'audio.mka', 'audio.weba', 'audio.aif', 'audio.aifc', 'audio.mp2', 'audio.amr', 'audio.ape', 'audio.ac3', 'video.vob', 'video.3g2']) assert.equal(isMedia(path), true);
  assert.equal(isMedia('notes.pdf'), false);
});
test('file icons classify every supported media extension consistently', () => {
  for (const name of ['video.M2TS', 'video.ogv', 'video.3gp', 'video.vob']) assert.equal(fileKind(name), 'video');
  for (const name of ['audio.mka', 'audio.aiff', 'audio.m4b', 'audio.ac3']) assert.equal(fileKind(name), 'audio');
  assert.equal(fileKind('photo.AVIF'), 'image');
  assert.equal(fileKind('report.PDF'), 'document');
  assert.equal(fileKind('captions.srt'), 'subtitle');
  assert.equal(fileKind('ubuntu.torrent'), 'torrent');
  assert.equal(fileKind('backup.tar.gz'), 'archive');
  assert.equal(fileKind('folder.mp4/README'), 'file');
});
test('file readiness requires verified completion, not received bytes or percentages', () => {
  assert.equal(fileComplete({ Size: 1000, Downloaded: 999, Percent: 100, Ready: false }), false);
  assert.equal(fileComplete({ Size: 1000, Downloaded: 1000, Percent: 100, Ready: false }), false);
  assert.equal(fileComplete({ Size: 1000, Downloaded: 1000, Ready: true }), true);
  assert.equal(fileComplete({ Size: 0, Downloaded: 0, Ready: true }), true);
  assert.equal(fileComplete({ Size: 1000, Percent: 100 }), false);
  assert.equal(fileReady('movie.mkv', { x: { Files: [{ Path: 'movie.mkv', Size: 1000, Downloaded: 999, Percent: 100 }] } }), false);
});
test('SRT conversion preserves caption text and normalizes timestamp punctuation', () => {
  assert.equal(srtToVtt('\uFEFF1\r\n00:00:01,200 --> 00:00:02,500\r\nHello, world\r\n'), 'WEBVTT\n\n1\n00:00:01.200 --> 00:00:02.500\nHello, world\n');
  assert.equal(
    srtToVtt('1\n0:01:02,345 --> 0:01:04,678\nLiteral 12:34:56,789 in dialogue stays untouched\n'),
    'WEBVTT\n\n1\n00:01:02.345 --> 00:01:04.678\nLiteral 12:34:56,789 in dialogue stays untouched\n',
  );
  assert.equal(srtToVtt('WEBVTT\n\n'), 'WEBVTT\n\n');
  assert.equal(
    srtToVtt('\r\n  WEBVTT\r\n\r\n1\r\n00:00:01,250 --> 00:00:03,500\r\nMislabeled VTT comma cue\r\n'),
    'WEBVTT\n\n1\n00:00:01.250 --> 00:00:03.500\nMislabeled VTT comma cue\n',
  );
  assert.equal(
    assToVtt('\n  WEBVTT\n\n00:00:02,100 --> 00:00:04,200\nAlready VTT passed through ASS helper\n'),
    'WEBVTT\n\n00:00:02.100 --> 00:00:04.200\nAlready VTT passed through ASS helper\n',
  );
  assert.equal(timeLabel(3723), '1:02:03');
});
test('ASS/SSA conversion strips style overrides, sorts out-of-order layers chronologically, and skips zero-length cues', () => {
  const ass = `[Script Info]\r\nTitle: Demo\r\n\r\n[Events]\r\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\r\nDialogue: 1,0:00:05.00,0:00:07.00,EN,,0,0,0,,Later layer line\r\nDialogue: 0,0:00:04.00,0:00:04.00,Zero,,0,0,0,,Skipped zero-length cue\r\nDialogue: 0,0:00:01.50,0:00:04.25,Default,,0,0,0,,{\\an8\\b1}第一行字幕\\N{\\i1}Second line, with comma{\\i0}\r\n`;
  assert.equal(assToVtt(ass), 'WEBVTT\n\n00:00:01.500 --> 00:00:04.250 line:8%\n<b>第一行字幕</b>\n<i><b>Second line, with comma</b></i>\n\n00:00:05.000 --> 00:00:07.000\nLater layer line\n');
  assert.equal(subtitleLanguagePriority('chs'), 0);
  assert.equal(subtitleLanguagePriority('简繁双语'), 0);
  assert.equal(subtitleLanguagePriority('eng'), 1);
  assert.equal(subtitleLanguagePriority('fra'), 2);
});
test('media stream labels replace technical language and codec codes and show channel layouts', () => {
  assert.equal(mediaStreamLabel({ index: 1, language: 'fra', codec: 'pcm_s16le' }), 'French · PCM');
  assert.equal(mediaStreamLabel({ index: 2, language: 'eng', codec: 'subrip' }), 'English · SRT');
  assert.equal(mediaStreamLabel({ index: 0, language: 'und', codec: 'aac' }), 'Track 1 · AAC');
  assert.equal(mediaStreamLabel({ index: 3, title: 'Director commentary', codec: 'ac3' }), 'Director commentary · Dolby Digital');
  assert.equal(mediaStreamLabel({ index: 1, language: 'eng', codec: 'truehd', channels: 8, channelLayout: '7.1' }), 'English · Dolby TrueHD · 7.1');
  assert.equal(mediaStreamLabel({ index: 2, language: 'chi', title: '国语配音', codec: 'eac3', channels: 6 }), 'Chinese (国语配音) · Dolby Digital Plus · 5.1');
  assert.equal(mediaStreamLabel({ index: 4, language: 'chs', codec: 'ass', forced: true }), 'Simplified Chinese · ASS · Forced');
  const displayNames = Intl.DisplayNames;
  try {
    Intl.DisplayNames = undefined;
    assert.equal(mediaStreamLabel({ index: 1, language: 'fra', codec: 'aac' }), 'FRA · AAC');
  } finally {
    Intl.DisplayNames = displayNames;
  }
});
test('video resolution labels classify cropped widescreen, 4:3, and portrait dimensions accurately', () => {
  for (const [w, h, expected] of [
    [3840, 2160, '4K'],
    [3840, 1600, '4K'],
    [2160, 3840, '4K'],
    [2560, 1440, '1440p'],
    [2560, 1080, '1440p'],
    [1920, 1080, '1080p'],
    [1920, 800, '1080p'],
    [1920, 804, '1080p'],
    [1440, 1080, '1080p'],
    [1080, 1920, '1080p'],
    [1280, 720, '720p'],
    [1280, 536, '720p'],
    [960, 720, '720p'],
    [720, 1280, '720p'],
    [854, 480, ''],
    [0, 1080, '1080p'],
    [0, 720, '720p'],
    [0, 480, ''],
    [0, 0, ''],
  ]) {
    assert.equal(videoResolutionLabel(w, h), expected, `${w}x${h}`);
  }
});
test('auto subtitle positioning seats captions inside letterbox bars in fullscreen without blocking video', () => {
  // 1920x800 CinemaScope in 1920x1080 fullscreen -> 140px bottom bar; 2-line caption (~94px)
  // must sit 100% inside the bottom black bar (visual top < 140px) instead of overlapping the active picture.
  // 1920x800 cropped cinema, 1920x1080 hard-matted cinema, 1920x1038 1.85:1, and 1920x1080 16:9
  // in the same 1920x1080 stage must all share the exact same font size and vertical anchor (zero movie-to-movie jump).
  const fsCinema = computeAutoSubtitleLayout({
    containerWidth: 1920,
    containerHeight: 1080,
    videoWidth: 1920,
    videoHeight: 800,
    aspectMode: 'contain',
    isFullscreen: true,
    fontSize: 'normal',
  });
  const fs185 = computeAutoSubtitleLayout({
    containerWidth: 1920,
    containerHeight: 1080,
    videoWidth: 1920,
    videoHeight: 1038,
    aspectMode: 'contain',
    isFullscreen: true,
    fontSize: 'normal',
  });
  const fs169 = computeAutoSubtitleLayout({
    containerWidth: 1920,
    containerHeight: 1080,
    videoWidth: 1920,
    videoHeight: 1080,
    aspectMode: 'contain',
    isFullscreen: true,
    fontSize: 'normal',
  });
  assert.equal(fsCinema.letterboxBottom, 140);
  assert.equal(fs169.letterboxBottom, 0);
  assert.equal(fsCinema.idleBottom, fs169.idleBottom, 'cropped 2.39:1 and 16:9 / hard-matted 2.39:1 must share identical idleBottom');
  assert.equal(fs185.idleBottom, fs169.idleBottom, '1.85:1 and 16:9 must share identical idleBottom without cliff jumps');
  assert.equal(fsCinema.fontPx, fs169.fontPx, 'font size must be identical across aspect ratios in same stage');
  assert.ok(fsCinema.idleBottom >= 24 && fsCinema.idleBottom <= 42, `expected consistent 1080p lower anchor, got ${fsCinema.idleBottom}`);
  assert.ok(fsCinema.idleBottom + Math.round(fsCinema.fontPx * 2.6) <= 140, '2-line caption stays cleanly inside 140px bottom black bar at 1080p');
  assert.ok(fsCinema.controlsBottom >= 84 && fsCinema.controls2Bottom >= 128);
  assert.ok(fsCinema.topSafeControls >= 76 && fsCinema.topSafe < fsCinema.topSafeControls);
  assert.equal(fsCinema.inlineSafe, 0);

  // 1920x1080 16:9 on 1920x1200 (16:10 monitor) -> same 16:9 reference height, clean bottom bar anchor
  const fs1610 = computeAutoSubtitleLayout({
    containerWidth: 1920,
    containerHeight: 1200,
    videoWidth: 1920,
    videoHeight: 1080,
    aspectMode: 'contain',
    isFullscreen: true,
  });
  assert.equal(fs1610.letterboxBottom, 60);
  assert.equal(fs1610.fontPx, fs169.fontPx);
  assert.equal(fs1610.idleBottom, fs169.idleBottom);

  // Portrait mobile (390x700) playing 16:9 -> lifts captions close below the 16:9 frame instead of stranding at screen bottom,
  // while switching to cover (full-screen fill) keeps captions anchored cleanly at baseIdleBottom.
  const portrait = computeAutoSubtitleLayout({
    containerWidth: 390,
    containerHeight: 700,
    videoWidth: 1920,
    videoHeight: 1080,
    aspectMode: 'contain',
  });
  const portraitCover = computeAutoSubtitleLayout({
    containerWidth: 390,
    containerHeight: 700,
    videoWidth: 1920,
    videoHeight: 1080,
    aspectMode: 'cover',
  });
  assert.ok(portrait.idleBottom > 120, `expected portrait idleBottom lifted near 16:9 video, got ${portrait.idleBottom}`);
  assert.ok(portraitCover.idleBottom <= 24, `expected portrait cover idleBottom near screen bottom, got ${portraitCover.idleBottom}`);

  // Stage-relative font size scales cleanly from 540p windowed -> 1080p -> 4K (no 34px ceiling crush at 4K)
  const f540 = computeSubtitleFontPx(960, 540, 'normal');
  const f1080 = computeSubtitleFontPx(1920, 1080, 'normal');
  const f4k = computeSubtitleFontPx(3840, 2160, 'normal');
  assert.ok(f540.fontPx < f1080.fontPx && f1080.fontPx < f4k.fontPx, `expected monotonic stage font scaling: ${f540.fontPx} < ${f1080.fontPx} < ${f4k.fontPx}`);
  assert.ok(f4k.fontPx >= 60, `expected 4K normal font >= 60px, got ${f4k.fontPx}`);

  // Manual lift scales proportionally with stage refHeight
  const lift540 = computeAutoSubtitleLayout({ containerWidth: 960, containerHeight: 540, videoWidth: 1920, videoHeight: 1080, lift: 76 }).liftPx;
  const lift1080 = computeAutoSubtitleLayout({ containerWidth: 1920, containerHeight: 1080, videoWidth: 1920, videoHeight: 1080, lift: 76 }).liftPx;
  const lift4k = computeAutoSubtitleLayout({ containerWidth: 3840, containerHeight: 2160, videoWidth: 1920, videoHeight: 1080, lift: 76 }).liftPx;
  assert.ok(lift540 < lift1080 && lift1080 < lift4k, `expected stage-relative manual lift: ${lift540} < ${lift1080} < ${lift4k}`);

  // Cover crop or zoom keeps identical anchor
  assert.equal(computeAutoSubtitleBottom(1920, 1080, 1920, 800, 'cover'), fs169.idleBottom);
  const zoomed = computeAutoSubtitleLayout({
    containerWidth: 1920,
    containerHeight: 1080,
    videoWidth: 1920,
    videoHeight: 800,
    aspectMode: 'contain',
    zoomLevel: 1.5,
    isFullscreen: true,
  });
  assert.equal(zoomed.letterboxBottom, 0);
  assert.equal(zoomed.idleBottom, fs169.idleBottom);

  // 4:3 pillarboxed in 1920x1080 fullscreen -> computes inline safe margins under the active picture
  const pillar = computeAutoSubtitleLayout({
    containerWidth: 1920,
    containerHeight: 1080,
    videoWidth: 1440,
    videoHeight: 1080,
    aspectMode: 'contain',
    isFullscreen: true,
  });
  assert.equal(pillar.letterboxInline, 240);
  assert.equal(pillar.inlineSafe, 224);

  // Secondary subtitle gap scales monotonically with subtitle size preset
  const smallGap = computeAutoSubtitleLayout({ containerWidth: 1920, containerHeight: 1080, videoWidth: 1920, videoHeight: 1080, fontSize: 'small' }).secondaryGap;
  const xlargeGap = computeAutoSubtitleLayout({ containerWidth: 1920, containerHeight: 1080, videoWidth: 1920, videoHeight: 1080, fontSize: 'xlarge' }).secondaryGap;
  assert.ok(xlargeGap > smallGap + 30, `expected xlarge secondaryGap (${xlargeGap}) > small (${smallGap})`);

  // Windowed 960x540 keeps low bottom anchor (<= 30px)
  const winCinema = computeAutoSubtitleBottom(960, 540, 1920, 800, 'contain');
  assert.ok(winCinema >= 14 && winCinema <= 24, `expected consistent 540p bottom inset, got ${winCinema}`);
});
test('isTopAlignedCue respects snapToLines and assToVtt preserves {\\an8} and [V4+ Styles] top alignment', () => {
  assert.equal(isTopAlignedCue({ line: 8, snapToLines: false }), true);
  assert.equal(isTopAlignedCue({ line: 30, snapToLines: false }), false);
  assert.equal(isTopAlignedCue({ line: 85, snapToLines: false }), false);
  // Positive bottom-area integer line numbers (e.g. line:14 with snapToLines=true) must NOT be forced to top!
  assert.equal(isTopAlignedCue({ line: 14, snapToLines: true }), false);
  assert.equal(isTopAlignedCue({ line: 0, snapToLines: true }), true);
  assert.equal(isTopAlignedCue({ line: -1, snapToLines: true }), false);
  assert.equal(isTopAlignedCue({ line: 'auto', snapToLines: true }), false);

  const ass = [
    '[V4+ Styles]',
    'Format: Name, Fontname, Fontsize, Alignment',
    'Style: Default,Noto Sans SC,48,2',
    'Style: TopNote,Noto Sans SC,44,8',
    '[Events]',
    'Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text',
    'Dialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,{\\an8}Inline Top Sign',
    'Dialogue: 0,0:00:04.00,0:00:06.00,TopNote,,0,0,0,,Style Top Note',
    'Dialogue: 0,0:00:07.00,0:00:09.00,TopNote,,0,0,0,,{\\an2}Inline Bottom Override',
  ].join('\n');
  const vtt = assToVtt(ass);
  assert.match(vtt, /00:00:01\.000 --> 00:00:03\.000 line:8%\nInline Top Sign/);
  assert.match(vtt, /00:00:04\.000 --> 00:00:06\.000 line:8%\nStyle Top Note/);
  assert.match(vtt, /00:00:07\.000 --> 00:00:09\.000\nInline Bottom Override/);
});
test('subtitleTrackSortWeight prioritizes full text tracks ahead of forced and bitmap PGS tracks in same language', () => {
  const fullEn = subtitleTrackSortWeight({ language: 'eng', title: 'English', codec: 'subrip' });
  const pgsEn = subtitleTrackSortWeight({ language: 'eng', title: 'English BD-PGS', codec: 'hdmv_pgs_subtitle' });
  const forcedEn = subtitleTrackSortWeight({ language: 'eng', title: 'English (forced)', codec: 'subrip', forced: true });
  const fullZh = subtitleTrackSortWeight({ language: 'chi', title: '简体中文', codec: 'subrip' });
  assert.ok(fullZh < fullEn);
  assert.ok(fullEn < pgsEn && pgsEn < forcedEn);
});
test('subtitle font profile selects optimal language font from metadata and Unicode cue text', () => {
  assert.deepEqual(subtitleFontProfile('chs', '简体中文'), { token: 'zh-hans', lang: 'zh-CN' });
  assert.deepEqual(subtitleFontProfile('zh-TW', '繁體中文'), { token: 'zh-hant', lang: 'zh-TW' });
  assert.deepEqual(subtitleFontProfile('zho', '', '我们今天去电影院看这个片子'), { token: 'zh-hans', lang: 'zh-CN' });
  assert.deepEqual(subtitleFontProfile('zho', '', '我們今天去電影院看這個片子'), { token: 'zh-hant', lang: 'zh-TW' });
  assert.deepEqual(subtitleFontProfile('und', 'movie.srt', 'こんにちは、世界'), { token: 'ja', lang: 'ja' });
  assert.deepEqual(subtitleFontProfile('und', 'movie.srt', '안녕하세요 세계'), { token: 'ko', lang: 'ko' });
  assert.deepEqual(subtitleFontProfile('ara', 'Arabic'), { token: 'ar', lang: 'ar' });
  assert.deepEqual(subtitleFontProfile('eng', 'English'), { token: 'latin', lang: 'eng' });
});
test('library readiness falls back to the page but live verification takes precedence', () => {
  assert.equal(fileReady('a.mp4', {}, false), false);
  assert.equal(fileReady('a.mp4', { a: { Files: [{ Path: 'a.mp4', Size: 10, Downloaded: 10, Ready: true }] } }, false), true);
  assert.equal(fileReady('a.mp4', { a: { Files: [{ Path: 'a.mp4', Size: 10, Downloaded: 9, Percent: 100 }] } }, true), false);
});
test('readiness indexes preserve overlapping torrents and detach from later snapshots', () => {
  const files = {
    first: { Files: [{ Path: 'shared.mp4', Size: 1000, Downloaded: 999, Percent: 100 }] },
    second: { Files: [{ Path: 'shared.mp4', Size: 1000, Downloaded: 1000, Ready: true }] },
  };
  const ready = fileReadiness(files);
  assert.equal(ready.get('shared.mp4'), false);
  assert.equal(ready.has('other.mp4'), false);
  files.first.Files[0].Downloaded = 1000;
  files.first.Files[0].Ready = true;
  assert.equal(ready.get('shared.mp4'), false);
  assert.equal(fileReadiness(files).get('shared.mp4'), true);
});
test('statuses distinguish selected completion and unknown ETAs without claiming disabled seeding', () => {
  assert.equal(torrentStatus({ Status: 'selected-complete' }), 'Selected files complete');
  assert.equal(torrentStatus({ Status: 'waiting' }), 'Waiting for peers');
  assert.equal(torrentStatus({ Status: 'checking' }), 'Verifying files');
  assert.equal(torrentStatus({ Status: 'seeding' }, { EnableSeeding: false }), 'Complete');
  assert.equal(torrentStatus({ Loaded: true, Started: true, Percent: 100 }, { EnableSeeding: false }), 'Complete');
  for (const value of [-1, undefined, null, Infinity, NaN]) assert.equal(etaLabel(value), 'ETA unknown');
  assert.equal(etaLabel(0), 'ETA 0s');
  assert.equal(etaLabel(90), 'ETA 2m');
  assert.equal(etaLabel(3720), 'ETA 1h 2m');
});
test('status codes keep errors and unfinished verification distinct from completion', () => {
  assert.equal(torrentStatusCode({ Status: 'downloading', Error: 'Disk full' }), 'error');
  assert.equal(torrentStatus({ Status: 'complete', Error: 'Disk full' }), 'Error');
  for (const status of ['checking', 'queued', 'waiting', 'paused', 'review', 'review-metadata']) {
    assert.equal(torrentStatusCode({ Status: status, Percent: 100 }), status);
  }
  assert.equal(torrentStatusCode({ Loaded: true, Started: true, Percent: 100, Ready: false }), 'checking');
  assert.equal(torrentStatusCode({ Loaded: true, Started: true, Percent: 100, Ready: false, SelectedReady: true }), 'complete');
  assert.equal(torrentStatusCode({ Status: 'selected-complete' }), 'selected-complete');
  for (const percent of [undefined, NaN, 'unknown']) {
    assert.equal(torrentStatusCode({ Loaded: true, Started: true, Percent: percent }), 'downloading');
  }
  assert.equal(torrentStatusCode({ Protocol: 'http', Loaded: true, Started: true, Percent: 100, Ready: true }, { EnableSeeding: true }), 'complete');
  assert.equal(torrentStatusCode({ Protocol: 'http', Status: 'seeding', Ready: true }, { EnableSeeding: true }), 'complete');
  assert.equal(torrentStatusCode({ Protocol: 'ed2k', Loaded: true, Started: true, Percent: 100, Ready: true }, { EnableSeeding: true }), 'seeding');
  assert.equal(protocolBadgeLabel('ed2k'), 'eD2K');
  assert.equal(protocolBadgeLabel('http'), 'HTTP');
  assert.equal(protocolBadgeLabel('bittorrent'), '');
  assert.equal(protocolBadgeLabel(undefined), '');
});
test('client subtitle decoder handles GB18030, UTF-16LE BOM and UTF-8 BOM, and WebVTT cue parser extracts clean text', () => {
  // "中文字幕" in GBK / GB18030: D6 D0 CE C4 D7 D6 C4 BB
  const gbkBytes = new Uint8Array([0xd6, 0xd0, 0xce, 0xc4, 0xd7, 0xd6, 0xc4, 0xbb]);
  assert.equal(decodeSubtitleBuffer(gbkBytes.buffer), '中文字幕');

  const utf16leBytes = new Uint8Array([0xff, 0xfe, 0x2d, 0x4e, 0x87, 0x65]); // BOM + "中文"
  assert.equal(decodeSubtitleBuffer(utf16leBytes.buffer), '中文');

  const utf8BomBytes = new Uint8Array([0xef, 0xbb, 0xbf, 0x48, 0x69]);
  assert.equal(decodeSubtitleBuffer(utf8BomBytes.buffer), 'Hi');

  const cues = parseWebVttCues([
    'WEBVTT',
    '',
    'NOTE ignored block',
    '',
    '1',
    '00:00:05.000 --> 00:00:09.500 line:85%',
    '<i>Hello</i> &amp; welcome',
    '',
    '01:02.000 --> 01:06.000',
    '<v Speaker>双语第二行</v>',
  ].join('\r\n'));
  assert.deepEqual(cues, [
    { start: 5, end: 9.5, text: 'Hello & welcome' },
    { start: 62, end: 66, text: '双语第二行' },
  ]);
});

test('needsShaderPass preserves zero-power OS hardware overlay when neutral and activates on any GPU effect', () => {
  assert.equal(needsShaderPass({ ...DEFAULT_SHADER_PARAMS }), false);
  assert.equal(needsShaderPass({ ...DEFAULT_SHADER_PARAMS, casStrength: 0.72 }), true);
  assert.equal(needsShaderPass({ ...DEFAULT_SHADER_PARAMS, deband: true }), true);
  assert.equal(needsShaderPass({ ...DEFAULT_SHADER_PARAMS, hdrToneMap: true }), true);
  assert.equal(needsShaderPass({ ...DEFAULT_SHADER_PARAMS, superRes: true }), true);
  assert.equal(needsShaderPass({ ...DEFAULT_SHADER_PARAMS, warmth: 0.35 }), true);
  assert.equal(needsShaderPass({ ...DEFAULT_SHADER_PARAMS, brightness: 115 }), true);
  assert.equal(needsShaderPass({ ...DEFAULT_SHADER_PARAMS, projection: 'vr360' }), true);
  assert.equal(needsShaderPass({ ...DEFAULT_SHADER_PARAMS, projection: 'vr180' }), true);
  assert.equal(fileKind('Planet.Earth.III.chs.sup'), 'subtitle');
  const vtt = assToVtt([
    '[Events]',
    'Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text',
    'Dialogue: 0,0:00:01.00,0:00:03.50,Default,,0,0,0,,{\\an8\\i1}Hello <world> & {\\b1}friends{\\i0} forever',
  ].join('\n'));
  assert.match(vtt, /<i>Hello &lt;world&gt; &amp; <b>friends<\/b><\/i><b> forever<\/b>/);
});

test('inspectHardwareVideoFrame extracts 10-bit HDR WebCodecs metadata and closes VideoFrame immediately', () => {
  let closed = 0;
  const prevVideoFrame = globalThis.VideoFrame;
  globalThis.VideoFrame = class FakeVideoFrame {
    format = 'P010';
    colorSpace = { primaries: 'bt2020', transfer: 'smpte2084' };
    close() { closed++; }
  };
  try {
    assert.equal(inspectHardwareVideoFrame({ readyState: 1, videoWidth: 3840 }), null);
    assert.equal(closed, 0);
    const meta = inspectHardwareVideoFrame({ readyState: 2, videoWidth: 3840 });
    assert.deepEqual(meta, {
      pixelFormat: 'P010',
      colorPrimaries: 'bt2020',
      transfer: 'smpte2084',
      isHdr: true,
    });
    assert.equal(closed, 1);
  } finally {
    globalThis.VideoFrame = prevVideoFrame;
  }

  const caps = getBrowserMediaCapabilities();
  assert.equal(typeof caps.hevc8.mseSupported, 'boolean');
  assert.equal(typeof caps.hevc10.mseSupported, 'boolean');
  assert.equal(typeof caps.dolbyVision.mseSupported, 'boolean');
  assert.equal(typeof caps.av1.mseSupported, 'boolean');
});

test('canSeedTransfer, isDirectHTTPSourceUrl, and cleanReleaseTitleHint handle protocol and release edge cases', () => {
  assert.equal(canSeedTransfer({ Protocol: 'bittorrent', Ready: true }, { EnableSeeding: true, EnableUpload: true }), true);
  assert.equal(canSeedTransfer({ Protocol: 'ed2k', Ready: true }, { EnableSeeding: true, EnableUpload: true }), true);
  assert.equal(canSeedTransfer({ Protocol: 'http', Ready: true }, { EnableSeeding: true, EnableUpload: true }), false);
  assert.equal(canSeedTransfer({ Protocol: 'bittorrent', Ready: true }, { EnableSeeding: false, EnableUpload: true }), false);
  assert.equal(canSeedTransfer({ Protocol: 'bittorrent', Ready: true }, { EnableSeeding: true, EnableUpload: false }), false);

  assert.equal(isDirectHTTPSourceUrl('https://cdn.example.org/media/Back.to.the.Past.2025.2160p.mkv?token=1'), true);
  assert.equal(isDirectHTTPSourceUrl('https://cdn.example.org/music/album.flac'), true);
  assert.equal(isDirectHTTPSourceUrl('https://cdn.example.org/releases/archive.7z'), true);
  assert.equal(isDirectHTTPSourceUrl('https://tracker.example.org/torrents/12345'), false);

  assert.equal(cleanReleaseTitleHint('[SubGroup] Back.to.the.Past.2025.S01E03.2160p.WEB-DL.H265.AAC-Group.mkv'), 'Back to the Past');
  assert.equal(cleanReleaseTitleHint('【高清首发】Back.to.the.Past.2025.1080p.WEB-DL.mkv'), 'Back to the Past');
  assert.equal(cleanReleaseTitleHint('Blade.Runner.2049.2017.2160p.UHD.BluRay.x265.mkv'), 'Blade Runner 2049');
  assert.equal(cleanReleaseTitleHint('1917.2019.1080p.BluRay.x265.mkv'), '1917');
  assert.equal(cleanReleaseTitleHint('2012.2009.UHD.BluRay.REMUX.HEVC.mkv'), '2012');
  assert.equal(cleanReleaseTitleHint('Dune.Part.Two.2024.IMAX.2160p.DV.HDR10.mkv'), 'Dune Part Two');

  assert.equal(
    srtToVtt('1\n0:00:01,5 --> 0:00:03,25\n{\\an8}{\\fad(150,150)}Top notice\n'),
    'WEBVTT\n\n1\n00:00:01.500 --> 00:00:03.250 line:8%\nTop notice\n',
  );
});

test('probeBrowserMediaCapabilities keeps mseSupported false when only file decodingInfo succeeds', async () => {
  const prevNav = globalThis.navigator;
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    value: {
      mediaCapabilities: {
        async decodingInfo(cfg) {
          if (cfg.type === 'media-source') return { supported: false, powerEfficient: false };
          return { supported: true, powerEfficient: true };
        },
      },
    },
  });
  try {
    const probed = await probeBrowserMediaCapabilities();
    assert.equal(probed.probed, true);
    assert.equal(probed.hevc8.supported, true);
    assert.equal(probed.hevc8.hardwareAccelerated, true);
    assert.equal(probed.hevc8.mseSupported, false);
    assert.equal(probed.hevc10.mseSupported, false);
    assert.equal(probed.dolbyVision.mseSupported, false);
    assert.equal(probed.av1.mseSupported, false);
  } finally {
    Object.defineProperty(globalThis, 'navigator', { configurable: true, value: prevNav });
  }
});



