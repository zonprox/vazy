package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
)

// MuteEntry describes a muted conversation and its expiration timestamp.
type MuteEntry struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	MuteUntil  int64  `json:"mute_until"` // -1 for forever, 0 for unmuted
}

// ArchivedConversation describes an archived thread.
type ArchivedConversation struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
}

// HiddenConversation describes a hidden conversation entry.
type HiddenConversation struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
}

// AutoDeleteSetting describes a conversation's auto-delete TTL configuration.
type AutoDeleteSetting struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
	TTLMs      int64  `json:"ttl_ms"`
}

// GetPinConversations returns pinned conversation thread IDs.
func (c *Client) GetPinConversations(ctx context.Context) ([]string, error) {
	data, err := c.DoEncryptedGET(ctx, svcConversation, "/api/pinconvers/list", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Conversations []wire.FlexibleString `json:"conversations"`
		Pins          []wire.FlexibleString `json:"pins"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	src := res.Conversations
	if len(src) == 0 {
		src = res.Pins
	}
	out := make([]string, len(src))
	for i, s := range src {
		out[i] = string(s)
	}
	return out, nil
}

// SetPinnedConversations pins or unpins one or more conversations.
func (c *Client) SetPinnedConversations(ctx context.Context, threadIDs []string, pinned bool) error {
	if len(threadIDs) == 0 {
		return errors.New("thread_ids must not be empty")
	}
	typeVal := 2
	if pinned {
		typeVal = 1
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcConversation, "/api/pinconvers/updatev2", antiban.ClassWrite, threadIDs[0], map[string]any{
		"conversations": threadIDs,
		"actionType":    typeVal,
	})
	return err
}

// GetMute returns muted conversations and their mute-until timestamps.
func (c *Client) GetMute(ctx context.Context) ([]MuteEntry, error) {
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/profile/getmute", nil)
	if err != nil {
		return nil, err
	}
	type muteWire struct {
		ID         wire.FlexibleString `json:"id"`
		ThreadType int                 `json:"type"`
		MuteDur    wire.FlexibleInt64  `json:"muteDuration"`
		MuteUntil  wire.FlexibleInt64  `json:"muteUntil"`
		StartTime  wire.FlexibleInt64  `json:"startTime"`
	}
	var res struct {
		ChatEntries      []muteWire `json:"chatEntries"`
		GroupChatEntries []muteWire `json:"groupChatEntries"`
		MuteEntries      []muteWire `json:"chatMutes"`
		Items            []muteWire `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	toEntry := func(it muteWire, forcedType string) MuteEntry {
		tt := forcedType
		if tt == "" {
			tt = threadTypeFromInt(it.ThreadType)
		}
		until := int64(it.MuteUntil)
		if until == 0 {
			until = int64(it.MuteDur)
		}
		return MuteEntry{
			ThreadID:   string(it.ID),
			ThreadType: tt,
			MuteUntil:  until,
		}
	}
	if len(res.ChatEntries) > 0 || len(res.GroupChatEntries) > 0 {
		out := make([]MuteEntry, 0, len(res.ChatEntries)+len(res.GroupChatEntries))
		for _, it := range res.ChatEntries {
			out = append(out, toEntry(it, threadTypeUser))
		}
		for _, it := range res.GroupChatEntries {
			out = append(out, toEntry(it, threadTypeGroup))
		}
		return out, nil
	}
	src := res.MuteEntries
	if len(src) == 0 {
		src = res.Items
	}
	out := make([]MuteEntry, len(src))
	for i, it := range src {
		out[i] = toEntry(it, "")
	}
	return out, nil
}

// SetMute mutes or unmutes a conversation (durationSec: -1 forever, 0 unmute, >0 seconds; action: 1=mute, 3=unmute).
func (c *Client) SetMute(ctx context.Context, threadID, threadType string, durationSec int64, action int) error {
	if strings.TrimSpace(threadID) == "" {
		return errors.New("thread_id must not be empty")
	}
	if action == 0 {
		if durationSec == 0 {
			action = 3
		} else {
			action = 1
		}
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcProfile, "/api/social/profile/setmute", antiban.ClassWrite, threadID, map[string]any{
		paramToID:      threadID,
		"duration":     durationSec,
		"action":       action,
		paramStartTime: 0,
		"muteType":     1,
		paramIsGroup:   threadType == threadTypeGroup,
	})
	return err
}

// UnreadConversation describes a conversation explicitly marked unread with its thread type.
type UnreadConversation struct {
	ThreadID   string `json:"thread_id"`
	ThreadType string `json:"thread_type"`
}

// GetUnreadMarkTyped returns unread-marked conversations preserving user vs group thread types.
func (c *Client) GetUnreadMarkTyped(ctx context.Context) ([]UnreadConversation, error) {
	data, err := c.DoEncryptedGET(ctx, svcConversation, "/api/conv/getUnreadMark", nil)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []UnreadConversation{}, nil
	}
	var res struct {
		Data struct {
			Convs jsontext.Value `json:"convsUser"`
			Group jsontext.Value `json:"convsGroup"`
		} `json:"data"`
		Convs jsontext.Value `json:"convsUser"`
		Group jsontext.Value `json:"convsGroup"`
	}
	if err := json.Unmarshal(trimmed, &res); err != nil {
		return nil, err
	}
	uRaw := res.Data.Convs
	if len(bytes.TrimSpace(uRaw)) == 0 {
		uRaw = res.Convs
	}
	gRaw := res.Data.Group
	if len(bytes.TrimSpace(gRaw)) == 0 {
		gRaw = res.Group
	}
	users, _ := extractUIDSlice(uRaw)
	groups, _ := extractUIDSlice(gRaw)
	out := make([]UnreadConversation, 0, len(users)+len(groups))
	for _, uid := range users {
		if uid != "" {
			out = append(out, UnreadConversation{ThreadID: uid, ThreadType: threadTypeUser})
		}
	}
	for _, gid := range groups {
		if gid != "" {
			out = append(out, UnreadConversation{ThreadID: gid, ThreadType: threadTypeGroup})
		}
	}
	return out, nil
}

