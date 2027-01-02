package zalo

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vazy/internal/zalo/api"
	"vazy/internal/zalo/wire"
	"vazy/internal/zalo/ws"
)

const syncModeHistory = "history"

func toAPIQuote(q *QuoteSpec) *api.QuoteSpec {
	if q == nil {
		return nil
	}
	return &api.QuoteSpec{
		MsgID:     q.MsgID,
		CliMsgID:  q.CliMsgID,
		OwnerUID:  q.OwnerUID,
		MsgType:   q.MsgType,
		Timestamp: q.Timestamp,
		Text:      q.Text,
		Attach:    q.Attach,
		TTL:       q.TTL,
	}
}

func (m *Manager) resolveQuoteSpec(ctx context.Context, accountID, threadID, quoteMsgID string) *api.QuoteSpec {
	qid := strings.TrimSpace(quoteMsgID)
	if qid == "" || m.db == nil {
		return nil
	}
	var (
		zaloMsgID, cliMsgID, senderUID, msgType, contentText string
		sentAt, ttlMs                                        int64
	)
	err := m.db.SQL().QueryRowContext(ctx, `
		SELECT zalo_msg_id, cli_msg_id, sender_uid, msg_type, content_text, sent_at, ttl_ms
		FROM messages
		WHERE account_id = ? AND thread_id = ? AND (zalo_msg_id = ? OR cli_msg_id = ?)
		ORDER BY sent_at DESC
		LIMIT 1
	`, accountID, threadID, qid, qid).Scan(
		&zaloMsgID, &cliMsgID, &senderUID, &msgType, &contentText, &sentAt, &ttlMs,
	)
	if err != nil {
		return nil
	}
	zaloMsgID = strings.TrimSpace(zaloMsgID)
	cliMsgID = strings.TrimSpace(cliMsgID)
	if cliMsgID == "" {
		cliMsgID = zaloMsgID
	}
	senderUID = strings.TrimSpace(senderUID)
	if senderUID == "self" || senderUID == "0" {
		if rt, rErr := m.getRuntime(accountID); rErr == nil {
			rt.mu.RLock()
			senderUID = rt.zaloUID
			rt.mu.RUnlock()
		}
	}
	if zaloMsgID == "" || cliMsgID == "" || senderUID == "" || sentAt <= 0 {
		return nil
	}
	if IsEncryptedMsgType(msgType) || IsEncryptedE2EEPayload(contentText) {
		contentText = ""
	}
	return &api.QuoteSpec{
		MsgID:     zaloMsgID,
		CliMsgID:  cliMsgID,
		OwnerUID:  senderUID,
		MsgType:   api.ClientMessageType(msgType),
		Timestamp: sentAt,
		Text:      contentText,
		TTL:       ttlMs,
	}
}

func (m *Manager) SendText(ctx context.Context, accountID string, req SendTextRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	quote := toAPIQuote(req.Quote)
	if quote == nil && strings.TrimSpace(req.QuoteMsgID) != "" {
		quote = m.resolveQuoteSpec(ctx, accountID, req.ThreadID, req.QuoteMsgID)
	}
	id, err := cli.SendText(ctx, api.SendMessageInput{
		ThreadID:    req.ThreadID,
		ThreadType:  req.ThreadType,
		Text:        req.Text,
		ClientMsgID: req.ClientMsgID,
		QuoteMsgID:  req.QuoteMsgID,
		Quote:       quote,
		Mentions:    toAPIMentions(req.Mentions),
		Urgency:     req.Urgency,
	})
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) SendMessage(ctx context.Context, accountID string, req SendMessageRequest) (SendMessageResult, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return SendMessageResult{}, err
	}
	styles := make([]api.TextStyleSpec, len(req.Styles))
	for i, s := range req.Styles {
		styles[i] = api.TextStyleSpec{
			Start:      s.Start,
			Len:        s.Len,
			Style:      api.TextStyleName(s.Style),
			IndentSize: s.IndentSize,
		}
	}
	quote := toAPIQuote(req.Quote)
	if quote == nil && strings.TrimSpace(req.QuoteMsgID) != "" {
		quote = m.resolveQuoteSpec(ctx, accountID, req.ThreadID, req.QuoteMsgID)
	}
	atts := make([]api.AttachmentInput, len(req.Attachments))
	for i, a := range req.Attachments {
		atts[i] = api.AttachmentInput{
			FileName: a.FileName,
			Data:     a.Data,
			FileURL:  a.FileURL,
			FileID:   a.FileID,
			FileType: a.FileType,
			FileSize: a.FileSize,
			Width:    a.Width,
			Height:   a.Height,
		}
	}

	res, err := cli.SendMessage(ctx, api.SendMessageInput{
		ThreadID:    req.ThreadID,
		ThreadType:  req.ThreadType,
		Text:        req.Text,
		Styles:      styles,
		QuoteMsgID:  req.QuoteMsgID,
		Quote:       quote,
		Mentions:    toAPIMentions(req.Mentions),
		Urgency:     req.Urgency,
		TTL:         req.TTL,
		Attachments: atts,
	})
	if err != nil {
		return SendMessageResult{}, err
	}
	m.recordOwnSendEcho(accountID, res.MsgID)
	outAtts := make([]AttachmentResult, len(res.Attachments))
	for i, a := range res.Attachments {
		m.recordOwnSendEcho(accountID, a.MsgID)
		outAtts[i] = toAttachmentResult(a.Upload)
	}
	return SendMessageResult{
		MsgID:       res.MsgID,
		Attachments: outAtts,
	}, nil
}

