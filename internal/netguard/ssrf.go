// Package netguard provides an SSRF-hardened HTTPS fetcher for downloading untrusted
// media and document URLs with binary IP classification, redirect validation, byte caps,
// and magic-byte MIME verification.
package netguard

import (
	"bufio"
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
	"sync"
	"time"
)

const (
	defaultFetchTimeout  = 15 * time.Second
	perIPDialTimeout     = 4 * time.Second
	defaultMaxFetchBytes = 10 << 20 // 10 MiB
	defaultMaxStreamSize = 25 << 20 // 25 MiB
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
	// ErrInvalidRange indicates a malformed or multi-part HTTP Range header.
	ErrInvalidRange = errors.New("invalid HTTP range header")
	// ErrRangeNotSatisfiable indicates upstream returned 416 Range Not Satisfiable.
	ErrRangeNotSatisfiable = errors.New("requested range not satisfiable")
)

// HTTPStatusError indicates an unexpected non-2xx HTTP status code from upstream.
type HTTPStatusError struct {
	StatusCode int
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("unexpected HTTP status %d", e.StatusCode)
}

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
	netip.MustParsePrefix("2001:2::/48"),     // RFC 5180 Benchmarking
	netip.MustParsePrefix("2001:10::/28"),    // RFC 4843 ORCHID
	netip.MustParsePrefix("2001:20::/28"),    // RFC 7343 ORCHIDv2
	netip.MustParsePrefix("2001:db8::/32"),   // RFC 3849 Documentation
	netip.MustParsePrefix("2002::/16"),       // RFC 3056 6to4
	netip.MustParsePrefix("3fff::/20"),       // RFC 9637 Documentation
	netip.MustParsePrefix("::ffff:0:0:0/96"), // RFC 8215 IPv4-translated
	netip.MustParsePrefix("fec0::/10"),       // RFC 3879 Deprecated site-local
}

// FetchOptions configures host allowlisting, size bounds, MIME checks, URL policy, and request timeout.
type FetchOptions struct {
	AllowedHosts    []string
	MaxBytes        int64
	MaxBytesForMIME func(detectedMIME string) int64
	AllowedMIMEs    []string
	Timeout         time.Duration
	ValidateURL     func(u *url.URL) error
	Accept          string
	UserAgent       string
}

// FetchResult contains the downloaded bytes and verified transport/content metadata.
type FetchResult struct {
	Data         []byte
	DetectedMIME string
	ContentType  string
	FinalURL     string
}

// Fetcher performs SSRF-hardened HTTPS fetches with a shared, connection-pooled
// transport whose DialContext enforces binary IP validation on every new connection.
type Fetcher struct {
	lookupIP func(ctx context.Context, network, host string) ([]netip.Addr, error)
	dialAddr func(ctx context.Context, network, addr string) (net.Conn, error)
	rootCAs  *x509.CertPool // nil in production; uses system root pool

	transportOnce   sync.Once
	sharedTransport *http.Transport
}

// CloseIdleConnections closes any idle pooled connections held by the Fetcher.
func (f *Fetcher) CloseIdleConnections() {
	if f != nil && f.sharedTransport != nil {
		f.sharedTransport.CloseIdleConnections()
	}
}

func (f *Fetcher) getSharedTransport() *http.Transport {
	f.transportOnce.Do(func() {
		tr := &http.Transport{
			DialContext:           f.hardenedDialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          128,
			MaxIdleConnsPerHost:   32,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: defaultFetchTimeout,
			Proxy:                 nil, // Never inherit ambient HTTP_PROXY/HTTPS_PROXY for SSRF-guarded media fetches.
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
				RootCAs:    f.rootCAs,
			},
		}
		f.sharedTransport = tr
	})
	return f.sharedTransport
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

// FetcherHooks overrides network resolution, dialing, and trust roots for isolated testing.
// IsDisallowedAddr still executes unconditionally on every resolved IP address.
type FetcherHooks struct {
	LookupIP func(ctx context.Context, network, host string) ([]netip.Addr, error)
	DialAddr func(ctx context.Context, network, addr string) (net.Conn, error)
	RootCAs  *x509.CertPool
}

