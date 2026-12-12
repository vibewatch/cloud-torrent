# Security Policy

## Supported Versions

Cloud Torrent is maintained as a single-track rolling release (`0.1.x`). Security fixes are applied to `main` and shipped in the latest tagged release.

| Version | Supported |
| --- | --- |
| Latest `0.1.x` (`v0.1.86`+) | Yes |
| Older `0.1.x` releases | Upgrade to latest |

---

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for suspected security vulnerabilities.

1. Use **GitHub Private Vulnerability Reporting** (`Security` -> `Advisories` -> `Report a vulnerability` on `vibewatch/cloud-torrent`) whenever enabled.
2. Include:
   - The Cloud Torrent version (`./cloud-torrent --version` or `/api/diagnostics`).
   - Affected endpoint, protocol parser, or configuration option.
   - Step-by-step reproduction instructions or a minimal proof of concept.
   - Expected security impact (e.g., SSRF, path traversal, credential disclosure, auth bypass).
3. You can expect an initial acknowledgement within **72 hours** and a remediation/disclosure timeline once triaged.

---

## Deployment Trust Model

Cloud Torrent is designed for **single-user or trusted-household self-hosting**:

- **Authentication:** Enable `--auth "user:strong-password"` (or `AUTH` via a `0600` environment file) on any instance reachable beyond `127.0.0.1`. Credentials are verified using constant-time SHA-256 comparison (`crypto/subtle.ConstantTimeCompare`).
- **Transport Encryption:** Always terminate TLS via `--cert-path`/`--key-path` or an HTTPS reverse proxy (Nginx, Caddy, Traefik) before exposing Cloud Torrent over an untrusted network.
- **Unauthenticated Health Probes:** Only `GET`/`HEAD /healthz` and `/readyz` bypass Basic Auth so container orchestrators and load balancers can probe liveness/readiness without credentials. Neither endpoint exposes filenames, paths, titles, or secrets.
- **Same-Origin Write Guard:** All non-`GET`/`HEAD` requests validate `Sec-Fetch-Site`, `Origin`, and `Referer` against the request `Host` header to block browser CSRF. Reverse proxies **must** preserve the original `Host` header (`proxy_set_header Host $http_host;`).

---

## Built-In Defense-in-Depth Controls

Cloud Torrent enforces multiple layered controls in Go (`CGO_ENABLED=0`) and browser code:

### 1. Outbound SSRF & Proxy Protection (`internal/netpolicy`, `internal/server/outbound_proxy.go`)

- **Public Unicast Enforcement:** All outbound HTTP(S) downloads, `.torrent` URLs, WebSeeds, RSS/subscription feeds, custom indexers, metadata/poster proxies, subtitle downloads, and notification webhooks enforce `internal/netpolicy`.
- **DNS Validation & IP Pinning:** Hostnames are resolved before dialing and connected directly by validated IP to prevent DNS rebinding. Loopback, RFC 1918 private networks, link-local / cloud metadata (`169.254.169.254`), CGNAT (`100.64.0.0/10`), multicast, IPv6 zone IDs, RFC 2765 SIIT (`::ffff:0:0:0/96`), single-label hostnames, non-canonical numeric/octal/hex IPv4 forms (`127.1`, `0177.0.0.1`), and local suffixes (`.localhost`, `.local`, `.localdomain`, `.internal`, `.home.arpa`, `.arpa`, `.lan`, `.intranet`, `.corp`, `.private`) are rejected.
- **Outbound Proxy Enforcement:** When `OUTBOUND_PROXY` / Settings outbound proxy is configured (`http://`, `https://`, `socks5://`, `socks5h://`):
  - `http`, `https`, and `socks5h` transports wrap requests in `publicHostRoundTripper`, validating `netpolicy.ValidatePublicHost` on the initial request and every redirect hop so proxies cannot be abused to pivot into internal or loopback services.
  - `socks5` wraps dialing with `netpolicy.WrapDialContext` for local DNS validation and IP pinning before tunneling.
- **Subtitle Download Allowlists:** Online subtitle fetches restrict download URLs to verified HTTPS origins (for example, ASSRT downloads are restricted to HTTPS `assrt.net` / `*.assrt.net` / `assrt.org` / `*.assrt.org` without explicit ports or userinfo).

