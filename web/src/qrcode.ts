// Compact, zero-dependency ISO/IEC 18004 QR Code (Byte mode, ECC Level L, Versions 1-10)
// SVG generator used for Mobile Pairing links (cloudtorrent://connect?...).

const EXP = new Uint8Array(512);
const LOG = new Uint8Array(256);
{
  let x = 1;
  for (let i = 0; i < 255; i++) {
    EXP[i] = x;
    EXP[i + 255] = x;
    LOG[x] = i;
    x <<= 1;
    if (x & 0x100) x ^= 0x11d;
  }
}

function gfMul(a: number, b: number): number {
  return a === 0 || b === 0 ? 0 : EXP[LOG[a] + LOG[b]];
}

function rsGenerator(degree: number): Uint8Array {
  let poly = new Uint8Array([1]);
  for (let i = 0; i < degree; i++) {
    const next = new Uint8Array(poly.length + 1);
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j];
      next[j + 1] ^= gfMul(poly[j], EXP[i]);
    }
    poly = next;
  }
  return poly;
}

function rsRemainder(data: Uint8Array, ecLen: number): Uint8Array {
  const gen = rsGenerator(ecLen);
  const rem = new Uint8Array(ecLen);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ rem[0];
    rem.copyWithin(0, 1);
    rem[ecLen - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < ecLen; j++) {
        rem[j] ^= gfMul(gen[j + 1], factor);
      }
    }
  }
  return rem;
}

interface VersionSpec {
  ver: number;
  size: number;
  dataCodewords: number;
  ecPerBlock: number;
  blocks1: number;
  data1: number;
  blocks2: number;
  data2: number;
  align: number[];
}

// ECC Level L specifications for QR Versions 1..10 (up to 271 UTF-8 bytes)
const VERSIONS: VersionSpec[] = [
  { ver: 1, size: 21, dataCodewords: 19, ecPerBlock: 7, blocks1: 1, data1: 19, blocks2: 0, data2: 0, align: [] },
  { ver: 2, size: 25, dataCodewords: 34, ecPerBlock: 10, blocks1: 1, data1: 34, blocks2: 0, data2: 0, align: [6, 18] },
  { ver: 3, size: 29, dataCodewords: 55, ecPerBlock: 15, blocks1: 1, data1: 55, blocks2: 0, data2: 0, align: [6, 22] },
  { ver: 4, size: 33, dataCodewords: 80, ecPerBlock: 20, blocks1: 1, data1: 80, blocks2: 0, data2: 0, align: [6, 26] },
  { ver: 5, size: 37, dataCodewords: 108, ecPerBlock: 26, blocks1: 1, data1: 108, blocks2: 0, data2: 0, align: [6, 30] },
  { ver: 6, size: 41, dataCodewords: 136, ecPerBlock: 18, blocks1: 2, data1: 68, blocks2: 0, data2: 0, align: [6, 34] },
  { ver: 7, size: 45, dataCodewords: 156, ecPerBlock: 20, blocks1: 2, data1: 78, blocks2: 0, data2: 0, align: [6, 22, 38] },
  { ver: 8, size: 49, dataCodewords: 194, ecPerBlock: 24, blocks1: 2, data1: 97, blocks2: 0, data2: 0, align: [6, 24, 42] },
  { ver: 9, size: 53, dataCodewords: 232, ecPerBlock: 30, blocks1: 2, data1: 116, blocks2: 0, data2: 0, align: [6, 26, 46] },
  { ver: 10, size: 57, dataCodewords: 274, ecPerBlock: 18, blocks1: 2, data1: 68, blocks2: 2, data2: 69, align: [6, 28, 50] },
];

const VERSION_INFO: Record<number, number> = {
  7: 0x07c94, 8: 0x085bc, 9: 0x09a99, 10: 0x0a4d3,
};

// Format info for ECC Level L (01) and Mask 0..7, pre-XORed with 0x5412
const FORMAT_INFO_L = [0x77c4, 0x72f3, 0x7daa, 0x789d, 0x662f, 0x6318, 0x6c41, 0x6976];

