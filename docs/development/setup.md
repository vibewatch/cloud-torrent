# Developer Setup & Engineering Invariants

**[简体中文](setup.zh-CN.md)** · **[Docs Hub](../README.md)** · **[Testing Guide ->](testing.md)**

This guide helps new contributors set up a local development environment, understand domain boundaries and non-negotiable engineering invariants, and build/release Cloud Torrent cleanly.

---

## 1. Prerequisites & Local Workflow

- **Go:** Version declared in `go.mod`
- **Node.js:** Current LTS (for Vite + TypeScript build and unit/E2E tests; not required at runtime)
- **FFmpeg & ffprobe (recommended):** With `libx264`, `aac`, `libass`, and DejaVu fonts for real-media Go & browser integration tests
- **Chromium / Chrome (optional):** For Playwright E2E and real-media browser tests (`CHROME_PATH` overrides default `/usr/bin/google-chrome`)

```sh
# 1. Install frontend dependencies & build embedded assets
npm ci
npm run build

# 2. Run the Go backend locally on loopback
go run ./cmd/cloud-torrent --host 127.0.0.1 --port 3000

# 3. Optional: run Vite dev server in a second terminal for instant HMR against :3000
npm run dev
```

Because `web/embed.go` embeds `web/assets/` at Go compile time, always run `npm run build` and commit the updated `web/assets/` alongside frontend source or lockfile edits so pure-Go builds work from any fresh checkout.

---

## 2. Repository Structure

```text
cmd/cloud-torrent/      CLI entrypoint, defaults, and CLI tests
docs/                   Bilingual (en / zh-CN) guides, design, architecture, API, dev docs & screenshots
internal/ed2k/          Pure-Go eD2K/eMule protocol, peer server, MD4 hashset verification
internal/engine/        Unified BitTorrent, eD2K & HTTP transfer lifecycle, scheduler, state persistence
internal/netpolicy/     DNS-validated, address-pinned public-IP SSRF dial policy
internal/server/        HTTP handlers, discovery, search, media library, import planner, streaming & subtitles
third_party/torrent/    Pinned v2-capable anacrolix/torrent fork with documented local fixes
web/
  src/                  React 19 views & strict TypeScript controllers (player, gpu-renderer, pgs-renderer)
  public/               Static inputs & bundled font/library licenses
  assets/               Generated Vite production bundle embedded via //go:embed
  index.html            Vite HTML entry
  vite.config.ts        Build & dev proxy configuration
scripts/                Font/license build prep (`build-web.mjs`) & real-server integration runner
tests/
  unit/                 Node TypeScript unit tests (`tsx --test`)
  e2e/                  Playwright browser specs, config & deterministic fixture server
Dockerfile              Multi-stage non-root Alpine container build
.goreleaser.yml         Cross-platform Linux / macOS / Windows binary packaging
.github/workflows/      CI verification, vulnerability scans & release publishing
```

---

## 3. Domain Authority Boundaries

Cloud Torrent is a **domain-organized monolith**, not microservices. Keep `internal/server` and `web/src/app.tsx` as thin coordinators rather than duplicating domain state machines:

| Owner | Authoritative For | Must Not Decide |
| --- | --- | --- |
| `internal/ed2k` | eD2K wire framing (`0xE3`/`0xC5`/`0xD4`), RC4 TCP & encrypted KAD v2 UDP obfuscation, MD4 `9.728 MiB` + `180 KiB` verification, server/peer/KAD protocols, `server.met` parsing | Filesystem policy, HTTP routing, UI state |
| `internal/engine` | BT/eD2K/HTTP transfer identities, root/symlink-confined opens, verified bytes, queue scheduling, `state.json` | Media library membership, UI navigation |
| `release_catalog.go`, `movies.go`, `series.go`, search providers | Replaceable discovery snapshots, verified metadata, ranked download editions | Whether local files exist or are safe to delete |
| `media_library.go`, `media_discovery.go`, `media_import.go`, `media_archive*.go` | Acquisition links, filesystem identity, read-only import preview + token reservations, verified moves, 12-frame previews, deletion lifecycle | Readiness inferred from torrent percent alone |
| `files.go`, `library.go` | Root-confined filesystem browsing, cursor pagination, quarantine deletion | Bypassing engine verification or protected library roots |
| `media.go`, `media_audio_select.go`, `media_subtitles*.go` | Bounded `ffprobe`, virtual header audio selection, HLS jobs, windowed/cached subtitle extraction | Durable media ownership |
| `internal/netpolicy` | Public unicast IP enforcement on direct and proxied outbound HTTP/tracker/WebSeed/indexer dials | Torrent peer connectivity or provider ranking |
| `web/src` | React presentation, user drafts, focus/selection, client GPU/DSP/PGS rendering | Authoritative file readiness or mutation success after timeout |