func (m *Manager) ForwardMessage(ctx context.Context, accountID string, req ForwardMessageRequest) ([]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	ids, err := cli.ForwardMessage(ctx, api.ForwardMessageInput{
		ThreadIDs:  req.ThreadIDs,
		ThreadType: req.ThreadType,
		Message:    req.Message,
		MsgType:    req.MsgType,
		MsgInfo:    req.MsgInfo,
		Reference:  req.Reference,
		FwLvl:      req.FwLvl,
		TTL:        req.TTL,
	})
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		m.recordOwnSendEcho(accountID, id)
	}
	return ids, nil
}

func (m *Manager) SendSeen(ctx context.Context, accountID, threadID, threadType, msgID string) error {
	if m.ChatStealthPolicy().BlockSeen {
		m.markConversationReadDB(ctx, accountID, threadID)
		return nil
	}
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.SendSeen(ctx, threadID, threadType, msgID); err != nil {
		return err
	}
	m.markConversationReadDB(ctx, accountID, threadID)
	if msgID != "" {
		m.updateMessageDeliveryDB(ctx, accountID, msgID, deliveryStatusSeen, "", m.currentTime().UnixMilli())
	}
	return nil
}

func (m *Manager) SendSeenBatch(ctx context.Context, accountID, threadID, threadType string, items []ReceiptMessage) error {
	if m.ChatStealthPolicy().BlockSeen {
		m.markConversationReadDB(ctx, accountID, threadID)
		return nil
	}
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.SendSeenBatch(ctx, threadID, threadType, toAPIReceipts(items)); err != nil {
		return err
	}
	m.markConversationReadDB(ctx, accountID, threadID)
	for _, it := range items {
		if it.GlobalMsgID != "" {
			m.updateMessageDeliveryDB(ctx, accountID, it.GlobalMsgID, deliveryStatusSeen, "", it.Timestamp)
		}
	}
	return nil
}

func (m *Manager) SendDelivered(ctx context.Context, accountID, threadID, threadType, msgID string) error {
	if m.ChatStealthPolicy().BlockDelivered {
		return nil
	}
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.SendDelivered(ctx, threadID, threadType, msgID); err != nil {
		return err
	}
	if msgID != "" {
		m.updateMessageDeliveryDB(ctx, accountID, msgID, deliveryStatusDel, "", m.currentTime().UnixMilli())
	}
	return nil
}

func (m *Manager) SendDeliveredBatch(ctx context.Context, accountID, threadID, threadType string, items []ReceiptMessage, seen bool) error {
	stealth := m.ChatStealthPolicy()
	if stealth.BlockDelivered {
		if seen && stealth.BlockSeen {
			m.markConversationReadDB(ctx, accountID, threadID)
		}
		return nil
	}
	if seen && stealth.BlockSeen {
		seen = false
		m.markConversationReadDB(ctx, accountID, threadID)
	}
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.SendDeliveredBatch(ctx, threadID, threadType, toAPIReceipts(items), seen); err != nil {
		return err
	}
	status := deliveryStatusDel
	if seen {
		status = deliveryStatusSeen
		m.markConversationReadDB(ctx, accountID, threadID)
	}
	for _, it := range items {
		if it.GlobalMsgID != "" {
			m.updateMessageDeliveryDB(ctx, accountID, it.GlobalMsgID, status, "", it.Timestamp)
		}
	}
	return nil
}

// SendTyping emits a typing indicator throttled to at most 1 call per 4s per (account_id, thread_id).
func (m *Manager) SendTyping(ctx context.Context, accountID, threadID, threadType string) error {
	if m.ChatStealthPolicy().BlockTyping {
		return nil
	}
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	key := accountID + "|" + strings.TrimSpace(threadID)
	now := m.currentTime()

	m.typingMu.Lock()
	if prev, ok := m.lastTypingAt[key]; ok && now.Sub(prev) < typingThrottleTTL {
		m.typingMu.Unlock()
		return nil
	}
	if len(m.lastTypingAt) > maxTypingCacheSize {
		cutoff := now.Add(-typingThrottleTTL * 2)
		for k, ts := range m.lastTypingAt {
			if ts.Before(cutoff) {
				delete(m.lastTypingAt, k)
			}
		}
	}
	m.lastTypingAt[key] = now
	m.typingMu.Unlock()

	if err := cli.SendTyping(ctx, threadID, threadType); err != nil {
		m.typingMu.Lock()
		if cur, ok := m.lastTypingAt[key]; ok && cur.Equal(now) {
			delete(m.lastTypingAt, key)
		}
		m.typingMu.Unlock()
		return err
	}
	return nil
}

func (m *Manager) AddReaction(ctx context.Context, accountID, threadID, threadType, msgID, icon string) error {
	_, err := m.AddReactionWithOptions(ctx, accountID, AddReactionRequest{
		ThreadID:   threadID,
		ThreadType: threadType,
		MsgID:      msgID,
		CliMsgID:   msgID,
		Icon:       icon,
	})
	return err
}

func (m *Manager) AddReactionWithOptions(ctx context.Context, accountID string, req AddReactionRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.AddReactionWithOptions(ctx, api.AddReactionInput{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		MsgID:      req.MsgID,
		CliMsgID:   req.CliMsgID,
		Icon:       req.Icon,
		RMsg:       req.RMsg,
	})
	if err != nil {
		return "", err
	}
	if rt, rtErr := m.getRuntime(accountID); rtErr == nil {
		rt.mu.RLock()
		selfUID := rt.zaloUID
		rt.mu.RUnlock()
		spec := api.LookupReaction(req.Icon)
		m.applyMessageReactionDB(ctx, accountID, req.MsgID, req.CliMsgID, selfUID, spec.Icon, spec.RType, m.currentTime().UnixMilli())
	}
	return id, nil
}

func (m *Manager) getSelfUID(accountID string) string {
	rt, err := m.getRuntime(accountID)
	if err != nil || rt == nil {
		return ""
	}
	rt.mu.RLock()
	uid := rt.zaloUID
	rt.mu.RUnlock()
	return uid
}

