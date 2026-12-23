package api

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// FriendRequestItem describes a sent, received, or recommended friend request entry.
type FriendRequestItem struct {
	UID         string `json:"user_id"`
	DisplayName string `json:"display_name"`
	AvatarURL   string `json:"avatar_url"`
	Message     string `json:"message,omitempty"`
	Source      int    `json:"source,omitempty"`
	Type        int    `json:"type,omitempty"` // 1=recommendation, 2=received request
	IsSeen      bool   `json:"is_seen,omitempty"`
	CreatedAt   int64  `json:"created_at,omitempty"`
}

// FriendRequestStatus describes the relationship/request state with a target user.
type FriendRequestStatus struct {
	UID           string `json:"uid"`
	IsFriend      bool   `json:"is_friend"`
	IsRequested   bool   `json:"is_requested"`
	IsReceiving   bool   `json:"is_receiving"`
	IsBlocked     bool   `json:"is_blocked"`
	IsFeedBlocked bool   `json:"is_feed_blocked"`
}

// SendFriendRequest sends a friend request under ClassDestructive anti-ban enforcement.
func (c *Client) SendFriendRequest(ctx context.Context, uid, message string) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/sendreq", antiban.ClassDestructive, uid, map[string]any{
		paramToID:     uid,
		"msg":         message,
		"reqsrc":      30,
		paramLanguage: c.sessionLang(),
	})
	return err
}

// AcceptFriendRequest accepts an incoming friend request from uid.
func (c *Client) AcceptFriendRequest(ctx context.Context, uid string) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/accept", antiban.ClassWrite, uid, map[string]any{
		paramFID:      uid,
		paramLanguage: c.sessionLang(),
	})
	return err
}

// RejectFriendRequest rejects an incoming friend request from uid.
func (c *Client) RejectFriendRequest(ctx context.Context, uid string) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/reject", antiban.ClassWrite, uid, map[string]any{
		paramFID: uid,
	})
	return err
}

// UndoFriendRequest cancels an outbound friend request to uid.
func (c *Client) UndoFriendRequest(ctx context.Context, uid string) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/undo", antiban.ClassWrite, uid, map[string]any{
		paramFID: uid,
	})
	return err
}

// GetSentFriendRequest lists outbound pending friend requests.
func (c *Client) GetSentFriendRequest(ctx context.Context) ([]FriendRequestItem, error) {
	data, err := c.DoEncryptedGET(ctx, svcFriend, "/api/friend/requested/list", nil)
	if err != nil {
		return nil, err
	}
	return parseFriendRequestList(data)
}

// GetFriendRecommendations fetches friend recommendations (type=1) and received requests (type=2).
func (c *Client) GetFriendRecommendations(ctx context.Context) ([]FriendRequestItem, error) {
	data, err := c.DoEncryptedGET(ctx, svcFriend, "/api/friend/recommendsv2/list", nil)
	if err != nil {
		return nil, err
	}
	return parseFriendRequestList(data)
}

// GetFriendRequestStatus checks the friendship/request status for uid.
func (c *Client) GetFriendRequestStatus(ctx context.Context, uid string) (FriendRequestStatus, error) {
	if strings.TrimSpace(uid) == "" {
		return FriendRequestStatus{}, errors.New("uid must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcFriend, "/api/friend/reqstatus", map[string]any{
		paramFID: uid,
	})
	if err != nil {
		return FriendRequestStatus{}, err
	}
	var res struct {
		IsFriend      int `json:"is_friend"`
		IsRequested   int `json:"is_requested"`
		IsReceiving   int `json:"is_receiving"`
		IsBlocked     int `json:"is_blocked"`
		IsFeedBlocked int `json:"is_feed_blocked"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return FriendRequestStatus{}, err
	}
	return FriendRequestStatus{
		UID:           uid,
		IsFriend:      res.IsFriend == 1,
		IsRequested:   res.IsRequested == 1,
		IsReceiving:   res.IsReceiving == 1,
		IsBlocked:     res.IsBlocked == 1,
		IsFeedBlocked: res.IsFeedBlocked == 1,
	}, nil
}

// RemoveFriend removes an existing friend under ClassDestructive rate limits.
func (c *Client) RemoveFriend(ctx context.Context, uid string) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/remove", antiban.ClassDestructive, uid, map[string]any{
		paramFID: uid,
	})
	return err
}

// GetAliasList returns friend and extended/stranger custom aliases,
// preferring Zalo Web's paginated /api/alias/list/v2 (zca-js PR #406) with automatic fallback to /api/alias/list.
func (c *Client) GetAliasList(ctx context.Context) (map[string]string, error) {
	if out, err := c.getAliasListV2(ctx); err == nil {
		return out, nil
	}
	data, err := c.DoEncryptedGET(ctx, svcAlias, "/api/alias/list", map[string]any{
		paramPage:  1,
		paramCount: 1000,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Items []struct {
			UserID wire.FlexibleString `json:"userId"`
			Alias  string              `json:"alias"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(res.Items))
	for _, it := range res.Items {
		if uid := string(it.UserID); uid != "" && strings.TrimSpace(it.Alias) != "" {
			out[uid] = strings.TrimSpace(it.Alias)
		}
	}
	return out, nil
}