---

## 4. Critical Engineering Invariants

### Locking & Concurrency
- **Lock ordering:** Always acquire `Server.opMu` *before* `mediaLibraryManager.mu`. Never hold either lock across network I/O, FFmpeg execution, or preview-worker cancellation waits.
- **Catalog scheduling:** `catalogScheduleMu` guards only scheduler state and wake channel—never hold it across provider I/O or acquire `catalogRefreshMu` under it.
- **Provider capacity:** Every outbound provider call uses `acquireProviderRequest` (`12` slots). Background refreshes, metadata backfills, and health probes must mark `catalogProviderRequest{}` (`<= 6` slots), guaranteeing interactive capacity.
- **Diagnostics lock discipline:** Diagnostic readers take one domain lock at a time, copy aggregates, and release before touching another domain.

### Storage, Durability & State Axes
- **Three non-overlapping roots:** `config`, `downloads`, and `media` must remain distinct absolute directories after `filepath.EvalSymlinks`. Persistent state belongs strictly in `config/state/`, never in `Downloads`.
- **Dirty-only persistence:** `media-library.json` is authoritative user data (corrupt state fails startup rather than silently wiping records). Heartbeat-only `lastSeenAt` ticks stay in memory and never `fsync`; failed saves roll back in-memory cleanup and retry on the next tick.
- **Independent state axes:** Content readiness, preview readiness (`pending -> running -> ready|error` requiring 12 frames; `not-applicable` for audio), import reservation, and deletion (`active -> deleting -> deleted`) are separate axes—never collapse them into one status.
- **Storage boundary validation:** Torrent metainfo paths must validate at engine storage initialization *before* asynchronous magnet metadata can create zero-length files.
- **Auto-completion order:** When seeding is off and `CompletedRetentionHours == 0`, reconcile durable catalog acquisitions *before* calling `Engine.CompleteTorrent`.

### Frontend & Playback Invariants
- **React ownership:** React owns the shell and dynamic views; keep imperative DOM work inside controllers (`player.ts`, `ui-controls.ts`) and never mutate React-owned text/children. Move the existing `media-player-slot` host rather than recreating Video.js.
- **Browser-rendered subtitles:** Subtitle changes never call compatible video conversion or burn subtitles into video. Keep `.vjs-tech` at `opacity: 0.001` behind active WebGPU/WebGL2 canvases so browsers never pause hardware decode.
- **Strong ETags for seeks:** Set strong quoted `ETag` (`"..."`, never `W/"..."`) before `http.ServeContent` on seekable endpoints so `If-Range` stays `206 Partial Content`.
- **Confirmed import tracking:** Confirmed `POST /api/media-library/{id}/import` requests live in the media controller (not the form editor) so leaving inspection never drops in-flight lock tracking or late errors.

---

## 5. Building, Dependencies & Versioning

```sh
# Local binary
go build -o cloud-torrent ./cmd/cloud-torrent

# Docker image
docker build -t cloud-torrent .

# Cross-platform release snapshot
goreleaser build --snapshot --config .goreleaser.yml
```

- **Pinned engine:** `third_party/torrent` holds the pinned v2-capable `anacrolix/torrent` source with fixes documented in `third_party/README.md`. Retain BitTorrent v1 and hybrid protocol support (active formats). Keep `github.com/anacrolix/stm v0.5.0` until upstream DHT drops `Settish.Iter`.
- **Branch flow:** Develop on `dev`. Pull requests targeting `dev` select only affected CI layers, with a stable `CI gate` job; the post-merge `dev` push only updates one rolling `dev -> main` Release PR. The `dev -> main` PR and tag runs always execute the full protected-branch CI, and only a successful merged `main` run triggers the automated `Release` workflow.
- **Versioning (`0.1.N`):** The release workflow verifies that the tested `main` commit belongs to a merged PR, increments the patch version, synchronizes `cmd/cloud-torrent/main.go`, `mobile/pubspec.yaml`, `deploy/docker-compose.yml`, and [`CHANGELOG.md`](../../CHANGELOG.md), then creates the matching `v0.1.N` tag. The tagged CI publishes the release.
- **Atomic publishing:** The tag creates a draft Release, then builds desktop, mobile, and container assets in parallel. Publication waits for all assets and checksums. If branch protection rejects a direct version commit to `main`, the workflow creates an auto-merge synchronization PR instead; the tag still explicitly dispatches CI so the release is not blocked by GitHub's workflow recursion rule.
- **Release assets:** Desktop releases are limited to Linux, macOS, and Windows on `amd64` and `arm64`, named `cloud-torrent_<version>_<os>_<arch>`. Mobile releases include one Android arm64 APK, one universal APK, and one unsigned iOS IPA, all with the same versioned naming scheme; duplicate 32-bit and per-ABI package variants are intentionally omitted.
