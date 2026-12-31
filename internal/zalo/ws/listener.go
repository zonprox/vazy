// Package ws implements the Personal Zalo binary WebSocket listener over
// github.com/coder/websocket, including the 1/1 cipherKey handshake, 2/1
// heartbeat loop, 16-byte-nonce AES-GCM frame decryption, and the strict
// 3000/3003 single-session non-loop guard.
package ws

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
)

const (
	defaultHeartbeatInterval  = 30 * time.Second
	minServerHeartbeat        = 30 * time.Second
	maxServerHeartbeat        = 150 * time.Second
	heartbeatWriteDeadline    = 10 * time.Second
	watchdogTickInterval      = 10 * time.Second
	watchdogIdlePingThreshold = 30 * time.Second
	watchdogIdleKillThreshold = 75 * time.Second
	watchdogPingTimeout       = 10 * time.Second
	watchdogSleepJumpThresh   = 15 * time.Second
	watchdogSleepProbeTimeout = 5 * time.Second
	maxWSReasonBytes          = 256
	maxOpenQueuePages         = 10
	slowCloseReconnectBackoff = 5 * time.Second
	defaultReadLimit          = 8 << 20 // 8 MiB
	maxReconnectBackoff       = 60 * time.Second
	jsonNullLiteral           = "null"
)

var (
	// ErrDuplicateSession is the parent sentinel returned when Zalo closes or frames 3000/3003.
	// Callers MUST NOT auto-reconnect on 3000 (and only conditionally on 3003 when opted in).
	ErrDuplicateSession = errors.New("zalo duplicate or kicked session")
	// ErrDuplicateConnection indicates explicit 3000 DuplicateConnection close or frame.
	ErrDuplicateConnection = fmt.Errorf("%w: duplicate connection (3000)", ErrDuplicateSession)
	// ErrKickedConnection indicates explicit 3003 KickConnection close.
	ErrKickedConnection = fmt.Errorf("%w: kicked connection (3003)", ErrDuplicateSession)
	// ErrSessionExpired indicates Zalo rejected the WS session due to expired auth (e.g. error_code 600).
	ErrSessionExpired = errors.New("zalo websocket session expired")
	// ErrNotConnected is returned when RequestWS or AwaitUpload is called without an active WS session.
	ErrNotConnected = errors.New("websocket not connected")

	wsANSIEscapeRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)
)

// EventKind identifies normalized WebSocket events emitted to AccountRuntime.
type EventKind string

const (
	EventKindConnected         EventKind = "connected"
	EventKindDisconnected      EventKind = "disconnected"
	EventKindClosed            EventKind = "closed"
	EventKindError             EventKind = "error"
	EventKindCipherKey         EventKind = "cipher_key"
	EventKindDuplicateSession  EventKind = "duplicate_session"
	EventKindMessage           EventKind = "message"
	EventKindOldMessages       EventKind = "old_messages"
	EventKindUndo              EventKind = "undo"
	EventKindDelete            EventKind = "delete"
	EventKindReaction          EventKind = "reaction"
	EventKindOldReactions      EventKind = "old_reactions"
	EventKindTyping            EventKind = "typing"
	EventKindSeenMessages      EventKind = "seen_messages"
	EventKindDeliveredMessages EventKind = "delivered_messages"
	EventKindReceipt           EventKind = "receipt"
	EventKindUploadAttachment  EventKind = "upload_attachment"
	EventKindFriendEvent       EventKind = "friend_event"
	EventKindGroupEvent        EventKind = "group_event"
	EventKindSyncEvent         EventKind = "sync_event"
	EventKindUnreadCleared     EventKind = "unread_cleared"
	EventKindNotice            EventKind = "notice"
	EventKindSyncV2            EventKind = "sync_v2"
)

// UploadResult holds the async file/video upload callback resolved from cmd 601 (act_type: "file").
type UploadResult struct {
	ClientFileID string `json:"client_file_id"`
	FileID       string `json:"file_id"`
	FileURL      string `json:"file_url"`
}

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
	Control   *wire.WSControlWire
	Timestamp time.Time
}

// Options configures a Personal Zalo WebSocket Listener.
type Options struct {
	AccountID             string
	WSURLs                []string
	HTTPClient            *http.Client
	UserAgent             string
	APIVersion            int
	APIType               int
	HeartbeatInterval     time.Duration
	CloseAndRetryCodes    []int
	Logger                *slog.Logger
	Now                   func() time.Time
	OnEvent               func(Event)
	OnConsecutiveFailures func(ctx context.Context, failures int)
}

// Listener manages the Personal Zalo WebSocket connection, heartbeat, RPC correlation, and frame decoding.
type Listener struct {
	opts Options

	mu           sync.Mutex
	conn         *websocket.Conn
	cipherKey    string
	wasHandshook bool
	writeMu      sync.Mutex

	hbIntervalNs atomic.Int64
	hbUpdateCh   chan struct{}

	reqSeq     atomic.Uint64
	rpcMu      sync.Mutex
	pendingRPC map[string]pendingRPCWaiter

	uploadMu       sync.Mutex
	pendingUploads map[string]chan uploadWaitResult
	recentUploads  map[string]UploadResult
	recentOrder    []string
}

type pendingRPCWaiter struct {
	cmd uint16
	seq uint64
	ch  chan rpcResult
}

type rpcResult struct {
	data jsontext.Value
	err  error
}

type uploadWaitResult struct {
	result UploadResult
	err    error
}

