// Package task implements multi-account task management, semantic deduplication,
// hard cross-account/cross-requester privacy ACLs, optional 2-way Zalo Reminder sync,
// and proactive Morning Brief / EOD Digest / overdue nudges.
package task

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"uuid"

	"golang.org/x/text/unicode/norm"

	"vazy/internal/locale"
	"vazy/internal/storage"
	"vazy/internal/zalo"
)

var (
	// ErrTaskNotFound indicates the requested task ID does not exist.
	ErrTaskNotFound = errors.New("task not found")
	// ErrInvalidTask indicates invalid task fields such as status, priority, or progress.
	ErrInvalidTask = errors.New("invalid task input")
)

const (
	statusDone      = "done"
	statusArchived  = "archived"
	priorityMedium  = "medium"
	authorRoleOwner = "owner"
	threadTypeUser  = "user"
	threadTypeGroup = "group"
)

var (
	validStatuses     = []string{"new", "in_progress", "waiting", statusDone, "overdue", statusArchived}
	validPriorities   = []string{"low", priorityMedium, "high", "urgent"}
	validVisibilities = []string{"private", "shared"}
	validAuthorRoles  = []string{authorRoleOwner, "ai", "contact"}
)

// TaskUpdate models a chronological progress note on a task.
type TaskUpdate struct {
	ID          string `json:"id"`
	TaskID      string `json:"task_id"`
	AuthorRole  string `json:"author_role"`
	Note        string `json:"note"`
	ProgressPct int    `json:"progress_pct"`
	CreatedAt   int64  `json:"created_at"`
}

// Task models a persisted multi-account task matching SPEC.md §9.1 TaskDTO.
type Task struct {
	ID                       string       `json:"id"`
	AccountID                string       `json:"account_id"`
	AccountLabel             string       `json:"account_label"`
	Title                    string       `json:"title"`
	Description              string       `json:"description"`
	Status                   string       `json:"status"`
	ProgressPct              int          `json:"progress_pct"`
	Priority                 string       `json:"priority"`
	RequesterUID             string       `json:"requester_uid"`
	AssigneeUID              string       `json:"assignee_uid"`
	SourceThreadID           string       `json:"source_thread_id"`
	SourceThreadName         string       `json:"source_thread_name,omitempty"`
	SourceThreadAlias        string       `json:"source_thread_alias,omitempty"`
	SourceThreadOriginalName string       `json:"source_thread_original_name,omitempty"`
	Visibility               string       `json:"visibility"`
	ZaloReminderID           string       `json:"zalo_reminder_id"`
	ZaloTodoID               string       `json:"zalo_todo_id,omitempty"`
	ZaloSyncFallback         bool         `json:"zalo_sync_fallback,omitempty"`
	DueAt                    int64        `json:"due_at"`
	UpdatedAt                int64        `json:"updated_at"`
	LastFollowupAt           int64        `json:"last_followup_at"`
	FollowupCount            int          `json:"followup_count"`
	Updates                  []TaskUpdate `json:"updates,omitempty"`
}

const taskSelectFrom = `
	SELECT t.id, t.account_id, COALESCE(a.label, ''), t.title, t.description, t.status, t.progress_pct,
	       t.priority, t.requester_uid, t.assignee_uid, t.source_thread_id,
	       COALESCE(
	           NULLIF(NULLIF(TRIM(zc.alias), ''), t.source_thread_id),
	           NULLIF(NULLIF(TRIM(zg.name), ''), t.source_thread_id),
	           NULLIF(NULLIF(TRIM(zcv.display_name), ''), t.source_thread_id),
	           NULLIF(NULLIF(TRIM(tp.display_name), ''), t.source_thread_id),
	           NULLIF(NULLIF(TRIM(zc.display_name), ''), t.source_thread_id),
	           NULLIF(NULLIF(TRIM(zc.zalo_name), ''), t.source_thread_id),
	           ''
	       ),
	       CASE WHEN zg.group_id IS NULL THEN COALESCE(NULLIF(NULLIF(TRIM(zc.alias), ''), t.source_thread_id), '') ELSE '' END,
	       CASE WHEN zg.group_id IS NULL THEN COALESCE(NULLIF(NULLIF(TRIM(zc.zalo_name), ''), t.source_thread_id), '') ELSE '' END,
	       t.visibility, t.zalo_reminder_id, t.zalo_todo_id, t.due_at, t.updated_at, t.last_followup_at, t.followup_count
	FROM tasks t
	LEFT JOIN zalo_accounts a ON a.id = t.account_id
	LEFT JOIN zalo_groups zg ON zg.account_id = t.account_id AND zg.group_id = t.source_thread_id AND t.source_thread_id != ''
	LEFT JOIN thread_policies tp ON tp.account_id = t.account_id AND tp.thread_id = t.source_thread_id
	LEFT JOIN zalo_conversations zcv ON zcv.account_id = t.account_id AND zcv.thread_id = t.source_thread_id
	LEFT JOIN zalo_contacts zc ON zc.account_id = t.account_id AND zc.user_id = t.source_thread_id AND t.source_thread_id != '' AND zg.group_id IS NULL AND COALESCE(NULLIF(zcv.thread_type, ''), NULLIF(tp.thread_type, ''), 'user') = 'user'
`

