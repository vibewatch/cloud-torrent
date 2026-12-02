export type GpuBackendKind = 'overlay' | 'webgpu' | 'webgl2' | 'css';
export type VideoProjectionMode = 'flat' | 'vr360' | 'vr180';

export interface DecodedFrameMetadata {
  pixelFormat: string;
  colorPrimaries: string;
  transfer: string;
  isHdr: boolean;
}

export function inspectHardwareVideoFrame(video: HTMLVideoElement): DecodedFrameMetadata | null {
  try {
    const VideoFrameCtor = (globalThis as unknown as {
      VideoFrame?: new (source: HTMLVideoElement) => {
        format?: string | null;
        colorSpace?: { primaries?: string | null; transfer?: string | null };
        close: () => void;
      };
    }).VideoFrame;
    if (typeof VideoFrameCtor !== 'function' || video.readyState < 2 || video.videoWidth <= 0) {
      return null;
    }
    const frame = new VideoFrameCtor(video);
    try {
      const pixelFormat = frame.format || '';
      const colorPrimaries = frame.colorSpace?.primaries || '';
      const transfer = frame.colorSpace?.transfer || '';
      const isHdr = transfer === 'smpte2084' || transfer === 'hlg' || colorPrimaries === 'bt2020' || pixelFormat.includes('10');
      return { pixelFormat, colorPrimaries, transfer, isHdr };
    } finally {
      frame.close();
    }
  } catch {
    return null;
  }
}

export interface VideoShaderParams {
  brightness: number;
  contrast: number;
  saturation: number;
  warmth: number;
  casStrength: number;
  deband: boolean;
  hdrToneMap: boolean;
  superRes: boolean;
  projection?: VideoProjectionMode;
  yaw?: number;
  pitch?: number;
  fov?: number;
}

export const DEFAULT_SHADER_PARAMS: VideoShaderParams = {
  brightness: 100,
  contrast: 100,
  saturation: 100,
  warmth: 0,
  casStrength: 0,
  deband: false,
  hdrToneMap: false,
  superRes: false,
  projection: 'flat',
  yaw: 0,
  pitch: 0,
  fov: 90,
};

export function needsShaderPass(p: VideoShaderParams): boolean {
  return (
    (p.projection != null && p.projection !== 'flat') ||
    p.casStrength > 0.001 ||
    p.deband ||
    p.hdrToneMap ||
    p.superRes ||
    Math.abs(p.brightness - 100) > 0.1 ||
    Math.abs(p.contrast - 100) > 0.1 ||
    Math.abs(p.saturation - 100) > 0.1 ||
    Math.abs(p.warmth) > 0.001
  );
}

// Minimal strict WebGPU interfaces so tsconfig needs no external @webgpu/types dependency.
interface WGpuBindGroup {}
interface WGpuBindGroupLayout {}
interface WGpuShaderModule {}
interface WGpuSampler {}
interface WGpuBuffer {
  destroy(): void;
}
interface WGpuRenderPipeline {
  getBindGroupLayout(index: number): WGpuBindGroupLayout;
}
interface WGpuRenderPassEncoder {
  setPipeline(pipeline: WGpuRenderPipeline): void;
  setBindGroup(index: number, bindGroup: WGpuBindGroup): void;
  draw(vertexCount: number): void;
  end(): void;
}
interface WGpuCommandEncoder {
  beginRenderPass(descriptor: {
    colorAttachments: {
      view: unknown;
      loadOp: 'clear';
      storeOp: 'store';
      clearValue: { r: number; g: number; b: number; a: number };
    }[];
  }): WGpuRenderPassEncoder;
  finish(): unknown;
}
interface WGpuQueue {
  writeBuffer(buffer: WGpuBuffer, bufferOffset: number, data: Float32Array | ArrayBuffer): void;
  submit(commandBuffers: unknown[]): void;
}
interface WGpuDevice {
  readonly queue: WGpuQueue;
  readonly lost: Promise<unknown>;
  readonly limits?: { readonly maxTextureDimension2D?: number };
  createShaderModule(descriptor: { code: string }): WGpuShaderModule;
  createSampler(descriptor: { magFilter: 'linear'; minFilter: 'linear'; addressModeU: 'clamp-to-edge'; addressModeV: 'clamp-to-edge' }): WGpuSampler;
  createBuffer(descriptor: { size: number; usage: number }): WGpuBuffer;
  createRenderPipeline(descriptor: unknown): WGpuRenderPipeline;
  importExternalTexture(descriptor: { source: HTMLVideoElement }): unknown;
  createBindGroup(descriptor: { layout: WGpuBindGroupLayout; entries: { binding: number; resource: unknown }[] }): WGpuBindGroup;
  createCommandEncoder(): WGpuCommandEncoder;
  destroy(): void;
}
interface WGpuAdapter {
  requestDevice(): Promise<WGpuDevice>;
}
interface WGpuCanvasContext {
  configure(configuration: {
    device: WGpuDevice;
    format: string;
    alphaMode: 'opaque';
    colorSpace?: 'srgb' | 'display-p3';
    toneMapping?: { mode: 'standard' | 'extended' };
  }): void;
  unconfigure(): void;
  getCurrentTexture(): { createView(): unknown };
}
interface NavigatorGpu {
  getPreferredCanvasFormat(): string;
  requestAdapter(options?: { powerPreference?: 'high-performance' | 'low-power' }): Promise<WGpuAdapter | null>;
}

type VideoFrameCallback = (now: number, metadata: { presentedFrames: number; mediaTime: number }) => void;
type VideoWithRVFC = HTMLVideoElement & {
  requestVideoFrameCallback?: (cb: VideoFrameCallback) => number;
  cancelVideoFrameCallback?: (handle: number) => void;
};

const GPUBufferUsageUniformCopyDst = 0x0040 | 0x0008; // UNIFORM | COPY_DST

