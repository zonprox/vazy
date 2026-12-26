// Package server implements Vazy's hardened HTTP/WebSocket server,
// Turnstile-aware SHA-256 CSP + Trusted Types headers, pre-compressed SPA asset serving,
// Fetch Metadata / Origin / CSWSH protection, and REST/WS API handlers.
package server

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	cspSelf     = "'self'"
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

var (
	inlineScriptPattern = regexp.MustCompile(`(?is)<script(?P<attrs>[^>]*)>(?P<body>.*?)</script>`)
	inlineStylePattern  = regexp.MustCompile(`(?is)<style(?P<attrs>[^>]*)>(?P<body>.*?)</style>`)
	srcAttrPattern      = regexp.MustCompile(`(?i)\bsrc\s*=`)
)

// HeaderPolicy computes and applies Vazy's strict security, CSP, Trusted Types, and cache headers.
type HeaderPolicy struct {
	cspHeaderValue         string
	permissionsPolicyValue string
}

// NewHeaderPolicy builds a HeaderPolicy from allowedOrigins, raw index.html bytes,
// and whether microphone recording is enabled by VAZY_ALLOW_MIC_RECORDING.
// Zero 'unsafe-inline' is ever emitted; any static inline <script>/<style> in index.html
// receives an exact SHA-256 hash, and WebSocket connect-src is locked to 'self' plus
// exact ws:// / wss:// origins derived from allowedOrigins.
func NewHeaderPolicy(allowedOrigins []string, indexHTML []byte, allowMicRecording bool) *HeaderPolicy {
	scriptHashes, styleHashes := extractInlineHashes(indexHTML)
	wsOrigins := deriveWSOrigins(allowedOrigins)
	if len(wsOrigins) == 0 {
		wsOrigins = []string{"wss:", "ws:"}
	}

	scriptSrc := append([]string{cspSelf, "https://challenges.cloudflare.com"}, scriptHashes...)
	styleSrc := append([]string{cspSelf}, styleHashes...)
	connectSrc := append([]string{cspSelf}, wsOrigins...)
	connectSrc = append(connectSrc, "https://challenges.cloudflare.com")

	directives := []string{
		"default-src " + cspSelf,
		"script-src " + strings.Join(scriptSrc, " "),
		"script-src-elem " + strings.Join(scriptSrc, " "),
		"style-src " + strings.Join(styleSrc, " "),
		"style-src-elem " + strings.Join(styleSrc, " "),
		"img-src " + cspSelf + " data: blob:",
		"media-src " + cspSelf + " blob:",
		"font-src " + cspSelf,
		"connect-src " + strings.Join(connectSrc, " "),
		"frame-src https://challenges.cloudflare.com",
		"object-src 'none'",
		"base-uri 'none'",
		"form-action " + cspSelf,
		"frame-ancestors 'none'",
		"require-trusted-types-for 'script'",
		"trusted-types vazy-turnstile",
	}

	permPolicy := "camera=(), geolocation=(), microphone=()"
	if allowMicRecording {
		permPolicy = "camera=(), geolocation=(), microphone=(self)"
	}

	return &HeaderPolicy{
		cspHeaderValue:         strings.Join(directives, "; "),
		permissionsPolicyValue: permPolicy,
	}
}

// CSP returns the computed Content-Security-Policy header string.
func (p *HeaderPolicy) CSP() string {
	return p.cspHeaderValue
}

// ApplySecurityHeaders attaches strict browser security headers to every HTTP response.
func (p *HeaderPolicy) ApplySecurityHeaders(w http.ResponseWriter, varyAcceptEncoding bool) {
	h := w.Header()
	h.Set("Content-Security-Policy", p.cspHeaderValue)
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Permissions-Policy", p.permissionsPolicyValue)
	if varyAcceptEncoding {
		h.Set("Vary", "Sec-Fetch-Dest, Sec-Fetch-Mode, Sec-Fetch-Site, Origin, Accept-Encoding")
	} else {
		h.Set("Vary", "Sec-Fetch-Dest, Sec-Fetch-Mode, Sec-Fetch-Site, Origin")
	}
}

func extractInlineHashes(indexHTML []byte) (scriptHashes, styleHashes []string) {
	if len(indexHTML) == 0 {
		return nil, nil
	}
	htmlStr := string(indexHTML)
	for _, match := range inlineScriptPattern.FindAllStringSubmatch(htmlStr, -1) {
		if len(match) < 3 {
			continue
		}
		attrs := match[1]
		body := match[2]
		if srcAttrPattern.MatchString(attrs) || strings.TrimSpace(body) == "" {
			continue
		}
		sum := sha256.Sum256([]byte(body))
		scriptHashes = append(scriptHashes, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	for _, match := range inlineStylePattern.FindAllStringSubmatch(htmlStr, -1) {
		if len(match) < 3 {
			continue
		}
		body := match[2]
		if strings.TrimSpace(body) == "" {
			continue
		}
		sum := sha256.Sum256([]byte(body))
		styleHashes = append(styleHashes, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return scriptHashes, styleHashes
}

func deriveWSOrigins(allowedOrigins []string) []string {
	seen := make(map[string]struct{}, len(allowedOrigins))
	out := make([]string, 0, len(allowedOrigins))
	for _, raw := range allowedOrigins {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Host == "" {
			continue
		}
		var wsScheme string
		switch strings.ToLower(u.Scheme) {
		case schemeHTTPS:
			wsScheme = "wss"
		case schemeHTTP:
			wsScheme = "ws"
		default:
			continue
		}
		wsOrigin := wsScheme + "://" + strings.ToLower(u.Host)
		if _, ok := seen[wsOrigin]; !ok {
			seen[wsOrigin] = struct{}{}
			out = append(out, wsOrigin)
		}
	}
	return out
}
