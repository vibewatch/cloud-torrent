# System Architecture Overview

**[简体中文](overview.zh-CN.md)** · **[Docs Hub](../README.md)** · **[HTTP API Reference ->](api.md)**

This document explains Cloud Torrent's single-binary runtime topology, package boundaries, multi-protocol transfer engine, provider concurrency controls, media import pipeline, client-first playback architecture, persistence model, and security boundaries.

---

## 1. High-Level System Topology

Cloud Torrent ships as a **single statically compiled Go binary** (`CGO_ENABLED=0`) embedding the React 19 + strict TypeScript + Video.js production bundle via `web/embed.go`. Optional `ffmpeg` and `ffprobe` on `PATH` unlock container probing, virtual/HLS multi-audio switching, embedded subtitle extraction, 12-frame media previews, and GPU-accelerated fallback transcoding.

```mermaid
flowchart TB
    subgraph Browser["Browser Runtime (React 19 + TypeScript + Video.js)"]
        UI["AppShell & Views\n(Movies & TV, Resource Search, Downloads, Media Library, Settings)"]
        Player["Player Controller\n(Direct Range / Virtual Audio / MSE HLS / Watch History)"]
        GPU["3-Tier Video GPU Pipeline\n(OS HW Overlay -> WebGPU WGSL -> WebGL2 GLSL)"]
        DSP["Web Audio API DSP\n(5.1 Downmix -> 300% Boost / 5-Band EQ / Spatial / Delay)"]
        PGS["Subtitle Engine\n(SRT/VTT/ASS + WebAssembly PGS Bitmap Canvas)"]
        UI --> Player
        Player --> GPU
        Player --> DSP
        Player --> PGS
    end

    subgraph GoBinary["Cloud Torrent Single Go Binary"]
        HTTP["HTTP/TLS Server & Embedded Static Cache\n(internal/server + web/embed)"]
        Catalog["Discovery, Watchlist, Metadata & Federated Search\n(33+ Providers, Custom HTML/RSS/Torznab, Provider Semaphore)"]
        MediaLib["Media Library & Canonical Import Planner\n(Discovery Scanner, 12-Frame Previews, Token Reservations)"]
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

    subgraph Storage["Three Isolated Host Volumes + Cache"]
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
| `cmd/cloud-torrent/` | CLI flag/env parsing (`opts`), ldflags version injection, and `server.Server.Run` bootstrap. |
| `internal/ed2k/` | Pure-Go eDonkey2000 / eMule & Kademlia v2 stack (`0xE3`, `0xC5`, `0xD4` zlib `ProtoPacked`), RC4 TCP & encrypted KAD v6+/v8 UDP obfuscation, TCP/UDP server login/search/sources, `KADEMLIA_FIREWALLED2_REQ`/`OP_KAD_FWTCPCHECK_ACK`, SX2 v3/v4 source exchange, rotated 64-bit large-file opcodes (`0xA1`/`0xA2`/`0xA3`), `9.728 MiB` MD4 hashset verification, and `ed2k://` / `server.met(.gz)` / `nodes.dat` v2 parsers. |
| `internal/engine/` | Unified BitTorrent + external (`ed2k`, `http`) transfer lifecycle, active-download scheduler, BT v1/v2/hybrid consolidation, root-scoped piece cache, persistent P2P identity & good-node caches (`p2p-identity.json`, `bt-dht-nodes.json`, `kad-nodes.json`, `ed2k-servers.json`), sequential piece streaming (`OpenStreamReader`), and state persistence (`config/state/state.json`). |
| `internal/netpolicy/` | SSRF defense enforcing DNS-validated, address-pinned public unicast IP dialing (`DialContext`, `WrapDialContext`, `ValidatePublicHost`) across direct fetches, outbound proxies, redirects, indexers, HTTP downloads, WebSeeds, notifications, and metadata/poster/subtitle fetches. |
| `internal/server/` | HTTP API & range static server, federated BT/eD2K/KAD search & EWMA health probers, hot-reloadable outbound proxy, RSS/search subscriptions, scheduled rate limits, multi-channel notifications, movie/TV catalog & Chinese metadata enrichment, Watchlist auto-upgrade, Media Library scanner & token-bound import engine, virtual EBML/MP4 audio selector, fMP4 HLS/GPU transcoder, and subtitle extraction/Shooter/ASSRT/OpenSubtitles service. |
| `third_party/torrent/` | Pinned v2-capable `anacrolix/torrent` fork with local fixes for `ReleaseCompletedFiles` handle eviction, BEP-52 hybrid handling, and mmap/file I/O safety. |
| `web/src/` | React 19 views and strict TypeScript imperative controllers (`player.ts`, `gpu-renderer.ts`, `pgs-renderer.ts`, `codec-capabilities.ts`, `ui-controls.ts`). |
| `web/assets/` | Checked-in Vite production build embedded via `//go:embed` with pre-computed gzip buffers and immutable cache headers. |

