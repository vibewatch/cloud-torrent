# Cloud Torrent

> **[简体中文](README.zh-CN.md)** · **[Documentation Hub](docs/README.md)** · **[Getting Started](docs/guide/getting-started.md)** · **[Production Ops](docs/guide/production-operations.md)** · **[Security](SECURITY.md)** · **[Changelog](CHANGELOG.md)** · **[Contributing](CONTRIBUTING.md)**

**Cloud Torrent** is a **single-binary, self-hosted** multi-protocol media downloader and browser cinema built with Go and React 19. It combines **BitTorrent (v1 / v2 / hybrid)**, a **pure-Go eD2K/eMule & Kademlia v2 client/server**, **resumable HTTP/HTTPS transfers**, a **curated Movies & TV discovery wall**, **33+ federated search sources**, a **canonical Media Library organizer**, and a **client-first 4K HDR cinema player** in one self-contained executable with zero runtime daemons.

![Movies & TV Discovery Wall](docs/images/movies-discovery.png)

## Visual Tour

<table>
  <tr>
    <td><img src="docs/images/files-downloads.png" alt="Downloads" /><br/><sub><b>Downloads</b> — Unified live transfers &amp; server folder tree</sub></td>
    <td><img src="docs/images/media-library.png" alt="Media library" /><br/><sub><b>Media library</b> — Curated Movies, TV Series, Music &amp; Continue watching</sub></td>
  </tr>
  <tr>
    <td><img src="docs/images/cinema-player.png" alt="Cinema player" /><br/><sub><b>Cinema player</b> — Browser-rendered bilingual subtitles, multi-audio &amp; studio controls</sub></td>
    <td><img src="docs/images/movie-detail.png" alt="Movie detail and Watchlist" /><br/><sub><b>Title detail</b> — Quality-scored editions, cast &amp; Watchlist auto-upgrade</sub></td>
  </tr>
</table>

## Highlights

- **Unified Multi-Protocol Transfer Engine**: Native BitTorrent v1/v2/hybrid (`anacrolix/torrent`), pure-Go eD2K/eMule & Kademlia v2 (RC4 TCP & encrypted KAD v6+/v8 UDP obfuscation, HighID/buddy callbacks, `>4 GiB` 64-bit chunks, `server.met`, `nodes.dat` v2, and 180 KiB partial-block crash resume), and resumable multi-range / chunked HTTP(S) downloads behind one queue scheduler with live P2P network status and scheduled speed limits.
- **Movies & TV Discovery, Watchlist & RSS Subscriptions**: Automatically tracks current-year films and recent episodes with release quality scoring (`4K`, `HDR`, `DV`, `Chinese Sub`, `CAM` alerts), verified TMDB/TVmaze/Wikidata bilingual metadata, Watchlist auto-upgrade, and periodic RSS/Atom & saved-search auto-download subscriptions.
- **Federated Resource Search (No Jackett Needed)**: Searches 33+ public BitTorrent providers alongside live `eD2K Server` and `KAD DHT` networks with non-destructive protocol tabs (`All`, `BitTorrent`, `eD2K / KAD`), size filters, one-click link copy, one-click search subscriptions (with inline rule editing), custom HTML scrapers, Passkey RSS feeds, Torznab indexers, and hot-reloadable outbound HTTP/HTTPS/SOCKS5 proxy support.
- **Unified Downloads Workspace & Push Alerts**: Active and seeding transfers fuse onto their top-level server folders with zero-flicker polling, file-selection review, sequential **Stream now** playback, read-only preview + confirmation-token **Organize & import** (plus opt-in auto-import for verified media), and push notifications to HMAC-signed Webhook, Telegram, Bark, Feishu, and WeCom.
- **Client-First Cinema Player & Rich Media Library**: Prefers zero-loss HTTP `206` Direct Play, zero-copy virtual EBML/MP4 multi-audio track selection (`?audio=N`), and lossless fMP4 HLS remuxing—with WebGPU/WebGL2 picture enhancement, Web Audio DSP, Skip Intro, native AirPlay, browser-rendered SRT/ASS/WebAssembly Blu-ray PGS & bilingual subtitles (with smart Chinese archive ranking and one-click permanent UTF-8 sidecar saving from Shooter SVPlayer, ASSRT, and OpenSubtitles), plus compact Continue watching filter, watch-progress & favorite card badges, next-unwatched episode continuation, and Genre/Year/Cast/Director filters.
- **Production-Grade Security & Single-Binary Packaging**: Constant-time SHA-256 Basic Auth, same-origin CSRF protection, strict CSP, `internal/netpolicy` DNS-pinned SSRF defense enforced even across outbound proxies and redirects, same-origin credential binding for custom indexers, sanitized error logging, non-root Docker images (`10001:10001`), and full English / Simplified Chinese parity in one `CGO_ENABLED=0` binary.

## Lifecycle Workflow

```mermaid
flowchart LR
    Discover["1. Movies & TV\n(Discovery & Watchlist)"] -->|"Pick edition /\nAuto-upgrade"| Workspace["3. Downloads\n(Live Transfers + Staging Tree)"]
    Search["2. Resource search\n(BT / eD2K / KAD / HTTP)"] -->|"Add link /\nChoose files"| Workspace
    Workspace -->|"Preview -> Confirm Import\n(or Auto-Import)"| Library["4. Media library\n(Movies / TV / Music)"]
    Workspace -.->|"Direct / Sequential\nStream"| Player["Cinema Player\n(WebGPU · Web Audio · PGS/Bilingual Subs)"]
    Library -->|"Continue Watching /\nAuto-Next"| Player
```

