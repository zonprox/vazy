package challenger_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/policy"
	"vazy/internal/server"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

type spyZaloMgr struct {
	zalo.AccountManager
	sendCount atomic.Int64
	mu        sync.Mutex
	sent      []zalo.SendTextRequest
}

func (m *spyZaloMgr) SendText(_ context.Context, _ string, req zalo.SendTextRequest) (string, error) {
	m.sendCount.Add(1)
	m.mu.Lock()
	m.sent = append(m.sent, req)
	m.mu.Unlock()
	return "zmsg-" + uuid.NewV7().String(), nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func testMasterKey(seed byte) []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = seed + byte(i)
	}
	return k
}

type testStack struct {
	db        *storage.DB
	vault     *storage.Vault
	authSvc   *auth.Service
	policyEng *policy.Engine
	approvals *approval.Queue
	tasks     *task.Service
	agent     *ai.Agent
	srv       *server.Server
	ts        *httptest.Server
}

func newTestStack(t *testing.T, authOpts auth.Options, cfgOverride func(*config.Config), zaloMgr zalo.AccountManager) *testStack {
	t.Helper()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "challenger.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := testMasterKey(17)
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	authSvc, err := auth.NewService(t.Context(), db, authOpts)
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	policyEng, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, zaloMgr, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	appQ, err := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	wsHub := server.NewWSHub(slog.New(slog.DiscardHandler))
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, zaloMgr, nil, nil, nil, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}

	cfg := config.Config{
		ListenAddr:       "127.0.0.1:8080",
		MasterKey:        masterKey,
		RequireSetupCode: authOpts.RequireSetupCode,
		TurnstileSiteKey: authOpts.TurnstileSiteKey,
		AllowedOrigins:   []string{"https://vazy.example.com", "http://127.0.0.1:8080"},
		Timezone:         "Asia/Ho_Chi_Minh",
	}
	if cfgOverride != nil {
		cfgOverride(&cfg)
	}

	staticFS := fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><html><head><title>Vazy</title></head><body><div id="root"></div></body></html>`)},
	}

	srv, err := server.New(server.Dependencies{
		Config:    cfg,
		DB:        db,
		Auth:      authSvc,
		ZaloMgr:   zaloMgr,
		PolicyEng: policyEng,
		Approvals: appQ,
		Tasks:     taskSvc,
		Agent:     agent,
		Registry:  reg,
		WSHub:     wsHub,
		StaticFS:  staticFS,
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	return &testStack{
		db:        db,
		vault:     vault,
		authSvc:   authSvc,
		policyEng: policyEng,
		approvals: appQ,
		tasks:     taskSvc,
		agent:     agent,
		srv:       srv,
		ts:        ts,
	}
}

func TestRaceSetupAdmin20Goroutines(t *testing.T) {
	t.Parallel()

	for _, requireCode := range []bool{false, true} {
		name := "no_setup_code"
		if requireCode {
			name = "with_setup_code"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var setupBuf bytes.Buffer
			st := newTestStack(t, auth.Options{
				RequireSetupCode: requireCode,
				SetupOutput:      &setupBuf,
			}, nil, nil)

			var setupCode string
			if requireCode {
				const prefix = "[VAZY_BOOTSTRAP] One-time Setup Code: "
				line := setupBuf.String()
				if !strings.HasPrefix(line, prefix) {
					t.Fatalf("missing setup code banner: %q", line)
				}
				setupCode = strings.TrimSpace(strings.TrimPrefix(line, prefix))
			}

			const workers = 20
			start := make(chan struct{})
			var (
				wg       sync.WaitGroup
				created  atomic.Int64
				rejected atomic.Int64
				other    atomic.Int64
			)

			bodyBytes, _ := json.Marshal(map[string]string{
				"username":         "owner01",
				"password":         "Correct-Horse-Battery-Staple-2026!",
				"display_name":     "Owner",
				"preferred_locale": "en",
				"setup_code":       setupCode,
			})

			for range workers {
				wg.Go(func() {
					<-start
					req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, st.ts.URL+"/api/v1/setup/admin", bytes.NewReader(bodyBytes))
					req.Header.Set("Content-Type", "application/json")
					resp, err := st.ts.Client().Do(req)
					if err != nil {
						other.Add(1)
						return
					}
					_ = resp.Body.Close()
					switch resp.StatusCode {
					case http.StatusCreated:
						created.Add(1)
					case http.StatusForbidden, http.StatusConflict:
						rejected.Add(1)
					default:
						t.Logf("unexpected status %d", resp.StatusCode)
						other.Add(1)
					}
				})
			}
			close(start)
			wg.Wait()

			if created.Load() != 1 || rejected.Load() != workers-1 || other.Load() != 0 {
				t.Fatalf("created=%d rejected=%d other=%d, want 1 / %d / 0", created.Load(), rejected.Load(), other.Load(), workers-1)
			}

			// Verify singleton DB row and permanent route closure.
			var rowCount int
			if err := st.db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM admin_accounts`).Scan(&rowCount); err != nil || rowCount != 1 {
				t.Fatalf("admin_accounts count = %d (err=%v), want 1", rowCount, err)
			}
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, st.ts.URL+"/api/v1/setup/admin", bytes.NewReader(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			resp, err := st.ts.Client().Do(req)
			if err != nil {
				t.Fatalf("post-init setup check: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("post-init status = %d, want 403", resp.StatusCode)
			}
		})
	}
}

