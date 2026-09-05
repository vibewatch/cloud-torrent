# Cloud Torrent

A self-hosted torrent client and media library. Add downloads from your browser,
manage transfers on your server, and play your media without downloading it to
every device.

## Features

- Compact, responsive interface with live transfer progress and server statistics.
- Magnet links, remote `.torrent` URLs, multi-file upload, and drag and drop.
- Torrent and individual-file pause/resume, persisted download state, and settings.
- Persistent bandwidth caps, pause/resume all, peer counts, upload statistics,
  selected-file progress, and estimated completion time.
- Search Internet Archive's torrent-enabled collection.
- Paginated download library with folder filtering, sorting, and shareable
  navigation links; HTTP range downloads and folder ZIPs.
- Native audio/video playback, playback speed, keyboard shortcuts, playlists,
  resume position, looping, fullscreen, and picture-in-picture where supported.
- Local SRT/WebVTT captions, audio-track selection, and embedded text subtitles.
- Optional FFmpeg compatible playback for formats the browser cannot decode.
- A single Go binary with locally embedded UI assets; no CDN or frontend build
  server is needed at runtime.
- Readiness/liveness probes, container health checks, and low-disk-space warnings.

Only download and share content you have permission to use.

## Run from source

Install the Go version specified in `go.mod` or newer:

```sh
go build -trimpath -o cloud-torrent ./cmd/cloud-torrent
./cloud-torrent --host 127.0.0.1 --port 3000
```

Open <http://127.0.0.1:3000>. The default download directory is `./downloads`;
the default configuration file is `./cloud-torrent.json`. Change the download
directory and transfer settings in the UI. Torrent metadata and file selections
are stored in `downloads/.cloud-torrent/state.json`; preserve this hidden
directory when moving or backing up downloads. Remove managed torrents before
changing download directories; any saved session in the destination is restored.

For broad media compatibility, install **FFmpeg and ffprobe** on the server and
make both available on `PATH` before starting Cloud Torrent. The build needs the
`libx264` and AAC encoders and the `subtitles`/libass filter. Install a font package
such as DejaVu for subtitle rendering. Native playback and downloads still work
without these optional tools.

## Binary releases

Application versioning starts at **0.1.0**. Each subsequent change increments only
the patch number: **0.1.1**, **0.1.2**, and so on; major and minor remain `0.1`.

GitHub binary releases run only when a version tag such as `v0.1.0` is pushed,
and only after CI passes. A push to `main`, a pull request, or a manual run on
`main` does not create a binary release. The release includes Linux, macOS, and
Windows binaries; FFmpeg and ffprobe remain optional external dependencies.
Docker publishing follows the separate branch and version-tag rules below.

## Docker

Build the image from this checkout:

```sh
docker build -t cloud-torrent .
docker run --rm -p 127.0.0.1:3000:3000 \
  -p 50007:50007/tcp -p 50007:50007/udp \
  -v cloud-torrent-downloads:/downloads \
  -v cloud-torrent-config:/config \
  cloud-torrent
```

The image includes FFmpeg, ffprobe, fonts, and CA certificates, and runs as a
non-root user. Named volumes are the simplest option. For host bind mounts,
make `/downloads` and `/config` writable by the image's user. Keep both volumes
across container updates (the image uses UID/GID `10001:10001`). The published
container targets are Linux amd64 and arm64.

The **CI** workflow builds both image architectures after the application checks
pass. Pull requests and non-default branches build without publishing. Pushes to
the default branch publish `ghcr.io/<owner>/<repository>:main` and a `sha-<commit>`
tag. Version tags such as `v0.1.0` publish `0.1.0`, `0.1`, and `0` tags; stable
releases also receive `latest`. Prereleases do not replace `latest`.
The workflow can also be started manually from the Actions tab.

Publishing uses the built-in `GITHUB_TOKEN` with package-write permission; no
Docker Hub credentials are needed. Images include build provenance and an SBOM.
GHCR packages can initially be private: authenticate when pulling, or change the
package visibility in GitHub if you intend to distribute public images.

## Transfer controls

Settings include download and upload caps in **KiB/s**; `0` means unlimited.
They limit BitTorrent traffic, not browser downloads or media playback. Existing
configurations without limits remain unlimited. The API stores limits as bytes
per second in `DownloadRateLimit` and `UploadRateLimit`.
Limit-only changes keep existing peers connected. The token buckets allow a
1 MiB protocol burst; already-reserved requests can retain their previous delay
briefly after a change.

