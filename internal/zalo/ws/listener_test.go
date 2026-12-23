package ws

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"vazy/internal/zalo/wire"
)

// pipeListener is an in-memory net.Listener using net.Pipe so HTTP/WS tests
// run deterministically inside testing/synctest bubbles without OS sockets.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		conns:  make(chan net.Conn),
		closed: make(chan struct{}),
	}
}

func (p *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-p.conns:
		return c, nil
	case <-p.closed:
		return nil, net.ErrClosed
	}
}

func (p *pipeListener) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}

func (p *pipeListener) Addr() net.Addr {
	return pipeAddr{}
}

func (p *pipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	cli, srv := net.Pipe()
	select {
	case p.conns <- srv:
		return cli, nil
	case <-p.closed:
		_ = cli.Close()
		_ = srv.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = cli.Close()
		_ = srv.Close()
		return nil, ctx.Err()
	}
}

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }

func TestListenerHeartbeatAndAESGCMDecryptionSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		pl := newPipeListener()
		defer func() { _ = pl.Close() }()

		cipherKey := []byte("0123456789abcdef0123456789abcdef")
		cipherKeyB64 := base64.StdEncoding.EncodeToString(cipherKey)

		heartbeats := make(chan wire.WSFrame, 4)
		srvErr := make(chan error, 1)

		srv := &http.Server{
			ReadHeaderTimeout: 5 * time.Second,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					srvErr <- err
					return
				}
				defer func() { _ = conn.CloseNow() }()

				// 1. Send 1/1 cipherKey frame
				ckBody, _ := json.Marshal(map[string]any{"key": cipherKeyB64})
				if err := conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
					Version: 1, Cmd: wire.CmdCipherKey, SubCmd: 1, Body: ckBody,
				})); err != nil {
					srvErr <- err
					return
				}

				// 2. Send encrypted 501 message frame (mode 3: 16B nonce + 16B AAD AES-GCM)
				plainMsg := []byte(`{"msgs":[{"msgId":"m1","uidFrom":"u1","idTo":"u2","content":"Chào bạn","ts":1700000000000}]}`)
				nonce := []byte("abcdef0123456789")
				aad := []byte("9876543210fedcba")
				block, _ := aes.NewCipher(cipherKey)
				gcm, _ := cipher.NewGCMWithNonceSize(block, 16)
				ct := gcm.Seal(nil, nonce, plainMsg, aad) // #nosec G407 -- deterministic test nonce inside synctest
				rawEnc := make([]byte, 0, len(nonce)+len(aad)+len(ct))
				rawEnc = append(rawEnc, nonce...)
				rawEnc = append(rawEnc, aad...)
				rawEnc = append(rawEnc, ct...)

				frameBody, _ := json.Marshal(map[string]any{
					"encrypt": 3,
					"data":    base64.StdEncoding.EncodeToString(rawEnc),
				})
				if err := conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
					Version: 1, Cmd: wire.CmdUserMsg, SubCmd: 0, Body: frameBody,
				})); err != nil {
					srvErr <- err
					return
				}

				// 2b. Send live-format encrypted 521 group message (mode 2: AES-GCM + GZIP + outer {"data":{...}} wrapper)
				plainGroup := []byte(`{"error_code":0,"data":{"groupMsgs":[{"msgId":"gm-1","uidFrom":"u5","idTo":"g10","dName":"An","content":"Xin chào nhóm","ts":1700000001000}]}}`)
				var gzBuf bytes.Buffer
				gw := gzip.NewWriter(&gzBuf)
				_, _ = gw.Write(plainGroup)
				_ = gw.Close()
				ctGzip := gcm.Seal(nil, nonce, gzBuf.Bytes(), aad) // #nosec G407 -- deterministic test nonce inside synctest
				rawGzipEnc := make([]byte, 0, len(nonce)+len(aad)+len(ctGzip))
				rawGzipEnc = append(rawGzipEnc, nonce...)
				rawGzipEnc = append(rawGzipEnc, aad...)
				rawGzipEnc = append(rawGzipEnc, ctGzip...)
				groupFrameBody, _ := json.Marshal(map[string]any{
					"encrypt": 2,
					"data":    base64.StdEncoding.EncodeToString(rawGzipEnc),
				})
				if err := conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
					Version: 1, Cmd: wire.CmdGroupMsg, SubCmd: 0, Body: groupFrameBody,
				})); err != nil {
					srvErr <- err
					return
				}

				// 3. Read heartbeat 2/1 from client
				for {
					_, raw, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					f, err := wire.DecodeWSFrame(raw)
					if err == nil && f.Cmd == wire.CmdHeartbeat {
						heartbeats <- f
					}
				}
			}),
		}

		go func() {
			if err := srv.Serve(pl); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
				srvErr <- err
			}
		}()
		defer func() { _ = srv.Close() }()

		httpClient := &http.Client{
			Transport: &http.Transport{
				DialContext: pl.DialContext,
			},
		}

		events := make(chan Event, 8)
		listener, err := NewListener(Options{
			AccountID:         "acct-1",
			WSURLs:            []string{"ws://pipe.zalo.local/ws"},
			HTTPClient:        httpClient,
			HeartbeatInterval: 10 * time.Second,
			OnEvent:           func(ev Event) { events <- ev },
		})
		if err != nil {
			t.Fatalf("NewListener: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		runDone := make(chan error, 1)
		go func() {
			runDone <- listener.RunOnce(ctx)
		}()

		// Wait for connected + cipher_key + message events
		ev1 := <-events
		if ev1.Kind != EventKindConnected {
			t.Fatalf("first event = %s, want connected", ev1.Kind)
		}
		evCipher := <-events
		if evCipher.Kind != EventKindCipherKey {
			t.Fatalf("second event = %s, want cipher_key", evCipher.Kind)
		}
		ev2 := <-events
		if ev2.Kind != EventKindMessage || len(ev2.Content.Msgs) != 1 || ev2.Content.Msgs[0].MsgID != "m1" {
			t.Fatalf("unexpected message event: %+v", ev2)
		}
		ev3 := <-events
		if ev3.Kind != EventKindMessage || !ev3.IsGroup || len(ev3.Content.GroupMsgs) != 1 || ev3.Content.GroupMsgs[0].MsgID != "gm-1" {
			t.Fatalf("unexpected gzip wrapped group message event: %+v", ev3)
		}

		// Advance virtual clock 10s -> heartbeat 2/1 must fire
		time.Sleep(10 * time.Second)
		synctest.Wait()

		select {
		case hb := <-heartbeats:
			if hb.Cmd != wire.CmdHeartbeat || hb.SubCmd != 1 {
				t.Fatalf("unexpected heartbeat frame: %+v", hb)
			}
		default:
			t.Fatal("expected 2/1 heartbeat after 10s virtual clock advance")
		}

		cancel()
		if err := <-runDone; err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("RunOnce error: %v", err)
		}

		select {
		case err := <-srvErr:
			if err != nil && !errors.Is(err, io.EOF) {
				t.Fatalf("server error: %v", err)
			}
		default:
		}
	})
}

