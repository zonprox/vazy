package zalo

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strings"
	"time"

	"vazy/internal/storage"
	"vazy/internal/zalo/api"
)

func (m *Manager) GetPinConversations(ctx context.Context, accountID string) ([]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	ids, err := cli.GetPinConversations(ctx)
	if err != nil {
		return nil, err
	}
	m.syncPinnedConversationsDB(ctx, accountID, ids)
	return ids, nil
}

func (m *Manager) SetPinnedConversations(ctx context.Context, accountID string, threadIDs []string, pinned bool) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.SetPinnedConversations(ctx, threadIDs, pinned); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	pinInt := boolToInt(pinned)
	if len(threadIDs) > 0 {
		m.withImmediateTx(ctx, func(exec sqlExecer) {
			for i, tid := range threadIDs {
				if strings.TrimSpace(tid) == "" {
					continue
				}
				_, _ = exec.ExecContext(ctx, `
					INSERT INTO zalo_conversations (account_id, thread_id, thread_type, is_pinned, pin_order, updated_at)
					VALUES (?, ?, 'user', ?, ?, ?)
					ON CONFLICT(account_id, thread_id) DO UPDATE SET
						is_pinned = excluded.is_pinned,
						pin_order = excluded.pin_order,
						updated_at = excluded.updated_at
				`, accountID, tid, pinInt, i+1, now)
			}
		})
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetMute(ctx context.Context, accountID string) ([]MuteInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetMute(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MuteInfo, len(recs))
	for i, r := range recs {
		out[i] = MuteInfo{ThreadID: r.ThreadID, ThreadType: r.ThreadType, MuteUntil: r.MuteUntil}
	}
	if len(recs) > 0 {
		now := m.currentTime().Unix()
		m.withImmediateTx(ctx, func(exec sqlExecer) {
			for _, r := range recs {
				if r.ThreadID == "" {
					continue
				}
				_, _ = exec.ExecContext(ctx, `
					INSERT INTO zalo_conversations (account_id, thread_id, thread_type, mute_until, updated_at)
					VALUES (?, ?, ?, ?, ?)
					ON CONFLICT(account_id, thread_id) DO UPDATE SET
						thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE zalo_conversations.thread_type END,
						mute_until = excluded.mute_until,
						updated_at = excluded.updated_at
				`, accountID, r.ThreadID, normalizeThreadType(r.ThreadType), r.MuteUntil, now)
			}
		})
		m.db.MarkDirty()
	}
	return out, nil
}

func (m *Manager) SetMute(ctx context.Context, accountID, threadID, threadType string, durationSec int64, action int) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.SetMute(ctx, threadID, threadType, durationSec, action); err != nil {
		return err
	}
	now := m.currentTime()
	var muteUntil int64
	switch {
	case action == 3 || durationSec == 0:
		muteUntil = 0
	case durationSec < 0:
		muteUntil = -1
	default:
		muteUntil = now.Unix() + durationSec
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, mute_until, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET
			mute_until = excluded.mute_until,
			updated_at = excluded.updated_at
	`, accountID, threadID, normalizeThreadType(threadType), muteUntil, now.Unix())
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetUnreadMark(ctx context.Context, accountID string) ([]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	entries, err := cli.GetUnreadMarkTyped(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	now := m.currentTime().Unix()
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		_, _ = exec.ExecContext(ctx, `UPDATE zalo_conversations SET unread_marked = 0, updated_at = ? WHERE account_id = ? AND unread_marked = 1`, now, accountID)
		for _, entry := range entries {
			if entry.ThreadID == "" {
				continue
			}
			ids = append(ids, entry.ThreadID)
			_, _ = exec.ExecContext(ctx, `
				INSERT INTO zalo_conversations (account_id, thread_id, thread_type, unread_marked, updated_at)
				VALUES (?, ?, ?, 1, ?)
				ON CONFLICT(account_id, thread_id) DO UPDATE SET
					thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE zalo_conversations.thread_type END,
					unread_marked = 1,
					updated_at = excluded.updated_at
			`, accountID, entry.ThreadID, normalizeThreadType(entry.ThreadType), now)
		}
	})
	m.db.MarkDirty()
	return ids, nil
}

func (m *Manager) AddUnreadMark(ctx context.Context, accountID, threadID, threadType string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.AddUnreadMark(ctx, threadID, threadType); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, unread_marked, updated_at)
		VALUES (?, ?, ?, 1, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET unread_marked = 1, updated_at = excluded.updated_at
	`, accountID, threadID, normalizeThreadType(threadType), m.currentTime().Unix())
	m.db.MarkDirty()
	return nil
}

