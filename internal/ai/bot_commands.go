package ai

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"mime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"vazy/internal/locale"
	"vazy/internal/netguard"
	"vazy/internal/storage"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

const (
	botMaxPhotoBytes = 15 << 20 // 15 MiB
	botMaxVoiceBytes = 16 << 20 // 16 MiB
	botMaxFileBytes  = 25 << 20 // 25 MiB

	botStealthOn  = "on"
	botStealthOff = "off"
	botFlagDryRun = "--dry-run"
)

// BotRouteDeps configures optional dependencies used by Agent's Official Zalo Bot Router.
type BotRouteDeps struct {
	Storage                *storage.StorageService
	InvalidateChatSettings func(accountID string)
}

type botChatSettingsState struct {
	BlockSeen        bool  `json:"block_seen"`
	BlockTyping      bool  `json:"block_typing"`
	BlockDelivered   bool  `json:"block_delivered"`
	PreserveRecalled bool  `json:"preserve_recalled"`
	EnterToSend      bool  `json:"enter_to_send"`
	ShowLinkPreviews bool  `json:"show_link_previews"`
	UpdatedAt        int64 `json:"updated_at"`
}

// RegisterBotRoutes installs the declarative CommandSpec and composable Filter Router
// on botMgr for all 16 owner commands and voice/photo/file/natural-language workflows.
func (a *Agent) RegisterBotRoutes(botMgr *zalobot.BotManager, deps BotRouteDeps) {
	if a == nil || botMgr == nil {
		return
	}

	router := zalobot.NewRouter()

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "help",
		Aliases:   []string{"start"},
		Usage:     "/help [command]",
		Summary:   "Show command directory and usage",
		SummaryVI: "Hiển thị danh sách lệnh và cách dùng",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			topic := ""
			if len(c.Args) > 0 {
				topic = c.Args[0]
			}
			return c.ReplyMarkdown(ctx, router.HelpTextForLocale(topic, a.ownerLocale(ctx)))
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "/status",
		Usage:     "/status",
		Summary:   "Accounts, active scopes, stealth flags, and storage summary",
		SummaryVI: "Tài khoản, phạm vi đang bật, chế độ ẩn danh và lưu trữ",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			return a.handleBotStatusCommand(ctx, c, deps)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "brief",
		Usage:     "/brief [account]",
		Summary:   "Morning or on-demand task & priority brief",
		SummaryVI: "Tóm tắt công việc và ưu tiên hiện tại",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			cmd := a.callbackToCommandContext(ctx, c, firstArg(c.Args))
			reply, err := a.HandleBrief(ctx, cmd)
			if err != nil {
				return err
			}
			return c.ReplyMarkdown(ctx, reply)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "tasks",
		Usage:     "/tasks [account]",
		Summary:   "List open tasks across accounts",
		SummaryVI: "Liệt kê công việc đang mở trên các tài khoản",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			cmd := a.callbackToCommandContext(ctx, c, firstArg(c.Args))
			reply, err := a.HandleTasks(ctx, cmd)
			if err != nil {
				return err
			}
			return c.ReplyMarkdown(ctx, reply)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "progress",
		Aliases:   []string{"p"},
		Usage:     "/progress <id_or_query> <pct%> [note]",
		Summary:   "Update progress percentage and note on a tracked task",
		SummaryVI: "Cập nhật tiến độ (%) và ghi chú cho công việc",
		MinArgs:   2,
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			return a.handleBotProgressCommand(ctx, c)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "pending",
		Usage:     "/pending [account]",
		Summary:   "List Copilot drafts waiting for approval",
		SummaryVI: "Liệt kê các bản nháp đang chờ duyệt",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			cmd := a.callbackToCommandContext(ctx, c, firstArg(c.Args))
			reply, err := a.HandlePending(ctx, cmd)
			if err != nil {
				return err
			}
			return c.ReplyMarkdown(ctx, reply)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "approve",
		Aliases:   []string{"a"},
		Usage:     "/approve <short_code>",
		Summary:   "Approve and send a pending Copilot draft",
		SummaryVI: "Duyệt và thực hiện mục đang chờ duyệt",
		MinArgs:   1,
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			cmd := a.callbackToCommandContext(ctx, c, "")
			reply, err := a.HandleApprove(ctx, cmd, c.Args[0])
			if err != nil {
				return err
			}
			return c.ReplyMarkdown(ctx, reply)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "edit",
		Aliases:   []string{"e"},
		Usage:     "/edit <short_code> <text>",
		Summary:   "Edit a pending draft, save style memory, and send",
		SummaryVI: "Sửa bản nháp chờ duyệt, lưu phong cách và gửi",
		MinArgs:   2,
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			code := c.Args[0]
			edited := strings.TrimSpace(strings.TrimPrefix(c.RawArgs, code))
			if edited == "" {
				return c.ReplyMarkdown(ctx, locale.UsageReply(a.ownerLocale(ctx), "/edit <short_code> <text>"))
			}
			cmd := a.callbackToCommandContext(ctx, c, "")
			reply, err := a.HandleEdit(ctx, cmd, code, edited)
			if err != nil {
				return err
			}
			return c.ReplyMarkdown(ctx, reply)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "reject",
		Aliases:   []string{"r"},
		Usage:     "/reject <short_code>",
		Summary:   "Reject a pending Copilot draft",
		SummaryVI: "Từ chối mục đang chờ duyệt",
		MinArgs:   1,
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			cmd := a.callbackToCommandContext(ctx, c, "")
			reply, err := a.HandleReject(ctx, cmd, c.Args[0])
			if err != nil {
				return err
			}
			return c.ReplyMarkdown(ctx, reply)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "pause",
		Usage:     "/pause <thread_id> [duration]",
		Summary:   "Pause AI replies on a conversation (default 30m)",
		SummaryVI: "Tạm dừng AI trên một hội thoại (mặc định 30p)",
		MinArgs:   1,
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			dur := ""
			if len(c.Args) > 1 {
				dur = c.Args[1]
			}
			cmd := a.callbackToCommandContext(ctx, c, "")
			reply, err := a.HandlePause(ctx, cmd, c.Args[0], dur)
			if err != nil {
				return err
			}
			return c.ReplyMarkdown(ctx, reply)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "resume",
		Usage:     "/resume <thread_id>",
		Summary:   "Resume AI replies on a paused conversation",
		SummaryVI: "Bật lại AI cho hội thoại đang tạm dừng",
		MinArgs:   1,
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			return a.handleBotResumeCommand(ctx, c)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "stealth",
		Usage:     "/stealth [seen|typing|delivered|off|status]",
		Summary:   "Toggle or inspect stealth privacy flags",
		SummaryVI: "Bật/tắt hoặc xem trạng thái ẩn danh",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			return a.handleBotStealthCommand(ctx, c, deps)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "storage",
		Aliases:   []string{"cache"},
		Usage:     "/storage",
		Summary:   "Show memory cache, database, and saved media usage",
		SummaryVI: "Xem dung lượng bộ nhớ đệm, cơ sở dữ liệu và tệp đã lưu",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			return a.handleBotStorageCommand(ctx, c, deps)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "cleanup",
		Usage:     "/cleanup [cache|images|videos|files|stickers|all] [days=N] [--dry-run]",
		Summary:   "Preview or clean up expired cache and media items",
		SummaryVI: "Xem trước hoặc dọn dẹp bộ nhớ đệm và tệp cũ",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			return a.handleBotCleanupCommand(ctx, c, deps)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "recalled",
		Usage:     "/recalled [count=5]",
		Summary:   "List recent recalled messages (1-20)",
		SummaryVI: "Xem danh sách tin nhắn bị thu hồi gần đây (1-20)",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			return a.handleBotRecalledCommand(ctx, c)
		},
	})

	router.RegisterCommand(zalobot.CommandSpec{
		Name:      "reconnect",
		Usage:     "/reconnect [account]",
		Summary:   "Reconnect a paused or disconnected Personal Zalo account",
		SummaryVI: "Kết nối lại tài khoản Zalo cá nhân bị tạm dừng hoặc mất kết nối",
		Handler: func(ctx context.Context, c *zalobot.CallbackContext) error {
			return a.handleBotReconnectCommand(ctx, c)
		},
	})

	router.RegisterMessage(zalobot.FilterVoice, func(ctx context.Context, c *zalobot.CallbackContext) error {
		return a.handleBotVoiceMessage(ctx, c)
	})

	router.RegisterMessage(zalobot.FilterPhoto, func(ctx context.Context, c *zalobot.CallbackContext) error {
		return a.handleBotPhotoMessage(ctx, c)
	})

	router.RegisterMessage(zalobot.FilterFile, func(ctx context.Context, c *zalobot.CallbackContext) error {
		return a.handleBotFileMessage(ctx, c)
	})

	router.RegisterMessage(zalobot.FilterText.And(zalobot.FilterCommand.Not()), func(ctx context.Context, c *zalobot.CallbackContext) error {
		_ = c.SendTyping(ctx)
		text := ""
		if c.Update.Message != nil {
			text = c.Update.Message.EffectiveText()
		}
		if text == "" {
			text = c.RawText
		}
		reply, _, err := a.StudioChat(ctx, c.BoundAccountID, text)
		if errors.Is(err, ErrNoProviderConfigured) {
			return c.ReplyMarkdown(ctx, locale.NoAIProviderReply(a.ownerLocale(ctx)))
		}
		if err != nil {
			return err
		}
		return c.ReplyMarkdown(ctx, reply)
	})

	botMgr.SetRouter(router)
}

