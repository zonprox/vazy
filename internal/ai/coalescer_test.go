package ai

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"vazy/internal/approval"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

func TestCoalescerRemoveMessageSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var flushed []CoalescedBatch

		c := NewCoalescer(t.Context(), 8*time.Second, 30*time.Second, time.Now, func(_ context.Context, b CoalescedBatch) {
			mu.Lock()
			flushed = append(flushed, b)
			mu.Unlock()
		})
		defer c.Stop(false)

		// 1. Partial removal by ZaloMsgID rebuilds Combined.
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t1", ThreadType: "user", ZaloMsgID: "m1", CliMsgID: "c1", Text: "First"})
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t1", ThreadType: "user", ZaloMsgID: "m2", CliMsgID: "c2", Text: "Second"})
		c.RemoveMessage("a1", "t1", "m1", "", "")

		time.Sleep(8*time.Second + 10*time.Millisecond)
		synctest.Wait()

		mu.Lock()
		if len(flushed) != 1 || len(flushed[0].Events) != 1 || flushed[0].Combined != "Second" {
			mu.Unlock()
			t.Fatalf("expected only m2 after RemoveMessage, got %+v", flushed)
		}
		mu.Unlock()

		// 2. Removal by CliMsgID and RealMsgID.
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t2", ThreadType: "user", ZaloMsgID: "m3", CliMsgID: "c3", Text: "Recalled via cli"})
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t2", ThreadType: "user", ZaloMsgID: "m3r", CliMsgID: "c3r", RealMsgID: "r3", Text: "Recalled via real"})
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t2", ThreadType: "user", ZaloMsgID: "m4", CliMsgID: "c4", Text: "Kept"})
		c.RemoveMessage("a1", "t2", "", "c3", "")
		c.RemoveMessage("a1", "t2", "", "", "r3")

		time.Sleep(8*time.Second + 10*time.Millisecond)
		synctest.Wait()

		mu.Lock()
		if len(flushed) != 2 || flushed[1].Combined != "Kept" {
			mu.Unlock()
			t.Fatalf("expected only m4 after cliMsgId and realMsgId removal, got %+v", flushed)
		}
		mu.Unlock()

		// 3. Removing last message cancels bucket and emits 0 flushes.
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t3", ThreadType: "user", ZaloMsgID: "m5", CliMsgID: "c5", Text: "Cancel me"})
		c.RemoveMessage("a1", "t3", "m5", "", "")

		time.Sleep(35 * time.Second)
		synctest.Wait()

		mu.Lock()
		if len(flushed) != 2 {
			mu.Unlock()
			t.Fatalf("expected cancelled empty bucket not to flush, got %d flushes", len(flushed))
		}
		mu.Unlock()
	})
}