func (m *Manager) RemoveUnreadMark(ctx context.Context, accountID, threadID, threadType string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.RemoveUnreadMark(ctx, threadID, threadType); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		UPDATE zalo_conversations SET unread_marked = 0, updated_at = ? WHERE account_id = ? AND thread_id = ?
	`, m.currentTime().Unix(), accountID, threadID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetArchivedChatList(ctx context.Context, accountID string) ([]ArchivedConversation, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetArchivedChatList(ctx)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	out := make([]ArchivedConversation, len(recs))
	for i, r := range recs {
		out[i] = ArchivedConversation{ThreadID: r.ThreadID, ThreadType: r.ThreadType}
	}
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		_, _ = exec.ExecContext(ctx, `
			UPDATE zalo_conversations
			SET is_archived = 0,
				priority_bucket = CASE WHEN priority_bucket = 'other' THEN '' ELSE priority_bucket END,
				updated_at = ?
			WHERE account_id = ? AND is_archived = 1
		`, now, accountID)
		for _, r := range recs {
			if r.ThreadID == "" {
				continue
			}
			_, _ = exec.ExecContext(ctx, `
				INSERT INTO zalo_conversations (account_id, thread_id, thread_type, is_archived, priority_bucket, updated_at)
				VALUES (?, ?, ?, 1, 'other', ?)
				ON CONFLICT(account_id, thread_id) DO UPDATE SET
					thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE zalo_conversations.thread_type END,
					is_archived = 1,
					priority_bucket = 'other',
					updated_at = excluded.updated_at
			`, accountID, r.ThreadID, normalizeThreadType(r.ThreadType), now)
		}
	})
	m.db.MarkDirty()
	return out, nil
}

func (m *Manager) UpdateArchivedChatList(ctx context.Context, accountID, threadID, threadType string, archive bool) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UpdateArchivedChatList(ctx, threadID, threadType, archive); err != nil {
		return err
	}
	bucket := "priority"
	if archive {
		bucket = "other"
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, is_archived, priority_bucket, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET
			is_archived = excluded.is_archived,
			priority_bucket = excluded.priority_bucket,
			updated_at = excluded.updated_at
	`, accountID, threadID, normalizeThreadType(threadType), boolToInt(archive), bucket, m.currentTime().Unix())
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetHiddenConversations(ctx context.Context, accountID string) ([]HiddenConversation, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetHiddenConversations(ctx)
	if err != nil {
		return nil, err
	}
	now := m.currentTime().Unix()
	out := make([]HiddenConversation, len(recs))
	for i, r := range recs {
		out[i] = HiddenConversation{ThreadID: r.ThreadID, ThreadType: r.ThreadType}
	}
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		_, _ = exec.ExecContext(ctx, `UPDATE zalo_conversations SET is_hidden = 0, updated_at = ? WHERE account_id = ? AND is_hidden = 1`, now, accountID)
		for _, r := range recs {
			if r.ThreadID == "" {
				continue
			}
			_, _ = exec.ExecContext(ctx, `
				INSERT INTO zalo_conversations (account_id, thread_id, thread_type, is_hidden, updated_at)
				VALUES (?, ?, ?, 1, ?)
				ON CONFLICT(account_id, thread_id) DO UPDATE SET
					thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE zalo_conversations.thread_type END,
					is_hidden = 1,
					updated_at = excluded.updated_at
			`, accountID, r.ThreadID, normalizeThreadType(r.ThreadType), now)
		}
	})
	m.db.MarkDirty()
	return out, nil
}

