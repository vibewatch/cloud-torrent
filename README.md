# Cloud Torrent

> **[简体中文](README.zh-CN.md)** · **[Documentation Hub](docs/README.md)** · **[Getting Started](docs/guide/getting-started.md)** · **[Architecture](docs/architecture/overview.md)** · **[Contributing](CONTRIBUTING.md)**

**Cloud Torrent** is a **single-binary, self-hosted** multi-protocol media downloader and browser cinema built with Go and React 19. It combines **BitTorrent (v1 / v2 / hybrid)**, a **pure-Go eD2K/eMule client & peer server**, **resumable HTTP/HTTPS transfers**, a **curated Movies & TV discovery wall**, **33+ federated search sources**, a **canonical Media Library organizer**, and a **client-first 4K HDR cinema player** in one self-contained executable with zero runtime daemons.

![Movies & TV Discovery Wall](docs/images/movies-discovery.png)

## Visual Tour

<table>
  <tr>
    <td><img src="docs/images/files-downloads.png" alt="Files and downloads" /><br/><sub><b>Files &amp; downloads</b> — Unified live transfers &amp; server folder tree</sub></td>
    <td><img src="docs/images/media-library.png" alt="Media library" /><br/><sub><b>Media library</b> — Curated Movies, TV Series, Music &amp; Continue watching</sub></td>
  </tr>
  <tr>
    <td><img src="docs/images/cinema-player.png" alt="Cinema player" /><br/><sub><b>Cinema player</b> — Browser-rendered bilingual subtitles, multi-audio &amp; studio controls</sub></td>
    <td><img src="docs/images/movie-detail.png" alt="Movie detail and Watchlist" /><br/><sub><b>Title detail</b> — Quality-scored editions, cast &amp; Watchlist auto-upgrade</sub></td>
  </tr>
</table>

## Highlights

- **Unified Multi-Protocol Transfer Engine**: Native BitTorrent v1/v2/hybrid (`anacrolix/torrent`), pure-Go eD2K/eMule (with `>4 GiB` 64-bit chunks, `server.met`, KAD DHT, and 180 KiB partial-block crash resume), and resumable multi-range / chunked HTTP(S) downloads behind one queue scheduler with live P2P network status and scheduled speed limits.
- **Movies & TV Discovery, Watchlist & RSS Subscriptions**: Automatically tracks current-year films and recent episodes with release quality scoring (`4K`, `HDR`, `DV`, `Chinese Sub`, `CAM` alerts), verified TMDB/TVmaze/Wikidata bilingual metadata, Watchlist auto-upgrade, and periodic RSS/Atom & saved-search auto-download subscriptions.
- **Federated Resource Search (No Jackett Needed)**: Searches 33+ public BitTorrent providers alongside live `eD2K Server` and `KAD DHT` networks with size filters, one-click link copy, one-click search subscriptions (with inline rule editing), custom HTML scrapers, Passkey RSS feeds, Torznab indexers, and hot-reloadable outbound HTTP/HTTPS/SOCKS5 proxy support.
- **Unified Downloads Workspace & Push Alerts**: Active and seeding transfers fuse onto their top-level server folders with file-selection review, sequential **Stream now** playback, read-only preview + confirmation-token **Organize & import** (plus opt-in auto-import for all verified media), and push notifications to Webhook (HMAC), Telegram, Bark, Feishu, and WeCom.
- **Client-First Cinema Player & Rich Media Library**: Prefers zero-loss HTTP `206` Direct Play, zero-copy virtual EBML/MP4 multi-audio track selection (`?audio=N`), and lossless fMP4 HLS remuxing—with WebGPU/WebGL2 picture enhancement, Web Audio DSP, Skip Intro, native AirPlay, browser-rendered SRT/ASS/WebAssembly Blu-ray PGS & bilingual subtitles (with smart Chinese archive ranking and one-click permanent UTF-8 sidecar saving from Shooter SVPlayer, ASSRT, and OpenSubtitles), plus watch-progress & favorite card badges, next-unwatched episode continuation, and Genre/Year/Cast/Director filters.
- **Single Binary, Installable PWA & Full Bilingual UI**: Embedded React 19 UI, installable web app manifest, local variable fonts (`Mona Sans` + `Noto Sans SC`), and crisp SVG icons in a single `CGO_ENABLED=0` binary with seamless English / Simplified Chinese switching and responsive mobile layout.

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
  -p 3000:3000 \
  -p 50007:50007/tcp -p 50007:50007/udp \
  -e AUTH="admin:change-me" \
  -v cloud-torrent-config:/config \
  -v cloud-torrent-downloads:/downloads \
  -v cloud-torrent-media:/media \
  ghcr.io/vibewatch/cloud-torrent:latest
