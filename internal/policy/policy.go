// Package policy implements Vazy's per-account, per-thread 4-mode scope engine,
// contact personas, anti-loop suppression, human takeover cooldowns, and quiet hours.
package policy

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"vazy/internal/storage"
	"vazy/internal/zalo"
)

// Mode represents the AI behavior level on a specific (account_id, thread_id) scope.
type Mode string

const (
	ModeIgnore     Mode = "ignore"
	ModeObserve    Mode = "observe"
	ModeCopilot    Mode = "copilot"
	ModeAutonomous Mode = "autonomous"

	DefaultTakeoverDuration        = 30 * time.Minute
	DefaultTakeoverCooldownMinutes = 30
	MaxTakeoverCooldownMinutes     = 1440
	MaxCustomPromptRunes           = 4000
	DefaultConfidence              = 0.85
	defaultThreadType              = "user"
	maxRecentBotSent               = 2048

	ReplyToneNatural      = "natural"
	ReplyToneConcise      = "concise"
	ReplyToneWarm         = "warm"
	ReplyToneProfessional = "professional"
	ReplyToneCasual       = "casual"

	ReplyLanguageAuto = "auto"
	ReplyLanguageVI   = "vi"
	ReplyLanguageEN   = "en"

	ReplyLengthShort    = "short"
	ReplyLengthMedium   = "medium"
	ReplyLengthDetailed = "detailed"

	GroupReplyAll                 = "all"
	GroupReplyMentionsOrQuestions = "mentions_or_questions"
	GroupReplyMentionsOnly        = "mentions_only"

	TaskCreationAuto       = "auto"
	TaskCreationConfirm    = "confirm"
	TaskConfirmByAssignee  = "assignee"
	TaskConfirmByRequester = "requester"
)

var (
	// ErrInvalidScope indicates invalid scope parameters such as mode or confidence threshold.
	ErrInvalidScope = errors.New("invalid thread scope policy")
)

var validModes = []Mode{ModeIgnore, ModeObserve, ModeCopilot, ModeAutonomous}
var validThreadTypes = []string{defaultThreadType, "group"}
var validRelationRoles = []string{"boss", "client", "colleague", "vendor", "partner", "personal", "contact"}
var validPronounProfiles = []string{"anh_em", "chi_em", "em_anh", "minh_ban", "neutral"}
var validReplyTones = []string{ReplyToneNatural, ReplyToneConcise, ReplyToneWarm, ReplyToneProfessional, ReplyToneCasual}
var validReplyLanguages = []string{ReplyLanguageAuto, ReplyLanguageVI, ReplyLanguageEN}
var validReplyLengths = []string{ReplyLengthShort, ReplyLengthMedium, ReplyLengthDetailed}
var validGroupReplyPolicies = []string{GroupReplyAll, GroupReplyMentionsOrQuestions, GroupReplyMentionsOnly}
var validTaskCreationModes = []string{TaskCreationAuto, TaskCreationConfirm}
var validTaskConfirmBy = []string{TaskConfirmByAssignee, TaskConfirmByRequester}

// QuietHours configures optional local-time suppression of autonomous/copilot drafts.
type QuietHours struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start,omitempty"`    // HH:MM
	End      string `json:"end,omitempty"`      // HH:MM
	Timezone string `json:"timezone,omitempty"` // IANA TZ
}

// Scope models a persisted thread_policies row and matches SPEC.md §9.1 ScopeDTO.
type Scope struct {
	AccountID               string      `json:"account_id"`
	ThreadID                string      `json:"thread_id"`
	ThreadType              string      `json:"thread_type"`
	DisplayName             string      `json:"display_name"`
	Alias                   string      `json:"alias,omitempty"`
	OriginalName            string      `json:"original_name,omitempty"`
	AvatarURL               string      `json:"avatar_url"`
	Labels                  []string    `json:"labels"`
	Mode                    Mode        `json:"mode"`
	RelationRole            string      `json:"relation_role"`
	PronounsProfile         string      `json:"pronouns_profile"`
	AllowAutoTask           bool        `json:"allow_auto_task"`
	AllowStatusQuery        bool        `json:"allow_status_query"`
	ConfidenceThreshold     float64     `json:"confidence_threshold"`
	TakeoverUntil           int64       `json:"takeover_until"`
	QuietHours              *QuietHours `json:"quiet_hours,omitempty"`
	CustomPrompt            string      `json:"custom_prompt"`
	ReplyTone               string      `json:"reply_tone"`
	ReplyLanguage           string      `json:"reply_language"`
	ReplyLength             string      `json:"reply_length"`
	QuoteReply              bool        `json:"quote_reply"`
	GroupReplyPolicy        string      `json:"group_reply_policy"`
	TakeoverCooldownMinutes int         `json:"takeover_cooldown_minutes"`
	TaskCreationMode        string      `json:"task_creation_mode"`
	TaskConfirmBy           string      `json:"task_confirm_by"`
}

// ScopeUpdate specifies mutable fields for PUT /api/v1/scopes/{account_id}/{thread_id}.
type ScopeUpdate struct {
	ThreadType              *string     `json:"thread_type,omitempty"`
	DisplayName             *string     `json:"display_name,omitempty"`
	AvatarURL               *string     `json:"avatar_url,omitempty"`
	Labels                  *[]string   `json:"labels,omitempty"`
	Mode                    *Mode       `json:"mode,omitempty"`
	RelationRole            *string     `json:"relation_role,omitempty"`
	PronounsProfile         *string     `json:"pronouns_profile,omitempty"`
	AllowAutoTask           *bool       `json:"allow_auto_task,omitempty"`
	AllowStatusQuery        *bool       `json:"allow_status_query,omitempty"`
	ConfidenceThreshold     *float64    `json:"confidence_threshold,omitempty"`
	QuietHours              *QuietHours `json:"quiet_hours,omitempty"`
	CustomPrompt            *string     `json:"custom_prompt,omitempty"`
	ReplyTone               *string     `json:"reply_tone,omitempty"`
	ReplyLanguage           *string     `json:"reply_language,omitempty"`
	ReplyLength             *string     `json:"reply_length,omitempty"`
	QuoteReply              *bool       `json:"quote_reply,omitempty"`
	GroupReplyPolicy        *string     `json:"group_reply_policy,omitempty"`
	TakeoverCooldownMinutes *int        `json:"takeover_cooldown_minutes,omitempty"`
	TaskCreationMode        *string     `json:"task_creation_mode,omitempty"`
	TaskConfirmBy           *string     `json:"task_confirm_by,omitempty"`
}