func TestRaceApproveHTTPAndZalobot20Goroutines(t *testing.T) {
	t.Parallel()

	spy := &spyZaloMgr{}
	st := newTestStack(t, auth.Options{SetupOutput: io.Discard}, nil, spy)

	// Setup admin and capture session cookie.
	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, st.ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"Strong-Password-2026!","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := st.ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookies := setupResp.Cookies()
	_ = setupResp.Body.Close()
	if setupResp.StatusCode != http.StatusCreated || len(cookies) == 0 {
		t.Fatalf("setup failed: status=%d cookies=%d", setupResp.StatusCode, len(cookies))
	}

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := st.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Work', 'imei-1', 'ua-1', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert zalo_account: %v", err)
	}

	item, err := st.approvals.Enqueue(t.Context(), approval.EnqueueInput{
		AccountID:  acctID,
		ThreadID:   "thread-1",
		ActionType: approval.ActionSendReply,
		Payload: map[string]any{
			"thread_type": "user",
			"text":        "Dạ em xác nhận lịch họp 14h ạ.",
		},
		Confidence: 0.91,
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	const httpWorkers = 10
	const botWorkers = 10
	start := make(chan struct{})
	var (
		wg          sync.WaitGroup
		httpWins    atomic.Int64
		httpConf    atomic.Int64
		httpOther   atomic.Int64
		botWins     atomic.Int64
		botRejected atomic.Int64
		botOther    atomic.Int64
	)

	for range httpWorkers {
		wg.Go(func() {
			<-start
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, st.ts.URL+"/api/v1/approvals/"+item.ID+"/approve", strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(cookies[0])
			resp, err := st.ts.Client().Do(req)
			if err != nil {
				httpOther.Add(1)
				return
			}
			_ = resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusOK:
				httpWins.Add(1)
			case http.StatusConflict:
				httpConf.Add(1)
			default:
				t.Logf("unexpected HTTP approve status %d", resp.StatusCode)
				httpOther.Add(1)
			}
		})
	}

	for range botWorkers {
		wg.Go(func() {
			<-start
			_, err := st.agent.HandleApprove(t.Context(), zalobot.CommandContext{
				BotID:          "bot-1",
				BoundAccountID: acctID,
				FromID:         "owner-1",
				ChatID:         "owner-1",
			}, item.ShortCode)
			switch {
			case err == nil:
				botWins.Add(1)
			case errors.Is(err, approval.ErrAlreadyResolved):
				botRejected.Add(1)
			default:
				t.Logf("unexpected bot approve error: %v", err)
				botOther.Add(1)
			}
		})
	}

	close(start)
	wg.Wait()

	totalWins := httpWins.Load() + botWins.Load()
	totalLost := httpConf.Load() + botRejected.Load()
	if totalWins != 1 || totalLost != httpWorkers+botWorkers-1 || httpOther.Load() != 0 || botOther.Load() != 0 {
		t.Fatalf("wins=%d lost=%d httpOther=%d botOther=%d", totalWins, totalLost, httpOther.Load(), botOther.Load())
	}
	if spy.sendCount.Load() != 1 {
		t.Fatalf("SendText dispatch count = %d, want exactly 1", spy.sendCount.Load())
	}
}

