package api

import (
	"context"
	"encoding/json/v2"
	"maps"
	"slices"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

const groupInfoChunkSize = 40

// GroupRecord describes a Personal Zalo group.
type GroupRecord struct {
	GroupID    string   `json:"group_id"`
	Name       string   `json:"name"`
	AvatarURL  string   `json:"avatar_url"`
	MemberUIDs []string `json:"member_uids"`
}

// GetAllGroups returns all joined group IDs and metadata via group_poll /api/group/getlg/v4
// (matching zca-js getAllGroups.ts: plain authenticated GET without encrypted params),
// then resolves names in Anti-Ban-paced batches via /api/group/getmg-v2.
func (c *Client) GetAllGroups(ctx context.Context) ([]GroupRecord, error) {
	data, err := c.DoUnencryptedGET(ctx, svcGroupPoll, "/api/group/getlg/v4", antiban.ClassBulk, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		GridVerMap map[string]any `json:"gridVerMap"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(res.GridVerMap))
	for id := range res.GridVerMap {
		if id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	slices.Sort(ids)

	// Fetch group details in conservative Anti-Ban batches so large accounts never trigger bulk flags.
	var out []GroupRecord
	for start := 0; start < len(ids); start += groupInfoChunkSize {
		end := min(start+groupInfoChunkSize, len(ids))
		batchIDs := ids[start:end]
		batch, batchErr := c.GetGroupInfo(ctx, batchIDs)
		if batchErr != nil {
			// Preserve already-fetched groups and add ID-only fallbacks for the failed batch
			// unless every single batch fails.
			if len(out) == 0 && start == 0 && end == len(ids) {
				return nil, batchErr
			}
			for _, id := range batchIDs {
				out = append(out, GroupRecord{GroupID: id, Name: "Group " + id})
			}
			continue
		}
		out = append(out, batch...)
	}
	return out, nil
}

// GetGroupInfo fetches detailed metadata for groupIDs via /api/group/getmg-v2.
// Per zca-js getGroupInfo.ts, gridVerMap MUST be a JSON-encoded string inside the encrypted payload.
func (c *Client) GetGroupInfo(ctx context.Context, groupIDs []string) ([]GroupRecord, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}
	gridVerMap := make(map[string]int, len(groupIDs))
	for _, id := range groupIDs {
		gridVerMap[id] = 0
	}
	gridVerJSON, err := json.Marshal(gridVerMap)
	if err != nil {
		return nil, err
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/group/getmg-v2", antiban.ClassBulk, "", map[string]any{
		"gridVerMap": string(gridVerJSON),
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		GridInfoMap map[string]struct {
			GroupID   wire.FlexibleString   `json:"groupId"`
			Name      string                `json:"name"`
			Avatar    string                `json:"avt"`
			FullAvt   string                `json:"fullAvt"`
			MemIDs    []wire.FlexibleString `json:"memVerList"`
			MemberIDs []wire.FlexibleString `json:"memberIds"`
		} `json:"gridInfoMap"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]GroupRecord, 0, len(res.GridInfoMap))
	for k, g := range res.GridInfoMap {
		gid := string(g.GroupID)
		if gid == "" {
			gid = k
		}
		avt := g.FullAvt
		if avt == "" {
			avt = g.Avatar
		}
		rawMems := g.MemberIDs
		if len(rawMems) == 0 {
			rawMems = g.MemIDs
		}
		members := make([]string, len(rawMems))
		for i, m := range rawMems {
			members[i] = string(m)
		}
		out = append(out, GroupRecord{
			GroupID:    gid,
			Name:       g.Name,
			AvatarURL:  avt,
			MemberUIDs: members,
		})
	}
	return out, nil
}

// GetGroupMembersInfo fetches member profiles via /api/social/group/getmeminfo.
func (c *Client) GetGroupMembersInfo(ctx context.Context, memberUIDs []string) ([]FriendRecord, error) {
	if len(memberUIDs) == 0 {
		return nil, nil
	}
	data, err := c.DoEncryptedPOST(ctx, svcProfile, "/api/social/group/getmeminfo", map[string]any{
		"friend_pversion_map": memberUIDs,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Profiles map[string]FriendRecord `json:"profiles"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]FriendRecord, 0, len(res.Profiles))
	for k, p := range res.Profiles {
		if p.UID == "" {
			p.UID = k
		}
		out = append(out, p)
	}
	return out, nil
}

// GetGroupLinkInfo resolves metadata for a Zalo group invite link.
func (c *Client) GetGroupLinkInfo(ctx context.Context, inviteLink string) (GroupRecord, error) {
	data, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/link/detail", map[string]any{
		paramLink: inviteLink,
		paramPage: 1,
	})
	if err != nil {
		return GroupRecord{}, err
	}
	var res struct {
		GroupID wire.FlexibleString `json:"groupId"`
		Name    string              `json:"name"`
		Avatar  string              `json:"avt"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return GroupRecord{}, err
	}
	return GroupRecord{GroupID: string(res.GroupID), Name: res.Name, AvatarURL: res.Avatar}, nil
}

// JoinGroupByLink joins a Zalo group via its invite link.
func (c *Client) JoinGroupByLink(ctx context.Context, inviteLink string) error {
	_, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/link/join", map[string]any{
		paramLink: inviteLink,
	})
	return err
}

// UpdateGroupSettings updates group settings flags.
func (c *Client) UpdateGroupSettings(ctx context.Context, groupID string, settings map[string]any) error {
	params := map[string]any{paramGroupID: groupID}
	maps.Copy(params, settings)
	_, err := c.DoEncryptedPOST(ctx, svcGroup, "/api/group/setting/update", params)
	return err
}

// AddUserToGroup adds members to a Zalo group.
func (c *Client) AddUserToGroup(ctx context.Context, groupID string, memberUIDs []string) error {
	_, err := c.DoEncryptedPOST(ctx, svcGroup, "/api/group/add", map[string]any{
		paramGroupID: groupID,
		"members":    memberUIDs,
	})
	return err
}

// GetPendingGroupMembers lists pending join requests for a group.
func (c *Client) GetPendingGroupMembers(ctx context.Context, groupID string) ([]string, error) {
	data, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/pending-mems/list", map[string]any{
		paramGroupID: groupID,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Users []wire.FlexibleString `json:"users"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]string, len(res.Users))
	for i, u := range res.Users {
		out[i] = string(u)
	}
	return out, nil
}
