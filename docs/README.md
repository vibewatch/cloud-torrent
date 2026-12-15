# Cloud Torrent Documentation

**[简体中文](README.zh-CN.md)** · **[Project Home](../README.md)** · **[Security Policy](../SECURITY.md)** · **[Changelog](../CHANGELOG.md)** · **[Contributing](../CONTRIBUTING.md)**

Welcome to the Cloud Torrent documentation hub. Every guide, design spec, architecture reference, and developer manual is available in both **English** and **Simplified Chinese (`zh-CN`)**.

---

## Reading Paths

```mermaid
flowchart TB
    Start["Start Here"] --> User["End Users & Operators"]
    Start --> Dev["Developers & Contributors"]

    User --> U1["1. Getting Started & Deployment"]
    U1 --> U2["2. Discovery, Search & Downloads"]
    U2 --> U3["3. Media Library & Organized Import"]
    U3 --> U4["4. Cinema Player, Audio & Subtitles"]
    U4 --> U5["5. Settings, P2P, Proxy & FAQ"]
    U5 --> U6["6. Production Operations & Hardening"]

    Dev --> D1["1. Developer Setup & Invariants"]
    D1 --> D2["2. System Architecture Overview"]
    D2 --> D3["3. Product UX & Design System"]
    D3 --> D4["4. HTTP API & Streaming Reference"]
    D4 --> D5["5. Testing Pyramid & CI"]
```

---

## End-User & Operator Guides (`docs/guide/`)

| Topic | English | 简体中文 | Summary |
| --- | --- | --- | --- |
| **Getting Started** | [getting-started.md](guide/getting-started.md) | [getting-started.zh-CN.md](guide/getting-started.zh-CN.md) | Docker, binary install, CLI flags, environment variables, isolated storage roots, HTTPS/reverse proxy, and systemd. |
| **Discovery & Downloads** | [discovery-and-downloads.md](guide/discovery-and-downloads.md) | [discovery-and-downloads.zh-CN.md](guide/discovery-and-downloads.zh-CN.md) | Movies & TV release wall, Watchlist auto-upgrade, RSS/search subscriptions, 33+ federated Resource search, Magnet/eD2K/KAD/HTTP links, and unified Downloads. |
| **Media Library & Import** | [media-library-and-import.md](guide/media-library-and-import.md) | [media-library-and-import.zh-CN.md](guide/media-library-and-import.zh-CN.md) | 12-frame visual inspection, metadata matching, read-only preview & token-confirmed import, naming rules, integrated Continue watching, and hardlink storage. |
| **Cinema Player** | [cinema-player.md](guide/cinema-player.md) | [cinema-player.zh-CN.md](guide/cinema-player.zh-CN.md) | Direct Play vs virtual audio vs fMP4 HLS, WebGPU/WebGL2 picture studio, Web Audio DSP, text/PGS/bilingual subtitles (Shooter/ASSRT/OpenSubtitles), and shortcuts. |
| **Settings & Troubleshooting** | [settings-and-troubleshooting.md](guide/settings-and-troubleshooting.md) | [settings-and-troubleshooting.zh-CN.md](guide/settings-and-troubleshooting.zh-CN.md) | Storage, P2P network status, rate schedules, outbound proxy, notifications, optional API keys, custom indexers, low-memory tuning, diagnostics, and FAQ. |
| **Production Operations** | [production-operations.md](guide/production-operations.md) | [production-operations.zh-CN.md](guide/production-operations.zh-CN.md) | Production checklist, firewall port matrix (`50007`/`50008`), hardened Docker Compose & systemd, Nginx/Caddy/Traefik, atomic upgrades/rollback, Prometheus `/metrics`, unified `slog`, RUM telemetry, backup/DR & GPU transcoding. |
| **Mobile Client (Android & iOS)** | [mobile/README.md](../mobile/README.md) | [mobile/README.md](../mobile/README.md) | Flutter native app with `media_kit` (`libmpv`) hardware-decoded playback, QR pairing, LAN/WAN switching, offline caching, and Android/iOS CI builds. |

---

## Product Design (`docs/design/`)

| Topic | English | 简体中文 | Summary |
| --- | --- | --- | --- |
| **UX & Design System** | [design-system.md](design/design-system.md) | [design-system.zh-CN.md](design/design-system.zh-CN.md) | Design principles, navigation IA, typography/color/spacing tokens, Calm UI error gate, accessibility, and bilingual terminology contract. |

---

## System Architecture (`docs/architecture/`)

| Topic | English | 简体中文 | Summary |
| --- | --- | --- | --- |
| **Architecture Overview** | [overview.md](architecture/overview.md) | [overview.zh-CN.md](architecture/overview.zh-CN.md) | Single-binary topology, BitTorrent/eD2K/HTTP engines, provider concurrency, storage layout, 3-tier media pipeline, and security boundaries. |
| **HTTP API Reference** | [api.md](architecture/api.md) | [api.zh-CN.md](architecture/api.zh-CN.md) | Complete REST API, transfer mutations, paginated file tree, media library/import contract, streaming/HLS/subtitles, and health probes. |

---

## Developer Documentation (`docs/development/`)

| Topic | English | 简体中文 | Summary |
| --- | --- | --- | --- |
| **Developer Setup** | [setup.md](development/setup.md) | [setup.zh-CN.md](development/setup.zh-CN.md) | Repository layout, Go + Vite workflow, domain ownership table, durability/locking invariants, and release versioning. |
| **Testing & QA** | [testing.md](development/testing.md) | [testing.zh-CN.md](development/testing.zh-CN.md) | Go unit/race/fuzz/benchmark suites, Node TypeScript unit tests, Playwright E2E matrix, real-FFmpeg integration suite, and CI checks. |

---

## Visual Gallery (`docs/images/`)

| Screenshot | View |
| --- | --- |
| `movies-discovery.png` | Movies & TV release wall (desktop) |
| `movie-detail.png` | Title detail modal with Watchlist auto-upgrade & torrent editions |
| `search-torrents.png` | Multi-protocol federated Resource search with channel presets |
| `files-downloads.png` | Unified Downloads transfer/folder workspace |
| `media-library.png` | Curated Media library gallery & Continue watching shelf |
| `cinema-player.png` | Cinema player with transparent bilingual subtitles |
| `settings.png` | Storage, API keys, indexers, and playback settings |
| `mobile-view.png` | Responsive mobile discovery view with bottom navigation |
