package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

type migration struct {
	version int
	sql     string
	fn      func(ctx context.Context, tx *sql.Tx) error
	noFKFn  func(ctx context.Context, conn *sql.Conn) error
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
    custom_prompt TEXT NOT NULL DEFAULT '',
    reply_tone TEXT NOT NULL DEFAULT 'natural' CHECK (reply_tone IN ('natural', 'concise', 'warm', 'professional', 'casual')),
    reply_language TEXT NOT NULL DEFAULT 'auto' CHECK (reply_language IN ('auto', 'vi', 'en')),
    reply_length TEXT NOT NULL DEFAULT 'medium' CHECK (reply_length IN ('short', 'medium', 'detailed')),
    quote_reply INTEGER NOT NULL DEFAULT 1 CHECK (quote_reply IN (0, 1)),
    group_reply_policy TEXT NOT NULL DEFAULT 'all' CHECK (group_reply_policy IN ('all', 'mentions_or_questions', 'mentions_only')),
    takeover_cooldown_minutes INTEGER NOT NULL DEFAULT 30 CHECK (takeover_cooldown_minutes BETWEEN 0 AND 1440),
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
    reply_to_msg_id TEXT NOT NULL DEFAULT '',
    reply_quote_json TEXT NOT NULL DEFAULT '{}',
    mentions_json TEXT NOT NULL DEFAULT '[]',
    styles_json TEXT NOT NULL DEFAULT '[]',
    attachments_json TEXT NOT NULL DEFAULT '[]',
    reactions_json TEXT NOT NULL DEFAULT '[]',
    is_recalled INTEGER NOT NULL DEFAULT 0 CHECK (is_recalled IN (0, 1)),
    is_deleted_local INTEGER NOT NULL DEFAULT 0 CHECK (is_deleted_local IN (0, 1)),
    delivery_status TEXT NOT NULL DEFAULT 'sent' CHECK (delivery_status IN ('sending', 'sent', 'delivered', 'seen', 'failed')),
    seen_by_json TEXT NOT NULL DEFAULT '[]',
    ttl_ms INTEGER NOT NULL DEFAULT 0,
    urgency INTEGER NOT NULL DEFAULT 0,
    real_msg_id TEXT NOT NULL DEFAULT '',
    zalo_cmd INTEGER NOT NULL DEFAULT 0,
    zalo_st INTEGER NOT NULL DEFAULT 0,
    zalo_at INTEGER NOT NULL DEFAULT 0,
    is_pinned INTEGER NOT NULL DEFAULT 0 CHECK (is_pinned IN (0, 1)),
    recalled_at INTEGER NOT NULL DEFAULT 0,
    recalled_by TEXT NOT NULL DEFAULT '',
    recall_preserved INTEGER NOT NULL DEFAULT 0 CHECK (recall_preserved IN (0, 1)),
    UNIQUE (account_id, zalo_msg_id)
);
CREATE INDEX IF NOT EXISTS idx_messages_thread_time ON messages(account_id, thread_id, sent_at DESC);
CREATE INDEX IF NOT EXISTS idx_messages_zalo_msg_id ON messages(account_id, zalo_msg_id) WHERE zalo_msg_id != '';
CREATE INDEX IF NOT EXISTS idx_messages_cli_msg_id ON messages(account_id, cli_msg_id) WHERE cli_msg_id != '';
CREATE INDEX IF NOT EXISTS idx_messages_thread_visible ON messages(account_id, thread_id, is_deleted_local, sent_at DESC);
CREATE INDEX IF NOT EXISTS idx_messages_thread_sender ON messages(account_id, thread_id, sender_uid, is_self, sent_at DESC);
CREATE INDEX IF NOT EXISTS idx_messages_pinned ON messages(account_id, thread_id, is_pinned) WHERE is_pinned = 1;
CREATE INDEX IF NOT EXISTS idx_messages_real_msg_id ON messages(account_id, real_msg_id) WHERE real_msg_id != '';
CREATE INDEX IF NOT EXISTS idx_messages_recalled ON messages(account_id, thread_id, is_recalled, recalled_at DESC) WHERE is_recalled = 1;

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
CREATE INDEX IF NOT EXISTS idx_tasks_due_active ON tasks(due_at) WHERE due_at > 0 AND status IN ('new', 'in_progress', 'waiting');
CREATE INDEX IF NOT EXISTS idx_tasks_reminder ON tasks(account_id, zalo_reminder_id) WHERE zalo_reminder_id != '';
CREATE INDEX IF NOT EXISTS idx_tasks_thread ON tasks(account_id, source_thread_id, updated_at DESC) WHERE source_thread_id != '';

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
    action_type TEXT NOT NULL CHECK (action_type IN ('send_reply', 'quote_reply', 'add_reaction', 'create_task', 'update_task', 'create_reminder', 'create_poll', 'create_note', 'send_link')),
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
CREATE INDEX IF NOT EXISTS idx_approvals_status_thread ON approval_queue(status, account_id, thread_id);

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
    updated_at INTEGER NOT NULL,
    provider_type TEXT NOT NULL DEFAULT 'openai_compatible' CHECK (provider_type IN ('gemini', 'openai', 'anthropic', 'ollama', 'openai_compatible')),
    is_builtin INTEGER NOT NULL DEFAULT 0 CHECK (is_builtin IN (0, 1))
);

CREATE TABLE IF NOT EXISTS zalo_conversations (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL,
    thread_type TEXT NOT NULL CHECK (thread_type IN ('user', 'group')),
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    is_my_cloud INTEGER NOT NULL DEFAULT 0 CHECK (is_my_cloud IN (0, 1)),
    is_pinned INTEGER NOT NULL DEFAULT 0 CHECK (is_pinned IN (0, 1)),
    pin_order INTEGER NOT NULL DEFAULT 0,
    mute_until INTEGER NOT NULL DEFAULT 0,
    is_archived INTEGER NOT NULL DEFAULT 0 CHECK (is_archived IN (0, 1)),
    is_hidden INTEGER NOT NULL DEFAULT 0 CHECK (is_hidden IN (0, 1)),
    unread_marked INTEGER NOT NULL DEFAULT 0 CHECK (unread_marked IN (0, 1)),
    unread_count INTEGER NOT NULL DEFAULT 0,
    auto_delete_ttl_ms INTEGER NOT NULL DEFAULT 0,
    last_msg_id TEXT NOT NULL DEFAULT '',
    last_cli_msg_id TEXT NOT NULL DEFAULT '',
    last_sender_uid TEXT NOT NULL DEFAULT '',
    last_msg_preview TEXT NOT NULL DEFAULT '',
    last_msg_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,
    priority_bucket TEXT NOT NULL DEFAULT '' CHECK (priority_bucket IN ('', 'priority', 'other')),
    last_message_recalled INTEGER NOT NULL DEFAULT 0 CHECK (last_message_recalled IN (0, 1)),
    PRIMARY KEY (account_id, thread_id)
);
CREATE INDEX IF NOT EXISTS idx_zalo_conv_sort ON zalo_conversations(account_id, is_pinned DESC, last_msg_at DESC);
CREATE INDEX IF NOT EXISTS idx_zalo_conversations_inbox ON zalo_conversations(account_id, is_hidden, is_my_cloud DESC, is_pinned DESC, pin_order ASC, last_msg_at DESC);

