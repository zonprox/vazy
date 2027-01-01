package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"github.com/coder/websocket"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
)

func setupTestServer(t *testing.T, staticFS fstest.MapFS) (*storage.DB, *httptest.Server) {
	return setupTestServerWithCF(t, staticFS, false)
}

func setupTestServerWithCF(t *testing.T, staticFS fstest.MapFS, trustCFHeaders bool) (*storage.DB, *httptest.Server) {
	return setupTestServerCustom(t, staticFS, trustCFHeaders, false, nil)
}

func setupTestServerCustom(t *testing.T, staticFS fstest.MapFS, trustCFHeaders, allowMicRecording bool, zaloMgr zalo.AccountManager) (*storage.DB, *httptest.Server) {
	t.Helper()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 10)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	authSvc, err := auth.NewService(t.Context(), db, auth.Options{
		RequireSetupCode: false,
		SetupOutput:      io.Discard,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, nil, nil)
	appQ, _ := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	wsHub := NewWSHub(slog.New(slog.DiscardHandler))
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, nil, nil, nil, nil, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}

	if staticFS == nil {
		staticFS = fstest.MapFS{
			"index.html": {Data: []byte(`<!doctype html><html><head><title>Vazy</title></head><body><div id="root"></div></body></html>`)},
		}
	}

	cfg := config.Config{
		ListenAddr:        "127.0.0.1:8080",
		MasterKey:         masterKey,
		TrustCFHeaders:    trustCFHeaders,
		AllowMicRecording: allowMicRecording,
		AllowedOrigins:    []string{"https://vazy.example.com", "http://127.0.0.1:8080"},
		Timezone:          "Asia/Ho_Chi_Minh",
	}

	srv, err := New(Dependencies{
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
	return db, ts
}

func TestAtomicSetupRaceAndPermanentClosure(t *testing.T) {
	t.Parallel()

	_, ts := setupTestServer(t, nil)

	const workers = 10
	var created atomic.Int64
	var rejected atomic.Int64
	var wg sync.WaitGroup

	payload := `{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`

	for range workers {
		wg.Go(func() {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin", strings.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Errorf("setup request failed: %v", err)
				return
			}
			_ = resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusCreated:
				created.Add(1)
			case http.StatusConflict, http.StatusForbidden:
				rejected.Add(1)
			default:
				t.Errorf("unexpected setup status %d", resp.StatusCode)
			}
		})
	}
	wg.Wait()

	if created.Load() != 1 || rejected.Load() != workers-1 {
		t.Fatalf("created=%d rejected=%d, want 1 and %d", created.Load(), rejected.Load(), workers-1)
	}

	// Subsequent request after initialization MUST permanently fail closed with 403 Forbidden.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("post-init setup check: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 after initialization, got %d", resp.StatusCode)
	}
}

func TestFetchMetadataOriginContentTypeAndCSWSH(t *testing.T) {
	t.Parallel()

	_, ts := setupTestServer(t, nil)

	// 1. Cross-site Sec-Fetch-Site rejected with 403.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/auth/login", strings.NewReader(`{"username":"a","password":"b"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("cross-site request: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on Sec-Fetch-Site: cross-site, got %d", resp.StatusCode)
	}

	// 2. Wrong Origin or malformed Origin (userinfo/path/fallback when AllowedOrigins is non-empty) rejected with 403.
	for _, badOrigin := range []string{
		"https://evil.attacker",
		"https://user:pass@vazy.example.com",
		"https://vazy.example.com/extra",
		"https://vazy.example.com?q=1",
		"http://" + strings.TrimPrefix(ts.URL, "http://"), // not in explicit AllowedOrigins
	} {
		req2, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/auth/login", strings.NewReader(`{"username":"a","password":"b"}`))
		req2.Header.Set("Content-Type", "application/json")
		req2.Header.Set("Origin", badOrigin)
		resp2, err := ts.Client().Do(req2)
		if err != nil {
			t.Fatalf("bad origin request %q: %v", badOrigin, err)
		}
		_ = resp2.Body.Close()
		if resp2.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 on bad Origin %q, got %d", badOrigin, resp2.StatusCode)
		}
	}

	// 3. Non-JSON Content-Type rejected with 415.
	req3, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/auth/login", strings.NewReader(`username=a`))
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp3, err := ts.Client().Do(req3)
	if err != nil {
		t.Fatalf("wrong content-type request: %v", err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 on form-urlencoded, got %d", resp3.StatusCode)
	}

	// 4. Setup admin to obtain valid session cookie for CSWSH & CRUD checks.
	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin", strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cookies := setupResp.Cookies()
	_ = setupResp.Body.Close()
	if setupResp.StatusCode != http.StatusCreated || len(cookies) == 0 {
		t.Fatalf("setup failed: status=%d cookies=%d", setupResp.StatusCode, len(cookies))
	}

	// 5. CSWSH: wrong Origin on /api/v1/events MUST be rejected with 403 BEFORE websocket.Accept.
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/events"
	evilHdr := http.Header{
		"Origin": {"https://evil.attacker"},
		"Cookie": {cookies[0].Name + "=" + cookies[0].Value},
	}
	_, wsResp, wsErr := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: evilHdr})
	if wsResp != nil && wsResp.Body != nil {
		_ = wsResp.Body.Close()
	}
	if wsErr == nil {
		t.Fatal("expected CSWSH wrong-origin WebSocket dial to fail")
	}
	if wsResp == nil || wsResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on wrong-origin WS, got resp=%v err=%v", wsResp, wsErr)
	}

	// 6. Valid Origin + valid session cookie succeeds on /api/v1/events.
	goodHdr := http.Header{
		"Origin": {"https://vazy.example.com"},
		"Cookie": {cookies[0].Name + "=" + cookies[0].Value},
	}
	conn, wsOpenResp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: goodHdr})
	if wsOpenResp != nil && wsOpenResp.Body != nil {
		_ = wsOpenResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("expected valid WS dial to succeed, got %v", err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "bye")
}

func TestCSPHeadersAndPrecompressedMIMEResolution(t *testing.T) {
	t.Parallel()

	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write([]byte(`console.log("vazy");`))
	_ = gzw.Close()

	staticFS := fstest.MapFS{
		"index.html":            {Data: []byte(`<!doctype html><html><head><script type="module" src="/assets/app.js"></script></head><body></body></html>`)},
		"assets/app.js":         {Data: []byte(`console.log("vazy");`)},
		"assets/app.js.gz":      {Data: gzBuf.Bytes()},
		"assets/app.css.br":     {Data: []byte("brotli-css-bytes")},
		"assets/app.css":        {Data: []byte("body{color:#000}")},
		"assets/missing-map.js": nil,
	}
	delete(staticFS, "assets/missing-map.js")

	_, ts := setupTestServer(t, staticFS)

	// 1. Verify CSP & security headers on HTML shell.
	reqHTML, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/inbox", nil)
	reqHTML.Header.Set("CF-Visitor", `{"scheme":"https"}`)
	resp, err := ts.Client().Do(reqHTML)
	if err != nil {
		t.Fatalf("GET /inbox: %v", err)
	}
	_ = resp.Body.Close()

	csp := resp.Header.Get("Content-Security-Policy")
	if strings.Contains(csp, "'unsafe-inline'") {
		t.Fatalf("CSP must NEVER contain 'unsafe-inline': %s", csp)
	}
	for _, required := range []string{
		"require-trusted-types-for 'script'",
		"trusted-types vazy-turnstile",
		"form-action 'self'",
		"https://challenges.cloudflare.com",
		"img-src 'self' data: blob:",
		"media-src 'self' blob:",
		"wss://vazy.example.com",
		"ws://127.0.0.1:8080",
	} {
		if !strings.Contains(csp, required) {
			t.Fatalf("CSP missing %q: %s", required, csp)
		}
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("unexpected headers: XFO=%q CC=%q", resp.Header.Get("X-Frame-Options"), resp.Header.Get("Cache-Control"))
	}
	if pp := resp.Header.Get("Permissions-Policy"); pp != "camera=(), geolocation=(), microphone=()" {
		t.Fatalf("default Permissions-Policy = %q, want microphone=()", pp)
	}
	// Spoofed CF-Visitor must NOT enable HSTS when TrustCFHeaders is false.
	if hsts := resp.Header.Get("Strict-Transport-Security"); hsts != "" {
		t.Fatalf("unexpected HSTS when TrustCFHeaders=false: %q", hsts)
	}

	// Verify /api/v1/auth/status reports allow_mic_recording=false by default and true when enabled.
	authReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/auth/status", nil)
	authResp, err := ts.Client().Do(authReq)
	if err != nil {
		t.Fatalf("GET /api/v1/auth/status: %v", err)
	}
	authBody, _ := io.ReadAll(authResp.Body)
	_ = authResp.Body.Close()
	if !strings.Contains(string(authBody), `"allow_mic_recording":false`) {
		t.Fatalf("expected allow_mic_recording:false, got %s", authBody)
	}

	_, tsMic := setupTestServerCustom(t, staticFS, false, true, nil)
	reqMicHTML, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, tsMic.URL+"/inbox", nil)
	respMicHTML, err := tsMic.Client().Do(reqMicHTML)
	if err != nil {
		t.Fatalf("GET /inbox mic: %v", err)
	}
	_ = respMicHTML.Body.Close()
	if pp := respMicHTML.Header.Get("Permissions-Policy"); pp != "camera=(), geolocation=(), microphone=(self)" {
		t.Fatalf("AllowMicRecording Permissions-Policy = %q, want microphone=(self)", pp)
	}
	micAuthReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, tsMic.URL+"/api/v1/auth/status", nil)
	micAuthResp, err := tsMic.Client().Do(micAuthReq)
	if err != nil {
		t.Fatalf("GET /api/v1/auth/status mic: %v", err)
	}
	micAuthBody, _ := io.ReadAll(micAuthResp.Body)
	_ = micAuthResp.Body.Close()
	if !strings.Contains(string(micAuthBody), `"allow_mic_recording":true`) {
		t.Fatalf("expected allow_mic_recording:true, got %s", micAuthBody)
	}

	// Trusted Cloudflare HTTPS requests MUST receive Strict-Transport-Security via CF-Visitor.
	_, tsCF := setupTestServerWithCF(t, staticFS, true)
	reqCF, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, tsCF.URL+"/inbox", nil)
	reqCF.Header.Set("CF-Visitor", `{"scheme":"https"}`)
	respCF, err := tsCF.Client().Do(reqCF)
	if err != nil {
		t.Fatalf("GET /inbox with CF-Visitor: %v", err)
	}
	_ = respCF.Body.Close()
	if hsts := respCF.Header.Get("Strict-Transport-Security"); !strings.Contains(hsts, "max-age=31536000") {
		t.Fatalf("expected HSTS on trusted CF HTTPS request, got %q", hsts)
	}

	// 2. Verify .gz JS serves application/javascript BEFORE .gz selection + immutable cache.
	reqJS, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/assets/app.js", nil)
	reqJS.Header.Set("Accept-Encoding", "gzip")
	respJS, err := ts.Client().Do(reqJS)
	if err != nil {
		t.Fatalf("GET /assets/app.js: %v", err)
	}
	_ = respJS.Body.Close()
	if !strings.Contains(respJS.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("Content-Type = %q, want javascript", respJS.Header.Get("Content-Type"))
	}
	if respJS.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", respJS.Header.Get("Content-Encoding"))
	}
	if respJS.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q, want immutable", respJS.Header.Get("Cache-Control"))
	}

	// 3. Verify .br CSS serves text/css BEFORE .br selection.
	reqCSS, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/assets/app.css", nil)
	reqCSS.Header.Set("Accept-Encoding", "br, gzip")
	respCSS, err := ts.Client().Do(reqCSS)
	if err != nil {
		t.Fatalf("GET /assets/app.css: %v", err)
	}
	_ = respCSS.Body.Close()
	if !strings.Contains(respCSS.Header.Get("Content-Type"), "text/css") || respCSS.Header.Get("Content-Encoding") != "br" {
		t.Fatalf("CSS MIME/encoding mismatch: CT=%q CE=%q", respCSS.Header.Get("Content-Type"), respCSS.Header.Get("Content-Encoding"))
	}
}

