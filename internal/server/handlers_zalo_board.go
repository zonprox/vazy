package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/zalo"
)

const (
	detailBgRefreshCooldown = 30 * time.Second
	detailBgRefreshTimeout  = 15 * time.Second
)

type detailRefreshKey struct {
	account string
	thread  string
	section string
}

func parseDetailQueryFlags(r *http.Request) (cachedOnly bool, forceRefresh bool) {
	q := r.URL.Query()
	c := strings.TrimSpace(q.Get("cached_only"))
	rf := strings.TrimSpace(q.Get("refresh"))
	return c == "1" || strings.EqualFold(c, "true"), rf == "1" || strings.EqualFold(rf, "true")
}

func (s *Server) triggerDetailBgRefresh(parentCtx context.Context, accountID, threadID, section string, fn func(ctx context.Context)) {
	if s == nil || s.bgCtx == nil || s.bgCtx.Err() != nil {
		return
	}
	key := detailRefreshKey{
		account: strings.TrimSpace(accountID),
		thread:  strings.TrimSpace(threadID),
		section: section,
	}
	now := time.Now()

	s.detailRefreshMu.Lock()
	if s.detailRefreshInFlight == nil {
		s.detailRefreshInFlight = make(map[detailRefreshKey]bool)
	}
	if s.detailRefreshLastAt == nil {
		s.detailRefreshLastAt = make(map[detailRefreshKey]time.Time)
	}
	if s.detailRefreshInFlight[key] {
		s.detailRefreshMu.Unlock()
		return
	}
	if last, ok := s.detailRefreshLastAt[key]; ok && now.Sub(last) < detailBgRefreshCooldown {
		s.detailRefreshMu.Unlock()
		return
	}
	if len(s.detailRefreshLastAt) > 512 {
		for k, ts := range s.detailRefreshLastAt {
			if now.Sub(ts) > 5*time.Minute && !s.detailRefreshInFlight[k] {
				delete(s.detailRefreshLastAt, k)
			}
		}
	}
	s.detailRefreshInFlight[key] = true
	s.detailRefreshLastAt[key] = now
	s.detailRefreshMu.Unlock()

	detached := context.WithoutCancel(parentCtx)
	s.bgWG.Go(func() {
		defer func() {
			s.detailRefreshMu.Lock()
			delete(s.detailRefreshInFlight, key)
			s.detailRefreshMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(detached, detailBgRefreshTimeout)
		defer cancel()
		stop := s.onShutdown(cancel)
		defer stop()
		if ctx.Err() != nil {
			return
		}
		fn(ctx)
	})
}

func (s *Server) loadPersistedBoards(ctx context.Context, accountID, threadID string) ([]map[string]any, string, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT account_id, thread_id, board_id, board_type, title, creator_uid,
		       is_pinned, is_closed, start_at, repeat_mode, payload_json, updated_at
		FROM zalo_boards
		WHERE account_id = ? AND thread_id = ?
		ORDER BY is_pinned DESC, updated_at DESC, board_id ASC
		LIMIT 100
	`, accountID, threadID)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = rows.Close() }()

	out := make([]map[string]any, 0)
	fpHash := sha256.New()
	for rows.Next() {
		var (
			aid, tid, bid, btype, title, creator, payloadJSON string
			isPinned, isClosed, repeatMode                    int
			startAt, updatedAt                                int64
		)
		if err := rows.Scan(&aid, &tid, &bid, &btype, &title, &creator, &isPinned, &isClosed, &startAt, &repeatMode, &payloadJSON, &updatedAt); err != nil {
			return nil, "", err
		}
		var payload map[string]any
		if json.Unmarshal([]byte(payloadJSON), &payload) != nil || payload == nil {
			payload = map[string]any{}
		}
		_, _ = fpHash.Write([]byte(bid + "\x00" + btype + "\x00" + title + "\x00" + creator + "\x00" +
			strconv.Itoa(isPinned) + "\x00" + strconv.Itoa(isClosed) + "\x00" +
			strconv.FormatInt(startAt, 10) + "\x00" + strconv.Itoa(repeatMode) + "\x00" + payloadJSON + "\n"))
		out = append(out, map[string]any{
			paramAccountID: aid,
			keyThreadID:    tid,
			keyBoardID:     bid,
			keyBoardType:   btype,
			keyTitle:       title,
			keyCreatorUID:  creator,
			keyIsPinned:    isPinned == 1,
			keyIsClosed:    isClosed == 1,
			keyStartAt:     startAt,
			keyRepeatMode:  repeatMode,
			keyPayload:     payload,
			keyUpdatedAt:   updatedAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	return out, hex.EncodeToString(fpHash.Sum(nil)), nil
}

func (s *Server) handleListBoards(w http.ResponseWriter, r *http.Request) {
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

	cachedOnly, forceRefresh := parseDetailQueryFlags(r)
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	fetchUpstream := func(ctx context.Context) {
		if tt == threadTypeGroup {
			if _, err := s.zaloMgr.GetBoardList(ctx, accountID, threadID); err != nil {
				s.logger.Debug("GetBoardList upstream fallback to DB", paramAccountID, accountID, keyThreadID, threadID, "error", err)
			}
			return
		}
		if _, err := s.zaloMgr.GetFriendBoardList(ctx, accountID, threadID); err != nil {
			s.logger.Debug("GetFriendBoardList upstream fallback to DB", paramAccountID, accountID, keyThreadID, threadID, "error", err)
		}
		if _, err := s.zaloMgr.GetReminders(ctx, accountID, threadID, threadTypeUser); err != nil {
			s.logger.Debug("GetReminders upstream fallback to DB", paramAccountID, accountID, keyThreadID, threadID, "error", err)
		}
	}

	if !forceRefresh {
		persisted, beforeFP, err := s.loadPersistedBoards(r.Context(), accountID, threadID)
		if err != nil {
			if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
				s.logger.Debug("boards list canceled by client", paramAccountID, accountID, keyThreadID, threadID, "error", err)
				return
			}
			s.writeInternalError(w, "boards_list_failed", "Failed to load boards", err)
			return
		}
		if cachedOnly || len(persisted) > 0 {
			if !cachedOnly {
				s.triggerDetailBgRefresh(r.Context(), accountID, threadID, "boards", func(ctx context.Context) {
					fetchUpstream(ctx)
					if _, afterFP, aErr := s.loadPersistedBoards(ctx, accountID, threadID); aErr == nil && afterFP != beforeFP {
						s.broadcastBoardUpdated(accountID, threadID, "refresh")
					}
				})
			}
			writeJSON(w, http.StatusOK, map[string]any{"boards": persisted})
			return
		}
	}

	fetchUpstream(r.Context())

	if r.Context().Err() != nil {
		s.logger.Debug("boards list canceled before DB read", paramAccountID, accountID, keyThreadID, threadID, "error", r.Context().Err())
		return
	}

	out, _, err := s.loadPersistedBoards(r.Context(), accountID, threadID)
	if err != nil {
		if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
			s.logger.Debug("boards list canceled by client", paramAccountID, accountID, keyThreadID, threadID, "error", err)
			return
		}
		s.writeInternalError(w, "boards_list_failed", "Failed to load boards", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"boards": out})
}

func (s *Server) handleSetMessagePinned(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	rawMsgID := strings.TrimSpace(r.PathValue("mid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if threadID == "" || rawMsgID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "thread_id and message_id are required")
		return
	}
	var req struct {
		Pinned bool `json:"pinned"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var (
		rowID, zaloMsgID, cliMsgID, contentText, msgType string
	)
	if err := s.db.SQL().QueryRowContext(r.Context(), `
		SELECT id, zalo_msg_id, cli_msg_id, content_text, msg_type
		FROM messages
		WHERE account_id = ? AND thread_id = ?
		  AND (id = ? OR zalo_msg_id = ? OR cli_msg_id = ?)
		LIMIT 1
	`, accountID, threadID, rawMsgID, rawMsgID, rawMsgID).Scan(&rowID, &zaloMsgID, &cliMsgID, &contentText, &msgType); err != nil {
		writeError(w, http.StatusNotFound, "message_not_found", "Message not found")
		return
	}

	targetMsgID := zaloMsgID
	if targetMsgID == "" {
		targetMsgID = rowID
	}
	boardID := "pin-" + targetMsgID
	now := time.Now().UTC().Unix()
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	upstreamFallback := false

	if req.Pinned {
		title := strings.TrimSpace(contentText)
		if title == "" {
			title = "[" + msgType + "]"
		}
		if len([]rune(title)) > 160 {
			title = string([]rune(title)[:160])
		}
		if s.zaloMgr != nil {
			if tt == threadTypeGroup {
				if noteID, noteErr := s.zaloMgr.CreateNote(r.Context(), accountID, threadID, title, true); noteErr == nil && noteID != "" {
					boardID = noteID
				} else if noteErr != nil {
					upstreamFallback = true
					s.logger.Debug("CreateNote for pinned group message failed; persisting local pin", paramAccountID, accountID, keyThreadID, threadID, "error", noteErr)
				}
			} else {
				if friendBoardID, pinErr := s.zaloMgr.CreateFriendPin(r.Context(), accountID, zalo.FriendPinInput{
					FriendUID:   threadID,
					MsgID:       targetMsgID,
					CliMsgID:    cliMsgID,
					GlobalMsgID: zaloMsgID,
					MsgType:     msgType,
					Title:       title,
				}); pinErr == nil && friendBoardID != "" {
					boardID = friendBoardID
				} else if pinErr != nil {
					upstreamFallback = true
					s.logger.Debug("CreateFriendPin for pinned 1-1 message failed; persisting local pin", paramAccountID, accountID, keyThreadID, threadID, "error", pinErr)
				}
			}
		}

		payloadBytes, _ := json.Marshal(map[string]any{
			"msg_id":        targetMsgID,
			"global_msg_id": zaloMsgID,
			"cli_msg_id":    cliMsgID,
			"row_id":        rowID,
		})
		tx, txErr := s.db.BeginImmediate(r.Context())
		if txErr != nil {
			s.writeInternalError(w, "pin_message_failed", "Failed to update message pin state", txErr)
			return
		}
		defer func() { _ = tx.Rollback() }()

		if _, err := tx.ExecContext(r.Context(), `
			UPDATE messages SET is_pinned = 1
			WHERE id = ? AND account_id = ?
		`, rowID, accountID); err != nil {
			s.writeInternalError(w, "pin_message_failed", "Failed to update message pin state", err)
			return
		}
		if _, err := tx.ExecContext(r.Context(), `
			INSERT INTO zalo_boards (
				account_id, thread_id, board_id, board_type, title, creator_uid,
				is_pinned, is_closed, start_at, repeat_mode, payload_json, updated_at
			) VALUES (?, ?, ?, 'pinned_msg', ?, 'self', 1, 0, 0, 0, ?, ?)
			ON CONFLICT(account_id, thread_id, board_id) DO UPDATE SET
				board_type = 'pinned_msg',
				title = excluded.title,
				is_pinned = 1,
				payload_json = excluded.payload_json,
				updated_at = excluded.updated_at
		`, accountID, threadID, boardID, title, string(payloadBytes), now); err != nil {
			s.writeInternalError(w, "pin_message_failed", "Failed to persist pinned board item", err)
			return
		}
		if err := tx.Commit(); err != nil {
			s.writeInternalError(w, "pin_message_failed", "Failed to commit message pin state", err)
			return
		}
	} else {
		toClear := s.findMatchingPinnedBoardIDs(r.Context(), accountID, threadID, boardID, rowID, zaloMsgID, cliMsgID, contentText)
		if s.zaloMgr != nil {
			serverBoardIDs := make([]string, 0, len(toClear))
			for _, bid := range toClear {
				if bid != "" && !strings.HasPrefix(bid, "pin-") {
					serverBoardIDs = append(serverBoardIDs, bid)
				}
			}
			if tt == threadTypeGroup {
				for _, bid := range serverBoardIDs {
					if unpinErr := s.zaloMgr.UnpinGroupMessage(r.Context(), accountID, threadID, bid); unpinErr != nil {
						upstreamFallback = true
						s.logger.Debug("UnpinGroupMessage failed; clearing local pin", paramAccountID, accountID, keyThreadID, threadID, keyBoardID, bid, "error", unpinErr)
					}
				}
			} else if len(serverBoardIDs) > 0 {
				if unpinErr := s.zaloMgr.UnpinFriendMessages(r.Context(), accountID, threadID, serverBoardIDs); unpinErr != nil {
					upstreamFallback = true
					s.logger.Debug("UnpinFriendMessages failed; clearing local pin", paramAccountID, accountID, keyThreadID, threadID, "error", unpinErr)
				}
			}
		}

		tx, txErr := s.db.BeginImmediate(r.Context())
		if txErr != nil {
			s.writeInternalError(w, "pin_message_failed", "Failed to update message pin state", txErr)
			return
		}
		defer func() { _ = tx.Rollback() }()

		if _, err := tx.ExecContext(r.Context(), `
			UPDATE messages SET is_pinned = 0
			WHERE id = ? AND account_id = ?
		`, rowID, accountID); err != nil {
			s.writeInternalError(w, "pin_message_failed", "Failed to update message pin state", err)
			return
		}
		for _, bid := range toClear {
			_, _ = tx.ExecContext(r.Context(), `
				DELETE FROM zalo_boards WHERE account_id = ? AND thread_id = ? AND board_id = ? AND board_type = 'pinned_msg'
			`, accountID, threadID, bid)
			_, _ = tx.ExecContext(r.Context(), `
				UPDATE zalo_boards SET is_pinned = 0, updated_at = ?
				WHERE account_id = ? AND thread_id = ? AND board_id = ?
			`, now, accountID, threadID, bid)
		}
		if err := tx.Commit(); err != nil {
			s.writeInternalError(w, "pin_message_failed", "Failed to commit message unpin state", err)
			return
		}
	}
	s.db.MarkDirty()

	s.broadcastBoardUpdated(accountID, threadID, "pinned_msg")
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      wsEventMessageUpdated,
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			keyThreadID:  threadID,
			keyZaloMsgID: targetMsgID,
			keyAction:    "pin",
			keyIsPinned:  req.Pinned,
		},
	})
	resp := map[string]any{
		"ok":        true,
		keyIsPinned: req.Pinned,
		"board_id":  boardID,
	}
	if upstreamFallback {
		resp["zalo_sync_fallback"] = true
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) findMatchingPinnedBoardIDs(
	ctx context.Context,
	accountID, threadID, boardID, rowID, zaloMsgID, cliMsgID, contentText string,
) []string {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT board_id, board_type, title, payload_json
		FROM zalo_boards
		WHERE account_id = ? AND thread_id = ? AND (is_pinned = 1 OR board_type = 'pinned_msg')
	`, accountID, threadID)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()

	var toClear []string
	for rows.Next() {
		var bid, btype, btitle, pjson string
		if rows.Scan(&bid, &btype, &btitle, &pjson) != nil {
			continue
		}
		if bid == boardID || boardPayloadMatchesMessage(pjson, rowID, zaloMsgID, cliMsgID) || (btype == "pinned_msg" && strings.TrimSpace(contentText) != "" && strings.TrimSpace(btitle) == strings.TrimSpace(contentText)) {
			toClear = append(toClear, bid)
		}
	}
	return toClear
}

func boardPayloadMatchesMessage(payloadJSON, rowID, zaloMsgID, cliMsgID string) bool {
	if payloadJSON == "" || payloadJSON == "{}" {
		return false
	}
	var p struct {
		MsgID       string `json:"msg_id"`
		GlobalMsgID string `json:"global_msg_id"`
		CliMsgID    string `json:"cli_msg_id"`
		RowID       string `json:"row_id"`
	}
	if json.Unmarshal([]byte(payloadJSON), &p) != nil {
		return false
	}
	if rowID != "" && p.RowID == rowID {
		return true
	}
	if zaloMsgID != "" && (p.MsgID == zaloMsgID || p.GlobalMsgID == zaloMsgID) {
		return true
	}
	if cliMsgID != "" && p.CliMsgID == cliMsgID {
		return true
	}
	return false
}

func (s *Server) handleCreateNote(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Title  string `json:"title"`
		PinAct bool   `json:"pin_act"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		writeError(w, http.StatusBadRequest, "invalid_title", "title is required")
		return
	}
	noteID, err := s.zaloMgr.CreateNote(r.Context(), accountID, groupID, req.Title, req.PinAct)
	if err != nil {
		s.writeZaloDomainError(w, "create_note_failed", err)
		return
	}
	s.broadcastBoardUpdated(accountID, groupID, keyNote)
	writeJSON(w, http.StatusCreated, map[string]any{
		"board": map[string]any{
			paramAccountID: accountID,
			keyThreadID:    groupID,
			keyBoardID:     noteID,
			keyBoardType:   keyNote,
			keyTitle:       req.Title,
			keyCreatorUID:  keySelf,
			keyIsPinned:    req.PinAct,
			keyIsClosed:    false,
			keyStartAt:     0,
			keyRepeatMode:  0,
			keyPayload:     map[string]any{},
			keyUpdatedAt:   time.Now().UTC().Unix(),
		},
	})
}

