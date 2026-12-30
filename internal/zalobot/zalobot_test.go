package zalobot

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf16"

	"vazy/internal/storage"
)

func testMasterKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i + 13)
	}
	return k
}

func TestClientAll12EndpointsAndUTF16Chunker(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var calledMethods []string
	var sentMessages []SendMessageRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Path format: /bot<token>/<method>
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if len(parts) != 2 || parts[0] != "bot12345:secret" {
			http.NotFound(w, r)
			return
		}
		method := parts[1]
		body, _ := io.ReadAll(r.Body)

		mu.Lock()
		calledMethods = append(calledMethods, method)
		mu.Unlock()

		var result any
		switch method {
		case "getMe":
			result = BotInfo{ID: "12345", AccountName: "VazyAssistant", AccountType: "BOT", CanJoinGroups: true}
		case "getUpdates":
			result = []Update{{EventName: "message.text.received", Message: &Message{MessageID: "m1", From: User{ID: "owner-1"}, Chat: Chat{ID: "owner-1"}, Date: 1700, Text: "/status"}}}
		case "setWebhook", "deleteWebhook", "sendChatAction":
			result = true
		case "testWebhook":
			result = WebhookTestResult{OK: true, StatusCode: 200, Diagnostic: "reachable"}
		case "getWebhookInfo":
			result = WebhookInfo{URL: "https://vazy.example/webhooks/zalobot/b1", UpdatedAt: 1700}
		case "sendMessage":
			var req SendMessageRequest
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			sentMessages = append(sentMessages, req)
			mu.Unlock()
			result = Message{MessageID: "out-1", Chat: Chat{ID: req.ChatID}, Text: req.Text}
		case "sendPhoto", "sendSticker", "sendVoice", "sendFile":
			result = Message{MessageID: "media-1", Chat: Chat{ID: "owner-1"}}
		default:
			http.NotFound(w, r)
			return
		}
		out, _ := json.Marshal(map[string]any{"ok": true, "result": result})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, srv.Client())
	ctx := t.Context()
	token := "12345:secret"

	if info, err := client.GetMe(ctx, token); err != nil || info.ID != "12345" {
		t.Fatalf("GetMe = (%+v, %v)", info, err)
	}
	if updates, err := client.GetUpdates(ctx, token, GetUpdatesRequest{Timeout: 30}); err != nil || len(updates) != 1 {
		t.Fatalf("GetUpdates = (%+v, %v)", updates, err)
	}
	if err := client.SetWebhook(ctx, token, "https://vazy.example/hook", "sec"); err != nil {
		t.Fatalf("SetWebhook: %v", err)
	}
	if testRes, err := client.TestWebhook(ctx, token); err != nil || !testRes.OK {
		t.Fatalf("TestWebhook = (%+v, %v)", testRes, err)
	}
	if whInfo, err := client.GetWebhookInfo(ctx, token); err != nil || whInfo.URL == "" {
		t.Fatalf("GetWebhookInfo = (%+v, %v)", whInfo, err)
	}
	if err := client.DeleteWebhook(ctx, token); err != nil {
		t.Fatalf("DeleteWebhook: %v", err)
	}

	// Build a 4500+ UTF-16 unit Vietnamese + emoji string across paragraphs to exercise 2000-unit chunking
	para := strings.Repeat("Xin chào chủ nhân 🚀 báo cáo tiến độ dự án Alpha. ", 40) // ~2120 UTF-16 units per block? Let's make 2 paragraphs ~1500 each + 1 more = 4500
	longText := para + "\n\n" + para + "\n\n" + para
	sent, err := client.SendMessage(ctx, token, SendMessageRequest{
		ChatID:    "owner-1",
		Text:      longText,
		ParseMode: "markdown",
	})
	if err != nil || len(sent) < 3 {
		t.Fatalf("SendMessage chunked = (%d msgs, %v), want >= 3 chunks", len(sent), err)
	}

	if _, err := client.SendPhoto(ctx, token, SendPhotoRequest{ChatID: "owner-1", Photo: "https://img/p.png", Caption: "Chart"}); err != nil {
		t.Fatalf("SendPhoto: %v", err)
	}
	if _, err := client.SendSticker(ctx, token, SendStickerRequest{ChatID: "owner-1", Sticker: "stk-1"}); err != nil {
		t.Fatalf("SendSticker: %v", err)
	}
	if _, err := client.SendVoice(ctx, token, SendVoiceRequest{ChatID: "owner-1", Voice: "https://audio/v.aac"}); err != nil {
		t.Fatalf("SendVoice: %v", err)
	}
	if _, err := client.SendFile(ctx, token, SendFileRequest{ChatID: "owner-1", File: "https://files/report.pdf"}); err != nil {
		t.Fatalf("SendFile: %v", err)
	}
	if err := client.SendChatAction(ctx, token, "owner-1", "typing"); err != nil {
		t.Fatalf("SendChatAction: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calledMethods) < 12 {
		t.Fatalf("expected all 12 endpoints called, got %v", calledMethods)
	}
	for i, msg := range sentMessages {
		u16 := len(utf16.Encode([]rune(msg.Text)))
		if u16 > MaxMessageUTF16Len || u16 == 0 {
			t.Fatalf("chunk %d UTF-16 length = %d, want 1..%d", i, u16, MaxMessageUTF16Len)
		}
		if msg.ParseMode != "markdown" {
			t.Fatalf("chunk %d lost parse_mode: %q", i, msg.ParseMode)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestPollerIdle408Backoff503AndQuota429Synctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var step atomic.Int32
		var quotaPaused atomic.Bool
		var gotUpdates int

		httpClient := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/deleteWebhook") {
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
						Header:     make(http.Header),
					}, nil
				}
				n := step.Add(1)
				switch n {
				case 1:
					// 408 normal idle cycle -> immediate next poll with zero backoff
					return &http.Response{
						StatusCode: http.StatusRequestTimeout,
						Body:       io.NopCloser(strings.NewReader(`{"ok":false,"error_code":408,"description":"timeout"}`)),
						Header:     make(http.Header),
					}, nil
				case 2:
					// Deliver 1 update
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":[{"event_name":"message.text.received","message":{"message_id":"m1","from":{"id":"u1"},"chat":{"id":"u1"},"date":100,"text":"/brief"}}]}`)),
						Header:     make(http.Header),
					}, nil
				case 3:
					// 503 transient error -> triggers >= 1s backoff
					return &http.Response{
						StatusCode: http.StatusServiceUnavailable,
						Body:       io.NopCloser(strings.NewReader(`{"ok":false,"error_code":503,"description":"busy"}`)),
						Header:     make(http.Header),
					}, nil
				default:
					// 429 quota exceeded -> pauses poller cleanly
					return &http.Response{
						StatusCode: http.StatusTooManyRequests,
						Body:       io.NopCloser(strings.NewReader(`{"ok":false,"error_code":429,"description":"quota exceeded"}`)),
						Header:     make(http.Header),
					}, nil
				}
			}),
		}

		client := NewClient("https://bot-api.zaloplatforms.com", httpClient)
		poller := NewPoller(
			"bot-1",
			"123:tok",
			client,
			nil,
			func(_ context.Context, updates []Update) { gotUpdates += len(updates) },
			func(context.Context) { quotaPaused.Store(true) },
			nil,
		)

		done := make(chan struct{})
		go func() {
			defer close(done)
			poller.Run(t.Context())
		}()

		// Advance virtual clock 2s so 503 jittered backoff completes and step 4 (429) runs.
		time.Sleep(2 * time.Second)
		synctest.Wait()

		<-done
		if gotUpdates != 1 {
			t.Fatalf("gotUpdates = %d, want 1", gotUpdates)
		}
		if !quotaPaused.Load() {
			t.Fatal("expected poller to trigger onQuota on 429")
		}
	})
}