func (m *Manager) UndoMessage(ctx context.Context, accountID, threadID, threadType, msgID, cliMsgID string) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if err := cli.UndoMessage(ctx, threadID, threadType, msgID, cliMsgID); err != nil {
		return err
	}
	selfUID := m.getSelfUID(accountID)
	nowMs := m.currentTime().UTC().UnixMilli()
	affectedIDs, _ := m.markMessageRecalledDB(ctx, accountID, selfUID, msgID, cliMsgID, "", selfUID, nowMs)
	m.triggerEmergencyRescue(ctx, accountID, affectedIDs)
	return nil
}

func (m *Manager) DeleteMessage(ctx context.Context, accountID string, req DeleteMessageRequest) error {
	return m.DeleteMessagesBatch(ctx, accountID, DeleteMessagesBatchRequest{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		OnlyMe:     req.OnlyMe,
		Items: []DeleteMessageItem{{
			MsgID:    req.MsgID,
			CliMsgID: req.CliMsgID,
			OwnerUID: req.OwnerUID,
		}},
	})
}

const maxDeleteMessagesPerZaloCall = 25

// DeleteMessagesBatch deletes one or more messages in a single thread using Zalo's native
// msgs[] payload (chunked safely at 25 messages per call) and persists local delete/recall state.
func (m *Manager) DeleteMessagesBatch(ctx context.Context, accountID string, req DeleteMessagesBatchRequest) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	if len(req.Items) == 0 {
		return nil
	}

	sess := cli.Session()
	isMyDocuments := sess.Send2MeID != "" && strings.TrimSpace(req.ThreadID) == strings.TrimSpace(sess.Send2MeID)
	effectiveOnlyMe := req.OnlyMe || isMyDocuments
	selfUID := m.getSelfUID(accountID)
	if selfUID == "" {
		selfUID = strings.TrimSpace(sess.UID)
	}

	for start := 0; start < len(req.Items); start += maxDeleteMessagesPerZaloCall {
		end := min(start+maxDeleteMessagesPerZaloCall, len(req.Items))
		chunk := req.Items[start:end]
		apiItems := make([]api.DeleteMessageItem, len(chunk))
		for i, item := range chunk {
			apiItems[i] = api.DeleteMessageItem{
				MsgID:    item.MsgID,
				CliMsgID: item.CliMsgID,
				OwnerUID: item.OwnerUID,
			}
		}
		if err := cli.DeleteMessagesBatch(ctx, api.DeleteMessagesBatchInput{
			ThreadID:   req.ThreadID,
			ThreadType: req.ThreadType,
			Items:      apiItems,
			OnlyMe:     effectiveOnlyMe,
		}); err != nil {
			return err
		}

		nowMs := m.currentTime().UTC().UnixMilli()
		for _, item := range chunk {
			if effectiveOnlyMe {
				m.markMessageDeletedLocalDB(ctx, accountID, item.MsgID, item.CliMsgID)
			} else {
				affectedIDs, _ := m.markMessageRecalledDB(ctx, accountID, selfUID, item.MsgID, item.CliMsgID, "", selfUID, nowMs)
				m.triggerEmergencyRescue(ctx, accountID, affectedIDs)
			}
		}
	}
	return nil
}

func (m *Manager) RequestOldMessages(ctx context.Context, accountID, threadID, threadType, lastMsgID string) error {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return err
	}
	rt.mu.RLock()
	cli := rt.apiClient
	selfUID := rt.zaloUID
	rt.mu.RUnlock()
	if cli == nil {
		return ErrAccountNotConnected
	}
	raw, err := cli.RequestOldMessages(ctx, threadID, threadType, lastMsgID)
	if err != nil {
		if errors.Is(err, api.ErrWSNotConnected) || errors.Is(err, ws.ErrNotConnected) {
			return fmt.Errorf("%w: %w", ErrAccountNotConnected, err)
		}
		return err
	}
	if len(raw) > 0 {
		if content, uErr := wire.UnmarshalWSContent(raw); uErr == nil {
			if content.HasMessages() {
				m.emitMessageBatchesCount(ctx, accountID, selfUID, content, true)
			}
			if content.HasControlActivity() {
				m.applyHistoricalControlContent(ctx, accountID, selfUID, content, threadType == defaultThreadGroup)
			}
		}
	}
	return nil
}

