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

		// Wait for connected + message events
		ev1 := <-events
		if ev1.Kind != EventKindConnected {
			t.Fatalf("first event = %s, want connected", ev1.Kind)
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
