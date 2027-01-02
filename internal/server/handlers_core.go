package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalo/api"
)

const (
	paramAccountID         = "account_id"
	keyAction              = "action"
	mimeAudioAAC           = "audio/aac"
	keyAvatarURL           = "avatar_url"
	keyBin                 = "bin"
	keyBoardID             = "board_id"
	keyBoardType           = "board_type"
	keyContent             = "content"
	keyCreatedAt           = "created_at"
	keyCreatorUID          = "creator_uid"
	keyDescription         = "description"
	keyDirection           = "direction"
	keyDisplayName         = "display_name"
	keyTakeoverUntil       = "takeover_until"
	keyEmoji               = "emoji"
	keyEnabled             = "enabled"
	keyFile                = "file"
	keyFriends             = "friends"
	threadTypeGroup        = "group"
	keyGroupID             = "group_id"
	keyHasMore             = "has_more"
	mimeImageJPEG          = "image/jpeg"
	mimeImagePNG           = "image/png"
	mimeImageWebP          = "image/webp"
	keyIsClosed            = "is_closed"
	keyIsPinned            = "is_pinned"
	keyIsSeen              = "is_seen"
	keyLink                = "link"
	keyMessage             = "message"
	keyMessages            = "messages"
	keyName                = "name"
	keyNote                = "note"
	keyOwner               = "owner"
	keyPayload             = "payload"
	keyPhoneNumber         = "phone_number"
	keyRole                = "role"
	roleMember             = "member"
	keySenderUID           = "sender_uid"
	keyPoll                = "poll"
	keyReminder            = "reminder"
	keyRepeatMode          = "repeat_mode"
	keySelf                = "self"
	keySettings            = "settings"
	keySource              = "source"
	keyStartAt             = "start_at"
	keySubType             = "sub_type"
	keyText                = "text"
	keyThreadID            = "thread_id"
	keyThumbURL            = "thumb_url"
	keyTitle               = "title"
	keyTotalMembers        = "total_members"
	keyTotalProducts       = "total_products"
	keyUpdatedAt           = "updated_at"
	keyURL                 = "url"
	threadTypeUser         = "user"
	keyUserID              = "user_id"
	keyUsers               = "users"
	mimeVideoMP4           = "video/mp4"
	wsEventMessageUpdated  = "zalo.message_updated"
	keyZaloMsgID           = "zalo_msg_id"
	keyCliMsgID            = "cli_msg_id"
	keyIsRecalled          = "is_recalled"
	kindVideo              = "video"
	kindAudio              = "audio"
	kindImage              = "image"
	kindSticker            = "sticker"
	keySupported           = "supported"
	keyAlias               = "alias"
	keyOriginalName        = "original_name"
	keySenderName          = "sender_name"
	keySenderAlias         = "sender_alias"
	defaultOwnerSenderName = "Owner"
	keySenderOriginalName  = "sender_original_name"
	keyIsEncrypted         = "is_encrypted"
	keyHydrated            = "hydrated"
	keyScope               = "scope"
	keyGroups              = "groups"
	keyMode                = "mode"
	eventScopesUpdated     = "zalo.scopes_updated"
	eventSyncProgress      = "zalo.sync_progress"
	kindPhoto              = "photo"
	kindCard               = "card"
	kindBankCard           = "bank_card"
	kindLocation           = "location"
	kindGIF                = "gif"
	actionZinstantBankCard = "zinstant.bankcard"
	keyBankBin             = "bank_bin"
	keyBankName            = "bank_name"
	keyIsBusiness          = "is_business"
	keyBankNumber          = "bank_number"
	keyHolderName          = "holder_name"
	keyTask                = "task"
	keyStickers            = "stickers"
)

// --- Scopes & Personas ---

const (
	threadHydrationCooldown  = 2 * time.Minute
	threadHydrationBgTimeout = 35 * time.Second
)

type threadHydrator interface {
	HydrateUnnamedThreads(ctx context.Context, accountID string, maxThreads int) int
}

func (s *Server) resetHydrationCooldown(accountID string) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return
	}
	s.hydrateMu.Lock()
	delete(s.hydrateLastAt, accountID)
	s.hydrateMu.Unlock()
}

func (s *Server) runUnnamedThreadHydration(bgCtx context.Context, accountID string, hydrator threadHydrator) {
	defer func() {
		s.hydrateMu.Lock()
		delete(s.hydrateInFlight, accountID)
		s.hydrateMu.Unlock()
	}()
	hCtx, cancel := context.WithTimeout(bgCtx, threadHydrationBgTimeout)
	defer cancel()
	hydrated := hydrator.HydrateUnnamedThreads(hCtx, accountID, 100)
	if hydrated > 0 && s.wsHub != nil {
		nowMs := time.Now().UTC().UnixMilli()
		s.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      eventScopesUpdated,
			AccountID: accountID,
			Timestamp: nowMs,
			Payload: map[string]any{
				keyHydrated: hydrated,
			},
		})
		s.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      eventConvUpdated,
			AccountID: accountID,
			Timestamp: nowMs,
			Payload: map[string]any{
				keyAction:   "hydrate",
				keyHydrated: hydrated,
			},
		})
	}
}

func (s *Server) triggerUnnamedThreadHydrationAsync(accountID string) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" || s.zaloMgr == nil || s.bgCtx == nil || s.bgCtx.Err() != nil {
		return
	}
	hydrator, ok := s.zaloMgr.(threadHydrator)
	if !ok {
		return
	}
	now := time.Now()
	s.hydrateMu.Lock()
	if s.hydrateInFlight[accountID] {
		s.hydrateMu.Unlock()
		return
	}
	if lastAt, seen := s.hydrateLastAt[accountID]; seen && now.Sub(lastAt) < threadHydrationCooldown {
		s.hydrateMu.Unlock()
		return
	}
	s.hydrateInFlight[accountID] = true
	s.hydrateLastAt[accountID] = now
	s.hydrateMu.Unlock()

	s.bgWG.Go(func() {
		s.runUnnamedThreadHydration(s.bgCtx, accountID, hydrator)
	})
}

func (s *Server) handleListScopes(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get(paramAccountID))
	scopes, err := s.policyEng.ListScopes(r.Context(), accountID)
	if err != nil {
		s.writeInternalError(w, "scopes_list_failed", "Failed to load scopes", err)
		return
	}
	unnamedAccounts := make(map[string]struct{})
	for i := range scopes {
		if scopes[i].AvatarURL != "" {
			scopes[i].AvatarURL = s.signAvatarURL(scopes[i].AccountID, scopes[i].AvatarURL)
		}
		if dn := strings.TrimSpace(scopes[i].DisplayName); dn == "" || dn == scopes[i].ThreadID {
			unnamedAccounts[scopes[i].AccountID] = struct{}{}
		}
	}
	for acctID := range unnamedAccounts {
		s.triggerUnnamedThreadHydrationAsync(acctID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"scopes": scopes})
}

func (s *Server) handleGetScope(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue(keyThreadID))
	if accountID == "" || threadID == "" {
		writeError(w, http.StatusBadRequest, "invalid_scope", "account_id and thread_id are required")
		return
	}
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	fallbackType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	scope, found, err := s.policyEng.GetScope(r.Context(), accountID, threadID, fallbackType)
	if err != nil {
		if errors.Is(err, policy.ErrInvalidScope) {
			writeError(w, http.StatusBadRequest, "invalid_scope", err.Error())
			return
		}
		s.writeInternalError(w, "scope_get_failed", "Failed to load scope", err)
		return
	}
	if scope.AvatarURL != "" {
		scope.AvatarURL = s.signAvatarURL(scope.AccountID, scope.AvatarURL)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyScope: scope, "found": found})
}

func (s *Server) handleUpdateScope(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue(keyThreadID))
	if accountID == "" || threadID == "" {
		writeError(w, http.StatusBadRequest, "invalid_scope", "account_id and thread_id are required")
		return
	}
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req policy.ScopeUpdate
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := s.policyEng.UpsertScope(r.Context(), accountID, threadID, req)
	if err != nil {
		if errors.Is(err, policy.ErrInvalidScope) {
			writeError(w, http.StatusBadRequest, "invalid_scope", err.Error())
			return
		}
		s.writeInternalError(w, "scope_update_failed", "Failed to update scope", err)
		return
	}
	convDisplayName := strings.TrimSpace(updated.DisplayName)
	if convDisplayName == updated.ThreadID {
		convDisplayName = ""
	}
	_, _ = s.db.SQL().ExecContext(r.Context(), `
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
	`, updated.AccountID, updated.ThreadID, updated.ThreadType, convDisplayName, s.unwrapMediaURL(updated.AccountID, updated.AvatarURL), time.Now().UTC().Unix())
	s.db.MarkDirty()
	if updated.AvatarURL != "" {
		updated.AvatarURL = s.signAvatarURL(updated.AccountID, updated.AvatarURL)
	}
	if s.wsHub != nil {
		s.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      eventScopesUpdated,
			AccountID: updated.AccountID,
			Timestamp: time.Now().UTC().UnixMilli(),
			Payload: map[string]any{
				paramAccountID:       updated.AccountID,
				keyThreadID:          updated.ThreadID,
				"mode":               string(updated.Mode),
				keyTakeoverUntil:     updated.TakeoverUntil,
				"allow_auto_task":    updated.AllowAutoTask,
				"task_creation_mode": updated.TaskCreationMode,
				"task_confirm_by":    updated.TaskConfirmBy,
				keyScope:             updated,
			},
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{keyScope: updated})
}

func (s *Server) handleTriggerTakeover(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue(keyThreadID))
	var req struct {
		DurationMinutes int `json:"duration_minutes"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if req.DurationMinutes < 0 || req.DurationMinutes > 7*24*60 {
		writeError(w, http.StatusBadRequest, "invalid_duration", "duration_minutes must be between 0 and 10080")
		return
	}
	until, err := s.policyEng.TriggerTakeover(r.Context(), accountID, threadID, threadTypeUser, time.Duration(req.DurationMinutes)*time.Minute)
	if err != nil {
		writeError(w, http.StatusBadRequest, "takeover_failed", err.Error())
		return
	}
	if s.wsHub != nil {
		s.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      eventScopesUpdated,
			AccountID: accountID,
			Timestamp: time.Now().UTC().UnixMilli(),
			Payload: map[string]any{
				paramAccountID:   accountID,
				keyThreadID:      threadID,
				keyTakeoverUntil: until,
			},
		})
	}
	writeJSON(w, http.StatusOK, map[string]int64{keyTakeoverUntil: until})
}

// --- Unified Inbox (Owner Messenger UI, decoupled from AI ignore gating) ---

type richMessageAttachment struct {
	ID            string         `json:"id,omitempty"`
	FileID        string         `json:"file_id,omitempty"`
	Kind          string         `json:"kind"`
	TypeAlt       string         `json:"type,omitempty"`
	URL           string         `json:"url,omitempty"`
	ThumbURL      string         `json:"thumb_url,omitempty"`
	FileName      string         `json:"file_name,omitempty"`
	FileSize      int64          `json:"file_size,omitempty"`
	MIME          string         `json:"mime_type,omitempty"`
	MIMEAlt       string         `json:"mime,omitempty"`
	Width         int            `json:"width,omitempty"`
	Height        int            `json:"height,omitempty"`
	DurationMs    int            `json:"duration_ms,omitempty"`
	DurationAlt   int            `json:"duration,omitempty"`
	Title         string         `json:"title,omitempty"`
	Description   string         `json:"description,omitempty"`
	Href          string         `json:"href,omitempty"`
	StickerID     int            `json:"sticker_id,omitempty"`
	StickerCat    int            `json:"sticker_cat_id,omitempty"`
	ArchiveStatus string         `json:"archive_status,omitempty"`
	Payload       map[string]any `json:"payload,omitempty"`
}

type reactionSummaryDTO struct {
	RIcon      string   `json:"r_icon"`
	Count      int      `json:"count"`
	SenderUIDs []string `json:"sender_uids"`
	BySelf     bool     `json:"by_self,omitempty"`
}

const acctCacheTTL = 30 * time.Second

func (s *Server) accountExists(ctx context.Context, accountID string) bool {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return false
	}
	now := time.Now()
	s.acctCacheMu.RLock()
	exp, hit := s.acctCache[accountID]
	s.acctCacheMu.RUnlock()
	if hit && now.Before(exp) {
		return true
	}

	var exists int
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM zalo_accounts WHERE id = ?)`, accountID).Scan(&exists); err != nil {
		return false
	}
	if exists == 1 {
		s.acctCacheMu.Lock()
		if s.acctCache == nil {
			s.acctCache = make(map[string]time.Time)
		}
		if len(s.acctCache) >= 128 {
			clear(s.acctCache)
		}
		s.acctCache[accountID] = now.Add(acctCacheTTL)
		s.acctCacheMu.Unlock()
		return true
	}
	return false
}

func (s *Server) invalidateAccountExistsCache(accountID string) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return
	}
	s.acctCacheMu.Lock()
	delete(s.acctCache, accountID)
	s.acctCacheMu.Unlock()
}

func (s *Server) resolveThreadType(ctx context.Context, accountID, threadID, hint string) string {
	if hint == threadTypeGroup {
		return threadTypeGroup
	}
	if hint == threadTypeUser {
		return threadTypeUser
	}
	var tt string
	if err := s.db.SQL().QueryRowContext(ctx, `
		SELECT thread_type FROM zalo_conversations WHERE account_id = ? AND thread_id = ?
	`, accountID, threadID).Scan(&tt); err == nil && (tt == threadTypeUser || tt == threadTypeGroup) {
		return tt
	}
	if err := s.db.SQL().QueryRowContext(ctx, `
		SELECT thread_type FROM thread_policies WHERE account_id = ? AND thread_id = ?
	`, accountID, threadID).Scan(&tt); err == nil && (tt == threadTypeUser || tt == threadTypeGroup) {
		return tt
	}
	return threadTypeUser
}

const (
	defaultInboxThreadsLimit  = 50
	maxInboxThreadsLimit      = 400
	defaultInboxMessagesLimit = 50
	maxInboxMessagesLimit     = 200
)

type inboxThreadDTO struct {
	AccountID            string   `json:"account_id"`
	AccountLabel         string   `json:"account_label"`
	ThreadID             string   `json:"thread_id"`
	ThreadType           string   `json:"thread_type"`
	DisplayName          string   `json:"display_name"`
	Alias                string   `json:"alias,omitempty"`
	OriginalName         string   `json:"original_name,omitempty"`
	AvatarURL            string   `json:"avatar_url"`
	Mode                 string   `json:"mode"`
	TakeoverUntil        int64    `json:"takeover_until"`
	LastMessage          string   `json:"last_message"`
	LastMessageEncrypted bool     `json:"last_message_encrypted,omitempty"`
	LastMessageRecalled  bool     `json:"last_message_recalled,omitempty"`
	LastSentAt           int64    `json:"last_sent_at"`
	PendingApprovals     int      `json:"pending_approvals"`
	IsMyCloud            bool     `json:"is_my_cloud"`
	IsPinned             bool     `json:"is_pinned"`
	PinOrder             int      `json:"pin_order"`
	MuteUntil            int64    `json:"mute_until"`
	IsArchived           bool     `json:"is_archived"`
	IsHidden             bool     `json:"is_hidden"`
	IsFriend             bool     `json:"is_friend"`
	Bucket               string   `json:"bucket"`
	UnreadMarked         bool     `json:"unread_marked"`
	UnreadCount          int      `json:"unread_count"`
	AutoDeleteTTLMs      int64    `json:"auto_delete_ttl_ms"`
	Labels               []string `json:"labels"`
	LastSenderUID        string   `json:"last_sender_uid,omitempty"`
}

type inboxThreadCursor struct {
	IsMyCloud int    `json:"c"`
	IsPinned  int    `json:"p"`
	PinOrder  int    `json:"o"`
	LastMsgAt int64  `json:"m"`
	UpdatedAt int64  `json:"u"`
	AccountID string `json:"a"`
	ThreadID  string `json:"t"`
}

type inboxThreadRow struct {
	dto                 inboxThreadDTO
	updatedAt           int64
	needsPreviewResolve bool
}

