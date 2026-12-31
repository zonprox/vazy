package server

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"vazy/internal/zalo"
)

type spyChatZaloMgr struct {
	zalo.AccountManager
	seenCalls   atomic.Int64
	typingCalls atomic.Int64
	sendCalls   atomic.Int64
	noteCalls   atomic.Int64
}

func (s *spyChatZaloMgr) SendSeenBatch(context.Context, string, string, string, []zalo.ReceiptMessage) error {
	s.seenCalls.Add(1)
	return nil
}

func (s *spyChatZaloMgr) SendTyping(context.Context, string, string, string) error {
	s.typingCalls.Add(1)
	return nil
}

func (s *spyChatZaloMgr) SendText(context.Context, string, zalo.SendTextRequest) (string, error) {
	s.sendCalls.Add(1)
	return "sent-msg-1", nil
}

func (s *spyChatZaloMgr) CreateNote(context.Context, string, string, string, bool) (string, error) {
	s.noteCalls.Add(1)
	return "note-pin-1", nil
}

func (s *spyChatZaloMgr) CreateFriendPin(context.Context, string, zalo.FriendPinInput) (string, error) {
	return "friend-pin-1", nil
}

func (s *spyChatZaloMgr) UnpinGroupMessage(context.Context, string, string, string) error {
	return nil
}

func (s *spyChatZaloMgr) UnpinFriendMessages(context.Context, string, string, []string) error {
	return nil
}

func (s *spyChatZaloMgr) GetBoardList(context.Context, string, string) ([]zalo.BoardItem, error) {
	return nil, nil
}

func (s *spyChatZaloMgr) GetFriendBoardList(context.Context, string, string) ([]zalo.BoardItem, error) {
	return nil, nil
}

func (s *spyChatZaloMgr) GetReminders(context.Context, string, string, string) ([]zalo.ReminderInfo, error) {
	return nil, nil
}

