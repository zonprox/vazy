package challenger_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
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
		if _, statErr := os.Stat(restorePath); !os.IsNotExist(statErr) {
			t.Fatalf("bitflip at %s wrote restorePath despite auth failure", pos.name)
		}
	}
}
