package policy

import (
	"errors"
	"path/filepath"
	"strings"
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

	// Owner manual reply in Copilot mode does NOT auto-pause Copilot drafting for 30m.
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "owner-msg-1", IsSelf: true,
	})
	if err != nil || res.Action != ActionTakeover || res.Reason != "owner_manual_reply" {
		t.Fatalf("EvaluateIncoming copilot owner reply = (%+v, %v), want takeover/owner_manual_reply", res, err)
	}

	// Follow-up contact message 5m later in Copilot mode still drafts (no auto-pause).
	now = now.Add(5 * time.Minute)
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m2", Text: "Ping",
	})
	if err != nil || res.Action != ActionCopilot {
		t.Fatalf("EvaluateIncoming copilot after owner reply = (%+v, %v), want copilot", res, err)
	}

	// Explicit manual pause via TriggerTakeover(30m) DOES pause Copilot until resumed or expired.
	until, err := eng.TriggerTakeover(t.Context(), acctID, "thread-1", "user", DefaultTakeoverDuration)
	if err != nil || until <= now.Unix() {
		t.Fatalf("TriggerTakeover(30m) = (%d, %v), want > %d", until, err, now.Unix())
	}
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m2-paused", Text: "Ping paused",
	})
	if err != nil || res.Action != ActionObserve || res.Reason != "human_takeover_cooldown" {
		t.Fatalf("EvaluateIncoming during explicit pause = (%+v, %v), want observe/human_takeover_cooldown", res, err)
	}

	// Early manual resume via TriggerTakeover(0) clears cooldown immediately.
	until, err = eng.TriggerTakeover(t.Context(), acctID, "thread-1", "user", 0)
	if err != nil || until != 0 {
		t.Fatalf("TriggerTakeover(0) = (%d, %v), want (0, nil)", until, err)
	}
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m2b", Text: "Ping after resume",
	})
	if err != nil || res.Action != ActionCopilot {
		t.Fatalf("EvaluateIncoming after manual resume = (%+v, %v), want copilot", res, err)
	}

	// In Autonomous mode, owner manual reply triggers 30m human takeover cooldown automatically.
	autoMode := ModeAutonomous
	if _, err := eng.UpsertScope(t.Context(), acctID, "thread-1", ScopeUpdate{Mode: &autoMode}); err != nil {
		t.Fatalf("UpsertScope autonomous: %v", err)
	}
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "owner-auto-1", IsSelf: true,
	})
	if err != nil || res.Action != ActionTakeover || res.Reason != "owner_manual_reply_takeover" {
		t.Fatalf("EvaluateIncoming autonomous owner reply = (%+v, %v), want takeover/owner_manual_reply_takeover", res, err)
	}
	res, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "thread-1", ThreadType: "user", ZaloMsgID: "m2c", Text: "Ping during auto takeover",
	})
	if err != nil || res.Action != ActionObserve || res.Reason != "human_takeover_cooldown" {
		t.Fatalf("EvaluateIncoming autonomous during takeover = (%+v, %v), want observe/human_takeover_cooldown", res, err)
	}

	// Switching mode via UpsertScope clears stale takeover immediately.
	copilotAgain := ModeCopilot
	switched, err := eng.UpsertScope(t.Context(), acctID, "thread-1", ScopeUpdate{Mode: &copilotAgain})
	if err != nil || switched.TakeoverUntil != 0 {
		t.Fatalf("UpsertScope mode switch takeover_until = (%d, %v), want (0, nil)", switched.TakeoverUntil, err)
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

func TestListScopesResolvesNamesAvatarsTypesAndSortsNamedFirst(t *testing.T) {
	t.Parallel()

	db, acctID := setupPolicyTestDB(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	eng, err := NewEngine(db, "Asia/Ho_Chi_Minh", func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	ts := now.Unix()

	// 1. Poisoned tp.display_name == thread_id must fall back to zalo_contacts name + avatar.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, avatar_url, is_friend, updated_at)
		VALUES (?, '1398368372169502401', 'Trần Minh', 'Minh Trần', 'https://cdn.example/minh.jpg', 1, ?)
	`, acctID, ts); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, avatar_url, mode, updated_at)
		VALUES (?, '1398368372169502401', 'user', '1398368372169502401', '', 'ignore', ?)
	`, acctID, ts); err != nil {
		t.Fatalf("seed poisoned scope: %v", err)
	}

	// 2. Group misclassified as 'user' in thread_policies must resolve as 'group' with zalo_groups name + avatar.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_groups (account_id, group_id, name, avatar_url, updated_at)
		VALUES (?, '990011223344556677', 'Dự án Alpha', 'https://cdn.example/alpha.jpg', ?)
	`, acctID, ts); err != nil {
		t.Fatalf("seed group: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, avatar_url, mode, updated_at)
		VALUES (?, '990011223344556677', 'user', '', '', 'ignore', ?)
	`, acctID, ts); err != nil {
		t.Fatalf("seed misclassified group scope: %v", err)
	}

	// 3. Conversation name in zalo_conversations (e.g. My Cloud) resolves when tp.display_name is empty.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, avatar_url, updated_at)
		VALUES (?, '222222222222222222', 'user', 'My Cloud', 'https://cdn.example/cloud.jpg', ?)
	`, acctID, ts); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, mode, updated_at)
		VALUES (?, '222222222222222222', 'user', '', 'ignore', ?)
	`, acctID, ts); err != nil {
		t.Fatalf("seed conv scope: %v", err)
	}

	// 4. Non-friend with inbound message sender_name resolves from messages.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, is_self, sent_at, created_at)
		VALUES ('m-stranger', ?, '333333333333333333', 'zm-s1', '333333333333333333', 'Khách Lạ', 'webchat', 'Chào bạn', 0, ?, ?)
	`, acctID, ts*1000, ts); err != nil {
		t.Fatalf("seed message: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, mode, updated_at)
		VALUES (?, '333333333333333333', 'user', '', 'ignore', ?)
	`, acctID, ts); err != nil {
		t.Fatalf("seed stranger scope: %v", err)
	}

	// 5. Truly unnamed numeric ID ('100000000000000001') must sort LAST (after all named scopes, despite '1' < 'd').
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, mode, updated_at)
		VALUES (?, '100000000000000001', 'user', '', 'ignore', ?)
	`, acctID, ts); err != nil {
		t.Fatalf("seed unnamed scope: %v", err)
	}

	scopes, err := eng.ListScopes(t.Context(), acctID)
	if err != nil {
		t.Fatalf("ListScopes: %v", err)
	}
	if len(scopes) != 5 {
		t.Fatalf("expected 5 scopes, got %d: %+v", len(scopes), scopes)
	}

	// Unnamed numeric ID must be placed LAST after all 4 resolved names.
	if scopes[4].ThreadID != "100000000000000001" || scopes[4].DisplayName != "100000000000000001" {
		t.Fatalf("expected unnamed numeric ID sorted last, got order: %+v", scopes)
	}

	byID := make(map[string]Scope, len(scopes))
	for _, s := range scopes {
		byID[s.ThreadID] = s
	}
	if got := byID["1398368372169502401"]; got.DisplayName != "Minh Trần" || got.OriginalName != "Trần Minh" || got.AvatarURL != "https://cdn.example/minh.jpg" {
		t.Fatalf("poisoned contact scope = %+v", got)
	}
	if got := byID["990011223344556677"]; got.ThreadType != "group" || got.DisplayName != "Dự án Alpha" || got.AvatarURL != "https://cdn.example/alpha.jpg" {
		t.Fatalf("misclassified group scope = %+v", got)
	}
	if got := byID["222222222222222222"]; got.DisplayName != "My Cloud" || got.AvatarURL != "https://cdn.example/cloud.jpg" {
		t.Fatalf("conversation scope = %+v", got)
	}
	if got := byID["333333333333333333"]; got.DisplayName != "Khách Lạ" {
		t.Fatalf("message-fallback scope = %+v", got)
	}

	// UpsertScope with display_name == thread_id must NEVER poison thread_policies.display_name in SQLite.
	mode := ModeObserve
	rawID := "100000000000000001"
	if _, err := eng.UpsertScope(t.Context(), acctID, rawID, ScopeUpdate{
		DisplayName: &rawID,
		Mode:        &mode,
	}); err != nil {
		t.Fatalf("UpsertScope unnamed: %v", err)
	}
	var persistedName string
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT display_name FROM thread_policies WHERE account_id = ? AND thread_id = ?
	`, acctID, rawID).Scan(&persistedName); err != nil {
		t.Fatalf("query persisted display_name: %v", err)
	}
	if persistedName != "" {
		t.Fatalf("expected empty persisted display_name instead of raw thread_id, got %q", persistedName)
	}
}

