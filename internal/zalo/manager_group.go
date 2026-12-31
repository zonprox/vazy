package zalo

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strings"
	"time"

	"vazy/internal/zalo/api"
)

func (m *Manager) GetAllGroups(ctx context.Context, accountID string) ([]GroupInfo, error) {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return nil, err
	}
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}

	ch := rt.groupsSF.DoChan("groups", func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		recs, fetchErr := cli.GetAllGroups(fetchCtx)
		if fetchErr != nil {
			return nil, fetchErr
		}
		now := m.currentTime().Unix()
		for _, r := range recs {
			if r.GroupID != "" {
				m.upsertGroupRecordDB(fetchCtx, accountID, r, now)
			}
		}
		if len(recs) > 0 {
			m.db.MarkDirty()
		}
		return toGroupInfoSlice(recs), nil
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		groups, _ := res.Val.([]GroupInfo)
		return slices.Clone(groups), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

const groupInfoBatchSize = 40

func (m *Manager) GetGroupInfo(ctx context.Context, accountID string, groupIDs []string) ([]GroupInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	cleanIDs := make([]string, 0, len(groupIDs))
	seen := make(map[string]struct{}, len(groupIDs))
	for _, raw := range groupIDs {
		gid := strings.TrimSpace(raw)
		if gid == "" {
			continue
		}
		if _, dup := seen[gid]; dup {
			continue
		}
		seen[gid] = struct{}{}
		cleanIDs = append(cleanIDs, gid)
	}
	if len(cleanIDs) == 0 {
		return nil, nil
	}
	recs := make([]api.GroupRecord, 0, len(cleanIDs))
	for start := 0; start < len(cleanIDs); start += groupInfoBatchSize {
		end := min(start+groupInfoBatchSize, len(cleanIDs))
		batch, batchErr := cli.GetGroupInfo(ctx, cleanIDs[start:end])
		if batchErr != nil {
			if len(recs) > 0 {
				break
			}
			return nil, batchErr
		}
		recs = append(recs, batch...)
	}
	now := m.currentTime().Unix()
	for _, r := range recs {
		if r.GroupID != "" {
			m.upsertGroupRecordDB(ctx, accountID, r, now)
		}
	}
	if len(recs) > 0 {
		m.db.MarkDirty()
	}
	return toGroupInfoSlice(recs), nil
}

func (m *Manager) GetExtraGroupInfo(ctx context.Context, accountID, groupID string) (map[string]any, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	res, err := cli.GetExtraGroupInfo(ctx, groupID)
	if err != nil {
		return nil, err
	}
	if raw, mErr := json.Marshal(res); mErr == nil {
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET extra_json = ?, updated_at = ? WHERE account_id = ? AND group_id = ?`, string(raw), m.currentTime().Unix(), accountID, groupID)
		m.db.MarkDirty()
	}
	return res, nil
}

func (m *Manager) GetGroupMembersInfo(ctx context.Context, accountID string, memberUIDs []string) ([]UserInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetGroupMembersInfo(ctx, memberUIDs)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	for _, r := range recs {
		if r.UID != "" {
			m.upsertContactRecordDB(ctx, accountID, r, r.IsFriend, now)
		}
	}
	if len(recs) > 0 {
		m.db.MarkDirty()
	}
	return toUserInfoSlice(recs), nil
}

func (m *Manager) CreateGroup(ctx context.Context, accountID string, req CreateGroupRequest) (GroupInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return GroupInfo{}, err
	}
	rec, err := cli.CreateGroup(ctx, api.CreateGroupInput{
		Name:       req.Name,
		MemberUIDs: req.MemberUIDs,
		AvatarData: req.AvatarData,
		AvatarName: req.AvatarName,
	})
	if err != nil {
		return GroupInfo{}, err
	}
	if rec.GroupID != "" {
		now := m.currentTime().Unix()
		m.upsertGroupRecordDB(ctx, accountID, rec, now)
		m.upsertConversationDirectoryDB(ctx, accountID, rec.GroupID, defaultThreadGroup, rec.Name, rec.AvatarURL, now)
		m.db.MarkDirty()
	}
	return toGroupInfo(rec), nil
}

func (m *Manager) ChangeGroupName(ctx context.Context, accountID, groupID, name string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.ChangeGroupName(ctx, groupID, name); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET name = ?, updated_at = ? WHERE account_id = ? AND group_id = ?`, name, now, accountID, groupID)
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_conversations SET display_name = ?, updated_at = ? WHERE account_id = ? AND thread_id = ?`, name, now, accountID, groupID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) ChangeGroupAvatar(ctx context.Context, accountID, groupID string, imageBytes []byte) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.ChangeGroupAvatar(ctx, groupID, imageBytes)
}

func (m *Manager) UpdateGroupSettings(ctx context.Context, accountID, groupID string, settings GroupSettings) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UpdateGroupSettingsTyped(ctx, groupID, api.GroupSettingsInput{
		BlockName:        settings.BlockName,
		SignAdminMsg:     settings.SignAdminMsg,
		AddMemberOnly:    settings.AddMemberOnly,
		SetTopicOnly:     settings.SetTopicOnly,
		EnableMsgHistory: settings.EnableMsgHistory,
		JoinAppr:         settings.JoinAppr,
		LockCreatePost:   settings.LockCreatePost,
		LockCreatePoll:   settings.LockCreatePoll,
		LockSendMsg:      settings.LockSendMsg,
		LockViewMember:   settings.LockViewMember,
		BlockedMembers:   settings.BlockedMembers,
		BannFeature:      settings.BannFeature,
		DirtyMedia:       settings.DirtyMedia,
		BanDuration:      settings.BanDuration,
	}); err != nil {
		return err
	}
	if raw, mErr := json.Marshal(settings); mErr == nil {
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET settings_json = ?, updated_at = ? WHERE account_id = ? AND group_id = ?`, string(raw), m.currentTime().Unix(), accountID, groupID)
		m.db.MarkDirty()
	}
	return nil
}

