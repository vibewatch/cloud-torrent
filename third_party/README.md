# Torrent engine

`torrent/` is the source distribution of
[`anacrolix/torrent`](https://github.com/anacrolix/torrent) at commit
`a8a1940010b18bbb9d7e345635717bbc9df52d58`
(`v1.64.1-0.20261204003500-a8a1940010b1`, `v1.64.0` + 24 post-release fixes).
The root `go.mod` selects this local module for every build, including Docker
and releases. There is no second engine or runtime fallback.

This snapshot includes upstream `v1.62.0`–`v1.64.0` and subsequent fixes:
per-domain client locks, per-torrent rate limiters, `Torrent.Reannounce`,
`coder/websocket` replacing `gorilla/websocket`, HTTPS tracker TLS certificate
verification by default, bounded HTTP metainfo source size and timeouts,
handshake infohash snapshotting, initial `DisallowDataUpload`/
`DisallowDataDownload` enforcement, v2 single-file torrent handling, pending
piece updates before completion callbacks, O(N) `allFilePiecesComplete` scans,
storage path/symlink/padding-file safety checks, and dormant announcer timer
fixes. uTP comes through `anacrolix/go-utp`, retaining libutp for cgo builds
and the pure-Go implementation for `CGO_ENABLED=0`.

The upstream MPL-2.0 license and source notices are retained. Local changes:

- `piece.go`: defer initial v2 piece-completion callbacks until metadata/request
  state is initialized (`gotMetainfoC`). Refresh pending/request state when a
  previously missing v2 piece hash arrives.
- `torrent.go` and `torrent-piece-request-order.go`: check request-order
  consistency after bulk priority changes (`updatingPiecePriorities`), not
  during intermediate updates, and guard against closed or pre-metadata states.
- `torrent.go`: reject metadata whose digest or format (`HasV1`/`HasV2`) does
  not match the requested identities, refresh learned alias registrations, avoid
  evaluating `canonicalShortInfohash()` when `bestName()` is already available,
  and only remove registrations owned by the closing torrent.
- `t.go`: add `DropDuplicate` to atomically release a duplicate hybrid handle
  while retaining the survivor's hash registrations without deleting downloaded
  files, and take the client read lock in `Torrent.Name()` around `t.name()`.
- `storage/` (`file-client.go`, `file-io.go`, `file-io-classic.go`,
  `file-io-mmap.go`, `file-piece.go`): add `NewFileClientOpts.ReleaseCompletedFiles`
  to flush and evict cached writers/mmaps once every piece touching a file is
  verified (while retaining active readers and reopening completed files on
  demand), and treat early-ending `GetPieceCompletionRange` iterators as
  incomplete.

Regression coverage is in `internal/engine/v2_test.go` (pure-v2 and hybrid
metadata, metadata exchange from v2-only magnets, file selections, verified
loopback transfers, padded file boundaries, encrypted/plain handshakes,
persistence/restart, and direct upstream initialization),
`internal/engine/review_test.go` (incorrect metadata, full-hash collisions,
alias consolidation, late checkpoints, and real transfers through separately
added v1/v2 magnets), `internal/engine/storage_test.go` (`ReleaseCompletedFiles`),
`internal/engine/outbound_test.go` (private-destination blocking and HTTPS
tracker TLS certificate rejection), and `internal/server/torrent_decode_test.go`
(decoding limits and recovery through the upload API). Run
`go test -race github.com/anacrolix/torrent/storage`,
`go test -race ./internal/engine -run 'TestV2|TestReview' -count=3`, and
`CGO_ENABLED=0 go test ./internal/engine -run 'TestV2|TestReview' -count=15`
after changing this copy. Compare against the pinned upstream source when
updating it, and remove local changes once equivalent upstream fixes are available.
