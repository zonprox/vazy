package server

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/coder/websocket"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/mediaarchive"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

type stubMinimalZaloMgr struct {
	zalo.AccountManager
}

type statusTestHarness struct {
	srv   *Server
	db    *storage.DB
	vault *storage.Vault
	ts    *httptest.Server
}

func newStatusTestHarness(
	t *testing.T,
	withAllDeps bool,
	zaloOverride zalo.AccountManager,
	r2SyncURL string,
) statusTestHarness {
	t.Helper()

	tmpDir := t.TempDir()
	db, err := storage.Open(t.Context(), filepath.Join(tmpDir, "status.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 21)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}

	authSvc, err := auth.NewService(t.Context(), db, auth.Options{
		RequireSetupCode: false,
		SetupOutput:      io.Discard,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	policyEng, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, nil, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	appQ, err := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	wsHub := NewWSHub(slog.New(slog.DiscardHandler))

	var (
		zaloMgr       = zaloOverride
		botMgr        *zalobot.BotManager
		mediaVault    *mediavault.Vault
		mediaArchiver *mediaarchive.Archiver
		storageSvc    *storage.StorageService
		cacheReg      storage.CacheRegistry
	)

	if withAllDeps {
		cacheReg = storage.NewCacheRegistry()
		localBackend, lbErr := mediavault.NewLocalBackend(filepath.Join(tmpDir, "media"))
		if lbErr != nil {
			t.Fatalf("NewLocalBackend: %v", lbErr)
		}
		mediaVault, err = mediavault.NewVault(masterKey, localBackend, localBackend.TempDir())
		if err != nil {
			t.Fatalf("mediavault.NewVault: %v", err)
		}
		storageSvc, err = storage.NewStorageService(db, storage.StorageServiceOptions{
			Backend: localBackend,
			Caches:  cacheReg,
			Logger:  slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatalf("NewStorageService: %v", err)
		}
		mediaArchiver, err = mediaarchive.New(mediaarchive.Options{
			DB:             db,
			Vault:          mediaVault,
			StorageService: storageSvc,
			Logger:         slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatalf("mediaarchive.New: %v", err)
		}
		if zaloMgr == nil {
			zm, zmErr := zalo.NewManager(db, vault, netguard.NewFetcher(), slog.New(slog.DiscardHandler))
			if zmErr != nil {
				t.Fatalf("zalo.NewManager: %v", zmErr)
			}
			zaloMgr = zm
		}
		botMgr, err = zalobot.NewManager(db, vault, zalobot.NewClient(zalobot.DefaultBaseURL, nil), "", slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("zalobot.NewManager: %v", err)
		}
	}

	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, zaloMgr, botMgr, nil, nil, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}

	staticFS := fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><html><head><title>Vazy</title></head><body><div id="root"></div></body></html>`)},
	}

	cfg := config.Config{
		ListenAddr:      "127.0.0.1:8080",
		MasterKey:       masterKey,
		TurnstileSecret: "turnstile-secret-do-not-leak-999",
		AllowedOrigins:  []string{"https://vazy.example.com", "http://127.0.0.1:8080"},
		R2SyncEndpoint:  r2SyncURL,
		Timezone:        "Asia/Ho_Chi_Minh",
	}

	srv, err := New(Dependencies{
		Config:         cfg,
		DB:             db,
		Auth:           authSvc,
		ZaloMgr:        zaloMgr,
		BotMgr:         botMgr,
		PolicyEng:      policyEng,
		Approvals:      appQ,
		Tasks:          taskSvc,
		Agent:          agent,
		Registry:       reg,
		WSHub:          wsHub,
		StaticFS:       staticFS,
		MediaVault:     mediaVault,
		MediaArchiver:  mediaArchiver,
		StorageService: storageSvc,
		CacheRegistry:  cacheReg,
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})
	return statusTestHarness{srv: srv, db: db, vault: vault, ts: ts}
}

func TestSystemStatusAuthAndGuards(t *testing.T) {
	t.Parallel()

	h := newStatusTestHarness(t, false, nil, "")
	ts := h.ts

	// 1. Unauthenticated request must fail closed with 401.
	unauthReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/system/status", nil)
	unauthResp, err := ts.Client().Do(unauthReq)
	if err != nil {
		t.Fatalf("unauthenticated status request: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/v1/system/status status=%d, want 401", unauthResp.StatusCode)
	}

	cookie := setupAdminCookieForTest(t, ts)

	// 2. Cross-site Sec-Fetch-Site must fail closed with 403 even with valid cookie.
	crossReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/system/status", nil)
	crossReq.AddCookie(cookie)
	crossReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossResp, err := ts.Client().Do(crossReq)
	if err != nil {
		t.Fatalf("cross-site status request: %v", err)
	}
	_ = crossResp.Body.Close()
	if crossResp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site GET /api/v1/system/status status=%d, want 403", crossResp.StatusCode)
	}

	// 3. Non-GET methods must be rejected (404/405).
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		mReq, _ := http.NewRequestWithContext(t.Context(), method, ts.URL+"/api/v1/system/status", strings.NewReader(`{}`))
		mReq.AddCookie(cookie)
		mReq.Header.Set("Content-Type", "application/json")
		mResp, mErr := ts.Client().Do(mReq)
		if mErr != nil {
			t.Fatalf("%s /api/v1/system/status: %v", method, mErr)
		}
		_ = mResp.Body.Close()
		if mResp.StatusCode != http.StatusNotFound && mResp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/v1/system/status status=%d, want 404 or 405", method, mResp.StatusCode)
		}
	}

	// 4. Authenticated GET succeeds with 200 and no-store/nosniff headers.
	okReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/system/status", nil)
	okReq.AddCookie(cookie)
	okReq.Header.Set("Sec-Fetch-Site", "same-origin")
	okResp, err := ts.Client().Do(okReq)
	if err != nil {
		t.Fatalf("authenticated status request: %v", err)
	}
	defer func() { _ = okResp.Body.Close() }()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated GET /api/v1/system/status status=%d, want 200", okResp.StatusCode)
	}
	if got := okResp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
	if got := okResp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options=%q, want nosniff", got)
	}
}

func TestSystemStatusUnavailableAndUnstartedStates(t *testing.T) {
	t.Parallel()

	// Case A: Nil optional dependencies (StorageService=nil, ZaloMgr=nil, BotMgr=nil, MediaArchiver=nil, CacheRegistry=nil)
	// and unstarted Agent.
	hNil := newStatusTestHarness(t, false, nil, "")
	tsNil := hNil.ts
	cookieNil := setupAdminCookieForTest(t, tsNil)

	respNil := doAuthedJSON(t, http.MethodGet, tsNil.URL+"/api/v1/system/status", cookieNil, "")
	rawNil, err := io.ReadAll(respNil.Body)
	_ = respNil.Body.Close()
	if err != nil || respNil.StatusCode != http.StatusOK {
		t.Fatalf("nil deps status=(%d, %v): %s", respNil.StatusCode, err, string(rawNil))
	}

	var dtoNil SystemStatusDTO
	if err := json.Unmarshal(rawNil, &dtoNil); err != nil {
		t.Fatalf("unmarshal nil deps status: %v", err)
	}

	if dtoNil.Logs.RuntimeStream.Status != probeUnavailable || dtoNil.Logs.RuntimeStream.Reason != "streamed_to_process_stderr" {
		t.Fatalf("unexpected runtime_stream: %+v", dtoNil.Logs.RuntimeStream)
	}
	if dtoNil.Logs.CleanupRuns.Status != probeUnavailable {
		t.Fatalf("expected cleanup_runs unavailable when storageSvc=nil, got %+v", dtoNil.Logs.CleanupRuns)
	}
	if dtoNil.Cache.Status != probeUnavailable || dtoNil.Cache.LocalHotCache.Status != probeUnavailable || dtoNil.Cache.LocalHotCache.Bytes != nil {
		t.Fatalf("expected cache & local_hot_cache unavailable, got %+v", dtoNil.Cache)
	}
	if dtoNil.Quota.MediaStorage.Status != probeUnavailable || dtoNil.Quota.R2Snapshot.Status != probeUnavailable ||
		dtoNil.Quota.ZaloAntibanHourly.Status != probeUnavailable || dtoNil.Quota.ZaloBotMonthly.Status != probeUnavailable ||
		dtoNil.Quota.AIProviderQuota.Status != probeUnavailable {
		t.Fatalf("expected all quota sections unavailable when deps nil, got %+v", dtoNil.Quota)
	}
	if dtoNil.TokenMetrics.UsageMetering.Status != probeUnavailable || dtoNil.TokenMetrics.UsageMetering.Reason != "llm_token_metering_not_instrumented" {
		t.Fatalf("unexpected token usage_metering: %+v", dtoNil.TokenMetrics.UsageMetering)
	}
	if dtoNil.ConnectionStatus.ZaloAccounts.Status != probeUnavailable || dtoNil.ConnectionStatus.ZaloBots.Status != probeUnavailable {
		t.Fatalf("expected zalo_accounts and zalo_bots unavailable, got %+v", dtoNil.ConnectionStatus)
	}
	if len(dtoNil.Queue.BoundedQueues) != 7 {
		t.Fatalf("expected 7 bounded_queues entries, got %d", len(dtoNil.Queue.BoundedQueues))
	}
	for _, q := range dtoNil.Queue.BoundedQueues {
		if q.Status != probeUnavailable {
			t.Fatalf("expected bounded queue %q to be unavailable when unstarted/nil, got %+v", q.Name, q)
		}
		if q.Name == "ai_recall_notify" && q.Capacity != nil {
			t.Fatalf("expected ai_recall_notify capacity=nil, got %v", *q.Capacity)
		}
	}

	// Verify ai_recall_notify encodes capacity: null in raw JSON.
	if !strings.Contains(string(rawNil), `"name":"ai_recall_notify"`) || !strings.Contains(string(rawNil), `"capacity":null`) {
		t.Fatalf("expected ai_recall_notify with capacity:null in JSON, got %s", string(rawNil))
	}

	// Case B: Non-nil mock ZaloMgr that does NOT implement optional telemetry/lister interfaces,
	// plus StorageService != nil and R2SyncEndpoint == "" -> r2_snapshot must report "unconfigured".
	hMock := newStatusTestHarness(t, true, &stubMinimalZaloMgr{}, "")
	tsMock := hMock.ts
	cookieMock := setupAdminCookieForTest(t, tsMock)

	respMock := doAuthedJSON(t, http.MethodGet, tsMock.URL+"/api/v1/system/status", cookieMock, "")
	var dtoMock SystemStatusDTO
	if err := json.UnmarshalRead(respMock.Body, &dtoMock); err != nil {
		_ = respMock.Body.Close()
		t.Fatalf("unmarshal mock status: %v", err)
	}
	_ = respMock.Body.Close()

	if dtoMock.ConnectionStatus.ZaloAccounts.Status != probeUnavailable ||
		dtoMock.Quota.ZaloAntibanHourly.Status != probeUnavailable {
		t.Fatalf("expected mock AccountManager without telemetry interface to degrade to unavailable, got acct=%+v antiban=%+v",
			dtoMock.ConnectionStatus.ZaloAccounts, dtoMock.Quota.ZaloAntibanHourly)
	}
	if dtoMock.Quota.R2Snapshot.Status != probeUnconfigured || dtoMock.Quota.R2Snapshot.SyncConfigured {
		t.Fatalf("expected r2_snapshot unconfigured when VAZY_R2_SYNC_URL is unset, got %+v", dtoMock.Quota.R2Snapshot)
	}
}

func TestSystemStatusSecretRedaction(t *testing.T) {
	t.Parallel()

	h := newStatusTestHarness(t, true, nil, "https://r2-sync-secret.internal/state")
	db, vault, ts := h.db, h.vault, h.ts
	cookie := setupAdminCookieForTest(t, ts)

	now := time.Now().UTC().Unix()
	acctID := uuid.NewV7().String()
	botID := uuid.NewV7().String()

	const (
		fixtureIMEI        = "IMEI-FIXTURE-9876543210-ZALO"
		fixtureUA          = "FixtureCustomUserAgent/99.1"
		fixtureOwnerID     = "owner-zalo-uid-fixture-777"
		fixtureBotZaloID   = "bot-zalo-internal-id-888"
		fixtureAIBaseURL   = "https://fixture-llm-gateway.internal/v1/private"
		fixtureWebhookAddr = "https://webhook.fixture.example.com/webhooks/zalobot/private-path"
	)
	fixtureProxy := strings.Join([]string{"socks5://", "proxyuser", ":", "proxypass987", "@10.9.8.7:1080"}, "")
	fixtureZaloSession := fmt.Sprintf(`{"uid":"123","zpw_sek":%q,"cipherKey":%q}`, "SUPER_FIXTURE_ZPW_SEK_VALUE", "TOP_FIXTURE_CIPHER_KEY")
	fixtureBotValue := "9988776655:" + "FIXTURE_BOT_VAL_XYZ123"
	fixtureWebhookSig := "webhook_hmac_fixture_" + "abcdef123456"
	fixtureAICred := "sk-proj-" + "superfixtureapikey1234567890"
	fixtureAuditMeta := fmt.Sprintf(`{"password":%q,"api_key":%q}`, "audit-meta-pass-leak", "audit-meta-key-leak")
	fixtureBearerVal := "abcdefghij" + "klmnop12345"
	fixtureBearerText := "Bearer " + fixtureBearerVal
	fixtureQueryText := "https://example.com/cb?zpw_sek=" + "leak_sek_123" + "&imei=" + "leak_imei_456"

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, color_tag, display_name, imei, user_agent, has_proxy, status, last_error, enabled, last_connected_at, created_at, updated_at)
		VALUES (?, 'uid-redaction', 'Work Acct', 'blue', 'Alice', ?, ?, 1, 'error', ?, 1, ?, ?, ?)
	`, acctID, fixtureIMEI, fixtureUA, "dial "+fixtureProxy+" failed\x1b[31m\r\n"+fixtureQueryText, now, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}
	if err := vault.Seal(t.Context(), storage.PurposeZaloSession, acctID, 1, []byte(fixtureZaloSession)); err != nil {
		t.Fatalf("seal zalo session: %v", err)
	}
	if err := vault.Seal(t.Context(), storage.PurposeZaloProxy, acctID, 1, []byte(fixtureProxy)); err != nil {
		t.Fatalf("seal zalo proxy: %v", err)
	}

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_bots (id, bot_zalo_id, label, username, mode, bound_account_id, owner_ids_json, webhook_url, monthly_sent_count, quota_month, status, last_error, enabled, created_at, updated_at)
		VALUES (?, ?, 'Ops Bot', 'ops_bot', 'webhook', ?, ?, ?, 12, '2026-12', 'error', ?, 1, ?, ?)
	`, botID, fixtureBotZaloID, acctID, fmt.Sprintf(`[%q]`, fixtureOwnerID), fixtureWebhookAddr,
		"POST https://bot-api.zaloplatforms.com/bot"+fixtureBotValue+"/getUpdates failed", now, now); err != nil {
		t.Fatalf("insert zalo_bot: %v", err)
	}
	if err := vault.Seal(t.Context(), storage.PurposeZaloBot, botID, 1, []byte(fixtureBotValue)); err != nil {
		t.Fatalf("seal bot token: %v", err)
	}
	if err := vault.Seal(t.Context(), storage.PurposeZaloBotWebhook, botID, 1, []byte(fixtureWebhookSig)); err != nil {
		t.Fatalf("seal webhook secret: %v", err)
	}

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO ai_providers (id, provider_type, display_name, base_url, triage_model, reasoner_model, embedding_model, is_default, is_builtin, enabled, updated_at)
		VALUES ('compat-secret', 'openai_compatible', 'Private Gateway', ?, 'fast-m', 'main-m', 'embed-m', 0, 0, 1, ?)
	`, fixtureAIBaseURL, now); err != nil {
		t.Fatalf("insert ai_provider: %v", err)
	}
	if err := vault.Seal(t.Context(), storage.PurposeAIAPIKey, "compat-secret", 1, []byte(fixtureAICred)); err != nil {
		t.Fatalf("seal ai api key: %v", err)
	}

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO audit_logs (id, admin_id, event_type, account_id, actor, summary, metadata_json, created_at)
		VALUES (?, 1, 'auth.test', ?, 'admin', ?, ?, ?)
	`, uuid.NewV7().String(), acctID, "Auth failed with "+fixtureBearerText+" key="+fixtureAICred+"\x1b[2J", fixtureAuditMeta, now); err != nil {
		t.Fatalf("insert audit_log: %v", err)
	}

	resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/system/status", cookie, "")
	rawBytes, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status=(%d, %v): %s", resp.StatusCode, err, string(rawBytes))
	}
	body := string(rawBytes)

	forbiddenSubstrings := []string{
		fixtureIMEI,
		fixtureUA,
		"proxypass987",
		"proxyuser",
		"SUPER_FIXTURE_ZPW_SEK_VALUE",
		"TOP_FIXTURE_CIPHER_KEY",
		fixtureBotValue,
		fixtureWebhookAddr,
		fixtureWebhookSig,
		fixtureOwnerID,
		fixtureBotZaloID,
		fixtureAIBaseURL,
		fixtureAICred,
		"audit-meta-pass-leak",
		"audit-meta-key-leak",
		fixtureBearerVal,
		"leak_sek_123",
		"leak_imei_456",
		"turnstile-secret-do-not-leak-999",
		"https://r2-sync-secret.internal/state",
		cookie.Value,
		`"metadata_json"`,
		`"admin_id"`,
		`"base_url"`,
		"\x1b",
	}
	for _, needle := range forbiddenSubstrings {
		if strings.Contains(body, needle) {
			t.Fatalf("status payload leaked forbidden secret/field %q in response:\n%s", needle, body)
		}
	}
}

func TestSystemStatusRealTelemetryAndWSRTTReset(t *testing.T) {
	t.Parallel()

	h := newStatusTestHarness(t, true, nil, "https://r2.vazy.internal/snapshot")
	srv, db, ts := h.srv, h.db, h.ts
	srv.wsHub.pingPeriod = 25 * time.Millisecond
	srv.wsHub.pingTimeout = 2 * time.Second

	cookie := setupAdminCookieForTest(t, ts)
	now := time.Now().UTC().Unix()

	// Seed Zalo account & mark syncInFlight under syncMu before starting zaloMgr so runtime & limiter initialize.
	acctID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, color_tag, display_name, imei, user_agent, has_proxy, status, enabled, last_connected_at, created_at, updated_at)
		VALUES (?, 'z-uid-1', 'Sales', 'emerald', 'Sales Team', 'imei-1', 'ua-1', 0, 'connected', 1, ?, ?, ?)
	`, acctID, now, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}
	srv.syncMu.Lock()
	srv.syncInFlight[acctID] = "history"
	srv.syncMu.Unlock()

	// Seed Zalo Bot (without token in vault so Start spins up webhook workers without external network calls).
	botID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_bots (id, bot_zalo_id, label, username, mode, bound_account_id, owner_ids_json, webhook_url, monthly_sent_count, quota_month, status, enabled, created_at, updated_at)
		VALUES (?, 'bz-1', 'Notify Bot', 'notify_bot', 'polling', ?, '["o1","o2"]', '', 42, '2026-12', 'running', 1, ?, ?)
	`, botID, acctID, now, now); err != nil {
		t.Fatalf("insert zalo_bot: %v", err)
	}

	// Start ZaloMgr, BotMgr, Agent, and MediaArchiver so workers report "available".
	zaloMgr := srv.zaloMgr.(*zalo.Manager)
	if err := zaloMgr.Start(t.Context()); err != nil {
		t.Fatalf("zaloMgr.Start: %v", err)
	}
	defer func() { _ = zaloMgr.Stop(context.Background()) }()

	if err := srv.botMgr.Start(t.Context()); err != nil {
		t.Fatalf("botMgr.Start: %v", err)
	}
	defer func() { _ = srv.botMgr.Stop(context.Background()) }()

	srv.agent.Start(t.Context())
	defer srv.agent.Stop(false)

	srv.mediaArchiver.Start(t.Context())
	defer func() { _ = srv.mediaArchiver.Stop(context.Background()) }()

	var initialAuditCount int64
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_logs`).Scan(&initialAuditCount); err != nil {
		t.Fatalf("count initial audit_logs: %v", err)
	}

	// Seed 55 audit log rows (including one >500 runes to test truncation).
	longSummary := strings.Repeat("a", 620)
	for i := range 55 {
		sum := fmt.Sprintf("Event summary %d", i)
		if i == 54 {
			sum = longSummary
		}
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO audit_logs (id, admin_id, event_type, account_id, actor, summary, metadata_json, created_at)
			VALUES (?, 1, 'system.test', NULL, 'admin', ?, '{}', ?)
		`, uuid.NewV7().String(), sum, now+int64(i)+10); err != nil {
			t.Fatalf("seed audit_log %d: %v", i, err)
		}
	}

	// Seed persisted queue items (approval, task, media_blob).
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO approval_queue (id, short_code, account_id, thread_id, action_type, canonical_payload_json, action_digest, policy_version, confidence, source_quote, status, idempotency_key, expires_at, created_at)
		VALUES (?, 'AP-1', ?, 't1', 'send_reply', '{}', 'digest-1', 1, 0.9, 'hi', 'pending', 'idem-1', ?, ?)
	`, uuid.NewV7().String(), acctID, now+3600, now); err != nil {
		t.Fatalf("insert approval_queue: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO tasks (id, account_id, title, status, priority, created_at, updated_at)
		VALUES (?, ?, 'Follow up', 'in_progress', 'high', ?, ?)
	`, uuid.NewV7().String(), acctID, now, now); err != nil {
		t.Fatalf("insert task: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (id, account_id, origin_url_hash, origin_url, kind, status, created_at)
		VALUES (?, ?, 'hash-1', 'https://zadn.vn/img.png', 'image', 'stored', ?)
	`, uuid.NewV7().String(), acctID, now); err != nil {
		t.Fatalf("insert media_blob: %v", err)
	}

	// Trigger RAM cache hits and misses, and broadcast EventBroker events.
	srv.mediaCache.set("k1", []byte("cached-bytes"), "image/png", time.Now())
	_, _ = srv.mediaCache.get("k1", time.Now())
	_, _ = srv.mediaCache.get("missing-key", time.Now())
	for i := range 5 {
		srv.wsHub.Broadcast(ai.RealtimeEvent{
			Type:    "zalo.test",
			Payload: map[string]any{"n": i},
		})
	}

	// Connect an SSE subscriber ONLY -> active_clients > 0, but realtime_ws_ping MUST stay unavailable!
	sseCtx, sseCancel := context.WithCancel(t.Context())
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/events/stream", nil)
	sseReq.AddCookie(cookie)
	sseResp, err := ts.Client().Do(sseReq)
	if err != nil {
		t.Fatalf("SSE connect: %v", err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	sseReader := bufio.NewReader(sseResp.Body)
	if _, err := sseReader.ReadString('\n'); err != nil {
		t.Fatalf("SSE initial line: %v", err)
	}

	// Query status while only SSE is connected.
	fetchStatus := func() SystemStatusDTO {
		t.Helper()
		resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/system/status", cookie, "")
		var out SystemStatusDTO
		if err := json.UnmarshalRead(resp.Body, &out); err != nil {
			_ = resp.Body.Close()
			t.Fatalf("unmarshal status: %v", err)
		}
		_ = resp.Body.Close()
		return out
	}

	s1 := fetchStatus()
	wantAuditTotal := initialAuditCount + 55
	if s1.Logs.AuditLogs.TotalCount != wantAuditTotal || len(s1.Logs.AuditLogs.Recent) != 50 {
		t.Fatalf("audit_logs total=%d recent=%d, want %d and 50", s1.Logs.AuditLogs.TotalCount, len(s1.Logs.AuditLogs.Recent), wantAuditTotal)
	}
	if gotRunes := utf8.RuneCountInString(s1.Logs.AuditLogs.Recent[0].Summary); gotRunes > 500 {
		t.Fatalf("audit_logs summary rune length=%d, want <= 500", gotRunes)
	}
	if s1.Cache.EventReplayRing.Capacity != 1024 || s1.Cache.EventReplayRing.BufferedCount < 5 || s1.Cache.EventReplayRing.LatestSeq < 5 {
		t.Fatalf("unexpected event_replay_ring: %+v", s1.Cache.EventReplayRing)
	}
	if s1.ConnectionStatus.RealtimeHub.ActiveClients != 1 {
		t.Fatalf("expected 1 active SSE client, got %d", s1.ConnectionStatus.RealtimeHub.ActiveClients)
	}

	// Verify cache instrumentation: media_proxy_ram instrumented=true with 1 hit, 1 miss; flush-only caches instrumented=false.
	var sawRAM, sawFriends, sawAI bool
	for _, c := range s1.Cache.Caches {
		switch c.Name {
		case "media_proxy_ram":
			sawRAM = true
			if !c.Instrumented || c.Hits != 1 || c.Misses != 1 || c.HitRate == nil || *c.HitRate != 0.5 {
				t.Fatalf("unexpected media_proxy_ram cache entry: %+v", c)
			}
		case "zalo_friends_cache":
			sawFriends = true
			if c.Instrumented || c.HitRate != nil {
				t.Fatalf("expected zalo_friends_cache instrumented=false hit_rate=nil, got %+v", c)
			}
		case "ai_provider_cache":
			sawAI = true
			if c.Instrumented || c.HitRate != nil {
				t.Fatalf("expected ai_provider_cache instrumented=false hit_rate=nil, got %+v", c)
			}
		}
	}
	if !sawRAM || !sawFriends || !sawAI {
		t.Fatalf("missing expected caches: ram=%v friends=%v ai=%v", sawRAM, sawFriends, sawAI)
	}

	// Verify started queues report available and workers > 0 (and ai_recall_notify has capacity=nil).
	for _, q := range s1.Queue.BoundedQueues {
		if q.Status != probeAvailable {
			t.Fatalf("expected started queue %q to be available, got %+v", q.Name, q)
		}
		switch q.Name {
		case "zalobot_webhook", "ai_embeddings", "media_archiver_high", "media_archiver_normal":
			if q.Workers <= 0 {
				t.Fatalf("expected workers > 0 for %q, got %+v", q.Name, q)
			}
		case "ai_recall_notify":
			if q.Capacity != nil {
				t.Fatalf("expected ai_recall_notify capacity=nil, got %+v", q)
			}
		}
	}
	if s1.Queue.PersistedQueues.Approvals.Pending != 1 || s1.Queue.PersistedQueues.Tasks.InProgress != 1 || s1.Queue.PersistedQueues.MediaBlobs.Stored != 1 {
		t.Fatalf("unexpected persisted_queues: %+v", s1.Queue.PersistedQueues)
	}

	// Verify sync_in_flight & antiban & bot monthly quota.
	if len(s1.ConnectionStatus.ZaloAccounts.Accounts) != 1 || !s1.ConnectionStatus.ZaloAccounts.Accounts[0].SyncInFlight || s1.ConnectionStatus.ZaloAccounts.Accounts[0].SyncMode != "history" {
		t.Fatalf("unexpected zalo_accounts status: %+v", s1.ConnectionStatus.ZaloAccounts)
	}
	if s1.Quota.ZaloAntibanHourly.Status != probeAvailable || len(s1.Quota.ZaloAntibanHourly.Accounts) != 1 || s1.Quota.ZaloAntibanHourly.Accounts[0].MaxWritesPerHour <= 0 {
		t.Fatalf("unexpected zalo_antiban_hourly: %+v", s1.Quota.ZaloAntibanHourly)
	}
	if s1.Quota.ZaloBotMonthly.Status != probeAvailable || len(s1.Quota.ZaloBotMonthly.Bots) != 1 || s1.Quota.ZaloBotMonthly.Bots[0].MonthlySentCount != 42 || s1.Quota.ZaloBotMonthly.Bots[0].Limit != nil {
		t.Fatalf("unexpected zalobot_monthly: %+v", s1.Quota.ZaloBotMonthly)
	}

	// Verify realtime_ws_ping is unavailable when only SSE client is connected.
	findProbe := func(dto SystemStatusDTO, id string) LatencyProbeDTO {
		for _, p := range dto.PingLatency.Probes {
			if p.ID == id {
				return p
			}
		}
		t.Fatalf("missing probe %q", id)
		return LatencyProbeDTO{}
	}
	if dbP := findProbe(s1, "database_ping"); dbP.Status != probeAvailable || dbP.LatencyMs == nil || *dbP.LatencyMs < 0 {
		t.Fatalf("unexpected database_ping: %+v", dbP)
	}
	if wsP := findProbe(s1, "realtime_ws_ping"); wsP.Status != probeUnavailable || wsP.Reason != "no_active_ws_clients" {
		t.Fatalf("expected realtime_ws_ping no_active_ws_clients with SSE only, got %+v", wsP)
	}

	// Now connect a real WebSocket client and pump Read so coder/websocket responds to server Ping frames.
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/events"
	wsConn, wsResp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Origin": {"https://vazy.example.com"},
			"Cookie": {cookie.Name + "=" + cookie.Value},
		},
	})
	if wsResp != nil && wsResp.Body != nil {
		_ = wsResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	wsReadCtx, wsReadCancel := context.WithCancel(t.Context())
	defer wsReadCancel()
	go func() {
		for {
			if _, _, readErr := wsConn.Read(wsReadCtx); readErr != nil {
				return
			}
		}
	}()

	// Wait up to 2s for periodic 25ms WS ping to complete.
	var gotWSRTT bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, ok := srv.wsHub.LastPingRTTMs(); ok {
			gotWSRTT = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !gotWSRTT {
		_ = wsConn.Close(websocket.StatusNormalClosure, "timeout")
		t.Fatal("timed out waiting for WSHub Ping/Pong RTT")
	}

	s2 := fetchStatus()
	if wsP := findProbe(s2, "realtime_ws_ping"); wsP.Status != probeAvailable || wsP.LatencyMs == nil || *wsP.LatencyMs < 0 {
		t.Fatalf("expected realtime_ws_ping available after WS ping, got %+v", wsP)
	}

	// Close WebSocket client while SSE client remains active -> realtime_ws_ping MUST reset to unavailable!
	_ = wsConn.Close(websocket.StatusNormalClosure, "done")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, activeWS, _ := srv.wsHub.LastPingRTTMs(); activeWS == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	s3 := fetchStatus()
	if s3.ConnectionStatus.RealtimeHub.ActiveClients != 1 {
		t.Fatalf("expected SSE client still active (1), got %d", s3.ConnectionStatus.RealtimeHub.ActiveClients)
	}
	if wsP := findProbe(s3, "realtime_ws_ping"); wsP.Status != probeUnavailable || wsP.Reason != "no_active_ws_clients" || wsP.LatencyMs != nil {
		t.Fatalf("expected realtime_ws_ping reset to unavailable after WS disconnect, got %+v", wsP)
	}
}

func TestSystemStatusRedactsEmbeddedFreeTextSecrets(t *testing.T) {
	t.Parallel()

	h := newStatusTestHarness(t, true, nil, "")
	db, ts := h.db, h.ts
	cookie := setupAdminCookieForTest(t, ts)

	now := time.Now().UTC().Unix()
	acctID := uuid.NewV7().String()
	botID := uuid.NewV7().String()

	unslashedBotFixture := "bot123456:" + "SECRET_TOKEN_UNSLASHED_999"
	socks4Fixture := strings.Join([]string{"socks4://", "socks4user", ":", "socks4secretpass", "@10.9.8.7:1080"}, "")
	wssFixture := strings.Join([]string{"wss://", "wsuser", ":", "wssecretpass", "@ws.example.com/socket"}, "")
	userinfoFixture := strings.Join([]string{"https://", "only_userinfo_secret_555", "@proxy.example.com/tunnel"}, "")
	bareTokenFixture := "token=" + "bare_token_secret_999"
	bareSekFixture := "zpw_sek=" + "bare_sek_secret_888"
	barePassFixture := "password=" + "bare_pass_secret_777"
	bareAPIKeyFixture := "api_key=" + "bare_apikey_secret_666"
	bareSecretFixture := "secret=" + "bare_secret_val_444"
	bareCipherKeyFixture := `cipherKey="` + "bare_cipher_secret_333" + `"`
	mixedCaseAndMultiline := "API_KEY=MixedCaseSecret_1\nCipher_Key: \"MixedCipher_2\"\r\nZPW_SEK=MixedSek_3\nToken: MixedTok_4"
	jsonQuotedFixture := `{"api_key":"JsonApiSecret_5","zpw_enk":'JsonSingleQuote_6',"password":"JsonPassSecret_7"}`
	percentEncodedURL := strings.Join([]string{"https://", "user%40corp", ":", "p%40ss%23secret_8", "@proxy.example:8443/v1"}, "")

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, color_tag, display_name, imei, user_agent, has_proxy, status, last_error, enabled, last_connected_at, created_at, updated_at)
		VALUES (?, 'uid-leak-probe', 'Leak Probe', 'blue', 'Alice', 'imei-1', 'ua-1', 1, 'error', ?, 1, ?, ?, ?)
	`, acctID, "dial "+socks4Fixture+" and "+wssFixture+" via "+userinfoFixture+" and "+percentEncodedURL+" failed", now, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_bots (id, bot_zalo_id, label, username, mode, bound_account_id, owner_ids_json, webhook_url, monthly_sent_count, quota_month, status, last_error, enabled, created_at, updated_at)
		VALUES (?, 'bot-zalo-leak', 'Leak Bot', 'leak_bot', 'polling', ?, '["o1"]', '', 1, '2026-12', 'error', ?, 1, ?, ?)
	`, botID, acctID, "webhook failed for "+unslashedBotFixture+"\n"+jsonQuotedFixture, now, now); err != nil {
		t.Fatalf("insert zalo_bot: %v", err)
	}

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO audit_logs (id, admin_id, event_type, account_id, actor, summary, metadata_json, created_at)
		VALUES (?, 1, 'auth.probe', ?, 'admin', ?, '{}', ?)
	`, uuid.NewV7().String(), acctID, "failure "+bareTokenFixture+" "+bareSekFixture+" "+barePassFixture+" "+bareAPIKeyFixture+" "+bareSecretFixture+" "+bareCipherKeyFixture+"\n"+mixedCaseAndMultiline, now); err != nil {
		t.Fatalf("insert audit_log: %v", err)
	}

	resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/system/status", cookie, "")
	rawBytes, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status=(%d, %v): %s", resp.StatusCode, err, string(rawBytes))
	}
	body := string(rawBytes)

	for _, secret := range []string{
		"SECRET_TOKEN_UNSLASHED_999",
		"socks4secretpass",
		"wssecretpass",
		"only_userinfo_secret_555",
		"bare_token_secret_999",
		"bare_sek_secret_888",
		"bare_pass_secret_777",
		"bare_apikey_secret_666",
		"bare_secret_val_444",
		"bare_cipher_secret_333",
		"MixedCaseSecret_1",
		"MixedCipher_2",
		"MixedSek_3",
		"MixedTok_4",
		"JsonApiSecret_5",
		"JsonSingleQuote_6",
		"JsonPassSecret_7",
		"p%40ss%23secret_8",
	} {
		if strings.Contains(body, secret) {
			t.Errorf("status payload leaked unredacted secret %q in free-text field", secret)
		}
	}
}

func TestSystemStatusConcurrentReadsDuringStateMutations(t *testing.T) {
	t.Parallel()

	h := newStatusTestHarness(t, true, nil, "")
	srv, ts := h.srv, h.ts
	srv.wsHub.pingPeriod = 20 * time.Millisecond
	srv.wsHub.pingTimeout = time.Second
	cookie := setupAdminCookieForTest(t, ts)

	zaloMgr := srv.zaloMgr.(*zalo.Manager)
	if err := zaloMgr.Start(t.Context()); err != nil {
		t.Fatalf("zaloMgr.Start: %v", err)
	}
	defer func() { _ = zaloMgr.Stop(context.Background()) }()

	if err := srv.botMgr.Start(t.Context()); err != nil {
		t.Fatalf("botMgr.Start: %v", err)
	}
	defer func() { _ = srv.botMgr.Stop(context.Background()) }()

	srv.agent.Start(t.Context())
	defer srv.agent.Stop(false)

	srv.mediaArchiver.Start(t.Context())
	defer func() { _ = srv.mediaArchiver.Stop(context.Background()) }()

	// Connect a live WebSocket client so Ping/Pong RTT updates concurrently.
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/events"
	wsConn, wsResp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Origin": {"https://vazy.example.com"},
			"Cookie": {cookie.Name + "=" + cookie.Value},
		},
	})
	if wsResp != nil && wsResp.Body != nil {
		_ = wsResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	wsCtx, wsCancel := context.WithCancel(t.Context())
	defer func() {
		wsCancel()
		_ = wsConn.Close(websocket.StatusNormalClosure, "done")
	}()
	go func() {
		for {
			if _, _, rErr := wsConn.Read(wsCtx); rErr != nil {
				return
			}
		}
	}()

	// Verify HEAD with gzip returns 200 without errors.
	headReq, _ := http.NewRequestWithContext(t.Context(), http.MethodHead, ts.URL+"/api/v1/system/status", nil)
	headReq.AddCookie(cookie)
	headReq.Header.Set("Accept-Encoding", "gzip")
	headResp, err := ts.Client().Do(headReq)
	if err != nil {
		t.Fatalf("HEAD /api/v1/system/status: %v", err)
	}
	headBody, _ := io.ReadAll(headResp.Body)
	_ = headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK || len(headBody) != 0 {
		t.Fatalf("HEAD status=%d bodyLen=%d, want 200 and empty body", headResp.StatusCode, len(headBody))
	}

	var wg sync.WaitGroup
	// Concurrent state mutators
	wg.Go(func() {
		for i := range 30 {
			srv.wsHub.Broadcast(ai.RealtimeEvent{
				Type:    "zalo.concurrent_test",
				Payload: map[string]any{"i": i},
			})
			srv.mediaCache.set(fmt.Sprintf("k-%d", i), []byte("payload"), "image/png", time.Now())
			_, _ = srv.mediaCache.get(fmt.Sprintf("k-%d", i), time.Now())
			srv.syncMu.Lock()
			if i%2 == 0 {
				srv.syncInFlight["acc-race"] = "history"
			} else {
				delete(srv.syncInFlight, "acc-race")
			}
			srv.syncMu.Unlock()
		}
	})

	// Concurrent status readers
	errs := make(chan error, 12)
	for range 12 {
		wg.Go(func() {
			for range 3 {
				req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/system/status", nil)
				req.AddCookie(cookie)
				resp, rErr := ts.Client().Do(req)
				if rErr != nil {
					errs <- rErr
					return
				}
				var dto SystemStatusDTO
				decErr := json.UnmarshalRead(resp.Body, &dto)
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					errs <- fmt.Errorf("unexpected status %d", resp.StatusCode)
					return
				}
				if decErr != nil {
					errs <- decErr
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for rErr := range errs {
		t.Fatalf("concurrent status read failed: %v", rErr)
	}
}

func TestSystemStatusSurfacesDatabaseQueryErrors(t *testing.T) {
	t.Parallel()

	h := newStatusTestHarness(t, false, nil, "")
	db, ts := h.db, h.ts
	cookie := setupAdminCookieForTest(t, ts)

	// Drop non-auth tables after session creation to simulate SQLite query failures while keeping auth valid.
	for _, stmt := range []string{
		`DROP TABLE approval_queue`,
		`DROP TABLE message_vector_index`,
		`DROP TABLE message_media`,
		`DROP TABLE message_fts_index`,
		`DROP TABLE messages`,
	} {
		if _, err := db.SQL().ExecContext(t.Context(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/system/status", cookie, "")
	var dto SystemStatusDTO
	err := json.UnmarshalRead(resp.Body, &dto)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status=(%d, %v)", resp.StatusCode, err)
	}

	if dto.Queue.Status != probeError || dto.Queue.Reason != reasonDatabaseQueryFailed {
		t.Fatalf("expected queue error status when approval_queue query fails, got %+v", dto.Queue)
	}
	if dto.ConnectionStatus.Database.Status != probeError || dto.ConnectionStatus.Database.Reason != reasonDatabaseQueryFailed {
		t.Fatalf("expected database connection error status when messages query fails, got %+v", dto.ConnectionStatus.Database)
	}
	if dto.TokenMetrics.VectorIndex.Status != probeError || dto.TokenMetrics.VectorIndex.Reason != reasonDatabaseQueryFailed {
		t.Fatalf("expected vector_index error status when message_vector_index query fails, got %+v", dto.TokenMetrics.VectorIndex)
	}
}
