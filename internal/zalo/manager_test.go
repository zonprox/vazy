package zalo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/encoding/protowire"

	"vazy/internal/netguard"
	"vazy/internal/storage"
	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/api"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/syncv2"
	"vazy/internal/zalo/wire"
	"vazy/internal/zalo/ws"
)

func testMasterKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i + 7)
	}
	return k
}

func TestValidateProxyURL(t *testing.T) {
	t.Parallel()

	for _, valid := range []string{
		"",
		"http://proxy.example.com:8080",
		"https://user:pass@proxy.example.com:443",
		"socks5://127.0.0.1:1080",
		"socks5h://user:pass@socks.internal:1080",
	} {
		if err := ValidateProxyURL(valid); err != nil {
			t.Errorf("ValidateProxyURL(%q) unexpected error: %v", valid, err)
		}
	}

	for _, invalid := range []string{
		"ftp://proxy.example.com:21",
		"http:///missing-host",
		"socks5://bad\nhost:1080",
	} {
		if err := ValidateProxyURL(invalid); !errors.Is(err, ErrInvalidProxyURL) {
			t.Errorf("ValidateProxyURL(%q) = %v, want ErrInvalidProxyURL", invalid, err)
		}
	}
}

func TestManagerMultiAccountIsolationWSMessagesAndDuplicateGuard(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalo_mgr.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	wsConnected := make(chan struct{}, 2)
	var keepAliveAfterPause atomic.Int32
	var paused atomic.Bool

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html>ok</html>`))
		case "/api/login/getServerInfo":
			if paused.Load() {
				keepAliveAfterPause.Add(1)
			}
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"sp_mtn":"1","bkt":"2","setttings":{}}}`))
		case "/api/login/getLoginInfo":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
			out, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":       "uid-100",
					"zpw_enk":   zpwEnk,
					"viewerkey": "vk",
					"zpw_ws":    []string{wsURL},
					"zpw_service_map_v3": map[string][]string{
						"chat": {srv.URL},
					},
				},
			})
			_, _ = w.Write(out)
		case "/api/message/sms":
			respRaw, _ := json.Marshal(map[string]any{"msgId": "sent-555"})
			encResp, _ := crypto.EncryptSessionPayload(zpwEnk, respRaw)
			out, _ := json.Marshal(map[string]any{"error_code": 0, "data": encResp})
			_, _ = w.Write(out)
		case "/ws":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()

			ckBody, _ := json.Marshal(map[string]any{"key": zpwEnk})
			_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
				Version: 1, Cmd: wire.CmdCipherKey, SubCmd: 1, Body: ckBody,
			}))
			wsConnected <- struct{}{}

			msgBody, _ := json.Marshal(map[string]any{
				"encrypt": 0,
				"data":    `{"msgs":[{"msgId":"in-1","uidFrom":"friend-9","idTo":"uid-100","dName":"Minh","msgType":"webchat","content":"Chốt đơn nhé","ts":1700000000000}]}`,
			})
			_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
				Version: 1, Cmd: wire.CmdUserMsg, SubCmd: 0, Body: msgBody,
			}))

			time.Sleep(30 * time.Millisecond)
			// Trigger DuplicateConnection (3000) close code -> must pause without reconnect
			_ = conn.Close(3000, "duplicate connection")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetKeepAliveInterval(20 * time.Millisecond)
	mgr.SetEndpoints(auth.Endpoints{
		ChatBaseURL: srv.URL,
		IDBaseURL:   srv.URL,
		JRBaseURL:   srv.URL,
		WPABaseURL:  srv.URL,
	})
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	// Import account with valid cookies (without proxy first so httptest connects directly)
	acctID, err := mgr.ImportCookieSession(t.Context(), "Work Zalo", `{"zpw_sek":"sek-1"}`, "imei-work", "UA-Work/1", "")
	if err != nil {
		t.Fatalf("ImportCookieSession: %v", err)
	}

	// SendText through AccountManager interface
	msgID, err := mgr.SendText(t.Context(), acctID, SendTextRequest{
		ThreadID:   "friend-9",
		ThreadType: "user",
		Text:       "Dạ vâng anh",
	})
	if err != nil || msgID != "sent-555" {
		t.Fatalf("SendText = (%q, %v), want sent-555", msgID, err)
	}

	// Collect events: connected -> incoming message -> paused_duplicate_session
	var gotMessage bool
	var dupPauseCount int
	deadline := time.After(5 * time.Second)
	for !gotMessage || dupPauseCount == 0 {
		select {
		case ev := <-mgr.Events():
			if ev.AccountID != acctID {
				continue
			}
			if ev.Type == EventMessage && ev.ZaloMsgID == "in-1" && ev.Text == "Chốt đơn nhé" {
				gotMessage = true
			}
			if ev.Type == EventStatusChange && ev.NewStatus == StatusPausedDuplicateSession {
				dupPauseCount++
				paused.Store(true)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for message (%v) and duplicate pause (%d)", gotMessage, dupPauseCount)
		}
	}

	// Verify KeepAlive stopped immediately after 3000 (wait 3x keepAliveInterval) and no duplicate status event arrived
	time.Sleep(80 * time.Millisecond)
drainLoop:
	for {
		select {
		case ev := <-mgr.Events():
			if ev.AccountID == acctID && ev.Type == EventStatusChange && ev.NewStatus == StatusPausedDuplicateSession {
				dupPauseCount++
			}
		default:
			break drainLoop
		}
	}
	if dupPauseCount != 1 {
		t.Fatalf("expected exactly 1 EventStatusChange(paused_duplicate_session), got %d", dupPauseCount)
	}
	if keepAliveAfterPause.Load() > 0 {
		t.Fatalf("KeepAlive continued running after 3000 duplicate pause (%d calls)", keepAliveAfterPause.Load())
	}

	// Verify DB persisted paused_duplicate_session and enabled=false
	dto, err := mgr.GetAccount(t.Context(), acctID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if dto.Status != StatusPausedDuplicateSession || dto.Enabled {
		t.Fatalf("expected paused_duplicate_session and disabled, got %+v", dto)
	}

	// Verify encrypted proxy update persists HasProxy=true in DB + Vault
	if err := mgr.UpdateProxy(t.Context(), acctID, "socks5h://user:pass@127.0.0.1:1080"); err != nil {
		t.Fatalf("UpdateProxy: %v", err)
	}
	dtoAfterProxy, err := mgr.GetAccount(t.Context(), acctID)
	if err != nil || !dtoAfterProxy.HasProxy {
		t.Fatalf("expected HasProxy=true, got (%+v, %v)", dtoAfterProxy, err)
	}
	proxyRaw, err := vault.Open(t.Context(), storage.PurposeZaloProxy, acctID)
	if err != nil || string(proxyRaw) != "socks5h://user:pass@127.0.0.1:1080" {
		t.Fatalf("vault proxy = (%q, %v)", proxyRaw, err)
	}

	// Verify WS only dialed once (never auto-reconnected after 3000)
	if len(wsConnected) != 1 {
		t.Fatalf("wsConnected count = %d, want 1", len(wsConnected))
	}

	if err := mgr.DeleteAccount(t.Context(), acctID); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	if _, err := mgr.GetAccount(t.Context(), acctID); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("expected ErrAccountNotFound after delete, got %v", err)
	}
}

func TestManagerConcurrentTwoAccountsIsolationAndSyncV2Wiring(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalo_multi.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	enkA := base64.StdEncoding.EncodeToString([]byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	enkB := base64.StdEncoding.EncodeToString([]byte("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	// Build compressed Sync v2 protobuf chunk for Account B
	var msgProto []byte
	msgProto = protowire.AppendTag(msgProto, 1, protowire.BytesType)
	msgProto = protowire.AppendString(msgProto, "thread-sync-b")
	msgProto = protowire.AppendTag(msgProto, 2, protowire.BytesType)
	msgProto = protowire.AppendString(msgProto, "sync-msg-b1")
	msgProto = protowire.AppendTag(msgProto, 4, protowire.BytesType)
	msgProto = protowire.AppendString(msgProto, "sender-b")
	msgProto = protowire.AppendTag(msgProto, 5, protowire.BytesType)
	msgProto = protowire.AppendString(msgProto, "Tin nhắn Sync v2")
	var chunkProto []byte
	chunkProto = protowire.AppendTag(chunkProto, 1, protowire.BytesType)
	chunkProto = protowire.AppendBytes(chunkProto, msgProto)
	zEnc, _ := zstd.NewWriter(nil)
	syncCompressed := zEnc.EncodeAll(chunkProto, nil)
	_ = zEnc.Close()
	syncB64 := base64.StdEncoding.EncodeToString(syncCompressed)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/getServerInfo":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"sp_mtn":"1","bkt":"2","setttings":{}}}`))
		case "/api/login/getLoginInfo":
			sek, _ := r.Cookie("zpw_sek")
			uid := "uid-A"
			enk := enkA
			wsPath := "/ws-a"
			if sek != nil && sek.Value == "sek-B" {
				uid = "uid-B"
				enk = enkB
				wsPath = "/ws-b"
			}
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + wsPath
			out, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":                uid,
					"zpw_enk":            enk,
					"viewerkey":          "vk-" + uid,
					"zpw_ws":             []string{wsURL},
					"zpw_service_map_v3": map[string][]string{"chat": {srv.URL}},
				},
			})
			_, _ = w.Write(out)
		case "/api/message/sms":
			respRaw, _ := json.Marshal(map[string]any{"msgId": "sent-from-b"})
			encResp, _ := crypto.EncryptSessionPayload(enkB, respRaw)
			out, _ := json.Marshal(map[string]any{"error_code": 0, "data": encResp})
			_, _ = w.Write(out)
		case "/ws-a":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			ckBody, _ := json.Marshal(map[string]any{"key": enkA})
			_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{Version: 1, Cmd: wire.CmdCipherKey, SubCmd: 1, Body: ckBody}))
			msgBody, _ := json.Marshal(map[string]any{
				"encrypt": 0,
				"data":    `{"msgs":[{"msgId":"a-msg-1","uidFrom":"u1","idTo":"uid-A","content":"Msg for A","ts":100}]}`,
			})
			_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{Version: 1, Cmd: wire.CmdUserMsg, SubCmd: 0, Body: msgBody}))
			time.Sleep(40 * time.Millisecond)
			// Only Account A hits 3000 DuplicateConnection
			_ = conn.Close(3000, "dup A")
		case "/ws-b":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			ckBody, _ := json.Marshal(map[string]any{"key": enkB})
			_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{Version: 1, Cmd: wire.CmdCipherKey, SubCmd: 1, Body: ckBody}))
			// Read 590 Sync v2 request and reply with 592 correlated chunk
			for {
				_, raw, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				f, decErr := wire.DecodeWSFrame(raw)
				if decErr == nil && f.Cmd == wire.CmdSyncV2Sync {
					var req struct {
						ReqID string `json:"reqId"`
					}
					_ = json.Unmarshal(f.Body, &req)
					respBody, _ := json.Marshal(map[string]any{
						"reqId": req.ReqID,
						"chunk": syncB64,
					})
					_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
						Version: 1, Cmd: wire.CmdSyncV2Notify, SubCmd: 0, Body: respBody,
					}))
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetSyncWaitTimeout(2 * time.Second)
	mgr.SetEndpoints(auth.Endpoints{ChatBaseURL: srv.URL, IDBaseURL: srv.URL, JRBaseURL: srv.URL, WPABaseURL: srv.URL})
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	acctA, err := mgr.ImportCookieSession(t.Context(), "Account A", `[{"name":"zpw_sek","value":"sek-A","domain":"127.0.0.1","path":"/"}]`, "imei-A", "UA-A", "")
	if err != nil {
		t.Fatalf("import A: %v", err)
	}
	acctB, err := mgr.ImportCookieSession(t.Context(), "Account B", `[{"name":"zpw_sek","value":"sek-B","domain":"127.0.0.1","path":"/"}]`, "imei-B", "UA-B", "")
	if err != nil {
		t.Fatalf("import B: %v", err)
	}

	var gotMsgA, gotPauseA, gotConnB bool
	deadline := time.After(5 * time.Second)
	for !gotMsgA || !gotPauseA || !gotConnB {
		select {
		case ev := <-mgr.Events():
			if ev.AccountID == acctA && ev.Type == EventMessage && ev.ZaloMsgID == "a-msg-1" {
				gotMsgA = true
			}
			if ev.AccountID == acctA && ev.Type == EventStatusChange && ev.NewStatus == StatusPausedDuplicateSession {
				gotPauseA = true
			}
			if ev.AccountID == acctB && ev.Type == EventStatusChange && ev.NewStatus == StatusConnected {
				gotConnB = true
			}
		case <-deadline:
			t.Fatalf("timeout waiting multi-account states: msgA=%v pauseA=%v connB=%v", gotMsgA, gotPauseA, gotConnB)
		}
	}

	// Trigger Sync v2 on Account B -> sends WS 590, decodes 592 chunk, emits EventMessage
	if err := mgr.TriggerSyncV2(t.Context(), acctB); err != nil {
		t.Fatalf("TriggerSyncV2(acctB): %v", err)
	}
	var gotSyncMsgB bool
	syncDeadline := time.After(2 * time.Second)
	for !gotSyncMsgB {
		select {
		case ev := <-mgr.Events():
			if ev.AccountID == acctB && ev.Type == EventMessage && ev.ZaloMsgID == "sync-msg-b1" && ev.Text == "Tin nhắn Sync v2" {
				gotSyncMsgB = true
			}
		case <-syncDeadline:
			t.Fatal("expected EventMessage from TriggerSyncV2 on Account B")
		}
	}

	// Account B stays connected and can send messages while Account A is paused_duplicate_session
	dtoA, _ := mgr.GetAccount(t.Context(), acctA)
	dtoB, _ := mgr.GetAccount(t.Context(), acctB)
	if dtoA.Status != StatusPausedDuplicateSession || dtoB.Status != StatusConnected {
		t.Fatalf("isolation mismatch: A=%s B=%s", dtoA.Status, dtoB.Status)
	}
	if msgID, err := mgr.SendText(t.Context(), acctB, SendTextRequest{ThreadID: "u9", ThreadType: "user", Text: "Still active"}); err != nil || msgID != "sent-from-b" {
		t.Fatalf("Account B SendText = (%q, %v)", msgID, err)
	}
}

