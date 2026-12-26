package challenger_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"github.com/coder/websocket"
	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	"github.com/ncruces/go-sqlite3/ext/vec1"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/policy"
	"vazy/internal/server"
	"vazy/internal/storage"
	"vazy/internal/task"
)

func setupChallengerAdminSession(t *testing.T, client *http.Client, baseURL, username string) *http.Cookie {
	t.Helper()
	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/api/v1/setup/admin",
		strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"ChallengerPass#2026!","display_name":"Admin","preferred_locale":"en"}`, username)))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := client.Do(setupReq)
	if err != nil {
		t.Fatalf("setup admin: %v", err)
	}
	cookies := setupResp.Cookies()
	_ = setupResp.Body.Close()
	if setupResp.StatusCode == http.StatusCreated && len(cookies) > 0 {
		return cookies[0]
	}

	loginReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/api/v1/auth/login",
		strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"ChallengerPass#2026!"}`, username)))
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := client.Do(loginReq)
	if err != nil {
		t.Fatalf("login admin: %v", err)
	}
	defer func() { _ = loginResp.Body.Close() }()
	if loginResp.StatusCode != http.StatusOK || len(loginResp.Cookies()) == 0 {
		t.Fatalf("login failed: status=%d cookies=%d", loginResp.StatusCode, len(loginResp.Cookies()))
	}
	return loginResp.Cookies()[0]
}

type sseFrame struct {
	event   string
	id      string
	data    string
	comment string
}

func startSSEReader(t *testing.T, body io.Reader) (<-chan sseFrame, <-chan error) {
	t.Helper()
	frames := make(chan sseFrame, 2048)
	errCh := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		var cur sseFrame
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if cur.event != "" || cur.id != "" || cur.data != "" || cur.comment != "" {
					frames <- cur
					cur = sseFrame{}
				}
				continue
			}
			switch {
			case strings.HasPrefix(line, ":"):
				cur.comment = strings.TrimSpace(strings.TrimPrefix(line, ":"))
			case strings.HasPrefix(line, "event:"):
				cur.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "id:"):
				cur.id = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
			case strings.HasPrefix(line, "data:"):
				cur.data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		}
		errCh <- scanner.Err()
	}()
	return frames, errCh
}

