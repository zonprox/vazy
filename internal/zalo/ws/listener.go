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
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

// ErrNotConnected is returned when RequestWS or AwaitUpload is called without an active WS session.
var ErrNotConnected = errors.New("websocket not connected")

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

// Listener manages the Personal Zalo WebSocket connection, heartbeat, RPC correlation, and frame decoding.
type Listener struct {
	opts Options

	mu           sync.Mutex
	conn         *websocket.Conn
	cipherKey    string
	wasHandshook bool
	writeMu      sync.Mutex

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
	return &Listener{
		opts:           opts,
		pendingRPC:     make(map[string]pendingRPCWaiter),
		pendingUploads: make(map[string]chan uploadWaitResult),
		recentUploads:  make(map[string]UploadResult),
	}, nil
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
				l.failPendingWaiters(fmt.Errorf("%w: close code %d", ErrDuplicateSession, code))
				l.emit(Event{
					Kind:      EventKindDuplicateSession,
					CloseCode: code,
					Reason:    reason,
					Timestamp: time.Now(),
				})
				return fmt.Errorf("%w: close code %d", ErrDuplicateSession, code)
			}
			l.failPendingWaiters(err)
			switch websocket.CloseStatus(err) {
			case websocket.StatusNormalClosure, websocket.StatusGoingAway:
				l.emit(Event{
					Kind:      EventKindClosed,
					CloseCode: code,
					Reason:    errString(err),
					Timestamp: time.Now(),
				})
			default:
				if ctx.Err() == nil {
					l.emit(Event{
						Kind:      EventKindError,
						CloseCode: code,
						Reason:    errString(err),
						Timestamp: time.Now(),
					})
				}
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
			l.failPendingWaiters(fmt.Errorf("%w: frame cmd 3000", ErrDuplicateSession))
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
				l.emit(Event{
					Kind:      EventKindError,
					Cmd:       frame.Cmd,
					SubCmd:    frame.SubCmd,
					Reason:    err.Error(),
					Timestamp: time.Now(),
				})
				continue
			}
			l.mu.Lock()
			l.wasHandshook = true
			l.mu.Unlock()
			startHeartbeat()
			now := time.Now()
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
		wire.CmdReactionAck:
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
	if !isHandledWSCmd(frame.Cmd) && !l.hasPendingRPC() {
		l.opts.Logger.Debug("ignoring unhandled WS cmd", "account_id", l.opts.AccountID, "cmd", frame.Cmd, "sub_cmd", frame.SubCmd)
		return
	}

	decrypted, err := l.decryptFrameBody(frame.Body)
	if err != nil {
		l.opts.Logger.Warn("failed to decrypt WS frame", "account_id", l.opts.AccountID, "cmd", frame.Cmd, "sub_cmd", frame.SubCmd, "error", err)
		l.emit(Event{
			Kind:      EventKindError,
			Cmd:       frame.Cmd,
			SubCmd:    frame.SubCmd,
			Reason:    err.Error(),
			Timestamp: time.Now(),
		})
		return
	}

	// Correlation precedence: inspect reqId right after decryptFrameBody ONLY when an RPC waiter is active,
	// avoiding unnecessary JSON unmarshaling on every regular incoming message frame.
	if l.hasPendingRPC() && l.resolveRPC(frame.Cmd, extractReqID(decrypted), decrypted) {
		return
	}

	content, err := wire.UnmarshalWSContent(decrypted)
	if err != nil {
		l.opts.Logger.Debug("failed to unmarshal WS content", "account_id", l.opts.AccountID, "cmd", frame.Cmd, "error", err)
	}

	now := time.Now()
	switch frame.Cmd {
	case wire.CmdUserMsg, wire.CmdGroupMsg, wire.CmdUserE2EEMsg, wire.CmdGroupE2EEMsg:
		isGroup := frame.Cmd == wire.CmdGroupMsg || frame.Cmd == wire.CmdGroupE2EEMsg
		if content.HasMessages() {
			l.emit(Event{
				Kind:      EventKindMessage,
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
		if len(content.UndoActions()) > 0 {
			l.emit(Event{
				Kind:      EventKindUndo,
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
		if content.HasDeletes() {
			l.emit(Event{
				Kind:      EventKindDelete,
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
		if len(content.Reactions) > 0 {
			l.emit(Event{
				Kind:      EventKindReaction,
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
	case wire.CmdOldUserMsgs, wire.CmdOldGroupMsgs:
		l.emit(Event{
			Kind:      EventKindOldMessages,
			Cmd:       frame.Cmd,
			SubCmd:    frame.SubCmd,
			IsGroup:   frame.Cmd == wire.CmdOldGroupMsgs,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdUserReceipt, wire.CmdGroupReceipt:
		isGroup := frame.Cmd == wire.CmdGroupReceipt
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
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
		if hasSeen {
			l.emit(Event{
				Kind:      EventKindSeenMessages,
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				IsGroup:   isGroup,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
		}
	case wire.CmdUserUnreadCleared, wire.CmdGroupUnreadCleared:
		l.emit(Event{
			Kind:      EventKindUnreadCleared,
			Cmd:       frame.Cmd,
			SubCmd:    frame.SubCmd,
			IsGroup:   frame.Cmd == wire.CmdGroupUnreadCleared,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdReactionUser, wire.CmdReactionGroup: // 610 / 611 = old_reactions
		l.emit(Event{
			Kind:      EventKindOldReactions,
			Cmd:       frame.Cmd,
			SubCmd:    frame.SubCmd,
			IsGroup:   frame.Cmd == wire.CmdReactionGroup,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdReactionAck: // 612 = live reaction
		l.emit(Event{
			Kind:      EventKindReaction,
			Cmd:       frame.Cmd,
			SubCmd:    frame.SubCmd,
			IsGroup:   len(content.ReactGroups) > 0,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdTyping:
		l.emit(Event{
			Kind:      EventKindTyping,
			Cmd:       frame.Cmd,
			SubCmd:    frame.SubCmd,
			IsGroup:   content.GroupTyping != nil,
			RawJSON:   decrypted,
			Content:   content,
			Timestamp: now,
		})
	case wire.CmdNotice:
		if len(content.Controls) == 0 {
			l.emit(Event{
				Kind:      EventKindNotice,
				Cmd:       frame.Cmd,
				SubCmd:    frame.SubCmd,
				RawJSON:   decrypted,
				Content:   content,
				Timestamp: now,
			})
			return
		}
		for i := range content.Controls {
			ctrl := content.Controls[i]
			// Mirror zca-js listen.ts duplicate control filtering:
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
					Cmd:       frame.Cmd,
					SubCmd:    frame.SubCmd,
					RawJSON:   decrypted,
					Content:   content,
					Control:   &ctrl,
					Timestamp: now,
				})
			case "friend_event":
				l.emit(Event{
					Kind:      EventKindFriendEvent,
					Cmd:       frame.Cmd,
					SubCmd:    frame.SubCmd,
					RawJSON:   decrypted,
					Content:   content,
					Control:   &ctrl,
					Timestamp: now,
				})
			case "group_event":
				l.emit(Event{
					Kind:      EventKindGroupEvent,
					Cmd:       frame.Cmd,
					SubCmd:    frame.SubCmd,
					IsGroup:   true,
					RawJSON:   decrypted,
					Content:   content,
					Control:   &ctrl,
					Timestamp: now,
				})
			case "sync_event":
				l.emit(Event{
					Kind:      EventKindSyncEvent,
					Cmd:       frame.Cmd,
					SubCmd:    frame.SubCmd,
					RawJSON:   decrypted,
					Content:   content,
					Control:   &ctrl,
					Timestamp: now,
				})
			default:
				l.emit(Event{
					Kind:      EventKindNotice,
					Cmd:       frame.Cmd,
					SubCmd:    frame.SubCmd,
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
			Cmd:       frame.Cmd,
			SubCmd:    frame.SubCmd,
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
		// Mirror zca-js listen.ts resolvePendingRequest: fall back to the oldest
		// pending request with matching cmd when the server omits reqId.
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