const maxRecentUploads = 64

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
	l := &Listener{
		opts:           opts,
		hbUpdateCh:     make(chan struct{}, 1),
		pendingRPC:     make(map[string]pendingRPCWaiter),
		pendingUploads: make(map[string]chan uploadWaitResult),
		recentUploads:  make(map[string]UploadResult),
	}
	l.hbIntervalNs.Store(opts.HeartbeatInterval.Nanoseconds())
	return l, nil
}

func (l *Listener) now() time.Time {
	if l != nil && l.opts.Now != nil {
		return l.opts.Now()
	}
	return time.Now()
}

// UpdateWSURLs replaces the WebSocket endpoint rotation list safely.
func (l *Listener) UpdateWSURLs(urls []string) {
	if l == nil || len(urls) == 0 {
		return
	}
	cp := make([]string, 0, len(urls))
	for _, u := range urls {
		if trimmed := strings.TrimSpace(u); trimmed != "" {
			cp = append(cp, trimmed)
		}
	}
	if len(cp) == 0 {
		return
	}
	l.mu.Lock()
	l.opts.WSURLs = cp
	l.mu.Unlock()
}

type wsCloseError struct {
	code int
	err  error
}

func (e wsCloseError) Error() string {
	return e.err.Error()
}

func (e wsCloseError) Unwrap() error {
	return e.err
}

// Run connects and maintains the WebSocket session until ctx is cancelled,
// ErrDuplicateSession, or ErrSessionExpired occurs. Transient disconnects retry
// with bounded backoff; 3000 (DuplicateConnection), 3003 (KickConnection), and
// 600 (SessionExpired) exit immediately without retry.
func (l *Listener) Run(ctx context.Context) error {
	backoff := time.Second
	endpointIdx := 0
	consecutiveFailures := 0

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		l.mu.Lock()
		wsURLs := l.opts.WSURLs
		l.mu.Unlock()
		if len(wsURLs) == 0 {
			return errors.New("no WS URLs configured")
		}
		wsURL := wsURLs[endpointIdx%len(wsURLs)]
		endpointIdx++

		err := l.connectAndServe(ctx, wsURL)
		if errors.Is(err, ErrDuplicateSession) || errors.Is(err, ErrSessionExpired) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		l.mu.Lock()
		handshook := l.wasHandshook
		if handshook {
			backoff = time.Second
			l.wasHandshook = false
			consecutiveFailures = 0
		} else {
			consecutiveFailures++
		}
		l.mu.Unlock()

		waitBackoff := backoff
		var closeErr wsCloseError
		if errors.As(err, &closeErr) && closeErr.code >= 3000 {
			waitBackoff = max(backoff, slowCloseReconnectBackoff)
		}
		waitBackoff = min(waitBackoff, maxReconnectBackoff)

		l.emit(Event{
			Kind:      EventKindDisconnected,
			CloseCode: closeErr.code,
			Reason:    sanitizeWSReason(errString(err)),
			Timestamp: l.now(),
		})

		timer := time.NewTimer(jitterDuration(waitBackoff, 20))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff = min(waitBackoff*2, maxReconnectBackoff)

		if consecutiveFailures >= 3 && l.opts.OnConsecutiveFailures != nil {
			l.opts.OnConsecutiveFailures(ctx, consecutiveFailures)
		}
	}
}

// RunOnce performs a single connection lifecycle without reconnecting on disconnect.
func (l *Listener) RunOnce(ctx context.Context) error {
	return l.connectAndServe(ctx, l.opts.WSURLs[0])
}

// IsConnected reports whether the WebSocket connection is active and the 1/1 handshake completed.
func (l *Listener) IsConnected() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	connected := l.conn != nil && l.wasHandshook
	l.mu.Unlock()
	return connected
}

// SendFrame encodes and transmits a binary WS frame on the active connection.
func (l *Listener) SendFrame(ctx context.Context, frame wire.WSFrame) error {
	l.mu.Lock()
	conn := l.conn
	l.mu.Unlock()
	if conn == nil {
		return ErrNotConnected
	}

	raw := wire.EncodeWSFrame(frame)
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	return conn.Write(ctx, websocket.MessageBinary, raw)
}

