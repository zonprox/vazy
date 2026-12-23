# Vazy

> **Virtual Assistant for Zalo — clean-room multi-account Personal Zalo & Official Zalo Bot AI Assistant by Muối.**
> Pure Go 1.27 (`CGO_ENABLED=0`) · Bilingual React 19 Web UI · Docker & Cloudflare Native.

[![License: AGPL-3.0-only](https://img.shields.io/badge/License-AGPL--3.0--only-blue.svg)](LICENSE)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-00ADD8.svg)](go.mod)
[![CI](https://github.com/zonprox/vazy/actions/workflows/ci.yml/badge.svg)](https://github.com/zonprox/vazy/actions/workflows/ci.yml)
[![CodeQL](https://github.com/zonprox/vazy/actions/workflows/codeql.yml/badge.svg)](https://github.com/zonprox/vazy/actions/workflows/codeql.yml)
[![Deployment](https://img.shields.io/badge/Deploy-Docker%20%7C%20Cloudflare-F38020.svg)](#quick-start)

[**Quick Start**](#quick-start) · [**Architecture**](docs/architecture.md) · [**Protocol Spec**](docs/protocol-spec.md) · [**Security**](SECURITY.md) · [**Contributing**](CONTRIBUTING.md) · [**Changelog**](CHANGELOG.md)

**Vazy** (*Virtual Assistant for Zalo*) connects multiple Personal Zalo accounts and Official Zalo Bots to a local-first AI assistant with strict per-thread scope policies, human-in-the-loop approvals, and hybrid full-text + vector memory — packaged into a single distroless binary with an embedded English/Vietnamese Web UI.

---

## Key Capabilities

- **Multi-Account Personal Zalo Engine (`internal/zalo/`):** Isolated per-account sessions (`http.CookieJar`, persistent `imei`/`viewerKey`, optional encrypted HTTP/SOCKS5 proxy), QR login and cookie bootstrap, complete 169-endpoint clean-room Personal Zalo API across 9 domains & 17 real-time WebSocket events, per-account anti-ban rate limiting & circuit breaker, pure-Go `wazero` Sync v2, and non-loop guards on `DuplicateConnection (3000)` / `KickConnection (3003)`.
- **Official Zalo Bot Platform (`internal/zalobot/`):** Complete 12-endpoint typed client (`bot-api.zaloplatforms.com`, distinct from Zalo OA) with mutually exclusive Long Polling (default) and constant-time-verified Webhook modes, strict `owner_ids` allowlist, UTF-16 2,000-char chunking, and monthly quota tracking.
- **Human-in-the-Loop AI, Scopes & Tasks:** Per-`(account_id, thread_id)` 4-level scope engine (`ignore`, `observe`, `copilot`, `autonomous`), typing-aware sliding message coalescer, atomic SHA-256 `action_digest` approval queue, deduplicated Task Hub, and scheduled Morning Brief / EOD Digest delivery.
- **Multi-Provider AI & Hybrid Local RAG:** Supports Google Gemini (`google.golang.org/genai` Interactions, Decisions `gemini-decision-2`, Embeddings `gemini-embedding-2`), OpenAI Responses API, Anthropic Messages API, and Ollama / OpenAI-compatible endpoints backed by account-scoped SQLite `WAL` + `FTS5` + `vec1`.
- **Dual-Target Zero-Trust Deployment:** Runs identically on standalone Docker Compose (`read_only: true`, UID `65532`, loopback-bound) or Cloudflare Workers + Containers (`cf deploy` via `cloudflare.config.ts`, singleton `VazyRuntimeDO`, and encrypted R2 SQLite snapshots).
- **Bilingual Web UI (`web/`):** React 19, TypeScript 7, Tailwind CSS v4, `@base-ui/react`, and `shadcn/ui` (`base-luma`) featuring a 3-pane Messenger (`Inbox`), `Contacts & Groups` hub, Board/Poll/Note/Reminder collaboration, Sticker/Giphy/Quick-Reply/VietQR composer tools, 6-tab Zalo Account Settings (`Connections`), OKLCH WCAG 2.2 AA `light-dark()` tokens, self-hosted Latin + Vietnamese fonts, and strict `en`/`vi` parity. Microphone recording is disabled by default (`VAZY_ALLOW_MIC_RECORDING=false`, `Permissions-Policy: microphone=()`) with audio file upload always available.

---

## Quick Start

### Option 1: Standalone Docker Compose

```bash
git clone https://github.com/zonprox/vazy.git
cd vazy
cp .env.example .env
```

Generate a 32-byte master encryption key and set `VAZY_MASTER_KEY` in `.env`:

```bash
openssl rand -hex 32
```

Start Vazy on loopback (`127.0.0.1:8080`):

```bash
docker compose up -d --build
```

Inspect the one-time setup code printed once to stdout, then open `http://127.0.0.1:8080` to create the sole admin account:

```bash
docker compose logs vazy
```

> To expose Official Zalo Bot webhooks via Cloudflare Tunnel, configure `CLOUDFLARE_TUNNEL_TOKEN` and `VAZY_PUBLIC_BASE_URL` in `.env` and start with `docker compose --profile webhook up -d`.

### Option 2: Cloudflare Native (`cf deploy`)

Requires Cloudflare CLI (`cf` `1.2+`) and `pnpm` `12.30+`. Never use Wrangler.

```bash
pnpm install --frozen-lockfile
pnpm --dir web install --frozen-lockfile

# Provision required secrets (never commit secrets or bake into images)
cf secret put VAZY_MASTER_KEY
cf secret put TURNSTILE_SECRET

# Build static assets, container image, and deploy Worker + Durable Object + Container
pnpm deploy:cf
```

Configure non-secret bindings (`TURNSTILE_SITE_KEY`, `VAZY_TURNSTILE_HOSTNAMES`, `VAZY_ALLOWED_ORIGINS`, `VAZY_PUBLIC_BASE_URL`, `VAZY_TZ`, `VAZY_AI_GATEWAY_URL`, `VAZY_ALLOW_MIC_RECORDING`) in [cloudflare.config.ts](cloudflare.config.ts).

---

## Official Zalo Bot Commands

Commands are accepted strictly from Zalo user IDs listed in the bot's `owner_ids` allowlist:

| Command | Action |
| :--- | :--- |
| `/brief` | Generate an on-demand status and priority summary |
| `/tasks` | List active tasks across managed accounts |
| `/pending` | List pending approval drafts with short codes |
| `/approve <code>` | Atomically approve and send a pending draft |
| `/edit <code> <text>` | Edit a pending draft and dispatch the updated message |
| `/reject <code>` | Reject and discard a pending draft |
| `/pause [thread] [duration]` | Pause AI automation on a thread (human takeover) |
| `/status` | Inspect connected Personal Zalo accounts and bot health |

Any non-command text sent by an authorized owner is routed directly to the AI assistant.

---

## Repository Structure

| Path | Responsibility |
| :--- | :--- |
| `cmd/vazy` | Binary entrypoint (`serve` and `healthcheck` subcommands) |
| `internal/zalo/` | Clean-room multi-account Personal Zalo engine (`auth`, `crypto`, `wire`, `ws`, `api`, `syncv2`, `antiban`) |
| `internal/zalobot/` | Official Zalo Bot Platform 12-endpoint client, poller, webhook handler, and command router |
| `internal/ai/` | Multi-provider AI adapters, message coalescer, triage/reasoner, media processor, and RAG |
| `internal/policy/` | Per-`(account_id, thread_id)` scope policies, personas, and takeover timers |
| `internal/approval/` | SHA-256 `action_digest`-bound human approval queue |
| `internal/task/` | Deduplicated task manager and Morning Brief / EOD Digest scheduler |
| `internal/storage/` | Pure-Go SQLite (`WAL` + `FTS5` + `vec1`), HKDF-SHA256 + AES-256-GCM AAD vault, and R2 snapshot sync |
| `internal/auth/` | Atomic single-admin Argon2id setup, session auth, rate limiters, and Turnstile Siteverify |
| `internal/netguard/` | SSRF-hardened HTTPS media fetcher with binary IP validation in `DialContext` |
| `internal/server/` | `net/http.ServeMux` API, WebSocket hub, SHA-256 CSP + Trusted Types, embedded pre-compressed SPA |
| `cloudflare/` | Cloudflare Worker entrypoint, singleton `VazyRuntimeDO`, and `R2StateGateway` |
| `web/` | Bilingual (`en`/`vi`) React 19 + TypeScript 7 + Tailwind CSS v4 + `shadcn/ui` frontend |
| `docs/` | [Architecture](docs/architecture.md) and [Wire & Protocol Specification](docs/protocol-spec.md) |

---

## Development & Verification

```bash
# 1. Frontend build & checks (Node 26+, pnpm 12.30+)
pnpm --dir web test:tokens
pnpm --dir web test:i18n
pnpm --dir web check
pnpm --dir web build
find internal/server/webdist -mindepth 1 ! -name '.gitkeep' -delete && cp -r web/dist/. internal/server/webdist/
node --test web/tests/zero-legacy-banlist.test.ts

# 2. Backend checks (Go 1.27+, CGO_ENABLED=0; embeds internal/server/webdist)
go test -race ./...
go vet ./...
golangci-lint run
gosec ./...
govulncheck ./...
CGO_ENABLED=0 go build ./...

# 3. Cloudflare & Docker config checks
pnpm check:cf
docker compose config --quiet
```

See [CONTRIBUTING.md](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md) for engineering invariants and full E2E verification steps.

---

## Security

Vazy uses zero default credentials, Argon2id operator authentication, HKDF-SHA256 + AES-256-GCM AAD credential vaulting, encrypted R2 snapshots, SSRF-hardened media fetching, and Turnstile-aware SHA-256 CSP with Trusted Types.

Read [SECURITY.md](SECURITY.md) for the full security model and private vulnerability reporting instructions.

---

## License, Copyright & Trademark

- **Copyright:** Copyright © 2026 **Muối** (`zonprox`). Original source code is licensed under the **GNU Affero General Public License v3.0 (`AGPL-3.0-only`)** — see [LICENSE](LICENSE).
- **Network Copyleft:** Under `AGPL-3.0-only`, if you modify Vazy and run it as a hosted or network service (including Cloudflare Workers/Containers or self-hosted deployments serving other users), you must make the complete corresponding source code of your modified version available under `AGPL-3.0-only`.
- **Trademark:** The **"Vazy"** name, **"Muối"** brand, and official branding marks (`web/src/components/vazy-brand.tsx`, `web/src/components/brand-credit.tsx`) are protected under [TRADEMARK.md](TRADEMARK.md) per AGPL-3.0 §7(e).
- **Community:** See [CONTRIBUTING.md](CONTRIBUTING.md), [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md), and [SECURITY.md](SECURITY.md).

## Legal Notice & Disclaimer

- **Independent Interoperability Project:** **Vazy** is an independent clean-room project by **Muối** and is **not affiliated with, endorsed by, sponsored by, or officially connected to VNG Corporation or Zalo**. `"Zalo"` is a registered trademark of VNG Corporation, used strictly in a nominative sense to describe interoperability.
- **Third-Party Terms & Use at Your Own Risk:** Automating or connecting personal accounts to third-party messaging services may be restricted by the provider's Terms of Service. You are solely responsible for your accounts, credentials, and compliance with applicable terms and local laws. This software is provided **"AS IS"**, without warranty of any kind (AGPL-3.0 §§15–16).
