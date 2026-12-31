package task

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"vazy/internal/storage"
	"vazy/internal/zalo"
)

func setupTaskTestDB(t *testing.T) (*storage.DB, string, string) {
	t.Helper()
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	acct1 := uuid.NewV7().String()
	acct2 := uuid.NewV7().String()
	now := time.Now().Unix()
	for i, id := range []string{acct1, acct2} {
		label := "Work"
		if i == 1 {
			label = "Personal"
		}
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
			VALUES (?, ?, ?, 'ua', ?, ?)
		`, id, label, "imei-"+id, now, now); err != nil {
			t.Fatalf("insert account %d: %v", i, err)
		}
	}
	return db, acct1, acct2
}

func TestHardPrivacyACLAndCrossAccountIsolation(t *testing.T) {
	t.Parallel()

	db, acct1, acct2 := setupTaskTestDB(t)
	svc, err := NewService(db, nil, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	now := time.Now().Unix()
	// Configure thread-a on acct1 with allow_status_query=0, thread-b on acct1 with allow_status_query=1.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, mode, allow_status_query, updated_at)
		VALUES
		  (?, 'thread-a', 'user', 'copilot', 0, ?),
		  (?, 'thread-b', 'user', 'copilot', 1, ?)
	`, acct1, now, acct1, now); err != nil {
		t.Fatalf("insert thread_policies: %v", err)
	}

	// Create tasks:
	// 1. acct1, requester u-a, thread-a (private)
	// 2. acct1, requester u-b, thread-b (private)
	// 3. acct1, requester u-c, thread-c (shared! Still MUST NOT leak to thread-b / u-b!)
	// 4. acct2, requester u-b, thread-b (different account! MUST NOT leak to acct1!)
	if _, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID: acct1, Title: "Secret A", RequesterUID: "u-a", SourceThreadID: "thread-a", Visibility: "private",
	}); err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	if _, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID: acct1, Title: "Allowed B", RequesterUID: "u-b", SourceThreadID: "thread-b", Visibility: "private",
	}); err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	if _, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID: acct1, Title: "Shared Other Thread C", RequesterUID: "u-c", SourceThreadID: "thread-c", Visibility: "shared",
	}); err != nil {
		t.Fatalf("CreateTask 3: %v", err)
	}
	if _, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID: acct2, Title: "Other Account B", RequesterUID: "u-b", SourceThreadID: "thread-b", Visibility: "shared",
	}); err != nil {
		t.Fatalf("CreateTask 4: %v", err)
	}

	// Gate 1: thread-a has allow_status_query=0 -> zero tasks returned even for u-a.
	gotA, err := svc.QueryForExternalContact(t.Context(), acct1, "thread-a", "u-a")
	if err != nil {
		t.Fatalf("QueryForExternalContact thread-a: %v", err)
	}
	if len(gotA) != 0 {
		t.Fatalf("expected 0 tasks when allow_status_query=0, got %+v", gotA)
	}

	// Gate 2: thread-b has allow_status_query=1 -> ONLY "Allowed B" returned; never acct2 or thread-c shared.
	gotB, err := svc.QueryForExternalContact(t.Context(), acct1, "thread-b", "u-b")
	if err != nil {
		t.Fatalf("QueryForExternalContact thread-b: %v", err)
	}
	if len(gotB) != 1 || gotB[0].Title != "Allowed B" {
		t.Fatalf("unexpected ACL result for thread-b: %+v", gotB)
	}

	// Owner query sees all 3 tasks on acct1, and all 4 globally.
	ownerAcct1, err := svc.QueryForOwner(t.Context(), acct1, true)
	if err != nil || len(ownerAcct1) != 3 {
		t.Fatalf("QueryForOwner acct1 = (%d, %v), want 3", len(ownerAcct1), err)
	}
	ownerAll, err := svc.QueryForOwner(t.Context(), "", true)
	if err != nil || len(ownerAll) != 4 {
		t.Fatalf("QueryForOwner all = (%d, %v), want 4", len(ownerAll), err)
	}
}