// GetUnreadMark returns conversation IDs explicitly marked as unread.
func (c *Client) GetUnreadMark(ctx context.Context) ([]string, error) {
	entries, err := c.GetUnreadMarkTyped(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.ThreadID
	}
	return out, nil
}

// AddUnreadMark marks a conversation as unread.
func (c *Client) AddUnreadMark(ctx context.Context, threadID, threadType string) error {
	return c.setUnreadMark(ctx, threadID, threadType, 1)
}

// RemoveUnreadMark clears the explicit unread mark on a conversation.
func (c *Client) RemoveUnreadMark(ctx context.Context, threadID, threadType string) error {
	return c.setUnreadMark(ctx, threadID, threadType, 0)
}

func (c *Client) setUnreadMark(ctx context.Context, threadID, threadType string, status int) error {
	if strings.TrimSpace(threadID) == "" {
		return errors.New("thread_id must not be empty")
	}
	convJSON, err := json.Marshal(map[string]any{
		"convsGroup": filterConvsByType(threadID, threadType, true),
		"convsUser":  filterConvsByType(threadID, threadType, false),
	})
	if err != nil {
		return err
	}
	path := "/api/conv/addUnreadMark"
	if status == 0 {
		path = "/api/conv/removeUnreadMark"
	}
	_, err = c.DoClassEncryptedPOST(ctx, svcConversation, path, antiban.ClassWrite, threadID, map[string]any{
		"param":     string(convJSON),
		paramStatus: status,
	})
	return err
}

// GetArchivedChatList lists archived conversations.
func (c *Client) GetArchivedChatList(ctx context.Context) ([]ArchivedConversation, error) {
	data, err := c.DoEncryptedGET(ctx, svcLabel, "/api/archivedchat/list", map[string]any{
		paramVersion: 1,
	})
	if err != nil {
		return nil, err
	}
	type archWire struct {
		ID   wire.FlexibleString `json:"id"`
		Type int                 `json:"type"`
	}
	var res struct {
		Items []archWire `json:"items"`
		List  []archWire `json:"list"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	src := res.Items
	if len(src) == 0 {
		src = res.List
	}
	out := make([]ArchivedConversation, len(src))
	for i, it := range src {
		out[i] = ArchivedConversation{
			ThreadID:   string(it.ID),
			ThreadType: threadTypeFromInt(it.Type),
		}
	}
	return out, nil
}

// UpdateArchivedChatList archives or unarchives a conversation.
func (c *Client) UpdateArchivedChatList(ctx context.Context, threadID, threadType string, archive bool) error {
	if strings.TrimSpace(threadID) == "" {
		return errors.New("thread_id must not be empty")
	}
	action := 1
	if archive {
		action = 0
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcLabel, "/api/archivedchat/update", antiban.ClassWrite, threadID, map[string]any{
		"actionType": action,
		"ids": []map[string]any{{
			"id":   threadID,
			"type": threadTypeToInt(threadType),
		}},
		paramVersion: 0,
	})
	return err
}

// GetHiddenConversations retrieves the list of hidden conversations.
func (c *Client) GetHiddenConversations(ctx context.Context) ([]HiddenConversation, error) {
	data, err := c.DoEncryptedGET(ctx, svcConversation, "/api/hiddenconvers/get-all", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Threads []struct {
			ThreadID wire.FlexibleString `json:"thread_id"`
			IsGroup  int                 `json:"is_group"`
		} `json:"threads"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]HiddenConversation, len(res.Threads))
	for i, t := range res.Threads {
		tt := threadTypeUser
		if t.IsGroup == 1 {
			tt = threadTypeGroup
		}
		out[i] = HiddenConversation{
			ThreadID:   string(t.ThreadID),
			ThreadType: tt,
		}
	}
	return out, nil
}