func TestTurnstileAndAuthBoundaries(t *testing.T) {
	// Sequential because subtest intercepts http.DefaultTransport for Turnstile Siteverify endpoint.
	origTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = origTransport })

	var (
		tsStatus atomic.Int32
		tsDelay  atomic.Int64 // nanoseconds
		tsBody   atomic.Value // string
		lastIP   atomic.Value // string
	)
	tsStatus.Store(http.StatusOK)
	tsBody.Store(`{"success":true,"action":"admin_setup","hostname":"vazy.example.com"}`)
	lastIP.Store("")

	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "challenges.cloudflare.com" {
			if d := time.Duration(tsDelay.Load()); d > 0 {
				select {
				case <-time.After(d):
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			rawBody, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(rawBody))
			_ = r.ParseForm()
			lastIP.Store(r.Form.Get("remoteip"))
			bodyStr, _ := tsBody.Load().(string)
			return &http.Response{
				StatusCode: int(tsStatus.Load()),
				Body:       io.NopCloser(strings.NewReader(bodyStr)),
				Header:     http.Header{"Content-Type": {"application/json"}},
				Request:    r,
			}, nil
		}
		return origTransport.RoundTrip(r)
	})

	verifier, err := auth.NewTurnstileVerifier(true, "site-key-1", "secret-key-1", []string{"vazy.example.com"})
	if err != nil {
		t.Fatalf("NewTurnstileVerifier: %v", err)
	}

	var setupOut bytes.Buffer
	st := newTestStack(t, auth.Options{
		RequireSetupCode: true,
		Turnstile:        verifier,
		TurnstileSiteKey: "site-key-1",
		SetupOutput:      &setupOut,
	}, func(c *config.Config) {
		c.TrustCFHeaders = false
		c.RequireTurnstile = true
		c.TurnstileHostnames = []string{"vazy.example.com"}
	}, nil)

	const prefix = "[VAZY_BOOTSTRAP] One-time Setup Code: "
	setupCode := strings.TrimSpace(strings.TrimPrefix(setupOut.String(), prefix))

	// 1. CF-Connecting-IP spoofing MUST be ignored when TrustCFHeaders=false.
	probeReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/login", nil)
	probeReq.RemoteAddr = "198.51.100.99:5555"
	probeReq.Header.Set("CF-Connecting-IP", "203.0.113.1")
	if got := auth.ClientIP(probeReq, false); got != "198.51.100.99" {
		t.Fatalf("ClientIP(TrustCFHeaders=false) = %q, want 198.51.100.99", got)
	}

	// 2. SetupCode rate-limit lockout after 5 bad guesses even when attacker rotates CF-Connecting-IP.
	for i := range 5 {
		payload, _ := json.Marshal(map[string]string{
			"username":         "admin",
			"password":         "Strong-Password-2026!",
			"preferred_locale": "en",
			"setup_code":       "BAD-CODE-GUESS",
			"turnstile_token":  "tok-ok",
		})
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, st.ts.URL+"/api/v1/setup/admin", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("CF-Connecting-IP", "203.0.113."+string(rune('1'+i)))
		resp, err := st.ts.Client().Do(req)
		if err != nil {
			t.Fatalf("bad setup attempt %d: %v", i, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("bad setup attempt %d status = %d, want 403", i, resp.StatusCode)
		}
	}

	// 6th attempt with VALID setup code MUST still be locked out (429) because CF-Connecting-IP spoofing was ignored.
	validPayload, _ := json.Marshal(map[string]string{
		"username":         "admin",
		"password":         "Strong-Password-2026!",
		"preferred_locale": "en",
		"setup_code":       setupCode,
		"turnstile_token":  "tok-ok",
	})
	lockReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, st.ts.URL+"/api/v1/setup/admin", bytes.NewReader(validPayload))
	lockReq.Header.Set("Content-Type", "application/json")
	lockReq.Header.Set("CF-Connecting-IP", "203.0.113.250")
	lockResp, err := st.ts.Client().Do(lockReq)
	if err != nil {
		t.Fatalf("locked setup attempt: %v", err)
	}
	_ = lockResp.Body.Close()
	if lockResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("6th setup attempt after 5 bad guesses = %d, want 429 Too Many Requests", lockResp.StatusCode)
	}

	// 3. Turnstile fail-closed probes (upstream 500, wrong action, wrong hostname, timeout) on a fresh un-locked stack.
	var setupOut2 bytes.Buffer
	st2 := newTestStack(t, auth.Options{
		RequireSetupCode: true,
		Turnstile:        verifier,
		TurnstileSiteKey: "site-key-1",
		SetupOutput:      &setupOut2,
	}, func(c *config.Config) {
		c.TrustCFHeaders = false
		c.RequireTurnstile = true
		c.TurnstileHostnames = []string{"vazy.example.com"}
	}, nil)
	setupCode2 := strings.TrimSpace(strings.TrimPrefix(setupOut2.String(), prefix))
	p2, _ := json.Marshal(map[string]string{
		"username":         "admin",
		"password":         "Strong-Password-2026!",
		"preferred_locale": "en",
		"setup_code":       setupCode2,
		"turnstile_token":  "tok-test",
	})

	trySetup := func(expectStatus int, label string) []*http.Cookie {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, st2.ts.URL+"/api/v1/setup/admin", bytes.NewReader(p2))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("CF-Connecting-IP", "198.51.100.77")
		resp, err := st2.ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s request failed: %v", label, err)
		}
		cookies := resp.Cookies()
		_ = resp.Body.Close()
		if resp.StatusCode != expectStatus {
			t.Fatalf("%s status = %d, want %d", label, resp.StatusCode, expectStatus)
		}
		return cookies
	}

	// Upstream 500 -> fail closed 403.
	tsStatus.Store(http.StatusInternalServerError)
	tsBody.Store(`{}`)
	trySetup(http.StatusForbidden, "turnstile_500")

	// Wrong action -> fail closed 403.
	tsStatus.Store(http.StatusOK)
	tsBody.Store(`{"success":true,"action":"admin_login","hostname":"vazy.example.com"}`)
	trySetup(http.StatusForbidden, "turnstile_wrong_action")

	// Wrong hostname -> fail closed 403.
	tsBody.Store(`{"success":true,"action":"admin_setup","hostname":"attacker.evil"}`)
	trySetup(http.StatusForbidden, "turnstile_wrong_hostname")

	// Context timeout on TurnstileVerifier directly -> fail closed ErrTurnstileFailed.
	tsDelay.Store(int64(200 * time.Millisecond))
	tsBody.Store(`{"success":true,"action":"admin_setup","hostname":"vazy.example.com"}`)
	shortCtx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := verifier.Verify(shortCtx, "tok-timeout", auth.TurnstileActionSetup, "127.0.0.1"); !errors.Is(err, auth.ErrTurnstileFailed) {
		t.Fatalf("expected ErrTurnstileFailed on timeout, got %v", err)
	}
	tsDelay.Store(0)

	// Valid Turnstile succeeds and sends real RemoteAddr (127.0.0.1), NOT spoofed CF-Connecting-IP (198.51.100.77).
	setupCookies := trySetup(http.StatusCreated, "turnstile_valid_setup")
	if gotRemoteIP, _ := lastIP.Load().(string); gotRemoteIP == "198.51.100.77" {
		t.Fatalf("spoofed CF-Connecting-IP leaked to Siteverify remoteip when TrustCFHeaders=false")
	}

	// 4. Password change invalidates ALL prior sessions while keeping Vault secrets readable.
	if err := st2.vault.Seal(t.Context(), storage.PurposeAIAPIKey, "openai", 1, []byte("sk-live-secret-123")); err != nil {
		t.Fatalf("vault.Seal: %v", err)
	}

	tsBody.Store(`{"success":true,"action":"admin_login","hostname":"vazy.example.com"}`)
	loginPayload, _ := json.Marshal(map[string]string{
		"username":        "admin",
		"password":        "Strong-Password-2026!",
		"turnstile_token": "tok-login",
	})
	login := func(ua string) *http.Cookie {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, st2.ts.URL+"/api/v1/auth/login", bytes.NewReader(loginPayload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", ua)
		resp, err := st2.ts.Client().Do(req)
		if err != nil {
			t.Fatalf("login(%s): %v", ua, err)
		}
		cs := resp.Cookies()
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(cs) == 0 {
			t.Fatalf("login(%s) status=%d cookies=%d", ua, resp.StatusCode, len(cs))
		}
		return cs[0]
	}

	sessSetup := setupCookies[0]
	sessLoginA := login("BrowserA/1.0")
	sessLoginB := login("BrowserB/2.0")

	// Change password using sessLoginA.
	pwReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, st2.ts.URL+"/api/v1/auth/password",
		strings.NewReader(`{"current_password":"Strong-Password-2026!","new_password":"Rotated-Strong-Password-2026!"}`))
	pwReq.Header.Set("Content-Type", "application/json")
	pwReq.Header.Set("User-Agent", "BrowserA/1.0")
	pwReq.AddCookie(sessLoginA)
	pwResp, err := st2.ts.Client().Do(pwReq)
	if err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	newCookies := pwResp.Cookies()
	_ = pwResp.Body.Close()
	if pwResp.StatusCode != http.StatusOK || len(newCookies) == 0 {
		t.Fatalf("ChangePassword status=%d cookies=%d", pwResp.StatusCode, len(newCookies))
	}

	checkAuthed := func(c *http.Cookie, ua string, wantStatus int, label string) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, st2.ts.URL+"/api/v1/tasks", nil)
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		req.AddCookie(c)
		resp, err := st2.ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s request: %v", label, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != wantStatus {
			t.Fatalf("%s status = %d, want %d", label, resp.StatusCode, wantStatus)
		}
	}

	// All 3 prior session tokens MUST be rejected with 401.
	checkAuthed(sessSetup, "", http.StatusUnauthorized, "prior_setup_session")
	checkAuthed(sessLoginA, "BrowserA/1.0", http.StatusUnauthorized, "prior_login_A")
	checkAuthed(sessLoginB, "BrowserB/2.0", http.StatusUnauthorized, "prior_login_B")
	// New rotated session token MUST succeed.
	checkAuthed(newCookies[0], "BrowserA/1.0", http.StatusOK, "rotated_session")

	// Vault secret remains readable after password rotation.
	secretBytes, err := st2.vault.Open(t.Context(), storage.PurposeAIAPIKey, "openai")
	if err != nil || string(secretBytes) != "sk-live-secret-123" {
		t.Fatalf("vault.Open after password change = (%q, %v)", secretBytes, err)
	}
}