func TestStartQRLoginAutoDeletesFailedUnlinkedAccount(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "qr_cleanup.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}

	releaseScan := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/account":
			_, _ = w.Write([]byte(`<script src="https://stc-zlogin.zdn.vn/main-5.1.2.js"></script>`))
		case "/account/logininfo":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{}}`))
		case "/account/authen/qr/generate":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"image":"data:image/png;base64,QR1","code":"c1","token":"t1"}}`))
		case "/account/authen/qr/waiting-scan":
			select {
			case <-releaseScan:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"avatar":"","display_name":"Test User"}}`))
		case "/account/authen/qr/waiting-confirm":
			// Simulate mobile decline (-13)
			_, _ = w.Write([]byte(`{"error_code":-13,"error_message":"declined","data":null}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetEndpoints(auth.Endpoints{ChatBaseURL: srv.URL, IDBaseURL: srv.URL, JRBaseURL: srv.URL, WPABaseURL: srv.URL})
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	acctID, qrCh, err := mgr.StartQRLogin(t.Context(), "Temp Failed Account", "")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}

	// Verify ListAccounts while QR is actively pending does NOT delete the in-progress account.
	var firstUpdate QRSession
	select {
	case firstUpdate = <-qrCh:
		if firstUpdate.Status != "waiting_scan" {
			t.Fatalf("first QR status = %q, want waiting_scan", firstUpdate.Status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial QR update")
	}
	activeAccounts, err := mgr.ListAccounts(t.Context())
	if err != nil {
		t.Fatalf("ListAccounts during active QR: %v", err)
	}
	if len(activeAccounts) != 1 || activeAccounts[0].ID != acctID {
		t.Fatalf("ListAccounts unexpectedly removed active qr_pending account: %+v", activeAccounts)
	}
	close(releaseScan)

	var sawDeclined bool
	for u := range qrCh {
		if u.Status == statusQRDeclined {
			sawDeclined = true
		}
	}
	if !sawDeclined {
		t.Fatal("expected declined QR update")
	}

	// After QR declines, failed unlinked account is auto-deleted cleanly.
	accounts, err := mgr.ListAccounts(t.Context())
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if len(accounts) != 0 {
		t.Fatalf("expected failed unlinked account %q to be auto-deleted, got %+v", acctID, accounts)
	}
}

func TestManagerUpdateAccountMetadataAndLogout(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalo_logout.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	var logoutCalls atomic.Int32
	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html>ok</html>`))
		case "/api/login/getServerInfo":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"sp_mtn":"1","bkt":"2","setttings":{}}}`))
		case "/api/login/getLoginInfo":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
			out, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":       "uid-logout-1",
					"zpw_enk":   zpwEnk,
					"viewerkey": "vk",
					"zpw_ws":    []string{wsURL},
					"zpw_service_map_v3": map[string][]string{
						"chat": {srv.URL},
					},
				},
			})
			_, _ = w.Write(out)
		case "/jr/logout-token":
			logoutCalls.Add(1)
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"token":"logout-tok-1"}}`))
		case "/account/logout":
			logoutCalls.Add(1)
			_, _ = w.Write([]byte(`<html><script>var cfg = { listSetSidUrls: ["` + srv.URL + `/setsid"] };</script></html>`))
		case "/setsid":
			logoutCalls.Add(1)
			w.WriteHeader(http.StatusOK)
		case "/ws":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetEndpoints(auth.Endpoints{ChatBaseURL: srv.URL, IDBaseURL: srv.URL, JRBaseURL: srv.URL, WPABaseURL: srv.URL})
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	cookiesJSON := `[{"name":"zpw_sek","value":"abc","domain":".zalo.me","path":"/"}]`
	acctID, err := mgr.ImportCookieSession(t.Context(), "Work Account", cookiesJSON, "imei-1", "UA-1", "")
	if err != nil {
		t.Fatalf("ImportCookieSession: %v", err)
	}

	dto, err := mgr.GetAccount(t.Context(), acctID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if !dto.HasSession {
		t.Fatalf("expected HasSession=true after import, got %+v", dto)
	}

	// Update label, color_tag, and proxy_url.
	newLabel := "Sales Zalo"
	newColor := "teal"
	newProxy := "http://proxy.example.com:8080"
	updated, err := mgr.UpdateAccountMetadata(t.Context(), acctID, &newLabel, &newColor, &newProxy, nil)
	if err != nil {
		t.Fatalf("UpdateAccountMetadata: %v", err)
	}
	if updated.Label != newLabel || updated.ColorTag != newColor || !updated.HasProxy {
		t.Fatalf("unexpected updated metadata: %+v", updated)
	}

	// Reject empty label updates.
	emptyLabel := "   "
	if _, err := mgr.UpdateAccountMetadata(t.Context(), acctID, &emptyLabel, nil, nil, nil); err == nil {
		t.Fatal("expected error for empty label update")
	}

	// Clear proxy URL cleanly.
	clearProxy := ""
	updated, err = mgr.UpdateAccountMetadata(t.Context(), acctID, nil, nil, &clearProxy, nil)
	if err != nil {
		t.Fatalf("UpdateAccountMetadata clear proxy: %v", err)
	}
	if updated.HasProxy {
		t.Fatalf("expected HasProxy=false after clearing proxy, got %+v", updated)
	}

	// LogoutAccount calls remote logout, clears Vault session, keeps account row.
	if err := mgr.LogoutAccount(t.Context(), acctID); err != nil {
		t.Fatalf("LogoutAccount: %v", err)
	}
	if logoutCalls.Load() < 1 {
		t.Fatalf("expected remote /api/login/logout call, got %d", logoutCalls.Load())
	}

	afterLogout, err := mgr.GetAccount(t.Context(), acctID)
	if err != nil {
		t.Fatalf("GetAccount after logout: %v", err)
	}
	if afterLogout.HasSession || afterLogout.Enabled || afterLogout.Status != StatusDisconnected {
		t.Fatalf("unexpected account state after logout: %+v", afterLogout)
	}
	if err := mgr.ReconnectAccount(t.Context(), acctID); !errors.Is(err, ErrAccountNotConnected) {
		t.Fatalf("ReconnectAccount after logout = %v, want ErrAccountNotConnected", err)
	}
}

func makeTestPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func decryptRequestParams(t *testing.T, r *http.Request, zpwEnk string) map[string]any {
	t.Helper()
	enc := r.URL.Query().Get("params")
	if enc == "" && r.Method == http.MethodPost {
		_ = r.ParseForm()
		enc = r.PostForm.Get("params")
	}
	if enc == "" {
		return nil
	}
	raw, err := crypto.DecryptSessionPayload(zpwEnk, enc)
	if err != nil {
		return nil
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

func writeEncryptedResp(w http.ResponseWriter, zpwEnk string, payload any) {
	raw, _ := json.Marshal(payload)
	enc, _ := crypto.EncryptSessionPayload(zpwEnk, raw)
	out, _ := json.Marshal(map[string]any{"error_code": 0, "data": enc})
	_, _ = w.Write(out)
}

type mockRoundTripper func(*http.Request) (*http.Response, error)

func (f mockRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestManagerTypingThrottle4sWithSynctest(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "typing_synctest.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var typingCalls atomic.Int32
	baseURL := "https://mock.zalo.local"

	inMemTransport := mockRoundTripper(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		switch r.URL.Path {
		case "/api/message/typing", "/api/group/typing":
			typingCalls.Add(1)
			writeEncryptedResp(rec, zpwEnk, map[string]any{"ok": true})
		default:
			rec.WriteHeader(http.StatusNotFound)
		}
		resp := rec.Result()
		resp.Request = r
		return resp, nil
	})

	synctest.Test(t, func(t *testing.T) {
		mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		mgr.SetNowFunc(time.Now)

		acctID := "acct-typing-1"
		now := time.Now().Unix()
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
			VALUES (?, 'uid-typing', 'TypingAcct', 'imei-t', 'UA-T', 'connected', 1, ?, ?)
		`, acctID, now, now); err != nil {
			t.Fatalf("insert account: %v", err)
		}

		sess := auth.PersistedSession{
			UID:       "uid-typing",
			IMEI:      "imei-t",
			UserAgent: "UA-T",
			ZpwEnk:    zpwEnk,
			ServiceMapV3: map[string][]string{
				"chat":  {baseURL},
				"group": {baseURL},
			},
		}
		httpCli := &http.Client{Transport: inMemTransport}
		limiter := newZeroJitterLimiter()
		apiCli, err := newZeroJitterAPIClient(httpCli, limiter, sess, baseURL)
		if err != nil {
			t.Fatalf("newZeroJitterAPIClient: %v", err)
		}
		rt := &accountRuntime{
			accountID:  acctID,
			zaloUID:    "uid-typing",
			label:      "TypingAcct",
			httpClient: httpCli,
			limiter:    limiter,
			session:    &sess,
			apiClient:  apiCli,
			enabled:    true,
			status:     StatusConnected,
		}
		mgr.mu.Lock()
		mgr.runtimes[acctID] = rt
		mgr.mu.Unlock()

		// 3 rapid calls to (acctID, thread-1) within <4s -> only 1 HTTP call
		for range 3 {
			if err := mgr.SendTyping(t.Context(), acctID, "thread-1", "user"); err != nil {
				t.Fatalf("SendTyping(thread-1): %v", err)
			}
		}
		if got := typingCalls.Load(); got != 1 {
			t.Fatalf("expected 1 typing call within 4s window, got %d", got)
		}

		// Different thread_id is throttled independently -> 2nd HTTP call
		if err := mgr.SendTyping(t.Context(), acctID, "thread-2", "group"); err != nil {
			t.Fatalf("SendTyping(thread-2): %v", err)
		}
		if got := typingCalls.Load(); got != 2 {
			t.Fatalf("expected 2 typing calls across distinct threads, got %d", got)
		}

		// Advance virtual clock 2s (<4s): still throttled
		time.Sleep(2 * time.Second)
		if err := mgr.SendTyping(t.Context(), acctID, "thread-1", "user"); err != nil {
			t.Fatalf("SendTyping(thread-1 at +2s): %v", err)
		}
		if got := typingCalls.Load(); got != 2 {
			t.Fatalf("expected typing still throttled at +2s, got %d", got)
		}

		// Advance virtual clock another 2.1s (>=4s total): allowed again!
		time.Sleep(2100 * time.Millisecond)
		if err := mgr.SendTyping(t.Context(), acctID, "thread-1", "user"); err != nil {
			t.Fatalf("SendTyping(thread-1 at +4.1s): %v", err)
		}
		if got := typingCalls.Load(); got != 3 {
			t.Fatalf("expected 3rd typing call after 4s window, got %d", got)
		}
	})
}

