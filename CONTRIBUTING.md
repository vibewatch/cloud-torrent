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

### UI standards

Use the semantic tokens in `web/src/tokens.css`, not one-off font sizes or weights.
Sizes are rem-based and follow the browser's default text size (values below
assume 16px). Use 400/500/600/700 for normal, control, emphasized, and strong text.

| Role | Token | Default size |
| --- | --- | --- |
| Selected media / detail title | `--text-display` | 24px |
| Page / section heading | `--text-heading` | 20px |
| Subheading | `--text-title` | 16px |
| Body / list title | `--text-body` | 14px |
| Buttons / dropdown triggers and options / segmented choices | `--text-control` | 14px |
| Field labels / supporting descriptions | `--text-meta` | 13px |
| Badges / secondary data / mobile navigation | `--text-caption` | 12px |

Controls use a 1.4 line height, body text 1.5, and headings 1.25. Long synopses
may use 1.6. Compact buttons reduce padding and height, **not** font size.
Default controls are 40px high; compact controls are 32px. Mobile controls use
44px; text inputs use 16px to avoid iOS focus zoom. Video.js retains its internal
em-based icon geometry; player text and popup choices use the same rem tokens.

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
