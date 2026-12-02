# Cloud Torrent — System & Technical Architecture Document

**[End-User Guide](USER_GUIDE.md)** · **[中文用户指南](USER_GUIDE.zh-CN.md)** · **[Design Document](DESIGN.md)**

This document describes the runtime topology, package architecture, wire-protocol engines, concurrency controls, media/GPU/subtitle pipelines, persistence contracts, security boundaries, and verification suite of Cloud Torrent.

---

## Table of Contents

1. [High-Level System Overview](#1-high-level-system-overview)
2. [Repository & Package Topology](#2-repository--package-topology)
3. [Multi-Protocol Transfer Engine](#3-multi-protocol-transfer-engine)
   - [3.1 Unified Engine & Scheduler (`internal/engine`)](#31-unified-engine--scheduler-internalengine)
   - [3.2 BitTorrent v1 / v2 / Hybrid & Storage Lifecycle](#32-bittorrent-v1--v2--hybrid--storage-lifecycle)
   - [3.3 Pure-Go eD2K / eMule Protocol Stack (`internal/ed2k`)](#33-pure-go-ed2k--emule-protocol-stack-internaled2k)
   - [3.4 Resumable Multi-Range & Chunked HTTP/HTTPS Transfers](#34-resumable-multi-range--chunked-httphttps-transfers)
4. [Discovery, Federated Search & Outbound Concurrency](#4-discovery-federated-search--outbound-concurrency)
5. [Media Library, Discovery & Durable Import Pipeline](#5-media-library-discovery--durable-import-pipeline)
6. [Client-First Cinema Playback Architecture](#6-client-first-cinema-playback-architecture)
   - [6.1 Three-Tier Media Delivery & Virtual Header Track Selection](#61-three-tier-media-delivery--virtual-header-track-selection)
   - [6.2 Windowed Subtitles, Charset Scoring & WebAssembly PGS Renderer](#62-windowed-subtitles-charset-scoring--webassembly-pgs-renderer)
   - [6.3 Three-Tier Video GPU Pipeline & Web Audio DSP Graph](#63-three-tier-video-gpu-pipeline--web-audio-dsp-graph)
7. [Storage Layout & Persistence Model](#7-storage-layout--persistence-model)
8. [HTTP API Surface](#8-http-api-surface)
9. [Security, Resilience & Observability](#9-security-resilience--observability)
10. [Verification & Testing Pyramid](#10-verification--testing-pyramid)

---

## 1. High-Level System Overview

Cloud Torrent ships as a **single statically compiled Go binary** (`CGO_ENABLED=0`) embedding a production React 19 + strict TypeScript + Video.js frontend bundle (`web/embed.go`). Optional `ffmpeg` and `ffprobe` binaries on `PATH` unlock container probing, virtual/HLS audio switching, embedded subtitle extraction, 12-frame visual previews, and hardware-accelerated fallback transcoding.

```mermaid
flowchart TB
    subgraph Browser["Browser Runtime (React 19 + TypeScript + Video.js)"]
        UI["AppShell & Views\n(Movies, Search, Transfers/Tree, Media Library, Settings)"]
        Player["Player Controller\n(MSE / Native Range / Track Sync / Watch History)"]
        GPU["3-Tier Video GPU Renderer\n(HW Overlay -> WebGPU WGSL -> WebGL2 GLSL)"]
        DSP["Web Audio API DSP\n(5.1 Downmix -> Boost/5-Band EQ/Compressor/Spatial)"]
        PGS["Subtitle Engine\n(SRT/VTT/ASS + WASM PGS Bitmap Canvas)"]
        UI --> Player
        Player --> GPU
        Player --> DSP
        Player --> PGS
    end

    subgraph GoBinary["Cloud Torrent Single Go Binary"]
        HTTP["HTTP/TLS Server & Static Asset Cache\n(internal/server + web/embed)"]
        Catalog["Discovery, Watchlist, Metadata & Federated Search\n(33+ Indexers, Custom HTML/RSS/Torznab, Provider Semaphore)"]
        MediaLib["Media Library & Canonical Import Planner\n(Discovery Scanner, Preview Worker, Token Reservations)"]
        MediaStream["Playback & Subtitle Pipeline\n(Virtual EBML/MP4 Remux, fMP4 HLS, NVENC/QSV/VAAPI, Windowed Subs)"]
        Engine["Unified Transfer Engine & Queue Scheduler\n(internal/engine)"]
        BT["BitTorrent v1/v2/Hybrid\n(third_party/torrent)"]
        ED2K["Pure-Go eD2K / eMule Client & Peer Server\n(internal/ed2k)"]
        DLHTTP["Resumable Multi-Range & Chunked HTTP Engine"]
        NetPol["SSRF & Public-IP Dial Policy\n(internal/netpolicy)"]

        HTTP --> Catalog
        HTTP --> MediaLib
        HTTP --> MediaStream
        HTTP --> Engine
        Engine --> BT
        Engine --> ED2K
        Engine --> DLHTTP
        Catalog --> NetPol
        DLHTTP --> NetPol
        ED2K --> NetPol
    end

    subgraph Storage["Isolated Host Volumes"]
        Cfg["/config\nSettings, Catalog, Library JSON,\nState & Root-Scoped Piece DBs"]
        Dl["/downloads\nStaging Transfers &\n.cloud-torrent/deleting"]
        Med["/media\nCurated Movies / TV / Music\n(Hardlinked or Fsynced)"]
        Cache["<cacheRoot>\nEphemeral HLS Segments &\nBounded 512 MiB Subtitle Cache"]
    end

    Browser <-->|"JSON API + 206 Byte-Range + HLS"| HTTP
    GoBinary --> Cfg
    GoBinary --> Dl
    GoBinary --> Med
    MediaStream --> Cache
```

---

## 2. Repository & Package Topology

| Path | Responsibility |
| --- | --- |
| `cmd/cloud-torrent/` | CLI flag/env parsing (`opts`), version injection (`-X main.version=...`), and `server.Server.Run` bootstrap. |
| `internal/ed2k/` | Pure-Go eDonkey2000 / eMule protocol (`0xE3`, `0xC5`, `0xD4` zlib `ProtoPacked`), TCP server login & source queries, UDP global source queries (`OpGlobGetSources2`), inbound/outbound peer wire protocol (`64-bit` `OpCompressedPart64`), `9.728 MiB` MD4 chunk/hashset verification, and `ed2k://` / `server.met(.gz)` parsers. |
| `internal/engine/` | Unified BitTorrent + external (`ed2k`, `http`) transfer lifecycle, active-download queue scheduler, BitTorrent v1/v2/hybrid identity consolidation, root-scoped piece verification storage, sequential piece streaming (`OpenStreamReader`), and journaled state persistence (`config/state/state.json`). |
| `internal/netpolicy/` | SSRF protection enforcing public unicast IP dialing across redirects, custom indexers, HTTP transfers, WebSeeds, and metadata/poster fetches. |
| `internal/server/` | HTTP API & range static server, federated search & EWMA provider/tracker health probers, movie/TV catalog & Chinese metadata enrichment, Watchlist auto-upgrade worker, Media Library scanner & token-bound import engine, virtual EBML/MP4 audio selector, fMP4 HLS/GPU transcoder, and subtitle extraction/OpenSubtitles service. |
| `third_party/torrent/` | Pinned v2-capable `anacrolix/torrent` fork with local fixes for piece-completion handle eviction (`ReleaseCompletedFiles`), BEP-52 hybrid handling, and mmap/file I/O safety. |
| `web/src/` | React 19 views (`AppShell`, `Transfers`, `LibraryTree`, `movies`, `search`, `media-library`, `MediaImportEditor`, `MediaMetadataMatcher`, `SettingsIntegrations`, `Diagnostics`) and strict TypeScript imperative controllers (`player.ts`, `gpu-renderer.ts`, `pgs-renderer.ts`, `codec-capabilities.ts`, `ui-controls.ts`). |
| `web/assets/` | Checked-in Vite production build embedded via `//go:embed` with pre-computed gzip buffers and ETag/immutable cache headers. |
| `tests/` | `tests/unit/*.test.mjs` (Node `tsx` unit suite) and `tests/e2e/*.spec.mjs` (Playwright desktop/mobile, `en`/`zh-CN`, and real-FFmpeg/Chrome integration specs). |

---

## 3. Multi-Protocol Transfer Engine

### 3.1 Unified Engine & Scheduler (`internal/engine`)

`engine.Engine` manages BitTorrent tasks (`map[string]*Torrent`) and external transfers (`ed2k` and `http`/`https` via `external_transfer.go`) behind a single snapshot, file-tree, and queue-scheduling contract:

- **Canonical Identities:**
  - BitTorrent v1: 40-hex SHA-1 `btih`; BitTorrent v2-only: 64-hex SHA-256 `btmh`; Hybrid torrents consolidate duplicate v1/v2 tasks onto one transfer without losing file selections or upload counters, while indexing aliases so either hash resolves API mutations.
  - External transfers (`ed2k://` and `http(s)://`): deterministic 40-hex SHA-1 `TransferID` derived from normalized canonical keys (`ed2k|<lower-md4>|<size>` or normalized URL), ensuring idempotent re-adds, source/WebSeed merging on duplicate `ed2k://` links, and exact Watchlist/Catalog acquisition matching.
- **Active-Download Slot Scheduler (`scheduler.go`):**
  - Enforces `MaxActiveDownloads` (`0` = unlimited) across active piece/segment transfers.
  - Metadata resolution (`Info() == nil`) and file-review tasks (`Reviewing == true`) do not consume download slots.
  - As soon as selected files verify complete (`SelectedReady`), the task releases its active slot immediately—even if background seeding continues.
- **Deadlock-Free Worker Completion:** External transfer workers commit state transitions via `lockIfActive(engineCancel)` so concurrent `Engine.Close()` shutdown calls never deadlock against worker completion callbacks.

### 3.2 BitTorrent v1 / v2 / Hybrid & Storage Lifecycle

- **Root-Scoped Piece Cache:** Piece verification state lives under `config/state/pieces/<download-root-id>/` rather than inside `Downloads`. Changing `DownloadDirectory` never trusts unverified bytes from another directory.
- **`ReleaseCompletedFiles` Storage Optimization:** Once every piece touching a file is verified complete, storage flushes and closes idle OS file descriptors/mmap mappings while keeping active `OpenStreamReader` handles alive and seamlessly reopening files on demand if peer upload requests arrive.
- **Pending Magnet Safety:** Unresolved magnets (`Info() == nil`) have opened zero content paths and protect only the download root and engine state directory—never blocking deletion or import of unrelated completed files in `Downloads`.
- **Sequential Streaming (`OpenStreamReader`):** `/api/stream/<path>` prioritizes urgent piece ranges ahead of the read cursor so active BitTorrent downloads can play sequentially (`Stream now`) while guarding incomplete files from direct uncoordinated file reads.

### 3.3 Pure-Go eD2K / eMule Protocol Stack (`internal/ed2k`)

Cloud Torrent implements the eDonkey2000 (`0xE3`), eMule extended (`0xC5`), and zlib-compressed `ProtoPacked` (`0xD4`) protocols natively in Go without `amule-daemon`:

- **Server Login & Source Discovery (`client.go`):**
  - Connects to configured TCP eD2K servers (imported from built-in defaults, `ed2k://|server|...`, or binary `server.met` / `.met.gz` lists), negotiates `OpLoginRequest` (`0x01`), drains banner/status floods safely under bounded packet budgets, and queries peer sources via TCP `OpGetSources` (`0x19` / `0x58`) and chunked UDP `OpGlobGetSources2` (`<= 32` hashes/packet, inflating `0xD4` `OpGlobFoundSources` packets).
  - Supports live keyword search (`OpSearchRequest` -> `OpSearchResult`) exposed as the built-in `eD2K Network` search provider.
- **Peer Wire Protocol & `>4 GiB` Support (`client.go`, `peer_server.go`):**
  - Exchanges `OpHello` / `OpEmuleInfo`, requests file descriptions and part bitmaps (`OpSetReqFileID`, `OpRequestParts` / `OpRequestParts64` `0x47`), inflates `0xD4` `OpCompressedPart` (`0x40`) and 64-bit `OpCompressedPart64` (`0x48`) blocks for `>4 GiB` Blu-ray rips, and waits up to `1200ms` for `OpFileStatus` bitmaps while parsing late bitmaps dynamically so sparse swarms never misreport full availability.
  - Runs an inbound TCP peer listener (`ServePeerConn`) on the shared incoming port so completed/partial verified chunks can upload to eMule peers when `EnableUpload` is enabled (handling both `0xE3` and `0xD4` peer opcodes).
- **Chunk Verification & WebSeed Fallback (`hash.go`, `ed2k_transfer.go`):**
  - Verifies every `9,728,000`-byte (`9.728 MiB`) part against the negotiated MD4 hashset (`OpHashSetAnswer`) and final root MD4 hash before marking verified completion, blending up to `4` concurrent HTTP `s=` WebSeed workers (`206 Content-Range` enforced) alongside up to `512` peer sources.

### 3.4 Resumable Multi-Range & Chunked HTTP/HTTPS Transfers

- **Smart URL Inspection (`POST /api/url`):** Probes remote HTTP(S) URLs under `netpolicy` SSRF guards; bencoded `.torrent` payloads route to BitTorrent, while direct media/archive responses route to the HTTP transfer engine (`X-Transfer-Protocol: bittorrent|http`).
- **Segmented Range Resume vs Unknown-Length Streams (`http_transfer.go`, `external_transfer.go`):**
  - When the origin advertises `Accept-Ranges: bytes` and a positive `Content-Length`, transfers split across persisted byte segments, verify `206 Partial Content` `Content-Range` headers on resume, and checkpoint progress atomically.
  - When the origin streams chunked data without `Content-Length` (`SizeKnown == false`), the engine tracks live received bytes with `Percent = 0` and `"downloading"` status (never falsely reporting `100%` or `"checking"`), and `/download/` streams progressively via `200 OK` until EOF confirms exact final size.

---

## 4. Discovery, Federated Search & Outbound Concurrency

```mermaid
flowchart LR
    Req["Interactive Request\n(Search / Poster / Metadata / Subtitles)"] --> Sem["acquireProviderRequest\n(12 Total Outbound Slots)"]
    Bg["Background Workers\n(Catalog Refresh / Health Probes)"] --> BgCap["Catalog Cap\n(Max 6 of 12 Slots)"]
    BgCap --> Sem
    Sem --> Health["EWMA Health & Host Cooldown Gate\n(provider-health.json)"]
    Health --> Net["netpolicy Public-IP Dialer"]
    Net --> Up["33+ Built-in Providers +\nCustom HTML / RSS / Torznab"]
```

- **Two-Tier Outbound Concurrency Reservation (`search.go`):**
  - All outbound provider HTTP calls pass through `acquireProviderRequest` (`12` total concurrent slots).
  - Background catalog refreshes and health probes mark contexts with `catalogProviderRequest`, capping background usage at **`6` of `12` slots** so interactive user searches, poster loads, and metadata lookups always have guaranteed immediate capacity.
- **EWMA Provider & Tracker Health (`search_health.go`, `tracker_health.go`):**
  - Tracks per-provider latency, success rate, and consecutive transport failures using Exponentially Weighted Moving Averages persisted in `config/state/provider-health.json`.
  - Unreachable or ISP/GFW-blocked hosts enter exponential cooldown (up to `6h` cap with throttled logging) and automatically fail over to configured or built-in mirror domains; editing mirrors or custom indexers in Settings invalidates `search_cache.go` immediately.
  - Background BEP-15 UDP and HTTPS tracker probers maintain a verified live tracker pool (`tracker-health.json`) automatically injected into magnet links.
- **Metadata & Coalesced Poster Resolution (`catalog_metadata*.go`, `movie_posters.go`):**
  - Resolves localized plot, cast, director, and title metadata across TMDB (disambiguating simultaneous movie/TV `find` results by expected media kind and year), TVmaze, OMDb, Bangumi, Wikidata, and Chinese Wikipedia.
  - Concurrent cold poster requests coalesce via per-key singleflight (`moviePosterFlight`) and verify exact IMDb IDs before caching bounded fallback sources (`<= 512` entries); upstream fetches abort only if *all* waiting HTTP clients disconnect.

---

## 5. Media Library, Discovery & Durable Import Pipeline

```mermaid
sequenceDiagram
    participant Disk as Downloads / Media Roots
    participant Scan as Discovery Scanner
    participant UI as File Inspection UI
    participant Plan as Canonical Import Planner
    participant Lib as media-library.json

    Disk->>Scan: Walk accessible roots
    Scan->>Scan: Require 2 stable observations (size + mtime) or verified torrent pieces
    Scan->>Lib: Dirty-only snapshot save (skip heartbeat-only writes)
    UI->>Plan: GET/POST naming preview (category, scope, metadata)
    Plan-->>UI: Read-only destinations + matched sidecars + exclusions + token
    UI->>Plan: POST Confirm Import (token)
    Plan->>Plan: Recompute & verify source fingerprints + collision check
    Plan->>Lib: Persist durable move reservation
    Plan->>Disk: Hardlink (same FS) or temp file + fsync + atomic rename
    Plan->>Lib: Reconcile stored group (preserve ID & 12 previews)
    Plan->>Disk: Stop completed seed task, remove source, prune empty dirs
```

- **Scan Safety & Dirty-Only Persistence (`media_discovery.go`, `media_library.go`):**
  - Unassociated files copied into watched directories must exhibit identical byte size and `mtime` across two consecutive scan cycles before becoming ready, preventing half-copied files from entering inspection or preview generation.
  - Failed/cancelled scans or unmounted media volumes preserve existing library records and emit a health warning; confirmed deletions remove records and preview JPEGs atomically (rolling back in-memory state if disk snapshot persistence fails).
  - `lastSeenAt` heartbeat updates remain in memory and never trigger `fsync` disk writes unless meaningful item, association, or preview state changed.
- **Crash-Safe Import & Quarantine Deletion (`media_import.go`, `media_archive*.go`, `files.go`):**
  - Reservations persist to disk *before* any filesystem mutation begins, allowing interrupted cross-volume copies to resume cleanly on restart without overwriting existing destination files.
  - Destructive file/folder deletions move targets into per-volume `.cloud-torrent/deleting/` quarantine directories first for atomic removal and bounded background cleanup.

---

## 6. Client-First Cinema Playback Architecture

### 6.1 Three-Tier Media Delivery & Virtual Header Track Selection

Before opening a stream, `web/src/codec-capabilities.ts` probes the browser's hardware decode ASICs via `MediaCapabilities.decodingInfo`—strictly separating **`mseSupported`** (`type: 'media-source'` for fMP4 HLS) from **`supported`** (`file` `<video>` playback) across H.264, 8-bit/10-bit HEVC (`hvc1`), Dolby Vision (`dvh1`, guarding proprietary Profile 5 `IPT-PQ-C2` on non-DoVi engines), and AV1 (`av01`).

```mermaid
flowchart TD
    Start["Play Media Request"] --> Probe["GET /api/media/info (ffprobe)"]
    Probe --> CanDirect{"Container + Video + Selected Audio\nPlayable Natively via <video>?"}
    CanDirect -->|"Yes (Default Audio)"| T1A["Tier 1A: Direct HTTP 206 Byte-Range\n(/download/ or /api/media/file)"]
    CanDirect -->|"Yes (Non-Default Audio Track N\nin Seekable MKV / MP4)"| T1B["Tier 1B: Zero-Copy Virtual Header Stream\n(?audio=N rewrites EBML/moov in memory\nwith strong ETag + 206 Partial Content)"]
    CanDirect -->|"No (Audio Codec e.g. DTS/TrueHD,\nor Container Needs MSE)"| CanRemux{"Video Codec Supported in Browser MSE\n(H.264 / HEVC / DoVi / AV1)?"}
    CanRemux -->|"Yes"| T2["Tier 2: Lossless FFmpeg fMP4 HLS Remux\n(-c:v copy + Multi-Audio #EXT-X-MEDIA\ninit.mp4 RFC-6381 CODECS)"]
    CanRemux -->|"No (or Explicit 1080p/720p/480p\nor Compatible Button)"| T3["Tier 3: GPU/CPU H.264 + AAC HLS Transcode\n(NVENC -> QSV -> VAAPI -> libx264)"]
```

- **Tier 1B — Zero-Copy Virtual Container Audio Selection (`internal/server/media_audio_select.go`):**
  - Standard Chromium `<video>` elements play only the primary/default audio track of `.mkv`/`.webm` and `.mp4`/`.mov` files when `HTMLMediaElement.audioTracks` is disabled.
  - When a user selects audio stream `N` (`?audio=N`), Cloud Torrent parses only the container's Matroska `Tracks` EBML element or MP4 `moov` atom, patches `FlagDefault`/`FlagEnabled` and reorders `TrackEntry` descriptors in memory (recomputing EBML CRC-32 checksums without changing total file byte length!), and serves byte-exact `206 Partial Content` slices from the underlying multi-gigabyte file with a strong track-scoped `ETag` so browser `If-Range` seeks remain instant.
  - If a malformed container stalls on seek or errors on `?audio=N`, `player.ts` automatically escalates to Tier 2 lossless remux (`containerAutoRemuxed`) while preserving playback timestamp and captions.
- **Tier 2 — Lossless Multi-Audio fMP4 HLS (`internal/server/media.go`):**
  - Copies compressed video packets untouched (`-c:v copy`, injecting `-tag:v hvc1` and nominal bitrate metadata for MKV streams) while packaging audio tracks as selectable HLS `#EXT-X-MEDIA:TYPE=AUDIO` renditions with exact RFC-6381 `CODECS` parsed directly from `init*.mp4` codec configuration boxes (`hvcC`, `dvcC`, `av1C`, `avcC`).
- **Tier 3 — Hardware-Accelerated Transcoding:**
  - Probes available encoders (`h264_nvenc`, `h264_qsv`, `h264_vaapi`, VideoToolbox, `libx264`), applies HDR10/HLG tone-mapping filters only when transcoding HDR to SDR H.264, and writes ephemeral segments to `<cacheRoot>/cloud-torrent-media` with free-disk headroom guards rather than `/tmp`.

### 6.2 Windowed Subtitles, Charset Scoring & WebAssembly PGS Renderer

- **Sub-Second Windowed Extraction (`media_subtitles.go`):**
  - Extracting full embedded subtitles from a 60 GB Remux MKV can take 20–40 seconds. Cloud Torrent immediately extracts a windowed slice around the current playback timestamp (`X-Subtitle-Complete: 0`) so captions appear in under a second, while warming a persistent `<cacheRoot>/subtitles` full-file cache in the background (pruned automatically to `512 MiB`) and seamlessly upgrading the track (`?cached=1`) once complete.
- **Legacy Charset Scoring & Normalization (`media_subtitles_convert.go`, `web/src/utils.ts`):**
  - Automatically scores and decodes `UTF-8`, `UTF-16LE/BE`, `GB18030`/`GBK`, `Big5`, and `Windows-1252` byte streams, preserves inline ASS/SSA `<i>`/`<b>`/`<u>` tags and top-alignment (`{\an7|8|9}` -> WebVTT `line:8%`), and normalizes 1–3 digit fractional timestamps.
- **Client-Side WebAssembly Blu-ray PGS Renderer (`web/src/pgs-renderer.ts`):**
  - Extracts `hdmv_pgs_subtitle` streams as raw `application/x-pgs-sup` packets (`PCS`, `WDS`, `PDS`, `ODS`, `END`), decodes run-length encoded bitmaps via an inline WebAssembly module + BT.709 YCbCrA-to-RGBA palette conversion onto `#player-bitmap-captions`, and splits `paletteUpdateOnly` (`0x80`) fade updates into non-overlapping time-sliced cues.
- **Online Subtitles (`media_subtitles_online.go`):**
  - Computes OpenSubtitles 64-bit `moviehash` on local media, runs parallel `moviehash` and `imdb_id` queries against OpenSubtitles REST API v1 with legacy `.gz` fallback, and optionally auto-saves matched Chinese sidecar `.srt` files when safe (`canRequestImport` + 15m failure backoff).

### 6.3 Three-Tier Video GPU Pipeline & Web Audio DSP Graph

- **Video GPU Renderer (`web/src/gpu-renderer.ts`):**
  - **Tier 0 (OS Hardware Overlay):** When all picture controls, shaders, VR modes, and Ambilight are neutral, the GPU canvas stays dormant so the OS compositor uses zero-power direct scanout overlays (preserving battery and native HDR).
  - **Tier 1 (WebGPU WGSL):** Uses zero-copy `device.importExternalTexture(HTMLVideoElement)` with `display-p3` / `rgba16float` extended-tone-range canvas configuration when active effects are enabled (CAS sharpening, 16-bit Interleaved Gradient Noise debanding, ACES HDR-to-SDR tone-mapping, anti-ringing Catmull-Rom super-resolution, 180°/360° equirectangular VR projection, and Ambilight sampling), destroying temporary `GPUDevice` handles cleanly if pipeline compilation fails.
  - **Tier 2 (WebGL2 GLSL ES 3.00):** Low-latency `desynchronized: true` shader fallback paced by `requestVideoFrameCallback` (keeping `.vjs-tech` at `opacity: 0.001` so browsers never suspend hardware video decode).
- **Web Audio API DSP (`web/src/player.ts`):**
  - Routes `MediaElementAudioSourceNode` through an explicit 2-channel `'speakers'` downmix node *before* `ChannelSplitterNode` (preserving 5.1/7.1 Center-channel dialogue), followed by 5-band biquad graphic EQ (`60 Hz` – `14 kHz`), voice/bass/night dynamics processing, crossfeed spatial soundstage widening, lip-sync `DelayNode`, up-to-`300%` `GainNode`, and live RMS level metering.

---

## 7. Storage Layout & Persistence Model

Configuration, staging downloads, and curated media must reside on **three separate, non-overlapping absolute directory trees** (validated after `filepath.EvalSymlinks`):

```text
<config-dir>/                         # Persistent application state (back up this folder)
├── cloud-torrent.json                # Engine, network, rate-limit, and storage root settings
├── media-catalog.json                # Cached movie/TV discovery releases & normalized pagination state
├── media-library.json                # Reconciled media records, metadata overrides & import reservations
├── media-previews/                   # Sampled 12-frame preview JPEGs per media item ID
└── state/
    ├── state.json                    # Journaled BitTorrent, eD2K & HTTP transfer session state + incompleteFiles
    ├── pieces/<download-root-id>/    # Root-isolated BitTorrent piece verification databases
    ├── integrations.json             # API keys, built-in mirror overrides, custom indexers & automation prefs
    ├── provider-health.json          # EWMA search/catalog host health & cooldown timestamps
    ├── tracker-health.json           # Probed BEP-15 UDP / HTTPS tracker health metrics
    ├── watchlist.json                # Tracked movies & TV series auto-upgrade / episode state
    └── watch-history.json            # Cross-device playback resume positions & selected audio tracks

<downloads-dir>/                      # Staging workspace (raw torrent/eD2K/HTTP files)
└── .cloud-torrent/deleting/          # Per-volume atomic deletion quarantine

<media-dir>/                          # Curated permanent library (1 or more named locations)
├── Movies/<Title (Year)>/...
├── TV/<Show>/Season XX/...
└── Music/<Artist>/<Album>/...

<cache-root>/cloud-torrent-media/     # Ephemeral runtime cache (XDG_CACHE_HOME or <config-dir>/.cache)
├── jobs/<job-id>/                    # Active HLS fMP4 segments & playlists
└── subtitles/                        # Persistent extracted subtitle cache (LRU pruned to <= 512 MiB)
```

---

## 8. HTTP API Surface

| Endpoint Group | Key Routes | Purpose |
| --- | --- | --- |
| **Health & Telemetry** | `GET /healthz`, `GET /readyz`, `GET /api/health`, `GET /api/diagnostics`, `POST /api/media/diagnostic` | Container liveness/readiness probes, disk headroom warnings, sanitized diagnostics export, and client playback telemetry logging. |
| **State & Transfers** | `GET /api/state`, `GET /api/torrent/files`, `POST /api/configure`, `POST /api/magnet`, `POST /api/ed2k`, `POST /api/http`, `POST /api/url`, `POST /api/torrentfile`, `POST /api/torrent`, `POST /api/torrents`, `POST /api/selection`, `POST /api/file` | Live snapshot polling (`?files=0&torrentFiles=0` lightweight summaries), multi-protocol task submission, file-review selection, task pause/resume/complete/delete/purge, and scoped file deletion. |
| **Files & Streaming** | `GET /api/library`, `GET /download/<path>`, `GET /api/stream/<path>` | Unified folder/file tree with status summaries, `206` byte-range / progressive chunked downloads, folder `.zip` streaming, and sequential active-piece streaming. |
| **Search & Discovery** | `GET /api/search`, `POST /api/search/probe`, `GET /api/movies`, `GET /api/series`, `GET /api/movies/poster`, `GET /api/catalog/downloads`, `GET /api/catalog/metadata`, `POST /api/catalog/refresh`, `GET /api/acquisitions` | Federated multi-protocol search, movie/TV release feeds, coalesced poster proxy, multi-source release magnet/eD2K enrichment, and localized metadata resolution. |
| **Watchlist, History & Integrations** | `GET|POST /api/watchlist`, `GET|POST /api/watch-history`, `GET|POST /api/integrations`, `POST /api/integrations/test` | Watchlist tracking, cross-device playback resume + audio track persistence, API keys, custom indexers, `server.met` import, and connectivity probes. |
| **Media Library & Playback** | `GET|POST /api/media-library/*`, `GET /api/media/info`, `GET /api/media/file`, `POST /api/media/prepare`, `GET /api/media/hls/*`, `GET /api/media/subtitles`, `GET /api/media/sidecar`, `GET|POST /api/subtitles/*` | Stored media gallery, metadata matching, read-only import preview & token confirmation, `ffprobe` inspection, virtual `?audio=N` container streaming, HLS remux/transcode sessions, windowed/cached subtitle extraction, and online OpenSubtitles search. |

---

## 9. Security, Resilience & Observability

- **Outbound SSRF Defense (`internal/netpolicy`):** Every user-influenced outbound dial (remote `.torrent`/HTTP download URLs, HTTP redirects, eD2K WebSeeds, custom HTML/RSS/Torznab indexers, poster fallbacks) resolves DNS through `netpolicy.DialContext` and rejects loopback, RFC1918 private, link-local, multicast, and cloud-metadata IP ranges.
- **Filesystem Confinement & Symlink Safety:** Path helpers validate canonical paths after symlink resolution, reject `..` traversal and cross-root escapes in torrent metainfo and API paths, and enforce non-overlapping `config`, `downloads`, and `media` roots.
- **Authentication & Request Hardening:** Supports constant-time HTTP Basic Auth (`subtle.ConstantTimeCompare`), TLS (`--cert-path` / `--key-path`), `MaxHeaderBytes` (`32 KiB`), `ReadHeaderTimeout` (`10s`), `30s` request-body read deadlines (`8 MiB` cap), and panic recovery that aborts mid-stream connections cleanly rather than corrupting media responses.
- **Correlated Structured Logging (`observability.go`):** Emits JSON `slog` events with correlated `trace_id` / `span_id` across HTTP requests, catalog refreshes, preview workers, and background HLS preparation jobs without logging credentials, auth headers, or raw query secrets.
- **Ordered Graceful Shutdown (`server.go`):** Drains active HTTP connections, cancels context-bound background workers (`mediaLibrary`, `releaseCatalog`, `providerHealthProber`, `trackerHealthProber`, `collectStats`), closes active FFmpeg media jobs, and checkpoints `engine.Close()` torrent/external transfer state cleanly.

---

## 10. Verification & Testing Pyramid

Changes are validated across five complementary automated layers:

1. **Static Analysis & Strict Typechecking:** `tsc --noEmit` (strict TypeScript) + `go vet ./...`.
2. **Fast Unit Suites:**
   - Frontend (`npm test` via `tsx --test tests/unit/*.test.mjs`): tests design-system invariants, `i18n` `zh-CN` coverage, PGS WebAssembly RLE & fade cue splitting, `MediaCapabilities` MSE separation, canonical SHA-1 transfer hashes, SRT/WebVTT/ASS conversion, and release title parsing.
   - Backend (`go test -race -count=1 ./...`): exercises `ed2k`, `engine`, `netpolicy`, `server`, `cmd`, and `web` under the Go race detector (`0` data races permitted).
3. **Protocol & Binary Fuzzing (`go test -fuzz=...`):** Fuzz harnesses (`FuzzParseLink`, `FuzzMediaBinaryAndSubtitleParsers`, torrent metainfo/bencode decode tests) target untrusted eD2K wire packets/links, Matroska EBML / MP4 `moov` virtual audio rewriters, and subtitle charset decoders.
4. **Unmocked Real-Media Integration (`npm run test:integration`):** Spawns the compiled Go binary with real `ffmpeg`/`ffprobe` and real Chrome to verify multi-codec video/audio generation, HLS segments, preview sampling, virtual remuxing, and organized filesystem imports end-to-end.
5. **Full Browser E2E Matrix (`npm run test:e2e` — 500+ Playwright Specs):** Exercises desktop and `390px`/`320px` mobile viewports in both `en` and `zh-CN`, validating keyboard navigation, top-layer popovers, multi-protocol transfers, Watchlist, Studio GPU/DSP/PGS controls, and failure recovery.
