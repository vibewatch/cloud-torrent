# Contributing

## Local development

Use the Go version in `go.mod` and a current Node.js LTS release. The backend
embeds `web/assets`, so rebuild/restart Go after changing frontend files.

```sh
npm ci
npm run build
go run ./cmd/cloud-torrent --host 127.0.0.1
```

The UI uses React, strict TypeScript, and Vite. Edit components/controllers in
`web/src`, the HTML entry in `web/index.html`, and static inputs in `web/public`.
`npm run build` runs `tsc --noEmit`, prepares fonts/licenses, and creates the
production bundle in `web/assets`. Commit generated assets with the source and
lockfile so Go-only builds and binary releases work from a fresh checkout.
Node.js is not required at runtime. `npm run dev` runs Vite against the Go
server at port 3000 without rebuilding the binary for each frontend edit.

React owns the shell and dynamic render surfaces. Keep native DOM work confined
to controller properties, focus/measurement, native-control enhancement, and the
Video.js host; do not replace React-owned children or translate its DOM text.
Use stable keys to preserve focus, disclosures, previews, and in-flight state.
Shared popup positioning stays in `web/src/ui-controls.ts`; its small public
module entry also allows browser tests to exercise viewport geometry directly.

### UI wording

Keep English and Chinese action names, accessible labels, hints, and notices
consistent. Status badges across Media library, Movies & TV, and Files & downloads
use solid semantic background tokens (`--status-*-bg`) with white foreground text
(`var(--ink-inverse)`) and concise one-to-two-word labels (matching `New` / `新`).
Use Movies & TV / 影视发现 for title discovery, Search torrents /
种子搜索 for torrent-site search, Files & downloads / 文件与下载 for the unified
server download folder and transfer workspace (`/?view=library`, with legacy
`?view=overview` normalized to `library`), and Media library / 媒体库 for stored media.
Never call the discovery catalog a filesystem directory.
Downloads are server-side tasks; Save to device copies a file to the browser.
In Files & downloads, downloading and seeding torrents fuse onto their top-level
folder/file rows, with root scope pills (`all`, `downloading`, `completed`,
`seeding`, `incomplete`) backed by `/api/library?status=completed|incomplete`
and root `summary`. Stopping seeding (`delete:<hash>`) retains completed files;
cancelling an unfinished transfer with written files offers both **Cancel & delete
files** (`purge:<hash>`, deleting only unshared files) and **Keep incomplete files**
(`delete:<hash>`, persisting `incompleteFiles` in `config/state/state.json`);
Delete files is destructive; Cancel never means Keep. Organize & import / 整理并入库 belongs to Files & downloads; Preview destination
names / 预览入库名称 is read-only, and only Confirm import / 确认入库 requests a move.
While a parent torrent is still unfinished (`Percent < 100`), completed child
media files inside its expanded folder suppress premature Ready to import badges
and play directly on primary click (`Inspect media` remains in the row `⋯` menu);
pending child files strip the parent folder prefix and natural-sort alongside
on-disk siblings. Directory rows report summed regular-file byte sizes.
Show the import form only in the selected media's inspection page, not as
repeated shortcuts in every file/folder action menu.
Use distinct role-and-item React keys for import and metadata sections; preview
refreshes must preserve one editor and the user's naming draft.
Enhanced selects must forward native label activation and focus to the visible
control, host their popover inside open modal `<dialog>` elements so options stay
interactive in the top layer, and skip hidden and disabled choices during keyboard navigation.
Video.js popup menus (`.vjs-menu-content`) must use manual top-layer popovers so
fixed navigation and size-contained panels cannot obscure or offset them.
All icon SVG subpaths must start inside the `24x24` `viewBox`.
Polling must preserve the active option in an open select when it still exists.
Slow inspection loads must not steal focus from an edited naming field; loading
and failed inspections must retain a working Back action.
Block language reloads while import names are edited or a request is pending,
with a notice explaining how to finish or leave inspection.
Reset search filters restores categories, providers, server channel (`all`), and loaded-result ordering.
Search server channel presets (`All channels / 全部频道`, `Film & TV / 影视剧集`,
`Books & Archives / 资料文献`, `Games / 游戏`, `Anime / 动漫`, `Software & OS / 软件系统`)
must not collide with top-level navigation accessible names (`Movies & TV / 影视发现`).
Persistent provider, tracker, integrations, watchlist, and watch-history snapshots
(`provider-health.json`, `tracker-health.json`, `integrations.json`, `watchlist.json`,
and `watch-history.json`) belong in `config/state` alongside engine state, never in
`Downloads`, and background provider probes must mark `catalogProviderRequest`
so half the shared outbound slot budget remains reserved for interactive requests.
Import naming guidance must describe the selected media type.
Leaving Movies & TV must cancel its poster requests so slow images cannot
occupy every HTTP connection and block the next screen's API requests.
Returning restores lazy poster loading; cancellation is not an image failure.
Opening title details also suspends wall posters, leaving HTTP connections for
the selected cover and torrent options. Failed covers need an explicit retry.
Leaving catalog and media views must likewise cancel in-flight Chinese metadata
requests without marking errors, and gallery metadata loads stay scoped to
visible stored items rather than hidden staged files. Keep frontend surfaces
free of transient or non-actionable error/loading banners: Chinese metadata
loading, missing translations, stale-cache fallbacks, partial upstream warnings,
and transient provider errors must log to `console.warn` (`[catalog-metadata]`)
with automatic background retry while preserving original or cached fields and
rendering only verified attribution links (`资料来源`); likewise, active native
playback `media/info` probe hiccups (`probe-warning`), `AbortError` `play()`
interruptions during source switches, single-poll conversion check hiccups, and
background poll failures over already-loaded catalog/library views must log and
recover silently unless user intervention is genuinely required.
Poster fallback lookups must verify the exact IMDb identity, retain strict
provider/redirect allowlists and image limits, coalesce concurrent cold requests,
and cancel upstream work only when all waiting clients disconnect.
Unnumbered TV specials (`Season: 0, Episode: 0`) render as Specials/Special and
omit `S00E00` from fallback search queries.
Background catalog collection may use at most half of the shared provider
capacity; reserve the remainder for interactive covers, metadata and searches.
Media library shows only stored Movies, TV Series and Music, with no Keep/import
actions or staged-content views. Video snapshots are automatically sampled, not selected
highlights. Preserve internal route names and API state values when changing copy.
Preserve legacy decision APIs without exposing their obsolete workflow in the UI.
Distinguish queued preview work from running work.
Import requires ready media, and unfinished imports block both decisions and
deletion, including confirmed moves still awaiting their POST response.
Pending move locks follow stable item identities into new storage groups and
protect other members from competing folder deletion.
Reconcile a finished or ambiguous move before re-enabling mutations.
Confirmed POST requests belong to the media controller, not the naming editor;
leaving inspection must not cancel their tracking or hide a late failure.
After a media action removes its item, preserve keyboard position on
the next selected card (or the active filter if empty), without stealing focus
from another control or view.
Opening completed staged media from File manager or Movies & TV uses file inspection;
stored titles open full-page gallery detail. There is no left-hand media list.
The stored gallery uses `storage=stored`; staged preview discovery remains active.
Unchanged background refreshes must preserve the user's manual scroll position.
File-manager and catalog links share explicit item selection: clear old location
filters and show an unavailable state if the requested item disappears, rather
than silently opening an unrelated item.
Media name search is local to the selected category and storage location.
Match both filenames and original/displayed titles; preserve the query across
polling, and clear it for an explicit file/catalog item link.
Preview navigation must not leave keyboard focus on a disabled boundary button.
On desktop, gallery and full-page detail each fill the available viewport and own
their scrolling; mobile uses a responsive grid and normal page flow.
Media playback sticks above the detail content and is bounded by the view's
available height, including controls, status messages, and fixed mobile bottom
navigation clearance. Opening or scrolling desktop playback must not scroll the
page; closing preserves previews and focus. Entering fullscreen must host
`.player-heading` inside `#video` so top-bar actions remain interactive in the
browser top layer, and captions must clear the active control bar. Multi-member
groups expose Previous/Next in the bottom transport cluster (`#player-prev`,
`-Skip`, `PlayToggle`, `+Skip`, `#player-next`) and seamless member switching
during playback. Keep the Plex-inspired player OSD minimal: `.player-heading-actions`
exposes at most Picture-in-Picture (`#player-quick-pip`, desktop video-only) and
Close (`#player-close`), while `#player-tools` in `.vjs-control-bar` exposes only
Audio track (`#player-audio-option`), Subtitles (`#player-subtitle-option`), and
Playback settings (`#player-studio-toggle`). Secondary playback actions
(`#player-compatible`, `#player-quick-screenshot`, `#player-download`,
`#player-shortcuts-toggle`, and subtitle upload/online search) live inside the
bottom-right `#player-studio` popover bounded between `.player-heading` and
`.vjs-control-bar`. Across header, toolbars, and result/transfer rows, prefer
compact 24×24 stroke icon buttons (`web/src/icons.tsx`) with translated
`aria-label` and `title` (`data-tooltip`) labels so controls remain uncluttered
and accessible across desktop and 320px mobile viewports.
Audio-only playback hides fullscreen controls and video-only studio tabs,
keeping the keyboard-shortcuts panel above the control bar and returning focus
to `#video` when closed; player track menus open upward and close competing
player menus or help overlays. Clicking the active Media library category tab
while viewing details returns to the gallery and restores scroll position.
Subtitle selection is browser-rendered and must never call compatible preparation
or send a burn-in subtitle index. Extract supported embedded text, Blu-ray PGS
bitmap streams (`hdmv_pgs_subtitle` as `application/x-pgs-sup`, decoded in the
browser via `web/src/pgs-renderer.ts` WebAssembly RLE + BT.709 YCbCrA palette
rendering onto `#player-bitmap-captions`), rooted sidecar files (including `.sup`),
local `.srt`/`.vtt`/`.ass`/`.ssa`/`.sup` uploads (text decoded client-side across
UTF-8, UTF-16, GB18030, and Big5; ASS preserving inline `<i>`/`<b>`/`<u>` styling),
and online OpenSubtitles matches independently; serve embedded text and PGS `.sup`
tracks sub-second via windowed slices (`X-Subtitle-Complete: 0`) while warming a
persistent `<cacheRoot>/subtitles` full-file cache in the background (`?cached=1`
upgrade) without blocking file deletion or import; sort Chinese tracks ahead of
non-Chinese tracks while keeping unsupported DVD VOBSUB bitmap tracks disabled at
the end; cache per current playback and preserve across audio/HLS resets.
Cancel stale subtitle loads and keep failures visible without disturbing video.
Playback processing is strictly client-first while keeping all user-facing UI
surfaces (Player, Media library, and Settings) beginner-friendly and free of
codec/pipeline jargon—record detailed pipeline/codec/fallback diagnostics in
server logs (`[playback]` and `POST /api/media/diagnostic` `[playback-client]`)
instead: audio DSP (boost up to 300%, dialogue/night/bass presets, 5-band graphic
equalizer, spatial soundstage widener, live output level meter, channel matrix,
and lip-sync delay via Web Audio API with an upstream 2-channel `'speakers'`
downmix node before `ChannelSplitterNode` so 5.1/7.1 surround Center dialogue is
never dropped), client-side audio track switching across native `HTMLMediaElement.audioTracks`,
zero-copy virtual container header track selection (`?audio=<streamIndex>`,
reordering Matroska/WebM `TrackEntry` elements with recomputed EBML CRC-32 and
MP4/MOV `moov` `trak`/`tkhd` flags over HTTP Range with strong quoted `ETag`
validators so browser `If-Range` seeks stay `206 Partial Content` instead of
downgrading to `200 OK` full-file downloads, normalizing the default audio stream
to the base URL, and falling back to lossless remux if a container seek stalls),
and multi-audio fMP4 HLS
`#EXT-X-MEDIA:TYPE=AUDIO` MSE `audioTracks()` (`multiAudio: true`, with nominal
`-b:v:0` stream-copy bitrate metadata for zero-bitrate Matroska streams and exact
RFC-6381 `CODECS` parsed from `init*.mp4` `hvcC`/`dvcC`/`av1C`/`avcC` boxes),
secondary bilingual subtitle rendering, live cue search, custom GPU video shaders
(`web/src/gpu-renderer.ts` — Tier 0 OS hardware overlay when neutral, Tier 1
zero-copy WebGPU `importExternalTexture` WGSL, Tier 2 low-latency `desynchronized`
WebGL2 GLSL ES 3.00, paced by `requestVideoFrameCallback` for CAS sharpening,
16-bit IGN debanding, ACES HDR tone-mapping, anti-ringing Catmull-Rom
super-resolution, single-pass 180°/360° VR equirectangular projection with
drag-pan/zoom, and cinema Ambilight glow without CPU/SVG `<feConvolveMatrix>`
filters, with live `display-p3` / `rgba16float` extended HDR reconfiguration and
tone-mapped SDR PNG screenshot capture), browser codec/ASIC probing
(`web/src/codec-capabilities.ts` for 8-bit/10-bit HEVC `hvc1`, Dolby Vision `dvh1`
vs Profile 5 `IPT-PQ-C2` guard, AV1, Safari `ManagedMediaSource` / native HLS,
and automatic client HDR-to-SDR tone-mapping on SDR displays), aspect-aware
90°/270° rotation/mirror/zoom, 1-click PiP and studio screenshot icon actions,
bookmarks, sleep timer, and hold-2x gestures must run in the browser without
starting server transcode jobs.
Keep `.vjs-tech` at non-zero opacity (`0.001`) behind the active GPU canvas and
reset `requestVideoFrameCallback` across source loads so browsers never suspend
hardware video decoding. Store ephemeral HLS segment caches under `XDG_CACHE_HOME`
or `<configDir>/.cache/cloud-torrent-media` with disk-free headroom guards rather
than small `/tmp` root partitions. Reserve server FFmpeg strictly for container
remuxing (`-c:v copy` / `-c:a copy` in `auto` mode, including H.264, 8-bit/10-bit
HEVC `hvc1` via `allowHevc` + `allowHevc10`, Dolby Vision `dvh1` via `allowDolbyVision`,
AV1 fMP4 via `allowAv1`, multi-audio `master.m3u8` rendition packaging, and
seek-safe active-playback `.mkv`/`.ts` silent-track remuxing) or codecs/profiles
(such as proprietary Dolby Vision Profile 5 on non-DoVi browsers) that the browser
cannot decode natively.
Media rows must not shrink below their artwork/text height, even with many
items; use background/focus cues rather than card borders. Status information
lives in the header-action **Status** native popover, while the brand link returns home.
Keep it keyboard accessible and update its values without moving navigation.
The grouped media view uses `grouped=1`: downloads use top-level ownership folders,
while organized stored groups use movie/show/album paths, never category roots.
Members remain selectable by their immutable IDs across moving and renaming.
Use explicit `scope=group` for folder decisions/deletion and `scope=file` for
member deletion. Folder deletion includes non-media and needs its own warning;
member deletion must preserve siblings even if the torrent owns the whole folder.
Keep media deletion in one accessible action menu. Menu items only request a
separate inline confirmation; repeated requests must never perform a mutation.
Member rows select files, and disclosure state survives polling and selection
within a group. Progressive disclosure must not hide recovery errors or warnings.
Legacy API mutation scopes and in-flight import reservations remain compatible.
Downloading/checking records remain internal ownership state, not media-library
entries or file-manager review links. Completed media need not wait for previews.
Completed members remain inspectable even when other members in their download
folder are unfinished. Apply readiness per file; a folder-level action still
requires that folder to be ready. Catalog links use the same completed-file rule.
Successful discovery removes confirmed missing completed media records and their
generated previews, never sibling files. Preserve records on failed/cancelled
scans or inaccessible roots, and prevent retained torrents or stale preview jobs
from recreating removed records. Roll back cleanup if snapshot persistence fails.
An overlapping folder import/deletion disables import with an explicit wait message;
polling re-enables it after source cleanup. Never bypass the backend reservation.
Organized import previews validate media/subtitle collisions and source fingerprints;
confirmation recomputes the token before persisting reservations. Video names use
dots, movie years and SxxExx, preserve known technical labels, and omit release groups.
Never guess missing years or overwrite files. Movie/TV imports must exclude clips,
samples, trailers, featurettes and audio. Sibling eligibility requires catalog or
recognizable release/episode identity, not extensions, parent years or inherited
organization metadata. List exclusions and reasons in the read-only preview;
include them and their source fingerprints in confirmation tokens. Explicit Music
imports remain separate. Legacy mutation routes must not bypass eligibility.
Move only eligible media and matching subtitles;
preserve other downloads and existing stored filenames.
Use the [download and import contract](README.md#download-and-import-contract)
as the shared lifecycle specification. Legacy explicit Keep requests must run
the same preview/token/canonical-naming planner as new imports; no separate
original-name importer may create new reservations. Persisted kept flags are
not import intent. Generic season/download folders are not TV title identity.
Within a batch, identical-source subtitles may share a destination; different
sources colliding at the same target remain errors. Preserve source subtitles
while another original media file uses them, including after single-file imports.
Background media-library metadata backfill (`metadataWorker`) resolves missing or
incomplete catalog entries (posters, synopses, cast, directors, ratings, episode
titles, and `zh-CN` localization via TMDB/Wikidata/Douban fallback) using
marked background provider capacity (`catalogProviderRequest{}`). Only auto-match
videos with a valid release year or series episode code so personal yearless clips
remain untouched, while `/api/media-library/{id}/metadata` supports interactive
title/IMDb/Douban search and manual matching across single files or series groups.

### Application boundaries and recovery contracts

Configuration, download and media roots must be separate absolute directories,
including after resolving symlink aliases. New defaults are sibling `config`,
`downloads` and `media` folders. Normalize legacy relative settings once before
persisting them; never silently ignore an existing legacy configuration or move
user files merely because a storage setting changes. Preserve media IDs, review
decisions, timestamps and previews when explicitly relocating an existing root.
Persistent engine state belongs in `config/state`, derived from ConfigPath and
excluded from editable configuration JSON. Keep piece-verification caches scoped
to the download root, and lock the state directory against concurrent writers.
Verified-complete files flush and release cached torrent handles/mappings inside
storage without dropping active readers; seeding reopens completed files on
demand. Check every piece touching a file, including shared boundary pieces,
before releasing its cached resources. When seeding and explicit completed-record
retention are disabled, reconcile durable catalog acquisitions before
auto-completing finished download tasks so staged media identity and files are
never lost. Pending magnets without resolved metadata have not opened storage
and must only protect the download root and engine state paths—never block
deleting or importing unrelated files or folders inside Downloads.
Legacy migration must validate and durably publish all known state files before
source cleanup, journal interrupted work, refuse conflicts and leave content,
unrelated files and same-volume deletion quarantine untouched. Catalog storage
must remain within the configuration tree; never fall back to another root.

The application is a domain-organized monolith, not separate services.
`internal/server` and `web/src/app.tsx` remain composition/coordinator layers;
avoid adding domain authority to HTTP handlers or presentation controllers.
Keep new cross-cutting behavior in focused modules, as with
`observability.go`, `diagnostics.go`, and `Diagnostics.tsx`, rather than
splitting packages solely to reduce file length.

| Owner | Authority | Must not decide |
| --- | --- | --- |
| `internal/ed2k` | Pure-Go eDonkey2000 / eMule link parsing, MD4 9.728 MB hashset verification, `>4 GiB` 64-bit packet framing, server login/search/source queries, SX1/SX2 peer source exchange, inbound/outbound peer chunk transfers, and `server.met` parsing | Filesystem policy, HTTP routing, or UI state |
| `internal/engine` | Torrent, eD2K, and resumable multi-range HTTP/HTTPS transfer identities, root/symlink-confined file opens, bounded file sizes, selected files, verified bytes, transfer scheduling and persisted transfer state | Review decisions, catalog inclusion, UI navigation |
| `release_catalog.go`, `movies.go`, `series.go`, provider modules | Replaceable discovery snapshots, verified metadata and ranked download options | Whether files are downloaded or safe to delete |
| `media_library.go`, `media_discovery.go`, `media_import.go`, `media_archive.go`, `media_restore.go` | Durable acquisition association, filesystem identity, explicit import reservations (including legacy Keep APIs), verified media moves, restoration, preview and deletion lifecycle | Readiness inferred from torrent percentage or filenames; imports inferred from completion alone |
| `files.go`, `library.go` | Root-confined filesystem access, paginated listings and ownership-aware quarantine operations | Bypassing engine verification or kept-title protection |
| `media.go` | Temporary probes/conversion jobs, bounded resources and source handles | Durable review state or long-term media ownership |
| `server.go`, `api.go` | Composition, auth/origin checks, input validation, HTTP routing and mutation coordination | A second copy of domain state machines |
| `internal/netpolicy` | DNS-validated, address-pinned public HTTP destinations shared by providers and torrent metadata/webseeds/trackers | Torrent peer connectivity, review decisions or provider selection |
| `health.go`, `observability.go`, `diagnostics.go` | Storage health, request boundaries, local correlated events and allowlisted diagnostic summaries | Logging private transport payloads or serializing whole domain objects |
| `web/src` | React presentation, user drafts, selection and recoverable server snapshots | Authoritative file readiness or mutation success after a timeout |

After a media-library refresh fails, cached items remain read-only until a valid
snapshot is accepted. Starting a retry must not clear the failure guard or enable
import, deletion, or preview regeneration; cached previews and playback remain usable.

Torrent metadata path validation must run at the engine's storage initialization
boundary, not only in API parsing or a `GotInfo` watcher: asynchronous magnet
metadata can initialize zero-length files before that watcher is notified.

**Independent state axes.** Download/content readiness, preview readiness,
review decision, import/storage state, and deletion state are not one status. An acquired/imported
item waits for content readiness before preview work; previews move
`pending → running → ready/error`, with ready requiring exactly twelve files.
Cancellation returns unfinished work to pending. A failed preview waits for
explicit retry rather than looping indefinitely. Audio has `not-applicable`
preview state and never enters the video worker. Confirming import durably
reserves the selected download-folder audio/video for import; completion, previews,
and an old kept decision never authorize moving files. All group members must
be published before source cleanup. Matching subtitles follow media; non-media
is not moved. Changing a stored decision does not move files back. Deletion moves
`active → deleting → deleted`, or returns to active on failure, and must respect
the entire ownership group and kept siblings. Persisted deleted entries can
remain as tombstones; diagnostic item totals include them.

**Durability.** The catalog is a rebuildable cache: provider failure keeps the
last successful side of the snapshot, and a corrupt catalog can be regenerated.
The review library is authoritative user/ownership data: corrupt or unreadable
state fails startup rather than silently replacing decisions with an empty
library. Atomic saves and explicit persistence errors must be retained.
Restart reconciles interrupted previews and deletions against actual files.
File identity includes directory/path/size/mtime; replacement content must not
reuse immutable preview URLs. Torrent record retention never authorizes deleting
the corresponding downloaded files.

**Locks and lifetime.** Use `Server.opMu` to serialize coordinated mutations.
When both are needed, take it before `mediaLibraryManager.mu`; never wait for
preview cancellation while holding locks needed by that worker. Work requiring
network or FFmpeg waits runs outside the library-state lock. Diagnostic readers
take one domain lock at a time, copy only aggregates, and release it before
entering another domain. Startup owns long-lived workers; shutdown drains HTTP,
cancels/joins catalog and stats as well as the library's discovery/preview/archive
workers, then closes playback and engine resources. Compatible conversion jobs
inherit trace labels through `context.WithoutCancel`, not the request deadline;
their own timeout and explicit release still control cancellation.

**Retry policy.** Bounded read-only operations may retry or serve a clearly
identified cached result. A timeout or connection error on a mutation is
ambiguous: reconcile server state before re-enabling the action; never
automatically replay downloads, deletion, or review decisions. Quarantine
cleanup is idempotent, bounded best effort; it is not claimed as a durable
general-purpose job queue. API errors remain plain text for compatibility,
with validated `X-Request-ID` references added by the shared frontend helper.
HTTP panic recovery is a last-resort transport boundary, not a substitute for
returning domain errors or an excuse to continue after partial writes.

**Catalog collection.** `catalog_refresh.go` owns scheduling, request coalescing,
manual cooldowns and status. `catalogScheduleMu` guards only scheduler state and
the wake channel; never hold it across provider I/O or take `catalogRefreshMu`
while holding it. `catalogRefreshMu` serializes collection/cold loads and
`catalogSavePending`; `moviesMu` protects published snapshots. GET status must
not wait for provider collection. Successful movie and TV results are published
independently after parallel loading, then persisted together. Preserve the
failed side, and retry failed persistence even during a subsequent provider
outage. Background jobs inherit request trace labels, not request cancellation.
The small `catalog-refresh.ts` controller owns status polling and ambiguous-POST
reconciliation; the Browse view remains responsible for rendering and feed caches.

`npm run test:integration` also asserts a clean SIGTERM exit; Playwright flags
can be forwarded, for example `npm run test:integration -- --workers=1`.
Changes to HTTP
middleware must cover conditional/range/compressed assets and real media
streaming, not just JSON endpoints.

### UI standards

`web/src/tokens.css` is the source of truth for every visual value;
`web/src/app.css` applies those values to shared controls and page layouts.
These rules apply equally to Browse, Transfers, Discover, Library, Settings,
dialogs, preview viewers, notifications, and player text/menus. Do not introduce
page-specific palettes, font weights, spacing scales, or inline appearance styles.
Change the semantic token rather than patching each screen independently.

#### Typography

Latin uses self-hosted Mona Sans; Chinese uses self-hosted Noto Sans SC Variable.
Both provide real variable weights, so Chinese and English share the same roles
instead of relying on OS-specific synthetic bold. `--font-sans` defines their
order and system fallbacks; `--font-synthesis: none` prevents fabricated weights.
The CJK font is split into Unicode-range WOFF2 subsets: browsers download only
the glyph ranges they need. Vite bundles all subsets (about 4.6 MB on disk)
for offline/self-contained deployment; there are no external font requests.
Font licenses ship with the application. Failed font loads retain readable
system fallbacks without blocking controls (`font-display: swap`).

Sizes are rem-based and follow the browser's default text size (the table assumes
16px). Use role tokens, not primitive `--weight-normal/medium/semibold/bold`, in
component rules. Prefer the complete `--type-body/control/label/caption/heading`
shorthands to avoid accidental inheritance.