// SyncOldMessages runs a full historical synchronization pass for one account:
// 1. Directory & conversation state sync (friends, groups, aliases v2, pins, archived/other, hidden, mute, unread, labels).
// 2. Paginated WS old-message pulls (cmd 510 user + cmd 511 group, subCmd 1).
// 3. WS old-reaction pulls (cmd 610 user + cmd 611 group, subCmd 1).
// 4. Cloud history pulls for My Cloud and the most active recent threads.
func (m *Manager) SyncOldMessages(ctx context.Context, accountID string) (SyncOldMessagesResult, error) {
	rt, err := m.getRuntime(accountID)
	if err != nil {
		return SyncOldMessagesResult{}, err
	}
	rt.mu.RLock()
	cli := rt.apiClient
	selfUID := rt.zaloUID
	send2MeID := ""
	if rt.session != nil {
		send2MeID = strings.TrimSpace(rt.session.Send2MeID)
	}
	rt.mu.RUnlock()
	if cli == nil {
		return SyncOldMessagesResult{}, ErrAccountNotConnected
	}

	var res SyncOldMessagesResult

	if threads, syncErr := m.SyncFriendsAndGroups(ctx, accountID); syncErr == nil {
		res.ThreadsSynced = len(threads)
	} else if ctx.Err() != nil {
		return res, ctx.Err()
	} else {
		m.logger.Warn("sync old messages: directory sync partial failure", "account_id", accountID, "error", syncErr)
	}

	m.SyncConversationStates(ctx, accountID)

	// Paginate WS old messages (cmd 510 user, cmd 511 group).
	const (
		maxOldMsgPages = 5
		oldMsgTimeout  = 6 * time.Second
	)
	for _, threadType := range []string{defaultThreadUser, defaultThreadGroup} {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		lastID := ""
		for range maxOldMsgPages {
			pageCtx, cancel := context.WithTimeout(ctx, oldMsgTimeout)
			raw, reqErr := cli.RequestOldMessages(pageCtx, "", threadType, lastID)
			cancel()
			if reqErr != nil {
				if errors.Is(reqErr, api.ErrWSNotConnected) || errors.Is(reqErr, ws.ErrNotConnected) {
					break
				}
				m.logger.Debug("sync old messages: WS page ended", "account_id", accountID, "thread_type", threadType, "error", reqErr)
				break
			}
			if len(raw) == 0 {
				break
			}
			content, uErr := wire.UnmarshalWSContent(raw)
			if uErr != nil || (!content.HasMessages() && !content.HasControlActivity()) {
				break
			}
			batchCount := m.emitMessageBatchesCount(ctx, accountID, selfUID, content, true)
			if content.HasControlActivity() {
				m.applyHistoricalControlContent(ctx, accountID, selfUID, content, threadType == defaultThreadGroup)
			}
			res.MessagesSynced += batchCount
			if batchCount > 0 || content.HasControlActivity() {
				m.emitEvent(ctx, IncomingEvent{
					AccountID:   accountID,
					Type:        EventSyncBatch,
					BatchMode:   syncModeHistory,
					BatchPhase:  "messages",
					ThreadIDs:   collectWireBatchThreadIDs(content, selfUID),
					BatchCount:  batchCount,
					TotalSynced: res.MessagesSynced,
					TimestampMs: m.currentTime().UnixMilli(),
				})
			}
			nextCursor := oldestWireMessageID(content, threadType)
			if nextCursor == "" || nextCursor == lastID {
				break
			}
			lastID = nextCursor
		}
	}

	// Pull WS old reactions (cmd 610 user, cmd 611 group).
	const oldReactTimeout = 5 * time.Second
	for _, threadType := range []string{defaultThreadUser, defaultThreadGroup} {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		rCtx, cancel := context.WithTimeout(ctx, oldReactTimeout)
		raw, reqErr := cli.RequestOldReactions(rCtx, threadType, "")
		cancel()
		if reqErr != nil || len(raw) == 0 {
			continue
		}
		content, uErr := wire.UnmarshalWSContent(raw)
		if uErr != nil || len(content.Reactions) == 0 {
			continue
		}
		reactThreadSeen := make(map[string]struct{}, len(content.Reactions))
		reactThreadIDs := make([]string, 0, len(content.Reactions))
		batchReactions := 0
		for _, r := range content.Reactions {
			sender := string(r.UIDFrom)
			if sender == "0" {
				sender = selfUID
			}
			m.applyMessageReactionDB(ctx, accountID, string(r.MsgID), string(r.CliMsgID), sender, r.Icon, r.RType, int64(r.TS))
			res.ReactionsSynced++
			batchReactions++
			tid := string(r.IDTo)
			if r.GroupID != "" {
				tid = string(r.GroupID)
			} else if threadType == defaultThreadUser && tid == selfUID && sender != "" && sender != selfUID {
				tid = sender
			}
			if tid != "" {
				if _, dup := reactThreadSeen[tid]; !dup {
					reactThreadSeen[tid] = struct{}{}
					reactThreadIDs = append(reactThreadIDs, tid)
				}
			}
		}
		if batchReactions > 0 {
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   accountID,
				Type:        EventSyncBatch,
				BatchMode:   syncModeHistory,
				BatchPhase:  "reactions",
				ThreadIDs:   reactThreadIDs,
				BatchCount:  batchReactions,
				TotalSynced: res.MessagesSynced,
				TimestampMs: m.currentTime().UnixMilli(),
			})
		}
	}

	// Hydrate any unnamed conversations/scopes discovered via conversation states or old-message pulls.
	if hydrated := m.HydrateUnnamedThreads(ctx, accountID, 120); hydrated > 0 {
		m.emitEvent(ctx, IncomingEvent{
			AccountID:   accountID,
			Type:        EventSyncBatch,
			BatchMode:   syncModeHistory,
			BatchPhase:  "hydrating",
			BatchCount:  hydrated,
			TotalSynced: res.MessagesSynced,
			TimestampMs: m.currentTime().UnixMilli(),
		})
	}

	// Fetch cloud history for My Cloud + up to 10 active recent threads.
	targets := m.loadTopCloudSyncTargets(ctx, accountID, send2MeID)

	const cloudThreadTimeout = 8 * time.Second
	for _, target := range targets {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		cCtx, cancel := context.WithTimeout(ctx, cloudThreadTimeout)
		fetched, cErr := m.FetchCloudHistory(cCtx, accountID, target.threadID, target.threadType)
		cancel()
		if cErr != nil {
			m.logger.Debug("sync old messages: cloud history skipped", "account_id", accountID, "thread_id", target.threadID, "error", cErr)
			continue
		}
		res.CloudSynced += fetched
		res.MessagesSynced += fetched
		if fetched > 0 {
			m.emitEvent(ctx, IncomingEvent{
				AccountID:   accountID,
				Type:        EventSyncBatch,
				BatchMode:   syncModeHistory,
				BatchPhase:  "cloud",
				ThreadIDs:   []string{target.threadID},
				BatchCount:  fetched,
				TotalSynced: res.MessagesSynced,
				TimestampMs: m.currentTime().UnixMilli(),
			})
		}
	}

	m.logger.Info("zalo old messages synced",
		"account_id", accountID,
		"threads_synced", res.ThreadsSynced,
		"messages_synced", res.MessagesSynced,
		"reactions_synced", res.ReactionsSynced,
		"cloud_synced", res.CloudSynced,
	)
	return res, nil
}