func (m *Manager) UpgradeGroupToCommunity(ctx context.Context, accountID, groupID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UpgradeGroupToCommunity(ctx, groupID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET group_type = 2, updated_at = ? WHERE account_id = ? AND group_id = ?`, m.currentTime().Unix(), accountID, groupID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) AddUserToGroup(ctx context.Context, accountID, groupID string, memberUIDs []string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.AddUserToGroup(ctx, groupID, memberUIDs); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	for _, uid := range memberUIDs {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_group_members (account_id, group_id, user_id, role, status, updated_at)
			VALUES (?, ?, ?, 'member', 'active', ?)
			ON CONFLICT(account_id, group_id, user_id) DO UPDATE SET status = 'active', updated_at = excluded.updated_at
		`, accountID, groupID, uid, now)
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) RemoveUserFromGroup(ctx context.Context, accountID, groupID string, memberUIDs []string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.RemoveUserFromGroup(ctx, groupID, memberUIDs); err != nil {
		return err
	}
	for _, uid := range memberUIDs {
		_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_members WHERE account_id = ? AND group_id = ? AND user_id = ?`, accountID, groupID, uid)
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) InviteUserToGroups(ctx context.Context, accountID, uid string, groupIDs []string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.InviteUserToGroups(ctx, uid, groupIDs)
}

func (m *Manager) LeaveGroup(ctx context.Context, accountID, groupID string, silent bool) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.LeaveGroup(ctx, groupID, silent); err != nil {
		return err
	}
	m.deleteGroupDB(ctx, accountID, groupID)
	return nil
}

func (m *Manager) DisperseGroup(ctx context.Context, accountID, groupID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.DisperseGroup(ctx, groupID); err != nil {
		return err
	}
	m.deleteGroupDB(ctx, accountID, groupID)
	return nil
}

func (m *Manager) AddGroupDeputy(ctx context.Context, accountID, groupID string, memberUIDs []string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.AddGroupDeputy(ctx, groupID, memberUIDs); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	for _, uid := range memberUIDs {
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_group_members SET role = 'deputy', updated_at = ? WHERE account_id = ? AND group_id = ? AND user_id = ?`, now, accountID, groupID, uid)
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) RemoveGroupDeputy(ctx context.Context, accountID, groupID string, memberUIDs []string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.RemoveGroupDeputy(ctx, groupID, memberUIDs); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	for _, uid := range memberUIDs {
		_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_group_members SET role = 'member', updated_at = ? WHERE account_id = ? AND group_id = ? AND user_id = ?`, now, accountID, groupID, uid)
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) ChangeGroupOwner(ctx context.Context, accountID, groupID, newOwnerUID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.ChangeGroupOwner(ctx, groupID, newOwnerUID); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET creator_uid = ?, updated_at = ? WHERE account_id = ? AND group_id = ?`, newOwnerUID, now, accountID, groupID)
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_group_members SET role = 'member', updated_at = ? WHERE account_id = ? AND group_id = ? AND role = 'owner'`, now, accountID, groupID)
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_group_members SET role = 'owner', updated_at = ? WHERE account_id = ? AND group_id = ? AND user_id = ?`, now, accountID, groupID, newOwnerUID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetPendingGroupMembers(ctx context.Context, accountID, groupID string) ([]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	uids, err := cli.GetPendingGroupMembers(ctx, groupID)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_members WHERE account_id = ? AND group_id = ? AND status = 'pending'`, accountID, groupID)
	for _, uid := range uids {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_group_members (account_id, group_id, user_id, role, status, updated_at)
			VALUES (?, ?, ?, 'member', 'pending', ?)
			ON CONFLICT(account_id, group_id, user_id) DO UPDATE SET status = 'pending', updated_at = excluded.updated_at
		`, accountID, groupID, uid, now)
	}
	m.db.MarkDirty()
	return uids, nil
}

