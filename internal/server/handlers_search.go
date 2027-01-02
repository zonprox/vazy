package server

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"vazy/internal/storage"
	"vazy/internal/zalo"
)

const (
	defaultMessageSearchLimit     = 25
	maxMessageSearchLimit         = 50
	maxMessageSearchQueryRunes    = 200
	threadSearchFallbackScanLimit = 2000
	searchSnippetMaxRunes         = 140
	keyMatches                    = "matches"
	keyQuery                      = "query"
	orderMessagesSentDescLimit    = " ORDER BY m.sent_at DESC, m.id DESC LIMIT ?"
)

type threadMessageSearchMatchDTO struct {
	ID              string `json:"id"`
	ZaloMsgID       string `json:"zalo_msg_id"`
	AccountID       string `json:"account_id"`
	ThreadID        string `json:"thread_id"`
	SenderUID       string `json:"sender_uid"`
	SenderName      string `json:"sender_name"`
	IsSelf          bool   `json:"is_self"`
	SentAt          int64  `json:"sent_at"`
	Snippet         string `json:"snippet"`
	MatchSource     string `json:"match_source"`
	MatchedFileName string `json:"matched_file_name,omitempty"`
	HasAttachments  bool   `json:"has_attachments"`
	IsRecalled      bool   `json:"is_recalled"`
}

type globalMessageSearchMatchDTO struct {
	threadMessageSearchMatchDTO
	AccountLabel    string `json:"account_label"`
	ThreadType      string `json:"thread_type"`
	ThreadTitle     string `json:"thread_title"`
	ThreadAvatarURL string `json:"thread_avatar_url"`
}

type rawSearchMatchRow struct {
	id              string
	zaloMsgID       string
	accountID       string
	threadID        string
	senderUID       string
	senderName      string
	msgType         string
	contentText     string
	mediaExtract    string
	attachmentsJSON string
	isSelf          int
	sentAt          int64
	isRecalled      int
	accountLabel    string
	threadType      string
	threadTitle     string
	threadAvatarURL string
	isMyCloud       int
}

type messageSearchQueryParams struct {
	rawQuery       string
	ftsExpr        string
	normQuery      string
	tokens         []string
	hasAttachments bool
	beforeSentAt   int64
	limit          int
}

func parseCommonSearchParams(w http.ResponseWriter, r *http.Request) (messageSearchQueryParams, bool) {
	q := r.URL.Query()
	rawQuery := strings.TrimSpace(q.Get("q"))
	qRunes := utf8.RuneCountInString(rawQuery)
	if qRunes < 1 || qRunes > maxMessageSearchQueryRunes {
		writeError(w, http.StatusBadRequest, "invalid_query", "q must be between 1 and 200 characters")
		return messageSearchQueryParams{}, false
	}

	limit := defaultMessageSearchLimit
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be a positive integer")
			return messageSearchQueryParams{}, false
		}
		limit = min(parsed, maxMessageSearchLimit)
	}

	var beforeSentAt int64
	if rawBefore := strings.TrimSpace(q.Get("before_sent_at")); rawBefore != "" {
		parsed, err := strconv.ParseInt(rawBefore, 10, 64)
		if err != nil || parsed < 0 {
			writeError(w, http.StatusBadRequest, "invalid_before_sent_at", "before_sent_at must be a non-negative integer")
			return messageSearchQueryParams{}, false
		}
		beforeSentAt = parsed
	}

	rawHasAtt := strings.TrimSpace(q.Get("has_attachments"))
	hasAttachments := rawHasAtt == "1" || strings.EqualFold(rawHasAtt, "true")

	ftsExpr, normQuery, tokens := storage.BuildInboxFTSQuery(rawQuery)
	return messageSearchQueryParams{
		rawQuery:       rawQuery,
		ftsExpr:        ftsExpr,
		normQuery:      normQuery,
		tokens:         tokens,
		hasAttachments: hasAttachments,
		beforeSentAt:   beforeSentAt,
		limit:          limit,
	}, true
}