func (a *Agent) callbackToCommandContext(ctx context.Context, c *zalobot.CallbackContext, accountArg string) zalobot.CommandContext {
	acctID := c.BoundAccountID
	if acctID == "" && strings.TrimSpace(accountArg) != "" {
		acctID = a.resolveBotAccountFilter(ctx, accountArg)
	}
	return zalobot.CommandContext{
		BotID:          c.BotID,
		BoundAccountID: acctID,
		FromID:         c.FromID,
		ChatID:         c.ChatID,
		RawText:        c.RawText,
	}
}

func (a *Agent) resolveBotAccountFilter(ctx context.Context, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var acctID string
	err := a.db.SQL().QueryRowContext(ctx, `
		SELECT id
		FROM zalo_accounts
		WHERE id = ? OR LOWER(label) = LOWER(?)
		LIMIT 1
	`, trimmed, trimmed).Scan(&acctID)
	if err == nil && acctID != "" {
		return acctID
	}
	return trimmed
}

func (a *Agent) handleBotStatusCommand(ctx context.Context, c *zalobot.CallbackContext, deps BotRouteDeps) error {
	rows, err := a.db.SQL().QueryContext(ctx, `
		SELECT id, label, status
		FROM zalo_accounts
		ORDER BY created_at ASC
	`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var acctLines []string
	for rows.Next() {
		var id, label, st string
		if scanErr := rows.Scan(&id, &label, &st); scanErr == nil {
			if c.BoundAccountID != "" && id != c.BoundAccountID {
				continue
			}
			acctLines = append(acctLines, fmt.Sprintf("• %s: `%s`", sanitizeBotMarkdown(label), st))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	var copilotCount, autonomousCount int
	if c.BoundAccountID != "" {
		_ = a.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM thread_policies WHERE account_id = ? AND mode = 'copilot'`, c.BoundAccountID).Scan(&copilotCount)
		_ = a.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM thread_policies WHERE account_id = ? AND mode = 'autonomous'`, c.BoundAccountID).Scan(&autonomousCount)
	} else {
		_ = a.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM thread_policies WHERE mode = 'copilot'`).Scan(&copilotCount)
		_ = a.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM thread_policies WHERE mode = 'autonomous'`).Scan(&autonomousCount)
	}

	stealth := a.loadBotChatSettings(ctx)

	loc := a.ownerLocale(ctx)
	var b strings.Builder
	if locale.IsVI(loc) {
		b.WriteString("*Trạng thái Vazy*\n")
		if len(acctLines) == 0 {
			b.WriteString("• Tài khoản Zalo: chưa kết nối\n")
		} else {
			b.WriteString("*Tài khoản Zalo*\n")
			b.WriteString(strings.Join(acctLines, "\n"))
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "*Phạm vi đang bật*: Trợ lý đề xuất `%d` | Tự động `%d`\n", copilotCount, autonomousCount)
		fmt.Fprintf(&b, "*Chế độ ẩn danh*: đã xem=%s | đang nhập=%s | đã nhận=%s",
			onOffLabel(stealth.BlockSeen),
			onOffLabel(stealth.BlockTyping),
			onOffLabel(stealth.BlockDelivered),
		)
	} else {
		b.WriteString("*Vazy Status*\n")
		if len(acctLines) == 0 {
			b.WriteString("• Zalo Accounts: none connected\n")
		} else {
			b.WriteString("*Zalo Accounts*\n")
			b.WriteString(strings.Join(acctLines, "\n"))
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "*Active Scopes*: Copilot `%d` | Autonomous `%d`\n", copilotCount, autonomousCount)
		fmt.Fprintf(&b, "*Stealth*: seen=%s | typing=%s | delivered=%s",
			onOffLabel(stealth.BlockSeen),
			onOffLabel(stealth.BlockTyping),
			onOffLabel(stealth.BlockDelivered),
		)
	}

	if deps.Storage != nil {
		if stats, sErr := deps.Storage.GetStats(ctx); sErr == nil {
			pct := 0.0
			if stats.QuotaBytes > 0 {
				pct = float64(stats.TotalMediaBytes) * 100 / float64(stats.QuotaBytes)
			}
			if locale.IsVI(loc) {
				fmt.Fprintf(&b, "\n*Lưu trữ*: Tệp đa phương tiện %s / %s (%.1f%%) | RAM %s / %s | CSDL %s",
					formatBotBytes(stats.TotalMediaBytes),
					formatBotBytes(stats.QuotaBytes),
					pct,
					formatBotBytes(stats.RAMCache.UsedBytes),
					formatBotBytes(stats.RAMCache.MaxBytes),
					formatBotBytes(stats.DBBytes),
				)
			} else {
				fmt.Fprintf(&b, "\n*Storage*: Media %s / %s (%.1f%%) | RAM %s / %s | DB %s",
					formatBotBytes(stats.TotalMediaBytes),
					formatBotBytes(stats.QuotaBytes),
					pct,
					formatBotBytes(stats.RAMCache.UsedBytes),
					formatBotBytes(stats.RAMCache.MaxBytes),
					formatBotBytes(stats.DBBytes),
				)
			}
		}
	}

	return c.ReplyMarkdown(ctx, b.String())
}

func (a *Agent) handleBotResumeCommand(ctx context.Context, c *zalobot.CallbackContext) error {
	loc := a.ownerLocale(ctx)
	threadRef := strings.TrimSpace(c.Args[0])
	if threadRef == "" {
		return c.ReplyMarkdown(ctx, locale.UsageReply(loc, "/resume <thread_id>"))
	}
	acctID := c.BoundAccountID
	if acctID == "" {
		_ = a.db.SQL().QueryRowContext(ctx, `SELECT account_id FROM thread_policies WHERE thread_id = ? LIMIT 1`, threadRef).Scan(&acctID)
	}
	if acctID == "" {
		return c.ReplyMarkdown(ctx, locale.SpecifyConversationReply(loc))
	}
	if err := a.policyEng.ClearTakeover(ctx, acctID, threadRef); err != nil {
		return err
	}
	return c.ReplyMarkdown(ctx, locale.ResumedReply(loc, threadRef))
}

func (a *Agent) handleBotReconnectCommand(ctx context.Context, c *zalobot.CallbackContext) error {
	loc := a.ownerLocale(ctx)
	if a.zaloMgr == nil {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, "Trình quản lý tài khoản Zalo chưa sẵn sàng.")
		}
		return c.ReplyMarkdown(ctx, "Personal Zalo account manager is not initialized.")
	}

	type acctRow struct {
		id     string
		label  string
		status string
	}

	arg := strings.TrimSpace(firstArg(c.Args))
	var targetID, targetLabel string

	switch {
	case arg != "":
		err := a.db.SQL().QueryRowContext(ctx, `
			SELECT id, label FROM zalo_accounts
			WHERE id = ? OR LOWER(label) = LOWER(?)
			LIMIT 1
		`, arg, arg).Scan(&targetID, &targetLabel)
		if err != nil {
			if locale.IsVI(loc) {
				return c.ReplyMarkdown(ctx, fmt.Sprintf("Không tìm thấy tài khoản `%s`.", sanitizeBotMarkdown(arg)))
			}
			return c.ReplyMarkdown(ctx, fmt.Sprintf("Account `%s` not found.", sanitizeBotMarkdown(arg)))
		}
		if c.BoundAccountID != "" && targetID != c.BoundAccountID {
			if locale.IsVI(loc) {
				return c.ReplyMarkdown(ctx, "Bot này chỉ quản lý tài khoản được gắn. Hãy dùng `/reconnect` không kèm tên tài khoản.")
			}
			return c.ReplyMarkdown(ctx, "This bot is bound to a specific account. Run `/reconnect` without an account argument.")
		}
	case c.BoundAccountID != "":
		targetID = c.BoundAccountID
		_ = a.db.SQL().QueryRowContext(ctx, `SELECT label FROM zalo_accounts WHERE id = ? LIMIT 1`, targetID).Scan(&targetLabel)
		if targetLabel == "" {
			targetLabel = targetID
		}
	default:
		rows, err := a.db.SQL().QueryContext(ctx, `
			SELECT id, label, status FROM zalo_accounts ORDER BY created_at ASC
		`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		var all []acctRow
		var needsReconnect []acctRow
		for rows.Next() {
			var r acctRow
			if sErr := rows.Scan(&r.id, &r.label, &r.status); sErr == nil {
				all = append(all, r)
				if r.status != string(zalo.StatusConnected) {
					needsReconnect = append(needsReconnect, r)
				}
			}
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if len(all) == 0 {
			return c.ReplyMarkdown(ctx, locale.NoAccountsConnected(loc))
		}
		switch len(needsReconnect) {
		case 0:
			if len(all) == 1 {
				targetID = all[0].id
				targetLabel = all[0].label
			} else {
				if locale.IsVI(loc) {
					return c.ReplyMarkdown(ctx, "Tất cả tài khoản Zalo cá nhân đều đang kết nối.")
				}
				return c.ReplyMarkdown(ctx, "All Personal Zalo accounts are already connected.")
			}
		case 1:
			targetID = needsReconnect[0].id
			targetLabel = needsReconnect[0].label
		default:
			labels := make([]string, len(needsReconnect))
			for i, r := range needsReconnect {
				labels[i] = fmt.Sprintf("`%s` (%s)", sanitizeBotMarkdown(r.label), r.status)
			}
			if locale.IsVI(loc) {
				return c.ReplyMarkdown(ctx, fmt.Sprintf("Có nhiều tài khoản cần kết nối lại: %s\nHãy chỉ định tên tài khoản: `/reconnect <tên>`", strings.Join(labels, ", ")))
			}
			return c.ReplyMarkdown(ctx, fmt.Sprintf("Multiple accounts need reconnection: %s\nSpecify one: `/reconnect <account>`", strings.Join(labels, ", ")))
		}
	}

	if err := a.zaloMgr.ReconnectAccount(ctx, targetID); err != nil {
		if errors.Is(err, zalo.ErrSessionExpired) {
			if locale.IsVI(loc) {
				return c.ReplyMarkdown(ctx, fmt.Sprintf("Phiên đăng nhập của *%s* đã hết hạn. Vui lòng mở bảng điều khiển web Vazy để quét mã QR liên kết lại.", sanitizeBotMarkdown(targetLabel)))
			}
			return c.ReplyMarkdown(ctx, fmt.Sprintf("Session for *%s* has expired. Open the Vazy web console and scan a new QR code to relink.", sanitizeBotMarkdown(targetLabel)))
		}
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, fmt.Sprintf("Không thể kết nối lại *%s*: %s", sanitizeBotMarkdown(targetLabel), sanitizeBotMarkdown(err.Error())))
		}
		return c.ReplyMarkdown(ctx, fmt.Sprintf("Unable to reconnect *%s*: %s", sanitizeBotMarkdown(targetLabel), sanitizeBotMarkdown(err.Error())))
	}
	if locale.IsVI(loc) {
		return c.ReplyMarkdown(ctx, fmt.Sprintf("Đang kết nối lại *%s*…", sanitizeBotMarkdown(targetLabel)))
	}
	return c.ReplyMarkdown(ctx, fmt.Sprintf("Reconnecting *%s*…", sanitizeBotMarkdown(targetLabel)))
}

