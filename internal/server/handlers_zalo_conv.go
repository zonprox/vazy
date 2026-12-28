package server

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/zalo"
)

func (s *Server) handleSetPinnedConversation(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Pinned bool `json:"pinned"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.SetPinnedConversations(r.Context(), accountID, []string{threadID}, req.Pinned); err != nil {
		s.writeZaloDomainError(w, "pin_failed", err)
		return
	}
	s.broadcastConversationUpdated(accountID, threadID, "pin")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetMutedConversation(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		MuteUntil int64 `json:"mute_until"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var (
		durationSec int64
		action      = 1
	)
	switch {
	case req.MuteUntil == 0:
		durationSec = 0
		action = 3
	case req.MuteUntil < 0:
		durationSec = -1
	default:
		targetSec := req.MuteUntil
		if targetSec > 1_000_000_000_000 {
			targetSec /= 1000
		}
		durationSec = max(targetSec-time.Now().UTC().Unix(), 1)
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	if err := s.zaloMgr.SetMute(r.Context(), accountID, threadID, tt, durationSec, action); err != nil {
		s.writeZaloDomainError(w, "mute_failed", err)
		return
	}
	s.broadcastConversationUpdated(accountID, threadID, "mute")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetUnreadConversation(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Unread bool `json:"unread"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	var err error
	if req.Unread {
		err = s.zaloMgr.AddUnreadMark(r.Context(), accountID, threadID, tt)
	} else {
		err = s.zaloMgr.RemoveUnreadMark(r.Context(), accountID, threadID, tt)
	}
	if err != nil {
		s.writeZaloDomainError(w, "unread_mark_failed", err)
		return
	}
	s.broadcastConversationUpdated(accountID, threadID, "unread")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetArchivedConversation(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Archived bool `json:"archived"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	if err := s.zaloMgr.UpdateArchivedChatList(r.Context(), accountID, threadID, tt, req.Archived); err != nil {
		s.writeZaloDomainError(w, "archive_failed", err)
		return
	}
	s.broadcastConversationUpdated(accountID, threadID, "archive")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetHiddenConversation(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Hidden     bool   `json:"hidden"`
		Pin        string `json:"pin"`
		ThreadType string `json:"thread_type"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, req.ThreadType)
	// Pass PIN purely in-memory to Zalo API; NEVER persist or log req.Pin.
	if err := s.zaloMgr.SetHiddenConversations(r.Context(), accountID, []zalo.HiddenConversation{{ThreadID: threadID, ThreadType: tt}}, req.Hidden, req.Pin); err != nil {
		s.writeZaloDomainError(w, "hide_failed", err)
		return
	}
	s.broadcastConversationUpdated(accountID, threadID, "hide")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetAutoDeleteConversation(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		TTLMs int64 `json:"ttl_ms"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	if err := s.zaloMgr.UpdateAutoDeleteChat(r.Context(), accountID, threadID, tt, req.TTLMs); err != nil {
		s.writeZaloDomainError(w, "auto_delete_failed", err)
		return
	}
	s.broadcastConversationUpdated(accountID, threadID, "auto_delete")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteConversation(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var lastMsgID, lastCliMsgID string
	_ = s.db.SQL().QueryRowContext(r.Context(), `
		SELECT last_msg_id, last_cli_msg_id FROM zalo_conversations WHERE account_id = ? AND thread_id = ?
	`, accountID, threadID).Scan(&lastMsgID, &lastCliMsgID)
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	if err := s.zaloMgr.DeleteChat(r.Context(), accountID, threadID, tt, lastMsgID, lastCliMsgID); err != nil {
		s.writeZaloDomainError(w, "delete_chat_failed", err)
		return
	}
	s.broadcastConversationUpdated(accountID, threadID, "delete")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUpdateHiddenPin(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		OldPin string `json:"old_pin"`
		Pin    string `json:"pin"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Pin) == "" {
		writeError(w, http.StatusBadRequest, "invalid_pin", "pin is required")
		return
	}
	// Pass PIN purely in-memory to Zalo API; NEVER persist or log req.OldPin / req.Pin.
	if err := s.zaloMgr.UpdateHiddenConversPin(r.Context(), accountID, req.OldPin, req.Pin); err != nil {
		s.writeZaloDomainError(w, "update_hidden_pin_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleResetHiddenPin(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.ResetHiddenConversPin(r.Context(), accountID); err != nil {
		s.writeZaloDomainError(w, "reset_hidden_pin_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const keyLabels = "labels"

func (s *Server) refreshLabelsAsync(ctx context.Context, accountID string) {
	if s.zaloMgr == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	fetchCtx, cancel := context.WithTimeout(ctx, presenceLiveFetchTimeout)
	defer cancel()
	_, _ = s.zaloMgr.GetLabelState(fetchCtx, accountID)
}

func (s *Server) loadPersistedLabels(ctx context.Context, accountID string) (zalo.LabelState, int64) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT label_id, text, text_key, color, emoji, offset, conversations_json, version, updated_at
		FROM zalo_labels
		WHERE account_id = ?
		ORDER BY offset ASC, label_id ASC
	`, accountID)
	if err != nil {
		return zalo.LabelState{}, 0
	}
	defer func() { _ = rows.Close() }()
	var (
		state    zalo.LabelState
		newestAt int64
	)
	for rows.Next() {
		var (
			id, text, textKey, color, emoji, convsJSON string
			offset                                     int
			version, updatedAt                         int64
		)
		if rows.Scan(&id, &text, &textKey, &color, &emoji, &offset, &convsJSON, &version, &updatedAt) != nil {
			continue
		}
		if version > state.Version {
			state.Version = version
		}
		if updatedAt > newestAt {
			newestAt = updatedAt
		}
		var convs []string
		if convsJSON != "" && convsJSON != "[]" {
			_ = json.Unmarshal([]byte(convsJSON), &convs)
		}
		if convs == nil {
			convs = []string{}
		}
		state.Labels = append(state.Labels, zalo.LabelInfo{
			ID:            id,
			Text:          text,
			TextKey:       textKey,
			Color:         color,
			Emoji:         emoji,
			Offset:        offset,
			Conversations: convs,
		})
	}
	return state, newestAt
}

func (s *Server) handleListLabels(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	refreshParam := strings.TrimSpace(r.URL.Query().Get("refresh"))
	forceRefresh := refreshParam == "1" || strings.EqualFold(refreshParam, "true")

	persisted, newestAt := s.loadPersistedLabels(r.Context(), accountID)
	if !forceRefresh && len(persisted.Labels) > 0 {
		if (newestAt == 0 || time.Since(time.Unix(newestAt, 0)) > friendsStaleThreshold) && s.bgCtx != nil && s.bgCtx.Err() == nil {
			s.bgWG.Go(func() {
				s.refreshLabelsAsync(s.bgCtx, accountID)
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{keyLabels: toZaloLabelDTOs(persisted)})
		return
	}

	fetchCtx, cancel := context.WithTimeout(r.Context(), presenceLiveFetchTimeout)
	defer cancel()
	state, err := s.zaloMgr.GetLabelState(fetchCtx, accountID)
	if err != nil {
		if len(persisted.Labels) > 0 && !errors.Is(err, zalo.ErrAccountNotFound) {
			s.logger.Warn("live labels refresh failed; serving cached labels", "account_id", accountID, "error", err)
			writeJSON(w, http.StatusOK, map[string]any{keyLabels: toZaloLabelDTOs(persisted)})
			return
		}
		s.writeZaloDomainError(w, "labels_list_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyLabels: toZaloLabelDTOs(state)})
}

func (s *Server) handleUpdateLabels(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Labels []struct {
			ID            int      `json:"id"`
			Text          string   `json:"text"`
			TextKey       string   `json:"text_key"`
			Color         string   `json:"color"`
			Emoji         string   `json:"emoji"`
			Offset        int      `json:"offset"`
			Conversations []string `json:"conversations"`
			Version       int64    `json:"version"`
		} `json:"labels"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var maxVer int64
	items := make([]zalo.LabelInfo, len(req.Labels))
	for i, l := range req.Labels {
		if l.Version > maxVer {
			maxVer = l.Version
		}
		convs := l.Conversations
		if convs == nil {
			convs = []string{}
		}
		items[i] = zalo.LabelInfo{
			ID:            strconv.Itoa(l.ID),
			Text:          l.Text,
			TextKey:       l.TextKey,
			Color:         l.Color,
			Emoji:         l.Emoji,
			Offset:        l.Offset,
			Conversations: convs,
		}
	}
	state := zalo.LabelState{Labels: items, Version: maxVer + 1}
	if err := s.zaloMgr.UpdateLabelState(r.Context(), accountID, state); err != nil {
		s.writeZaloDomainError(w, "labels_update_failed", err)
		return
	}
	s.broadcastConversationUpdated(accountID, "", keyLabels)
	writeJSON(w, http.StatusOK, map[string]any{keyLabels: toZaloLabelDTOs(state)})
}

func toZaloLabelDTOs(state zalo.LabelState) []map[string]any {
	out := make([]map[string]any, len(state.Labels))
	for i, l := range state.Labels {
		idNum, _ := strconv.Atoi(l.ID)
		convs := l.Conversations
		if convs == nil {
			convs = []string{}
		}
		out[i] = map[string]any{
			"id":            idNum,
			keyText:         l.Text,
			"text_key":      l.TextKey,
			"color":         l.Color,
			keyEmoji:        l.Emoji,
			"offset":        l.Offset,
			"conversations": convs,
			"version":       state.Version,
		}
	}
	return out
}

func (s *Server) broadcastConversationUpdated(accountID, threadID, action string) {
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventConvUpdated,
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			paramAccountID: accountID,
			keyThreadID:    threadID,
			keyAction:      action,
		},
	})
}