func collectWireBatchThreadIDs(content wire.WSContentWire, selfUID string) []string {
	seen := make(map[string]struct{}, len(content.Msgs)+len(content.GroupMsgs))
	out := make([]string, 0, len(content.Msgs)+len(content.GroupMsgs))
	addTID := func(tid string) {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			return
		}
		if _, dup := seen[tid]; !dup {
			seen[tid] = struct{}{}
			out = append(out, tid)
		}
	}
	for _, msg := range content.Msgs {
		sender := string(msg.UIDFrom)
		if sender == "0" {
			sender = selfUID
		}
		tid := string(msg.IDTo)
		if sender != "" && sender != selfUID {
			tid = sender
		}
		addTID(tid)
	}
	for _, msg := range content.GroupMsgs {
		addTID(string(msg.IDTo))
	}
	return out
}

type cloudSyncTarget struct {
	threadID   string
	threadType string
}

func (m *Manager) loadTopCloudSyncTargets(ctx context.Context, accountID, send2MeID string) []cloudSyncTarget {
	targets := make([]cloudSyncTarget, 0, 11)
	seenTarget := make(map[string]struct{}, 11)
	if send2MeID != "" {
		targets = append(targets, cloudSyncTarget{threadID: send2MeID, threadType: defaultThreadUser})
		seenTarget[send2MeID] = struct{}{}
	}
	if m.db == nil {
		return targets
	}
	rows, err := m.db.SQL().QueryContext(ctx, `
		SELECT thread_id, thread_type
		FROM zalo_conversations
		WHERE account_id = ? AND is_hidden = 0
		ORDER BY is_my_cloud DESC, is_pinned DESC, last_msg_at DESC, updated_at DESC
		LIMIT 10
	`, accountID)
	if err != nil {
		return targets
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var tid, tt string
		if rows.Scan(&tid, &tt) == nil && tid != "" {
			if _, exists := seenTarget[tid]; !exists {
				seenTarget[tid] = struct{}{}
				targets = append(targets, cloudSyncTarget{threadID: tid, threadType: normalizeThreadType(tt)})
			}
		}
	}
	return targets
}

func oldestWireMessageID(content wire.WSContentWire, threadType string) string {
	batch := content.Msgs
	if threadType == defaultThreadGroup {
		batch = content.GroupMsgs
	}
	if len(batch) == 0 {
		batch = content.Msgs
		if len(batch) == 0 {
			batch = content.GroupMsgs
		}
	}
	var (
		oldestTS int64
		oldestID string
	)
	for _, msg := range batch {
		id := strings.TrimSpace(string(msg.MsgID))
		if id == "" {
			continue
		}
		ts := int64(msg.TS)
		if oldestID == "" || (ts > 0 && (oldestTS == 0 || ts < oldestTS)) {
			oldestID = id
			oldestTS = ts
		}
	}
	if oldestID != "" {
		return oldestID
	}
	if threadType == defaultThreadGroup {
		if content.OldestRawGroupMsgID != "" {
			return content.OldestRawGroupMsgID
		}
		return content.OldestRawUserMsgID
	}
	if content.OldestRawUserMsgID != "" {
		return content.OldestRawUserMsgID
	}
	return content.OldestRawGroupMsgID
}

func (m *Manager) FetchCloudHistory(ctx context.Context, accountID, threadID, threadType string) (int, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return cloudHistoryEmpty, err
	}
	msgs, err := cli.FetchCloudHistory(ctx, threadID, threadType)
	if err != nil {
		return cloudHistoryEmpty, err
	}
	rt, _ := m.getRuntime(accountID)
	selfUID := ""
	if rt != nil {
		rt.mu.RLock()
		selfUID = rt.zaloUID
		rt.mu.RUnlock()
	}
	savedCount := 0
	for _, msg := range msgs {
		msgType := msg.MsgType
		if msgType == "" {
			msgType = msgTypeText
		}
		if ctrl, isCtrl := ParseControlMessage(msgType, []byte(msg.Content)); isCtrl {
			m.applyParsedControlMessage(ctx, accountID, selfUID, threadID, threadType, msg.SenderUID, msg.MsgID, msg.CliMsgID, msg.Timestamp, ctrl, true)
			continue
		}
		subType := ""
		if msg.SubType != 0 {
			subType = strconv.Itoa(msg.SubType)
		}
		var propExt jsontext.Value
		if msg.PropertyExt != "" {
			propExt = jsontext.Value(msg.PropertyExt)
		}
		text, attachments, isEncrypted := ParseWireContentFull(msgType, []byte(msg.Content))
		preview := FormatContentPreview(text, attachments)
		if isEncrypted {
			msgType = MsgTypeE2EE
			text = ""
			attachments = nil
			preview = ""
		}
		senderUID := strings.TrimSpace(msg.SenderUID)
		if senderUID == "0" && selfUID != "" {
			senderUID = selfUID
		}
		isSelf := senderUID != "" && senderUID == selfUID
		if callSelf, _, isCall := ResolveCallDirectionAndSelf(attachments, selfUID, senderUID); isCall {
			isSelf = callSelf
		}
		ev := IncomingEvent{
			AccountID:    accountID,
			Type:         EventMessage,
			ThreadID:     threadID,
			ThreadType:   threadType,
			ZaloMsgID:    msg.MsgID,
			CliMsgID:     msg.CliMsgID,
			RealMsgID:    msg.RealMsgID,
			SenderUID:    senderUID,
			MsgType:      msgType,
			Text:         text,
			Attachments:  attachments,
			IsSelf:       isSelf,
			IsEncrypted:  isEncrypted,
			IsHistorical: true,
			TimestampMs:  msg.Timestamp,
			At:           msg.At,
			Status:       msg.Status,
			SubType:      subType,
			TTL:          int64(msg.TTL),
			PropertyExt:  propExt,
		}
		if m.persistAndDispatchIncomingEvent(ctx, ev, preview, true) {
			savedCount++
		}
	}
	return savedCount, nil
}

