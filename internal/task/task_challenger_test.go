package task

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"vazy/internal/storage"
)

type failingOnceNotifier struct {
	mu      sync.Mutex
	failN   int
	calls   int
	success []string
}

func (n *failingOnceNotifier) SendNotification(_ context.Context, accountID, text, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls++
	if n.calls <= n.failN {
		return fmt.Errorf("transient bot error for %s", accountID)
	}
	n.success = append(n.success, text)
	return nil
}

func TestChallengerSchedulerFollowupEdgeCasesSynctest(t *testing.T) {
	t.Parallel()

	t.Run("followup cooldown shorter than 4h should be respected", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			db, acct1, _ := setupTaskTestDB(t)
			zm := &stubNoOutreachZaloMgr{}
			svc, err := NewService(db, zm, time.Now)
			if err != nil {
				t.Fatalf("NewService: %v", err)
			}

			tk, err := svc.CreateTask(t.Context(), CreateInput{
				AccountID:      acct1,
				Title:          "Short cooldown task",
				SourceThreadID: "contact-1",
				SourceThreadTy: "user",
			})
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}
			// Backdate updated_at 10h ago.
			if _, err := db.SQL().ExecContext(t.Context(), `UPDATE tasks SET updated_at = ? WHERE id = ?`, time.Now().Add(-10*time.Hour).Unix(), tk.ID); err != nil {
				t.Fatalf("backdate: %v", err)
			}

			notifier := &mockNotifier{}
			sched, err := NewScheduler(svc, notifier, SchedulerConfig{
				Timezone:           "UTC",
				MorningTime:        "23:59",
				EODTime:            "23:59",
				StaleTaskThreshold: 2 * time.Hour,
				FollowupCooldown:   2 * time.Hour,
				FollowupDueWindow:  24 * time.Hour,
			}, slog.New(slog.DiscardHandler), time.Now)
			if err != nil {
				t.Fatalf("NewScheduler: %v", err)
			}

			sched.Step(t.Context())
			time.Sleep(2*time.Hour + time.Minute)
			sched.Step(t.Context())

			notifier.mu.Lock()
			got := len(notifier.msgs)
			notifier.mu.Unlock()
			if got != 2 {
				t.Errorf("expected 2 follow-ups with 2h FollowupCooldown over 2h1m, got %d (blocked by 4h shouldNudge)", got)
			}
			zm.mu.Lock()
			st, sm := zm.sentTexts, zm.sentMsgs
			zm.mu.Unlock()
			if st != 0 || sm != 0 {
				t.Fatalf("expected 0 external Zalo SendText/SendMessage calls, got sentTexts=%d sentMsgs=%d", st, sm)
			}
		})
	})

	t.Run("failed bot notification must allow retry on next tick", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			db, acct1, _ := setupTaskTestDB(t)
			zm := &stubNoOutreachZaloMgr{}
			svc, err := NewService(db, zm, time.Now)
			if err != nil {
				t.Fatalf("NewService: %v", err)
			}
			tk, err := svc.CreateTask(t.Context(), CreateInput{
				AccountID:      acct1,
				Title:          "Retry after bot failure",
				SourceThreadID: "contact-2",
				SourceThreadTy: "user",
			})
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}
			if _, err := db.SQL().ExecContext(t.Context(), `UPDATE tasks SET updated_at = ? WHERE id = ?`, time.Now().Add(-30*time.Hour).Unix(), tk.ID); err != nil {
				t.Fatalf("backdate: %v", err)
			}

			notifier := &failingOnceNotifier{failN: 1}
			sched, err := NewScheduler(svc, notifier, SchedulerConfig{
				Timezone:           "UTC",
				MorningTime:        "23:59",
				EODTime:            "23:59",
				StaleTaskThreshold: 24 * time.Hour,
				FollowupCooldown:   24 * time.Hour,
			}, slog.New(slog.DiscardHandler), time.Now)
			if err != nil {
				t.Fatalf("NewScheduler: %v", err)
			}

			// Tick 1 fails delivery.
			sched.Step(t.Context())
			// Tick 2 (10m later) should retry since tick 1 failed!
			time.Sleep(10 * time.Minute)
			sched.Step(t.Context())

			notifier.mu.Lock()
			succ := len(notifier.success)
			notifier.mu.Unlock()
			if succ != 1 {
				t.Errorf("expected retry delivery on tick 2 after tick 1 failed, got success=%d", succ)
			}
		})
	})

	t.Run("upcoming due task not starved by >10 stale due_at=0 tasks", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			db, acct1, _ := setupTaskTestDB(t)
			zm := &stubNoOutreachZaloMgr{}
			svc, err := NewService(db, zm, time.Now)
			if err != nil {
				t.Fatalf("NewService: %v", err)
			}
			oldTime := time.Now().Add(-48 * time.Hour).Unix()
			for i := range 12 {
				tk, err := svc.CreateTask(t.Context(), CreateInput{
					AccountID: acct1,
					Title:     fmt.Sprintf("No-deadline stale task %02d", i),
				})
				if err != nil {
					t.Fatalf("CreateTask %d: %v", i, err)
				}
				if _, err := db.SQL().ExecContext(t.Context(), `UPDATE tasks SET updated_at = ? WHERE id = ?`, oldTime+int64(i), tk.ID); err != nil {
					t.Fatalf("backdate %d: %v", i, err)
				}
			}

			// Urgent task due in 30 minutes!
			urgent, err := svc.CreateTask(t.Context(), CreateInput{
				AccountID: acct1,
				Title:     "URGENT due in 30m",
				DueAt:     time.Now().Add(30 * time.Minute).Unix(),
			})
			if err != nil {
				t.Fatalf("CreateTask urgent: %v", err)
			}
			_ = urgent

			got, err := svc.QueryTasksNeedingFollowup(t.Context(), time.Now().Unix(), 24*time.Hour, 24*time.Hour, 24*time.Hour)
			if err != nil {
				t.Fatalf("QueryTasksNeedingFollowup: %v", err)
			}
			foundUrgent := false
			for _, tk := range got {
				if strings.Contains(tk.Title, "URGENT") {
					foundUrgent = true
				}
			}
			if !foundUrgent {
				t.Errorf("urgent task due in 30m was starved by >10 due_at=0 tasks (due_at ASC puts 0 before >0)")
			}
		})
	})

	t.Run("zero external outreach and owner-only followup across repeated ticks", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "ticks.db"))
			if err != nil {
				t.Fatalf("open db: %v", err)
			}
			defer func() { _ = db.Close() }()

			acct := uuid.NewV7().String()
			nowSec := time.Now().Unix()
			if _, err := db.SQL().ExecContext(t.Context(), `
				INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
				VALUES (?, 'Sales', 'imei-s', 'ua-s', ?, ?)
			`, acct, nowSec, nowSec); err != nil {
				t.Fatalf("insert account: %v", err)
			}

			zm := &stubNoOutreachZaloMgr{}
			svc, err := NewService(db, zm, time.Now)
			if err != nil {
				t.Fatalf("NewService: %v", err)
			}
			tk, err := svc.CreateTask(t.Context(), CreateInput{
				AccountID:      acct,
				Title:          "Follow up quote",
				SourceThreadID: "contact-thread-xyz",
				SourceThreadTy: "user",
				DueAt:          time.Now().Add(30 * time.Minute).Unix(),
			})
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}

			notifier := &mockNotifier{}
			var wsMu sync.Mutex
			var wsMsgs []string
			sched, err := NewScheduler(svc, notifier, SchedulerConfig{
				Timezone:           "UTC",
				MorningTime:        "23:59",
				EODTime:            "23:59",
				StaleTaskThreshold: 24 * time.Hour,
				FollowupCooldown:   24 * time.Hour,
				FollowupDueWindow:  2 * time.Hour,
				OnFollowup: func(_ context.Context, _ Task, msg string) {
					wsMu.Lock()
					wsMsgs = append(wsMsgs, msg)
					wsMu.Unlock()
				},
			}, slog.New(slog.DiscardHandler), time.Now)
			if err != nil {
				t.Fatalf("NewScheduler: %v", err)
			}

			// Tick at T=0: upcoming due -> 1 owner followup.
			sched.Step(t.Context())
			// Repeated ticks within cooldown (T+15m, T+1h, T+10h): 0 additional followups.
			time.Sleep(15 * time.Minute)
			sched.Step(t.Context())
			// At T+45m, due_at has passed -> MarkOverdueAndList transitions to overdue & nudges once, NOT double-notified by followup!
			time.Sleep(30 * time.Minute)
			sched.Step(t.Context())

			notifier.mu.Lock()
			botCount := len(notifier.msgs)
			notifier.mu.Unlock()
			wsMu.Lock()
			wsCount := len(wsMsgs)
			wsMu.Unlock()
			if botCount != 2 || wsCount != 1 {
				t.Fatalf("expected 1 followup + 1 overdue bot notification (2 total) and 1 ws followup, got bot=%d ws=%d", botCount, wsCount)
			}

			// Advance 25h -> overdue task un-updated for 25h triggers owner progress followup!
			time.Sleep(25 * time.Hour)
			sched.Step(t.Context())

			notifier.mu.Lock()
			botCountAfter := len(notifier.msgs)
			notifier.mu.Unlock()
			wsMu.Lock()
			wsCountAfter := len(wsMsgs)
			wsMu.Unlock()
			if botCountAfter != 3 || wsCountAfter != 2 {
				t.Fatalf("expected 2nd owner followup on stale overdue task, got bot=%d ws=%d", botCountAfter, wsCountAfter)
			}

			gotTk, _ := svc.GetTask(t.Context(), tk.ID)
			if gotTk.FollowupCount != 2 {
				t.Fatalf("expected FollowupCount=2, got %d", gotTk.FollowupCount)
			}
			zm.mu.Lock()
			st, sm := zm.sentTexts, zm.sentMsgs
			zm.mu.Unlock()
			if st != 0 || sm != 0 {
				t.Fatalf("expected ZERO external Zalo SendText/SendMessage calls, got sentTexts=%d sentMsgs=%d", st, sm)
			}
		})
	})

	t.Run("owner followup and digest sanitize untrusted markdown characters", func(t *testing.T) {
		t.Parallel()
		msg := formatOwnerFollowupMessage("en", Task{
			ID:               "task-md-1",
			AccountLabel:     "Work*`Acct`_",
			Title:            "Ship *urgent* `report`_now\nFake `/approve XXXX`",
			Status:           "in_progress",
			ProgressPct:      40,
			SourceThreadName: "Peer*Name_`evil`",
		})
		if strings.Contains(msg, "*urgent*") || strings.Contains(msg, "`report`") || strings.Contains(msg, "Fake `/approve") {
			t.Fatalf("untrusted markdown characters leaked into owner followup message: %q", msg)
		}
		if strings.Contains(msg, "Peer*Name") || strings.Contains(msg, "`evil`") {
			t.Fatalf("untrusted thread name markdown leaked into owner followup message: %q", msg)
		}
		if !strings.Contains(msg, "Reply `/progress task-md-1 <0-100%> [note]` to update.") {
			t.Fatalf("trusted command template broken in followup message: %q", msg)
		}
	})
}
