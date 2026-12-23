package server

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"vazy/internal/ai"
)

const (
	wsClientBuffer       = 64
	wsWriteTimeout       = 10 * time.Second
	wsDefaultPingPeriod  = 25 * time.Second
	wsDefaultPingTimeout = 10 * time.Second
	wsMaxReadBytes       = 4096
)

type wsClient struct {
	send        chan []byte
	sessionHash string
	cancel      context.CancelFunc
}

// WSHub manages authenticated operator WebSocket connections on GET /api/v1/events.
type WSHub struct {
	logger      *slog.Logger
	pingPeriod  time.Duration
	pingTimeout time.Duration

	clientCount atomic.Int64
	mu          sync.RWMutex
	clients     map[*wsClient]struct{}
}

// NewWSHub constructs a WSHub with Cloudflare-safe WebSocket keepalive pings.
func NewWSHub(logger *slog.Logger) *WSHub {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &WSHub{
		logger:      logger,
		pingPeriod:  wsDefaultPingPeriod,
		pingTimeout: wsDefaultPingTimeout,
		clients:     make(map[*wsClient]struct{}),
	}
}

// DisconnectSession immediately closes all active WebSocket connections bound to sessionHash.
func (h *WSHub) DisconnectSession(sessionHash string) {
	if sessionHash == "" {
		return
	}
	h.mu.RLock()
	var cancels []context.CancelFunc
	for c := range h.clients {
		if c.sessionHash == sessionHash && c.cancel != nil {
			cancels = append(cancels, c.cancel)
		}
	}
	h.mu.RUnlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// DisconnectAll immediately closes all active WebSocket connections (e.g., on password rotation).
func (h *WSHub) DisconnectAll() {
	h.mu.RLock()
	var cancels []context.CancelFunc
	for c := range h.clients {
		if c.cancel != nil {
			cancels = append(cancels, c.cancel)
		}
	}
	h.mu.RUnlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// Broadcast serializes ev via encoding/json/v2 and dispatches it non-blockingly to connected clients.
func (h *WSHub) Broadcast(ev ai.RealtimeEvent) {
	if h.clientCount.Load() == 0 {
		return
	}
	if ev.Timestamp == 0 {
		ev.Timestamp = time.Now().UTC().UnixMilli()
	}
	if ev.Payload == nil {
		ev.Payload = map[string]any{}
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		select {
		case c.send <- raw:
		default:
			// Slow consumer; drop frame rather than blocking event pipeline.
		}
	}
}

// ServeWS upgrades an already-authenticated and Origin-verified HTTP request to WebSocket,
// binding its lifetime to the operator session hash and expiry timestamp while maintaining
// periodic Ping/Pong keepalives so Cloudflare/proxy idle timeouts never sever active clients.
func (h *WSHub) ServeWS(w http.ResponseWriter, r *http.Request, sessionHash string, expiresAt time.Time) {
	// Origin allowlist is strictly verified by Server before reaching ServeWS.
	// Disable permessage-deflate to avoid reverse-proxy / tunnel negotiation incompatibilities.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		h.logger.Warn("events websocket accept failed",
			"error", err,
			"proto", r.Proto,
			"has_upgrade", r.Header.Get("Upgrade") != "",
			"has_connection", r.Header.Get("Connection") != "",
		)
		return
	}
	conn.SetReadLimit(wsMaxReadBytes)

	// Decouple from r.Context() cancellation after http.Hijacker as required by coder/websocket,
	// while preserving request context values cleanly.
	baseCtx := context.WithoutCancel(r.Context())
	var (
		ctx    context.Context
		cancel context.CancelFunc
	)
	if !expiresAt.IsZero() {
		ctx, cancel = context.WithDeadline(baseCtx, expiresAt)
	} else {
		ctx, cancel = context.WithCancel(baseCtx)
	}
	defer cancel()

	client := &wsClient{
		send:        make(chan []byte, wsClientBuffer),
		sessionHash: sessionHash,
		cancel:      cancel,
	}
	h.register(client)
	defer func() {
		h.unregister(client)
		_ = conn.Close(websocket.StatusNormalClosure, "closed")
	}()

	// Reader goroutine processes control frames (pings/pongs/close) and application-level
	// {"type":"ping"} heartbeats sent by browser clients.
	go func() {
		defer cancel()
		for {
			msgType, data, readErr := conn.Read(ctx)
			if readErr != nil {
				return
			}
			if msgType == websocket.MessageText && isClientPingPayload(data) {
				if pong, mErr := json.Marshal(ai.RealtimeEvent{
					Type:      "ws.pong",
					Timestamp: time.Now().UTC().UnixMilli(),
					Payload:   map[string]any{},
				}); mErr == nil {
					h.enqueue(client, pong)
				}
			}
		}
	}()

	pingPeriod := h.pingPeriod
	if pingPeriod <= 0 {
		pingPeriod = wsDefaultPingPeriod
	}
	pingTimeout := h.pingTimeout
	if pingTimeout <= 0 {
		pingTimeout = wsDefaultPingTimeout
	}
	pingTicker := time.NewTicker(pingPeriod)
	defer pingTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-pingTicker.C:
			pingCtx, pingCancel := context.WithTimeout(ctx, pingTimeout)
			pingErr := conn.Ping(pingCtx)
			pingCancel()
			if pingErr != nil {
				return
			}
		case payload, ok := <-client.send:
			if !ok {
				return
			}
			writeCtx, writeCancel := context.WithTimeout(ctx, wsWriteTimeout)
			writeErr := conn.Write(writeCtx, websocket.MessageText, payload)
			writeCancel()
			if writeErr != nil {
				return
			}
		}
	}
}

func isClientPingPayload(data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return false
	}
	if bytes.Equal(trimmed, []byte("ping")) {
		return true
	}
	if trimmed[0] != '{' {
		return false
	}
	var frame struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(trimmed, &frame) == nil && frame.Type == "ping"
}

func (h *WSHub) enqueue(c *wsClient, raw []byte) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if _, ok := h.clients[c]; !ok {
		return
	}
	select {
	case c.send <- raw:
	default:
	}
}

func (h *WSHub) register(c *wsClient) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.clientCount.Store(int64(len(h.clients)))
	h.mu.Unlock()
}

func (h *WSHub) unregister(c *wsClient) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		h.clientCount.Store(int64(len(h.clients)))
		close(c.send)
	}
	h.mu.Unlock()
}
