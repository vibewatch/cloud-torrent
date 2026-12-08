// WebAssembly-accelerated Blu-ray PGS (.sup / hdmv_pgs_subtitle) parser & renderer.
// Decodes run-length encoded (RLE) indexed bitmaps + BT.709 YCbCrA palettes directly
// to RGBA pixels in linear WASM memory, with automatic pure-TS fallback under strict CSP.

export interface PgsObjectSlice {
  width: number;
  height: number;
  rle: Uint8Array;
}

export interface PgsCompositionPlacement {
  x: number;
  y: number;
  crop?: { x: number; y: number; w: number; h: number };
  forced: boolean;
  palette: Uint32Array;
  object: PgsObjectSlice;
}

export interface PgsCue {
  id: string;
  start: number;
  end: number;
  screenWidth: number;
  screenHeight: number;
  items: PgsCompositionPlacement[];
}

type WasmRleFn = (
  rlePtr: number,
  rleLen: number,
  palettePtr: number,
  dstPtr: number,
  width: number,
  height: number,
) => number;

interface WasmKernel {
  memory: WebAssembly.Memory;
  decode: WasmRleFn;
}

function uleb128(value: number): number[] {
  const out: number[] = [];
  let v = value >>> 0;
  do {
    let byte = v & 0x7f;
    v >>>= 7;
    if (v !== 0) byte |= 0x80;
    out.push(byte);
  } while (v !== 0);
  return out;
}

function wasmSection(id: number, payload: number[]): number[] {
  return [id, ...uleb128(payload.length), ...payload];
}

// Builds a compact, self-contained WebAssembly binary module exporting:
// - memory (linear memory)
// - decode(rlePtr, rleLen, palettePtr, dstPtr, width, height) -> pixelsWritten
export function buildPgsWasmBinary(): Uint8Array {
  const i32 = 0x7f;
  // Locals inside decode(0:rlePtr, 1:rleLen, 2:palPtr, 3:dstPtr, 4:width, 5:height):
  // 6:sp, 7:endPtr, 8:x, 9:y, 10:b0, 11:b1, 12:count, 13:rgba, 14:rowPtr, 15:written
  const locals = [10, i32];
  const get = (idx: number) => [0x20, idx];
  const set = (idx: number) => [0x21, idx];
  const tee = (idx: number) => [0x22, idx];
  const c = (val: number) => {
    // signed LEB128 for small non-negative constants
    const bytes: number[] = [];
    let v = val | 0;
    let more = true;
    while (more) {
      let byte = v & 0x7f;
      v >>= 7;
      if ((v === 0 && (byte & 0x40) === 0) || (v === -1 && (byte & 0x40) !== 0)) {
        more = false;
      } else {
        byte |= 0x80;
      }
      bytes.push(byte);
    }
    return [0x41, ...bytes];
  };

  // Block nesting guide inside main loop:
  // block $exit (outermost)
  //   loop $nextToken
  //     ...
  const body: number[] = [
    // sp = rlePtr; endPtr = rlePtr + rleLen; x = 0; y = 0; written = 0;
    ...get(0), ...set(6),
    ...get(0), ...get(1), 0x6a, ...set(7),
    ...c(0), ...set(8),
    ...c(0), ...set(9),
    ...c(0), ...set(15),

    0x02, 0x40, // block $exit
      0x03, 0x40, // loop $nextToken
        // if sp >= endPtr || y >= height -> break $exit
        ...get(6), ...get(7), 0x4f, // i32.ge_u
        ...get(9), ...get(5), 0x4f, // i32.ge_u
        0x72, // i32.or
        0x0d, 0x01, // br_if 1 ($exit)

        // b0 = load8_u(sp); sp = sp + 1
        ...get(6), 0x2d, 0x00, 0x00, ...set(10),
        ...get(6), ...c(1), 0x6a, ...set(6),

        // if b0 != 0 -> count = 1, color = b0
        ...get(10),
        0x04, 0x40, // if (b0 != 0)
          ...c(1), ...set(12),
          // rgba = i32.load(palPtr + (b0 << 2))
          ...get(2), ...get(10), ...c(2), 0x74, 0x6a, 0x28, 0x02, 0x00, ...set(13),
        0x05, // else (b0 == 0)
          // if sp >= endPtr -> break $exit
          ...get(6), ...get(7), 0x4f,
          0x0d, 0x02, // br_if 2 ($exit)
          // b1 = load8_u(sp); sp = sp + 1
          ...get(6), 0x2d, 0x00, 0x00, ...set(11),
          ...get(6), ...c(1), 0x6a, ...set(6),

          // if b1 == 0 -> end of scanline: x = 0; y = y + 1; continue $nextToken
          ...get(11), 0x45, // i32.eqz
          0x04, 0x40,
            ...c(0), ...set(8),
            ...get(9), ...c(1), 0x6a, ...set(9),
            0x0c, 0x02, // br 2 ($nextToken)
          0x0b,

          // count = b1 & 0x3f
          ...get(11), ...c(0x3f), 0x71, ...set(12),
          // if (b1 & 0x40) != 0 -> 14-bit count: count = (count << 8) | load8_u(sp++)
          ...get(11), ...c(0x40), 0x71,
          0x04, 0x40,
            ...get(6), ...get(7), 0x4f,
            0x0d, 0x03, // br_if 3 ($exit)
            ...get(12), ...c(8), 0x74,
            ...get(6), 0x2d, 0x00, 0x00,
            0x72, ...set(12),
            ...get(6), ...c(1), 0x6a, ...set(6),
          0x0b,

          // if (b1 & 0x80) != 0 -> explicit color byte at sp++, else color 0
          ...get(11), ...c(0x80), 0x71,
          0x04, 0x40,
            ...get(6), ...get(7), 0x4f,
            0x0d, 0x03, // br_if 3 ($exit)
            ...get(2),
            ...get(6), 0x2d, 0x00, 0x00,
            ...c(2), 0x74, 0x6a,
            0x28, 0x02, 0x00, ...set(13),
            ...get(6), ...c(1), 0x6a, ...set(6),
          0x05,
            ...get(2), 0x28, 0x02, 0x00, ...set(13),
          0x0b,
        0x0b, // end if (b0 != 0)

        // Write `count` pixels on scanline `y` starting at `x`, clamped to `width`
        // rowPtr = dstPtr + ((y * width + x) << 2)
        ...get(3),
        ...get(9), ...get(4), 0x6c, ...get(8), 0x6a,
        ...c(2), 0x74, 0x6a, ...set(14),

        0x02, 0x40, // block $doneRun
          0x03, 0x40, // loop $fill
            ...get(12), 0x45, // count == 0
            ...get(8), ...get(4), 0x4f, // x >= width
            0x72,
            0x0d, 0x01, // br_if 1 ($doneRun)

            // i32.store(rowPtr, rgba)
            ...get(14), ...get(13), 0x36, 0x02, 0x00,
            ...get(14), ...c(4), 0x6a, ...set(14),
            ...get(8), ...c(1), 0x6a, ...set(8),
            ...get(12), ...c(1), 0x6b, ...set(12),
            ...get(15), ...c(1), 0x6a, ... tee(15), 0x1a,
            0x0c, 0x00, // br 0 ($fill)
          0x0b,
        0x0b,

        0x0c, 0x00, // br 0 ($nextToken)
      0x0b,
    0x0b,

    ...get(15),
    0x0b, // end function
  ];

  // Type section: (i32, i32, i32, i32, i32, i32) -> (i32)
  const typeSection = wasmSection(1, [
    1, // 1 func type
    0x60, 6, i32, i32, i32, i32, i32, i32, 1, i32,
  ]);
  // Function section: func 0 -> type 0
  const funcSection = wasmSection(3, [1, 0]);
  // Memory section: 1 memory, initial 16 pages (1 MiB), max 512 pages (32 MiB)
  const memSection = wasmSection(5, [1, 0x01, 16, ...uleb128(512)]);
  // Export section: "memory" (mem 0) and "decode" (func 0)
  const encStr = (s: string) => [s.length, ...Array.from(s, (ch) => ch.charCodeAt(0))];
  const exportSection = wasmSection(7, [
    2,
    ...encStr("memory"), 0x02, 0,
    ...encStr("decode"), 0x00, 0,
  ]);
  const funcBody = [1, ...locals, ...body];
  const codeSection = wasmSection(10, [1, ...uleb128(funcBody.length), ...funcBody]);

  return new Uint8Array([
    0x00, 0x61, 0x73, 0x6d, // "\0asm"
    0x01, 0x00, 0x00, 0x00, // version 1
    ...typeSection,
    ...funcSection,
    ...memSection,
    ...exportSection,
    ...codeSection,
  ]);
}

