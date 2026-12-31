package zalo

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"vazy/internal/zalo/api"
	"vazy/internal/zalo/wire"
)

const fieldEmoji = "emoji"

func (m *Manager) GetBoardList(ctx context.Context, accountID, groupID string) ([]BoardItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetBoardList(ctx, groupID)
	if err != nil {
		return nil, err
	}
	out := toBoardItems(recs)
	m.persistBoardItemsDB(ctx, accountID, groupID, out)
	return out, nil
}

func (m *Manager) CreateNote(ctx context.Context, accountID, groupID, title string, pin bool) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.CreateNote(ctx, groupID, title, pin)
	if err != nil {
		return "", err
	}
	if id != "" {
		m.upsertBoardDB(ctx, accountID, groupID, id, boardTypeNote, title, "", pin, false, 0, 0, nil)
	}
	return id, nil
}

func (m *Manager) EditNote(ctx context.Context, accountID, groupID, noteID, title string, pin bool) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.EditNote(ctx, groupID, noteID, title, pin); err != nil {
		return err
	}
	m.upsertBoardDB(ctx, accountID, groupID, noteID, boardTypeNote, title, "", pin, false, 0, 0, nil)
	return nil
}

func (m *Manager) CreatePoll(ctx context.Context, accountID, groupID, question string, options []string, multiChoice bool) (string, error) {
	return m.CreatePollWithOptions(ctx, accountID, CreatePollRequest{
		GroupID:           groupID,
		Question:          question,
		Options:           options,
		AllowMultiChoices: multiChoice,
	})
}

func (m *Manager) CreatePollWithOptions(ctx context.Context, accountID string, req CreatePollRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.CreatePollWithOptions(ctx, api.CreatePollInput{
		GroupID:           req.GroupID,
		Question:          req.Question,
		Options:           req.Options,
		ExpiredTime:       req.ExpiredTime,
		AllowMultiChoices: req.AllowMultiChoices,
		AllowAddNewOption: req.AllowAddNewOption,
		HideVotePreview:   req.HideVotePreview,
		IsAnonymous:       req.IsAnonymous,
	})
	if err != nil {
		return "", err
	}
	if id != "" {
		m.upsertBoardDB(ctx, accountID, req.GroupID, id, boardTypePoll, req.Question, "", false, false, req.ExpiredTime, 0, map[string]any{
			"options":              req.Options,
			"allow_multi_choices":  req.AllowMultiChoices,
			"allow_add_new_option": req.AllowAddNewOption,
			"hide_vote_preview":    req.HideVotePreview,
			"is_anonymous":         req.IsAnonymous,
		})
	}
	return id, nil
}

func (m *Manager) GetPollDetail(ctx context.Context, accountID, pollID string) (PollDetail, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return PollDetail{}, err
	}
	d, err := cli.GetPollDetail(ctx, pollID)
	if err != nil {
		return PollDetail{}, err
	}
	opts := make([]PollOption, len(d.Options))
	for i, o := range d.Options {
		opts[i] = PollOption{
			OptionID: o.OptionID,
			Content:  o.Content,
			Votes:    o.Votes,
			Voted:    o.Voted,
		}
	}
	out := PollDetail{
		PollID:            d.PollID,
		GroupID:           d.GroupID,
		Question:          d.Question,
		CreatorUID:        d.CreatorUID,
		AllowMultiChoices: d.AllowMultiChoices,
		AllowAddNewOption: d.AllowAddNewOption,
		HideVotePreview:   d.HideVotePreview,
		IsAnonymous:       d.IsAnonymous,
		IsClosed:          d.IsClosed,
		ExpiredTime:       d.ExpiredTime,
		Options:           opts,
	}
	if out.GroupID != "" && out.PollID != "" {
		m.upsertBoardDB(ctx, accountID, out.GroupID, out.PollID, boardTypePoll, out.Question, out.CreatorUID, false, out.IsClosed, out.ExpiredTime, 0, out)
	}
	return out, nil
}

func (m *Manager) VotePoll(ctx context.Context, accountID, pollID string, optionIDs []int) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.VotePoll(ctx, pollID, optionIDs)
}

func (m *Manager) AddPollOptions(ctx context.Context, accountID, pollID string, options []string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.AddPollOptions(ctx, pollID, options)
}

