package challenger_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"github.com/coder/websocket"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/server"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/api"
	zaloauth "vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
	"vazy/internal/zalobot"
)

type challengerRT func(*http.Request) (*http.Response, error)

func (fn challengerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

func newTestServerBundle(t *testing.T, zaloMgr zalo.AccountManager) (*storage.DB, *storage.Vault, *task.Service, *httptest.Server, *http.Client, *http.Cookie) {
	t.Helper()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "challenger.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := testMasterKey(41)
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{
		RequireSetupCode: false,
		SetupOutput:      io.Discard,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	policyEng, err := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	if err != nil {
		t.Fatalf("policy.NewEngine: %v", err)
	}
	taskSvc, err := task.NewService(db, zaloMgr, nil)
	if err != nil {
		t.Fatalf("task.NewService: %v", err)
	}
	appQ, err := approval.NewQueue(db, zaloMgr, policyEng, taskSvc, nil)
	if err != nil {
		t.Fatalf("approval.NewQueue: %v", err)
	}
	reg, err := ai.NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("ai.NewRegistry: %v", err)
	}
	wsHub := server.NewWSHub(slog.New(slog.DiscardHandler))
	agent, err := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, zaloMgr, nil, nil, nil, ai.AgentConfig{
		EventSink: wsHub.Broadcast,
	})
	if err != nil {
		t.Fatalf("ai.NewAgent: %v", err)
	}
	srv, err := server.New(server.Dependencies{
		Config: config.Config{
			ListenAddr:     "127.0.0.1:0",
			MasterKey:      masterKey,
			AllowedOrigins: []string{"https://vazy.example.com"},
			Timezone:       "Asia/Ho_Chi_Minh",
		},
		DB:        db,
		Auth:      authSvc,
		PolicyEng: policyEng,
		Approvals: appQ,
		Tasks:     taskSvc,
		Agent:     agent,
		ZaloMgr:   zaloMgr,
		Registry:  reg,
		WSHub:     wsHub,
		StaticFS: fstest.MapFS{
			"index.html": {Data: []byte("<!doctype html><html><body>vazy</body></html>")},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	t.Cleanup(srv.Close)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	client := ts.Client()
	sessionCookie := setupChallengerAdminSession(t, client, ts.URL, "challenger-admin")
	return db, vault, taskSvc, ts, client, sessionCookie
}

func doAuthedJSON(t *testing.T, client *http.Client, method, endpoint string, cookie *http.Cookie, body string) (int, []byte) {
	t.Helper()
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, endpoint, bodyReader)
	if err != nil {
		t.Fatalf("NewRequest %s %s: %v", method, endpoint, err)
	}
	req.Header.Set("Origin", "https://vazy.example.com")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do %s %s: %v", method, endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll %s %s: %v", method, endpoint, err)
	}
	return resp.StatusCode, raw
}

// ============================================================================
// Probe 1: handleTestZaloProxy SSRF, credential leakage & CONNECT behavior
// ============================================================================

