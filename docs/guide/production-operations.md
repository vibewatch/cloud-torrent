# Production Deployment, Hardening & Operations Guide

**[简体中文](production-operations.zh-CN.md)** · **[<- Settings & Troubleshooting](settings-and-troubleshooting.md)** · **[Security Policy](../../SECURITY.md)** · **[Docs Hub](../README.md)**

This runbook covers everything required to run Cloud Torrent reliably and securely in production: firewall & port forwarding (BitTorrent + eD2K HighID + open KAD), hardened Docker Compose and `systemd` deployments, HTTPS reverse proxies (Nginx, Caddy, Traefik), zero-downtime atomic upgrades & rollbacks, backup/disaster recovery, monitoring, notifications, and GPU/VPS resource tuning.

---

## 1. Production Readiness Checklist

Verify each requirement before opening a production instance to remote traffic:

- [ ] **Authentication, OAuth/OIDC, Reverse-Proxy SSO & Admin Invites:** Bootstrap the initial admin via `--setup-mode` (15-min one-time Setup Token printed in logs), `cloud-torrent auth reset-admin`, `--auth-file` (`user:pbkdf2-sha256$...`), or OIDC (`--oidc-provider`, `--oidc-issuer`, `--oidc-client-id`, `--oidc-client-secret`, `--public-url`, `--oidc-allowed-emails`). Reverse-proxy SSO is supported via `--auth-proxy-header` + `--auth-proxy-secret` or Cloudflare Access RS256 JWKS (`--cf-access-team-domain`, `--cf-access-audience`). Invite family/friends from **Settings → Security** by email (claimed automatically via verified Social/OIDC login or activated with a password via the 7-day link).
- [ ] **Loopback Binding Behind Proxy:** When authentication is disabled, Cloud Torrent now safely defaults to `127.0.0.1` (`--host 127.0.0.1`). Set `--trusted-proxies` / `TRUSTED_PROXIES` (default `127.0.0.1/32,::1/128`) and `--public-url` / `PUBLIC_URL` so OAuth callbacks, M3U signed streams, and pairing QR codes always use your canonical HTTPS origin.
- [ ] **Storage Path Confinement:** Set `--allowed-roots` / `ALLOWED_STORAGE_ROOTS` (e.g., `/downloads,/media`) and `--lock-storage-paths` / `LOCK_STORAGE_PATHS=true` so API configuration calls can never redirect storage paths to other host directories.
- [ ] **Secrets at Rest & Fleet/DLNA Boundaries:** Sensitive files under `config/state/` (`integrations.json`, `fleet-nodes.json`, `sync-providers.json`) are encrypted automatically with AES-256-GCM (customizable via `STATE_ENCRYPTION_KEY` or `--state-key-file`). Fleet peer nodes enforce public IP pinning unless explicit private CIDRs are opted in via `--allow-private-fleet`; DLNA cast is restricted strictly to RFC1918 LAN devices.
- [ ] **Three Isolated Volumes:** Mount `/config`, `/downloads`, and `/media` as non-overlapping absolute directories. Place `/downloads` and `/media` on the **same filesystem/volume** whenever possible so confirmed imports complete via instant zero-copy hard links.
- [ ] **P2P Firewall Ports Opened:** Forward `50007/tcp+udp` (BitTorrent) and `50008/tcp+udp` (eD2K HighID TCP + KAD v2 UDP) for maximum swarm connectivity.
- [ ] **FFmpeg & Fonts Present:** Use the official Docker image (bundles `ffmpeg`, `ffprobe`, `libass`, `font-dejavu`) or install them on the host for probing, multi-audio HLS, 12-frame previews, and fallback transcoding.
- [ ] **Health Probes & Disk Alerts Enabled:** Monitor `/healthz`, `/readyz`, and configure a low-disk notification channel in **Settings -> Integrations & notifications**.
- [ ] **Automated `/config` Backups & Versioned Templates:** Schedule daily backups of `/config` (especially `cloud-torrent.json`, `media-library.json`, and `state/`), and start from the hardened templates in [`deploy/docker-compose.yml`](../../deploy/docker-compose.yml), [`deploy/systemd/cloud-torrent.service`](../../deploy/systemd/cloud-torrent.service), [`deploy/systemd/security-dropin.conf`](../../deploy/systemd/security-dropin.conf), and [`deploy/fleet.conf.example`](../../deploy/fleet.conf.example). For signed Android releases in CI, configure `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`, and `ANDROID_STORE_PASSWORD` repository secrets.

