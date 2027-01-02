package stickerfetch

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
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gen2brain/webp"

	"vazy/internal/mediacodec"
	"vazy/internal/netguard"
)

func makeSampleGIF(t *testing.T) []byte {
	t.Helper()
	pal := color.Palette{
		color.RGBA{R: 0, G: 0, B: 0, A: 0},
		color.RGBA{R: 240, G: 60, B: 80, A: 255},
		color.RGBA{R: 60, G: 180, B: 240, A: 255},
	}
	g := &gif.GIF{}
	for i := range 2 {
		img := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
		for y := range 16 {
			for x := range 16 {
				img.SetColorIndex(x, y, uint8(1+(i%2)))
			}
		}
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, 10)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("gif.EncodeAll: %v", err)
	}
	return buf.Bytes()
}

func makeSampleWebP(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 90, G: 210, B: 160, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, webp.Options{Quality: 80}); err != nil {
		t.Fatalf("webp.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeSamplePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 180, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func mustTestCert(t *testing.T, dnsNames ...string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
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
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, pool
}

func TestValidateURLSecurityBoundaries(t *testing.T) {
	t.Parallel()

	invalidCases := []string{
		"",
		"   ",
		"not-a-url",
		"http://media.giphy.com/media/abc/giphy.gif",
		"javascript:alert(1)",
		"data:image/gif;base64,R0lGODlh",
		"file:///etc/passwd",
		"https:media.giphy.com/a.gif",
		"https://user:pass@media.giphy.com/a.gif",
		"https://media.giphy.com:8443/a.gif",
		"https://media.giphy.com:80/a.gif",
		"https://media.giphy.com/a\nb.gif",
		"https://media.giphy.com\\@evil.com/a.gif",
		"https://media.giphy.com/" + strings.Repeat("a", MaxURLLength),
	}
	for _, raw := range invalidCases {
		if _, err := ValidateURL(raw); !errors.Is(err, ErrInvalidURL) {
			t.Errorf("ValidateURL(%q) err = %v, want ErrInvalidURL", raw, err)
		}
	}

	blockedCases := []string{
		"https://127.0.0.1/a.gif",
		"https://[::1]/a.gif",
		"https://169.254.169.254/latest/meta-data/",
		"https://93.184.216.34/a.gif",
		"https://localhost/a.gif",
		"https://sub.localhost/a.gif",
		"https://redis/a.gif",
		"https://printer.local/a.gif",
		"https://service.internal/a.gif",
		"https://metadata.google.internal/computeMetadata/v1/",
		"https://metadata.goog/computeMetadata/v1/",
		"https://0177.0.0.1/a.gif",
		"https://2130706433/a.gif",
		"https://0x7f.0.0.1/a.gif",
	}
	for _, raw := range blockedCases {
		if _, err := ValidateURL(raw); !errors.Is(err, ErrBlockedURL) {
			t.Errorf("ValidateURL(%q) err = %v, want ErrBlockedURL", raw, err)
		}
	}

	validCases := []struct {
		raw  string
		want string
	}{
		{
			raw:  "https://media.giphy.com:443/media/abc12345/giphy.webp#frag",
			want: "https://media.giphy.com/media/abc12345/giphy.webp",
		},
		{
			raw:  "  https://TENOR.COM/view/cute-cat-gif-12345  ",
			want: "https://tenor.com/view/cute-cat-gif-12345",
		},
		{
			raw:  "https://7tv.app/emotes/01F6M779000000000000000001",
			want: "https://7tv.app/emotes/01F6M779000000000000000001",
		},
	}
	for _, tc := range validCases {
		got, err := ValidateURL(tc.raw)
		if err != nil {
			t.Errorf("ValidateURL(%q) unexpected err: %v", tc.raw, err)
			continue
		}
		if got.String() != tc.want {
			t.Errorf("ValidateURL(%q) = %q, want %q", tc.raw, got.String(), tc.want)
		}
	}
}

func TestResolveDirectLinksAndGIFPlatforms(t *testing.T) {
	t.Parallel()

	gifBytes := makeSampleGIF(t)
	webpBytes := makeSampleWebP(t)
	pngBytes := makeSamplePNG(t)

	cert, pool := mustTestCert(
		t,
		"cdn.example.com",
		"giphy.com",
		"media.giphy.com",
		"gph.is",
		"tenor.com",
		"media1.tenor.com",
		"7tv.app",
		"cdn.7tv.app",
		"betterttv.com",
		"cdn.betterttv.net",
		"i.imgur.com",
		"klipy.com",
		"static.klipy.com",
	)

	var htmlHits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch r.Host + r.URL.Path {
		case "cdn.example.com/direct.gif":
			w.Header().Set("Content-Type", "image/gif")
			_, _ = w.Write(gifBytes)
		case "media.giphy.com/media/abc1234567/giphy.webp":
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(webpBytes)
		case "gph.is/short1":
			http.Redirect(w, r, "https://giphy.com/stickers/cat-abc1234567", http.StatusFound)
		case "giphy.com/stickers/cat-abc1234567":
			htmlHits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><meta property="og:image" content="https://media.giphy.com/media/abc1234567/giphy.webp"></head></html>`))
		case "tenor.com/view/cat-dance-gif-999":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!DOCTYPE html><html><head>
				<meta property="og:image" content="https://media1.tenor.com/m/abc/preview.jpg">
				<meta itemprop="contentUrl" content="https://media1.tenor.com/m/abc/cat-dance.gif">
			</head></html>`))
		case "media1.tenor.com/m/abc/cat-dance.gif":
			w.Header().Set("Content-Type", "image/gif")
			_, _ = w.Write(gifBytes)
		case "cdn.7tv.app/emote/01F6M779000000000000000001/4x.webp":
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(webpBytes)
		case "cdn.betterttv.net/emote/5f1b0186cf6d2144653d2970/3x.webp":
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(webpBytes)
		case "i.imgur.com/abcd123.gif":
			w.Header().Set("Content-Type", "image/gif")
			_, _ = w.Write(gifBytes)
		case "klipy.com/stickers/happy-wave":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!DOCTYPE html><html><head>
				<script type="application/ld+json">{"@type":"ImageObject","contentUrl":"https://static.klipy.com/stickers/wave.png"}</script>
			</head></html>`))
		case "static.klipy.com/stickers/wave.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	})

	ts := httptest.NewUnstartedServer(mux)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	defer ts.Close()

	srvAddr := ts.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		LookupIP: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
		RootCAs: pool,
	})

	cases := []struct {
		name         string
		rawURL       string
		wantMIME     string
		wantResolved string
	}{
		{
			name:         "direct gif",
			rawURL:       "https://cdn.example.com/direct.gif",
			wantMIME:     mimeImageGIF,
			wantResolved: "https://cdn.example.com/direct.gif",
		},
		{
			name:         "giphy page fast path",
			rawURL:       "https://giphy.com/stickers/cat-abc1234567",
			wantMIME:     mimeImageWebP,
			wantResolved: "https://media.giphy.com/media/abc1234567/giphy.webp",
		},
		{
			name:         "gph.is shortlink redirect to giphy",
			rawURL:       "https://gph.is/short1",
			wantMIME:     mimeImageWebP,
			wantResolved: "https://media.giphy.com/media/abc1234567/giphy.webp",
		},
		{
			name:         "tenor page prefers animated gif over jpg og:image",
			rawURL:       "https://tenor.com/view/cat-dance-gif-999",
			wantMIME:     mimeImageGIF,
			wantResolved: "https://media1.tenor.com/m/abc/cat-dance.gif",
		},
		{
			name:         "7tv emote spa fast path",
			rawURL:       "https://7tv.app/emotes/01F6M779000000000000000001",
			wantMIME:     mimeImageWebP,
			wantResolved: "https://cdn.7tv.app/emote/01F6M779000000000000000001/4x.webp",
		},
		{
			name:         "bttv emote fast path",
			rawURL:       "https://betterttv.com/emotes/5f1b0186cf6d2144653d2970",
			wantMIME:     mimeImageWebP,
			wantResolved: "https://cdn.betterttv.net/emote/5f1b0186cf6d2144653d2970/3x.webp",
		},
		{
			name:         "imgur gifv wrapper fast path",
			rawURL:       "https://i.imgur.com/abcd123.gifv",
			wantMIME:     mimeImageGIF,
			wantResolved: "https://i.imgur.com/abcd123.gif",
		},
		{
			name:         "klipy json-ld png sticker",
			rawURL:       "https://klipy.com/stickers/happy-wave",
			wantMIME:     mimeImagePNG,
			wantResolved: "https://static.klipy.com/stickers/wave.png",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Resolve(t.Context(), fetcher, tc.rawURL)
			if err != nil {
				t.Fatalf("Resolve(%q) failed: %v", tc.rawURL, err)
			}
			if got.DetectedMIME != tc.wantMIME {
				t.Errorf("DetectedMIME = %q, want %q", got.DetectedMIME, tc.wantMIME)
			}
			if got.ResolvedURL != tc.wantResolved {
				t.Errorf("ResolvedURL = %q, want %q", got.ResolvedURL, tc.wantResolved)
			}
			if len(got.Data) == 0 {
				t.Errorf("expected non-empty media bytes")
			}
		})
	}
}

func TestResolveBlocksSSRFRecursiveHTMLSVGAndOversize(t *testing.T) {
	t.Parallel()

	cert, pool := mustTestCert(t, "evil.example.com", "private-dns.example.com")
	mux := http.NewServeMux()
	mux.HandleFunc("/svg.gif", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/gif")
		_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	})
	mux.HandleFunc("/jpeg.gif", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/gif")
		_, _ = w.Write(append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{'a'}, 32)...))
	})
	mux.HandleFunc("/ssrf-meta", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><meta property="og:image" content="https://private-dns.example.com/secret.gif"></head></html>`))
	})
	mux.HandleFunc("/nested-html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><meta property="og:image" content="https://evil.example.com/inner.gif"></head></html>`))
	})
	mux.HandleFunc("/inner.gif", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><meta property="og:image" content="https://evil.example.com/never.gif"></head></html>`))
	})
	mux.HandleFunc("/oversize.gif", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/gif")
		buf := make([]byte, mediacodec.CustomStickerMaxInputBytes+32)
		copy(buf[:6], "GIF89a")
		_, _ = w.Write(buf)
	})
	mux.HandleFunc("/oversize-html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!DOCTYPE html><html>" + strings.Repeat("x", MaxHTMLPageBytes+64) + "</html>"))
	})
	mux.HandleFunc("/empty-page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!DOCTYPE html><html><head><title>Nothing here</title></head><body>Hi</body></html>"))
	})
	mux.HandleFunc("/redirect-private", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://private-dns.example.com/secret.gif", http.StatusFound)
	})
	mux.HandleFunc("/redirect-port", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example.com:8443/a.gif", http.StatusFound)
	})

	ts := httptest.NewUnstartedServer(mux)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	defer ts.Close()

	srvAddr := ts.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		LookupIP: func(_ context.Context, _, host string) ([]netip.Addr, error) {
			if host == "private-dns.example.com" {
				return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
		RootCAs: pool,
	})

	if _, err := Resolve(t.Context(), fetcher, "https://evil.example.com/svg.gif"); !errors.Is(err, ErrUnsupportedMedia) {
		t.Errorf("svg.gif err = %v, want ErrUnsupportedMedia", err)
	}
	if _, err := Resolve(t.Context(), fetcher, "https://evil.example.com/jpeg.gif"); !errors.Is(err, ErrUnsupportedMedia) {
		t.Errorf("jpeg.gif err = %v, want ErrUnsupportedMedia", err)
	}
	if _, err := Resolve(t.Context(), fetcher, "https://evil.example.com/ssrf-meta"); !errors.Is(err, ErrBlockedURL) {
		t.Errorf("ssrf-meta err = %v, want ErrBlockedURL", err)
	}
	if _, err := Resolve(t.Context(), fetcher, "https://evil.example.com/nested-html"); !errors.Is(err, ErrUnsupportedMedia) {
		t.Errorf("nested-html err = %v, want ErrUnsupportedMedia", err)
	}
	if _, err := Resolve(t.Context(), fetcher, "https://evil.example.com/oversize.gif"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversize.gif err = %v, want ErrTooLarge", err)
	}
	if _, err := Resolve(t.Context(), fetcher, "https://evil.example.com/oversize-html"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversize-html err = %v, want ErrTooLarge", err)
	}
	if _, err := Resolve(t.Context(), fetcher, "https://evil.example.com/empty-page"); !errors.Is(err, ErrNoMediaFound) {
		t.Errorf("empty-page err = %v, want ErrNoMediaFound", err)
	}
	if _, err := Resolve(t.Context(), fetcher, "https://evil.example.com/redirect-private"); !errors.Is(err, ErrBlockedURL) {
		t.Errorf("redirect-private err = %v, want ErrBlockedURL", err)
	}
	if _, err := Resolve(t.Context(), fetcher, "https://evil.example.com/redirect-port"); !errors.Is(err, ErrInvalidURL) && !errors.Is(err, ErrBlockedURL) {
		t.Errorf("redirect-port err = %v, want ErrInvalidURL/ErrBlockedURL", err)
	}
}

func TestExtractHTMLCandidatesRanksMetadataAboveSidebarImg(t *testing.T) {
	t.Parallel()

	base, err := ValidateURL("https://tenor.com/view/sticker-item-gif-1")
	if err != nil {
		t.Fatalf("ValidateURL: %v", err)
	}
	doc := []byte(`<!DOCTYPE html><html><head>
		<meta property="og:image" content="https://media1.tenor.com/m/target/sticker.png">
	</head><body>
		<img src="https://media.tenor.com/sidebar/unrelated-trending.webp">
	</body></html>`)

	cands := extractHTMLCandidates(doc, base)
	if len(cands) < 2 {
		t.Fatalf("expected 2 candidates, got %v", cands)
	}
	if cands[0] != "https://media1.tenor.com/m/target/sticker.png" {
		t.Fatalf("top candidate = %q, want target og:image PNG before sidebar img", cands[0])
	}
}
