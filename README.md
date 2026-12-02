# Cloud Torrent

A self-hosted torrent client and media library. Add downloads from your browser,
manage transfers on your server, and play your media without downloading it to
every device.

## Documentation

- **[End-User Guide](docs/USER_GUIDE.md)** — Quick start, discovering Movies & TV, multi-protocol downloads (`magnet:`, `ed2k://`, HTTP/HTTPS), organizing your Media Library, Cinema Player controls, audio/subtitle switching, shortcuts, and FAQ.
- **[用户使用指南（简体中文）](docs/USER_GUIDE.zh-CN.md)** — 面向日常用户的完整中文使用说明（影视发现、追剧关注、磁力/电驴/直链下载、入库整理、4K 多音轨与中文字幕播放）。
- **[Product & UX Design Document](docs/DESIGN.md)** — Design principles, 4-stage lifecycle navigation, semantic visual tokens, calm error-handling policy, and subsystem UX contracts.
- **[System & Technical Architecture](docs/ARCHITECTURE.md)** — Component topology, BitTorrent/eD2K/HTTP engines, concurrency budgets, virtual EBML/MP4 audio remuxing, WebGPU/WebGL2 & Web Audio pipelines, WebAssembly PGS subtitles, storage layout, security, and testing pyramid.
- **[Contributing Guide](CONTRIBUTING.md)** — Local development workflow, UI invariants, and regression test commands.

## Features

- Compact, responsive interface with live transfer progress and server statistics.
- React and strict TypeScript frontend, built with Vite and embedded in the Go binary.
- Magnet links, eMule / eDonkey (`ed2k://`) links, direct HTTP/HTTPS file downloads,
  remote `.torrent` URLs, multi-file upload, and drag and drop.
- Pure-Go eDonkey2000 / eMule wire-protocol engine (TCP server login, source exchange,
  zlib packet decompression including `>4 GiB` 64-bit `OpCompressedPart64` / `ProtoPacked`,
  9.728 MB MD4 chunk verification, inbound peer seeding, webseed `s=` fallback,
  `server.met` import, and live `eD2K Network` search) plus resumable multi-range
  HTTP/HTTPS downloads—all built into the single Go binary with no external daemon.
- Optional file review before download, individual-file selection, persisted
  download state, and pause/resume controls.
- Persistent bandwidth caps, pause/resume all, peer counts, upload statistics,
  selected-file progress, active-download queue limits, and estimated completion time.
- Optional automatic cleanup of completed transfer records without deleting files.
- Built-in search across thirty-three public sources plus custom Jackett-free HTML
  magnet scrapers, private-tracker Passkey RSS feeds, and Torznab endpoints,
  with domain channel presets, EWMA provider health/weight ranking, mirror failover,
  verified BEP-15 UDP/HTTPS tracker auto-injection, and category/result sorting;
  no external Jackett or indexer service required.
- Current movie/TV release catalogs across YTS, TheRARBG, EZTV mirrors, and Knaben,
  with TVmaze/TMDB/OMDb metadata verification, live multi-provider torrent enrichment,
  release quality/HDR/audio/Chinese-subtitle/CAM badges, a Watchlist tab for
  automatic quality upgrades and TV episode following, and optional hands-free
  Media Library auto-import.
- Single-folder, paginated library with file-type icons, directory search, sorting, and
  shareable folder links; HTTP range downloads, sequential piece streaming (`Stream now`)
  for active downloads, and folder ZIPs.
- Cinema-grade Video.js player with 4K HEVC fMP4 direct streaming, GPU hardware-accelerated
  transcoding (`NVENC` / `QSV` / `VAAPI`), HDR10/HLG tone-mapping, adaptive quality profiles
  (`Original / 1080p / 720p / 480p`), MKV/MP4 chapter markers with `Skip intro`,
  frame-stepping, aspect/picture presets, Picture-in-Picture, PNG frame capture,
  A–B repeat loop, external player launchers (`IINA` / `VLC` / `PotPlayer` / `.m3u`),
  and cross-device watch history (`Continue watching` + `Up next` episode prompt).
- Local SRT/WebVTT/ASS/SSA captions, rooted sidecar subtitle auto-discovery with
  Chinese charset decoding, online OpenSubtitles search, live subtitle timing sync
  (`±0.1s` / `±0.5s`) and Subtitle Style Studio, audio-track selection with
  channel-layout labels, and embedded text subtitles.
- Tabbed Settings for Storage & downloads, API keys & metadata (`TMDB`, `OMDb`,
  `OpenSubtitles`), Torrent indexers, and Playback & automation.
- A single Go binary with locally embedded UI assets; no CDN or frontend build
  server is needed at runtime.
- Readiness/liveness probes, container health checks, and low-disk-space warnings.

Only download and share content you have permission to use.

BitTorrent v1, v2-only (BEP 52), and hybrid torrents are supported, including
`btih` and `btmh` magnet links. V2-only transfers keep their full 64-character
SHA-256 ID across metadata discovery and restarts; v1 IDs use 40 characters.
The pinned v2-capable engine includes local correctness fixes; see
[`third_party/README.md`](third_party/README.md). No external engine service,
old-engine fallback, or development-state migration is required.
Malformed or excessively nested torrent metadata is rejected.

If separate v1 and v2 magnets resolve to the same hybrid torrent, they are
consolidated without deleting files. Active file selections and upload totals
are preserved, and either full identity can control the surviving transfer.
Peer metadata is validated before enabling data transfer or saving it.

## Run from source

Install the Go version specified in `go.mod` or newer:

```sh
go build -trimpath -o cloud-torrent ./cmd/cloud-torrent
./cloud-torrent --host 127.0.0.1 --port 3000
```

Open <http://127.0.0.1:3000>. New installations use three independent sibling
directories: `config/`, `downloads/`, and `media/`. The default configuration file
is `config/cloud-torrent.json`; download/media defaults are siblings of its
configuration directory. Paths are resolved once at startup and saved/exposed as
absolute paths, so subsequent restarts do not reinterpret saved storage paths.
Configuration, download and media roots cannot contain one another, including
through symlink aliases. Settings shows the read-only configuration directory,
the download directory and named media locations.

For example:
```sh
./cloud-torrent --config-path /data/cloud-torrent/config/cloud-torrent.json \
  --download-directory /data/cloud-torrent/downloads \
  --media-directory /data/cloud-torrent/media
```
The initial download/media flags (or `DOWNLOAD_DIRECTORY` / `MEDIA_DIRECTORY`)
apply to new configurations; saved settings take precedence. Configure named media
locations and an explicit default import location in Settings. All persistent
application data belongs in the configuration directory: settings, catalog
snapshots, library/review/import records, previews, and torrent session state.
Torrent metadata, selections, queue order and transfer counters are stored in
`config/state/state.json`; piece-verification databases live under
`config/state/pieces/<download-root-id>/`. Verification caches are isolated by
download root so changing a path cannot trust another directory's files.
The state path is derived from `--config-path`, not an additional user setting.
Back up the configuration directory separately from downloaded and stored media.
Remove managed torrents before changing download directories. A download path
change never loads an unrelated session from that directory; saved tasks are
bound to their original download root and startup rejects mismatched paths.

Keep the configuration directory writable: there is no persistent-state fallback
to Downloads, the working directory or the user's cache. Temporary deletion
quarantine remains in `.cloud-torrent/deleting` on each content volume for atomic
renames, and large temporary playback/transcoding caches remain temporary rather
than becoming configuration backups.

For a legacy installation, stop the server and move its settings, catalog
snapshots, `media-library.json` and `media-previews/` into the configuration
directory. Keep actual media and downloads outside it. If moving a media root,
preserve its internal paths and timestamps, update `MediaDirectories` and
`DefaultMediaDirectory`, and update the matching `downloadDirectory`,
`sourceDirectory` and archive `directory` references in `media-library.json`.
Do not regenerate item IDs or discard review decisions/previews. Existing
relative settings normalize to the original working directory before being saved
as absolute paths. Startup reports a legacy root-level configuration rather than
silently replacing it. Changing a path in Settings never moves files.

Production frontend assets are checked in, so running unmodified source requires
only Go. After changing the frontend, use Node.js 22.12+ (or 24 LTS) and run
`npm ci && npm run build` before rebuilding the Go binary. `npm run build` first
checks strict TypeScript and then packages React, Video.js, styles, and local
assets into `web/assets`; neither Node.js nor a CDN is needed at runtime.
Video.js uses its official local prebuilt runtime with npm-provided TypeScript
definitions; it is not reparsed into the React bundle.
The embedded server gzip-compresses text assets once per file, sharing the cached
result across requests. Content-hashed scripts, styles and fonts use immutable
one-year caching. HTML and stable-name assets such as Video.js revalidate with
ETags, so repeat visits avoid retransmitting unchanged files while deployments
still load the current entry point. Compression negotiation and representation-
specific ETags preserve HEAD and byte-range behavior. API responses and downloaded
media are not covered by this static-asset cache.