func (s *Server) handleEditNote(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	noteID := strings.TrimSpace(r.PathValue("nid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Title  string `json:"title"`
		PinAct bool   `json:"pin_act"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.EditNote(r.Context(), accountID, groupID, noteID, req.Title, req.PinAct); err != nil {
		s.writeZaloDomainError(w, "edit_note_failed", err)
		return
	}
	s.broadcastBoardUpdated(accountID, groupID, keyNote)
	writeJSON(w, http.StatusOK, map[string]any{
		"board": map[string]any{
			paramAccountID: accountID,
			keyThreadID:    groupID,
			keyBoardID:     noteID,
			keyBoardType:   keyNote,
			keyTitle:       req.Title,
			keyCreatorUID:  keySelf,
			keyIsPinned:    req.PinAct,
			keyIsClosed:    false,
			keyStartAt:     0,
			keyRepeatMode:  0,
			keyPayload:     map[string]any{},
			keyUpdatedAt:   time.Now().UTC().Unix(),
		},
	})
}

func (s *Server) handleCreatePoll(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Question          string   `json:"question"`
		Options           []string `json:"options"`
		AllowMultiChoices bool     `json:"allow_multi_choices"`
		AllowAddNewOption bool     `json:"allow_add_new_option"`
		HideVotePreview   bool     `json:"hide_vote_preview"`
		IsAnonymous       bool     `json:"is_anonymous"`
		ExpiredTime       int64    `json:"expired_time"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	pollID, err := s.zaloMgr.CreatePollWithOptions(r.Context(), accountID, zalo.CreatePollRequest{
		GroupID:           groupID,
		Question:          req.Question,
		Options:           req.Options,
		AllowMultiChoices: req.AllowMultiChoices,
		AllowAddNewOption: req.AllowAddNewOption,
		HideVotePreview:   req.HideVotePreview,
		IsAnonymous:       req.IsAnonymous,
		ExpiredTime:       req.ExpiredTime,
	})
	if err != nil {
		s.writeZaloDomainError(w, "create_poll_failed", err)
		return
	}
	s.broadcastBoardUpdated(accountID, groupID, keyPoll)
	detail, gErr := s.zaloMgr.GetPollDetail(r.Context(), accountID, pollID)
	if gErr != nil {
		pidNum, _ := strconv.Atoi(pollID)
		opts := make([]map[string]any, len(req.Options))
		for i, o := range req.Options {
			opts[i] = map[string]any{"option_id": i + 1, keyContent: o, "vote_count": 0, "voted": false, "voter_uids": []string{}}
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			keyPoll: map[string]any{
				"poll_id":          pidNum,
				keyGroupID:         groupID,
				"question":         req.Question,
				"is_multi_choice":  req.AllowMultiChoices,
				"allow_add_option": req.AllowAddNewOption,
				"is_anonymous":     req.IsAnonymous,
				"is_locked":        false,
				"expired_time":     req.ExpiredTime,
				keyCreatorUID:      keySelf,
				"options":          opts,
			},
		})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{keyPoll: toPollDetailDTO(detail)})
}

func (s *Server) handleGetPoll(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	pollID := strings.TrimSpace(r.PathValue("pid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	detail, err := s.zaloMgr.GetPollDetail(r.Context(), accountID, pollID)
	if err != nil {
		s.writeZaloDomainError(w, "get_poll_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyPoll: toPollDetailDTO(detail)})
}

func (s *Server) handleVotePoll(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	pollID := strings.TrimSpace(r.PathValue("pid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		OptionIDs []int `json:"option_ids"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.VotePoll(r.Context(), accountID, pollID, req.OptionIDs); err != nil {
		s.writeZaloDomainError(w, "vote_poll_failed", err)
		return
	}
	detail, err := s.zaloMgr.GetPollDetail(r.Context(), accountID, pollID)
	if err != nil {
		s.writeZaloDomainError(w, "get_poll_failed", err)
		return
	}
	s.broadcastBoardUpdated(accountID, detail.GroupID, keyPoll)
	writeJSON(w, http.StatusOK, map[string]any{keyPoll: toPollDetailDTO(detail)})
}

func (s *Server) handleAddPollOptions(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	pollID := strings.TrimSpace(r.PathValue("pid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Options []string `json:"options"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.AddPollOptions(r.Context(), accountID, pollID, req.Options); err != nil {
		s.writeZaloDomainError(w, "add_poll_options_failed", err)
		return
	}
	detail, err := s.zaloMgr.GetPollDetail(r.Context(), accountID, pollID)
	if err != nil {
		s.writeZaloDomainError(w, "get_poll_failed", err)
		return
	}
	s.broadcastBoardUpdated(accountID, detail.GroupID, keyPoll)
	writeJSON(w, http.StatusOK, map[string]any{keyPoll: toPollDetailDTO(detail)})
}

func (s *Server) handleLockPoll(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	pollID := strings.TrimSpace(r.PathValue("pid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.LockPoll(r.Context(), accountID, pollID); err != nil {
		s.writeZaloDomainError(w, "lock_poll_failed", err)
		return
	}
	detail, err := s.zaloMgr.GetPollDetail(r.Context(), accountID, pollID)
	if err != nil {
		s.writeZaloDomainError(w, "get_poll_failed", err)
		return
	}
	s.broadcastBoardUpdated(accountID, detail.GroupID, keyPoll)
	writeJSON(w, http.StatusOK, map[string]any{keyPoll: toPollDetailDTO(detail)})
}

func (s *Server) handleSharePoll(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	pollID := strings.TrimSpace(r.PathValue("pid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.SharePoll(r.Context(), accountID, pollID); err != nil {
		s.writeZaloDomainError(w, "share_poll_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListReminders(w http.ResponseWriter, r *http.Request) {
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
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	items, err := s.zaloMgr.GetReminders(r.Context(), accountID, threadID, tt)
	if err != nil {
		s.writeZaloDomainError(w, "list_reminders_failed", err)
		return
	}
	out := make([]map[string]any, len(items))
	now := time.Now().UTC().Unix()
	for i, rem := range items {
		tid := rem.ThreadID
		if tid == "" {
			tid = threadID
		}
		out[i] = map[string]any{
			paramAccountID: accountID,
			keyThreadID:    tid,
			keyBoardID:     rem.ReminderID,
			keyBoardType:   keyReminder,
			keyTitle:       rem.Title,
			keyCreatorUID:  "",
			keyIsPinned:    false,
			keyIsClosed:    false,
			keyStartAt:     rem.StartAt,
			keyRepeatMode:  rem.RepeatMode,
			keyPayload:     map[string]any{keyEmoji: rem.Emoji},
			keyUpdatedAt:   now,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"reminders": out})
}

func (s *Server) handleCreateReminder(w http.ResponseWriter, r *http.Request) {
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
		Title      string `json:"title"`
		StartTime  int64  `json:"start_time"`
		Repeat     int    `json:"repeat"`
		Emoji      string `json:"emoji"`
		ThreadType string `json:"thread_type"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, req.ThreadType)
	rid, err := s.zaloMgr.CreateReminderWithOptions(r.Context(), accountID, zalo.CreateReminderRequest{
		ThreadID:   threadID,
		ThreadType: tt,
		Title:      req.Title,
		Emoji:      req.Emoji,
		StartAt:    req.StartTime,
		RepeatMode: req.Repeat,
	})
	if err != nil {
		s.writeZaloDomainError(w, "create_reminder_failed", err)
		return
	}
	if s.tasks != nil && rid != "" {
		_, _ = s.tasks.SyncFromBoardReminder(r.Context(), accountID, threadID, rid, req.Title, req.StartTime, false, false)
	}
	s.broadcastBoardUpdated(accountID, threadID, keyReminder)
	writeJSON(w, http.StatusCreated, map[string]any{
		keyReminder: map[string]any{
			paramAccountID: accountID,
			keyThreadID:    threadID,
			keyBoardID:     rid,
			keyBoardType:   keyReminder,
			keyTitle:       req.Title,
			keyCreatorUID:  keySelf,
			keyIsPinned:    false,
			keyIsClosed:    false,
			keyStartAt:     req.StartTime,
			keyRepeatMode:  req.Repeat,
			keyPayload:     map[string]any{keyEmoji: req.Emoji},
			keyUpdatedAt:   time.Now().UTC().Unix(),
		},
	})
}

func (s *Server) handleEditReminder(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	reminderID := strings.TrimSpace(r.PathValue("rid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Title     string `json:"title"`
		StartTime int64  `json:"start_time"`
		Repeat    int    `json:"repeat"`
		Emoji     string `json:"emoji"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	if err := s.zaloMgr.EditReminderWithOptions(r.Context(), accountID, zalo.EditReminderRequest{
		ThreadID:   threadID,
		ThreadType: tt,
		ReminderID: reminderID,
		Title:      req.Title,
		Emoji:      req.Emoji,
		StartAt:    req.StartTime,
		RepeatMode: req.Repeat,
	}); err != nil {
		s.writeZaloDomainError(w, "edit_reminder_failed", err)
		return
	}
	if s.tasks != nil {
		_, _ = s.tasks.SyncFromBoardReminder(r.Context(), accountID, threadID, reminderID, req.Title, req.StartTime, false, false)
	}
	s.broadcastBoardUpdated(accountID, threadID, keyReminder)
	writeJSON(w, http.StatusOK, map[string]any{
		keyReminder: map[string]any{
			paramAccountID: accountID,
			keyThreadID:    threadID,
			keyBoardID:     reminderID,
			keyBoardType:   keyReminder,
			keyTitle:       req.Title,
			keyCreatorUID:  keySelf,
			keyIsPinned:    false,
			keyIsClosed:    false,
			keyStartAt:     req.StartTime,
			keyRepeatMode:  req.Repeat,
			keyPayload:     map[string]any{keyEmoji: req.Emoji},
			keyUpdatedAt:   time.Now().UTC().Unix(),
		},
	})
}

func (s *Server) handleRemoveReminder(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	reminderID := strings.TrimSpace(r.PathValue("rid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	if err := s.zaloMgr.RemoveReminder(r.Context(), accountID, threadID, tt, reminderID); err != nil {
		s.writeZaloDomainError(w, "remove_reminder_failed", err)
		return
	}
	if s.tasks != nil {
		_, _ = s.tasks.SyncFromBoardReminder(r.Context(), accountID, threadID, reminderID, "", 0, false, true)
	}
	s.broadcastBoardUpdated(accountID, threadID, keyReminder)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListReminderResponses(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	reminderID := strings.TrimSpace(r.PathValue("rid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	resps, err := s.zaloMgr.GetReminderResponses(r.Context(), accountID, reminderID)
	if err != nil {
		s.writeZaloDomainError(w, "reminder_responses_failed", err)
		return
	}
	uids := make([]string, 0, len(resps))
	for _, it := range resps {
		if it.UserID != "" {
			uids = append(uids, it.UserID)
		}
	}
	var userMap map[string]zalo.UserInfo
	if len(uids) > 0 {
		if users, mErr := s.zaloMgr.GetMiniProfiles(r.Context(), accountID, uids); mErr == nil {
			userMap = make(map[string]zalo.UserInfo, len(users))
			for _, u := range users {
				userMap[u.UID] = u
			}
		}
	}
	out := make([]map[string]any, len(resps))
	for i, it := range resps {
		u := userMap[it.UserID]
		name := u.Name
		if name == "" {
			name = it.UserID
		}
		st := "pending"
		switch it.Status {
		case 1:
			st = "accepted"
		case 2:
			st = "rejected"
		}
		out[i] = map[string]any{
			keyUserID:      it.UserID,
			keyDisplayName: name,
			keyAvatarURL:   s.signMediaURL(accountID, u.AvatarURL, false),
			keyStatus:      st,
			"responded_at": 0,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"responses": out})
}

func toPollDetailDTO(d zalo.PollDetail) map[string]any {
	pidNum, _ := strconv.Atoi(d.PollID)
	opts := make([]map[string]any, len(d.Options))
	for i, o := range d.Options {
		opts[i] = map[string]any{
			"option_id":  o.OptionID,
			keyContent:   o.Content,
			"vote_count": o.Votes,
			"voted":      o.Voted,
			"voter_uids": []string{},
		}
	}
	return map[string]any{
		"poll_id":          pidNum,
		keyGroupID:         d.GroupID,
		"question":         d.Question,
		"is_multi_choice":  d.AllowMultiChoices,
		"allow_add_option": d.AllowAddNewOption,
		"is_anonymous":     d.IsAnonymous,
		"is_locked":        d.IsClosed,
		"expired_time":     d.ExpiredTime,
		keyCreatorUID:      d.CreatorUID,
		"options":          opts,
	}
}

func (s *Server) broadcastBoardUpdated(accountID, threadID, subType string) {
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "zalo.board_updated",
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			paramAccountID: accountID,
			keyThreadID:    threadID,
			keySubType:     subType,
		},
	})
}
