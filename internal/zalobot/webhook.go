package zalobot

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
)

const (
	// WebhookSecretHeader is the constant-time verified header sent by Zalo Bot Platform.
	WebhookSecretHeader = "X-Bot-Api-Secret-Token" // #nosec G101 -- HTTP header name, not a credential
	webhookQueueSize    = 256
	maxWebhookBodyBytes = 1 << 20 // 1 MiB
)

type queuedWebhookUpdate struct {
	botID  string
	update Update
}

func writeWebhookJSONError(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// ServeWebhook handles POST /webhooks/zalobot/{bot_id}, verifying X-Bot-Api-Secret-Token
// in constant time and queuing valid updates into a bounded async worker queue (256)
// so 200 OK returns well under Zalo's 2s SLA.
func (m *BotManager) ServeWebhook(w http.ResponseWriter, r *http.Request, botID string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeWebhookJSONError(w, http.StatusMethodNotAllowed, `{"error":"method not allowed"}`)
		return
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		writeWebhookJSONError(w, http.StatusNotFound, `{"error":"missing bot_id"}`)
		return
	}

	rt, err := m.getRuntime(botID)
	if err != nil {
		writeWebhookJSONError(w, http.StatusNotFound, `{"error":"bot not found"}`)
		return
	}

	rt.mu.RLock()
	mode := rt.mode
	secret := rt.webhookSecret
	enabled := rt.enabled
	boundAccountID := rt.boundAccountID
	rt.mu.RUnlock()

	if !enabled || mode != ModeWebhook || secret == "" {
		writeWebhookJSONError(w, http.StatusForbidden, `{"error":"webhook not enabled for bot"}`)
		return
	}

	providedSecret := r.Header.Get(WebhookSecretHeader)
	providedSum := sha256.Sum256([]byte(providedSecret))
	expectedSum := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(providedSum[:], expectedSum[:]) != 1 {
		if m.allowUnauthorizedAudit(botID, "__webhook_auth__") {
			m.recordAudit(r.Context(), "zalobot.webhook_auth_failed", boundAccountID, "webhook", "Invalid X-Bot-Api-Secret-Token for bot "+botID)
		}
		writeWebhookJSONError(w, http.StatusUnauthorized, `{"error":"unauthorized"}`)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBodyBytes+1))
	if err != nil {
		writeWebhookJSONError(w, http.StatusBadRequest, `{"error":"read body failed"}`)
		return
	}
	if len(body) > maxWebhookBodyBytes {
		writeWebhookJSONError(w, http.StatusRequestEntityTooLarge, `{"error":"payload too large"}`)
		return
	}

	var upd Update
	if err := json.Unmarshal(body, &upd); err != nil {
		writeWebhookJSONError(w, http.StatusBadRequest, `{"error":"invalid JSON payload"}`)
		return
	}

	select {
	case m.webhookQueue <- queuedWebhookUpdate{botID: botID, update: upd}:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	default:
		writeWebhookJSONError(w, http.StatusServiceUnavailable, `{"error":"webhook queue saturated"}`)
	}
}
