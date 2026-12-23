package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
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

func mustProxyTestCert(t *testing.T, dnsNames ...string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("X509KeyPair: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return tlsCert, pool
}

func TestMediaProxySignerAndVerification(t *testing.T) {
	t.Parallel()

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	signer, err := NewMediaProxySigner(key)
	if err != nil {
		t.Fatalf("NewMediaProxySigner: %v", err)
	}

	now := time.Unix(1750000000, 0).UTC()
	signer.SetNowFunc(func() time.Time { return now })

	if got := signer.SignURL("acct-1", "http://cdn.example.com/a.png", false); got != "" {
		t.Fatalf("http URL must not be signed, got %q", got)
	}
	if got := signer.SignURL("acct-1", "https://user:pass@cdn.example.com/a.png", false); got != "" {
		t.Fatalf("userinfo URL must not be signed, got %q", got)
	}

	signed := signer.SignURL("acct-1", "https://cdn.example.com/photo.png", false)
	if !strings.HasPrefix(signed, "/api/v1/zalo/accounts/acct-1/media/proxy?token=") {
		t.Fatalf("unexpected signed URL %q", signed)
	}

	// Deterministic 5-minute bucket keeps URLs cacheable across repeated reloads within the same window.
	signer.SetNowFunc(func() time.Time { return now.Add(30 * time.Second) })
	signedSameBucket := signer.SignURL("acct-1", "https://cdn.example.com/photo.png", false)
	if signedSameBucket != signed {
		t.Fatalf("expected deterministic bucketed URL within 5m window, got %q != %q", signedSameBucket, signed)
	}
	signer.SetNowFunc(func() time.Time { return now })

	_, tok, _ := strings.Cut(signed, "token=")
	payload, err := signer.VerifyToken(tok, "acct-1")
	if err != nil {
		t.Fatalf("VerifyToken valid: %v", err)
	}
	if payload.AID != "acct-1" || payload.URL != "https://cdn.example.com/photo.png" || payload.DL {
		t.Fatalf("unexpected payload: %+v", payload)
	}

	// Cross-account rejected.
	if _, err := signer.VerifyToken(tok, "acct-2"); !errors.Is(err, ErrMediaTokenInvalid) {
		t.Fatalf("cross-account VerifyToken err = %v, want ErrMediaTokenInvalid", err)
	}

	// Tampered token rejected.
	tampered := tok[:len(tok)-2] + "AA"
	if _, err := signer.VerifyToken(tampered, "acct-1"); !errors.Is(err, ErrMediaTokenInvalid) {
		t.Fatalf("tampered VerifyToken err = %v, want ErrMediaTokenInvalid", err)
	}

	// Expired after 15m TTL.
	signer.SetNowFunc(func() time.Time { return now.Add(16 * time.Minute) })
	if _, err := signer.VerifyToken(tok, "acct-1"); !errors.Is(err, ErrMediaTokenExpired) {
		t.Fatalf("expired VerifyToken err = %v, want ErrMediaTokenExpired", err)
	}

	// UnwrapProxyURL with checkExpiry=false recovers target for resigning.
	target, dl, ok := signer.UnwrapProxyURL(signed, "acct-1", false)
	if !ok || dl || target != "https://cdn.example.com/photo.png" {
		t.Fatalf("UnwrapProxyURL expired resign failed: target=%q dl=%v ok=%v", target, dl, ok)
	}
}

func TestMediaProxyHTTPStreamingRangeSSRFAndResign(t *testing.T) {
	t.Parallel()

	pngBytes := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}, []byte("IHDR-PNG-DATA-PAYLOAD")...)
	jpgBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}, []byte("JPEG-DATA-PAYLOAD")...)
	jxlBytes := append([]byte{0xFF, 0x0A, 0xFA, 0x27, 0x10, 0x00, 0x00, 0x00}, []byte("JXL-DATA-PAYLOAD")...)
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	pdfBytes := []byte("%PDF-1.7\n1 0 obj\n<<>>\nendobj\n")

	cert, pool := mustProxyTestCert(t, "cdn.zadn.vn")
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/photo.png":
			w.Header().Set("Accept-Ranges", "bytes")
			if rng := r.Header.Get("Range"); rng != "" {
				w.Header().Set("Content-Range", "bytes 0-7/"+strconv.Itoa(len(pngBytes)))
				w.Header().Set("Content-Length", "8")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(pngBytes[:8])
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", strconv.Itoa(len(pngBytes)))
			_, _ = w.Write(pngBytes)
		case "/avatar.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Content-Length", strconv.Itoa(len(jpgBytes)))
			_, _ = w.Write(jpgBytes)
		case "/avatar.jxl", "/jxl-only.jxl":
			w.Header().Set("Content-Type", "image/jxl")
			w.Header().Set("Content-Length", strconv.Itoa(len(jxlBytes)))
			_, _ = w.Write(jxlBytes)
		case "/vector.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write(svgBytes)
		case "/doc.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write(pdfBytes)
		case "/redirect-ssrf":
			http.Redirect(w, r, "https://metadata.internal/latest", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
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
		LookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			if host == "cdn.zadn.vn" {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "proxy.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 55)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	authSvc, err := auth.NewService(t.Context(), db, auth.Options{RequireSetupCode: false, SetupOutput: io.Discard})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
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
	t.Cleanup(ts.Close)

	// Setup admin & get cookie.
	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	acctA := uuid.NewV7().String()
	acctB := uuid.NewV7().String()
	now := time.Now().Unix()
	for _, aid := range []string{acctA, acctB} {
		if _, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
			VALUES (?, 'Acct', 'imei', 'ua', ?, ?)
		`, aid, now, now); err != nil {
			t.Fatalf("seed account: %v", err)
		}
	}

	getProxy := func(urlPath string, withCookie bool, rangeHdr string) *http.Response {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+urlPath, nil)
		if withCookie {
			req.AddCookie(cookie)
		}
		if rangeHdr != "" {
			req.Header.Set("Range", rangeHdr)
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", urlPath, err)
		}
		return resp
	}

	// 1. Safe inline PNG streaming.
	pngProxy := srv.mediaSigner.SignURL(acctA, "https://cdn.zadn.vn/photo.png", false)
	resp := getProxy(pngProxy, false, "")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated proxy status=%d, want 401", resp.StatusCode)
	}

	resp = getProxy(pngProxy, true, "")
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, pngBytes) {
		t.Fatalf("PNG stream failed: status=%d len=%d", resp.StatusCode, len(body))
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("Cache-Control") != "private, max-age=600, immutable" ||
		resp.Header.Get("Accept-Ranges") != "bytes" ||
		resp.Header.Get("Content-Type") != "image/png" ||
		resp.Header.Get("Content-Disposition") != "" {
		t.Fatalf("unexpected PNG headers: %+v", resp.Header)
	}

	// 2. HTTP 206 Partial Content Range streaming.
	resp = getProxy(pngProxy, true, "bytes=0-7")
	part, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(part, pngBytes[:8]) {
		t.Fatalf("range stream failed: status=%d part=%q", resp.StatusCode, part)
	}
	if resp.Header.Get("Content-Range") == "" {
		t.Fatalf("missing Content-Range header on 206 response")
	}

	// 3. Risky MIME (SVG & PDF) MUST force attachment + sandbox CSP.
	for _, tc := range []struct {
		path string
		mime string
	}{
		{"https://cdn.zadn.vn/vector.svg", "image/svg+xml"},
		{"https://cdn.zadn.vn/doc.pdf", "application/pdf"},
	} {
		u := srv.mediaSigner.SignURL(acctA, tc.path, false)
		r := getProxy(u, true, "")
		_, _ = io.ReadAll(r.Body)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("%s status=%d, want 200", tc.path, r.StatusCode)
		}
		if !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment;") {
			t.Fatalf("%s missing attachment disposition: %q", tc.path, r.Header.Get("Content-Disposition"))
		}
		if r.Header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
			t.Fatalf("%s missing sandbox CSP: %q", tc.path, r.Header.Get("Content-Security-Policy"))
		}
	}

	// 4. Cross-account & tampered token rejection (403).
	_, tok, _ := strings.Cut(pngProxy, "token=")
	crossResp := getProxy("/api/v1/zalo/accounts/"+acctB+"/media/proxy?token="+tok, true, "")
	_ = crossResp.Body.Close()
	if crossResp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-account proxy status=%d, want 403", crossResp.StatusCode)
	}
	tamperResp := getProxy(pngProxy+"tamper", true, "")
	_ = tamperResp.Body.Close()
	if tamperResp.StatusCode != http.StatusForbidden {
		t.Fatalf("tampered proxy status=%d, want 403", tamperResp.StatusCode)
	}

	// 5. SSRF private literal & SSRF redirect targets blocked cleanly.
	for _, literalEvil := range []string{
		"https://[::ffff:127.0.0.1]/secret.png",
		"https://169.254.169.254/latest/meta-data/",
	} {
		if signed := srv.mediaSigner.SignURL(acctA, literalEvil, false); signed != "" {
			t.Fatalf("SignURL unexpectedly signed literal SSRF URL %q -> %q", literalEvil, signed)
		}
		// Forge a valid-HMAC token wrapping the unsafe IP literal to verify VerifyToken/FetchStream defense-in-depth.
		rawPayload, _ := json.Marshal(MediaProxyPayload{
			AID: acctA,
			URL: literalEvil,
			Exp: time.Now().UTC().Add(5 * time.Minute).Unix(),
		})
		pB64 := base64.RawURLEncoding.EncodeToString(rawPayload)
		forgedTok := pB64 + "." + base64.RawURLEncoding.EncodeToString(srv.mediaSigner.computeMAC(pB64))
		ssrfResp := getProxy("/api/v1/zalo/accounts/"+acctA+"/media/proxy?token="+forgedTok, true, "")
		_ = ssrfResp.Body.Close()
		if ssrfResp.StatusCode != http.StatusForbidden {
			t.Fatalf("forged SSRF literal %q status=%d, want 403", literalEvil, ssrfResp.StatusCode)
		}
	}
	redirProxy := srv.mediaSigner.SignURL(acctA, "https://cdn.zadn.vn/redirect-ssrf", false)
	if redirProxy == "" {
		t.Fatal("expected public HTTPS URL with redirect-ssrf path to sign")
	}
	ssrfRedirResp := getProxy(redirProxy, true, "")
	_ = ssrfRedirResp.Body.Close()
	if ssrfRedirResp.StatusCode != http.StatusForbidden {
		t.Fatalf("SSRF redirect status=%d, want 403", ssrfRedirResp.StatusCode)
	}

	// 6. Expired token rejected (403) then recovered via POST /media/resign.
	baseNow := time.Now().UTC()
	srv.mediaSigner.SetNowFunc(func() time.Time { return baseNow.Add(-30 * time.Minute) })
	expiredProxy := srv.mediaSigner.SignURL(acctA, "https://cdn.zadn.vn/photo.png", true)
	srv.mediaSigner.SetNowFunc(time.Now)

	expResp := getProxy(expiredProxy, true, "")
	_ = expResp.Body.Close()
	if expResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expired token proxy status=%d, want 403", expResp.StatusCode)
	}

	resignBody, _ := json.Marshal(map[string]any{
		"urls": []string{expiredProxy, pngProxy},
	})
	resignReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost,
		ts.URL+"/api/v1/zalo/accounts/"+acctA+"/media/resign", bytes.NewReader(resignBody))
	resignReq.Header.Set("Content-Type", "application/json")
	resignReq.AddCookie(cookie)
	resignResp, err := ts.Client().Do(resignReq)
	if err != nil {
		t.Fatalf("POST resign: %v", err)
	}
	resignBodyBytes, _ := io.ReadAll(resignResp.Body)
	_ = resignResp.Body.Close()
	var resignOut struct {
		URLs map[string]string `json:"urls"`
	}
	_ = json.Unmarshal(resignBodyBytes, &resignOut)
	if resignResp.StatusCode != http.StatusOK || resignOut.URLs[expiredProxy] == "" {
		t.Fatalf("resign failed: status=%d out=%+v", resignResp.StatusCode, resignOut)
	}

	// Resigned URL with dl=true now streams with Content-Disposition: attachment.
	freshResp := getProxy(resignOut.URLs[expiredProxy], true, "")
	freshBytes, _ := io.ReadAll(freshResp.Body)
	_ = freshResp.Body.Close()
	if freshResp.StatusCode != http.StatusOK || !bytes.Equal(freshBytes, pngBytes) {
		t.Fatalf("resigned stream failed: status=%d", freshResp.StatusCode)
	}
	if !strings.HasPrefix(freshResp.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("resigned dl=true missing attachment header: %q", freshResp.Header.Get("Content-Disposition"))
	}

	// 7. Zalo .jxl avatars rewrite transparently to .jpg sibling for browsers without image/jxl Accept,
	//    and serve native image/jxl when Accept includes image/jxl or when .jpg sibling is absent.
	jxlProxy := srv.mediaSigner.SignURL(acctA, "https://cdn.zadn.vn/avatar.jxl", false)
	reqChrome, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+jxlProxy, nil)
	reqChrome.AddCookie(cookie)
	reqChrome.Header.Set("Accept", "image/avif,image/webp,image/png,*/*")
	respChrome, err := ts.Client().Do(reqChrome)
	if err != nil {
		t.Fatalf("GET jxl (chrome accept): %v", err)
	}
	chromeBody, _ := io.ReadAll(respChrome.Body)
	_ = respChrome.Body.Close()
	if respChrome.StatusCode != http.StatusOK || respChrome.Header.Get("Content-Type") != "image/jpeg" || !bytes.Equal(chromeBody, jpgBytes) {
		t.Fatalf("expected .jxl->.jpg sibling rewrite: status=%d ct=%q len=%d", respChrome.StatusCode, respChrome.Header.Get("Content-Type"), len(chromeBody))
	}

	reqJXL, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+jxlProxy, nil)
	reqJXL.AddCookie(cookie)
	reqJXL.Header.Set("Accept", "image/jxl,image/webp,*/*")
	respJXL, err := ts.Client().Do(reqJXL)
	if err != nil {
		t.Fatalf("GET jxl (native jxl accept): %v", err)
	}
	jxlBody, _ := io.ReadAll(respJXL.Body)
	_ = respJXL.Body.Close()
	if respJXL.StatusCode != http.StatusOK || respJXL.Header.Get("Content-Type") != "image/jxl" || !bytes.Equal(jxlBody, jxlBytes) {
		t.Fatalf("expected native image/jxl: status=%d ct=%q len=%d", respJXL.StatusCode, respJXL.Header.Get("Content-Type"), len(jxlBody))
	}

	jxlOnlyProxy := srv.mediaSigner.SignURL(acctA, "https://cdn.zadn.vn/jxl-only.jxl", false)
	respFallback := getProxy(jxlOnlyProxy, true, "")
	fbBody, _ := io.ReadAll(respFallback.Body)
	_ = respFallback.Body.Close()
	if respFallback.StatusCode != http.StatusOK || respFallback.Header.Get("Content-Type") != "image/jxl" || !bytes.Equal(fbBody, jxlBytes) {
		t.Fatalf("expected fallback to original .jxl when .jpg missing: status=%d ct=%q", respFallback.StatusCode, respFallback.Header.Get("Content-Type"))
	}
}