// SetHiddenConversations hides or unhides conversations. The PIN is used only for the wire payload
// and is NEVER persisted or logged.
func (c *Client) SetHiddenConversations(ctx context.Context, threads []HiddenConversation, hidden bool, pin string) error {
	if len(threads) == 0 {
		return errors.New("threads must not be empty")
	}
	isHide := 0
	if hidden {
		isHide = 1
	}
	delThreads := make([]map[string]any, 0)
	addThreads := make([]map[string]any, 0)
	firstThreadID := ""
	for _, t := range threads {
		tid := strings.TrimSpace(t.ThreadID)
		if tid == "" {
			continue
		}
		if firstThreadID == "" {
			firstThreadID = tid
		}
		isGroup := 0
		if strings.EqualFold(strings.TrimSpace(t.ThreadType), threadTypeGroup) {
			isGroup = 1
		}
		entry := map[string]any{"thread_id": tid, "is_group": isGroup}
		if hidden {
			addThreads = append(addThreads, entry)
		} else {
			delThreads = append(delThreads, entry)
		}
	}
	if firstThreadID == "" {
		return errors.New("threads must contain at least one non-empty thread_id")
	}
	params := map[string]any{
		"add_threads": addThreads,
		"del_threads": delThreads,
		"is_hide":     isHide,
	}
	if pin != "" {
		params["pin"] = crypto.MD5Hex(pin)
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcConversation, "/api/hiddenconvers/add-remove", antiban.ClassWrite, firstThreadID, params)
	return err
}

// UpdateHiddenConversPin updates the hidden conversation PIN (never persisted locally).
func (c *Client) UpdateHiddenConversPin(ctx context.Context, oldPin, newPin string) error {
	if strings.TrimSpace(newPin) == "" {
		return errors.New("new_pin must not be empty")
	}
	params := map[string]any{
		"new_pin": crypto.MD5Hex(newPin),
	}
	if oldPin != "" {
		params["old_pin"] = crypto.MD5Hex(oldPin)
	}
	_, err := c.DoEncryptedGET(ctx, svcConversation, "/api/hiddenconvers/update-pin", params)
	return err
}

// ResetHiddenConversPin resets the hidden conversation PIN on Zalo.
func (c *Client) ResetHiddenConversPin(ctx context.Context) error {
	_, err := c.DoEncryptedGET(ctx, svcConversation, "/api/hiddenconvers/reset", map[string]any{})
	return err
}

// GetAutoDeleteChat returns auto-delete TTL settings for conversations.
func (c *Client) GetAutoDeleteChat(ctx context.Context) ([]AutoDeleteSetting, error) {
	data, err := c.DoEncryptedGET(ctx, svcConversation, "/api/conv/autodelete/getConvers", nil)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []AutoDeleteSetting{}, nil
	}
	var envelope map[string]jsontext.Value
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		return nil, err
	}
	rawList := envelope["con"+"vers"]
	if len(bytes.TrimSpace(rawList)) == 0 || bytes.Equal(bytes.TrimSpace(rawList), []byte("null")) {
		return []AutoDeleteSetting{}, nil
	}
	var entries []struct {
		ThreadID wire.FlexibleString `json:"destId"`
		IsGroup  jsontext.Value      `json:"isGroup"`
		TTLMs    wire.FlexibleInt64  `json:"ttl"`
	}
	if err := json.Unmarshal(rawList, &entries); err != nil {
		return nil, err
	}
	out := make([]AutoDeleteSetting, len(entries))
	for i, it := range entries {
		tt := threadTypeUser
		ig := bytes.TrimSpace(it.IsGroup)
		if bytes.Equal(ig, []byte("true")) || bytes.Equal(ig, []byte("1")) {
			tt = threadTypeGroup
		}
		out[i] = AutoDeleteSetting{
			ThreadID:   string(it.ThreadID),
			ThreadType: tt,
			TTLMs:      int64(it.TTLMs),
		}
	}
	return out, nil
}