const WGSL_SHADER = /* wgsl */ `
struct Params {
  srcSize: vec2<f32>,
  invSrcSize: vec2<f32>,
  brightness: f32,
  contrast: f32,
  saturation: f32,
  warmth: f32,
  casStrength: f32,
  deband: f32,
  hdrToneMap: f32,
  superRes: f32,
  frameSeed: f32,
  hdrHeadroom: f32,
  projMode: f32,
  yaw: f32,
  pitch: f32,
  tanHalfFov: f32,
  aspect: f32,
  pad0: f32,
};

struct VertexOut {
  @builtin(position) pos: vec4<f32>,
  @location(0) uv: vec2<f32>,
};

@group(0) @binding(0) var videoSampler: sampler;
@group(0) @binding(1) var videoTex: texture_external;
@group(0) @binding(2) var<uniform> u: Params;

@vertex
fn vsMain(@builtin(vertex_index) idx: u32) -> VertexOut {
  var out: VertexOut;
  let x = select(-1.0, 3.0, idx == 1u);
  let y = select(-1.0, 3.0, idx == 2u);
  out.pos = vec4<f32>(x, y, 0.0, 1.0);
  out.uv = vec2<f32>((x + 1.0) * 0.5, (1.0 - y) * 0.5);
  return out;
}

fn sampleVideo(uv: vec2<f32>) -> vec3<f32> {
  return textureSampleBaseClampToEdge(videoTex, videoSampler, clamp(uv, vec2<f32>(0.0), vec2<f32>(1.0))).rgb;
}

fn sampleCatmullRom5(uv: vec2<f32>, upper: vec3<f32>) -> vec3<f32> {
  let pos = uv * u.srcSize;
  let tc = floor(pos - 0.5) + 0.5;
  let f = pos - tc;
  let f2 = f * f;
  let f3 = f2 * f;
  let w0 = f2 - 0.5 * (f3 + f);
  let w1 = 1.5 * f3 - 2.5 * f2 + 1.0;
  let w3 = 0.5 * (f3 - f2);
  let w2 = 1.0 - w0 - w1 - w3;
  let w12 = w1 + w2;
  let tc0 = (tc - 1.0) * u.invSrcSize;
  let tc3 = (tc + 2.0) * u.invSrcSize;
  let tc12 = (tc + w2 / max(w12, vec2<f32>(1e-4))) * u.invSrcSize;
  let c0 = sampleVideo(vec2<f32>(tc12.x, tc0.y));
  let c1 = sampleVideo(vec2<f32>(tc0.x, tc12.y));
  let c2 = sampleVideo(vec2<f32>(tc12.x, tc12.y));
  let c3 = sampleVideo(vec2<f32>(tc3.x, tc12.y));
  let c4 = sampleVideo(vec2<f32>(tc12.x, tc3.y));
  let s0 = c0 * (w12.x * w0.y);
  let s1 = c1 * (w0.x * w12.y);
  let s2 = c2 * (w12.x * w12.y);
  let s3 = c3 * (w3.x * w12.y);
  let s4 = c4 * (w12.x * w3.y);
  let totalWeight = w12.x * w0.y + w0.x * w12.y + w12.x * w12.y + w3.x * w12.y + w12.x * w3.y;
  let bicubic = clamp((s0 + s1 + s2 + s3 + s4) / max(totalWeight, 1e-4), vec3<f32>(0.0), upper);
  let nbMin = min(min(min(c0, c1), min(c2, c3)), c4);
  let nbMax = max(max(max(c0, c1), max(c2, c3)), c4);
  return mix(bicubic, clamp(bicubic, nbMin, nbMax), 0.75);
}

fn acesFilm(x: vec3<f32>) -> vec3<f32> {
  let a = 2.51;
  let b = 0.03;
  let c = 2.43;
  let d = 0.59;
  let e = 0.14;
  return clamp((x * (a * x + b)) / (x * (c * x + d) + e), vec3<f32>(0.0), vec3<f32>(1.0));
}

fn acesToneMapNormalized(lin: vec3<f32>) -> vec3<f32> {
  let whiteScale = vec3<f32>(1.0) / max(acesFilm(vec3<f32>(1.18)), vec3<f32>(1e-4));
  return clamp(acesFilm(max(lin, vec3<f32>(0.0)) * 0.68) * whiteScale, vec3<f32>(0.0), vec3<f32>(1.0));
}

@fragment
fn fsMain(in: VertexOut) -> @location(0) vec4<f32> {
  var uv = in.uv;
  if (u.projMode > 0.5) {
    let ndc = vec2<f32>((in.uv.x * 2.0 - 1.0) * u.aspect * u.tanHalfFov, (1.0 - in.uv.y * 2.0) * u.tanHalfFov);
    let ray = normalize(vec3<f32>(ndc.x, ndc.y, 1.0));
    let cosP = cos(u.pitch);
    let sinP = sin(u.pitch);
    let y1 = ray.y * cosP - ray.z * sinP;
    let z1 = ray.y * sinP + ray.z * cosP;
    let cosY = cos(u.yaw);
    let sinY = sin(u.yaw);
    let x2 = ray.x * cosY + z1 * sinY;
    let z2 = -ray.x * sinY + z1 * cosY;
    if (u.projMode > 1.5 && z2 <= 0.0) {
      return vec4<f32>(0.0, 0.0, 0.0, 1.0);
    }
    let lon = atan2(x2, z2);
    let lat = asin(clamp(y1, -1.0, 1.0));
    let span = select(6.2831853, 3.14159265, u.projMode > 1.5);
    uv = vec2<f32>(lon / span + 0.5, 0.5 - lat / 3.14159265);
    if (uv.x < 0.0 || uv.x > 1.0 || uv.y < 0.0 || uv.y > 1.0) {
      return vec4<f32>(0.0, 0.0, 0.0, 1.0);
    }
  }

  let upper = vec3<f32>(max(1.0, u.hdrHeadroom));
  var col = select(sampleVideo(uv), sampleCatmullRom5(uv, upper), u.superRes > 0.5);

  if (u.casStrength > 0.001) {
    let n = sampleVideo(uv + vec2<f32>(0.0, -u.invSrcSize.y));
    let s = sampleVideo(uv + vec2<f32>(0.0,  u.invSrcSize.y));
    let w = sampleVideo(uv + vec2<f32>(-u.invSrcSize.x, 0.0));
    let e = sampleVideo(uv + vec2<f32>( u.invSrcSize.x, 0.0));
    let mn = min(min(min(n, s), min(w, e)), col);
    let mx = max(max(max(n, s), max(w, e)), col);
    let amp = sqrt(clamp(min(mn, max(upper - mx, vec3<f32>(0.0))) / max(mx, vec3<f32>(1e-4)), vec3<f32>(0.0), vec3<f32>(1.0)));
    let peak = -1.0 / mix(8.0, 4.6, u.casStrength);
    let wg = amp * peak;
    col = clamp((col + (n + s + w + e) * wg) / (vec3<f32>(1.0) + 4.0 * wg), vec3<f32>(0.0), upper);
  }

  if (u.deband > 0.5) {
    let ign = fract(52.9829189 * fract(dot(in.pos.xy + vec2<f32>(u.frameSeed), vec2<f32>(0.06711056, 0.00583715))));
    let ang = ign * 6.2831853;
    let dir = vec2<f32>(cos(ang), sin(ang)) * u.invSrcSize * 10.0;
    let avg = 0.25 * (
      sampleVideo(uv + dir) +
      sampleVideo(uv - dir) +
      sampleVideo(uv + vec2<f32>(-dir.y, dir.x)) +
      sampleVideo(uv + vec2<f32>(dir.y, -dir.x))
    );
    let diff = abs(col - avg);
    let maxDiff = max(diff.r, max(diff.g, diff.b));
    col = mix(avg, col, smoothstep(0.008, 0.026, maxDiff));
    col = col + vec3<f32>((ign - 0.5) * (1.5 / 255.0));
  }

  if (u.hdrToneMap > 0.5) {
    let lin = pow(max(col, vec3<f32>(0.0)), vec3<f32>(2.2));
    let mapped = acesToneMapNormalized(lin);
    let mappedLuma = dot(mapped, vec3<f32>(0.2126, 0.7152, 0.0722));
    let perceptual = clamp(mix(vec3<f32>(mappedLuma), mapped, 1.08), vec3<f32>(0.0), vec3<f32>(1.0));
    col = pow(perceptual, vec3<f32>(1.0 / 2.2));
  }

  col = col * u.brightness;
  col = (col - 0.5) * u.contrast + 0.5;
  col = col + vec3<f32>(u.warmth * 0.045, u.warmth * 0.012, -u.warmth * 0.055);
  let luma = dot(col, vec3<f32>(0.2126, 0.7152, 0.0722));
  col = clamp(mix(vec3<f32>(luma), col, u.saturation), vec3<f32>(0.0), upper);
  return vec4<f32>(col, 1.0);
}
`;

