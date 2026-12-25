package storage

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	sqlite3 "github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	"github.com/ncruces/go-sqlite3/ext/vec1"
)

func TestChallengerMigrationV1ToV2WithAllExistingRowStates(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "v1_all_states.db")

	rawDB, err := driver.Open(buildDSN(dbPath), func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		t.Fatalf("driver.Open v1: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, migrations[0].sql); err != nil {
		t.Fatalf("apply v1 sql: %v", err)
	}
	now := time.Now().Unix()
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(1, ?)`, now); err != nil {
		t.Fatalf("record v1: %v", err)
	}

	acctID := uuid.NewV7().String()
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Work', 'imei-1', 'ua-1', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	for _, mode := range []string{"ignore", "observe", "copilot", "autonomous"} {
		if _, err := rawDB.ExecContext(ctx, `
			INSERT INTO thread_policies (account_id, thread_id, thread_type, mode, updated_at)
			VALUES (?, ?, 'user', ?, ?)
		`, acctID, "th-"+mode, mode, now); err != nil {
			t.Fatalf("insert thread_policy %s: %v", mode, err)
		}
	}

	for _, st := range []string{"new", "in_progress", "waiting", "overdue", "done", "archived"} {
		if _, err := rawDB.ExecContext(ctx, `
			INSERT INTO tasks (id, account_id, title, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
		`, uuid.NewV7().String(), acctID, "Task "+st, st, now-10000, now-10000); err != nil {
			t.Fatalf("insert task %s: %v", st, err)
		}
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close v1 db: %v", err)
	}

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open v1->v2: %v", err)
	}
	defer func() { _ = db.Close() }()

	var countPolicies int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM thread_policies WHERE task_creation_mode = 'auto'`).Scan(&countPolicies); err != nil {
		t.Fatalf("count policies: %v", err)
	}
	if countPolicies != 4 {
		t.Fatalf("expected 4 migrated thread_policies with task_creation_mode='auto', got %d", countPolicies)
	}

	var countTasks int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE last_followup_at = 0 AND followup_count = 0`).Scan(&countTasks); err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if countTasks != 6 {
		t.Fatalf("expected 6 migrated tasks with zeroed followup cols, got %d", countTasks)
	}

	// Verify CHECK constraint rejects invalid task_creation_mode.
	if _, err := db.SQL().ExecContext(ctx, `
		UPDATE thread_policies SET task_creation_mode = 'manual' WHERE account_id = ? AND thread_id = 'th-copilot'
	`, acctID); err == nil {
		t.Fatalf("expected CHECK constraint failure for invalid task_creation_mode='manual'")
	}
}
