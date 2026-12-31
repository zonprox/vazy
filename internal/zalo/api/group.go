package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

const groupInfoChunkSize = 40

// GroupRecord describes a Personal Zalo group or community.
type GroupRecord struct {
	GroupID     string         `json:"group_id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	GroupType   int            `json:"group_type,omitempty"` // 1=group, 2=community
	AvatarURL   string         `json:"avatar_url"`
	CreatorUID  string         `json:"creator_uid,omitempty"`
	AdminUIDs   []string       `json:"admin_uids,omitempty"`
	MemberUIDs  []string       `json:"member_uids"`
	TotalMember int            `json:"total_member,omitempty"`
	MaxMember   int            `json:"max_member,omitempty"`
	GlobalID    string         `json:"global_id,omitempty"`
	Settings    map[string]any `json:"settings,omitempty"`
}

// GroupSettingsInput captures all 10 group permission flags plus moderation flags.
type GroupSettingsInput struct {
	BlockName        *bool `json:"blockName,omitempty"`
	SignAdminMsg     *bool `json:"signAdminMsg,omitempty"`
	AddMemberOnly    *bool `json:"addMemberOnly,omitempty"`
	SetTopicOnly     *bool `json:"setTopicOnly,omitempty"`
	EnableMsgHistory *bool `json:"enableMsgHistory,omitempty"`
	JoinAppr         *bool `json:"joinAppr,omitempty"`
	LockCreatePost   *bool `json:"lockCreatePost,omitempty"`
	LockCreatePoll   *bool `json:"lockCreatePoll,omitempty"`
	LockSendMsg      *bool `json:"lockSendMsg,omitempty"`
	LockViewMember   *bool `json:"lockViewMember,omitempty"`
	BlockedMembers   []any `json:"blocked_members,omitempty"`
	BannFeature      int   `json:"bannFeature,omitempty"`
	DirtyMedia       int   `json:"dirtyMedia,omitempty"`
	BanDuration      int   `json:"banDuration,omitempty"`
}

// CreateGroupInput specifies options for CreateGroup.
type CreateGroupInput struct {
	Name       string
	MemberUIDs []string
	AvatarData []byte
	AvatarName string
}

// GetAllGroups returns all joined group IDs and metadata via group_poll /api/group/getlg/v4
// (plain authenticated GET without encrypted params), then resolves names in Anti-Ban-paced
// batches via /api/group/getmg-v2.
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

	var out []GroupRecord
	for start := 0; start < len(ids); start += groupInfoChunkSize {
		end := min(start+groupInfoChunkSize, len(ids))
		batchIDs := ids[start:end]
		batch, batchErr := c.GetGroupInfo(ctx, batchIDs)
		if batchErr != nil {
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
			GroupID     wire.FlexibleString   `json:"groupId"`
			Name        string                `json:"name"`
			Desc        string                `json:"desc"`
			Type        int                   `json:"type"`
			Avatar      string                `json:"avt"`
			FullAvt     string                `json:"fullAvt"`
			CreatorID   wire.FlexibleString   `json:"creatorId"`
			AdminIDs    []wire.FlexibleString `json:"adminIds"`
			MemIDs      []wire.FlexibleString `json:"memVerList"`
			MemberIDs   []wire.FlexibleString `json:"memberIds"`
			TotalMember int                   `json:"totalMember"`
			MaxMember   int                   `json:"maxMember"`
			GlobalID    string                `json:"globalId"`
			Setting     map[string]any        `json:"setting"`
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
		avt := firstNonEmptyStr(g.FullAvt, g.Avatar)
		rawMems := g.MemberIDs
		if len(rawMems) == 0 {
			rawMems = g.MemIDs
		}
		members := make([]string, len(rawMems))
		for i, m := range rawMems {
			members[i] = string(m)
		}
		admins := make([]string, len(g.AdminIDs))
		for i, a := range g.AdminIDs {
			admins[i] = string(a)
		}
		out = append(out, GroupRecord{
			GroupID:     gid,
			Name:        g.Name,
			Description: g.Desc,
			GroupType:   g.Type,
			AvatarURL:   avt,
			CreatorUID:  string(g.CreatorID),
			AdminUIDs:   admins,
			MemberUIDs:  members,
			TotalMember: g.TotalMember,
			MaxMember:   g.MaxMember,
			GlobalID:    g.GlobalID,
			Settings:    g.Setting,
		})
	}
	return out, nil
}

// GetExtraGroupInfo fetches extended metadata for a group.
func (c *Client) GetExtraGroupInfo(ctx context.Context, groupID string) (map[string]any, error) {
	if strings.TrimSpace(groupID) == "" {
		return nil, errors.New("group_id must not be empty")
	}
	data, err := c.DoEncryptedPOST(ctx, svcGroup, "/api/group/userctx/multiget", map[string]any{
		paramGroupID: groupID,
	})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetGroupMembersInfo fetches member profiles via GET profile[0] /api/social/group/members
// with friend_pversion_map entries suffixed with "_0".
func (c *Client) GetGroupMembersInfo(ctx context.Context, memberUIDs []string) ([]FriendRecord, error) {
	if len(memberUIDs) == 0 {
		return nil, nil
	}
	formatted := make([]string, len(memberUIDs))
	for i, u := range memberUIDs {
		if strings.HasSuffix(u, "_0") {
			formatted[i] = u
		} else {
			formatted[i] = u + "_0"
		}
	}
	data, err := c.DoEncryptedGET(ctx, svcProfile, "/api/social/group/members", map[string]any{
		"friend_pversion_map": formatted,
		paramAvatarSize:       240,
		paramLanguage:         c.sessionLang(),
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Profiles map[string]friendWire `json:"profiles"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	out := make([]FriendRecord, 0, len(res.Profiles))
	for k, p := range res.Profiles {
		rec := p.toRecord()
		if rec.UID == "" {
			rec.UID = k
		}
		out = append(out, rec)
	}
	return out, nil
}

