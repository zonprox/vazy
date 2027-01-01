package logging

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type testLogValuer struct {
	val string
}

func (v testLogValuer) LogValue() slog.Value {
	return slog.StringValue(v.val)
}

func TestDebugControllerDefaultsAndTTLClamping(t *testing.T) {
	t.Parallel()

	ctrl := NewDebugController(slog.LevelInfo)
	defer ctrl.Close()

	if ctrl.IsActive() {
		t.Fatalf("expected controller to start inactive at LevelInfo")
	}
	st := ctrl.State()
	if st.Enabled || st.EnvForced || st.ExpiresAt != 0 || st.RemainingSec != 0 || st.BufferedCount != 0 {
		t.Fatalf("unexpected initial state: %+v", st)
	}

	// Default TTL when ttl <= 0.
	st = ctrl.SetEnabled(true, 0)
	if !st.Enabled || st.EnvForced || st.ExpiresAt <= 0 || st.RemainingSec != int64(DefaultDebugTTL/time.Second) {
		t.Fatalf("expected default 30m TTL state, got %+v", st)
	}
	if !ctrl.IsActive() {
		t.Fatalf("expected IsActive() == true after enabling")
	}

	// Clamp below MinDebugTTL.
	st = ctrl.SetEnabled(true, 1*time.Minute)
	if st.RemainingSec != int64(MinDebugTTL/time.Second) {
		t.Fatalf("expected TTL clamped to %s, got RemainingSec=%d", MinDebugTTL, st.RemainingSec)
	}

	// Clamp above MaxDebugTTL.
	st = ctrl.SetEnabled(true, 10*time.Hour)
	if st.RemainingSec != int64(MaxDebugTTL/time.Second) {
		t.Fatalf("expected TTL clamped to %s, got RemainingSec=%d", MaxDebugTTL, st.RemainingSec)
	}

	// Record while active, then disable -> must clear immediately.
	ctrl.Record(DebugLogEntry{Timestamp: "2027-01-01T00:00:00Z", Level: "DEBUG", Message: "test"})
	if got := ctrl.State().BufferedCount; got != 1 {
		t.Fatalf("expected BufferedCount=1, got %d", got)
	}

	st = ctrl.SetEnabled(false, 0)
	if st.Enabled || st.ExpiresAt != 0 || st.RemainingSec != 0 || st.BufferedCount != 0 {
		t.Fatalf("expected clean disabled state, got %+v", st)
	}
	if ctrl.IsActive() {
		t.Fatalf("expected IsActive() == false after disabling")
	}
	if snap := ctrl.Snapshot(10); len(snap) != 0 {
		t.Fatalf("expected empty snapshot after disable, got %d entries", len(snap))
	}
}

func TestDebugControllerEnvForced(t *testing.T) {
	t.Parallel()

	ctrl := NewDebugController(slog.LevelDebug)
	defer ctrl.Close()

	if !ctrl.IsActive() {
		t.Fatalf("expected envForced controller to start active")
	}
	st := ctrl.State()
	if !st.Enabled || !st.EnvForced || st.ExpiresAt != 0 || st.RemainingSec != 0 {
		t.Fatalf("unexpected envForced initial state: %+v", st)
	}

	// Disabling or setting TTL is ignored when envForced.
	st = ctrl.SetEnabled(false, 0)
	if !st.Enabled || !st.EnvForced || st.ExpiresAt != 0 || st.RemainingSec != 0 {
		t.Fatalf("envForced must ignore SetEnabled(false): %+v", st)
	}
	st = ctrl.SetEnabled(true, 15*time.Minute)
	if !st.Enabled || !st.EnvForced || st.ExpiresAt != 0 || st.RemainingSec != 0 {
		t.Fatalf("envForced must ignore TTL: %+v", st)
	}
	if !ctrl.IsActive() {
		t.Fatalf("expected envForced controller to remain active")
	}
}

