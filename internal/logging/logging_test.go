package logging

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestLoggerRedactsSensitiveKeysAndSanitizesControlChars(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	logger := NewLogger(&buf, slog.LevelDebug)

	logger.Info(
		"bootstrap\x1b[31m complete\r\nnext\tstep\x00",
		slog.String("bot_token", "12345:super-secret"),
		slog.String("MASTER_KEY", "abcdef"),
		slog.String("proxy_url", "socks5://user:pass@1.2.3.4:1080"),
		slog.String("zpw_enk", "secret-enk"),
		slog.String("safe_field", "hello\x1b[2J\x07world\nline2"),
		slog.Any("err", errors.New("bad\x1b[33m error\r\nline")),
	)

	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("failed to unmarshal log JSON: %v", err)
	}

	for _, key := range []string{"bot_token", "MASTER_KEY", "proxy_url", "zpw_enk"} {
		if got := record[key]; got != "[REDACTED]" {
			t.Errorf("expected %s to be [REDACTED], got %v", key, got)
		}
	}

	msg, _ := record["msg"].(string)
	if strings.Contains(msg, "\x1b") || strings.Contains(msg, "\r") || strings.Contains(msg, "\x00") {
		t.Errorf("msg retained unsafe control chars: %q", msg)
	}
	if msg != `bootstrap complete\nnext\tstep` {
		t.Errorf("unexpected sanitized msg: %q", msg)
	}

	safe, _ := record["safe_field"].(string)
	if safe != `helloworld\nline2` {
		t.Errorf("unexpected sanitized safe_field: %q", safe)
	}

	errVal, _ := record["err"].(string)
	if errVal != `bad error\nline` {
		t.Errorf("unexpected sanitized err: %q", errVal)
	}
}
