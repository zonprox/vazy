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

func TestLimiterClassUploadConcurrencyAndChunkPacingSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		lim := NewLimiter(Config{
			Capacity:             10,
			RefillPerSecond:      10,
			MinJitter:            0,
			MaxJitter:            0,
			UploadMinJitter:      150 * time.Millisecond,
			UploadMaxJitter:      150 * time.Millisecond,
			MaxConcurrentUploads: 2,
		})

		// Acquire 2 concurrent upload slots.
		start1 := time.Now()
		rel1, err := lim.AcquireUpload(t.Context())
		if err != nil {
			t.Fatalf("AcquireUpload 1: %v", err)
		}
		if elapsed := time.Since(start1); elapsed != 150*time.Millisecond {
			t.Fatalf("upload 1 pacing = %v, want 150ms", elapsed)
		}
		rel2, err := lim.AcquireUpload(t.Context())
		if err != nil {
			t.Fatalf("AcquireUpload 2: %v", err)
		}

		// 3rd concurrent upload blocks until one slot releases.
		rel3Ch := make(chan func(), 1)
		err3Ch := make(chan error, 1)
		go func() {
			rel, err := lim.AcquireUpload(t.Context())
			if err != nil {
				err3Ch <- err
				return
			}
			rel3Ch <- rel
		}()
		synctest.Wait()

		select {
		case <-rel3Ch:
			t.Fatal("3rd upload acquired while 2 slots were still held")
		case err := <-err3Ch:
			t.Fatalf("unexpected upload 3 error: %v", err)
		default:
		}

		// Release slot 1 -> upload 3 completes after 150ms chunk pacing.
		rel1()
		time.Sleep(150 * time.Millisecond)
		synctest.Wait()

		rel3 := <-rel3Ch
		rel3()
		rel2()

		// Context cancellation while waiting for full semaphore fails cleanly.
		relA, _ := lim.AcquireUpload(t.Context())
		relB, _ := lim.AcquireUpload(t.Context())
		ctx, cancel := context.WithCancel(t.Context())
		cancelErrCh := make(chan error, 1)
		go func() {
			_, err := lim.AcquireUpload(ctx)
			cancelErrCh <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-cancelErrCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled on blocked upload, got %v", err)
		}
		relA()
		relB()
	})
}

func TestLimiterClassDestructiveSpacingAndRollingCapSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		lim := NewLimiter(Config{
			Capacity:              10,
			RefillPerSecond:       10,
			MinJitter:             0,
			MaxJitter:             0,
			DestructiveMinSpacing: 3 * time.Second,
			MaxDestructivePerHour: 2,
		})

		// 1. First destructive call succeeds immediately.
		if err := lim.AcquireClass(t.Context(), ClassDestructive, "t1"); err != nil {
			t.Fatalf("destructive 1: %v", err)
		}

		// 2. Second destructive call (even on different thread) waits 3s minimum spacing.
		done2 := make(chan error, 1)
		go func() {
			done2 <- lim.AcquireClass(t.Context(), ClassDestructive, "t2")
		}()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		select {
		case err := <-done2:
			t.Fatalf("destructive 2 bypassed 3s spacing: %v", err)
		default:
		}
		time.Sleep(1 * time.Second)
		synctest.Wait()
		if err := <-done2; err != nil {
			t.Fatalf("destructive 2 after 3s: %v", err)
		}

		// 3. Third destructive call within the hour hits rolling cap (2).
		err3 := lim.AcquireClass(t.Context(), ClassDestructive, "t3")
		if !errors.Is(err3, ErrDestructiveQuotaExceeded) || !errors.Is(err3, ErrHourlyQuotaExceeded) {
			t.Fatalf("expected ErrDestructiveQuotaExceeded / ErrHourlyQuotaExceeded, got %v", err3)
		}
		if got := lim.DestructiveLastHour(); got != 2 {
			t.Fatalf("DestructiveLastHour = %d, want 2", got)
		}

		// 4. Advance virtual clock 1 hour -> rolling cap resets.
		time.Sleep(time.Hour + time.Second)
		synctest.Wait()
		if err := lim.AcquireClass(t.Context(), ClassDestructive, "t4"); err != nil {
			t.Fatalf("destructive after 1h window failed: %v", err)
		}
	})
}

func TestLimiterHalfOpenProbeCancellationReleaseAndTimeoutSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		lim := NewLimiter(Config{
			Capacity:             5,
			RefillPerSecond:      5,
			MinJitter:            500 * time.Millisecond,
			MaxJitter:            500 * time.Millisecond,
			FailureThreshold:     1,
			OpenCooldown:         5 * time.Second,
			HalfOpenProbeTimeout: 10 * time.Second,
		})

		// Trip breaker -> open -> advance past cooldown -> half_open.
		lim.RecordFailure()
		if lim.State() != StateOpen {
			t.Fatalf("state = %s, want open", lim.State())
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if lim.State() != StateHalfOpen {
			t.Fatalf("state = %s, want half_open", lim.State())
		}

		// 1. Context cancellation during half-open jitter MUST release halfOpenBusy.
		ctx, cancel := context.WithCancel(t.Context())
		errCh := make(chan error, 1)
		go func() {
			errCh <- lim.Acquire(ctx)
		}()
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		cancel()
		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled during jitter, got %v", err)
		}

		// Next probe must succeed immediately (not deadlocked with "probe in progress").
		probeCh := make(chan error, 1)
		go func() {
			probeCh <- lim.Acquire(t.Context())
		}()
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		if err := <-probeCh; err != nil {
			t.Fatalf("probe after canceled jitter failed: %v", err)
		}

		// While probe is busy, a second acquire fails with ErrCircuitOpen.
		if err := lim.Acquire(t.Context()); !errors.Is(err, ErrCircuitOpen) {
			t.Fatalf("expected ErrCircuitOpen while probe busy, got %v", err)
		}

		// 2. Explicit ReleaseProbe clears halfOpenBusy without tripping/closing the breaker.
		lim.ReleaseProbe()
		if lim.State() != StateHalfOpen {
			t.Fatalf("state after ReleaseProbe = %s, want half_open", lim.State())
		}

		// Re-acquire probe and abandon it without calling Record*/ReleaseProbe.
		go func() {
			probeCh <- lim.Acquire(t.Context())
		}()
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		if err := <-probeCh; err != nil {
			t.Fatalf("probe after ReleaseProbe failed: %v", err)
		}
		if err := lim.Acquire(t.Context()); !errors.Is(err, ErrCircuitOpen) {
			t.Fatalf("expected ErrCircuitOpen while abandoned probe busy, got %v", err)
		}

		// 3. Advancing past HalfOpenProbeTimeout automatically recovers the half-open slot.
		time.Sleep(10 * time.Second)
		synctest.Wait()
		go func() {
			probeCh <- lim.Acquire(t.Context())
		}()
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		if err := <-probeCh; err != nil {
			t.Fatalf("probe after HalfOpenProbeTimeout failed: %v", err)
		}
		lim.RecordSuccess()
		if lim.State() != StateClosed {
			t.Fatalf("state after final RecordSuccess = %s, want closed", lim.State())
		}
	})
}
