package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
)

func TestLoadThreadMessagesPageDTOQuoteMissingSenderUIDResolvesContact(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)
	cookie := setupAuthedTestSession(t, ts.URL)
	now := time.Now().UTC().Unix()
	acctID := uuid.NewV7().String()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'u-own', 'Work', 'imei-q2', 'ua', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, zalo_name, display_name, alias, updated_at)
		VALUES (?, 'u-alice', 'Alice Zalo', 'Alice', 'Chị Alice', ?)
	`, acctID, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}

	baseTs := now * 1000
	// Target message exists earlier (not on this page or without sender_name)
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (
			id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
			msg_type, content_text, is_self, sent_at, created_at, reply_to_msg_id, reply_quote_json
		) VALUES
			('m-old', ?, 'group-q', 'z-old-1', 'c-old-1', 'u-alice', '', 'text', 'Earlier', 0, ?, ?, '', '{}'),
			('m-reply', ?, 'group-q', 'z-reply-1', 'c-reply-1', 'u-bob', 'Bob', 'text', 'Got it', 0, ?, ?, 'z-old-1',
			 '{"msg_id":"z-old-1","text":"Earlier"}')
	`, acctID, baseTs+1, now, acctID, baseTs+10, now); err != nil {
		t.Fatalf("seed messages: %v", err)
	}

	resp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads/"+acctID+"/group-q/messages?limit=1", cookie, "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET messages status=%d, want 200", resp.StatusCode)
	}
	var msgList struct {
		Messages []struct {
			ID         string         `json:"id"`
			ReplyQuote map[string]any `json:"reply_quote"`
		} `json:"messages"`
	}
	if err := json.UnmarshalRead(resp.Body, &msgList); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if len(msgList.Messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgList.Messages))
	}
	rq := msgList.Messages[0].ReplyQuote
	if rq["sender_uid"] != "u-alice" || rq["sender_name"] != "Chị Alice" {
		t.Fatalf("expected missing sender_uid quote resolved to u-alice / 'Chị Alice', got %+v", rq)
	}
}

func TestMediaProxyNonJXLURLServingJXLEmitsVaryAcceptOn406(t *testing.T) {
	t.Parallel()

	jxlBytes := append([]byte{0xFF, 0x0A, 0xFA, 0x27, 0x10, 0x00, 0x00, 0x00}, []byte("JXL-RAW")...)
	cert, pool := mustProxyTestCert(t, "cdn.zadn.vn")
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jxl")
		w.Header().Set("Content-Length", strconv.Itoa(len(jxlBytes)))
		_, _ = w.Write(jxlBytes)
	}))
	upstream.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	upstream.StartTLS()
	defer upstream.Close()

	srvAddr := upstream.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "jxl_vary_406.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := bytes.Repeat([]byte{0x68}, 32)
	vault, _ := storage.NewVault(db, masterKey)
	authSvc, _ := auth.NewService(t.Context(), db, auth.Options{RequireSetupCode: false, SetupOutput: io.Discard})
	policyEng, _ := policy.NewEngine(db, "Asia/Ho_Chi_Minh", nil)
	taskSvc, _ := task.NewService(db, nil, nil)
	appQ, _ := approval.NewQueue(db, nil, policyEng, taskSvc, nil)
	reg, _ := ai.NewRegistry(t.Context(), db, vault, "")
	wsHub := NewWSHub(slog.New(slog.DiscardHandler))
	agent, _ := ai.NewAgent(db, reg, policyEng, appQ, taskSvc, nil, nil, nil, nil, ai.AgentConfig{EventSink: wsHub.Broadcast})

	srv, err := New(Dependencies{
		Config: config.Config{
			ListenAddr:     "127.0.0.1:8080",
			MasterKey:      masterKey,
			AllowedOrigins: []string{"http://127.0.0.1:8080"},
			Timezone:       "Asia/Ho_Chi_Minh",
		},
		DB:        db,
		Auth:      authSvc,
		PolicyEng: policyEng,
		Approvals: appQ,
		Tasks:     taskSvc,
		Agent:     agent,
		Registry:  reg,
		WSHub:     wsHub,
		Fetcher:   fetcher,
		StaticFS:  fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html><body></body></html>`)}},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		srv.Close()
	})

	cookie := setupAuthedTestSession(t, ts.URL)
	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'u-jxl', 'JXL', 'imei-jxl', 'ua', 'connected', 1, ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	proxyPath := srv.signAvatarURL(acctID, "https://cdn.zadn.vn/avatar-opaque-id")
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+proxyPath, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.AddCookie(cookie)
	req.Header.Set("Accept", "image/avif,image/webp,image/png,*/*;q=0.8")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotAcceptable {
		t.Fatalf("expected 406, got %d", resp.StatusCode)
	}
	if !strings.Contains(strings.ToLower(resp.Header.Get("Vary")), "accept") {
		t.Fatalf("expected Vary: Accept on 406 response when upstream served image/jxl, got %q", resp.Header.Get("Vary"))
	}
}
