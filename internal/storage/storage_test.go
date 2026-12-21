package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"uuid"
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
