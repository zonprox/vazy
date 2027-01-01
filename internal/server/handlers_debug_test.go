package server

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/logging"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
)

func setupDebugTestServer(t *testing.T, initialLevel slog.Level) (*storage.DB, *httptest.Server, *slog.Logger, *logging.DebugController) {
	t.Helper()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "debug.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 41)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{
		RequireSetupCode: false,
		SetupOutput:      io.Discard,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	policyEng, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, nil, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	appQ, err := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}

	debugCtrl := logging.NewDebugController(initialLevel)
	t.Cleanup(debugCtrl.Close)
	logger := logging.NewDynamicLogger(io.Discard, debugCtrl)
	wsHub := NewWSHub(logger)
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, nil, nil, nil, logger, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}

	srv, err := New(Dependencies{
		Config: config.Config{
			ListenAddr:     "127.0.0.1:8080",
			MasterKey:      masterKey,
			AllowedOrigins: []string{"http://127.0.0.1:8080"},
			Timezone:       "Asia/Ho_Chi_Minh",
		},
		DB:        db,
		Auth:      authSvc,
		PolicyEng: policyEng,
		Approvals: appQ,
		Tasks:     taskSvc,
		Agent:     agent,
		Registry:  reg,
		WSHub:     wsHub,
		Logger:    logger,
		DebugCtrl: debugCtrl,
		StaticFS: fstest.MapFS{
			"index.html": {Data: []byte(`<!doctype html><html><head><title>Vazy</title></head><body><div id="root"></div></body></html>`)},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		srv.Close()
	})
	return db, ts, logger, debugCtrl
}

