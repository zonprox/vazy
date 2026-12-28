# Agent Guidelines — Vazy (Cloudflare `cf` + Docker Clean-Room Zalo Personal & Official Bot AI Assistant in Go 1.27)

## Language & Localization Policy

- **Engineering & Codebase (100% English):** All source code, identifiers, database schemas, API contracts, error messages, comments, commit messages, test titles, `AGENTS.md`, ADRs, and technical documentation (`docs/`) MUST be written in clear, idiomatic English.
- **End-User Application (Bilingual EN / VI via i18n):** Every user-facing string in the Web UI and assistant templates MUST live in strictly typed, parity-checked `en` and `vi` i18n dictionaries (`web/src/i18n/`) following the **Smart Conciseness** rules in [DESIGN.md](./DESIGN.md). Zero hardcoded UI strings in JSX or Go handlers.
- **Clean Product Copy (Zero Internal Fluff / Zero Security-Stack Bragging):** Keep every end-user string concise, natural, human-centered, and outcome-first in both English and Vietnamese. NEVER expose internal implementation details, cryptographic primitives, protocol codes, or security-architecture bragging in UI copy, footers, subtitles, helper text, dialogs, or user-facing alerts (e.g., forbidden: `Argon2id`, `SHA-256`, `AES-GCM`, `immutable digest`, `strict origin checks`, `Vault`, `isolated runtime`, `sole operator`, `768-dim`, `container stdout`, `ACL`, `from.id`, `code 3000/3003`, `Zero default credentials`, or decorative filler taglines). Never pad screens with unnecessary disclaimers — e.g., auth footers render ONLY the canonical `<BrandCredit />`. Enforce zero header echo (`Eyebrow ≠ Title ≠ Subtitle`) and verify via `pnpm test:i18n`.
- **Agent Chat Language:** Reply to the user in the language they prompt in (e.g., Vietnamese when prompted in Vietnamese).

## Zero-Legacy & Strict Modernity Mandate

- **Zero Legacy, Zero Deprecated, Zero Backward-Compatibility Shims:** Do not introduce deprecated APIs, legacy polyfills for Baseline Widely Available features, compatibility wrappers, old protocol versions, or obsolete framework patterns anywhere in the repository.
- **Not an MCP Server:** Vazy is a standalone Docker + Cloudflare (`cf` 1.2+) Personal Zalo & Official Zalo Bot AI Assistant with an embedded bilingual Web UI. Do not add MCP servers, MCP SDKs, or MCP endpoints.
- **No Legacy Wrangler:** For all Cloudflare configuration, bindings, secrets, and deployment, use **Cloudflare CLI (`cf` `1.2+`)** with typed **`cloudflare.config.ts`** (`cf/config`) ONLY. Never install Wrangler or create `wrangler.toml`/`wrangler.jsonc`.

## Verified Toolchain & Dependency Baseline

- **Dual-Target Container Deployment (Cloudflare Native `cf deploy` + Standalone Docker Compose):**
  - Single hardened multi-stage, multi-arch (`linux/amd64` for Cloudflare Containers + `linux/arm64` local) `Dockerfile` (`# syntax=docker/dockerfile:1`, pinned tags/digests, BuildKit cache & bind mounts, `COPY --link --chown=65532:65532`, `gcr.io/distroless/static-debian13:nonroot`, built-in `/vazy healthcheck` subcommand).
  - **Target A — Cloudflare Native (`cf deploy` via `cf` `1.2.0+` & `cloudflare.config.ts`):**
    - Workers Static Assets (`web/dist`) + Thin Edge Worker (`cloudflare/worker.ts`) + Singleton SQLite Durable Object (`VazyRuntimeDO`, 5-min `alarm()` keep-alive for 24/7 Zalo WebSockets, rollout lease preventing `DuplicateConnection 3000` split-brain) + Cloudflare Container (`defineContainer`, `instanceType: "basic"` or `"lite"`, `maxInstances: 1`) + **Cloudflare R2** encrypted SQLite snapshot sync via credential-less `ctx.container.interceptOutboundHttp("r2.vazy.internal", R2StateGateway)` + **Cloudflare Turnstile** + optional **Cloudflare AI Gateway** & **Cloudflare Access**.
    - Provision secrets strictly via `cf secret put` (`bindings.secret()`); never bake secrets into images or config files.
  - **Target B — Standalone Docker (`compose.yaml`):**
    - Zero legacy `version:` key, `read_only: true`, `cap_drop: [ALL]`, `no-new-privileges:true`, loopback binding `127.0.0.1:${VAZY_PORT:-8080}:8080`, named volume `vazy_data:/data`, optional `webhook` profile for `cloudflared`.