func (m *Manager) ReviewPendingMemberRequest(ctx context.Context, accountID, groupID string, memberUIDs []string, approve bool) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.ReviewPendingMemberRequest(ctx, groupID, memberUIDs, approve); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	for _, uid := range memberUIDs {
		if approve {
			_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_group_members SET status = 'active', updated_at = ? WHERE account_id = ? AND group_id = ? AND user_id = ?`, now, accountID, groupID, uid)
		} else {
			_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_members WHERE account_id = ? AND group_id = ? AND user_id = ? AND status = 'pending'`, accountID, groupID, uid)
		}
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetGroupBlockedMember(ctx context.Context, accountID, groupID string, page, count int) ([]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	uids, err := cli.GetGroupBlockedMember(ctx, groupID, page, count)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	for _, uid := range uids {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_group_members (account_id, group_id, user_id, role, status, updated_at)
			VALUES (?, ?, ?, 'member', 'blocked', ?)
			ON CONFLICT(account_id, group_id, user_id) DO UPDATE SET status = 'blocked', updated_at = excluded.updated_at
		`, accountID, groupID, uid, now)
	}
	if len(uids) > 0 {
		m.db.MarkDirty()
	}
	return uids, nil
}

func (m *Manager) AddGroupBlockedMember(ctx context.Context, accountID, groupID string, memberUIDs []string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.AddGroupBlockedMember(ctx, groupID, memberUIDs); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	for _, uid := range memberUIDs {
		_, _ = m.db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_group_members (account_id, group_id, user_id, role, status, updated_at)
			VALUES (?, ?, ?, 'member', 'blocked', ?)
			ON CONFLICT(account_id, group_id, user_id) DO UPDATE SET status = 'blocked', updated_at = excluded.updated_at
		`, accountID, groupID, uid, now)
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) RemoveGroupBlockedMember(ctx context.Context, accountID, groupID string, memberUIDs []string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.RemoveGroupBlockedMember(ctx, groupID, memberUIDs); err != nil {
		return err
	}
	for _, uid := range memberUIDs {
		_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_members WHERE account_id = ? AND group_id = ? AND user_id = ? AND status = 'blocked'`, accountID, groupID, uid)
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) EnableGroupLink(ctx context.Context, accountID, groupID string) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	link, err := cli.EnableGroupLink(ctx, groupID)
	if err != nil {
		return "", err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET invite_link = ?, invite_link_enabled = 1, updated_at = ? WHERE account_id = ? AND group_id = ?`, link, m.currentTime().Unix(), accountID, groupID)
	m.db.MarkDirty()
	return link, nil
}

func (m *Manager) DisableGroupLink(ctx context.Context, accountID, groupID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.DisableGroupLink(ctx, groupID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET invite_link = '', invite_link_enabled = 0, updated_at = ? WHERE account_id = ? AND group_id = ?`, m.currentTime().Unix(), accountID, groupID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetGroupLinkDetail(ctx context.Context, accountID, groupID string) (GroupLinkInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return GroupLinkInfo{}, err
	}
	res, err := cli.GetGroupLinkDetail(ctx, groupID)
	if err != nil {
		return GroupLinkInfo{}, err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_groups SET invite_link = ?, invite_link_enabled = ?, updated_at = ? WHERE account_id = ? AND group_id = ?`, res.Link, boolToInt(res.Enabled), m.currentTime().Unix(), accountID, groupID)
	m.db.MarkDirty()
	return GroupLinkInfo{
		GroupID:      res.GroupID,
		Name:         res.Name,
		Description:  res.Description,
		AvatarURL:    res.AvatarURL,
		Link:         res.Link,
		Enabled:      res.Enabled,
		TotalMembers: res.TotalMembers,
	}, nil
}

func (m *Manager) GetGroupLinkInfo(ctx context.Context, accountID, inviteLink string) (GroupInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return GroupInfo{}, err
	}
	rec, err := cli.GetGroupLinkInfo(ctx, inviteLink)
	if err != nil {
		return GroupInfo{}, err
	}
	return toGroupInfo(rec), nil
}

