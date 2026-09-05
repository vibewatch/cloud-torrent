# Contributing

## Local development

Use the Go version in `go.mod` and a current Node.js LTS release. The backend
embeds `static/files`, so rebuild/restart Go after changing frontend files.

```sh
npm ci
npm run build
go run . --host 127.0.0.1
```

The UI is plain JavaScript modules and CSS. `npm run build` copies the pinned
hls.js browser bundle and its license into `static/files/js/vendor`; commit those
generated assets along with the npm lockfile. Node.js is only needed to update
these assets or run frontend tests, not to build or run the Go application from
a checkout containing the vendored files.

## Regression coverage

```sh
go test ./...
go test -race ./engine ./server
go vet ./...
npm test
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
go test ./server -run 'TestMedia|TestAudio'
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
go test ./engine ./server -run '^$' -bench 'BenchmarkGetTorrents|BenchmarkFilesReady|BenchmarkReadinessViaSnapshot|BenchmarkHeapSampling' -benchmem -count=3
```

The synthetic torrent benchmarks cover an 8,192-piece file and 512 smaller files.
Compare both time and allocated bytes, not just allocation counts. The
snapshot-based readiness benchmark is the old access pattern using the current
snapshot implementation; compare it with the direct readiness path.
Heap benchmarks compare full runtime memory statistics with the heap-only metric.
These are per-operation measurements, not guarantees about total process RSS or
CPU under real peer traffic and transcoding.

Correctness coverage includes shared piece boundaries, empty files, overlapping
torrents, readiness without metadata, and media-cache limits across enumeration
batches. Browser regressions cover a collapsed 1,000-file transfer, focus retention,
inactive views, visibility-aware polling, and pending mutations during tab changes.

## Dependency updates

Go dependencies are resolved through Go modules; frontend dependencies use
`package-lock.json`. Remove unused dependencies instead of retaining legacy
frameworks. After changing hls.js, run `npm run build` to refresh the embedded
bundle and license.

Two transitive dependencies are deliberately pinned to their newest compatible
releases: `github.com/anacrolix/stm v0.5.0` and
`github.com/anacrolix/missinggo/v2 v2.10.0`. The newer STM removes `Settish.Iter`,
which the current DHT release uses; newer missinggo switches RoaringBitmap types
incompatibly with the current torrent release. Upgrade these together with
upstream fixes rather than accepting a broken build.

Release binaries target Linux, macOS, and Windows only.

## Implementation boundaries

- `engine/`: torrent lifecycle, file priorities, durable state, and snapshots.
- `server/`: authenticated HTTP API, rooted files, search, stats, and media jobs.
- `static/files/`: embedded interface and player; no remote runtime assets.
- `tests/`: UI utilities and browser coverage.

Keep server snapshots detached from mutable engine state. Never serve paths
outside the download root or use unvalidated filenames as shell commands.
FFmpeg is invoked directly, with bounded concurrency, a restricted input
demuxer/protocol list, and an already-open file served over a private loopback
URL. Preserve cancellation and temporary-cache cleanup when changing playback.
