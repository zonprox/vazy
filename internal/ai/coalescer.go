package ai

import (
	"context"
	"strings"
	"sync"
	"time"

	"vazy/internal/zalo"
)

const (
	DefaultCoalesceWindow = 8 * time.Second
	MaxCoalesceWindow     = 30 * time.Second
)

// CoalescedBatch represents a merged burst of consecutive messages from the same (account_id, thread_id).
type CoalescedBatch struct {
	AccountID  string
	ThreadID   string
	ThreadType string
	Events     []zalo.IncomingEvent
	Combined   string
	FirstAt    time.Time
	LastAt     time.Time
}

type coalesceBucket struct {
	batch       CoalescedBatch
	maxDeadline time.Time
	timer       *time.Timer
	gen         uint64
}

// Coalescer buffers rapid-fire consecutive messages per (account_id, thread_id)
// over a sliding inactivity window (default 8s, capped at 30s), resetting on typing events.
type Coalescer struct {
	window    time.Duration
	maxWindow time.Duration
	onFlush   func(ctx context.Context, batch CoalescedBatch)
	now       func() time.Time

	mu       sync.Mutex
	buckets  map[string]*coalesceBucket
	closed   bool
	runCtx   context.Context
	flushSem chan struct{}
	wg       sync.WaitGroup
}

// NewCoalescer constructs a Coalescer. If window <= 0, DefaultCoalesceWindow (8s) is used;
// if maxWindow <= 0, MaxCoalesceWindow (30s) is used.
func NewCoalescer(
	ctx context.Context,
	window time.Duration,
	maxWindow time.Duration,
	nowFn func() time.Time,
	onFlush func(ctx context.Context, batch CoalescedBatch),
) *Coalescer {
	if window <= 0 {
		window = DefaultCoalesceWindow
	}
	if maxWindow <= 0 {
		maxWindow = MaxCoalesceWindow
	}
	maxWindow = max(maxWindow, window)
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Coalescer{
		window:    window,
		maxWindow: maxWindow,
		onFlush:   onFlush,
		now:       nowFn,
		buckets:   make(map[string]*coalesceBucket),
		runCtx:    ctx,
		flushSem:  make(chan struct{}, maxConcurrentCoalesceJobs),
	}
}

const (
	maxCoalesceEventsPerBatch = 25
	maxCoalesceBuckets        = 256
	maxConcurrentCoalesceJobs = 4
)

// BucketStats returns the active coalescing bucket count and maximum bucket capacity.
func (c *Coalescer) BucketStats() (activeBuckets, capacity int) {
	if c == nil {
		return 0, maxCoalesceBuckets
	}
	c.mu.Lock()
	activeBuckets = len(c.buckets)
	c.mu.Unlock()
	return activeBuckets, maxCoalesceBuckets
}

// AddMessage appends ev to the (account_id, thread_id) bucket and schedules/resets the sliding flush timer.
func (c *Coalescer) AddMessage(ev zalo.IncomingEvent) {
	key := scopeKey(ev.AccountID, ev.ThreadID)
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}

	b, exists := c.buckets[key]
	if !exists {
		// Evict oldest bucket immediately if active bucket count hits cap.
		if len(c.buckets) >= maxCoalesceBuckets {
			var oldestKey string
			var oldestTime time.Time
			for k, cand := range c.buckets {
				if oldestKey == "" || cand.batch.FirstAt.Before(oldestTime) {
					oldestKey = k
					oldestTime = cand.batch.FirstAt
				}
			}
			if oldestKey != "" {
				c.flushBucketLocked(oldestKey)
			}
		}
		b = &coalesceBucket{
			batch: CoalescedBatch{
				AccountID:  ev.AccountID,
				ThreadID:   ev.ThreadID,
				ThreadType: ev.ThreadType,
				FirstAt:    now,
			},
			maxDeadline: now.Add(c.maxWindow),
		}
		c.buckets[key] = b
	}

	b.batch.Events = append(b.batch.Events, ev)
	b.batch.LastAt = now

	if len(b.batch.Events) >= maxCoalesceEventsPerBatch {
		c.flushBucketLocked(key)
		return
	}
	c.rescheduleLocked(key, b, now)
}

// ClearThread cancels any pending coalesced batch for (accountID, threadID) without firing onFlush.
func (c *Coalescer) ClearThread(accountID, threadID string) {
	if c == nil {
		return
	}
	key := scopeKey(accountID, threadID)

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	b, exists := c.buckets[key]
	if !exists {
		return
	}
	if b.timer != nil {
		b.timer.Stop()
	}
	b.gen++
	delete(c.buckets, key)
}

// NotifyTyping resets the sliding inactivity timer on an active bucket (capped at maxWindow).
func (c *Coalescer) NotifyTyping(accountID, threadID string) {
	key := scopeKey(accountID, threadID)
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	b, exists := c.buckets[key]
	if !exists {
		return
	}
	c.rescheduleLocked(key, b, now)
}

