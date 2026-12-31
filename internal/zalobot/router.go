package zalobot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"vazy/internal/locale"
)

// Filter evaluates whether an incoming Zalo Bot message matches a routing predicate.
type Filter func(msg *Message) bool

// And returns a Filter that matches only when both f and other match.
func (f Filter) And(other Filter) Filter {
	return func(msg *Message) bool {
		if f != nil && !f(msg) {
			return false
		}
		if other != nil && !other(msg) {
			return false
		}
		return true
	}
}

// Or returns a Filter that matches when either f or other matches.
func (f Filter) Or(other Filter) Filter {
	return func(msg *Message) bool {
		if f != nil && f(msg) {
			return true
		}
		if other != nil && other(msg) {
			return true
		}
		return false
	}
}

// Not returns the logical negation of f.
func (f Filter) Not() Filter {
	return func(msg *Message) bool {
		if f == nil {
			return false
		}
		return !f(msg)
	}
}

// Not returns the logical negation of f.
func Not(f Filter) Filter {
	return f.Not()
}

var (
	// FilterAll matches any non-nil incoming message.
	FilterAll Filter = func(msg *Message) bool {
		return msg != nil
	}

	// FilterText matches messages with non-empty text or caption.
	FilterText Filter = func(msg *Message) bool {
		return msg != nil && msg.EffectiveText() != ""
	}

	// FilterCommand matches messages whose effective text begins with a slash command.
	FilterCommand Filter = func(msg *Message) bool {
		if msg == nil {
			return false
		}
		_, _, _, isCmd := parseSlashCommand(msg.EffectiveText())
		return isCmd
	}

	// FilterPhoto matches messages carrying photo/image attachments.
	FilterPhoto Filter = func(msg *Message) bool {
		return msg != nil && msg.HasPhoto()
	}

	// FilterSticker matches messages carrying sticker attachments.
	FilterSticker Filter = func(msg *Message) bool {
		return msg != nil && msg.HasSticker()
	}

	// FilterVoice matches messages carrying voice/audio attachments.
	FilterVoice Filter = func(msg *Message) bool {
		return msg != nil && msg.HasVoice()
	}

	// FilterFile matches messages carrying document/file attachments.
	FilterFile Filter = func(msg *Message) bool {
		return msg != nil && msg.HasFile()
	}

	// FilterLink matches messages containing HTTP/HTTPS URLs or link attachments.
	FilterLink Filter = func(msg *Message) bool {
		return msg != nil && len(msg.ExtractLinks()) > 0
	}
)

// CallbackContext carries verified owner update context and direct reply/action helpers
// into Router command and message handlers.
type CallbackContext struct {
	BotID          string
	BoundAccountID string
	FromID         string
	ChatID         string
	Locale         string
	RawText        string
	Command        string
	Args           []string
	RawArgs        string
	Update         Update
	manager        *BotManager
}

// ReplyText sends a plain-text reply through BotManager with quota tracking and UTF-16 chunking.
func (c *CallbackContext) ReplyText(ctx context.Context, text string) error {
	return c.replyMessage(ctx, text, "")
}

// ReplyMarkdown sends a Markdown-formatted reply through BotManager with quota tracking and UTF-16 chunking.
func (c *CallbackContext) ReplyMarkdown(ctx context.Context, text string) error {
	return c.replyMessage(ctx, text, "markdown")
}

func (c *CallbackContext) replyMessage(ctx context.Context, text, parseMode string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if err := c.requireOutbound(); err != nil {
		return err
	}
	return c.manager.SendBotMessage(ctx, c.BotID, SendMessageRequest{
		ChatID:    c.ChatID,
		Text:      text,
		ParseMode: parseMode,
	})
}

// ReplyPhoto sends a photo reply through BotManager with rate/quota tracking.
func (c *CallbackContext) ReplyPhoto(ctx context.Context, photoURL, caption string) error {
	if err := c.requireOutbound(); err != nil {
		return err
	}
	return c.manager.SendPhoto(ctx, c.BotID, SendPhotoRequest{
		ChatID:  c.ChatID,
		Photo:   photoURL,
		Caption: caption,
	})
}

