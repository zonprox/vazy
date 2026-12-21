package zalobot

import (
	"context"
	"slices"
	"strings"
	"time"
)

const unauthorizedAuditCooldown = time.Minute

func (m *BotManager) processUpdate(ctx context.Context, botID string, upd Update) {
	if upd.Message == nil {
		return
	}
	msg := upd.Message
	fromID := strings.TrimSpace(msg.From.ID)
	chatID := strings.TrimSpace(msg.Chat.ID)
	if chatID == "" {
		chatID = fromID
	}

	rt, err := m.getRuntime(botID)
	if err != nil {
		return
	}

	rt.mu.RLock()
	ownerIDs := slices.Clone(rt.ownerIDs)
	boundAccountID := rt.boundAccountID
	rt.mu.RUnlock()

	// Strict Owner Allowlist check BEFORE parsing commands or invoking AI.
	// Silently drop unauthorized senders without spending outbound Bot quota.
	if fromID == "" || !slices.Contains(ownerIDs, fromID) {
		m.logger.Warn("rejected unauthorized zalobot sender", "bot_id", botID, "from_id", fromID)
		if m.allowUnauthorizedAudit(botID, fromID) {
			m.recordAudit(ctx, "zalobot.unauthorized_sender", boundAccountID, fromID, "Rejected unauthorized Zalo Bot sender on bot "+botID)
		}
		return
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return
	}

	cmdCtx := CommandContext{
		BotID:          botID,
		BoundAccountID: boundAccountID,
		FromID:         fromID,
		ChatID:         chatID,
		RawText:        text,
	}

	m.mu.RLock()
	handler := m.handler
	m.mu.RUnlock()

	var reply string
	if handler == nil {
		reply = "Vazy Bot is still starting up. Please try again in a moment."
	} else {
		reply, err = dispatchCommand(ctx, handler, cmdCtx, text)
		if err != nil {
			m.logger.Error("zalobot command handler failed", "bot_id", botID, "error", err)
			reply = "Error: " + err.Error()
		}
	}

	if strings.TrimSpace(reply) == "" || chatID == "" {
		return
	}
	if sendErr := m.SendBotMessage(ctx, botID, SendMessageRequest{
		ChatID:    chatID,
		Text:      reply,
		ParseMode: "markdown",
	}); sendErr != nil {
		m.logger.Warn("failed to send zalobot command reply", "bot_id", botID, "error", sendErr)
	}
}

func dispatchCommand(ctx context.Context, h CommandHandler, cmd CommandContext, text string) (string, error) {
	if !strings.HasPrefix(text, "/") {
		return h.HandleNaturalLanguage(ctx, cmd, text)
	}

	parts := strings.Fields(text)
	if len(parts) == 0 {
		return "", nil
	}
	verb := strings.ToLower(parts[0])
	// Strip optional @botusername suffix
	if at := strings.IndexByte(verb, '@'); at != -1 {
		verb = verb[:at]
	}

	switch verb {
	case "/brief":
		return h.HandleBrief(ctx, cmd)
	case "/tasks":
		return h.HandleTasks(ctx, cmd)
	case "/pending":
		return h.HandlePending(ctx, cmd)
	case "/approve":
		code := ""
		if len(parts) > 1 {
			code = parts[1]
		}
		return h.HandleApprove(ctx, cmd, code)
	case "/edit":
		if len(parts) < 3 {
			return "Usage: /edit <short_code> <edited_text>", nil
		}
		code := parts[1]
		afterVerb := strings.TrimSpace(text[len(parts[0]):])
		restIdx := strings.Index(afterVerb, code)
		if restIdx < 0 {
			return "Usage: /edit <short_code> <edited_text>", nil
		}
		edited := strings.TrimSpace(afterVerb[restIdx+len(code):])
		return h.HandleEdit(ctx, cmd, code, edited)
	case "/reject":
		code := ""
		if len(parts) > 1 {
			code = parts[1]
		}
		return h.HandleReject(ctx, cmd, code)
	case "/pause":
		threadRef := ""
		dur := ""
		if len(parts) > 1 {
			threadRef = parts[1]
		}
		if len(parts) > 2 {
			dur = parts[2]
		}
		return h.HandlePause(ctx, cmd, threadRef, dur)
	case "/status":
		return h.HandleStatus(ctx, cmd)
	default:
		return h.HandleNaturalLanguage(ctx, cmd, text)
	}
}

func (m *BotManager) allowUnauthorizedAudit(botID, fromID string) bool {
	key := botID + "\x00" + fromID
	now := time.Now()
	m.unauthAuditMu.Lock()
	defer m.unauthAuditMu.Unlock()
	if len(m.unauthAuditLastAt) > 1024 {
		for k, ts := range m.unauthAuditLastAt {
			if now.Sub(ts) >= unauthorizedAuditCooldown {
				delete(m.unauthAuditLastAt, k)
			}
		}
	}
	if last, ok := m.unauthAuditLastAt[key]; ok && now.Sub(last) < unauthorizedAuditCooldown {
		return false
	}
	m.unauthAuditLastAt[key] = now
	return true
}
