package server

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"vazy/internal/ai"
	"vazy/internal/logging"
)

const (
	wsWriteTimeout         = 10 * time.Second
	wsDefaultPingPeriod    = 25 * time.Second
	wsDefaultPingTimeout   = 10 * time.Second
	wsDefaultSSEKeepalive  = 20 * time.Second
	sseWriteTimeout        = 10 * time.Second
	wsMaxReadBytes         = 4096
	transportWS            = "ws"
	transportSSE           = "sse"
	reasonSessionExpired   = "session_expired"
	reasonContextCanceled  = "context_canceled"
	reasonWriteError       = "write_error"
	reasonPingError        = "ping_error"
	reasonReadError        = "read_error"
	reasonChannelClosed    = "channel_closed"
	reasonInitialWriteFail = "initial_write_error"
)

// WSHub manages authenticated operator WebSocket and SSE realtime streams
// backed by a unified EventBroker with monotonic sequence numbers and ring-buffer replay.
type WSHub struct {
	logger       *slog.Logger
	broker       *EventBroker
	pingPeriod   time.Duration
	pingTimeout  time.Duration
	sseKeepalive time.Duration

	wsRTTMu           sync.Mutex
	wsClients         int64
	lastPingRTTMicros int64
}

// NewWSHub constructs a WSHub with Cloudflare-safe WebSocket and SSE keepalives.
func NewWSHub(logger *slog.Logger) *WSHub {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &WSHub{
		logger:            logger,
		broker:            NewEventBroker(logger),
		pingPeriod:        wsDefaultPingPeriod,
		pingTimeout:       wsDefaultPingTimeout,
		sseKeepalive:      wsDefaultSSEKeepalive,
		lastPingRTTMicros: -1,
	}
}

// LastPingRTTMs returns the most recent WebSocket Ping/Pong round-trip latency in milliseconds,
// the current count of active WebSocket clients (excluding SSE), and whether an RTT sample is available.
func (h *WSHub) LastPingRTTMs() (ms float64, activeClients int64, ok bool) {
	if h == nil {
		return 0, 0, false
	}
	h.wsRTTMu.Lock()
	activeClients = h.wsClients
	micros := h.lastPingRTTMicros
	h.wsRTTMu.Unlock()
	if activeClients <= 0 {
		return 0, 0, false
	}
	if micros < 0 {
		return 0, activeClients, false
	}
	return float64(micros) / 1000.0, activeClients, true
}

// Broker returns the underlying EventBroker for sequence and epoch inspection.
func (h *WSHub) Broker() *EventBroker {
	return h.broker
}

// DisconnectSession immediately closes all active WebSocket and SSE connections bound to sessionHash.
func (h *WSHub) DisconnectSession(sessionHash string) {
	h.broker.DisconnectSession(sessionHash)
}

// DisconnectAll immediately closes all active WebSocket and SSE connections (e.g., on password rotation or shutdown).
func (h *WSHub) DisconnectAll() {
	h.broker.DisconnectAll()
}

// Broadcast serializes ev via encoding/json/v2, records it in the ring buffer,
// and dispatches it non-blockingly to connected WebSocket and SSE clients.
func (h *WSHub) Broadcast(ev ai.RealtimeEvent) {
	h.broker.Broadcast(ev)
}

