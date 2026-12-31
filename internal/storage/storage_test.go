package storage

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	"github.com/ncruces/go-sqlite3/ext/vec1"
)

func testMasterKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i + 1)
	}
	return k
}

func TestOpenMigrationsFTS5AndVec1(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "vazy.db")
	db, err := Open(t.Context(), dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Verify WAL and foreign_keys pragmas.
	var journalMode string
	if err := db.SQL().QueryRowContext(t.Context(), `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}
	var fkEnabled int
	if err := db.SQL().QueryRowContext(t.Context(), `PRAGMA foreign_keys`).Scan(&fkEnabled); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if fkEnabled != 1 {
		t.Errorf("foreign_keys = %d, want 1", fkEnabled)
	}

	// Verify admin_accounts CHECK (id = 1) rejects id=2.
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO admin_accounts (id, username, display_name, password_hash, preferred_locale, created_at, updated_at)
		VALUES (2, 'bad', 'Bad', 'hash', 'en', ?, ?)
	`, now, now); err == nil {
		t.Fatal("expected CHECK (id = 1) to reject id = 2")
	}

	// Insert account and message for FTS5 + vec1 verification.
	acctID := uuid.NewV7().String()
	msgID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Work', 'imei-1', 'ua-1', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, content_text, sent_at, created_at)
		VALUES (?, ?, 't1', 'z1', 'u1', 'Hợp đồng dự án Alpha đã duyệt', ?, ?)
	`, msgID, acctID, now, now); err != nil {
		t.Fatalf("insert message: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO message_fts (msg_id, account_id, thread_id, content_text, media_extract)
		VALUES (?, ?, 't1', 'Hợp đồng dự án Alpha đã duyệt', '')
	`, msgID, acctID); err != nil {
		t.Fatalf("insert message_fts: %v", err)
	}

	var matchedMsgID string
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT msg_id FROM message_fts WHERE message_fts MATCH 'đồng' AND account_id = ?
	`, acctID).Scan(&matchedMsgID); err != nil {
		t.Fatalf("query message_fts: %v", err)
	}
	if matchedMsgID != msgID {
		t.Errorf("FTS5 matched %q, want %q", matchedMsgID, msgID)
	}

	// Verify vec1 vector insert & cosine similarity query.
	res, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO message_vector_index (msg_id, account_id, thread_id) VALUES (?, ?, 't1')
	`, msgID, acctID)
	if err != nil {
		t.Fatalf("insert message_vector_index: %v", err)
	}
	vecRowID, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("LastInsertId: %v", err)
	}

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO message_vectors (rowid, vector) VALUES (?, vec1_from_json('[1,0,0,0]'))
	`, vecRowID); err != nil {
		t.Fatalf("insert message_vectors: %v", err)
	}

	var gotMsg string
	var dist float64
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT mvi.msg_id, vec1_cos_distance(mv.vector, vec1_from_json('[1,0,0,0]')) AS dist
		FROM message_vectors mv
		JOIN message_vector_index mvi ON mvi.vec_rowid = mv.rowid
		WHERE mvi.account_id = ? AND mvi.thread_id = 't1'
		ORDER BY dist ASC
		LIMIT 1
	`, acctID).Scan(&gotMsg, &dist); err != nil {
		t.Fatalf("query vec1 distance: %v", err)
	}
	if gotMsg != msgID {
		t.Errorf("vec1 query returned %q, want %q", gotMsg, msgID)
	}
	if dist > 0.0001 {
		t.Errorf("expected near-zero cosine distance, got %v", dist)
	}
}

