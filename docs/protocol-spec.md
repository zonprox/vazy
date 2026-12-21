# Vazy Clean-Room Wire & Protocol Specification

This document defines the clean-room wire specifications implemented by `internal/zalo/` (Personal Zalo Web/WS) and `internal/zalobot/` (Official Zalo Bot Platform). All external protocol quirks and legacy symmetric primitives (`MD5`, `AES-CBC`, server key typos) are strictly quarantined inside `internal/zalo/crypto` and `internal/zalo/wire` and never leak into domain, storage, or UI layers.

Related documents: [Architecture](architecture.md) · [Security Policy](../SECURITY.md)

---

## 1. Personal Zalo Clean-Room Wire Protocol (`internal/zalo/`)

### 1.1. Dynamic API Version Discovery
1. Fetch `https://chat.zalo.me/`.
2. Locate the `default-embed-render.<hash>.js` asset URL under `zalo-chat-static.*`.
3. Extract `apiVersion` (fallback `695`) and `apiType` (`30` for web, `31` for embed). Cache by script hash.

### 1.2. QR Login State Machine
1. `GET https://id.zalo.me/account?continue=https%3A%2F%2Fchat.zalo.me%2F` -> extract login bundle version from `stc-zlogin.zdn.vn/main-<ver>.js`.
2. `POST https://id.zalo.me/account/logininfo` (`continue`, `v`).
3. `POST https://id.zalo.me/account/authen/qr/generate` (`cliGenQR=0`, `continue`, `v`) -> base64 PNG QR, `code`, `token`.
4. Long-poll `POST https://id.zalo.me/account/authen/qr/waiting-scan` (100s timeout; retry transient HTTP `502`/`504` or `error_code == 8`; handle 2-layer QR when `data.status == 4`; fail on `status == 5`).
5. Long-poll `POST https://id.zalo.me/account/authen/qr/waiting-confirm` (`-13` declined, `-14` expired, `0` confirmed with redirect URL).
6. `GET checksession` with manual redirect handling preserving `Referer: https://id.zalo.me/` and storing multi-cookie `Set-Cookie` headers in the account's isolated `http.CookieJar`.
7. `GET https://jr.chat.zalo.me/jr/userinfo` -> verify `logged == true` and derive persistent `imei = uuid.NewV4().String() + "-" + md5Hex(userAgent)`.

### 1.3. Cookie Session Bootstrap
1. Pre-session `GET https://wpa.chat.zalo.me/api/login/getServerInfo` -> extract `sp_mtn` and `bkt`.
2. `GET https://wpa.chat.zalo.me/api/login/getLoginInfo` (encrypted with `ParamsEncryptor v2` + `signkey`) -> decrypt `zpw_enk` (`secretKey`), `uid`, `zpw_service_map_v3`, `zpw_ws`, and `viewerkey`.
3. Post-login `GET .../getServerInfo` (`sp_mtn`, `bkt`, `floatMenuPos="null"`). Server payload quirk `setttings` / `settings` is normalized inside `internal/zalo/wire`.

### 1.4. Five-Layer Wire Cryptography (`internal/zalo/crypto`)
1. **Request Signature (`SignKey`):**
   - `MD5("zsecure" + opType + concatValuesSortedByKeyAsc)` encoded as lowercase hex.
2. **Pre-Login `ParamsEncryptor v2`:**
   - Static master AES-256-CBC key: `"3FC4F0D2AB50057BCE0D90D9187A22B1"` (32 ASCII bytes), zero IV (`16 * 0x00`), PKCS#7 padding.
   - `zcid = UPPER_HEX(AES-256-CBC("<type>,<imei>,<ts>"))`.
   - `zcid_ext` = CSPRNG random hex (6–12 chars).
   - `encryptKey (32 ASCII bytes) = evenChars(UPPER_HEX(MD5(zcid_ext)))[0:8] + evenChars(zcid)[0:12] + reverse(oddChars(zcid))[0:12]`.
   - Request parameters JSON encrypted and URL-unescaped response `data` decrypted using `AES-256-CBC(encryptKey, zeroIV, PKCS7)` in Base64.
3. **Session REST Encryption:**
   - `AES-CBC(Base64Decode(zpw_enk), zeroIV, PKCS7)` encoded as Base64; response envelope `{error_code, error_message, data}` unwrapped via `encoding/json/v2`.
