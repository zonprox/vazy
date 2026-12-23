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

func TestFlexibleMediaRefAndMessageHelpers(t *testing.T) {
	t.Parallel()

	raw := `{
		"message_id": "msg-1",
		"from": {"id": "owner-1", "display_name": "Owner"},
		"chat": {"id": "owner-1", "chat_type": "private"},
		"date": 1700000000,
		"caption": "Check https://example.com/a and https://vazy.dev/b.",
		"photo": "https://cdn.zaloplatforms.com/photo.jpg",
		"voice": {"url": "https://cdn.zaloplatforms.com/voice.aac", "file_id": "v-1", "file_name": "note.aac", "file_size": 4096, "mime_type": "audio/aac"},
		"sticker": "stk-99",
		"file": null,
		"attachments": [
			{"type": "file", "url": "https://cdn.zaloplatforms.com/spec.pdf", "file_name": "spec.pdf", "file_size": 1024, "mime_type": "application/pdf"},
			{"type": "link", "url": "https://example.com/a"}
		]
	}`

	var msg Message
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		t.Fatalf("json.Unmarshal Message: %v", err)
	}

	if got := msg.EffectiveText(); got != "Check https://example.com/a and https://vazy.dev/b." {
		t.Fatalf("EffectiveText = %q", got)
	}
	if !msg.HasPhoto() || !msg.HasVoice() || !msg.HasSticker() || !msg.HasFile() {
		t.Fatalf("expected all media flags true: photo=%t voice=%t sticker=%t file=%t", msg.HasPhoto(), msg.HasVoice(), msg.HasSticker(), msg.HasFile())
	}
	if msg.Photo.EffectiveURL() != "https://cdn.zaloplatforms.com/photo.jpg" {
		t.Fatalf("Photo.EffectiveURL = %q", msg.Photo.EffectiveURL())
	}
	if msg.Sticker.FileID != "stk-99" || msg.Sticker.EffectiveURL() != "" {
		t.Fatalf("unexpected sticker FlexibleMediaRef: %+v", msg.Sticker)
	}

	links := msg.ExtractLinks()
	if len(links) != 2 || links[0] != "https://example.com/a" || links[1] != "https://vazy.dev/b" {
		t.Fatalf("ExtractLinks = %v, want 2 deduplicated URLs", links)
	}

	ref := msg.PrimaryMediaRef()
	if ref == nil || ref.Type != "voice" || ref.URL != "https://cdn.zaloplatforms.com/voice.aac" || ref.FileName != "note.aac" {
		t.Fatalf("PrimaryMediaRef = %+v", ref)
	}
	if got := msg.PrimaryMediaURL(); got != "https://cdn.zaloplatforms.com/voice.aac" {
		t.Fatalf("PrimaryMediaURL = %q", got)
	}

	// Verify file object form & Fallback FileName
	rawFile := `{
		"message_id": "msg-2",
		"file": {"file_id": "f-123", "file_size": 2048},
		"file_name": "notes.txt"
	}`
	var fileMsg Message
	if err := json.Unmarshal([]byte(rawFile), &fileMsg); err != nil {
		t.Fatalf("json.Unmarshal fileMsg: %v", err)
	}
	fRef := fileMsg.PrimaryMediaRef()
	if fRef == nil || fRef.Type != "file" || fRef.FileID != "f-123" || fRef.FileName != "notes.txt" {
		t.Fatalf("fileMsg PrimaryMediaRef = %+v", fRef)
	}
}

