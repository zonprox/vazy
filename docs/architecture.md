# Architecture

Vazy is a single pure-Go binary (`CGO_ENABLED=0`) with an embedded bilingual React Web UI, designed to deploy identically as a standalone hardened Docker container or on Cloudflare Workers + Containers.

## Deployment Topologies

```mermaid
flowchart LR
  User["Operator Browser / Official Zalo Bot"]

  subgraph CF["Target A: Cloudflare Native (cf deploy)"]
    Worker["Edge Worker + Static Assets (cloudflare/worker.ts)"]
    DO["Singleton VazyRuntimeDO (5m alarm + rollout lease)"]
    Container["Cloudflare Container (/vazy serve)"]
    R2GW["R2StateGateway (r2.vazy.internal)"]
    R2["Cloudflare R2 (Encrypted SQLite Snapshots)"]

    Worker --> DO
    DO --> Container
    Container -->|"interceptOutboundHttp"| R2GW
    R2GW --> R2
  end

  subgraph Docker["Target B: Standalone Docker (compose.yaml)"]
    VazyDocker["Distroless Container (/vazy serve, UID 65532)"]
    Vol["Named Volume (/data/vazy.db)"]
    Tunnel["Optional cloudflared (webhook profile)"]

    Tunnel --> VazyDocker
    VazyDocker --> Vol
  end

  User --> Worker
  User --> VazyDocker
  User -.->|"Webhook"| Tunnel
```

- **Cloudflare Native (`cf deploy`):** A singleton SQLite Durable Object (`VazyRuntimeDO`) keeps the container alive via 5-minute alarms for 24/7 Zalo WebSockets and prevents split-brain duplicate sessions during rollouts. Encrypted SQLite snapshots (`VAZYENC1`, HKDF-SHA256 + AES-256-GCM) sync to R2 over credential-less `ctx.container.interceptOutboundHttp("r2.vazy.internal", R2StateGateway)`.
- **Standalone Docker (`compose.yaml`):** Runs the same distroless `gcr.io/distroless/static-debian13:nonroot` image with `read_only: true`, `cap_drop: [ALL]`, loopback port binding (`127.0.0.1:8080`), and persistent `/data` volume. Official Zalo Bot uses Long Polling by default (no public ingress required), or Webhooks via `--profile webhook` (`cloudflared`).

## Backend Packages (`internal/`)

| Package | Responsibility |
| :--- | :--- |
| `cmd/vazy` | Composition root (`serve` and `healthcheck` subcommands) and graceful shutdown/R2 flush |
| `internal/config` | Strict environment and secret file validation (`VAZY_*`, `TURNSTILE_*`, `VAZY_ALLOW_MIC_RECORDING`) |
| `internal/logging` | Structured `log/slog` handler with automatic secret redaction and control-char sanitization |
| `internal/storage` | Pure-Go SQLite (`go-sqlite3` WASM via `wazero`, consolidated schema `v1`) with `WAL`, `FTS5`, `vec1` vector search, `Vault` (HKDF-SHA256 + AES-256-GCM AAD), and `R2Syncer` |
| `internal/auth` | Atomic single-admin Argon2id bootstrap, setup-code & login rate limiters, operator sessions, and Cloudflare Turnstile Siteverify |
| `internal/netguard` | SSRF-hardened HTTPS media fetcher validating resolved binary IPs in `DialContext`, streaming range bounds, byte caps, and magic-byte MIME checks |
| `internal/zalo` | Multi-account `AccountManager` and isolated `AccountRuntime` supervision across 169 clean-room Personal Zalo APIs & 17 WebSocket events (`auth`, `crypto`, `wire`, `ws`, `api`, `syncv2`, `antiban`) |
| `internal/zalobot` | Official Zalo Bot Platform 12-endpoint client, Long Polling & Webhook transports, `owner_ids` allowlist, quota tracking, and slash command router |
| `internal/policy` | Per-`(account_id, thread_id)` 4-level scope engine (`ignore`, `observe`, `copilot`, `autonomous`), contact personas, and takeover timers |
| `internal/approval` | Immutable SHA-256 `action_digest` queue (`send_reply`, `quote_reply`, `add_reaction`, `create_task`, `update_task`, `create_reminder`, `create_poll`, `create_note`, `send_link`) consumed atomically inside `BEGIN IMMEDIATE` before outbound dispatch |
| `internal/task` | Deduplicated task store, 2-way Zalo Board/Reminder sync, and proactive Morning Brief / EOD Digest scheduler |
| `internal/ai` | Multi-provider registry (Gemini, OpenAI, Anthropic, Ollama/OpenAI-compatible), message coalescer, 2-tier triage/reasoner, hybrid FTS5/`vec1` RAG, and media processor |
| `internal/server` | `net/http.ServeMux` REST API (`/api/v1/*`), SSRF-hardened HMAC-signed Media Proxy (`/media/proxy`, `/media/resign`), chunked Upload Gateway, Bot webhook endpoint (`/webhooks/zalobot/{bot_id}`), authenticated `/api/v1/events` WebSocket hub, SHA-256 CSP + Trusted Types + `Permissions-Policy` headers, and pre-compressed embedded SPA |

