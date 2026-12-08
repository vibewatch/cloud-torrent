import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildPgsWasmBinary,
  computePgsCuePlacements,
  computePgsStageRect,
  computePgsTrackScaleNorm,
  computeRgbaVisibleBounds,
  decodePgsBitmapRgba,
  decodePgsRleFallback,
  isPgsWasmActive,
  measureRgbaLineHeights,
  parsePgsSup,
  ycbcraToRgba32,
} from '../../web/src/pgs-renderer.ts';

function segPacket(ptsSec, segType, body) {
  const pts = Math.round(ptsSec * 90000) >>> 0;
  const out = new Uint8Array(13 + body.length);
  const view = new DataView(out.buffer);
  out[0] = 0x50; // 'P'
  out[1] = 0x47; // 'G'
  view.setUint32(2, pts, false);
  view.setUint32(6, 0, false);
  out[10] = segType;
  view.setUint16(11, body.length, false);
  out.set(body, 13);
  return out;
}

test('WebAssembly PGS RLE module validates and matches fallback across all RLE run encodings', () => {
  const wasmBytes = buildPgsWasmBinary();
  assert.equal(WebAssembly.validate(wasmBytes), true, 'generated WASM bytecode must validate');
  assert.equal(isPgsWasmActive(), true, 'WASM PGS kernel must instantiate cleanly');

  const palette = new Uint32Array(256);
  palette[0] = 0x00000000;
  palette[1] = ycbcraToRgba32(235, 128, 128, 255); // opaque white
  palette[2] = ycbcraToRgba32(81, 240, 90, 200);   // translucent red

  // 70x2 bitmap testing:
  // Row 0: 1 single px (1), 3 short-0 (0x00,0x03), 66 long-color-2 (0x00, 0xC0, 0x42, 0x02), EOL (0x00,0x00)
  // Row 1: 65 long-0 (0x00, 0x40, 0x41), 5 short-color-1 (0x00, 0x85, 0x01), EOL (0x00,0x00)
  const rle = new Uint8Array([
    0x01,
    0x00, 0x03,
    0x00, 0xc0, 0x42, 0x02,
    0x00, 0x00,
    0x00, 0x40, 0x41,
    0x00, 0x85, 0x01,
    0x00, 0x00,
  ]);

  const wasmOut = decodePgsBitmapRgba(rle, palette, 70, 2);
  const tsOut = decodePgsRleFallback(rle, palette, 70, 2);
  assert.deepEqual(wasmOut, tsOut, 'WASM and TS RLE decoders must produce identical RGBA buffers');

  const out32 = new Uint32Array(wasmOut.buffer);
  assert.equal(out32[0], palette[1]);
  assert.equal(out32[1], 0);
  assert.equal(out32[4], palette[2]);
  assert.equal(out32[69], palette[2]);
  assert.equal(out32[70], 0);
  assert.equal(out32[70 + 64], 0);
  assert.equal(out32[70 + 65], palette[1]);
  assert.equal(out32[70 + 69], palette[1]);
});

