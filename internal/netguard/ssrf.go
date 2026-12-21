// Package netguard provides an SSRF-hardened HTTPS fetcher for downloading untrusted
// media and document URLs with binary IP classification, redirect validation, byte caps,
// and magic-byte MIME verification.
package netguard

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	defaultFetchTimeout  = 15 * time.Second
	defaultMaxFetchBytes = 10 << 20 // 10 MiB
	maxRedirects         = 3
)

var (
	// ErrDisallowedURL indicates the target URL violates scheme, userinfo, or host allowlist policy.
	ErrDisallowedURL = errors.New("disallowed target URL")
	// ErrDisallowedIP indicates the target host resolves to a non-public or reserved IP address.
	ErrDisallowedIP = errors.New("disallowed IP address")
	// ErrTooManyRedirects indicates the HTTP redirect chain exceeded the maximum allowed hops.
	ErrTooManyRedirects = errors.New("too many redirects")
	// ErrTooLarge indicates the response body exceeded MaxBytes.
	ErrTooLarge = errors.New("response body exceeds maximum allowed size")
	// ErrDisallowedMIME indicates the detected content MIME type is not in AllowedMIMEs.
	ErrDisallowedMIME = errors.New("disallowed MIME content type")
)

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // RFC 1122 "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // RFC 6598 CGNAT / Shared Address Space
	netip.MustParsePrefix("169.254.0.0/16"),  // RFC 3927 Link-local / Cloud metadata
	netip.MustParsePrefix("192.0.0.0/24"),    // RFC 6890 IETF Protocol Assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // RFC 5737 TEST-NET-1
	netip.MustParsePrefix("192.88.99.0/24"),  // RFC 7526 6to4 Relay Anycast
	netip.MustParsePrefix("198.18.0.0/15"),   // RFC 2544 Benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // RFC 5737 TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // RFC 5737 TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // RFC 1112 Reserved / Broadcast
	netip.MustParsePrefix("64:ff9b::/96"),    // RFC 6052 NAT64
	netip.MustParsePrefix("64:ff9b:1::/48"),  // RFC 8215 NAT64 Local-Use
	netip.MustParsePrefix("::/96"),           // RFC 4291 Deprecated IPv4-compatible IPv6
	netip.MustParsePrefix("100::/64"),        // RFC 6666 Discard-Only
	netip.MustParsePrefix("2001::/32"),       // RFC 4380 Teredo tunneling
	netip.MustParsePrefix("2001:db8::/32"),   // RFC 3849 Documentation
	netip.MustParsePrefix("2002::/16"),       // RFC 3056 6to4
	netip.MustParsePrefix("fec0::/10"),       // RFC 3879 Deprecated site-local
}

// FetchOptions configures host allowlisting, size bounds, MIME checks, and request timeout.
type FetchOptions struct {
	AllowedHosts []string
	MaxBytes     int64
	AllowedMIMEs []string
	Timeout      time.Duration
}

// Fetcher performs SSRF-hardened HTTPS fetches.
type Fetcher struct {
	lookupIP func(ctx context.Context, network, host string) ([]netip.Addr, error)
	dialAddr func(ctx context.Context, network, addr string) (net.Conn, error)
	rootCAs  *x509.CertPool // nil in production; uses system root pool
}

// NewFetcher constructs a production SSRF-hardened Fetcher using the system resolver and dialer.
func NewFetcher() *Fetcher {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	return &Fetcher{
		lookupIP: net.DefaultResolver.LookupNetIP,
		dialAddr: dialer.DialContext,
	}
}

// IsDisallowedAddr reports whether addr is invalid, non-public, loopback, private, link-local,
// CGNAT, benchmarking, multicast, NAT64, or otherwise unsafe for outbound fetching.
func IsDisallowedAddr(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Zone() != "" {
		return true
	}
	addr = addr.Unmap()
	if addr.IsUnspecified() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// Fetch downloads rawURL over HTTPS while enforcing SSRF protections, size limits, and MIME checks.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string, opts FetchOptions) ([]byte, string, error) {
	parsed, err := validateTargetURL(rawURL, opts.AllowedHosts)
	if err != nil {
		return nil, "", err
	}

	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxFetchBytes
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultFetchTimeout
	}

	fetchCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := f.newClient(opts.AllowedHosts, timeout)
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("build request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}

	if resp.ContentLength > maxBytes {
		return nil, "", fmt.Errorf("%w: content-length %d > %d", ErrTooLarge, resp.ContentLength, maxBytes)
	}

	limited := io.LimitReader(resp.Body, maxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", fmt.Errorf("read response body: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("%w: exceeded %d bytes", ErrTooLarge, maxBytes)
	}

	detectedMIME := detectMagicMIME(data)
	if len(opts.AllowedMIMEs) > 0 && !matchesAllowedMIME(detectedMIME, opts.AllowedMIMEs) {
		return nil, detectedMIME, fmt.Errorf("%w: got %q", ErrDisallowedMIME, detectedMIME)
	}

	return data, detectedMIME, nil
}

