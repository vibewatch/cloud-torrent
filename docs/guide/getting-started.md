# Getting Started & Deployment

**[简体中文](getting-started.zh-CN.md)** · **[Docs Hub](../README.md)** · **[Next: Discovery & Downloads ->](discovery-and-downloads.md)**

This guide covers installing Cloud Torrent with Docker, prebuilt binaries, or source builds, configuring isolated storage folders, and securing remote access over HTTPS.

---

## 1. Quick Start with Docker (Recommended)

The official Docker image runs as non-root (`10001:10001`) and bundles `ffmpeg`, `ffprobe`, `libass`, and `font-dejavu` for full playback and subtitle support out of the box.

```sh
docker run -d --name cloud-torrent \
  --restart unless-stopped \
  -p 3000:3000 \
  -p 50007:50007/tcp \
  -p 50007:50007/udp \
  -p 50008:50008/tcp \
  -p 50008:50008/udp \
  -e AUTH="admin:use-a-strong-password" \
  -v cloud-torrent-config:/config \
  -v cloud-torrent-downloads:/downloads \
  -v cloud-torrent-media:/media \
  ghcr.io/vibewatch/cloud-torrent:latest
```

> **P2P ports:** `50007/tcp+udp` serves BitTorrent (`IncomingPort`); `50008/tcp+udp` (`IncomingPort + 1`) serves both the eD2K TCP listener (HighID & callbacks) and the Kademlia v2 UDP DHT node. For hardened production deployments (read-only rootfs, `EnvironmentFile`, Caddy/Traefik, upgrades, backups), see the [Production Operations Guide](production-operations.md).

### Docker Compose

```yaml
services:
  cloud-torrent:
    image: ghcr.io/vibewatch/cloud-torrent:latest
    container_name: cloud-torrent
    restart: unless-stopped
    ports:
      - "3000:3000"
      - "50007:50007/tcp"
      - "50007:50007/udp"
      - "50008:50008/tcp"
      - "50008:50008/udp"
    environment:
      TITLE: "Cloud Torrent"
      AUTH: "admin:use-a-strong-password"
      DOWNLOAD_DIRECTORY: "/downloads"
      MEDIA_DIRECTORY: "/media"
      # Optional: tune Go heap soft limit on small VPS instances
      # GOMEMLIMIT: "256MiB"
      # Optional: outbound proxy for indexers, metadata & subtitles
      # OUTBOUND_PROXY: "socks5h://127.0.0.1:1080"
    volumes:
      - ./config:/config
      - ./downloads:/downloads
      - ./media:/media
```

Open **`http://<your-server>:3000`** in Chrome, Edge, Safari, or Firefox.

---

## 2. Standalone Binary & Source Builds

### Release Binary

Download the archive for **Linux**, **macOS**, or **Windows** from GitHub Releases and launch:

```sh
./cloud-torrent \
  --host 127.0.0.1 \
  --port 3000 \
  --auth "admin:use-a-strong-password" \
  --config-path /srv/cloud-torrent/config/cloud-torrent.json \
  --download-directory /srv/cloud-torrent/downloads \
  --media-directory /srv/cloud-torrent/media
```

> **Optional runtime tools:** Install `ffmpeg` and `ffprobe` on `PATH` so Cloud Torrent can probe multi-audio/subtitle containers, extract embedded subtitles, generate 12-frame media previews, and provide fallback compatible playback. Native direct playback works even without FFmpeg.

### Build from Source

Requires the Go toolchain declared in `go.mod` and Node.js LTS:

```sh
npm ci
npm run build
go build -o cloud-torrent ./cmd/cloud-torrent
./cloud-torrent --host 127.0.0.1
```

---

## 3. Isolated Storage Roots

Cloud Torrent requires **three separate, non-overlapping absolute directories** (validated after symlink resolution) so staging transfers, application state, and permanent media never collide:

```mermaid
flowchart LR
    CFG["/config\nSettings, Catalog, Library DB,\nTransfer State & Piece Cache"]
    DL["/downloads\nActive Transfers, Staging Folders\n& .cloud-torrent/deleting"]
    MED["/media\nOrganized Movies, TV Series\n& Music Library"]
    DL -->|"Confirmed Import\n(Instant Hardlink on Same FS)"| MED
```

- **Configuration folder (`--config-path`)**: Default `config/cloud-torrent.json`. Back up this folder to preserve settings, Watchlist, Media Library metadata, and Watch History.
- **Download folder (`--download-directory`)**: Default sibling `downloads/`. Stores active and completed downloads until inspected or imported.
- **Media folder (`--media-directory`)**: Default sibling `media/`. You can register multiple named media folders (for example `Cinema NAS`, `4K Archive`) in **Settings -> Storage & downloads**.

