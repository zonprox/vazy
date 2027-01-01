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
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	"vazy/internal/storage/mediavault"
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

	// Deterministic 1-hour bucket keeps URLs cacheable across repeated reloads within the same window.
	signer.SetNowFunc(func() time.Time { return now.Add(30 * time.Minute) })
	signedSameBucket := signer.SignURL("acct-1", "https://cdn.example.com/photo.png", false)
	if signedSameBucket != signed {
		t.Fatalf("expected deterministic bucketed URL within 1h window, got %q != %q", signedSameBucket, signed)
	}
	signer.SetNowFunc(func() time.Time { return now.Add(61 * time.Minute) })
	signedNextBucket := signer.SignURL("acct-1", "https://cdn.example.com/photo.png", false)
	if signedNextBucket == signed {
		t.Fatalf("expected new signed URL in next 1h bucket, got identical %q", signedNextBucket)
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

	// Expired after 2h TTL.
	signer.SetNowFunc(func() time.Time { return now.Add(2*time.Hour + time.Minute) })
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
		resp.Header.Get("Cache-Control") != "private, max-age=3600, immutable" ||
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
		if r.Header.Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'; sandbox" {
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
	srv.mediaSigner.SetNowFunc(func() time.Time { return baseNow.Add(-3 * time.Hour) })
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

	// 6b. POST /media/resign must NOT act as an arbitrary HTTPS signing oracle:
	// reject unverified arbitrary external URLs, cross-account signed URLs, and other-account DB URLs,
	// while permitting verified raw HTTPS URLs persisted in SQLite for the requested account.
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, display_name, avatar_url, updated_at)
		VALUES (?, 'u-a', 'Alice', 'https://cdn.zadn.vn/photo.png', ?),
		       (?, 'u-b', 'Bob', 'https://cdn.zadn.vn/bob-only.png', ?)
	`, acctA, now, acctB, now); err != nil {
		t.Fatalf("seed contacts for resign check: %v", err)
	}

	postResign := func(acct string, urls []string) *http.Response {
		b, _ := json.Marshal(map[string]any{"urls": urls})
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost,
			ts.URL+"/api/v1/zalo/accounts/"+acct+"/media/resign", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		r, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("POST resign: %v", err)
		}
		return r
	}

	// Arbitrary external URL not in DB -> 403.
	evilResign := postResign(acctA, []string{"https://evil.example/payload.png"})
	_ = evilResign.Body.Close()
	if evilResign.StatusCode != http.StatusForbidden {
		t.Fatalf("arbitrary external URL resign status=%d, want 403", evilResign.StatusCode)
	}

	// Cross-account signed URL (signed for acctB) -> 403 on acctA.
	acctBSigned := srv.mediaSigner.SignURL(acctB, "https://cdn.zadn.vn/bob-only.png", false)
	crossResign := postResign(acctA, []string{acctBSigned})
	_ = crossResign.Body.Close()
	if crossResign.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-account signed URL resign status=%d, want 403", crossResign.StatusCode)
	}

	// Raw URL owned only by acctB -> 403 on acctA.
	otherAcctRawResign := postResign(acctA, []string{"https://cdn.zadn.vn/bob-only.png"})
	_ = otherAcctRawResign.Body.Close()
	if otherAcctRawResign.StatusCode != http.StatusForbidden {
		t.Fatalf("other-account raw DB URL resign status=%d, want 403", otherAcctRawResign.StatusCode)
	}

	// Raw URL persisted in acctA's zalo_contacts -> 200 OK & signed.
	ownedRawResign := postResign(acctA, []string{"https://cdn.zadn.vn/photo.png"})
	var ownedOut struct {
		URLs map[string]string `json:"urls"`
	}
	_ = json.UnmarshalRead(ownedRawResign.Body, &ownedOut)
	_ = ownedRawResign.Body.Close()
	if ownedRawResign.StatusCode != http.StatusOK || ownedOut.URLs["https://cdn.zadn.vn/photo.png"] == "" {
		t.Fatalf("owned raw DB URL resign failed: status=%d out=%+v", ownedRawResign.StatusCode, ownedOut)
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

func TestMediaProxyCacheDynamicConfigureStatsAndFlush(t *testing.T) {
	t.Parallel()

	cache := newMediaProxyCache()
	now := time.Now()
	cache.set("k1", bytes.Repeat([]byte{'a'}, 100), "image/png", now)
	cache.set("k2", bytes.Repeat([]byte{'b'}, 100), "image/png", now.Add(time.Second))

	if _, ok := cache.get("k1", now.Add(2*time.Second)); !ok {
		t.Fatal("expected k1 cache hit")
	}
	if _, ok := cache.get("missing", now.Add(2*time.Second)); ok {
		t.Fatal("expected cache miss")
	}
	st := cache.Stats()
	if !st.Enabled || st.Entries != 2 || st.UsedBytes != 200 || st.Hits != 1 || st.Misses != 1 {
		t.Fatalf("unexpected cache stats: %+v", st)
	}

	// Shrinking maxBytes to 120 must evict oldest (k1) while keeping k2.
	cache.Configure(true, 120, 120, 5*time.Minute)
	if _, ok := cache.get("k1", now.Add(3*time.Second)); ok {
		t.Fatal("expected k1 evicted after shrink")
	}
	if _, ok := cache.get("k2", now.Add(3*time.Second)); !ok {
		t.Fatal("expected k2 retained after shrink")
	}

	// Disabling cache must clear entries.
	cache.Configure(false, 120, 120, 5*time.Minute)
	st = cache.Stats()
	if st.Enabled || st.Entries != 0 || st.UsedBytes != 0 {
		t.Fatalf("expected cleared cache when disabled: %+v", st)
	}

	// Re-enable, populate, and flush.
	cache.Configure(true, 1024, 512, 5*time.Minute)
	cache.set("k3", []byte("hello"), "text/plain", now)
	removed, freed := cache.Flush()
	if removed != 1 || freed != 5 {
		t.Fatalf("Flush() = (%d, %d), want (1, 5)", removed, freed)
	}
}

func TestArchiveFirstMediaProxyStorageAPIAndRecalledViews(t *testing.T) {
	t.Parallel()

	fallbackBytes := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, []byte("CDN-FALLBACK")...)
	cert, pool := mustProxyTestCert(t, "cdn.zadn.vn")
	var cdnHits int
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnHits++
		if r.URL.Path == "/evicted.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(fallbackBytes)
			return
		}
		http.Error(w, "cdn gone", http.StatusGone)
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

	tmpDir := t.TempDir()
	db, err := storage.Open(t.Context(), filepath.Join(tmpDir, "vazy.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 33)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	localBackend, err := mediavault.NewLocalBackend(tmpDir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	t.Cleanup(func() { _ = localBackend.Close() })
	mv, err := mediavault.NewVault(masterKey, localBackend, localBackend.TempDir())
	if err != nil {
		t.Fatalf("mediavault.NewVault: %v", err)
	}

	cacheReg := storage.NewCacheRegistry()
	storageSvc, err := storage.NewStorageService(db, storage.StorageServiceOptions{
		Backend: localBackend,
		Caches:  cacheReg,
	})
	if err != nil {
		t.Fatalf("NewStorageService: %v", err)
	}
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
		DB:             db,
		Auth:           authSvc,
		PolicyEng:      policyEng,
		Approvals:      appQ,
		Tasks:          taskSvc,
		Agent:          agent,
		Registry:       reg,
		WSHub:          wsHub,
		Fetcher:        fetcher,
		MediaVault:     mv,
		StorageService: storageSvc,
		CacheRegistry:  cacheReg,
		StaticFS:       fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html><body></body></html>`)}},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})

	cookie := setupAuthedTestSession(t, ts.URL)

	acctA := uuid.NewV7().String()
	acctB := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	for i, aid := range []string{acctA, acctB} {
		_, err := db.SQL().ExecContext(t.Context(), `
			INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
			VALUES (?, ?, 'Main', 'imei', 'ua', 'connected', ?, ?)
		`, aid, "self-"+strconv.Itoa(i), now, now)
		if err != nil {
			t.Fatalf("seed account: %v", err)
		}
	}

	// Seal an MP4-like payload and an SVG payload into MediaVault.
	archivedImg := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	sealedImg, err := mv.SealStream(t.Context(), acctA, bytes.NewReader(archivedImg))
	if err != nil {
		t.Fatalf("SealStream img: %v", err)
	}
	blobImgID := uuid.NewV7().String()
	_, err = db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type, byte_size,
			storage_backend, storage_key, status, pinned_recall, created_at, last_accessed_at, expires_at
		) VALUES (?, ?, ?, 'hash-img', 'https://cdn.zadn.vn/recalled.png', 'image', 'image/png', ?, 'local', ?, 'stored', 1, ?, ?, 0)
	`, blobImgID, acctA, sealedImg.SHA256, sealedImg.PlaintextSize, sealedImg.StorageKey, now, now)
	if err != nil {
		t.Fatalf("insert media_blob img: %v", err)
	}

	svgPayload := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	sealedSVG, err := mv.SealStream(t.Context(), acctA, bytes.NewReader(svgPayload))
	if err != nil {
		t.Fatalf("SealStream svg: %v", err)
	}
	blobSVGID := uuid.NewV7().String()
	_, err = db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type, byte_size,
			storage_backend, storage_key, status, pinned_recall, created_at, last_accessed_at, expires_at
		) VALUES (?, ?, ?, 'hash-svg', 'https://cdn.zadn.vn/icon.svg', 'file', 'image/svg+xml', ?, 'local', ?, 'stored', 0, ?, ?, 0)
	`, blobSVGID, acctA, sealedSVG.SHA256, sealedSVG.PlaintextSize, sealedSVG.StorageKey, now, now)
	if err != nil {
		t.Fatalf("insert media_blob svg: %v", err)
	}

	// Global sticker + static sticker blobs.
	animStk := []byte("ANIMATED-STICKER-DATA")
	staticStk := []byte("STATIC-STICKER-DATA")
	sealedAnimStk, _ := mv.SealStream(t.Context(), "", bytes.NewReader(animStk))
	sealedStaticStk, _ := mv.SealStream(t.Context(), "", bytes.NewReader(staticStk))
	blobStkID := uuid.NewV7().String()
	blobStaticStkID := uuid.NewV7().String()
	_, _ = db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type, byte_size,
			storage_backend, storage_key, status, pinned_recall, created_at
		) VALUES
			(?, '', ?, 'hash-stk', 'https://cdn.zadn.vn/stk.png', 'sticker', 'image/png', ?, 'local', ?, 'stored', 0, ?),
			(?, '', ?, 'hash-stk', 'https://cdn.zadn.vn/stk.png', 'sticker_static', 'image/png', ?, 'local', ?, 'stored', 0, ?)
	`, blobStkID, sealedAnimStk.SHA256, sealedAnimStk.PlaintextSize, sealedAnimStk.StorageKey, now,
		blobStaticStkID, sealedStaticStk.SHA256, sealedStaticStk.PlaintextSize, sealedStaticStk.StorageKey, now)

	// Seed recalled message + conversation + message_media link.
	msgID := uuid.NewV7().String()
	attsJSON := `[{"kind":"image","url":"https://cdn.zadn.vn/recalled.png"}]`
	_, _ = db.SQL().ExecContext(t.Context(), `
		INSERT INTO messages (
			id, account_id, thread_id, zalo_msg_id, cli_msg_id, sender_uid, sender_name,
			msg_type, content_text, attachments_json, is_self, sent_at, created_at,
			is_recalled, recalled_at, recalled_by, recall_preserved
		) VALUES (?, ?, 'partner-1', 'z-rec-1', 'c-rec-1', 'partner-1', 'Bob', 'webchat', 'Secret recalled text', ?, 0, ?, ?, 1, ?, 'partner-1', 1)
	`, msgID, acctA, attsJSON, now*1000, now, now*1000+500)
	_, _ = db.SQL().ExecContext(t.Context(), `
		INSERT INTO message_media (message_id, account_id, attachment_index, role, blob_id)
		VALUES (?, ?, 0, 'primary', ?)
	`, msgID, acctA, blobImgID)
	_, _ = db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_conversations (account_id, thread_id, thread_type, display_name, last_msg_id, last_msg_preview, last_msg_at, last_message_recalled, updated_at)
		VALUES (?, 'partner-1', 'user', 'Bob', 'z-rec-1', 'Secret recalled text', ?, 1, ?)
	`, acctA, now*1000, now)

	// 1. Archive-first serving (full + 206 Range + zero CDN hits).
	signedImg := srv.mediaSigner.SignURLWithOptions(acctA, "https://cdn.zadn.vn/recalled.png", blobImgID, "", false, 0)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+signedImg, nil)
	req.AddCookie(cookie)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("GET archived img: %v", err)
	}
	gotBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(gotBody, archivedImg) {
		t.Fatalf("archived serve failed: status=%d body=%q", resp.StatusCode, gotBody)
	}
	if cdnHits != 0 {
		t.Fatalf("expected 0 CDN hits when served from archive, got %d", cdnHits)
	}

	reqRange, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+signedImg, nil)
	reqRange.AddCookie(cookie)
	reqRange.Header.Set("Range", "bytes=10-15")
	respRange, err := ts.Client().Do(reqRange)
	if err != nil {
		t.Fatalf("GET archived range: %v", err)
	}
	partBody, _ := io.ReadAll(respRange.Body)
	_ = respRange.Body.Close()
	if respRange.StatusCode != http.StatusPartialContent || string(partBody) != "ABCDEF" ||
		respRange.Header.Get("Content-Range") != "bytes 10-15/36" {
		t.Fatalf("archived range failed: status=%d cr=%q body=%q", respRange.StatusCode, respRange.Header.Get("Content-Range"), partBody)
	}

	// 2. Risky MIME from archive enforces attachment + sandbox CSP.
	signedSVG := srv.mediaSigner.SignURLWithOptions(acctA, "https://cdn.zadn.vn/icon.svg", blobSVGID, "", false, 0)
	reqSVG, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+signedSVG, nil)
	reqSVG.AddCookie(cookie)
	respSVG, _ := ts.Client().Do(reqSVG)
	_ = respSVG.Body.Close()
	if respSVG.StatusCode != http.StatusOK || !strings.HasPrefix(respSVG.Header.Get("Content-Disposition"), "attachment;") ||
		respSVG.Header.Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'; sandbox" {
		t.Fatalf("archived risky MIME headers wrong: status=%d disp=%q csp=%q",
			respSVG.StatusCode, respSVG.Header.Get("Content-Disposition"), respSVG.Header.Get("Content-Security-Policy"))
	}

	// 3. Global sticker serves animated vs ?static=1 via StaticBlobID across any account, and resign preserves both IDs.
	signedStk := srv.mediaSigner.SignURLWithOptions(acctB, "https://cdn.zadn.vn/stk.png", blobStkID, blobStaticStkID, false, 120)
	reqStatic, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+signedStk+"&static=1", nil)
	reqStatic.AddCookie(cookie)
	respStatic, _ := ts.Client().Do(reqStatic)
	staticData, _ := io.ReadAll(respStatic.Body)
	_ = respStatic.Body.Close()
	if respStatic.StatusCode != http.StatusOK || !bytes.Equal(staticData, staticStk) {
		t.Fatalf("global static sticker failed: status=%d body=%q", respStatic.StatusCode, staticData)
	}

	resignResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctB+"/media/resign", cookie,
		`{"urls":["`+signedStk+`"]}`)
	var resignBody struct {
		URLs map[string]string `json:"urls"`
	}
	_ = json.UnmarshalRead(resignResp.Body, &resignBody)
	_ = resignResp.Body.Close()
	pResigned, ok := srv.mediaSigner.UnwrapProxyPayload(resignBody.URLs[signedStk], acctB, true)
	if !ok || pResigned.BlobID != blobStkID || pResigned.StaticBlobID != blobStaticStkID {
		t.Fatalf("resign dropped BlobID/StaticBlobID: ok=%v payload=%+v", ok, pResigned)
	}

	// 4. ErrBlobNotFound fallback marks blob 'evicted' and streams from CDN.
	evictImg := []byte("WILL-BE-DELETED")
	sealedEvict, _ := mv.SealStream(t.Context(), acctA, bytes.NewReader(evictImg))
	blobEvictID := uuid.NewV7().String()
	_, _ = db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs (
			id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type, byte_size,
			storage_backend, storage_key, status, pinned_recall, created_at
		) VALUES (?, ?, ?, 'hash-evict', 'https://cdn.zadn.vn/evicted.png', 'image', 'image/png', ?, 'local', ?, 'stored', 0, ?)
	`, blobEvictID, acctA, sealedEvict.SHA256, sealedEvict.PlaintextSize, sealedEvict.StorageKey, now)
	_ = localBackend.Delete(t.Context(), sealedEvict.StorageKey)

	signedEvict := srv.mediaSigner.SignURLWithOptions(acctA, "https://cdn.zadn.vn/evicted.png", blobEvictID, "", false, 0)
	reqEvict, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+signedEvict, nil)
	reqEvict.AddCookie(cookie)
	respEvict, _ := ts.Client().Do(reqEvict)
	evictData, _ := io.ReadAll(respEvict.Body)
	_ = respEvict.Body.Close()
	if respEvict.StatusCode != http.StatusOK || !bytes.Equal(evictData, fallbackBytes) {
		t.Fatalf("ErrBlobNotFound fallback failed: status=%d body=%q", respEvict.StatusCode, evictData)
	}
	var postEvictStatus string
	_ = db.SQL().QueryRowContext(t.Context(), `SELECT status FROM media_blobs WHERE id = ?`, blobEvictID).Scan(&postEvictStatus)
	if postEvictStatus != "evicted" {
		t.Fatalf("expected blob marked 'evicted' after ErrBlobNotFound, got %q", postEvictStatus)
	}

	// 5. Storage REST API validation, update, cleanup, and recalled messages endpoint.
	badStorageResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/storage", cookie, `{"ram_cache_max_mb":2}`)
	_ = badStorageResp.Body.Close()
	if badStorageResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid storage settings status=%d, want 400", badStorageResp.StatusCode)
	}

	goodStorageResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/storage", cookie,
		`{"ram_cache_enabled":true,"ram_cache_max_mb":64,"anti_recall":{"enabled":true,"archive_media":true,"notify_via_bot":true}}`)
	_ = goodStorageResp.Body.Close()
	if goodStorageResp.StatusCode != http.StatusOK {
		t.Fatalf("valid storage settings status=%d, want 200", goodStorageResp.StatusCode)
	}
	if srv.mediaCache.Stats().MaxBytes != 64<<20 {
		t.Fatalf("expected live mediaCache MaxBytes=64MiB, got %d", srv.mediaCache.Stats().MaxBytes)
	}

	dryCleanupResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/settings/storage/cleanup", cookie,
		`{"categories":["ram_cache","images"],"dry_run":true}`)
	_ = dryCleanupResp.Body.Close()
	if dryCleanupResp.StatusCode != http.StatusOK {
		t.Fatalf("dry cleanup status=%d, want 200", dryCleanupResp.StatusCode)
	}

	recResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/recalled?account_id="+acctA, cookie, "")
	var recPayload struct {
		Messages []struct {
			ID              string `json:"id"`
			IsRecalled      bool   `json:"is_recalled"`
			RecalledAt      int64  `json:"recalled_at"`
			RecalledBy      string `json:"recalled_by"`
			RecallPreserved bool   `json:"recall_preserved"`
			Attachments     []struct {
				URL           string `json:"url"`
				ArchiveStatus string `json:"archive_status"`
			} `json:"attachments"`
		} `json:"messages"`
	}
	_ = json.UnmarshalRead(recResp.Body, &recPayload)
	_ = recResp.Body.Close()
	if recResp.StatusCode != http.StatusOK || len(recPayload.Messages) != 1 {
		t.Fatalf("GET /api/v1/inbox/recalled failed: status=%d len=%d", recResp.StatusCode, len(recPayload.Messages))
	}
	rm := recPayload.Messages[0]
	if !rm.IsRecalled || rm.RecalledAt == 0 || rm.RecalledBy != "partner-1" || !rm.RecallPreserved ||
		len(rm.Attachments) != 1 || rm.Attachments[0].ArchiveStatus != "stored" {
		t.Fatalf("unexpected recalled message DTO: %+v", rm)
	}
	pRec, ok := srv.mediaSigner.UnwrapProxyPayload(rm.Attachments[0].URL, acctA, true)
	if !ok || pRec.BlobID != blobImgID {
		t.Fatalf("expected recalled attachment URL to carry BlobID=%s, got ok=%v payload=%+v", blobImgID, ok, pRec)
	}

	// 6. PreserveRecalled toggles thread preview masking on /api/v1/inbox/threads.
	maskResp := doAuthedJSON(t, http.MethodPut, ts.URL+"/api/v1/settings/chat", cookie, `{"preserve_recalled":false}`)
	_ = maskResp.Body.Close()
	threadsResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/inbox/threads?account_id="+acctA, cookie, "")
	var thPayload struct {
		Threads []struct {
			ThreadID            string `json:"thread_id"`
			LastMessage         string `json:"last_message"`
			LastMessageRecalled bool   `json:"last_message_recalled"`
		} `json:"threads"`
	}
	_ = json.UnmarshalRead(threadsResp.Body, &thPayload)
	_ = threadsResp.Body.Close()
	if len(thPayload.Threads) != 1 || !thPayload.Threads[0].LastMessageRecalled || thPayload.Threads[0].LastMessage != "" {
		t.Fatalf("expected masked preview with last_message_recalled=true when preserve_recalled=false, got %+v", thPayload.Threads)
	}

	// 7. POST /media/resign with msg_id upgrades an unarchived proxy URL in req.URLs to carry stored BlobID.
	legacyProxyURL := srv.mediaSigner.SignURL(acctA, "https://cdn.zadn.vn/recalled.png", false)
	upgradeResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctA+"/media/resign", cookie,
		`{"msg_id":"`+msgID+`","urls":["`+legacyProxyURL+`"]}`)
	var upgradeBody struct {
		URLs map[string]string `json:"urls"`
	}
	_ = json.UnmarshalRead(upgradeResp.Body, &upgradeBody)
	_ = upgradeResp.Body.Close()
	pUpgraded, ok := srv.mediaSigner.UnwrapProxyPayload(upgradeBody.URLs[legacyProxyURL], acctA, true)
	if !ok || pUpgraded.BlobID != blobImgID {
		t.Fatalf("expected resign with msg_id to upgrade legacy proxy URL with BlobID=%s, got ok=%v payload=%+v", blobImgID, ok, pUpgraded)
	}

	// 8. Stable archived blob route: GET /api/v1/zalo/accounts/{id}/media/blob/{blob_id}.
	blobPath := "/api/v1/zalo/accounts/" + acctA + "/media/blob/" + blobImgID
	unauthBlobReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+blobPath, nil)
	unauthBlobResp, err := ts.Client().Do(unauthBlobReq)
	if err != nil {
		t.Fatalf("GET unauth blob: %v", err)
	}
	_ = unauthBlobResp.Body.Close()
	if unauthBlobResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth blob status=%d, want 401", unauthBlobResp.StatusCode)
	}

	// Cross-account access to acctA's private blob MUST be rejected with 404.
	crossBlobResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctB+"/media/blob/"+blobImgID, cookie, "")
	_ = crossBlobResp.Body.Close()
	if crossBlobResp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-account blob status=%d, want 404", crossBlobResp.StatusCode)
	}

	// Valid blob fetch serves immutable 86400s Cache-Control + ETag, and If-None-Match returns 304.
	blobResp := doAuthedJSON(t, http.MethodGet, ts.URL+blobPath, cookie, "")
	blobBytes, _ := io.ReadAll(blobResp.Body)
	_ = blobResp.Body.Close()
	wantETag := `"` + sealedImg.SHA256 + `"`
	if blobResp.StatusCode != http.StatusOK || !bytes.Equal(blobBytes, archivedImg) ||
		blobResp.Header.Get("Cache-Control") != "private, max-age=86400, immutable" ||
		blobResp.Header.Get("ETag") != wantETag {
		t.Fatalf("GET blob unexpected response: status=%d cc=%q etag=%q body=%q",
			blobResp.StatusCode, blobResp.Header.Get("Cache-Control"), blobResp.Header.Get("ETag"), blobBytes)
	}

	req304, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+blobPath, nil)
	req304.AddCookie(cookie)
	req304.Header.Set("If-None-Match", wantETag)
	resp304, err := ts.Client().Do(req304)
	if err != nil {
		t.Fatalf("GET blob 304: %v", err)
	}
	_ = resp304.Body.Close()
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("GET blob If-None-Match status=%d, want 304", resp304.StatusCode)
	}

	// Range request on blob route returns 206 Partial Content.
	reqBlobRange, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+blobPath, nil)
	reqBlobRange.AddCookie(cookie)
	reqBlobRange.Header.Set("Range", "bytes=10-15")
	respBlobRange, err := ts.Client().Do(reqBlobRange)
	if err != nil {
		t.Fatalf("GET blob range: %v", err)
	}
	blobRangeBytes, _ := io.ReadAll(respBlobRange.Body)
	_ = respBlobRange.Body.Close()
	if respBlobRange.StatusCode != http.StatusPartialContent || string(blobRangeBytes) != "ABCDEF" ||
		respBlobRange.Header.Get("Content-Range") != "bytes 10-15/36" {
		t.Fatalf("GET blob range failed: status=%d cr=%q body=%q",
			respBlobRange.StatusCode, respBlobRange.Header.Get("Content-Range"), blobRangeBytes)
	}

	// Risky MIME on blob route enforces attachment + sandbox CSP.
	svgBlobResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctA+"/media/blob/"+blobSVGID, cookie, "")
	_ = svgBlobResp.Body.Close()
	if svgBlobResp.StatusCode != http.StatusOK ||
		!strings.HasPrefix(svgBlobResp.Header.Get("Content-Disposition"), "attachment;") ||
		svgBlobResp.Header.Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'; sandbox" {
		t.Fatalf("GET blob risky MIME headers wrong: status=%d disp=%q csp=%q",
			svgBlobResp.StatusCode, svgBlobResp.Header.Get("Content-Disposition"), svgBlobResp.Header.Get("Content-Security-Policy"))
	}

	// Global sticker blob (account_id='') is accessible across accounts and supports ?static=1.
	globalStkResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctB+"/media/blob/"+blobStkID+"?static=1", cookie, "")
	globalStkBytes, _ := io.ReadAll(globalStkResp.Body)
	_ = globalStkResp.Body.Close()
	if globalStkResp.StatusCode != http.StatusOK || !bytes.Equal(globalStkBytes, animStk) {
		t.Fatalf("GET global sticker blob failed: status=%d body=%q", globalStkResp.StatusCode, globalStkBytes)
	}

	// Document preview route: archive-backed CSV succeeds for owner account, blocks cross-account & unsigned arbitrary URLs.
	csvBytes := []byte("Name,Amount\nCoffee,35000\nTea,40000\n")
	sealedCSV, err := mv.SealStream(t.Context(), acctA, bytes.NewReader(csvBytes))
	if err != nil {
		t.Fatalf("mv.SealStream csv: %v", err)
	}
	blobCSVID := "blob-csv-1"
	nowCSV := time.Now().UTC().Unix()
	if _, err := srv.db.SQL().ExecContext(t.Context(), `
		INSERT INTO media_blobs(id, account_id, sha256, origin_url_hash, origin_url, kind, mime_type, byte_size, storage_backend, storage_key, status, created_at, last_accessed_at, expires_at)
		VALUES(?, ?, ?, ?, ?, 'file', 'text/csv', ?, 'local', ?, 'stored', ?, ?, 0)
	`, blobCSVID, acctA, sealedCSV.SHA256, "hash-csv-1", "https://cdn.zdn.vn/baogia.csv", sealedCSV.PlaintextSize, sealedCSV.StorageKey, nowCSV, nowCSV); err != nil {
		t.Fatalf("insert csv blob: %v", err)
	}
	csvBlobPath := "/api/v1/zalo/accounts/" + acctA + "/media/blob/" + blobCSVID

	// 1. Unsigned arbitrary URL is rejected with 403 (Zero-Trust SSRF prevention).
	ssrfResp := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctA+"/media/preview?url="+url.QueryEscape("https://169.254.169.254/latest/meta-data"), cookie, "")
	_ = ssrfResp.Body.Close()
	if ssrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("unsigned arbitrary preview URL status=%d, want 403", ssrfResp.StatusCode)
	}

	// 2. Cross-account blob URL is rejected with 403/404.
	crossPreview := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctB+"/media/preview?url="+url.QueryEscape(csvBlobPath)+"&filename=baogia.csv", cookie, "")
	_ = crossPreview.Body.Close()
	if crossPreview.StatusCode != http.StatusForbidden && crossPreview.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-account preview status=%d, want 403 or 404", crossPreview.StatusCode)
	}

	// 3. Valid archived CSV blob returns structured table preview JSON.
	okPreview := doAuthedJSON(t, http.MethodGet, ts.URL+"/api/v1/zalo/accounts/"+acctA+"/media/preview?url="+url.QueryEscape(csvBlobPath)+"&filename=baogia.csv", cookie, "")
	previewBody, _ := io.ReadAll(okPreview.Body)
	_ = okPreview.Body.Close()
	if okPreview.StatusCode != http.StatusOK || !strings.Contains(string(previewBody), `"kind":"table"`) || !strings.Contains(string(previewBody), `"Coffee"`) {
		t.Fatalf("valid CSV preview failed: status=%d body=%s", okPreview.StatusCode, previewBody)
	}
}

// Regression test for S4-6: SignURLWithOptions must validate already-prefixed media proxy paths
// instead of passing through cross-account or forged /media/proxy?token= strings verbatim.
func TestSignURLWithOptionsRejectsForgedOrCrossAccountProxyPaths(t *testing.T) {
	t.Parallel()

	signer, err := NewMediaProxySigner(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatalf("NewMediaProxySigner: %v", err)
	}

	validA := signer.SignURL("acct-a", "https://cdn.zdn.vn/pic.jpg", false)
	if validA == "" {
		t.Fatal("expected valid signed URL for acct-a")
	}
	// Re-signing the same valid URL for acct-a is idempotent.
	if again := signer.SignURL("acct-a", validA, false); again != validA {
		t.Fatalf("idempotent re-sign failed: got %q, want %q", again, validA)
	}
	// Passing acct-a's signed URL under acct-b MUST be rejected.
	if cross := signer.SignURL("acct-b", validA, false); cross != "" {
		t.Fatalf("cross-account proxy URL must be rejected, got %q", cross)
	}
	// Passing a forged path-traversal or bogus-signature URL MUST be rejected.
	forged := "/api/v1/zalo/accounts/acct-a/media/proxy?token=forged.badmac"
	if res := signer.SignURL("acct-a", forged, false); res != "" {
		t.Fatalf("forged proxy URL must be rejected, got %q", res)
	}
	smuggled := "/api/v1/zalo/accounts/acct-a/../../admin/logout?/media/proxy?token=abc.def"
	if res := signer.SignURL("acct-a", smuggled, false); res != "" {
		t.Fatalf("smuggled path must be rejected, got %q", res)
	}
}

func TestMediaProxyJXLPathAndExpiredCache(t *testing.T) {
	t.Parallel()

	jpgBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}, []byte("JPEG-SEGMENT-DATA")...)
	jxlBytes := append([]byte{0xFF, 0x0A, 0xFA, 0x27, 0x10, 0x00, 0x00, 0x00}, []byte("JXL-FALLBACK-DATA")...)
	var expiredHits atomic.Int64
	var seenPaths []string
	var pathsMu sync.Mutex

	cert, pool := mustProxyTestCert(t, "cdn.zadn.vn")
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathsMu.Lock()
		seenPaths = append(seenPaths, r.URL.RequestURI())
		pathsMu.Unlock()
		switch r.URL.Path {
		case "/jpg/photo.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Content-Length", strconv.Itoa(len(jpgBytes)))
			_, _ = w.Write(jpgBytes)
		case "/jxl/fallback.jxl":
			w.Header().Set("Content-Type", "image/jxl")
			w.Header().Set("Content-Length", strconv.Itoa(len(jxlBytes)))
			_, _ = w.Write(jxlBytes)
		case "/gone.png":
			expiredHits.Add(1)
			http.Error(w, "expired", http.StatusGone)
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
		LookupIP: func(_ context.Context, _ string, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "jxl_gone.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := bytes.Repeat([]byte{0x55}, 32)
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
		srv.Close()
		ts.Close()
	})
	cookie := setupAuthedTestSession(t, ts.URL)

	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'self-jxl', 'Main', 'imei', 'ua', 'connected', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	// 1. /jxl/photo.jxl?jxlstatus=1 rewrites to /jpg/photo.jpg (stripping jxlstatus) and serves JPEG.
	proxyJXL := srv.mediaSigner.SignURL(acctID, "https://cdn.zadn.vn/jxl/photo.jxl?jxlstatus=1", false)
	req1, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+proxyJXL, nil)
	req1.AddCookie(cookie)
	req1.Header.Set("Accept", "image/webp,image/png,*/*")
	resp1, err := ts.Client().Do(req1)
	if err != nil {
		t.Fatalf("GET /jxl/photo.jxl: %v", err)
	}
	b1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK || resp1.Header.Get("Content-Type") != "image/jpeg" || !bytes.Equal(b1, jpgBytes) {
		t.Fatalf("expected /jpg/photo.jpg rewrite, status=%d ct=%q len=%d", resp1.StatusCode, resp1.Header.Get("Content-Type"), len(b1))
	}

	// 2. /jxl/fallback.jxl falls back to original .jxl when /jpg/fallback.jpg returns 404.
	proxyFB := srv.mediaSigner.SignURL(acctID, "https://cdn.zadn.vn/jxl/fallback.jxl?jxlstatus=1", false)
	req2, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+proxyFB, nil)
	req2.AddCookie(cookie)
	resp2, err := ts.Client().Do(req2)
	if err != nil {
		t.Fatalf("GET /jxl/fallback.jxl: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || resp2.Header.Get("Content-Type") != "image/jxl" || !bytes.Equal(b2, jxlBytes) {
		t.Fatalf("expected fallback to /jxl/fallback.jxl, status=%d ct=%q", resp2.StatusCode, resp2.Header.Get("Content-Type"))
	}

	// 3. Upstream 410 Gone returns 410 media_expired and negative cache prevents repeated upstream fetches.
	proxyGone := srv.mediaSigner.SignURL(acctID, "https://cdn.zadn.vn/gone.png", false)
	for range 3 {
		rg, gErr := ts.Client().Do(func() *http.Request {
			r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+proxyGone, nil)
			r.AddCookie(cookie)
			return r
		}())
		if gErr != nil {
			t.Fatalf("GET gone.png: %v", gErr)
		}
		_ = rg.Body.Close()
		if rg.StatusCode != http.StatusGone {
			t.Fatalf("expected 410 Gone, got %d", rg.StatusCode)
		}
	}
	if expiredHits.Load() != 1 {
		t.Fatalf("expected 1 upstream hit for 410 Gone due to negative cache, got %d", expiredHits.Load())
	}
}

func TestSignAvatarURLStabilityAndResignTTL(t *testing.T) {
	t.Parallel()

	masterKey := bytes.Repeat([]byte{0x33}, 32)
	signer, err := NewMediaProxySigner(masterKey)
	if err != nil {
		t.Fatalf("NewMediaProxySigner: %v", err)
	}

	baseTime := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	signer.SetNowFunc(func() time.Time { return baseTime })

	avatarRaw := "https://s120-ava-talk.zadn.vn/a/b/c/avatar.jpg"
	url1 := signer.SignAvatarURL("acct-1", avatarRaw)
	if url1 == "" {
		t.Fatal("expected non-empty SignAvatarURL")
	}

	// Same 12h UTC bucket (00:00..12:00) must emit the exact same URL.
	signer.SetNowFunc(func() time.Time { return baseTime.Add(5 * time.Hour) })
	url2 := signer.SignAvatarURL("acct-1", avatarRaw)
	if url2 != url1 {
		t.Fatalf("expected identical SignAvatarURL within 12h bucket:\nurl1=%s\nurl2=%s", url1, url2)
	}

	payload, ok := signer.UnwrapProxyPayload(url1, "acct-1", false)
	if !ok {
		t.Fatal("UnwrapProxyPayload failed")
	}
	if !payload.Avatar {
		t.Fatal("expected payload.Avatar = true")
	}
	ttlRemaining := time.Unix(payload.Exp, 0).UTC().Sub(baseTime)
	if ttlRemaining < 12*time.Hour || ttlRemaining > 24*time.Hour {
		t.Fatalf("avatar TTL remaining = %v, want in [12h, 24h]", ttlRemaining)
	}

	// Regular media URL expires after 3h, while avatar URL remains valid at +18h.
	regularURL := signer.SignURL("acct-1", "https://cdn.zadn.vn/cover.jpg", false)
	signer.SetNowFunc(func() time.Time { return baseTime.Add(18 * time.Hour) })
	regTok := strings.TrimPrefix(regularURL, "/api/v1/zalo/accounts/acct-1/media/proxy?token=")
	if _, err := signer.VerifyToken(regTok, "acct-1"); !errors.Is(err, ErrMediaTokenExpired) {
		t.Fatalf("expected regular media token expired at +18h, got %v", err)
	}
	avaTok := strings.TrimPrefix(url1, "/api/v1/zalo/accounts/acct-1/media/proxy?token=")
	if _, err := signer.VerifyToken(avaTok, "acct-1"); err != nil {
		t.Fatalf("expected avatar token still valid at +18h, got %v", err)
	}

	// HTTP /media/resign preserves Avatar=true and distinguishes contact avatar vs cover_url.
	db, ts := setupTestServer(t, nil)
	cookie := setupAuthedTestSession(t, ts.URL)

	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'u-self', 'Main', 'imei', 'ua', 'connected', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	contactAvatar := "https://s120-ava-talk.zadn.vn/contact-avatar.jpg"
	contactCover := "https://cdn.zadn.vn/contact-cover.jpg"
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_contacts (account_id, user_id, display_name, avatar_url, cover_url, updated_at)
		VALUES (?, 'u-contact', 'Alice', ?, ?, ?)
	`, acctID, contactAvatar, contactCover, now); err != nil {
		t.Fatalf("seed contact: %v", err)
	}

	resignResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/media/resign", cookie,
		`{"urls":["`+contactAvatar+`","`+contactCover+`"]}`)
	var resignBody struct {
		URLs map[string]string `json:"urls"`
	}
	if err := json.UnmarshalRead(resignResp.Body, &resignBody); err != nil {
		_ = resignResp.Body.Close()
		t.Fatalf("decode resign response: %v", err)
	}
	_ = resignResp.Body.Close()
	if resignResp.StatusCode != http.StatusOK {
		t.Fatalf("resign status = %d, want 200", resignResp.StatusCode)
	}

	decodeTokenPayload := func(proxyURL string) MediaProxyPayload {
		t.Helper()
		u, parseErr := url.Parse(proxyURL)
		if parseErr != nil {
			t.Fatalf("parse proxy url %q: %v", proxyURL, parseErr)
		}
		tok := u.Query().Get("token")
		pB64, _, ok := strings.Cut(tok, ".")
		if !ok {
			t.Fatalf("malformed token %q", tok)
		}
		raw, decErr := base64.RawURLEncoding.DecodeString(pB64)
		if decErr != nil {
			t.Fatalf("decode payload: %v", decErr)
		}
		var p MediaProxyPayload
		if uErr := json.Unmarshal(raw, &p); uErr != nil {
			t.Fatalf("unmarshal payload: %v", uErr)
		}
		return p
	}

	avaPayload := decodeTokenPayload(resignBody.URLs[contactAvatar])
	if !avaPayload.Avatar {
		t.Fatalf("expected contact avatar resign to have Avatar=true, got %+v", avaPayload)
	}
	if avaTTL := avaPayload.Exp - time.Now().UTC().Unix(); avaTTL < int64((11*time.Hour)/time.Second) {
		t.Fatalf("expected >=11h remaining TTL for resigned avatar, got %ds", avaTTL)
	}
	coverPayload := decodeTokenPayload(resignBody.URLs[contactCover])
	if coverPayload.Avatar {
		t.Fatalf("expected contact cover resign to keep Avatar=false, got %+v", coverPayload)
	}
	if coverTTL := coverPayload.Exp - time.Now().UTC().Unix(); coverTTL > int64((3*time.Hour)/time.Second) {
		t.Fatalf("expected <=3h TTL for non-avatar cover, got %ds", coverTTL)
	}

	// Re-signing the signed avatar URL preserves Avatar=true and 24h TTL.
	reResignResp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/media/resign", cookie,
		`{"urls":["`+resignBody.URLs[contactAvatar]+`"]}`)
	var reResignBody struct {
		URLs map[string]string `json:"urls"`
	}
	_ = json.UnmarshalRead(reResignResp.Body, &reResignBody)
	_ = reResignResp.Body.Close()
	if reResignResp.StatusCode != http.StatusOK {
		t.Fatalf("re-resign status = %d, want 200", reResignResp.StatusCode)
	}
	reAvaPayload := decodeTokenPayload(reResignBody.URLs[resignBody.URLs[contactAvatar]])
	if !reAvaPayload.Avatar {
		t.Fatalf("expected re-resigned avatar to preserve Avatar=true, got %+v", reAvaPayload)
	}
}

