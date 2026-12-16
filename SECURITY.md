# Security Policy

## Supported Versions

Cloud Torrent is maintained as a single-track rolling release (`0.1.x`). Security fixes are applied to `main` and shipped in the latest tagged release.

| Version | Supported |
| --- | --- |
| Latest `0.1.x` (`v0.1.124`+) | Yes |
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

Cloud Torrent is designed for **self-hosted personal and trusted-household deployments**:

- **Safe Default Binding:** When authentication is disabled, Cloud Torrent defaults to listening on `127.0.0.1` unless `--host` or `--allow-unauthenticated-public` is explicitly set.
- **Authentication Modes:** Supports `--auth-file` / `AUTH_FILE` (`0600` file with `user:password` or `user:pbkdf2-sha256$...` 210k-iteration PBKDF2-HMAC-SHA256 hash), First-Run `--setup-mode` (15-minute one-time Setup Token printed to server logs), local break-glass CLI (`cloud-torrent auth reset-admin` / `hash-password`), **OAuth 2.0 / OIDC (Authorization Code + PKCE `S256` + RS256/ES256 JWKS verification + strict default-deny allowlist)**, **Reverse-Proxy Forward-Auth** (`--auth-proxy-header` + `--auth-proxy-secret` or **Cloudflare Access RS256 JWKS** verification), **zero-SMTP Admin Email Invites**, and **Scoped Bearer Tokens** (`device`, `api`, `fleet`, `metrics`).
- **4-Role RBAC & Persistent Revocable Sessions:** Enforces `admin`, `member`, `viewer`, and `kid` capability boundaries with server-signed `HttpOnly` `ct_session` (`jti`-tracked in encrypted `state/sessions.json` with immediate `/api/auth/logout` and `/api/auth/logout-all` revocation), signed `ct_profile`/`X-Profile-Token` family profile tokens, non-admin `/api/state` path redaction, and per-user `allowedLocations` media isolation.
- **Trusted Reverse Proxies:** `X-Forwarded-For`, `X-Forwarded-Proto`, and `X-Forwarded-Host` are honored only from configured `--trusted-proxies` CIDRs (default `127.0.0.1/32,::1/128`), and `--public-url` pins the canonical HTTPS origin for OAuth callbacks, signed M3U streams, invites, and mobile pairing QR codes.
- **Transport Encryption:** Always terminate TLS via `--cert-path`/`--key-path` or an HTTPS reverse proxy (Nginx, Caddy, Traefik) before exposing Cloud Torrent over an untrusted network.
- **Unauthenticated Health Probes:** Only `GET`/`HEAD /healthz` and `/readyz` bypass authentication so container orchestrators and load balancers can probe liveness/readiness without credentials. Neither endpoint exposes filenames, paths, titles, or secrets.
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

### 2. Credential Isolation, Encrypted State & Secret Redaction

- **AES-256-GCM Encryption at Rest:** Sensitive state files (`config/state/integrations.json`, `fleet-nodes.json`, `sync-providers.json`, `users.json`, `sessions.json`, `tokens.json`) are encrypted automatically on disk using AES-256-GCM (`internal/server/secret_box.go`) with a `0600` master key (`STATE_ENCRYPTION_KEY` / `--state-key-file` / auto-generated `state/.master.key`), with seamless zero-loss migration from legacy plaintext JSON.
- **Hashed Tokens & PINs:** API/Device/Fleet/Metrics Bearer tokens and one-time invite/setup/pairing codes are stored exclusively as SHA-256 hashes; passwords and family profile PINs use 210,000-iteration PBKDF2-HMAC-SHA256 with per-IP brute-force rate limiting.
- **Masked API Responses:** `GET /api/integrations` returns only masked previews (`configured`, `source`, `preview`) for API keys, tokens, proxy URLs, custom indexer credentials, and notification webhooks/secrets—never full saved secrets.
- **Fleet & DLNA Outbound Confinement:** Fleet peer `baseUrl` strictly rejects path/query/fragment/userinfo and enforces `netpolicy` IP pinning (optional `--allow-private-fleet` CIDR allowlist while unconditionally blocking loopback and cloud metadata `169.254.0.0/16`) with redirects disabled. DLNA cast restricts HTTP calls strictly to RFC1918/ULA LAN IPs with same-origin `<controlURL>` validation.
- **Origin-Bound Custom Indexer Credentials:** Stored custom indexer `APIKey` and `Cookie` values are bound to the indexer's exact `(scheme, host, effectivePort)` origin (`sameCustomIndexerOrigin`). Changing an indexer's URL origin on save clears stored credentials, and `POST /api/integrations/test` refuses to reuse stored secrets against a different origin.
- **Transport Error Sanitization:** Upstream transport failures (`*url.Error`) from notifications (Telegram bot tokens, Bark keys, Feishu/WeCom/custom webhooks), custom indexers (`apikey`/`passkey` query params), ASSRT (`?token=`), and proxy tests are sanitized before writing to server logs or HTTP responses.
- **Webhook Integrity:** Custom notification webhooks support HMAC-SHA256 signing via `X-CloudTorrent-Signature: sha256=<hex>`.
- **Zero-PII Diagnostics:** `/api/diagnostics` and `/api/telemetry/summary` require admin privileges and export aggregate operational counters only—never disk paths, media titles, magnets, IP addresses, or credentials.

