# Threat model: Vazy
<!-- threat-model-format: 1 -->

## System
Vazy is a self-hosted Go 1.27 (`CGO_ENABLED=0`) + embedded React/Vite SPA AI assistant managing multiple Personal Zalo accounts and Official Zalo Bots from a single operator console. It runs either as a hardened distroless container behind a Cloudflare Tunnel + Cloudflare Edge static worker (`cloudflare/edge-worker.ts`) or as a Cloudflare Native Container backed by a singleton Durable Object (`cloudflare/worker.ts`) and R2 encrypted SQLite snapshots. A single administrator operates the instance. `tests/`, `web/tests/`, `docs/`, and local scripts do not ship in the runtime container.

## Principals
- P1 Unauthenticated internet attacker: remote client reaching the public HTTPS origin, `/api/v1/setup/admin`, `/api/v1/auth/*`, `/webhooks/zalobot/{bot_id}`, `/healthz`, or static edge assets. Controls: HTTP requests, headers, cookies, webhook bodies, Turnstile tokens. Trusted for: nothing.
- P2 Untrusted Zalo contact / group member: external Zalo user sending messages, reactions, stickers, URLs, voice notes, images, and documents (PDF, DOCX, DOC, XLSX, XLS, PPTX, CSV) to connected Personal Zalo accounts or messaging an Official Zalo Bot. Controls: message text, filenames, MIME hints, remote media/CDN URLs, document payloads, bot update `from.id` (from Zalo servers). Trusted for: nothing beyond delivering untrusted message content to their own thread.
- P3 Malicious cross-site web page: third-party site visited by the logged-in operator's browser. Controls: cross-origin navigation, forms, fetch/XHR, WebSocket/SSE open attempts. Trusted for: nothing.
- P4 Compromised upstream CDN / external server: remote host referenced by Zalo media URLs, AI provider endpoints, or R2 gateway. Controls: HTTP redirects, DNS responses, headers, streaming payloads, decompression ratios. Trusted for: nothing.
- P5 Authenticated sole operator (admin): logged-in instance owner with a valid session cookie or allowlisted Official Zalo Bot `from.id`. Controls: API mutations, AI provider settings, Zalo account credentials, scope policies, approval decisions, KB documents. Trusted for: administering their own Vazy instance, not for breaking cross-account storage invariants accidentally.

## Assets
- A1 Operator admin session and password (`admin_accounts`, `admin_sessions`): takeover grants full control of all connected Zalo accounts, bots, AI keys, and message history.
- A2 Vaulted credentials (`vault_secrets` + `VAZY_MASTER_KEY`): Personal Zalo cookies/IMEI, proxy URLs with embedded credentials, Official Zalo Bot tokens and webhook secrets, AI provider API keys.
- A3 Private multi-account Zalo messages, contacts, archived media blobs (`media_blobs`), and KB documents: cross-account or cross-thread disclosure leaks private conversations.
- A4 Outbound messaging authority (Personal Zalo accounts & Official Zalo Bots): unauthorized or prompt-injected sends impersonate the operator to real contacts.
- A5 Service availability and container memory/CPU integrity (512 MiB VPS container / Cloudflare Container): unauthenticated or contact-triggered OOM/hang knocks offline all 24/7 Zalo sessions.

## Wanted
- W1 Unauthenticated takeover of `/setup`, `/login`, `/api/v1/*`, `/api/v1/events`, or `/api/v1/events/stream`, or CSRF/CSWSH bypass from P3. Where: S1, S2. Why: grants full operator control (A1, A2, A4).
- W2 Unauthorized webhook injection or Official Zalo Bot command execution by non-owner `from.id`. Where: S3. Why: allows P1/P2 to trigger approvals, AI tools, or read private summaries (A3, A4).
- W3 SSRF, cross-account media/blob read, path traversal, or parser OOM/CPU exhaustion via untrusted media URLs or document previews. Where: S4. Why: exposes internal network/secrets, leaks another account's blobs, or crashes the container (A2, A3, A5).
- W4 Cross-account or cross-requester data leakage in SQLite queries, Hybrid RAG, Style Memory, or prompt-injection escalation bypassing approval `action_digest`. Where: S5. Why: leaks private messages across accounts/threads or sends unauthorized messages (A3, A4).
- W5 Cryptographic weakness, key reuse, missing AAD binding, secret leakage in logs/errors/HTTP responses, or R2 snapshot tampering. Where: S6. Why: compromises vaulted credentials or encrypted backups (A2, A3).
- W6 Browser XSS, CSP/Trusted Types bypass, edge route misrouting (`/api/*` or `/webhooks/*`), or container privilege escalation. Where: S7. Why: steals operator session or exposes origin internals (A1, A5).