// CreateInput specifies inputs for creating a new task.
type CreateInput struct {
	AccountID      string
	Title          string
	Description    string
	Priority       string
	RequesterUID   string
	AssigneeUID    string
	SourceThreadID string
	SourceThreadTy string // "user" | "group" (used when syncing Zalo reminders)
	SourceMsgID    string
	Visibility     string
	DueAt          int64
	AuthorRole     string
	SyncReminder   bool
	SyncToZalo     bool
}

// UpdateInput specifies mutable fields for updating an existing task.
type UpdateInput struct {
	ExpectedAccountID string
	Title             *string
	Description       *string
	Status            *string
	ProgressPct       *int
	Priority          *string
	Visibility        *string
	DueAt             *int64
	Note              *string
	AuthorRole        string
	SourceThreadTy    string
	SyncToZalo        bool
}

// EventListener receives notifications when tasks are created or updated.
type EventListener func(ctx context.Context, t Task)

// DeleteListener receives notifications when a task is deleted.
type DeleteListener func(ctx context.Context, taskID, accountID string)

// BulkFailure describes why a single task failed during a bulk task operation.
type BulkFailure struct {
	ID    string `json:"id"`
	Code  string `json:"code"`
	Error string `json:"error"`
}

// BulkResult summarizes succeeded and failed IDs for bulk task operations.
type BulkResult struct {
	Succeeded []string      `json:"succeeded"`
	Failed    []BulkFailure `json:"failed"`
}

// Service manages tasks, deduplication, privacy ACL queries, and optional Zalo reminders.
type Service struct {
	db       *storage.DB
	zaloMgr  zalo.AccountManager
	now      func() time.Time
	onUpsert EventListener
	onDelete DeleteListener
}