type stubCommandHandler struct {
	mu      sync.Mutex
	calls   []string
	lastArg string
}

func (s *stubCommandHandler) HandleBrief(_ context.Context, _ CommandContext) (string, error) {
	s.mu.Lock()
	s.calls = append(s.calls, "brief")
	s.mu.Unlock()
	return "Morning brief ready", nil
}
func (s *stubCommandHandler) HandleTasks(_ context.Context, _ CommandContext) (string, error) {
	return "Tasks", nil
}
func (s *stubCommandHandler) HandlePending(_ context.Context, _ CommandContext) (string, error) {
	return "Pending", nil
}
func (s *stubCommandHandler) HandleApprove(_ context.Context, _ CommandContext, code string) (string, error) {
	s.mu.Lock()
	s.calls = append(s.calls, "approve:"+code)
	s.mu.Unlock()
	return "Approved " + code, nil
}
func (s *stubCommandHandler) HandleEdit(_ context.Context, _ CommandContext, code, edited string) (string, error) {
	s.mu.Lock()
	s.calls = append(s.calls, "edit:"+code)
	s.lastArg = edited
	s.mu.Unlock()
	return "Edited " + code, nil
}
func (s *stubCommandHandler) HandleReject(_ context.Context, _ CommandContext, code string) (string, error) {
	return "Rejected " + code, nil
}
func (s *stubCommandHandler) HandlePause(_ context.Context, _ CommandContext, threadRef, dur string) (string, error) {
	return "Paused " + threadRef + " for " + dur, nil
}
func (s *stubCommandHandler) HandleStatus(_ context.Context, _ CommandContext) (string, error) {
	return "All green", nil
}
func (s *stubCommandHandler) HandleNaturalLanguage(_ context.Context, _ CommandContext, text string) (string, error) {
	s.mu.Lock()
	s.calls = append(s.calls, "nl:"+text)
	s.mu.Unlock()
	return "NL reply", nil
}