CREATE TABLE IF NOT EXISTS zalo_labels (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    label_id TEXT NOT NULL,
    text TEXT NOT NULL DEFAULT '',
    text_key TEXT NOT NULL DEFAULT '',
    color TEXT NOT NULL DEFAULT '',
    emoji TEXT NOT NULL DEFAULT '',
    offset INTEGER NOT NULL DEFAULT 0,
    conversations_json TEXT NOT NULL DEFAULT '[]',
    version INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, label_id)
);

CREATE TABLE IF NOT EXISTS zalo_contacts (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL,
    zalo_name TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL DEFAULT '',
    alias TEXT NOT NULL DEFAULT '',
    username TEXT NOT NULL DEFAULT '',
    phone_number TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    cover_url TEXT NOT NULL DEFAULT '',
    gender INTEGER NOT NULL DEFAULT 0,
    dob TEXT NOT NULL DEFAULT '',
    bio_status TEXT NOT NULL DEFAULT '',
    is_friend INTEGER NOT NULL DEFAULT 0 CHECK (is_friend IN (0, 1)),
    is_close_friend INTEGER NOT NULL DEFAULT 0 CHECK (is_close_friend IN (0, 1)),
    is_blocked INTEGER NOT NULL DEFAULT 0 CHECK (is_blocked IN (0, 1)),
    is_feed_blocked INTEGER NOT NULL DEFAULT 0 CHECK (is_feed_blocked IN (0, 1)),
    is_online INTEGER NOT NULL DEFAULT 0 CHECK (is_online IN (0, 1)),
    last_online_at INTEGER NOT NULL DEFAULT 0,
    global_id TEXT NOT NULL DEFAULT '',
    biz_pkg_json TEXT NOT NULL DEFAULT '{}',
    extra_json TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_zalo_contacts_friend ON zalo_contacts(account_id, is_friend, is_online, display_name);
CREATE INDEX IF NOT EXISTS idx_zalo_contacts_friends ON zalo_contacts(account_id, is_friend, user_id);

CREATE TABLE IF NOT EXISTS zalo_friend_requests (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL,
    direction TEXT NOT NULL CHECK (direction IN ('received', 'sent', 'recommendation')),
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    message TEXT NOT NULL DEFAULT '',
    source INTEGER NOT NULL DEFAULT 0,
    is_seen INTEGER NOT NULL DEFAULT 0 CHECK (is_seen IN (0, 1)),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, user_id, direction)
);
CREATE INDEX IF NOT EXISTS idx_zalo_friend_requests_dir ON zalo_friend_requests(account_id, direction, updated_at DESC);

CREATE TABLE IF NOT EXISTS zalo_groups (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    group_id TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    group_type INTEGER NOT NULL DEFAULT 1,
    avatar_url TEXT NOT NULL DEFAULT '',
    creator_uid TEXT NOT NULL DEFAULT '',
    admin_uids_json TEXT NOT NULL DEFAULT '[]',
    settings_json TEXT NOT NULL DEFAULT '{}',
    invite_link TEXT NOT NULL DEFAULT '',
    invite_link_enabled INTEGER NOT NULL DEFAULT 0 CHECK (invite_link_enabled IN (0, 1)),
    total_members INTEGER NOT NULL DEFAULT 0,
    max_members INTEGER NOT NULL DEFAULT 0,
    global_id TEXT NOT NULL DEFAULT '',
    extra_json TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, group_id)
);
CREATE INDEX IF NOT EXISTS idx_zalo_groups_account ON zalo_groups(account_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS zalo_group_members (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    group_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('owner', 'deputy', 'member')),
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'pending', 'blocked')),
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, group_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_zalo_group_members_status ON zalo_group_members(account_id, group_id, status);

CREATE TABLE IF NOT EXISTS zalo_group_invites (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    group_id TEXT NOT NULL,
    group_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    inviter_uid TEXT NOT NULL DEFAULT '',
    total_members INTEGER NOT NULL DEFAULT 0,
    raw_json TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, group_id)
);

CREATE TABLE IF NOT EXISTS zalo_boards (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL,
    board_id TEXT NOT NULL,
    board_type TEXT NOT NULL CHECK (board_type IN ('note', 'poll', 'pinned_msg', 'reminder')),
    title TEXT NOT NULL DEFAULT '',
    creator_uid TEXT NOT NULL DEFAULT '',
    is_pinned INTEGER NOT NULL DEFAULT 0 CHECK (is_pinned IN (0, 1)),
    is_closed INTEGER NOT NULL DEFAULT 0 CHECK (is_closed IN (0, 1)),
    start_at INTEGER NOT NULL DEFAULT 0,
    repeat_mode INTEGER NOT NULL DEFAULT 0,
    payload_json TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, thread_id, board_id)
);
CREATE INDEX IF NOT EXISTS idx_zalo_boards_thread ON zalo_boards(account_id, thread_id, board_type, updated_at DESC);

CREATE TABLE IF NOT EXISTS zalo_quick_messages (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    qm_id TEXT NOT NULL,
    keyword TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    media_json TEXT NOT NULL DEFAULT '{}',
    version INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, qm_id)
);

CREATE TABLE IF NOT EXISTS zalo_bank_accounts (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    bank_account_id TEXT NOT NULL,
    bin TEXT NOT NULL DEFAULT '',
    bank_name TEXT NOT NULL DEFAULT '',
    bank_number TEXT NOT NULL DEFAULT '',
    holder_name TEXT NOT NULL DEFAULT '',
    is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, bank_account_id)
);

CREATE TABLE IF NOT EXISTS zalo_account_state (
    account_id TEXT PRIMARY KEY REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    zalo_settings_json TEXT NOT NULL DEFAULT '{}',
    is_business INTEGER NOT NULL DEFAULT 0 CHECK (is_business IN (0, 1)),
    biz_pkg_json TEXT NOT NULL DEFAULT '{}',
    auto_replies_json TEXT NOT NULL DEFAULT '[]',
    catalogs_json TEXT NOT NULL DEFAULT '[]',
    linked_devices_json TEXT NOT NULL DEFAULT '[]',
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS chat_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    block_seen INTEGER NOT NULL DEFAULT 0 CHECK (block_seen IN (0, 1)),
    block_typing INTEGER NOT NULL DEFAULT 0 CHECK (block_typing IN (0, 1)),
    block_delivered INTEGER NOT NULL DEFAULT 0 CHECK (block_delivered IN (0, 1)),
    preserve_recalled INTEGER NOT NULL DEFAULT 1 CHECK (preserve_recalled IN (0, 1)),
    enter_to_send INTEGER NOT NULL DEFAULT 1 CHECK (enter_to_send IN (0, 1)),
    show_link_previews INTEGER NOT NULL DEFAULT 1 CHECK (show_link_previews IN (0, 1)),
    updated_at INTEGER NOT NULL DEFAULT 0
);
INSERT OR IGNORE INTO chat_settings (id, updated_at) VALUES (1, 0);

