// Package ws implements the Personal Zalo binary WebSocket listener over
// github.com/coder/websocket, including the 1/1 cipherKey handshake, 2/1
// heartbeat loop, 16-byte-nonce AES-GCM frame decryption, and the strict
// 3000/3003 single-session non-loop guard.
package ws

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
)

const (
	defaultHeartbeatInterval = 30 * time.Second
	defaultReadLimit         = 8 << 20 // 8 MiB
	maxReconnectBackoff      = 60 * time.Second
)

// ErrDuplicateSession is returned when Zalo closes or frames 3000/3003.
// Callers MUST NOT auto-reconnect on this error.
var ErrDuplicateSession = errors.New("zalo duplicate or kicked session")

// EventKind identifies normalized WebSocket events emitted to AccountRuntime.
type EventKind string

const (
	EventKindConnected        EventKind = "connected"
	EventKindDisconnected     EventKind = "disconnected"
	EventKindDuplicateSession EventKind = "duplicate_session"
	EventKindMessage          EventKind = "message"
	EventKindUndo             EventKind = "undo"
	EventKindReceipt          EventKind = "receipt"
	EventKindTyping           EventKind = "typing"
	EventKindReaction         EventKind = "reaction"
	EventKindNotice           EventKind = "notice"
	EventKindOldMessages      EventKind = "old_messages"
	EventKindSyncV2           EventKind = "sync_v2"
)

// Event represents a decoded WebSocket frame or lifecycle transition.
type Event struct {
	Kind      EventKind
	Cmd       uint16
	SubCmd    uint8
	IsGroup   bool
	CloseCode int
	Reason    string
	RawJSON   []byte
	Content   wire.WSContentWire
	Timestamp time.Time
}

// Options configures a Personal Zalo WebSocket Listener.
type Options struct {
	AccountID          string
	WSURLs             []string
	HTTPClient         *http.Client
	UserAgent          string
	APIVersion         int
	APIType            int
	HeartbeatInterval  time.Duration
	CloseAndRetryCodes []int
	Logger             *slog.Logger
	OnEvent            func(Event)
}

// Listener manages the Personal Zalo WebSocket connection, heartbeat, and frame decoding.
type Listener struct {
	opts Options

	mu           sync.Mutex
	conn         *websocket.Conn
	cipherKey    string
	wasHandshook bool
	writeMu      sync.Mutex
}

// NewListener creates a WebSocket Listener for one AccountRuntime.
func NewListener(opts Options) (*Listener, error) {
	if len(opts.WSURLs) == 0 {
		return nil, errors.New("at least one WS URL is required")
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = defaultHeartbeatInterval
	}
	if opts.APIVersion <= 0 {
		opts.APIVersion = 695
	}
	if opts.APIType <= 0 {
		opts.APIType = 30
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return &Listener{opts: opts}, nil
}

// Run connects and maintains the WebSocket session until ctx is cancelled or
// ErrDuplicateSession occurs. Transient disconnects retry with bounded backoff;
// 3000 (DuplicateConnection) and 3003 (KickConnection) exit immediately without retry.
func (l *Listener) Run(ctx context.Context) error {
	backoff := time.Second
	endpointIdx := 0

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		wsURL := l.opts.WSURLs[endpointIdx%len(l.opts.WSURLs)]
		endpointIdx++

		err := l.connectAndServe(ctx, wsURL)
		if errors.Is(err, ErrDuplicateSession) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		l.mu.Lock()
		if l.wasHandshook {
			backoff = time.Second
			l.wasHandshook = false
		}
		l.mu.Unlock()

		l.emit(Event{
			Kind:      EventKindDisconnected,
			Reason:    errString(err),
			Timestamp: time.Now(),
		})

		timer := time.NewTimer(jitterDuration(backoff, 20))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff = min(backoff*2, maxReconnectBackoff)
	}
}

// RunOnce performs a single connection lifecycle without reconnecting on disconnect.
func (l *Listener) RunOnce(ctx context.Context) error {
	return l.connectAndServe(ctx, l.opts.WSURLs[0])
}

// SendFrame encodes and transmits a binary WS frame on the active connection.
func (l *Listener) SendFrame(ctx context.Context, frame wire.WSFrame) error {
	l.mu.Lock()
	conn := l.conn
	l.mu.Unlock()
	if conn == nil {
		return errors.New("websocket not connected")
	}

	raw := wire.EncodeWSFrame(frame)
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	return conn.Write(ctx, websocket.MessageBinary, raw)
}

