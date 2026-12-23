package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// ZaloSettings models the 12 Zalo privacy & account preference settings.
type ZaloSettings struct {
	ViewBirthday        int `json:"view_birthday"`         // 0=hide, 1=full, 2=day/month
	ShowOnlineStatus    int `json:"show_online_status"`    // 0/1
	DisplaySeenStatus   int `json:"display_seen_status"`   // 0/1
	AcceptStrangerMsg   int `json:"accept_stranger_msg"`   // 0/1
	AcceptStrangerCall  int `json:"accept_stranger_call"`  // 0/1
	AddFriendViaPhone   int `json:"addfriend_via_phone"`   // 0/1
	AddFriendViaQR      int `json:"addfriend_via_qr"`      // 0/1
	AddFriendViaGroup   int `json:"addfriend_via_group"`   // 0/1
	AddFriendViaContact int `json:"addfriend_via_contact"` // 0/1
	ShowSuggestFriend   int `json:"show_suggest_friend"`   // 0/1
	ArchivedChatStatus  int `json:"archived_chat_status"`  // 0/1
	EnableQuickMessage  int `json:"quick_message_status"`  // 0/1
}

// LinkedDevice describes a device session linked to the Zalo account.
type LinkedDevice struct {
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
	LastActive int64  `json:"last_active"`
	IsCurrent  bool   `json:"is_current"`
}

// GetSettings retrieves all 12 privacy & preference settings for the account.
func (c *Client) GetSettings(ctx context.Context) (ZaloSettings, error) {
	data, err := c.DoEncryptedGET(ctx, svcWPA, "/api/setting/me", nil)
	if err != nil {
		return ZaloSettings{}, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ZaloSettings{}, nil
	}
	var out ZaloSettings
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return ZaloSettings{}, err
	}
	return out, nil
}

// UpdateSettings updates the 12 Zalo privacy & preference settings.
func (c *Client) UpdateSettings(ctx context.Context, s ZaloSettings) error {
	_, err := c.DoClassEncryptedGET(ctx, svcWPA, "/api/setting/update", antiban.ClassWrite, map[string]any{
		"view_birthday":         s.ViewBirthday,
		"show_online_status":    s.ShowOnlineStatus,
		"display_seen_status":   s.DisplaySeenStatus,
		"accept_stranger_msg":   s.AcceptStrangerMsg,
		"accept_stranger_call":  s.AcceptStrangerCall,
		"addfriend_via_phone":   s.AddFriendViaPhone,
		"addfriend_via_qr":      s.AddFriendViaQR,
		"addfriend_via_group":   s.AddFriendViaGroup,
		"addfriend_via_contact": s.AddFriendViaContact,
		"show_suggest_friend":   s.ShowSuggestFriend,
		"archived_chat_status":  s.ArchivedChatStatus,
		"quick_message_status":  s.EnableQuickMessage,
	})
	return err
}

// GetListDevice retrieves the list of devices linked to this Zalo account.
func (c *Client) GetListDevice(ctx context.Context) ([]LinkedDevice, error) {
	data, err := c.DoEncryptedGET(ctx, svcAext, "/api/devices/linked", nil)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []LinkedDevice{}, nil
	}
	type devWire struct {
		DeviceID   wire.FlexibleString `json:"deviceId"`
		IDAlt      wire.FlexibleString `json:"id"`
		DeviceName string              `json:"deviceName"`
		NameAlt    string              `json:"name"`
		Platform   string              `json:"platform"`
		LastActive wire.FlexibleInt64  `json:"lastActive"`
		LastTs     wire.FlexibleInt64  `json:"lastUpdateTs"`
		IsCurrent  int                 `json:"isCurrent"`
	}
	var env struct {
		Devices jsontext.Value `json:"devices"`
		List    []devWire      `json:"list"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, err
	}
	rawDev := bytes.TrimSpace(env.Devices)
	if len(rawDev) > 0 && rawDev[0] == '{' {
		var obj struct {
			MasterID     wire.FlexibleString `json:"masterId"`
			LastUpdateTs wire.FlexibleInt64  `json:"lastUpdateTs"`
			Companions   []devWire           `json:"companions"`
		}
		if err := json.Unmarshal(rawDev, &obj); err != nil {
			return nil, err
		}
		out := make([]LinkedDevice, 0, len(obj.Companions)+1)
		if obj.MasterID != "" {
			out = append(out, LinkedDevice{
				DeviceID:   string(obj.MasterID),
				DeviceName: "Primary Device",
				Platform:   "mobile",
				LastActive: int64(obj.LastUpdateTs),
				IsCurrent:  false,
			})
		}
		for _, d := range obj.Companions {
			last := int64(d.LastActive)
			if last == 0 {
				last = int64(d.LastTs)
			}
			out = append(out, LinkedDevice{
				DeviceID:   firstNonEmptyStr(string(d.DeviceID), string(d.IDAlt)),
				DeviceName: firstNonEmptyStr(d.DeviceName, d.NameAlt, "Linked Device"),
				Platform:   d.Platform,
				LastActive: last,
				IsCurrent:  d.IsCurrent == 1,
			})
		}
		return out, nil
	}

	var src []devWire
	if len(rawDev) > 0 && rawDev[0] == '[' {
		if err := json.Unmarshal(rawDev, &src); err != nil {
			return nil, err
		}
	} else {
		src = env.List
	}
	out := make([]LinkedDevice, len(src))
	for i, d := range src {
		last := int64(d.LastActive)
		if last == 0 {
			last = int64(d.LastTs)
		}
		out[i] = LinkedDevice{
			DeviceID:   firstNonEmptyStr(string(d.DeviceID), string(d.IDAlt)),
			DeviceName: firstNonEmptyStr(d.DeviceName, d.NameAlt),
			Platform:   d.Platform,
			LastActive: last,
			IsCurrent:  d.IsCurrent == 1,
		}
	}
	return out, nil
}

// UpdateActiveStatus toggles active presence ping on Zalo.
func (c *Client) UpdateActiveStatus(ctx context.Context, active bool) error {
	status := 0
	if active {
		status = 1
	}
	_, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/profile/ping", map[string]any{
		paramStatus: status,
	})
	return err
}

// UpdateLang sets the Zalo session display language ("vi" or "en").
func (c *Client) UpdateLang(ctx context.Context, lang string) error {
	trimmed := strings.TrimSpace(lang)
	if trimmed == "" {
		return errors.New("language must not be empty")
	}
	_, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/profile/updatelang", map[string]any{
		paramLanguage: trimmed,
	})
	if err == nil {
		c.setSessionLang(trimmed)
	}
	return err
}

// LostFocus notifies Zalo that the user closed or unfocused a thread view.
func (c *Client) LostFocus(ctx context.Context, threadID, threadType string) error {
	if strings.TrimSpace(threadID) == "" {
		return errors.New("thread_id must not be empty")
	}
	isGroup := 0
	if threadType == threadTypeGroup {
		isGroup = 1
	}
	_, err := c.DoEncryptedPOST(ctx, svcProfile, "/api/social/profile/changefgtobg", map[string]any{
		paramThreadID: threadID,
		paramIsGroup:  isGroup,
	})
	return err
}
