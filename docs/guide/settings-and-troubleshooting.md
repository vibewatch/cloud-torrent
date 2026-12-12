# Settings, Tuning & Troubleshooting

**[简体中文](settings-and-troubleshooting.zh-CN.md)** · **[<- Cinema Player](cinema-player.md)** · **[Production Operations ->](production-operations.md)** · **[Docs Hub](../README.md)**

Click the gear icon in the top-right header (`?view=settings`) to configure storage, bandwidth schedules, P2P network status, outbound proxy, notifications, RSS/search subscriptions, optional API keys, custom torrent indexers, and playback automation.

![Settings View](../images/settings.png)

---

## 1. Settings Sections

### Storage, Bandwidth & Schedule
- **Server download folder & Configuration folder:** Configure the download staging directory (the configuration folder is set at startup with `--config-path` and shown read-only).
- **Library folders:** Add one or more named absolute destination folders (e.g., `Cinema NAS`, `4K Archive`) and choose the default target for organized imports.
- **Bandwidth, Queue & Scheduled Rate Limits:** Configure global download/upload speed caps (`KiB/s`), optional time-of-day **Scheduled rate limits** (supports overnight windows such as `23:00–07:00` and day-of-week filters), `MaxActiveDownloads`, completed task retention hours, and BitTorrent/eD2K seeding preferences.
- **Diagnostics:** Download a sanitized JSON health report (`/api/diagnostics`) with zero filenames, paths, magnets, or credentials.

### P2P Network Status & Outbound Proxy
- **Live P2P Health Panel (`/api/network/status`):** Inspect BitTorrent DHT/tracker connectivity, eD2K server HighID/LowID state, persistent KAD v2 node count, active listening ports (`50007/tcp+udp`, `50008/tcp+udp`), and trigger on-demand re-bootstrap (`POST /api/network/refresh`).
- **Outbound HTTP/SOCKS5 Proxy (`OUTBOUND_PROXY`):** Configure an optional `http://`, `https://`, or `socks5://`/`socks5h://` proxy for outbound metadata, indexer, subtitle, and HTTP download traffic with hot reload and one-click **Test**. Private/loopback proxy destinations are permitted (for local proxy daemons), while SSRF public-host validation remains enforced on every proxied target URL.

### Notifications & Subscriptions
- **Push Notifications:** Receive alerts on download completion, auto-import, or transfer failure via **Webhook** (optionally signed with `X-CloudTorrent-Signature: sha256=<hex>`), **Telegram**, **Bark**, **Feishu**, or **WeCom**, and verify delivery with **Send test**.
- **RSS & Search Subscriptions:** Create, edit, toggle, delete, or manually run up to 100 periodic RSS/Atom feeds and saved search rules (`GET/POST/DELETE /api/subscriptions`, `POST /api/subscriptions/run`).

### API Keys & Metadata (All Optional)
Cloud Torrent works out of the box using built-in public metadata feeds and zero-key **Shooter** subtitle matching. Optionally supply your own free **TMDB**, **OMDb**, **OpenSubtitles**, or **ASSRT** keys (or pass `TMDB_API_KEY`, `OMDB_API_KEY`, `OPENSUBTITLES_API_KEY`, `ASSRT_API_TOKEN` via environment variables) for higher quotas and broader online subtitle coverage, and click **Test** to verify connectivity immediately.

### Torrent Indexers (Zero-Jackett Extensibility)
- Inspect live health pills for built-in indexers and override mirror domains if your ISP blocks a host.
- Add custom **HTML magnet scrapers** (`{query}` and `{page}` placeholders), private-tracker **Passkey RSS feeds**, or **Torznab** endpoints with built-in **Test** validation. Custom indexer auth headers/cookies are strictly stripped on cross-origin redirects.
- Import custom eD2K `server.met` / `.met.gz` server lists.

### Playback & Automation
- Prefer `Original` direct streaming, select hardware transcode acceleration (`Auto`, `NVENC`, `QSV`, `VAAPI`), enable hands-free **Auto-import completed downloads**, and toggle automatic Chinese sidecar subtitle saving.

---

## 2. Low-Memory Operation

On small VPS instances or constrained containers, set Go's soft heap limit:

```sh
GOMEMLIMIT=256MiB ./cloud-torrent ...
```

- At **`<= 512 MiB`**, Cloud Torrent automatically reduces BitTorrent peer counts, pending dials, request queues, unverified buffers, and piece-hashing concurrency.
- At **`<= 256 MiB`**, a tighter low-memory profile activates automatically.
- **Note:** `GOMEMLIMIT` governs the Go heap, not OS mmap pages or external `ffmpeg` processes. Under tight RAM limits, prefer native Direct Play (`Original`) and leave container headroom for FFmpeg when transcoding. For full production sizing, reverse-proxy, and upgrade checklists, see **[Production Operations & Hardening](production-operations.md)**.

---

## 3. Health Probes & Diagnostics

- **`GET /healthz`** (unauthenticated): HTTP liveness probe.
- **`GET /readyz`** (unauthenticated): Verifies the transfer engine is running and `config`, `downloads`, `state`, `catalog`, `media-library`, and `previews` directories are readable and writable (cached 15s; returns `503` if unwritable).
- **Low-disk warning:** The UI alerts you if free download disk space drops below `1 GiB` or `5%`—without ever auto-deleting your files.
- **Correlated request tracing:** Every API response returns `X-Request-ID` and W3C `traceparent` headers. When reporting a bug, export **Settings -> Diagnostics -> Download diagnostics** rather than raw server logs.

---

## 4. Frequently Asked Questions

**Q: A video plays with no picture or no sound.**
Open **Playback settings** (bottom-right gear icon) and click **Compatible playback** at the top of the panel to stream universal H.264/AAC HLS. If FFmpeg is not installed on the server, use **Open in app** (`VLC`, `IINA`, `PotPlayer`) or **Save original**.

**Q: Does switching audio tracks re-encode the movie?**
No. For seekable `.mkv`/`.mp4` files, Cloud Torrent switches audio via zero-copy virtual container headers (`?audio=N`) or lossless `-c:v copy` fMP4 HLS remuxing—preserving 100% original video quality.

**Q: Why is eD2K showing LowID or KAD showing few nodes?**
Ensure **`50008/tcp` and `50008/udp`** (`IncomingPort + 1`) are published in Docker and open in your firewall/NAT so eD2K servers can probe your TCP peer listener for **HighID** and KAD v2 peers can exchange encrypted UDP queries. Then open **Settings -> Network status** and click **Refresh** (`POST /api/network/refresh`).

**Q: Why didn't a completed download appear in Media library automatically?**
By default, finished downloads wait in **Downloads** until you review and **Confirm import** so extras, archives, and raw folders stay out of your gallery. Enable **Auto-import** in **Settings -> Playback & automation** if you want recognized movies and episodes imported automatically.

**Q: A movie has the wrong poster or missing Chinese synopsis.**
Open the title in **Media library**, expand **Match metadata**, search by title/year/IMDb/Douban ID, and bind the exact match. Your override persists permanently.

**Q: How do I add a `.torrent` hosted on my private LAN?**
Outbound remote URL fetches block private/loopback IPs (`netpolicy`) to prevent SSRF—even when an outbound proxy is configured. Download the `.torrent` file locally and upload or drag-and-drop it into **Downloads**.