// NewFetcherWithHooks constructs a Fetcher with custom resolution/dial hooks.
func NewFetcherWithHooks(hooks FetcherHooks) *Fetcher {
	f := NewFetcher()
	if hooks.LookupIP != nil {
		f.lookupIP = hooks.LookupIP
	}
	if hooks.DialAddr != nil {
		f.dialAddr = hooks.DialAddr
	}
	if hooks.RootCAs != nil {
		f.rootCAs = hooks.RootCAs
	}
	return f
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

// StreamResult represents an SSRF-verified streaming response with a 512-byte magic-byte peek.
type StreamResult struct {
	Body          io.ReadCloser
	StatusCode    int
	DetectedMIME  string
	ContentLength int64
	ContentRange  string
	AcceptRanges  string
}

type streamLimitReadCloser struct {
	r        *bufio.Reader
	closer   io.Closer
	maxBytes int64
	read     int64
}

func (s *streamLimitReadCloser) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.read += int64(n)
	if s.read > s.maxBytes {
		return 0, fmt.Errorf("%w: exceeded %d bytes", ErrTooLarge, s.maxBytes)
	}
	return n, err
}

func (s *streamLimitReadCloser) Close() error {
	return s.closer.Close()
}

// FetchStream opens an SSRF-hardened streaming HTTPS GET request (supporting single-range requests)
// without buffering large payloads in memory. Callers must close result.Body.
func (f *Fetcher) FetchStream(ctx context.Context, rawURL string, maxBytes int64, rangeHeader string) (*StreamResult, error) {
	return f.FetchStreamWithAllowedHosts(ctx, rawURL, maxBytes, rangeHeader, nil)
}

// FetchStreamWithAllowedHosts opens an SSRF-hardened streaming HTTPS GET request while enforcing
// allowedHosts on both the initial URL and every HTTP redirect hop.
func (f *Fetcher) FetchStreamWithAllowedHosts(ctx context.Context, rawURL string, maxBytes int64, rangeHeader string, allowedHosts []string) (*StreamResult, error) {
	parsed, err := validateTargetURL(rawURL, allowedHosts)
	if err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxStreamSize
	}

	trimmedRange := strings.TrimSpace(rangeHeader)
	if trimmedRange != "" {
		if !isValidSingleByteRange(trimmedRange) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidRange, trimmedRange)
		}
	}

	client := f.newStreamClient(allowedHosts, defaultFetchTimeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build stream request: %w", err)
	}
	if trimmedRange != "" {
		req.Header.Set("Range", trimmedRange)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		_ = resp.Body.Close()
		return nil, ErrRangeNotSatisfiable
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		_ = resp.Body.Close()
		return nil, &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	if resp.ContentLength > maxBytes {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: content-length %d > %d", ErrTooLarge, resp.ContentLength, maxBytes)
	}

	limited := io.LimitReader(resp.Body, maxBytes+1)
	br := bufio.NewReaderSize(limited, 4096)
	peek, peekErr := br.Peek(512)
	if peekErr != nil && !errors.Is(peekErr, io.EOF) && !errors.Is(peekErr, bufio.ErrBufferFull) {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("peek response stream: %w", peekErr)
	}

	return &StreamResult{
		Body: &streamLimitReadCloser{
			r:        br,
			closer:   resp.Body,
			maxBytes: maxBytes,
		},
		StatusCode:    resp.StatusCode,
		DetectedMIME:  DetectMagicMIME(peek),
		ContentLength: resp.ContentLength,
		ContentRange:  resp.Header.Get("Content-Range"),
		AcceptRanges:  resp.Header.Get("Accept-Ranges"),
	}, nil
}

// Fetch downloads rawURL over HTTPS while enforcing SSRF protections, size limits, and MIME checks.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string, opts FetchOptions) ([]byte, string, error) {
	res, err := f.FetchWithMeta(ctx, rawURL, opts)
	return res.Data, res.DetectedMIME, err
}

