package server

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"vazy/internal/storage"
	"vazy/internal/zalo"
)

const keyStats = "stats"

func (s *Server) handleGetStorageSettings(w http.ResponseWriter, r *http.Request) {
	if s.storageSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "storage_unavailable", "Storage service unavailable")
		return
	}
	st, err := s.storageSvc.GetSettings(r.Context())
	if err != nil {
		s.writeInternalError(w, "storage_settings_get_failed", "Failed to load storage settings", err)
		return
	}
	stats, err := s.storageSvc.GetStats(r.Context())
	if err != nil {
		s.writeInternalError(w, "storage_stats_failed", "Failed to load storage statistics", err)
		return
	}
	ar, err := s.storageSvc.GetAntiRecallSettings(r.Context(), "*")
	if err != nil {
		s.writeInternalError(w, "anti_recall_settings_failed", "Failed to load anti-recall settings", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		keySettings:   st,
		keyStats:      stats,
		"anti_recall": ar,
	})
}

func (s *Server) handleUpdateStorageSettings(w http.ResponseWriter, r *http.Request) {
	if s.storageSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "storage_unavailable", "Storage service unavailable")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if len(body) > maxJSONBodyBytes {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body too large")
		return
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		writeError(w, http.StatusBadRequest, "invalid_json", "empty request body")
		return
	}

	nextSettings, err := s.storageSvc.GetSettings(r.Context())
	if err != nil {
		s.writeInternalError(w, "storage_settings_get_failed", "Failed to load storage settings", err)
		return
	}
	nextAR, err := s.storageSvc.GetAntiRecallSettings(r.Context(), "*")
	if err != nil {
		s.writeInternalError(w, "anti_recall_settings_failed", "Failed to load anti-recall settings", err)
		return
	}

	var envelope struct {
		Settings   *jsontext.Value `json:"settings"`
		AntiRecall *jsontext.Value `json:"anti_recall"`
	}
	if err := json.Unmarshal([]byte(trimmed), &envelope); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	if envelope.Settings != nil && len(*envelope.Settings) > 0 {
		if err := json.Unmarshal(*envelope.Settings, &nextSettings); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	} else {
		if err := json.Unmarshal([]byte(trimmed), &nextSettings); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}

	hasARUpdate := envelope.AntiRecall != nil && len(*envelope.AntiRecall) > 0
	if hasARUpdate {
		if err := json.Unmarshal(*envelope.AntiRecall, &nextAR); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
		nextAR.AccountID = "*"
	}

	if err := storage.ValidateStorageSettings(nextSettings); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_storage_settings", err.Error())
		return
	}

	savedSettings, err := s.storageSvc.UpdateSettings(r.Context(), nextSettings)
	if err != nil {
		if errors.Is(err, storage.ErrInvalidStorageSettings) {
			writeError(w, http.StatusBadRequest, "invalid_storage_settings", err.Error())
			return
		}
		s.writeInternalError(w, "storage_settings_update_failed", "Failed to update storage settings", err)
		return
	}

	s.ApplyStorageSettings(savedSettings)

	savedAR := nextAR
	if hasARUpdate {
		savedAR, err = s.storageSvc.UpdateAntiRecallSettings(r.Context(), nextAR)
		if err != nil {
			s.writeInternalError(w, "anti_recall_update_failed", "Failed to update anti-recall settings", err)
			return
		}
	}

	stats, err := s.storageSvc.GetStats(r.Context())
	if err != nil {
		s.writeInternalError(w, "storage_stats_failed", "Failed to load storage statistics", err)
		return
	}

	s.recordAudit(r.Context(), "settings.storage.updated", "", "Updated storage, cache, and retention settings")
	writeJSON(w, http.StatusOK, map[string]any{
		keySettings:   savedSettings,
		keyStats:      stats,
		"anti_recall": savedAR,
	})
}

func (s *Server) handleCleanupStorage(w http.ResponseWriter, r *http.Request) {
	if s.storageSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "storage_unavailable", "Storage service unavailable")
		return
	}
	var req storage.CleanupRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Trigger) == "" {
		req.Trigger = storage.TriggerManualUI
	}

	res, err := s.storageSvc.RunCleanup(r.Context(), req)
	if err != nil {
		if errors.Is(err, storage.ErrInvalidCleanupRequest) {
			writeError(w, http.StatusBadRequest, "invalid_cleanup_request", err.Error())
			return
		}
		s.writeInternalError(w, "storage_cleanup_failed", "Failed to run storage cleanup", err)
		return
	}
	if !req.DryRun {
		s.recordAudit(r.Context(), "settings.storage.cleanup", "", "Executed storage cleanup ("+res.Trigger+")")
	}

	stats, err := s.storageSvc.GetStats(r.Context())
	if err != nil {
		s.writeInternalError(w, "storage_stats_failed", "Failed to load storage statistics", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": res,
		keyStats: stats,
	})
}

type recalledMsgRow struct {
	id, aid, tid, zMsgID, cliMsgID, senderUID, senderName string
	msgType, contentText, mediaExtract                    string
	isSelf, isBot, isRecalled, recallPreserved            int
	isDeletedLocal, isPinned                              int
	sentAt, recalledAt, ttlMs                             int64
	recalledBy                                            string
	urgency                                               int
	replyToMsgID, replyQuoteJSON, mentionsJSON            string
	stylesJSON, attsJSON, rawMetaJSON, reactsJSON         string
	deliveryStatus, seenByJSON, ownUID                    string
}

