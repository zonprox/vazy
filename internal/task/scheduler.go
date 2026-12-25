package task

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"vazy/internal/logging"
)

// Notifier delivers proactive owner digests and overdue nudges (e.g., via zalobot.BotManager).
type Notifier interface {
	SendNotification(ctx context.Context, accountID string, text string, parseMode string) error
}

const (
	defaultStaleTaskThreshold = 24 * time.Hour
	defaultFollowupCooldown   = 24 * time.Hour
	defaultFollowupDueWindow  = 24 * time.Hour
	defaultOverdueCooldown    = 4 * time.Hour
)

// SchedulerConfig configures daily Morning Brief, EOD Digest, overdue nudges, and owner follow-ups.
type SchedulerConfig struct {
	Timezone           string
	MorningTime        string // HH:MM
	EODTime            string // HH:MM
	TickInterval       time.Duration
	StaleTaskThreshold time.Duration
	FollowupCooldown   time.Duration
	FollowupDueWindow  time.Duration
	OnFollowup         func(ctx context.Context, t Task, message string)
}

// Scheduler runs proactive Morning Brief, EOD Digest, overdue nudges, and owner-only task progress follow-ups.
type Scheduler struct {
	tasks             *Service
	notifier          Notifier
	logger            *slog.Logger
	loc               *time.Location
	morning           string
	eod               string
	tick              time.Duration
	staleThreshold    time.Duration
	followupCooldown  time.Duration
	followupDueWindow time.Duration
	onFollowup        func(ctx context.Context, t Task, message string)
	now               func() time.Time

	mu               sync.Mutex
	lastMorning      string
	lastEOD          string
	nudgedOverdueAt  map[string]int64
	nudgedFollowupAt map[string]int64
}

// NewScheduler constructs a proactive task Scheduler.
func NewScheduler(tasks *Service, notifier Notifier, cfg SchedulerConfig, logger *slog.Logger, nowFn func() time.Time) (*Scheduler, error) {
	if tasks == nil {
		return nil, fmt.Errorf("tasks service must not be nil")
	}
	tz := strings.TrimSpace(cfg.Timezone)
	if tz == "" {
		tz = "Asia/Ho_Chi_Minh"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("load scheduler timezone %q: %w", tz, err)
	}
	morning := strings.TrimSpace(cfg.MorningTime)
	if morning == "" {
		morning = "08:00"
	}
	eod := strings.TrimSpace(cfg.EODTime)
	if eod == "" {
		eod = "17:30"
	}
	tick := cfg.TickInterval
	if tick <= 0 {
		tick = time.Minute
	}
	staleThreshold := cfg.StaleTaskThreshold
	if staleThreshold <= 0 {
		staleThreshold = defaultStaleTaskThreshold
	}
	followupCooldown := cfg.FollowupCooldown
	if followupCooldown <= 0 {
		followupCooldown = defaultFollowupCooldown
	}
	followupDueWindow := cfg.FollowupDueWindow
	if followupDueWindow <= 0 {
		followupDueWindow = defaultFollowupDueWindow
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Scheduler{
		tasks:             tasks,
		notifier:          notifier,
		logger:            logger,
		loc:               loc,
		morning:           morning,
		eod:               eod,
		tick:              tick,
		staleThreshold:    staleThreshold,
		followupCooldown:  followupCooldown,
		followupDueWindow: followupDueWindow,
		onFollowup:        cfg.OnFollowup,
		now:               nowFn,
		nudgedOverdueAt:   make(map[string]int64),
		nudgedFollowupAt:  make(map[string]int64),
	}, nil
}

// Run ticks until ctx is cancelled, evaluating Morning Brief, EOD Digest, and overdue nudges.
func (s *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(s.tick)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Step(ctx)
		}
	}
}

