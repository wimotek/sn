# SN — Commercial Anti-Counterfeit & GS1 Traceability Platform

Lightweight, high-performance single-binary anti-counterfeiting and traceability server built in Go + React (`go:embed`), inspired by OpenEPCIS 2.0, GS1 Digital Link Resolver, GenuProof, and HiPi-Trace.

## Production Highlights
- **Single Static Binary**: Go backend with embedded React/TypeScript/Tailwind SPA (`//go:embed`).
- **Dual-Mode Database**: SQLite3 (WAL + write-mutex anti-deadlock) and MySQL, with scheduled automated backups and retention pruning.
- **Dual-Layer Cache**: Redis primary with automatic circuit-breaker fallback to SQL Cache.
- **Cryptographic Anti-Forgery Codes**: Unpredictable CSPRNG + HMAC-SHA256 Crockford Base32 codes (`SN-XXXX-XXXX-XXXX-CC`) with O(1) check-digit interception before DB queries.
- **6-State Scan Verification**: `FIRST_GENUINE`, `REPEAT_SCAN`, `UNACTIVATED`, `FORGED`, `REVOKED`, `RATE_LIMITED`.
- **Automated Risk Control**: Flags high-risk alerts at `>= 2` GeoIP regions or `>= 4` distinct devices; enforces `30 req / 60s` sliding-window IP rate limit.
- **First-Run Setup Wizard**: Auto-triggered when `/data/config.json` is absent; locks atomically upon completion.
- **Integrations**: Built-in OIDC Provider + Wimotek/OAuth2 adapter, REST API, MCP JSON-RPC 2.0 (`/api/mcp`), HMAC Webhooks, GS1 Digital Link Resolver (`/01/:gtin/21/:serial`).

## Quick Deploy (Docker)
```bash
docker compose up -d --build
```
The image is built locally from the Go source; do not pull the legacy
`ghcr.io/wimotek/sn:latest` tag (its old shell entrypoint is broken).

- PID 1 is the static Go binary directly — no `entrypoint.sh`, no `openssl` runtime dependency.
- TLS bootstrap runs inside the process (`internal/config/tls.go`): `/app/sn` reads mounted host certificates (including Baota Panel `/www/server/panel/vhost/cert/<domain>` where `privkey.pem` is `root:root 0600`) into memory and fixes `/data` ownership, then drops privileges to UID/GID `10001:10001` (`SN_RUN_UID`/`SN_RUN_GID`) before starting the database or HTTP/HTTPS listeners.
- Data directory: `/data` (auto-chowned to `10001:10001` on startup)
- Certificates directory: `/certs:ro` (supports `fullchain.pem`/`privkey.pem`, `cert.pem`/`key.pem`, `certificate.pem`/`privateKey.pem`, `tls.crt`/`tls.key`, arbitrary `*.pem`/`*.crt` + `*.key`, or a single domain subdirectory; auto-generates a self-signed TLS cert in `/data/certs` if empty or unmounted). Set `SN_TLS_CN` to override the self-signed certificate common name.
- `.dockerignore` keeps `web/node_modules` out of the build context (host platform binaries would override `npm ci`'s Linux dependencies).
