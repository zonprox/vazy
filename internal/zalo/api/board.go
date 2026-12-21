package api

import (
	"context"
	"encoding/json/v2"

	"vazy/internal/zalo/wire"
)

// ReminderRecord describes a Zalo reminder.
type ReminderRecord struct {
	ReminderID string `json:"reminder_id"`
	ThreadID   string `json:"thread_id"`
	Title      string `json:"title"`
	StartAt    int64  `json:"start_at"`
	RepeatMode int    `json:"repeat_mode"`
}

// ReminderResponseRecord describes a participant response to a reminder.
type ReminderResponseRecord struct {
	UserID string `json:"user_id"`
	Status int    `json:"status"`
}

// BoardRecord describes a group board note or poll.
type BoardRecord struct {
	ID        string   `json:"id"`
	Type      string   `json:"type"`
	Title     string   `json:"title"`
	Options   []string `json:"options,omitempty"`
	CreatedAt int64    `json:"created_at"`
}

// CreateReminder creates a reminder in a 1-1 or group thread.
func (c *Client) CreateReminder(ctx context.Context, threadID, threadType, title string, startAt int64) (string, error) {
	path := "/api/reminder/create"
	svc := svcChat
	params := map[string]any{
		"objectData": map[string]any{
			paramToUID:     threadID,
			paramType:      0,
			paramTitle:     title,
			paramStartTime: startAt,
			"repeat":       0,
		},
	}
	if threadType == threadTypeGroup {
		path = "/api/board/topic/createv2"
		svc = svcGroupBoard
		params = map[string]any{
			paramGroupID:   threadID,
			paramTitle:     title,
			paramStartTime: startAt,
			"repeat":       0,
		}
	}
	data, err := c.DoEncryptedPOST(ctx, svc, path, params)
	if err != nil {
		return "", err
	}
	var res struct {
		ID         wire.FlexibleString `json:"id"`
		ReminderID wire.FlexibleString `json:"reminderId"`
		TopicID    wire.FlexibleString `json:"topicId"`
	}
	if err := json.Unmarshal(data, &res); err == nil {
		if res.ID != "" {
			return string(res.ID), nil
		}
		if res.ReminderID != "" {
			return string(res.ReminderID), nil
		}
		return string(res.TopicID), nil
	}
	return "", nil
}

// EditReminder updates an existing reminder.
func (c *Client) EditReminder(ctx context.Context, threadID, threadType, reminderID, title string, startAt int64) error {
	path := "/api/reminder/edit"
	svc := svcChat
	params := map[string]any{
		"reminderId":   reminderID,
		paramToUID:     threadID,
		paramTitle:     title,
		paramStartTime: startAt,
	}
	if threadType == threadTypeGroup {
		path = "/api/board/topic/updatev2"
		svc = svcGroupBoard
		params = map[string]any{
			paramGroupID:   threadID,
			paramTopicID:   reminderID,
			paramTitle:     title,
			paramStartTime: startAt,
		}
	}
	_, err := c.DoEncryptedPOST(ctx, svc, path, params)
	return err
}

// RemoveReminder deletes a reminder.
func (c *Client) RemoveReminder(ctx context.Context, threadID, threadType, reminderID string) error {
	path := "/api/reminder/remove"
	svc := svcChat
	params := map[string]any{"reminderId": reminderID, paramToUID: threadID}
	if threadType == threadTypeGroup {
		path = "/api/board/topic/remove"
		svc = svcGroupBoard
		params = map[string]any{paramGroupID: threadID, paramTopicID: reminderID}
	}
	_, err := c.DoEncryptedPOST(ctx, svc, path, params)
	return err
}

// GetReminders lists reminders for a thread.
func (c *Client) GetReminders(ctx context.Context, threadID, threadType string) ([]ReminderRecord, error) {
	path := "/api/reminder/list"
	svc := svcChat
	params := map[string]any{paramToUID: threadID, paramPage: 1, paramCount: 50}
	if threadType == threadTypeGroup {
		path = "/api/board/topic/list"
		svc = svcGroupBoard
		params = map[string]any{paramGroupID: threadID, paramPage: 1, paramCount: 50}
	}
	data, err := c.DoEncryptedGET(ctx, svc, path, params)
	if err != nil {
		return nil, err
	}
	var res struct {
		Items []struct {
			ID        wire.FlexibleString `json:"id"`
			Title     string              `json:"title"`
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
			StartAt:    int64(it.StartTime),
			RepeatMode: it.Repeat,
		}
	}
	return out, nil
}

// GetReminderResponses returns participant responses for a reminder.
func (c *Client) GetReminderResponses(ctx context.Context, reminderID string) ([]ReminderResponseRecord, error) {
	data, err := c.DoEncryptedGET(ctx, svcGroupBoard, "/api/board/topic/get-responses", map[string]any{
		paramTopicID: reminderID,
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

// CreateNote creates a group board note.
func (c *Client) CreateNote(ctx context.Context, groupID, title string, pin bool) (string, error) {
	pinVal := 0
	if pin {
		pinVal = 1
	}
	data, err := c.DoEncryptedPOST(ctx, svcGroupBoard, "/api/board/note/create", map[string]any{
		paramGroupID: groupID,
		paramTitle:   title,
		"pinAct":     pinVal,
		paramType:    0,
		"src":        -1,
	})
	if err != nil {
		return "", err
	}
	var res struct {
		ID wire.FlexibleString `json:"id"`
	}
	_ = json.Unmarshal(data, &res)
	return string(res.ID), nil
}

// EditNote updates an existing group board note.
func (c *Client) EditNote(ctx context.Context, groupID, noteID, title string, pin bool) error {
	pinVal := 0
	if pin {
		pinVal = 1
	}
	_, err := c.DoEncryptedPOST(ctx, svcGroupBoard, "/api/board/note/update", map[string]any{
		paramGroupID: groupID,
		paramTopicID: noteID,
		paramTitle:   title,
		"pinAct":     pinVal,
	})
	return err
}

// CreatePoll creates a group poll.
func (c *Client) CreatePoll(ctx context.Context, groupID, question string, options []string, multiChoice bool) (string, error) {
	data, err := c.DoEncryptedPOST(ctx, svcGroupPoll, "/api/poll/create", map[string]any{
		"group_id":            groupID,
		"question":            question,
		"options":             options,
		"allow_multi_choices": multiChoice,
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

// VotePoll casts votes on a group poll.
func (c *Client) VotePoll(ctx context.Context, pollID string, optionIDs []int) error {
	_, err := c.DoEncryptedPOST(ctx, svcGroupPoll, "/api/poll/vote", map[string]any{
		"poll_id":    pollID,
		"option_ids": optionIDs,
	})
	return err
}

// GetBoardList retrieves board notes and polls for a group.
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
	var res struct {
		Items []struct {
			ID        wire.FlexibleString `json:"id"`
			BoardType int                 `json:"boardType"`
			Title     string              `json:"title"`
			Options   []string            `json:"options"`
			CreatedAt wire.FlexibleInt64  `json:"createdTime"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]BoardRecord, len(res.Items))
	for i, it := range res.Items {
		typ := "note"
		if it.BoardType == 1 {
			typ = "poll"
		}
		out[i] = BoardRecord{
			ID:        string(it.ID),
			Type:      typ,
			Title:     it.Title,
			Options:   it.Options,
			CreatedAt: int64(it.CreatedAt),
		}
	}
	return out, nil
}