func TestListenerDuplicateAndKickGuardNeverReconnectsSynctest(t *testing.T) {
	t.Parallel()

	for _, closeCode := range []websocket.StatusCode{3000, 3003} {
		synctest.Test(t, func(t *testing.T) {
			pl := newPipeListener()
			defer func() { _ = pl.Close() }()

			var dialCount int
			var mu sync.Mutex

			srv := &http.Server{
				ReadHeaderTimeout: 5 * time.Second,
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
					if err != nil {
						return
					}
					mu.Lock()
					dialCount++
					mu.Unlock()
					_ = conn.Close(closeCode, "duplicate session")
				}),
			}
			go func() { _ = srv.Serve(pl) }()
			defer func() { _ = srv.Close() }()

			httpClient := &http.Client{
				Transport: &http.Transport{DialContext: pl.DialContext},
			}

			var events []Event
			listener, err := NewListener(Options{
				AccountID:  "acct-dup",
				WSURLs:     []string{"ws://pipe.zalo.local/ws"},
				HTTPClient: httpClient,
				OnEvent:    func(ev Event) { events = append(events, ev) },
			})
			if err != nil {
				t.Fatalf("NewListener: %v", err)
			}

			err = listener.Run(t.Context())
			if !errors.Is(err, ErrDuplicateSession) {
				t.Fatalf("closeCode %d: Run error = %v, want ErrDuplicateSession", closeCode, err)
			}

			mu.Lock()
			dials := dialCount
			mu.Unlock()
			if dials != 1 {
				t.Fatalf("closeCode %d: dialCount = %d, want exactly 1 (must never auto-reconnect)", closeCode, dials)
			}
			if len(events) != 1 || events[0].Kind != EventKindDuplicateSession || events[0].CloseCode != int(closeCode) {
				t.Fatalf("unexpected events for closeCode %d: %+v", closeCode, events)
			}
		})
	}
}

