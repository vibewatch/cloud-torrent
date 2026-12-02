export interface CodecSupportDetail {
  supported: boolean;
  hardwareAccelerated: boolean;
  mseSupported: boolean;
  webCodecsSupported: boolean;
}

export interface BrowserMediaCapabilities {
  probed: boolean;
  webgpu: boolean;
  webgpuAdapter: string;
  webgl2: boolean;
  webCodecs: boolean;
  hdrDisplay: boolean;
  p3Gamut: boolean;
  hevc8: CodecSupportDetail;
  hevc10: CodecSupportDetail;
  dolbyVision: CodecSupportDetail;
  av1: CodecSupportDetail;
  vp9Hdr: CodecSupportDetail;
  audio: {
    aac: boolean;
    opus: boolean;
    flac: boolean;
    ac3: boolean;
    eac3: boolean;
  };
}

interface ManagedMediaSourceCtor {
  isTypeSupported?: (mime: string) => boolean;
}

interface VideoDecoderGlobal {
  isConfigSupported?: (config: {
    codec: string;
    codedWidth?: number;
    codedHeight?: number;
    hardwareAcceleration?: 'prefer-hardware' | 'prefer-software' | 'no-preference';
  }) => Promise<{ supported?: boolean }>;
}

const HEVC_8_MIMES = [
  'video/mp4; codecs="hvc1.1.6.L120.90"',
  'video/mp4; codecs="hev1.1.6.L120.90"',
  'video/mp4; codecs="hvc1.1.6.L93.B0"',
  'video/mp4; codecs="hev1.1.6.L93.B0"',
];

const HEVC_10_MIMES = [
  'video/mp4; codecs="hvc1.2.4.L153.B0"',
  'video/mp4; codecs="hev1.2.4.L153.B0"',
  'video/mp4; codecs="hvc1.2.4.L120.90"',
];

const DOVI_MIMES = [
  'video/mp4; codecs="dvh1.05.06"',
  'video/mp4; codecs="dvhe.05.06"',
  'video/mp4; codecs="dvh1.08.06"',
];

const AV1_MIMES = [
  'video/mp4; codecs="av01.0.08M.08"',
  'video/mp4; codecs="av01.0.12M.10"',
  'video/webm; codecs="av01.0.08M.08"',
];

const VP9_HDR_MIMES = [
  'video/webm; codecs="vp09.02.10.10.01.09.16.09.01"',
  'video/mp4; codecs="vp09.02.10.10"',
];

function checkMseOrNativeHlsMime(mimes: readonly string[]): boolean {
  try {
    const ms = typeof MediaSource !== 'undefined' ? MediaSource : undefined;
    if (ms && typeof ms.isTypeSupported === 'function') {
      if (mimes.some(m => ms.isTypeSupported(m))) return true;
    }
    const mms = typeof globalThis !== 'undefined'
      ? (globalThis as unknown as { ManagedMediaSource?: ManagedMediaSourceCtor }).ManagedMediaSource
      : undefined;
    if (mms && typeof mms.isTypeSupported === 'function') {
      if (mimes.some(m => mms.isTypeSupported!(m))) return true;
    }
    // Safari on iOS/macOS supports fMP4 HLS natively on <video> even when MediaSource is gated behind ManagedMediaSource.
    if (typeof document !== 'undefined') {
      const probeEl = document.createElement('video');
      const nativeHls = probeEl.canPlayType('application/vnd.apple.mpegurl') !== '';
      if (nativeHls && mimes.some(m => probeEl.canPlayType(m) !== '')) {
        return true;
      }
    }
  } catch { /* ignore */ }
  return false;
}

function checkElementCanPlay(mimes: readonly string[]): boolean {
  try {
    if (typeof document === 'undefined') return false;
    const probeEl = document.createElement('video');
    return mimes.some(m => probeEl.canPlayType(m) !== '');
  } catch {
    return false;
  }
}

