package zalo

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"time"

	"vazy/internal/zalo/api"
)

const friendReqDirReceived = "received"

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (m *Manager) withImmediateTx(ctx context.Context, fn func(exec sqlExecer)) {
	if ctx.Err() != nil {
		return
	}
	tx, err := m.db.BeginImmediate(ctx)
	if err != nil {
		m.logger.Warn("begin immediate tx failed; falling back to direct connection", "error", err)
		fn(m.db.SQL())
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	fn(tx)
	if err := tx.Commit(); err != nil {
		m.logger.Warn("commit immediate tx failed", "error", err)
		return
	}
	committed = true
}

func (m *Manager) SyncFriendsAndGroups(ctx context.Context, accountID string) ([]ThreadInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}

	friends, friendErr := cli.GetAllFriends(ctx)
	if friendErr != nil {
		m.logger.Warn("zalo friend list sync failed", "account_id", accountID, "error", friendErr)
	}

	groups, groupErr := cli.GetAllGroups(ctx)
	if groupErr != nil {
		m.logger.Warn("zalo group list sync failed", "account_id", accountID, "error", groupErr)
	}

	aliases, aliasErr := cli.GetAliasList(ctx)
	if aliasErr != nil {
		m.logger.Warn("zalo alias list sync failed", "account_id", accountID, "error", aliasErr)
	}

	if friendErr != nil && groupErr != nil {
		return nil, fmt.Errorf("sync friends (%w) and groups (%w)", friendErr, groupErr)
	}

	now := m.currentTime().Unix()
	out := make([]ThreadInfo, 0, len(friends)+len(groups))
	seenAliasUIDs := make(map[string]struct{}, len(friends))

	m.withImmediateTx(ctx, func(exec sqlExecer) {
		for _, f := range friends {
			if f.UID == "" {
				continue
			}
			upsertContactRecordExec(ctx, exec, accountID, f, true, now)
			effectiveName := f.Name
			if alias := strings.TrimSpace(aliases[f.UID]); alias != "" {
				syncContactAliasExec(ctx, exec, accountID, f.UID, alias, now)
				effectiveName = alias
				seenAliasUIDs[f.UID] = struct{}{}
			}
			upsertConversationDirectoryExec(ctx, exec, accountID, f.UID, defaultThreadUser, effectiveName, f.AvatarURL, now)
			out = append(out, ThreadInfo{
				ThreadID:   f.UID,
				ThreadType: defaultThreadUser,
				Name:       effectiveName,
				AvatarURL:  f.AvatarURL,
			})
		}
		for uid, alias := range aliases {
			trimmed := strings.TrimSpace(alias)
			if uid == "" || trimmed == "" {
				continue
			}
			if _, ok := seenAliasUIDs[uid]; ok {
				continue
			}
			syncContactAliasExec(ctx, exec, accountID, uid, trimmed, now)
		}
		for _, g := range groups {
			if g.GroupID == "" {
				continue
			}
			upsertGroupRecordExec(ctx, exec, accountID, g, now)
			upsertConversationDirectoryExec(ctx, exec, accountID, g.GroupID, defaultThreadGroup, g.Name, g.AvatarURL, now)
			out = append(out, ThreadInfo{
				ThreadID:   g.GroupID,
				ThreadType: defaultThreadGroup,
				Name:       g.Name,
				AvatarURL:  g.AvatarURL,
			})
		}
	})
	m.db.MarkDirty()
	if rt, rErr := m.getRuntime(accountID); rErr == nil && len(friends) > 0 {
		rt.mu.Lock()
		rt.friendsCache = toUserInfoSlice(friends)
		rt.friendsCacheAt = m.currentTime()
		rt.mu.Unlock()
	}
	m.logger.Info("zalo directory synced",
		"account_id", accountID,
		"friends", len(friends),
		"groups", len(groups),
		"aliases", len(aliases),
		"total", len(out),
	)
	return out, nil
}

func (m *Manager) GetAllFriends(ctx context.Context, accountID string) ([]UserInfo, error) {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return nil, err
	}
	now := m.currentTime()
	rt.mu.RLock()
	cli := rt.apiClient
	if cli != nil && len(rt.friendsCache) > 0 && now.Sub(rt.friendsCacheAt) < friendsCacheTTL {
		cached := slices.Clone(rt.friendsCache)
		rt.mu.RUnlock()
		return cached, nil
	}
	rt.mu.RUnlock()
	if cli == nil {
		return nil, ErrAccountNotConnected
	}

	ch := rt.friendsSF.DoChan("friends", func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		recs, fetchErr := cli.GetAllFriends(fetchCtx)
		if fetchErr != nil {
			return nil, fetchErr
		}
		users := toUserInfoSlice(recs)
		if len(recs) > 0 {
			ts := m.currentTime().Unix()
			m.withImmediateTx(fetchCtx, func(exec sqlExecer) {
				for _, r := range recs {
					if r.UID != "" {
						upsertContactRecordExec(fetchCtx, exec, accountID, r, true, ts)
					}
				}
			})
			m.db.MarkDirty()
		}
		rt.mu.Lock()
		rt.friendsCache = slices.Clone(users)
		rt.friendsCacheAt = m.currentTime()
		rt.mu.Unlock()
		return users, nil
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		users, _ := res.Val.([]UserInfo)
		return slices.Clone(users), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *Manager) invalidateFriendsCache(accountID string) {
	if rt, err := m.getRuntime(accountID); err == nil {
		rt.mu.Lock()
		rt.friendsCache = nil
		rt.friendsCacheAt = time.Time{}
		rt.mu.Unlock()
	}
}

func (m *Manager) GetUserInfo(ctx context.Context, accountID string, uids []string) ([]UserInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetUserInfo(ctx, uids)
	if err != nil {
		return nil, err
	}
	if len(recs) > 0 {
		now := m.currentTime().Unix()
		m.withImmediateTx(ctx, func(exec sqlExecer) {
			for _, r := range recs {
				if r.UID != "" {
					upsertContactRecordExec(ctx, exec, accountID, r, r.IsFriend, now)
				}
			}
		})
		m.db.MarkDirty()
	}
	return toUserInfoSlice(recs), nil
}