- **Backend (Go `1.27.5`, Zero CGO `CGO_ENABLED=0`):**
  - Mandatory Go 1.25–1.27 stdlib usage: `encoding/json/v2` (no legacy `encoding/json` v1), stdlib `uuid` (`uuid.NewV7()`, `uuid.NewV4()` — no `github.com/google/uuid`), `testing/synctest` (deterministic virtual-clock tests, zero flaky sleeps), `sync.WaitGroup.Go`, `net/http.ServeMux` method+path routing, Go 1.27 generic methods, `new(expr)`, `log/slog` with secret-redacting `ReplaceAttr`.
  - Pure-Go dependencies only:
    - `github.com/coder/websocket` (`v1.8.17+`)
    - `github.com/ncruces/go-sqlite3` (`v0.39.0+`, WAL + built-in `ext/fts5` & `ext/vec1` via pure-Go WASM)
    - `github.com/tetratelabs/wazero` (`v1.12.0+`, shared by SQLite and Sync v2 `libzproto`)
    - `github.com/klauspost/compress` (`v1.21.0+`, Zstd for Sync v2) + `google.golang.org/protobuf` (`v1.36.12+`)
    - `golang.org/x/crypto` (`v0.62.0+`, Argon2id) + `golang.org/x/sync` (`v0.25.0+`)
    - Current AI SDKs only: `google.golang.org/genai` (`v1.85.0+` using **Interactions API**, **Decisions API** `gemini-decision-2`, **Transcribe** `gemini-transcribe-1`, **Embeddings** `gemini-embedding-2`, models `gemini-helium` / `gemini-4-neon` / `gemini-4-carbon` / `gemini-3.5-flash-lite` — NEVER `gemini-1.5-*`/`2.0-*`/`2.5-*` or legacy `GenerateContent`), `github.com/openai/openai-go/v4` (`v4.16.1+` Responses API), `github.com/anthropics/anthropic-sdk-go/v2` (`v2.27.0+` Messages API), and OpenAI-compatible adapter for Ollama/local models.