func (l *Listener) connectAndServe(ctx context.Context, rawURL string) error {
	targetURL, err := buildWSURL(rawURL, l.opts.APIVersion, l.opts.APIType)
	if err != nil {
		return fmt.Errorf("build WS URL: %w", err)
	}

	headers := http.Header{}
	headers.Set("Origin", "https://chat.zalo.me")
	headers.Set("Accept-Language", "vi-VN,vi;q=0.9,en-US;q=0.8,en;q=0.7")
	headers.Set("Cache-Control", "no-cache")
	headers.Set("Pragma", "no-cache")
	if l.opts.UserAgent != "" {
		headers.Set("User-Agent", l.opts.UserAgent)
	}

	dialOpts := &websocket.DialOptions{
		HTTPClient: l.opts.HTTPClient,
		HTTPHeader: headers,
	}
	conn, resp, err := websocket.Dial(ctx, targetURL, dialOpts)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return fmt.Errorf("dial WS: %w", err)
	}
	conn.SetReadLimit(defaultReadLimit)

	l.mu.Lock()
	l.conn = conn
	l.cipherKey = ""
	l.mu.Unlock()

	defer func() {
		l.mu.Lock()
		if l.conn == conn {
			l.conn = nil
		}
		l.mu.Unlock()
		_ = conn.CloseNow()
	}()

	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()

	var wg sync.WaitGroup
	heartbeatStarted := false
	startHeartbeat := func() {
		if heartbeatStarted {
			return
		}
		heartbeatStarted = true
		wg.Go(func() {
			l.heartbeatLoop(connCtx, conn)
		})
	}
	defer func() {
		cancelConn()
		wg.Wait()
	}()

	for {
		msgType, raw, err := conn.Read(connCtx)
		if err != nil {
			code := int(websocket.CloseStatus(err))
			if code == int(wire.CmdDuplicateConn) || code == wire.CloseKickConn ||
				(code > 0 && len(l.opts.CloseAndRetryCodes) > 0 && !slices.Contains(l.opts.CloseAndRetryCodes, code) && code >= 3000) {
				reason := fmt.Sprintf("zalo session closed with code %d", code)
				l.emit(Event{
					Kind:      EventKindDuplicateSession,
					CloseCode: code,
					Reason:    reason,
					Timestamp: time.Now(),
				})
				return fmt.Errorf("%w: close code %d", ErrDuplicateSession, code)
			}
			return err
		}
		if msgType != websocket.MessageBinary && msgType != websocket.MessageText {
			continue
		}

		frame, err := wire.DecodeWSFrame(raw)
		if err != nil {
			l.opts.Logger.Warn("ignoring malformed WS frame", "account_id", l.opts.AccountID, "error", err)
			continue
		}

		if frame.Cmd == wire.CmdDuplicateConn {
			l.emit(Event{
				Kind:      EventKindDuplicateSession,
				Cmd:       frame.Cmd,
				CloseCode: int(wire.CmdDuplicateConn),
				Reason:    "DuplicateConnection (3000) frame received",
				Timestamp: time.Now(),
			})
			_ = conn.Close(websocket.StatusNormalClosure, "duplicate session")
			return fmt.Errorf("%w: frame cmd 3000", ErrDuplicateSession)
		}

		if frame.Cmd == wire.CmdCipherKey && frame.SubCmd == 1 {
			if err := l.handleCipherKey(frame.Body); err != nil {
				l.opts.Logger.Warn("failed to parse cipherKey frame", "account_id", l.opts.AccountID, "error", err)
				continue
			}
			l.mu.Lock()
			l.wasHandshook = true
			l.mu.Unlock()
			startHeartbeat()
			l.emit(Event{
				Kind:      EventKindConnected,
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				Timestamp: time.Now(),
			})
			continue
		}

		if frame.Cmd == wire.CmdHeartbeat {
			continue
		}

		l.dispatchFrame(frame)
	}
}