export function checkAudioCodecSupport(codec: string): boolean {
  const lower = codec.trim().toLowerCase();
  const mimeMap: Record<string, string[]> = {
    aac: ['audio/mp4; codecs="mp4a.40.2"', 'audio/aac'],
    mp3: ['audio/mpeg'],
    mp2: ['audio/mpeg'],
    opus: ['audio/webm; codecs="opus"', 'audio/ogg; codecs="opus"', 'audio/mp4; codecs="opus"'],
    vorbis: ['audio/ogg; codecs="vorbis"', 'audio/webm; codecs="vorbis"'],
    flac: ['audio/flac', 'audio/mp4; codecs="flac"'],
    alac: ['audio/mp4; codecs="alac"'],
    pcm: ['audio/wav'],
    ac3: ['audio/mp4; codecs="ac-3"', 'video/mp4; codecs="ac-3"'],
    eac3: ['audio/mp4; codecs="ec-3"', 'video/mp4; codecs="ec-3"'],
  };
  const candidates = mimeMap[lower] || (lower.startsWith('pcm_') ? mimeMap.pcm : undefined);
  if (!candidates) return false;
  return checkMseOrNativeHlsMime(candidates) || checkElementCanPlay(candidates);
}

function buildInitialCapabilities(): BrowserMediaCapabilities {
  const hevc8Mse = checkMseOrNativeHlsMime(HEVC_8_MIMES);
  const hevc8Elem = checkElementCanPlay(HEVC_8_MIMES);
  const hevc10Mse = checkMseOrNativeHlsMime(HEVC_10_MIMES);
  const hevc10Elem = checkElementCanPlay(HEVC_10_MIMES);
  const doviMse = checkMseOrNativeHlsMime(DOVI_MIMES);
  const doviElem = checkElementCanPlay(DOVI_MIMES);
  const av1Mse = checkMseOrNativeHlsMime(AV1_MIMES);
  const av1Elem = checkElementCanPlay(AV1_MIMES);
  const vp9Mse = checkMseOrNativeHlsMime(VP9_HDR_MIMES);
  const vp9Elem = checkElementCanPlay(VP9_HDR_MIMES);

  let hasWebGl2 = false;
  try {
    if (typeof document !== 'undefined') {
      const c = document.createElement('canvas');
      hasWebGl2 = Boolean(c.getContext('webgl2'));
    }
  } catch { /* ignore */ }

  const hasWebGpu = typeof navigator !== 'undefined' && 'gpu' in navigator;
  const hasWebCodecs = typeof globalThis !== 'undefined' && 'VideoDecoder' in globalThis;
  const hdrDisplay = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia('(dynamic-range: high)').matches
    : false;
  const p3Gamut = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia('(color-gamut: p3)').matches
    : false;

  return {
    probed: false,
    webgpu: hasWebGpu,
    webgpuAdapter: '',
    webgl2: hasWebGl2,
    webCodecs: hasWebCodecs,
    hdrDisplay,
    p3Gamut,
    hevc8: {
      supported: hevc8Mse || hevc8Elem,
      hardwareAccelerated: false,
      mseSupported: hevc8Mse,
      webCodecsSupported: false,
    },
    hevc10: {
      supported: hevc10Mse || hevc10Elem,
      hardwareAccelerated: false,
      mseSupported: hevc10Mse,
      webCodecsSupported: false,
    },
    dolbyVision: {
      supported: doviMse || doviElem,
      hardwareAccelerated: false,
      mseSupported: doviMse,
      webCodecsSupported: false,
    },
    av1: {
      supported: av1Mse || av1Elem,
      hardwareAccelerated: false,
      mseSupported: av1Mse,
      webCodecsSupported: false,
    },
    vp9Hdr: {
      supported: vp9Mse || vp9Elem,
      hardwareAccelerated: false,
      mseSupported: vp9Mse,
      webCodecsSupported: false,
    },
    audio: {
      aac: checkAudioCodecSupport('aac'),
      opus: checkAudioCodecSupport('opus'),
      flac: checkAudioCodecSupport('flac'),
      ac3: checkAudioCodecSupport('ac3'),
      eac3: checkAudioCodecSupport('eac3'),
    },
  };
}

let cachedCaps: BrowserMediaCapabilities | null = null;
let probeInFlight: Promise<BrowserMediaCapabilities> | null = null;
let displayWatcherAttached = false;
const listeners = new Set<(caps: BrowserMediaCapabilities) => void>();

function notifyCapabilitiesListeners(caps: BrowserMediaCapabilities): void {
  for (const cb of listeners) {
    try { cb(caps); } catch { /* ignore */ }
  }
}

