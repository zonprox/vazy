// Package logging provides structured log/slog loggers with automatic secret redaction
// and ANSI/control-character sanitization.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
)

var (
	sensitiveKeyPattern     = regexp.MustCompile(`(?i)(token|secret|password|key|cookie|auth|credential|proxy|enk|cipher|imei|session|zpw_sek|bearer)`)
	ansiEscapePattern       = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)
	secretURLCredRe         = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/\s?#@]+@`)
	secretBearerRe          = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	secretBotTokenRe        = regexp.MustCompile(`/bot[0-9A-Za-z:_-]+/`)
	secretUnslashedBotTokRe = regexp.MustCompile(`\bbot[0-9]{5,}:[A-Za-z0-9_-]{8,}`)
	secretQueryParamRe      = regexp.MustCompile(`(?i)((?:^|[\s?&;,{"'])(?:imei|signkey|token|api[-_]?key|cipher[-_]?key|key|secret|password|zpw_sek|zpw_enk)["']?\s*[:=]\s*["']?)[^\s&"'<>},;]+`)
	secretAPIKeyRe          = regexp.MustCompile(`\b(?:sk-(?:proj-|ant-)?[A-Za-z0-9_-]{16,}|AIza[A-Za-z0-9_-]{20,})\b`)
)

// NewLogger creates a JSON slog.Logger writing to w at the specified minimum level,
// redacting sensitive attributes and stripping ANSI/control characters from all string values.
func NewLogger(w io.Writer, level slog.Level) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: replaceAttr,
	})
	return slog.New(handler)
}

// SanitizeString removes ANSI escape sequences, redacts embedded credential patterns,
// and strips unsafe ASCII/Unicode C1 control characters so logs remain single-line and secret-free.
func SanitizeString(s string) string {
	cleaned := ansiEscapePattern.ReplaceAllString(s, "")
	cleaned = secretURLCredRe.ReplaceAllString(cleaned, "${1}[REDACTED]@")
	cleaned = secretBearerRe.ReplaceAllString(cleaned, "Bearer [REDACTED]")
	cleaned = secretBotTokenRe.ReplaceAllString(cleaned, "/bot[REDACTED]/")
	cleaned = secretUnslashedBotTokRe.ReplaceAllString(cleaned, "bot[REDACTED]")
	cleaned = secretQueryParamRe.ReplaceAllString(cleaned, "${1}[REDACTED]")
	cleaned = secretAPIKeyRe.ReplaceAllString(cleaned, "[REDACTED]")
	var b strings.Builder
	b.Grow(len(cleaned))
	for _, r := range cleaned {
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			// Strip all other ASCII and C1 control characters (including CR, ESC, NUL, DEL, CSI).
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func replaceAttr(groups []string, a slog.Attr) slog.Attr {
	if a.Key != slog.TimeKey && a.Key != slog.LevelKey && a.Key != slog.MessageKey && a.Key != slog.SourceKey {
		if sensitiveKeyPattern.MatchString(a.Key) || slices.ContainsFunc(groups, sensitiveKeyPattern.MatchString) {
			return slog.String(a.Key, "[REDACTED]")
		}
	}

	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, SanitizeString(a.Value.String()))
	case slog.KindAny:
		switch v := a.Value.Any().(type) {
		case error:
			if v != nil {
				return slog.String(a.Key, SanitizeString(v.Error()))
			}
		case fmt.Stringer:
			if v != nil {
				return slog.String(a.Key, SanitizeString(v.String()))
			}
		}
	default:
	}
	return a
}
