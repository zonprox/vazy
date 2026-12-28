// Package config loads and validates Vazy runtime configuration from environment variables and secret files.
package config

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	defaultListenAddr       = "127.0.0.1:8080"
	defaultDataDir          = "/data"
	defaultMasterKeyFile    = "/run/secrets/vazy_master_key"
	defaultR2SyncInterval   = 30 * time.Second
	defaultTimezone         = "Asia/Ho_Chi_Minh"
	defaultMorningBriefTime = "08:00"
	defaultEODDigestTime    = "17:30"
	masterKeySize           = 32
)

// Config holds all validated runtime configuration for Vazy.
type Config struct {
	ListenAddr           string
	DataDir              string
	DBPath               string
	MasterKey            []byte
	RequireSetupCode     bool
	TrustCFHeaders       bool
	RequireTurnstile     bool
	AllowMicRecording    bool
	TurnstileSiteKey     string
	TurnstileSecret      string
	TurnstileHostnames   []string
	AllowedOrigins       []string
	R2SyncEndpoint       string
	R2SyncInterval       time.Duration
	R2BlobsEndpoint      string
	AIGatewayURL         string
	Timezone             string
	MorningBriefCron     string
	EODDigestCron        string
	PublicWebhookBaseURL string
}

// LoadFromEnv loads and validates configuration from process environment variables and secret files.
func LoadFromEnv() (Config, error) {
	return Load(os.Getenv, os.ReadFile)
}