For frontend development, start the Go server on port 3000 and run `npm run dev`.
Vite serves the interface and proxies API, download, and media requests to Go.
Application source lives in `web/src`, static inputs in `web/public`, and
`web/index.html` is the Vite entry. Edit those sources, not generated `web/assets`.
The shell and dynamic lists/details render through React; typed controllers retain
the existing request sequencing and polling. Native select enhancement and
Video.js are explicit imperative integration boundaries; React never owns the
video node that Video.js replaces. Language strings are translated while rendering,
not by rewriting React's text nodes after the fact.

Routine state polling does not re-render cached Files pages. Videos compares
visible row data before committing its list and skips unchanged preview responses.
Transfer file rows are memoized by their displayed values and action state, so
progress polling or selecting one file does not re-render every unchanged row.
Readiness changes, errors, selections, metadata updates and explicit refreshes
still update the appropriate UI.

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
  -v cloud-torrent-media:/media \
  cloud-torrent
```

The image includes FFmpeg, ffprobe, fonts, and CA certificates, and runs as a
non-root user. Named volumes are the simplest option. For host bind mounts,
make `/downloads`, `/config` and `/media` writable by the image's user. Keep all three volumes
across container updates (the image uses UID/GID `10001:10001`). The published
container targets are Linux amd64 and arm64.
Older installations using `/config/media` must relocate that media to `/media`
while stopped and update the persisted root references as described above.
Multi-platform builds inherit BuildKit's target OS and architecture, so each
image contains a native executable rather than a binary for the build host.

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
For manual publishing, the credential used by `docker login ghcr.io` must have
`write:packages` access. The workflow's token permissions do not grant package
access to a local GitHub login.

## Transfer controls

Paste a magnet link, `ed2k://` link (including multi-line eD2K batches), direct
HTTP/HTTPS download URL, or `.torrent` URL, choose files, or drop multiple `.torrent`
files anywhere in the browser window; pasting a `magnet:?` or `ed2k://` link anywhere outside
an editable field in **Files & downloads** also adds it directly. `/api/url`
inspects remote HTTP(S) targets (`.torrent` magic/bencode vs direct file response)
and returns `X-Transfer-Protocol: bittorrent|http`, while `/api/ed2k` and `/api/http`
accept explicit eD2K (file, `ed2k://|server|...`, and `ed2k://|serverlist|...`) and
direct HTTP/HTTPS downloads. Direct HTTP transfers complete without seeding. New transfers follow the automatic-start
setting; Quick Add shows **Add torrent** (or **Choose files** when **Choose files first** is enabled).
Enable **Choose files first**, or use **Choose files** on a search result, to
fetch metadata without downloading file data. The transfer expands automatically
when its file list is ready; select the files inline and start them together.
The review toolbar stays visible in long lists with confirmation and cancellation
controls, the selected file count and total size. Confirmation temporarily locks
the choices; a failed request keeps the selection for retry.
Removing a review entry cancels it. Expanded transfer-file lists keep their rows
visible during background refreshes; loading text is only shown for the initial
load, not every poll.
You can prepare the next link while an add is pending; completing the earlier
request does not clear newer input. A successful file upload clears previous
inline upload errors.
Unavailable playback actions remain disabled until downloading and verification
finish across **Files & downloads**.

On phones, the main navigation stays at the bottom while you browse long lists.
Switching views starts at the top without clearing filters or loaded results.
Dismissible notifications remain visible without moving the list; errors are
visually distinct from successful operations. Settings opens with keyboard focus
in a standalone configuration page (`?view=settings`). Saving stays on that page;
Back or Discard changes returns to your previous browsing position.

Settings include download and upload caps in **KiB/s**; `0` means unlimited.
**Active downloads** limits simultaneous piece downloads; `0` preserves the
unlimited behavior. Metadata retrieval does not occupy a slot, completed
selections release their slot immediately, and queued transfers start in order
as slots become available. Pausing and resuming a transfer moves it to the end
of the queue. Resume all skips transfers still awaiting file review.
Filtering shows the visible count and explicitly warns that **Resume all** and
**Pause all** also affect unfinished downloads hidden by the text filter.
**Files & downloads** defaults to the unified **All** scope, while **Downloading**,
**Completed**, **Seeding**, and **Incomplete** scope pills filter the root workspace
in place without switching tabs; configured seeding continues in the background.
Bulk pause/resume leaves completed torrents alone.
Status labels and markers distinguish paused, waiting, verifying and failed
transfers from completed ones; receiving 100% is not itself a completion marker.

**Retain completed torrent records** controls automatic record retention in hours.
When seeding is disabled and retention is `0` (the default), verified download
tasks finish automatically after media-library reconciliation while keeping all
downloaded files directly in **Files & downloads**. Setting retention above `0`
retains completed records for that duration (or bounds how long **Keep seeding
completed torrents** seeds before removing the task record).
Cancelling an unfinished download that has already written files offers two
explicit choices: **Cancel & delete files** (`purge:<hash>`, deleting only
unshared torrent files while preserving completed sibling files) or **Keep
incomplete files** (`delete:<hash>`, retaining partial files tagged **Incomplete**
and persisted in `config/state/state.json` for cleanup under the **Incomplete** scope).

Incoming-port and encryption options are under **Advanced connection settings**.
The rate limits apply to BitTorrent traffic, not browser downloads or media
playback. Existing configurations without limits remain unlimited. The API stores
limits as bytes per second in `DownloadRateLimit` and `UploadRateLimit`.
Bandwidth, queue, and retention changes keep existing peers connected. The token
buckets allow a 1 MiB protocol burst; already-reserved requests can retain their
previous delay briefly after a change. The corresponding JSON settings are
`MaxActiveDownloads` and `CompletedRetentionHours`.

Settings keep **Save settings** and **Discard changes** within reach in a sticky
action bar above mobile navigation. An inline indicator shows unsaved changes,
saving, or saved state. If you edit settings while a save is pending, the page
stays open with those newer edits unsaved. Save again to apply them.
Language changes cannot discard a draft or interrupt an in-flight save, even
after navigating away; resolve the draft in Settings before switching language.
Native checkboxes and custom switches share the same visible keyboard-focus ring.

Pause all and Resume all operate on the current transfer list and preserve
individual-file selections. Transfer details distinguish waiting for peers,
metadata retrieval, file review, queued, downloading, verification, seeding,
paused, completed, and completed selections. ETA refers to the selected remaining
data and is unavailable until there is a useful download-rate sample.
Completion and playback readiness require verified pieces, not just received
bytes or a rounded progress percentage. Transfer-file API responses expose this
as `Ready`; the `checking` status means received data is still being verified.
Lightweight transfer summaries expose `Ready` and `SelectedReady` so the library
can refresh when verification finishes, including while a transfer is paused.
Uploaded totals are checkpointed with torrent state and survive clean restarts;
an abrupt crash can lose increments since the last checkpoint. Rates use
one-second-or-longer network-counter samples, not changes caused by disk
verification.

## Media library and unified Files & downloads

The top-level navigation follows the media lifecycle in four tabs: **Movies & TV**,
**Search torrents**, **Files & downloads**, and **Media library**. Movies & TV
discovers current movie and TV releases and is the first destination; the default
landing view (`/` or legacy `?view=overview`) opens **Files & downloads**.
**Files & downloads** displays an active-transfer badge count and unifies active
downloads, completed folders/files, seeding items, and cancelled incomplete
leftovers into one folder/file tree with **All**, **Downloading**, **Completed**,
**Seeding**, and **Incomplete** scope pills—eliminating split-tab switching.
Downloading and seeding torrents fuse directly onto their top-level folder or
file row with live status, progress, and inline child controls (while metadata/review
entries render as virtual rows until files exist on disk).
Media library shows only stored media in a full-width **Movies / TV Series / Music** gallery.

On phones, navigation labels shorten to **Discover**, **Search**, **Files**,
and **Library**; accessible names and page titles retain the full names.
Existing `?view=overview`, `?view=media`, `?view=library&path=...`, and `?view=movies`
links all work (`?view=overview` normalizes to `?view=library`). Browser history
preserves the selected destination and folder path.

### Download and import contract

This is the shared contract for UI actions, APIs and background workers.
Downloading a file, identifying a title and importing it are separate operations.
Extensions and technical labels identify candidates, not proof of a real film;
review the contents and the complete naming plan before confirming an import.