func TestCRUDSmokeFlow(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)

	// Setup admin
	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin", strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	// Seed an account directly for scope/task/KB CRUD checks.
	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Work', 'imei-1', 'ua-1', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	doJSON := func(method, path, body string) (int, []byte) {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, _ := http.NewRequestWithContext(t.Context(), method, ts.URL+path, r)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	// Owner Messenger UI MUST remain accessible on ignore/unchecked threads.
	st, _ := doJSON(http.MethodGet, "/api/v1/inbox/threads/"+acctID+"/thread-unchecked/messages", "")
	if st != http.StatusOK {
		t.Fatalf("GET unchecked thread messages status=%d, want 200 (Messenger UI separation)", st)
	}

	// Scope PUT (opt-in) + GET + allowed inbox read
	st, _ = doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/thread-9", `{"mode":"copilot","relation_role":"client","allow_status_query":true}`)
	if st != http.StatusOK {
		t.Fatalf("PUT scope status=%d", st)
	}
	st, body := doJSON(http.MethodGet, "/api/v1/scopes?account_id="+acctID, "")
	if st != http.StatusOK || !strings.Contains(string(body), "thread-9") {
		t.Fatalf("GET scopes status=%d body=%s", st, string(body))
	}
	st, _ = doJSON(http.MethodGet, "/api/v1/inbox/threads/"+acctID+"/thread-9/messages", "")
	if st != http.StatusOK {
		t.Fatalf("GET opted-in thread messages status=%d, want 200", st)
	}
	// Pause AI (30m) then resume AI (0m) on thread-9 and verify inbox thread reflects both states.
	st, body = doJSON(http.MethodPost, "/api/v1/scopes/"+acctID+"/thread-9/takeover", `{"duration_minutes":30}`)
	if st != http.StatusOK {
		t.Fatalf("POST takeover pause status=%d body=%s", st, string(body))
	}
	var takeoverResp struct {
		TakeoverUntil int64 `json:"takeover_until"`
	}
	if err := json.Unmarshal(body, &takeoverResp); err != nil || takeoverResp.TakeoverUntil <= time.Now().Unix() {
		t.Fatalf("pause takeover_until = %d (err=%v), want future timestamp", takeoverResp.TakeoverUntil, err)
	}
	st, body = doJSON(http.MethodPost, "/api/v1/scopes/"+acctID+"/thread-9/takeover", `{"duration_minutes":0}`)
	if st != http.StatusOK {
		t.Fatalf("POST takeover resume status=%d body=%s", st, string(body))
	}
	if err := json.Unmarshal(body, &takeoverResp); err != nil || takeoverResp.TakeoverUntil != 0 {
		t.Fatalf("resume takeover_until = %d (err=%v), want 0", takeoverResp.TakeoverUntil, err)
	}
	st, body = doJSON(http.MethodGet, "/api/v1/inbox/threads?account_id="+acctID, "")
	if st != http.StatusOK || !strings.Contains(string(body), `"takeover_until":0`) {
		t.Fatalf("GET inbox threads after resume status=%d body=%s", st, string(body))
	}
	st, _ = doJSON(http.MethodPost, "/api/v1/scopes/"+acctID+"/thread-9/takeover", `{"duration_minutes":-1}`)
	if st != http.StatusBadRequest {
		t.Fatalf("POST takeover negative duration status=%d, want 400", st)
	}
	// Switching thread-9 back to ignore MUST NOT block owner's Messenger UI.
	st, _ = doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/thread-9", `{"mode":"ignore"}`)
	if st != http.StatusOK {
		t.Fatalf("PUT ignore scope status=%d", st)
	}
	st, _ = doJSON(http.MethodGet, "/api/v1/inbox/threads/"+acctID+"/thread-9/messages", "")
	if st != http.StatusOK {
		t.Fatalf("GET re-ignored thread messages status=%d, want 200", st)
	}

	// Task POST + PATCH + GET
	st, body = doJSON(http.MethodPost, "/api/v1/tasks", `{"account_id":"`+acctID+`","title":"Smoke Task","priority":"high"}`)
	if st != http.StatusCreated {
		t.Fatalf("POST task status=%d body=%s", st, string(body))
	}
	var taskWrap struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	_ = json.Unmarshal(body, &taskWrap)
	st, _ = doJSON(http.MethodPatch, "/api/v1/tasks/"+taskWrap.Task.ID, `{"status":"in_progress","progress_pct":50}`)
	if st != http.StatusOK {
		t.Fatalf("PATCH task status=%d", st)
	}

	// KB POST + GET + DELETE
	st, body = doJSON(http.MethodPost, "/api/v1/kb/documents", `{"title":"FAQ","content_text":"Pricing starts at 1M","source_type":"note"}`)
	if st != http.StatusCreated {
		t.Fatalf("POST kb status=%d body=%s", st, string(body))
	}
	var kbWrap struct {
		Document struct {
			ID string `json:"id"`
		} `json:"document"`
	}
	_ = json.Unmarshal(body, &kbWrap)
	st, _ = doJSON(http.MethodDelete, "/api/v1/kb/documents/"+kbWrap.Document.ID, "")
	if st != http.StatusNoContent {
		t.Fatalf("DELETE kb status=%d", st)
	}

	// AI Settings GET + POST custom OpenAI-compatible + PUT + DELETE
	st, _ = doJSON(http.MethodGet, "/api/v1/settings/ai", "")
	if st != http.StatusOK {
		t.Fatalf("GET ai settings status=%d", st)
	}
	st, body = doJSON(http.MethodPost, "/api/v1/settings/ai", `{"display_name":"OpenRouter","base_url":"https://openrouter.ai/api/v1","triage_model":"openai/gpt-5-mini","reasoner_model":"openai/gpt-5","api_key":"sk-or-test","enabled":true,"is_default":true}`)
	if st != http.StatusCreated {
		t.Fatalf("POST custom ai provider status=%d body=%s", st, string(body))
	}
	var providerWrap struct {
		Provider struct {
			ID           string `json:"id"`
			ProviderType string `json:"provider_type"`
			IsBuiltin    bool   `json:"is_builtin"`
			HasAPIKey    bool   `json:"has_api_key"`
		} `json:"provider"`
	}
	if err := json.Unmarshal(body, &providerWrap); err != nil {
		t.Fatalf("decode provider: %v", err)
	}
	if providerWrap.Provider.ProviderType != "openai_compatible" || providerWrap.Provider.IsBuiltin || !providerWrap.Provider.HasAPIKey {
		t.Fatalf("unexpected custom provider response: %+v", providerWrap.Provider)
	}
	st, body = doJSON(http.MethodPut, "/api/v1/settings/ai/"+providerWrap.Provider.ID, `{"display_name":"OpenRouter Prod","base_url":"https://openrouter.ai/api/v1","triage_model":"openai/gpt-5-mini","reasoner_model":"openai/gpt-5","clear_api_key":true,"enabled":false,"is_default":false}`)
	if st != http.StatusOK || !strings.Contains(string(body), `"OpenRouter Prod"`) || !strings.Contains(string(body), `"has_api_key":false`) {
		t.Fatalf("PUT custom ai provider status=%d body=%s", st, string(body))
	}
	st, _ = doJSON(http.MethodDelete, "/api/v1/settings/ai/gemini", "")
	if st != http.StatusBadRequest {
		t.Fatalf("DELETE built-in ai provider status=%d, want 400", st)
	}
	st, _ = doJSON(http.MethodDelete, "/api/v1/settings/ai/"+providerWrap.Provider.ID, "")
	if st != http.StatusNoContent {
		t.Fatalf("DELETE custom ai provider status=%d, want 204", st)
	}

	// Zalo account logout endpoint returns 503 when ZaloMgr is not attached
	st, _ = doJSON(http.MethodPost, "/api/v1/zalo/accounts/nonexistent-id/logout", `{}`)
	if st != http.StatusServiceUnavailable {
		t.Fatalf("POST logout without zaloMgr status=%d, want 503", st)
	}
}

func TestServerZaloAccountUpdateAndLogoutRoutes(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "server_zalo.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 21)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{RequireSetupCode: false, SetupOutput: io.Discard})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	zaloMgr, err := zalo.NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("zalo.NewManager: %v", err)
	}
	if err := zaloMgr.Start(t.Context()); err != nil {
		t.Fatalf("zaloMgr.Start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = zaloMgr.Stop(stopCtx)
	})

	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, zaloMgr, nil)
	appQ, _ := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	wsHub := NewWSHub(slog.New(slog.DiscardHandler))
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, zaloMgr, nil, nil, nil, ai.AgentConfig{EventSink: wsHub.Broadcast})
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
		ZaloMgr:   zaloMgr,
		PolicyEng: policyEng,
		Approvals: appQ,
		Tasks:     taskSvc,
		Agent:     agent,
		Registry:  reg,
		WSHub:     wsHub,
		StaticFS: fstest.MapFS{
			"index.html": {Data: []byte(`<!doctype html><html><body></body></html>`)},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin", strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	doJSON := func(method, path, body string) int {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, _ := http.NewRequestWithContext(t.Context(), method, ts.URL+path, r)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.ReadAll(resp.Body)
		return resp.StatusCode
	}

	// Unknown account returns 404 on PATCH and POST /logout.
	if st := doJSON(http.MethodPatch, "/api/v1/zalo/accounts/unknown-acc", `{"label":"New"}`); st != http.StatusNotFound {
		t.Fatalf("PATCH unknown account status=%d, want 404", st)
	}
	if st := doJSON(http.MethodPost, "/api/v1/zalo/accounts/unknown-acc/logout", `{}`); st != http.StatusNotFound {
		t.Fatalf("POST logout unknown account status=%d, want 404", st)
	}
}

type stubDomainZaloMgr struct {
	zalo.AccountManager
	mu           sync.Mutex
	hiddenPin    string
	oldPin       string
	sentMessages []zalo.SendMessageRequest
	sentVideos   []zalo.SendVideoRequest
	deletedProd  string
	deletedCat   string
	uploadGate   chan struct{}
	uploadStart  chan struct{}
}

func (m *stubDomainZaloMgr) SendText(_ context.Context, _ string, _ zalo.SendTextRequest) (string, error) {
	return "zmsg-" + uuid.NewV7().String(), nil
}

func (m *stubDomainZaloMgr) SendMessage(_ context.Context, _ string, req zalo.SendMessageRequest) (zalo.SendMessageResult, error) {
	m.mu.Lock()
	m.sentMessages = append(m.sentMessages, req)
	m.mu.Unlock()
	return zalo.SendMessageResult{MsgID: "zmsg-" + uuid.NewV7().String()}, nil
}