func TestManagerWSPipelineEvents601AndAllNineDomainFacades(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalo_full_m3.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var seenBatchSizes []int
	var seenMu sync.Mutex
	var photoSendMu sync.Mutex
	var lastPhotoSendParams map[string]any
	var wsConnMu sync.Mutex
	var activeWS *websocket.Conn

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/getServerInfo":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"sp_mtn":"1","bkt":"2","setttings":{"features":{"sharefile":{"chunk_size_file":262144}}}}}`))
		case "/api/login/getLoginInfo":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
			svcMap := map[string][]string{}
			for _, k := range []string{
				"chat", "group", "group_board", "group_poll", "group_cloud_message",
				"profile", "friend", "alias", "label", "file", "reaction",
				"conversation", "sticker", "quick_message", "auto_reply", "catalog",
				"friend_board", "gid", "bank", "biz",
			} {
				svcMap[k] = []string{srv.URL}
			}
			out, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":                "uid-self",
					"zpw_enk":            zpwEnk,
					"viewerkey":          "vk",
					"send2me_id":         "cloud-self-99",
					"language":           "vi",
					"zpw_ws":             []string{wsURL},
					"zpw_service_map_v3": svcMap,
				},
			})
			_, _ = w.Write(out)
		case "/ws":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			wsConnMu.Lock()
			activeWS = conn
			wsConnMu.Unlock()
			defer func() { _ = conn.CloseNow() }()

			ckBody, _ := json.Marshal(map[string]any{"key": zpwEnk})
			_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
				Version: 1, Cmd: wire.CmdCipherKey, SubCmd: 1, Body: ckBody,
			}))

			for {
				_, raw, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				f, decErr := wire.DecodeWSFrame(raw)
				if decErr != nil {
					continue
				}
				switch f.Cmd {
				case wire.CmdOldUserMsgs:
					var req struct {
						ReqID string `json:"reqId"`
					}
					_ = json.Unmarshal(f.Body, &req)
					respBody, _ := json.Marshal(map[string]any{
						"reqId": req.ReqID,
						"msgs": []map[string]any{{
							"msgId": "old-ws-1", "cliMsgId": "old-cli-1", "uidFrom": "friend-1", "idTo": "uid-self",
							"dName": "An", "msgType": "webchat", "content": "Old RPC msg", "ts": 1700000001000,
						}},
					})
					_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
						Version: 1, Cmd: wire.CmdOldUserMsgs, SubCmd: 0, Body: respBody,
					}))
				case wire.CmdSyncV2Sync:
					var req struct {
						ReqID string `json:"reqId"`
					}
					_ = json.Unmarshal(f.Body, &req)
					respBody, _ := json.Marshal(map[string]any{
						"reqId": req.ReqID,
						"chunk": "",
					})
					_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
						Version: 1, Cmd: wire.CmdSyncV2Notify, SubCmd: 0, Body: respBody,
					}))
				}
			}

		// --- ChatOps & MediaOps ---
		case "/api/message/sms", "/api/group/sendmsg", "/api/message/quote", "/api/group/mention",
			"/api/message/forward", "/api/group/forward", "/api/message/mforward", "/api/group/mforward",
			"/api/message/link", "/api/group/sendlink", "/api/transfer/card",
			"/api/message/asyncfile/msg":
			writeEncryptedResp(w, zpwEnk, map[string]any{"msgId": "msg-out-1"})
		case "/api/message/sticker":
			if r.Method == http.MethodGet {
				writeEncryptedResp(w, zpwEnk, map[string]any{"list": []map[string]any{{"id": 10, "cateId": 1, "stickerUrl": "https://z.example/s.png"}}})
			} else {
				writeEncryptedResp(w, zpwEnk, map[string]any{"msgId": "msg-out-1"})
			}
		case "/api/message/photo_original/send":
			p := decryptRequestParams(t, r, zpwEnk)
			photoSendMu.Lock()
			lastPhotoSendParams = p
			photoSendMu.Unlock()
			writeEncryptedResp(w, zpwEnk, map[string]any{"msgId": "msg-photo-1"})
		case "/api/message/seenv2", "/api/group/seenv2":
			p := decryptRequestParams(t, r, zpwEnk)
			if rawInfos, ok := p["msgInfos"].(string); ok {
				var parsed struct {
					Data []any `json:"data"`
				}
				_ = json.Unmarshal([]byte(rawInfos), &parsed)
				seenMu.Lock()
				seenBatchSizes = append(seenBatchSizes, len(parsed.Data))
				seenMu.Unlock()
			}
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})
		case "/api/message/deliveredv2", "/api/group/deliveredv2", "/api/message/undo", "/api/group/undomsg",
			"/api/message/delete", "/api/message/reaction":
			writeEncryptedResp(w, zpwEnk, map[string]any{"msgId": "react-1"})
		case "/api/message/asyncfile/upload":
			var clientFileID string
			if encParams := r.URL.Query().Get("params"); encParams != "" {
				if dec, decErr := crypto.DecryptSessionPayload(zpwEnk, encParams); decErr == nil {
					var p struct {
						ClientID wire.FlexibleString `json:"clientId"`
					}
					if json.Unmarshal(dec, &p) == nil {
						clientFileID = string(p.ClientID)
					}
				}
			}
			if mr, mrErr := r.MultipartReader(); mrErr == nil {
				for {
					part, pErr := mr.NextPart()
					if pErr != nil {
						break
					}
					if clientFileID == "" && part.FormName() == "clientFileId" {
						b, _ := io.ReadAll(io.LimitReader(part, 256))
						clientFileID = string(b)
					}
					_, _ = io.Copy(io.Discard, part)
					_ = part.Close()
				}
			}
			wsConnMu.Lock()
			c := activeWS
			wsConnMu.Unlock()
			if c != nil && clientFileID != "" {
				ctrlBody, _ := json.Marshal(map[string]any{
					"encrypt": 0,
					"data": map[string]any{
						"controls": []map[string]any{{
							"content": map[string]any{
								"act_type":     "file",
								"clientFileId": clientFileID,
								"fileId":       "fid-ws-99",
								"fileUrl":      "https://cdn.example.com/async.pdf",
							},
						}},
					},
				})
				_ = c.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
					Version: 1, Cmd: wire.CmdNotice, SubCmd: 0, Body: ctrlBody,
				}))
			}
			writeEncryptedResp(w, zpwEnk, map[string]any{"fileId": "fid-ws-99"})
		case "/api/message/parselink":
			writeEncryptedResp(w, zpwEnk, map[string]any{"href": "https://example.com", "title": "Example"})
		case "/api/message/scanurl":
			writeEncryptedResp(w, zpwEnk, map[string]any{"status": 0, "isSafe": true})
		case "/api/message/sticker/category/list/v2":
			writeEncryptedResp(w, zpwEnk, map[string]any{"list": []map[string]any{{"id": 1, "name": "Cat"}}})
		case "/api/message/sticker/category/detail":
			writeEncryptedResp(w, zpwEnk, map[string]any{"id": 1, "name": "Cat"})
		case "/api/message/sticker/category/sticker_detail", "/api/message/sticker/sticker_detail", "/api/message/sticker/search":
			writeEncryptedResp(w, zpwEnk, map[string]any{"list": []map[string]any{{"id": 10, "cateId": 1, "stickerUrl": "https://z.example/s.png"}}})
		case "/api/message/sticker/suggest/keywords":
			writeEncryptedResp(w, zpwEnk, map[string]any{"keywords": []string{"hi"}})
		case "/api/message/sticker/tenor/mapping", "/api/message/giphy/dicts", "/api/message/giphy/trending", "/api/message/giphy/search":
			writeEncryptedResp(w, zpwEnk, map[string]any{"list": []map[string]any{{"id": "g1", "title": "Fun", "url": "https://giphy.example/1.gif"}}})
		case "/api/message/giphy/cates":
			writeEncryptedResp(w, zpwEnk, map[string]any{"list": []map[string]any{{"name": "Reaction", "name_encoded": "reaction"}}})

		// --- ConversationOps ---
		case "/api/pinconvers/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"conversations": []string{"friend-1"}})
		case "/api/pinconvers/updatev2":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})
		case "/api/social/profile/getmute":
			writeEncryptedResp(w, zpwEnk, map[string]any{"chatEntries": []map[string]any{{"id": "friend-1", "muteDuration": 3600}}, "groupChatEntries": []any{}})
		case "/api/social/profile/setmute":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})
		case "/api/conv/getUnreadMark":
			writeEncryptedResp(w, zpwEnk, map[string]any{"data": map[string]any{"convsUser": []string{"friend-1"}, "convsGroup": []string{}}})
		case "/api/conv/addUnreadMark", "/api/conv/removeUnreadMark":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})
		case "/api/archivedchat/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "friend-2", "type": 0}}})
		case "/api/archivedchat/update":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})
		case "/api/hiddenconvers/get-all":
			writeEncryptedResp(w, zpwEnk, map[string]any{"threads": []map[string]any{{"thread_id": "secret-1", "is_group": 0}}})
		case "/api/hiddenconvers/add-remove", "/api/hiddenconvers/update-pin", "/api/hiddenconvers/reset", "/api/message/deleteconver", "/api/group/deleteconver":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})
		case "/api/conv/autodelete/getConvers":
			writeEncryptedResp(w, zpwEnk, map[string]any{"con" + "vers": []map[string]any{{"destId": "friend-1", "isGroup": false, "ttl": 86400000}}})
		case "/api/conv/autodelete/updateConvers":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})
		case "/api/convlabel/get":
			writeEncryptedResp(w, zpwEnk, map[string]any{"labelData": `[{"id":"l1","text":"VIP","color":"#ff0000"}]`, "version": 5})
		case "/api/convlabel/update":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})

		// --- SocialOps ---
		case "/api/social/friend/getfriends":
			writeEncryptedResp(w, zpwEnk, []map[string]any{{"userId": "friend-1", "displayName": "Minh Anh", "avatar": "https://img/f1.jpg", "isFr": 1}})
		case "/api/social/friend/getprofiles/v2":
			writeEncryptedResp(w, zpwEnk, map[string]any{"changed_profiles": map[string]any{"friend-1": map[string]any{"userId": "friend-1", "displayName": "Minh Anh"}}})
		case "/api/social/friend/getminiprofiles":
			writeEncryptedResp(w, zpwEnk, map[string]any{"profiles": map[string]any{"friend-1": map[string]any{"userId": "friend-1", "displayName": "Minh Anh"}}})
		case "/api/friend/context/multiget":
			writeEncryptedResp(w, zpwEnk, map[string]any{"friend-1": map[string]any{"note": "vip"}})
		case "/api/social/friend/getclosedfriends":
			writeEncryptedResp(w, zpwEnk, map[string]any{"close_friends": []string{"friend-1"}})
		case "/api/social/friend/onlines":
			writeEncryptedResp(w, zpwEnk, map[string]any{"onlines": []string{"friend-1"}})
		case "/api/social/profile/lastOnline":
			writeEncryptedResp(w, zpwEnk, map[string]any{"lastOnline": 1700000000, "isOnline": true, "settings": map[string]any{"show_online_status": 1}})
		case "/api/friend/mget-qr":
			writeEncryptedResp(w, zpwEnk, map[string]any{"friend-1": "https://qr/1", "friend-2": "https://qr/2"})
		case "/api/friend/profile/get", "/api/friend/search/by-user-name":
			writeEncryptedResp(w, zpwEnk, map[string]any{"userId": "friend-1", "displayName": "Minh Anh"})
		case "/api/friend/profile/multiget":
			writeEncryptedResp(w, zpwEnk, map[string]any{"list": []map[string]any{{"userId": "friend-1", "displayName": "Minh Anh"}}})
		case "/api/friend/requested/list", "/api/friend/recommendsv2/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"recommItems": []map[string]any{{"userId": "rec-1", "displayName": "Rec", "type": 2}}})
		case "/api/friend/reqstatus":
			writeEncryptedResp(w, zpwEnk, map[string]any{"is_friend": 1})
		case "/api/alias/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"items": []map[string]any{{"userId": "friend-1", "alias": "Anh Minh"}}})
		case "/api/friend/group/related":
			writeEncryptedResp(w, zpwEnk, map[string]any{"groupRelated": []string{"grp-1"}})
		case "/api/friendboard/list", "/api/board/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "b1", "boardType": 0, "title": "Pinned Note"}}})
		case "/api/friend/sendreq", "/api/friend/accept", "/api/friend/reject", "/api/friend/undo",
			"/api/friend/remove", "/api/alias/update", "/api/alias/remove", "/api/friend/block",
			"/api/friend/unblock", "/api/friend/feed/block", "/api/friend/report":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})

		// --- GroupOps ---
		case "/api/group/getlg/v4":
			writeEncryptedResp(w, zpwEnk, map[string]any{"gridVerMap": map[string]any{"grp-1": "1"}})
		case "/api/group/getmg-v2":
			writeEncryptedResp(w, zpwEnk, map[string]any{"gridInfoMap": map[string]any{"grp-1": map[string]any{"groupId": "grp-1", "name": "Ops Group", "creatorId": "uid-self", "memberIds": []string{"uid-self", "friend-1"}}}})
		case "/api/group/userctx/multiget":
			writeEncryptedResp(w, zpwEnk, map[string]any{"extra": true})
		case "/api/social/group/members":
			writeEncryptedResp(w, zpwEnk, map[string]any{"profiles": map[string]any{"friend-1": map[string]any{"userId": "friend-1", "displayName": "Minh Anh"}}})
		case "/api/group/create/v2":
			writeEncryptedResp(w, zpwEnk, map[string]any{"groupId": "grp-new"})
		case "/api/group/link/new":
			writeEncryptedResp(w, zpwEnk, map[string]any{"link": "https://zalo.me/g/abc"})
		case "/api/group/link/detail":
			writeEncryptedResp(w, zpwEnk, map[string]any{"link": "https://zalo.me/g/abc", "enabled": 1})
		case "/api/group/link/ginfo":
			writeEncryptedResp(w, zpwEnk, map[string]any{"groupId": "grp-ext", "name": "Ext Group"})
		case "/api/group/pending-mems/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"users": []string{"pend-1"}})
		case "/api/group/blockedmems/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"blocked_members": []string{"blk-1"}})
		case "/api/group/inv-box/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"invitations": []map[string]any{{"groupInfo": map[string]any{"groupId": "inv-1", "name": "Invited"}, "inviterInfo": map[string]any{"id": "friend-1"}}}})
		case "/api/group/inv-box/inv-info":
			writeEncryptedResp(w, zpwEnk, map[string]any{"groupInfo": map[string]any{"groupId": "inv-1", "name": "Invited"}, "inviterInfo": map[string]any{"id": "friend-1"}})
		case "/api/group/updateinfo", "/api/group/changeavatar", "/api/group/setting/update", "/api/group/upgrade/community",
			"/api/group/invite/v2", "/api/group/kickout", "/api/group/leave", "/api/group/disperse",
			"/api/group/admins/add", "/api/group/admins/remove", "/api/group/change-owner", "/api/group/pending-mems/review",
			"/api/group/blockedmems/add", "/api/group/blockedmems/remove", "/api/group/link/disable",
			"/api/group/link/join", "/api/group/inv-box/join", "/api/group/inv-box/mdel-inv":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})

		// --- BoardOps ---
		case "/api/board/topic/createv2":
			writeEncryptedResp(w, zpwEnk, map[string]any{"id": "board-topic-1"})
		case "/api/poll/create":
			writeEncryptedResp(w, zpwEnk, map[string]any{"poll_id": "poll-1"})
		case "/api/poll/detail":
			writeEncryptedResp(w, zpwEnk, map[string]any{"poll_id": "poll-1", "group_id": "grp-1", "question": "Lunch?", "options": []map[string]any{{"option_id": 1, "content": "Pho", "votes": 1}}})
		case "/api/board/oneone/create":
			writeEncryptedResp(w, zpwEnk, map[string]any{"id": "rem-1"})
		case "/api/board/oneone/list", "/api/board/listReminder":
			writeEncryptedResp(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "rem-1", "title": "Call", "startTime": 1700001000}}})
		case "/api/board/topic/getReminder":
			writeEncryptedResp(w, zpwEnk, map[string]any{"id": "rem-1", "grid": "grp-1", "title": "Call", "startTime": 1700001000})
		case "/api/board/topic/listResponseEvent":
			writeEncryptedResp(w, zpwEnk, map[string]any{"items": []map[string]any{{"userId": "friend-1", "status": 1}}})
		case "/api/board/topic/updatev2", "/api/poll/vote", "/api/poll/option/add", "/api/poll/end",
			"/api/poll/share", "/api/board/oneone/update", "/api/board/oneone/remove", "/api/board/topic/remove":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})

		// --- ProfileOps & Lifecycle ---
		case "/api/social/profile/me-v2":
			writeEncryptedResp(w, zpwEnk, map[string]any{"userId": "uid-self", "displayName": "Self Owner", "avatar": "https://img/self.jpg"})
		case "/api/social/avatar-list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"photos": []map[string]any{{"photoId": "p1", "thumbnail": "https://img/t.jpg", "url": "https://img/f.jpg", "isActive": 1}}})
		case "/api/social/profile/avatar-url":
			writeEncryptedResp(w, zpwEnk, map[string]any{"avatar": "https://img/u.jpg"})
		case "/api/social/profile/avatar":
			writeEncryptedResp(w, zpwEnk, map[string]any{"fullAvt": "https://img/full.jpg"})
		case "/api/setting/me":
			writeEncryptedResp(w, zpwEnk, map[string]any{"show_online_status": 1, "display_seen_status": 1})
		case "/api/devices/linked":
			writeEncryptedResp(w, zpwEnk, map[string]any{"devices": map[string]any{"masterId": "m-1", "lastUpdateTs": 1700000, "companions": []map[string]any{{"deviceId": "dev-1", "deviceName": "Chrome", "platform": "Web", "isCurrent": 1}}}})
		case "/api/gid/encrypt":
			writeEncryptedResp(w, zpwEnk, map[string]any{"data": map[string]string{"friend-1": "gid-enc-1"}})
		case "/api/gid/decrypt":
			writeEncryptedResp(w, zpwEnk, map[string]any{"data": map[string]string{"gid-enc-1": "friend-1"}})
		case "/keepalive", "/api/social/profile/changefgtobg", "/api/social/profile/update", "/api/social/profile/status",
			"/api/social/profile/changeavatar", "/api/social/reuse-avatar", "/api/social/del-avatars",
			"/api/setting/update", "/api/social/profile/ping", "/api/social/profile/updatelang":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})

		// --- BusinessOps ---
		case "/api/quickmessage/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "qm-1", "keyword": "hi", "message": map[string]any{"title": "Xin chao"}}}, "version": 2})
		case "/api/quickmessage/create":
			writeEncryptedResp(w, zpwEnk, map[string]any{"id": "qm-2", "version": 3})
		case "/api/transfer/conf":
			writeEncryptedResp(w, zpwEnk, map[string]any{"banks": []map[string]any{{"bin": "970436", "code": "VCB", "name": "Vietcombank", "shortName": "VCB"}}})
		case "/api/transfer/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"myBanks": []map[string]any{{"account_id": "ba-1", "bin": "970436", "bank_name": "Vietcombank", "bank_number": "00112233", "holder_name": "NGUYEN VAN A", "is_default": 1}}})
		case "/api/transfer/create":
			writeEncryptedResp(w, zpwEnk, map[string]any{"id": "ba-2"})
		case "/api/social/friend/get-bizacc":
			writeEncryptedResp(w, zpwEnk, map[string]any{"biz": map[string]any{"desc": "Pro"}, "isBiz": 1, "pkgId": "pro", "pkgName": "zBusiness Pro"})
		case "/api/autoreply/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "ar-1", "content": "Auto reply", "enable": true}}})
		case "/api/autoreply/create":
			writeEncryptedResp(w, zpwEnk, map[string]any{"id": "ar-2"})
		case "/api/prodcatalog/catalog/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "cat-1", "name": "Main Catalog"}}})
		case "/api/prodcatalog/catalog/create":
			writeEncryptedResp(w, zpwEnk, map[string]any{"id": "cat-2"})
		case "/api/prodcatalog/product/list":
			writeEncryptedResp(w, zpwEnk, map[string]any{"items": []map[string]any{{"product_id": "prod-1", "product_name": "Item 1", "price": "100000"}}})
		case "/api/prodcatalog/product/create":
			writeEncryptedResp(w, zpwEnk, map[string]any{"product_id": "prod-2"})
		case "/api/catalog/product/upload":
			writeEncryptedResp(w, zpwEnk, map[string]any{"hdUrl": "https://cdn.example/prod.png"})
		case "/api/quickmessage/update", "/api/quickmessage/delete", "/api/transfer/update", "/api/transfer/delete",
			"/api/autoreply/update", "/api/autoreply/delete", "/api/prodcatalog/catalog/register",
			"/api/prodcatalog/catalog/update", "/api/prodcatalog/catalog/delete", "/api/prodcatalog/product/update", "/api/prodcatalog/product/mdelete":
			writeEncryptedResp(w, zpwEnk, map[string]any{"ok": true})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetEndpoints(auth.Endpoints{ChatBaseURL: srv.URL, IDBaseURL: srv.URL, JRBaseURL: srv.URL, WPABaseURL: srv.URL})
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	// Verify AccountManager interface satisfaction explicitly.
	var iface AccountManager = mgr

	acctID, err := iface.ImportCookieSession(t.Context(), "FullM3", `{"zpw_sek":"sek-m3"}`, "imei-m3", "UA-M3", "")
	if err != nil {
		t.Fatalf("ImportCookieSession: %v", err)
	}

	// Wait for WS StatusConnected.
	waitConnected := time.After(5 * time.Second)
	for {
		select {
		case ev := <-iface.Events():
			if ev.AccountID == acctID && ev.Type == EventStatusChange && ev.NewStatus == StatusConnected {
				goto connected
			}
		case <-waitConnected:
			t.Fatal("timed out waiting for StatusConnected")
		}
	}
