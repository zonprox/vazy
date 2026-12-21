package policy

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"vazy/internal/storage"
	"vazy/internal/zalo"
)

func setupPolicyTestDB(t *testing.T) (*storage.DB, string) {
	t.Helper()
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "policy.db"))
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
	return db, acctID
}

func TestModesAntiLoopTakeoverAndQuietHours(t *testing.T) {
	t.Parallel()

	db, acctID := setupPolicyTestDB(t)
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC) // 22:00 Asia/Ho_Chi_Minh
	eng, err := NewEngine(db, "Asia/Ho_Chi_Minh", func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	// Default scope must fail closed ("ignore", allow_auto_task=false, allow_status_query=false)
	// so unchecked users and groups are never read.
	def, found, err := eng.GetScope(t.Context(), acctID, "thread-1", "user")
	if err != nil {
		t.Fatalf("GetScope: %v", err)
	}
	if found || def.Mode != ModeIgnore || def.AllowAutoTask || def.AllowStatusQuery {
		t.Fatalf("unexpected default scope: found=%v scope=%+v", found, def)
	}

	// Unknown / unchecked thread must be dropped immediately before reading or storage.
	res, err := eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-unchecked", ThreadType: "group", ZaloMsgID: "m0", Text: "Private group chat",
	})
	if err != nil || res.Action != ActionDropIgnore {
		t.Fatalf("EvaluateIncoming unchecked thread = (%+v, %v), want drop_ignore", res, err)
	}

	// EnsureThreadKnown discovers metadata as ModeIgnore and does not enable reading.
	if err := eng.EnsureThreadKnown(t.Context(), acctID, "thread-discovered", "group", "Family Group", ""); err != nil {
		t.Fatalf("EnsureThreadKnown: %v", err)
	}
	disc, found, err := eng.GetScope(t.Context(), acctID, "thread-discovered", "group")
	if err != nil || !found || disc.Mode != ModeIgnore || disc.AllowAutoTask {
		t.Fatalf("EnsureThreadKnown scope = (found=%v, %+v, err=%v), want mode=ignore allow_auto_task=false", found, disc, err)
	}
	hasEnabled, err := eng.HasEnabledScopes(t.Context(), acctID)
	if err != nil || hasEnabled {
		t.Fatalf("HasEnabledScopes before opt-in = (%v, %v), want false", hasEnabled, err)
	}

	// Upsert copilot policy with persona settings.
	mode := ModeCopilot
	role := "client"
	pronouns := "anh_em"
	allowQuery := true
	thresh := 0.90
	updated, err := eng.UpsertScope(t.Context(), acctID, "thread-1", ScopeUpdate{
		Mode:                &mode,
		RelationRole:        &role,
		PronounsProfile:     &pronouns,
		AllowStatusQuery:    &allowQuery,
		ConfidenceThreshold: &thresh,
	})
	if err != nil {
		t.Fatalf("UpsertScope: %v", err)
	}
	if updated.Mode != ModeCopilot || updated.RelationRole != "client" || !updated.AllowStatusQuery {
		t.Fatalf("unexpected updated scope: %+v", updated)
	}
	hasEnabled, err = eng.HasEnabledScopes(t.Context(), acctID)
	if err != nil || !hasEnabled {
		t.Fatalf("HasEnabledScopes after opt-in = (%v, %v), want true", hasEnabled, err)
	}

	// Normal incoming contact message -> copilot.
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m1", Text: "Hello",
	})
	if err != nil || res.Action != ActionCopilot {
		t.Fatalf("EvaluateIncoming = (%+v, %v), want copilot", res, err)
	}

	// Bot-sent message echo -> drop_anti_loop (both cache and SQLite).
	eng.RecordBotSent(acctID, "bot-msg-1")
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "bot-msg-1", IsSelf: true,
	})
	if err != nil || res.Action != ActionDropAntiLoop {
		t.Fatalf("EvaluateIncoming bot echo = (%+v, %v), want drop_anti_loop", res, err)
	}

	// Owner manual reply -> triggers 30m human takeover.
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "owner-msg-1", IsSelf: true,
	})
	if err != nil || res.Action != ActionTakeover {
		t.Fatalf("EvaluateIncoming owner reply = (%+v, %v), want takeover", res, err)
	}

	// Follow-up contact message 5m later -> downgraded to observe during takeover.
	now = now.Add(5 * time.Minute)
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m2", Text: "Ping",
	})
	if err != nil || res.Action != ActionObserve || res.Reason != "human_takeover_cooldown" {
		t.Fatalf("EvaluateIncoming during takeover = (%+v, %v), want observe/takeover", res, err)
	}

	// Early manual resume via TriggerTakeover(0) clears cooldown immediately.
	until, err := eng.TriggerTakeover(t.Context(), acctID, "thread-1", "user", 0)
	if err != nil || until != 0 {
		t.Fatalf("TriggerTakeover(0) = (%d, %v), want (0, nil)", until, err)
	}
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m2b", Text: "Ping after resume",
	})
	if err != nil || res.Action != ActionCopilot {
		t.Fatalf("EvaluateIncoming after manual resume = (%+v, %v), want copilot", res, err)
	}

	// Re-pause via TriggerTakeover(30m) and verify natural expiry past 30m.
	if until, err = eng.TriggerTakeover(t.Context(), acctID, "thread-1", "user", DefaultTakeoverDuration); err != nil || until <= now.Unix() {
		t.Fatalf("TriggerTakeover(30m) = (%d, %v), want > %d", until, err, now.Unix())
	}

	// Advance past 30m takeover -> copilot resumes.
	now = now.Add(30 * time.Minute)
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m3", Text: "Ping again",
	})
	if err != nil || res.Action != ActionCopilot {
		t.Fatalf("EvaluateIncoming after takeover = (%+v, %v), want copilot", res, err)
	}

	// Enable overnight quiet hours (22:00 - 07:00 Asia/Ho_Chi_Minh; current UTC 15:35 = 22:35 ICT).
	autoMode := ModeAutonomous
	if _, err := eng.UpsertScope(t.Context(), acctID, "thread-1", ScopeUpdate{
		Mode: &autoMode,
		QuietHours: &QuietHours{
			Enabled:  true,
			Start:    "22:00",
			End:      "07:00",
			Timezone: "Asia/Ho_Chi_Minh",
		},
	}); err != nil {
		t.Fatalf("UpsertScope quiet hours: %v", err)
	}
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m4",
	})
	if err != nil || res.Action != ActionObserve || res.Reason != "quiet_hours_active" {
		t.Fatalf("EvaluateIncoming in quiet hours = (%+v, %v), want observe/quiet_hours_active", res, err)
	}

	// Ignore mode drops immediately.
	ignoreMode := ModeIgnore
	if _, err := eng.UpsertScope(t.Context(), acctID, "thread-1", ScopeUpdate{Mode: &ignoreMode}); err != nil {
		t.Fatalf("UpsertScope ignore: %v", err)
	}
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m5",
	})
	if err != nil || res.Action != ActionDropIgnore {
		t.Fatalf("EvaluateIncoming ignore = (%+v, %v), want drop_ignore", res, err)
	}

	// Validation rejects invalid mode or out-of-range confidence.
	badMode := Mode("invalid")
	if _, err := eng.UpsertScope(t.Context(), acctID, "thread-1", ScopeUpdate{Mode: &badMode}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for invalid mode, got %v", err)
	}
	badThresh := 1.5
	if _, err := eng.UpsertScope(t.Context(), acctID, "thread-1", ScopeUpdate{ConfidenceThreshold: &badThresh}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for threshold > 1, got %v", err)
	}
}
