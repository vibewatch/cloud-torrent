export type TelemetryEventType =
  | 'page_view'
  | 'action'
  | 'vital'
  | 'api_error'
  | 'api_slow'
  | 'playback'
  | 'js_error'
  | 'promise_error';

export type TelemetryView = 'movies' | 'discover' | 'library' | 'media' | 'settings' | 'login' | 'share' | 'unknown';

export interface TelemetryEvent {
  type: TelemetryEventType;
  view?: TelemetryView;
  name?: string;
  metric?: 'ttfb' | 'fcp' | 'lcp' | 'dcl' | 'ttff';
  route?: string;
  message?: string;
  valueMs?: number;
  status?: number;
}

const MAX_QUEUE_SIZE = 64;
const FLUSH_BATCH_SIZE = 15;
const FLUSH_INTERVAL_MS = 15_000;
const ERROR_DEDUPE_WINDOW_MS = 30_000;
const SLOW_API_THRESHOLD_MS = 2_500;

const ALLOWED_VIEWS = new Set<TelemetryView>([
  'movies', 'discover', 'library', 'media', 'settings', 'login', 'share', 'unknown',
]);

const STATIC_ROUTE_PREFIXES = [
  '/api/media-library/', '/api/media/jobs/', '/api/media/shares/', '/api/media/trickplay/',
  '/api/media/offline-pack/', '/api/stream/', '/api/torrents/', '/api/share/', '/api/profiles/',
  '/api/fleet/', '/api/batch-list/', '/api/auth/', '/api/subtitles/', '/share/', '/download/',
  '/media/', '/app/', '/fonts/', '/licenses/',
];