func TestBotManagerWebhookSecretOwnerAllowlistAndQuota(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalobot.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	var return429 atomic.Bool
	var sentMu sync.Mutex
	var sentTexts []string

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":"999","account_name":"VazyBot","account_type":"BOT"}}`))
		case strings.HasSuffix(r.URL.Path, "/setWebhook"), strings.HasSuffix(r.URL.Path, "/deleteWebhook"):
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			if return429.Load() {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"quota exceeded"}`))
				return
			}
			var req SendMessageRequest
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &req)
			sentMu.Lock()
			sentTexts = append(sentTexts, req.Text)
			sentMu.Unlock()
			out, _ := json.Marshal(map[string]any{"ok": true, "result": Message{MessageID: "m-out", Chat: Chat{ID: req.ChatID}, Text: req.Text}})
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	mgr, err := NewManager(db, vault, NewClient(apiSrv.URL, apiSrv.Client()), "https://vazy.example.com", nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	handler := &stubCommandHandler{}
	mgr.SetCommandHandler(handler)

	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	if _, err := mgr.CreateBot(t.Context(), CreateBotRequest{
		Label:         "Weak Secret Bot",
		BotToken:      "999:secret-token",
		Mode:          ModeWebhook,
		OwnerIDs:      []string{"owner-777"},
		WebhookSecret: "short-secret",
	}); err == nil {
		t.Fatalf("expected error for webhook_secret shorter than 16 chars")
	}

	testWebhookToken := strings.Repeat("x", 20)
	bot, err := mgr.CreateBot(t.Context(), CreateBotRequest{
		Label:         "Unified Bot",
		BotToken:      "999:secret-token",
		Mode:          ModeWebhook,
		OwnerIDs:      []string{"owner-777"},
		WebhookSecret: testWebhookToken,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	if bot.BoundAccountID != nil || bot.Mode != ModeWebhook || bot.Status != StatusRunning {
		t.Fatalf("unexpected bot DTO: %+v", bot)
	}

	// 1. Wrong webhook secret fails closed with 401
	badReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/zalobot/"+bot.ID, bytes.NewReader([]byte(`{}`)))
	badReq.Header.Set(WebhookSecretHeader, "wrong-secret")
	badRec := httptest.NewRecorder()
	mgr.ServeWebhook(badRec, badReq, bot.ID)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("bad secret status = %d, want 401", badRec.Code)
	}

	// 2. Unauthorized sender (from.id != owner-777) must be rejected before CommandHandler
	unauthBody, _ := json.Marshal(Update{
		EventName: "message.text.received",
		Message: &Message{
			MessageID: "u-1",
			From:      User{ID: "attacker-1"},
			Chat:      Chat{ID: "attacker-1"},
			Date:      1700,
			Text:      "/approve A1B2",
		},
	})
	unauthReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/zalobot/"+bot.ID, bytes.NewReader(unauthBody))
	unauthReq.Header.Set(WebhookSecretHeader, testWebhookToken)
	unauthRec := httptest.NewRecorder()
	mgr.ServeWebhook(unauthRec, unauthReq, bot.ID)
	if unauthRec.Code != http.StatusOK {
		t.Fatalf("webhook ack status = %d, want 200", unauthRec.Code)
	}

	// 3. Authorized owner /edit command
	authBody, _ := json.Marshal(Update{
		EventName: "message.text.received",
		Message: &Message{
			MessageID: "u-2",
			From:      User{ID: "owner-777"},
			Chat:      Chat{ID: "owner-777"},
			Date:      1701,
			Text:      "/edit A7K2 Dạ em gửi anh báo giá mới nhé",
		},
	})
	authReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/zalobot/"+bot.ID, bytes.NewReader(authBody))
	authReq.Header.Set(WebhookSecretHeader, testWebhookToken)
	authRec := httptest.NewRecorder()
	mgr.ServeWebhook(authRec, authReq, bot.ID)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth webhook ack status = %d, want 200", authRec.Code)
	}

	// Wait briefly for async worker pool to finish both updates (unauthorized audit + authorized reply/quota).
	deadline := time.Now().Add(2 * time.Second)
	var updatedBot BotDTO
	var auditCount int
	for time.Now().Before(deadline) {
		handler.mu.Lock()
		n := len(handler.calls)
		handler.mu.Unlock()
		b, bErr := mgr.GetBot(t.Context(), bot.ID)
		var aCount int
		aErr := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'zalobot.unauthorized_sender'`).Scan(&aCount)
		if n >= 1 && bErr == nil && b.MonthlySentCount >= 1 && aErr == nil && aCount >= 1 {
			updatedBot = b
			auditCount = aCount
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	handler.mu.Lock()
	calls := append([]string(nil), handler.calls...)
	lastArg := handler.lastArg
	handler.mu.Unlock()
	if len(calls) != 1 || calls[0] != "edit:A7K2" || lastArg != "Dạ em gửi anh báo giá mới nhé" {
		t.Fatalf("expected only authorized owner edit call, got calls=%v lastArg=%q", calls, lastArg)
	}

	// Verify audit_logs recorded unauthorized sender rejection
	if auditCount < 1 {
		if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'zalobot.unauthorized_sender'`).Scan(&auditCount); err != nil || auditCount < 1 {
			t.Fatalf("expected unauthorized_sender audit log, got count=%d err=%v", auditCount, err)
		}
	}

	// Verify monthly_sent_count tracked
	if updatedBot.ID == "" {
		updatedBot, err = mgr.GetBot(t.Context(), bot.ID)
	}
	if err != nil || updatedBot.MonthlySentCount < 1 {
		t.Fatalf("expected MonthlySentCount >= 1, got (%+v, %v)", updatedBot, err)
	}

	// 4. Account-tagged alerts (friend request, group invite, mention, upcoming reminder) target owner_ids only.
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-sales', 'SalesVN', 'imei-s', 'ua-s', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if err := mgr.NotifyFriendRequest(t.Context(), "acct-sales", "Minh", "u-minh", "Ket ban nhe"); err != nil {
		t.Fatalf("NotifyFriendRequest: %v", err)
	}
	if err := mgr.NotifyGroupInvite(t.Context(), "acct-sales", "VIP Group", "g-vip", "u-boss"); err != nil {
		t.Fatalf("NotifyGroupInvite: %v", err)
	}
	if err := mgr.NotifyMention(t.Context(), "acct-sales", "Project Alpha", "g-alpha", "Boss", "@SalesVN check urgent"); err != nil {
		t.Fatalf("NotifyMention: %v", err)
	}
	if err := mgr.NotifyUpcomingReminder(t.Context(), "acct-sales", "g-alpha", "Client Call", now+1800); err != nil {
		t.Fatalf("NotifyUpcomingReminder: %v", err)
	}

	sentMu.Lock()
	alertsJoined := strings.Join(sentTexts, "\n")
	sentMu.Unlock()
	for _, want := range []string{
		"[SalesVN]",
		"New Friend Request",
		"Group Invite",
		"Mention Alert",
		"Upcoming Reminder",
	} {
		if !strings.Contains(alertsJoined, want) {
			t.Fatalf("expected %q in alerts:\n%s", want, alertsJoined)
		}
	}

	// 5. 429 triggers quota_paused status and blocks further alerts.
	return429.Store(true)
	if err := mgr.SendNotification(t.Context(), "any-account", "Urgent alert", "markdown"); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded on 429, got %v", err)
	}
	pausedBot, err := mgr.GetBot(t.Context(), bot.ID)
	if err != nil || pausedBot.Status != StatusQuotaPaused {
		t.Fatalf("expected status quota_paused after 429, got (%+v, %v)", pausedBot, err)
	}
	if err := mgr.NotifyMention(t.Context(), "acct-sales", "Project Alpha", "g-alpha", "Boss", "@SalesVN"); !errors.Is(err, ErrNoBotAvailable) {
		t.Fatalf("expected ErrNoBotAvailable when quota_paused, got %v", err)
	}
}

func TestCallRawSanitizesTokenInTransportErrors(t *testing.T) {
	t.Parallel()

	secretToken := "999888:super-secret-bot-token-xyz"
	httpClient := &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial tcp: connection refused")
		}),
	}
	client := NewClient("https://bot-api.zaloplatforms.com", httpClient)
	_, err := client.GetMe(t.Context(), secretToken)
	if err == nil {
		t.Fatal("expected error from failing transport")
	}
	if !errors.Is(err, ErrTransient) {
		t.Fatalf("expected ErrTransient, got %v", err)
	}
	if strings.Contains(err.Error(), secretToken) || strings.Contains(err.Error(), "super-secret-bot-token") {
		t.Fatalf("bot token leaked in error message: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "/bot[REDACTED]/") {
		t.Fatalf("expected /bot[REDACTED]/ in sanitized error, got %q", err.Error())
	}
}

func TestUpdateBotPreValidatesWebhookBaseBeforeStopping(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := storage.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":"100","account_name":"VazyBot"}}`))
		case strings.HasSuffix(r.URL.Path, "/deleteWebhook"):
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			_, _ = w.Write([]byte(`{"ok":false,"error_code":408,"description":"idle"}`))
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, NewClient(srv.URL, srv.Client()), "", nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if err := mgr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Stop(context.Background()) })

	bot, err := mgr.CreateBot(ctx, CreateBotRequest{
		Label:    "Primary",
		BotToken: "100:tok",
		Mode:     ModePolling,
		OwnerIDs: []string{"owner-1"},
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	// Attempt invalid switch to webhook mode when publicWebhookBase is empty.
	newLabel := "MutatedLabel"
	whMode := ModeWebhook
	if _, err := mgr.UpdateBot(ctx, bot.ID, UpdateBotRequest{
		Label: &newLabel,
		Mode:  &whMode,
	}); err == nil {
		t.Fatal("expected error switching to webhook mode without publicWebhookBase")
	}

	// Bot must remain completely unmutated in polling mode with original label.
	after, err := mgr.GetBot(ctx, bot.ID)
	if err != nil {
		t.Fatalf("GetBot: %v", err)
	}
	if after.Label != "Primary" || after.Mode != ModePolling || !after.Enabled {
		t.Fatalf("failed UpdateBot mutated bot state: %+v", after)
	}
}

func TestSanitizeBotDescriptionUTF8SafeTruncation(t *testing.T) {
	t.Parallel()

	// 200 copies of "ề" (3 bytes each = 600 bytes > 512) must truncate cleanly on UTF-8 rune boundary.
	raw := strings.Repeat("ề", 200)
	got := sanitizeBotDescription(raw, "")
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("expected '...' suffix, got %q", got)
	}
	trimmed := strings.TrimSuffix(got, "...")
	if len(trimmed) > 512 || len(trimmed)%3 != 0 {
		t.Fatalf("UTF-8 rune boundary broken: len=%d", len(trimmed))
	}
}