// Step evaluates one scheduler tick deterministically (useful for unit tests and cron ticks).
func (s *Scheduler) Step(ctx context.Context) {
	now := s.now().In(s.loc)
	dayKey := now.Format("2006-01-02")
	hhmm := now.Format("15:04")
	nowUnix := now.UTC().Unix()

	// 1. Overdue commitment detection & nudge.
	nudgedThisStep := make(map[string]struct{})
	if overdue, err := s.tasks.MarkOverdueAndList(ctx, nowUnix); err == nil && len(overdue) > 0 {
		for _, t := range overdue {
			nudgedThisStep[t.ID] = struct{}{}
			if s.notifier != nil && s.canNudgeOverdue(t.ID, now.Unix()) {
				msg := fmt.Sprintf("*Overdue Task* [%s]\n• %s (status: %s)", sanitizeBotMarkdown(safeAccountLabel(t.AccountLabel)), sanitizeBotMarkdown(t.Title), t.Status)
				if err := s.notifier.SendNotification(ctx, t.AccountID, msg, "markdown"); err != nil {
					s.logger.Debug("overdue nudge notification skipped", "task_id", t.ID, "error", err)
				} else {
					s.recordNudgeOverdue(t.ID, now.Unix())
				}
			}
		}
	}

	// 2. Owner-only proactive task progress follow-ups (never sends outbound messages to contacts).
	if followups, err := s.tasks.QueryTasksNeedingFollowup(ctx, nowUnix, s.staleThreshold, s.followupCooldown, s.followupDueWindow); err == nil && len(followups) > 0 {
		for _, t := range followups {
			if _, alreadyOverdue := nudgedThisStep[t.ID]; alreadyOverdue {
				continue
			}
			if !s.canNudgeFollowup(t.ID, now.Unix()) {
				continue
			}
			msg := formatOwnerFollowupMessage(t)
			delivered := false
			if s.notifier != nil {
				if err := s.notifier.SendNotification(ctx, t.AccountID, msg, "markdown"); err != nil {
					s.logger.Debug("task followup notification skipped", "task_id", t.ID, "error", err)
				} else {
					delivered = true
				}
			}
			if s.onFollowup != nil {
				s.onFollowup(ctx, t, msg)
				delivered = true
			}
			if delivered {
				s.recordNudgeFollowup(t.ID, now.Unix())
				if err := s.tasks.MarkFollowupSent(ctx, t.ID, nowUnix); err != nil {
					s.logger.Debug("mark followup sent failed", "task_id", t.ID, "error", err)
				}
			}
		}
	}

	// 3. Morning Brief (>= configured HH:MM local time, once per YYYY-MM-DD).
	if hhmm >= s.morning && s.markDaily(&s.lastMorning, dayKey) {
		if brief, err := s.BuildDigest(ctx, "Morning Brief", ""); err == nil && brief != "" && s.notifier != nil {
			if err := s.notifier.SendNotification(ctx, "", brief, "markdown"); err != nil {
				s.logger.Debug("morning brief notification skipped", "error", err)
			}
		}
	}

	// 3. EOD Digest (>= configured HH:MM local time, once per YYYY-MM-DD).
	if hhmm >= s.eod && s.markDaily(&s.lastEOD, dayKey) {
		if digest, err := s.BuildDigest(ctx, "EOD Digest", ""); err == nil && digest != "" && s.notifier != nil {
			if err := s.notifier.SendNotification(ctx, "", digest, "markdown"); err != nil {
				s.logger.Debug("eod digest notification skipped", "error", err)
			}
		}
	}
}

// BuildDigest formats a concise multi-account brief/digest for owner delivery.
func (s *Service) BuildDigest(ctx context.Context, heading, accountID string) (string, error) {
	items, err := s.QueryForOwner(ctx, accountID, false)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return fmt.Sprintf("*%s*\nNo open tasks.", heading), nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "*%s* (%d open)\n", heading, len(items))
	limit := min(len(items), 15)
	for i := range limit {
		t := items[i]
		fmt.Fprintf(&b, "• [%s] %s — %s (%d%%)\n", sanitizeBotMarkdown(safeAccountLabel(t.AccountLabel)), sanitizeBotMarkdown(t.Title), t.Status, t.ProgressPct)
	}
	if len(items) > limit {
		fmt.Fprintf(&b, "…and %d more.", len(items)-limit)
	}
	return strings.TrimSpace(b.String()), nil
}

// BuildDigest forwards to Service.BuildDigest.
func (s *Scheduler) BuildDigest(ctx context.Context, heading, accountID string) (string, error) {
	return s.tasks.BuildDigest(ctx, heading, accountID)
}

func (s *Scheduler) markDaily(slot *string, dayKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if *slot == dayKey {
		return false
	}
	*slot = dayKey
	return true
}

func (s *Scheduler) canNudgeOverdue(taskID string, nowUnix int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return canNudgeLocked(s.nudgedOverdueAt, taskID, nowUnix, defaultOverdueCooldown)
}

func (s *Scheduler) recordNudgeOverdue(taskID string, nowUnix int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recordNudgeLocked(s.nudgedOverdueAt, taskID, nowUnix)
}

func (s *Scheduler) canNudgeFollowup(taskID string, nowUnix int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return canNudgeLocked(s.nudgedFollowupAt, taskID, nowUnix, s.followupCooldown)
}

func (s *Scheduler) recordNudgeFollowup(taskID string, nowUnix int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recordNudgeLocked(s.nudgedFollowupAt, taskID, nowUnix)
}

func canNudgeLocked(m map[string]int64, taskID string, nowUnix int64, cooldown time.Duration) bool {
	prev, ok := m[taskID]
	if !ok {
		return true
	}
	return nowUnix-prev >= max(int64(cooldown.Seconds()), 0)
}

func recordNudgeLocked(m map[string]int64, taskID string, nowUnix int64) {
	if len(m) > 1024 {
		cutoff := nowUnix - 86400
		for k, ts := range m {
			if ts < cutoff {
				delete(m, k)
			}
		}
	}
	m[taskID] = nowUnix
}

func safeAccountLabel(label string) string {
	if strings.TrimSpace(label) == "" {
		return "Account"
	}
	return label
}

func sanitizeBotMarkdown(s string) string {
	clean := logging.SanitizeString(strings.TrimSpace(s))
	clean = strings.NewReplacer("*", "", "`", "'", "_", " ").Replace(clean)
	if !utf8.ValidString(clean) {
		clean = strings.ToValidUTF8(clean, "")
	}
	return clean
}

func formatOwnerFollowupMessage(t Task) string {
	var b strings.Builder
	fmt.Fprintf(&b, "*Task Progress Check-In* [%s]\n• %s (%s, %d%%)", sanitizeBotMarkdown(safeAccountLabel(t.AccountLabel)), sanitizeBotMarkdown(t.Title), t.Status, t.ProgressPct)
	if threadName := strings.TrimSpace(t.SourceThreadName); threadName != "" {
		fmt.Fprintf(&b, "\nFrom: %s", sanitizeBotMarkdown(threadName))
	}
	fmt.Fprintf(&b, "\nID: `%s` — Reply `/progress %s <0-100%%> [note]` to update.", t.ID, t.ID)
	return b.String()
}
