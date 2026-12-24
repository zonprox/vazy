package storage

import (
	"bytes"
	"context"
	"database/sql"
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

func TestMigrationsV4ToV6UpgradeActionTypesAndCascades(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "upgrade_v3_to_v6.db")

	// 1. Seed a v3 database before v4-v6 migrations run.
	rawDB, err := driver.Open(buildDSN(dbPath), func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		t.Fatalf("driver.Open v3: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		PRAGMA foreign_keys = ON;
		CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);
	`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("create schema_migrations: %v", err)
	}
	now := time.Now().Unix()
	for _, m := range migrations {
		if m.version > 3 {
			continue
		}
		if _, err := rawDB.ExecContext(ctx, m.sql); err != nil {
			_ = rawDB.Close()
			t.Fatalf("apply v%d: %v", m.version, err)
		}
		if _, err := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, m.version, now); err != nil {
			_ = rawDB.Close()
			t.Fatalf("record v%d: %v", m.version, err)
		}
	}

	acctID := uuid.NewV7().String()
	msgID := uuid.NewV7().String()
	appID := uuid.NewV7().String()
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'LegacyAcct', 'imei-v3', 'ua-v3', ?, ?)
	`, acctID, now, now); err != nil {
		_ = rawDB.Close()
		t.Fatalf("insert v3 account: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, content_text, sent_at, created_at)
		VALUES (?, ?, 't-v3', 'zm-v3', 'u-1', 'Tin nhắn cũ', ?, ?)
	`, msgID, acctID, now, now); err != nil {
		_ = rawDB.Close()
		t.Fatalf("insert v3 message: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO approval_queue (id, short_code, account_id, thread_id, action_type, canonical_payload_json, action_digest, idempotency_key, expires_at, created_at)
		VALUES (?, 'SC001', ?, 't-v3', 'send_reply', '{"text":"ok"}', 'digest-1', 'idem-1', ?, ?)
	`, appID, acctID, now+3600, now); err != nil {
		_ = rawDB.Close()
		t.Fatalf("insert v3 approval: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close v3 db: %v", err)
	}

	// 2. Re-open with storage.Open to run v4..v6 inside BeginImmediate.
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open upgrade v3->v6: %v", err)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("query version: %v", err)
	}
	if version != 13 {
		t.Fatalf("schema version = %d, want 13", version)
	}
	// Verify v13 per-thread reply configuration columns exist with expected defaults.
	var customPrompt, replyTone, replyLang, replyLen, groupPolicy string
	var quoteReply, takeoverCooldown int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT custom_prompt, reply_tone, reply_language, reply_length, quote_reply, group_reply_policy, takeover_cooldown_minutes
		FROM thread_policies WHERE account_id = ? AND thread_id = 't-1'
	`, acctID).Scan(&customPrompt, &replyTone, &replyLang, &replyLen, &quoteReply, &groupPolicy, &takeoverCooldown); err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("query thread_policies v13 columns: %v", err)
	}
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
	// Verify v12 CHECK constraint rejects invalid media_blobs kind and watermark ordering.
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
	var blockSeen, preserveRecalled, enterToSend int
	if err := db.SQL().QueryRowContext(ctx, `SELECT block_seen, preserve_recalled, enter_to_send FROM chat_settings WHERE id = 1`).Scan(&blockSeen, &preserveRecalled, &enterToSend); err != nil {
		t.Fatalf("query chat_settings defaults: %v", err)
	}
	if blockSeen != 0 || preserveRecalled != 1 || enterToSend != 1 {
		t.Fatalf("unexpected chat_settings defaults: block_seen=%d preserve_recalled=%d enter_to_send=%d", blockSeen, preserveRecalled, enterToSend)
	}
	var priorityBucket string
	if err := db.SQL().QueryRowContext(ctx, `SELECT priority_bucket FROM zalo_conversations WHERE account_id = ? AND thread_id = ?`, acctID, "t-v3").Scan(&priorityBucket); err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("query priority_bucket column: %v", err)
	}
	// Verify CHECK constraint on priority_bucket rejects invalid values.
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, priority_bucket, updated_at)
		VALUES (?, 't-v8-bad', 'user', 'invalid_bucket', ?)
	`, acctID, now); err == nil {
		t.Fatal("expected CHECK constraint error for invalid priority_bucket")
	}
	var perfIdxCount int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'index' AND name IN (
			'idx_messages_zalo_msg_id',
			'idx_messages_cli_msg_id',
			'idx_tasks_due_active',
			'idx_tasks_reminder',
			'idx_tasks_thread',
			'idx_approvals_status_thread',
			'idx_zalo_friend_requests_dir'
		)
	`).Scan(&perfIdxCount); err != nil {
		t.Fatalf("query v7 indexes: %v", err)
	}
	if perfIdxCount != 7 {
		t.Fatalf("v7 performance index count = %d, want 7", perfIdxCount)
	}

	// Existing message row preserved with v4 & v12 defaults.
	var deliveryStatus, realMsgID, recalledBy string
	var isRecalled, recalledAt, recallPreserved int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT delivery_status, real_msg_id, is_recalled, recalled_at, recalled_by, recall_preserved FROM messages WHERE id = ?
	`, msgID).Scan(&deliveryStatus, &realMsgID, &isRecalled, &recalledAt, &recalledBy, &recallPreserved); err != nil {
		t.Fatalf("query upgraded message: %v", err)
	}
	if deliveryStatus != "sent" || realMsgID != "" || isRecalled != 0 || recalledAt != 0 || recalledBy != "" || recallPreserved != 0 {
		t.Fatalf("unexpected upgraded message defaults: status=%q realMsgID=%q isRecalled=%d recalledAt=%d recalledBy=%q recallPreserved=%d",
			deliveryStatus, realMsgID, isRecalled, recalledAt, recalledBy, recallPreserved)
	}

	// Verify v12 media_blobs + message_media + pending_recalls + cascade delete.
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

	// Existing approval_queue row preserved & index recreated.
	var shortCode, actionType string
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT short_code, action_type FROM approval_queue WHERE id = ?
	`, appID).Scan(&shortCode, &actionType); err != nil {
		t.Fatalf("query preserved approval: %v", err)
	}
	if shortCode != "SC001" || actionType != "send_reply" {
		t.Fatalf("unexpected preserved approval: %q / %q", shortCode, actionType)
	}
	var idxCount int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_approvals_pending'
	`).Scan(&idxCount); err != nil || idxCount != 1 {
		t.Fatalf("expected idx_approvals_pending index, count=%d err=%v", idxCount, err)
	}

	// 3. Verify approval_queue accepts all 9 action types and rejects invalid ones.
	allActionTypes := []string{
		"send_reply", "quote_reply", "add_reaction",
		"create_task", "update_task", "create_reminder",
		"create_poll", "create_note", "send_link",
	}
	for i, at := range allActionTypes {
		id := uuid.NewV7().String()
		sc := "NEW-" + at
		idem := "idem-new-" + at + "-" + string(rune('a'+i))
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO approval_queue (id, short_code, account_id, thread_id, action_type, canonical_payload_json, action_digest, idempotency_key, expires_at, created_at)
			VALUES (?, ?, ?, 't-v3', ?, '{}', 'dig', ?, ?, ?)
		`, id, sc, acctID, at, idem, now+3600, now); err != nil {
			t.Fatalf("approval_queue rejected valid action_type %q: %v", at, err)
		}
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO approval_queue (id, short_code, account_id, thread_id, action_type, canonical_payload_json, action_digest, idempotency_key, expires_at, created_at)
		VALUES (?, 'BAD-1', ?, 't-v3', 'unknown_action', '{}', 'dig', 'idem-bad', ?, ?)
	`, uuid.NewV7().String(), acctID, now+3600, now); err == nil {
		t.Fatal("expected CHECK constraint failure for unknown_action")
	}

	// 4. Populate all new v4-v6 tables and verify zero binary/PIN columns and ON DELETE CASCADE.
	stmts := []string{
		`INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, updated_at) VALUES (?, 't1', 'user', 'Minh', ?)`,
		`INSERT INTO zalo_labels (account_id, label_id, text, updated_at) VALUES (?, 'lbl-1', 'VIP', ?)`,
		`INSERT INTO zalo_contacts (account_id, user_id, display_name, is_friend, updated_at) VALUES (?, 'u-1', 'Minh', 1, ?)`,
		`INSERT INTO zalo_friend_requests (account_id, user_id, direction, display_name, created_at, updated_at) VALUES (?, 'u-2', 'received', 'Lan', ` + "1" + `, ?)`,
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
			t.Fatalf("insert new table row (%s): %v", s, err)
		}
	}

	newTables := []string{
		"zalo_conversations", "zalo_labels", "zalo_contacts",
		"zalo_friend_requests", "zalo_groups", "zalo_group_members",
		"zalo_group_invites", "zalo_boards", "zalo_quick_messages",
		"zalo_bank_accounts", "zalo_account_state",
	}
	for _, tbl := range newTables {
		assertNoForbiddenColumns(ctx, t, db, tbl)
	}

	// Delete parent account -> all child rows must cascade delete.
	if _, err := db.SQL().ExecContext(ctx, `DELETE FROM zalo_accounts WHERE id = ?`, acctID); err != nil {
		t.Fatalf("delete zalo_account: %v", err)
	}
	for _, tbl := range append(newTables, "messages", "approval_queue", "message_media") {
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

func TestMigrationV9PurgesLegacyControlMessagesAndRepairsPreviews(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "v8-to-v9.sqlite")

	rawDB, err := driver.Open(buildDSN(dbPath), func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		t.Fatalf("driver.Open raw: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		PRAGMA foreign_keys = ON;
		CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);
	`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("create schema_migrations: %v", err)
	}
	now := time.Now().Unix()
	for _, m := range migrations {
		if m.version > 8 {
			continue
		}
		if _, err := rawDB.ExecContext(ctx, m.sql); err != nil {
			t.Fatalf("apply v%d: %v", m.version, err)
		}
		if _, err := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, m.version, now); err != nil {
			t.Fatalf("record v%d: %v", m.version, err)
		}
	}

	const prodDelete = `[{"type":1,"uidFrom":2058717719056980795,"uidTo":7554929055311308145,"clientDelMsgId":1797836404366,"globalDelMsgId":8622203184302}]`
	const humanArray = `[{"id":1,"name":"report"}]`

	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-1', 'Work', 'imei-1', 'ua', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_id, last_msg_preview, last_msg_at, updated_at)
		VALUES ('acct-1', 't-1', 'user', 'Alice', 'zm-del', ?, 1700000003000, ?)
	`, prodDelete, now); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, msg_type, content_text, sent_at, created_at)
		VALUES
			('m-real', 'acct-1', 't-1', 'zm-real', 'u-1', 'webchat', 'Chào anh', 1700000001000, ?),
			('m-json', 'acct-1', 't-1', 'zm-json', 'u-1', 'webchat', ?, 1700000002000, ?),
			('m-del', 'acct-1', 't-1', 'zm-del', 'u-1', 'chat.delete', ?, 1700000003000, ?),
			('m-del-text', 'acct-1', 't-1', 'zm-del2', 'u-1', 'text', ?, 1700000004000, ?),
			('m-undo', 'acct-1', 't-1', 'zm-undo', 'u-1', 'webchat', '{"deleteMsg":0,"globalMsgId":"111","cliMsgId":"222"}', 1700000005000, ?),
			('m-react', 'acct-1', 't-1', 'zm-react', 'u-1', 'webchat', '{"rMsg":[{"gMsgID":"111","cMsgID":"222"}],"rIcon":"/-heart","rType":5}', 1700000006000, ?)
	`, now, humanArray, now, prodDelete, now, prodDelete, now, now, now); err != nil {
		t.Fatalf("seed messages: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO message_fts (msg_id, account_id, thread_id, content_text, media_extract)
		VALUES ('m-real', 'acct-1', 't-1', 'Chào anh', ''), ('m-del', 'acct-1', 't-1', ?, '')
	`, prodDelete); err != nil {
		t.Fatalf("seed fts: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close v8 db: %v", err)
	}

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open v8->v9: %v", err)
	}
	defer func() { _ = db.Close() }()

	var msgCount int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id = 'acct-1'`).Scan(&msgCount); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if msgCount != 2 {
		t.Fatalf("remaining messages = %d, want 2 (real text + human JSON array)", msgCount)
	}

	var ftsDelCount int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM message_fts WHERE msg_id = 'm-del'`).Scan(&ftsDelCount); err != nil {
		t.Fatalf("count deleted fts: %v", err)
	}
	if ftsDelCount != 0 {
		t.Fatalf("expected polluted FTS entry removed, got %d", ftsDelCount)
	}

	var preview, lastID string
	if err := db.SQL().QueryRowContext(ctx, `SELECT last_msg_preview, last_msg_id FROM zalo_conversations WHERE account_id = 'acct-1' AND thread_id = 't-1'`).Scan(&preview, &lastID); err != nil {
		t.Fatalf("query repaired preview: %v", err)
	}
	if preview != humanArray || lastID != "zm-json" {
		t.Fatalf("repaired preview = (%q, %q), want (%q, %q)", preview, lastID, humanArray, "zm-json")
	}
}