const GLSL_VS = `#version 300 es
out vec2 vUv;
void main() {
  float x = (gl_VertexID == 1) ? 3.0 : -1.0;
  float y = (gl_VertexID == 2) ? 3.0 : -1.0;
  gl_Position = vec4(x, y, 0.0, 1.0);
  vUv = vec2((x + 1.0) * 0.5, (1.0 - y) * 0.5);
}
`;

const GLSL_FS = `#version 300 es
precision highp float;
in vec2 vUv;
out vec4 fragColor;

uniform sampler2D uTex;
uniform vec2 uSrcSize;
uniform vec2 uInvSrcSize;
uniform vec4 uColor;      // x=brightness, y=contrast, z=saturation, w=warmth
uniform vec4 uEffects;    // x=casStrength, y=deband, z=hdrToneMap, w=superRes
uniform vec4 uProjection; // x=projMode, y=yaw, z=pitch, w=tanHalfFov
uniform float uAspect;
uniform float uFrameSeed;

vec3 sampleVideo(vec2 uv) {
  return texture(uTex, clamp(uv, 0.0, 1.0)).rgb;
}

vec3 sampleCatmullRom5(vec2 uv) {
  vec2 pos = uv * uSrcSize;
  vec2 tc = floor(pos - 0.5) + 0.5;
  vec2 f = pos - tc;
  vec2 f2 = f * f;
  vec2 f3 = f2 * f;
  vec2 w0 = f2 - 0.5 * (f3 + f);
  vec2 w1 = 1.5 * f3 - 2.5 * f2 + 1.0;
  vec2 w3 = 0.5 * (f3 - f2);
  vec2 w2 = 1.0 - w0 - w1 - w3;
  vec2 w12 = w1 + w2;
  vec2 tc0 = (tc - 1.0) * uInvSrcSize;
  vec2 tc3 = (tc + 2.0) * uInvSrcSize;
  vec2 tc12 = (tc + w2 / max(w12, vec2(1e-4))) * uInvSrcSize;
  vec3 c0 = sampleVideo(vec2(tc12.x, tc0.y));
  vec3 c1 = sampleVideo(vec2(tc0.x, tc12.y));
  vec3 c2 = sampleVideo(vec2(tc12.x, tc12.y));
  vec3 c3 = sampleVideo(vec2(tc3.x, tc12.y));
  vec3 c4 = sampleVideo(vec2(tc12.x, tc3.y));
  vec3 s0 = c0 * (w12.x * w0.y);
  vec3 s1 = c1 * (w0.x * w12.y);
  vec3 s2 = c2 * (w12.x * w12.y);
  vec3 s3 = c3 * (w3.x * w12.y);
  vec3 s4 = c4 * (w12.x * w3.y);
  float totalWeight = w12.x * w0.y + w0.x * w12.y + w12.x * w12.y + w3.x * w12.y + w12.x * w3.y;
  vec3 bicubic = clamp((s0 + s1 + s2 + s3 + s4) / max(totalWeight, 1e-4), 0.0, 1.0);
  vec3 nbMin = min(min(min(c0, c1), min(c2, c3)), c4);
  vec3 nbMax = max(max(max(c0, c1), max(c2, c3)), c4);
  return mix(bicubic, clamp(bicubic, nbMin, nbMax), 0.75);
}

vec3 acesFilm(vec3 x) {
  return clamp((x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14), 0.0, 1.0);
}

void main() {
  vec2 uv = vUv;
  if (uProjection.x > 0.5) {
    vec2 ndc = vec2((vUv.x * 2.0 - 1.0) * uAspect * uProjection.w, (1.0 - vUv.y * 2.0) * uProjection.w);
    vec3 ray = normalize(vec3(ndc.x, ndc.y, 1.0));
    float cosP = cos(uProjection.z);
    float sinP = sin(uProjection.z);
    float y1 = ray.y * cosP - ray.z * sinP;
    float z1 = ray.y * sinP + ray.z * cosP;
    float cosY = cos(uProjection.y);
    float sinY = sin(uProjection.y);
    float x2 = ray.x * cosY + z1 * sinY;
    float z2 = -ray.x * sinY + z1 * cosY;
    if (uProjection.x > 1.5 && z2 <= 0.0) {
      fragColor = vec4(0.0, 0.0, 0.0, 1.0);
      return;
    }
    float lon = atan(x2, z2);
    float lat = asin(clamp(y1, -1.0, 1.0));
    float span = (uProjection.x > 1.5) ? 3.14159265 : 6.2831853;
    uv = vec2(lon / span + 0.5, 0.5 - lat / 3.14159265);
    if (uv.x < 0.0 || uv.x > 1.0 || uv.y < 0.0 || uv.y > 1.0) {
      fragColor = vec4(0.0, 0.0, 0.0, 1.0);
      return;
    }
  }

  vec3 col = (uEffects.w > 0.5) ? sampleCatmullRom5(uv) : sampleVideo(uv);

  if (uEffects.x > 0.001) {
    vec3 n = sampleVideo(uv + vec2(0.0, -uInvSrcSize.y));
    vec3 s = sampleVideo(uv + vec2(0.0,  uInvSrcSize.y));
    vec3 w = sampleVideo(uv + vec2(-uInvSrcSize.x, 0.0));
    vec3 e = sampleVideo(uv + vec2( uInvSrcSize.x, 0.0));
    vec3 mn = min(min(min(n, s), min(w, e)), col);
    vec3 mx = max(max(max(n, s), max(w, e)), col);
    vec3 amp = sqrt(clamp(min(mn, 1.0 - mx) / max(mx, vec3(1e-4)), 0.0, 1.0));
    float peak = -1.0 / mix(8.0, 4.6, uEffects.x);
    vec3 wg = amp * peak;
    col = clamp((col + (n + s + w + e) * wg) / (1.0 + 4.0 * wg), 0.0, 1.0);
  }

  if (uEffects.y > 0.5) {
    float ign = fract(52.9829189 * fract(dot(gl_FragCoord.xy + vec2(uFrameSeed), vec2(0.06711056, 0.00583715))));
    float ang = ign * 6.2831853;
    vec2 dir = vec2(cos(ang), sin(ang)) * uInvSrcSize * 10.0;
    vec3 avg = 0.25 * (
      sampleVideo(uv + dir) +
      sampleVideo(uv - dir) +
      sampleVideo(uv + vec2(-dir.y, dir.x)) +
      sampleVideo(uv + vec2(dir.y, -dir.x))
    );
    vec3 diff = abs(col - avg);
    float maxDiff = max(diff.r, max(diff.g, diff.b));
    col = mix(avg, col, smoothstep(0.008, 0.026, maxDiff));
    col += vec3((ign - 0.5) * (1.5 / 255.0));
  }

  if (uEffects.z > 0.5) {
    vec3 lin = pow(max(col, vec3(0.0)), vec3(2.2));
    vec3 rec709 = vec3(
      dot(lin, vec3(1.3436, -0.2822, -0.0614)),
      dot(lin, vec3(-0.0653, 1.0758, -0.0105)),
      dot(lin, vec3(0.0028, -0.0196, 1.0168))
    );
    vec3 gamutAssisted = mix(lin, max(rec709, vec3(0.0)), 0.35);
    vec3 whiteScale = vec3(1.0) / max(acesFilm(vec3(1.18)), vec3(1e-4));
    vec3 mapped = clamp(acesFilm(gamutAssisted * 0.68) * whiteScale, 0.0, 1.0);
    col = pow(mapped, vec3(1.0 / 2.2));
  }

  col *= uColor.x;
  col = (col - 0.5) * uColor.y + 0.5;
  col += vec3(uColor.w * 0.045, uColor.w * 0.012, -uColor.w * 0.055);
  float luma = dot(col, vec3(0.2126, 0.7152, 0.0722));
  col = clamp(mix(vec3(luma), col, uColor.z), 0.0, 1.0);
  fragColor = vec4(col, 1.0);
}
`;