func TestDebugSettingsAndLogsLifecycle(t *testing.T) {
	t.Parallel()

	db, ts, logger, _ := setupDebugTestServer(t, slog.LevelInfo)
	cookie := setupAuthedTestSession(t, ts.URL)

	// 1. Auth & CSRF enforcement
	unauthReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/settings/debug", nil)
	unauthResp, err := ts.Client().Do(unauthReq)
	if err != nil {
		t.Fatalf("unauth GET /settings/debug: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth GET /settings/debug status = %d, want 401", unauthResp.StatusCode)
	}

	unauthLogsReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/system/debug-logs", nil)
	unauthLogsResp, err := ts.Client().Do(unauthLogsReq)
	if err != nil {
		t.Fatalf("unauth GET /system/debug-logs: %v", err)
	}
	_ = unauthLogsResp.Body.Close()
	if unauthLogsResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth GET /system/debug-logs status = %d, want 401", unauthLogsResp.StatusCode)
	}

	csrfReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, ts.URL+"/api/v1/settings/debug", strings.NewReader(`{"enabled":true,"duration_minutes":15}`))
	csrfReq.AddCookie(cookie)
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfResp, err := ts.Client().Do(csrfReq)
	if err != nil {
		t.Fatalf("cross-site PUT /settings/debug: %v", err)
	}
	_ = csrfResp.Body.Close()
	if csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site PUT /settings/debug status = %d, want 403", csrfResp.StatusCode)
	}

	badOriginReq, _ := http.NewRequestWithContext(t.Context(), http.MethodDelete, ts.URL+"/api/v1/system/debug-logs", nil)
	badOriginReq.AddCookie(cookie)
	badOriginReq.Header.Set("Origin", "https://evil.example.com")
	badOriginResp, err := ts.Client().Do(badOriginReq)
	if err != nil {
		t.Fatalf("bad origin DELETE /system/debug-logs: %v", err)
	}
	_ = badOriginResp.Body.Close()
	if badOriginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad origin DELETE /system/debug-logs status = %d, want 403", badOriginResp.StatusCode)
	}

	badCTReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, ts.URL+"/api/v1/settings/debug", strings.NewReader(`{"enabled":true}`))
	badCTReq.AddCookie(cookie)
	badCTReq.Header.Set("Content-Type", "text/plain")
	badCTResp, err := ts.Client().Do(badCTReq)
	if err != nil {
		t.Fatalf("bad content-type PUT /settings/debug: %v", err)
	}
	_ = badCTResp.Body.Close()
	if badCTResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("bad content-type PUT /settings/debug status = %d, want 415", badCTResp.StatusCode)
	}

	// 2. Initial GET /api/v1/settings/debug
	getResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/settings/debug", cookie, "")
	defer func() { _ = getResp.Body.Close() }()
	if getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /settings/debug status = %d, want 200", getResp.StatusCode)
	}
	var initBody struct {
		Debug logging.DebugState `json:"debug"`
	}
	if err := json.UnmarshalRead(getResp.Body, &initBody); err != nil {
		t.Fatalf("decode initial debug state: %v", err)
	}
	if initBody.Debug.Enabled || initBody.Debug.EnvForced || initBody.Debug.BufferedCount != 0 {
		t.Fatalf("unexpected initial debug state: %+v", initBody.Debug)
	}

	// 3. Invalid duration -> 400
	badDurResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/debug", cookie, `{"enabled":true,"duration_minutes":45}`)
	defer func() { _ = badDurResp.Body.Close() }()
	if badDurResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid duration status = %d, want 400", badDurResp.StatusCode)
	}

	// Debug logs while disabled are empty & secret-free
	logger.Debug("ignored while disabled", "token", "secret-val")

	// 4. Enable Debug Mode for 15 minutes
	enableResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/debug", cookie, `{"enabled":true,"duration_minutes":15}`)
	defer func() { _ = enableResp.Body.Close() }()
	if enableResp.StatusCode != http.StatusOK {
		t.Fatalf("enable PUT /settings/debug status = %d, want 200", enableResp.StatusCode)
	}
	var enabledBody struct {
		Debug logging.DebugState `json:"debug"`
	}
	if err := json.UnmarshalRead(enableResp.Body, &enabledBody); err != nil {
		t.Fatalf("decode enabled debug state: %v", err)
	}
	if !enabledBody.Debug.Enabled || enabledBody.Debug.ExpiresAt <= 0 || enabledBody.Debug.RemainingSec <= 0 {
		t.Fatalf("expected active debug state with TTL, got %+v", enabledBody.Debug)
	}

	// Verify audit_logs entry for enable
	var enableAuditCount int
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'debug_mode_enabled'`).Scan(&enableAuditCount); err != nil {
		t.Fatalf("query audit_logs enable: %v", err)
	}
	if enableAuditCount != 1 {
		t.Fatalf("debug_mode_enabled audit count = %d, want 1", enableAuditCount)
	}

	// Emit a debug log with sensitive attributes and verify ring capture redacts them
	logger.Debug("debug trace sample", "account_id", "acct-1", "token", "top-secret-token")

	logsResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/system/debug-logs?limit=50", cookie, "")
	defer func() { _ = logsResp.Body.Close() }()
	if logsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /system/debug-logs status = %d, want 200", logsResp.StatusCode)
	}
	var logsBody struct {
		Enabled bool                    `json:"enabled"`
		Entries []logging.DebugLogEntry `json:"entries"`
	}
	rawLogs, err := io.ReadAll(logsResp.Body)
	if err != nil {
		t.Fatalf("read debug-logs body: %v", err)
	}
	if bytes.Contains(rawLogs, []byte("top-secret-token")) {
		t.Fatalf("debug logs leaked unredacted secret: %s", string(rawLogs))
	}
	if err := json.Unmarshal(rawLogs, &logsBody); err != nil {
		t.Fatalf("decode debug logs: %v", err)
	}
	if !logsBody.Enabled || len(logsBody.Entries) == 0 {
		t.Fatalf("expected enabled=true and non-empty entries, got %+v", logsBody)
	}
	foundTrace := false
	for _, e := range logsBody.Entries {
		if e.Message == "debug trace sample" {
			foundTrace = true
			if e.Attrs["token"] != "[REDACTED]" {
				t.Fatalf("expected token attr redacted, got %v", e.Attrs["token"])
			}
		}
	}
	if !foundTrace {
		t.Fatalf("expected 'debug trace sample' entry in %+v", logsBody.Entries)
	}

	// 5. Clear debug logs -> 204 and empty snapshot
	clearResp := doAuthedJSON(t, http.MethodDelete, ts.URL+"/api/v1/system/debug-logs", cookie, "")
	_ = clearResp.Body.Close()
	if clearResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /system/debug-logs status = %d, want 204", clearResp.StatusCode)
	}

	afterClearResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/system/debug-logs", cookie, "")
	defer func() { _ = afterClearResp.Body.Close() }()
	var afterClearBody struct {
		Enabled bool                    `json:"enabled"`
		Entries []logging.DebugLogEntry `json:"entries"`
	}
	if err := json.UnmarshalRead(afterClearResp.Body, &afterClearBody); err != nil {
		t.Fatalf("decode after-clear debug logs: %v", err)
	}
	if !afterClearBody.Enabled || len(afterClearBody.Entries) != 0 {
		t.Fatalf("expected enabled=true and 0 entries after clear, got %+v", afterClearBody)
	}

	// 6. Disable Debug Mode -> 200 and audit log
	disableResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/debug", cookie, `{"enabled":false}`)
	defer func() { _ = disableResp.Body.Close() }()
	if disableResp.StatusCode != http.StatusOK {
		t.Fatalf("disable PUT /settings/debug status = %d, want 200", disableResp.StatusCode)
	}
	var disabledBody struct {
		Debug logging.DebugState `json:"debug"`
	}
	if err := json.UnmarshalRead(disableResp.Body, &disabledBody); err != nil {
		t.Fatalf("decode disabled debug state: %v", err)
	}
	if disabledBody.Debug.Enabled || disabledBody.Debug.ExpiresAt != 0 {
		t.Fatalf("expected disabled debug state, got %+v", disabledBody.Debug)
	}

	var disableAuditCount int
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'debug_mode_disabled'`).Scan(&disableAuditCount); err != nil {
		t.Fatalf("query audit_logs disable: %v", err)
	}
	if disableAuditCount != 1 {
		t.Fatalf("debug_mode_disabled audit count = %d, want 1", disableAuditCount)
	}
}