func TestChallengerRealtimeBrokerBoundariesSlowClientsAndShutdown(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "rt-challenger.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := testMasterKey(23)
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
	wsHub := server.NewWSHub(slog.New(slog.DiscardHandler))
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, nil, nil, nil, nil, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}
	srv, err := server.New(server.Dependencies{
		Config: config.Config{
			ListenAddr:     "127.0.0.1:0",
			MasterKey:      masterKey,
			AllowedOrigins: []string{"https://vazy.example.com"},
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
		StaticFS: fstest.MapFS{
			"index.html": {Data: []byte("<!doctype html><html><body>vazy</body></html>")},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}

	runCtx, runCancel := context.WithCancel(t.Context())
	defer runCancel()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		BaseContext:       func(net.Listener) context.Context { return runCtx },
		ReadHeaderTimeout: 5 * time.Second,
	}
	httpSrv.RegisterOnShutdown(srv.Close)
	srvDone := make(chan error, 1)
	go func() {
		srvDone <- httpSrv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = httpSrv.Close()
		srv.Close()
		if srvErr := <-srvDone; srvErr != nil && !errors.Is(srvErr, http.ErrServerClosed) {
			t.Errorf("httpSrv.Serve: %v", srvErr)
		}
	})

	baseURL := "http://" + ln.Addr().String()
	wsBaseURL := "ws://" + ln.Addr().String() + "/api/v1/events"
	client := &http.Client{Timeout: 90 * time.Second}
	sseClient := &http.Client{}

	cookieA := setupChallengerAdminSession(t, client, baseURL, "admin")
	cookieB := setupChallengerAdminSession(t, client, baseURL, "admin")

	// Broadcast 1050 events -> ring holds 27..1050 (oldestSeq=27, latestSeq=1050).
	for i := 1; i <= 1050; i++ {
		wsHub.Broadcast(ai.RealtimeEvent{
			Type:      "zalo.message",
			AccountID: "acc-rt",
			Payload:   map[string]any{"n": i},
		})
	}
	epoch := wsHub.Broker().Epoch()
	if got := wsHub.Broker().LatestSeq(); got != 1050 {
		t.Fatalf("LatestSeq=%d, want 1050", got)
	}

	readFrameTimeout := func(ch <-chan sseFrame) sseFrame {
		t.Helper()
		select {
		case f := <-ch:
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for SSE frame")
			return sseFrame{}
		}
	}

	// 1a. Exact boundary: after_seq == oldestSeq - 1 (26) via SSE -> replays 27..1050 without resync.
	reqExact, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/api/v1/events/stream?after_seq=26&epoch="+epoch, nil)
	reqExact.AddCookie(cookieA)
	reqExact.Header.Set("Origin", "https://vazy.example.com")
	respExact, err := sseClient.Do(reqExact)
	if err != nil {
		t.Fatalf("SSE after_seq=26: %v", err)
	}
	framesExact, _ := startSSEReader(t, respExact.Body)
	if f := readFrameTimeout(framesExact); f.event != "ready" {
		t.Fatalf("expected ready first, got %+v", f)
	}
	for wantSeq := uint64(27); wantSeq <= 1050; wantSeq++ {
		f := readFrameTimeout(framesExact)
		var ev server.RealtimeWireEvent
		if err := json.Unmarshal([]byte(f.data), &ev); err != nil {
			t.Fatalf("unmarshal frame seq=%d: %v", wantSeq, err)
		}
		if ev.Type == "system.resync_required" {
			t.Fatalf("unexpected resync_required at after_seq=oldestSeq-1 (26): %s", f.data)
		}
		if ev.Seq != wantSeq {
			t.Fatalf("got seq=%d, want %d", ev.Seq, wantSeq)
		}
	}
	_ = respExact.Body.Close()

	// 1b. Exact boundary: after_seq == oldestSeq - 2 (25) via SSE -> system.resync_required (buffer_overflow).
	reqOver, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/api/v1/events/stream?after_seq=25&epoch="+epoch, nil)
	reqOver.AddCookie(cookieA)
	reqOver.Header.Set("Origin", "https://vazy.example.com")
	respOver, err := sseClient.Do(reqOver)
	if err != nil {
		t.Fatalf("SSE after_seq=25: %v", err)
	}
	framesOver, _ := startSSEReader(t, respOver.Body)
	_ = readFrameTimeout(framesOver) // ready
	fOver := readFrameTimeout(framesOver)
	var evOver server.RealtimeWireEvent
	if err := json.Unmarshal([]byte(fOver.data), &evOver); err != nil {
		t.Fatalf("unmarshal overflow frame: %v", err)
	}
	if evOver.Type != "system.resync_required" || evOver.Payload["reason"] != "buffer_overflow" {
		t.Fatalf("after_seq=oldestSeq-2 expected buffer_overflow resync, got %+v", evOver)
	}
	if gotOldest, _ := evOver.Payload["oldest_seq"].(float64); gotOldest != 27 {
		t.Fatalf("oldest_seq=%v, want 27", evOver.Payload["oldest_seq"])
	}
	_ = respOver.Body.Close()

	// 1c. Exact boundary: after_seq == latestSeq (1050) via WS -> ws.connected then 0 replay frames, receives next live 1051.
	hdrA := http.Header{"Origin": {"https://vazy.example.com"}, "Cookie": {cookieA.Name + "=" + cookieA.Value}}
	wsLatest, rLatest, err := websocket.Dial(t.Context(), wsBaseURL+"?after_seq=1050&epoch="+epoch, &websocket.DialOptions{HTTPHeader: hdrA})
	if rLatest != nil && rLatest.Body != nil {
		_ = rLatest.Body.Close()
	}
	if err != nil {
		t.Fatalf("WS after_seq=1050 dial: %v", err)
	}
	_, rawHello, err := wsLatest.Read(t.Context())
	if err != nil {
		t.Fatalf("WS read hello: %v", err)
	}
	var helloEv server.RealtimeWireEvent
	if err := json.Unmarshal(rawHello, &helloEv); err != nil || helloEv.Type != "ws.connected" {
		t.Fatalf("expected ws.connected, got %s", string(rawHello))
	}
	wsHub.Broadcast(ai.RealtimeEvent{Type: "zalo.message", AccountID: "acc-rt", Payload: map[string]any{"n": 1051}})
	_, rawNext, err := wsLatest.Read(t.Context())
	if err != nil {
		t.Fatalf("WS read live 1051: %v", err)
	}
	var ev1051 server.RealtimeWireEvent
	if err := json.Unmarshal(rawNext, &ev1051); err != nil || ev1051.Seq != 1051 {
		t.Fatalf("expected seq 1051 right after after_seq=latestSeq, got %s", string(rawNext))
	}
	_ = wsLatest.Close(websocket.StatusNormalClosure, "done")

	// 1d. Exact boundary: after_seq > latestSeq (1052 > 1051) -> system.resync_required (server_restarted).
	wsAhead, rAhead, err := websocket.Dial(t.Context(), wsBaseURL+"?after_seq=1052&epoch="+epoch, &websocket.DialOptions{HTTPHeader: hdrA})
	if rAhead != nil && rAhead.Body != nil {
		_ = rAhead.Body.Close()
	}
	if err != nil {
		t.Fatalf("WS after_seq=1052 dial: %v", err)
	}
	_, rawAheadHello, err := wsAhead.Read(t.Context()) // ws.connected
	if err != nil || len(rawAheadHello) == 0 {
		t.Fatalf("WS read ahead hello: %v", err)
	}
	_, rawAhead, err := wsAhead.Read(t.Context())
	if err != nil {
		t.Fatalf("WS read ahead resync: %v", err)
	}
	var evAhead server.RealtimeWireEvent
	if err := json.Unmarshal(rawAhead, &evAhead); err != nil || evAhead.Type != "system.resync_required" || evAhead.Payload["reason"] != "server_restarted" {
		t.Fatalf("expected server_restarted for after_seq > latestSeq, got %s", string(rawAhead))
	}
	_ = wsAhead.Close(websocket.StatusNormalClosure, "done")

	// 1e. Exact boundary: after_seq=0 with oldestSeq > 1 (27) should replay buffered events without buffer_overflow,
	// and Last-Event-ID header takes precedence over ?after_seq=.
	reqZero, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/api/v1/events/stream?after_seq=25&epoch="+epoch, nil)
	reqZero.AddCookie(cookieA)
	reqZero.Header.Set("Origin", "https://vazy.example.com")
	reqZero.Header.Set("Last-Event-ID", "0")
	respZero, err := sseClient.Do(reqZero)
	if err != nil {
		t.Fatalf("SSE Last-Event-ID=0: %v", err)
	}
	framesZero, _ := startSSEReader(t, respZero.Body)
	_ = readFrameTimeout(framesZero) // ready
	fZeroFirst := readFrameTimeout(framesZero)
	var evZeroFirst server.RealtimeWireEvent
	if err := json.Unmarshal([]byte(fZeroFirst.data), &evZeroFirst); err != nil {
		t.Fatalf("unmarshal after_seq=0 first frame: %v", err)
	}
	if evZeroFirst.Type == "system.resync_required" || evZeroFirst.Seq != 28 {
		t.Fatalf("Last-Event-ID=0 expected oldest buffered seq 28 (no resync_required), got %s", fZeroFirst.data)
	}
	_ = respZero.Body.Close()

	// 2. Slow/stalled SSE + WS clients (never reading) must NOT block Broadcast or healthy subscribers.
	stalledSSEReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/api/v1/events/stream", nil)
	stalledSSEReq.AddCookie(cookieA)
	stalledSSEReq.Header.Set("Origin", "https://vazy.example.com")
	stalledSSEResp, err := sseClient.Do(stalledSSEReq)
	if err != nil {
		t.Fatalf("stalled SSE connect: %v", err)
	}
	defer func() { _ = stalledSSEResp.Body.Close() }() // never read from stalledSSEResp.Body

	stalledWS, rStalledWS, err := websocket.Dial(t.Context(), wsBaseURL, &websocket.DialOptions{HTTPHeader: hdrA})
	if rStalledWS != nil && rStalledWS.Body != nil {
		_ = rStalledWS.Body.Close()
	}
	if err != nil {
		t.Fatalf("stalled WS dial: %v", err)
	}
	defer func() { _ = stalledWS.CloseNow() }() // never read from stalledWS

	// Healthy session B SSE & WS clients.
	hdrB := http.Header{"Origin": {"https://vazy.example.com"}, "Cookie": {cookieB.Name + "=" + cookieB.Value}}
	healthySSEReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/api/v1/events/stream", nil)
	healthySSEReq.AddCookie(cookieB)
	healthySSEReq.Header.Set("Origin", "https://vazy.example.com")
	healthySSEResp, err := sseClient.Do(healthySSEReq)
	if err != nil {
		t.Fatalf("healthy SSE connect: %v", err)
	}
	defer func() { _ = healthySSEResp.Body.Close() }()
	healthySSEFrames, healthySSEErr := startSSEReader(t, healthySSEResp.Body)
	if f := readFrameTimeout(healthySSEFrames); f.event != "ready" {
		t.Fatalf("healthy SSE expected ready, got %+v", f)
	}

	healthyWS, rHealthyWS, err := websocket.Dial(t.Context(), wsBaseURL, &websocket.DialOptions{HTTPHeader: hdrB})
	if rHealthyWS != nil && rHealthyWS.Body != nil {
		_ = rHealthyWS.Body.Close()
	}
	if err != nil {
		t.Fatalf("healthy WS dial: %v", err)
	}
	defer func() { _ = healthyWS.CloseNow() }()

	// Concurrent Broadcast storm across 4 goroutines (200 events) while stalled clients sit unread.
	startBroadcast := time.Now()
	var bWG sync.WaitGroup
	for g := range 4 {
		bWG.Go(func() {
			for i := range 50 {
				wsHub.Broadcast(ai.RealtimeEvent{
					Type:      "zalo.message",
					AccountID: "acc-storm",
					Payload:   map[string]any{"g": g, "i": i},
				})
			}
		})
	}
	bWG.Wait()
	if elapsed := time.Since(startBroadcast); elapsed > 2*time.Second {
		t.Fatalf("Broadcast storm took %v with stalled clients (expected non-blocking)", elapsed)
	}

	// Healthy SSE and WS clients receive live storm events cleanly.
	gotHealthySSE := 0
	deadline := time.After(3 * time.Second)
	for gotHealthySSE < 50 {
		select {
		case f := <-healthySSEFrames:
			if f.data != "" {
				gotHealthySSE++
			}
		case <-deadline:
			t.Fatalf("healthy SSE only received %d frames during broadcast storm", gotHealthySSE)
		}
	}
	_, rawHealthyWS, err := healthyWS.Read(t.Context())
	if err != nil || len(rawHealthyWS) == 0 {
		t.Fatalf("healthy WS failed to receive broadcast: %v", err)
	}

	// 3. DisconnectSession(sessionA) while concurrently broadcasting must not affect sessionB.
	// Hash cookieA using auth or trigger logout of sessionA; even simpler, POST /api/v1/auth/logout with cookieA calls DisconnectSession!
	logoutReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/api/v1/auth/logout", strings.NewReader(`{}`))
	logoutReq.AddCookie(cookieA)
	logoutReq.Header.Set("Content-Type", "application/json")
	logoutResp, err := client.Do(logoutReq)
	if err != nil {
		t.Fatalf("logout sessionA: %v", err)
	}
	_ = logoutResp.Body.Close()

	// Session B's SSE & WS remain open and receive a fresh broadcast.
	markerSeq := wsHub.Broker().LatestSeq() + 1
	wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "task.upserted",
		AccountID: "acc-b-alive",
		Payload:   map[string]any{"marker": "after-logout-A"},
	})
	foundMarkerSSE := false
	deadlineMarker := time.After(3 * time.Second)
	for !foundMarkerSSE {
		select {
		case f := <-healthySSEFrames:
			if f.id == strconv.FormatUint(markerSeq, 10) {
				foundMarkerSSE = true
			}
		case <-deadlineMarker:
			t.Fatal("sessionB SSE did not receive marker after sessionA logout")
		}
	}

	// 4. httpSrv.Shutdown must immediately cancel active SSE/WS streams via RegisterOnShutdown(srv.Close).
	shutdownStart := time.Now()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer shutdownCancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("httpSrv.Shutdown failed while SSE/WS active: %v", err)
	}
	if elapsed := time.Since(shutdownStart); elapsed > 1200*time.Millisecond {
		t.Fatalf("httpSrv.Shutdown took %v (expected immediate stream cancellation)", elapsed)
	}
	select {
	case sseErr := <-healthySSEErr:
		if sseErr != nil && !errors.Is(sseErr, io.EOF) {
			t.Logf("healthy SSE reader exited with: %v", sseErr)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("healthy SSE reader did not terminate after httpSrv.Shutdown")
	}
}