| Role | Size token | Weight token | Default |
| --- | --- | --- | --- |
| Selected media / detail title | `--text-display` | `--weight-display` | 24px / 700 |
| Page / section heading | `--text-heading` | `--weight-heading` | 20px / 600 |
| Subheading | `--text-title` | `--weight-title` | 16px / 600 |
| List / card title | `--text-body` | `--weight-title` | 14px / 600 |
| Body / editable field value | `--text-body` | `--weight-body` | 14px / 400 |
| Every text button / dropdown trigger and option / tab / segmented choice / disclosure | `--text-control` | `--weight-control` | 14px / 600 |
| Field label / switch label | `--text-meta` / `--text-body` | `--weight-label` | 13px / 500; switch 14px / 500 |
| Supporting description / file column | `--text-meta` | `--weight-body` | 13px / 400 |
| Timestamp / secondary metadata / tooltip / player time | `--text-caption` | `--weight-caption` | 12px / 400 |
| Badge / status label | `--text-caption` | `--weight-badge` | 12px / 500 |
| Mobile bottom-navigation label | `--text-caption` | `--weight-control` | 12px / 600 |

`strong`/`b` use `--weight-emphasis` (600), not browser-default 700. Metadata
inside clickable cards/rows explicitly resets to 400; input values never inherit
the label's weight. Primary, secondary, danger, compact, selected and unselected
controls all use the **same** control typography. Hover/selection must not change
weight, size, or letter spacing. Icon-only controls are not text-size exceptions:
their glyphs use the icon tokens while their accessible names remain available.