const inboxThreadSelectBase = `
	SELECT
		zc.account_id,
		COALESCE(a.label, ''),
		zc.thread_id,
		CASE WHEN zg.group_id IS NOT NULL THEN 'group' ELSE zc.thread_type END,
		COALESCE(
			NULLIF(NULLIF(TRIM(zct.alias), ''), zc.thread_id),
			NULLIF(NULLIF(NULLIF(TRIM(zg.name), ''), zc.thread_id), 'Group ' || zc.thread_id),
			NULLIF(NULLIF(TRIM(zc.display_name), ''), zc.thread_id),
			NULLIF(NULLIF(TRIM(zct.display_name), ''), zc.thread_id),
			NULLIF(NULLIF(TRIM(zct.zalo_name), ''), zc.thread_id),
			NULLIF(NULLIF(TRIM(tp.display_name), ''), zc.thread_id),
			zc.thread_id
		),
		CASE WHEN zg.group_id IS NULL THEN COALESCE(NULLIF(NULLIF(TRIM(zct.alias), ''), zc.thread_id), '') ELSE '' END,
		CASE WHEN zg.group_id IS NULL THEN COALESCE(NULLIF(NULLIF(TRIM(zct.zalo_name), ''), zc.thread_id), '') ELSE '' END,
		COALESCE(NULLIF(zg.avatar_url, ''), NULLIF(zc.avatar_url, ''), NULLIF(zct.avatar_url, ''), COALESCE(tp.avatar_url, '')),
		COALESCE(tp.mode, 'ignore'),
		COALESCE(tp.takeover_until, 0),
		zc.last_msg_preview,
		zc.last_msg_type,
		zc.last_msg_at,
		COALESCE(ap.pending_count, 0),
		zc.is_my_cloud,
		zc.is_pinned,
		zc.pin_order,
		zc.mute_until,
		zc.is_archived,
		zc.is_hidden,
		zc.unread_marked,
		zc.unread_count,
		zc.auto_delete_ttl_ms,
		zc.last_sender_uid,
		COALESCE(tp.labels_json, '[]'),
		COALESCE(zct.is_friend, 0),
		COALESCE(zc.priority_bucket, ''),
		zc.last_message_recalled,
		zc.updated_at
	FROM zalo_conversations zc
	LEFT JOIN zalo_accounts a ON a.id = zc.account_id
	LEFT JOIN zalo_groups zg ON zg.account_id = zc.account_id AND zg.group_id = zc.thread_id
	LEFT JOIN thread_policies tp ON tp.account_id = zc.account_id AND tp.thread_id = zc.thread_id
	LEFT JOIN zalo_contacts zct ON zct.account_id = zc.account_id AND zct.user_id = zc.thread_id AND zg.group_id IS NULL AND zc.thread_type = 'user'
	LEFT JOIN (
		SELECT account_id, thread_id, COUNT(*) AS pending_count
		FROM approval_queue
		WHERE status = 'pending'
		GROUP BY account_id, thread_id
	) ap ON ap.account_id = zc.account_id AND ap.thread_id = zc.thread_id
`

const zaloMyDocumentsName = "My Documents"

func normalizeMyCloudDisplayName(displayName, threadID string) string {
	trimmed := strings.TrimSpace(displayName)
	if trimmed == "" || trimmed == threadID || trimmed == "My Cloud" || trimmed == "Cloud của tôi" {
		return zaloMyDocumentsName
	}
	return trimmed
}

type rowScanner interface {
	Scan(dest ...any) error
}

func (s *Server) scanInboxThreadRow(scanner rowScanner, preserveRecalled bool, threadLabelMap map[string][]string) (inboxThreadRow, error) {
	var t inboxThreadDTO
	var isMyCloud, isPinned, isArchived, isHidden, unreadMarked, isFriend, lastMsgRecalled int
	var lastMsgType, tpLabelsJSON, priorityBucket string
	var updatedAt int64
	if err := scanner.Scan(
		&t.AccountID, &t.AccountLabel, &t.ThreadID, &t.ThreadType,
		&t.DisplayName, &t.Alias, &t.OriginalName, &t.AvatarURL, &t.Mode, &t.TakeoverUntil,
		&t.LastMessage, &lastMsgType, &t.LastSentAt, &t.PendingApprovals,
		&isMyCloud, &isPinned, &t.PinOrder, &t.MuteUntil,
		&isArchived, &isHidden, &unreadMarked, &t.UnreadCount,
		&t.AutoDeleteTTLMs, &t.LastSenderUID, &tpLabelsJSON, &isFriend, &priorityBucket, &lastMsgRecalled, &updatedAt,
	); err != nil {
		return inboxThreadRow{}, err
	}
	t.IsMyCloud = isMyCloud == 1
	if t.IsMyCloud {
		t.DisplayName = normalizeMyCloudDisplayName(t.DisplayName, t.ThreadID)
	}
	t.IsPinned = isPinned == 1
	t.IsArchived = isArchived == 1
	t.IsHidden = isHidden == 1
	t.IsFriend = isFriend == 1
	t.UnreadMarked = unreadMarked == 1
	t.LastMessageRecalled = lastMsgRecalled == 1
	switch priorityBucket {
	case bucketPriority, bucketOther:
		t.Bucket = priorityBucket
	default:
		if t.IsArchived || (t.ThreadType == threadTypeUser && !t.IsFriend && !t.IsMyCloud && !t.IsPinned) {
			t.Bucket = bucketOther
		} else {
			t.Bucket = bucketPriority
		}
	}
	t.AvatarURL = s.signAvatarURL(t.AccountID, t.AvatarURL)
	trimmedMsg := strings.TrimSpace(t.LastMessage)
	needsPreviewResolve := false
	switch {
	case zalo.IsControlMessage("", trimmedMsg) || (trimmedMsg == "" && zalo.IsControlMessage(lastMsgType, "")):
		// Defer DB lookup until after the outer *sql.Rows cursor is closed to avoid pool deadlock.
		needsPreviewResolve = true
	case zalo.IsEncryptedE2EEPayload(trimmedMsg) || (trimmedMsg == "" && zalo.IsEncryptedMsgType(lastMsgType)):
		t.LastMessage = ""
		t.LastMessageEncrypted = true
	case zalo.IsCallPlaceholderText(trimmedMsg) || (trimmedMsg == "" && zalo.IsCallMsgType(lastMsgType)):
		t.LastMessage = "[Call]"
	case strings.HasPrefix(trimmedMsg, "{") || strings.HasPrefix(trimmedMsg, "\"{") ||
		strings.HasPrefix(trimmedMsg, "[") || strings.HasPrefix(trimmedMsg, "\"["):
		cleanText, parsedAtts, enc := zalo.ParseWireContentFull(lastMsgType, []byte(trimmedMsg))
		if enc {
			t.LastMessage = ""
			t.LastMessageEncrypted = true
		} else if len(parsedAtts) > 0 || cleanText != trimmedMsg {
			t.LastMessage = zalo.FormatContentPreview(cleanText, parsedAtts)
		}
	}
	if !needsPreviewResolve && t.LastMessageRecalled && !preserveRecalled {
		t.LastMessage = ""
	}

	extraLabels := threadLabelMap[t.AccountID+"|"+t.ThreadID]
	if (tpLabelsJSON == "" || tpLabelsJSON == "[]") && len(extraLabels) == 0 {
		t.Labels = []string{}
	} else {
		labelSet := make(map[string]struct{}, len(extraLabels)+2)
		if tpLabelsJSON != "" && tpLabelsJSON != "[]" {
			var tpLabels []string
			_ = json.Unmarshal([]byte(tpLabelsJSON), &tpLabels)
			for _, l := range tpLabels {
				if l != "" {
					labelSet[l] = struct{}{}
				}
			}
		}
		for _, l := range extraLabels {
			labelSet[l] = struct{}{}
		}
		t.Labels = make([]string, 0, len(labelSet))
		for l := range labelSet {
			t.Labels = append(t.Labels, l)
		}
		slices.Sort(t.Labels)
	}
	return inboxThreadRow{dto: t, updatedAt: updatedAt, needsPreviewResolve: needsPreviewResolve}, nil
}

func encodeInboxThreadCursor(row inboxThreadRow) string {
	c := inboxThreadCursor{
		IsMyCloud: boolToIntVal(row.dto.IsMyCloud),
		IsPinned:  boolToIntVal(row.dto.IsPinned),
		PinOrder:  row.dto.PinOrder,
		LastMsgAt: row.dto.LastSentAt,
		UpdatedAt: row.updatedAt,
		AccountID: row.dto.AccountID,
		ThreadID:  row.dto.ThreadID,
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeInboxThreadCursor(raw string) (inboxThreadCursor, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return inboxThreadCursor{}, err
	}
	var c inboxThreadCursor
	if err := json.Unmarshal(decoded, &c); err != nil {
		return inboxThreadCursor{}, err
	}
	if c.AccountID == "" || c.ThreadID == "" {
		return inboxThreadCursor{}, errors.New("incomplete cursor")
	}
	return c, nil
}

func (s *Server) handleListInboxThreads(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	accountID := strings.TrimSpace(q.Get(paramAccountID))
	filter := strings.TrimSpace(q.Get("filter"))
	labelID := strings.TrimSpace(q.Get("label_id"))
	hiddenPin := strings.TrimSpace(r.Header.Get("X-Zalo-Hidden-Pin"))

	if filter == "hidden" && hiddenPin == "" {
		writeError(w, http.StatusForbidden, "hidden_pin_required", "Hidden chat PIN is required")
		return
	}

	limit := defaultInboxThreadsLimit
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be an integer")
			return
		}
		if parsed > 0 {
			limit = min(parsed, maxInboxThreadsLimit)
		}
	}

	var (
		hasCursor bool
		cursor    inboxThreadCursor
	)
	if rawCursor := strings.TrimSpace(q.Get("cursor")); rawCursor != "" {
		parsed, err := decodeInboxThreadCursor(rawCursor)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_cursor", "Invalid pagination cursor")
			return
		}
		cursor = parsed
		hasCursor = true
	}

	var beforeSentAt int64
	if !hasCursor {
		if rawBefore := strings.TrimSpace(q.Get("before_sent_at")); rawBefore != "" {
			parsed, err := strconv.ParseInt(rawBefore, 10, 64)
			if err != nil || parsed < 0 {
				writeError(w, http.StatusBadRequest, "invalid_before_sent_at", "before_sent_at must be a non-negative integer")
				return
			}
			beforeSentAt = parsed
		}
	}

	var updatedAfter int64
	if rawUpdatedAfter := strings.TrimSpace(q.Get("updated_after")); rawUpdatedAfter != "" {
		parsed, err := strconv.ParseInt(rawUpdatedAfter, 10, 64)
		if err != nil || parsed < 0 {
			writeError(w, http.StatusBadRequest, "invalid_updated_after", "updated_after must be a non-negative integer")
			return
		}
		updatedAfter = parsed
	}

	const otherBucketSQL = `(zc.priority_bucket = 'other' OR (zc.priority_bucket = '' AND (zc.is_archived = 1 OR (CASE WHEN zg.group_id IS NOT NULL THEN 'group' ELSE zc.thread_type END = 'user' AND COALESCE(zct.is_friend, 0) = 0 AND zc.is_my_cloud = 0 AND zc.is_pinned = 0))))`

	query := inboxThreadSelectBase + ` WHERE 1=1`
	var args []any
	switch filter {
	case "hidden":
		query += ` AND zc.is_hidden = 1`
	case "archived":
		query += ` AND zc.is_archived = 1 AND zc.is_hidden = 0`
	case "unread":
		query += ` AND zc.is_hidden = 0 AND (zc.unread_count > 0 OR zc.unread_marked = 1)`
	case keyGroups:
		query += ` AND zc.is_hidden = 0 AND (zg.group_id IS NOT NULL OR zc.thread_type = 'group')`
	case bucketOther:
		query += ` AND zc.is_hidden = 0 AND ` + otherBucketSQL
	case bucketPriority:
		query += ` AND zc.is_hidden = 0 AND (zc.priority_bucket = 'priority' OR (zc.priority_bucket = '' AND NOT ` + otherBucketSQL + `))`
	default:
		query += ` AND zc.is_hidden = 0`
	}
	if accountID != "" {
		query += ` AND zc.account_id = ?`
		args = append(args, accountID)
	}
	if labelID != "" {
		query += ` AND (
			EXISTS (
				SELECT 1 FROM zalo_labels zl, json_each(zl.conversations_json) je
				WHERE zl.account_id = zc.account_id AND zl.label_id = ? AND CAST(je.value AS TEXT) = zc.thread_id
			)
			OR EXISTS (
				SELECT 1 FROM json_each(COALESCE(tp.labels_json, '[]')) jtp
				WHERE CAST(jtp.value AS TEXT) = ?
			)
		)`
		args = append(args, labelID, labelID)
	}
	if updatedAfter > 0 {
		query += ` AND (zc.updated_at >= ? OR zc.last_msg_at > ?)`
		args = append(args, updatedAfter/1000, updatedAfter)
	}
	if hasCursor {
		query += ` AND (
			zc.is_my_cloud < ?
			OR (zc.is_my_cloud = ? AND zc.is_pinned < ?)
			OR (zc.is_my_cloud = ? AND zc.is_pinned = ? AND zc.pin_order > ?)
			OR (zc.is_my_cloud = ? AND zc.is_pinned = ? AND zc.pin_order = ? AND zc.last_msg_at < ?)
			OR (zc.is_my_cloud = ? AND zc.is_pinned = ? AND zc.pin_order = ? AND zc.last_msg_at = ? AND zc.updated_at < ?)
			OR (zc.is_my_cloud = ? AND zc.is_pinned = ? AND zc.pin_order = ? AND zc.last_msg_at = ? AND zc.updated_at = ? AND zc.account_id > ?)
			OR (zc.is_my_cloud = ? AND zc.is_pinned = ? AND zc.pin_order = ? AND zc.last_msg_at = ? AND zc.updated_at = ? AND zc.account_id = ? AND zc.thread_id > ?)
		)`
		args = append(args,
			cursor.IsMyCloud,
			cursor.IsMyCloud, cursor.IsPinned,
			cursor.IsMyCloud, cursor.IsPinned, cursor.PinOrder,
			cursor.IsMyCloud, cursor.IsPinned, cursor.PinOrder, cursor.LastMsgAt,
			cursor.IsMyCloud, cursor.IsPinned, cursor.PinOrder, cursor.LastMsgAt, cursor.UpdatedAt,
			cursor.IsMyCloud, cursor.IsPinned, cursor.PinOrder, cursor.LastMsgAt, cursor.UpdatedAt, cursor.AccountID,
			cursor.IsMyCloud, cursor.IsPinned, cursor.PinOrder, cursor.LastMsgAt, cursor.UpdatedAt, cursor.AccountID, cursor.ThreadID,
		)
	} else if beforeSentAt > 0 {
		query += ` AND zc.is_my_cloud = 0 AND zc.is_pinned = 0 AND zc.last_msg_at < ?`
		args = append(args, beforeSentAt)
	}
	query += ` ORDER BY zc.is_my_cloud DESC, zc.is_pinned DESC, zc.pin_order ASC, zc.last_msg_at DESC, zc.updated_at DESC, zc.account_id ASC, zc.thread_id ASC LIMIT ?`
	args = append(args, limit+1)

	preserveRecalled := s.getChatSettings(r.Context()).PreserveRecalled
	threadLabelMap := s.loadThreadLabelsIndex(r.Context(), accountID)

	scanned, err := func(queryCtx context.Context) ([]inboxThreadRow, error) {
		rows, qErr := s.db.SQL().QueryContext(queryCtx, query, args...)
		if qErr != nil {
			return nil, qErr
		}
		defer func() { _ = rows.Close() }()

		out := make([]inboxThreadRow, 0, min(limit+1, 64))
		for rows.Next() {
			row, scanErr := s.scanInboxThreadRow(rows, preserveRecalled, threadLabelMap)
			if scanErr != nil {
				return nil, scanErr
			}
			out = append(out, row)
		}
		if rErr := rows.Err(); rErr != nil {
			return nil, rErr
		}
		return out, nil
	}(r.Context())
	if err != nil {
		s.writeInternalError(w, "inbox_threads_failed", "Failed to load inbox threads", err)
		return
	}

	hasMore := false
	if len(scanned) > limit {
		hasMore = true
		scanned = scanned[:limit]
	}
	nextCursor := ""
	if hasMore && len(scanned) > 0 {
		nextCursor = encodeInboxThreadCursor(scanned[len(scanned)-1])
	}

	// Resolve deferred control-message previews AFTER closing outer rows so nested queries
	// never deadlock the bounded SQLite connection pool.
	for i := range scanned {
		if !scanned[i].needsPreviewResolve {
			continue
		}
		preview, enc, resolvedRecalled := s.resolveLatestVisiblePreview(r.Context(), scanned[i].dto.AccountID, scanned[i].dto.ThreadID, preserveRecalled)
		scanned[i].dto.LastMessage = preview
		scanned[i].dto.LastMessageEncrypted = enc
		if resolvedRecalled {
			scanned[i].dto.LastMessageRecalled = true
		}
		if scanned[i].dto.LastMessageRecalled && !preserveRecalled {
			scanned[i].dto.LastMessage = ""
		}
	}

	threads := make([]inboxThreadDTO, len(scanned))
	for i, row := range scanned {
		threads[i] = row.dto
	}

	unnamedAccounts := make(map[string]struct{})
	for i := range threads {
		if dn := strings.TrimSpace(threads[i].DisplayName); dn == "" || dn == threads[i].ThreadID {
			unnamedAccounts[threads[i].AccountID] = struct{}{}
		}
	}
	for acctID := range unnamedAccounts {
		s.triggerUnnamedThreadHydrationAsync(acctID)
	}

	threadsJSON, err := json.Marshal(threads)
	if err != nil {
		s.writeInternalError(w, "inbox_marshal_failed", "Failed to encode inbox threads", err)
		return
	}
	h := sha256.New()
	_, _ = h.Write(threadsJSON)
	_, _ = h.Write([]byte{'\x00'})
	_, _ = h.Write([]byte(nextCursor))
	if hasMore {
		_, _ = h.Write([]byte{'\x01'})
	} else {
		_, _ = h.Write([]byte{'\x00'})
	}
	sum := h.Sum(nil)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if ifNoneMatchMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"threads":        jsontext.Value(threadsJSON),
		"next_cursor":    nextCursor,
		keyHasMore:       hasMore,
		"server_time_ms": time.Now().UTC().UnixMilli(),
	})
}

