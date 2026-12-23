package challenger_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/policy"
	"vazy/internal/server"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
)

type contractSpyMgr struct {
	zalo.AccountManager
	mu              sync.Mutex
	settings        zalo.ZaloSettings
	sentTexts       []zalo.SendTextRequest
	sentMessages    []zalo.SendMessageRequest
	forwarded       []zalo.ForwardMessageRequest
	sentVideos      []zalo.SendVideoRequest
	sentVoices      []zalo.SendVoiceRequest
	sentLinks       []zalo.SendLinkRequest
	deletedProducts []struct {
		productID string
		catalogID string
	}
	uploadGate    chan struct{}
	uploadStarted chan struct{}
	uploadActive  atomic.Int32
	uploadMax     atomic.Int32
}

func (m *contractSpyMgr) DeleteProductCatalog(_ context.Context, _ string, productID, catalogID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletedProducts = append(m.deletedProducts, struct {
		productID string
		catalogID string
	}{productID: productID, catalogID: catalogID})
	return nil
}

func (m *contractSpyMgr) UploadAttachment(ctx context.Context, _, _, _, fileName string, data []byte) (zalo.AttachmentResult, error) {
	cur := m.uploadActive.Add(1)
	for {
		prev := m.uploadMax.Load()
		if cur <= prev || m.uploadMax.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer m.uploadActive.Add(-1)

	if m.uploadStarted != nil {
		m.uploadStarted <- struct{}{}
	}
	if m.uploadGate != nil {
		select {
		case <-m.uploadGate:
		case <-ctx.Done():
			return zalo.AttachmentResult{}, ctx.Err()
		}
	}
	return zalo.AttachmentResult{
		FileID:   "fid-" + uuid.NewV7().String(),
		FileURL:  "https://cdn.zadn.vn/uploads/" + fileName,
		FileName: fileName,
		FileSize: int64(len(data)),
		FileType: "image",
	}, nil
}

func (m *contractSpyMgr) GetSettings(_ context.Context, _ string) (zalo.ZaloSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings, nil
}

func (m *contractSpyMgr) UpdateSettings(_ context.Context, _ string, st zalo.ZaloSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings = st
	return nil
}

func (m *contractSpyMgr) SendText(_ context.Context, _ string, req zalo.SendTextRequest) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sentTexts = append(m.sentTexts, req)
	return "zmsg-" + uuid.NewV7().String(), nil
}

func (m *contractSpyMgr) SendMessage(_ context.Context, _ string, req zalo.SendMessageRequest) (zalo.SendMessageResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sentMessages = append(m.sentMessages, req)
	return zalo.SendMessageResult{MsgID: "zmsg-" + uuid.NewV7().String()}, nil
}

func (m *contractSpyMgr) ForwardMessage(_ context.Context, _ string, req zalo.ForwardMessageRequest) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forwarded = append(m.forwarded, req)
	return []string{"zmsg-" + uuid.NewV7().String()}, nil
}

func (m *contractSpyMgr) SendVideo(_ context.Context, _ string, req zalo.SendVideoRequest) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sentVideos = append(m.sentVideos, req)
	return "zmsg-" + uuid.NewV7().String(), nil
}

func (m *contractSpyMgr) SendVoiceWithOptions(_ context.Context, _ string, req zalo.SendVoiceRequest) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sentVoices = append(m.sentVoices, req)
	return "zmsg-" + uuid.NewV7().String(), nil
}

func (m *contractSpyMgr) SendLinkWithOptions(_ context.Context, _ string, req zalo.SendLinkRequest) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sentLinks = append(m.sentLinks, req)
	return "zmsg-" + uuid.NewV7().String(), nil
}

