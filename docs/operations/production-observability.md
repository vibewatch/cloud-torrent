# Production Observability, Logging & Telemetry Runbook

This guide covers the production logging, metrics, health probes, security headers, and privacy-safe client telemetry built into Cloud Torrent (`v0.1.115+`).

## 1. Unified Structured Logging (`slog`)

All server and Go stdlib (`log.Printf`) output is emitted through a single structured logger on `stderr` with `service="cloud-torrent"` and `version="<semver>"`.

| Flag | Env Var | Values | Default |
|---|---|---|---|
| `--log-level` | `LOG_LEVEL` | `debug`, `info`, `warn`, `error` | `info` |
| `--log-format` | `LOG_FORMAT` | `json`, `text` | `json` |
| `--log` | — | Log every `2xx`/`3xx` HTTP request in addition to errors, slow requests, and aborts | `false` |

Key structured log events:
- `server_started` / `server_shutdown_complete`: startup config (`listen_addr`, `auth_enabled`, `ffmpeg_available`, `gomemlimit_bytes`) and clean shutdown uptime.
- `http_request` / `http_panic` / `slow_http_request`: correlated with `request_id` (`X-Request-ID`) and W3C `trace_id`/`span_id`/`parent_span_id` (`Traceparent`). Any non-streaming API request taking `>= 2000ms` emits a `WARN` `slow_http_request` record.
- `operation_started` / `operation_finished`: background jobs (`preview.generate`, `media.archive`, `media.convert`).
- `client_error`: sanitized browser error reports (`js_error`, `promise_error`, `api_error`, `playback`) correlated with the ingesting request's trace context.

## 2. Health Probes & Prometheus `/metrics`

- `GET /healthz`: unauthenticated liveness check (`200 OK`, `{"status":"ok"}`).
- `GET /readyz`: unauthenticated readiness check (`200 OK` when config, download, media, and preview roots are writable; `503 Service Unavailable` otherwise).
- `GET /metrics`: Prometheus `0.0.4` text exposition endpoint (protected by `--auth` when enabled).
- `GET /api/diagnostics` & `GET /api/telemetry/summary`: JSON snapshots powering the live **Settings → Diagnostics** panel.

### Sample Prometheus Scrape Config

```yaml
scrape_configs:
  - job_name: cloud-torrent
    scrape_interval: 15s
    metrics_path: /metrics
    static_configs:
      - targets: ['127.0.0.1:3000']
    # Uncomment if --auth is enabled:
    # basic_auth:
    #   username: admin
    #   password: <secret>
```

### Recommended Production Alerts

1. **Handler Panic**: `increase(cloud_torrent_http_panics_total[5m]) > 0` (Severity: Critical)
2. **5xx Spike**: `sum(rate(cloud_torrent_http_requests_total{status_class="5xx"}[5m])) / clamp_min(sum(rate(cloud_torrent_http_requests_total[5m])), 1) > 0.05` (Severity: Critical)
3. **API p95 Latency Regression**: `histogram_quantile(0.95, sum by (le, route) (rate(cloud_torrent_http_request_duration_seconds_bucket{route=~"/api/(state|library|search|movies|media-library)"}[5m]))) > 2` (Severity: Warning)
4. **Low Disk Space**: `cloud_torrent_disk_free_bytes / clamp_min(cloud_torrent_disk_total_bytes, 1) < 0.10` (Severity: Warning)
5. **Frontend Error Burst**: `increase(cloud_torrent_client_errors_total[10m]) > 10` (Severity: Warning)
6. **Goroutine Leak**: `cloud_torrent_go_goroutines > 2000` for `10m` (Severity: Warning)

## 3. Privacy-First Frontend Telemetry (RUM)

The browser client (`web/src/telemetry.ts`) automatically batches non-PII events to `POST /api/telemetry` (flushed every 15s or on `pagehide`/`visibilitychange` via `sendBeacon`):
- **Captured**: view navigation (`page_view`), high-level feature actions (`search`, `torrent_add`), Core Web Vitals (`ttfb`, `dcl`, `fcp`, `lcp`), playback time-to-first-frame (`ttff`) and decode errors, `>= 500` / network-failed / `>= 2500ms` API calls, and deduplicated global `window.error` / `unhandledrejection` reports.
- **Never captured / redacted server-side**: filenames, movie titles, search queries, magnet/eD2K URIs, query strings, filesystem paths, and credentials.
- **Abuse protection**: `16 KiB` body limit, max `32` events per batch, strict event/view allowlists, and `60` batches/min per-IP sliding-window rate limit.

## 4. Security Headers & Runtime Limits

Every response sets `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`, `X-Frame-Options: DENY`, `Permissions-Policy`, and a strict `Content-Security-Policy`. `Strict-Transport-Security` (`max-age=31536000; includeSubDomains`) is added automatically when served over TLS or behind an HTTPS proxy (`X-Forwarded-Proto: https`).