func (m *Manager) GetMiniProfiles(ctx context.Context, accountID string, uids []string) ([]UserInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetMiniProfiles(ctx, uids)
	if err != nil {
		return nil, err
	}
	if len(recs) > 0 {
		now := m.currentTime().Unix()
		m.withImmediateTx(ctx, func(exec sqlExecer) {
			for _, r := range recs {
				if r.UID != "" {
					upsertContactRecordExec(ctx, exec, accountID, r, r.IsFriend, now)
				}
			}
		})
		m.db.MarkDirty()
	}
	return toUserInfoSlice(recs), nil
}

func (m *Manager) GetExtraFriendInfo(ctx context.Context, accountID string, uids []string) (map[string]map[string]any, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	res, err := cli.GetExtraFriendInfo(ctx, uids)
	if err != nil {
		return nil, err
	}
	if len(res) > 0 {
		now := m.currentTime().Unix()
		m.withImmediateTx(ctx, func(exec sqlExecer) {
			for uid, extra := range res {
				if raw, mErr := json.Marshal(extra); mErr == nil {
					_, _ = exec.ExecContext(ctx, `UPDATE zalo_contacts SET extra_json = ?, updated_at = ? WHERE account_id = ? AND user_id = ?`, string(raw), now, accountID, uid)
				}
			}
		})
		m.db.MarkDirty()
	}
	return res, nil
}

func (m *Manager) GetCloseFriends(ctx context.Context, accountID string) ([]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	ids, err := cli.GetCloseFriends(ctx)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		_, _ = exec.ExecContext(ctx, `UPDATE zalo_contacts SET is_close_friend = 0, updated_at = ? WHERE account_id = ? AND is_close_friend = 1`, now, accountID)
		for _, uid := range ids {
			_, _ = exec.ExecContext(ctx, `
				INSERT INTO zalo_contacts (account_id, user_id, is_friend, is_close_friend, updated_at)
				VALUES (?, ?, 1, 1, ?)
				ON CONFLICT(account_id, user_id) DO UPDATE SET is_close_friend = 1, updated_at = excluded.updated_at
			`, accountID, uid, now)
		}
	})
	m.db.MarkDirty()
	return ids, nil
}

func (m *Manager) GetFriendOnlines(ctx context.Context, accountID string) ([]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	ids, err := cli.GetFriendOnlines(ctx)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		_, _ = exec.ExecContext(ctx, `UPDATE zalo_contacts SET is_online = 0, updated_at = ? WHERE account_id = ? AND is_online = 1`, now, accountID)
		for _, uid := range ids {
			_, _ = exec.ExecContext(ctx, `
				INSERT INTO zalo_contacts (account_id, user_id, is_online, updated_at)
				VALUES (?, ?, 1, ?)
				ON CONFLICT(account_id, user_id) DO UPDATE SET is_online = 1, updated_at = excluded.updated_at
			`, accountID, uid, now)
		}
	})
	m.db.MarkDirty()
	return ids, nil
}

func (m *Manager) LastOnline(ctx context.Context, accountID, uid string) (LastOnlineInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return LastOnlineInfo{}, err
	}
	res, err := cli.LastOnline(ctx, uid)
	if err != nil {
		return LastOnlineInfo{}, err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_contacts (account_id, user_id, is_online, last_online_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(account_id, user_id) DO UPDATE SET
			is_online = excluded.is_online,
			last_online_at = excluded.last_online_at,
			updated_at = excluded.updated_at
	`, accountID, uid, boolToInt(res.IsOnline), res.LastOnlineAt, m.currentTime().Unix())
	m.db.MarkDirty()
	return LastOnlineInfo{
		UID:          res.UID,
		IsOnline:     res.IsOnline,
		LastOnlineAt: res.LastOnlineAt,
		ShowOnline:   res.ShowOnline,
	}, nil
}

func (m *Manager) GetQR(ctx context.Context, accountID string, uids []string) (map[string]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	return cli.GetQR(ctx, uids)
}

func (m *Manager) FindUser(ctx context.Context, accountID, phone string) (UserInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return UserInfo{}, err
	}
	rec, err := cli.FindUser(ctx, phone)
	if err != nil {
		return UserInfo{}, err
	}
	if rec.UID != "" {
		m.upsertContactRecordDB(ctx, accountID, rec, rec.IsFriend, m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return toUserInfo(rec), nil
}

func (m *Manager) FindUserByUsername(ctx context.Context, accountID, username string) (UserInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return UserInfo{}, err
	}
	rec, err := cli.FindUserByUsername(ctx, username)
	if err != nil {
		return UserInfo{}, err
	}
	if rec.UID != "" {
		m.upsertContactRecordDB(ctx, accountID, rec, rec.IsFriend, m.currentTime().Unix())
		m.db.MarkDirty()
	}
	return toUserInfo(rec), nil
}

func (m *Manager) GetMultiUsersByPhones(ctx context.Context, accountID string, phones []string) ([]UserInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetMultiUsersByPhones(ctx, phones)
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

func (m *Manager) SendFriendRequest(ctx context.Context, accountID, uid, message string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.SendFriendRequest(ctx, uid, message); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_friend_requests (account_id, user_id, direction, message, created_at, updated_at)
		VALUES (?, ?, 'sent', ?, ?, ?)
		ON CONFLICT(account_id, user_id, direction) DO UPDATE SET message = excluded.message, updated_at = excluded.updated_at
	`, accountID, uid, message, now, now)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) AcceptFriendRequest(ctx context.Context, accountID, uid string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.AcceptFriendRequest(ctx, uid); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_friend_requests WHERE account_id = ? AND user_id = ?`, accountID, uid)
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_contacts (account_id, user_id, is_friend, updated_at)
		VALUES (?, ?, 1, ?)
		ON CONFLICT(account_id, user_id) DO UPDATE SET is_friend = 1, updated_at = excluded.updated_at
	`, accountID, uid, now)
	m.db.MarkDirty()
	m.invalidateFriendsCache(accountID)
	return nil
}

