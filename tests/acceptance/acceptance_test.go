// Package acceptance_test provides black-box end-to-end acceptance tests
// exercising Vazy's full HTTP/WebSocket server, SQLite/Vault storage, Auth,
// Multi-Account isolation, Privacy ACL, Approval atomic digest race, and Official Zalo Bot webhook.
package acceptance_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/coder/websocket"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/server"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

type stubZaloManager struct {
	zalo.AccountManager
	mu   sync.Mutex
	sent []stubSentMsg
}

type stubSentMsg struct {
	AccountID string
	Req       zalo.SendTextRequest
}

func (m *stubZaloManager) SendText(_ context.Context, accountID string, req zalo.SendTextRequest) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, stubSentMsg{AccountID: accountID, Req: req})
	return "zmsg-" + uuid.NewV7().String(), nil
}

func (m *stubZaloManager) SentCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func (m *stubZaloManager) CreateReminderWithOptions(_ context.Context, _ string, _ zalo.CreateReminderRequest) (string, error) {
	return "rem-" + uuid.NewV7().String(), nil
}

func (m *stubZaloManager) UpdateHiddenConversPin(_ context.Context, _ string, _, _ string) error {
	return nil
}

func (m *stubZaloManager) GetAllFriends(_ context.Context, _ string) ([]zalo.UserInfo, error) {
	return []zalo.UserInfo{{
		UID:       "u-1",
		Name:      "Alice",
		AvatarURL: "https://cdn.zadn.vn/avatar.png",
		IsFriend:  true,
	}}, nil
}

type stubAIProvider struct {
	mu              sync.Mutex
	lastReasonReq   ai.ReasonRequest
	triageResult    ai.TriageResult
	reasonResponses []ai.ReasonResponse
	callIdx         int
}

func (p *stubAIProvider) ID() string { return "stub-acceptance" }

func (p *stubAIProvider) Triage(_ context.Context, _ ai.TriageRequest) (ai.TriageResult, error) {
	return p.triageResult, nil
}

func (p *stubAIProvider) Reason(_ context.Context, req ai.ReasonRequest) (ai.ReasonResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastReasonReq = req
	if p.callIdx < len(p.reasonResponses) {
		r := p.reasonResponses[p.callIdx]
		p.callIdx++
		return r, nil
	}
	return ai.ReasonResponse{Text: "Dạ em đã ghi nhận thông tin ạ."}, nil
}

func (p *stubAIProvider) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "voice transcript", nil
}

func (p *stubAIProvider) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		vec := make([]float32, ai.VectorDims)
		vec[0] = 1
		out[i] = vec
	}
	return out, nil
}

func (p *stubAIProvider) LastSystemInstruction() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastReasonReq.SystemInstruction
}

type acceptanceHarness struct {
	db        *storage.DB
	vault     *storage.Vault
	authSvc   *auth.Service
	zaloMgr   *stubZaloManager
	botMgr    *zalobot.BotManager
	botAPI    *httptest.Server
	policyEng *policy.Engine
	tasks     *task.Service
	approvals *approval.Queue
	registry  *ai.Registry
	agent     *ai.Agent
	wsHub     *server.WSHub
	httpSrv   *httptest.Server
	setupCode string
}

func newAcceptanceHarness(t *testing.T, requireSetupCode bool) *acceptanceHarness {
	return newAcceptanceHarnessWithOptions(t, requireSetupCode, false, nil)
}