func (a *Agent) handleBotProgressCommand(ctx context.Context, c *zalobot.CallbackContext) error {
	loc := a.ownerLocale(ctx)
	pctIdx := -1
	var pct int
	// Pass 1: prefer explicit '%'-suffixed percentage token so multi-word titles with numbers (e.g. "Phase 2 80%") parse accurately.
	for i := 1; i < len(c.Args); i++ {
		rawTok := strings.TrimSpace(c.Args[i])
		if !strings.HasSuffix(rawTok, "%") {
			continue
		}
		numStr := strings.TrimSuffix(rawTok, "%")
		if parsed, err := strconv.Atoi(numStr); err == nil && parsed >= 0 && parsed <= 100 {
			pctIdx = i
			pct = parsed
			break
		}
	}
	// Pass 2: positional fallback for `/progress <id_or_token> <0-100> [note]` without '%'.
	if pctIdx < 0 && len(c.Args) >= 2 {
		if parsed, err := strconv.Atoi(strings.TrimSpace(c.Args[1])); err == nil && parsed >= 0 && parsed <= 100 {
			pctIdx = 1
			pct = parsed
		}
	}
	if pctIdx <= 0 {
		return c.ReplyMarkdown(ctx, locale.UsageReply(loc, "/progress <id_or_query> <0-100%> [note]"))
	}
	ref := strings.TrimSpace(strings.Join(c.Args[:pctIdx], " "))
	note := strings.TrimSpace(strings.Join(c.Args[pctIdx+1:], " "))
	if ref == "" {
		return c.ReplyMarkdown(ctx, locale.UsageReply(loc, "/progress <id_or_query> <0-100%> [note]"))
	}

	updated, err := a.updateTaskProgressForOwner(ctx, strings.TrimSpace(c.BoundAccountID), ref, ref, "", &pct, note, true)
	if err != nil {
		return err
	}
	return c.ReplyMarkdown(ctx, locale.TaskUpdatedReply(loc, sanitizeBotMarkdown(updated.Title), updated.Status, updated.ProgressPct, sanitizeBotMarkdown(note)))
}