let sharedWasmKernel: WasmKernel | null | undefined;

function getWasmKernel(): WasmKernel | null {
  if (sharedWasmKernel !== undefined) return sharedWasmKernel;
  try {
    if (typeof WebAssembly === "undefined") {
      sharedWasmKernel = null;
      return null;
    }
    const bytes = buildPgsWasmBinary();
    const mod = new WebAssembly.Module(bytes as BufferSource);
    const inst = new WebAssembly.Instance(mod);
    const memory = inst.exports.memory as WebAssembly.Memory;
    const decode = inst.exports.decode as WasmRleFn;
    if (!memory || typeof decode !== "function") {
      sharedWasmKernel = null;
      return null;
    }
    sharedWasmKernel = { memory, decode };
    return sharedWasmKernel;
  } catch {
    sharedWasmKernel = null;
    return null;
  }
}

export function isPgsWasmActive(): boolean {
  return Boolean(getWasmKernel());
}

export function decodePgsRleFallback(
  rle: Uint8Array,
  palette: Uint32Array,
  width: number,
  height: number,
): Uint8ClampedArray {
  const out = new Uint8ClampedArray(width * height * 4);
  const out32 = new Uint32Array(out.buffer);
  let sp = 0;
  let x = 0;
  let y = 0;
  const end = rle.length;
  while (sp < end && y < height) {
    const b0 = rle[sp++];
    let count = 1;
    let rgba = 0;
    if (b0 !== 0) {
      rgba = palette[b0] ?? 0;
    } else {
      if (sp >= end) break;
      const b1 = rle[sp++];
      if (b1 === 0) {
        x = 0;
        y += 1;
        continue;
      }
      count = b1 & 0x3f;
      if ((b1 & 0x40) !== 0) {
        if (sp >= end) break;
        count = (count << 8) | rle[sp++];
      }
      if ((b1 & 0x80) !== 0) {
        if (sp >= end) break;
        rgba = palette[rle[sp++]] ?? 0;
      } else {
        rgba = palette[0] ?? 0;
      }
    }
    let rowIdx = y * width + x;
    const maxCount = Math.min(count, Math.max(0, width - x));
    for (let i = 0; i < maxCount; i += 1) {
      out32[rowIdx + i] = rgba;
    }
    x += maxCount;
  }
  return out;
}