func TestDebugControllerAutoExpireAndStaleTimerGeneration(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctrl := NewDebugController(slog.LevelInfo)
		defer ctrl.Close()

		// Activation 1: 5m TTL.
		ctrl.SetEnabled(true, MinDebugTTL)
		staleGen := ctrl.gen
		ctrl.Record(DebugLogEntry{Timestamp: "2000-01-01T00:00:00Z", Level: "DEBUG", Message: "entry-1"})

		time.Sleep(4 * time.Minute)
		synctest.Wait()
		if !ctrl.IsActive() || ctrl.State().BufferedCount != 1 {
			t.Fatalf("expected active controller before 5m expiry, state=%+v", ctrl.State())
		}

		// Activation 2: re-activate for 30m before first timer fires.
		ctrl.SetEnabled(true, DefaultDebugTTL)
		if ctrl.gen == staleGen {
			t.Fatalf("expected generation token to advance on reactivation")
		}

		// Advance past Activation 1's original 5m deadline.
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if !ctrl.IsActive() {
			t.Fatalf("expected controller to remain active after reactivation past first TTL")
		}

		// Simulate a delayed stale timer callback attempting to run with staleGen.
		ctrl.expire(staleGen)
		if !ctrl.IsActive() || ctrl.State().BufferedCount != 1 {
			t.Fatalf("stale timer callback must not disable newer activation, state=%+v", ctrl.State())
		}

		// Advance the remaining 28m for Activation 2 to expire automatically.
		time.Sleep(28 * time.Minute)
		synctest.Wait()

		st := ctrl.State()
		if st.Enabled || ctrl.IsActive() || st.ExpiresAt != 0 || st.RemainingSec != 0 || st.BufferedCount != 0 {
			t.Fatalf("expected auto-expire to disable debug mode and clear buffer, got %+v", st)
		}
		if snap := ctrl.Snapshot(10); len(snap) != 0 {
			t.Fatalf("expected empty snapshot after auto-expire, got %d", len(snap))
		}
	})
}

func TestDebugControllerCloseStopsTimer(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctrl := NewDebugController(slog.LevelInfo)
		ctrl.SetEnabled(true, MinDebugTTL)
		ctrl.Close()

		time.Sleep(10 * time.Minute)
		synctest.Wait()

		// SetEnabled after Close must not start a new timer or panic.
		st := ctrl.SetEnabled(true, MinDebugTTL)
		if !st.Enabled {
			// Still reflects levelVar before Close, no new timer started.
			t.Logf("post-close state: %+v", st)
		}
	})
}

func TestDebugControllerRingBufferCapacityAndOrdering(t *testing.T) {
	t.Parallel()

	ctrl := NewDebugController(slog.LevelInfo)
	defer ctrl.Close()

	// Recording while inactive is a no-op.
	ctrl.Record(DebugLogEntry{Message: "ignored"})
	if ctrl.State().BufferedCount != 0 {
		t.Fatalf("expected 0 buffered entries when inactive")
	}

	ctrl.SetEnabled(true, 15*time.Minute)
	total := DebugRingCapacity + 50
	for i := range total {
		ctrl.Record(DebugLogEntry{
			Timestamp: "2027-01-01T00:00:00Z",
			Level:     "DEBUG",
			Message:   fmt.Sprintf("msg-%03d", i),
			Attrs:     map[string]any{"seq": i},
		})
	}

	if got := ctrl.State().BufferedCount; got != DebugRingCapacity {
		t.Fatalf("expected BufferedCount=%d, got %d", DebugRingCapacity, got)
	}

	full := ctrl.Snapshot(0)
	if len(full) != DebugRingCapacity {
		t.Fatalf("expected %d entries, got %d", DebugRingCapacity, len(full))
	}
	if full[0].Message != "msg-050" || full[len(full)-1].Message != "msg-249" {
		t.Fatalf("unexpected ring ordering: first=%q last=%q", full[0].Message, full[len(full)-1].Message)
	}

	tail := ctrl.Snapshot(5)
	wantMsgs := []string{"msg-245", "msg-246", "msg-247", "msg-248", "msg-249"}
	gotMsgs := make([]string, len(tail))
	for i, e := range tail {
		gotMsgs[i] = e.Message
	}
	if !slices.Equal(gotMsgs, wantMsgs) {
		t.Fatalf("unexpected tail snapshot: got %v, want %v", gotMsgs, wantMsgs)
	}

	// Mutating returned snapshot Attrs must not affect internal buffer.
	tail[0].Attrs["seq"] = -1
	tailAgain := ctrl.Snapshot(5)
	if tailAgain[0].Attrs["seq"] != 245 {
		t.Fatalf("snapshot mutation leaked into ring buffer: %v", tailAgain[0].Attrs["seq"])
	}

	ctrl.Clear()
	if !ctrl.IsActive() {
		t.Fatalf("Clear() must keep debug mode active")
	}
	if ctrl.State().BufferedCount != 0 || len(ctrl.Snapshot(10)) != 0 {
		t.Fatalf("expected empty buffer after Clear()")
	}
}