func (m *Manager) RejectFriendRequest(ctx context.Context, accountID, uid string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.RejectFriendRequest(ctx, uid); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_friend_requests WHERE account_id = ? AND user_id = ? AND direction IN ('received', 'recommendation')`, accountID, uid)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) UndoFriendRequest(ctx context.Context, accountID, uid string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UndoFriendRequest(ctx, uid); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_friend_requests WHERE account_id = ? AND user_id = ? AND direction = 'sent'`, accountID, uid)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetSentFriendRequest(ctx context.Context, accountID string) ([]FriendRequestInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetSentFriendRequest(ctx)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	out := make([]FriendRequestInfo, 0, len(recs))
	seen := make(map[string]int, len(recs))
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		_, _ = exec.ExecContext(ctx, `DELETE FROM zalo_friend_requests WHERE account_id = ? AND direction = 'sent'`, accountID)
		for _, r := range recs {
			if r.UID == "" {
				continue
			}
			info := toFriendRequestInfo(r)
			if idx, dup := seen[r.UID]; dup {
				out[idx] = info
			} else {
				seen[r.UID] = len(out)
				out = append(out, info)
			}
			created := r.CreatedAt
			if created == 0 {
				created = now
			}
			_, _ = exec.ExecContext(ctx, `
				INSERT INTO zalo_friend_requests (account_id, user_id, direction, display_name, avatar_url, message, source, is_seen, created_at, updated_at)
				VALUES (?, ?, 'sent', ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(account_id, user_id, direction) DO UPDATE SET
					display_name = excluded.display_name,
					avatar_url = excluded.avatar_url,
					message = excluded.message,
					source = excluded.source,
					is_seen = excluded.is_seen,
					updated_at = excluded.updated_at
			`, accountID, r.UID, r.DisplayName, r.AvatarURL, r.Message, r.Source, boolToInt(r.IsSeen), created, now)
		}
	})
	m.db.MarkDirty()
	return out, nil
}

func (m *Manager) GetFriendRecommendations(ctx context.Context, accountID string) ([]FriendRequestInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetFriendRecommendations(ctx)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	out := make([]FriendRequestInfo, 0, len(recs))
	seen := make(map[string]int, len(recs))
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		_, _ = exec.ExecContext(ctx, `DELETE FROM zalo_friend_requests WHERE account_id = ? AND direction IN ('received', 'recommendation')`, accountID)
		for _, r := range recs {
			if r.UID == "" {
				continue
			}
			dir := "recommendation"
			if r.Type == 2 {
				dir = friendReqDirReceived
			}
			info := toFriendRequestInfo(r)
			key := dir + ":" + r.UID
			if idx, dup := seen[key]; dup {
				out[idx] = info
			} else {
				seen[key] = len(out)
				out = append(out, info)
			}
			created := r.CreatedAt
			if created == 0 {
				created = now
			}
			_, _ = exec.ExecContext(ctx, `
				INSERT INTO zalo_friend_requests (account_id, user_id, direction, display_name, avatar_url, message, source, is_seen, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(account_id, user_id, direction) DO UPDATE SET
					display_name = excluded.display_name,
					avatar_url = excluded.avatar_url,
					message = excluded.message,
					source = excluded.source,
					is_seen = excluded.is_seen,
					updated_at = excluded.updated_at
			`, accountID, r.UID, dir, r.DisplayName, r.AvatarURL, r.Message, r.Source, boolToInt(r.IsSeen), created, now)
		}
	})
	m.db.MarkDirty()
	return out, nil
}

func (m *Manager) GetFriendRequestStatus(ctx context.Context, accountID, uid string) (FriendRequestStatus, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return FriendRequestStatus{}, err
	}
	st, err := cli.GetFriendRequestStatus(ctx, uid)
	if err != nil {
		return FriendRequestStatus{}, err
	}
	return FriendRequestStatus{
		UID:           st.UID,
		IsFriend:      st.IsFriend,
		IsRequested:   st.IsRequested,
		IsReceiving:   st.IsReceiving,
		IsBlocked:     st.IsBlocked,
		IsFeedBlocked: st.IsFeedBlocked,
	}, nil
}

func (m *Manager) RemoveFriend(ctx context.Context, accountID, uid string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.RemoveFriend(ctx, uid); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_contacts SET is_friend = 0, updated_at = ? WHERE account_id = ? AND user_id = ?`, m.currentTime().Unix(), accountID, uid)
	m.db.MarkDirty()
	m.invalidateFriendsCache(accountID)
	return nil
}

func (m *Manager) GetAliasList(ctx context.Context, accountID string) (map[string]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	aliases, err := cli.GetAliasList(ctx)
	if err != nil {
		return nil, err
	}
	if len(aliases) > 0 {
		now := m.currentTime().Unix()
		m.withImmediateTx(ctx, func(exec sqlExecer) {
			for uid, alias := range aliases {
				syncContactAliasExec(ctx, exec, accountID, uid, alias, now)
			}
		})
		m.db.MarkDirty()
	}
	return aliases, nil
}

func (m *Manager) ChangeFriendAlias(ctx context.Context, accountID, uid, alias string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.ChangeFriendAlias(ctx, uid, alias); err != nil {
		return err
	}
	m.syncContactAlias(ctx, accountID, uid, alias, m.currentTime().Unix())
	m.invalidateFriendsCache(accountID)
	return nil
}

func (m *Manager) RemoveFriendAlias(ctx context.Context, accountID, uid string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.RemoveFriendAlias(ctx, uid); err != nil {
		return err
	}
	m.syncContactAlias(ctx, accountID, uid, "", m.currentTime().Unix())
	m.invalidateFriendsCache(accountID)
	return nil
}

func (m *Manager) BlockUser(ctx context.Context, accountID, uid string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.BlockUser(ctx, uid); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_contacts (account_id, user_id, is_blocked, updated_at)
		VALUES (?, ?, 1, ?)
		ON CONFLICT(account_id, user_id) DO UPDATE SET is_blocked = 1, updated_at = excluded.updated_at
	`, accountID, uid, m.currentTime().Unix())
	m.db.MarkDirty()
	return nil
}

func (m *Manager) UnblockUser(ctx context.Context, accountID, uid string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UnblockUser(ctx, uid); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE zalo_contacts SET is_blocked = 0, updated_at = ? WHERE account_id = ? AND user_id = ?`, m.currentTime().Unix(), accountID, uid)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetBlockedFriends(ctx context.Context, accountID string) ([]UserInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetBlockedFriends(ctx)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		for _, r := range recs {
			if r.UID == "" {
				continue
			}
			upsertContactRecordExec(ctx, exec, accountID, r, r.IsFriend, now)
			_, _ = exec.ExecContext(ctx, `UPDATE zalo_contacts SET is_blocked = 1, updated_at = ? WHERE account_id = ? AND user_id = ?`, now, accountID, r.UID)
		}
	})
	if len(recs) > 0 {
		m.db.MarkDirty()
	}
	return toUserInfoSlice(recs), nil
}

func (m *Manager) GetProfileExtra(ctx context.Context, accountID, userID string) (map[string]any, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	return cli.GetProfileExtra(ctx, userID)
}

func (m *Manager) BlockViewFeed(ctx context.Context, accountID, uid string, block bool) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.BlockViewFeed(ctx, uid, block); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_contacts (account_id, user_id, is_feed_blocked, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(account_id, user_id) DO UPDATE SET is_feed_blocked = excluded.is_feed_blocked, updated_at = excluded.updated_at
	`, accountID, uid, boolToInt(block), m.currentTime().Unix())
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetRelatedFriendGroup(ctx context.Context, accountID, uid string) ([]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	return cli.GetRelatedFriendGroup(ctx, uid)
}