## Quick Start

### Docker (Recommended — includes FFmpeg & fonts)

```sh
docker run -d --name cloud-torrent \
  --restart unless-stopped \
  -p 3000:3000 \
  -p 50007:50007/tcp -p 50007:50007/udp \
  -p 50008:50008/tcp -p 50008:50008/udp \
  -e AUTH="admin:change-me" \
  -v cloud-torrent-config:/config \
  -v cloud-torrent-downloads:/downloads \
  -v cloud-torrent-media:/media \
  ghcr.io/vibewatch/cloud-torrent:latest
```

> Port `50007/tcp+udp` serves BitTorrent (`IncomingPort`); port `50008/tcp+udp` (`IncomingPort + 1`) serves eD2K HighID TCP & Kademlia v2 UDP. See the [Production Operations Guide](docs/guide/production-operations.md) for hardened Compose, `systemd`, reverse proxy, backup, and upgrade runbooks.

Open **`http://localhost:3000`** in Chrome, Edge, Safari, or Firefox.

### Build & Run from Source

Requires the Go version in `go.mod` and Node.js LTS:

```sh
npm ci
npm run build
go run ./cmd/cloud-torrent --host 127.0.0.1 --port 3000
```

> **Security note:** Never expose an unauthenticated instance to the internet. Always enable `--auth` (or `AUTH`) behind TLS or an HTTPS reverse proxy, and review [SECURITY.md](SECURITY.md).

## Documentation Map

| Area | English | 简体中文 | What You'll Find |
| --- | --- | --- | --- |
| **Docs Hub** | [docs/README.md](docs/README.md) | [docs/README.zh-CN.md](docs/README.zh-CN.md) | Complete index and reading paths for users, operators & developers |
| **Getting Started** | [Getting Started](docs/guide/getting-started.md) | [入门与部署](docs/guide/getting-started.zh-CN.md) | Docker, binary install, CLI flags, env vars, HTTPS proxy, systemd |
| **Production Operations** | [Production Operations](docs/guide/production-operations.md) | [生产运维手册](docs/guide/production-operations.zh-CN.md) | Hardened Compose/systemd, firewall port matrix, Nginx/Caddy/Traefik, upgrades, backups & GPU tuning |
| **Security & Changelog** | [SECURITY.md](SECURITY.md) · [CHANGELOG.md](CHANGELOG.md) | [SECURITY.md](SECURITY.md) · [CHANGELOG.md](CHANGELOG.md) | Threat model, SSRF/proxy/credential defenses, vulnerability reporting & release history |
| **Discovery & Downloads** | [Discovery & Downloads](docs/guide/discovery-and-downloads.md) | [发现、搜索与下载](docs/guide/discovery-and-downloads.zh-CN.md) | Movies & TV, Watchlist, RSS/search subscriptions, Resource search, Magnet/eD2K/KAD/HTTP, Downloads |
| **Media Library & Import** | [Media Library & Import](docs/guide/media-library-and-import.md) | [媒体库与入库](docs/guide/media-library-and-import.zh-CN.md) | 12-frame previews, Match metadata, preview-token import, naming rules |
| **Cinema Player** | [Cinema Player](docs/guide/cinema-player.md) | [影院播放器指南](docs/guide/cinema-player.zh-CN.md) | 3-tier playback, GPU/DSP studio, text/PGS/bilingual & Shooter/ASSRT/OpenSubtitles, shortcuts |
| **Settings & FAQ** | [Settings & Troubleshooting](docs/guide/settings-and-troubleshooting.md) | [设置与常见问题](docs/guide/settings-and-troubleshooting.zh-CN.md) | Storage, P2P status, outbound proxy, notifications, rate schedules, low-memory tuning & FAQ |
| **UX & Design System** | [Design System](docs/design/design-system.md) | [设计规范与系统](docs/design/design-system.zh-CN.md) | IA, semantic CSS tokens, Calm UI & 7 interaction invariants, bilingual terminology |
| **System Architecture** | [Architecture Overview](docs/architecture/overview.md) | [系统架构总览](docs/architecture/overview.zh-CN.md) | Package topology, BT/eD2K/KAD/HTTP engines, storage, playback & security |
| **HTTP API** | [HTTP API Reference](docs/architecture/api.md) | [HTTP API 参考](docs/architecture/api.zh-CN.md) | Complete REST API, network/subscriptions/notifications, streaming, subtitles & health probes |
| **Developer Setup** | [Developer Setup](docs/development/setup.md) | [开发与构建指南](docs/development/setup.zh-CN.md) | Repo layout, Go + Vite workflow, engineering invariants, versioning |
| **Mobile Client (Android & iOS)** | [mobile/README.md](mobile/README.md) | [mobile/README.md](mobile/README.md) | Flutter + `media_kit` (`libmpv`) native hardware-decoded player, multi-server vault & CI builds |
| **Testing & QA** | [Testing Guide](docs/development/testing.md) | [测试与质量保障](docs/development/testing.zh-CN.md) | Go race/fuzz/bench, Node unit, Playwright E2E, real-media integration |

## License

MIT. See [LICENSE](LICENSE). Credits to [anacrolix/torrent](https://github.com/anacrolix/torrent) for the BitTorrent engine.