export function decodePgsBitmapRgba(
  rle: Uint8Array,
  palette: Uint32Array,
  width: number,
  height: number,
): Uint8ClampedArray {
  if (width <= 0 || height <= 0 || width > 4096 || height > 2160) {
    return new Uint8ClampedArray(0);
  }
  const kernel = getWasmKernel();
  if (!kernel) {
    return decodePgsRleFallback(rle, palette, width, height);
  }
  const palPtr = 0; // 256 * 4 = 1024 bytes
  const rlePtr = 1024;
  const dstPtr = (rlePtr + rle.byteLength + 7) & ~7;
  const byteLen = width * height * 4;
  const neededBytes = dstPtr + byteLen;
  if (neededBytes > kernel.memory.buffer.byteLength) {
    const deltaPages = Math.ceil((neededBytes - kernel.memory.buffer.byteLength) / 65536);
    try {
      kernel.memory.grow(deltaPages);
    } catch {
      return decodePgsRleFallback(rle, palette, width, height);
    }
  }
  const memPal = new Uint32Array(kernel.memory.buffer, palPtr, 256);
  memPal.set(palette.subarray(0, 256));
  const memU8 = new Uint8Array(kernel.memory.buffer);
  memU8.set(rle, rlePtr);
  memU8.fill(0, dstPtr, dstPtr + byteLen);
  kernel.decode(rlePtr, rle.byteLength, palPtr, dstPtr, width, height);
  return new Uint8ClampedArray(kernel.memory.buffer.slice(dstPtr, dstPtr + byteLen));
}

// Convert BT.709 studio-range (Y, Cr, Cb, Alpha) into packed little-endian RGBA u32.
export function ycbcraToRgba32(y: number, cr: number, cb: number, alpha: number): number {
  if (alpha <= 0) return 0;
  const c = Math.max(0, y - 16);
  const d = cb - 128;
  const e = cr - 128;
  const r = Math.max(0, Math.min(255, Math.round(1.164383 * c + 1.792741 * e)));
  const g = Math.max(0, Math.min(255, Math.round(1.164383 * c - 0.213249 * d - 0.532909 * e)));
  const b = Math.max(0, Math.min(255, Math.round(1.164383 * c + 2.112402 * d)));
  const a = Math.max(0, Math.min(255, alpha | 0));
  return ((a << 24) | (b << 16) | (g << 8) | r) >>> 0;
}

interface PendingOdsAssembly {
  width: number;
  height: number;
  expectedBytes: number;
  chunks: Uint8Array[];
  collected: number;
}

interface ActivePcsDraft {
  pts: number;
  screenWidth: number;
  screenHeight: number;
  state: number;
  paletteUpdateOnly: boolean;
  paletteId: number;
  refs: Array<{
    objectId: number;
    x: number;
    y: number;
    forced: boolean;
    crop?: { x: number; y: number; w: number; h: number };
  }>;
}

