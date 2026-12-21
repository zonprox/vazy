package server

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"vazy/internal/ai"
)

const (
	wsClientBuffer = 64
	wsWriteTimeout = 10 * time.Second
)

type wsClient struct {
	send        chan []byte
	sessionHash string
	cancel      context.CancelFunc
}

// WSHub manages authenticated operator WebSocket connections on GET /api/v1/events.
type WSHub struct {
	logger *slog.Logger

	mu      sync.RWMutex
	clients map[*wsClient]struct{}
}

// NewWSHub constructs a WSHub.
func NewWSHub(logger *slog.Logger) *WSHub {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &WSHub{
		logger:  logger,
		clients: make(map[*wsClient]struct{}),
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
// binding its lifetime to the operator session hash and expiry timestamp.
func (h *WSHub) ServeWS(w http.ResponseWriter, r *http.Request, sessionHash string, expiresAt time.Time) {
	// Origin allowlist is strictly verified by Server before reaching ServeWS.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		h.logger.Debug("websocket accept failed", "error", err)
		return
	}

	var (
		ctx    context.Context
		cancel context.CancelFunc
	)
	if !expiresAt.IsZero() {
		ctx, cancel = context.WithDeadline(r.Context(), expiresAt)
	} else {
		ctx, cancel = context.WithCancel(r.Context())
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

	// Reader goroutine handles pings/close frames from client.
	go func() {
		defer cancel()
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case payload, ok := <-client.send:
			if !ok {
				return
			}
			writeCtx, writeCancel := context.WithTimeout(ctx, wsWriteTimeout)
			err := conn.Write(writeCtx, websocket.MessageText, payload)
			writeCancel()
			if err != nil {
				return
			}
		}
	}
}

func (h *WSHub) register(c *wsClient) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *WSHub) unregister(c *wsClient) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.send)
	}
	h.mu.Unlock()
}