func (m *stubDomainZaloMgr) SendVideo(_ context.Context, _ string, req zalo.SendVideoRequest) (string, error) {
	m.mu.Lock()
	m.sentVideos = append(m.sentVideos, req)
	m.mu.Unlock()
	return "zmsg-" + uuid.NewV7().String(), nil
}

func (m *stubDomainZaloMgr) DeleteProductCatalog(_ context.Context, _, productID, catalogID string) error {
	m.mu.Lock()
	m.deletedProd = productID
	m.deletedCat = catalogID
	m.mu.Unlock()
	return nil
}

func (m *stubDomainZaloMgr) UploadAttachment(_ context.Context, _ string, _ string, _ string, fileName string, data []byte) (zalo.AttachmentResult, error) {
	if m.uploadStart != nil {
		m.uploadStart <- struct{}{}
	}
	if m.uploadGate != nil {
		<-m.uploadGate
	}
	return zalo.AttachmentResult{
		FileID:   "file-up-1",
		FileURL:  "https://cdn.zadn.vn/uploads/" + fileName,
		FileName: fileName,
		FileSize: int64(len(data)),
		Width:    16,
		Height:   16,
	}, nil
}

func (m *stubDomainZaloMgr) ChangeAccountAvatar(_ context.Context, _ string, _ []byte) error {
	return nil
}

func (m *stubDomainZaloMgr) FetchAccountInfo(_ context.Context, _ string) (zalo.AccountProfile, error) {
	return zalo.AccountProfile{
		UID:         "self-1",
		DisplayName: "Owner",
		AvatarURL:   "https://cdn.zadn.vn/avatar.png",
	}, nil
}

func (m *stubDomainZaloMgr) UpdateHiddenConversPin(_ context.Context, _ string, oldPin, newPin string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.oldPin = oldPin
	m.hiddenPin = newPin
	return nil
}

func (m *stubDomainZaloMgr) ResetHiddenConversPin(_ context.Context, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hiddenPin = ""
	return nil
}

func TestUploadGatewayImageValidationAndHiddenPINZeroPersistence(t *testing.T) {
	t.Parallel()

	mockMgr := &stubDomainZaloMgr{}
	db, ts := setupTestServerCustom(t, nil, false, false, mockMgr)

	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Work', 'imei-up', 'ua-up', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	uploadMultipart := func(path, field, fileName string, payload []byte) (int, []byte) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		part, err := mw.CreateFormFile(field, fileName)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		_, _ = part.Write(payload)
		_ = mw.Close()

		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+path, &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	var validPNG bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&validPNG, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}

	// 1. Upload Gateway accepts valid PNG and returns signed file_url.
	st, body := uploadMultipart("/api/v1/zalo/accounts/"+acctID+"/threads/t-up/upload", "file", "photo.png", validPNG.Bytes())
	if st != http.StatusCreated || !strings.Contains(string(body), "/media/proxy?token=") {
		t.Fatalf("valid upload failed: status=%d body=%s", st, string(body))
	}

	// 2. Upload Gateway rejects disguised HTML / disallowed MIME with 415.
	st, _ = uploadMultipart("/api/v1/zalo/accounts/"+acctID+"/threads/t-up/upload", "file", "evil.png", []byte("<html><script>alert(1)</script></html>"))
	if st != http.StatusUnsupportedMediaType {
		t.Fatalf("HTML upload status=%d, want 415", st)
	}

	// 3. Avatar upload rejects SVG payload disguised as .png (400 invalid_image), accepts real decoded PNG (200).
	st, _ = uploadMultipart("/api/v1/zalo/accounts/"+acctID+"/profile/avatar", "file", "avatar.png", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	if st != http.StatusBadRequest {
		t.Fatalf("SVG avatar upload status=%d, want 400", st)
	}
	st, body = uploadMultipart("/api/v1/zalo/accounts/"+acctID+"/profile/avatar", "file", "avatar.png", validPNG.Bytes())
	if st != http.StatusOK || !strings.Contains(string(body), "/media/proxy?token=") {
		t.Fatalf("valid avatar upload failed: status=%d body=%s", st, string(body))
	}

	// 4. Hidden Chat PIN MUST pass strictly in-memory and NEVER be stored in SQLite/Vault/audit logs.
	const secretPIN = "948271"
	pinReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPut,
		ts.URL+"/api/v1/zalo/accounts/"+acctID+"/hidden/pin",
		strings.NewReader(`{"old_pin":"1111","pin":"`+secretPIN+`"}`))
	pinReq.Header.Set("Content-Type", "application/json")
	pinReq.AddCookie(cookie)
	pinResp, err := ts.Client().Do(pinReq)
	if err != nil {
		t.Fatalf("PUT hidden/pin: %v", err)
	}
	_ = pinResp.Body.Close()
	if pinResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT hidden/pin status=%d, want 200", pinResp.StatusCode)
	}

	mockMgr.mu.Lock()
	gotPin := mockMgr.hiddenPin
	mockMgr.mu.Unlock()
	if gotPin != secretPIN {
		t.Fatalf("expected PIN %q forwarded to manager, got %q", secretPIN, gotPin)
	}

	for _, tableCheck := range []struct {
		query string
	}{
		{"SELECT COUNT(*) FROM zalo_account_state WHERE zalo_settings_json LIKE ?"},
		{"SELECT COUNT(*) FROM audit_logs WHERE summary LIKE ? OR event_type LIKE ?"},
		{"SELECT COUNT(*) FROM vault_secrets WHERE key_id LIKE ?"},
	} {
		var cnt int
		var qErr error
		if strings.Count(tableCheck.query, "?") == 2 {
			qErr = db.SQL().QueryRowContext(t.Context(), tableCheck.query, "%"+secretPIN+"%", "%"+secretPIN+"%").Scan(&cnt)
		} else {
			qErr = db.SQL().QueryRowContext(t.Context(), tableCheck.query, "%"+secretPIN+"%").Scan(&cnt)
		}
		if qErr != nil {
			t.Fatalf("query PIN leak check %q: %v", tableCheck.query, qErr)
		}
		if cnt != 0 {
			t.Fatalf("Hidden Chat PIN leaked into DB for query %q: count=%d", tableCheck.query, cnt)
		}
	}

	// 5. Verify Messenger POST /messages works on ignore threads with 0 FTS entries,
	//    while opted-in copilot threads index into message_fts.
	doJSON := func(method, path, payload string) int {
		var r io.Reader
		if payload != "" {
			r = strings.NewReader(payload)
		}
		req, _ := http.NewRequestWithContext(t.Context(), method, ts.URL+path, r)
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if st := doJSON(http.MethodPost, "/api/v1/inbox/threads/"+acctID+"/t-ign/messages", `{"text":"ignore mode note"}`); st != http.StatusCreated {
		t.Fatalf("POST ignore thread message status=%d, want 201", st)
	}
	var ignFTS int
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM message_fts WHERE account_id = ? AND thread_id = 't-ign'`, acctID).Scan(&ignFTS)
	if ignFTS != 0 {
		t.Fatalf("expected 0 message_fts rows for ignore thread, got %d", ignFTS)
	}

	if st := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/t-opt", `{"mode":"copilot"}`); st != http.StatusOK {
		t.Fatalf("PUT copilot scope status=%d", st)
	}
	if st := doJSON(http.MethodPost, "/api/v1/inbox/threads/"+acctID+"/t-opt/messages", `{"text":"opted-in message"}`); st != http.StatusCreated {
		t.Fatalf("POST copilot thread message status=%d, want 201", st)
	}
	var optFTS int
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM message_fts WHERE account_id = ? AND thread_id = 't-opt'`, acctID).Scan(&optFTS)
	if optFTS != 1 {
		t.Fatalf("expected 1 message_fts row for opted-in thread, got %d", optFTS)
	}
}

func TestSendThreadMessageMultipleAttachmentsTTLUploadConcurrencyAndDeleteProduct(t *testing.T) {
	t.Parallel()

	mockMgr := &stubDomainZaloMgr{}
	db, ts := setupTestServerCustom(t, nil, false, false, mockMgr)

	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Work', 'imei-g2', 'ua-g2', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	doReq := func(method, path, payload string) (int, []byte) {
		var r io.Reader
		if payload != "" {
			r = strings.NewReader(payload)
		}
		req, _ := http.NewRequestWithContext(t.Context(), method, ts.URL+path, r)
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	// 1. Text + image + file + video MUST dispatch all uploaded attachments AND video without dropping.
	st, body := doReq(http.MethodPost, "/api/v1/inbox/threads/"+acctID+"/peer-multi/messages", `{
		"text": "Bundle payload",
		"attachments": [
			{"kind":"image","url":"https://cdn.zadn.vn/1.png","file_id":"f1","file_name":"1.png","file_size":123,"width":100,"height":80},
			{"kind":"file","url":"https://cdn.zadn.vn/doc.pdf","file_id":"f2","file_name":"doc.pdf","file_size":456},
			{"kind":"video","url":"https://cdn.zadn.vn/v.mp4","thumb_url":"https://cdn.zadn.vn/v.jpg","file_name":"v.mp4","duration_ms":3000}
		]
	}`)
	if st != http.StatusCreated {
		t.Fatalf("multi-attachment POST status=%d body=%s", st, body)
	}

	// 2. Empty text + ttl_ms > 0 + attachment-only MUST succeed and preserve TTL + attachment.
	st, body = doReq(http.MethodPost, "/api/v1/inbox/threads/"+acctID+"/peer-ttl/messages", `{
		"ttl_ms": 60000,
		"attachments": [
			{"kind":"image","url":"https://cdn.zadn.vn/ttl.png","file_id":"f-ttl","file_name":"ttl.png"}
		]
	}`)
	if st != http.StatusCreated {
		t.Fatalf("ttl attachment-only POST status=%d body=%s", st, body)
	}

	mockMgr.mu.Lock()
	if len(mockMgr.sentMessages) != 2 || len(mockMgr.sentVideos) != 1 {
		mockMgr.mu.Unlock()
		t.Fatalf("unexpected dispatches: sentMessages=%d sentVideos=%d", len(mockMgr.sentMessages), len(mockMgr.sentVideos))
	}
	firstMsg := mockMgr.sentMessages[0]
	secondMsg := mockMgr.sentMessages[1]
	mockMgr.mu.Unlock()

	if len(firstMsg.Attachments) != 2 || firstMsg.Attachments[0].FileType != "image" || firstMsg.Attachments[1].FileType != "file" {
		t.Fatalf("unexpected bundled attachments on first message: %+v", firstMsg.Attachments)
	}
	if secondMsg.TTL != 60000 || len(secondMsg.Attachments) != 1 || secondMsg.Attachments[0].FileID != "f-ttl" {
		t.Fatalf("unexpected TTL attachment-only dispatch: %+v", secondMsg)
	}

	// 3. DELETE product requires catalog_id (400 when missing, 204 when present).
	st, _ = doReq(http.MethodDelete, "/api/v1/zalo/accounts/"+acctID+"/business/products/prod-99", "")
	if st != http.StatusBadRequest {
		t.Fatalf("DELETE product without catalog_id status=%d, want 400", st)
	}
	st, _ = doReq(http.MethodDelete, "/api/v1/zalo/accounts/"+acctID+"/business/products/prod-99?catalog_id=cat-42", "")
	if st != http.StatusNoContent {
		t.Fatalf("DELETE product with catalog_id status=%d, want 204", st)
	}
	mockMgr.mu.Lock()
	if mockMgr.deletedProd != "prod-99" || mockMgr.deletedCat != "cat-42" {
		mockMgr.mu.Unlock()
		t.Fatalf("unexpected DeleteProductCatalog args: prod=%q cat=%q", mockMgr.deletedProd, mockMgr.deletedCat)
	}
	mockMgr.mu.Unlock()

	// 4. Per-account concurrent upload throttling (max 2 in-flight -> 3rd gets 429 upload_busy).
	var validPNG bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 10, G: 200, B: 10, A: 255})
	_ = png.Encode(&validPNG, img)

	uploadOnce := func() int {
		var bodyBuf bytes.Buffer
		mw := multipart.NewWriter(&bodyBuf)
		part, _ := mw.CreateFormFile("file", "up.png")
		_, _ = part.Write(validPNG.Bytes())
		_ = mw.Close()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost,
			ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/peer-up/upload", &bodyBuf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("POST upload: %v", err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	mockMgr.uploadGate = make(chan struct{})
	mockMgr.uploadStart = make(chan struct{}, 2)
	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for i := range 2 {
		wg.Go(func() {
			statuses[i] = uploadOnce()
		})
	}
	<-mockMgr.uploadStart
	<-mockMgr.uploadStart
	if thirdStatus := uploadOnce(); thirdStatus != http.StatusTooManyRequests {
		close(mockMgr.uploadGate)
		wg.Wait()
		t.Fatalf("3rd concurrent upload status=%d, want 429", thirdStatus)
	}
	close(mockMgr.uploadGate)
	wg.Wait()
	if statuses[0] != http.StatusCreated || statuses[1] != http.StatusCreated {
		t.Fatalf("expected 2 concurrent uploads to succeed (201), got %v", statuses)
	}

	// 5. POST /api/v1/inbox/threads/{account_id}/{thread_id}/ai-draft validates account, JSON, and provider readiness.
	st, _ = doReq(http.MethodPost, "/api/v1/inbox/threads/nonexistent-acc/t-1/ai-draft", `{}`)
	if st != http.StatusNotFound {
		t.Fatalf("ai-draft unknown account status=%d, want 404", st)
	}
	st, _ = doReq(http.MethodPost, "/api/v1/inbox/threads/"+acctID+"/t-1/ai-draft", `{bad-json`)
	if st != http.StatusBadRequest {
		t.Fatalf("ai-draft invalid json status=%d, want 400", st)
	}
	st, _ = doReq(http.MethodPost, "/api/v1/inbox/threads/"+acctID+"/t-1/ai-draft", `{"instruction":"Reply politely"}`)
	if st != http.StatusServiceUnavailable {
		t.Fatalf("ai-draft without configured AI provider status=%d, want 503", st)
	}
}