func (m *Manager) LockPoll(ctx context.Context, accountID, pollID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.LockPoll(ctx, pollID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_boards SET is_closed = 1, updated_at = ? WHERE account_id = ? AND board_id = ? AND board_type = 'poll'`, m.currentTime().Unix(), accountID, pollID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) SharePoll(ctx context.Context, accountID, pollID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.SharePoll(ctx, pollID)
}

func (m *Manager) CreateReminder(ctx context.Context, accountID, threadID, threadType, title string, startAt int64) (string, error) {
	return m.CreateReminderWithOptions(ctx, accountID, CreateReminderRequest{
		ThreadID:   threadID,
		ThreadType: threadType,
		Title:      title,
		StartAt:    startAt,
	})
}

func (m *Manager) CreateReminderWithOptions(ctx context.Context, accountID string, req CreateReminderRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.CreateReminderWithOptions(ctx, api.CreateReminderInput{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		Title:      req.Title,
		Emoji:      req.Emoji,
		StartAt:    req.StartAt,
		RepeatMode: req.RepeatMode,
	})
	if err != nil {
		return "", err
	}
	if id != "" {
		m.upsertBoardDB(ctx, accountID, req.ThreadID, id, boardTypeReminder, req.Title, "", false, false, req.StartAt, req.RepeatMode, map[string]any{
			fieldEmoji:    req.Emoji,
			"thread_type": req.ThreadType,
		})
	}
	return id, nil
}

func (m *Manager) EditReminder(ctx context.Context, accountID, threadID, threadType, reminderID, title string, startAt int64) error {
	return m.EditReminderWithOptions(ctx, accountID, EditReminderRequest{
		ThreadID:   threadID,
		ThreadType: threadType,
		ReminderID: reminderID,
		Title:      title,
		StartAt:    startAt,
	})
}

func (m *Manager) EditReminderWithOptions(ctx context.Context, accountID string, req EditReminderRequest) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.EditReminderWithOptions(ctx, api.EditReminderInput{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		ReminderID: req.ReminderID,
		Title:      req.Title,
		Emoji:      req.Emoji,
		StartAt:    req.StartAt,
		RepeatMode: req.RepeatMode,
	}); err != nil {
		return err
	}
	m.upsertBoardDB(ctx, accountID, req.ThreadID, req.ReminderID, boardTypeReminder, req.Title, "", false, false, req.StartAt, req.RepeatMode, map[string]any{
		fieldEmoji:    req.Emoji,
		"thread_type": req.ThreadType,
	})
	return nil
}

func (m *Manager) RemoveReminder(ctx context.Context, accountID, threadID, threadType, reminderID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.RemoveReminder(ctx, threadID, threadType, reminderID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_boards WHERE account_id = ? AND thread_id = ? AND board_id = ?`, accountID, threadID, reminderID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetReminders(ctx context.Context, accountID, threadID, threadType string) ([]ReminderInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetReminders(ctx, threadID, threadType)
	if err != nil {
		return nil, err
	}
	out := make([]ReminderInfo, len(recs))
	for i, r := range recs {
		out[i] = ReminderInfo{
			ReminderID: r.ReminderID,
			ThreadID:   r.ThreadID,
			Title:      r.Title,
			Emoji:      r.Emoji,
			StartAt:    r.StartAt,
			RepeatMode: r.RepeatMode,
		}
		if r.ReminderID != "" {
			tid := r.ThreadID
			if tid == "" {
				tid = threadID
			}
			m.upsertBoardDB(ctx, accountID, tid, r.ReminderID, boardTypeReminder, r.Title, "", false, false, r.StartAt, r.RepeatMode, map[string]any{fieldEmoji: r.Emoji})
		}
	}
	return out, nil
}

func (m *Manager) GetReminder(ctx context.Context, accountID, reminderID string) (ReminderInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return ReminderInfo{}, err
	}
	r, err := cli.GetReminder(ctx, reminderID)
	if err != nil {
		return ReminderInfo{}, err
	}
	if r.ThreadID != "" && r.ReminderID != "" {
		m.upsertBoardDB(ctx, accountID, r.ThreadID, r.ReminderID, boardTypeReminder, r.Title, "", false, false, r.StartAt, r.RepeatMode, map[string]any{fieldEmoji: r.Emoji})
	}
	return ReminderInfo{
		ReminderID: r.ReminderID,
		ThreadID:   r.ThreadID,
		Title:      r.Title,
		Emoji:      r.Emoji,
		StartAt:    r.StartAt,
		RepeatMode: r.RepeatMode,
	}, nil
}

func (m *Manager) GetReminderResponses(ctx context.Context, accountID, reminderID string) ([]ReminderResponseInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetReminderResponses(ctx, reminderID)
	if err != nil {
		return nil, err
	}
	out := make([]ReminderResponseInfo, len(recs))
	for i, r := range recs {
		out[i] = ReminderResponseInfo{UserID: r.UserID, Status: r.Status}
	}
	return out, nil
}

func (m *Manager) ListGroupPins(ctx context.Context, accountID, groupID string) ([]BoardItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.ListGroupPins(ctx, groupID)
	if err != nil {
		return nil, err
	}
	out := toBoardItems(recs)
	m.persistBoardItemsDB(ctx, accountID, groupID, out)
	return out, nil
}

func (m *Manager) UnpinGroupMessage(ctx context.Context, accountID, groupID, boardID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UnpinGroupMessage(ctx, groupID, boardID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_boards WHERE account_id = ? AND thread_id = ? AND board_id = ?`, accountID, groupID, boardID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) CreateFriendPin(ctx context.Context, accountID string, req FriendPinInput) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	boardID, err := cli.CreateFriendPin(ctx, api.FriendPinInput{
		FriendUID:   req.FriendUID,
		MsgID:       req.MsgID,
		CliMsgID:    req.CliMsgID,
		GlobalMsgID: req.GlobalMsgID,
		MsgType:     req.MsgType,
		Title:       req.Title,
	})
	if err != nil {
		return "", err
	}
	if boardID != "" {
		m.upsertBoardDB(ctx, accountID, req.FriendUID, boardID, "pinned_msg", req.Title, "", true, false, 0, 0, map[string]any{
			fieldMsgID:      req.MsgID,
			"cli_msg_id":    req.CliMsgID,
			"global_msg_id": req.GlobalMsgID,
		})
	}
	return boardID, nil
}

func (m *Manager) UnpinFriendMessages(ctx context.Context, accountID, friendUID string, boardIDs []string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UnpinFriendMessages(ctx, friendUID, boardIDs); err != nil {
		return err
	}
	for _, bid := range boardIDs {
		_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_boards WHERE account_id = ? AND thread_id = ? AND board_id = ?`, accountID, friendUID, bid)
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) ListPersonalTodos(ctx context.Context, accountID string) ([]PersonalTodoRecord, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.ListPersonalTodos(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PersonalTodoRecord, len(recs))
	for i, r := range recs {
		out[i] = PersonalTodoRecord{
			ID:        r.ID,
			Title:     r.Title,
			Content:   r.Content,
			Completed: r.Completed,
			DueAt:     r.DueAt,
			CreatedAt: r.CreatedAt,
		}
	}
	return out, nil
}

func (m *Manager) CreatePersonalTodo(ctx context.Context, accountID string, req PersonalTodoInput) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	return cli.CreatePersonalTodo(ctx, api.PersonalTodoInput{
		Title:   req.Title,
		Content: req.Content,
		DueAt:   req.DueAt,
	})
}

