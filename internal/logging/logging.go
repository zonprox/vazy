// Package logging provides structured log/slog loggers with automatic secret redaction
// and ANSI/control-character sanitization.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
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

// NewDynamicLogger creates a JSON slog.Logger controlled dynamically by ctrl.
// When ctrl is active at Debug level, sanitized log entries are also captured in ctrl's ring buffer.
func NewDynamicLogger(w io.Writer, ctrl *DebugController) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	var leveler slog.Leveler = slog.LevelInfo
	if ctrl != nil {
		leveler = ctrl.Leveler()
	}
	base := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       leveler,
		ReplaceAttr: replaceAttr,
	})
	if ctrl == nil {
		return slog.New(base)
	}
	return slog.New(&debugRingHandler{
		base: base,
		ctrl: ctrl,
	})
}

type sanitizedPreAttr struct {
	groups []string
	key    string
	val    any
}

type debugRingHandler struct {
	base     slog.Handler
	ctrl     *DebugController
	groups   []string
	preAttrs []sanitizedPreAttr
}

func (h *debugRingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.base.Enabled(ctx, level)
}

func (h *debugRingHandler) Handle(ctx context.Context, r slog.Record) error {
	err := h.base.Handle(ctx, r)
	if h.ctrl != nil && h.ctrl.IsActive() {
		h.ctrl.Record(h.buildEntry(r))
	}
	return err
}

func (h *debugRingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	pre := make([]sanitizedPreAttr, len(h.preAttrs), len(h.preAttrs)+len(attrs))
	copy(pre, h.preAttrs)
	for _, a := range attrs {
		pre = collectSanitizedAttrs(h.groups, a, pre)
	}
	return &debugRingHandler{
		base:     h.base.WithAttrs(attrs),
		ctrl:     h.ctrl,
		groups:   slices.Clone(h.groups),
		preAttrs: pre,
	}
}

func (h *debugRingHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := make([]string, len(h.groups)+1)
	copy(groups, h.groups)
	groups[len(h.groups)] = name
	return &debugRingHandler{
		base:     h.base.WithGroup(name),
		ctrl:     h.ctrl,
		groups:   groups,
		preAttrs: slices.Clone(h.preAttrs),
	}
}

func (h *debugRingHandler) buildEntry(r slog.Record) DebugLogEntry {
	var ts string
	if !r.Time.IsZero() {
		ts = r.Time.UTC().Format(time.RFC3339Nano)
	}
	var attrs map[string]any
	if len(h.preAttrs) > 0 || r.NumAttrs() > 0 {
		attrs = make(map[string]any)
		for _, pa := range h.preAttrs {
			insertAttrAtGroups(attrs, pa.groups, pa.key, cloneAttrValue(pa.val))
		}
		r.Attrs(func(a slog.Attr) bool {
			applyAttrToMap(attrs, h.groups, a)
			return true
		})
		if len(attrs) == 0 {
			attrs = nil
		}
	}
	return DebugLogEntry{
		Timestamp: ts,
		Level:     r.Level.String(),
		Message:   SanitizeString(r.Message),
		Attrs:     attrs,
	}
}

func collectSanitizedAttrs(groups []string, a slog.Attr, out []sanitizedPreAttr) []sanitizedPreAttr {
	if a.Equal(slog.Attr{}) {
		return out
	}
	a.Value = a.Value.Resolve()
	if a.Value.Kind() == slog.KindGroup {
		sub := a.Value.Group()
		if len(sub) == 0 {
			return out
		}
		nextGroups := groups
		if a.Key != "" {
			nextGroups = append(slices.Clone(groups), a.Key)
		}
		for _, sa := range sub {
			out = collectSanitizedAttrs(nextGroups, sa, out)
		}
		return out
	}
	a = replaceAttr(groups, a)
	if a.Equal(slog.Attr{}) {
		return out
	}
	return append(out, sanitizedPreAttr{
		groups: slices.Clone(groups),
		key:    a.Key,
		val:    attrValueToAny(a.Value),
	})
}

func applyAttrToMap(dst map[string]any, groups []string, a slog.Attr) {
	if a.Equal(slog.Attr{}) {
		return
	}
	a.Value = a.Value.Resolve()
	if a.Value.Kind() == slog.KindGroup {
		sub := a.Value.Group()
		if len(sub) == 0 {
			return
		}
		nextGroups := groups
		if a.Key != "" {
			nextGroups = append(slices.Clone(groups), a.Key)
		}
		for _, sa := range sub {
			applyAttrToMap(dst, nextGroups, sa)
		}
		return
	}
	a = replaceAttr(groups, a)
	if a.Equal(slog.Attr{}) {
		return
	}
	insertAttrAtGroups(dst, groups, a.Key, attrValueToAny(a.Value))
}

func insertAttrAtGroups(dst map[string]any, groups []string, key string, val any) {
	curr := dst
	for _, g := range groups {
		if g == "" {
			continue
		}
		next, ok := curr[g].(map[string]any)
		if !ok {
			next = make(map[string]any)
			curr[g] = next
		}
		curr = next
	}
	curr[key] = val
}

func attrValueToAny(v slog.Value) any {
	switch v.Kind() {
	case slog.KindString:
		return v.String()
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		return v.Float64()
	case slog.KindBool:
		return v.Bool()
	case slog.KindDuration:
		return v.Duration().Nanoseconds()
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindAny:
		return v.Any()
	case slog.KindGroup:
		return v.Group()
	case slog.KindLogValuer:
		return attrValueToAny(v.Resolve())
	default:
		return v.Any()
	}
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
		case []string:
			if v == nil {
				return slog.Any(a.Key, []string(nil))
			}
			sanitized := make([]string, len(v))
			for i, item := range v {
				sanitized[i] = SanitizeString(item)
			}
			return slog.Any(a.Key, sanitized)
		}
	default:
	}
	return a
}