func TestGroupStatusQueryNeverLeaksDMTasks(t *testing.T) {
	t.Parallel()

	db, acct1, _ := setupTaskTestDB(t)
	svc, err := NewService(db, nil, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, mode, allow_status_query, updated_at)
		VALUES (?, 'group-99', 'group', 'copilot', 1, ?)
	`, acct1, now); err != nil {
		t.Fatalf("insert group thread_policy: %v", err)
	}

	// Private 1-on-1 DM task requested by u-member in dm-thread.
	if _, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID: acct1, Title: "Private DM Salary Request", RequesterUID: "u-member", SourceThreadID: "dm-thread", Visibility: "private",
	}); err != nil {
		t.Fatalf("CreateTask DM: %v", err)
	}
	// Private task requested by u-member inside group-99 MUST NEVER leak to public group replies.
	if _, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID: acct1, Title: "Private Group Salary Note", RequesterUID: "u-member", SourceThreadID: "group-99", Visibility: "private",
	}); err != nil {
		t.Fatalf("CreateTask private group: %v", err)
	}
	// Shared group task created inside group-99.
	if _, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID: acct1, Title: "Group Sprint Review", RequesterUID: "u-other", SourceThreadID: "group-99", Visibility: "shared",
	}); err != nil {
		t.Fatalf("CreateTask group: %v", err)
	}

	// When u-member queries inside group-99, ONLY shared group-99 tasks may be returned — NEVER private tasks!
	got, err := svc.QueryForExternalContactForThread(t.Context(), acct1, "group-99", "group", "u-member")
	if err != nil {
		t.Fatalf("QueryForExternalContactForThread: %v", err)
	}
	if len(got) != 1 || got[0].Title != "Group Sprint Review" {
		t.Fatalf("group query leaked DM task or missed group task: %+v", got)
	}

	// Also verify the 4-arg QueryForExternalContact enforces group isolation via thread_policies.thread_type.
	got4, err := svc.QueryForExternalContact(t.Context(), acct1, "group-99", "u-member")
	if err != nil {
		t.Fatalf("QueryForExternalContact: %v", err)
	}
	if len(got4) != 1 || got4[0].Title != "Group Sprint Review" {
		t.Fatalf("4-arg group query leaked DM task: %+v", got4)
	}
}

func TestSemanticDeduplication(t *testing.T) {
	t.Parallel()

	db, acct1, _ := setupTaskTestDB(t)
	svc, err := NewService(db, nil, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	first, created1, err := svc.FindOrUpsertFromAI(t.Context(), CreateInput{
		AccountID:      acct1,
		Title:          "Gửi báo giá hợp đồng Alpha",
		Priority:       "medium",
		RequesterUID:   "u1",
		SourceThreadID: "t1",
	})
	if err != nil || !created1 {
		t.Fatalf("first FindOrUpsertFromAI = (%+v, %v, %v)", first, created1, err)
	}

	// Minor phrasing variation with diacritics/priority bump should deduplicate into existing task.
	second, created2, err := svc.FindOrUpsertFromAI(t.Context(), CreateInput{
		AccountID:      acct1,
		Title:          "Gui bao gia hop dong Alpha",
		Priority:       "urgent",
		RequesterUID:   "u1",
		SourceThreadID: "t1",
	})
	if err != nil || created2 {
		t.Fatalf("second FindOrUpsertFromAI = (%+v, %v, %v), want deduplicated", second, created2, err)
	}
	if second.ID != first.ID || second.Priority != "urgent" {
		t.Fatalf("expected merged task %s with urgent priority, got %+v", first.ID, second)
	}
}

type mockNotifier struct {
	mu   sync.Mutex
	msgs []string
}

func (m *mockNotifier) SendNotification(_ context.Context, _ string, text string, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.msgs = append(m.msgs, text)
	return nil
}

func TestSchedulerMorningBriefEODAndOverdue(t *testing.T) {
	t.Parallel()

	db, acct1, _ := setupTaskTestDB(t)
	now := time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC) // 08:00 Asia/Ho_Chi_Minh
	svc, err := NewService(db, nil, func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	if _, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID: acct1,
		Title:     "Send invoice",
		DueAt:     now.Add(-1 * time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	notifier := &mockNotifier{}
	sched, err := NewScheduler(svc, notifier, SchedulerConfig{
		Timezone:    "Asia/Ho_Chi_Minh",
		MorningTime: "08:00",
		EODTime:     "17:30",
	}, slog.New(slog.DiscardHandler), func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}

	// Step at 08:00 ICT -> overdue nudge + Morning Brief.
	sched.Step(t.Context())
	// Duplicate step at same 08:00 minute -> must NOT re-send Morning Brief or nudge.
	sched.Step(t.Context())

	notifier.mu.Lock()
	countMorning := len(notifier.msgs)
	notifier.mu.Unlock()
	if countMorning != 2 {
		t.Fatalf("expected 2 notifications (1 overdue + 1 morning brief), got %d", countMorning)
	}

	// Advance to 17:30 ICT -> EOD Digest.
	now = time.Date(2026, 12, 21, 10, 30, 0, 0, time.UTC)
	sched.Step(t.Context())

	notifier.mu.Lock()
	countTotal := len(notifier.msgs)
	notifier.mu.Unlock()
	if countTotal != 3 {
		t.Fatalf("expected 3 notifications after EOD, got %d", countTotal)
	}
}

type stubReminderZaloMgr struct {
	zalo.AccountManager
	mu      sync.Mutex
	created int
	edited  int
	removed int
}

func (s *stubReminderZaloMgr) CreateReminder(_ context.Context, _, _, _, _ string, _ int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.created++
	return "rem-100", nil
}

func (s *stubReminderZaloMgr) EditReminder(_ context.Context, _, _, _, _, _ string, _ int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edited++
	return nil
}

func (s *stubReminderZaloMgr) RemoveReminder(_ context.Context, _, _, _, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed++
	return nil
}

func TestTwoWayBoardTaskSync(t *testing.T) {
	t.Parallel()

	db, acct1, _ := setupTaskTestDB(t)
	zm := &stubReminderZaloMgr{}
	svc, err := NewService(db, zm, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	due := time.Now().Add(2 * time.Hour).Unix()
	created, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID:      acct1,
		Title:          "Contract Signoff",
		SourceThreadID: "group-1",
		SourceThreadTy: "group",
		DueAt:          due,
		SyncReminder:   true,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if created.ZaloReminderID != "rem-100" {
		t.Fatalf("ZaloReminderID = %q, want rem-100", created.ZaloReminderID)
	}

	var boardTitle string
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT title FROM zalo_boards WHERE account_id = ? AND thread_id = 'group-1' AND board_id = 'rem-100'
	`, acct1).Scan(&boardTitle); err != nil || boardTitle != "Contract Signoff" {
		t.Fatalf("expected board row synced from task, got (%q, %v)", boardTitle, err)
	}

	// Task update -> updates Zalo reminder & zalo_boards.
	newTitle := "Contract Signoff v2"
	if _, err := svc.UpdateTask(t.Context(), created.ID, UpdateInput{
		Title:          &newTitle,
		SourceThreadTy: "group",
	}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if zm.edited != 1 {
		t.Fatalf("expected 1 EditReminder call, got %d", zm.edited)
	}

	// Board -> Task sync updates title/status without looping back to EditReminder.
	synced, err := svc.SyncFromBoardReminder(t.Context(), acct1, "group-1", "rem-100", "Board Renamed", due+3600, true, false)
	if err != nil || synced == nil || synced.Title != "Board Renamed" || synced.Status != "done" {
		t.Fatalf("unexpected SyncFromBoardReminder update: (%+v, %v)", synced, err)
	}
	if zm.edited != 1 {
		t.Fatalf("SyncFromBoardReminder must not echo EditReminder back, got edited=%d", zm.edited)
	}

	// Board -> Task new reminder creates linked task.
	boardCreated, err := svc.SyncFromBoardReminder(t.Context(), acct1, "group-1", "rem-200", "Weekly Standup", due, false, false)
	if err != nil || boardCreated == nil || boardCreated.ZaloReminderID != "rem-200" {
		t.Fatalf("expected new task from board reminder, got (%+v, %v)", boardCreated, err)
	}

	// DeleteTask removes Zalo reminder & zalo_boards row.
	if err := svc.DeleteTask(t.Context(), created.ID); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	if zm.removed != 1 {
		t.Fatalf("expected 1 RemoveReminder call, got %d", zm.removed)
	}
}