func (s *Server) handleSearchThreadMessages(w http.ResponseWriter, r *http.Request) {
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

	params, ok := parseCommonSearchParams(w, r)
	if !ok {
		return
	}
	senderUID := strings.TrimSpace(r.URL.Query().Get(keySenderUID))
	preserveRecalled := s.getChatSettings(r.Context()).PreserveRecalled
	preserveInt := 0
	if preserveRecalled {
		preserveInt = 1
	}

	var ownUID string
	_ = s.db.SQL().QueryRowContext(r.Context(), `SELECT COALESCE(zalo_uid, '') FROM zalo_accounts WHERE id = ?`, accountID).Scan(&ownUID)
	ownUID = strings.TrimSpace(ownUID)

	byID := make(map[string]rawSearchMatchRow, params.limit+1)
	tier1Count := 0

	if params.ftsExpr != "" {
		tier1Rows, err := s.queryThreadSearchFTS(r.Context(), accountID, threadID, ownUID, senderUID, preserveInt, params)
		if err != nil {
			s.writeInternalError(w, "thread_search_failed", "Failed to search thread messages", err)
			return
		}
		for _, row := range tier1Rows {
			byID[row.id] = row
		}
		tier1Count = len(tier1Rows)
	}

	if tier1Count < params.limit && params.normQuery != "" {
		tier2Rows, err := s.queryThreadSearchFallback(r.Context(), accountID, threadID, ownUID, senderUID, preserveInt, params)
		if err != nil {
			s.writeInternalError(w, "thread_search_failed", "Failed to search thread messages", err)
			return
		}
		for _, row := range tier2Rows {
			if _, exists := byID[row.id]; !exists {
				byID[row.id] = row
			}
		}
	}

	merged := make([]rawSearchMatchRow, 0, len(byID))
	for _, row := range byID {
		merged = append(merged, row)
	}
	slices.SortFunc(merged, func(a, b rawSearchMatchRow) int {
		if a.sentAt != b.sentAt {
			if a.sentAt > b.sentAt {
				return -1
			}
			return 1
		}
		return strings.Compare(b.id, a.id)
	})

	hasMore := len(merged) > params.limit
	if hasMore {
		merged = merged[:params.limit]
	}

	uidList := collectSearchSenderUIDs(merged)
	actorNames := s.loadActorNamesForThread(r.Context(), accountID, threadID, ownUID, uidList)

	matches := make([]threadMessageSearchMatchDTO, len(merged))
	for i, row := range merged {
		matches[i] = buildThreadSearchMatchDTO(row, params, actorNames)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		keyMatches: matches,
		keyHasMore: hasMore,
		keyQuery:   params.rawQuery,
	})
}

