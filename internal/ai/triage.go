package ai

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"vazy/internal/zalo"
)

const (
	maxRecentThreadTurns       = 12
	recentThreadQueryLimit     = 24
	ownerVoiceScanLimit        = 150
	maxOwnerVoiceSamples       = 6
	maxOwnerVoiceFallback      = 5
	maxOwnerVoiceBriefSamples  = 2
	maxTurnMergeMessages       = 3
	turnMergeWindowMs          = 10 * 60 * 1000
	maxReplyPairGapMs          = 12 * 60 * 60 * 1000
	maxVoiceContactContextRune = 220
	maxVoiceOwnerReplyRune     = 260
)

// ThreadTurn represents a single thread message with explicit speaker provenance
// so prompts never confuse authentic owner messages, previous AI replies, and external contacts.
type ThreadTurn struct {
	ID         string
	ZaloMsgID  string
	SenderUID  string
	SenderName string
	Text       string
	IsSelf     bool
	IsBotSent  bool
	SentAt     int64
}

// OwnerVoiceExample holds an authentic historical (contact message -> owner human reply)
// exchange mined from past human-written messages (is_self=1, is_bot_sent=0) in the same thread.
type OwnerVoiceExample struct {
	ContactContext string
	OwnerReply     string
}

// HybridContext holds account-scoped RAG hits, chronological thread history,
// authentic same-thread owner voice samples, ACL-filtered tasks, and owner style examples.
type HybridContext struct {
	RecentTurns       []ThreadTurn
	RecallTurns       []ThreadTurn
	HistorySnippets   []string
	OwnerVoiceSamples []OwnerVoiceExample
	KBSnippets        []string
	Tasks             []TaskContextItem
	StyleExamples     []StyleExample
}

// TaskContextItem is a minimal prompt-safe representation of an ACL-authorized task.
type TaskContextItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	ProgressPct int    `json:"progress_pct"`
	Priority    string `json:"priority"`
	DueAt       int64  `json:"due_at"`
}

// StyleExample holds an owner-approved reply style sample from style_memory.
type StyleExample struct {
	ContextSummary string
	ApprovedText   string
}

// retrieveAccountScopedContext queries ONLY the specified accountID's message_fts + message_vectors
// and kb_documents + kb_vectors (account_id = accountID OR account_id IS NULL), same-thread
// authentic owner chat replies, and owner-curated style_memory.
func (a *Agent) retrieveAccountScopedContext(
	ctx context.Context,
	accountID, threadID, queryText, relationRole, pronounsProfile string,
	embedder Provider,
) HybridContext {
	return a.retrieveAccountScopedContextExcluding(ctx, accountID, threadID, queryText, relationRole, pronounsProfile, embedder, nil)
}