---

## 2. Network & Firewall Port Matrix

Cloud Torrent binds up to three network endpoints (assuming defaults `--port 3000` and `IncomingPort: 50007`):

| Port & Protocol | Configurable Via | Purpose | Public Exposure |
| --- | --- | --- | --- |
| **`3000/tcp`** | `--port` / `PORT` | Web UI, REST API, HTTP `206` streaming, `/healthz`, `/readyz` | Bind `127.0.0.1` behind HTTPS proxy (`443/tcp`), or enable direct TLS |
| **`50007/tcp`** | Settings -> `IncomingPort` | BitTorrent v1/v2/Hybrid incoming peer connections | **Open / port-forward** for inbound swarm peers |
| **`50007/udp`** | Settings -> `IncomingPort` | BitTorrent uTP & Mainline DHT | **Open / port-forward** for DHT routing |
| **`50008/tcp`** | Automatic (`IncomingPort + 1`) | Pure-Go eD2K peer listener (HighID probes, LowID/buddy callbacks, chunk seeding) | **Open / port-forward** for eD2K **HighID** |
| **`50008/udp`** | Automatic (`IncomingPort + 1`) | Kademlia v2 UDP DHT (encrypted v6+/v8 routing & firewall checks) | **Open / port-forward** for **open (non-firewalled) KAD** |

> **Why `50008/tcp` and `50008/udp` share one port number:** Cloud Torrent deliberately binds both the eD2K TCP listener and the Kademlia v2 UDP socket to `IncomingPort + 1` so you only need a single TCP+UDP firewall/NAT rule for full eD2K HighID and non-firewalled KAD operation.

### Verifying P2P Reachability After Deployment

Query `/api/network/status` (or open **Settings -> Network & P2P status**) 2–3 minutes after startup:

```sh
curl -fsS -u "admin:your-password" https://media.example.com/api/network/status | jq .p2p
```

Healthy production output shows:
- `btDhtNodesLive > 0` (BitTorrent DHT active)
- `ed2kHighId: true` and `ed2kServersHealthy > 0` (eD2K TCP port `50008` reachable from eD2K servers)
- `kadContacts > 0`, `kadVerified > 0`, and `kadFirewalled: false` (KAD UDP port `50008` open and bidirectional)

---

## 3. Hardened Deployment Templates

### 3.1 Hardened Docker Compose

Create a root-only `.env` file (`chmod 600 .env`) containing `AUTH=admin:use-a-long-random-password`, then deploy with read-only root filesystem, dropped Linux capabilities, and explicit P2P port mappings:

```yaml
services:
  cloud-torrent:
    image: ghcr.io/vibewatch/cloud-torrent:0.1.86
    container_name: cloud-torrent
    restart: unless-stopped
    user: "10001:10001"
    read_only: true
    security_opt:
      - no-new-privileges:true
    cap_drop:
      - ALL
    tmpfs:
      - /tmp:size=256m,noexec,nosuid
    ports:
      # Bind HTTP UI/API to loopback only when behind a host HTTPS reverse proxy
      - "127.0.0.1:3000:3000/tcp"
      # BitTorrent TCP / uTP / DHT
      - "50007:50007/tcp"
      - "50007:50007/udp"
      # eD2K HighID TCP & KAD v2 UDP (IncomingPort + 1)
      - "50008:50008/tcp"
      - "50008:50008/udp"
    env_file:
      - .env
    environment:
      TITLE: "Cloud Torrent"
      CONFIG_PATH: "/config/cloud-torrent.json"
      DOWNLOAD_DIRECTORY: "/downloads"
      MEDIA_DIRECTORY: "/media"
      XDG_CACHE_HOME: "/config/.cache"
      # Optional: tune Go heap soft limit on constrained hosts (see Section 8)
      # GOMEMLIMIT: "512MiB"
      # Optional: hot-reloadable outbound proxy for indexers/metadata/subtitles
      # OUTBOUND_PROXY: "socks5h://127.0.0.1:1080"
    volumes:
      - /srv/cloud-torrent/config:/config
      - /srv/cloud-torrent/downloads:/downloads
      - /srv/cloud-torrent/media:/media
    healthcheck:
      test: ["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1:3000/readyz"]
      interval: 30s
      timeout: 5s
      start_period: 20s
      retries: 3
```