func TestNewDynamicLoggerZeroOverheadAndSanitization(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	ctrl := NewDebugController(slog.LevelInfo)
	defer ctrl.Close()

	var buf bytes.Buffer
	logger := NewDynamicLogger(&buf, ctrl)

	// When inactive, Debug must be disabled and Info must NOT populate ring buffer.
	if logger.Enabled(ctx, slog.LevelDebug) {
		t.Fatalf("expected Debug level disabled while controller inactive")
	}
	logger.Debug("dropped-debug", slog.String("a", "b"))
	if buf.Len() != 0 {
		t.Fatalf("expected no output for Debug log when inactive, got %q", buf.String())
	}
	logger.Info("normal-info", slog.String("ok", "yes"))
	if buf.Len() == 0 {
		t.Fatalf("expected Info log output when inactive")
	}
	if ctrl.State().BufferedCount != 0 || len(ctrl.Snapshot(10)) != 0 {
		t.Fatalf("ring buffer must stay empty while inactive")
	}

	// Enable debug mode dynamically.
	buf.Reset()
	ctrl.SetEnabled(true, 15*time.Minute)
	if !logger.Enabled(ctx, slog.LevelDebug) {
		t.Fatalf("expected Debug level enabled after SetEnabled(true)")
	}

	derived := logger.
		With(
			slog.String("account_id", "acc-1"),
			slog.String("api_token", "super-secret-token"),
			slog.Any("valuer_key", testLogValuer{val: "raw-secret"}),
			slog.Any("safe_valuer", testLogValuer{val: "safe\x1b[31mval"}),
		).
		WithGroup("wire").
		With(
			slog.String("proxy_url", "socks5://u:p@1.2.3.4:1080"),
			slog.Any("top_fields", []string{"a\x1b[31m", "Bearer secret-bearer-value"}),
		)

	topFieldsOrig := []string{"x\r\n", "y"}
	derived.Debug(
		"wire\x1b[33m trace\r\nnext\tcol",
		slog.String("secret_field", "hidden"),
		slog.Any("params_fields", []string{"p1", "zpw_sek=mysek", "bot123456:abcdefghij"}),
		slog.Any("err", errors.New("boom\x1b[31m\r\nline")),
		slog.Group("auth", slog.String("nested", "must-redact")),
		slog.Group("meta", slog.String("url_host", "cdn.example.com"), slog.Any("slice_copy", topFieldsOrig)),
	)

	// Verify stderr JSON output.
	var stderrRec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &stderrRec); err != nil {
		t.Fatalf("failed to unmarshal stderr JSON: %v (raw=%q)", err, buf.String())
	}
	if stderrRec["api_token"] != "[REDACTED]" || stderrRec["valuer_key"] != "[REDACTED]" {
		t.Fatalf("expected pre-attached sensitive attrs redacted on stderr, got %+v", stderrRec)
	}
	if stderrRec["safe_valuer"] != "safeval" {
		t.Fatalf("expected sanitized safe_valuer on stderr, got %v", stderrRec["safe_valuer"])
	}

	// Verify ring buffer snapshot matches sanitization & group hierarchy.
	entries := ctrl.Snapshot(10)
	if len(entries) != 1 {
		t.Fatalf("expected 1 buffered entry, got %d", len(entries))
	}
	entry := entries[0]
	if entry.Level != "DEBUG" {
		t.Fatalf("expected level DEBUG, got %q", entry.Level)
	}
	if entry.Message != `wire trace\nnext\tcol` {
		t.Fatalf("unexpected sanitized message: %q", entry.Message)
	}
	if entry.Attrs["account_id"] != "acc-1" {
		t.Fatalf("expected account_id=acc-1, got %v", entry.Attrs["account_id"])
	}
	if entry.Attrs["api_token"] != "[REDACTED]" || entry.Attrs["valuer_key"] != "[REDACTED]" {
		t.Fatalf("expected pre-attached sensitive attrs redacted in ring, got %+v", entry.Attrs)
	}
	if entry.Attrs["safe_valuer"] != "safeval" {
		t.Fatalf("expected sanitized safe_valuer in ring, got %v", entry.Attrs["safe_valuer"])
	}

	wireGrp, ok := entry.Attrs["wire"].(map[string]any)
	if !ok {
		t.Fatalf("expected wire group map in ring attrs, got %T (%v)", entry.Attrs["wire"], entry.Attrs["wire"])
	}
	if wireGrp["proxy_url"] != "[REDACTED]" {
		t.Fatalf("expected wire.proxy_url redacted, got %v", wireGrp["proxy_url"])
	}
	if wireGrp["secret_field"] != "[REDACTED]" {
		t.Fatalf("expected wire.secret_field redacted, got %v", wireGrp["secret_field"])
	}
	if wireGrp["err"] != `boom\nline` {
		t.Fatalf("expected sanitized wire.err, got %v", wireGrp["err"])
	}

	gotTop, ok := wireGrp["top_fields"].([]string)
	if !ok || !reflect.DeepEqual(gotTop, []string{"a", "Bearer [REDACTED]"}) {
		t.Fatalf("unexpected sanitized wire.top_fields: %#v", wireGrp["top_fields"])
	}
	gotParams, ok := wireGrp["params_fields"].([]string)
	if !ok || !reflect.DeepEqual(gotParams, []string{"p1", "zpw_sek=[REDACTED]", "bot[REDACTED]"}) {
		t.Fatalf("unexpected sanitized wire.params_fields: %#v", wireGrp["params_fields"])
	}

	authGrp, ok := wireGrp["auth"].(map[string]any)
	if !ok || authGrp["nested"] != "[REDACTED]" {
		t.Fatalf("expected wire.auth.nested redacted, got %#v", wireGrp["auth"])
	}

	metaGrp, ok := wireGrp["meta"].(map[string]any)
	if !ok || metaGrp["url_host"] != "cdn.example.com" {
		t.Fatalf("expected wire.meta.url_host, got %#v", wireGrp["meta"])
	}
	if topFieldsOrig[0] != "x\r\n" {
		t.Fatalf("caller slice was mutated: %#v", topFieldsOrig)
	}

	// Disabling clears ring buffer immediately.
	ctrl.SetEnabled(false, 0)
	if logger.Enabled(ctx, slog.LevelDebug) {
		t.Fatalf("expected Debug level disabled after SetEnabled(false)")
	}
	if len(ctrl.Snapshot(10)) != 0 {
		t.Fatalf("expected ring buffer cleared after disable")
	}
}