CREATE TABLE IF NOT EXISTS media_blobs (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL,
    sha256 TEXT NOT NULL DEFAULT '',
    origin_url_hash TEXT NOT NULL,
    origin_url TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('image', 'video', 'audio', 'sticker', 'sticker_static', 'gif', 'file', 'thumb')),
    mime_type TEXT NOT NULL DEFAULT '',
    byte_size INTEGER NOT NULL DEFAULT 0,
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    storage_backend TEXT NOT NULL DEFAULT 'none' CHECK (storage_backend IN ('none', 'local', 'r2', 'both')),
    storage_key TEXT NOT NULL DEFAULT '',
    enc_key_version INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'downloading', 'stored', 'failed', 'too_large', 'evicted')),
    failure_reason TEXT NOT NULL DEFAULT '',
    pinned_recall INTEGER NOT NULL DEFAULT 0 CHECK (pinned_recall IN (0, 1)),
    created_at INTEGER NOT NULL,
    last_accessed_at INTEGER NOT NULL DEFAULT 0,
    expires_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE (account_id, origin_url_hash, kind)
);
CREATE INDEX IF NOT EXISTS idx_media_blobs_gc ON media_blobs(pinned_recall, status, expires_at) WHERE pinned_recall = 0;
CREATE INDEX IF NOT EXISTS idx_media_blobs_sha ON media_blobs(account_id, sha256) WHERE sha256 != '';
CREATE INDEX IF NOT EXISTS idx_media_blobs_kind_access ON media_blobs(kind, status, pinned_recall, last_accessed_at ASC, byte_size DESC);

CREATE TABLE IF NOT EXISTS message_media (
    message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL,
    attachment_index INTEGER NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('primary', 'thumb', 'static_sticker')),
    blob_id TEXT NOT NULL REFERENCES media_blobs(id) ON DELETE CASCADE,
    PRIMARY KEY (message_id, attachment_index, role)
);
CREATE INDEX IF NOT EXISTS idx_message_media_blob ON message_media(blob_id);

CREATE TABLE IF NOT EXISTS pending_recalls (
    account_id TEXT NOT NULL,
    zalo_msg_id TEXT NOT NULL DEFAULT '',
    cli_msg_id TEXT NOT NULL DEFAULT '',
    real_msg_id TEXT NOT NULL DEFAULT '',
    recalled_by TEXT NOT NULL DEFAULT '',
    recalled_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, zalo_msg_id, cli_msg_id, real_msg_id)
);
CREATE INDEX IF NOT EXISTS idx_pending_recalls_created ON pending_recalls(created_at);

CREATE TABLE IF NOT EXISTS anti_recall_settings (
    account_id TEXT PRIMARY KEY,
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    archive_media INTEGER NOT NULL DEFAULT 1 CHECK (archive_media IN (0, 1)),
    notify_via_bot INTEGER NOT NULL DEFAULT 0 CHECK (notify_via_bot IN (0, 1)),
    updated_at INTEGER NOT NULL DEFAULT 0
);
INSERT OR IGNORE INTO anti_recall_settings (account_id, enabled, archive_media, notify_via_bot, updated_at)
VALUES ('*', 1, 1, 0, 0);

CREATE TABLE IF NOT EXISTS storage_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    ram_cache_enabled INTEGER NOT NULL DEFAULT 1 CHECK (ram_cache_enabled IN (0, 1)),
    ram_cache_max_mb INTEGER NOT NULL DEFAULT 48 CHECK (ram_cache_max_mb BETWEEN 8 AND 512),
    ram_cache_max_object_mb INTEGER NOT NULL DEFAULT 2 CHECK (ram_cache_max_object_mb BETWEEN 1 AND 16),
    ram_cache_ttl_minutes INTEGER NOT NULL DEFAULT 15 CHECK (ram_cache_ttl_minutes BETWEEN 1 AND 1440),
    media_archive_enabled INTEGER NOT NULL DEFAULT 1 CHECK (media_archive_enabled IN (0, 1)),
    media_archive_mode TEXT NOT NULL DEFAULT 'recall_window' CHECK (media_archive_mode IN ('recall_window', 'archive_all')),
    rolling_window_hours INTEGER NOT NULL DEFAULT 48 CHECK (rolling_window_hours BETWEEN 24 AND 720),
    media_quota_mb INTEGER NOT NULL DEFAULT 2048 CHECK (media_quota_mb BETWEEN 128 AND 102400),
    local_hot_cache_mb INTEGER NOT NULL DEFAULT 512 CHECK (local_hot_cache_mb BETWEEN 64 AND 16384),
    evict_high_watermark_pct INTEGER NOT NULL DEFAULT 85 CHECK (evict_high_watermark_pct BETWEEN 50 AND 98),
    evict_low_watermark_pct INTEGER NOT NULL DEFAULT 70 CHECK (evict_low_watermark_pct BETWEEN 30 AND 90),
    max_image_mb INTEGER NOT NULL DEFAULT 15 CHECK (max_image_mb BETWEEN 1 AND 100),
    max_voice_mb INTEGER NOT NULL DEFAULT 16 CHECK (max_voice_mb BETWEEN 1 AND 100),
    max_video_mb INTEGER NOT NULL DEFAULT 50 CHECK (max_video_mb BETWEEN 5 AND 500),
    max_file_mb INTEGER NOT NULL DEFAULT 25 CHECK (max_file_mb BETWEEN 1 AND 500),
    image_retention_days INTEGER NOT NULL DEFAULT 30 CHECK (image_retention_days >= 0),
    video_retention_days INTEGER NOT NULL DEFAULT 7 CHECK (video_retention_days >= 0),
    voice_retention_days INTEGER NOT NULL DEFAULT 30 CHECK (voice_retention_days >= 0),
    file_retention_days INTEGER NOT NULL DEFAULT 14 CHECK (file_retention_days >= 0),
    sticker_retention_days INTEGER NOT NULL DEFAULT 90 CHECK (sticker_retention_days >= 0),
    recalled_media_retention_days INTEGER NOT NULL DEFAULT 0 CHECK (recalled_media_retention_days >= 0),
    protect_pinned_media INTEGER NOT NULL DEFAULT 1 CHECK (protect_pinned_media IN (0, 1)),
    protect_recalled_media INTEGER NOT NULL DEFAULT 1 CHECK (protect_recalled_media IN (0, 1)),
    message_retention_days INTEGER NOT NULL DEFAULT 0 CHECK (message_retention_days >= 0),
    deleted_message_purge_days INTEGER NOT NULL DEFAULT 7 CHECK (deleted_message_purge_days >= 0),
    approval_history_retention_days INTEGER NOT NULL DEFAULT 30 CHECK (approval_history_retention_days >= 1),
    audit_log_retention_days INTEGER NOT NULL DEFAULT 90 CHECK (audit_log_retention_days >= 7),
    auto_cleanup_enabled INTEGER NOT NULL DEFAULT 1 CHECK (auto_cleanup_enabled IN (0, 1)),
    auto_cleanup_interval_hours INTEGER NOT NULL DEFAULT 6 CHECK (auto_cleanup_interval_hours BETWEEN 1 AND 168),
    last_cleanup_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0,
    CHECK (evict_low_watermark_pct < evict_high_watermark_pct)
);
INSERT OR IGNORE INTO storage_settings (id, updated_at) VALUES (1, 0);