func TestDetailedReplySettingsCustomPromptAndTakeoverCooldown(t *testing.T) {
	t.Parallel()

	db, acctID := setupPolicyTestDB(t)
	now := time.Date(2026, 12, 24, 5, 0, 0, 0, time.UTC)
	eng, err := NewEngine(db, "Asia/Ho_Chi_Minh", func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	// Defaults on unknown scope.
	def, found, err := eng.GetScope(t.Context(), acctID, "g-ops", "group")
	if err != nil || found {
		t.Fatalf("default GetScope = (found=%v, err=%v)", found, err)
	}
	if def.ReplyTone != ReplyToneNatural || def.ReplyLanguage != ReplyLanguageAuto ||
		def.ReplyLength != ReplyLengthMedium || !def.QuoteReply ||
		def.GroupReplyPolicy != GroupReplyAll || def.TakeoverCooldownMinutes != DefaultTakeoverCooldownMinutes ||
		def.TaskCreationMode != TaskCreationAuto || def.CustomPrompt != "" {
		t.Fatalf("unexpected default detailed reply settings: %+v", def)
	}

	// Persist detailed settings with custom prompt (including CRLF + control chars that should be sanitized).
	mode := ModeAutonomous
	tt := "group"
	tone := ReplyToneConcise
	lang := ReplyLanguageVI
	length := ReplyLengthShort
	quote := false
	gp := GroupReplyMentionsOnly
	cooldown := 15
	taskMode := TaskCreationConfirm
	prompt := "  Nhóm kỹ thuật.\r\nChỉ báo trạng thái deploy.\x00\x07\tGiữ ngắn gọn.  "

	saved, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{
		ThreadType:              &tt,
		Mode:                    &mode,
		CustomPrompt:            &prompt,
		ReplyTone:               &tone,
		ReplyLanguage:           &lang,
		ReplyLength:             &length,
		QuoteReply:              &quote,
		GroupReplyPolicy:        &gp,
		TakeoverCooldownMinutes: &cooldown,
		TaskCreationMode:        &taskMode,
	})
	if err != nil {
		t.Fatalf("UpsertScope detailed: %v", err)
	}
	wantPrompt := "Nhóm kỹ thuật.\nChỉ báo trạng thái deploy.\tGiữ ngắn gọn."
	if saved.CustomPrompt != wantPrompt || saved.ReplyTone != ReplyToneConcise ||
		saved.ReplyLanguage != ReplyLanguageVI || saved.ReplyLength != ReplyLengthShort ||
		saved.QuoteReply || saved.GroupReplyPolicy != GroupReplyMentionsOnly ||
		saved.TakeoverCooldownMinutes != 15 || saved.TaskCreationMode != TaskCreationConfirm {
		t.Fatalf("unexpected saved scope: %+v", saved)
	}
	// Verify ListScopes also returns task_creation_mode.
	listed, err := eng.ListScopes(t.Context(), acctID)
	if err != nil || len(listed) != 1 || listed[0].TaskCreationMode != TaskCreationConfirm {
		t.Fatalf("ListScopes task_creation_mode = (%+v, %v), want confirm", listed, err)
	}

	// Owner manual reply pauses autonomous mode for custom 15m cooldown (not hardcoded 30m).
	evRes, err := eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "g-ops", ThreadType: "group",
		ZaloMsgID: "owner-1", CliMsgID: "cli-owner-1", IsSelf: true, Text: "Để anh xem",
	})
	if err != nil || evRes.Action != ActionTakeover || evRes.Reason != "owner_manual_reply_takeover" {
		t.Fatalf("EvaluateIncoming owner reply = (%+v, %v)", evRes, err)
	}
	wantUntil := now.Add(15 * time.Minute).Unix()
	if evRes.Scope.TakeoverUntil != wantUntil {
		t.Fatalf("TakeoverUntil = %d, want %d (15m)", evRes.Scope.TakeoverUntil, wantUntil)
	}

	// Setting takeover_cooldown_minutes = 0 clears active pause immediately and disables future auto-pause.
	zero := 0
	saved, err = eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{
		TakeoverCooldownMinutes: &zero,
	})
	if err != nil {
		t.Fatalf("UpsertScope disable cooldown: %v", err)
	}
	if saved.TakeoverCooldownMinutes != 0 || saved.TakeoverUntil != 0 {
		t.Fatalf("expected cooldown=0 and takeover_until=0, got %+v", saved)
	}
	evRes, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "g-ops", ThreadType: "group",
		ZaloMsgID: "owner-2", CliMsgID: "cli-owner-2", IsSelf: true, Text: "Ping tiếp",
	})
	if err != nil || evRes.Action != ActionTakeover || evRes.Reason != "owner_manual_reply" || evRes.Scope.TakeoverUntil != 0 {
		t.Fatalf("EvaluateIncoming with cooldown=0 must not pause: (%+v, %v)", evRes, err)
	}
	// External message right after owner reply remains autonomous.
	evRes, err = eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "g-ops", ThreadType: "group",
		ZaloMsgID: "ext-1", IsSelf: false, Text: "Cập nhật giúp em",
	})
	if err != nil || evRes.Action != ActionAutonomous {
		t.Fatalf("EvaluateIncoming external with cooldown=0 = (%+v, %v), want autonomous", evRes, err)
	}

	// Pre-registered cli_msg_id must match anti-loop even before server zalo_msg_id is recorded.
	cooldown = 30
	if _, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{TakeoverCooldownMinutes: &cooldown}); err != nil {
		t.Fatalf("re-enable cooldown: %v", err)
	}
	eng.RecordBotSent(acctID, "1798089999123")
	echoRes, err := eng.EvaluateIncoming(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, ThreadID: "g-ops", ThreadType: "group",
		ZaloMsgID: "server-new-id-999", CliMsgID: "1798089999123", IsSelf: true, Text: "Bot reply",
	})
	if err != nil || echoRes.Action != ActionDropAntiLoop || echoRes.Reason != "bot_sent_echo" {
		t.Fatalf("WS echo matching pre-registered cli_msg_id = (%+v, %v), want drop_anti_loop", echoRes, err)
	}
	afterEcho, _, _ := eng.GetScope(t.Context(), acctID, "g-ops", "group")
	if afterEcho.TakeoverUntil != 0 {
		t.Fatalf("bot echo must never trigger takeover, got takeover_until=%d", afterEcho.TakeoverUntil)
	}

	// Validation errors for invalid enums, bounds, and oversized prompt.
	badTone := "sarcastic"
	if _, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{ReplyTone: &badTone}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for bad reply_tone, got %v", err)
	}
	badLang := "fr"
	if _, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{ReplyLanguage: &badLang}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for bad reply_language, got %v", err)
	}
	badLen := "novel"
	if _, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{ReplyLength: &badLen}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for bad reply_length, got %v", err)
	}
	badGP := "random"
	if _, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{GroupReplyPolicy: &badGP}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for bad group_reply_policy, got %v", err)
	}
	badCooldown := 2000
	if _, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{TakeoverCooldownMinutes: &badCooldown}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for out-of-range cooldown, got %v", err)
	}
	hugePrompt := strings.Repeat("a", MaxCustomPromptRunes+1)
	if _, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{CustomPrompt: &hugePrompt}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for oversized custom_prompt, got %v", err)
	}
	badTaskMode := "manual_only"
	if _, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{TaskCreationMode: &badTaskMode}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for bad task_creation_mode, got %v", err)
	}
	badConfirmBy := "manager"
	if _, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{TaskConfirmBy: &badConfirmBy}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for bad task_confirm_by, got %v", err)
	}
	confirmMode := TaskCreationConfirm
	confirmRequester := TaskConfirmByRequester
	savedConfirm, err := eng.UpsertScope(t.Context(), acctID, "g-ops", ScopeUpdate{
		TaskCreationMode: &confirmMode,
		TaskConfirmBy:    &confirmRequester,
	})
	if err != nil {
		t.Fatalf("UpsertScope requester confirmation: %v", err)
	}
	if savedConfirm.TaskCreationMode != TaskCreationConfirm || savedConfirm.TaskConfirmBy != TaskConfirmByRequester {
		t.Fatalf("unexpected saved task confirm mode: %+v", savedConfirm)
	}
}