type stubNoOutreachZaloMgr struct {
	zalo.AccountManager
	mu        sync.Mutex
	sentTexts int
	sentMsgs  int
}

func (s *stubNoOutreachZaloMgr) SendText(_ context.Context, _ string, _ zalo.SendTextRequest) (string, error) {
	s.mu.Lock()
	s.sentTexts++
	s.mu.Unlock()
	return "err", nil
}

func (s *stubNoOutreachZaloMgr) SendMessage(_ context.Context, _ string, _ zalo.SendMessageRequest) (zalo.SendMessageResult, error) {
	s.mu.Lock()
	s.sentMsgs++
	s.mu.Unlock()
	return zalo.SendMessageResult{}, nil
}

func TestSchedulerOwnerFollowupsAndZeroContactOutreachSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "followup.db"))
		if err != nil {
			t.Fatalf("open db: %v", err)
		}
		defer func() { _ = db.Close() }()

		acct1 := uuid.NewV7().String()
		now := time.Now()
		nowSec := now.Unix()
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
			VALUES (?, 'Work', 'imei-fu', 'ua-fu', ?, ?)
		`, acct1, nowSec, nowSec); err != nil {
			t.Fatalf("insert account: %v", err)
		}

		zm := &stubNoOutreachZaloMgr{}
		svc, err := NewService(db, zm, time.Now)
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}

		// 1. Stale task (updated 30h ago).
		staleTask, err := svc.CreateTask(t.Context(), CreateInput{
			AccountID:      acct1,
			Title:          "Send revised contract",
			SourceThreadID: "contact-123",
			SourceThreadTy: "user",
		})
		if err != nil {
			t.Fatalf("create stale task: %v", err)
		}
		if _, err := db.SQL().ExecContext(t.Context(), `UPDATE tasks SET updated_at = ? WHERE id = ?`, now.Add(-30*time.Hour).Unix(), staleTask.ID); err != nil {
			t.Fatalf("backdate stale task: %v", err)
		}

		// 2. Upcoming due task (due in 36h, recently created, within 48h due window).
		upcomingTask, err := svc.CreateTask(t.Context(), CreateInput{
			AccountID:      acct1,
			Title:          "Confirm delivery schedule",
			SourceThreadID: "contact-456",
			SourceThreadTy: "user",
			DueAt:          now.Add(36 * time.Hour).Unix(),
		})
		if err != nil {
			t.Fatalf("create upcoming task: %v", err)
		}

		// 3. Done task (even if old, must NEVER trigger follow-up).
		doneTask, err := svc.CreateTask(t.Context(), CreateInput{
			AccountID: acct1,
			Title:     "Completed task",
		})
		if err != nil {
			t.Fatalf("create done task: %v", err)
		}
		doneStatus := "done"
		if _, err := svc.UpdateTask(t.Context(), doneTask.ID, UpdateInput{Status: &doneStatus}); err != nil {
			t.Fatalf("mark done: %v", err)
		}
		if _, err := db.SQL().ExecContext(t.Context(), `UPDATE tasks SET updated_at = ? WHERE id = ?`, now.Add(-48*time.Hour).Unix(), doneTask.ID); err != nil {
			t.Fatalf("backdate done task: %v", err)
		}

		notifier := &mockNotifier{}
		var fuMu sync.Mutex
		var wsFollowups []Task
		sched, err := NewScheduler(svc, notifier, SchedulerConfig{
			Timezone:           "UTC",
			MorningTime:        "23:59",
			EODTime:            "23:59",
			TickInterval:       1 * time.Hour,
			StaleTaskThreshold: 24 * time.Hour,
			FollowupCooldown:   24 * time.Hour,
			FollowupDueWindow:  48 * time.Hour,
			OnFollowup: func(_ context.Context, tk Task, _ string) {
				fuMu.Lock()
				wsFollowups = append(wsFollowups, tk)
				fuMu.Unlock()
			},
		}, slog.New(slog.DiscardHandler), time.Now)
		if err != nil {
			t.Fatalf("NewScheduler: %v", err)
		}

		runCtx, cancel := context.WithCancel(t.Context())
		doneCh := make(chan struct{})
		go func() {
			defer close(doneCh)
			sched.Run(runCtx)
		}()

		// Advance 1h -> first tick triggers owner follow-ups for stale + upcoming tasks.
		time.Sleep(1*time.Hour + time.Millisecond)
		synctest.Wait()

		notifier.mu.Lock()
		botCount1 := len(notifier.msgs)
		botMsgs1 := append([]string(nil), notifier.msgs...)
		notifier.mu.Unlock()
		fuMu.Lock()
		wsCount1 := len(wsFollowups)
		fuMu.Unlock()
		if botCount1 != 2 || wsCount1 != 2 {
			t.Fatalf("expected 2 bot + 2 ws followups on first pass, got bot=%d ws=%d (%v)", botCount1, wsCount1, botMsgs1)
		}
		joined := strings.Join(botMsgs1, "\n")
		if !strings.Contains(joined, "Send revised contract") || !strings.Contains(joined, "Confirm delivery schedule") || strings.Contains(joined, "Completed task") {
			t.Fatalf("unexpected followup messages: %q", joined)
		}

		gotStale, err := svc.GetTask(t.Context(), staleTask.ID)
		if err != nil {
			t.Fatalf("GetTask stale: %v", err)
		}
		if gotStale.FollowupCount != 1 || gotStale.LastFollowupAt == 0 {
			t.Fatalf("expected followup_count=1 and non-zero last_followup_at, got %+v", gotStale)
		}

		// Advance 5h (still within 24h FollowupCooldown) -> zero additional follow-ups.
		time.Sleep(5 * time.Hour)
		synctest.Wait()
		notifier.mu.Lock()
		botCount2 := len(notifier.msgs)
		notifier.mu.Unlock()
		if botCount2 != 2 {
			t.Fatalf("expected cooldown to suppress followups within 24h, got %d messages", botCount2)
		}

		// Advance 20h more (total 25h since first follow-up -> past 24h cooldown) -> follow-ups fire again.
		time.Sleep(20 * time.Hour)
		synctest.Wait()
		notifier.mu.Lock()
		botCount3 := len(notifier.msgs)
		notifier.mu.Unlock()
		if botCount3 <= 2 {
			t.Fatalf("expected followups to resume after 24h cooldown, got %d messages", botCount3)
		}

		gotStale, err = svc.GetTask(t.Context(), staleTask.ID)
		if err != nil {
			t.Fatalf("GetTask stale after cooldown: %v", err)
		}
		if gotStale.FollowupCount < 2 {
			t.Fatalf("expected staleTask followup_count >= 2, got %d", gotStale.FollowupCount)
		}
		gotUpcoming, err := svc.GetTask(t.Context(), upcomingTask.ID)
		if err != nil {
			t.Fatalf("GetTask upcoming: %v", err)
		}
		if gotUpcoming.FollowupCount < 2 {
			t.Fatalf("expected upcomingTask followup_count >= 2, got %d", gotUpcoming.FollowupCount)
		}

		// Zero outbound Personal Zalo messages to contacts!
		zm.mu.Lock()
		sentTexts := zm.sentTexts
		sentMsgs := zm.sentMsgs
		zm.mu.Unlock()
		if sentTexts != 0 || sentMsgs != 0 {
			t.Fatalf("task follow-up must NEVER contact external Zalo threads, got sentTexts=%d sentMsgs=%d", sentTexts, sentMsgs)
		}

		cancel()
		<-doneCh
	})
}

func TestSchedulerVietnameseLocaleAndBulkOperations(t *testing.T) {
	t.Parallel()

	db, acct1, _ := setupTaskTestDB(t)
	svc, err := NewService(db, nil, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO admin_accounts (id, username, display_name, password_hash, preferred_locale, created_at, updated_at)
		VALUES (1, 'admin', 'Admin', 'hash', 'vi', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("insert admin vi: %v", err)
	}

	t1, err := svc.CreateTask(t.Context(), CreateInput{AccountID: acct1, Title: "Gửi báo giá quý 4", Priority: "high"})
	if err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	t2, err := svc.CreateTask(t.Context(), CreateInput{AccountID: acct1, Title: "Kiểm tra hợp đồng", Priority: "medium"})
	if err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}

	// Verify Vietnamese digest & auto status note.
	digest, err := svc.BuildDigest(t.Context(), "Điểm tin buổi sáng", acct1)
	if err != nil {
		t.Fatalf("BuildDigest vi: %v", err)
	}
	if !strings.Contains(digest, "(2 đang mở)") || !strings.Contains(digest, "Mới") {
		t.Fatalf("expected Vietnamese digest formatting, got: %q", digest)
	}

	// Verify BulkUpdate rejects invalid status fail-fast.
	badStatus := "not_a_status"
	if _, err := svc.BulkUpdate(t.Context(), []string{t1.ID}, UpdateInput{Status: &badStatus}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("expected ErrInvalidTask for invalid bulk status, got %v", err)
	}

	// Verify BulkUpdate status=done updates both tasks, marks 100%, and records Vietnamese auto status note.
	doneStatus := "done"
	updRes, err := svc.BulkUpdate(t.Context(), []string{t1.ID, t2.ID, "missing-id", t1.ID}, UpdateInput{Status: &doneStatus})
	if err != nil {
		t.Fatalf("BulkUpdate done: %v", err)
	}
	if len(updRes.Succeeded) != 2 || len(updRes.Failed) != 1 || updRes.Failed[0].Code != "task_not_found" {
		t.Fatalf("unexpected BulkUpdate result: %+v", updRes)
	}
	got1, err := svc.GetTask(t.Context(), t1.ID)
	if err != nil || got1.Status != "done" || got1.ProgressPct != 100 {
		t.Fatalf("expected t1 done 100%%, got (%+v, %v)", got1, err)
	}
	var hasCreatedVI, hasDoneVI bool
	for _, upd := range got1.Updates {
		if upd.Note == "Đã tạo công việc" {
			hasCreatedVI = true
		}
		if strings.Contains(upd.Note, "Trạng thái: Hoàn thành (100%)") {
			hasDoneVI = true
		}
	}
	if !hasCreatedVI || !hasDoneVI {
		t.Fatalf("expected Vietnamese created + done auto status notes, got updates=%+v", got1.Updates)
	}

	// Verify BulkDelete deletes tasks, fires delete listener, and reports missing IDs cleanly.
	var deletedIDs []string
	svc.SetDeleteListener(func(_ context.Context, taskID, _ string) {
		deletedIDs = append(deletedIDs, taskID)
	})
	delRes := svc.BulkDelete(t.Context(), []string{t1.ID, t2.ID, "nonexistent-task"})
	if len(delRes.Succeeded) != 2 || len(delRes.Failed) != 1 || delRes.Failed[0].Code != "task_not_found" {
		t.Fatalf("unexpected BulkDelete result: %+v", delRes)
	}
	if len(deletedIDs) != 2 {
		t.Fatalf("expected 2 delete listener callbacks, got %d", len(deletedIDs))
	}
	remaining, err := svc.ListTasks(t.Context(), acct1)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected 0 remaining tasks, got %d (err=%v)", len(remaining), err)
	}
}

type stubTodoZaloMgr struct {
	zalo.AccountManager
	unsupported bool
	created     int
	updated     int
	deleted     int
}

func (s *stubTodoZaloMgr) CreatePersonalTodo(_ context.Context, _ string, _ zalo.PersonalTodoInput) (string, error) {
	s.created++
	if s.unsupported {
		return "", zalo.ErrPersonalTodoUnsupported
	}
	return "ztodo-100", nil
}

func (s *stubTodoZaloMgr) UpdatePersonalTodoStatus(_ context.Context, _, _ string, _ bool) error {
	s.updated++
	if s.unsupported {
		return zalo.ErrPersonalTodoUnsupported
	}
	return nil
}

func (s *stubTodoZaloMgr) DeletePersonalTodo(_ context.Context, _, _ string) error {
	s.deleted++
	if s.unsupported {
		return zalo.ErrPersonalTodoUnsupported
	}
	return nil
}

func TestTaskZaloPersonalTodoSyncAndMinus69Fallback(t *testing.T) {
	t.Parallel()

	db, acct1, _ := setupTaskTestDB(t)
	zm := &stubTodoZaloMgr{}
	svc, err := NewService(db, zm, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// 1. Create with SyncToZalo=true persists zalo_todo_id.
	tk, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID:  acct1,
		Title:      "Sync todo",
		SyncToZalo: true,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if tk.ZaloTodoID != "ztodo-100" || tk.ZaloSyncFallback || zm.created != 1 {
		t.Fatalf("unexpected created todo sync state: %+v created=%d", tk, zm.created)
	}

	// 2. Marking done via Status OR ProgressPct=100 syncs status update.
	done := "done"
	upd, err := svc.UpdateTask(t.Context(), tk.ID, UpdateInput{Status: &done})
	if err != nil || upd.ZaloSyncFallback || zm.updated != 1 {
		t.Fatalf("UpdateTask todo sync failed: %+v err=%v updated=%d", upd, err, zm.updated)
	}
	tkProg, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID:  acct1,
		Title:      "Progress 100 todo",
		SyncToZalo: true,
	})
	if err != nil {
		t.Fatalf("CreateTask prog: %v", err)
	}
	p100 := 100
	updProg, err := svc.UpdateTask(t.Context(), tkProg.ID, UpdateInput{ProgressPct: &p100})
	if err != nil || updProg.Status != "done" || zm.updated != 2 {
		t.Fatalf("UpdateTask ProgressPct=100 todo sync failed: %+v err=%v updated=%d", updProg, err, zm.updated)
	}

	// 3. DeleteTask deletes linked personal todo.
	if err := svc.DeleteTask(t.Context(), tk.ID); err != nil || zm.deleted != 1 {
		t.Fatalf("DeleteTask todo sync failed: err=%v deleted=%d", err, zm.deleted)
	}

	// 4. Error -69 (ErrPersonalTodoUnsupported) falls back cleanly to local SQLite with ZaloSyncFallback=true.
	zm.unsupported = true
	tk2, err := svc.CreateTask(t.Context(), CreateInput{
		AccountID:  acct1,
		Title:      "Fallback todo",
		SyncToZalo: true,
	})
	if err != nil {
		t.Fatalf("CreateTask -69 fallback should not fail: %v", err)
	}
	if tk2.ZaloTodoID != "" || !tk2.ZaloSyncFallback {
		t.Fatalf("expected ZaloSyncFallback=true and empty ZaloTodoID, got %+v", tk2)
	}
	synced, err := svc.SyncTaskToZalo(t.Context(), tk2.ID)
	if err != nil || !synced.ZaloSyncFallback {
		t.Fatalf("SyncTaskToZalo -69 fallback failed: (%+v, %v)", synced, err)
	}
}