// FetchWithMeta downloads rawURL over HTTPS while enforcing SSRF protections, per-hop URL
// validation, early magic-byte MIME checks, per-MIME byte caps, and returns final URL metadata.
func (f *Fetcher) FetchWithMeta(ctx context.Context, rawURL string, opts FetchOptions) (FetchResult, error) {
	parsed, err := validateTargetURL(rawURL, opts.AllowedHosts)
	if err != nil {
		return FetchResult{}, err
	}
	if opts.ValidateURL != nil {
		if err := opts.ValidateURL(parsed); err != nil {
			return FetchResult{}, err
		}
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

	client := f.newClient(opts.AllowedHosts, timeout, opts.ValidateURL)
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return FetchResult{}, fmt.Errorf("build request: %w", err)
	}
	if opts.Accept != "" {
		req.Header.Set("Accept", opts.Accept)
	}
	if opts.UserAgent != "" {
		req.Header.Set("User-Agent", opts.UserAgent)
	}

	resp, err := client.Do(req)
	if err != nil {
		return FetchResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return FetchResult{}, &HTTPStatusError{StatusCode: resp.StatusCode}
	}

	if resp.ContentLength > maxBytes {
		return FetchResult{}, fmt.Errorf("%w: content-length %d > %d", ErrTooLarge, resp.ContentLength, maxBytes)
	}

	// Peek up to 512 bytes first so disallowed MIME types and oversized per-MIME responses
	// (such as huge HTML pages or video files) fail fast without buffering the full payload.
	limited := io.LimitReader(resp.Body, maxBytes+1)
	br := bufio.NewReaderSize(limited, 4096)
	peek, peekErr := br.Peek(512)
	if peekErr != nil && !errors.Is(peekErr, io.EOF) && !errors.Is(peekErr, bufio.ErrBufferFull) {
		return FetchResult{}, fmt.Errorf("read response body: %w", peekErr)
	}
	if int64(len(peek)) > maxBytes {
		return FetchResult{}, fmt.Errorf("%w: exceeded %d bytes", ErrTooLarge, maxBytes)
	}

	detectedMIME := DetectMagicMIME(peek)
	if len(opts.AllowedMIMEs) > 0 && !matchesAllowedMIME(detectedMIME, opts.AllowedMIMEs) {
		return FetchResult{DetectedMIME: detectedMIME}, fmt.Errorf("%w: got %q", ErrDisallowedMIME, detectedMIME)
	}

	effectiveMax := maxBytes
	if opts.MaxBytesForMIME != nil {
		if mimeCap := opts.MaxBytesForMIME(detectedMIME); mimeCap > 0 && mimeCap < effectiveMax {
			effectiveMax = mimeCap
		}
	}
	if resp.ContentLength > effectiveMax {
		return FetchResult{DetectedMIME: detectedMIME}, fmt.Errorf("%w: content-length %d > %d", ErrTooLarge, resp.ContentLength, effectiveMax)
	}

	data, err := io.ReadAll(io.LimitReader(br, effectiveMax+1))
	if err != nil {
		return FetchResult{}, fmt.Errorf("read response body: %w", err)
	}
	if int64(len(data)) > effectiveMax {
		return FetchResult{DetectedMIME: detectedMIME}, fmt.Errorf("%w: exceeded %d bytes", ErrTooLarge, effectiveMax)
	}

	finalURL := parsed.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}

	return FetchResult{
		Data:         data,
		DetectedMIME: detectedMIME,
		ContentType:  resp.Header.Get("Content-Type"),
		FinalURL:     finalURL,
	}, nil
}

func (f *Fetcher) newClient(allowedHosts []string, timeout time.Duration, validateURL func(*url.URL) error) *http.Client {
	return f.buildHTTPClient(allowedHosts, timeout, timeout, validateURL)
}

func (f *Fetcher) newStreamClient(allowedHosts []string, headerTimeout time.Duration) *http.Client {
	return f.buildHTTPClient(allowedHosts, headerTimeout, 0, nil)
}