connected:

	// Speed up limiter on test runtime for 169-API smoke sweep.
	rt, _ := mgr.getRuntime(acctID)
	rt.mu.Lock()
	rt.limiter = newZeroJitterLimiter()
	rt.apiClient, _ = newZeroJitterAPIClient(rt.httpClient, rt.limiter, *rt.session, srv.URL)
	rt.apiClient.SetWSTransport(rt.wsListener)
	rt.mu.Unlock()

	// 1. Verify My Documents conversation was seeded on bootstrap with Zalo's original name.
	var isMyCloud, isPinned int
	var cloudDisplayName string
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT is_my_cloud, is_pinned, display_name FROM zalo_conversations WHERE account_id = ? AND thread_id = 'cloud-self-99'
	`, acctID).Scan(&isMyCloud, &isPinned, &cloudDisplayName); err != nil || isMyCloud != 1 || isPinned != 1 || cloudDisplayName != "My Documents" {
		t.Fatalf("expected My Documents seeded & pinned, got (%d, %d, %q, err=%v)", isMyCloud, isPinned, cloudDisplayName, err)
	}

	// Seed a message row so WS undo, reaction, seen/delivered updates can be verified in SQLite.
	nowSec := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, content_text, sent_at, created_at)
		VALUES ('row-m1', ?, 'friend-1', 'zm-100', 'cli-100', 'friend-1', 'Hello', 1700000000000, ?)
	`, acctID, nowSec); err != nil {
		t.Fatalf("seed message: %v", err)
	}

	// 2. Push WS events: rich message, 501 undo, 612 live reacts & reactGroups, 610 old_reactions,
	//    504/524 unread_cleared, 502 seen, 601 13 friend_events + 21 group_events + sync_event.
	wsConnMu.Lock()
	wsConn := activeWS
	wsConnMu.Unlock()
	if wsConn == nil {
		t.Fatal("activeWS is nil")
	}

	pushWS := func(cmd uint16, data any) {
		body, _ := json.Marshal(map[string]any{"encrypt": 0, "data": data})
		if err := wsConn.Write(t.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
			Version: 1, Cmd: cmd, SubCmd: 0, Body: body,
		})); err != nil {
			t.Fatalf("wsConn.Write(cmd %d): %v", cmd, err)
		}
	}

	// Rich message with RealMsgID, At, Status, SubType, TTL, PropertyExt, ReplyQuote, Mentions, Styles, Attachments.
	pushWS(wire.CmdUserMsg, map[string]any{
		"msgs": []map[string]any{{
			"msgId":       "zm-rich-1",
			"cliMsgId":    "cli-rich-1",
			"realMsgId":   "real-999",
			"uidFrom":     "friend-1",
			"idTo":        "uid-self",
			"dName":       "Minh Anh",
			"msgType":     "chat.photo",
			"content":     map[string]any{"title": "Check photo", "href": "https://cdn.example/p.jpg", "thumb": "https://cdn.example/t.jpg"},
			"mentions":    `[{"uid":"uid-self","pos":0,"len":4,"type":0}]`,
			"quote":       `{"globalMsgId":"zm-100","cliMsgId":"cli-100","ownerId":"friend-1","msgType":1,"ts":1700000000000,"msg":"Hello"}`,
			"paramsExt":   `{"styles":[{"start":0,"len":5,"st":"b"}]}`,
			"propertyExt": map[string]any{"custom": 1},
			"ts":          1700000002000,
			"at":          1700000002123,
			"status":      2,
			"subType":     7,
			"ttl":         60000,
		}},
	})

	// 501 Undo (chat.undo) on zm-100
	pushWS(wire.CmdUserMsg, map[string]any{
		"actions": []map[string]any{{
			"actionType": "chat.undo",
			"msgId":      "zm-100",
			"cliMsgId":   "cli-100",
			"uidFrom":    "friend-1",
			"idTo":       "uid-self",
			"ts":         1700000003000,
		}},
	})

	// 612 Live Reaction (reacts) + 610 Old Reaction
	pushWS(wire.CmdReactionAck, map[string]any{
		"reacts": []map[string]any{{
			"msgId": "zm-100", "cliMsgId": "cli-100", "uidFrom": "friend-1", "idTo": "uid-self", "rIcon": "/-heart", "rType": 5, "ts": 1700000004000,
		}},
	})
	pushWS(wire.CmdReactionUser, map[string]any{
		"reactions": []map[string]any{{
			"msgId": "zm-100", "cliMsgId": "cli-100", "uidFrom": "friend-2", "idTo": "uid-self", "rIcon": "/-strong", "rType": 3, "ts": 1700000004100,
		}},
	})

	// 502 Seen receipt on zm-100
	pushWS(wire.CmdUserReceipt, map[string]any{
		"seens": []map[string]any{{
			"msgId": "zm-100", "uidFrom": "friend-1", "idTo": "uid-self", "ts": 1700000004500,
		}},
	})

	// 504 & 524 Unread Cleared
	pushWS(wire.CmdUserUnreadCleared, map[string]any{"threadId": "friend-1", "ts": 1700000005000})
	pushWS(wire.CmdGroupUnreadCleared, map[string]any{"gid": "grp-1", "ts": 1700000005100})

	// All 13 friend_event sub-types via cmd 601
	friendSubTypes := []string{
		wire.FriendSubTypeAdd, wire.FriendSubTypeRemove, wire.FriendSubTypeRequest,
		wire.FriendSubTypeUndoRequest, wire.FriendSubTypeRejectRequest, wire.FriendSubTypeSeenFriendReq,
		wire.FriendSubTypeBlock, wire.FriendSubTypeUnblock, wire.FriendSubTypeBlockCall,
		wire.FriendSubTypeUnblockCall, wire.FriendSubTypePinUnpin, wire.FriendSubTypePinCreate,
		wire.FriendSubTypeAlias,
	}
	for _, st := range friendSubTypes {
		pushWS(wire.CmdNotice, map[string]any{
			"controls": []map[string]any{{
				"content": map[string]any{
					"act_type": "friend_event",
					"sub_type": st,
					"actorUid": "friend-1",
					"uid":      "friend-2",
					"ts":       1700000006000,
				},
			}},
		})
	}

	// All 21 group_event sub-types via cmd 601
	groupSubTypes := []string{
		wire.GroupSubTypeJoin, wire.GroupSubTypeLeave, wire.GroupSubTypeRemoveMember,
		wire.GroupSubTypeAddAdmin, wire.GroupSubTypeRemoveAdmin, wire.GroupSubTypeNewLink,
		wire.GroupSubTypeUpdateSetting, wire.GroupSubTypeUpdate, wire.GroupSubTypeUpdateAvatar,
		wire.GroupSubTypeJoinRequest, wire.GroupSubTypePinTopic, wire.GroupSubTypeUpdateTopic,
		wire.GroupSubTypeRemoveTopic, wire.GroupSubTypeBoardPoll, wire.GroupSubTypeRemindTopic,
		wire.GroupSubTypeAcceptRemind, wire.GroupSubTypeRejectRemind, wire.GroupSubTypeBlockMember,
		wire.GroupSubTypeUnblockMember, wire.GroupSubTypeDisperse, wire.GroupSubTypeUnknown,
	}
	for _, st := range groupSubTypes {
		subPayload := st
		if st == wire.GroupSubTypeUnknown {
			subPayload = "unrecognized_future_group_event"
		}
		pushWS(wire.CmdNotice, map[string]any{
			"controls": []map[string]any{{
				"content": map[string]any{
					"act_type":  "group_event",
					"sub_type":  subPayload,
					"groupId":   "grp-ws-1",
					"actorUid":  "uid-self",
					"targetUid": "friend-1",
					"ts":        1700000007000,
				},
			}},
		})
	}

	// cmd 601 sync_event
	pushWS(wire.CmdNotice, map[string]any{
		"controls": []map[string]any{{
			"content": map[string]any{
				"act_type": "sync_event",
				"sub_type": "conv_sync",
				"ts":       1700000008000,
			},
		}},
	})

	// Collect and verify all WS events!
	var gotRichMsg, gotUndo, gotLiveReact, gotOldReact, gotSeen, gotSyncEv bool
	unreadClearedThreads := map[string]bool{}
	seenFriendSubs := map[string]bool{}
	seenGroupSubs := map[string]bool{}

	deadline := time.After(5 * time.Second)
	for !gotRichMsg || !gotUndo || !gotLiveReact || !gotOldReact || !gotSeen || !gotSyncEv ||
		len(unreadClearedThreads) < 2 || len(seenFriendSubs) < 13 || len(seenGroupSubs) < 21 {
		select {
		case ev := <-iface.Events():
			if ev.AccountID != acctID {
				continue
			}
			switch ev.Type {
			case EventMessage:
				if ev.ZaloMsgID == "zm-rich-1" {
					if ev.RealMsgID != "real-999" || ev.At != 1700000002123 || ev.Status != 2 ||
						ev.SubType != "7" || ev.TTL != 60000 || len(ev.PropertyExt) == 0 ||
						ev.ReplyQuote == nil || ev.ReplyQuote.MsgID != "zm-100" ||
						len(ev.Mentions) != 1 || len(ev.Styles) != 1 || len(ev.Attachments) != 1 {
						t.Fatalf("extended EventMessage fields missing: %+v", ev)
					}
					gotRichMsg = true
				}
			case EventUndo:
				if ev.ZaloMsgID == "zm-100" {
					gotUndo = true
				}
			case EventReaction:
				if ev.ZaloMsgID == "zm-100" && ev.Text == "/-heart" && !ev.IsHistorical {
					gotLiveReact = true
				}
				if ev.ZaloMsgID == "zm-100" && ev.Text == "/-strong" && ev.IsHistorical {
					gotOldReact = true
				}
			case EventSeen:
				if ev.ZaloMsgID == "zm-100" {
					gotSeen = true
				}
			case EventUnreadCleared:
				unreadClearedThreads[ev.ThreadID] = true
			case EventFriendEvent:
				seenFriendSubs[ev.SubType] = true
			case EventGroupEvent:
				seenGroupSubs[ev.SubType] = true
			case EventSyncEvent:
				if ev.SubType == "conv_sync" {
					gotSyncEv = true
				}
			case EventDelete, EventTyping, EventDelivered, EventUploadProgress, EventStatusChange, EventSyncBatch:
			}
		case <-deadline:
			t.Fatalf("timed out waiting WS pipeline events: rich=%v undo=%v liveReact=%v oldReact=%v seen=%v sync=%v uc=%d friend=%d/13 group=%d/21",
				gotRichMsg, gotUndo, gotLiveReact, gotOldReact, gotSeen, gotSyncEv,
				len(unreadClearedThreads), len(seenFriendSubs), len(seenGroupSubs))
		}
	}

	// Verify SQLite updates from WS events (recall, reactions, seen, unread cleared).
	var recalled int
	var reactionsJSON, deliveryStatus string
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT is_recalled, reactions_json, delivery_status FROM messages WHERE account_id = ? AND zalo_msg_id = 'zm-100'
	`, acctID).Scan(&recalled, &reactionsJSON, &deliveryStatus); err != nil {
		t.Fatalf("query message row: %v", err)
	}
	if recalled != 1 || !strings.Contains(reactionsJSON, "/-heart") || deliveryStatus != deliveryStatusSeen {
		t.Fatalf("unexpected message DB state: recalled=%d reactions=%s delivery=%s", recalled, reactionsJSON, deliveryStatus)
	}
	var unreadCount int
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT unread_count FROM zalo_conversations WHERE account_id = ? AND thread_id = 'friend-1'
	`, acctID).Scan(&unreadCount); err != nil || unreadCount != 0 {
		t.Fatalf("expected unread_count=0 after 504 unread_cleared, got %d (err=%v)", unreadCount, err)
	}

	// 3. Test WSTransport RPC wiring: RequestOldMessages + SyncMessages + async UploadAttachment (cmd 601).
	if err := iface.RequestOldMessages(t.Context(), acctID, "friend-1", "user", "zm-100"); err != nil {
		t.Fatalf("RequestOldMessages: %v", err)
	}
	var gotOldRPC bool
	oldDeadline := time.After(3 * time.Second)
	for !gotOldRPC {
		select {
		case ev := <-iface.Events():
			if ev.AccountID == acctID && ev.Type == EventMessage && ev.ZaloMsgID == "old-ws-1" && ev.IsHistorical {
				gotOldRPC = true
			}
		case <-oldDeadline:
			t.Fatal("expected historical EventMessage from RequestOldMessages WS RPC")
		}
	}

	if _, err := iface.SyncMessages(t.Context(), acctID, "cursor-0"); err != nil {
		t.Fatalf("SyncMessages: %v", err)
	}

	upRes, err := iface.UploadAttachment(t.Context(), acctID, "friend-1", "user", "report.pdf", []byte("%PDF-1.4 sample"))
	if err != nil || upRes.FileURL != "https://cdn.example.com/async.pdf" {
		t.Fatalf("async UploadAttachment = (%+v, %v)", upRes, err)
	}

	// 4. Test Seen batching (>50 items -> 50 + 50 + 20).
	receipts := make([]ReceiptMessage, 120)
	for i := range receipts {
		receipts[i] = ReceiptMessage{CliMsgID: "c-" + strconv.Itoa(i), GlobalMsgID: "g-" + strconv.Itoa(i), SenderUID: "friend-1", DestUID: "0", Timestamp: 1700000000000}
	}
	if err := iface.SendSeenBatch(t.Context(), acctID, "friend-1", "user", receipts); err != nil {
		t.Fatalf("SendSeenBatch: %v", err)
	}
	seenMu.Lock()
	gotBatches := append([]int(nil), seenBatchSizes...)
	seenMu.Unlock()
	if len(gotBatches) != 3 || gotBatches[0] != 50 || gotBatches[1] != 50 || gotBatches[2] != 20 {
		t.Fatalf("expected seen batch sizes [50 50 20], got %v", gotBatches)
	}

	// 5. Exercise all 9 domain facades through AccountManager & verify SQLite persistence + ZERO PIN storage.
	// LifecycleOps
	if err := iface.KeepAlive(t.Context(), acctID); err != nil {
		t.Fatalf("KeepAlive: %v", err)
	}
	if err := iface.LostFocus(t.Context(), acctID, "friend-1", "user"); err != nil {
		t.Fatalf("LostFocus: %v", err)
	}
	if gid, err := iface.EncryptGlobalID(t.Context(), acctID, "friend-1"); err != nil || gid != "gid-enc-1" {
		t.Fatalf("EncryptGlobalID = (%q, %v)", gid, err)
	}
	if dec, err := iface.DecryptGlobalID(t.Context(), acctID, []string{"gid-enc-1"}); err != nil || dec["gid-enc-1"] != "friend-1" {
		t.Fatalf("DecryptGlobalID = (%v, %v)", dec, err)
	}

	// ChatOps & MediaOps
	sendRes, err := iface.SendMessage(t.Context(), acctID, SendMessageRequest{
		ThreadID:   "friend-1",
		ThreadType: "user",
		Text:       "Rich msg",
		Attachments: []AttachmentUpload{{
			FileName: "preview.png",
			FileURL:  "https://cdn.example.com/preview.png",
			FileID:   "fid-pre-1",
			FileType: "image",
			FileSize: 4096,
			Width:    640,
			Height:   480,
		}},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if sendRes.MsgID != "msg-out-1" || len(sendRes.Attachments) != 1 || sendRes.Attachments[0].FileURL != "https://cdn.example.com/preview.png" {
		t.Fatalf("unexpected SendMessageResult with pre-uploaded attachment: %+v", sendRes)
	}
	photoSendMu.Lock()
	photoParams := lastPhotoSendParams
	photoSendMu.Unlock()
	if photoParams == nil || photoParams["normalUrl"] != "https://cdn.example.com/preview.png" ||
		photoParams["width"] != float64(640) || photoParams["height"] != float64(480) ||
		photoParams["totalSize"] != float64(4096) {
		t.Fatalf("unexpected photo_original/send params: %+v", photoParams)
	}
	if _, err := iface.ForwardMessage(t.Context(), acctID, ForwardMessageRequest{ThreadIDs: []string{"friend-1"}, ThreadType: "user", Message: "Fwd"}); err != nil {
		t.Fatalf("ForwardMessage: %v", err)
	}
	if err := iface.SendDeliveredBatch(t.Context(), acctID, "friend-1", "user", receipts[:2], false); err != nil {
		t.Fatalf("SendDeliveredBatch: %v", err)
	}
	if _, err := iface.AddReactionWithOptions(t.Context(), acctID, AddReactionRequest{ThreadID: "friend-1", ThreadType: "user", MsgID: "zm-100", Icon: "/-heart"}); err != nil {
		t.Fatalf("AddReactionWithOptions: %v", err)
	}
	if err := iface.UndoMessage(t.Context(), acctID, "friend-1", "user", "zm-100", "cli-100"); err != nil {
		t.Fatalf("UndoMessage: %v", err)
	}
	if err := iface.DeleteMessage(t.Context(), acctID, DeleteMessageRequest{ThreadID: "friend-1", ThreadType: "user", MsgID: "zm-100", OnlyMe: true}); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	if _, err := iface.SendVideo(t.Context(), acctID, SendVideoRequest{ThreadID: "friend-1", ThreadType: "user", VideoURL: "https://cdn.example/v.mp4"}); err != nil {
		t.Fatalf("SendVideo: %v", err)
	}
	if _, err := iface.SendVoiceWithOptions(t.Context(), acctID, SendVoiceRequest{ThreadID: "friend-1", ThreadType: "user", VoiceURL: "https://cdn.example/v.aac"}); err != nil {
		t.Fatalf("SendVoiceWithOptions: %v", err)
	}
	if _, err := iface.SendLinkWithOptions(t.Context(), acctID, SendLinkRequest{ThreadID: "friend-1", ThreadType: "user", URL: "https://example.com", Title: "Ex"}); err != nil {
		t.Fatalf("SendLinkWithOptions: %v", err)
	}
	if _, err := iface.ParseLink(t.Context(), acctID, "https://example.com"); err != nil {
		t.Fatalf("ParseLink: %v", err)
	}
	if scan, err := iface.ScanURL(t.Context(), acctID, "https://example.com"); err != nil || !scan.IsSafe {
		t.Fatalf("ScanURL = (%+v, %v)", scan, err)
	}
	if _, err := iface.SendSticker(t.Context(), acctID, "friend-1", "user", 10, 1, 1); err != nil {
		t.Fatalf("SendSticker: %v", err)
	}
	if _, err := iface.SendCard(t.Context(), acctID, SendCardRequest{ThreadID: "friend-1", ThreadType: "user", UserID: "friend-2"}); err != nil {
		t.Fatalf("SendCard: %v", err)
	}
	if _, err := iface.SendBankCard(t.Context(), acctID, SendBankCardRequest{ThreadID: "friend-1", ThreadType: "user", BinBank: "VCB", NumAccBank: "001122", NameAcc: "TEST"}); err != nil {
		t.Fatalf("SendBankCard: %v", err)
	}
	if cats, err := iface.GetStickerCategories(t.Context(), acctID); err != nil || len(cats) == 0 {
		t.Fatalf("GetStickerCategories = (%v, %v)", cats, err)
	}
	if _, err := iface.GetStickerCategoryInfo(t.Context(), acctID, 1); err != nil {
		t.Fatalf("GetStickerCategoryInfo: %v", err)
	}
	if _, err := iface.GetStickerCategoryDetail(t.Context(), acctID, 1); err != nil {
		t.Fatalf("GetStickerCategoryDetail: %v", err)
	}
	if _, err := iface.GetStickerSuggestedKeywords(t.Context(), acctID); err != nil {
		t.Fatalf("GetStickerSuggestedKeywords: %v", err)
	}
	if _, err := iface.GetStickers(t.Context(), acctID, "hi"); err != nil {
		t.Fatalf("GetStickers: %v", err)
	}
	if _, err := iface.GetStickersDetail(t.Context(), acctID, []int{10}); err != nil {
		t.Fatalf("GetStickersDetail: %v", err)
	}
	if _, err := iface.SearchSticker(t.Context(), acctID, "hi", 1, 10); err != nil {
		t.Fatalf("SearchSticker: %v", err)
	}
	if _, err := iface.GetTenorStickerMapping(t.Context(), acctID, "hi"); err != nil {
		t.Fatalf("GetTenorStickerMapping: %v", err)
	}
	if _, err := iface.GetGiphyCategories(t.Context(), acctID); err != nil {
		t.Fatalf("GetGiphyCategories: %v", err)
	}
	if _, err := iface.GetGiphyGifDictionaries(t.Context(), acctID, "reaction"); err != nil {
		t.Fatalf("GetGiphyGifDictionaries: %v", err)
	}
	if _, err := iface.GetGiphyGifTrending(t.Context(), acctID, 0, 10); err != nil {
		t.Fatalf("GetGiphyGifTrending: %v", err)
	}
	if _, err := iface.SearchGiphyGif(t.Context(), acctID, "fun", 0, 10); err != nil {
		t.Fatalf("SearchGiphyGif: %v", err)
	}

	// ConversationOps + Zero Hidden Chat PIN persistence
	secretPin := "998877"
	if _, err := iface.GetPinConversations(t.Context(), acctID); err != nil {
		t.Fatalf("GetPinConversations: %v", err)
	}
	if err := iface.SetPinnedConversations(t.Context(), acctID, []string{"friend-1"}, true); err != nil {
		t.Fatalf("SetPinnedConversations: %v", err)
	}
	if _, err := iface.GetMute(t.Context(), acctID); err != nil {
		t.Fatalf("GetMute: %v", err)
	}
	if err := iface.SetMute(t.Context(), acctID, "friend-1", "user", 3600, 1); err != nil {
		t.Fatalf("SetMute: %v", err)
	}
	if _, err := iface.GetUnreadMark(t.Context(), acctID); err != nil {
		t.Fatalf("GetUnreadMark: %v", err)
	}
	if err := iface.AddUnreadMark(t.Context(), acctID, "friend-1", "user"); err != nil {
		t.Fatalf("AddUnreadMark: %v", err)
	}
	if err := iface.RemoveUnreadMark(t.Context(), acctID, "friend-1", "user"); err != nil {
		t.Fatalf("RemoveUnreadMark: %v", err)
	}
	if _, err := iface.GetArchivedChatList(t.Context(), acctID); err != nil {
		t.Fatalf("GetArchivedChatList: %v", err)
	}
	if err := iface.UpdateArchivedChatList(t.Context(), acctID, "friend-2", "user", true); err != nil {
		t.Fatalf("UpdateArchivedChatList: %v", err)
	}
	if _, err := iface.GetHiddenConversations(t.Context(), acctID); err != nil {
		t.Fatalf("GetHiddenConversations: %v", err)
	}
	if err := iface.SetHiddenConversations(t.Context(), acctID, []HiddenConversation{
		{ThreadID: "secret-1", ThreadType: "user"},
		{ThreadID: "secret-group-1", ThreadType: "group"},
	}, true, secretPin); err != nil {
		t.Fatalf("SetHiddenConversations: %v", err)
	}
	var hiddenGroupType string
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT thread_type FROM zalo_conversations WHERE account_id = ? AND thread_id = 'secret-group-1' AND is_hidden = 1
	`, acctID).Scan(&hiddenGroupType); err != nil || hiddenGroupType != "group" {
		t.Fatalf("expected hidden group thread_type='group', got %q (err=%v)", hiddenGroupType, err)
	}
	if err := iface.UpdateHiddenConversPin(t.Context(), acctID, secretPin, "665544"); err != nil {
		t.Fatalf("UpdateHiddenConversPin: %v", err)
	}
	if err := iface.ResetHiddenConversPin(t.Context(), acctID); err != nil {
		t.Fatalf("ResetHiddenConversPin: %v", err)
	}
	if _, err := iface.GetAutoDeleteChat(t.Context(), acctID); err != nil {
		t.Fatalf("GetAutoDeleteChat: %v", err)
	}
	if err := iface.UpdateAutoDeleteChat(t.Context(), acctID, "friend-1", "user", 86400000); err != nil {
		t.Fatalf("UpdateAutoDeleteChat: %v", err)
	}
	if err := iface.DeleteChat(t.Context(), acctID, "friend-2", "user", "m1", "c1"); err != nil {
		t.Fatalf("DeleteChat: %v", err)
	}
	if st, err := iface.GetLabelState(t.Context(), acctID); err != nil || len(st.Labels) != 1 || st.Version != 5 {
		t.Fatalf("GetLabelState = (%+v, %v)", st, err)
	}
	if err := iface.UpdateLabelState(t.Context(), acctID, LabelState{Labels: []LabelInfo{{ID: "l1", Text: "VIP", Color: "#ff0000"}}, Version: 6}); err != nil {
		t.Fatalf("UpdateLabelState: %v", err)
	}

	// Verify ZERO Hidden Chat PIN persistence across SQLite tables & Vault.
	for _, pinCandidate := range []string{secretPin, "665544"} {
		var foundCount int
		_ = db.SQL().QueryRowContext(t.Context(), `
			SELECT COUNT(*) FROM zalo_conversations WHERE account_id = ? AND (display_name LIKE ? OR last_msg_preview LIKE ?)
		`, acctID, "%"+pinCandidate+"%", "%"+pinCandidate+"%").Scan(&foundCount)
		if foundCount > 0 {
			t.Fatalf("hidden PIN %q leaked into zalo_conversations", pinCandidate)
		}
		_ = db.SQL().QueryRowContext(t.Context(), `
			SELECT COUNT(*) FROM vault_secrets WHERE entity_id = ? AND purpose LIKE '%pin%'
		`, acctID).Scan(&foundCount)
		if foundCount > 0 {
			t.Fatalf("hidden PIN leaked into vault_secrets")
		}
	}

	// SocialOps
	if th, err := iface.SyncFriendsAndGroups(t.Context(), acctID); err != nil || len(th) < 2 {
		t.Fatalf("SyncFriendsAndGroups = (%d, %v)", len(th), err)
	}
	if _, err := iface.GetAllFriends(t.Context(), acctID); err != nil {
		t.Fatalf("GetAllFriends: %v", err)
	}
	if _, err := iface.GetMiniProfiles(t.Context(), acctID, []string{"friend-1"}); err != nil {
		t.Fatalf("GetMiniProfiles: %v", err)
	}
	if _, err := iface.GetExtraFriendInfo(t.Context(), acctID, []string{"friend-1"}); err != nil {
		t.Fatalf("GetExtraFriendInfo: %v", err)
	}
	if _, err := iface.GetCloseFriends(t.Context(), acctID); err != nil {
		t.Fatalf("GetCloseFriends: %v", err)
	}
	if _, err := iface.GetFriendOnlines(t.Context(), acctID); err != nil {
		t.Fatalf("GetFriendOnlines: %v", err)
	}
	if _, err := iface.LastOnline(t.Context(), acctID, "friend-1"); err != nil {
		t.Fatalf("LastOnline: %v", err)
	}
	if _, err := iface.GetQR(t.Context(), acctID, []string{"friend-1"}); err != nil {
		t.Fatalf("GetQR: %v", err)
	}
	if _, err := iface.FindUser(t.Context(), acctID, "0901234567"); err != nil {
		t.Fatalf("FindUser: %v", err)
	}
	if _, err := iface.FindUserByUsername(t.Context(), acctID, "minhanh"); err != nil {
		t.Fatalf("FindUserByUsername: %v", err)
	}
	if _, err := iface.GetMultiUsersByPhones(t.Context(), acctID, []string{"0901234567"}); err != nil {
		t.Fatalf("GetMultiUsersByPhones: %v", err)
	}
	if err := iface.SendFriendRequest(t.Context(), acctID, "stranger-1", "Hi"); err != nil {
		t.Fatalf("SendFriendRequest: %v", err)
	}
	if err := iface.AcceptFriendRequest(t.Context(), acctID, "rec-1"); err != nil {
		t.Fatalf("AcceptFriendRequest: %v", err)
	}
	if err := iface.RejectFriendRequest(t.Context(), acctID, "rec-2"); err != nil {
		t.Fatalf("RejectFriendRequest: %v", err)
	}
	if err := iface.UndoFriendRequest(t.Context(), acctID, "stranger-1"); err != nil {
		t.Fatalf("UndoFriendRequest: %v", err)
	}
	if _, err := iface.GetSentFriendRequest(t.Context(), acctID); err != nil {
		t.Fatalf("GetSentFriendRequest: %v", err)
	}
	if _, err := iface.GetFriendRecommendations(t.Context(), acctID); err != nil {
		t.Fatalf("GetFriendRecommendations: %v", err)
	}
	if _, err := iface.GetFriendRequestStatus(t.Context(), acctID, "friend-1"); err != nil {
		t.Fatalf("GetFriendRequestStatus: %v", err)
	}
	if _, err := iface.GetAliasList(t.Context(), acctID); err != nil {
		t.Fatalf("GetAliasList: %v", err)
	}
	if err := iface.ChangeFriendAlias(t.Context(), acctID, "friend-1", "Vip Friend"); err != nil {
		t.Fatalf("ChangeFriendAlias: %v", err)
	}
	if err := iface.RemoveFriendAlias(t.Context(), acctID, "friend-1"); err != nil {
		t.Fatalf("RemoveFriendAlias: %v", err)
	}
	if err := iface.BlockUser(t.Context(), acctID, "spam-1"); err != nil {
		t.Fatalf("BlockUser: %v", err)
	}
	if err := iface.UnblockUser(t.Context(), acctID, "spam-1"); err != nil {
		t.Fatalf("UnblockUser: %v", err)
	}
	if err := iface.BlockViewFeed(t.Context(), acctID, "spam-1", true); err != nil {
		t.Fatalf("BlockViewFeed: %v", err)
	}
	if _, err := iface.GetRelatedFriendGroup(t.Context(), acctID, "friend-1"); err != nil {
		t.Fatalf("GetRelatedFriendGroup: %v", err)
	}
	if _, err := iface.GetFriendBoardList(t.Context(), acctID, "friend-1"); err != nil {
		t.Fatalf("GetFriendBoardList: %v", err)
	}
	if err := iface.SendReport(t.Context(), acctID, "spam-1", "user", 1, "spam"); err != nil {
		t.Fatalf("SendReport: %v", err)
	}
	if err := iface.RemoveFriend(t.Context(), acctID, "rec-1"); err != nil {
		t.Fatalf("RemoveFriend: %v", err)
	}

	// GroupOps
	png32 := makeTestPNG(32, 32)
	if _, err := iface.GetAllGroups(t.Context(), acctID); err != nil {
		t.Fatalf("GetAllGroups: %v", err)
	}
	if _, err := iface.GetExtraGroupInfo(t.Context(), acctID, "grp-1"); err != nil {
		t.Fatalf("GetExtraGroupInfo: %v", err)
	}
	if _, err := iface.GetGroupMembersInfo(t.Context(), acctID, []string{"friend-1"}); err != nil {
		t.Fatalf("GetGroupMembersInfo: %v", err)
	}
	if _, err := iface.CreateGroup(t.Context(), acctID, CreateGroupRequest{Name: "NewGrp", MemberUIDs: []string{"friend-1"}}); err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if err := iface.ChangeGroupName(t.Context(), acctID, "grp-1", "RenamedGrp"); err != nil {
		t.Fatalf("ChangeGroupName: %v", err)
	}
	if err := iface.ChangeGroupAvatar(t.Context(), acctID, "grp-1", png32); err != nil {
		t.Fatalf("ChangeGroupAvatar: %v", err)
	}
	bTrue := true
	if err := iface.UpdateGroupSettings(t.Context(), acctID, "grp-1", GroupSettings{BlockName: &bTrue}); err != nil {
		t.Fatalf("UpdateGroupSettings: %v", err)
	}
	if err := iface.UpgradeGroupToCommunity(t.Context(), acctID, "grp-1"); err != nil {
		t.Fatalf("UpgradeGroupToCommunity: %v", err)
	}
	if err := iface.AddUserToGroup(t.Context(), acctID, "grp-1", []string{"friend-2"}); err != nil {
		t.Fatalf("AddUserToGroup: %v", err)
	}
	if err := iface.AddGroupDeputy(t.Context(), acctID, "grp-1", []string{"friend-2"}); err != nil {
		t.Fatalf("AddGroupDeputy: %v", err)
	}
	if err := iface.RemoveGroupDeputy(t.Context(), acctID, "grp-1", []string{"friend-2"}); err != nil {
		t.Fatalf("RemoveGroupDeputy: %v", err)
	}
	if err := iface.RemoveUserFromGroup(t.Context(), acctID, "grp-1", []string{"friend-2"}); err != nil {
		t.Fatalf("RemoveUserFromGroup: %v", err)
	}
	if err := iface.InviteUserToGroups(t.Context(), acctID, "friend-2", []string{"grp-1"}); err != nil {
		t.Fatalf("InviteUserToGroups: %v", err)
	}
	if err := iface.ChangeGroupOwner(t.Context(), acctID, "grp-1", "friend-1"); err != nil {
		t.Fatalf("ChangeGroupOwner: %v", err)
	}
	if _, err := iface.GetPendingGroupMembers(t.Context(), acctID, "grp-1"); err != nil {
		t.Fatalf("GetPendingGroupMembers: %v", err)
	}
	if err := iface.ReviewPendingMemberRequest(t.Context(), acctID, "grp-1", []string{"pend-1"}, true); err != nil {
		t.Fatalf("ReviewPendingMemberRequest: %v", err)
	}
	if _, err := iface.GetGroupBlockedMember(t.Context(), acctID, "grp-1", 1, 20); err != nil {
		t.Fatalf("GetGroupBlockedMember: %v", err)
	}
	if err := iface.AddGroupBlockedMember(t.Context(), acctID, "grp-1", []string{"blk-2"}); err != nil {
		t.Fatalf("AddGroupBlockedMember: %v", err)
	}
	if err := iface.RemoveGroupBlockedMember(t.Context(), acctID, "grp-1", []string{"blk-2"}); err != nil {
		t.Fatalf("RemoveGroupBlockedMember: %v", err)
	}
	if _, err := iface.EnableGroupLink(t.Context(), acctID, "grp-1"); err != nil {
		t.Fatalf("EnableGroupLink: %v", err)
	}
	if _, err := iface.GetGroupLinkDetail(t.Context(), acctID, "grp-1"); err != nil {
		t.Fatalf("GetGroupLinkDetail: %v", err)
	}
	if err := iface.DisableGroupLink(t.Context(), acctID, "grp-1"); err != nil {
		t.Fatalf("DisableGroupLink: %v", err)
	}
	if _, err := iface.GetGroupLinkInfo(t.Context(), acctID, "https://zalo.me/g/ext"); err != nil {
		t.Fatalf("GetGroupLinkInfo: %v", err)
	}
	if err := iface.JoinGroupLink(t.Context(), acctID, "https://zalo.me/g/ext"); err != nil {
		t.Fatalf("JoinGroupLink: %v", err)
	}
	if _, err := iface.GetGroupInviteBoxList(t.Context(), acctID, 1, 20); err != nil {
		t.Fatalf("GetGroupInviteBoxList: %v", err)
	}
	if _, err := iface.GetGroupInviteBoxInfo(t.Context(), acctID, "inv-1"); err != nil {
		t.Fatalf("GetGroupInviteBoxInfo: %v", err)
	}
	if err := iface.JoinGroupInviteBox(t.Context(), acctID, "inv-1"); err != nil {
		t.Fatalf("JoinGroupInviteBox: %v", err)
	}
	if err := iface.DeleteGroupInviteBox(t.Context(), acctID, "inv-1"); err != nil {
		t.Fatalf("DeleteGroupInviteBox: %v", err)
	}
	if err := iface.LeaveGroup(t.Context(), acctID, "grp-new", true); err != nil {
		t.Fatalf("LeaveGroup: %v", err)
	}
	if err := iface.DisperseGroup(t.Context(), acctID, "grp-1"); err != nil {
		t.Fatalf("DisperseGroup: %v", err)
	}

	// BoardOps
	if _, err := iface.CreatePollWithOptions(t.Context(), acctID, CreatePollRequest{GroupID: "grp-2", Question: "Lunch?", Options: []string{"Pho", "Bun"}}); err != nil {
		t.Fatalf("CreatePollWithOptions: %v", err)
	}
	if _, err := iface.GetPollDetail(t.Context(), acctID, "poll-1"); err != nil {
		t.Fatalf("GetPollDetail: %v", err)
	}
	if err := iface.AddPollOptions(t.Context(), acctID, "poll-1", []string{"Com"}); err != nil {
		t.Fatalf("AddPollOptions: %v", err)
	}
	if err := iface.LockPoll(t.Context(), acctID, "poll-1"); err != nil {
		t.Fatalf("LockPoll: %v", err)
	}
	if err := iface.SharePoll(t.Context(), acctID, "poll-1"); err != nil {
		t.Fatalf("SharePoll: %v", err)
	}
	if _, err := iface.CreateReminderWithOptions(t.Context(), acctID, CreateReminderRequest{ThreadID: "friend-1", ThreadType: "user", Title: "Follow up", StartAt: 1700005000}); err != nil {
		t.Fatalf("CreateReminderWithOptions: %v", err)
	}
	if err := iface.EditReminderWithOptions(t.Context(), acctID, EditReminderRequest{ThreadID: "friend-1", ThreadType: "user", ReminderID: "rem-1", Title: "Follow up 2", StartAt: 1700006000}); err != nil {
		t.Fatalf("EditReminderWithOptions: %v", err)
	}
	if _, err := iface.GetReminder(t.Context(), acctID, "rem-1"); err != nil {
		t.Fatalf("GetReminder: %v", err)
	}

	// ProfileOps
	if prof, err := iface.FetchAccountInfo(t.Context(), acctID); err != nil || prof.DisplayName != "Self Owner" {
		t.Fatalf("FetchAccountInfo = (%+v, %v)", prof, err)
	}
	if err := iface.UpdateProfile(t.Context(), acctID, UpdateProfileRequest{Name: "Updated Owner", DOB: "1995-01-01", Gender: 0}); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	if err := iface.UpdateProfileBio(t.Context(), acctID, "Working"); err != nil {
		t.Fatalf("UpdateProfileBio: %v", err)
	}
	if err := iface.ChangeAccountAvatar(t.Context(), acctID, png32); err != nil {
		t.Fatalf("ChangeAccountAvatar: %v", err)
	}
	if _, err := iface.GetAvatarList(t.Context(), acctID, 1, 10); err != nil {
		t.Fatalf("GetAvatarList: %v", err)
	}
	if _, err := iface.GetAvatarUrlProfile(t.Context(), acctID, "friend-1"); err != nil {
		t.Fatalf("GetAvatarUrlProfile: %v", err)
	}
	if _, err := iface.GetFullAvatar(t.Context(), acctID, "friend-1"); err != nil {
		t.Fatalf("GetFullAvatar: %v", err)
	}
	if err := iface.ReuseAvatar(t.Context(), acctID, "p1"); err != nil {
		t.Fatalf("ReuseAvatar: %v", err)
	}
	if err := iface.DeleteAvatar(t.Context(), acctID, "p1"); err != nil {
		t.Fatalf("DeleteAvatar: %v", err)
	}
	if _, err := iface.GetSettings(t.Context(), acctID); err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if err := iface.UpdateSettings(t.Context(), acctID, ZaloSettings{ShowOnlineStatus: 1, DisplaySeenStatus: 1}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if _, err := iface.GetListDevice(t.Context(), acctID); err != nil {
		t.Fatalf("GetListDevice: %v", err)
	}
	if err := iface.UpdateActiveStatus(t.Context(), acctID, true); err != nil {
		t.Fatalf("UpdateActiveStatus: %v", err)
	}
	if err := iface.UpdateLang(t.Context(), acctID, "en"); err != nil {
		t.Fatalf("UpdateLang: %v", err)
	}

	// BusinessOps
	if _, err := iface.GetQuickMessageList(t.Context(), acctID); err != nil {
		t.Fatalf("GetQuickMessageList: %v", err)
	}
	if _, err := iface.AddQuickMessage(t.Context(), acctID, QuickMessageRequest{Keyword: "bye", Title: "Tam biet"}); err != nil {
		t.Fatalf("AddQuickMessage: %v", err)
	}
	if err := iface.UpdateQuickMessage(t.Context(), acctID, "qm-2", QuickMessageRequest{Keyword: "bye", Title: "Bye!"}); err != nil {
		t.Fatalf("UpdateQuickMessage: %v", err)
	}
	if err := iface.RemoveQuickMessage(t.Context(), acctID, "qm-2"); err != nil {
		t.Fatalf("RemoveQuickMessage: %v", err)
	}
	if _, err := iface.GetListBank(t.Context(), acctID); err != nil {
		t.Fatalf("GetListBank: %v", err)
	}
	if _, err := iface.GetListBankAccount(t.Context(), acctID); err != nil {
		t.Fatalf("GetListBankAccount: %v", err)
	}
	if _, err := iface.CreateBankAccount(t.Context(), acctID, BankAccountRequest{BIN: "VCB", BankName: "Vietcombank", BankNumber: "999888", HolderName: "OWNER"}); err != nil {
		t.Fatalf("CreateBankAccount: %v", err)
	}
	if err := iface.UpdateBankAccount(t.Context(), acctID, "ba-2", BankAccountRequest{BIN: "VCB", BankName: "Vietcombank", BankNumber: "999888", HolderName: "OWNER 2"}); err != nil {
		t.Fatalf("UpdateBankAccount: %v", err)
	}
	if err := iface.DeleteBankAccount(t.Context(), acctID, "ba-2"); err != nil {
		t.Fatalf("DeleteBankAccount: %v", err)
	}
	if biz, err := iface.GetBizAccount(t.Context(), acctID); err != nil || !biz.IsBusiness {
		t.Fatalf("GetBizAccount = (%+v, %v)", biz, err)
	}
	if _, err := iface.GetAutoReplyList(t.Context(), acctID); err != nil {
		t.Fatalf("GetAutoReplyList: %v", err)
	}
	if _, err := iface.CreateAutoReply(t.Context(), acctID, AutoReplyRequest{Content: "Hi", Enable: true}); err != nil {
		t.Fatalf("CreateAutoReply: %v", err)
	}
	if err := iface.UpdateAutoReply(t.Context(), acctID, "ar-2", AutoReplyRequest{Content: "Hi 2", Enable: false}); err != nil {
		t.Fatalf("UpdateAutoReply: %v", err)
	}
	if err := iface.DeleteAutoReply(t.Context(), acctID, "ar-2"); err != nil {
		t.Fatalf("DeleteAutoReply: %v", err)
	}
	if err := iface.RegisterCatalog(t.Context(), acctID); err != nil {
		t.Fatalf("RegisterCatalog: %v", err)
	}
	if _, err := iface.GetCatalogList(t.Context(), acctID, 1, 20); err != nil {
		t.Fatalf("GetCatalogList: %v", err)
	}
	if _, err := iface.CreateCatalog(t.Context(), acctID, CatalogRequest{Name: "C2"}); err != nil {
		t.Fatalf("CreateCatalog: %v", err)
	}
	if err := iface.UpdateCatalog(t.Context(), acctID, "cat-2", CatalogRequest{Name: "C2-up"}); err != nil {
		t.Fatalf("UpdateCatalog: %v", err)
	}
	if err := iface.DeleteCatalog(t.Context(), acctID, "cat-2"); err != nil {
		t.Fatalf("DeleteCatalog: %v", err)
	}
	if _, err := iface.GetProductCatalogList(t.Context(), acctID, "cat-1", 1, 20); err != nil {
		t.Fatalf("GetProductCatalogList: %v", err)
	}
	if _, err := iface.CreateProductCatalog(t.Context(), acctID, ProductRequest{CatalogID: "cat-1", Name: "P2", Price: "50000"}); err != nil {
		t.Fatalf("CreateProductCatalog: %v", err)
	}
	if err := iface.UpdateProductCatalog(t.Context(), acctID, "prod-2", ProductRequest{CatalogID: "cat-1", Name: "P2+", Price: "60000"}); err != nil {
		t.Fatalf("UpdateProductCatalog: %v", err)
	}
	if err := iface.DeleteProductCatalog(t.Context(), acctID, "prod-2", "cat-1"); err != nil {
		t.Fatalf("DeleteProductCatalog: %v", err)
	}
	if _, err := iface.UploadProductPhoto(t.Context(), acctID, png32, "prod.png"); err != nil {
		t.Fatalf("UploadProductPhoto: %v", err)
	}

	// Verify SQLite cache population across domain tables (strict account_id scoping).
	for _, q := range []string{
		`SELECT COUNT(*) FROM zalo_labels WHERE account_id = ?`,
		`SELECT COUNT(*) FROM zalo_contacts WHERE account_id = ?`,
		`SELECT COUNT(*) FROM zalo_friend_requests WHERE account_id = ?`,
		`SELECT COUNT(*) FROM zalo_boards WHERE account_id = ?`,
		`SELECT COUNT(*) FROM zalo_quick_messages WHERE account_id = ?`,
		`SELECT COUNT(*) FROM zalo_bank_accounts WHERE account_id = ?`,
		`SELECT COUNT(*) FROM zalo_account_state WHERE account_id = ?`,
	} {
		var cnt int
		if err := db.SQL().QueryRowContext(t.Context(), q, acctID).Scan(&cnt); err != nil || cnt == 0 {
			t.Fatalf("expected non-zero cached rows for %s, got %d (err=%v)", q, cnt, err)
		}
	}

	// DisconnectAccount detaches WSTransport cleanly -> RequestOldMessages & SyncMessages fail with ErrAccountNotConnected.
	if err := iface.DisconnectAccount(t.Context(), acctID); err != nil {
		t.Fatalf("DisconnectAccount: %v", err)
	}
	if err := iface.RequestOldMessages(t.Context(), acctID, "friend-1", "user", "zm-100"); !errors.Is(err, ErrAccountNotConnected) {
		t.Fatalf("RequestOldMessages after disconnect = %v, want ErrAccountNotConnected", err)
	}
	if _, err := iface.SyncMessages(t.Context(), acctID, "cursor-0"); !errors.Is(err, ErrAccountNotConnected) {
		t.Fatalf("SyncMessages after disconnect = %v, want ErrAccountNotConnected", err)
	}
}

func TestManagerKickConnection3003NeverReconnects(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalo_3003.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var wsDialCount atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/getServerInfo":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"sp_mtn":"1","bkt":"2","setttings":{}}}`))
		case "/api/login/getLoginInfo":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
			out, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":                "uid-3003",
					"zpw_enk":            zpwEnk,
					"viewerkey":          "vk",
					"zpw_ws":             []string{wsURL},
					"zpw_service_map_v3": map[string][]string{"chat": {srv.URL}},
				},
			})
			_, _ = w.Write(out)
		case "/ws":
			wsDialCount.Add(1)
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			ckBody, _ := json.Marshal(map[string]any{"key": zpwEnk})
			_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
				Version: 1, Cmd: wire.CmdCipherKey, SubCmd: 1, Body: ckBody,
			}))
			time.Sleep(20 * time.Millisecond)
			_ = conn.Close(websocket.StatusCode(wire.CloseKickConn), "kicked")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetEndpoints(auth.Endpoints{ChatBaseURL: srv.URL, IDBaseURL: srv.URL, JRBaseURL: srv.URL, WPABaseURL: srv.URL})
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	acctID, err := mgr.ImportCookieSession(t.Context(), "Kick3003", `{"zpw_sek":"sek-3003"}`, "imei-3003", "UA-3003", "")
	if err != nil {
		t.Fatalf("ImportCookieSession: %v", err)
	}

	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-mgr.Events():
			if ev.AccountID == acctID && ev.Type == EventStatusChange && ev.NewStatus == StatusPausedDuplicateSession {
				goto paused
			}
		case <-deadline:
			t.Fatal("timed out waiting for StatusPausedDuplicateSession on 3003")
		}
	}
