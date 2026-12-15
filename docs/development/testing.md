# Testing Pyramid, Benchmarks & CI

**[简体中文](testing.zh-CN.md)** · **[<- Developer Setup](setup.md)** · **[Docs Hub](../README.md)**

Cloud Torrent validates changes across five complementary layers—from sub-second unit checks and Go race/fuzz suites to unmocked FFmpeg + Chromium integration tests.

```mermaid
flowchart TB
    L1["1. Static Analysis\ntsc --noEmit · go vet ./..."]
    L2["2. Fast Unit & Race Suites\nnpm test (tsx) · go test -race -count=1 ./..."]
    L3["3. Protocol Fuzzing & Microbenchmarks\nFuzzED2KProtocolParsers · FuzzMediaBinaryAndSubtitleParsers · -benchmem"]
    L4["4. Unmocked Real-Media Integration\nnpm run test:integration (Go binary + real FFmpeg + Chrome)"]
    L5["5. Full Playwright Browser Matrix\nnpm run test:e2e (500+ specs · desktop & mobile · en & zh-CN)"]
    L1 --> L2 --> L3 --> L4 --> L5
```

---

## 1. Quick Command Reference

| Layer | Command | What It Verifies |
| --- | --- | --- |
| **Frontend Build & Typecheck** | `npm run build` | Strict `tsc --noEmit`, font/license prep (`scripts/build-web.mjs`), Vite production bundle into `web/assets/`. |
| **Frontend Unit & Governance Tests** | `npm test` | `tsx --test tests/unit/*.test.mjs`: CSS design-system token enforcement (no native `prompt`/`confirm`/`alert`, canonical breakpoint whitelist, SVG close icons, Web↔Flutter token parity), `zh-CN` i18n parity, bilingual docs & link checks (`docs.test.mjs`), PGS WASM decoding, `MediaCapabilities` MSE separation, SHA-1 transfer hashing, subtitle conversion, custom search history, and telemetry sanitization. |
| **Go Static & Race Suite** | `go vet ./... && go test -race -count=1 ./...` | All 6 Go packages (`cmd/cloud-torrent`, `internal/ed2k`, `internal/engine`, `internal/netpolicy`, `internal/server`, `web`) with zero data races permitted and coverage summary in CI. |
| **Flutter Mobile Suite** | `cd mobile && flutter analyze --fatal-infos && flutter test --coverage` | Static analysis (zero info/warnings allowed), model/API/token-parity unit tests, and widget tests for Downloads, Discover, and Resource Search screens. |
| **Playwright E2E Matrix** | `npm run test:e2e` | Deterministic fixture-backed browser suite split by domain (`tests/e2e/*.spec.mjs`) covering desktop (`1280×900`) & mobile (`390×844` / `320px`), `en` & `zh-CN`, Light/Dark themes, sticky headers, custom search history, keyboard/popover geometry, transfers, search, Watchlist, Media Library, and Studio player. |
| **Real-Server Integration** | `npm run test:integration` | Generates synthetic 16s MP4/MKV/FLAC/subtitle fixtures via real `ffmpeg`, builds & launches the Go binary on temp ports, verifies `/metrics`, `/api/telemetry`, security headers, unmocked Chrome playback/import/shutdown (`SIGTERM`), and cleans up automatically. |

---

## 2. Targeted Selectors While Iterating

Run the smallest test selector covering your change before running full suites:

```sh
# Focused Go tests
go test -race ./internal/server -run 'TestMedia|TestAudio|TestImport'
go test -race ./internal/engine -run 'TestStorage|TestScheduler'
go test -race ./internal/ed2k -run 'TestPeer|TestHash'

# Focused Node unit file
npx tsx --test tests/unit/design-system.test.mjs

# Focused Playwright E2E spec or pattern (override browser via CHROME_PATH)
CHROME_PATH=/path/to/chrome npm run test:e2e -- tests/e2e/ui-player-commercial.spec.mjs -g 'player|subtitle'

# Forward Playwright flags to real-server integration
npm run test:integration -- --workers=1
```

> **Safety rule:** Never point mutation tests at a production Cloud Torrent instance or real user downloads. All tests use isolated `t.TempDir()` or temporary directories cleaned on exit.

---

## 3. Fuzzing, Benchmarks & Low-Memory Checks

### Protocol & Binary Fuzzing

Fuzz untrusted wire parsers (eD2K protocol/links, Matroska EBML & MP4 `moov` virtual audio rewriters, and subtitle charset/ASS converters):

```sh
go test ./internal/ed2k -fuzz=FuzzED2KProtocolParsers -fuzztime=15s
go test ./internal/server -fuzz=FuzzMediaBinaryAndSubtitleParsers -fuzztime=15s
```

### Performance Microbenchmarks

Benchmark synthetic 8,192-piece / 512-file torrent snapshots, direct readiness checks, and heap sampling (compare both ns/op and B/op):

```sh
go test ./internal/engine ./internal/server -run '^$' \
  -bench 'BenchmarkGetTorrents|BenchmarkGetTorrentSummaries|BenchmarkGetTorrentFiles|BenchmarkFilesReady|BenchmarkReadinessViaSnapshot|BenchmarkHeapSampling' \
  -benchmem -count=3
```

### Low-Memory Profile Verification

When changing torrent resource profiles or piece caches, verify engine & server tests under constrained heap budgets:

```sh
GOMEMLIMIT=128MiB go test ./internal/engine ./internal/server
GOMEMLIMIT=256MiB go test ./internal/engine ./internal/server
```

### Live Upstream Smoke Tests (Opt-In)

Live internet provider tests are skipped by default in CI and can be enabled manually:

```sh
CLOUD_TORRENT_LIVE_SEARCH=1 go test -v ./internal/server -run TestLiveSearch
CLOUD_TORRENT_LIVE_POSTERS=1 go test -v ./internal/server -run TestLivePoster
```

---

## 4. What CI & Container Checks Validate

GitHub Actions (`.github/workflows/`) enforces:

1. **Go verification:** `go vet ./...`, full `go test -race ./...`, and reachable Go vulnerability checks.
2. **Frontend verification:** `npm ci`, `npm run build` (asserting `web/assets/` matches committed files), `npm test`, and dependency advisory checks.
3. **Browser suites:** Both deterministic Playwright E2E (`npm run test:e2e`) and unmocked real-media integration (`npm run test:integration`, including clean `SIGTERM` shutdown).
4. **Container & release checks:** Rejects hardcoded defaults on BuildKit `TARGETOS`/`TARGETARCH`, inspects actual binary architecture inside multi-arch images, and verifies `ffmpeg`, `ffprobe`, fonts, `/readyz` healthcheck, and non-root execution (`10001:10001`).
