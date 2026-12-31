package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// FriendRecord describes a Personal Zalo friend or user profile entry.
type FriendRecord struct {
	UID          string `json:"userId"`
	Name         string `json:"displayName"`
	ZaloName     string `json:"zaloName,omitempty"`
	Username     string `json:"username,omitempty"`
	AvatarURL    string `json:"avatar"`
	CoverURL     string `json:"cover,omitempty"`
	Phone        string `json:"phoneNumber"`
	Gender       int    `json:"gender,omitempty"`
	DOB          string `json:"sdob,omitempty"`
	BioStatus    string `json:"status,omitempty"`
	GlobalID     string `json:"globalId,omitempty"`
	IsFriend     bool   `json:"isFr,omitempty"`
	LastActionAt int64  `json:"lastActionTime,omitempty"`
}

// LastOnlineInfo describes a user's online/last-seen status.
type LastOnlineInfo struct {
	UID          string `json:"uid"`
	IsOnline     bool   `json:"is_online"`
	LastOnlineAt int64  `json:"last_online_at"`
	ShowOnline   bool   `json:"show_online"`
}

const userInfoChunkSize = 50

type friendWire struct {
	UID          wire.FlexibleString `json:"userId"`
	UIDAlt       wire.FlexibleString `json:"uid"`
	DisplayName  string              `json:"displayName"`
	DisplayAlt   string              `json:"display_name"`
	DName        string              `json:"dName"`
	ZaloName     string              `json:"zaloName"`
	ZaloAlt      string              `json:"zalo_name"`
	Username     string              `json:"username"`
	Avatar       string              `json:"avatar"`
	Avt          string              `json:"avt"`
	Cover        string              `json:"cover"`
	Phone        string              `json:"phoneNumber"`
	Gender       int                 `json:"gender"`
	DOB          string              `json:"sdob"`
	Status       string              `json:"status"`
	GlobalID     string              `json:"globalId"`
	IsFr         int                 `json:"isFr"`
	LastActionAt wire.FlexibleInt64  `json:"lastActionTime"`
}

func (w friendWire) toRecord() FriendRecord {
	uid := strings.TrimSpace(string(w.UID))
	if uid == "" {
		uid = strings.TrimSpace(string(w.UIDAlt))
	}
	uid = strings.TrimSuffix(uid, "_0")
	name := strings.TrimSpace(firstNonEmptyStr(w.DisplayName, w.DisplayAlt, w.DName, w.ZaloName, w.ZaloAlt, w.Username))
	if name == uid {
		name = ""
	}
	zaloName := strings.TrimSpace(firstNonEmptyStr(w.ZaloName, w.ZaloAlt))
	if zaloName == uid {
		zaloName = ""
	}
	return FriendRecord{
		UID:          uid,
		Name:         name,
		ZaloName:     zaloName,
		Username:     strings.TrimSpace(w.Username),
		AvatarURL:    strings.TrimSpace(firstNonEmptyStr(w.Avatar, w.Avt)),
		CoverURL:     w.Cover,
		Phone:        w.Phone,
		Gender:       w.Gender,
		DOB:          w.DOB,
		BioStatus:    w.Status,
		GlobalID:     w.GlobalID,
		IsFriend:     w.IsFr == 1,
		LastActionAt: int64(w.LastActionAt),
	}
}

// NormalizeVNPhone converts leading "0" local Vietnamese numbers to "84" format
// when lang == "vi" (or empty default), per Personal Zalo phone lookup conventions.
func NormalizeVNPhone(phone, lang string) string {
	cleaned := strings.TrimSpace(phone)
	cleaned = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(cleaned)
	cleaned, _ = strings.CutPrefix(cleaned, "+")
	if (lang == "" || strings.EqualFold(lang, "vi")) && strings.HasPrefix(cleaned, "0") && len(cleaned) >= 9 {
		return "84" + cleaned[1:]
	}
	return cleaned
}

// GetAllFriends fetches the account's full friend list using the verified Personal Zalo wire parameters.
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
			List    []friendWire `json:"list"`
			Friends []friendWire `json:"friends"`
		}
		if wErr := json.Unmarshal(data, &wrapped); wErr != nil {
			return nil, err
		}
		rawFriends = wrapped.List
		if len(rawFriends) == 0 {
			rawFriends = wrapped.Friends
		}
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