paused:
	time.Sleep(60 * time.Millisecond)
	if wsDialCount.Load() != 1 {
		t.Fatalf("expected 1 WS dial (no reconnect on 3003), got %d", wsDialCount.Load())
	}
	dto, err := mgr.GetAccount(t.Context(), acctID)
	if err != nil || dto.Status != StatusPausedDuplicateSession || dto.Enabled {
		t.Fatalf("unexpected account state after 3003: %+v (err=%v)", dto, err)
	}
}

func newZeroJitterLimiter() *antiban.Limiter {
	return antiban.NewLimiter(antiban.Config{
		Capacity:              1000,
		RefillPerSecond:       1000,
		MinJitter:             0,
		MaxJitter:             0,
		WriteMinJitter:        0,
		WriteMaxJitter:        0,
		BulkMinJitter:         0,
		BulkMaxJitter:         0,
		UploadMinJitter:       0,
		UploadMaxJitter:       0,
		MaxConcurrentUploads:  8,
		PerThreadCooldown:     0,
		DestructiveMinSpacing: 0,
		MaxWritesPerHour:      10000,
		MaxDestructivePerHour: 10000,
	})
}

func newZeroJitterAPIClient(httpClient *http.Client, limiter *antiban.Limiter, sess auth.PersistedSession, fallbackURL string) (*api.Client, error) {
	cli, err := api.NewClient(httpClient, limiter, sess)
	if err != nil {
		return nil, err
	}
	if fallbackURL != "" {
		cli.SetFallbackBaseURL(fallbackURL)
	}
	return cli, nil
}

