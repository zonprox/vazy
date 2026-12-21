package server

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/policy"
	"vazy/internal/task"
	"vazy/internal/zalo"
)

const paramAccountID = "account_id"

// --- Scopes & Personas ---

func (s *Server) handleListScopes(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get(paramAccountID))
	scopes, err := s.policyEng.ListScopes(r.Context(), accountID)
	if err != nil {
		s.writeInternalError(w, "scopes_list_failed", "Failed to load scopes", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scopes": scopes})
}

func (s *Server) handleUpdateScope(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue("thread_id"))
	var req policy.ScopeUpdate
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := s.policyEng.UpsertScope(r.Context(), accountID, threadID, req)
	if err != nil {
		if errors.Is(err, policy.ErrInvalidScope) {
			writeError(w, http.StatusBadRequest, "invalid_scope", err.Error())
			return
		}
		s.writeInternalError(w, "scope_update_failed", "Failed to update scope", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scope": updated})
}

func (s *Server) handleTriggerTakeover(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue("thread_id"))
	var req struct {
		DurationMinutes int `json:"duration_minutes"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if req.DurationMinutes < 0 || req.DurationMinutes > 7*24*60 {
		writeError(w, http.StatusBadRequest, "invalid_duration", "duration_minutes must be between 0 and 10080")
		return
	}
	until, err := s.policyEng.TriggerTakeover(r.Context(), accountID, threadID, "user", time.Duration(req.DurationMinutes)*time.Minute)
	if err != nil {
		writeError(w, http.StatusBadRequest, "takeover_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"takeover_until": until})
}

// --- Unified Inbox ---

func (s *Server) handleListInboxThreads(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get(paramAccountID))
	query := `
		SELECT
			tp.account_id,
			COALESCE(a.label, ''),
			tp.thread_id,
			tp.thread_type,
			COALESCE(NULLIF(tp.display_name, ''), tp.thread_id),
			tp.avatar_url,
			tp.mode,
			tp.takeover_until,
			COALESCE((
				SELECT m.content_text FROM messages m
				WHERE m.account_id = tp.account_id AND m.thread_id = tp.thread_id
				ORDER BY m.sent_at DESC LIMIT 1
			), ''),
			COALESCE((
				SELECT m.sent_at FROM messages m
				WHERE m.account_id = tp.account_id AND m.thread_id = tp.thread_id
				ORDER BY m.sent_at DESC LIMIT 1
			), 0),
			(
				SELECT COUNT(*) FROM approval_queue aq
				WHERE aq.account_id = tp.account_id AND aq.thread_id = tp.thread_id AND aq.status = 'pending'
			)
		FROM thread_policies tp
		LEFT JOIN zalo_accounts a ON a.id = tp.account_id
		WHERE tp.mode != 'ignore'
	`
	var args []any
	if accountID != "" {
		query += ` AND tp.account_id = ?`
		args = append(args, accountID)
	}
	query += ` ORDER BY 10 DESC, tp.updated_at DESC LIMIT 200`

	rows, err := s.db.SQL().QueryContext(r.Context(), query, args...)
	if err != nil {
		s.writeInternalError(w, "inbox_threads_failed", "Failed to load inbox threads", err)
		return
	}
	defer func() { _ = rows.Close() }()

	type threadDTO struct {
		AccountID        string `json:"account_id"`
		AccountLabel     string `json:"account_label"`
		ThreadID         string `json:"thread_id"`
		ThreadType       string `json:"thread_type"`
		DisplayName      string `json:"display_name"`
		AvatarURL        string `json:"avatar_url"`
		Mode             string `json:"mode"`
		TakeoverUntil    int64  `json:"takeover_until"`
		LastMessage      string `json:"last_message"`
		LastSentAt       int64  `json:"last_sent_at"`
		PendingApprovals int    `json:"pending_approvals"`
	}
	threads := make([]threadDTO, 0)
	for rows.Next() {
		var t threadDTO
		if err := rows.Scan(
			&t.AccountID, &t.AccountLabel, &t.ThreadID, &t.ThreadType,
			&t.DisplayName, &t.AvatarURL, &t.Mode, &t.TakeoverUntil,
			&t.LastMessage, &t.LastSentAt, &t.PendingApprovals,
		); err != nil {
			s.writeInternalError(w, "inbox_scan_failed", "Failed to load inbox threads", err)
			return
		}
		threads = append(threads, t)
	}
	if err := rows.Err(); err != nil {
		s.writeInternalError(w, "inbox_threads_failed", "Failed to load inbox threads", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": threads})
}

func (s *Server) handleListThreadMessages(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue("thread_id"))
	scope, found, err := s.policyEng.GetScope(r.Context(), accountID, threadID, "user")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_scope", err.Error())
		return
	}
	if !found || scope.Mode == policy.ModeIgnore {
		writeError(w, http.StatusForbidden, "scope_ignored", "Reading messages is disabled for this thread. Enable it in Scopes first.")
		return
	}
	rows, err := s.db.SQL().QueryContext(r.Context(), `
		SELECT id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name,
		       msg_type, content_text, media_extract, is_self, is_bot_sent, sent_at
		FROM (
			SELECT id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name,
			       msg_type, content_text, media_extract, is_self, is_bot_sent, sent_at
			FROM messages
			WHERE account_id = ? AND thread_id = ?
			ORDER BY sent_at DESC
			LIMIT 200
		)
		ORDER BY sent_at ASC
	`, accountID, threadID)
	if err != nil {
		s.writeInternalError(w, "messages_list_failed", "Failed to load messages", err)
		return
	}
	defer func() { _ = rows.Close() }()

	type msgDTO struct {
		ID           string `json:"id"`
		AccountID    string `json:"account_id"`
		ThreadID     string `json:"thread_id"`
		ZaloMsgID    string `json:"zalo_msg_id"`
		SenderUID    string `json:"sender_uid"`
		SenderName   string `json:"sender_name"`
		MsgType      string `json:"msg_type"`
		ContentText  string `json:"content_text"`
		MediaExtract string `json:"media_extract"`
		IsSelf       bool   `json:"is_self"`
		IsBotSent    bool   `json:"is_bot_sent"`
		SentAt       int64  `json:"sent_at"`
	}
	messages := make([]msgDTO, 0)
	for rows.Next() {
		var m msgDTO
		var isSelf, isBot int
		if err := rows.Scan(
			&m.ID, &m.AccountID, &m.ThreadID, &m.ZaloMsgID, &m.SenderUID, &m.SenderName,
			&m.MsgType, &m.ContentText, &m.MediaExtract, &isSelf, &isBot, &m.SentAt,
		); err != nil {
			s.writeInternalError(w, "messages_scan_failed", "Failed to load messages", err)
			return
		}
		m.IsSelf = isSelf == 1
		m.IsBotSent = isBot == 1
		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		s.writeInternalError(w, "messages_list_failed", "Failed to load messages", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": messages})
}

func (s *Server) handleSendThreadMessage(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue("thread_id"))
	var req struct {
		Text       string `json:"text"`
		QuoteMsgID string `json:"quote_msg_id"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeError(w, http.StatusBadRequest, "empty_text", "Message text must not be empty")
		return
	}

	scope, found, err := s.policyEng.GetScope(r.Context(), accountID, threadID, "user")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_scope", err.Error())
		return
	}
	if !found || scope.Mode == policy.ModeIgnore {
		writeError(w, http.StatusForbidden, "scope_ignored", "Sending messages is disabled for ignored threads. Enable it in Scopes first.")
		return
	}

	zaloMsgID, err := s.zaloMgr.SendText(r.Context(), accountID, zalo.SendTextRequest{
		ThreadID:   threadID,
		ThreadType: scope.ThreadType,
		Text:       text,
		QuoteMsgID: req.QuoteMsgID,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "zalo_send_failed", err.Error())
		return
	}
	if zaloMsgID == "" {
		zaloMsgID = "manual-" + newUUIDv7()
	}

	msgID := newUUIDv7()
	now := time.Now().UTC()
	sentAt := now.UnixMilli()
	res, err := s.db.SQL().ExecContext(r.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, is_self, is_bot_sent, sent_at, created_at)
		VALUES (?, ?, ?, ?, 'self', 'Owner', 'text', ?, 1, 0, ?, ?)
		ON CONFLICT(account_id, zalo_msg_id) DO NOTHING
	`, msgID, accountID, threadID, zaloMsgID, text, sentAt, now.Unix())
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			_, _ = s.db.SQL().ExecContext(r.Context(), `
				INSERT INTO message_fts (msg_id, account_id, thread_id, content_text, media_extract)
				VALUES (?, ?, ?, ?, '')
			`, msgID, accountID, threadID, text)
			s.db.MarkDirty()
		}
	}

	dto := map[string]any{
		"id":            msgID,
		paramAccountID:  accountID,
		"thread_id":     threadID,
		"zalo_msg_id":   zaloMsgID,
		"sender_uid":    "self",
		"sender_name":   "Owner",
		"msg_type":      "text",
		"content_text":  text,
		"media_extract": "",
		"is_self":       true,
		"is_bot_sent":   false,
		"sent_at":       sentAt,
	}

	// Owner manual reply triggers 30m takeover cooldown.
	respPayload := map[string]any{"message": dto}
	if takeoverUntil, takeoverErr := s.policyEng.TriggerTakeover(r.Context(), accountID, threadID, scope.ThreadType, policy.DefaultTakeoverDuration); takeoverErr == nil {
		respPayload["takeover_until"] = takeoverUntil
	} else {
		s.logger.Warn("failed to trigger takeover cooldown after manual message", "account_id", accountID, "thread_id", threadID, "error", takeoverErr)
	}
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "zalo.message",
		AccountID: accountID,
		Timestamp: sentAt,
		Payload:   dto,
	})
	writeJSON(w, http.StatusCreated, respPayload)
}

// --- Approval Queue ---

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get(paramAccountID))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		status = "pending"
	}
	items, err := s.approvals.List(r.Context(), accountID, status)
	if err != nil {
		s.writeInternalError(w, "approvals_list_failed", "Failed to load approvals", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": items})
}

func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		EditedText string `json:"edited_text"`
	}
	if body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1)); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	} else if int64(len(body)) > maxJSONBodyBytes {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body too large")
		return
	} else if len(strings.TrimSpace(string(body))) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}

	item, err := s.approvals.Approve(r.Context(), id, "webui:admin", req.EditedText)
	if err != nil {
		switch {
		case errors.Is(err, approval.ErrApprovalNotFound):
			writeError(w, http.StatusNotFound, "approval_not_found", err.Error())
		case errors.Is(err, approval.ErrAlreadyResolved):
			writeError(w, http.StatusConflict, "approval_already_resolved", err.Error())
		case errors.Is(err, approval.ErrDigestMismatch):
			writeError(w, http.StatusConflict, "approval_digest_mismatch", err.Error())
		default:
			writeError(w, http.StatusBadRequest, "approval_failed", err.Error())
		}
		return
	}
	s.recordAudit(r.Context(), "approval.approved", item.AccountID, "Approved "+item.ShortCode+" ("+item.ActionType+")")
	writeJSON(w, http.StatusOK, map[string]any{"approval": item})
}

func (s *Server) handleReject(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	item, err := s.approvals.Reject(r.Context(), id, "webui:admin")
	if err != nil {
		switch {
		case errors.Is(err, approval.ErrApprovalNotFound):
			writeError(w, http.StatusNotFound, "approval_not_found", err.Error())
		case errors.Is(err, approval.ErrAlreadyResolved):
			writeError(w, http.StatusConflict, "approval_already_resolved", err.Error())
		default:
			writeError(w, http.StatusBadRequest, "reject_failed", err.Error())
		}
		return
	}
	s.recordAudit(r.Context(), "approval.rejected", item.AccountID, "Rejected "+item.ShortCode)
	writeJSON(w, http.StatusOK, map[string]any{"approval": item})
}

// --- Task Hub ---

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get(paramAccountID))
	tasks, err := s.tasks.ListTasks(r.Context(), accountID)
	if err != nil {
		s.writeInternalError(w, "tasks_list_failed", "Failed to load tasks", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccountID      string `json:"account_id"`
		Title          string `json:"title"`
		Description    string `json:"description"`
		Priority       string `json:"priority"`
		Visibility     string `json:"visibility"`
		DueAt          int64  `json:"due_at"`
		SourceThreadID string `json:"source_thread_id"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	created, err := s.tasks.CreateTask(r.Context(), task.CreateInput{
		AccountID:      req.AccountID,
		Title:          req.Title,
		Description:    req.Description,
		Priority:       req.Priority,
		Visibility:     req.Visibility,
		DueAt:          req.DueAt,
		SourceThreadID: req.SourceThreadID,
		AuthorRole:     "owner",
	})
	if err != nil {
		if errors.Is(err, task.ErrInvalidTask) {
			writeError(w, http.StatusBadRequest, "invalid_task", err.Error())
			return
		}
		s.writeInternalError(w, "task_create_failed", "Failed to create task", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"task": created})
}