// ReplySticker sends a sticker reply through BotManager with rate/quota tracking.
func (c *CallbackContext) ReplySticker(ctx context.Context, stickerID string) error {
	if err := c.requireOutbound(); err != nil {
		return err
	}
	return c.manager.SendSticker(ctx, c.BotID, SendStickerRequest{
		ChatID:  c.ChatID,
		Sticker: stickerID,
	})
}

// ReplyVoice sends a voice (.aac) reply through BotManager with rate/quota tracking.
func (c *CallbackContext) ReplyVoice(ctx context.Context, voiceURL string) error {
	if err := c.requireOutbound(); err != nil {
		return err
	}
	return c.manager.SendVoice(ctx, c.BotID, SendVoiceRequest{
		ChatID:   c.ChatID,
		VoiceURL: voiceURL,
	})
}

// ReplyFile sends a file reply through BotManager with rate/quota tracking.
func (c *CallbackContext) ReplyFile(ctx context.Context, fileURL string) error {
	if err := c.requireOutbound(); err != nil {
		return err
	}
	return c.manager.SendFile(ctx, c.BotID, SendFileRequest{
		ChatID:  c.ChatID,
		FileURL: fileURL,
	})
}

// SendTyping emits a "typing" chat action indicator to the active chat.
func (c *CallbackContext) SendTyping(ctx context.Context) error {
	if err := c.requireOutbound(); err != nil {
		return err
	}
	return c.manager.SendChatAction(ctx, c.BotID, c.ChatID, "typing")
}

// SendUploadPhoto emits an "upload_photo" chat action indicator to the active chat.
func (c *CallbackContext) SendUploadPhoto(ctx context.Context) error {
	if err := c.requireOutbound(); err != nil {
		return err
	}
	return c.manager.SendChatAction(ctx, c.BotID, c.ChatID, "upload_photo")
}

func (c *CallbackContext) requireOutbound() error {
	if c == nil || c.manager == nil {
		return errors.New("zalobot callback context has no manager")
	}
	if strings.TrimSpace(c.BotID) == "" || strings.TrimSpace(c.ChatID) == "" {
		return errors.New("zalobot callback context missing bot_id or chat_id")
	}
	return nil
}

// CommandSpec defines a declarative slash command registered on Router.
type CommandSpec struct {
	Name      string
	Aliases   []string
	Usage     string
	Summary   string
	SummaryVI string
	MinArgs   int
	Handler   func(ctx context.Context, c *CallbackContext) error
}

type messageRoute struct {
	filter  Filter
	handler func(ctx context.Context, c *CallbackContext) error
}

// Router dispatches authorized owner Bot updates across declarative CommandSpecs
// and ordered composable Filter message handlers (first-match-wins).
type Router struct {
	commandSpecs    []CommandSpec
	commands        map[string]CommandSpec
	messageHandlers []messageRoute
}

// NewRouter constructs an empty declarative Bot Router.
func NewRouter() *Router {
	return &Router{
		commands: make(map[string]CommandSpec),
	}
}

// RegisterCommand registers a slash command (and optional aliases) on the Router.
func (r *Router) RegisterCommand(spec CommandSpec) {
	if r == nil || spec.Handler == nil {
		return
	}
	primary := normalizeCommandName(spec.Name)
	if primary == "" {
		return
	}
	spec.Name = primary

	cleanAliases := make([]string, 0, len(spec.Aliases))
	for _, a := range spec.Aliases {
		norm := normalizeCommandName(a)
		if norm != "" && norm != primary && !slices.Contains(cleanAliases, norm) {
			cleanAliases = append(cleanAliases, norm)
		}
	}
	spec.Aliases = cleanAliases

	replaced := false
	for i := range r.commandSpecs {
		if r.commandSpecs[i].Name == primary {
			r.commandSpecs[i] = spec
			replaced = true
			break
		}
	}
	if !replaced {
		r.commandSpecs = append(r.commandSpecs, spec)
	}

	r.commands[primary] = spec
	for _, a := range spec.Aliases {
		r.commands[a] = spec
	}
}

// RegisterMessage appends a filter-guarded message handler evaluated in registration order.
func (r *Router) RegisterMessage(filter Filter, fn func(ctx context.Context, c *CallbackContext) error) {
	if r == nil || fn == nil {
		return
	}
	r.messageHandlers = append(r.messageHandlers, messageRoute{
		filter:  filter,
		handler: fn,
	})
}