interface WebGpuState {
  device: WGpuDevice;
  ctx: WGpuCanvasContext;
  module: WGpuShaderModule;
  format: string;
  pipeline: WGpuRenderPipeline;
  sampler: WGpuSampler;
  uniformBuffer: WGpuBuffer;
  uniformData: Float32Array;
}

interface WebGl2State {
  gl: WebGL2RenderingContext;
  program: WebGLProgram;
  vao: WebGLVertexArrayObject;
  tex: WebGLTexture;
  uSrcSize: WebGLUniformLocation | null;
  uInvSrcSize: WebGLUniformLocation | null;
  uColor: WebGLUniformLocation | null;
  uEffects: WebGLUniformLocation | null;
  uProjection: WebGLUniformLocation | null;
  uAspect: WebGLUniformLocation | null;
  uFrameSeed: WebGLUniformLocation | null;
}

export class VideoGpuRenderer {
  readonly host: HTMLElement;
  readonly getVideo: () => HTMLVideoElement;
  readonly onBackendChange: () => void;
  canvas: HTMLCanvasElement | null = null;
  params: VideoShaderParams = { ...DEFAULT_SHADER_PARAMS };
  backend: GpuBackendKind = 'overlay';
  hwTier: 'webgpu' | 'webgl2' | 'css' | null = null;
  initPromise: Promise<void> | null = null;
  webgpu: WebGpuState | null = null;
  webgl2: WebGl2State | null = null;
  webgpuBlocked = false;
  running = false;
  rvfcHandle = 0;
  rvfcVideo: VideoWithRVFC | null = null;
  rafHandle = 0;
  frameCounter = 0;
  renderedFrames = 0;
  lastFrameTimeMs = 0;
  colorSpaceLabel = 'sRGB';
  inPiP = false;
  maxTexDim = 4096;