func newAcceptanceHarnessWithOptions(t *testing.T, requireSetupCode, allowMicRecording bool, fetcher *netguard.Fetcher) *acceptanceHarness {
	t.Helper()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "vazy_acceptance.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 42)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}

	var setupOut bytes.Buffer
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{
		RequireSetupCode: requireSetupCode,
		SetupOutput:      &setupOut,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	var extractedCode string
	if requireSetupCode {
		re := regexp.MustCompile(`One-time Setup Code:\s*([A-Za-z0-9]+)`)
		m := re.FindStringSubmatch(setupOut.String())
		if len(m) != 2 {
			t.Fatalf("expected bootstrap setup code in stdout, got %q", setupOut.String())
		}
		extractedCode = m[1]
	}

	// Mock Official Zalo Bot Platform API server (https://bot-api.zaloplatforms.com equivalent).
	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		method := parts[1]
		var result any
		switch method {
		case "getMe":
			result = zalobot.BotInfo{ID: "bot-999", AccountName: "VazyOpsBot", AccountType: "BOT"}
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

	logger := slog.New(slog.DiscardHandler)
	zaloMgr := &stubZaloManager{}
	botClient := zalobot.NewClient(botAPI.URL, botAPI.Client())
	botMgr, err := zalobot.NewManager(db, vault, botClient, "https://vazy.example.com", logger)
	if err != nil {
		t.Fatalf("zalobot.NewManager: %v", err)
	}

	wsHub := server.NewWSHub(logger)
	policyEng, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, zaloMgr, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	taskSvc.SetEventListener(func(_ context.Context, tk task.Task) {
		wsHub.Broadcast(ai.RealtimeEvent{
			Type:      "task.upserted",
			AccountID: tk.AccountID,
			Payload:   map[string]any{"task": tk},
		})
	})

	appQ, err := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	appQ.SetEventListener(func(_ context.Context, evType string, item approval.Item) {
		wsHub.Broadcast(ai.RealtimeEvent{
			Type:      evType,
			AccountID: item.AccountID,
			Payload:   map[string]any{"approval": item},
		})
	})

	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, zaloMgr, botMgr, nil, logger, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}
	botMgr.SetCommandHandler(agent)

	if err := botMgr.Start(t.Context()); err != nil {
		t.Fatalf("botMgr.Start: %v", err)
	}
	t.Cleanup(func() { _ = botMgr.Stop(context.Background()) })

	cfg := config.Config{
		ListenAddr:        "127.0.0.1:8080",
		MasterKey:         masterKey,
		RequireSetupCode:  requireSetupCode,
		AllowMicRecording: allowMicRecording,
		AllowedOrigins:    []string{"https://vazy.example.com", "http://127.0.0.1:8080"},
		Timezone:          "Asia/Ho_Chi_Minh",
	}

	srv, err := server.New(server.Dependencies{
		Config:    cfg,
		DB:        db,
		Auth:      authSvc,
		ZaloMgr:   zaloMgr,
		BotMgr:    botMgr,
		PolicyEng: policyEng,
		Approvals: appQ,
		Tasks:     taskSvc,
		Agent:     agent,
		Registry:  reg,
		WSHub:     wsHub,
		Fetcher:   fetcher,
		Logger:    logger,
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}

	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)

	return &acceptanceHarness{
		db:        db,
		vault:     vault,
		authSvc:   authSvc,
		zaloMgr:   zaloMgr,
		botMgr:    botMgr,
		botAPI:    botAPI,
		policyEng: policyEng,
		tasks:     taskSvc,
		approvals: appQ,
		registry:  reg,
		agent:     agent,
		wsHub:     wsHub,
		httpSrv:   httpSrv,
		setupCode: extractedCode,
	}
}

type httpRespData struct {
	StatusCode int
	Header     http.Header
	Cookies    []*http.Cookie
	Body       []byte
}

func doJSONReq(t *testing.T, client *http.Client, method, targetURL, body string, cookie *http.Cookie, headers map[string]string) httpRespData {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, targetURL, reader)
	if err != nil {
		t.Fatalf("NewRequestWithContext(%s %s): %v", method, targetURL, err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("HTTP %s %s: %v", method, targetURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body %s %s: %v", method, targetURL, err)
	}
	return httpRespData{
		StatusCode: resp.StatusCode,
		Header:     resp.Header.Clone(),
		Cookies:    resp.Cookies(),
		Body:       raw,
	}
}

func TestFirstRunSetupAuthLifecycleAndSessionRotation(t *testing.T) {
	t.Parallel()

	h := newAcceptanceHarness(t, true)
	client := h.httpSrv.Client()

	// 1. Check initial /api/v1/auth/status before setup.
	resp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/auth/status", "", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/auth/status status=%d body=%s", resp.StatusCode, resp.Body)
	}
	var status struct {
		Initialized       bool `json:"initialized"`
		Authenticated     bool `json:"authenticated"`
		RequiresSetupCode bool `json:"requires_setup_code"`
	}
	if err := json.Unmarshal(resp.Body, &status); err != nil {
		t.Fatalf("unmarshal auth status: %v", err)
	}
	if status.Initialized || status.Authenticated || !status.RequiresSetupCode {
		t.Fatalf("unexpected initial auth status: %+v", status)
	}

	// 2. Reject setup attempt with invalid setup_code.
	badPayload := `{"username":"owner","password":"VeryStrongPassword123!","display_name":"Owner","preferred_locale":"en","setup_code":"WRONGCODE"}`
	respBad := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/setup/admin", badPayload, nil, nil)
	if respBad.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for invalid setup code, got %d", respBad.StatusCode)
	}

	// 3. Race 8 concurrent setup requests with the valid one-time Setup Code.
	validPayload := fmt.Sprintf(
		`{"username":"owner","password":"VeryStrongPassword123!","display_name":"Owner","preferred_locale":"en","setup_code":%q}`,
		h.setupCode,
	)
	const workers = 8
	var createdCount atomic.Int64
	var rejectedCount atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, h.httpSrv.URL+"/api/v1/setup/admin", strings.NewReader(validPayload))
			req.Header.Set("Content-Type", "application/json")
			r, err := client.Do(req)
			if err != nil {
				t.Errorf("concurrent setup request error: %v", err)
				return
			}
			_ = r.Body.Close()
			switch r.StatusCode {
			case http.StatusCreated:
				createdCount.Add(1)
			case http.StatusConflict, http.StatusForbidden:
				rejectedCount.Add(1)
			default:
				t.Errorf("unexpected concurrent setup status %d", r.StatusCode)
			}
		})
	}
	wg.Wait()
	if createdCount.Load() != 1 || rejectedCount.Load() != workers-1 {
		t.Fatalf("setup race created=%d rejected=%d, want 1 and %d", createdCount.Load(), rejectedCount.Load(), workers-1)
	}

	// 4. Subsequent /api/v1/setup/admin permanently fails closed with 403.
	respClosed := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/setup/admin", validPayload, nil, nil)
	if respClosed.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 permanent closure after setup, got %d", respClosed.StatusCode)
	}

	// 5. Login to obtain operator session cookie.
	respLogin := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/auth/login",
		`{"username":"owner","password":"VeryStrongPassword123!"}`, nil, nil)
	if respLogin.StatusCode != http.StatusOK || len(respLogin.Cookies) == 0 {
		t.Fatalf("login failed: status=%d body=%s", respLogin.StatusCode, respLogin.Body)
	}
	oldCookie := respLogin.Cookies[0]

	// 6. Rotate password -> MUST invalidate oldCookie and return rotatedCookie.
	respPwd := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/auth/password",
		`{"current_password":"VeryStrongPassword123!","new_password":"RotatedPassword456!"}`, oldCookie, nil)
	if respPwd.StatusCode != http.StatusOK || len(respPwd.Cookies) == 0 {
		t.Fatalf("password change failed: status=%d body=%s", respPwd.StatusCode, respPwd.Body)
	}
	rotatedCookie := respPwd.Cookies[0]

	respOld := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/settings/ai", "", oldCookie, nil)
	if respOld.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old session to be revoked (401) after password change, got %d", respOld.StatusCode)
	}
	respNew := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/settings/ai", "", rotatedCookie, nil)
	if respNew.StatusCode != http.StatusOK {
		t.Fatalf("expected rotated session to succeed (200), got %d", respNew.StatusCode)
	}

	// 7. Logout MUST return 204 with Clear-Site-Data and revoke rotatedCookie.
	respLogout := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/auth/logout", `{}`, rotatedCookie, nil)
	if respLogout.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 on logout, got %d", respLogout.StatusCode)
	}
	csd := respLogout.Header.Get("Clear-Site-Data")
	if !strings.Contains(csd, "cookies") || !strings.Contains(csd, "storage") {
		t.Fatalf("expected Clear-Site-Data header with cookies & storage, got %q", csd)
	}
	respAfterLogout := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/settings/ai", "", rotatedCookie, nil)
	if respAfterLogout.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", respAfterLogout.StatusCode)
	}
}