func TestDecodeOptionalJSONBody(t *testing.T) {
	type payload struct {
		Count int `json:"count"`
	}

	var empty payload
	reqEmpty := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", strings.NewReader("   "))
	if err := decodeOptionalJSONBody(reqEmpty, &empty); err != nil {
		t.Fatalf("empty body should succeed, got %v", err)
	}

	var valid payload
	reqValid := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", strings.NewReader(`{"count":25}`))
	if err := decodeOptionalJSONBody(reqValid, &valid); err != nil {
		t.Fatalf("valid JSON should succeed, got %v", err)
	}
	if valid.Count != 25 {
		t.Fatalf("Count=%d, want 25", valid.Count)
	}

	var bad payload
	reqBad := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", strings.NewReader(`{"count":`))
	if err := decodeOptionalJSONBody(reqBad, &bad); err == nil {
		t.Fatal("malformed JSON body must fail fast")
	}

	var huge payload
	oversized := strings.Repeat(" ", maxJSONBodyBytes+16)
	reqHuge := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test", strings.NewReader(oversized))
	if err := decodeOptionalJSONBody(reqHuge, &huge); err == nil {
		t.Fatal("oversized body must be rejected")
	}
}

func TestPersonalChatScopeUpdatePersistenceAndNotFound(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)

	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin", strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"vi"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Personal', 'imei-scope', 'ua-scope', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	doJSON := func(method, path, body string) (int, []byte) {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, _ := http.NewRequestWithContext(t.Context(), method, ts.URL+path, r)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	// Unknown account_id must return 404 account_not_found instead of 500.
	st, errBody := doJSON(http.MethodPut, "/api/v1/scopes/nonexistent-account/user-123", `{"mode":"copilot"}`)
	if st != http.StatusNotFound || !strings.Contains(string(errBody), "account_not_found") {
		t.Fatalf("PUT unknown account status=%d body=%s, want 404 account_not_found", st, string(errBody))
	}

	// Persist personal chat ('user') assistant settings including task_creation_mode='confirm'.
	payload := `{
		"thread_type": "user",
		"mode": "copilot",
		"relation_role": "client",
		"pronouns_profile": "em_anh",
		"allow_auto_task": true,
		"allow_status_query": true,
		"task_creation_mode": "confirm",
		"confidence_threshold": 0.9,
		"custom_prompt": "Trả lời ngắn gọn, lịch sự",
		"reply_tone": "concise",
		"reply_language": "vi",
		"reply_length": "short",
		"quote_reply": false,
		"takeover_cooldown_minutes": 45
	}`
	st, putBody := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/user-999", payload)
	if st != http.StatusOK {
		t.Fatalf("PUT personal scope status=%d body=%s", st, string(putBody))
	}

	var putRes struct {
		Scope policy.Scope `json:"scope"`
	}
	if err := json.Unmarshal(putBody, &putRes); err != nil {
		t.Fatalf("unmarshal PUT response: %v", err)
	}
	if putRes.Scope.ThreadType != "user" || putRes.Scope.Mode != policy.ModeCopilot ||
		putRes.Scope.TaskCreationMode != policy.TaskCreationConfirm || !putRes.Scope.AllowAutoTask ||
		putRes.Scope.PronounsProfile != "em_anh" || putRes.Scope.ReplyTone != policy.ReplyToneConcise ||
		putRes.Scope.QuoteReply || putRes.Scope.TakeoverCooldownMinutes != 45 {
		t.Fatalf("unexpected PUT personal scope response: %+v", putRes.Scope)
	}

	// Re-fetch via GET and verify persistence.
	st, getBody := doJSON(http.MethodGet, "/api/v1/scopes/"+acctID+"/user-999", "")
	if st != http.StatusOK {
		t.Fatalf("GET personal scope status=%d body=%s", st, string(getBody))
	}
	var getRes struct {
		Scope policy.Scope `json:"scope"`
		Found bool         `json:"found"`
	}
	if err := json.Unmarshal(getBody, &getRes); err != nil {
		t.Fatalf("unmarshal GET response: %v", err)
	}
	if !getRes.Found || getRes.Scope.TaskCreationMode != policy.TaskCreationConfirm ||
		getRes.Scope.CustomPrompt != "Trả lời ngắn gọn, lịch sự" {
		t.Fatalf("unexpected GET personal scope: found=%v scope=%+v", getRes.Found, getRes.Scope)
	}
}

