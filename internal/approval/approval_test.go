package approval

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
)

type stubZaloManager struct {
	zalo.AccountManager
	sendCount atomic.Int64
	sendErr   error
	fixedID   string
	lastText  string
	lastQuote string
	reactions []string
	polls     []string
	notes     []string
	links     []string
	mu        sync.Mutex
}

func (s *stubZaloManager) SendText(_ context.Context, _ string, req zalo.SendTextRequest) (string, error) {
	s.sendCount.Add(1)
	s.mu.Lock()
	s.lastText = req.Text
	s.lastQuote = req.QuoteMsgID
	err := s.sendErr
	fixedID := s.fixedID
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	if fixedID != "" {
		return fixedID, nil
	}
	return "zmsg-" + uuid.NewV7().String(), nil
}

func (s *stubZaloManager) AddReaction(_ context.Context, _, _, _, msgID, icon string) error {
	s.mu.Lock()
	s.reactions = append(s.reactions, msgID+":"+icon)
	s.mu.Unlock()
	return nil
}

func (s *stubZaloManager) CreatePoll(_ context.Context, _, _, question string, _ []string, _ bool) (string, error) {
	s.mu.Lock()
	s.polls = append(s.polls, question)
	s.mu.Unlock()
	return "poll-1", nil
}

func (s *stubZaloManager) CreateNote(_ context.Context, _, _, title string, _ bool) (string, error) {
	s.mu.Lock()
	s.notes = append(s.notes, title)
	s.mu.Unlock()
	return "note-1", nil
}

func (s *stubZaloManager) SendLink(_ context.Context, _, _, _, linkURL, title string) (string, error) {
	s.mu.Lock()
	s.links = append(s.links, title+"|"+linkURL)
	s.mu.Unlock()
	return "zlink-" + uuid.NewV7().String(), nil
}

