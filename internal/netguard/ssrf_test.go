package netguard

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestIsDisallowedAddr(t *testing.T) {
	t.Parallel()

	cases := []struct {
		ip   string
		want bool
	}{
		{"127.0.0.1", true},
		{"10.0.0.1", true},
		{"172.16.5.4", true},
		{"192.168.1.50", true},
		{"169.254.169.254", true},
		{"100.64.0.1", true},
		{"100.127.255.254", true},
		{"198.18.0.1", true},
		{"0.0.0.0", true},
		{"224.0.0.1", true},
		{"255.255.255.255", true},
		{"192.0.2.1", true},
		{"198.51.100.1", true},
		{"203.0.113.1", true},
		{"::1", true},
		{"::", true},
		{"fe80::1", true},
		{"fc00::1", true},
		{"ff02::1", true},
		{"::ffff:127.0.0.1", true},
		{"::ffff:10.1.2.3", true},
		{"::ffff:169.254.169.254", true},
		{"::127.0.0.1", true},
		{"64:ff9b::10.0.0.1", true},
		{"2001:0:4136:e378:8000:63bf:3fff:fdd2", true},
		{"2001:db8::1", true},
		{"2002:7f00:1::", true},
		{"fe80::1%eth0", true},
		// Valid public addresses
		{"93.184.216.34", false},
		{"1.1.1.1", false},
		{"8.8.8.8", false},
		{"2606:4700:4700::1111", false},
	}

	for _, tc := range cases {
		addr, err := netip.ParseAddr(tc.ip)
		if err != nil {
			t.Fatalf("ParseAddr(%q): %v", tc.ip, err)
		}
		if got := IsDisallowedAddr(addr); got != tc.want {
			t.Errorf("IsDisallowedAddr(%q) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestFetcherRejectsDisallowedSchemesHostsAndResolvedIPs(t *testing.T) {
	t.Parallel()

	f := NewFetcher()

	if _, _, err := f.Fetch(t.Context(), "http://cdn.zalo.me/file.png", FetchOptions{}); !errors.Is(err, ErrDisallowedURL) {
		t.Errorf("expected ErrDisallowedURL for http, got %v", err)
	}

	if _, _, err := f.Fetch(t.Context(), "https://user:pass@cdn.zalo.me/file.png", FetchOptions{}); !errors.Is(err, ErrDisallowedURL) {
		t.Errorf("expected ErrDisallowedURL for userinfo, got %v", err)
	}

	if _, _, err := f.Fetch(t.Context(), "https://evil.example.com/a.png", FetchOptions{
		AllowedHosts: []string{"*.zadn.vn", "cdn.zalo.me"},
	}); !errors.Is(err, ErrDisallowedURL) {
		t.Errorf("expected ErrDisallowedURL for disallowed host, got %v", err)
	}

	// Subdomain wildcard must not match bare apex domain.
	if _, _, err := f.Fetch(t.Context(), "https://zadn.vn/a.png", FetchOptions{
		AllowedHosts: []string{"*.zadn.vn"},
	}); !errors.Is(err, ErrDisallowedURL) {
		t.Errorf("expected ErrDisallowedURL for apex domain against *.zadn.vn, got %v", err)
	}

	if _, _, err := f.Fetch(t.Context(), "https://127.0.0.1/secret", FetchOptions{}); !errors.Is(err, ErrDisallowedIP) {
		t.Errorf("expected ErrDisallowedIP for literal 127.0.0.1, got %v", err)
	}

	mixedFetcher := &Fetcher{
		lookupIP: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{
				netip.MustParseAddr("93.184.216.34"),
				netip.MustParseAddr("10.0.0.5"),
			}, nil
		},
		dialAddr: func(context.Context, string, string) (net.Conn, error) {
			t.Fatal("dialAddr must not be called when any resolved IP is disallowed")
			return nil, errors.New("unreachable")
		},
	}
	if _, _, err := mixedFetcher.Fetch(t.Context(), "https://media.zadn.vn/photo.png", FetchOptions{
		AllowedHosts: []string{"*.zadn.vn"},
	}); !errors.Is(err, ErrDisallowedIP) {
		t.Errorf("expected ErrDisallowedIP for mixed DNS answer, got %v", err)
	}
}

func TestFetcherEndToEndMIMEBytesAndRedirects(t *testing.T) {
	t.Parallel()

	pngHeader := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}
	cert, pool := mustSelfSignedCert(t, "cdn.zadn.vn")

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngHeader)
		case "/spoofed.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("<html><body>not an image</body></html>"))
		case "/huge.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(append(append([]byte{}, pngHeader...), make([]byte, 2048)...))
		case "/redirect-private":
			http.Redirect(w, r, "https://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "/redirect-evil":
			http.Redirect(w, r, "https://evil.example.com/payload.png", http.StatusFound)
		case "/redirect-loop":
			http.Redirect(w, r, "/redirect-loop", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	srv.StartTLS()
	defer srv.Close()

	srvAddr := srv.Listener.Addr().String()
	var dialedTarget string
	f := &Fetcher{
		rootCAs: pool,
		lookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			if host == "cdn.zadn.vn" {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
		dialAddr: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialedTarget = addr
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	}

	opts := FetchOptions{
		AllowedHosts: []string{"*.zadn.vn"},
		MaxBytes:     1024,
		AllowedMIMEs: []string{"image/png", "image/jpeg"},
		Timeout:      5 * time.Second,
	}

	// 1. Valid fetch succeeds and dials the resolved public IP literal.
	data, mimeType, err := f.Fetch(t.Context(), "https://cdn.zadn.vn/ok.png", opts)
	if err != nil {
		t.Fatalf("expected Fetch to succeed, got: %v", err)
	}
	if !bytes.Equal(data, pngHeader) {
		t.Errorf("unexpected payload bytes")
	}
	if mimeType != "image/png" {
		t.Errorf("mimeType = %q, want image/png", mimeType)
	}
	if dialedTarget != "93.184.216.34:443" {
		t.Errorf("dialedTarget = %q, want 93.184.216.34:443", dialedTarget)
	}

	// 2. Spoofed MIME rejected via magic bytes.
	if _, _, err := f.Fetch(t.Context(), "https://cdn.zadn.vn/spoofed.png", opts); !errors.Is(err, ErrDisallowedMIME) {
		t.Errorf("expected ErrDisallowedMIME, got %v", err)
	}

	// 3. Oversized body rejected via MaxBytes.
	if _, _, err := f.Fetch(t.Context(), "https://cdn.zadn.vn/huge.png", opts); !errors.Is(err, ErrTooLarge) {
		t.Errorf("expected ErrTooLarge, got %v", err)
	}

	// 4. Redirect to link-local metadata IP blocked.
	if _, _, err := f.Fetch(t.Context(), "https://cdn.zadn.vn/redirect-private", opts); !errors.Is(err, ErrDisallowedURL) && !errors.Is(err, ErrDisallowedIP) {
		t.Errorf("expected redirect to 169.254.169.254 to be blocked, got %v", err)
	}

	// 5. Redirect to non-allowlisted host blocked.
	if _, _, err := f.Fetch(t.Context(), "https://cdn.zadn.vn/redirect-evil", opts); !errors.Is(err, ErrDisallowedURL) {
		t.Errorf("expected ErrDisallowedURL on evil redirect, got %v", err)
	}

	// 6. Redirect loop bounded by maxRedirects.
	if _, _, err := f.Fetch(t.Context(), "https://cdn.zadn.vn/redirect-loop", opts); !errors.Is(err, ErrTooManyRedirects) {
		t.Errorf("expected ErrTooManyRedirects, got %v", err)
	}

	// 7. Audio magic byte checks.
	if got := detectMagicMIME([]byte("OggS\x00\x02")); got != "audio/ogg" {
		t.Errorf("detectMagicMIME(ogg) = %q", got)
	}
	if got := detectMagicMIME([]byte{0xFF, 0xF1, 0x50, 0x80}); got != "audio/aac" {
		t.Errorf("detectMagicMIME(aac) = %q", got)
	}
}

func mustSelfSignedCert(t *testing.T, dnsName string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{dnsName},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}, pool
}