func (s *Server) handleGetInboxThread(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue(keyThreadID))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if threadID == "" {
		writeError(w, http.StatusBadRequest, "invalid_thread_id", "thread_id is required")
		return
	}

	preserveRecalled := s.getChatSettings(r.Context()).PreserveRecalled
	threadLabelMap := s.loadThreadLabelsIndex(r.Context(), accountID)

	row := s.db.SQL().QueryRowContext(r.Context(), inboxThreadSelectBase+`
		WHERE zc.account_id = ? AND zc.thread_id = ?
		LIMIT 1
	`, accountID, threadID)
	scanned, err := s.scanInboxThreadRow(row, preserveRecalled, threadLabelMap)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "thread_not_found", "Conversation thread not found")
		return
	}
	if err != nil {
		s.writeInternalError(w, "inbox_thread_failed", "Failed to load inbox thread", err)
		return
	}
	if scanned.needsPreviewResolve {
		preview, enc, resolvedRecalled := s.resolveLatestVisiblePreview(r.Context(), scanned.dto.AccountID, scanned.dto.ThreadID, preserveRecalled)
		scanned.dto.LastMessage = preview
		scanned.dto.LastMessageEncrypted = enc
		if resolvedRecalled {
			scanned.dto.LastMessageRecalled = true
		}
		if scanned.dto.LastMessageRecalled && !preserveRecalled {
			scanned.dto.LastMessage = ""
		}
	}
	if scanned.dto.IsHidden && strings.TrimSpace(r.Header.Get("X-Zalo-Hidden-Pin")) == "" {
		writeError(w, http.StatusForbidden, "hidden_pin_required", "Hidden chat PIN is required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"thread": scanned.dto})
}

func (s *Server) resolveLatestVisiblePreview(ctx context.Context, accountID, threadID string, preserveRecalled bool) (string, bool, bool) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT msg_type, content_text, attachments_json, is_recalled
		FROM messages
		WHERE account_id = ? AND thread_id = ? AND is_deleted_local = 0
		ORDER BY sent_at DESC
		LIMIT 15
	`, accountID, threadID)
	if err != nil {
		return "", false, false
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var mt, ct, attsJSON string
		var isRecalled int
		if rows.Scan(&mt, &ct, &attsJSON, &isRecalled) != nil {
			continue
		}
		if zalo.IsControlMessage(mt, ct) {
			continue
		}
		recalled := isRecalled == 1
		if recalled && !preserveRecalled {
			return "", false, true
		}
		if zalo.IsEncryptedMsgType(mt) || zalo.IsEncryptedE2EEPayload(ct) {
			return "", true, recalled
		}
		if zalo.IsCallMsgType(mt) || zalo.IsCallPlaceholderText(ct) {
			return "[Call]", false, recalled
		}
		cleanText, parsedAtts, enc := zalo.ParseWireContentFull(mt, []byte(ct))
		if enc {
			return "", true, recalled
		}
		preview := zalo.FormatContentPreview(cleanText, parsedAtts)
		if preview == "" && attsJSON != "" && attsJSON != "[]" {
			var atts []richMessageAttachment
			if json.Unmarshal([]byte(attsJSON), &atts) == nil && len(atts) > 0 {
				kind := atts[0].Kind
				if kind == "" {
					kind = atts[0].TypeAlt
				}
				preview = zalo.FormatContentPreview("", []zalo.AttachmentMeta{{
					Type:     kind,
					FileName: atts[0].FileName,
					URL:      atts[0].URL,
				}})
			}
		}
		return preview, false, recalled
	}
	return "", false, false
}

func (s *Server) loadThreadLabelsIndex(ctx context.Context, accountID string) map[string][]string {
	out := make(map[string][]string)
	query := `SELECT account_id, label_id, conversations_json FROM zalo_labels`
	var args []any
	if accountID != "" {
		query += ` WHERE account_id = ?`
		args = append(args, accountID)
	}
	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var aid, lid, convJSON string
		if rows.Scan(&aid, &lid, &convJSON) == nil {
			var convs []string
			if json.Unmarshal([]byte(convJSON), &convs) == nil {
				for _, tid := range convs {
					key := aid + "|" + tid
					out[key] = append(out[key], lid)
				}
			}
		}
	}
	return out
}

func (s *Server) handleListThreadMessages(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue(keyThreadID))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if threadID == "" {
		writeError(w, http.StatusBadRequest, "invalid_thread_id", "thread_id is required")
		return
	}

	q := r.URL.Query()
	limit := defaultInboxMessagesLimit
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be an integer")
			return
		}
		if parsed > 0 {
			limit = min(parsed, maxInboxMessagesLimit)
		}
	}
	var beforeSentAt, afterSentAt, aroundSentAt int64
	if rawBefore := strings.TrimSpace(q.Get("before_sent_at")); rawBefore != "" {
		parsed, err := strconv.ParseInt(rawBefore, 10, 64)
		if err != nil || parsed < 0 {
			writeError(w, http.StatusBadRequest, "invalid_before_sent_at", "before_sent_at must be a non-negative integer")
			return
		}
		beforeSentAt = parsed
	}
	if rawAfter := strings.TrimSpace(q.Get("after_sent_at")); rawAfter != "" {
		parsed, err := strconv.ParseInt(rawAfter, 10, 64)
		if err != nil || parsed < 0 {
			writeError(w, http.StatusBadRequest, "invalid_after_sent_at", "after_sent_at must be a non-negative integer")
			return
		}
		afterSentAt = parsed
	}
	if rawAround := strings.TrimSpace(q.Get("around_sent_at")); rawAround != "" {
		parsed, err := strconv.ParseInt(rawAround, 10, 64)
		if err != nil || parsed <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_around_sent_at", "around_sent_at must be a positive integer")
			return
		}
		aroundSentAt = parsed
	}
	aroundMsgID := strings.TrimSpace(q.Get("around_msg_id"))
	if (aroundSentAt > 0 || aroundMsgID != "") && (beforeSentAt > 0 || afterSentAt > 0) {
		writeError(w, http.StatusBadRequest, "invalid_pagination_params", "around_sent_at and around_msg_id cannot be combined with before_sent_at or after_sent_at")
		return
	}

	if aroundSentAt > 0 || aroundMsgID != "" {
		messages, hasMoreOlder, hasMoreNewer, anchorMsgID, err := s.loadThreadMessagesAroundDTO(r.Context(), accountID, threadID, limit, aroundSentAt, aroundMsgID)
		if errors.Is(err, errAnchorMessageNotFound) {
			writeError(w, http.StatusNotFound, "message_not_found", "Anchor message not found")
			return
		}
		if err != nil {
			s.writeInternalError(w, "messages_list_failed", "Failed to load messages", err)
			return
		}
		resp := map[string]any{
			keyMessages:      messages,
			keyHasMore:       hasMoreOlder || hasMoreNewer,
			"has_more_older": hasMoreOlder,
			"has_more_newer": hasMoreNewer,
		}
		if anchorMsgID != "" {
			resp["anchor_msg_id"] = anchorMsgID
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	messages, hasMore, err := s.loadThreadMessagesPageDTO(r.Context(), accountID, threadID, limit, beforeSentAt, afterSentAt)
	if err != nil {
		s.writeInternalError(w, "messages_list_failed", "Failed to load messages", err)
		return
	}
	hasMoreOlder := false
	hasMoreNewer := false
	if afterSentAt > 0 && beforeSentAt == 0 {
		hasMoreNewer = hasMore
	} else {
		hasMoreOlder = hasMore
	}
	writeJSON(w, http.StatusOK, map[string]any{
		keyMessages:      messages,
		keyHasMore:       hasMore,
		"has_more_older": hasMoreOlder,
		"has_more_newer": hasMoreNewer,
	})
}

type contactNameEntry struct {
	alias        string
	originalName string
	displayName  string
}

func hasResolvedActorName(c contactNameEntry, uid string) bool {
	return (c.alias != "" && c.alias != uid && c.alias != defaultOwnerSenderName) ||
		(c.displayName != "" && c.displayName != uid && c.displayName != defaultOwnerSenderName) ||
		(c.originalName != "" && c.originalName != uid && c.originalName != defaultOwnerSenderName)
}

func applyActorNamesToSender(dto map[string]any, senderUID, fallbackName string, contacts map[string]contactNameEntry) {
	if c, ok := contacts[senderUID]; ok {
		switch {
		case c.alias != "" && c.alias != senderUID && c.alias != defaultOwnerSenderName:
			dto[keySenderName] = c.alias
			dto[keySenderAlias] = c.alias
		case c.displayName != "" && c.displayName != senderUID && c.displayName != defaultOwnerSenderName:
			dto[keySenderName] = c.displayName
		case c.originalName != "" && c.originalName != senderUID && c.originalName != defaultOwnerSenderName:
			dto[keySenderName] = c.originalName
		}
		if c.originalName != "" && c.originalName != senderUID && c.originalName != defaultOwnerSenderName {
			dto[keySenderOriginalName] = c.originalName
		} else if fb := strings.TrimSpace(fallbackName); fb != "" && c.alias != "" && !strings.EqualFold(fb, c.alias) {
			dto[keySenderOriginalName] = fb
		}
	}
}

func applyContactNamesToMessage(dto map[string]any, senderUID, fallbackName string, contacts map[string]contactNameEntry) {
	applyActorNamesToSender(dto, senderUID, fallbackName, contacts)
	if rq, ok := dto["reply_quote"].(map[string]any); ok {
		qUID, _ := rq[keySenderUID].(string)
		applyActorNamesToSender(rq, strings.TrimSpace(qUID), "", contacts)
	}
}

func (s *Server) loadContactNamesForUIDs(ctx context.Context, accountID string, uids []string) map[string]contactNameEntry {
	out := make(map[string]contactNameEntry, len(uids))
	if len(uids) == 0 {
		return out
	}
	const chunkSize = 200
	queryChunk := func(chunk []string) {
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+1)
		args = append(args, accountID)
		for i, u := range chunk {
			placeholders[i] = "?"
			args = append(args, u)
		}
		rows, err := s.db.SQL().QueryContext(ctx, `
			SELECT user_id, alias, zalo_name, display_name
			FROM zalo_contacts
			WHERE account_id = ? AND user_id IN (`+strings.Join(placeholders, ",")+`)
		`, args...)
		if err != nil {
			return
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var uid, alias, zaloName, displayName string
			if rows.Scan(&uid, &alias, &zaloName, &displayName) == nil && uid != "" {
				out[uid] = contactNameEntry{
					alias:        strings.TrimSpace(alias),
					originalName: strings.TrimSpace(zaloName),
					displayName:  strings.TrimSpace(displayName),
				}
			}
		}
	}
	for chunk := range slices.Chunk(uids, chunkSize) {
		queryChunk(chunk)
	}
	return out
}

// loadActorNamesForThread resolves actor display names across:
// 1. zalo_contacts (alias > display_name > zalo_name)
// 2. zalo_group_members (preferring group_id = threadID, then account-wide)
// 3. zalo_conversations (thread_type = 'user')
func (s *Server) loadActorNamesForThread(ctx context.Context, accountID, threadID, ownUID string, uids []string) map[string]contactNameEntry {
	clean := make([]string, 0, len(uids))
	seen := make(map[string]struct{}, len(uids))
	for _, raw := range uids {
		u := strings.TrimSpace(raw)
		if u == "" || u == keySelf || (ownUID != "" && u == ownUID) {
			continue
		}
		if _, dup := seen[u]; !dup {
			seen[u] = struct{}{}
			clean = append(clean, u)
		}
	}
	out := s.loadContactNamesForUIDs(ctx, accountID, clean)
	if len(clean) == 0 || s.db == nil {
		return out
	}

	remaining := make([]string, 0, len(clean))
	for _, u := range clean {
		if !hasResolvedActorName(out[u], u) {
			remaining = append(remaining, u)
		}
	}
	if len(remaining) == 0 {
		return out
	}

	const chunkSize = 200
	queryGroupMemberChunk := func(chunk []string) {
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+2)
		args = append(args, accountID)
		for i, u := range chunk {
			placeholders[i] = "?"
			args = append(args, u)
		}
		args = append(args, threadID)
		rows, err := s.db.SQL().QueryContext(ctx, `
			SELECT user_id, display_name
			FROM zalo_group_members
			WHERE account_id = ? AND user_id IN (`+strings.Join(placeholders, ",")+`)
			  AND display_name != '' AND display_name != user_id
			ORDER BY CASE WHEN group_id = ? THEN 0 ELSE 1 END, updated_at DESC
		`, args...)
		if err != nil {
			return
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var uid, dn string
			if rows.Scan(&uid, &dn) == nil {
				uid = strings.TrimSpace(uid)
				dn = strings.TrimSpace(dn)
				if uid != "" && dn != "" && dn != uid && dn != defaultOwnerSenderName && !hasResolvedActorName(out[uid], uid) {
					entry := out[uid]
					entry.displayName = dn
					out[uid] = entry
				}
			}
		}
	}
	for chunk := range slices.Chunk(remaining, chunkSize) {
		queryGroupMemberChunk(chunk)
	}

	stillMissing := remaining[:0]
	for _, u := range remaining {
		if !hasResolvedActorName(out[u], u) {
			stillMissing = append(stillMissing, u)
		}
	}
	if len(stillMissing) == 0 {
		return out
	}

	queryConversationChunk := func(chunk []string) {
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+1)
		args = append(args, accountID)
		for i, u := range chunk {
			placeholders[i] = "?"
			args = append(args, u)
		}
		rows, err := s.db.SQL().QueryContext(ctx, `
			SELECT thread_id, display_name
			FROM zalo_conversations
			WHERE account_id = ? AND thread_id IN (`+strings.Join(placeholders, ",")+`)
			  AND thread_type = 'user' AND display_name != '' AND display_name != thread_id
		`, args...)
		if err != nil {
			return
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var uid, dn string
			if rows.Scan(&uid, &dn) == nil {
				uid = strings.TrimSpace(uid)
				dn = strings.TrimSpace(dn)
				if uid != "" && dn != "" && dn != uid && dn != defaultOwnerSenderName && !hasResolvedActorName(out[uid], uid) {
					entry := out[uid]
					entry.displayName = dn
					out[uid] = entry
				}
			}
		}
	}
	for chunk := range slices.Chunk(stillMissing, chunkSize) {
		queryConversationChunk(chunk)
	}

	return out
}

type quoteMsgAuthorFallback struct {
	senderUID  string
	senderName string
	isSelf     bool
	found      bool
}

func (s *Server) lookupQuotedMessageAuthor(ctx context.Context, accountID string, lookupID string, cache map[string]quoteMsgAuthorFallback) quoteMsgAuthorFallback {
	lookupID = strings.TrimSpace(lookupID)
	if lookupID == "" || s.db == nil {
		return quoteMsgAuthorFallback{}
	}
	if cache != nil {
		if cached, ok := cache[lookupID]; ok {
			return cached
		}
	}
	var uid, name string
	var isSelf int
	var res quoteMsgAuthorFallback
	if err := s.db.SQL().QueryRowContext(ctx, `
		SELECT sender_uid, sender_name, is_self
		FROM messages
		WHERE account_id = ? AND (zalo_msg_id = ? OR cli_msg_id = ? OR id = ?)
		ORDER BY sent_at DESC
		LIMIT 1
	`, accountID, lookupID, lookupID, lookupID).Scan(&uid, &name, &isSelf); err == nil {
		res = quoteMsgAuthorFallback{
			senderUID:  strings.TrimSpace(uid),
			senderName: strings.TrimSpace(name),
			isSelf:     isSelf == 1,
			found:      true,
		}
	}
	if cache != nil {
		cache[lookupID] = res
	}
	return res
}

func (s *Server) enrichQuoteAuthor(ctx context.Context, accountID, threadID, ownUID string, dto map[string]any, actorNames map[string]contactNameEntry, quoteCache map[string]quoteMsgAuthorFallback) {
	rq, ok := dto["reply_quote"].(map[string]any)
	if !ok {
		return
	}
	qUID, _ := rq[keySenderUID].(string)
	qUID = strings.TrimSpace(qUID)
	isSelfVal, _ := rq["is_self"].(bool)
	isSelfQuote := isSelfVal || qUID == keySelf || (ownUID != "" && qUID == ownUID)

	if rawName, _ := rq[keySenderName].(string); strings.TrimSpace(rawName) == "" ||
		strings.TrimSpace(rawName) == qUID || strings.TrimSpace(rawName) == defaultOwnerSenderName {
		delete(rq, keySenderName)
	} else {
		rq[keySenderName] = strings.TrimSpace(rawName)
	}

	if isSelfQuote {
		rq["is_self"] = true
		return
	}

	if qUID != "" && hasResolvedActorName(actorNames[qUID], qUID) {
		applyActorNamesToSender(rq, qUID, "", actorNames)
		return
	}

	// Level 4: messages quote fallback by message ID (zalo_msg_id / cli_msg_id / id).
	var qFallback quoteMsgAuthorFallback
	for _, candID := range []string{
		func() string { v, _ := rq["msg_id"].(string); return v }(),
		func() string { v, _ := rq[keyCliMsgID].(string); return v }(),
		func() string { v, _ := dto["reply_to_msg_id"].(string); return v }(),
	} {
		candID = strings.TrimSpace(candID)
		if candID == "" {
			continue
		}
		if res := s.lookupQuotedMessageAuthor(ctx, accountID, candID, quoteCache); res.found {
			qFallback = res
			break
		}
	}
	if qFallback.found {
		if qFallback.isSelf || qFallback.senderUID == keySelf || (ownUID != "" && qFallback.senderUID == ownUID) {
			rq["is_self"] = true
			if curName, _ := rq[keySenderName].(string); curName == defaultOwnerSenderName || curName == qUID || curName == qFallback.senderUID {
				delete(rq, keySenderName)
			}
			return
		}
		if qUID == "" && qFallback.senderUID != "" {
			qUID = qFallback.senderUID
			rq[keySenderUID] = qUID
			if !hasResolvedActorName(actorNames[qUID], qUID) {
				if resolved := s.loadActorNamesForThread(ctx, accountID, threadID, ownUID, []string{qUID}); len(resolved) > 0 {
					if actorNames == nil {
						actorNames = resolved
					} else if entry, ok := resolved[qUID]; ok {
						actorNames[qUID] = entry
					}
				}
			}
			if hasResolvedActorName(actorNames[qUID], qUID) {
				applyActorNamesToSender(rq, qUID, "", actorNames)
				return
			}
		}
		if curName, _ := rq[keySenderName].(string); curName == "" &&
			qFallback.senderName != "" &&
			qFallback.senderName != qFallback.senderUID &&
			qFallback.senderName != qUID &&
			qFallback.senderName != defaultOwnerSenderName {
			rq[keySenderName] = qFallback.senderName
			return
		}
	}

	// Secondary Level 4 fallback: latest message from the same sender_uid in this account.
	if curName, _ := rq[keySenderName].(string); curName == "" && qUID != "" && s.db != nil {
		var senderName string
		if err := s.db.SQL().QueryRowContext(ctx, `
			SELECT sender_name
			FROM messages
			WHERE account_id = ? AND sender_uid = ? AND is_self = 0
			  AND sender_name != '' AND sender_name != sender_uid AND sender_name != 'Owner'
			ORDER BY sent_at DESC
			LIMIT 1
		`, accountID, qUID).Scan(&senderName); err == nil {
			if sn := strings.TrimSpace(senderName); sn != "" && sn != qUID && sn != defaultOwnerSenderName {
				rq[keySenderName] = sn
			}
		}
	}
}

type rawThreadMsgRow struct {
	id, aid, tid, zMsgID, cliMsgID, senderUID, senderName string
	msgType, contentText, mediaExtract                    string
	isSelf, isBot, isRecalled, recallPreserved            int
	isDeletedLocal, isPinned                              int
	sentAt, recalledAt, ttlMs                             int64
	recalledBy                                            string
	urgency                                               int
	replyToMsgID, replyQuoteJSON, mentionsJSON            string
	stylesJSON, attsJSON, rawMetaJSON, reactsJSON         string
	deliveryStatus, seenByJSON                            string
	effectivePinned                                       bool
}

func (s *Server) queryThreadMessagesRaw(ctx context.Context, accountID, threadID string, limit int, beforeSentAt, afterSentAt int64, pinnedBoardMsgIDs, pinnedBoardCliIDs, pinnedBoardTitles map[string]struct{}) ([]rawThreadMsgRow, []string, []string, bool, error) {
	baseSelect := `
		SELECT id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
		       msg_type, content_text, media_extract, is_self, is_bot_sent, sent_at,
		       reply_to_msg_id, reply_quote_json, mentions_json, styles_json,
		       attachments_json, raw_meta_json, reactions_json,
		       is_recalled, recalled_at, recalled_by, recall_preserved,
		       is_deleted_local, is_pinned, delivery_status, seen_by_json, ttl_ms, urgency
		FROM messages
		WHERE account_id = ? AND thread_id = ? AND is_deleted_local = 0
	`
	args := []any{accountID, threadID}
	isAfterAsc := afterSentAt > 0 && beforeSentAt == 0
	var fullQuery string
	if isAfterAsc {
		fullQuery = baseSelect + ` AND sent_at > ? ORDER BY sent_at ASC, id ASC LIMIT ?`
		args = append(args, afterSentAt, limit+1)
	} else {
		innerQuery := baseSelect
		if beforeSentAt > 0 {
			innerQuery += ` AND sent_at < ?`
			args = append(args, beforeSentAt)
		}
		if afterSentAt > 0 {
			innerQuery += ` AND sent_at > ?`
			args = append(args, afterSentAt)
		}
		innerQuery += ` ORDER BY sent_at DESC, id DESC LIMIT ?`
		args = append(args, limit+1)
		fullQuery = `SELECT * FROM (` + innerQuery + `) ORDER BY sent_at ASC, id ASC`
	}

	rows, err := s.db.SQL().QueryContext(ctx, fullQuery, args...)
	if err != nil {
		return nil, nil, nil, false, err
	}
	defer func() { _ = rows.Close() }()

	rawMsgs := make([]rawThreadMsgRow, 0, min(limit+1, 64))
	for rows.Next() {
		var r rawThreadMsgRow
		if err := rows.Scan(
			&r.id, &r.aid, &r.tid, &r.zMsgID, &r.cliMsgID, &r.senderUID, &r.senderName,
			&r.msgType, &r.contentText, &r.mediaExtract, &r.isSelf, &r.isBot, &r.sentAt,
			&r.replyToMsgID, &r.replyQuoteJSON, &r.mentionsJSON, &r.stylesJSON,
			&r.attsJSON, &r.rawMetaJSON, &r.reactsJSON,
			&r.isRecalled, &r.recalledAt, &r.recalledBy, &r.recallPreserved,
			&r.isDeletedLocal, &r.isPinned, &r.deliveryStatus, &r.seenByJSON, &r.ttlMs, &r.urgency,
		); err != nil {
			return nil, nil, nil, false, err
		}
		if zalo.IsControlMessage(r.msgType, r.contentText) {
			continue
		}
		effectivePinned := r.isPinned == 1
		if !effectivePinned {
			if r.zMsgID != "" {
				_, effectivePinned = pinnedBoardMsgIDs[r.zMsgID]
			}
			if !effectivePinned && r.cliMsgID != "" {
				_, effectivePinned = pinnedBoardCliIDs[r.cliMsgID]
			}
			if !effectivePinned && r.id != "" {
				_, effectivePinned = pinnedBoardMsgIDs[r.id]
			}
			if !effectivePinned {
				if trimmed := strings.TrimSpace(r.contentText); trimmed != "" {
					_, effectivePinned = pinnedBoardTitles[trimmed]
				}
			}
		}
		r.effectivePinned = effectivePinned
		rawMsgs = append(rawMsgs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, false, err
	}

	hasMore := false
	if len(rawMsgs) > limit {
		hasMore = true
		if isAfterAsc {
			rawMsgs = rawMsgs[:limit]
		} else {
			rawMsgs = rawMsgs[len(rawMsgs)-limit:]
		}
	}

	msgIDs := make([]string, len(rawMsgs))
	uidSet := make(map[string]struct{}, 16)
	uidList := make([]string, 0, 16)
	addUID := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if _, dup := uidSet[u]; !dup {
			uidSet[u] = struct{}{}
			uidList = append(uidList, u)
		}
	}
	for i, r := range rawMsgs {
		msgIDs[i] = r.id
		if r.isSelf == 0 {
			addUID(r.senderUID)
		}
		if r.replyQuoteJSON != "" && r.replyQuoteJSON != "{}" {
			var rq struct {
				SenderUID string `json:"sender_uid"`
			}
			if json.Unmarshal([]byte(r.replyQuoteJSON), &rq) == nil && rq.SenderUID != "" {
				addUID(rq.SenderUID)
			}
		}
	}
	return rawMsgs, msgIDs, uidList, hasMore, nil
}

func (s *Server) loadThreadMessagesDTO(ctx context.Context, accountID, threadID string, limit int, beforeSentAt int64) ([]map[string]any, error) {
	msgs, _, err := s.loadThreadMessagesPageDTO(ctx, accountID, threadID, limit, beforeSentAt, 0)
	return msgs, err
}

var errAnchorMessageNotFound = errors.New("anchor message not found")

func scanRawThreadMsgRow(rows *sql.Rows, pinnedBoardMsgIDs, pinnedBoardCliIDs, pinnedBoardTitles map[string]struct{}) (rawThreadMsgRow, bool, error) {
	var r rawThreadMsgRow
	if err := rows.Scan(
		&r.id, &r.aid, &r.tid, &r.zMsgID, &r.cliMsgID, &r.senderUID, &r.senderName,
		&r.msgType, &r.contentText, &r.mediaExtract, &r.isSelf, &r.isBot, &r.sentAt,
		&r.replyToMsgID, &r.replyQuoteJSON, &r.mentionsJSON, &r.stylesJSON,
		&r.attsJSON, &r.rawMetaJSON, &r.reactsJSON,
		&r.isRecalled, &r.recalledAt, &r.recalledBy, &r.recallPreserved,
		&r.isDeletedLocal, &r.isPinned, &r.deliveryStatus, &r.seenByJSON, &r.ttlMs, &r.urgency,
	); err != nil {
		return rawThreadMsgRow{}, false, err
	}
	if zalo.IsControlMessage(r.msgType, r.contentText) {
		return rawThreadMsgRow{}, false, nil
	}
	effectivePinned := r.isPinned == 1
	if !effectivePinned {
		if r.zMsgID != "" {
			_, effectivePinned = pinnedBoardMsgIDs[r.zMsgID]
		}
		if !effectivePinned && r.cliMsgID != "" {
			_, effectivePinned = pinnedBoardCliIDs[r.cliMsgID]
		}
		if !effectivePinned && r.id != "" {
			_, effectivePinned = pinnedBoardMsgIDs[r.id]
		}
		if !effectivePinned {
			if trimmed := strings.TrimSpace(r.contentText); trimmed != "" {
				_, effectivePinned = pinnedBoardTitles[trimmed]
			}
		}
	}
	r.effectivePinned = effectivePinned
	return r, true, nil
}

func collectRawMsgMetadata(rawMsgs []rawThreadMsgRow) ([]string, []string) {
	msgIDs := make([]string, len(rawMsgs))
	uidSet := make(map[string]struct{}, 16)
	uidList := make([]string, 0, 16)
	addUID := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if _, dup := uidSet[u]; !dup {
			uidSet[u] = struct{}{}
			uidList = append(uidList, u)
		}
	}
	for i, r := range rawMsgs {
		msgIDs[i] = r.id
		if r.isSelf == 0 {
			addUID(r.senderUID)
		}
		if r.replyQuoteJSON != "" && r.replyQuoteJSON != "{}" {
			var rq struct {
				SenderUID string `json:"sender_uid"`
			}
			if json.Unmarshal([]byte(r.replyQuoteJSON), &rq) == nil && rq.SenderUID != "" {
				addUID(rq.SenderUID)
			}
		}
	}
	return msgIDs, uidList
}

func (s *Server) buildThreadMessageDTOs(ctx context.Context, accountID, threadID, ownUID string, rawMsgs []rawThreadMsgRow, msgIDs, uidList []string) []map[string]any {
	blobLookup := s.batchLoadMessageBlobs(ctx, accountID, msgIDs)
	contactNames := s.loadActorNamesForThread(ctx, accountID, threadID, ownUID, uidList)
	quoteCache := make(map[string]quoteMsgAuthorFallback)
	messages := make([]map[string]any, len(rawMsgs))
	for i, r := range rawMsgs {
		dto := s.buildMessageDTO(
			r.id, r.aid, r.tid, r.zMsgID, r.cliMsgID, r.senderUID, r.senderName, r.msgType, r.contentText, r.mediaExtract,
			r.isSelf == 1, r.isBot == 1, r.sentAt, r.replyToMsgID, r.replyQuoteJSON, r.mentionsJSON, r.stylesJSON,
			r.attsJSON, r.rawMetaJSON, r.reactsJSON,
			r.isRecalled == 1, r.recalledAt, r.recalledBy, r.recallPreserved == 1,
			r.isDeletedLocal == 1, r.effectivePinned,
			r.deliveryStatus, r.seenByJSON, r.ttlMs, r.urgency, ownUID, blobLookup[r.id],
		)
		if r.isSelf == 0 {
			applyActorNamesToSender(dto, r.senderUID, r.senderName, contactNames)
		}
		if _, hasRQ := dto["reply_quote"]; hasRQ {
			s.enrichQuoteAuthor(ctx, accountID, threadID, ownUID, dto, contactNames, quoteCache)
		}
		messages[i] = dto
	}
	return messages
}

func (s *Server) loadThreadMessagesPageDTO(ctx context.Context, accountID, threadID string, limit int, beforeSentAt, afterSentAt int64) ([]map[string]any, bool, error) {
	if limit <= 0 || limit > maxInboxMessagesLimit {
		limit = defaultInboxMessagesLimit
	}
	var ownUID string
	_ = s.db.SQL().QueryRowContext(ctx, `SELECT COALESCE(zalo_uid, '') FROM zalo_accounts WHERE id = ?`, accountID).Scan(&ownUID)

	pinnedBoardMsgIDs, pinnedBoardCliIDs, pinnedBoardTitles := s.loadPinnedBoardMatchers(ctx, accountID, threadID)
	rawMsgs, msgIDs, uidList, hasMore, err := s.queryThreadMessagesRaw(ctx, accountID, threadID, limit, beforeSentAt, afterSentAt, pinnedBoardMsgIDs, pinnedBoardCliIDs, pinnedBoardTitles)
	if err != nil {
		return nil, false, err
	}
	return s.buildThreadMessageDTOs(ctx, accountID, threadID, ownUID, rawMsgs, msgIDs, uidList), hasMore, nil
}

func (s *Server) loadThreadMessagesAroundDTO(ctx context.Context, accountID, threadID string, limit int, aroundSentAt int64, aroundMsgID string) ([]map[string]any, bool, bool, string, error) {
	if limit <= 0 || limit > maxInboxMessagesLimit {
		limit = defaultInboxMessagesLimit
	}

	var (
		anchorSentAt int64
		anchorID     string
		anchorOutID  string
	)
	if aroundMsgID != "" {
		var id, zMsgID, msgType, contentText string
		var sentAt int64
		err := s.db.SQL().QueryRowContext(ctx, `
			SELECT id, zalo_msg_id, sent_at, msg_type, content_text
			FROM messages
			WHERE account_id = ? AND thread_id = ? AND is_deleted_local = 0
			  AND (id = ? OR zalo_msg_id = ? OR cli_msg_id = ?)
			ORDER BY sent_at DESC, id DESC
			LIMIT 1
		`, accountID, threadID, aroundMsgID, aroundMsgID, aroundMsgID).Scan(&id, &zMsgID, &sentAt, &msgType, &contentText)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && zalo.IsControlMessage(msgType, contentText)) {
			return nil, false, false, "", errAnchorMessageNotFound
		}
		if err != nil {
			return nil, false, false, "", err
		}
		anchorSentAt = sentAt
		anchorID = id
		anchorOutID = firstNonEmptyStr(strings.TrimSpace(zMsgID), id)
	} else {
		resolveAnchor := func(predicate, order string) (int64, string, string, bool, error) {
			rows, err := s.db.SQL().QueryContext(ctx, `
				SELECT id, zalo_msg_id, sent_at, msg_type, content_text
				FROM messages
				WHERE account_id = ? AND thread_id = ? AND is_deleted_local = 0 AND `+predicate+`
				ORDER BY `+order+`
				LIMIT 16
			`, accountID, threadID, aroundSentAt)
			if err != nil {
				return 0, "", "", false, err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var id, zMsgID, mt, ct string
				var ts int64
				if scanErr := rows.Scan(&id, &zMsgID, &ts, &mt, &ct); scanErr != nil {
					return 0, "", "", false, scanErr
				}
				if zalo.IsControlMessage(mt, ct) {
					continue
				}
				return ts, id, firstNonEmptyStr(strings.TrimSpace(zMsgID), id), true, nil
			}
			return 0, "", "", false, rows.Err()
		}
		ts, id, outID, found, err := resolveAnchor("sent_at >= ?", "sent_at ASC, id ASC")
		if err != nil {
			return nil, false, false, "", err
		}
		if !found {
			ts, id, outID, found, err = resolveAnchor("sent_at < ?", "sent_at DESC, id DESC")
			if err != nil {
				return nil, false, false, "", err
			}
		}
		if !found {
			return []map[string]any{}, false, false, "", nil
		}
		anchorSentAt = ts
		anchorID = id
		anchorOutID = outID
	}

	pinnedBoardMsgIDs, pinnedBoardCliIDs, pinnedBoardTitles := s.loadPinnedBoardMatchers(ctx, accountID, threadID)
	const baseSelect = `
		SELECT id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
		       msg_type, content_text, media_extract, is_self, is_bot_sent, sent_at,
		       reply_to_msg_id, reply_quote_json, mentions_json, styles_json,
		       attachments_json, raw_meta_json, reactions_json,
		       is_recalled, recalled_at, recalled_by, recall_preserved,
		       is_deleted_local, is_pinned, delivery_status, seen_by_json, ttl_ms, urgency
		FROM messages
		WHERE account_id = ? AND thread_id = ? AND is_deleted_local = 0
	`
	queryPartition := func(predicate, order string, want int) ([]rawThreadMsgRow, bool, error) {
		fetchLimit := want + 17
		rows, err := s.db.SQL().QueryContext(ctx,
			baseSelect+` AND `+predicate+` ORDER BY `+order+` LIMIT ?`,
			accountID, threadID, anchorSentAt, anchorSentAt, anchorID, fetchLimit,
		)
		if err != nil {
			return nil, false, err
		}
		defer func() { _ = rows.Close() }()

		out := make([]rawThreadMsgRow, 0, min(want+1, 64))
		hasMore := false
		for rows.Next() {
			r, keep, scanErr := scanRawThreadMsgRow(rows, pinnedBoardMsgIDs, pinnedBoardCliIDs, pinnedBoardTitles)
			if scanErr != nil {
				return nil, false, scanErr
			}
			if !keep {
				continue
			}
			if len(out) >= want {
				hasMore = true
				break
			}
			out = append(out, r)
		}
		if err := rows.Err(); err != nil {
			return nil, false, err
		}
		return out, hasMore, nil
	}

	half := max(1, (limit+1)/2)
	newerLimit := max(0, limit-half)

	olderDesc, hasMoreOlder, err := queryPartition(`(sent_at < ? OR (sent_at = ? AND id <= ?))`, `sent_at DESC, id DESC`, half)
	if err != nil {
		return nil, false, false, "", err
	}
	newerAsc, hasMoreNewer, err := queryPartition(`(sent_at > ? OR (sent_at = ? AND id > ?))`, `sent_at ASC, id ASC`, newerLimit)
	if err != nil {
		return nil, false, false, "", err
	}

	slices.Reverse(olderDesc)
	rawMsgs := make([]rawThreadMsgRow, 0, len(olderDesc)+len(newerAsc))
	rawMsgs = append(rawMsgs, olderDesc...)
	rawMsgs = append(rawMsgs, newerAsc...)

	var ownUID string
	_ = s.db.SQL().QueryRowContext(ctx, `SELECT COALESCE(zalo_uid, '') FROM zalo_accounts WHERE id = ?`, accountID).Scan(&ownUID)

	msgIDs, uidList := collectRawMsgMetadata(rawMsgs)
	messages := s.buildThreadMessageDTOs(ctx, accountID, threadID, ownUID, rawMsgs, msgIDs, uidList)
	return messages, hasMoreOlder, hasMoreNewer, anchorOutID, nil
}

func (s *Server) loadPinnedBoardMatchers(ctx context.Context, accountID, threadID string) (msgIDs, cliIDs, titles map[string]struct{}) {
	msgIDs = make(map[string]struct{})
	cliIDs = make(map[string]struct{})
	titles = make(map[string]struct{})
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT board_id, board_type, title, payload_json
		FROM zalo_boards
		WHERE account_id = ? AND thread_id = ? AND (is_pinned = 1 OR board_type = 'pinned_msg')
	`, accountID, threadID)
	if err != nil {
		return msgIDs, cliIDs, titles
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var bid, btype, btitle, pjson string
		if rows.Scan(&bid, &btype, &btitle, &pjson) != nil {
			continue
		}
		var p struct {
			MsgID       string `json:"msg_id"`
			GlobalMsgID string `json:"global_msg_id"`
			CliMsgID    string `json:"cli_msg_id"`
			RowID       string `json:"row_id"`
		}
		hasLinkedID := false
		if pjson != "" && pjson != "{}" && json.Unmarshal([]byte(pjson), &p) == nil {
			for _, id := range []string{p.MsgID, p.GlobalMsgID, p.RowID} {
				if id = strings.TrimSpace(id); id != "" && id != "0" {
					msgIDs[id] = struct{}{}
					hasLinkedID = true
				}
			}
			if cid := strings.TrimSpace(p.CliMsgID); cid != "" && cid != "0" {
				cliIDs[cid] = struct{}{}
				hasLinkedID = true
			}
		}
		if !hasLinkedID && (btype == "pinned_msg" || btype == keyNote) {
			if t := strings.TrimSpace(btitle); t != "" {
				titles[t] = struct{}{}
			}
		}
	}
	return msgIDs, cliIDs, titles
}