func TestMultiAccountIsolationPrivacyACLAndApprovalRace(t *testing.T) {
	t.Parallel()

	h := newAcceptanceHarness(t, false)
	client := h.httpSrv.Client()

	// Setup sole admin and get session cookie.
	respSetup := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/setup/admin",
		`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"vi"}`, nil, nil)
	if respSetup.StatusCode != http.StatusCreated || len(respSetup.Cookies) == 0 {
		t.Fatalf("setup failed: status=%d", respSetup.StatusCode)
	}
	cookie := respSetup.Cookies[0]

	// Seed Account A and Account B.
	acctA := uuid.NewV7().String()
	acctB := uuid.NewV7().String()
	now := time.Now().Unix()
	for idx, aid := range []string{acctA, acctB} {
		label := "Account A"
		if idx == 1 {
			label = "Account B"
		}
		if _, err := h.db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, label, imei, user_agent, status, created_at, updated_at)
			VALUES (?, ?, ?, 'ua-acceptance', 'connected', ?, ?)
		`, aid, label, "imei-"+aid, now, now); err != nil {
			t.Fatalf("seed account %s: %v", label, err)
		}
	}

	// Create tasks across Account A (requester u-a, thread t-a-allowed), Account A (other requester u-x), and Account B.
	if _, err := h.tasks.CreateTask(t.Context(), task.CreateInput{
		AccountID: acctA, Title: "AccountA Allowed Task", RequesterUID: "u-a", SourceThreadID: "t-a-allowed", Visibility: "private",
	}); err != nil {
		t.Fatalf("create task A1: %v", err)
	}
	if _, err := h.tasks.CreateTask(t.Context(), task.CreateInput{
		AccountID: acctA, Title: "AccountA Secret Other Contact", RequesterUID: "u-x", SourceThreadID: "t-a-other", Visibility: "shared",
	}); err != nil {
		t.Fatalf("create task A2: %v", err)
	}
	if _, err := h.tasks.CreateTask(t.Context(), task.CreateInput{
		AccountID: acctB, Title: "AccountB Confidential Task", RequesterUID: "u-a", SourceThreadID: "t-a-allowed", Visibility: "shared",
	}); err != nil {
		t.Fatalf("create task B1: %v", err)
	}

	// Verify REST /api/v1/tasks?account_id=... strict account scoping.
	respTasksA := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/tasks?account_id="+acctA, "", cookie, nil)
	if respTasksA.StatusCode != http.StatusOK {
		t.Fatalf("list tasks A status=%d", respTasksA.StatusCode)
	}
	if !strings.Contains(string(respTasksA.Body), "AccountA Allowed Task") || strings.Contains(string(respTasksA.Body), "AccountB Confidential Task") {
		t.Fatalf("account isolation violation in REST tasks A: %s", respTasksA.Body)
	}

	// Configure stub AI provider for Privacy ACL verification.
	aiStub := &stubAIProvider{
		triageResult: ai.TriageResult{Intent: "status_query", NeedsReply: true, Confidence: 0.94},
		reasonResponses: []ai.ReasonResponse{
			{ToolCalls: []ai.ToolCall{{ID: "tc1", Name: "draft_reply", Arguments: map[string]any{"text": "Dạ công việc đang triển khai 50% ạ."}}}},
			{ToolCalls: []ai.ToolCall{{ID: "tc2", Name: "draft_reply", Arguments: map[string]any{"text": "Dạ AccountA Allowed Task đang đúng tiến độ ạ."}}}},
		},
	}
	h.registry.SetOverrideProvider(aiStub)

	// Thread with allow_status_query = 0 -> ZERO tasks injected into prompt.
	copilot := policy.ModeCopilot
	noQuery := false
	if _, err := h.policyEng.UpsertScope(t.Context(), acctA, "t-a-blocked", policy.ScopeUpdate{
		Mode: &copilot, AllowStatusQuery: &noQuery,
	}); err != nil {
		t.Fatalf("UpsertScope blocked: %v", err)
	}
	h.agent.ProcessBatchNow(t.Context(), ai.CoalescedBatch{
		AccountID:  acctA,
		ThreadID:   "t-a-blocked",
		ThreadType: "user",
		Combined:   "Tiến độ việc của tôi tới đâu rồi?",
		Events: []zalo.IncomingEvent{{
			AccountID: acctA, ThreadID: "t-a-blocked", ThreadType: "user",
			ZaloMsgID: "zm-blocked", SenderUID: "u-a", SenderName: "Khách A", Text: "Tiến độ việc của tôi tới đâu rồi?",
		}},
	})
	sysBlocked := aiStub.LastSystemInstruction()
	if strings.Contains(sysBlocked, "AccountA Allowed Task") || strings.Contains(sysBlocked, "AccountA Secret Other Contact") || strings.Contains(sysBlocked, "AccountB Confidential Task") {
		t.Fatalf("privacy leak when allow_status_query=0: %s", sysBlocked)
	}

	// Thread with allow_status_query = 1 -> ONLY AccountA Allowed Task injected (zero Account B / other requester leak).
	yesQuery := true
	if _, err := h.policyEng.UpsertScope(t.Context(), acctA, "t-a-allowed", policy.ScopeUpdate{
		Mode: &copilot, AllowStatusQuery: &yesQuery,
	}); err != nil {
		t.Fatalf("UpsertScope allowed: %v", err)
	}
	h.agent.ProcessBatchNow(t.Context(), ai.CoalescedBatch{
		AccountID:  acctA,
		ThreadID:   "t-a-allowed",
		ThreadType: "user",
		Combined:   "Cho mình hỏi tiến độ AccountA Allowed Task?",
		Events: []zalo.IncomingEvent{{
			AccountID: acctA, ThreadID: "t-a-allowed", ThreadType: "user",
			ZaloMsgID: "zm-allowed", SenderUID: "u-a", SenderName: "Khách A", Text: "Cho mình hỏi tiến độ AccountA Allowed Task?",
		}},
	})
	sysAllowed := aiStub.LastSystemInstruction()
	if !strings.Contains(sysAllowed, "AccountA Allowed Task") {
		t.Fatalf("expected AccountA Allowed Task in prompt when allow_status_query=1, got: %s", sysAllowed)
	}
	if strings.Contains(sysAllowed, "AccountA Secret Other Contact") || strings.Contains(sysAllowed, "AccountB Confidential Task") {
		t.Fatalf("cross-account/cross-requester leak when allow_status_query=1: %s", sysAllowed)
	}

	// Register an Official Zalo Bot in webhook mode with owner allowlist ["owner-zalo-1"].
	botSecret := uuid.NewV4().String()
	botTok := uuid.NewV4().String()
	botDTO, err := h.botMgr.CreateBot(t.Context(), zalobot.CreateBotRequest{
		Label:         "Unified Ops Bot",
		BotToken:      botTok,
		Mode:          zalobot.ModeWebhook,
		OwnerIDs:      []string{"owner-zalo-1"},
		WebhookSecret: botSecret,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	// Pick the pending approval for t-a-allowed and race UI approve vs Zalobot webhook /approve <short_code>.
	pending, err := h.approvals.List(t.Context(), acctA, "pending")
	if err != nil || len(pending) < 1 {
		t.Fatalf("expected pending approvals, got %d (err=%v)", len(pending), err)
	}
	target := pending[len(pending)-1]

	// Verify unauthorized bot sender is rejected before reaching CommandHandler.
	unauthPayload := `{"event_name":"message.text.received","message":{"message_id":"bm-unauth","from":{"id":"attacker-999","display_name":"Attacker"},"chat":{"id":"attacker-999","chat_type":"PRIVATE"},"date":1700,"text":"/approve ` + target.ShortCode + `"}}`
	respUnauth := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/webhooks/zalobot/"+botDTO.ID, unauthPayload, nil, map[string]string{
		zalobot.WebhookSecretHeader: botSecret,
	})
	if respUnauth.StatusCode != http.StatusOK {
		t.Fatalf("webhook unauth sender status=%d", respUnauth.StatusCode)
	}
	// Give async webhook worker a moment to reject attacker without resolving approval.
	time.Sleep(50 * time.Millisecond)
	stillPending, err := h.approvals.Get(t.Context(), target.ID)
	if err != nil || stillPending.Status != "pending" {
		t.Fatalf("unauthorized bot sender must not resolve approval: status=%q err=%v", stillPending.Status, err)
	}

	// Now race Web UI POST /api/v1/approvals/{id}/approve against authorized Zalobot /approve <short_code>.
	var uiStatus atomic.Int64
	var wg sync.WaitGroup
	startGate := make(chan struct{})

	wg.Go(func() {
		<-startGate
		r := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/approvals/"+target.ID+"/approve", `{}`, cookie, nil)
		uiStatus.Store(int64(r.StatusCode))
	})
	wg.Go(func() {
		<-startGate
		whBody := `{"event_name":"message.text.received","message":{"message_id":"bm-owner","from":{"id":"owner-zalo-1","display_name":"Owner"},"chat":{"id":"owner-zalo-1","chat_type":"PRIVATE"},"date":1701,"text":"/approve ` + target.ShortCode + `"}}`
		_ = doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/webhooks/zalobot/"+botDTO.ID, whBody, nil, map[string]string{
			zalobot.WebhookSecretHeader: botSecret,
		})
	})

	close(startGate)
	wg.Wait()

	// Wait briefly for the async webhook worker to complete its atomic claim attempt.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		item, err := h.approvals.Get(t.Context(), target.ID)
		if err == nil && item.Status == "approved" && h.zaloMgr.SentCount() >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	finalItem, err := h.approvals.Get(t.Context(), target.ID)
	if err != nil {
		t.Fatalf("approvals.Get: %v", err)
	}
	if finalItem.Status != "approved" {
		t.Fatalf("expected approval status 'approved', got %q", finalItem.Status)
	}
	if got := h.zaloMgr.SentCount(); got != 1 {
		t.Fatalf("atomic action_digest race violation: expected exactly 1 SendText dispatch, got %d", got)
	}
	if st := uiStatus.Load(); st != http.StatusOK && st != http.StatusConflict {
		t.Fatalf("expected UI approve status 200 or 409, got %d", st)
	}
}

func TestCSWSHFetchMetadataAndStrictCSPHeaders(t *testing.T) {
	t.Parallel()

	h := newAcceptanceHarness(t, false)
	client := h.httpSrv.Client()

	// 1. Check real embedded SPA "/" strict security headers + Trusted Types CSP.
	respRoot := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/", "", nil, nil)
	if respRoot.StatusCode != http.StatusOK {
		t.Fatalf("GET / status=%d", respRoot.StatusCode)
	}
	if !strings.Contains(string(respRoot.Body), "<div id=\"root\">") {
		t.Fatalf("expected real embedded index.html root element, got %s", respRoot.Body)
	}

	csp := respRoot.Header.Get("Content-Security-Policy")
	if strings.Contains(csp, "'unsafe-inline'") {
		t.Fatalf("CSP must never contain 'unsafe-inline': %s", csp)
	}
	for _, directive := range []string{
		"require-trusted-types-for 'script'",
		"trusted-types vazy-turnstile",
		"object-src 'none'",
		"frame-ancestors 'none'",
		"https://challenges.cloudflare.com",
	} {
		if !strings.Contains(csp, directive) {
			t.Fatalf("CSP missing %q: %s", directive, csp)
		}
	}
	if respRoot.Header.Get("X-Frame-Options") != "DENY" ||
		respRoot.Header.Get("X-Content-Type-Options") != "nosniff" ||
		respRoot.Header.Get("Cross-Origin-Opener-Policy") != "same-origin" ||
		respRoot.Header.Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Fatalf("missing strict security headers on /: %+v", respRoot.Header)
	}

	// 2. Reject Sec-Fetch-Site: cross-site on mutations with 403.
	respCross := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/auth/login",
		`{"username":"admin","password":"StrongPassword123!"}`, nil, map[string]string{
			"Sec-Fetch-Site": "cross-site",
		})
	if respCross.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on Sec-Fetch-Site: cross-site, got %d", respCross.StatusCode)
	}

	// 3. Setup admin session for CSWSH & live WS check.
	respSetup := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/setup/admin",
		`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`, nil, nil)
	if respSetup.StatusCode != http.StatusCreated || len(respSetup.Cookies) == 0 {
		t.Fatalf("setup failed: status=%d", respSetup.StatusCode)
	}
	cookie := respSetup.Cookies[0]

	// 4. Reject CSWSH wrong-Origin WS dial with 403.
	wsURL := "ws" + strings.TrimPrefix(h.httpSrv.URL, "http") + "/api/v1/events"
	evilConn, evilResp, evilErr := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Origin": {"https://attacker.invalid"},
			"Cookie": {cookie.Name + "=" + cookie.Value},
		},
	})
	if evilResp != nil && evilResp.Body != nil {
		_ = evilResp.Body.Close()
	}
	if evilConn != nil {
		_ = evilConn.CloseNow()
	}
	if evilErr == nil || evilResp == nil || evilResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 CSWSH rejection on wrong Origin WS, got resp=%v err=%v", evilResp, evilErr)
	}

	// 5. Connect WS with allowed Origin + valid cookie and verify real-time event broadcast.
	conn, openResp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Origin": {"http://127.0.0.1:8080"},
			"Cookie": {cookie.Name + "=" + cookie.Value},
		},
	})
	if openResp != nil && openResp.Body != nil {
		_ = openResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("allowed WS dial failed: %v", err)
	}
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "done") }()

	// Seed an account & create a task via REST to trigger real task.upserted WS event.
	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'WS Test', 'imei-ws', 'ua-ws', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed ws account: %v", err)
	}
	respTask := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/tasks",
		fmt.Sprintf(`{"account_id":%q,"title":"Realtime Task","priority":"high"}`, acctID), cookie, nil)
	if respTask.StatusCode != http.StatusCreated {
		t.Fatalf("create task status=%d", respTask.StatusCode)
	}

	readCtx, readCancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer readCancel()
	_, msgBytes, err := conn.Read(readCtx)
	if err != nil {
		t.Fatalf("read WS broadcast: %v", err)
	}
	if !strings.Contains(string(msgBytes), "task.upserted") || !strings.Contains(string(msgBytes), "Realtime Task") {
		t.Fatalf("unexpected WS frame payload: %s", msgBytes)
	}
}

func TestM4MediaProxyPermissionsPolicyHiddenPINAndDomainFlow(t *testing.T) {
	t.Parallel()

	pngBytes := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}, []byte("ACCEPTANCE-PNG")...)
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "cdn.zadn.vn"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"cdn.zadn.vn"},
	}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &priv.PublicKey, priv)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, _ := x509.MarshalECPrivateKey(priv)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, _ := tls.X509KeyPair(certPEM, keyPEM)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)

	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/avatar.png":
			w.Header().Set("Accept-Ranges", "bytes")
			if r.Header.Get("Range") == "bytes=0-11" {
				w.Header().Set("Content-Range", "bytes 0-11/"+strconv.Itoa(len(pngBytes)))
				w.Header().Set("Content-Length", "12")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(pngBytes[:12])
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/malicious.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
		default:
			http.NotFound(w, r)
		}
	}))
	upstream.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{tlsCert}}
	upstream.StartTLS()
	defer upstream.Close()

	srvAddr := upstream.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			if host == "cdn.zadn.vn" {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	h := newAcceptanceHarnessWithOptions(t, false, true, fetcher)
	client := h.httpSrv.Client()

	// 1. Verify AllowMicRecording=true sets Permissions-Policy microphone=(self) & auth status flag.
	rootResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/", "", nil, nil)
	if pp := rootResp.Header.Get("Permissions-Policy"); pp != "camera=(), geolocation=(), microphone=(self)" {
		t.Fatalf("Permissions-Policy = %q, want microphone=(self)", pp)
	}
	statusResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/auth/status", "", nil, nil)
	if !strings.Contains(string(statusResp.Body), `"allow_mic_recording":true`) {
		t.Fatalf("auth status missing allow_mic_recording:true: %s", statusResp.Body)
	}

	// Setup session & seed account + contact + ignored thread.
	setupResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/setup/admin",
		`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`, nil, nil)
	cookie := setupResp.Cookies[0]

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'M4 Acct', 'imei-m4', 'ua-m4', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, display_name, avatar_url, updated_at)
		VALUES (?, 'u-1', 'Alice', 'https://cdn.zadn.vn/avatar.png', ?)
	`, acctID, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}

	// 2. Contact listing emits signed media proxy URL; proxy streams inline & 206 partial content.
	friendsResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/friends", "", cookie, nil)
	if friendsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET friends status=%d body=%s", friendsResp.StatusCode, friendsResp.Body)
	}
	var friendsData struct {
		Friends []struct {
			AvatarURL string `json:"avatar_url"`
		} `json:"friends"`
	}
	if err := json.Unmarshal(friendsResp.Body, &friendsData); err != nil || len(friendsData.Friends) == 0 {
		t.Fatalf("unmarshal friends: err=%v body=%s", err, friendsResp.Body)
	}
	proxyPath := friendsData.Friends[0].AvatarURL
	if !strings.Contains(proxyPath, "/api/v1/zalo/accounts/"+acctID+"/media/proxy?token=") {
		t.Fatalf("expected signed proxy URL in friends DTO, got %q", proxyPath)
	}
	proxyResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+proxyPath, "", cookie, map[string]string{"Range": "bytes=0-11"})
	if proxyResp.StatusCode != http.StatusPartialContent || !bytes.Equal(proxyResp.Body, pngBytes[:12]) {
		t.Fatalf("media proxy range failed: status=%d len=%d", proxyResp.StatusCode, len(proxyResp.Body))
	}

	// 3. Resign rejects unverified arbitrary external URLs (anti-oracle) and accepts persisted account media;
	//    malicious SVG forces sandbox attachment headers.
	rejectResign := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/media/resign",
		`{"urls":["https://cdn.zadn.vn/malicious.svg"]}`, cookie, nil)
	if rejectResign.StatusCode != http.StatusForbidden {
		t.Fatalf("unverified arbitrary URL resign status=%d, want 403", rejectResign.StatusCode)
	}
	if _, err := h.db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, msg_type, attachments_json, sent_at, created_at)
		VALUES ('m-svg-1', ?, 'u-1', 'zm-svg-1', 'u-1', 'chat.photo', '[{"type":"image","url":"https://cdn.zadn.vn/malicious.svg"}]', ?, ?)
	`, acctID, now*1000, now); err != nil {
		t.Fatalf("seed svg attachment message: %v", err)
	}
	resignResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/media/resign",
		`{"urls":["https://cdn.zadn.vn/malicious.svg"]}`, cookie, nil)
	if resignResp.StatusCode != http.StatusOK {
		t.Fatalf("verified URL resign status=%d body=%s", resignResp.StatusCode, resignResp.Body)
	}
	var resignOut struct {
		URLs map[string]string `json:"urls"`
	}
	_ = json.Unmarshal(resignResp.Body, &resignOut)
	svgProxy := resignOut.URLs["https://cdn.zadn.vn/malicious.svg"]
	svgResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+svgProxy, "", cookie, nil)
	if svgResp.StatusCode != http.StatusOK ||
		!strings.HasPrefix(svgResp.Header.Get("Content-Disposition"), "attachment;") ||
		svgResp.Header.Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'; sandbox" {
		t.Fatalf("SVG proxy security headers mismatch: status=%d hdr=%+v", svgResp.StatusCode, svgResp.Header)
	}

	// 4. Create board reminder -> 2-way sync into Task Hub!
	remResp := doJSONReq(t, client, http.MethodPost, h.httpSrv.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/g-board/reminders",
		fmt.Sprintf(`{"title":"Sprint Review","start_time":%d,"thread_type":"group"}`, now+3600), cookie, nil)
	if remResp.StatusCode != http.StatusCreated {
		t.Fatalf("create reminder status=%d body=%s", remResp.StatusCode, remResp.Body)
	}
	tasksResp := doJSONReq(t, client, http.MethodGet, h.httpSrv.URL+"/api/v1/tasks?account_id="+acctID, "", cookie, nil)
	if tasksResp.StatusCode != http.StatusOK || !strings.Contains(string(tasksResp.Body), "Sprint Review") {
		t.Fatalf("2-way board->task sync missing in GET /api/v1/tasks: status=%d body=%s", tasksResp.StatusCode, tasksResp.Body)
	}
}