func (s *Server) queryThreadSearchFTS(
	ctx context.Context,
	accountID, threadID, ownUID, senderUID string,
	preserveInt int,
	params messageSearchQueryParams,
) ([]rawSearchMatchRow, error) {
	query := `
		SELECT m.id, m.zalo_msg_id, m.account_id, m.thread_id, m.sender_uid, m.sender_name,
		       m.msg_type, m.content_text, m.media_extract, m.attachments_json,
		       m.is_self, m.sent_at, m.is_recalled
		FROM inbox_message_fts_index idx
		JOIN inbox_message_fts ON inbox_message_fts.rowid = idx.fts_rowid
		JOIN messages m ON m.id = idx.msg_id
		WHERE inbox_message_fts MATCH ?
		  AND idx.account_id = ?
		  AND idx.thread_id = ?
		  AND m.is_deleted_local = 0
		  AND m.msg_type != 'e2ee'
		  AND (m.is_recalled = 0 OR ? = 1)
	`
	args := make([]any, 0, 8)
	args = append(args, params.ftsExpr, accountID, threadID, preserveInt)
	query, args = appendThreadSearchFilters(query, args, ownUID, senderUID, params.hasAttachments, params.beforeSentAt)
	query += orderMessagesSentDescLimit
	args = append(args, params.limit+1)

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]rawSearchMatchRow, 0, min(params.limit+1, 32))
	for rows.Next() {
		var row rawSearchMatchRow
		if scanErr := rows.Scan(
			&row.id, &row.zaloMsgID, &row.accountID, &row.threadID, &row.senderUID, &row.senderName,
			&row.msgType, &row.contentText, &row.mediaExtract, &row.attachmentsJSON,
			&row.isSelf, &row.sentAt, &row.isRecalled,
		); scanErr != nil {
			return nil, scanErr
		}
		if isSearchExcludedMessage(row.msgType, row.contentText) {
			continue
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Server) queryThreadSearchFallback(
	ctx context.Context,
	accountID, threadID, ownUID, senderUID string,
	preserveInt int,
	params messageSearchQueryParams,
) ([]rawSearchMatchRow, error) {
	query := `
		SELECT m.id, m.zalo_msg_id, m.account_id, m.thread_id, m.sender_uid, m.sender_name,
		       m.msg_type, m.content_text, m.media_extract, m.attachments_json,
		       m.is_self, m.sent_at, m.is_recalled
		FROM messages m
		WHERE m.account_id = ?
		  AND m.thread_id = ?
		  AND m.is_deleted_local = 0
		  AND m.msg_type != 'e2ee'
		  AND (m.is_recalled = 0 OR ? = 1)
	`
	args := make([]any, 0, 7)
	args = append(args, accountID, threadID, preserveInt)
	query, args = appendThreadSearchFilters(query, args, ownUID, senderUID, params.hasAttachments, params.beforeSentAt)
	query += orderMessagesSentDescLimit
	args = append(args, threadSearchFallbackScanLimit)

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]rawSearchMatchRow, 0, min(params.limit+1, 32))
	for rows.Next() {
		var row rawSearchMatchRow
		if scanErr := rows.Scan(
			&row.id, &row.zaloMsgID, &row.accountID, &row.threadID, &row.senderUID, &row.senderName,
			&row.msgType, &row.contentText, &row.mediaExtract, &row.attachmentsJSON,
			&row.isSelf, &row.sentAt, &row.isRecalled,
		); scanErr != nil {
			return nil, scanErr
		}
		if isSearchExcludedMessage(row.msgType, row.contentText) {
			continue
		}
		doc := storage.BuildInboxSearchDocument(row.contentText, row.mediaExtract, row.attachmentsJSON)
		if doc == "" {
			continue
		}
		if !strings.Contains(doc, params.normQuery) && !allSearchTokensPresent(doc, params.tokens) {
			continue
		}
		out = append(out, row)
		if len(out) > params.limit {
			break
		}
	}
	return out, rows.Err()
}

func appendThreadSearchFilters(
	query string,
	args []any,
	ownUID, senderUID string,
	hasAttachments bool,
	beforeSentAt int64,
) (string, []any) {
	if senderUID != "" {
		if senderUID == keySelf || (ownUID != "" && senderUID == ownUID) {
			query += ` AND (m.sender_uid = ? OR m.is_self = 1)`
			args = append(args, senderUID)
		} else {
			query += ` AND m.sender_uid = ?`
			args = append(args, senderUID)
		}
	}
	if hasAttachments {
		query += ` AND m.attachments_json != '' AND m.attachments_json != '[]'`
	}
	if beforeSentAt > 0 {
		query += ` AND m.sent_at < ?`
		args = append(args, beforeSentAt)
	}
	return query, args
}

