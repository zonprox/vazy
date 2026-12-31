// Package zalobot implements the Official Zalo Bot Platform client
// (https://bot.zaloplatforms.com/docs), mutually exclusive Long Polling and
// constant-time-authenticated Webhook transports, 2000-char UTF-16 chunking,
// strict Owner allowlist enforcement, and command/NL routing.
package zalobot

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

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

var messageLinkPattern = regexp.MustCompile(`https?://[^\s<>()"'\]]+`)

// FlexibleMediaRef decodes an Official Zalo Bot Platform media field that may arrive
// either as a JSON string (URL or file_id) or as a structured JSON object.
type FlexibleMediaRef struct {
	URL      string `json:"url,omitempty"`
	FileID   string `json:"file_id,omitempty"`
	FileName string `json:"file_name,omitempty"`
	FileSize int64  `json:"file_size,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Raw      string `json:"-"`
}

// IsSet reports whether any media reference field is populated.
func (f FlexibleMediaRef) IsSet() bool {
	return strings.TrimSpace(f.URL) != "" ||
		strings.TrimSpace(f.FileID) != "" ||
		strings.TrimSpace(f.FileName) != "" ||
		strings.TrimSpace(f.Raw) != ""
}

// IsZero reports whether the FlexibleMediaRef has no populated fields (used by json/v2 omitempty).
func (f FlexibleMediaRef) IsZero() bool {
	return !f.IsSet() && f.FileSize == 0 && strings.TrimSpace(f.MimeType) == ""
}

// EffectiveURL returns the URL if present (either URL field or HTTP(S) Raw value).
func (f FlexibleMediaRef) EffectiveURL() string {
	if u := strings.TrimSpace(f.URL); u != "" {
		return u
	}
	raw := strings.TrimSpace(f.Raw)
	if strings.HasPrefix(strings.ToLower(raw), "http://") || strings.HasPrefix(strings.ToLower(raw), "https://") {
		return raw
	}
	return ""
}

// UnmarshalJSONFrom decodes either a JSON string, JSON null, or JSON object into FlexibleMediaRef.
func (f *FlexibleMediaRef) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	switch dec.PeekKind() {
	case 'n':
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		*f = FlexibleMediaRef{}
		return nil
	case '"':
		tok, err := dec.ReadToken()
		if err != nil {
			return err
		}
		val := strings.TrimSpace(tok.String())
		*f = FlexibleMediaRef{Raw: val}
		low := strings.ToLower(val)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
			f.URL = val
		} else if val != "" {
			f.FileID = val
		}
		return nil
	case '{':
		var obj struct {
			URL      string `json:"url"`
			FileID   string `json:"file_id"`
			FileName string `json:"file_name"`
			FileSize int64  `json:"file_size"`
			MimeType string `json:"mime_type"`
		}
		if err := json.UnmarshalDecode(dec, &obj); err != nil {
			return err
		}
		*f = FlexibleMediaRef{
			URL:      strings.TrimSpace(obj.URL),
			FileID:   strings.TrimSpace(obj.FileID),
			FileName: strings.TrimSpace(obj.FileName),
			FileSize: obj.FileSize,
			MimeType: strings.TrimSpace(obj.MimeType),
		}
		if f.URL != "" {
			f.Raw = f.URL
		} else {
			f.Raw = f.FileID
		}
		return nil
	default:
		return fmt.Errorf("unexpected JSON token %v for FlexibleMediaRef", dec.PeekKind())
	}
}

// MessageAttachment models a normalized attachment entry on an incoming Bot message.
type MessageAttachment struct {
	Type     string `json:"type,omitempty"` // "photo" | "image" | "sticker" | "voice" | "audio" | "file" | "link"
	URL      string `json:"url,omitempty"`
	FileID   string `json:"file_id,omitempty"`
	FileName string `json:"file_name,omitempty"`
	FileSize int64  `json:"file_size,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Sticker  string `json:"sticker,omitempty"`
}

