package acceptance_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/mediaarchive"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/server"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

type recordedBotCall struct {
	Method string
	Body   string
}

type spyGovernanceZaloMgr struct {
	zalo.AccountManager
	mu          sync.Mutex
	sent        []stubSentMsg
	seenCalls   atomic.Int64
	typingCalls atomic.Int64
	noteCalls   atomic.Int64
	stealth     zalo.ChatStealthPolicy
}

func (m *spyGovernanceZaloMgr) SendText(_ context.Context, accountID string, req zalo.SendTextRequest) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, stubSentMsg{AccountID: accountID, Req: req})
	return "zmsg-" + uuid.NewV7().String(), nil
}

func (m *spyGovernanceZaloMgr) SentCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func (m *spyGovernanceZaloMgr) SendSeenBatch(context.Context, string, string, string, []zalo.ReceiptMessage) error {
	m.seenCalls.Add(1)
	return nil
}

func (m *spyGovernanceZaloMgr) SendTyping(context.Context, string, string, string) error {
	m.typingCalls.Add(1)
	return nil
}

func (m *spyGovernanceZaloMgr) CreateNote(context.Context, string, string, string, bool) (string, error) {
	m.noteCalls.Add(1)
	return "note-pin-" + uuid.NewV7().String(), nil
}

func (m *spyGovernanceZaloMgr) CreateReminderWithOptions(_ context.Context, _ string, _ zalo.CreateReminderRequest) (string, error) {
	return "rem-" + uuid.NewV7().String(), nil
}

func (m *spyGovernanceZaloMgr) GetBoardList(context.Context, string, string) ([]zalo.BoardItem, error) {
	return nil, nil
}

func (m *spyGovernanceZaloMgr) GetFriendBoardList(context.Context, string, string) ([]zalo.BoardItem, error) {
	return nil, nil
}

func (m *spyGovernanceZaloMgr) GetReminders(context.Context, string, string, string) ([]zalo.ReminderInfo, error) {
	return nil, nil
}

func (m *spyGovernanceZaloMgr) ListGroupPins(context.Context, string, string) ([]zalo.BoardItem, error) {
	return nil, nil
}

func (m *spyGovernanceZaloMgr) UnpinGroupMessage(context.Context, string, string, string) error {
	return nil
}

func (m *spyGovernanceZaloMgr) CreateFriendPin(context.Context, string, zalo.FriendPinInput) (string, error) {
	return "fpin-" + uuid.NewV7().String(), nil
}

func (m *spyGovernanceZaloMgr) UnpinFriendMessages(context.Context, string, string, []string) error {
	return nil
}

func (m *spyGovernanceZaloMgr) SetChatStealthPolicy(p zalo.ChatStealthPolicy) {
	m.mu.Lock()
	m.stealth = p
	m.mu.Unlock()
}

func (m *spyGovernanceZaloMgr) StealthPolicy() zalo.ChatStealthPolicy {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stealth
}

func (m *spyGovernanceZaloMgr) FlushMetadataCaches() {}

type governanceHarness struct {
	dataDir    string
	masterKey  []byte
	db         *storage.DB
	vault      *storage.Vault
	mediaVault *mediavault.Vault
	storageSvc *storage.StorageService
	caches     storage.CacheRegistry
	archiver   *mediaarchive.Archiver
	zaloMgr    *spyGovernanceZaloMgr
	botMgr     *zalobot.BotManager
	policyEng  *policy.Engine
	tasks      *task.Service
	approvals  *approval.Queue
	registry   *ai.Registry
	agent      *ai.Agent
	srv        *server.Server
	httpSrv    *httptest.Server

	botMu    sync.Mutex
	botCalls []recordedBotCall
	botCh    chan recordedBotCall
}

func newGovernanceAcceptanceHarness(t *testing.T, fetcher *netguard.Fetcher) *governanceHarness {
	t.Helper()

	dataDir := t.TempDir()
	db, err := storage.Open(t.Context(), filepath.Join(dataDir, "vazy_gov.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 77)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}

	localBackend, err := mediavault.NewLocalBackend(dataDir)
	if err != nil {
		t.Fatalf("mediavault.NewLocalBackend: %v", err)
	}
	t.Cleanup(func() { _ = localBackend.Close() })

	mediaVault, err := mediavault.NewVault(masterKey, localBackend, localBackend.TempDir())
	if err != nil {
		t.Fatalf("mediavault.NewVault: %v", err)
	}

	cacheRegistry := storage.NewCacheRegistry()
	logger := slog.New(slog.DiscardHandler)
	wsHub := server.NewWSHub(logger)

	h := &governanceHarness{
		dataDir:    dataDir,
		masterKey:  masterKey,
		db:         db,
		vault:      vault,
		mediaVault: mediaVault,
		caches:     cacheRegistry,
		botCh:      make(chan recordedBotCall, 64),
	}

	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		method := parts[1]
		rawBody, _ := io.ReadAll(r.Body)
		call := recordedBotCall{Method: method, Body: string(rawBody)}
		if method != "getMe" && method != "setWebhook" && method != "deleteWebhook" {
			h.botMu.Lock()
			h.botCalls = append(h.botCalls, call)
			h.botMu.Unlock()
			select {
			case h.botCh <- call:
			default:
			}
		}
		var result any
		switch method {
		case "getMe":
			result = zalobot.BotInfo{ID: "bot-gov-1", AccountName: "VazyGovBot", AccountType: "BOT"}
		case "setWebhook", "deleteWebhook", "sendChatAction":
			result = true
		case "sendMessage":
			result = zalobot.Message{MessageID: "botmsg-" + uuid.NewV7().String()}
		default:
			result = map[string]any{}
		}
		b, _ := json.Marshal(map[string]any{"ok": true, "result": result})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	}))
	t.Cleanup(botAPI.Close)

	storageSvc, err := storage.NewStorageService(db, storage.StorageServiceOptions{
		Backend: localBackend,
		Caches:  cacheRegistry,
		Logger:  logger,
		OnEvent: func(eventType string, payload map[string]any) {
			wsHub.Broadcast(ai.RealtimeEvent{
				Type:      eventType,
				Timestamp: time.Now().UTC().UnixMilli(),
				Payload:   payload,
			})
		},
		OnSettingsChanged: func(st storage.StorageSettings) {
			if h.archiver != nil {
				h.archiver.Configure(st)
			}
			if h.srv != nil {
				h.srv.ApplyStorageSettings(st)
			}
		},
	})
	if err != nil {
		t.Fatalf("storage.NewStorageService: %v", err)
	}
	h.storageSvc = storageSvc

	archiver, err := mediaarchive.New(mediaarchive.Options{
		DB:             db,
		Vault:          mediaVault,
		StorageService: storageSvc,
		Fetcher:        fetcher,
		Logger:         logger,
	})
	if err != nil {
		t.Fatalf("mediaarchive.New: %v", err)
	}
	h.archiver = archiver

	authSvc, err := auth.NewService(t.Context(), db, auth.Options{RequireSetupCode: false})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	zaloMgr := &spyGovernanceZaloMgr{}
	h.zaloMgr = zaloMgr

	botClient := zalobot.NewClient(botAPI.URL, botAPI.Client())
	botMgr, err := zalobot.NewManager(db, vault, botClient, "https://vazy.example.com", logger)
	if err != nil {
		t.Fatalf("zalobot.NewManager: %v", err)
	}
	h.botMgr = botMgr

	policyEng, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	h.policyEng = policyEng

	taskSvc, err := task.NewService(db, zaloMgr, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	h.tasks = taskSvc

	appQ, err := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	h.approvals = appQ

	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	h.registry = reg

	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, zaloMgr, botMgr, nil, logger, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}
	h.agent = agent

	cfg := config.Config{
		ListenAddr:     "127.0.0.1:8080",
		DataDir:        dataDir,
		MasterKey:      masterKey,
		AllowedOrigins: []string{"https://vazy.example.com", "http://127.0.0.1:8080"},
		Timezone:       "Asia/Ho_Chi_Minh",
	}

	srv, err := server.New(server.Dependencies{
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
		Logger:         logger,
		Fetcher:        fetcher,
		MediaVault:     mediaVault,
		MediaArchiver:  archiver,
		StorageService: storageSvc,
		CacheRegistry:  cacheRegistry,
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	h.srv = srv
	t.Cleanup(srv.Close)

	agent.RegisterBotRoutes(botMgr, ai.BotRouteDeps{
		Storage:                storageSvc,
		InvalidateChatSettings: srv.InvalidateChatSettingsCache,
	})

	if err := botMgr.Start(t.Context()); err != nil {
		t.Fatalf("botMgr.Start: %v", err)
	}
	t.Cleanup(func() { _ = botMgr.Stop(context.Background()) })

	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)
	h.httpSrv = httpSrv
	return h
}