func setupApprovalTest(t *testing.T) (*storage.DB, *Queue, *stubZaloManager, string) {
	t.Helper()
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "approvals.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Work', 'imei-1', 'ua-1', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, relation_role, pronouns_profile, mode, updated_at)
		VALUES (?, 't1', 'user', 'client', 'anh_em', 'copilot', ?)
	`, acctID, now); err != nil {
		t.Fatalf("insert thread_policy: %v", err)
	}

	zMgr := &stubZaloManager{}
	pol, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	q, err := NewQueue(db, zMgr, pol, nil, nil)
	if err != nil {
		t.Fatalf("NewQueue: %v", err)
	}
	return db, q, zMgr, acctID
}

func TestConcurrentApproveExecutesAtMostOnce(t *testing.T) {
	t.Parallel()

	_, q, zMgr, acctID := setupApprovalTest(t)

	item, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "t1",
		ActionType: ActionSendReply,
		Payload: map[string]any{
			"thread_type": "user",
			"text":        "Dạ em đã nhận được yêu cầu ạ.",
		},
		Confidence:  0.92,
		SourceQuote: "Gửi giúp anh báo giá nhé",
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	const workers = 10
	var wins atomic.Int64
	var conflicts atomic.Int64
	var wg sync.WaitGroup

	for i := range workers {
		wg.Go(func() {
			var err error
			if i%2 == 0 {
				_, err = q.Approve(t.Context(), item.ID, "webui:admin", "")
			} else {
				_, err = q.ApproveByShortCode(t.Context(), item.ShortCode, acctID, "zalobot:owner1", "")
			}
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, ErrAlreadyResolved):
				conflicts.Add(1)
			default:
				t.Errorf("unexpected approve error: %v", err)
			}
		})
	}
	wg.Wait()

	if wins.Load() != 1 || conflicts.Load() != workers-1 {
		t.Fatalf("wins=%d conflicts=%d, want wins=1 conflicts=%d", wins.Load(), conflicts.Load(), workers-1)
	}
	if zMgr.sendCount.Load() != 1 {
		t.Fatalf("SendText called %d times, want 1", zMgr.sendCount.Load())
	}
}

func TestEditedApprovalSavesStyleMemoryAndDigestTamperFails(t *testing.T) {
	t.Parallel()

	db, q, zMgr, acctID := setupApprovalTest(t)

	item1, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "t1",
		ActionType: ActionSendReply,
		Payload: map[string]any{
			"thread_type": "user",
			"text":        "Draft reply",
		},
		SourceQuote: "Hỏi tiến độ dự án",
	})
	if err != nil {
		t.Fatalf("Enqueue 1: %v", err)
	}

	resolved, err := q.Approve(t.Context(), item1.ID, "webui:admin", "Dạ anh đợi em kiểm tra ngay nhé.")
	if err != nil {
		t.Fatalf("Approve edited: %v", err)
	}
	if resolved.Status != "edited_approved" {
		t.Fatalf("status = %q, want edited_approved", resolved.Status)
	}
	if zMgr.sendCount.Load() != 1 {
		t.Fatalf("expected 1 SendText call, got %d", zMgr.sendCount.Load())
	}

	var styleCount int
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT COUNT(*) FROM style_memory WHERE account_id = ? AND created_by_owner = 1 AND approved_text = 'Dạ anh đợi em kiểm tra ngay nhé.'
	`, acctID).Scan(&styleCount); err != nil || styleCount != 1 {
		t.Fatalf("expected 1 style_memory row, got count=%d err=%v", styleCount, err)
	}

	// Tampering with canonical_payload_json in DB must fail action_digest verification.
	item2, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "t1",
		ActionType: ActionSendReply,
		Payload:    map[string]any{"thread_type": "user", "text": "Safe"},
	})
	if err != nil {
		t.Fatalf("Enqueue 2: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		UPDATE approval_queue SET canonical_payload_json = '{"text":"Malicious","thread_type":"user"}' WHERE id = ?
	`, item2.ID); err != nil {
		t.Fatalf("tamper row: %v", err)
	}
	if _, err := q.Approve(t.Context(), item2.ID, "webui:admin", ""); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch on tampered payload, got %v", err)
	}
	if zMgr.sendCount.Load() != 1 {
		t.Fatalf("tampered approval must not dispatch SendText")
	}
}

func TestNewActionTypesAndEditedApprovedRules(t *testing.T) {
	t.Parallel()

	db, q, zMgr, acctID := setupApprovalTest(t)

	// 1. quote_reply with edited_text updates payload["text"], records style_memory, and records bot sent.
	qr, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:   acctID,
		ThreadID:    "t1",
		ActionType:  ActionQuoteReply,
		Payload:     map[string]any{"thread_type": "user", "text": "Draft quote", "quote_msg_id": "qm-9"},
		SourceQuote: "Quote source",
	})
	if err != nil {
		t.Fatalf("Enqueue quote_reply: %v", err)
	}
	resQR, err := q.Approve(t.Context(), qr.ID, "webui:admin", "Edited quote reply")
	if err != nil || resQR.Status != "edited_approved" {
		t.Fatalf("Approve quote_reply: (%+v, %v)", resQR, err)
	}
	if zMgr.lastQuote != "qm-9" || zMgr.lastText != "Edited quote reply" {
		t.Fatalf("unexpected quote dispatch: quote=%q text=%q", zMgr.lastQuote, zMgr.lastText)
	}
	var styleCount int
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM style_memory WHERE account_id = ?`, acctID).Scan(&styleCount)
	if styleCount != 1 {
		t.Fatalf("expected 1 style_memory row for quote_reply, got %d", styleCount)
	}

	// 2. create_poll with edited_text updates question without adding style_memory.
	pollItem, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "t1",
		ActionType: ActionCreatePoll,
		Payload:    map[string]any{"question": "Old?", "options": []string{"A", "B"}},
	})
	if err != nil {
		t.Fatalf("Enqueue create_poll: %v", err)
	}
	if _, err := q.Approve(t.Context(), pollItem.ID, "webui:admin", "Lunch spot?"); err != nil {
		t.Fatalf("Approve create_poll: %v", err)
	}
	if len(zMgr.polls) != 1 || zMgr.polls[0] != "Lunch spot?" {
		t.Fatalf("unexpected polls: %v", zMgr.polls)
	}

	// 3. create_note with edited_text updates title without adding style_memory.
	noteItem, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "t1",
		ActionType: ActionCreateNote,
		Payload:    map[string]any{"title": "Old note", "pin_act": true},
	})
	if err != nil {
		t.Fatalf("Enqueue create_note: %v", err)
	}
	if _, err := q.Approve(t.Context(), noteItem.ID, "webui:admin", "Pinned note v2"); err != nil {
		t.Fatalf("Approve create_note: %v", err)
	}
	if len(zMgr.notes) != 1 || zMgr.notes[0] != "Pinned note v2" {
		t.Fatalf("unexpected notes: %v", zMgr.notes)
	}

	// 4. send_link with edited_text updates title preserving immutable url, and calls RecordBotSent.
	linkItem, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "t1",
		ActionType: ActionSendLink,
		Payload:    map[string]any{"thread_type": "user", "url": "https://docs.vazy.dev", "title": "Old Title"},
	})
	if err != nil {
		t.Fatalf("Enqueue send_link: %v", err)
	}
	if _, err := q.Approve(t.Context(), linkItem.ID, "webui:admin", "Official Docs"); err != nil {
		t.Fatalf("Approve send_link: %v", err)
	}
	if len(zMgr.links) != 1 || zMgr.links[0] != "Official Docs|https://docs.vazy.dev" {
		t.Fatalf("unexpected links: %v", zMgr.links)
	}

	// Verify style_memory still has only 1 row (only quote_reply added one).
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM style_memory WHERE account_id = ?`, acctID).Scan(&styleCount)
	if styleCount != 1 {
		t.Fatalf("expected style_memory count to remain 1, got %d", styleCount)
	}

	// 5. add_reaction, create_task, update_task MUST reject editedText != "" with ErrInvalidApproval,
	// and add_reaction succeeds without editedText.
	for _, tc := range []struct {
		action  string
		payload map[string]any
	}{
		{ActionAddReaction, map[string]any{"thread_type": "user", "msg_id": "m-react", "icon": "/-heart"}},
		{ActionCreateTask, map[string]any{"title": "New Task"}},
		{ActionUpdateTask, map[string]any{"task_id": "t-1", "status": "done"}},
	} {
		it, err := q.Enqueue(t.Context(), EnqueueInput{
			AccountID:  acctID,
			ThreadID:   "t1",
			ActionType: tc.action,
			Payload:    tc.payload,
		})
		if err != nil {
			t.Fatalf("Enqueue %s: %v", tc.action, err)
		}
		if _, err := q.Approve(t.Context(), it.ID, "webui:admin", "should fail"); !errors.Is(err, ErrInvalidApproval) {
			t.Fatalf("%s with edited_text: expected ErrInvalidApproval, got %v", tc.action, err)
		}
		if tc.action == ActionAddReaction {
			if _, err := q.Approve(t.Context(), it.ID, "webui:admin", ""); err != nil {
				t.Fatalf("Approve add_reaction without edit: %v", err)
			}
			if len(zMgr.reactions) != 1 || zMgr.reactions[0] != "m-react:/-heart" {
				t.Fatalf("unexpected reactions: %v", zMgr.reactions)
			}
		}
	}
}

func TestActionCreateTaskForwardsSourceMsgID(t *testing.T) {
	t.Parallel()

	db, _, zMgr, acctID := setupApprovalTest(t)
	pol, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, nil, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	q, err := NewQueue(db, zMgr, pol, taskSvc, nil)
	if err != nil {
		t.Fatalf("NewQueue: %v", err)
	}

	item, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "t1",
		ActionType: ActionCreateTask,
		Payload: map[string]any{
			"thread_type":   "user",
			"title":         "Send final quotation",
			"description":   "Customer requested updated pricing",
			"priority":      "high",
			"requester_uid": "u-client-1",
			"source_msg_id": "zm-quote-99",
			"visibility":    "private",
		},
		Confidence:  0.9,
		SourceQuote: "Gửi giúp em báo giá mới nhé",
	})
	if err != nil {
		t.Fatalf("Enqueue ActionCreateTask: %v", err)
	}

	if _, err := q.Approve(t.Context(), item.ID, "webui:admin", ""); err != nil {
		t.Fatalf("Approve ActionCreateTask: %v", err)
	}

	var title, sourceMsgID string
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT title, source_msg_id FROM tasks WHERE account_id = ? AND source_thread_id = 't1'
	`, acctID).Scan(&title, &sourceMsgID); err != nil {
		t.Fatalf("query created task: %v", err)
	}
	if title != "Send final quotation" || sourceMsgID != "zm-quote-99" {
		t.Fatalf("created task = (%q, %q), want ('Send final quotation', 'zm-quote-99')", title, sourceMsgID)
	}
}