// NewService constructs a task Service backed by db and an optional zalo.AccountManager.
func NewService(db *storage.DB, zaloMgr zalo.AccountManager, nowFn func() time.Time) (*Service, error) {
	if db == nil {
		return nil, errors.New("db must not be nil")
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Service{
		db:      db,
		zaloMgr: zaloMgr,
		now:     nowFn,
	}, nil
}

// SetEventListener sets a callback invoked whenever a task is created or updated.
func (s *Service) SetEventListener(fn EventListener) {
	s.onUpsert = fn
}

// SetDeleteListener sets a callback invoked whenever a task is deleted.
func (s *Service) SetDeleteListener(fn DeleteListener) {
	s.onDelete = fn
}

// CreateTask creates a new task and optional initial update row, syncing a Zalo reminder if requested.
func (s *Service) CreateTask(ctx context.Context, in CreateInput) (Task, error) {
	accountID := strings.TrimSpace(in.AccountID)
	title := strings.TrimSpace(in.Title)
	if accountID == "" || title == "" {
		return Task{}, fmt.Errorf("%w: account_id and title are required", ErrInvalidTask)
	}

	priority := strings.TrimSpace(in.Priority)
	if priority == "" {
		priority = priorityMedium
	}
	if !slices.Contains(validPriorities, priority) {
		return Task{}, fmt.Errorf("%w: invalid priority %q", ErrInvalidTask, priority)
	}

	visibility := strings.TrimSpace(in.Visibility)
	if visibility == "" {
		visibility = "private"
	}
	if !slices.Contains(validVisibilities, visibility) {
		return Task{}, fmt.Errorf("%w: invalid visibility %q", ErrInvalidTask, visibility)
	}

	authorRole := strings.TrimSpace(in.AuthorRole)
	if authorRole == "" {
		authorRole = authorRoleOwner
	}
	if !slices.Contains(validAuthorRoles, authorRole) {
		authorRole = authorRoleOwner
	}

	taskID := uuid.NewV7().String()
	now := s.now().UTC().Unix()
	ownerLoc := locale.LoadOwnerLocale(ctx, s.db)

	var (
		reminderID       string
		zaloTodoID       string
		zaloSyncFallback bool
	)
	if in.SyncReminder && s.zaloMgr != nil && strings.TrimSpace(in.SourceThreadID) != "" && in.DueAt > 0 {
		tt := in.SourceThreadTy
		if tt != threadTypeGroup {
			tt = threadTypeUser
		}
		if rid, err := s.zaloMgr.CreateReminder(ctx, accountID, in.SourceThreadID, tt, title, in.DueAt); err == nil {
			reminderID = rid
		}
	}
	if in.SyncToZalo && s.zaloMgr != nil {
		tid, todoErr := s.zaloMgr.CreatePersonalTodo(ctx, accountID, zalo.PersonalTodoInput{
			Title:   title,
			Content: strings.TrimSpace(in.Description),
			DueAt:   in.DueAt,
		})
		if todoErr == nil {
			zaloTodoID = tid
		} else if errors.Is(todoErr, zalo.ErrPersonalTodoUnsupported) {
			zaloSyncFallback = true
		}
	}

	tx, err := s.db.BeginImmediate(ctx)
	if err != nil {
		return Task{}, fmt.Errorf("begin create task tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO tasks (
			id, account_id, title, description, status, progress_pct, priority,
			requester_uid, assignee_uid, source_thread_id, source_msg_id,
			visibility, zalo_reminder_id, zalo_todo_id, due_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, 'new', 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		taskID, accountID, title, strings.TrimSpace(in.Description), priority,
		strings.TrimSpace(in.RequesterUID), strings.TrimSpace(in.AssigneeUID),
		strings.TrimSpace(in.SourceThreadID), strings.TrimSpace(in.SourceMsgID),
		visibility, reminderID, zaloTodoID, in.DueAt, now, now,
	); err != nil {
		return Task{}, fmt.Errorf("insert task: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_updates (id, task_id, author_role, note, progress_pct, created_at)
		VALUES (?, ?, ?, ?, 0, ?)
	`, uuid.NewV7().String(), taskID, authorRole, locale.TaskCreatedNote(ownerLoc), now); err != nil {
		return Task{}, fmt.Errorf("insert initial task update: %w", err)
	}

	if reminderID != "" && strings.TrimSpace(in.SourceThreadID) != "" {
		payloadJSON, _ := json.Marshal(map[string]any{
			"task_id":     taskID,
			"thread_type": in.SourceThreadTy,
		})
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO zalo_boards (
				account_id, thread_id, board_id, board_type, title, creator_uid,
				is_pinned, is_closed, start_at, repeat_mode, payload_json, updated_at
			) VALUES (?, ?, ?, 'reminder', ?, '', 0, 0, ?, 0, ?, ?)
			ON CONFLICT(account_id, thread_id, board_id) DO UPDATE SET
				title = excluded.title,
				start_at = excluded.start_at,
				payload_json = excluded.payload_json,
				updated_at = excluded.updated_at
		`, accountID, strings.TrimSpace(in.SourceThreadID), reminderID, title, in.DueAt, string(payloadJSON), now); err != nil {
			return Task{}, fmt.Errorf("sync task reminder to zalo_boards: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("commit create task: %w", err)
	}
	s.db.MarkDirty()

	created, err := s.GetTask(ctx, taskID)
	if err != nil {
		return Task{}, err
	}
	created.ZaloSyncFallback = zaloSyncFallback
	if s.onUpsert != nil {
		s.onUpsert(ctx, created)
	}
	return created, nil
}

// FindOrUpsertFromAI performs semantic deduplication against open tasks for
// (account_id, requester_uid, source_thread_id). If a matching open task exists,
// it appends a task_update and updates due_at/priority instead of duplicating.
func (s *Service) FindOrUpsertFromAI(ctx context.Context, in CreateInput) (Task, bool, error) {
	accountID := strings.TrimSpace(in.AccountID)
	title := strings.TrimSpace(in.Title)
	if accountID == "" || title == "" {
		return Task{}, false, fmt.Errorf("%w: account_id and title are required", ErrInvalidTask)
	}

	candidates, err := s.queryOpenCandidates(ctx, accountID, strings.TrimSpace(in.RequesterUID), strings.TrimSpace(in.SourceThreadID))
	if err != nil {
		return Task{}, false, err
	}

	for _, c := range candidates {
		if titlesSemanticallyMatch(c.title, title) {
			note := "Deduplicated mention: " + title
			if desc := strings.TrimSpace(in.Description); desc != "" {
				note += " — " + desc
			}
			upd := UpdateInput{
				Note:           &note,
				AuthorRole:     "ai",
				SourceThreadTy: in.SourceThreadTy,
			}
			if in.DueAt > 0 && (c.dueAt == 0 || in.DueAt < c.dueAt) {
				upd.DueAt = &in.DueAt
			}
			if priorityRank(in.Priority) > priorityRank(c.priority) {
				p := in.Priority
				upd.Priority = &p
			}
			updated, err := s.UpdateTask(ctx, c.id, upd)
			return updated, false, err
		}
	}

	in.AuthorRole = "ai"
	created, err := s.CreateTask(ctx, in)
	return created, true, err
}

// GetTask loads a single task and its chronological updates.
func (s *Service) GetTask(ctx context.Context, taskID string) (Task, error) {
	var t Task
	err := s.db.SQL().QueryRowContext(ctx, taskSelectFrom+` WHERE t.id = ?`, strings.TrimSpace(taskID)).Scan(
		&t.ID, &t.AccountID, &t.AccountLabel, &t.Title, &t.Description, &t.Status, &t.ProgressPct,
		&t.Priority, &t.RequesterUID, &t.AssigneeUID, &t.SourceThreadID,
		&t.SourceThreadName, &t.SourceThreadAlias, &t.SourceThreadOriginalName,
		&t.Visibility, &t.ZaloReminderID, &t.ZaloTodoID, &t.DueAt, &t.UpdatedAt, &t.LastFollowupAt, &t.FollowupCount,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrTaskNotFound
	}
	if err != nil {
		return Task{}, fmt.Errorf("query task: %w", err)
	}

	uRows, err := s.db.SQL().QueryContext(ctx, `
		SELECT id, task_id, author_role, note, progress_pct, created_at
		FROM task_updates
		WHERE task_id = ?
		ORDER BY created_at DESC
		LIMIT 20
	`, t.ID)
	if err != nil {
		return Task{}, fmt.Errorf("query task updates: %w", err)
	}
	defer func() { _ = uRows.Close() }()

	updates := make([]TaskUpdate, 0)
	for uRows.Next() {
		var u TaskUpdate
		if err := uRows.Scan(&u.ID, &u.TaskID, &u.AuthorRole, &u.Note, &u.ProgressPct, &u.CreatedAt); err != nil {
			return Task{}, err
		}
		updates = append(updates, u)
	}
	if err := uRows.Err(); err != nil {
		return Task{}, err
	}
	t.Updates = updates
	return t, nil
}

// ListTasks returns tasks for the owner/Web UI, optionally filtered by accountID.
func (s *Service) ListTasks(ctx context.Context, accountID string) ([]Task, error) {
	return s.QueryForOwner(ctx, accountID, true)
}

// QueryForOwner returns tasks visible to the authenticated owner (Web UI / Official Zalo Bot),
// scoped to accountID when non-empty.
func (s *Service) QueryForOwner(ctx context.Context, accountID string, includeDone bool) ([]Task, error) {
	accountID = strings.TrimSpace(accountID)
	query := taskSelectFrom + ` WHERE t.status != 'archived'`
	var args []any
	if accountID != "" {
		query += ` AND t.account_id = ?`
		args = append(args, accountID)
	}
	if !includeDone {
		query += ` AND t.status != 'done'`
	}
	query += ` ORDER BY t.updated_at DESC LIMIT 200`

	return s.scanTaskList(ctx, query, args...)
}

// QueryForExternalContact enforces the mandatory two-step Hard Cross-Account & Cross-Requester
// Privacy ACL before any task context is placed into an external contact prompt:
//  1. Verify thread_policies.allow_status_query == 1 for (accountID, threadID). If 0 or absent, return nil.
//  2. Query ONLY tasks where account_id = accountID AND (requester_uid = requesterUID OR (source_thread_id = threadID AND source_thread_id != ”)).
//     Cross-account and cross-requester tasks (even visibility='shared') are NEVER returned.
func (s *Service) QueryForExternalContact(ctx context.Context, accountID, threadID, requesterUID string) ([]Task, error) {
	return s.QueryForExternalContactForThread(ctx, accountID, threadID, "", requesterUID)
}

// QueryForExternalContactForThread enforces the two-step Hard Cross-Account & Cross-Requester
// Privacy ACL with an explicit threadType hint ("user" | "group"). For group threads, it
// restricts strictly to tasks created in that exact group (source_thread_id = threadID).
func (s *Service) QueryForExternalContactForThread(ctx context.Context, accountID, threadID, threadType, requesterUID string) ([]Task, error) {
	accountID = strings.TrimSpace(accountID)
	threadID = strings.TrimSpace(threadID)
	threadType = strings.TrimSpace(threadType)
	requesterUID = strings.TrimSpace(requesterUID)
	if accountID == "" || threadID == "" {
		return nil, nil
	}

	var (
		allowStatusQuery int
		dbThreadType     string
	)
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT allow_status_query, thread_type
		FROM thread_policies
		WHERE account_id = ? AND thread_id = ? AND mode != 'ignore'
	`, accountID, threadID).Scan(&allowStatusQuery, &dbThreadType)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("check allow_status_query ACL: %w", err)
	}
	if allowStatusQuery != 1 {
		return nil, nil
	}

	if threadType == threadTypeGroup || dbThreadType == threadTypeGroup {
		return s.scanTaskList(ctx, taskSelectFrom+`
			WHERE t.account_id = ?
			  AND t.source_thread_id != '' AND t.source_thread_id = ?
			  AND t.visibility = 'shared'
			  AND t.status != 'archived'
			ORDER BY t.updated_at DESC
			LIMIT 25
		`, accountID, threadID)
	}

	return s.scanTaskList(ctx, taskSelectFrom+`
		WHERE t.account_id = ?
		  AND (
		    (t.source_thread_id != '' AND t.source_thread_id = ? AND (t.visibility = 'shared' OR (t.requester_uid != '' AND t.requester_uid = ?)))
		    OR (t.requester_uid != '' AND t.requester_uid = ? AND t.visibility = 'shared')
		  )
		  AND t.status != 'archived'
		ORDER BY t.updated_at DESC
		LIMIT 25
	`, accountID, threadID, requesterUID, requesterUID)
}

// UpdateTask updates mutable task fields, appends a task_updates record when note/status/progress changes,
// and syncs any linked Zalo Reminder.
func (s *Service) UpdateTask(ctx context.Context, taskID string, in UpdateInput) (Task, error) {
	cur, err := s.GetTask(ctx, taskID)
	if err != nil {
		return Task{}, err
	}
	if expected := strings.TrimSpace(in.ExpectedAccountID); expected != "" && cur.AccountID != expected {
		return Task{}, fmt.Errorf("%w: cross-account task update denied", ErrTaskNotFound)
	}
	prevStatus := cur.Status

	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" {
			return Task{}, fmt.Errorf("%w: title cannot be empty", ErrInvalidTask)
		}
		cur.Title = t
	}
	if in.Description != nil {
		cur.Description = strings.TrimSpace(*in.Description)
	}
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if !slices.Contains(validStatuses, st) {
			return Task{}, fmt.Errorf("%w: invalid status %q", ErrInvalidTask, st)
		}
		cur.Status = st
		if st == statusDone && in.ProgressPct == nil {
			cur.ProgressPct = 100
		}
	}
	if in.ProgressPct != nil {
		p := *in.ProgressPct
		if p < 0 || p > 100 {
			return Task{}, fmt.Errorf("%w: progress_pct must be 0..100", ErrInvalidTask)
		}
		cur.ProgressPct = p
		if p == 100 && in.Status == nil {
			cur.Status = statusDone
		}
	}
	if in.Priority != nil {
		pr := strings.TrimSpace(*in.Priority)
		if !slices.Contains(validPriorities, pr) {
			return Task{}, fmt.Errorf("%w: invalid priority %q", ErrInvalidTask, pr)
		}
		cur.Priority = pr
	}
	if in.Visibility != nil {
		vis := strings.TrimSpace(*in.Visibility)
		if !slices.Contains(validVisibilities, vis) {
			return Task{}, fmt.Errorf("%w: invalid visibility %q", ErrInvalidTask, vis)
		}
		cur.Visibility = vis
	}
	if in.DueAt != nil {
		cur.DueAt = *in.DueAt
	}

	authorRole := strings.TrimSpace(in.AuthorRole)
	if !slices.Contains(validAuthorRoles, authorRole) {
		authorRole = authorRoleOwner
	}

	now := s.now().UTC().Unix()
	ownerLoc := locale.LoadOwnerLocale(ctx, s.db)

	var zaloSyncFallback bool
	if s.zaloMgr != nil {
		switch {
		case in.SyncToZalo && cur.ZaloTodoID == "":
			tid, todoErr := s.zaloMgr.CreatePersonalTodo(ctx, cur.AccountID, zalo.PersonalTodoInput{
				Title:   cur.Title,
				Content: cur.Description,
				DueAt:   cur.DueAt,
			})
			if todoErr == nil {
				cur.ZaloTodoID = tid
			} else if errors.Is(todoErr, zalo.ErrPersonalTodoUnsupported) {
				zaloSyncFallback = true
			}
		case cur.ZaloTodoID != "" && cur.Status != prevStatus:
			if todoErr := s.zaloMgr.UpdatePersonalTodoStatus(ctx, cur.AccountID, cur.ZaloTodoID, cur.Status == statusDone); errors.Is(todoErr, zalo.ErrPersonalTodoUnsupported) {
				zaloSyncFallback = true
			}
		}
	}

	tx, err := s.db.BeginImmediate(ctx)
	if err != nil {
		return Task{}, fmt.Errorf("begin update task tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE tasks
		SET title = ?, description = ?, status = ?, progress_pct = ?, priority = ?,
		    visibility = ?, zalo_todo_id = ?, due_at = ?, updated_at = ?
		WHERE id = ? AND account_id = ?
	`, cur.Title, cur.Description, cur.Status, cur.ProgressPct, cur.Priority, cur.Visibility, cur.ZaloTodoID, cur.DueAt, now, cur.ID, cur.AccountID)
	if err != nil {
		return Task{}, fmt.Errorf("update task: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Task{}, ErrTaskNotFound
	}

	noteText := ""
	if in.Note != nil {
		noteText = strings.TrimSpace(*in.Note)
	}
	if noteText != "" || in.Status != nil || in.ProgressPct != nil {
		if noteText == "" {
			noteText = locale.TaskAutoStatusNote(ownerLoc, cur.Status, cur.ProgressPct)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_updates (id, task_id, author_role, note, progress_pct, created_at)
			VALUES (?, ?, ?, ?, ?, ?)
		`, uuid.NewV7().String(), cur.ID, authorRole, noteText, cur.ProgressPct, now); err != nil {
			return Task{}, fmt.Errorf("insert task update: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("commit update task: %w", err)
	}
	s.db.MarkDirty()

	if cur.ZaloReminderID != "" && cur.SourceThreadID != "" {
		if s.zaloMgr != nil && (in.Title != nil || in.DueAt != nil) {
			tt := in.SourceThreadTy
			if tt != threadTypeGroup {
				tt = threadTypeUser
			}
			_ = s.zaloMgr.EditReminder(ctx, cur.AccountID, cur.SourceThreadID, tt, cur.ZaloReminderID, cur.Title, cur.DueAt)
		}
		isClosed := 0
		if cur.Status == statusDone || cur.Status == statusArchived {
			isClosed = 1
		}
		_, _ = s.db.SQL().ExecContext(ctx, `
			UPDATE zalo_boards
			SET title = ?, start_at = ?, is_closed = ?, updated_at = ?
			WHERE account_id = ? AND thread_id = ? AND board_id = ? AND board_type = 'reminder'
		`, cur.Title, cur.DueAt, isClosed, now, cur.AccountID, cur.SourceThreadID, cur.ZaloReminderID)
	}

	updated, err := s.GetTask(ctx, cur.ID)
	if err != nil {
		return Task{}, err
	}
	updated.ZaloSyncFallback = zaloSyncFallback
	if s.onUpsert != nil {
		s.onUpsert(ctx, updated)
	}
	return updated, nil
}

// SyncTaskToZalo mirrors an existing task to Zalo's personal To-Do list, falling back cleanly
// to local SQLite (ZaloSyncFallback=true) when Zalo returns error_code -69.
func (s *Service) SyncTaskToZalo(ctx context.Context, taskID string) (Task, error) {
	cur, err := s.GetTask(ctx, taskID)
	if err != nil {
		return Task{}, err
	}
	if s.zaloMgr == nil {
		cur.ZaloSyncFallback = true
		return cur, nil
	}
	if cur.ZaloTodoID == "" {
		tid, todoErr := s.zaloMgr.CreatePersonalTodo(ctx, cur.AccountID, zalo.PersonalTodoInput{
			Title:   cur.Title,
			Content: cur.Description,
			DueAt:   cur.DueAt,
		})
		if todoErr != nil {
			if errors.Is(todoErr, zalo.ErrPersonalTodoUnsupported) {
				cur.ZaloSyncFallback = true
				return cur, nil
			}
			return cur, todoErr
		}
		if tid != "" {
			now := s.now().UTC().Unix()
			if _, uErr := s.db.SQL().ExecContext(ctx, `
				UPDATE tasks SET zalo_todo_id = ?, updated_at = ? WHERE id = ? AND account_id = ?
			`, tid, now, cur.ID, cur.AccountID); uErr != nil {
				return cur, fmt.Errorf("persist zalo_todo_id: %w", uErr)
			}
			s.db.MarkDirty()
		}
		updated, gErr := s.GetTask(ctx, cur.ID)
		if gErr != nil {
			return Task{}, gErr
		}
		if s.onUpsert != nil {
			s.onUpsert(ctx, updated)
		}
		return updated, nil
	}

	if todoErr := s.zaloMgr.UpdatePersonalTodoStatus(ctx, cur.AccountID, cur.ZaloTodoID, cur.Status == statusDone); todoErr != nil {
		if errors.Is(todoErr, zalo.ErrPersonalTodoUnsupported) {
			cur.ZaloSyncFallback = true
			return cur, nil
		}
		return cur, todoErr
	}
	return cur, nil
}

// DeleteTask deletes a task and removes any linked Zalo Reminder.
func (s *Service) DeleteTask(ctx context.Context, taskID string) error {
	cur, err := s.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, cur.ID)
	if err != nil {
		return fmt.Errorf("delete task: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTaskNotFound
	}
	s.db.MarkDirty()

	if cur.ZaloTodoID != "" && s.zaloMgr != nil {
		_ = s.zaloMgr.DeletePersonalTodo(ctx, cur.AccountID, cur.ZaloTodoID)
	}
	if cur.ZaloReminderID != "" && cur.SourceThreadID != "" {
		if s.zaloMgr != nil {
			threadType := threadTypeUser
			var dbThreadType string
			if err := s.db.SQL().QueryRowContext(ctx, `
				SELECT thread_type FROM thread_policies WHERE account_id = ? AND thread_id = ?
			`, cur.AccountID, cur.SourceThreadID).Scan(&dbThreadType); err == nil && dbThreadType == threadTypeGroup {
				threadType = threadTypeGroup
			}
			_ = s.zaloMgr.RemoveReminder(ctx, cur.AccountID, cur.SourceThreadID, threadType, cur.ZaloReminderID)
		}
		_, _ = s.db.SQL().ExecContext(ctx, `
			DELETE FROM zalo_boards WHERE account_id = ? AND thread_id = ? AND board_id = ? AND board_type = 'reminder'
		`, cur.AccountID, cur.SourceThreadID, cur.ZaloReminderID)
	}
	if s.onDelete != nil {
		s.onDelete(ctx, cur.ID, cur.AccountID)
	}
	return nil
}

// BulkDelete deletes multiple tasks (and their linked Zalo reminders), returning per-item results.
func (s *Service) BulkDelete(ctx context.Context, ids []string) BulkResult {
	cleanIDs := dedupeTrimTaskIDs(ids)
	res := BulkResult{
		Succeeded: make([]string, 0, len(cleanIDs)),
		Failed:    make([]BulkFailure, 0),
	}
	for _, id := range cleanIDs {
		if err := s.DeleteTask(ctx, id); err != nil {
			code := "task_delete_failed"
			if errors.Is(err, ErrTaskNotFound) {
				code = "task_not_found"
			}
			res.Failed = append(res.Failed, BulkFailure{
				ID:    id,
				Code:  code,
				Error: err.Error(),
			})
			continue
		}
		res.Succeeded = append(res.Succeeded, id)
	}
	return res
}

// BulkUpdate applies a validated status or priority update across multiple tasks.
func (s *Service) BulkUpdate(ctx context.Context, ids []string, in UpdateInput) (BulkResult, error) {
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if !slices.Contains(validStatuses, st) {
			return BulkResult{}, fmt.Errorf("%w: invalid status %q", ErrInvalidTask, st)
		}
	}
	if in.Priority != nil {
		pr := strings.TrimSpace(*in.Priority)
		if !slices.Contains(validPriorities, pr) {
			return BulkResult{}, fmt.Errorf("%w: invalid priority %q", ErrInvalidTask, pr)
		}
	}
	cleanIDs := dedupeTrimTaskIDs(ids)
	res := BulkResult{
		Succeeded: make([]string, 0, len(cleanIDs)),
		Failed:    make([]BulkFailure, 0),
	}
	for _, id := range cleanIDs {
		if _, err := s.UpdateTask(ctx, id, in); err != nil {
			code := "task_update_failed"
			switch {
			case errors.Is(err, ErrTaskNotFound):
				code = "task_not_found"
			case errors.Is(err, ErrInvalidTask):
				code = "invalid_task"
			}
			res.Failed = append(res.Failed, BulkFailure{
				ID:    id,
				Code:  code,
				Error: err.Error(),
			})
			continue
		}
		res.Succeeded = append(res.Succeeded, id)
	}
	return res, nil
}

func dedupeTrimTaskIDs(ids []string) []string {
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

// SyncFromBoardReminder synchronizes a Zalo Board reminder change into the local tasks table
// without echoing back to zaloMgr.EditReminder (preventing 2-way sync loops).
func (s *Service) SyncFromBoardReminder(ctx context.Context, accountID, threadID, reminderID, title string, startAt int64, isClosed, deleted bool) (*Task, error) {
	accountID = strings.TrimSpace(accountID)
	threadID = strings.TrimSpace(threadID)
	reminderID = strings.TrimSpace(reminderID)
	title = strings.TrimSpace(title)
	if accountID == "" || reminderID == "" {
		return nil, fmt.Errorf("%w: account_id and reminder_id are required", ErrInvalidTask)
	}

	now := s.now().UTC().Unix()
	var existingID string
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT id FROM tasks WHERE account_id = ? AND zalo_reminder_id = ? LIMIT 1
	`, accountID, reminderID).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("lookup linked task: %w", err)
	}

	if errors.Is(err, sql.ErrNoRows) {
		if deleted || title == "" {
			return nil, nil
		}
		taskID := uuid.NewV7().String()
		status := "new"
		progress := 0
		if isClosed {
			status = statusDone
			progress = 100
		}
		tx, txErr := s.db.BeginImmediate(ctx)
		if txErr != nil {
			return nil, fmt.Errorf("begin board-to-task insert tx: %w", txErr)
		}
		defer func() { _ = tx.Rollback() }()

		if _, execErr := tx.ExecContext(ctx, `
			INSERT INTO tasks (
				id, account_id, title, description, status, progress_pct, priority,
				requester_uid, assignee_uid, source_thread_id, source_msg_id,
				visibility, zalo_reminder_id, due_at, created_at, updated_at
			) VALUES (?, ?, ?, '', ?, ?, 'medium', '', '', ?, '', 'shared', ?, ?, ?, ?)
		`, taskID, accountID, title, status, progress, threadID, reminderID, startAt, now, now); execErr != nil {
			return nil, fmt.Errorf("insert synced board task: %w", execErr)
		}
		if _, execErr := tx.ExecContext(ctx, `
			INSERT INTO task_updates (id, task_id, author_role, note, progress_pct, created_at)
			VALUES (?, ?, 'ai', 'Synced from Zalo reminder', ?, ?)
		`, uuid.NewV7().String(), taskID, progress, now); execErr != nil {
			return nil, fmt.Errorf("insert synced board task update: %w", execErr)
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return nil, commitErr
		}
		s.db.MarkDirty()
		created, getErr := s.GetTask(ctx, taskID)
		if getErr != nil {
			return nil, getErr
		}
		if s.onUpsert != nil {
			s.onUpsert(ctx, created)
		}
		return &created, nil
	}

	cur, getErr := s.GetTask(ctx, existingID)
	if getErr != nil {
		return nil, getErr
	}
	if deleted {
		if _, execErr := s.db.SQL().ExecContext(ctx, `
			UPDATE tasks SET status = CASE WHEN status = 'done' THEN status ELSE 'archived' END, zalo_reminder_id = '', updated_at = ?
			WHERE id = ? AND account_id = ?
		`, now, cur.ID, accountID); execErr != nil {
			return nil, execErr
		}
		_, _ = s.db.SQL().ExecContext(ctx, `
			INSERT INTO task_updates (id, task_id, author_role, note, progress_pct, created_at)
			VALUES (?, ?, 'ai', 'Zalo reminder removed', ?, ?)
		`, uuid.NewV7().String(), cur.ID, cur.ProgressPct, now)
		s.db.MarkDirty()
		updated, uErr := s.GetTask(ctx, cur.ID)
		if uErr != nil {
			return nil, uErr
		}
		if s.onUpsert != nil {
			s.onUpsert(ctx, updated)
		}
		return &updated, nil
	}

	nextTitle := cur.Title
	if title != "" {
		nextTitle = title
	}
	nextDue := cur.DueAt
	if startAt > 0 {
		nextDue = startAt
	}
	nextStatus := cur.Status
	nextProgress := cur.ProgressPct
	if isClosed && cur.Status != statusDone && cur.Status != statusArchived {
		nextStatus = statusDone
		nextProgress = 100
	}

	if _, execErr := s.db.SQL().ExecContext(ctx, `
		UPDATE tasks SET title = ?, due_at = ?, status = ?, progress_pct = ?, updated_at = ?
		WHERE id = ? AND account_id = ?
	`, nextTitle, nextDue, nextStatus, nextProgress, now, cur.ID, accountID); execErr != nil {
		return nil, execErr
	}
	_, _ = s.db.SQL().ExecContext(ctx, `
		INSERT INTO task_updates (id, task_id, author_role, note, progress_pct, created_at)
		VALUES (?, ?, 'ai', 'Synced from Zalo reminder', ?, ?)
	`, uuid.NewV7().String(), cur.ID, nextProgress, now)
	s.db.MarkDirty()

	updated, uErr := s.GetTask(ctx, cur.ID)
	if uErr != nil {
		return nil, uErr
	}
	if s.onUpsert != nil {
		s.onUpsert(ctx, updated)
	}
	return &updated, nil
}

// MarkOverdueAndList transitions open tasks whose due_at < nowUnix to status='overdue'
// and returns the newly overdue tasks for proactive nudging.
func (s *Service) MarkOverdueAndList(ctx context.Context, nowUnix int64) ([]Task, error) {
	ids, err := s.queryOverdueIDs(ctx, nowUnix)
	if err != nil {
		return nil, err
	}

	var overdue []Task
	status := "overdue"
	note := "Marked overdue by proactive scheduler"
	for _, id := range ids {
		t, err := s.UpdateTask(ctx, id, UpdateInput{
			Status:     &status,
			Note:       &note,
			AuthorRole: "ai",
		})
		if err == nil {
			overdue = append(overdue, t)
		}
	}
	return overdue, nil
}

type taskCandidate struct {
	id          string
	title       string
	dueAt       int64
	priority    string
	progressPct int
}

func (s *Service) queryOpenCandidates(ctx context.Context, accountID, requesterUID, sourceThreadID string) ([]taskCandidate, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT id, title, due_at, priority, progress_pct
		FROM tasks
		WHERE account_id = ?
		  AND requester_uid = ?
		  AND source_thread_id = ?
		  AND status NOT IN ('done', 'archived')
		ORDER BY updated_at DESC
		LIMIT 50
	`, accountID, requesterUID, sourceThreadID)
	if err != nil {
		return nil, fmt.Errorf("query candidate open tasks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var candidates []taskCandidate
	for rows.Next() {
		var c taskCandidate
		if err := rows.Scan(&c.id, &c.title, &c.dueAt, &c.priority, &c.progressPct); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}

func (s *Service) queryOverdueIDs(ctx context.Context, nowUnix int64) ([]string, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT id FROM tasks
		WHERE due_at > 0 AND due_at < ? AND status IN ('new', 'in_progress', 'waiting')
		LIMIT 50
	`, nowUnix)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// QueryTasksNeedingFollowup returns open/overdue tasks eligible for an owner-only progress check-in:
// tasks un-updated for at least staleAfter OR upcoming due within dueWithin (with due_at > nowUnix
// to avoid colliding with newly overdue tasks), while respecting the per-task follow-up cooldown.
func (s *Service) QueryTasksNeedingFollowup(
	ctx context.Context,
	nowUnix int64,
	staleAfter time.Duration,
	cooldown time.Duration,
	dueWithin time.Duration,
) ([]Task, error) {
	staleSec := max(int64(staleAfter.Seconds()), 0)
	cooldownSec := max(int64(cooldown.Seconds()), 0)
	dueSec := max(int64(dueWithin.Seconds()), 0)

	staleCutoff := nowUnix - staleSec
	followupCutoff := nowUnix - cooldownSec
	dueWindowEnd := nowUnix + dueSec

	query := taskSelectFrom + `
		WHERE t.status IN ('new', 'in_progress', 'waiting', 'overdue')
		  AND (t.last_followup_at = 0 OR t.last_followup_at <= ?)
		  AND (t.updated_at <= ? OR (t.due_at > ? AND t.due_at <= ?))
		ORDER BY CASE WHEN t.due_at > 0 THEN 0 ELSE 1 END ASC, t.due_at ASC, t.updated_at ASC
		LIMIT 10
	`
	return s.scanTaskList(ctx, query, followupCutoff, staleCutoff, nowUnix, dueWindowEnd)
}

// MarkFollowupSent persists last_followup_at and increments followup_count after an owner follow-up.
func (s *Service) MarkFollowupSent(ctx context.Context, taskID string, nowUnix int64) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return ErrTaskNotFound
	}
	res, err := s.db.SQL().ExecContext(ctx, `
		UPDATE tasks
		SET last_followup_at = ?, followup_count = followup_count + 1
		WHERE id = ?
	`, nowUnix, taskID)
	if err != nil {
		return fmt.Errorf("mark followup sent: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTaskNotFound
	}
	s.db.MarkDirty()
	return nil
}

// TitlesSemanticallyMatch reports whether two task titles refer to the same underlying deliverable.
func TitlesSemanticallyMatch(a, b string) bool {
	return titlesSemanticallyMatch(a, b)
}

func (s *Service) scanTaskList(ctx context.Context, query string, args ...any) ([]Task, error) {
	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query tasks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Task, 0)
	for rows.Next() {
		var t Task
		if err := rows.Scan(
			&t.ID, &t.AccountID, &t.AccountLabel, &t.Title, &t.Description, &t.Status, &t.ProgressPct,
			&t.Priority, &t.RequesterUID, &t.AssigneeUID, &t.SourceThreadID,
			&t.SourceThreadName, &t.SourceThreadAlias, &t.SourceThreadOriginalName,
			&t.Visibility, &t.ZaloReminderID, &t.ZaloTodoID, &t.DueAt, &t.UpdatedAt, &t.LastFollowupAt, &t.FollowupCount,
		); err != nil {
			return nil, fmt.Errorf("scan task: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func titlesSemanticallyMatch(a, b string) bool {
	na := normalizeTaskText(a)
	nb := normalizeTaskText(b)
	if na == "" || nb == "" {
		return false
	}
	if na == nb || strings.Contains(na, nb) || strings.Contains(nb, na) {
		return true
	}
	ta := strings.Fields(na)
	tb := strings.Fields(nb)
	if len(ta) == 0 || len(tb) == 0 {
		return false
	}
	setA := make(map[string]struct{}, len(ta))
	for _, w := range ta {
		setA[w] = struct{}{}
	}
	shared := 0
	union := len(setA)
	for _, w := range tb {
		if _, ok := setA[w]; ok {
			shared++
		} else {
			union++
		}
	}
	if union == 0 {
		return false
	}
	return float64(shared)/float64(union) >= 0.6
}

func normalizeTaskText(s string) string {
	decomposed := norm.NFD.String(strings.ToLower(strings.TrimSpace(s)))
	var b strings.Builder
	b.Grow(len(decomposed))
	prevSpace := true
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if r == 'đ' {
			r = 'd'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func priorityRank(p string) int {
	switch p {
	case "urgent":
		return 4
	case "high":
		return 3
	case priorityMedium:
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}
