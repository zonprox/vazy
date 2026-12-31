package zalobot

import (
	"context"
	"slices"
	"strings"
	"time"

	"vazy/internal/locale"
	"vazy/internal/logging"
)

const (
	unauthorizedAuditCooldown = time.Minute
	maxUnauthAuditEntries     = 1024
)

func (m *BotManager) processUpdate(ctx context.Context, botID string, upd Update) {
	eventName := strings.TrimSpace(upd.EventName)
	if strings.EqualFold(eventName, "message.unsupported.received") {
		m.logger.Info("ignored unsupported zalobot message event",
			"bot_id", botID,
			"event_name", logging.SanitizeString(eventName),
		)
		return
	}
	if upd.Message == nil {
		return
	}
	msg := upd.Message
	// Drop messages from bots or shared group chats so owner commands/StudioChat
	// never leak private RAG/approvals/recalled data into group conversations.
	chatType := strings.TrimSpace(msg.Chat.ChatType)
	if msg.From.IsBot || (chatType != "" && !strings.EqualFold(chatType, "PRIVATE")) {
		return
	}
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

	text := msg.EffectiveText()
	hasMedia := msg.HasPhoto() || msg.HasSticker() || msg.HasVoice() || msg.HasFile() || len(msg.Attachments) > 0 || len(msg.ExtractLinks()) > 0

	m.mu.RLock()
	router := m.router
	handler := m.handler
	m.mu.RUnlock()

	if router != nil {
		if text == "" && !hasMedia {
			return
		}
		ownerLoc := locale.LoadOwnerLocale(ctx, m.db)
		cmd, args, rawArgs, _ := parseSlashCommand(text)
		cbCtx := &CallbackContext{
			BotID:          botID,
			BoundAccountID: boundAccountID,
			FromID:         fromID,
			ChatID:         chatID,
			Locale:         ownerLoc,
			RawText:        text,
			Command:        cmd,
			Args:           args,
			RawArgs:        rawArgs,
			Update:         upd,
			manager:        m,
		}
		if err := router.Dispatch(ctx, cbCtx); err != nil {
			m.logger.Error("zalobot router failed", "bot_id", botID, "error", err)
			errPrefix := "Error: "
			if locale.IsVI(ownerLoc) {
				errPrefix = "Lỗi: "
			}
			if sendErr := cbCtx.ReplyText(ctx, errPrefix+err.Error()); sendErr != nil {
				m.logger.Warn("failed to send zalobot error reply", "bot_id", botID, "error", sendErr)
			}
		}
		return
	}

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

	ownerLoc := locale.LoadOwnerLocale(ctx, m.db)
	var reply string
	if handler == nil {
		if locale.IsVI(ownerLoc) {
			reply = "Vazy Bot đang khởi động. Vui lòng thử lại sau giây lát."
		} else {
			reply = "Vazy Bot is still starting up. Please try again in a moment."
		}
	} else {
		reply, err = dispatchCommand(ctx, handler, cmdCtx, text)
		if err != nil {
			m.logger.Error("zalobot command handler failed", "bot_id", botID, "error", err)
			if locale.IsVI(ownerLoc) {
				reply = "Lỗi: " + err.Error()
			} else {
				reply = "Error: " + err.Error()
			}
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

func parseSlashCommand(rawText string) (cmd string, args []string, rawArgs string, isCmd bool) {
	trimmed := strings.TrimSpace(rawText)
	if !strings.HasPrefix(trimmed, "/") {
		return "", nil, "", false
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return "", nil, "", false
	}
	verb := normalizeCommandName(fields[0])
	if verb == "" {
		return "", nil, "", false
	}
	rawArgs = strings.TrimSpace(trimmed[len(fields[0]):])
	if len(fields) > 1 {
		args = fields[1:]
	}
	return verb, args, rawArgs, true
}

func dispatchCommand(ctx context.Context, h CommandHandler, cmd CommandContext, text string) (string, error) {
	verb, args, rawArgs, isCmd := parseSlashCommand(text)
	if !isCmd {
		return h.HandleNaturalLanguage(ctx, cmd, text)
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
		if len(args) > 0 {
			code = args[0]
		}
		return h.HandleApprove(ctx, cmd, code)
	case "/edit":
		if len(args) < 2 {
			return "Usage: /edit <short_code> <edited_text>", nil
		}
		code := args[0]
		edited := strings.TrimSpace(rawArgs[len(code):])
		return h.HandleEdit(ctx, cmd, code, edited)
	case "/reject":
		code := ""
		if len(args) > 0 {
			code = args[0]
		}
		return h.HandleReject(ctx, cmd, code)
	case "/pause":
		threadRef := ""
		dur := ""
		if len(args) > 0 {
			threadRef = args[0]
		}
		if len(args) > 1 {
			dur = args[1]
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
	if last, ok := m.unauthAuditLastAt[key]; ok && now.Sub(last) < unauthorizedAuditCooldown {
		return false
	}
	if len(m.unauthAuditLastAt) >= maxUnauthAuditEntries {
		for k, ts := range m.unauthAuditLastAt {
			if now.Sub(ts) >= unauthorizedAuditCooldown {
				delete(m.unauthAuditLastAt, k)
			}
		}
		// Hard cap: refuse new keys when saturated to prevent unbounded RAM / O(N^2) scans.
		if len(m.unauthAuditLastAt) >= maxUnauthAuditEntries {
			return false
		}
	}
	m.unauthAuditLastAt[key] = now
	return true
}