func TestListenerRequestWSAwaitUploadAndAllEventKindsSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		pl := newPipeListener()
		defer func() { _ = pl.Close() }()

		cipherKeyB64 := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
		srvErr := make(chan error, 1)
		uploadTriggered := make(chan struct{})
		secondReqSeen := make(chan struct{})
		var activeSrvConnMu sync.Mutex
		var activeSrvConn *websocket.Conn

		srv := &http.Server{
			ReadHeaderTimeout: 5 * time.Second,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					srvErr <- err
					return
				}
				activeSrvConnMu.Lock()
				activeSrvConn = conn
				activeSrvConnMu.Unlock()
				defer func() { _ = conn.CloseNow() }()

				writePlainFrame := func(ctx context.Context, cmd uint16, subCmd uint8, payload string) {
					body, _ := json.Marshal(map[string]any{
						"encrypt": 0,
						"data":    payload,
					})
					if err := conn.Write(ctx, websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
						Version: 1, Cmd: cmd, SubCmd: subCmd, Body: body,
					})); err != nil {
						srvErr <- err
					}
				}

				ckBody, _ := json.Marshal(map[string]any{"key": cipherKeyB64})
				_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
					Version: 1, Cmd: wire.CmdCipherKey, SubCmd: 1, Body: ckBody,
				}))

				// Emit diverse event kinds:
				// 1) 501 with both message and chat.undo
				writePlainFrame(r.Context(), wire.CmdUserMsg, 0, `{"msgs":[{"msgId":"m-501","uidFrom":"u1","idTo":"u2","content":"hi","ts":10}],"actions":[{"actionType":"chat.undo","msgId":"m-old","cliMsgId":"c-old","uidFrom":"u1","idTo":"u2","ts":11}]}`)
				// 2) 521 group chat.undo
				writePlainFrame(r.Context(), wire.CmdGroupMsg, 0, `{"actions":[{"act_type":"undo","data":"{\"msgId\":\"gm-old\",\"cliMsgId\":\"gc-old\",\"uidFrom\":\"u1\",\"idTo\":\"g1\",\"ts\":12}"}]}`)
				// 3) 551 E2EE 1-1 push (both message and live deleteMsg recall) + 552 E2EE group push
				writePlainFrame(r.Context(), wire.CmdUserE2EEMsg, 0, `{"msgs":[{"msgId":"m-551-msg","uidFrom":"u1","idTo":"u2","content":"AzMIe2ee","ts":13},{"msgId":"m-551-undo","uidFrom":"u1","idTo":"u2","content":{"deleteMsg":1,"globalMsgId":"m-551","cliMsgId":"c-551"},"ts":13}]}`)
				writePlainFrame(r.Context(), wire.CmdGroupE2EEMsg, 0, `{"groupMsgs":[{"msgId":"gm-552","uidFrom":"u3","idTo":"g1","content":"group-e2ee","ts":13}]}`)
				// 4) 612 live reaction (zca-js nested content JSON) vs 610/611 old_reactions
				writePlainFrame(r.Context(), wire.CmdReactionAck, 0, `{"reacts":[{"msgId":"r-ev-1","uidFrom":"u1","idTo":"u2","content":"{\"rMsg\":[{\"gMsgID\":\"m1\",\"cMsgID\":\"c1\",\"msgType\":1}],\"rIcon\":\"/-heart\",\"rType\":5,\"source\":6}","ts":14}]}`)
				writePlainFrame(r.Context(), wire.CmdReactionUser, 0, `{"reactions":[{"msgId":"m0","uidFrom":"u1","idTo":"u2","rIcon":":D","rType":1,"ts":15}]}`)
				writePlainFrame(r.Context(), wire.CmdReactionGroup, 0, `{"reactions":[{"msgId":"gm0","uidFrom":"u3","groupId":"g1","rIcon":"/-strong","rType":3,"ts":16}]}`)
				// 5) 504/524 unread_cleared
				writePlainFrame(r.Context(), wire.CmdUserUnreadCleared, 0, `{"threadId":"u2","ts":17}`)
				writePlainFrame(r.Context(), wire.CmdGroupUnreadCleared, 0, `{"gid":"g1","ts":18}`)
				// 6) 502/522 delivered & seen
				writePlainFrame(r.Context(), wire.CmdUserReceipt, 0, `{"delivereds":[{"msgId":"m-501","uidFrom":"u2","idTo":"u1","ts":19}],"seens":[{"msgId":"m-501","uidFrom":"u2","idTo":"u1","ts":20}]}`)
				// 7) 602 typing
				writePlainFrame(r.Context(), wire.CmdTyping, 0, `{"actions":[{"act_type":"typing","act":"typing","data":"{\"uid\":\"u2\",\"ts\":21}"}]}`)
				// 8) 601 controls (friend_event, group_event, sync_event)
				writePlainFrame(r.Context(), wire.CmdNotice, 0, `{"controls":[{"content":{"act_type":"friend","act":"request","data":{"uid":"u9","ts":22}}},{"content":{"act_type":"group","act":"add_admin","data":{"groupId":"g1","actorUid":"u1","targetUid":"u2","ts":23}}},{"content":{"act_type":"sync_event","act":"sync","data":{"ts":24}}}]}`)

				// Handle RequestWS RPC on 510 and trigger 601 file callback when notified
				for {
					_, raw, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					f, decErr := wire.DecodeWSFrame(raw)
					if decErr != nil || f.Cmd == wire.CmdHeartbeat {
						continue
					}
					var req struct {
						ReqID string `json:"reqId"`
					}
					if err := json.Unmarshal(f.Body, &req); err == nil && req.ReqID != "" {
						switch f.Cmd {
						case wire.CmdOldUserMsgs:
							resp, _ := json.Marshal(map[string]any{
								"reqId": req.ReqID,
								"msgs":  []map[string]any{{"msgId": "rpc-old-1"}},
							})
							writePlainFrame(r.Context(), wire.CmdOldUserMsgs, 0, string(resp))
							close(uploadTriggered)
							writePlainFrame(r.Context(), wire.CmdNotice, 0, `{"controls":[{"content":{"act_type":"file","data":{"clientFileId":"cf-100","fileId":"f-100","fileUrl":"https://cdn.zalo.me/cf100.pdf"}}}]}`)
						case wire.CmdOldGroupMsgs:
							close(secondReqSeen)
						}
					}
				}
			}),
		}

		go func() {
			if err := srv.Serve(pl); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
				srvErr <- err
			}
		}()
		defer func() { _ = srv.Close() }()

		httpClient := &http.Client{
			Transport: &http.Transport{DialContext: pl.DialContext},
		}
		events := make(chan Event, 64)
		listener, err := NewListener(Options{
			AccountID:  "acct-rpc",
			WSURLs:     []string{"ws://pipe.zalo.local/ws"},
			HTTPClient: httpClient,
			OnEvent:    func(ev Event) { events <- ev },
		})
		if err != nil {
			t.Fatalf("NewListener: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		runDone := make(chan error, 1)
		go func() { runDone <- listener.RunOnce(ctx) }()

		// Wait for connected
		counts := make(map[EventKind]int)
		if ev := <-events; ev.Kind != EventKindConnected {
			t.Fatalf("expected connected, got %s", ev.Kind)
		} else {
			counts[ev.Kind]++
		}

		// Register AwaitUpload before RequestWS triggers 601 file response.
		uploadCh := make(chan UploadResult, 1)
		uploadErrCh := make(chan error, 1)
		go func() {
			res, err := listener.AwaitUpload(ctx, "cf-100")
			if err != nil {
				uploadErrCh <- err
				return
			}
			uploadCh <- res
		}()
		synctest.Wait()

		// Invoke RequestWS(510) -> must resolve with rpc-old-1 and NOT emit EventKindOldMessages.
		rpcResp, err := listener.RequestWS(ctx, wire.CmdOldUserMsgs, 0, map[string]any{"threadId": "u2"})
		if err != nil {
			t.Fatalf("RequestWS: %v", err)
		}
		if !bytes.Contains(rpcResp, []byte("rpc-old-1")) {
			t.Fatalf("unexpected RequestWS payload: %s", rpcResp)
		}

		<-uploadTriggered
		select {
		case upErr := <-uploadErrCh:
			t.Fatalf("AwaitUpload failed: %v", upErr)
		case upRes := <-uploadCh:
			if upRes.FileID != "f-100" || upRes.FileURL != "https://cdn.zalo.me/cf100.pdf" {
				t.Fatalf("unexpected UploadResult: %+v", upRes)
			}
		}

		// Start a second RequestWS that will be cancelled cleanly on disconnect.
		pendingErr := make(chan error, 1)
		go func() {
			_, err := listener.RequestWS(ctx, wire.CmdOldGroupMsgs, 0, map[string]any{"threadId": "g1"})
			pendingErr <- err
		}()
		<-secondReqSeen

		// Close active WS connection -> pending RequestWS must fail cleanly without waiting for ctx timeout.
		activeSrvConnMu.Lock()
		c := activeSrvConn
		activeSrvConnMu.Unlock()
		if c != nil {
			_ = c.Close(websocket.StatusNormalClosure, "shutdown")
		}
		if err := <-pendingErr; err == nil {
			t.Fatal("expected pending RequestWS to fail on disconnect")
		}
		if err := <-runDone; err != nil && websocket.CloseStatus(err) != websocket.StatusNormalClosure && !errors.Is(err, io.EOF) {
			t.Fatalf("unexpected RunOnce exit: %v", err)
		}
		_ = srv.Close()
		_ = pl.Close()
		close(events)

		for ev := range events {
			counts[ev.Kind]++
			if ev.Kind == EventKindOldMessages {
				t.Fatalf("matched RequestWS 510 reply must NOT emit duplicate EventKindOldMessages: %+v", ev)
			}
		}

		wantKinds := []EventKind{
			EventKindConnected,
			EventKindCipherKey,
			EventKindMessage,
			EventKindUndo,
			EventKindReaction,
			EventKindOldReactions,
			EventKindUnreadCleared,
			EventKindDeliveredMessages,
			EventKindSeenMessages,
			EventKindTyping,
			EventKindFriendEvent,
			EventKindGroupEvent,
			EventKindSyncEvent,
			EventKindUploadAttachment,
		}
		for _, k := range wantKinds {
			if counts[k] == 0 {
				t.Errorf("missing expected event kind %s (counts=%+v)", k, counts)
			}
		}
		if counts[EventKindUndo] != 3 {
			t.Errorf("expected 3 undo events (501, 521, 551), got %d", counts[EventKindUndo])
		}
		if counts[EventKindOldReactions] != 2 {
			t.Errorf("expected 2 old_reactions events (610, 611), got %d", counts[EventKindOldReactions])
		}
		if counts[EventKindUnreadCleared] != 2 {
			t.Errorf("expected 2 unread_cleared events (504, 524), got %d", counts[EventKindUnreadCleared])
		}

		select {
		case err := <-srvErr:
			if err != nil && !errors.Is(err, io.EOF) {
				t.Fatalf("server error: %v", err)
			}
		default:
		}
	})
}

