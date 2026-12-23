package server

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vazy/internal/ai"
	"vazy/internal/storage"
	"vazy/internal/zalo"
)

func TestAIProviderProbeAndAssistantStatusCodes(t *testing.T) {
	t.Parallel()

	_, ts := setupTestServer(t, nil)

	// Initialize admin and obtain authenticated session cookie.
	setupReq, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`),
	)
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookies := setupResp.Cookies()
	_ = setupResp.Body.Close()
	if setupResp.StatusCode != http.StatusCreated || len(cookies) == 0 {
		t.Fatalf("setup status=%d cookies=%d", setupResp.StatusCode, len(cookies))
	}
	cookieHeader := cookies[0].Name + "=" + cookies[0].Value

	postAuthed := func(path, body string) *http.Response {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", cookieHeader)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		resp, reqErr := ts.Client().Do(req)
		if reqErr != nil {
			t.Fatalf("POST %s: %v", path, reqErr)
		}
		return resp
	}

	// Mock upstream OpenAI-compatible gateway.
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"demo-chat"},{"id":"demo-embed"}]}`))
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), `"bad-model"`) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"model bad-model does not exist"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"demo-chat","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()

	// 1. Fetch models endpoint returns discovered models.
	resp := postAuthed("/api/v1/settings/ai/models", `{"provider_type":"openai_compatible","base_url":"`+mockAI.URL+`/v1"}`)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fetch models status=%d body=%s", resp.StatusCode, string(body))
	}
	var modelsRes ai.ProviderModelsResult
	if err := json.Unmarshal(body, &modelsRes); err != nil || !modelsRes.OK || len(modelsRes.Models) != 2 {
		t.Fatalf("unexpected modelsRes=%+v err=%v", modelsRes, err)
	}

	// 2. Test connection endpoint succeeds for valid model and reports ok=false cleanly for bad model.
	testResp := postAuthed("/api/v1/settings/ai/test", `{"provider_type":"openai_compatible","base_url":"`+mockAI.URL+`/v1","reasoner_model":"demo-chat"}`)
	testBody, _ := io.ReadAll(testResp.Body)
	_ = testResp.Body.Close()
	if testResp.StatusCode != http.StatusOK {
		t.Fatalf("test provider status=%d body=%s", testResp.StatusCode, string(testBody))
	}
	var testRes ai.ProviderTestResult
	if err := json.Unmarshal(testBody, &testRes); err != nil || !testRes.OK {
		t.Fatalf("unexpected testRes=%+v err=%v", testRes, err)
	}

	badTestResp := postAuthed("/api/v1/settings/ai/test", `{"provider_type":"openai_compatible","base_url":"`+mockAI.URL+`/v1","reasoner_model":"bad-model"}`)
	badTestBody, _ := io.ReadAll(badTestResp.Body)
	_ = badTestResp.Body.Close()
	if badTestResp.StatusCode != http.StatusOK {
		t.Fatalf("bad test status=%d body=%s", badTestResp.StatusCode, string(badTestBody))
	}
	var badTestRes ai.ProviderTestResult
	if err := json.Unmarshal(badTestBody, &badTestRes); err != nil || badTestRes.OK || !strings.Contains(badTestRes.Message, "bad-model") {
		t.Fatalf("unexpected badTestRes=%+v err=%v", badTestRes, err)
	}

	// 3. Assistant chat returns 400 for empty prompt and 503 when no provider is configured.
	emptyResp := postAuthed("/api/v1/assistant/chat", `{"prompt":"   "}`)
	_ = emptyResp.Body.Close()
	if emptyResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty prompt status=%d, want 400", emptyResp.StatusCode)
	}

	noProvResp := postAuthed("/api/v1/assistant/chat", `{"prompt":"hello"}`)
	_ = noProvResp.Body.Close()
	if noProvResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured provider status=%d, want 503", noProvResp.StatusCode)
	}

	// 4. Configure custom provider with a failing model and verify assistant chat returns 502 (not 400) with detail.
	createResp := postAuthed("/api/v1/settings/ai", `{"display_name":"Mock","base_url":"`+mockAI.URL+`/v1","triage_model":"bad-model","reasoner_model":"bad-model","enabled":true,"is_default":true}`)
	createBody, _ := io.ReadAll(createResp.Body)
	_ = createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create provider status=%d body=%s", createResp.StatusCode, string(createBody))
	}

	failChatResp := postAuthed("/api/v1/assistant/chat", `{"prompt":"hello"}`)
	failChatBody, _ := io.ReadAll(failChatResp.Body)
	_ = failChatResp.Body.Close()
	if failChatResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("upstream AI failure status=%d body=%s, want 502", failChatResp.StatusCode, string(failChatBody))
	}
	if !strings.Contains(string(failChatBody), "bad-model") {
		t.Fatalf("expected upstream model error detail in response, got %s", string(failChatBody))
	}
}