4. **WebSocket Frame Decryption (`encryptMode`):**
   - `0`: Raw UTF-8 JSON bytes.
   - `1`: Base64 -> `compress/zlib` inflate -> JSON.
   - `2`: `url.QueryUnescape(payload)` -> Base64 -> `nonce = buf[0:16]`, `aad = buf[16:32]`, `ct = buf[32:]` -> `cipher.NewGCMWithNonceSize(aesBlock, 16).Open(nil, nonce, ct, aad)` -> `compress/zlib` inflate -> JSON.
   - `3`: Same 16-byte-nonce AES-GCM without `zlib` inflation.
5. **Sync v2 E2EE (`internal/zalo/syncv2`):**
   - Fetch `libs/libzproto_wasm_bg.<hash>.wasm` via `sync-v2-worker.<hash>.js`, execute via pure-Go `wazero` (serialized by a global 1-permit semaphore), inflate via `klauspost/compress/zstd`, decode `Sync2.Conversation/Message.SyncChunk` via `google.golang.org/protobuf`, and batch-resolve Global IDs via `/api/gid/decrypt` (batch size 50).

### 1.5. WebSocket Binary Framing & Single-Session Guard (`internal/zalo/ws`)
- Binary frame layout: `[version: uint8][cmd: uint16 LE][subCmd: uint8][utf8 JSON body]`.
- `cmd` is encoded strictly as little-endian `uint16` at bytes `[1:3]`, avoiding the `zca-js` `setInt32` overwrite into `subCmd`.
- Command map: `1/1` (`cipherKey` + start `2/1` heartbeat), `501/551` (1-1 message/undo), `521` (group message/undo), `502`/`522` (delivered/seen), `510`/`511` (old messages), `590`/`591`/`592` (Sync v2 RPC), `601` (system/group/friend notices), `602` (`typing`/`gtyping`), `610`/`611`/`612` (reactions), `3000` (`DuplicateConnection`).
- **Single-Session Guard:** Close codes `3000` (`DuplicateConnection`) and `3003` (`KickConnection`) MUST NEVER trigger automatic reconnection; runtime transitions to `paused_duplicate_session` and emits `EventStatusChange`.

### 1.6. Cloud History & Prohibited Endpoints
- NEVER call deprecated `/api/group/history`.
- Use `getCloudMessage` (`/api/cm/getrecentv2` + `/api/cm/getoldv2`), halting cleanly on `hasMore == 0` or error `-69`.

---

## 2. Official Zalo Bot Platform (`internal/zalobot`)

Reference: `https://bot.zaloplatforms.com/docs` (distinct from Zalo OA).

### 2.1. Endpoint Base & Authentication
- Base URL: `https://bot-api.zaloplatforms.com/bot<BOT_TOKEN>/<method>`
- Token format: `<numeric_id>:<secret>` stored encrypted in `vault_secrets` (`purpose = "zalobot_token"`).

### 2.2. Supported 12 Endpoints
- **Lifecycle:** `getMe`, `getUpdates`, `setWebhook`, `testWebhook`, `getWebhookInfo`, `deleteWebhook`
- **Messaging:** `sendMessage` (1–2000 UTF-16 chars auto-chunked, `parse_mode` `markdown` or `html`, `text_styles`), `sendPhoto`, `sendSticker`, `sendVoice` (`.aac`), `sendFile`, `sendChatAction` (`typing`, `upload_photo`)

### 2.3. Transport Modes (Mutually Exclusive per Bot)
- **Long Polling (`polling`, default):** Calls `deleteWebhook` on start, polls `getUpdates` with `timeout=30s`. API/HTTP `408` is treated as a normal idle cycle; `503`/network failures apply jittered exponential backoff.
- **Webhook (`webhook`):** Receives `POST /webhooks/zalobot/{bot_id}`, checks `X-Bot-Api-Secret-Token` with `crypto/subtle.ConstantTimeCompare`, queues into bounded async worker (`256`), and returns `200 OK` within `< 200ms` (under Zalo's 2s SLA).

### 2.4. Security & Quota Controls
- Strict `owner_ids` allowlist checked against `update.Message.From.ID` before parsing commands or invoking AI.
- Track `monthly_sent_count`; transition to `quota_paused` on HTTP/API `429`.
