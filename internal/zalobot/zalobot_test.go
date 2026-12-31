package zalobot

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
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
	if _, err := client.SendVoice(ctx, token, SendVoiceRequest{ChatID: "owner-1", VoiceURL: "https://audio/v.aac"}); err != nil {
		t.Fatalf("SendVoice: %v", err)
	}
	if _, err := client.SendFile(ctx, token, SendFileRequest{ChatID: "owner-1", FileURL: "https://files/report.pdf"}); err != nil {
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
	styles := []TextStyle{{Start: 0, Len: 2, St: []string{"b"}}}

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

func TestWireJSONGoldenDTOs(t *testing.T) {
	t.Parallel()

	var captured []struct {
		method string
		body   map[string]any
	}
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)

		mu.Lock()
		captured = append(captured, struct {
			method string
			body   map[string]any
		}{method: method, body: decoded})
		mu.Unlock()

		out, _ := json.Marshal(map[string]any{
			"ok":     true,
			"result": Message{MessageID: "out-1", Chat: Chat{ID: "owner-1"}},
		})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, srv.Client())
	ctx := t.Context()
	token := "12345:secret"

	if _, err := client.SendMessage(ctx, token, SendMessageRequest{
		ChatID:           "owner-1",
		Text:             "Hello",
		TextStyles:       []TextStyle{{Start: 0, Len: 5, St: []string{"b", "i"}}},
		ReplyToMessageID: "msg-orig-1",
	}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if _, err := client.SendPhoto(ctx, token, SendPhotoRequest{
		ChatID:           "owner-1",
		Photo:            "https://cdn.example.com/p.png",
		Caption:          "Chart",
		ReplyToMessageID: "msg-orig-2",
	}); err != nil {
		t.Fatalf("SendPhoto: %v", err)
	}
	if _, err := client.SendSticker(ctx, token, SendStickerRequest{
		ChatID:           "owner-1",
		Sticker:          "stk-9",
		ReplyToMessageID: "msg-orig-3",
	}); err != nil {
		t.Fatalf("SendSticker: %v", err)
	}
	if _, err := client.SendVoice(ctx, token, SendVoiceRequest{
		ChatID:           "owner-1",
		VoiceURL:         "https://cdn.example.com/v.aac",
		ReplyToMessageID: "msg-orig-4",
	}); err != nil {
		t.Fatalf("SendVoice: %v", err)
	}
	if _, err := client.SendFile(ctx, token, SendFileRequest{
		ChatID:           "owner-1",
		FileURL:          "https://cdn.example.com/spec.pdf",
		FileName:         "spec.pdf",
		Caption:          "Spec sheet",
		ReplyToMessageID: "msg-orig-5",
	}); err != nil {
		t.Fatalf("SendFile: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 5 {
		t.Fatalf("captured %d requests, want 5", len(captured))
	}

	// sendMessage golden check: text_styles uses start/len/st, plus reply_to_message_id
	msgBody := captured[0].body
	if msgBody["reply_to_message_id"] != "msg-orig-1" {
		t.Fatalf("sendMessage reply_to_message_id = %#v", msgBody["reply_to_message_id"])
	}
	rawStyles, ok := msgBody["text_styles"].([]any)
	if !ok || len(rawStyles) != 1 {
		t.Fatalf("sendMessage text_styles = %#v", msgBody["text_styles"])
	}
	stObj, ok := rawStyles[0].(map[string]any)
	if !ok || stObj["start"] != float64(0) || stObj["len"] != float64(5) {
		t.Fatalf("TextStyle wire shape mismatch: %#v", rawStyles[0])
	}
	if stArr, ok := stObj["st"].([]any); !ok || len(stArr) != 2 || stArr[0] != "b" || stArr[1] != "i" {
		t.Fatalf("TextStyle.st wire shape mismatch: %#v", stObj["st"])
	}

	// sendPhoto / sendSticker reply_to_message_id
	if captured[1].body["reply_to_message_id"] != "msg-orig-2" {
		t.Fatalf("sendPhoto reply_to_message_id = %#v", captured[1].body["reply_to_message_id"])
	}
	if captured[2].body["reply_to_message_id"] != "msg-orig-3" {
		t.Fatalf("sendSticker reply_to_message_id = %#v", captured[2].body["reply_to_message_id"])
	}

	// sendVoice golden check: voice_url + reply_to_message_id
	voiceBody := captured[3].body
	if voiceBody["voice_url"] != "https://cdn.example.com/v.aac" || voiceBody["reply_to_message_id"] != "msg-orig-4" {
		t.Fatalf("sendVoice wire body = %#v", voiceBody)
	}
	if _, legacy := voiceBody["voice"]; legacy {
		t.Fatalf("sendVoice unexpectedly emitted legacy 'voice' key: %#v", voiceBody)
	}

	// sendFile golden check: file_url, file_name, caption, reply_to_message_id
	fileBody := captured[4].body
	if fileBody["file_url"] != "https://cdn.example.com/spec.pdf" ||
		fileBody["file_name"] != "spec.pdf" ||
		fileBody["caption"] != "Spec sheet" ||
		fileBody["reply_to_message_id"] != "msg-orig-5" {
		t.Fatalf("sendFile wire body = %#v", fileBody)
	}
	if _, legacy := fileBody["file"]; legacy {
		t.Fatalf("sendFile unexpectedly emitted legacy 'file' key: %#v", fileBody)
	}
}

func TestMultipartUploadHelpersAndSizeLimits(t *testing.T) {
	t.Parallel()

	type capturedMultipart struct {
		method   string
		fields   map[string]string
		fileKey  string
		fileName string
		fileData []byte
	}
	var mu sync.Mutex
	var uploads []capturedMultipart

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]

		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || !strings.HasPrefix(mediaType, "multipart/form-data") {
			t.Errorf("unexpected Content-Type %q (err=%v)", r.Header.Get("Content-Type"), err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		rec := capturedMultipart{
			method: method,
			fields: make(map[string]string),
		}
		for {
			part, pErr := mr.NextPart()
			if errors.Is(pErr, io.EOF) {
				break
			}
			if pErr != nil {
				t.Errorf("NextPart: %v", pErr)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			b, _ := io.ReadAll(part)
			if part.FileName() != "" {
				rec.fileKey = part.FormName()
				rec.fileName = part.FileName()
				rec.fileData = b
			} else {
				rec.fields[part.FormName()] = string(b)
			}
		}
		mu.Lock()
		uploads = append(uploads, rec)
		mu.Unlock()

		out, _ := json.Marshal(map[string]any{
			"ok":     true,
			"result": Message{MessageID: "up-" + method, Chat: Chat{ID: rec.fields["chat_id"]}},
		})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, srv.Client())
	ctx := t.Context()
	token := "12345:secret"

	pMsg, err := client.SendPhotoBytes(ctx, token, "owner-1", "../../charts/q4.png", []byte("PNGDATA"), "Q4 chart", "reply-1")
	if err != nil || pMsg == nil || pMsg.MessageID != "up-sendPhoto" {
		t.Fatalf("SendPhotoBytes = (%+v, %v)", pMsg, err)
	}
	vMsg, err := client.SendVoiceBytes(ctx, token, "owner-1", "memo.aac", []byte("AACDATA"), "reply-2")
	if err != nil || vMsg == nil || vMsg.MessageID != "up-sendVoice" {
		t.Fatalf("SendVoiceBytes = (%+v, %v)", vMsg, err)
	}
	fMsg, err := client.SendFileBytes(ctx, token, "owner-1", "report.pdf", []byte("PDFDATA"), "Monthly PDF", "reply-3")
	if err != nil || fMsg == nil || fMsg.MessageID != "up-sendFile" {
		t.Fatalf("SendFileBytes = (%+v, %v)", fMsg, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(uploads) != 3 {
		t.Fatalf("got %d multipart uploads, want 3", len(uploads))
	}
	if uploads[0].method != "sendPhoto" || uploads[0].fileKey != "photo" || uploads[0].fileName != "q4.png" ||
		string(uploads[0].fileData) != "PNGDATA" || uploads[0].fields["chat_id"] != "owner-1" ||
		uploads[0].fields["caption"] != "Q4 chart" || uploads[0].fields["reply_to_message_id"] != "reply-1" {
		t.Fatalf("unexpected photo multipart upload: %+v", uploads[0])
	}
	if uploads[1].method != "sendVoice" || uploads[1].fileKey != "voice" || uploads[1].fileName != "memo.aac" ||
		string(uploads[1].fileData) != "AACDATA" || uploads[1].fields["chat_id"] != "owner-1" ||
		uploads[1].fields["reply_to_message_id"] != "reply-2" {
		t.Fatalf("unexpected voice multipart upload: %+v", uploads[1])
	}
	if uploads[2].method != "sendFile" || uploads[2].fileKey != "file" || uploads[2].fileName != "report.pdf" ||
		string(uploads[2].fileData) != "PDFDATA" || uploads[2].fields["chat_id"] != "owner-1" ||
		uploads[2].fields["caption"] != "Monthly PDF" || uploads[2].fields["reply_to_message_id"] != "reply-3" {
		t.Fatalf("unexpected file multipart upload: %+v", uploads[2])
	}

	// Enforce empty payload and per-type byte limits without hitting network.
	if _, err := client.SendPhotoBytes(ctx, token, "owner-1", "a.png", nil, "", ""); err == nil {
		t.Fatal("expected error for empty photo bytes")
	}
	if _, err := client.SendPhotoBytes(ctx, token, "owner-1", "a.png", make([]byte, MaxPhotoUploadBytes+1), "", ""); err == nil {
		t.Fatal("expected error for photo exceeding 15 MiB")
	}
	if _, err := client.SendVoiceBytes(ctx, token, "owner-1", "v.aac", make([]byte, MaxVoiceUploadBytes+1), ""); err == nil {
		t.Fatal("expected error for voice exceeding 16 MiB")
	}
	if _, err := client.SendFileBytes(ctx, token, "owner-1", "f.bin", make([]byte, MaxFileUploadBytes+1), "", ""); err == nil {
		t.Fatal("expected error for file exceeding 25 MiB")
	}
}

func TestFlatMessageFieldsMediaHelpersAndFilters(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		rawJSON   string
		wantPhoto bool
		wantStk   bool
		wantVoice bool
		wantFile  bool
		wantType  string
		wantURL   string
		wantSize  int64
		wantLinks []string
	}{
		{
			name:      "flat photo",
			rawJSON:   `{"message_id":"m1","message_type":"photo","photo_url":"https://cdn.zalo.me/p.jpg","file_size":4200}`,
			wantPhoto: true,
			wantType:  "photo",
			wantURL:   "https://cdn.zalo.me/p.jpg",
			wantSize:  4200,
		},
		{
			name:     "flat sticker",
			rawJSON:  `{"message_id":"m2","message_type":"sticker","sticker_url":"https://cdn.zalo.me/s.webp"}`,
			wantStk:  true,
			wantType: "sticker",
			wantURL:  "https://cdn.zalo.me/s.webp",
		},
		{
			name:      "flat voice",
			rawJSON:   `{"message_id":"m3","message_type":"voice","voice_url":"https://cdn.zalo.me/v.aac","file_size":8192}`,
			wantVoice: true,
			wantType:  "voice",
			wantURL:   "https://cdn.zalo.me/v.aac",
			wantSize:  8192,
		},
		{
			name:     "flat file",
			rawJSON:  `{"message_id":"m4","message_type":"file","file_url":"https://cdn.zalo.me/doc.pdf","file_name":"doc.pdf","file_size":65536}`,
			wantFile: true,
			wantType: "file",
			wantURL:  "https://cdn.zalo.me/doc.pdf",
			wantSize: 65536,
		},
		{
			name:      "flat link",
			rawJSON:   `{"message_id":"m5","message_type":"link","link_url":"https://vazy.dev/release","title":"Vazy Release","description":"Notes","thumbnail_url":"https://vazy.dev/og.png"}`,
			wantLinks: []string{"https://vazy.dev/release"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var msg Message
			if err := json.Unmarshal([]byte(tc.rawJSON), &msg); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			if msg.HasPhoto() != tc.wantPhoto || FilterPhoto(&msg) != tc.wantPhoto {
				t.Fatalf("HasPhoto/FilterPhoto = %t/%t, want %t", msg.HasPhoto(), FilterPhoto(&msg), tc.wantPhoto)
			}
			if msg.HasSticker() != tc.wantStk || FilterSticker(&msg) != tc.wantStk {
				t.Fatalf("HasSticker/FilterSticker = %t/%t, want %t", msg.HasSticker(), FilterSticker(&msg), tc.wantStk)
			}
			if msg.HasVoice() != tc.wantVoice || FilterVoice(&msg) != tc.wantVoice {
				t.Fatalf("HasVoice/FilterVoice = %t/%t, want %t", msg.HasVoice(), FilterVoice(&msg), tc.wantVoice)
			}
			if msg.HasFile() != tc.wantFile || FilterFile(&msg) != tc.wantFile {
				t.Fatalf("HasFile/FilterFile = %t/%t, want %t", msg.HasFile(), FilterFile(&msg), tc.wantFile)
			}
			if tc.wantType != "" {
				ref := msg.PrimaryMediaRef()
				if ref == nil || ref.Type != tc.wantType || ref.URL != tc.wantURL || ref.FileSize != tc.wantSize {
					t.Fatalf("PrimaryMediaRef = %+v, want type=%q url=%q size=%d", ref, tc.wantType, tc.wantURL, tc.wantSize)
				}
			} else if ref := msg.PrimaryMediaRef(); ref != nil {
				t.Fatalf("expected nil PrimaryMediaRef for link-only message, got %+v", ref)
			}
			if links := msg.ExtractLinks(); !slices.Equal(links, tc.wantLinks) {
				t.Fatalf("ExtractLinks = %v, want %v (FilterLink=%t)", links, tc.wantLinks, FilterLink(&msg))
			}
		})
	}
}

func TestForbidden403MapsToErrTransientWrappingAPIError(t *testing.T) {
	t.Parallel()

	t.Run("json error_code 403", func(t *testing.T) {
		t.Parallel()
		client := NewClient("https://bot-api.zaloplatforms.com", &http.Client{
			Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Body:       io.NopCloser(strings.NewReader(`{"ok":false,"error_code":403,"description":"temporary access deny for /bot123:tok/"}`)),
					Header:     make(http.Header),
				}, nil
			}),
		})
		_, err := client.GetMe(t.Context(), "123:tok")
		if !errors.Is(err, ErrTransient) {
			t.Fatalf("expected ErrTransient, got %v", err)
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("expected wrapped *APIError, got %T (%v)", err, err)
		}
		if apiErr.ErrorCode != http.StatusForbidden || apiErr.HTTPStatus != http.StatusForbidden {
			t.Fatalf("unexpected APIError codes: %+v", apiErr)
		}
		if strings.Contains(apiErr.Description, "123:tok") {
			t.Fatalf("bot token leaked in APIError description: %q", apiErr.Description)
		}
	})

	t.Run("plain text http 403", func(t *testing.T) {
		t.Parallel()
		client := NewClient("https://bot-api.zaloplatforms.com", &http.Client{
			Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Body:       io.NopCloser(strings.NewReader("Forbidden")),
					Header:     make(http.Header),
				}, nil
			}),
		})
		_, err := client.GetMe(t.Context(), "123:tok")
		if !errors.Is(err, ErrTransient) {
			t.Fatalf("expected ErrTransient, got %v", err)
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.HTTPStatus != http.StatusForbidden {
			t.Fatalf("expected wrapped *APIError with 403, got %v", err)
		}
	})
}

type captureSlogHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *captureSlogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *captureSlogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.records = append(h.records, r.Clone())
	h.mu.Unlock()
	return nil
}
func (h *captureSlogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureSlogHandler) WithGroup(string) slog.Handler      { return h }

func TestUnsupportedMessageEventLogsAtInfoLevel(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "unsupported.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	logHandler := &captureSlogHandler{}
	logger := slog.New(logHandler)

	mgr, err := NewManager(db, vault, NewClient("https://bot-api.zaloplatforms.com", nil), "", logger)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	mgr.processUpdate(ctx, "bot-test-1", Update{
		EventName: "message.unsupported.received",
		Message: &Message{
			MessageID: "u-unsup-1",
			From:      User{ID: "owner-1"},
			Chat:      Chat{ID: "owner-1", ChatType: "PRIVATE"},
			Text:      "raw secret payload",
		},
	})

	logHandler.mu.Lock()
	defer logHandler.mu.Unlock()
	if len(logHandler.records) != 1 {
		t.Fatalf("expected 1 log record, got %d", len(logHandler.records))
	}
	rec := logHandler.records[0]
	if rec.Level != slog.LevelInfo {
		t.Fatalf("log level = %v, want %v", rec.Level, slog.LevelInfo)
	}
	attrs := make(map[string]string)
	rec.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()
		return true
	})
	if attrs["bot_id"] != "bot-test-1" || attrs["event_name"] != "message.unsupported.received" {
		t.Fatalf("unexpected log attrs: %+v", attrs)
	}
	if _, leaked := attrs["text"]; leaked {
		t.Fatalf("unexpected text attribute in unsupported log: %+v", attrs)
	}
}