func TestChallengerInboxThreadsKeysetFiltersETagAndSubsecondDelta(t *testing.T) {
	t.Parallel()

	st := newTestStack(t, auth.Options{
		RequireSetupCode: false,
		SetupOutput:      io.Discard,
	}, nil, nil)
	cookie := setupChallengerAdminSession(t, st.ts.Client(), st.ts.URL, "admin")

	now := time.Now().UTC().Unix()
	if _, err := st.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, created_at, updated_at)
		VALUES
			('acct-a', 'self-a', 'AcctA', 'imei-a', 'ua', ?, ?),
			('acct-b', 'self-b', 'AcctB', 'imei-b', 'ua', ?, ?)
	`, now, now, now, now); err != nil {
		t.Fatalf("seed accounts: %v", err)
	}

	if _, err := st.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, is_friend, updated_at)
		VALUES
			('acct-a', 't-pin-0', 'Pin Zero', 'Pin Zero', 0, ?),
			('acct-a', 't-pin-1', 'Pin One', 'Pin One', 1, ?),
			('acct-a', 't-tie-1', 'Tie Friend', 'Tie Friend', 1, ?),
			('acct-b', 't-tie-1', 'Tie B1', 'Tie B1', 1, ?),
			('acct-a', 't-tie-2', 'Tie A2', 'Tie A2', 1, ?),
			('acct-a', 't-stranger', 'Stranger', 'Stranger', 0, ?),
			('acct-a', 't-arch', 'Archived Friend', 'Archived Friend', 1, ?),
			('acct-a', 't-hidden', 'Hidden VIP', 'Hidden VIP', 1, ?)
	`, now, now, now, now, now, now, now, now); err != nil {
		t.Fatalf("seed contacts: %v", err)
	}

	// Deterministic ordering across my_cloud -> pinned (pin_order ASC) -> regular (last_msg_at DESC, updated_at DESC, account_id ASC, thread_id ASC).
	if _, err := st.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (
			account_id, thread_id, thread_type, display_name, is_my_cloud, is_pinned, pin_order,
			is_archived, is_hidden, priority_bucket, last_msg_type, last_msg_preview, last_msg_at, updated_at
		) VALUES
			('acct-a', 't-cloud', 'user', 'My Cloud', 1, 1, 0, 0, 0, '', 'text', 'cloud', 1700000001000, 1700000001),
			('acct-a', 't-pin-0', 'user', 'Pin Zero', 0, 1, 0, 0, 0, '', 'text', 'p0', 1700000002000, 1700000002),
			('acct-a', 't-pin-1', 'user', 'Pin One', 0, 1, 1, 0, 0, '', 'text', 'p1', 1700000003000, 1700000003),
			('acct-a', 't-tie-1', 'user', 'Tie Friend', 0, 0, 0, 0, 0, '', 'text', 'tie1', 1700000010000, 1700000020),
			('acct-a', 't-tie-2', 'user', 'Tie A2', 0, 0, 0, 0, 0, '', 'text', 'tie2', 1700000010000, 1700000015),
			('acct-b', 't-tie-1', 'user', 'Tie B1', 0, 0, 0, 0, 0, '', 'text', 'tieb1', 1700000010000, 1700000015),
			('acct-a', 't-tie-3', 'user', 'Tie A3', 0, 0, 0, 0, 0, '', 'text', 'tie3', 1700000010000, 1700000015),
			('acct-a', 't-stranger', 'user', 'Stranger', 0, 0, 0, 0, 0, '', 'text', 'str', 1700000009000, 1700000009),
			('acct-a', 't-arch', 'user', 'Archived Friend', 0, 0, 0, 1, 0, '', 'text', 'arch', 1700000008000, 1700000008),
			('acct-a', 't-hidden', 'user', 'Hidden VIP', 0, 1, 0, 0, 1, 'priority', 'text', 'hid', 1700000099000, 1700000099)
	`); err != nil {
		t.Fatalf("seed conversations: %v", err)
	}
	// Note: t-tie-3 has no zalo_contacts row so it's a non-friend ('other' bucket); make it a contact friend so it sits in 'priority' for tie-break testing.
	if _, err := st.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, is_friend, updated_at)
		VALUES ('acct-a', 't-tie-3', 'Tie A3', 'Tie A3', 1, ?)
	`, now); err != nil {
		t.Fatalf("seed t-tie-3 contact: %v", err)
	}
	if _, err := st.db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_labels (account_id, label_id, text, color, conversations_json, version, updated_at)
		VALUES ('acct-a', 'lbl-1', 'Work', '#112233', '["t-pin-0","t-tie-2","t-arch","t-hidden"]', 1, ?)
	`, now); err != nil {
		t.Fatalf("seed label: %v", err)
	}

	type threadItem struct {
		AccountID        string   `json:"account_id"`
		ThreadID         string   `json:"thread_id"`
		Bucket           string   `json:"bucket"`
		PendingApprovals int      `json:"pending_approvals"`
		Labels           []string `json:"labels"`
	}
	type pageResp struct {
		Threads      []threadItem `json:"threads"`
		NextCursor   string       `json:"next_cursor"`
		HasMore      bool         `json:"has_more"`
		ServerTimeMs int64        `json:"server_time_ms"`
	}

	type respSnapshot struct {
		StatusCode int
		Header     http.Header
	}
	getPage := func(rawQuery string, ifNoneMatch string) (respSnapshot, pageResp) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, st.ts.URL+"/api/v1/inbox/threads?"+rawQuery, nil)
		req.AddCookie(cookie)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		resp, err := st.ts.Client().Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", rawQuery, err)
		}
		defer func() { _ = resp.Body.Close() }()
		var pr pageResp
		if resp.StatusCode == http.StatusOK {
			if err := json.UnmarshalRead(resp.Body, &pr); err != nil {
				t.Fatalf("decode %s: %v", rawQuery, err)
			}
		}
		return respSnapshot{StatusCode: resp.StatusCode, Header: resp.Header.Clone()}, pr
	}

	// 1. Walk ALL visible threads with limit=1 (exercises every single cursor tie-breaker & transition!).
	var gotKeys []string
	cursor := ""
	for range 20 {
		q := "limit=1"
		if cursor != "" {
			q += "&cursor=" + url.QueryEscape(cursor)
		}
		resp, pr := getPage(q, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("limit=1 status=%d", resp.StatusCode)
		}
		for _, th := range pr.Threads {
			gotKeys = append(gotKeys, th.AccountID+"/"+th.ThreadID)
		}
		if !pr.HasMore {
			break
		}
		if pr.NextCursor == "" {
			t.Fatal("has_more=true but next_cursor is empty")
		}
		cursor = pr.NextCursor
	}
	wantOrder := []string{
		"acct-a/t-cloud",
		"acct-a/t-pin-0",
		"acct-a/t-pin-1",
		"acct-a/t-tie-1",    // last_msg_at=10000, updated_at=20
		"acct-a/t-tie-2",    // last_msg_at=10000, updated_at=15, acct-a, t-tie-2
		"acct-a/t-tie-3",    // last_msg_at=10000, updated_at=15, acct-a, t-tie-3
		"acct-b/t-tie-1",    // last_msg_at=10000, updated_at=15, acct-b, t-tie-1
		"acct-a/t-stranger", // last_msg_at=9000
		"acct-a/t-arch",     // last_msg_at=8000
	}
	if !slices.Equal(gotKeys, wantOrder) {
		t.Fatalf("limit=1 keyset cursor traversal:\n got:  %v\n want: %v", gotKeys, wantOrder)
	}

	// 2. filter=priority & label_id=lbl-1 across limit=1 pages:
	// - t-hidden MUST NOT appear (is_hidden=1)
	// - t-arch MUST NOT appear (archived with priority_bucket='' -> 'other')
	// - t-pin-0 (pinned non-friend -> 'priority') and t-tie-2 (friend -> 'priority') MUST appear.
	var prioLabeled []string
	cursor = ""
	for range 10 {
		q := "filter=priority&label_id=lbl-1&limit=1"
		if cursor != "" {
			q += "&cursor=" + url.QueryEscape(cursor)
		}
		_, pr := getPage(q, "")
		for _, th := range pr.Threads {
			prioLabeled = append(prioLabeled, th.ThreadID)
		}
		if !pr.HasMore {
			break
		}
		cursor = pr.NextCursor
	}
	if !slices.Equal(prioLabeled, []string{"t-pin-0", "t-tie-2"}) {
		t.Fatalf("filter=priority&label_id=lbl-1 got %v, want [t-pin-0 t-tie-2]", prioLabeled)
	}

	// filter=other must include t-stranger (non-friend regular) and t-arch (archived), and NOT t-pin-0 (pinned non-friend) or t-hidden.
	_, otherPR := getPage("filter=other&limit=50", "")
	otherIDs := make([]string, len(otherPR.Threads))
	for i, th := range otherPR.Threads {
		otherIDs[i] = th.ThreadID
	}
	if !slices.Equal(otherIDs, []string{"t-stranger", "t-arch"}) {
		t.Fatalf("filter=other got %v, want [t-stranger t-arch]", otherIDs)
	}

	// 3. ETag invalidation on approval creation and label mutation.
	resp1, pr1 := getPage("account_id=acct-a&limit=10", "")
	etag1 := resp1.Header.Get("ETag")
	if etag1 == "" || len(pr1.Threads) == 0 {
		t.Fatalf("expected non-empty ETag and threads")
	}
	resp304, _ := getPage("account_id=acct-a&limit=10", etag1)
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", resp304.StatusCode)
	}

	// Insert pending approval -> ETag must invalidate.
	if _, err := st.db.SQL().ExecContext(t.Context(), `
		INSERT INTO approval_queue (
			id, short_code, account_id, thread_id, action_type, canonical_payload_json,
			action_digest, idempotency_key, status, expires_at, created_at
		) VALUES (?, 'AB12', 'acct-a', 't-tie-1', 'send_reply', '{}', 'dig', 'idem-1', 'pending', ?, ?)
	`, uuid.NewV7().String(), now+3600, now); err != nil {
		t.Fatalf("insert approval: %v", err)
	}
	respAfterApp, prAfterApp := getPage("account_id=acct-a&limit=10", etag1)
	if respAfterApp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after approval created, got %d", respAfterApp.StatusCode)
	}
	etag2 := respAfterApp.Header.Get("ETag")
	if etag2 == etag1 {
		t.Fatal("ETag did not invalidate after approval_queue insert")
	}
	_ = prAfterApp

	// Mutate label -> ETag must invalidate again.
	if _, err := st.db.SQL().ExecContext(t.Context(), `
		UPDATE zalo_labels SET conversations_json = '["t-pin-0"]', version = 2 WHERE account_id = 'acct-a' AND label_id = 'lbl-1'
	`); err != nil {
		t.Fatalf("update label: %v", err)
	}
	respAfterLbl, _ := getPage("account_id=acct-a&limit=10", etag2)
	if respAfterLbl.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after label mutation, got %d", respAfterLbl.StatusCode)
	}
	if respAfterLbl.Header.Get("ETag") == etag2 {
		t.Fatal("ETag did not invalidate after label change")
	}

	// 4. MediaProxySigner 1-hour bucket roll changes signed avatar URL (and thus ETag).
	signer, err := server.NewMediaProxySigner(testMasterKey(99))
	if err != nil {
		t.Fatalf("NewMediaProxySigner: %v", err)
	}
	baseT := time.Unix(1700002800, 0).UTC() // exact 3600s multiple? 1700002800 / 3600 = 472223.0
	signer.SetNowFunc(func() time.Time { return baseT.Add(3599 * time.Second) })
	uBeforeRoll := signer.SignURL("acct-a", "https://cdn.zadn.vn/avatar.jpg", false)
	signer.SetNowFunc(func() time.Time { return baseT.Add(3600 * time.Second) })
	uAfterRoll := signer.SignURL("acct-a", "https://cdn.zadn.vn/avatar.jpg", false)
	if uBeforeRoll == uAfterRoll {
		t.Fatalf("expected signed URL to change on 1h bucket roll, got identical %q", uBeforeRoll)
	}

	// 5. Probe sub-second delta bug in updated_after:
	// server_time_ms is in milliseconds (e.g. sec*1000 + 500), while zalo_conversations.updated_at is Unix seconds.
	// If a thread is updated in the same Unix second AFTER server_time_ms, updated_after=<server_time_ms>
	// computes `zc.updated_at * 1000 > server_time_ms` which evaluates `sec*1000 > sec*1000 + 500` == FALSE!
	t.Run("updated_after_subsecond_window", func(t *testing.T) {
		_, initial := getPage("account_id=acct-a&limit=50", "")
		serverSec := initial.ServerTimeMs / 1000
		subMs := initial.ServerTimeMs % 1000
		// Simulate updating a thread's metadata in the same Unix second (updated_at = serverSec).
		// Wait until we're sure server_time_ms had sub-ms > 0, or force updated_at = initial.ServerTimeMs/1000.
		if subMs == 0 {
			// Still exact boundary: updated_at*1000 == server_time_ms, strict > also misses it!
			t.Logf("server_time_ms=%d aligned on exact second boundary", initial.ServerTimeMs)
		}
		if _, err := st.db.SQL().ExecContext(t.Context(), `
			UPDATE zalo_conversations SET mute_until = 999999, updated_at = ?
			WHERE account_id = 'acct-a' AND thread_id = 't-tie-2'
		`, serverSec); err != nil {
			t.Fatalf("update mute_until: %v", err)
		}
		_, deltaPR := getPage(fmt.Sprintf("account_id=acct-a&updated_after=%d", initial.ServerTimeMs), "")
		found := false
		for _, th := range deltaPR.Threads {
			if th.ThreadID == "t-tie-2" {
				found = true
			}
		}
		if !found {
			t.Fatalf("BUG REPRODUCED: thread updated at updated_at=%ds (same second as server_time_ms=%dms) was MISSED by updated_after=%d because query checks `zc.updated_at * 1000 > ?`", serverSec, initial.ServerTimeMs, initial.ServerTimeMs)
		}
	})
}

func TestChallengerMediaBlobAndProxySecurityAndRange(t *testing.T) {
	t.Parallel()

	mediaDir := t.TempDir()
	db, mv, ts, cookie, acctA := openChallengerAntiRecallServer(t, mediaDir)
	now := time.Now().Unix()

	acctB := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, zalo_uid, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'AcctB', 'uid-b', 'imei-b', 'ua-b', 'connected', 1, ?, ?)
	`, acctB, now, now); err != nil {
		t.Fatalf("insert acctB: %v", err)
	}

	insertBlob := func(accountID, mimeType, originURL string, data []byte) (string, string) {
		t.Helper()
		sealed, err := mv.SealStream(t.Context(), accountID, bytes.NewReader(data))
		if err != nil {
			t.Fatalf("SealStream: %v", err)
		}
		blobID := uuid.NewV7().String()
		sum := sha256.Sum256([]byte(originURL + "|" + blobID))
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO media_blobs (
				id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type,
				byte_size, storage_backend, storage_key, status, pinned_recall, created_at
			) VALUES (?, ?, ?, ?, ?, 'file', ?, ?, 'local', ?, 'stored', 1, ?)
		`, blobID, accountID, sealed.SHA256, hex.EncodeToString(sum[:]), originURL, mimeType, sealed.PlaintextSize, sealed.StorageKey, now); err != nil {
			t.Fatalf("insert media_blob: %v", err)
		}
		return blobID, sealed.StorageKey
	}

	pngPayload := []byte("\x89PNG\r\n\x1a\n0123456789abcdef")
	pngBlobID, _ := insertBlob(acctA, "image/png", "https://cdn.zadn.vn/pic.png", pngPayload)
	svgBlobID, _ := insertBlob(acctA, "image/svg+xml", `https://cdn.zadn.vn/evil";filename="xss.svg`, []byte(`<svg onload="alert(1)"></svg>`))
	htmlBlobID, _ := insertBlob(acctA, "text/html", "https://cdn.zadn.vn/phish.html", []byte(`<!doctype html><script>alert(1)</script>`))
	htmlCharsetBlobID, _ := insertBlob(acctA, "text/html; charset=utf-8", "https://cdn.zadn.vn/charset.html", []byte(`<h1>x</h1>`))
	corruptBlobID, corruptKey := insertBlob(acctA, "image/png", "https://cdn.zadn.vn/corrupt.png", []byte("valid-before-corrupt"))
	missingBlobID, missingKey := insertBlob(acctA, "image/png", "https://cdn.zadn.vn/missing.png", []byte("will-delete-file"))

	// Corrupt one blob file on disk and delete another.
	if err := mv.Backend().Put(t.Context(), corruptKey, bytes.NewReader([]byte("corrupt-header-data")), 19); err != nil {
		t.Fatalf("overwrite corrupt blob: %v", err)
	}
	if err := mv.Backend().Delete(t.Context(), missingKey); err != nil {
		t.Fatalf("delete missing blob: %v", err)
	}

	type blobSnapshot struct {
		StatusCode int
		Header     http.Header
	}
	doBlobGet := func(acct, blobPath, rangeHdr, ifNoneMatch string) (blobSnapshot, []byte) {
		t.Helper()
		client := &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acct+"/media/blob/"+blobPath, nil)
		req.AddCookie(cookie)
		if rangeHdr != "" {
			req.Header.Set("Range", rangeHdr)
		}
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET blob %s: %v", blobPath, err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return blobSnapshot{StatusCode: resp.StatusCode, Header: resp.Header.Clone()}, body
	}

	// 1. Path traversal & empty/whitespace blob_id probes.
	for _, badPath := range []string{
		"../../etc/passwd",
		"%2e%2e%2f%2e%2e%2fetc%2fpasswd",
		"..%2fsecret",
		"%20",
		"nonexistent-blob-id",
	} {
		resp, _ := doBlobGet(acctA, badPath, "", "")
		if resp.StatusCode == http.StatusOK || resp.StatusCode >= 500 {
			t.Fatalf("path traversal/bad blob_id %q returned unsafe status %d", badPath, resp.StatusCode)
		}
	}

	// 2. Cross-account isolation on /media/blob/{blob_id}.
	if resp, _ := doBlobGet(acctB, pngBlobID, "", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-account blob fetch status=%d, want 404", resp.StatusCode)
	}

	// 3. Range boundaries & ETag 304 on /media/blob/{blob_id}.
	respFull, bodyFull := doBlobGet(acctA, pngBlobID, "", "")
	if respFull.StatusCode != http.StatusOK || !bytes.Equal(bodyFull, pngPayload) {
		t.Fatalf("full blob fetch failed: status=%d len=%d", respFull.StatusCode, len(bodyFull))
	}
	etag := respFull.Header.Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag on /media/blob")
	}
	resp304, _ := doBlobGet(acctA, pngBlobID, "", etag)
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match status=%d, want 304", resp304.StatusCode)
	}
	if resp304.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("304 missing X-Content-Type-Options: nosniff")
	}

	respPart, bodyPart := doBlobGet(acctA, pngBlobID, "bytes=0-3", "")
	if respPart.StatusCode != http.StatusPartialContent || !bytes.Equal(bodyPart, pngPayload[:4]) {
		t.Fatalf("partial blob fetch failed: status=%d body=%q", respPart.StatusCode, bodyPart)
	}
	resp416, _ := doBlobGet(acctA, pngBlobID, "bytes=9999-10000", "")
	if resp416.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("OOB Range status=%d, want 416", resp416.StatusCode)
	}
	if gotCR := resp416.Header.Get("Content-Range"); gotCR != fmt.Sprintf("bytes */%d", len(pngPayload)) {
		t.Fatalf("416 Content-Range=%q, want bytes */%d", gotCR, len(pngPayload))
	}
	resp400, _ := doBlobGet(acctA, pngBlobID, "bytes=10-5", "")
	if resp400.StatusCode != http.StatusBadRequest {
		t.Fatalf("inverted Range status=%d, want 400", resp400.StatusCode)
	}

	// 4. Corrupt and missing blobs on disk.
	if resp, body := doBlobGet(acctA, corruptBlobID, "", ""); resp.StatusCode != http.StatusBadGateway || bytes.Contains(body, []byte("valid-before-corrupt")) {
		t.Fatalf("corrupt blob status=%d body=%q", resp.StatusCode, body)
	}
	if resp, _ := doBlobGet(acctA, missingBlobID, "", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing blob status=%d, want 404", resp.StatusCode)
	}

	// 5. SVG & HTML XSS safety on /media/blob/{blob_id} (including ?static=1 attempt) and /media/proxy (with dl=false).
	signer, err := server.NewMediaProxySigner(testMasterKey(77))
	if err != nil {
		t.Fatalf("NewMediaProxySigner: %v", err)
	}
	assertAttachmentXSSSafe := func(label string, status int, hdr http.Header) {
		t.Helper()
		if status != http.StatusOK {
			t.Fatalf("%s: status=%d, want 200", label, status)
		}
		cd := hdr.Get("Content-Disposition")
		if !strings.HasPrefix(cd, "attachment;") {
			t.Fatalf("%s: expected Content-Disposition attachment, got %q", label, cd)
		}
		csp := hdr.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "sandbox") {
			t.Fatalf("%s: expected sandboxed CSP, got %q", label, csp)
		}
		if nosniff := hdr.Get("X-Content-Type-Options"); nosniff != "nosniff" {
			t.Fatalf("%s: X-Content-Type-Options=%q", label, nosniff)
		}
	}

	for _, tc := range []struct {
		name   string
		blobID string
		query  string
		origin string
	}{
		{"blob_svg", svgBlobID, "", `https://cdn.zadn.vn/evil";filename="xss.svg`},
		{"blob_svg_static", svgBlobID, "?static=1", `https://cdn.zadn.vn/evil";filename="xss.svg`},
		{"blob_html", htmlBlobID, "", "https://cdn.zadn.vn/phish.html"},
	} {
		resp, _ := doBlobGet(acctA, tc.blobID+tc.query, "", "")
		assertAttachmentXSSSafe(tc.name, resp.StatusCode, resp.Header)

		proxyURL := signer.SignURLWithOptions(acctA, tc.origin, tc.blobID, "", false, 0)
		pReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+proxyURL, nil)
		pReq.AddCookie(cookie)
		pResp, err := ts.Client().Do(pReq)
		if err != nil {
			t.Fatalf("proxy %s: %v", tc.name, err)
		}
		_ = pResp.Body.Close()
		assertAttachmentXSSSafe("proxy_"+tc.name, pResp.StatusCode, pResp.Header)
	}

	// MIME with charset parameter fails closed (415) rather than serving inline HTML.
	if resp, _ := doBlobGet(acctA, htmlCharsetBlobID, "", ""); resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("text/html; charset=utf-8 status=%d, want 415", resp.StatusCode)
	}
}

