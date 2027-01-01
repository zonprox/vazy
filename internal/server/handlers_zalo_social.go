package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strconv"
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

const (
	socialNegativeCacheTTL        = 1 * time.Hour
	socialNegativeCacheMaxEntries = 1024
	socialOnlineFriendsNegKey     = "online_friends_unavailable"
	socialCloseFriendsNegKey      = "close_friends_unavailable"
)

func (s *Server) isSocialNegativeCached(accountID, endpointKey string) bool {
	if s == nil || accountID == "" || endpointKey == "" {
		return false
	}
	cacheKey := accountID + ":" + endpointKey
	now := time.Now()
	s.negCacheMu.RLock()
	exp, ok := s.negEndpointCache[cacheKey]
	s.negCacheMu.RUnlock()
	if !ok {
		return false
	}
	if !now.Before(exp) {
		s.negCacheMu.Lock()
		if curExp, stillThere := s.negEndpointCache[cacheKey]; stillThere && !now.Before(curExp) {
			delete(s.negEndpointCache, cacheKey)
		}
		s.negCacheMu.Unlock()
		return false
	}
	return true
}

func (s *Server) setSocialNegativeCache(accountID, endpointKey string) {
	if s == nil || accountID == "" || endpointKey == "" {
		return
	}
	now := time.Now()
	s.negCacheMu.Lock()
	if s.negEndpointCache == nil {
		s.negEndpointCache = make(map[string]time.Time)
	}
	for k, exp := range s.negEndpointCache {
		if !now.Before(exp) {
			delete(s.negEndpointCache, k)
		}
	}
	key := accountID + ":" + endpointKey
	if _, exists := s.negEndpointCache[key]; !exists && len(s.negEndpointCache) >= socialNegativeCacheMaxEntries {
		var oldestKey string
		var oldestExp time.Time
		for k, exp := range s.negEndpointCache {
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey = k
				oldestExp = exp
			}
		}
		if oldestKey != "" {
			delete(s.negEndpointCache, oldestKey)
		}
	}
	s.negEndpointCache[key] = now.Add(socialNegativeCacheTTL)
	s.negCacheMu.Unlock()
}