func (s *Server) buildMessageDTO(
	id, accountID, threadID, zaloMsgID, cliMsgID, senderUID, senderName, msgType, contentText, mediaExtract string,
	isSelf, isBotSent bool,
	sentAt int64,
	replyToMsgID, replyQuoteJSON, mentionsJSON, stylesJSON, attsJSON, rawMetaJSON, reactsJSON string,
	isRecalled bool,
	recalledAt int64,
	recalledBy string,
	recallPreserved, isDeletedLocal, isPinned bool,
	deliveryStatus, seenByJSON string,
	ttlMs int64,
	urgency int,
	ownUID string,
	blobRefs messageBlobLookup,
) map[string]any {
	isEncrypted := zalo.IsEncryptedMsgType(msgType) || zalo.IsEncryptedE2EEPayload(contentText)
	if isEncrypted {
		msgType = zalo.MsgTypeE2EE
		contentText = ""
	}
	dto := map[string]any{
		"id":              id,
		paramAccountID:    accountID,
		keyThreadID:       threadID,
		keyZaloMsgID:      zaloMsgID,
		"zalo_cli_msg_id": cliMsgID,
		keySenderUID:      senderUID,
		keySenderName:     senderName,
		"msg_type":        msgType,
		"content_text":    contentText,
		"media_extract":   mediaExtract,
		"is_self":         isSelf,
		"is_bot_sent":     isBotSent,
		"sent_at":         sentAt,
		keyIsRecalled:     isRecalled,
		keyIsDeletedLocal: isDeletedLocal,
		keyIsPinned:       isPinned,
		"delivery_status": deliveryStatus,
		"ttl_ms":          ttlMs,
		"urgency":         urgency,
	}
	if isRecalled {
		if recalledAt > 0 {
			dto["recalled_at"] = recalledAt
		}
		if recalledBy != "" {
			dto["recalled_by"] = recalledBy
		}
		if recallPreserved {
			dto["recall_preserved"] = true
		}
	}
	if isEncrypted {
		dto[keyIsEncrypted] = true
	}
	if replyToMsgID != "" {
		dto["reply_to_msg_id"] = replyToMsgID
	}
	if replyQuoteJSON != "" && replyQuoteJSON != "{}" {
		var rq map[string]any
		if json.Unmarshal([]byte(replyQuoteJSON), &rq) == nil && len(rq) > 0 {
			if qText, ok := rq["text"].(string); ok && qText != "" {
				cleanQText, qEncrypted := zalo.SanitizeQuoteText(qText)
				if qEncrypted {
					rq["text"] = ""
					rq[keyIsEncrypted] = true
				} else if cleanQText != qText {
					rq["text"] = cleanQText
				}
			}
			dto["reply_quote"] = rq
		}
	}
	if mentionsJSON != "" && mentionsJSON != "[]" {
		var mentions []map[string]any
		if json.Unmarshal([]byte(mentionsJSON), &mentions) == nil && len(mentions) > 0 {
			dto["mentions"] = mentions
		}
	}
	if stylesJSON != "" && stylesJSON != "[]" {
		var styles []map[string]any
		if json.Unmarshal([]byte(stylesJSON), &styles) == nil && len(styles) > 0 {
			dto["styles"] = styles
		}
	}

	if !isEncrypted {
		rawAttSource := attsJSON
		if rawAttSource == "" || rawAttSource == "[]" {
			rawAttSource = rawMetaJSON
		}
		var atts []richMessageAttachment
		if rawAttSource != "" && rawAttSource != "[]" {
			if json.Unmarshal([]byte(rawAttSource), &atts) != nil {
				atts = nil
			}
		}
		// Self-heal legacy or Sync v2/Cloud rows whose content_text stored a raw Zalo media/sticker JSON envelope
		// (including E2EE JSON objects whose fields carry Signal ciphertexts).
		if trimmedContent := strings.TrimSpace(contentText); strings.HasPrefix(trimmedContent, "{") ||
			strings.HasPrefix(trimmedContent, "\"{") ||
			strings.HasPrefix(trimmedContent, "[") ||
			strings.HasPrefix(trimmedContent, "\"[") {
			cleanText, parsedAtts, parsedEncrypted := zalo.ParseWireContentFull(msgType, []byte(trimmedContent))
			if parsedEncrypted {
				dto["msg_type"] = zalo.MsgTypeE2EE
				dto["content_text"] = ""
				dto[keyIsEncrypted] = true
				atts = nil
			} else if len(parsedAtts) > 0 || cleanText != trimmedContent {
				dto["content_text"] = cleanText
				if len(atts) == 0 && len(parsedAtts) > 0 {
					atts = attachmentMetasToRich(parsedAtts)
				}
			}
		} else if zalo.IsCallPlaceholderText(trimmedContent) || (zalo.IsCallMsgType(msgType) && len(atts) == 0) {
			// Self-heal legacy call log rows persisted with literal "sendBubbleMessage" / "sendGroupCallMessage" content_text.
			dto["content_text"] = ""
			dto["is_self"] = false
			if len(atts) == 0 {
				callAtt := zalo.SynthesizeCallAttachment(msgType, "")
				atts = []richMessageAttachment{{
					Kind:       callAtt.Type,
					DurationMs: callAtt.Duration,
					Payload:    callAtt.Payload,
				}}
			}
		}
		if len(atts) > 0 {
			for i := range atts {
				if atts[i].Kind == "" {
					atts[i].Kind = atts[i].TypeAlt
				}
				atts[i].TypeAlt = ""
				if atts[i].MIME == "" {
					atts[i].MIME = atts[i].MIMEAlt
				}
				atts[i].MIMEAlt = ""
				if atts[i].DurationMs == 0 {
					atts[i].DurationMs = atts[i].DurationAlt
				}
				atts[i].DurationAlt = 0
				selfHealAttachment(msgType, &atts[i])
				switch strings.ToLower(strings.TrimSpace(atts[i].Kind)) {
				case "":
					atts[i].Kind = keyFile
				case "voice":
					atts[i].Kind = kindAudio
				case kindPhoto:
					atts[i].Kind = kindImage
				case "call":
					atts[i].Kind = "call"
					dir, _ := atts[i].Payload["direction"].(string)
					if dir != "outgoing" {
						dto["is_self"] = false
					}
				case kindSticker:
					atts[i].Kind = kindSticker
					if atts[i].URL == "" && atts[i].ThumbURL == "" && atts[i].StickerID > 0 {
						canonicalURL := api.StickerWebpURL(atts[i].StickerID)
						atts[i].URL = canonicalURL
						atts[i].ThumbURL = canonicalURL
					}
					if atts[i].Width == 0 {
						atts[i].Width = 130
					}
					if atts[i].Height == 0 {
						atts[i].Height = 130
					}
				}
				var ref attachmentBlobRef
				if blobRefs != nil {
					ref = blobRefs[i]
				}
				if atts[i].Kind == keyLink && atts[i].ThumbURL != "" {
					if ref.ThumbStatus != "" {
						atts[i].ArchiveStatus = ref.ThumbStatus
					}
				} else if ref.PrimaryStatus != "" {
					atts[i].ArchiveStatus = ref.PrimaryStatus
				}
				primaryBid := ""
				staticBid := ""
				if ref.PrimaryStatus == blobStatusStored {
					primaryBid = ref.PrimaryBlobID
					staticBid = ref.StaticStickerBlob
				}
				thumbBid := ""
				thumbStaticBid := ""
				if atts[i].Kind == kindSticker && (atts[i].ThumbURL == "" || atts[i].ThumbURL == atts[i].URL || ref.StaticStickerBlob != "") {
					if ref.PrimaryStatus == blobStatusStored {
						thumbBid = ref.PrimaryBlobID
						thumbStaticBid = ref.StaticStickerBlob
					}
				} else if ref.ThumbStatus == blobStatusStored {
					thumbBid = ref.ThumbBlobID
				}
				if atts[i].URL != "" && atts[i].Kind != kindLocation && atts[i].Kind != keyLink {
					if atts[i].Kind == kindSticker {
						atts[i].URL = s.signMediaURLWithBlobs(accountID, atts[i].URL, primaryBid, staticBid, false, atts[i].DurationMs)
					} else {
						atts[i].URL = s.signMediaURLWithBlobs(accountID, atts[i].URL, primaryBid, "", atts[i].Kind == keyFile, 0)
					}
				}
				if atts[i].ThumbURL != "" {
					if atts[i].Kind == kindSticker {
						atts[i].ThumbURL = s.signMediaURLWithBlobs(accountID, atts[i].ThumbURL, thumbBid, thumbStaticBid, false, atts[i].DurationMs)
					} else {
						atts[i].ThumbURL = s.signMediaURLWithBlobs(accountID, atts[i].ThumbURL, thumbBid, "", false, 0)
					}
				}
			}
			dto["attachments"] = atts
		}
	}
	if reacts := groupStoredReactions(reactsJSON, ownUID); len(reacts) > 0 {
		dto["reactions"] = reacts
	}
	if seenByJSON != "" && seenByJSON != "[]" {
		var seenRaw []struct {
			UID string `json:"uid"`
		}
		if json.Unmarshal([]byte(seenByJSON), &seenRaw) == nil && len(seenRaw) > 0 {
			uids := make([]string, 0, len(seenRaw))
			for _, se := range seenRaw {
				if se.UID != "" {
					uids = append(uids, se.UID)
				}
			}
			if len(uids) > 0 {
				dto["seen_by"] = uids
			}
		} else {
			var uids []string
			if json.Unmarshal([]byte(seenByJSON), &uids) == nil && len(uids) > 0 {
				dto["seen_by"] = uids
			}
		}
	}
	return dto
}