// ServeWS upgrades an already-authenticated and Origin-verified HTTP request to WebSocket,
// binding its lifetime to the operator session hash and expiry timestamp while maintaining
// periodic Ping/Pong keepalives and optional ?after_seq= / ?epoch= ring-buffer replay.
func (h *WSHub) ServeWS(w http.ResponseWriter, r *http.Request, sessionHash string, expiresAt time.Time) {
	q := r.URL.Query()
	afterSeqRaw := strings.TrimSpace(q.Get("after_seq"))
	clientEpoch := strings.TrimSpace(q.Get("epoch"))
	helloRaw := strings.TrimSpace(q.Get("hello"))

	var (
		afterSeq    uint64
		hasAfterSeq bool
	)
	if afterSeqRaw != "" {
		parsed, err := strconv.ParseUint(afterSeqRaw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_after_seq", "Invalid after_seq parameter")
			return
		}
		afterSeq = parsed
		hasAfterSeq = true
	}
	sendHello := hasAfterSeq || clientEpoch != "" || helloRaw == "1" || strings.EqualFold(helloRaw, "true")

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

	startedAt := time.Now()
	h.wsRTTMu.Lock()
	h.wsClients++
	if h.wsClients == 1 {
		h.lastPingRTTMicros = -1
	}
	h.wsRTTMu.Unlock()
	sub := h.broker.subscribe(afterSeq, hasAfterSeq, clientEpoch, sessionHash, cancel)

	var (
		reasonOnce       sync.Once
		disconnectReason = reasonContextCanceled
	)
	setReason := func(reason string) {
		reasonOnce.Do(func() {
			disconnectReason = reason
		})
	}

	defer func() {
		h.broker.unsubscribe(sub.sub)
		h.wsRTTMu.Lock()
		if h.wsClients > 0 {
			h.wsClients--
		}
		if h.wsClients == 0 {
			h.lastPingRTTMicros = -1
		}
		h.wsRTTMu.Unlock()
		_ = conn.Close(websocket.StatusNormalClosure, "closed")
		h.logger.Info("realtime stream disconnected",
			"transport", transportWS,
			attrKeyReason, disconnectReason,
			"duration_ms", time.Since(startedAt).Milliseconds(),
			"active_clients", h.broker.ActiveClients(),
		)
	}()

	h.logStreamOpen(transportWS, r.Proto, hasAfterSeq, afterSeq, sub)

	// Reader goroutine processes control frames (pings/pongs/close) and application-level
	// {"type":"ping"} heartbeats sent by browser clients.
	go func() {
		defer cancel()
		for {
			msgType, data, readErr := conn.Read(ctx)
			if readErr != nil {
				if ctx.Err() == nil {
					setReason(reasonReadError)
				}
				return
			}
			if msgType == websocket.MessageText && isClientPingPayload(data) {
				if pong, mErr := json.Marshal(RealtimeWireEvent{
					Type:      "ws.pong",
					Timestamp: time.Now().UTC().UnixMilli(),
					Payload:   map[string]any{},
				}); mErr == nil {
					h.broker.enqueueSubscriber(sub.sub, pong)
				}
			}
		}
	}()

	writeFrame := func(payload []byte) error {
		writeCtx, writeCancel := context.WithTimeout(ctx, wsWriteTimeout)
		writeErr := conn.Write(writeCtx, websocket.MessageText, payload)
		writeCancel()
		return writeErr
	}

	if sendHello {
		helloBytes, mErr := json.Marshal(RealtimeWireEvent{
			Type:      "ws.connected",
			Timestamp: time.Now().UTC().UnixMilli(),
			Payload: map[string]any{
				"epoch":      sub.epoch,
				"latest_seq": sub.latestSeq,
			},
		})
		if mErr != nil || writeFrame(helloBytes) != nil {
			setReason(reasonInitialWriteFail)
			return
		}
	}

	if sub.resyncReason != "" {
		resyncBytes, mErr := buildResyncEventBytes(sub, afterSeq)
		if mErr != nil || writeFrame(resyncBytes) != nil {
			setReason(reasonInitialWriteFail)
			return
		}
	} else {
		for _, rec := range sub.replay {
			if writeFrame(rec.raw) != nil {
				setReason(reasonInitialWriteFail)
				return
			}
		}
	}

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
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				setReason(reasonSessionExpired)
			} else {
				setReason(reasonContextCanceled)
			}
			return
		case <-pingTicker.C:
			pingStart := time.Now()
			pingCtx, pingCancel := context.WithTimeout(ctx, pingTimeout)
			pingErr := conn.Ping(pingCtx)
			pingCancel()
			if pingErr != nil {
				setReason(reasonPingError)
				return
			}
			rttMicros := max(int64(0), time.Since(pingStart).Microseconds())
			h.wsRTTMu.Lock()
			if h.wsClients > 0 {
				h.lastPingRTTMicros = rttMicros
			}
			h.wsRTTMu.Unlock()
		case rec, ok := <-sub.sub.send:
			if !ok {
				setReason(reasonChannelClosed)
				return
			}
			if writeFrame(rec.raw) != nil {
				setReason(reasonWriteError)
				return
			}
		}
	}
}

