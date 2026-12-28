package server

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"vazy/internal/ai"
)

func TestEventsWSConnectedAckHeartbeatPingAndShutdown(t *testing.T) {
	t.Parallel()

	srv, _, ts := newDirectTestServer(t, nil, false)
	srv.wsHub.pingPeriod = 60 * time.Millisecond
	srv.wsHub.pingTimeout = 2 * time.Second

	cookie := setupAdminCookieForTest(t, ts)

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/events"
	hdr := http.Header{
		"Origin": {"https://vazy.example.com"},
		"Cookie": {cookie.Name + "=" + cookie.Value},
	}

	conn, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: hdr})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("websocket dial failed: %v", err)
	}
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "done") }()

	// 1. Client JSON ping receives ws.pong reply.
	if err := conn.Write(t.Context(), websocket.MessageText, []byte(`{"type":"ping"}`)); err != nil {
		t.Fatalf("write ping failed: %v", err)
	}
	_, rawPong, err := conn.Read(t.Context())
	if err != nil {
		t.Fatalf("read ws.pong failed: %v", err)
	}
	var pong ai.RealtimeEvent
	if err := json.Unmarshal(rawPong, &pong); err != nil || pong.Type != "ws.pong" {
		t.Fatalf("expected ws.pong event, got %s (err=%v)", string(rawPong), err)
	}

	// 2. Broadcast realtime message arrives cleanly while periodic server WS Ping frames run.
	srv.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "zalo.message",
		AccountID: "acc-1",
		Payload:   map[string]any{"thread_id": "t-1"},
	})
	_, rawMsg, err := conn.Read(t.Context())
	if err != nil {
		t.Fatalf("read broadcast failed: %v", err)
	}
	var msgEv ai.RealtimeEvent
	if err := json.Unmarshal(rawMsg, &msgEv); err != nil || msgEv.Type != "zalo.message" || msgEv.AccountID != "acc-1" {
		t.Fatalf("unexpected broadcast event: %s (err=%v)", string(rawMsg), err)
	}

	// 3. Server.Close() disconnects active WebSocket cleanly.
	srv.Close()
	if _, _, readErr := conn.Read(t.Context()); readErr == nil {
		t.Fatal("expected websocket read to terminate after Server.Close()")
	}
}

func TestIsHTTPSRequestSupportsWSSProxyHeaders(t *testing.T) {
	t.Parallel()

	srv, _, _ := newDirectTestServer(t, nil, true)

	reqXFP := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://vazy.example.com/api/v1/events", nil)
	reqXFP.Header.Set("X-Forwarded-Proto", "wss")
	if !srv.isHTTPSRequest(reqXFP) {
		t.Fatal("expected X-Forwarded-Proto: wss to be recognized as HTTPS when TrustCFHeaders=true")
	}

	reqCFV := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://vazy.example.com/api/v1/events", nil)
	reqCFV.Header.Set("CF-Visitor", `{"scheme":"wss"}`)
	if !srv.isHTTPSRequest(reqCFV) {
		t.Fatal("expected CF-Visitor scheme=wss to be recognized as HTTPS when TrustCFHeaders=true")
	}

	srv.cfg.TrustCFHeaders = false
	if srv.isHTTPSRequest(reqXFP) || srv.isHTTPSRequest(reqCFV) {
		t.Fatal("must not trust proxy headers when TrustCFHeaders=false")
	}
}

func TestHeaderPolicyWSConnectSrcFallback(t *testing.T) {
	t.Parallel()

	fallbackPolicy := NewHeaderPolicy(nil, nil, false)
	staticFallbackCSP := fallbackPolicy.CSP()
	if strings.Contains(staticFallbackCSP, " wss: ") || strings.Contains(staticFallbackCSP, " ws: ") {
		t.Fatalf("static fallback CSP must never emit broad wss:/ws: wildcards, got: %s", staticFallbackCSP)
	}

	httpReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:8080/inbox", nil)
	httpCSP := fallbackPolicy.CSPForRequest(httpReq, false)
	if !strings.Contains(httpCSP, "connect-src 'self' ws://127.0.0.1:8080 https://challenges.cloudflare.com") {
		t.Fatalf("expected request-host ws:// origin in connect-src, got: %s", httpCSP)
	}

	httpsReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://vazy.example.com/inbox", nil)
	httpsCSP := fallbackPolicy.CSPForRequest(httpsReq, true)
	if !strings.Contains(httpsCSP, "connect-src 'self' wss://vazy.example.com https://challenges.cloudflare.com") {
		t.Fatalf("expected request-host wss:// origin in connect-src, got: %s", httpsCSP)
	}

	strictPolicy := NewHeaderPolicy([]string{"https://vazy.example.com"}, nil, false)
	strictCSP := strictPolicy.CSPForRequest(httpReq, false)
	if !strings.Contains(strictCSP, "connect-src 'self' wss://vazy.example.com https://challenges.cloudflare.com") {
		t.Fatalf("expected exact wss:// origin when allowedOrigins is set, got: %s", strictCSP)
	}
	if strings.Contains(strictCSP, " wss: ") || strings.Contains(strictCSP, " ws: ") {
		t.Fatalf("unexpected wildcard wss:/ws: when allowedOrigins is set: %s", strictCSP)
	}
}