func TestVaultAADIsolationAndTamperRejection(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "vault.db")
	db, err := Open(t.Context(), dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	secret := []byte(`{"cookie":"sid=abc","zpw_enk":"secretKey"}`)
	if err := vault.Seal(t.Context(), PurposeZaloSession, "acct-1", 1, secret); err != nil {
		t.Fatalf("Seal: %v", err)
	}

	exists, err := vault.Exists(t.Context(), PurposeZaloSession, "acct-1")
	if err != nil || !exists {
		t.Fatalf("Exists = (%v, %v), want (true, nil)", exists, err)
	}

	got, err := vault.Open(t.Context(), PurposeZaloSession, "acct-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatalf("decrypted secret mismatch")
	}

	// Opening under wrong entity or wrong purpose must fail.
	if _, err := vault.Open(t.Context(), PurposeZaloSession, "acct-2"); !errors.Is(err, ErrSecretNotFound) {
		t.Errorf("expected ErrSecretNotFound for acct-2, got %v", err)
	}
	if _, err := vault.Open(t.Context(), PurposeZaloProxy, "acct-1"); !errors.Is(err, ErrSecretNotFound) {
		t.Errorf("expected ErrSecretNotFound for wrong purpose, got %v", err)
	}

	// Simulate cross-entity row swap in SQLite (copy acct-1 ciphertext into acct-2 key_id).
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO vault_secrets (key_id, purpose, entity_id, key_version, nonce_12b, ciphertext, updated_at)
		SELECT 'zalo_session:acct-2', 'zalo_session', 'acct-2', key_version, nonce_12b, ciphertext, updated_at
		FROM vault_secrets WHERE key_id = 'zalo_session:acct-1'
	`); err != nil {
		t.Fatalf("simulate cross-entity swap: %v", err)
	}
	if _, err := vault.Open(t.Context(), PurposeZaloSession, "acct-2"); !errors.Is(err, ErrVaultAuthFailed) {
		t.Errorf("expected ErrVaultAuthFailed on cross-entity AAD mismatch, got %v", err)
	}

	// Simulate ciphertext bit flip.
	if _, err := db.SQL().ExecContext(t.Context(), `
		UPDATE vault_secrets SET ciphertext = zeroblob(32) WHERE key_id = 'zalo_session:acct-1'
	`); err != nil {
		t.Fatalf("corrupt ciphertext: %v", err)
	}
	if _, err := vault.Open(t.Context(), PurposeZaloSession, "acct-1"); !errors.Is(err, ErrVaultAuthFailed) {
		t.Errorf("expected ErrVaultAuthFailed on corrupted ciphertext, got %v", err)
	}

	if err := vault.Delete(t.Context(), PurposeZaloSession, "acct-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	exists, err = vault.Exists(t.Context(), PurposeZaloSession, "acct-1")
	if err != nil || exists {
		t.Errorf("expected secret deleted, exists=%v err=%v", exists, err)
	}
}

func TestR2SyncerRoundTripAndTamperFailFast(t *testing.T) {
	t.Parallel()

	var (
		mu       sync.Mutex
		stored   []byte
		gotEpoch string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			if stored == nil {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(stored)
		case http.MethodPut:
			data, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			stored = data
			gotEpoch = r.Header.Get("X-Vazy-Snapshot-Epoch")
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	key := testMasterKey()
	endpoint := srv.URL + "/snapshots/vazy.db.enc"

	// 1. Fresh boot with 404 from R2 succeeds cleanly.
	db1Path := filepath.Join(t.TempDir(), "vazy.db")
	sync1, err := NewR2Syncer(endpoint, time.Second, db1Path, key, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewR2Syncer: %v", err)
	}
	if err := sync1.RestoreOnBoot(t.Context()); err != nil {
		t.Fatalf("RestoreOnBoot on 404 failed: %v", err)
	}

	db1, err := Open(t.Context(), db1Path)
	if err != nil {
		t.Fatalf("Open db1: %v", err)
	}
	sync1.AttachDB(db1)

	now := time.Now().Unix()
	acctID := uuid.NewV7().String()
	if _, err := db1.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'RestoredAccount', 'imei-r2', 'ua-r2', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	db1.MarkDirty()

	if err := sync1.FlushNow(t.Context()); err != nil {
		t.Fatalf("FlushNow: %v", err)
	}
	_ = db1.Close()

	mu.Lock()
	snapshotCopy := append([]byte(nil), stored...)
	epochCopy := gotEpoch
	mu.Unlock()

	if len(snapshotCopy) < 32 || string(snapshotCopy[:8]) != "VAZYENC1" {
		t.Fatalf("unexpected VAZYENC1 snapshot header: %q", string(snapshotCopy[:min(8, len(snapshotCopy))]))
	}
	if binary.BigEndian.Uint32(snapshotCopy[8:12]) != 1 {
		t.Fatalf("unexpected snapshot version")
	}
	if epochCopy == "" {
		t.Fatalf("expected X-Vazy-Snapshot-Epoch header")
	}

	// 2b. Restore over existing DB with stale/corrupt -wal and -shm files removes them cleanly.
	db2Dir := t.TempDir()
	db2Path := filepath.Join(db2Dir, "vazy.db")
	if err := os.WriteFile(db2Path+"-wal", []byte("corrupt-stale-wal-bytes"), 0o600); err != nil {
		t.Fatalf("write stale wal: %v", err)
	}
	if err := os.WriteFile(db2Path+"-shm", []byte("corrupt-stale-shm-bytes"), 0o600); err != nil {
		t.Fatalf("write stale shm: %v", err)
	}
	sync2, err := NewR2Syncer(endpoint, time.Second, db2Path, key, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewR2Syncer 2: %v", err)
	}
	if err := sync2.RestoreOnBoot(t.Context()); err != nil {
		t.Fatalf("RestoreOnBoot 2 failed: %v", err)
	}
	db2, err := Open(t.Context(), db2Path)
	if err != nil {
		t.Fatalf("Open db2: %v", err)
	}
	defer func() { _ = db2.Close() }()

	var label string
	if err := db2.SQL().QueryRowContext(t.Context(), `SELECT label FROM zalo_accounts WHERE id = ?`, acctID).Scan(&label); err != nil {
		t.Fatalf("query restored account: %v", err)
	}
	if label != "RestoredAccount" {
		t.Errorf("restored label = %q, want RestoredAccount", label)
	}

	// 3. Tampered ciphertext must fail fast on boot.
	mu.Lock()
	stored[len(stored)-1] ^= 0xFF
	mu.Unlock()

	db3Path := filepath.Join(t.TempDir(), "vazy.db")
	sync3, err := NewR2Syncer(endpoint, time.Second, db3Path, key, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewR2Syncer 3: %v", err)
	}
	if err := sync3.RestoreOnBoot(t.Context()); !errors.Is(err, ErrSnapshotCorrupt) {
		t.Fatalf("expected ErrSnapshotCorrupt on tampered R2 snapshot, got %v", err)
	}

	// 4. Wrong key fails fast too.
	wrongKey := make([]byte, 32)
	copy(wrongKey, key)
	wrongKey[0] ^= 0x01
	syncWrong, err := NewR2Syncer(endpoint, time.Second, filepath.Join(t.TempDir(), "vazy.db"), wrongKey, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewR2Syncer wrong: %v", err)
	}
	if err := syncWrong.RestoreOnBoot(t.Context()); !errors.Is(err, ErrSnapshotCorrupt) {
		t.Fatalf("expected ErrSnapshotCorrupt on wrong key, got %v", err)
	}
}

func TestNoopR2Syncer(t *testing.T) {
	t.Parallel()
	syncer, err := NewR2Syncer("", 30*time.Second, filepath.Join(t.TempDir(), "vazy.db"), testMasterKey(), nil)
	if err != nil {
		t.Fatalf("NewR2Syncer noop: %v", err)
	}
	if syncer.Enabled() {
		t.Fatal("expected disabled syncer")
	}
	if err := syncer.RestoreOnBoot(t.Context()); err != nil {
		t.Fatalf("noop RestoreOnBoot: %v", err)
	}
	if err := syncer.FlushNow(t.Context()); err != nil {
		t.Fatalf("noop FlushNow: %v", err)
	}
}

func TestSchemaV1DefaultsConstraintsIndexesAndCascades(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "schema_v1.db")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open clean v1: %v", err)
	}

	var version int
	if err := db.SQL().QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("query version: %v", err)
	}
	if version != 6 {
		t.Fatalf("schema version = %d, want 6", version)
	}

	now := time.Now().Unix()
	acctID := uuid.NewV7().String()
	msgID := uuid.NewV7().String()
	appID := uuid.NewV7().String()

	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'PrimaryAcct', 'imei-v1', 'ua-v1', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, updated_at)
		VALUES (?, 't-1', 'user', ?)
	`, acctID, now); err != nil {
		t.Fatalf("insert thread_policy: %v", err)
	}

	// Verify per-thread reply configuration defaults.
	var customPrompt, replyTone, replyLang, replyLen, groupPolicy, taskCreationMode string
	var quoteReply, takeoverCooldown int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT custom_prompt, reply_tone, reply_language, reply_length, quote_reply, group_reply_policy, takeover_cooldown_minutes, task_creation_mode
		FROM thread_policies WHERE account_id = ? AND thread_id = 't-1'
	`, acctID).Scan(&customPrompt, &replyTone, &replyLang, &replyLen, &quoteReply, &groupPolicy, &takeoverCooldown, &taskCreationMode); err != nil {
		t.Fatalf("query thread_policies defaults: %v", err)
	}
	if customPrompt != "" || replyTone != "natural" || replyLang != "auto" || replyLen != "medium" || quoteReply != 1 || groupPolicy != "all" || takeoverCooldown != 30 || taskCreationMode != "auto" {
		t.Fatalf("unexpected thread_policies defaults: %q/%q/%q/%q/%d/%q/%d/%q",
			customPrompt, replyTone, replyLang, replyLen, quoteReply, groupPolicy, takeoverCooldown, taskCreationMode)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		UPDATE thread_policies SET task_creation_mode = 'invalid_mode' WHERE account_id = ? AND thread_id = 't-1'
	`, acctID); err == nil {
		t.Fatal("expected CHECK constraint error for invalid task_creation_mode")
	}

	// Verify singleton governance & privacy defaults.
	var storageQuotaMB, storageHighPct, storageLowPct int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT media_quota_mb, evict_high_watermark_pct, evict_low_watermark_pct
		FROM storage_settings WHERE id = 1
	`).Scan(&storageQuotaMB, &storageHighPct, &storageLowPct); err != nil {
		t.Fatalf("query storage_settings defaults: %v", err)
	}
	if storageQuotaMB != 2048 || storageHighPct != 85 || storageLowPct != 70 {
		t.Fatalf("unexpected storage_settings defaults: quota=%d high=%d low=%d", storageQuotaMB, storageHighPct, storageLowPct)
	}

	var antiRecallEnabled, antiRecallArchive, antiRecallBot int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT enabled, archive_media, notify_via_bot FROM anti_recall_settings WHERE account_id = '*'
	`).Scan(&antiRecallEnabled, &antiRecallArchive, &antiRecallBot); err != nil {
		t.Fatalf("query anti_recall_settings defaults: %v", err)
	}
	if antiRecallEnabled != 1 || antiRecallArchive != 1 || antiRecallBot != 0 {
		t.Fatalf("unexpected anti_recall_settings defaults: %d/%d/%d", antiRecallEnabled, antiRecallArchive, antiRecallBot)
	}

	var blockSeen, preserveRecalled, enterToSend int
	if err := db.SQL().QueryRowContext(ctx, `SELECT block_seen, preserve_recalled, enter_to_send FROM chat_settings WHERE id = 1`).Scan(&blockSeen, &preserveRecalled, &enterToSend); err != nil {
		t.Fatalf("query chat_settings defaults: %v", err)
	}
	if blockSeen != 0 || preserveRecalled != 1 || enterToSend != 1 {
		t.Fatalf("unexpected chat_settings defaults: block_seen=%d preserve_recalled=%d enter_to_send=%d", blockSeen, preserveRecalled, enterToSend)
	}

	// Verify CHECK constraints reject invalid values.
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO media_blobs (id, account_id, origin_url_hash, origin_url, kind, created_at)
		VALUES ('b-bad', '', 'h1', 'https://example.com/1', 'invalid_kind', ?)
	`, now); err == nil {
		t.Fatal("expected CHECK constraint error for invalid media_blobs kind")
	}
	if _, err := db.SQL().ExecContext(ctx, `
		UPDATE storage_settings SET evict_low_watermark_pct = 90, evict_high_watermark_pct = 85 WHERE id = 1
	`); err == nil {
		t.Fatal("expected CHECK constraint error when low watermark >= high watermark")
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, priority_bucket, updated_at)
		VALUES (?, 't-bad-bucket', 'user', 'invalid_bucket', ?)
	`, acctID, now); err == nil {
		t.Fatal("expected CHECK constraint error for invalid priority_bucket")
	}

	// Verify hot-path indexes exist (Migration v5 drops 2 redundant duplicate indexes
	// and adds 10 new query-plan verified performance indexes = 31 total).
	var perfIdxCount int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'index' AND name IN (
			'idx_messages_cli_msg_id',
			'idx_messages_thread_visible',
			'idx_messages_thread_sender',
			'idx_messages_pinned',
			'idx_messages_real_msg_id',
			'idx_messages_recalled',
			'idx_messages_recalled_acct',
			'idx_messages_recalled_global',
			'idx_messages_deleted_purge',
			'idx_messages_sent_at',
			'idx_tasks_due_active',
			'idx_tasks_followup',
			'idx_tasks_reminder',
			'idx_tasks_thread',
			'idx_approvals_pending',
			'idx_approvals_pending_exp',
			'idx_approvals_status_thread',
			'idx_approvals_status_created',
			'idx_zalo_conv_inbox_all',
			'idx_zalo_contacts_friends',
			'idx_zalo_groups_account',
			'idx_zalo_friend_requests_dir',
			'idx_media_blobs_gc',
			'idx_media_blobs_sha',
			'idx_media_blobs_kind_access',
			'idx_media_blobs_storage_key',
			'idx_message_media_blob',
			'idx_pending_recalls_created',
			'idx_storage_cleanup_runs_time',
			'idx_style_memory_lookup',
			'idx_kb_vec_acct_doc'
		)
	`).Scan(&perfIdxCount); err != nil {
		t.Fatalf("query indexes: %v", err)
	}
	if perfIdxCount != 31 {
		t.Fatalf("performance index count = %d, want 31", perfIdxCount)
	}
	var redundantIdxCount int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'index' AND name IN ('idx_messages_zalo_msg_id', 'idx_zalo_conversations_inbox')
	`).Scan(&redundantIdxCount); err != nil {
		t.Fatalf("query dropped duplicate indexes: %v", err)
	}
	if redundantIdxCount != 0 {
		t.Fatalf("redundant duplicate index count = %d, want 0", redundantIdxCount)
	}

	// Verify message defaults, media_blobs, message_media, pending_recalls.
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, content_text, sent_at, created_at)
		VALUES (?, ?, 't-1', 'zm-1', 'u-1', 'Xin chào', ?, ?)
	`, msgID, acctID, now, now); err != nil {
		t.Fatalf("insert message: %v", err)
	}
	var deliveryStatus, realMsgID, recalledBy string
	var isRecalled, recalledAt, recallPreserved int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT delivery_status, real_msg_id, is_recalled, recalled_at, recalled_by, recall_preserved FROM messages WHERE id = ?
	`, msgID).Scan(&deliveryStatus, &realMsgID, &isRecalled, &recalledAt, &recalledBy, &recallPreserved); err != nil {
		t.Fatalf("query message defaults: %v", err)
	}
	if deliveryStatus != "sent" || realMsgID != "" || isRecalled != 0 || recalledAt != 0 || recalledBy != "" || recallPreserved != 0 {
		t.Fatalf("unexpected message defaults: status=%q realMsgID=%q isRecalled=%d recalledAt=%d recalledBy=%q recallPreserved=%d",
			deliveryStatus, realMsgID, isRecalled, recalledAt, recalledBy, recallPreserved)
	}

	blobID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO media_blobs (id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type, byte_size, storage_backend, storage_key, status, created_at)
		VALUES (?, ?, 'abcd', 'hash1', 'https://cdn.example.com/1.jpg', 'image', 'image/jpeg', 1024, 'local', 'key1.vzb', 'stored', ?)
	`, blobID, acctID, now); err != nil {
		t.Fatalf("insert media_blobs: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES (?, ?, 0, 'primary', ?)
	`, msgID, acctID, blobID); err != nil {
		t.Fatalf("insert message_media: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO pending_recalls (account_id, zalo_msg_id, cli_msg_id, real_msg_id, recalled_by, recalled_at, created_at)
		VALUES (?, 'zm-missing', 'cm-missing', '', 'u-2', ?, ?)
	`, acctID, now*1000, now); err != nil {
		t.Fatalf("insert pending_recalls: %v", err)
	}

	// Verify approval_queue accepts all 9 action types and rejects unknown ones.
	allActionTypes := []string{
		"send_reply", "quote_reply", "add_reaction",
		"create_task", "update_task", "create_reminder",
		"create_poll", "create_note", "send_link",
	}
	for i, at := range allActionTypes {
		id := appID
		if i > 0 {
			id = uuid.NewV7().String()
		}
		sc := "NEW-" + at
		idem := "idem-new-" + at + "-" + string(rune('a'+i))
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO approval_queue (id, short_code, account_id, thread_id, action_type, canonical_payload_json, action_digest, idempotency_key, expires_at, created_at)
			VALUES (?, ?, ?, 't-1', ?, '{}', 'dig', ?, ?, ?)
		`, id, sc, acctID, at, idem, now+3600, now); err != nil {
			t.Fatalf("approval_queue rejected valid action_type %q: %v", at, err)
		}
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO approval_queue (id, short_code, account_id, thread_id, action_type, canonical_payload_json, action_digest, idempotency_key, expires_at, created_at)
		VALUES (?, 'BAD-1', ?, 't-1', 'unknown_action', '{}', 'dig', 'idem-bad', ?, ?)
	`, uuid.NewV7().String(), acctID, now+3600, now); err == nil {
		t.Fatal("expected CHECK constraint failure for unknown_action")
	}

	// Populate Zalo tables and verify zero forbidden columns and ON DELETE CASCADE.
	stmts := []string{
		`INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, updated_at) VALUES (?, 't1', 'user', 'Minh', ?)`,
		`INSERT INTO zalo_labels (account_id, label_id, text, updated_at) VALUES (?, 'lbl-1', 'VIP', ?)`,
		`INSERT INTO zalo_contacts (account_id, user_id, display_name, is_friend, updated_at) VALUES (?, 'u-1', 'Minh', 1, ?)`,
		`INSERT INTO zalo_friend_requests (account_id, user_id, direction, display_name, created_at, updated_at) VALUES (?, 'u-2', 'received', 'Lan', 1, ?)`,
		`INSERT INTO zalo_groups (account_id, group_id, name, updated_at) VALUES (?, 'g-1', 'Dev Team', ?)`,
		`INSERT INTO zalo_group_members (account_id, group_id, user_id, role, status, updated_at) VALUES (?, 'g-1', 'u-1', 'owner', 'active', ?)`,
		`INSERT INTO zalo_group_invites (account_id, group_id, group_name, updated_at) VALUES (?, 'g-inv-1', 'New Group', ?)`,
		`INSERT INTO zalo_boards (account_id, thread_id, board_id, board_type, title, updated_at) VALUES (?, 'g-1', 'b-1', 'poll', 'Lunch?', ?)`,
		`INSERT INTO zalo_quick_messages (account_id, qm_id, keyword, title, updated_at) VALUES (?, 'qm-1', '/hi', 'Xin chào', ?)`,
		`INSERT INTO zalo_bank_accounts (account_id, bank_account_id, bin, bank_number, updated_at) VALUES (?, 'ba-1', '970436', '123456', ?)`,
		`INSERT INTO zalo_account_state (account_id, is_business, updated_at) VALUES (?, 1, ?)`,
	}
	for _, s := range stmts {
		if _, err := db.SQL().ExecContext(ctx, s, acctID, now); err != nil {
			t.Fatalf("insert table row (%s): %v", s, err)
		}
	}

	zaloTables := []string{
		"zalo_conversations", "zalo_labels", "zalo_contacts",
		"zalo_friend_requests", "zalo_groups", "zalo_group_members",
		"zalo_group_invites", "zalo_boards", "zalo_quick_messages",
		"zalo_bank_accounts", "zalo_account_state",
	}
	for _, tbl := range zaloTables {
		assertNoForbiddenColumns(ctx, t, db, tbl)
	}

	// Verify idempotent re-open preserves all existing rows.
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	db, err = Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("re-open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Delete parent account -> all child rows must cascade delete.
	if _, err := db.SQL().ExecContext(ctx, `DELETE FROM zalo_accounts WHERE id = ?`, acctID); err != nil {
		t.Fatalf("delete zalo_account: %v", err)
	}
	for _, tbl := range append(zaloTables, "thread_policies", "messages", "approval_queue", "message_media") {
		var cnt int
		if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+tbl+` WHERE account_id = ?`, acctID).Scan(&cnt); err != nil {
			t.Fatalf("count %s after cascade: %v", tbl, err)
		}
		if cnt != 0 {
			t.Fatalf("expected 0 rows in %s after ON DELETE CASCADE, got %d", tbl, cnt)
		}
	}
}

func assertNoForbiddenColumns(ctx context.Context, t *testing.T, db *DB, tbl string) {
	t.Helper()
	cols, err := db.SQL().QueryContext(ctx, `SELECT name, type FROM pragma_table_info(?)`, tbl)
	if err != nil {
		t.Fatalf("pragma_table_info(%s): %v", tbl, err)
	}
	defer func() { _ = cols.Close() }()
	for cols.Next() {
		var cname, ctype string
		if err := cols.Scan(&cname, &ctype); err != nil {
			t.Fatalf("scan pragma_table_info(%s): %v", tbl, err)
		}
		lowerName := strings.ToLower(cname)
		if strings.Contains(lowerName, "pin_code") || strings.Contains(lowerName, "hidden_pin") || lowerName == "pin" {
			t.Fatalf("forbidden Hidden Chat PIN column %q found in %s", cname, tbl)
		}
		if strings.EqualFold(ctype, "BLOB") {
			t.Fatalf("forbidden binary BLOB column %q found in %s", cname, tbl)
		}
	}
}

func TestMigrationV2TaskCreationModeAndFollowupColumns(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "v1_to_v2.db")

	// Seed a v1-only SQLite file first.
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
		t.Fatalf("record v1 migration: %v", err)
	}
	acctID := uuid.NewV7().String()
	taskID := uuid.NewV7().String()
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Work', 'imei-mig', 'ua-mig', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, mode, updated_at)
		VALUES (?, 'thread-v1', 'user', 'copilot', ?)
	`, acctID, now); err != nil {
		t.Fatalf("insert v1 thread_policy: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO tasks (id, account_id, title, status, created_at, updated_at)
		VALUES (?, ?, 'Existing v1 task', 'in_progress', ?, ?)
	`, taskID, acctID, now, now); err != nil {
		t.Fatalf("insert v1 task: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw v1 db: %v", err)
	}

	// Open with v2 migration runner.
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open upgrade v1->v2: %v", err)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("query version: %v", err)
	}
	if version < 2 || version != 6 {
		t.Fatalf("version = %d, want 6 (>= 2)", version)
	}

	var mode, taskMode string
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT mode, task_creation_mode FROM thread_policies WHERE account_id = ? AND thread_id = 'thread-v1'
	`, acctID).Scan(&mode, &taskMode); err != nil {
		t.Fatalf("query upgraded thread_policy: %v", err)
	}
	if mode != "copilot" || taskMode != "auto" {
		t.Fatalf("upgraded thread_policy = (%q, %q), want ('copilot', 'auto')", mode, taskMode)
	}

	if _, err := db.SQL().ExecContext(ctx, `
		UPDATE thread_policies SET task_creation_mode = 'confirm' WHERE account_id = ? AND thread_id = 'thread-v1'
	`, acctID); err != nil {
		t.Fatalf("set task_creation_mode=confirm: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		UPDATE thread_policies SET task_creation_mode = 'bogus' WHERE account_id = ? AND thread_id = 'thread-v1'
	`, acctID); err == nil {
		t.Fatal("expected CHECK failure for task_creation_mode='bogus'")
	}

	var title string
	var lastFollowup int64
	var followupCount int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT title, last_followup_at, followup_count FROM tasks WHERE id = ?
	`, taskID).Scan(&title, &lastFollowup, &followupCount); err != nil {
		t.Fatalf("query upgraded task: %v", err)
	}
	if title != "Existing v1 task" || lastFollowup != 0 || followupCount != 0 {
		t.Fatalf("upgraded task = (%q, %d, %d), want ('Existing v1 task', 0, 0)", title, lastFollowup, followupCount)
	}
}

func TestMigrationV3LastMsgTypeAndDisplayNameBackfill(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "migrate_v3.db")

	// Build a pre-v3 database (v1 + v2 schema only).
	rawDB, err := driver.Open(buildDSN(dbPath), func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		t.Fatalf("driver.Open v2: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, migrations[0].sql); err != nil {
		t.Fatalf("apply v1 sql: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, migrations[1].sql); err != nil {
		t.Fatalf("apply v2 sql: %v", err)
	}
	now := time.Now().Unix()
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(1, ?), (2, ?)`, now, now); err != nil {
		t.Fatalf("record v1/v2 migrations: %v", err)
	}

	acctID := uuid.NewV7().String()
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'V3Acct', 'imei-v3', 'ua-v3', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	// Seed contacts & groups.
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_contacts (account_id, user_id, alias, display_name, zalo_name, is_friend, updated_at)
		VALUES
			(?, 'u-alias', 'Boss Lan', 'Lan Nguyen', 'Lan', 1, ?),
			(?, 'u-plain', '', 'Minh Tran', 'Minh', 1, ?)
	`, acctID, now, acctID, now); err != nil {
		t.Fatalf("insert contacts: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_groups (account_id, group_id, name, total_members, updated_at)
		VALUES (?, 'g-1', 'Engineering Core', 12, ?)
	`, acctID, now); err != nil {
		t.Fatalf("insert group: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, updated_at)
		VALUES (?, 'u-policy', 'user', 'Policy Contact', ?)
	`, acctID, now); err != nil {
		t.Fatalf("insert thread_policy: %v", err)
	}

	// Seed pre-v3 conversations: empty display_name, ID-only display_name, "Group <id>", and empty preview/last_msg_at.
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_preview, last_msg_at, updated_at)
		VALUES
			(?, 'u-alias', 'user', '', '', 0, ?),
			(?, 'u-plain', 'user', 'u-plain', 'Existing preview', 1700000001000, ?),
			(?, 'g-1', 'group', 'Group g-1', '', 0, ?),
			(?, 'u-policy', 'user', '', 'Hi', 1700000002000, ?),
			(?, 'u-sender', 'user', 'u-sender', '', 0, ?)
	`, acctID, now, acctID, now, acctID, now, acctID, now, acctID, now); err != nil {
		t.Fatalf("insert conversations: %v", err)
	}

	// Seed messages including a newer control message (chat.undo) and a deleted message to ensure backfill skips them.
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, is_self, is_deleted_local, sent_at, created_at)
		VALUES
			(?, ?, 'u-alias', 'zm-a1', 'u-alias', 'Lan', 'chat.photo', 'Photo caption', 0, 0, 1700000010000, ?),
			(?, ?, 'u-alias', 'zm-a-ctrl', 'u-alias', 'Lan', 'chat.undo', '{"undo":true}', 0, 0, 1700000020000, ?),
			(?, ?, 'u-alias', 'zm-a-del', 'u-alias', 'Lan', 'webchat', 'Deleted msg', 0, 1, 1700000030000, ?),
			(?, ?, 'u-plain', 'zm-p1', 'u-plain', 'Minh', 'webchat', 'Latest plain text', 0, 0, 1700000015000, ?),
			(?, ?, 'g-1', 'zm-g1', 'u-alias', 'Lan', 'chat.sticker', 'Sticker', 0, 0, 1700000012000, ?),
			(?, ?, 'u-sender', 'zm-s1', 'u-sender', 'Khach Hang Moi', 'webchat', 'Hello from stranger', 0, 0, 1700000018000, ?)
	`,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
	); err != nil {
		t.Fatalf("insert messages: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw v2 db: %v", err)
	}

	// Open with current runner -> upgrades v2 -> v3.
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open upgrade v2->v3: %v", err)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("query version: %v", err)
	}
	if version != 6 {
		t.Fatalf("version = %d, want 6", version)
	}

	type convState struct {
		displayName string
		lastMsgType string
		lastPreview string
		lastMsgAt   int64
	}
	readConv := func(tid string) convState {
		t.Helper()
		var st convState
		if err := db.SQL().QueryRowContext(ctx, `
			SELECT display_name, last_msg_type, last_msg_preview, last_msg_at
			FROM zalo_conversations WHERE account_id = ? AND thread_id = ?
		`, acctID, tid).Scan(&st.displayName, &st.lastMsgType, &st.lastPreview, &st.lastMsgAt); err != nil {
			t.Fatalf("query conv %s: %v", tid, err)
		}
		return st
	}

	if got := readConv("u-alias"); got.displayName != "Boss Lan" || got.lastMsgType != "chat.photo" || got.lastPreview != "Photo caption" || got.lastMsgAt != 1700000010000 {
		t.Fatalf("u-alias backfill mismatch: %+v", got)
	}
	if got := readConv("u-plain"); got.displayName != "Minh Tran" || got.lastMsgType != "webchat" || got.lastPreview != "Existing preview" || got.lastMsgAt != 1700000001000 {
		t.Fatalf("u-plain backfill mismatch: %+v", got)
	}
	if got := readConv("g-1"); got.displayName != "Engineering Core" || got.lastMsgType != "chat.sticker" || got.lastPreview != "Sticker" || got.lastMsgAt != 1700000012000 {
		t.Fatalf("g-1 backfill mismatch: %+v", got)
	}
	if got := readConv("u-policy"); got.displayName != "Policy Contact" || got.lastMsgType != "" || got.lastPreview != "Hi" {
		t.Fatalf("u-policy backfill mismatch: %+v", got)
	}
	if got := readConv("u-sender"); got.displayName != "Khach Hang Moi" || got.lastMsgType != "webchat" || got.lastPreview != "Hello from stranger" || got.lastMsgAt != 1700000018000 {
		t.Fatalf("u-sender backfill mismatch: %+v", got)
	}
}