// RequestWS sends a correlated RPC WS frame with a unique reqId ("req_<seq>") and awaits
// the matching decrypted response payload without emitting duplicate OnEvent notifications.
func (l *Listener) RequestWS(ctx context.Context, cmd uint16, subCmd uint8, data map[string]any) (jsontext.Value, error) {
	l.mu.Lock()
	connected := l.conn != nil
	l.mu.Unlock()
	if !connected {
		return nil, ErrNotConnected
	}

	seq := l.reqSeq.Add(1)
	reqID := fmt.Sprintf("req_%d", seq)
	payload := make(map[string]any, len(data)+1)
	maps.Copy(payload, data)
	payload["reqId"] = reqID

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal WS RPC request: %w", err)
	}

	ch := make(chan rpcResult, 1)
	l.rpcMu.Lock()
	l.pendingRPC[reqID] = pendingRPCWaiter{cmd: cmd, seq: seq, ch: ch}
	l.rpcMu.Unlock()

	defer func() {
		l.rpcMu.Lock()
		delete(l.pendingRPC, reqID)
		l.rpcMu.Unlock()
	}()

	if err := l.SendFrame(ctx, wire.WSFrame{
		Version: wire.DefaultWSVersion,
		Cmd:     cmd,
		SubCmd:  subCmd,
		Body:    body,
	}); err != nil {
		return nil, err
	}

	select {
	case res := <-ch:
		return res.data, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// AwaitUpload waits for a cmd 601 (act_type: "file") upload_attachment callback matching clientFileID.
func (l *Listener) AwaitUpload(ctx context.Context, clientFileID string) (UploadResult, error) {
	id := strings.TrimSpace(clientFileID)
	if id == "" {
		return UploadResult{}, errors.New("clientFileID must not be empty")
	}

	l.uploadMu.Lock()
	if cached, ok := l.recentUploads[id]; ok {
		delete(l.recentUploads, id)
		l.uploadMu.Unlock()
		return cached, nil
	}
	l.mu.Lock()
	connected := l.conn != nil
	l.mu.Unlock()
	if !connected {
		l.uploadMu.Unlock()
		return UploadResult{}, ErrNotConnected
	}
	ch := make(chan uploadWaitResult, 1)
	l.pendingUploads[id] = ch
	l.uploadMu.Unlock()

	defer func() {
		l.uploadMu.Lock()
		delete(l.pendingUploads, id)
		l.uploadMu.Unlock()
	}()

	select {
	case res := <-ch:
		return res.result, res.err
	case <-ctx.Done():
		return UploadResult{}, ctx.Err()
	}
}

func (l *Listener) connectAndServe(ctx context.Context, rawURL string) error {
	targetURL, err := buildWSURL(rawURL, l.opts.APIVersion, l.opts.APIType, l.now().UnixMilli())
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

	var lastInboundAtUnixMs atomic.Int64
	lastInboundAtUnixMs.Store(l.now().UnixMilli())

	dialOpts := &websocket.DialOptions{
		HTTPClient: l.opts.HTTPClient,
		HTTPHeader: headers,
		OnPongReceived: func(_ context.Context, _ []byte) {
			lastInboundAtUnixMs.Store(l.now().UnixMilli())
		},
	}
	conn, resp, err := websocket.Dial(ctx, targetURL, dialOpts)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return fmt.Errorf("dial WS: %w", err)
	}
	conn.SetReadLimit(defaultReadLimit)
	lastInboundAtUnixMs.Store(l.now().UnixMilli())

	l.mu.Lock()
	l.conn = conn
	l.cipherKey = ""
	l.mu.Unlock()

	defer func() {
		l.failPendingWaiters(ErrNotConnected)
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
	wg.Go(func() {
		l.watchdogLoop(connCtx, conn, &lastInboundAtUnixMs, &wg)
	})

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
			rawReason := errString(err)
			if closeErr, ok := errors.AsType[websocket.CloseError](err); ok && closeErr.Reason != "" {
				rawReason = closeErr.Reason
			}
			cleanReason := sanitizeWSReason(rawReason)

			if code == int(wire.CmdDuplicateConn) {
				l.failPendingWaiters(fmt.Errorf("%w: close code %d", ErrDuplicateConnection, code))
				l.emit(Event{
					Kind:      EventKindDuplicateSession,
					CloseCode: code,
					Reason:    cleanReason,
					Timestamp: l.now(),
				})
				return fmt.Errorf("%w: close code %d", ErrDuplicateConnection, code)
			}
			if code == wire.CloseKickConn {
				l.failPendingWaiters(fmt.Errorf("%w: close code %d", ErrKickedConnection, code))
				l.emit(Event{
					Kind:      EventKindDuplicateSession,
					CloseCode: code,
					Reason:    cleanReason,
					Timestamp: l.now(),
				})
				return fmt.Errorf("%w: close code %d", ErrKickedConnection, code)
			}
			l.failPendingWaiters(err)
			switch websocket.CloseStatus(err) {
			case websocket.StatusNormalClosure, websocket.StatusGoingAway:
				l.emit(Event{
					Kind:      EventKindClosed,
					CloseCode: code,
					Reason:    cleanReason,
					Timestamp: l.now(),
				})
			default:
				if ctx.Err() == nil {
					l.emit(Event{
						Kind:      EventKindError,
						CloseCode: code,
						Reason:    cleanReason,
						Timestamp: l.now(),
					})
				}
			}
			if code > 0 {
				return wsCloseError{code: code, err: err}
			}
			return err
		}
		lastInboundAtUnixMs.Store(l.now().UnixMilli())
		if msgType != websocket.MessageBinary && msgType != websocket.MessageText {
			continue
		}

		frame, err := wire.DecodeWSFrame(raw)
		if err != nil {
			l.opts.Logger.Warn("ignoring malformed WS frame", "account_id", l.opts.AccountID, "error", err)
			continue
		}

		if frame.Cmd == wire.CmdDuplicateConn {
			l.failPendingWaiters(fmt.Errorf("%w: frame cmd 3000", ErrDuplicateConnection))
			l.emit(Event{
				Kind:      EventKindDuplicateSession,
				Cmd:       frame.Cmd,
				CloseCode: int(wire.CmdDuplicateConn),
				Reason:    "DuplicateConnection (3000) frame received",
				Timestamp: l.now(),
			})
			_ = conn.Close(websocket.StatusNormalClosure, "duplicate session")
			return fmt.Errorf("%w: frame cmd 3000", ErrDuplicateConnection)
		}

		if frame.Cmd == wire.CmdCipherKey && frame.SubCmd == 1 {
			hs, err := l.handleCipherKey(frame.Body)
			if err != nil {
				cleanErr := sanitizeWSReason(err.Error())
				l.opts.Logger.Warn("failed to parse cipherKey frame", "account_id", l.opts.AccountID, "error", cleanErr)
				l.emit(Event{
					Kind:      EventKindError,
					Cmd:       frame.Cmd,
					SubCmd:    frame.SubCmd,
					Reason:    cleanErr,
					Timestamp: l.now(),
				})
				if errors.Is(err, ErrSessionExpired) {
					l.failPendingWaiters(err)
					_ = conn.CloseNow()
					return err
				}
				continue
			}
			if hs.pingInterval > 0 {
				clamped := clampHeartbeatInterval(time.Duration(hs.pingInterval) * time.Millisecond)
				l.hbIntervalNs.Store(clamped.Nanoseconds())
				select {
				case l.hbUpdateCh <- struct{}{}:
				default:
				}
			}
			l.mu.Lock()
			l.wasHandshook = true
			l.mu.Unlock()
			startHeartbeat()
			now := l.now()
			l.emit(Event{
				Kind:      EventKindConnected,
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				Timestamp: now,
			})
			l.emit(Event{
				Kind:      EventKindCipherKey,
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				Timestamp: now,
			})
			if len(hs.qCmds) > 0 || len(hs.ctrlQCmds) > 0 {
				qCmds := hs.qCmds
				ctrlQCmds := hs.ctrlQCmds
				wg.Go(func() {
					l.processOpenQueues(connCtx, qCmds, ctrlQCmds)
				})
			}
			continue
		}

		if frame.Cmd == wire.CmdHeartbeat {
			continue
		}

		if err := l.dispatchFrameErr(frame); errors.Is(err, ErrSessionExpired) {
			l.failPendingWaiters(err)
			_ = conn.CloseNow()
			return err
		}
	}
}