func TestManagerHandlesChatDeleteControlPayloadsAcrossLiveOldAndSyncV2(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "delete-ctrl.sqlite"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	now := time.Now().Unix()
	const (
		accountID = "acct-del-1"
		selfUID   = "2058717719056980795"
		peerUID   = "7554929055311308145"
		delJSON   = `[{"type":1,"uidFrom":2058717719056980795,"uidTo":7554929055311308145,"clientDelMsgId":1797836404366,"globalDelMsgId":8622203184302}]`
	)
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, created_at, updated_at)
		VALUES (?, ?, 'Main', 'imei-1', 'ua', ?, ?)
	`, accountID, selfUID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, mode, updated_at)
		VALUES (?, ?, 'user', 'Peer', 'observe', ?)
	`, accountID, peerUID, now); err != nil {
		t.Fatalf("seed policy: %v", err)
	}

	// Seed two real messages; the newer one will be targeted by chat.delete.
	seedRaw := []byte(`{
		"data": {
			"msgs": [
				{"msgId": "8622203184001", "cliMsgId": "1797836404001", "uidFrom": "` + peerUID + `", "idTo": "` + selfUID + `", "msgType": "webchat", "content": "Tin giữ lại", "ts": 1700000001000},
				{"msgId": "8622203184302", "cliMsgId": "1797836404366", "uidFrom": "` + selfUID + `", "idTo": "` + peerUID + `", "msgType": "webchat", "content": "Tin sẽ bị xóa", "ts": 1700000002000}
			]
		}
	}`)
	seedContent, err := wire.UnmarshalWSContent(seedRaw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent seed: %v", err)
	}
	mgr.emitMessageBatches(ctx, accountID, selfUID, seedContent, true)

	// Drain initial historical events.
	for len(mgr.Events()) > 0 {
		<-mgr.Events()
	}

	// 1. Live WS chat.delete packet matching user's exact production payload.
	liveDelRaw := []byte(`{
		"data": {
			"msgs": [
				{"msgId": "8622203184999", "cliMsgId": "1797836404999", "uidFrom": "0", "idTo": "` + peerUID + `", "msgType": "chat.delete", "content": ` + delJSON + `, "ts": 1700000003000}
			]
		}
	}`)
	delContent, err := wire.UnmarshalWSContent(liveDelRaw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent liveDel: %v", err)
	}
	if delContent.HasMessages() || !delContent.HasDeletes() {
		t.Fatalf("expected chat.delete extracted out of Msgs, got msgs=%d deletes=%d", len(delContent.Msgs), len(delContent.Deletes))
	}
	rt := &accountRuntime{accountID: accountID, zaloUID: selfUID}
	mgr.handleWSEvent(ctx, rt, ws.Event{Kind: ws.EventKindDelete, Content: delContent})

	// Expect EventDelete emitted with target IDs.
	select {
	case ev := <-mgr.Events():
		if ev.Type != EventDelete || ev.ZaloMsgID != "8622203184302" || ev.CliMsgID != "1797836404366" || ev.ThreadID != peerUID {
			t.Fatalf("unexpected EventDelete: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("expected EventDelete on mgr.Events()")
	}

	// Verify target message marked is_deleted_local=1, control packet NOT persisted, FTS cleaned, preview refreshed.
	var visibleCount, deletedFlag, ctrlCount int
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id = ? AND is_deleted_local = 0`, accountID).Scan(&visibleCount)
	_ = db.SQL().QueryRowContext(ctx, `SELECT is_deleted_local FROM messages WHERE account_id = ? AND zalo_msg_id = '8622203184302'`, accountID).Scan(&deletedFlag)
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id = ? AND content_text LIKE '%clientDelMsgId%'`, accountID).Scan(&ctrlCount)
	if visibleCount != 1 || deletedFlag != 1 || ctrlCount != 0 {
		t.Fatalf("DB state mismatch after live delete: visible=%d deletedFlag=%d ctrlCount=%d", visibleCount, deletedFlag, ctrlCount)
	}
	var preview string
	_ = db.SQL().QueryRowContext(ctx, `SELECT last_msg_preview FROM zalo_conversations WHERE account_id = ? AND thread_id = ?`, accountID, peerUID).Scan(&preview)
	if preview != "Tin giữ lại" {
		t.Fatalf("refreshed conversation preview = %q, want %q", preview, "Tin giữ lại")
	}

	// 2. Sync v2 chunk containing a raw chat.delete string must NOT be inserted into messages or overwrite preview.
	mgr.emitSyncMessages(ctx, accountID, selfUID, syncv2.SyncChunk{
		Messages: []syncv2.DecodedMessage{
			{
				ThreadID:   peerUID,
				ThreadType: "user",
				MsgID:      "8622203185000",
				CliMsgID:   "1797836405000",
				SenderUID:  selfUID,
				Content:    delJSON,
				Timestamp:  1700000004000,
			},
		},
	})
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id = ? AND content_text LIKE '%clientDelMsgId%'`, accountID).Scan(&ctrlCount)
	_ = db.SQL().QueryRowContext(ctx, `SELECT last_msg_preview FROM zalo_conversations WHERE account_id = ? AND thread_id = ?`, accountID, peerUID).Scan(&preview)
	if ctrlCount != 0 || preview != "Tin giữ lại" {
		t.Fatalf("SyncV2 leaked chat.delete control message: ctrlCount=%d preview=%q", ctrlCount, preview)
	}
}

func TestHydrateUnnamedThreadsResolvesUsersGroupsAndCachesUnreachable(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "hydrate.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	const (
		accountID = "acct-hydrate"
		uFromInfo = "1398368372169502401"
		uFromMini = "1398368372169502402"
		gMisclass = "1398368372169502403"
		uDead     = "1398368372169502404"
	)
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'Work', 'imei-h', 'UA', 'connected', ?, ?)
	`, accountID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	for _, tid := range []string{uFromInfo, uFromMini, gMisclass, uDead} {
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO thread_policies (account_id, thread_id, thread_type, display_name, mode, updated_at)
			VALUES (?, ?, 'user', ?, 'ignore', ?)
		`, accountID, tid, tid, now); err != nil {
			t.Fatalf("seed policy %s: %v", tid, err)
		}
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, updated_at)
			VALUES (?, ?, 'user', '', ?)
		`, accountID, tid, now); err != nil {
			t.Fatalf("seed conv %s: %v", tid, err)
		}
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var apiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		respond := func(data any) {
			raw, _ := json.Marshal(data)
			enc, _ := crypto.EncryptSessionPayload(zpwEnk, raw)
			env, _ := json.Marshal(map[string]any{"error_code": 0, "error_message": "", "data": enc})
			_, _ = w.Write(env)
		}
		switch r.URL.Path {
		case "/api/social/friend/getprofiles/v2":
			respond(map[string]any{
				"changed_profiles": map[string]any{
					uFromInfo + "_0": map[string]any{
						"userId":      uFromInfo,
						"displayName": "Nguyễn Văn A",
						"zaloName":    "Nguyễn Văn A",
						"avatar":      "https://cdn.example/a.jpg",
					},
				},
			})
		case "/api/social/friend/getminiprofiles":
			respond(map[string]any{
				"profiles": map[string]any{
					uFromMini: map[string]any{
						"userId": uFromMini,
						"dName":  "Trần Thị B",
						"avt":    "https://cdn.example/b.jpg",
					},
				},
			})
		case "/api/group/getmg-v2":
			respond(map[string]any{
				"gridInfoMap": map[string]any{
					gMisclass: map[string]any{
						"groupId": gMisclass,
						"name":    "Nhóm Thiết Kế",
						"fullAvt": "https://cdn.example/g.jpg",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	lim := antiban.NewLimiter(antiban.Config{
		Capacity:         100,
		RefillPerSecond:  100,
		FailureThreshold: 5,
		OpenCooldown:     time.Minute,
	})
	cli, err := api.NewClient(srv.Client(), lim, auth.PersistedSession{
		UID:      "self-1",
		IMEI:     "imei-h",
		ZpwEnk:   zpwEnk,
		Language: "vi",
		ServiceMapV3: map[string][]string{
			"profile": {srv.URL},
			"group":   {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	mgr.mu.Lock()
	mgr.runtimes[accountID] = &accountRuntime{
		accountID: accountID,
		zaloUID:   "self-1",
		status:    StatusConnected,
		apiClient: cli,
	}
	mgr.mu.Unlock()

	if n := mgr.HydrateUnnamedThreads(ctx, accountID, 50); n < 3 {
		t.Fatalf("HydrateUnnamedThreads = %d, want >= 3", n)
	}
	if apiCalls.Load() != 3 {
		t.Fatalf("expected 3 API calls (getprofiles/v2, getminiprofiles, getmg-v2), got %d", apiCalls.Load())
	}

	checkPolicy := func(tid, wantType, wantName, wantAvatar string) {
		t.Helper()
		var gotType, gotName, gotAvatar string
		if err := db.SQL().QueryRowContext(ctx, `
			SELECT thread_type, display_name, avatar_url FROM thread_policies WHERE account_id = ? AND thread_id = ?
		`, accountID, tid).Scan(&gotType, &gotName, &gotAvatar); err != nil {
			t.Fatalf("query policy %s: %v", tid, err)
		}
		if gotType != wantType || gotName != wantName || gotAvatar != wantAvatar {
			t.Fatalf("policy[%s] = (%q, %q, %q), want (%q, %q, %q)", tid, gotType, gotName, gotAvatar, wantType, wantName, wantAvatar)
		}
	}
	checkPolicy(uFromInfo, "user", "Nguyễn Văn A", "https://cdn.example/a.jpg")
	checkPolicy(uFromMini, "user", "Trần Thị B", "https://cdn.example/b.jpg")
	checkPolicy(gMisclass, "group", "Nhóm Thiết Kế", "https://cdn.example/g.jpg")

	// Second call must hit negative cache for uDead and make 0 additional HTTP calls.
	beforeSecond := apiCalls.Load()
	if n := mgr.HydrateUnnamedThreads(ctx, accountID, 50); n != 0 {
		t.Fatalf("second HydrateUnnamedThreads = %d, want 0", n)
	}
	if apiCalls.Load() != beforeSecond {
		t.Fatalf("expected 0 API calls on cached dead ID, got %d extra", apiCalls.Load()-beforeSecond)
	}
}

func TestDeleteAccountPurgesFTSAndVectorVirtualTables(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := storage.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("storage.NewVault: %v", err)
	}
	mgr, err := NewManager(db, vault, nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO admin_accounts (id, username, password_hash, display_name, preferred_locale, created_at, updated_at)
		VALUES (1, 'admin', 'hash', 'Admin', 'en', ?, ?)
	`, now, now); err != nil {
		t.Fatalf("seed admin: %v", err)
	}

	acctDel := "acct-del-1"
	acctKeep := "acct-keep-1"
	for _, aid := range []string{acctDel, acctKeep} {
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
			VALUES (?, 'Acct', 'imei', 'ua', ?, ?)
		`, aid, now, now); err != nil {
			t.Fatalf("seed account %s: %v", aid, err)
		}
		msgID := "msg-" + aid
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, content_text, sent_at, created_at)
			VALUES (?, ?, 't1', ?, 'u1', ?, ?, ?)
		`, msgID, aid, "zm-"+aid, "unique token "+aid, now*1000, now); err != nil {
			t.Fatalf("seed msg %s: %v", aid, err)
		}
		if err := storage.InsertMessageFTS(ctx, db.SQL(), msgID, aid, "t1", "unique token "+aid, ""); err != nil {
			t.Fatalf("InsertMessageFTS %s: %v", aid, err)
		}
		mvRes, err := db.SQL().ExecContext(ctx, `INSERT INTO message_vector_index (msg_id, account_id, thread_id) VALUES (?, ?, 't1')`, msgID, aid)
		if err != nil {
			t.Fatalf("seed message_vector_index %s: %v", aid, err)
		}
		mvRowID, _ := mvRes.LastInsertId()
		if _, err := db.SQL().ExecContext(ctx, `INSERT INTO message_vectors (rowid, vector) VALUES (?, vec1_from_json('[1,0,0,0]'))`, mvRowID); err != nil {
			t.Fatalf("seed message_vectors %s: %v", aid, err)
		}

		docID := "doc-" + aid
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO kb_documents (id, account_id, title, source_type, content_text, created_by_admin_id, created_at, updated_at)
			VALUES (?, ?, 'KB', 'note', 'body', 1, ?, ?)
		`, docID, aid, now, now); err != nil {
			t.Fatalf("seed kb_documents %s: %v", aid, err)
		}
		kbRes, err := db.SQL().ExecContext(ctx, `INSERT INTO kb_vector_index (chunk_id, doc_id, account_id, chunk_text) VALUES (?, ?, ?, 'chunk')`, "chk-"+aid, docID, aid)
		if err != nil {
			t.Fatalf("seed kb_vector_index %s: %v", aid, err)
		}
		kbRowID, _ := kbRes.LastInsertId()
		if _, err := db.SQL().ExecContext(ctx, `INSERT INTO kb_vectors (rowid, vector) VALUES (?, vec1_from_json('[0,1,0,0]'))`, kbRowID); err != nil {
			t.Fatalf("seed kb_vectors %s: %v", aid, err)
		}
	}

	if err := mgr.DeleteAccount(ctx, acctDel); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}

	var ftsDel, ftsKeep, mvTotal, kbTotal int
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM message_fts WHERE account_id = ?`, acctDel).Scan(&ftsDel)
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM message_fts WHERE account_id = ?`, acctKeep).Scan(&ftsKeep)
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM message_vectors`).Scan(&mvTotal)
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM kb_vectors`).Scan(&kbTotal)
	if ftsDel != 0 || ftsKeep != 1 || mvTotal != 1 || kbTotal != 1 {
		t.Fatalf("virtual table cleanup mismatch: ftsDel=%d ftsKeep=%d mvTotal=%d kbTotal=%d", ftsDel, ftsKeep, mvTotal, kbTotal)
	}
}

func TestManagerFriendRequestWSAndDeduplication(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := storage.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	mgr, err := NewManager(db, vault, nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	const (
		acctID  = "acct-fr-1"
		selfUID = "uid-self"
	)
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, ?, 'Personal', 'imei-fr', 'UA', 'connected', ?, ?)
	`, acctID, selfUID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_contacts (account_id, user_id, display_name, zalo_name, is_friend, updated_at)
		VALUES (?, 'stranger-9', 'Minh Stranger', 'Minh', 0, ?)
	`, acctID, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}

	// 1. WS fr req_v2 stores 'received' for stranger-9 (not selfUID) with message/source and emits IncomingEvent.
	contentReq, err := wire.UnmarshalWSContent([]byte(`{
		"controls": [{
			"content": {
				"act_type": "fr",
				"act": "req_v2",
				"data": "{\"toUid\":\"uid-self\",\"fromUid\":\"stranger-9\",\"src\":30,\"message\":\"Xin chao\"}",
				"ts": 1700001000
			}
		}]
	}`))
	if err != nil || len(contentReq.Controls) != 1 {
		t.Fatalf("UnmarshalWSContent req_v2: (%d, %v)", len(contentReq.Controls), err)
	}
	mgr.handleFriendWSEvent(ctx, acctID, selfUID, ws.Event{
		Kind:    ws.EventKindFriendEvent,
		Control: &contentReq.Controls[0],
	})

	evReq := <-mgr.Events()
	if evReq.Type != EventFriendEvent || evReq.SubType != wire.FriendSubTypeRequest ||
		evReq.ThreadID != "stranger-9" || evReq.TargetUID != "stranger-9" || evReq.ActorUID != "stranger-9" ||
		evReq.Text != "Xin chao" || evReq.SenderName != "Minh Stranger" {
		t.Fatalf("unexpected req_v2 IncomingEvent: %+v", evReq)
	}

	var dir, msg string
	var src, isSeen int
	if err := db.SQL().QueryRowContext(ctx, `
		SELECT direction, message, source, is_seen
		FROM zalo_friend_requests
		WHERE account_id = ? AND user_id = 'stranger-9'
	`, acctID).Scan(&dir, &msg, &src, &isSeen); err != nil {
		t.Fatalf("query received row: %v", err)
	}
	if dir != "received" || msg != "Xin chao" || src != 30 || isSeen != 0 {
		t.Fatalf("unexpected received row: dir=%q msg=%q src=%d isSeen=%d", dir, msg, src, isSeen)
	}

	var selfRowCount int
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM zalo_friend_requests WHERE account_id = ? AND user_id = ?`, acctID, selfUID).Scan(&selfRowCount)
	if selfRowCount != 0 {
		t.Fatalf("selfUID must not be inserted into zalo_friend_requests, got %d rows", selfRowCount)
	}

	// 2. WS fr seen_fr_req updates is_seen = 1.
	contentSeen, err := wire.UnmarshalWSContent([]byte(`{
		"controls": [{
			"content": {"act_type": "fr", "act": "seen_fr_req", "data": ["stranger-9"], "ts": 1700001001}
		}]
	}`))
	if err != nil || len(contentSeen.Controls) != 1 {
		t.Fatalf("UnmarshalWSContent seen_fr_req: %v", err)
	}
	mgr.handleFriendWSEvent(ctx, acctID, selfUID, ws.Event{
		Kind:    ws.EventKindFriendEvent,
		Control: &contentSeen.Controls[0],
	})
	<-mgr.Events()
	_ = db.SQL().QueryRowContext(ctx, `SELECT is_seen FROM zalo_friend_requests WHERE account_id = ? AND user_id = 'stranger-9'`, acctID).Scan(&isSeen)
	if isSeen != 1 {
		t.Fatalf("expected is_seen = 1 after seen_fr_req, got %d", isSeen)
	}

	// 3. WS fr undo_req removes row and emits ThreadID/TargetUID = stranger-9.
	contentUndo, err := wire.UnmarshalWSContent([]byte(`{
		"controls": [{
			"content": {"act_type": "fr", "act": "undo_req", "data": {"fromUid": "stranger-9", "toUid": "uid-self"}, "ts": 1700001002}
		}]
	}`))
	if err != nil || len(contentUndo.Controls) != 1 {
		t.Fatalf("UnmarshalWSContent undo_req: %v", err)
	}
	mgr.handleFriendWSEvent(ctx, acctID, selfUID, ws.Event{
		Kind:    ws.EventKindFriendEvent,
		Control: &contentUndo.Controls[0],
	})
	evUndo := <-mgr.Events()
	if evUndo.SubType != wire.FriendSubTypeUndoRequest || evUndo.ThreadID != "stranger-9" || evUndo.TargetUID != "stranger-9" {
		t.Fatalf("unexpected undo_req IncomingEvent: %+v", evUndo)
	}
	var remCount int
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM zalo_friend_requests WHERE account_id = ? AND user_id = 'stranger-9'`, acctID).Scan(&remCount)
	if remCount != 0 {
		t.Fatalf("expected row deleted after undo_req, got %d", remCount)
	}

	// 4. Re-insert via req_v2 then WS fr reject removes row and emits ThreadID/TargetUID = stranger-9.
	mgr.handleFriendWSEvent(ctx, acctID, selfUID, ws.Event{
		Kind:    ws.EventKindFriendEvent,
		Control: &contentReq.Controls[0],
	})
	<-mgr.Events()
	contentReject, err := wire.UnmarshalWSContent([]byte(`{
		"controls": [{
			"content": {"act_type": "fr", "act": "reject", "data": {"fromUid": "stranger-9", "toUid": "uid-self"}, "ts": 1700001003}
		}]
	}`))
	if err != nil || len(contentReject.Controls) != 1 {
		t.Fatalf("UnmarshalWSContent reject: %v", err)
	}
	mgr.handleFriendWSEvent(ctx, acctID, selfUID, ws.Event{
		Kind:    ws.EventKindFriendEvent,
		Control: &contentReject.Controls[0],
	})
	evReject := <-mgr.Events()
	if evReject.SubType != wire.FriendSubTypeRejectRequest || evReject.ThreadID != "stranger-9" || evReject.TargetUID != "stranger-9" {
		t.Fatalf("unexpected reject IncomingEvent: %+v", evReject)
	}
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM zalo_friend_requests WHERE account_id = ? AND user_id = 'stranger-9'`, acctID).Scan(&remCount)
	if remCount != 0 {
		t.Fatalf("expected row deleted after reject, got %d", remCount)
	}

	// 5. GetSentFriendRequest & GetFriendRecommendations deduplicate duplicate user_ids cleanly,
	//    and AcceptFriendRequest clears both 'received' and 'recommendation' rows and marks is_friend=1.
	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond := func(data any) {
			raw, _ := json.Marshal(data)
			enc, _ := crypto.EncryptSessionPayload(zpwEnk, raw)
			env, _ := json.Marshal(map[string]any{"error_code": 0, "error_message": "", "data": enc})
			_, _ = w.Write(env)
		}
		switch r.URL.Path {
		case "/api/friend/requested/list":
			respond(map[string]any{
				"list": []map[string]any{
					{"userId": "sent-1", "displayName": "Sent First", "fReqInfo": map[string]any{"message": "M1", "src": 30, "time": 100}},
					{"userId": "sent-1", "displayName": "Sent Updated", "fReqInfo": map[string]any{"message": "M2", "src": 30, "time": 200}},
				},
			})
		case "/api/friend/recommendsv2/list":
			respond(map[string]any{
				"recommItems": []map[string]any{
					{"recommItemType": 1, "dataInfo": map[string]any{"userId": "in-1", "displayName": "In 1", "recommType": 2, "recommInfo": map[string]any{"message": "Hi 1"}}},
					{"recommItemType": 1, "dataInfo": map[string]any{"userId": "in-1", "displayName": "In 1 Dup", "recommType": 2, "recommInfo": map[string]any{"message": "Hi 2"}}},
					{"recommItemType": 1, "dataInfo": map[string]any{"userId": "in-1", "displayName": "Rec 1", "recommType": 1}},
				},
			})
		case "/api/friend/accept":
			respond(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	lim := antiban.NewLimiter(antiban.Config{
		Capacity:         100,
		RefillPerSecond:  100,
		FailureThreshold: 5,
		OpenCooldown:     time.Minute,
		MaxWritesPerHour: 100,
	})
	cli, err := api.NewClient(srv.Client(), lim, auth.PersistedSession{
		UID:      selfUID,
		IMEI:     "imei-fr",
		ZpwEnk:   zpwEnk,
		Language: "vi",
		ServiceMapV3: map[string][]string{
			"friend": {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	mgr.mu.Lock()
	mgr.runtimes[acctID] = &accountRuntime{
		accountID: acctID,
		zaloUID:   selfUID,
		status:    StatusConnected,
		apiClient: cli,
	}
	mgr.mu.Unlock()

	sentReqs, err := mgr.GetSentFriendRequest(ctx, acctID)
	if err != nil || len(sentReqs) != 1 || sentReqs[0].DisplayName != "Sent Updated" {
		t.Fatalf("GetSentFriendRequest = (%+v, %v), want 1 deduplicated item", sentReqs, err)
	}
	recReqs, err := mgr.GetFriendRecommendations(ctx, acctID)
	if err != nil || len(recReqs) != 2 {
		t.Fatalf("GetFriendRecommendations = (%+v, %v), want 2 items (1 received + 1 recommendation)", recReqs, err)
	}

	if err := mgr.AcceptFriendRequest(ctx, acctID, "in-1"); err != nil {
		t.Fatalf("AcceptFriendRequest: %v", err)
	}
	var inLeft, isFriend int
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM zalo_friend_requests WHERE account_id = ? AND user_id = 'in-1'`, acctID).Scan(&inLeft)
	_ = db.SQL().QueryRowContext(ctx, `SELECT is_friend FROM zalo_contacts WHERE account_id = ? AND user_id = 'in-1'`, acctID).Scan(&isFriend)
	if inLeft != 0 || isFriend != 1 {
		t.Fatalf("AcceptFriendRequest DB state mismatch: inLeft=%d isFriend=%d", inLeft, isFriend)
	}

	// 6. WS fr add/remove with {fromUid: peer, toUid: selfUID} must target peer and never mutate selfUID.
	contentAdd, err := wire.UnmarshalWSContent([]byte(`{
		"controls": [{
			"content": {"act_type": "fr", "act": "add", "data": {"fromUid": "peer-42", "toUid": "uid-self"}, "ts": 1700001004}
		}]
	}`))
	if err != nil || len(contentAdd.Controls) != 1 {
		t.Fatalf("UnmarshalWSContent add: (%d, %v)", len(contentAdd.Controls), err)
	}
	mgr.handleFriendWSEvent(ctx, acctID, selfUID, ws.Event{
		Kind:    ws.EventKindFriendEvent,
		Control: &contentAdd.Controls[0],
	})
	evAdd := <-mgr.Events()
	if evAdd.SubType != wire.FriendSubTypeAdd || evAdd.ThreadID != "peer-42" || evAdd.TargetUID != "peer-42" {
		t.Fatalf("unexpected add IncomingEvent: %+v", evAdd)
	}
	var peerFriend, selfContactCount int
	_ = db.SQL().QueryRowContext(ctx, `SELECT is_friend FROM zalo_contacts WHERE account_id = ? AND user_id = 'peer-42'`, acctID).Scan(&peerFriend)
	_ = db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM zalo_contacts WHERE account_id = ? AND user_id = ?`, acctID, selfUID).Scan(&selfContactCount)
	if peerFriend != 1 || selfContactCount != 0 {
		t.Fatalf("WS add DB state mismatch: peerFriend=%d selfContactCount=%d", peerFriend, selfContactCount)
	}

	contentRemove, err := wire.UnmarshalWSContent([]byte(`{
		"controls": [{
			"content": {"act_type": "fr", "act": "remove", "data": {"fromUid": "peer-42", "toUid": "uid-self"}, "ts": 1700001005}
		}]
	}`))
	if err != nil || len(contentRemove.Controls) != 1 {
		t.Fatalf("UnmarshalWSContent remove: (%d, %v)", len(contentRemove.Controls), err)
	}
	mgr.handleFriendWSEvent(ctx, acctID, selfUID, ws.Event{
		Kind:    ws.EventKindFriendEvent,
		Control: &contentRemove.Controls[0],
	})
	evRemove := <-mgr.Events()
	if evRemove.SubType != wire.FriendSubTypeRemove || evRemove.ThreadID != "peer-42" || evRemove.TargetUID != "peer-42" {
		t.Fatalf("unexpected remove IncomingEvent: %+v", evRemove)
	}
	_ = db.SQL().QueryRowContext(ctx, `SELECT is_friend FROM zalo_contacts WHERE account_id = ? AND user_id = 'peer-42'`, acctID).Scan(&peerFriend)
	if peerFriend != 0 {
		t.Fatalf("expected peer-42 is_friend=0 after remove, got %d", peerFriend)
	}
}

func TestManagerAutoRecoverKick3003AndCircuitBreaker(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalo_3003_recover.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var wsDialCount atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/getServerInfo":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"sp_mtn":"1","bkt":"2","setttings":{}}}`))
		case "/api/login/getLoginInfo":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
			out, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":                "uid-3003-rec",
					"zpw_enk":            zpwEnk,
					"viewerkey":          "vk",
					"zpw_ws":             []string{wsURL},
					"zpw_service_map_v3": map[string][]string{"chat": {srv.URL}},
				},
			})
			_, _ = w.Write(out)
		case "/ws":
			wsDialCount.Add(1)
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			ckBody, _ := json.Marshal(map[string]any{"key": zpwEnk})
			_ = conn.Write(r.Context(), websocket.MessageBinary, wire.EncodeWSFrame(wire.WSFrame{
				Version: 1, Cmd: wire.CmdCipherKey, SubCmd: 1, Body: ckBody,
			}))
			time.Sleep(15 * time.Millisecond)
			_ = conn.Close(websocket.StatusCode(wire.CloseKickConn), "kicked")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetEndpoints(auth.Endpoints{ChatBaseURL: srv.URL, IDBaseURL: srv.URL, JRBaseURL: srv.URL, WPABaseURL: srv.URL})
	mgr.SetKickRecoveryTiming(40*time.Millisecond, 0)
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	acctID, err := mgr.ImportCookieSession(t.Context(), "KickRecover", `{"zpw_sek":"sek-rec"}`, "imei-rec", "UA-rec", "")
	if err != nil {
		t.Fatalf("ImportCookieSession: %v", err)
	}
	dto, err := mgr.SetAccountAutoRecoverKick(t.Context(), acctID, true)
	if err != nil || !dto.AutoRecoverKick {
		t.Fatalf("SetAccountAutoRecoverKick = (%+v, %v)", dto, err)
	}

	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-mgr.Events():
			if ev.AccountID == acctID && ev.Type == EventStatusChange && ev.NewStatus == StatusPausedDuplicateSession && ev.Reason == "kick_circuit_breaker" {
				goto breakerTripped
			}
		case <-deadline:
			t.Fatalf("timed out waiting for kick_circuit_breaker; dials=%d", wsDialCount.Load())
		}
	}
