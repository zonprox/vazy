package storage

import (
	"context"
	"fmt"
	"time"
)

type migration struct {
	version int
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		sql: `
CREATE TABLE IF NOT EXISTS admin_accounts (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    username TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    preferred_locale TEXT NOT NULL DEFAULT 'en' CHECK (preferred_locale IN ('en', 'vi')),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS operator_sessions (
    session_hash TEXT PRIMARY KEY,
    admin_id INTEGER NOT NULL REFERENCES admin_accounts(id) ON DELETE CASCADE,
    user_agent_hash TEXT NOT NULL,
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_operator_sessions_expires ON operator_sessions(expires_at);

CREATE TABLE IF NOT EXISTS audit_logs (
    id TEXT PRIMARY KEY,
    admin_id INTEGER REFERENCES admin_accounts(id) ON DELETE SET NULL,
    event_type TEXT NOT NULL,
    account_id TEXT,
    actor TEXT NOT NULL,
    summary TEXT NOT NULL,
    metadata_json TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at DESC);

CREATE TABLE IF NOT EXISTS vault_secrets (
    key_id TEXT PRIMARY KEY,
    purpose TEXT NOT NULL,
    entity_id TEXT NOT NULL,
    key_version INTEGER NOT NULL DEFAULT 1,
    nonce_12b BLOB NOT NULL CHECK (length(nonce_12b) = 12),
    ciphertext BLOB NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_vault_purpose_entity ON vault_secrets(purpose, entity_id);

CREATE TABLE IF NOT EXISTS zalo_accounts (
    id TEXT PRIMARY KEY,
    zalo_uid TEXT UNIQUE,
    label TEXT NOT NULL,
    color_tag TEXT NOT NULL DEFAULT 'blue',
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    imei TEXT NOT NULL,
    user_agent TEXT NOT NULL,
    has_proxy INTEGER NOT NULL DEFAULT 0 CHECK (has_proxy IN (0, 1)),
    status TEXT NOT NULL DEFAULT 'disconnected' CHECK (status IN ('disconnected', 'qr_pending', 'connecting', 'connected', 'paused_duplicate_session', 'rate_limited', 'error')),
    last_error TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    last_connected_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS zalo_bots (
    id TEXT PRIMARY KEY,
    bot_zalo_id TEXT NOT NULL UNIQUE,
    label TEXT NOT NULL,
    username TEXT NOT NULL DEFAULT '',
    mode TEXT NOT NULL DEFAULT 'polling' CHECK (mode IN ('polling', 'webhook')),
    bound_account_id TEXT REFERENCES zalo_accounts(id) ON DELETE SET NULL,
    owner_ids_json TEXT NOT NULL DEFAULT '[]',
    webhook_url TEXT NOT NULL DEFAULT '',
    monthly_sent_count INTEGER NOT NULL DEFAULT 0,
    quota_month TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'disconnected' CHECK (status IN ('disconnected', 'running', 'quota_paused', 'error')),
    last_error TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS thread_policies (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL,
    thread_type TEXT NOT NULL CHECK (thread_type IN ('user', 'group')),
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    labels_json TEXT NOT NULL DEFAULT '[]',
    mode TEXT NOT NULL DEFAULT 'ignore' CHECK (mode IN ('ignore', 'observe', 'copilot', 'autonomous')),
    relation_role TEXT NOT NULL DEFAULT 'contact',
    pronouns_profile TEXT NOT NULL DEFAULT 'neutral',
    allow_auto_task INTEGER NOT NULL DEFAULT 0 CHECK (allow_auto_task IN (0, 1)),
    allow_status_query INTEGER NOT NULL DEFAULT 0 CHECK (allow_status_query IN (0, 1)),
    confidence_threshold REAL NOT NULL DEFAULT 0.85,
    takeover_until INTEGER NOT NULL DEFAULT 0,
    quiet_hours_json TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, thread_id)
);
CREATE INDEX IF NOT EXISTS idx_thread_policies_mode ON thread_policies(account_id, mode);

CREATE TABLE IF NOT EXISTS messages (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL,
    zalo_msg_id TEXT NOT NULL,
    cli_msg_id TEXT NOT NULL DEFAULT '',
    sender_uid TEXT NOT NULL,
    sender_name TEXT NOT NULL DEFAULT '',
    msg_type TEXT NOT NULL DEFAULT 'text',
    content_text TEXT NOT NULL DEFAULT '',
    media_extract TEXT NOT NULL DEFAULT '',
    raw_meta_json TEXT NOT NULL DEFAULT '{}',
    is_self INTEGER NOT NULL DEFAULT 0 CHECK (is_self IN (0, 1)),
    is_bot_sent INTEGER NOT NULL DEFAULT 0 CHECK (is_bot_sent IN (0, 1)),
    sent_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (account_id, zalo_msg_id)
);
CREATE INDEX IF NOT EXISTS idx_messages_thread_time ON messages(account_id, thread_id, sent_at DESC);

CREATE VIRTUAL TABLE IF NOT EXISTS message_fts USING fts5(
    msg_id UNINDEXED,
    account_id UNINDEXED,
    thread_id UNINDEXED,
    content_text,
    media_extract,
    tokenize = 'unicode61 remove_diacritics 0'
);

CREATE TABLE IF NOT EXISTS message_vector_index (
    vec_rowid INTEGER PRIMARY KEY AUTOINCREMENT,
    msg_id TEXT NOT NULL UNIQUE REFERENCES messages(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL,
    thread_id TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_msg_vec_scope ON message_vector_index(account_id, thread_id);

CREATE VIRTUAL TABLE IF NOT EXISTS message_vectors USING vec1;
INSERT INTO message_vectors(cmd, vector) VALUES('rebuild', '{index:"flat", distance:"cos"}');

CREATE TABLE IF NOT EXISTS kb_documents (
    id TEXT PRIMARY KEY,
    account_id TEXT REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    source_type TEXT NOT NULL,
    content_text TEXT NOT NULL,
    created_by_admin_id INTEGER NOT NULL REFERENCES admin_accounts(id),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS kb_vector_index (
    vec_rowid INTEGER PRIMARY KEY AUTOINCREMENT,
    chunk_id TEXT NOT NULL UNIQUE,
    doc_id TEXT NOT NULL REFERENCES kb_documents(id) ON DELETE CASCADE,
    account_id TEXT,
    chunk_text TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_kb_vec_doc ON kb_vector_index(doc_id, account_id);

CREATE VIRTUAL TABLE IF NOT EXISTS kb_vectors USING vec1;
INSERT INTO kb_vectors(cmd, vector) VALUES('rebuild', '{index:"flat", distance:"cos"}');

CREATE TABLE IF NOT EXISTS tasks (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'in_progress', 'waiting', 'done', 'overdue', 'archived')),
    progress_pct INTEGER NOT NULL DEFAULT 0 CHECK (progress_pct BETWEEN 0 AND 100),
    priority TEXT NOT NULL DEFAULT 'medium' CHECK (priority IN ('low', 'medium', 'high', 'urgent')),
    requester_uid TEXT NOT NULL DEFAULT '',
    assignee_uid TEXT NOT NULL DEFAULT '',
    source_thread_id TEXT NOT NULL DEFAULT '',
    source_msg_id TEXT NOT NULL DEFAULT '',
    visibility TEXT NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'shared')),
    zalo_reminder_id TEXT NOT NULL DEFAULT '',
    due_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_acl ON tasks(account_id, status, requester_uid, source_thread_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS task_updates (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    author_role TEXT NOT NULL CHECK (author_role IN ('owner', 'ai', 'contact')),
    note TEXT NOT NULL,
    progress_pct INTEGER NOT NULL CHECK (progress_pct BETWEEN 0 AND 100),
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_task_updates_task ON task_updates(task_id, created_at DESC);

CREATE TABLE IF NOT EXISTS approval_queue (
    id TEXT PRIMARY KEY,
    short_code TEXT NOT NULL UNIQUE,
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL,
    action_type TEXT NOT NULL CHECK (action_type IN ('send_reply', 'create_task', 'update_task', 'create_reminder')),
    canonical_payload_json TEXT NOT NULL,
    action_digest TEXT NOT NULL,
    policy_version INTEGER NOT NULL DEFAULT 1,
    confidence REAL NOT NULL DEFAULT 0.0,
    source_quote TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'edited_approved', 'rejected', 'expired', 'failed')),
    idempotency_key TEXT NOT NULL UNIQUE,
    resolved_by TEXT NOT NULL DEFAULT '',
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    resolved_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_approvals_pending ON approval_queue(account_id, status, expires_at);

CREATE TABLE IF NOT EXISTS style_memory (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    relation_role TEXT NOT NULL,
    pronouns_profile TEXT NOT NULL,
    context_summary TEXT NOT NULL,
    approved_text TEXT NOT NULL,
    created_by_owner INTEGER NOT NULL DEFAULT 1 CHECK (created_by_owner = 1),
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS ai_providers (
    id TEXT PRIMARY KEY,
    display_name TEXT NOT NULL,
    base_url TEXT NOT NULL DEFAULT '',
    triage_model TEXT NOT NULL,
    reasoner_model TEXT NOT NULL,
    embedding_model TEXT NOT NULL DEFAULT '',
    is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
    enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    updated_at INTEGER NOT NULL
);
`,
	},
	{
		version: 2,
		sql: `
CREATE TABLE thread_policies_v2 (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL,
    thread_type TEXT NOT NULL CHECK (thread_type IN ('user', 'group')),
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    labels_json TEXT NOT NULL DEFAULT '[]',
    mode TEXT NOT NULL DEFAULT 'ignore' CHECK (mode IN ('ignore', 'observe', 'copilot', 'autonomous')),
    relation_role TEXT NOT NULL DEFAULT 'contact',
    pronouns_profile TEXT NOT NULL DEFAULT 'neutral',
    allow_auto_task INTEGER NOT NULL DEFAULT 0 CHECK (allow_auto_task IN (0, 1)),
    allow_status_query INTEGER NOT NULL DEFAULT 0 CHECK (allow_status_query IN (0, 1)),
    confidence_threshold REAL NOT NULL DEFAULT 0.85,
    takeover_until INTEGER NOT NULL DEFAULT 0,
    quiet_hours_json TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, thread_id)
);

INSERT INTO thread_policies_v2 (
    account_id, thread_id, thread_type, display_name, avatar_url, labels_json,
    mode, relation_role, pronouns_profile, allow_auto_task, allow_status_query,
    confidence_threshold, takeover_until, quiet_hours_json, updated_at
)
SELECT
    account_id, thread_id, thread_type, display_name, avatar_url, labels_json,
    mode, relation_role, pronouns_profile, allow_auto_task, allow_status_query,
    confidence_threshold, takeover_until, quiet_hours_json, updated_at
FROM thread_policies;

DROP TABLE thread_policies;
ALTER TABLE thread_policies_v2 RENAME TO thread_policies;
CREATE INDEX IF NOT EXISTS idx_thread_policies_mode ON thread_policies(account_id, mode);
`,
	},
	{
		version: 3,
		sql: `
ALTER TABLE ai_providers ADD COLUMN provider_type TEXT NOT NULL DEFAULT 'openai_compatible'
    CHECK (provider_type IN ('gemini', 'openai', 'anthropic', 'ollama', 'openai_compatible'));
ALTER TABLE ai_providers ADD COLUMN is_builtin INTEGER NOT NULL DEFAULT 0
    CHECK (is_builtin IN (0, 1));

UPDATE ai_providers SET provider_type = 'gemini', is_builtin = 1 WHERE id = 'gemini';
UPDATE ai_providers SET provider_type = 'openai', is_builtin = 1 WHERE id = 'openai';
UPDATE ai_providers SET provider_type = 'anthropic', is_builtin = 1 WHERE id = 'anthropic';
UPDATE ai_providers SET provider_type = 'ollama', is_builtin = 1 WHERE id = 'ollama';
`,
	},
}

func (d *DB) migrate(ctx context.Context) error {
	if _, err := d.sqlDB.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at INTEGER NOT NULL
		);
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	var current int
	if err := d.sqlDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return fmt.Errorf("query current migration version: %w", err)
	}

	for _, m := range migrations {
		if m.version <= current {
			continue
		}
		tx, err := d.BeginImmediate(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, m.version, time.Now().Unix()); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", m.version, err)
		}
		d.MarkDirty()
	}

	return nil
}
