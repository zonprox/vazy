package auth

import (
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vazy/internal/zalo/crypto"
)

func TestQRLoginAndSessionBootstrapFlow(t *testing.T) {
	t.Parallel()

	var scanCalls atomic.Int32
	var confirmCalls atomic.Int32
	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expectedReferer := srv.URL + "/account?continue=" + url.QueryEscape(srv.URL+"/")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html><script src="` + srv.URL + `/zalo-chat-static/default-embed-render.abc123.js"></script></html>`))
		case "/zalo-chat-static/default-embed-render.abc123.js":
			_, _ = w.Write([]byte(`var apiVersion = 699; var apiType = 30;`))
		case "/account":
			_, _ = w.Write([]byte(`<script src="https://stc-zlogin.zdn.vn/main-5.1.2.js"></script>`))
		case "/account/logininfo":
			_, _ = w.Write([]byte(`{"error_code":0,"error_message":"","data":{}}`))
		case "/account/authen/qr/generate":
			if gotRef := r.Header.Get("Referer"); gotRef != expectedReferer {
				t.Errorf("qr/generate Referer = %q, want %q", gotRef, expectedReferer)
			}
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"image":"data:image/png;base64,QR1","code":"c1","token":"t1","options":{"enabledCheckOCR":true,"enabledMultiLayer":true}}}`))
		case "/account/authen/qr/waiting-scan":
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse waiting-scan form: %v", err)
			}
			if got := r.Form.Get("continue"); got != srv.URL+"/" {
				t.Errorf("waiting-scan continue = %q, want %q", got, srv.URL+"/")
			}
			if got := r.Form.Get("token"); got != "" {
				t.Errorf("waiting-scan must not send token param, got %q", got)
			}
			if gotRef := r.Header.Get("Referer"); gotRef != expectedReferer {
				t.Errorf("waiting-scan Referer = %q, want %q", gotRef, expectedReferer)
			}
			n := scanCalls.Add(1)
			switch {
			case n == 1:
				w.WriteHeader(http.StatusBadGateway)
			case n <= 18:
				// Verify >15 idle error_code=8 retries do not prematurely expire the QR code.
				_, _ = w.Write([]byte(`{"error_code":8,"error_message":"idle","data":null}`))
			case n == 19:
				if got := r.Form.Get("code"); got != "c1" {
					t.Errorf("first scan code = %q, want c1", got)
				}
				// 2-layer QR verification (status=4)
				_, _ = w.Write([]byte(`{"error_code":0,"data":{"status":4,"code":"c2","token":"t2","image":"data:image/png;base64,QR2"}}`))
			default:
				if got := r.Form.Get("code"); got != "c2" {
					t.Errorf("second scan code = %q, want c2", got)
				}
				_, _ = w.Write([]byte(`{"error_code":0,"data":{"avatar":"https://cdn.example/a.jpg","display_name":"Nguyen Van A"}}`))
			}
		case "/account/authen/qr/waiting-confirm":
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse waiting-confirm form: %v", err)
			}
			if got := r.Form.Get("code"); got != "c2" {
				t.Errorf("waiting-confirm code = %q, want c2", got)
			}
			if got := r.Form.Get("continue"); got != srv.URL+"/" {
				t.Errorf("waiting-confirm continue = %q, want %q", got, srv.URL+"/")
			}
			if got := r.Form.Get("token"); got != "" {
				t.Errorf("waiting-confirm must not send token param, got %q", got)
			}
			if confirmCalls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"error_code":8,"error_message":"idle","data":null}`))
				return
			}
			// Real Zalo frequently returns data:null, requiring default checksession fallback.
			_, _ = w.Write([]byte(`{"error_code":0,"error_message":"","data":null}`))
		case "/account/checksession":
			if gotRef := r.Header.Get("Referer"); gotRef != expectedReferer {
				t.Errorf("checksession Referer = %q, want %q", gotRef, expectedReferer)
			}
			http.SetCookie(w, &http.Cookie{Name: "zpw_sek", Value: "sek-val", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			http.SetCookie(w, &http.Cookie{Name: "app_sid", Value: "sid-val", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			http.Redirect(w, r, srv.URL+"/checksession-done", http.StatusFound)
		case "/checksession-done":
			w.WriteHeader(http.StatusOK)
		case "/jr/userinfo":
			c, err := r.Cookie("zpw_sek")
			if err != nil || c.Value != "sek-val" {
				t.Errorf("expected zpw_sek cookie on jr/userinfo, got (%v, %v)", c, err)
			}
			_, _ = w.Write([]byte(`{"error_code":0,"data":{"logged":true,"session_chat_valid":true,"info":{"name":"Nguyen Van A","avatar":"https://cdn.example/a.jpg"}}}`))
		case "/api/login/getServerInfo":
			q := r.URL.Query()
			if q.Get("sp_mtn") == "" || q.Get("bkt") == "" || q.Get("signkey") == "" {
				t.Errorf("getServerInfo missing required params: %v", q)
			}
			_, _ = w.Write([]byte(`{
				"error_code": 0,
				"data": {
					"dr_config": {"supportMaintenance": 1, "bucketId": 42},
					"extra_ver": {"catalog": 12, "sticker": 45},
					"setttings": {
						"sync": true,
						"features": {
							"sharefile": {
								"chunk_size_file": 1048576,
								"max_size_file": 104857600,
								"max_size_photo": 20971520,
								"max_size_video": 52428800,
								"concurrent_file_count": 3
							}
						}
					}
				}
			}`))
		case "/api/login/getLoginInfo":
			q := r.URL.Query()
			if q.Get("zcid") == "" || q.Get("signkey") == "" || q.Get("client_version") != "699" || q.Get("nretry") != "0" {
				t.Errorf("unexpected getLoginInfo query params: %v", q)
			}
			expectedSign := crypto.SignKey("getlogininfo", map[string]string{
				"zcid":           q.Get("zcid"),
				"zcid_ext":       q.Get("zcid_ext"),
				"enc_ver":        q.Get("enc_ver"),
				"params":         q.Get("params"),
				"type":           q.Get("type"),
				"client_version": q.Get("client_version"),
			})
			if gotSign := q.Get("signkey"); gotSign != expectedSign {
				t.Errorf("getLoginInfo signkey = %q, want %q", gotSign, expectedSign)
			}
			payload, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"uid":        "888888",
					"zpw_enk":    zpwEnk,
					"viewerkey":  "vk-1",
					"send2me_id": "cloud-888888",
					"language":   "vi",
					"extra_ver":  map[string]int64{"phonebook": 9},
					"zpw_ws":     []string{"wss://ws.example/ws"},
					"zpw_service_map_v3": map[string][]string{
						"chat": {srv.URL},
					},
				},
			})
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	jar, err := NewIsolatedCookieJar()
	if err != nil {
		t.Fatalf("NewIsolatedCookieJar: %v", err)
	}
	client := srv.Client()
	client.Jar = jar
	client.Timeout = 5 * time.Second // Verify long-poll overrides client.Timeout safely
	ep := Endpoints{
		ChatBaseURL: srv.URL,
		IDBaseURL:   srv.URL,
		JRBaseURL:   srv.URL,
		WPABaseURL:  srv.URL,
	}

	updates := make(chan QRUpdate, 16)
	discovery := NewVersionDiscovery()
	go RunQRLogin(t.Context(), client, ep, "TestUA/1.0", discovery, updates)

	var seen []QRUpdate
	var finalSess *PersistedSession
	for u := range updates {
		seen = append(seen, u)
		if u.Err != nil {
			t.Fatalf("unexpected QR error: %v", u.Err)
		}
		if u.Session != nil {
			finalSess = u.Session
		}
	}

	if finalSess == nil {
		t.Fatal("expected confirmed session")
	}
	if finalSess.UID != "888888" || finalSess.APIVersion != 699 || finalSess.SPMTN != "1" || finalSess.BKT != "42" {
		t.Fatalf("unexpected session fields: %+v", finalSess)
	}
	if finalSess.Send2MeID != "cloud-888888" || finalSess.Language != "vi" {
		t.Fatalf("expected send2me_id/language, got send2me_id=%q language=%q", finalSess.Send2MeID, finalSess.Language)
	}
	if finalSess.ExtraVer["catalog"] != 12 || finalSess.ExtraVer["phonebook"] != 9 {
		t.Fatalf("unexpected ExtraVer: %+v", finalSess.ExtraVer)
	}
	if finalSess.SharefileSettings.ChunkSizeFile != 1048576 ||
		finalSess.SharefileSettings.MaxSizeFile != 104857600 ||
		finalSess.SharefileSettings.MaxSizePhoto != 20971520 ||
		finalSess.SharefileSettings.MaxSizeVideo != 52428800 ||
		finalSess.SharefileSettings.ConcurrentFileCount != 3 {
		t.Fatalf("unexpected SharefileSettings: %+v", finalSess.SharefileSettings)
	}
	if finalSess.DisplayName != "Nguyen Van A" || finalSess.AvatarURL != "https://cdn.example/a.jpg" {
		t.Fatalf("expected jr/userinfo info.name & info.avatar, got name=%q avatar=%q", finalSess.DisplayName, finalSess.AvatarURL)
	}
	if !strings.HasSuffix(finalSess.IMEI, "-"+crypto.MD5Hex("TestUA/1.0")) {
		t.Fatalf("unexpected imei format: %q", finalSess.IMEI)
	}

	// Verify exact status progression and that QR2 image is preserved (never reverted to QR1).
	wantStatuses := []string{qrStatusWaitingScan, qrStatusSecondScan, qrStatusWaitingConfirm, qrStatusConfirmed}
	if len(seen) != len(wantStatuses) {
		t.Fatalf("got %d updates, want %d: %+v", len(seen), len(wantStatuses), seen)
	}
	for i, want := range wantStatuses {
		if seen[i].Status != want {
			t.Fatalf("update[%d].Status = %q, want %q", i, seen[i].Status, want)
		}
	}
	if seen[0].QRPNGData != "data:image/png;base64,QR1" {
		t.Fatalf("initial QR image = %q, want QR1", seen[0].QRPNGData)
	}
	if seen[1].QRPNGData != "data:image/png;base64,QR2" {
		t.Fatalf("second-scan QR image = %q, want QR2", seen[1].QRPNGData)
	}
	if seen[2].QRPNGData != "data:image/png;base64,QR2" || seen[2].DisplayName != "Nguyen Van A" {
		t.Fatalf("waiting_confirm update = %+v, want preserved QR2 and display name", seen[2])
	}

	// Verify cookies captured into isolated jar
	u, _ := url.Parse(srv.URL)
	if len(jar.Cookies(u)) < 2 {
		t.Fatalf("expected >= 2 cookies in isolated jar, got %d", len(jar.Cookies(u)))
	}

	// Verify PersistedSession JSON round-trip
	raw, err := MarshalSession(*finalSess)
	if err != nil {
		t.Fatalf("MarshalSession: %v", err)
	}
	roundTrip, err := UnmarshalSession(raw)
	if err != nil || roundTrip.UID != finalSess.UID || roundTrip.ZpwEnk != zpwEnk ||
		roundTrip.Send2MeID != "cloud-888888" || roundTrip.Language != "vi" ||
		roundTrip.SharefileSettings.ChunkSizeFile != 1048576 || roundTrip.ExtraVer["catalog"] != 12 {
		t.Fatalf("session round-trip mismatch: %+v, err=%v", roundTrip, err)
	}
}

func TestCaptureAndRestoreZaloSubdomainCookies(t *testing.T) {
	t.Parallel()

	jar1, err := NewIsolatedCookieJar()
	if err != nil {
		t.Fatalf("NewIsolatedCookieJar: %v", err)
	}
	idURL, _ := url.Parse("https://id.zalo.me/account/checksession")
	jar1.SetCookies(idURL, []*http.Cookie{
		{Name: "zpw_sek", Value: "sek-123", Domain: ".zalo.me", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode},
		{Name: "zpsid", Value: "sid-456", Domain: ".zalo.me", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode},
	})

	ep := DefaultEndpoints()
	captured := CaptureCookies(jar1, ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL, "https://zalo.me")

	jar2, err := NewIsolatedCookieJar()
	if err != nil {
		t.Fatalf("NewIsolatedCookieJar 2: %v", err)
	}
	RestoreCookies(jar2, captured, ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL, "https://zalo.me")

	wsURL, _ := url.Parse("https://ws1.chat.zalo.me/ws")
	cookies := jar2.Cookies(wsURL)
	if len(cookies) < 2 {
		t.Fatalf("expected restored .zalo.me cookies to match ws1.chat.zalo.me, got %+v", cookies)
	}
}

func TestValidateCheckSessionURL(t *testing.T) {
	t.Parallel()

	allowed := collectAllowedEndpointHosts(DefaultEndpoints())
	for _, good := range []string{
		"https://id.zalo.me/account/checksession?continue=https%3A%2F%2Fchat.zalo.me%2Findex.html",
		"https://jr.zaloapp.com/jr/pushsession?code=abc",
		"https://chat.zalo.me/index.html",
		"https://zalo.me/",
	} {
		u, err := url.Parse(good)
		if err != nil {
			t.Fatalf("parse %q: %v", good, err)
		}
		if err := validateCheckSessionURL(u, allowed); err != nil {
			t.Fatalf("validateCheckSessionURL(%q) unexpectedly failed: %v", good, err)
		}
	}

	for _, bad := range []string{
		"http://jr.zaloapp.com/jr/pushsession",
		"https://jr.zaloapp.com:8443/jr/pushsession",
		"https://zaloapp.com/auth",
		"https://cdn.zaloapp.com/static",
		"https://user:pass@jr.zaloapp.com/jr/pushsession",
		"https://evil.example/steal",
		"https://jr.zaloapp.com.evil.example/steal",
		"https://zalo.me.attacker.tld/",
	} {
		u, err := url.Parse(bad)
		if err != nil {
			t.Fatalf("parse %q: %v", bad, err)
		}
		if err := validateCheckSessionURL(u, allowed); err == nil {
			t.Fatalf("validateCheckSessionURL(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestCookiesEqualAndRenewSession(t *testing.T) {
	t.Parallel()

	a := []CookieRecord{
		{Name: "zpw_sek", Value: "v1", Domain: ".zalo.me", Path: "/", Secure: true},
		{Name: "zpsid", Value: "s1", Domain: ".zalo.me", Path: "", Secure: false},
	}
	b := []CookieRecord{
		{Name: "zpsid", Value: "s1", Domain: ".ZALO.ME", Path: "/", Secure: false},
		{Name: "zpw_sek", Value: "v1", Domain: ".zalo.me", Path: "/", Secure: true},
	}
	if !CookiesEqual(a, b) {
		t.Fatal("expected CookiesEqual to match regardless of order/case/default path")
	}
	b[0].Value = "s2"
	if CookiesEqual(a, b) {
		t.Fatal("expected CookiesEqual to detect changed cookie value")
	}

	// Missing ZpwKT or missing aext -> ErrRenewNotApplicable
	if _, err := RenewSession(t.Context(), http.DefaultClient, PersistedSession{}); !errors.Is(err, ErrRenewNotApplicable) {
		t.Fatalf("expected ErrRenewNotApplicable without zpw_kt, got %v", err)
	}
	if _, err := RenewSession(t.Context(), http.DefaultClient, PersistedSession{ZpwKT: "kt-1"}); !errors.Is(err, ErrRenewNotApplicable) {
		t.Fatalf("expected ErrRenewNotApplicable without aext, got %v", err)
	}

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	newEnk := base64.StdEncoding.EncodeToString([]byte("fedcba9876543210fedcba9876543210"))
	var mode atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/exta/rnw" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		switch mode.Load() {
		case 0:
			// Success with encrypted inner envelope
			inner, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"zpw_sek": newEnk,
					"zpw_kt":  "kt-new",
					"end_ts":  1790000000000,
				},
			})
			enc, _ := crypto.EncryptSessionPayload(zpwEnk, inner)
			out, _ := json.Marshal(map[string]any{"error_code": 0, "data": enc})
			_, _ = w.Write(out)
		case 1:
			// error_code 266 -> SkippedCode266 without error
			_, _ = w.Write([]byte(`{"error_code":266,"error_message":"not needed","data":null}`))
		case 2:
			// error_code 600 -> ErrSessionExpired
			_, _ = w.Write([]byte(`{"error_code":600,"error_message":"expired","data":null}`))
		case 3:
			// HTTP 401 -> ErrSessionExpired
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()

	sess := PersistedSession{
		IMEI:         "imei-rnw",
		ZpwEnk:       zpwEnk,
		ZpwKT:        "kt-old",
		AuthEndTS:    1750000000,
		ServiceMapV3: map[string][]string{"aext": {srv.URL}},
	}

	res, err := RenewSession(t.Context(), srv.Client(), sess)
	if err != nil {
		t.Fatalf("RenewSession success failed: %v", err)
	}
	if res.SkippedCode266 || res.ZpwEnk != newEnk || res.ZpwKT != "kt-new" || res.AuthEndTS != 1790000000 {
		t.Fatalf("unexpected RenewResult: %+v", res)
	}

	mode.Store(1)
	res266, err := RenewSession(t.Context(), srv.Client(), sess)
	if err != nil || !res266.SkippedCode266 {
		t.Fatalf("expected SkippedCode266=true, err=nil; got (%+v, %v)", res266, err)
	}

	mode.Store(2)
	if _, err := RenewSession(t.Context(), srv.Client(), sess); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired on error_code 600, got %v", err)
	}

	mode.Store(3)
	if _, err := RenewSession(t.Context(), srv.Client(), sess); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired on HTTP 401, got %v", err)
	}
}
