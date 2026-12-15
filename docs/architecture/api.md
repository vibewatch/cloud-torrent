# HTTP API & Streaming Reference

**[简体中文](api.zh-CN.md)** · **[<- Architecture Overview](overview.md)** · **[Developer Setup ->](../development/setup.md)**

All `/api/*` endpoints return `Cache-Control: no-store`, emit `X-Request-ID` and W3C `traceparent` headers, and enforce HTTP Basic Auth (when `--auth` is set) plus same-origin checks on non-`GET`/`HEAD` requests. API errors return plain text.

---

## 1. Health & Diagnostics

| Method & Path | Auth | Purpose |
| --- | --- | --- |
| `GET` / `HEAD /healthz` | None | HTTP liveness probe. |
| `GET` / `HEAD /readyz` | None | Verifies engine running + config, downloads, state, catalog, library & preview directories writable (`503` on failure; cached 15s). |
| `GET` / `HEAD /metrics` | Required | Prometheus `0.0.4` metrics exposition (HTTP RED counters & latency histograms, slow requests, panics, torrent/rate/disk/media/playback gauges, Go runtime stats, and client telemetry counters). |
| `GET /api/health` | Required | Detailed storage/readiness checks and disk headroom warnings. |
| `GET` / `HEAD /api/diagnostics` | Required | Sanitized JSON diagnostic report (version, uptime, memory, request/slow counters, top route `p50/p95/p99` latencies, catalog freshness, library/preview/job counts, and telemetry summary; zero paths/titles/credentials). |
| `POST /api/telemetry` | Required | Rate-limited, zero-PII client RUM & error batch ingestion (`202 Accepted`; max `16 KiB` / `32` events; strict event/view allowlists and URL/path redaction). |
| `GET` / `HEAD /api/telemetry/summary` | Required | Aggregated client Web Vitals (`TTFB`, `DCL`, `FCP`, `LCP`, `TTFF` percentiles), deduplicated recent client errors, and top API route latencies. |
| `GET /api/network/status` | Required | Live P2P snapshot (`p2p`: BT DHT, eD2K TCP port/HighID/servers, KAD v2 UDP port/contacts/firewall state), active `rateLimit` schedule, and healthy tracker/provider counts. |
| `POST /api/network/refresh` | Required | Triggers non-blocking P2P DHT / KAD / eD2K server refresh and returns `{ started, network }`. |
| `POST /api/media/diagnostic` | Required | Client playback telemetry event (`204 No Content`, logged server-side as `[playback-client]`). |

---

## 2. State, Configuration & Transfers

| Method & Path | Payload / Query | Purpose |
| --- | --- | --- |
| `GET /api/state` | — | Live polling snapshot: `{ Config, Storage: { ConfigDirectory }, Torrents, Stats, Media, Health, P2P, RateLimit }`. `Torrents` contains lightweight summaries with `RootPath` and `FileCount` (no per-file arrays). |
| `GET /api/torrent/files` | `?hash=<id>` | On-demand file list (`TorrentFile[]`) for an expanded or file-reviewing transfer. |
| `POST /api/configure` | `engine.Config` JSON | Validates and persists settings & storage roots (rejects unknown fields or overlapping roots). |
| `POST /api/url` | Raw URL string (`?review=0\|1`) | Auto-detects `.torrent` URL vs direct HTTP(S) download (`X-Transfer-Protocol: bittorrent\|http`). |
| `POST /api/magnet` | Raw magnet URI(s) (`?review=0\|1`) | Adds one or more newline-separated BitTorrent magnets. |
| `POST /api/ed2k` | Raw eD2K URI(s) (`?review=0\|1`) | Adds `ed2k://\|file\|...`, `ed2k://\|server\|...`, or `ed2k://\|serverlist\|...`. |
| `POST /api/http` | Raw HTTP(S) URL (`?review=0\|1`) | Explicitly starts a resumable HTTP(S) transfer. |
| `POST /api/torrentfile` | Raw `.torrent` bytes (`?review=0\|1`) | Uploads a local `.torrent` metainfo file (max `8 MiB`). |
| `POST /api/torrent` | `<cmd>:<hash>` | Single-transfer mutation: `start`, `stop`, `delete` (stop seeding / keep incomplete), `purge` (cancel & delete unshared unfinished files), `complete`. |
| `POST /api/torrents` | `<cmd>` | Bulk transfer action (`startall`, `stopall`). |
| `POST /api/torrents/{hash}/prioritize` | Admin profile | Promotes a queued/paused transfer to `QueueOrder=1`, clears stall cooldowns, and immediately preempts active slots. |
| `POST /api/selection` | JSON `{ hash, paths }` | Confirms selected files for a transfer in `Reviewing` state. |
| `POST /api/file` | `<cmd>:<path>` | Transfer-scoped file mutation (`start`, `stop`). |