  constructor(host: HTMLElement, getVideo: () => HTMLVideoElement, onBackendChange: () => void = () => {}) {
    this.host = host;
    this.getVideo = getVideo;
    this.onBackendChange = onBackendChange;
  }

  get isShaderActive(): boolean {
    return (this.backend === 'webgpu' || this.backend === 'webgl2') && Boolean(this.canvas && !this.canvas.hidden);
  }

  describeRenderer(): { kind: GpuBackendKind; renderedFrames: number; frameCostMs: number; colorSpace: string } {
    return {
      kind: this.backend,
      renderedFrames: this.renderedFrames,
      frameCostMs: this.lastFrameTimeMs,
      colorSpace: this.colorSpaceLabel,
    };
  }

  setParams(next: VideoShaderParams): void {
    this.params = { ...next };
    this.syncState();
  }

  setPictureInPicture(active: boolean): void {
    if (this.inPiP === active) return;
    this.inPiP = active;
    this.syncState();
  }

  /**
   * Called before swapping media sources or calling `video.load()` on the same `<video>` element.
   * Browsers silently drop pending `requestVideoFrameCallback` registrations across `video.load()`,
   * so we must clear `running` / `rvfcVideo` and hide the stale frame until new `loadeddata` arrives.
   */
  resetForSourceChange(): void {
    this.cancelLoop();
    if (this.canvas) this.canvas.hidden = true;
    delete this.host.dataset.gpuActive;
  }

  notifyVideoEvent(): void {
    if (!needsShaderPass(this.params) || this.inPiP) {
      this.deactivateToOverlay();
      return;
    }
    this.syncState();
    if (this.isShaderActive) {
      this.renderOnce();
    }
  }

  stop(): void {
    this.inPiP = false;
    this.cancelLoop();
    this.deactivateToOverlay();
  }

  captureProcessedBlob(callback: (blob: Blob | null) => void): boolean {
    if (!this.isShaderActive || !this.canvas) return false;
    const needsHdrSafeCapture = Boolean(this.webgpu && this.colorSpaceLabel === 'HDR P3' && !this.params.hdrToneMap);
    if (!this.renderOnce(needsHdrSafeCapture)) return false;
    this.canvas.toBlob(blob => {
      if (needsHdrSafeCapture && this.isShaderActive) this.renderOnce(false);
      callback(blob);
    }, 'image/png');
    return true;
  }

  refreshDisplayColorSpace(): void {
    if (this.webgpu) {
      const { device, ctx, module, format: prevFormat } = this.webgpu;
      const nextFormat = this.configureWebGpuCanvas(device, ctx);
      if (nextFormat !== prevFormat) {
        this.webgpu.format = nextFormat;
        this.webgpu.pipeline = device.createRenderPipeline({
          layout: 'auto',
          vertex: { module, entryPoint: 'vsMain' },
          fragment: { module, entryPoint: 'fsMain', targets: [{ format: nextFormat }] },
          primitive: { topology: 'triangle-list' },
        });
      }
      if (this.isShaderActive) this.renderOnce();
      return;
    }
    if (this.webgl2) {
      try {
        const p3 = typeof window !== 'undefined' && Boolean(window.matchMedia?.('(color-gamut: p3)').matches);
        if ('drawingBufferColorSpace' in this.webgl2.gl) {
          (this.webgl2.gl as WebGL2RenderingContext & { drawingBufferColorSpace?: string }).drawingBufferColorSpace = p3 ? 'display-p3' : 'srgb';
          this.colorSpaceLabel = p3 ? 'P3' : 'sRGB';
        }
      } catch { /* ignore */ }
      if (this.isShaderActive) this.renderOnce();
    }
  }

  private syncState(): void {
    if (!needsShaderPass(this.params) || this.inPiP) {
      this.deactivateToOverlay();
      return;
    }
    if (!this.webgpu && !this.webgl2 && this.hwTier !== 'css') {
      if (!this.initPromise) {
        this.initPromise = this.initializeHardware().finally(() => {
          this.initPromise = null;
          this.syncState();
        });
      }
      return;
    }
    if (this.hwTier === 'css' || (!this.webgpu && !this.webgl2)) {
      if (this.canvas) this.canvas.hidden = true;
      delete this.host.dataset.gpuActive;
      this.setBackend('css');
      return;
    }
    const activeBackend: GpuBackendKind = this.webgpu ? 'webgpu' : 'webgl2';
    this.setBackend(activeBackend);
    if (!this.renderOnce()) {
      if (this.canvas) this.canvas.hidden = true;
      delete this.host.dataset.gpuActive;
    }
    this.ensureLoop();
  }

  private deactivateToOverlay(): void {
    this.cancelLoop();
    if (this.canvas) {
      this.canvas.hidden = true;
      delete this.canvas.dataset.gpuBackend;
    }
    delete this.host.dataset.gpuActive;
    this.setBackend('overlay');
  }

  private setBackend(next: GpuBackendKind): void {
    if (this.backend === next) return;
    this.backend = next;
    this.onBackendChange();
  }

  private mountFreshCanvas(): HTMLCanvasElement {
    this.canvas?.remove();
    const el = document.createElement('canvas');
    el.className = 'player-gpu-canvas player-video-only';
    el.setAttribute('aria-hidden', 'true');
    el.hidden = true;
    const ref = this.host.querySelector('.vjs-poster, .vjs-text-track-display, .vjs-control-bar');
    if (ref) this.host.insertBefore(el, ref);
    else this.host.append(el);
    this.canvas = el;
    return el;
  }

  private async initializeHardware(): Promise<void> {
    if (!this.webgpuBlocked && await this.tryInitWebGpu()) {
      this.hwTier = 'webgpu';
      return;
    }
    if (this.tryInitWebGl2()) {
      this.hwTier = 'webgl2';
      return;
    }
    this.hwTier = 'css';
  }