## Not wanted
- N1 Third-party Zalo, Cloudflare, or AI provider server-side outages, rate limits, or moderation policies. Reason: outside Vazy's control. Source: `SECURITY.md`.
- N2 Self-impact actions taken intentionally by an already authenticated operator (P5) within their own authorized admin capabilities (e.g., deleting their own data or configuring a bad AI key), unless they bypass an explicit cryptographic/multi-account invariant. Reason: trusted single-tenant operator (assumed). Source: `SECURITY.md`.

## Validation
- V1 Every finding must name the principal (P1–P5), exact entry route/input, concrete source path (`file:line`), bypassed control or missing invariant, and realistic security impact on A1–A5.
- V2 Parser/DoS findings must show how untrusted input bypasses explicit byte/count/budget caps or causes super-linear/unbounded memory or CPU from P1, P2, or P4 (assumed).
- V3 Security properties are verified locally via `go test -race ./...`, `golangci-lint run`, `gosec ./...`, `govulncheck ./...`, and `web` CSP/banlist/Playwright tests (six-phase sandbox only; unit review executes nothing).

## Surfaces
### S1 Operator Bootstrap, Auth & Turnstile
- paths: `internal/auth/**`, `internal/server/handlers_auth.go`, `internal/config/**`, `cmd/vazy/**`
- reached by: P1, P3, P5
- input: setup username/password/setup_code, login credentials, session cookie, `User-Agent`, `CF-Connecting-IP`, Turnstile token.
- invariants:
  - I1 Sole admin bootstrap is atomic (`id = 1` inside `BEGIN IMMEDIATE`), hashes passwords with Argon2id, requires CSPRNG setup code when configured, and permanently fails closed once initialized. Enforced: `internal/auth/admin.go` `SetupAdmin`, `verifySetupCode`.
  - I2 Login enforces per-IP/account attempt rate limiting, equivalent Argon2id timing work on unknown users, session token rotation, and Turnstile verification when enabled. Enforced: `internal/auth/admin.go` `Login`, `internal/auth/turnstile.go` `Verify`.
  - I3 Session cookies are `HttpOnly; SameSite=Strict; Path=/` (with `__Host-` over HTTPS) and cleared with `Clear-Site-Data` on logout; password change invalidates prior sessions. Enforced: `internal/server/server.go` `setSessionCookie`, `clearSessionCookies`; `internal/auth/admin.go` `ChangePassword`.
- sinks: SQLite `admin_accounts`/`admin_sessions`, HTTP `Set-Cookie`, Turnstile Siteverify outbound request.

### S2 Authenticated REST API, WebSocket & SSE Realtime
- paths: `internal/server/server.go`, `internal/server/handlers_core.go`, `internal/server/handlers_chat_settings.go`, `internal/server/handlers_storage.go`, `internal/server/handlers_zalo*.go`, `internal/server/ws_hub.go`, `internal/server/event_broker.go`, `internal/server/headers.go`, `internal/server/embed.go`
- reached by: P1, P3, P5
- input: REST paths/queries/JSON/multipart bodies, `Origin`, `Sec-Fetch-Site`, `Content-Type`, WebSocket frames, SSE `Last-Event-ID`/`after_seq`/`epoch`.
- invariants:
  - I4 Every non-public `/api/v1/*` route requires a valid operator session and passes Fetch Metadata checks; every mutation enforces JSON/multipart `Content-Type` and `Origin` allowlist. Enforced: `internal/server/server.go` `authedAPI`, `authedMutationAPI`, `enforceFetchMetadata`, `enforceMutationGuards`, `isOriginAllowed`.
  - I5 Realtime `/api/v1/events` (WS) and `/api/v1/events/stream` (SSE) require cookie-authenticated sessions (no query-token auth), strict `Origin` allowlist, and disconnect immediately on session logout/expiry/password rotation. Enforced: `internal/server/server.go` `handleEventsWS`, `handleEventsStream`; `internal/server/ws_hub.go` `DisconnectSession`, `DisconnectAll`.