CREATE TABLE IF NOT EXISTS storage_cleanup_runs (
    id TEXT PRIMARY KEY,
    trigger TEXT NOT NULL CHECK (trigger IN ('scheduled', 'quota_watermark', 'manual_ui', 'bot_command')),
    categories_json TEXT NOT NULL DEFAULT '[]',
    older_than_days INTEGER NOT NULL DEFAULT 0,
    files_removed INTEGER NOT NULL DEFAULT 0,
    rows_removed INTEGER NOT NULL DEFAULT 0,
    bytes_freed INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_storage_cleanup_runs_time ON storage_cleanup_runs(created_at DESC);
`,
	},
	{
		version: 2,
		sql: `
ALTER TABLE thread_policies
    ADD COLUMN task_creation_mode TEXT NOT NULL DEFAULT 'auto'
    CHECK (task_creation_mode IN ('auto', 'confirm'));

ALTER TABLE tasks
    ADD COLUMN last_followup_at INTEGER NOT NULL DEFAULT 0;

ALTER TABLE tasks
    ADD COLUMN followup_count INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_tasks_followup
    ON tasks(status, last_followup_at, due_at)
    WHERE status IN ('new', 'in_progress', 'waiting', 'overdue');
`,
	},
	{
		version: 3,
		sql: `
ALTER TABLE zalo_conversations ADD COLUMN last_msg_type TEXT NOT NULL DEFAULT '';

UPDATE zalo_conversations
SET
    last_msg_type = COALESCE(
        NULLIF(last_msg_type, ''),
        (SELECT m.msg_type FROM messages m
         WHERE m.account_id = zalo_conversations.account_id
           AND m.thread_id = zalo_conversations.thread_id
           AND m.is_deleted_local = 0
           AND LOWER(m.msg_type) NOT IN ('chat.delete', 'chat.del', 'chat.undo', 'chat.reaction')
         ORDER BY m.sent_at DESC LIMIT 1),
        ''
    ),
    last_msg_preview = CASE
        WHEN last_msg_preview = '' THEN COALESCE((
            SELECT m.content_text FROM messages m
            WHERE m.account_id = zalo_conversations.account_id
              AND m.thread_id = zalo_conversations.thread_id
              AND m.is_deleted_local = 0
              AND LOWER(m.msg_type) NOT IN ('chat.delete', 'chat.del', 'chat.undo', 'chat.reaction')
            ORDER BY m.sent_at DESC LIMIT 1
        ), '')
        ELSE last_msg_preview
    END,
    last_msg_at = CASE
        WHEN last_msg_at = 0 THEN COALESCE((
            SELECT m.sent_at FROM messages m
            WHERE m.account_id = zalo_conversations.account_id
              AND m.thread_id = zalo_conversations.thread_id
              AND m.is_deleted_local = 0
              AND LOWER(m.msg_type) NOT IN ('chat.delete', 'chat.del', 'chat.undo', 'chat.reaction')
            ORDER BY m.sent_at DESC LIMIT 1
        ), 0)
        ELSE last_msg_at
    END
WHERE last_msg_type = '' OR last_msg_preview = '' OR last_msg_at = 0;

UPDATE zalo_conversations
SET display_name = COALESCE(
    NULLIF(NULLIF(NULLIF(TRIM((
        SELECT zg.name FROM zalo_groups zg
        WHERE zg.account_id = zalo_conversations.account_id AND zg.group_id = zalo_conversations.thread_id
    )), ''), thread_id), 'Group ' || thread_id),
    (SELECT COALESCE(
        NULLIF(NULLIF(TRIM(zct.alias), ''), zalo_conversations.thread_id),
        NULLIF(NULLIF(TRIM(zct.display_name), ''), zalo_conversations.thread_id),
        NULLIF(NULLIF(TRIM(zct.zalo_name), ''), zalo_conversations.thread_id)
    ) FROM zalo_contacts zct
      WHERE zct.account_id = zalo_conversations.account_id AND zct.user_id = zalo_conversations.thread_id),
    NULLIF(NULLIF(TRIM((
        SELECT tp.display_name FROM thread_policies tp
        WHERE tp.account_id = zalo_conversations.account_id AND tp.thread_id = zalo_conversations.thread_id
    )), ''), thread_id),
    (SELECT NULLIF(NULLIF(TRIM(m.sender_name), ''), zalo_conversations.thread_id)
     FROM messages m
     WHERE m.account_id = zalo_conversations.account_id
       AND m.thread_id = zalo_conversations.thread_id
       AND m.sender_uid = zalo_conversations.thread_id
       AND m.is_self = 0
       AND TRIM(m.sender_name) != ''
       AND TRIM(m.sender_name) != zalo_conversations.thread_id
     ORDER BY m.sent_at DESC LIMIT 1),
    display_name
)
WHERE TRIM(display_name) = '' OR TRIM(display_name) = thread_id OR TRIM(display_name) = ('Group ' || thread_id);

CREATE INDEX IF NOT EXISTS idx_zalo_conv_inbox_cursor
    ON zalo_conversations(account_id, is_hidden, is_my_cloud DESC, is_pinned DESC, pin_order ASC, last_msg_at DESC, updated_at DESC, thread_id ASC);
`,
	},
	{
		version: 4,
		fn: func(ctx context.Context, tx *sql.Tx) error {
			hasCol, err := tableHasColumn(ctx, tx, "thread_policies", "task_confirm_by")
			if err != nil {
				return err
			}
			if !hasCol {
				if _, err := tx.ExecContext(ctx, `
ALTER TABLE thread_policies
    ADD COLUMN task_confirm_by TEXT NOT NULL DEFAULT 'assignee'
    CHECK (task_confirm_by IN ('assignee', 'requester'));
`); err != nil {
					return err
				}
			}
			_, err = tx.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS pending_task_confirmations (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL,
    thread_type TEXT NOT NULL CHECK (thread_type IN ('user', 'group')),
    requester_uid TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    priority TEXT NOT NULL DEFAULT 'medium' CHECK (priority IN ('low', 'medium', 'high', 'urgent')),
    due_at INTEGER NOT NULL DEFAULT 0,
    source_msg_id TEXT NOT NULL DEFAULT '',
    source_quote TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'confirmed', 'cancelled', 'expired')),
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_pending_task_conf_thread
    ON pending_task_confirmations(account_id, thread_id, status, expires_at DESC);
`)
			return err
		},
	},
	{
		version: 5,
		fn: func(ctx context.Context, tx *sql.Tx) error {
			hasThreadID, err := tableHasColumn(ctx, tx, "style_memory", "thread_id")
			if err != nil {
				return err
			}
			if !hasThreadID {
				if _, err := tx.ExecContext(ctx, `
ALTER TABLE style_memory
    ADD COLUMN thread_id TEXT NOT NULL DEFAULT '';
UPDATE style_memory
    SET thread_id = '__legacy_unscoped__'
    WHERE thread_id = '';
`); err != nil {
					return err
				}
			}
			_, err = tx.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS message_fts_index (
    fts_rowid INTEGER PRIMARY KEY AUTOINCREMENT,
    msg_id TEXT NOT NULL UNIQUE REFERENCES messages(id) ON DELETE CASCADE
);
INSERT OR IGNORE INTO message_fts_index(fts_rowid, msg_id)
    SELECT mf.rowid, mf.msg_id
    FROM message_fts mf
    JOIN messages m ON m.id = mf.msg_id;

DROP INDEX IF EXISTS idx_messages_zalo_msg_id;
DROP INDEX IF EXISTS idx_zalo_conversations_inbox;

CREATE INDEX IF NOT EXISTS idx_style_memory_lookup
    ON style_memory(account_id, thread_id, pronouns_profile, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_messages_recalled_acct
    ON messages(account_id, recalled_at DESC, sent_at DESC)
    WHERE is_recalled = 1 AND is_deleted_local = 0;
CREATE INDEX IF NOT EXISTS idx_messages_recalled_global
    ON messages(recalled_at DESC, sent_at DESC)
    WHERE is_recalled = 1 AND is_deleted_local = 0;
CREATE INDEX IF NOT EXISTS idx_media_blobs_storage_key
    ON media_blobs(storage_key, status)
    WHERE storage_key != '';
CREATE INDEX IF NOT EXISTS idx_zalo_conv_inbox_all
    ON zalo_conversations(is_hidden, is_my_cloud DESC, is_pinned DESC, pin_order ASC, last_msg_at DESC, updated_at DESC, account_id ASC, thread_id ASC);
CREATE INDEX IF NOT EXISTS idx_messages_deleted_purge
    ON messages(created_at)
    WHERE is_deleted_local = 1;
CREATE INDEX IF NOT EXISTS idx_messages_sent_at
    ON messages(sent_at);
CREATE INDEX IF NOT EXISTS idx_approvals_pending_exp
    ON approval_queue(expires_at)
    WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_approvals_status_created
    ON approval_queue(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_kb_vec_acct_doc
    ON kb_vector_index(account_id, doc_id);
`)
			return err
		},
	},
	{
		version: 6,
		noFKFn: func(ctx context.Context, conn *sql.Conn) error {
			// 1. Rebuild zalo_accounts adding 'session_expired' status, auto_recover_kick, and ws_last_alive_ms.
			if _, err := conn.ExecContext(ctx, `
CREATE TABLE zalo_accounts_v6 (
    id TEXT PRIMARY KEY,
    zalo_uid TEXT UNIQUE,
    label TEXT NOT NULL,
    color_tag TEXT NOT NULL DEFAULT 'blue',
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    imei TEXT NOT NULL,
    user_agent TEXT NOT NULL,
    has_proxy INTEGER NOT NULL DEFAULT 0 CHECK (has_proxy IN (0, 1)),
    status TEXT NOT NULL DEFAULT 'disconnected' CHECK (
        status IN (
            'disconnected', 'qr_pending', 'connecting', 'connected',
            'paused_duplicate_session', 'session_expired', 'rate_limited', 'error'
        )
    ),
    last_error TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    last_connected_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    auto_recover_kick INTEGER NOT NULL DEFAULT 0 CHECK (auto_recover_kick IN (0, 1)),
    ws_last_alive_ms INTEGER NOT NULL DEFAULT 0
);
INSERT INTO zalo_accounts_v6 (
    id, zalo_uid, label, color_tag, display_name, avatar_url, imei, user_agent,
    has_proxy, status, last_error, enabled, last_connected_at, created_at, updated_at,
    auto_recover_kick, ws_last_alive_ms
)
SELECT
    id, zalo_uid, label, color_tag, display_name, avatar_url, imei, user_agent,
    has_proxy, status, last_error, enabled, last_connected_at, created_at, updated_at,
    0, 0
FROM zalo_accounts;
DROP TABLE zalo_accounts;
ALTER TABLE zalo_accounts_v6 RENAME TO zalo_accounts;

-- 2. Rebuild media_blobs adding 'expired' status and recreating all 4 indexes.
CREATE TABLE media_blobs_v6 (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL,
    sha256 TEXT NOT NULL DEFAULT '',
    origin_url_hash TEXT NOT NULL,
    origin_url TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('image', 'video', 'audio', 'sticker', 'sticker_static', 'gif', 'file', 'thumb')),
    mime_type TEXT NOT NULL DEFAULT '',
    byte_size INTEGER NOT NULL DEFAULT 0,
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    storage_backend TEXT NOT NULL DEFAULT 'none' CHECK (storage_backend IN ('none', 'local', 'r2', 'both')),
    storage_key TEXT NOT NULL DEFAULT '',
    enc_key_version INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'downloading', 'stored', 'expired', 'failed', 'too_large', 'evicted')),
    failure_reason TEXT NOT NULL DEFAULT '',
    pinned_recall INTEGER NOT NULL DEFAULT 0 CHECK (pinned_recall IN (0, 1)),
    created_at INTEGER NOT NULL,
    last_accessed_at INTEGER NOT NULL DEFAULT 0,
    expires_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE (account_id, origin_url_hash, kind)
);
INSERT INTO media_blobs_v6 (
    id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type, byte_size,
    width, height, duration_ms, storage_backend, storage_key, enc_key_version,
    status, failure_reason, pinned_recall, created_at, last_accessed_at, expires_at
)
SELECT
    id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type, byte_size,
    width, height, duration_ms, storage_backend, storage_key, enc_key_version,
    status, failure_reason, pinned_recall, created_at, last_accessed_at, expires_at
FROM media_blobs;
DROP TABLE media_blobs;
ALTER TABLE media_blobs_v6 RENAME TO media_blobs;

CREATE INDEX IF NOT EXISTS idx_media_blobs_gc ON media_blobs(pinned_recall, status, expires_at) WHERE pinned_recall = 0;
CREATE INDEX IF NOT EXISTS idx_media_blobs_sha ON media_blobs(account_id, sha256) WHERE sha256 != '';
CREATE INDEX IF NOT EXISTS idx_media_blobs_kind_access ON media_blobs(kind, status, pinned_recall, last_accessed_at ASC, byte_size DESC);
CREATE INDEX IF NOT EXISTS idx_media_blobs_storage_key ON media_blobs(storage_key, status) WHERE storage_key != '';
`); err != nil {
				return err
			}

			// 3. Add tasks.zalo_todo_id + index.
			hasTodoCol, err := connTableHasColumn(ctx, conn, "tasks", "zalo_todo_id")
			if err != nil {
				return err
			}
			if !hasTodoCol {
				if _, err := conn.ExecContext(ctx, `ALTER TABLE tasks ADD COLUMN zalo_todo_id TEXT NOT NULL DEFAULT '';`); err != nil {
					return err
				}
			}
			_, err = conn.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_tasks_todo ON tasks(account_id, zalo_todo_id) WHERE zalo_todo_id != '';`)
			return err
		},
	},
	{
		version: 7,
		fn: func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `
CREATE VIRTUAL TABLE IF NOT EXISTS inbox_message_fts USING fts5(
    search_text,
    content='',
    contentless_delete=1,
    tokenize = 'unicode61 remove_diacritics 2'
);

CREATE TABLE IF NOT EXISTS inbox_message_fts_index (
    fts_rowid INTEGER PRIMARY KEY AUTOINCREMENT,
    msg_id TEXT NOT NULL UNIQUE REFERENCES messages(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL,
    thread_id TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_inbox_fts_acct_thread
    ON inbox_message_fts_index(account_id, thread_id, fts_rowid);
`); err != nil {
				return err
			}
			return backfillInboxMessageFTS(ctx, tx)
		},
	},
	{
		version: 8,
		fn: func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `
UPDATE zalo_conversations
SET display_name = 'My Documents'
WHERE is_my_cloud = 1
  AND (
    TRIM(display_name) = ''
    OR display_name = thread_id
    OR display_name IN ('My Cloud', 'Cloud của tôi')
  );

UPDATE thread_policies
SET display_name = 'My Documents'
WHERE display_name IN ('My Cloud', 'Cloud của tôi')
  AND EXISTS (
    SELECT 1
    FROM zalo_conversations zc
    WHERE zc.account_id = thread_policies.account_id
      AND zc.thread_id = thread_policies.thread_id
      AND zc.is_my_cloud = 1
  );
`); err != nil {
				return err
			}
			return nil
		},
	},
}

