package challenger_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"vazy/internal/netguard"
	"vazy/internal/storage"
)

func TestSSRFBoundaries(t *testing.T) {
	t.Parallel()

	// 1. Binary IPv4-mapped IPv6, CGNAT, metadata, NAT64 classification checks.
	disallowedIPs := []string{
		"::ffff:127.0.0.1",
		"::ffff:7f00:1",
		"::ffff:169.254.169.254",
		"::ffff:100.64.0.1",
		"100.64.0.1",
		"100.127.255.254",
		"169.254.169.254",
		"127.0.0.1",
		"::1",
		"64:ff9b::127.0.0.1",
		"64:ff9b:1::10.0.0.1",
	}
	for _, raw := range disallowedIPs {
		addr, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("ParseAddr(%q): %v", raw, err)
		}
		if !netguard.IsDisallowedAddr(addr) {
			t.Fatalf("IsDisallowedAddr(%q) = false, want true", raw)
		}
	}

	// 2. End-to-end Fetcher URL & literal IP rejection checks.
	fetcher := netguard.NewFetcher()
	urlCases := []struct {
		url     string
		wantErr error
	}{
		{"https://[::ffff:127.0.0.1]/secret", netguard.ErrDisallowedIP},
		{"https://[::ffff:169.254.169.254]/latest/meta-data/", netguard.ErrDisallowedIP},
		{"https://100.64.0.1/admin", netguard.ErrDisallowedIP},
		{"https://user@public.example/file.png", netguard.ErrDisallowedURL},
		{"https://user:pass@public.example/file.png", netguard.ErrDisallowedURL},
		{"http://127.0.0.1:8080/healthz", netguard.ErrDisallowedURL},
		{"http://public.example/redirect", netguard.ErrDisallowedURL},
	}

	for _, tc := range urlCases {
		_, _, err := fetcher.Fetch(t.Context(), tc.url, netguard.FetchOptions{
			Timeout: 2 * time.Second,
		})
		if !errors.Is(err, tc.wantErr) {
			t.Fatalf("Fetch(%q) err = %v, want %v", tc.url, err, tc.wantErr)
		}
	}
}

func TestVaultCrossEntityAndCrossPurposeSwapRejected(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "vault.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, testMasterKey(31))
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	if err := vault.Seal(t.Context(), storage.PurposeZaloSession, "acct-1", 1, []byte("session-secret-1")); err != nil {
		t.Fatalf("Seal acct-1 session: %v", err)
	}
	if err := vault.Seal(t.Context(), storage.PurposeZaloSession, "acct-2", 1, []byte("session-secret-2")); err != nil {
		t.Fatalf("Seal acct-2 session: %v", err)
	}
	if err := vault.Seal(t.Context(), storage.PurposeZaloProxy, "acct-1", 1, []byte("socks5h://proxy.internal:1080")); err != nil {
		t.Fatalf("Seal acct-1 proxy: %v", err)
	}

	var nonce2, ct2 []byte
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT nonce_12b, ciphertext FROM vault_secrets WHERE key_id = ?
	`, storage.PurposeZaloSession+":acct-2").Scan(&nonce2, &ct2); err != nil {
		t.Fatalf("read acct-2 ciphertext: %v", err)
	}

	var nonceProxy, ctProxy []byte
	if err := db.SQL().QueryRowContext(t.Context(), `
		SELECT nonce_12b, ciphertext FROM vault_secrets WHERE key_id = ?
	`, storage.PurposeZaloProxy+":acct-1").Scan(&nonceProxy, &ctProxy); err != nil {
		t.Fatalf("read acct-1 proxy ciphertext: %v", err)
	}

	// 1. Cross-entity ciphertext swap (acct-2 -> acct-1) MUST fail GCM AAD verification.
	if _, err := db.SQL().ExecContext(t.Context(), `
		UPDATE vault_secrets SET nonce_12b = ?, ciphertext = ? WHERE key_id = ?
	`, nonce2, ct2, storage.PurposeZaloSession+":acct-1"); err != nil {
		t.Fatalf("swap cross-entity ciphertext: %v", err)
	}
	if _, err := vault.Open(t.Context(), storage.PurposeZaloSession, "acct-1"); !errors.Is(err, storage.ErrVaultAuthFailed) {
		t.Fatalf("expected ErrVaultAuthFailed on cross-entity swap, got %v", err)
	}

	// 2. Cross-purpose ciphertext swap (zalo_proxy:acct-1 -> zalo_session:acct-2) MUST fail GCM AAD verification.
	if _, err := db.SQL().ExecContext(t.Context(), `
		UPDATE vault_secrets SET nonce_12b = ?, ciphertext = ? WHERE key_id = ?
	`, nonceProxy, ctProxy, storage.PurposeZaloSession+":acct-2"); err != nil {
		t.Fatalf("swap cross-purpose ciphertext: %v", err)
	}
	if _, err := vault.Open(t.Context(), storage.PurposeZaloSession, "acct-2"); !errors.Is(err, storage.ErrVaultAuthFailed) {
		t.Fatalf("expected ErrVaultAuthFailed on cross-purpose swap, got %v", err)
	}
}

func TestR2SnapshotBitflipTamperRejected(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	srcPath := filepath.Join(tmpDir, "source.db")
	db, err := storage.Open(t.Context(), srcPath)
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO admin_accounts (id, username, display_name, password_hash, preferred_locale, created_at, updated_at)
		VALUES (1, 'owner', 'Owner', 'hash', 'en', 1700000000, 1700000000)
	`); err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	db.MarkDirty()

	var (
		mu       sync.Mutex
		snapshot []byte
	)
	r2Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			snapshot = body
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			mu.Lock()
			data := append([]byte(nil), snapshot...)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer r2Srv.Close()

	masterKey := testMasterKey(77)
	syncer, err := storage.NewR2Syncer(r2Srv.URL+"/snapshots/vazy.db.enc", 5*time.Second, srcPath, masterKey, nil)
	if err != nil {
		t.Fatalf("NewR2Syncer: %v", err)
	}
	syncer.AttachDB(db)
	if err := syncer.FlushNow(t.Context()); err != nil {
		t.Fatalf("FlushNow: %v", err)
	}

	mu.Lock()
	validBlob := append([]byte(nil), snapshot...)
	mu.Unlock()
	if !bytes.HasPrefix(validBlob, []byte("VAZYENC1")) {
		t.Fatalf("missing VAZYENC1 magic header")
	}

	// Probe 1-byte bitflips across header, version, nonce, ciphertext body, and trailing GCM tag.
	positions := []struct {
		name string
		idx  int
	}{
		{"magic_header", 4},
		{"version", 11},
		{"nonce", 16},
		{"ciphertext_body", 32},
		{"gcm_tag", len(validBlob) - 1},
	}

	for _, pos := range positions {
		tampered := append([]byte(nil), validBlob...)
		tampered[pos.idx] ^= 0x01
		mu.Lock()
		snapshot = tampered
		mu.Unlock()

		restorePath := filepath.Join(t.TempDir(), "restored.db")
		restorer, err := storage.NewR2Syncer(r2Srv.URL+"/snapshots/vazy.db.enc", 5*time.Second, restorePath, masterKey, nil)
		if err != nil {
			t.Fatalf("NewR2Syncer(%s): %v", pos.name, err)
		}
		if err := restorer.RestoreOnBoot(t.Context()); !errors.Is(err, storage.ErrSnapshotCorrupt) {
			t.Fatalf("bitflip at %s (idx=%d): expected ErrSnapshotCorrupt, got %v", pos.name, pos.idx, err)
		}
		if _, statErr := os.Stat(restorePath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("bitflip at %s wrote restorePath despite auth failure", pos.name)
		}
	}
}