Controls use `--leading-control` (1.4), body 1.5, headings 1.25, and long synopses
1.6. Default tracking is zero for both languages; only overlines use .04em.
Compact buttons reduce padding/height, **not** font size. Desktop controls are
40px high, compact controls 32px, and touch/player controls 44px. At 680px and
below, the global control tokens become 44px and editable text becomes 16px to
avoid iOS focus zoom. Video.js retains its internal em-based icon/seek geometry;
its textual controls and popup choices use our typography.

#### Color, shape and spacing

| Concern | Shared tokens / rule |
| --- | --- |
| Backgrounds | `--page`, `--surface`, `--surface-soft/raised/selected`; no local hex/RGB colors |
| Text | `--ink`, `--ink-secondary`, `--muted`; `--ink-inverse` over imagery/accent |
| Actions | `--accent`, `--accent-hover`; primary uses accent background, ordinary buttons use surface |
| Feedback | `--green`, `--orange`, `--red` with their soft surfaces and status borders; also show text/icon |
| Media overlays | `--player-*`, `--poster-*`, `--backdrop*`; never reuse light-theme colors |
| Spacing | `--space-1` through `--space-12`: 2, 4, 6, 8, 12, 16, 20, 24, 32, 40, 48, 64px |
| Control spacing | `--control-padding`, `--control-padding-compact`, `--control-gap` |
| Popup spacing | `--menu-padding`, `--menu-item-padding`, `--menu-item-gap` |
| Corners | `--radius-small/item/control/panel/dialog`: 4/6/8/12/16px; pill/round for badges/switches |
| Borders | `--border-width` (1px), `--line`, `--line-strong`; selected status uses semantic border colors |
| Elevation | `--shadow-small/panel/menu/dialog/card/card-hover`; no new per-page shadows |
| Icons | `--icon-size` 18px, `--icon-size-control` 20px, `--icon-size-navigation` 24px |
| Layering | `--layer-*` for sticky surfaces, header, navigation, notice, drag layer, menus and tooltips |