func (m *Manager) GetFriendBoardList(ctx context.Context, accountID, uid string) ([]BoardItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetFriendBoardList(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := toBoardItems(recs)
	m.persistBoardItemsDB(ctx, accountID, uid, out)
	return out, nil
}

func (m *Manager) SendReport(ctx context.Context, accountID, targetID, targetType string, reason int, content string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.SendReport(ctx, targetID, targetType, reason, content)
}

func (m *Manager) upsertContactRecordDB(ctx context.Context, accountID string, r api.FriendRecord, forceFriend bool, now int64) {
	upsertContactRecordExec(ctx, m.db.SQL(), accountID, r, forceFriend, now)
}

func (m *Manager) syncContactAlias(ctx context.Context, accountID, uid, alias string, now int64) {
	if strings.TrimSpace(accountID) == "" || strings.TrimSpace(uid) == "" {
		return
	}
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		syncContactAliasExec(ctx, exec, accountID, uid, alias, now)
	})
	m.db.MarkDirty()
}

func syncContactAliasExec(ctx context.Context, exec sqlExecer, accountID, uid, alias string, now int64) {
	accountID = strings.TrimSpace(accountID)
	uid = strings.TrimSpace(uid)
	if accountID == "" || uid == "" {
		return
	}
	trimmed := strings.TrimSpace(alias)
	_, _ = exec.ExecContext(ctx, `
		INSERT INTO zalo_contacts (account_id, user_id, alias, display_name, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(account_id, user_id) DO UPDATE SET
			alias = excluded.alias,
			display_name = CASE
				WHEN excluded.alias != '' THEN excluded.alias
				WHEN zalo_contacts.zalo_name != '' THEN zalo_contacts.zalo_name
				ELSE zalo_contacts.display_name
			END,
			updated_at = excluded.updated_at
	`, accountID, uid, trimmed, trimmed, now)
	_, _ = exec.ExecContext(ctx, `
		UPDATE zalo_conversations
		SET display_name = COALESCE(
				NULLIF(?, ''),
				(SELECT NULLIF(zalo_name, '') FROM zalo_contacts WHERE account_id = ? AND user_id = ?),
				zalo_conversations.display_name
			),
			updated_at = ?
		WHERE account_id = ? AND thread_id = ? AND thread_type = 'user'
	`, trimmed, accountID, uid, now, accountID, uid)
	_, _ = exec.ExecContext(ctx, `
		UPDATE thread_policies
		SET display_name = COALESCE(
				NULLIF(?, ''),
				(SELECT NULLIF(zalo_name, '') FROM zalo_contacts WHERE account_id = ? AND user_id = ?),
				thread_policies.display_name
			),
			updated_at = ?
		WHERE account_id = ? AND thread_id = ? AND thread_type = 'user'
	`, trimmed, accountID, uid, now, accountID, uid)
}

func sanitizeThreadDisplayName(threadID, name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == strings.TrimSpace(threadID) {
		return ""
	}
	return trimmed
}

func isPlaceholderGroupName(groupID, name string) bool {
	trimmed := strings.TrimSpace(name)
	gid := strings.TrimSpace(groupID)
	return trimmed == "" || trimmed == gid || trimmed == "Group "+gid
}

func (rt *accountRuntime) isRecentlyUnresolved(id string, now time.Time) bool {
	rt.unresolvedMu.Lock()
	defer rt.unresolvedMu.Unlock()
	if len(rt.unresolvedAt) == 0 {
		return false
	}
	ts, ok := rt.unresolvedAt[id]
	if !ok {
		return false
	}
	if now.Sub(ts) >= unresolvedThreadTTL {
		delete(rt.unresolvedAt, id)
		return false
	}
	return true
}

func (rt *accountRuntime) markUnresolved(ids []string, now time.Time) {
	if len(ids) == 0 {
		return
	}
	rt.unresolvedMu.Lock()
	defer rt.unresolvedMu.Unlock()
	if rt.unresolvedAt == nil {
		rt.unresolvedAt = make(map[string]time.Time, len(ids))
	}
	if len(rt.unresolvedAt) > maxUnresolvedCache {
		for k, ts := range rt.unresolvedAt {
			if now.Sub(ts) >= unresolvedThreadTTL {
				delete(rt.unresolvedAt, k)
			}
		}
		if len(rt.unresolvedAt) > maxUnresolvedCache {
			clear(rt.unresolvedAt)
		}
	}
	for _, id := range ids {
		if id != "" {
			rt.unresolvedAt[id] = now
		}
	}
}

func (rt *accountRuntime) clearUnresolved(ids ...string) {
	rt.unresolvedMu.Lock()
	defer rt.unresolvedMu.Unlock()
	if len(rt.unresolvedAt) == 0 {
		return
	}
	if len(ids) == 0 {
		clear(rt.unresolvedAt)
		return
	}
	for _, id := range ids {
		delete(rt.unresolvedAt, id)
	}
}

// ClearUnresolvedCache clears the negative hydration cache for accountID so the next sync retries all unnamed IDs.
func (m *Manager) ClearUnresolvedCache(accountID string) {
	if rt, err := m.getRuntime(accountID); err == nil {
		rt.clearUnresolved()
	}
}

