package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"strconv"
	"time"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// MentionSpec specifies a text mention span for outbound messages.
type MentionSpec struct {
	UID  string `json:"uid"`
	Pos  int    `json:"pos"`
	Len  int    `json:"len"`
	Type int    `json:"type"`
}

// SendMessageInput captures parameters for SendText.
type SendMessageInput struct {
	ThreadID   string
	ThreadType string // "user" | "group"
	Text       string
	QuoteMsgID string
	Mentions   []MentionSpec
	Urgency    string
}

// CloudMessage represents one historical message retrieved from getCloudMessage.
type CloudMessage struct {
	MsgID     string `json:"msg_id"`
	SenderUID string `json:"sender_uid"`
	Content   string `json:"content"`
	Timestamp int64  `json:"ts"`
}

// SendText sends a 1-1 or group text message (with optional quote, mentions, urgency).
func (c *Client) SendText(ctx context.Context, in SendMessageInput) (string, error) {
	if in.ThreadID == "" || in.Text == "" {
		return "", errors.New("thread_id and text must not be empty")
	}
	cliID := strconv.FormatInt(time.Now().UnixMilli(), 10)
	params := map[string]any{
		"message":     in.Text,
		paramClientID: cliID,
	}
	if in.QuoteMsgID != "" {
		params["qmsgId"] = in.QuoteMsgID
	}
	if len(in.Mentions) > 0 {
		params["mentionInfo"] = in.Mentions
	}
	switch in.Urgency {
	case "important":
		params["metaData"] = map[string]any{"urgency": 1}
	case "urgent":
		params["metaData"] = map[string]any{"urgency": 2}
	}

	path := "/api/message/sms"
	svc := svcChat
	if in.ThreadType == threadTypeGroup {
		path = "/api/group/sendmsg"
		svc = svcGroup
		params[paramGroupID] = in.ThreadID
		params["visibility"] = 0
	} else {
		params[paramToID] = in.ThreadID
	}

	data, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassWrite, in.ThreadID, params)
	if err != nil {
		return "", err
	}
	var res struct {
		MsgID wire.FlexibleString `json:"msgId"`
	}
	if err := json.Unmarshal(data, &res); err == nil && res.MsgID != "" {
		return string(res.MsgID), nil
	}
	return cliID, nil
}

// SendSeen sends a seen receipt for a user or group thread.
func (c *Client) SendSeen(ctx context.Context, threadID, threadType, msgID string) error {
	path := "/api/message/seenv2"
	svc := svcChat
	params := map[string]any{
		"msgInfos": map[string]any{
			"data": []map[string]any{{"cmi": msgID, "gmi": msgID, "idTo": threadID}},
		},
	}
	if threadType == threadTypeGroup {
		path = "/api/group/seenv2"
		svc = svcGroup
		params[paramGroupID] = threadID
	}
	_, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassWrite, threadID, params)
	return err
}

// SendDelivered sends a delivered receipt for a user or group thread.
func (c *Client) SendDelivered(ctx context.Context, threadID, threadType, msgID string) error {
	path := "/api/message/deliveredv2"
	svc := svcChat
	params := map[string]any{
		"msgInfos": map[string]any{
			"data": []map[string]any{{"cmi": msgID, "gmi": msgID, "idTo": threadID}},
		},
	}
	if threadType == threadTypeGroup {
		path = "/api/group/deliveredv2"
		svc = svcGroup
		params[paramGroupID] = threadID
	}
	_, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassWrite, threadID, params)
	return err
}

// SendTyping emits a typing indicator to a user or group thread.
func (c *Client) SendTyping(ctx context.Context, threadID, threadType string) error {
	path := "/api/message/typing"
	svc := svcChat
	params := map[string]any{paramToID: threadID, "destType": 3}
	if threadType == threadTypeGroup {
		path = "/api/group/typing"
		svc = svcGroup
		params = map[string]any{paramGroupID: threadID, "destType": 5}
	}
	_, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassWrite, threadID, params)
	return err
}