  private configureWebGpuCanvas(device: WGpuDevice, ctx: WGpuCanvasContext): string {
    const gpu = (navigator as Navigator & { gpu?: NavigatorGpu }).gpu;
    let format = gpu ? gpu.getPreferredCanvasFormat() : 'bgra8unorm';
    const hdrDisplay = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      && window.matchMedia('(dynamic-range: high)').matches;
    const p3Gamut = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      && window.matchMedia('(color-gamut: p3)').matches;
    let configured = false;
    if (hdrDisplay) {
      try {
        ctx.configure({
          device,
          format: 'rgba16float',
          alphaMode: 'opaque',
          colorSpace: 'display-p3',
          toneMapping: { mode: 'extended' },
        });
        format = 'rgba16float';
        this.colorSpaceLabel = 'HDR P3';
        configured = true;
      } catch { /* fallback below */ }
    }
    if (!configured && p3Gamut) {
      try {
        ctx.configure({ device, format, alphaMode: 'opaque', colorSpace: 'display-p3' });
        this.colorSpaceLabel = 'P3';
        configured = true;
      } catch { /* fallback below */ }
    }
    if (!configured) {
      ctx.configure({ device, format, alphaMode: 'opaque' });
      this.colorSpaceLabel = 'sRGB';
    }
    return format;
  }

  private async tryInitWebGpu(): Promise<boolean> {
    const gpu = (navigator as Navigator & { gpu?: NavigatorGpu }).gpu;
    if (!gpu || typeof gpu.requestAdapter !== 'function') return false;
    let device: WGpuDevice | null = null;
    try {
      const adapter = await gpu.requestAdapter({ powerPreference: 'high-performance' });
      if (!adapter) return false;
      device = await adapter.requestDevice();
      const canvas = this.mountFreshCanvas();
      const ctx = canvas.getContext('webgpu') as unknown as WGpuCanvasContext | null;
      if (!ctx) {
        device.destroy();
        return false;
      }
      const format = this.configureWebGpuCanvas(device, ctx);
      const module = device.createShaderModule({ code: WGSL_SHADER });
      const pipeline = device.createRenderPipeline({
        layout: 'auto',
        vertex: { module, entryPoint: 'vsMain' },
        fragment: { module, entryPoint: 'fsMain', targets: [{ format }] },
        primitive: { topology: 'triangle-list' },
      });
      const sampler = device.createSampler({
        magFilter: 'linear',
        minFilter: 'linear',
        addressModeU: 'clamp-to-edge',
        addressModeV: 'clamp-to-edge',
      });
      const uniformData = new Float32Array(20);
      const uniformBuffer = device.createBuffer({
        size: uniformData.byteLength,
        usage: GPUBufferUsageUniformCopyDst,
      });
      const hwMax = Number(device.limits?.maxTextureDimension2D) || 0;
      if (hwMax >= 2048) this.maxTexDim = Math.min(hwMax, 8192);
      const activeDevice = device;
      this.webgpu = { device: activeDevice, ctx, module, format, pipeline, sampler, uniformBuffer, uniformData };
      void activeDevice.lost.then(() => {
        if (this.webgpu?.device === activeDevice) {
          this.webgpu = null;
          this.webgpuBlocked = true;
          this.hwTier = null;
          this.syncState();
        }
      });
      return true;
    } catch {
      device?.destroy();
      return false;
    }
  }

  private tryInitWebGl2(): boolean {
    try {
      const canvas = this.mountFreshCanvas();
      const gl = canvas.getContext('webgl2', {
        alpha: false,
        depth: false,
        stencil: false,
        antialias: false,
        preserveDrawingBuffer: false,
        desynchronized: true,
        powerPreference: 'high-performance',
      });
      if (!gl) return false;
      try {
        if (typeof window !== 'undefined' && window.matchMedia?.('(color-gamut: p3)').matches && 'drawingBufferColorSpace' in gl) {
          (gl as WebGL2RenderingContext & { drawingBufferColorSpace?: string }).drawingBufferColorSpace = 'display-p3';
          this.colorSpaceLabel = 'P3';
        }
      } catch { /* ignore */ }

      const compile = (type: number, src: string): WebGLShader | null => {
        const sh = gl.createShader(type);
        if (!sh) return null;
        gl.shaderSource(sh, src);
        gl.compileShader(sh);
        if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
          gl.deleteShader(sh);
          return null;
        }
        return sh;
      };
      const vs = compile(gl.VERTEX_SHADER, GLSL_VS);
      const fs = compile(gl.FRAGMENT_SHADER, GLSL_FS);
      if (!vs || !fs) {
        if (vs) gl.deleteShader(vs);
        if (fs) gl.deleteShader(fs);
        return false;
      }
      const program = gl.createProgram();
      if (!program) {
        gl.deleteShader(vs);
        gl.deleteShader(fs);
        return false;
      }
      gl.attachShader(program, vs);
      gl.attachShader(program, fs);
      gl.linkProgram(program);
      gl.deleteShader(vs);
      gl.deleteShader(fs);
      if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
        gl.deleteProgram(program);
        return false;
      }