func normalizeCleanUIDs(uids []string) []string {
	out := make([]string, 0, len(uids))
	seen := make(map[string]struct{}, len(uids))
	for _, raw := range uids {
		u := strings.TrimSuffix(strings.TrimSpace(raw), "_0")
		if u == "" {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

func decodeProfilesValue(raw jsontext.Value) []FriendRecord {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '{' {
		var mp map[string]friendWire
		if err := json.Unmarshal(trimmed, &mp); err == nil && len(mp) > 0 {
			out := make([]FriendRecord, 0, len(mp))
			for k, v := range mp {
				rec := v.toRecord()
				if rec.UID == "" {
					rec.UID = strings.TrimSuffix(strings.TrimSpace(k), "_0")
				}
				if rec.UID != "" {
					out = append(out, rec)
				}
			}
			return out
		}
	}
	if trimmed[0] == '[' {
		var arr []friendWire
		if err := json.Unmarshal(trimmed, &arr); err == nil && len(arr) > 0 {
			out := make([]FriendRecord, 0, len(arr))
			for _, v := range arr {
				rec := v.toRecord()
				if rec.UID != "" {
					out = append(out, rec)
				}
			}
			return out
		}
	}
	return nil
}

// GetUserInfo fetches detailed profiles for the specified UIDs in Anti-Ban-paced batches.
func (c *Client) GetUserInfo(ctx context.Context, uids []string) ([]FriendRecord, error) {
	cleanUIDs := normalizeCleanUIDs(uids)
	if len(cleanUIDs) == 0 {
		return nil, nil
	}
	class := antiban.ClassRead
	if len(cleanUIDs) > 5 {
		class = antiban.ClassBulk
	}
	out := make([]FriendRecord, 0, len(cleanUIDs))
	seen := make(map[string]struct{}, len(cleanUIDs))
	for start := 0; start < len(cleanUIDs); start += userInfoChunkSize {
		end := min(start+userInfoChunkSize, len(cleanUIDs))
		batch := cleanUIDs[start:end]
		formatted := make([]string, len(batch))
		for i, u := range batch {
			formatted[i] = u + "_0"
		}
		data, err := c.DoClassEncryptedPOST(ctx, svcProfile, "/api/social/friend/getprofiles/v2", class, "", map[string]any{
			"phonebook_version":   0,
			"friend_pversion_map": formatted,
			paramAvatarSize:       240,
			paramLanguage:         c.sessionLang(),
			"show_online_status":  1,
		})
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		var res struct {
			ChangedProfiles   jsontext.Value `json:"changed_profiles"`
			UnchangedProfiles jsontext.Value `json:"unchanged_profiles"`
			Profiles          jsontext.Value `json:"profiles"`
		}
		var batchRecs []FriendRecord
		if err := json.Unmarshal(data, &res); err == nil {
			batchRecs = append(batchRecs, decodeProfilesValue(res.ChangedProfiles)...)
			batchRecs = append(batchRecs, decodeProfilesValue(res.UnchangedProfiles)...)
			batchRecs = append(batchRecs, decodeProfilesValue(res.Profiles)...)
		}
		if len(batchRecs) == 0 {
			batchRecs = decodeProfilesValue(data)
		}
		for _, rec := range batchRecs {
			if rec.UID == "" {
				continue
			}
			if _, dup := seen[rec.UID]; dup {
				continue
			}
			seen[rec.UID] = struct{}{}
			out = append(out, rec)
		}
	}
	return out, nil
}

// GetMiniProfiles fetches compact profiles for a batch of UIDs in Anti-Ban-paced chunks.
func (c *Client) GetMiniProfiles(ctx context.Context, uids []string) ([]FriendRecord, error) {
	cleanUIDs := normalizeCleanUIDs(uids)
	if len(cleanUIDs) == 0 {
		return nil, nil
	}
	class := antiban.ClassRead
	if len(cleanUIDs) > 5 {
		class = antiban.ClassBulk
	}
	out := make([]FriendRecord, 0, len(cleanUIDs))
	seen := make(map[string]struct{}, len(cleanUIDs))
	for start := 0; start < len(cleanUIDs); start += userInfoChunkSize {
		end := min(start+userInfoChunkSize, len(cleanUIDs))
		batch := cleanUIDs[start:end]
		data, err := c.DoClassEncryptedPOST(ctx, svcProfile, "/api/social/friend/getminiprofiles", class, "", map[string]any{
			paramUIDs:       batch,
			paramAvatarSize: 120,
		})
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		var res struct {
			Profiles jsontext.Value `json:"profiles"`
			List     jsontext.Value `json:"list"`
		}
		if err := json.Unmarshal(data, &res); err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		batchRecs := decodeProfilesValue(res.Profiles)
		if len(batchRecs) == 0 {
			batchRecs = decodeProfilesValue(res.List)
		}
		for _, rec := range batchRecs {
			if rec.UID == "" {
				continue
			}
			if _, dup := seen[rec.UID]; dup {
				continue
			}
			seen[rec.UID] = struct{}{}
			out = append(out, rec)
		}
	}
	return out, nil
}

// GetExtraFriendInfo fetches extended profile info for friend UIDs.
func (c *Client) GetExtraFriendInfo(ctx context.Context, uids []string) (map[string]map[string]any, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	data, err := c.DoEncryptedPOST(ctx, svcFriend, "/api/friend/context/multiget", map[string]any{
		paramUIDs: uids,
	})
	if err != nil {
		return nil, err
	}
	var res map[string]map[string]any
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	return res, nil
}

// GetCloseFriends returns UIDs of friends marked as close friends.
func (c *Client) GetCloseFriends(ctx context.Context) ([]string, error) {
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/friend/getclosedfriends", nil)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []string{}, nil
	}
	if trimmed[0] == '[' {
		out, dErr := extractUIDSlice(trimmed)
		if dErr != nil {
			return nil, dErr
		}
		return out, nil
	}
	var res struct {
		CloseFriends jsontext.Value `json:"close_friends"`
		List         jsontext.Value `json:"list"`
	}
	if err := json.Unmarshal(trimmed, &res); err != nil {
		return nil, err
	}
	raw := res.CloseFriends
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = res.List
	}
	out, err := extractUIDSlice(raw)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// GetFriendOnlines returns UIDs of currently online friends.
func (c *Client) GetFriendOnlines(ctx context.Context) ([]string, error) {
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/friend/onlines", nil)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []string{}, nil
	}
	if trimmed[0] == '[' {
		out, dErr := extractUIDSlice(trimmed)
		if dErr != nil {
			return nil, dErr
		}
		return out, nil
	}
	var res struct {
		Onlines jsontext.Value `json:"onlines"`
	}
	if err := json.Unmarshal(trimmed, &res); err != nil {
		return nil, err
	}
	out, err := extractUIDSlice(res.Onlines)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// LastOnline queries the last online timestamp of uid.
func (c *Client) LastOnline(ctx context.Context, uid string) (LastOnlineInfo, error) {
	if strings.TrimSpace(uid) == "" {
		return LastOnlineInfo{}, errors.New("uid must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/profile/lastOnline", map[string]any{
		paramUID:      uid,
		"conv_type":   1,
		"is_fr":       1,
		paramLanguage: c.sessionLang(),
	})
	if err != nil {
		return LastOnlineInfo{}, err
	}
	var res struct {
		Settings struct {
			ShowOnlineStatus int `json:"show_online_status"`
		} `json:"settings"`
		LastOnline wire.FlexibleInt64 `json:"lastOnline"`
		IsOnline   bool               `json:"isOnline"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return LastOnlineInfo{}, err
	}
	return LastOnlineInfo{
		UID:          uid,
		IsOnline:     res.IsOnline,
		LastOnlineAt: int64(res.LastOnline),
		ShowOnline:   res.Settings.ShowOnlineStatus == 1,
	}, nil
}

// GetQR fetches personal QR code URLs for the specified UIDs.
func (c *Client) GetQR(ctx context.Context, uids []string) (map[string]string, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	data, err := c.DoEncryptedPOST(ctx, svcFriend, "/api/friend/mget-qr", map[string]any{
		"fids": uids,
	})
	if err != nil {
		return nil, err
	}
	var res map[string]string
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	return res, nil
}

// FindUser searches for a Zalo user by phone number (VN 0->84 normalization,
// reqSrc: 40, error_code 216 -> ErrUserNotFound without tripping Anti-Ban breaker).
func (c *Client) FindUser(ctx context.Context, phone string) (FriendRecord, error) {
	lang := c.sessionLang()
	normalized := NormalizeVNPhone(phone, lang)
	if normalized == "" {
		return FriendRecord{}, errors.New("phone must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcFriend, "/api/friend/profile/get", map[string]any{
		"phone":         normalized,
		paramAvatarSize: 240,
		paramLanguage:   lang,
		"reqSrc":        40,
	})
	if err != nil {
		if apiErr, ok := errors.AsType[*wire.APIError](err); ok && apiErr.Code == 216 {
			return FriendRecord{}, fmt.Errorf("%w: %w", ErrUserNotFound, apiErr)
		}
		return FriendRecord{}, err
	}
	var rec friendWire
	if err := json.Unmarshal(data, &rec); err != nil {
		return FriendRecord{}, err
	}
	return rec.toRecord(), nil
}

// FindUserByUsername searches for a Zalo user by username handle.
func (c *Client) FindUserByUsername(ctx context.Context, username string) (FriendRecord, error) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(username, "@"))
	if trimmed == "" {
		return FriendRecord{}, errors.New("username must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcFriend, "/api/friend/search/by-user-name", map[string]any{
		"username":      trimmed,
		paramAvatarSize: 240,
		paramLanguage:   c.sessionLang(),
	})
	if err != nil {
		if apiErr, ok := errors.AsType[*wire.APIError](err); ok && apiErr.Code == 216 {
			return FriendRecord{}, fmt.Errorf("%w: %w", ErrUserNotFound, apiErr)
		}
		return FriendRecord{}, err
	}
	var rec friendWire
	if err := json.Unmarshal(data, &rec); err != nil {
		return FriendRecord{}, err
	}
	return rec.toRecord(), nil
}

// GetMultiUsersByPhones looks up multiple phone numbers under ClassDestructive rate limits.
func (c *Client) GetMultiUsersByPhones(ctx context.Context, phones []string) ([]FriendRecord, error) {
	if len(phones) == 0 {
		return nil, nil
	}
	lang := c.sessionLang()
	normalized := make([]string, 0, len(phones))
	for _, p := range phones {
		if np := NormalizeVNPhone(p, lang); np != "" {
			normalized = append(normalized, np)
		}
	}
	if len(normalized) == 0 {
		return nil, nil
	}
	data, err := c.DoClassEncryptedGET(ctx, svcFriend, "/api/friend/profile/multiget", antiban.ClassDestructive, map[string]any{
		"phones":        normalized,
		paramAvatarSize: 240,
		paramLanguage:   lang,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Users map[string]friendWire `json:"users"`
		List  []friendWire          `json:"list"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	if len(res.Users) > 0 {
		out := make([]FriendRecord, 0, len(res.Users))
		for k, v := range res.Users {
			rec := v.toRecord()
			if rec.UID == "" {
				rec.UID = k
			}
			out = append(out, rec)
		}
		return out, nil
	}
	out := make([]FriendRecord, len(res.List))
	for i, v := range res.List {
		out[i] = v.toRecord()
	}
	return out, nil
}

// GetBlockedFriends lists blocked user profiles/UIDs via GET /api/friend/blocked/list.
func (c *Client) GetBlockedFriends(ctx context.Context) ([]FriendRecord, error) {
	data, err := c.DoEncryptedGET(ctx, svcFriend, "/api/friend/blocked/list", map[string]any{
		paramPage:  1,
		paramCount: 200,
	})
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []FriendRecord{}, nil
	}
	if recs := decodeProfilesValue(trimmed); len(recs) > 0 {
		return recs, nil
	}
	var res struct {
		List    jsontext.Value `json:"list"`
		Users   jsontext.Value `json:"users"`
		Blocked jsontext.Value `json:"blocked"`
		Items   jsontext.Value `json:"items"`
	}
	if err := json.Unmarshal(trimmed, &res); err != nil {
		if uids, uErr := extractUIDSlice(trimmed); uErr == nil {
			out := make([]FriendRecord, len(uids))
			for i, uid := range uids {
				out[i] = FriendRecord{UID: uid}
			}
			return out, nil
		}
		return nil, err
	}
	for _, cand := range []jsontext.Value{res.List, res.Users, res.Blocked, res.Items} {
		ct := bytes.TrimSpace(cand)
		if len(ct) == 0 || bytes.Equal(ct, []byte("null")) {
			continue
		}
		if recs := decodeProfilesValue(ct); len(recs) > 0 {
			return recs, nil
		}
		if uids, uErr := extractUIDSlice(ct); uErr == nil && len(uids) > 0 {
			out := make([]FriendRecord, len(uids))
			for i, uid := range uids {
				out[i] = FriendRecord{UID: uid}
			}
			return out, nil
		}
	}
	return []FriendRecord{}, nil
}

// GetProfileExtra retrieves extended social profile metadata for userID via GET /api/social/profile/extra.
func (c *Client) GetProfileExtra(ctx context.Context, userID string) (map[string]any, error) {
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return nil, errors.New("user_id must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/profile/extra", map[string]any{
		paramUID:      uid,
		paramLanguage: c.sessionLang(),
	})
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}