func clampHeartbeatInterval(d time.Duration) time.Duration {
	if d < minServerHeartbeat {
		return minServerHeartbeat
	}
	if d > maxServerHeartbeat {
		return maxServerHeartbeat
	}
	return d
}

func (l *Listener) currentHeartbeatInterval() time.Duration {
	ns := l.hbIntervalNs.Load()
	if ns <= 0 {
		return defaultHeartbeatInterval
	}
	return time.Duration(ns)
}

func (l *Listener) heartbeatLoop(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(l.currentHeartbeatInterval())
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-l.hbUpdateCh:
			ticker.Reset(l.currentHeartbeatInterval())
		case <-ticker.C:
			payload, _ := json.Marshal(map[string]any{"eventId": l.now().UnixMilli()})
			raw := wire.EncodeWSFrame(wire.WSFrame{
				Version: wire.DefaultWSVersion,
				Cmd:     wire.CmdHeartbeat,
				SubCmd:  1,
				Body:    payload,
			})
			writeCtx, cancelWrite := context.WithTimeout(ctx, heartbeatWriteDeadline)
			l.writeMu.Lock()
			err := conn.Write(writeCtx, websocket.MessageBinary, raw)
			l.writeMu.Unlock()
			cancelWrite()
			if err != nil {
				if ctx.Err() == nil {
					_ = conn.CloseNow()
				}
				return
			}
		}
	}
}

func (l *Listener) watchdogLoop(ctx context.Context, conn *websocket.Conn, lastInboundAtUnixMs *atomic.Int64, wg *sync.WaitGroup) {
	ticker := time.NewTicker(watchdogTickInterval)
	defer ticker.Stop()

	prevWall := l.now()
	var pingInFlight atomic.Bool

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := l.now()
			wallDelta := now.Sub(prevWall)
			prevWall = now

			if wallDelta > watchdogSleepJumpThresh {
				probeCtx, cancelProbe := context.WithTimeout(ctx, watchdogSleepProbeTimeout)
				err := conn.Ping(probeCtx)
				cancelProbe()
				if err != nil {
					if ctx.Err() == nil {
						l.opts.Logger.Warn("WS sleep-jump liveness probe failed; forcing reconnect", "account_id", l.opts.AccountID, "wall_delta", wallDelta.String(), "error", sanitizeWSReason(err.Error()))
						_ = conn.CloseNow()
					}
					return
				}
				lastInboundAtUnixMs.Store(l.now().UnixMilli())
				continue
			}

			idle := now.Sub(time.UnixMilli(lastInboundAtUnixMs.Load()))
			if idle >= watchdogIdleKillThreshold {
				l.opts.Logger.Warn("WS connection idle threshold exceeded; forcing reconnect", "account_id", l.opts.AccountID, "idle", idle.String())
				_ = conn.CloseNow()
				return
			}
			if idle >= watchdogIdlePingThreshold && pingInFlight.CompareAndSwap(false, true) {
				wg.Go(func() {
					defer pingInFlight.Store(false)
					pingCtx, cancelPing := context.WithTimeout(ctx, watchdogPingTimeout)
					err := conn.Ping(pingCtx)
					cancelPing()
					if err == nil {
						lastInboundAtUnixMs.Store(l.now().UnixMilli())
					}
				})
			}
		}
	}
}

type cipherKeyHandshake struct {
	key          string
	pingInterval int64
	qCmds        []jsontext.Value
	ctrlQCmds    []jsontext.Value
}