func TestDeleteAndBulkApproveRejectDelete(t *testing.T) {
	t.Parallel()

	_, q, zMgr, acctID := setupApprovalTest(t)

	var resolvedEvents []string
	q.SetEventListener(func(_ context.Context, eventType string, item Item) {
		resolvedEvents = append(resolvedEvents, eventType+":"+item.ID+":"+item.Status)
	})

	enqueue := func(text string) Item {
		t.Helper()
		it, err := q.Enqueue(t.Context(), EnqueueInput{
			AccountID:  acctID,
			ThreadID:   "t1",
			ActionType: ActionSendReply,
			Payload: map[string]any{
				"thread_type": "user",
				"text":        text,
			},
			Confidence:  0.9,
			SourceQuote: text,
		})
		if err != nil {
			t.Fatalf("Enqueue %q: %v", text, err)
		}
		return it
	}

	a1 := enqueue("Reply 1")
	a2 := enqueue("Reply 2")
	r1 := enqueue("Reject 1")
	r2 := enqueue("Reject 2")
	d1 := enqueue("Delete 1")
	d2 := enqueue("Delete 2")

	// 1. BulkApprove approves a1 & a2 (deduplicating duplicate IDs) and reports missing ID cleanly.
	appRes := q.BulkApprove(t.Context(), []string{a1.ID, a2.ID, a1.ID, "missing-1"}, "webui:admin")
	if len(appRes.Succeeded) != 2 || len(appRes.Failed) != 1 || appRes.Failed[0].Code != "approval_not_found" {
		t.Fatalf("unexpected BulkApprove result: %+v", appRes)
	}
	if zMgr.sendCount.Load() != 2 {
		t.Fatalf("SendText count = %d, want 2", zMgr.sendCount.Load())
	}

	// 2. BulkReject rejects r1 & r2 and reports already-resolved a1 as conflict.
	rejRes := q.BulkReject(t.Context(), []string{r1.ID, r2.ID, a1.ID}, "webui:admin")
	if len(rejRes.Succeeded) != 2 || len(rejRes.Failed) != 1 || rejRes.Failed[0].Code != "approval_already_resolved" {
		t.Fatalf("unexpected BulkReject result: %+v", rejRes)
	}

	// 3. BulkDelete permanently removes d1 & d2 from approval_queue and emits approval.resolved events.
	delRes := q.BulkDelete(t.Context(), []string{d1.ID, d2.ID, "missing-2"})
	if len(delRes.Succeeded) != 2 || len(delRes.Failed) != 1 || delRes.Failed[0].Code != "approval_not_found" {
		t.Fatalf("unexpected BulkDelete result: %+v", delRes)
	}
	if _, err := q.Get(t.Context(), d1.ID); !errors.Is(err, ErrApprovalNotFound) {
		t.Fatalf("expected deleted item d1 to return ErrApprovalNotFound, got %v", err)
	}

	pending, err := q.List(t.Context(), acctID, "pending")
	if err != nil || len(pending) != 0 {
		t.Fatalf("expected 0 pending items after bulk operations, got %d (err=%v)", len(pending), err)
	}
	if len(resolvedEvents) < 6 {
		t.Fatalf("expected approval.resolved events for all bulk operations, got %v", resolvedEvents)
	}
}