// Load loads and validates configuration using the provided environment lookup and file reader functions.
func Load(getenv func(string) string, readFile func(string) ([]byte, error)) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if readFile == nil {
		readFile = os.ReadFile
	}

	cfg := Config{
		ListenAddr:           firstNonEmpty(strings.TrimSpace(getenv("VAZY_LISTEN_ADDR")), defaultListenAddr),
		DataDir:              filepath.Clean(firstNonEmpty(strings.TrimSpace(getenv("VAZY_DATA_DIR")), defaultDataDir)),
		TurnstileSiteKey:     strings.TrimSpace(getenv("TURNSTILE_SITE_KEY")),
		TurnstileSecret:      strings.TrimSpace(getenv("TURNSTILE_SECRET")),
		R2SyncEndpoint:       strings.TrimSpace(getenv("VAZY_R2_SYNC_URL")),
		R2SyncInterval:       defaultR2SyncInterval,
		R2BlobsEndpoint:      strings.TrimSpace(getenv("VAZY_R2_BLOBS_URL")),
		AIGatewayURL:         strings.TrimSpace(getenv("VAZY_AI_GATEWAY_URL")),
		Timezone:             firstNonEmpty(strings.TrimSpace(getenv("VAZY_TZ")), defaultTimezone),
		MorningBriefCron:     firstNonEmpty(strings.TrimSpace(getenv("VAZY_MORNING_BRIEF_CRON")), defaultMorningBriefTime),
		EODDigestCron:        firstNonEmpty(strings.TrimSpace(getenv("VAZY_EOD_DIGEST_CRON")), defaultEODDigestTime),
		PublicWebhookBaseURL: strings.TrimSpace(getenv("VAZY_PUBLIC_BASE_URL")),
	}
	cfg.DBPath = filepath.Join(cfg.DataDir, "vazy.db")

	var err error
	if cfg.RequireSetupCode, err = parseBoolEnv(getenv("VAZY_REQUIRE_SETUP_CODE")); err != nil {
		return Config{}, fmt.Errorf("VAZY_REQUIRE_SETUP_CODE: %w", err)
	}
	if cfg.TrustCFHeaders, err = parseBoolEnv(getenv("VAZY_TRUST_CF_HEADERS")); err != nil {
		return Config{}, fmt.Errorf("VAZY_TRUST_CF_HEADERS: %w", err)
	}
	if cfg.RequireTurnstile, err = parseBoolEnv(getenv("VAZY_REQUIRE_TURNSTILE")); err != nil {
		return Config{}, fmt.Errorf("VAZY_REQUIRE_TURNSTILE: %w", err)
	}
	if cfg.AllowMicRecording, err = parseBoolEnv(getenv("VAZY_ALLOW_MIC_RECORDING")); err != nil {
		return Config{}, fmt.Errorf("VAZY_ALLOW_MIC_RECORDING: %w", err)
	}

	if rawInterval := strings.TrimSpace(getenv("VAZY_R2_SYNC_INTERVAL")); rawInterval != "" {
		d, err := time.ParseDuration(rawInterval)
		if err != nil {
			return Config{}, fmt.Errorf("VAZY_R2_SYNC_INTERVAL: %w", err)
		}
		cfg.R2SyncInterval = d
	}

	cfg.TurnstileHostnames = parseCSV(getenv("VAZY_TURNSTILE_HOSTNAMES"))
	cfg.AllowedOrigins = parseCSV(getenv("VAZY_ALLOWED_ORIGINS"))

	rawKey, err := loadRawMasterKey(getenv, readFile)
	if err != nil {
		return Config{}, err
	}
	cfg.MasterKey, err = decodeMasterKey(rawKey)
	if err != nil {
		return Config{}, err
	}

	if err := cfg.validateAndNormalize(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// IsLoopbackListen reports whether addr binds strictly to a loopback host (127.0.0.1, ::1, or localhost).
func IsLoopbackListen(addr string) bool {
	host := strings.TrimSpace(addr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return ip.Unmap().IsLoopback()
}

func (c *Config) validateAndNormalize() error {
	host, port, err := net.SplitHostPort(c.ListenAddr)
	if err != nil {
		return fmt.Errorf("invalid VAZY_LISTEN_ADDR %q: %w", c.ListenAddr, err)
	}
	if portNum, err := strconv.Atoi(port); err != nil || portNum < 1 || portNum > 65535 {
		return fmt.Errorf("invalid port in VAZY_LISTEN_ADDR %q", c.ListenAddr)
	}

	if !IsLoopbackListen(c.ListenAddr) {
		c.RequireSetupCode = true
	}

	if err := c.validateTurnstile(); err != nil {
		return err
	}

	if c.R2SyncEndpoint != "" {
		if err := validateHTTPURL(c.R2SyncEndpoint, true); err != nil {
			return fmt.Errorf("invalid VAZY_R2_SYNC_URL: %w", err)
		}
		if c.R2SyncInterval < time.Second {
			return errors.New("VAZY_R2_SYNC_INTERVAL must be >= 1s")
		}
	}

	if c.R2BlobsEndpoint != "" {
		if err := validateHTTPURL(c.R2BlobsEndpoint, true); err != nil {
			return fmt.Errorf("invalid VAZY_R2_BLOBS_URL: %w", err)
		}
	}

	if c.AIGatewayURL != "" {
		if err := validateHTTPURL(c.AIGatewayURL, true); err != nil {
			return fmt.Errorf("invalid VAZY_AI_GATEWAY_URL: %w", err)
		}
	}

	if c.PublicWebhookBaseURL != "" {
		if err := validateHTTPURL(c.PublicWebhookBaseURL, false); err != nil {
			return fmt.Errorf("invalid VAZY_PUBLIC_BASE_URL (must be https): %w", err)
		}
	}

	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return fmt.Errorf("invalid VAZY_TZ %q: %w", c.Timezone, err)
	}

	if _, err := time.Parse("15:04", c.MorningBriefCron); err != nil {
		return fmt.Errorf("invalid VAZY_MORNING_BRIEF_CRON %q (expected HH:MM): %w", c.MorningBriefCron, err)
	}
	if _, err := time.Parse("15:04", c.EODDigestCron); err != nil {
		return fmt.Errorf("invalid VAZY_EOD_DIGEST_CRON %q (expected HH:MM): %w", c.EODDigestCron, err)
	}

	if len(c.AllowedOrigins) > 0 {
		normalized := make([]string, 0, len(c.AllowedOrigins))
		for _, raw := range c.AllowedOrigins {
			norm, err := normalizeOrigin(raw)
			if err != nil {
				return fmt.Errorf("invalid VAZY_ALLOWED_ORIGINS entry %q: %w", raw, err)
			}
			normalized = append(normalized, norm)
		}
		c.AllowedOrigins = dedupStrings(normalized)
	} else {
		c.AllowedOrigins = deriveDefaultOrigins(host, port, c.TurnstileHostnames, c.RequireTurnstile)
	}

	return nil
}

func (c *Config) validateTurnstile() error {
	anyTurnstile := c.RequireTurnstile || c.TurnstileSiteKey != "" || c.TurnstileSecret != "" || len(c.TurnstileHostnames) > 0
	if !anyTurnstile {
		return nil
	}
	if c.TurnstileSiteKey == "" {
		return errors.New("TURNSTILE_SITE_KEY is required when Turnstile is enabled or partially configured")
	}
	if c.TurnstileSecret == "" {
		return errors.New("TURNSTILE_SECRET is required when Turnstile is enabled or partially configured")
	}
	if len(c.TurnstileHostnames) == 0 {
		return errors.New("VAZY_TURNSTILE_HOSTNAMES must be non-empty when Turnstile is enabled")
	}

	normalized := make([]string, 0, len(c.TurnstileHostnames))
	for _, rawHost := range c.TurnstileHostnames {
		h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rawHost)), ".")
		if h == "" || strings.Contains(h, "://") || strings.Contains(h, ":") || strings.ContainsAny(h, "/?#\\") {
			return fmt.Errorf("invalid VAZY_TURNSTILE_HOSTNAMES entry %q", rawHost)
		}
		if (c.RequireTurnstile || !IsLoopbackListen(c.ListenAddr)) && isLoopbackHostname(h) {
			return fmt.Errorf("VAZY_TURNSTILE_HOSTNAMES must not contain loopback host %q on non-loopback or production deployments", rawHost)
		}
		normalized = append(normalized, h)
	}
	c.TurnstileHostnames = dedupStrings(normalized)
	return nil
}