// SetHiddenConversations hides or unhides threads. The PIN is NEVER persisted anywhere.
func (m *Manager) SetHiddenConversations(ctx context.Context, accountID string, threads []HiddenConversation, hidden bool, pin string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	resolved := make([]api.HiddenConversation, 0, len(threads))
	for _, t := range threads {
		tid := strings.TrimSpace(t.ThreadID)
		if tid == "" {
			continue
		}
		tt := strings.TrimSpace(t.ThreadType)
		if tt == "" {
			tt = m.resolveConversationThreadType(ctx, accountID, tid)
		}
		resolved = append(resolved, api.HiddenConversation{
			ThreadID:   tid,
			ThreadType: normalizeThreadType(tt),
		})
	}
	if err := cli.SetHiddenConversations(ctx, resolved, hidden, pin); err != nil {
		return err
	}
	now := m.currentTime().Unix()
	hidInt := boolToInt(hidden)
	if len(resolved) > 0 {
		m.withImmediateTx(ctx, func(exec sqlExecer) {
			for _, t := range resolved {
				_, _ = exec.ExecContext(ctx, `
					INSERT INTO zalo_conversations (account_id, thread_id, thread_type, is_hidden, updated_at)
					VALUES (?, ?, ?, ?, ?)
					ON CONFLICT(account_id, thread_id) DO UPDATE SET
						thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE zalo_conversations.thread_type END,
						is_hidden = excluded.is_hidden,
						updated_at = excluded.updated_at
				`, accountID, t.ThreadID, t.ThreadType, hidInt, now)
			}
		})
	}
	m.db.MarkDirty()
	return nil
}

func (m *Manager) resolveConversationThreadType(ctx context.Context, accountID, threadID string) string {
	var tt string
	if err := m.db.SQL().QueryRowContext(ctx, `
		SELECT thread_type FROM zalo_conversations WHERE account_id = ? AND thread_id = ? LIMIT 1
	`, accountID, threadID).Scan(&tt); err == nil && strings.TrimSpace(tt) != "" {
		return normalizeThreadType(tt)
	}
	var isGroup int
	if err := m.db.SQL().QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM zalo_groups WHERE account_id = ? AND group_id = ?)
	`, accountID, threadID).Scan(&isGroup); err == nil && isGroup == 1 {
		return defaultThreadGroup
	}
	return defaultThreadUser
}

// UpdateHiddenConversPin updates the hidden conversation PIN on Zalo without persisting either PIN.
func (m *Manager) UpdateHiddenConversPin(ctx context.Context, accountID, oldPin, newPin string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UpdateHiddenConversPin(ctx, oldPin, newPin)
}

func (m *Manager) ResetHiddenConversPin(ctx context.Context, accountID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.ResetHiddenConversPin(ctx)
}

func (m *Manager) GetAutoDeleteChat(ctx context.Context, accountID string) ([]AutoDeleteSetting, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetAutoDeleteChat(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AutoDeleteSetting, len(recs))
	for i, r := range recs {
		out[i] = AutoDeleteSetting{ThreadID: r.ThreadID, ThreadType: r.ThreadType, TTLMs: r.TTLMs}
	}
	if len(recs) > 0 {
		now := m.currentTime().Unix()
		m.withImmediateTx(ctx, func(exec sqlExecer) {
			for _, r := range recs {
				if r.ThreadID == "" {
					continue
				}
				_, _ = exec.ExecContext(ctx, `
					INSERT INTO zalo_conversations (account_id, thread_id, thread_type, auto_delete_ttl_ms, updated_at)
					VALUES (?, ?, ?, ?, ?)
					ON CONFLICT(account_id, thread_id) DO UPDATE SET
						thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE zalo_conversations.thread_type END,
						auto_delete_ttl_ms = excluded.auto_delete_ttl_ms,
						updated_at = excluded.updated_at
				`, accountID, r.ThreadID, normalizeThreadType(r.ThreadType), r.TTLMs, now)
			}
		})
		m.db.MarkDirty()
	}
	return out, nil
}

func (m *Manager) UpdateAutoDeleteChat(ctx context.Context, accountID, threadID, threadType string, ttlMs int64) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UpdateAutoDeleteChat(ctx, threadID, threadType, ttlMs); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, auto_delete_ttl_ms, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET auto_delete_ttl_ms = excluded.auto_delete_ttl_ms, updated_at = excluded.updated_at
	`, accountID, threadID, normalizeThreadType(threadType), ttlMs, m.currentTime().Unix())
	m.db.MarkDirty()
	return nil
}