func setupContractServer(t *testing.T, mgr zalo.AccountManager) (*httptest.Server, *http.Cookie, string) {
	t.Helper()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "contract.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := testMasterKey(42)
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{RequireSetupCode: false, SetupOutput: io.Discard})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, nil, nil)
	appQ, _ := approval.NewQueue(db, mgr, policyEng, taskSvc, nil)
	reg, _ := ai.NewRegistry(t.Context(), db, vault, "")
	wsHub := server.NewWSHub(slog.New(slog.DiscardHandler))
	agent, _ := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, nil, nil, nil, nil, ai.AgentConfig{EventSink: wsHub.Broadcast})

	srv, err := server.New(server.Dependencies{
		Config: config.Config{
			ListenAddr:     "127.0.0.1:8080",
			MasterKey:      masterKey,
			AllowedOrigins: []string{"http://127.0.0.1:8080"},
			Timezone:       "Asia/Ho_Chi_Minh",
		},
		DB:        db,
		Auth:      authSvc,
		ZaloMgr:   mgr,
		PolicyEng: policyEng,
		Approvals: appQ,
		Tasks:     taskSvc,
		Agent:     agent,
		Registry:  reg,
		WSHub:     wsHub,
		StaticFS:  fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html><body></body></html>`)}},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	t.Cleanup(srv.Close)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'uid-1', 'Acct', 'imei', 'ua', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	return ts, cookie, acctID
}

// Reproduces Bug: zalo-privacy-tab.tsx sends the full 12-field ZaloPrivacySettingsDTO on PATCH /settings.
// Toggling show_online_status=false or add_friend_via_qr=false gets silently overwritten by the paired alias
// fields (hide_last_seen_from_strangers / receive_friend_request_from_qr) in handleUpdateAccountSettings.
func TestContractPrivacySettingsFullDTOPatchDoesNotClobberToggledFields(t *testing.T) {
	t.Parallel()

	mgr := &contractSpyMgr{
		settings: zalo.ZaloSettings{
			ShowOnlineStatus: 1,
			AddFriendViaQR:   1,
		},
	}
	ts, cookie, acctID := setupContractServer(t, mgr)

	getReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/settings", nil)
	getReq.AddCookie(cookie)
	getResp, err := ts.Client().Do(getReq)
	if err != nil {
		t.Fatalf("GET /settings: %v", err)
	}
	defer func() { _ = getResp.Body.Close() }()
	var getOut struct {
		Settings map[string]any `json:"settings"`
	}
	if err := json.UnmarshalRead(getResp.Body, &getOut); err != nil {
		t.Fatalf("decode GET /settings: %v", err)
	}

	// Simulate user toggling show_online_status -> false and add_friend_via_qr -> false in UI,
	// submitting the full settings DTO just like zalo-privacy-tab.tsx handleSubmit().
	getOut.Settings["show_online_status"] = false
	getOut.Settings["add_friend_via_qr"] = false

	patchBody, _ := json.Marshal(getOut.Settings)
	patchReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPatch, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/settings", bytes.NewReader(patchBody))
	patchReq.Header.Set("Content-Type", "application/json")
	patchReq.AddCookie(cookie)
	patchResp, err := ts.Client().Do(patchReq)
	if err != nil {
		t.Fatalf("PATCH /settings: %v", err)
	}
	defer func() { _ = patchResp.Body.Close() }()
	var patchOut struct {
		Settings map[string]any `json:"settings"`
	}
	if err := json.UnmarshalRead(patchResp.Body, &patchOut); err != nil {
		t.Fatalf("decode PATCH /settings: %v", err)
	}

	if patchOut.Settings["show_online_status"] != false {
		t.Fatalf("show_online_status was silently reverted to %v (expected false)", patchOut.Settings["show_online_status"])
	}
	if patchOut.Settings["add_friend_via_qr"] != false {
		t.Fatalf("add_friend_via_qr was silently reverted to %v (expected false)", patchOut.Settings["add_friend_via_qr"])
	}
}

// Reproduces Bug: POST /api/v1/inbox/threads/{account_id}/{thread_id}/messages silently drops
// req.Attachments whenever text != "" (or ttl_ms > 0 / styles != nil).
func TestContractSendThreadMessageWithTextAndAttachmentsDispatchesAttachments(t *testing.T) {
	t.Parallel()

	mgr := &contractSpyMgr{}
	ts, cookie, acctID := setupContractServer(t, mgr)

	body := `{
		"text": "Here is the photo",
		"attachments": [
			{
				"kind": "image",
				"url": "https://cdn.zadn.vn/photo.png",
				"file_name": "photo.png"
			}
		]
	}`
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost,
		ts.URL+"/api/v1/inbox/threads/"+acctID+"/peer-1/messages",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("POST messages: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST messages status=%d, want 201", resp.StatusCode)
	}

	mgr.mu.Lock()
	attDispatches := len(mgr.forwarded) + len(mgr.sentVideos) + len(mgr.sentVoices) + len(mgr.sentLinks)
	msgCallsWithAtt := 0
	for _, sm := range mgr.sentMessages {
		if len(sm.Attachments) > 0 {
			msgCallsWithAtt++
		}
	}
	mgr.mu.Unlock()

	if attDispatches+msgCallsWithAtt == 0 {
		t.Fatalf("attachments were persisted locally in DB/DTO but NEVER dispatched to Zalo (forwarded=%d sentMessages=%d)", len(mgr.forwarded), len(mgr.sentMessages))
	}
}

func TestContractDeleteProductRequiresAndForwardsCatalogID(t *testing.T) {
	t.Parallel()

	mgr := &contractSpyMgr{}
	ts, cookie, acctID := setupContractServer(t, mgr)

	// Missing ?catalog_id= must fail fast with 400 missing_catalog_id.
	reqMissing, _ := http.NewRequestWithContext(t.Context(), http.MethodDelete,
		ts.URL+"/api/v1/zalo/accounts/"+acctID+"/business/products/prod-1", nil)
	reqMissing.AddCookie(cookie)
	respMissing, err := ts.Client().Do(reqMissing)
	if err != nil {
		t.Fatalf("DELETE without catalog_id: %v", err)
	}
	_ = respMissing.Body.Close()
	if respMissing.StatusCode != http.StatusBadRequest {
		t.Fatalf("DELETE without catalog_id status=%d, want 400", respMissing.StatusCode)
	}

	// Valid ?catalog_id=cat-9 must succeed 204 and forward catalog_id to manager.
	reqOK, _ := http.NewRequestWithContext(t.Context(), http.MethodDelete,
		ts.URL+"/api/v1/zalo/accounts/"+acctID+"/business/products/prod-1?catalog_id=cat-9", nil)
	reqOK.AddCookie(cookie)
	respOK, err := ts.Client().Do(reqOK)
	if err != nil {
		t.Fatalf("DELETE with catalog_id: %v", err)
	}
	_ = respOK.Body.Close()
	if respOK.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE with catalog_id status=%d, want 204", respOK.StatusCode)
	}

	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	if len(mgr.deletedProducts) != 1 || mgr.deletedProducts[0].productID != "prod-1" || mgr.deletedProducts[0].catalogID != "cat-9" {
		t.Fatalf("unexpected deletedProducts: %+v", mgr.deletedProducts)
	}
}

func TestContractUploadAttachmentSemaphoreAdmission(t *testing.T) {
	t.Parallel()

	gate := make(chan struct{})
	started := make(chan struct{}, 4)
	mgr := &contractSpyMgr{
		uploadGate:    gate,
		uploadStarted: started,
	}
	ts, cookie, acctID := setupContractServer(t, mgr)

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}
	doUpload := func(name string) *http.Response {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		part, err := mw.CreateFormFile("file", name)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		_, _ = part.Write(pngBytes)
		_ = mw.Close()

		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost,
			ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/peer-1/upload", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("POST upload %s: %v", name, err)
		}
		return resp
	}

	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r := doUpload("img.png")
			statuses[idx] = r.StatusCode
			_ = r.Body.Close()
		}(i)
	}

	// Wait until both concurrent upload slots are actively occupied.
	for range 2 {
		<-started
	}

	// 3rd concurrent upload on the same account MUST be rejected with 429 upload_busy.
	busyResp := doUpload("img3.png")
	_ = busyResp.Body.Close()
	if busyResp.StatusCode != http.StatusTooManyRequests {
		close(gate)
		wg.Wait()
		t.Fatalf("3rd concurrent upload status=%d, want 429", busyResp.StatusCode)
	}

	close(gate)
	wg.Wait()
	for i, st := range statuses {
		if st != http.StatusCreated {
			t.Fatalf("active upload %d status=%d, want 201", i, st)
		}
	}
	if maxActive := mgr.uploadMax.Load(); maxActive > 2 {
		t.Fatalf("uploadMax=%d exceeded cap 2", maxActive)
	}

	// After slots release, subsequent upload succeeds.
	mgr.uploadGate = nil
	mgr.uploadStarted = nil
	afterResp := doUpload("after.png")
	_ = afterResp.Body.Close()
	if afterResp.StatusCode != http.StatusCreated {
		t.Fatalf("post-release upload status=%d, want 201", afterResp.StatusCode)
	}
}