Page-specific geometry remains local: grid breakpoints/columns, maximum widths,
aspect ratios, measured menu positions, tree indentation, visually-hidden
elements, and Video.js seek/control positioning are not new visual standards.
Use spacing tokens for normal padding/margins/gaps, not for unrelated coordinates.
Do not change measured player geometry or add containment that breaks fixed menus.

#### Interaction and state

Use `--control-background/foreground/border` and their hover variants for shared
controls. Selected controls change surface/color and may show a check or accent
edge; they never become bolder. Menus share `--menu-background/selected` and
`--shadow-menu`. A 2px `--focus-ring` with `--focus-offset` remains keyboard-visible;
use inverse focus over video. Disabled controls use
`--control-disabled-opacity` and a non-interactive cursor, not smaller text.
Keep error text explicit and preserve inline validation/health warnings.

Navigation uses the shared SVG icon set and a focusable main landmark for the
skip link; document titles identify the current view even after state polling.
Expose loading with `aria-busy` and the selected video with `aria-pressed`.
Show each loading/error message once, adjacent to its affected content.
Do not show a play badge for an unfinished file.

Settings keep save/discard actions in a sticky footer above mobile navigation,
with persistent unsaved/saving/saved feedback. Edits made during a save remain
unsaved; an older request must not mark a reopened draft as saved.
Video-filter changes hide the previous filter's content while loading and
restore the last successful selection on failure, with an explicit retry of the
requested filter. Preview failures retain downloaded frames and offer a read-only
retry beside the preview grid; background polling must not repeatedly abort a
slow request or repeatedly emit error notifications.