func setupAdminCookie(t *testing.T, h *governanceHarness) *http.Cookie {
	t.Helper()
	resp := doJSONReq(t, h.httpSrv.Client(), http.MethodPost, h.httpSrv.URL+"/api/v1/setup/admin",
		`{"username":"owner","password":"VeryStrongPassword123!","display_name":"Owner","preferred_locale":"en"}`, nil, nil)
	if resp.StatusCode != http.StatusCreated || len(resp.Cookies) == 0 {
		t.Fatalf("setup admin failed: status=%d body=%s", resp.StatusCode, resp.Body)
	}
	return resp.Cookies[0]
}

func seedZaloAccount(t *testing.T, h *governanceHarness, label, zaloUID string) string {
	t.Helper()
	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'ua-gov', 'connected', ?, ?)
	`, acctID, zaloUID, label, "imei-"+acctID, now, now); err != nil {
		t.Fatalf("seed zalo_account %s: %v", label, err)
	}
	return acctID
}

func seedEncryptedMediaBlob(
	t *testing.T,
	h *governanceHarness,
	accountID, originURL, kind, mimeType string,
	plaintext []byte,
	pinnedRecall bool,
	createdAtSec int64,
) (blobID string, storageKey string) {
	t.Helper()
	sealed, err := h.mediaVault.SealStream(t.Context(), accountID, bytes.NewReader(plaintext))
	if err != nil {
		t.Fatalf("SealStream: %v", err)
	}
	blobID = uuid.NewV7().String()
	urlHash := fmt.Sprintf("hash-%s-%s", kind, blobID)
	pinInt := 0
	if pinnedRecall {
		pinInt = 1
	}
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type,
			byte_size, storage_backend, storage_key, enc_key_version, status,
			pinned_recall, created_at, last_accessed_at, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'local', ?, 1, 'stored', ?, ?, ?, 0)
	`, blobID, accountID, sealed.SHA256, urlHash, originURL, kind, mimeType, sealed.PlaintextSize, sealed.StorageKey, pinInt, createdAtSec, createdAtSec); err != nil {
		t.Fatalf("insert media_blobs: %v", err)
	}
	return blobID, sealed.StorageKey
}