Pause all and Resume all operate on the current transfer list and preserve
individual-file selections. Transfer details distinguish waiting for peers,
metadata retrieval, downloading, seeding, paused, completed, and completed
selections. ETA refers to the selected remaining data and is unavailable until
there is a useful download-rate sample.
Uploaded totals are checkpointed with torrent state and survive clean restarts;
an abrupt crash can lose increments since the last checkpoint. Rates use
one-second-or-longer network-counter samples, not changes caused by disk
verification.

## Library browsing

The library loads one folder at a time with paginated results instead of walking
the entire download tree every two seconds. Filter names within the current
folder, sort by name, newest, or largest, and load more when needed. Direct links
and browser back/forward navigation preserve the selected view and folder.
Refresh the folder to pick up additions or deletions while paging.

`GET /api/library` accepts `path`, `q`, `sort`, `limit` (1-200), and an opaque
`cursor`. Responses include `items`, `total`, and `nextCursor`. Cursors apply
only to the original folder, filter, and sort order. Enumeration uses bounded
memory and does not recursively scan child folders; directory sizes are not
recursive totals. Filesystem changes between pages can change the listing, so
refresh starts a new traversal.

## Playback

Select **Play** on a completed media file. Cloud Torrent tries the original file
first, preserving quality and avoiding server CPU use. Common native formats
include MP4/H.264/AAC, WebM/VP8/VP9/Opus, MP3, WAV, FLAC, and Ogg, depending on
your browser and operating system. A file extension alone does not guarantee
that its codecs are supported.

If native decoding fails, **compatible playback** uses FFmpeg on the server and
HLS in the browser. It can handle common MKV, AVI, MOV, WMV, MPEG/TS, FLV, and
audio containers and codecs supported by your FFmpeg build. Compatible H.264
video is remuxed instead of re-encoded when possible; other video becomes
H.264, and unsupported audio becomes AAC. Audio-only files are supported too.
You can explicitly request compatible playback when a browser plays video but
cannot decode its audio.

Compatible playback starts as segments become available. **Seeking is available
within the portion converted so far**, not necessarily the entire movie
immediately. Conversion speed depends on server hardware and source complexity.
Switching audio tracks or embedded subtitles prepares a new compatible stream.
Embedded text subtitles are burned into that stream; bitmap subtitles, DVD/Blu-ray
menus, DRM, and every possible codec are not supported. Use an external player
such as VLC for these cases, or upload an SRT/WebVTT caption file.

The server allows two compatible sessions at a time, uses two video encoder
threads per session, and stops conversions that exceed an 8 GiB temporary-cache
budget. The budget is checked periodically and on completion, so disk usage can
briefly exceed it while FFmpeg is writing. Conversion
has a six-hour time limit. Closing a player releases its conversion and cache;
abandoned sessions expire after 30 minutes without requests. Graceful shutdown
also cleans up these temporary files. Allow enough free space in the system
temporary directory, and do not configure external cleanup to remove active
media cache directories.

| Shortcut | Action |
| --- | --- |
| Space / K | Play or pause |
| J / L | Back / forward 10 seconds |
| M | Mute |
| F | Fullscreen |

Shortcuts do not override typing in inputs. Fullscreen and picture-in-picture
availability depend on the browser and device.

## Configuration and access

```text
--title, -t        Instance title (TITLE environment variable)
--port, -p         HTTP port, default 3000 (PORT environment variable)
--host, -h         Listening interface, default all interfaces
--auth, -a         Basic authentication as user:password (AUTH environment variable)
--config-path, -c  JSON configuration file path
--key-path, -k     TLS private key path
--cert-path, -r    TLS certificate path
--log, -l         Log request methods and paths, not query strings
--open, -o        Open the interface in your default browser
--help            Show current options
--version, -v     Show version
```

**Do not expose an unauthenticated instance to the internet.** Use `--auth` with
TLS, or an authenticated HTTPS reverse proxy. Basic authentication alone does
not encrypt credentials; bind to loopback while using plain HTTP locally. Keep
the HTTP port private if authentication is provided by a proxy. Configure a
long proxy read timeout for media streams and preserve the original `Host`
header (for example, `proxy_set_header Host $http_host;` in nginx) so same-origin
write protection works correctly. Cloud Torrent is a single-user/trusted
household application, not an isolated multi-tenant service.