Review playback uses a stable `media-player-slot` between independently rendered
metadata and previews. Move the existing player panel, never recreate Video.js
or let a metadata/preview React render own its children. Preserve preview nodes
while playing; close playback when its item/filter/view changes or disappears.
Player keyboard events stay scoped to the panel, respect editable fields and
focused controls, and dismiss help/menus before closing playback. Keep keyboard
help inside the Video.js root so it remains available in fullscreen.
Use the shared `seekStep` helper for duration-aware jumps: timeline/keyboard
arrows use the normal step, while J/L and skip buttons use twice that value.
Keep labels synchronized and preserve the original duration across conversion;
the growing HLS seekable window limits destinations, not the jump size.

Use `SegmentedControl` for mutually exclusive short choices (the language
selector uses native radios with arrow-key support) and `SwitchField` for
boolean settings. Language changes still protect unsaved settings and report
storage failures. Keep switches native so settings drafts and form submission
remain the source of truth.

Default motion is enabled: spring-like segmented indicators and switches,
staggered catalog-card entry, poster hover zoom, episode-selection feedback,
dialog lift/scale and backdrop fades. Feedback uses 120–240ms; card entrance
uses 360ms with at most 120ms stagger. Popup masks reveal from their anchor side
without transforming measured geometry. Never replay list-entry animations on
polling or move focused content. Only disable motion when the user's system
requests `prefers-reduced-motion`. Popups remain content-sized and viewport-positioned.