// ServeSSE streams authenticated realtime events over Server-Sent Events (HTTP/1.1, HTTP/2, HTTP/3)
// with immediate ready handshake, ring-buffer replay or system.resync_required, and periodic keepalive comments.
func (h *WSHub) ServeSSE(
	w http.ResponseWriter,
	r *http.Request,
	sessionHash string,
	expiresAt time.Time,
	afterSeq uint64,
	hasAfterSeq bool,
	clientEpoch string,
) {
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Accel-Buffering", "no")
	if r.ProtoMajor >= 2 {
		hdr.Del("Connection")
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

	startedAt := time.Now()
	sub := h.broker.subscribe(afterSeq, hasAfterSeq, clientEpoch, sessionHash, cancel)
	disconnectReason := reasonContextCanceled
	defer func() {
		h.broker.unsubscribe(sub.sub)
		h.logger.Info("realtime stream disconnected",
			"transport", transportSSE,
			attrKeyReason, disconnectReason,
			"duration_ms", time.Since(startedAt).Milliseconds(),
			"active_clients", h.broker.ActiveClients(),
		)
	}()

	h.logStreamOpen(transportSSE, r.Proto, hasAfterSeq, afterSeq, sub)

	rc := http.NewResponseController(w)
	writeChunk := func(chunk []byte) error {
		if dlErr := rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout)); dlErr != nil && !errors.Is(dlErr, errors.ErrUnsupported) {
			h.logger.Debug("sse set write deadline warning", "error", dlErr)
		}
		_, err := w.Write(chunk)
		return err
	}
	flushStream := func() error {
		err := rc.Flush()
		if err != nil && !errors.Is(err, errors.ErrUnsupported) {
			return err
		}
		return nil
	}

	w.WriteHeader(http.StatusOK)

	readyBytes, err := json.Marshal(struct {
		Epoch     string `json:"epoch"`
		LatestSeq uint64 `json:"latest_seq"`
	}{
		Epoch:     sub.epoch,
		LatestSeq: sub.latestSeq,
	})
	if err != nil {
		disconnectReason = reasonInitialWriteFail
		return
	}
	if writeChunk(fmt.Appendf(nil, "event: ready\ndata: %s\n\n", readyBytes)) != nil || flushStream() != nil {
		disconnectReason = reasonInitialWriteFail
		return
	}

	if sub.resyncReason != "" {
		resyncBytes, mErr := buildResyncEventBytes(sub, afterSeq)
		if mErr != nil || writeChunk(fmt.Appendf(nil, "data: %s\n\n", resyncBytes)) != nil || flushStream() != nil {
			disconnectReason = reasonInitialWriteFail
			return
		}
	} else if len(sub.replay) > 0 {
		for _, rec := range sub.replay {
			if ctx.Err() != nil {
				disconnectReason = reasonContextCanceled
				return
			}
			if writeChunk(formatSSEDataFrame(rec)) != nil {
				disconnectReason = reasonInitialWriteFail
				return
			}
		}
		if flushStream() != nil {
			disconnectReason = reasonInitialWriteFail
			return
		}
	}

	keepalivePeriod := h.sseKeepalive
	if keepalivePeriod <= 0 {
		keepalivePeriod = wsDefaultSSEKeepalive
	}
	keepaliveTicker := time.NewTicker(keepalivePeriod)
	defer keepaliveTicker.Stop()

	keepaliveComment := []byte(": keepalive\n\n")
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				disconnectReason = reasonSessionExpired
			} else {
				disconnectReason = reasonContextCanceled
			}
			return
		case <-keepaliveTicker.C:
			if writeChunk(keepaliveComment) != nil || flushStream() != nil {
				disconnectReason = reasonWriteError
				return
			}
		case rec, ok := <-sub.sub.send:
			if !ok {
				disconnectReason = reasonChannelClosed
				return
			}
			if writeChunk(formatSSEDataFrame(rec)) != nil || flushStream() != nil {
				disconnectReason = reasonWriteError
				return
			}
		}
	}
}

func (h *WSHub) logStreamOpen(transport, proto string, hasAfterSeq bool, afterSeq uint64, sub brokerSubscription) {
	h.logger.Info("realtime stream connected",
		"transport", transport,
		"proto", logging.SanitizeString(proto),
		"has_after_seq", hasAfterSeq,
		"after_seq", afterSeq,
		"replay_count", len(sub.replay),
		"resync_reason", sub.resyncReason,
		"active_clients", h.broker.ActiveClients(),
	)
	if sub.resyncReason != "" {
		h.logger.Info("realtime stream resync_required",
			"transport", transport,
			"requested_after_seq", afterSeq,
			"oldest_seq", sub.oldestSeq,
			"latest_seq", sub.latestSeq,
			attrKeyReason, sub.resyncReason,
		)
	} else if len(sub.replay) > 0 {
		h.logger.Info("realtime stream replay",
			"transport", transport,
			"requested_after_seq", afterSeq,
			"replay_count", len(sub.replay),
			"latest_seq", sub.latestSeq,
		)
	}
}

func formatSSEDataFrame(rec ringRecord) []byte {
	if rec.seq > 0 {
		return fmt.Appendf(nil, "id: %d\ndata: %s\n\n", rec.seq, rec.raw)
	}
	return fmt.Appendf(nil, "data: %s\n\n", rec.raw)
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