func TestComposableFiltersAllEightTypes(t *testing.T) {
	t.Parallel()

	textMsg := &Message{Text: "hello world"}
	cmdMsg := &Message{Text: "/status@vazy_bot"}
	photoMsg := &Message{Photo: FlexibleMediaRef{URL: "https://cdn.zalo.me/a.png"}}
	stickerMsg := &Message{Sticker: FlexibleMediaRef{FileID: "stk-1"}}
	voiceMsg := &Message{Voice: FlexibleMediaRef{URL: "https://cdn.zalo.me/v.aac"}}
	fileMsg := &Message{File: FlexibleMediaRef{URL: "https://cdn.zalo.me/f.pdf"}}
	linkMsg := &Message{Text: "see https://vazy.dev/docs"}

	if !FilterAll(textMsg) || FilterAll(nil) {
		t.Fatal("FilterAll failed")
	}
	if !FilterText(textMsg) || FilterText(photoMsg) {
		t.Fatal("FilterText failed")
	}
	if !FilterCommand(cmdMsg) || FilterCommand(textMsg) {
		t.Fatal("FilterCommand failed")
	}
	if !FilterPhoto(photoMsg) || FilterPhoto(textMsg) {
		t.Fatal("FilterPhoto failed")
	}
	if !FilterSticker(stickerMsg) || FilterSticker(textMsg) {
		t.Fatal("FilterSticker failed")
	}
	if !FilterVoice(voiceMsg) || FilterVoice(textMsg) {
		t.Fatal("FilterVoice failed")
	}
	if !FilterFile(fileMsg) || FilterFile(textMsg) {
		t.Fatal("FilterFile failed")
	}
	if !FilterLink(linkMsg) || FilterLink(textMsg) {
		t.Fatal("FilterLink failed")
	}

	nlFilter := FilterText.And(FilterCommand.Not())
	if !nlFilter(textMsg) || nlFilter(cmdMsg) {
		t.Fatal("FilterText.And(FilterCommand.Not()) failed")
	}
	mediaOrLink := FilterPhoto.Or(FilterVoice).Or(FilterLink)
	if !mediaOrLink(photoMsg) || !mediaOrLink(voiceMsg) || !mediaOrLink(linkMsg) || mediaOrLink(stickerMsg) {
		t.Fatal("Filter.Or combinator failed")
	}
	if !Not(FilterCommand)(textMsg) || Not(FilterCommand)(cmdMsg) {
		t.Fatal("Not(FilterCommand) failed")
	}
}

