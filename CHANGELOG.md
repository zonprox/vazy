# Changelog

All notable changes to **Vazy** are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.3.0] - 2027-01-01

### Added
- **3-Tier Multi-Account Workspace UX (`web/`):**
  - Added a compact horizontal account filter strip in `ThreadRail` when multiple accounts are linked, featuring semantic color rings, attention/unread dots, and tooltips.
  - Added strictly non-interactive `AccountCornerAvatar` (`size="xs"`) overlays for unified inbox rows and borderless `AccountInlineIndicator` hover chips across Inbox, Tasks, Approvals, Scopes, and Assistant, while hiding redundant account chrome in single-account or focused-account mode.
  - Added a subtle `"Sending as"` indicator in `ChatComposer` when multiple accounts are configured.
- **Groups Tab Leave & Silent Leave Controls (`web/src/features/contacts/`):**
  - Added a visible `<CardAction>` menu on group cards matching the Friends tab, exposing both **Leave group** and **Leave silently** in `<DropdownMenu>` and `<ContextMenu>`, synced confirmation dialog states, and an owner-transfer notice when the active user is the group creator.
- **Non-Sticky Pinned Bar & Shortcut (`web/src/features/inbox/`):**
  - Added a header `PinIcon` shortcut when pinned messages exist to open the Info Drawer directly on the Pinned tab.

### Changed
- **Automatic Conversation & Thread History Loading (`internal/server/`, `web/src/features/inbox/`):**
  - Replaced manual older/cloud/more-threads buttons with automatic `IntersectionObserver` scroll-up loading (local SQLite, WebSocket history, and one-time cloud fallback), empty-thread auto-cloud loading with skeleton states, and automatic `other`-bucket pagination in `ThreadRail`.
  - Repositioned the Inbox pinned message bar inside `<MessageScrollerViewport>` so it scrolls naturally without covering messages, with scroll-position compensation on asynchronous loads.
- **Clean Chat Composers & Reaction Picker (`web/src/features/inbox/`, `web/src/features/assistant/`):**
  - Replaced the wide text `"Remove reaction"` button with an accessible `CircleOffIcon` icon button and tooltip.
  - Removed redundant `Enter` / `Shift+Enter` `<Kbd>` badges beside chat send buttons while preserving keyboard-accessible shortcut tooltips (`focusableWhenDisabled`).

### Fixed
- **Avatar Stability, Single-Shot Resigning & JXL Negotiation (`internal/server/`, `web/`):**
  - Added 24-hour bucketed `SignAvatarURL` signing across all avatar endpoints and legacy avatar upgrades in `/media/resign`, plus `resignAvatarProxyUrl` with bounded caching, in-flight deduplication, and single-shot stop-on-failure handling in `<AvatarImage>`.
  - Stabilized thread/member avatar URLs during list refreshes so existing sizes do not flicker mid-session.
  - Emitted `Vary: Accept` and enforced strict non-JXL rejection (`406 Not Acceptable`) on both cached and streamed media proxy paths when browsers do not advertise `image/jxl`.
- **Quoted Message Author Resolution (`internal/zalo/`, `internal/ai/`, `internal/server/`, `web/`):**
  - Parsed wire quote author names (`fromD`/`dName`/`senderName`), added 4-level contact/group-member/conversation/message fallback resolution, suppressed raw `"Owner"` or UID labels, and resolved own quotes (`is_self`) to `"You"`.
- **Cursor-Aware Cloud History (`internal/server/handlers_zalo_chat.go`):**
  - Resolved `global_msg_id` to `beforeSentAt` so cloud history fetches return the true pre-cursor page and accurate `has_more` state.
- **Friend Request Payload Sanitization (`internal/zalo/api/social.go`, `internal/server/`, `web/`):**
  - Stripped raw JSON suggestion payloads (such as `suggestionType`) from friend requests and recommendations across wire parsing, database DTO reads, and Web UI rendering.

## [0.2.0] - 2026-12-31

