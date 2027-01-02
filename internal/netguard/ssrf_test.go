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
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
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
		case "/missing.png":
			http.NotFound(w, r)
		case "/gone.png":
			w.WriteHeader(http.StatusGone)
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
	var dialedTarget atomic.Value
	dialedTarget.Store("")
	f := &Fetcher{
		rootCAs: pool,
		lookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			if host == "cdn.zadn.vn" {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
		dialAddr: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialedTarget.Store(addr)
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
	if gotTarget, _ := dialedTarget.Load().(string); gotTarget != "93.184.216.34:443" {
		t.Errorf("dialedTarget = %q, want 93.184.216.34:443", gotTarget)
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

	// 6b. 404 / 410 return typed *HTTPStatusError with expected message format.
	if _, _, err := f.Fetch(t.Context(), "https://cdn.zadn.vn/missing.png", opts); err == nil {
		t.Fatal("expected error for 404")
	} else {
		var httpErr *HTTPStatusError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
			t.Errorf("expected *HTTPStatusError 404, got %v", err)
		}
		if err.Error() != "unexpected HTTP status 404" {
			t.Errorf("err.Error() = %q, want unexpected HTTP status 404", err.Error())
		}
	}
	if sr, err := f.FetchStream(t.Context(), "https://cdn.zadn.vn/gone.png", 1024, ""); err == nil {
		_ = sr.Body.Close()
		t.Fatal("expected error for 410")
	} else {
		var httpErr *HTTPStatusError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusGone {
			t.Errorf("expected *HTTPStatusError 410, got %v", err)
		}
	}

	// 7. Audio/Video/SVG magic byte checks.
	if got := DetectMagicMIME([]byte("OggS\x00\x02")); got != "audio/ogg" {
		t.Errorf("DetectMagicMIME(ogg) = %q", got)
	}
	if got := DetectMagicMIME([]byte{0xFF, 0xF1, 0x50, 0x80}); got != "audio/aac" {
		t.Errorf("DetectMagicMIME(aac) = %q", got)
	}
	if got := DetectMagicMIME([]byte{0xFF, 0xFB, 0x90, 0x00}); got != "audio/mpeg" {
		t.Errorf("DetectMagicMIME(mp3) = %q", got)
	}
	if got := DetectMagicMIME([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00")); got != "video/mp4" {
		t.Errorf("DetectMagicMIME(mp4) = %q", got)
	}
	if got := DetectMagicMIME([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)); got != "image/svg+xml" {
		t.Errorf("DetectMagicMIME(svg) = %q", got)
	}
}

func TestFetcherStreamRangeAndSSRF(t *testing.T) {
	t.Parallel()

	mp4Chunk := append([]byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"), bytes.Repeat([]byte("A"), 2000)...)
	cert, pool := mustSelfSignedCert(t, "stream.zadn.vn")

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/video.mp4":
			w.Header().Set("Accept-Ranges", "bytes")
			if rng := r.Header.Get("Range"); rng == "bytes=0-1023" {
				w.Header().Set("Content-Range", "bytes 0-1023/2024")
				w.Header().Set("Content-Type", "video/mp4")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(mp4Chunk[:1024])
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(mp4Chunk)
		case "/oversized.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			// Omit Content-Length to exercise streaming cap during Read.
			fl, _ := w.(http.Flusher)
			_, _ = w.Write(mp4Chunk[:600])
			if fl != nil {
				fl.Flush()
			}
			_, _ = w.Write(bytes.Repeat([]byte("B"), 2000))
		case "/redirect-loopback":
			http.Redirect(w, r, "https://[::ffff:127.0.0.1]/secret.mp4", http.StatusFound)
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
	f := &Fetcher{
		rootCAs: pool,
		lookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			if host == "stream.zadn.vn" {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
		dialAddr: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	}

	// 1. Valid 206 Partial Content range stream.
	res, err := f.FetchStream(t.Context(), "https://stream.zadn.vn/video.mp4", 4096, "bytes=0-1023")
	if err != nil {
		t.Fatalf("FetchStream range: %v", err)
	}
	body, readErr := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if readErr != nil {
		t.Fatalf("read stream: %v", readErr)
	}
	if res.StatusCode != http.StatusPartialContent || res.ContentRange != "bytes 0-1023/2024" || res.AcceptRanges != "bytes" {
		t.Fatalf("unexpected stream metadata: %+v", res)
	}
	if res.DetectedMIME != "video/mp4" || !bytes.Equal(body, mp4Chunk[:1024]) {
		t.Fatalf("unexpected MIME=%q or body len=%d", res.DetectedMIME, len(body))
	}

	// 2. Reject multi-range and non-https / userinfo.
	if _, err := f.FetchStream(t.Context(), "https://stream.zadn.vn/video.mp4", 4096, "bytes=0-10, 20-30"); !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("expected ErrInvalidRange, got %v", err)
	}
	if _, err := f.FetchStream(t.Context(), "http://stream.zadn.vn/video.mp4", 4096, ""); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("expected ErrDisallowedURL for http, got %v", err)
	}
	if _, err := f.FetchStream(t.Context(), "https://user:pass@stream.zadn.vn/video.mp4", 4096, ""); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("expected ErrDisallowedURL for userinfo, got %v", err)
	}

	// 3. Redirect to IPv4-mapped loopback IP blocked.
	if _, err := f.FetchStream(t.Context(), "https://stream.zadn.vn/redirect-loopback", 4096, ""); !errors.Is(err, ErrDisallowedIP) {
		t.Fatalf("expected ErrDisallowedIP on redirect, got %v", err)
	}

	// 4. Streaming cap enforced during Read when Content-Length omitted.
	overRes, err := f.FetchStream(t.Context(), "https://stream.zadn.vn/oversized.mp4", 1024, "")
	if err != nil {
		t.Fatalf("FetchStream oversized open: %v", err)
	}
	_, overErr := io.ReadAll(overRes.Body)
	_ = overRes.Body.Close()
	if !errors.Is(overErr, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge during oversized stream read, got %v", overErr)
	}
}

func TestFetcherPrefersIPv4AndFallsBackAcrossValidatedIPs(t *testing.T) {
	t.Parallel()

	pngBytes := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, bytes.Repeat([]byte{0x00}, 24)...)
	cert, pool := mustSelfSignedCert(t, "s120-ava-talk.zadn.vn")
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	srv.StartTLS()
	defer srv.Close()

	srvAddr := srv.Listener.Addr().String()
	var dialedMu sync.Mutex
	var dialed []string

	f := NewFetcherWithHooks(FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, _ string) ([]netip.Addr, error) {
			return []netip.Addr{
				netip.MustParseAddr("2001:df0:13:9::7"),
				netip.MustParseAddr("14.225.216.139"),
				netip.MustParseAddr("14.225.216.146"),
			}, nil
		},
		DialAddr: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialedMu.Lock()
			dialed = append(dialed, addr)
			dialedMu.Unlock()
			if strings.HasPrefix(addr, "14.225.216.139:") {
				return nil, errors.New("simulated primary IPv4 failure")
			}
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	data, mimeType, err := f.Fetch(t.Context(), "https://s120-ava-talk.zadn.vn/avatar.png", FetchOptions{
		AllowedMIMEs: []string{"image/png"},
	})
	if err != nil {
		t.Fatalf("Fetch with IPv4 preference + fallback failed: %v", err)
	}
	if mimeType != "image/png" || !bytes.Equal(data, pngBytes) {
		t.Fatalf("unexpected MIME=%q len=%d", mimeType, len(data))
	}
	dialedMu.Lock()
	dialedCopy := append([]string(nil), dialed...)
	dialedMu.Unlock()
	if len(dialedCopy) != 2 || !strings.HasPrefix(dialedCopy[0], "14.225.216.139:") || !strings.HasPrefix(dialedCopy[1], "14.225.216.146:") {
		t.Fatalf("expected IPv4-first dial order with fallback, got %v", dialedCopy)
	}

	// Still reject if ANY resolved IP is disallowed even when public IPv4 is also returned.
	fBlocked := NewFetcherWithHooks(FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, _ string) ([]netip.Addr, error) {
			return []netip.Addr{
				netip.MustParseAddr("14.225.216.139"),
				netip.MustParseAddr("fe80::1"),
			}, nil
		},
	})
	if _, _, err := fBlocked.Fetch(t.Context(), "https://s120-ava-talk.zadn.vn/avatar.png", FetchOptions{}); !errors.Is(err, ErrDisallowedIP) {
		t.Fatalf("expected ErrDisallowedIP when any resolved IP is link-local, got %v", err)
	}
}