| Stage | Required behavior |
| --- | --- |
| Store and select | Configuration, Downloads and media roots are separate absolute, non-overlapping directories, including after resolving symlinks. Catalog title/episode IDs protect against accidental duplicate acquisitions; another version requires an explicit choice. Repeated seeds are deduplicated by torrent identity. Review/file selection and pause/resume preserve the user's selected files. |
| Download | Download any valid selected torrent files into the absolute download root, preserving original names and hierarchy. Movie/TV eligibility never deletes or filters unrelated download contents. Reject invalid metadata paths before storage side effects. Queueing, pausing, selection and task retention do not organize files. |
| Verify | Torrent files are ready only when their required pieces are verified. Selected-task completion and whole-torrent completion are distinct; received bytes or a displayed 100% are not verification. Verified-complete files flush and release cached handles/mappings inside storage without dropping active readers; when seeding and explicit record retention are disabled, verified download tasks automatically finish once reconciled while keeping downloaded files in **Files & downloads** (seeding reopens files as needed when enabled). Independently copied files first need unchanged size and modification time across discovery observations; initial discovery alone does not mark them ready. |
| Inspect | **Files & downloads** shows all download files alongside active transfers. Completed media can be inspected independently of unfinished siblings, while unfinished media stays out of inspection/gallery responses. With media tooling available, videos receive twelve previews and audio has no video previews. Inspection, preview generation, playback and subtitle loading never import or rename files. |
| Identify | Movies require a confirmed title and four-digit year; TV requires a meaningful show title and season/episode, including Season 00. Catalog/release identity can propose batch candidates, but generic season/download folder names are not show titles. Unknown selected films/episodes need explicit metadata confirmation. Clips, samples, trailers and extras are excluded. Music imports are explicit, audio-only and separate. |
| Plan and confirm | File, containing-folder and top-level-download-folder scopes select only eligible media, never blindly move all contents. The read-only preview shows exact destinations, matching subtitles and exclusions. Confirmation binds category, scope, source identities and destination; changes require a fresh preview. Legacy explicit Keep requests retain their scope semantics but use this same canonical planner, reject missing identity and internally confirm its freshly computed token. Background scans and undecided/kept flags alone cannot start a move. |
| Publish and clean | Persist reservations first. Publish complete media and matching subtitles without overwriting existing targets; retain source media until every selected batch file is durably published. A batch can share one subtitle destination for the same source. Keep source subtitle copies while another download media file uses them. Release associated completed torrent ownership before removing source media; do not interrupt unfinished selected transfers to reclaim their files. Prune only empty source directories. Errors retain recoverable state, stay visible and retry from the existing reservation. |
| Manage stored media | New imports use canonical `Movies`, `TV` or `Music` paths. The media library contains stored media, grouped by movie/show/album. IDs, metadata and previews survive import. Remove missing records only after a successful accessible scan. Changing settings, scanning or upgrading must not silently rename/reorganize existing independent library files. |
| Remove | Stopping seeding (`delete:<hash>`) keeps completed files. Cancelling an unfinished transfer offers **Cancel & delete files** (`purge:<hash>`, deleting only unshared files) or **Keep incomplete files** (`delete:<hash>`, tagging leftovers **Incomplete**). Saving to a device copies content. File and whole-folder deletion are separate, explicitly confirmed destructive actions; folder deletion includes non-media. Deleting one stored media file preserves sibling files and shared subtitle dependencies. |

```text
Download -> verified file -> inspect/identify -> read-only naming plan
         -> explicit confirmation -> durable reservation -> publication
         -> safe source cleanup -> stored library item
```

Excluded files remain in Downloads unchanged. Existing independently placed
library content remains usable; this contract is not an automatic data migration.

### Inspect, organize and import from File manager

Settings stores `MediaDirectories` as an array of `{ "Name": "...", "Path": "..." }`
objects and `DefaultMediaDirectory` as the destination path. Locations cannot
overlap each other or the download directory, including through symlink aliases.
All configured locations appear in one media library, with an optional location
filter. Removing a location stops showing/scanning it without deleting its files;
changing the default affects new imports, not existing media. Configure a default
location before importing; an empty location list leaves media in downloads.
Configure library folders to enable explicit imports. Legacy decision APIs remain
compatible, but the interface no longer uses Keep/review decisions as library views.

Audio and video are reviewed in place in the download directory. Completion,
preview generation and playback never move files. Click completed media in **File
manager** to inspect it, or choose **Inspect media** from its action menu.
Only the selected file's inspection page shows **Organize & import**; the file
list does not repeat import prompts on every file and folder.
Edit the suggested metadata, choose the selected file, its containing folder, or
the whole download folder, then **Preview destination names**. Only **Confirm
import** requests the move. Editing a field invalidates the preview; a changed
source, subtitle, destination or reservation requires a fresh preview.
Media library excludes staged downloads, including completed ones, and has no
import or Keep controls. Select a stored card for full-page playback/details;
**Back to media library** returns to the gallery.
Downloading files and files still being checked stay out of the media library
until they are complete and verified; manage their progress in **Downloads**.
A successful background scan automatically removes records and generated previews
for files that no longer exist. Unavailable locations and failed scans retain their
records and show a warning instead. On desktop, the gallery fills the available
screen height and scrolls without a sidebar. Mobile uses a responsive card grid.
The header stays focused on navigation, with no separate
status row or page footer.
Version, connection, resource usage and runtime details are available from the
**Server status** popover opened by the **Status** indicator in the top-right header actions,
while the top-left brand always returns to the default home view.
Its values continue updating while open, and Escape or a
click outside closes it without interrupting work.
During playback, the player floats at the top of the detail view and fits its
available height, keeping the picture and controls visible while details scroll
underneath. Desktop leaves an action strip below it and accounts for the player
when scrolling to controls. On mobile it sticks below the header; closing returns to previews.
If an import or deletion is already using a nested folder, inspection explains
the conflict and import stays unavailable until that operation finishes.
Use **Search media** to filter filenames and original or displayed titles within
the current view and location. Search runs locally, survives background refreshes,
and can be cleared without changing the location. Opening an exact item from
File manager or Movies & TV clears the search so the requested media stays visible.
Completed downloads awaiting a decision do not remain in Downloads as pending
imports. Only requested, unfinished imports show **Waiting for library**.

File inspection groups a **top-level download folder**, or a standalone file.
Selecting a folder shows its audio/video members, including subfolders. Select a member to play
it or view its previews; **Delete selected file** removes that member without deleting
the other media. Stored gallery groups correspond to a movie, show or music album,
not the entire `Movies`, `TV` or `Music` directory. Name search retains matching
groups. The selected-media header keeps playback directly available. One
**Media actions** menu contains scoped deletion choices, each requiring a separate
inline confirmation; reopening a choice never confirms deletion. Folder members
are selection-only and larger lists start collapsed. File/storage explanations
and film metadata expand on demand; unavailable-file and import errors stay visible.

Organized imports use these naming rules (known technical labels are retained;
release-group suffixes are omitted):

```text
Movies/The Matrix (1999)/The.Matrix.1999.1080p.BluRay.x264.mkv
TV/Breaking Bad/Season 05/Breaking.Bad.S05E14.1080p.WEB-DL.DD5.1.H.264.mkv
Music/Artist/Album/Disc 01/02 - Song.flac
```

Video filenames consistently use dots. Movies require a four-digit year; TV
uses `SxxExx`, including Season 00 specials. Missing required metadata must be
entered, not guessed. A bare episode code can use a meaningful show folder, but
`Season 01`, `TV`, `Downloads` or a generic bundle cannot stand in for the show name.
Movie part numbers and multi-episode identifiers survive
renaming. Matching subtitles receive the same new stem, preserving language and
forced/default suffixes. Shared source subtitles stay in Downloads while another
media file still uses them; one batch can share a single destination subtitle
when the source is identical. Existing stored files are not automatically renamed.
Movie/TV imports move only identified feature films or episodes, plus matching
subtitles. Clips, samples, trailers, featurettes and audio stay in Downloads;
the naming preview lists excluded media and its reasons. Batch siblings require
valid catalog metadata or a recognizable release filename (movie title, year and
technical label, or TV title and `SxxExx`); a video extension, parent folder year
or inherited organization fields alone are not identification. For an unidentified
selected film/episode, inspect it and explicitly confirm its title and year or
season/episode in the naming preview. Known extras cannot bypass this rule by
entering a movie year. Legacy import endpoints enforce the same eligibility.
Music uses embedded tags when available and editable artist/album/track fields.
Import music explicitly; it is never swept into a movie/TV import.
Batch music imports use the selected artist/album and sibling filenames/track
prefixes; check every destination in the preview.

Only eligible audio/video and matching subtitle sidecars move. Documents, images, archives,
unrelated subtitles, hidden files and symlinks remain untouched in downloads.
Only empty source folders are removed. Media directly in the download root is
moved without taking unrelated root files. Existing destination files, including
subtitles and pending reservations, cause an explicit conflict, never an overwrite.
Distinct TV episodes or tracks can share their canonical title/album directory.