func (m *Manager) JoinGroupLink(ctx context.Context, accountID, inviteLink string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.JoinGroupLink(ctx, inviteLink)
}

func (m *Manager) GetGroupInviteBoxList(ctx context.Context, accountID string, page, count int) ([]GroupInviteBoxEntry, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetGroupInviteBoxList(ctx, page, count)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	out := make([]GroupInviteBoxEntry, len(recs))
	for i, r := range recs {
		out[i] = GroupInviteBoxEntry{
			GroupID:      r.GroupID,
			GroupName:    r.GroupName,
			AvatarURL:    r.AvatarURL,
			InviterUID:   r.InviterUID,
			TotalMembers: r.TotalMembers,
		}
		if r.GroupID != "" {
			raw, _ := json.Marshal(out[i])
			_, _ = m.db.SQL().ExecContext(ctx, `
				INSERT INTO zalo_group_invites (account_id, group_id, group_name, avatar_url, inviter_uid, total_members, raw_json, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(account_id, group_id) DO UPDATE SET
					group_name = excluded.group_name,
					avatar_url = excluded.avatar_url,
					inviter_uid = excluded.inviter_uid,
					total_members = excluded.total_members,
					raw_json = excluded.raw_json,
					updated_at = excluded.updated_at
			`, accountID, r.GroupID, r.GroupName, r.AvatarURL, r.InviterUID, r.TotalMembers, string(raw), now)
		}
	}
	if len(recs) > 0 {
		m.db.MarkDirty()
	}
	return out, nil
}

func (m *Manager) GetGroupInviteBoxInfo(ctx context.Context, accountID, groupID string) (GroupInviteBoxEntry, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return GroupInviteBoxEntry{}, err
	}
	r, err := cli.GetGroupInviteBoxInfo(ctx, groupID)
	if err != nil {
		return GroupInviteBoxEntry{}, err
	}
	return GroupInviteBoxEntry{
		GroupID:      r.GroupID,
		GroupName:    r.GroupName,
		AvatarURL:    r.AvatarURL,
		InviterUID:   r.InviterUID,
		TotalMembers: r.TotalMembers,
	}, nil
}