func TestListenerRequestWSCommandFallbackWithoutReqIDSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		pl := newPipeListener()
		defer func() { _ = pl.Close() }()

		cipherKey := []byte("0123456789abcdef0123456789abcdef")
		cipherKeyB64 := base64.StdEncoding.EncodeToString(cipherKey)
		srv := &http.Server{
			ReadHeaderTimeout: 5 * time.Second,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					return
				}
				defer func() { _ = conn.CloseNow() }()

				ckBody, _ := json.Marshal(map[string]any{"key": cipherKeyB64})
				_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
					Version: 1, Cmd: wire.CmdCipherKey, SubCmd: 1, Body: ckBody,
				}))

				// Read cmd 510 request and reply WITHOUT reqId (matching live Zalo old-messages response).
				_, rawReq, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				reqFrame, err := wire.DecodeWSFrame(rawReq)
				if err != nil || reqFrame.Cmd != wire.CmdOldUserMsgs {
					return
				}
				replyPlain, _ := json.Marshal(map[string]any{
					"msgs": []map[string]any{
						{"msgId": "old-510-1", "uidFrom": "u9", "idTo": "me", "msgType": "webchat", "content": "Tin cũ không có reqId", "ts": 1700000100000},
					},
				})
				nonce := []byte("abcdef0123456789")
				aad := []byte("9876543210fedcba")
				block, _ := aes.NewCipher(cipherKey)
				gcm, _ := cipher.NewGCMWithNonceSize(block, 16)
				ct := gcm.Seal(nil, nonce, replyPlain, aad) // #nosec G407 -- deterministic test nonce inside synctest
				rawEnc := make([]byte, 0, len(nonce)+len(aad)+len(ct))
				rawEnc = append(rawEnc, nonce...)
				rawEnc = append(rawEnc, aad...)
				rawEnc = append(rawEnc, ct...)
				envBody, _ := json.Marshal(map[string]any{"encrypt": 3, "data": base64.StdEncoding.EncodeToString(rawEnc)})
				_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
					Version: 1, Cmd: wire.CmdOldUserMsgs, SubCmd: 1, Body: envBody,
				}))

				_, _, _ = conn.Read(r.Context())
			}),
		}
		go func() { _ = srv.Serve(pl) }()
		defer func() { _ = srv.Close() }()

		httpClient := &http.Client{Transport: &http.Transport{DialContext: pl.DialContext}}
		connected := make(chan struct{}, 1)
		events := make(chan Event, 16)
		listener, err := NewListener(Options{
			AccountID:  "acct-fallback",
			WSURLs:     []string{"ws://pipe.zalo.local/ws"},
			HTTPClient: httpClient,
			OnEvent: func(ev Event) {
				if ev.Kind == EventKindConnected {
					select {
					case connected <- struct{}{}:
					default:
					}
				}
				events <- ev
			},
		})
		if err != nil {
			t.Fatalf("NewListener: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		runDone := make(chan error, 1)
		go func() { runDone <- listener.RunOnce(ctx) }()

		<-connected
		rawResp, err := listener.RequestWS(ctx, wire.CmdOldUserMsgs, 1, map[string]any{"first": true, "lastId": nil, "preIds": []string{}})
		if err != nil {
			t.Fatalf("RequestWS cmd-fallback failed: %v", err)
		}
		content, err := wire.UnmarshalWSContent(rawResp)
		if err != nil || len(content.Msgs) != 1 || content.Msgs[0].MsgID != "old-510-1" {
			t.Fatalf("unexpected fallback RPC response: err=%v raw=%s", err, string(rawResp))
		}

		cancel()
		if err := <-runDone; err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("RunOnce exit: %v", err)
		}
		_ = srv.Close()
		_ = pl.Close()
		close(events)
		for ev := range events {
			if ev.Kind == EventKindOldMessages {
				t.Fatalf("command-fallback matched RPC must not emit duplicate EventKindOldMessages: %+v", ev)
			}
		}
	})
}