```

Open **`http://localhost:3000`** in Chrome, Edge, Safari, or Firefox.

### Build & Run from Source

Requires the Go version in `go.mod` and Node.js LTS:

```sh
npm ci
npm run build
go run ./cmd/cloud-torrent --host 127.0.0.1 --port 3000
```

> **Security note:** Never expose an unauthenticated instance to the internet. Always enable `--auth` (or `AUTH`) behind TLS or an HTTPS reverse proxy.

## Documentation Map

| Area | English | 简体中文 | What You'll Find |
| --- | --- | --- | --- |
| **Docs Hub** | [docs/README.md](docs/README.md) | [docs/README.zh-CN.md](docs/README.zh-CN.md) | Complete index and reading paths for users & developers |
| **Getting Started** | [Getting Started](docs/guide/getting-started.md) | [入门与部署](docs/guide/getting-started.zh-CN.md) | Docker, binary install, CLI flags, env vars, HTTPS proxy, systemd |
| **Discovery & Downloads** | [Discovery & Downloads](docs/guide/discovery-and-downloads.md) | [发现、搜索与下载](docs/guide/discovery-and-downloads.zh-CN.md) | Movies & TV, Watchlist, Resource search, Magnet/eD2K/KAD/HTTP, Downloads |
| **Media Library & Import** | [Media Library & Import](docs/guide/media-library-and-import.md) | [媒体库与入库](docs/guide/media-library-and-import.zh-CN.md) | 12-frame previews, Match metadata, preview-token import, naming rules |
| **Cinema Player** | [Cinema Player](docs/guide/cinema-player.md) | [影院播放器指南](docs/guide/cinema-player.zh-CN.md) | 3-tier playback, GPU/DSP studio, text/PGS/bilingual subtitles, shortcuts |
| **Settings & FAQ** | [Settings & Troubleshooting](docs/guide/settings-and-troubleshooting.md) | [设置与常见问题](docs/guide/settings-and-troubleshooting.zh-CN.md) | Storage, API keys, custom indexers, low-memory tuning, diagnostics, FAQ |
| **UX & Design System** | [Design System](docs/design/design-system.md) | [设计规范与系统](docs/design/design-system.zh-CN.md) | IA, semantic CSS tokens, Calm UI error gate, bilingual terminology |
| **System Architecture** | [Architecture Overview](docs/architecture/overview.md) | [系统架构总览](docs/architecture/overview.zh-CN.md) | Package topology, BT/eD2K/HTTP engines, storage, playback & security |
| **HTTP API** | [HTTP API Reference](docs/architecture/api.md) | [HTTP API 参考](docs/architecture/api.zh-CN.md) | Clean REST API, streaming, media library, playback & health probes |
| **Developer Setup** | [Developer Setup](docs/development/setup.md) | [开发与构建指南](docs/development/setup.zh-CN.md) | Repo layout, Go + Vite workflow, engineering invariants, versioning |
| **Testing & QA** | [Testing Guide](docs/development/testing.md) | [测试与质量保障](docs/development/testing.zh-CN.md) | Go race/fuzz/bench, Node unit, Playwright E2E, real-media integration |

## License

MIT. See [LICENSE](LICENSE). Credits to [anacrolix/torrent](https://github.com/anacrolix/torrent) for the BitTorrent engine.