func (l *Listener) heartbeatLoop(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(l.opts.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			payload, _ := json.Marshal(map[string]any{"eventId": time.Now().UnixMilli()})
			raw := wire.EncodeWSFrame(wire.WSFrame{
				Version: wire.DefaultWSVersion,
				Cmd:     wire.CmdHeartbeat,
				SubCmd:  1,
				Body:    payload,
			})
			l.writeMu.Lock()
			err := conn.Write(ctx, websocket.MessageBinary, raw)
			l.writeMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func (l *Listener) handleCipherKey(body []byte) error {
	var env wire.WSFrameEnvelope
	if err := json.Unmarshal(body, &env); err == nil {
		if env.Key != "" {
			l.setCipherKey(env.Key)
			return nil
		}
		if len(env.Data) > 0 {
			var ck wire.WSCipherKeyBody
			if err := json.Unmarshal(env.Data, &ck); err == nil && ck.Key != "" {
				l.setCipherKey(ck.Key)
				return nil
			}
		}
	}
	var direct wire.WSCipherKeyBody
	if err := json.Unmarshal(body, &direct); err == nil && direct.Key != "" {
		l.setCipherKey(direct.Key)
		return nil
	}
	return errors.New("cipherKey missing in 1/1 frame")
}

func (l *Listener) setCipherKey(k string) {
	l.mu.Lock()
	l.cipherKey = k
	l.mu.Unlock()
}

func (l *Listener) getCipherKey() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cipherKey
}

func (l *Listener) dispatchFrame(frame wire.WSFrame) {
	// Only decrypt frames for commands we handle; skip unsolicited presence/metadata noise (e.g., 504, 621).
	var kind EventKind
	var isGroup bool
	switch frame.Cmd {
	case wire.CmdUserMsg:
		kind = EventKindMessage
	case wire.CmdGroupMsg:
		kind = EventKindMessage
		isGroup = true
	case wire.CmdUserUndo:
		kind = EventKindUndo
	case wire.CmdUserReceipt:
		kind = EventKindReceipt
	case wire.CmdGroupReceipt:
		kind = EventKindReceipt
		isGroup = true
	case wire.CmdOldUserMsgs, wire.CmdOldGroupMsgs:
		kind = EventKindOldMessages
		isGroup = frame.Cmd == wire.CmdOldGroupMsgs
	case wire.CmdSyncV2Sync, wire.CmdSyncV2Ack, wire.CmdSyncV2Notify:
		kind = EventKindSyncV2
	case wire.CmdNotice:
		kind = EventKindNotice
	case wire.CmdTyping:
		kind = EventKindTyping
	case wire.CmdReactionUser, wire.CmdReactionGroup, wire.CmdReactionAck:
		kind = EventKindReaction
		isGroup = frame.Cmd == wire.CmdReactionGroup
	default:
		return
	}

	decrypted, err := l.decryptFrameBody(frame.Body)
	if err != nil {
		l.opts.Logger.Warn("failed to decrypt WS frame", "account_id", l.opts.AccountID, "cmd", frame.Cmd, "sub_cmd", frame.SubCmd, "error", err)
		return
	}

	content, err := wire.UnmarshalWSContent(decrypted)
	if err != nil {
		l.opts.Logger.Debug("failed to unmarshal WS content", "account_id", l.opts.AccountID, "cmd", frame.Cmd, "error", err)
	}

	l.emit(Event{
		Kind:      kind,
		Cmd:       frame.Cmd,
		SubCmd:    frame.SubCmd,
		IsGroup:   isGroup,
		RawJSON:   decrypted,
		Content:   content,
		Timestamp: time.Now(),
	})
}

func (l *Listener) decryptFrameBody(body []byte) ([]byte, error) {
	if len(body) == 0 {
		return nil, nil
	}
	var env wire.WSFrameEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("decode WS frame envelope: %w", err)
	}
	if len(env.Data) == 0 {
		return body, nil
	}
	trimmed := strings.TrimSpace(string(env.Data))
	if trimmed == "" || trimmed == "null" {
		return body, nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var cipherStr string
		if err := json.Unmarshal(env.Data, &cipherStr); err != nil {
			return nil, err
		}
		return crypto.DecryptWSFrame(l.getCipherKey(), env.Encrypt, cipherStr)
	}
	if env.Encrypt == 1 || env.Encrypt == 2 || env.Encrypt == 3 {
		return crypto.DecryptWSFrame(l.getCipherKey(), env.Encrypt, trimmed)
	}
	return []byte(jsontext.Value(trimmed)), nil
}

func (l *Listener) emit(ev Event) {
	if l.opts.OnEvent != nil {
		l.opts.OnEvent(ev)
	}
}

func buildWSURL(rawURL string, apiVersion, apiType int) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", err
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	q := u.Query()
	if q.Get("zpw_ver") == "" {
		q.Set("zpw_ver", strconv.Itoa(apiVersion))
	}
	if q.Get("zpw_type") == "" {
		q.Set("zpw_type", strconv.Itoa(apiType))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// jitterDuration adds ±pct% random jitter to d so reconnects never synchronize into bursts.
func jitterDuration(d time.Duration, pct int) time.Duration {
	if d <= 0 || pct <= 0 {
		return d
	}
	delta := (d * time.Duration(pct)) / 100
	if delta <= 0 {
		return d
	}
	span := uint64(delta*2 + 1) // #nosec G115 -- delta > 0
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return d
	}
	offset := int64(binary.LittleEndian.Uint64(buf[:])%span) - int64(delta) // #nosec G115 -- bounded by delta
	return max(d+time.Duration(offset), 100*time.Millisecond)
}