export function normalizeTelemetryRoute(rawUrl: string): string {
  const input = String(rawUrl || '').trim();
  if (!input) return '/{unknown}';
  let path = input;
  try {
    if (/^https?:\/\//i.test(input)) {
      path = new URL(input).pathname;
    } else {
      path = input.split(/[?#]/, 1)[0] || '/';
    }
  } catch {
    path = input.split(/[?#]/, 1)[0] || '/';
  }
  for (const prefix of STATIC_ROUTE_PREFIXES) {
    if (path.startsWith(prefix)) return `${prefix}{resource}`;
  }
  return path.length > 64 ? '/{unknown}' : path;
}

export function sanitizeClientMessage(raw: unknown): string {
  const text = String(raw ?? '').replace(/[\r\n]+/g, ' ').trim();
  if (!text) return '';
  return text
    .replace(/\b(?:https?|magnet|ed2k):\/\/?\S+/gi, '[redacted-url]')
    .replace(/(?:^|\s)(?:\/[^\s/]+){2,}/g, ' [redacted-path]')
    .replace(/\?\S+/g, '')
    .replace(/\s+/g, ' ')
    .trim()
    .slice(0, 160);
}

function isBenignError(message: string): boolean {
  return /ResizeObserver loop (?:limit exceeded|completed with undelivered notifications)/i.test(message);
}

let initialized = false;
let currentView: TelemetryView = 'unknown';
let queue: TelemetryEvent[] = [];
let flushTimer: ReturnType<typeof setTimeout> | undefined;
let lastLcpMs = 0;
let lcpReported = false;
const recentErrorSignatures = new Map<string, number>();

function activeView(): TelemetryView {
  return ALLOWED_VIEWS.has(currentView) ? currentView : 'unknown';
}

function enqueue(event: TelemetryEvent): void {
  if (typeof window === 'undefined') return;
  if (queue.length >= MAX_QUEUE_SIZE) queue.shift();
  queue.push({ ...event, view: event.view && ALLOWED_VIEWS.has(event.view) ? event.view : activeView() });
  if (queue.length >= FLUSH_BATCH_SIZE) {
    flushTelemetry(false);
    return;
  }
  if (!flushTimer) {
    flushTimer = setTimeout(() => {
      flushTimer = undefined;
      flushTelemetry(false);
    }, FLUSH_INTERVAL_MS);
  }
}

function recordDedupedError(type: 'js_error' | 'promise_error', name: string, rawMessage: unknown): void {
  const message = sanitizeClientMessage(rawMessage);
  if (!message || isBenignError(message)) return;
  const sig = `${type}|${activeView()}|${name}|${message}`;
  const now = Date.now();
  const prev = recentErrorSignatures.get(sig);
  if (prev && now - prev < ERROR_DEDUPE_WINDOW_MS) return;
  recentErrorSignatures.set(sig, now);
  if (recentErrorSignatures.size > 64) {
    for (const [k, ts] of recentErrorSignatures) {
      if (now - ts >= ERROR_DEDUPE_WINDOW_MS) recentErrorSignatures.delete(k);
    }
  }
  enqueue({ type, name: name.slice(0, 48), message });
}

function reportFinalLcp(): void {
  if (lcpReported || lastLcpMs <= 0) return;
  lcpReported = true;
  enqueue({ type: 'vital', metric: 'lcp', valueMs: Math.round(lastLcpMs) });
}

export function flushTelemetry(useBeacon = false): void {
  if (flushTimer) {
    clearTimeout(flushTimer);
    flushTimer = undefined;
  }
  if (!queue.length || typeof window === 'undefined') return;
  const batch = queue.splice(0, 32);
  const body = JSON.stringify({ events: batch });
  try {
    if (useBeacon && typeof navigator !== 'undefined' && typeof navigator.sendBeacon === 'function') {
      const blob = new Blob([body], { type: 'application/json' });
      if (navigator.sendBeacon('/api/telemetry', blob)) return;
    }
    if (typeof fetch === 'function') {
      void fetch('/api/telemetry', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body,
        credentials: 'same-origin',
        keepalive: useBeacon,
      }).catch(() => { /* Telemetry must never interrupt or surface errors to the user. */ });
    }
  } catch {
    /* Ignore transport errors. */
  }
}

export function setTelemetryView(view: string): void {
  currentView = ALLOWED_VIEWS.has(view as TelemetryView) ? (view as TelemetryView) : 'unknown';
}

export function trackPageView(view: string): void {
  setTelemetryView(view);
  enqueue({ type: 'page_view', view: activeView() });
}

export function trackAction(name: string, view?: string): void {
  if (!name) return;
  enqueue({
    type: 'action',
    name: name.slice(0, 48),
    view: view && ALLOWED_VIEWS.has(view as TelemetryView) ? (view as TelemetryView) : activeView(),
  });
}

export function trackPlayback(outcome: 'start' | 'error', valueMs?: number, message?: unknown): void {
  enqueue({
    type: 'playback',
    name: outcome,
    valueMs: typeof valueMs === 'number' && Number.isFinite(valueMs) && valueMs > 0 ? Math.round(valueMs) : undefined,
    message: outcome === 'error' ? sanitizeClientMessage(message) : undefined,
  });
}

export function trackApiOutcome(rawUrl: string, status: number, durationMs: number, errorMessage?: unknown): void {
  const route = normalizeTelemetryRoute(rawUrl);
  if (route === '/api/telemetry' || route === '/api/telemetry/summary') return;
  const roundedMs = Math.max(0, Math.round(durationMs));
  if (status === 0 || status >= 500) {
    enqueue({
      type: 'api_error',
      route,
      status: status >= 0 && status <= 599 ? status : 0,
      valueMs: roundedMs,
      message: sanitizeClientMessage(errorMessage || (status === 0 ? 'Network error' : `HTTP ${status}`)),
    });
    return;
  }
  if (roundedMs >= SLOW_API_THRESHOLD_MS && !route.startsWith('/api/media/prepare') && !route.startsWith('/api/search/probe')) {
    enqueue({
      type: 'api_slow',
      route,
      status,
      valueMs: roundedMs,
    });
  }
}

export function initTelemetry(): void {
  if (initialized || typeof window === 'undefined') return;
  initialized = true;

  window.addEventListener('error', event => {
    const errName = event.error instanceof Error && event.error.name ? event.error.name : 'Error';
    const msg = event.message || (event.error instanceof Error ? event.error.message : 'Uncaught script error');
    recordDedupedError('js_error', errName, msg);
  });

  window.addEventListener('unhandledrejection', event => {
    const reason = event.reason;
    if (reason && typeof reason === 'object' && 'name' in reason && (reason as { name?: unknown }).name === 'AbortError') {
      return; // Intentional request cancellation is never an error.
    }
    const errName = reason instanceof Error && reason.name ? reason.name : 'UnhandledRejection';
    const msg = reason instanceof Error ? reason.message : String(reason ?? 'Unhandled promise rejection');
    recordDedupedError('promise_error', errName, msg);
  });

  // Collect Core Web Vitals (TTFB, DCL, FCP, LCP) via standard Performance APIs.
  try {
    const navEntries = performance.getEntriesByType?.('navigation') as PerformanceNavigationTiming[] | undefined;
    const nav = navEntries?.[0];
    if (nav) {
      if (nav.responseStart > 0) {
        enqueue({ type: 'vital', metric: 'ttfb', valueMs: Math.round(nav.responseStart) });
      }
      if (nav.domContentLoadedEventEnd > 0) {
        enqueue({ type: 'vital', metric: 'dcl', valueMs: Math.round(nav.domContentLoadedEventEnd) });
      }
    }
  } catch { /* ignore unsupported browsers */ }

  if (typeof PerformanceObserver !== 'undefined') {
    try {
      const paintObs = new PerformanceObserver(list => {
        for (const entry of list.getEntries()) {
          if (entry.name === 'first-contentful-paint' && entry.startTime > 0) {
            enqueue({ type: 'vital', metric: 'fcp', valueMs: Math.round(entry.startTime) });
            paintObs.disconnect();
          }
        }
      });
      paintObs.observe({ type: 'paint', buffered: true });
    } catch { /* ignore */ }

    try {
      const lcpObs = new PerformanceObserver(list => {
        const entries = list.getEntries();
        const last = entries[entries.length - 1];
        if (last && last.startTime > 0) lastLcpMs = last.startTime;
      });
      lcpObs.observe({ type: 'largest-contentful-paint', buffered: true });
    } catch { /* ignore */ }
  }

  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') {
      reportFinalLcp();
      flushTelemetry(true);
    }
  });
  window.addEventListener('pagehide', () => {
    reportFinalLcp();
    flushTelemetry(true);
  });
}