### 3. Filesystem, Transfer & Media Sandbox

- **Isolated & Confined Storage Roots:** `config`, `downloads`, and `media` must resolve (after `filepath.EvalSymlinks`) to three separate, non-overlapping absolute directories. Sensitive host/system directories (`/etc`, `/proc`, `/sys`, `/root`, `.ssh`/`.aws`/`.gnupg`/`.kube`/`.docker`/`.config`, and the exact user home directory) are always rejected, and operators can enforce strict allowlists with `--allowed-roots` and `--lock-storage-paths`.
- **Path & Symlink Confinement:** Relative paths reject `..` traversal, hidden segments, and symlinks. External transfer stream opens verify `os.SameFile(lstatInfo, openInfo)` to prevent symlink TOCTOU races. Torrent metainfo file paths are validated at engine storage initialization *before* zero-length files can be created.
- **Token-Bound Imports & Quarantine Deletion:** Organized imports require a read-only preview and cryptographic confirmation token verified against source fingerprints with zero target overwrites. Deletions quarantine files into per-volume `.cloud-torrent/deleting/` before background removal.
- **Media Subprocess Hardening:** All `ffprobe`/`ffmpeg` invocations—including playback, previews, subtitles, trickplay sprites, and offline packs—open media via `openDownloadRoot`, serve inputs over a tokenized loopback HTTP source, and enforce `-protocol_whitelist http,tcp`, strict `-format_whitelist`, `-max_alloc 268435456`, concurrency semaphores, disk-budget guards, and context timeouts.

### 4. HTTP Server, Mobile Client & Supply Chain Hardening

- **Response Headers:** Strict `Content-Security-Policy` (`default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`, `Permissions-Policy`, HTTPS-aware `Strict-Transport-Security`, and `Cache-Control: no-store` on `/api/*`.
- **Resource Limits:** `32 KiB` max header size, `10s` `ReadHeaderTimeout`, `30s` request body deadline, `8 MiB` max request body cap, Range-independent share-link `MaxViews` accounting, and per-IP rate limiting on login, profile PIN verification, device pairing, and public share links.
- **Mobile Client Hardening (`mobile/`):** Credentials and Bearer tokens are stored in OS Keychain/Keystore (`FlutterSecureStorage`); incoming `cloudtorrent://`, `magnet:`, `ed2k:`, and `.torrent` deep links are queued while biometric-locked and require explicit confirmation dialogs; Android disables `allowBackup` and restricts cleartext via `network_security_config.xml`; iOS disables `NSAllowsArbitraryLoads` while keeping `NSAllowsLocalNetworking`.
- **Non-Root Container & Supply Chain:** Official container images run as UID/GID `10001:10001` with BuildKit SBOM + provenance attestations, CI runtime container smoke tests, Trivy `CRITICAL` vulnerability scanning, error-blocking CodeQL SARIF analysis, `go test -race`, `go vet`, `govulncheck`, and `npm audit --audit-level=high`.

---

## Operator Hardening Checklist

Before exposing Cloud Torrent in production, verify every item:

- [ ] Bind the binary to `127.0.0.1` (`--host 127.0.0.1`) behind an HTTPS reverse proxy, set `--public-url` and `--trusted-proxies`, or provide `--cert-path` + `--key-path`.
- [ ] Enable authentication via `--setup-mode`, `--auth-file` (`0600` PBKDF2 file), OIDC (`--oidc-*`), or verified Forward-Auth (`--auth-proxy-secret` / `--cf-access-*`).
- [ ] Lock runtime storage boundaries with `--allowed-roots` and `--lock-storage-paths`.
- [ ] Run as a dedicated non-root user (`cloud-torrent`, UID `10001` in Docker, or `deploy/systemd/cloud-torrent.service` / `security-dropin.conf`) with separate `/config`, `/downloads`, and `/media` volumes.
- [ ] Expose only the required firewall ports (`443/tcp` at proxy; `50007/tcp+udp` for BitTorrent; `50008/tcp+udp` for eD2K HighID + KAD v2 UDP if using eD2K/KAD).
- [ ] Review [Production Operations & Hardening Guide](docs/guide/production-operations.md) and the versioned templates under `deploy/` for hardened Docker Compose, `systemd`, canary fleet deployment, backup, and upgrade procedures.