> **Pinning image tags:** In production, pin explicit release tags (e.g., `ghcr.io/vibewatch/cloud-torrent:0.1.86`) rather than `:latest` or `:main` so upgrades are deliberate and reproducible.

### 3.2 Hardened Linux `systemd` Service

Store secrets in `/etc/cloud-torrent/env` with mode `0600` (owned by `root:cloud-torrent`) so credentials never appear in `ps aux` or `systemctl status`:

```sh
sudo install -d -m 0750 -o root -g cloud-torrent /etc/cloud-torrent
sudo tee /etc/cloud-torrent/env >/dev/null <<'EOF'
AUTH=admin:use-a-long-random-password
TITLE=Cloud Torrent
GOMEMLIMIT=512MiB
EOF
sudo chmod 0640 /etc/cloud-torrent/env
sudo chown root:cloud-torrent /etc/cloud-torrent/env
```

`/etc/systemd/system/cloud-torrent.service`:

```ini
[Unit]
Description=Cloud Torrent Multi-Protocol Media Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=cloud-torrent
Group=cloud-torrent
EnvironmentFile=/etc/cloud-torrent/env
ExecStart=/usr/local/bin/cloud-torrent \
  --host 127.0.0.1 \
  --port 3000 \
  --config-path /srv/cloud-torrent/config/cloud-torrent.json \
  --download-directory /srv/cloud-torrent/downloads \
  --media-directory /srv/cloud-torrent/media
Restart=on-failure
RestartSec=5
TimeoutStopSec=30
LimitNOFILE=65536

# Filesystem & privilege hardening
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes
ReadWritePaths=/srv/cloud-torrent/config /srv/cloud-torrent/downloads /srv/cloud-torrent/media

[Install]
WantedBy=multi-user.target
```

> **Graceful shutdown:** Cloud Torrent handles `SIGINT`/`SIGTERM` by draining active HTTP streams, cancelling FFmpeg jobs, flushing P2P caches (`bt-dht-nodes.json`, `kad-nodes.json`, `ed2k-servers.json`), and committing `state.json`. Set `TimeoutStopSec=30` so state flushes cleanly before `SIGKILL`.

---

## 4. Production HTTPS Reverse Proxies

Three requirements apply to **every** reverse proxy in front of Cloud Torrent:

1. **Preserve the original `Host` header** — Cloud Torrent's same-origin CSRF guard checks `Origin`/`Referer` against `r.Host`.
2. **Disable response buffering** — required for instant HTTP `206 Partial Content` video seeking, sequential `Stream now` playback, and large folder `.zip` downloads.
3. **Allow up to `16 MiB` request bodies and long read timeouts** — `.torrent` uploads accept up to `8 MiB`, and streaming/downloads can stay open for hours.

### Nginx

```nginx
server {
    listen 443 ssl http2;
    server_name media.example.com;

    ssl_certificate     /etc/letsencrypt/live/media.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/media.example.com/privkey.pem;
    ssl_protocols       TLSv1.2 TLSv1.3;
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;

    client_max_body_size 16M;

    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
```

### Caddy (Automatic HTTPS)

```caddyfile
media.example.com {
    header Strict-Transport-Security "max-age=31536000; includeSubDomains"
    request_body {
        max_size 16MB
    }
    reverse_proxy 127.0.0.1:3000 {
        flush_interval -1
        transport http {
            read_timeout 1h
            write_timeout 1h
        }
    }
}
```

### Traefik (Docker Labels)

```yaml
labels:
  - "traefik.enable=true"
  - "traefik.http.routers.cloud-torrent.rule=Host(`media.example.com`)"
  - "traefik.http.routers.cloud-torrent.entrypoints=websecure"
  - "traefik.http.routers.cloud-torrent.tls.certresolver=letsencrypt"
  - "traefik.http.services.cloud-torrent.loadbalancer.server.port=3000"
  - "traefik.http.services.cloud-torrent.loadbalancer.responseforwarding.flushinterval=-1"
```