#### Enforcement

`tests/unit/design-system.test.mjs` rejects literal application typography,
colors, radii and shadows outside the token file. Browser coverage checks actual
computed roles in English/Chinese, selected states, editable values, nested
metadata, enlarged text, responsive layouts, and real CJK font use via Chromium's
rendered-font inspection (not merely the declared family). New visual tokens
must have a semantic role and be applied consistently across relevant surfaces.

## Regression coverage

```sh
go test ./...
go test -race ./internal/engine ./internal/server
go vet ./...
npm test
npm run build
npm run test:e2e
npm run test:integration
```

Install FFmpeg and ffprobe (with libx264, AAC, libass, and fonts) to run the Go
media integration cases. These tests generate their own short audio/video
fixtures in temporary directories; no external copyrighted media or torrent
downloads are needed. They cover native range requests, HLS conversion, alternate
audio, embedded subtitles, and cleanup. The tests explicitly skip media
integration when FFmpeg is unavailable.

Browser tests use Playwright and Chrome. By default they launch
`/usr/bin/google-chrome`; set `CHROME_PATH` to a different Chromium-compatible
browser executable. The suite starts a local static fixture server and exercises
the UI with deterministic API responses. Browser artifacts are written under
`test-results/` and are not committed.

Use focused selectors while working, for example:

```sh
go test ./internal/server -run 'TestMedia|TestAudio'
npm run test:e2e -- --grep 'library|settings'
```

Run the complete application with temporary configuration/download directories
for real browser playback checks. Do not point mutation tests at a production
instance or use actual downloads as disposable test fixtures.

`npm run test:integration` automates the real-server check: it generates local
16-second MP4, MKV, FLAC, and subtitle fixtures, builds a fresh embedded binary,
launches it on temporary ports, and runs unmocked Chrome playback tests. The
temporary server, media jobs, configuration, and fixtures are cleaned up on
completion. FFmpeg, ffprobe, Go, and Chrome must be available. CI runs both the
fixture-based browser suite and this real playback suite.

Product regressions also cover live bandwidth caps, bulk-operation rollback,
real loopback torrent transfers, persisted upload totals, large-folder pagination,
cursor validation, health probe authentication, and low-disk warnings. The
library regression creates more than 10,000 local entries to ensure that the
paginated API does not inherit the legacy snapshot's enumeration limit.

## Performance regression coverage

```sh
go test ./internal/engine ./internal/server -run '^$' -bench 'BenchmarkGetTorrents|BenchmarkGetTorrentSummaries|BenchmarkGetTorrentFiles|BenchmarkFilesReady|BenchmarkReadinessViaSnapshot|BenchmarkHeapSampling' -benchmem -count=3
```

The synthetic torrent benchmarks cover an 8,192-piece file and 512 smaller files.
Compare both time and allocated bytes, not just allocation counts. The
snapshot-based readiness benchmark is the old access pattern using the current
snapshot implementation; compare it with the direct readiness path.
Transfer summary benchmarks cover routine polling without per-file snapshots;
compare the many-file case with `BenchmarkGetTorrents/ManyFiles`. The file-only
benchmark represents the on-demand cost while transfer details are expanded.
Heap benchmarks compare full runtime memory statistics with the heap-only metric.
These are per-operation measurements, not guarantees about total process RSS or
CPU under real peer traffic and transcoding.

Run relevant engine and server regressions with `GOMEMLIMIT=128MiB` and
`GOMEMLIMIT=256MiB` when changing torrent resource profiles. The limit is a soft
Go heap target; memory mappings, kernel buffers, and FFmpeg are not included.

Correctness coverage includes shared piece boundaries, empty files, overlapping
torrents, readiness without metadata, and media-cache limits across enumeration
batches. Browser regressions cover a collapsed 1,000-file transfer, focus retention,
inactive views, visibility-aware polling, and pending mutations during tab changes.
They also exercise multi-file drag/drop, quiet file refreshes and error retries,
post-mutation freshness, provider/category selection, search cancellation, and
pagination bound to the submitted filters. Real-server browser coverage checks
the search-options contract without contacting external providers.
Request-race coverage preserves newer add/settings drafts, rebases saved settings
without overwriting edits, clears recovered upload errors, restores search
actions after transfer removal, and keeps pagination single-flight across rerenders.
Player keyboard coverage checks seeking, volume, playback, focus ownership,
native control/menu navigation, modifiers, key repeat, and seekable stream bounds.
Real-player tests exercise shortcuts with native video, HLS and fullscreen.
Library usability coverage checks modal cancellation/retry and focus restoration,
sticky desktop/mobile toolbars, readiness-gated actions, pagination focus, and
atomic refresh of previously loaded pages without discarding rows on failure.
Workspace coverage checks persistent mobile navigation, viewport-visible
notifications without layout jumps, settings focus and scroll restoration,
and errors scoped to the form that owns the request. Search pagination covers
immediate disclosure of fetched results, keyboard focus, duplicate-only pages,
nearby retry feedback, and preserving user focus, scrolling and view changes.
Task-clarity coverage checks sticky file-review controls and measured keyboard
clearance, selected byte totals, frozen pending choices with retry, accurate
Quick Add modes, global bulk scope while filtering, and truthful status markers.
Provider-selection tests cover visible-match scope, preserved hidden choices,
empty-list recovery, reset behavior, and validation focus.
Container regression coverage rejects defaults for BuildKit's automatic
`TARGETOS` and `TARGETARCH` arguments, which would override the requested image
platform. When validating image releases, inspect the executable architecture
inside each image, not just its manifest labels, and exercise FFmpeg, ffprobe,
subtitle rendering, fonts, and the non-root runtime.
Category coverage includes complete provider menus, native parent/child labels,
adult and unknown-category results, stable selection when a provider is
deselected, automatic discovery with preserved filters and pagination, recovery
from category-refresh errors, and bounded mobile layout with large catalogs.