func TestFetcherStreamSSRFBoundaryAndRange(t *testing.T) {
	t.Parallel()

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "media.zadn.vn"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"media.zadn.vn"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, _ := x509.MarshalECPrivateKey(priv)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("X509KeyPair: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)

	mp4Data := append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, bytes.Repeat([]byte("A"), 256)...)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/clip.mp4":
			w.Header().Set("Accept-Ranges", "bytes")
			if r.Header.Get("Range") == "bytes=0-15" {
				w.Header().Set("Content-Range", "bytes 0-15/"+strconv.Itoa(len(mp4Data)))
				w.Header().Set("Content-Length", "16")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(mp4Data[:16])
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(mp4Data)
		case "/redirect-private":
			http.Redirect(w, r, "https://metadata.internal/token", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{tlsCert}}
	srv.StartTLS()
	defer srv.Close()

	srvAddr := srv.Listener.Addr().String()
	fetcher := netguard.NewFetcherWithHooks(netguard.FetcherHooks{
		RootCAs: pool,
		LookupIP: func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
			if host == "media.zadn.vn" {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		},
		DialAddr: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srvAddr)
		},
	})

	// 1. Disallowed Range syntax & SSRF targets fail cleanly.
	if _, err := fetcher.FetchStream(t.Context(), "https://media.zadn.vn/clip.mp4", 1<<20, "bytes=0-10, 20-30"); !errors.Is(err, netguard.ErrInvalidRange) {
		t.Fatalf("multi-part range err = %v, want ErrInvalidRange", err)
	}
	if _, err := fetcher.FetchStream(t.Context(), "https://[::ffff:127.0.0.1]/clip.mp4", 1<<20, ""); !errors.Is(err, netguard.ErrDisallowedIP) {
		t.Fatalf("IPv4-mapped IPv6 err = %v, want ErrDisallowedIP", err)
	}
	if _, err := fetcher.FetchStream(t.Context(), "https://media.zadn.vn/redirect-private", 1<<20, ""); !errors.Is(err, netguard.ErrDisallowedIP) {
		t.Fatalf("SSRF redirect err = %v, want ErrDisallowedIP", err)
	}

	// 2. Valid Range stream yields 206, video/mp4 magic MIME, and exact 16-byte slice.
	res, err := fetcher.FetchStream(t.Context(), "https://media.zadn.vn/clip.mp4", 1<<20, "bytes=0-15")
	if err != nil {
		t.Fatalf("FetchStream range: %v", err)
	}
	got, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusPartialContent || res.DetectedMIME != "video/mp4" || !bytes.Equal(got, mp4Data[:16]) {
		t.Fatalf("unexpected stream result: status=%d mime=%q len=%d", res.StatusCode, res.DetectedMIME, len(got))
	}
}