### 2. Credential Isolation & Secret Redaction

- **Masked API Responses:** `GET /api/integrations` returns only masked previews (`configured`, `source`, `preview`) for API keys, tokens, proxy URLs, custom indexer credentials, and notification webhooks/secrets—never full saved secrets.
- **Origin-Bound Custom Indexer Credentials:** Stored custom indexer `APIKey` and `Cookie` values are bound to the indexer's exact `(scheme, host, effectivePort)` origin (`sameCustomIndexerOrigin`). Changing an indexer's URL origin on save clears stored credentials, and `POST /api/integrations/test` refuses to reuse stored secrets against a different origin.
- **Transport Error Sanitization:** Upstream transport failures (`*url.Error`) from notifications (Telegram bot tokens, Bark keys, Feishu/WeCom/custom webhooks), custom indexers (`apikey`/`passkey` query params), ASSRT (`?token=`), and proxy tests are sanitized before writing to server logs or HTTP responses.
- **Webhook Integrity:** Custom notification webhooks support HMAC-SHA256 signing via `X-CloudTorrent-Signature: sha256=<hex>`.
- **Zero-PII Diagnostics:** `/api/diagnostics` exports aggregate operational counters and versions only—never disk paths, media titles, magnets, IP addresses, or credentials.

### 3. Filesystem, Transfer & Media Sandbox

- **Isolated Storage Roots:** `config`, `downloads`, and `media` must resolve (after `filepath.EvalSymlinks`) to three separate, non-overlapping absolute directories.
- **Path & Symlink Confinement:** Relative paths reject `..` traversal, hidden segments, and symlinks. External transfer stream opens verify `os.SameFile(lstatInfo, openInfo)` to prevent symlink TOCTOU races. Torrent metainfo file paths are validated at engine storage initialization *before* zero-length files can be created.
- **Token-Bound Imports & Quarantine Deletion:** Organized imports require a read-only preview and cryptographic confirmation token verified against source fingerprints with zero target overwrites. Deletions quarantine files into per-volume `.cloud-torrent/deleting/` before background removal.
- **Media Subprocess Hardening:** `ffprobe`/`ffmpeg` invocations restrict inputs via `-protocol_whitelist http,tcp`, strict `-format_whitelist`, `-max_alloc 268435456`, bounded stdout/stderr buffers, and context timeouts.

### 4. HTTP Server & Browser Hardening

- **Response Headers:** Strict `Content-Security-Policy` (`default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`, and `Cache-Control: no-store` on `/api/*`.
- **Resource Limits:** `32 KiB` max header size, `10s` `ReadHeaderTimeout`, `30s` request body deadline, and `8 MiB` max request body cap (tighter `16 KiB`–`64 KiB` caps on JSON config/test routes).
- **Non-Root Container & Supply Chain:** Official container images run as UID/GID `10001:10001` with BuildKit SBOM + provenance attestations. CI runs `go test -race`, `go vet`, `govulncheck`, `npm audit --audit-level=high`, and Go protocol fuzzing.

---

## Operator Hardening Checklist

Before exposing Cloud Torrent in production, verify every item:

- [ ] Bind the binary to `127.0.0.1` (`--host 127.0.0.1`) behind an HTTPS reverse proxy, or provide `--cert-path` + `--key-path`.
- [ ] Configure a strong `--auth` credential via a root-owned `0600` `EnvironmentFile` (avoid putting passwords directly in world-readable command lines or git repositories).
- [ ] Run as a dedicated non-root user (`cloud-torrent`, UID `10001` in Docker) with separate `/config`, `/downloads`, and `/media` volumes.
- [ ] Restrict `config/state/integrations.json` and `config/cloud-torrent.json` permissions to the service user (`0600`/`0700` directory).
- [ ] Expose only the required firewall ports (`443/tcp` at proxy; `50007/tcp+udp` for BitTorrent; `50008/tcp+udp` for eD2K HighID + KAD v2 UDP if using eD2K/KAD).
- [ ] Review [Production Operations & Hardening Guide](docs/guide/production-operations.md) for hardened Docker Compose, `systemd`, reverse proxy, backup, and upgrade procedures.