// HydrateUnnamedThreads resolves missing thread names/avatars and misclassified thread types
// across thread_policies and zalo_conversations, first via local SQLite tables (zero network calls)
// and then via Anti-Ban-paced GetUserInfo -> GetMiniProfiles -> GetGroupInfo batches.
// Returns the total number of rows/threads newly hydrated.
func (m *Manager) HydrateUnnamedThreads(ctx context.Context, accountID string, maxThreads int) int {
	accountID = strings.TrimSpace(accountID)
	if m.db == nil || accountID == "" || ctx.Err() != nil {
		return 0
	}
	if maxThreads <= 0 {
		maxThreads = 100
	}

	healedLocal := m.healUnnamedThreadsLocalDB(ctx, accountID)

	rt, err := m.getRuntime(accountID)
	if err != nil {
		return healedLocal
	}
	rt.mu.RLock()
	hasClient := rt.apiClient != nil
	rt.mu.RUnlock()
	if !hasClient || ctx.Err() != nil {
		return healedLocal
	}

	userIDs, groupIDs := m.loadUnnamedThreadsForHydration(ctx, accountID, rt, maxThreads)
	if len(userIDs) == 0 && len(groupIDs) == 0 {
		return healedLocal
	}

	resolved := make(map[string]struct{}, len(userIDs)+len(groupIDs))
	if len(userIDs) > 0 && ctx.Err() == nil {
		if users, uErr := m.GetUserInfo(ctx, accountID, userIDs); uErr == nil {
			for _, u := range users {
				if sanitizeThreadDisplayName(u.UID, u.Name) != "" || sanitizeThreadDisplayName(u.UID, u.ZaloName) != "" {
					resolved[u.UID] = struct{}{}
				}
			}
		} else {
			m.logger.Debug("hydrate unnamed users via GetUserInfo skipped", "account_id", accountID, "count", len(userIDs), "error", uErr)
		}

		remainingUsers := make([]string, 0, len(userIDs))
		for _, uid := range userIDs {
			if _, ok := resolved[uid]; !ok {
				remainingUsers = append(remainingUsers, uid)
			}
		}
		if len(remainingUsers) > 0 && ctx.Err() == nil {
			if minis, mErr := m.GetMiniProfiles(ctx, accountID, remainingUsers); mErr == nil {
				for _, u := range minis {
					if sanitizeThreadDisplayName(u.UID, u.Name) != "" || sanitizeThreadDisplayName(u.UID, u.ZaloName) != "" {
						resolved[u.UID] = struct{}{}
					}
				}
			} else {
				m.logger.Debug("hydrate unnamed users via GetMiniProfiles skipped", "account_id", accountID, "count", len(remainingUsers), "error", mErr)
			}
		}

		// Any still-unresolved numeric user IDs may be groups misclassified as 'user' by pin/unread endpoints.
		groupSeen := make(map[string]struct{}, len(groupIDs))
		for _, gid := range groupIDs {
			groupSeen[gid] = struct{}{}
		}
		const maxMisclassifiedGroupProbe = 40
		probed := 0
		for _, uid := range remainingUsers {
			if probed >= maxMisclassifiedGroupProbe {
				break
			}
			if _, ok := resolved[uid]; ok {
				continue
			}
			if !isAllASCIIFormulaDigits(uid) {
				continue
			}
			if _, dup := groupSeen[uid]; !dup {
				groupSeen[uid] = struct{}{}
				groupIDs = append(groupIDs, uid)
				probed++
			}
		}
	}

	if len(groupIDs) > 0 && ctx.Err() == nil {
		if groups, gErr := m.GetGroupInfo(ctx, accountID, groupIDs); gErr == nil {
			for _, g := range groups {
				if !isPlaceholderGroupName(g.GroupID, g.Name) {
					resolved[g.GroupID] = struct{}{}
				}
			}
		} else {
			m.logger.Debug("hydrate unnamed groups via GetGroupInfo skipped", "account_id", accountID, "count", len(groupIDs), "error", gErr)
		}
	}

	now := m.currentTime()
	if len(resolved) > 0 {
		resolvedIDs := make([]string, 0, len(resolved))
		for id := range resolved {
			resolvedIDs = append(resolvedIDs, id)
		}
		rt.clearUnresolved(resolvedIDs...)
		// Re-run local propagation so thread_policies & zalo_conversations stay fully synchronized.
		_ = m.healUnnamedThreadsLocalDB(ctx, accountID)
	}
	if ctx.Err() == nil {
		unresolved := make([]string, 0)
		for _, uid := range userIDs {
			if _, ok := resolved[uid]; !ok {
				unresolved = append(unresolved, uid)
			}
		}
		for _, gid := range groupIDs {
			if _, ok := resolved[gid]; !ok {
				unresolved = append(unresolved, gid)
			}
		}
		rt.markUnresolved(unresolved, now)
	}

	if total := healedLocal + len(resolved); total > 0 {
		m.logger.Info("hydrated unnamed Zalo threads",
			"account_id", accountID,
			"local_healed", healedLocal,
			"remote_resolved", len(resolved),
		)
		return total
	}
	return 0
}

