// Package auth implements atomic first-run admin setup, Argon2id operator authentication,
// session management, rate limiting, and Cloudflare Turnstile Siteverify verification.
package auth

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"uuid"
)

const (
	defaultTurnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	turnstileTimeout          = 10 * time.Second
	maxSiteverifyBodyBytes    = 64 << 10 // 64 KiB
)

var (
	// ErrTurnstileFailed indicates Cloudflare Turnstile verification failed or could not be completed.
	ErrTurnstileFailed = errors.New("turnstile verification failed")
)

type siteverifyResponse struct {
	Success     bool     `json:"success"`
	Action      string   `json:"action"`
	Hostname    string   `json:"hostname"`
	ErrorCodes  []string `json:"error-codes"`
	ChallengeTS string   `json:"challenge_ts"`
}

// TurnstileVerifier verifies Cloudflare Turnstile response tokens against Cloudflare Siteverify.
type TurnstileVerifier struct {
	enabled          bool
	secret           string
	allowedHostnames []string
	verifyURL        string
	client           *http.Client
}

// NewTurnstileVerifier constructs a TurnstileVerifier. If required is false and siteKey/secret are empty,
// Enabled() returns false and Verify is a no-op.
func NewTurnstileVerifier(required bool, siteKey, secret string, allowedHostnames []string) (*TurnstileVerifier, error) {
	enabled := required || siteKey != "" || secret != ""
	if !enabled {
		return &TurnstileVerifier{enabled: false}, nil
	}
	if strings.TrimSpace(siteKey) == "" || strings.TrimSpace(secret) == "" || len(allowedHostnames) == 0 {
		return nil, errors.New("turnstile requires siteKey, secret, and allowedHostnames when enabled")
	}

	normalized := make([]string, 0, len(allowedHostnames))
	for _, h := range allowedHostnames {
		clean := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
		if clean != "" {
			normalized = append(normalized, clean)
		}
	}
	if len(normalized) == 0 {
		return nil, errors.New("turnstile allowedHostnames must not be empty")
	}

	return &TurnstileVerifier{
		enabled:          true,
		secret:           secret,
		allowedHostnames: normalized,
		verifyURL:        defaultTurnstileVerifyURL,
		client: &http.Client{
			Timeout: turnstileTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// Enabled reports whether Turnstile verification is active.
func (v *TurnstileVerifier) Enabled() bool {
	return v != nil && v.enabled
}

// Verify validates a single-use Turnstile token against Cloudflare Siteverify, checking
// success, exact expectedAction, and allowed hostname. Always fails closed on error or timeout.
func (v *TurnstileVerifier) Verify(ctx context.Context, token, expectedAction, remoteIP string) error {
	if !v.Enabled() {
		return nil
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return fmt.Errorf("%w: missing turnstile token", ErrTurnstileFailed)
	}
	if len(token) > 2048 {
		return fmt.Errorf("%w: token exceeds maximum length", ErrTurnstileFailed)
	}

	form := url.Values{}
	form.Set("secret", v.secret)
	form.Set("response", token)
	form.Set("idempotency_key", uuid.NewV4().String())
	if ip := strings.TrimSpace(remoteIP); ip != "" {
		form.Set("remoteip", ip)
	}

	reqCtx, cancel := context.WithTimeout(ctx, turnstileTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, v.verifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("%w: build siteverify request: %w", ErrTurnstileFailed, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: siteverify request: %w", ErrTurnstileFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: siteverify HTTP %d", ErrTurnstileFailed, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSiteverifyBodyBytes))
	if err != nil {
		return fmt.Errorf("%w: read siteverify response: %w", ErrTurnstileFailed, err)
	}

	var parsed siteverifyResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return fmt.Errorf("%w: decode siteverify response: %w", ErrTurnstileFailed, err)
	}

	if !parsed.Success {
		return fmt.Errorf("%w: rejected (%s)", ErrTurnstileFailed, strings.Join(parsed.ErrorCodes, ","))
	}

	if expectedAction != "" && parsed.Action != expectedAction {
		return fmt.Errorf("%w: action mismatch (got %q, want %q)", ErrTurnstileFailed, parsed.Action, expectedAction)
	}

	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(parsed.Hostname), "."))
	if !v.isHostnameAllowed(host) {
		return fmt.Errorf("%w: hostname %q not in allowlist", ErrTurnstileFailed, parsed.Hostname)
	}

	return nil
}

func (v *TurnstileVerifier) isHostnameAllowed(host string) bool {
	if host == "" {
		return false
	}
	return slices.Contains(v.allowedHostnames, host)
}

// ClientIP extracts the caller IP address, trusting CF-Connecting-IP ONLY when trustCFHeaders is true.
func ClientIP(r *http.Request, trustCFHeaders bool) string {
	if r == nil {
		return ""
	}
	if trustCFHeaders {
		if cfIP := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cfIP != "" {
			if ip := net.ParseIP(cfIP); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}
