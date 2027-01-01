// Package approval implements the account-bound SHA-256 action_digest Approval Queue,
// atomic single-execution consumption via SQLite BEGIN IMMEDIATE, short-code lookups
// for Official Zalo Bot commands, and owner style_memory capture on edited approvals.
package approval

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
)

const (
	ActionSendReply      = "send_reply"
	ActionQuoteReply     = "quote_reply"
	ActionAddReaction    = "add_reaction"
	ActionCreateTask     = "create_task"
	ActionUpdateTask     = "update_task"
	ActionCreateReminder = "create_reminder"
	ActionCreatePoll     = "create_poll"
	ActionCreateNote     = "create_note"
	ActionSendLink       = "send_link"

	threadTypeGroup   = "group"
	threadTypeUser    = "user"
	DefaultTTL        = 24 * time.Hour
	shortCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 32 chars
)

var (
	// ErrApprovalNotFound indicates the approval item or short code does not exist.
	ErrApprovalNotFound = errors.New("approval item not found")
	// ErrAlreadyResolved indicates the approval item was already approved, rejected, or expired.
	ErrAlreadyResolved = errors.New("approval item already resolved or expired")
	// ErrDigestMismatch indicates the stored action_digest failed integrity verification.
	ErrDigestMismatch = errors.New("approval action_digest integrity mismatch")
	// ErrInvalidApproval indicates invalid approval action_type or payload.
	ErrInvalidApproval = errors.New("invalid approval request")
)

var validActionTypes = []string{
	ActionSendReply,
	ActionQuoteReply,
	ActionAddReaction,
	ActionCreateTask,
	ActionUpdateTask,
	ActionCreateReminder,
	ActionCreatePoll,
	ActionCreateNote,
	ActionSendLink,
}

// Item models an approval_queue entry matching SPEC.md §9.1 ApprovalDTO.
type Item struct {
	ID                   string         `json:"id"`
	ShortCode            string         `json:"short_code"`
	AccountID            string         `json:"account_id"`
	AccountLabel         string         `json:"account_label"`
	ThreadID             string         `json:"thread_id"`
	ThreadName           string         `json:"thread_name"`
	ThreadAlias          string         `json:"thread_alias,omitempty"`
	ThreadOriginalName   string         `json:"thread_original_name,omitempty"`
	ActionType           string         `json:"action_type"`
	Payload              map[string]any `json:"payload"`
	CanonicalPayloadJSON string         `json:"-"`
	ActionDigest         string         `json:"-"`
	PolicyVersion        int            `json:"-"`
	Confidence           float64        `json:"confidence"`
	SourceQuote          string         `json:"source_quote"`
	Status               string         `json:"status"`
	ExpiresAt            int64          `json:"expires_at"`
	CreatedAt            int64          `json:"created_at"`
}

// EnqueueInput specifies parameters to queue a new pending approval action.
type EnqueueInput struct {
	AccountID      string
	ThreadID       string
	ActionType     string
	Payload        map[string]any
	PolicyVersion  int
	Confidence     float64
	SourceQuote    string
	TTL            time.Duration
	IdempotencyKey string
}

// EventListener receives notifications when approvals are created or resolved.
type EventListener func(ctx context.Context, eventType string, item Item)

// Queue manages pending approvals, immutable SHA-256 action_digest verification,
// atomic execution, and style_memory persistence.
type Queue struct {
	db        *storage.DB
	zaloMgr   zalo.AccountManager
	policyEng *policy.Engine
	taskSvc   *task.Service
	now       func() time.Time
	onEvent   EventListener
}