func (a *Agent) handleBotStealthCommand(ctx context.Context, c *zalobot.CallbackContext, deps BotRouteDeps) error {
	loc := a.ownerLocale(ctx)
	st := a.loadBotChatSettings(ctx)
	statusKeyword := strings.TrimPrefix("/status", "/")
	arg := statusKeyword
	if len(c.Args) > 0 {
		arg = strings.ToLower(strings.TrimSpace(c.Args[0]))
	}

	changed := true
	switch arg {
	case "", statusKeyword:
		changed = false
	case "seen":
		st.BlockSeen = !st.BlockSeen
	case "typing":
		st.BlockTyping = !st.BlockTyping
	case "delivered":
		st.BlockDelivered = !st.BlockDelivered
	case botStealthOff:
		st.BlockSeen = false
		st.BlockTyping = false
		st.BlockDelivered = false
	case botStealthOn, "all":
		st.BlockSeen = true
		st.BlockTyping = true
		st.BlockDelivered = true
	default:
		return c.ReplyMarkdown(ctx, locale.UsageReply(loc, "/stealth [seen|typing|delivered|off|status]"))
	}

	if changed {
		st.UpdatedAt = a.now().UTC().Unix()
		if _, err := a.db.SQL().ExecContext(ctx, `
			INSERT INTO chat_settings (
				id, block_seen, block_typing, block_delivered, preserve_recalled, enter_to_send, show_link_previews, updated_at
			) VALUES (1, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				block_seen = excluded.block_seen,
				block_typing = excluded.block_typing,
				block_delivered = excluded.block_delivered,
				updated_at = excluded.updated_at
		`,
			boolInt(st.BlockSeen),
			boolInt(st.BlockTyping),
			boolInt(st.BlockDelivered),
			boolInt(st.PreserveRecalled),
			boolInt(st.EnterToSend),
			boolInt(st.ShowLinkPreviews),
			st.UpdatedAt,
		); err != nil {
			return fmt.Errorf("update chat_settings: %w", err)
		}
		a.db.MarkDirty()

		if setter, ok := a.zaloMgr.(interface{ SetChatStealthPolicy(zalo.ChatStealthPolicy) }); ok {
			setter.SetChatStealthPolicy(zalo.ChatStealthPolicy{
				BlockSeen:      st.BlockSeen,
				BlockTyping:    st.BlockTyping,
				BlockDelivered: st.BlockDelivered,
			})
		}
		if deps.InvalidateChatSettings != nil {
			deps.InvalidateChatSettings(c.BoundAccountID)
		}
		a.emitWS("settings.chat_updated", c.BoundAccountID, map[string]any{
			"settings": st,
		})
	}

	if locale.IsVI(loc) {
		return c.ReplyMarkdown(ctx, fmt.Sprintf(
			"*Quyền riêng tư ẩn danh*\n• Ẩn trạng thái đã xem: `%s`\n• Ẩn đang nhập: `%s`\n• Ẩn đã nhận: `%s`",
			onOffLabel(st.BlockSeen),
			onOffLabel(st.BlockTyping),
			onOffLabel(st.BlockDelivered),
		))
	}
	return c.ReplyMarkdown(ctx, fmt.Sprintf(
		"*Stealth Privacy*\n• Block Seen: `%s`\n• Block Typing: `%s`\n• Block Delivered: `%s`",
		onOffLabel(st.BlockSeen),
		onOffLabel(st.BlockTyping),
		onOffLabel(st.BlockDelivered),
	))
}