func (f *Fetcher) newClient(allowedHosts []string, timeout time.Duration) *http.Client {
	transport := &http.Transport{
		DialContext:           f.hardenedDialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
		Proxy:                 nil, // Never inherit ambient HTTP_PROXY/HTTPS_PROXY for SSRF-guarded media fetches.
	}
	if f.rootCAs != nil {
		transport.TLSClientConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    f.rootCAs,
		}
	}

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return ErrTooManyRedirects
			}
			if _, err := validateTargetURL(req.URL.String(), allowedHosts); err != nil {
				return err
			}
			return nil
		},
	}
}

func (f *Fetcher) hardenedDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid address %q", ErrDisallowedURL, addr)
	}
	cleanHost := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")

	var addrs []netip.Addr
	if literalIP, err := netip.ParseAddr(cleanHost); err == nil {
		addrs = []netip.Addr{literalIP}
	} else {
		resolved, err := f.lookupIP(ctx, "ip", cleanHost)
		if err != nil {
			return nil, fmt.Errorf("dns lookup failed for %q: %w", cleanHost, err)
		}
		if len(resolved) == 0 {
			return nil, fmt.Errorf("%w: no IP addresses resolved for %q", ErrDisallowedIP, cleanHost)
		}
		addrs = resolved
	}

	// Reject the target if ANY resolved address is non-public/disallowed.
	for _, a := range addrs {
		if IsDisallowedAddr(a) {
			return nil, fmt.Errorf("%w: %s resolved to disallowed address %s", ErrDisallowedIP, cleanHost, a.String())
		}
	}

	// Dial the first validated IP literal directly to prevent DNS rebinding.
	targetIP := addrs[0].Unmap()
	return f.dialAddr(ctx, network, net.JoinHostPort(targetIP.String(), port))
}

func validateTargetURL(rawURL string, allowedHosts []string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDisallowedURL, err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("%w: only https scheme is permitted", ErrDisallowedURL)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: userinfo is not permitted", ErrDisallowedURL)
	}
	hostname := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if hostname == "" {
		return nil, fmt.Errorf("%w: missing hostname", ErrDisallowedURL)
	}
	if len(allowedHosts) > 0 && !hostMatchesAllowlist(hostname, allowedHosts) {
		return nil, fmt.Errorf("%w: host %q not in allowlist", ErrDisallowedURL, hostname)
	}
	return u, nil
}

func hostMatchesAllowlist(hostname string, allowlist []string) bool {
	for _, rawPattern := range allowlist {
		pattern := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rawPattern), "."))
		if pattern == "" {
			continue
		}
		if strings.HasPrefix(pattern, "*.") {
			suffix := pattern[1:] // ".example.com"
			if len(hostname) > len(suffix) && strings.HasSuffix(hostname, suffix) {
				return true
			}
			continue
		}
		if hostname == pattern {
			return true
		}
	}
	return false
}

func detectMagicMIME(data []byte) string {
	sample := data
	if len(sample) > 512 {
		sample = sample[:512]
	}

	// Check audio container/frame magic bytes before http.DetectContentType
	// so short binary audio headers are not misclassified as text/plain.
	if len(sample) >= 4 && bytes.Equal(sample[:4], []byte("OggS")) {
		return "audio/ogg"
	}
	if len(sample) >= 2 && sample[0] == 0xFF && (sample[1]&0xF6) == 0xF0 {
		return "audio/aac"
	}
	if len(sample) >= 12 && bytes.Equal(sample[4:8], []byte("ftyp")) &&
		(bytes.Equal(sample[8:12], []byte("M4A ")) || bytes.Equal(sample[8:12], []byte("M4B "))) {
		return "audio/mp4"
	}

	detected := http.DetectContentType(sample)
	mediaType, _, err := mime.ParseMediaType(detected)
	if err == nil && mediaType != "" {
		return mediaType
	}
	return "application/octet-stream"
}

func matchesAllowedMIME(detected string, allowed []string) bool {
	for _, a := range allowed {
		candidate := strings.ToLower(strings.TrimSpace(a))
		if candidate == "" {
			continue
		}
		if strings.HasSuffix(candidate, "/*") {
			prefix := strings.TrimSuffix(candidate, "*")
			if strings.HasPrefix(detected, prefix) {
				return true
			}
			continue
		}
		if detected == candidate {
			return true
		}
	}
	return false
}