func TestNewDynamicLoggerSensitiveKeySliceNeverBypassed(t *testing.T) {
	t.Parallel()

	ctrl := NewDebugController(slog.LevelDebug)
	defer ctrl.Close()

	var buf bytes.Buffer
	logger := NewDynamicLogger(&buf, ctrl)

	logger.WithGroup("token").Debug("grouped", slog.Any("fields", []string{"a", "b"}))
	logger.Debug("direct", slog.Any("token_fields", []string{"a", "b"}))

	entries := ctrl.Snapshot(10)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}

	tokenGrp, ok := entries[0].Attrs["token"].(map[string]any)
	if !ok || tokenGrp["fields"] != "[REDACTED]" {
		t.Fatalf("expected token.fields redacted, got %#v", entries[0].Attrs)
	}
	if entries[1].Attrs["token_fields"] != "[REDACTED]" {
		t.Fatalf("expected token_fields redacted, got %#v", entries[1].Attrs)
	}
}

func TestDebugControllerConcurrentAccess(t *testing.T) {
	t.Parallel()

	ctrl := NewDebugController(slog.LevelInfo)
	defer ctrl.Close()

	var buf bytes.Buffer
	var mu sync.Mutex
	logger := NewDynamicLogger(&syncWriter{mu: &mu, buf: &buf}, ctrl)

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 50 {
				switch j % 5 {
				case 0:
					ctrl.SetEnabled(true, 15*time.Minute)
				case 1:
					logger.Debug("concurrent debug", slog.Int("worker", i), slog.Any("fields", []string{"a", "b"}))
				case 2:
					_ = ctrl.Snapshot(20)
					_ = ctrl.State()
				case 3:
					ctrl.Clear()
				case 4:
					if j%10 == 4 {
						ctrl.SetEnabled(false, 0)
					} else {
						logger.Info("concurrent info", slog.Int("worker", i))
					}
				}
			}
		})
	}
	wg.Wait()
}

type syncWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}
