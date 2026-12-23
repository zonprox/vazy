# Changelog

All notable changes to **Vazy** are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-22

### Added
- **Clean-Room Multi-Account Personal Zalo Engine (`internal/zalo/`):**
  - Isolated per-account `AccountRuntime` supervision with dedicated cookie jars, persistent `imei`/`viewerKey`, optional encrypted HTTP/SOCKS5 proxies, per-account anti-ban rate limiting & circuit breaker, and non-loop guards on `DuplicateConnection (3000)` and `KickConnection (3003)`.
  - Offline-verified 5-layer wire crypto (`signkey`, `ParamsEncryptor v2`, session `AES-CBC`, 16-byte-nonce `AES-GCM` WebSocket frames, and pure-Go `wazero` + Zstd + Protobuf Sync v2).
  - QR login state machine, cookie session import/bootstrap, `RequestWS` RPC correlation, 17 normalized WebSocket events, cloud history sync (`getCloudMessage`), and full 169-endpoint messaging, media, stickers/Giphy, conversation management, contacts/social, groups/communities, boards/polls/reminders, profile/privacy, quick messages, bank/VietQR, and zBusiness APIs.
- **Official Zalo Bot Platform Integration (`internal/zalobot/`):**
  - Complete 12-endpoint typed client (`getMe`, `getUpdates`, `setWebhook`, `testWebhook`, `getWebhookInfo`, `deleteWebhook`, `sendMessage` with UTF-16 2000-char chunking, `sendPhoto`, `sendSticker`, `sendVoice`, `sendFile`, `sendChatAction`).
  - Mutually exclusive Long Polling and constant-time-verified Webhook transport modes, strict `owner_ids` allowlist, monthly quota tracking, and slash commands (`/brief`, `/tasks`, `/pending`, `/approve`, `/edit`, `/reject`, `/pause`, `/status`).
- **AI Agent, Scope Policy, Approvals & Task Hub:**
  - Multi-provider AI registry supporting Google Gemini (`google.golang.org/genai` Interactions, Decisions `gemini-decision-2`, Embeddings `gemini-embedding-2`), OpenAI Responses API, Anthropic Messages API, and OpenAI-compatible/Ollama endpoints.
  - Per-`(account_id, thread_id)` 4-level scope policy (`ignore`, `observe`, `copilot`, `autonomous`), sliding message coalescer, hybrid SQLite `FTS5` + `vec1` RAG, atomic SHA-256 `action_digest` approval queue, task deduplication, 2-way Zalo board/reminder sync, and Morning Brief / EOD Digest scheduler.
- **Bilingual Web UI (`web/`):**
  - Built with React 19, TypeScript 7, Tailwind CSS v4, `@base-ui/react`, and `shadcn/ui` (`base-luma`) using self-hosted `Inter Variable` and `Geist Mono Variable` (Latin + Vietnamese) with OKLCH WCAG 2.2 AA `light-dark()` tokens and full `en` / `vi` i18n parity.
  - 3-pane Messenger `Inbox`, 4-tab `Contacts & Groups` hub, 1-1 & Group Info/Board Drawer, Sticker/Giphy/Quick-Reply/VietQR composer tools, 6-tab Zalo Account Settings (`Connections`), Approvals Queue, Tasks Hub, Scopes & Policies, AI Assistant & Knowledge Base, and Settings views with real-time WebSocket updates.
- **Dual-Target Deployment & Zero-Trust Security:**
  - Hardened distroless multi-arch `Dockerfile` (`CGO_ENABLED=0`, non-root `65532:65532`, `/vazy healthcheck`), standalone `compose.yaml` (with optional `cloudflared` webhook profile), and Cloudflare Native deployment (`cloudflare.config.ts` + `cloudflare/worker.ts` singleton `VazyRuntimeDO` + `R2StateGateway` encrypted SQLite snapshots).
  - Atomic single-admin Argon2id bootstrap, optional Cloudflare Turnstile verification, HKDF-SHA256 + AES-256-GCM AAD vault, SSRF-hardened HMAC-signed Media Proxy, memory-only Hidden Chat PIN handling, default `Permissions-Policy: microphone=()` (opt-in via `VAZY_ALLOW_MIC_RECORDING=true`), and Turnstile-aware SHA-256 CSP + Trusted Types.

[Unreleased]: https://github.com/zonprox/vazy/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/zonprox/vazy/releases/tag/v0.1.0