func (m *Manager) healUnnamedThreadsLocalDB(ctx context.Context, accountID string) int {
	now := m.currentTime().Unix()
	var total int64
	runExec := func(exec sqlExecer, q string, args ...any) {
		res, err := exec.ExecContext(ctx, q, args...)
		if err == nil && res != nil {
			if n, rErr := res.RowsAffected(); rErr == nil && n > 0 {
				total += n
			}
		}
	}
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		// 1. Heal conversations & policies from zalo_groups (also corrects misclassified thread_type).
		runExec(exec, `
			UPDATE zalo_conversations
			SET thread_type = 'group',
				display_name = COALESCE(
					NULLIF(NULLIF(NULLIF(TRIM((SELECT zg.name FROM zalo_groups zg WHERE zg.account_id = zalo_conversations.account_id AND zg.group_id = zalo_conversations.thread_id)), ''), thread_id), 'Group ' || thread_id),
					display_name
				),
				avatar_url = CASE
					WHEN avatar_url = '' THEN COALESCE((SELECT zg.avatar_url FROM zalo_groups zg WHERE zg.account_id = zalo_conversations.account_id AND zg.group_id = zalo_conversations.thread_id), '')
					ELSE avatar_url
				END,
				updated_at = ?
			WHERE account_id = ?
			  AND EXISTS (SELECT 1 FROM zalo_groups zg WHERE zg.account_id = zalo_conversations.account_id AND zg.group_id = zalo_conversations.thread_id)
			  AND (
				thread_type != 'group'
				OR display_name = '' OR display_name = thread_id OR display_name = ('Group ' || thread_id)
				OR (avatar_url = '' AND EXISTS (SELECT 1 FROM zalo_groups zg WHERE zg.account_id = zalo_conversations.account_id AND zg.group_id = zalo_conversations.thread_id AND zg.avatar_url != ''))
			  )
		`, now, accountID)

		runExec(exec, `
			UPDATE thread_policies
			SET thread_type = 'group',
				display_name = COALESCE(
					NULLIF(NULLIF(NULLIF(TRIM((SELECT zg.name FROM zalo_groups zg WHERE zg.account_id = thread_policies.account_id AND zg.group_id = thread_policies.thread_id)), ''), thread_id), 'Group ' || thread_id),
					display_name
				),
				avatar_url = CASE
					WHEN avatar_url = '' THEN COALESCE((SELECT zg.avatar_url FROM zalo_groups zg WHERE zg.account_id = thread_policies.account_id AND zg.group_id = thread_policies.thread_id), '')
					ELSE avatar_url
				END,
				updated_at = ?
			WHERE account_id = ?
			  AND EXISTS (SELECT 1 FROM zalo_groups zg WHERE zg.account_id = thread_policies.account_id AND zg.group_id = thread_policies.thread_id)
			  AND (
				thread_type != 'group'
				OR display_name = '' OR display_name = thread_id OR display_name = ('Group ' || thread_id)
				OR (avatar_url = '' AND EXISTS (SELECT 1 FROM zalo_groups zg WHERE zg.account_id = thread_policies.account_id AND zg.group_id = thread_policies.thread_id AND zg.avatar_url != ''))
			  )
		`, now, accountID)

		// 2. Heal conversations & policies from zalo_contacts.
		runExec(exec, `
			UPDATE zalo_conversations
			SET display_name = COALESCE(
					(SELECT COALESCE(NULLIF(NULLIF(TRIM(zc.alias), ''), zalo_conversations.thread_id), NULLIF(NULLIF(TRIM(zc.display_name), ''), zalo_conversations.thread_id), NULLIF(NULLIF(TRIM(zc.zalo_name), ''), zalo_conversations.thread_id))
					 FROM zalo_contacts zc WHERE zc.account_id = zalo_conversations.account_id AND zc.user_id = zalo_conversations.thread_id),
					display_name
				),
				avatar_url = CASE
					WHEN avatar_url = '' THEN COALESCE((SELECT zc.avatar_url FROM zalo_contacts zc WHERE zc.account_id = zalo_conversations.account_id AND zc.user_id = zalo_conversations.thread_id), '')
					ELSE avatar_url
				END,
				updated_at = ?
			WHERE account_id = ? AND thread_type = 'user'
			  AND (display_name = '' OR display_name = thread_id OR avatar_url = '')
			  AND EXISTS (
				SELECT 1 FROM zalo_contacts zc
				WHERE zc.account_id = zalo_conversations.account_id AND zc.user_id = zalo_conversations.thread_id
				  AND (
					(NULLIF(NULLIF(TRIM(zc.alias), ''), zalo_conversations.thread_id) IS NOT NULL
					 OR NULLIF(NULLIF(TRIM(zc.display_name), ''), zalo_conversations.thread_id) IS NOT NULL
					 OR NULLIF(NULLIF(TRIM(zc.zalo_name), ''), zalo_conversations.thread_id) IS NOT NULL)
					OR (zalo_conversations.avatar_url = '' AND zc.avatar_url != '')
				  )
			  )
		`, now, accountID)

		runExec(exec, `
			UPDATE thread_policies
			SET display_name = COALESCE(
					(SELECT COALESCE(NULLIF(NULLIF(TRIM(zc.alias), ''), thread_policies.thread_id), NULLIF(NULLIF(TRIM(zc.display_name), ''), thread_policies.thread_id), NULLIF(NULLIF(TRIM(zc.zalo_name), ''), thread_policies.thread_id))
					 FROM zalo_contacts zc WHERE zc.account_id = thread_policies.account_id AND zc.user_id = thread_policies.thread_id),
					display_name
				),
				avatar_url = CASE
					WHEN avatar_url = '' THEN COALESCE((SELECT zc.avatar_url FROM zalo_contacts zc WHERE zc.account_id = thread_policies.account_id AND zc.user_id = thread_policies.thread_id), '')
					ELSE avatar_url
				END,
				updated_at = ?
			WHERE account_id = ? AND thread_type = 'user'
			  AND (display_name = '' OR display_name = thread_id OR avatar_url = '')
			  AND EXISTS (
				SELECT 1 FROM zalo_contacts zc
				WHERE zc.account_id = thread_policies.account_id AND zc.user_id = thread_policies.thread_id
				  AND (
					(NULLIF(NULLIF(TRIM(zc.alias), ''), thread_policies.thread_id) IS NOT NULL
					 OR NULLIF(NULLIF(TRIM(zc.display_name), ''), thread_policies.thread_id) IS NOT NULL
					 OR NULLIF(NULLIF(TRIM(zc.zalo_name), ''), thread_policies.thread_id) IS NOT NULL)
					OR (thread_policies.avatar_url = '' AND zc.avatar_url != '')
				  )
			  )
		`, now, accountID)

		// 3. Cross-fill missing names/avatars between zalo_conversations and thread_policies.
		runExec(exec, `
			UPDATE thread_policies
			SET display_name = CASE
					WHEN display_name = '' OR display_name = thread_id THEN COALESCE(
						NULLIF(NULLIF(TRIM((SELECT zconv.display_name FROM zalo_conversations zconv WHERE zconv.account_id = thread_policies.account_id AND zconv.thread_id = thread_policies.thread_id)), ''), thread_id),
						''
					)
					ELSE display_name
				END,
				avatar_url = CASE
					WHEN avatar_url = '' THEN COALESCE((SELECT zconv.avatar_url FROM zalo_conversations zconv WHERE zconv.account_id = thread_policies.account_id AND zconv.thread_id = thread_policies.thread_id), '')
					ELSE avatar_url
				END,
				updated_at = ?
			WHERE account_id = ?
			  AND EXISTS (
				SELECT 1 FROM zalo_conversations zconv
				WHERE zconv.account_id = thread_policies.account_id AND zconv.thread_id = thread_policies.thread_id
				  AND (
					((thread_policies.display_name = '' OR thread_policies.display_name = thread_policies.thread_id) AND TRIM(zconv.display_name) != '' AND TRIM(zconv.display_name) != thread_policies.thread_id)
					OR (thread_policies.avatar_url = '' AND zconv.avatar_url != '')
				  )
			  )
		`, now, accountID)

		// 4. Backfill 1-1 display_name from latest non-self inbound message sender_name.
		runExec(exec, `
			UPDATE zalo_conversations
			SET display_name = COALESCE((
					SELECT TRIM(m.sender_name) FROM messages m
					WHERE m.account_id = zalo_conversations.account_id
					  AND m.thread_id = zalo_conversations.thread_id
					  AND m.sender_uid = zalo_conversations.thread_id
					  AND m.is_self = 0
					  AND TRIM(m.sender_name) != ''
					  AND TRIM(m.sender_name) != zalo_conversations.thread_id
					ORDER BY m.sent_at DESC LIMIT 1
				), display_name),
				updated_at = ?
			WHERE account_id = ? AND thread_type = 'user'
			  AND (display_name = '' OR display_name = thread_id)
			  AND EXISTS (
				SELECT 1 FROM messages m
				WHERE m.account_id = zalo_conversations.account_id
				  AND m.thread_id = zalo_conversations.thread_id
				  AND m.sender_uid = zalo_conversations.thread_id
				  AND m.is_self = 0
				  AND TRIM(m.sender_name) != ''
				  AND TRIM(m.sender_name) != zalo_conversations.thread_id
			  )
		`, now, accountID)

		runExec(exec, `
			UPDATE thread_policies
			SET display_name = COALESCE((
					SELECT TRIM(m.sender_name) FROM messages m
					WHERE m.account_id = thread_policies.account_id
					  AND m.thread_id = thread_policies.thread_id
					  AND m.sender_uid = thread_policies.thread_id
					  AND m.is_self = 0
					  AND TRIM(m.sender_name) != ''
					  AND TRIM(m.sender_name) != thread_policies.thread_id
					ORDER BY m.sent_at DESC LIMIT 1
				), display_name),
				updated_at = ?
			WHERE account_id = ? AND thread_type = 'user'
			  AND (display_name = '' OR display_name = thread_id)
			  AND EXISTS (
				SELECT 1 FROM messages m
				WHERE m.account_id = thread_policies.account_id
				  AND m.thread_id = thread_policies.thread_id
				  AND m.sender_uid = thread_policies.thread_id
				  AND m.is_self = 0
				  AND TRIM(m.sender_name) != ''
				  AND TRIM(m.sender_name) != thread_policies.thread_id
			  )
		`, now, accountID)
	})
	if total > 0 {
		m.db.MarkDirty()
	}
	return int(total)
}