// CreateGroup creates a new Personal Zalo group.
func (c *Client) CreateGroup(ctx context.Context, in CreateGroupInput) (GroupRecord, error) {
	if len(in.MemberUIDs) == 0 {
		return GroupRecord{}, errors.New("at least one member_uid is required")
	}
	if len(in.AvatarData) > 0 {
		if _, _, _, err := ValidateImageUpload(in.AvatarData, DefaultMaxImageUploadBytes, DefaultMinImageDim, DefaultMaxImageDim); err != nil {
			return GroupRecord{}, err
		}
	}
	memberTypes := make([]int, len(in.MemberUIDs))
	for i := range memberTypes {
		memberTypes[i] = -1
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/group/create/v2", antiban.ClassWrite, "", map[string]any{
		paramName:     in.Name,
		paramMembers:  in.MemberUIDs,
		"memberTypes": memberTypes,
		paramClientID: newClientID(),
		"avatar":      "",
		paramLanguage: c.sessionLang(),
	})
	if err != nil {
		return GroupRecord{}, err
	}
	var res struct {
		GroupID    wire.FlexibleString   `json:"groupId"`
		SucessMems []wire.FlexibleString `json:"sucessMembers"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return GroupRecord{}, err
	}
	gid := string(res.GroupID)
	if gid != "" && len(in.AvatarData) > 0 {
		_ = c.ChangeGroupAvatar(ctx, gid, in.AvatarData)
	}
	return GroupRecord{
		GroupID:    gid,
		Name:       in.Name,
		MemberUIDs: in.MemberUIDs,
	}, nil
}

// ChangeGroupName renames a group.
func (c *Client) ChangeGroupName(ctx context.Context, groupID, name string) error {
	if strings.TrimSpace(groupID) == "" || strings.TrimSpace(name) == "" {
		return errors.New("group_id and name must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/group/updateinfo", antiban.ClassWrite, groupID, map[string]any{
		paramGroupID: groupID,
		paramName:    name,
	})
	return err
}

// ChangeGroupAvatar validates and uploads a new group avatar image.
func (c *Client) ChangeGroupAvatar(ctx context.Context, groupID string, imageBytes []byte) error {
	if strings.TrimSpace(groupID) == "" {
		return errors.New("group_id must not be empty")
	}
	_, _, mimeType, err := ValidateImageUpload(imageBytes, DefaultMaxImageUploadBytes, DefaultMinImageDim, DefaultMaxImageDim)
	if err != nil {
		return err
	}
	ext := extJPG
	switch mimeType {
	case mimeImagePNG:
		ext = extPNG
	case mimeImageWebP:
		ext = extWebP
	}
	_, err = c.doMultipartUploadWithQuery(
		ctx,
		svcGroup,
		"/api/group/changeavatar",
		"fileContent",
		"group_avatar"+ext,
		imageBytes,
		map[string]string{paramGroupID: groupID},
		map[string]any{paramGroupID: groupID},
	)
	return err
}

// UpdateGroupSettings updates group settings via GET group[0] /api/group/setting/update.
func (c *Client) UpdateGroupSettings(ctx context.Context, groupID string, settings map[string]any) error {
	if strings.TrimSpace(groupID) == "" {
		return errors.New("group_id must not be empty")
	}
	params := map[string]any{
		paramGroupID:      groupID,
		"blocked_members": []any{},
		"bannFeature":     0,
		"dirtyMedia":      0,
		"banDuration":     0,
	}
	maps.Copy(params, settings)
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/setting/update", antiban.ClassWrite, params)
	return err
}

// UpdateGroupSettingsTyped applies typed 9-flag group settings via UpdateGroupSettings.
func (c *Client) UpdateGroupSettingsTyped(ctx context.Context, groupID string, in GroupSettingsInput) error {
	m := make(map[string]any)
	setFlag := func(key string, val *bool) {
		if val == nil {
			return
		}
		if *val {
			m[key] = 1
		} else {
			m[key] = 0
		}
	}
	setFlag("blockName", in.BlockName)
	setFlag("signAdminMsg", in.SignAdminMsg)
	setFlag("addMemberOnly", in.AddMemberOnly)
	setFlag("setTopicOnly", in.SetTopicOnly)
	setFlag("enableMsgHistory", in.EnableMsgHistory)
	setFlag("joinAppr", in.JoinAppr)
	setFlag("lockCreatePost", in.LockCreatePost)
	setFlag("lockCreatePoll", in.LockCreatePoll)
	setFlag("lockSendMsg", in.LockSendMsg)
	setFlag("lockViewMember", in.LockViewMember)
	if in.BlockedMembers != nil {
		m["blocked_members"] = in.BlockedMembers
	}
	m["bannFeature"] = in.BannFeature
	m["dirtyMedia"] = in.DirtyMedia
	m["banDuration"] = in.BanDuration
	return c.UpdateGroupSettings(ctx, groupID, m)
}

// UpgradeGroupToCommunity upgrades a standard group into a Zalo Community.
func (c *Client) UpgradeGroupToCommunity(ctx context.Context, groupID string) error {
	if strings.TrimSpace(groupID) == "" {
		return errors.New("group_id must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/upgrade/community", antiban.ClassDestructive, map[string]any{
		paramGroupID: groupID,
	})
	return err
}

// AddUserToGroup adds members to a Zalo group via POST group[0] /api/group/invite/v2.
func (c *Client) AddUserToGroup(ctx context.Context, groupID string, memberUIDs []string) error {
	if strings.TrimSpace(groupID) == "" || len(memberUIDs) == 0 {
		return errors.New("group_id and member_uids must not be empty")
	}
	memberTypes := make([]int, len(memberUIDs))
	for i := range memberTypes {
		memberTypes[i] = -1
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/group/invite/v2", antiban.ClassDestructive, groupID, map[string]any{
		paramGroupID:  groupID,
		paramMembers:  memberUIDs,
		"memberTypes": memberTypes,
		"clientLang":  c.sessionLang(),
	})
	return err
}

// RemoveUserFromGroup kicks members from a group.
func (c *Client) RemoveUserFromGroup(ctx context.Context, groupID string, memberUIDs []string) error {
	if strings.TrimSpace(groupID) == "" || len(memberUIDs) == 0 {
		return errors.New("group_id and member_uids must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/group/kickout", antiban.ClassDestructive, groupID, map[string]any{
		paramGroupID: groupID,
		paramMembers: memberUIDs,
	})
	return err
}

// InviteUserToGroups invites a user to multiple groups.
func (c *Client) InviteUserToGroups(ctx context.Context, uid string, groupIDs []string) error {
	if strings.TrimSpace(uid) == "" || len(groupIDs) == 0 {
		return errors.New("uid and group_ids must not be empty")
	}
	for _, gid := range groupIDs {
		if err := c.AddUserToGroup(ctx, gid, []string{uid}); err != nil {
			return err
		}
	}
	return nil
}

// LeaveGroup exits a group (optionally silently).
func (c *Client) LeaveGroup(ctx context.Context, groupID string, silent bool) error {
	if strings.TrimSpace(groupID) == "" {
		return errors.New("group_id must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/group/leave", antiban.ClassWrite, groupID, map[string]any{
		"grids":       []string{groupID},
		paramLanguage: c.sessionLang(),
		"silent":      boolToInt(silent),
	})
	return err
}

// DisperseGroup permanently dissolves a group (owner only, ClassDestructive).
func (c *Client) DisperseGroup(ctx context.Context, groupID string) error {
	if strings.TrimSpace(groupID) == "" {
		return errors.New("group_id must not be empty")
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcGroup, "/api/group/disperse", antiban.ClassDestructive, groupID, map[string]any{
		paramGroupID: groupID,
	})
	return err
}

// AddGroupDeputy promotes members to group deputy/admin.
func (c *Client) AddGroupDeputy(ctx context.Context, groupID string, memberUIDs []string) error {
	if strings.TrimSpace(groupID) == "" || len(memberUIDs) == 0 {
		return errors.New("group_id and member_uids must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/admins/add", antiban.ClassWrite, map[string]any{
		paramGroupID: groupID,
		paramMembers: memberUIDs,
	})
	return err
}

// RemoveGroupDeputy demotes deputy admins back to regular members.
func (c *Client) RemoveGroupDeputy(ctx context.Context, groupID string, memberUIDs []string) error {
	if strings.TrimSpace(groupID) == "" || len(memberUIDs) == 0 {
		return errors.New("group_id and member_uids must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/admins/remove", antiban.ClassWrite, map[string]any{
		paramGroupID: groupID,
		paramMembers: memberUIDs,
	})
	return err
}

// ChangeGroupOwner transfers group ownership to newOwnerUID.
func (c *Client) ChangeGroupOwner(ctx context.Context, groupID, newOwnerUID string) error {
	if strings.TrimSpace(groupID) == "" || strings.TrimSpace(newOwnerUID) == "" {
		return errors.New("group_id and new_owner_uid must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/change-owner", antiban.ClassDestructive, map[string]any{
		paramGroupID: groupID,
		"newAdminId": newOwnerUID,
		"language":   c.sessionLang(),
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
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []string{}, nil
	}
	var res struct {
		Users jsontext.Value `json:"users"`
	}
	if err := json.Unmarshal(trimmed, &res); err != nil {
		return nil, err
	}
	out, err := extractUIDSlice(res.Users)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// ReviewPendingMemberRequest approves or rejects pending join requests for a group.
func (c *Client) ReviewPendingMemberRequest(ctx context.Context, groupID string, memberUIDs []string, approve bool) error {
	if strings.TrimSpace(groupID) == "" || len(memberUIDs) == 0 {
		return errors.New("group_id and member_uids must not be empty")
	}
	isApprove := 0
	if approve {
		isApprove = 1
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/pending-mems/review", antiban.ClassWrite, map[string]any{
		paramGroupID: groupID,
		paramMembers: memberUIDs,
		"isApprove":  isApprove,
	})
	return err
}

// GetGroupBlockedMember lists blocked member UIDs for a group.
func (c *Client) GetGroupBlockedMember(ctx context.Context, groupID string, page, count int) ([]string, error) {
	if page <= 0 {
		page = 1
	}
	if count <= 0 {
		count = 50
	}
	data, err := c.DoEncryptedGET(ctx, svcGroup, "/api/group/blockedmems/list", map[string]any{
		paramGroupID: groupID,
		paramPage:    page,
		paramCount:   count,
	})
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []string{}, nil
	}
	var res struct {
		Blocked jsontext.Value `json:"blocked_members"`
		Users   jsontext.Value `json:"users"`
	}
	if err := json.Unmarshal(trimmed, &res); err != nil {
		return nil, err
	}
	raw := res.Blocked
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = res.Users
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

// AddGroupBlockedMember blocks users from rejoining or participating in a group.
func (c *Client) AddGroupBlockedMember(ctx context.Context, groupID string, memberUIDs []string) error {
	if strings.TrimSpace(groupID) == "" || len(memberUIDs) == 0 {
		return errors.New("group_id and member_uids must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/blockedmems/add", antiban.ClassWrite, map[string]any{
		paramGroupID: groupID,
		paramMembers: memberUIDs,
	})
	return err
}

// RemoveGroupBlockedMember unblocks previously blocked group members.
func (c *Client) RemoveGroupBlockedMember(ctx context.Context, groupID string, memberUIDs []string) error {
	if strings.TrimSpace(groupID) == "" || len(memberUIDs) == 0 {
		return errors.New("group_id and member_uids must not be empty")
	}
	_, err := c.DoClassEncryptedGET(ctx, svcGroup, "/api/group/blockedmems/remove", antiban.ClassWrite, map[string]any{
		paramGroupID: groupID,
		paramMembers: memberUIDs,
	})
	return err
}