export function parsePgsSup(buffer: ArrayBuffer | Uint8Array): PgsCue[] {
  const bytes = buffer instanceof Uint8Array ? buffer : new Uint8Array(buffer);
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const palettes = new Map<number, Uint32Array>();
  const objects = new Map<number, PgsObjectSlice>();
  const partialOds = new Map<number, PendingOdsAssembly>();
  const cues: PgsCue[] = [];

  let activePcs: ActivePcsDraft | null = null;
  let openCue: PgsCue | null = null;
  let cueSeq = 0;
  let offset = 0;

  while (offset + 13 <= bytes.byteLength) {
    if (bytes[offset] !== 0x50 || bytes[offset + 1] !== 0x47) {
      // Re-sync forward if stream was sliced at an approximate boundary
      offset += 1;
      continue;
    }
    const pts = view.getUint32(offset + 2, false) / 90000;
    const segType = bytes[offset + 10];
    const segSize = view.getUint16(offset + 11, false);
    const bodyStart = offset + 13;
    const bodyEnd = bodyStart + segSize;
    if (bodyEnd > bytes.byteLength) break;

    if (segType === 0x16 && segSize >= 11) {
      // Presentation Composition Segment (PCS)
      const screenWidth = view.getUint16(bodyStart, false) || 1920;
      const screenHeight = view.getUint16(bodyStart + 2, false) || 1080;
      const state = bytes[bodyStart + 7];
      const paletteUpdateOnly = (bytes[bodyStart + 8] & 0x80) !== 0;
      const paletteId = bytes[bodyStart + 9];
      const count = bytes[bodyStart + 10];
      if ((state & 0x80) !== 0) {
        // Epoch Start resets palettes & object bank
        palettes.clear();
        objects.clear();
        partialOds.clear();
      }
      const refs: ActivePcsDraft["refs"] = [];
      let p = bodyStart + 11;
      for (let i = 0; i < count && p + 8 <= bodyEnd; i += 1) {
        const objectId = view.getUint16(p, false);
        const flags = bytes[p + 3];
        const x = view.getUint16(p + 4, false);
        const y = view.getUint16(p + 6, false);
        p += 8;
        let crop: { x: number; y: number; w: number; h: number } | undefined;
        if ((flags & 0x80) !== 0 && p + 8 <= bodyEnd) {
          crop = {
            x: view.getUint16(p, false),
            y: view.getUint16(p + 2, false),
            w: view.getUint16(p + 4, false),
            h: view.getUint16(p + 6, false),
          };
          p += 8;
        }
        refs.push({ objectId, x, y, forced: (flags & 0x40) !== 0, crop });
      }
      activePcs = {
        pts,
        screenWidth,
        screenHeight,
        state,
        paletteUpdateOnly,
        paletteId,
        refs,
      };
    } else if (segType === 0x14 && segSize >= 2) {
      // Palette Definition Segment (PDS)
      const paletteId = bytes[bodyStart];
      const existing = palettes.get(paletteId);
      const pal = existing ? new Uint32Array(existing) : new Uint32Array(256);
      for (let p = bodyStart + 2; p + 5 <= bodyEnd; p += 5) {
        const entry = bytes[p];
        pal[entry] = ycbcraToRgba32(bytes[p + 1], bytes[p + 2], bytes[p + 3], bytes[p + 4]);
      }
      palettes.set(paletteId, pal);
    } else if (segType === 0x15 && segSize >= 4) {
      // Object Definition Segment (ODS)
      const objectId = view.getUint16(bodyStart, false);
      const seq = bytes[bodyStart + 3];
      const isFirst = (seq & 0x80) !== 0;
      const isLast = (seq & 0x40) !== 0;
      if (isFirst && segSize >= 11) {
        const dataLen = (bytes[bodyStart + 4] << 16) | (bytes[bodyStart + 5] << 8) | bytes[bodyStart + 6];
        const width = view.getUint16(bodyStart + 7, false);
        const height = view.getUint16(bodyStart + 9, false);
        if (width <= 0 || width > 4096 || height <= 0 || height > 2160 || dataLen > 8 * 1024 * 1024) {
          partialOds.delete(objectId);
        } else {
          const chunk = bytes.slice(bodyStart + 11, bodyEnd);
          if (isLast) {
            objects.set(objectId, { width, height, rle: chunk });
            partialOds.delete(objectId);
          } else {
            partialOds.set(objectId, {
              width,
              height,
              expectedBytes: Math.max(0, dataLen - 4),
              chunks: [chunk],
              collected: chunk.byteLength,
            });
          }
        }
      } else if (!isFirst) {
        const pending = partialOds.get(objectId);
        if (pending) {
          const chunk = bytes.slice(bodyStart + 4, bodyEnd);
          if (pending.collected + chunk.byteLength > 8 * 1024 * 1024) {
            partialOds.delete(objectId);
          } else {
            pending.chunks.push(chunk);
            pending.collected += chunk.byteLength;
            if (isLast) {
              const full = new Uint8Array(pending.collected);
              let dst = 0;
              for (const part of pending.chunks) {
                full.set(part, dst);
                dst += part.byteLength;
              }
              objects.set(objectId, { width: pending.width, height: pending.height, rle: full });
              partialOds.delete(objectId);
            }
          }
        }
      }
    } else if (segType === 0x80 && activePcs) {
      // END of Display Set: commit, update palette, or close active cue
      const pcs = activePcs;
      activePcs = null;
      if (pcs.paletteUpdateOnly && pcs.refs.length === 0 && openCue) {
        const prevCue = openCue;
        if (pcs.pts > prevCue.start + 0.02) {
          prevCue.end = pcs.pts;
          openCue = null;
          const updatedPal = palettes.get(pcs.paletteId);
          const hasVisibleAlpha = Boolean(updatedPal && updatedPal.some((rgba) => (rgba >>> 24) > 0));
          if (updatedPal && hasVisibleAlpha) {
            const palSnapshot = new Uint32Array(updatedPal);
            const nextItems = prevCue.items.map((item) => ({ ...item, palette: palSnapshot }));
            const nextCue: PgsCue = {
              id: `${++cueSeq}:${Math.round(pcs.pts * 1000)}:${pcs.paletteId}:${nextItems.length}:${nextItems[0].x}:${nextItems[0].y}:${nextItems[0].object.rle.byteLength}`,
              start: pcs.pts,
              end: pcs.pts + 5.5,
              screenWidth: prevCue.screenWidth,
              screenHeight: prevCue.screenHeight,
              items: nextItems,
            };
            cues.push(nextCue);
            openCue = nextCue;
          }
        } else {
          const updatedPal = palettes.get(pcs.paletteId);
          if (updatedPal) {
            const palSnapshot = new Uint32Array(updatedPal);
            for (const item of prevCue.items) {
              item.palette = palSnapshot;
            }
          }
        }
        offset = bodyEnd;
        continue;
      }
      if (openCue && pcs.pts >= openCue.start) {
        openCue.end = Math.max(openCue.start + 0.08, pcs.pts);
        openCue = null;
      }
      if (pcs.refs.length > 0) {
        const pal = palettes.get(pcs.paletteId) ?? new Uint32Array(256);
        const palSnapshot = new Uint32Array(pal);
        const items: PgsCompositionPlacement[] = [];
        for (const ref of pcs.refs) {
          const obj = objects.get(ref.objectId);
          if (!obj || obj.width <= 0 || obj.height <= 0) continue;
          items.push({
            x: ref.x,
            y: ref.y,
            crop: ref.crop,
            forced: ref.forced,
            palette: palSnapshot,
            object: obj,
          });
        }
        if (items.length > 0) {
          const cue: PgsCue = {
            id: `${++cueSeq}:${Math.round(pcs.pts * 1000)}:${pcs.paletteId}:${items.length}:${items[0].x}:${items[0].y}:${items[0].object.rle.byteLength}`,
            start: pcs.pts,
            end: pcs.pts + 5.5,
            screenWidth: pcs.screenWidth,
            screenHeight: pcs.screenHeight,
            items,
          };
          cues.push(cue);
          openCue = cue;
        }
      }
    }

    offset = bodyEnd;
  }

  for (let i = 0; i + 1 < cues.length; i += 1) {
    if (cues[i].end > cues[i + 1].start) {
      cues[i].end = cues[i + 1].start;
    }
  }
  return cues;
}