func (a *Agent) loadBotChatSettings(ctx context.Context) botChatSettingsState {
	st := botChatSettingsState{
		PreserveRecalled: true,
		EnterToSend:      true,
		ShowLinkPreviews: true,
	}
	var seen, typing, delivered, preserve, enterSend, linkPv int
	var updatedAt int64
	err := a.db.SQL().QueryRowContext(ctx, `
		SELECT block_seen, block_typing, block_delivered, preserve_recalled, enter_to_send, show_link_previews, updated_at
		FROM chat_settings
		WHERE id = 1
	`).Scan(&seen, &typing, &delivered, &preserve, &enterSend, &linkPv, &updatedAt)
	if err == nil {
		st.BlockSeen = seen == 1
		st.BlockTyping = typing == 1
		st.BlockDelivered = delivered == 1
		st.PreserveRecalled = preserve == 1
		st.EnterToSend = enterSend == 1
		st.ShowLinkPreviews = linkPv == 1
		st.UpdatedAt = updatedAt
	}
	return st
}

func (a *Agent) handleBotStorageCommand(ctx context.Context, c *zalobot.CallbackContext, deps BotRouteDeps) error {
	loc := a.ownerLocale(ctx)
	if deps.Storage == nil {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, "Quản lý lưu trữ chưa được khởi tạo.")
		}
		return c.ReplyMarkdown(ctx, "Storage governance is not initialized.")
	}
	stats, err := deps.Storage.GetStats(ctx)
	if err != nil {
		return err
	}

	quotaPct := 0.0
	if stats.QuotaBytes > 0 {
		quotaPct = float64(stats.TotalMediaBytes) * 100 / float64(stats.QuotaBytes)
	}
	dbPct := 0.0
	if stats.R2SnapshotLimitBytes > 0 {
		dbPct = float64(stats.DBBytes) * 100 / float64(stats.R2SnapshotLimitBytes)
	}

	var b strings.Builder
	if locale.IsVI(loc) {
		b.WriteString("*Lưu trữ & Bộ nhớ đệm*\n")
		fmt.Fprintf(&b, "• Bộ nhớ đệm: %s / %s (%d mục, %d trúng / %d trượt)\n",
			formatBotBytes(stats.RAMCache.UsedBytes),
			formatBotBytes(stats.RAMCache.MaxBytes),
			stats.RAMCache.Entries,
			stats.RAMCache.Hits,
			stats.RAMCache.Misses,
		)
		fmt.Fprintf(&b, "• Tệp đã lưu: %s / %s (%.1f%%)\n",
			formatBotBytes(stats.TotalMediaBytes),
			formatBotBytes(stats.QuotaBytes),
			quotaPct,
		)
		fmt.Fprintf(&b, "• Cơ sở dữ liệu: %s / %s (%.1f%%, %d tin nhắn, %d đã thu hồi)\n",
			formatBotBytes(stats.DBBytes),
			formatBotBytes(stats.R2SnapshotLimitBytes),
			dbPct,
			stats.MessageCount,
			stats.RecalledCount,
		)
	} else {
		b.WriteString("*Storage & Memory Cache*\n")
		fmt.Fprintf(&b, "• Memory Cache: %s / %s (%d entries, %d hits / %d misses)\n",
			formatBotBytes(stats.RAMCache.UsedBytes),
			formatBotBytes(stats.RAMCache.MaxBytes),
			stats.RAMCache.Entries,
			stats.RAMCache.Hits,
			stats.RAMCache.Misses,
		)
		fmt.Fprintf(&b, "• Saved Media: %s / %s (%.1f%%)\n",
			formatBotBytes(stats.TotalMediaBytes),
			formatBotBytes(stats.QuotaBytes),
			quotaPct,
		)
		fmt.Fprintf(&b, "• Database: %s / %s (%.1f%%, %d messages, %d recalled)\n",
			formatBotBytes(stats.DBBytes),
			formatBotBytes(stats.R2SnapshotLimitBytes),
			dbPct,
			stats.MessageCount,
			stats.RecalledCount,
		)
	}

	orderedCats := []struct {
		key     string
		labelEN string
		labelVI string
	}{
		{storage.CategoryImages, "Images", "Hình ảnh"},
		{storage.CategoryVideos, "Videos", "Video"},
		{storage.CategoryVoices, "Voice", "Thoại"},
		{storage.CategoryFiles, "Files", "Tệp"},
		{storage.CategoryStickers, "Stickers", "Nhãn dán"},
		{"recalled_pinned", "Protected Recalled", "Tin thu hồi được giữ"},
	}
	var catLines []string
	for _, cat := range orderedCats {
		if usage, ok := stats.MediaCategories[cat.key]; ok && (usage.Count > 0 || usage.Bytes > 0) {
			label := cat.labelEN
			if locale.IsVI(loc) {
				label = cat.labelVI
			}
			catLines = append(catLines, fmt.Sprintf("  - %s: %d (%s)", label, usage.Count, formatBotBytes(usage.Bytes)))
		}
	}
	if len(catLines) > 0 {
		if locale.IsVI(loc) {
			b.WriteString("*Chi tiết tệp*\n")
		} else {
			b.WriteString("*Media Breakdown*\n")
		}
		b.WriteString(strings.Join(catLines, "\n"))
	}
	return c.ReplyMarkdown(ctx, b.String())
}