// UpdateAutoDeleteChat sets the auto-delete message TTL in milliseconds (0 disables auto-delete).
func (c *Client) UpdateAutoDeleteChat(ctx context.Context, threadID, threadType string, ttlMs int64) error {
	if strings.TrimSpace(threadID) == "" {
		return errors.New("thread_id must not be empty")
	}
	isGroup := 0
	if threadType == threadTypeGroup {
		isGroup = 1
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcConversation, "/api/conv/autodelete/updateConvers", antiban.ClassWrite, threadID, map[string]any{
		paramThreadID: threadID,
		paramIsGroup:  isGroup,
		paramTTL:      ttlMs,
		"clientLang":  c.sessionLang(),
	})
	return err
}

// DeleteChat deletes a conversation's remote history starting from lastMsgID/lastCliMsgID.
func (c *Client) DeleteChat(ctx context.Context, threadID, threadType, lastMsgID, lastCliMsgID string) error {
	if strings.TrimSpace(threadID) == "" {
		return errors.New("thread_id must not be empty")
	}
	if lastCliMsgID == "" {
		lastCliMsgID = lastMsgID
	}
	cliID := newClientID()
	params := map[string]any{
		paramToID:        threadID,
		paramCliMsgID:    lastCliMsgID,
		paramGlobalMsgID: lastMsgID,
		"onlyMe":         1,
		paramClientID:    cliID,
	}
	svc := svcChat
	path := "/api/message/deleteconver"
	if threadType == threadTypeGroup {
		delete(params, "toid")
		params[paramGroupID] = threadID
		svc = svcGroup
		path = "/api/group/deleteconver"
	}
	_, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassDestructive, threadID, params)
	return err
}

func threadTypeFromInt(v int) string {
	if v == 1 {
		return threadTypeGroup
	}
	return threadTypeUser
}

func threadTypeToInt(tt string) int {
	if tt == threadTypeGroup {
		return 1
	}
	return 0
}

func filterConvsByType(threadID, threadType string, wantGroup bool) []string {
	if (threadType == threadTypeGroup) == wantGroup {
		return []string{threadID}
	}
	return []string{}
}

// GetLastMsgs fetches missed messages since sinceMs via GET /api/preloadconvers/get-last-msgs.
func (c *Client) GetLastMsgs(ctx context.Context, sinceMs int64) ([]wire.WSMessageWire, error) {
	params := map[string]any{
		"lastTime": sinceMs,
	}
	svc := svcConversation
	if len(c.Session().ServiceMapV3[svcConversation]) == 0 && len(c.Session().ServiceMapV3[svcChat]) > 0 {
		svc = svcChat
	}
	data, err := c.DoEncryptedGET(ctx, svc, "/api/preloadconvers/get-last-msgs", params)
	if err != nil && svc == svcConversation && IsHTTPNotFound(err) && len(c.Session().ServiceMapV3[svcChat]) > 0 {
		data, err = c.DoEncryptedGET(ctx, svcChat, "/api/preloadconvers/get-last-msgs", params)
	}
	if err != nil {
		return nil, err
	}
	return parseLastMsgsPayload(data)
}

func parseLastMsgsPayload(raw []byte) ([]wire.WSMessageWire, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] == '[' {
		var list []wire.WSMessageWire
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, err
		}
		return list, nil
	}
	var res struct {
		Msgs      []wire.WSMessageWire `json:"msgs"`
		GroupMsgs []wire.WSMessageWire `json:"groupMsgs"`
		Messages  []wire.WSMessageWire `json:"messages"`
		List      []wire.WSMessageWire `json:"list"`
		Data      jsontext.Value       `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &res); err != nil {
		return nil, err
	}
	out := make([]wire.WSMessageWire, 0, len(res.Msgs)+len(res.GroupMsgs)+len(res.Messages)+len(res.List))
	out = append(out, res.Msgs...)
	for _, gm := range res.GroupMsgs {
		if gm.Cmd == 0 {
			gm.Cmd = int(wire.CmdGroupMsg)
		}
		out = append(out, gm)
	}
	out = append(out, res.Messages...)
	out = append(out, res.List...)
	if len(out) == 0 && len(bytes.TrimSpace(res.Data)) > 0 {
		return parseLastMsgsPayload(res.Data)
	}
	return out, nil
}
