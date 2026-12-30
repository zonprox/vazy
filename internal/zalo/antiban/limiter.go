// Package antiban provides per-account tiered rate limiting, human-like pacing jitter,
// per-thread send cooldowns, rolling hourly outbound caps, and an adaptive escalating
// circuit breaker to protect Personal Zalo accounts from abuse or spam flags.
package antiban

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
)

// BreakerState represents the circuit breaker state of an account limiter.
type BreakerState string

const (
	StateClosed   BreakerState = "closed"
	StateOpen     BreakerState = "open"
	StateHalfOpen BreakerState = "half_open"
)

// ActionClass categorizes outbound Personal Zalo calls by anti-ban risk profile.
type ActionClass uint8

const (
	// ClassRead covers low-risk reads (keepalive, profile lookup, cloud history).
	ClassRead ActionClass = iota
	// ClassWrite covers user-visible outbound mutations (send message, reaction, typing).
	ClassWrite
	// ClassBulk covers bulk directory / metadata chunk calls (friends list, group batches).
	ClassBulk
	// ClassUpload covers chunked media/file uploads (max 2 concurrent uploads + 150-400ms chunk pacing).
	ClassUpload
	// ClassDestructive covers high-risk social/group actions (3s minimum spacing + 25/hr rolling cap).
	ClassDestructive
)

var (
	// ErrCircuitOpen is returned when the account circuit breaker is open.
	ErrCircuitOpen = errors.New("account antiban circuit breaker open")
	// ErrHourlyQuotaExceeded is returned when an account reaches its safe hourly outbound write cap.
	ErrHourlyQuotaExceeded = errors.New("account hourly outbound anti-ban quota reached")
	// ErrDestructiveQuotaExceeded is returned when an account reaches its hourly destructive action cap.
	ErrDestructiveQuotaExceeded = errors.New("account hourly destructive anti-ban quota reached")
)

// Config configures the token bucket, tiered human pacing jitter, hourly write/destructive caps,
// upload concurrency, per-thread cooldowns, and adaptive circuit breaker.
type Config struct {
	Capacity              float64
	RefillPerSecond       float64
	MinJitter             time.Duration
	MaxJitter             time.Duration
	WriteMinJitter        time.Duration
	WriteMaxJitter        time.Duration
	BulkMinJitter         time.Duration
	BulkMaxJitter         time.Duration
	UploadMinJitter       time.Duration
	UploadMaxJitter       time.Duration
	MaxConcurrentUploads  int
	PerThreadCooldown     time.Duration
	DestructiveMinSpacing time.Duration
	MaxWritesPerHour      int
	MaxDestructivePerHour int
	FailureThreshold      int
	OpenCooldown          time.Duration
	RateLimitCooldown     time.Duration
	MaxRateLimitCooldown  time.Duration
	HalfOpenProbeTimeout  time.Duration
}

// DefaultConfig returns conservative Personal Zalo Anti-Ban defaults strictly safer than raw wrappers.
func DefaultConfig() Config {
	return Config{
		Capacity:              6,
		RefillPerSecond:       0.8,
		MinJitter:             200 * time.Millisecond,
		MaxJitter:             550 * time.Millisecond,
		WriteMinJitter:        600 * time.Millisecond,
		WriteMaxJitter:        1600 * time.Millisecond,
		BulkMinJitter:         800 * time.Millisecond,
		BulkMaxJitter:         1900 * time.Millisecond,
		UploadMinJitter:       150 * time.Millisecond,
		UploadMaxJitter:       400 * time.Millisecond,
		MaxConcurrentUploads:  2,
		PerThreadCooldown:     1500 * time.Millisecond,
		DestructiveMinSpacing: 3000 * time.Millisecond,
		MaxWritesPerHour:      120,
		MaxDestructivePerHour: 25,
		FailureThreshold:      4,
		OpenCooldown:          45 * time.Second,
		RateLimitCooldown:     3 * time.Minute,
		MaxRateLimitCooldown:  30 * time.Minute,
		HalfOpenProbeTimeout:  60 * time.Second,
	}
}