      const vao = gl.createVertexArray();
      const tex = gl.createTexture();
      if (!vao || !tex) {
        if (vao) gl.deleteVertexArray(vao);
        if (tex) gl.deleteTexture(tex);
        gl.deleteProgram(program);
        return false;
      }
      gl.bindTexture(gl.TEXTURE_2D, tex);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
      gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, 0);

      gl.useProgram(program);
      const uTex = gl.getUniformLocation(program, 'uTex');
      if (uTex) gl.uniform1i(uTex, 0);

      canvas.addEventListener('webglcontextlost', event => {
        event.preventDefault();
        this.cancelLoop();
        canvas.hidden = true;
        this.webgl2 = null;
        this.hwTier = null;
        delete this.host.dataset.gpuActive;
        this.setBackend('css');
      });
      canvas.addEventListener('webglcontextrestored', () => {
        this.syncState();
      });

      this.webgl2 = {
        gl,
        program,
        vao,
        tex,
        uSrcSize: gl.getUniformLocation(program, 'uSrcSize'),
        uInvSrcSize: gl.getUniformLocation(program, 'uInvSrcSize'),
        uColor: gl.getUniformLocation(program, 'uColor'),
        uEffects: gl.getUniformLocation(program, 'uEffects'),
        uProjection: gl.getUniformLocation(program, 'uProjection'),
        uAspect: gl.getUniformLocation(program, 'uAspect'),
        uFrameSeed: gl.getUniformLocation(program, 'uFrameSeed'),
      };
      const glMax = Number(gl.getParameter(gl.MAX_TEXTURE_SIZE)) || 0;
      if (glMax >= 2048) this.maxTexDim = Math.min(glMax, 8192);
      return true;
    } catch {
      return false;
    }
  }

  private updateTargetDimensions(srcW: number, srcH: number): { dstW: number; dstH: number; effectiveSuperRes: boolean } {
    if (!this.canvas) return { dstW: srcW, dstH: srcH, effectiveSuperRes: false };
    let dstW = srcW;
    let dstH = srcH;
    let effectiveSuperRes = false;
    const isVr = this.params.projection != null && this.params.projection !== 'flat';
    if (isVr) {
      const rect = this.host.getBoundingClientRect();
      const dpr = Math.min(window.devicePixelRatio || 1, 2.0);
      dstW = Math.max(320, Math.round((rect.width || 1280) * dpr));
      dstH = Math.max(180, Math.round((rect.height || 720) * dpr));
      effectiveSuperRes = Boolean(this.params.superRes);
    } else if (this.params.superRes) {
      const rect = this.host.getBoundingClientRect();
      const dpr = Math.min(window.devicePixelRatio || 1, 2.5);
      const displayW = Math.round(rect.width * dpr);
      if (displayW > srcW * 1.08 && srcW > 0 && srcH > 0) {
        const scale = Math.min(2.0, 3840 / srcW, 2160 / srcH, displayW / srcW);
        if (scale > 1.05) {
          dstW = Math.max(2, Math.round(srcW * scale));
          dstH = Math.max(2, Math.round(srcH * scale));
          effectiveSuperRes = true;
        }
      }
    }
    const maxDim = Math.max(2048, this.maxTexDim);
    if (dstW > maxDim || dstH > maxDim) {
      const down = Math.min(maxDim / dstW, maxDim / dstH);
      dstW = Math.max(2, Math.floor(dstW * down));
      dstH = Math.max(2, Math.floor(dstH * down));
    }
    if (this.canvas.width !== dstW || this.canvas.height !== dstH) {
      this.canvas.width = dstW;
      this.canvas.height = dstH;
    }
    return { dstW, dstH, effectiveSuperRes };
  }

  renderOnce(forceSdrCapture = false): boolean {
    const video = this.getVideo();
    if (!this.canvas || video.readyState < 2 || video.videoWidth <= 0 || video.videoHeight <= 0) {
      return false;
    }
    const t0 = performance.now();
    const srcW = video.videoWidth;
    const srcH = video.videoHeight;
    const { dstW, dstH, effectiveSuperRes } = this.updateTargetDimensions(srcW, srcH);
    this.frameCounter = (this.frameCounter + 1) % 4096;
    const p = this.params;
    const projMode = p.projection === 'vr360' ? 1 : p.projection === 'vr180' ? 2 : 0;
    const yawRad = ((p.yaw ?? 0) * Math.PI) / 180;
    const pitchRad = (Math.max(-88, Math.min(88, p.pitch ?? 0)) * Math.PI) / 180;
    const fovDeg = Math.max(40, Math.min(120, p.fov ?? 90));
    const tanHalfFov = Math.tan((fovDeg * Math.PI) / 360);
    const aspect = dstH > 0 ? dstW / dstH : 16 / 9;

    if (this.webgpu) {
      try {
        const s = this.webgpu;
        const extTex = s.device.importExternalTexture({ source: video });
        const toneMapPass = p.hdrToneMap || forceSdrCapture;
        const d = s.uniformData;
        d[0] = srcW;
        d[1] = srcH;
        d[2] = 1 / srcW;
        d[3] = 1 / srcH;
        d[4] = p.brightness / 100;
        d[5] = p.contrast / 100;
        d[6] = p.saturation / 100;
        d[7] = p.warmth;
        d[8] = p.casStrength;
        d[9] = p.deband ? 1 : 0;
        d[10] = toneMapPass ? 1 : 0;
        d[11] = effectiveSuperRes ? 1 : 0;
        d[12] = this.frameCounter * 0.75487766;
        d[13] = this.colorSpaceLabel === 'HDR P3' && !toneMapPass ? 4.0 : 1.0;
        d[14] = projMode;
        d[15] = yawRad;
        d[16] = pitchRad;
        d[17] = tanHalfFov;
        d[18] = aspect;
        d[19] = 0;
        s.device.queue.writeBuffer(s.uniformBuffer, 0, d);

        const bindGroup = s.device.createBindGroup({
          layout: s.pipeline.getBindGroupLayout(0),
          entries: [
            { binding: 0, resource: s.sampler },
            { binding: 1, resource: extTex },
            { binding: 2, resource: { buffer: s.uniformBuffer } },
          ],
        });
        const encoder = s.device.createCommandEncoder();
        const pass = encoder.beginRenderPass({
          colorAttachments: [{
            view: s.ctx.getCurrentTexture().createView(),
            loadOp: 'clear',
            storeOp: 'store',
            clearValue: { r: 0, g: 0, b: 0, a: 1 },
          }],
        });
        pass.setPipeline(s.pipeline);
        pass.setBindGroup(0, bindGroup);
        pass.draw(3);
        pass.end();
        s.device.queue.submit([encoder.finish()]);
        this.canvas.hidden = false;
        this.host.dataset.gpuActive = 'true';
        this.renderedFrames++;
        this.canvas.dataset.gpuBackend = 'webgpu';
        this.canvas.dataset.gpuFrames = String(this.renderedFrames);
        this.lastFrameTimeMs = Math.round((performance.now() - t0) * 100) / 100;
        return true;
      } catch {
        // If zero-copy importExternalTexture fails on a specific platform/stream, fall through cleanly to WebGL2.
        const stale = this.webgpu;
        this.webgpu = null;
        if (stale) {
          try { stale.uniformBuffer.destroy(); } catch { /* ignore */ }
          try { stale.ctx.unconfigure(); } catch { /* ignore */ }
          try { stale.device.destroy(); } catch { /* ignore */ }
        }
        this.webgpuBlocked = true;
        this.hwTier = null;
        this.syncState();
        return false;
      }
    }

    if (this.webgl2) {
      try {
        const s = this.webgl2;
        const { gl } = s;
        gl.viewport(0, 0, dstW, dstH);
        gl.useProgram(s.program);
        gl.bindVertexArray(s.vao);
        gl.activeTexture(gl.TEXTURE0);
        gl.bindTexture(gl.TEXTURE_2D, s.tex);
        gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, video);
        if (s.uSrcSize) gl.uniform2f(s.uSrcSize, srcW, srcH);
        if (s.uInvSrcSize) gl.uniform2f(s.uInvSrcSize, 1 / srcW, 1 / srcH);
        if (s.uColor) gl.uniform4f(s.uColor, p.brightness / 100, p.contrast / 100, p.saturation / 100, p.warmth);
        if (s.uEffects) {
          gl.uniform4f(
            s.uEffects,
            p.casStrength,
            p.deband ? 1 : 0,
            p.hdrToneMap ? 1 : 0,
            effectiveSuperRes ? 1 : 0,
          );
        }
        if (s.uProjection) gl.uniform4f(s.uProjection, projMode, yawRad, pitchRad, tanHalfFov);
        if (s.uAspect) gl.uniform1f(s.uAspect, aspect);
        if (s.uFrameSeed) gl.uniform1f(s.uFrameSeed, this.frameCounter * 0.75487766);
        gl.drawArrays(gl.TRIANGLES, 0, 3);
        this.canvas.hidden = false;
        this.host.dataset.gpuActive = 'true';
        this.renderedFrames++;
        this.canvas.dataset.gpuBackend = 'webgl2';
        this.canvas.dataset.gpuFrames = String(this.renderedFrames);
        this.lastFrameTimeMs = Math.round((performance.now() - t0) * 100) / 100;
        return true;
      } catch {
        this.webgl2 = null;
        this.hwTier = 'css';
        delete this.host.dataset.gpuActive;
        this.setBackend('css');
        return false;
      }
    }

    return false;
  }

  private ensureLoop(): void {
    const video = this.getVideo() as VideoWithRVFC;
    if (video.paused || video.ended || !needsShaderPass(this.params)) {
      this.cancelLoop();
      return;
    }
    if (this.running && this.rvfcVideo === video) return;
    this.cancelLoop();
    this.running = true;
    this.rvfcVideo = video;

    if (typeof video.requestVideoFrameCallback === 'function') {
      const tick: VideoFrameCallback = () => {
        if (!this.running) return;
        const current = this.getVideo() as VideoWithRVFC;
        if (current.paused || current.ended || !needsShaderPass(this.params)) {
          this.cancelLoop();
          return;
        }
        this.renderOnce();
        if (typeof current.requestVideoFrameCallback === 'function') {
          this.rvfcVideo = current;
          this.rvfcHandle = current.requestVideoFrameCallback(tick);
        }
      };
      this.rvfcHandle = video.requestVideoFrameCallback(tick);
      return;
    }

    let lastMediaTime = -1;
    const rafTick = (): void => {
      if (!this.running) return;
      const current = this.getVideo();
      if (current.paused || current.ended || !needsShaderPass(this.params)) {
        this.cancelLoop();
        return;
      }
      if (current.currentTime !== lastMediaTime) {
        lastMediaTime = current.currentTime;
        this.renderOnce();
      }
      this.rafHandle = requestAnimationFrame(rafTick);
    };
    this.rafHandle = requestAnimationFrame(rafTick);
  }

  private cancelLoop(): void {
    this.running = false;
    if (this.rvfcHandle && this.rvfcVideo && typeof this.rvfcVideo.cancelVideoFrameCallback === 'function') {
      this.rvfcVideo.cancelVideoFrameCallback(this.rvfcHandle);
    }
    this.rvfcHandle = 0;
    this.rvfcVideo = null;
    if (this.rafHandle) {
      cancelAnimationFrame(this.rafHandle);
      this.rafHandle = 0;
    }
  }
}

