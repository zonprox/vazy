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
	// ClassWrite covers user-visible outbound mutations (send message, reaction, typing, friend request).
	ClassWrite
	// ClassBulk covers bulk directory / metadata chunk calls (friends list, group batches).
	ClassBulk
)

var (
	// ErrCircuitOpen is returned when the account circuit breaker is open.
	ErrCircuitOpen = errors.New("account antiban circuit breaker open")
	// ErrHourlyQuotaExceeded is returned when an account reaches its safe hourly outbound write cap.
	ErrHourlyQuotaExceeded = errors.New("account hourly outbound anti-ban quota reached")
)

// Config configures the token bucket, tiered human pacing jitter, hourly write cap,
// per-thread cooldown, and adaptive circuit breaker.
type Config struct {
	Capacity             float64
	RefillPerSecond      float64
	MinJitter            time.Duration
	MaxJitter            time.Duration
	WriteMinJitter       time.Duration
	WriteMaxJitter       time.Duration
	BulkMinJitter        time.Duration
	BulkMaxJitter        time.Duration
	PerThreadCooldown    time.Duration
	MaxWritesPerHour     int
	FailureThreshold     int
	OpenCooldown         time.Duration
	RateLimitCooldown    time.Duration
	MaxRateLimitCooldown time.Duration
}

// DefaultConfig returns conservative Personal Zalo Anti-Ban defaults strictly safer than raw wrappers.
func DefaultConfig() Config {
	return Config{
		Capacity:             6,
		RefillPerSecond:      0.8,
		MinJitter:            200 * time.Millisecond,
		MaxJitter:            550 * time.Millisecond,
		WriteMinJitter:       600 * time.Millisecond,
		WriteMaxJitter:       1600 * time.Millisecond,
		BulkMinJitter:        800 * time.Millisecond,
		BulkMaxJitter:        1900 * time.Millisecond,
		PerThreadCooldown:    1500 * time.Millisecond,
		MaxWritesPerHour:     120,
		FailureThreshold:     4,
		OpenCooldown:         45 * time.Second,
		RateLimitCooldown:    3 * time.Minute,
		MaxRateLimitCooldown: 30 * time.Minute,
	}
}

// Limiter enforces per-account tiered pacing, serialized write cadence, rolling hourly
// write budgets, per-thread cooldowns, and an adaptive circuit breaker.
type Limiter struct {
	cfg Config

	mu              sync.Mutex
	tokens          float64
	lastRefill      time.Time
	state           BreakerState
	failures        int
	rateLimitStreak int
	openUntil       time.Time
	halfOpenBusy    bool
	writeTimestamps []time.Time
	lastThreadWrite map[string]time.Time
	writeGate       chan struct{}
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

	return &Limiter{
		cfg:             cfg,
		tokens:          cfg.Capacity,
		lastRefill:      time.Now(),
		state:           StateClosed,
		lastThreadWrite: make(map[string]time.Time),
		writeGate:       make(chan struct{}, 1),
	}
}

// State returns the current circuit breaker state (evaluating cooldown expiry).
func (l *Limiter) State() BreakerState {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.advanceBreakerLocked(time.Now())
	return l.state
}

// Acquire blocks until a standard read token and human jitter delay complete,
// or returns ErrCircuitOpen / ctx.Err().
func (l *Limiter) Acquire(ctx context.Context) error {
	return l.AcquireClass(ctx, ClassRead, "")
}

// AcquireClass enforces token bucket, per-thread cooldown, rolling hourly write cap,
// serialized write pacing, and class-specific human jitter before dispatching a request.
func (l *Limiter) AcquireClass(ctx context.Context, class ActionClass, threadID string) error {
	if class == ClassWrite {
		// Serialize outbound writes per account with context-aware cancellation so concurrent
		// goroutines never fire simultaneous bursts and never hang on shutdown.
		select {
		case l.writeGate <- struct{}{}:
			defer func() { <-l.writeGate }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		waitDur, err := l.tryConsumeOrWait(time.Now(), class, threadID)
		if err != nil {
			return err
		}
		if waitDur == 0 {
			jitter := l.randomJitterForClass(class)
			if jitter > 0 {
				if err := sleepContext(ctx, jitter); err != nil {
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

// RecordSuccess notifies the limiter of a successful outbound request.
func (l *Limiter) RecordSuccess() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures = 0
	l.rateLimitStreak = 0
	l.state = StateClosed
	l.halfOpenBusy = false
	l.openUntil = time.Time{}
}

// RecordFailure records a transient failure and opens the circuit if FailureThreshold is reached.
func (l *Limiter) RecordFailure() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.halfOpenBusy = false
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
	l.tripLocked(time.Now(), effective)
}

// WritesLastHour returns the number of outbound write calls recorded in the last rolling hour.
func (l *Limiter) WritesLastHour() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneWritesLocked(time.Now())
	return len(l.writeTimestamps)
}

func (l *Limiter) tripLocked(now time.Time, cooldown time.Duration) {
	l.state = StateOpen
	l.openUntil = now.Add(cooldown)
	l.tokens = 0
	l.lastRefill = now
}

func (l *Limiter) advanceBreakerLocked(now time.Time) {
	if l.state == StateOpen && !now.Before(l.openUntil) {
		l.state = StateHalfOpen
		l.halfOpenBusy = false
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

func (l *Limiter) tryConsumeOrWait(now time.Time, class ActionClass, threadID string) (time.Duration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.advanceBreakerLocked(now)
	switch l.state {
	case StateOpen:
		remaining := l.openUntil.Sub(now)
		return 0, fmt.Errorf("%w: retry in %s", ErrCircuitOpen, remaining.Round(time.Second))
	case StateHalfOpen:
		if l.halfOpenBusy {
			return 0, fmt.Errorf("%w: probe in progress", ErrCircuitOpen)
		}
		l.halfOpenBusy = true
		return 0, nil
	case StateClosed:
	}

	if class == ClassWrite {
		l.pruneWritesLocked(now)
		if l.cfg.MaxWritesPerHour > 0 && len(l.writeTimestamps) >= l.cfg.MaxWritesPerHour {
			return 0, fmt.Errorf("%w: %d/%d writes in the last hour", ErrHourlyQuotaExceeded, len(l.writeTimestamps), l.cfg.MaxWritesPerHour)
		}
		if threadID != "" && l.cfg.PerThreadCooldown > 0 {
			if prev, ok := l.lastThreadWrite[threadID]; ok {
				if wait := l.cfg.PerThreadCooldown - now.Sub(prev); wait > 0 {
					return wait, nil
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
		if class == ClassWrite {
			l.writeTimestamps = append(l.writeTimestamps, now)
			if threadID != "" {
				l.lastThreadWrite[threadID] = now
			}
		}
		return 0, nil
	}

	needed := cost - l.tokens
	waitSec := needed / l.cfg.RefillPerSecond
	waitDur := max(time.Duration(waitSec*float64(time.Second)), time.Millisecond)
	return waitDur, nil
}

func (l *Limiter) randomJitterForClass(class ActionClass) time.Duration {
	lo, hi := l.cfg.MinJitter, l.cfg.MaxJitter
	switch class {
	case ClassWrite:
		if l.cfg.WriteMaxJitter > 0 {
			lo, hi = l.cfg.WriteMinJitter, l.cfg.WriteMaxJitter
		}
	case ClassBulk:
		if l.cfg.BulkMaxJitter > 0 {
			lo, hi = l.cfg.BulkMinJitter, l.cfg.BulkMaxJitter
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