---

## 3. Multi-Protocol Transfer Engine (`internal/engine` & `internal/ed2k`)

- **Canonical Transfer Identities:**
  - BitTorrent v1 (`40-hex` `btih`), v2 (`64-hex` `btmh`), and hybrid torrents consolidate duplicate v1/v2 representations into one transfer while indexing both aliases.
  - External transfers (`ed2k://` and `http(s)://`) derive deterministic `40-hex` SHA-1 IDs from canonical keys (`ed2k|<lower-md4>|<size>` or normalized URL), enabling idempotent re-adds and source/WebSeed merging.
- **Queue Scheduler (`scheduler.go`):** Enforces `MaxActiveDownloads` (`0` = unlimited). Unresolved magnets (`Info() == nil`) and file-review tasks (`Reviewing == true`) do not consume active download slots, and verified-complete tasks (`SelectedReady`) release their slot immediately even while seeding.
- **Root-Scoped Piece Cache & `ReleaseCompletedFiles`:** Piece verification DBs live in `config/state/pieces/<download-root-id>/`. Once every piece touching a file verifies complete (including shared boundary pieces), cached OS file descriptors/mmaps are evicted while active `OpenStreamReader` handles stay open and peer uploads reopen files on demand.
- **Pending Magnet Isolation:** Pending magnets (`Info() == nil`) protect only the download root and engine state directory—never blocking deletion or import of unrelated files in `Downloads`.
- **Pure-Go eD2K / KAD v2 & Resumable HTTP:**
  - The engine binds both the inbound eD2K TCP peer listener and the persistent Kademlia v2 UDP DHT node to a unified `IncomingPort + 1` (`50008/tcp+udp` by default), persisting stable node identity (`p2p-identity.json`) and verified bootstrap caches (`bt-dht-nodes.json`, `kad-nodes.json`, `ed2k-servers.json`).
  - eD2K supports RC4 TCP & encrypted KAD v6+/v8 UDP obfuscation, HighID reachability probes, LowID/buddy callbacks, SX2 v3/v4 peer source exchange, `9,728,000`-byte MD4 chunk verification with `180 KiB` sub-part block bitmap crash recovery, `>4 GiB` rotated 64-bit opcodes (`0xA1`/`0xA2`/`0xA3`), up to `4` concurrent HTTP `s=` WebSeed workers (`206 Content-Range` enforced) blended with up to `512` peer sources, and peer chunk upload when `EnableUpload` is enabled.
  - HTTP(S) transfers split `Accept-Ranges: bytes` files across persisted resumable ranges, and track chunked unknown-length streams honestly (`SizeKnown == false`, `Percent = 0`, progressive `200 OK` streaming) until EOF confirms exact size.

---

## 4. Discovery, Search & Outbound Concurrency

```mermaid
flowchart LR
    Interactive["Interactive Request\n(Search / Poster / Metadata / Subtitles)"] --> Pool["acquireProviderRequest\n(12 Total Outbound Slots)"]
    Background["Background Workers\n(Catalog Refresh / Metadata Backfill / Health Probes)"] --> Cap["Background Cap\n(Max 6 of 12 Slots)"]
    Cap --> Pool
    Pool --> Health["EWMA Health & Host Cooldown Gate\n(provider-health.json)"]
    Health --> Net["netpolicy Public-IP Dialer"]
    Net --> Upstream["33+ Built-in Indexers +\nCustom HTML / RSS / Torznab"]
```