func (s *Server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
		Status      *string `json:"status"`
		ProgressPct *int    `json:"progress_pct"`
		Priority    *string `json:"priority"`
		Visibility  *string `json:"visibility"`
		DueAt       *int64  `json:"due_at"`
		Note        *string `json:"note"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := s.tasks.UpdateTask(r.Context(), id, task.UpdateInput{
		Title:       req.Title,
		Description: req.Description,
		Status:      req.Status,
		ProgressPct: req.ProgressPct,
		Priority:    req.Priority,
		Visibility:  req.Visibility,
		DueAt:       req.DueAt,
		Note:        req.Note,
		AuthorRole:  "owner",
	})
	if err != nil {
		switch {
		case errors.Is(err, task.ErrTaskNotFound):
			writeError(w, http.StatusNotFound, "task_not_found", err.Error())
		case errors.Is(err, task.ErrInvalidTask):
			writeError(w, http.StatusBadRequest, "invalid_task", err.Error())
		default:
			s.writeInternalError(w, "task_update_failed", "Failed to update task", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": updated})
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.tasks.DeleteTask(r.Context(), id); err != nil {
		if errors.Is(err, task.ErrTaskNotFound) {
			writeError(w, http.StatusNotFound, "task_not_found", err.Error())
			return
		}
		s.writeInternalError(w, "task_delete_failed", "Failed to delete task", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Knowledge Base & Assistant Studio ---

func (s *Server) handleListKBDocuments(w http.ResponseWriter, r *http.Request) {
	docs, err := s.agent.ListKBDocuments(r.Context())
	if err != nil {
		s.writeInternalError(w, "kb_list_failed", "Failed to load knowledge base documents", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
}

func (s *Server) handleCreateKBDocument(w http.ResponseWriter, r *http.Request) {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxMultipartBytes)
		if err := r.ParseMultipartForm(maxMultipartBytes); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_multipart", err.Error())
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		file, hdr, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "missing_file", "Multipart form field 'file' is required")
			return
		}
		defer func() { _ = file.Close() }()

		data, err := io.ReadAll(io.LimitReader(file, maxMultipartBytes))
		if err != nil {
			writeError(w, http.StatusBadRequest, "read_file_failed", err.Error())
			return
		}
		title := strings.TrimSpace(r.FormValue("title"))
		if title == "" {
			title = hdr.Filename
		}
		var acctPtr *string
		if aid := strings.TrimSpace(r.FormValue(paramAccountID)); aid != "" {
			acctPtr = &aid
		}
		doc, err := s.agent.IndexKBDocument(r.Context(), acctPtr, title, "upload", string(data))
		if err != nil {
			writeError(w, http.StatusBadRequest, "kb_index_failed", err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"document": doc})
		return
	}

	var req struct {
		Title       string  `json:"title"`
		AccountID   *string `json:"account_id"`
		ContentText string  `json:"content_text"`
		SourceType  string  `json:"source_type"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	doc, err := s.agent.IndexKBDocument(r.Context(), req.AccountID, req.Title, req.SourceType, req.ContentText)
	if err != nil {
		writeError(w, http.StatusBadRequest, "kb_index_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"document": doc})
}

func (s *Server) handleDeleteKBDocument(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.agent.DeleteKBDocument(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "kb_not_found", "Document not found")
			return
		}
		s.writeInternalError(w, "kb_delete_failed", "Failed to delete knowledge base document", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAssistantChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccountID string `json:"account_id"`
		Prompt    string `json:"prompt"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	reply, traces, err := s.agent.StudioChat(r.Context(), req.AccountID, req.Prompt)
	if err != nil {
		if errors.Is(err, ai.ErrNoProviderConfigured) {
			writeError(w, http.StatusServiceUnavailable, "ai_not_configured", "Configure and enable an AI provider in Settings first.")
			return
		}
		writeError(w, http.StatusBadRequest, "assistant_failed", err.Error())
		return
	}
	if traces == nil {
		traces = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reply":       reply,
		"tool_traces": traces,
	})
}