func (m *Manager) DeleteChat(ctx context.Context, accountID, threadID, threadType, lastMsgID, lastCliMsgID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.DeleteChat(ctx, threadID, threadType, lastMsgID, lastCliMsgID); err != nil {
		return err
	}
	_, _ = m.db.SQL().ExecContext(ctx, `UPDATE messages SET is_deleted_local = 1 WHERE account_id = ? AND thread_id = ?`, accountID, threadID)
	if err := storage.DeleteInboxMessageFTSByThread(ctx, m.db.SQL(), accountID, threadID); err != nil && m.logger != nil {
		m.logger.Warn("delete chat inbox_message_fts failed", "account_id", accountID, "thread_id", threadID, "error", err)
	}
	_, _ = m.db.SQL().ExecContext(ctx, `DELETE FROM zalo_conversations WHERE account_id = ? AND thread_id = ? AND is_my_cloud = 0`, accountID, threadID)
	m.db.MarkDirty()
	return nil
}

func (m *Manager) GetLabels(ctx context.Context, accountID string) ([]LabelInfo, error) {
	st, err := m.GetLabelState(ctx, accountID)
	if err != nil {
		return nil, err
	}
	return st.Labels, nil
}

func (m *Manager) GetLabelState(ctx context.Context, accountID string) (LabelState, error) {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return LabelState{}, err
	}
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return LabelState{}, err
	}

	ch := rt.labelsSF.DoChan("labels", func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		st, fetchErr := cli.GetLabelState(fetchCtx)
		if fetchErr != nil {
			return nil, fetchErr
		}
		out := make([]LabelInfo, len(st.Labels))
		for i, l := range st.Labels {
			out[i] = LabelInfo{
				ID:            l.ID,
				Text:          l.Text,
				TextKey:       l.TextKey,
				Color:         l.Color,
				Emoji:         l.Emoji,
				Offset:        l.Offset,
				Conversations: slices.Clone(l.Conversations),
			}
		}
		state := LabelState{Labels: out, Version: st.Version}
		m.persistLabelStateDB(fetchCtx, accountID, state)
		return state, nil
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			return LabelState{}, res.Err
		}
		state, _ := res.Val.(LabelState)
		cloned := LabelState{
			Version: state.Version,
			Labels:  make([]LabelInfo, len(state.Labels)),
		}
		for i, l := range state.Labels {
			l.Conversations = slices.Clone(l.Conversations)
			cloned.Labels[i] = l
		}
		return cloned, nil
	case <-ctx.Done():
		return LabelState{}, ctx.Err()
	}
}

func (m *Manager) UpdateLabels(ctx context.Context, accountID string, labels []LabelInfo) error {
	return m.UpdateLabelState(ctx, accountID, LabelState{Labels: labels})
}

func (m *Manager) UpdateLabelState(ctx context.Context, accountID string, state LabelState) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	recs := make([]api.LabelRecord, len(state.Labels))
	for i, l := range state.Labels {
		recs[i] = api.LabelRecord{
			ID:            l.ID,
			Text:          l.Text,
			TextKey:       l.TextKey,
			Color:         l.Color,
			Emoji:         l.Emoji,
			Offset:        l.Offset,
			Conversations: l.Conversations,
		}
	}
	if err := cli.UpdateLabelState(ctx, api.LabelState{Labels: recs, Version: state.Version}); err != nil {
		return err
	}
	m.persistLabelStateDB(ctx, accountID, state)
	return nil
}

func normalizePinThreadRef(raw string) (threadID, hintType string) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) >= 7 && (trimmed[0] == 'u' || trimmed[0] == 'g') && isAllASCIIFormulaDigits(trimmed[1:]) {
		if trimmed[0] == 'g' {
			return trimmed[1:], defaultThreadGroup
		}
		return trimmed[1:], defaultThreadUser
	}
	return trimmed, ""
}

func isAllASCIIFormulaDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (m *Manager) loadGroupIDSet(ctx context.Context, accountID string) map[string]struct{} {
	groupSet := make(map[string]struct{})
	rows, err := m.db.SQL().QueryContext(ctx, `SELECT group_id FROM zalo_groups WHERE account_id = ?`, accountID)
	if err != nil {
		return groupSet
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var gid string
		if rows.Scan(&gid) == nil && gid != "" {
			groupSet[gid] = struct{}{}
		}
	}
	return groupSet
}

