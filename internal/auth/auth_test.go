package auth

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"vazy/internal/storage"
)

func openTestDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSetupAdminConcurrentRaceAllowsSingleWinner(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	svc, err := NewService(t.Context(), db, Options{
		RequireSetupCode: false,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	const workers = 16
	start := make(chan struct{})
	var (
		wg          sync.WaitGroup
		winners     atomic.Int32
		alreadyInit atomic.Int32
		otherErrs   atomic.Int32
	)

	for i := range workers {
		wg.Go(func() {
			<-start
			_, err := svc.SetupAdmin(t.Context(), SetupRequest{
				Username:        "operator",
				Password:        "correct-horse-battery-staple-99",
				DisplayName:     "Operator",
				PreferredLocale: "vi",
				ClientIP:        "127.0.0.1",
				UserAgent:       "test-ua",
			})
			switch {
			case err == nil:
				winners.Add(1)
			case errors.Is(err, ErrAlreadyInitialized):
				alreadyInit.Add(1)
			default:
				t.Logf("worker %d unexpected error: %v", i, err)
				otherErrs.Add(1)
			}
		})
	}

	close(start)
	wg.Wait()

	if winners.Load() != 1 {
		t.Fatalf("winners = %d, want exactly 1", winners.Load())
	}
	if alreadyInit.Load() != workers-1 {
		t.Fatalf("alreadyInit = %d, want %d", alreadyInit.Load(), workers-1)
	}
	if otherErrs.Load() != 0 {
		t.Fatalf("otherErrs = %d, want 0", otherErrs.Load())
	}

	var count int
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM admin_accounts`).Scan(&count); err != nil {
		t.Fatalf("count admin_accounts: %v", err)
	}
	if count != 1 {
		t.Fatalf("admin_accounts row count = %d, want 1", count)
	}
}

func TestSetupCodeVerificationWipeAndRateLimitSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		db := openTestDB(t)
		var out bytes.Buffer
		svc, err := NewService(t.Context(), db, Options{
			RequireSetupCode: true,
			SetupOutput:      &out,
			Now:              time.Now,
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}

		line := out.String()
		const prefix = "[VAZY_BOOTSTRAP] One-time Setup Code: "
		if !strings.HasPrefix(line, prefix) {
			t.Fatalf("unexpected setup code output: %q", line)
		}
		code := strings.TrimSpace(strings.TrimPrefix(line, prefix))
		if len(code) != setupCodeLength {
			t.Fatalf("setup code length = %d, want %d", len(code), setupCodeLength)
		}

		// 5 failed attempts trigger rate limit on 6th attempt.
		for i := range maxSetupAttempts {
			_, err := svc.SetupAdmin(t.Context(), SetupRequest{
				Username:  "admin",
				Password:  "valid-long-password-1234",
				SetupCode: "WRONG-CODE",
				ClientIP:  "203.0.113.10",
			})
			if !errors.Is(err, ErrInvalidSetupCode) {
				t.Fatalf("attempt %d: expected ErrInvalidSetupCode, got %v", i, err)
			}
		}

		_, err = svc.SetupAdmin(t.Context(), SetupRequest{
			Username:  "admin",
			Password:  "valid-long-password-1234",
			SetupCode: code,
			ClientIP:  "203.0.113.10",
		})
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("expected ErrRateLimited on 6th attempt, got %v", err)
		}

		// Advance virtual clock past rateLimitWindow; valid setup code succeeds.
		time.Sleep(rateLimitWindow + time.Second)
		res, err := svc.SetupAdmin(t.Context(), SetupRequest{
			Username:        "admin",
			Password:        "valid-long-password-1234",
			PreferredLocale: "en",
			SetupCode:       code,
			ClientIP:        "203.0.113.10",
			UserAgent:       "Mozilla/5.0",
		})
		if err != nil {
			t.Fatalf("SetupAdmin after window elapsed: %v", err)
		}
		if res.Token == "" {
			t.Fatal("expected session token")
		}
		if len(svc.setupCode) != 0 {
			t.Fatal("expected setup code to be wiped from memory after commit")
		}

		// Re-opening Service after initialization must NOT emit a new setup code.
		var out2 bytes.Buffer
		svc2, err := NewService(t.Context(), db, Options{
			RequireSetupCode: true,
			SetupOutput:      &out2,
		})
		if err != nil {
			t.Fatalf("NewService post-init: %v", err)
		}
		if out2.Len() != 0 {
			t.Fatalf("expected no setup code output after init, got %q", out2.String())
		}
		st, err := svc2.Status(t.Context(), res.Token, "Mozilla/5.0")
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		if !st.Initialized || !st.Authenticated || st.RequiresSetupCode {
			t.Fatalf("unexpected status: %+v", st)
		}
	})
}

func TestArgon2idLoginPasswordRotationAndSessionRevocation(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	svc, err := NewService(t.Context(), db, Options{})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// Reject short password and invalid username.
	if _, err := svc.SetupAdmin(t.Context(), SetupRequest{
		Username: "ab",
		Password: "valid-long-password-123",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("expected ErrInvalidInput for short username, got %v", err)
	}
	if _, err := svc.SetupAdmin(t.Context(), SetupRequest{
		Username: "admin",
		Password: "short",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("expected ErrInvalidInput for short password, got %v", err)
	}

	s1, err := svc.SetupAdmin(t.Context(), SetupRequest{
		Username:        "owner",
		Password:        "initial-password-9999",
		DisplayName:     "Owner",
		PreferredLocale: "en",
		ClientIP:        "127.0.0.1",
		UserAgent:       "ua-1",
	})
	if err != nil {
		t.Fatalf("SetupAdmin: %v", err)
	}

	// Wrong password fails.
	if _, err := svc.Login(t.Context(), LoginRequest{
		Username:  "owner",
		Password:  "wrong-password-1234",
		ClientIP:  "127.0.0.1",
		UserAgent: "ua-2",
	}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("expected ErrInvalidCredentials, got %v", err)
	}

	// Login creates a second distinct session.
	s2, err := svc.Login(t.Context(), LoginRequest{
		Username:  "owner",
		Password:  "initial-password-9999",
		ClientIP:  "127.0.0.1",
		UserAgent: "ua-2",
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if s2.Token == s1.Token {
		t.Fatal("expected rotated distinct token on login")
	}

	// User-Agent binding check.
	if _, err := svc.Authenticate(t.Context(), s2.Token, "different-ua"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("expected ErrUnauthorized on UA mismatch, got %v", err)
	}
	if _, err := svc.Authenticate(t.Context(), s2.Token, "ua-2"); err != nil {
		t.Errorf("expected valid Authenticate, got %v", err)
	}

	// Password rotation revokes BOTH s1 and s2 and returns working s3.
	s3, err := svc.ChangePassword(t.Context(), "initial-password-9999", "rotated-strong-password-42", "ua-2")
	if err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if _, err := svc.Authenticate(t.Context(), s1.Token, "ua-1"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("expected s1 revoked after password change, got %v", err)
	}
	if _, err := svc.Authenticate(t.Context(), s2.Token, "ua-2"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("expected s2 revoked after password change, got %v", err)
	}
	if _, err := svc.Authenticate(t.Context(), s3.Token, "ua-2"); err != nil {
		t.Errorf("expected rotated session s3 valid, got %v", err)
	}

	// Locale update and logout.
	loc, err := svc.UpdateLocale(t.Context(), "vi")
	if err != nil || loc != "vi" {
		t.Errorf("UpdateLocale = (%q, %v)", loc, err)
	}
	if err := svc.Logout(t.Context(), s3.Token); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := svc.Authenticate(t.Context(), s3.Token, "ua-2"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("expected s3 revoked after Logout, got %v", err)
	}
	var logoutActor string
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT actor FROM audit_logs WHERE event_type = 'admin.logout' ORDER BY created_at DESC LIMIT 1`).Scan(&logoutActor); err != nil {
		t.Fatalf("query logout audit_log: %v", err)
	}
	if logoutActor != "owner" {
		t.Errorf("logout audit actor = %q, want owner", logoutActor)
	}
}

func TestTurnstileSiteverifyValidationAndFailClosed(t *testing.T) {
	t.Parallel()

	var (
		statusCode int
		respJSON   string
		delay      time.Duration
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if delay > 0 {
			time.Sleep(delay)
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.Form.Get("secret") != "secret-key" {
			t.Errorf("unexpected secret %q", r.Form.Get("secret"))
		}
		if _, err := uuid.Parse(r.Form.Get("idempotency_key")); err != nil {
			t.Errorf("expected UUID idempotency_key, got %q: %v", r.Form.Get("idempotency_key"), err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(respJSON))
	}))
	defer srv.Close()

	verifier, err := NewTurnstileVerifier(true, "site-key", "secret-key", []string{"Vazy.Example.com"})
	if err != nil {
		t.Fatalf("NewTurnstileVerifier: %v", err)
	}
	verifier.verifyURL = srv.URL

	// 1. Valid verification
	statusCode = http.StatusOK
	respJSON = `{"success":true,"action":"admin_setup","hostname":"vazy.example.com"}`
	if err := verifier.Verify(t.Context(), "tok-1", TurnstileActionSetup, "198.51.100.2"); err != nil {
		t.Fatalf("expected valid Turnstile verification, got: %v", err)
	}

	// 2. Empty token rejected before network call
	if err := verifier.Verify(t.Context(), "", TurnstileActionSetup, "198.51.100.2"); !errors.Is(err, ErrTurnstileFailed) {
		t.Errorf("expected ErrTurnstileFailed on empty token, got %v", err)
	}

	// 3. Wrong action rejected
	respJSON = `{"success":true,"action":"admin_login","hostname":"vazy.example.com"}`
	if err := verifier.Verify(t.Context(), "tok-2", TurnstileActionSetup, "198.51.100.2"); !errors.Is(err, ErrTurnstileFailed) {
		t.Errorf("expected ErrTurnstileFailed on action mismatch, got %v", err)
	}

	// 4. Wrong hostname rejected
	respJSON = `{"success":true,"action":"admin_setup","hostname":"evil.example.com"}`
	if err := verifier.Verify(t.Context(), "tok-3", TurnstileActionSetup, "198.51.100.2"); !errors.Is(err, ErrTurnstileFailed) {
		t.Errorf("expected ErrTurnstileFailed on hostname mismatch, got %v", err)
	}

	// 5. Rejected / error-codes failed closed
	respJSON = `{"success":false,"error-codes":["timeout-or-duplicate"]}`
	if err := verifier.Verify(t.Context(), "tok-4", TurnstileActionSetup, "198.51.100.2"); !errors.Is(err, ErrTurnstileFailed) {
		t.Errorf("expected ErrTurnstileFailed on success=false, got %v", err)
	}

	// 6. Upstream 500 failed closed
	statusCode = http.StatusInternalServerError
	respJSON = `{}`
	if err := verifier.Verify(t.Context(), "tok-5", TurnstileActionSetup, "198.51.100.2"); !errors.Is(err, ErrTurnstileFailed) {
		t.Errorf("expected ErrTurnstileFailed on HTTP 500, got %v", err)
	}

	// 7. Context timeout fails closed
	statusCode = http.StatusOK
	respJSON = `{"success":true,"action":"admin_setup","hostname":"vazy.example.com"}`
	delay = 100 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	if err := verifier.Verify(ctx, "tok-6", TurnstileActionSetup, "198.51.100.2"); !errors.Is(err, ErrTurnstileFailed) {
		t.Errorf("expected ErrTurnstileFailed on timeout, got %v", err)
	}
}

func TestClientIPTrustCFHeaders(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "127.0.0.1:45678"
	req.Header.Set("CF-Connecting-IP", "198.51.100.77")

	if got := ClientIP(req, false); got != "127.0.0.1" {
		t.Errorf("ClientIP(trust=false) = %q, want 127.0.0.1", got)
	}
	if got := ClientIP(req, true); got != "198.51.100.77" {
		t.Errorf("ClientIP(trust=true) = %q, want 198.51.100.77", got)
	}

	// Invalid CF header falls back to RemoteAddr.
	req.Header.Set("CF-Connecting-IP", "not-an-ip")
	if got := ClientIP(req, true); got != "127.0.0.1" {
		t.Errorf("ClientIP(trust=true, invalid CF IP) = %q, want 127.0.0.1", got)
	}
}