func TestCoalescerStopContextPopulatesCombinedAndUTF8Truncation(t *testing.T) {
	t.Parallel()

	var flushed []CoalescedBatch
	c := NewCoalescer(t.Context(), 10*time.Second, 30*time.Second, time.Now, func(_ context.Context, b CoalescedBatch) {
		flushed = append(flushed, b)
	})
	c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t1", ThreadType: "user", SenderUID: "u1", Text: "Xin chào"})
	c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t1", ThreadType: "user", SenderUID: "u1", Text: "Gửi báo giá giúp em"})
	c.StopContext(t.Context(), true)

	if len(flushed) != 1 || flushed[0].Combined != "Xin chào\nGửi báo giá giúp em" {
		t.Fatalf("StopContext flush did not populate Combined: %+v", flushed)
	}

	// Verify UTF-8 rune-safe truncation for multi-byte Vietnamese strings.
	vn := strings.Repeat("ệ", 20) // 60 bytes (3 bytes/rune)
	got := truncateUTF8Bytes(vn, 10)
	if len(got) > 10 || !utf8.ValidString(got) || got != "ệệệ" {
		t.Fatalf("truncateUTF8Bytes broken: got=%q len=%d valid=%v", got, len(got), utf8.ValidString(got))
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestAgentEventUndoCoalescerAndDebouncedBotNotifySynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "vazy.db")
		db, err := storage.Open(t.Context(), dbPath)
		if err != nil {
			t.Fatalf("storage.Open: %v", err)
		}
		defer func() { _ = db.Close() }()

		vault, err := storage.NewVault(db, []byte("0123456789abcdef0123456789abcdef"))
		if err != nil {
			t.Fatalf("NewVault: %v", err)
		}

		var sentMu sync.Mutex
		var botMessages []string
		rtClient := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/sendMessage") {
					body, _ := io.ReadAll(r.Body)
					var req struct {
						Text string `json:"text"`
					}
					_ = json.Unmarshal(body, &req)
					sentMu.Lock()
					botMessages = append(botMessages, req.Text)
					sentMu.Unlock()
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(bytes.NewReader([]byte(`{"ok":true,"result":{"message_id":"bm-1"}}`))),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader([]byte(`{"ok":true,"result":{}}`))),
				}, nil
			}),
		}

		botClient := zalobot.NewClient("https://bot.test.local", rtClient)
		botMgr, err := zalobot.NewManager(db, vault, botClient, "", nil)
		if err != nil {
			t.Fatalf("zalobot.NewManager: %v", err)
		}

		nowSec := time.Now().Unix()
		const acctID = "acct-bot-recall"
		const selfUID = "uid-owner"
		const partnerUID = "uid-partner"
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
			VALUES (?, ?, 'WorkZalo', 'imei', 'UA', 'connected', 1, ?, ?)
		`, acctID, selfUID, nowSec, nowSec); err != nil {
			t.Fatalf("insert zalo_account: %v", err)
		}
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_bots (id, bot_zalo_id, label, username, mode, bound_account_id, owner_ids_json, status, enabled, created_at, updated_at)
			VALUES ('bot-1', 'bz-1', 'OwnerBot', 'owner_bot', 'webhook', ?, '["owner-1"]', 'running', 1, ?, ?)
		`, acctID, nowSec, nowSec); err != nil {
			t.Fatalf("insert zalo_bot: %v", err)
		}
		if err := vault.Seal(t.Context(), storage.PurposeZaloBot, "bot-1", 1, []byte("123:secret-token")); err != nil {
			t.Fatalf("seal bot token: %v", err)
		}
		if err := botMgr.Start(t.Context()); err != nil {
			t.Fatalf("botMgr.Start: %v", err)
		}
		defer func() { _ = botMgr.Stop(t.Context()) }()

		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO anti_recall_settings (account_id, enabled, archive_media, notify_via_bot, updated_at)
			VALUES (?, 1, 1, 1, ?)
		`, acctID, nowSec); err != nil {
			t.Fatalf("insert anti_recall_settings: %v", err)
		}

		pol, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", time.Now)
		if err != nil {
			t.Fatalf("policy.NewEngine: %v", err)
		}
		if _, err := pol.UpsertScope(t.Context(), acctID, partnerUID, policy.ScopeUpdate{
			ThreadType: new("user"),
			Mode:       new(policy.ModeCopilot),
		}); err != nil {
			t.Fatalf("UpsertScope: %v", err)
		}
		taskSvc, err := task.NewService(db, nil, time.Now)
		if err != nil {
			t.Fatalf("task.NewService: %v", err)
		}
		approvals, err := approval.NewQueue(db, nil, pol, taskSvc, time.Now)
		if err != nil {
			t.Fatalf("approval.NewQueue: %v", err)
		}
		reg, err := NewRegistry(t.Context(), db, vault, "")
		if err != nil {
			t.Fatalf("NewRegistry: %v", err)
		}

		var wsMu sync.Mutex
		var wsEvents []RealtimeEvent
		agent, err := NewAgent(db, reg, pol, approvals, taskSvc, nil, botMgr, nil, nil, AgentConfig{
			CoalesceWindow:    8 * time.Second,
			MaxCoalesceWindow: 30 * time.Second,
			Now:               time.Now,
			EventSink: func(ev RealtimeEvent) {
				wsMu.Lock()
				wsEvents = append(wsEvents, ev)
				wsMu.Unlock()
			},
		})
		if err != nil {
			t.Fatalf("NewAgent: %v", err)
		}

		// Enqueue two partner messages directly (PersistedMsgID == "").
		for _, m := range []struct {
			id, cli, text string
		}{
			{"zm-r1", "cli-r1", "First secret"},
			{"zm-r2", "cli-r2", "Second secret"},
		} {
			if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
				AccountID:   acctID,
				Type:        zalo.EventMessage,
				ThreadID:    partnerUID,
				ThreadType:  "user",
				ZaloMsgID:   m.id,
				CliMsgID:    m.cli,
				SenderUID:   partnerUID,
				SenderName:  "Partner",
				MsgType:     "text",
				Text:        m.text,
				TimestampMs: time.Now().UnixMilli(),
			}); err != nil {
				t.Fatalf("HandleZaloEvent(%s): %v", m.id, err)
			}
		}

		// Recall both within 1s -> coalescer removes both, and 3s debouncer batches Bot alert.
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID:   acctID,
			Type:        zalo.EventUndo,
			ThreadID:    partnerUID,
			ThreadType:  "user",
			ZaloMsgID:   "zm-r1",
			CliMsgID:    "cli-r1",
			SenderUID:   partnerUID,
			SenderName:  "Partner",
			TimestampMs: time.Now().UnixMilli(),
		}); err != nil {
			t.Fatalf("EventUndo 1: %v", err)
		}
		time.Sleep(1 * time.Second)
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID:   acctID,
			Type:        zalo.EventUndo,
			ThreadID:    partnerUID,
			ThreadType:  "user",
			ZaloMsgID:   "zm-r2",
			CliMsgID:    "cli-r2",
			SenderUID:   partnerUID,
			SenderName:  "Partner",
			TimestampMs: time.Now().UnixMilli(),
		}); err != nil {
			t.Fatalf("EventUndo 2: %v", err)
		}

		// Self-initiated recall must NOT enqueue Bot alert.
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID:   acctID,
			Type:        zalo.EventUndo,
			ThreadID:    partnerUID,
			ThreadType:  "user",
			ZaloMsgID:   "zm-self",
			SenderUID:   selfUID,
			TimestampMs: time.Now().UnixMilli(),
		}); err != nil {
			t.Fatalf("EventUndo self: %v", err)
		}

		// At t=2s after second undo (< 3s), Bot must NOT have sent yet.
		time.Sleep(2 * time.Second)
		synctest.Wait()
		sentMu.Lock()
		if len(botMessages) != 0 {
			sentMu.Unlock()
			t.Fatalf("expected 0 debounced bot notifications before 3s, got %+v", botMessages)
		}
		sentMu.Unlock()

		// Advance past 3s debounce -> 1 consolidated notification sent!
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()
		agent.wg.Wait()
		synctest.Wait()

		sentMu.Lock()
		if len(botMessages) != 1 || !strings.Contains(botMessages[0], "First secret") || !strings.Contains(botMessages[0], "Second secret") || !strings.Contains(botMessages[0], "WorkZalo") {
			sentMu.Unlock()
			t.Fatalf("expected 1 consolidated bot recall notification, got %+v", botMessages)
		}
		sentMu.Unlock()

		// Coalescer must be empty (advancing past 8s must not leave lingering events).
		agent.coalescer.mu.Lock()
		bucketCount := len(agent.coalescer.buckets)
		agent.coalescer.mu.Unlock()
		if bucketCount != 0 {
			t.Fatalf("expected coalescer bucket cancelled when all messages recalled, got %d", bucketCount)
		}

		wsMu.Lock()
		var sawUndoMsg, sawConvUpdated bool
		for _, ev := range wsEvents {
			if ev.Type == "zalo.message_updated" && ev.Payload["action"] == "undo" && ev.Payload["recalled_by"] == partnerUID && ev.Payload["cli_msg_id"] == "cli-r1" {
				sawUndoMsg = true
			}
			if ev.Type == "zalo.conversation_updated" && ev.Payload["action"] == "message_recalled" {
				sawConvUpdated = true
			}
		}
		wsMu.Unlock()
		if !sawUndoMsg || !sawConvUpdated {
			t.Fatalf("expected zalo.message_updated(undo) and zalo.conversation_updated(message_recalled), got msg=%v conv=%v", sawUndoMsg, sawConvUpdated)
		}

		// Test PersistedMsgID != "" fast-path (pre-persisted by Manager):
		// 1) Already recalled -> skips FTS & coalescer.
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID:      acctID,
			Type:           zalo.EventMessage,
			ThreadID:       partnerUID,
			ThreadType:     "user",
			ZaloMsgID:      "zm-pre-rec",
			PersistedMsgID: "row-pre-rec",
			IsRecalled:     true,
			RecalledAt:     1700000099000,
			RecalledBy:     partnerUID,
			SenderUID:      partnerUID,
			MsgType:        "text",
			Text:           "Pre-recalled text",
			TimestampMs:    time.Now().UnixMilli(),
		}); err != nil {
			t.Fatalf("HandleZaloEvent pre-recalled: %v", err)
		}
		var ftsCnt int
		_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM message_fts WHERE msg_id = 'row-pre-rec'`).Scan(&ftsCnt)
		agent.coalescer.mu.Lock()
		bucketCount = len(agent.coalescer.buckets)
		agent.coalescer.mu.Unlock()
		if ftsCnt != 0 || bucketCount != 0 {
			t.Fatalf("pre-recalled PersistedMsgID must skip FTS and coalescer, got fts=%d buckets=%d", ftsCnt, bucketCount)
		}

		// 2) Direct Agent.HandleZaloEvent with PersistedMsgID == "" respects pending_recalls tombstone.
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO pending_recalls (account_id, zalo_msg_id, cli_msg_id, real_msg_id, recalled_by, recalled_at, created_at)
			VALUES (?, 'zm-direct-tomb', '', '', ?, 1700000088000, ?)
		`, acctID, partnerUID, nowSec); err != nil {
			t.Fatalf("insert pending_recall: %v", err)
		}
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID:   acctID,
			Type:        zalo.EventMessage,
			ThreadID:    partnerUID,
			ThreadType:  "user",
			ZaloMsgID:   "zm-direct-tomb",
			SenderUID:   partnerUID,
			MsgType:     "text",
			Text:        "Direct tombstone text",
			TimestampMs: time.Now().UnixMilli(),
		}); err != nil {
			t.Fatalf("HandleZaloEvent direct tombstone: %v", err)
		}
		var directRec, convRec int
		_ = db.SQL().QueryRowContext(t.Context(), `SELECT is_recalled FROM messages WHERE account_id = ? AND zalo_msg_id = 'zm-direct-tomb'`, acctID).Scan(&directRec)
		_ = db.SQL().QueryRowContext(t.Context(), `SELECT last_message_recalled FROM zalo_conversations WHERE account_id = ? AND thread_id = ?`, acctID, partnerUID).Scan(&convRec)
		if directRec != 1 || convRec != 1 {
			t.Fatalf("expected direct tombstone merged into messages & zalo_conversations, got msg=%d conv=%d", directRec, convRec)
		}

		// 3) processCoalescedBatch skips events already marked is_recalled = 1 in SQLite (race guard)
		//    and returns without calling AI triage/provider.
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, real_msg_id, sender_uid, msg_type, content_text, is_recalled, sent_at, created_at)
			VALUES ('row-race-rec', ?, ?, 'zm-race-1', 'cli-race-1', 'real-race-1', ?, 'text', 'Recalled before triage', 1, ?, ?)
		`, acctID, partnerUID, partnerUID, time.Now().UnixMilli(), nowSec); err != nil {
			t.Fatalf("seed race-recalled msg: %v", err)
		}
		triageCalled := false
		reg.SetOverrideProvider(&recallProbeProvider{onTriage: func() { triageCalled = true }})
		agent.ProcessBatchNow(t.Context(), CoalescedBatch{
			AccountID:  acctID,
			ThreadID:   partnerUID,
			ThreadType: "user",
			Combined:   "Recalled before triage",
			Events: []zalo.IncomingEvent{{
				AccountID:  acctID,
				Type:       zalo.EventMessage,
				ThreadID:   partnerUID,
				ThreadType: "user",
				ZaloMsgID:  "zm-race-1",
				CliMsgID:   "cli-race-1",
				RealMsgID:  "real-race-1",
				SenderUID:  partnerUID,
				MsgType:    "text",
				Text:       "Recalled before triage",
			}},
		})
		if triageCalled {
			t.Fatal("processCoalescedBatch must skip AI triage when all batch events are recalled in SQLite")
		}

		agent.Stop(false)
		_ = botMgr.Stop(t.Context())
	})
}

