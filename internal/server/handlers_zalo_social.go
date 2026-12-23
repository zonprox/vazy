package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/zalo"
	"vazy/internal/zalo/api"
)

type persistedContactMeta struct {
	alias         string
	zaloName      string
	displayName   string
	avatarURL     string
	isClose       bool
	isBlocked     bool
	isFeedBlocked bool
	isOnline      bool
	lastOnlineAt  int64
}

func (s *Server) loadPersistedContacts(ctx context.Context, accountID string) map[string]persistedContactMeta {
	out := make(map[string]persistedContactMeta)
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT user_id, alias, zalo_name, display_name, avatar_url,
		       is_close_friend, is_blocked, is_feed_blocked, is_online, last_online_at
		FROM zalo_contacts
		WHERE account_id = ?
	`, accountID)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			uid, alias, zaloName, displayName, avatarURL string
			isClose, isBlocked, isFeedBlocked, isOnline  int
			lastOnlineAt                                 int64
		)
		if rows.Scan(&uid, &alias, &zaloName, &displayName, &avatarURL,
			&isClose, &isBlocked, &isFeedBlocked, &isOnline, &lastOnlineAt) == nil && uid != "" {
			out[uid] = persistedContactMeta{
				alias:         strings.TrimSpace(alias),
				zaloName:      strings.TrimSpace(zaloName),
				displayName:   strings.TrimSpace(displayName),
				avatarURL:     avatarURL,
				isClose:       isClose == 1,
				isBlocked:     isBlocked == 1,
				isFeedBlocked: isFeedBlocked == 1,
				isOnline:      isOnline == 1,
				lastOnlineAt:  lastOnlineAt,
			}
		}
	}
	return out
}

const (
	friendsLiveFetchTimeout  = 15 * time.Second
	friendsStaleThreshold    = 5 * time.Minute
	friendsBgRefreshTimeout  = 25 * time.Second
	presenceLiveFetchTimeout = 12 * time.Second
)

func (s *Server) loadPersistedFriends(ctx context.Context, accountID string) ([]map[string]any, int64) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT user_id, zalo_name, display_name, alias, username, phone_number,
		       avatar_url, cover_url, gender, dob, bio_status, global_id,
		       is_close_friend, is_blocked, is_feed_blocked, is_online, last_online_at, updated_at
		FROM zalo_contacts
		WHERE account_id = ? AND is_friend = 1
		ORDER BY COALESCE(NULLIF(alias, ''), NULLIF(display_name, ''), NULLIF(zalo_name, ''), user_id) ASC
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
			uid, zaloName, displayName, alias, username, phone  string
			avatarURL, coverURL, dob, bioStatus, globalID       string
			gender, isClose, isBlocked, isFeedBlocked, isOnline int
			lastOnlineAt, updatedAt                             int64
		)
		if rows.Scan(
			&uid, &zaloName, &displayName, &alias, &username, &phone,
			&avatarURL, &coverURL, &gender, &dob, &bioStatus, &globalID,
			&isClose, &isBlocked, &isFeedBlocked, &isOnline, &lastOnlineAt, &updatedAt,
		) != nil || uid == "" {
			continue
		}
		if updatedAt > newestAt {
			newestAt = updatedAt
		}
		u := zalo.UserInfo{
			UID:       uid,
			Name:      displayName,
			ZaloName:  zaloName,
			Username:  username,
			Phone:     phone,
			AvatarURL: avatarURL,
			CoverURL:  coverURL,
			Gender:    gender,
			DOB:       dob,
			BioStatus: bioStatus,
			GlobalID:  globalID,
			IsFriend:  true,
		}
		out = append(out, s.toContactDTO(accountID, u, alias, zaloName, isClose == 1, isBlocked == 1, isFeedBlocked == 1, isOnline == 1, lastOnlineAt))
	}
	return out, newestAt
}

func (s *Server) refreshFriendsAsync(ctx context.Context, accountID string) {
	if s.zaloMgr == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	fetchCtx, cancel := context.WithTimeout(ctx, friendsBgRefreshTimeout)
	defer cancel()
	if _, err := s.zaloMgr.GetAllFriends(fetchCtx, accountID); err != nil && !errors.Is(err, context.Canceled) {
		s.logger.Debug("background friends refresh skipped", "account_id", accountID, "error", err)
	}
}

func (s *Server) handleListFriends(w http.ResponseWriter, r *http.Request) {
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

	persistedFriends, newestUpdatedAt := s.loadPersistedFriends(r.Context(), accountID)
	if !forceRefresh && len(persistedFriends) > 0 {
		if newestUpdatedAt == 0 || time.Since(time.Unix(newestUpdatedAt, 0)) > friendsStaleThreshold {
			if s.bgCtx != nil && s.bgCtx.Err() == nil {
				s.bgWG.Go(func() {
					s.refreshFriendsAsync(s.bgCtx, accountID)
				})
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{keyFriends: persistedFriends})
		return
	}

	fetchCtx, cancel := context.WithTimeout(r.Context(), friendsLiveFetchTimeout)
	defer cancel()
	users, err := s.zaloMgr.GetAllFriends(fetchCtx, accountID)
	if err != nil {
		if len(persistedFriends) > 0 {
			s.logger.Warn("live friends refresh failed; serving cached friends", "account_id", accountID, "error", err)
			writeJSON(w, http.StatusOK, map[string]any{keyFriends: persistedFriends})
			return
		}
		s.writeZaloDomainError(w, "friends_list_failed", err)
		return
	}
	persisted := s.loadPersistedContacts(r.Context(), accountID)
	out := make([]map[string]any, len(users))
	for i, u := range users {
		u.IsFriend = true
		meta := persisted[u.UID]
		out[i] = s.toContactDTO(accountID, u, meta.alias, meta.zaloName, meta.isClose, meta.isBlocked, meta.isFeedBlocked, meta.isOnline, meta.lastOnlineAt)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyFriends: out})
}

func (s *Server) handleListOnlineFriends(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	fetchCtx, cancel := context.WithTimeout(r.Context(), presenceLiveFetchTimeout)
	defer cancel()
	uids, err := s.zaloMgr.GetFriendOnlines(fetchCtx, accountID)
	if err != nil {
		if api.IsHTTPNotFound(err) {
			s.logger.Info("zalo optional endpoint unavailable", "account_id", accountID, "code", "online_friends_unavailable", "error", err)
			writeJSON(w, http.StatusOK, map[string]any{keyFriends: []any{}, keySupported: false})
			return
		}
		s.writeZaloDomainError(w, "online_friends_failed", err)
		return
	}
	persisted := s.loadPersistedContacts(r.Context(), accountID)
	out := make([]map[string]any, 0, len(uids))
	for _, uid := range uids {
		meta := persisted[uid]
		u := zalo.UserInfo{
			UID:       uid,
			Name:      meta.displayName,
			ZaloName:  meta.zaloName,
			AvatarURL: meta.avatarURL,
			IsFriend:  true,
		}
		out = append(out, s.toContactDTO(accountID, u, meta.alias, meta.zaloName, meta.isClose, meta.isBlocked, meta.isFeedBlocked, true, meta.lastOnlineAt))
	}
	writeJSON(w, http.StatusOK, map[string]any{keyFriends: out, keySupported: true})
}

func (s *Server) handleListCloseFriends(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	fetchCtx, cancel := context.WithTimeout(r.Context(), presenceLiveFetchTimeout)
	defer cancel()
	uids, err := s.zaloMgr.GetCloseFriends(fetchCtx, accountID)
	if err != nil {
		if api.IsHTTPNotFound(err) {
			s.logger.Info("zalo optional endpoint unavailable", "account_id", accountID, "code", "close_friends_unavailable", "error", err)
			writeJSON(w, http.StatusOK, map[string]any{keyFriends: []any{}, keySupported: false})
			return
		}
		s.writeZaloDomainError(w, "close_friends_failed", err)
		return
	}
	persisted := s.loadPersistedContacts(r.Context(), accountID)
	out := make([]map[string]any, 0, len(uids))
	for _, uid := range uids {
		meta := persisted[uid]
		u := zalo.UserInfo{
			UID:       uid,
			Name:      meta.displayName,
			ZaloName:  meta.zaloName,
			AvatarURL: meta.avatarURL,
			IsFriend:  true,
		}
		out = append(out, s.toContactDTO(accountID, u, meta.alias, meta.zaloName, true, meta.isBlocked, meta.isFeedBlocked, meta.isOnline, meta.lastOnlineAt))
	}
	writeJSON(w, http.StatusOK, map[string]any{keyFriends: out, keySupported: true})
}

func (s *Server) handleSearchFriends(w http.ResponseWriter, r *http.Request) {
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
		Phone    string   `json:"phone"`
		Phones   []string `json:"phones"`
		Username string   `json:"username"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var found []zalo.UserInfo
	switch {
	case len(req.Phones) > 0:
		res, err := s.zaloMgr.GetMultiUsersByPhones(r.Context(), accountID, req.Phones)
		if err != nil && !errors.Is(err, api.ErrUserNotFound) {
			s.writeZaloDomainError(w, "friend_search_failed", err)
			return
		}
		found = res
	case strings.TrimSpace(req.Phone) != "":
		u, err := s.zaloMgr.FindUser(r.Context(), accountID, strings.TrimSpace(req.Phone))
		if err != nil {
			if errors.Is(err, api.ErrUserNotFound) {
				writeJSON(w, http.StatusOK, map[string]any{keyUsers: []any{}})
				return
			}
			s.writeZaloDomainError(w, "friend_search_failed", err)
			return
		}
		found = []zalo.UserInfo{u}
	case strings.TrimSpace(req.Username) != "":
		u, err := s.zaloMgr.FindUserByUsername(r.Context(), accountID, strings.TrimSpace(req.Username))
		if err != nil {
			if errors.Is(err, api.ErrUserNotFound) {
				writeJSON(w, http.StatusOK, map[string]any{keyUsers: []any{}})
				return
			}
			s.writeZaloDomainError(w, "friend_search_failed", err)
			return
		}
		found = []zalo.UserInfo{u}
	default:
		writeError(w, http.StatusBadRequest, "invalid_search", "phone, phones, or username is required")
		return
	}

	persisted := s.loadPersistedContacts(r.Context(), accountID)
	out := make([]map[string]any, 0, len(found))
	for _, u := range found {
		meta := persisted[u.UID]
		lastAt := u.LastActionAt
		if lastAt == 0 {
			lastAt = meta.lastOnlineAt
		}
		out = append(out, s.toContactDTO(accountID, u, meta.alias, meta.zaloName, meta.isClose, meta.isBlocked, meta.isFeedBlocked, meta.isOnline, lastAt))
	}
	writeJSON(w, http.StatusOK, map[string]any{keyUsers: out})
}