---

## 3. Unified Files & Streaming

| Method & Path | Query / Behavior | Purpose |
| --- | --- | --- |
| `GET /api/library` | `?path=...&q=...&sort=...&dir=asc\|desc&status=all\|completed\|incomplete&limit=...&cursor=...` | Cursor-paginated server download folder tree with fused transfer state, sort direction support, and root `summary` counts. |
| `POST /api/library/move` | JSON `{ paths, destination }` (Admin) | Safe `os.Root`-validated move of completed files/folders into a subfolder inside Downloads (blocks active/incomplete transfers, collisions, and traversal). |
| `DELETE /api/library` | `?path=<rel>` | Ownership-aware quarantine deletion of a completed file or directory in Downloads. |
| `GET` / `HEAD /download/<path>` | `?audio=<streamIndex>` (optional) | Byte-range (`206 Partial Content`) file download/streaming with strong quoted `ETag`, optional zero-copy virtual container audio track selection, progressive chunked streaming, or folder `.zip` download. |
| `GET /api/stream/<path>` | Range header | Sequential active-piece streaming for an in-progress BitTorrent/external transfer (`Stream now`). |

---

## 4. Discovery, Search, Watchlist & Integrations

| Method & Path | Query / Body | Purpose |
| --- | --- | --- |
| `GET /api/movies` | `?q=&genre=&sort=&source=&window=&minRating=` | Current-year curated movie catalog snapshot & refresh status. |
| `GET /api/series` | `?q=&genre=&sort=&source=&window=` | Recent TV series release catalog snapshot. |
| `POST /api/catalog/refresh` | — | Triggers coalesced background catalog refresh (cooldown-guarded). |
| `GET /api/movies/poster` | `?id=...&imdb=...` | Coalesced singleflight poster proxy with verified IMDb fallback. |
| `GET /api/catalog/downloads` | `?title=&year=&imdb=&kind=` | Multi-source release download options enriched with quality scores. |
| `GET /api/catalog/metadata` | `?kind=&imdb=&title=&year=&lang=` | Localized (`en` / `zh-CN`) synopsis, director, cast, and verified attribution links. |
| `GET /api/acquisitions` | — | Maps active/completed/stored acquisitions back to catalog IDs. |
| `GET /api/search/options` | — | Available federated search providers, channel presets, categories, and health status. |
| `GET /api/search` | `?q=&channel=&category=&providers=&page=&sort=` | Deduplicated multi-protocol federated search (`BitTorrent`, `eD2K`, `HTTP`). |
| `POST /api/search/probe` | — | Triggers on-demand provider health probe. |
| `GET` / `POST` / `DELETE /api/watchlist` | JSON item / `?id=` | Lists, adds/updates, or removes Watchlist movie/TV auto-upgrade rules. |
| `GET` / `POST` / `DELETE /api/subscriptions` | JSON rule / `?id=` | Lists, creates/updates, or deletes periodic RSS/Atom (`kind: "rss"`) and saved-search (`kind: "search"`) auto-download rules (max 100 rules). |
| `POST /api/subscriptions/run` | JSON `{ id? }` (optional) | Immediately evaluates one subscription rule (or all enabled rules) and returns per-rule `{ ruleId, name, matched, added, lastHit, error }`. |
| `GET` / `POST` / `DELETE /api/watch-history` | JSON position / `?id=` | Syncs cross-device resume timestamps, durations, and chosen audio track indices. |
| `GET` / `POST /api/integrations` | JSON config | Reads (masked previews only) or saves TMDB/OMDb/OpenSubtitles/ASSRT credentials, hot-reload outbound proxy (`http`/`https`/`socks5`/`socks5h`), scheduled rate limits, notification channels, mirror overrides, custom HTML/RSS/Torznab indexers (origin-bound secrets), and playback/auto-import flags. |
| `POST /api/integrations/test` | JSON `{ provider, ... }` | Live connectivity test for `tmdb`, `omdb`, `opensubtitles`, `assrt`, `proxy`, or a custom indexer (sanitizes transport errors; refuses cross-origin secret reuse). |
| `POST /api/integrations/notifications/test` | — | Sends a test alert to all configured notification channels (HMAC Webhook, Telegram, Bark, Feishu, WeCom) and returns per-channel `{ channel, ok, error }` with sanitized errors. |

