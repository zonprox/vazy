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
	sensitiveKeyPattern = regexp.MustCompile(`(?i)(token|secret|password|key|cookie|auth|credential|proxy_url|enk|cipher)`)
	ansiEscapePattern   = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)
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

// NewDefault creates a JSON slog.Logger writing Info+ logs to os.Stderr.
func NewDefault() *slog.Logger {
	return NewLogger(os.Stderr, slog.LevelInfo)
}

// SanitizeString removes ANSI escape sequences and unsafe ASCII/Unicode C1 control characters from s,
// escaping tabs and newlines so logs remain single-line and free of terminal injection.
func SanitizeString(s string) string {
	cleaned := ansiEscapePattern.ReplaceAllString(s, "")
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