> Changing a storage path in Settings never automatically moves existing files on disk.

---

## 4. CLI Flags & Environment Variables

| CLI Flag | Short | Env Variable | Default | Description |
| --- | --- | --- | --- | --- |
| `--title` | `-t` | `TITLE` | `Cloud Torrent` | Browser tab & header title |
| `--port` | `-p` | `PORT` | `3000` | HTTP/HTTPS listening port |
| `--host` | `-h` | — | all interfaces | Bind address (use `127.0.0.1` behind a local proxy) |
| `--auth` | `-a` | `AUTH` | *(none)* | HTTP Basic Auth credentials (`user:password`) |
| `--config-path` | `-c` | `CONFIG_PATH` | `config/cloud-torrent.json` | Absolute or resolved path to configuration JSON |
| `--download-directory` | — | `DOWNLOAD_DIRECTORY` | sibling `downloads/` | Initial download directory (saved config takes precedence) |
| `--media-directory` | — | `MEDIA_DIRECTORY` | sibling `media/` | Initial media library directory (saved config takes precedence) |
| `--catalog-path` | — | — | inside config dir | Local movie/TV catalog cache path |
| `--cert-path` | `-r` | — | *(none)* | Direct TLS certificate PEM path |
| `--key-path` | `-k` | — | *(none)* | Direct TLS private key PEM path |
| `--log` | `-l` | — | `false` | Log successful HTTP request events (errors and slow requests always log) |
| `--log-level` | — | `LOG_LEVEL` | `info` | Minimum structured log level (`debug`, `info`, `warn`, `error`) |
| `--log-format` | — | `LOG_FORMAT` | `json` | Unified `slog` stderr output format (`json` or `text`) |
| `--open` | `-o` | — | `false` | Open the UI in the default browser on startup |
| `--version` | `-v` | — | — | Print version and exit |

### Optional Environment Variables

| Variable | Purpose |
| --- | --- |
| `XDG_CACHE_HOME` | Root directory for ephemeral HLS segments and the bounded `512 MiB` subtitle cache (defaults to `<config-dir>/.cache`). |
| `GOMEMLIMIT` | Soft Go heap cap (e.g. `256MiB`) that automatically scales down BitTorrent peer and piece-hash concurrency on low-RAM hosts. |
| `OUTBOUND_PROXY` | Optional fallback outbound proxy (`http://`, `https://`, `socks5://`, `socks5h://`) for indexers, metadata, and subtitles (also hot-reloadable in **Settings**). |
| `TMDB_API_KEY`, `OMDB_API_KEY`, `OPENSUBTITLES_API_KEY`, `OPENSUBTITLES_USER_AGENT`, `ASSRT_API_TOKEN` | Optional fallback API credentials (can also be configured and tested inside **Settings -> API keys & metadata**). |

---

## 5. Secure Remote Access (HTTPS & Reverse Proxy)

**Never expose an unauthenticated Cloud Torrent instance to the internet.** Cloud Torrent is designed for a single user or trusted household.

### Direct TLS

```sh
./cloud-torrent --auth "user:strong-password" \
  --cert-path /etc/letsencrypt/live/media.example.com/fullchain.pem \
  --key-path /etc/letsencrypt/live/media.example.com/privkey.pem
```

### Nginx Reverse Proxy

Preserve the original `Host` header (required for same-origin write protection), disable proxy buffering for smooth video seeking, and use a generous read timeout for streaming and `.zip` folder downloads:

```nginx
server {
    listen 443 ssl http2;
    server_name media.example.com;

    client_max_body_size 16M;

    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_read_timeout 3600s;
    }
}
```

### Linux `systemd` Unit Example

Store `AUTH=admin:change-me` in a `0640` `EnvironmentFile=/etc/cloud-torrent/env` rather than passing passwords directly on the command line (see the [Production Operations Guide](production-operations.md) for a fully sandboxed unit):

```ini
[Unit]
Description=Cloud Torrent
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

[Install]
WantedBy=multi-user.target
```

---

## 6. Interface Overview (Desktop & Mobile)

Cloud Torrent organizes everything into four top-level tabs (moving to a persistent bottom navigation bar on mobile screens):

| Desktop Tab | Mobile Tab | 中文界面 | Role |
| --- | --- | --- | --- |
| **Movies & TV** | **Discover** | **影视发现** | New movie & TV releases wall and **Watchlist** |
| **Resource search** | **Search** | **资源搜索** | Multi-protocol federated search across 33+ BT sources, eD2K servers & KAD DHT |
| **Downloads** | **Downloads** | **下载** | Unified live transfers, download folder tree & import staging |
| **Media library** | **Library** | **媒体库** | Curated Movies, TV Series & Music gallery with integrated **Continue watching** filter |

![Mobile View](../images/mobile-view.png)