func TestListenerEmitsEventKindDeleteForChatDeletePayload(t *testing.T) {
	t.Parallel()

	var got []Event
	l, err := NewListener(Options{
		AccountID: "acct-del",
		WSURLs:    []string{"wss://chat.zalo.me/ws"},
		OnEvent: func(ev Event) {
			got = append(got, ev)
		},
	})
	if err != nil {
		t.Fatalf("NewListener: %v", err)
	}

	body := []byte(`{"encrypt":0,"data":{"msgs":[{"msgId":"m-del","uidFrom":"0","idTo":"7554929055311308145","msgType":"chat.delete","content":[{"type":1,"uidFrom":2058717719056980795,"uidTo":7554929055311308145,"clientDelMsgId":1797836404366,"globalDelMsgId":8622203184302}],"ts":1700000005000}]}}`)
	l.dispatchFrame(wire.WSFrame{Version: 1, Cmd: wire.CmdUserMsg, SubCmd: 0, Body: body})

	if len(got) != 1 || got[0].Kind != EventKindDelete {
		t.Fatalf("expected single EventKindDelete (no EventKindMessage), got %+v", got)
	}
	if len(got[0].Content.Deletes) != 1 || got[0].Content.Deletes[0].GlobalDelMsgID != "8622203184302" {
		t.Fatalf("unexpected delete payload: %+v", got[0].Content.Deletes)
	}
}