func (l *Listener) handleCipherKey(body []byte) (cipherKeyHandshake, error) {
	var top struct {
		ErrorCode    int                `json:"error_code"`
		ErrorMessage string             `json:"error_message"`
		Key          string             `json:"key"`
		PingInterval wire.FlexibleInt64 `json:"pingInterval"`
		QCmds        []jsontext.Value   `json:"qCmds"`
		CtrlQCmds    []jsontext.Value   `json:"ctrl_qCmds"`
		Data         jsontext.Value     `json:"data"`
	}
	if err := json.Unmarshal(body, &top); err == nil {
		if top.ErrorCode == 600 {
			return cipherKeyHandshake{}, fmt.Errorf("%w: %s", ErrSessionExpired, sanitizeWSReason(top.ErrorMessage))
		}
		hs := cipherKeyHandshake{
			key:          top.Key,
			pingInterval: int64(top.PingInterval),
			qCmds:        top.QCmds,
			ctrlQCmds:    top.CtrlQCmds,
		}
		if len(top.Data) > 0 && bytesTrimPrefixBrace(top.Data) {
			var dataObj struct {
				ErrorCode    int                `json:"error_code"`
				ErrorMessage string             `json:"error_message"`
				Key          string             `json:"key"`
				PingInterval wire.FlexibleInt64 `json:"pingInterval"`
				QCmds        []jsontext.Value   `json:"qCmds"`
				CtrlQCmds    []jsontext.Value   `json:"ctrl_qCmds"`
			}
			if err := json.Unmarshal(top.Data, &dataObj); err == nil {
				if dataObj.ErrorCode == 600 {
					return cipherKeyHandshake{}, fmt.Errorf("%w: %s", ErrSessionExpired, sanitizeWSReason(dataObj.ErrorMessage))
				}
				if hs.key == "" {
					hs.key = dataObj.Key
				}
				if dataObj.PingInterval > 0 {
					hs.pingInterval = int64(dataObj.PingInterval)
				}
				if len(dataObj.QCmds) > 0 {
					hs.qCmds = dataObj.QCmds
				}
				if len(dataObj.CtrlQCmds) > 0 {
					hs.ctrlQCmds = dataObj.CtrlQCmds
				}
			}
		}
		if hs.key != "" {
			l.setCipherKey(hs.key)
			return hs, nil
		}
	}
	var direct wire.WSCipherKeyBody
	if err := json.Unmarshal(body, &direct); err == nil && direct.Key != "" {
		l.setCipherKey(direct.Key)
		return cipherKeyHandshake{key: direct.Key}, nil
	}
	return cipherKeyHandshake{}, errors.New("cipherKey missing in 1/1 frame")
}

func bytesTrimPrefixBrace(v jsontext.Value) bool {
	s := strings.TrimSpace(string(v))
	return strings.HasPrefix(s, "{")
}

func (l *Listener) processOpenQueues(ctx context.Context, qCmds, ctrlQCmds []jsontext.Value) {
	all := make([]jsontext.Value, 0, len(qCmds)+len(ctrlQCmds))
	all = append(all, qCmds...)
	all = append(all, ctrlQCmds...)
	for i, rawItem := range all {
		if i >= maxOpenQueuePages || ctx.Err() != nil {
			return
		}
		l.processOpenQueueItem(ctx, rawItem)
	}
}

func (l *Listener) processOpenQueueItem(ctx context.Context, rawItem jsontext.Value) {
	trimmed := strings.TrimSpace(string(rawItem))
	if trimmed == "" || trimmed == jsonNullLiteral {
		return
	}
	if strings.HasPrefix(trimmed, "\"") {
		var b64 string
		if err := json.Unmarshal(rawItem, &b64); err == nil && b64 != "" {
			if rawFrame, decErr := base64.StdEncoding.DecodeString(b64); decErr == nil {
				if frame, fErr := wire.DecodeWSFrame(rawFrame); fErr == nil {
					l.dispatchFrame(frame)
				}
			}
		}
		return
	}
	if !strings.HasPrefix(trimmed, "{") {
		var cmdNum uint16
		if err := json.Unmarshal(rawItem, &cmdNum); err == nil && cmdNum > 0 && isHandledWSCmd(cmdNum) {
			l.pullQueuePaginated(ctx, cmdNum, 0, nil)
		}
		return
	}

	var desc struct {
		Cmd       uint16         `json:"cmd"`
		SubCmd    uint8          `json:"subCmd"`
		Encrypt   int            `json:"encrypt"`
		Body      string         `json:"body"`
		Data      jsontext.Value `json:"data"`
		Params    map[string]any `json:"params"`
		ReqData   map[string]any `json:"reqData"`
		Msgs      jsontext.Value `json:"msgs"`
		GroupMsgs jsontext.Value `json:"groupMsgs"`
		Controls  jsontext.Value `json:"controls"`
		Actions   jsontext.Value `json:"actions"`
	}
	if err := json.Unmarshal(rawItem, &desc); err != nil {
		return
	}
	// Inline queued payload ready to dispatch directly without RPC round-trip.
	if desc.Body != "" {
		if rawFrame, decErr := base64.StdEncoding.DecodeString(desc.Body); decErr == nil {
			if frame, fErr := wire.DecodeWSFrame(rawFrame); fErr == nil {
				l.dispatchFrame(frame)
				return
			}
		}
	}
	if len(desc.Msgs) > 0 || len(desc.GroupMsgs) > 0 || len(desc.Controls) > 0 || len(desc.Actions) > 0 {
		cmd := desc.Cmd
		if cmd == 0 {
			switch {
			case len(desc.Controls) > 0:
				cmd = wire.CmdNotice
			case len(desc.GroupMsgs) > 0:
				cmd = wire.CmdGroupMsg
			default:
				cmd = wire.CmdUserMsg
			}
		}
		l.dispatchDecryptedPayload(cmd, desc.SubCmd, []byte(trimmed))
		return
	}
	if len(desc.Data) > 0 {
		dTrim := strings.TrimSpace(string(desc.Data))
		if dTrim != "" && dTrim != jsonNullLiteral && desc.Params == nil && desc.ReqData == nil {
			cmd := desc.Cmd
			if cmd == 0 {
				cmd = wire.CmdNotice
			}
			envBytes, _ := json.Marshal(map[string]any{
				"encrypt": desc.Encrypt,
				"data":    desc.Data,
			})
			l.dispatchFrame(wire.WSFrame{
				Version: wire.DefaultWSVersion,
				Cmd:     cmd,
				SubCmd:  desc.SubCmd,
				Body:    envBytes,
			})
			return
		}
	}

	if desc.Cmd > 0 {
		reqParams := desc.Params
		if reqParams == nil {
			reqParams = desc.ReqData
		}
		l.pullQueuePaginated(ctx, desc.Cmd, desc.SubCmd, reqParams)
	}
}