// Message models an incoming or outgoing Zalo Bot Platform message.
type Message struct {
	MessageID    string              `json:"message_id"`
	From         User                `json:"from"`
	Chat         Chat                `json:"chat"`
	Date         int64               `json:"date"`
	Text         string              `json:"text"`
	Caption      string              `json:"caption,omitempty"`
	Photo        FlexibleMediaRef    `json:"photo,omitzero"`
	Sticker      FlexibleMediaRef    `json:"sticker,omitzero"`
	Voice        FlexibleMediaRef    `json:"voice,omitzero"`
	File         FlexibleMediaRef    `json:"file,omitzero"`
	FileName     string              `json:"file_name,omitempty"`
	PhotoURL     string              `json:"photo_url,omitempty"`
	StickerURL   string              `json:"sticker_url,omitempty"`
	VoiceURL     string              `json:"voice_url,omitempty"`
	FileURL      string              `json:"file_url,omitempty"`
	FileSize     int64               `json:"file_size,omitempty"`
	LinkURL      string              `json:"link_url,omitempty"`
	Title        string              `json:"title,omitempty"`
	Description  string              `json:"description,omitempty"`
	ThumbnailURL string              `json:"thumbnail_url,omitempty"`
	MessageType  string              `json:"message_type,omitempty"`
	Attachments  []MessageAttachment `json:"attachments,omitempty"`
}

// EffectiveText returns the trimmed message Text, falling back to Caption.
func (m *Message) EffectiveText() string {
	if m == nil {
		return ""
	}
	if t := strings.TrimSpace(m.Text); t != "" {
		return t
	}
	return strings.TrimSpace(m.Caption)
}

// HasPhoto reports whether the message carries a photo or image payload.
func (m *Message) HasPhoto() bool {
	if m == nil {
		return false
	}
	return m.Photo.IsSet() || strings.TrimSpace(m.PhotoURL) != "" || m.hasAttachmentType("photo", "image")
}

// HasSticker reports whether the message carries a sticker payload.
func (m *Message) HasSticker() bool {
	if m == nil {
		return false
	}
	return m.Sticker.IsSet() || strings.TrimSpace(m.StickerURL) != "" || m.hasAttachmentType("sticker")
}

// HasVoice reports whether the message carries a voice or audio payload.
func (m *Message) HasVoice() bool {
	if m == nil {
		return false
	}
	return m.Voice.IsSet() || strings.TrimSpace(m.VoiceURL) != "" || m.hasAttachmentType("voice", "audio")
}

// HasFile reports whether the message carries a file or document payload.
func (m *Message) HasFile() bool {
	if m == nil {
		return false
	}
	return m.File.IsSet() || strings.TrimSpace(m.FileURL) != "" || m.hasAttachmentType("file", "document")
}

func (m *Message) hasAttachmentType(types ...string) bool {
	for _, att := range m.Attachments {
		t := strings.ToLower(strings.TrimSpace(att.Type))
		if slices.Contains(types, t) {
			return true
		}
	}
	return false
}

// ExtractLinks extracts deduplicated HTTP/HTTPS URLs from the message text/caption
// and any link attachments.
func (m *Message) ExtractLinks() []string {
	if m == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	add := func(raw string) {
		cleaned := strings.TrimRight(strings.TrimSpace(raw), ".,;:!?)")
		if cleaned == "" {
			return
		}
		if _, ok := seen[cleaned]; ok {
			return
		}
		seen[cleaned] = struct{}{}
		out = append(out, cleaned)
	}

	if text := m.EffectiveText(); text != "" {
		for _, match := range messageLinkPattern.FindAllString(text, -1) {
			add(match)
		}
	}
	if link := strings.TrimSpace(m.LinkURL); link != "" {
		low := strings.ToLower(link)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
			add(link)
		}
	}
	for _, att := range m.Attachments {
		if strings.EqualFold(strings.TrimSpace(att.Type), "link") && att.URL != "" {
			add(att.URL)
		}
	}
	return out
}

