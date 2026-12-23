package api

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"

	"vazy/internal/zalo/wire"
)

// EncryptGlobalID encrypts a raw user/group ID into a Zalo Global ID (matching zca-js encryptGlobalID.ts).
func (c *Client) EncryptGlobalID(ctx context.Context, id string) (string, error) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return "", errors.New("id must not be empty")
	}
	uidsJSON, err := json.Marshal([]string{trimmed})
	if err != nil {
		return "", err
	}
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/gid/encrypt", map[string]any{
		"noiseUids": string(uidsJSON),
	})
	if err != nil {
		return "", err
	}
	var wrapped struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil && len(wrapped.Data) > 0 {
		if gid := strings.TrimSpace(wrapped.Data[trimmed]); gid != "" {
			return gid, nil
		}
		for _, v := range wrapped.Data {
			if s := strings.TrimSpace(v); s != "" {
				return s, nil
			}
		}
	}
	var flat map[string]string
	if err := json.Unmarshal(data, &flat); err == nil && len(flat) > 0 {
		if gid := strings.TrimSpace(flat[trimmed]); gid != "" {
			return gid, nil
		}
		if gid := firstNonEmptyStr(flat["globalId"], flat["gid"]); gid != "" {
			return gid, nil
		}
	}
	return "", nil
}

// DecryptGlobalID resolves encrypted Zalo Global IDs back to plain user/group IDs (matching zca-js decryptGlobalID.ts).
func (c *Client) DecryptGlobalID(ctx context.Context, globalIDs []string) (map[string]string, error) {
	if len(globalIDs) == 0 {
		return nil, nil
	}
	gidsJSON, err := json.Marshal(globalIDs)
	if err != nil {
		return nil, err
	}
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/gid/decrypt", map[string]any{
		"globalUids": string(gidsJSON),
	})
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil && len(wrapped.Data) > 0 {
		return wrapped.Data, nil
	}
	var res map[string]string
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	return res, nil
}

// RequestOldMessages requests historical messages over WebSocket (cmds 510 user / 511 group, subCmd 1),
// matching zca-js listen.ts requestOldMessages(threadType, lastMsgId).
func (c *Client) RequestOldMessages(ctx context.Context, threadID, threadType, lastMsgID string) (jsontext.Value, error) {
	wsTr, err := c.getWSTransport()
	if err != nil {
		return nil, err
	}
	cmd := wire.CmdOldUserMsgs
	if threadType == threadTypeGroup {
		cmd = wire.CmdOldGroupMsgs
	}
	var lastID any
	if trimmed := strings.TrimSpace(lastMsgID); trimmed != "" {
		lastID = trimmed
	}
	payload := map[string]any{
		"first":  true,
		"lastId": lastID,
		"preIds": []string{},
	}
	if trimmedTID := strings.TrimSpace(threadID); trimmedTID != "" {
		payload[paramThreadID] = trimmedTID
	}
	return wsTr.RequestWS(ctx, cmd, 1, payload)
}

// RequestOldReactions requests historical reactions over WebSocket (cmds 610 user / 611 group, subCmd 1),
// matching zca-js listen.ts requestOldReactions(threadType, lastMsgId).
func (c *Client) RequestOldReactions(ctx context.Context, threadType, lastMsgID string) (jsontext.Value, error) {
	wsTr, err := c.getWSTransport()
	if err != nil {
		return nil, err
	}
	cmd := wire.CmdReactionUser
	if threadType == threadTypeGroup {
		cmd = wire.CmdReactionGroup
	}
	var lastID any
	if trimmed := strings.TrimSpace(lastMsgID); trimmed != "" {
		lastID = trimmed
	}
	return wsTr.RequestWS(ctx, cmd, 1, map[string]any{
		"first":  true,
		"lastId": lastID,
		"preIds": []string{},
	})
}

// SyncMessages triggers a correlated Sync v2 RPC frame (cmd 590 -> 592) via WebSocket.
func (c *Client) SyncMessages(ctx context.Context, cursor string) (jsontext.Value, error) {
	wsTr, err := c.getWSTransport()
	if err != nil {
		return nil, err
	}
	return wsTr.RequestWS(ctx, wire.CmdSyncV2Sync, 0, map[string]any{
		"imei":   c.Session().IMEI,
		"cursor": cursor,
	})
}
