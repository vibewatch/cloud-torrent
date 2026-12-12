# Contributing

**[简体中文](CONTRIBUTING.zh-CN.md)** · **[Documentation Hub](docs/README.md)** · **[Security Policy](SECURITY.md)** · **[Developer Setup](docs/development/setup.md)** · **[Testing Guide](docs/development/testing.md)**

Contributions are welcome. Cloud Torrent is an actively developed **single-binary Go + React 19** application—prefer clean, direct designs over backward-compatibility shims or dead code.

## Local Quick Start

Use the Go version in `go.mod` and a current Node.js LTS release:

```sh
npm ci
npm run build
go run ./cmd/cloud-torrent --host 127.0.0.1
```

During frontend work, run `npm run dev` in a second terminal to proxy API calls to the Go server on port `3000` without rebuilding Go on every edit. Before committing frontend changes, always run `npm run build` and commit the refreshed `web/assets/` bundle so pure-Go builds work from a fresh checkout.

## Essential Contributor Guides

Detailed engineering specs live under `docs/` to keep each reference concise:

1. **[Developer Setup & Invariants](docs/development/setup.md)** — Repository layout, domain authority table, durability/locking contracts, dependency pins, and patch versioning (`0.1.N`).
2. **[Product UX & Design System](docs/design/design-system.md)** — `web/src/tokens.css` rules (14px control floor), Calm UI error gate, minimal player OSD, and English/Chinese terminology pairs.
3. **[System Architecture Overview](docs/architecture/overview.md)** — Multi-protocol engines (BT/eD2K/KAD/HTTP), provider capacity reservation, canonical import pipeline, client-first GPU/DSP/PGS playback, and SSRF/credential trust boundaries.
4. **[Testing & QA Guide](docs/development/testing.md)** — Go unit/race/fuzz/benchmark commands, Node unit tests, Playwright E2E matrix, and unmocked FFmpeg integration tests.
5. **[Security Policy](SECURITY.md)** & **[Production Operations Guide](docs/guide/production-operations.md)** — Defense-in-depth security invariants (`netpolicy`, proxy SSRF, credential isolation) and production deployment standards.

## Pre-Commit Verification Checklist

```sh
npm run build
npm test
go vet ./...
go test -race -count=1 ./...
npm run test:e2e
npm run test:integration
```

- Keep UI strings bilingual (`web/src/zh-CN.ts`) and keep corresponding English + `zh-CN` docs in sync.
- Commit updated `web/assets/` whenever `web/src/`, `web/public/`, or frontend dependencies change.
- Add focused regression tests covering new or fixed behavior; never commit generated artifacts (`dist/`, `test-results/`, `tests/.browser-work/`).
