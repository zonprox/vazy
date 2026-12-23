package api

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// ReminderRecord describes a Zalo reminder.
type ReminderRecord struct {
	ReminderID string `json:"reminder_id"`
	ThreadID   string `json:"thread_id"`
	Title      string `json:"title"`
	Emoji      string `json:"emoji,omitempty"`
	StartAt    int64  `json:"start_at"`
	RepeatMode int    `json:"repeat_mode"`
}

// ReminderResponseRecord describes a participant response to a reminder.
type ReminderResponseRecord struct {
	UserID string `json:"user_id"`
	Status int    `json:"status"`
}

// BoardRecord describes a group or 1-1 board note, poll, reminder, or pinned message.
type BoardRecord struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"` // "note" | "poll" | "pinned_msg" | "reminder"
	Title       string   `json:"title"`
	CreatorUID  string   `json:"creator_uid,omitempty"`
	IsPinned    bool     `json:"is_pinned,omitempty"`
	Options     []string `json:"options,omitempty"`
	CreatedAt   int64    `json:"created_at"`
	MsgID       string   `json:"msg_id,omitempty"`
	CliMsgID    string   `json:"cli_msg_id,omitempty"`
	GlobalMsgID string   `json:"global_msg_id,omitempty"`
}

// PollOption describes a single poll option with vote counts.
type PollOption struct {
	OptionID int    `json:"option_id"`
	Content  string `json:"content"`
	Votes    int    `json:"votes"`
	Voted    bool   `json:"voted"`
}

// PollDetail describes full poll state retrieved from /api/poll/detail.
type PollDetail struct {
	PollID            string       `json:"poll_id"`
	GroupID           string       `json:"group_id"`
	Question          string       `json:"question"`
	CreatorUID        string       `json:"creator_uid"`
	AllowMultiChoices bool         `json:"allow_multi_choices"`
	AllowAddNewOption bool         `json:"allow_add_new_option"`
	HideVotePreview   bool         `json:"hide_vote_preview"`
	IsAnonymous       bool         `json:"is_anonymous"`
	IsClosed          bool         `json:"is_closed"`
	ExpiredTime       int64        `json:"expired_time"`
	Options           []PollOption `json:"options"`
}

// CreatePollInput specifies full options for CreatePollWithOptions.
type CreatePollInput struct {
	GroupID           string
	Question          string
	Options           []string
	ExpiredTime       int64
	AllowMultiChoices bool
	AllowAddNewOption bool
	HideVotePreview   bool
	IsAnonymous       bool
}

// CreateReminderInput specifies full options for CreateReminderWithOptions.
type CreateReminderInput struct {
	ThreadID   string
	ThreadType string
	Title      string
	Emoji      string
	StartAt    int64
	RepeatMode int
}

// EditReminderInput specifies full options for EditReminderWithOptions.
type EditReminderInput struct {
	ThreadID   string
	ThreadType string
	ReminderID string
	Title      string
	Emoji      string
	StartAt    int64
	RepeatMode int
}

// CreateReminder creates a reminder in a 1-1 or group thread
// (1-1 uses group_board[0] /api/board/oneone/create; group uses /api/board/topic/createv2).
func (c *Client) CreateReminder(ctx context.Context, threadID, threadType, title string, startAt int64) (string, error) {
	return c.CreateReminderWithOptions(ctx, CreateReminderInput{
		ThreadID:   threadID,
		ThreadType: threadType,
		Title:      title,
		StartAt:    startAt,
	})
}