func (s *Server) handleSearchInboxMessages(w http.ResponseWriter, r *http.Request) {
	params, ok := parseCommonSearchParams(w, r)
	if !ok {
		return
	}
	accountID := strings.TrimSpace(r.URL.Query().Get(paramAccountID))
	if accountID != "" && !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	if params.ftsExpr == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			keyMatches: []globalMessageSearchMatchDTO{},
			keyHasMore: false,
			keyQuery:   params.rawQuery,
		})
		return
	}

	preserveRecalled := s.getChatSettings(r.Context()).PreserveRecalled
	preserveInt := 0
	if preserveRecalled {
		preserveInt = 1
	}

	query := `
		SELECT m.id, m.zalo_msg_id, m.account_id, m.thread_id, m.sender_uid, m.sender_name,
		       m.msg_type, m.content_text, m.media_extract, m.attachments_json,
		       m.is_self, m.sent_at, m.is_recalled,
		       COALESCE(a.label, ''),
		       CASE
		           WHEN zg.group_id IS NOT NULL THEN 'group'
		           ELSE COALESCE(NULLIF(zc.thread_type, ''), CASE WHEN tp.thread_type IS NOT NULL THEN tp.thread_type ELSE 'user' END)
		       END,
		       COALESCE(
		           NULLIF(NULLIF(TRIM(zct.alias), ''), m.thread_id),
		           NULLIF(NULLIF(NULLIF(TRIM(zg.name), ''), m.thread_id), 'Group ' || m.thread_id),
		           NULLIF(NULLIF(TRIM(zc.display_name), ''), m.thread_id),
		           NULLIF(NULLIF(TRIM(zct.display_name), ''), m.thread_id),
		           NULLIF(NULLIF(TRIM(zct.zalo_name), ''), m.thread_id),
		           NULLIF(NULLIF(TRIM(tp.display_name), ''), m.thread_id),
		           m.thread_id
		       ),
		       COALESCE(NULLIF(zg.avatar_url, ''), NULLIF(zc.avatar_url, ''), NULLIF(zct.avatar_url, ''), COALESCE(tp.avatar_url, '')),
		       COALESCE(zc.is_my_cloud, 0)
		FROM inbox_message_fts_index idx
		JOIN inbox_message_fts ON inbox_message_fts.rowid = idx.fts_rowid
		JOIN messages m ON m.id = idx.msg_id
		LEFT JOIN zalo_conversations zc ON zc.account_id = m.account_id AND zc.thread_id = m.thread_id
		LEFT JOIN zalo_accounts a ON a.id = m.account_id
		LEFT JOIN zalo_groups zg ON zg.account_id = m.account_id AND zg.group_id = m.thread_id
		LEFT JOIN zalo_contacts zct ON zct.account_id = m.account_id AND zct.user_id = m.thread_id AND zg.group_id IS NULL
		LEFT JOIN thread_policies tp ON tp.account_id = m.account_id AND tp.thread_id = m.thread_id
		WHERE inbox_message_fts MATCH ?
		  AND COALESCE(zc.is_hidden, 0) = 0
		  AND m.is_deleted_local = 0
		  AND m.msg_type != 'e2ee'
		  AND (m.is_recalled = 0 OR ? = 1)
	`
	args := make([]any, 0, 6)
	args = append(args, params.ftsExpr, preserveInt)
	if accountID != "" {
		query += ` AND idx.account_id = ?`
		args = append(args, accountID)
	}
	if params.hasAttachments {
		query += ` AND m.attachments_json != '' AND m.attachments_json != '[]'`
	}
	if params.beforeSentAt > 0 {
		query += ` AND m.sent_at < ?`
		args = append(args, params.beforeSentAt)
	}
	query += orderMessagesSentDescLimit
	args = append(args, params.limit+1)

	rawRows, err := func(queryCtx context.Context) ([]rawSearchMatchRow, error) {
		rows, qErr := s.db.SQL().QueryContext(queryCtx, query, args...)
		if qErr != nil {
			return nil, qErr
		}
		defer func() { _ = rows.Close() }()

		out := make([]rawSearchMatchRow, 0, min(params.limit+1, 32))
		for rows.Next() {
			var row rawSearchMatchRow
			if scanErr := rows.Scan(
				&row.id, &row.zaloMsgID, &row.accountID, &row.threadID, &row.senderUID, &row.senderName,
				&row.msgType, &row.contentText, &row.mediaExtract, &row.attachmentsJSON,
				&row.isSelf, &row.sentAt, &row.isRecalled,
				&row.accountLabel, &row.threadType, &row.threadTitle, &row.threadAvatarURL, &row.isMyCloud,
			); scanErr != nil {
				return nil, scanErr
			}
			if row.isMyCloud == 1 {
				row.threadTitle = normalizeMyCloudDisplayName(row.threadTitle, row.threadID)
			}
			if isSearchExcludedMessage(row.msgType, row.contentText) {
				continue
			}
			out = append(out, row)
		}
		return out, rows.Err()
	}(r.Context())
	if err != nil {
		s.writeInternalError(w, "inbox_search_failed", "Failed to search inbox messages", err)
		return
	}

	hasMore := len(rawRows) > params.limit
	if hasMore {
		rawRows = rawRows[:params.limit]
	}

	type threadKey struct {
		accountID string
		threadID  string
	}
	uidsByThread := make(map[threadKey][]string)
	seenUIDByThread := make(map[threadKey]map[string]struct{})
	ownUIDs := make(map[string]string)
	for _, row := range rawRows {
		if _, seenAcct := ownUIDs[row.accountID]; !seenAcct {
			var ownUID string
			_ = s.db.SQL().QueryRowContext(r.Context(), `SELECT COALESCE(zalo_uid, '') FROM zalo_accounts WHERE id = ?`, row.accountID).Scan(&ownUID)
			ownUIDs[row.accountID] = strings.TrimSpace(ownUID)
		}
		if row.isSelf != 0 || strings.TrimSpace(row.senderUID) == "" {
			continue
		}
		tk := threadKey{accountID: row.accountID, threadID: row.threadID}
		if seenUIDByThread[tk] == nil {
			seenUIDByThread[tk] = make(map[string]struct{})
		}
		if _, dup := seenUIDByThread[tk][row.senderUID]; !dup {
			seenUIDByThread[tk][row.senderUID] = struct{}{}
			uidsByThread[tk] = append(uidsByThread[tk], row.senderUID)
		}
	}

	actorNamesByThread := make(map[threadKey]map[string]contactNameEntry, len(uidsByThread))
	for tk, uids := range uidsByThread {
		actorNamesByThread[tk] = s.loadActorNamesForThread(r.Context(), tk.accountID, tk.threadID, ownUIDs[tk.accountID], uids)
	}

	matches := make([]globalMessageSearchMatchDTO, len(rawRows))
	for i, row := range rawRows {
		tk := threadKey{accountID: row.accountID, threadID: row.threadID}
		base := buildThreadSearchMatchDTO(row, params, actorNamesByThread[tk])
		threadType := row.threadType
		if threadType != threadTypeGroup {
			threadType = threadTypeUser
		}
		matches[i] = globalMessageSearchMatchDTO{
			threadMessageSearchMatchDTO: base,
			AccountLabel:                row.accountLabel,
			ThreadType:                  threadType,
			ThreadTitle:                 firstNonEmptyStr(strings.TrimSpace(row.threadTitle), row.threadID),
			ThreadAvatarURL:             s.signAvatarURL(row.accountID, row.threadAvatarURL),
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		keyMatches: matches,
		keyHasMore: hasMore,
		keyQuery:   params.rawQuery,
	})
}