func (l *Listener) pullQueuePaginated(ctx context.Context, cmd uint16, subCmd uint8, initialParams map[string]any) {
	params := make(map[string]any)
	maps.Copy(params, initialParams)
	var prevCursor string
	for range maxOpenQueuePages {
		if ctx.Err() != nil {
			return
		}
		resp, err := l.RequestWS(ctx, cmd, subCmd, params)
		if err != nil {
			return
		}
		l.dispatchDecryptedPayload(cmd, subCmd, resp)

		var page struct {
			HasMore    bool                `json:"hasMore"`
			HasMoreSn  bool                `json:"has_more"`
			More       bool                `json:"more"`
			Cursor     wire.FlexibleString `json:"cursor"`
			NextCursor wire.FlexibleString `json:"nextCursor"`
			LastID     wire.FlexibleString `json:"lastId"`
			Data       struct {
				HasMore    bool                `json:"hasMore"`
				HasMoreSn  bool                `json:"has_more"`
				More       bool                `json:"more"`
				Cursor     wire.FlexibleString `json:"cursor"`
				NextCursor wire.FlexibleString `json:"nextCursor"`
				LastID     wire.FlexibleString `json:"lastId"`
			} `json:"data"`
		}
		if err := json.Unmarshal(resp, &page); err != nil {
			return
		}
		hasMore := page.HasMore || page.HasMoreSn || page.More || page.Data.HasMore || page.Data.HasMoreSn || page.Data.More
		if !hasMore {
			return
		}
		nextCursor := string(firstFlexStr(page.NextCursor, page.Cursor, page.LastID, page.Data.NextCursor, page.Data.Cursor, page.Data.LastID))
		if nextCursor == "" || nextCursor == prevCursor {
			return
		}
		prevCursor = nextCursor
		params["cursor"] = nextCursor
		params["lastId"] = nextCursor
	}
}