## Frontend Architecture (`web/`)

- **Stack:** Vite 8, React 19, TypeScript 7 (`strict`, `erasableSyntaxOnly`), Tailwind CSS v4, `@base-ui/react`, `shadcn/ui` (`base-luma`), and `lucide-react`.
- **Views (`web/src/features/`):** `auth`, `inbox` (3-pane Messenger with rich cards, boards, sticker/Giphy/VietQR composer tools, and memory-only Hidden Chat PIN), `contacts` (Friends, Requests, Find People + QR, Groups & Communities), `approvals`, `tasks`, `scopes`, `connections` (multi-account + 6-tab Zalo Account Settings), `assistant`, and `settings` hosted inside a unified responsive `layout/app-shell.tsx`.
- **Parity & Pre-Compression:** Build output (`web/dist`) is pre-compressed to `.br` and `.gz` and embedded into Go (`internal/server/webdist`) with self-hosted Latin + Vietnamese `Inter Variable` and `Geist Mono Variable` WOFF2 fonts.
- **Design Invariants:** Governed by [DESIGN.md](../DESIGN.md) and enforced by automated OKLCH contrast (`test:tokens`), EN/VI parity (`test:i18n`), and ban-list (`zero-legacy-banlist.test.ts`) tests.

## Security & Isolation Boundaries

1. **Wire Quarantine:** All Personal Zalo wire quirks (`MD5`, `AES-CBC`, server payload quirks) stay strictly inside `internal/zalo/crypto` and `internal/zalo/wire`.
2. **Account Isolation:** Every Personal Zalo account runs with an independent `http.CookieJar`, WebSocket loop, anti-ban bucket, and `account_id`-scoped SQLite queries before any LLM prompt is built.
3. **Human-in-the-Loop Gate:** In `copilot` mode, drafted replies enter `approval_queue` bound to a SHA-256 `action_digest`; approval via Web UI or Official Zalo Bot atomically validates and consumes the digest before sending.
4. **Zero-Trust Web Boundary & Media Isolation:** All `/api/v1/*` and WebSocket endpoints enforce Argon2id session cookies, Fetch Metadata (`Sec-Fetch-Site`), `Origin` allowlists, and strict SHA-256 CSP (`img-src 'self' data: blob:`, `media-src 'self' blob:`) with scoped Trusted Types (`vazy-turnstile`). External/Zalo media renders exclusively through the HMAC-signed SSRF-hardened Media Proxy, Hidden Chat PINs stay strictly memory-only (never stored in SQLite or browser storage), and `Permissions-Policy` defaults to `microphone=()` unless `VAZY_ALLOW_MIC_RECORDING=true` is explicitly configured.

For wire-level protocol details, see [docs/protocol-spec.md](protocol-spec.md). For security disclosures, see [SECURITY.md](../SECURITY.md).