func TestSendMessageParseModeOmitsTextStyles(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var rawBodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		mu.Lock()
		rawBodies = append(rawBodies, m)
		mu.Unlock()
		out, _ := json.Marshal(map[string]any{
			"ok":     true,
			"result": Message{MessageID: "msg-1", Chat: Chat{ID: "owner-1"}, Text: "hi"},
		})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, srv.Client())
	ctx := t.Context()
	token := "12345:secret"
	styles := []TextStyle{{Offset: 0, Length: 2, Style: "bold"}}

	if _, err := client.SendMessage(ctx, token, SendMessageRequest{
		ChatID:     "owner-1",
		Text:       "Hi",
		ParseMode:  "markdown",
		TextStyles: styles,
	}); err != nil {
		t.Fatalf("SendMessage(markdown + styles): %v", err)
	}

	if _, err := client.SendMessage(ctx, token, SendMessageRequest{
		ChatID:     "owner-1",
		Text:       "Hi",
		TextStyles: styles,
	}); err != nil {
		t.Fatalf("SendMessage(styles only): %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(rawBodies) != 2 {
		t.Fatalf("got %d requests, want 2", len(rawBodies))
	}
	if rawBodies[0]["parse_mode"] != "markdown" {
		t.Fatalf("first request parse_mode = %#v, want markdown", rawBodies[0]["parse_mode"])
	}
	if _, hasStyles := rawBodies[0]["text_styles"]; hasStyles {
		t.Fatalf("parse_mode must omit text_styles from JSON body, got %#v", rawBodies[0])
	}
	if _, hasStyles := rawBodies[1]["text_styles"]; !hasStyles {
		t.Fatalf("expected text_styles when parse_mode is empty, got %#v", rawBodies[1])
	}
}
