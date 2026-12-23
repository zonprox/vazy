package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

// GroupLinkInfo describes a group's invite link details.
type GroupLinkInfo struct {
	GroupID      string `json:"group_id"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	AvatarURL    string `json:"avatar_url"`
	Link         string `json:"link"`
	Enabled      bool   `json:"enabled"`
	TotalMembers int    `json:"total_members,omitempty"`
}

// GroupInviteBoxEntry describes a pending group invitation in the user's invite box.
type GroupInviteBoxEntry struct {
	GroupID      string `json:"group_id"`
	GroupName    string `json:"group_name"`
	AvatarURL    string `json:"avatar_url"`
	InviterUID   string `json:"inviter_uid"`
	TotalMembers int    `json:"total_members"`
}

// EnableGroupLink enables or regenerates the invite link for groupID.
func (c *Client) EnableGroupLink(ctx context.Context, groupID string) (string, error) {
	if strings.TrimSpace(groupID) == "" {
		return "", errors.New("group_id must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/link/new", map[string]any{
		paramGroupID: groupID,
	})
	if err != nil {
		return "", err
	}
	var res struct {
		Link string `json:"link"`
	}
	_ = json.Unmarshal(data, &res)
	return res.Link, nil
}

// DisableGroupLink disables the invite link for groupID.
func (c *Client) DisableGroupLink(ctx context.Context, groupID string) error {
	if strings.TrimSpace(groupID) == "" {
		return errors.New("group_id must not be empty")
	}
	_, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/link/disable", map[string]any{
		paramGroupID: groupID,
	})
	return err
}

// GetGroupLinkDetail fetches the invite link detail for a joined group by groupID.
func (c *Client) GetGroupLinkDetail(ctx context.Context, groupID string) (GroupLinkInfo, error) {
	if strings.TrimSpace(groupID) == "" {
		return GroupLinkInfo{}, errors.New("group_id must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/link/detail", map[string]any{
		paramGroupID: groupID,
	})
	if err != nil {
		return GroupLinkInfo{}, err
	}
	var res struct {
		Link    string `json:"link"`
		Enabled int    `json:"enabled"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return GroupLinkInfo{}, err
	}
	return GroupLinkInfo{
		GroupID: groupID,
		Link:    res.Link,
		Enabled: res.Enabled == 1 || res.Link != "",
	}, nil
}

// GetGroupLinkInfo previews metadata for an external group invite URL via GET group[0] /api/group/link/ginfo.
func (c *Client) GetGroupLinkInfo(ctx context.Context, inviteLink string) (GroupRecord, error) {
	if strings.TrimSpace(inviteLink) == "" {
		return GroupRecord{}, errors.New("invite_link must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/link/ginfo", map[string]any{
		paramLink:       inviteLink,
		paramMPage:      1,
		paramAvatarSize: 120,
	})
	if err != nil {
		return GroupRecord{}, err
	}
	var res struct {
		GroupID     wire.FlexibleString `json:"groupId"`
		Name        string              `json:"name"`
		Desc        string              `json:"desc"`
		Avatar      string              `json:"avt"`
		TotalMember int                 `json:"totalMember"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return GroupRecord{}, err
	}
	return GroupRecord{
		GroupID:     string(res.GroupID),
		Name:        res.Name,
		Description: res.Desc,
		AvatarURL:   res.Avatar,
		TotalMember: res.TotalMember,
	}, nil
}

// JoinGroupLink joins a Zalo group via its invite URL.
func (c *Client) JoinGroupLink(ctx context.Context, inviteLink string) error {
	if strings.TrimSpace(inviteLink) == "" {
		return errors.New("invite_link must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/link/join", antiban.ClassWrite, map[string]any{
		paramLink: inviteLink,
	})
	return err
}

// JoinGroupByLink preserves compatibility for existing callers of JoinGroupLink.
func (c *Client) JoinGroupByLink(ctx context.Context, inviteLink string) error {
	return c.JoinGroupLink(ctx, inviteLink)
}

// GetGroupInviteBoxList lists pending group invitations in the account's invite box.
func (c *Client) GetGroupInviteBoxList(ctx context.Context, page, count int) ([]GroupInviteBoxEntry, error) {
	if page < 0 {
		page = 0
	}
	if count <= 0 {
		count = 12
	}
	data, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/inv-box/list", map[string]any{
		paramMPage:           1,
		paramPage:            page,
		"invPerPage":         count,
		"mcount":             10,
		"lastGroupId":        nil,
		paramAvatarSize:      120,
		"member_avatar_size": 120,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Invitations []struct {
			GroupInfo struct {
				GroupID     wire.FlexibleString `json:"groupId"`
				Name        string              `json:"name"`
				Avatar      string              `json:"avt"`
				TotalMember int                 `json:"totalMember"`
			} `json:"groupInfo"`
			InviterInfo struct {
				ID wire.FlexibleString `json:"id"`
			} `json:"inviterInfo"`
			InviterID wire.FlexibleString `json:"inviterId"`
		} `json:"invitations"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]GroupInviteBoxEntry, len(res.Invitations))
	for i, inv := range res.Invitations {
		out[i] = GroupInviteBoxEntry{
			GroupID:      string(inv.GroupInfo.GroupID),
			GroupName:    inv.GroupInfo.Name,
			AvatarURL:    inv.GroupInfo.Avatar,
			InviterUID:   firstNonEmptyStr(string(inv.InviterInfo.ID), string(inv.InviterID)),
			TotalMembers: inv.GroupInfo.TotalMember,
		}
	}
	return out, nil
}