// AddReaction adds an emoji reaction to a message.
func (c *Client) AddReaction(ctx context.Context, threadID, threadType, msgID, icon string) error {
	path := "/api/message/reaction"
	svc := svcChat
	params := map[string]any{
		"react_list": []map[string]any{{
			"message": icon,
			"rType":   5,
			"source":  6,
			"msgId":   msgID,
		}},
		paramToID: threadID,
	}
	if threadType == threadTypeGroup {
		path = "/api/group/reaction"
		svc = svcGroup
		delete(params, paramToID)
		params[paramGroupID] = threadID
	}
	_, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassWrite, threadID, params)
	return err
}

// UndoMessage recalls a previously sent message.
func (c *Client) UndoMessage(ctx context.Context, threadID, threadType, msgID, cliMsgID string) error {
	path := "/api/message/undo"
	svc := svcChat
	params := map[string]any{
		"msgId":    msgID,
		"cliMsgId": cliMsgID,
		paramToID:  threadID,
	}
	if threadType == threadTypeGroup {
		path = "/api/group/undo"
		svc = svcGroup
		delete(params, paramToID)
		params[paramGroupID] = threadID
	}
	_, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassWrite, threadID, params)
	return err
}

// FetchCloudHistory retrieves recent and older cloud messages via getCloudMessage
// (/api/cm/getrecentv2 + /api/cm/getoldv2), halting cleanly on hasMore == 0 or error -69.
// Deprecated /api/group/history is NEVER called.
func (c *Client) FetchCloudHistory(ctx context.Context, threadID, threadType string) ([]CloudMessage, error) {
	isGroup := 0
	if threadType == threadTypeGroup {
		isGroup = 1
	}

	var all []CloudMessage
	recentData, err := c.DoEncryptedGET(ctx, svcChat, "/api/cm/getrecentv2", map[string]any{
		"threadId": threadID,
		"isGroup":  isGroup,
		paramCount: 50,
	})
	if err != nil {
		if apiErr, ok := errors.AsType[*wire.APIError](err); ok && apiErr.Code == -69 {
			return all, nil
		}
		return nil, err
	}

	page, hasMore, lastMsgID, err := parseCloudPage(recentData)
	if err != nil {
		return nil, err
	}
	all = append(all, page...)

	for pageIdx := 0; hasMore == 1 && lastMsgID != "" && pageIdx < 20; pageIdx++ {
		oldData, err := c.DoEncryptedGET(ctx, svcChat, "/api/cm/getoldv2", map[string]any{
			"threadId":  threadID,
			"isGroup":   isGroup,
			"lastMsgId": lastMsgID,
			paramCount:  50,
		})
		if err != nil {
			if apiErr, ok := errors.AsType[*wire.APIError](err); ok && apiErr.Code == -69 {
				break
			}
			return all, err
		}
		oldPage, nextMore, nextLast, err := parseCloudPage(oldData)
		if err != nil {
			return all, err
		}
		if len(oldPage) == 0 {
			break
		}
		all = append(all, oldPage...)
		hasMore = nextMore
		lastMsgID = nextLast
	}

	return all, nil
}

func parseCloudPage(raw []byte) ([]CloudMessage, int, string, error) {
	var page struct {
		HasMore int                  `json:"hasMore"`
		Msgs    []wire.WSMessageWire `json:"msgs"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, 0, "", err
	}
	out := make([]CloudMessage, 0, len(page.Msgs))
	lastID := ""
	for _, m := range page.Msgs {
		id := string(m.MsgID)
		if id != "" {
			lastID = id
		}
		var text string
		if len(m.Content) > 0 && m.Content[0] == '"' {
			_ = json.Unmarshal(m.Content, &text)
		} else {
			text = string(m.Content)
		}
		out = append(out, CloudMessage{
			MsgID:     id,
			SenderUID: string(m.UIDFrom),
			Content:   text,
			Timestamp: int64(m.TS),
		})
	}
	return out, page.HasMore, lastID, nil
}