func TestChallengerZaloProxyTestSSRFAndCredentialHygiene(t *testing.T) {
	t.Parallel()

	db, vault, _, ts, client, cookie := newTestServerBundle(t, nil)

	// Seed an account with a disallowed loopback proxy stored in Vault to ensure
	// account_id fallback tests the stored proxy without leaking credentials back.
	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, has_proxy, status, enabled, created_at, updated_at)
		VALUES (?, '88001', 'ProxyAcct', 'imei-p1', 'UA-p1', 1, 'disconnected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	vaultProxyVal := (&url.URL{
		Scheme: "http",
		User:   url.UserPassword("opuser", "vault-probe-val"),
		Host:   "[::ffff:127.0.0.1]:8080",
	}).String()
	if err := vault.Seal(t.Context(), storage.PurposeZaloProxy, acctID, 1, []byte(vaultProxyVal)); err != nil {
		t.Fatalf("seal proxy: %v", err)
	}
	privateHostCredsProxy := (&url.URL{
		Scheme: "http",
		User:   url.UserPassword("opuser", "host-probe-val"),
		Host:   "10.0.0.5:3128",
	}).String()

	cases := []struct {
		name     string
		payload  string
		wantCode string
	}{
		{
			name:     "ipv4 mapped ipv6 loopback literal",
			payload:  `{"proxy_url":"http://[::ffff:127.0.0.1]:8080"}`,
			wantCode: "disallowed_proxy_host",
		},
		{
			name:     "ipv4 mapped ipv6 hex loopback literal",
			payload:  `{"proxy_url":"socks5://[::ffff:7f00:1]:1080"}`,
			wantCode: "disallowed_proxy_host",
		},
		{
			name:     "ipv4 mapped ipv6 cloud metadata literal",
			payload:  `{"proxy_url":"http://[::ffff:169.254.169.254]:80"}`,
			wantCode: "disallowed_proxy_host",
		},
		{
			name:     "ipv6 zone id literal",
			payload:  `{"proxy_url":"http://[fe80::1%25eth0]:8080"}`,
			wantCode: "disallowed_proxy_host",
		},
		{
			name:     "trailing dot loopback",
			payload:  `{"proxy_url":"http://127.0.0.1.:8080"}`,
			wantCode: "disallowed_proxy_host",
		},
		{
			name:     "trailing dot localhost",
			payload:  `{"proxy_url":"http://localhost.:8080"}`,
			wantCode: "disallowed_proxy_host",
		},
		{
			name:     "internal vazy r2 hostname",
			payload:  `{"proxy_url":"https://r2.vazy.internal:443"}`,
			wantCode: "disallowed_proxy_host",
		},
		{
			name:     "credentials with disallowed literal host",
			payload:  `{"proxy_url":"` + privateHostCredsProxy + `"}`,
			wantCode: "disallowed_proxy_host",
		},
		{
			name:     "stored account proxy with ipv4 mapped loopback",
			payload:  `{"account_id":"` + acctID + `"}`,
			wantCode: "disallowed_proxy_host",
		},
		{
			name:     "control char injection rejected",
			payload:  `{"proxy_url":"http://user\r\n@1.1.1.1:8080"}`,
			wantCode: "invalid_proxy_url",
		},
		{
			name:     "unsupported scheme ftp",
			payload:  `{"proxy_url":"ftp://1.1.1.1:21"}`,
			wantCode: "invalid_proxy_url",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			statusCode, raw := doAuthedJSON(t, client, http.MethodPost, ts.URL+"/api/v1/zalo/proxy/test", cookie, tc.payload)
			if statusCode != http.StatusOK {
				t.Fatalf("status = %d, body = %s", statusCode, string(raw))
			}
			var res struct {
				OK        bool   `json:"ok"`
				ErrorCode string `json:"error_code"`
				Error     string `json:"error"`
			}
			if err := json.Unmarshal(raw, &res); err != nil {
				t.Fatalf("unmarshal: %v (%s)", err, string(raw))
			}
			if res.OK || res.ErrorCode != tc.wantCode {
				t.Fatalf("got ok=%v code=%q err=%q, want ok=false code=%q", res.OK, res.ErrorCode, res.Error, tc.wantCode)
			}
			if strings.Contains(string(raw), "vault-probe-val") || strings.Contains(string(raw), "host-probe-val") {
				t.Fatalf("proxy credentials leaked in response: %s", string(raw))
			}
		})
	}
}

// ============================================================================
// Probe 2: 3003 auto_recover_kick race with DisconnectAccount / DeleteAccount
// ============================================================================

func TestChallenger3003AutoRecoverKickDoesNotReviveDisconnectedAccount(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "kick-race.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	vault, err := storage.NewVault(db, testMasterKey(42))
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var (
		srvURL           string
		loginCalls       atomic.Int32
		wsDials          atomic.Int32
		bootstrapEntered = make(chan struct{})
		releaseBootstrap = make(chan struct{})
	)
	var enterOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/getServerInfo":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"sp_mtn":"1","bkt":"2","setttings":{}}}`))
		case "/api/login/getLoginInfo":
			n := loginCalls.Add(1)
			if n == 2 {
				// Second call is the 3003 recovery bootstrapAccountSession call.
				enterOnce.Do(func() { close(bootstrapEntered) })
				select {
				case <-releaseBootstrap:
				case <-r.Context().Done():
					return
				}
			}
			out, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":       "uid-kick-race",
					"zpw_enk":   zpwEnk,
					"viewerkey": "vk",
					"zpw_ws":    []string{"ws" + strings.TrimPrefix(srvURL, "http") + "/ws"},
				},
			})
			_, _ = w.Write(out)
		case "/ws":
			wsDials.Add(1)
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			ckBody, _ := json.Marshal(map[string]any{"key": "ck-1"})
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
	srvURL = srv.URL

	mgr, err := zalo.NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetEndpoints(zaloauth.Endpoints{ChatBaseURL: srv.URL, IDBaseURL: srv.URL, JRBaseURL: srv.URL, WPABaseURL: srv.URL})
	mgr.SetKickRecoveryTiming(20*time.Millisecond, 0)
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	acctID, err := mgr.ImportCookieSession(t.Context(), "KickRace", `{"zpw_sek":"sek-kr"}`, "imei-kr", "UA-kr", "")
	if err != nil {
		t.Fatalf("ImportCookieSession: %v", err)
	}
	if _, err := mgr.SetAccountAutoRecoverKick(t.Context(), acctID, true); err != nil {
		t.Fatalf("SetAccountAutoRecoverKick: %v", err)
	}

	select {
	case <-bootstrapEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for 3003 recovery bootstrap to start")
	}

	// Operator disconnects the account while 3003 recovery bootstrap is in flight.
	if err := mgr.DisconnectAccount(t.Context(), acctID); err != nil {
		t.Fatalf("DisconnectAccount: %v", err)
	}
	close(releaseBootstrap)

	// Allow any stray recovery goroutine to run.
	time.Sleep(80 * time.Millisecond)

	if dials := wsDials.Load(); dials != 1 {
		t.Fatalf("disconnected account revived WS after DisconnectAccount: wsDials=%d, want 1", dials)
	}
	dto, err := mgr.GetAccount(t.Context(), acctID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if dto.Enabled || dto.Status != zalo.StatusDisconnected {
		t.Fatalf("expected account to remain disabled/disconnected, got enabled=%v status=%s", dto.Enabled, dto.Status)
	}
}