test('parsePgsSup parses Blu-ray Display Sets, multi-color palettes, and clear-screen end PTS', () => {
  // Display Set 1 @ 2.0s: 1920x1080 Epoch Start placing Object 0 at (760, 920)
  const pcsShow = new Uint8Array([
    0x07, 0x80, // width 1920
    0x04, 0x38, // height 1080
    0x10,       // frameRate
    0x00, 0x01, // comp #1
    0x80,       // Epoch Start
    0x00,       // paletteUpdate = false
    0x00,       // paletteId = 0
    0x01,       // 1 composition object
    0x00, 0x00, // objectId = 0
    0x00,       // windowId = 0
    0x00,       // flags = uncropped
    0x02, 0xf8, // x = 760
    0x03, 0x98, // y = 920
  ]);
  const pds = new Uint8Array([
    0x00, 0x00, // paletteId 0, version 0
    0x00, 16, 128, 128, 0,    // entry 0: transparent
    0x01, 235, 128, 128, 255, // entry 1: opaque white
  ]);
  // 4x1 white bar RLE: 4 pixels of color 1 + EOL = [0x00, 0x84, 0x01, 0x00, 0x00]
  const rle = new Uint8Array([0x00, 0x84, 0x01, 0x00, 0x00]);
  const dataLen = 4 + rle.length;
  const ods = new Uint8Array([
    0x00, 0x00, // objectId 0
    0x00,       // version 0
    0xc0,       // First + Last in sequence
    (dataLen >> 16) & 0xff, (dataLen >> 8) & 0xff, dataLen & 0xff,
    0x00, 0x04, // width 4
    0x00, 0x01, // height 1
    ...rle,
  ]);
  // Display Set 2 @ 5.5s: clear composition (0 objects)
  const pcsClear = new Uint8Array([
    0x07, 0x80, 0x04, 0x38, 0x10,
    0x00, 0x02,
    0x00, // Normal
    0x00, 0x00,
    0x00, // 0 objects -> clear screen
  ]);

  const chunks = [
    segPacket(2.0, 0x16, pcsShow),
    segPacket(2.0, 0x14, pds),
    segPacket(2.0, 0x15, ods),
    segPacket(2.0, 0x80, new Uint8Array(0)),
    segPacket(5.5, 0x16, pcsClear),
    segPacket(5.5, 0x80, new Uint8Array(0)),
  ];
  const totalLen = chunks.reduce((s, c) => s + c.length, 0);
  const sup = new Uint8Array(totalLen);
  let pos = 0;
  for (const c of chunks) {
    sup.set(c, pos);
    pos += c.length;
  }

  const cues = parsePgsSup(sup);
  assert.equal(cues.length, 1);
  assert.equal(cues[0].start, 2.0);
  assert.equal(cues[0].end, 5.5);
  assert.equal(cues[0].screenWidth, 1920);
  assert.equal(cues[0].screenHeight, 1080);
  assert.equal(cues[0].items.length, 1);
  assert.equal(cues[0].items[0].x, 760);
  assert.equal(cues[0].items[0].y, 920);

  const decoded = decodePgsBitmapRgba(
    cues[0].items[0].object.rle,
    cues[0].items[0].palette,
    cues[0].items[0].object.width,
    cues[0].items[0].object.height,
  );
  assert.equal(decoded.length, 16);
  for (let px = 0; px < 4; px += 1) {
    assert.equal(decoded[px * 4 + 0], 255);
    assert.equal(decoded[px * 4 + 1], 255);
    assert.equal(decoded[px * 4 + 2], 255);
    assert.equal(decoded[px * 4 + 3], 255);
  }
});