func setupAuthedTestSession(t *testing.T, tsURL string) *http.Cookie {
	t.Helper()
	setupReq, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		tsURL+"/api/v1/setup/admin",
		bytes.NewBufferString(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"vi"}`),
	)
	if err != nil {
		t.Fatalf("new setup request: %v", err)
	}
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := http.DefaultClient.Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	defer func() { _ = setupResp.Body.Close() }()
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup admin status = %d, want 201", setupResp.StatusCode)
	}
	for _, c := range setupResp.Cookies() {
		if c.Name == "vazy_session" || c.Name == "__Host-vazy_session" {
			return c
		}
	}
	t.Fatal("expected session cookie after setup")
	return nil
}

func doAuthedJSON(t *testing.T, method, url string, cookie *http.Cookie, body string) *http.Response {
	t.Helper()
	var rdr *bytes.Buffer
	if body != "" {
		rdr = bytes.NewBufferString(body)
	} else {
		rdr = bytes.NewBuffer(nil)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, rdr)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, url, err)
	}
	req.AddCookie(cookie)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request %s %s: %v", method, url, err)
	}
	return resp
}

func TestChatSettingsStealthPinMessageCallSelfHealAndCopilotNoAutoPause(t *testing.T) {
	t.Parallel()

	spy := &spyChatZaloMgr{}
	db, ts := setupTestServerCustom(t, nil, false, false, spy)
	sessionCookie := setupAuthedTestSession(t, ts.URL)

	now := time.Now().UTC().Unix()
	acctID := uuid.NewV7().String()
	_, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'self-uid', 'Main', 'imei-1', 'ua-1', 'connected', ?, ?)
	`, acctID, now, now)
	if err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}
	_, err = db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_preview, last_msg_at, unread_count, updated_at)
		VALUES (?, 'u-friend', 'user', 'Alice', 'sendBubbleMessage', ?, 3, ?)
	`, acctID, now*1000, now)
	if err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	// Seed a legacy call message stored with literal "sendBubbleMessage" and is_self=1, plus a normal message to pin.
	callRowID := uuid.NewV7().String()
	pinRowID := uuid.NewV7().String()
	_, err = db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name, msg_type, content_text, is_self, sent_at, created_at)
		VALUES
			(?, ?, 'u-friend', 'z-call-1', 'c-call-1', 'self-uid', 'Owner', 'webchat', 'sendBubbleMessage', 1, ?, ?),
			(?, ?, 'u-friend', 'z-pin-1', 'c-pin-1', 'u-friend', 'Alice', 'text', 'Remember this meeting link', 0, ?, ?)
	`, callRowID, acctID, now*1000-2000, now, pinRowID, acctID, now*1000-1000, now)
	if err != nil {
		t.Fatalf("insert messages: %v", err)
	}

	// 1. Update chat settings: enable block_seen & block_typing.
	resp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/chat", sessionCookie, `{"block_seen":true,"block_typing":true,"block_delivered":true,"preserve_recalled":true,"enter_to_send":false}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings/chat status = %d, want 200", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 2. Verify seen and typing endpoints are suppressed (0 upstream Zalo calls), while local unread clears.
	seenResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-friend/seen", sessionCookie, `{"msg_ids":["z-pin-1"]}`)
	if seenResp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST seen status = %d, want 204", seenResp.StatusCode)
	}
	_ = seenResp.Body.Close()

	typingResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-friend/typing", sessionCookie, `{}`)
	if typingResp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST typing status = %d, want 204", typingResp.StatusCode)
	}
	_ = typingResp.Body.Close()

	if spy.seenCalls.Load() != 0 || spy.typingCalls.Load() != 0 {
		t.Fatalf("expected 0 upstream seen/typing calls when blocked, got seen=%d typing=%d", spy.seenCalls.Load(), spy.typingCalls.Load())
	}
	var unread int
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT unread_count FROM zalo_conversations WHERE account_id = ? AND thread_id = 'u-friend'`, acctID).Scan(&unread); err != nil || unread != 0 {
		t.Fatalf("expected local unread_count cleared to 0, got (%d, %v)", unread, err)
	}

	// 3. Pin a 1-1 message and verify is_pinned=true + legacy sendBubbleMessage self-healed to kind=call, is_self=false.
	pinResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/u-friend/messages/z-pin-1/pin", sessionCookie, `{"pinned":true}`)
	if pinResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT pin status = %d, want 200", pinResp.StatusCode)
	}
	_ = pinResp.Body.Close()

	msgResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/"+acctID+"/u-friend/messages", sessionCookie, "")
	defer func() { _ = msgResp.Body.Close() }()
	if msgResp.StatusCode != http.StatusOK {
		t.Fatalf("GET messages status = %d, want 200", msgResp.StatusCode)
	}
	var msgPayload struct {
		Messages []struct {
			ZaloMsgID   string           `json:"zalo_msg_id"`
			ContentText string           `json:"content_text"`
			IsSelf      bool             `json:"is_self"`
			IsPinned    bool             `json:"is_pinned"`
			Attachments []map[string]any `json:"attachments"`
		} `json:"messages"`
	}
	if err := json.UnmarshalRead(msgResp.Body, &msgPayload); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if len(msgPayload.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgPayload.Messages))
	}
	callMsg := msgPayload.Messages[0]
	if callMsg.ContentText != "" || callMsg.IsSelf || len(callMsg.Attachments) != 1 || callMsg.Attachments[0]["kind"] != "call" {
		t.Fatalf("expected self-healed non-self call attachment, got %+v", callMsg)
	}
	pinnedMsg := msgPayload.Messages[1]
	if !pinnedMsg.IsPinned {
		t.Fatalf("expected z-pin-1 is_pinned=true, got %+v", pinnedMsg)
	}

	// 4. Verify conversation list sanitizes legacy "sendBubbleMessage" preview -> "[Call]".
	threadsResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads?account_id="+acctID, sessionCookie, "")
	defer func() { _ = threadsResp.Body.Close() }()
	var threadsPayload struct {
		Threads []struct {
			ThreadID    string `json:"thread_id"`
			LastMessage string `json:"last_message"`
		} `json:"threads"`
	}
	if err := json.UnmarshalRead(threadsResp.Body, &threadsPayload); err != nil {
		t.Fatalf("decode threads: %v", err)
	}
	if len(threadsPayload.Threads) != 1 || threadsPayload.Threads[0].LastMessage != "[Call]" {
		t.Fatalf("expected sanitized thread preview [Call], got %+v", threadsPayload.Threads)
	}

	// 5. Verify sending a manual message in Copilot mode does NOT trigger takeover_until.
	scopeResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/scopes/"+acctID+"/u-friend", sessionCookie, `{"mode":"copilot"}`)
	if scopeResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT scope copilot status = %d, want 200", scopeResp.StatusCode)
	}
	_ = scopeResp.Body.Close()

	sendResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/inbox/threads/"+acctID+"/u-friend/messages", sessionCookie, `{"text":"Chao ban"}`)
	defer func() { _ = sendResp.Body.Close() }()
	if sendResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST send message status = %d, want 201", sendResp.StatusCode)
	}
	var sendPayload map[string]any
	if err := json.UnmarshalRead(sendResp.Body, &sendPayload); err != nil {
		t.Fatalf("decode send response: %v", err)
	}
	if _, hasTakeover := sendPayload["takeover_until"]; hasTakeover {
		t.Fatalf("manual send in Copilot mode must not auto-trigger takeover_until, got %+v", sendPayload)
	}
}
