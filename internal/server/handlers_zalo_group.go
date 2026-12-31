package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/zalo"
	"vazy/internal/zalo/api"
	"vazy/internal/zalo/wire"
)

const (
	groupsLiveFetchTimeout = 20 * time.Second
	groupsStaleThreshold   = 5 * time.Minute
	groupsBgRefreshTimeout = 30 * time.Second
)

func (s *Server) loadPersistedGroups(ctx context.Context, accountID string) ([]map[string]any, int64) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT group_id, name, description, group_type, avatar_url, creator_uid,
		       admin_uids_json, settings_json, invite_link, invite_link_enabled,
		       total_members, max_members, global_id, updated_at
		FROM zalo_groups
		WHERE account_id = ?
		ORDER BY LOWER(COALESCE(NULLIF(name, ''), group_id)) ASC, group_id ASC
	`, accountID)
	if err != nil {
		return nil, 0
	}
	defer func() { _ = rows.Close() }()

	var (
		out      []map[string]any
		newestAt int64
	)
	for rows.Next() {
		var (
			groupID, name, desc, avatarURL, creatorUID   string
			adminsJSON, settingsJSON, inviteLink, globID string
			groupType, inviteEnabled, totalMem, maxMem   int
			updatedAt                                    int64
		)
		if rows.Scan(
			&groupID, &name, &desc, &groupType, &avatarURL, &creatorUID,
			&adminsJSON, &settingsJSON, &inviteLink, &inviteEnabled,
			&totalMem, &maxMem, &globID, &updatedAt,
		) != nil || groupID == "" {
			continue
		}
		if updatedAt > newestAt {
			newestAt = updatedAt
		}
		var admins []string
		if adminsJSON != "" && adminsJSON != "[]" {
			_ = json.Unmarshal([]byte(adminsJSON), &admins)
		}
		var settings map[string]any
		if settingsJSON != "" && settingsJSON != "{}" {
			_ = json.Unmarshal([]byte(settingsJSON), &settings)
		}
		g := zalo.GroupInfo{
			GroupID:     groupID,
			Name:        name,
			Description: desc,
			GroupType:   groupType,
			AvatarURL:   avatarURL,
			CreatorUID:  creatorUID,
			AdminUIDs:   admins,
			TotalMember: totalMem,
			MaxMember:   maxMem,
			GlobalID:    globID,
			Settings:    settings,
		}
		out = append(out, s.toGroupDTO(accountID, g, inviteLink, inviteEnabled == 1, desc, nil))
	}
	return out, newestAt
}

func (s *Server) refreshGroupsAsync(ctx context.Context, accountID string) {
	if s.zaloMgr == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	fetchCtx, cancel := context.WithTimeout(ctx, groupsBgRefreshTimeout)
	defer cancel()
	if _, err := s.zaloMgr.GetAllGroups(fetchCtx, accountID); err != nil && !errors.Is(err, context.Canceled) {
		s.logger.Debug("background groups refresh skipped", paramAccountID, accountID, "error", err)
	}
}

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	refreshParam := strings.TrimSpace(r.URL.Query().Get("refresh"))
	forceRefresh := refreshParam == "1" || strings.EqualFold(refreshParam, "true")

	persistedGroups, newestUpdatedAt := s.loadPersistedGroups(r.Context(), accountID)
	if !forceRefresh && len(persistedGroups) > 0 {
		if newestUpdatedAt == 0 || time.Since(time.Unix(newestUpdatedAt, 0)) > groupsStaleThreshold {
			if s.bgCtx != nil && s.bgCtx.Err() == nil {
				s.bgWG.Go(func() {
					s.refreshGroupsAsync(s.bgCtx, accountID)
				})
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{keyGroups: persistedGroups})
		return
	}

	fetchCtx, cancel := context.WithTimeout(r.Context(), groupsLiveFetchTimeout)
	defer cancel()
	groups, err := s.zaloMgr.GetAllGroups(fetchCtx, accountID)
	if err != nil {
		if len(persistedGroups) > 0 {
			s.logger.Warn("live groups refresh failed; serving cached groups", paramAccountID, accountID, "error", err)
			writeJSON(w, http.StatusOK, map[string]any{keyGroups: persistedGroups})
			return
		}
		s.writeZaloDomainError(w, "groups_list_failed", err)
		return
	}
	out := make([]map[string]any, len(groups))
	for i, g := range groups {
		out[i] = s.toGroupDTO(accountID, g, "", false, "", nil)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyGroups: out})
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Name    string   `json:"name"`
		Members []string `json:"members"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "invalid_group_name", "name is required")
		return
	}
	g, err := s.zaloMgr.CreateGroup(r.Context(), accountID, zalo.CreateGroupRequest{
		Name:       req.Name,
		MemberUIDs: req.Members,
	})
	if err != nil {
		s.writeZaloDomainError(w, "group_create_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, g.GroupID, "create")
	writeJSON(w, http.StatusCreated, map[string]any{
		threadTypeGroup: s.toGroupDTO(accountID, g, "", false, "", nil),
	})
}

func (s *Server) loadPersistedGroupDetail(ctx context.Context, accountID, groupID string) (dto map[string]any, totalMembers int, activeMemberCount int, found bool, fingerprint string, err error) {
	var (
		name, desc, avatarURL, creatorUID            string
		adminsJSON, settingsJSON, inviteLink, globID string
		groupType, inviteEnabled, totalMem, maxMem   int
	)
	qErr := s.db.SQL().QueryRowContext(ctx, `
		SELECT name, description, group_type, avatar_url, creator_uid,
		       admin_uids_json, settings_json, invite_link, invite_link_enabled,
		       total_members, max_members, global_id
		FROM zalo_groups
		WHERE account_id = ? AND group_id = ?
		LIMIT 1
	`, accountID, groupID).Scan(
		&name, &desc, &groupType, &avatarURL, &creatorUID,
		&adminsJSON, &settingsJSON, &inviteLink, &inviteEnabled,
		&totalMem, &maxMem, &globID,
	)
	if errors.Is(qErr, sql.ErrNoRows) {
		return nil, 0, 0, false, "", nil
	}
	if qErr != nil {
		return nil, 0, 0, false, "", qErr
	}

	var admins []string
	if adminsJSON != "" && adminsJSON != "[]" {
		_ = json.Unmarshal([]byte(adminsJSON), &admins)
	}
	var settings map[string]any
	if settingsJSON != "" && settingsJSON != "{}" {
		_ = json.Unmarshal([]byte(settingsJSON), &settings)
	}

	fpHash := sha256.New()
	_, _ = fpHash.Write([]byte(
		groupID + "\x00" + name + "\x00" + desc + "\x00" + strconv.Itoa(groupType) + "\x00" +
			avatarURL + "\x00" + creatorUID + "\x00" + adminsJSON + "\x00" + settingsJSON + "\x00" +
			inviteLink + "\x00" + strconv.Itoa(inviteEnabled) + "\x00" +
			strconv.Itoa(totalMem) + "\x00" + strconv.Itoa(maxMem) + "\x00" + globID + "\n",
	))

	rows, mErr := s.db.SQL().QueryContext(ctx, `
		SELECT zgm.user_id, zgm.role, zgm.display_name, zgm.avatar_url,
		       COALESCE(zc.alias, ''), COALESCE(zc.zalo_name, ''), COALESCE(zc.display_name, ''), COALESCE(zc.avatar_url, '')
		FROM zalo_group_members zgm
		LEFT JOIN zalo_contacts zc ON zc.account_id = zgm.account_id AND zc.user_id = zgm.user_id
		WHERE zgm.account_id = ? AND zgm.group_id = ? AND zgm.status = 'active'
		ORDER BY zgm.user_id ASC
	`, accountID, groupID)
	if mErr != nil {
		return nil, 0, 0, false, "", mErr
	}
	defer func() { _ = rows.Close() }()

	var members []map[string]any
	for rows.Next() {
		var uid, role, mName, mAvatar, alias, zName, cName, cAvatar string
		if rows.Scan(&uid, &role, &mName, &mAvatar, &alias, &zName, &cName, &cAvatar) != nil || uid == "" {
			continue
		}
		if uid == creatorUID {
			role = keyOwner
		} else if slices.Contains(admins, uid) {
			role = "deputy"
		}
		originalName := strings.TrimSpace(zName)
		if originalName == "" && strings.TrimSpace(alias) == "" {
			if cand := strings.TrimSpace(cName); cand != "" && cand != uid {
				originalName = cand
			} else if cand := strings.TrimSpace(mName); cand != "" && cand != uid {
				originalName = cand
			}
		}
		dname := strings.TrimSpace(alias)
		if dname == "" {
			dname = strings.TrimSpace(cName)
		}
		if dname == "" {
			dname = strings.TrimSpace(mName)
		}
		if dname == "" {
			dname = originalName
		}
		if dname == "" {
			dname = uid
		}
		av := mAvatar
		if av == "" {
			av = cAvatar
		}
		memberDTO := map[string]any{
			keyUserID:      uid,
			keyRole:        role,
			keyDisplayName: dname,
			keyAvatarURL:   s.signMediaURL(accountID, av, false),
			keyStatus:      "active",
		}
		if strings.TrimSpace(alias) != "" {
			memberDTO[keyAlias] = strings.TrimSpace(alias)
		}
		if originalName != "" {
			memberDTO[keyOriginalName] = originalName
		}
		members = append(members, memberDTO)
		_, _ = fpHash.Write([]byte("m:" + uid + "\x00" + role + "\x00" + dname + "\x00" + av + "\n"))
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, false, "", err
	}

	g := zalo.GroupInfo{
		GroupID:     groupID,
		Name:        name,
		Description: desc,
		GroupType:   groupType,
		AvatarURL:   avatarURL,
		CreatorUID:  creatorUID,
		AdminUIDs:   admins,
		TotalMember: totalMem,
		MaxMember:   maxMem,
		GlobalID:    globID,
		Settings:    settings,
	}
	return s.toGroupDTO(accountID, g, inviteLink, inviteEnabled == 1, desc, members), totalMem, len(members), true, hex.EncodeToString(fpHash.Sum(nil)), nil
}

func (s *Server) handleGetGroupDetail(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	cachedOnly, forceRefresh := parseDetailQueryFlags(r)
	fetchUpstreamAndPersist := func(ctx context.Context) (zalo.GroupInfo, []map[string]any, string, bool, error) {
		groups, err := s.zaloMgr.GetGroupInfo(ctx, accountID, []string{groupID})
		if err != nil {
			return zalo.GroupInfo{}, nil, "", false, err
		}
		if len(groups) == 0 {
			return zalo.GroupInfo{}, nil, "", false, nil
		}
		g := groups[0]
		var members []map[string]any
		if len(g.MemberUIDs) > 0 {
			users, mErr := s.zaloMgr.GetGroupMembersInfo(ctx, accountID, g.MemberUIDs)
			userMap := make(map[string]zalo.UserInfo, len(users))
			if mErr == nil {
				for _, u := range users {
					userMap[u.UID] = u
				}
			}
			contactNames := s.loadContactNamesForUIDs(ctx, accountID, g.MemberUIDs)
			for _, uid := range g.MemberUIDs {
				u := userMap[uid]
				c := contactNames[uid]
				role := roleMember
				if uid == g.CreatorUID {
					role = keyOwner
				} else if slices.Contains(g.AdminUIDs, uid) {
					role = "deputy"
				}
				originalName := strings.TrimSpace(u.ZaloName)
				if originalName == "" {
					originalName = c.originalName
				}
				if originalName == "" && c.alias == "" && strings.TrimSpace(u.Name) != "" && strings.TrimSpace(u.Name) != uid {
					originalName = strings.TrimSpace(u.Name)
				}
				dname := c.alias
				if dname == "" {
					dname = strings.TrimSpace(u.Name)
				}
				if dname == "" {
					dname = c.displayName
				}
				if dname == "" {
					dname = originalName
				}
				if dname == "" {
					dname = uid
				}
				memberDTO := map[string]any{
					keyUserID:      uid,
					keyRole:        role,
					keyDisplayName: dname,
					keyAvatarURL:   s.signMediaURL(accountID, u.AvatarURL, false),
					keyStatus:      "active",
				}
				if c.alias != "" {
					memberDTO[keyAlias] = c.alias
				}
				if originalName != "" {
					memberDTO[keyOriginalName] = originalName
				}
				members = append(members, memberDTO)
			}
		}
		var linkURL string
		var linkEnabled bool
		if linkInfo, lErr := s.zaloMgr.GetGroupLinkDetail(ctx, accountID, groupID); lErr == nil {
			linkURL = linkInfo.Link
			linkEnabled = linkInfo.Enabled
		}
		return g, members, linkURL, linkEnabled, nil
	}

	if !forceRefresh {
		dto, totalMem, activeMemCount, found, beforeFP, err := s.loadPersistedGroupDetail(r.Context(), accountID, groupID)
		if err != nil {
			s.writeInternalError(w, "group_detail_failed", "Failed to load group details", err)
			return
		}
		if cachedOnly && !found {
			writeError(w, http.StatusNotFound, "group_not_found", "Group not found")
			return
		}
		if cachedOnly || (found && (totalMem == 0 || activeMemCount > 0)) {
			if !cachedOnly {
				s.triggerDetailBgRefresh(r.Context(), accountID, groupID, "group_detail", func(ctx context.Context) {
					if _, _, _, _, uErr := fetchUpstreamAndPersist(ctx); uErr != nil {
						return
					}
					if _, _, _, _, afterFP, aErr := s.loadPersistedGroupDetail(ctx, accountID, groupID); aErr == nil && afterFP != beforeFP {
						s.broadcastGroupEvent(accountID, groupID, "update")
					}
				})
			}
			writeJSON(w, http.StatusOK, map[string]any{threadTypeGroup: dto})
			return
		}
	}

	g, members, linkURL, linkEnabled, err := fetchUpstreamAndPersist(r.Context())
	if err != nil {
		s.writeZaloDomainError(w, "group_detail_failed", err)
		return
	}
	if g.GroupID == "" {
		writeError(w, http.StatusNotFound, "group_not_found", "Group not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		threadTypeGroup: s.toGroupDTO(accountID, g, linkURL, linkEnabled, g.Description, members),
	})
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Name     *string `json:"name"`
		Settings *struct {
			BlockName        *bool `json:"block_name"`
			SignAdminMsg     *bool `json:"sign_admin_msg"`
			AddMemberOnly    *bool `json:"add_member_only"`
			SetTopicOnly     *bool `json:"set_topic_only"`
			EnableMsgHistory *bool `json:"enable_msg_history"`
			JoinAppr         *bool `json:"join_appr"`
			LockCreatePost   *bool `json:"lock_create_post"`
			LockCreatePoll   *bool `json:"lock_create_poll"`
			LockSendMsg      *bool `json:"lock_send_msg"`
			LockViewMember   *bool `json:"lock_view_member"`
		} `json:"settings"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		if err := s.zaloMgr.ChangeGroupName(r.Context(), accountID, groupID, strings.TrimSpace(*req.Name)); err != nil {
			s.writeZaloDomainError(w, "group_rename_failed", err)
			return
		}
	}
	if req.Settings != nil {
		if err := s.zaloMgr.UpdateGroupSettings(r.Context(), accountID, groupID, zalo.GroupSettings{
			BlockName:        req.Settings.BlockName,
			SignAdminMsg:     req.Settings.SignAdminMsg,
			AddMemberOnly:    req.Settings.AddMemberOnly,
			SetTopicOnly:     req.Settings.SetTopicOnly,
			EnableMsgHistory: req.Settings.EnableMsgHistory,
			JoinAppr:         req.Settings.JoinAppr,
			LockCreatePost:   req.Settings.LockCreatePost,
			LockCreatePoll:   req.Settings.LockCreatePoll,
			LockSendMsg:      req.Settings.LockSendMsg,
			LockViewMember:   req.Settings.LockViewMember,
		}); err != nil {
			s.writeZaloDomainError(w, "group_settings_failed", err)
			return
		}
	}
	s.broadcastGroupEvent(accountID, groupID, "update")
	groups, _ := s.zaloMgr.GetGroupInfo(r.Context(), accountID, []string{groupID})
	var g zalo.GroupInfo
	if len(groups) > 0 {
		g = groups[0]
	} else {
		g.GroupID = groupID
		if req.Name != nil {
			g.Name = *req.Name
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		threadTypeGroup: s.toGroupDTO(accountID, g, "", false, g.Description, nil),
	})
}

func (s *Server) handleDisperseGroup(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.DisperseGroup(r.Context(), accountID, groupID); err != nil {
		s.writeZaloDomainError(w, "group_disperse_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "disperse")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChangeGroupAvatar(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	imgData, _, ok := s.readValidatedImageUpload(w, r)
	if !ok {
		return
	}
	if err := s.zaloMgr.ChangeGroupAvatar(r.Context(), accountID, groupID, imgData); err != nil {
		s.writeZaloDomainError(w, "group_avatar_failed", err)
		return
	}
	var avatarURL string
	if groups, err := s.zaloMgr.GetGroupInfo(r.Context(), accountID, []string{groupID}); err == nil && len(groups) > 0 {
		avatarURL = s.signMediaURL(accountID, groups[0].AvatarURL, false)
	}
	s.broadcastGroupEvent(accountID, groupID, "update_avatar")
	writeJSON(w, http.StatusOK, map[string]string{keyAvatarURL: avatarURL})
}

func (s *Server) handleUpgradeGroupToCommunity(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.UpgradeGroupToCommunity(r.Context(), accountID, groupID); err != nil {
		s.writeZaloDomainError(w, "upgrade_community_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "update")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLeaveGroup(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Silent bool `json:"silent"`
	}
	if err := decodeOptionalJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.LeaveGroup(r.Context(), accountID, groupID, req.Silent); err != nil {
		s.writeZaloDomainError(w, "leave_group_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "leave")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddGroupMembers(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Members []string `json:"members"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.AddUserToGroup(r.Context(), accountID, groupID, req.Members); err != nil {
		s.writeZaloDomainError(w, "add_members_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "join")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRemoveGroupMember(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.RemoveUserFromGroup(r.Context(), accountID, groupID, []string{uid}); err != nil {
		s.writeZaloDomainError(w, "remove_member_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "remove_member")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddGroupDeputy(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		UserID string `json:"user_id"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.AddGroupDeputy(r.Context(), accountID, groupID, []string{req.UserID}); err != nil {
		s.writeZaloDomainError(w, "add_deputy_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "add_admin")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRemoveGroupDeputy(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.RemoveGroupDeputy(r.Context(), accountID, groupID, []string{uid}); err != nil {
		s.writeZaloDomainError(w, "remove_deputy_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "remove_admin")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTransferGroupOwner(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		UserID string `json:"user_id"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.ChangeGroupOwner(r.Context(), accountID, groupID, req.UserID); err != nil {
		s.writeZaloDomainError(w, "transfer_owner_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "update")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) loadPersistedGroupStatusMembers(ctx context.Context, accountID, groupID, status string) ([]map[string]any, string, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT zgm.user_id, zgm.display_name, zgm.avatar_url,
		       COALESCE(zc.alias, ''), COALESCE(zc.zalo_name, ''), COALESCE(zc.display_name, ''), COALESCE(zc.avatar_url, '')
		FROM zalo_group_members zgm
		LEFT JOIN zalo_contacts zc ON zc.account_id = zgm.account_id AND zc.user_id = zgm.user_id
		WHERE zgm.account_id = ? AND zgm.group_id = ? AND zgm.status = ?
		ORDER BY zgm.user_id ASC
	`, accountID, groupID, status)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = rows.Close() }()

	out := make([]map[string]any, 0)
	fpHash := sha256.New()
	for rows.Next() {
		var uid, mName, mAvatar, alias, zName, cName, cAvatar string
		if rows.Scan(&uid, &mName, &mAvatar, &alias, &zName, &cName, &cAvatar) != nil || uid == "" {
			continue
		}
		originalName := strings.TrimSpace(zName)
		if originalName == "" && strings.TrimSpace(alias) == "" {
			if cand := strings.TrimSpace(cName); cand != "" && cand != uid {
				originalName = cand
			} else if cand := strings.TrimSpace(mName); cand != "" && cand != uid {
				originalName = cand
			}
		}
		name := strings.TrimSpace(alias)
		if name == "" {
			name = strings.TrimSpace(cName)
		}
		if name == "" {
			name = strings.TrimSpace(mName)
		}
		if name == "" {
			name = originalName
		}
		if name == "" {
			name = uid
		}
		av := mAvatar
		if av == "" {
			av = cAvatar
		}
		memberDTO := map[string]any{
			keyUserID:      uid,
			keyRole:        roleMember,
			keyDisplayName: name,
			keyAvatarURL:   s.signMediaURL(accountID, av, false),
			keyStatus:      status,
		}
		if strings.TrimSpace(alias) != "" {
			memberDTO[keyAlias] = strings.TrimSpace(alias)
		}
		if originalName != "" {
			memberDTO[keyOriginalName] = originalName
		}
		out = append(out, memberDTO)
		_, _ = fpHash.Write([]byte(uid + "\x00" + name + "\x00" + av + "\n"))
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	return out, hex.EncodeToString(fpHash.Sum(nil)), nil
}

func (s *Server) handleListPendingMembers(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	cachedOnly, forceRefresh := parseDetailQueryFlags(r)
	if !forceRefresh {
		persisted, beforeFP, err := s.loadPersistedGroupStatusMembers(r.Context(), accountID, groupID, "pending")
		if err != nil {
			s.writeInternalError(w, "pending_members_failed", "Failed to load pending members", err)
			return
		}
		if cachedOnly || len(persisted) > 0 {
			if !cachedOnly {
				s.triggerDetailBgRefresh(r.Context(), accountID, groupID, "group_pending", func(ctx context.Context) {
					if _, uErr := s.zaloMgr.GetPendingGroupMembers(ctx, accountID, groupID); uErr != nil {
						return
					}
					if _, afterFP, aErr := s.loadPersistedGroupStatusMembers(ctx, accountID, groupID, "pending"); aErr == nil && afterFP != beforeFP {
						s.broadcastGroupEvent(accountID, groupID, "join_request")
					}
				})
			}
			writeJSON(w, http.StatusOK, map[string]any{keyMembers: persisted, keySupported: true})
			return
		}
	}

	uids, err := s.zaloMgr.GetPendingGroupMembers(r.Context(), accountID, groupID)
	if err != nil {
		if isGroupAdminOnlyWireError(err) {
			s.logger.Info("zalo group pending members unavailable for non-admin account", paramAccountID, accountID, keyThreadID, groupID, "error", err)
			writeJSON(w, http.StatusOK, map[string]any{keyMembers: []map[string]any{}, keySupported: false})
			return
		}
		s.writeZaloDomainError(w, "pending_members_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyMembers: s.resolveGroupMemberDTOs(r, accountID, uids, "pending"), keySupported: true})
}

func (s *Server) handleReviewPendingMembers(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Members []string `json:"members"`
		Approve bool     `json:"approve"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.ReviewPendingMemberRequest(r.Context(), accountID, groupID, req.Members, req.Approve); err != nil {
		s.writeZaloDomainError(w, "review_pending_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "join_request")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListBlockedMembers(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	cachedOnly, forceRefresh := parseDetailQueryFlags(r)
	if !forceRefresh {
		persisted, beforeFP, err := s.loadPersistedGroupStatusMembers(r.Context(), accountID, groupID, "blocked")
		if err != nil {
			s.writeInternalError(w, "blocked_members_failed", "Failed to load blocked members", err)
			return
		}
		if cachedOnly || len(persisted) > 0 {
			if !cachedOnly {
				s.triggerDetailBgRefresh(r.Context(), accountID, groupID, "group_blocked", func(ctx context.Context) {
					if _, uErr := s.zaloMgr.GetGroupBlockedMember(ctx, accountID, groupID, 1, 50); uErr != nil {
						return
					}
					if _, afterFP, aErr := s.loadPersistedGroupStatusMembers(ctx, accountID, groupID, "blocked"); aErr == nil && afterFP != beforeFP {
						s.broadcastGroupEvent(accountID, groupID, "block_member")
					}
				})
			}
			writeJSON(w, http.StatusOK, map[string]any{keyMembers: persisted, keySupported: true})
			return
		}
	}

	uids, err := s.zaloMgr.GetGroupBlockedMember(r.Context(), accountID, groupID, 1, 50)
	if err != nil {
		if isGroupAdminOnlyWireError(err) {
			s.logger.Info("zalo group blocked members unavailable for non-admin account", paramAccountID, accountID, keyThreadID, groupID, "error", err)
			writeJSON(w, http.StatusOK, map[string]any{keyMembers: []map[string]any{}, keySupported: false})
			return
		}
		s.writeZaloDomainError(w, "blocked_members_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyMembers: s.resolveGroupMemberDTOs(r, accountID, uids, "blocked"), keySupported: true})
}

func (s *Server) handleAddBlockedMembers(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Members []string `json:"members"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.AddGroupBlockedMember(r.Context(), accountID, groupID, req.Members); err != nil {
		s.writeZaloDomainError(w, "add_blocked_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "block_member")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRemoveBlockedMember(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.RemoveGroupBlockedMember(r.Context(), accountID, groupID, []string{uid}); err != nil {
		s.writeZaloDomainError(w, "remove_blocked_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "unblock_member")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetGroupLink(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	info, err := s.zaloMgr.GetGroupLinkDetail(r.Context(), accountID, groupID)
	if err != nil {
		s.writeZaloDomainError(w, "get_group_link_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		keyLink:    info.Link,
		keyEnabled: info.Enabled,
	})
}

func (s *Server) handleEnableGroupLink(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	link, err := s.zaloMgr.EnableGroupLink(r.Context(), accountID, groupID)
	if err != nil {
		s.writeZaloDomainError(w, "enable_group_link_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "new_link")
	writeJSON(w, http.StatusOK, map[string]any{
		keyLink:    link,
		keyEnabled: true,
	})
}

func (s *Server) handleDisableGroupLink(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.DisableGroupLink(r.Context(), accountID, groupID); err != nil {
		s.writeZaloDomainError(w, "disable_group_link_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePreviewGroupLink(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Link string `json:"link"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	info, err := s.zaloMgr.GetGroupLinkInfo(r.Context(), accountID, req.Link)
	if err != nil {
		s.writeZaloDomainError(w, "preview_group_link_failed", err)
		return
	}
	total := info.TotalMember
	if total == 0 {
		total = len(info.MemberUIDs)
	}
	settingsDTO := mapGroupSettingsDTO(info.Settings)
	writeJSON(w, http.StatusOK, map[string]any{
		keyGroupID:         info.GroupID,
		keyName:            info.Name,
		keyDescription:     info.Description,
		keyAvatarURL:       s.signMediaURL(accountID, info.AvatarURL, false),
		keyTotalMembers:    total,
		"is_member":        false,
		"require_approval": settingsDTO["join_appr"],
	})
}

func (s *Server) handleJoinGroupLink(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Link string `json:"link"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.JoinGroupLink(r.Context(), accountID, req.Link); err != nil {
		s.writeZaloDomainError(w, "join_group_link_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, "", "join")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListGroupInvites(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	invites, err := s.zaloMgr.GetGroupInviteBoxList(r.Context(), accountID, 1, 50)
	if err != nil {
		s.writeZaloDomainError(w, "group_invites_failed", err)
		return
	}
	out := make([]map[string]any, len(invites))
	for i, inv := range invites {
		out[i] = map[string]any{
			paramAccountID:  accountID,
			keyGroupID:      inv.GroupID,
			"group_name":    inv.GroupName,
			keyAvatarURL:    s.signMediaURL(accountID, inv.AvatarURL, false),
			"inviter_uid":   inv.InviterUID,
			keyTotalMembers: inv.TotalMembers,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": out})
}

func (s *Server) handleJoinGroupInvite(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.JoinGroupInviteBox(r.Context(), accountID, groupID); err != nil {
		s.writeZaloDomainError(w, "join_invite_failed", err)
		return
	}
	s.broadcastGroupEvent(accountID, groupID, "join")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteGroupInvite(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("gid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.DeleteGroupInviteBox(r.Context(), accountID, groupID); err != nil {
		s.writeZaloDomainError(w, "delete_invite_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleInviteUserToGroups(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		UserID   string   `json:"user_id"`
		GroupIDs []string `json:"group_ids"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.InviteUserToGroups(r.Context(), accountID, req.UserID, req.GroupIDs); err != nil {
		s.writeZaloDomainError(w, "invite_user_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func isGroupAdminOnlyWireError(err error) bool {
	if api.IsHTTPNotFound(err) {
		return true
	}
	if wireErr, ok := errors.AsType[*wire.APIError](err); ok {
		switch wireErr.Code {
		case 114, 166, 167, 403:
			return true
		}
	}
	return false
}

func (s *Server) resolveGroupMemberDTOs(r *http.Request, accountID string, uids []string, status string) []map[string]any {
	out := make([]map[string]any, 0, len(uids))
	var userMap map[string]zalo.UserInfo
	if len(uids) > 0 {
		if users, err := s.zaloMgr.GetMiniProfiles(r.Context(), accountID, uids); err == nil {
			userMap = make(map[string]zalo.UserInfo, len(users))
			for _, u := range users {
				userMap[u.UID] = u
			}
		}
	}
	contactNames := s.loadContactNamesForUIDs(r.Context(), accountID, uids)
	for _, uid := range uids {
		u := userMap[uid]
		c := contactNames[uid]
		originalName := strings.TrimSpace(u.ZaloName)
		if originalName == "" {
			originalName = c.originalName
		}
		name := c.alias
		if name == "" {
			name = strings.TrimSpace(u.Name)
		}
		if name == "" {
			name = c.displayName
		}
		if name == "" {
			name = originalName
		}
		if name == "" {
			name = uid
		}
		memberDTO := map[string]any{
			keyUserID:      uid,
			keyRole:        roleMember,
			keyDisplayName: name,
			keyAvatarURL:   s.signMediaURL(accountID, u.AvatarURL, false),
			keyStatus:      status,
		}
		if c.alias != "" {
			memberDTO[keyAlias] = c.alias
		}
		if originalName != "" {
			memberDTO[keyOriginalName] = originalName
		}
		out = append(out, memberDTO)
	}
	return out
}

func (s *Server) toGroupDTO(accountID string, g zalo.GroupInfo, linkURL string, linkEnabled bool, desc string, members []map[string]any) map[string]any {
	if desc == "" {
		desc = g.Description
	}
	admins := g.AdminUIDs
	if admins == nil {
		admins = []string{}
	}
	total := g.TotalMember
	if total == 0 {
		total = len(g.MemberUIDs)
	}
	groupType := g.GroupType
	if groupType == 0 {
		groupType = 1
	}
	dto := map[string]any{
		paramAccountID:        accountID,
		keyGroupID:            g.GroupID,
		keyName:               g.Name,
		keyDescription:        desc,
		"group_type":          groupType,
		keyAvatarURL:          s.signMediaURL(accountID, g.AvatarURL, false),
		keyCreatorUID:         g.CreatorUID,
		"admin_uids":          admins,
		keySettings:           mapGroupSettingsDTO(g.Settings),
		"invite_link":         linkURL,
		"invite_link_enabled": linkEnabled,
		keyTotalMembers:       total,
		"max_members":         g.MaxMember,
		"global_id":           g.GlobalID,
	}
	if members != nil {
		dto[keyMembers] = members
	}
	return dto
}

func mapGroupSettingsDTO(raw map[string]any) map[string]bool {
	boolVal := func(keys ...string) bool {
		for _, k := range keys {
			v, ok := raw[k]
			if !ok || v == nil {
				continue
			}
			switch tv := v.(type) {
			case bool:
				return tv
			case float64:
				return tv != 0
			case int:
				return tv != 0
			}
		}
		return false
	}
	return map[string]bool{
		"block_name":         boolVal("block_name", "blockName"),
		"sign_admin_msg":     boolVal("sign_admin_msg", "signAdminMsg"),
		"add_member_only":    boolVal("add_member_only", "addMemberOnly"),
		"set_topic_only":     boolVal("set_topic_only", "setTopicOnly"),
		"enable_msg_history": boolVal("enable_msg_history", "enableMsgHistory"),
		"join_appr":          boolVal("join_appr", "joinAppr"),
		"lock_create_post":   boolVal("lock_create_post", "lockCreatePost"),
		"lock_create_poll":   boolVal("lock_create_poll", "lockCreatePoll"),
		"lock_send_msg":      boolVal("lock_send_msg", "lockSendMsg"),
		"lock_view_member":   boolVal("lock_view_member", "lockViewMember"),
	}
}

func (s *Server) broadcastGroupEvent(accountID, groupID, subType string) {
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "zalo.group_event",
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			paramAccountID: accountID,
			keyThreadID:    groupID,
			keySubType:     subType,
		},
	})
}

func (s *Server) readValidatedImageUpload(w http.ResponseWriter, r *http.Request) ([]byte, string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, api.DefaultMaxImageUploadBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_multipart", "Expected multipart/form-data image upload")
		return nil, "", false
	}
	var fileName string
	var imgData []byte
	for {
		part, partErr := reader.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			writeError(w, http.StatusBadRequest, "invalid_multipart", partErr.Error())
			return nil, "", false
		}
		if part.FormName() != keyFile {
			_ = part.Close()
			continue
		}
		fileName = strings.TrimSpace(part.FileName())
		data, readErr := io.ReadAll(io.LimitReader(part, api.DefaultMaxImageUploadBytes+1))
		_ = part.Close()
		if readErr != nil {
			writeError(w, http.StatusBadRequest, "read_image_failed", readErr.Error())
			return nil, "", false
		}
		if int64(len(data)) > api.DefaultMaxImageUploadBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "image_too_large", "Image exceeds 10 MiB limit")
			return nil, "", false
		}
		imgData = data
		break
	}
	if len(imgData) == 0 {
		writeError(w, http.StatusBadRequest, "missing_file", "Multipart form field 'file' is required")
		return nil, "", false
	}
	if _, _, _, err := api.ValidateImageUpload(imgData, api.DefaultMaxImageUploadBytes, api.DefaultMinImageDim, api.DefaultMaxImageDim); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_image", err.Error())
		return nil, "", false
	}
	if fileName == "" {
		fileName = "image.png"
	}
	return imgData, fileName, true
}