### Added
- **Rich Messaging & Contact Cards (`internal/zalo/`, `web/`):**
  - Automatic contact QR lookup (`GetQR`) on `SendFriendCard`, encrypted group `/api/group/forward` card dispatch, and contact metadata hydration (`user_id`, `display_name`, `avatar_url`, `phone_number`, `qr_code_url`).
  - Upgraded Inbox contact cards with resignable avatar `<ResignableImage>`, phone copy button, QR lightbox preview, profile inspection (`FriendDetailDialog`), and conditional `"Add friend"` action.
  - Added `zinstant.bankcard` XML parsing (`parseWireBankCard`) with Vietnam BIN lookup fallback and account-number copy, `location` cards with safe external `https://maps.google.com/?q=...` map links, `unsupported` message notices, `sendGroupCallMessage` group call placeholders, and read-path DTO self-healing (`selfHealAttachment`).
- **WebSocket Liveness, Proactive Renewal & Safe Reconnect:**
  - Server-driven `/data/pingInterval` clamping (`[30s, 150s]`), `t=<ms>` handshake clock offset, `10s` write deadlines, `30s`/`75s` watchdog, `>15s` sleep/wake jump probe, sanitized close-reason logging, strict `3000`/`3003` close-code scoping, and `/data/qCmds` / `ctrl_qCmds` WebSocket `617`/`620` control handling.
  - Proactive session token renewal (`zpw_kt`, `end_ts`, `/api/exta/rnw`) and diff-based cookie persistence without destructive stale overwrites.
  - `session_expired` account status, inline reconnect banners in `AppShell` and `InboxView` with reusable `RelinkQRDialogHost`, opt-in `auto_recover_kick` (`3003`) recovery protected by a 5-minute anti-fight circuit breaker, Official Bot `/reconnect` command, `get-last-msgs` catch-up sync, and `POST /api/v1/zalo/proxy/test` with inline latency diagnostics.
  - `RewriteZaloJXLURL` CDN rewrite, `404`/`410` expired media distinction (`archive_status: "expired"`), Sync v2 16-type message mapping, and own-send echo deduplication (`cli_msg_id`).
- **Official Zalo Bot Wire Compliance & Group Controls:**
  - Full wire alignment (`voice_url`, `file_url`, UTF-16 `start/len/st` styles, `reply_to_message_id`, multipart byte uploads, flat media/link fields, transient `403` error mapping, and `INFO` logging for unsupported updates).
  - Personal Zalo `LeaveGroup` `silent` flag, `lock_view_member` group setting, `WSControlWire` extended group events, and centered `<Marker>` group system notices in Inbox.
- **Boards, Personal To-Do Sync & Remaining Workspace Controls:**
  - Server-side message pinning (`board/pin`, `friendboard`, `ClientMessageType`) and inline editing for group notes and reminders (`editNote`, `editReminder`).
  - Personal To-Do sync (`-69` fallback handling, `zalo_todo_id`, SQLite migration `v6`) with UI sync toggle, status badge, and `POST /api/v1/tasks/{id}/sync-zalo`.
  - Wired `sendVideo`, `sendGif`, personalized & suggested stickers, `getMessageStatus` delivery/read inspection, group `addBlocked`, blocked contacts filter, extended profile details (`getProfileExtra`), `RegisterCatalog`, and the Recalled Messages drawer (`GET /api/v1/inbox/recalled`) with jump-to-thread navigation.

### Fixed
- **Production Media & Social Stability:** Bounded `mediaarchive` worker lifecycle contexts so canceled syncs do not log spurious shutdown errors, downgraded expected canceled board requests cleanly, and added a 1-hour negative cache for empty social profile responses.

### Security
- **SSRF-Guarded Proxy Testing & URL Hygiene:** Enforced dial-time IP validation on `POST /api/v1/zalo/proxy/test` and strict `isSafeExternalUrl` / `sanitizeImageSrc` gating across contact QR, avatar, and location map links.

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

[Unreleased]: https://github.com/zonprox/vazy/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/zonprox/vazy/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/zonprox/vazy/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/zonprox/vazy/releases/tag/v0.1.0