export function computePgsStageRect(
  stageW: number,
  stageH: number,
  videoW: number,
  videoH: number,
  screenW: number,
  screenH: number,
): { rectX: number; rectY: number; rectW: number; rectH: number; sx: number; sy: number } {
  const safeScreenW = Math.max(1, screenW || 1920);
  const safeScreenH = Math.max(1, screenH || 1080);
  const pgsAspect = safeScreenW / safeScreenH;
  const stageAspect = stageW / stageH;
  const hasVideoDims = videoW > 0 && videoH > 0;
  const vidAspect = hasVideoDims ? videoW / videoH : pgsAspect;

  // Cropped Blu-ray encodes (1080p 1920x800, 4K 3840x1600, 720p 1280x536, etc.) still carry
  // 16:9 PGS composition planes (e.g. 1920x1080). Whenever the PGS plane aspect differs from the
  // cropped video aspect, preserve the PGS plane's aspect ratio so sx === sy (never squashing glyphs).
  const isMismatchedAspectPgs = hasVideoDims && Math.abs(pgsAspect - vidAspect) > 0.08;
  const targetAspect = isMismatchedAspectPgs ? pgsAspect : vidAspect;
  let rectW = stageW;
  let rectH = stageH;
  let rectX = 0;
  let rectY = 0;
  if (targetAspect > stageAspect) {
    rectH = stageW / targetAspect;
    rectY = (stageH - rectH) * 0.5;
  } else {
    rectW = stageH * targetAspect;
    rectX = (stageW - rectW) * 0.5;
  }
  return { rectX, rectY, rectW, rectH, sx: rectW / safeScreenW, sy: rectH / safeScreenH };
}

export interface PgsVisibleBounds {
  minX: number;
  minY: number;
  maxX: number;
  maxY: number;
}

export interface PgsRenderLayout {
  bottomSafePx: number;
  topSafePx?: number;
  liftPx?: number;
  targetNormalFontPx?: number;
  normalizePosition?: boolean;
}

export interface PgsPlacementItem {
  x: number;
  y: number;
  w: number;
  h: number;
  visibleBounds?: PgsVisibleBounds | null;
}

export interface PgsDrawRect {
  drawX: number;
  drawY: number;
  drawW: number;
  drawH: number;
}

export function computeRgbaVisibleBounds(
  rgba: Uint8ClampedArray,
  width: number,
  height: number,
  alphaThreshold = 8,
): PgsVisibleBounds | null {
  if (width <= 0 || height <= 0 || rgba.length < width * height * 4) return null;
  let minX = width;
  let minY = height;
  let maxX = -1;
  let maxY = -1;
  for (let y = 0; y < height; y += 1) {
    const rowOff = y * width * 4;
    for (let x = 0; x < width; x += 1) {
      if (rgba[rowOff + x * 4 + 3] > alphaThreshold) {
        if (x < minX) minX = x;
        if (x > maxX) maxX = x;
        if (y < minY) minY = y;
        if (y > maxY) maxY = y;
      }
    }
  }
  if (maxX < minX || maxY < minY) return null;
  return { minX, minY, maxX: maxX + 1, maxY: maxY + 1 };
}

export function measureRgbaLineHeights(
  rgba: Uint8ClampedArray,
  width: number,
  height: number,
  alphaThreshold = 8,
): number[] {
  if (width <= 0 || height <= 0 || rgba.length < width * height * 4) return [];
  const rowHasInk = new Uint8Array(height);
  for (let y = 0; y < height; y += 1) {
    const rowOff = y * width * 4;
    for (let x = 0; x < width; x += 1) {
      if (rgba[rowOff + x * 4 + 3] > alphaThreshold) {
        rowHasInk[y] = 1;
        break;
      }
    }
  }
  // Group contiguous inked rows into text lines; tolerate a 1px internal gap (e.g. accented glyphs)
  // while splitting distinct lines separated by >= 2 transparent rows.
  const bands: number[] = [];
  let inBand = false;
  let bandStart = 0;
  let lastInk = 0;
  let emptyRun = 0;
  for (let y = 0; y < height; y += 1) {
    if (rowHasInk[y]) {
      if (!inBand) {
        inBand = true;
        bandStart = y;
      }
      lastInk = y;
      emptyRun = 0;
    } else if (inBand) {
      emptyRun += 1;
      if (emptyRun >= 2) {
        const h = lastInk - bandStart + 1;
        if (h >= 8) bands.push(h);
        inBand = false;
      }
    }
  }
  if (inBand) {
    const h = lastInk - bandStart + 1;
    if (h >= 8) bands.push(h);
  }
  return bands;
}

export function computePgsTrackScaleNorm(
  medianLineHeightPgsPx: number,
  baseScale: number,
  dpr: number,
  targetNormalFontPx?: number,
): number {
  if (
    !targetNormalFontPx ||
    !Number.isFinite(targetNormalFontPx) ||
    targetNormalFontPx <= 0 ||
    !Number.isFinite(medianLineHeightPgsPx) ||
    medianLineHeightPgsPx < 10 ||
    baseScale <= 0
  ) {
    return 1;
  }
  const nativeLineDevicePx = medianLineHeightPgsPx * baseScale;
  // Rendered PGS glyph + outline height is roughly 1.18x CSS font-size.
  const desiredLineDevicePx = targetNormalFontPx * 1.18 * dpr;
  const raw = desiredLineDevicePx / nativeLineDevicePx;
  return Math.max(0.65, Math.min(1.40, raw));
}