func TestHandleMediaResignLegacyAvatarUpgrade(t *testing.T) {
	t.Parallel()

	masterKey := bytes.Repeat([]byte{0x44}, 32)
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "resign_legacy.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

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
		StaticFS:  fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html><body></body></html>`)}},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})
	cookie := setupAuthedTestSession(t, ts.URL)

	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	friendAvatar := "https://s120-ava-talk.zadn.vn/friend-req-ava.jpg"
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'u-self', 'Main', 'imei', 'ua', 'connected', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_friend_requests (account_id, user_id, direction, display_name, avatar_url, message, source, is_seen, created_at, updated_at)
		VALUES (?, 'u-req', 'received', 'Requester', ?, '', 0, 0, ?, ?)
	`, acctID, friendAvatar, now, now); err != nil {
		t.Fatalf("seed friend request: %v", err)
	}

	// Simulate pre-v0.3.0 signed avatar proxy URL (Avatar=false).
	legacyProxyURL := srv.mediaSigner.SignURL(acctID, friendAvatar, false)
	resp := doAuthedJSON(t, http.MethodPost, ts.URL+"/api/v1/zalo/accounts/"+acctID+"/media/resign", cookie,
		`{"urls":["`+legacyProxyURL+`"]}`)
	var out struct {
		URLs map[string]string `json:"urls"`
	}
	_ = json.UnmarshalRead(resp.Body, &out)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resign status = %d, want 200", resp.StatusCode)
	}
	upgraded := out.URLs[legacyProxyURL]
	p, ok := srv.mediaSigner.UnwrapProxyPayload(upgraded, acctID, true)
	if !ok || !p.Avatar {
		t.Fatalf("expected legacy avatar proxy URL to upgrade to Avatar=true, got ok=%v payload=%+v", ok, p)
	}
}