func TestDebugSettingsNilControllerFallback(t *testing.T) {
	t.Parallel()

	// setupTestServer leaves Dependencies.DebugCtrl nil; verify debug endpoints still work safely.
	_, ts := setupTestServer(t, nil)
	cookie := setupAuthedTestSession(t, ts.URL)

	getResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/settings/debug", cookie, "")
	defer func() { _ = getResp.Body.Close() }()
	if getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /settings/debug with nil DebugCtrl status = %d, want 200", getResp.StatusCode)
	}

	putResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/debug", cookie, `{"enabled":true,"duration_minutes":30}`)
	defer func() { _ = putResp.Body.Close() }()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /settings/debug with nil DebugCtrl status = %d, want 200", putResp.StatusCode)
	}
	var state struct {
		Debug logging.DebugState `json:"debug"`
	}
	if err := json.UnmarshalRead(putResp.Body, &state); err != nil {
		t.Fatalf("decode debug state: %v", err)
	}
	if !state.Debug.Enabled {
		t.Fatalf("expected debug enabled after PUT, got %+v", state.Debug)
	}
}

func TestDebugSettingsEnvForcedPreservesRuntimeStream(t *testing.T) {
	t.Parallel()

	_, ts, _, debugCtrl := setupDebugTestServer(t, slog.LevelDebug)
	if !debugCtrl.IsActive() {
		t.Fatal("expected env-forced debug controller active")
	}
	cookie := setupAuthedTestSession(t, ts.URL)

	// Disabling when envForced=true leaves Enabled=true and EnvForced=true
	resp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/debug", cookie, `{"enabled":false}`)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /settings/debug status = %d, want 200", resp.StatusCode)
	}
	var state struct {
		Debug logging.DebugState `json:"debug"`
	}
	if err := json.UnmarshalRead(resp.Body, &state); err != nil {
		t.Fatalf("decode debug state: %v", err)
	}
	if !state.Debug.Enabled || !state.Debug.EnvForced {
		t.Fatalf("expected envForced debug to stay enabled, got %+v", state.Debug)
	}

	// Verify /api/v1/system/status preserves RuntimeStream contract
	statusResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/system/status", cookie, "")
	defer func() { _ = statusResp.Body.Close() }()
	if statusResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /system/status = %d, want 200", statusResp.StatusCode)
	}
	var sysStatus SystemStatusDTO
	if err := json.UnmarshalRead(statusResp.Body, &sysStatus); err != nil {
		t.Fatalf("decode system status: %v", err)
	}
	if sysStatus.Logs.RuntimeStream.Status != probeUnavailable || sysStatus.Logs.RuntimeStream.Reason != "streamed_to_process_stderr" {
		t.Fatalf("unexpected runtime_stream: %+v", sysStatus.Logs.RuntimeStream)
	}
}

func TestMediaProxyDecisionDebugLogAttrs(t *testing.T) {
	t.Parallel()

	db, ts, logger, debugCtrl := setupDebugTestServer(t, slog.LevelDebug)
	cookie := setupAuthedTestSession(t, ts.URL)

	// Verify logMediaProxyDecision directly via a minimal Server using the dynamic logger
	srv := &Server{logger: logger}
	srv.logMediaProxyDecision(t.Context(), true, false, false, true, "image/jpeg", http.StatusOK, "https://cdn.zadn.vn/media/photo.jpg?token=secret")

	entries := debugCtrl.Snapshot(10)
	var decision *logging.DebugLogEntry
	for i := range entries {
		if entries[i].Message == "media proxy decision" {
			decision = &entries[i]
			break
		}
	}
	if decision == nil {
		t.Fatalf("expected 'media proxy decision' entry in debug ring, got %+v", entries)
	}
	for _, required := range []string{"cache_hit", "archive_hit", "accept_jxl", "jxl_rewritten", "detected_mime", "status_code", "target_host", "target_ext"} {
		if _, ok := decision.Attrs[required]; !ok {
			t.Fatalf("missing required debug attr %q in %+v", required, decision.Attrs)
		}
	}
	for k, v := range decision.Attrs {
		low := strings.ToLower(k)
		if strings.HasPrefix(low, "proxy_") || strings.Contains(low, "key") {
			t.Fatalf("forbidden attr name %q in media proxy decision: %+v", k, decision.Attrs)
		}
		if v == "[REDACTED]" {
			t.Fatalf("unexpected redacted attr %q in media proxy decision: %+v", k, decision.Attrs)
		}
	}
	if decision.Attrs["target_host"] != "cdn.zadn.vn" || decision.Attrs["target_ext"] != ".jpg" {
		t.Fatalf("unexpected target_host/ext: %+v", decision.Attrs)
	}
	_ = db
	_ = cookie
}