// Limiter enforces per-account tiered pacing, serialized write cadence, concurrent upload caps,
// rolling hourly write/destructive budgets, per-thread cooldowns, and an adaptive circuit breaker.
type Limiter struct {
	cfg Config

	mu                    sync.Mutex
	tokens                float64
	lastRefill            time.Time
	state                 BreakerState
	failures              int
	rateLimitStreak       int
	openUntil             time.Time
	halfOpenBusy          bool
	halfOpenStartedAt     time.Time
	writeTimestamps       []time.Time
	destructiveTimestamps []time.Time
	lastDestructiveAt     time.Time
	lastThreadWrite       map[string]time.Time
	writeGate             chan struct{}
	uploadSem             chan struct{}
}

// NewLimiter constructs an account Limiter with cfg (zero fields fall back to defaults,
// while explicitly disabling jitter via MinJitter==0 && MaxJitter==0 keeps tests fast).
func NewLimiter(cfg Config) *Limiter {
	def := DefaultConfig()
	if cfg.Capacity <= 0 {
		cfg.Capacity = def.Capacity
	}
	if cfg.RefillPerSecond <= 0 {
		cfg.RefillPerSecond = def.RefillPerSecond
	}
	if cfg.MinJitter < 0 {
		cfg.MinJitter = 0
	}
	if cfg.MaxJitter < cfg.MinJitter {
		cfg.MaxJitter = cfg.MinJitter
	}
	if cfg.WriteMaxJitter < cfg.WriteMinJitter {
		cfg.WriteMaxJitter = cfg.WriteMinJitter
	}
	if cfg.BulkMaxJitter < cfg.BulkMinJitter {
		cfg.BulkMaxJitter = cfg.BulkMinJitter
	}
	if cfg.UploadMinJitter < 0 {
		cfg.UploadMinJitter = 0
	}
	if cfg.UploadMaxJitter < cfg.UploadMinJitter {
		cfg.UploadMaxJitter = cfg.UploadMinJitter
	}
	if cfg.MaxConcurrentUploads <= 0 {
		cfg.MaxConcurrentUploads = def.MaxConcurrentUploads
	}
	if cfg.DestructiveMinSpacing < 0 {
		cfg.DestructiveMinSpacing = 0
	}
	if cfg.FailureThreshold <= 0 {
		cfg.FailureThreshold = def.FailureThreshold
	}
	if cfg.OpenCooldown <= 0 {
		cfg.OpenCooldown = def.OpenCooldown
	}
	if cfg.RateLimitCooldown <= 0 {
		cfg.RateLimitCooldown = def.RateLimitCooldown
	}
	if cfg.MaxRateLimitCooldown < cfg.RateLimitCooldown {
		cfg.MaxRateLimitCooldown = max(def.MaxRateLimitCooldown, cfg.RateLimitCooldown)
	}
	if cfg.HalfOpenProbeTimeout <= 0 {
		cfg.HalfOpenProbeTimeout = def.HalfOpenProbeTimeout
	}

	return &Limiter{
		cfg:             cfg,
		tokens:          cfg.Capacity,
		lastRefill:      time.Now(),
		state:           StateClosed,
		lastThreadWrite: make(map[string]time.Time),
		writeGate:       make(chan struct{}, 1),
		uploadSem:       make(chan struct{}, cfg.MaxConcurrentUploads),
	}
}

// LimiterStats captures a read-only telemetry snapshot of an account's anti-ban limiter.
type LimiterStats struct {
	State                 BreakerState
	Failures              int
	RateLimitStreak       int
	OpenUntil             time.Time
	Tokens                float64
	Capacity              float64
	WritesLastHour        int
	MaxWritesPerHour      int
	DestructiveLastHour   int
	MaxDestructivePerHour int
}

// State returns the current circuit breaker state (evaluating cooldown expiry).
func (l *Limiter) State() BreakerState {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.advanceBreakerLocked(time.Now())
	return l.state
}