func (s *Server) queryRecalledMessagesRaw(ctx context.Context, accountID, threadID string, limit int) ([]recalledMsgRow, map[string][]string, map[string][]string, error) {
	query := `
		SELECT m.id, m.account_id, m.thread_id, m.zalo_msg_id, m.cli_msg_id, m.sender_uid, m.sender_name,
		       m.msg_type, m.content_text, m.media_extract, m.is_self, m.is_bot_sent, m.sent_at,
		       m.reply_to_msg_id, m.reply_quote_json, m.mentions_json, m.styles_json,
		       m.attachments_json, m.raw_meta_json, m.reactions_json,
		       m.is_recalled, m.recalled_at, m.recalled_by, m.recall_preserved,
		       m.is_deleted_local, m.is_pinned, m.delivery_status, m.seen_by_json, m.ttl_ms, m.urgency,
		       COALESCE(za.zalo_uid, '')
		FROM messages m
		LEFT JOIN zalo_accounts za ON za.id = m.account_id
		WHERE m.is_recalled = 1 AND m.is_deleted_local = 0
	`
	var args []any
	if accountID != "" {
		query += ` AND m.account_id = ?`
		args = append(args, accountID)
	}
	if threadID != "" {
		query += ` AND m.thread_id = ?`
		args = append(args, threadID)
	}
	query += ` ORDER BY m.recalled_at DESC, m.sent_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, nil, err
	}
	defer func() { _ = rows.Close() }()

	var scanned []recalledMsgRow
	msgIDsByAcct := make(map[string][]string)
	uidsByAcct := make(map[string][]string)

	for rows.Next() {
		var m recalledMsgRow
		if scanErr := rows.Scan(
			&m.id, &m.aid, &m.tid, &m.zMsgID, &m.cliMsgID, &m.senderUID, &m.senderName,
			&m.msgType, &m.contentText, &m.mediaExtract, &m.isSelf, &m.isBot, &m.sentAt,
			&m.replyToMsgID, &m.replyQuoteJSON, &m.mentionsJSON, &m.stylesJSON,
			&m.attsJSON, &m.rawMetaJSON, &m.reactsJSON,
			&m.isRecalled, &m.recalledAt, &m.recalledBy, &m.recallPreserved,
			&m.isDeletedLocal, &m.isPinned, &m.deliveryStatus, &m.seenByJSON, &m.ttlMs, &m.urgency,
			&m.ownUID,
		); scanErr != nil {
			return nil, nil, nil, scanErr
		}
		if zalo.IsControlMessage(m.msgType, m.contentText) {
			continue
		}
		scanned = append(scanned, m)
		msgIDsByAcct[m.aid] = append(msgIDsByAcct[m.aid], m.id)
		if m.isSelf == 0 && m.senderUID != "" {
			uidsByAcct[m.aid] = append(uidsByAcct[m.aid], m.senderUID)
		}
	}
	return scanned, msgIDsByAcct, uidsByAcct, rows.Err()
}

func (s *Server) handleListRecalledMessages(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get(paramAccountID))
	threadID := strings.TrimSpace(r.URL.Query().Get(keyThreadID))
	if accountID != "" && !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	limit := 30
	if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
		parsed, err := strconv.Atoi(rawLim)
		if err != nil || parsed <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be a positive integer")
			return
		}
		limit = min(parsed, 100)
	}

	scanned, msgIDsByAcct, uidsByAcct, err := s.queryRecalledMessagesRaw(r.Context(), accountID, threadID, limit)
	if err != nil {
		s.writeInternalError(w, "recalled_list_failed", "Failed to load recalled messages", err)
		return
	}

	blobsByAcct := make(map[string]map[string]messageBlobLookup, len(msgIDsByAcct))
	contactsByAcct := make(map[string]map[string]contactNameEntry, len(uidsByAcct))
	for aid, ids := range msgIDsByAcct {
		blobsByAcct[aid] = s.batchLoadMessageBlobs(r.Context(), aid, ids)
	}
	for aid, uids := range uidsByAcct {
		contactsByAcct[aid] = s.loadContactNamesForUIDs(r.Context(), aid, uids)
	}

	out := make([]map[string]any, 0, len(scanned))
	for _, m := range scanned {
		dto := s.buildMessageDTO(
			m.id, m.aid, m.tid, m.zMsgID, m.cliMsgID, m.senderUID, m.senderName,
			m.msgType, m.contentText, m.mediaExtract, m.isSelf == 1, m.isBot == 1, m.sentAt,
			m.replyToMsgID, m.replyQuoteJSON, m.mentionsJSON, m.stylesJSON,
			m.attsJSON, m.rawMetaJSON, m.reactsJSON,
			m.isRecalled == 1, m.recalledAt, m.recalledBy, m.recallPreserved == 1,
			m.isDeletedLocal == 1, m.isPinned == 1,
			m.deliveryStatus, m.seenByJSON, m.ttlMs, m.urgency, m.ownUID,
			blobsByAcct[m.aid][m.id],
		)
		if m.isSelf == 0 {
			applyContactNamesToMessage(dto, m.senderUID, m.senderName, contactsByAcct[m.aid])
		}
		out = append(out, dto)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyMessages: out})
}
