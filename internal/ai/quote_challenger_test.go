package ai

import (
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"vazy/internal/approval"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
)

func TestAgentResolveActorNamesSkipsPlaceholderContactAndUsesGroupMember(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "ai-quote-placeholder.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 71)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO admin_accounts (id, username, display_name, password_hash, preferred_locale, created_at, updated_at)
		VALUES (1, 'admin', 'Admin', 'hash', 'vi', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("insert admin: %v", err)
	}
	acctID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'self-uid-1', 'Work', 'imei-qr', 'ua', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	// Placeholder contact row (zalo_name == uid, display_name == uid, alias == ''),
	// while zalo_group_members holds the actual display name.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, alias, updated_at)
		VALUES (?, 'u-member-uid', 'u-member-uid', 'u-member-uid', '', ?)
	`, acctID, now); err != nil {
		t.Fatalf("insert placeholder contact: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_group_members (account_id, group_id, user_id, role, display_name, status, updated_at)
		VALUES (?, 'g-main', 'u-member-uid', 'member', 'Minh Nhóm', 'active', ?)
	`, acctID, now); err != nil {
		t.Fatalf("insert group member: %v", err)
	}

	reg, err := NewRegistry(t.Context(), db, vault, "")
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
	agent, err := NewAgent(db, reg, pol, appQ, taskSvc, &fakeZaloMgr{}, nil, nil, nil, AgentConfig{})
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}

	payload := agent.buildWSMessagePayload(t.Context(), "m-placeholder", zalo.IncomingEvent{
		AccountID:  acctID,
		ThreadID:   "g-main",
		ThreadType: "group",
		SenderUID:  "u-other",
		ReplyQuote: &zalo.QuoteSpec{
			MsgID:     "zm-1",
			OwnerUID:  "u-member-uid",
			OwnerName: "Owner",
			Text:      "Gửi báo cáo",
		},
	})
	rq, _ := payload["reply_quote"].(map[string]any)
	if rq["sender_name"] != "Minh Nhóm" {
		t.Fatalf("expected group member fallback 'Minh Nhóm' when zalo_contacts has UID-only placeholder, got %+v", rq)
	}
}