export function computePgsCuePlacements(
  items: ReadonlyArray<PgsPlacementItem>,
  screenWidth: number,
  screenHeight: number,
  stageRect: { rectX: number; rectY: number; rectW: number; rectH: number; sx: number; sy: number },
  targetW: number,
  targetH: number,
  dpr: number,
  scaleFactor: number,
  layout?: PgsRenderLayout,
  trackScaleNorm = 1,
): { normalized: boolean; bottomCueHeightCssPx: number; rects: PgsDrawRect[] } {
  const safeScreenW = Math.max(1, screenWidth || 1920);
  const safeScreenH = Math.max(1, screenHeight || 1080);
  const { rectX, rectY, sx, sy } = stageRect;
  const baseScale = Math.min(sx, sy);
  const safeNorm = Number.isFinite(trackScaleNorm) && trackScaleNorm > 0 ? trackScaleNorm : 1;
  const uniformScale = baseScale * safeNorm * scaleFactor;

  let uMinX = Number.POSITIVE_INFINITY;
  let uMinY = Number.POSITIVE_INFINITY;
  let uMaxX = Number.NEGATIVE_INFINITY;
  let uMaxY = Number.NEGATIVE_INFINITY;
  for (const item of items) {
    if (item.w <= 0 || item.h <= 0) continue;
    const vb = item.visibleBounds;
    const x0 = item.x + (vb ? vb.minX : 0);
    const y0 = item.y + (vb ? vb.minY : 0);
    const x1 = item.x + (vb ? vb.maxX : item.w);
    const y1 = item.y + (vb ? vb.maxY : item.h);
    if (x0 < uMinX) uMinX = x0;
    if (y0 < uMinY) uMinY = y0;
    if (x1 > uMaxX) uMaxX = x1;
    if (y1 > uMaxY) uMaxY = y1;
  }

  const hasUnion = Number.isFinite(uMinX) && Number.isFinite(uMinY) && uMaxX > uMinX && uMaxY > uMinY;
  const unionCenterX = hasUnion ? (uMinX + uMaxX) * 0.5 : safeScreenW * 0.5;
  const unionHeight = hasUnion ? (uMaxY - uMinY) : 0;
  const isStandardBottomDialogue = Boolean(
    hasUnion &&
    layout &&
    layout.normalizePosition !== false &&
    uMinY >= safeScreenH * 0.45 &&
    uMaxY >= safeScreenH * 0.60 &&
    unionHeight <= safeScreenH * 0.40 &&
    Math.abs(unionCenterX - safeScreenW * 0.5) <= safeScreenW * 0.22,
  );

  if (isStandardBottomDialogue && layout) {
    const padX = 8 * dpr;
    const padTop = 8 * dpr;
    const padBottom = 4 * dpr;
    const rawUnionW = uMaxX - uMinX;
    // Clamp horizontal width so an extra-wide disc cue never overflows off-screen when scaled up.
    const maxAllowedScale = rawUnionW > 0 ? Math.min(uniformScale, (targetW - padX * 2) / rawUnionW) : uniformScale;
    const effScale = Math.max(0.1, maxAllowedScale);
    const scaledUnionW = rawUnionW * effScale;
    const scaledUnionH = unionHeight * effScale;
    const desiredBottom = targetH - (Math.max(0, layout.bottomSafePx) + Math.max(0, layout.liftPx || 0)) * dpr;
    const clampedBottom = Math.max(padTop + scaledUnionH, Math.min(targetH - padBottom, desiredBottom));
    const anchorTop = clampedBottom - scaledUnionH;
    const anchorLeft = Math.max(padX, Math.min(targetW - padX - scaledUnionW, (targetW - scaledUnionW) * 0.5));
    const rects = items.map((item) => ({
      drawX: anchorLeft + (item.x - uMinX) * effScale,
      drawY: anchorTop + (item.y - uMinY) * effScale,
      drawW: item.w * effScale,
      drawH: item.h * effScale,
    }));
    return { normalized: true, bottomCueHeightCssPx: scaledUnionH / Math.max(1, dpr), rects };
  }

  const topSafeDev = layout?.topSafePx ? Math.max(0, layout.topSafePx) * dpr : 0;
  const nonNormScale = baseScale * scaleFactor;
  let bottomCueHeightCssPx = 0;
  const rects = items.map((item) => {
    const baseW = item.w * sx;
    const baseH = item.h * sy;
    const drawW = item.w * nonNormScale;
    const drawH = item.h * nonNormScale;
    const drawX = rectX + item.x * sx - (drawW - baseW) * 0.5;
    const isBottomHalf = item.y >= safeScreenH * 0.5;
    let drawY = isBottomHalf
      ? rectY + item.y * sy - (drawH - baseH)
      : rectY + item.y * sy;
    if (!isBottomHalf && topSafeDev > 0 && drawY < topSafeDev) {
      drawY = topSafeDev;
    }
    if (isBottomHalf) {
      bottomCueHeightCssPx = Math.max(bottomCueHeightCssPx, drawH / Math.max(1, dpr));
    }
    return { drawX, drawY, drawW, drawH };
  });
  return { normalized: false, bottomCueHeightCssPx, rects };
}

interface DecodedPgsSurface {
  canvas: HTMLCanvasElement;
  visibleBounds: PgsVisibleBounds | null;
  primaryLineHeight: number;
}