test('parsePgsSup time-slices palette-only PCS fade-in/out updates without mutating earlier cues', () => {
  const pcsShow = new Uint8Array([
    0x07, 0x80, 0x04, 0x38, 0x10, 0x00, 0x01,
    0x80, // Epoch Start
    0x00, // paletteUpdate = false
    0x00, // paletteId = 0
    0x01, // 1 object
    0x00, 0x00, 0x00, 0x00,
    0x01, 0x00, 0x02, 0x00,
  ]);
  const pdsInitial = new Uint8Array([
    0x00, 0x00,
    0x01, 235, 128, 128, 128, // half-alpha white
  ]);
  const rle = new Uint8Array([0x00, 0x82, 0x01, 0x00, 0x00]); // 2x1 color 1
  const dataLen = 4 + rle.length;
  const ods = new Uint8Array([
    0x00, 0x00, 0x00, 0xc0,
    (dataLen >> 16) & 0xff, (dataLen >> 8) & 0xff, dataLen & 0xff,
    0x00, 0x02, 0x00, 0x01,
    ...rle,
  ]);
  // Display Set 2 @ 3.0s: palette-only PCS (0x80 flag, 0 composition objects) updating alpha to 255
  const pcsPaletteUpdate = new Uint8Array([
    0x07, 0x80, 0x04, 0x38, 0x10, 0x00, 0x02,
    0x00, // Normal
    0x80, // paletteUpdateOnly = true
    0x00, // paletteId = 0
    0x00, // 0 refs in palette-only update
  ]);
  const pdsFadeIn = new Uint8Array([
    0x00, 0x01,
    0x01, 235, 128, 128, 255, // full-alpha white
  ]);
  // Display Set 3 @ 5.5s: palette-only fade-out to alpha = 0
  const pcsPaletteFadeOut = new Uint8Array([
    0x07, 0x80, 0x04, 0x38, 0x10, 0x00, 0x03,
    0x00, // Normal
    0x80, // paletteUpdateOnly = true
    0x00, // paletteId = 0
    0x00,
  ]);
  const pdsFadeOut = new Uint8Array([
    0x00, 0x02,
    0x01, 235, 128, 128, 0, // transparent fade-out
  ]);
  // Display Set 4 @ 6.0s: actual clear PCS
  const pcsClear = new Uint8Array([
    0x07, 0x80, 0x04, 0x38, 0x10, 0x00, 0x04,
    0x00, 0x00, 0x00, 0x00,
  ]);

  const chunks = [
    segPacket(1.0, 0x16, pcsShow),
    segPacket(1.0, 0x14, pdsInitial),
    segPacket(1.0, 0x15, ods),
    segPacket(1.0, 0x80, new Uint8Array(0)),
    segPacket(3.0, 0x16, pcsPaletteUpdate),
    segPacket(3.0, 0x14, pdsFadeIn),
    segPacket(3.0, 0x80, new Uint8Array(0)),
    segPacket(5.5, 0x16, pcsPaletteFadeOut),
    segPacket(5.5, 0x14, pdsFadeOut),
    segPacket(5.5, 0x80, new Uint8Array(0)),
    segPacket(6.0, 0x16, pcsClear),
    segPacket(6.0, 0x80, new Uint8Array(0)),
  ];
  const sup = new Uint8Array(chunks.reduce((s, c) => s + c.length, 0));
  let pos = 0;
  for (const c of chunks) {
    sup.set(c, pos);
    pos += c.length;
  }

  const cues = parsePgsSup(sup);
  assert.equal(cues.length, 2, 'visible palette slices [1.0, 3.0] and [3.0, 5.5] must emit distinct cues while alpha=0 fade-out ends cleanly');
  assert.equal(cues[0].start, 1.0);
  assert.equal(cues[0].end, 3.0);
  assert.equal(cues[1].start, 3.0);
  assert.equal(cues[1].end, 5.5);
  const decodedInitial = decodePgsBitmapRgba(cues[0].items[0].object.rle, cues[0].items[0].palette, 2, 1);
  const decodedFull = decodePgsBitmapRgba(cues[1].items[0].object.rle, cues[1].items[0].palette, 2, 1);
  assert.equal(decodedInitial[3], 128, 'earlier cue must preserve initial half-alpha palette without fade-out corruption');
  assert.equal(decodedFull[3], 255, 'fade-in cue must apply full-alpha palette without being erased by subsequent fade-out');
});

test('computePgsStageRect preserves 1:1 Blu-ray PGS glyph proportions on 1080p and 4K cropped 2.39:1 encodes', () => {
  // Cropped 1920x800 Blu-ray encode with full 1920x1080 PGS subtitle plane on 1920x1080 fullscreen stage:
  // must scale uniformly (sx === sy === 1) so glyphs are never vertically squashed and bottom captions sit in the black bar.
  const rect = computePgsStageRect(1920, 1080, 1920, 800, 1920, 1080);
  assert.equal(rect.sx, 1);
  assert.equal(rect.sy, 1);
  assert.equal(rect.rectY, 0);
  assert.equal(rect.rectH, 1080);

  // 4K cropped 3840x1600 encode carrying a 1920x1080 PGS plane on a 1920x1080 stage:
  // previously failed safeScreenH > videoH and squashed sy to 0.74; must stay uniform (sx === sy === 1).
  const rect4k = computePgsStageRect(1920, 1080, 3840, 1600, 1920, 1080);
  assert.equal(rect4k.sx, 1);
  assert.equal(rect4k.sy, 1);
  assert.equal(rect4k.rectY, 0);
  assert.equal(rect4k.rectH, 1080);

  // Standard 16:9 1920x1080 video with 1920x1080 PGS on 1920x1080 stage -> exact match
  const full = computePgsStageRect(1920, 1080, 1920, 1080, 1920, 1080);
  assert.equal(full.sx, 1);
  assert.equal(full.sy, 1);
});