func TestEventBrokerRingBufferReplayAndResyncSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		broker := NewEventBroker(slog.New(slog.DiscardHandler))

		// Broadcast 100 events with 0 subscribers connected; ring buffer must still retain them.
		for i := 1; i <= 100; i++ {
			broker.Broadcast(ai.RealtimeEvent{
				Type:    "zalo.message",
				Payload: map[string]any{"idx": i},
			})
		}
		if got := broker.LatestSeq(); got != 100 {
			t.Fatalf("LatestSeq = %d, want 100", got)
		}

		// Subscribe with >64-frame replay (after_seq=10 -> 90 replay events).
		ctx1, cancel1 := context.WithCancel(t.Context())
		defer cancel1()
		sub1 := broker.subscribe(10, true, broker.Epoch(), "sess-1", cancel1)
		defer broker.unsubscribe(sub1.sub)

		if sub1.resyncReason != "" {
			t.Fatalf("unexpected resyncReason: %q", sub1.resyncReason)
		}
		if len(sub1.replay) != 90 {
			t.Fatalf("replay len = %d, want 90", len(sub1.replay))
		}
		if sub1.replay[0].seq != 11 || sub1.replay[89].seq != 100 {
			t.Fatalf("unexpected replay bounds: first=%d last=%d", sub1.replay[0].seq, sub1.replay[89].seq)
		}

		// Overflow ring buffer (1024 capacity): broadcast 1000 more -> total 1100, oldestSeq = 77.
		for i := 101; i <= 1100; i++ {
			broker.Broadcast(ai.RealtimeEvent{
				Type:    "zalo.message",
				Payload: map[string]any{"idx": i},
			})
		}

		// Boundary check: after_seq = 76 (oldestSeq - 1) has NO gap -> full 1024-event replay.
		_, cancel2 := context.WithCancel(t.Context())
		defer cancel2()
		subExact := broker.subscribe(76, true, broker.Epoch(), "sess-2", cancel2)
		broker.unsubscribe(subExact.sub)
		if subExact.resyncReason != "" || len(subExact.replay) != eventRingCapacity {
			t.Fatalf("expected 1024 replay events with no resync at oldestSeq-1, got reason=%q len=%d", subExact.resyncReason, len(subExact.replay))
		}

		// Overflow check: after_seq = 75 (< oldestSeq - 1) -> buffer_overflow.
		_, cancel3 := context.WithCancel(t.Context())
		defer cancel3()
		subOverflow := broker.subscribe(75, true, broker.Epoch(), "sess-2", cancel3)
		broker.unsubscribe(subOverflow.sub)
		if subOverflow.resyncReason != "buffer_overflow" || subOverflow.oldestSeq != 77 || subOverflow.latestSeq != 1100 {
			t.Fatalf("expected buffer_overflow (oldest=77 latest=1100), got %+v", subOverflow)
		}

		// Restart/epoch mismatch check.
		_, cancel4 := context.WithCancel(t.Context())
		defer cancel4()
		subEpoch := broker.subscribe(1099, true, "stale-epoch", "sess-2", cancel4)
		broker.unsubscribe(subEpoch.sub)
		if subEpoch.resyncReason != "server_restarted" {
			t.Fatalf("expected server_restarted on epoch mismatch, got %q", subEpoch.resyncReason)
		}

		// Sequence ahead of latestSeq (process restarted without epoch param).
		_, cancel5 := context.WithCancel(t.Context())
		defer cancel5()
		subAhead := broker.subscribe(1101, true, "", "sess-2", cancel5)
		broker.unsubscribe(subAhead.sub)
		if subAhead.resyncReason != "server_restarted" {
			t.Fatalf("expected server_restarted on afterSeq > latestSeq, got %q", subAhead.resyncReason)
		}

		// Session-scoped disconnect cancels only matching subscriber.
		ctxB, cancelB := context.WithCancel(t.Context())
		defer cancelB()
		subB := broker.subscribe(0, false, "", "sess-keep", cancelB)
		defer broker.unsubscribe(subB.sub)

		broker.DisconnectSession("sess-1")
		synctest.Wait()
		if ctx1.Err() == nil {
			t.Fatal("expected sess-1 context to be canceled by DisconnectSession")
		}
		if ctxB.Err() != nil {
			t.Fatal("expected sess-keep context to remain active")
		}

		broker.DisconnectAll()
		synctest.Wait()
		if ctxB.Err() == nil {
			t.Fatal("expected sess-keep context to be canceled by DisconnectAll")
		}
	})
}