func TestStorageAndCleanupHTTPAPILifecycle(t *testing.T) {
	t.Parallel()

	h := newGovernanceAcceptanceHarness(t, nil)
	client := h.httpSrv.Client()
	cookie := setupAdminCookie(t, h)

	// 1. Authenticated admin reads defaults.
	getResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/settings/storage", "", cookie, nil)
	if getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/settings/storage status=%d body=%s", getResp.StatusCode, getResp.Body)
	}
	var initPayload struct {
		Settings   storage.StorageSettings    `json:"settings"`
		Stats      storage.StorageStats       `json:"stats"`
		AntiRecall storage.AntiRecallSettings `json:"anti_recall"`
	}
	if err := json.Unmarshal(getResp.Body, &initPayload); err != nil {
		t.Fatalf("unmarshal initial storage settings: %v", err)
	}
	st := initPayload.Settings
	if st.MediaArchiveMode != storage.ArchiveModeRecallWindow ||
		st.RAMCacheMaxMB != 48 ||
		st.RAMCacheTTLMinutes != 15 ||
		st.MediaQuotaMB != 2048 ||
		st.MaxImageMB != 15 ||
		st.MaxVoiceMB != 16 ||
		st.MaxVideoMB != 50 ||
		st.MaxFileMB != 25 ||
		!st.ProtectRecalledMedia ||
		!st.ProtectPinnedMedia {
		t.Fatalf("unexpected default storage settings: %+v", st)
	}

	// 2. Invalid bounds rejected with HTTP 400.
	invalidPayloads := []string{
		`{"ram_cache_max_mb":9999}`,
		`{"evict_low_watermark_pct":85,"evict_high_watermark_pct":85}`,
		`{"evict_low_watermark_pct":90,"evict_high_watermark_pct":80}`,
	}
	for _, body := range invalidPayloads {
		badResp := doJSONReq(t, client, http.MethodPut, h.httpSrv.URL+"/api/v1/settings/storage", body, cookie, nil)
		if badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("PUT invalid payload %s status=%d, want 400 (body=%s)", body, badResp.StatusCode, badResp.Body)
		}
	}

	// 3. Valid PUT persists and immediately updates settings & live RAM cache ceiling.
	putResp := doJSONReq(t, client, http.MethodPut, h.httpSrv.URL+"/api/v1/settings/storage",
		`{"ram_cache_max_mb":64,"ram_cache_ttl_minutes":30,"media_quota_mb":4096,"anti_recall":{"notify_via_bot":true}}`,
		cookie, nil)
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT valid storage settings status=%d body=%s", putResp.StatusCode, putResp.Body)
	}
	var updatedPayload struct {
		Settings   storage.StorageSettings    `json:"settings"`
		Stats      storage.StorageStats       `json:"stats"`
		AntiRecall storage.AntiRecallSettings `json:"anti_recall"`
	}
	if err := json.Unmarshal(putResp.Body, &updatedPayload); err != nil {
		t.Fatalf("unmarshal updated settings: %v", err)
	}
	if updatedPayload.Settings.RAMCacheMaxMB != 64 ||
		updatedPayload.Settings.RAMCacheTTLMinutes != 30 ||
		updatedPayload.Settings.MediaQuotaMB != 4096 ||
		updatedPayload.Stats.RAMCache.MaxBytes != 64<<20 ||
		!updatedPayload.AntiRecall.NotifyViaBot {
		t.Fatalf("unexpected updated settings/stats: %+v", updatedPayload)
	}

	getAfterPut := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/settings/storage", "", cookie, nil)
	if getAfterPut.StatusCode != http.StatusOK {
		t.Fatalf("GET after PUT status=%d", getAfterPut.StatusCode)
	}
	var persistedPayload struct {
		Settings storage.StorageSettings `json:"settings"`
	}
	if err := json.Unmarshal(getAfterPut.Body, &persistedPayload); err != nil {
		t.Fatalf("unmarshal persisted settings: %v", err)
	}
	if persistedPayload.Settings.RAMCacheMaxMB != 64 || persistedPayload.Settings.MediaQuotaMB != 4096 {
		t.Fatalf("settings not persisted: %+v", persistedPayload.Settings)
	}

	// 4. Seed unprotected old blob, recalled protected blob (pinned_recall=1), and pinned-message blob (is_pinned=1) + old audit log.
	acctID := seedZaloAccount(t, h, "GovAcct", "self-gov")
	oldSec := time.Now().UTC().Add(-40 * 24 * time.Hour).Unix()
	oldMs := oldSec * 1000

	unprotectedBytes := bytes.Repeat([]byte("UNPROTECTED-IMG-"), 128) // 2048 bytes
	recalledBytes := bytes.Repeat([]byte("RECALLED-IMG-"), 100)       // 1300 bytes
	pinnedBytes := bytes.Repeat([]byte("PINNED-IMG-"), 110)           // 1210 bytes

	unprotectedBlobID, unprotectedKey := seedEncryptedMediaBlob(t, h, acctID, "https://cdn.zadn.vn/old.jpg", "image", "image/jpeg", unprotectedBytes, false, oldSec)
	recalledBlobID, recalledKey := seedEncryptedMediaBlob(t, h, acctID, "https://cdn.zadn.vn/recalled.jpg", "image", "image/jpeg", recalledBytes, true, oldSec)
	pinnedBlobID, pinnedKey := seedEncryptedMediaBlob(t, h, acctID, "https://cdn.zadn.vn/pinned.jpg", "image", "image/jpeg", pinnedBytes, false, oldSec)

	msgUnprotected := uuid.NewV7().String()
	msgRecalled := uuid.NewV7().String()
	msgPinned := uuid.NewV7().String()
	_, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, is_self, is_recalled, recall_preserved, is_pinned, sent_at, created_at)
		VALUES
			(?, ?, 't-gov', 'zm-old', 'u-1', 'Alice', 'chat.photo', '', 0, 0, 0, 0, ?, ?),
			(?, ?, 't-gov', 'zm-rec', 'u-1', 'Alice', 'chat.photo', '', 0, 1, 1, 0, ?, ?),
			(?, ?, 't-gov', 'zm-pin', 'u-1', 'Alice', 'chat.photo', '', 0, 0, 0, 1, ?, ?)
	`, msgUnprotected, acctID, oldMs, oldSec, msgRecalled, acctID, oldMs, oldSec, msgPinned, acctID, oldMs, oldSec)
	if err != nil {
		t.Fatalf("seed messages: %v", err)
	}
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES (?, ?, 0, 'primary', ?), (?, ?, 0, 'primary', ?), (?, ?, 0, 'primary', ?)
	`, msgUnprotected, acctID, unprotectedBlobID, msgRecalled, acctID, recalledBlobID, msgPinned, acctID, pinnedBlobID); err != nil {
		t.Fatalf("seed message_media: %v", err)
	}
	oldAuditID := uuid.NewV7().String()
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO audit_logs (id, event_type, account_id, actor, summary, metadata_json, created_at)
		VALUES (?, 'test.old_audit', ?, 'system', 'aged audit entry', '{}', ?)
	`, oldAuditID, acctID, time.Now().UTC().Add(-120*24*time.Hour).Unix()); err != nil {
		t.Fatalf("seed old audit log: %v", err)
	}

	// 5. Dry-run cleanup returns accurate counts/bytes without mutating seeded blobs or logs.
	dryResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/settings/storage/cleanup",
		`{"categories":["images","system_logs"],"older_than_days":7,"dry_run":true}`, cookie, nil)
	if dryResp.StatusCode != http.StatusOK {
		t.Fatalf("POST dry_run cleanup status=%d body=%s", dryResp.StatusCode, dryResp.Body)
	}
	var dryOut struct {
		Result storage.CleanupResult `json:"result"`
		Stats  storage.StorageStats  `json:"stats"`
	}
	if err := json.Unmarshal(dryResp.Body, &dryOut); err != nil {
		t.Fatalf("unmarshal dry_run cleanup: %v", err)
	}
	if !dryOut.Result.DryRun ||
		dryOut.Result.FilesToRemove != 1 ||
		dryOut.Result.BytesToFree != int64(len(unprotectedBytes)) ||
		dryOut.Result.RowsToRemove != 2 || // 1 unprotected image blob + 1 old audit log
		len(dryOut.Stats.RecentRuns) != 0 {
		t.Fatalf("unexpected dry_run result: %+v (recent_runs=%d)", dryOut.Result, len(dryOut.Stats.RecentRuns))
	}

	// Confirm zero mutations after dry_run=true.
	for _, key := range []string{unprotectedKey, recalledKey, pinnedKey} {
		diskPath := filepath.Join(h.dataDir, "media", filepath.FromSlash(key))
		if _, err := os.Stat(diskPath); err != nil {
			t.Fatalf("expected %s to remain on disk after dry_run: %v", diskPath, err)
		}
	}
	var auditStillThere int
	if err := h.db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_logs WHERE id = ?`, oldAuditID).Scan(&auditStillThere); err != nil || auditStillThere != 1 {
		t.Fatalf("expected old audit log preserved after dry_run, got (%d, %v)", auditStillThere, err)
	}

	// 6. Live cleanup (dry_run=false) evicts ONLY unprotected old blob + old log, preserving recalled & pinned blobs.
	liveResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/settings/storage/cleanup",
		`{"categories":["images","system_logs"],"older_than_days":7,"dry_run":false}`, cookie, nil)
	if liveResp.StatusCode != http.StatusOK {
		t.Fatalf("POST live cleanup status=%d body=%s", liveResp.StatusCode, liveResp.Body)
	}
	var liveOut struct {
		Result storage.CleanupResult `json:"result"`
		Stats  storage.StorageStats  `json:"stats"`
	}
	if err := json.Unmarshal(liveResp.Body, &liveOut); err != nil {
		t.Fatalf("unmarshal live cleanup: %v", err)
	}
	if liveOut.Result.DryRun ||
		liveOut.Result.FilesRemoved != 1 ||
		liveOut.Result.BytesFreed != int64(len(unprotectedBytes)) ||
		liveOut.Result.RowsRemoved != 2 ||
		len(liveOut.Stats.RecentRuns) != 1 {
		t.Fatalf("unexpected live cleanup result: %+v (recent_runs=%d)", liveOut.Result, len(liveOut.Stats.RecentRuns))
	}

	if _, err := os.Stat(filepath.Join(h.dataDir, "media", filepath.FromSlash(unprotectedKey))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected unprotected blob %s removed from disk, err=%v", unprotectedKey, err)
	}
	for _, preserved := range []struct {
		id  string
		key string
	}{
		{recalledBlobID, recalledKey},
		{pinnedBlobID, pinnedKey},
	} {
		diskPath := filepath.Join(h.dataDir, "media", filepath.FromSlash(preserved.key))
		if _, err := os.Stat(diskPath); err != nil {
			t.Fatalf("expected protected blob %s on disk: %v", preserved.key, err)
		}
		var stStr string
		if err := h.db.SQL().QueryRowContext(t.Context(), `SELECT status FROM media_blobs WHERE id = ?`, preserved.id).Scan(&stStr); err != nil || stStr != "stored" {
			t.Fatalf("expected protected blob %s status='stored', got (%q, %v)", preserved.id, stStr, err)
		}
	}
	var unprotectedStatus string
	if err := h.db.SQL().QueryRowContext(t.Context(), `SELECT status FROM media_blobs WHERE id = ?`, unprotectedBlobID).Scan(&unprotectedStatus); err != nil || unprotectedStatus != "evicted" {
		t.Fatalf("expected unprotected blob status='evicted', got (%q, %v)", unprotectedStatus, err)
	}
}