func (c *Client) getAliasListV2(ctx context.Context) (map[string]string, error) {
	out := make(map[string]string)
	for page := 1; page <= 20; page++ {
		data, err := c.DoEncryptedGET(ctx, svcAlias, "/api/alias/list/v2", map[string]any{
			paramPage:  page,
			paramCount: 100,
		})
		if err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		var res struct {
			Items []struct {
				UserID wire.FlexibleString `json:"userId"`
				Alias  string              `json:"alias"`
			} `json:"items"`
			HasMore wire.FlexibleString `json:"hasMore"`
		}
		if err := json.Unmarshal(data, &res); err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		for _, it := range res.Items {
			if uid := string(it.UserID); uid != "" && strings.TrimSpace(it.Alias) != "" {
				out[uid] = strings.TrimSpace(it.Alias)
			}
		}
		hasMore := strings.EqualFold(strings.TrimSpace(string(res.HasMore)), "true") || strings.TrimSpace(string(res.HasMore)) == "1"
		if !hasMore || len(res.Items) == 0 {
			break
		}
	}
	return out, nil
}

// ChangeFriendAlias sets or updates a custom alias for uid.
func (c *Client) ChangeFriendAlias(ctx context.Context, uid, alias string) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcAlias, "/api/alias/update", antiban.ClassWrite, map[string]any{
		paramFriendID: uid,
		"alias":       alias,
	})
	return err
}

// RemoveFriendAlias clears a custom alias for uid.
func (c *Client) RemoveFriendAlias(ctx context.Context, uid string) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcAlias, "/api/alias/remove", antiban.ClassWrite, map[string]any{
		paramFriendID: uid,
	})
	return err
}

// BlockUser blocks messages and calls from uid.
func (c *Client) BlockUser(ctx context.Context, uid string) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/block", antiban.ClassWrite, uid, map[string]any{
		paramFID: uid,
	})
	return err
}

// UnblockUser unblocks uid.
func (c *Client) UnblockUser(ctx context.Context, uid string) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/unblock", antiban.ClassWrite, uid, map[string]any{
		paramFID: uid,
	})
	return err
}

// BlockViewFeed blocks or unblocks uid from viewing timeline feed posts.
func (c *Client) BlockViewFeed(ctx context.Context, uid string, block bool) error {
	if strings.TrimSpace(uid) == "" {
		return errors.New("uid must not be empty")
	}
	isBlock := 0
	if block {
		isBlock = 1
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/feed/block", antiban.ClassWrite, uid, map[string]any{
		paramFID:      uid,
		"isBlockFeed": isBlock,
	})
	return err
}