func attachmentMetasToRich(parsedAtts []zalo.AttachmentMeta) []richMessageAttachment {
	out := make([]richMessageAttachment, 0, len(parsedAtts))
	for _, pa := range parsedAtts {
		out = append(out, richMessageAttachment{
			Kind:       pa.Type,
			URL:        pa.URL,
			ThumbURL:   pa.ThumbURL,
			FileName:   pa.FileName,
			FileSize:   pa.FileSize,
			MIME:       pa.MIME,
			Width:      pa.Width,
			Height:     pa.Height,
			DurationMs: pa.Duration,
			Title:      pa.FileName,
			Href:       pa.URL,
			StickerID:  pa.StickerID,
			StickerCat: pa.StickerCat,
			Payload:    pa.Payload,
		})
	}
	return out
}

func payloadStringVal(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if m == nil {
			continue
		}
		if v, ok := m[k]; ok && v != nil {
			switch tv := v.(type) {
			case string:
				if s := strings.TrimSpace(tv); s != "" {
					return s
				}
			case float64:
				return strconv.FormatInt(int64(tv), 10)
			case int64:
				return strconv.FormatInt(tv, 10)
			case int:
				return strconv.Itoa(tv)
			}
		}
	}
	return ""
}

func payloadBoolVal(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if m == nil {
			continue
		}
		if v, ok := m[k]; ok && v != nil {
			switch tv := v.(type) {
			case bool:
				return tv
			case float64:
				return tv != 0
			case int:
				return tv != 0
			case string:
				if strings.EqualFold(strings.TrimSpace(tv), "true") || strings.TrimSpace(tv) == "1" {
					return true
				}
			}
		}
	}
	return false
}