func tableHasColumn(ctx context.Context, tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return false, fmt.Errorf("inspect columns for %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false, err
		}
		if strings.EqualFold(name, column) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func connTableHasColumn(ctx context.Context, conn *sql.Conn, table, column string) (bool, error) {
	rows, err := conn.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return false, fmt.Errorf("inspect columns for %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false, err
		}
		if strings.EqualFold(name, column) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func checkForeignKeysConn(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, `PRAGMA foreign_key_check;`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		var table, parent string
		var rowid int64
		var fkid int
		if scanErr := rows.Scan(&table, &rowid, &parent, &fkid); scanErr == nil {
			return fmt.Errorf("foreign key violation on table=%s rowid=%d parent=%s fkid=%d", table, rowid, parent, fkid)
		}
		return errors.New("foreign key violation detected by PRAGMA foreign_key_check")
	}
	return rows.Err()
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
		if m.noFKFn != nil {
			if err := d.migrateNoFK(ctx, m); err != nil {
				return err
			}
			continue
		}
		tx, err := d.BeginImmediate(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", m.version, err)
		}
		if m.fn != nil {
			if err := m.fn(ctx, tx); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("apply migration %d: %w", m.version, err)
			}
		} else if _, err := tx.ExecContext(ctx, m.sql); err != nil {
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

func (d *DB) migrateNoFK(ctx context.Context, m migration) error {
	conn, err := d.sqlDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("pin conn for migration %d: %w", m.version, err)
	}
	noFKCleanupCtx := context.WithoutCancel(ctx)
	defer func() {
		_, _ = conn.ExecContext(noFKCleanupCtx, `PRAGMA foreign_keys = ON;`)
		_ = conn.Close()
	}()

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF; PRAGMA legacy_alter_table = OFF;`); err != nil {
		return fmt.Errorf("disable foreign_keys for migration %d: %w", m.version, err)
	}
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE;`); err != nil {
		return fmt.Errorf("begin migration %d: %w", m.version, err)
	}
	rollback := func() {
		_, _ = conn.ExecContext(noFKCleanupCtx, `ROLLBACK;`)
	}
	if err := m.noFKFn(ctx, conn); err != nil {
		rollback()
		return fmt.Errorf("apply migration %d: %w", m.version, err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, m.version, time.Now().Unix()); err != nil {
		rollback()
		return fmt.Errorf("record migration %d: %w", m.version, err)
	}
	if err := checkForeignKeysConn(ctx, conn); err != nil {
		rollback()
		return fmt.Errorf("foreign_key_check after migration %d: %w", m.version, err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT;`); err != nil {
		rollback()
		return fmt.Errorf("commit migration %d: %w", m.version, err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON;`); err != nil {
		return fmt.Errorf("re-enable foreign_keys after migration %d: %w", m.version, err)
	}
	d.MarkDirty()
	return nil
}

const (
	inboxBackfillBatchSize   = 500
	storageJSONNullLiteral   = "null"
	storageWireKeyParams     = "params"
	storageMinSignalBytes    = 40
	storageMinSignalB64Chars = 52
	storageMaxE2EEInspectLen = 64 << 10
	storageSignalVersion33   = 0x33
	storageCurve25519Tag     = 0x05
	storageCurve25519Len     = 33
	storageSignalMACLen      = 8
	storageSenderKeySigLen   = 64
	storageChainKeyLen       = 32
)

type inboxBackfillRow struct {
	id              string
	accountID       string
	threadID        string
	msgType         string
	contentText     string
	mediaExtract    string
	attachmentsJSON string
	sentAt          int64
}

func backfillInboxMessageFTS(ctx context.Context, tx *sql.Tx) error {
	var (
		lastSentAt int64
		lastID     string
		hasCursor  bool
	)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch, err := fetchInboxBackfillBatch(ctx, tx, hasCursor, lastSentAt, lastID, inboxBackfillBatchSize)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		last := batch[len(batch)-1]
		lastSentAt = last.sentAt
		lastID = last.id
		hasCursor = true

		for _, row := range batch {
			if isStorageEncryptedOrControlMessage(row.msgType, row.contentText) {
				continue
			}
			searchDoc := BuildInboxSearchDocument(row.contentText, row.mediaExtract, row.attachmentsJSON)
			if searchDoc == "" {
				continue
			}
			if err := InsertInboxMessageFTS(ctx, tx, row.id, row.accountID, row.threadID, searchDoc); err != nil {
				return fmt.Errorf("backfill inbox_message_fts for %s: %w", row.id, err)
			}
		}
	}
}

func fetchInboxBackfillBatch(ctx context.Context, tx *sql.Tx, hasCursor bool, lastSentAt int64, lastID string, limit int) ([]inboxBackfillRow, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if !hasCursor {
		rows, err = tx.QueryContext(ctx, `
			SELECT id, account_id, thread_id, msg_type, content_text, media_extract, attachments_json, sent_at
			FROM messages
			WHERE is_deleted_local = 0
			  AND msg_type != 'e2ee'
			  AND LOWER(msg_type) NOT IN ('chat.delete', 'chat.del', 'chat.undo', 'chat.reaction')
			  AND (is_recalled = 0 OR recall_preserved = 1)
			ORDER BY sent_at ASC, id ASC
			LIMIT ?
		`, limit)
	} else {
		rows, err = tx.QueryContext(ctx, `
			SELECT id, account_id, thread_id, msg_type, content_text, media_extract, attachments_json, sent_at
			FROM messages
			WHERE is_deleted_local = 0
			  AND msg_type != 'e2ee'
			  AND LOWER(msg_type) NOT IN ('chat.delete', 'chat.del', 'chat.undo', 'chat.reaction')
			  AND (is_recalled = 0 OR recall_preserved = 1)
			  AND (sent_at > ? OR (sent_at = ? AND id > ?))
			ORDER BY sent_at ASC, id ASC
			LIMIT ?
		`, lastSentAt, lastSentAt, lastID, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("query inbox backfill batch: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]inboxBackfillRow, 0, limit)
	for rows.Next() {
		var r inboxBackfillRow
		if scanErr := rows.Scan(
			&r.id, &r.accountID, &r.threadID, &r.msgType,
			&r.contentText, &r.mediaExtract, &r.attachmentsJSON, &r.sentAt,
		); scanErr != nil {
			return nil, fmt.Errorf("scan inbox backfill row: %w", scanErr)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate inbox backfill batch: %w", err)
	}
	return out, nil
}

// isStorageEncryptedOrControlMessage keeps internal/storage decoupled from internal/zalo
// while filtering E2EE ciphertexts and Zalo control packets during Migration v7 backfill.
func isStorageEncryptedOrControlMessage(msgType, contentText string) bool {
	if isStorageEncryptedMsgType(msgType) {
		return true
	}
	if isStorageControlPayload(msgType, contentText) {
		return true
	}
	return isStorageEncryptedE2EEPayload(contentText)
}

func isStorageEncryptedMsgType(msgType string) bool {
	low := strings.ToLower(strings.TrimSpace(msgType))
	if low == "" {
		return false
	}
	return low == "e2ee" ||
		low == "e2e" ||
		strings.HasSuffix(low, ".e2e") ||
		strings.HasSuffix(low, ".e2ee") ||
		strings.HasSuffix(low, "_e2e") ||
		strings.HasSuffix(low, "_e2ee") ||
		strings.Contains(low, "encrypted")
}

func unwrapStorageQuotedString(s string) string {
	unwrapped := strings.TrimSpace(s)
	for range 2 {
		if !strings.HasPrefix(unwrapped, `"`) {
			break
		}
		var out string
		if err := json.Unmarshal([]byte(unwrapped), &out); err != nil {
			break
		}
		unwrapped = strings.TrimSpace(out)
	}
	return unwrapped
}

func isStorageControlPayload(msgType, raw string) bool {
	mt := strings.ToLower(strings.TrimSpace(msgType))
	switch mt {
	case "chat.delete", "chat.del", "chat.undo", "chat.reaction":
		return true
	}
	unwrapped := unwrapStorageQuotedString(raw)
	if unwrapped == "" {
		return false
	}
	switch unwrapped[0] {
	case '[':
		var items []struct {
			GlobalDelMsgID jsontext.Value `json:"globalDelMsgId"`
			ClientDelMsgID jsontext.Value `json:"clientDelMsgId"`
		}
		if err := json.Unmarshal([]byte(unwrapped), &items); err != nil || len(items) == 0 {
			return false
		}
		for _, it := range items {
			if len(bytes.TrimSpace(it.GlobalDelMsgID)) == 0 && len(bytes.TrimSpace(it.ClientDelMsgID)) == 0 {
				return false
			}
		}
		return true
	case '{':
		var probe struct {
			GlobalDelMsgID jsontext.Value   `json:"globalDelMsgId"`
			ClientDelMsgID jsontext.Value   `json:"clientDelMsgId"`
			DeleteMsg      jsontext.Value   `json:"deleteMsg"`
			GlobalMsgID    jsontext.Value   `json:"globalMsgId"`
			CliMsgID       jsontext.Value   `json:"cliMsgId"`
			MsgID          jsontext.Value   `json:"msgId"`
			RealMsgID      jsontext.Value   `json:"realMsgId"`
			RMsg           []jsontext.Value `json:"rMsg"`
			RIcon          string           `json:"rIcon"`
			RType          *int             `json:"rType"`
		}
		if err := json.Unmarshal([]byte(unwrapped), &probe); err != nil {
			return false
		}
		if len(bytes.TrimSpace(probe.GlobalDelMsgID)) > 0 || len(bytes.TrimSpace(probe.ClientDelMsgID)) > 0 {
			return true
		}
		delMsg := bytes.TrimSpace(probe.DeleteMsg)
		if len(delMsg) > 0 && !bytes.Equal(delMsg, []byte(storageJSONNullLiteral)) {
			if delMsg[0] == '{' {
				return true
			}
			if bytes.Equal(delMsg, []byte("0")) && (len(bytes.TrimSpace(probe.GlobalMsgID)) > 0 ||
				len(bytes.TrimSpace(probe.CliMsgID)) > 0 ||
				len(bytes.TrimSpace(probe.MsgID)) > 0 ||
				len(bytes.TrimSpace(probe.RealMsgID)) > 0) {
				return true
			}
		}
		if len(probe.RMsg) > 0 && (probe.RIcon != "" || probe.RType != nil) {
			return true
		}
	}
	return false
}

func isStorageEncryptedE2EEPayload(raw string) bool {
	s := unwrapStorageQuotedString(raw)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "{") {
		return containsStorageEncryptedE2EEObject([]byte(s), 0)
	}
	return isStorageRawSignalE2EE(s)
}

func isStorageKnownE2EEField(key string) bool {
	switch key {
	case "id", "stickerId", "catId", "cateId", "type", "extInfo",
		"href", "thumb", "title", "description", "text", storageWireKeyParams,
		"hd", "oriUrl", "rawUrl", "fileName", "uri", "stickerUrl",
		"stickerWebpUrl", "stickerSpriteUrl", "thumbUrl", "address":
		return true
	default:
		return false
	}
}

func containsStorageEncryptedE2EEObject(raw []byte, depth int) bool {
	if depth > 2 {
		return false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || len(trimmed) > storageMaxE2EEInspectLen || trimmed[0] != '{' {
		return false
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(trimmed, &fields); err != nil || len(fields) == 0 {
		return false
	}
	for k, v := range fields {
		if !isStorageKnownE2EEField(k) {
			continue
		}
		vt := bytes.TrimSpace(v)
		if len(vt) == 0 || bytes.Equal(vt, []byte(storageJSONNullLiteral)) {
			continue
		}
		if vt[0] == '"' {
			var strVal string
			if err := json.Unmarshal(vt, &strVal); err != nil {
				continue
			}
			strVal = strings.TrimSpace(strVal)
			if strVal == "" {
				continue
			}
			if isStorageRawSignalE2EE(strVal) {
				return true
			}
			if k == storageWireKeyParams && strings.HasPrefix(strVal, "{") && containsStorageEncryptedE2EEObject([]byte(strVal), depth+1) {
				return true
			}
			continue
		}
		if k == storageWireKeyParams && vt[0] == '{' && containsStorageEncryptedE2EEObject(vt, depth+1) {
			return true
		}
	}
	return false
}

func isStorageRawSignalE2EE(raw string) bool {
	s := unwrapStorageQuotedString(raw)
	if len(s) < storageMinSignalB64Chars || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	decoded, err := decodeStorageBase64(s)
	if err != nil || len(decoded) < storageMinSignalBytes {
		return false
	}
	switch decoded[0] {
	case 0x03:
		return isStoragePreKeySignalMessage(decoded[1:])
	case 0x02:
		return isStorageSignalMessage(decoded[1:])
	case 0x01:
		return isStorageSignalMessage(decoded[1:]) || isStoragePreKeySignalMessage(decoded[1:])
	case 0x04:
		return isStorageSenderKeyMessage(decoded[1:])
	case 0x05:
		return isStorageSenderKeyDistributionMessage(decoded[1:])
	case storageSignalVersion33:
		return isStorageSignalMessage(decoded) ||
			isStoragePreKeySignalMessage(decoded) ||
			isStorageSenderKeyMessage(decoded) ||
			isStorageSenderKeyDistributionMessage(decoded)
	default:
		return false
	}
}

func decodeStorageBase64(s string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(s)
}

func isStorageSignalMessage(buf []byte) bool {
	if len(buf) < 1+storageCurve25519Len+4+storageSignalMACLen || buf[0] != storageSignalVersion33 {
		return false
	}
	body := buf[1 : len(buf)-storageSignalMACLen]
	var hasRatchetKey, hasCounter, hasCiphertext bool
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			return false
		}
		body = body[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) != storageCurve25519Len || v[0] != storageCurve25519Tag {
				return false
			}
			hasRatchetKey = true
			body = body[m:]
		case (num == 2 || num == 3) && typ == protowire.VarintType:
			_, m := protowire.ConsumeVarint(body)
			if m < 0 {
				return false
			}
			if num == 2 {
				hasCounter = true
			}
			body = body[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) == 0 {
				return false
			}
			hasCiphertext = true
			body = body[m:]
		default:
			return false
		}
	}
	return hasRatchetKey && hasCounter && hasCiphertext
}

func isStoragePreKeySignalMessage(buf []byte) bool {
	if len(buf) < 1+2*(storageCurve25519Len+2)+storageCurve25519Len || buf[0] != storageSignalVersion33 {
		return false
	}
	body := buf[1:]
	var hasBaseKey, hasIdentityKey, hasInnerMsg bool
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			return false
		}
		body = body[n:]
		switch {
		case (num == 1 || num == 5 || num == 6) && typ == protowire.VarintType:
			_, m := protowire.ConsumeVarint(body)
			if m < 0 {
				return false
			}
			body = body[m:]
		case (num == 2 || num == 3) && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) != storageCurve25519Len || v[0] != storageCurve25519Tag {
				return false
			}
			if num == 2 {
				hasBaseKey = true
			} else {
				hasIdentityKey = true
			}
			body = body[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || !isStorageSignalMessage(v) {
				return false
			}
			hasInnerMsg = true
			body = body[m:]
		default:
			return false
		}
	}
	return hasBaseKey && hasIdentityKey && hasInnerMsg
}

func isStorageSenderKeyMessage(buf []byte) bool {
	if len(buf) < 1+6+storageSenderKeySigLen || buf[0] != storageSignalVersion33 {
		return false
	}
	body := buf[1 : len(buf)-storageSenderKeySigLen]
	var hasID, hasIter, hasCiphertext bool
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			return false
		}
		body = body[n:]
		switch {
		case (num == 1 || num == 2) && typ == protowire.VarintType:
			_, m := protowire.ConsumeVarint(body)
			if m < 0 {
				return false
			}
			if num == 1 {
				hasID = true
			} else {
				hasIter = true
			}
			body = body[m:]
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) == 0 {
				return false
			}
			hasCiphertext = true
			body = body[m:]
		default:
			return false
		}
	}
	return hasID && hasIter && hasCiphertext
}

func isStorageSenderKeyDistributionMessage(buf []byte) bool {
	if len(buf) < 1+storageChainKeyLen+storageCurve25519Len+6 || buf[0] != storageSignalVersion33 {
		return false
	}
	body := buf[1:]
	var hasID, hasIter, hasChainKey, hasSigningKey bool
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			return false
		}
		body = body[n:]
		switch {
		case (num == 1 || num == 2) && typ == protowire.VarintType:
			_, m := protowire.ConsumeVarint(body)
			if m < 0 {
				return false
			}
			if num == 1 {
				hasID = true
			} else {
				hasIter = true
			}
			body = body[m:]
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) != storageChainKeyLen {
				return false
			}
			hasChainKey = true
			body = body[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) != storageCurve25519Len || v[0] != storageCurve25519Tag {
				return false
			}
			hasSigningKey = true
			body = body[m:]
		default:
			return false
		}
	}
	return hasID && hasIter && hasChainKey && hasSigningKey
}