// HelpText auto-generates English help documentation from registered CommandSpecs.
func (r *Router) HelpText(topic string) string {
	return r.HelpTextForLocale(topic, locale.EN)
}

// HelpTextForLocale auto-generates localized help documentation ("en" or "vi") from registered CommandSpecs.
func (r *Router) HelpTextForLocale(topic, loc string) string {
	if r == nil {
		return ""
	}
	loc = locale.Normalize(loc)
	pickSummary := func(spec CommandSpec) string {
		if locale.IsVI(loc) && strings.TrimSpace(spec.SummaryVI) != "" {
			return spec.SummaryVI
		}
		return spec.Summary
	}

	if trimmed := strings.TrimSpace(topic); trimmed != "" {
		cmd := normalizeCommandName(trimmed)
		if spec, ok := r.commands[cmd]; ok {
			usage := spec.Usage
			if usage == "" {
				usage = spec.Name
			}
			var b strings.Builder
			fmt.Fprintf(&b, "*%s*\n", usage)
			if len(spec.Aliases) > 0 {
				if locale.IsVI(loc) {
					fmt.Fprintf(&b, "Lệnh tắt: %s\n", strings.Join(spec.Aliases, ", "))
				} else {
					fmt.Fprintf(&b, "Aliases: %s\n", strings.Join(spec.Aliases, ", "))
				}
			}
			if summary := strings.TrimSpace(pickSummary(spec)); summary != "" {
				b.WriteString(summary)
			}
			return strings.TrimSpace(b.String())
		}
		return locale.UnknownCommandWithHelp(loc, cmd, r.HelpTextForLocale("", loc))
	}

	if len(r.commandSpecs) == 0 {
		if locale.IsVI(loc) {
			return locale.HelpHeading(loc) + "\nChưa có lệnh nào được đăng ký."
		}
		return locale.HelpHeading(loc) + "\nNo commands registered."
	}

	var b strings.Builder
	b.WriteString(locale.HelpHeading(loc) + "\n")
	for _, spec := range r.commandSpecs {
		usage := spec.Usage
		if usage == "" {
			usage = spec.Name
		}
		aliasNote := ""
		if len(spec.Aliases) > 0 {
			aliasNote = fmt.Sprintf(" (%s)", strings.Join(spec.Aliases, ", "))
		}
		if summary := strings.TrimSpace(pickSummary(spec)); summary != "" {
			fmt.Fprintf(&b, "• `%s`%s — %s\n", usage, aliasNote, summary)
		} else {
			fmt.Fprintf(&b, "• `%s`%s\n", usage, aliasNote)
		}
	}
	return strings.TrimSpace(b.String())
}

// Dispatch executes the first matching command or message handler for c.
func (r *Router) Dispatch(ctx context.Context, c *CallbackContext) error {
	if r == nil || c == nil {
		return nil
	}
	loc := locale.Normalize(c.Locale)
	if c.Command != "" {
		cmd := normalizeCommandName(c.Command)
		c.Command = cmd
		if spec, ok := r.commands[cmd]; ok {
			if spec.MinArgs > 0 && len(c.Args) < spec.MinArgs {
				usage := spec.Usage
				if usage == "" {
					usage = spec.Name
				}
				return c.ReplyMarkdown(ctx, locale.UsageReply(loc, usage))
			}
			return spec.Handler(ctx, c)
		}
		if cmd == "/help" || cmd == "/start" {
			topic := ""
			if len(c.Args) > 0 {
				topic = c.Args[0]
			}
			return c.ReplyMarkdown(ctx, r.HelpTextForLocale(topic, loc))
		}
	}

	msg := c.Update.Message
	for _, route := range r.messageHandlers {
		if route.filter == nil || route.filter(msg) {
			return route.handler(ctx, c)
		}
	}

	if c.Command != "" {
		return c.ReplyMarkdown(ctx, locale.UnknownCommandReply(loc, c.Command))
	}
	return nil
}

func normalizeCommandName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if at := strings.IndexByte(s, '@'); at != -1 {
		s = s[:at]
	}
	if s == "" || s == "/" {
		return ""
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return s
}