// GetRelatedFriendGroup returns mutual group IDs shared with uid.
func (c *Client) GetRelatedFriendGroup(ctx context.Context, uid string) ([]string, error) {
	if strings.TrimSpace(uid) == "" {
		return nil, errors.New("uid must not be empty")
	}
	data, err := c.DoEncryptedPOST(ctx, svcFriend, "/api/friend/group/related", map[string]any{
		paramFriendID: uid,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		GroupIDs []wire.FlexibleString `json:"groupRelated"`
		List     []wire.FlexibleString `json:"list"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	src := res.GroupIDs
	if len(src) == 0 {
		src = res.List
	}
	out := make([]string, len(src))
	for i, g := range src {
		out[i] = string(g)
	}
	return out, nil
}

// GetFriendBoardList lists board items (reminders/pinned entries) in a 1-1 conversation with uid.
func (c *Client) GetFriendBoardList(ctx context.Context, uid string) ([]BoardRecord, error) {
	if strings.TrimSpace(uid) == "" {
		return nil, errors.New("uid must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcFriendBoard, "/api/friendboard/list", map[string]any{
		"conversationId": uid,
		paramVersion:     0,
	})
	if err != nil {
		return nil, err
	}
	return parseBoardItems(data)
}

// SendReport reports an abusive user or group to Zalo moderation.
func (c *Client) SendReport(ctx context.Context, targetID, targetType string, reason int, content string) error {
	if strings.TrimSpace(targetID) == "" {
		return errors.New("target_id must not be empty")
	}
	params := map[string]any{
		"idTo":       targetID,
		"reason":     reason,
		paramContent: content,
	}
	if targetType == threadTypeGroup {
		params["objId"] = targetID
		params["type"] = 1
	} else {
		params["type"] = 0
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/report", antiban.ClassDestructive, targetID, params)
	return err
}

func parseFriendRequestList(data []byte) ([]FriendRequestItem, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []FriendRequestItem{}, nil
	}
	type reqWire struct {
		UID         wire.FlexibleString `json:"userId"`
		UIDAlt      wire.FlexibleString `json:"fid"`
		DisplayName string              `json:"displayName"`
		ZaloName    string              `json:"zaloName"`
		Avatar      string              `json:"avatar"`
		Desc        string              `json:"description"`
		Message     string              `json:"msg"`
		Source      int                 `json:"src"`
		Type        int                 `json:"type"`
		IsSeen      int                 `json:"isSeen"`
		CreatedAt   wire.FlexibleInt64  `json:"time"`
		FReqInfo    *struct {
			Message string             `json:"message"`
			Src     int                `json:"src"`
			Time    wire.FlexibleInt64 `json:"time"`
		} `json:"fReqInfo"`
		DataInfo *struct {
			UID         wire.FlexibleString `json:"userId"`
			DisplayName string              `json:"displayName"`
			ZaloName    string              `json:"zaloName"`
			Avatar      string              `json:"avatar"`
			Desc        string              `json:"description"`
			Src         int                 `json:"src"`
			IsSeen      int                 `json:"isSeenFriend"`
			Time        wire.FlexibleInt64  `json:"time"`
		} `json:"dataInfo"`
		RecommType int `json:"recommType"`
	}
	toItem := func(keyUID string, it reqWire) (FriendRequestItem, bool) {
		if it.DataInfo != nil {
			uid := firstNonEmptyStr(string(it.DataInfo.UID), string(it.UID), keyUID)
			if uid == "" {
				return FriendRequestItem{}, false
			}
			recType := it.Type
			if recType == 0 {
				recType = it.RecommType
			}
			return FriendRequestItem{
				UID:         uid,
				DisplayName: firstNonEmptyStr(it.DataInfo.DisplayName, it.DataInfo.ZaloName, uid),
				AvatarURL:   it.DataInfo.Avatar,
				Message:     firstNonEmptyStr(it.DataInfo.Desc, it.Message, it.Desc),
				Source:      it.DataInfo.Src,
				Type:        recType,
				IsSeen:      it.DataInfo.IsSeen == 1 || it.IsSeen == 1,
				CreatedAt:   int64(it.DataInfo.Time),
			}, true
		}
		uid := firstNonEmptyStr(string(it.UID), string(it.UIDAlt), keyUID)
		if uid == "" {
			return FriendRequestItem{}, false
		}
		msg := firstNonEmptyStr(it.Message, it.Desc)
		src := it.Source
		created := int64(it.CreatedAt)
		if it.FReqInfo != nil {
			msg = firstNonEmptyStr(it.FReqInfo.Message, msg)
			if src == 0 {
				src = it.FReqInfo.Src
			}
			if created == 0 {
				created = int64(it.FReqInfo.Time)
			}
		}
		return FriendRequestItem{
			UID:         uid,
			DisplayName: firstNonEmptyStr(it.DisplayName, it.ZaloName, uid),
			AvatarURL:   it.Avatar,
			Message:     msg,
			Source:      src,
			Type:        it.Type,
			IsSeen:      it.IsSeen == 1,
			CreatedAt:   created,
		}, true
	}

	var res struct {
		Items    []reqWire `json:"recommItems"`
		SentList []reqWire `json:"list"`
		Data     []reqWire `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &res); err == nil && (len(res.Items) > 0 || len(res.SentList) > 0 || len(res.Data) > 0) {
		src := res.Items
		if len(src) == 0 {
			src = res.SentList
		}
		if len(src) == 0 {
			src = res.Data
		}
		out := make([]FriendRequestItem, 0, len(src))
		for _, it := range src {
			if item, ok := toItem("", it); ok {
				out = append(out, item)
			}
		}
		return out, nil
	}
	if trimmed[0] == '[' {
		var direct []reqWire
		if err := json.Unmarshal(trimmed, &direct); err != nil {
			return nil, err
		}
		out := make([]FriendRequestItem, 0, len(direct))
		for _, it := range direct {
			if item, ok := toItem("", it); ok {
				out = append(out, item)
			}
		}
		return out, nil
	}
	// Zalo /api/friend/requested/list returns a JSON object keyed by userId.
	var byUID map[string]reqWire
	if err := json.Unmarshal(trimmed, &byUID); err == nil {
		out := make([]FriendRequestItem, 0, len(byUID))
		for k, it := range byUID {
			if item, ok := toItem(k, it); ok {
				out = append(out, item)
			}
		}
		return out, nil
	}
	return []FriendRequestItem{}, nil
}