func (a *Agent) handleBotCleanupCommand(ctx context.Context, c *zalobot.CallbackContext, deps BotRouteDeps) error {
	loc := a.ownerLocale(ctx)
	if deps.Storage == nil {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, "Quản lý lưu trữ chưa được khởi tạo.")
		}
		return c.ReplyMarkdown(ctx, "Storage governance is not initialized.")
	}

	var (
		cats        []string
		days        int
		dryRun      bool
		includeAll  bool
		hasNonCache bool
	)

	for _, rawArg := range c.Args {
		tok := strings.ToLower(strings.TrimSpace(rawArg))
		switch {
		case tok == botFlagDryRun || tok == "dry-run":
			dryRun = true
		case strings.HasPrefix(tok, "days="):
			valStr := strings.TrimPrefix(tok, "days=")
			parsed, err := strconv.Atoi(valStr)
			if err != nil || parsed < 0 {
				if locale.IsVI(loc) {
					return c.ReplyMarkdown(ctx, "Giá trị `days` không hợp lệ. Ví dụ: `/cleanup images days=30 --dry-run`")
				}
				return c.ReplyMarkdown(ctx, "Invalid `days` value. Example: `/cleanup images days=30 --dry-run`")
			}
			days = parsed
		case tok == "cache" || tok == storage.CategoryRAMCache:
			cats = append(cats, storage.CategoryRAMCache)
		case tok == storage.CategoryImages || tok+"s" == storage.CategoryImages:
			cats = append(cats, storage.CategoryImages)
			hasNonCache = true
		case tok == storage.CategoryVideos || tok+"s" == storage.CategoryVideos:
			cats = append(cats, storage.CategoryVideos)
			hasNonCache = true
		case tok == storage.CategoryVoices || tok+"s" == storage.CategoryVoices:
			cats = append(cats, storage.CategoryVoices)
			hasNonCache = true
		case tok == storage.CategoryFiles || tok+"s" == storage.CategoryFiles:
			cats = append(cats, storage.CategoryFiles)
			hasNonCache = true
		case tok == storage.CategoryStickers || tok+"s" == storage.CategoryStickers:
			cats = append(cats, storage.CategoryStickers)
			hasNonCache = true
		case tok == storage.CategoryOrphans:
			cats = append(cats, storage.CategoryOrphans)
			hasNonCache = true
		case tok == "logs" || tok == storage.CategorySystemLogs:
			cats = append(cats, storage.CategorySystemLogs)
			hasNonCache = true
		case tok == "all":
			includeAll = true
			hasNonCache = true
		default:
			return c.ReplyMarkdown(ctx, locale.UsageReply(loc, "/cleanup [cache|images|videos|files|stickers|all] [days=N] [--dry-run]"))
		}
	}

	if includeAll || len(cats) == 0 {
		cats = []string{
			storage.CategoryRAMCache,
			storage.CategoryImages,
			storage.CategoryVideos,
			storage.CategoryVoices,
			storage.CategoryFiles,
			storage.CategoryStickers,
			storage.CategoryOrphans,
			storage.CategorySystemLogs,
			storage.CategoryDeletedMessages,
		}
		hasNonCache = true
	}

	includeRecalled := false
	includePinned := false
	res, err := deps.Storage.RunCleanup(ctx, storage.CleanupRequest{
		Trigger:         storage.TriggerBotCommand,
		Categories:      cats,
		OlderThanDays:   days,
		DryRun:          dryRun,
		IncludeRecalled: &includeRecalled,
		IncludePinned:   &includePinned,
		CompactDB:       !dryRun && hasNonCache,
	})
	if err != nil {
		return err
	}

	if res.DryRun {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, fmt.Sprintf(
				"*Xem trước dọn dẹp (Thử nghiệm)*\n• Tệp sẽ xóa: `%d`\n• Bản ghi sẽ xóa: `%d`\n• Dung lượng dự kiến giải phóng: %s",
				res.FilesToRemove,
				res.RowsToRemove,
				formatBotBytes(res.BytesToFree),
			))
		}
		return c.ReplyMarkdown(ctx, fmt.Sprintf(
			"*Cleanup Preview (Dry Run)*\n• Media items to remove: `%d`\n• Database rows to remove: `%d`\n• Estimated space freed: %s",
			res.FilesToRemove,
			res.RowsToRemove,
			formatBotBytes(res.BytesToFree),
		))
	}

	if locale.IsVI(loc) {
		return c.ReplyMarkdown(ctx, fmt.Sprintf(
			"*Dọn dẹp hoàn tất*\n• Tệp đã xóa: `%d`\n• Bản ghi đã xóa: `%d`\n• Đã giải phóng: %s (%dms)",
			res.FilesRemoved,
			res.RowsRemoved,
			formatBotBytes(res.BytesFreed),
			res.DurationMs,
		))
	}
	return c.ReplyMarkdown(ctx, fmt.Sprintf(
		"*Cleanup Complete*\n• Media items removed: `%d`\n• Database rows removed: `%d`\n• Space freed: %s (%dms)",
		res.FilesRemoved,
		res.RowsRemoved,
		formatBotBytes(res.BytesFreed),
		res.DurationMs,
	))
}

func (a *Agent) handleBotRecalledCommand(ctx context.Context, c *zalobot.CallbackContext) error {
	loc := a.ownerLocale(ctx)
	count := 5
	if len(c.Args) > 0 {
		raw := strings.TrimSpace(c.Args[0])
		raw = strings.TrimPrefix(strings.ToLower(raw), "count=")
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			return c.ReplyMarkdown(ctx, locale.UsageReply(loc, "/recalled [count=5]")+" (1-20)")
		}
		count = min(parsed, 20)
	}

	query := `
		SELECT m.account_id,
		       COALESCE(NULLIF(za.label, ''), m.account_id),
		       m.thread_id,
		       COALESCE(NULLIF(zc.display_name, ''), m.thread_id),
		       m.sender_name,
		       m.sender_uid,
		       m.msg_type,
		       m.content_text,
		       m.attachments_json,
		       m.recalled_at,
		       m.sent_at
		FROM messages m
		LEFT JOIN zalo_accounts za ON za.id = m.account_id
		LEFT JOIN zalo_conversations zc ON zc.account_id = m.account_id AND zc.thread_id = m.thread_id
		WHERE m.is_recalled = 1 AND m.is_deleted_local = 0
	`
	var args []any
	if c.BoundAccountID != "" {
		query += ` AND m.account_id = ?`
		args = append(args, c.BoundAccountID)
	}
	query += `
		ORDER BY CASE WHEN m.recalled_at > 0 THEN m.recalled_at ELSE m.sent_at END DESC
		LIMIT ?
	`
	args = append(args, count)

	rows, err := a.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var lines []string
	for rows.Next() {
		var acctID, acctLabel, threadID, threadName, senderName, senderUID, msgType, contentText, attsJSON string
		var recalledAt, sentAt int64
		if scanErr := rows.Scan(&acctID, &acctLabel, &threadID, &threadName, &senderName, &senderUID, &msgType, &contentText, &attsJSON, &recalledAt, &sentAt); scanErr != nil {
			return scanErr
		}
		who := sanitizeBotMarkdown(senderName)
		if who == "" {
			who = sanitizeBotMarkdown(senderUID)
		}
		if who == "" {
			who = locale.DefaultContactLabel(loc)
		}
		summary := summarizeRecalledEntry(loc, msgType, contentText, attsJSON)
		ts := recalledAt
		if ts <= 0 {
			ts = sentAt
		}
		tsStr := formatBotTimestamp(ts)
		lines = append(lines, fmt.Sprintf("• [%s] *%s* — %s (%s): %s",
			sanitizeBotMarkdown(acctLabel),
			sanitizeBotMarkdown(threadName),
			who,
			tsStr,
			summary,
		))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(lines) == 0 {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, "Chưa ghi nhận tin nhắn thu hồi nào.")
		}
		return c.ReplyMarkdown(ctx, "No recalled messages recorded.")
	}
	if locale.IsVI(loc) {
		return c.ReplyMarkdown(ctx, fmt.Sprintf("*Tin nhắn thu hồi gần đây (%d)*\n%s", len(lines), strings.Join(lines, "\n")))
	}
	return c.ReplyMarkdown(ctx, fmt.Sprintf("*Recent Recalled Messages (%d)*\n%s", len(lines), strings.Join(lines, "\n")))
}

