// Package zalobot implements the Official Zalo Bot Platform client
// (https://bot.zaloplatforms.com/docs), mutually exclusive Long Polling and
// constant-time-authenticated Webhook transports, 2000-char UTF-16 chunking,
// strict Owner allowlist enforcement, and command/NL routing.
package zalobot

import "context"

// BotMode defines the mutually exclusive update transport for an Official Zalo Bot.
type BotMode string

const (
	ModePolling BotMode = "polling"
	ModeWebhook BotMode = "webhook"
)

// BotStatus represents the operational status of a managed Official Zalo Bot.
type BotStatus string

const (
	StatusDisconnected BotStatus = "disconnected"
	StatusRunning      BotStatus = "running"
	StatusQuotaPaused  BotStatus = "quota_paused"
	StatusError        BotStatus = "error"
)

// BotDTO is the public non-secret representation of a persisted Official Zalo Bot.
type BotDTO struct {
	ID               string    `json:"id"`
	BotZaloID        string    `json:"bot_zalo_id"`
	Label            string    `json:"label"`
	Username         string    `json:"username"`
	Mode             BotMode   `json:"mode"`
	BoundAccountID   *string   `json:"bound_account_id"`
	OwnerIDs         []string  `json:"owner_ids"`
	WebhookURL       string    `json:"webhook_url"`
	MonthlySentCount int       `json:"monthly_sent_count"`
	QuotaMonth       string    `json:"quota_month"`
	Status           BotStatus `json:"status"`
	LastError        string    `json:"last_error"`
	Enabled          bool      `json:"enabled"`
}

// CreateBotRequest specifies inputs for creating and registering an Official Zalo Bot.
type CreateBotRequest struct {
	Label          string   `json:"label"`
	BotToken       string   `json:"bot_token"`
	Mode           BotMode  `json:"mode"`
	BoundAccountID *string  `json:"bound_account_id"`
	OwnerIDs       []string `json:"owner_ids"`
	WebhookSecret  string   `json:"webhook_secret"`
}

// UpdateBotRequest specifies mutable fields on an existing Official Zalo Bot.
type UpdateBotRequest struct {
	Label          *string   `json:"label"`
	Mode           *BotMode  `json:"mode"`
	BoundAccountID *string   `json:"bound_account_id"`
	ClearBinding   bool      `json:"clear_binding"`
	OwnerIDs       *[]string `json:"owner_ids"`
	WebhookSecret  *string   `json:"webhook_secret"`
	Enabled        *bool     `json:"enabled"`
}

// BotInfo models the response of getMe.
type BotInfo struct {
	ID            string `json:"id"`
	AccountName   string `json:"account_name"`
	AccountType   string `json:"account_type"`
	CanJoinGroups bool   `json:"can_join_groups"`
}

// User models a Zalo Bot API sender/recipient profile.
type User struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	IsBot       bool   `json:"is_bot"`
}

// Chat models a Zalo Bot API conversation target.
type Chat struct {
	ID       string `json:"id"`
	ChatType string `json:"chat_type"`
}

// Message models an incoming or outgoing Zalo Bot Platform message.
type Message struct {
	MessageID string `json:"message_id"`
	From      User   `json:"from"`
	Chat      Chat   `json:"chat"`
	Date      int64  `json:"date"`
	Text      string `json:"text"`
}

// Update models one event returned by getUpdates or delivered via webhook.
type Update struct {
	EventName string   `json:"event_name"`
	Message   *Message `json:"message"`
}

// GetUpdatesRequest configures getUpdates long polling.
type GetUpdatesRequest struct {
	Timeout int   `json:"timeout,omitempty"` // seconds
	Offset  int64 `json:"offset,omitempty"`
}

// TextStyle specifies a UTF-16 offset style span on sendMessage.
type TextStyle struct {
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	Style  string `json:"style"`
}

// SendMessageRequest configures sendMessage.
type SendMessageRequest struct {
	ChatID     string      `json:"chat_id"`
	Text       string      `json:"text"`
	ParseMode  string      `json:"parse_mode,omitempty"` // "" | "markdown" | "html"
	TextStyles []TextStyle `json:"text_styles,omitempty"`
}

// SendPhotoRequest configures sendPhoto.
type SendPhotoRequest struct {
	ChatID  string `json:"chat_id"`
	Photo   string `json:"photo"`
	Caption string `json:"caption,omitempty"`
}

// SendStickerRequest configures sendSticker.
type SendStickerRequest struct {
	ChatID  string `json:"chat_id"`
	Sticker string `json:"sticker"`
}

// SendVoiceRequest configures sendVoice (.aac).
type SendVoiceRequest struct {
	ChatID string `json:"chat_id"`
	Voice  string `json:"voice"`
}

// SendFileRequest configures sendFile.
type SendFileRequest struct {
	ChatID string `json:"chat_id"`
	File   string `json:"file"`
}

// WebhookInfo models the response of getWebhookInfo.
type WebhookInfo struct {
	URL       string `json:"url"`
	UpdatedAt int64  `json:"updated_at"`
}

// WebhookTestResult models the response of testWebhook.
type WebhookTestResult struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code"`
	Diagnostic string `json:"diagnostic"`
}

// CommandContext carries verified owner context into M3 CommandHandler callbacks.
type CommandContext struct {
	BotID          string
	BoundAccountID string // empty when unified across all accounts
	FromID         string
	ChatID         string
	RawText        string
}

// CommandHandler handles authorized owner slash commands and natural-language queries.
type CommandHandler interface {
	HandleBrief(ctx context.Context, cmd CommandContext) (string, error)
	HandleTasks(ctx context.Context, cmd CommandContext) (string, error)
	HandlePending(ctx context.Context, cmd CommandContext) (string, error)
	HandleApprove(ctx context.Context, cmd CommandContext, shortCode string) (string, error)
	HandleEdit(ctx context.Context, cmd CommandContext, shortCode, editedText string) (string, error)
	HandleReject(ctx context.Context, cmd CommandContext, shortCode string) (string, error)
	HandlePause(ctx context.Context, cmd CommandContext, threadRef, duration string) (string, error)
	HandleStatus(ctx context.Context, cmd CommandContext) (string, error)
	HandleNaturalLanguage(ctx context.Context, cmd CommandContext, text string) (string, error)
}