func (m *Manager) GetMessageStatus(ctx context.Context, accountID, threadID, threadType, msgID string) (MessageStatusInfo, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return MessageStatusInfo{}, err
	}
	res, err := cli.GetMessageStatus(ctx, threadID, threadType, msgID)
	if err != nil {
		return MessageStatusInfo{}, err
	}
	return MessageStatusInfo{
		MsgID:       res.MsgID,
		Status:      res.Status,
		Delivered:   res.Delivered,
		Seen:        res.Seen,
		DeliveredAt: res.DeliveredAt,
		SeenAt:      res.SeenAt,
	}, nil
}

// --- MediaOps ---

func (m *Manager) UploadAttachment(ctx context.Context, accountID, threadID, threadType, fileName string, data []byte) (AttachmentResult, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return AttachmentResult{}, err
	}
	res, err := cli.UploadAttachment(ctx, threadID, threadType, fileName, data)
	m.logUploadDebug(ctx, accountID, threadType, fileName, int64(len(data)), data, res, err)
	if err != nil {
		return AttachmentResult{}, err
	}
	return toAttachmentResult(res), nil
}

// UploadAttachmentStream streams an attachment from an io.ReaderAt chunk-by-chunk without holding
// the entire file in Go heap.
func (m *Manager) UploadAttachmentStream(ctx context.Context, accountID, threadID, threadType, fileName string, r io.ReaderAt, totalSize int64, checksum string) (AttachmentResult, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return AttachmentResult{}, err
	}
	res, err := cli.UploadAttachmentStream(ctx, threadID, threadType, fileName, r, totalSize, checksum)
	var sniff []byte
	if r != nil && totalSize > 0 && m.logger != nil && m.logger.Enabled(ctx, slog.LevelDebug) {
		headLen := min(totalSize, int64(512))
		sniff = make([]byte, headLen)
		if n, _ := r.ReadAt(sniff, 0); n > 0 {
			sniff = sniff[:n]
		} else {
			sniff = nil
		}
	}
	m.logUploadDebug(ctx, accountID, threadType, fileName, totalSize, sniff, res, err)
	if err != nil {
		return AttachmentResult{}, err
	}
	return toAttachmentResult(res), nil
}

func (m *Manager) SendVideo(ctx context.Context, accountID string, req SendVideoRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendVideoWithOptions(ctx, api.SendVideoInput{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		VideoURL:   req.VideoURL,
		ThumbURL:   req.ThumbURL,
		DurationMs: req.DurationMs,
		Width:      req.Width,
		Height:     req.Height,
		FileSize:   req.FileSize,
		FileName:   req.FileName,
		Checksum:   req.Checksum,
		TTL:        req.TTL,
	})
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) SendVoice(ctx context.Context, accountID, threadID, threadType, voiceURL string, ttl int) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendVoice(ctx, threadID, threadType, voiceURL, ttl)
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) SendVoiceWithOptions(ctx context.Context, accountID string, req SendVoiceRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendVoiceWithOptions(ctx, api.SendVoiceInput{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		VoiceURL:   req.VoiceURL,
		M4AURL:     req.M4AURL,
		FileSize:   req.FileSize,
		TTL:        req.TTL,
	})
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) SendLink(ctx context.Context, accountID, threadID, threadType, linkURL, title string) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendLink(ctx, threadID, threadType, linkURL, title)
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) SendLinkWithOptions(ctx context.Context, accountID string, req SendLinkRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendLinkWithOptions(ctx, api.SendLinkInput{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		URL:        req.URL,
		Message:    req.Message,
		Title:      req.Title,
		Desc:       req.Desc,
		ThumbURL:   req.ThumbURL,
		Src:        req.Src,
		Media:      req.Media,
		TTL:        req.TTL,
	})
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) ParseLink(ctx context.Context, accountID, linkURL string) (LinkPreview, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return LinkPreview{}, err
	}
	res, err := cli.ParseLink(ctx, linkURL)
	if err != nil {
		return LinkPreview{}, err
	}
	return LinkPreview{
		URL:         res.URL,
		Title:       res.Title,
		Description: res.Description,
		ThumbURL:    res.ThumbURL,
		Src:         res.Src,
		Media:       res.Media,
	}, nil
}

func (m *Manager) ScanURL(ctx context.Context, accountID, targetURL string) (ScanURLResult, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return ScanURLResult{}, err
	}
	res, err := cli.ScanURL(ctx, targetURL)
	if err != nil {
		return ScanURLResult{}, err
	}
	return ScanURLResult{
		URL:        res.URL,
		Status:     res.Status,
		IsSafe:     res.IsSafe,
		RiskLevel:  res.RiskLevel,
		WarningMsg: res.WarningMsg,
	}, nil
}

