package antiban

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestLimiterTokenBucketAndRefillSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		lim := NewLimiter(Config{
			Capacity:          2,
			RefillPerSecond:   1,
			MinJitter:         0,
			MaxJitter:         0,
			FailureThreshold:  3,
			OpenCooldown:      10 * time.Second,
			RateLimitCooldown: 30 * time.Second,
		})

		// First two acquires consume burst immediately.
		start := time.Now()
		if err := lim.Acquire(t.Context()); err != nil {
			t.Fatalf("acquire 1: %v", err)
		}
		if err := lim.Acquire(t.Context()); err != nil {
			t.Fatalf("acquire 2: %v", err)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("burst took %v, want 0", elapsed)
		}

		// Third acquire must wait 1s for token refill under virtual clock.
		done := make(chan error, 1)
		go func() {
			done <- lim.Acquire(t.Context())
		}()

		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("acquired too early after 500ms: %v", err)
		default:
		}

		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		if err := <-done; err != nil {
			t.Fatalf("acquire 3 after 1s failed: %v", err)
		}
	})
}

func TestLimiterCircuitBreakerTransitionsSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		lim := NewLimiter(Config{
			Capacity:          5,
			RefillPerSecond:   5,
			MinJitter:         0,
			MaxJitter:         0,
			FailureThreshold:  2,
			OpenCooldown:      15 * time.Second,
			RateLimitCooldown: 60 * time.Second,
		})

		lim.RecordFailure()
		if lim.State() != StateClosed {
			t.Fatalf("state after 1 failure = %s, want closed", lim.State())
		}
		lim.RecordFailure()
		if lim.State() != StateOpen {
			t.Fatalf("state after 2 failures = %s, want open", lim.State())
		}

		if err := lim.Acquire(t.Context()); !errors.Is(err, ErrCircuitOpen) {
			t.Fatalf("expected ErrCircuitOpen while open, got %v", err)
		}

		// Advance virtual clock past OpenCooldown -> HalfOpen allows one probe.
		time.Sleep(15 * time.Second)
		synctest.Wait()

		if lim.State() != StateHalfOpen {
			t.Fatalf("state after cooldown = %s, want half_open", lim.State())
		}
		if err := lim.Acquire(t.Context()); err != nil {
			t.Fatalf("half-open probe acquire failed: %v", err)
		}
		// Concurrent second acquire while probe busy is rejected.
		if err := lim.Acquire(t.Context()); !errors.Is(err, ErrCircuitOpen) {
			t.Fatalf("expected ErrCircuitOpen during busy half-open probe, got %v", err)
		}

		lim.RecordSuccess()
		if lim.State() != StateClosed {
			t.Fatalf("state after probe success = %s, want closed", lim.State())
		}

		// Rate limit trips immediately for RateLimitCooldown.
		lim.RecordRateLimit(0)
		if lim.State() != StateOpen {
			t.Fatalf("state after rate limit = %s, want open", lim.State())
		}

		// Context cancellation while sleeping returns context.Canceled.
		lim2 := NewLimiter(Config{Capacity: 1, RefillPerSecond: 0.1, MinJitter: 0, MaxJitter: 0})
		_ = lim2.Acquire(t.Context())
		ctx, cancel := context.WithCancel(t.Context())
		errCh := make(chan error, 1)
		go func() {
			errCh <- lim2.Acquire(ctx)
		}()
		synctest.Wait()
		cancel()
		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}

func TestLimiterTieredAntiBanCooldownQuotaAndEscalationSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		lim := NewLimiter(Config{
			Capacity:             10,
			RefillPerSecond:      10,
			MinJitter:            0,
			MaxJitter:            0,
			PerThreadCooldown:    2 * time.Second,
			MaxWritesPerHour:     2,
			FailureThreshold:     3,
			OpenCooldown:         10 * time.Second,
			RateLimitCooldown:    30 * time.Second,
			MaxRateLimitCooldown: 2 * time.Minute,
		})

		// 1. First write on thread-A succeeds immediately; second write on same thread must wait 2s.
		if err := lim.AcquireClass(t.Context(), ClassWrite, "thread-A"); err != nil {
			t.Fatalf("write 1: %v", err)
		}
		done := make(chan error, 1)
		go func() {
			done <- lim.AcquireClass(t.Context(), ClassWrite, "thread-A")
		}()
		time.Sleep(1 * time.Second)
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("per-thread cooldown bypassed after 1s: %v", err)
		default:
		}
		time.Sleep(1 * time.Second)
		synctest.Wait()
		if err := <-done; err != nil {
			t.Fatalf("write 2 after 2s cooldown: %v", err)
		}

		// 2. Third write within the hour hits MaxWritesPerHour cap (2).
		if err := lim.AcquireClass(t.Context(), ClassWrite, "thread-B"); !errors.Is(err, ErrHourlyQuotaExceeded) {
			t.Fatalf("expected ErrHourlyQuotaExceeded, got %v", err)
		}
		if got := lim.WritesLastHour(); got != 2 {
			t.Fatalf("WritesLastHour = %d, want 2", got)
		}

		// 3. Consecutive rate-limit hits escalate cooldown: 30s -> 90s.
		lim.RecordRateLimit(0)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if lim.State() != StateHalfOpen {
			t.Fatalf("state after 1st 30s cooldown = %s, want half_open", lim.State())
		}

		lim.RecordRateLimit(0) // 2nd streak -> 90s
		time.Sleep(60 * time.Second)
		synctest.Wait()
		if lim.State() != StateOpen {
			t.Fatalf("state at 60s of 90s escalated cooldown = %s, want open", lim.State())
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if lim.State() != StateHalfOpen {
			t.Fatalf("state at 90s of escalated cooldown = %s, want half_open", lim.State())
		}
	})
}