On Linux, same-filesystem imports use hard links; other filesystems/platforms
use a complete, synced copy published without replacing existing files.
Interrupted copies retry from persisted reservations and validate existing
destination content before reuse. Only after every selected media file in the
group is durably published are source files removed and associated completed
torrents stopped, including seeding. Incomplete selected media blocks import,
including eligible siblings in a batch; an unfinished selected torrent sharing
the source also blocks moving it. Unfinished siblings do not hide completed
files from inspection.
Failures retain sources, show an import error and retry after a minute.
Metadata, item IDs and all twelve previews survive the move. Import progress and
failures remain explicit; submitting an import is not the same as completing it.
**Save to device** downloads a copy to the browser, not another torrent task.
**Remove download task** retains files; **Delete files** removes them.
**Delete entire folder** explicitly deletes that folder and all its contents,
including images and documents; its separate confirmation states the scope.
**Delete selected file** targets only the selected media and applicable stored
sidecars, preserving sibling media. Both operations preserve other folders and
locations. Pending import/deletion reservations cannot be bypassed.
The grouped API uses `grouped=1` and explicit `scope=group` / `scope=file` for
mutations; older API clients retain their existing scopes and explicit intent,
but all new imports now use the canonical planner rather than preserving old
destination folder/file names. Unidentified legacy requests require the naming
preview workflow.

On upgrade from automatic importing, recorded automatic archives are restored
to their original download paths before discovery or new imports run. A private
`media-library.before-keep-import.json` backup and durable restoration checkpoints
protect restart recovery. Conflicting original files are never overwritten.
Restored media keeps its IDs and metadata and returns to File manager inspection,
requiring a new explicit import. Existing independently configured library files are not
moved by this migration.

The media library uses a stable newest-added-first order. Videos added together are sorted
by filename (case-insensitive), then by their persistent ID. Readiness, preview
generation and metadata updates do not reorder the gallery.
Within a folder, the main feature opens ahead of nested extras.
Removing the selected video selects its next surviving neighbor, or the previous
one at the end, rather than jumping back to the first video.
List artwork prefers the linked movie/series poster and falls back to the first
available preview image if no poster exists or it fails to load. Artwork is
lazy-loaded in a fixed-size area, so scrolling and image loads do not move rows.

Category filters update their selected state immediately while loading. Failed
switches restore the last loaded view and provide **Retry** without discarding
its videos. Preview-list failures keep existing images and show an inline retry;
unavailable thumbnails can be opened to retry in the enlarged viewer.
Import, preview retry and delete requests time out after 60 seconds instead of
locking the screen indefinitely. The UI refreshes server state before enabling
another mutation; failed reconciliation offers **Retry**, never an automatic
repeat of the original action.

In the media library and file inspection, **Play** replaces the preview grid in the detail view,
leaving the title and file actions available. **Previews** or
closing the player restores the same images. Selecting another video, changing
filters, or leaving the media library stops playback so it cannot refer to a different
review item. Mobile uses the same flow in a single column.
The player's **?** button or `?` key reveals keyboard help inside the player,
including in fullscreen via the key. Shortcuts only apply while focus is inside
the player: Space/K plays or pauses, left/right arrows seek by a duration-aware
step and up/down adjust volume. The normal step is 0.5% of the full length,
rounded to the nearest five seconds and bounded to 5–60 seconds. J/L and the
skip buttons use twice that step (10–120 seconds); a two-hour movie uses 35/70
seconds. Buttons and keyboard help display the actual step. Unknown lengths
use 5/10 seconds until duration is available; compatible playback uses the
original file length, not the growing converted portion. The timeline's
keyboard arrows use the same normal step; clicking/dragging stays precise.
M toggles mute, 0–9 jumps by percentage, and F toggles
fullscreen. Escape dismisses help/menus before exiting fullscreen or closing the
player; focused controls retain their own keyboard behavior.

File manager defaults to an expandable directory tree. Click a folder to expand or
collapse it in place; parents and siblings remain available for management.
For a focused view, choose **Open folder** from its menu, then use the path
breadcrumbs, **Up**, or browser back/forward to return.
Click ready video/audio files to play, or other files for details
and an explicit download action; supported images preview in the detail panel.
Each row's **More** (`⋯`) button opens a floating menu containing details,
download (ZIP for folders), and deletion without resizing the row. Click outside
or press Escape to dismiss it. **Select** enables multi-item deletion of loaded
items across expanded branches; selecting a parent includes its contents without
issuing duplicate deletions for selected descendants. A failed
batch retains failed/unprocessed selections so retry never repeats successful
deletions. The confirmation names single items or the selected item count, warns
that deletion is permanent, and keeps errors and retry controls beside the action.
Cancel restores focus; successful single-item deletion focuses a nearby item.
After single, batch, or video deletion, an actually empty parent folder gets a
separate **Delete empty folder?** confirmation. Keeping it is the default.
Hidden files and subfolders count as contents; the download root is never offered.
The follow-up uses non-recursive deletion and refuses folders that gain contents
or become busy before confirmation; it never removes another transfer or
automatically walks up the ancestor folders.
Successful delete responses retain their 204/202 status and may include
`X-Cloud-Torrent-Empty-Parent` with a percent-encoded relative folder path.
`DELETE /download/<path>?emptyOnly=1` performs the separately confirmed,
non-recursive cleanup and returns 409 if the folder is nonempty or in use.
Folder and file-type icons distinguish folders, videos, audio, images, documents,
archives, subtitles, and torrent files.
The compact file-explorer list aligns name, modification date, kind, and size on
wide screens, and collapses to filename and secondary metadata in narrow panes.
Hover uses only a subtle row background, without borders, icon scaling, or color
flashes; keyboard focus remains visible. Long names are truncated in the list
and shown in full in file details.

Folders load lazily in bounded pages instead of walking the whole download tree
every two seconds. The library toolbar stays within reach as you scroll, on
desktop and mobile. Search is performed by the server across names in the
current directory, including items not yet loaded, but not recursively inside
subfolders. Sort naturally by name (Episode 2 before Episode 10),
newest, or largest, and load more when needed. Direct links and browser
back/forward navigation restore the view and folder. Completed download
selections refresh the listing automatically. While Files is visible, loaded
pages with unready entries also revalidate at most once every five seconds,
without cancelling a slow scan, so individual files can become playable before
the whole torrent completes. Use **Refresh** for changes made
outside the app. Refreshing or deleting retains expanded branches and the pages
you have already loaded; failed refreshes keep the previous rows available.
**Load more** moves keyboard focus to the newly loaded items, with pagination
errors and retries beside that action. Play and download actions become
available only after verification finishes. Leaving the library cancels pending
scans and preserves loaded rows; unused folder caches are bounded.
On phones, playback temporarily replaces browsing; closing it restores the list.
On desktop, playback and browsing remain visible side by side.

`GET /api/library` accepts `path`, `q`, `sort`, `limit` (1-200), optional root
`status` (`completed` or `incomplete`), and an opaque
`cursor`. Responses include `items`, `total`, `nextCursor`, and (at the download
root) `summary` (`{ completed, incomplete }`). Cursors apply
only to the original folder, filter, and sort order. Enumeration uses bounded
memory and does not recursively scan child folders; directory sizes are not
recursive totals. Filesystem changes between pages can change the listing, so
refresh starts a new traversal.
`POST /api/torrent` supports `start:<hash>`, `stop:<hash>`, `delete:<hash>`
(remove task and retain files, recording unfinished selections in `incompleteFiles`),
and `purge:<hash>` (cancel/remove task and delete only files not shared with
another managed torrent, cleaning empty parent folders within the download root).
`POST /api/torrents?unfinished=1` applies `start`/`stop` only to unfinished
transfers. Omitting this option retains the existing all-torrent API behavior.

## Playback

Select **Play** on a completed media file to start it in the inline player.
Playlists contain ready media loaded in the same folder, in the current sort
order, so finishing a video does not jump into an unrelated folder. If browser
autoplay policy blocks playback, use the player's play control.
Dropdowns, file action menus, and player menus size to their text rather than
the trigger width or a fixed wide panel. Long labels wrap within the visible
viewport. Menus automatically choose the available side of their control,
stay inside screen edges, and reposition on scrolling, resizing, fullscreen,
and visual-viewport changes such as zoom or an on-screen keyboard.
Speed and caption menus open on click, not hover, and remain open while moving
the pointer to a choice. They adapt to the available viewport, including compact
audio playback and fullscreen. Audio tracks, embedded subtitles,
**Add subtitles** (SRT/VTT), **Compatibility** for missing picture or sound, and
the original-file download are direct buttons in the playback control bar,
without an intermediate settings menu. Unavailable track choices are hidden.
The single subtitle chooser includes both embedded tracks and uploaded files.
Supported embedded text tracks are extracted separately as WebVTT, then rendered
by the browser just like local SRT/VTT captions. Selecting, changing or disabling
subtitles never starts video/audio conversion, changes the source, or resets the
playback position. Extracted tracks are reused in the browser for the current
playback session, including after audio changes and HLS fallback.
On narrow players these actions form a second control row; wide players keep
them on one row. Buttons have accessible labels and hover/focus hints, remain
available after playback errors, and work in fullscreen. Single-item playback
does not show unnecessary previous/next controls.
The full-width timeline supports clicks, dragging, touch, and keyboard navigation;
seeking preserves whether playback was paused or playing.
Video.js tries the original file first, preserving quality and avoiding server
CPU use. Common native formats
include MP4/H.264/AAC, WebM/VP8/VP9/Opus, MP3, WAV, FLAC, and Ogg, depending on
your browser and operating system. A file extension alone does not guarantee
that its codecs are supported.
Review playback supplies the original container type even though its item-ID
content URL has no extension, so browser-playable files do not unnecessarily
fall back to conversion.