func isLoopbackHostname(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	trimmed := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if ip, err := netip.ParseAddr(trimmed); err == nil {
		return ip.Unmap().IsLoopback()
	}
	return false
}

func loadRawMasterKey(getenv func(string) string, readFile func(string) ([]byte, error)) (string, error) {
	if v := strings.TrimSpace(getenv("VAZY_MASTER_KEY")); v != "" {
		return v, nil
	}
	keyFile := strings.TrimSpace(getenv("VAZY_MASTER_KEY_FILE"))
	if keyFile != "" {
		b, err := readFile(filepath.Clean(keyFile))
		if err != nil {
			return "", fmt.Errorf("failed reading VAZY_MASTER_KEY_FILE %q: %w", keyFile, err)
		}
		val := strings.TrimSpace(string(b))
		if val == "" {
			return "", fmt.Errorf("VAZY_MASTER_KEY_FILE %q is empty", keyFile)
		}
		return val, nil
	}
	if b, err := readFile(defaultMasterKeyFile); err == nil {
		if val := strings.TrimSpace(string(b)); val != "" {
			return val, nil
		}
	}
	return "", errors.New("VAZY_MASTER_KEY (or VAZY_MASTER_KEY_FILE / /run/secrets/vazy_master_key) is required")
}

func decodeMasterKey(raw string) ([]byte, error) {
	if raw == "" {
		return nil, errors.New("master key must not be empty")
	}

	if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) >= masterKeySize {
		return normalizeKeyMaterial(decoded)
	}

	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := enc.DecodeString(raw); err == nil && len(decoded) >= masterKeySize {
			return normalizeKeyMaterial(decoded)
		}
	}

	if len(raw) >= masterKeySize {
		// Deterministic Argon2id derivation for >= 32-char passphrases across ephemeral container boots.
		key := argon2.IDKey([]byte(raw), []byte("vazy-master-passphrase-v1"), 3, 64*1024, 2, masterKeySize)
		return key, nil
	}

	return nil, fmt.Errorf("VAZY_MASTER_KEY must decode to >= %d bytes (64 hex chars, base64, or >= 32-char passphrase)", masterKeySize)
}

func normalizeKeyMaterial(decoded []byte) ([]byte, error) {
	if len(decoded) == masterKeySize {
		out := make([]byte, masterKeySize)
		copy(out, decoded)
		return out, nil
	}
	return hkdf.Key(sha256.New, decoded, nil, "vazy-master-key-normalize-v1", masterKeySize)
}

func parseBoolEnv(raw string) (bool, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false, nil
	}
	return strconv.ParseBool(s)
}

func parseCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func validateHTTPURL(raw string, allowHTTP bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.User != nil {
		return errors.New("URL must not contain userinfo")
	}
	if u.Host == "" {
		return errors.New("URL must include host")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if !allowHTTP {
			return errors.New("http scheme is not permitted; https required")
		}
		return nil
	default:
		return fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
}

func normalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	if u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("origin must contain only scheme and host[:port]")
	}
	return scheme + "://" + strings.ToLower(u.Host), nil
}

func deriveDefaultOrigins(host, port string, turnstileHosts []string, requireTurnstile bool) []string {
	var origins []string
	// In production Turnstile-gated deployments with explicit hostnames, do not implicitly
	// allow cleartext loopback origins; trust only the configured HTTPS Turnstile hostnames.
	if !requireTurnstile || len(turnstileHosts) == 0 {
		cleanHost := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
		switch cleanHost {
		case "", "0.0.0.0", "::":
			origins = append(origins, "http://127.0.0.1:"+port, "http://localhost:"+port)
		default:
			if strings.Contains(cleanHost, ":") {
				origins = append(origins, "http://["+cleanHost+"]:"+port)
			} else {
				origins = append(origins, "http://"+cleanHost+":"+port)
			}
			if cleanHost == "127.0.0.1" {
				origins = append(origins, "http://localhost:"+port)
			}
		}
	}
	for _, th := range turnstileHosts {
		origins = append(origins, "https://"+strings.ToLower(th))
	}
	return dedupStrings(origins)
}

func dedupStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, item := range in {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
