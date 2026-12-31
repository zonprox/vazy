package ai

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json/v2"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"vazy/internal/approval"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

type stealthFakeZaloMgr struct {
	fakeZaloMgr
	stealthMu sync.Mutex
	stealth   zalo.ChatStealthPolicy
	stealths  []zalo.ChatStealthPolicy
}

func (f *stealthFakeZaloMgr) SetChatStealthPolicy(p zalo.ChatStealthPolicy) {
	f.stealthMu.Lock()
	f.stealth = p
	f.stealths = append(f.stealths, p)
	f.stealthMu.Unlock()
}

type unsupportedTranscribeProvider struct {
	fakeProvider
}

func (u *unsupportedTranscribeProvider) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "", fmt.Errorf("%w: active provider cannot transcribe audio", ErrUnsupportedOperation)
}

func mustBotTestCert(t *testing.T, dnsName string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{dnsName},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return cert, pool
}

func TestAgentRegisterBotRoutesAllCommandsAndMediaWorkflows(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	tmpDir := t.TempDir()
	db, err := storage.Open(ctx, filepath.Join(tmpDir, "bot_routes.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 7)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	mediaBackend, err := mediavault.NewLocalBackend(filepath.Join(tmpDir, "media"))
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	mediaVault, err := mediavault.NewVault(masterKey, mediaBackend, mediaBackend.TempDir())
	if err != nil {
		t.Fatalf("mediavault.NewVault: %v", err)
	}
	storageSvc, err := storage.NewStorageService(db, storage.StorageServiceOptions{
		Backend: mediaBackend,
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	// Seed a Zalo account, active scopes, recalled message, and media blobs (1 evictable, 1 protected recalled).
	now := time.Now().UTC()
	nowSec := now.Unix()
	nowMs := now.UnixMilli()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO admin_accounts (id, username, display_name, password_hash, preferred_locale, created_at, updated_at)
		VALUES (1, 'admin', 'Admin', 'hash', 'en', ?, ?)
	`, nowSec, nowSec); err != nil {
		t.Fatalf("seed admin_account: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES ('acct-1', 'uid-self', 'WorkZalo', 'imei-1', 'ua-1', 'connected', 1, ?, ?)
	`, nowSec, nowSec); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, updated_at)
		VALUES ('acct-1', 'thread-vip', 'user', 'Alice VIP', ?)
	`, nowSec); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO messages (
			id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
			msg_type, content_text, is_self, is_bot_sent, is_recalled, recalled_at, recalled_by, recall_preserved, sent_at, created_at
		) VALUES (
			'msg-rec-1', 'acct-1', 'thread-vip', 'zm-rec-1', 'cm-rec-1', 'uid-alice', 'Alice VIP',
			'chat.text', 'Confidential quote 150M VND', 0, 0, 1, ?, 'uid-alice', 1, ?, ?
		)
	`, nowMs, nowMs-5000, nowSec-5); err != nil {
		t.Fatalf("seed recalled message: %v", err)
	}

	// Store 2 blobs in MediaVault (1 old unprotected image, 1 recalled-pinned image).
	oldSealed, err := mediaVault.SealStream(ctx, "acct-1", strings.NewReader("old-image-bytes"))
	if err != nil {
		t.Fatalf("SealStream old blob: %v", err)
	}
	recSealed, err := mediaVault.SealStream(ctx, "acct-1", strings.NewReader("recalled-image-bytes"))
	if err != nil {
		t.Fatalf("SealStream recalled blob: %v", err)
	}
	oldCreated := nowSec - 40*86400
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type,
			byte_size, storage_backend, storage_key, status, pinned_recall, created_at, last_accessed_at, expires_at
		) VALUES
		('blob-old', 'acct-1', ?, 'hashold', 'https://cdn.zadn.vn/old.png', 'image', 'image/png', ?, 'local', ?, 'stored', 0, ?, ?, ?),
		('blob-rec', 'acct-1', ?, 'hashrec', 'https://cdn.zadn.vn/rec.png', 'image', 'image/png', ?, 'local', ?, 'stored', 1, ?, ?, 0)
	`, oldSealed.SHA256, oldSealed.PlaintextSize, oldSealed.StorageKey, oldCreated, oldCreated, nowSec-3600,
		recSealed.SHA256, recSealed.PlaintextSize, recSealed.StorageKey, oldCreated, oldCreated); err != nil {
		t.Fatalf("seed media_blobs: %v", err)
	}

	// Seed HTTPS CDN server for SSRF-hardened media fetch tests (voice/photo/file).
	cert, pool := mustBotTestCert(t, "cdn.zaloplatforms.com")
	mediaCDN := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/voice.ogg":
			w.Header().Set("Content-Type", "audio/ogg")
			_, _ = w.Write([]byte("OggS\x00\x02voice-payload-bytes"))
		case "/photo.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D})
		case "/policy.txt":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("Vazy Q4 pricing sheet: Enterprise tier is 1200 USD per year."))
		default:
			http.NotFound(w, r)
		}
	}))
	mediaCDN.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	mediaCDN.StartTLS()
	defer mediaCDN.Close()

	cdnAddr := mediaCDN.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			if host == "cdn.zaloplatforms.com" {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
		DialAddr: func(dCtx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(dCtx, network, cdnAddr)
		},
	})

	// Capture Bot API outbound replies.
	var botMu sync.Mutex
	var botMessages []zalobot.SendMessageRequest
	var botActions []string
	botAPISrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]
		raw, _ := io.ReadAll(r.Body)

		var result any
		switch method {
		case "getMe":
			result = zalobot.BotInfo{ID: "bot-ai", AccountName: "VazyOps", AccountType: "BOT"}
		case "setWebhook", "deleteWebhook":
			result = true
		case "sendChatAction":
			botMu.Lock()
			botActions = append(botActions, string(raw))
			botMu.Unlock()
			result = true
		case "sendMessage":
			var req zalobot.SendMessageRequest
			_ = json.Unmarshal(raw, &req)
			botMu.Lock()
			botMessages = append(botMessages, req)
			botMu.Unlock()
			result = zalobot.Message{MessageID: "out-" + uuid.NewV7().String(), Chat: zalobot.Chat{ID: req.ChatID}, Text: req.Text}
		default:
			http.NotFound(w, r)
			return
		}
		out, _ := json.Marshal(map[string]any{"ok": true, "result": result})
		_, _ = w.Write(out)
	}))
	defer botAPISrv.Close()

	botMgr, err := zalobot.NewManager(db, vault, zalobot.NewClient(botAPISrv.URL, botAPISrv.Client()), "https://vazy.example.com", nil)
	if err != nil {
		t.Fatalf("zalobot.NewManager: %v", err)
	}
	if err := botMgr.Start(ctx); err != nil {
		t.Fatalf("botMgr.Start: %v", err)
	}
	defer func() { _ = botMgr.Stop(ctx) }()

	zaloMgr := &stealthFakeZaloMgr{}
	policyEng, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	copilotMode := policy.ModeCopilot
	if _, err := policyEng.UpsertScope(ctx, "acct-1", "thread-vip", policy.ScopeUpdate{Mode: &copilotMode}); err != nil {
		t.Fatalf("UpsertScope: %v", err)
	}
	if _, err := policyEng.TriggerTakeover(ctx, "acct-1", "thread-vip", "user", 30*time.Minute); err != nil {
		t.Fatalf("TriggerTakeover: %v", err)
	}

	taskSvc, err := task.NewService(db, zaloMgr, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	approvals, err := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	registry, err := NewRegistry(ctx, db, vault, "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	prov := &fakeProvider{
		reasonResponses: []ReasonResponse{
			{Text: "Voice answered: meeting confirmed."},
			{Text: "Photo acknowledged: clean screenshot."},
			{Text: "NL reply: all tasks on track."},
		},
	}
	registry.SetOverrideProvider(prov)

	var wsMu sync.Mutex
	var wsEvents []RealtimeEvent
	agent, err := NewAgent(db, registry, policyEng, approvals, taskSvc, zaloMgr, botMgr, NewMediaProcessor(fetcher, nil), nil, AgentConfig{
		EventSink: func(ev RealtimeEvent) {
			wsMu.Lock()
			wsEvents = append(wsEvents, ev)
			wsMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}

	var invalidatedMu sync.Mutex
	var invalidated []string
	agent.RegisterBotRoutes(botMgr, BotRouteDeps{
		Storage: storageSvc,
		InvalidateChatSettings: func(accountID string) {
			invalidatedMu.Lock()
			invalidated = append(invalidated, accountID)
			invalidatedMu.Unlock()
		},
	})

	secret := strings.Repeat("k", 20)
	bot, err := botMgr.CreateBot(ctx, zalobot.CreateBotRequest{
		Label:         "Owner Bot",
		BotToken:      "555:ai-tok",
		Mode:          zalobot.ModeWebhook,
		OwnerIDs:      []string{"owner-1"},
		WebhookSecret: secret,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	sendWebhook := func(msg zalobot.Message) {
		msg.From = zalobot.User{ID: "owner-1"}
		msg.Chat = zalobot.Chat{ID: "owner-1"}
		body, _ := json.Marshal(zalobot.Update{EventName: "message.received", Message: &msg})
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhooks/zalobot/"+bot.ID, strings.NewReader(string(body)))
		req.Header.Set(zalobot.WebhookSecretHeader, secret)
		rec := httptest.NewRecorder()
		botMgr.ServeWebhook(rec, req, bot.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("webhook status = %d, want 200", rec.Code)
		}
	}

	waitMessages := func(want int) []zalobot.SendMessageRequest {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			botMu.Lock()
			n := len(botMessages)
			cp := append([]zalobot.SendMessageRequest(nil), botMessages...)
			botMu.Unlock()
			if n >= want {
				return cp
			}
			time.Sleep(10 * time.Millisecond)
		}
		botMu.Lock()
		defer botMu.Unlock()
		t.Fatalf("timed out waiting for %d bot replies, got %d: %+v", want, len(botMessages), botMessages)
		return nil
	}

	// 1. /help
	sendWebhook(zalobot.Message{MessageID: "m-help", Text: "/help"})
	msgs := waitMessages(1)
	if !strings.Contains(msgs[0].Text, "/stealth") || !strings.Contains(msgs[0].Text, "/cleanup") {
		t.Fatalf("/help missing expected commands:\n%s", msgs[0].Text)
	}

	// 2. /stealth seen -> toggles BlockSeen in SQLite, zaloMgr, InvalidateChatSettings, and WS settings.chat_updated
	sendWebhook(zalobot.Message{MessageID: "m-stealth", Text: "/stealth seen"})
	msgs = waitMessages(2)
	if !strings.Contains(msgs[1].Text, "Block Seen: `on`") {
		t.Fatalf("unexpected /stealth reply: %s", msgs[1].Text)
	}
	zaloMgr.stealthMu.Lock()
	gotStealth := zaloMgr.stealth
	zaloMgr.stealthMu.Unlock()
	if !gotStealth.BlockSeen || gotStealth.BlockTyping {
		t.Fatalf("unexpected zaloMgr stealth policy: %+v", gotStealth)
	}
	invalidatedMu.Lock()
	invCount := len(invalidated)
	invalidatedMu.Unlock()
	if invCount != 1 {
		t.Fatalf("InvalidateChatSettings called %d times, want 1", invCount)
	}
	wsMu.Lock()
	hasChatUpdated := false
	for _, ev := range wsEvents {
		if ev.Type == "settings.chat_updated" {
			hasChatUpdated = true
			break
		}
	}
	wsMu.Unlock()
	if !hasChatUpdated {
		t.Fatal("expected settings.chat_updated WS event after /stealth seen")
	}

	// 3. /status includes accounts, Copilot count, stealth flags, and storage summary
	sendWebhook(zalobot.Message{MessageID: "m-status", Text: "/status"})
	msgs = waitMessages(3)
	if !strings.Contains(msgs[2].Text, "WorkZalo") || !strings.Contains(msgs[2].Text, "Copilot `1`") || !strings.Contains(msgs[2].Text, "seen=on") {
		t.Fatalf("unexpected /status reply:\n%s", msgs[2].Text)
	}

	// 4. /resume thread-vip clears takeover cooldown immediately
	sendWebhook(zalobot.Message{MessageID: "m-resume", Text: "/resume thread-vip"})
	msgs = waitMessages(4)
	if !strings.Contains(msgs[3].Text, "Resumed AI on `thread-vip`") {
		t.Fatalf("unexpected /resume reply: %s", msgs[3].Text)
	}
	evalRes, evalErr := policyEng.EvaluateIncoming(ctx, zalo.IncomingEvent{
		AccountID: "acct-1", ThreadID: "thread-vip", ThreadType: "user", ZaloMsgID: "zm-after-resume", Text: "Hi",
	})
	if evalErr != nil || evalRes.Action != policy.ActionCopilot {
		t.Fatalf("EvaluateIncoming after /resume = (%+v, %v), want ActionCopilot", evalRes, evalErr)
	}

	// 5. /storage and /cleanup images --dry-run (protects recalled blob!)
	sendWebhook(zalobot.Message{MessageID: "m-storage", Text: "/storage"})
	msgs = waitMessages(5)
	if !strings.Contains(msgs[4].Text, "Saved Media:") || !strings.Contains(msgs[4].Text, "Protected Recalled: 1") {
		t.Fatalf("unexpected /storage reply:\n%s", msgs[4].Text)
	}

	sendWebhook(zalobot.Message{MessageID: "m-cleanup-dry", Text: "/cleanup images days=30 --dry-run"})
	msgs = waitMessages(6)
	if !strings.Contains(msgs[5].Text, "Cleanup Preview (Dry Run)") || !strings.Contains(msgs[5].Text, "Media items to remove: `1`") {
		t.Fatalf("unexpected /cleanup --dry-run reply:\n%s", msgs[5].Text)
	}
	// Verify blob-old and blob-rec are still stored after dry-run
	var storedCount int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM media_blobs WHERE status = 'stored'`).Scan(&storedCount); err != nil || storedCount != 2 {
		t.Fatalf("expected 2 stored blobs after dry-run, got %d (err=%v)", storedCount, err)
	}

	// 6. /recalled
	sendWebhook(zalobot.Message{MessageID: "m-recalled", Text: "/recalled 5"})
	msgs = waitMessages(7)
	if !strings.Contains(msgs[6].Text, "Alice VIP") || !strings.Contains(msgs[6].Text, "Confidential quote 150M VND") {
		t.Fatalf("unexpected /recalled reply:\n%s", msgs[6].Text)
	}

	// 7. FilterVoice -> SSRF-safe Fetch -> Transcribe -> StudioChat -> ReplyMarkdown
	sendWebhook(zalobot.Message{
		MessageID: "m-voice",
		Voice:     zalobot.FlexibleMediaRef{URL: "https://cdn.zaloplatforms.com/voice.ogg"},
	})
	msgs = waitMessages(8)
	if !strings.Contains(msgs[7].Text, "Voice answered: meeting confirmed.") {
		t.Fatalf("unexpected voice workflow reply: %s", msgs[7].Text)
	}

	// 8. FilterPhoto -> SSRF-safe Fetch -> StudioChat -> ReplyMarkdown
	sendWebhook(zalobot.Message{
		MessageID: "m-photo",
		Caption:   "Check this invoice",
		Photo:     zalobot.FlexibleMediaRef{URL: "https://cdn.zaloplatforms.com/photo.png"},
	})
	msgs = waitMessages(9)
	if !strings.Contains(msgs[8].Text, "Photo acknowledged: clean screenshot.") {
		t.Fatalf("unexpected photo workflow reply: %s", msgs[8].Text)
	}

	// 9. FilterFile -> SSRF-safe Fetch -> IndexKBDocument -> ReplyMarkdown
	sendWebhook(zalobot.Message{
		MessageID: "m-file",
		File:      zalobot.FlexibleMediaRef{URL: "https://cdn.zaloplatforms.com/policy.txt", FileName: "policy.txt"},
	})
	msgs = waitMessages(10)
	if !strings.Contains(msgs[9].Text, "Indexed *policy.txt*") {
		t.Fatalf("unexpected file KB workflow reply: %s", msgs[9].Text)
	}
	kbDocs, err := agent.ListKBDocuments(ctx)
	if err != nil || len(kbDocs) != 1 || kbDocs[0].Title != "policy.txt" {
		t.Fatalf("expected indexed KB doc policy.txt, got (%+v, %v)", kbDocs, err)
	}

	// 10. Natural language fallback (FilterText.And(FilterCommand.Not()))
	sendWebhook(zalobot.Message{MessageID: "m-nl", Text: "What is our status?"})
	msgs = waitMessages(11)
	if !strings.Contains(msgs[10].Text, "NL reply: all tasks on track.") {
		t.Fatalf("unexpected NL fallback reply: %s", msgs[10].Text)
	}

	// 11. FilterVoice graceful fallback when active provider returns ErrUnsupportedOperation
	registry.SetOverrideProvider(&unsupportedTranscribeProvider{})
	sendWebhook(zalobot.Message{
		MessageID: "m-voice-unsupported",
		Voice:     zalobot.FlexibleMediaRef{URL: "https://cdn.zaloplatforms.com/voice.ogg"},
	})
	msgs = waitMessages(12)
	if !strings.Contains(msgs[11].Text, "does not support voice transcription") {
		t.Fatalf("expected clear ErrUnsupportedOperation fallback reply, got: %s", msgs[11].Text)
	}

	botMu.Lock()
	actionCount := len(botActions)
	botMu.Unlock()
	if actionCount < 4 {
		t.Fatalf("expected typing chat actions for voice/photo/file/NL handlers, got %d", actionCount)
	}
}