If native decoding fails, **compatible playback** uses FFmpeg on the server and
Video.js HTTP Streaming (VHS) for HLS in the browser. It can handle common MKV,
AVI, MOV, WMV, MPEG/TS, FLV, and
audio containers and codecs supported by your FFmpeg build. Compatible H.264
video is remuxed instead of re-encoded when possible; other video becomes
H.264, and unsupported audio becomes AAC. Audio-only files are supported too.
You can explicitly request compatible playback when a browser plays video but
cannot decode its audio.

Compatible playback starts as segments become available. **Seeking is available
within the portion converted so far**, not necessarily the entire movie
immediately. Conversion speed depends on server hardware and source complexity.
The timeline is disabled until a nonempty seekable range exists. Short growing
HLS playlists are seekable too, without waiting for a 20-second live window or
trying to seek to an infinite duration.
Unlike live broadcasts, playback does not automatically jump to the conversion
edge, and the seek window never advances past media that is actually ready.
Switching audio tracks prepares a new compatible stream; subtitle changes do not.
Embedded SRT, ASS/SSA, WebVTT, timed-text and plain-text subtitles use a separate
`GET /api/media/subtitles?path=…&stream=…` or `itemId=…` request with the absolute
stream index reported by `/api/media/info`. FFmpeg only extracts/converts the
selected text track, with video/audio disabled; it does not burn subtitles into
the picture or create an HLS job. Extraction shares the two-process inspection
limit, has a one-minute timeout and a 5 MiB output limit, and ends when cancelled.
Uploaded SRT/VTT stays entirely in the browser and does not require FFmpeg.
ASS/SSA-specific styling and effects may be simplified in WebVTT. Bitmap subtitles,
DVD/Blu-ray menus, DRM, and unsupported text formats are not silently converted:
unsupported tracks are labelled and disabled. Use an external player such as VLC
or add an SRT/WebVTT caption file. Older explicit API `subtitle` burn-in requests
retain their compatibility semantics; the web player never sends them.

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
| Left / Right arrow | Back / forward 5 seconds |
| Up / Down arrow | Raise / lower volume by 5%; raising volume unmutes |
| Home / End | Start / end of the currently seekable media |
| 0–9 | Jump to 0%–90% of the duration |
| M | Mute / unmute |
| F | Toggle fullscreen |
| Escape | Exit fullscreen; press again to close the player |

Click the video or Tab into the player to use the shortcuts above. Shortcuts
apply only while focus is in the player;
inputs, editable text, menus, and focused controls retain their normal keyboard
behavior. Browser shortcuts using Ctrl, Alt, or Command are not intercepted.
Seeking stays within available media, including partially converted streams.
Fullscreen availability depends on the browser and device.

## Configuration and access

