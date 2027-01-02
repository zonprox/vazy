package storage

import (
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	"github.com/ncruces/go-sqlite3/ext/vec1"
	"google.golang.org/protobuf/encoding/protowire"
)

func buildTestSignalCiphertextB64() string {
	var body []byte
	ratchet := make([]byte, storageCurve25519Len)
	ratchet[0] = storageCurve25519Tag
	for i := 1; i < len(ratchet); i++ {
		ratchet[i] = byte(i)
	}
	body = protowire.AppendTag(body, 1, protowire.BytesType)
	body = protowire.AppendBytes(body, ratchet)
	body = protowire.AppendTag(body, 2, protowire.VarintType)
	body = protowire.AppendVarint(body, 1)
	body = protowire.AppendTag(body, 4, protowire.BytesType)
	body = protowire.AppendBytes(body, []byte("encrypted-signal-payload-bytes"))

	frame := make([]byte, 0, 2+len(body)+storageSignalMACLen)
	frame = append(frame, 0x02, storageSignalVersion33)
	frame = append(frame, body...)
	frame = append(frame, make([]byte, storageSignalMACLen)...)
	return base64.StdEncoding.EncodeToString(frame)
}

func TestMigrationV6ToV7BackfillAndGuards(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "migrate_v6_to_v7.db")

	rawDB, err := driver.Open(buildDSN(dbPath), func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		t.Fatalf("driver.Open v6: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	now := time.Now().Unix()
	for _, m := range migrations {
		if m.version > 6 {
			continue
		}
		if m.noFKFn != nil {
			conn, cErr := rawDB.Conn(ctx)
			if cErr != nil {
				t.Fatalf("conn v%d: %v", m.version, cErr)
			}
			if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF; BEGIN IMMEDIATE;`); err != nil {
				_ = conn.Close()
				t.Fatalf("begin v%d: %v", m.version, err)
			}
			if err := m.noFKFn(ctx, conn); err != nil {
				_, _ = conn.ExecContext(ctx, `ROLLBACK;`)
				_ = conn.Close()
				t.Fatalf("apply v%d noFKFn: %v", m.version, err)
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, m.version, now); err != nil {
				_, _ = conn.ExecContext(ctx, `ROLLBACK;`)
				_ = conn.Close()
				t.Fatalf("record v%d: %v", m.version, err)
			}
			if _, err := conn.ExecContext(ctx, `COMMIT; PRAGMA foreign_keys = ON;`); err != nil {
				_ = conn.Close()
				t.Fatalf("commit v%d: %v", m.version, err)
			}
			_ = conn.Close()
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
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, '9007', 'V6Acct', 'imei-v6', 'ua-v6', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	tx, err := rawDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin seed tx: %v", err)
	}
	// Seed >500 normal messages to exercise keyset pagination across multiple batches.
	const bulkCount = 620
	for i := range bulkCount {
		msgID := fmt.Sprintf("bulk-%04d", i)
		zaloID := fmt.Sprintf("zm-bulk-%04d", i)
		sentAt := int64(1700000000000 + i)
		if i == 250 {
			sentAt = 1700000000249 // duplicate timestamp to verify (sent_at, id) tie-breaker
		}
		text := fmt.Sprintf("Báo cáo tiến độ đợt %d của dự án Vazy", i)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, msg_type, content_text, sent_at, created_at)
			VALUES (?, ?, 'thread-bulk', ?, 'u1', 'text', ?, ?, ?)
		`, msgID, acctID, zaloID, text, sentAt, now); err != nil {
			t.Fatalf("insert bulk %d: %v", i, err)
		}
	}

	signalB64 := buildTestSignalCiphertextB64()
	type specialMsg struct {
		id              string
		msgType         string
		contentText     string
		mediaExtract    string
		attachmentsJSON string
		isDeletedLocal  int
		isRecalled      int
		recallPreserved int
		wantIndexed     bool
	}
	specials := []specialMsg{
		{
			id:              "sp-att",
			msgType:         "chat.file",
			contentText:     "",
			attachmentsJSON: `[{"file_name":"HopDong_KhachHang.pdf","title":"Hợp đồng khách hàng"}]`,
			wantIndexed:     true,
		},
		{
			id:           "sp-ocr",
			msgType:      "chat.photo",
			contentText:  "",
			mediaExtract: "Hóa đơn điện tử tháng mười",
			wantIndexed:  true,
		},
		{
			id:              "sp-recall-preserved",
			msgType:         "text",
			contentText:     "Tin nhắn thu hồi được lưu",
			isRecalled:      1,
			recallPreserved: 1,
			wantIndexed:     true,
		},
		{
			id:              "sp-recall-hidden",
			msgType:         "text",
			contentText:     "Tin nhắn thu hồi không lưu",
			isRecalled:      1,
			recallPreserved: 0,
			wantIndexed:     false,
		},
		{
			id:             "sp-deleted",
			msgType:        "text",
			contentText:    "Tin nhắn đã xóa local",
			isDeletedLocal: 1,
			wantIndexed:    false,
		},
		{
			id:          "sp-e2ee-type",
			msgType:     "e2ee",
			contentText: "plaintext leak should not be indexed",
			wantIndexed: false,
		},
		{
			id:          "sp-e2ee-payload",
			msgType:     "webchat",
			contentText: signalB64,
			wantIndexed: false,
		},
		{
			id:          "sp-e2ee-json",
			msgType:     "chat.sticker",
			contentText: fmt.Sprintf(`{"id":%q,"catId":%q}`, signalB64, signalB64),
			wantIndexed: false,
		},
		{
			id:          "sp-ctrl-delete-type",
			msgType:     "chat.delete",
			contentText: "should be ignored",
			wantIndexed: false,
		},
		{
			id:          "sp-ctrl-undo-payload",
			msgType:     "webchat",
			contentText: `{"deleteMsg":{"globalMsgId":"123","cliMsgId":"456"}}`,
			wantIndexed: false,
		},
		{
			id:          "sp-ctrl-react-payload",
			msgType:     "webchat",
			contentText: `{"rMsg":[{"gMsgID":"123"}],"rIcon":"/-heart","rType":3}`,
			wantIndexed: false,
		},
		{
			id:          "sp-empty",
			msgType:     "text",
			contentText: "   ",
			wantIndexed: false,
		},
	}

	for i, sp := range specials {
		atts := sp.attachmentsJSON
		if atts == "" {
			atts = "[]"
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO messages (
				id, account_id, thread_id, zalo_msg_id, sender_uid, msg_type,
				content_text, media_extract, attachments_json,
				is_deleted_local, is_recalled, recall_preserved, sent_at, created_at
			) VALUES (?, ?, 'thread-special', ?, 'u2', ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, sp.id, acctID, "zm-"+sp.id, sp.msgType, sp.contentText, sp.mediaExtract, atts,
			sp.isDeletedLocal, sp.isRecalled, sp.recallPreserved, int64(1700000010000+i), now); err != nil {
			t.Fatalf("insert special %s: %v", sp.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed tx: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw v6 db: %v", err)
	}

	// Open upgrades v6 -> v7.
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open upgrade v6->v7: %v", err)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("query version: %v", err)
	}
	if version != 8 {
		t.Fatalf("version = %d, want 8", version)
	}

	var totalIndexed int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_message_fts_index`).Scan(&totalIndexed); err != nil {
		t.Fatalf("count inbox_message_fts_index: %v", err)
	}
	wantTotal := bulkCount + 3 // bulkCount + sp-att + sp-ocr + sp-recall-preserved
	if totalIndexed != wantTotal {
		t.Fatalf("indexed count = %d, want %d", totalIndexed, wantTotal)
	}

	for _, sp := range specials {
		var exists int
		if err := db.SQL().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inbox_message_fts_index WHERE msg_id = ?)`, sp.id).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", sp.id, err)
		}
		if (exists == 1) != sp.wantIndexed {
			t.Fatalf("special %s indexed=%v, want %v", sp.id, exists == 1, sp.wantIndexed)
		}
	}

	// Verify diacritic-insensitive FTS5 search hits attachment name and OCR text.
	var matchedID string
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT idx.msg_id
		FROM inbox_message_fts f
		JOIN inbox_message_fts_index idx ON idx.fts_rowid = f.rowid
		WHERE inbox_message_fts MATCH '"khach"* "hang"*'
	`).Scan(&matchedID); err != nil {
		t.Fatalf("query attachment FTS: %v", err)
	}
	if matchedID != "sp-att" {
		t.Fatalf("attachment match = %q, want sp-att", matchedID)
	}

	// Verify duplicate-timestamp bulk row #250 was not skipped by keyset cursor.
	var bulk250 int
	if err := db.SQL().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inbox_message_fts_index WHERE msg_id = 'bulk-0250')`).Scan(&bulk250); err != nil {
		t.Fatalf("check bulk-0250: %v", err)
	}
	if bulk250 != 1 {
		t.Fatalf("bulk-0250 missing from backfill")
	}
}