// RemoveMessage removes any pending buffered event matching zaloMsgID, cliMsgID, or realMsgID
// from the (account_id, thread_id) bucket, rebuilding Combined and cancelling the bucket if empty.
func (c *Coalescer) RemoveMessage(accountID, threadID, zaloMsgID, cliMsgID, realMsgID string) {
	if c == nil {
		return
	}
	zMsg := strings.TrimSpace(zaloMsgID)
	cMsg := strings.TrimSpace(cliMsgID)
	rMsg := strings.TrimSpace(realMsgID)
	if zMsg == "" && cMsg == "" && rMsg == "" {
		return
	}
	key := scopeKey(accountID, threadID)

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	b, exists := c.buckets[key]
	if !exists {
		return
	}

	kept := make([]zalo.IncomingEvent, 0, len(b.batch.Events))
	removed := false
	for _, ev := range b.batch.Events {
		matchZ := zMsg != "" && (ev.ZaloMsgID == zMsg || (ev.ZaloMsgID == "" && ev.CliMsgID == zMsg))
		matchC := cMsg != "" && (ev.CliMsgID == cMsg || (ev.ZaloMsgID == cMsg && ev.CliMsgID == ""))
		matchR := rMsg != "" && ev.RealMsgID != "" && ev.RealMsgID == rMsg
		if matchZ || matchC || matchR {
			removed = true
			continue
		}
		kept = append(kept, ev)
	}
	if !removed {
		return
	}

	if len(kept) == 0 {
		if b.timer != nil {
			b.timer.Stop()
		}
		b.gen++
		delete(c.buckets, key)
		return
	}

	b.batch.Events = kept
	b.batch.Combined = rebuildCombined(kept)
}

func rebuildCombined(events []zalo.IncomingEvent) string {
	parts := make([]string, 0, len(events))
	var lastSender, lastNorm string
	hasPrev := false
	for _, ev := range events {
		text := strings.TrimSpace(ev.Text)
		if text == "" {
			continue
		}
		norm := strings.ToLower(strings.Join(strings.Fields(text), " "))
		sender := strings.TrimSpace(ev.SenderUID)
		if hasPrev && sender == lastSender && norm == lastNorm {
			continue
		}
		parts = append(parts, text)
		lastSender = sender
		lastNorm = norm
		hasPrev = true
	}
	return strings.Join(parts, "\n")
}

// Stop cancels pending timers, optionally flushing remaining batches synchronously using a bounded 10s context.
func (c *Coalescer) Stop(flushPending bool) {
	if !flushPending {
		c.StopContext(context.Background(), false)
		return
	}
	flushCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c.StopContext(flushCtx, true)
}

// StopContext cancels pending timers and, when flushPending is true, flushes remaining batches
// synchronously using flushCtx (or a non-cancelled 10s derived timeout if flushCtx was cancelled).
func (c *Coalescer) StopContext(flushCtx context.Context, flushPending bool) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	pending := make([]CoalescedBatch, 0, len(c.buckets))
	for k, b := range c.buckets {
		if b.timer != nil {
			b.timer.Stop()
		}
		if flushPending {
			batch := b.batch
			batch.Combined = rebuildCombined(batch.Events)
			pending = append(pending, batch)
		}
		delete(c.buckets, k)
	}
	c.mu.Unlock()

	if flushPending && c.onFlush != nil {
		if flushCtx.Err() != nil {
			var cancel context.CancelFunc
			flushCtx, cancel = context.WithTimeout(context.WithoutCancel(flushCtx), 10*time.Second)
			defer cancel()
		}
		for _, batch := range pending {
			c.onFlush(flushCtx, batch)
		}
	}
	c.wg.Wait()
}

func (c *Coalescer) rescheduleLocked(key string, b *coalesceBucket, now time.Time) {
	if b.timer != nil {
		b.timer.Stop()
	}
	b.gen++
	gen := b.gen

	delay := c.window
	remainingToMax := b.maxDeadline.Sub(now)
	if remainingToMax <= 0 {
		delay = 0
	} else {
		delay = min(delay, remainingToMax)
	}

	b.timer = time.AfterFunc(delay, func() {
		c.fireBucket(key, gen)
	})
}

func (c *Coalescer) flushBucketLocked(key string) {
	b, exists := c.buckets[key]
	if !exists {
		return
	}
	if b.timer != nil {
		b.timer.Stop()
	}
	b.gen++
	delete(c.buckets, key)
	batch := b.batch
	batch.Combined = rebuildCombined(batch.Events)
	if c.onFlush != nil {
		sem := c.flushSem
		c.wg.Go(func() {
			if sem != nil {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-c.runCtx.Done():
					return
				}
			}
			c.onFlush(c.runCtx, batch)
		})
	}
}

func (c *Coalescer) fireBucket(key string, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	b, exists := c.buckets[key]
	if !exists || b.gen != gen {
		return
	}
	c.flushBucketLocked(key)
}

func scopeKey(accountID, threadID string) string {
	return accountID + "\x00" + threadID
}