func (m *Manager) JoinGroupInviteBox(ctx context.Context, accountID, groupID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.JoinGroupInviteBox(ctx, groupID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_invites WHERE account_id = ? AND group_id = ?`, accountID, groupID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) DeleteGroupInviteBox(ctx context.Context, accountID, groupID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.DeleteGroupInviteBox(ctx, groupID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_invites WHERE account_id = ? AND group_id = ?`, accountID, groupID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) upsertGroupRecordDB(ctx context.Context, accountID string, g api.GroupRecord, now int64) {
	if len(g.MemberUIDs) > 1 {
		m.withImmediateTx(ctx, func(exec sqlExecer) {
			upsertGroupRecordExec(ctx, exec, accountID, g, now)
		})
		return
	}
	upsertGroupRecordExec(ctx, m.db.SQL(), accountID, g, now)
}

func upsertGroupRecordExec(ctx context.Context, exec sqlExecer, accountID string, g api.GroupRecord, now int64) {
	adminsJSON, err := json.Marshal(g.AdminUIDs)
	if err != nil || g.AdminUIDs == nil {
		adminsJSON = []byte("[]")
	}
	settingsJSON, err := json.Marshal(g.Settings)
	if err != nil || g.Settings == nil {
		settingsJSON = []byte("{}")
	}
	totalMembers := g.TotalMember
	if totalMembers == 0 && len(g.MemberUIDs) > 0 {
		totalMembers = len(g.MemberUIDs)
	}
	groupType := g.GroupType
	if groupType == 0 {
		groupType = 1
	}
	groupName := sanitizeThreadDisplayName(g.GroupID, g.Name)
	_, _ = exec.ExecContext(ctx, `
		INSERT INTO zalo_groups (
			account_id, group_id, name, description, group_type, avatar_url,
			creator_uid, admin_uids_json, settings_json, total_members, max_members, global_id, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, group_id) DO UPDATE SET
			name = CASE
				WHEN excluded.name != '' AND excluded.name != excluded.group_id AND excluded.name != ('Group ' || excluded.group_id) THEN excluded.name
				WHEN zalo_groups.name = '' OR zalo_groups.name = zalo_groups.group_id THEN excluded.name
				ELSE zalo_groups.name
			END,
			description = CASE WHEN excluded.description != '' THEN excluded.description ELSE zalo_groups.description END,
			group_type = excluded.group_type,
			avatar_url = CASE WHEN excluded.avatar_url != '' THEN excluded.avatar_url ELSE zalo_groups.avatar_url END,
			creator_uid = CASE WHEN excluded.creator_uid != '' THEN excluded.creator_uid ELSE zalo_groups.creator_uid END,
			admin_uids_json = CASE WHEN excluded.admin_uids_json != '[]' THEN excluded.admin_uids_json ELSE zalo_groups.admin_uids_json END,
			settings_json = CASE WHEN excluded.settings_json != '{}' THEN excluded.settings_json ELSE zalo_groups.settings_json END,
			total_members = CASE WHEN excluded.total_members > 0 THEN excluded.total_members ELSE zalo_groups.total_members END,
			max_members = CASE WHEN excluded.max_members > 0 THEN excluded.max_members ELSE zalo_groups.max_members END,
			global_id = CASE WHEN excluded.global_id != '' THEN excluded.global_id ELSE zalo_groups.global_id END,
			updated_at = excluded.updated_at
	`, accountID, g.GroupID, groupName, g.Description, groupType, g.AvatarURL, g.CreatorUID, string(adminsJSON), string(settingsJSON), totalMembers, g.MaxMember, g.GlobalID, now)

	realGroupName := groupName
	if isPlaceholderGroupName(g.GroupID, realGroupName) {
		realGroupName = ""
	}
	if realGroupName != "" || g.AvatarURL != "" {
		_, _ = exec.ExecContext(ctx, `
			UPDATE zalo_conversations
			SET thread_type = 'group',
				display_name = CASE
					WHEN ? != '' AND (display_name = '' OR display_name = thread_id OR display_name = ('Group ' || thread_id)) THEN ?
					ELSE display_name
				END,
				avatar_url = CASE WHEN ? != '' AND avatar_url = '' THEN ? ELSE avatar_url END,
				updated_at = ?
			WHERE account_id = ? AND thread_id = ?
		`, realGroupName, realGroupName, g.AvatarURL, g.AvatarURL, now, accountID, g.GroupID)
		_, _ = exec.ExecContext(ctx, `
			UPDATE thread_policies
			SET thread_type = 'group',
				display_name = CASE
					WHEN ? != '' AND (display_name = '' OR display_name = thread_id OR display_name = ('Group ' || thread_id)) THEN ?
					ELSE display_name
				END,
				avatar_url = CASE WHEN ? != '' AND avatar_url = '' THEN ? ELSE avatar_url END,
				updated_at = ?
			WHERE account_id = ? AND thread_id = ?
		`, realGroupName, realGroupName, g.AvatarURL, g.AvatarURL, now, accountID, g.GroupID)
	}

	for _, uid := range g.MemberUIDs {
		if uid == "" {
			continue
		}
		role := "member"
		if uid == g.CreatorUID {
			role = "owner"
		} else if slices.Contains(g.AdminUIDs, uid) {
			role = "deputy"
		}
		_, _ = exec.ExecContext(ctx, `
			INSERT INTO zalo_group_members (account_id, group_id, user_id, role, status, updated_at)
			VALUES (?, ?, ?, ?, 'active', ?)
			ON CONFLICT(account_id, group_id, user_id) DO UPDATE SET
				role = excluded.role,
				status = 'active',
				updated_at = excluded.updated_at
		`, accountID, g.GroupID, uid, role, now)
	}
}

func (m *Manager) deleteGroupDB(ctx context.Context, accountID, groupID string) {
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_group_members WHERE account_id = ? AND group_id = ?`, accountID, groupID)
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_groups WHERE account_id = ? AND group_id = ?`, accountID, groupID)
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_conversations WHERE account_id = ? AND thread_id = ?`, accountID, groupID)
	m.db.MarkDirty()
}

func toGroupInfo(g api.GroupRecord) GroupInfo {
	return GroupInfo{
		GroupID:     g.GroupID,
		Name:        g.Name,
		Description: g.Description,
		GroupType:   g.GroupType,
		AvatarURL:   g.AvatarURL,
		CreatorUID:  g.CreatorUID,
		AdminUIDs:   g.AdminUIDs,
		MemberUIDs:  g.MemberUIDs,
		TotalMember: g.TotalMember,
		MaxMember:   g.MaxMember,
		GlobalID:    g.GlobalID,
		Settings:    g.Settings,
	}
}

func toGroupInfoSlice(recs []api.GroupRecord) []GroupInfo {
	out := make([]GroupInfo, len(recs))
	for i, r := range recs {
		out[i] = toGroupInfo(r)
	}
	return out
}