func TestBotProgressCommandAndCrossAccountIsolation(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "bot_progress.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 11)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	nowSec := time.Now().Unix()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES
			('acct-1', 'u1', 'Work', 'imei-1', 'ua-1', 'connected', 1, ?, ?),
			('acct-2', 'u2', 'Personal', 'imei-2', 'ua-2', 'connected', 1, ?, ?)
	`, nowSec, nowSec, nowSec, nowSec); err != nil {
		t.Fatalf("seed accounts: %v", err)
	}

	var botMu sync.Mutex
	var replies []string
	botAPISrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]
		raw, _ := io.ReadAll(r.Body)
		var result any
		switch method {
		case "getMe":
			result = zalobot.BotInfo{ID: "bz-1", AccountName: "WorkBot", AccountType: "BOT"}
		case "setWebhook", "deleteWebhook", "sendChatAction":
			result = true
		case "sendMessage":
			var req zalobot.SendMessageRequest
			_ = json.Unmarshal(raw, &req)
			botMu.Lock()
			replies = append(replies, req.Text)
			botMu.Unlock()
			result = zalobot.Message{MessageID: "out-" + uuid.NewV7().String(), Chat: zalobot.Chat{ID: req.ChatID}, Text: req.Text}
		default:
			http.NotFound(w, r)
			return
		}
		out, _ := json.Marshal(map[string]any{"ok": true, "result": result})
		_, _ = w.Write(out)
	}))
	defer botAPISrv.Close()

	botMgr, err := zalobot.NewManager(db, vault, zalobot.NewClient(botAPISrv.URL, botAPISrv.Client()), "https://vazy.example.com", nil)
	if err != nil {
		t.Fatalf("zalobot.NewManager: %v", err)
	}
	if err := botMgr.Start(ctx); err != nil {
		t.Fatalf("botMgr.Start: %v", err)
	}
	defer func() { _ = botMgr.Stop(context.Background()) }()

	reg, err := NewRegistry(ctx, db, vault, "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	pol, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", time.Now)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, nil, time.Now)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	appQ, err := approval.NewQueue(db, &fakeZaloMgr{}, pol, taskSvc, time.Now)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	agent, err := NewAgent(db, reg, pol, appQ, taskSvc, &fakeZaloMgr{}, botMgr, nil, nil, AgentConfig{})
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}
	agent.RegisterBotRoutes(botMgr, BotRouteDeps{})

	secret := strings.Repeat("k", 20)
	bot, err := botMgr.CreateBot(ctx, zalobot.CreateBotRequest{
		Label:          "WorkBot",
		BotToken:       "555:ai-tok",
		Mode:           zalobot.ModeWebhook,
		BoundAccountID: new("acct-1"),
		OwnerIDs:       []string{"owner-1"},
		WebhookSecret:  secret,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	t1, err := taskSvc.CreateTask(ctx, task.CreateInput{AccountID: "acct-1", Title: "Prepare Q4 tax report"})
	if err != nil {
		t.Fatalf("CreateTask t1: %v", err)
	}
	t2, err := taskSvc.CreateTask(ctx, task.CreateInput{AccountID: "acct-2", Title: "Private family errand"})
	if err != nil {
		t.Fatalf("CreateTask t2: %v", err)
	}

	sendCmd := func(text string) {
		upd := zalobot.Update{
			EventName: "message.received",
			Message: &zalobot.Message{
				MessageID: uuid.NewV7().String(),
				From:      zalobot.User{ID: "owner-1", DisplayName: "Owner"},
				Chat:      zalobot.Chat{ID: "chat-1", ChatType: "PRIVATE"},
				Text:      text,
			},
		}
		raw, _ := json.Marshal(upd)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhooks/zalobot/"+bot.ID, strings.NewReader(string(raw)))
		req.Header.Set(zalobot.WebhookSecretHeader, secret)
		rec := httptest.NewRecorder()
		botMgr.ServeWebhook(rec, req, bot.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("ServeWebhook(%q) status = %d, want 200", text, rec.Code)
		}
	}

	// 1. Update acct-1 task using 8-char prefix + percentage + note.
	sendCmd(fmt.Sprintf("/progress %s 75%% Waiting for CFO signoff", t1.ID[:8]))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		botMu.Lock()
		cnt := len(replies)
		botMu.Unlock()
		if cnt >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	gotT1, err := taskSvc.GetTask(ctx, t1.ID)
	if err != nil || gotT1.ProgressPct != 75 {
		t.Fatalf("expected t1 progress_pct=75, got (%+v, %v)", gotT1, err)
	}

	// 2. Attempt to update acct-2 task from acct-1 bound bot -> must fail cross-account guard.
	sendCmd(fmt.Sprintf("/progress %s 100%%", t2.ID))
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		botMu.Lock()
		cnt := len(replies)
		botMu.Unlock()
		if cnt >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	gotT2, err := taskSvc.GetTask(ctx, t2.ID)
	if err != nil || gotT2.ProgressPct != 0 || gotT2.Status != "new" {
		t.Fatalf("cross-account /progress must NOT mutate t2, got (%+v, %v)", gotT2, err)
	}
}

type reconnectTestZaloMgr struct {
	zalo.AccountManager
	mu          sync.Mutex
	reconnected []string
	errByID     map[string]error
}

func (r *reconnectTestZaloMgr) Events() <-chan zalo.IncomingEvent { return nil }

func (r *reconnectTestZaloMgr) ReconnectAccount(_ context.Context, accountID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reconnected = append(r.reconnected, accountID)
	return r.errByID[accountID]
}

func TestBotReconnectCommand(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "reconnect_cmd.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 1)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO admin_accounts (id, username, display_name, password_hash, preferred_locale, created_at, updated_at)
		VALUES (1, 'admin', 'Admin', 'hash', 'en', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("insert admin: %v", err)
	}
	for _, row := range []struct {
		id, label, status string
	}{
		{"acct-1", "Work", string(zalo.StatusPausedDuplicateSession)},
		{"acct-2", "Personal", string(zalo.StatusConnected)},
	} {
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_accounts (id, label, imei, user_agent, status, created_at, updated_at)
			VALUES (?, ?, 'imei', 'ua', ?, ?, ?)
		`, row.id, row.label, row.status, now, now); err != nil {
			t.Fatalf("insert account %s: %v", row.id, err)
		}
	}

	var botMu sync.Mutex
	var replies []string
	botAPISrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method := strings.TrimPrefix(r.URL.Path, "/bot555:rec-tok/")
		var result any
		switch method {
		case "getMe":
			result = zalobot.BotInfo{ID: "bz-rec", AccountName: "RecBot", AccountType: "BOT"}
		case "setWebhook", "deleteWebhook", "sendChatAction":
			result = true
		case "sendMessage":
			var req zalobot.SendMessageRequest
			_ = json.Unmarshal(raw, &req)
			botMu.Lock()
			replies = append(replies, req.Text)
			botMu.Unlock()
			result = zalobot.Message{MessageID: "out-" + uuid.NewV7().String(), Chat: zalobot.Chat{ID: req.ChatID}, Text: req.Text}
		default:
			http.NotFound(w, r)
			return
		}
		out, _ := json.Marshal(map[string]any{"ok": true, "result": result})
		_, _ = w.Write(out)
	}))
	defer botAPISrv.Close()

	botMgr, err := zalobot.NewManager(db, vault, zalobot.NewClient(botAPISrv.URL, botAPISrv.Client()), "https://vazy.example.com", nil)
	if err != nil {
		t.Fatalf("zalobot.NewManager: %v", err)
	}
	if err := botMgr.Start(ctx); err != nil {
		t.Fatalf("botMgr.Start: %v", err)
	}
	defer func() { _ = botMgr.Stop(context.Background()) }()

	reg, err := NewRegistry(ctx, db, vault, "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	pol, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", time.Now)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, nil, time.Now)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	zm := &reconnectTestZaloMgr{
		errByID: map[string]error{
			"acct-2": fmt.Errorf("bootstrap: %w", zalo.ErrSessionExpired),
		},
	}
	appQ, err := approval.NewQueue(db, zm, pol, taskSvc, time.Now)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	agent, err := NewAgent(db, reg, pol, appQ, taskSvc, zm, botMgr, nil, nil, AgentConfig{})
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}
	agent.RegisterBotRoutes(botMgr, BotRouteDeps{})

	secret := strings.Repeat("r", 20)
	bot, err := botMgr.CreateBot(ctx, zalobot.CreateBotRequest{
		Label:         "GlobalBot",
		BotToken:      "555:rec-tok",
		Mode:          zalobot.ModeWebhook,
		OwnerIDs:      []string{"owner-1"},
		WebhookSecret: secret,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	sendAndAwait := func(text string, wantReplies int) string {
		upd := zalobot.Update{
			EventName: "message.received",
			Message: &zalobot.Message{
				MessageID: uuid.NewV7().String(),
				From:      zalobot.User{ID: "owner-1", DisplayName: "Owner"},
				Chat:      zalobot.Chat{ID: "chat-1", ChatType: "PRIVATE"},
				Text:      text,
			},
		}
		raw, _ := json.Marshal(upd)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhooks/zalobot/"+bot.ID, strings.NewReader(string(raw)))
		req.Header.Set(zalobot.WebhookSecretHeader, secret)
		rec := httptest.NewRecorder()
		botMgr.ServeWebhook(rec, req, bot.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("ServeWebhook(%q) = %d", text, rec.Code)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			botMu.Lock()
			if len(replies) >= wantReplies {
				out := replies[wantReplies-1]
				botMu.Unlock()
				return out
			}
			botMu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for reply #%d for %q", wantReplies, text)
		return ""
	}

	// 1. Bare /reconnect auto-selects the single paused account (acct-1).
	rep1 := sendAndAwait("/reconnect", 1)
	if !strings.Contains(rep1, "Reconnecting *Work*") {
		t.Fatalf("unexpected bare /reconnect reply: %q", rep1)
	}

	// 2. Explicit /reconnect Personal returns friendly QR relink guidance on ErrSessionExpired.
	rep2 := sendAndAwait("/reconnect Personal", 2)
	if !strings.Contains(strings.ToLower(rep2), "qr") || !strings.Contains(rep2, "Personal") {
		t.Fatalf("expected QR relink guidance on ErrSessionExpired, got %q", rep2)
	}
}
