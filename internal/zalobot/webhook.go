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

// ServeWebhook handles POST /webhooks/zalobot/{bot_id}, verifying X-Bot-Api-Secret-Token
// in constant time and queuing valid updates into a bounded async worker queue (256)
// so 200 OK returns well under Zalo's 2s SLA.
func (m *BotManager) ServeWebhook(w http.ResponseWriter, r *http.Request, botID string) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		http.Error(w, `{"error":"missing bot_id"}`, http.StatusNotFound)
		return
	}

	rt, err := m.getRuntime(botID)
	if err != nil {
		http.Error(w, `{"error":"bot not found"}`, http.StatusNotFound)
		return
	}

	rt.mu.RLock()
	mode := rt.mode
	secret := rt.webhookSecret
	enabled := rt.enabled
	boundAccountID := rt.boundAccountID
	rt.mu.RUnlock()

	if !enabled || mode != ModeWebhook || secret == "" {
		http.Error(w, `{"error":"webhook not enabled for bot"}`, http.StatusForbidden)
		return
	}

	providedSecret := r.Header.Get(WebhookSecretHeader)
	providedSum := sha256.Sum256([]byte(providedSecret))
	expectedSum := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(providedSum[:], expectedSum[:]) != 1 {
		m.recordAudit(r.Context(), "zalobot.webhook_auth_failed", boundAccountID, "webhook", "Invalid X-Bot-Api-Secret-Token for bot "+botID)
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBodyBytes+1))
	if err != nil {
		http.Error(w, `{"error":"read body failed"}`, http.StatusBadRequest)
		return
	}
	if len(body) > maxWebhookBodyBytes {
		http.Error(w, `{"error":"payload too large"}`, http.StatusRequestEntityTooLarge)
		return
	}

	var upd Update
	if err := json.Unmarshal(body, &upd); err != nil {
		http.Error(w, `{"error":"invalid JSON payload"}`, http.StatusBadRequest)
		return
	}

	select {
	case m.webhookQueue <- queuedWebhookUpdate{botID: botID, update: upd}:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	default:
		http.Error(w, `{"error":"webhook queue saturated"}`, http.StatusServiceUnavailable)
	}
}