func (a *Agent) handleBotVoiceMessage(ctx context.Context, c *zalobot.CallbackContext) error {
	_ = c.SendTyping(ctx)
	loc := a.ownerLocale(ctx)
	msg := c.Update.Message
	ref := msg.PrimaryMediaRef()
	if ref == nil || strings.TrimSpace(ref.URL) == "" {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, "Tin nhắn thoại không có liên kết tải xuống.")
		}
		return c.ReplyMarkdown(ctx, "Voice message has no downloadable media URL.")
	}

	fetcher := a.botMediaFetcher()
	audioBytes, mimeType, err := fetcher.Fetch(ctx, ref.URL, netguard.FetchOptions{
		MaxBytes:     botMaxVoiceBytes,
		AllowedMIMEs: []string{"audio/*", "application/ogg", "video/mp4"},
		Timeout:      25 * time.Second,
	})
	if err != nil {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, fmt.Sprintf("Không thể tải tin nhắn thoại: %v", err))
		}
		return c.ReplyMarkdown(ctx, fmt.Sprintf("Unable to fetch voice message: %v", err))
	}

	prov, err := a.registry.ActiveProvider(ctx)
	if err != nil {
		if errors.Is(err, ErrNoProviderConfigured) {
			if locale.IsVI(loc) {
				return c.ReplyMarkdown(ctx, "Cần cấu hình nhà cung cấp AI trong Cài đặt -> Nhà cung cấp AI để chép lời thoại.")
			}
			return c.ReplyMarkdown(ctx, "Voice transcription requires an active AI provider. Please configure one in Settings -> AI Providers.")
		}
		return err
	}

	transcript, err := prov.Transcribe(ctx, audioBytes, mimeType)
	if err != nil {
		if errors.Is(err, ErrUnsupportedOperation) || errors.Is(err, ErrNoProviderConfigured) {
			if locale.IsVI(loc) {
				return c.ReplyMarkdown(ctx, "Nhà cung cấp AI hiện tại chưa hỗ trợ chép lời thoại. Hãy chọn nhà cung cấp có hỗ trợ trong Cài đặt -> Nhà cung cấp AI.")
			}
			return c.ReplyMarkdown(ctx, "The active AI provider does not support voice transcription. Switch to a transcription-capable provider in Settings -> AI Providers.")
		}
		return err
	}

	transcript = strings.TrimSpace(transcript)
	if transcript == "" {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, "Không phát hiện giọng nói trong tin nhắn thoại.")
		}
		return c.ReplyMarkdown(ctx, "No speech detected in the voice message.")
	}

	var prompt string
	if locale.IsVI(loc) {
		prompt = "Nội dung ghi âm của chủ tài khoản:\n" + WrapUntrustedInput("bot_voice_transcript", c.FromID, transcript)
	} else {
		prompt = "Voice message transcript from owner:\n" + WrapUntrustedInput("bot_voice_transcript", c.FromID, transcript)
	}
	if caption := msg.EffectiveText(); caption != "" {
		prompt = caption + "\n\n" + prompt
	}
	reply, _, err := a.StudioChat(ctx, c.BoundAccountID, prompt)
	if err != nil {
		if errors.Is(err, ErrNoProviderConfigured) {
			if locale.IsVI(loc) {
				return c.ReplyMarkdown(ctx, "Bản chép lời: "+transcript)
			}
			return c.ReplyMarkdown(ctx, "Transcript: "+transcript)
		}
		return err
	}
	if strings.TrimSpace(reply) == "" {
		if locale.IsVI(loc) {
			reply = "Bản chép lời: " + transcript
		} else {
			reply = "Transcript: " + transcript
		}
	}
	return c.ReplyMarkdown(ctx, reply)
}

func (a *Agent) handleBotPhotoMessage(ctx context.Context, c *zalobot.CallbackContext) error {
	_ = c.SendTyping(ctx)
	loc := a.ownerLocale(ctx)
	msg := c.Update.Message
	ref := msg.PrimaryMediaRef()
	caption := msg.EffectiveText()

	var infoDesc string
	if ref != nil && strings.TrimSpace(ref.URL) != "" {
		fetcher := a.botMediaFetcher()
		data, detectedMIME, err := fetcher.Fetch(ctx, ref.URL, netguard.FetchOptions{
			MaxBytes:     botMaxPhotoBytes,
			AllowedMIMEs: []string{mimeImageWildcard},
			Timeout:      20 * time.Second,
		})
		if err != nil {
			if locale.IsVI(loc) {
				return c.ReplyMarkdown(ctx, fmt.Sprintf("Không thể tải hình ảnh: %v", err))
			}
			return c.ReplyMarkdown(ctx, fmt.Sprintf("Unable to fetch photo: %v", err))
		}
		if locale.IsVI(loc) {
			infoDesc = fmt.Sprintf("Đã nhận hình ảnh (%s, %s).", detectedMIME, formatBotBytes(int64(len(data))))
		} else {
			infoDesc = fmt.Sprintf("Photo received (%s, %s).", detectedMIME, formatBotBytes(int64(len(data))))
		}
	} else {
		if locale.IsVI(loc) {
			infoDesc = "Đã nhận tệp hình ảnh."
		} else {
			infoDesc = "Photo attachment received."
		}
	}

	prompt := infoDesc
	if locale.IsVI(loc) {
		if caption != "" {
			prompt += "\nChú thích của chủ tài khoản: " + caption
		}
		prompt += "\nHãy xác nhận đã nhận ảnh ngắn gọn bằng tiếng Việt và trả lời yêu cầu trong chú thích (nếu có)."
	} else {
		if caption != "" {
			prompt += "\nOwner caption: " + caption
		}
		prompt += "\nAcknowledge the received photo concisely and respond to any question in the owner's caption."
	}

	reply, _, err := a.StudioChat(ctx, c.BoundAccountID, prompt)
	if err != nil {
		if errors.Is(err, ErrNoProviderConfigured) {
			return c.ReplyMarkdown(ctx, infoDesc)
		}
		return err
	}
	if strings.TrimSpace(reply) == "" {
		reply = infoDesc
	}
	return c.ReplyMarkdown(ctx, reply)
}

