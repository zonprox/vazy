package ai

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"
)

// HybridContext holds account-scoped RAG hits, ACL-filtered tasks, and owner style examples.
type HybridContext struct {
	HistorySnippets []string
	KBSnippets      []string
	Tasks           []TaskContextItem
	StyleExamples   []StyleExample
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
// and kb_documents + kb_vectors (account_id = accountID OR account_id IS NULL), plus owner-curated style_memory.
func (a *Agent) retrieveAccountScopedContext(ctx context.Context, accountID, threadID, queryText, relationRole, pronounsProfile string, embedder Provider) HybridContext {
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
	if ftsQuery := buildFTSMatchQuery(queryText); ftsQuery != "" {
		a.appendThreadFTSHistory(ctx, accountID, threadID, ftsQuery, seenMsgs, &out.HistorySnippets)
	}
	if queryVecJSON != "" {
		a.appendThreadVecHistory(ctx, accountID, threadID, queryVecJSON, seenMsgs, &out.HistorySnippets)
	}
	if len(out.HistorySnippets) < 4 {
		a.appendThreadRecentHistory(ctx, accountID, threadID, seenMsgs, &out.HistorySnippets)
	}

	if queryVecJSON != "" {
		a.appendKBVecSnippets(ctx, accountID, queryVecJSON, &out.KBSnippets)
	}
	if len(out.KBSnippets) == 0 && strings.TrimSpace(queryText) != "" {
		a.appendKBTextSnippets(ctx, accountID, queryText, &out.KBSnippets)
	}

	a.appendStyleMemory(ctx, accountID, relationRole, pronounsProfile, &out.StyleExamples)
	return out
}

func (a *Agent) appendThreadFTSHistory(ctx context.Context, accountID, threadID, ftsQuery string, seen map[string]struct{}, dst *[]string) {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT mf.msg_id, m.sender_name, mf.content_text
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
		var id, sender, txt string
		if rows.Scan(&id, &sender, &txt) == nil {
			seen[id] = struct{}{}
			*dst = append(*dst, fmt.Sprintf("%s: %s", sender, txt))
		}
	}
}

func (a *Agent) appendThreadVecHistory(ctx context.Context, accountID, threadID, queryVecJSON string, seen map[string]struct{}, dst *[]string) {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT mvi.msg_id, m.sender_name, m.content_text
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
		var id, sender, txt string
		if rows.Scan(&id, &sender, &txt) == nil {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				*dst = append(*dst, fmt.Sprintf("%s: %s", sender, txt))
			}
		}
	}
}

func (a *Agent) appendThreadRecentHistory(ctx context.Context, accountID, threadID string, seen map[string]struct{}, dst *[]string) {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT m.id, m.sender_name, m.content_text
		FROM messages m
		JOIN thread_policies tp ON tp.account_id = m.account_id AND tp.thread_id = m.thread_id AND tp.mode != 'ignore'
		WHERE m.account_id = ? AND m.thread_id = ? AND m.content_text != ''
		  AND m.is_deleted_local = 0 AND m.is_recalled = 0
		ORDER BY m.sent_at DESC
		LIMIT 6
	`, accountID, threadID)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, sender, txt string
		if rows.Scan(&id, &sender, &txt) == nil {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				*dst = append(*dst, fmt.Sprintf("%s: %s", sender, txt))
			}
		}
	}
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

func (a *Agent) appendKBTextSnippets(ctx context.Context, accountID, queryText string, dst *[]string) {
	terms := extractSearchTerms(queryText)
	if len(terms) == 0 {
		return
	}
	like := "%" + terms[0] + "%"
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT title, substr(content_text, 1, 600)
		FROM kb_documents
		WHERE (account_id = ? OR account_id IS NULL)
		  AND (title LIKE ? OR content_text LIKE ?)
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

func (a *Agent) appendStyleMemory(ctx context.Context, accountID, relationRole, pronounsProfile string, dst *[]StyleExample) {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT context_summary, approved_text
		FROM style_memory
		WHERE account_id = ? AND created_by_owner = 1
		  AND (relation_role = ? OR pronouns_profile = ?)
		ORDER BY created_at DESC
		LIMIT 4
	`, accountID, relationRole, pronounsProfile)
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