func TestMediaProxyJXLNegotiationVaryAcceptAndNonJXL406(t *testing.T) {
	t.Parallel()

	jpgBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}, []byte("JPEG-SEGMENT-DATA")...)
	jxlBytes := append([]byte{0xFF, 0x0A, 0xFA, 0x27, 0x10, 0x00, 0x00, 0x00}, []byte("JXL-RAW-BYTES-PAYLOAD")...)

	cert, pool := mustProxyTestCert(t, "cdn.zadn.vn")
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jpg/ava.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Content-Length", strconv.Itoa(len(jpgBytes)))
			_, _ = w.Write(jpgBytes)
		case "/jxl/ava.jxl", "/jxl/only.jxl", "/raw-mime-jxl.bin":
			w.Header().Set("Content-Type", "image/jxl")
			w.Header().Set("Content-Length", strconv.Itoa(len(jxlBytes)))
			_, _ = w.Write(jxlBytes)
		case "/stream-jxl.bin":
			w.Header().Set("Content-Type", "image/jxl")
			if r.Header.Get("Range") != "" {
				w.Header().Set("Content-Range", "bytes 0-7/"+strconv.Itoa(len(jxlBytes)))
				w.Header().Set("Content-Length", "8")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(jxlBytes[:8])
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(jxlBytes)))
			_, _ = w.Write(jxlBytes)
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
		LookupIP: func(_ context.Context, _ string, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "jxl_negotiate.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := bytes.Repeat([]byte{0x66}, 32)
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
		srv.Close()
		ts.Close()
	})
	cookie := setupAuthedTestSession(t, ts.URL)

	acctID := uuid.NewV7().String()
	now := time.Now().UTC().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, created_at, updated_at)
		VALUES (?, 'self-jxl-2', 'Main', 'imei', 'ua', 'connected', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	doGet := func(proxyURL, acceptHeader, rangeHeader string) (int, http.Header, []byte) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+proxyURL, nil)
		req.AddCookie(cookie)
		if acceptHeader != "" {
			req.Header.Set("Accept", acceptHeader)
		}
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		resp, doErr := ts.Client().Do(req)
		if doErr != nil {
			t.Fatalf("GET %s: %v", proxyURL, doErr)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header, body
	}

	// 1. Vary: Accept emitted on both cold fetch and RAM cache hit for .jxl -> .jpg rewrite.
	avaProxy := srv.mediaSigner.SignAvatarURL(acctID, "https://cdn.zadn.vn/jxl/ava.jxl")
	for _, attempt := range []string{"cold", "cache-hit"} {
		status, hdr, body := doGet(avaProxy, "image/avif,image/webp,image/png,image/*,*/*;q=0.8", "")
		if status != http.StatusOK || hdr.Get("Content-Type") != "image/jpeg" || !bytes.Equal(body, jpgBytes) {
			t.Fatalf("%s: expected 200 image/jpeg, got status=%d ct=%q", attempt, status, hdr.Get("Content-Type"))
		}
		if vary := hdr.Get("Vary"); vary != "Accept" {
			t.Fatalf("%s: Vary = %q, want Accept", attempt, vary)
		}
	}

	// Native image/jxl Accept also emits Vary: Accept and gets raw JXL.
	statusNative, hdrNative, bodyNative := doGet(avaProxy, "image/jxl,image/webp,*/*", "")
	if statusNative != http.StatusOK || hdrNative.Get("Content-Type") != "image/jxl" || !bytes.Equal(bodyNative, jxlBytes) {
		t.Fatalf("native JXL: status=%d ct=%q", statusNative, hdrNative.Get("Content-Type"))
	}
	if vary := hdrNative.Get("Vary"); vary != "Accept" {
		t.Fatalf("native JXL Vary = %q, want Accept", vary)
	}

	// 2. When .jpg sibling is missing on /jxl/only.jxl, non-JXL browser Accept must NOT fall back to raw .jxl,
	//    and must NOT poison gone cache for image/jxl clients.
	onlyJXLProxy := srv.mediaSigner.SignURL(acctID, "https://cdn.zadn.vn/jxl/only.jxl", false)
	statusNoFallback, hdrNoFallback, bodyNoFallback := doGet(onlyJXLProxy, "image/avif,image/webp,image/png,image/*,*/*;q=0.8", "")
	if statusNoFallback == http.StatusOK || bytes.Contains(bodyNoFallback, []byte("JXL-RAW")) {
		t.Fatalf("expected non-JXL browser NOT to receive raw JXL fallback, got status=%d body=%q", statusNoFallback, string(bodyNoFallback))
	}
	if vary := hdrNoFallback.Get("Vary"); vary != "Accept" {
		t.Fatalf("non-JXL fallback error Vary = %q, want Accept", vary)
	}
	// Empty Accept, Accept: */*, Accept: image/*, and Accept: image/jxl continue to work.
	for _, accept := range []string{"", "*/*", "image/*", "image/jxl"} {
		stOK, hOK, bOK := doGet(onlyJXLProxy, accept, "")
		if stOK != http.StatusOK || hOK.Get("Content-Type") != "image/jxl" || !bytes.Equal(bOK, jxlBytes) {
			t.Fatalf("Accept=%q expected 200 image/jxl, got status=%d ct=%q", accept, stOK, hOK.Get("Content-Type"))
		}
	}

	// 3. When upstream serves Content-Type: image/jxl directly (cacheable path), non-JXL Accept returns 406
	//    and does NOT cache raw image/jxl bytes.
	rawMIMEProxy := srv.mediaSigner.SignURL(acctID, "https://cdn.zadn.vn/raw-mime-jxl.bin", false)
	status406, _, body406 := doGet(rawMIMEProxy, "image/avif,image/webp,image/png,image/*,*/*;q=0.8", "")
	if status406 != http.StatusNotAcceptable || bytes.Contains(body406, []byte("JXL-RAW")) {
		t.Fatalf("expected 406 Not Acceptable without raw JXL bytes, got status=%d body=%q", status406, string(body406))
	}
	if _, cached := srv.mediaCache.get(acctID+"\x00https://cdn.zadn.vn/raw-mime-jxl.bin", time.Now()); cached {
		t.Fatal("expected raw image/jxl NOT to be cached on 406 rejection")
	}
	// Accept: */* and empty Accept still succeed.
	for _, accept := range []string{"", "*/*", "image/jxl"} {
		stOK, hOK, bOK := doGet(rawMIMEProxy, accept, "")
		if stOK != http.StatusOK || hOK.Get("Content-Type") != "image/jxl" || !bytes.Equal(bOK, jxlBytes) {
			t.Fatalf("raw-mime Accept=%q expected 200 image/jxl, got status=%d ct=%q", accept, stOK, hOK.Get("Content-Type"))
		}
	}
	// Even after image/jxl populated the RAM cache, non-JXL Accept must still get 406!
	status406Cached, _, body406Cached := doGet(rawMIMEProxy, "image/avif,image/webp,image/*,*/*;q=0.8", "")
	if status406Cached != http.StatusNotAcceptable || bytes.Contains(body406Cached, []byte("JXL-RAW")) {
		t.Fatalf("cached raw-mime non-JXL Accept expected 406, got status=%d", status406Cached)
	}

	// 4. Stream / Range path (writeMediaProxyStream) also rejects raw image/jxl with 406 for non-JXL Accept.
	streamProxy := srv.mediaSigner.SignURL(acctID, "https://cdn.zadn.vn/stream-jxl.bin", false)
	statusStream406, hdrStream406, bodyStream406 := doGet(streamProxy, "image/avif,image/webp,image/*,*/*;q=0.8", "bytes=0-7")
	if statusStream406 != http.StatusNotAcceptable || bytes.Contains(bodyStream406, []byte("JXL-RAW")) {
		t.Fatalf("stream path expected 406, got status=%d body=%q", statusStream406, string(bodyStream406))
	}
	if vary := hdrStream406.Get("Vary"); vary != "Accept" {
		t.Fatalf("stream 406 Vary = %q, want Accept", vary)
	}
	statusStreamOK, hdrStreamOK, _ := doGet(streamProxy, "*/*", "bytes=0-7")
	if statusStreamOK != http.StatusPartialContent || hdrStreamOK.Get("Content-Type") != "image/jxl" {
		t.Fatalf("stream Accept: */* expected 206 image/jxl, got status=%d ct=%q", statusStreamOK, hdrStreamOK.Get("Content-Type"))
	}
}