func TestDetectMagicMIMEModernImageFormats(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		data []byte
		want string
	}{
		{
			name: "jxl codestream",
			data: []byte{0xFF, 0x0A, 0xFA, 0x27, 0x10, 0x00, 0x00, 0x00},
			want: "image/jxl",
		},
		{
			name: "jxl isobmff container",
			data: []byte{0x00, 0x00, 0x00, 0x0C, 'J', 'X', 'L', ' ', 0x0D, 0x0A, 0x87, 0x0A, 0x00, 0x00},
			want: "image/jxl",
		},
		{
			name: "avif ftyp",
			data: []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f', 0x00, 0x00, 0x00, 0x00},
			want: "image/avif",
		},
		{
			name: "heic ftyp",
			data: []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'c', 0x00, 0x00, 0x00, 0x00},
			want: "image/heic",
		},
		{
			name: "utf8 bom svg",
			data: append([]byte{0xEF, 0xBB, 0xBF}, []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)...),
			want: "image/svg+xml",
		},
		{
			name: "utf8 bom html",
			data: append([]byte{0xEF, 0xBB, 0xBF}, []byte(`<!DOCTYPE html><html><head></head></html>`)...),
			want: "text/html",
		},
		{
			name: "utf8 bom spoofed gif stays non-gif",
			data: append([]byte{0xEF, 0xBB, 0xBF}, []byte("GIF89a\x01\x00\x01\x00")...),
			want: "text/plain",
		},
	}
	for _, tc := range cases {
		if got := DetectMagicMIME(tc.data); got != tc.want {
			t.Errorf("%s: DetectMagicMIME = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFetchWithMetaValidateURLAndPerMIMECap(t *testing.T) {
	t.Parallel()

	cert, pool := mustSelfSignedCert(t, "*.example.com")
	mux := http.NewServeMux()
	mux.HandleFunc("/redirect-port", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://media.example.com:8443/secret.gif", http.StatusFound)
	})
	mux.HandleFunc("/redirect-ok", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://media.example.com/final.html", http.StatusFound)
	})
	mux.HandleFunc("/final.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!DOCTYPE html><html><head><title>ok</title></head></html>"))
	})
	mux.HandleFunc("/big.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!DOCTYPE html><html>" + strings.Repeat("a", 2048) + "</html>"))
	})
	mux.HandleFunc("/check-headers", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "image/webp,image/gif" || r.Header.Get("User-Agent") != "TestAgent/1.0" {
			http.Error(w, "bad headers", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"))
	})

	ts := httptest.NewUnstartedServer(mux)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	defer ts.Close()

	srvAddr := ts.Listener.Addr().String()
	f := NewFetcherWithHooks(FetcherHooks{
		LookupIP: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
		RootCAs: pool,
	})

	portOnly := func(u *url.URL) error {
		if p := u.Port(); p != "" && p != "443" {
			return fmt.Errorf("%w: non-standard port %q", ErrDisallowedURL, p)
		}
		return nil
	}

	// Redirect to non-443 port must be rejected by ValidateURL inside CheckRedirect.
	if _, err := f.FetchWithMeta(t.Context(), "https://media.example.com/redirect-port", FetchOptions{
		MaxBytes:    4096,
		ValidateURL: portOnly,
	}); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("redirect to :8443 err = %v, want ErrDisallowedURL", err)
	}

	// Redirect returns FinalURL metadata.
	res, err := f.FetchWithMeta(t.Context(), "https://media.example.com/redirect-ok", FetchOptions{
		MaxBytes:     4096,
		AllowedMIMEs: []string{"text/html"},
		ValidateURL:  portOnly,
	})
	if err != nil {
		t.Fatalf("redirect-ok failed: %v", err)
	}
	if res.FinalURL != "https://media.example.com/final.html" || res.DetectedMIME != "text/html" {
		t.Fatalf("unexpected FetchResult: %+v", res)
	}

	// Per-MIME cap rejects oversized HTML even when overall MaxBytes is larger.
	if _, err := f.FetchWithMeta(t.Context(), "https://media.example.com/big.html", FetchOptions{
		MaxBytes:     8192,
		AllowedMIMEs: []string{"text/html", "image/gif"},
		MaxBytesForMIME: func(mime string) int64 {
			if mime == "text/html" {
				return 512
			}
			return 8192
		},
	}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("big.html err = %v, want ErrTooLarge", err)
	}

	// Custom Accept and UserAgent headers are sent cleanly.
	hdrRes, err := f.FetchWithMeta(t.Context(), "https://media.example.com/check-headers", FetchOptions{
		MaxBytes:     4096,
		AllowedMIMEs: []string{"image/gif"},
		Accept:       "image/webp,image/gif",
		UserAgent:    "TestAgent/1.0",
	})
	if err != nil {
		t.Fatalf("check-headers failed: %v", err)
	}
	if hdrRes.DetectedMIME != "image/gif" {
		t.Fatalf("DetectedMIME = %q, want image/gif", hdrRes.DetectedMIME)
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