// NewQueue constructs an approval Queue.
func NewQueue(db *storage.DB, zaloMgr zalo.AccountManager, policyEng *policy.Engine, taskSvc *task.Service, nowFn func() time.Time) (*Queue, error) {
	if db == nil {
		return nil, errors.New("db must not be nil")
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Queue{
		db:        db,
		zaloMgr:   zaloMgr,
		policyEng: policyEng,
		taskSvc:   taskSvc,
		now:       nowFn,
	}, nil
}

// SetEventListener registers a callback for approval.created and approval.resolved events.
func (q *Queue) SetEventListener(fn EventListener) {
	q.onEvent = fn
}

// ComputeActionDigest computes the canonical SHA-256 hex digest binding an approval to its exact account,
// thread, action_type, canonical payload, policy version, and expiration timestamp.
func ComputeActionDigest(accountID, threadID, actionType, canonicalPayloadJSON string, policyVersion int, expiresAt int64) string {
	preimage := "v1|" + accountID + "|" + threadID + "|" + actionType + "|" + canonicalPayloadJSON + "|" + strconv.Itoa(policyVersion) + "|" + strconv.FormatInt(expiresAt, 10)
	sum := sha256.Sum256([]byte(preimage))
	return hex.EncodeToString(sum[:])
}

// CanonicalizePayload serializes payload deterministically per RFC 8785 (preserving integer formatting).
func CanonicalizePayload(payload map[string]any) (string, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	raw, err := json.Marshal(payload, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	val := jsontext.Value(raw)
	if err := val.Canonicalize(jsontext.CanonicalizeRawInts(false)); err != nil {
		return "", err
	}
	return string(val), nil
}

// Enqueue creates a pending approval item with a unique short_code and SHA-256 action_digest.
func (q *Queue) Enqueue(ctx context.Context, in EnqueueInput) (Item, error) {
	accountID := strings.TrimSpace(in.AccountID)
	threadID := strings.TrimSpace(in.ThreadID)
	actionType := strings.TrimSpace(in.ActionType)
	if accountID == "" || threadID == "" || !slices.Contains(validActionTypes, actionType) {
		return Item{}, fmt.Errorf("%w: invalid account_id, thread_id, or action_type", ErrInvalidApproval)
	}

	canonicalJSON, err := CanonicalizePayload(in.Payload)
	if err != nil {
		return Item{}, fmt.Errorf("canonicalize approval payload: %w", err)
	}

	policyVersion := in.PolicyVersion
	if policyVersion <= 0 {
		policyVersion = 1
	}
	ttl := in.TTL
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	now := q.now().UTC()
	nowUnix := now.Unix()
	expiresAt := now.Add(ttl).Unix()
	digest := ComputeActionDigest(accountID, threadID, actionType, canonicalJSON, policyVersion, expiresAt)

	idempotencyKey := strings.TrimSpace(in.IdempotencyKey)
	if idempotencyKey == "" {
		idempotencyKey = uuid.NewV7().String()
	}

	shortCode, err := q.allocateUniqueShortCode(ctx)
	if err != nil {
		return Item{}, fmt.Errorf("allocate short_code: %w", err)
	}

	id := uuid.NewV7().String()
	if _, err := q.db.SQL().ExecContext(ctx, `
		INSERT INTO approval_queue (
			id, short_code, account_id, thread_id, action_type,
			canonical_payload_json, action_digest, policy_version,
			confidence, source_quote, status, idempotency_key,
			resolved_by, expires_at, created_at, resolved_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, '', ?, ?, 0)
	`,
		id, shortCode, accountID, threadID, actionType,
		canonicalJSON, digest, policyVersion,
		in.Confidence, strings.TrimSpace(in.SourceQuote), idempotencyKey,
		expiresAt, nowUnix,
	); err != nil {
		return Item{}, fmt.Errorf("insert approval_queue: %w", err)
	}
	q.db.MarkDirty()

	item, err := q.Get(ctx, id)
	if err != nil {
		return Item{}, err
	}
	if q.onEvent != nil {
		q.onEvent(ctx, "approval.created", item)
	}
	return item, nil
}

const approvalSelectFrom = `
	SELECT aq.id, aq.short_code, aq.account_id, COALESCE(a.label, ''), aq.thread_id,
	       COALESCE(
	           NULLIF(NULLIF(TRIM(zc.alias), ''), aq.thread_id),
	           NULLIF(NULLIF(TRIM(zg.name), ''), aq.thread_id),
	           NULLIF(NULLIF(TRIM(zcv.display_name), ''), aq.thread_id),
	           NULLIF(NULLIF(TRIM(tp.display_name), ''), aq.thread_id),
	           NULLIF(NULLIF(TRIM(zc.display_name), ''), aq.thread_id),
	           NULLIF(NULLIF(TRIM(zc.zalo_name), ''), aq.thread_id),
	           aq.thread_id
	       ),
	       CASE WHEN zg.group_id IS NULL THEN COALESCE(NULLIF(NULLIF(TRIM(zc.alias), ''), aq.thread_id), '') ELSE '' END,
	       CASE WHEN zg.group_id IS NULL THEN COALESCE(NULLIF(NULLIF(TRIM(zc.zalo_name), ''), aq.thread_id), '') ELSE '' END,
	       aq.action_type, aq.canonical_payload_json,
	       aq.action_digest, aq.policy_version, aq.confidence, aq.source_quote,
	       aq.status, aq.expires_at, aq.created_at
	FROM approval_queue aq
	LEFT JOIN zalo_accounts a ON a.id = aq.account_id
	LEFT JOIN zalo_groups zg ON zg.account_id = aq.account_id AND zg.group_id = aq.thread_id
	LEFT JOIN thread_policies tp ON tp.account_id = aq.account_id AND tp.thread_id = aq.thread_id
	LEFT JOIN zalo_conversations zcv ON zcv.account_id = aq.account_id AND zcv.thread_id = aq.thread_id
	LEFT JOIN zalo_contacts zc ON zc.account_id = aq.account_id AND zc.user_id = aq.thread_id AND zg.group_id IS NULL AND COALESCE(NULLIF(zcv.thread_type, ''), NULLIF(tp.thread_type, ''), 'user') = 'user'
`

// List returns approval items filtered by optional accountID and status (default "pending").
func (q *Queue) List(ctx context.Context, accountID, status string) ([]Item, error) {
	return q.ListFiltered(ctx, accountID, "", status)
}

// ListFiltered returns approval items filtered by optional accountID, threadID, and status in SQL.
func (q *Queue) ListFiltered(ctx context.Context, accountID, threadID, status string) ([]Item, error) {
	_, _ = q.ExpireStale(ctx)

	accountID = strings.TrimSpace(accountID)
	threadID = strings.TrimSpace(threadID)
	status = strings.TrimSpace(status)
	query := approvalSelectFrom + ` WHERE 1=1`
	var args []any
	if accountID != "" {
		query += ` AND aq.account_id = ?`
		args = append(args, accountID)
	}
	if threadID != "" {
		query += ` AND aq.thread_id = ?`
		args = append(args, threadID)
	}
	if status != "" && status != "all" {
		query += ` AND aq.status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY aq.created_at DESC LIMIT 200`

	rows, err := q.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list approval_queue: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Item, 0)
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Get loads one approval item by ID.
func (q *Queue) Get(ctx context.Context, id string) (Item, error) {
	row := q.db.SQL().QueryRowContext(ctx, approvalSelectFrom+` WHERE aq.id = ?`, strings.TrimSpace(id))
	item, err := scanItem(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, ErrApprovalNotFound
	}
	return item, err
}

// GetByShortCode loads an approval item by its short_code (case-insensitive), optionally scoped by accountID.
func (q *Queue) GetByShortCode(ctx context.Context, shortCode, accountID string) (Item, error) {
	code := strings.ToUpper(strings.TrimSpace(shortCode))
	if code == "" {
		return Item{}, ErrApprovalNotFound
	}
	query := approvalSelectFrom + ` WHERE aq.short_code = ?`
	args := []any{code}
	if strings.TrimSpace(accountID) != "" {
		query += ` AND aq.account_id = ?`
		args = append(args, strings.TrimSpace(accountID))
	}
	item, err := scanItem(q.db.SQL().QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, ErrApprovalNotFound
	}
	return item, err
}

// Approve atomically claims and executes an approval item inside SQLite BEGIN IMMEDIATE.
// Only one concurrent caller can win RowsAffected() == 1; losers fail with ErrAlreadyResolved.
// If editedText is non-empty, status is set to 'edited_approved' and saved to style_memory (created_by_owner = 1).
func (q *Queue) Approve(ctx context.Context, id, resolvedBy, editedText string) (Item, error) {
	return q.approveInternal(ctx, strings.TrimSpace(id), "", resolvedBy, editedText)
}

// ApproveByShortCode resolves an approval by its short_code (used by Official Zalo Bot /approve and /edit).
func (q *Queue) ApproveByShortCode(ctx context.Context, shortCode, boundAccountID, resolvedBy, editedText string) (Item, error) {
	item, err := q.GetByShortCode(ctx, shortCode, boundAccountID)
	if err != nil {
		return Item{}, err
	}
	return q.approveInternal(ctx, item.ID, boundAccountID, resolvedBy, editedText)
}

func (q *Queue) approveInternal(ctx context.Context, id, expectedAccountID, resolvedBy, editedText string) (Item, error) {
	if id == "" {
		return Item{}, ErrApprovalNotFound
	}
	nowUnix := q.now().UTC().Unix()
	trimmedEdit := strings.TrimSpace(editedText)

	tx, err := q.db.BeginImmediate(ctx)
	if err != nil {
		return Item{}, fmt.Errorf("begin approve tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		accountID     string
		threadID      string
		actionType    string
		canonJSON     string
		storedDigest  string
		policyVersion int
		status        string
		sourceQuote   string
		expiresAt     int64
	)
	err = tx.QueryRowContext(ctx, `
		SELECT account_id, thread_id, action_type, canonical_payload_json, action_digest,
		       policy_version, status, source_quote, expires_at
		FROM approval_queue
		WHERE id = ?
	`, id).Scan(&accountID, &threadID, &actionType, &canonJSON, &storedDigest, &policyVersion, &status, &sourceQuote, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, ErrApprovalNotFound
	}
	if err != nil {
		return Item{}, fmt.Errorf("load approval in tx: %w", err)
	}

	if expectedAccountID != "" && accountID != expectedAccountID {
		return Item{}, ErrApprovalNotFound
	}
	if status != "pending" {
		return Item{}, ErrAlreadyResolved
	}
	if expiresAt <= nowUnix {
		_, _ = tx.ExecContext(ctx, `UPDATE approval_queue SET status = 'expired', resolved_at = ? WHERE id = ? AND status = 'pending'`, nowUnix, id)
		_ = tx.Commit()
		q.db.MarkDirty()
		return Item{}, ErrAlreadyResolved
	}

	// Recompute immutable SHA-256 action_digest BEFORE claiming the row.
	expectedDigest := ComputeActionDigest(accountID, threadID, actionType, canonJSON, policyVersion, expiresAt)
	if storedDigest != expectedDigest {
		return Item{}, ErrDigestMismatch
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(canonJSON), &payload); err != nil {
		return Item{}, fmt.Errorf("decode approval payload: %w", err)
	}

	newStatus := "approved"
	newCanonJSON := canonJSON
	if trimmedEdit != "" {
		switch actionType {
		case ActionSendReply, ActionQuoteReply:
			payload["text"] = trimmedEdit
		case ActionCreatePoll:
			payload["question"] = trimmedEdit
		case ActionCreateNote, ActionCreateReminder, ActionSendLink:
			payload["title"] = trimmedEdit
		case ActionAddReaction, ActionCreateTask, ActionUpdateTask:
			return Item{}, fmt.Errorf("%w: action_type %q does not support edited_text", ErrInvalidApproval, actionType)
		default:
			return Item{}, fmt.Errorf("%w: unsupported action_type %q", ErrInvalidApproval, actionType)
		}
		newStatus = "edited_approved"
		updatedCanon, err := CanonicalizePayload(payload)
		if err != nil {
			return Item{}, fmt.Errorf("canonicalize edited payload: %w", err)
		}
		newCanonJSON = updatedCanon
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE approval_queue
		SET status = ?, canonical_payload_json = ?, resolved_by = ?, resolved_at = ?
		WHERE id = ? AND account_id = ? AND status = 'pending' AND action_digest = ? AND expires_at > ?
	`, newStatus, newCanonJSON, resolvedBy, nowUnix, id, accountID, expectedDigest, nowUnix)
	if err != nil {
		return Item{}, fmt.Errorf("claim approval row: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return Item{}, err
	}
	if affected != 1 {
		return Item{}, ErrAlreadyResolved
	}

	if newStatus == "edited_approved" && (actionType == ActionSendReply || actionType == ActionQuoteReply) {
		if err := q.insertStyleMemoryTx(ctx, tx, accountID, threadID, sourceQuote, trimmedEdit, nowUnix); err != nil {
			return Item{}, fmt.Errorf("record style_memory: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return Item{}, fmt.Errorf("commit approval claim: %w", err)
	}
	q.db.MarkDirty()

	// Execute side-effect ONLY AFTER atomic DB claim committed.
	if err := q.dispatchAction(ctx, accountID, threadID, actionType, payload); err != nil {
		failCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if _, upErr := q.db.SQL().ExecContext(failCtx, `UPDATE approval_queue SET status = 'failed' WHERE id = ?`, id); upErr != nil {
			slog.Warn("mark failed approval status failed", "approval_id", id, "error", upErr)
		}
		q.db.MarkDirty()
		if q.onEvent != nil {
			if failedItem, getErr := q.Get(failCtx, id); getErr == nil {
				q.onEvent(failCtx, "approval.resolved", failedItem)
			}
		}
		return Item{}, fmt.Errorf("execute approved action %s: %w", actionType, err)
	}

	updated, err := q.Get(ctx, id)
	if err != nil {
		return Item{}, err
	}
	if q.onEvent != nil {
		q.onEvent(ctx, "approval.resolved", updated)
	}
	return updated, nil
}

// Reject marks a pending approval as rejected.
func (q *Queue) Reject(ctx context.Context, id, resolvedBy string) (Item, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Item{}, ErrApprovalNotFound
	}
	nowUnix := q.now().UTC().Unix()

	tx, err := q.db.BeginImmediate(ctx)
	if err != nil {
		return Item{}, fmt.Errorf("begin reject tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE approval_queue
		SET status = 'rejected', resolved_by = ?, resolved_at = ?
		WHERE id = ? AND status = 'pending'
	`, resolvedBy, nowUnix, id)
	if err != nil {
		return Item{}, fmt.Errorf("reject approval: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		var exists int
		_ = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM approval_queue WHERE id = ?)`, id).Scan(&exists)
		if exists == 0 {
			return Item{}, ErrApprovalNotFound
		}
		return Item{}, ErrAlreadyResolved
	}
	if err := tx.Commit(); err != nil {
		return Item{}, err
	}
	q.db.MarkDirty()

	updated, err := q.Get(ctx, id)
	if err != nil {
		return Item{}, err
	}
	if q.onEvent != nil {
		q.onEvent(ctx, "approval.resolved", updated)
	}
	return updated, nil
}

// BulkFailure describes why a single item failed during a bulk approval operation.
type BulkFailure struct {
	ID    string `json:"id"`
	Code  string `json:"code"`
	Error string `json:"error"`
}

// BulkResult summarizes succeeded and failed IDs for bulk approval operations.
type BulkResult struct {
	Succeeded []string      `json:"succeeded"`
	Failed    []BulkFailure `json:"failed"`
}

// Delete permanently removes an approval item from approval_queue and notifies listeners.
func (q *Queue) Delete(ctx context.Context, id string) (Item, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Item{}, ErrApprovalNotFound
	}

	item, err := q.Get(ctx, id)
	if err != nil {
		return Item{}, err
	}

	tx, err := q.db.BeginImmediate(ctx)
	if err != nil {
		return Item{}, fmt.Errorf("begin delete approval tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `DELETE FROM approval_queue WHERE id = ?`, id)
	if err != nil {
		return Item{}, fmt.Errorf("delete approval: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Item{}, ErrApprovalNotFound
	}
	if err := tx.Commit(); err != nil {
		return Item{}, err
	}
	q.db.MarkDirty()

	item.Status = "deleted"
	if q.onEvent != nil {
		q.onEvent(ctx, "approval.resolved", item)
	}
	return item, nil
}

// BulkReject rejects multiple pending approval items, returning per-item results.
func (q *Queue) BulkReject(ctx context.Context, ids []string, resolvedBy string) BulkResult {
	cleanIDs := dedupeTrimIDs(ids)
	res := BulkResult{
		Succeeded: make([]string, 0, len(cleanIDs)),
		Failed:    make([]BulkFailure, 0),
	}
	for _, id := range cleanIDs {
		if _, err := q.Reject(ctx, id, resolvedBy); err != nil {
			res.Failed = append(res.Failed, BulkFailure{
				ID:    id,
				Code:  classifyApprovalError(err),
				Error: err.Error(),
			})
			continue
		}
		res.Succeeded = append(res.Succeeded, id)
	}
	return res
}

// BulkApprove approves multiple pending approval items using full digest verification per item.
func (q *Queue) BulkApprove(ctx context.Context, ids []string, resolvedBy string) BulkResult {
	cleanIDs := dedupeTrimIDs(ids)
	res := BulkResult{
		Succeeded: make([]string, 0, len(cleanIDs)),
		Failed:    make([]BulkFailure, 0),
	}
	for _, id := range cleanIDs {
		if _, err := q.Approve(ctx, id, resolvedBy, ""); err != nil {
			res.Failed = append(res.Failed, BulkFailure{
				ID:    id,
				Code:  classifyApprovalError(err),
				Error: err.Error(),
			})
			continue
		}
		res.Succeeded = append(res.Succeeded, id)
	}
	return res
}

// BulkDelete permanently deletes multiple approval queue items, returning per-item results.
func (q *Queue) BulkDelete(ctx context.Context, ids []string) BulkResult {
	cleanIDs := dedupeTrimIDs(ids)
	res := BulkResult{
		Succeeded: make([]string, 0, len(cleanIDs)),
		Failed:    make([]BulkFailure, 0),
	}
	for _, id := range cleanIDs {
		if _, err := q.Delete(ctx, id); err != nil {
			res.Failed = append(res.Failed, BulkFailure{
				ID:    id,
				Code:  classifyApprovalError(err),
				Error: err.Error(),
			})
			continue
		}
		res.Succeeded = append(res.Succeeded, id)
	}
	return res
}

func dedupeTrimIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func classifyApprovalError(err error) string {
	switch {
	case errors.Is(err, ErrApprovalNotFound):
		return "approval_not_found"
	case errors.Is(err, ErrAlreadyResolved):
		return "approval_already_resolved"
	case errors.Is(err, ErrDigestMismatch):
		return "approval_digest_mismatch"
	case errors.Is(err, ErrInvalidApproval):
		return "invalid_approval"
	default:
		return "approval_failed"
	}
}

// RejectByShortCode rejects an approval by its short_code.
func (q *Queue) RejectByShortCode(ctx context.Context, shortCode, boundAccountID, resolvedBy string) (Item, error) {
	item, err := q.GetByShortCode(ctx, shortCode, boundAccountID)
	if err != nil {
		return Item{}, err
	}
	return q.Reject(ctx, item.ID, resolvedBy)
}

// ExpireStale marks expired pending approvals as 'expired'.
// Checks the partial index idx_approvals_pending_exp read-only first so read paths
// never acquire a SQLite write lock when nothing has expired.
func (q *Queue) ExpireStale(ctx context.Context) (int64, error) {
	nowUnix := q.now().UTC().Unix()
	var hasExpired int
	if err := q.db.SQL().QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM approval_queue
			WHERE status = 'pending' AND expires_at <= ?
		)
	`, nowUnix).Scan(&hasExpired); err != nil {
		return 0, err
	}
	if hasExpired == 0 {
		return 0, nil
	}
	res, err := q.db.SQL().ExecContext(ctx, `
		UPDATE approval_queue
		SET status = 'expired', resolved_at = ?
		WHERE status = 'pending' AND expires_at <= ?
	`, nowUnix, nowUnix)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		q.db.MarkDirty()
	}
	return n, nil
}

func (q *Queue) dispatchAction(ctx context.Context, accountID, threadID, actionType string, payload map[string]any) error {
	switch actionType {
	case ActionSendReply, ActionQuoteReply:
		if q.zaloMgr == nil {
			return errors.New("zalo account manager is unavailable")
		}
		text := stringFromMap(payload, "text")
		if strings.TrimSpace(text) == "" {
			return fmt.Errorf("%w: empty reply text", ErrInvalidApproval)
		}
		threadType := stringFromMap(payload, "thread_type")
		if threadType != threadTypeGroup {
			threadType = threadTypeUser
		}
		quoteID := stringFromMap(payload, "quote_msg_id")
		if quoteID == "" {
			quoteID = stringFromMap(payload, "qmsg_id")
		}
		outCliMsgID := strconv.FormatInt(q.now().UTC().UnixMilli(), 10)
		if q.policyEng != nil {
			q.policyEng.RecordBotSent(accountID, outCliMsgID)
		}
		zaloMsgID, err := q.zaloMgr.SendText(ctx, accountID, zalo.SendTextRequest{
			ThreadID:    threadID,
			ThreadType:  threadType,
			Text:        text,
			ClientMsgID: outCliMsgID,
			QuoteMsgID:  quoteID,
		})
		if err != nil {
			return err
		}
		if q.policyEng != nil && zaloMsgID != "" {
			q.policyEng.RecordBotSent(accountID, zaloMsgID)
		}
		q.recordBotMessage(ctx, accountID, threadID, zaloMsgID, outCliMsgID, text)
		return nil

	case ActionAddReaction:
		if q.zaloMgr == nil {
			return errors.New("zalo account manager is unavailable")
		}
		threadType := stringFromMap(payload, "thread_type")
		if threadType != threadTypeGroup {
			threadType = threadTypeUser
		}
		msgID := stringFromMap(payload, "msg_id")
		if msgID == "" {
			msgID = stringFromMap(payload, "zalo_msg_id")
		}
		icon := stringFromMap(payload, "icon")
		if icon == "" {
			icon = stringFromMap(payload, "reaction")
		}
		if icon == "" {
			icon = stringFromMap(payload, "r_icon")
		}
		if strings.TrimSpace(msgID) == "" || strings.TrimSpace(icon) == "" {
			return fmt.Errorf("%w: msg_id and icon are required for add_reaction", ErrInvalidApproval)
		}
		return q.zaloMgr.AddReaction(ctx, accountID, threadID, threadType, msgID, icon)

	case ActionCreateTask:
		if q.taskSvc == nil {
			return errors.New("task service is unavailable")
		}
		_, _, err := q.taskSvc.FindOrUpsertFromAI(ctx, task.CreateInput{
			AccountID:      accountID,
			Title:          stringFromMap(payload, "title"),
			Description:    stringFromMap(payload, "description"),
			Priority:       stringFromMap(payload, "priority"),
			RequesterUID:   stringFromMap(payload, "requester_uid"),
			SourceThreadID: threadID,
			SourceThreadTy: stringFromMap(payload, "thread_type"),
			SourceMsgID:    stringFromMap(payload, "source_msg_id"),
			Visibility:     stringFromMap(payload, "visibility"),
			DueAt:          int64FromMap(payload, "due_at"),
			AuthorRole:     "ai",
		})
		return err

	case ActionUpdateTask:
		if q.taskSvc == nil {
			return errors.New("task service is unavailable")
		}
		taskID := stringFromMap(payload, "task_id")
		var upd task.UpdateInput
		upd.ExpectedAccountID = accountID
		upd.AuthorRole = "ai"
		if st := stringFromMap(payload, "status"); st != "" {
			upd.Status = &st
		}
		if note := stringFromMap(payload, "note"); note != "" {
			upd.Note = &note
		}
		if pct, ok := intFromMap(payload, "progress_pct"); ok {
			upd.ProgressPct = &pct
		}
		_, err := q.taskSvc.UpdateTask(ctx, taskID, upd)
		return err

	case ActionCreateReminder:
		if q.zaloMgr == nil {
			return errors.New("zalo account manager is unavailable")
		}
		threadType := stringFromMap(payload, "thread_type")
		if threadType != threadTypeGroup {
			threadType = threadTypeUser
		}
		title := stringFromMap(payload, "title")
		if strings.TrimSpace(title) == "" {
			return fmt.Errorf("%w: title is required for create_reminder", ErrInvalidApproval)
		}
		startAt := int64FromMap(payload, "start_at")
		if startAt == 0 {
			startAt = int64FromMap(payload, "start_time")
		}
		if startAt == 0 {
			startAt = q.now().UTC().Add(1 * time.Hour).UnixMilli()
		}
		_, err := q.zaloMgr.CreateReminder(ctx, accountID, threadID, threadType, title, startAt)
		return err

	case ActionCreatePoll:
		if q.zaloMgr == nil {
			return errors.New("zalo account manager is unavailable")
		}
		question := stringFromMap(payload, "question")
		if question == "" {
			question = stringFromMap(payload, "title")
		}
		options := stringSliceFromMap(payload, "options")
		if strings.TrimSpace(question) == "" || len(options) < 2 {
			return fmt.Errorf("%w: question and at least 2 options are required for create_poll", ErrInvalidApproval)
		}
		multi := boolFromMap(payload, "allow_multi_choices")
		_, err := q.zaloMgr.CreatePoll(ctx, accountID, threadID, question, options, multi)
		return err

	case ActionCreateNote:
		if q.zaloMgr == nil {
			return errors.New("zalo account manager is unavailable")
		}
		title := stringFromMap(payload, "title")
		if title == "" {
			title = stringFromMap(payload, "text")
		}
		if strings.TrimSpace(title) == "" {
			return fmt.Errorf("%w: title is required for create_note", ErrInvalidApproval)
		}
		pin := boolFromMap(payload, "pin_act") || boolFromMap(payload, "pin")
		_, err := q.zaloMgr.CreateNote(ctx, accountID, threadID, title, pin)
		return err

	case ActionSendLink:
		if q.zaloMgr == nil {
			return errors.New("zalo account manager is unavailable")
		}
		threadType := stringFromMap(payload, "thread_type")
		if threadType != threadTypeGroup {
			threadType = threadTypeUser
		}
		linkURL := stringFromMap(payload, "url")
		if linkURL == "" {
			linkURL = stringFromMap(payload, "href")
		}
		if strings.TrimSpace(linkURL) == "" {
			return fmt.Errorf("%w: url is required for send_link", ErrInvalidApproval)
		}
		title := stringFromMap(payload, "title")
		zaloMsgID, err := q.zaloMgr.SendLink(ctx, accountID, threadID, threadType, linkURL, title)
		if err != nil {
			return err
		}
		if q.policyEng != nil && zaloMsgID != "" {
			q.policyEng.RecordBotSent(accountID, zaloMsgID)
		}
		q.recordBotMessage(ctx, accountID, threadID, zaloMsgID, "", strings.TrimSpace(title+" "+linkURL))
		return nil

	default:
		return fmt.Errorf("%w: unsupported action_type %q", ErrInvalidApproval, actionType)
	}
}

func (q *Queue) insertStyleMemoryTx(ctx context.Context, tx *sql.Tx, accountID, threadID, sourceQuote, approvedText string, nowUnix int64) error {
	role := "contact"
	pronouns := "neutral"
	_ = tx.QueryRowContext(ctx, `
		SELECT relation_role, pronouns_profile
		FROM thread_policies
		WHERE account_id = ? AND thread_id = ?
	`, accountID, threadID).Scan(&role, &pronouns)

	_, err := tx.ExecContext(ctx, `
		INSERT INTO style_memory (id, account_id, thread_id, relation_role, pronouns_profile, context_summary, approved_text, created_by_owner, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)
	`, uuid.NewV7().String(), accountID, threadID, role, pronouns, sourceQuote, approvedText, nowUnix)
	return err
}

func (q *Queue) recordBotMessage(ctx context.Context, accountID, threadID, zaloMsgID, cliMsgID, text string) {
	if zaloMsgID == "" {
		zaloMsgID = "bot-" + uuid.NewV7().String()
	}
	msgID := uuid.NewV7().String()
	now := q.now().UTC().Unix()
	nowMs := q.now().UTC().UnixMilli()
	var persistedID string
	err := q.db.SQL().QueryRowContext(ctx, `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name, msg_type, content_text, is_self, is_bot_sent, sent_at, created_at)
		VALUES (?, ?, ?, ?, ?, 'self', 'Vazy AI', 'text', ?, 1, 1, ?, ?)
		ON CONFLICT(account_id, zalo_msg_id) DO UPDATE SET
			is_bot_sent = 1,
			cli_msg_id = CASE WHEN messages.cli_msg_id = '' THEN excluded.cli_msg_id ELSE messages.cli_msg_id END
		RETURNING id
	`, msgID, accountID, threadID, zaloMsgID, cliMsgID, text, nowMs, now).Scan(&persistedID)
	if err != nil {
		slog.Warn("record approved bot message failed", "account_id", accountID, "thread_id", threadID, "error", err)
		return
	}
	if persistedID != "" && strings.TrimSpace(text) != "" {
		if ftsErr := storage.EnsureMessageFTS(ctx, q.db.SQL(), persistedID, accountID, threadID, text, ""); ftsErr != nil {
			slog.Warn("ensure approved bot message FTS failed", "account_id", accountID, "msg_id", persistedID, "error", ftsErr)
		}
		if searchDoc := storage.BuildInboxSearchDocument(text, "", ""); searchDoc != "" {
			if inboxErr := storage.EnsureInboxMessageFTS(ctx, q.db.SQL(), persistedID, accountID, threadID, searchDoc); inboxErr != nil {
				slog.Warn("ensure approved bot message inbox FTS failed", "account_id", accountID, "msg_id", persistedID, "error", inboxErr)
			}
		}
	}
	q.db.MarkDirty()
}

func (q *Queue) allocateUniqueShortCode(ctx context.Context) (string, error) {
	for range 16 {
		code, err := generateShortCode(4)
		if err != nil {
			return "", err
		}
		var exists int
		if err := q.db.SQL().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM approval_queue WHERE short_code = ?)`, code).Scan(&exists); err != nil {
			return "", err
		}
		if exists == 0 {
			return code, nil
		}
	}
	return generateShortCode(6)
}

func generateShortCode(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	out := make([]byte, n)
	for i := range n {
		out[i] = shortCodeAlphabet[buf[i]&31]
	}
	return string(out), nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanItem(row scanner) (Item, error) {
	var item Item
	if err := row.Scan(
		&item.ID, &item.ShortCode, &item.AccountID, &item.AccountLabel, &item.ThreadID,
		&item.ThreadName, &item.ThreadAlias, &item.ThreadOriginalName,
		&item.ActionType, &item.CanonicalPayloadJSON,
		&item.ActionDigest, &item.PolicyVersion, &item.Confidence, &item.SourceQuote,
		&item.Status, &item.ExpiresAt, &item.CreatedAt,
	); err != nil {
		return Item{}, err
	}
	if err := json.Unmarshal([]byte(item.CanonicalPayloadJSON), &item.Payload); err != nil {
		item.Payload = map[string]any{}
	}
	return item, nil
}

func stringFromMap(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, _ := v.(string)
	return s
}

func int64FromMap(m map[string]any, key string) int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	default:
		return 0
	}
}

func intFromMap(m map[string]any, key string) (int, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int64:
		return int(n), true
	case int:
		return n, true
	default:
		return 0, false
	}
}

func boolFromMap(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	b, _ := v.(bool)
	return b
}

func stringSliceFromMap(m map[string]any, key string) []string {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	switch raw := v.(type) {
	case []string:
		return raw
	case []any:
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}