func TestRouterFirstMatchWinsHelpMinArgsAndReplyHelpers(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "router.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	var mu sync.Mutex
	var calls []string
	var sentBodies []string
	var return429 atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]
		raw, _ := io.ReadAll(r.Body)

		if return429.Load() && method != "getMe" && method != "setWebhook" && method != "deleteWebhook" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"quota exceeded"}`))
			return
		}

		mu.Lock()
		calls = append(calls, method)
		sentBodies = append(sentBodies, string(raw))
		mu.Unlock()

		var res any
		switch method {
		case "getMe":
			res = BotInfo{ID: "bot-r", AccountName: "RouterBot", AccountType: "BOT"}
		case "setWebhook", "deleteWebhook", "sendChatAction":
			res = true
		default:
			res = Message{MessageID: "out-1", Chat: Chat{ID: "owner-1"}}
		}
		out, _ := json.Marshal(map[string]any{"ok": true, "result": res})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, NewClient(srv.URL, srv.Client()), "https://vazy.example.com", nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	var hitOrder []string
	router := NewRouter()
	router.RegisterCommand(CommandSpec{
		Name:    "approve",
		Aliases: []string{"a"},
		Usage:   "/approve <short_code>",
		Summary: "Approve a pending draft",
		MinArgs: 1,
		Handler: func(ctx context.Context, c *CallbackContext) error {
			mu.Lock()
			hitOrder = append(hitOrder, "cmd:"+c.Command+":"+strings.Join(c.Args, ",")+":"+c.RawArgs)
			mu.Unlock()
			if err := c.SendTyping(ctx); err != nil {
				return err
			}
			if err := c.SendUploadPhoto(ctx); err != nil {
				return err
			}
			if err := c.ReplyPhoto(ctx, "https://cdn.example.com/p.png", "Preview"); err != nil {
				return err
			}
			if err := c.ReplySticker(ctx, "stk-1"); err != nil {
				return err
			}
			if err := c.ReplyVoice(ctx, "https://cdn.example.com/v.aac"); err != nil {
				return err
			}
			if err := c.ReplyFile(ctx, "https://cdn.example.com/f.pdf"); err != nil {
				return err
			}
			if err := c.ReplyText(ctx, "plain ok"); err != nil {
				return err
			}
			// Exercise UTF-16 chunking through CallbackContext.ReplyMarkdown
			longReply := strings.Repeat("Xin chào 🚀 kiểm tra giới hạn 2000 ký tự. ", 60)
			return c.ReplyMarkdown(ctx, longReply)
		},
	})
	router.RegisterMessage(FilterVoice, func(ctx context.Context, c *CallbackContext) error {
		mu.Lock()
		hitOrder = append(hitOrder, "voice-first")
		mu.Unlock()
		return c.ReplyText(ctx, "voice handled")
	})
	router.RegisterMessage(FilterAll, func(ctx context.Context, c *CallbackContext) error {
		mu.Lock()
		hitOrder = append(hitOrder, "catch-all")
		mu.Unlock()
		return c.ReplyText(ctx, "catch-all")
	})
	mgr.SetRouter(router)

	bot, err := mgr.CreateBot(t.Context(), CreateBotRequest{
		Label:         "Router Test Bot",
		BotToken:      "111:router-tok",
		Mode:          ModeWebhook,
		OwnerIDs:      []string{"owner-1"},
		WebhookSecret: strings.Repeat("s", 20),
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	// 1. Test /approve@RouterBot alias with @botname stripping & RawArgs + all reply helpers
	mgr.processUpdate(t.Context(), bot.ID, Update{
		EventName: "message.text.received",
		Message: &Message{
			MessageID: "m1",
			From:      User{ID: "owner-1"},
			Chat:      Chat{ID: "owner-1"},
			Text:      "/a@RouterBot   CODE42  extra ",
		},
	})

	// 2. Test MinArgs validation on /approve with missing argument
	mgr.processUpdate(t.Context(), bot.ID, Update{
		EventName: "message.text.received",
		Message: &Message{
			MessageID: "m2",
			From:      User{ID: "owner-1"},
			Chat:      Chat{ID: "owner-1"},
			Text:      "/approve",
		},
	})

	// 3. Test auto-generated /help and /start
	mgr.processUpdate(t.Context(), bot.ID, Update{
		EventName: "message.text.received",
		Message: &Message{
			MessageID: "m3",
			From:      User{ID: "owner-1"},
			Chat:      Chat{ID: "owner-1"},
			Text:      "/start approve",
		},
	})

	// 4. Test first-match-wins for FilterVoice before FilterAll
	mgr.processUpdate(t.Context(), bot.ID, Update{
		EventName: "message.voice.received",
		Message: &Message{
			MessageID: "m4",
			From:      User{ID: "owner-1"},
			Chat:      Chat{ID: "owner-1"},
			Voice:     FlexibleMediaRef{URL: "https://cdn.example.com/in.aac"},
		},
	})

	mu.Lock()
	gotHits := append([]string(nil), hitOrder...)
	gotCalls := append([]string(nil), calls...)
	gotBodies := strings.Join(sentBodies, "\n")
	mu.Unlock()

	if len(gotHits) != 2 || gotHits[0] != "cmd:/a:CODE42,extra:CODE42  extra" || gotHits[1] != "voice-first" {
		t.Fatalf("unexpected hitOrder: %v", gotHits)
	}
	for _, wantMethod := range []string{"sendChatAction", "sendPhoto", "sendSticker", "sendVoice", "sendFile", "sendMessage"} {
		if !strings.Contains(strings.Join(gotCalls, ","), wantMethod) {
			t.Fatalf("expected %s to be called, got %v", wantMethod, gotCalls)
		}
	}
	if !strings.Contains(gotBodies, "Usage: `/approve <short_code>`") {
		t.Fatalf("expected MinArgs usage hint in sentBodies:\n%s", gotBodies)
	}
	if !strings.Contains(gotBodies, "Approve a pending draft") {
		t.Fatalf("expected auto-generated /start approve help in sentBodies:\n%s", gotBodies)
	}

	// Verify UTF-16 chunking happened & monthly quota incremented
	updatedBot, err := mgr.GetBot(t.Context(), bot.ID)
	if err != nil || updatedBot.MonthlySentCount < 9 {
		t.Fatalf("expected MonthlySentCount >= 9 across media + chunked replies, got (%+v, %v)", updatedBot, err)
	}
	var msgReq SendMessageRequest
	for _, line := range sentBodies {
		if strings.Contains(line, "Xin chào") && json.Unmarshal([]byte(line), &msgReq) == nil {
			if u16 := len(utf16.Encode([]rune(msgReq.Text))); u16 > MaxMessageUTF16Len || u16 == 0 {
				t.Fatalf("chunked reply UTF-16 len = %d, want 1..%d", u16, MaxMessageUTF16Len)
			}
		}
	}

	// 5. Verify 429 on SendPhoto sets StatusQuotaPaused
	return429.Store(true)
	if err := mgr.SendPhoto(t.Context(), bot.ID, SendPhotoRequest{ChatID: "owner-1", Photo: "https://cdn.example.com/p.png"}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded on 429 SendPhoto, got %v", err)
	}
	pausedBot, err := mgr.GetBot(t.Context(), bot.ID)
	if err != nil || pausedBot.Status != StatusQuotaPaused {
		t.Fatalf("expected StatusQuotaPaused after 429 SendPhoto, got (%+v, %v)", pausedBot, err)
	}
}

func TestRouterZeroTrustAllowlistRejectsUnauthorizedMediaAndCommandsSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "allowlist.db"))
		if err != nil {
			t.Fatalf("storage.Open: %v", err)
		}
		defer func() { _ = db.Close() }()

		vault, err := storage.NewVault(db, testMasterKey())
		if err != nil {
			t.Fatalf("NewVault: %v", err)
		}

		apiClient := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/getMe"):
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{"id":"bot-zt","account_name":"ZTBot","account_type":"BOT"}}`)),
						Header:     make(http.Header),
					}, nil
				case strings.HasSuffix(r.URL.Path, "/setWebhook"), strings.HasSuffix(r.URL.Path, "/deleteWebhook"):
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
						Header:     make(http.Header),
					}, nil
				default:
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":"m-out"}}`)),
						Header:     make(http.Header),
					}, nil
				}
			}),
		}

		mgr, err := NewManager(db, vault, NewClient("https://bot-api.zaloplatforms.com", apiClient), "https://vazy.example.com", nil)
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		if err := mgr.Start(t.Context()); err != nil {
			t.Fatalf("mgr.Start: %v", err)
		}
		defer func() { _ = mgr.Stop(t.Context()) }()

		var routerInvocations atomic.Int32
		router := NewRouter()
		router.RegisterCommand(CommandSpec{
			Name: "status",
			Handler: func(ctx context.Context, c *CallbackContext) error {
				routerInvocations.Add(1)
				return c.ReplyText(ctx, "ok")
			},
		})
		router.RegisterMessage(FilterAll, func(ctx context.Context, c *CallbackContext) error {
			routerInvocations.Add(1)
			return c.ReplyText(ctx, "media ok")
		})
		mgr.SetRouter(router)

		secret := strings.Repeat("z", 20)
		bot, err := mgr.CreateBot(t.Context(), CreateBotRequest{
			Label:         "ZT Bot",
			BotToken:      "222:zt-tok",
			Mode:          ModeWebhook,
			OwnerIDs:      []string{"owner-999"},
			WebhookSecret: secret,
		})
		if err != nil {
			t.Fatalf("CreateBot: %v", err)
		}

		unauthorizedPayloads := []Update{
			{
				EventName: "message.text.received",
				Message:   &Message{MessageID: "u-cmd", From: User{ID: "attacker-1"}, Chat: Chat{ID: "attacker-1"}, Text: "/status"},
			},
			{
				EventName: "message.photo.received",
				Message:   &Message{MessageID: "u-photo", From: User{ID: "attacker-2"}, Chat: Chat{ID: "attacker-2"}, Photo: FlexibleMediaRef{URL: "https://evil.example/a.jpg"}},
			},
			{
				EventName: "message.voice.received",
				Message:   &Message{MessageID: "u-voice", From: User{ID: "attacker-3"}, Chat: Chat{ID: "attacker-3"}, Voice: FlexibleMediaRef{URL: "https://evil.example/v.aac"}},
			},
			{
				EventName: "message.file.received",
				Message:   &Message{MessageID: "u-file", From: User{ID: "attacker-4"}, Chat: Chat{ID: "attacker-4"}, File: FlexibleMediaRef{URL: "https://evil.example/f.txt"}},
			},
		}

		for _, upd := range unauthorizedPayloads {
			body, _ := json.Marshal(upd)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/zalobot/"+bot.ID, bytes.NewReader(body))
			req.Header.Set(WebhookSecretHeader, secret)
			rec := httptest.NewRecorder()
			mgr.ServeWebhook(rec, req, bot.ID)
			if rec.Code != http.StatusOK {
				t.Fatalf("webhook ack = %d, want 200", rec.Code)
			}
		}

		synctest.Wait()
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()

		if got := routerInvocations.Load(); got != 0 {
			t.Fatalf("router was invoked %d times for unauthorized senders, want 0", got)
		}

		var auditCount int
		if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'zalobot.unauthorized_sender'`).Scan(&auditCount); err != nil || auditCount != 4 {
			t.Fatalf("unauthorized_sender auditCount = (%d, %v), want 4", auditCount, err)
		}

		// Now verify an authorized owner non-text voice update reaches FilterAll/Router cleanly.
		authBody, _ := json.Marshal(Update{
			EventName: "message.voice.received",
			Message: &Message{
				MessageID: "ok-voice",
				From:      User{ID: "owner-999"},
				Chat:      Chat{ID: "owner-999"},
				Voice:     FlexibleMediaRef{URL: "https://cdn.zaloplatforms.com/voice.aac"},
			},
		})
		authReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/zalobot/"+bot.ID, bytes.NewReader(authBody))
		authReq.Header.Set(WebhookSecretHeader, secret)
		authRec := httptest.NewRecorder()
		mgr.ServeWebhook(authRec, authReq, bot.ID)
		if authRec.Code != http.StatusOK {
			t.Fatalf("auth webhook ack = %d, want 200", authRec.Code)
		}

		synctest.Wait()
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()

		if got := routerInvocations.Load(); got != 1 {
			t.Fatalf("router invocations after authorized voice = %d, want 1", got)
		}
	})
}