func isSearchExcludedMessage(msgType, contentText string) bool {
	return zalo.IsEncryptedMsgType(msgType) ||
		zalo.IsEncryptedE2EEPayload(contentText) ||
		zalo.IsControlMessage(msgType, contentText)
}

func allSearchTokensPresent(normDoc string, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, tok := range tokens {
		if tok == "" || !strings.Contains(normDoc, tok) {
			return false
		}
	}
	return true
}

func collectSearchSenderUIDs(rows []rawSearchMatchRow) []string {
	seen := make(map[string]struct{}, len(rows))
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.isSelf != 0 {
			continue
		}
		uid := strings.TrimSpace(r.senderUID)
		if uid == "" {
			continue
		}
		if _, dup := seen[uid]; !dup {
			seen[uid] = struct{}{}
			out = append(out, uid)
		}
	}
	return out
}

func resolveSearchSenderName(row rawSearchMatchRow, contacts map[string]contactNameEntry) string {
	if row.isSelf == 1 {
		if name := strings.TrimSpace(row.senderName); name != "" {
			return name
		}
		return defaultOwnerSenderName
	}
	if c, ok := contacts[row.senderUID]; ok {
		switch {
		case c.alias != "" && c.alias != row.senderUID && c.alias != defaultOwnerSenderName:
			return c.alias
		case c.displayName != "" && c.displayName != row.senderUID && c.displayName != defaultOwnerSenderName:
			return c.displayName
		case c.originalName != "" && c.originalName != row.senderUID && c.originalName != defaultOwnerSenderName:
			return c.originalName
		}
	}
	if name := strings.TrimSpace(row.senderName); name != "" {
		return name
	}
	return row.senderUID
}