func (m *Manager) UpdatePersonalTodoStatus(ctx context.Context, accountID, todoID string, completed bool) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UpdatePersonalTodoStatus(ctx, todoID, completed)
}

func (m *Manager) DeletePersonalTodo(ctx context.Context, accountID, todoID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.DeletePersonalTodo(ctx, todoID)
}

func (m *Manager) persistBoardItemsDB(ctx context.Context, accountID, threadID string, items []BoardItem) {
	pinnedMsgIDs := make([]string, 0, len(items))
	pinnedCliIDs := make([]string, 0, len(items))
	for _, it := range items {
		if it.ID == "" {
			continue
		}
		boardType := it.Type
		switch boardType {
		case boardTypeNote, boardTypePoll, "pinned_msg", boardTypeReminder:
		default:
			boardType = boardTypeNote
		}
		isPinned := it.IsPinned || boardType == "pinned_msg"
		m.upsertBoardDB(ctx, accountID, threadID, it.ID, boardType, it.Title, it.CreatorUID, isPinned, false, it.CreatedAt, 0, it)
		if isPinned {
			if id := normalizeControlID(firstNonEmptyString(it.GlobalMsgID, it.MsgID)); id != "" {
				pinnedMsgIDs = append(pinnedMsgIDs, id)
			}
			if cid := normalizeControlID(it.CliMsgID); cid != "" {
				pinnedCliIDs = append(pinnedCliIDs, cid)
			}
		}
	}
	m.syncPinnedMessagesDB(ctx, accountID, threadID, pinnedMsgIDs, pinnedCliIDs)
}