function attachDisplayRangeWatchers(): void {
  if (displayWatcherAttached || typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
  displayWatcherAttached = true;
  try {
    const hdrQuery = window.matchMedia('(dynamic-range: high)');
    const p3Query = window.matchMedia('(color-gamut: p3)');
    const syncDisplay = (): void => {
      if (!cachedCaps) return;
      const nextHdr = hdrQuery.matches;
      const nextP3 = p3Query.matches;
      if (cachedCaps.hdrDisplay === nextHdr && cachedCaps.p3Gamut === nextP3) return;
      cachedCaps = { ...cachedCaps, hdrDisplay: nextHdr, p3Gamut: nextP3 };
      notifyCapabilitiesListeners(cachedCaps);
    };
    hdrQuery.addEventListener?.('change', syncDisplay);
    p3Query.addEventListener?.('change', syncDisplay);
  } catch { /* ignore */ }
}

export function getBrowserMediaCapabilities(): BrowserMediaCapabilities {
  if (!cachedCaps) {
    cachedCaps = buildInitialCapabilities();
  }
  attachDisplayRangeWatchers();
  return cachedCaps;
}

export function subscribeBrowserMediaCapabilities(listener: (caps: BrowserMediaCapabilities) => void): () => void {
  listeners.add(listener);
  if (cachedCaps && !cachedCaps.probed) {
    void probeBrowserMediaCapabilities();
  } else if (!cachedCaps) {
    void probeBrowserMediaCapabilities();
  }
  return () => { listeners.delete(listener); };
}

async function probeMediaCapDecode(
  contentType: string,
  width: number,
  height: number,
  hdr = false,
): Promise<{ supported: boolean; mseSupported: boolean; powerEfficient: boolean }> {
  try {
    if (typeof navigator === 'undefined' || !navigator.mediaCapabilities?.decodingInfo) {
      return { supported: false, mseSupported: false, powerEfficient: false };
    }
    const videoConfig: VideoConfiguration = {
      contentType,
      width,
      height,
      bitrate: width >= 3840 ? 25_000_000 : 8_000_000,
      framerate: 24,
      ...(hdr ? { transferFunction: 'pq' as TransferFunction, colorGamut: 'rec2020' as ColorGamut } : {}),
    };
    const info = await navigator.mediaCapabilities.decodingInfo({
      type: 'media-source',
      video: videoConfig,
    });
    if (info.supported) {
      return { supported: true, mseSupported: true, powerEfficient: Boolean(info.powerEfficient) };
    }
    const fileInfo = await navigator.mediaCapabilities.decodingInfo({
      type: 'file',
      video: videoConfig,
    });
    return {
      supported: Boolean(fileInfo.supported),
      mseSupported: false,
      powerEfficient: Boolean(fileInfo.powerEfficient),
    };
  } catch {
    return { supported: false, mseSupported: false, powerEfficient: false };
  }
}

async function probeWebCodecsHardware(codec: string, width: number, height: number): Promise<{ supported: boolean; hw: boolean }> {
  try {
    const vd = (globalThis as unknown as { VideoDecoder?: VideoDecoderGlobal }).VideoDecoder;
    if (!vd || typeof vd.isConfigSupported !== 'function') {
      return { supported: false, hw: false };
    }
    const hwRes = await vd.isConfigSupported({
      codec,
      codedWidth: width,
      codedHeight: height,
      hardwareAcceleration: 'prefer-hardware',
    });
    if (hwRes?.supported) {
      return { supported: true, hw: true };
    }
    const anyRes = await vd.isConfigSupported({
      codec,
      codedWidth: width,
      codedHeight: height,
      hardwareAcceleration: 'no-preference',
    });
    return { supported: Boolean(anyRes?.supported), hw: false };
  } catch {
    return { supported: false, hw: false };
  }
}

export async function probeBrowserMediaCapabilities(): Promise<BrowserMediaCapabilities> {
  const base = getBrowserMediaCapabilities();
  if (base.probed) return base;
  if (probeInFlight) return probeInFlight;

  probeInFlight = (async () => {
    const [
      hevc8Mc,
      hevc10Mc,
      doviMc,
      av1Mc,
      vp9Mc,
      hevc8Wc,
      hevc10Wc,
      doviWc,
      av1Wc,
      webgpuCheck,
    ] = await Promise.all([
      probeMediaCapDecode('video/mp4; codecs="hvc1.1.6.L120.90"', 1920, 1080, false),
      probeMediaCapDecode('video/mp4; codecs="hvc1.2.4.L153.B0"', 3840, 2160, true),
      probeMediaCapDecode('video/mp4; codecs="dvh1.05.06"', 3840, 2160, true),
      probeMediaCapDecode('video/mp4; codecs="av01.0.08M.08"', 1920, 1080, false),
      probeMediaCapDecode('video/webm; codecs="vp09.02.10.10.01.09.16.09.01"', 3840, 2160, true),
      probeWebCodecsHardware('hvc1.1.6.L120.90', 1920, 1080),
      probeWebCodecsHardware('hvc1.2.4.L153.B0', 3840, 2160),
      probeWebCodecsHardware('dvh1.05.06', 3840, 2160),
      probeWebCodecsHardware('av01.0.08M.08', 1920, 1080),
      (async (): Promise<{ ok: boolean; adapterName: string }> => {
        try {
          const gpu = (navigator as unknown as {
            gpu?: {
              requestAdapter?: (opts?: { powerPreference?: string }) => Promise<{
                info?: { vendor?: string; architecture?: string; description?: string };
                requestDevice?: () => Promise<{ destroy?: () => void }>;
              } | null>;
            };
          }).gpu;
          if (!gpu?.requestAdapter) return { ok: false, adapterName: '' };
          const adapter = await gpu.requestAdapter({ powerPreference: 'high-performance' });
          if (!adapter) return { ok: false, adapterName: '' };
          const info = adapter.info;
          const label = [info?.description || info?.vendor, info?.architecture].filter(Boolean).join(' · ');
          return { ok: true, adapterName: label };
        } catch {
          return { ok: false, adapterName: '' };
        }
      })(),
    ]);

    const updated: BrowserMediaCapabilities = {
      ...base,
      probed: true,
      webgpu: webgpuCheck.ok,
      webgpuAdapter: webgpuCheck.adapterName,
      hdrDisplay: typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(dynamic-range: high)').matches
        : base.hdrDisplay,
      p3Gamut: typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(color-gamut: p3)').matches
        : base.p3Gamut,
      hevc8: {
        supported: base.hevc8.supported || hevc8Mc.supported || hevc8Wc.supported,
        hardwareAccelerated: hevc8Mc.powerEfficient || hevc8Wc.hw,
        mseSupported: base.hevc8.mseSupported || hevc8Mc.mseSupported,
        webCodecsSupported: hevc8Wc.supported,
      },
      hevc10: {
        supported: base.hevc10.supported || hevc10Mc.supported || hevc10Wc.supported,
        hardwareAccelerated: hevc10Mc.powerEfficient || hevc10Wc.hw,
        mseSupported: base.hevc10.mseSupported || hevc10Mc.mseSupported,
        webCodecsSupported: hevc10Wc.supported,
      },
      dolbyVision: {
        supported: base.dolbyVision.supported || doviMc.supported || doviWc.supported,
        hardwareAccelerated: doviMc.powerEfficient || doviWc.hw,
        mseSupported: base.dolbyVision.mseSupported || doviMc.mseSupported,
        webCodecsSupported: doviWc.supported,
      },
      av1: {
        supported: base.av1.supported || av1Mc.supported || av1Wc.supported,
        hardwareAccelerated: av1Mc.powerEfficient || av1Wc.hw,
        mseSupported: base.av1.mseSupported || av1Mc.mseSupported,
        webCodecsSupported: av1Wc.supported,
      },
      vp9Hdr: {
        supported: base.vp9Hdr.supported || vp9Mc.supported,
        hardwareAccelerated: vp9Mc.powerEfficient,
        mseSupported: base.vp9Hdr.mseSupported || vp9Mc.mseSupported,
        webCodecsSupported: false,
      },
    };
    cachedCaps = updated;
    for (const cb of listeners) {
      try { cb(updated); } catch { /* ignore */ }
    }
    return updated;
  })();

  return probeInFlight;
}
