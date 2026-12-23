package task

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Notifier delivers proactive owner digests and overdue nudges (e.g., via zalobot.BotManager).
type Notifier interface {
	SendNotification(ctx context.Context, accountID string, text string, parseMode string) error
}

// SchedulerConfig configures daily Morning Brief, EOD Digest, and overdue nudge checks.
type SchedulerConfig struct {
	Timezone     string
	MorningTime  string // HH:MM
	EODTime      string // HH:MM
	TickInterval time.Duration
}

// Scheduler runs proactive Morning Brief, EOD Digest, and overdue task nudges.
type Scheduler struct {
	tasks    *Service
	notifier Notifier
	logger   *slog.Logger
	loc      *time.Location
	morning  string
	eod      string
	tick     time.Duration
	now      func() time.Time

	mu           sync.Mutex
	lastMorning  string
	lastEOD      string
	nudgedTaskAt map[string]int64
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
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Scheduler{
		tasks:        tasks,
		notifier:     notifier,
		logger:       logger,
		loc:          loc,
		morning:      morning,
		eod:          eod,
		tick:         tick,
		now:          nowFn,
		nudgedTaskAt: make(map[string]int64),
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

	// 1. Overdue commitment detection & nudge.
	if overdue, err := s.tasks.MarkOverdueAndList(ctx, now.UTC().Unix()); err == nil && len(overdue) > 0 {
		for _, t := range overdue {
			if s.shouldNudge(t.ID, now.Unix()) && s.notifier != nil {
				msg := fmt.Sprintf("*Overdue Task* [%s]\n• %s (status: %s)", safeAccountLabel(t.AccountLabel), t.Title, t.Status)
				if err := s.notifier.SendNotification(ctx, t.AccountID, msg, "markdown"); err != nil {
					s.logger.Debug("overdue nudge notification skipped", "task_id", t.ID, "error", err)
				}
			}
		}
	}

	// 2. Morning Brief (>= configured HH:MM local time, once per YYYY-MM-DD).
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
		fmt.Fprintf(&b, "• [%s] %s — %s (%d%%)\n", safeAccountLabel(t.AccountLabel), t.Title, t.Status, t.ProgressPct)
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

func (s *Scheduler) shouldNudge(taskID string, nowUnix int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.nudgedTaskAt) > 1024 {
		cutoff := nowUnix - 86400
		for k, ts := range s.nudgedTaskAt {
			if ts < cutoff {
				delete(s.nudgedTaskAt, k)
			}
		}
	}
	if prev, ok := s.nudgedTaskAt[taskID]; ok && nowUnix-prev < 4*3600 {
		return false
	}
	s.nudgedTaskAt[taskID] = nowUnix
	return true
}

func safeAccountLabel(label string) string {
	if strings.TrimSpace(label) == "" {
		return "Account"
	}
	return label
}