func (m *Manager) syncPinnedMessagesDB(ctx context.Context, accountID, threadID string, msgIDs, cliIDs []string) {
	if m.db == nil || accountID == "" || threadID == "" || (len(msgIDs) == 0 && len(cliIDs) == 0) {
		return
	}
	changed := false
	for _, mid := range msgIDs {
		res, err := m.db.SQL().ExecContext(ctx, `
			UPDATE messages SET is_pinned = 1
			WHERE account_id = ? AND thread_id = ? AND (zalo_msg_id = ? OR real_msg_id = ?) AND is_pinned = 0
		`, accountID, threadID, mid, mid)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				changed = true
			}
		}
	}
	for _, cid := range cliIDs {
		res, err := m.db.SQL().ExecContext(ctx, `
			UPDATE messages SET is_pinned = 1
			WHERE account_id = ? AND thread_id = ? AND cli_msg_id = ? AND is_pinned = 0
		`, accountID, threadID, cid)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				changed = true
			}
		}
	}
	if changed {
		m.db.MarkDirty()
	}
}

func (m *Manager) applyPinTopicControlDB(ctx context.Context, accountID, groupID string, rawData jsontext.Value, pinned bool) {
	if m.db == nil || accountID == "" || groupID == "" || len(rawData) == 0 {
		return
	}
	var probe struct {
		TopicID     wire.FlexibleString `json:"topicId"`
		ID          wire.FlexibleString `json:"id"`
		MsgID       wire.FlexibleString `json:"msgId"`
		GlobalMsgID wire.FlexibleString `json:"globalMsgId"`
		CliMsgID    wire.FlexibleString `json:"cliMsgId"`
		ClientID    wire.FlexibleString `json:"clientId"`
		Title       string              `json:"title"`
		Topic       *struct {
			ID          wire.FlexibleString `json:"id"`
			Params      jsontext.Value      `json:"params"`
			MsgID       wire.FlexibleString `json:"msgId"`
			GlobalMsgID wire.FlexibleString `json:"globalMsgId"`
			CliMsgID    wire.FlexibleString `json:"cliMsgId"`
			Title       string              `json:"title"`
		} `json:"topic"`
		Params jsontext.Value `json:"params"`
	}
	if json.Unmarshal(rawData, &probe) != nil {
		return
	}
	msgID := normalizeControlID(firstNonEmptyString(string(probe.GlobalMsgID), string(probe.MsgID)))
	cliID := normalizeControlID(firstNonEmptyString(string(probe.CliMsgID), string(probe.ClientID)))
	topicID := normalizeControlID(firstNonEmptyString(string(probe.TopicID), string(probe.ID)))
	title := strings.TrimSpace(probe.Title)
	paramsRaw := probe.Params
	if probe.Topic != nil {
		if topicID == "" {
			topicID = normalizeControlID(string(probe.Topic.ID))
		}
		if msgID == "" {
			msgID = normalizeControlID(firstNonEmptyString(string(probe.Topic.GlobalMsgID), string(probe.Topic.MsgID)))
		}
		if cliID == "" {
			cliID = normalizeControlID(string(probe.Topic.CliMsgID))
		}
		if title == "" {
			title = strings.TrimSpace(probe.Topic.Title)
		}
		if len(paramsRaw) == 0 {
			paramsRaw = probe.Topic.Params
		}
	}
	if pStr := unwrapJSONString(paramsRaw); strings.HasPrefix(pStr, "{") {
		var p struct {
			MsgID       wire.FlexibleString `json:"msgId"`
			GlobalMsgID wire.FlexibleString `json:"globalMsgId"`
			CliMsgID    wire.FlexibleString `json:"cliMsgId"`
			ClientID    wire.FlexibleString `json:"clientId"`
			Title       string              `json:"title"`
			Msg         string              `json:"msg"`
		}
		if json.Unmarshal([]byte(pStr), &p) == nil {
			if msgID == "" {
				msgID = normalizeControlID(firstNonEmptyString(string(p.GlobalMsgID), string(p.MsgID)))
			}
			if cliID == "" {
				cliID = normalizeControlID(firstNonEmptyString(string(p.CliMsgID), string(p.ClientID)))
			}
			if title == "" {
				title = firstNonEmptyString(p.Title, p.Msg)
			}
		}
	}

	pinInt := boolToInt(pinned)
	changed := false
	if msgID != "" || cliID != "" {
		res, err := m.db.SQL().ExecContext(ctx, `
			UPDATE messages SET is_pinned = ?
			WHERE account_id = ? AND thread_id = ?
			  AND ((? != '' AND (zalo_msg_id = ? OR real_msg_id = ?)) OR (? != '' AND cli_msg_id = ?))
		`, pinInt, accountID, groupID, msgID, msgID, msgID, cliID, cliID)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				changed = true
			}
		}
	}
	if topicID != "" {
		if pinned {
			m.upsertBoardDB(ctx, accountID, groupID, topicID, "pinned_msg", title, "", true, false, 0, 0, map[string]any{
				fieldMsgID:      msgID,
				"cli_msg_id":    cliID,
				"global_msg_id": msgID,
			})
			changed = true
		} else {
			res, err := m.db.SQL().ExecContext(ctx, `
				DELETE FROM zalo_boards WHERE account_id = ? AND thread_id = ? AND board_id = ?
			`, accountID, groupID, topicID)
			if err == nil {
				if n, _ := res.RowsAffected(); n > 0 {
					changed = true
				}
			}
		}
	}
	if changed {
		m.db.MarkDirty()
	}
}