// GetGroupInviteBoxInfo fetches details for one group invitation in the invite box.
func (c *Client) GetGroupInviteBoxInfo(ctx context.Context, groupID string) (GroupInviteBoxEntry, error) {
	if strings.TrimSpace(groupID) == "" {
		return GroupInviteBoxEntry{}, errors.New("group_id must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/inv-box/inv-info", map[string]any{
		"grId":     groupID,
		"mcount":   10,
		paramMPage: 1,
	})
	if err != nil {
		return GroupInviteBoxEntry{}, err
	}
	var res struct {
		GroupInfo struct {
			GroupID     wire.FlexibleString `json:"groupId"`
			Name        string              `json:"name"`
			Avatar      string              `json:"avt"`
			TotalMember int                 `json:"totalMember"`
		} `json:"groupInfo"`
		InviterInfo struct {
			ID wire.FlexibleString `json:"id"`
		} `json:"inviterInfo"`
		GroupID     wire.FlexibleString `json:"groupId"`
		Name        string              `json:"name"`
		Avatar      string              `json:"avt"`
		InviterID   wire.FlexibleString `json:"inviterId"`
		TotalMember int                 `json:"totalMember"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return GroupInviteBoxEntry{}, err
	}
	gid := firstNonEmptyStr(string(res.GroupInfo.GroupID), string(res.GroupID), groupID)
	total := res.GroupInfo.TotalMember
	if total == 0 {
		total = res.TotalMember
	}
	return GroupInviteBoxEntry{
		GroupID:      gid,
		GroupName:    firstNonEmptyStr(res.GroupInfo.Name, res.Name),
		AvatarURL:    firstNonEmptyStr(res.GroupInfo.Avatar, res.Avatar),
		InviterUID:   firstNonEmptyStr(string(res.InviterInfo.ID), string(res.InviterID)),
		TotalMembers: total,
	}, nil
}

// JoinGroupInviteBox accepts a pending group invite from the invite box.
func (c *Client) JoinGroupInviteBox(ctx context.Context, groupID string) error {
	if strings.TrimSpace(groupID) == "" {
		return errors.New("group_id must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/inv-box/join", antiban.ClassWrite, map[string]any{
		paramGroupID: groupID,
		"lang":       c.sessionLang(),
	})
	return err
}

// DeleteGroupInviteBox declines/deletes a pending group invite from the invite box.
func (c *Client) DeleteGroupInviteBox(ctx context.Context, groupID string) error {
	if strings.TrimSpace(groupID) == "" {
		return errors.New("group_id must not be empty")
	}
	invJSON, err := json.Marshal([]map[string]string{{paramGroupID: groupID}})
	if err != nil {
		return err
	}
	_, err = c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/inv-box/mdel-inv", antiban.ClassWrite, map[string]any{
		"invitations": string(invJSON),
		"block":       0,
	})
	return err
}