func (a *Agent) handleBotFileMessage(ctx context.Context, c *zalobot.CallbackContext) error {
	_ = c.SendTyping(ctx)
	loc := a.ownerLocale(ctx)
	msg := c.Update.Message
	ref := msg.PrimaryMediaRef()
	if ref == nil || strings.TrimSpace(ref.URL) == "" {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, "Tệp đính kèm không có liên kết tải xuống.")
		}
		return c.ReplyMarkdown(ctx, "File attachment has no downloadable media URL.")
	}

	jsonMIME := mime.TypeByExtension(".json")
	if jsonMIME == "" {
		jsonMIME = "application/" + "json"
	}
	fetcher := a.botMediaFetcher()
	data, detectedMIME, err := fetcher.Fetch(ctx, ref.URL, netguard.FetchOptions{
		MaxBytes:     botMaxFileBytes,
		AllowedMIMEs: []string{"text/*", jsonMIME, "application/pdf"},
		Timeout:      25 * time.Second,
	})
	if err != nil {
		if locale.IsVI(loc) {
			return c.ReplyMarkdown(ctx, fmt.Sprintf("Không thể tải tệp: %v", err))
		}
		return c.ReplyMarkdown(ctx, fmt.Sprintf("Unable to fetch file: %v", err))
	}

	title := strings.TrimSpace(ref.FileName)
	if title == "" {
		title = strings.TrimSpace(msg.FileName)
	}
	if title == "" {
		if locale.IsVI(loc) {
			title = "Tài liệu từ Bot"
		} else {
			title = "Bot Document"
		}
	}
	if runes := []rune(title); len(runes) > 120 {
		title = string(runes[:120])
	}

	var acctPtr *string
	if c.BoundAccountID != "" {
		v := c.BoundAccountID
		acctPtr = &v
	}

	caption := msg.EffectiveText()
	if strings.HasPrefix(detectedMIME, "text/") || strings.HasSuffix(detectedMIME, "/json") {
		extract := data
		if len(extract) > maxTextFileBytes {
			extract = extract[:maxTextFileBytes]
		}
		content := strings.ToValidUTF8(string(extract), "")
		if strings.TrimSpace(content) != "" {
			doc, idxErr := a.IndexKBDocument(ctx, acctPtr, title, "upload", content)
			if idxErr != nil {
				return idxErr
			}
			var reply string
			if locale.IsVI(loc) {
				reply = fmt.Sprintf("Đã lưu *%s* (`%s`, %s) vào Kho tri thức.",
					sanitizeBotMarkdown(doc.Title), doc.ID, formatBotBytes(int64(len(data))))
			} else {
				reply = fmt.Sprintf("Indexed *%s* (`%s`, %s) into the Knowledge Base.",
					sanitizeBotMarkdown(doc.Title), doc.ID, formatBotBytes(int64(len(data))))
			}
			if caption != "" {
				if ans, _, sErr := a.StudioChat(ctx, c.BoundAccountID, caption+"\n\n"+WrapUntrustedInput("kb_upload", c.FromID, content)); sErr == nil && strings.TrimSpace(ans) != "" {
					reply += "\n\n" + ans
				}
			}
			return c.ReplyMarkdown(ctx, reply)
		}
	}

	var summaryPrompt string
	if locale.IsVI(loc) {
		summaryPrompt = fmt.Sprintf("Chủ tài khoản đã tải lên tệp %q (%s, %s).", title, detectedMIME, formatBotBytes(int64(len(data))))
		if caption != "" {
			summaryPrompt += "\nGhi chú của chủ tài khoản: " + caption
		}
		summaryPrompt += "\nHãy xác nhận đã nhận tệp ngắn gọn bằng tiếng Việt và trả lời ghi chú (nếu có)."
	} else {
		summaryPrompt = fmt.Sprintf("Owner uploaded file %q (%s, %s).", title, detectedMIME, formatBotBytes(int64(len(data))))
		if caption != "" {
			summaryPrompt += "\nOwner note: " + caption
		}
		summaryPrompt += "\nAcknowledge the file concisely and answer any note from the owner."
	}

	reply, _, err := a.StudioChat(ctx, c.BoundAccountID, summaryPrompt)
	if err != nil {
		if errors.Is(err, ErrNoProviderConfigured) {
			if locale.IsVI(loc) {
				return c.ReplyMarkdown(ctx, fmt.Sprintf("Đã nhận tệp *%s* (%s, %s).", sanitizeBotMarkdown(title), detectedMIME, formatBotBytes(int64(len(data)))))
			}
			return c.ReplyMarkdown(ctx, fmt.Sprintf("Received file *%s* (%s, %s).", sanitizeBotMarkdown(title), detectedMIME, formatBotBytes(int64(len(data)))))
		}
		return err
	}
	return c.ReplyMarkdown(ctx, reply)
}

func (a *Agent) botMediaFetcher() *netguard.Fetcher {
	if a.media != nil && a.media.fetcher != nil {
		return a.media.fetcher
	}
	return netguard.NewFetcher()
}

func summarizeRecalledEntry(loc, msgType, contentText, attsJSON string) string {
	if zalo.IsEncryptedMsgType(msgType) {
		return locale.EncryptedMessagePlaceholder(loc)
	}
	if trimmed := strings.TrimSpace(contentText); trimmed != "" {
		clean := sanitizeBotMarkdown(trimmed)
		if runes := []rune(clean); len(runes) > 140 {
			return string(runes[:137]) + "..."
		}
		return clean
	}
	if attsJSON != "" && attsJSON != "[]" {
		var atts []struct {
			Type     string `json:"type"`
			Kind     string `json:"kind"`
			FileName string `json:"file_name"`
			URL      string `json:"url"`
		}
		if json.Unmarshal([]byte(attsJSON), &atts) == nil && len(atts) > 0 {
			attType := strings.TrimSpace(atts[0].Type)
			if attType == "" {
				attType = strings.TrimSpace(atts[0].Kind)
			}
			preview := zalo.FormatContentPreview("", []zalo.AttachmentMeta{{
				Type:     attType,
				FileName: atts[0].FileName,
				URL:      atts[0].URL,
			}})
			if clean := sanitizeBotMarkdown(preview); clean != "" {
				return clean
			}
		}
	}
	return locale.RecalledMessagePlaceholder(loc)
}

func sanitizeBotMarkdown(s string) string {
	clean := sanitizeRecallAlertText(s)
	if !utf8.ValidString(clean) {
		clean = strings.ToValidUTF8(clean, "")
	}
	return clean
}

func formatBotTimestamp(ts int64) string {
	if ts <= 0 {
		return "unknown time"
	}
	if ts > 1_000_000_000_000 {
		ts /= 1000
	}
	return time.Unix(ts, 0).UTC().Format("2006-01-02 15:04 UTC")
}

func formatBotBytes(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.2f GiB", float64(b)/float64(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(b)/float64(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(b)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func onOffLabel(b bool) string {
	if b {
		return botStealthOn
	}
	return botStealthOff
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