func (a *Agent) retrieveAccountScopedContextExcluding(
	ctx context.Context,
	accountID, threadID, queryText, relationRole, pronounsProfile string,
	embedder Provider,
	excludeIDs map[string]struct{},
) HybridContext {
	var out HybridContext

	var queryVecJSON string
	if embedder != nil && strings.TrimSpace(queryText) != "" {
		if vecs, err := embedder.Embed(ctx, []string{queryText}); err == nil && len(vecs) == 1 {
			if encoded, err := VectorToJSON(vecs[0]); err == nil {
				queryVecJSON = encoded
			}
		}
	}

	seenMsgs := make(map[string]struct{})
	// 1 & 3. Load recent chronological conversation turns AND mine authentic historical owner
	// replies (is_self=1, is_bot_sent=0) in a single index-backed scan over this exact opted-in thread.
	out.OwnerVoiceSamples = a.loadRecentTurnsAndOwnerVoice(ctx, accountID, threadID, excludeIDs, seenMsgs, &out.RecentTurns)

	// 2. Supplement with older relevant FTS & vector recall hits from this exact opted-in thread.
	if ftsQuery := buildFTSMatchQuery(queryText); ftsQuery != "" {
		a.appendThreadFTSHistory(ctx, accountID, threadID, ftsQuery, excludeIDs, seenMsgs, &out.RecallTurns)
	}
	if queryVecJSON != "" {
		a.appendThreadVecHistory(ctx, accountID, threadID, queryVecJSON, excludeIDs, seenMsgs, &out.RecallTurns)
	}

	// Keep HistorySnippets populated for callers/diagnostics (recall hits first, then recent turns).
	for _, t := range out.RecallTurns {
		out.HistorySnippets = append(out.HistorySnippets, formatThreadTurnSnippet(t))
	}
	for _, t := range out.RecentTurns {
		out.HistorySnippets = append(out.HistorySnippets, formatThreadTurnSnippet(t))
	}

	// 4. Account-scoped Knowledge Base snippets.
	if queryVecJSON != "" {
		a.appendKBVecSnippets(ctx, accountID, queryVecJSON, &out.KBSnippets)
	}
	if len(out.KBSnippets) == 0 && strings.TrimSpace(queryText) != "" {
		a.appendKBTextSnippets(ctx, accountID, queryText, &out.KBSnippets)
	}

	// 5. Owner-curated style_memory strictly scoped to this thread (or explicit global thread_id='')
	// and exact pronouns_profile so private quotes/replies from Thread A never leak into Thread B.
	a.appendStyleMemory(ctx, accountID, threadID, relationRole, pronounsProfile, &out.StyleExamples)
	return out
}

func isExcludedTurn(excludeIDs map[string]struct{}, msgID, zaloMsgID string) bool {
	if len(excludeIDs) == 0 {
		return false
	}
	if msgID != "" {
		if _, ok := excludeIDs[msgID]; ok {
			return true
		}
	}
	if zaloMsgID != "" {
		if _, ok := excludeIDs[zaloMsgID]; ok {
			return true
		}
	}
	return false
}

func isUsableHistoryText(msgType, text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	if zalo.IsEncryptedMsgType(msgType) || zalo.IsEncryptedE2EEPayload(trimmed) {
		return false
	}
	if zalo.IsControlMessage(msgType, trimmed) || strings.EqualFold(trimmed, "sendbubblemessage") {
		return false
	}
	return true
}

func formatThreadTurnSnippet(t ThreadTurn) string {
	switch {
	case t.IsSelf && !t.IsBotSent:
		return "Owner: " + t.Text
	case t.IsSelf && t.IsBotSent:
		return "Previous AI reply: " + t.Text
	default:
		sender := strings.TrimSpace(t.SenderName)
		if sender == "" {
			sender = strings.TrimSpace(t.SenderUID)
		}
		if sender == "" {
			sender = defaultContactSender
		}
		return fmt.Sprintf("%s: %s", sender, t.Text)
	}
}