test('computePgsCuePlacements normalizes bottom dialogue cues to shared bottomSafePx while preserving top signs', () => {
  const stageRect = computePgsStageRect(1920, 1080, 1920, 800, 1920, 1080);

  // Disc A places bottom dialogue inside the picture at y=740..810; Disc B places it in the black bar at y=950..1020.
  // Both must normalize to the exact same bottom edge (1080 - bottomSafePx) with zero height jitter.
  const discA = computePgsCuePlacements(
    [{ x: 660, y: 740, w: 600, h: 70, visibleBounds: { minX: 10, minY: 5, maxX: 590, maxY: 65 } }],
    1920, 1080, stageRect, 1920, 1080, 1, 1, { bottomSafePx: 35, liftPx: 0 },
  );
  const discB = computePgsCuePlacements(
    [{ x: 660, y: 950, w: 600, h: 70, visibleBounds: { minX: 10, minY: 5, maxX: 590, maxY: 65 } }],
    1920, 1080, stageRect, 1920, 1080, 1, 1, { bottomSafePx: 35, liftPx: 0 },
  );
  assert.equal(discA.normalized, true);
  assert.equal(discB.normalized, true);
  assert.equal(discA.rects[0].drawY, discB.rects[0].drawY, 'different discs must anchor bottom dialogue to identical Y');
  // Tight visible bottom edge (drawY + visibleBounds.maxY) must land exactly at 1080 - 35 = 1045.
  assert.equal(discA.rects[0].drawY + 65, 1045);

  // Showing controls (bottomSafePx=84) lifts PGS above the control bar cleanly.
  const withControls = computePgsCuePlacements(
    [{ x: 660, y: 950, w: 600, h: 70, visibleBounds: { minX: 10, minY: 5, maxX: 590, maxY: 65 } }],
    1920, 1080, stageRect, 1920, 1080, 1, 1, { bottomSafePx: 84, liftPx: 0 },
  );
  assert.equal(withControls.rects[0].drawY + 65, 1080 - 84);

  // Top-aligned sign (y=30) must NOT be normalized to the bottom, and must clear topSafePx when controls are visible.
  const topSign = computePgsCuePlacements(
    [{ x: 660, y: 30, w: 600, h: 60 }],
    1920, 1080, stageRect, 1920, 1080, 1, 1, { bottomSafePx: 84, topSafePx: 76, liftPx: 0 },
  );
  assert.equal(topSign.normalized, false);
  assert.equal(topSign.bottomCueHeightCssPx, 0);
  assert.equal(topSign.rects[0].drawY, 76);

  // Visible bounds helper trims transparent padding accurately.
  const rgba = new Uint8ClampedArray(10 * 10 * 4);
  rgba[(3 * 10 + 2) * 4 + 3] = 255;
  rgba[(7 * 10 + 8) * 4 + 3] = 255;
  assert.deepEqual(computeRgbaVisibleBounds(rgba, 10, 10), { minX: 2, minY: 3, maxX: 9, maxY: 8 });

  // Line-height band measurement splits 2 lines cleanly so 2-line cues never double-count font height.
  const twoLineRgba = new Uint8ClampedArray(20 * 100 * 4);
  for (let y = 5; y < 45; y += 1) twoLineRgba[(y * 20 + 5) * 4 + 3] = 255;   // line 1: 40px
  for (let y = 55; y < 95; y += 1) twoLineRgba[(y * 20 + 5) * 4 + 3] = 255;  // line 2: 40px
  assert.deepEqual(measureRgbaLineHeights(twoLineRgba, 20, 100), [40, 40]);

  // Track-level PGS font normalization brings oversized 80px discs down and small 32px discs up toward 38px * 1.18 = 44.84px.
  const normHuge = computePgsTrackScaleNorm(80, 1, 1, 38);
  const normSmall = computePgsTrackScaleNorm(32, 1, 1, 38);
  assert.ok(normHuge >= 0.65 && normHuge < 0.70, `expected oversized PGS scaled down cleanly, got ${normHuge}`);
  assert.ok(normSmall > 1.35 && normSmall <= 1.40, `expected small PGS scaled up cleanly, got ${normSmall}`);
  assert.ok(discA.bottomCueHeightCssPx === 60, `expected bottomCueHeightCssPx === 60, got ${discA.bottomCueHeightCssPx}`);
});