func TestApproveDispatchFailureEmitsResolvedAndRecordBotMessageNoOrphanFTS(t *testing.T) {
	t.Parallel()

	db, q, zMgr, acctID := setupApprovalTest(t)

	var events []Item
	q.SetEventListener(func(_ context.Context, eventType string, item Item) {
		if eventType == "approval.resolved" {
			events = append(events, item)
		}
	})

	// 1. Dispatch failure marks approval 'failed' and emits approval.resolved event.
	failItem, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "t-fail",
		ActionType: ActionSendReply,
		Payload: map[string]any{
			"thread_type": "user",
			"text":        "Will fail",
		},
		Confidence:  0.8,
		SourceQuote: "hello",
	})
	if err != nil {
		t.Fatalf("Enqueue failItem: %v", err)
	}

	zMgr.mu.Lock()
	zMgr.sendErr = errors.New("upstream unavailable")
	zMgr.mu.Unlock()

	if _, err := q.Approve(t.Context(), failItem.ID, "webui:admin", ""); err == nil {
		t.Fatal("expected Approve to return dispatch error")
	}
	if len(events) != 1 || events[0].ID != failItem.ID || events[0].Status != "failed" {
		t.Fatalf("expected approval.resolved event with status='failed', got %+v", events)
	}

	// 2. recordBotMessage on (account_id, zalo_msg_id) conflict uses persisted row ID without creating orphan FTS entries.
	existingID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name, msg_type, content_text, is_self, is_bot_sent, sent_at, created_at)
		VALUES (?, ?, 't-dup', 'zmsg-echo-1', '', 'self', 'Me', 'text', 'Echoed reply unique phrase', 1, 0, ?, ?)
	`, existingID, acctID, now*1000, now); err != nil {
		t.Fatalf("seed echoed message: %v", err)
	}

	zMgr.mu.Lock()
	zMgr.sendErr = nil
	zMgr.fixedID = "zmsg-echo-1"
	zMgr.mu.Unlock()

	okItem, err := q.Enqueue(t.Context(), EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "t-dup",
		ActionType: ActionSendReply,
		Payload: map[string]any{
			"thread_type": "user",
			"text":        "Echoed reply unique phrase",
		},
		Confidence:  0.9,
		SourceQuote: "ping",
	})
	if err != nil {
		t.Fatalf("Enqueue okItem: %v", err)
	}
	if _, err := q.Approve(t.Context(), okItem.ID, "webui:admin", ""); err != nil {
		t.Fatalf("Approve okItem: %v", err)
	}

	var ftsMsgID string
	var ftsCount int
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*), COALESCE(MIN(msg_id), '') FROM message_fts WHERE account_id = ?`, acctID).Scan(&ftsCount, &ftsMsgID); err != nil {
		t.Fatalf("query message_fts: %v", err)
	}
	if ftsCount != 1 || ftsMsgID != existingID {
		t.Fatalf("expected single FTS row with persisted id %s, got count=%d msg_id=%s", existingID, ftsCount, ftsMsgID)
	}
}