func (a *Agent) appendThreadFTSHistory(
	ctx context.Context,
	accountID, threadID, ftsQuery string,
	excludeIDs map[string]struct{},
	seen map[string]struct{},
	dst *[]ThreadTurn,
) {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT mf.msg_id, m.zalo_msg_id, m.sender_uid, m.sender_name, m.msg_type, mf.content_text, m.is_self, m.is_bot_sent, m.sent_at
		FROM message_fts mf
		JOIN messages m ON m.id = mf.msg_id
		JOIN thread_policies tp ON tp.account_id = m.account_id AND tp.thread_id = m.thread_id AND tp.mode != 'ignore'
		WHERE message_fts MATCH ? AND mf.account_id = ? AND mf.thread_id = ?
		  AND m.is_deleted_local = 0 AND m.is_recalled = 0
		LIMIT 5
	`, ftsQuery, accountID, threadID)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			t         ThreadTurn
			msgType   string
			isSelfInt int
			isBotInt  int
		)
		if rows.Scan(&t.ID, &t.ZaloMsgID, &t.SenderUID, &t.SenderName, &msgType, &t.Text, &isSelfInt, &isBotInt, &t.SentAt) != nil {
			continue
		}
		if isExcludedTurn(excludeIDs, t.ID, t.ZaloMsgID) {
			continue
		}
		if _, dup := seen[t.ID]; dup {
			continue
		}
		t.Text = strings.TrimSpace(t.Text)
		if !isUsableHistoryText(msgType, t.Text) {
			continue
		}
		t.IsSelf = isSelfInt == 1
		t.IsBotSent = isBotInt == 1
		seen[t.ID] = struct{}{}
		*dst = append(*dst, t)
	}
}

func (a *Agent) appendThreadVecHistory(
	ctx context.Context,
	accountID, threadID, queryVecJSON string,
	excludeIDs map[string]struct{},
	seen map[string]struct{},
	dst *[]ThreadTurn,
) {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT mvi.msg_id, m.zalo_msg_id, m.sender_uid, m.sender_name, m.msg_type, m.content_text, m.is_self, m.is_bot_sent, m.sent_at
		FROM message_vectors mv
		JOIN message_vector_index mvi ON mvi.vec_rowid = mv.rowid
		JOIN messages m ON m.id = mvi.msg_id
		JOIN thread_policies tp ON tp.account_id = m.account_id AND tp.thread_id = m.thread_id AND tp.mode != 'ignore'
		WHERE mvi.account_id = ? AND mvi.thread_id = ?
		  AND m.is_deleted_local = 0 AND m.is_recalled = 0
		ORDER BY vec1_cos_distance(mv.vector, vec1_from_json(?)) ASC
		LIMIT 5
	`, accountID, threadID, queryVecJSON)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			t         ThreadTurn
			msgType   string
			isSelfInt int
			isBotInt  int
		)
		if rows.Scan(&t.ID, &t.ZaloMsgID, &t.SenderUID, &t.SenderName, &msgType, &t.Text, &isSelfInt, &isBotInt, &t.SentAt) != nil {
			continue
		}
		if isExcludedTurn(excludeIDs, t.ID, t.ZaloMsgID) {
			continue
		}
		if _, dup := seen[t.ID]; dup {
			continue
		}
		t.Text = strings.TrimSpace(t.Text)
		if !isUsableHistoryText(msgType, t.Text) {
			continue
		}
		t.IsSelf = isSelfInt == 1
		t.IsBotSent = isBotInt == 1
		seen[t.ID] = struct{}{}
		*dst = append(*dst, t)
	}
}

type voiceTurnKind uint8

const (
	voiceTurnContact voiceTurnKind = iota
	voiceTurnOwnerHuman
	voiceTurnBot
)

type groupedVoiceTurn struct {
	kind        voiceTurnKind
	parts       []string
	firstSentAt int64
	lastSentAt  int64
}

type rawVoiceMsg struct {
	text      string
	isSelf    bool
	isBotSent bool
	sentAt    int64
}