type recallProbeProvider struct {
	onTriage func()
}

func (p *recallProbeProvider) ID() string { return "probe" }

func (p *recallProbeProvider) Triage(_ context.Context, _ TriageRequest) (TriageResult, error) {
	if p.onTriage != nil {
		p.onTriage()
	}
	return TriageResult{}, nil
}

func (p *recallProbeProvider) Reason(_ context.Context, _ ReasonRequest) (ReasonResponse, error) {
	return ReasonResponse{}, nil
}

func (p *recallProbeProvider) Embed(_ context.Context, _ []string) ([][]float32, error) {
	return nil, nil
}

func (p *recallProbeProvider) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "", ErrUnsupportedOperation
}

func TestCoalescerDeduplicatesConsecutiveSameSenderAndClearThreadSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var flushed []CoalescedBatch
		c := NewCoalescer(t.Context(), 8*time.Second, 30*time.Second, time.Now, func(_ context.Context, b CoalescedBatch) {
			mu.Lock()
			flushed = append(flushed, b)
			mu.Unlock()
		})
		defer c.Stop(false)

		// Consecutive identical pings from same SenderUID are deduplicated in Combined,
		// while all Events remain intact and different senders or non-consecutive lines are preserved.
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t1", ThreadType: "user", SenderUID: "u1", ZaloMsgID: "m1", Text: "  Alo  "})
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t1", ThreadType: "user", SenderUID: "u1", ZaloMsgID: "m2", Text: "alo"})
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t1", ThreadType: "user", SenderUID: "u2", ZaloMsgID: "m3", Text: "alo"})
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t1", ThreadType: "user", SenderUID: "u1", ZaloMsgID: "m4", Text: "gửi báo giá"})
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t1", ThreadType: "user", SenderUID: "u1", ZaloMsgID: "m5", Text: "alo"})

		// Bucket t2 will be cleared before timer fires.
		c.AddMessage(zalo.IncomingEvent{AccountID: "a1", ThreadID: "t2", ThreadType: "user", SenderUID: "u3", ZaloMsgID: "m6", Text: "hello"})
		c.ClearThread("a1", "t2")

		time.Sleep(9 * time.Second)
		synctest.Wait()

		mu.Lock()
		defer mu.Unlock()
		if len(flushed) != 1 {
			t.Fatalf("expected 1 flushed batch (t2 cleared), got %d: %+v", len(flushed), flushed)
		}
		if flushed[0].ThreadID != "t1" {
			t.Fatalf("unexpected thread_id %q", flushed[0].ThreadID)
		}
		if len(flushed[0].Events) != 5 {
			t.Fatalf("expected all 5 Events preserved, got %d", len(flushed[0].Events))
		}
		wantCombined := "Alo\nalo\ngửi báo giá\nalo"
		if flushed[0].Combined != wantCombined {
			t.Fatalf("Combined = %q, want %q", flushed[0].Combined, wantCombined)
		}
	})
}