---

## 5. Atomic Upgrades & Rollback Runbook

Never overwrite a running binary in place (Linux returns `ETXTBSY`). Always stage, verify checksum, atomically rename, restart, and verify health endpoints.

The `Fleet deployment` workflow verifies the published Linux amd64 binary against `SHA256SUMS-desktop.txt` and uses the `production` environment. Configure `FLEET_INVENTORY`, `FLEET_SSH_KEY` and `FLEET_KNOWN_HOSTS` as environment secrets; inventory SSH keys should reference `~/.ssh/cloud-torrent-fleet`. The optional `FLEET_DEPLOY_ENABLED=true` repository variable dispatches the workflow after publication; manual dispatch also supports a canary and explicit server list. If a later server fails, earlier successful servers are rolled back in reverse order.

### Binary Upgrade Procedure (`systemd`)

```sh
VERSION="0.1.86"
BIN="/usr/local/bin/cloud-torrent"

# 1. Back up the current binary and /config before upgrading
sudo cp -p "$BIN" "${BIN}.bak"
tar -czf "/var/backups/cloud-torrent-config-$(date +%Y%m%d-%H%M%S).tar.gz" /srv/cloud-torrent/config

# 2. Download & verify checksum of the new release binary
curl -fL "https://github.com/vibewatch/cloud-torrent/releases/download/v${VERSION}/cloud-torrent_${VERSION}_linux_amd64.tar.gz" -o /tmp/ct.tar.gz
tar -xzf /tmp/ct.tar.gz -C /tmp cloud-torrent
chmod 0755 /tmp/cloud-torrent
/tmp/cloud-torrent --version   # Confirm printed version matches expected release

# 3. Atomic swap & restart
sudo install -m 0755 /tmp/cloud-torrent "${BIN}.new"
sudo mv -f "${BIN}.new" "$BIN"
rm -f /tmp/ct.tar.gz /tmp/cloud-torrent
sudo systemctl restart cloud-torrent.service

# 4. Post-deploy verification
curl -fsS http://127.0.0.1:3000/healthz
curl -fsS http://127.0.0.1:3000/readyz
curl -fsS -u "admin:your-password" http://127.0.0.1:3000/api/diagnostics | jq '{version, uptimeSeconds, ready}'
```

### Fast Rollback

```sh
sudo mv -f "${BIN}.bak" "$BIN"
sudo systemctl restart cloud-torrent.service
curl -fsS http://127.0.0.1:3000/readyz
```

---

## 6. Backup, Restore & Disaster Recovery

Cloud Torrent cleanly separates **authoritative configuration/state** from **rebuildable caches** and **bulk media files**:

| Path | Classification | Back Up? | Contents |
| --- | --- | --- | --- |
| `<config>/cloud-torrent.json` | **Authoritative** | **Yes (Daily)** | Storage roots, ports, speed limits, queue & retention settings |
| `<config>/media-library.json` | **Authoritative** | **Yes (Daily)** | Media library items, manual metadata bindings, import reservations |
| `<config>/state/state.json` | **Authoritative** | **Yes (Daily)** | Active & incomplete transfer session state (BT/eD2K/HTTP) |
| `<config>/state/integrations.json` | **Authoritative (Sensitive)** | **Yes (Encrypted)** | API keys, outbound proxy, custom indexers, rate schedule, notification webhooks |
| `<config>/state/watchlist.json`, `subscriptions.json`, `watch-history.json` | **Authoritative** | **Yes (Daily)** | Watchlist rules, RSS/search subscriptions, cross-device resume history |
| `<config>/state/p2p-identity.json`, `bt-dht-nodes.json`, `kad-nodes.json`, `ed2k-servers.json` | **Warm P2P State** | Recommended | Stable eD2K/KAD identity and good-node bootstrap caches |
| `<config>/media-catalog.json`, `state/provider-health.json`, `state/tracker-health.json` | **Rebuildable Cache** | Optional | Automatically refreshed from upstream providers |
| `<config>/media-previews/`, `<config>/state/pieces/` | **Rebuildable Cache** | Optional | 12-frame JPEGs and BitTorrent piece verification DBs (re-verified automatically) |
| `<cache-root>/cloud-torrent-media/` | **Ephemeral** | **No** | Temporary HLS segments & bounded `512 MiB` subtitle cache |
| `<downloads>/` & `<media>/` | **User Data** | Per storage policy | Active staging files and organized permanent media library |