func TestSelfHealStoredRawJSONPhotoMessages(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)

	setupReq, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`),
	)
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	const rawPhotoJSON = `{"title":"","description":"","href":"https://photo-stal-11.zdn.vn/gr/sample.jpg","thumb":"https://photo-stal-11.zdn.vn/gr/sample.jpg","childnumber":0,"action":"","params":"{\"width\":459,\"height\":459}","type":""}`
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-1', 'Work', 'imei-1', 'ua', 1700000000, 1700000000)
	`); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_preview, last_msg_at, updated_at)
		VALUES ('acct-1', 't-1', 'user', 'Alice', ?, 1700000000000, 1700000000)
	`, rawPhotoJSON); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, sent_at, created_at)
		VALUES ('m-1', 'acct-1', 't-1', 'zm-1', 'u-2', 'Alice', 'text', ?, 1700000000000, 1700000000)
	`, rawPhotoJSON); err != nil {
		t.Fatalf("seed message: %v", err)
	}

	// 1. Thread list preview must show "[Photo]" instead of raw JSON.
	reqThreads, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/inbox/threads?account_id=acct-1", nil)
	reqThreads.AddCookie(cookie)
	respThreads, err := ts.Client().Do(reqThreads)
	if err != nil {
		t.Fatalf("GET threads: %v", err)
	}
	threadsBody, _ := io.ReadAll(respThreads.Body)
	_ = respThreads.Body.Close()
	if respThreads.StatusCode != http.StatusOK || !strings.Contains(string(threadsBody), `"[Photo]"`) || strings.Contains(string(threadsBody), `childnumber`) {
		t.Fatalf("expected clean [Photo] thread preview, got status=%d body=%s", respThreads.StatusCode, string(threadsBody))
	}

	// 2. Message list must self-heal into empty content_text + signed image attachment.
	reqMsgs, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/t-1/messages", nil)
	reqMsgs.AddCookie(cookie)
	respMsgs, err := ts.Client().Do(reqMsgs)
	if err != nil {
		t.Fatalf("GET messages: %v", err)
	}
	msgsBody, _ := io.ReadAll(respMsgs.Body)
	_ = respMsgs.Body.Close()
	if respMsgs.StatusCode != http.StatusOK {
		t.Fatalf("GET messages status=%d body=%s", respMsgs.StatusCode, string(msgsBody))
	}
	var parsed struct {
		Messages []struct {
			ContentText string `json:"content_text"`
			Attachments []struct {
				Kind   string `json:"kind"`
				URL    string `json:"url"`
				Width  int    `json:"width"`
				Height int    `json:"height"`
			} `json:"attachments"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(msgsBody, &parsed); err != nil || len(parsed.Messages) != 1 {
		t.Fatalf("unexpected messages payload: %s (err=%v)", string(msgsBody), err)
	}
	m := parsed.Messages[0]
	if m.ContentText != "" || len(m.Attachments) != 1 || m.Attachments[0].Kind != "image" || m.Attachments[0].Width != 459 || !strings.Contains(m.Attachments[0].URL, "/media/proxy?token=") {
		t.Fatalf("expected self-healed signed image attachment, got %+v", m)
	}
}

func TestSelfHealE2EEAndContactAliasOriginalNameAcrossAPIs(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)

	setupReq, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`),
	)
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	const whisperCiphertext = "AjMKIQUAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAhAAGAAiIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAMjM0NTY3ODk="

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-1', 'Work', 'imei-1', 'ua', 1700000000, 1700000000)
	`); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, alias, is_friend, updated_at)
		VALUES ('acct-1', 'u-100', 'Nguyễn Văn Hùng', 'Sếp Hùng', 'Sếp Hùng', 1, 1700000000)
	`); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_preview, last_msg_at, updated_at)
		VALUES ('acct-1', 'u-100', 'user', 'Nguyễn Văn Hùng', ?, 1700000000000, 1700000000)
	`, whisperCiphertext); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, sent_at, created_at)
		VALUES ('m-e2ee', 'acct-1', 'u-100', 'zm-e2ee', 'u-100', 'Nguyễn Văn Hùng', 'webchat', ?, 1700000000000, 1700000000)
	`, whisperCiphertext); err != nil {
		t.Fatalf("seed e2ee message: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, mode, updated_at)
		VALUES ('acct-1', 'u-100', 'user', 'Nguyễn Văn Hùng', 'copilot', 1700000000)
	`); err != nil {
		t.Fatalf("seed scope: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO approval_queue (id, short_code, account_id, thread_id, action_type, canonical_payload_json, action_digest, policy_version, confidence, source_quote, status, idempotency_key, resolved_by, expires_at, created_at, resolved_at)
		VALUES ('ap-1', 'AB12', 'acct-1', 'u-100', 'send_reply', '{"text":"Ok"}', 'digest', 1, 0.9, 'Hello', 'pending', 'idem-1', '', 2000000000, 1700000000, 0)
	`); err != nil {
		t.Fatalf("seed approval: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO tasks (id, account_id, title, description, status, progress_pct, priority, requester_uid, assignee_uid, source_thread_id, visibility, zalo_reminder_id, due_at, created_at, updated_at)
		VALUES ('tk-1', 'acct-1', 'Gửi báo giá', '', 'new', 0, 'high', 'u-100', '', 'u-100', 'private', '', 0, 1700000000, 1700000000)
	`); err != nil {
		t.Fatalf("seed task: %v", err)
	}

	getJSON := func(path string) []byte {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+path, nil)
		req.AddCookie(cookie)
		resp, gErr := ts.Client().Do(req)
		if gErr != nil {
			t.Fatalf("GET %s: %v", path, gErr)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, resp.StatusCode, string(body))
		}
		return body
	}

	// 1. Inbox threads: self-heals E2EE preview + returns alias as display_name and zalo_name as original_name.
	var threadsResp struct {
		Threads []struct {
			DisplayName          string `json:"display_name"`
			Alias                string `json:"alias"`
			OriginalName         string `json:"original_name"`
			LastMessage          string `json:"last_message"`
			LastMessageEncrypted bool   `json:"last_message_encrypted"`
		} `json:"threads"`
	}
	if err := json.Unmarshal(getJSON("/api/v1/inbox/threads?account_id=acct-1"), &threadsResp); err != nil || len(threadsResp.Threads) != 1 {
		t.Fatalf("decode threads: %v (%+v)", err, threadsResp)
	}
	th := threadsResp.Threads[0]
	if th.DisplayName != "Sếp Hùng" || th.Alias != "Sếp Hùng" || th.OriginalName != "Nguyễn Văn Hùng" || !th.LastMessageEncrypted || th.LastMessage != "" {
		t.Fatalf("unexpected inbox thread DTO: %+v", th)
	}

	// 2. Thread messages: self-heals E2EE message + enriches sender alias & original_name.
	var msgsResp struct {
		Messages []struct {
			MsgType            string `json:"msg_type"`
			ContentText        string `json:"content_text"`
			IsEncrypted        bool   `json:"is_encrypted"`
			SenderName         string `json:"sender_name"`
			SenderAlias        string `json:"sender_alias"`
			SenderOriginalName string `json:"sender_original_name"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(getJSON("/api/v1/inbox/threads/acct-1/u-100/messages"), &msgsResp); err != nil || len(msgsResp.Messages) != 1 {
		t.Fatalf("decode messages: %v (%+v)", err, msgsResp)
	}
	msg := msgsResp.Messages[0]
	if !msg.IsEncrypted || msg.MsgType != "e2ee" || msg.ContentText != "" || msg.SenderName != "Sếp Hùng" || msg.SenderAlias != "Sếp Hùng" || msg.SenderOriginalName != "Nguyễn Văn Hùng" {
		t.Fatalf("unexpected message DTO: %+v", msg)
	}

	// 3. Scopes: returns alias + original_name.
	var scopesResp struct {
		Scopes []struct {
			DisplayName  string `json:"display_name"`
			Alias        string `json:"alias"`
			OriginalName string `json:"original_name"`
		} `json:"scopes"`
	}
	if err := json.Unmarshal(getJSON("/api/v1/scopes?account_id=acct-1"), &scopesResp); err != nil || len(scopesResp.Scopes) != 1 {
		t.Fatalf("decode scopes: %v", err)
	}
	if scopesResp.Scopes[0].DisplayName != "Sếp Hùng" || scopesResp.Scopes[0].Alias != "Sếp Hùng" || scopesResp.Scopes[0].OriginalName != "Nguyễn Văn Hùng" {
		t.Fatalf("unexpected scope DTO: %+v", scopesResp.Scopes[0])
	}

	// 4. Approvals: returns thread_alias + thread_original_name.
	var approvalsResp struct {
		Approvals []struct {
			ThreadName         string `json:"thread_name"`
			ThreadAlias        string `json:"thread_alias"`
			ThreadOriginalName string `json:"thread_original_name"`
		} `json:"approvals"`
	}
	if err := json.Unmarshal(getJSON("/api/v1/approvals?account_id=acct-1"), &approvalsResp); err != nil || len(approvalsResp.Approvals) != 1 {
		t.Fatalf("decode approvals: %v", err)
	}
	if approvalsResp.Approvals[0].ThreadName != "Sếp Hùng" || approvalsResp.Approvals[0].ThreadAlias != "Sếp Hùng" || approvalsResp.Approvals[0].ThreadOriginalName != "Nguyễn Văn Hùng" {
		t.Fatalf("unexpected approval DTO: %+v", approvalsResp.Approvals[0])
	}

	// 5. Tasks: returns source_thread_name + source_thread_alias + source_thread_original_name.
	var tasksResp struct {
		Tasks []struct {
			SourceThreadName         string `json:"source_thread_name"`
			SourceThreadAlias        string `json:"source_thread_alias"`
			SourceThreadOriginalName string `json:"source_thread_original_name"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(getJSON("/api/v1/tasks?account_id=acct-1"), &tasksResp); err != nil || len(tasksResp.Tasks) != 1 {
		t.Fatalf("decode tasks: %v", err)
	}
	if tasksResp.Tasks[0].SourceThreadName != "Sếp Hùng" || tasksResp.Tasks[0].SourceThreadAlias != "Sếp Hùng" || tasksResp.Tasks[0].SourceThreadOriginalName != "Nguyễn Văn Hùng" {
		t.Fatalf("unexpected task DTO: %+v", tasksResp.Tasks[0])
	}

	// 6. Priority vs Other bucket classification across friends, strangers, archived, and overrides.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, is_archived, priority_bucket, last_msg_at, updated_at)
		VALUES
			('acct-1', 'u-stranger', 'user', 'Người lạ', 0, '', 1700000001000, 1700000001),
			('acct-1', 'u-archived', 'user', 'Đã chuyển Khác', 1, '', 1700000002000, 1700000002),
			('acct-1', 'u-promoted', 'user', 'Người lạ Ưu tiên', 0, 'priority', 1700000003000, 1700000003),
			('acct-1', 'g-team', 'group', 'Nhóm dự án', 0, '', 1700000004000, 1700000004)
	`); err != nil {
		t.Fatalf("seed priority/other conversations: %v", err)
	}
	var bucketResp struct {
		Threads []struct {
			ThreadID string `json:"thread_id"`
			Bucket   string `json:"bucket"`
			IsFriend bool   `json:"is_friend"`
		} `json:"threads"`
	}
	if err := json.Unmarshal(getJSON("/api/v1/inbox/threads?account_id=acct-1"), &bucketResp); err != nil {
		t.Fatalf("decode all bucket threads: %v", err)
	}
	buckets := make(map[string]string, len(bucketResp.Threads))
	for _, it := range bucketResp.Threads {
		buckets[it.ThreadID] = it.Bucket
	}
	wantBuckets := map[string]string{
		"u-100":      "priority", // friend
		"g-team":     "priority", // group
		"u-promoted": "priority", // explicit priority_bucket override
		"u-stranger": "other",    // non-friend 1-1 stranger
		"u-archived": "other",    // archived conversation
	}
	for tid, want := range wantBuckets {
		if got := buckets[tid]; got != want {
			t.Errorf("thread %s bucket = %q, want %q (all=%+v)", tid, got, want, buckets)
		}
	}
	// Verify server-side filter=other returns only Other bucket threads.
	var otherOnly struct {
		Threads []struct {
			ThreadID string `json:"thread_id"`
			Bucket   string `json:"bucket"`
		} `json:"threads"`
	}
	if err := json.Unmarshal(getJSON("/api/v1/inbox/threads?account_id=acct-1&filter=other"), &otherOnly); err != nil {
		t.Fatalf("decode other filter: %v", err)
	}
	if len(otherOnly.Threads) != 2 {
		t.Fatalf("filter=other returned %d threads, want 2 (%+v)", len(otherOnly.Threads), otherOnly.Threads)
	}
}

func TestSelfHealControlDeletePayloadsInThreadsAndMessages(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)

	setupReq, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`),
	)
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	const prodDelete = `[{"type":1,"uidFrom":2058717719056980795,"uidTo":7554929055311308145,"clientDelMsgId":1797836404366,"globalDelMsgId":8622203184302}]`

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-1', 'Work', 'imei-1', 'ua', 1700000000, 1700000000)
	`); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_preview, last_msg_at, updated_at)
		VALUES ('acct-1', 't-del', 'user', 'Minh', ?, 1700000002000, 1700000002)
	`, prodDelete); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, sent_at, created_at)
		VALUES
			('m-good', 'acct-1', 't-del', 'zm-good', 't-del', 'Minh', 'webchat', 'Ok em nhé', 1700000001000, 1700000001),
			('m-ctrl', 'acct-1', 't-del', 'zm-ctrl', 't-del', 'Minh', 'chat.delete', ?, 1700000002000, 1700000002)
	`, prodDelete); err != nil {
		t.Fatalf("seed messages: %v", err)
	}

	// 1. Thread preview must self-heal back to "Ok em nhé", never leaking clientDelMsgId JSON.
	reqThreads, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/inbox/threads?account_id=acct-1", nil)
	reqThreads.AddCookie(cookie)
	respThreads, err := ts.Client().Do(reqThreads)
	if err != nil {
		t.Fatalf("GET threads: %v", err)
	}
	threadsBody, _ := io.ReadAll(respThreads.Body)
	_ = respThreads.Body.Close()
	if respThreads.StatusCode != http.StatusOK || strings.Contains(string(threadsBody), "clientDelMsgId") || !strings.Contains(string(threadsBody), "Ok em nhé") {
		t.Fatalf("expected self-healed thread preview, got status=%d body=%s", respThreads.StatusCode, string(threadsBody))
	}

	// 2. Messages endpoint must filter out control rows completely.
	reqMsgs, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-1/t-del/messages", nil)
	reqMsgs.AddCookie(cookie)
	respMsgs, err := ts.Client().Do(reqMsgs)
	if err != nil {
		t.Fatalf("GET messages: %v", err)
	}
	msgsBody, _ := io.ReadAll(respMsgs.Body)
	_ = respMsgs.Body.Close()
	if respMsgs.StatusCode != http.StatusOK || strings.Contains(string(msgsBody), "clientDelMsgId") {
		t.Fatalf("messages response leaked control payload: status=%d body=%s", respMsgs.StatusCode, string(msgsBody))
	}
	var parsed struct {
		Messages []struct {
			ID          string `json:"id"`
			ContentText string `json:"content_text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(msgsBody, &parsed); err != nil || len(parsed.Messages) != 1 || parsed.Messages[0].ID != "m-good" || parsed.Messages[0].ContentText != "Ok em nhé" {
		t.Fatalf("unexpected filtered messages: %s (err=%v)", string(msgsBody), err)
	}
}

type stubSlowFriendsZaloMgr struct {
	zalo.AccountManager
	calls atomic.Int64
	err   error
}

func (m *stubSlowFriendsZaloMgr) GetAllFriends(_ context.Context, _ string) ([]zalo.UserInfo, error) {
	m.calls.Add(1)
	if m.err != nil {
		return nil, m.err
	}
	return []zalo.UserInfo{{UID: "u-live", Name: "Live Friend", ZaloName: "Live Friend", IsFriend: true}}, nil
}

func TestHandleListFriendsDBFirstAndRefreshFallbackPrevents524(t *testing.T) {
	t.Parallel()

	stub := &stubSlowFriendsZaloMgr{err: context.DeadlineExceeded}
	db, ts := setupTestServerCustom(t, nil, false, false, stub)

	setupReq, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`),
	)
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-1', 'Work', 'imei-1', 'ua', ?, ?), ('acct-empty', 'Empty', 'imei-2', 'ua', ?, ?)
	`, now, now, now, now); err != nil {
		t.Fatalf("seed accounts: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, alias, is_friend, updated_at)
		VALUES ('acct-1', 'u-cached', 'Trần Minh', 'Anh Minh', 'Anh Minh', 1, ?)
	`, now); err != nil {
		t.Fatalf("seed cached contact: %v", err)
	}

	// 1. Default GET /friends serves fresh persisted contacts immediately without calling upstream Zalo.
	req1, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/zalo/accounts/acct-1/friends", nil)
	req1.AddCookie(cookie)
	resp1, err := ts.Client().Do(req1)
	if err != nil {
		t.Fatalf("GET /friends cached: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK || !strings.Contains(string(body1), "Anh Minh") {
		t.Fatalf("expected cached friends 200 OK, got status=%d body=%s", resp1.StatusCode, string(body1))
	}
	if got := stub.calls.Load(); got != 0 {
		t.Fatalf("expected 0 upstream calls for fresh DB-first friends, got %d", got)
	}

	// 2. Explicit ?refresh=1 tries upstream, and on timeout falls back cleanly to persisted friends (200 OK).
	req2, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/zalo/accounts/acct-1/friends?refresh=1", nil)
	req2.AddCookie(cookie)
	resp2, err := ts.Client().Do(req2)
	if err != nil {
		t.Fatalf("GET /friends?refresh=1: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !strings.Contains(string(body2), "Anh Minh") {
		t.Fatalf("expected fallback to persisted friends on refresh timeout, got status=%d body=%s", resp2.StatusCode, string(body2))
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("expected 1 upstream call on ?refresh=1, got %d", got)
	}

	// 3. Account with empty DB and upstream timeout returns typed JSON 504 (never hangs until 524).
	req3, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/zalo/accounts/acct-empty/friends", nil)
	req3.AddCookie(cookie)
	resp3, err := ts.Client().Do(req3)
	if err != nil {
		t.Fatalf("GET /friends empty timeout: %v", err)
	}
	body3, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusGatewayTimeout || !strings.Contains(string(body3), "zalo_timeout") {
		t.Fatalf("expected 504 zalo_timeout for empty DB timeout, got status=%d body=%s", resp3.StatusCode, string(body3))
	}
}

type stubHydratingZaloMgr struct {
	zalo.AccountManager
	db    *storage.DB
	calls atomic.Int64
	done  chan struct{}
}

func (m *stubHydratingZaloMgr) HydrateUnnamedThreads(ctx context.Context, accountID string, _ int) int {
	m.calls.Add(1)
	now := time.Now().Unix()
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, avatar_url, updated_at)
		VALUES (?, '1398368372169502401', 'Phạm Quốc Bảo', 'Quốc Bảo', 'https://cdn.example/bao.jpg', ?)
		ON CONFLICT(account_id, user_id) DO UPDATE SET display_name = excluded.display_name, zalo_name = excluded.zalo_name
	`, accountID, now)
	select {
	case m.done <- struct{}{}:
	default:
	}
	return 1
}

func TestListScopesTriggersBackgroundHydrationAndSkipsDeadStubs(t *testing.T) {
	t.Parallel()

	stub := &stubHydratingZaloMgr{done: make(chan struct{}, 2)}
	db, ts := setupTestServerCustom(t, nil, false, false, stub)
	stub.db = db

	setupReq, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`),
	)
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-1', 'Work', 'imei-1', 'ua', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, mode, updated_at)
		VALUES ('acct-1', '1398368372169502401', 'user', '1398368372169502401', 'ignore', ?)
	`, now); err != nil {
		t.Fatalf("seed unnamed scope: %v", err)
	}

	getScopes := func() []struct {
		ThreadID     string `json:"thread_id"`
		DisplayName  string `json:"display_name"`
		OriginalName string `json:"original_name"`
	} {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/scopes?account_id=acct-1", nil)
		req.AddCookie(cookie)
		resp, gErr := ts.Client().Do(req)
		if gErr != nil {
			t.Fatalf("GET /api/v1/scopes: %v", gErr)
		}
		defer func() { _ = resp.Body.Close() }()
		var out struct {
			Scopes []struct {
				ThreadID     string `json:"thread_id"`
				DisplayName  string `json:"display_name"`
				OriginalName string `json:"original_name"`
			} `json:"scopes"`
		}
		if err := json.UnmarshalRead(resp.Body, &out); err != nil {
			t.Fatalf("decode scopes: %v", err)
		}
		return out.Scopes
	}

	// First GET returns raw ID and triggers async background hydration.
	_ = getScopes()
	select {
	case <-stub.done:
	case <-time.After(3 * time.Second):
		t.Fatal("expected GET /api/v1/scopes to trigger background unnamed thread hydration")
	}

	// Subsequent GET immediately resolves the newly hydrated display_name & original_name.
	scopes := getScopes()
	if len(scopes) != 1 || scopes[0].DisplayName != "Quốc Bảo" || scopes[0].OriginalName != "Phạm Quốc Bảo" {
		t.Fatalf("unexpected hydrated scopes: %+v", scopes)
	}
}

type stubAsyncSyncAndGroupsZaloMgr struct {
	zalo.AccountManager
	groupsCalls atomic.Int64
	syncCalls   atomic.Int64
	syncGate    chan struct{}
	syncStarted chan struct{}
	groupsErr   error
}

func (m *stubAsyncSyncAndGroupsZaloMgr) TriggerSyncV2(_ context.Context, _ string) error {
	return nil
}

func (m *stubAsyncSyncAndGroupsZaloMgr) GetAllGroups(_ context.Context, _ string) ([]zalo.GroupInfo, error) {
	m.groupsCalls.Add(1)
	if m.groupsErr != nil {
		return nil, m.groupsErr
	}
	return []zalo.GroupInfo{{GroupID: "g-live", Name: "Live Group"}}, nil
}

func (m *stubAsyncSyncAndGroupsZaloMgr) SyncFriendsAndGroups(_ context.Context, _ string) ([]zalo.ThreadInfo, error) {
	m.syncCalls.Add(1)
	select {
	case m.syncStarted <- struct{}{}:
	default:
	}
	if m.syncGate != nil {
		<-m.syncGate
	}
	return []zalo.ThreadInfo{{ThreadID: "u-sync-1", ThreadType: "user", Name: "Synced User"}}, nil
}

func TestE2EEStickerSelfHealValidStickerDBFirstGroupsAsyncSyncAndGetScope(t *testing.T) {
	t.Parallel()

	stub := &stubAsyncSyncAndGroupsZaloMgr{
		groupsErr:   context.DeadlineExceeded,
		syncGate:    make(chan struct{}),
		syncStarted: make(chan struct{}, 2),
	}
	db, ts := setupTestServerCustom(t, nil, false, false, stub)

	setupReq, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`),
	)
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	const e2eeSticker = `{"id":"AzMIpQ0SIQXDgIhoSVm6Y91tuQKeqwJ5OIhH7D/8hluk30n9as9fAhohBffGGmp+jvs+5gp8md/bpT3i1OWhSnAvb8xbSxDN+qUEIkIzCiEFMC+r5n7mtoJbXGI0NqlLX7us8ujd6HI4PUxerwSxBiUQXxgAIhD7A3mAx0ySvZ3K7951L/6nawXfLzHRpuoosm0wng0=","catId":"AzMIpQ0SIQXDgIhoSVm6Y91tuQKeqwJ5OIhH7D/8hluk30n9as9fAhohBffGGmp+jvs+5gp8md/bpT3i1OWhSnAvb8xbSxDN+qUEIkIzCiEFMC+r5n7mtoJbXGI0NqlLX7us8ujd6HI4PUxerwSxBiUQYBgAIhAuAhvSwnLOo+sy2MFoavVZNk7nix2RZA0osm0wng0=","type":"AzMIpQ0SIQXDgIhoSVm6Y91tuQKeqwJ5OIhH7D/8hluk30n9as9fAhohBffGGmp+jvs+5gp8md/bpT3i1OWhSnAvb8xbSxDN+qUEIkIzCiEFMC+r5n7mtoJbXGI0NqlLX7us8ujd6HI4PUxerwSxBiUQYRgAIhBw7KsG5ppTpahHdPs3edKE+RyNgTooRGkosm0wng0=","extInfo":""}`
	now := time.Now().Unix()

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, status, created_at, updated_at)
		VALUES ('acct-1', 'Work', 'imei-1', 'ua', 'connected', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_groups (account_id, group_id, name, total_members, updated_at)
		VALUES ('acct-1', 'g-cached', 'Nhóm Cached', 12, ?)
	`, now); err != nil {
		t.Fatalf("seed group: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_preview, last_msg_at, updated_at)
		VALUES ('acct-1', 'u-st', 'user', 'An', ?, ?, ?)
	`, e2eeSticker, now*1000, now); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, mode, updated_at)
		VALUES ('acct-1', 'u-st', 'user', 'An', 'copilot', ?)
	`, now); err != nil {
		t.Fatalf("seed scope: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, attachments_json, sent_at, created_at)
		VALUES
			('m-st-e2ee', 'acct-1', 'u-st', 'zm-1', 'u-st', 'An', 'chat.sticker', ?, '[]', ?, ?),
			('m-st-valid', 'acct-1', 'u-st', 'zm-2', 'u-st', 'An', 'chat.sticker', '{"id":34567,"catId":102,"type":1}', '[]', ?, ?),
			('m-st-legacy-att', 'acct-1', 'u-st', 'zm-3', 'u-st', 'An', 'sticker', '', '[{"kind":"sticker","sticker_id":45678,"sticker_cat_id":102}]', ?, ?)
	`, e2eeSticker, now*1000, now, now*1000+1, now, now*1000+2, now); err != nil {
		t.Fatalf("seed messages: %v", err)
	}

	doReq := func(method, path, body string) (int, []byte) {
		t.Helper()
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req, _ := http.NewRequestWithContext(t.Context(), method, ts.URL+path, reader)
		req.AddCookie(cookie)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, rErr := ts.Client().Do(req)
		if rErr != nil {
			t.Fatalf("%s %s: %v", method, path, rErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 1. E2EE sticker thread preview self-heals to encrypted flag.
	status, raw := doReq(http.MethodGet, "/api/v1/inbox/threads?account_id=acct-1", "")
	if status != http.StatusOK || !strings.Contains(string(raw), `"last_message_encrypted":true`) {
		t.Fatalf("expected encrypted thread preview, status=%d body=%s", status, string(raw))
	}

	// 2. Thread messages self-heal E2EE sticker + hydrate valid sticker URLs via media proxy.
	status, raw = doReq(http.MethodGet, "/api/v1/inbox/threads/acct-1/u-st/messages", "")
	if status != http.StatusOK {
		t.Fatalf("GET messages status=%d body=%s", status, string(raw))
	}
	var msgsOut struct {
		Messages []struct {
			ID          string `json:"id"`
			MsgType     string `json:"msg_type"`
			ContentText string `json:"content_text"`
			IsEncrypted bool   `json:"is_encrypted"`
			Attachments []struct {
				Kind      string `json:"kind"`
				URL       string `json:"url"`
				StickerID int    `json:"sticker_id"`
			} `json:"attachments"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &msgsOut); err != nil || len(msgsOut.Messages) != 3 {
		t.Fatalf("decode messages: err=%v len=%d body=%s", err, len(msgsOut.Messages), string(raw))
	}
	if !msgsOut.Messages[0].IsEncrypted || msgsOut.Messages[0].MsgType != "e2ee" || msgsOut.Messages[0].ContentText != "" {
		t.Fatalf("E2EE sticker did not self-heal: %+v", msgsOut.Messages[0])
	}
	if len(msgsOut.Messages[1].Attachments) != 1 || msgsOut.Messages[1].Attachments[0].Kind != "sticker" ||
		msgsOut.Messages[1].Attachments[0].StickerID != 34567 ||
		!strings.Contains(msgsOut.Messages[1].Attachments[0].URL, "/media/proxy?token=") {
		t.Fatalf("valid sticker JSON did not resolve signed URL: %+v", msgsOut.Messages[1])
	}
	if len(msgsOut.Messages[2].Attachments) != 1 ||
		!strings.Contains(msgsOut.Messages[2].Attachments[0].URL, "/media/proxy?token=") {
		t.Fatalf("legacy sticker attachment with empty URL did not self-heal: %+v", msgsOut.Messages[2])
	}

	// 3. Single-scope GET endpoint returns exact thread policy and 404 for unknown account_id.
	status, raw = doReq(http.MethodGet, "/api/v1/scopes/acct-1/u-st", "")
	if status != http.StatusOK || !strings.Contains(string(raw), `"mode":"copilot"`) || !strings.Contains(string(raw), `"found":true`) {
		t.Fatalf("GET single scope failed: status=%d body=%s", status, string(raw))
	}
	statusMissing, _ := doReq(http.MethodGet, "/api/v1/scopes/missing-acct/u-st", "")
	if statusMissing != http.StatusNotFound {
		t.Fatalf("GET single scope for unknown account must return 404, got %d", statusMissing)
	}

	// 4. DB-first Groups list serves fresh cached groups with 0 upstream calls, and ?refresh=1 falls back on timeout.
	status, raw = doReq(http.MethodGet, "/api/v1/zalo/accounts/acct-1/groups", "")
	if status != http.StatusOK || !strings.Contains(string(raw), "Nhóm Cached") || stub.groupsCalls.Load() != 0 {
		t.Fatalf("DB-first groups failed: status=%d calls=%d body=%s", status, stub.groupsCalls.Load(), string(raw))
	}
	status, raw = doReq(http.MethodGet, "/api/v1/zalo/accounts/acct-1/groups?refresh=1", "")
	if status != http.StatusOK || !strings.Contains(string(raw), "Nhóm Cached") || stub.groupsCalls.Load() != 1 {
		t.Fatalf("groups ?refresh=1 fallback failed: status=%d calls=%d body=%s", status, stub.groupsCalls.Load(), string(raw))
	}

	// 5. Async sync (?async=1) returns 202 Accepted immediately and deduplicates concurrent requests.
	status, raw = doReq(http.MethodPost, "/api/v1/zalo/accounts/acct-1/sync?async=1", "{}")
	if status != http.StatusAccepted || !strings.Contains(string(raw), `"started":true`) {
		t.Fatalf("first async sync failed: status=%d body=%s", status, string(raw))
	}
	select {
	case <-stub.syncStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("async sync worker did not start")
	}
	status2, raw2 := doReq(http.MethodPost, "/api/v1/zalo/accounts/acct-1/sync?async=1", "{}")
	if status2 != http.StatusAccepted || !strings.Contains(string(raw2), `"started":false`) || !strings.Contains(string(raw2), `"in_progress":true`) {
		t.Fatalf("duplicate async sync must deduplicate: status=%d body=%s", status2, string(raw2))
	}
	close(stub.syncGate)
}
