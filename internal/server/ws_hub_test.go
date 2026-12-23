package server

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