// PrimaryMediaRef returns the primary media attachment carried by the message, or nil.
func (m *Message) PrimaryMediaRef() *MessageAttachment {
	if m == nil {
		return nil
	}
	if m.Voice.IsSet() || strings.TrimSpace(m.VoiceURL) != "" {
		return &MessageAttachment{
			Type:     "voice",
			URL:      firstNonEmpty(m.Voice.EffectiveURL(), m.VoiceURL),
			FileID:   m.Voice.FileID,
			FileName: firstNonEmpty(m.Voice.FileName, m.FileName),
			FileSize: firstNonZero(m.Voice.FileSize, m.FileSize),
			MimeType: m.Voice.MimeType,
		}
	}
	if m.Photo.IsSet() || strings.TrimSpace(m.PhotoURL) != "" {
		return &MessageAttachment{
			Type:     "photo",
			URL:      firstNonEmpty(m.Photo.EffectiveURL(), m.PhotoURL),
			FileID:   m.Photo.FileID,
			FileName: firstNonEmpty(m.Photo.FileName, m.FileName),
			FileSize: firstNonZero(m.Photo.FileSize, m.FileSize),
			MimeType: m.Photo.MimeType,
		}
	}
	if m.File.IsSet() || strings.TrimSpace(m.FileURL) != "" {
		return &MessageAttachment{
			Type:     "file",
			URL:      firstNonEmpty(m.File.EffectiveURL(), m.FileURL),
			FileID:   m.File.FileID,
			FileName: firstNonEmpty(m.File.FileName, m.FileName),
			FileSize: firstNonZero(m.File.FileSize, m.FileSize),
			MimeType: m.File.MimeType,
		}
	}
	if m.Sticker.IsSet() || strings.TrimSpace(m.StickerURL) != "" {
		return &MessageAttachment{
			Type:     "sticker",
			URL:      firstNonEmpty(m.Sticker.EffectiveURL(), m.StickerURL),
			FileID:   m.Sticker.FileID,
			FileName: m.Sticker.FileName,
			FileSize: firstNonZero(m.Sticker.FileSize, m.FileSize),
			MimeType: m.Sticker.MimeType,
			Sticker:  firstNonEmpty(m.Sticker.FileID, m.Sticker.Raw, m.StickerURL),
		}
	}
	for _, att := range m.Attachments {
		if att.URL != "" || att.FileID != "" || att.FileName != "" || att.Sticker != "" {
			cp := att
			cp.FileName = firstNonEmpty(cp.FileName, m.FileName)
			cp.FileSize = firstNonZero(cp.FileSize, m.FileSize)
			return &cp
		}
	}
	return nil
}

// PrimaryMediaURL returns the primary downloadable URL from the message's media payloads, if any.
func (m *Message) PrimaryMediaURL() string {
	ref := m.PrimaryMediaRef()
	if ref == nil {
		return ""
	}
	return strings.TrimSpace(ref.URL)
}

func firstNonZero(values ...int64) int64 {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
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
	Start int      `json:"start"`
	Len   int      `json:"len"`
	St    []string `json:"st"`
}

// SendMessageRequest configures sendMessage.
type SendMessageRequest struct {
	ChatID           string      `json:"chat_id"`
	Text             string      `json:"text"`
	ParseMode        string      `json:"parse_mode,omitempty"` // "" | "markdown" | "html"
	TextStyles       []TextStyle `json:"text_styles,omitempty"`
	ReplyToMessageID string      `json:"reply_to_message_id,omitempty"`
}

// SendPhotoRequest configures sendPhoto.
type SendPhotoRequest struct {
	ChatID           string `json:"chat_id"`
	Photo            string `json:"photo"`
	Caption          string `json:"caption,omitempty"`
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
}

// SendStickerRequest configures sendSticker.
type SendStickerRequest struct {
	ChatID           string `json:"chat_id"`
	Sticker          string `json:"sticker"`
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
}

// SendVoiceRequest configures sendVoice (.aac).
type SendVoiceRequest struct {
	ChatID           string `json:"chat_id"`
	VoiceURL         string `json:"voice_url"`
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
}

// SendFileRequest configures sendFile.
type SendFileRequest struct {
	ChatID           string `json:"chat_id"`
	FileURL          string `json:"file_url"`
	FileName         string `json:"file_name,omitempty"`
	Caption          string `json:"caption,omitempty"`
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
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