- **Reserved Interactive Capacity (`search.go`):** Background jobs mark contexts with `catalogProviderRequest{}`, capping them at **6 of 12** shared outbound slots so user searches, posters, and metadata lookups stay responsive.
- **EWMA Health & Cooldown (`search_health.go`, `tracker_health.go`):** Unreachable/blocked hosts enter exponential cooldown (capped at `6h`) and automatically fail over to mirror domains; BEP-15 UDP and HTTPS tracker probers maintain a verified tracker pool injected into magnets.
- **Singleflight Poster & Metadata Resolution (`movie_posters.go`, `catalog_metadata*.go`):** Cold poster requests coalesce via `moviePosterFlight`, verify exact IMDb IDs, and abort upstream fetches only when every waiting client disconnects.

---

## 5. Media Library & Durable Import Pipeline

- **Discovery & Dirty-Only Persistence (`media_discovery.go`, `media_library.go`):** Files copied into watched directories require two consecutive identical `(size, mtime)` scans (or verified torrent pieces) before becoming ready. Heartbeat-only `lastSeenAt` updates remain in memory and never trigger `fsync` writes; failed snapshot writes roll back in-memory cleanup and retry on the next cycle.
- **Crash-Safe Canonical Import (`media_import.go`, `media_archive*.go`):**
  1. Read-only naming preview computes canonical dot-separated destinations, matched subtitles, and excluded extras/clips plus a confirmation token bound to source fingerprints.
  2. `POST /api/media-library/{id}/import` recomputes the token, verifies zero target collisions, persists a durable reservation *before* moving files, hardlinks (same filesystem) or temp-copies + `fsync` + atomically renames, preserves stable item IDs and 12 previews, stops completed seed tasks, and prunes empty source directories.
- **Quarantine Deletion (`files.go`):** Destructive deletions move targets into per-volume `.cloud-torrent/deleting/` first for atomic removal and bounded background cleanup.

---

## 6. Client-First Playback, Subtitles & GPU Pipeline

- **Three-Tier Delivery (`codec-capabilities.ts`, `media.go`, `media_audio_select.go`):**
  1. **Tier 1A — Direct Play:** HTTP `206 Partial Content` byte-range streaming with strong quoted `ETag` (`"..."`, never weak `W/"..."`) so Go's `http.ServeContent` keeps `If-Range` seeks at `206`.
  2. **Tier 1B — Zero-Copy Virtual Header Audio (`?audio=N`):** Patches Matroska EBML `TrackEntry` order (with recomputed CRC-32) or MP4 `moov` `tkhd` flags in memory with identical byte length, switching audio tracks in milliseconds over `206` Range requests without remuxing or disk cache.
  3. **Tier 2 — Lossless Multi-Audio fMP4 HLS (`-c:v copy`):** Copies H.264, 8/10-bit HEVC (`hvc1`), Dolby Vision (`dvh1`), or AV1 untouched into MSE fMP4 segments with exact RFC-6381 `CODECS` parsed from `init*.mp4` boxes and selectable `#EXT-X-MEDIA:TYPE=AUDIO` renditions.
  4. **Tier 3 — Hardware-Accelerated Transcode:** Fallback H.264/AAC HLS via `h264_nvenc`, `h264_qsv`, `h264_vaapi`, VideoToolbox, or `libx264` stored under `<cacheRoot>/cloud-torrent-media` with disk-free guards.
- **Windowed Subtitles & WASM PGS (`media_subtitles.go`, `pgs-renderer.ts`):** Serves a sub-second windowed slice (`X-Subtitle-Complete: 0`) around the active timestamp while warming a bounded `512 MiB` `<cacheRoot>/subtitles` full-file cache in the background (`?cached=1` upgrade). Blu-ray PGS (`hdmv_pgs_subtitle`) decodes in the browser via inline WebAssembly RLE + BT.709 YCbCrA rendering onto `#player-bitmap-captions`.
- **3-Tier GPU Video & Web Audio DSP (`gpu-renderer.ts`, `player.ts`):**
  - **Tier 0** stays dormant for zero-power OS hardware overlays when picture controls are neutral.
  - **Tier 1 (WebGPU WGSL)** uses zero-copy `importExternalTexture` (`display-p3`/`rgba16float`) for CAS sharpening, 16-bit IGN debanding, ACES HDR tone-mapping, Catmull-Rom upscaling, 180°/360° VR, and Ambilight.
  - **Tier 2 (WebGL2 GLSL ES 3.00)** falls back cleanly while `.vjs-tech` stays at `opacity: 0.001` to keep browser hardware decode active.
  - **Web Audio DSP** inserts a 2-channel `'speakers'` downmix node before `ChannelSplitterNode` so 5.1/7.1 center dialogue is never dropped.