func TestArchiveFirstMediaProxyRangeAndCrossAccountIsolation(t *testing.T) {
	t.Parallel()

	// Configure a Fetcher that counts and rejects any upstream network call.
	var upstreamDials atomic.Int64
	blockedFetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		LookupIP: func(_ context.Context, _ string, _ string) ([]netip.Addr, error) {
			upstreamDials.Add(1)
			return nil, errors.New("upstream CDN must not be contacted for archived blobs")
		},
		DialAddr: func(_ context.Context, _, _ string) (net.Conn, error) {
			upstreamDials.Add(1)
			return nil, errors.New("upstream CDN dial forbidden")
		},
	})

	h := newGovernanceAcceptanceHarness(t, blockedFetcher)
	client := h.httpSrv.Client()
	cookie := setupAdminCookie(t, h)

	acctA := seedZaloAccount(t, h, "Account A", "uid-a")
	acctB := seedZaloAccount(t, h, "Account B", "uid-b")

	// Multi-chunk plaintext (> 64 KiB) to test seekable chunked AEAD across chunk boundaries.
	videoData := make([]byte, 100*1024+321)
	for i := range videoData {
		videoData[i] = byte((i*31 + 7) & 0xff)
	}
	originVideoURL := "https://cdn.zadn.vn/video/recalled-clip.mp4"
	blobID, _ := seedEncryptedMediaBlob(t, h, acctA, originVideoURL, "video", "video/mp4", videoData, true, time.Now().UTC().Unix())

	attsJSON, err := json.Marshal([]map[string]any{{
		"kind":      "video",
		"url":       originVideoURL,
		"mime_type": "video/mp4",
		"file_name": "recalled-clip.mp4",
		"file_size": len(videoData),
	}})
	if err != nil {
		t.Fatalf("marshal attachments: %v", err)
	}

	nowMs := time.Now().UTC().UnixMilli()
	msgID := uuid.NewV7().String()
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (
			id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
			msg_type, content_text, attachments_json, is_self, is_recalled, recalled_at,
			recalled_by, recall_preserved, sent_at, created_at
		) VALUES (?, ?, 't-video', 'zm-vid-1', 'cm-vid-1', 'u-partner', 'Partner', 'chat.video.msg', '', ?, 0, 1, ?, 'u-partner', 1, ?, ?)
	`, msgID, acctA, string(attsJSON), nowMs, nowMs-5000, nowMs/1000); err != nil {
		t.Fatalf("seed recalled video message: %v", err)
	}
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES (?, ?, 0, 'primary', ?)
	`, msgID, acctA, blobID); err != nil {
		t.Fatalf("seed message_media: %v", err)
	}

	// 1. Verify /api/v1/inbox/recalled returns recalled message with archive_status="stored" and signed proxy URL with bid.
	recResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/inbox/recalled?account_id="+acctA, "", cookie, nil)
	if recResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/inbox/recalled status=%d body=%s", recResp.StatusCode, recResp.Body)
	}
	var recPayload struct {
		Messages []struct {
			ID              string `json:"id"`
			IsRecalled      bool   `json:"is_recalled"`
			RecallPreserved bool   `json:"recall_preserved"`
			Attachments     []struct {
				Kind          string `json:"kind"`
				URL           string `json:"url"`
				ArchiveStatus string `json:"archive_status"`
			} `json:"attachments"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(recResp.Body, &recPayload); err != nil {
		t.Fatalf("unmarshal recalled messages: %v", err)
	}
	if len(recPayload.Messages) != 1 || !recPayload.Messages[0].IsRecalled || !recPayload.Messages[0].RecallPreserved {
		t.Fatalf("unexpected recalled messages DTO: %+v", recPayload.Messages)
	}
	if len(recPayload.Messages[0].Attachments) != 1 || recPayload.Messages[0].Attachments[0].ArchiveStatus != "stored" {
		t.Fatalf("expected archive_status='stored', got %+v", recPayload.Messages[0].Attachments)
	}
	proxyURL := recPayload.Messages[0].Attachments[0].URL
	if !strings.HasPrefix(proxyURL, "/api/v1/zalo/accounts/"+acctA+"/media/proxy?token=") {
		t.Fatalf("unexpected proxy URL: %q", proxyURL)
	}
	parsedProxy, err := url.Parse(proxyURL)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	token := parsedProxy.Query().Get("token")
	if token == "" {
		t.Fatal("missing token query parameter")
	}
	payloadPart, _, hasDot := strings.Cut(token, ".")
	if !hasDot {
		t.Fatalf("expected HMAC-signed token payload.sig, got %q", token)
	}
	decodedClaims, err := base64.RawURLEncoding.DecodeString(payloadPart)
	if err != nil {
		t.Fatalf("decode proxy token claims: %v", err)
	}
	var tokenClaims server.MediaProxyPayload
	if err := json.Unmarshal(decodedClaims, &tokenClaims); err != nil {
		t.Fatalf("unmarshal proxy token claims: %v", err)
	}
	if tokenClaims.BlobID != blobID {
		t.Fatalf("expected token bid=%q, got %q", blobID, tokenClaims.BlobID)
	}

	// 2. Full 200 OK fetch from archive without touching upstream CDN.
	fullResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+proxyURL, "", cookie, nil)
	if fullResp.StatusCode != http.StatusOK {
		t.Fatalf("GET full archived video status=%d body=%s", fullResp.StatusCode, fullResp.Body)
	}
	if fullResp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("expected Accept-Ranges: bytes, got %q", fullResp.Header.Get("Accept-Ranges"))
	}
	if !bytes.Equal(fullResp.Body, videoData) {
		t.Fatalf("decrypted full body mismatch: len=%d want=%d", len(fullResp.Body), len(videoData))
	}

	// 3. HTTP 206 Partial Content: bytes=0-99 AND cross-chunk range bytes=65500-65699.
	rangeResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+proxyURL, "", cookie, map[string]string{
		"Range": "bytes=0-99",
	})
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("GET Range bytes=0-99 status=%d, want 206 (body=%s)", rangeResp.StatusCode, rangeResp.Body)
	}
	wantCR := fmt.Sprintf("bytes 0-99/%d", len(videoData))
	if gotCR := rangeResp.Header.Get("Content-Range"); gotCR != wantCR {
		t.Fatalf("Content-Range = %q, want %q", gotCR, wantCR)
	}
	if rangeResp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("expected Accept-Ranges: bytes on 206, got %q", rangeResp.Header.Get("Accept-Ranges"))
	}
	if !bytes.Equal(rangeResp.Body, videoData[:100]) {
		t.Fatalf("Range bytes=0-99 body mismatch (len=%d)", len(rangeResp.Body))
	}

	crossChunkResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+proxyURL, "", cookie, map[string]string{
		"Range": "bytes=65500-65699",
	})
	if crossChunkResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("GET cross-chunk Range status=%d, want 206", crossChunkResp.StatusCode)
	}
	wantCrossCR := fmt.Sprintf("bytes 65500-65699/%d", len(videoData))
	if gotCR := crossChunkResp.Header.Get("Content-Range"); gotCR != wantCrossCR {
		t.Fatalf("cross-chunk Content-Range = %q, want %q", gotCR, wantCrossCR)
	}
	if !bytes.Equal(crossChunkResp.Body, videoData[65500:65700]) {
		t.Fatal("cross-chunk Range body mismatch")
	}

	if gotDials := upstreamDials.Load(); gotDials != 0 {
		t.Fatalf("expected 0 upstream CDN calls for archived blob, got %d", gotDials)
	}

	// 4. Cross-account isolation:
	// 4a) Replaying acctA's signed token on acctB's media proxy route returns 403 Forbidden.
	crossAcctURL := h.httpSrv.URL + "/api/v1/zalo/accounts/" + acctB + "/media/proxy?token=" + url.QueryEscape(token)
	crossResp := doJSONReq(t, client, http.MethodGet, crossAcctURL, "", cookie, nil)
	if crossResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when replaying acctA token on acctB route, got %d body=%s", crossResp.StatusCode, crossResp.Body)
	}

	// 4b) Even a validly signed token for acctB referencing acctA's BlobID cannot read acctA's .vzb blob.
	signer, err := server.NewMediaProxySigner(h.masterKey)
	if err != nil {
		t.Fatalf("NewMediaProxySigner: %v", err)
	}
	acctBWithAcctABlobURL := signer.SignURLWithOptions(acctB, originVideoURL, blobID, "", false, 0)
	forgedResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+acctBWithAcctABlobURL, "", cookie, nil)
	if forgedResp.StatusCode == http.StatusOK || forgedResp.StatusCode == http.StatusPartialContent || bytes.Contains(forgedResp.Body, videoData[:32]) {
		t.Fatalf("cross-account blob isolation breached: status=%d len=%d", forgedResp.StatusCode, len(forgedResp.Body))
	}
}

func TestZaloBotWebhookRouterAndZeroTrustGate(t *testing.T) {
	t.Parallel()

	// Part A (synctest): prove unauthorized from.id updates are rejected BEFORE reaching Router (0 handler invocations, audit logged).
	synctest.Test(t, func(t *testing.T) {
		db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "bot_zt.db"))
		if err != nil {
			t.Fatalf("storage.Open: %v", err)
		}
		defer func() { _ = db.Close() }()

		masterKey := bytes.Repeat([]byte{0x3a}, 32)
		vault, err := storage.NewVault(db, masterKey)
		if err != nil {
			t.Fatalf("NewVault: %v", err)
		}

		var outboundBotCalls atomic.Int32
		apiClient := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/getMe"):
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{"id":"bot-zt-1","account_name":"ZTBot","account_type":"BOT"}}`)),
						Header:     make(http.Header),
					}, nil
				case strings.HasSuffix(r.URL.Path, "/setWebhook"), strings.HasSuffix(r.URL.Path, "/deleteWebhook"):
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
						Header:     make(http.Header),
					}, nil
				default:
					outboundBotCalls.Add(1)
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":"out-1"}}`)),
						Header:     make(http.Header),
					}, nil
				}
			}),
		}

		botMgr, err := zalobot.NewManager(db, vault, zalobot.NewClient("https://bot-api.zaloplatforms.com", apiClient), "https://vazy.example.com", nil)
		if err != nil {
			t.Fatalf("zalobot.NewManager: %v", err)
		}
		if err := botMgr.Start(t.Context()); err != nil {
			t.Fatalf("botMgr.Start: %v", err)
		}
		defer func() { _ = botMgr.Stop(context.Background()) }()

		var routerInvocations atomic.Int32
		router := zalobot.NewRouter()
		for _, cmd := range []string{"storage", "cleanup", "stealth"} {
			router.RegisterCommand(zalobot.CommandSpec{
				Name: cmd,
				Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
					routerInvocations.Add(1)
					return c.ReplyText(ctx, "should not run")
				},
			})
		}
		router.RegisterMessage(zalobot.FilterAll, func(ctx context.Context, c *zalobot.CallbackContext) error {
			routerInvocations.Add(1)
			return c.ReplyText(ctx, "should not run")
		})
		botMgr.SetRouter(router)

		secret := strings.Repeat("k", 24)
		bot, err := botMgr.CreateBot(t.Context(), zalobot.CreateBotRequest{
			Label:         "ZT Ops Bot",
			BotToken:      "100:" + uuid.NewV4().String(),
			Mode:          zalobot.ModeWebhook,
			OwnerIDs:      []string{"owner-zalo-1"},
			WebhookSecret: secret,
		})
		if err != nil {
			t.Fatalf("CreateBot: %v", err)
		}

		unauthUpdates := []zalobot.Update{
			{EventName: "message.text.received", Message: &zalobot.Message{MessageID: "u1", From: zalobot.User{ID: "attacker-1"}, Chat: zalobot.Chat{ID: "attacker-1"}, Text: "/storage"}},
			{EventName: "message.text.received", Message: &zalobot.Message{MessageID: "u2", From: zalobot.User{ID: "attacker-2"}, Chat: zalobot.Chat{ID: "attacker-2"}, Text: "/cleanup --dry-run"}},
			{EventName: "message.text.received", Message: &zalobot.Message{MessageID: "u3", From: zalobot.User{ID: "attacker-3"}, Chat: zalobot.Chat{ID: "attacker-3"}, Text: "/stealth seen"}},
			{EventName: "message.voice.received", Message: &zalobot.Message{MessageID: "u4", From: zalobot.User{ID: "attacker-4"}, Chat: zalobot.Chat{ID: "attacker-4"}, Voice: zalobot.FlexibleMediaRef{URL: "https://evil.example/v.aac"}}},
			{EventName: "message.photo.received", Message: &zalobot.Message{MessageID: "u5", From: zalobot.User{ID: "attacker-5"}, Chat: zalobot.Chat{ID: "attacker-5"}, Photo: zalobot.FlexibleMediaRef{URL: "https://evil.example/p.jpg"}}},
		}
		for _, upd := range unauthUpdates {
			body, _ := json.Marshal(upd)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/zalobot/"+bot.ID, bytes.NewReader(body))
			req.Header.Set(zalobot.WebhookSecretHeader, secret)
			rec := httptest.NewRecorder()
			botMgr.ServeWebhook(rec, req, bot.ID)
			if rec.Code != http.StatusOK {
				t.Fatalf("ServeWebhook status=%d, want 200", rec.Code)
			}
		}

		synctest.Wait()
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()

		if got := routerInvocations.Load(); got != 0 {
			t.Fatalf("unauthorized senders invoked Router %d times, want 0", got)
		}
		if got := outboundBotCalls.Load(); got != 0 {
			t.Fatalf("unauthorized senders triggered %d outbound bot calls, want 0", got)
		}
		var auditCount int
		if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'zalobot.unauthorized_sender'`).Scan(&auditCount); err != nil || auditCount != 5 {
			t.Fatalf("unauthorized_sender audit_logs count = (%d, %v), want 5", auditCount, err)
		}
	})

	// Part B (full HTTP webhook -> real agent.RegisterBotRoutes Router):
	// Allowlisted owner runs /help, /stealth seen, /storage, /cleanup --dry-run, and /recalled.
	h := newGovernanceAcceptanceHarness(t, nil)
	client := h.httpSrv.Client()
	_ = setupAdminCookie(t, h)
	acctID := seedZaloAccount(t, h, "BotAcct", "self-bot")

	// Seed a recalled message and a stored blob so /recalled, /storage, and /cleanup --dry-run have real content.
	nowMs := time.Now().UTC().UnixMilli()
	oldSec := time.Now().UTC().Add(-20 * 24 * time.Hour).Unix()
	_, _ = seedEncryptedMediaBlob(t, h, acctID, "https://cdn.zadn.vn/bot-old.jpg", "image", "image/jpeg", bytes.Repeat([]byte("A"), 512), false, oldSec)
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_preview, last_msg_at, last_message_recalled, updated_at)
		VALUES (?, 't-bot-rec', 'user', 'Minh', 'Secret recalled note', ?, 1, ?)
	`, acctID, nowMs, nowMs/1000); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, is_self, is_recalled, recalled_at, recalled_by, recall_preserved, sent_at, created_at)
		VALUES (?, ?, 't-bot-rec', 'zm-bot-rec', 'u-minh', 'Minh', 'text', 'Secret recalled note', 0, 1, ?, 'u-minh', 1, ?, ?)
	`, uuid.NewV7().String(), acctID, nowMs, nowMs-1000, nowMs/1000); err != nil {
		t.Fatalf("seed recalled message: %v", err)
	}

	botSecret := strings.Repeat("b", 24)
	botDTO, err := h.botMgr.CreateBot(t.Context(), zalobot.CreateBotRequest{
		Label:         "Gov Ops Bot",
		BotToken:      "200:" + uuid.NewV4().String(),
		Mode:          zalobot.ModeWebhook,
		OwnerIDs:      []string{"owner-zalo-1"},
		WebhookSecret: botSecret,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	sendOwnerWebhook := func(msgID, text string) string {
		t.Helper()
		payload := fmt.Sprintf(
			`{"event_name":"message.text.received","message":{"message_id":%q,"from":{"id":"owner-zalo-1","display_name":"Owner"},"chat":{"id":"owner-zalo-1","chat_type":"PRIVATE"},"date":1700,"text":%q}}`,
			msgID, text,
		)
		resp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/webhooks/zalobot/"+botDTO.ID, payload, nil, map[string]string{
			zalobot.WebhookSecretHeader: botSecret,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("webhook %q status=%d body=%s", text, resp.StatusCode, resp.Body)
		}

		deadline := time.After(3 * time.Second)
		for {
			select {
			case call := <-h.botCh:
				if call.Method == "sendMessage" {
					var req struct {
						Text string `json:"text"`
					}
					if json.Unmarshal([]byte(call.Body), &req) == nil && req.Text != "" {
						return req.Text
					}
				}
			case <-deadline:
				t.Fatalf("timed out waiting for bot sendMessage reply to %q", text)
			}
		}
	}

	// Unallowlisted sender through live HTTP endpoint is rejected before Router.
	unauthBody := `{"event_name":"message.text.received","message":{"message_id":"m-unauth","from":{"id":"intruder-1","display_name":"Intruder"},"chat":{"id":"intruder-1","chat_type":"PRIVATE"},"date":1700,"text":"/storage"}}`
	unauthResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/webhooks/zalobot/"+botDTO.ID, unauthBody, nil, map[string]string{
		zalobot.WebhookSecretHeader: botSecret,
	})
	if unauthResp.StatusCode != http.StatusOK {
		t.Fatalf("unauth HTTP webhook status=%d", unauthResp.StatusCode)
	}

	helpReply := sendOwnerWebhook("cmd-help", "/help")
	if !strings.Contains(helpReply, "/stealth") || !strings.Contains(helpReply, "/storage") || !strings.Contains(helpReply, "/cleanup") || !strings.Contains(helpReply, "/recalled") {
		t.Fatalf("unexpected /help reply: %s", helpReply)
	}

	stealthReply := sendOwnerWebhook("cmd-stealth", "/stealth seen")
	if !strings.Contains(stealthReply, "Block Seen: `on`") {
		t.Fatalf("unexpected /stealth seen reply: %s", stealthReply)
	}
	if !h.zaloMgr.StealthPolicy().BlockSeen {
		t.Fatal("expected /stealth seen to sync BlockSeen=true to ZaloMgr")
	}

	storageReply := sendOwnerWebhook("cmd-storage", "/storage")
	if !strings.Contains(storageReply, "Memory Cache") || !strings.Contains(storageReply, "Saved Media") || !strings.Contains(storageReply, "Database") {
		t.Fatalf("unexpected /storage reply: %s", storageReply)
	}

	cleanupReply := sendOwnerWebhook("cmd-cleanup", "/cleanup --dry-run")
	if !strings.Contains(cleanupReply, "Cleanup Preview (Dry Run)") || !strings.Contains(cleanupReply, "Media items to remove: `1`") {
		t.Fatalf("unexpected /cleanup --dry-run reply: %s", cleanupReply)
	}

	recalledReply := sendOwnerWebhook("cmd-recalled", "/recalled")
	if !strings.Contains(recalledReply, "Secret recalled note") {
		t.Fatalf("unexpected /recalled reply: %s", recalledReply)
	}
}

func TestPreservedLocalFeaturesNonRegression(t *testing.T) {
	t.Parallel()

	h := newGovernanceAcceptanceHarness(t, nil)
	client := h.httpSrv.Client()
	cookie := setupAdminCookie(t, h)
	acctID := seedZaloAccount(t, h, "NonRegAcct", "self-nr")

	now := time.Now().UTC().Unix()
	nowMs := now * 1000
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_preview, last_msg_at, last_message_recalled, unread_count, updated_at)
		VALUES (?, 'u-peer', 'user', 'Bob', 'sendBubbleMessage', ?, 0, 2, ?)
	`, acctID, nowMs, now); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}

	callRowID := uuid.NewV7().String()
	pinRowID := uuid.NewV7().String()
	recalledRowID := uuid.NewV7().String()
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (
			id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
			msg_type, content_text, is_self, is_recalled, recalled_at, recalled_by, recall_preserved,
			sent_at, created_at
		) VALUES
			(?, ?, 'u-peer', 'zm-call', 'cm-call', 'self-nr', 'Owner', 'webchat', 'sendBubbleMessage', 1, 0, 0, '', 0, ?, ?),
			(?, ?, 'u-peer', 'zm-pin', 'cm-pin', 'u-peer', 'Bob', 'text', 'Important schedule', 0, 0, 0, '', 0, ?, ?),
			(?, ?, 'u-peer', 'zm-rec', 'cm-rec', 'u-peer', 'Bob', 'text', 'Recalled draft text', 0, 1, ?, 'u-peer', 1, ?, ?)
	`,
		callRowID, acctID, nowMs-3000, now,
		pinRowID, acctID, nowMs-2000, now,
		recalledRowID, acctID, nowMs-1000, nowMs-1000, now,
	); err != nil {
		t.Fatalf("seed messages: %v", err)
	}

	// 1. Preserved feature #1: chat_settings + stealth suppression + preserve_recalled toggle.
	getChat := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/settings/chat", "", cookie, nil)
	if getChat.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/settings/chat status=%d", getChat.StatusCode)
	}
	putChat := doJSONReq(t, client, http.MethodPut, h.httpSrv.URL+"/api/v1/settings/chat",
		`{"block_seen":true,"block_typing":true,"preserve_recalled":true}`, cookie, nil)
	if putChat.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings/chat status=%d body=%s", putChat.StatusCode, putChat.Body)
	}
	seenResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-peer/seen", `{"msg_ids":["zm-pin"]}`, cookie, nil)
	if seenResp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST seen status=%d", seenResp.StatusCode)
	}
	typingResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-peer/typing", `{}`, cookie, nil)
	if typingResp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST typing status=%d", typingResp.StatusCode)
	}
	if h.zaloMgr.seenCalls.Load() != 0 || h.zaloMgr.typingCalls.Load() != 0 {
		t.Fatalf("expected stealth to suppress upstream seen/typing, got seen=%d typing=%d", h.zaloMgr.seenCalls.Load(), h.zaloMgr.typingCalls.Load())
	}

	// 2. Preserved feature #2: is_pinned message & board endpoints.
	pinResp := doJSONReq(t, client, http.MethodPut, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-peer/messages/zm-pin/pin", `{"pinned":true}`, cookie, nil)
	if pinResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT pin status=%d body=%s", pinResp.StatusCode, pinResp.Body)
	}
	boardsResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-peer/boards", "", cookie, nil)
	if boardsResp.StatusCode != http.StatusOK || !strings.Contains(string(boardsResp.Body), "Important schedule") {
		t.Fatalf("GET boards missing pinned message: status=%d body=%s", boardsResp.StatusCode, boardsResp.Body)
	}
	unpinResp := doJSONReq(t, client, http.MethodPut, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-peer/messages/zm-pin/pin", `{"pinned":false}`, cookie, nil)
	if unpinResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT unpin status=%d body=%s", unpinResp.StatusCode, unpinResp.Body)
	}
	repinResp := doJSONReq(t, client, http.MethodPut, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-peer/messages/zm-pin/pin", `{"pinned":true}`, cookie, nil)
	if repinResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT repin status=%d body=%s", repinResp.StatusCode, repinResp.Body)
	}

	// 3. Preserved feature #4: call message DTO rendering & sanitized [Call] thread preview.
	msgsResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/inbox/threads/"+acctID+"/u-peer/messages", "", cookie, nil)
	if msgsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET thread messages status=%d", msgsResp.StatusCode)
	}
	var msgsOut struct {
		Messages []struct {
			ZaloMsgID       string           `json:"zalo_msg_id"`
			ContentText     string           `json:"content_text"`
			IsSelf          bool             `json:"is_self"`
			IsPinned        bool             `json:"is_pinned"`
			IsRecalled      bool             `json:"is_recalled"`
			RecallPreserved bool             `json:"recall_preserved"`
			Attachments     []map[string]any `json:"attachments"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(msgsResp.Body, &msgsOut); err != nil {
		t.Fatalf("unmarshal messages: %v", err)
	}
	if len(msgsOut.Messages) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(msgsOut.Messages))
	}
	if msgsOut.Messages[0].ContentText != "" || msgsOut.Messages[0].IsSelf || len(msgsOut.Messages[0].Attachments) != 1 || msgsOut.Messages[0].Attachments[0]["kind"] != "call" {
		t.Fatalf("call DTO rendering regression: %+v", msgsOut.Messages[0])
	}
	if !msgsOut.Messages[1].IsPinned {
		t.Fatalf("is_pinned regression on zm-pin: %+v", msgsOut.Messages[1])
	}
	if !msgsOut.Messages[2].IsRecalled || !msgsOut.Messages[2].RecallPreserved || msgsOut.Messages[2].ContentText != "Recalled draft text" {
		t.Fatalf("recalled DTO regression: %+v", msgsOut.Messages[2])
	}

	threadsResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/inbox/threads?account_id="+acctID, "", cookie, nil)
	if threadsResp.StatusCode != http.StatusOK || !strings.Contains(string(threadsResp.Body), `"[Call]"`) {
		t.Fatalf("expected sanitized [Call] thread preview, got status=%d body=%s", threadsResp.StatusCode, threadsResp.Body)
	}

	// 4. Preserved feature #3: Copilot inline pending draft endpoints + manual send does not trigger takeover.
	aiStub := &stubAIProvider{
		triageResult: ai.TriageResult{Intent: "question", NeedsReply: true, Confidence: 0.91},
		reasonResponses: []ai.ReasonResponse{
			{ToolCalls: []ai.ToolCall{{ID: "tc-nr", Name: "draft_reply", Arguments: map[string]any{"text": "Dạ em xác nhận lịch họp ạ."}}}},
		},
	}
	h.registry.SetOverrideProvider(aiStub)

	scopeResp := doJSONReq(t, client, http.MethodPut, h.httpSrv.URL+"/api/v1/scopes/"+acctID+"/u-peer", `{"mode":"copilot"}`, cookie, nil)
	if scopeResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT scope copilot status=%d body=%s", scopeResp.StatusCode, scopeResp.Body)
	}

	h.agent.ProcessBatchNow(t.Context(), ai.CoalescedBatch{
		AccountID:  acctID,
		ThreadID:   "u-peer",
		ThreadType: "user",
		Combined:   "Chiều mai 2h họp nhé?",
		Events: []zalo.IncomingEvent{{
			AccountID: acctID, ThreadID: "u-peer", ThreadType: "user",
			ZaloMsgID: "zm-copilot-in", SenderUID: "u-peer", SenderName: "Bob", Text: "Chiều mai 2h họp nhé?",
		}},
	})

	approvalsResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/approvals?account_id="+acctID+"&status=pending", "", cookie, nil)
	if approvalsResp.StatusCode != http.StatusOK || !strings.Contains(string(approvalsResp.Body), "Dạ em xác nhận lịch họp ạ.") {
		t.Fatalf("GET pending approvals regression: status=%d body=%s", approvalsResp.StatusCode, approvalsResp.Body)
	}
	var appOut struct {
		Approvals []struct {
			ID string `json:"id"`
		} `json:"approvals"`
	}
	if err := json.Unmarshal(approvalsResp.Body, &appOut); err != nil || len(appOut.Approvals) == 0 {
		t.Fatalf("expected >= 1 pending approval, err=%v body=%s", err, approvalsResp.Body)
	}

	manualSendResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/inbox/threads/"+acctID+"/u-peer/messages", `{"text":"Ok Bob"}`, cookie, nil)
	if manualSendResp.StatusCode != http.StatusCreated || strings.Contains(string(manualSendResp.Body), "takeover_until") {
		t.Fatalf("manual Copilot send regression: status=%d body=%s", manualSendResp.StatusCode, manualSendResp.Body)
	}

	approveResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/approvals/"+appOut.Approvals[0].ID+"/approve", `{}`, cookie, nil)
	if approveResp.StatusCode != http.StatusOK {
		t.Fatalf("POST approve pending draft status=%d body=%s", approveResp.StatusCode, approveResp.Body)
	}
	if h.zaloMgr.SentCount() != 2 {
		t.Fatalf("expected 2 sent messages (manual + approved draft), got %d", h.zaloMgr.SentCount())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
