package task

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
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