breakerTripped:
	if wsDialCount.Load() < 2 {
		t.Fatalf("expected at least 2 WS dials before circuit breaker tripped, got %d", wsDialCount.Load())
	}
	finalDTO, err := mgr.GetAccount(t.Context(), acctID)
	if err != nil || finalDTO.Status != StatusPausedDuplicateSession || finalDTO.Enabled || finalDTO.LastError != "kick_circuit_breaker" {
		t.Fatalf("unexpected account state after breaker: %+v (err=%v)", finalDTO, err)
	}
}

func TestManagerProactiveRenewalCookieSyncAndSessionExpired(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalo_renew.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	zpwEnk1 := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	zpwEnk2 := base64.StdEncoding.EncodeToString([]byte("fedcba9876543210fedcba9876543210"))
	var renewMode atomic.Int32
	var bootstrapExpired atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/getServerInfo":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"sp_mtn":"1","bkt":"2","setttings":{}}}`))
		case "/api/login/getLoginInfo":
			if bootstrapExpired.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name:     "zpw_sek",
				Value:    "cookie-v1",
				Path:     "/",
				Secure:   true,
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
			out, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":       "uid-rnw",
					"zpw_enk":   zpwEnk1,
					"zpw_kt":    "kt-1",
					"viewerkey": "vk",
					"settings":  map[string]any{"authen": map[string]any{"end_ts": time.Now().Add(24 * time.Hour).Unix()}},
					"zpw_ws":    []string{"ws://127.0.0.1:1/ws"},
				},
			})
			_, _ = w.Write(out)
		case "/api/exta/rnw":
			switch renewMode.Load() {
			case 0: // 266 skip
				out, _ := json.Marshal(map[string]any{"error_code": 266, "error_message": "skip"})
				_, _ = w.Write(out)
			case 1: // success
				plain, _ := json.Marshal(map[string]any{
					"zpw_enk": zpwEnk2,
					"zpw_kt":  "kt-2",
					"end_ts":  time.Now().Add(72 * time.Hour).Unix(),
				})
				enc, _ := crypto.EncryptSessionPayload(zpwEnk1, plain)
				out, _ := json.Marshal(map[string]any{"error_code": 0, "data": enc})
				_, _ = w.Write(out)
			case 2: // 401 expired
				w.WriteHeader(http.StatusUnauthorized)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetEndpoints(auth.Endpoints{ChatBaseURL: srv.URL, IDBaseURL: srv.URL, JRBaseURL: srv.URL, WPABaseURL: srv.URL})

	ctx := t.Context()
	now := time.Now().Unix()
	acctID := "acct-rnw"
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'uid-rnw', 'Rnw', 'imei-r', 'UA-r', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	rt, err := newAccountRuntime(acctID, "uid-rnw", "Rnw", "blue", "imei-r", "UA-r", "", StatusConnected, "", true)
	if err != nil {
		t.Fatalf("newAccountRuntime: %v", err)
	}
	sess := auth.PersistedSession{
		UID:       "uid-rnw",
		IMEI:      "imei-r",
		UserAgent: "UA-r",
		ZpwEnk:    zpwEnk1,
		ZpwKT:     "kt-1",
		AuthEndTS: time.Now().Add(20 * time.Hour).Unix(),
		ZpwWS:     []string{"ws://127.0.0.1:1/ws"},
		ServiceMapV3: map[string][]string{
			"aext": {srv.URL},
			"chat": {srv.URL},
		},
	}
	rt.session = &sess
	rt.apiClient, _ = api.NewClient(rt.httpClient, rt.limiter, sess)
	mgr.mu.Lock()
	mgr.runtimes[acctID] = rt
	mgr.mu.Unlock()

	// 1. Code 266 keeps live session untouched.
	if err := mgr.checkAndRenewSession(ctx, rt, time.Now()); err != nil {
		t.Fatalf("code 266 checkAndRenewSession: %v", err)
	}
	if rt.session.ZpwKT != "kt-1" {
		t.Fatalf("expected kt-1 preserved on 266, got %q", rt.session.ZpwKT)
	}

	// 2. Success after cooldown rotates ZpwEnk, ZpwKT, AuthEndTS.
	rt.mu.Lock()
	rt.lastRenewAt = time.Now().Add(-2 * time.Hour)
	rt.mu.Unlock()
	renewMode.Store(1)
	if err := mgr.checkAndRenewSession(ctx, rt, time.Now()); err != nil {
		t.Fatalf("success checkAndRenewSession: %v", err)
	}
	if rt.session.ZpwEnk != zpwEnk2 || rt.session.ZpwKT != "kt-2" {
		t.Fatalf("expected rotated credentials, got %+v", rt.session)
	}

	// 3. ReconnectAccount returns ErrSessionExpired & marks StatusSessionExpired when bootstrap returns 401.
	bootstrapExpired.Store(true)
	if err := mgr.ReconnectAccount(ctx, acctID); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired from ReconnectAccount, got %v", err)
	}
	dto, err := mgr.GetAccount(ctx, acctID)
	if err != nil || dto.Status != StatusSessionExpired || dto.Enabled {
		t.Fatalf("expected session_expired and enabled=false, got %+v (err=%v)", dto, err)
	}
}

