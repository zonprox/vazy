package storage

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
)

// SQLExecer is satisfied by both *sql.DB and *sql.Tx.
type SQLExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// InsertMessageFTS inserts a document into message_fts and records its exact fts_rowid
// in message_fts_index so subsequent updates and deletes use O(log N) rowid seeks instead
// of full FTS5 table scans.
func InsertMessageFTS(ctx context.Context, qe SQLExecer, msgID, accountID, threadID, contentText, mediaExtract string) error {
	if qe == nil || strings.TrimSpace(msgID) == "" {
		return nil
	}
	res, err := qe.ExecContext(ctx, `
		INSERT INTO message_fts (msg_id, account_id, thread_id, content_text, media_extract)
		VALUES (?, ?, ?, ?, ?)
	`, msgID, accountID, threadID, contentText, mediaExtract)
	if err != nil {
		return err
	}
	ftsRowID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if ftsRowID <= 0 {
		return nil
	}
	_, err = qe.ExecContext(ctx, `
		INSERT INTO message_fts_index (fts_rowid, msg_id)
		VALUES (?, ?)
		ON CONFLICT(msg_id) DO UPDATE SET fts_rowid = excluded.fts_rowid
	`, ftsRowID, msgID)
	return err
}

// EnsureMessageFTS inserts into message_fts + message_fts_index only if msgID is not yet indexed.
func EnsureMessageFTS(ctx context.Context, qe SQLExecer, msgID, accountID, threadID, contentText, mediaExtract string) error {
	if qe == nil || strings.TrimSpace(msgID) == "" {
		return nil
	}
	var rowID int64
	err := qe.QueryRowContext(ctx, `SELECT fts_rowid FROM message_fts_index WHERE msg_id = ?`, msgID).Scan(&rowID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return InsertMessageFTS(ctx, qe, msgID, accountID, threadID, contentText, mediaExtract)
}

// UpdateMessageFTSMediaExtract updates media_extract via O(log N) rowid seek when indexed,
// or inserts a fresh FTS entry when absent.
func UpdateMessageFTSMediaExtract(ctx context.Context, qe SQLExecer, msgID, accountID, threadID, contentText, mediaExtract string) error {
	if qe == nil || strings.TrimSpace(msgID) == "" {
		return nil
	}
	var rowID int64
	err := qe.QueryRowContext(ctx, `SELECT fts_rowid FROM message_fts_index WHERE msg_id = ?`, msgID).Scan(&rowID)
	if err == nil && rowID > 0 {
		res, uErr := qe.ExecContext(ctx, `UPDATE message_fts SET media_extract = ? WHERE rowid = ?`, mediaExtract, rowID)
		if uErr != nil {
			return uErr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return InsertMessageFTS(ctx, qe, msgID, accountID, threadID, contentText, mediaExtract)
}

// DeleteMessageFTS deletes a single message's FTS entry via O(log N) rowid lookup in message_fts_index.
func DeleteMessageFTS(ctx context.Context, qe SQLExecer, msgID string) error {
	if qe == nil || strings.TrimSpace(msgID) == "" {
		return nil
	}
	var rowID int64
	err := qe.QueryRowContext(ctx, `SELECT fts_rowid FROM message_fts_index WHERE msg_id = ?`, msgID).Scan(&rowID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := qe.ExecContext(ctx, `DELETE FROM message_fts WHERE rowid = ?`, rowID); err != nil {
		return err
	}
	_, err = qe.ExecContext(ctx, `DELETE FROM message_fts_index WHERE msg_id = ?`, msgID)
	return err
}

// DeleteMessageFTSBatch deletes a batch of messages from message_fts via O(log N) rowid lookups
// in message_fts_index.
func DeleteMessageFTSBatch(ctx context.Context, qe SQLExecer, ids []string) error {
	if qe == nil || len(ids) == 0 {
		return nil
	}
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("marshal fts delete ids: %w", err)
	}
	idsArg := string(idsJSON)
	if _, err := qe.ExecContext(ctx, `
		DELETE FROM message_fts
		WHERE rowid IN (SELECT fts_rowid FROM message_fts_index WHERE msg_id IN (SELECT value FROM json_each(?)))
	`, idsArg); err != nil {
		return fmt.Errorf("delete message_fts by rowid: %w", err)
	}
	if _, err := qe.ExecContext(ctx, `
		DELETE FROM message_fts_index WHERE msg_id IN (SELECT value FROM json_each(?))
	`, idsArg); err != nil {
		return fmt.Errorf("delete message_fts_index: %w", err)
	}
	return nil
}

func insertInboxMessageFTSRow(ctx context.Context, qe SQLExecer, msgID, accountID, threadID, searchDoc string) error {
	res, err := qe.ExecContext(ctx, `
		INSERT INTO inbox_message_fts (search_text)
		VALUES (?)
	`, searchDoc)
	if err != nil {
		return err
	}
	ftsRowID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if ftsRowID <= 0 {
		return nil
	}
	_, err = qe.ExecContext(ctx, `
		INSERT INTO inbox_message_fts_index (fts_rowid, msg_id, account_id, thread_id)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(msg_id) DO UPDATE SET
			fts_rowid = excluded.fts_rowid,
			account_id = excluded.account_id,
			thread_id = excluded.thread_id
	`, ftsRowID, msgID, accountID, threadID)
	return err
}

// InsertInboxMessageFTS inserts a normalized search document into inbox_message_fts
// and records its fts_rowid in inbox_message_fts_index. It is a no-op when searchDoc
// is empty and replaces any existing index entry cleanly to avoid orphaned FTS5 rows.
func InsertInboxMessageFTS(ctx context.Context, qe SQLExecer, msgID, accountID, threadID, searchDoc string) error {
	if qe == nil || strings.TrimSpace(msgID) == "" || strings.TrimSpace(searchDoc) == "" {
		return nil
	}
	if err := DeleteInboxMessageFTS(ctx, qe, msgID); err != nil {
		return err
	}
	return insertInboxMessageFTSRow(ctx, qe, msgID, accountID, threadID, searchDoc)
}

// EnsureInboxMessageFTS inserts into inbox_message_fts + inbox_message_fts_index
// only if msgID is not yet indexed and searchDoc is non-empty.
func EnsureInboxMessageFTS(ctx context.Context, qe SQLExecer, msgID, accountID, threadID, searchDoc string) error {
	if qe == nil || strings.TrimSpace(msgID) == "" || strings.TrimSpace(searchDoc) == "" {
		return nil
	}
	var rowID int64
	err := qe.QueryRowContext(ctx, `SELECT fts_rowid FROM inbox_message_fts_index WHERE msg_id = ?`, msgID).Scan(&rowID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return insertInboxMessageFTSRow(ctx, qe, msgID, accountID, threadID, searchDoc)
}

// UpdateInboxMessageFTS deletes any prior contentless_delete=1 FTS entry for msgID
// and inserts the updated searchDoc when non-empty.
func UpdateInboxMessageFTS(ctx context.Context, qe SQLExecer, msgID, accountID, threadID, searchDoc string) error {
	if qe == nil || strings.TrimSpace(msgID) == "" {
		return nil
	}
	if err := DeleteInboxMessageFTS(ctx, qe, msgID); err != nil {
		return err
	}
	if strings.TrimSpace(searchDoc) == "" {
		return nil
	}
	return insertInboxMessageFTSRow(ctx, qe, msgID, accountID, threadID, searchDoc)
}

// DeleteInboxMessageFTS removes a single message's entry from inbox_message_fts and
// inbox_message_fts_index via O(log N) rowid seek.
func DeleteInboxMessageFTS(ctx context.Context, qe SQLExecer, msgID string) error {
	if qe == nil || strings.TrimSpace(msgID) == "" {
		return nil
	}
	var rowID int64
	err := qe.QueryRowContext(ctx, `SELECT fts_rowid FROM inbox_message_fts_index WHERE msg_id = ?`, msgID).Scan(&rowID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if rowID > 0 {
		if _, err := qe.ExecContext(ctx, `DELETE FROM inbox_message_fts WHERE rowid = ?`, rowID); err != nil {
			return err
		}
	}
	_, err = qe.ExecContext(ctx, `DELETE FROM inbox_message_fts_index WHERE msg_id = ?`, msgID)
	return err
}

// DeleteInboxMessageFTSBatch removes a batch of messages from inbox_message_fts and
// inbox_message_fts_index.
func DeleteInboxMessageFTSBatch(ctx context.Context, qe SQLExecer, ids []string) error {
	if qe == nil || len(ids) == 0 {
		return nil
	}
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("marshal inbox fts delete ids: %w", err)
	}
	idsArg := string(idsJSON)
	if _, err := qe.ExecContext(ctx, `
		DELETE FROM inbox_message_fts
		WHERE rowid IN (SELECT fts_rowid FROM inbox_message_fts_index WHERE msg_id IN (SELECT value FROM json_each(?)))
	`, idsArg); err != nil {
		return fmt.Errorf("delete inbox_message_fts by rowid: %w", err)
	}
	if _, err := qe.ExecContext(ctx, `
		DELETE FROM inbox_message_fts_index WHERE msg_id IN (SELECT value FROM json_each(?))
	`, idsArg); err != nil {
		return fmt.Errorf("delete inbox_message_fts_index: %w", err)
	}
	return nil
}

// DeleteInboxMessageFTSByThread removes all indexed messages belonging to (accountID, threadID).
func DeleteInboxMessageFTSByThread(ctx context.Context, qe SQLExecer, accountID, threadID string) error {
	if qe == nil || strings.TrimSpace(accountID) == "" || strings.TrimSpace(threadID) == "" {
		return nil
	}
	if _, err := qe.ExecContext(ctx, `
		DELETE FROM inbox_message_fts
		WHERE rowid IN (
			SELECT fts_rowid FROM inbox_message_fts_index WHERE account_id = ? AND thread_id = ?
		)
	`, accountID, threadID); err != nil {
		return fmt.Errorf("delete inbox_message_fts by thread: %w", err)
	}
	if _, err := qe.ExecContext(ctx, `
		DELETE FROM inbox_message_fts_index WHERE account_id = ? AND thread_id = ?
	`, accountID, threadID); err != nil {
		return fmt.Errorf("delete inbox_message_fts_index by thread: %w", err)
	}
	return nil
}

// DeleteInboxMessageFTSByAccount removes all indexed messages belonging to accountID.
func DeleteInboxMessageFTSByAccount(ctx context.Context, qe SQLExecer, accountID string) error {
	if qe == nil || strings.TrimSpace(accountID) == "" {
		return nil
	}
	if _, err := qe.ExecContext(ctx, `
		DELETE FROM inbox_message_fts
		WHERE rowid IN (
			SELECT fts_rowid FROM inbox_message_fts_index WHERE account_id = ?
		)
	`, accountID); err != nil {
		return fmt.Errorf("delete inbox_message_fts by account: %w", err)
	}
	if _, err := qe.ExecContext(ctx, `
		DELETE FROM inbox_message_fts_index WHERE account_id = ?
	`, accountID); err != nil {
		return fmt.Errorf("delete inbox_message_fts_index by account: %w", err)
	}
	return nil
}