export class AmbilightRenderer {
  private readonly canvas: HTMLCanvasElement;
  private readonly ctx: CanvasRenderingContext2D | null;
  private readonly getVideo: () => HTMLVideoElement;
  private enabled = false;
  private timer = 0;
  private readonly handleVisibilityChange = (): void => {
    if (!document.hidden && this.enabled) {
      this.sync();
    }
  };

  constructor(canvas: HTMLCanvasElement, getVideo: () => HTMLVideoElement) {
    this.canvas = canvas;
    this.canvas.width = 24;
    this.canvas.height = 14;
    this.ctx = canvas.getContext('2d', { alpha: false });
    this.getVideo = getVideo;
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', this.handleVisibilityChange);
    }
  }

  get active(): boolean {
    return this.enabled;
  }

  setEnabled(next: boolean): void {
    if (this.enabled === next) return;
    this.enabled = next;
    if (!next) {
      this.stopLoop();
      this.canvas.hidden = true;
      return;
    }
    this.sync();
  }

  notifyVideoEvent(): void {
    this.sync();
  }

  sync(): void {
    if (!this.enabled || !this.ctx) {
      this.stopLoop();
      this.canvas.hidden = true;
      return;
    }
    const video = this.getVideo();
    if (video.readyState >= 2 && video.videoWidth > 0) {
      this.sampleOnce(video);
    }
    if (!video.paused && !video.ended) {
      this.startLoop();
    } else {
      this.stopLoop();
    }
  }

  stop(): void {
    this.stopLoop();
    this.canvas.hidden = true;
  }

  private sampleOnce(video: HTMLVideoElement): void {
    if (!this.ctx) return;
    try {
      this.ctx.drawImage(video, 0, 0, this.canvas.width, this.canvas.height);
      this.canvas.hidden = false;
    } catch {
      this.canvas.hidden = true;
    }
  }

  private startLoop(): void {
    if (this.timer) return;
    this.timer = window.setInterval(() => {
      if (!this.enabled) {
        this.stopLoop();
        return;
      }
      const video = this.getVideo();
      if (video.paused || video.ended || document.hidden) {
        this.stopLoop();
        return;
      }
      if (video.readyState >= 2 && video.videoWidth > 0) {
        this.sampleOnce(video);
      }
    }, 90);
  }

  private stopLoop(): void {
    if (this.timer) {
      clearInterval(this.timer);
      this.timer = 0;
    }
  }
}