// ClearAccountSocialNegativeCache invalidates per-account 1h negative endpoint cache entries on reconnect/re-auth.
func (s *Server) ClearAccountSocialNegativeCache(accountID string) {
	if s == nil {
		return
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return
	}
	prefix := accountID + ":"
	s.negCacheMu.Lock()
	for k := range s.negEndpointCache {
		if strings.HasPrefix(k, prefix) {
			delete(s.negEndpointCache, k)
		}
	}
	s.negCacheMu.Unlock()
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
	if s.isSocialNegativeCached(accountID, socialOnlineFriendsNegKey) {
		writeJSON(w, http.StatusOK, map[string]any{keyFriends: []any{}, keySupported: false})
		return
	}
	fetchCtx, cancel := context.WithTimeout(r.Context(), presenceLiveFetchTimeout)
	defer cancel()
	uids, err := s.zaloMgr.GetFriendOnlines(fetchCtx, accountID)
	if err != nil {
		if api.IsHTTPNotFound(err) {
			s.setSocialNegativeCache(accountID, socialOnlineFriendsNegKey)
			s.logger.Info("zalo optional endpoint unavailable", "account_id", accountID, "code", socialOnlineFriendsNegKey, "error", err)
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
	if s.isSocialNegativeCached(accountID, socialCloseFriendsNegKey) {
		writeJSON(w, http.StatusOK, map[string]any{keyFriends: []any{}, keySupported: false})
		return
	}
	fetchCtx, cancel := context.WithTimeout(r.Context(), presenceLiveFetchTimeout)
	defer cancel()
	uids, err := s.zaloMgr.GetCloseFriends(fetchCtx, accountID)
	if err != nil {
		if api.IsHTTPNotFound(err) {
			s.setSocialNegativeCache(accountID, socialCloseFriendsNegKey)
			s.logger.Info("zalo optional endpoint unavailable", "account_id", accountID, "code", socialCloseFriendsNegKey, "error", err)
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

func (s *Server) handleListBlockedFriends(w http.ResponseWriter, r *http.Request) {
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
	users, err := s.zaloMgr.GetBlockedFriends(fetchCtx, accountID)
	if err != nil {
		s.writeZaloDomainError(w, "blocked_friends_failed", err)
		return
	}
	persisted := s.loadPersistedContacts(r.Context(), accountID)
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		meta := persisted[u.UID]
		out = append(out, s.toContactDTO(accountID, u, meta.alias, meta.zaloName, meta.isClose, true, meta.isFeedBlocked, meta.isOnline, meta.lastOnlineAt))
	}
	writeJSON(w, http.StatusOK, map[string]any{keyFriends: out})
}

func (s *Server) handleGetProfileExtra(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if uid == "" {
		writeError(w, http.StatusBadRequest, errCodeInvalidUserID, errMsgUserIDRequired)
		return
	}
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	extra, err := s.zaloMgr.GetProfileExtra(r.Context(), accountID, uid)
	if err != nil {
		s.writeZaloDomainError(w, "profile_extra_failed", err)
		return
	}
	if extra == nil {
		extra = map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"extra": extra})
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

const (
	dirReceived          = "received"
	dirSent              = "sent"
	dirRecommendation    = "recommendation"
	keyRequestType       = "type"
	errCodeInvalidUserID = "invalid_user_id"
	errMsgUserIDRequired = "user_id is required"
)

type persistedFriendReqRow struct {
	uid         string
	direction   string
	displayName string
	avatarURL   string
	message     string
	source      int
	isSeen      bool
	createdAt   int64
}

func (s *Server) loadPersistedFriendRequests(ctx context.Context, accountID string) (received, sent, recs []persistedFriendReqRow) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT user_id, direction, display_name, avatar_url, message, source, is_seen, created_at
		FROM zalo_friend_requests
		WHERE account_id = ?
		ORDER BY CASE direction WHEN 'received' THEN 0 WHEN 'sent' THEN 1 ELSE 2 END, updated_at DESC
		LIMIT 200
	`, accountID)
	if err != nil {
		s.logger.Warn("query persisted friend requests failed", paramAccountID, accountID, "error", err)
		return nil, nil, nil
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var row persistedFriendReqRow
		var isSeen int
		if scanErr := rows.Scan(
			&row.uid, &row.direction, &row.displayName, &row.avatarURL,
			&row.message, &row.source, &isSeen, &row.createdAt,
		); scanErr != nil {
			continue
		}
		row.uid = strings.TrimSpace(row.uid)
		if row.uid == "" {
			continue
		}
		row.isSeen = isSeen == 1
		switch row.direction {
		case dirReceived:
			received = append(received, row)
		case dirSent:
			sent = append(sent, row)
		case dirRecommendation:
			recs = append(recs, row)
		}
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		s.logger.Warn("iterate persisted friend requests failed", paramAccountID, accountID, "error", rowsErr)
	}
	return received, sent, recs
}

func (s *Server) friendRequestDTO(accountID, uid, direction string, reqType int, displayName, avatarURL, message string, source int, isSeen bool, createdAt int64) map[string]any {
	return map[string]any{
		paramAccountID: accountID,
		keyUserID:      uid,
		keyDirection:   direction,
		keyRequestType: reqType,
		keyDisplayName: displayName,
		keyAvatarURL:   s.signAvatarURL(accountID, avatarURL),
		keyMessage:     api.SanitizeFriendRequestMessage(message),
		keySource:      source,
		keyIsSeen:      isSeen,
		keyCreatedAt:   createdAt,
	}
}

func firstNonNilErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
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

	sent, sentErr := s.zaloMgr.GetSentFriendRequest(r.Context(), accountID)
	if sentErr != nil {
		s.logger.Warn("fetch sent friend requests failed", paramAccountID, accountID, "error", sentErr)
	}
	recs, recsErr := s.zaloMgr.GetFriendRecommendations(r.Context(), accountID)
	if recsErr != nil {
		s.logger.Warn("fetch friend recommendations failed", paramAccountID, accountID, "error", recsErr)
	}

	var dbReceived, dbSent, dbRecs []persistedFriendReqRow
	if recsErr != nil || sentErr != nil {
		dbReceived, dbSent, dbRecs = s.loadPersistedFriendRequests(r.Context(), accountID)
	}
	hasRecsFallback := len(dbReceived) > 0 || len(dbRecs) > 0
	if recsErr != nil && !hasRecsFallback {
		s.writeZaloDomainError(w, "friend_requests_failed", recsErr)
		return
	}

	out := make([]map[string]any, 0, len(sent)+len(recs)+len(dbReceived)+len(dbSent)+len(dbRecs))
	receivedUIDs := make(map[string]struct{})
	sentUIDs := make(map[string]struct{})
	recUIDs := make(map[string]struct{})

	if recsErr == nil {
		for _, it := range recs {
			uid := strings.TrimSpace(it.UID)
			if uid == "" || it.Type != 2 {
				continue
			}
			if _, dup := receivedUIDs[uid]; dup {
				continue
			}
			receivedUIDs[uid] = struct{}{}
			out = append(out, s.friendRequestDTO(accountID, uid, dirReceived, 2, it.DisplayName, it.AvatarURL, it.Message, it.Source, it.IsSeen, it.CreatedAt))
		}
	} else {
		s.logger.Warn("serving persisted received friend requests after upstream failure", paramAccountID, accountID, "count", len(dbReceived))
		for _, row := range dbReceived {
			if _, dup := receivedUIDs[row.uid]; dup {
				continue
			}
			receivedUIDs[row.uid] = struct{}{}
			out = append(out, s.friendRequestDTO(accountID, row.uid, dirReceived, 2, row.displayName, row.avatarURL, row.message, row.source, row.isSeen, row.createdAt))
		}
	}

	if sentErr == nil {
		for _, it := range sent {
			uid := strings.TrimSpace(it.UID)
			if uid == "" {
				continue
			}
			if _, dup := sentUIDs[uid]; dup {
				continue
			}
			sentUIDs[uid] = struct{}{}
			out = append(out, s.friendRequestDTO(accountID, uid, dirSent, 0, it.DisplayName, it.AvatarURL, it.Message, it.Source, it.IsSeen, it.CreatedAt))
		}
	} else if len(dbSent) > 0 {
		s.logger.Warn("serving persisted sent friend requests after upstream failure", paramAccountID, accountID, "count", len(dbSent))
		for _, row := range dbSent {
			if _, dup := sentUIDs[row.uid]; dup {
				continue
			}
			sentUIDs[row.uid] = struct{}{}
			out = append(out, s.friendRequestDTO(accountID, row.uid, dirSent, 0, row.displayName, row.avatarURL, row.message, row.source, row.isSeen, row.createdAt))
		}
	}

	if recsErr == nil {
		for _, it := range recs {
			uid := strings.TrimSpace(it.UID)
			if uid == "" || it.Type == 2 {
				continue
			}
			if _, inRecv := receivedUIDs[uid]; inRecv {
				continue
			}
			if _, inSent := sentUIDs[uid]; inSent {
				continue
			}
			if _, dup := recUIDs[uid]; dup {
				continue
			}
			recUIDs[uid] = struct{}{}
			reqType := it.Type
			if reqType == 0 {
				reqType = 1
			}
			out = append(out, s.friendRequestDTO(accountID, uid, dirRecommendation, reqType, it.DisplayName, it.AvatarURL, it.Message, it.Source, it.IsSeen, it.CreatedAt))
		}
	} else if len(dbRecs) > 0 {
		s.logger.Warn("serving persisted recommendation friend requests after upstream failure", paramAccountID, accountID, "count", len(dbRecs))
		for _, row := range dbRecs {
			if _, inRecv := receivedUIDs[row.uid]; inRecv {
				continue
			}
			if _, inSent := sentUIDs[row.uid]; inSent {
				continue
			}
			if _, dup := recUIDs[row.uid]; dup {
				continue
			}
			recUIDs[row.uid] = struct{}{}
			out = append(out, s.friendRequestDTO(accountID, row.uid, dirRecommendation, 1, row.displayName, row.avatarURL, row.message, row.source, row.isSeen, row.createdAt))
		}
	}

	if len(out) == 0 && (recsErr != nil || sentErr != nil) {
		s.writeZaloDomainError(w, "friend_requests_failed", firstNonNilErr(recsErr, sentErr))
		return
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
	uid := strings.TrimSpace(req.UserID)
	if uid == "" {
		writeError(w, http.StatusBadRequest, errCodeInvalidUserID, errMsgUserIDRequired)
		return
	}
	if err := s.zaloMgr.SendFriendRequest(r.Context(), accountID, uid, req.Message); err != nil {
		s.writeZaloDomainError(w, "send_friend_request_failed", err)
		return
	}
	s.broadcastFriendEvent(accountID, uid, "request_sent")
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (s *Server) handleAcceptFriendRequest(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	if uid == "" {
		writeError(w, http.StatusBadRequest, errCodeInvalidUserID, errMsgUserIDRequired)
		return
	}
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
	if uid == "" {
		writeError(w, http.StatusBadRequest, errCodeInvalidUserID, errMsgUserIDRequired)
		return
	}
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
	if uid == "" {
		writeError(w, http.StatusBadRequest, errCodeInvalidUserID, errMsgUserIDRequired)
		return
	}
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

func (s *Server) loadPersistedFriendDetail(ctx context.Context, accountID, uid string) (contactDTO map[string]any, mutualGroups []map[string]any, found bool, fingerprint string) {
	var (
		zaloName, displayName, alias, username, phone       string
		avatarURL, coverURL, dob, bioStatus, globalID       string
		gender, isFriend, isClose, isBlocked, isFeedBlocked int
		isOnline                                            int
		lastOnlineAt                                        int64
	)
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT zalo_name, display_name, alias, username, phone_number,
		       avatar_url, cover_url, gender, dob, bio_status,
		       is_friend, is_close_friend, is_blocked, is_feed_blocked,
		       is_online, last_online_at, global_id
		FROM zalo_contacts
		WHERE account_id = ? AND user_id = ?
		LIMIT 1
	`, accountID, uid).Scan(
		&zaloName, &displayName, &alias, &username, &phone,
		&avatarURL, &coverURL, &gender, &dob, &bioStatus,
		&isFriend, &isClose, &isBlocked, &isFeedBlocked,
		&isOnline, &lastOnlineAt, &globalID,
	)
	found = err == nil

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
		IsFriend:  isFriend == 1,
	}
	contactDTO = s.toContactDTO(accountID, u, alias, zaloName, isClose == 1, isBlocked == 1, isFeedBlocked == 1, isOnline == 1, lastOnlineAt)

	fpHash := sha256.New()
	_, _ = fpHash.Write([]byte(
		strconv.FormatBool(found) + "\x00" + zaloName + "\x00" + displayName + "\x00" + alias + "\x00" +
			username + "\x00" + phone + "\x00" + avatarURL + "\x00" + coverURL + "\x00" +
			strconv.Itoa(gender) + "\x00" + dob + "\x00" + bioStatus + "\x00" +
			strconv.Itoa(isFriend) + "\x00" + strconv.Itoa(isClose) + "\x00" +
			strconv.Itoa(isBlocked) + "\x00" + strconv.Itoa(isFeedBlocked) + "\x00" +
			strconv.Itoa(isOnline) + "\x00" + strconv.FormatInt(lastOnlineAt, 10) + "\x00" + globalID + "\n",
	))

	mutualGroups = make([]map[string]any, 0)
	rows, qErr := s.db.SQL().QueryContext(ctx, `
		SELECT zg.group_id, zg.name, zg.description, zg.group_type, zg.avatar_url,
		       zg.creator_uid, zg.admin_uids_json, zg.settings_json, zg.invite_link,
		       zg.invite_link_enabled, zg.total_members, zg.max_members, zg.global_id
		FROM zalo_group_members zgm
		JOIN zalo_groups zg ON zg.account_id = zgm.account_id AND zg.group_id = zgm.group_id
		WHERE zgm.account_id = ? AND zgm.user_id = ? AND zgm.status = 'active'
		ORDER BY zg.group_id ASC
	`, accountID, uid)
	if qErr == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var (
				gid, name, desc, gAvatar, creator, adminsJSON, settingsJSON, inviteLink, globID string
				gType, inviteEnabled, totalMem, maxMem                                          int
			)
			if rows.Scan(&gid, &name, &desc, &gType, &gAvatar, &creator, &adminsJSON, &settingsJSON, &inviteLink, &inviteEnabled, &totalMem, &maxMem, &globID) != nil || gid == "" {
				continue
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
				GroupID:     gid,
				Name:        name,
				Description: desc,
				GroupType:   gType,
				AvatarURL:   gAvatar,
				CreatorUID:  creator,
				AdminUIDs:   admins,
				TotalMember: totalMem,
				MaxMember:   maxMem,
				GlobalID:    globID,
				Settings:    settings,
			}
			mutualGroups = append(mutualGroups, s.toGroupDTO(accountID, g, inviteLink, inviteEnabled == 1, desc, nil))
			_, _ = fpHash.Write([]byte("mg:" + gid + "\x00" + name + "\x00" + strconv.Itoa(totalMem) + "\n"))
		}
	}
	return contactDTO, mutualGroups, found, hex.EncodeToString(fpHash.Sum(nil))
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

	cachedOnly, forceRefresh := parseDetailQueryFlags(r)
	fetchUpstream := func(ctx context.Context) (zalo.UserInfo, []map[string]any, string, int, int64) {
		var u zalo.UserInfo
		if users, err := s.zaloMgr.GetUserInfo(ctx, accountID, []string{uid}); err == nil && len(users) > 0 {
			u = users[0]
		} else {
			u.UID = uid
		}
		_, _ = s.zaloMgr.GetAliasList(ctx, accountID)
		isOnline := 0
		var lastOnlineAt int64
		if online, err := s.zaloMgr.LastOnline(ctx, accountID, uid); err == nil {
			isOnline = boolToIntVal(online.IsOnline)
			if online.LastOnlineAt > 0 {
				lastOnlineAt = online.LastOnlineAt
			}
		}
		mutualIDs, _ := s.zaloMgr.GetRelatedFriendGroup(ctx, accountID, uid)
		mutualGroups := make([]map[string]any, 0, len(mutualIDs))
		if len(mutualIDs) > 0 {
			if groups, err := s.zaloMgr.GetGroupInfo(ctx, accountID, mutualIDs); err == nil {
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
		if qrs, err := s.zaloMgr.GetQR(ctx, accountID, []string{uid}); err == nil {
			qrURL = s.signMediaURL(accountID, qrs[uid], false)
		}
		return u, mutualGroups, qrURL, isOnline, lastOnlineAt
	}

	if !forceRefresh {
		contactDTO, mutualGroups, found, beforeFP := s.loadPersistedFriendDetail(r.Context(), accountID, uid)
		if cachedOnly || found {
			if !cachedOnly {
				s.triggerDetailBgRefresh(r.Context(), accountID, uid, "friend_detail", func(ctx context.Context) {
					_, _, _, _, _ = fetchUpstream(ctx)
					if _, _, _, afterFP := s.loadPersistedFriendDetail(ctx, accountID, uid); afterFP != beforeFP {
						s.broadcastFriendEvent(accountID, uid, "detail_updated")
					}
				})
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"contact":       contactDTO,
				"mutual_groups": mutualGroups,
			})
			return
		}
	}

	u, mutualGroups, qrURL, isOnline, lastOnlineAt := fetchUpstream(r.Context())

	var alias, dbZaloName string
	var isClose, isBlocked, isFeedBlocked, dbOnline int
	var dbLastOnlineAt int64
	err := s.db.SQL().QueryRowContext(r.Context(), `
		SELECT alias, zalo_name, is_close_friend, is_blocked, is_feed_blocked, is_online, last_online_at
		FROM zalo_contacts WHERE account_id = ? AND user_id = ?
	`, accountID, uid).Scan(&alias, &dbZaloName, &isClose, &isBlocked, &isFeedBlocked, &dbOnline, &dbLastOnlineAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.logger.Debug("load friend contact metadata failed", paramAccountID, accountID, keyUserID, uid, "error", err)
	}
	if lastOnlineAt == 0 {
		isOnline = dbOnline
		lastOnlineAt = dbLastOnlineAt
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
		keyAvatarURL:      s.signAvatarURL(accountID, u.AvatarURL),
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