export class PgsOverlayRenderer {
  private readonly canvas: HTMLCanvasElement;
  private readonly ctx: CanvasRenderingContext2D | null;
  private cues: PgsCue[] = [];
  private activeRenderKey = "";
  private scaleFactor = 1;
  private lastBottomCueHeightCssPx = 0;
  private trackLineSamples: number[] = [];
  private sampledCueIds = new Set<string>();
  private trackMedianLineHeight = 0;
  private bitmapCache = new Map<string, (DecodedPgsSurface | null)[]>();

  constructor(canvas: HTMLCanvasElement) {
    this.canvas = canvas;
    this.ctx = canvas.getContext("2d");
  }

  get cueCount(): number {
    return this.cues.length;
  }

  get allCues(): ReadonlyArray<PgsCue> {
    return this.cues;
  }

  get bottomCueHeightCssPx(): number {
    return this.lastBottomCueHeightCssPx;
  }

  private resetTrackMetrics(): void {
    this.trackLineSamples = [];
    this.sampledCueIds.clear();
    this.trackMedianLineHeight = 0;
  }

  private recordTrackLineSample(cue: PgsCue, surfaces: (DecodedPgsSurface | null)[]): void {
    if (this.sampledCueIds.has(cue.id) || this.trackLineSamples.length >= 24) return;
    this.sampledCueIds.add(cue.id);
    const safeH = Math.max(1, cue.screenHeight || 1080);
    let maxLine = 0;
    for (let i = 0; i < cue.items.length && i < surfaces.length; i += 1) {
      const item = cue.items[i];
      const entry = surfaces[i];
      if (!entry || entry.primaryLineHeight <= 0) continue;
      if (item.y < safeH * 0.45) continue;
      if (entry.primaryLineHeight > maxLine) maxLine = entry.primaryLineHeight;
    }
    if (maxLine >= 12 && maxLine <= safeH * 0.16) {
      this.trackLineSamples.push(maxLine);
      const sorted = [...this.trackLineSamples].sort((a, b) => a - b);
      this.trackMedianLineHeight = sorted[sorted.length >> 1];
    }
  }

  clear(): void {
    this.cues = [];
    this.bitmapCache.clear();
    this.resetTrackMetrics();
    this.clearScreen();
  }

  clearScreen(): void {
    this.activeRenderKey = "";
    this.lastBottomCueHeightCssPx = 0;
    if (this.ctx) {
      this.ctx.clearRect(0, 0, this.canvas.width, this.canvas.height);
    }
    this.canvas.hidden = true;
  }

  setScale(mode: string): void {
    const next = mode === "small" ? 0.85 : mode === "xlarge" ? 1.38 : mode === "large" ? 1.2 : 1;
    if (next === this.scaleFactor) return;
    this.scaleFactor = next;
    this.activeRenderKey = "";
  }

  setCues(cues: PgsCue[]): void {
    this.cues = cues;
    this.bitmapCache.clear();
    this.resetTrackMetrics();
    this.activeRenderKey = "";
    if (!cues.length) this.clearScreen();
  }

  replaceBuffer(buffer: ArrayBuffer | Uint8Array): PgsCue[] {
    this.cues = parsePgsSup(buffer);
    this.bitmapCache.clear();
    this.resetTrackMetrics();
    this.activeRenderKey = "";
    return this.cues;
  }

  mergeWindowBuffer(buffer: ArrayBuffer | Uint8Array, winStart: number, winEnd: number): PgsCue[] {
    const incoming = parsePgsSup(buffer);
    if (!incoming.length && this.cues.length) return this.cues;
    const kept = this.cues.filter((cue) => cue.end <= winStart + 0.05 || cue.start >= winEnd - 0.05);
    const combined = [...kept, ...incoming].sort((a, b) => a.start - b.start);
    const deduped: PgsCue[] = [];
    for (const cue of combined) {
      const prev = deduped[deduped.length - 1];
      if (prev && Math.abs(prev.start - cue.start) < 0.04) {
        deduped[deduped.length - 1] = cue;
      } else {
        deduped.push(cue);
      }
    }
    for (let i = 0; i + 1 < deduped.length; i += 1) {
      if (deduped[i].end > deduped[i + 1].start) {
        deduped[i].end = deduped[i + 1].start;
      }
    }
    this.cues = deduped;
    this.activeRenderKey = "";
    return this.cues;
  }