func TestChallengerMigrationV3IdempotencyAndEdgeCases(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "v3-edge.db")

	// Open raw SQLite and apply v1+v2 schema (extracted from an initial storage.Open or hand-built v2).
	// Wait: storage.migrations is unexported, so let's open a fresh DB, inspect its v1/v2 DDL or use sqlite_master?
	// No! Dropping last_msg_type and deleting version 3 from schema_migrations on a fresh DB cleanly creates an exact pre-v3 schema!
	seedDB, err := storage.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("initial storage.Open: %v", err)
	}
	if err := seedDB.Close(); err != nil {
		t.Fatalf("close seedDB: %v", err)
	}

	// Downgrade schema_migrations back to v2 and drop v3 column/index via raw driver.
	dsn := "file:" + dbPath + "?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)"
	rawDB, err := driver.Open(dsn, func(conn *sqlite3.Conn) error {
		return errors.Join(fts5.Register(conn), vec1.Register(conn))
	})
	if err != nil {
		t.Fatalf("driver.Open: %v", err)
	}
	for _, stmt := range []string{
		`DROP INDEX IF EXISTS idx_zalo_conv_inbox_cursor`,
		`ALTER TABLE zalo_conversations DROP COLUMN last_msg_type`,
		`DELETE FROM schema_migrations WHERE version >= 3`,
	} {
		if _, err := rawDB.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("downgrade %q: %v", stmt, err)
		}
	}

	now := time.Now().Unix()
	acctID := uuid.NewV7().String()
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'V3Edge', 'imei', 'ua', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_preview, last_msg_at, updated_at)
		VALUES
			(?, 't-corrupt-sender', 'user', '   ', '', 0, ?),
			(?, 't-del-recalled', 'user', 't-del-recalled', '', 0, ?),
			(?, 't-only-deleted', 'user', 'Keep Name', '', 0, ?),
			(?, 't-recalled-latest', 'user', 'Recalled Thread', '', 0, ?)
	`, acctID, now, acctID, now, acctID, now, acctID, now); err != nil {
		t.Fatalf("insert convs: %v", err)
	}

	// Edge messages:
	// - t-corrupt-sender: newest has whitespace sender_name, next has self=1, older has real sender_name='Real Sender', plus latest is chat.undo and older is chat.video.
	// - t-del-recalled: latest is deleted (is_deleted_local=1), next is chat.reaction, older visible is chat.sticker.
	// - t-only-deleted: only has is_deleted_local=1 message.
	// - t-recalled-latest: latest visible is recalled (is_recalled=1, is_deleted_local=0, msg_type='chat.photo'), followed by a chat.undo control row.
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, sender_name, msg_type, content_text, is_self, is_recalled, is_deleted_local, sent_at, created_at)
		VALUES
			(?, ?, 't-corrupt-sender', 'm1', 't-corrupt-sender', 'Real Sender', 'chat.video', 'Video clip', 0, 0, 0, 1000, ?),
			(?, ?, 't-corrupt-sender', 'm2', 'self', 'Self Name', 'webchat', 'Self msg', 1, 0, 0, 2000, ?),
			(?, ?, 't-corrupt-sender', 'm3', 't-corrupt-sender', '   ', 'chat.undo', '{}', 0, 0, 0, 3000, ?),
			(?, ?, 't-del-recalled', 'm4', 't-del-recalled', 't-del-recalled', 'chat.sticker', 'Sticker', 0, 0, 0, 1000, ?),
			(?, ?, 't-del-recalled', 'm5', 't-del-recalled', 'Someone', 'chat.reaction', '{}', 0, 0, 0, 2000, ?),
			(?, ?, 't-del-recalled', 'm6', 't-del-recalled', 'Someone', 'webchat', 'Deleted latest', 0, 0, 1, 3000, ?),
			(?, ?, 't-only-deleted', 'm7', 't-only-deleted', 'Ghost', 'webchat', 'Gone', 0, 0, 1, 1000, ?),
			(?, ?, 't-recalled-latest', 'm8', 't-recalled-latest', 'Alice', 'chat.photo', 'Secret photo', 0, 1, 0, 1000, ?),
			(?, ?, 't-recalled-latest', 'm9', 't-recalled-latest', 'Alice', 'chat.undo', '{}', 0, 0, 0, 2000, ?)
	`,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
		uuid.NewV7().String(), acctID, now,
	); err != nil {
		t.Fatalf("insert edge messages: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close rawDB: %v", err)
	}

	// Run migration v3 via storage.Open, then reopen twice to verify idempotency.
	for attempt := range 3 {
		db, openErr := storage.Open(ctx, dbPath)
		if openErr != nil {
			t.Fatalf("storage.Open attempt %d: %v", attempt, openErr)
		}

		readConv := func(tid string) (dn, lmt, lmp string, lma int64) {
			t.Helper()
			if err := db.SQL().QueryRowContext(ctx, `
				SELECT display_name, last_msg_type, last_msg_preview, last_msg_at
				FROM zalo_conversations WHERE account_id = ? AND thread_id = ?
			`, acctID, tid).Scan(&dn, &lmt, &lmp, &lma); err != nil {
				t.Fatalf("query %s: %v", tid, err)
			}
			return dn, lmt, lmp, lma
		}

		// t-corrupt-sender: skips whitespace sender_name, self msg, and chat.undo; m2 is self webchat (latest visible non-control!)
		dn1, lmt1, lmp1, lma1 := readConv("t-corrupt-sender")
		if dn1 != "Real Sender" || lmt1 != "webchat" || lmp1 != "Self msg" || lma1 != 2000 {
			t.Fatalf("attempt %d t-corrupt-sender = (%q, %q, %q, %d)", attempt, dn1, lmt1, lmp1, lma1)
		}
		// t-del-recalled: skips deleted m6 and chat.reaction m5, picks m4 chat.sticker; sender_name=='t-del-recalled' skipped so display_name picks 'Someone' ONLY if sender_uid==thread_id! Wait: m4 had sender_name='t-del-recalled', m5/m6 had 'Someone' (and m5/m6 aren't filtered by is_deleted_local in display_name query!).
		_, lmt2, lmp2, lma2 := readConv("t-del-recalled")
		if lmt2 != "chat.sticker" || lmp2 != "Sticker" || lma2 != 1000 {
			t.Fatalf("attempt %d t-del-recalled = (%q, %q, %d)", attempt, lmt2, lmp2, lma2)
		}
		// t-only-deleted: stays empty for last_msg_type/preview/at, preserves display_name.
		dn3, lmt3, lmp3, lma3 := readConv("t-only-deleted")
		if dn3 != "Keep Name" || lmt3 != "" || lmp3 != "" || lma3 != 0 {
			t.Fatalf("attempt %d t-only-deleted = (%q, %q, %q, %d)", attempt, dn3, lmt3, lmp3, lma3)
		}
		// t-recalled-latest: skips chat.undo, keeps recalled visible chat.photo.
		_, lmt4, lmp4, lma4 := readConv("t-recalled-latest")
		if lmt4 != "chat.photo" || lmp4 != "Secret photo" || lma4 != 1000 {
			t.Fatalf("attempt %d t-recalled-latest = (%q, %q, %d)", attempt, lmt4, lmp4, lma4)
		}

		if err := db.Close(); err != nil {
			t.Fatalf("close db attempt %d: %v", attempt, err)
		}
	}
}