func payloadFloatVal(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if m == nil {
			continue
		}
		if v, ok := m[k]; ok && v != nil {
			switch tv := v.(type) {
			case float64:
				return tv
			case int:
				return float64(tv)
			case int64:
				return float64(tv)
			case string:
				if f, err := strconv.ParseFloat(strings.TrimSpace(tv), 64); err == nil {
					return f
				}
			}
		}
	}
	return 0
}

func isASCIIUIDDigits(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 6 || len(s) > 24 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isCardWireAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "recommened.user", "recommend.user", "recommended.user",
		"recommender.user", "recommender.userinfo", "recommender.biz",
		"recommender.user.qr", "recommender.phone", "show.profile":
		return true
	default:
		return false
	}
}

func isCardWireMsgType(msgType string) bool {
	switch strings.ToLower(strings.TrimSpace(msgType)) {
	case "chat.contact", "chat.vcard", "chat.card", "share.contact", "chat.ecard":
		return true
	default:
		return false
	}
}

func selfHealAttachment(msgType string, att *richMessageAttachment) {
	if att == nil {
		return
	}
	// Check if any text/URL field contains a raw JSON wire envelope.
	for _, cand := range []string{att.Href, att.URL, att.Title, att.Description, att.FileName} {
		trimmed := strings.TrimSpace(cand)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "\"{") || strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "\"[") {
			if _, parsed, enc := zalo.ParseWireContentFull(msgType, []byte(trimmed)); !enc && len(parsed) > 0 {
				pa := parsed[0]
				att.Kind = pa.Type
				if pa.URL != "" {
					att.URL = pa.URL
					att.Href = pa.URL
				}
				if pa.ThumbURL != "" {
					att.ThumbURL = pa.ThumbURL
				}
				if pa.FileName != "" {
					att.FileName = pa.FileName
					att.Title = pa.FileName
				}
				if len(pa.Payload) > 0 {
					att.Payload = pa.Payload
				}
				break
			}
		}
	}

	lowKind := strings.ToLower(strings.TrimSpace(att.Kind))
	lowMsgType := strings.ToLower(strings.TrimSpace(msgType))
	action := payloadStringVal(att.Payload, "action")

	// Extract legacy contact card fields if Description carried JSON or UID.
	var descUID, descPhone, descQR, descName string
	var descBiz bool
	if trimmedDesc := strings.TrimSpace(att.Description); strings.HasPrefix(trimmedDesc, "{") {
		var d map[string]any
		if json.Unmarshal([]byte(trimmedDesc), &d) == nil {
			descUID = payloadStringVal(d, "contactUid", "contact_uid", "userId", "user_id", "uid", "id")
			descPhone = payloadStringVal(d, "phone", "phoneNumber", "phone_number")
			descQR = payloadStringVal(d, "qrCodeUrl", "qr_code_url", "qrUrl")
			descName = payloadStringVal(d, "displayName", "display_name", "dName", "zaloName", "title")
			descBiz = payloadBoolVal(d, "isBusiness", "is_business", "isBiz")
		}
	} else if isASCIIUIDDigits(trimmedDesc) {
		descUID = trimmedDesc
	}

	uid := payloadStringVal(att.Payload, keyUserID, "contactUid", "contact_uid", "uid")
	if uid == "" {
		uid = descUID
	}
	qrFromPayload := payloadStringVal(att.Payload, "qr_code_url", "qrCodeUrl", "qrUrl")
	if qrFromPayload == "" {
		qrFromPayload = descQR
	}
	linkCand := strings.TrimSpace(att.URL)
	if linkCand == "" {
		linkCand = strings.TrimSpace(att.Href)
	}
	isQRLink := strings.Contains(strings.ToLower(linkCand), "zaloapp.com/qr") ||
		strings.Contains(strings.ToLower(linkCand), "/qr/")

	isCard := lowKind == kindCard ||
		isCardWireMsgType(lowMsgType) ||
		isCardWireAction(action) ||
		((lowKind == keyLink || lowKind == kindImage || lowKind == kindPhoto || lowKind == "") &&
			(qrFromPayload != "" || isQRLink || (uid != "" && (lowMsgType == "chat.recommended" || descUID != "" || isCardWireAction(action)))))

	if isCard {
		att.Kind = kindCard
		displayName := payloadStringVal(att.Payload, keyDisplayName, "displayName", "dName", "zaloName")
		if displayName == "" {
			displayName = descName
		}
		if displayName == "" {
			displayName = strings.TrimSpace(att.Title)
		}
		if displayName == "" {
			displayName = strings.TrimSpace(att.FileName)
		}
		if displayName == "" {
			displayName = uid
		}
		phone := payloadStringVal(att.Payload, keyPhoneNumber, "phoneNumber", "phone")
		if phone == "" {
			phone = descPhone
		}
		qrURL := qrFromPayload
		if qrURL == "" && (isQRLink || (lowKind != kindImage && lowKind != kindPhoto)) {
			qrURL = linkCand
		}
		thumb := strings.TrimSpace(att.ThumbURL)
		if thumb == "" {
			thumb = payloadStringVal(att.Payload, keyAvatarURL, "avatarUrl", "avatar", "thumb")
		}
		if thumb == "" && (lowKind == kindImage || lowKind == kindPhoto) && !isQRLink && linkCand != "" {
			thumb = linkCand
		}
		isBiz := payloadBoolVal(att.Payload, keyIsBusiness, "isBusiness", "isBiz") || descBiz

		att.Title = displayName
		if att.FileName == "" {
			att.FileName = displayName
		}
		att.URL = qrURL
		if thumb != "" {
			att.ThumbURL = thumb
		}
		att.Payload = map[string]any{
			keyUserID:      uid,
			keyDisplayName: displayName,
			keyPhoneNumber: phone,
			"qr_code_url":  qrURL,
			keyIsBusiness:  isBiz,
		}
		return
	}

	if lowKind == kindBankCard ||
		strings.EqualFold(action, actionZinstantBankCard) ||
		payloadStringVal(att.Payload, keyBankBin, keyBin, keyBankNumber, "numAccBank") != "" {
		att.Kind = kindBankCard
		var parsedPayload map[string]any
		var parsedTitle string
		if strings.EqualFold(action, actionZinstantBankCard) ||
			strings.Contains(att.Title, "<") ||
			strings.Contains(att.Description, "<") {
			env := map[string]any{
				keyAction:      action,
				keyTitle:       att.Title,
				keyDescription: att.Description,
			}
			if action == "" {
				env[keyAction] = actionZinstantBankCard
			}
			if len(att.Payload) > 0 {
				if rawParams, ok := att.Payload["params"]; ok && rawParams != nil {
					env["params"] = rawParams
				} else if b, err := json.Marshal(att.Payload); err == nil {
					env["params"] = string(b)
				}
			}
			if envBytes, err := json.Marshal(env); err == nil {
				if _, parsed, _ := zalo.ParseWireContentFull("chat.recommended", envBytes); len(parsed) > 0 && parsed[0].Type == kindBankCard {
					parsedPayload = parsed[0].Payload
					parsedTitle = strings.TrimSpace(parsed[0].FileName)
				}
			}
		}

		bin := payloadStringVal(parsedPayload, keyBankBin, keyBin)
		if bin == "" {
			bin = payloadStringVal(att.Payload, keyBankBin, keyBin, "binBank")
		}
		bankName := payloadStringVal(parsedPayload, keyBankName)
		if bankName == "" {
			bankName = payloadStringVal(att.Payload, keyBankName, "bankName")
		}
		if bankName == "" && bin != "" {
			if info, ok := api.VietnamBankBINs[bin]; ok {
				bankName = info.ShortName
				if bankName == "" {
					bankName = info.Name
				}
			}
		}
		if bankName == "" && parsedTitle != "" {
			bankName = parsedTitle
		}
		if bankName == "" && !strings.Contains(att.FileName, "<") {
			bankName = strings.TrimSpace(att.FileName)
		}
		bankNum := payloadStringVal(parsedPayload, keyBankNumber)
		if bankNum == "" {
			bankNum = payloadStringVal(att.Payload, keyBankNumber, "bankNumber", "numAccBank")
		}
		holder := payloadStringVal(parsedPayload, keyHolderName)
		if holder == "" {
			holder = payloadStringVal(att.Payload, keyHolderName, "holderName", "nameAcc", "nameAccBank")
		}
		if holder == "" && !strings.Contains(att.Title, "<") {
			holder = strings.TrimSpace(att.Title)
		}
		if strings.Contains(att.Title, "<") || att.Title == "" {
			if bankName != "" {
				att.Title = bankName
			} else {
				att.Title = holder
			}
		}
		if strings.Contains(att.FileName, "<") || att.FileName == "" {
			att.FileName = bankName
		}
		if strings.Contains(att.Description, "<") {
			att.Description = ""
		}
		nextPayload := map[string]any{
			keyBankBin:    bin,
			keyBin:        bin,
			keyBankName:   bankName,
			keyBankNumber: bankNum,
			keyHolderName: holder,
		}
		if amt, ok := parsedPayload["amount"]; ok && amt != nil {
			nextPayload["amount"] = amt
		} else if amt, ok := att.Payload["amount"]; ok && amt != nil {
			nextPayload["amount"] = amt
		}
		if n := payloadStringVal(parsedPayload, keyNote); n != "" {
			nextPayload[keyNote] = n
		} else if n := payloadStringVal(att.Payload, keyNote); n != "" {
			nextPayload[keyNote] = n
		}
		att.Payload = nextPayload
		return
	}

	if lowKind == kindLocation || lowMsgType == "chat.location.new" {
		att.Kind = kindLocation
		lat := payloadFloatVal(att.Payload, "latitude", "lat")
		lon := payloadFloatVal(att.Payload, "longitude", "lon", "lng")
		addr := payloadStringVal(att.Payload, "address")
		if addr == "" {
			addr = strings.TrimSpace(att.Description)
		}
		locTitle := payloadStringVal(att.Payload, keyTitle, keyName)
		if locTitle == "" {
			locTitle = strings.TrimSpace(att.Title)
		}
		if locTitle == "" {
			locTitle = strings.TrimSpace(att.FileName)
		}
		if locTitle == "" {
			locTitle = addr
		}
		if locTitle == "" {
			locTitle = "Location"
		}
		att.Title = locTitle
		if att.FileName == "" {
			att.FileName = locTitle
		}
		if att.URL == "" && (lat != 0 || lon != 0) {
			att.URL = fmt.Sprintf("https://maps.google.com/?q=%.6f,%.6f", lat, lon)
		}
		att.Payload = map[string]any{
			"latitude":  lat,
			"longitude": lon,
			"address":   addr,
			keyTitle:    locTitle,
		}
		return
	}

	if lowKind == "unsupported" || lowMsgType == "chat.webcontent" || lowMsgType == "chat.webcontent.v2" {
		att.Kind = "unsupported"
		safeTitle := payloadStringVal(att.Payload, keyTitle)
		if safeTitle == "" {
			safeTitle = strings.TrimSpace(att.Title)
		}
		if safeTitle == "" {
			safeTitle = strings.TrimSpace(att.FileName)
		}
		lowTitle := strings.ToLower(safeTitle)
		if lowTitle == "chat.webcontent" || lowTitle == "chat.webcontent.v2" || strings.EqualFold(safeTitle, msgType) {
			safeTitle = ""
		}
		att.Title = safeTitle
		att.FileName = safeTitle
		nextPayload := map[string]any{}
		if safeTitle != "" {
			nextPayload[keyTitle] = safeTitle
		}
		att.Payload = nextPayload
	}
}

func groupStoredReactions(reactsJSON, ownUID string) []reactionSummaryDTO {
	if reactsJSON == "" || reactsJSON == "[]" {
		return nil
	}
	var raw []struct {
		UID  string `json:"uid"`
		Icon string `json:"icon"`
	}
	if err := json.Unmarshal([]byte(reactsJSON), &raw); err != nil || len(raw) == 0 {
		return nil
	}
	order := make([]string, 0, len(raw))
	byIcon := make(map[string]*reactionSummaryDTO)
	for _, r := range raw {
		if r.Icon == "" {
			continue
		}
		ent, ok := byIcon[r.Icon]
		if !ok {
			ent = &reactionSummaryDTO{RIcon: r.Icon}
			byIcon[r.Icon] = ent
			order = append(order, r.Icon)
		}
		ent.Count++
		if r.UID != "" {
			ent.SenderUIDs = append(ent.SenderUIDs, r.UID)
			if r.UID == keySelf || (ownUID != "" && r.UID == ownUID) {
				ent.BySelf = true
			}
		}
	}
	out := make([]reactionSummaryDTO, 0, len(order))
	for _, icon := range order {
		out = append(out, *byIcon[icon])
	}
	return out
}