func (m *Manager) SendSticker(ctx context.Context, accountID, threadID, threadType string, stickerID, cateID, stickerType int) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendSticker(ctx, threadID, threadType, stickerID, cateID, stickerType)
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) SendCustomSticker(ctx context.Context, accountID, threadID, threadType string, req SendCustomStickerRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendCustomSticker(ctx, api.SendCustomStickerInput{
		ThreadID:        threadID,
		ThreadType:      threadType,
		AnimatedWebPURL: req.AnimatedWebPURL,
		StaticThumbURL:  req.StaticThumbURL,
		Width:           req.Width,
		Height:          req.Height,
		TTL:             req.TTL,
	})
	if m.logger != nil && m.logger.Enabled(ctx, slog.LevelDebug) {
		sendPath := "/api/message/photo_url"
		if threadType == defaultThreadGroup {
			sendPath = "/api/group/photo_url"
		}
		resHost, resExt := safeURLHostAndExt(req.AnimatedWebPURL)
		mimeType := strings.TrimSpace(req.MIME)
		if mimeType == "" {
			mimeType = "image/webp"
		}
		m.logger.Debug("zalo custom sticker send",
			"account_id", accountID,
			"thread_type", normalizeThreadType(threadType),
			"upload_path", sendPath,
			"mime", mimeType,
			"byte_size", req.ByteSize,
			"dimensions", fmt.Sprintf("%dx%d", req.Width, req.Height),
			"frame_count", req.FrameCount,
			"result_url_host", resHost,
			"result_url_ext", resExt,
			"error_code", extractZaloErrorCode(err),
		)
	}
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) logUploadDebug(ctx context.Context, accountID, threadType, fileName string, byteSize int64, sniff []byte, res api.UploadResult, err error) {
	if m.logger == nil || !m.logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(fileName)))
	isGroup := threadType == defaultThreadGroup
	isImage := ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp"
	var uploadPath string
	switch {
	case isImage && isGroup:
		uploadPath = "/api/group/photo_original/upload"
	case isImage:
		uploadPath = "/api/message/photo_original/upload"
	case isGroup:
		uploadPath = "/api/group/asyncfile/upload"
	default:
		uploadPath = "/api/message/asyncfile/upload"
	}
	mimeType := "application/octet-stream"
	if len(sniff) > 0 {
		mimeType = http.DetectContentType(sniff)
	}
	resHost, resExt := safeURLHostAndExt(res.FileURL)
	m.logger.Debug("zalo attachment upload",
		"account_id", accountID,
		"thread_type", normalizeThreadType(threadType),
		"upload_path", uploadPath,
		"mime", mimeType,
		"byte_size", byteSize,
		"dimensions", fmt.Sprintf("%dx%d", res.Width, res.Height),
		"result_url_host", resHost,
		"result_url_ext", resExt,
		"error_code", extractZaloErrorCode(err),
	)
}

func safeURLHostAndExt(rawURL string) (host, ext string) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", ""
	}
	return strings.ToLower(strings.TrimSpace(u.Hostname())), strings.ToLower(path.Ext(u.Path))
}

func extractZaloErrorCode(err error) int {
	if err == nil {
		return 0
	}
	if apiErr, ok := errors.AsType[*wire.APIError](err); ok {
		return apiErr.Code
	}
	if httpErr, ok := errors.AsType[*api.HTTPStatusError](err); ok {
		return httpErr.StatusCode
	}
	return 0
}

func (m *Manager) SendCard(ctx context.Context, accountID string, req SendCardRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	var (
		id      string
		sendErr error
	)
	if req.Native {
		id, sendErr = cli.SendFriendCard(ctx, api.SendCardNativeInput{
			ThreadID:   req.ThreadID,
			ThreadType: req.ThreadType,
			UserID:     req.UserID,
			PhoneReq:   req.PhoneReq,
			TTL:        req.TTL,
		})
	} else {
		id, sendErr = cli.SendCard(ctx, api.SendCardInput{
			ThreadID:      req.ThreadID,
			ThreadType:    req.ThreadType,
			UserID:        req.UserID,
			QRCodeURL:     req.QRCodeURL,
			PhoneBookName: req.PhoneBookName,
			TTL:           req.TTL,
		})
	}
	if sendErr != nil {
		return "", sendErr
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) SendFriendCard(ctx context.Context, accountID string, req SendFriendCardRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendFriendCard(ctx, api.SendCardNativeInput{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		UserID:     req.UserID,
		PhoneReq:   req.PhoneReq,
		TTL:        req.TTL,
	})
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) SendBankCard(ctx context.Context, accountID string, req SendBankCardRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendBankCard(ctx, api.SendBankCardInput{
		ThreadID:   req.ThreadID,
		ThreadType: req.ThreadType,
		BinBank:    req.BinBank,
		NumAccBank: req.NumAccBank,
		NameAcc:    req.NameAcc,
		TTL:        req.TTL,
	})
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) SendGIF(ctx context.Context, accountID, threadID, threadType string, req SendGIFRequest) (string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return "", err
	}
	id, err := cli.SendGIF(ctx, threadID, threadType, api.SendGIFInput{
		URL:        req.URL,
		PreviewURL: req.PreviewURL,
		Width:      req.Width,
		Height:     req.Height,
		Title:      req.Title,
		TTL:        req.TTL,
	})
	if err != nil {
		return "", err
	}
	m.recordOwnSendEcho(accountID, id)
	return id, nil
}

func (m *Manager) GetPersonalizedStickers(ctx context.Context, accountID string) ([]StickerItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetPersonalizedStickers(ctx)
	if err != nil {
		return nil, err
	}
	return toStickerItems(recs), nil
}

func (m *Manager) UpdatePersonalizedStickers(ctx context.Context, accountID string, stickerIDs []int) error {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return err
	}
	return cli.UpdatePersonalizedStickers(ctx, stickerIDs)
}

func (m *Manager) GetStickerSuggestion(ctx context.Context, accountID, keyword string) ([]StickerItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetStickerSuggestion(ctx, keyword)
	if err != nil {
		return nil, err
	}
	return toStickerItems(recs), nil
}

func (m *Manager) GetStickerCategories(ctx context.Context, accountID string) ([]StickerCategory, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetStickerCategories(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]StickerCategory, len(recs))
	for i, r := range recs {
		out[i] = StickerCategory{
			ID:         r.ID,
			Name:       r.Name,
			IconURL:    r.IconURL,
			TotalCount: r.TotalCount,
			Status:     r.Status,
		}
	}
	return out, nil
}

func (m *Manager) GetStickerCategoryInfo(ctx context.Context, accountID string, categoryID int) (StickerCategory, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return StickerCategory{}, err
	}
	r, err := cli.GetStickerCategoryInfo(ctx, categoryID)
	if err != nil {
		return StickerCategory{}, err
	}
	return StickerCategory{
		ID:         r.ID,
		Name:       r.Name,
		IconURL:    r.IconURL,
		TotalCount: r.TotalCount,
		Status:     r.Status,
	}, nil
}

