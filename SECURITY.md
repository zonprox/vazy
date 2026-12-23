# Security Policy

## Supported Versions

Security fixes target the latest release and the `main` branch of **Vazy**.

| Version | Supported |
| :--- | :---: |
| Latest (`0.1.x` / `main`) | Yes |
| Older releases | Best-effort (please upgrade) |

## Security Architecture

- **Atomic First-Run Admin Bootstrap:** Zero default credentials. The sole operator account (`admin_accounts.id = 1`) is created atomically inside a SQLite `BEGIN IMMEDIATE` transaction, hashed with **Argon2id** (16-byte CSPRNG salt, constant-time verification with equivalent timing work on unknown usernames). Once initialized, `/api/v1/setup/*` permanently fails closed. Non-loopback deployments require a one-time 24-character CSPRNG setup code printed once to container stdout.
- **Session, CSRF & Bot-Abuse Defense:** Operator sessions use `HttpOnly; SameSite=Strict; Path=/` cookies (`__Host-` prefix over HTTPS), rotate on login and password changes, and emit `Clear-Site-Data` on logout. All mutations enforce Fetch Metadata (`Sec-Fetch-Site`), strict `Content-Type: application/json`, and `Origin` allowlists (including `/api/v1/events` WebSocket upgrades — never tokens in query strings). Optional **Cloudflare Turnstile** verifies explicit-render tokens server-side with `10s` timeout, exact `action` (`admin_setup` / `admin_login`), and strict hostname allowlists.
- **Encrypted Vault & R2 State Snapshots:** `VAZY_MASTER_KEY` (independent from the admin login password) derives separate keys via **HKDF-SHA256**:
  - `vault_secrets` (`vazy-vault-v1`): **AES-256-GCM** with 12-byte CSPRNG nonces and explicit AAD (`purpose|key_version|entity_id`) for Personal Zalo sessions, per-account proxy URLs, Official Zalo Bot tokens/webhook secrets, and AI provider API keys.
  - Cloudflare R2 snapshots (`vazy-r2-snapshot-v1`): **AES-256-GCM** (`VAZYENC1` envelope, AAD `r2_snapshot|1|vazy.db`, `512 MiB` cap) transported through credential-less `ctx.container.interceptOutboundHttp("r2.vazy.internal", R2StateGateway)`.
- **Multi-Account Action-Digest & Privacy Isolation:** Outbound assistant replies require atomic consumption of an immutable SHA-256 `action_digest` (bound to `account_id`) inside `BEGIN IMMEDIATE` before sending. SQLite queries enforce `account_id` scoping before prompt construction. Official Zalo Bot commands enforce an explicit `owner_ids` allowlist (`from.id`) and constant-time `X-Bot-Api-Secret-Token` webhook checks.
- **SSRF & Hardened Runtime:** Outbound media downloads validate resolved binary IPs inside a custom `DialContext` (blocking loopback, RFC1918, link-local, multicast, and IPv4-mapped IPv6), enforce `https://`, byte caps, and magic-byte MIME checks. Containers run as non-root `65532:65532` on `gcr.io/distroless/static-debian13:nonroot` with `read_only: true`, `cap_drop: [ALL]`, and secret-redacting `log/slog`.
- **Browser Headers:** Turnstile-aware SHA-256 CSP (`require-trusted-types-for 'script'`, `trusted-types vazy-turnstile`, zero `'unsafe-inline'`, zero `createHTML`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Cross-Origin-Opener-Policy: same-origin`, and `Cross-Origin-Resource-Policy: same-origin`.

## Reporting a Vulnerability

If you discover a vulnerability involving authentication, encryption, session isolation, SSRF, CSP, or secret handling, **please do not open a public GitHub issue**.

1. Submit a [Private Vulnerability Report](https://github.com/zonprox/vazy/security/advisories/new) under **Security → Advisories** on `zonprox/vazy`.
2. Include the affected deployment mode (Docker / Cloudflare Native), version or commit SHA, reproduction steps, and impact. Never include live session cookies, `VAZY_MASTER_KEY`, Bot tokens, or AI API keys.

## Scope Exclusions

Server-side behavior, rate limits, or moderation policies of third-party services (VNG / Zalo, Cloudflare, AI providers) are outside Vazy's control and are not eligible as Vazy security vulnerabilities.