func (s *Server) handleSendThreadMessage(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue(keyThreadID))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	var req struct {
		Text        string                  `json:"text"`
		ClientMsgID string                  `json:"client_msg_id"`
		QuoteMsgID  string                  `json:"quote_msg_id"`
		Mentions    []zalo.Mention          `json:"mentions"`
		Styles      []zalo.TextStyle        `json:"styles"`
		Urgency     int                     `json:"urgency"`
		TTLMs       int64                   `json:"ttl_ms"`
		Attachments []richMessageAttachment `json:"attachments"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" && len(req.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "empty_text", "Message text or attachment is required")
		return
	}

	scope, _, err := s.policyEng.GetScope(r.Context(), accountID, threadID, threadTypeUser)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_scope", err.Error())
		return
	}
	threadType := s.resolveThreadType(r.Context(), accountID, threadID, scope.ThreadType)

	urgencyStr := ""
	switch req.Urgency {
	case 1:
		urgencyStr = "important"
	case 2:
		urgencyStr = "urgent"
	}

	var uploadedAtts []zalo.AttachmentUpload
	var mediaAtts []richMessageAttachment
	for _, att := range req.Attachments {
		switch att.Kind {
		case kindVideo, kindAudio, kindGIF, keyLink:
			mediaAtts = append(mediaAtts, att)
		default:
			rawURL := s.unwrapMediaURL(accountID, att.URL)
			fileID := strings.TrimSpace(att.FileID)
			if fileID == "" {
				fileID = strings.TrimSpace(att.ID)
			}
			if rawURL == "" && fileID == "" {
				writeError(w, http.StatusBadRequest, "invalid_attachment", "Attachment URL or file_id is required")
				return
			}
			fileType := keyFile
			if att.Kind == "image" {
				fileType = "image"
			}
			uploadedAtts = append(uploadedAtts, zalo.AttachmentUpload{
				FileName: att.FileName,
				FileURL:  rawURL,
				FileID:   fileID,
				FileType: fileType,
				FileSize: att.FileSize,
				Width:    att.Width,
				Height:   att.Height,
			})
		}
	}

	var zaloMsgID string
	var zaloCliMsgID string
	switch {
	case text != "" && len(req.Styles) == 0 && req.TTLMs == 0 && len(uploadedAtts) == 0:
		zaloCliMsgID = strings.TrimSpace(req.ClientMsgID)
		if !isNumericASCII(zaloCliMsgID) {
			zaloCliMsgID = strconv.FormatInt(time.Now().UTC().UnixMilli(), 10)
		}
		zaloMsgID, err = s.zaloMgr.SendText(r.Context(), accountID, zalo.SendTextRequest{
			ThreadID:    threadID,
			ThreadType:  threadType,
			Text:        text,
			ClientMsgID: zaloCliMsgID,
			QuoteMsgID:  req.QuoteMsgID,
			Mentions:    req.Mentions,
			Urgency:     urgencyStr,
		})
		if err != nil {
			writeError(w, http.StatusBadGateway, "zalo_send_failed", err.Error())
			return
		}
	case text != "" || len(uploadedAtts) > 0:
		res, sendErr := s.zaloMgr.SendMessage(r.Context(), accountID, zalo.SendMessageRequest{
			ThreadID:    threadID,
			ThreadType:  threadType,
			Text:        text,
			Styles:      req.Styles,
			QuoteMsgID:  req.QuoteMsgID,
			Mentions:    req.Mentions,
			Urgency:     urgencyStr,
			TTL:         req.TTLMs,
			Attachments: uploadedAtts,
		})
		if sendErr != nil {
			writeError(w, http.StatusBadGateway, "zalo_send_failed", sendErr.Error())
			return
		}
		zaloMsgID = res.MsgID
	}

	for _, att := range mediaAtts {
		rawURL := s.unwrapMediaURL(accountID, att.URL)
		rawThumb := s.unwrapMediaURL(accountID, att.ThumbURL)
		var mid string
		var sendErr error
		switch att.Kind {
		case kindVideo:
			mid, sendErr = s.zaloMgr.SendVideo(r.Context(), accountID, zalo.SendVideoRequest{
				ThreadID:   threadID,
				ThreadType: threadType,
				VideoURL:   rawURL,
				ThumbURL:   rawThumb,
				DurationMs: att.DurationMs,
				Width:      att.Width,
				Height:     att.Height,
				FileSize:   att.FileSize,
				FileName:   att.FileName,
				TTL:        req.TTLMs,
			})
		case kindAudio:
			mid, sendErr = s.zaloMgr.SendVoiceWithOptions(r.Context(), accountID, zalo.SendVoiceRequest{
				ThreadID:   threadID,
				ThreadType: threadType,
				VoiceURL:   rawURL,
				FileSize:   att.FileSize,
				TTL:        int(req.TTLMs),
			})
		case kindGIF, keyLink:
			href := rawURL
			if att.Href != "" {
				href = att.Href
			}
			mid, sendErr = s.zaloMgr.SendLinkWithOptions(r.Context(), accountID, zalo.SendLinkRequest{
				ThreadID:   threadID,
				ThreadType: threadType,
				URL:        href,
				Title:      att.Title,
				Desc:       att.Description,
				ThumbURL:   rawThumb,
				TTL:        req.TTLMs,
			})
		}
		if sendErr != nil {
			writeError(w, http.StatusBadGateway, "zalo_send_failed", sendErr.Error())
			return
		}
		if zaloMsgID == "" && mid != "" {
			zaloMsgID = mid
		}
	}

	msgType := keyText
	if text == "" && len(req.Attachments) > 0 {
		msgType = req.Attachments[0].Kind
	}

	dto := s.persistAndBroadcastOutboundMessageWithClientID(
		r.Context(),
		accountID,
		threadID,
		threadType,
		zaloMsgID,
		req.ClientMsgID,
		msgType,
		text,
		req.QuoteMsgID,
		req.Mentions,
		req.Styles,
		req.Attachments,
		req.TTLMs,
		req.Urgency,
		scope.Mode != policy.ModeIgnore,
	)
	if zaloCliMsgID != "" && zaloMsgID != "" && isNumericASCII(zaloCliMsgID) {
		_, _ = s.db.SQL().ExecContext(r.Context(), `
			UPDATE messages
			SET cli_msg_id = ?
			WHERE account_id = ? AND zalo_msg_id = ? AND (cli_msg_id = '' OR cli_msg_id = zalo_msg_id)
		`, zaloCliMsgID, accountID, zaloMsgID)
	}

	respPayload := map[string]any{keyMessage: dto}
	if scope.Mode == policy.ModeAutonomous && scope.TakeoverCooldownMinutes > 0 {
		dur := time.Duration(scope.TakeoverCooldownMinutes) * time.Minute
		if takeoverUntil, takeoverErr := s.policyEng.TriggerTakeover(r.Context(), accountID, threadID, threadType, dur); takeoverErr == nil {
			respPayload[keyTakeoverUntil] = takeoverUntil
			if s.wsHub != nil {
				s.wsHub.Broadcast(ai.RealtimeEvent{
					Type:      eventScopesUpdated,
					AccountID: accountID,
					Timestamp: time.Now().UTC().UnixMilli(),
					Payload: map[string]any{
						paramAccountID:   accountID,
						keyThreadID:      threadID,
						"mode":           string(scope.Mode),
						keyTakeoverUntil: takeoverUntil,
					},
				})
			}
		} else {
			s.logger.Warn("failed to trigger takeover cooldown after manual message", paramAccountID, accountID, keyThreadID, threadID, "error", takeoverErr)
		}
	}
	writeJSON(w, http.StatusCreated, respPayload)
}

func isNumericASCII(s string) bool {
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

func (s *Server) persistAndBroadcastOutboundMessage(
	ctx context.Context,
	accountID, threadID, threadType, zaloMsgID, msgType, contentText string,
	attachments []richMessageAttachment,
	ttlMs int64,
	allowFTS bool,
) map[string]any {
	return s.persistAndBroadcastOutboundMessageWithClientID(
		ctx, accountID, threadID, threadType, zaloMsgID, "", msgType, contentText, "",
		nil, nil, attachments, ttlMs, 0, allowFTS,
	)
}

func (s *Server) persistAndBroadcastOutboundMessageWithClientID(
	ctx context.Context,
	accountID, threadID, threadType, zaloMsgID, clientMsgID, msgType, contentText, quoteMsgID string,
	mentions []zalo.Mention,
	styles []zalo.TextStyle,
	attachments []richMessageAttachment,
	ttlMs int64,
	urgency int,
	allowFTS bool,
) map[string]any {
	if zaloMsgID == "" {
		zaloMsgID = "manual-" + newUUIDv7()
	}
	if msgType == "" {
		msgType = keyText
	}
	msgID := newUUIDv7()
	now := time.Now().UTC()
	sentAt := now.UnixMilli()

	// Unwrap any signed proxy URLs before storing in SQLite.
	cleanAtts := make([]richMessageAttachment, len(attachments))
	for i, a := range attachments {
		cleanAtts[i] = a
		if a.URL != "" {
			cleanAtts[i].URL = s.unwrapMediaURL(accountID, a.URL)
		}
		if a.ThumbURL != "" {
			cleanAtts[i].ThumbURL = s.unwrapMediaURL(accountID, a.ThumbURL)
		}
	}
	attsJSON := "[]"
	if len(cleanAtts) > 0 {
		if b, err := json.Marshal(cleanAtts); err == nil {
			attsJSON = string(b)
		}
	}
	mentionsJSON := "[]"
	if len(mentions) > 0 {
		if b, err := json.Marshal(mentions); err == nil {
			mentionsJSON = string(b)
		}
	}
	stylesJSON := "[]"
	if len(styles) > 0 {
		if b, err := json.Marshal(styles); err == nil {
			stylesJSON = string(b)
		}
	}

	replyQuoteJSON := "{}"
	var quoteSenderUID string
	if quoteMsgID != "" {
		var qSender, qSenderName, qText string
		var qIsSelf int
		var qTs int64
		if err := s.db.SQL().QueryRowContext(ctx, `
			SELECT sender_uid, sender_name, is_self, content_text, sent_at
			FROM messages
			WHERE account_id = ? AND (zalo_msg_id = ? OR cli_msg_id = ? OR id = ?)
			ORDER BY sent_at DESC
			LIMIT 1
		`, accountID, quoteMsgID, quoteMsgID, quoteMsgID).Scan(&qSender, &qSenderName, &qIsSelf, &qText, &qTs); err == nil {
			quoteSenderUID = strings.TrimSpace(qSender)
			qName := strings.TrimSpace(qSenderName)
			qMap := map[string]any{
				"msg_id":     quoteMsgID,
				keySenderUID: quoteSenderUID,
				keyText:      qText,
				"ts":         qTs,
			}
			if qIsSelf == 1 {
				qMap["is_self"] = true
			}
			if qName != "" && qName != quoteSenderUID && qName != defaultOwnerSenderName {
				qMap[keySenderName] = qName
			}
			if b, mErr := json.Marshal(qMap); mErr == nil {
				replyQuoteJSON = string(b)
			}
		}
	}

	effectiveCliMsgID := strings.TrimSpace(clientMsgID)
	if !isNumericASCII(effectiveCliMsgID) {
		effectiveCliMsgID = zaloMsgID
	}

	res, err := s.db.SQL().ExecContext(ctx, `
		INSERT INTO messages (
			id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
			msg_type, content_text, raw_meta_json, is_self, is_bot_sent, sent_at, created_at,
			reply_to_msg_id, reply_quote_json, mentions_json, styles_json, attachments_json,
			delivery_status, ttl_ms, urgency
		) VALUES (?, ?, ?, ?, ?, 'self', 'Owner', ?, ?, ?, 1, 0, ?, ?, ?, ?, ?, ?, ?, 'sent', ?, ?)
		ON CONFLICT(account_id, zalo_msg_id) DO NOTHING
	`, msgID, accountID, threadID, zaloMsgID, effectiveCliMsgID, msgType, contentText, attsJSON, sentAt, now.Unix(),
		quoteMsgID, replyQuoteJSON, mentionsJSON, stylesJSON, attsJSON, ttlMs, urgency)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			if allowFTS && strings.TrimSpace(contentText) != "" {
				_ = storage.InsertMessageFTS(ctx, s.db.SQL(), msgID, accountID, threadID, contentText, "")
			}
			if !zalo.IsEncryptedMsgType(msgType) && !zalo.IsEncryptedE2EEPayload(contentText) && !zalo.IsControlMessage(msgType, contentText) {
				if searchDoc := storage.BuildInboxSearchDocument(contentText, "", attsJSON); searchDoc != "" {
					_ = storage.InsertInboxMessageFTS(ctx, s.db.SQL(), msgID, accountID, threadID, searchDoc)
				}
			}
			if s.mediaArchiver != nil && len(cleanAtts) > 0 {
				archiveAtts := make([]zalo.AttachmentMeta, 0, len(cleanAtts))
				for _, ca := range cleanAtts {
					kind := ca.Kind
					if kind == "" {
						kind = ca.TypeAlt
					}
					mimeType := ca.MIME
					if mimeType == "" {
						mimeType = ca.MIMEAlt
					}
					dur := ca.DurationMs
					if dur == 0 {
						dur = ca.DurationAlt
					}
					archiveAtts = append(archiveAtts, zalo.AttachmentMeta{
						Type:       kind,
						URL:        ca.URL,
						ThumbURL:   ca.ThumbURL,
						FileName:   ca.FileName,
						FileSize:   ca.FileSize,
						MIME:       mimeType,
						Width:      ca.Width,
						Height:     ca.Height,
						Duration:   dur,
						StickerID:  ca.StickerID,
						StickerCat: ca.StickerCat,
						Payload:    ca.Payload,
					})
				}
				s.mediaArchiver.EnqueueMessageMediaWithContext(ctx, zalo.MediaArchiveRequest{
					AccountID:   accountID,
					ThreadID:    threadID,
					MessageID:   msgID,
					Attachments: archiveAtts,
				})
			}
			s.db.MarkDirty()
		}
	}

	preview := contentText
	if preview == "" {
		preview = "[" + msgType + "]"
	}
	if len([]rune(preview)) > 160 {
		preview = string([]rune(preview)[:160])
	}
	_, _ = s.db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_conversations (
			account_id, thread_id, thread_type, last_msg_id, last_cli_msg_id,
			last_sender_uid, last_msg_type, last_msg_preview, last_msg_at, last_message_recalled, updated_at
		) VALUES (?, ?, ?, ?, ?, 'self', ?, ?, ?, 0, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET
			last_msg_id = excluded.last_msg_id,
			last_cli_msg_id = excluded.last_cli_msg_id,
			last_sender_uid = 'self',
			last_msg_type = CASE WHEN excluded.last_msg_at >= zalo_conversations.last_msg_at THEN excluded.last_msg_type ELSE zalo_conversations.last_msg_type END,
			last_msg_preview = excluded.last_msg_preview,
			last_message_recalled = CASE
				WHEN excluded.last_msg_at > zalo_conversations.last_msg_at THEN 0
				ELSE zalo_conversations.last_message_recalled
			END,
			last_msg_at = MAX(zalo_conversations.last_msg_at, excluded.last_msg_at),
			updated_at = excluded.updated_at
	`, accountID, threadID, threadType, zaloMsgID, zaloMsgID, msgType, preview, sentAt, now.Unix())
	s.db.MarkDirty()

	var ownUID string
	_ = s.db.SQL().QueryRowContext(ctx, `SELECT COALESCE(zalo_uid, '') FROM zalo_accounts WHERE id = ?`, accountID).Scan(&ownUID)

	blobLookup := s.batchLoadMessageBlobs(ctx, accountID, []string{msgID})
	dto := s.buildMessageDTO(
		msgID, accountID, threadID, zaloMsgID, zaloMsgID, keySelf, defaultOwnerSenderName, msgType, contentText, "",
		true, false, sentAt, quoteMsgID, replyQuoteJSON, mentionsJSON, stylesJSON,
		attsJSON, attsJSON, "[]", false, 0, "", false, false, false, "sent", "[]", ttlMs, urgency, ownUID, blobLookup[msgID],
	)
	if _, hasRQ := dto["reply_quote"]; hasRQ {
		var actorNames map[string]contactNameEntry
		if quoteSenderUID != "" {
			actorNames = s.loadActorNamesForThread(ctx, accountID, threadID, ownUID, []string{quoteSenderUID})
		}
		s.enrichQuoteAuthor(ctx, accountID, threadID, ownUID, dto, actorNames, nil)
	}
	if cleanClientMsgID := strings.TrimSpace(clientMsgID); cleanClientMsgID != "" {
		dto["client_msg_id"] = cleanClientMsgID
	}
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "zalo.message",
		AccountID: accountID,
		Timestamp: sentAt,
		Payload:   dto,
	})
	return dto
}

