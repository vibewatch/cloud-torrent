# Torrent engine

`torrent/` is the source distribution of
[`anacrolix/torrent`](https://github.com/anacrolix/torrent) at commit
`76452a2c8a2fd9c59d4d4f10fc3495723d538c7b`
(`v1.61.1-0.20260911233437-76452a2c8a2f`).
The root `go.mod` selects this local module for every build, including Docker
and releases. There is no second engine or runtime fallback.

This snapshot includes upstream fixes for excessive bencode nesting and raw
string lengths, unnecessary `.part` file operations when part files are disabled,
and duplicate tracker URLs within a tier. These fixes also apply to v1 torrents.
The decoder's default nesting limit is 64 containers. uTP now comes through
`anacrolix/go-utp`, retaining libutp for cgo builds and the pure-Go implementation
for `CGO_ENABLED=0`. The new request-stealing grace remains disabled by default;
this update does not introduce a download-scheduling tuning change.

The upstream MPL-2.0 license and source notices are retained. Local changes:

- `client.go`: snapshot the v1/v2 identities under the client read lock before
  outgoing handshakes. Hybrid metadata can otherwise race with both encrypted
  and unencrypted negotiation. Honor the initial download/upload policy inside
  torrent construction, before peers can observe the new handle.
- `piece.go`: defer initial v2 piece-completion callbacks until metadata/request
  state is initialized. `onSetInfo` performs the initial completion checks and
  hash scheduling. Refresh pending/request state when a previously missing v2
  piece hash arrives.
- `torrent.go` and `torrent-piece-request-order.go`: check request-order
  consistency after bulk priority changes, not during intermediate updates.
  Pending v2 pieces without hashes still require peers but cannot yet enter the
  data request order; compare only pieces with known hashes.
- `torrent.go`: reject metadata whose digest or format does not match the
  requested identities, refresh learned alias registrations, and only remove
  registrations owned by the closing torrent.
- `t.go`: atomically release a duplicate hybrid handle and retain the survivor's
  hash registrations. This does not delete downloaded files.
- `t.go` and `torrent.go`: guard `Torrent.Name()` / `setDisplayName` with a
  read-write mutex so concurrent status snapshots cannot race with asynchronous
  magnet display-name or metadata updates.
- `tracker/http/client.go`: verify HTTPS tracker certificates and hostnames.
  Untrusted certificates are rejected instead of silently disabling TLS
  authentication. `internal/engine/outbound_test.go` covers the rejection.
- `sources.go`: bound HTTP metainfo sources to 8 MiB and 30 seconds, including
  the decoder's declared-string allocation limit. Regression coverage lives
  in `sources_limits_test.go`.

Regression coverage is in `internal/engine/v2_test.go`: pure-v2 and hybrid
metadata, metadata exchange from v2-only magnets, file selections, verified
loopback transfers, padded file boundaries, encrypted/plain handshakes,
persistence/restart, and direct upstream initialization. `review_test.go` covers
incorrect metadata, full-hash collisions, alias consolidation, late checkpoints,
and real transfers through separately added v1/v2 magnets. The upstream decoder,
storage, tracker and uTP regression tests are retained in this source copy.
`internal/server/torrent_decode_test.go` also exercises decoding limits and
recovery through the application's torrent-upload API. Run both
`go test -race ./internal/engine -run 'TestV2|TestReview' -count=3` and
`CGO_ENABLED=0 go test ./internal/engine -run 'TestV2|TestReview' -count=15`
after changing this copy. Compare against the pinned upstream source when
updating it, and remove local changes once equivalent upstream fixes are available.
