package api

import (
	"context"
	"encoding/json/v2"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// FriendRecord describes a Personal Zalo friend entry.
type FriendRecord struct {
	UID       string `json:"userId"`
	Name      string `json:"displayName"`
	ZaloName  string `json:"zaloName,omitempty"`
	Username  string `json:"username,omitempty"`
	AvatarURL string `json:"avatar"`
	Phone     string `json:"phoneNumber"`
}

type friendWire struct {
	UID         wire.FlexibleString `json:"userId"`
	UIDAlt      wire.FlexibleString `json:"uid"`
	DisplayName string              `json:"displayName"`
	DisplayAlt  string              `json:"display_name"`
	ZaloName    string              `json:"zaloName"`
	ZaloAlt     string              `json:"zalo_name"`
	Username    string              `json:"username"`
	Avatar      string              `json:"avatar"`
	Phone       string              `json:"phoneNumber"`
}

func (w friendWire) toRecord() FriendRecord {
	uid := strings.TrimSpace(string(w.UID))
	if uid == "" {
		uid = strings.TrimSpace(string(w.UIDAlt))
	}
	name := strings.TrimSpace(w.DisplayName)
	if name == "" {
		name = strings.TrimSpace(w.DisplayAlt)
	}
	if name == "" {
		name = strings.TrimSpace(w.ZaloName)
	}
	if name == "" {
		name = strings.TrimSpace(w.ZaloAlt)
	}
	if name == "" {
		name = strings.TrimSpace(w.Username)
	}
	if name == "" {
		name = uid
	}
	return FriendRecord{
		UID:       uid,
		Name:      name,
		ZaloName:  strings.TrimSpace(w.ZaloName),
		Username:  strings.TrimSpace(w.Username),
		AvatarURL: w.Avatar,
		Phone:     w.Phone,
	}
}

// GetAllFriends fetches the account's full friend list using the exact zca-js wire params.
func (c *Client) GetAllFriends(ctx context.Context) ([]FriendRecord, error) {
	data, err := c.DoClassEncryptedGET(ctx, svcProfile, "/api/social/friend/getfriends", antiban.ClassBulk, map[string]any{
		"incInvalid":    1,
		paramPage:       1,
		paramCount:      20000,
		paramAvatarSize: 120,
		"actiontime":    0,
	})
	if err != nil {
		return nil, err
	}
	var rawFriends []friendWire
	if err := json.Unmarshal(data, &rawFriends); err != nil {
		var wrapped struct {
			List []friendWire `json:"list"`
		}
		if wErr := json.Unmarshal(data, &wrapped); wErr != nil {
			return nil, err
		}
		rawFriends = wrapped.List
	}
	out := make([]FriendRecord, 0, len(rawFriends))
	for _, rw := range rawFriends {
		rec := rw.toRecord()
		if rec.UID == "" {
			continue
		}
		out = append(out, rec)
	}
	return out, nil
}

// GetUserInfo fetches detailed profiles for the specified UIDs.
func (c *Client) GetUserInfo(ctx context.Context, uids []string) ([]FriendRecord, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	formatted := make([]string, len(uids))
	for i, u := range uids {
		formatted[i] = u + "_0"
	}
	data, err := c.DoEncryptedPOST(ctx, svcProfile, "/api/social/friend/getprofiles/v2", map[string]any{
		"phonebook_version":   0,
		"friend_pversion_map": formatted,
		paramAvatarSize:       240,
		paramLanguage:         "vi",
		"show_online_status":  1,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		ChangedProfiles map[string]FriendRecord `json:"changed_profiles"`
	}
	if err := json.Unmarshal(data, &res); err == nil && len(res.ChangedProfiles) > 0 {
		out := make([]FriendRecord, 0, len(res.ChangedProfiles))
		for k, v := range res.ChangedProfiles {
			if v.UID == "" {
				v.UID = k
			}
			out = append(out, v)
		}
		return out, nil
	}
	var list []FriendRecord
	if err := json.Unmarshal(data, &list); err == nil {
		return list, nil
	}
	return nil, nil
}

// FindUser searches for a Zalo user by phone number or username.
func (c *Client) FindUser(ctx context.Context, phone string) (FriendRecord, error) {
	data, err := c.DoEncryptedGET(ctx, svcFriend, "/api/friend/profile/get", map[string]any{
		"phone":         phone,
		paramAvatarSize: 240,
		paramLanguage:   "vi",
	})
	if err != nil {
		return FriendRecord{}, err
	}
	var rec FriendRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return FriendRecord{}, err
	}
	return rec, nil
}

// GetAliasList returns friend custom aliases.
func (c *Client) GetAliasList(ctx context.Context) (map[string]string, error) {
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
		out[string(it.UserID)] = it.Alias
	}
	return out, nil
}

// GetOnlineFriends returns UIDs of currently online friends.
func (c *Client) GetOnlineFriends(ctx context.Context) ([]string, error) {
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/friend/onlines", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Onlines []wire.FlexibleString `json:"onlines"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]string, len(res.Onlines))
	for i, u := range res.Onlines {
		out[i] = string(u)
	}
	return out, nil
}

// SendFriendRequest sends a friend request to uid.
func (c *Client) SendFriendRequest(ctx context.Context, uid, message string) error {
	_, err := c.DoClassEncryptedPOST(ctx, svcFriend, "/api/friend/sendreq", antiban.ClassWrite, uid, map[string]any{
		paramToID:     uid,
		"msg":         message,
		"reqsrc":      30,
		paramLanguage: "vi",
	})
	return err
}

// AcceptFriendRequest accepts an incoming friend request from uid.
func (c *Client) AcceptFriendRequest(ctx context.Context, uid string) error {
	_, err := c.DoEncryptedPOST(ctx, svcFriend, "/api/friend/accept", map[string]any{
		"fid":         uid,
		paramLanguage: "vi",
	})
	return err
}