func (m *Manager) loadUnnamedThreadsForHydration(ctx context.Context, accountID string, rt *accountRuntime, maxThreads int) (userIDs, groupIDs []string) {
	rows, err := m.db.SQL().QueryContext(ctx, `
		SELECT thread_id, thread_type FROM (
			SELECT tp.thread_id, tp.thread_type, 0 AS prio, tp.updated_at AS sort_ts
			FROM thread_policies tp
			LEFT JOIN zalo_groups zg ON zg.account_id = tp.account_id AND zg.group_id = tp.thread_id
			LEFT JOIN zalo_conversations zconv ON zconv.account_id = tp.account_id AND zconv.thread_id = tp.thread_id
			LEFT JOIN zalo_contacts zc ON zc.account_id = tp.account_id AND zc.user_id = tp.thread_id AND zg.group_id IS NULL AND tp.thread_type = 'user'
			WHERE tp.account_id = ?
			  AND COALESCE(zconv.is_my_cloud, 0) = 0
			  AND COALESCE(
				NULLIF(NULLIF(NULLIF(TRIM(zg.name), ''), tp.thread_id), 'Group ' || tp.thread_id),
				NULLIF(NULLIF(TRIM(zc.alias), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(zc.display_name), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(zc.zalo_name), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(zconv.display_name), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(tp.display_name), ''), tp.thread_id),
				''
			  ) = ''
			UNION ALL
			SELECT zc.thread_id, zc.thread_type, 1 AS prio, MAX(zc.last_msg_at, zc.updated_at) AS sort_ts
			FROM zalo_conversations zc
			LEFT JOIN zalo_groups zg ON zg.account_id = zc.account_id AND zg.group_id = zc.thread_id
			LEFT JOIN zalo_contacts zct ON zct.account_id = zc.account_id AND zct.user_id = zc.thread_id AND zg.group_id IS NULL AND zc.thread_type = 'user'
			LEFT JOIN thread_policies tp ON tp.account_id = zc.account_id AND tp.thread_id = zc.thread_id
			WHERE zc.account_id = ?
			  AND zc.is_hidden = 0
			  AND zc.is_my_cloud = 0
			  AND COALESCE(
				NULLIF(NULLIF(NULLIF(TRIM(zg.name), ''), zc.thread_id), 'Group ' || zc.thread_id),
				NULLIF(NULLIF(TRIM(zct.alias), ''), zc.thread_id),
				NULLIF(NULLIF(TRIM(zct.display_name), ''), zc.thread_id),
				NULLIF(NULLIF(TRIM(zct.zalo_name), ''), zc.thread_id),
				NULLIF(NULLIF(TRIM(zc.display_name), ''), zc.thread_id),
				NULLIF(NULLIF(TRIM(tp.display_name), ''), zc.thread_id),
				''
			  ) = ''
		)
		ORDER BY prio ASC, sort_ts DESC
		LIMIT ?
	`, accountID, accountID, maxThreads*2)
	if err != nil {
		return nil, nil
	}
	defer func() { _ = rows.Close() }()

	now := m.currentTime()
	seen := make(map[string]struct{}, maxThreads)
	for rows.Next() {
		var tid, tt string
		if rows.Scan(&tid, &tt) != nil {
			continue
		}
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		if _, dup := seen[tid]; dup {
			continue
		}
		if rt.isRecentlyUnresolved(tid, now) {
			continue
		}
		seen[tid] = struct{}{}
		if normalizeThreadType(tt) == defaultThreadGroup {
			groupIDs = append(groupIDs, tid)
		} else {
			userIDs = append(userIDs, tid)
		}
		if len(userIDs)+len(groupIDs) >= maxThreads {
			break
		}
	}
	return userIDs, groupIDs
}