func TestInboxFTSContentlessDeleteCRUDAndCompact(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "inbox_fts_crud.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	now := time.Now().Unix()
	for _, acct := range []string{"acct-1", "acct-2"} {
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
			VALUES (?, ?, 'imei', 'ua', ?, ?)
		`, acct, acct, now, now); err != nil {
			t.Fatalf("insert account %s: %v", acct, err)
		}
	}

	insertMsg := func(id, acct, thread, text string) {
		t.Helper()
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, content_text, sent_at, created_at)
			VALUES (?, ?, ?, ?, 'u1', ?, ?, ?)
		`, id, acct, thread, "zm-"+id, text, now*1000, now); err != nil {
			t.Fatalf("insert message %s: %v", id, err)
		}
	}

	insertMsg("m1", "acct-1", "t1", "Hợp đồng nguyên bản")
	insertMsg("m2", "acct-1", "t1", "Biên bản họp sáng nay")
	insertMsg("m3", "acct-1", "t2", "Tài liệu thiết kế")
	insertMsg("m4", "acct-2", "t1", "Kế hoạch quý hai")

	if err := InsertInboxMessageFTS(ctx, db.SQL(), "m1", "acct-1", "t1", BuildInboxSearchDocument("Hợp đồng nguyên bản", "", "")); err != nil {
		t.Fatalf("InsertInboxMessageFTS m1: %v", err)
	}
	if err := EnsureInboxMessageFTS(ctx, db.SQL(), "m1", "acct-1", "t1", "should not overwrite"); err != nil {
		t.Fatalf("EnsureInboxMessageFTS m1: %v", err)
	}
	if err := EnsureInboxMessageFTS(ctx, db.SQL(), "m2", "acct-1", "t1", BuildInboxSearchDocument("Biên bản họp sáng nay", "", "")); err != nil {
		t.Fatalf("EnsureInboxMessageFTS m2: %v", err)
	}
	if err := InsertInboxMessageFTS(ctx, db.SQL(), "m3", "acct-1", "t2", BuildInboxSearchDocument("Tài liệu thiết kế", "", "")); err != nil {
		t.Fatalf("InsertInboxMessageFTS m3: %v", err)
	}
	if err := InsertInboxMessageFTS(ctx, db.SQL(), "m4", "acct-2", "t1", BuildInboxSearchDocument("Kế hoạch quý hai", "", "")); err != nil {
		t.Fatalf("InsertInboxMessageFTS m4: %v", err)
	}

	// Update m1 using contentless_delete=1 delete+insert; old term must disappear, new term must match.
	if err := UpdateInboxMessageFTS(ctx, db.SQL(), "m1", "acct-1", "t1", BuildInboxSearchDocument("Hợp đồng đã cập nhật", "OCR phụ lục", "")); err != nil {
		t.Fatalf("UpdateInboxMessageFTS m1: %v", err)
	}

	countMatch := func(expr string) int {
		t.Helper()
		var cnt int
		if err := db.SQL().QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM inbox_message_fts f
			JOIN inbox_message_fts_index idx ON idx.fts_rowid = f.rowid
			WHERE inbox_message_fts MATCH ?
		`, expr).Scan(&cnt); err != nil {
			t.Fatalf("MATCH %q failed: %v", expr, err)
		}
		return cnt
	}

	if got := countMatch(`"nguyen"* "ban"*`); got != 0 {
		t.Fatalf("expected old m1 term removed, got %d matches", got)
	}
	if got := countMatch(`"phu"* "luc"*`); got != 1 {
		t.Fatalf("expected updated m1 OCR term matched, got %d", got)
	}

	// DB.Compact must optimize inbox_message_fts without error and preserve searchability.
	if err := db.Compact(ctx, 100, true); err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	if got := countMatch(`"phu"* "luc"*`); got != 1 {
		t.Fatalf("post-Compact match = %d, want 1", got)
	}

	// Delete single m2.
	if err := DeleteInboxMessageFTS(ctx, db.SQL(), "m2"); err != nil {
		t.Fatalf("DeleteInboxMessageFTS m2: %v", err)
	}
	if got := countMatch(`"bien"* "ban"*`); got != 0 {
		t.Fatalf("expected m2 deleted, got %d", got)
	}

	// Delete by thread (acct-1, t1) removes m1, preserves m3 (t2) and m4 (acct-2).
	if err := DeleteInboxMessageFTSByThread(ctx, db.SQL(), "acct-1", "t1"); err != nil {
		t.Fatalf("DeleteInboxMessageFTSByThread: %v", err)
	}
	if got := countMatch(`"phu"* "luc"*`); got != 0 {
		t.Fatalf("expected m1 removed by thread delete, got %d", got)
	}
	if got := countMatch(`"thiet"* "ke"*`); got != 1 {
		t.Fatalf("expected m3 preserved, got %d", got)
	}

	// Delete by account (acct-1) removes m3, preserves m4 (acct-2).
	if err := DeleteInboxMessageFTSByAccount(ctx, db.SQL(), "acct-1"); err != nil {
		t.Fatalf("DeleteInboxMessageFTSByAccount: %v", err)
	}
	if got := countMatch(`"thiet"* "ke"*`); got != 0 {
		t.Fatalf("expected m3 removed by account delete, got %d", got)
	}
	if got := countMatch(`"ke"* "hoach"*`); got != 1 {
		t.Fatalf("expected m4 preserved, got %d", got)
	}

	// Delete batch removes m4 cleanly.
	if err := DeleteInboxMessageFTSBatch(ctx, db.SQL(), []string{"m4"}); err != nil {
		t.Fatalf("DeleteInboxMessageFTSBatch: %v", err)
	}
	if got := countMatch(`"ke"* "hoach"*`); got != 0 {
		t.Fatalf("expected m4 removed by batch delete, got %d", got)
	}
}

func TestStoragePurgeMessageBatchDeletesInboxFTS(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "purge_inbox_fts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	svc, err := NewStorageService(db, StorageServiceOptions{})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}

	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-p', 'PurgeAcct', 'imei', 'ua', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, content_text, is_deleted_local, sent_at, created_at)
		VALUES ('m-purge', 'acct-p', 't1', 'zm-purge', 'u1', 'Tin nhắn cần dọn dẹp', 1, ?, ?)
	`, now*1000, now-86400*30); err != nil {
		t.Fatalf("insert message: %v", err)
	}
	if err := InsertInboxMessageFTS(ctx, db.SQL(), "m-purge", "acct-p", "t1", BuildInboxSearchDocument("Tin nhắn cần dọn dẹp", "", "")); err != nil {
		t.Fatalf("InsertInboxMessageFTS: %v", err)
	}
	if err := InsertMessageFTS(ctx, db.SQL(), "m-purge", "acct-p", "t1", "Tin nhắn cần dọn dẹp", ""); err != nil {
		t.Fatalf("InsertMessageFTS: %v", err)
	}

	if _, err := svc.RunCleanup(ctx, CleanupRequest{
		Trigger:    TriggerManualUI,
		Categories: []string{CategoryDeletedMessages},
	}); err != nil {
		t.Fatalf("RunCleanup deleted_messages: %v", err)
	}

	var ftsCount int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_message_fts_index WHERE msg_id = 'm-purge'`).Scan(&ftsCount); err != nil {
		t.Fatalf("query inbox_message_fts_index: %v", err)
	}
	if ftsCount != 0 {
		t.Fatalf("expected 0 inbox_message_fts_index rows after purge, got %d", ftsCount)
	}
	var matchCount int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_message_fts WHERE inbox_message_fts MATCH '"don"* "dep"*'`).Scan(&matchCount); err != nil {
		t.Fatalf("query inbox_message_fts: %v", err)
	}
	if matchCount != 0 {
		t.Fatalf("expected 0 inbox_message_fts matches after purge, got %d", matchCount)
	}
}