- **Frontend (`web/`):**
  - Node.js `26 LTS+`, `pnpm` `12.30+`, **Vite `8.4+`**, **React `19.3+`**, **TypeScript `7.1+`** (`strict`, `noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `verbatimModuleSyntax`, `erasableSyntaxOnly` — zero TS `enum` or `namespace`), **Tailwind CSS `4.3+`** (`@tailwindcss/vite`), **`@base-ui/react` `1.10+`**, **`lucide-react` `1.94+`**, **`shadcn/ui` `4.24+`** (`--base base --preset b1VlIttI`, `base-luma`, `rsc: false`).

## Core Subsystems

1. **Multi-Account Clean-Room Personal Zalo Engine (`internal/zalo/`):**
   - `AccountManager` supervises N isolated `AccountRuntime` instances (each with its own `http.CookieJar`, persistent `imei`/`User-Agent`/`viewerKey`, WebSocket listener, independent `DuplicateConnection (3000)` / `KickConnection (3003)` non-loop guard, per-account Anti-Ban token bucket & circuit breaker, and optional encrypted per-account HTTP/SOCKS5 `proxy_url`).
   - Implemented strictly from `docs/protocol-spec.md` with offline golden test vectors (`signkey`, `ParamsEncryptor v2`, `AES-CBC`, **`AES-GCM` with 16-byte nonce via `cipher.NewGCMWithNonceSize(block, 16)`**, 4-byte binary WS header `[version:uint8][cmd:uint16 LE][subCmd:uint8]`).
   - External wire compatibility primitives (`MD5`, `AES-CBC`, server typo `setttings`) are strictly quarantined inside `internal/zalo/crypto` and `internal/zalo/wire` and must never leak into domain or storage layers.
   - Zero deprecated endpoints (never `/api/group/history`; use `getCloudMessage` and `syncMessages`), zero deprecated callback setters (typed Go channels/event bus only), and staggered Sync v2 execution (one account syncing at a time).
2. **Official Zalo Bot Platform Integration (`internal/zalobot/` — `https://bot.zaloplatforms.com/docs`, NOT Zalo OA):**
   - Base URL: `https://bot-api.zaloplatforms.com/bot<BOT_TOKEN>/<method>`.
   - Supports a unified Official Zalo Bot managing all N personal accounts by default (tagging alerts/approvals with account labels & unique short codes) plus optional multi-bot bindings (`zalo_bots` table, per-bot `POST /webhooks/zalobot/{bot_id}`).
   - Complete 12-endpoint typed client: `getMe`, `getUpdates`, `setWebhook`, `testWebhook`, `deleteWebhook`, `getWebhookInfo`, `sendMessage` (`parse_mode: markdown|html` & UTF-16 `text_styles`, 2000-char auto-chunking), `sendPhoto`, `sendSticker`, `sendVoice` (`.aac`), `sendFile`, `sendChatAction` (`typing`, `upload_photo`).
   - Mutually exclusive **Long Polling** (`getUpdates`, default inside Docker NAT; error `408` is normal idle cycle) and **Webhook** (`POST /webhooks/zalobot/{bot_id}`, constant-time `X-Bot-Api-Secret-Token` verification, immediate `<2s` `200 OK` ack + async worker queue).
   - Strict **Owner Allowlist (`owner_ids` matching `from.id`)**: reject all unauthorized Zalo users before reaching command parsing or AI routing.
3. **AI Agent, Task Hub & Multi-Account Scope Policy Engine (`internal/ai/`, `internal/task/`, `internal/policy/`):**
   - Per-account, per-thread 4-level scope policy (`ignore` / `observe` / `copilot` / `autonomous`), Vietnamese-aware Contact Personas, per-`(account_id, thread_id)` sliding **Message Coalescer** (reset on typing events), 2-tier AI router (calibrated `gemini-decision-2` / fast triage -> tool-calling reasoner + account-scoped Hybrid SQLite `FTS5`/`vec1` RAG), task deduplication, and proactive scheduler (Morning Brief, EOD Digest, Outbound Commitment nudges delivered via Official Zalo Bot + UI).

## UI & Design Invariants (Strict Compliance with [DESIGN.md](./DESIGN.md))

1. **Hardened Muoi Primitives & Official `shadcn` Chat Primitives:**
   - Use the hardened Muoi tokens (`web/src/styles/muoi-tokens.css`), UI primitives (`web/src/components/ui/`), `useImeEnterGuard`, `turnstile-widget`, and `contrast-audit` vendored in-repo (never expose `dist-registry/` under `public/` or `/r/*`).
   - Compose chat/inbox and assistant activity streams using official `shadcn` chat primitives (`MessageScroller`, `Message`, `MessageGroup`, `Bubble`, `BubbleReactions`, `Attachment`, `Marker`, `Trace`, `CodeBlock`) — never hand-rolled bubble `div`s or `ResizeObserver` stick-to-bottom hooks.
   - Follow `@base-ui/react` exact APIs (`render` prop + `nativeButton={false}` on non-button elements, `Select` `items` prop + `{ value: null }` placeholder, `ToggleGroup` array values + `multiple` prop, `toast.add()`, `Button` + `Spinner` + `data-icon`, `FieldSet`/`FieldGroup`/`Field`).
2. **Two-Layer Material Model & OKLCH WCAG 2.2 AA:**
   - Liquid Glass (`backdrop-blur-md`) allowed ONLY on floating functional chrome (`Header`, floating dock, `Dialog`, `Drawer`, `Sheet`, `Popover`, `DropdownMenu`, `Toast`) with opaque fallbacks for `prefers-reduced-transparency: reduce` and `prefers-contrast: more`. All content surfaces stay opaque (`bg-background`, `bg-surface`, `bg-card`).
   - Semantic OKLCH `light-dark()` tokens verified by `pnpm test:tokens` (`>= 4.5:1` text, `>= 3.0:1` UI boundaries, 100% sRGB in-gamut). Reserve `--brand` for at most 1–2 prominent actions per view; never convey status by color alone.
3. **Modern Web Platform, Vietnamese Ergonomics & Bilingual i18n:**
   - Self-host `@fontsource-variable/inter` and `@fontsource-variable/geist-mono` (Latin + Vietnamese), enforce `tabular-nums`, wrap every composer/input Enter-submit with `useImeEnterGuard()`, use `Intl.DateTimeFormat` / `Intl.NumberFormat` / `Intl.RelativeTimeFormat` / `Intl.DurationFormat` / `Temporal` (feature-detected conditional polyfill only when unsupported).
   - Keep UI copy minimal, professional, and free of internal crypto/protocol/infrastructure fluff (`pnpm test:i18n` blocks forbidden technical jargon in `en.ts`/`vi.ts`). Auth screens show only `<BrandCredit />` in the footer.
   - Zero-Legacy Ban List: no Radix `asChild`, no `"use client"`, no `React.forwardRef`, no `tailwind.config.js`, no raw hex/RGB, no `space-x-*`/`space-y-*`, no `100vw`, no `color-mix(in oklch, ...)`, no `sonner`, no `@container` on `subgrid` elements, no non-compositor animations, no `innerHTML` / `dangerouslySetInnerHTML`.

## Zero-Trust Security Invariants

1. **Atomic First-Run Admin Setup, Cloudflare Turnstile & Operator Auth (CSWSH / CSRF Defense):**
   - Zero hardcoded default credentials: when `admin_accounts` is empty after deploy, the Web UI routes directly to `/setup` to create the sole admin account (`username` + strong `>= 12`-char password hashed with Argon2id).
   - Enforce single-admin atomicity with `admin_accounts (id INTEGER PRIMARY KEY CHECK (id = 1))` inside a SQLite `BEGIN IMMEDIATE` transaction; once initialized, all `/api/v1/setup/*` endpoints permanently fail closed (`404`/`403`) and can never be reopened over HTTP. When listening on a non-loopback address (or when `VAZY_REQUIRE_SETUP_CODE=true`), require the one-time CSPRNG setup code printed once to container stdout (`docker logs vazy` or Cloudflare Workers Logs) with constant-time verification and strict rate limiting.
   - **Cloudflare Turnstile Gate (`/setup` & `/login`):** Embed explicit-render `TurnstileWidget` (`api.js?render=explicit`, `resetKey` single-use reset) and enforce canonical server-side Siteverify (`POST https://challenges.cloudflare.com/turnstile/v0/siteverify`, 10s timeout, `idempotency_key`, `remoteip` from `CF-Connecting-IP` ONLY when `VAZY_TRUST_CF_HEADERS=true`) verifying `success == true`, exact `action` (`admin_setup` / `admin_login`), and strict `hostname` allowlist (`VAZY_TURNSTILE_HOSTNAMES`, never allowing `localhost`/`127.0.0.1` in production), failing closed (`403`) on any error.
   - Authenticate all `/api/v1/*` and `/api/v1/events` WebSocket routes with Argon2id-verified operator sessions (`HttpOnly; SameSite=Strict; Path=/`, `__Host-` prefix over HTTPS, session rotation on login/password change, `Clear-Site-Data` on logout), strict WebSocket `Origin` allowlist verification (never pass tokens in query strings or `Sec-WebSocket-Protocol`), Fetch Metadata (`Sec-Fetch-Site`) rejection of cross-site requests with `Vary: Sec-Fetch-Dest, Sec-Fetch-Mode, Sec-Fetch-Site`, and strict `Content-Type: application/json` enforcement on mutations.
2. **Multi-Account Action-Digest Binding & Hard Cross-Account Privacy ACL:**
   - Bind every `approval_queue` item to an immutable SHA-256 `action_digest` including `account_id` and consume atomically inside a `BEGIN IMMEDIATE` transaction (`WHERE id = ? AND account_id = ? AND status = 'pending' AND action_digest = ? AND expires_at > ?`) before dispatching any outbound message.
   - Enforce strict cross-account (`account_id = ?`) and cross-requester privacy isolation at the SQLite query boundary before constructing LLM prompts; isolate untrusted text/OCR/voice/PDF channels from system instructions; restrict Style Memory and Knowledge Base writes to owner-authenticated actions only.
3. **SSRF-Hardened Media Fetcher & Vault Hygiene:**
   - Validate resolved binary IP addresses inside a custom Go `DialContext` on every outbound media download (blocking loopback, RFC1918, link-local, multicast, IPv4-mapped IPv6), enforce `https://`, byte caps via `io.LimitReader`, and MIME magic-byte checks.
   - Keep Vault encryption master key (`VAZY_MASTER_KEY` / `VAZY_MASTER_KEY_FILE` / `/run/secrets/vazy_master_key`) independent from the admin login password so password changes never break stored Zalo sessions or Bot tokens. Encrypt persisted credentials/keys/proxy URLs at rest in `/data` with AES-256-GCM + HKDF-SHA256-derived key and explicit AAD context binding (`purpose|key_version|entity_id`). Redact all secrets and strip control characters in `log/slog`.
4. **Strict Browser Headers (Turnstile-Aware Trusted Types):** Serve Web UI with SHA-256 CSP (`script-src 'sha256-...' 'strict-dynamic' https://challenges.cloudflare.com`, `frame-src https://challenges.cloudflare.com`, `connect-src 'self'`, `object-src 'none'`, `base-uri 'none'`, `frame-ancestors 'none'`, `require-trusted-types-for 'script'`, `trusted-types vazy-turnstile` permitting ONLY exact `https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit` script URLs, zero `'unsafe-inline'`, zero `createHTML`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Cross-Origin-Opener-Policy: same-origin`, `Cross-Origin-Resource-Policy: same-origin`, `Referrer-Policy: strict-origin-when-cross-origin`, and `Permissions-Policy: camera=(), geolocation=(), microphone=()`.

## Mandatory Verification Gate

Before reporting completion on any code change:

- **Go Backend:** `go test -race ./...`, `go vet ./...`, `golangci-lint run`, `gosec ./...`, `govulncheck ./...`, `go build ./...`
- **Web Frontend (`web/`):** `pnpm --dir web test:tokens`, `pnpm --dir web test:i18n`, `pnpm --dir web check`, `pnpm --dir web build`, sync `web/dist/` to `internal/server/webdist/`, `node --test web/tests/zero-legacy-banlist.test.ts`, and Playwright E2E (Desktop + Mobile, WCAG 2.2 AA, zero console errors, CSP/Trusted Types/Turnstile header verification)
- **Docker & Cloudflare Stack:** `docker compose config --quiet`, `docker build` (verify non-root UID `65532`, `read_only` FS, `linux/amd64` cross-build, image size), container `/healthz` readiness check, and `cf` config typecheck (`pnpm check:cf` on `cloudflare.config.ts` + `cloudflare/worker.ts`).