```text
--title, -t        Instance title (TITLE environment variable)
--port, -p         HTTP port, default 3000 (PORT environment variable)
--host, -h         Listening interface, default all interfaces
--auth, -a         Basic authentication as user:password (AUTH environment variable)
--config-path, -c  JSON configuration file path (CONFIG_PATH environment variable)
--download-directory  Initial download root (DOWNLOAD_DIRECTORY)
--media-directory     Initial media root (MEDIA_DIRECTORY)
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

File manager serves only the download directory; media playback resolves item
IDs against the configured library locations. Hidden files,
symlinks, and filesystem traversal are rejected. Deleting library data also
removes transfers that use those files and closes compatible playback; removing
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

## Movie and TV monitor

**Movies & TV** is an automatically refreshed wall of recent film and television
releases. The Movies view combines YTS's current-year listings with recent movie
releases indexed by Knaben. Knaben release names are matched to exact
title/year results in Cinemeta before they enter the catalog; Cinemeta then
supplies the IMDb-linked introduction, director, principal cast, rating, and
poster. A provider can fail without removing releases supplied by the other
provider. No API key or companion service is required.

The film monitor collects movies from the **current calendar year (UTC)**,
including low-rated and unrated films. There is no minimum-rating filter.
It checks the metadata year and, when available, release date, rejecting older
films and future releases. YTS is scanned newest-year first (up to 40 pages per
refresh); Knaben supplies additional verified releases. The local catalog
accumulates current-year films across refreshes rather than discarding titles
that disappear from recent provider pages. Previous years are excluded even
when serving an older snapshot. Provider coverage and bounded scans mean this
is not a guarantee that every movie released worldwide will be present.

Movies & TV keeps its header to two rows: Movies/TV selection and count, then search
and a **Filters** disclosure. Genre, sorting, source, publication window, runtime,
and the catalog update time appear only when Filters is expanded. Applied filter
counts remain visible when collapsed; reset appears only when a search or filter
is active. Snapshot reloads stay quiet; provider collection shows a compact
status, and failures remain visible without discarding the catalog.

All pages follow one [UI specification](CONTRIBUTING.md#ui-standards), including
shared typography, control states, spacing, colors and motion. English and Chinese
use self-hosted variable fonts; buttons, dropdowns and segmented choices share
14px semibold text, while descriptions remain regular-weight. Font subsets load
only when needed and do not contact third-party font services.

Movies & TV supports combined title/actor/director search, genre, discovery source,
torrent publication window, and runtime filters, plus publication/release-date
or alphabetical sorting. Movies and TV retain separate filter selections.
Compact poster-only cards overlay the title, year, available rating, runtime,
and genre/episode. Scrolling near the end automatically appends another 24
cards from the locally fetched catalog; a keyboard-accessible **Load more**
button remains available. Filtering applies to the entire catalog, not only
cards already rendered.

The **TV Series** view uses EZTV's newest-episode API, groups multiple quality
variants into one season/episode card, and uses Cinemeta for the series name,
episode title, introduction, creator, cast, rating, runtime, and poster. Episodes
include torrents published during the **last 12 calendar months (UTC)**, including
low-rated and unrated shows. The window applies to episode torrent publication,
not the series premiere year, so ongoing older shows are included too.
There is no episode-count or rating cutoff. The collector paginates through the
provider's history and accumulates releases across refreshes, expiring entries
outside the rolling window even when serving a cached snapshot. Large backfills
resume from a persisted page cursor on subsequent refreshes while checking new
releases first; provider availability and metadata coverage can limit completeness.
Metadata requests run in bounded batches rather than flooding the provider.
Episode-specific IDs keep each episode's download choices separate.
The TV wall shows one card per series season, with an available-episode count.
Open a season in the same detail dialog used for movies. Numbered episode buttons
at the top select the episode whose information, download options, and provider
search appear below; the highest available episode number is selected by default.
Season filters match any episode, but the dialog includes every available episode.
Closing the dialog preserves the wall's filters, scroll position, and focus.
Season zero is labeled **Specials**.
Results default to newest torrent publication; the open wall checks
the local snapshot every five minutes. Newly seen items are marked in the
browser.

The verified catalog is stored locally as `media-catalog.json` beside the
configured `cloud-torrent.json`. `--catalog-path` may select a different catalog
file inside the configuration directory; paths outside it, including symlink
escapes, are rejected. Library records and previews remain beside that catalog,
within configuration storage. Unavailable storage or an invalid saved catalog
causes an explicit startup error, never a fallback to another directory.
The snapshot is loaded at startup, remains available when upstream
services are offline, and is atomically refreshed by a background job at
startup and every 24 hours after a successful collection. `/api/movies` and `/api/series` therefore serve the
local snapshot directly; their `updatedAt` value reports the last successful
refresh for each catalog.

The refresh icon in Movies & TV **checks providers for new releases**, rather
than only rereading the snapshot. Movies and TV run concurrently within a shared
ten-minute deadline, using the existing per-provider limits. Work is owned by
the server, so navigating away or closing the requesting browser does not
cancel it. Repeated requests while queued/running join the existing job; new
manual jobs have a five-minute cooldown to protect provider quotas.

Provider or snapshot-save failures automatically retry after 15, then 30, then
60 minutes, remaining at one hour until recovery. Successful collection restores
the daily cadence. A successful side can update while the other retains its
previous snapshot. Unsaved in-memory catalog changes are retried even if
providers subsequently go offline. Pending changes cannot survive a crash on
an unwritable volume, but the previous atomic snapshot remains intact and a
restart collects again.

`GET /api/catalog/refresh` returns collection availability, queued/running state,
start/finish times, outcome, and next automatic/manual check times.
`POST /api/catalog/refresh` queues or joins a check and returns HTTP 202.
It uses normal authentication and same-origin mutation protection. HTTP 429
includes `Retry-After`; HTTP 503 means no collector is available. Progress and
queued requests are process-local, not a persistent general-purpose job queue.
Diagnostics exports include this same sanitized status. Cold reads no longer
start competing movie collectors while a collection is already in progress.

Movies & TV monitors active jobs every five seconds and idle status every thirty
seconds while visible, pausing when hidden or offscreen. Completion refreshes
the visible feed, invalidates the other feed for its next visit, and drops stale
download-option caches when a feed's update timestamp changes. Filters and loaded
card counts are preserved; open season dialogs pick up new episodes without
changing the selected episode. Ambiguous POST failures are reconciled with GET
status checks, never automatically replayed.

Catalog list responses and downloads are intentionally separated. YTS, Knaben,
and EZTV establish that a title or episode has active releases; up to eight
ranked, validated magnet or torrent options per item are retained in the local
snapshot but omitted from `/api/movies` and `/api/series`. Clicking a poster
opens an accessible **details dialog** with the full introduction, credits,
and lazily loaded download choices. A release can be downloaded directly or
opened in file-review mode. Canceling its review or removing its transfer
re-enables that release's download choices without reloading Movies & TV; unrelated
identified transfers remain marked **Added**.
**Search all providers** remains available even if
direct options fail and opens Search with the verified title, year, or
exact `SxxExx` episode when broader or fresher choices are needed.
Escape, the close button, or clicking the backdrop dismisses the dialog and
returns to the same card and scroll position.

Slow wall covers pause while title details are open so they cannot block the
selected cover or download choices. Covers use Cinemeta's image service, with
an automatic exact-IMDb fallback to the original YTS movie cover or
[TVmaze](https://www.tvmaze.com) TV cover when that service is unavailable.
TVmaze's API data is provided under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).
Provider failures remain recoverable through **Retry covers**; no extra API key
or setting is required.

The header's **English / 中文** selector switches the interface, including
navigation, settings, file actions, discovery filters, accessibility labels,
and player controls. The preference is saved in this browser; without a saved
choice, Chinese browser locales use Simplified Chinese. Switching reloads the
current page, preserving its route but stopping playback. Save or discard pending
settings changes before switching. File names, torrent release names, identifiers,
and original provider search queries are never translated.

In Chinese mode, visible catalog cards and Library reviews load Chinese titles,
introductions, and credits through `/api/catalog/metadata`. With a server-side
`TMDB_API_KEY`, TMDB is the primary source (`zh-CN`), matched by exact IMDb ID
and verified again against the returned external IDs. Missing fields are
supplemented from Wikidata and Bangumi without replacing available TMDB fields.
Bangumi is only queried through the IMDb-verified work's Wikidata **P5732**
subject ID, and only video subjects are accepted; title-only guesses and
unverified cross-season matches are never used. Chinese Wikipedia introductions
are used only through verified sitelinks. All contributing sources are credited
in the details, with provider credits also available in Settings.
Requests are bounded and shared across episodes of the same show. Chinese
display fields do not replace the canonical catalog or acquisition metadata;
search matches available Chinese fields and their original titles and credits.
Missing Chinese fields retain their original text, and missing coverage or
provider failures are shown explicitly, with retry for failures. Without a TMDB
key, the public Wikidata/Bangumi/Wikipedia/Douban exact-IMDb path remains available,
though third-party coverage cannot be guaranteed for every new release.
The private `chinese-metadata.json` cache lives beside `media-catalog.json`.
Entries refresh after seven days; previously successful Chinese data remains
available during an outage, with a visible cached-data notice. Negative lookups
are cached, but complete provider failures are not. Partial successful results
are retained with an explicit warning and refreshed after five minutes.
Enabling TMDB rechecks existing public-source cache entries.

Opening or selecting a TV episode requests `scope=episode` lazily. TMDB season
and episode numbers must match the catalog exactly, including season-zero specials.
Chinese episode titles and synopses have separate per-episode caches; the show
identity lookup remains shared. The details label an episode synopsis **Episode
introduction**; a show-level fallback remains clearly labeled **Series
introduction**. Original episode titles, download IDs, and `SxxExx` searches
remain intact when translations are missing or a provider fails.

Apply for a TMDB developer API key in your TMDB account settings, then set
`TMDB_API_KEY` in the **server process environment** and restart the service.
For systemd, use a private environment file referenced by a service override
(`EnvironmentFile=/absolute/path/to/private.env`), not a frontend setting or
committed configuration. The file contains `TMDB_API_KEY=your-key` and should
be readable only by its owner. Keys are never returned to the browser or saved
in metadata caches. Outbound HTTPS to `api.themoviedb.org`, `www.wikidata.org`,
`api.bgm.tv`, and `zh.wikipedia.org` must be available for their respective sources.
No credentials or network bypasses are bundled.

This product uses the TMDB API but is not endorsed or certified by TMDB.
The unmodified logo in `web/public/tmdb-logo.svg` is from TMDB's
[official logos page](https://www.themoviedb.org/about/logos-attribution);
TMDB data and branding remain subject to its attribution and usage terms.

Catalog downloads are recorded as durable acquisitions so their verified
metadata remains associated with the downloaded media. Catalog marks titles as
**Downloading** or **Already in library** and opens the existing transfer or video
by default (including kept videos). In the title's **Download options**, choose
**Download another version** explicitly to acquire a different release; the choice
also follows **Search all providers** and **Choose files**. TV protection is per
episode ID, not per show or season. Movie IDs and episode IDs come from the catalog;
filenames, display names, and unassociated imported videos are never guessed.

`GET /api/acquisitions` returns a non-cacheable `{ "titles": [...] }` status list
with only `catalogId`, `kind`, `state`, and an optional opaque `itemId` or transfer
`infoHash`; it exposes no magnets, source URLs, or filesystem paths. States are
`downloading`, `library`, `deleting`, and `other-directory`. Only verified, existing
owned files get a playable library destination. Other-directory items require
restoring their original directory before opening; another version does not
bypass torrent ownership or deletion safeguards.
`POST /api/acquisitions` checks the title on the server under the same lock as
durable recording and engine addition, so stale pages and concurrent clients
cannot silently add different torrents for the same title. A conflict returns
HTTP 409 with `code: "title_exists"` and the safe `existing` status. The optional
`anotherVersion` field must be a JSON boolean (default `false`, never `null` or a
string). `true` permits another release but does not bypass seed-level deduplication
or pending deletion. Deleted/missing files and abandoned acquisitions without a
retained transfer do not block reacquisition. Title associations survive reloads;
readiness is checked against live transfers and owned files, not cached UI state.

After the selected
video completes and is verified, the server automatically generates exactly
12 evenly spaced WebP preview frames with a bounded background worker. Preview
images appear progressively alongside the title, rating, runtime, and genres.
Introduction, cast, and director are available in the compact **Details**
disclosure. Click any available preview to enlarge it; use previous/next controls,
Left/Right arrows, Home/End, or a horizontal touch swipe to browse available frames.
Escape closes the viewer and restores focus to the thumbnail. New frames arriving
in the background do not change the selected image.
File inspection provides item-ID-based playback, organized import with an explicit
naming preview, and inline two-step **Delete files** actions. Stored library details
provide playback and deletion, not an import workflow. Deletion resolves
paths on the server, removes the selected media and associated owned files, cancels
preview work, and uses the same rooted quarantine cleanup as the file library.
The acquisition store (`media-library.json`) and `media-previews/` cache live
beside `media-catalog.json` and survive service restarts.
Unfinished previews resume after restart even if the torrent record has expired;
failed generation waits for an explicit **Retry** instead of repeatedly running
FFmpeg. Review polling preserves loaded frames and keyboard focus. Deletion
can be cancelled before confirmation and is blocked if another kept title shares
the download folder. Live download verification always takes precedence over
persisted media state.
Re-adding a deleted catalog title creates a fresh review item; failed additions
restore the prior catalog acquisition state.
Acquisitions retain their download directory privately; archived review items
also retain their library location and source identity. After removing a library
location, restore it to access those items; same-named files in another location
are never used instead.
Legacy entries are associated automatically only when a retained torrent confirms
ownership. Otherwise, acquire the catalog title again to establish its directory.
Deleting a staged download through **File manager** leaves its already archived
library copy intact. Missing media records are removed automatically after a
successful scan.

Existing audio/video in configured library locations and the download directory
are enrolled for review without moving them. A background scan runs at startup and once
per minute, and is woken sooner for completed transfers. It skips hidden paths,
symlinks, non-media and special files, and processes directories in bounded batches.
New files enter internal discovery as not ready. Two unchanged size/mtime observations
and live torrent verification are required before the preview worker starts.
Review readiness is separate from download readiness: completed videos remain
playable while their twelve previews are being prepared. Audio is playable but
does not enqueue video previews.

Existing videos use their filenames without guessing film/episode metadata.
**File manager → Inspect media** opens inspection; file rows show
preparing, ready-to-review, preview-failed, or kept status. Kept decisions survive
rescans and restarts. Changed/replaced files receive fresh review IDs and previews,
while missing files and their preview caches are removed from the library records,
without deleting sibling files or subtitles. Cleanup applies to local discoveries
and completed catalog acquisitions, including kept imports. Failed or cancelled
scans and inaccessible or removed locations never trigger cleanup. A file that
returns after its record was removed is enrolled for a fresh review.
Deleting an imported video targets that file alone, preserving sibling files.
Catalog acquisitions still review
their primary video with verified metadata; other videos in packs are discovered
individually without duplicating the primary review.

Transient notifications dismiss automatically after five seconds, or ten seconds
for errors. Hovering, keyboard focus, or a hidden browser tab pauses the countdown.
They can also be dismissed manually; inline errors and persistent health warnings
remain until their underlying condition is resolved.

YTS, Knaben, EZTV, and Cinemeta are public third-party services and can be
unavailable or change independently. The existing provider search remains the
broader fallback. Only download material you are legally allowed to access.

## Built-in search

Discover searches thirty-three public sources directly from the Cloud Torrent server
(plus an optional custom Jackett Torznab aggregate endpoint when `JACKETT_URL`
and `JACKETT_API_KEY` are configured in the server environment):

| Source | Coverage | Result behavior |
| --- | --- | --- |
| Internet Archive | Open collections with torrent files | Paginated |
| Nyaa | Anime and East Asian media | Latest 20 matching RSS results |
| YTS | Movies | Paginated, with separate quality variants |
| Knaben | Broad multi-index search | Paginated, cached and rate-limited |
| Anime Tosho NEW | Anime releases | Paginated |
| SubsPlease | Current subtitled anime releases | Up to five pages with resolution variants |
| YourBittorrent | Broad torrent index | Paginated |
| Bangumi Moe | Chinese and Japanese anime releases | Paginated |
| Academic Torrents | Research datasets, papers, and courses | Locally searched cached catalog |
| FOSS Torrents | Open-source software and operating systems | Locally searched cached catalog |
| Arch Linux | Current official installation images | Locally searched release catalog |
| Torrents CSV | Broad torrent metadata index | Latest matching page |
| Torlock | Broad torrent index | Paginated, cached and rate-limited |
| ACG.RIP | Chinese and Japanese anime releases | Paginated |
| Mikan | Chinese and Japanese anime releases | First 20 matching results; mirror failover |
| AniRena | Anime and related media | First 20 matching results; availability varies by network |
| APIBay | The Pirate Bay metadata API | Up to five locally paginated result pages; availability varies by network |
| BitSearch | Broad torrent index | Paginated, cached, and protected by provider quota headers |
| TorrentDownloads | Broad torrent index | Five pages of ten RSS candidates, individually classified through ordinary detail pages |
| 1337x | Broad torrent index | Best-effort ordinary HTML search |
| LimeTorrents | Broad torrent index | Best-effort ordinary HTML search with provider category labels |
| TorrentGalaxy clone | Broad torrent index | Best effort with mirror failover; not an authenticated successor |
| TheRARBG | Film, TV, games, and general releases | Paginated JSON search with mirror failover |
| EZTV | TV series and episodes | Best-effort ordinary HTML search with category labels |
| RuTor | Film, TV, games, books, and software | Ordinary HTML search with mirror failover |
| Byrutor | PC game releases | Ordinary HTML search + detail torrent links |
| FitGirl Repacks | Game repacks | WordPress RSS search with direct magnets |
| Kiwix | Offline Wikipedia, Stack Exchange, and reference archives | Atom OPDS search with direct `.zim.torrent` links |
| LinuxTracker | Linux and BSD installation images | RSS feed filtered locally and cached |
| DMHY | Chinese anime, comics, games, and music | RSS search with base32/hex magnet normalization and mirror failover |
| Tokyo Toshokan | Japanese anime, music, manga, and drama | RSS search with mirror failover |
| 52BT | Multilingual DHT magnet index | Paginated HTML + detail magnet resolution with mirror failover |
| eD2K Network | Classic movies, TV, books, and archives on eDonkey2000 / eMule servers | Live TCP wire-protocol search returning direct `ed2k://` file links |