// EvaluationAction indicates what the AI pipeline should do with an incoming event.
type EvaluationAction string

const (
	ActionDropIgnore   EvaluationAction = "drop_ignore"
	ActionDropAntiLoop EvaluationAction = "drop_anti_loop"
	ActionTakeover     EvaluationAction = "takeover"
	ActionObserve      EvaluationAction = "observe"
	ActionCopilot      EvaluationAction = "copilot"
	ActionAutonomous   EvaluationAction = "autonomous"
)

// EvaluationResult contains the effective decision and resolved Scope for an incoming event.
type EvaluationResult struct {
	Action EvaluationAction
	Reason string
	Scope  Scope
}

// Engine manages thread_policies, anti-loop suppression, human takeover cooldowns, and quiet hours.
type Engine struct {
	db              *storage.DB
	defaultTimezone string
	now             func() time.Time

	mu           sync.Mutex
	recentSent   map[string]int64
	recentOrder  []string
	upsertShards [64]sync.Mutex
}

func (e *Engine) scopeShardLock(accountID, threadID string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(accountID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(threadID))
	return &e.upsertShards[h.Sum32()%uint32(len(e.upsertShards))]
}

type sqlRunner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// NewEngine constructs a policy Engine backed by db.
func NewEngine(db *storage.DB, defaultTimezone string, nowFn func() time.Time) (*Engine, error) {
	if db == nil {
		return nil, errors.New("db must not be nil")
	}
	if strings.TrimSpace(defaultTimezone) == "" {
		defaultTimezone = "Asia/Ho_Chi_Minh"
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Engine{
		db:              db,
		defaultTimezone: defaultTimezone,
		now:             nowFn,
		recentSent:      make(map[string]int64),
		recentOrder:     make([]string, 0, 256),
	}, nil
}

// DefaultScope returns the strict opt-in fail-closed scope ("ignore", allow_auto_task=false,
// allow_status_query=false) when no explicit thread_policies row exists.
// Unchecked threads are never read, stored, indexed, or passed to AI.
func DefaultScope(accountID, threadID, threadType string) Scope {
	if threadType != "group" {
		threadType = defaultThreadType
	}
	return Scope{
		AccountID:               accountID,
		ThreadID:                threadID,
		ThreadType:              threadType,
		Labels:                  []string{},
		Mode:                    ModeIgnore,
		RelationRole:            "contact",
		PronounsProfile:         "neutral",
		AllowAutoTask:           false,
		AllowStatusQuery:        false,
		ConfidenceThreshold:     DefaultConfidence,
		TakeoverUntil:           0,
		CustomPrompt:            "",
		ReplyTone:               ReplyToneNatural,
		ReplyLanguage:           ReplyLanguageAuto,
		ReplyLength:             ReplyLengthMedium,
		QuoteReply:              true,
		GroupReplyPolicy:        GroupReplyAll,
		TakeoverCooldownMinutes: DefaultTakeoverCooldownMinutes,
		TaskCreationMode:        TaskCreationAuto,
		TaskConfirmBy:           TaskConfirmByAssignee,
	}
}

const scopeResolvedNameExpr = `
	CASE
		WHEN zg.group_id IS NOT NULL OR tp.thread_type = 'group' THEN
			COALESCE(
				NULLIF(NULLIF(NULLIF(TRIM(zg.name), ''), tp.thread_id), 'Group ' || tp.thread_id),
				NULLIF(NULLIF(NULLIF(TRIM(zconv.display_name), ''), tp.thread_id), 'Group ' || tp.thread_id),
				NULLIF(NULLIF(NULLIF(TRIM(tp.display_name), ''), tp.thread_id), 'Group ' || tp.thread_id),
				NULLIF(NULLIF(TRIM(zg.name), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(zconv.display_name), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(tp.display_name), ''), tp.thread_id),
				''
			)
		ELSE
			COALESCE(
				NULLIF(NULLIF(TRIM(zc.alias), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(zc.display_name), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(zc.zalo_name), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(zconv.display_name), ''), tp.thread_id),
				NULLIF(NULLIF(TRIM(tp.display_name), ''), tp.thread_id),
				COALESCE((
					SELECT NULLIF(NULLIF(TRIM(m.sender_name), ''), tp.thread_id)
					FROM messages m
					WHERE m.account_id = tp.account_id
					  AND m.thread_id = tp.thread_id
					  AND m.sender_uid = tp.thread_id
					  AND m.is_self = 0
					  AND TRIM(m.sender_name) != ''
					  AND TRIM(m.sender_name) != tp.thread_id
					ORDER BY m.sent_at DESC
					LIMIT 1
				), ''),
				''
			)
	END
`

const scopeSelectFrom = `
	SELECT tp.account_id, tp.thread_id,
	       CASE WHEN zg.group_id IS NOT NULL THEN 'group' ELSE tp.thread_type END,
	       COALESCE(NULLIF(` + scopeResolvedNameExpr + `, ''), tp.thread_id),
	       CASE WHEN zg.group_id IS NULL AND tp.thread_type = 'user' THEN COALESCE(NULLIF(NULLIF(TRIM(zc.alias), ''), tp.thread_id), '') ELSE '' END,
	       CASE WHEN zg.group_id IS NULL AND tp.thread_type = 'user' THEN COALESCE(NULLIF(NULLIF(TRIM(zc.zalo_name), ''), tp.thread_id), '') ELSE '' END,
	       COALESCE(NULLIF(zg.avatar_url, ''), NULLIF(zc.avatar_url, ''), NULLIF(zconv.avatar_url, ''), tp.avatar_url, ''),
	       tp.labels_json,
	       tp.mode, tp.relation_role, tp.pronouns_profile, tp.allow_auto_task, tp.allow_status_query,
	       tp.confidence_threshold, tp.takeover_until, tp.quiet_hours_json,
	       tp.custom_prompt, tp.reply_tone, tp.reply_language, tp.reply_length,
	       tp.quote_reply, tp.group_reply_policy, tp.takeover_cooldown_minutes, tp.task_creation_mode, tp.task_confirm_by
	FROM thread_policies tp
	LEFT JOIN zalo_groups zg ON zg.account_id = tp.account_id AND zg.group_id = tp.thread_id
	LEFT JOIN zalo_conversations zconv ON zconv.account_id = tp.account_id AND zconv.thread_id = tp.thread_id
	LEFT JOIN zalo_contacts zc ON zc.account_id = tp.account_id AND zc.user_id = tp.thread_id AND zg.group_id IS NULL AND tp.thread_type = 'user'
`

func sanitizeThreadDisplayName(threadID, name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == strings.TrimSpace(threadID) {
		return ""
	}
	return trimmed
}

// GetScope loads the policy for (accountID, threadID), returning DefaultScope if absent.
func (e *Engine) GetScope(ctx context.Context, accountID, threadID, fallbackType string) (Scope, bool, error) {
	return e.getScopeWith(ctx, e.db.SQL(), accountID, threadID, fallbackType)
}

func (e *Engine) getScopeWith(ctx context.Context, q sqlRunner, accountID, threadID, fallbackType string) (Scope, bool, error) {
	accountID = strings.TrimSpace(accountID)
	threadID = strings.TrimSpace(threadID)
	if accountID == "" || threadID == "" {
		return Scope{}, false, fmt.Errorf("%w: account_id and thread_id are required", ErrInvalidScope)
	}

	var (
		s              Scope
		labelsJSON     string
		quietHoursJSON string
		modeStr        string
		autoTask       int
		statusQuery    int
		quoteReply     int
	)
	err := q.QueryRowContext(ctx, scopeSelectFrom+`
		WHERE tp.account_id = ? AND tp.thread_id = ?
	`, accountID, threadID).Scan(
		&s.AccountID, &s.ThreadID, &s.ThreadType, &s.DisplayName, &s.Alias, &s.OriginalName, &s.AvatarURL, &labelsJSON,
		&modeStr, &s.RelationRole, &s.PronounsProfile, &autoTask, &statusQuery,
		&s.ConfidenceThreshold, &s.TakeoverUntil, &quietHoursJSON,
		&s.CustomPrompt, &s.ReplyTone, &s.ReplyLanguage, &s.ReplyLength,
		&quoteReply, &s.GroupReplyPolicy, &s.TakeoverCooldownMinutes, &s.TaskCreationMode, &s.TaskConfirmBy,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultScope(accountID, threadID, fallbackType), false, nil
	}
	if err != nil {
		return Scope{}, false, fmt.Errorf("query thread_policy: %w", err)
	}
	s.Mode = Mode(modeStr)
	s.AllowAutoTask = autoTask == 1
	s.AllowStatusQuery = statusQuery == 1
	s.QuoteReply = quoteReply == 1
	s.Labels = decodeStringSlice(labelsJSON)
	s.QuietHours = decodeQuietHours(quietHoursJSON)
	return s, true, nil
}

// ListScopes returns all thread policies, optionally filtered by accountID.
func (e *Engine) ListScopes(ctx context.Context, accountID string) ([]Scope, error) {
	accountID = strings.TrimSpace(accountID)
	whereClause := ""
	var args []any
	if accountID != "" {
		whereClause = ` WHERE tp.account_id = ?`
		args = append(args, accountID)
	}
	// Evaluate scopeResolvedNameExpr once per row inside a CTE so sorting never
	// re-runs the correlated messages lookup 3x per thread.
	query := `
		WITH scoped AS (
			SELECT tp.account_id, tp.thread_id,
			       CASE WHEN zg.group_id IS NOT NULL THEN 'group' ELSE tp.thread_type END AS eff_thread_type,
			       (` + scopeResolvedNameExpr + `) AS resolved_name,
			       CASE WHEN zg.group_id IS NULL AND tp.thread_type = 'user' THEN COALESCE(NULLIF(NULLIF(TRIM(zc.alias), ''), tp.thread_id), '') ELSE '' END AS alias_name,
			       CASE WHEN zg.group_id IS NULL AND tp.thread_type = 'user' THEN COALESCE(NULLIF(NULLIF(TRIM(zc.zalo_name), ''), tp.thread_id), '') ELSE '' END AS orig_name,
			       COALESCE(NULLIF(zg.avatar_url, ''), NULLIF(zc.avatar_url, ''), NULLIF(zconv.avatar_url, ''), tp.avatar_url, '') AS eff_avatar,
			       tp.labels_json,
			       tp.mode, tp.relation_role, tp.pronouns_profile, tp.allow_auto_task, tp.allow_status_query,
			       tp.confidence_threshold, tp.takeover_until, tp.quiet_hours_json,
			       tp.custom_prompt, tp.reply_tone, tp.reply_language, tp.reply_length,
			       tp.quote_reply, tp.group_reply_policy, tp.takeover_cooldown_minutes, tp.task_creation_mode, tp.task_confirm_by
			FROM thread_policies tp
			LEFT JOIN zalo_groups zg ON zg.account_id = tp.account_id AND zg.group_id = tp.thread_id
			LEFT JOIN zalo_conversations zconv ON zconv.account_id = tp.account_id AND zconv.thread_id = tp.thread_id
			LEFT JOIN zalo_contacts zc ON zc.account_id = tp.account_id AND zc.user_id = tp.thread_id AND zg.group_id IS NULL AND tp.thread_type = 'user'
			` + whereClause + `
		)
		SELECT account_id, thread_id, eff_thread_type,
		       COALESCE(NULLIF(resolved_name, ''), thread_id),
		       alias_name, orig_name, eff_avatar, labels_json,
		       mode, relation_role, pronouns_profile, allow_auto_task, allow_status_query,
		       confidence_threshold, takeover_until, quiet_hours_json,
		       custom_prompt, reply_tone, reply_language, reply_length,
		       quote_reply, group_reply_policy, takeover_cooldown_minutes, task_creation_mode, task_confirm_by
		FROM scoped
		ORDER BY CASE WHEN mode != 'ignore' THEN 0 ELSE 1 END,
		         CASE WHEN resolved_name != '' THEN 0 ELSE 1 END,
		         LOWER(COALESCE(NULLIF(resolved_name, ''), thread_id)) ASC,
		         thread_id ASC
	`

	rows, err := e.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list thread_policies: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Scope, 0)
	for rows.Next() {
		var (
			s              Scope
			labelsJSON     string
			quietHoursJSON string
			modeStr        string
			autoTask       int
			statusQuery    int
			quoteReply     int
		)
		if err := rows.Scan(
			&s.AccountID, &s.ThreadID, &s.ThreadType, &s.DisplayName, &s.Alias, &s.OriginalName, &s.AvatarURL, &labelsJSON,
			&modeStr, &s.RelationRole, &s.PronounsProfile, &autoTask, &statusQuery,
			&s.ConfidenceThreshold, &s.TakeoverUntil, &quietHoursJSON,
			&s.CustomPrompt, &s.ReplyTone, &s.ReplyLanguage, &s.ReplyLength,
			&quoteReply, &s.GroupReplyPolicy, &s.TakeoverCooldownMinutes, &s.TaskCreationMode, &s.TaskConfirmBy,
		); err != nil {
			return nil, fmt.Errorf("scan thread_policy: %w", err)
		}
		s.Mode = Mode(modeStr)
		s.AllowAutoTask = autoTask == 1
		s.AllowStatusQuery = statusQuery == 1
		s.QuoteReply = quoteReply == 1
		s.Labels = decodeStringSlice(labelsJSON)
		s.QuietHours = decodeQuietHours(quietHoursJSON)
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpsertScope creates or updates a thread policy after validating all enums and bounds.
func (e *Engine) UpsertScope(ctx context.Context, accountID, threadID string, upd ScopeUpdate) (Scope, error) {
	accountID = strings.TrimSpace(accountID)
	threadID = strings.TrimSpace(threadID)
	if accountID == "" || threadID == "" {
		return Scope{}, fmt.Errorf("%w: account_id and thread_id are required", ErrInvalidScope)
	}

	fallbackType := defaultThreadType
	if upd.ThreadType != nil && *upd.ThreadType != "" {
		fallbackType = *upd.ThreadType
	}

	shardMu := e.scopeShardLock(accountID, threadID)
	shardMu.Lock()
	defer shardMu.Unlock()

	tx, err := e.db.BeginImmediate(ctx)
	if err != nil {
		return Scope{}, fmt.Errorf("begin upsert scope tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	cur, _, err := e.getScopeWith(ctx, tx, accountID, threadID, fallbackType)
	if err != nil {
		return Scope{}, err
	}
	prevMode := cur.Mode

	if upd.ThreadType != nil {
		tt := strings.TrimSpace(*upd.ThreadType)
		if !slices.Contains(validThreadTypes, tt) {
			return Scope{}, fmt.Errorf("%w: invalid thread_type %q", ErrInvalidScope, tt)
		}
		cur.ThreadType = tt
	}
	if upd.DisplayName != nil {
		cur.DisplayName = sanitizeThreadDisplayName(threadID, *upd.DisplayName)
	} else {
		cur.DisplayName = sanitizeThreadDisplayName(threadID, cur.DisplayName)
	}
	if upd.AvatarURL != nil {
		cur.AvatarURL = strings.TrimSpace(*upd.AvatarURL)
	}
	if upd.Labels != nil {
		cur.Labels = normalizeLabels(*upd.Labels)
	}
	if upd.Mode != nil {
		m := Mode(strings.TrimSpace(string(*upd.Mode)))
		if !slices.Contains(validModes, m) {
			return Scope{}, fmt.Errorf("%w: invalid mode %q", ErrInvalidScope, m)
		}
		if cur.Mode != m && (m == ModeCopilot || m == ModeAutonomous) {
			// Switching into an active AI mode clears stale human-takeover cooldown immediately.
			cur.TakeoverUntil = 0
		}
		cur.Mode = m
	}
	if upd.RelationRole != nil {
		role := strings.TrimSpace(*upd.RelationRole)
		if !slices.Contains(validRelationRoles, role) {
			return Scope{}, fmt.Errorf("%w: invalid relation_role %q", ErrInvalidScope, role)
		}
		cur.RelationRole = role
	}
	if upd.PronounsProfile != nil {
		pp := strings.TrimSpace(*upd.PronounsProfile)
		if !slices.Contains(validPronounProfiles, pp) {
			return Scope{}, fmt.Errorf("%w: invalid pronouns_profile %q", ErrInvalidScope, pp)
		}
		cur.PronounsProfile = pp
	}
	if upd.AllowAutoTask != nil {
		cur.AllowAutoTask = *upd.AllowAutoTask
	}
	if upd.AllowStatusQuery != nil {
		cur.AllowStatusQuery = *upd.AllowStatusQuery
	}
	if upd.ConfidenceThreshold != nil {
		th := *upd.ConfidenceThreshold
		if th < 0 || th > 1 {
			return Scope{}, fmt.Errorf("%w: confidence_threshold must be between 0 and 1", ErrInvalidScope)
		}
		cur.ConfidenceThreshold = th
	}
	if upd.QuietHours != nil {
		if err := validateQuietHours(upd.QuietHours, e.defaultTimezone); err != nil {
			return Scope{}, err
		}
		cur.QuietHours = upd.QuietHours
	}
	if upd.CustomPrompt != nil {
		cleaned, err := sanitizeCustomPrompt(*upd.CustomPrompt)
		if err != nil {
			return Scope{}, err
		}
		cur.CustomPrompt = cleaned
	}
	if upd.ReplyTone != nil {
		tone := strings.TrimSpace(*upd.ReplyTone)
		if !slices.Contains(validReplyTones, tone) {
			return Scope{}, fmt.Errorf("%w: invalid reply_tone %q", ErrInvalidScope, tone)
		}
		cur.ReplyTone = tone
	}
	if upd.ReplyLanguage != nil {
		lang := strings.TrimSpace(*upd.ReplyLanguage)
		if !slices.Contains(validReplyLanguages, lang) {
			return Scope{}, fmt.Errorf("%w: invalid reply_language %q", ErrInvalidScope, lang)
		}
		cur.ReplyLanguage = lang
	}
	if upd.ReplyLength != nil {
		length := strings.TrimSpace(*upd.ReplyLength)
		if !slices.Contains(validReplyLengths, length) {
			return Scope{}, fmt.Errorf("%w: invalid reply_length %q", ErrInvalidScope, length)
		}
		cur.ReplyLength = length
	}
	if upd.QuoteReply != nil {
		cur.QuoteReply = *upd.QuoteReply
	}
	if upd.GroupReplyPolicy != nil {
		gp := strings.TrimSpace(*upd.GroupReplyPolicy)
		if !slices.Contains(validGroupReplyPolicies, gp) {
			return Scope{}, fmt.Errorf("%w: invalid group_reply_policy %q", ErrInvalidScope, gp)
		}
		cur.GroupReplyPolicy = gp
	}
	if upd.TakeoverCooldownMinutes != nil {
		mins := *upd.TakeoverCooldownMinutes
		if mins < 0 || mins > MaxTakeoverCooldownMinutes {
			return Scope{}, fmt.Errorf("%w: takeover_cooldown_minutes must be between 0 and %d", ErrInvalidScope, MaxTakeoverCooldownMinutes)
		}
		cur.TakeoverCooldownMinutes = mins
		if mins == 0 {
			// Disabling automatic takeover cooldown immediately clears any active pause.
			cur.TakeoverUntil = 0
		}
	}
	if upd.TaskCreationMode != nil {
		tcm := strings.TrimSpace(*upd.TaskCreationMode)
		if !slices.Contains(validTaskCreationModes, tcm) {
			return Scope{}, fmt.Errorf("%w: invalid task_creation_mode %q", ErrInvalidScope, tcm)
		}
		cur.TaskCreationMode = tcm
	}
	if upd.TaskConfirmBy != nil {
		tcb := strings.TrimSpace(*upd.TaskConfirmBy)
		if !slices.Contains(validTaskConfirmBy, tcb) {
			return Scope{}, fmt.Errorf("%w: invalid task_confirm_by %q", ErrInvalidScope, tcb)
		}
		cur.TaskConfirmBy = tcb
	}

	if err := e.saveScopeWith(ctx, tx, cur); err != nil {
		return Scope{}, err
	}
	if err := tx.Commit(); err != nil {
		return Scope{}, fmt.Errorf("commit upsert scope tx: %w", err)
	}
	e.db.MarkDirty()

	if prevMode == ModeIgnore && cur.Mode != ModeIgnore {
		e.backfillThreadFTS(ctx, accountID, threadID)
	}
	saved, found, err := e.GetScope(ctx, accountID, threadID, cur.ThreadType)
	if err == nil && found {
		return saved, nil
	}
	return cur, nil
}

const maxBackfillFTSMessages = 500

// backfillThreadFTS indexes previously synced visible messages for a thread when
// the owner opts it in from 'ignore' to an active AI mode, skipping E2EE/recalled/control messages.
func (e *Engine) backfillThreadFTS(ctx context.Context, accountID, threadID string) {
	type ftsRow struct {
		id, text, media string
	}
	toIndex := func() []ftsRow {
		rows, err := e.db.SQL().QueryContext(ctx, `
			SELECT m.id, m.msg_type, m.content_text, m.media_extract
			FROM messages m
			WHERE m.account_id = ? AND m.thread_id = ?
			  AND m.is_deleted_local = 0 AND m.is_recalled = 0
			  AND m.msg_type != ?
			  AND TRIM(m.content_text) != ''
			  AND NOT EXISTS (SELECT 1 FROM message_fts_index mfi WHERE mfi.msg_id = m.id)
			ORDER BY m.sent_at DESC
			LIMIT ?
		`, accountID, threadID, zalo.MsgTypeE2EE, maxBackfillFTSMessages)
		if err != nil {
			return nil
		}
		defer func() { _ = rows.Close() }()

		var out []ftsRow
		for rows.Next() {
			var id, msgType, text, media string
			if rows.Scan(&id, &msgType, &text, &media) != nil {
				continue
			}
			trimmed := strings.TrimSpace(text)
			if trimmed == "" || zalo.IsEncryptedMsgType(msgType) || zalo.IsEncryptedE2EEPayload(trimmed) || zalo.IsControlMessage(msgType, trimmed) {
				continue
			}
			out = append(out, ftsRow{id: id, text: trimmed, media: media})
		}
		return out
	}()
	if len(toIndex) == 0 {
		return
	}

	tx, err := e.db.BeginImmediate(ctx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range toIndex {
		if err := storage.EnsureMessageFTS(ctx, tx, r.id, accountID, threadID, r.text, r.media); err != nil {
			return
		}
	}
	if tx.Commit() == nil {
		e.db.MarkDirty()
	}
}

// HasEnabledScopes reports whether accountID has at least one opted-in thread (mode != 'ignore').
func (e *Engine) HasEnabledScopes(ctx context.Context, accountID string) (bool, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return false, nil
	}
	var exists int
	if err := e.db.SQL().QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM thread_policies WHERE account_id = ? AND mode != 'ignore')
	`, accountID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check enabled thread_policies: %w", err)
	}
	return exists == 1, nil
}

// EnsureThreadKnown inserts a default opt-in-disabled ('ignore') thread_policies row if one
// does not already exist, keeping display_name/avatar_url fresh without altering operator-configured policy fields.
func (e *Engine) EnsureThreadKnown(ctx context.Context, accountID, threadID, threadType, displayName, avatarURL string) error {
	accountID = strings.TrimSpace(accountID)
	threadID = strings.TrimSpace(threadID)
	if accountID == "" || threadID == "" {
		return nil
	}
	if !slices.Contains(validThreadTypes, threadType) {
		threadType = defaultThreadType
	}
	now := e.now().UTC().Unix()
	cleanName := sanitizeThreadDisplayName(threadID, displayName)
	if _, err := e.db.SQL().ExecContext(ctx, `
		INSERT INTO thread_policies (
			account_id, thread_id, thread_type, display_name, avatar_url, labels_json,
			mode, relation_role, pronouns_profile, allow_auto_task, allow_status_query,
			confidence_threshold, takeover_until, quiet_hours_json, updated_at
		) VALUES (?, ?, ?, ?, ?, '[]', 'ignore', 'contact', 'neutral', 0, 0, ?, 0, '{}', ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET
			thread_type = CASE WHEN excluded.thread_type = 'group' THEN 'group' ELSE thread_policies.thread_type END,
			display_name = CASE
				WHEN excluded.display_name != '' AND excluded.display_name != excluded.thread_id THEN excluded.display_name
				WHEN thread_policies.display_name = thread_policies.thread_id THEN ''
				ELSE thread_policies.display_name
			END,
			avatar_url = CASE WHEN excluded.avatar_url != '' THEN excluded.avatar_url ELSE thread_policies.avatar_url END,
			updated_at = excluded.updated_at
	`, accountID, threadID, threadType, cleanName, strings.TrimSpace(avatarURL), DefaultConfidence, now); err != nil {
		return fmt.Errorf("ensure thread_policy: %w", err)
	}
	e.db.MarkDirty()
	return nil
}

// TriggerTakeover activates or extends the human takeover cooldown on (accountID, threadID).
// If duration <= 0, takeover is cleared immediately (takeover_until = 0).
func (e *Engine) TriggerTakeover(ctx context.Context, accountID, threadID, fallbackType string, duration time.Duration) (int64, error) {
	accountID = strings.TrimSpace(accountID)
	threadID = strings.TrimSpace(threadID)
	if accountID == "" || threadID == "" {
		return 0, fmt.Errorf("%w: account_id and thread_id are required", ErrInvalidScope)
	}
	if !slices.Contains(validThreadTypes, fallbackType) {
		fallbackType = defaultThreadType
	}

	now := e.now().UTC()
	var until int64
	if duration > 0 {
		until = now.Add(duration).Unix()
	}

	if _, err := e.db.SQL().ExecContext(ctx, `
		INSERT INTO thread_policies (
			account_id, thread_id, thread_type, display_name, avatar_url, labels_json,
			mode, relation_role, pronouns_profile, allow_auto_task, allow_status_query,
			confidence_threshold, takeover_until, quiet_hours_json, updated_at
		) VALUES (?, ?, ?, '', '', '[]', 'ignore', 'contact', 'neutral', 0, 0, ?, ?, '{}', ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET
			takeover_until = excluded.takeover_until,
			updated_at = excluded.updated_at
	`, accountID, threadID, fallbackType, DefaultConfidence, until, now.Unix()); err != nil {
		return 0, fmt.Errorf("update takeover_until: %w", err)
	}
	e.db.MarkDirty()
	return until, nil
}

// ClearTakeover clears any active human takeover cooldown on (accountID, threadID) immediately.
func (e *Engine) ClearTakeover(ctx context.Context, accountID, threadID string) error {
	_, err := e.TriggerTakeover(ctx, accountID, threadID, defaultThreadType, 0)
	return err
}

// RecordBotSent records an outbound bot-sent Zalo message ID in the bounded in-memory anti-loop cache.
func (e *Engine) RecordBotSent(accountID, zaloMsgID string) {
	accountID = strings.TrimSpace(accountID)
	zaloMsgID = strings.TrimSpace(zaloMsgID)
	if accountID == "" || zaloMsgID == "" {
		return
	}
	key := accountID + "|" + zaloMsgID
	nowUnix := e.now().UTC().Unix()

	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.recentSent[key]; !exists {
		if len(e.recentOrder) >= maxRecentBotSent {
			evict := e.recentOrder[0]
			e.recentOrder = e.recentOrder[1:]
			delete(e.recentSent, evict)
		}
		e.recentOrder = append(e.recentOrder, key)
	}
	e.recentSent[key] = nowUnix
}

// IsBotSent checks both the recent in-memory sent cache and persisted messages.is_bot_sent = 1.
func (e *Engine) IsBotSent(ctx context.Context, accountID, zaloMsgID string) (bool, error) {
	return e.IsBotSentMessage(ctx, accountID, zaloMsgID, "")
}

func (e *Engine) isBotSentMessage(ctx context.Context, accountID, zaloMsgID, cliMsgID string, queryDB bool) (bool, error) {
	accountID = strings.TrimSpace(accountID)
	zaloMsgID = strings.TrimSpace(zaloMsgID)
	cliMsgID = strings.TrimSpace(cliMsgID)
	if accountID == "" || (zaloMsgID == "" && cliMsgID == "") {
		return false, nil
	}

	e.mu.Lock()
	cached := false
	if zaloMsgID != "" {
		_, cached = e.recentSent[accountID+"|"+zaloMsgID]
	}
	if !cached && cliMsgID != "" {
		_, cached = e.recentSent[accountID+"|"+cliMsgID]
	}
	e.mu.Unlock()
	if cached {
		return true, nil
	}
	if !queryDB {
		return false, nil
	}

	if zaloMsgID != "" {
		var isBot int
		err := e.db.SQL().QueryRowContext(ctx, `
			SELECT is_bot_sent FROM messages WHERE account_id = ? AND zalo_msg_id = ?
		`, accountID, zaloMsgID).Scan(&isBot)
		if err == nil && isBot == 1 {
			return true, nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, fmt.Errorf("check is_bot_sent: %w", err)
		}
	}
	if cliMsgID != "" {
		var isBot int
		err := e.db.SQL().QueryRowContext(ctx, `
			SELECT is_bot_sent FROM messages WHERE account_id = ? AND cli_msg_id = ? LIMIT 1
		`, accountID, cliMsgID).Scan(&isBot)
		if err == nil && isBot == 1 {
			return true, nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, fmt.Errorf("check is_bot_sent by cli_msg_id: %w", err)
		}
	}
	return false, nil
}

// IsBotSentMessage checks whether either zaloMsgID or cliMsgID belongs to a recent bot-sent message
// (in-memory anti-loop cache or persisted messages.is_bot_sent = 1). Checking cliMsgID closes the
// race window where Zalo delivers the WebSocket echo before the outbound HTTP SendText response returns.
func (e *Engine) IsBotSentMessage(ctx context.Context, accountID, zaloMsgID, cliMsgID string) (bool, error) {
	return e.isBotSentMessage(ctx, accountID, zaloMsgID, cliMsgID, true)
}

// EvaluateIncoming applies policy mode, anti-loop suppression, human takeover cooldown,
// and quiet hours to decide how the AI pipeline should process an incoming Personal Zalo event.
func (e *Engine) EvaluateIncoming(ctx context.Context, ev zalo.IncomingEvent) (EvaluationResult, error) {
	scope, _, err := e.GetScope(ctx, ev.AccountID, ev.ThreadID, ev.ThreadType)
	if err != nil {
		return EvaluationResult{}, err
	}

	// 1. Anti-loop check for bot-sent echo events (always checks O(1) in-memory cache;
	// only hits SQLite when ev.IsSelf is true since bot messages always originate from self).
	botSent, err := e.isBotSentMessage(ctx, ev.AccountID, ev.ZaloMsgID, ev.CliMsgID, ev.IsSelf)
	if err != nil {
		return EvaluationResult{}, err
	}
	if botSent {
		return EvaluationResult{
			Action: ActionDropAntiLoop,
			Reason: "bot_sent_echo",
			Scope:  scope,
		}, nil
	}

	// 2. Ignore mode drops before storage and AI.
	if scope.Mode == ModeIgnore {
		return EvaluationResult{
			Action: ActionDropIgnore,
			Reason: "scope_mode_ignore",
			Scope:  scope,
		}, nil
	}

	// 3. Human takeover: when the owner sends a manual reply from phone/desktop Zalo,
	// pause autonomous auto-replies on this thread for scope.TakeoverCooldownMinutes (default 30m).
	// When TakeoverCooldownMinutes == 0, automatic cooldown pause is disabled for this thread.
	// Copilot mode only prepares pending drafts for owner approval (never auto-sends),
	// so owner replies do NOT auto-pause Copilot drafting.
	if ev.IsSelf {
		if scope.Mode == ModeAutonomous && scope.TakeoverCooldownMinutes > 0 {
			dur := time.Duration(scope.TakeoverCooldownMinutes) * time.Minute
			until, err := e.TriggerTakeover(ctx, ev.AccountID, ev.ThreadID, ev.ThreadType, dur)
			if err != nil {
				return EvaluationResult{}, err
			}
			scope.TakeoverUntil = until
			return EvaluationResult{
				Action: ActionTakeover,
				Reason: "owner_manual_reply_takeover",
				Scope:  scope,
			}, nil
		}
		return EvaluationResult{
			Action: ActionTakeover,
			Reason: "owner_manual_reply",
			Scope:  scope,
		}, nil
	}

	// 4. Active human takeover cooldown suppresses outbound AI drafts/replies (downgrades to observe).
	now := e.now().UTC()
	if scope.TakeoverUntil > now.Unix() {
		return EvaluationResult{
			Action: ActionObserve,
			Reason: "human_takeover_cooldown",
			Scope:  scope,
		}, nil
	}

	// 5. Quiet hours downgrade copilot/autonomous outbound actions to observe.
	if scope.QuietHours != nil && scope.QuietHours.Enabled && inQuietHours(now, scope.QuietHours, e.defaultTimezone) {
		if scope.Mode == ModeCopilot || scope.Mode == ModeAutonomous {
			return EvaluationResult{
				Action: ActionObserve,
				Reason: "quiet_hours_active",
				Scope:  scope,
			}, nil
		}
	}

	switch scope.Mode {
	case ModeObserve:
		return EvaluationResult{Action: ActionObserve, Reason: "scope_mode_observe", Scope: scope}, nil
	case ModeCopilot:
		return EvaluationResult{Action: ActionCopilot, Reason: "scope_mode_copilot", Scope: scope}, nil
	case ModeAutonomous:
		return EvaluationResult{Action: ActionAutonomous, Reason: "scope_mode_autonomous", Scope: scope}, nil
	case ModeIgnore:
		return EvaluationResult{Action: ActionDropIgnore, Reason: "scope_mode_ignore", Scope: scope}, nil
	default:
		return EvaluationResult{Action: ActionDropIgnore, Reason: "fallback_ignore", Scope: scope}, nil
	}
}

func (e *Engine) saveScopeWith(ctx context.Context, exec sqlRunner, s Scope) error {
	labelsJSON, err := json.Marshal(normalizeLabels(s.Labels))
	if err != nil {
		return err
	}
	quietJSON := []byte("{}")
	if s.QuietHours != nil {
		quietJSON, err = json.Marshal(s.QuietHours)
		if err != nil {
			return err
		}
	}
	now := e.now().UTC().Unix()
	cleanName := sanitizeThreadDisplayName(s.ThreadID, s.DisplayName)
	if strings.TrimSpace(s.TaskCreationMode) == "" {
		s.TaskCreationMode = TaskCreationAuto
	}
	if strings.TrimSpace(s.TaskConfirmBy) == "" {
		s.TaskConfirmBy = TaskConfirmByAssignee
	}
	_, err = exec.ExecContext(ctx, `
		INSERT INTO thread_policies (
			account_id, thread_id, thread_type, display_name, avatar_url, labels_json,
			mode, relation_role, pronouns_profile, allow_auto_task, allow_status_query,
			confidence_threshold, takeover_until, quiet_hours_json,
			custom_prompt, reply_tone, reply_language, reply_length,
			quote_reply, group_reply_policy, takeover_cooldown_minutes, task_creation_mode, task_confirm_by, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, thread_id) DO UPDATE SET
			thread_type = excluded.thread_type,
			display_name = CASE
				WHEN excluded.display_name != '' AND excluded.display_name != excluded.thread_id THEN excluded.display_name
				WHEN thread_policies.display_name = thread_policies.thread_id THEN ''
				ELSE thread_policies.display_name
			END,
			avatar_url = CASE WHEN excluded.avatar_url != '' THEN excluded.avatar_url ELSE thread_policies.avatar_url END,
			labels_json = excluded.labels_json,
			mode = excluded.mode,
			relation_role = excluded.relation_role,
			pronouns_profile = excluded.pronouns_profile,
			allow_auto_task = excluded.allow_auto_task,
			allow_status_query = excluded.allow_status_query,
			confidence_threshold = excluded.confidence_threshold,
			takeover_until = excluded.takeover_until,
			quiet_hours_json = excluded.quiet_hours_json,
			custom_prompt = excluded.custom_prompt,
			reply_tone = excluded.reply_tone,
			reply_language = excluded.reply_language,
			reply_length = excluded.reply_length,
			quote_reply = excluded.quote_reply,
			group_reply_policy = excluded.group_reply_policy,
			takeover_cooldown_minutes = excluded.takeover_cooldown_minutes,
			task_creation_mode = excluded.task_creation_mode,
			task_confirm_by = excluded.task_confirm_by,
			updated_at = excluded.updated_at
	`,
		s.AccountID, s.ThreadID, s.ThreadType, cleanName, s.AvatarURL, string(labelsJSON),
		string(s.Mode), s.RelationRole, s.PronounsProfile, boolToInt(s.AllowAutoTask), boolToInt(s.AllowStatusQuery),
		s.ConfidenceThreshold, s.TakeoverUntil, string(quietJSON),
		s.CustomPrompt, s.ReplyTone, s.ReplyLanguage, s.ReplyLength,
		boolToInt(s.QuoteReply), s.GroupReplyPolicy, s.TakeoverCooldownMinutes, s.TaskCreationMode, s.TaskConfirmBy, now,
	)
	if err != nil {
		return fmt.Errorf("upsert thread_policy: %w", err)
	}
	return nil
}

var tzLocationCache sync.Map // map[string]*time.Location

func loadLocationCached(tz string) (*time.Location, error) {
	if v, ok := tzLocationCache.Load(tz); ok {
		if loc, ok := v.(*time.Location); ok {
			return loc, nil
		}
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, err
	}
	tzLocationCache.Store(tz, loc)
	return loc, nil
}

func validateQuietHours(qh *QuietHours, defaultTZ string) error {
	if qh == nil || !qh.Enabled {
		return nil
	}
	if _, err := time.Parse("15:04", qh.Start); err != nil {
		return fmt.Errorf("%w: invalid quiet_hours.start %q", ErrInvalidScope, qh.Start)
	}
	if _, err := time.Parse("15:04", qh.End); err != nil {
		return fmt.Errorf("%w: invalid quiet_hours.end %q", ErrInvalidScope, qh.End)
	}
	tz := strings.TrimSpace(qh.Timezone)
	if tz == "" {
		tz = defaultTZ
	}
	if _, err := loadLocationCached(tz); err != nil {
		return fmt.Errorf("%w: invalid quiet_hours.timezone %q", ErrInvalidScope, tz)
	}
	return nil
}

func inQuietHours(nowUTC time.Time, qh *QuietHours, defaultTZ string) bool {
	if qh == nil || !qh.Enabled {
		return false
	}
	tz := strings.TrimSpace(qh.Timezone)
	if tz == "" {
		tz = defaultTZ
	}
	loc, err := loadLocationCached(tz)
	if err != nil {
		loc = time.UTC
	}
	startT, err1 := time.Parse("15:04", qh.Start)
	endT, err2 := time.Parse("15:04", qh.End)
	if err1 != nil || err2 != nil {
		return false
	}
	localNow := nowUTC.In(loc)
	curMin := localNow.Hour()*60 + localNow.Minute()
	startMin := startT.Hour()*60 + startT.Minute()
	endMin := endT.Hour()*60 + endT.Minute()

	if startMin == endMin {
		return true
	}
	if startMin < endMin {
		return curMin >= startMin && curMin < endMin
	}
	// Overnight range (e.g. 22:00 -> 07:00)
	return curMin >= startMin || curMin < endMin
}

func decodeStringSlice(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func decodeQuietHours(raw string) *QuietHours {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "{}" {
		return nil
	}
	var qh QuietHours
	if err := json.Unmarshal([]byte(raw), &qh); err != nil {
		return nil
	}
	if !qh.Enabled && qh.Start == "" && qh.End == "" {
		return nil
	}
	return &qh
}

func normalizeLabels(labels []string) []string {
	if len(labels) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(labels))
	out := make([]string, 0, len(labels))
	for _, l := range labels {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func sanitizeCustomPrompt(raw string) (string, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	var b strings.Builder
	b.Grow(len(normalized))
	for _, r := range normalized {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			b.WriteRune(r)
		}
	}
	cleaned := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(cleaned) > MaxCustomPromptRunes {
		return "", fmt.Errorf("%w: custom_prompt exceeds maximum length of %d characters", ErrInvalidScope, MaxCustomPromptRunes)
	}
	return cleaned, nil
}