func (m *Manager) syncPinnedConversationsDB(ctx context.Context, accountID string, pinnedIDs []string) {
	now := m.currentTime().Unix()
	groupSet := m.loadGroupIDSet(ctx, accountID)
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		_, _ = exec.ExecContext(ctx, `UPDATE zalo_conversations SET is_pinned = 0, pin_order = 0, updated_at = ? WHERE account_id = ? AND is_my_cloud = 0`, now, accountID)
		for i, rawID := range pinnedIDs {
			tid, tt := normalizePinThreadRef(rawID)
			if tid == "" {
				continue
			}
			if tt == "" {
				if _, isGroup := groupSet[tid]; isGroup {
					tt = defaultThreadGroup
				} else {
					tt = defaultThreadUser
				}
			}
			_, _ = exec.ExecContext(ctx, `
				INSERT INTO zalo_conversations (account_id, thread_id, thread_type, is_pinned, pin_order, updated_at)
				VALUES (?, ?, ?, 1, ?, ?)
				ON CONFLICT(account_id, thread_id) DO UPDATE SET
					thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE zalo_conversations.thread_type END,
					is_pinned = 1,
					pin_order = excluded.pin_order,
					updated_at = excluded.updated_at
			`, accountID, tid, tt, i+1, now)
		}
	})
	m.db.MarkDirty()
}

func (m *Manager) persistLabelStateDB(ctx context.Context, accountID string, state LabelState) {
	now := m.currentTime().Unix()
	m.withImmediateTx(ctx, func(exec sqlExecer) {
		_, _ = exec.ExecContext(ctx, `DELETE FROM zalo_labels WHERE account_id = ?`, accountID)
		for _, l := range state.Labels {
			convsJSON, err := json.Marshal(l.Conversations)
			if err != nil || l.Conversations == nil {
				convsJSON = []byte("[]")
			}
			_, _ = exec.ExecContext(ctx, `
				INSERT INTO zalo_labels (account_id, label_id, text, text_key, color, emoji, offset, conversations_json, version, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, accountID, l.ID, l.Text, l.TextKey, l.Color, l.Emoji, l.Offset, string(convsJSON), state.Version, now)
		}
	})
	m.db.MarkDirty()
}

// SyncConversationStates refreshes pinned, archived/other, hidden, mute, unread-mark,
// auto-delete, and label states from Zalo best-effort without failing the overall sync.
func (m *Manager) SyncConversationStates(ctx context.Context, accountID string) {
	if ctx.Err() != nil {
		return
	}
	if _, err := m.GetPinConversations(ctx, accountID); err != nil {
		m.logger.Debug("sync conversation pins skipped", "account_id", accountID, "error", err)
	}
	if ctx.Err() != nil {
		return
	}
	if _, err := m.GetArchivedChatList(ctx, accountID); err != nil {
		m.logger.Debug("sync archived/other chats skipped", "account_id", accountID, "error", err)
	}
	if ctx.Err() != nil {
		return
	}
	if _, err := m.GetHiddenConversations(ctx, accountID); err != nil {
		m.logger.Debug("sync hidden chats skipped", "account_id", accountID, "error", err)
	}
	if ctx.Err() != nil {
		return
	}
	if _, err := m.GetMute(ctx, accountID); err != nil {
		m.logger.Debug("sync muted chats skipped", "account_id", accountID, "error", err)
	}
	if ctx.Err() != nil {
		return
	}
	if _, err := m.GetUnreadMark(ctx, accountID); err != nil {
		m.logger.Debug("sync unread marks skipped", "account_id", accountID, "error", err)
	}
	if ctx.Err() != nil {
		return
	}
	if _, err := m.GetAutoDeleteChat(ctx, accountID); err != nil {
		m.logger.Debug("sync auto-delete settings skipped", "account_id", accountID, "error", err)
	}
	if ctx.Err() != nil {
		return
	}
	if _, err := m.GetLabelState(ctx, accountID); err != nil {
		m.logger.Debug("sync labels skipped", "account_id", accountID, "error", err)
	}
}

func normalizeThreadType(tt string) string {
	if tt == defaultThreadGroup {
		return defaultThreadGroup
	}
	return defaultThreadUser
}