func (a *Agent) loadRecentTurnsAndOwnerVoice(
	ctx context.Context,
	accountID, threadID string,
	excludeIDs map[string]struct{},
	seen map[string]struct{},
	recentDst *[]ThreadTurn,
) []OwnerVoiceExample {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT m.id, m.zalo_msg_id, m.sender_uid, m.sender_name, m.msg_type, m.content_text, m.media_extract, m.is_self, m.is_bot_sent, m.sent_at
		FROM messages m
		JOIN thread_policies tp ON tp.account_id = m.account_id AND tp.thread_id = m.thread_id AND tp.mode != 'ignore'
		WHERE m.account_id = ? AND m.thread_id = ?
		  AND m.is_deleted_local = 0 AND m.is_recalled = 0
		  AND (TRIM(m.content_text) != '' OR TRIM(m.media_extract) != '')
		ORDER BY m.sent_at DESC, m.created_at DESC, m.id DESC
		LIMIT ?
	`, accountID, threadID, ownerVoiceScanLimit)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()

	recentDesc := make([]ThreadTurn, 0, maxRecentThreadTurns)
	voiceDesc := make([]rawVoiceMsg, 0, 32)
	scanned := 0
	for rows.Next() {
		var (
			t            ThreadTurn
			msgType      string
			mediaExtract string
			isSelfInt    int
			isBotInt     int
		)
		if rows.Scan(&t.ID, &t.ZaloMsgID, &t.SenderUID, &t.SenderName, &msgType, &t.Text, &mediaExtract, &isSelfInt, &isBotInt, &t.SentAt) != nil {
			continue
		}
		scanned++
		if isExcludedTurn(excludeIDs, t.ID, t.ZaloMsgID) {
			continue
		}
		rawText := strings.TrimSpace(t.Text)
		mediaExtract = strings.TrimSpace(mediaExtract)
		t.IsSelf = isSelfInt == 1
		t.IsBotSent = isBotInt == 1

		if len(recentDesc) < maxRecentThreadTurns && scanned <= recentThreadQueryLimit {
			turnText := rawText
			usableRecent := false
			if turnText == "" && mediaExtract != "" {
				if isUsableHistoryText(msgType, mediaExtract) {
					turnText = "[Media] " + truncateRunes(mediaExtract, 240)
					usableRecent = true
				}
			} else if isUsableHistoryText(msgType, turnText) {
				usableRecent = true
			}
			if usableRecent {
				t.Text = turnText
				recentDesc = append(recentDesc, t)
			}
		}

		if rawText != "" && isUsableHistoryText(msgType, rawText) {
			voiceDesc = append(voiceDesc, rawVoiceMsg{
				text:      rawText,
				isSelf:    t.IsSelf,
				isBotSent: t.IsBotSent,
				sentAt:    t.SentAt,
			})
		}
	}

	slices.Reverse(recentDesc)
	for _, t := range recentDesc {
		seen[t.ID] = struct{}{}
		*recentDst = append(*recentDst, t)
	}
	return buildOwnerVoiceSamples(voiceDesc)
}

func (a *Agent) loadThreadOwnerVoiceSamples(
	ctx context.Context,
	accountID, threadID string,
	excludeIDs map[string]struct{},
	requireOptIn bool,
) []OwnerVoiceExample {
	query := `
		SELECT m.id, m.zalo_msg_id, m.msg_type, m.content_text, m.is_self, m.is_bot_sent, m.sent_at
		FROM messages m
		WHERE m.account_id = ? AND m.thread_id = ?
		  AND m.is_deleted_local = 0 AND m.is_recalled = 0
		  AND TRIM(m.content_text) != ''
		ORDER BY m.sent_at DESC
		LIMIT ?
	`
	if requireOptIn {
		query = `
			SELECT m.id, m.zalo_msg_id, m.msg_type, m.content_text, m.is_self, m.is_bot_sent, m.sent_at
			FROM messages m
			JOIN thread_policies tp ON tp.account_id = m.account_id AND tp.thread_id = m.thread_id AND tp.mode != 'ignore'
			WHERE m.account_id = ? AND m.thread_id = ?
			  AND m.is_deleted_local = 0 AND m.is_recalled = 0
			  AND TRIM(m.content_text) != ''
			ORDER BY m.sent_at DESC
			LIMIT ?
		`
	}

	rows, err := a.db.SQL().QueryContext(ctx, query, accountID, threadID, ownerVoiceScanLimit)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()

	var desc []rawVoiceMsg
	for rows.Next() {
		var (
			id, zaloMsgID, msgType, text string
			isSelfInt, isBotInt          int
			sentAt                       int64
		)
		if rows.Scan(&id, &zaloMsgID, &msgType, &text, &isSelfInt, &isBotInt, &sentAt) != nil {
			continue
		}
		if isExcludedTurn(excludeIDs, id, zaloMsgID) {
			continue
		}
		text = strings.TrimSpace(text)
		if !isUsableHistoryText(msgType, text) {
			continue
		}
		desc = append(desc, rawVoiceMsg{
			text:      text,
			isSelf:    isSelfInt == 1,
			isBotSent: isBotInt == 1,
			sentAt:    sentAt,
		})
	}
	return buildOwnerVoiceSamples(desc)
}

func buildOwnerVoiceSamples(desc []rawVoiceMsg) []OwnerVoiceExample {
	if len(desc) == 0 {
		return nil
	}
	slices.Reverse(desc)

	turns := make([]groupedVoiceTurn, 0, len(desc))
	for _, m := range desc {
		kind := voiceTurnContact
		if m.isSelf {
			if m.isBotSent {
				kind = voiceTurnBot
			} else {
				kind = voiceTurnOwnerHuman
			}
		}
		if len(turns) > 0 {
			last := &turns[len(turns)-1]
			withinWindow := last.lastSentAt == 0 || m.sentAt == 0 || (m.sentAt >= last.lastSentAt && m.sentAt-last.lastSentAt <= turnMergeWindowMs)
			if kind != voiceTurnBot && last.kind == kind && len(last.parts) < maxTurnMergeMessages && withinWindow {
				last.parts = append(last.parts, m.text)
				last.lastSentAt = m.sentAt
				continue
			}
		}
		turns = append(turns, groupedVoiceTurn{
			kind:        kind,
			parts:       []string{m.text},
			firstSentAt: m.sentAt,
			lastSentAt:  m.sentAt,
		})
	}

	var allPairs []OwnerVoiceExample
	for i := 1; i < len(turns); i++ {
		if turns[i].kind != voiceTurnOwnerHuman || turns[i-1].kind != voiceTurnContact {
			continue
		}
		if turns[i-1].lastSentAt > 0 && turns[i].firstSentAt > 0 {
			gap := turns[i].firstSentAt - turns[i-1].lastSentAt
			if gap < 0 || gap > maxReplyPairGapMs {
				continue
			}
		}
		contactCtx := truncateRunes(strings.Join(turns[i-1].parts, "\n"), maxVoiceContactContextRune)
		ownerRep := truncateRunes(strings.Join(turns[i].parts, "\n"), maxVoiceOwnerReplyRune)
		if contactCtx == "" || ownerRep == "" {
			continue
		}
		allPairs = append(allPairs, OwnerVoiceExample{
			ContactContext: contactCtx,
			OwnerReply:     ownerRep,
		})
	}

	if len(allPairs) > 0 {
		selected := make([]OwnerVoiceExample, 0, maxOwnerVoiceSamples)
		seenReply := make(map[string]struct{}, maxOwnerVoiceSamples)
		var briefReserve []OwnerVoiceExample
		for _, ex := range slices.Backward(allPairs) {
			norm := strings.ToLower(strings.TrimSpace(ex.OwnerReply))
			if _, dup := seenReply[norm]; dup {
				continue
			}
			seenReply[norm] = struct{}{}
			if isInformativeVoiceSample(ex.OwnerReply) {
				selected = append(selected, ex)
				if len(selected) >= maxOwnerVoiceSamples {
					break
				}
			} else if len(briefReserve) < maxOwnerVoiceBriefSamples {
				briefReserve = append(briefReserve, ex)
			}
		}
		for _, ex := range briefReserve {
			if len(selected) >= maxOwnerVoiceSamples {
				break
			}
			selected = append(selected, ex)
		}
		slices.Reverse(selected)
		return selected
	}

	// Fallback: owner has authentic human messages in this thread without a clean preceding contact pair.
	standalone := make([]OwnerVoiceExample, 0, maxOwnerVoiceFallback)
	seenReply := make(map[string]struct{}, maxOwnerVoiceFallback)
	for _, turn := range slices.Backward(turns) {
		if turn.kind != voiceTurnOwnerHuman {
			continue
		}
		reply := truncateRunes(strings.Join(turn.parts, "\n"), maxVoiceOwnerReplyRune)
		if reply == "" {
			continue
		}
		norm := strings.ToLower(strings.TrimSpace(reply))
		if _, dup := seenReply[norm]; dup {
			continue
		}
		seenReply[norm] = struct{}{}
		standalone = append(standalone, OwnerVoiceExample{OwnerReply: reply})
		if len(standalone) >= maxOwnerVoiceFallback {
			break
		}
	}
	slices.Reverse(standalone)
	return standalone
}

func isInformativeVoiceSample(reply string) bool {
	return utf8.RuneCountInString(reply) >= 6 || len(strings.Fields(reply)) >= 2
}

func (a *Agent) appendKBVecSnippets(ctx context.Context, accountID, queryVecJSON string, dst *[]string) {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT kd.title, kvi.chunk_text
		FROM kb_vectors kv
		JOIN kb_vector_index kvi ON kvi.vec_rowid = kv.rowid
		JOIN kb_documents kd ON kd.id = kvi.doc_id
		WHERE (kvi.account_id = ? OR kvi.account_id IS NULL)
		ORDER BY vec1_cos_distance(kv.vector, vec1_from_json(?)) ASC
		LIMIT 4
	`, accountID, queryVecJSON)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var title, chunk string
		if rows.Scan(&title, &chunk) == nil {
			*dst = append(*dst, fmt.Sprintf("[%s] %s", title, chunk))
		}
	}
}

var sqlLikeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeSQLLike(s string) string {
	return sqlLikeEscaper.Replace(s)
}

func (a *Agent) appendKBTextSnippets(ctx context.Context, accountID, queryText string, dst *[]string) {
	terms := extractSearchTerms(queryText)
	if len(terms) == 0 {
		return
	}
	like := "%" + escapeSQLLike(terms[0]) + "%"
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT title, substr(content_text, 1, 600)
		FROM kb_documents
		WHERE (account_id = ? OR account_id IS NULL)
		  AND (title LIKE ? ESCAPE '\' OR content_text LIKE ? ESCAPE '\')
		ORDER BY updated_at DESC
		LIMIT 4
	`, accountID, like, like)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var title, snippet string
		if rows.Scan(&title, &snippet) == nil {
			*dst = append(*dst, fmt.Sprintf("[%s] %s", title, snippet))
		}
	}
}

func (a *Agent) appendStyleMemory(ctx context.Context, accountID, threadID, relationRole, pronounsProfile string, dst *[]StyleExample) {
	pronouns := strings.TrimSpace(pronounsProfile)
	if pronouns == "" {
		pronouns = "neutral"
	}
	role := strings.TrimSpace(relationRole)
	cleanThread := strings.TrimSpace(threadID)

	// Strictly scope auto-captured style_memory rows to the exact thread_id (while permitting
	// explicit owner-curated global rows with thread_id = '') and exact pronouns_profile.
	var (
		rows *sql.Rows
		err  error
	)
	rows, err = a.db.SQL().QueryContext(ctx, `
		SELECT context_summary, approved_text
		FROM style_memory
		WHERE account_id = ? AND created_by_owner = 1
		  AND pronouns_profile = ?
		  AND (thread_id = ? OR thread_id = '')
		ORDER BY CASE WHEN thread_id = ? THEN 0 ELSE 1 END,
		         CASE WHEN relation_role = ? THEN 0 ELSE 1 END,
		         created_at DESC
		LIMIT 4
	`, accountID, pronouns, cleanThread, cleanThread, role)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cs, at string
		if rows.Scan(&cs, &at) == nil {
			*dst = append(*dst, StyleExample{ContextSummary: cs, ApprovedText: at})
		}
	}
}

func buildFTSMatchQuery(text string) string {
	terms := extractSearchTerms(text)
	if len(terms) == 0 {
		return ""
	}
	limit := min(len(terms), 5)
	quoted := make([]string, limit)
	for i := range limit {
		quoted[i] = `"` + strings.ReplaceAll(terms[i], `"`, "") + `"`
	}
	return strings.Join(quoted, " OR ")
}

func extractSearchTerms(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r <= 127
	})
	var out []string
	seen := make(map[string]struct{})
	for _, f := range fields {
		if len(f) < 2 {
			continue
		}
		low := strings.ToLower(f)
		if _, ok := seen[low]; !ok {
			seen[low] = struct{}{}
			out = append(out, f)
		}
	}
	return out
}

func marshalCompactJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