func TestMigrationV5ToV6(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "migrate_v5_to_v6.db")

	// Seed a v5 database using migrations[0..4].
	rawDB, err := driver.Open(buildDSN(dbPath), func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		t.Fatalf("driver.Open v5: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	now := time.Now().Unix()
	for _, m := range migrations {
		if m.version > 5 {
			continue
		}
		tx, err := rawDB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin v%d: %v", m.version, err)
		}
		if m.fn != nil {
			if err := m.fn(ctx, tx); err != nil {
				_ = tx.Rollback()
				t.Fatalf("apply v%d fn: %v", m.version, err)
			}
		} else if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			t.Fatalf("apply v%d sql: %v", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, m.version, now); err != nil {
			_ = tx.Rollback()
			t.Fatalf("record v%d: %v", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("commit v%d: %v", m.version, err)
		}
	}

	acctID := uuid.NewV7().String()
	msgID := uuid.NewV7().String()
	taskID := uuid.NewV7().String()
	blobID := uuid.NewV7().String()

	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, '9001', 'V5Acct', 'imei-v5', 'ua-v5', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert v5 account: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, updated_at)
		VALUES (?, 't-v5', 'user', ?)
	`, acctID, now); err != nil {
		t.Fatalf("insert v5 thread_policy: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, content_text, sent_at, created_at)
		VALUES (?, ?, 't-v5', 'zm-v5', 'u1', 'hello v5', ?, ?)
	`, msgID, acctID, now, now); err != nil {
		t.Fatalf("insert v5 message: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO tasks (id, account_id, title, status, created_at, updated_at)
		VALUES (?, ?, 'Task v5', 'new', ?, ?)
	`, taskID, acctID, now, now); err != nil {
		t.Fatalf("insert v5 task: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO media_blobs (id, account_id, sha256, origin_url_hash, origin_url, kind, storage_backend, storage_key, status, created_at)
		VALUES (?, ?, 'sha-v5', 'urlhash-v5', 'https://cdn.zadn.vn/v5.jpg', 'image', 'local', 'v5.vzb', 'stored', ?)
	`, blobID, acctID, now); err != nil {
		t.Fatalf("insert v5 media_blob: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES (?, ?, 0, 'primary', ?)
	`, msgID, acctID, blobID); err != nil {
		t.Fatalf("insert v5 message_media: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw v5 db: %v", err)
	}

	// Open upgrades v5 -> v6.
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open upgrade v5->v6: %v", err)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("query version: %v", err)
	}
	if version != 6 {
		t.Fatalf("version = %d, want 6", version)
	}

	var fkEnabled int
	if err := db.SQL().QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fkEnabled); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if fkEnabled != 1 {
		t.Fatalf("foreign_keys = %d, want 1", fkEnabled)
	}

	// Existing rows and new column defaults preserved.
	var label, status string
	var autoRecoverKick int
	var wsLastAliveMs int64
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT label, status, auto_recover_kick, ws_last_alive_ms FROM zalo_accounts WHERE id = ?
	`, acctID).Scan(&label, &status, &autoRecoverKick, &wsLastAliveMs); err != nil {
		t.Fatalf("query upgraded account: %v", err)
	}
	if label != "V5Acct" || status != "connected" || autoRecoverKick != 0 || wsLastAliveMs != 0 {
		t.Fatalf("unexpected upgraded account: label=%q status=%q autoRecoverKick=%d wsLastAliveMs=%d", label, status, autoRecoverKick, wsLastAliveMs)
	}

	// New constraints on zalo_accounts work.
	if _, err := db.SQL().ExecContext(ctx, `
		UPDATE zalo_accounts SET status = 'session_expired', auto_recover_kick = 1, ws_last_alive_ms = 1700000000123 WHERE id = ?
	`, acctID); err != nil {
		t.Fatalf("update account with v6 fields: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		UPDATE zalo_accounts SET auto_recover_kick = 2 WHERE id = ?
	`, acctID); err == nil {
		t.Fatal("expected CHECK failure for auto_recover_kick = 2")
	}

	// New status 'expired' on media_blobs works and all 4 indexes exist.
	if _, err := db.SQL().ExecContext(ctx, `
		UPDATE media_blobs SET status = 'expired' WHERE id = ?
	`, blobID); err != nil {
		t.Fatalf("update media_blob status='expired': %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		UPDATE media_blobs SET status = 'bogus_status' WHERE id = ?
	`, blobID); err == nil {
		t.Fatal("expected CHECK failure for invalid media_blobs status")
	}

	var idxCount int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'index' AND name IN (
			'idx_media_blobs_gc',
			'idx_media_blobs_sha',
			'idx_media_blobs_kind_access',
			'idx_media_blobs_storage_key',
			'idx_tasks_todo'
		)
	`).Scan(&idxCount); err != nil {
		t.Fatalf("query v6 indexes: %v", err)
	}
	if idxCount != 5 {
		t.Fatalf("expected 5 indexes (4 media_blobs + idx_tasks_todo), got %d", idxCount)
	}

	// tasks.zalo_todo_id column exists with default ''.
	var todoID string
	if err := db.SQL().QueryRowContext(ctx, `SELECT zalo_todo_id FROM tasks WHERE id = ?`, taskID).Scan(&todoID); err != nil {
		t.Fatalf("query tasks.zalo_todo_id: %v", err)
	}
	if todoID != "" {
		t.Fatalf("expected empty default zalo_todo_id, got %q", todoID)
	}

	// Verify foreign keys / ON DELETE CASCADE remain intact across rebuilt tables.
	if _, err := db.SQL().ExecContext(ctx, `DELETE FROM zalo_accounts WHERE id = ?`, acctID); err != nil {
		t.Fatalf("delete parent account: %v", err)
	}
	for _, tbl := range []string{"thread_policies", "messages", "tasks", "message_media"} {
		var cnt int
		if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+tbl+` WHERE account_id = ?`, acctID).Scan(&cnt); err != nil {
			t.Fatalf("count %s: %v", tbl, err)
		}
		if cnt != 0 {
			t.Fatalf("expected 0 rows in %s after ON DELETE CASCADE, got %d", tbl, cnt)
		}
	}
}