func setupTestServerWithBroker(t *testing.T, zaloMgr zalo.AccountManager) (*storage.DB, *httptest.Server, *WSHub, *ai.Agent) {
	t.Helper()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "server_m2.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 42)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{RequireSetupCode: false, SetupOutput: io.Discard})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, zaloMgr, nil)
	appQ, _ := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	reg, _ := ai.NewRegistry(t.Context(), db, vault, "")
	wsHub := NewWSHub(slog.New(slog.DiscardHandler))
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, zaloMgr, nil, nil, nil, ai.AgentConfig{EventSink: wsHub.Broadcast})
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
		ZaloMgr:   zaloMgr,
		PolicyEng: policyEng,
		Approvals: appQ,
		Tasks:     taskSvc,
		Agent:     agent,
		Registry:  reg,
		WSHub:     wsHub,
		StaticFS:  fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html><body></body></html>`)}},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})
	return db, ts, wsHub, agent
}

func TestInboxThreadsCursorDeltaETagAndSingleThread(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)
	cookie := setupAuthedTestSession(t, ts.URL)

	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-m2', 'self-m2', 'Main', 'imei', 'ua', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, is_friend, updated_at)
		VALUES
			('acct-m2', 'u-p1', 'Friend One', 'Friend One', 1, ?),
			('acct-m2', 'u-p2', 'Friend Two', 'Friend Two', 1, ?),
			('acct-m2', 'u-p3', 'Friend Three', 'Friend Three', 1, ?),
			('acct-m2', 'u-o1', 'Stranger One', 'Stranger One', 0, ?),
			('acct-m2', 'u-o2', 'Stranger Two', 'Stranger Two', 0, ?)
	`, now, now, now, now, now); err != nil {
		t.Fatalf("seed contacts: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (
			account_id, thread_id, thread_type, display_name, is_my_cloud, is_pinned, pin_order,
			is_hidden, last_msg_type, last_msg_preview, last_msg_at, updated_at
		) VALUES
			('acct-m2', 'u-cloud', 'user', 'My Cloud', 1, 1, 0, 0, 'text', 'cloud note', 1700000001000, 1700000001),
			('acct-m2', 'u-p1', 'user', 'Friend One', 0, 1, 1, 0, 'text', 'pinned msg', 1700000002000, 1700000002),
			('acct-m2', 'u-p2', 'user', 'Friend Two', 0, 0, 0, 0, 'text', 'hi two', 1700000006000, 1700000006),
			('acct-m2', 'u-p3', 'user', 'Friend Three', 0, 0, 0, 0, 'text', 'hi three', 1700000005000, 1700000005),
			('acct-m2', 'u-o1', 'user', 'Stranger One', 0, 0, 0, 0, 'text', 'stranger 1', 1700000004000, 1700000004),
			('acct-m2', 'u-o2', 'user', 'Stranger Two', 0, 0, 0, 0, 'text', 'stranger 2', 1700000003000, 1700000003),
			('acct-m2', 'u-hidden', 'user', 'Secret', 0, 0, 0, 1, 'text', 'hidden msg', 1700000007000, 1700000007)
	`); err != nil {
		t.Fatalf("seed conversations: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_labels (account_id, label_id, text, color, conversations_json, version, updated_at)
		VALUES ('acct-m2', 'lbl-vip', 'VIP', '#ff0000', '["u-p3","u-o2"]', 1, ?)
	`, now); err != nil {
		t.Fatalf("seed label: %v", err)
	}

	type pageResp struct {
		Threads []struct {
			ThreadID string `json:"thread_id"`
			Bucket   string `json:"bucket"`
		} `json:"threads"`
		NextCursor   string `json:"next_cursor"`
		HasMore      bool   `json:"has_more"`
		ServerTimeMs int64  `json:"server_time_ms"`
	}

	// 1. Keyset cursor pagination (limit=2) returns all 6 visible threads across 3 pages with zero overlap.
	seenIDs := make([]string, 0, 6)
	var cursor string
	var firstETag string
	for pageIdx := range 3 {
		u := "/api/v1/inbox/threads?account_id=acct-m2&limit=2"
		if cursor != "" {
			u += "&cursor=" + cursor
		}
		resp := doAuthedJSON(t, http.MethodGet, ts.URL+u, cookie, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("page %d status=%d, want 200", pageIdx, resp.StatusCode)
		}
		if pageIdx == 0 {
			firstETag = resp.Header.Get("ETag")
			if firstETag == "" {
				t.Fatal("expected non-empty ETag on /api/v1/inbox/threads")
			}
		}
		var pr pageResp
		if err := json.UnmarshalRead(resp.Body, &pr); err != nil {
			_ = resp.Body.Close()
			t.Fatalf("decode page %d: %v", pageIdx, err)
		}
		_ = resp.Body.Close()
		if pr.ServerTimeMs <= 0 {
			t.Fatalf("page %d expected positive server_time_ms", pageIdx)
		}
		wantMore := pageIdx < 2
		if pr.HasMore != wantMore || len(pr.Threads) != 2 {
			t.Fatalf("page %d len=%d has_more=%v, want 2 / %v", pageIdx, len(pr.Threads), pr.HasMore, wantMore)
		}
		for _, th := range pr.Threads {
			seenIDs = append(seenIDs, th.ThreadID)
		}
		cursor = pr.NextCursor
	}
	wantOrder := []string{"u-cloud", "u-p1", "u-p2", "u-p3", "u-o1", "u-o2"}
	if strings.Join(seenIDs, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("cursor paginated order = %v, want %v", seenIDs, wantOrder)
	}

	// 2. If-None-Match returns 304 Not Modified.
	req304, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/inbox/threads?account_id=acct-m2&limit=2", nil)
	req304.AddCookie(cookie)
	req304.Header.Set("If-None-Match", firstETag)
	resp304, err := ts.Client().Do(req304)
	if err != nil {
		t.Fatalf("GET 304: %v", err)
	}
	_ = resp304.Body.Close()
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match status=%d, want 304", resp304.StatusCode)
	}

	// 3. SQL-level filter=other + limit=2 returns non-empty Other threads immediately.
	respOther := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads?account_id=acct-m2&filter=other&limit=2", cookie, "")
	var otherPR pageResp
	_ = json.UnmarshalRead(respOther.Body, &otherPR)
	_ = respOther.Body.Close()
	if len(otherPR.Threads) != 2 || otherPR.HasMore || otherPR.Threads[0].ThreadID != "u-o1" || otherPR.Threads[1].ThreadID != "u-o2" {
		t.Fatalf("SQL filter=other failed: %+v", otherPR)
	}

	// 4. SQL-level label_id=lbl-vip + limit=2 returns exactly the 2 labeled threads.
	respLbl := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads?account_id=acct-m2&label_id=lbl-vip&limit=2", cookie, "")
	var lblPR pageResp
	_ = json.UnmarshalRead(respLbl.Body, &lblPR)
	_ = respLbl.Body.Close()
	if len(lblPR.Threads) != 2 || lblPR.Threads[0].ThreadID != "u-p3" || lblPR.Threads[1].ThreadID != "u-o2" {
		t.Fatalf("SQL label_id filter failed: %+v", lblPR)
	}

	// 5. Delta updated_after uses inclusive second boundary for updated_at to avoid missing same-second metadata updates.
	respDeltaSameSec := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads?account_id=acct-m2&updated_after=1700000005999", cookie, "")
	var deltaSameSecPR pageResp
	_ = json.UnmarshalRead(respDeltaSameSec.Body, &deltaSameSecPR)
	_ = respDeltaSameSec.Body.Close()
	if len(deltaSameSecPR.Threads) != 2 || deltaSameSecPR.Threads[0].ThreadID != "u-p2" || deltaSameSecPR.Threads[1].ThreadID != "u-p3" {
		t.Fatalf("updated_after same-second inclusive delta failed: %+v", deltaSameSecPR)
	}

	respDelta := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads?account_id=acct-m2&updated_after=1700000006000", cookie, "")
	var deltaPR pageResp
	_ = json.UnmarshalRead(respDelta.Body, &deltaPR)
	_ = respDelta.Body.Close()
	if len(deltaPR.Threads) != 1 || deltaPR.Threads[0].ThreadID != "u-p2" {
		t.Fatalf("updated_after delta failed: %+v", deltaPR)
	}

	// 6. Single-thread endpoint enforces hidden PIN and returns thread DTO.
	respHiddenNoPin := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-m2/u-hidden", cookie, "")
	_ = respHiddenNoPin.Body.Close()
	if respHiddenNoPin.StatusCode != http.StatusForbidden {
		t.Fatalf("GET hidden thread without PIN status=%d, want 403", respHiddenNoPin.StatusCode)
	}
	reqHiddenPin, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-m2/u-hidden", nil)
	reqHiddenPin.AddCookie(cookie)
	reqHiddenPin.Header.Set("X-Zalo-Hidden-Pin", "1234")
	respHiddenPin, err := ts.Client().Do(reqHiddenPin)
	if err != nil {
		t.Fatalf("GET hidden thread with PIN: %v", err)
	}
	_ = respHiddenPin.Body.Close()
	if respHiddenPin.StatusCode != http.StatusOK {
		t.Fatalf("GET hidden thread with PIN status=%d, want 200", respHiddenPin.StatusCode)
	}
	respMissing := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-m2/nonexistent", cookie, "")
	_ = respMissing.Body.Close()
	if respMissing.StatusCode != http.StatusNotFound {
		t.Fatalf("GET missing thread status=%d, want 404", respMissing.StatusCode)
	}
}

