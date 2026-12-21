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
	"vazy/internal/zalo"
)

type stubZaloManager struct {
	zalo.AccountManager
	sendCount atomic.Int64
	lastText  string
	mu        sync.Mutex
}

func (s *stubZaloManager) SendText(_ context.Context, _ string, req zalo.SendTextRequest) (string, error) {
	s.sendCount.Add(1)
	s.mu.Lock()
	s.lastText = req.Text
	s.mu.Unlock()
	return "zmsg-" + uuid.NewV7().String(), nil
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