type spyMediaArchiveSink struct {
	mu       sync.Mutex
	enqueued []MediaArchiveRequest
}

func (s *spyMediaArchiveSink) EnqueueMessageMedia(req MediaArchiveRequest) {
	s.mu.Lock()
	s.enqueued = append(s.enqueued, req)
	s.mu.Unlock()
}
func (s *spyMediaArchiveSink) EmergencyRescue(context.Context, string, []string) {}
func (s *spyMediaArchiveSink) DeleteAccountBlobs(context.Context, string) error  { return nil }

func TestManagerOfflineCatchUpEchoDedupSyncTypeAndGroupEvent(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalo_m2_misc.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			writeEncryptedResp(w, zpwEnk, map[string]any{
				"msgs": []map[string]any{{
					"msgId":   "catch-1",
					"uidFrom": "peer-9",
					"idTo":    "self-1",
					"dName":   "Lan",
					"msgType": "webchat",
					"content": "Missed while offline",
					"ts":      1700000005000,
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	spySink := &spyMediaArchiveSink{}
	mgr.SetMediaArchiveSink(spySink)

	ctx := t.Context()
	now := time.Now().Unix()
	acctID := "acct-misc"
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, ws_last_alive_ms, created_at, updated_at)
		VALUES (?, 'self-1', 'Misc', 'imei-m', 'UA-m', 'connected', 1, 1700000001000, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_contacts (account_id, user_id, display_name, updated_at)
		VALUES (?, 'actor-1', 'Minh', ?), (?, 'target-2', 'Hoa', ?)
	`, acctID, now, acctID, now); err != nil {
		t.Fatalf("insert contacts: %v", err)
	}

	rt, err := newAccountRuntime(acctID, "self-1", "Misc", "blue", "imei-m", "UA-m", "", StatusConnected, "", true)
	if err != nil {
		t.Fatalf("newAccountRuntime: %v", err)
	}
	rt.wsLastAliveMs.Store(1700000001000)
	sess := auth.PersistedSession{
		UID: "self-1", IMEI: "imei-m", ZpwEnk: zpwEnk,
		ServiceMapV3: map[string][]string{"conversation": {srv.URL}, "chat": {srv.URL}},
	}
	rt.apiClient, _ = api.NewClient(rt.httpClient, newZeroJitterLimiter(), sess)
	mgr.mu.Lock()
	mgr.runtimes[acctID] = rt
	mgr.mu.Unlock()

	// 1. Offline catch-up persists missed message.
	mgr.runOfflineCatchUp(ctx, rt, 1700000001000)
	var caughtText string
	if err := db.SQL().QueryRowContext(ctx, `SELECT content_text FROM messages WHERE account_id = ? AND zalo_msg_id = 'catch-1'`, acctID).Scan(&caughtText); err != nil || caughtText != "Missed while offline" {
		t.Fatalf("expected catch-up message persisted, got (%q, %v)", caughtText, err)
	}

	// 2. Own-send echo dedup skips EnqueueMessageMedia for matching (account_id, zalo_msg_id).
	mgr.recordOwnSendEcho(acctID, "echo-msg-1")
	mgr.persistAndDispatchIncomingEvent(ctx, IncomingEvent{
		AccountID: acctID, Type: EventMessage, ThreadID: "peer-9", ThreadType: "user",
		ZaloMsgID: "echo-msg-1", SenderUID: "self-1", IsSelf: true, MsgType: "chat.photo",
		Attachments: []AttachmentMeta{{Type: "image", URL: "https://photo.zadn.vn/1.jpg"}},
		TimestampMs: now * 1000,
	}, "[Photo]", false)
	spySink.mu.Lock()
	enqCount := len(spySink.enqueued)
	spySink.mu.Unlock()
	if enqCount != 0 {
		t.Fatalf("expected own-send echo dedup to skip EnqueueMessageMedia, got %d", enqCount)
	}

	// 3. emitSyncMessages resolves Sync v2 numeric msgType via SyncMessageTypeToWire.
	mgr.emitSyncMessages(ctx, acctID, "self-1", syncv2.SyncChunk{
		Messages: []syncv2.DecodedMessage{{
			ThreadID:   "peer-9",
			ThreadType: "user",
			MsgID:      "sync-photo-1",
			SenderUID:  "peer-9",
			MsgType:    1, // chat.photo
			Content:    `{"href":"https://photo-stal-11.zdn.vn/gr/sync.jpg","thumb":"https://photo-stal-11.zdn.vn/gr/sync.jpg"}`,
			Timestamp:  now * 1000,
		}},
	})
	var syncMT string
	if err := db.SQL().QueryRowContext(ctx, `SELECT msg_type FROM messages WHERE account_id = ? AND zalo_msg_id = 'sync-photo-1'`, acctID).Scan(&syncMT); err != nil || syncMT != "chat.photo" {
		t.Fatalf("expected msg_type='chat.photo' from Sync v2 msgType=1, got (%q, %v)", syncMT, err)
	}

	// 4. handleGroupWSEvent persists synthetic group_event message with resolved actor & target names.
	ctrlContent, err := wire.UnmarshalWSContent([]byte(`{
		"controls": [{
			"content": {
				"act_type": "group",
				"act": "join",
				"data": {
					"groupId": "grp-ev-1",
					"actorUid": "actor-1",
					"updateMembers": [{"id": "target-2", "dName": ""}],
					"ts": 1700000010000
				}
			}
		}]
	}`))
	if err != nil || len(ctrlContent.Controls) != 1 {
		t.Fatalf("UnmarshalWSContent group join: (%d, %v)", len(ctrlContent.Controls), err)
	}
	mgr.handleGroupWSEvent(ctx, acctID, ws.Event{Kind: ws.EventKindGroupEvent, Control: &ctrlContent.Controls[0]})
	var geAtts string
	if err := db.SQL().QueryRowContext(ctx, `SELECT attachments_json FROM messages WHERE account_id = ? AND thread_id = 'grp-ev-1' AND msg_type = 'group_event'`, acctID).Scan(&geAtts); err != nil {
		t.Fatalf("expected persisted group_event row: %v", err)
	}
	if !strings.Contains(geAtts, `"actor_name":"Minh"`) || !strings.Contains(geAtts, `"Hoa"`) {
		t.Fatalf("expected resolved actor/target names in group_event attachments_json, got: %s", geAtts)
	}
}

func TestParseWireQuoteOwnerNameAndPersistence(t *testing.T) {
	t.Parallel()

	// 1. Captures fromD / dName / senderName while ignoring empty, == ownerId, and "Owner".
	id, q := parseWireQuote([]byte(`{"globalMsgId":"qm-1","cliMsgId":"qc-1","ownerId":"u-99","fromD":"Chị Hoa","dName":"Ignored","msgType":1,"ts":1700000001000,"msg":"Báo giá mới"}`))
	if id != "qm-1" || q == nil || q.OwnerName != "Chị Hoa" || q.OwnerUID != "u-99" {
		t.Fatalf("fromD parseWireQuote = (%q, %+v)", id, q)
	}

	_, qSkip := parseWireQuote([]byte(`{"globalMsgId":"qm-2","ownerId":"u-77","fromD":"Owner","dName":"u-77","senderName":"Anh Tuấn","msgType":1,"ts":1700000002000,"msg":"Ok"}`))
	if qSkip == nil || qSkip.OwnerName != "Anh Tuấn" {
		t.Fatalf("fallback senderName parseWireQuote = %+v", qSkip)
	}

	_, qOnlyInvalid := parseWireQuote([]byte(`{"globalMsgId":"qm-3","ownerId":"u-55","fromD":"Owner","dName":"u-55","msgType":1,"ts":1700000003000,"msg":"Hi"}`))
	if qOnlyInvalid == nil || qOnlyInvalid.OwnerName != "" {
		t.Fatalf("expected empty OwnerName when only Owner/ownerId given, got %+v", qOnlyInvalid)
	}

	// 2. persistIncomingMessageDB persists sanitized sender_name in reply_quote_json.
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "zalo_quote_db.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	vault, err := storage.NewVault(db, testMasterKey())
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	mgr, err := NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES ('acct-q', 'self-1', 'Main', 'imei-q', 'UA-q', 'connected', 1, ?, ?)
	`, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	msgID, inserted, isRecalled, recalledAt, recalledBy := mgr.persistIncomingMessageDB(t.Context(), &IncomingEvent{
		AccountID:   "acct-q",
		Type:        EventMessage,
		ThreadID:    "grp-1",
		ThreadType:  "group",
		ZaloMsgID:   "zm-with-quote",
		SenderUID:   "u-sender",
		SenderName:  "Nam",
		MsgType:     "webchat",
		Text:        "Đồng ý nhé",
		QuoteMsgID:  "qm-1",
		ReplyQuote:  q,
		TimestampMs: now * 1000,
	})
	if !inserted || msgID == "" || isRecalled || recalledAt != 0 || recalledBy != "" {
		t.Fatalf("unexpected persistIncomingMessageDB result: (%q, %v, %v, %d, %q)", msgID, inserted, isRecalled, recalledAt, recalledBy)
	}
	var rqJSON string
	if err := db.SQL().QueryRowContext(t.Context(), `SELECT reply_quote_json FROM messages WHERE account_id = 'acct-q' AND zalo_msg_id = 'zm-with-quote'`).Scan(&rqJSON); err != nil {
		t.Fatalf("select reply_quote_json: %v", err)
	}
	var rq map[string]any
	if err := json.Unmarshal([]byte(rqJSON), &rq); err != nil {
		t.Fatalf("unmarshal reply_quote_json: %v", err)
	}
	if rq["sender_name"] != "Chị Hoa" || rq["cli_msg_id"] != "qc-1" {
		t.Fatalf("unexpected reply_quote_json: %+v", rq)
	}
}
