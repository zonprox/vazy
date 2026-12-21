package zalo

import (
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/encoding/protowire"

	"vazy/internal/netguard"
	"vazy/internal/storage"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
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
		case "/api/login/logout":
			logoutCalls.Add(1)
			_, _ = w.Write([]byte(`{"error_code":0}`))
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
