package config

import (
	"bytes"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

func testEnv(kv map[string]string) func(string) string {
	return func(k string) string {
		return kv[k]
	}
}

func noFiles(string) ([]byte, error) {
	return nil, errors.New("not found")
}

func TestIsLoopbackListen(t *testing.T) {
	t.Parallel()

	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:8080", true},
		{"[::1]:8080", true},
		{"localhost:8080", true},
		{"0.0.0.0:8080", false},
		{"[::]:8080", false},
		{"192.168.1.10:8080", false},
		{"", false},
	}

	for _, tc := range cases {
		if got := IsLoopbackListen(tc.addr); got != tc.want {
			t.Errorf("IsLoopbackListen(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestLoadMasterKeyAndDefaults(t *testing.T) {
	t.Parallel()

	hexKey := strings.Repeat("ab", 32)
	cfg, err := Load(testEnv(map[string]string{
		"VAZY_MASTER_KEY": hexKey,
	}), noFiles)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	wantBytes, _ := hex.DecodeString(hexKey)
	if !bytes.Equal(cfg.MasterKey, wantBytes) {
		t.Fatalf("MasterKey mismatch")
	}
	if cfg.ListenAddr != "127.0.0.1:8080" {
		t.Errorf("ListenAddr = %q", cfg.ListenAddr)
	}
	if cfg.DBPath != "/data/vazy.db" {
		t.Errorf("DBPath = %q", cfg.DBPath)
	}
	if cfg.RequireSetupCode {
		t.Errorf("expected RequireSetupCode=false on loopback")
	}
	if cfg.AllowMicRecording {
		t.Errorf("expected AllowMicRecording=false by default")
	}
	if cfg.R2SyncInterval != 30*time.Second {
		t.Errorf("R2SyncInterval = %v", cfg.R2SyncInterval)
	}
	if !slices.Contains(cfg.AllowedOrigins, "http://127.0.0.1:8080") {
		t.Errorf("AllowedOrigins missing local origin: %v", cfg.AllowedOrigins)
	}
}

func TestLoadNonLoopbackForcesSetupCode(t *testing.T) {
	t.Parallel()

	cfg, err := Load(testEnv(map[string]string{
		"VAZY_LISTEN_ADDR": "0.0.0.0:8080",
		"VAZY_MASTER_KEY":  strings.Repeat("cd", 32),
	}), noFiles)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.RequireSetupCode {
		t.Fatalf("expected RequireSetupCode=true on 0.0.0.0:8080")
	}
}

func TestLoadMasterKeyFileFallback(t *testing.T) {
	t.Parallel()

	cfg, err := Load(testEnv(map[string]string{
		"VAZY_MASTER_KEY_FILE": "/run/secrets/custom_key",
	}), func(path string) ([]byte, error) {
		if path == "/run/secrets/custom_key" {
			return []byte(strings.Repeat("ef", 32) + "\n"), nil
		}
		return nil, errors.New("missing")
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(cfg.MasterKey) != 32 {
		t.Fatalf("expected 32-byte key, got %d", len(cfg.MasterKey))
	}
}

func TestLoadRejectsInvalidMasterKey(t *testing.T) {
	t.Parallel()

	if _, err := Load(testEnv(map[string]string{}), noFiles); err == nil {
		t.Fatal("expected error when master key is missing")
	}
	if _, err := Load(testEnv(map[string]string{
		"VAZY_MASTER_KEY": "too-short",
	}), noFiles); err == nil {
		t.Fatal("expected error when master key is too short")
	}
}

func TestLoadTurnstileValidation(t *testing.T) {
	t.Parallel()

	base := map[string]string{
		"VAZY_MASTER_KEY": strings.Repeat("11", 32),
	}

	// Partial Turnstile config must fail fast.
	partial := cloneMap(base)
	partial["TURNSTILE_SITE_KEY"] = "1x00000000000000000000AA"
	if _, err := Load(testEnv(partial), noFiles); err == nil {
		t.Fatal("expected error for partial Turnstile config")
	}

	// Loopback hostname rejected when RequireTurnstile=true (including trailing dot or port).
	for _, badHost := range []string{"localhost", "localhost.", "127.0.0.1:8080"} {
		loopbackHost := cloneMap(base)
		loopbackHost["VAZY_REQUIRE_TURNSTILE"] = "true"
		loopbackHost["TURNSTILE_SITE_KEY"] = "1x00000000000000000000AA"
		loopbackHost["TURNSTILE_SECRET"] = "1x0000000000000000000000000000000AA"
		loopbackHost["VAZY_TURNSTILE_HOSTNAMES"] = badHost
		if _, err := Load(testEnv(loopbackHost), noFiles); err == nil {
			t.Fatalf("expected error for %q in VAZY_TURNSTILE_HOSTNAMES when VAZY_REQUIRE_TURNSTILE=true", badHost)
		}
	}

	// Valid Turnstile config succeeds and derives https origin.
	valid := cloneMap(base)
	valid["VAZY_REQUIRE_TURNSTILE"] = "true"
	valid["TURNSTILE_SITE_KEY"] = "1x00000000000000000000AA"
	valid["TURNSTILE_SECRET"] = "1x0000000000000000000000000000000AA"
	valid["VAZY_TURNSTILE_HOSTNAMES"] = "Vazy.Example.com"
	cfg, err := Load(testEnv(valid), noFiles)
	if err != nil {
		t.Fatalf("expected valid Turnstile config to pass, got: %v", err)
	}
	if !slices.Contains(cfg.TurnstileHostnames, "vazy.example.com") {
		t.Errorf("expected normalized hostname, got %v", cfg.TurnstileHostnames)
	}
	if !slices.Contains(cfg.AllowedOrigins, "https://vazy.example.com") {
		t.Errorf("expected derived https origin in AllowedOrigins, got %v", cfg.AllowedOrigins)
	}
}

func TestLoadQuickTunnelProfile(t *testing.T) {
	t.Parallel()

	cfg, err := Load(testEnv(map[string]string{
		"VAZY_LISTEN_ADDR":        "127.0.0.1:8080",
		"VAZY_MASTER_KEY":         strings.Repeat("22", 32),
		"VAZY_REQUIRE_SETUP_CODE": "true",
		"VAZY_TRUST_CF_HEADERS":   "true",
		"VAZY_ALLOWED_ORIGINS":    "https://demo-123.trycloudflare.com, http://127.0.0.1:8080",
	}), noFiles)
	if err != nil {
		t.Fatalf("quick tunnel config failed: %v", err)
	}
	if !cfg.RequireSetupCode || !cfg.TrustCFHeaders {
		t.Fatalf("expected RequireSetupCode and TrustCFHeaders true")
	}
	if len(cfg.AllowedOrigins) != 2 {
		t.Fatalf("expected 2 origins, got %v", cfg.AllowedOrigins)
	}
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	maps.Copy(out, m)
	return out
}

func TestLoadAllowMicRecording(t *testing.T) {
	t.Parallel()

	base := map[string]string{
		"VAZY_MASTER_KEY": strings.Repeat("33", 32),
	}

	on := cloneMap(base)
	on["VAZY_ALLOW_MIC_RECORDING"] = "true"
	cfg, err := Load(testEnv(on), noFiles)
	if err != nil {
		t.Fatalf("Load with VAZY_ALLOW_MIC_RECORDING=true failed: %v", err)
	}
	if !cfg.AllowMicRecording {
		t.Fatal("expected AllowMicRecording=true")
	}

	bad := cloneMap(base)
	bad["VAZY_ALLOW_MIC_RECORDING"] = "not-a-bool"
	if _, err := Load(testEnv(bad), noFiles); err == nil {
		t.Fatal("expected error for invalid VAZY_ALLOW_MIC_RECORDING")
	}
}