No Jackett installation, .NET runtime, API key, provider setup, or companion
container is required. The adapters are independently implemented in Go against
the providers' public JSON, RSS, XML, OPDS, or ordinary HTML interfaces using
publicly documented endpoint patterns; no Jackett source is included. If you
already run a public HTTP(S) Jackett server, set `JACKETT_URL` and `JACKETT_API_KEY`
in the server process environment to expose an additional **Jackett (Torznab)**
provider across all channels.

### Channel presets, provider health weighting, and tracker probing

Search provides six **Server Channel Presets** above the search bar:
**All channels**, **Film & TV**, **Books & Archives**, **Games**, **Anime**,
and **Software & OS**. Selecting a channel automatically selects the curated
high-signal servers for that domain and maps to the matching Torznab category
group where applicable, while keeping manual **Providers** and **Category**
overrides available.

Cloud Torrent continuously tracks each provider's EWMA success rate, latency,
availability status (`healthy`, `degraded`, `down`), and fastest mirror host,
persisting health state in `config/state/provider-health.json`. Background
probing runs automatically after startup and every 30 minutes within the
reserved background provider budget, and **Test servers** (`POST /api/search/probe`,
rate-limited with a 20-second cooldown) runs a live cache-bypassing probe on
demand. In the **Providers** chooser, each server displays its live status,
composite `0–100` weight (`W..`), EWMA latency, preferred mirror host, and
domain tags, with **Healthy only** to select responsive sources quickly.
Multi-provider searches prioritize higher-weight servers for concurrency slots,
merge trackers from duplicate magnets across providers, and rank default
`Provider order` results by composite provider weight, domain specialization,
query token match, and seeders/peers.

Separately, a background BitTorrent tracker prober tests curated public UDP
(BEP-15 connect handshake) and HTTP(S) trackers every 30 minutes, saves scores
in `config/state/tracker-health.json`, and injects the top verified low-latency
trackers as fallback announce tiers (`Engine.SetExtraTrackers`) into magnet
downloads and transfer additions without modifying torrent infohashes.

Use **Providers** to select sources, and **Category** to narrow the search. All
providers and categories are selected by default. Provider-name filtering only
hides checkbox choices; it does not change the selected sources. While a name
filter is active, **Select matches** and **Clear matches** affect only the visible
providers and preserve hidden selections. **Clear filter** restores the complete
list; **Reset filters** restores all providers and categories. Empty matches
explain recovery, and invalid provider/category combinations focus the required
choice without silently changing the category. Changes apply
when you press **Search**. **Load more** retains the submitted query and filters,
even if you have edited the search text. Pressing **Search** again with the same
query, providers, and category refreshes the first provider page without clearing
the results already loaded. Only newly discovered torrents are appended, and the
status reports how many were added.
Successful additions show **Added** and a shortcut to Transfers; removing a
transfer makes its search actions available again. Sorting or adding a result
does not allow another **Load more** request while one is already pending.
**Show more** and **Load more** reveal the next results and move keyboard focus
to them, unless you have moved focus, scrolled elsewhere, or switched views while
the request was pending. Pagination progress, errors, retry controls, and
duplicate-only page notices stay beside the loaded results.

**All categories** applies no category exclusions: adult categories and results
without recognized category metadata are included. Category filters use native
provider categories or trustworthy result metadata, not guesses from titles or
filenames. The menu groups common categories and each provider's own categories
and subcategories; selecting a parent includes its descendants.

Provider-specific choices are labeled with their source and only apply to that
provider. If you deselect that source, the choice stays visible and Search asks
you to select it again or choose another category; it never silently broadens
the search. Sources without usable category metadata remain available under
**All categories**. An explicit filter can produce a sparse page when only part
of the provider's current page matches.

The built-in registry includes 362 provider-native categories and 13 common
groups. BitSearch's current API supplies numeric category IDs without a verified
name mapping; new IDs become selectable automatically after they appear in
search results, without resetting your filters or pagination. Torrents CSV and
52BT supply no category metadata, so they remain available for unfiltered search.
Provider-side availability and category metadata can still change independently
of Cloud Torrent.