---

## 7. Storage Layout & Security Boundaries

```text
<config-dir>/                         # Authoritative state (back up this folder)
├── cloud-torrent.json                # Settings & storage roots
├── media-catalog.json                # Rebuildable Movies & TV discovery cache
├── media-library.json                # Authoritative media records & import reservations
├── media-previews/                   # Sampled 12-frame JPEG previews
└── state/
    ├── state.json                    # Transfer session state + incompleteFiles + 180 KiB eD2K bitmaps
    ├── pieces/<download-root-id>/    # Root-isolated BitTorrent piece DBs
    ├── integrations.json             # API keys, outbound proxy, custom indexers, schedules & notifications
    ├── provider-health.json          # EWMA search/catalog health & cooldowns
    ├── tracker-health.json           # Verified tracker pool metrics
    ├── watchlist.json                # Tracked movies & TV series
    ├── subscriptions.json            # Periodic RSS/Atom & saved-search auto-download rules
    ├── watch-history.json            # Cross-device resume & audio track state
    ├── p2p-identity.json             # Persistent eD2K user hash & KAD v2 node ID
    ├── bt-dht-nodes.json             # Cached good BitTorrent Mainline DHT nodes
    ├── kad-nodes.json                # Cached verified KAD v2 contacts
    └── ed2k-servers.json             # Learned & imported eD2K servers + backoff health

<downloads-dir>/                      # Staging workspace + .cloud-torrent/deleting/
<media-dir>/                          # Curated Movies/ TV/ Music/ locations
<cache-root>/cloud-torrent-media/     # Ephemeral HLS jobs/ + bounded 512 MiB subtitles/
```

### Security & Resilience Controls

See [SECURITY.md](../../SECURITY.md) for the complete threat model and reporting policy. Key runtime boundaries include:

- **SSRF & Outbound Proxy Defense (`internal/netpolicy`, `outbound_proxy.go`):** Resolves and pins public unicast IPs across redirects, HTTP downloads, WebSeeds, custom indexers, notifications, subtitles, and poster fetches; rejects loopback, RFC 1918, link-local, cloud-metadata, IPv6 zone IDs, RFC 2765 SIIT (`::ffff:0:0:0/96`), local suffixes (`.local`, `.internal`, `.lan`, etc.), single-label hostnames, and non-canonical numeric/octal/hex IPv4 literals. Proxied `http`/`https`/`socks5h` transports wrap requests in `publicHostRoundTripper` (validating initial and redirect destinations), while `socks5` uses `netpolicy.WrapDialContext`. ASSRT subtitle downloads are additionally allowlisted to HTTPS `assrt.net`/`assrt.org` domains.
- **Credential Isolation & Sanitization (`integrations.go`, `notifications.go`):** Stored custom indexer `APIKey`/`Cookie` values are origin-bound (`sameCustomIndexerOrigin`) and cleared when an indexer's `(scheme, host, effectivePort)` changes. Transport `*url.Error` failures in notifications, custom indexers, ASSRT, and proxy tests are sanitized before logging or HTTP responses so tokens/passkeys never leak.
- **Filesystem & Symlink Confinement:** Rejects `..` traversal, hidden paths, symlink escapes (verifying `os.SameFile` on external stream opens), and overlapping `config` / `downloads` / `media` roots. Validates torrent paths at storage initialization *before* zero-length files can be created.
- **HTTP Hardening & Graceful Shutdown:** Constant-time SHA-256 Basic Auth (`subtle.ConstantTimeCompare`), same-origin write checks, strict CSP (`object-src 'none'; frame-ancestors 'none'`), `32 KiB` header cap, `10s` header timeout, `30s` body deadline (`8 MiB` cap), panic recovery, correlated JSON `slog` traces (`X-Request-ID`, `traceparent`), and ordered worker drain + P2P cache flush on `SIGINT`/`SIGTERM`.