func upsertContactRecordExec(ctx context.Context, exec sqlExecer, accountID string, r api.FriendRecord, forceFriend bool, now int64) {
	isFriend := r.IsFriend || forceFriend
	zaloName := sanitizeThreadDisplayName(r.UID, r.ZaloName)
	displayName := sanitizeThreadDisplayName(r.UID, r.Name)
	insertZaloName := zaloName
	if insertZaloName == "" && displayName != "" {
		insertZaloName = displayName
	}
	_, _ = exec.ExecContext(ctx, `
		INSERT INTO zalo_contacts (
			account_id, user_id, zalo_name, display_name, username, phone_number,
			avatar_url, cover_url, gender, dob, bio_status, is_friend, global_id, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, user_id) DO UPDATE SET
			zalo_name = CASE
				WHEN ? != '' THEN ?
				WHEN zalo_contacts.zalo_name != '' AND zalo_contacts.zalo_name != zalo_contacts.user_id THEN zalo_contacts.zalo_name
				WHEN zalo_contacts.alias = '' AND excluded.display_name != '' AND excluded.display_name != excluded.user_id THEN excluded.display_name
				ELSE zalo_contacts.zalo_name
			END,
			display_name = CASE
				WHEN zalo_contacts.alias != '' THEN zalo_contacts.alias
				WHEN excluded.display_name != '' AND excluded.display_name != excluded.user_id THEN excluded.display_name
				WHEN zalo_contacts.display_name = zalo_contacts.user_id THEN ''
				ELSE zalo_contacts.display_name
			END,
			username = CASE WHEN excluded.username != '' THEN excluded.username ELSE zalo_contacts.username END,
			phone_number = CASE WHEN excluded.phone_number != '' THEN excluded.phone_number ELSE zalo_contacts.phone_number END,
			avatar_url = CASE WHEN excluded.avatar_url != '' THEN excluded.avatar_url ELSE zalo_contacts.avatar_url END,
			cover_url = CASE WHEN excluded.cover_url != '' THEN excluded.cover_url ELSE zalo_contacts.cover_url END,
			gender = CASE WHEN excluded.gender != 0 THEN excluded.gender ELSE zalo_contacts.gender END,
			dob = CASE WHEN excluded.dob != '' THEN excluded.dob ELSE zalo_contacts.dob END,
			bio_status = CASE WHEN excluded.bio_status != '' THEN excluded.bio_status ELSE zalo_contacts.bio_status END,
			is_friend = MAX(zalo_contacts.is_friend, excluded.is_friend),
			global_id = CASE WHEN excluded.global_id != '' THEN excluded.global_id ELSE zalo_contacts.global_id END,
			updated_at = excluded.updated_at
	`, accountID, r.UID, insertZaloName, displayName, r.Username, r.Phone, r.AvatarURL, r.CoverURL, r.Gender, r.DOB, r.BioStatus, boolToInt(isFriend), r.GlobalID, now, zaloName, zaloName)

	bestName := displayName
	if bestName == "" {
		bestName = insertZaloName
	}
	if bestName != "" || r.AvatarURL != "" {
		_, _ = exec.ExecContext(ctx, `
			UPDATE zalo_conversations
			SET display_name = CASE
					WHEN (display_name = '' OR display_name = thread_id) AND ? != '' THEN ?
					ELSE display_name
				END,
				avatar_url = CASE WHEN avatar_url = '' AND ? != '' THEN ? ELSE avatar_url END,
				updated_at = ?
			WHERE account_id = ? AND thread_id = ? AND thread_type = 'user'
		`, bestName, bestName, r.AvatarURL, r.AvatarURL, now, accountID, r.UID)
		_, _ = exec.ExecContext(ctx, `
			UPDATE thread_policies
			SET display_name = CASE
					WHEN (display_name = '' OR display_name = thread_id) AND ? != '' THEN ?
					ELSE display_name
				END,
				avatar_url = CASE WHEN avatar_url = '' AND ? != '' THEN ? ELSE avatar_url END,
				updated_at = ?
			WHERE account_id = ? AND thread_id = ? AND thread_type = 'user'
		`, bestName, bestName, r.AvatarURL, r.AvatarURL, now, accountID, r.UID)
	}
}

func (m *Manager) upsertConversationDirectoryDB(ctx context.Context, accountID, threadID, threadType, displayName, avatarURL string, now int64) {
	upsertConversationDirectoryExec(ctx, m.db.SQL(), accountID, threadID, threadType, displayName, avatarURL, now)
}

func upsertConversationDirectoryExec(ctx context.Context, exec sqlExecer, accountID, threadID, threadType, displayName, avatarURL string, now int64) {
	if accountID == "" || threadID == "" {
		return
	}
	cleanName := sanitizeThreadDisplayName(threadID, displayName)
	_, _ = exec.ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, avatar_url, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET
			thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE zalo_conversations.thread_type END,
			display_name = CASE
				WHEN excluded.display_name != '' AND excluded.display_name != excluded.thread_id THEN excluded.display_name
				WHEN zalo_conversations.display_name = zalo_conversations.thread_id THEN ''
				ELSE zalo_conversations.display_name
			END,
			avatar_url = CASE WHEN excluded.avatar_url != '' THEN excluded.avatar_url ELSE zalo_conversations.avatar_url END,
			updated_at = excluded.updated_at
	`, accountID, threadID, normalizeThreadType(threadType), cleanName, avatarURL, now)
}

func toUserInfo(r api.FriendRecord) UserInfo {
	return UserInfo{
		UID:          r.UID,
		Name:         r.Name,
		ZaloName:     r.ZaloName,
		Username:     r.Username,
		AvatarURL:    r.AvatarURL,
		CoverURL:     r.CoverURL,
		Phone:        r.Phone,
		Gender:       r.Gender,
		DOB:          r.DOB,
		BioStatus:    r.BioStatus,
		GlobalID:     r.GlobalID,
		IsFriend:     r.IsFriend,
		LastActionAt: r.LastActionAt,
	}
}

func toUserInfoSlice(recs []api.FriendRecord) []UserInfo {
	out := make([]UserInfo, len(recs))
	for i, r := range recs {
		out[i] = toUserInfo(r)
	}
	return out
}

func toFriendRequestInfo(r api.FriendRequestItem) FriendRequestInfo {
	return FriendRequestInfo{
		UID:         r.UID,
		DisplayName: r.DisplayName,
		AvatarURL:   r.AvatarURL,
		Message:     r.Message,
		Source:      r.Source,
		Type:        r.Type,
		IsSeen:      r.IsSeen,
		CreatedAt:   r.CreatedAt,
	}
}