Sort **loaded results** by provider order, seeders, size, date, or name. This
reorders the pages already fetched, not every result available at a provider.
**Reset filters** restores all providers and all categories.
Provider notices expand inline, so partial failures do not crowd out results;
empty searches show their explanations automatically.

`GET /api/search/options` returns provider IDs and category records containing
`id`, `name`, and optional `provider` and `parent` fields. Common categories use
Torznab-style IDs; provider-native categories have stable namespaced numeric IDs.
Use IDs returned by this endpoint rather than deriving them from menu positions.
`GET /api/search` accepts `q`, `page`,
repeated `provider` IDs, and repeated numeric `category` IDs. Multiple categories
are alternatives; omitted filters mean all/default. Unknown IDs and malformed
filters return HTTP 400. For example:

```text
/api/search?q=linux&provider=arch&provider=foss&category=4000
```

Providers are queried concurrently. If one is unavailable, results from the
others still appear with a warning. At most four aggregate searches and twelve
outbound provider requests run concurrently, bounding socket, goroutine, and
memory use under load. Nyaa's RSS service does not provide working pagination,
so it contributes only to the first results page. Knaben requests
are limited to one every two seconds and identical query pages are cached for
five minutes to respect the provider's published operational guidance.
Academic Torrents, FOSS Torrents, and Arch Linux publish bounded machine-readable
catalogs rather than query APIs. Cloud Torrent downloads each catalog once,
searches it locally, and caches it for one hour or one day according to its
update frequency.
Provider APIs, domains, availability, and result quality remain outside Cloud
Torrent's control and may change.
YourBittorrent responses are cached for the provider-requested 15 minutes;
Bangumi Moe responses are cached for five minutes. Torlock is limited to one
request per second and identical searches are cached for one minute. BitSearch
responses are cached for one hour, and its returned quota limit, remaining count,
and reset time prevent Cloud Torrent from consuming the provider's final request
reserve. The RSS/API adapters return direct magnets or torrent files, so Cloud
Torrent never needs to visit provider advertising or interstitial pages.

The requested AniRena, 1337x, LimeTorrents, APIBay, BitSearch, and TorrentGalaxy
integrations are best effort. Availability varies by hosting network, and
challenge-protected providers may return a warning instead of results. The
original TorrentGalaxy service is no longer operating; its adapter is explicitly
labeled as an unaffiliated clone. TorrentDownloads caches up to 50 RSS
candidates for 15 minutes. The feed exposes infohashes directly; each candidate's
ordinary detail page is used only to classify its category, avoiding advertising
links and mismatched search-page ordering. It examines ten candidates per page
across five pages. Categories are not a content blocklist; unclassified results
remain available when no category filter is selected.

The scheduled **Search provider smoke test** workflow checks each live contract
weekly and can be run manually. Required providers are retried once before the
workflow reports a failure, avoiding alerts for a single transient request while
still detecting persistent contract changes. To run the same check locally:

```sh
CLOUD_TORRENT_LIVE_SEARCH=1 go test -run '^TestLiveSearchProviders$' -count=1 ./internal/server
```

Cloud Torrent does not bypass anti-bot or CAPTCHA systems, decode advertising
wrappers, rotate proxies, or impersonate browsers. HTML adapters use a fixed
honest user agent, strict host allowlists, bounded responses, and ordinary
search/detail pages only. AniDex remains excluded as challenge-only.

Search results can include content that Cloud Torrent's maintainers have not
reviewed. Only search for, download, and share content you have permission to
use, and follow each provider's terms.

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
is running and its download, torrent-state, configuration, catalog, review
metadata, and preview directories can be read and written. These two probes intentionally require no authentication and expose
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

### Network trust boundaries

Torrent paths, including asynchronously received magnet metadata, are validated
before storage initialization can create files. Reserved application-state
paths cannot be used as torrent destinations.

Provider requests and torrent-embedded HTTP metadata, webseed, and HTTP/WebSocket
tracker connections resolve DNS once and connect only to the validated public
addresses. Private, loopback, link-local, and reserved destinations, including
mixed public/private DNS answers, are rejected. Private HTTP services are not
supported as torrent sources or trackers; ordinary BitTorrent LAN peer
connections are unaffected. This policy does not cover UDP trackers or peer
traffic; use host/network egress controls when stronger isolation is required.

HTTPS trackers verify server certificates and hostnames; self-signed or
otherwise untrusted tracker certificates are rejected. HTTP metadata sources
are limited to 8 MiB and 30 seconds, with bounded decoder string allocations.
Webseed connections bound TLS handshakes and response headers without imposing
a whole-download timeout.

CI checks frontend dependency advisories and reachable Go vulnerabilities.
Scanner results supplement regression coverage; they are not a guarantee that
the application or its vendored dependencies contain no vulnerabilities.

### Diagnostics and tracing

Settings → **Diagnostics → Download diagnostics** exports a small JSON report
from `GET /api/diagnostics` (also supports HEAD). It uses the application's normal
authentication and is never cached. The report contains version/uptime, storage
checks, process-local HTTP counters, movie/series catalog freshness, review and
preview counts, playback availability/job count, and outstanding cleanup retries.
It excludes titles, filenames, filesystem paths, magnets, credentials, and raw
error messages. A degraded server can still export its report. No report is
uploaded automatically.

Every server response includes a new `X-Request-ID` and a W3C `traceparent`.
Errors displayed by the shared UI request helper include the request reference,
which can be matched to server logs. Valid version-00 incoming trace contexts
are accepted; invalid contexts are replaced, and caller-supplied request IDs
are never trusted. Correlation IDs are diagnostic labels, not authorization.

Structured JSON events record request status, duration, bytes, and safe route
templates, without query strings, request bodies, authentication headers, or
download filenames. `--log` enables successful request events as well; errors
and aborted requests are logged regardless. Catalog refresh, preview generation,
and compatible conversion emit operation start/end events with trace/span IDs
and outcomes. Conversion retains its initiating request's correlation but has
an independent bounded lifetime, so an HTTP disconnect does not stop playback.
Preview/catalog workers start their own traces rather than pretending to be
children of historical acquisition requests.

This is **local correlated tracing**, not an OpenTelemetry exporter or an APM
service. It does not trace individual BitTorrent peers or automatically forward
context to external metadata providers. Counters reset on restart; `Failed`
counts server errors/panics, not ordinary 4xx responses, and `Active` includes
the diagnostics request itself. Counts are sampled independently, not a
transactional snapshot. Catalog `stale` means no successful refresh within
24 hours; cached releases remain usable. Existing low-level logs can contain
paths or tool output: share the sanitized report, not unreviewed raw logs.

Unexpected HTTP panics return a generic, non-cacheable 500 before headers are
committed; if streaming has started, the connection/stream is aborted instead
of appending an error to media bytes. Request body reads have a 30-second
deadline; long media responses retain their existing streaming behavior.
On shutdown the server drains HTTP requests, cancels and joins catalog,
statistics, discovery, and preview workers, then closes playback and the engine.
Quarantine cleanup remains bounded best-effort work, with leftovers retried
when the download directory is reopened.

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

Media-library reconciliation reads lightweight torrent summaries and requests
file details only for associated acquisitions. Unchanged items retain their
update timestamps and do not rewrite/fsync the library snapshot every five
seconds. Actual content, association, or preview changes still save immediately
in that reconciliation; failed saves remain pending for retry even if no further
change occurs. Acquisition `lastSeenAt` advances in memory, but heartbeat-only
updates do not cause disk writes; its persisted value is sampled with meaningful
state saves, not a durable liveness guarantee.

Preview availability uses one directory listing instead of twelve separate
file checks on the normal path, without caching away additions or removals.
Known-file checks remain as a fallback when enumeration is unavailable.
Video-list preview I/O and sorting run outside the library-state lock so
browsing does not hold that lock while checking every title's artwork.

## Development

```text
cmd/cloud-torrent/   CLI entrypoint and CLI tests
docs/              End-user guides (EN/zh-CN), UX design, and system architecture docs
internal/ed2k/      Pure-Go eDonkey2000 / eMule client, peer server, and MD4 verification
internal/engine/    Unified BitTorrent, eD2K, and HTTP transfer lifecycle and scheduler
internal/netpolicy/ Outbound SSRF and public-IP dial policy
internal/server/    HTTP handlers, discovery, search, library, health, and media services
web/               Go asset embedding
  src/             React components and strict TypeScript controllers/helpers
  public/          Local static inputs and dependency licenses
  assets/          Generated production bundle embedded by Go
  index.html       Vite entry
  vite.config.ts   Frontend build and development API proxy
scripts/           Asset preparation and real-server integration runner
tests/
  unit/            TypeScript-source unit tests run through tsx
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