- sinks: Zalo outbound messaging/account actions, SQLite mutations, AI provider calls, WS/SSE event broadcast.

### S3 Official Zalo Bot Platform & Webhooks
- paths: `internal/zalobot/**`
- reached by: P1, P2, P5
- input: HTTP `POST /webhooks/zalobot/{bot_id}` headers (`X-Bot-Api-Secret-Token`) and JSON bodies, long-polling `getUpdates` payloads, bot slash commands.
- invariants:
  - I6 Webhook requests are verified in constant time against the bot's stored secret token before decoding or enqueueing updates. Enforced: `internal/zalobot/webhook.go` `ServeWebhook`.
  - I7 Only messages whose `from.id` matches the bot's explicit `owner_ids` allowlist can execute commands or reach AI routing. Enforced: `internal/zalobot/commands.go` `processUpdate`.
  - I8 Bot tokens are never echoed in returned errors or logs. Enforced: `internal/zalobot/client.go` `RedactToken`, `sanitizeBotError`.
- sinks: approval execution, outbound bot messages, AI command routing, audit log writes.

### S4 Media Proxy, Archive, Codec & Document Preview
- paths: `internal/netguard/**`, `internal/docpreview/**`, `internal/mediaarchive/**`, `internal/mediacodec/**`, `internal/server/media_proxy.go`, `internal/server/sticker_apng.go`
- reached by: P2, P4, P5
- input: HMAC-signed media proxy tokens, archived `blob_id`, `Range` headers, upstream CDN URLs/redirects/responses, untrusted PDF/OOXML/OLE2/CSV/image/sticker files.
- invariants:
  - I9 Media proxy and preview accept only account-bound HMAC tokens (`VerifyToken`) or blobs owned by the requested `account_id`, blocking arbitrary URLs and cross-account access. Enforced: `internal/server/media_proxy.go` `handleMediaProxy`, `handleMediaBlob`, `handleMediaPreview`, `VerifyToken`.
  - I10 Outbound media fetches enforce `https://`, redirect limits, byte caps, and binary IP validation inside custom `DialContext` blocking loopback, RFC1918, link-local, multicast, and IPv4-mapped IPv6. Enforced: `internal/netguard/ssrf.go` `hardenedDialContext`, `IsDisallowedAddr`, `validateTargetURL`.
  - I11 Document preview extraction enforces strict input size, decompression budget, row/page/text caps, monotonic scanning, and concurrency limits. Enforced: `internal/docpreview/docpreview.go` `Extract`; `internal/server/media_proxy.go` `handleMediaPreview`.
- sinks: outbound TCP connections, HTTP response streaming, ZIP/zlib/XML/PDF/OLE2/image decoders, local/R2 blob storage.

### S5 AI Pipeline, Approval Queue, Policy & Personal Zalo Engine
- paths: `internal/ai/**`, `internal/approval/**`, `internal/policy/**`, `internal/task/**`, `internal/zalo/**`
- reached by: P2, P4, P5
- input: Personal Zalo WebSocket binary frames and HTTP API responses, contact message text/OCR/transcripts, LLM tool calls, approval actions.
- invariants:
  - I12 Outbound approval execution atomically consumes a pending item inside `BEGIN IMMEDIATE` matching `id`, `account_id`, immutable SHA-256 `action_digest`, and non-expired timestamp before sending. Enforced: `internal/approval/approval.go` `ComputeActionDigest`, `approveInternal`.
  - I13 Hybrid RAG and thread context queries filter strictly by `account_id` (and thread/requester boundary) at the SQL boundary before prompt assembly. Enforced: `internal/ai/triage.go` `retrieveAccountScopedContext`, `loadRecentThreadTurns`, `appendKBVecSnippets`, `appendKBTextSnippets`.
  - I14 Personal Zalo wire crypto (`MD5`, `AES-CBC`) stays quarantined under `internal/zalo/crypto` and `internal/zalo/wire`; WebSocket frames validate binary headers before decryption. Enforced: `internal/zalo/ws/listener.go`.