// CreateReminderWithOptions creates a reminder with repeat mode and emoji options.
func (c *Client) CreateReminderWithOptions(ctx context.Context, in CreateReminderInput) (string, error) {
	if strings.TrimSpace(in.ThreadID) == "" || strings.TrimSpace(in.Title) == "" {
		return "", errors.New("thread_id and title must not be empty")
	}
	path := "/api/board/oneone/create"
	params := map[string]any{
		"objectData": map[string]any{
			paramToUID:     in.ThreadID,
			paramType:      0,
			paramTitle:     in.Title,
			paramEmoji:     in.Emoji,
			paramStartTime: in.StartAt,
			paramRepeat:    in.RepeatMode,
		},
	}
	if in.ThreadType == threadTypeGroup {
		path = "/api/board/topic/createv2"
		params = map[string]any{
			paramGroupID:   in.ThreadID,
			paramType:      1,
			paramTitle:     in.Title,
			paramEmoji:     in.Emoji,
			paramStartTime: in.StartAt,
			paramRepeat:    in.RepeatMode,
		}
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcGroupBoard, path, antiban.ClassWrite, in.ThreadID, params)
	if err != nil {
		return "", err
	}
	var res struct {
		ID         wire.FlexibleString `json:"id"`
		ReminderID wire.FlexibleString `json:"reminderId"`
		TopicID    wire.FlexibleString `json:"topicId"`
	}
	if err := json.Unmarshal(data, &res); err == nil {
		return firstNonEmptyStr(string(res.ID), string(res.ReminderID), string(res.TopicID)), nil
	}
	return "", nil
}

// EditReminder updates an existing 1-1 or group reminder.
func (c *Client) EditReminder(ctx context.Context, threadID, threadType, reminderID, title string, startAt int64) error {
	return c.EditReminderWithOptions(ctx, EditReminderInput{
		ThreadID:   threadID,
		ThreadType: threadType,
		ReminderID: reminderID,
		Title:      title,
		StartAt:    startAt,
	})
}

// EditReminderWithOptions updates an existing reminder with repeat mode and emoji options.
func (c *Client) EditReminderWithOptions(ctx context.Context, in EditReminderInput) error {
	if strings.TrimSpace(in.ThreadID) == "" || strings.TrimSpace(in.ReminderID) == "" {
		return errors.New("thread_id and reminder_id must not be empty")
	}
	path := "/api/board/oneone/update"
	params := map[string]any{
		"reminderId":   in.ReminderID,
		paramToUID:     in.ThreadID,
		paramTitle:     in.Title,
		paramEmoji:     in.Emoji,
		paramStartTime: in.StartAt,
		paramRepeat:    in.RepeatMode,
	}
	if in.ThreadType == threadTypeGroup {
		path = "/api/board/topic/updatev2"
		params = map[string]any{
			paramGroupID:   in.ThreadID,
			paramTopicID:   in.ReminderID,
			paramTitle:     in.Title,
			paramEmoji:     in.Emoji,
			paramStartTime: in.StartAt,
			paramRepeat:    in.RepeatMode,
		}
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroupBoard, path, antiban.ClassWrite, in.ThreadID, params)
	return err
}

// RemoveReminder deletes a 1-1 or group reminder.
func (c *Client) RemoveReminder(ctx context.Context, threadID, threadType, reminderID string) error {
	if strings.TrimSpace(threadID) == "" || strings.TrimSpace(reminderID) == "" {
		return errors.New("thread_id and reminder_id must not be empty")
	}
	path := "/api/board/oneone/remove"
	params := map[string]any{
		"reminderId": reminderID,
		paramToUID:   threadID,
	}
	if threadType == threadTypeGroup {
		path = "/api/board/topic/remove"
		params = map[string]any{
			paramGroupID: threadID,
			paramTopicID: reminderID,
		}
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroupBoard, path, antiban.ClassWrite, threadID, params)
	return err
}

// GetReminders lists reminders for a 1-1 or group thread
// (1-1 uses /api/board/oneone/list; group uses /api/board/listReminder).
func (c *Client) GetReminders(ctx context.Context, threadID, threadType string) ([]ReminderRecord, error) {
	return c.GetListReminder(ctx, threadID, threadType)
}

