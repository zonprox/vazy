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