---

## 5. Media Library & Organized Import

| Method & Path | Query / Body | Purpose |
| --- | --- | --- |
| `GET /api/media-library` | `?grouped=1&storage=all\|stored\|staged&location=&q=` | Lists stored or staged media items/groups alongside configured library locations and discovery warnings. |
| `GET /api/media-library/{id}` | — | Returns a single media item or group record. |
| `GET /api/media-library/{id}/previews` | — | Preview status (`pending`, `running`, `ready`, `error`, `not-applicable`) and image URLs. |
| `POST /api/media-library/{id}/previews` | — | Retries failed 12-frame preview generation. |
| `GET /api/media-library/{id}/previews/{n}` | `n` in `0..11` | Immutable JPEG preview frame. |
| `GET /api/media-library/{id}/metadata` | `?q=&year=&kind=` | Searches TMDB/TVmaze/Douban candidates for manual metadata binding. |
| `POST /api/media-library/{id}/metadata` | JSON selection | Persists manual metadata override for a file or series group. |
| `GET /api/media-library/{id}/import` | `?category=&scope=&title=&year=&season=&episode=&location=` | **Read-only** canonical naming preview returning destination paths, matched subtitles, exclusions, and a confirmation `token`. |
| `POST /api/media-library/{id}/import` | JSON `{ token, ... }` | Recomputes & verifies the preview token, persists a durable reservation, and executes the non-destructive move/hardlink. |
| `DELETE /api/media-library/{id}/delete` | `?scope=file\|group` | Deletes a single media member (`scope=file`) or entire ownership group (`scope=group`); returns `204` or `202` (`X-Cloud-Torrent-Cleanup: pending`). |
| `DELETE /api/media-library/{id}/empty-parent` | — | Removes an empty parent folder reported after member deletion. |
| `GET /api/media-library/{id}/playlist.m3u` | — | Generates an `.m3u` playlist for external players (`VLC` / `IINA` / `PotPlayer`). |

---

## 6. Playback, HLS & Subtitles

| Method & Path | Query / Body | Purpose |
| --- | --- | --- |
| `GET /api/media/info` | `?itemId=...` or `?path=...` (`&streamMode=1`) | Runs cached `ffprobe` inspection returning video/audio/subtitle streams, chapters, duration, and discovered sidecar subtitles. |
| `POST /api/media/prepare` | JSON `{ itemId\|path, mode: "auto"\|"transcode", audio, maxHeight, multiAudio, allowHevc, allowHevc10, allowDolbyVision, allowAv1, start }` | Starts a bounded lossless fMP4 HLS remux (`auto`) or GPU/CPU H.264/AAC HLS transcode (`transcode`) job. |
| `GET` / `DELETE /api/media/jobs/{id}` | — | Polls HLS job readiness/codec metadata or releases a job immediately. |
| `GET /media/{jobId}/{file}` | — | Serves generated HLS playlists (`master.m3u8`, `index.m3u8`) and fMP4 segments (`init*.mp4`, `seg*.m4s`). |
| `GET /api/media/subtitles` | `?itemId\|path=&stream=<idx>&start=<sec>&cached=0\|1` | Extracts embedded text (`text/vtt`) or Blu-ray PGS (`application/x-pgs-sup`) via sub-second windowing (`X-Subtitle-Complete: 0`) with background full-file cache warming. |
| `GET /api/media/sidecar` | `?itemId\|path=&file=<rel>` | Serves a rooted sidecar subtitle (converting `.srt`/`.ass`/`.ssa` charsets to WebVTT or streaming raw `.sup`). |
| `GET /api/subtitles/search` | `?itemId\|path=&query=&imdbId=&season=&episode=` | Searches Shooter SVPlayer (file-hash, zero key), ASSRT (optional token), and OpenSubtitles (64-bit `moviehash` + IMDb/title) and returns ranked short-lived download tokens. |
| `GET /api/subtitles/download` | `?id=<token>` | Downloads, unpacks (with smart Simplified/bilingual archive picking), decodes, and returns an online subtitle as `text/vtt; charset=utf-8`. |
| `POST /api/subtitles/save` | JSON `{ id, itemId\|path, langCode? }` | Permanently saves a decoded UTF-8 sidecar subtitle file atomically beside the target video file (`{ savedPath, fileName, format, langCode }`). |