  private findCueAt(mediaTime: number): PgsCue | null {
    if (!this.cues.length || !Number.isFinite(mediaTime)) return null;
    let lo = 0;
    let hi = this.cues.length - 1;
    let candidate = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (this.cues[mid].start <= mediaTime) {
        candidate = mid;
        lo = mid + 1;
      } else {
        hi = mid - 1;
      }
    }
    if (candidate < 0) return null;
    const cue = this.cues[candidate];
    return mediaTime < cue.end ? cue : null;
  }

  private getDecodedSurfaces(cue: PgsCue): (DecodedPgsSurface | null)[] {
    const cached = this.bitmapCache.get(cue.id);
    if (cached) return cached;
    const surfaces: (DecodedPgsSurface | null)[] = [];
    for (const item of cue.items) {
      const { width, height, rle } = item.object;
      const rgba = decodePgsBitmapRgba(rle, item.palette, width, height);
      if (!rgba.length) {
        surfaces.push(null);
        continue;
      }
      const visibleBounds = computeRgbaVisibleBounds(rgba, width, height);
      const lineHeights = measureRgbaLineHeights(rgba, width, height);
      const primaryLineHeight = lineHeights.length ? Math.max(...lineHeights) : 0;
      const offscreen = document.createElement("canvas");
      offscreen.width = width;
      offscreen.height = height;
      const octx = offscreen.getContext("2d");
      if (octx) {
        const img = new ImageData(new Uint8ClampedArray(rgba), width, height);
        octx.putImageData(img, 0, 0);
      }
      surfaces.push({ canvas: offscreen, visibleBounds, primaryLineHeight });
    }
    if (this.bitmapCache.size >= 24) {
      const oldest = this.bitmapCache.keys().next().value;
      if (oldest !== undefined) this.bitmapCache.delete(oldest);
    }
    this.bitmapCache.set(cue.id, surfaces);
    this.recordTrackLineSample(cue, surfaces);
    return surfaces;
  }

  renderAt(mediaTime: number, video: HTMLVideoElement, offsetSeconds = 0, layout?: PgsRenderLayout): PgsCue | null {
    if (!this.ctx || !this.cues.length) {
      if (!this.canvas.hidden) this.clearScreen();
      return null;
    }
    const effectiveTime = mediaTime - offsetSeconds;
    const cue = this.findCueAt(effectiveTime);
    if (!cue) {
      if (this.activeRenderKey || !this.canvas.hidden) this.clearScreen();
      return null;
    }

    const stage = this.canvas.parentElement;
    const stageW = stage?.clientWidth || video.clientWidth || 0;
    const stageH = stage?.clientHeight || video.clientHeight || 0;
    if (stageW <= 0 || stageH <= 0) return cue;

    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const targetW = Math.round(stageW * dpr);
    const targetH = Math.round(stageH * dpr);
    const sizeChanged = this.canvas.width !== targetW || this.canvas.height !== targetH;
    if (sizeChanged) {
      this.canvas.width = targetW;
      this.canvas.height = targetH;
    }
    const surfaces = this.getDecodedSurfaces(cue);
    const stageRect = computePgsStageRect(
      targetW,
      targetH,
      video.videoWidth,
      video.videoHeight,
      cue.screenWidth,
      cue.screenHeight,
    );
    const trackScaleNorm = computePgsTrackScaleNorm(
      this.trackMedianLineHeight,
      Math.min(stageRect.sx, stageRect.sy),
      dpr,
      layout?.targetNormalFontPx,
    );
    const layoutKey = layout
      ? `${Math.round(layout.bottomSafePx)}:${Math.round(layout.topSafePx || 0)}:${Math.round(layout.liftPx || 0)}:${Math.round(trackScaleNorm * 100)}:${layout.normalizePosition !== false ? 1 : 0}`
      : "raw";
    const renderKey = `${cue.id}|${targetW}x${targetH}|${this.scaleFactor}|${layoutKey}`;
    if (this.activeRenderKey === renderKey && !sizeChanged && !this.canvas.hidden) {
      return cue;
    }

    this.activeRenderKey = renderKey;
    this.canvas.hidden = false;
    this.ctx.clearRect(0, 0, targetW, targetH);
    this.ctx.imageSmoothingEnabled = true;
    this.ctx.imageSmoothingQuality = "high";

    const activeItems: Array<{
      surface: HTMLCanvasElement;
      srcX: number;
      srcY: number;
      srcW: number;
      srcH: number;
      placement: PgsPlacementItem;
    }> = [];
    for (let i = 0; i < cue.items.length && i < surfaces.length; i += 1) {
      const item = cue.items[i];
      const entry = surfaces[i];
      if (!entry) continue;
      const surf = entry.canvas;
      const srcX = item.crop ? Math.max(0, Math.min(surf.width, item.crop.x)) : 0;
      const srcY = item.crop ? Math.max(0, Math.min(surf.height, item.crop.y)) : 0;
      const srcW = item.crop ? Math.max(0, Math.min(surf.width - srcX, item.crop.w)) : surf.width;
      const srcH = item.crop ? Math.max(0, Math.min(surf.height - srcY, item.crop.h)) : surf.height;
      if (srcW <= 0 || srcH <= 0) continue;
      let visibleBounds: PgsVisibleBounds | null = null;
      if (entry.visibleBounds) {
        const minX = Math.max(0, entry.visibleBounds.minX - srcX);
        const minY = Math.max(0, entry.visibleBounds.minY - srcY);
        const maxX = Math.min(srcW, entry.visibleBounds.maxX - srcX);
        const maxY = Math.min(srcH, entry.visibleBounds.maxY - srcY);
        if (maxX > minX && maxY > minY) {
          visibleBounds = { minX, minY, maxX, maxY };
        }
      }
      activeItems.push({
        surface: surf,
        srcX,
        srcY,
        srcW,
        srcH,
        placement: { x: item.x, y: item.y, w: srcW, h: srcH, visibleBounds },
      });
    }
    const { rects, bottomCueHeightCssPx } = computePgsCuePlacements(
      activeItems.map((entry) => entry.placement),
      cue.screenWidth,
      cue.screenHeight,
      stageRect,
      targetW,
      targetH,
      dpr,
      this.scaleFactor,
      layout,
      trackScaleNorm,
    );
    this.lastBottomCueHeightCssPx = bottomCueHeightCssPx;
    for (let i = 0; i < activeItems.length; i += 1) {
      const entry = activeItems[i];
      const draw = rects[i];
      this.ctx.drawImage(
        entry.surface,
        entry.srcX,
        entry.srcY,
        entry.srcW,
        entry.srcH,
        draw.drawX,
        draw.drawY,
        draw.drawW,
        draw.drawH,
      );
    }
    return cue;
  }
}