func TestThreadMessagesPaginationBeforeAfterClientMsgIDAndReactionPayload(t *testing.T) {
	t.Parallel()

	mockMgr := &stubDetailZaloMgr{}
	db, ts, wsHub, agent := setupTestServerWithBroker(t, mockMgr)
	cookie := setupAuthedTestSession(t, ts.URL)

	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-msg', 'self-uid', 'Main', 'imei', 'ua', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, alias, is_friend, updated_at)
		VALUES ('acct-msg', 'peer-1', 'Nguyen Van A', 'Anh A', 'Anh A Alias', 1, ?)
	`, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	for i := 1; i <= 60; i++ {
		id := "m-" + strconv.Itoa(i)
		sentAt := int64(i * 1000)
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name, msg_type, content_text, sent_at, created_at)
			VALUES (?, 'acct-msg', 'peer-1', ?, ?, 'peer-1', 'Nguyen Van A', 'text', ?, ?, ?)
		`, id, "z-"+id, "c-"+id, "msg "+strconv.Itoa(i), sentAt, now); err != nil {
			t.Fatalf("seed message %d: %v", i, err)
		}
	}

	type msgPage struct {
		Messages []struct {
			ID          string         `json:"id"`
			ZaloMsgID   string         `json:"zalo_msg_id"`
			ClientMsgID string         `json:"client_msg_id"`
			SentAt      int64          `json:"sent_at"`
			ReplyQuote  map[string]any `json:"reply_quote"`
		} `json:"messages"`
		HasMore bool `json:"has_more"`
	}

	// 1. Default limit=50 returns messages 11..60 with has_more=true.
	resp1 := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-msg/peer-1/messages", cookie, "")
	var p1 msgPage
	_ = json.UnmarshalRead(resp1.Body, &p1)
	_ = resp1.Body.Close()
	if !p1.HasMore || len(p1.Messages) != 50 || p1.Messages[0].SentAt != 11000 || p1.Messages[49].SentAt != 60000 {
		t.Fatalf("default messages page wrong: len=%d has_more=%v first=%d last=%d", len(p1.Messages), p1.HasMore, p1.Messages[0].SentAt, p1.Messages[len(p1.Messages)-1].SentAt)
	}

	// 2. before_sent_at=11000 returns messages 1..10 with has_more=false.
	resp2 := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-msg/peer-1/messages?before_sent_at=11000", cookie, "")
	var p2 msgPage
	_ = json.UnmarshalRead(resp2.Body, &p2)
	_ = resp2.Body.Close()
	if p2.HasMore || len(p2.Messages) != 10 || p2.Messages[0].SentAt != 1000 || p2.Messages[9].SentAt != 10000 {
		t.Fatalf("before_sent_at page wrong: len=%d has_more=%v", len(p2.Messages), p2.HasMore)
	}

	// 3. after_sent_at=58000 returns messages 59..60 with has_more=false.
	resp3 := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/acct-msg/peer-1/messages?after_sent_at=58000", cookie, "")
	var p3 msgPage
	_ = json.UnmarshalRead(resp3.Body, &p3)
	_ = resp3.Body.Close()
	if p3.HasMore || len(p3.Messages) != 2 || p3.Messages[0].SentAt != 59000 || p3.Messages[1].SentAt != 60000 {
		t.Fatalf("after_sent_at page wrong: len=%d has_more=%v", len(p3.Messages), p3.HasMore)
	}

	// Subscribe to broker to inspect emitted realtime payloads.
	subCtx, subCancel := context.WithCancel(t.Context())
	defer subCancel()
	sub := wsHub.Broker().subscribe(0, false, "", "test-sess", subCancel)
	defer wsHub.Broker().unsubscribe(sub.sub)

	// 4. POST /messages echoes client_msg_id & enriches reply_quote in HTTP 201 and WS payload.
	sendResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/inbox/threads/acct-msg/peer-1/messages", cookie,
		`{"text":"Reply text","client_msg_id":"opt-client-99","quote_msg_id":"z-m-60"}`)
	if sendResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST message status=%d, want 201", sendResp.StatusCode)
	}
	var sendOut struct {
		Message struct {
			ClientMsgID string         `json:"client_msg_id"`
			ReplyQuote  map[string]any `json:"reply_quote"`
		} `json:"message"`
	}
	_ = json.UnmarshalRead(sendResp.Body, &sendOut)
	_ = sendResp.Body.Close()
	if sendOut.Message.ClientMsgID != "opt-client-99" ||
		sendOut.Message.ReplyQuote["sender_alias"] != "Anh A Alias" ||
		sendOut.Message.ReplyQuote["sender_original_name"] != "Nguyen Van A" {
		t.Fatalf("unexpected outbound DTO: %+v", sendOut.Message)
	}

	// Verify last_msg_type persisted in zalo_conversations.
	var lastMsgType string
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT last_msg_type FROM zalo_conversations WHERE account_id = 'acct-msg' AND thread_id = 'peer-1'`).Scan(&lastMsgType)
	if lastMsgType != "text" {
		t.Fatalf("last_msg_type = %q, want 'text'", lastMsgType)
	}

	// Verify WS zalo.message event carries client_msg_id.
	var gotWSMessage bool
	for range 3 {
		select {
		case rec := <-sub.sub.send:
			var ev RealtimeWireEvent
			_ = json.Unmarshal(rec.raw, &ev)
			if ev.Type == "zalo.message" && ev.Payload["client_msg_id"] == "opt-client-99" {
				gotWSMessage = true
			}
		case <-time.After(time.Second):
		}
		if gotWSMessage {
			break
		}
	}
	if !gotWSMessage {
		t.Fatal("expected zalo.message WS event carrying client_msg_id=opt-client-99")
	}

	// 5. POST reaction emits sender_uid='self', by_self=true, r_icon, r_type=-1 for NONE.
	reactResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/acct-msg/messages/z-m-60/reaction", cookie,
		`{"thread_id":"peer-1","thread_type":"user","icon":"NONE"}`)
	_ = reactResp.Body.Close()
	if reactResp.StatusCode != http.StatusOK {
		t.Fatalf("POST reaction status=%d, want 200", reactResp.StatusCode)
	}
	select {
	case rec := <-sub.sub.send:
		var ev RealtimeWireEvent
		_ = json.Unmarshal(rec.raw, &ev)
		if ev.Type != wsEventMessageUpdated || ev.Payload["sender_uid"] != "self" || ev.Payload["by_self"] != true ||
			ev.Payload["r_icon"] != "NONE" || ev.Payload["r_type"] != float64(-1) {
			t.Fatalf("unexpected reaction WS payload: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("expected reaction WS event")
	}

	// 6. Agent.HandleZaloEvent emits enriched zalo.message and zalo.sync_batch.
	if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
		AccountID:   "acct-msg",
		Type:        zalo.EventMessage,
		ThreadID:    "peer-1",
		ThreadType:  "user",
		ZaloMsgID:   "z-in-enriched",
		CliMsgID:    "c-in-enriched",
		SenderUID:   "peer-1",
		SenderName:  "Nguyen Van A",
		MsgType:     "text",
		Text:        "Incoming enriched",
		TimestampMs: time.Now().UTC().UnixMilli(),
		ReplyQuote: &zalo.QuoteSpec{
			MsgID:     "z-m-60",
			CliMsgID:  "c-m-60",
			OwnerUID:  "peer-1",
			Timestamp: 60000,
			Text:      "msg 60",
		},
	}); err != nil {
		t.Fatalf("HandleZaloEvent EventMessage: %v", err)
	}
	select {
	case rec := <-sub.sub.send:
		var ev RealtimeWireEvent
		_ = json.Unmarshal(rec.raw, &ev)
		rq, _ := ev.Payload["reply_quote"].(map[string]any)
		if ev.Type != "zalo.message" || ev.Payload["delivery_status"] != "sent" ||
			ev.Payload["sender_alias"] != "Anh A Alias" || ev.Payload["sender_original_name"] != "Nguyen Van A" ||
			rq == nil || rq["sender_alias"] != "Anh A Alias" {
			t.Fatalf("expected enriched incoming zalo.message payload, got %+v", ev.Payload)
		}
	case <-time.After(time.Second):
		t.Fatal("expected enriched incoming zalo.message event")
	}

	if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
		AccountID:   "acct-msg",
		Type:        zalo.EventSyncBatch,
		BatchMode:   "history",
		BatchPhase:  "messages",
		ThreadIDs:   []string{"peer-1"},
		BatchCount:  12,
		TotalSynced: 12,
	}); err != nil {
		t.Fatalf("HandleZaloEvent EventSyncBatch: %v", err)
	}
	select {
	case rec := <-sub.sub.send:
		var ev RealtimeWireEvent
		_ = json.Unmarshal(rec.raw, &ev)
		if ev.Type != "zalo.sync_batch" || ev.Payload["phase"] != "messages" || ev.Payload["messages_synced"] != float64(12) {
			t.Fatalf("unexpected zalo.sync_batch event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("expected zalo.sync_batch event")
	}
	_ = subCtx
}

type stubDetailZaloMgr struct {
	stubDomainZaloMgr
	boardCalls   atomic.Int64
	userCalls    atomic.Int64
	groupCalls   atomic.Int64
	memberCalls  atomic.Int64
	pendingCalls atomic.Int64
	blockedCalls atomic.Int64
	groupMembers []string
}

func (m *stubDetailZaloMgr) AddReactionWithOptions(_ context.Context, _ string, _ zalo.AddReactionRequest) (string, error) {
	return "react-1", nil
}

func (m *stubDetailZaloMgr) GetBoardList(_ context.Context, _, _ string) ([]zalo.BoardItem, error) {
	m.boardCalls.Add(1)
	return []zalo.BoardItem{{ID: "b-1", Type: "note", Title: "Pinned Note"}}, nil
}

func (m *stubDetailZaloMgr) GetFriendBoardList(_ context.Context, _, _ string) ([]zalo.BoardItem, error) {
	m.boardCalls.Add(1)
	return []zalo.BoardItem{{ID: "b-1", Type: "note", Title: "Pinned Note"}}, nil
}

func (m *stubDetailZaloMgr) GetReminders(_ context.Context, _, _, _ string) ([]zalo.ReminderInfo, error) {
	return nil, nil
}

func (m *stubDetailZaloMgr) GetUserInfo(_ context.Context, _ string, uids []string) ([]zalo.UserInfo, error) {
	m.userCalls.Add(1)
	return []zalo.UserInfo{{UID: uids[0], Name: "Friend Cached", ZaloName: "Friend Cached", IsFriend: true}}, nil
}

func (m *stubDetailZaloMgr) GetAliasList(_ context.Context, _ string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (m *stubDetailZaloMgr) LastOnline(_ context.Context, _, uid string) (zalo.LastOnlineInfo, error) {
	return zalo.LastOnlineInfo{UID: uid, IsOnline: false, LastOnlineAt: 1700000000}, nil
}

func (m *stubDetailZaloMgr) GetRelatedFriendGroup(_ context.Context, _, _ string) ([]string, error) {
	return nil, nil
}

func (m *stubDetailZaloMgr) GetQR(_ context.Context, _ string, _ []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (m *stubDetailZaloMgr) GetGroupInfo(_ context.Context, _ string, groupIDs []string) ([]zalo.GroupInfo, error) {
	m.groupCalls.Add(1)
	return []zalo.GroupInfo{{
		GroupID:     groupIDs[0],
		Name:        "Team Group",
		TotalMember: len(m.groupMembers),
		MemberUIDs:  m.groupMembers,
	}}, nil
}

func (m *stubDetailZaloMgr) GetGroupMembersInfo(_ context.Context, _ string, memberUIDs []string) ([]zalo.UserInfo, error) {
	m.memberCalls.Add(1)
	out := make([]zalo.UserInfo, 0, len(memberUIDs))
	for _, uid := range memberUIDs {
		out = append(out, zalo.UserInfo{UID: uid, Name: "Member " + uid, ZaloName: "Member " + uid})
	}
	return out, nil
}

func (m *stubDetailZaloMgr) GetGroupLinkDetail(_ context.Context, _, groupID string) (zalo.GroupLinkInfo, error) {
	return zalo.GroupLinkInfo{GroupID: groupID, Link: "", Enabled: false}, nil
}

func (m *stubDetailZaloMgr) GetPendingGroupMembers(_ context.Context, _, _ string) ([]string, error) {
	m.pendingCalls.Add(1)
	return []string{"u-pend-1"}, nil
}

func (m *stubDetailZaloMgr) GetGroupBlockedMember(_ context.Context, _, _ string, _, _ int) ([]string, error) {
	m.blockedCalls.Add(1)
	return []string{"u-blk-1"}, nil
}

func TestDBFirstThreadDetailsThrottledAndDeltaOnly(t *testing.T) {
	t.Parallel()

	stub := &stubDetailZaloMgr{groupMembers: []string{"u-mem-1"}}
	db, ts, wsHub, _ := setupTestServerWithBroker(t, stub)
	cookie := setupAuthedTestSession(t, ts.URL)

	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, created_at, updated_at)
		VALUES ('acct-det', 'self-det', 'Main', 'imei', 'ua', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, is_friend, last_online_at, updated_at)
		VALUES ('acct-det', 'u-fr-1', 'Friend Cached', 'Friend Cached', 1, 1700000000, ?)
	`, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_groups (account_id, group_id, name, total_members, updated_at)
		VALUES ('acct-det', 'g-1', 'Team Group', 1, ?),
		       ('acct-det', 'g-empty-members', 'Empty Members Group', 2, ?)
	`, now, now); err != nil {
		t.Fatalf("seed groups: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_group_members (account_id, group_id, user_id, role, display_name, status, updated_at)
		VALUES
			('acct-det', 'g-1', 'u-mem-1', 'member', 'Member u-mem-1', 'active', ?),
			('acct-det', 'g-1', 'u-pend-1', 'member', 'Pending User', 'pending', ?),
			('acct-det', 'g-1', 'u-blk-1', 'member', 'Blocked User', 'blocked', ?)
	`, now, now, now); err != nil {
		t.Fatalf("seed group members: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_boards (account_id, thread_id, board_id, board_type, title, updated_at)
		VALUES ('acct-det', 'g-1', 'b-1', 'note', 'Pinned Note', ?)
	`, now); err != nil {
		t.Fatalf("seed board: %v", err)
	}

	// 1. ?cached_only=1 serves SQLite immediately with ZERO upstream calls.
	for _, path := range []string{
		"/api/v1/zalo/accounts/acct-det/threads/g-1/boards?cached_only=1",
		"/api/v1/zalo/accounts/acct-det/friends/u-fr-1?cached_only=1",
		"/api/v1/zalo/accounts/acct-det/groups/g-1?cached_only=1",
		"/api/v1/zalo/accounts/acct-det/groups/g-1/pending?cached_only=1",
		"/api/v1/zalo/accounts/acct-det/groups/g-1/blocked?cached_only=1",
	} {
		resp := doAuthedJSON(t, http.MethodGet, ts.URL+path, cookie, "")
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d, want 200", path, resp.StatusCode)
		}
	}
	if stub.boardCalls.Load()+stub.userCalls.Load()+stub.groupCalls.Load()+stub.pendingCalls.Load()+stub.blockedCalls.Load() != 0 {
		t.Fatal("cached_only=1 must not invoke any upstream Zalo calls")
	}

	// Subscribe to broker to verify NO delta broadcasts occur when upstream returns identical persisted data.
	subCtx, subCancel := context.WithCancel(t.Context())
	defer subCancel()
	sub := wsHub.Broker().subscribe(0, false, "", "test-det", subCancel)
	defer wsHub.Broker().unsubscribe(sub.sub)
	_ = subCtx

	// 2. Default DB-first requests trigger throttled background refresh ONCE per 30s cooldown.
	for range 2 {
		for _, path := range []string{
			"/api/v1/zalo/accounts/acct-det/threads/g-1/boards",
			"/api/v1/zalo/accounts/acct-det/friends/u-fr-1",
			"/api/v1/zalo/accounts/acct-det/groups/g-1",
			"/api/v1/zalo/accounts/acct-det/groups/g-1/pending",
			"/api/v1/zalo/accounts/acct-det/groups/g-1/blocked",
		} {
			resp := doAuthedJSON(t, http.MethodGet, ts.URL+path, cookie, "")
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s status=%d, want 200", path, resp.StatusCode)
			}
		}
	}
	// Wait briefly for background refreshes to settle via closed-server or short deadline poll.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if stub.boardCalls.Load() == 1 && stub.userCalls.Load() == 1 && stub.groupCalls.Load() == 1 &&
			stub.pendingCalls.Load() == 1 && stub.blockedCalls.Load() == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if stub.boardCalls.Load() != 1 || stub.userCalls.Load() != 1 || stub.groupCalls.Load() != 1 ||
		stub.pendingCalls.Load() != 1 || stub.blockedCalls.Load() != 1 {
		t.Fatalf("expected throttled 1 call each, got boards=%d user=%d group=%d pending=%d blocked=%d",
			stub.boardCalls.Load(), stub.userCalls.Load(), stub.groupCalls.Load(), stub.pendingCalls.Load(), stub.blockedCalls.Load())
	}

	// Verify 0 spurious delta broadcasts occurred since persisted rows didn't change.
	select {
	case rec := <-sub.sub.send:
		t.Fatalf("expected 0 broadcasts when persisted rows unchanged, got %s", string(rec.raw))
	case <-time.After(50 * time.Millisecond):
	}

	// 3. Group with total_members > 0 and 0 cached members fetches live upstream on default call.
	beforeEmptyMembers := stub.memberCalls.Load()
	respEmptyMem := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/acct-det/groups/g-empty-members", cookie, "")
	var gmOut struct {
		Group struct {
			Members []map[string]any `json:"members"`
		} `json:"group"`
	}
	_ = json.UnmarshalRead(respEmptyMem.Body, &gmOut)
	_ = respEmptyMem.Body.Close()
	if respEmptyMem.StatusCode != http.StatusOK || len(gmOut.Group.Members) != 1 || stub.memberCalls.Load() != beforeEmptyMembers+1 {
		t.Fatalf("expected live fetch for group with 0 cached members, got status=%d members=%+v memberCalls=%d (before=%d)",
			respEmptyMem.StatusCode, gmOut.Group.Members, stub.memberCalls.Load(), beforeEmptyMembers)
	}
}

func TestBulkApprovalsAndTasksHTTPHandlers(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)
	cookie := setupAdminCookieForTest(t, ts)

	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'Work', 'imei-bulk', 'ua', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	// Seed 3 approvals directly via approval.Queue.
	pol, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, nil, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	appQ, err := approval.NewQueue(db, nil, pol, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}

	enqTaskApproval := func(title string) approval.Item {
		t.Helper()
		it, err := appQ.Enqueue(t.Context(), approval.EnqueueInput{
			AccountID:  acctID,
			ThreadID:   "t-bulk",
			ActionType: approval.ActionCreateTask,
			Payload: map[string]any{
				"thread_type": "user",
				"title":       title,
				"priority":    "medium",
			},
			Confidence:  0.9,
			SourceQuote: title,
		})
		if err != nil {
			t.Fatalf("Enqueue %q: %v", title, err)
		}
		return it
	}
	apApprove := enqTaskApproval("Duyệt công việc 1")
	apReject := enqTaskApproval("Từ chối công việc 2")
	apDelete := enqTaskApproval("Xóa công việc 3")
	apSingleDel := enqTaskApproval("Xóa lẻ công việc 4")

	// Validation: empty ids & invalid action fail with 400.
	respBad := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/approvals/bulk", cookie, `{"action":"reject","ids":[]}`)
	_ = respBad.Body.Close()
	if respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty bulk approvals status=%d, want 400", respBad.StatusCode)
	}
	respBadAct := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/approvals/bulk", cookie, `{"action":"drop","ids":["x"]}`)
	_ = respBadAct.Body.Close()
	if respBadAct.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid bulk approvals action status=%d, want 400", respBadAct.StatusCode)
	}

	// Bulk approve (ActionCreateTask -> creates task in DB).
	respBulkApp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/approvals/bulk", cookie,
		`{"action":"approve","ids":["`+apApprove.ID+`"]}`)
	var bulkAppRes approval.BulkResult
	_ = json.UnmarshalRead(respBulkApp.Body, &bulkAppRes)
	_ = respBulkApp.Body.Close()
	if respBulkApp.StatusCode != http.StatusOK || len(bulkAppRes.Succeeded) != 1 || len(bulkAppRes.Failed) != 0 {
		t.Fatalf("bulk approve = (%d, %+v), want 200 with 1 succeeded", respBulkApp.StatusCode, bulkAppRes)
	}

	// Bulk reject.
	respBulkRej := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/approvals/bulk", cookie,
		`{"action":"reject","ids":["`+apReject.ID+`"]}`)
	var bulkRejRes approval.BulkResult
	_ = json.UnmarshalRead(respBulkRej.Body, &bulkRejRes)
	_ = respBulkRej.Body.Close()
	if respBulkRej.StatusCode != http.StatusOK || len(bulkRejRes.Succeeded) != 1 {
		t.Fatalf("bulk reject = (%d, %+v), want 200 with 1 succeeded", respBulkRej.StatusCode, bulkRejRes)
	}

	// Bulk delete.
	respBulkDel := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/approvals/bulk", cookie,
		`{"action":"delete","ids":["`+apDelete.ID+`"]}`)
	var bulkDelRes approval.BulkResult
	_ = json.UnmarshalRead(respBulkDel.Body, &bulkDelRes)
	_ = respBulkDel.Body.Close()
	if respBulkDel.StatusCode != http.StatusOK || len(bulkDelRes.Succeeded) != 1 {
		t.Fatalf("bulk delete approval = (%d, %+v), want 200 with 1 succeeded", respBulkDel.StatusCode, bulkDelRes)
	}

	// Single DELETE /api/v1/approvals/{id}.
	respSingleDel := doAuthedJSON(t, http.MethodDelete, ts.URL+"/api/v1/approvals/"+apSingleDel.ID, cookie, "")
	_ = respSingleDel.Body.Close()
	if respSingleDel.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE approval status=%d, want 204", respSingleDel.StatusCode)
	}

	// Now create 2 more tasks and test POST /api/v1/tasks/bulk (update_status, update_priority, delete).
	t1, err := taskSvc.CreateTask(t.Context(), task.CreateInput{AccountID: acctID, Title: "Việc A"})
	if err != nil {
		t.Fatalf("CreateTask A: %v", err)
	}
	t2, err := taskSvc.CreateTask(t.Context(), task.CreateInput{AccountID: acctID, Title: "Việc B"})
	if err != nil {
		t.Fatalf("CreateTask B: %v", err)
	}

	respTaskStatus := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/tasks/bulk", cookie,
		`{"action":"update_status","status":"done","ids":["`+t1.ID+`","`+t2.ID+`"]}`)
	var taskStatusRes task.BulkResult
	_ = json.UnmarshalRead(respTaskStatus.Body, &taskStatusRes)
	_ = respTaskStatus.Body.Close()
	if respTaskStatus.StatusCode != http.StatusOK || len(taskStatusRes.Succeeded) != 2 {
		t.Fatalf("bulk task update_status = (%d, %+v)", respTaskStatus.StatusCode, taskStatusRes)
	}

	respTaskPrio := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/tasks/bulk", cookie,
		`{"action":"update_priority","priority":"urgent","ids":["`+t1.ID+`"]}`)
	var taskPrioRes task.BulkResult
	_ = json.UnmarshalRead(respTaskPrio.Body, &taskPrioRes)
	_ = respTaskPrio.Body.Close()
	if respTaskPrio.StatusCode != http.StatusOK || len(taskPrioRes.Succeeded) != 1 {
		t.Fatalf("bulk task update_priority = (%d, %+v)", respTaskPrio.StatusCode, taskPrioRes)
	}

	respTaskDel := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/tasks/bulk", cookie,
		`{"action":"delete","ids":["`+t1.ID+`","`+t2.ID+`"]}`)
	var taskDelRes task.BulkResult
	_ = json.UnmarshalRead(respTaskDel.Body, &taskDelRes)
	_ = respTaskDel.Body.Close()
	if respTaskDel.StatusCode != http.StatusOK || len(taskDelRes.Succeeded) != 2 {
		t.Fatalf("bulk task delete = (%d, %+v)", respTaskDel.StatusCode, taskDelRes)
	}
}

func TestJSONGzipMultiWriteAndQZeroRespect(t *testing.T) {
	t.Parallel()

	// 1. Multi-write JSON response > 1024 bytes must keep gzip stream open across writes until Close().
	rec := httptest.NewRecorder()
	gzw := &jsonGzipResponseWriter{ResponseWriter: rec}
	gzw.Header().Set("Content-Type", "application/json; charset=utf-8")
	part1 := []byte(`{"chunk1":"` + strings.Repeat("a", 1200) + `",`)
	part2 := []byte(`"chunk2":"` + strings.Repeat("b", 600) + `"}`)
	if _, err := gzw.Write(part1); err != nil {
		t.Fatalf("Write part1: %v", err)
	}
	if _, err := gzw.Write(part2); err != nil {
		t.Fatalf("Write part2: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", rec.Header().Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	decoded, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil {
		t.Fatalf("read gzip stream: %v", err)
	}
	want := append(append([]byte(nil), part1...), part2...)
	if !bytes.Equal(decoded, want) {
		t.Fatalf("multi-write gzip decoded len=%d, want %d", len(decoded), len(want))
	}

	// 2. Accept-Encoding: gzip;q=0 must NOT enable gzip compression.
	if acceptsEncoding("gzip;q=0, deflate;q=0.5", "gzip") {
		t.Fatal("acceptsEncoding must return false for gzip;q=0")
	}
	if !acceptsEncoding("br, gzip;q=0.8", "gzip") {
		t.Fatal("acceptsEncoding must return true for gzip;q=0.8")
	}
}

type patchPartialZaloMgr struct {
	zalo.AccountManager
	mu              sync.Mutex
	lastBankReq     zalo.BankAccountRequest
	lastAutoReply   zalo.AutoReplyRequest
	lastProductReq  zalo.ProductRequest
	bankAccounts    []zalo.BankAccount
	autoReplies     []zalo.AutoReplyRule
	catalogs        []zalo.CatalogItem
	productsByCatID map[string][]zalo.ProductCatalogItem
}

func (m *patchPartialZaloMgr) GetListBankAccount(_ context.Context, _ string) ([]zalo.BankAccount, error) {
	return m.bankAccounts, nil
}
func (m *patchPartialZaloMgr) UpdateBankAccount(_ context.Context, _, _ string, req zalo.BankAccountRequest) error {
	m.mu.Lock()
	m.lastBankReq = req
	m.mu.Unlock()
	return nil
}
func (m *patchPartialZaloMgr) GetAutoReplyList(_ context.Context, _ string) ([]zalo.AutoReplyRule, error) {
	return m.autoReplies, nil
}
func (m *patchPartialZaloMgr) UpdateAutoReply(_ context.Context, _, _ string, req zalo.AutoReplyRequest) error {
	m.mu.Lock()
	m.lastAutoReply = req
	m.mu.Unlock()
	return nil
}
func (m *patchPartialZaloMgr) GetCatalogList(_ context.Context, _ string, _, _ int) ([]zalo.CatalogItem, error) {
	return m.catalogs, nil
}
func (m *patchPartialZaloMgr) GetProductCatalogList(_ context.Context, _, catalogID string, _, _ int) ([]zalo.ProductCatalogItem, error) {
	return m.productsByCatID[catalogID], nil
}
func (m *patchPartialZaloMgr) UpdateProductCatalog(_ context.Context, _, _ string, req zalo.ProductRequest) error {
	m.mu.Lock()
	m.lastProductReq = req
	m.mu.Unlock()
	return nil
}

func TestPatchPartialUpdateBankAutoReplyAndProduct(t *testing.T) {
	t.Parallel()

	stubMgr := &patchPartialZaloMgr{
		bankAccounts: []zalo.BankAccount{{
			ID:         "ba-1",
			BIN:        "970436",
			BankName:   "Vietcombank",
			BankNumber: "0011223344",
			HolderName: "NGUYEN VAN A",
			IsDefault:  false,
		}},
		autoReplies: []zalo.AutoReplyRule{{
			ID:        "ar-1",
			Content:   "Em đang bận, sẽ phản hồi sớm ạ",
			StartTime: 1000,
			EndTime:   2000,
			Scope:     1,
			Enable:    true,
			UIDs:      []string{"u1"},
		}},
		catalogs: []zalo.CatalogItem{{ID: "cat-1", Name: "Menu"}},
		productsByCatID: map[string][]zalo.ProductCatalogItem{
			"cat-1": {{
				ID:          "prod-1",
				CatalogID:   "cat-1",
				Name:        "Cà phê sữa",
				Price:       "35000",
				Description: "Ngon tuyệt",
				Photos:      []string{"https://cdn.zadn.vn/coffee.jpg"},
			}},
		},
	}

	db, ts := setupTestServerCustom(t, nil, false, false, stubMgr)
	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'Shop', 'imei-s', 'ua-s', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	// 1. PATCH bank account with ONLY is_default=true preserves BIN, BankName, BankNumber, HolderName.
	bankResp := doAuthedJSON(t, http.MethodPatch, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/banks/accounts/ba-1", cookie, `{"is_default":true}`)
	_ = bankResp.Body.Close()
	if bankResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH bank status=%d, want 200", bankResp.StatusCode)
	}
	if stubMgr.lastBankReq.BIN != "970436" || stubMgr.lastBankReq.BankNumber != "0011223344" ||
		stubMgr.lastBankReq.HolderName != "NGUYEN VAN A" || !stubMgr.lastBankReq.IsDefault {
		t.Fatalf("PATCH bank zeroed omitted fields: %+v", stubMgr.lastBankReq)
	}

	// 2. PATCH auto-reply with ONLY enabled=false preserves content, start_time, end_time, scope, uids.
	arResp := doAuthedJSON(t, http.MethodPatch, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/business/auto-replies/ar-1", cookie, `{"enabled":false}`)
	_ = arResp.Body.Close()
	if arResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH auto-reply toggle status=%d, want 200", arResp.StatusCode)
	}
	if stubMgr.lastAutoReply.Content != "Em đang bận, sẽ phản hồi sớm ạ" || stubMgr.lastAutoReply.Enable ||
		stubMgr.lastAutoReply.StartTime != 1000 || stubMgr.lastAutoReply.EndTime != 2000 || len(stubMgr.lastAutoReply.UIDs) != 1 {
		t.Fatalf("PATCH auto-reply lost omitted fields: %+v", stubMgr.lastAutoReply)
	}

	// 3. PATCH product with ONLY price preserves catalog_id, name, description, photos.
	prodResp := doAuthedJSON(t, http.MethodPatch, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/business/products/prod-1", cookie, `{"price":"40000"}`)
	_ = prodResp.Body.Close()
	if prodResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH product price-only status=%d, want 200", prodResp.StatusCode)
	}
	if stubMgr.lastProductReq.CatalogID != "cat-1" || stubMgr.lastProductReq.Name != "Cà phê sữa" ||
		stubMgr.lastProductReq.Price != "40000" || stubMgr.lastProductReq.Description != "Ngon tuyệt" ||
		len(stubMgr.lastProductReq.Photos) != 1 || stubMgr.lastProductReq.Photos[0] != "https://cdn.zadn.vn/coffee.jpg" {
		t.Fatalf("PATCH product zeroed omitted fields: %+v", stubMgr.lastProductReq)
	}
}

func TestQuoteAuthorResolutionAndOutboundPersistence(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)
	cookie := setupAuthedTestSession(t, ts.URL)

	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'u-own', 'Main', 'imei-q', 'ua-q', 'connected', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	// Level 1: zalo_contacts
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, alias, updated_at)
		VALUES (?, 'u-friend', 'Friend Orig', 'Friend Display', 'Best Friend', ?)
	`, acctID, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}

	// Level 2: zalo_group_members (both thread-specific and account-wide fallback)
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_group_members (account_id, group_id, user_id, role, display_name, status, updated_at)
		VALUES
			(?, 'group-other', 'u-member', 'member', 'Other Bob', 'active', ?),
			(?, 'group-1', 'u-member', 'member', 'Group Bob', 'active', ?),
			(?, 'group-other', 'u-other-group', 'member', 'Other Group Carol', 'active', ?)
	`, acctID, now-10, acctID, now, acctID, now); err != nil {
		t.Fatalf("seed group members: %v", err)
	}

	// Level 3: zalo_conversations (thread_type='user')
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, updated_at)
		VALUES (?, 'u-conv', 'user', 'DM Dave', ?)
	`, acctID, now); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}

	// Seed target messages (self quotes, cli_msg_id quote, non-friend message-only quote)
	seedMsg := func(id, threadID, zID, cliID, senderUID, senderName string, isSelf int, text, replyTo, replyQuoteJSON string, sentAt int64) {
		t.Helper()
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (
				id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
				msg_type, content_text, is_self, sent_at, created_at, reply_to_msg_id, reply_quote_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, 'text', ?, ?, ?, ?, ?, ?)
		`, id, acctID, threadID, zID, cliID, senderUID, senderName, text, isSelf, sentAt, now, replyTo, replyQuoteJSON); err != nil {
			t.Fatalf("seed message %s: %v", id, err)
		}
	}

	baseTs := now * 1000
	seedMsg("m-self-1", "group-1", "z-self-1", "cli-self-1", "u-own", "Owner", 1, "My first message", "", "{}", baseTs+1)
	seedMsg("m-msg-only", "group-1", "z-msg-only", "", "u-msg-only", "Msg Eve", 0, "From Eve", "", "{}", baseTs+2)
	seedMsg("m-member-src", "group-1", "z-member-src", "", "u-member", "", 0, "From Group Bob", "", "{}", baseTs+3)

	// Incoming messages with various quote states to resolve in loadThreadMessagesPageDTO
	seedMsg("m-q-self", "group-1", "z-q-self", "", "u-friend", "Friend", 0, "Reply to self", "z-self-1",
		`{"msg_id":"z-self-1","sender_uid":"self","sender_name":"Owner","text":"My first message"}`, baseTs+10)
	seedMsg("m-q-ownuid", "group-1", "z-q-ownuid", "", "u-friend", "Friend", 0, "Reply to ownUID", "z-self-1",
		`{"msg_id":"z-self-1","sender_uid":"u-own","sender_name":"Owner","text":"My first message"}`, baseTs+11)
	seedMsg("m-q-member", "group-1", "z-q-member", "", "u-friend", "Friend", 0, "Reply to member", "z-member-src",
		`{"msg_id":"z-member-src","sender_uid":"u-member","text":"From Group Bob"}`, baseTs+12)
	seedMsg("m-q-othergrp", "group-1", "z-q-othergrp", "", "u-friend", "Friend", 0, "Reply to other grp", "z-other-grp",
		`{"msg_id":"z-other-grp","sender_uid":"u-other-group","text":"Hi"}`, baseTs+13)
	seedMsg("m-q-conv", "group-1", "z-q-conv", "", "u-friend", "Friend", 0, "Reply to conv", "z-conv",
		`{"msg_id":"z-conv","sender_uid":"u-conv","text":"DM"}`, baseTs+14)
	seedMsg("m-q-msgonly", "group-1", "z-q-msgonly", "", "u-friend", "Friend", 0, "Reply to msg only", "z-msg-only",
		`{"msg_id":"z-msg-only","sender_uid":"u-msg-only","text":"From Eve"}`, baseTs+15)

	resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/"+acctID+"/group-1/messages?limit=20", cookie, "")
	var msgList struct {
		Messages []struct {
			ID         string         `json:"id"`
			ReplyQuote map[string]any `json:"reply_quote"`
		} `json:"messages"`
	}
	if err := json.UnmarshalRead(resp.Body, &msgList); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode messages: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET messages status=%d, want 200", resp.StatusCode)
	}

	byID := make(map[string]map[string]any, len(msgList.Messages))
	for _, m := range msgList.Messages {
		byID[m.ID] = m.ReplyQuote
	}

	// Self-quote & ownUID quote must set is_self=true and strip "Owner".
	for _, id := range []string{"m-q-self", "m-q-ownuid"} {
		rq := byID[id]
		if rq == nil || rq["is_self"] != true {
			t.Fatalf("%s expected reply_quote.is_self=true, got %+v", id, rq)
		}
		if _, hasOwner := rq["sender_name"]; hasOwner {
			t.Fatalf("%s expected Owner stripped from reply_quote.sender_name, got %+v", id, rq)
		}
	}

	// 4-level fallback checks: group_id priority -> account-wide group member -> conversation -> messages.
	if got := byID["m-q-member"]["sender_name"]; got != "Group Bob" {
		t.Fatalf("m-q-member sender_name = %v, want Group Bob", got)
	}
	if got := byID["m-q-othergrp"]["sender_name"]; got != "Other Group Carol" {
		t.Fatalf("m-q-othergrp sender_name = %v, want Other Group Carol", got)
	}
	if got := byID["m-q-conv"]["sender_name"]; got != "DM Dave" {
		t.Fatalf("m-q-conv sender_name = %v, want DM Dave", got)
	}
	if got := byID["m-q-msgonly"]["sender_name"]; got != "Msg Eve" {
		t.Fatalf("m-q-msgonly sender_name = %v, want Msg Eve", got)
	}

	// Test persistAndBroadcastOutboundMessageWithClientID via internal Server instance:
	// Build a minimal server backed by the same DB? We already have ts; test via POST or direct?
	// Let's verify via Server directly for persistAndBroadcastOutboundMessageWithClientID with cli_msg_id & non-friend quote.
	masterKey := bytes.Repeat([]byte{0x77}, 32)
	vault, _ := storage.NewVault(db, masterKey)
	authSvc, _ := auth.NewService(t.Context(), db, auth.Options{RequireSetupCode: false, SetupOutput: io.Discard})
	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, nil, nil)
	appQ, _ := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
	reg, _ := ai.NewRegistry(t.Context(), db, vault, "")
	wsHub := NewWSHub(slog.New(slog.DiscardHandler))
	agent, _ := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, nil, nil, nil, nil, ai.AgentConfig{EventSink: wsHub.Broadcast})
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
		StaticFS:  fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html><body></body></html>`)}},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	t.Cleanup(srv.Close)

	// 1. Outbound quote matching cli_msg_id of a self message: persists is_self=true without "Owner".
	selfOutDTO := srv.persistAndBroadcastOutboundMessageWithClientID(
		t.Context(), acctID, "group-1", "group", "z-out-1", "c-out-1", "text", "Noted!", "cli-self-1",
		nil, nil, nil, 0, 0, false,
	)
	selfRQ, _ := selfOutDTO["reply_quote"].(map[string]any)
	if selfRQ == nil || selfRQ["is_self"] != true {
		t.Fatalf("outbound self quote expected is_self=true, got %+v", selfOutDTO["reply_quote"])
	}
	if _, hasOwner := selfRQ["sender_name"]; hasOwner {
		t.Fatalf("outbound self quote expected Owner suppressed, got %+v", selfRQ)
	}
	var persistedRQ string
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT reply_quote_json FROM messages WHERE account_id = ? AND zalo_msg_id = 'z-out-1'
	`, acctID).Scan(&persistedRQ); err != nil {
		t.Fatalf("query persisted outbound quote: %v", err)
	}
	if !strings.Contains(persistedRQ, `"is_self":true`) || strings.Contains(persistedRQ, `"Owner"`) {
		t.Fatalf("unexpected persisted reply_quote_json: %s", persistedRQ)
	}

	// 2. Outbound quote of non-friend group member whose message row had empty sender_name resolves "Group Bob".
	memOutDTO := srv.persistAndBroadcastOutboundMessageWithClientID(
		t.Context(), acctID, "group-1", "group", "z-out-2", "c-out-2", "text", "Hi Bob!", "z-member-src",
		nil, nil, nil, 0, 0, false,
	)
	memRQ, _ := memOutDTO["reply_quote"].(map[string]any)
	if memRQ == nil || memRQ["sender_name"] != "Group Bob" {
		t.Fatalf("outbound member quote expected sender_name='Group Bob', got %+v", memOutDTO["reply_quote"])
	}
}
