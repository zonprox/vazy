package logging

import (
	"log/slog"
	"slices"
	"sync"
	"time"
)

const (
	// DebugRingCapacity is the maximum number of sanitized log entries held in memory while Debug Mode is active.
	DebugRingCapacity = 200
	// DefaultDebugTTL is the default auto-expiry duration when enabling runtime Debug Mode.
	DefaultDebugTTL = 30 * time.Minute
	// MinDebugTTL is the minimum allowed auto-expiry duration for runtime Debug Mode.
	MinDebugTTL = 5 * time.Minute
	// MaxDebugTTL is the maximum allowed auto-expiry duration for runtime Debug Mode.
	MaxDebugTTL = 240 * time.Minute
)

// DebugLogEntry represents a single sanitized log record captured in the in-memory ring buffer.
type DebugLogEntry struct {
	Timestamp string         `json:"timestamp"`
	Level     string         `json:"level"`
	Message   string         `json:"message"`
	Attrs     map[string]any `json:"attrs,omitempty"`
}

// DebugState describes the current runtime Debug Mode status and ring buffer occupancy.
type DebugState struct {
	Enabled       bool  `json:"enabled"`
	EnvForced     bool  `json:"env_forced"`
	ExpiresAt     int64 `json:"expires_at"`
	RemainingSec  int64 `json:"remaining_sec"`
	BufferedCount int   `json:"buffered_count"`
}

// DebugController coordinates dynamic slog level toggling, auto-expiry timers,
// and an in-memory bounded ring buffer of sanitized debug log entries.
type DebugController struct {
	mu        sync.Mutex
	levelVar  *slog.LevelVar
	envForced bool
	closed    bool
	gen       uint64
	expiresAt time.Time
	timer     *time.Timer
	ring      []DebugLogEntry
	head      int
	count     int
}

// NewDebugController constructs a DebugController initialized at initialLevel.
// When initialLevel is Debug or lower, envForced is true and Debug Mode cannot be disabled at runtime.
func NewDebugController(initialLevel slog.Level) *DebugController {
	var lv slog.LevelVar
	lv.Set(initialLevel)
	return &DebugController{
		levelVar:  &lv,
		envForced: initialLevel <= slog.LevelDebug,
		ring:      make([]DebugLogEntry, DebugRingCapacity),
	}
}

// Leveler returns the dynamic slog.Leveler backing this controller.
func (c *DebugController) Leveler() slog.Leveler {
	if c == nil {
		return slog.LevelInfo
	}
	return c.levelVar
}

// IsActive reports whether Debug logging is currently enabled.
func (c *DebugController) IsActive() bool {
	if c == nil {
		return false
	}
	return c.levelVar.Level() <= slog.LevelDebug
}

// State returns a snapshot of the current Debug Mode state.
func (c *DebugController) State() DebugState {
	if c == nil {
		return DebugState{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stateLocked(time.Now())
}

// SetEnabled enables or disables runtime Debug Mode with a clamped TTL.
// When envForced is true, Debug Mode remains enabled with no expiry.
func (c *DebugController) SetEnabled(enabled bool, ttl time.Duration) DebugState {
	if c == nil {
		return DebugState{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	if c.envForced {
		c.levelVar.Set(slog.LevelDebug)
		return c.stateLocked(now)
	}
	if c.closed {
		return c.stateLocked(now)
	}

	c.gen++
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}

	if !enabled {
		c.expiresAt = time.Time{}
		c.levelVar.Set(slog.LevelInfo)
		c.clearLocked()
		return c.stateLocked(now)
	}

	ttl = clampDebugTTL(ttl)
	gen := c.gen
	c.expiresAt = now.Add(ttl)
	c.levelVar.Set(slog.LevelDebug)
	c.timer = time.AfterFunc(ttl, func() {
		c.expire(gen)
	})
	return c.stateLocked(now)
}

// Record appends entry to the ring buffer only while Debug Mode is active.
func (c *DebugController) Record(entry DebugLogEntry) {
	if c == nil || !c.IsActive() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.levelVar.Level() > slog.LevelDebug {
		return
	}
	if c.count < DebugRingCapacity {
		idx := (c.head + c.count) % DebugRingCapacity
		c.ring[idx] = entry
		c.count++
		return
	}
	c.ring[c.head] = entry
	c.head = (c.head + 1) % DebugRingCapacity
}

// Snapshot returns up to limit buffered entries in chronological (newest-last) order.
// Returns an empty slice when Debug Mode is inactive or the buffer is empty.
func (c *DebugController) Snapshot(limit int) []DebugLogEntry {
	if c == nil || !c.IsActive() {
		return []DebugLogEntry{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.levelVar.Level() > slog.LevelDebug || c.count == 0 {
		return []DebugLogEntry{}
	}

	if limit <= 0 || limit > DebugRingCapacity {
		limit = DebugRingCapacity
	}
	n := min(limit, c.count)
	startOffset := c.count - n
	out := make([]DebugLogEntry, n)
	for i := range n {
		idx := (c.head + startOffset + i) % DebugRingCapacity
		out[i] = cloneDebugLogEntry(c.ring[idx])
	}
	return out
}

// Clear discards all entries currently stored in the ring buffer.
func (c *DebugController) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clearLocked()
}

// Close stops any active auto-expire timer and prevents future timer activations.
func (c *DebugController) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.gen++
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.expiresAt = time.Time{}
}

func (c *DebugController) expire(gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.envForced || c.gen != gen {
		return
	}
	c.timer = nil
	c.expiresAt = time.Time{}
	c.levelVar.Set(slog.LevelInfo)
	c.clearLocked()
}

func (c *DebugController) clearLocked() {
	clear(c.ring)
	c.head = 0
	c.count = 0
}

func (c *DebugController) stateLocked(now time.Time) DebugState {
	enabled := c.levelVar.Level() <= slog.LevelDebug
	var expiresAtMs, remainingSec int64
	if enabled && !c.envForced && !c.expiresAt.IsZero() {
		expiresAtMs = c.expiresAt.UnixMilli()
		if rem := c.expiresAt.Sub(now); rem > 0 {
			remainingSec = (int64(rem) + int64(time.Second) - 1) / int64(time.Second)
		}
	}
	return DebugState{
		Enabled:       enabled,
		EnvForced:     c.envForced,
		ExpiresAt:     expiresAtMs,
		RemainingSec:  remainingSec,
		BufferedCount: c.count,
	}
}

func clampDebugTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return DefaultDebugTTL
	}
	if ttl < MinDebugTTL {
		return MinDebugTTL
	}
	if ttl > MaxDebugTTL {
		return MaxDebugTTL
	}
	return ttl
}

func cloneDebugLogEntry(entry DebugLogEntry) DebugLogEntry {
	out := DebugLogEntry{
		Timestamp: entry.Timestamp,
		Level:     entry.Level,
		Message:   entry.Message,
	}
	if len(entry.Attrs) > 0 {
		out.Attrs = cloneAttrMap(entry.Attrs)
	}
	return out
}

func cloneAttrMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneAttrValue(v)
	}
	return dst
}

func cloneAttrValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneAttrMap(tv)
	case []string:
		return slices.Clone(tv)
	case []any:
		cp := make([]any, len(tv))
		for i, item := range tv {
			cp[i] = cloneAttrValue(item)
		}
		return cp
	default:
		return v
	}
}