func firstFlexStr(vals ...wire.FlexibleString) wire.FlexibleString {
	for _, v := range vals {
		if strings.TrimSpace(string(v)) != "" {
			return v
		}
	}
	return ""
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

func isHandledWSCmd(cmd uint16) bool {
	switch cmd {
	case wire.CmdUserMsg,
		wire.CmdGroupMsg,
		wire.CmdUserE2EEMsg,
		wire.CmdGroupE2EEMsg,
		wire.CmdUserReceipt,
		wire.CmdGroupReceipt,
		wire.CmdUserUnreadCleared,
		wire.CmdGroupUnreadCleared,
		wire.CmdOldUserMsgs,
		wire.CmdOldGroupMsgs,
		wire.CmdSyncV2Sync,
		wire.CmdSyncV2Ack,
		wire.CmdSyncV2Notify,
		wire.CmdNotice,
		wire.CmdTyping,
		wire.CmdReactionUser,
		wire.CmdReactionGroup,
		wire.CmdReactionAck,
		wire.CmdFriendsChanged,
		wire.CmdCloudSync:
		return true
	default:
		return false
	}
}

func (l *Listener) hasPendingRPC() bool {
	l.rpcMu.Lock()
	n := len(l.pendingRPC)
	l.rpcMu.Unlock()
	return n > 0
}

func (l *Listener) dispatchFrame(frame wire.WSFrame) {
	_ = l.dispatchFrameErr(frame)
}

func (l *Listener) dispatchFrameErr(frame wire.WSFrame) error {
	if !isHandledWSCmd(frame.Cmd) && !l.hasPendingRPC() {
		l.opts.Logger.Debug("ignoring unhandled WS cmd", "account_id", l.opts.AccountID, "cmd", frame.Cmd, "sub_cmd", frame.SubCmd)
		return nil
	}

	decrypted, err := l.decryptFrameBody(frame.Body)
	if err != nil {
		cleanErr := sanitizeWSReason(err.Error())
		l.opts.Logger.Warn("failed to decrypt WS frame", "account_id", l.opts.AccountID, "cmd", frame.Cmd, "sub_cmd", frame.SubCmd, "error", cleanErr)
		l.emit(Event{
			Kind:      EventKindError,
			Cmd:       frame.Cmd,
			SubCmd:    frame.SubCmd,
			Reason:    cleanErr,
			Timestamp: l.now(),
		})
		return err
	}

	// Correlation precedence: inspect reqId right after decryptFrameBody ONLY when an RPC waiter is active,
	// avoiding unnecessary JSON unmarshaling on every regular incoming message frame.
	if l.hasPendingRPC() && l.resolveRPC(frame.Cmd, extractReqID(decrypted), decrypted) {
		return nil
	}

	l.dispatchDecryptedPayload(frame.Cmd, frame.SubCmd, decrypted)
	return nil
}

func (l *Listener) dispatchDecryptedPayload(cmd uint16, subCmd uint8, decrypted []byte) {
	content, err := wire.UnmarshalWSContent(decrypted)
	if err != nil {
		l.opts.Logger.Debug("failed to unmarshal WS content", "account_id", l.opts.AccountID, "cmd", cmd, "error", err)
	}

	now := l.now()
	switch cmd {
	case wire.CmdUserMsg, wire.CmdGroupMsg, wire.CmdUserE2EEMsg, wire.CmdGroupE2EEMsg:
		isGroup := cmd == wire.CmdGroupMsg || cmd == wire.CmdGroupE2EEMsg
		if content.HasMessages() {
			l.emit(Event{
				Kind:      EventKindMessage,
				Cmd:       cmd,
				SubCmd:    subCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
		if len(content.UndoActions()) > 0 {
			l.emit(Event{
				Kind:      EventKindUndo,
				Cmd:       cmd,
				SubCmd:    subCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
		if content.HasDeletes() {
			l.emit(Event{
				Kind:      EventKindDelete,
				Cmd:       cmd,
				SubCmd:    subCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
		if len(content.Reactions) > 0 {
			l.emit(Event{
				Kind:      EventKindReaction,
				Cmd:       cmd,
				SubCmd:    subCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
	case wire.CmdOldUserMsgs, wire.CmdOldGroupMsgs:
		l.emit(Event{
			Kind:      EventKindOldMessages,
			Cmd:       cmd,
			SubCmd:    subCmd,
			IsGroup:   cmd == wire.CmdOldGroupMsgs,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdUserReceipt, wire.CmdGroupReceipt:
		isGroup := cmd == wire.CmdGroupReceipt
		hasSeen := len(content.Seens) > 0 || len(content.GroupSeens) > 0
		hasDelivered := len(content.Delivereds) > 0
		for _, r := range content.Receipts {
			if r.Status == 2 {
				hasSeen = true
			} else {
				hasDelivered = true
			}
		}
		if hasDelivered || !hasSeen {
			l.emit(Event{
				Kind:      EventKindDeliveredMessages,
				Cmd:       cmd,
				SubCmd:    subCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
		if hasSeen {
			l.emit(Event{
				Kind:      EventKindSeenMessages,
				Cmd:       cmd,
				SubCmd:    subCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
	case wire.CmdUserUnreadCleared, wire.CmdGroupUnreadCleared:
		l.emit(Event{
			Kind:      EventKindUnreadCleared,
			Cmd:       cmd,
			SubCmd:    subCmd,
			IsGroup:   cmd == wire.CmdGroupUnreadCleared,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdReactionUser, wire.CmdReactionGroup: // 610 / 611 = old_reactions
		l.emit(Event{
			Kind:      EventKindOldReactions,
			Cmd:       cmd,
			SubCmd:    subCmd,
			IsGroup:   cmd == wire.CmdReactionGroup,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdReactionAck: // 612 = live reaction
		l.emit(Event{
			Kind:      EventKindReaction,
			Cmd:       cmd,
			SubCmd:    subCmd,
			IsGroup:   len(content.ReactGroups) > 0,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdTyping:
		l.emit(Event{
			Kind:      EventKindTyping,
			Cmd:       cmd,
			SubCmd:    subCmd,
			IsGroup:   content.GroupTyping != nil,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdFriendsChanged:
		if len(content.Controls) == 0 {
			l.emit(Event{
				Kind:      EventKindFriendEvent,
				Cmd:       cmd,
				SubCmd:    subCmd,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
			return
		}
		for i := range content.Controls {
			ctrl := content.Controls[i]
			l.emit(Event{
				Kind:      EventKindFriendEvent,
				Cmd:       cmd,
				SubCmd:    subCmd,
				RawJSON:   decrypted,
				Content:   content,
				Control:   &ctrl,
				Timestamp: now,
			})
		}
	case wire.CmdCloudSync:
		if len(content.Controls) == 0 {
			l.emit(Event{
				Kind:      EventKindSyncEvent,
				Cmd:       cmd,
				SubCmd:    subCmd,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
			return
		}
		for i := range content.Controls {
			ctrl := content.Controls[i]
			l.emit(Event{
				Kind:      EventKindSyncEvent,
				Cmd:       cmd,
				SubCmd:    subCmd,
				RawJSON:   decrypted,
				Content:   content,
				Control:   &ctrl,
				Timestamp: now,
			})
		}
	case wire.CmdNotice:
		if len(content.Controls) == 0 {
			l.emit(Event{
				Kind:      EventKindNotice,
				Cmd:       cmd,
				SubCmd:    subCmd,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
			return
		}
		for i := range content.Controls {
			ctrl := content.Controls[i]
			// Zalo emits both join + join_reject on approval and both req + req_v2 on friend requests.
			if ctrl.EventCategory == "group_event" && strings.EqualFold(ctrl.Act, "join_reject") {
				continue
			}
			if ctrl.EventCategory == "friend_event" && strings.EqualFold(ctrl.Act, "req") {
				continue
			}
			switch ctrl.EventCategory {
			case "upload_attachment":
				l.resolveUpload(ctrl)
				l.emit(Event{
					Kind:      EventKindUploadAttachment,
					Cmd:       cmd,
					SubCmd:    subCmd,
					RawJSON:   decrypted,
					Content:   content,
					Control:   &ctrl,
					Timestamp: now,
				})
			case "friend_event":
				l.emit(Event{
					Kind:      EventKindFriendEvent,
					Cmd:       cmd,
					SubCmd:    subCmd,
					RawJSON:   decrypted,
					Content:   content,
					Control:   &ctrl,
					Timestamp: now,
				})
			case "group_event":
				l.emit(Event{
					Kind:      EventKindGroupEvent,
					Cmd:       cmd,
					SubCmd:    subCmd,
					IsGroup:   true,
					RawJSON:   decrypted,
					Content:   content,
					Control:   &ctrl,
					Timestamp: now,
				})
			case "sync_event":
				l.emit(Event{
					Kind:      EventKindSyncEvent,
					Cmd:       cmd,
					SubCmd:    subCmd,
					RawJSON:   decrypted,
					Content:   content,
					Control:   &ctrl,
					Timestamp: now,
				})
			case "delete_msg":
				if len(ctrl.Deletes) > 0 {
					l.emit(Event{
						Kind:      EventKindDelete,
						Cmd:       cmd,
						SubCmd:    subCmd,
						IsGroup:   ctrl.GroupID != "",
						RawJSON:   decrypted,
						Content:   wire.WSContentWire{Deletes: ctrl.Deletes},
						Control:   &ctrl,
						Timestamp: now,
					})
				}
			default:
				l.emit(Event{
					Kind:      EventKindNotice,
					Cmd:       cmd,
					SubCmd:    subCmd,
					RawJSON:   decrypted,
					Content:   content,
					Control:   &ctrl,
					Timestamp: now,
				})
			}
		}
	case wire.CmdSyncV2Sync, wire.CmdSyncV2Ack, wire.CmdSyncV2Notify:
		l.emit(Event{
			Kind:      EventKindSyncV2,
			Cmd:       cmd,
			SubCmd:    subCmd,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	}
}

func extractReqID(decrypted []byte) string {
	trimmed := strings.TrimSpace(string(decrypted))
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var probe struct {
		ReqID string `json:"reqId"`
		Data  struct {
			ReqID string `json:"reqId"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(trimmed), &probe); err != nil {
		return ""
	}
	if probe.ReqID != "" {
		return probe.ReqID
	}
	return probe.Data.ReqID
}

func (l *Listener) resolveRPC(cmd uint16, reqID string, decrypted []byte) bool {
	l.rpcMu.Lock()
	var (
		waiter pendingRPCWaiter
		ok     bool
	)
	if reqID != "" {
		waiter, ok = l.pendingRPC[reqID]
		if ok {
			delete(l.pendingRPC, reqID)
		}
	} else {
		// Fall back to the oldest pending request with matching cmd when the server omits reqId.
		var oldestKey string
		for k, w := range l.pendingRPC {
			if w.cmd != cmd {
				continue
			}
			if !ok || w.seq < waiter.seq {
				oldestKey = k
				waiter = w
				ok = true
			}
		}
		if ok {
			delete(l.pendingRPC, oldestKey)
		}
	}
	l.rpcMu.Unlock()
	if !ok {
		return false
	}
	cp := make([]byte, len(decrypted))
	copy(cp, decrypted)
	select {
	case waiter.ch <- rpcResult{data: jsontext.Value(cp)}:
	default:
	}
	return true
}

func (l *Listener) resolveUpload(ctrl wire.WSControlWire) {
	res := UploadResult{
		ClientFileID: string(ctrl.ClientFileID),
		FileID:       string(ctrl.FileID),
		FileURL:      ctrl.FileURL,
	}
	keys := make([]string, 0, 2)
	if res.ClientFileID != "" {
		keys = append(keys, res.ClientFileID)
	}
	if res.FileID != "" && res.FileID != res.ClientFileID {
		keys = append(keys, res.FileID)
	}
	if len(keys) == 0 {
		return
	}

	l.uploadMu.Lock()
	defer l.uploadMu.Unlock()

	delivered := false
	for _, k := range keys {
		if ch, ok := l.pendingUploads[k]; ok {
			delete(l.pendingUploads, k)
			select {
			case ch <- uploadWaitResult{result: res}:
			default:
			}
			delivered = true
		}
	}
	if !delivered {
		for _, k := range keys {
			if _, exists := l.recentUploads[k]; !exists {
				l.recentOrder = append(l.recentOrder, k)
			}
			l.recentUploads[k] = res
		}
		for len(l.recentOrder) > maxRecentUploads {
			evict := l.recentOrder[0]
			l.recentOrder = l.recentOrder[1:]
			delete(l.recentUploads, evict)
		}
	}
}

func (l *Listener) failPendingWaiters(err error) {
	if err == nil {
		err = ErrNotConnected
	}

	l.rpcMu.Lock()
	for k, w := range l.pendingRPC {
		delete(l.pendingRPC, k)
		select {
		case w.ch <- rpcResult{err: err}:
		default:
		}
	}
	l.rpcMu.Unlock()

	l.uploadMu.Lock()
	for k, ch := range l.pendingUploads {
		delete(l.pendingUploads, k)
		select {
		case ch <- uploadWaitResult{err: err}:
		default:
		}
	}
	l.uploadMu.Unlock()
}

func (l *Listener) decryptFrameBody(body []byte) ([]byte, error) {
	if len(body) == 0 {
		return nil, nil
	}
	var env wire.WSFrameEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("decode WS frame envelope: %w", err)
	}
	if env.ErrorCode == 600 {
		return nil, fmt.Errorf("%w: %s", ErrSessionExpired, sanitizeWSReason(env.ErrorMessage))
	}
	if len(env.Data) == 0 {
		return body, nil
	}
	trimmed := strings.TrimSpace(string(env.Data))
	if trimmed == "" || trimmed == jsonNullLiteral {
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

func buildWSURL(rawURL string, apiVersion, apiType int, nowMs int64) (string, error) {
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
	q.Set("t", strconv.FormatInt(nowMs, 10))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func sanitizeWSReason(raw string) string {
	if raw == "" {
		return ""
	}
	cleaned := wsANSIEscapeRe.ReplaceAllString(raw, "")
	var b strings.Builder
	b.Grow(min(len(cleaned), maxWSReasonBytes))
	for _, r := range cleaned {
		switch {
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			// Strip ASCII/C1 control characters.
		case (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069):
			// Strip Unicode BiDi override/isolate controls.
		default:
			rLen := utf8.RuneLen(r)
			if rLen <= 0 {
				continue
			}
			if b.Len()+rLen > maxWSReasonBytes {
				return b.String()
			}
			b.WriteRune(r)
		}
	}
	return b.String()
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