func (s *Server) handleListFriendRequests(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	sent, _ := s.zaloMgr.GetSentFriendRequest(r.Context(), accountID)
	recs, _ := s.zaloMgr.GetFriendRecommendations(r.Context(), accountID)

	out := make([]map[string]any, 0, len(sent)+len(recs))
	seen := make(map[string]struct{})

	rows, err := s.db.SQL().QueryContext(r.Context(), `
		SELECT user_id, direction, display_name, avatar_url, message, source, is_seen, created_at
		FROM zalo_friend_requests
		WHERE account_id = ? AND direction = 'received'
		ORDER BY updated_at DESC LIMIT 100
	`, accountID)
	if err == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var uid, dir, name, avatar, msg string
			var source, isSeen int
			var createdAt int64
			if rows.Scan(&uid, &dir, &name, &avatar, &msg, &source, &isSeen, &createdAt) == nil {
				seen[dir+":"+uid] = struct{}{}
				out = append(out, map[string]any{
					paramAccountID: accountID,
					keyUserID:      uid,
					keyDirection:   dir,
					keyDisplayName: name,
					keyAvatarURL:   s.signMediaURL(accountID, avatar, false),
					keyMessage:     msg,
					keySource:      source,
					keyIsSeen:      isSeen == 1,
					keyCreatedAt:   createdAt,
				})
			}
		}
	}

	for _, it := range sent {
		if _, dup := seen["sent:"+it.UID]; dup {
			continue
		}
		out = append(out, map[string]any{
			paramAccountID: accountID,
			keyUserID:      it.UID,
			keyDirection:   "sent",
			keyDisplayName: it.DisplayName,
			keyAvatarURL:   s.signMediaURL(accountID, it.AvatarURL, false),
			keyMessage:     it.Message,
			keySource:      it.Source,
			keyIsSeen:      it.IsSeen,
			keyCreatedAt:   it.CreatedAt,
		})
	}
	for _, it := range recs {
		if _, dup := seen["recommendation:"+it.UID]; dup {
			continue
		}
		out = append(out, map[string]any{
			paramAccountID: accountID,
			keyUserID:      it.UID,
			keyDirection:   "recommendation",
			keyDisplayName: it.DisplayName,
			keyAvatarURL:   s.signMediaURL(accountID, it.AvatarURL, false),
			keyMessage:     it.Message,
			keySource:      it.Source,
			keyIsSeen:      it.IsSeen,
			keyCreatedAt:   it.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": out})
}

func (s *Server) handleSendFriendRequest(w http.ResponseWriter, r *http.Request) {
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
		UserID  string `json:"user_id"`
		Message string `json:"message"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.UserID) == "" {
		writeError(w, http.StatusBadRequest, "invalid_user_id", "user_id is required")
		return
	}
	if err := s.zaloMgr.SendFriendRequest(r.Context(), accountID, req.UserID, req.Message); err != nil {
		s.writeZaloDomainError(w, "send_friend_request_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, req.UserID, "request_sent")
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (s *Server) handleAcceptFriendRequest(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.AcceptFriendRequest(r.Context(), accountID, uid); err != nil {
		s.writeZaloDomainError(w, "accept_friend_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, uid, "accept")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRejectFriendRequest(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.RejectFriendRequest(r.Context(), accountID, uid); err != nil {
		s.writeZaloDomainError(w, "reject_friend_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, uid, "reject")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUndoFriendRequest(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.UndoFriendRequest(r.Context(), accountID, uid); err != nil {
		s.writeZaloDomainError(w, "undo_friend_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, uid, "undo")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetFriendDetail(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	var u zalo.UserInfo
	if users, err := s.zaloMgr.GetUserInfo(r.Context(), accountID, []string{uid}); err == nil && len(users) > 0 {
		u = users[0]
	} else {
		u.UID = uid
	}
	if aliases, err := s.zaloMgr.GetAliasList(r.Context(), accountID); err == nil {
		if al, ok := aliases[uid]; ok && al != "" {
			// Populate alias from DB or alias list below
			_ = al
		}
	}

	var alias, dbZaloName string
	var isClose, isBlocked, isFeedBlocked, isOnline int
	var lastOnlineAt int64
	_ = s.db.SQL().QueryRowContext(r.Context(), `
		SELECT alias, zalo_name, is_close_friend, is_blocked, is_feed_blocked, is_online, last_online_at
		FROM zalo_contacts WHERE account_id = ? AND user_id = ?
	`, accountID, uid).Scan(&alias, &dbZaloName, &isClose, &isBlocked, &isFeedBlocked, &isOnline, &lastOnlineAt)

	if online, err := s.zaloMgr.LastOnline(r.Context(), accountID, uid); err == nil {
		isOnline = boolToIntVal(online.IsOnline)
		if online.LastOnlineAt > 0 {
			lastOnlineAt = online.LastOnlineAt
		}
	}

	mutualIDs, _ := s.zaloMgr.GetRelatedFriendGroup(r.Context(), accountID, uid)
	mutualGroups := make([]map[string]any, 0, len(mutualIDs))
	if len(mutualIDs) > 0 {
		if groups, err := s.zaloMgr.GetGroupInfo(r.Context(), accountID, mutualIDs); err == nil {
			for _, g := range groups {
				mutualGroups = append(mutualGroups, s.toGroupDTO(accountID, g, "", false, "", nil))
			}
		} else {
			for _, gid := range mutualIDs {
				mutualGroups = append(mutualGroups, s.toGroupDTO(accountID, zalo.GroupInfo{GroupID: gid, Name: gid}, "", false, "", nil))
			}
		}
	}

	var qrURL string
	if qrs, err := s.zaloMgr.GetQR(r.Context(), accountID, []string{uid}); err == nil {
		qrURL = s.signMediaURL(accountID, qrs[uid], false)
	}

	contactDTO := s.toContactDTO(accountID, u, alias, dbZaloName, isClose == 1, isBlocked == 1, isFeedBlocked == 1, isOnline == 1, lastOnlineAt)

	resp := map[string]any{
		"contact":       contactDTO,
		"mutual_groups": mutualGroups,
	}
	if qrURL != "" {
		resp["qr_url"] = qrURL
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRemoveFriend(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.RemoveFriend(r.Context(), accountID, uid); err != nil {
		s.writeZaloDomainError(w, "remove_friend_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, uid, "remove")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetFriendAlias(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Alias string `json:"alias"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.ChangeFriendAlias(r.Context(), accountID, uid, req.Alias); err != nil {
		s.writeZaloDomainError(w, "set_alias_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, uid, "alias")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRemoveFriendAlias(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.RemoveFriendAlias(r.Context(), accountID, uid); err != nil {
		s.writeZaloDomainError(w, "remove_alias_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, uid, "alias")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleBlockUser(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.BlockUser(r.Context(), accountID, uid); err != nil {
		s.writeZaloDomainError(w, "block_user_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, uid, "block")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUnblockUser(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.UnblockUser(r.Context(), accountID, uid); err != nil {
		s.writeZaloDomainError(w, "unblock_user_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, uid, "unblock")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleFeedBlockUser(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Blocked bool `json:"blocked"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.BlockViewFeed(r.Context(), accountID, uid, req.Blocked); err != nil {
		s.writeZaloDomainError(w, "feed_block_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleReportUser(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Reason  int    `json:"reason"`
		Content string `json:"content"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.SendReport(r.Context(), accountID, uid, threadTypeUser, req.Reason, req.Content); err != nil {
		s.writeZaloDomainError(w, "report_user_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) toContactDTO(accountID string, u zalo.UserInfo, alias, fallbackOriginal string, isClose, isBlocked, isFeedBlocked, isOnline bool, lastOnlineAt int64) map[string]any {
	alias = strings.TrimSpace(alias)
	originalName := strings.TrimSpace(u.ZaloName)
	if originalName == "" {
		originalName = strings.TrimSpace(fallbackOriginal)
	}
	if originalName == "" && alias == "" {
		if trimmedName := strings.TrimSpace(u.Name); trimmedName != "" && trimmedName != u.UID {
			originalName = trimmedName
		}
	}
	displayName := alias
	if displayName == "" {
		displayName = strings.TrimSpace(u.Name)
	}
	if displayName == "" {
		displayName = originalName
	}
	if displayName == "" {
		displayName = u.UID
	}
	return map[string]any{
		paramAccountID:    accountID,
		keyUserID:         u.UID,
		"zalo_name":       originalName,
		keyOriginalName:   originalName,
		keyDisplayName:    displayName,
		keyAlias:          alias,
		"username":        u.Username,
		keyPhoneNumber:    u.Phone,
		keyAvatarURL:      s.signMediaURL(accountID, u.AvatarURL, false),
		"cover_url":       s.signMediaURL(accountID, u.CoverURL, false),
		"gender":          u.Gender,
		"dob":             u.DOB,
		"bio_status":      u.BioStatus,
		"is_friend":       u.IsFriend,
		"is_close_friend": isClose,
		"is_blocked":      isBlocked,
		"is_feed_blocked": isFeedBlocked,
		"is_online":       isOnline,
		"last_online_at":  lastOnlineAt,
		"global_id":       u.GlobalID,
	}
}

func (s *Server) broadcastFriendEvent(accountID, uid, subType string) {
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "zalo.friend_event",
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			paramAccountID: accountID,
			keyThreadID:    uid,
			keySubType:     subType,
			"target_uid":   uid,
		},
	})
}

func boolToIntVal(b bool) int {
	if b {
		return 1
	}
	return 0
}