- sinks: Personal Zalo send APIs, SQLite message/task/KB/style-memory writes, outbound LLM API requests.

### S6 Storage, Vault Encryption, Media Vault & R2 Sync
- paths: `internal/storage/**`, `internal/logging/**`, `internal/locale/**`
- reached by: P2, P4, P5
- input: secrets to seal/open, encrypted media blobs, SQLite queries, R2 snapshot envelopes, log attributes.
- invariants:
  - I15 Vault secrets and R2 snapshots derive distinct HKDF-SHA256 keys from `VAZY_MASTER_KEY` and encrypt with AES-256-GCM + explicit AAD binding. Enforced: `internal/storage/vault.go` `Seal`, `Open`, `buildVaultAAD`; `internal/storage/r2sync.go` `sealEnvelope`, `openEnvelope`; `internal/storage/mediavault/vault.go` `SealStream`, `ReadRange`.
  - I16 Structured logging redacts sensitive keys/tokens and strips control characters to prevent log injection. Enforced: `internal/logging/logging.go` `replaceAttr`, `SanitizeString`.
- sinks: SQLite database file, `/data` filesystem, R2 snapshot endpoint, container stdout logs.

### S7 Cloudflare Edge, Frontend Security Layer & Build/Runtime Infra
- paths: `cloudflare/**`, `cloudflare.config.ts`, `vite.config.ts`, `web/public/**`, `web/index.html`, `web/src/main.tsx`, `web/src/App.tsx`, `web/src/lib/**`, `Dockerfile`, `compose.yaml`, `.github/workflows/**`
- reached by: P1, P3, P5
- input: public HTTP requests at Cloudflare Edge, DO container proxy requests, R2 gateway requests, browser DOM/storage/API responses, CI workflow events.
- invariants:
  - I17 Responses carry strict SHA-256 CSP (`require-trusted-types-for 'script'`, `trusted-types vazy-turnstile`, zero `'unsafe-inline'`, zero `createHTML`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `COOP`, and `CORP`. Enforced: `internal/server/headers.go` `NewHeaderPolicy`, `ApplySecurityHeaders`; `web/src/lib/trusted-types.ts`; `web/public/_headers`.
  - I18 Edge worker fails closed (`502`) if `/api/*`, `/webhooks/*`, or `/healthz` misroute to static assets; DO R2 gateway restricts intercepted requests to exact snapshot/blob paths. Enforced: `cloudflare/edge-worker.ts` `fetch`; `cloudflare/worker.ts` `R2StateGateway`.
  - I19 Runtime container runs non-root (`65532:65532`) on `distroless/static-debian13:nonroot` with `read_only: true`, `cap_drop: [ALL]`, and `no-new-privileges:true`. Enforced: `Dockerfile`, `compose.yaml`.
- sinks: Cloudflare Edge responses, Durable Object container lifecycle, browser DOM/script execution, R2 object store, CI release artifacts.

## Global invariants
- G1 Zero hardcoded credentials and zero secret exposure in HTTP errors, logs, or container images; runtime secrets are provided strictly via env/secret mounts. Enforced: `internal/auth/admin.go`, `internal/logging/logging.go`, `Dockerfile`.
- G2 All untrusted network/storage/parser boundaries enforce explicit size, rate, and timeout bounds (assumed complete across all handlers; verified by audit). Enforced: `internal/netguard/ssrf.go`, `internal/docpreview/docpreview.go`, `internal/server/server.go`.