type syncSSEPipeWriter struct {
	mu      sync.Mutex
	headers http.Header
	code    int
	buf     strings.Builder
	notify  chan struct{}
}

func newSyncSSEPipeWriter() *syncSSEPipeWriter {
	return &syncSSEPipeWriter{
		headers: make(http.Header),
		notify:  make(chan struct{}, 32),
	}
}

func (w *syncSSEPipeWriter) Header() http.Header {
	return w.headers
}

func (w *syncSSEPipeWriter) WriteHeader(statusCode int) {
	w.mu.Lock()
	if w.code == 0 {
		w.code = statusCode
	}
	w.mu.Unlock()
}

func (w *syncSSEPipeWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
	return n, err
}

func (w *syncSSEPipeWriter) Flush() {
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

func (w *syncSSEPipeWriter) Snapshot() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestEventsSSEKeepaliveAndExpirySynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		hub := NewWSHub(slog.New(slog.DiscardHandler))
		hub.sseKeepalive = 20 * time.Second

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/events/stream", nil)
		req.ProtoMajor = 2
		req.ProtoMinor = 0
		req.Proto = "HTTP/2.0"
		w := newSyncSSEPipeWriter()

		done := make(chan struct{})
		expiresAt := time.Now().Add(45 * time.Second)
		go func() {
			defer close(done)
			hub.ServeSSE(w, req, "sess-sse", expiresAt, 0, false, "")
		}()

		// Wait for initial ready event flush.
		synctest.Wait()
		initial := w.Snapshot()
		if !strings.Contains(initial, "event: ready\n") {
			t.Fatalf("expected ready event immediately on SSE connect, got %q", initial)
		}
		if w.Header().Get("Content-Type") != "text/event-stream; charset=utf-8" {
			t.Fatalf("unexpected Content-Type: %q", w.Header().Get("Content-Type"))
		}
		if w.Header().Get("Connection") != "" {
			t.Fatalf("HTTP/2 SSE response must omit hop-by-hop Connection header, got %q", w.Header().Get("Connection"))
		}

		// Advance virtual clock by 21s -> keepalive comment must appear.
		time.Sleep(21 * time.Second)
		synctest.Wait()
		afterKeepalive := w.Snapshot()
		if !strings.Contains(afterKeepalive, ": keepalive\n\n") {
			t.Fatalf("expected SSE keepalive comment after 20s virtual time, got %q", afterKeepalive)
		}

		// Advance past session expiry (45s total) -> ServeSSE terminates cleanly.
		time.Sleep(25 * time.Second)
		synctest.Wait()
		<-done
	})
}