func (f *Fetcher) buildHTTPClient(allowedHosts []string, _ time.Duration, totalTimeout time.Duration, validateURL func(*url.URL) error) *http.Client {
	// Always reuse the shared HTTP/2 connection pool; per-call deadlines are enforced via
	// context.WithTimeout / http.Client.Timeout without disabling keep-alives.
	transport := f.getSharedTransport()

	return &http.Client{
		Transport: transport,
		Timeout:   totalTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return ErrTooManyRedirects
			}
			parsed, err := validateTargetURL(req.URL.String(), allowedHosts)
			if err != nil {
				return err
			}
			if validateURL != nil {
				if err := validateURL(parsed); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func isValidSingleByteRange(raw string) bool {
	if raw == "" || strings.Contains(raw, ",") {
		return false
	}
	lower := strings.ToLower(raw)
	if !strings.HasPrefix(lower, "bytes=") {
		return false
	}
	spec := strings.TrimSpace(lower[len("bytes="):])
	if spec == "" || spec == "-" {
		return false
	}
	start, end, ok := strings.Cut(spec, "-")
	if !ok {
		return false
	}
	if start == "" && end == "" {
		return false
	}
	for _, part := range []string{start, end} {
		for i := range len(part) {
			if part[i] < '0' || part[i] > '9' {
				return false
			}
		}
	}
	return true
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
	v4Addrs := make([]netip.Addr, 0, len(addrs))
	v6Addrs := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if IsDisallowedAddr(a) {
			return nil, fmt.Errorf("%w: %s resolved to disallowed address %s", ErrDisallowedIP, cleanHost, a.String())
		}
		unmapped := a.Unmap()
		if unmapped.Is4() {
			v4Addrs = append(v4Addrs, unmapped)
		} else {
			v6Addrs = append(v6Addrs, unmapped)
		}
	}

	// Prefer validated IPv4 literals first (container networks frequently lack outbound IPv6),
	// falling back across remaining validated IPs to prevent single-IP blackhole timeouts.
	ordered := make([]netip.Addr, 0, len(v4Addrs)+len(v6Addrs))
	ordered = append(ordered, v4Addrs...)
	ordered = append(ordered, v6Addrs...)

	var lastErr error
	for i, targetIP := range ordered {
		attemptCtx := ctx
		var cancel context.CancelFunc
		if len(ordered) > 1 && i < len(ordered)-1 {
			attemptCtx, cancel = context.WithTimeout(ctx, perIPDialTimeout)
		}
		conn, dialErr := f.dialAddr(attemptCtx, network, net.JoinHostPort(targetIP.String(), port))
		if cancel != nil {
			cancel()
		}
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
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

// DetectMagicMIME detects the MIME content type from up to the first 512 bytes of data.
func DetectMagicMIME(data []byte) string {
	sample := data
	if len(sample) > 512 {
		sample = sample[:512]
	}

	// Check JPEG XL, audio, video, AVIF/HEIC, and SVG magic bytes before http.DetectContentType
	// so modern image formats and binary frames are classified accurately.
	if isJPEGXLMagic(sample) {
		return "image/jxl"
	}
	if len(sample) >= 4 && bytes.Equal(sample[:4], []byte("OggS")) {
		return "audio/ogg"
	}
	if len(sample) >= 3 && bytes.Equal(sample[:3], []byte("ID3")) {
		return "audio/mpeg"
	}
	if len(sample) >= 2 && sample[0] == 0xFF {
		if (sample[1] & 0xF6) == 0xF0 {
			return "audio/aac"
		}
		if (sample[1]&0xF6) == 0xF2 || (sample[1]&0xFE) == 0xFA {
			return "audio/mpeg"
		}
	}
	if len(sample) >= 12 && bytes.Equal(sample[4:8], []byte("ftyp")) {
		brand := string(sample[8:12])
		switch brand {
		case "avif", "avis":
			return "image/avif"
		case "heic", "heix", "mif1", "msf1":
			return "image/heic"
		case "M4A ", "M4B ":
			return "audio/mp4"
		default:
			return "video/mp4"
		}
	}

	// Strip optional UTF-8 BOM only for text-based SVG/HTML magic checks (never for binary image signatures).
	textSample := bytes.TrimPrefix(sample, []byte{0xEF, 0xBB, 0xBF})
	trimmedLower := strings.ToLower(strings.TrimSpace(string(textSample)))
	if strings.HasPrefix(trimmedLower, "<svg") || (strings.HasPrefix(trimmedLower, "<?xml") && strings.Contains(trimmedLower, "<svg")) {
		return "image/svg+xml"
	}
	if len(textSample) != len(sample) && (strings.HasPrefix(trimmedLower, "<!doctype html") || strings.HasPrefix(trimmedLower, "<html") || strings.HasPrefix(trimmedLower, "<head")) {
		return "text/html"
	}

	detected := http.DetectContentType(sample)
	mediaType, _, err := mime.ParseMediaType(detected)
	if err == nil && mediaType != "" {
		return mediaType
	}
	return "application/octet-stream"
}

func isJPEGXLMagic(sample []byte) bool {
	// Bare JPEG XL codestream header (0xFF 0x0A).
	if len(sample) >= 2 && sample[0] == 0xFF && sample[1] == 0x0A {
		return true
	}
	// ISO BMFF JPEG XL container signature: 00 00 00 0C 4A 58 4C 20 0D 0A 87 0A.
	return len(sample) >= 12 && bytes.Equal(sample[:12], []byte{0x00, 0x00, 0x00, 0x0C, 0x4A, 0x58, 0x4C, 0x20, 0x0D, 0x0A, 0x87, 0x0A})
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