// Stats returns a read-only telemetry snapshot of breaker state, token bucket, and rolling hourly quotas.
func (l *Limiter) Stats() LimiterStats {
	if l == nil {
		return LimiterStats{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	l.advanceBreakerLocked(now)
	l.pruneWritesLocked(now)

	tokens := l.tokens
	if l.state == StateClosed {
		if elapsed := now.Sub(l.lastRefill).Seconds(); elapsed > 0 {
			tokens = min(l.cfg.Capacity, tokens+elapsed*l.cfg.RefillPerSecond)
		}
	}

	return LimiterStats{
		State:                 l.state,
		Failures:              l.failures,
		RateLimitStreak:       l.rateLimitStreak,
		OpenUntil:             l.openUntil,
		Tokens:                tokens,
		Capacity:              l.cfg.Capacity,
		WritesLastHour:        len(l.writeTimestamps),
		MaxWritesPerHour:      l.cfg.MaxWritesPerHour,
		DestructiveLastHour:   len(l.destructiveTimestamps),
		MaxDestructivePerHour: l.cfg.MaxDestructivePerHour,
	}
}

// Acquire blocks until a standard read token and human jitter delay complete,
// or returns ErrCircuitOpen / ctx.Err().
func (l *Limiter) Acquire(ctx context.Context) error {
	return l.AcquireClass(ctx, ClassRead, "")
}

// AcquireUpload acquires a concurrent upload slot (max 2 per account by default),
// enforces token bucket and upload chunk pacing jitter, and returns an idempotent
// release function that MUST be called after the upload completes.
func (l *Limiter) AcquireUpload(ctx context.Context) (func(), error) {
	select {
	case l.uploadSem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	release := sync.OnceFunc(func() { <-l.uploadSem })
	if err := l.acquireClassInternal(ctx, ClassUpload, "", false); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// AcquireClass enforces token bucket, per-thread cooldown, rolling hourly write/destructive caps,
// concurrent upload semaphore, serialized write pacing, and class-specific human jitter.
func (l *Limiter) AcquireClass(ctx context.Context, class ActionClass, threadID string) error {
	return l.acquireClassInternal(ctx, class, threadID, true)
}

func (l *Limiter) acquireClassInternal(ctx context.Context, class ActionClass, threadID string, takeUploadSem bool) error {
	switch class {
	case ClassWrite, ClassDestructive:
		// Serialize outbound writes and destructive mutations per account with context-aware
		// cancellation so concurrent goroutines never fire simultaneous bursts.
		select {
		case l.writeGate <- struct{}{}:
			defer func() { <-l.writeGate }()
		case <-ctx.Done():
			return ctx.Err()
		}
	case ClassUpload:
		if takeUploadSem {
			select {
			case l.uploadSem <- struct{}{}:
				defer func() { <-l.uploadSem }()
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	case ClassRead, ClassBulk:
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		waitDur, acquiredProbe, err := l.tryConsumeOrWait(time.Now(), class, threadID)
		if err != nil {
			return err
		}
		if waitDur == 0 {
			jitter := l.randomJitterForClass(class)
			if jitter > 0 {
				if err := sleepContext(ctx, jitter); err != nil {
					if acquiredProbe {
						l.ReleaseProbe()
					}
					return err
				}
			}
			return nil
		}
		if err := sleepContext(ctx, waitDur); err != nil {
			return err
		}
	}
}

// ReleaseProbe clears an in-flight half-open probe slot without tripping or closing the circuit.
// Callers that exit after AcquireClass without recording a success, failure, or rate limit MUST
// call ReleaseProbe so the account circuit breaker never stalls in half-open state.
func (l *Limiter) ReleaseProbe() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.state == StateHalfOpen && l.halfOpenBusy {
		l.halfOpenBusy = false
		l.halfOpenStartedAt = time.Time{}
	}
}

// RecordSuccess notifies the limiter of a successful outbound request.
func (l *Limiter) RecordSuccess() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures = 0
	l.rateLimitStreak = 0
	l.state = StateClosed
	l.halfOpenBusy = false
	l.halfOpenStartedAt = time.Time{}
	l.openUntil = time.Time{}
}

// RecordFailure records a transient failure and opens the circuit if FailureThreshold is reached.
func (l *Limiter) RecordFailure() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.halfOpenBusy = false
	l.halfOpenStartedAt = time.Time{}
	if l.state == StateHalfOpen {
		l.tripLocked(now, l.cfg.OpenCooldown)
		return
	}
	l.failures++
	if l.failures >= l.cfg.FailureThreshold {
		l.tripLocked(now, l.cfg.OpenCooldown)
	}
}

// RecordRateLimit immediately opens the circuit with adaptive escalating cooldown
// (e.g., 3m -> 9m -> 27m capped at MaxRateLimitCooldown) on consecutive rate limits.
func (l *Limiter) RecordRateLimit(cooldown time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	base := cooldown
	if base <= 0 {
		base = l.cfg.RateLimitCooldown
	}
	l.rateLimitStreak++
	mult := 1
	for i := 1; i < l.rateLimitStreak && mult < 27; i++ {
		mult *= 3
	}
	effective := min(base*time.Duration(mult), l.cfg.MaxRateLimitCooldown)
	l.halfOpenBusy = false
	l.halfOpenStartedAt = time.Time{}
	l.tripLocked(time.Now(), effective)
}

// WritesLastHour returns the number of outbound write calls recorded in the last rolling hour.
func (l *Limiter) WritesLastHour() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneWritesLocked(time.Now())
	return len(l.writeTimestamps)
}

// DestructiveLastHour returns the number of destructive calls recorded in the last rolling hour.
func (l *Limiter) DestructiveLastHour() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneWritesLocked(time.Now())
	return len(l.destructiveTimestamps)
}

func (l *Limiter) tripLocked(now time.Time, cooldown time.Duration) {
	l.state = StateOpen
	l.openUntil = now.Add(cooldown)
	l.halfOpenBusy = false
	l.halfOpenStartedAt = time.Time{}
	l.tokens = 0
	l.lastRefill = now
}

func (l *Limiter) advanceBreakerLocked(now time.Time) {
	if l.state == StateOpen && !now.Before(l.openUntil) {
		l.state = StateHalfOpen
		l.halfOpenBusy = false
		l.halfOpenStartedAt = time.Time{}
	}
	if l.state == StateHalfOpen && l.halfOpenBusy && l.cfg.HalfOpenProbeTimeout > 0 &&
		!l.halfOpenStartedAt.IsZero() && now.Sub(l.halfOpenStartedAt) >= l.cfg.HalfOpenProbeTimeout {
		l.halfOpenBusy = false
		l.halfOpenStartedAt = time.Time{}
	}
}

func (l *Limiter) pruneWritesLocked(now time.Time) {
	cutoff := now.Add(-time.Hour)
	keep := 0
	for _, ts := range l.writeTimestamps {
		if ts.After(cutoff) {
			l.writeTimestamps[keep] = ts
			keep++
		}
	}
	l.writeTimestamps = l.writeTimestamps[:keep]

	keepDestr := 0
	for _, ts := range l.destructiveTimestamps {
		if ts.After(cutoff) {
			l.destructiveTimestamps[keepDestr] = ts
			keepDestr++
		}
	}
	l.destructiveTimestamps = l.destructiveTimestamps[:keepDestr]

	// Prune stale per-thread cooldown entries older than 10 minutes to bound memory.
	if len(l.lastThreadWrite) > 256 {
		staleCutoff := now.Add(-10 * time.Minute)
		for k, ts := range l.lastThreadWrite {
			if ts.Before(staleCutoff) {
				delete(l.lastThreadWrite, k)
			}
		}
	}
}

func (l *Limiter) tryConsumeOrWait(now time.Time, class ActionClass, threadID string) (time.Duration, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.advanceBreakerLocked(now)
	switch l.state {
	case StateOpen:
		remaining := l.openUntil.Sub(now)
		return 0, false, fmt.Errorf("%w: retry in %s", ErrCircuitOpen, remaining.Round(time.Second))
	case StateHalfOpen:
		if l.halfOpenBusy {
			return 0, false, fmt.Errorf("%w: probe in progress", ErrCircuitOpen)
		}
		l.halfOpenBusy = true
		l.halfOpenStartedAt = now
		return 0, true, nil
	case StateClosed:
	}

	if class == ClassWrite || class == ClassDestructive {
		l.pruneWritesLocked(now)
		if l.cfg.MaxWritesPerHour > 0 && len(l.writeTimestamps) >= l.cfg.MaxWritesPerHour {
			return 0, false, fmt.Errorf("%w: %d/%d writes in the last hour", ErrHourlyQuotaExceeded, len(l.writeTimestamps), l.cfg.MaxWritesPerHour)
		}
		if class == ClassDestructive {
			if l.cfg.MaxDestructivePerHour > 0 && len(l.destructiveTimestamps) >= l.cfg.MaxDestructivePerHour {
				return 0, false, fmt.Errorf("%w (%w): %d/%d destructive actions in the last hour", ErrHourlyQuotaExceeded, ErrDestructiveQuotaExceeded, len(l.destructiveTimestamps), l.cfg.MaxDestructivePerHour)
			}
			if l.cfg.DestructiveMinSpacing > 0 && !l.lastDestructiveAt.IsZero() {
				if wait := l.cfg.DestructiveMinSpacing - now.Sub(l.lastDestructiveAt); wait > 0 {
					return wait, false, nil
				}
			}
		}
		if threadID != "" && l.cfg.PerThreadCooldown > 0 {
			if prev, ok := l.lastThreadWrite[threadID]; ok {
				if wait := l.cfg.PerThreadCooldown - now.Sub(prev); wait > 0 {
					return wait, false, nil
				}
			}
		}
	}

	elapsed := now.Sub(l.lastRefill).Seconds()
	if elapsed > 0 {
		l.tokens += elapsed * l.cfg.RefillPerSecond
		if l.tokens > l.cfg.Capacity {
			l.tokens = l.cfg.Capacity
		}
		l.lastRefill = now
	}

	cost := 1.0
	if class == ClassBulk && l.cfg.Capacity >= 2 {
		cost = 1.5
	}

	if l.tokens >= cost {
		l.tokens -= cost
		if class == ClassWrite || class == ClassDestructive {
			l.writeTimestamps = append(l.writeTimestamps, now)
			if threadID != "" {
				l.lastThreadWrite[threadID] = now
			}
			if class == ClassDestructive {
				l.destructiveTimestamps = append(l.destructiveTimestamps, now)
				l.lastDestructiveAt = now
			}
		}
		return 0, false, nil
	}

	needed := cost - l.tokens
	waitSec := needed / l.cfg.RefillPerSecond
	waitDur := max(time.Duration(waitSec*float64(time.Second)), time.Millisecond)
	return waitDur, false, nil
}

func (l *Limiter) randomJitterForClass(class ActionClass) time.Duration {
	lo, hi := l.cfg.MinJitter, l.cfg.MaxJitter
	switch class {
	case ClassWrite, ClassDestructive:
		if l.cfg.WriteMaxJitter > 0 {
			lo, hi = l.cfg.WriteMinJitter, l.cfg.WriteMaxJitter
		}
	case ClassBulk:
		if l.cfg.BulkMaxJitter > 0 {
			lo, hi = l.cfg.BulkMinJitter, l.cfg.BulkMaxJitter
		}
	case ClassUpload:
		if l.cfg.UploadMaxJitter > 0 {
			lo, hi = l.cfg.UploadMinJitter, l.cfg.UploadMaxJitter
		}
	case ClassRead:
	}
	if hi <= lo {
		return lo
	}
	span := uint64(hi - lo + 1) // #nosec G115 -- lo <= hi verified
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return lo
	}
	offset := binary.LittleEndian.Uint64(buf[:]) % span
	return lo + time.Duration(offset) // #nosec G115 -- offset < span <= hi
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