func TestChallenger3003AutoRecoverKickDoesNotReviveDeletedAccount(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "kick-delete-race.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	vault, err := storage.NewVault(db, testMasterKey(43))
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var (
		srvURL           string
		loginCalls       atomic.Int32
		wsDials          atomic.Int32
		bootstrapEntered = make(chan struct{})
		releaseBootstrap = make(chan struct{})
	)
	var enterOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/getServerInfo":
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"sp_mtn":"1","bkt":"2","setttings":{}}}`))
		case "/api/login/getLoginInfo":
			n := loginCalls.Add(1)
			if n == 2 {
				enterOnce.Do(func() { close(bootstrapEntered) })
				select {
				case <-releaseBootstrap:
				case <-r.Context().Done():
					return
				}
			}
			out, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":       "uid-kick-del",
					"zpw_enk":   zpwEnk,
					"viewerkey": "vk",
					"zpw_ws":    []string{"ws" + strings.TrimPrefix(srvURL, "http") + "/ws"},
				},
			})
			_, _ = w.Write(out)
		case "/ws":
			wsDials.Add(1)
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			ckBody, _ := json.Marshal(map[string]any{"key": "ck-1"})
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
	srvURL = srv.URL

	mgr, err := zalo.NewManager(db, vault, netguard.NewFetcher(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetEndpoints(zaloauth.Endpoints{ChatBaseURL: srv.URL, IDBaseURL: srv.URL, JRBaseURL: srv.URL, WPABaseURL: srv.URL})
	mgr.SetKickRecoveryTiming(20*time.Millisecond, 0)
	if err := mgr.Start(t.Context()); err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	defer func() { _ = mgr.Stop(t.Context()) }()

	acctID, err := mgr.ImportCookieSession(t.Context(), "KickDeleteRace", `{"zpw_sek":"sek-kd"}`, "imei-kd", "UA-kd", "")
	if err != nil {
		t.Fatalf("ImportCookieSession: %v", err)
	}
	if _, err := mgr.SetAccountAutoRecoverKick(t.Context(), acctID, true); err != nil {
		t.Fatalf("SetAccountAutoRecoverKick: %v", err)
	}

	select {
	case <-bootstrapEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for 3003 recovery bootstrap to start")
	}

	if err := mgr.DeleteAccount(t.Context(), acctID); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	close(releaseBootstrap)

	time.Sleep(80 * time.Millisecond)

	if dials := wsDials.Load(); dials != 1 {
		t.Fatalf("deleted account revived WS after DeleteAccount: wsDials=%d, want 1", dials)
	}
	if _, err := mgr.GetAccount(t.Context(), acctID); !errors.Is(err, zalo.ErrAccountNotFound) {
		t.Fatalf("expected ErrAccountNotFound after DeleteAccount, got %v", err)
	}
}

// ============================================================================
// Probe 3: buildMessageDTO self-heal + bank_card XSS + location URL + SendCard
// ============================================================================

func TestChallengerBuildMessageDTOSelfHealAndLocationPreservation(t *testing.T) {
	t.Parallel()

	db, _, _, ts, client, cookie := newTestServerBundle(t, nil)

	acctID := uuid.NewV7().String()
	threadID := "thread-selfheal-1"
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, '99001', 'SelfHealAcct', 'imei-sh', 'UA-sh', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	// 1. Persisted location attachment whose external Google Maps URL must remain an external URL (not /media/proxy).
	locAttJSON := `[{"kind":"location","url":"https://maps.google.com/?q=10.762622,106.660172","file_name":"Ben Thanh Market","payload":{"latitude":10.762622,"longitude":106.660172,"address":"District 1, HCMC","title":"Ben Thanh Market"}}]`
	// 2. Legacy pre-Phase-1 bank_card stored in attachments_json as kind=link with HTML in title/description and action=zinstant.bankcard.
	legacyBankAttJSON := `[{"kind":"link","title":"<div id=\"bank_bin\">970436</div><div id=\"bank_info\">Vietcombank</div>","description":"<span id=\"number_text\">0123456789</span><span class=\"holder\">NGUYEN VAN A</span>","payload":{"action":"zinstant.bankcard"}}]`
	// 3. Legacy contact card stored as kind=link with chat.recommended + UID in description.
	legacyCardAttJSON := `[{"kind":"link","title":"Tran Thi B","description":"849012345678","url":"https://zaloapp.com/qr/p/abc123"}]`
	// 4. Legacy sendGroupCallMessage row.
	callContent := `sendGroupCallMessage`
	// 5. Legacy chat.webcontent.v2 row.
	unsupportedAttJSON := `[{"kind":"unsupported","title":"chat.webcontent.v2"}]`

	rows := []struct {
		id, zaloMsgID, msgType, content, atts string
		sentAt                                int64
	}{
		{"m-loc", "zm-loc", "chat.location.new", "", locAttJSON, 1000},
		{"m-bank-legacy", "zm-bank-legacy", "webchat", "", legacyBankAttJSON, 2000},
		{"m-card-legacy", "zm-card-legacy", "chat.recommended", "", legacyCardAttJSON, 3000},
		{"m-gcall", "zm-gcall", "chat.call", callContent, "[]", 4000},
		{"m-unsup", "zm-unsup", "chat.webcontent.v2", "", unsupportedAttJSON, 5000},
	}
	for _, row := range rows {
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, msg_type, content_text, attachments_json, is_self, sent_at, created_at)
			VALUES (?, ?, ?, ?, 'u-peer', ?, ?, ?, 1, ?, ?)
		`, row.id, acctID, threadID, row.zaloMsgID, row.msgType, row.content, row.atts, row.sentAt, now); err != nil {
			t.Fatalf("insert message %s: %v", row.id, err)
		}
	}

	statusCode, raw := doAuthedJSON(t, client, http.MethodGet, ts.URL+"/api/v1/inbox/threads/"+acctID+"/"+threadID+"/messages", cookie, "")
	if statusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", statusCode, string(raw))
	}

	var out struct {
		Messages []struct {
			ID          string `json:"id"`
			ContentText string `json:"content_text"`
			IsSelf      bool   `json:"is_self"`
			Attachments []struct {
				Kind    string         `json:"kind"`
				URL     string         `json:"url"`
				Href    string         `json:"href"`
				Title   string         `json:"title"`
				Payload map[string]any `json:"payload"`
			} `json:"attachments"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal messages: %v", err)
	}

	byID := make(map[string]int, len(out.Messages))
	for i, m := range out.Messages {
		byID[m.ID] = i
	}

	// 1. Verify location preserves direct external map URL (must NOT become /media/proxy).
	t.Run("location_preserves_external_map_url", func(t *testing.T) {
		locMsg := out.Messages[byID["m-loc"]]
		if len(locMsg.Attachments) != 1 || locMsg.Attachments[0].Kind != "location" {
			t.Fatalf("unexpected location attachments: %+v", locMsg.Attachments)
		}
		mapLink := locMsg.Attachments[0].Href
		if mapLink == "" {
			mapLink = locMsg.Attachments[0].URL
		}
		if !strings.HasPrefix(mapLink, "https://maps.google.com/") {
			t.Fatalf("location map URL corrupted (expected direct https://maps.google.com/...): url=%q href=%q",
				locMsg.Attachments[0].URL, locMsg.Attachments[0].Href)
		}
	})

	// 2. Verify legacy zinstant.bankcard HTML in attachment fields heals into structured bank_card payload.
	t.Run("legacy_bank_card_html_self_heal", func(t *testing.T) {
		bankMsg := out.Messages[byID["m-bank-legacy"]]
		if len(bankMsg.Attachments) != 1 || bankMsg.Attachments[0].Kind != "bank_card" {
			t.Fatalf("unexpected bank_card attachments: %+v", bankMsg.Attachments)
		}
		if gotBin, _ := bankMsg.Attachments[0].Payload["bank_bin"].(string); gotBin != "970436" {
			t.Fatalf("legacy bank_card HTML failed to heal bank_bin: got %q (payload=%+v, title=%q)",
				gotBin, bankMsg.Attachments[0].Payload, bankMsg.Attachments[0].Title)
		}
		if gotNum, _ := bankMsg.Attachments[0].Payload["bank_number"].(string); gotNum != "0123456789" {
			t.Fatalf("legacy bank_card HTML failed to heal bank_number: got %q", gotNum)
		}
	})

	// 3. Verify legacy contact card heals to kind=card.
	t.Run("legacy_contact_card_self_heal", func(t *testing.T) {
		cardMsg := out.Messages[byID["m-card-legacy"]]
		if len(cardMsg.Attachments) != 1 || cardMsg.Attachments[0].Kind != "card" {
			t.Fatalf("unexpected card attachments: %+v", cardMsg.Attachments)
		}
		if uid, _ := cardMsg.Attachments[0].Payload["user_id"].(string); uid != "849012345678" {
			t.Fatalf("card user_id = %q, want 849012345678", uid)
		}
	})

	// 4. Verify sendGroupCallMessage heals to call with empty content_text and is_self=false.
	t.Run("sendGroupCallMessage_self_heal", func(t *testing.T) {
		callMsg := out.Messages[byID["m-gcall"]]
		if callMsg.ContentText != "" || callMsg.IsSelf || len(callMsg.Attachments) != 1 || callMsg.Attachments[0].Kind != "call" {
			t.Fatalf("sendGroupCallMessage self-heal failed: %+v", callMsg)
		}
	})

	// 5. Verify unsupported strips raw internal msgType string.
	t.Run("unsupported_strips_internal_msgtype", func(t *testing.T) {
		unsupMsg := out.Messages[byID["m-unsup"]]
		if len(unsupMsg.Attachments) != 1 || unsupMsg.Attachments[0].Kind != "unsupported" || unsupMsg.Attachments[0].Title != "" {
			t.Fatalf("unsupported self-heal failed: %+v", unsupMsg.Attachments)
		}
	})
}

func TestChallengerBankCardMalformedHTMLAndScriptContentStripping(t *testing.T) {
	t.Parallel()

	raw := `{"action":"zinstant.bankcard","title":"<div id=\"bank_bin\">970436</div><div id=\"bank_info\">Vietcombank<script>alert(1)</script><style>.x{color:red}</style></div>","description":"<span id=\"number_text\">123456789</span><span class=\"holder\">TRAN VAN B &lt;script&gt;x&lt;/script&gt;</span>"}`
	_, atts, enc := zalo.ParseWireContentFull("webchat", []byte(raw))
	if enc || len(atts) != 1 || atts[0].Type != "bank_card" {
		t.Fatalf("unexpected parse result: enc=%v atts=%+v", enc, atts)
	}
	bankName, _ := atts[0].Payload["bank_name"].(string)
	if strings.Contains(bankName, "alert(1)") || strings.Contains(bankName, "color:red") {
		t.Fatalf("script/style inner payload leaked into bank_name: %q", bankName)
	}
	holder, _ := atts[0].Payload["holder_name"].(string)
	if strings.Contains(holder, "<script>") {
		t.Fatalf("unescaped <script> tag leaked into holder_name: %q", holder)
	}
}

func TestChallengerSendCardGroupOmitsIMEIAndUsesGetQR(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var (
		gotGetQR   atomic.Bool
		gotForward atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/friend/mget-qr":
			gotGetQR.Store(true)
			enc, _ := crypto.EncryptSessionPayload(zpwEnk, []byte(`{"error_code":0,"data":{"u-target":"https://zaloapp.com/qr/p/target123"}}`))
			_, _ = w.Write([]byte(`{"error_code":0,"data":"` + enc + `"}`))
		case "/api/group/forward":
			gotForward.Store(true)
			if err := r.ParseForm(); err != nil {
				t.Fatalf("ParseForm: %v", err)
			}
			plain, err := crypto.DecryptSessionPayload(zpwEnk, r.FormValue("params"))
			if err != nil {
				t.Fatalf("DecryptSessionPayload: %v", err)
			}
			var p map[string]any
			if err := json.Unmarshal(plain, &p); err != nil {
				t.Fatalf("unmarshal forward params: %v", err)
			}
			if _, hasIMEI := p["imei"]; hasIMEI {
				t.Fatalf("group /api/group/forward MUST omit imei, got %+v", p)
			}
			if p["grid"] != "grp-1" {
				t.Fatalf("grid = %v, want grp-1", p["grid"])
			}
			enc, _ := crypto.EncryptSessionPayload(zpwEnk, []byte(`{"error_code":0,"data":{"msgId":"m-card-1"}}`))
			_, _ = w.Write([]byte(`{"error_code":0,"data":"` + enc + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	lim := antiban.NewLimiter(antiban.Config{
		Capacity: 100, RefillPerSecond: 100, MaxWritesPerHour: 100, MaxDestructivePerHour: 100,
	})
	client, err := api.NewClient(srv.Client(), lim, zaloauth.PersistedSession{
		UID:       "self-1",
		ZpwEnk:    zpwEnk,
		IMEI:      "imei-secret",
		UserAgent: "UA",
		ServiceMapV3: map[string][]string{
			"friend": {srv.URL},
			"group":  {srv.URL},
			"file":   {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("api.NewClient: %v", err)
	}
	msgID, err := client.SendCard(t.Context(), api.SendCardInput{
		ThreadID:   "grp-1",
		ThreadType: "group",
		UserID:     "u-target",
	})
	if err != nil {
		t.Fatalf("SendCard: %v", err)
	}
	if msgID != "m-card-1" || !gotGetQR.Load() || !gotForward.Load() {
		t.Fatalf("unexpected SendCard outcome: msgID=%q getQR=%v forward=%v", msgID, gotGetQR.Load(), gotForward.Load())
	}
}

// ============================================================================
// Probe 4: v5->v6 FK survival, -69 fallback, and empty board_id unpin
// ============================================================================

type pinTestStubMgr struct {
	zalo.AccountManager
	unpinGroupCalls  atomic.Int32
	unpinFriendCalls atomic.Int32
	todoCreateErr    error
}

func (m *pinTestStubMgr) UnpinGroupMessage(context.Context, string, string, string) error {
	m.unpinGroupCalls.Add(1)
	return nil
}

func (m *pinTestStubMgr) UnpinFriendMessages(context.Context, string, string, []string) error {
	m.unpinFriendCalls.Add(1)
	return nil
}

func (m *pinTestStubMgr) CreatePersonalTodo(context.Context, string, zalo.PersonalTodoInput) (string, error) {
	return "", m.todoCreateErr
}

func TestChallengerMigrationV5ToV6FullFKGraphAndCascade(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "v5_fk_full.db")

	// Seed a v5 DB using a throwaway DB? We can build v5 by copying schema up to v5?
	// Simpler: open via storage.Open, then inspect? No, storage.Open runs v6 immediately.
	// Use raw sqlite3 driver with exact v5 tables to test realistic FK rows across
	// zalo_groups, zalo_contacts, messages, media_blobs, tasks.
	rawDB, err := sql.Open("sqlite3", dbPath+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	now := time.Now().UTC().Unix()
	v5DDL := `
CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);
INSERT INTO schema_migrations(version, applied_at) VALUES (1, 1),(2, 1),(3, 1),(4, 1),(5, 1);
CREATE TABLE zalo_accounts (
    id TEXT PRIMARY KEY, zalo_uid TEXT UNIQUE, label TEXT NOT NULL, color_tag TEXT NOT NULL DEFAULT 'blue',
    display_name TEXT NOT NULL DEFAULT '', avatar_url TEXT NOT NULL DEFAULT '', imei TEXT NOT NULL,
    user_agent TEXT NOT NULL, has_proxy INTEGER NOT NULL DEFAULT 0 CHECK (has_proxy IN (0, 1)),
    status TEXT NOT NULL DEFAULT 'disconnected' CHECK (status IN ('disconnected','qr_pending','connecting','connected','paused_duplicate_session','rate_limited','error')),
    last_error TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    last_connected_at INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);
CREATE TABLE zalo_contacts (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL, display_name TEXT NOT NULL DEFAULT '', zalo_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '', phone_number TEXT NOT NULL DEFAULT '', is_friend INTEGER NOT NULL DEFAULT 0,
    is_blocked INTEGER NOT NULL DEFAULT 0, alias TEXT NOT NULL DEFAULT '', biz_pkg_json TEXT NOT NULL DEFAULT '{}',
    extra_json TEXT NOT NULL DEFAULT '{}', updated_at INTEGER NOT NULL, PRIMARY KEY (account_id, user_id)
);
CREATE TABLE zalo_groups (
    account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    group_id TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', avatar_url TEXT NOT NULL DEFAULT '',
    creator_uid TEXT NOT NULL DEFAULT '', total_members INTEGER NOT NULL DEFAULT 0, type INTEGER NOT NULL DEFAULT 0,
    settings_json TEXT NOT NULL DEFAULT '{}', extra_json TEXT NOT NULL DEFAULT '{}', updated_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, group_id)
);
CREATE TABLE messages (
    id TEXT PRIMARY KEY, account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL, zalo_msg_id TEXT NOT NULL, cli_msg_id TEXT NOT NULL DEFAULT '',
    sender_uid TEXT NOT NULL, sender_name TEXT NOT NULL DEFAULT '', msg_type TEXT NOT NULL DEFAULT 'text',
    content_text TEXT NOT NULL DEFAULT '', media_extract TEXT NOT NULL DEFAULT '', raw_meta_json TEXT NOT NULL DEFAULT '{}',
    is_self INTEGER NOT NULL DEFAULT 0, is_bot_sent INTEGER NOT NULL DEFAULT 0, sent_at INTEGER NOT NULL, created_at INTEGER NOT NULL,
    UNIQUE(account_id, zalo_msg_id)
);
CREATE TABLE tasks (
    id TEXT PRIMARY KEY, account_id TEXT NOT NULL REFERENCES zalo_accounts(id) ON DELETE CASCADE,
    title TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'new',
    progress_pct INTEGER NOT NULL DEFAULT 0, priority TEXT NOT NULL DEFAULT 'normal',
    requester_uid TEXT NOT NULL DEFAULT '', assignee_uid TEXT NOT NULL DEFAULT '',
    source_thread_id TEXT NOT NULL DEFAULT '', source_msg_id TEXT NOT NULL DEFAULT '',
    visibility TEXT NOT NULL DEFAULT 'private', zalo_reminder_id TEXT NOT NULL DEFAULT '',
    due_at INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
    last_followup_at INTEGER NOT NULL DEFAULT 0, followup_count INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE media_blobs (
    id TEXT PRIMARY KEY, account_id TEXT NOT NULL, sha256 TEXT NOT NULL DEFAULT '',
    origin_url_hash TEXT NOT NULL, origin_url TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('image','video','audio','sticker','sticker_static','gif','file','thumb')),
    mime_type TEXT NOT NULL DEFAULT '', byte_size INTEGER NOT NULL DEFAULT 0,
    width INTEGER NOT NULL DEFAULT 0, height INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0,
    storage_backend TEXT NOT NULL DEFAULT 'none' CHECK (storage_backend IN ('none','local','r2','both')),
    storage_key TEXT NOT NULL DEFAULT '', enc_key_version INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','downloading','stored','failed','too_large','evicted')),
    failure_reason TEXT NOT NULL DEFAULT '', pinned_recall INTEGER NOT NULL DEFAULT 0 CHECK (pinned_recall IN (0, 1)),
    created_at INTEGER NOT NULL, last_accessed_at INTEGER NOT NULL DEFAULT 0, expires_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE (account_id, origin_url_hash, kind)
);
`
	if _, err := rawDB.ExecContext(ctx, v5DDL); err != nil {
		t.Fatalf("seed v5 DDL: %v", err)
	}
	acctID := uuid.NewV7().String()
	stmts := []struct {
		q    string
		args []any
	}{
		{`INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at) VALUES (?, '9090', 'V5Full', 'im', 'ua', 'connected', 1, ?, ?)`, []any{acctID, now, now}},
		{`INSERT INTO zalo_contacts (account_id, user_id, display_name, updated_at) VALUES (?, 'u1', 'Alice', ?)`, []any{acctID, now}},
		{`INSERT INTO zalo_groups (account_id, group_id, name, updated_at) VALUES (?, 'g1', 'Team', ?)`, []any{acctID, now}},
		{`INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, content_text, sent_at, created_at) VALUES ('m1', ?, 'g1', 'zm1', 'u1', 'hi', ?, ?)`, []any{acctID, now, now}},
		{`INSERT INTO tasks (id, account_id, title, created_at, updated_at) VALUES ('t1', ?, 'T1', ?, ?)`, []any{acctID, now, now}},
		{`INSERT INTO media_blobs (id, account_id, origin_url_hash, origin_url, kind, status, created_at) VALUES ('b1', ?, 'h1', 'https://cdn.zadn.vn/a.jpg', 'image', 'stored', ?)`, []any{acctID, now}},
	}
	for _, st := range stmts {
		if _, err := rawDB.ExecContext(ctx, st.q, st.args...); err != nil {
			t.Fatalf("insert v5 row: %v", err)
		}
	}
	_ = rawDB.Close()

	db, err := storage.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("storage.Open v5->v6: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.SQL().ExecContext(ctx, `DELETE FROM zalo_accounts WHERE id = ?`, acctID); err != nil {
		t.Fatalf("cascade delete account: %v", err)
	}
	for _, tbl := range []string{"zalo_contacts", "zalo_groups", "messages", "tasks"} {
		var cnt int
		if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+tbl+` WHERE account_id = ?`, acctID).Scan(&cnt); err != nil || cnt != 0 {
			t.Fatalf("table %s cascade failed: cnt=%d err=%v", tbl, cnt, err)
		}
	}
}

func TestChallengerTodo69FallbackAndUnpinEmptyBoardID(t *testing.T) {
	t.Parallel()

	stub := &pinTestStubMgr{todoCreateErr: zalo.ErrPersonalTodoUnsupported}
	db, _, taskSvc, ts, client, cookie := newTestServerBundle(t, stub)

	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, '77001', 'PinTodoAcct', 'imei-pt', 'UA-pt', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}

	// 1. CreateTask with SyncToZalo=true falls back cleanly on -69 without failing.
	created, err := taskSvc.CreateTask(t.Context(), task.CreateInput{
		AccountID:  acctID,
		Title:      "Fallback Task",
		SyncToZalo: true,
	})
	if err != nil {
		t.Fatalf("CreateTask on -69: %v", err)
	}
	if !created.ZaloSyncFallback || created.ZaloTodoID != "" {
		t.Fatalf("expected ZaloSyncFallback=true and empty ZaloTodoID, got %+v", created)
	}

	// 2. Unpin group and 1-1 messages when board_id is empty / absent from zalo_boards.
	for _, tc := range []struct {
		threadID, threadType, msgID, zaloMsgID string
	}{
		{"grp-pin-empty", "group", "m-grp-1", "zm-grp-1"},
		{"usr-pin-empty", "user", "m-usr-1", "zm-usr-1"},
	} {
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, updated_at)
			VALUES (?, ?, ?, 'Conv', ?)
		`, acctID, tc.threadID, tc.threadType, now); err != nil {
			t.Fatalf("insert conv: %v", err)
		}
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO messages (id, account_id, thread_id, zalo_msg_id, sender_uid, msg_type, content_text, is_pinned, sent_at, created_at)
			VALUES (?, ?, ?, ?, 'u1', 'webchat', 'Pinned msg', 1, ?, ?)
		`, tc.msgID, acctID, tc.threadID, tc.zaloMsgID, now, now); err != nil {
			t.Fatalf("insert msg: %v", err)
		}
		// Insert a legacy zalo_boards row with empty board_id to verify no upstream empty-ID call happens.
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_boards (account_id, thread_id, board_id, board_type, title, creator_uid, is_pinned, payload_json, updated_at)
			VALUES (?, ?, '', 'pinned_msg', 'Pinned msg', 'self', 1, ?, ?)
		`, acctID, tc.threadID, `{"msg_id":"`+tc.zaloMsgID+`"}`, now); err != nil {
			t.Fatalf("insert empty board_id row: %v", err)
		}

		statusCode, raw := doAuthedJSON(t, client, http.MethodPut,
			ts.URL+"/api/v1/zalo/accounts/"+acctID+"/threads/"+tc.threadID+"/messages/"+tc.msgID+"/pin",
			cookie, `{"pinned":false}`)
		if statusCode != http.StatusOK {
			t.Fatalf("unpin %s status=%d body=%s", tc.threadType, statusCode, string(raw))
		}
		var pinned int
		if err := db.SQL().QueryRowContext(t.Context(), `SELECT is_pinned FROM messages WHERE id = ?`, tc.msgID).Scan(&pinned); err != nil || pinned != 0 {
			t.Fatalf("expected is_pinned=0 for %s, got %d (err=%v)", tc.msgID, pinned, err)
		}
	}
	if stub.unpinGroupCalls.Load() != 0 || stub.unpinFriendCalls.Load() != 0 {
		t.Fatalf("expected 0 upstream unpin calls when board_id is empty, got group=%d friend=%d",
			stub.unpinGroupCalls.Load(), stub.unpinFriendCalls.Load())
	}
}

// ============================================================================
// Probe 5: zalobot flat fields, 403 -> ErrTransient, multipart boundary limits
// ============================================================================

func TestChallengerZaloBotFlatFields403AndMultipartBoundaries(t *testing.T) {
	t.Parallel()

	// 1. Flat fields on Message.
	msgJSON := `{
		"message_id":"mb-1",
		"from":{"id":"owner-1","display_name":"Owner"},
		"chat":{"id":"chat-1","chat_type":"PRIVATE"},
		"date":1700000000,
		"message_type":"file",
		"file_url":"https://cdn.example.com/report.pdf",
		"file_name":"report.pdf",
		"file_size":4096,
		"link_url":"https://docs.example.com/ref",
		"title":"Doc",
		"description":"Desc",
		"thumbnail_url":"https://cdn.example.com/thumb.png"
	}`
	var msg zalobot.Message
	if err := json.Unmarshal([]byte(msgJSON), &msg); err != nil {
		t.Fatalf("unmarshal zalobot.Message: %v", err)
	}
	if !msg.HasFile() {
		t.Fatal("HasFile() = false, want true for flat file_url")
	}
	ref := msg.PrimaryMediaRef()
	if ref == nil || ref.URL != "https://cdn.example.com/report.pdf" || ref.FileName != "report.pdf" || ref.FileSize != 4096 {
		t.Fatalf("unexpected PrimaryMediaRef: %+v", ref)
	}
	links := msg.ExtractLinks()
	if len(links) != 1 || links[0] != "https://docs.example.com/ref" {
		t.Fatalf("unexpected ExtractLinks: %+v", links)
	}

	// 2. HTTP 200 with JSON error_code 403 -> ErrTransient wrapping *APIError.
	client403 := zalobot.NewClient("https://bot-api.zaloplatforms.com", &http.Client{
		Transport: challengerRT(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"ok":false,"error_code":403,"description":"rate guard /botsecret/"}`)),
				Header:     make(http.Header),
			}, nil
		}),
	})
	_, err := client403.GetMe(t.Context(), "secret")
	if !errors.Is(err, zalobot.ErrTransient) {
		t.Fatalf("HTTP 200 + error_code 403 expected ErrTransient, got %v", err)
	}

	// 3. Multipart upload exact size boundaries + filename sanitization.
	var gotBoundaryFile string
	var gotReplyTo string
	uploadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mediaType, params, mErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mErr != nil || !strings.HasPrefix(mediaType, "multipart/") {
			t.Fatalf("invalid content-type: %q (%v)", r.Header.Get("Content-Type"), mErr)
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, pErr := mr.NextPart()
			if errors.Is(pErr, io.EOF) {
				break
			}
			if pErr != nil {
				t.Fatalf("NextPart: %v", pErr)
			}
			val, _ := io.ReadAll(part)
			switch part.FormName() {
			case "photo":
				gotBoundaryFile = part.FileName()
			case "reply_to_message_id":
				gotReplyTo = string(val)
			}
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":"up-1"}}`))
	}))
	defer uploadSrv.Close()

	upClient := zalobot.NewClient(uploadSrv.URL, uploadSrv.Client())

	// Exact 15 MiB photo passes; 15 MiB + 1 byte fails before HTTP.
	exactPhoto := make([]byte, zalobot.MaxPhotoUploadBytes)
	if _, err := upClient.SendPhotoBytes(t.Context(), "tok-1", "c1", `../../evil"\r\n;.jpg`, exactPhoto, "cap", "rep-1"); err != nil {
		t.Fatalf("exact MaxPhotoUploadBytes failed: %v", err)
	}
	if strings.ContainsAny(gotBoundaryFile, `/\;"`+"\r\n") || !strings.HasSuffix(gotBoundaryFile, ".jpg") {
		t.Fatalf("unsanitized multipart filename: %q", gotBoundaryFile)
	}
	if gotReplyTo != "rep-1" {
		t.Fatalf("reply_to_message_id = %q, want rep-1", gotReplyTo)
	}

	overPhoto := make([]byte, zalobot.MaxPhotoUploadBytes+1)
	if _, err := upClient.SendPhotoBytes(t.Context(), "tok-1", "c1", "big.jpg", overPhoto, "", ""); err == nil {
		t.Fatal("expected error for photo exceeding MaxPhotoUploadBytes")
	}
	overVoice := make([]byte, zalobot.MaxVoiceUploadBytes+1)
	if _, err := upClient.SendVoiceBytes(t.Context(), "tok-1", "c1", "big.aac", overVoice, ""); err == nil {
		t.Fatal("expected error for voice exceeding MaxVoiceUploadBytes")
	}
	overFile := make([]byte, zalobot.MaxFileUploadBytes+1)
	if _, err := upClient.SendFileBytes(t.Context(), "tok-1", "c1", "big.bin", overFile, "", ""); err == nil {
		t.Fatal("expected error for file exceeding MaxFileUploadBytes")
	}
}