### Restoring from Backup

1. Stop `cloud-torrent` so background workers do not overwrite restored JSON files.
2. Restore `<config>/` preserving ownership (`cloud-torrent:cloud-torrent` or `10001:10001`) and strict permissions (`chmod 600 <config>/state/integrations.json`).
3. Ensure `<downloads>/` and `<media>/` paths referenced in `cloud-torrent.json` exist and are writable.
4. Start `cloud-torrent` and confirm `GET /readyz` returns HTTP `200`.

---

## 7. Monitoring, Structured Logging & Alerting

### Health, Metrics & Diagnostic Endpoints

| Endpoint | Auth | Recommended Use |
| --- | --- | --- |
| `GET` / `HEAD /healthz` | None | Load balancer / Kubernetes `livenessProbe` (`200 {"status":"ok"}`) |
| `GET` / `HEAD /readyz` | None | Container `HEALTHCHECK` / `readinessProbe` (verifies engine running + all 6 config/storage directories writable; returns `503` on failure, cached `15s`) |
| `GET` / `HEAD /metrics` | Basic Auth | Zero-dependency Prometheus `0.0.4` text exposition (`http_requests_total`, per-route latency histograms, slow requests, panics, torrent/rate/disk/media/playback gauges, runtime heap/goroutines, client RUM counters) |
| `GET /api/health` | Basic Auth | Detailed storage/readiness checks and low-disk headroom status |
| `GET /api/diagnostics` | Basic Auth | Zero-PII JSON snapshot of version, uptime, heap/GC memory, request/error/slow counters, top API route `p50/p95/p99` latencies, catalog freshness, library/preview counts, active HLS jobs, and client telemetry summary |
| `POST /api/telemetry` | Basic Auth | Rate-limited (`60` batches/min per IP, max `16 KiB` / `32` events) zero-PII client RUM & error ingestion (`page_view`, `action`, `vital`, `playback`, `api_error`, `api_slow`, `js_error`, `promise_error`) |
| `GET /api/telemetry/summary` | Basic Auth | Aggregated client Web Vitals (`TTFB`/`DCL`/`FCP`/`LCP`/`TTFF` `p50`/`p95`), deduplicated recent client errors, and top API routes powering **Settings -> Diagnostics** |
| `GET /api/network/status` | Basic Auth | Live P2P snapshot (`p2p`: BT DHT, eD2K HighID/server health, KAD v2 firewall status, active scheduled rate limit, and tracker/provider reliability counts) |

### Structured Logs, Levels & Request Tracing

- **Unified `slog` stream:** All HTTP, background operation, and Go stdlib (`log.Printf`) output emits through one structured logger on `stderr` carrying `service="cloud-torrent"` and `version="<semver>"`.
- **Flags & env vars:** `--log-level` / `LOG_LEVEL` (`debug`, `info`, `warn`, `error`, default `info`), `--log-format` / `LOG_FORMAT` (`json` or `text`, default `json`), and `--log` (also log `2xx`/`3xx` requests).
- **Trace correlation & slow-request warnings:** Every response emits `X-Request-ID` and W3C `traceparent`. Key events include `server_started`, `server_shutdown_complete`, `http_request`, `http_panic`, `slow_http_request` (`WARN` for non-streaming requests `>= 2000ms`), `operation_started`/`operation_finished`, and `client_error`.
- **Security headers:** Every response includes `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`, `X-Frame-Options: DENY`, `Permissions-Policy`, and strict `Content-Security-Policy`; `Strict-Transport-Security` (`max-age=31536000; includeSubDomains`) is added automatically over TLS or `X-Forwarded-Proto: https`.
- Under `systemd`, inspect live logs with `journalctl -u cloud-torrent.service -f`.

### Prometheus Scrape Config & Recommended Alert Rules

```yaml
scrape_configs:
  - job_name: cloud-torrent
    scrape_interval: 15s
    metrics_path: /metrics
    static_configs:
      - targets: ['127.0.0.1:3000']
    # basic_auth: { username: admin, password: <secret> }
```