export function generateQrMatrix(text: string): boolean[][] {
  const bytes = new TextEncoder().encode(text);
  const spec = VERSIONS.find(v => {
    const countBits = v.ver <= 9 ? 8 : 16;
    const totalBits = 4 + countBits + bytes.length * 8;
    return Math.ceil(totalBits / 8) <= v.dataCodewords;
  });
  if (!spec) {
    throw new Error('QR payload exceeds supported length');
  }

  const bits: number[] = [];
  const pushBits = (val: number, len: number) => {
    for (let i = len - 1; i >= 0; i--) bits.push((val >> i) & 1);
  };
  pushBits(0b0100, 4); // Byte mode
  pushBits(bytes.length, spec.ver <= 9 ? 8 : 16);
  for (const b of bytes) pushBits(b, 8);
  const maxBits = spec.dataCodewords * 8;
  for (let i = 0; i < 4 && bits.length < maxBits; i++) bits.push(0);
  while (bits.length % 8 !== 0) bits.push(0);
  const data = new Uint8Array(spec.dataCodewords);
  for (let i = 0; i < bits.length / 8; i++) {
    let byte = 0;
    for (let j = 0; j < 8; j++) byte = (byte << 1) | bits[i * 8 + j];
    data[i] = byte;
  }
  const padBytes = [0xec, 0x11];
  for (let i = bits.length / 8, p = 0; i < spec.dataCodewords; i++, p ^= 1) {
    data[i] = padBytes[p];
  }

  const blocks: Uint8Array[] = [];
  const ecs: Uint8Array[] = [];
  let offset = 0;
  for (let i = 0; i < spec.blocks1; i++) {
    const blk = data.slice(offset, offset + spec.data1);
    offset += spec.data1;
    blocks.push(blk);
    ecs.push(rsRemainder(blk, spec.ecPerBlock));
  }
  for (let i = 0; i < spec.blocks2; i++) {
    const blk = data.slice(offset, offset + spec.data2);
    offset += spec.data2;
    blocks.push(blk);
    ecs.push(rsRemainder(blk, spec.ecPerBlock));
  }

  const stream: number[] = [];
  const maxDataLen = Math.max(spec.data1, spec.data2);
  for (let i = 0; i < maxDataLen; i++) {
    for (const blk of blocks) if (i < blk.length) stream.push(blk[i]);
  }
  for (let i = 0; i < spec.ecPerBlock; i++) {
    for (const ec of ecs) stream.push(ec[i]);
  }

  const n = spec.size;
  const mod: boolean[][] = Array.from({ length: n }, () => Array<boolean>(n).fill(false));
  const fixed: boolean[][] = Array.from({ length: n }, () => Array<boolean>(n).fill(false));
  const setFixed = (r: number, c: number, dark: boolean) => {
    if (r >= 0 && r < n && c >= 0 && c < n) {
      mod[r][c] = dark;
      fixed[r][c] = true;
    }
  };

  const drawFinder = (r0: number, c0: number) => {
    for (let dr = -1; dr <= 7; dr++) {
      for (let dc = -1; dc <= 7; dc++) {
        const dark = dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6 &&
          (dr === 0 || dr === 6 || dc === 0 || dc === 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4));
        setFixed(r0 + dr, c0 + dc, dark);
      }
    }
  };
  drawFinder(0, 0);
  drawFinder(0, n - 7);
  drawFinder(n - 7, 0);

  for (let i = 8; i < n - 8; i++) {
    setFixed(6, i, i % 2 === 0);
    setFixed(i, 6, i % 2 === 0);
  }
  setFixed(n - 8, 8, true);

  for (const r of spec.align) {
    for (const c of spec.align) {
      if (fixed[r][c]) continue;
      for (let dr = -2; dr <= 2; dr++) {
        for (let dc = -2; dc <= 2; dc++) {
          const dark = Math.max(Math.abs(dr), Math.abs(dc)) !== 1;
          setFixed(r + dr, c + dc, dark);
        }
      }
    }
  }

  // Reserve format info cells
  for (let i = 0; i <= 8; i++) {
    if (i !== 6) { fixed[8][i] = true; fixed[i][8] = true; }
  }
  for (let i = n - 8; i < n; i++) {
    fixed[8][i] = true;
    fixed[i][8] = true;
  }

  // Version info for versions >= 7
  const vInfo = VERSION_INFO[spec.ver];
  if (vInfo != null) {
    for (let i = 0; i < 18; i++) {
      const bit = ((vInfo >> i) & 1) === 1;
      const r = Math.floor(i / 3);
      const c = n - 11 + (i % 3);
      setFixed(r, c, bit);
      setFixed(c, r, bit);
    }
  }

  // Place data bits with mask 0 ((r + c) % 2 === 0)
  let bitIdx = 0;
  let upward = true;
  for (let col = n - 1; col > 0; col -= 2) {
    if (col === 6) col--;
    for (let step = 0; step < n; step++) {
      const row = upward ? n - 1 - step : step;
      for (let dc = 0; dc < 2; dc++) {
        const c = col - dc;
        if (fixed[row][c]) continue;
        let dark = false;
        if (bitIdx < stream.length * 8) {
          dark = ((stream[bitIdx >> 3] >> (7 - (bitIdx & 7))) & 1) === 1;
        }
        bitIdx++;
        if ((row + c) % 2 === 0) dark = !dark;
        mod[row][c] = dark;
      }
    }
    upward = !upward;
  }

  // Write format info for ECC-L, Mask 0
  const fmt = FORMAT_INFO_L[0];
  const fbit = (i: number) => ((fmt >> i) & 1) === 1;
  for (let i = 0; i <= 5; i++) mod[8][i] = fbit(14 - i);
  mod[8][7] = fbit(8);
  mod[8][8] = fbit(7);
  mod[7][8] = fbit(6);
  for (let i = 0; i <= 5; i++) mod[5 - i][8] = fbit(5 - i);
  for (let i = 0; i <= 7; i++) mod[8][n - 1 - i] = fbit(i);
  for (let i = 0; i <= 6; i++) mod[n - 7 + i][8] = fbit(14 - i);

  return mod;
}

export function qrCodeToSvg(text: string, quietZone = 3): string {
  const m = generateQrMatrix(text);
  const n = m.length;
  const total = n + quietZone * 2;
  let d = '';
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      if (m[r][c]) {
        d += `M${c + quietZone},${r + quietZone}h1v1h-1z`;
      }
    }
  }
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${total} ${total}" role="img" aria-label="QR Code" shape-rendering="crispEdges"><rect width="${total}" height="${total}" fill="#ffffff"/><path d="${d}" fill="#111111"/></svg>`;
}