func (m *Manager) GetStickerCategoryDetail(ctx context.Context, accountID string, categoryID int) ([]StickerItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetStickerCategoryDetail(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	return toStickerItems(recs), nil
}

func (m *Manager) GetStickerSuggestedKeywords(ctx context.Context, accountID string) ([]string, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	return cli.GetStickerSuggestedKeywords(ctx)
}

func (m *Manager) GetStickers(ctx context.Context, accountID, keyword string) ([]StickerItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetStickers(ctx, keyword)
	if err != nil {
		return nil, err
	}
	return toStickerItems(recs), nil
}

func (m *Manager) GetStickersDetail(ctx context.Context, accountID string, stickerIDs []int) ([]StickerItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetStickersDetail(ctx, stickerIDs)
	if err != nil {
		return nil, err
	}
	return toStickerItems(recs), nil
}

func (m *Manager) SearchSticker(ctx context.Context, accountID, keyword string, page, count int) ([]StickerItem, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.SearchSticker(ctx, keyword, page, count)
	if err != nil {
		return nil, err
	}
	return toStickerItems(recs), nil
}

func (m *Manager) GetTenorStickerMapping(ctx context.Context, accountID, query string) ([]GiphyGif, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetTenorStickerMapping(ctx, query)
	if err != nil {
		return nil, err
	}
	return toGiphyGifs(recs), nil
}

func (m *Manager) GetGiphyCategories(ctx context.Context, accountID string) ([]GiphyCategory, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetGiphyCategories(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]GiphyCategory, len(recs))
	for i, r := range recs {
		out[i] = GiphyCategory{
			Name:       r.Name,
			NameEncode: r.NameEncode,
			ThumbURL:   r.ThumbURL,
		}
	}
	return out, nil
}

func (m *Manager) GetGiphyGifDictionaries(ctx context.Context, accountID, category string) ([]GiphyGif, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetGiphyGifDictionaries(ctx, category)
	if err != nil {
		return nil, err
	}
	return toGiphyGifs(recs), nil
}

func (m *Manager) GetGiphyGifTrending(ctx context.Context, accountID string, offset, limit int) ([]GiphyGif, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.GetGiphyGifTrending(ctx, offset, limit)
	if err != nil {
		return nil, err
	}
	return toGiphyGifs(recs), nil
}

func (m *Manager) SearchGiphyGif(ctx context.Context, accountID, query string, offset, limit int) ([]GiphyGif, error) {
	cli, err := m.getAPIClient(accountID)
	if err != nil {
		return nil, err
	}
	recs, err := cli.SearchGiphyGif(ctx, query, offset, limit)
	if err != nil {
		return nil, err
	}
	return toGiphyGifs(recs), nil
}

func (m *Manager) markConversationReadDB(ctx context.Context, accountID, threadID string) {
	if accountID == "" || threadID == "" {
		return
	}
	res, err := m.db.SQL().ExecContext(ctx, `
		UPDATE zalo_conversations
		SET unread_count = 0, unread_marked = 0, updated_at = ?
		WHERE account_id = ? AND thread_id = ?
	`, m.currentTime().Unix(), accountID, threadID)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			m.db.MarkDirty()
		}
	}
}

func toAPIMentions(src []Mention) []api.MentionSpec {
	out := make([]api.MentionSpec, len(src))
	for i, mt := range src {
		out[i] = api.MentionSpec{UID: mt.UID, Pos: mt.Pos, Len: mt.Len, Type: mt.Type}
	}
	return out
}

func toAPIReceipts(src []ReceiptMessage) []api.ReceiptMsgInput {
	out := make([]api.ReceiptMsgInput, len(src))
	for i, r := range src {
		out[i] = api.ReceiptMsgInput{
			CliMsgID:    r.CliMsgID,
			GlobalMsgID: r.GlobalMsgID,
			SenderUID:   r.SenderUID,
			DestUID:     r.DestUID,
			MsgType:     r.MsgType,
			St:          r.St,
			At:          r.At,
			Cmd:         r.Cmd,
			Timestamp:   r.Timestamp,
		}
	}
	return out
}

func toAttachmentResult(r api.UploadResult) AttachmentResult {
	return AttachmentResult{
		FileID:       r.FileID,
		ClientFileID: r.ClientFileID,
		FileURL:      r.FileURL,
		NormalURL:    r.NormalURL,
		HdURL:        r.HdURL,
		ThumbURL:     r.ThumbURL,
		FileName:     r.FileName,
		FileSize:     r.FileSize,
		FileType:     r.FileType,
		Width:        r.Width,
		Height:       r.Height,
		Checksum:     r.Checksum,
	}
}

func toStickerItems(recs []api.StickerItem) []StickerItem {
	out := make([]StickerItem, len(recs))
	for i, r := range recs {
		out[i] = StickerItem{
			ID:          r.ID,
			CateID:      r.CateID,
			Type:        r.Type,
			Text:        r.Text,
			URI:         r.URI,
			StickerURL:  r.StickerURL,
			WebpURL:     r.WebpURL,
			SpriteURL:   r.SpriteURL,
			ThumbURL:    r.ThumbURL,
			TotalFrames: r.TotalFrames,
			Duration:    r.Duration,
		}
	}
	return out
}

func toGiphyGifs(recs []api.GiphyGif) []GiphyGif {
	out := make([]GiphyGif, len(recs))
	for i, r := range recs {
		out[i] = GiphyGif{
			ID:         r.ID,
			Title:      r.Title,
			URL:        r.URL,
			PreviewURL: r.PreviewURL,
			Width:      r.Width,
			Height:     r.Height,
		}
	}
	return out
}