Recommended alert expressions:
1. **Handler Panic (Critical):** `increase(cloud_torrent_http_panics_total[5m]) > 0`
2. **5xx Spike (Critical):** `sum(rate(cloud_torrent_http_requests_total{status_class="5xx"}[5m])) / clamp_min(sum(rate(cloud_torrent_http_requests_total[5m])), 1) > 0.05`
3. **API p95 Latency (Warning):** `histogram_quantile(0.95, sum by (le, route) (rate(cloud_torrent_http_request_duration_seconds_bucket{route=~"/api/(state|library|search|movies|media-library)"}[5m]))) > 2`
4. **Low Disk Space (Warning):** `cloud_torrent_disk_free_bytes / clamp_min(cloud_torrent_disk_total_bytes, 1) < 0.10`
5. **Frontend Error Burst (Warning):** `increase(cloud_torrent_client_errors_total[10m]) > 10`
6. **Goroutine Leak (Warning):** `cloud_torrent_go_goroutines > 2000` for `10m`

### Privacy-First Client Telemetry (RUM)

The browser client (`web/src/telemetry.ts`) batches anonymized events every `15s` (or on `visibilitychange`/`pagehide` via `sendBeacon`) to `POST /api/telemetry`. Filenames, movie titles, search queries, magnet/eD2K URIs, query strings, filesystem paths, and credentials are never collected and are additionally redacted server-side.

### Push Notifications & HMAC Webhook Verification

Configure push notifications in **Settings -> Integrations & notifications** for `download_complete`, `import_complete`, `watchlist_match`, `subscription_match`, and `low_disk` (configurable threshold in GB, 6-hour dedupe cooldown):

- **Supported Channels:** Custom HTTP(S) Webhook, Telegram Bot, Bark, Feishu, and WeCom.
- **Webhook HMAC Verification:** When `webhookSecret` is set, Cloud Torrent sends `X-CloudTorrent-Signature: sha256=<hex>` computed as `HMAC-SHA256(secret, rawRequestBody)`. Verify it in constant time on your receiver before acting on the payload.
- **Live Test:** Click **Test notifications** (`POST /api/integrations/notifications/test`) to verify all enabled channels; transport errors are automatically sanitized so tokens/keys never leak into logs or responses.

---

## 8. Capacity Tuning & Hardware Transcoding

### Low-Memory VPS Tuning (`GOMEMLIMIT`)

Set `GOMEMLIMIT` to roughly 60–70% of the memory available to Cloud Torrent (leaving headroom for OS page cache and optional `ffmpeg` subprocesses):

| Host / Container RAM | Recommended `GOMEMLIMIT` | Automatic Engine Profile |
| --- | --- | --- |
| `512 MiB` | `256MiB` | Tight profile: max 16 conns/torrent, 4 half-open, 100 peer high-water, `8 MiB` unverified cap, 1 piece hasher |
| `1 GiB` | `512MiB` | Balanced low-RAM profile: max 32 conns/torrent, 8 half-open, 200 peer high-water, `32 MiB` unverified cap, 1 piece hasher |
| `2 GiB+` | *(unset or `1GiB`+)* | Standard high-throughput profile |

### Hardware Video Acceleration (Optional Fallback Transcoding)

Cloud Torrent defaults to **Direct Play** and **lossless `-c:v copy` fMP4 HLS** (zero GPU/CPU video encoding). For clients requiring H.264/AAC fallback transcoding, pass through host GPU devices in Docker Compose:

- **Intel QSV / AMD VAAPI (Linux):**
  ```yaml
  devices:
    - /dev/dri:/dev/dri
  group_add:
    - "render" # or numeric GID of host /dev/dri/renderD128
  ```
- **NVIDIA NVENC:** Install NVIDIA Container Toolkit and add `gpus: all` (or `deploy.resources.reservations.devices`) with `NVIDIA_DRIVER_CAPABILITIES=compute,video,utility`.
- Select `Auto`, `NVENC`, `QSV`, or `VAAPI` in **Settings -> Playback & automation**, and check `hardwareEncoder` in `GET /api/integrations` to confirm detection.