// --- Approval Queue ---

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get(paramAccountID))
	threadID := strings.TrimSpace(r.URL.Query().Get(keyThreadID))
	status := strings.TrimSpace(r.URL.Query().Get(keyStatus))
	if status == "" {
		status = "pending"
	}
	items, err := s.approvals.ListFiltered(r.Context(), accountID, threadID, status)
	if err != nil {
		s.writeInternalError(w, "approvals_list_failed", "Failed to load approvals", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": items})
}

func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		EditedText string `json:"edited_text"`
	}
	if body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1)); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	} else if int64(len(body)) > maxJSONBodyBytes {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body too large")
		return
	} else if len(strings.TrimSpace(string(body))) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}

	item, err := s.approvals.Approve(r.Context(), id, "webui:admin", req.EditedText)
	if err != nil {
		switch {
		case errors.Is(err, approval.ErrApprovalNotFound):
			writeError(w, http.StatusNotFound, "approval_not_found", err.Error())
		case errors.Is(err, approval.ErrAlreadyResolved):
			writeError(w, http.StatusConflict, "approval_already_resolved", err.Error())
		case errors.Is(err, approval.ErrDigestMismatch):
			writeError(w, http.StatusConflict, "approval_digest_mismatch", err.Error())
		default:
			writeError(w, http.StatusBadRequest, "approval_failed", err.Error())
		}
		return
	}
	s.recordAudit(r.Context(), "approval.approved", item.AccountID, "Approved "+item.ShortCode+" ("+item.ActionType+")")
	writeJSON(w, http.StatusOK, map[string]any{"approval": item})
}

func (s *Server) handleReject(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	item, err := s.approvals.Reject(r.Context(), id, "webui:admin")
	if err != nil {
		switch {
		case errors.Is(err, approval.ErrApprovalNotFound):
			writeError(w, http.StatusNotFound, "approval_not_found", err.Error())
		case errors.Is(err, approval.ErrAlreadyResolved):
			writeError(w, http.StatusConflict, "approval_already_resolved", err.Error())
		default:
			writeError(w, http.StatusBadRequest, "reject_failed", err.Error())
		}
		return
	}
	s.recordAudit(r.Context(), "approval.rejected", item.AccountID, "Rejected "+item.ShortCode)
	writeJSON(w, http.StatusOK, map[string]any{"approval": item})
}

func (s *Server) handleDeleteApproval(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	item, err := s.approvals.Delete(r.Context(), id)
	if err != nil {
		if errors.Is(err, approval.ErrApprovalNotFound) {
			writeError(w, http.StatusNotFound, "approval_not_found", err.Error())
			return
		}
		s.writeInternalError(w, "approval_delete_failed", "Failed to delete approval", err)
		return
	}
	s.recordAudit(r.Context(), "approval.deleted", item.AccountID, "Deleted approval "+item.ShortCode)
	w.WriteHeader(http.StatusNoContent)
}

const (
	maxBulkApprovalIDs = 200
	maxBulkTaskIDs     = 500
	actionDelete       = "delete"
)

func (s *Server) handleBulkApprovals(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string   `json:"action"`
		IDs    []string `json:"ids"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "empty_ids", "At least one approval ID is required")
		return
	}
	if len(req.IDs) > maxBulkApprovalIDs {
		writeError(w, http.StatusBadRequest, "too_many_ids", fmt.Sprintf("At most %d approval IDs may be processed per request", maxBulkApprovalIDs))
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	var res approval.BulkResult
	switch action {
	case "reject":
		res = s.approvals.BulkReject(r.Context(), req.IDs, "webui:admin")
		s.recordAudit(r.Context(), "approval.bulk_rejected", "", fmt.Sprintf("Bulk rejected %d approvals (%d failed)", len(res.Succeeded), len(res.Failed)))
	case actionDelete:
		res = s.approvals.BulkDelete(r.Context(), req.IDs)
		s.recordAudit(r.Context(), "approval.bulk_deleted", "", fmt.Sprintf("Bulk deleted %d approvals (%d failed)", len(res.Succeeded), len(res.Failed)))
	case "approve":
		res = s.approvals.BulkApprove(r.Context(), req.IDs, "webui:admin")
		s.recordAudit(r.Context(), "approval.bulk_approved", "", fmt.Sprintf("Bulk approved %d approvals (%d failed)", len(res.Succeeded), len(res.Failed)))
	default:
		writeError(w, http.StatusBadRequest, "invalid_action", "action must be 'approve', 'reject', or 'delete'")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Task Hub ---

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get(paramAccountID))
	tasks, err := s.tasks.ListTasks(r.Context(), accountID)
	if err != nil {
		s.writeInternalError(w, "tasks_list_failed", "Failed to load tasks", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	t, err := s.tasks.GetTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, task.ErrTaskNotFound) {
			writeError(w, http.StatusNotFound, "task_not_found", err.Error())
			return
		}
		s.writeInternalError(w, "task_get_failed", "Failed to load task", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyTask: t})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccountID      string `json:"account_id"`
		Title          string `json:"title"`
		Description    string `json:"description"`
		Priority       string `json:"priority"`
		Visibility     string `json:"visibility"`
		DueAt          int64  `json:"due_at"`
		SourceThreadID string `json:"source_thread_id"`
		SyncToZalo     bool   `json:"sync_to_zalo"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	created, err := s.tasks.CreateTask(r.Context(), task.CreateInput{
		AccountID:      req.AccountID,
		Title:          req.Title,
		Description:    req.Description,
		Priority:       req.Priority,
		Visibility:     req.Visibility,
		DueAt:          req.DueAt,
		SourceThreadID: req.SourceThreadID,
		AuthorRole:     keyOwner,
		SyncToZalo:     req.SyncToZalo,
	})
	if err != nil {
		if errors.Is(err, task.ErrInvalidTask) {
			writeError(w, http.StatusBadRequest, "invalid_task", err.Error())
			return
		}
		s.writeInternalError(w, "task_create_failed", "Failed to create task", err)
		return
	}
	resp := map[string]any{keyTask: created}
	if created.ZaloSyncFallback {
		resp["zalo_sync_fallback"] = true
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
		Status      *string `json:"status"`
		ProgressPct *int    `json:"progress_pct"`
		Priority    *string `json:"priority"`
		Visibility  *string `json:"visibility"`
		DueAt       *int64  `json:"due_at"`
		Note        *string `json:"note"`
		SyncToZalo  bool    `json:"sync_to_zalo"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := s.tasks.UpdateTask(r.Context(), id, task.UpdateInput{
		Title:       req.Title,
		Description: req.Description,
		Status:      req.Status,
		ProgressPct: req.ProgressPct,
		Priority:    req.Priority,
		Visibility:  req.Visibility,
		DueAt:       req.DueAt,
		Note:        req.Note,
		AuthorRole:  keyOwner,
		SyncToZalo:  req.SyncToZalo,
	})
	if err != nil {
		switch {
		case errors.Is(err, task.ErrTaskNotFound):
			writeError(w, http.StatusNotFound, "task_not_found", err.Error())
		case errors.Is(err, task.ErrInvalidTask):
			writeError(w, http.StatusBadRequest, "invalid_task", err.Error())
		default:
			s.writeInternalError(w, "task_update_failed", "Failed to update task", err)
		}
		return
	}
	resp := map[string]any{keyTask: updated}
	if updated.ZaloSyncFallback {
		resp["zalo_sync_fallback"] = true
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSyncTaskToZalo(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	synced, err := s.tasks.SyncTaskToZalo(r.Context(), id)
	if err != nil {
		if errors.Is(err, task.ErrTaskNotFound) {
			writeError(w, http.StatusNotFound, "task_not_found", err.Error())
			return
		}
		s.writeZaloDomainError(w, "task_sync_zalo_failed", err)
		return
	}
	resp := map[string]any{
		keyTask:              synced,
		"zalo_sync_fallback": synced.ZaloSyncFallback,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.tasks.DeleteTask(r.Context(), id); err != nil {
		if errors.Is(err, task.ErrTaskNotFound) {
			writeError(w, http.StatusNotFound, "task_not_found", err.Error())
			return
		}
		s.writeInternalError(w, "task_delete_failed", "Failed to delete task", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleBulkTasks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action   string   `json:"action"`
		IDs      []string `json:"ids"`
		Status   *string  `json:"status"`
		Priority *string  `json:"priority"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "empty_ids", "At least one task ID is required")
		return
	}
	if len(req.IDs) > maxBulkTaskIDs {
		writeError(w, http.StatusBadRequest, "too_many_ids", fmt.Sprintf("At most %d task IDs may be processed per request", maxBulkTaskIDs))
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case actionDelete:
		res := s.tasks.BulkDelete(r.Context(), req.IDs)
		s.recordAudit(r.Context(), "task.bulk_deleted", "", fmt.Sprintf("Bulk deleted %d tasks (%d failed)", len(res.Succeeded), len(res.Failed)))
		writeJSON(w, http.StatusOK, res)
	case "update_status":
		if req.Status == nil || strings.TrimSpace(*req.Status) == "" {
			writeError(w, http.StatusBadRequest, "invalid_task", "status is required for update_status")
			return
		}
		res, err := s.tasks.BulkUpdate(r.Context(), req.IDs, task.UpdateInput{
			Status:     req.Status,
			AuthorRole: keyOwner,
		})
		if err != nil {
			if errors.Is(err, task.ErrInvalidTask) {
				writeError(w, http.StatusBadRequest, "invalid_task", err.Error())
				return
			}
			s.writeInternalError(w, "task_bulk_update_failed", "Failed to update tasks", err)
			return
		}
		s.recordAudit(r.Context(), "task.bulk_updated", "", fmt.Sprintf("Bulk updated status to %s on %d tasks (%d failed)", strings.TrimSpace(*req.Status), len(res.Succeeded), len(res.Failed)))
		writeJSON(w, http.StatusOK, res)
	case "update_priority":
		if req.Priority == nil || strings.TrimSpace(*req.Priority) == "" {
			writeError(w, http.StatusBadRequest, "invalid_task", "priority is required for update_priority")
			return
		}
		res, err := s.tasks.BulkUpdate(r.Context(), req.IDs, task.UpdateInput{
			Priority:   req.Priority,
			AuthorRole: keyOwner,
		})
		if err != nil {
			if errors.Is(err, task.ErrInvalidTask) {
				writeError(w, http.StatusBadRequest, "invalid_task", err.Error())
				return
			}
			s.writeInternalError(w, "task_bulk_update_failed", "Failed to update tasks", err)
			return
		}
		s.recordAudit(r.Context(), "task.bulk_updated", "", fmt.Sprintf("Bulk updated priority to %s on %d tasks (%d failed)", strings.TrimSpace(*req.Priority), len(res.Succeeded), len(res.Failed)))
		writeJSON(w, http.StatusOK, res)
	default:
		writeError(w, http.StatusBadRequest, "invalid_action", "action must be 'delete', 'update_status', or 'update_priority'")
	}
}

// --- Knowledge Base & Assistant Studio ---

func (s *Server) handleListKBDocuments(w http.ResponseWriter, r *http.Request) {
	docs, err := s.agent.ListKBDocuments(r.Context())
	if err != nil {
		s.writeInternalError(w, "kb_list_failed", "Failed to load knowledge base documents", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
}

func (s *Server) handleCreateKBDocument(w http.ResponseWriter, r *http.Request) {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxMultipartBytes)
		if err := r.ParseMultipartForm(maxMultipartBytes); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_multipart", err.Error())
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		file, hdr, err := r.FormFile(keyFile)
		if err != nil {
			writeError(w, http.StatusBadRequest, "missing_file", "Multipart form field 'file' is required")
			return
		}
		defer func() { _ = file.Close() }()

		data, err := io.ReadAll(io.LimitReader(file, maxMultipartBytes))
		if err != nil {
			writeError(w, http.StatusBadRequest, "read_file_failed", err.Error())
			return
		}
		title := strings.TrimSpace(r.FormValue(keyTitle))
		if title == "" {
			title = hdr.Filename
		}
		var acctPtr *string
		if aid := strings.TrimSpace(r.FormValue(paramAccountID)); aid != "" {
			acctPtr = &aid
		}
		doc, err := s.agent.IndexKBDocument(r.Context(), acctPtr, title, "upload", string(data))
		if err != nil {
			writeError(w, http.StatusBadRequest, "kb_index_failed", err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"document": doc})
		return
	}

	var req struct {
		Title       string  `json:"title"`
		AccountID   *string `json:"account_id"`
		ContentText string  `json:"content_text"`
		SourceType  string  `json:"source_type"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	doc, err := s.agent.IndexKBDocument(r.Context(), req.AccountID, req.Title, req.SourceType, req.ContentText)
	if err != nil {
		writeError(w, http.StatusBadRequest, "kb_index_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"document": doc})
}

func (s *Server) handleDeleteKBDocument(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.agent.DeleteKBDocument(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "kb_not_found", "Document not found")
			return
		}
		s.writeInternalError(w, "kb_delete_failed", "Failed to delete knowledge base document", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAssistantChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccountID string `json:"account_id"`
		Prompt    string `json:"prompt"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	reply, traces, err := s.agent.StudioChat(r.Context(), req.AccountID, req.Prompt)
	if err != nil {
		switch {
		case errors.Is(err, ai.ErrEmptyPrompt):
			writeError(w, http.StatusBadRequest, "empty_prompt", "Prompt must not be empty")
		case errors.Is(err, ai.ErrNoProviderConfigured):
			writeError(w, http.StatusServiceUnavailable, "ai_not_configured", "Configure and enable an AI provider in Settings first.")
		default:
			cleanMsg := ai.SanitizeProviderError(err, "")
			s.logger.Warn("assistant chat failed", "account_id", req.AccountID, "error", cleanMsg)
			writeError(w, http.StatusBadGateway, "assistant_provider_failed", cleanMsg)
		}
		return
	}
	if traces == nil {
		traces = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reply":       reply,
		"tool_traces": traces,
	})
}

func (s *Server) handleDraftThreadReplies(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue(paramAccountID))
	threadID := strings.TrimSpace(r.PathValue(keyThreadID))
	if accountID == "" || threadID == "" {
		writeError(w, http.StatusBadRequest, "invalid_thread", "account_id and thread_id are required")
		return
	}
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	var req struct {
		TargetMsgID string `json:"target_msg_id"`
		Instruction string `json:"instruction"`
		Count       int    `json:"count"`
	}
	if body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1)); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	} else if int64(len(body)) > maxJSONBodyBytes {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body too large")
		return
	} else if len(strings.TrimSpace(string(body))) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	res, err := s.agent.DraftThreadReplies(r.Context(), ai.DraftThreadRepliesInput{
		AccountID:   accountID,
		ThreadID:    threadID,
		ThreadType:  threadType,
		TargetMsgID: req.TargetMsgID,
		Instruction: req.Instruction,
		Count:       req.Count,
	})
	if err != nil {
		switch {
		case errors.Is(err, ai.ErrEmptyThreadContext):
			writeError(w, http.StatusBadRequest, "empty_thread_context", "No readable messages in this conversation to draft a reply.")
		case errors.Is(err, ai.ErrNoProviderConfigured):
			writeError(w, http.StatusServiceUnavailable, "ai_not_configured", "Configure and enable an AI provider in Settings first.")
		case errors.Is(err, ai.ErrEmptyDraft):
			writeError(w, http.StatusBadGateway, "ai_empty_draft", "AI provider returned no reply suggestions.")
		default:
			cleanMsg := ai.SanitizeProviderError(err, "")
			s.logger.Warn("inbox ai draft failed", paramAccountID, accountID, keyThreadID, threadID, "error", cleanMsg)
			writeError(w, http.StatusBadGateway, "assistant_provider_failed", cleanMsg)
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}