func findMatchedAttachmentName(attachmentsJSON, normQuery string, tokens []string) string {
	trimmed := strings.TrimSpace(attachmentsJSON)
	if trimmed == "" || trimmed == "[]" || trimmed == "null" {
		return ""
	}
	var atts []struct {
		FileName string `json:"file_name"`
		Title    string `json:"title"`
	}
	if err := json.Unmarshal([]byte(trimmed), &atts); err != nil || len(atts) == 0 {
		return ""
	}
	var firstNonEmpty string
	for _, att := range atts {
		for _, raw := range []string{att.FileName, att.Title} {
			val := strings.TrimSpace(raw)
			if val == "" {
				continue
			}
			if firstNonEmpty == "" {
				firstNonEmpty = val
			}
			normVal := storage.NormalizeSearchText(val)
			if normVal == "" {
				continue
			}
			if normQuery != "" && strings.Contains(normVal, normQuery) {
				return val
			}
			for _, tok := range tokens {
				if tok != "" && strings.Contains(normVal, tok) {
					return val
				}
			}
		}
	}
	return firstNonEmpty
}

func buildThreadSearchMatchDTO(
	row rawSearchMatchRow,
	params messageSearchQueryParams,
	contacts map[string]contactNameEntry,
) threadMessageSearchMatchDTO {
	matchedFile := findMatchedAttachmentName(row.attachmentsJSON, params.normQuery, params.tokens)
	snippet, matchSource, fileName := storage.BuildSearchSnippet(
		row.contentText,
		row.mediaExtract,
		matchedFile,
		params.rawQuery,
		searchSnippetMaxRunes,
	)
	hasAtt := false
	trimmedAtts := strings.TrimSpace(row.attachmentsJSON)
	if trimmedAtts != "" && trimmedAtts != "[]" && trimmedAtts != "null" {
		hasAtt = true
	}
	return threadMessageSearchMatchDTO{
		ID:              row.id,
		ZaloMsgID:       row.zaloMsgID,
		AccountID:       row.accountID,
		ThreadID:        row.threadID,
		SenderUID:       row.senderUID,
		SenderName:      resolveSearchSenderName(row, contacts),
		IsSelf:          row.isSelf == 1,
		SentAt:          row.sentAt,
		Snippet:         snippet,
		MatchSource:     matchSource,
		MatchedFileName: fileName,
		HasAttachments:  hasAtt,
		IsRecalled:      row.isRecalled == 1,
	}
}