func TestEventsSSEStreamGuardsReplayAndShutdown(t *testing.T) {
	t.Parallel()

	srv, _, ts := newDirectTestServer(t, nil, false)
	srv.wsHub.sseKeepalive = 40 * time.Millisecond
	cookie := setupAdminCookieForTest(t, ts)

	// 1. Unauthenticated SSE -> 401.
	unauthReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/events/stream", nil)
	unauthResp, err := ts.Client().Do(unauthReq)
	if err != nil {
		t.Fatalf("unauth SSE request failed: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth SSE status = %d, want 401", unauthResp.StatusCode)
	}

	// 2. Cross-site Fetch Metadata -> 403.
	crossSiteReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/events/stream", nil)
	crossSiteReq.AddCookie(cookie)
	crossSiteReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossSiteResp, err := ts.Client().Do(crossSiteReq)
	if err != nil {
		t.Fatalf("cross-site SSE request failed: %v", err)
	}
	_ = crossSiteResp.Body.Close()
	if crossSiteResp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site SSE status = %d, want 403", crossSiteResp.StatusCode)
	}

	// 3. Disallowed Origin -> 403.
	badOriginReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/events/stream", nil)
	badOriginReq.AddCookie(cookie)
	badOriginReq.Header.Set("Origin", "https://evil.attacker")
	badOriginResp, err := ts.Client().Do(badOriginReq)
	if err != nil {
		t.Fatalf("bad-origin SSE request failed: %v", err)
	}
	_ = badOriginResp.Body.Close()
	if badOriginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad-origin SSE status = %d, want 403", badOriginResp.StatusCode)
	}

	// 4. Invalid Last-Event-ID -> 400.
	badSeqReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/events/stream", nil)
	badSeqReq.AddCookie(cookie)
	badSeqReq.Header.Set("Last-Event-ID", "not-a-number")
	badSeqResp, err := ts.Client().Do(badSeqReq)
	if err != nil {
		t.Fatalf("bad-seq SSE request failed: %v", err)
	}
	_ = badSeqResp.Body.Close()
	if badSeqResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad-seq SSE status = %d, want 400", badSeqResp.StatusCode)
	}

	// 5. Broadcast 80 events while disconnected, then resume via Last-Event-ID: 10 (overriding ?after_seq=79).
	for i := 1; i <= 80; i++ {
		srv.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      "zalo.message",
			AccountID: "acc-sse",
			Payload:   map[string]any{"n": i},
		})
	}

	streamReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/events/stream?after_seq=79&epoch="+srv.wsHub.Broker().Epoch(), nil)
	streamReq.AddCookie(cookie)
	streamReq.Header.Set("Origin", "https://vazy.example.com")
	streamReq.Header.Set("Last-Event-ID", "10")
	streamResp, err := ts.Client().Do(streamReq)
	if err != nil {
		t.Fatalf("SSE connect failed: %v", err)
	}
	defer func() { _ = streamResp.Body.Close() }()

	if streamResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", streamResp.StatusCode)
	}
	if ct := streamResp.Header.Get("Content-Type"); ct != "text/event-stream; charset=utf-8" {
		t.Fatalf("SSE Content-Type = %q", ct)
	}
	if cc := streamResp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("SSE Cache-Control = %q", cc)
	}
	if xab := streamResp.Header.Get("X-Accel-Buffering"); xab != "no" {
		t.Fatalf("SSE X-Accel-Buffering = %q", xab)
	}

	type sseFrame struct {
		event   string
		id      string
		data    string
		comment string
	}
	frames := make(chan sseFrame, 128)
	readErrCh := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(streamResp.Body)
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
		readErrCh <- scanner.Err()
	}()

	readFrame := func() sseFrame {
		t.Helper()
		select {
		case f := <-frames:
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for SSE frame")
			return sseFrame{}
		}
	}

	// Ready frame first.
	ready := readFrame()
	if ready.event != "ready" {
		t.Fatalf("expected ready event first, got %+v", ready)
	}
	var readyPayload struct {
		Epoch     string `json:"epoch"`
		LatestSeq uint64 `json:"latest_seq"`
	}
	if err := json.Unmarshal([]byte(ready.data), &readyPayload); err != nil {
		t.Fatalf("unmarshal ready payload: %v", err)
	}
	if readyPayload.Epoch != srv.wsHub.Broker().Epoch() || readyPayload.LatestSeq != 80 {
		t.Fatalf("unexpected ready payload: %+v", readyPayload)
	}

	// All 70 replayed frames (seq 11..80) must arrive in order (>64 frames, zero drops).
	for wantSeq := uint64(11); wantSeq <= 80; wantSeq++ {
		f := readFrame()
		if f.id != strconv.FormatUint(wantSeq, 10) {
			t.Fatalf("replay frame id = %q, want %d", f.id, wantSeq)
		}
		var wireEv RealtimeWireEvent
		if err := json.Unmarshal([]byte(f.data), &wireEv); err != nil || wireEv.Seq != wantSeq {
			t.Fatalf("unexpected replay frame data: %s (err=%v)", f.data, err)
		}
	}

	// Live broadcast arrives with seq 81.
	srv.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "task.upserted",
		AccountID: "acc-sse",
		Payload:   map[string]any{"id": "task-1"},
	})
	var gotLive bool
	var gotKeepalive bool
	deadline := time.After(3 * time.Second)
	for !gotLive || !gotKeepalive {
		select {
		case f := <-frames:
			if f.comment == "keepalive" {
				gotKeepalive = true
			} else if f.id == "81" {
				var wireEv RealtimeWireEvent
				if err := json.Unmarshal([]byte(f.data), &wireEv); err != nil || wireEv.Type != "task.upserted" {
					t.Fatalf("unexpected live SSE frame: %+v", f)
				}
				gotLive = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for live event (%v) and keepalive (%v)", gotLive, gotKeepalive)
		}
	}

	// Server.Close() immediately closes open SSE stream.
	srv.Close()
	select {
	case err := <-readErrCh:
		if err != nil && !errors.Is(err, io.EOF) {
			t.Logf("SSE reader terminated after close with err=%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected SSE stream to terminate immediately on Server.Close()")
	}
}

func TestEventsWSReplayAndResync(t *testing.T) {
	t.Parallel()

	srv, _, ts := newDirectTestServer(t, nil, false)
	cookie := setupAdminCookieForTest(t, ts)

	// Invalid after_seq returns 400 before WebSocket upgrade.
	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/events"
	hdr := http.Header{
		"Origin": {"https://vazy.example.com"},
		"Cookie": {cookie.Name + "=" + cookie.Value},
	}
	_, badResp, badErr := websocket.Dial(t.Context(), wsBase+"?after_seq=abc", &websocket.DialOptions{HTTPHeader: hdr})
	if badResp != nil && badResp.Body != nil {
		_ = badResp.Body.Close()
	}
	if badErr == nil || badResp == nil || badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid after_seq, got resp=%v err=%v", badResp, badErr)
	}

	// Broadcast 80 events (>64 live channel buffer) while disconnected.
	for i := 1; i <= 80; i++ {
		srv.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      "zalo.message",
			AccountID: "acc-ws",
			Payload:   map[string]any{"n": i},
		})
	}

	epoch := srv.wsHub.Broker().Epoch()
	conn, resp, err := websocket.Dial(t.Context(), wsBase+"?after_seq=10&epoch="+epoch, &websocket.DialOptions{HTTPHeader: hdr})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("ws replay dial failed: %v", err)
	}
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "done") }()

	// First frame must be ws.connected with epoch and latest_seq.
	_, rawHello, err := conn.Read(t.Context())
	if err != nil {
		t.Fatalf("read ws.connected failed: %v", err)
	}
	var helloEv RealtimeWireEvent
	if err := json.Unmarshal(rawHello, &helloEv); err != nil || helloEv.Type != "ws.connected" {
		t.Fatalf("expected ws.connected, got %s (err=%v)", string(rawHello), err)
	}
	if helloEv.Payload["epoch"] != epoch {
		t.Fatalf("ws.connected epoch = %v, want %q", helloEv.Payload["epoch"], epoch)
	}

	// Next 70 frames must be seq 11..80 in order without dropping.
	for wantSeq := uint64(11); wantSeq <= 80; wantSeq++ {
		_, raw, rErr := conn.Read(t.Context())
		if rErr != nil {
			t.Fatalf("read replay frame %d failed: %v", wantSeq, rErr)
		}
		var ev RealtimeWireEvent
		if err := json.Unmarshal(raw, &ev); err != nil || ev.Seq != wantSeq {
			t.Fatalf("got replay event %s, want seq %d", string(raw), wantSeq)
		}
	}
	_ = conn.Close(websocket.StatusNormalClosure, "done")

	// Stale epoch emits ws.connected followed by system.resync_required.
	connEpoch, respEpoch, err := websocket.Dial(t.Context(), wsBase+"?after_seq=80&epoch=old-epoch", &websocket.DialOptions{HTTPHeader: hdr})
	if respEpoch != nil && respEpoch.Body != nil {
		_ = respEpoch.Body.Close()
	}
	if err != nil {
		t.Fatalf("ws stale epoch dial failed: %v", err)
	}
	defer func() { _ = connEpoch.Close(websocket.StatusNormalClosure, "done") }()

	_, _, err = connEpoch.Read(t.Context()) // ws.connected
	if err != nil {
		t.Fatalf("read ws.connected failed: %v", err)
	}
	_, rawResync, err := connEpoch.Read(t.Context())
	if err != nil {
		t.Fatalf("read system.resync_required failed: %v", err)
	}
	var resyncEv RealtimeWireEvent
	if err := json.Unmarshal(rawResync, &resyncEv); err != nil || resyncEv.Type != "system.resync_required" {
		t.Fatalf("expected system.resync_required, got %s (err=%v)", string(rawResync), err)
	}
	if resyncEv.Payload["reason"] != "server_restarted" {
		t.Fatalf("resync reason = %v, want server_restarted", resyncEv.Payload["reason"])
	}
}