## Dependency updates

Go dependencies are resolved through Go modules; frontend dependencies use
`package-lock.json`. Remove unused dependencies instead of retaining legacy
frameworks. After changing Video.js or Mona Sans, run `npm run build` to refresh
the embedded asset and license copies.

The v2-capable torrent engine is pinned to
`v1.61.1-0.20260911233437-76452a2c8a2f` and replaced by the local source in
`third_party/torrent`, with correctness fixes documented in
`third_party/README.md`. Update that source and the root module pin together.
There is no legacy engine or state-migration path. Retain v1 and hybrid protocol
support: they are active torrent formats, not legacy application compatibility.
The snapshot includes shared v1/v2 decoder, storage and tracker fixes. uTP uses
`github.com/anacrolix/go-utp`, with pure-Go transport in non-cgo release builds.
Keep the upstream request-stealing grace disabled by default unless measurements
justify a separate scheduling change.

`github.com/anacrolix/missinggo/v2 v2.11.0` now uses RoaringBitmap v2, matching the
new engine. `github.com/anacrolix/stm v0.5.0` remains required by DHT: newer STM
removes `Settish.Iter`, which the current DHT release still uses.

Release binaries target Linux, macOS, and Windows only.

## Application versioning

The application starts at `0.1.0`. For each subsequent change, increment only the
patch component (`0.1.1`, `0.1.2`, etc.); do not bump the major or minor version.
Update the default `version` in `cmd/cloud-torrent/main.go` with the change.
This policy applies to the application, not its dependency versions.

When publishing binaries, tag that commit with the matching `v0.1.N` version.
CI must pass before binary and Docker releases are published. Untagged Docker
builds use the source version; tagged builds use the normalized tag version.
`--build-arg VERSION=...` remains available for explicit local build overrides.

## Implementation boundaries

- `cmd/cloud-torrent/`: executable entrypoint, CLI defaults, and CLI tests.
- `internal/engine/`: torrent lifecycle, priorities, durable state, and snapshots.
- `third_party/torrent/`: pinned upstream engine source and documented local fixes.
- `internal/server/`: HTTP lifecycle and feature handlers such as `library.go`,
  `health.go`, and `media.go`, with matching tests alongside the implementation.
- `web/embed.go` and `web/assets/`: embedded browser assets and their Go handler.
- `scripts/`: repeatable asset preparation and real-server integration tooling.
- `tests/unit/` and `tests/e2e/`: JavaScript unit tests and browser coverage.
- `Dockerfile`, `.goreleaser.yml`, and `.github/workflows/`: container packaging,
  binary packaging, and automation respectively.

The command starts the server; the server uses the engine and embedded web
handler. Keep the engine independent of HTTP and browser concerns. Backend
packages live under `internal/` because they are application internals, not a
public Go library. Keep related Go tests next to their package rather than in
the JavaScript test directories.

Add new HTTP features in focused files in `internal/server/`, torrent behavior
in `internal/engine/`, and browser features in `web/src/`. Keep build and
integration orchestration in `scripts/`; use the root npm commands rather than
depending on script working directories. Do not edit vendored Video.js assets
manually.

Browser modules separate application orchestration (`app.js`), library request
ownership and bounded caching (`library-store.js`), search filters and request
ownership (`search.js`), category metadata and hierarchy (`search-categories.js`),
keyed DOM updates (`dom.js`),
file icons (`icons.js`), and media playback (`player.js`). Keep file classification
in `utils.js` so icons and playable extensions agree. SVG elements must use the
SVG namespace. Library requests are coalesced and serialized; preserve generation
guards and cancellation when changing navigation, refresh, or sorting. Common
actions stay direct, while destructive and advanced options use inline
disclosures. Destructive actions then use a native confirmation dialog so users
can confirm or recover from errors without leaving their browsing position.
Keep advanced settings and ordinary browsing inline.

Search categories must come from native provider filters or trustworthy metadata,
never title or extension guessing. Do not maintain category blocklists or hide
adult categories. Advertise complete available provider taxonomies with stable
IDs; preserve native subcategories instead of flattening everything into common
groups. Keep capabilities aligned with adapters and isolate category-dependent
cache entries. Unfiltered searches must retain every provider and valid results
with unknown or missing category metadata. Preserve source/magnet validation and
resource bounds independently of category selection. Preserve submitted
query/filter snapshots across pagination and reject late responses after filter
changes.

Build the executable with `go build -o cloud-torrent ./cmd/cloud-torrent`, the
container with `docker build -t cloud-torrent .`, and release snapshots with
`goreleaser build --snapshot --config .goreleaser.yml`. Generated `dist/`,
`test-results/`, and `tests/.browser-work/` directories are not source folders.

Keep server snapshots detached from mutable engine state. Never serve paths
outside the download root or use unvalidated filenames as shell commands.
Peer metadata must pass identity/path validation and alias reconciliation before
the engine marks it ready for persistence or data transfer. Keep both hybrid
identities usable after consolidation without releasing the surviving hash
registrations or deleting files.
FFmpeg is invoked directly, with bounded concurrency, a restricted input
demuxer/protocol list, and an already-open file served over a private loopback
URL. Preserve cancellation and temporary-cache cleanup when changing playback.