Only files inside the configured download directory are served. Hidden files,
symlinks, and filesystem traversal are rejected. Remove a torrent from the
transfer list and close compatible playback before deleting its files; removing
a torrent itself keeps the downloaded data. Incomplete files cannot be played or
downloaded as if they were complete.

Remote torrent URLs must resolve to public HTTP(S) addresses; private,
loopback, link-local, and reserved destinations are blocked, including after
redirects. To add a `.torrent` hosted on an internal network, download it locally
and use the upload button. Remote responses and uploads are limited to 8 MiB.

The UI requests `/api/state?files=0&torrentFiles=0`, browses the library
separately, and fetches a transfer's file list only while its details are open.
This keeps routine polling independent of large directory and torrent file
counts. The legacy `/api/state` response remains available for existing clients,
with its previous 10,000-entry library budget; the paginated library is not
subject to that limit.
Search uses Internet Archive instead of the legacy, remotely updated scraper
configuration and defunct search providers. Its availability and results depend
on that external service.

## Low-memory operation

Set Go's `GOMEMLIMIT` when running in a memory-constrained container, for example
`GOMEMLIMIT=256MiB`. At 512 MiB and below, Cloud Torrent automatically reduces
BitTorrent peer counts, pending connections, request buffers, unverified data,
and piece-hashing concurrency. Limits of 256 MiB and below use a more aggressive
profile. These settings trade some throughput and peer-discovery capacity for
lower CPU and memory use; larger or unset limits preserve the upstream defaults.

`GOMEMLIMIT` is a soft Go heap limit, not a process RSS cap. Torrent
memory-mapped files, kernel buffers, and FFmpeg run outside that heap accounting.
Compatible playback can therefore require substantially more memory than native
playback. Under tight limits, prefer native playback and configure the container
limit with enough headroom for the operating system and FFmpeg.

## Health and storage

`GET /healthz` reports HTTP liveness. `GET /readyz` checks that the torrent engine
is running and its download, torrent-state, and configuration directories can
be written. These two probes intentionally require no authentication and expose
only a status, never configuration or filesystem paths. Detailed diagnostics at
`GET /api/health` use the application's normal authentication. `HEAD` probes are
also supported. Filesystem checks are cached for 15 seconds.

The UI warns when usable download-disk space is below 1 GiB or 5%. This warning
does not automatically pause transfers, delete data, or mark the server unready;
you remain in control of storage cleanup. A genuinely unwritable volume makes
readiness fail with HTTP 503.

The container includes a readiness health check using its default HTTP port, or
the `PORT` environment variable. If you change the internal port using CLI flags,
bind only a non-loopback address, or enable direct TLS, override Docker's
`--health-cmd` to match. Host-side port mappings do not require any change.

## Resource usage

The browser renders transfer file rows only when expanded and updates only the
selected view. Routine state polling pauses while the tab is hidden and refreshes
on return; server downloads and media playback continue. Library readiness is
indexed once per received snapshot instead of rescanning every torrent for each
displayed file.

Download and library readiness checks read current completion directly, without
constructing full transfer snapshots or caching potentially stale completion.
Snapshots avoid temporary per-file piece-state arrays. Server memory monitoring
uses a lightweight runtime heap metric, and media-cache checks enumerate entries
in bounded batches without sorting them. These optimizations do not lower
download concurrency, encoding quality, or existing cache-budget enforcement.

## Development

```text
cmd/cloud-torrent/   CLI entrypoint and CLI tests
internal/engine/    Torrent lifecycle, state, and transfer logic
internal/server/    HTTP handlers, library, health, and media services
web/               Go asset embedding
  assets/          Browser HTML, CSS, JavaScript, and vendored libraries
scripts/           Asset preparation and real-server integration runner
tests/
  unit/            JavaScript unit tests
  e2e/             Browser tests, Playwright configuration, and fixture server
.github/workflows/ CI and image publishing
Dockerfile         Container build
.goreleaser.yml    Binary release packaging
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for development and regression-test commands.
Go dependencies are pinned in `go.mod`/`go.sum`; browser dependencies are pinned
and embedded locally. The obsolete AngularJS, Semantic UI, Moment, and Velox
runtime stacks are no longer used.

## License

MIT. See [LICENSE](LICENSE). Credits to
[anacrolix/torrent](https://github.com/anacrolix/torrent) for the torrent engine.