func (m *Manager) upsertBoardDB(
	ctx context.Context,
	accountID, threadID, boardID, boardType, title, creatorUID string,
	isPinned, isClosed bool,
	startAt int64,
	repeatMode int,
	payload any,
) {
	if accountID == "" || threadID == "" || boardID == "" {
		return
	}
	payloadJSON := "{}"
	if payload != nil {
		if b, err := json.Marshal(payload); err == nil {
			payloadJSON = string(b)
		}
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_boards (
			account_id, thread_id, board_id, board_type, title, creator_uid,
			is_pinned, is_closed, start_at, repeat_mode, payload_json, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, thread_id, board_id) DO UPDATE SET
			board_type = excluded.board_type,
			title = CASE WHEN excluded.title != '' THEN excluded.title ELSE zalo_boards.title END,
			creator_uid = CASE WHEN excluded.creator_uid != '' THEN excluded.creator_uid ELSE zalo_boards.creator_uid END,
			is_pinned = excluded.is_pinned,
			is_closed = excluded.is_closed,
			start_at = CASE WHEN excluded.start_at != 0 THEN excluded.start_at ELSE zalo_boards.start_at END,
			repeat_mode = excluded.repeat_mode,
			payload_json = excluded.payload_json,
			updated_at = excluded.updated_at
	`, accountID, threadID, boardID, boardType, title, creatorUID, boolToInt(isPinned), boolToInt(isClosed), startAt, repeatMode, payloadJSON, m.currentTime().Unix())
	m.db.MarkDirty()
}

func toBoardItems(recs []api.BoardRecord) []BoardItem {
	out := make([]BoardItem, len(recs))
	for i, r := range recs {
		out[i] = BoardItem{
			ID:          r.ID,
			Type:        r.Type,
			Title:       r.Title,
			CreatorUID:  r.CreatorUID,
			IsPinned:    r.IsPinned,
			Options:     r.Options,
			CreatedAt:   r.CreatedAt,
			MsgID:       r.MsgID,
			CliMsgID:    r.CliMsgID,
			GlobalMsgID: r.GlobalMsgID,
		}
	}
	return out
}
