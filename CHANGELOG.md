# Changelog

All notable changes to **Cloud Torrent** are documented in this file. Cloud Torrent uses sequential patch versioning (`0.1.N`) where every tagged release `v0.1.N` matches `./cloud-torrent --version` and passes full Go race, frontend unit, Playwright E2E, and real-FFmpeg integration CI checks.

---

## [0.1.125] — Automated Release (2026-12-17)

- fix: stabilize CI persistence tests (`1669606`)
- fix: make release retries idempotent (`36c594a`)
- ci: harden release and deployment pipelines (`216c0c4`)
- chore(deps): Bump @videojs/html from 10.8.0 to 10.9.0 (#86) (`954fab0`)
- ci: avoid duplicate dev pipelines (`ed7bee3`)
- chore(deps-dev): Bump vite from 8.4.1 to 8.4.2 (#84) (`3c12d86`)
- chore(deps-dev): Bump tsx from 4.23.15 to 4.23.16 (#85) (`b8b9a88`)
- chore(deps): Bump docker/setup-buildx-action from 4.3.0 to 4.4.1 (#83) (`7aa5744`)
- chore(deps): Bump sigstore/cosign-installer from 3.8.2 to 4.1.4 (#82) (`97b5dd1`)
- chore(deps): Bump actions/upload-artifact from 4 to 7 (#81) (`c934c56`)
- chore(deps): Bump aquasecurity/trivy-action from 0.35.0 to 0.36.0 (#80) (`ba58a8e`)
- chore(deps): Bump actions/setup-java from 4 to 6 (#79) (`ee22124`)
- fix: preserve transfer error alerts (`748dfb6`)
- ci: streamline release workflow (`70592a1`)

---

## [0.1.124] — Complete Multi-Platform Official Release (Binaries + GHCR Docker + Mobile APK/IPA)

### Highlights (Cumulative since v0.1.119)
- **Self-Hosted Auth, OAuth 2.0 / OIDC (PKCE), Reverse-Proxy SSO & Zero-SMTP Admin Email Invites:** Pure-Go OIDC Discovery + RS256/ES256 JWKS verification, GitHub/Google presets, Cloudflare Access RS256 JWT & trusted Forward-Auth, 4-role RBAC (`admin`/`member`/`viewer`/`kid`) with `allowedLocations` isolation, First-Run `--setup-mode`, break-glass `cloud-torrent auth reset-admin` CLI, 60s passwordless mobile QR pairing, Scoped Bearer Tokens (`device`/`api`/`fleet`/`metrics`), and short-lived HMAC signed M3U streams.
- **Full-Stack Security Hardening (13 Audit Gaps Closed):** Storage root confinement (`--allowed-roots`, `--lock-storage-paths`, sensitive host path blocking), Fleet & DLNA SSRF elimination, FFmpeg sandboxing for offline packs & trickplay, AES-256-GCM at-rest state encryption, PBKDF2-HMAC-SHA256 passwords/PINs, revocable persistent `jti` sessions, safe `127.0.0.1` unauthenticated bind default, and Mobile deep-link confirmation + strict TLS.
- **10-Pass Mobile Battery & UI Rendering Optimization + Complete `zh-CN` Localization:** Adaptive polling, fine-grained `ValueNotifier` rebuild isolation, zero-rebuild hidden-overlay video playback, native Android/iOS battery fixes, plus full `zh-CN` dynamic server-message localization and `AGENTS.md` governance.
- **Production Testing, CI/CD & IaC:** Real-server authenticated Chromium E2E, legacy plaintext state cold-upgrade migration test, error-blocking CodeQL SARIF gate, Docker runtime smoke test + Trivy CRITICAL CVE scan, canary-first `deploy-fleet.sh` with live security smoke checks, and versioned `deploy/` systemd & Docker Compose templates.

### Fixed in v0.1.124
- **CI Docker Runtime Smoke Permissions (`.github/workflows/ci.yml`):** Used `sudo chown`/`sudo rm` for UID `10001` bind-mounted temp volumes on non-root GitHub runners so multi-arch GHCR container publish passes cleanly after smoke + Trivy checks.
- **Automatic Mobile APK/IPA Release Attachment (`.github/workflows/mobile.yml`):** Triggered `Mobile CI` on `v*` tags (avoiding `GITHUB_TOKEN` non-chaining on `on: release`) so Android APKs, iOS unsigned IPA, and `SHA256SUMS-mobile.txt` attach automatically to every tagged GitHub Release.

---

## [0.1.123] — Production-Grade Testing, CI/CD, IaC Templates & Official Multi-Platform Release

### Highlights (Cumulative since v0.1.119)
- **Self-Hosted Auth, OAuth 2.0 / OIDC (PKCE), Reverse-Proxy SSO & Zero-SMTP Admin Email Invites:** Pure-Go OIDC Discovery + RS256/ES256 JWKS verification, GitHub/Google presets, Cloudflare Access RS256 JWT & trusted Forward-Auth, 4-role RBAC (`admin`/`member`/`viewer`/`kid`) with `allowedLocations` isolation, First-Run `--setup-mode`, break-glass `cloud-torrent auth reset-admin` CLI, 60s passwordless mobile QR pairing, Scoped Bearer Tokens (`device`/`api`/`fleet`/`metrics`), and short-lived HMAC signed M3U streams.
- **Full-Stack Security Hardening (13 Audit Gaps Closed):** Storage root confinement (`--allowed-roots`, `--lock-storage-paths`, sensitive host path blocking), Fleet & DLNA SSRF elimination, FFmpeg sandboxing for offline packs & trickplay, AES-256-GCM at-rest state encryption, PBKDF2-HMAC-SHA256 passwords/PINs, revocable persistent `jti` sessions, safe `127.0.0.1` unauthenticated bind default, and Mobile deep-link confirmation + strict TLS.
- **10-Pass Mobile Battery & UI Rendering Optimization + Complete `zh-CN` Localization:** Adaptive polling, fine-grained `ValueNotifier` rebuild isolation, zero-rebuild hidden-overlay video playback, native Android/iOS battery fixes, plus full `zh-CN` dynamic server-message localization and `AGENTS.md` governance.

### Added in v0.1.123
- **Real-Server Authenticated Browser E2E & Legacy Upgrade Tests (`tests/e2e/auth-rbac.spec.mjs`, `scripts/test-integration.mjs`, `internal/server/state_upgrade_migration_test.go`):** Added end-to-end Chromium integration coverage for `--setup-mode` onboarding, 60s mobile pairing exchange, Admin email invite activation, member `/api/state` redaction, and session revocation, plus a cold-upgrade migration test verifying zero-loss loading and AES-256-GCM upgrade of legacy plaintext state files.
- **CI Security & Container Gates (`.github/workflows/codeql.yml`, `ci.yml`, `mobile.yml`, `scripts/extract-changelog.mjs`):** Added error-blocking CodeQL SARIF gate, Docker runtime smoke test (UID `10001`, `/healthz`, `/readyz`, FFmpeg, `auth hash-password`), Trivy `CRITICAL` image scan, automated curated `CHANGELOG.md` release-notes extraction for GoReleaser, conditional Cosign release image signing, and `SHA256SUMS-mobile.txt` for Android/iOS release packages.
- **Canary CD & Versioned IaC Templates (`scripts/deploy-fleet.sh`, `deploy/docker-compose.yml`, `deploy/systemd/`, `deploy/fleet.conf.example`, `SECURITY.md`):** Externalized fleet inventory out of git, added `--canary` rollout + post-deploy security smoke verification + webhook notifications, added versioned `systemd` and Docker Compose templates, and updated `SECURITY.md`.

---

## [0.1.122] — Self-Hosted Auth, OAuth/OIDC (PKCE), Reverse-Proxy SSO, Admin Email Invites & Scoped Tokens

### Added
- **Unified Multi-User RBAC & Persistent Sessions (`internal/server/auth_rbac.go`, `auth_security.go`):** Added 4-role capability matrix (`admin`, `member`, `viewer`, `kid`), AES-256-GCM encrypted `users.json` & restart-resilient `sessions.json`, `--public-url`, non-admin `/api/state` path redaction, and per-user `allowedLocations` media library isolation.
- **Admin Email Invites (`internal/server/auth_rbac.go`, `auth_oidc.go`, `auth_proxy.go`, `web/src/SettingsDomainPanels.tsx`):** Zero-SMTP admin invites by email (`POST /api/auth/invites`) with 7-day one-time invite links (`/login?invite=...`). Invited users can either sign in directly via matching verified Social/OIDC email (auto-claiming the invite) or activate a local email+password account.
- **Native OAuth 2.0 / OIDC with PKCE `S256` (`internal/server/auth_oidc.go`, `auth_jwks.go`):** Zero-dependency Go stdlib OIDC Discovery + RS256/ES256 ID Token JWKS verification + `nonce`/`state` CSRF binding + GitHub/Google presets + strict default-deny allowlist & group-to-role mapping (`--oidc-provider`, `--oidc-issuer`, `--oidc-client-id`, `--oidc-client-secret`, `--oidc-allowed-emails`, `--oidc-allowed-domains`, `--oidc-admin/member/viewer-groups`).
- **Reverse-Proxy Forward-Auth & Cloudflare Access JWT (`internal/server/auth_proxy.go`, `auth_jwks.go`):** Trusted-proxy header SSO (`--auth-proxy-header`, `--auth-proxy-groups-header`, `--auth-proxy-secret`, `--auth-proxy-logout-url`) plus pure-Go RS256 JWKS verification for Cloudflare Access (`--cf-access-team-domain`, `--cf-access-audience`) with fail-safe startup checks.
- **First-Run Setup Mode & Break-Glass CLI (`internal/server/auth_proxy.go`, `cmd/cloud-torrent/main.go`):** Added `--setup-mode` (15-min one-time Setup Token printed to server logs) and local CLI commands `cloud-torrent auth reset-admin` and `cloud-torrent auth hash-password`.
- **Scoped Device/API/Fleet/Metrics Tokens, 60s Mobile QR Pairing & Signed M3U Streams (`internal/server/auth_tokens.go`, `federation.go`, `watch_history.go`, `mobile/`):** Added encrypted `tokens.json`, one-click 60s passwordless mobile pairing code exchange (`POST /api/auth/device/pair` & `/exchange`), Flutter `Bearer` token + custom proxy headers support, Fleet peer Bearer token auth, and short-lived HMAC signed stream URLs for external M3U players (VLC/IINA/Infuse).

---

## [0.1.121] — Full-Stack Security Hardening (Storage, SSRF, RBAC, FFmpeg Sandbox, Revocable Sessions & Mobile)

### Security
- **Storage Root Boundaries (`internal/server/media_storage.go`, `server.go`, `api.go`):** Always block sensitive host/system directories (`/etc`, `/proc`, `/sys`, `/root`, `.ssh`/`.aws`/`.gnupg`/`.kube`/`.config`, and exact user home dir) in `DownloadDirectory` and `MediaDirectories`, and added `--allowed-roots` / `ALLOWED_STORAGE_ROOTS` and `--lock-storage-paths` / `LOCK_STORAGE_PATHS`.
- **Fleet Federation SSRF Elimination (`internal/server/federation.go`):** Rejected path/query/fragment/userinfo in peer `baseUrl`, enforced `netpolicy` IP pinning (with optional `--allow-private-fleet` CIDR allowlist while unconditionally blocking loopback and cloud IMDS `169.254.0.0/16`), disabled HTTP redirects, added response header timeouts, and strictly validated peer `streamPath`.
- **Signed Multi-User RBAC & Hardened Profile PINs (`internal/server/profiles.go`, `api.go`, `files.go`, `integrations.go`, `notifications.go`, `subscriptions.go`, `share_links.go`, `media_library.go`, `web/src/*`, `mobile/lib/*`):** Switched PIN hashing to PBKDF2-HMAC-SHA256 (210,000 iterations) with per-IP brute-force rate limiting, issued server-signed `HttpOnly` `ct_profile` cookie & `X-Profile-Token` tokens, failed closed on unknown or PIN-protected admin profiles, and enforced `enforceAdminProfile` across all sensitive write endpoints.
- **FFmpeg Sandboxing for Offline Pack & Trickplay (`internal/server/media_offline_pack.go`, `media_trickplay.go`):** Routed offline pack transcoding and trickplay generation through `openDownloadRoot` + tokenized loopback HTTP source + `-protocol_whitelist http,tcp -format_whitelist`, plus bounded concurrency semaphores and a 10 GiB LRU cache / 1 GiB free-disk guard.
- **DLNA Cast LAN Confinement (`internal/server/cast_dlna.go`):** Confined DLNA HTTP requests to RFC1918/ULA private LAN IPs (blocking loopback, cloud IMDS, and public hosts), disabled redirects, enforced same-origin `<controlURL>`, and required admin profile for `cast/play` and `cast/control`.
- **Revocable Sessions, Trusted Proxies, Safe Bind Default & Share Rate Limits (`internal/server/auth_security.go`, `server.go`, `watch_history.go`, `share_links.go`):** Added `jti`-tracked server-side session revocation (`POST /api/auth/logout` & `POST /api/auth/logout-all`) with `Secure` logout cookies, `--trusted-proxies` CIDR validation (default `127.0.0.1/32,::1/128`) for `X-Forwarded-*` headers, bounded `authFailures` map, safe loopback `127.0.0.1` default when unauthenticated (override via `--allow-unauthenticated-public`), Range-independent share `MaxViews` counting, and per-IP share rate limiting.
- **Secrets at Rest, `--auth-file` & CSV Escaping (`internal/server/secret_box.go`, `integrations.go`, `federation.go`, `sync_providers.go`):** Added `--auth-file` / `AUTH_FILE` and `pbkdf2-sha256$` password hashes, transparent AES-256-GCM encryption for sensitive state JSON files (`integrations.json`, `fleet-nodes.json`, `sync-providers.json`) with seamless plaintext migration, and CSV formula injection escaping.
- **Mobile Deep-Link Confirmation, Biometric Lock Guard & Strict TLS (`mobile/lib/app/app.dart`, `AndroidManifest.xml`, `network_security_config.xml`, `Info.plist`):** Queued external deep links while locked and required explicit confirmation dialogs for `cloudtorrent://`, `magnet:`, `ed2k:`, and `.torrent` links; disabled Android `allowBackup` and global cleartext HTTP via `network_security_config.xml`, and removed iOS `NSAllowsArbitraryLoads` while keeping `NSAllowsLocalNetworking`.

---

## [0.1.120] — Complete zh-CN Translation for Dynamic Server Warnings & Mobile Localization + AGENTS.md

### Added
- **Bilingual Localization Rule (`AGENTS.md`):** Documented mandatory static and dynamic server-message localization rules across Go, Web, and Flutter clients.
- **Dynamic Server Warning & Error Localization (`web/src/i18n.ts`, `web/src/zh-CN.ts`, `web/src/app.tsx`, `web/src/search.tsx`, `web/src/utils.ts`, `web/src/SettingsDomainPanels.tsx`, `web/src/DownloadsWorkbench.tsx`, `mobile/lib/core/i18n/app_strings.dart`):** Added `translateDynamicZh()` / `AppStrings.translateServerMessage()` pattern translators and full `zh-CN` dictionary entries for `Low disk space`, `Downloads auto-paused: free disk space (...) dropped below ... GiB safety threshold.`, `Media location "..." is unavailable`, storage health checks, provider search warnings, fleet node stats, profile roles, junk sweep reasons, and 30+ remaining Mobile strings.
- **10-Pass Mobile Battery & UI Rendering Optimization (`mobile/`):**
  - Adaptive single-shot polling scheduler in `AppController` (`4s` Downloads active, `15s` other tabs active, `30s`/`60s` idle, exponential `8s→60s` error backoff, paused when locked or during fullscreen cinema playback) + structural state/watch-history diff gating.
  - Decoupled `MaterialApp` (`chromeVersion` + cached static `ThemeData`), lazy tab mounting in `AppShell`, scoped `stateVersion`/`watchHistoryVersion`/`prefsVersion` listeners across all 5 screens and Settings sub-pages (eliminating global `AnimatedBuilder(controller)` rebuild storms).
  - Bounded poster decoding (`memCacheWidth: 360`, `maxWidthDiskCache: 480`, `imageCache` 60 MiB cap), `RepaintBoundary` isolation on cards & audio bar, cached Trickplay sprites, and conditional TV focus wrappers.
  - Eliminated 15–30 Hz hidden-overlay player `setState` storms, released `WakelockPlus` on pause, reduced progress sync to movement-gated `30s` intervals, lowered mpv buffer to 24 MiB with explicit hardware acceleration, throttled audio bar to 1 Hz `positionNotifier`, and disposed native `libmpv` `Player` on audio stop.
  - Memoized/debounced O(N log N) filtering & O(1) watchlist lookup across Media Library, Discover, and Resource Search (`addAutomaticKeepAlives: false`).
  - Offloaded `>= 64 KiB` JSON responses to worker isolates (`compute`), fixed LAN URL bypass on 7 API endpoints, capped offline download concurrency to 2 with coalesced manifest writes and `>= 1.5s` native notification IPC gating.
  - Hardened Android `OfflineDownloadService` (deduplicated `notify()` instead of repeated `startForeground`) & `MainActivity` (`MediaSession.release()` on stop) and fixed iOS `AppDelegate` `AVAudioSession.setActive(false)` + background `NWPathMonitor` pause + QR `AVCaptureSession` cleanup.

---

## [0.1.119] — Cross-Platform Windows/macOS/Linux Official Release

### Fixed
- **Windows Cross-Compilation (`internal/server/storage_guardian.go`, `.github/workflows/ci.yml`):** Replaced Unix-only `syscall.Statfs` in `storage_guardian.go` with the build-tagged `diskSpaceBytes` helper so GoReleaser builds cleanly for all Linux, macOS, and Windows targets (`386`, `amd64`, `arm`, `arm64`), and added Windows + macOS cross-compile checks to `ci.yml`.

---

## [0.1.118] — Official Full-Stack Release (Web + Go + Mobile + Observability + CI/CD)

### Fixed
- **Empty-Message Recoverable Transfer Error (`web/src/LibraryTree.tsx`):** Only attach `.torrent-error` / `role="alert"` on transfer attention banners when `torrent.Error` contains a non-empty error string, keeping status-only recoverable error states clean.

---

## [0.1.117] — Full CI Release Readiness & Mobile/Error Accessibility Fixes

### Fixed
- **Torrent Error Alert Semantics (`web/src/LibraryTree.tsx`):** Restored `.torrent-error` and `role="alert"` on transfer error banners so screen readers announce asynchronous torrent errors immediately.
- **Mobile Media Library Header Grid (`web/src/app.css`):** Fixed CSS cascade order where `.page-top-bar` overrode `@media (max-width: 700px) .media-review-heading { display: grid }`, restoring the compact 3-row mobile grid on `320px`/`390px` viewports.
- **Media Library Loading & Search Empty State (`web/src/media-library.tsx`, `web/src/ui-primitives.tsx`, `web/src/search.tsx`):** Removed duplicate `Loading your library…` screen-reader label on `SkeletonRows` above the heading and preserved `.search-empty-filter` class on `EmptyState`.
- **Full CI Green (`internal/engine/node_cache_test.go`, `.github/workflows/codeql.yml`, `tests/e2e/*.spec.mjs`):** Stabilized BT DHT cache count check for live-network runners, switched CodeQL SARIF output to artifact upload for non-GHAS repositories, and aligned all 516 Playwright E2E and real-FFmpeg integration assertions with the v0.1.108–v0.1.116 UI upgrades.

---

## [0.1.116] — CI/CD Hardening, Modular Test Suite, Fleet Deploy Script & Bilingual Docs Sync

### Added
- **CI/CD & Security Automation (`.github/workflows/ci.yml`, `mobile.yml`, `codeql.yml`, `.github/dependabot.yml`):**
  - Split monolithic CI `test` job into 4 parallel jobs (`web-unit-and-assets`, `go-test`, `web-e2e`, `integration`) with explicit `timeout-minutes`, Go `-race -coverprofile` coverage summary, Playwright failure artifact uploads, and a strict `web/assets` committed-bundle drift gate.
  - Upgraded `mobile.yml` to `actions/checkout@v7.0.1`, added minimal `permissions`, `web/src/tokens.css` path triggers, `--coverage`, and automatic `attach-release-assets` uploading Android APKs & iOS IPA to GitHub Releases.
  - Added weekly Dependabot updates (`gomod`, `npm`, `github-actions`, `docker`, `pub`) and CodeQL security analysis (`go`, `javascript-typescript`).
- **Standardized Fleet CD & Container Fix (`scripts/deploy-fleet.sh`, `Dockerfile`):**
  - Added idempotent atomic deployment script with `.prev` binary backup, `/healthz` + `/readyz` readiness checks, and automatic rollback on failure.
  - Exposed `50008/tcp` and `50008/udp` (eD2K/KAD) in `Dockerfile`.
- **Test Governance, Modular E2E & Flutter Screen Tests (`tests/unit/docs.test.mjs`, `tests/e2e/ui-*.spec.mjs`, `scripts/test-integration.mjs`, `mobile/test/screens_widget_test.dart`):**
  - Added automated bilingual doc parity, broken-link, and API coverage test (`docs.test.mjs`).
  - Split 10,341-line `tests/e2e/ui.spec.mjs` into `ui-helpers.mjs` + 5 domain spec files; renamed 7 version-numbered Go test files in `internal/server/` to domain names; extended `scripts/test-integration.mjs` with live `/metrics`, `/api/telemetry`, and `Permissions-Policy` assertions; added Flutter screen widget tests for Downloads, Discover, and Resource Search.
- **Documentation Sync & Screenshot Refresh (`docs/`, `scripts/capture-docs-screenshots.mjs`):**
  - Merged `docs/operations/production-observability.md` into bilingual `docs/guide/production-operations(.zh-CN).md` and removed the duplicate `docs/operations/` directory.
  - Updated `api`, `getting-started`, `testing`, and `docs/README` in both English and Simplified Chinese, and regenerated `docs/images/*.png` via `scripts/capture-docs-screenshots.mjs`.

---

## [0.1.115] — Production Observability, Structured Logging, Prometheus Metrics & Privacy-Safe Frontend Telemetry

### Added
- **Unified Structured Logging (`internal/server/observability.go`, `internal/server/server.go`):** Bridged Go stdlib `log` output into `slog` so 100% of stderr logs use one uniform structured format (`service`, `version`, `level`, `time`, `msg`) with new `--log-level` (`LOG_LEVEL`) and `--log-format` (`LOG_FORMAT`) options plus structured `server_started` and `server_shutdown_complete` lifecycle logs.
- **Prometheus `/metrics`, Per-Route RED Histograms & Slow-Request Alerting (`internal/server/metrics.go`, `internal/server/diagnostics.go`):** Added zero-dependency Prometheus 0.0.4 `/metrics` endpoint exposing HTTP request counts by status class, per-route latency histograms (`p50`/`p95`/`p99` in `/api/diagnostics`), `slow_http_request` warnings (`>= 2s` on non-streaming routes), domain event counters, P2P transfer rates, torrent state gauges, disk free/total bytes, media library & playback gauges, and Go runtime heap/goroutine/GC stats.
- **Privacy-Safe Client Telemetry & RUM (`internal/server/telemetry.go`, `web/src/telemetry.ts`, `web/src/Diagnostics.tsx`):** Added rate-limited, zero-PII `POST /api/telemetry` & `GET /api/telemetry/summary` endpoints and browser instrumentation for global JS/Promise errors, Core Web Vitals (`TTFB`, `DCL`, `FCP`, `LCP`), playback TTFF/errors, slow/failed API calls, and view/action counts, surfaced in a live **Settings → Diagnostics** observability panel alongside a link to `/metrics`.
- **Security Headers & Runbook (`internal/server/server.go`, `docs/operations/production-observability.md`):** Added `Permissions-Policy` on all responses, automatic `Strict-Transport-Security` over HTTPS / `X-Forwarded-Proto: https`, and a production observability & alerting runbook.

---

## [0.1.114] — Custom Themed Recent-Search Combobox Dropdown

### Improved
- **Replaced Native Browser Search Autocomplete (`web/src/search-history.tsx`, `web/src/AppShell.tsx`, `web/src/app.css`):** Added `autoComplete="off"` to all search inputs across the app (preventing jarring OS-native form autofill popups) and introduced a shared, accessible, theme-aware custom recent-search combobox dropdown (`.search-history-menu`, matching `.custom-select-list` tokens in both Dark and Light themes) attached to all 4 primary search inputs (`#search-query`, `#movies-filter-query`, `#library-filter`, `#media-filter`) with live prefix-prioritized filtering, matched substring highlighting, keyboard navigation (`↑`/`↓`/`Enter`/`Esc`), per-item deletion, and one-click clear.

---

## [0.1.113] — Unified Sticky Page Headers Across All 4 Primary Views

### Improved
- **Sticky Page Headers (`web/src/AppShell.tsx`, `web/src/app.css`, `web/src/media-library.tsx`):** Extended Downloads' frosted-glass sticky header behavior to `Movies & TV` (`.movies-heading.page-top-bar`), `Resource search` (`form#search-form.discover-heading.page-top-bar` lifted to a direct child of `#discover-view` so it remains pinned through all search results), and `Media library` (`.media-review-heading.page-top-bar`, automatically unsticking while the inline `#media-player-slot` video player is active and scrolling smoothly to reveal the filter drawer when opened mid-scroll). Added `overflow: visible` on `.page-shell-canvas`, `.movies-view`, and `.media-review`, unified mobile `top: 0` stickiness at `<= 700px`, updated card/row `scroll-margin-top`, and added Playwright scroll-pinning assertions covering all 4 primary views.

---

## [0.1.112] — Single-Row Resource Search Title & Query Bar

### Improved
- **Merged Resource Search Row 1 & Row 2 (`web/src/AppShell.tsx`, `web/src/app.css`):** Placed `<h2>Resource search</h2>` and `.search-query-row` inline together inside `.discover-heading.page-top-bar` within `#search-form` — matching `Media library`'s compact Row-1 header rhythm on desktop while wrapping cleanly on narrow mobile viewports.

---

## [0.1.111] — Light Theme Palette Polish & Unified Row-1 Page Header Across All 5 Views

### Fixed & Improved
- **Refined Light Theme Palette (`web/src/tokens.css`, `web/src/app.css`):** Introduced dedicated semantic tokens (`--surface-track`, `--surface-selected`, `--surface-selected-item`, `--ink-selected`, `--poster-ink`, `--poster-ink-muted`, `--accent-active-fg`) so Light mode renders recessed cool-gray segmented tracks (`#e6e9f2`) with crisp elevated white active thumbs (`#ffffff`) and dark ink (`#12141c`), eliminating all dark charcoal blocks and black-on-black text on `EN/中文`, `Movies/TV/Watchlist`, top navigation, settings sidebar, and dropdowns; restored readable light subtitles (`--poster-ink-muted`) over poster card dark scrims and clean neutral toast color on `.notice`.
- **Unified Row-1 Page Header (`.page-top-bar`) Across All 5 Primary Views (`web/src/AppShell.tsx`, `web/src/app.css`):** Modeled all views after `Media library` so `Movies & TV`, `Resource search`, `Downloads`, `Media library`, and `Settings` each begin on Row 1 at the exact same top-left coordinates with a visible `20px` `<h2>` page title; placed Downloads' `#add-dialog` cleanly underneath the Row-1 `Downloads` header + status strip so the sticky filter bar stays compact.

---

## [0.1.110] — Self-Contained Downloads Item Rows with Flush-Right Actions

### Improved
- **Removed Archaic Finder Table Header (`web/src/AppShell.tsx`, `web/src/LibraryTree.tsx`, `web/src/app.css`):** Dropped the `.library-columns` (`Name | Date modified | Kind | Size`) table header and empty `—` columns in favor of self-contained, modern item rows where kind, size, date, progress, speed, ETA, and queue position live cleanly inline inside each item's metadata line.
- **Flush-Right Action Rail (`.library-row-end`):** Anchored all row action buttons (`Ready to import`, `Stream now`, `Prioritize`, `Pause/Resume`, `Cancel`, and `⋯`) flush against the far-right edge of every row across active single-file downloads, folder downloads, queued tasks, pending children, and completed files — giving titles maximum breathing room and spanning the `4px` progress bar cleanly across the full item width.

---

## [0.1.109] — Unified 4-Column Row Anatomy for Single-File, Folder & Queued Downloads (#61)

### Improved
- **Single Unified 5-Track 4-Column Downloads Grid (`web/src/LibraryTree.tsx`, `web/src/app.css`):** Unified pure transfers, active single-file downloads, active folder downloads, queued tasks, and disk items onto the exact same aligned 4-column grid (`Name & Progress | Date modified | Kind | Size`) plus a flow-based trailing action slot — eliminating `position: absolute` action-button overlap on long titles and keeping desktop columns pixel-aligned (`<= 1.5px`) across every row state.
- **Consistent Icon, Kind & Target Size Inference:** Unfused transfers now infer the same 24px file/folder/torrent SVG icons, Kind labels, and `targetBytes` Size column as disk-fused rows; active single-file rows now show `targetBytes` instead of `0 B`/partial disk size and expose inline `Stream now` for playable video/audio.
- **Cleaner Queued Transfer Presentation (`web/src/LibraryTree.tsx`, `web/src/app.tsx`, `web/src/zh-CN.ts`):** Queued transfers now display their global queue position (`Queue #N` / `队列 #N`), hide noisy `ETA unknown` and `0 / 0 peers`, omit empty 0% progress bars while retaining 4px progress bars on partially downloaded queued tasks, promote `Prioritize` as their primary action, and render identical attention/rollback/error banners across both fused and unfused rows.

---

## [0.1.108] — Global UI Specification Unification, Theme Parity & Holistic Codebase Refactoring (#53–#60)

### Added & Improved
- **Unified Full-Canvas Page Shell (`#53`):** Aligned `Resource search` and `Downloads` with `Movies & TV`, `Media library`, and `Settings` via `.page-shell-canvas` so all 5 primary views share one consistent full-canvas layout rhythm and bottom-bordered header hierarchy.
- **Accessible In-App Prompt Modal (`#54`):** Added `<dialog id="prompt-dialog">` (`web/src/prompt-dialog.ts`) with inline validation, masked `type="password"` PIN entry, and focus restoration, replacing all 4 remaining browser-native `window.prompt()` calls across `SavedViewsBar`, `CommandPalette`, and `SettingsDomainPanels`.
- **Standardized Controls, Single-Track Settings Save & Semantic Errors (`#55`):** Replaced raw `×` close buttons with `actionIcon('close')`, converted boolean toggles in `SettingsDomainPanels` and `DownloadsWorkbench` to `SwitchField`, unified API key / proxy / watch-sync saving onto the dirty-only floating `Save settings` bar, and rendered panel errors with semantic `.torrent-error` + `role="alert"`.
- **Canonical Breakpoints & Shared UI Primitives (`#56`):** Consolidated 10 scattered CSS media-query widths into 4 canonical breakpoints (`1024px`, `900px`, `700px`, `460px`), and introduced reusable `EmptyState` and `SkeletonRows` (`web/src/ui-primitives.tsx`) across Search, Media Library, Settings, and Downloads Workbench.
- **Resource Search Filter Chips & Global Keyboard Shortcuts (`#57`):** Added removable `#search-active-chips` + `Reset filters` bar matching `Movies & TV` and `Media library`, extended `/` focus shortcut to Settings, added `Esc` to exit Downloads selection mode, and surfaced shortcut hints in `CommandPalette`.
- **Web Dark / Light / System Theme Support (`#58`):** Added `:root[data-theme="light"]` semantic palette overrides in `web/src/tokens.css`, zero-flash startup initialization (`web/src/theme.ts`), and Appearance controls in both Settings and the Profile Switcher popover.
- **Flutter Mobile Token Parity & Shared Widgets (`#59`):** Aligned `CinemaColors` and `AppRadius` in `mobile/lib/app/theme.dart` 1:1 with `web/src/tokens.css` (`#E50914`, `#0B0B0D`, `#17171B`, `4/6/8/12/16px` radii), added `AppSpacing` / `AppTextStyles` and shared `CinemaBadge` / `CinemaFilterChip` / `CinemaSheetHeader` / `CinemaEmptyState` widgets (`mobile/lib/core/widgets/cinema_widgets.dart`).
- **Design System Docs & Automated CI Guards (`#60`):** Updated `docs/design/design-system.md` and `design-system.zh-CN.md`, and expanded `tests/unit/design-system.test.mjs` to ban native `prompt`/`confirm`/`alert`, enforce the canonical breakpoint whitelist, enforce SVG close icons, and assert Web↔Flutter token parity.

### Refactored
- **Go Backend Cleanup:** Removed 10 confirmed dead unexported functions across `internal/server`, `internal/engine`, and `internal/ed2k`; extracted shared `Server.stateFilePath` and `writeAtomicStateJSON` helpers consolidating atomic state persistence across 6 server modules (`saved_views.go`, `profiles.go`, `share_links.go`, `transfer_history.go`, `federation.go`, `sync_providers.go`).
- **Web & Mobile Cleanup:** Extracted shared `transferMetrics` helper in `LibraryTree.tsx` reusing `utils.ts` transfer helpers, pruned 18 dead CSS class rules from `web/src/app.css`, removed duplicate Flutter `_Badge`/`_ProtoTag`/`_Chip` widgets, and removed 2 unused `AppStrings` getters.

---

## [0.1.107] — Downloads Transfer Sorting, Priority Bump, Bulk Transfer Actions, Speed Sparkline & Completed Archive Move (#48–#52)

### Added & Improved
- **Multi-Dimensional Transfer Sorting with Direction Toggle & Jitter Guard (`#48`):** Exposed `QueueOrder` in engine torrent snapshots and added transfer-aware sort modes (`Download speed`, `Progress`, `Shortest ETA`, `Peers`, `Queue order`, plus `Name`, `Recently modified`, and `Largest first`) with an ascending/descending direction toggle (`#library-sort-dir` + `/api/library?dir=asc|desc`), per-scope persistence, anti-jitter stabilization during live speed ticks, and matching sort controls in the Flutter mobile Downloads screen.
- **One-Click Priority Bump / Move to Top (`#49`):** Added `Engine.PrioritizeTorrent` and admin-protected `POST /api/torrents/{infohash}/prioritize` to move any unfinished transfer to `QueueOrder = 1`, clear pause/stall cooldowns, preempt active slots immediately when `MaxActiveDownloads` is full, and persist the updated order across restarts; surfaced one-click `Prioritize` buttons in Web and Flutter mobile Downloads views.
- **Bulk Transfer Actions in Selection Mode (`#50`):** Extended Downloads selection mode (`#library-select`) to cover both pure transfer rows and fused transfer+folder rows, adding contextual `Prioritize`, `Resume`, `Pause`, `Swap source` (for attention tasks), and `Remove / Delete selected` bulk actions.
- **Live Speed Sparkline & Total Remaining Queue ETA (`#51`):** Added a 60-sample rolling throughput SVG sparkline (`#stat-sparkline`) and live total remaining queue volume + aggregate ETA readout (`#stat-queue-eta`) with peak/current speed tooltip in the Downloads header status strip.
- **Completed Scope Quick Organize & Move to Folder (`#52`):** Added admin-protected `POST /api/library/move` using strict `os.Root` path validation inside `DownloadDirectory` (protecting active/incomplete transfers and rejecting collisions/traversals), plus contextual `Batch import` and `Move completed to folder…` (defaulting to `done`) quick actions in the `Completed` scope and selection bar.

---

## [0.1.106] — Dirty-Only Floating Settings Save Bar, 3-Group Settings Navigation & Single-Row Downloads Tools

### Improved
- **Dirty-Only Floating Settings Save Bar Across All Sections (`web/src/AppShell.tsx`, `web/src/app.tsx`, `web/src/SettingsIntegrations.tsx`, `web/src/SettingsDomainPanels.tsx`, `web/src/app.css`):** Removed persistent clean-state bottom save bars across all 7 Settings sections — the page stays 100% uncluttered until you actually edit a setting, at which point a unified floating bar (`Unsaved changes` + `Discard changes` + `Save settings`) appears smoothly across `Storage & downloads`, `Playback & automation`, `API keys & metadata`, and `Devices, sync & fleet`.
- **Clearer 3-Group (`2 + 3 + 2`) Settings Navigation (`web/src/AppShell.tsx`, `web/src/zh-CN.ts`):** Reorganized the sidebar into 3 intuitive mental-model groups: `Downloads & storage` (Storage & downloads, Disk guardian & cleanup), `Media & automation` (Playback & automation, API keys & metadata, Torrent indexers), and `Devices & access` (Devices, sync & fleet, Profiles, security & system).
- **Single-Row Downloads Quick Add (`web/src/AppShell.tsx`, `web/src/DownloadsWorkbench.tsx`, `web/src/app.css`):** Shortened the workbench trigger to `Tools` (`工具`) and merged it directly into the single `.quick-add-form` row so it no longer takes a dedicated second line.

---

## [0.1.105] — Keep Core Download Switches Directly Accessible in Settings

### Fixed
- **Core Download Toggles Visibility (`web/src/AppShell.tsx`):** Kept core download behavior toggles (`Start new torrents automatically`, `Upload to peers`, `Keep seeding completed torrents`) directly visible in the `Downloads & queue` card while keeping optional automation & disk-protection settings in their collapsible disclosure, restoring 100% keyboard-focus and design-system E2E parity.

---

## [0.1.104] — Accurate Task States, Reversible Source Swaps, Complete Batch Previews, Saved Views & Flush Mobile Nav (#39–#47)

### Added & Improved
- **Separate New Film Releases from New Uploads (`#39`):** Added strict full-date (`YYYY-MM-DD`) verification (`parseVerifiedReleaseDate` / `isRecentFilmRelease`) rejecting year-only, missing, and future dates; added a `Film release date` window filter (Last 90/180/365 days) distinct from `Torrent published`; labeled cards distinctly as `New release` vs `New upload`.
- **Decluttered Media Posters Prioritizing Playback & Watch Progress (`#40`):** Replaced poster status rendering with `mediaPosterStatus`, omitting default `Ready` badges on playable stored items, moving preview generation/errors strictly to Details, and ensuring multi-episode groups stay playable whenever any member is ready.
- **Complete Batch Import Preview & Explicit Per-Item Selection (`#41`):** Categorized skipped items into `conflict`, `blocked`, and `unresolved` with full summary counts; rendered every ready and skipped row (even when 0 ready), added individual checkboxes + `Select all ready` / `Clear selection`, submitted only checked IDs with their preview tokens, and reported stale-preview and partial success/failure outcomes separately.
- **Unfinished, Active & Needs-Attention Download States (`#42`):** Renamed the broad scope to `Unfinished` with `All / Active / Queued / Paused` breakdown pills; aligned clicking the `Active` metric pill directly with the active sub-filter; added conditional overlapping `Needs attention` scope (never double-counted in `All`) flagging import conflicts, disk-protection pauses (`PausedReason="disk"`), actionable errors, and chronic stalls (`StallCount >= 3`) while protecting manual pauses and normal queueing.
- **Reversible Source Replacement & Manual Pause Protection (`#43`):** Protected manually paused and disk-paused tasks from automatic replacement, rejected audio albums/ISOs/wrong-episode candidates via strict `candidateMatchesHint`, preserved original task & partial files in a `"replaced"` paused state instead of deleting on swap, added `POST /api/torrents/{hash}/rollback-source` (`Restore original`), and logged swaps and rollbacks in transfer history.
- **Per-Profile Saved Discovery & Library Views (`#44`):** Added `GET/POST/DELETE /api/saved-views` persisted in `config/state/saved_views.json` isolated by `X-Profile-Id`, exposed verified `hasChineseSub` on Media Library items alongside strict `Runtime` (`Under 2 hours` / `<90m` / `>150m`), and mounted `SavedViewsBar` with save/apply/rename/update/delete + removable active filter chips on both Discovery and Media Library.
- **Deduplicated Settings & Condensed Server Status (`#45`):** Removed duplicate Mobile Pairing from `Storage & downloads` (single canonical editor in `Devices, sync & fleet`), removed the duplicate `"Unsaved changes"` pill (keeping one styled `#settings-save-status` indicator), and condensed `#settings-overview-strip` into a collapsible 1-line summary that auto-expands on degraded health.
- **Compact Downloads Header, Unified Workbench Entry & Flush Mobile Bottom Bar (`#46`):** Consolidated workbench triggers into a single `#downloads-workbench-trigger` button with positive staged count badge, hid total disk capacity into storage details, de-emphasized secondary transfer tech stats on narrow screens, and made Web mobile `.main-nav` flush edge-to-edge to the viewport bottom (eliminating the 8px floating gap) while adding a crisp top hairline and compact 64dp height to Flutter's `NavigationBar`.
- **On-Demand Specialist Player & Device Admin Disclosures (`#47`):** Grouped VR projection, rotation/mirror/zoom, color sliders, GPU enhancements, A–B Loop, and 5-band Equalizer/sync under clearly labeled collapsible disclosures in Player Studio, and grouped Bookmarklet & Multi-Node Fleet Federation under compact collapsed device-tool cards in Settings.

---

## [0.1.103] — Deduplicated Compact Downloads Header & Inline Telemetry Pills

### Improved
- **Deduplicated 2-Row Sticky Downloads Header (`web/src/AppShell.tsx`, `web/src/app.tsx`, `web/src/app.css`):** Consolidated `#status-strip` into compact inline pill badges (`↓ Speed`, `Active N`, `Free Space`) right alongside the Downloads heading on Row 1, paired scope filters with the search/sort toolbar on Row 2, and hid duplicate `"Download"` label, duplicate `"N unfinished downloads"` subtitle, and redundant root `#library-count` badge when scope tabs already display exact counts.

---

## [0.1.102] — Unified Full-Bleed Cinema Poster Cards in Media Library

### Improved
- **Unified Media Library & Movies & TV Poster Cards (`web/src/app.css`):** Styled `.media-list-card` identically to `.movie-card` — full-bleed `2:3` poster cards with matching `190px` grid density, bottom gradient scrim overlaying title and metadata inside the poster (removing dangling text below cards), pinned progress bar at the card bottom, and matching hover lift + poster zoom transitions.

---

## [0.1.101] — Cleaner Media Library Gallery Without Duplicate Continue-Watching Row

### Improved
- **Streamlined Media Library Top Area (`web/src/AppShell.tsx`, `web/src/media-library.tsx`, `web/src/app.css`):** Removed the redundant standalone `#media-continue-rail` horizontal row above the Media Library poster wall since in-progress titles are already surfaced cleanly via the `#media-filter-continue` toolbar filter button and native per-card progress bars, bringing the poster grid straight to the top of the page.

---

## [0.1.100] — Unified Document Scrolling & Integrated Downloads Telemetry Bar

### Improved
- **Unified Document Scroll Across All 5 Primary Pages (`web/src/app.css`):** Removed the desktop `100dvh; overflow: hidden` inner-scroll lock on `#media-view` so Movies & TV, Resource Search, Downloads, Media Library, and Settings all share one consistent native window scrollbar with sticky headers/sidebars; added a short-viewport overflow guard (`max-height` + `overflow-y: auto`) to `.settings-sidebar`.
- **Integrated Downloads Sticky Telemetry Bar (`web/src/AppShell.tsx`, `web/src/app.tsx`, `web/src/app.css`):** Merged `#status-strip` (Download Speed, Active Count, Free Disk Space) directly into the sticky `#library-view > .library-heading` header so live metrics stay anchored above the transfer rows while scrolling instead of floating in a separate gap; clicking Active filters to Downloading, and clicking Free Space jumps directly to `Settings → Disk guardian & cleanup`.

---

## [0.1.99] — True Full-Canvas Settings Page Layout

### Improved
- **True Full-Width Settings Page (`web/src/app.css`, `web/src/AppShell.tsx`):** Removed the legacy centered `max-width: 900px` bordered dialog container from `.settings-panel` so Settings now renders edge-to-edge on the full 1440px `--page` canvas exactly like `Movies & TV` and `Media library`, with flat first-level `.settings-card` / `.settings-disclosure-card` sections, a framed sticky left navigation rail, a full-width 4-KPI Server Overview bar, and a subtle page-style `← Back` action.

---

## [0.1.98] — Visual Hierarchy, Progressive Disclosure & Full-Page Layout Consistency (#35–#38)

### Added & Improved
- **Full-Page Settings Workspace & Progressive Disclosure (`#35`):** Elevated Settings into a consistent full-page `.panel` workspace with a live 4-KPI **Server Overview Strip** (`Status`, `Free space`, `Active downloads`, `Speed cap`). Replaced flat form walls across `AppShell.tsx`, `SettingsDomainPanels.tsx`, and `SettingsIntegrations.tsx` with **Summary-First Disclosure Cards** (`<details class="settings-disclosure-card">`) carrying live status pills on collapsed headers (Automation & Disk Protection, Secondary API providers, Outbound Proxy, Scheduled Speed Limits, 5-Channel Notifications, Cleanup Candidates, Junk Sweeper, Mobile QR Pairing, Bookmarklet, Trakt/Douban Sync, and Audit Log), on-demand `+ Add peer node` / `+ Add profile` drawers, and compact 1-line Built-in Indexer rows with expandable `Configure` panels.
- **Downloads Slide-Over Workbench Sheet (`#36`):** Upgraded `DownloadsWorkbench.tsx` from inline vertical expansion into a sleek right-side **Slide-Over Drawer** (`.workbench-sheet`) with internal segmented tabs (`Batch film list`, `Batch import ready`, `Transfer history`) and `Escape` dismissal so active transfers stay front-and-center above the fold.
- **Unified Media Library Filter Drawer & Active Filter Chips (`#37`):** Consolidated secondary Media Library controls (`Favorites`, `Unwatched`, `Missing Chinese subtitles`, `Genre`, `Year`, `Surprise me`) into a collapsible `#media-more-filters` panel with live active count badge and a removable `#media-active-chips` bar, achieving complete toolbar parity with `Movies & TV`.
- **Flutter Mobile Filter & Sort Bottom-Sheet Parity (`#38`):** Replaced the 3 stacked horizontal chip rows in `mobile/lib/features/media_library/media_library_screen.dart` with a clean Search + `Filter & Sort` modal bottom sheet (with live badge count) + removable active `InputChip` bar, unifying progressive disclosure across Web and Mobile.

---

## [0.1.97] — Commercial Settings Center, Downloads Workbench, Cmd+K Palette & Cinema UI Refactor (#30–#34)

### Added & Improved
- **Web Settings Center Refactor (`#30`):** Replaced the flat 4-tab + 11-accordion Settings layout with a responsive 2-column grouped Settings Center (`Core operations`: Storage & downloads, Disk guardian & cleanup, Playback & automation; `Ecosystem & security`: API keys & metadata, Torrent indexers, Devices, sync & fleet, Profiles, security & system) featuring live keyword search (`#settings-search`), vertical+horizontal WAI-ARIA keyboard navigation, flat domain cards (`web/src/SettingsDomainPanels.tsx`), and an explicit unsaved-changes dirty pill on the sticky save bar.
- **Downloads Workbench (`#31`):** Promoted everyday batch operations out of Settings into an inline `DownloadsWorkbench` toolbar (`web/src/DownloadsWorkbench.tsx`) right inside `Downloads`, providing one-click collapsible drawers for Batch Film List (`FILMS.txt`), One-Click Batch Import Ready (with live staged count), and the filterable Transfer History Ledger.
- **Topbar Family Profile Switcher & Global `Cmd+K` Command Palette (`#32`):** Added a 1-click Family Profile Switcher popover (`#profile-switcher-btn` / `#profile-switcher-menu` with PIN verification and quick Sign Out) and a global `Cmd+K` / `Ctrl+K` Command Palette (`web/src/CommandPalette.tsx`) to jump straight to Media Library titles, main views, Settings sections, or global BT/eD2K searches.
- **Web Media Library Cinema Upgrade (`#33`):** Added a horizontal **Continue Watching** rail (`#media-continue-rail`) with instant 1-click resume (hidden cleanly when empty), an ambient blurred Cinema Backdrop wash behind `MediaDetailHero`, and a quick **Missing Chinese Subtitles** filter toggle (`?missingChineseSub=1`) with inline batch-fill CTA.
- **Flutter Mobile Grouped 2-Level Settings Hub (`#34`):** Refactored `mobile/lib/features/settings/settings_screen.dart` from a 22-row monolithic card into a clean Server + Profile hero card and 6 grouped navigation cards with live summaries (`Playback & Offline`, `Storage, Bandwidth & History`, `Subscriptions, Sync & Fleet`, `Network Health & Integrations`, `Appearance`, `Security & Diagnostics`) drilling into dedicated sub-pages.

---

## [0.1.96] — Deep Security, Concurrency & UX Review Fixes

### Fixed
- **Branded `/login` HTML Escaping & Audit Log Compaction (`internal/server/auth_security.go`):** Escaped `Server.Title` with `html.EscapeString` on `/login`, loaded persisted audit history on startup, and compacted `audit.log` automatically above 512 KiB.
- **Offline Pack Data Race (`internal/server/media_offline_pack.go`):** Copied `offlinePackJob` snapshot inside `offlinePackMu` before encoding JSON.
- **Auto-Import & Batch-Import Lifecycle (`internal/server/storage_guardian.go`, `internal/server/media_batch_import.go`, `internal/server/media_batch_enrich.go`):** Passed cancellable request/worker `ctx` to `archiveCompleted` (eliminating background teardown races under `-race`) and removed unnecessary 2-second per-item sleep during stored-library batch subtitle enrichment.
- **DLNA Cast & Fleet Federation Hardening (`internal/server/cast_dlna.go`, `internal/server/federation.go`):** Enforced admin profile role on `POST /api/cast/devices`, bound outbound HTTP calls to `r.Context()`, validated `baseUrl` scheme/host on `cast/play`, rejected path separators in proxied fleet stream `itemId`, closed idle transport connections after proxied streams, and populated `libraryCount` in `/api/fleet/overview`.
- **Bookmarklet CSRF Compatibility (`web/src/SettingsAdvancedPanels.tsx`, `web/src/app.tsx`):** Updated the browser Bookmarklet to open a safe same-origin `/?add=<link>` navigation that prefills Quick Add instead of issuing a cross-origin POST blocked by `sameOrigin` CSRF defenses.
- **Mobile Native Brightness Double-Dimming & Bluetooth Previous Track (`mobile/lib/features/player/cinema_player_screen.dart`):** Disabled the software black dimming veil whenever native OS screen brightness is active (preventing dark double-dimmed video), and wired Bluetooth `'previous'` command handling.

---

## [0.1.95] — Zero-mmap RSS Cap, Auto-Swap Worker, Junk Sweeper, Transfer Ledger & Branded Login (#22–#29)

### Added & Improved
- **Zero-mmap RSS Cap & `MADV_DONTNEED` (`#22`):** Defaulted `TORRENT_STORAGE_DEFAULT_FILE_IO=classic` (`pread`/`pwrite`) in `cmd/cloud-torrent/main.go` so sustained multi-stream downloads eliminate multi-GiB kernel mmap RSS bloat while keeping full `ReleaseCompletedFiles` eviction; added Linux `MADV_DONTNEED` reclamation in `third_party/torrent/storage/file-io-mmap.go` for explicit `mmap` users.
- **Background `AutoReplaceStalled` Worker (`#23`):** Added a 2-minute background worker in `Server.Run()` that automatically replaces metadata-timed-out or chronically stalled (`StallCount >= 3`) transfers when `AutoReplaceStalled` is enabled, bounded by a per-title 2-attempt cap and 15-minute cooldown.
- **Post-Import Junk & Empty-Folder Sweeper (`#24`):** Added `GET /api/storage/junk-preview` and TOCTOU-safe `POST /api/storage/junk-clean` (strictly protecting active transfers and any folder containing an unimported main video) across Backend, Web, and Mobile.
- **Persistent Transfer History Ledger (`#25`):** Added bounded 500-entry `config/state/transfer-history.json` ledger (`GET/DELETE /api/transfer-history`) tracking completed and source-swapped transfers across Backend, Web, and Mobile.
- **Paginated Media Library & Batch Chinese Subtitle Queue (`#26`):** Added optional `offset`/`limit`/`total` and `missingChineseSub=1` filtering on `GET /api/media-library`, plus `GET/POST /api/media-library/batch-enrich` with live progress across Backend, Web, and Mobile.
- **Mobile 720p Compact Offline Cache (`#27`):** Added `POST /api/media/offline-pack` and seekable Range `GET /api/media/offline-pack/{id}?download=1` (`libx264` 720p AAC MP4) plus Original vs 720p Compact choice on Mobile `MediaDetailScreen`.
- **Bidirectional Telegram Bot & Browser Bookmarklet (`#28`):** Added authorized-chat Telegram Bot long-polling (`/status`, `/find`, `/add`, `/import`) in `internal/server/telegram_bot.go` and a copyable zero-install browser Bookmarklet in Web Settings.
- **Branded Dark-Cinema `/login` Page (`#29`):** Served strict-CSP `/login` + `/login.js` integrated with rate-limited `HttpOnly` session cookies for interactive browser visits while preserving `401 WWW-Authenticate: Basic` for API/CLI/Mobile clients.

---

## [0.1.94] — Production Hardening, Batch Workflows & Fleet Federation (#14–#21)

### Added & Improved
- **Engine Memory Slimming & Auto `GOMEMLIMIT` (`#14`):** Applied bounded default peer/buffer/hasher caps in `clientConfig()`, explicitly released all live peer connections on queued/inactive loaded torrents via `SetMaxEstablishedConns(0)`, and added automatic soft `debug.SetMemoryLimit` in `cmd/cloud-torrent/main.go`.
- **Heuristic Scheduler v2 (`#15`):** Added slow-leech rotation (`< 50 KiB/s` for `2m`), almost-done protection (`>= 85%` completion), `10m` metadata resolution timeout, and exported `StallCount`.
- **Dead-Torrent Source Swap (`#16`):** Added `POST /api/torrents/{hash}/replace-source` + `AutoReplaceStalled` config flag and 1-click **Swap source** UI across Web & Mobile.
- **One-Click Batch Canonical Media Import (`#17`):** Added `GET /api/media-library/batch-import/preview` and `POST /api/media-library/batch-import/confirm` with token-verified canonical naming, conflict skipping, optional auto-subtitles, and Web/Mobile UI.
- **Active Disk Low-Water Auto-Pause Circuit Breaker (`#18`):** Added `DiskAutoPauseGiB` (default `20 GiB`) and a 15-second disk watchdog that automatically pauses all active downloads and raises a health warning before disk exhaustion.
- **Built-In Batch Film List Importer (`#19`):** Added `/api/batch-list/{parse,search,enqueue}` with strict title+year+quality+codec+size & original-language verification plus Web/Mobile batch list import panels.
- **Multi-Node Fleet Federation (`#20`):** Added `/api/fleet/{nodes,overview,media,pull}` and proxied cross-node streaming `/api/fleet/nodes/{nodeId}/stream/{itemId}` with Web & Mobile Fleet UIs.
- **Public Security Hardening & Mobile Update Checker (`#21`):** Added per-IP brute-force auth rate limiting (`429` + `Retry-After`), HMAC-signed `HttpOnly` session cookie login/logout (`/api/auth/{login,logout,status}`), persistent audit log (`/api/audit-log`), and Mobile GitHub Releases update check.

---

## [0.1.93] — Heuristic Stall-Rotation Scheduler & Default 10 Concurrent Downloads

### Added
- **Heuristic Zero-Speed Stall-Rotation (`internal/engine/scheduler.go`, `internal/engine/torrent.go`):** Active download slots that stay at `< 1 KiB/s` with zero byte growth for `60s` while other queued transfers are waiting now automatically yield their slot, rotate to the tail of the queue with progressive cooldown (`2m → 4m → 8m → 16m`), and promote queued transfers immediately. Actively downloading transfers are never rotated out, and stall counters reset automatically once real progress resumes or on manual restart.
- **Default 10 Concurrent Downloads (`internal/engine/config.go`, `internal/server/storage_paths.go`):** Raised the default `MaxActiveDownloads` for new configurations to `10` (`engine.DefaultMaxActiveDownloads`, still fully configurable including `0` for unlimited).

---

## [0.1.92] — Strong-Scenario Full-Stack Upgrade (#2–#13)

### Added
- **Sequential Stream-While-Downloading (`#2`):** Added `GET /api/torrents/{infohash}/stream` (auto-selecting primary video or `?file=...`) plus 1-tap **Stream now** buttons on active torrents across Web (`Transfers.tsx`) and Flutter Mobile (`DownloadsScreen` + `CinemaPlayerScreen`).
- **Expiring Signed Guest Share Links (`#3`):** Added `internal/server/share_links.go` (`POST /api/media/share`, `GET/DELETE /api/media/shares`, public single-item `/share/{token}` cinema player page and `/api/share/{token}/{info,stream,sidecar}`) plus Web & Mobile Share Link UIs.
- **Zero-Touch Post-Download Pipeline & NAS Storage Guardian (`#4`):** Added opt-in `AutoImportCompleted`, `AutoFetchSubtitles`, and `DiskLowWarningGiB`, `GET /api/storage/overview` (`statfs` root capacity + watched-old/unimported cleanup candidates), and `POST /api/storage/cleanup` across Go, Web, and Mobile.
- **Seek Thumbnail Storyboards / Trickplay (`#5`):** Added cached on-demand FFmpeg sprite + WebVTT generation (`GET /api/media/trickplay/{id}/{vtt,sprite.jpg}`) with floating scrub thumbnail previews in Web (`videojs.ts`) and Mobile (`CinemaPlayerScreen`).
- **Multi-Version Movie Merging & Cross-Library Cast/Director Links (`#6`):** Grouped multi-version copies of the same movie into a single poster card with a **Version Picker** and clickable cast/director library filtering across Web & Mobile.
- **Multi-User Family Profiles & Mobile Biometric Lock (`#7`):** Added `internal/server/profiles.go` with `X-Profile-Id`-isolated watch history/favorites, optional PIN verification, and non-admin destructive guards, plus native Android/iOS biometric/device-credential lock on Mobile.
- **Mobile Player Pro (`#8`):** Added libmpv dual subtitles (`secondary-sid`), native Android/iOS OS brightness & volume gestures, smart Skip Intro button, and Sleep Timer across `CinemaPlayerScreen` & `AudioPlayerController`.
- **Mobile `.torrent` Upload, Clipboard Smart Detection & External Player Handoff (`#9`):** Added native `.torrent` picker + `ACTION_VIEW` intent upload, foreground clipboard magnet/eD2K/pairing link detection, and signed-URL external player handoff (VLC/Infuse/MX Player).
- **Web SVG QR Pairing, Mobile QR Scanner & Dual LAN/WAN Auto-Switch (`#10`):** Added zero-dependency ISO QR SVG generator in Web Settings (`qrcode.ts`), native iOS/Android QR scan entry, optional `lanUrl` in `ServerProfile`, and automatic 650ms LAN/WAN probing with live `LAN`/`WAN` badge.
- **Background-Resilient Offline Downloads & Data Guards (`#11`):** Added Android `OfflineDownloadService` foreground service + iOS `beginBackgroundTask`, native Wi-Fi/Cellular connectivity guards, 1-tap **Download Season** batch caching, cellular original-quality warning, and Smart Downloads auto-cleanup.
- **Native OS MediaSession, Completion Notifications & Music Queue (`#12`):** Added Android `MediaSession` & iOS `MPNowPlayingInfoCenter`/`MPRemoteCommandCenter`, local download-completion notifications, full Music Play Queue sheet (shuffle/repeat/sleep timer), and iOS PiP hooks.
- **DLNA/UPnP TV Casting (+ AirPlay), Trakt/Douban Sync & Android TV Focus UI (`#13`):** Added pure-Go SSDP + SOAP AVTransport DLNA casting (`internal/server/cast_dlna.go`) with Web/Mobile Cast controls + iOS `AVRoutePickerView`, Trakt API push & Douban/Trakt UTF-8 CSV import/export (`internal/server/sync_providers.go`), and Android TV high-contrast D-Pad focus mode.

---

## [0.1.91] — Fullscreen Mouse Cursor Auto-Hide

### Fixed
- **Fullscreen Idle Cursor & Controls Hide (`web/src/app.css`, `web/src/player.ts`, `web/src/videojs.ts`):** Added `cursor: none` when fullscreen video playback enters idle (`vjs-user-inactive` / `controls-idle`, keeping normal cursor when studio/subtitle/shortcut overlays are open), added a 2.5s fullscreen pointer-inactivity timer so stationary cursors fade out cleanly even when resting over the top bar or controls, and ensured `VideoJS10Player.userActive()` keeps `vjs-user-active`/`vjs-user-inactive` mutually exclusive.

---

## [0.1.90] — Cross-Client (Web + Android/iOS) Deep Review Fixes

### Fixed
- **Web Speed Limit Unit & Pairing Title (`web/src/app.tsx`):** Removed erroneous `* 1024` scaling on `state.RateLimit.downloadRateLimit` (already in bytes/s) in `#stat-speed-cap`, and refreshed `#mobile-pairing-uri` on state updates so custom server titles always appear.
- **Web Movies Filter Reset & Multi-Season Sync (`web/src/movies.tsx`, `web/src/media-library.tsx`):** Included `hideOwned` in active filter counts, filter badge, and Reset Filters; auto-synced `MediaMembers` season filter when episode playback advances across seasons.
- **Mobile Bandwidth Units & Error Handling (`mobile/lib/core/network/api_client.dart`, `mobile/lib/features/settings/settings_screen.dart`):** Converted `KiB/s` input to bytes/s (`* 1024`) on `POST /api/configure`, converted bytes/s back to `KiB/s` when pre-filling the edit dialog, displayed active limits with `formatSpeed()`, and guarded rate-limit saves with `try/catch`.
- **Mobile Integration/Notification Test Output (`mobile/lib/core/network/api_client.dart`):** Parsed `detail` from `/api/integrations/test` and summarized per-channel `results` from `/api/integrations/notifications/test`.
- **Mobile Player Episode Delay Reset, Pending File-Selection CTA & Live Metadata Refresh (`mobile/lib/features/player/cinema_player_screen.dart`, `mobile/lib/features/downloads/downloads_screen.dart`, `mobile/lib/features/media_library/media_detail_screen.dart`):** Reset `sub-delay`/`audio-delay` in `libmpv` when advancing episodes, strongly typed `_TorrentFileSelectionSheet` with a direct **Choose files** CTA on `review` torrents, and refreshed `MediaDetailScreen` immediately from `GET /api/media-library/{id}` after binding metadata.

---

## [0.1.89] — Web Client 20-Iteration Commercial Upgrade

### Added & Improved
- **Player Pro & OS Integration (`web/src/player.ts`, `web/src/AppShell.tsx`):** Added `navigator.mediaSession` OS media keys/lock-screen artwork & position sync, **Playback Info / Stats for Nerds** overlay (`Shift+D` & Studio button), live **Up-Next** countdown timer & progress bar, persisted volume/mute/endMode preferences, and mouse-wheel volume adjustment.
- **Navigation, Shortcuts & Resilience (`web/src/app.tsx`, `web/public/manifest.webmanifest`):** Added floating **Mini-Resume Pill** when an active movie is paused in another tab (1-click return or dismiss), live browser tab title download speed indicator, global keyboard shortcuts (`/` to focus search, `Alt+1`–`4`/`Alt+,` for views), drag-and-drop link support, opt-in browser desktop notifications on background download completion, PWA app shortcuts, and instant `online` reconnect polling.
- **Library, Discover, Search & Settings (`web/src/media-library.tsx`, `web/src/movies.tsx`, `web/src/search.tsx`, `web/src/LibraryTree.tsx`):** Added Media Library persisted sorting (`recent`/`title`/`rating`/`year`/`size`), **Surprise Me** random picker, multi-season filter pills & inline episode progress bars; Movies & TV **Highest rated** sort & **Hide titles in library** toggle; Resource Search persistent **Recent searches** chips, **Smallest first** sort, and 0ms local keyword **Refine results** filter; Downloads status-strip speed-cap quick badge & row-menu **Copy infohash**; and **Mobile app pairing** (`cloudtorrent://connect?...`) in Settings.

---

## [0.1.88] — Accurate Full-Movie Duration Display & Scrub Tooltip

### Fixed & Improved
- **Virtual Timeline Hover/Drag Tooltip & Duration Fallback (`web/src/videojs.ts`, `web/src/player.ts`, `web/src/app.css`):** Added a dedicated `.vjs-virtual-tooltip` so `@videojs/html`'s `<media-slider-value>` no longer overwrites hover/drag timestamps with growing HLS segment lengths; fixed `effectiveDuration()` in compatible HLS mode for chapter ticks, A–B loop bars, and hover labels; and enabled `sourceDuration` virtual-timeline fallback for native files whose `video.duration` is `Infinity`/`NaN` after metadata loads.
- **Mobile Player Duration Fallback (`mobile/lib/features/player/cinema_player_screen.dart`):** Displayed probed `mediaInfo.duration` immediately while `libmpv` buffers the first frame.

---

## [0.1.87] — Playback State Preservation & Full-Movie HLS Seeking

### Fixed & Improved
- **Preserve Playback & View State Across Top Tab Switches (`web/src/app.tsx`, `web/src/player.ts`):** Switching top navigation tabs no longer closes or resets an active movie player—playback pauses cleanly, flushes watch progress, remembers per-view scroll offsets, and resumes at the exact frame and track state upon returning to **Media library** or **Downloads**.
- **Full-Duration HLS Scrubbing & Instant Resume (`web/src/player.ts`, `web/src/videojs.ts`, `web/src/types.ts`):** Wired `start` / `startOffset` into `/api/media/prepare` so compatible HLS remux/transcode streams (such as multi-audio AC3/DTS/TrueHD MKVs) immediately resume from saved positions via FFmpeg input-side keyframe seeking, display full-movie virtual timelines, scrub to any timestamp across the entire movie, and keep text/PGS subtitles, chapters, bookmarks, and Watch History synchronized with `hlsStartOffset`.

---

## [0.1.86] — Security Hardening Release

### Security
- **Outbound Proxy SSRF Defense (`internal/netpolicy`, `internal/server/outbound_proxy.go`):** Enforced `netpolicy.ValidatePublicHost` via `publicHostRoundTripper` on initial requests and every redirect hop across `http://`, `https://`, and `socks5h://` proxies, and wrapped `socks5://` dialing with `netpolicy.WrapDialContext` (DNS resolution + IP pinning). Expanded `netpolicy` to reject IPv6 zone IDs, RFC 2765 SIIT (`::ffff:0:0:0/96`), local/internal suffixes, single-label hostnames, and non-canonical numeric/octal/hex IPv4 literals.
- **ASSRT Subtitle Origin Allowlist (`internal/server/media_subtitles_cn.go`):** Restricted ASSRT subtitle downloads to HTTPS `assrt.net`/`*.assrt.net`/`assrt.org`/`*.assrt.org` without explicit ports or userinfo, and stripped `?token=` URLs from ASSRT search/detail errors.
- **Custom Indexer Same-Origin Secret Binding (`internal/server/integrations.go`, `internal/server/search_custom_indexers.go`):** Bound stored `APIKey`/`Cookie` reuse to matching `(scheme, host, effectivePort)` origins (`sameCustomIndexerOrigin`), cleared stored secrets when an indexer's origin changes on save, and sanitized transport errors in custom indexer and proxy tests.
- **Notification Credential Sanitization (`internal/server/notifications.go`):** Sanitized `*url.Error` transport failures before logging (`log.Printf`) or returning HTTP `502` from `POST /api/integrations/notifications/test` so Telegram bot tokens, Bark keys, and webhook URLs never leak in logs or API responses.

---

## [0.1.83] – [0.1.85] — Pure-Go eD2K & KAD v2 Wire Interop & Reliability

### Fixed & Improved
- **eD2K/KAD v2 Protocol Interop (`v0.1.85`):** Fixed encrypted KAD v6+ UDP replies, v8 `KADEMLIA2_HELLO_RES_ACK`, `KADEMLIA_FIREWALLED2_REQ` + `OP_KAD_FWTCPCHECK_ACK` firewall checks, `nodes.dat` v2 `UDPKeyIP` validation, `OP_IDCHANGE` external IP extraction, partial-block recovery, and data races under `go test -race`.
- **Source Discovery & Handshake Reliability (`v0.1.84`):** Aligned SX2 v3/v4 source exchange, KAD buddy IP encoding, multi-file UDP re-ask pacing, handshake port announcements, queued peer retries, and production search provider filter validation.
- **Large File (`>4 GiB`) eD2K Transfers (`v0.1.83`):** Fixed rotated 64-bit eD2K opcodes (`0xA1`/`0xA2`/`0xA3`) that previously stalled transfers at the `4 GiB` boundary.

---

## [0.1.78] – [0.1.82] — Calm UI Best Practices & Zero-Flicker UX

### Added & Fixed
- **Zero-Flicker Background Polling (`v0.1.82`, `v0.1.79`):** Eliminated periodic DOM flicker in **Downloads** and background library refreshes, stopped idle readiness polling, isolated settings/upload inline errors, synchronized subscription state, and fixed `role="alert"` semantics.
- **UI Interaction Best Practices (`v0.1.81`):** Codified the 7 UI interaction invariants in `docs/design/design-system.md` (bounded inline error lifecycle with dismiss controls and auto-clear on edit/navigation/modal close, non-destructive filters, clean modal hygiene, single-contract form validation).
- **Non-Destructive Search Protocol Tabs (`v0.1.80`):** Switching between **All**, **BitTorrent**, and **eD2K / KAD** filters loaded results in place instead of clearing results.
- **Compact Media Library Continue Watching (`v0.1.78`):** Integrated **Continue watching** directly into the **Media library** filter bar to keep the poster wall compact and focused.

---

## [0.1.74] – [0.1.77] — Unified BT/eD2K/KAD Search, Subscriptions, Proxy, Notifications & Smart CN Subtitles

### Added
- **Smart Chinese Subtitles & Permanent Sidecar Saving (`v0.1.77`):** Added Shooter SVPlayer (zero API key) and ASSRT (`ASSRT_API_TOKEN`) online subtitle search alongside OpenSubtitles, bilingual/Simplified Chinese archive ranking, and one-click permanent UTF-8 sidecar saving (`POST /api/subtitles/save`).
- **Hot-Reload Outbound Proxy (`v0.1.77`):** Added live-reloadable `http`/`https`/`socks5`/`socks5h` outbound proxy support (`OUTBOUND_PROXY` or Settings) with built-in latency probe (`POST /api/integrations/test`).
- **P2P Status, Rate Schedules, Notifications & Subscriptions (`v0.1.76`, `v0.1.77`):**
  - Live P2P diagnostics (`GET /api/network/status`, `POST /api/network/refresh`) for BT DHT, eD2K HighID, and KAD v2.
  - Local-time & overnight scheduled bandwidth limits.
  - Multi-channel push notifications (HMAC-SHA256 Webhook, Telegram, Bark, Feishu, WeCom) with `POST /api/integrations/notifications/test`.
  - Automated RSS/Atom and 1-click saved-search subscriptions (`GET/POST/DELETE /api/subscriptions`, `POST /api/subscriptions/run`).
- **UI Navigation Clarity (`v0.1.75`):** Renamed top-level workspaces to **Resource search** (`资源搜索`) and **Downloads** (`下载`).
- **Unified BT / eD2K / KAD Search (`v0.1.74`):** Added live eD2K server and KAD DHT search alongside 33+ public BitTorrent providers and custom indexers.

---

## [0.1.62] – [0.1.73] — KAD v2 Obfuscation, Subtitle Normalization & Cinema Player Redesign

### Added & Improved
- **eD2K / KAD v2 Full Engine (`v0.1.67`, `v0.1.72`, `v0.1.73`):** Added persistent Kademlia v2 UDP node (`IncomingPort + 1`), RC4 TCP & UDP protocol obfuscation, HighID callbacks, persistent P2P good-node caches (`bt-dht-nodes.json`, `kad-nodes.json`, `ed2k-servers.json`), and anti-ban peer pacing.
- **Subtitle Visual Consistency (`v0.1.70`, `v0.1.71`):** Normalized font scaling, top-cue stacking, ASS style alignment, and Blu-ray PGS track-level anchoring across movies and resolutions.
- **Asian / Chinese Discovery & Metadata (`v0.1.65`, `v0.1.68`, `v0.1.69`):** Added region filters, cross-provider catalog deduplication, Douban/IMDb library badge bridging, and instant hardlink media archiving (`v0.1.64`).
- **Cinema Player Redesign (`v0.1.62`, `v0.1.63`):** Redesigned frosted-glass cinema controls, minimal Plex-inspired OSD, and fixed 10-bit HEVC MP4 escalation + multi-audio fMP4 HLS master playlists (`v0.1.61`).