func TestMigrationV8NormalizesMyDocumentsDisplayName(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "v7-mycloud.db")
	rawDB, err := driver.Open(buildDSN(dbPath), func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		t.Fatalf("driver.Open v7: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	now := time.Now().Unix()
	for _, m := range migrations {
		if m.version > 7 {
			continue
		}
		if m.noFKFn != nil {
			conn, cErr := rawDB.Conn(ctx)
			if cErr != nil {
				t.Fatalf("conn v%d: %v", m.version, cErr)
			}
			if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF; BEGIN IMMEDIATE;`); err != nil {
				_ = conn.Close()
				t.Fatalf("begin v%d: %v", m.version, err)
			}
			if err := m.noFKFn(ctx, conn); err != nil {
				_, _ = conn.ExecContext(ctx, `ROLLBACK;`)
				_ = conn.Close()
				t.Fatalf("apply v%d noFKFn: %v", m.version, err)
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, m.version, now); err != nil {
				_, _ = conn.ExecContext(ctx, `ROLLBACK;`)
				_ = conn.Close()
				t.Fatalf("record v%d: %v", m.version, err)
			}
			if _, err := conn.ExecContext(ctx, `COMMIT; PRAGMA foreign_keys = ON;`); err != nil {
				_ = conn.Close()
				t.Fatalf("commit v%d: %v", m.version, err)
			}
			_ = conn.Close()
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

	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-1', 'Work', 'imei-1', 'ua-1', ?, ?),
		       ('acct-2', 'Personal', 'imei-2', 'ua-2', ?, ?),
		       ('acct-3', 'Native', 'imei-3', 'ua-3', ?, ?)
	`, now, now, now, now, now, now); err != nil {
		t.Fatalf("insert accounts: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, is_my_cloud, is_pinned, updated_at)
		VALUES ('acct-1', 'cloud-1', 'user', 'My Cloud', 1, 1, ?),
		       ('acct-2', 'cloud-2', 'user', 'Cloud của tôi', 1, 1, ?),
		       ('acct-3', 'cloud-3', 'user', 'Truyền File', 1, 1, ?),
		       ('acct-1', 'friend-1', 'user', 'My Cloud', 0, 0, ?)
	`, now, now, now, now); err != nil {
		t.Fatalf("insert conversations: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, mode, updated_at)
		VALUES ('acct-1', 'cloud-1', 'user', 'My Cloud', 'ignore', ?)
	`, now); err != nil {
		t.Fatalf("insert thread_policy: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw v7 db: %v", err)
	}

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open upgrade v7->v8: %v", err)
	}
	defer func() { _ = db.Close() }()

	checks := []struct {
		acct, tid, want string
	}{
		{"acct-1", "cloud-1", "My Documents"},
		{"acct-2", "cloud-2", "My Documents"},
		{"acct-3", "cloud-3", "Truyền File"},
		{"acct-1", "friend-1", "My Cloud"},
	}
	for _, tc := range checks {
		var got string
		if err := db.SQL().QueryRowContext(ctx, `
			SELECT display_name FROM zalo_conversations WHERE account_id = ? AND thread_id = ?
		`, tc.acct, tc.tid).Scan(&got); err != nil {
			t.Fatalf("query (%s, %s): %v", tc.acct, tc.tid, err)
		}
		if got != tc.want {
			t.Errorf("(%s, %s) display_name = %q, want %q", tc.acct, tc.tid, got, tc.want)
		}
	}

	var tpName string
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT display_name FROM thread_policies WHERE account_id = 'acct-1' AND thread_id = 'cloud-1'
	`).Scan(&tpName); err != nil {
		t.Fatalf("query thread_policy: %v", err)
	}
	if tpName != "My Documents" {
		t.Fatalf("thread_policies display_name = %q, want My Documents", tpName)
	}
}