// GetListReminder lists reminders for a 1-1 or group thread via group_board[0].
func (c *Client) GetListReminder(ctx context.Context, threadID, threadType string) ([]ReminderRecord, error) {
	path := "/api/board/oneone/list"
	params := map[string]any{paramToUID: threadID, paramPage: 1, paramCount: 50}
	if threadType == threadTypeGroup {
		path = "/api/board/listReminder"
		params = map[string]any{paramGroupID: threadID, paramPage: 1, paramCount: 50}
	}
	data, err := c.DoEncryptedGET(ctx, svcGroupBoard, path, params)
	if err != nil {
		return nil, err
	}
	var res struct {
		Items []struct {
			ID        wire.FlexibleString `json:"id"`
			Title     string              `json:"title"`
			Emoji     string              `json:"emoji"`
			StartTime wire.FlexibleInt64  `json:"startTime"`
			Repeat    int                 `json:"repeat"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]ReminderRecord, len(res.Items))
	for i, it := range res.Items {
		out[i] = ReminderRecord{
			ReminderID: string(it.ID),
			ThreadID:   threadID,
			Title:      it.Title,
			Emoji:      it.Emoji,
			StartAt:    int64(it.StartTime),
			RepeatMode: it.Repeat,
		}
	}
	return out, nil
}

// GetReminder retrieves detail for a single reminder by reminderID.
func (c *Client) GetReminder(ctx context.Context, reminderID string) (ReminderRecord, error) {
	if strings.TrimSpace(reminderID) == "" {
		return ReminderRecord{}, errors.New("reminder_id must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcGroupBoard, "/api/board/topic/getReminder", map[string]any{
		"eventId": reminderID,
	})
	if err != nil {
		return ReminderRecord{}, err
	}
	var res struct {
		ID        wire.FlexibleString `json:"id"`
		ThreadID  wire.FlexibleString `json:"grid"`
		Title     string              `json:"title"`
		Emoji     string              `json:"emoji"`
		StartTime wire.FlexibleInt64  `json:"startTime"`
		Repeat    int                 `json:"repeat"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return ReminderRecord{}, err
	}
	id := string(res.ID)
	if id == "" {
		id = reminderID
	}
	return ReminderRecord{
		ReminderID: id,
		ThreadID:   string(res.ThreadID),
		Title:      res.Title,
		Emoji:      res.Emoji,
		StartAt:    int64(res.StartTime),
		RepeatMode: res.Repeat,
	}, nil
}

// GetReminderResponses returns participant responses for a reminder via GET group_board[0] /api/board/topic/listResponseEvent.
func (c *Client) GetReminderResponses(ctx context.Context, reminderID string) ([]ReminderResponseRecord, error) {
	data, err := c.DoEncryptedGET(ctx, svcGroupBoard, "/api/board/topic/listResponseEvent", map[string]any{
		"eventId": reminderID,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Items []struct {
			UserID wire.FlexibleString `json:"userId"`
			Status int                 `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]ReminderResponseRecord, len(res.Items))
	for i, it := range res.Items {
		out[i] = ReminderResponseRecord{UserID: string(it.UserID), Status: it.Status}
	}
	return out, nil
}

// CreateNote creates a group board note via POST group_board[0] /api/board/topic/createv2.
func (c *Client) CreateNote(ctx context.Context, groupID, title string, pin bool) (string, error) {
	pinVal := 0
	if pin {
		pinVal = 1
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcGroupBoard, "/api/board/topic/createv2", antiban.ClassWrite, groupID, map[string]any{
		paramGroupID: groupID,
		paramTitle:   title,
		"pinAct":     pinVal,
		paramType:    0,
		paramSrc:     -1,
	})
	if err != nil {
		return "", err
	}
	var res struct {
		ID      wire.FlexibleString `json:"id"`
		TopicID wire.FlexibleString `json:"topicId"`
	}
	_ = json.Unmarshal(data, &res)
	return firstNonEmptyStr(string(res.ID), string(res.TopicID)), nil
}

// EditNote updates an existing group board note via POST group_board[0] /api/board/topic/updatev2.
func (c *Client) EditNote(ctx context.Context, groupID, noteID, title string, pin bool) error {
	pinVal := 0
	if pin {
		pinVal = 1
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroupBoard, "/api/board/topic/updatev2", antiban.ClassWrite, groupID, map[string]any{
		paramGroupID: groupID,
		paramTopicID: noteID,
		paramTitle:   title,
		paramType:    0,
		"pinAct":     pinVal,
	})
	return err
}

// CreatePoll creates a group poll via POST group[0] /api/poll/create.
func (c *Client) CreatePoll(ctx context.Context, groupID, question string, options []string, multiChoice bool) (string, error) {
	return c.CreatePollWithOptions(ctx, CreatePollInput{
		GroupID:           groupID,
		Question:          question,
		Options:           options,
		AllowMultiChoices: multiChoice,
	})
}

// CreatePollWithOptions creates a group poll with full expiration/anonymity flags.
func (c *Client) CreatePollWithOptions(ctx context.Context, in CreatePollInput) (string, error) {
	if strings.TrimSpace(in.GroupID) == "" || strings.TrimSpace(in.Question) == "" || len(in.Options) == 0 {
		return "", errors.New("group_id, question, and options must not be empty")
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/poll/create", antiban.ClassWrite, in.GroupID, map[string]any{
		"group_id":             in.GroupID,
		"question":             in.Question,
		"options":              in.Options,
		"expired_time":         in.ExpiredTime,
		"allow_multi_choices":  in.AllowMultiChoices,
		"allow_add_new_option": in.AllowAddNewOption,
		"hide_vote_preview":    in.HideVotePreview,
		"is_anonymous":         in.IsAnonymous,
	})
	if err != nil {
		return "", err
	}
	var res struct {
		PollID wire.FlexibleString `json:"poll_id"`
	}
	_ = json.Unmarshal(data, &res)
	return string(res.PollID), nil
}

// GetPollDetail retrieves detailed state and vote breakdown for pollID.
func (c *Client) GetPollDetail(ctx context.Context, pollID string) (PollDetail, error) {
	if strings.TrimSpace(pollID) == "" {
		return PollDetail{}, errors.New("poll_id must not be empty")
	}
	data, err := c.DoEncryptedPOST(ctx, svcGroup, "/api/poll/detail", map[string]any{
		paramPollID: pollID,
	})
	if err != nil {
		return PollDetail{}, err
	}
	var res struct {
		PollID            wire.FlexibleString `json:"poll_id"`
		GroupID           wire.FlexibleString `json:"group_id"`
		Question          string              `json:"question"`
		Creator           wire.FlexibleString `json:"creator"`
		AllowMultiChoices bool                `json:"allow_multi_choices"`
		AllowAddNewOption bool                `json:"allow_add_new_option"`
		HideVotePreview   bool                `json:"hide_vote_preview"`
		IsAnonymous       bool                `json:"is_anonymous"`
		IsClosed          bool                `json:"is_closed"`
		ExpiredTime       wire.FlexibleInt64  `json:"expired_time"`
		Options           []struct {
			OptionID int    `json:"option_id"`
			Content  string `json:"content"`
			Votes    int    `json:"votes"`
			Voted    bool   `json:"voted"`
		} `json:"options"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return PollDetail{}, err
	}
	opts := make([]PollOption, len(res.Options))
	for i, o := range res.Options {
		opts[i] = PollOption{
			OptionID: o.OptionID,
			Content:  o.Content,
			Votes:    o.Votes,
			Voted:    o.Voted,
		}
	}
	pid := string(res.PollID)
	if pid == "" {
		pid = pollID
	}
	return PollDetail{
		PollID:            pid,
		GroupID:           string(res.GroupID),
		Question:          res.Question,
		CreatorUID:        string(res.Creator),
		AllowMultiChoices: res.AllowMultiChoices,
		AllowAddNewOption: res.AllowAddNewOption,
		HideVotePreview:   res.HideVotePreview,
		IsAnonymous:       res.IsAnonymous,
		IsClosed:          res.IsClosed,
		ExpiredTime:       int64(res.ExpiredTime),
		Options:           opts,
	}, nil
}

// VotePoll casts votes on a group poll via GET group[0] /api/poll/vote.
func (c *Client) VotePoll(ctx context.Context, pollID string, optionIDs []int) error {
	if strings.TrimSpace(pollID) == "" {
		return errors.New("poll_id must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/poll/vote", antiban.ClassWrite, map[string]any{
		paramPollID:  pollID,
		"option_ids": optionIDs,
	})
	return err
}

// AddPollOptions adds new options to an existing poll.
func (c *Client) AddPollOptions(ctx context.Context, pollID string, options []string) error {
	if strings.TrimSpace(pollID) == "" || len(options) == 0 {
		return errors.New("poll_id and options must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/poll/option/add", antiban.ClassWrite, map[string]any{
		paramPollID:   pollID,
		"new_options": options,
	})
	return err
}

// LockPoll closes a poll to further voting.
func (c *Client) LockPoll(ctx context.Context, pollID string) error {
	if strings.TrimSpace(pollID) == "" {
		return errors.New("poll_id must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/poll/end", antiban.ClassWrite, "", map[string]any{
		paramPollID: pollID,
	})
	return err
}

// SharePoll shares a poll into the group chat stream.
func (c *Client) SharePoll(ctx context.Context, pollID string) error {
	if strings.TrimSpace(pollID) == "" {
		return errors.New("poll_id must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/poll/share", antiban.ClassWrite, "", map[string]any{
		paramPollID: pollID,
	})
	return err
}

// GetBoardList retrieves board notes, polls, and pinned items for a group.
func (c *Client) GetBoardList(ctx context.Context, groupID string) ([]BoardRecord, error) {
	data, err := c.DoEncryptedGET(ctx, svcGroupBoard, "/api/board/list", map[string]any{
		paramGroupID: groupID,
		"board_type": 0,
		paramPage:    1,
		paramCount:   50,
	})
	if err != nil {
		return nil, err
	}
	return parseBoardItems(data)
}

func parseBoardItems(data []byte) ([]BoardRecord, error) {
	var res struct {
		Items []struct {
			ID          wire.FlexibleString `json:"id"`
			BoardType   int                 `json:"boardType"`
			Title       string              `json:"title"`
			CreatorUID  wire.FlexibleString `json:"creatorId"`
			IsPinned    int                 `json:"isPinned"`
			Options     []string            `json:"options"`
			CreatedAt   wire.FlexibleInt64  `json:"createdTime"`
			MsgID       wire.FlexibleString `json:"msgId"`
			GlobalMsgID wire.FlexibleString `json:"globalMsgId"`
			CliMsgID    wire.FlexibleString `json:"cliMsgId"`
			Params      jsontext.Value      `json:"params"`
			Data        *struct {
				ID          wire.FlexibleString `json:"id"`
				Title       string              `json:"title"`
				CreatorUID  wire.FlexibleString `json:"creatorId"`
				Params      jsontext.Value      `json:"params"`
				MsgID       wire.FlexibleString `json:"msgId"`
				GlobalMsgID wire.FlexibleString `json:"globalMsgId"`
				CliMsgID    wire.FlexibleString `json:"cliMsgId"`
				CreatedAt   wire.FlexibleInt64  `json:"createdTime"`
			} `json:"data"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]BoardRecord, len(res.Items))
	for i, it := range res.Items {
		typ := "note"
		switch it.BoardType {
		case 1:
			typ = "poll"
		case 2:
			typ = "pinned_msg"
		case 3:
			typ = "reminder"
		}
		id := string(it.ID)
		title := it.Title
		creator := string(it.CreatorUID)
		createdAt := int64(it.CreatedAt)
		msgID := cleanBoardMsgID(string(it.MsgID))
		globalMsgID := cleanBoardMsgID(string(it.GlobalMsgID))
		cliMsgID := cleanBoardMsgID(string(it.CliMsgID))
		paramsRaw := it.Params
		if it.Data != nil {
			if id == "" {
				id = string(it.Data.ID)
			}
			if title == "" {
				title = it.Data.Title
			}
			if creator == "" {
				creator = string(it.Data.CreatorUID)
			}
			if createdAt == 0 {
				createdAt = int64(it.Data.CreatedAt)
			}
			if msgID == "" {
				msgID = cleanBoardMsgID(string(it.Data.MsgID))
			}
			if globalMsgID == "" {
				globalMsgID = cleanBoardMsgID(string(it.Data.GlobalMsgID))
			}
			if cliMsgID == "" {
				cliMsgID = cleanBoardMsgID(string(it.Data.CliMsgID))
			}
			if len(paramsRaw) == 0 {
				paramsRaw = it.Data.Params
			}
		}
		pTitle, pMsgID, pGlobalID, pCliID := parseBoardParamsMeta(paramsRaw)
		if title == "" {
			title = pTitle
		}
		if msgID == "" {
			msgID = pMsgID
		}
		if globalMsgID == "" {
			globalMsgID = pGlobalID
		}
		if cliMsgID == "" {
			cliMsgID = pCliID
		}
		if msgID == "" {
			msgID = globalMsgID
		}
		out[i] = BoardRecord{
			ID:          id,
			Type:        typ,
			Title:       title,
			CreatorUID:  creator,
			IsPinned:    it.IsPinned == 1 || typ == "pinned_msg",
			Options:     it.Options,
			CreatedAt:   createdAt,
			MsgID:       msgID,
			CliMsgID:    cliMsgID,
			GlobalMsgID: globalMsgID,
		}
	}
	return out, nil
}

func cleanBoardMsgID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" {
		return ""
	}
	return s
}

func parseBoardParamsMeta(raw jsontext.Value) (title, msgID, globalMsgID, cliMsgID string) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", "", "", ""
	}
	if strings.HasPrefix(trimmed, "\"") {
		var unquoted string
		if err := json.Unmarshal([]byte(trimmed), &unquoted); err == nil {
			trimmed = strings.TrimSpace(unquoted)
		}
	}
	if !strings.HasPrefix(trimmed, "{") {
		return "", "", "", ""
	}
	var p struct {
		Title       string              `json:"title"`
		Msg         string              `json:"msg"`
		Content     string              `json:"content"`
		MsgID       wire.FlexibleString `json:"msgId"`
		GlobalMsgID wire.FlexibleString `json:"globalMsgId"`
		CliMsgID    wire.FlexibleString `json:"cliMsgId"`
		ClientID    wire.FlexibleString `json:"clientId"`
		ClientMsgID wire.FlexibleString `json:"clientMsgId"`
	}
	if json.Unmarshal([]byte(trimmed), &p) != nil {
		return "", "", "", ""
	}
	title = strings.TrimSpace(p.Title)
	if title == "" {
		title = strings.TrimSpace(p.Msg)
	}
	if title == "" {
		title = strings.TrimSpace(p.Content)
	}
	globalMsgID = cleanBoardMsgID(string(p.GlobalMsgID))
	msgID = cleanBoardMsgID(string(p.MsgID))
	if msgID == "" {
		msgID = globalMsgID
	}
	cliMsgID = cleanBoardMsgID(string(p.CliMsgID))
	if cliMsgID == "" {
		cliMsgID = cleanBoardMsgID(string(p.ClientMsgID))
	}
	if cliMsgID == "" {
		cliMsgID = cleanBoardMsgID(string(p.ClientID))
	}
	return title, msgID, globalMsgID, cliMsgID
}
