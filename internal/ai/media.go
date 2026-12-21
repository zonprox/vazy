package ai

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"vazy/internal/netguard"
	"vazy/internal/zalo"
)

const (
	maxImageBytes    = 10 << 20 // 10 MiB
	maxAudioBytes    = 16 << 20 // 16 MiB
	maxTextFileBytes = 64 << 10 // 64 KiB cap matching in-memory text extraction limit

	channelVoiceTranscript = "voice_transcript"
	channelDocumentExtract = "document_extract"
)

var (
	untrustedTagPattern   = regexp.MustCompile(`(?i)</?untrusted_input`)
	defaultZaloMediaHosts = []string{
		"*.zadn.vn",
		"*.zdn.vn",
		"*.zaloapp.com",
		"*.zalo.me",
	}
)

// WrapUntrustedInput encloses untrusted external content (chat messages, OCR, transcripts,
// document extracts) inside strict <untrusted_input> delimiter tags, neutralizing any
// embedded tag-breakout attempts (case-insensitively).
func WrapUntrustedInput(channel, sender, content string) string {
	safeChannel := sanitizeAttr(channel)
	safeSender := sanitizeAttr(sender)
	escaped := untrustedTagPattern.ReplaceAllStringFunc(content, func(m string) string {
		return "&lt;" + m[1:]
	})
	return fmt.Sprintf("<untrusted_input channel=%q sender=%q>\n%s\n</untrusted_input>", safeChannel, safeSender, strings.TrimSpace(escaped))
}

// MediaProcessor fetches untrusted Zalo attachments via netguard.Fetcher (SSRF-hardened),
// transcribes voice attachments when a transcription-capable provider is active,
// and emits isolated text blocks.
type MediaProcessor struct {
	fetcher      *netguard.Fetcher
	allowedHosts []string
}

// NewMediaProcessor constructs a MediaProcessor backed by netguard.Fetcher.
func NewMediaProcessor(fetcher *netguard.Fetcher, allowedHosts []string) *MediaProcessor {
	if fetcher == nil {
		fetcher = netguard.NewFetcher()
	}
	if len(allowedHosts) == 0 {
		allowedHosts = defaultZaloMediaHosts
	}
	return &MediaProcessor{
		fetcher:      fetcher,
		allowedHosts: allowedHosts,
	}
}

// ExtractBatchMedia processes all attachments across a coalesced batch, returning combined
// media extracts (transcriptions, file metadata) and an untrusted-input wrapped payload.
func (m *MediaProcessor) ExtractBatchMedia(ctx context.Context, batch CoalescedBatch, transcriber Provider) (mediaExtract string, wrappedPromptInput string) {
	var extracts []string
	var sections []string

	for _, ev := range batch.Events {
		sender := ev.SenderName
		if strings.TrimSpace(sender) == "" {
			sender = ev.SenderUID
		}
		if strings.TrimSpace(ev.Text) != "" {
			sections = append(sections, WrapUntrustedInput("zalo_text", sender, ev.Text))
		}
		for _, att := range ev.Attachments {
			ext, channel := m.processAttachment(ctx, att, transcriber)
			if ext != "" {
				extracts = append(extracts, ext)
				sections = append(sections, WrapUntrustedInput(channel, sender, ext))
			}
		}
	}

	return strings.Join(extracts, "\n"), strings.Join(sections, "\n\n")
}

func (m *MediaProcessor) processAttachment(ctx context.Context, att zalo.AttachmentMeta, transcriber Provider) (string, string) {
	attType := strings.ToLower(strings.TrimSpace(att.Type))
	rawURL := strings.TrimSpace(att.URL)
	if rawURL == "" {
		if att.FileName != "" {
			return fmt.Sprintf("[Attachment %s: %s]", attType, att.FileName), "attachment_meta"
		}
		return "", ""
	}

	switch {
	case strings.Contains(attType, "voice") || strings.Contains(attType, "audio") || strings.HasPrefix(strings.ToLower(att.MIME), "audio/"):
		data, detectedMIME, err := m.fetcher.Fetch(ctx, rawURL, netguard.FetchOptions{
			AllowedHosts: m.allowedHosts,
			MaxBytes:     maxAudioBytes,
			AllowedMIMEs: []string{"audio/*", "application/ogg", "video/mp4"},
			Timeout:      20 * time.Second,
		})
		if err != nil {
			return fmt.Sprintf("[Voice attachment unavailable: %v]", err), channelVoiceTranscript
		}
		if transcriber != nil {
			if txt, err := transcriber.Transcribe(ctx, data, detectedMIME); err == nil && strings.TrimSpace(txt) != "" {
				return txt, channelVoiceTranscript
			}
		}
		return fmt.Sprintf("[Voice audio received: %s, %d bytes]", detectedMIME, len(data)), channelVoiceTranscript

	case strings.Contains(attType, "image") || strings.Contains(attType, "photo") || strings.HasPrefix(strings.ToLower(att.MIME), "image/"):
		data, detectedMIME, err := m.fetcher.Fetch(ctx, rawURL, netguard.FetchOptions{
			AllowedHosts: m.allowedHosts,
			MaxBytes:     maxImageBytes,
			AllowedMIMEs: []string{"image/*"},
			Timeout:      15 * time.Second,
		})
		if err != nil {
			return fmt.Sprintf("[Image attachment unavailable: %v]", err), "image_meta"
		}
		return fmt.Sprintf("[Image received: %s, %d bytes]", detectedMIME, len(data)), "image_meta"

	default:
		data, detectedMIME, err := m.fetcher.Fetch(ctx, rawURL, netguard.FetchOptions{
			AllowedHosts: m.allowedHosts,
			MaxBytes:     maxTextFileBytes,
			AllowedMIMEs: []string{"text/*", "application/json"},
			Timeout:      15 * time.Second,
		})
		if err != nil {
			if att.FileName != "" {
				return fmt.Sprintf("[File received: %s (%s)]", att.FileName, attType), channelDocumentExtract
			}
			return fmt.Sprintf("[File attachment unavailable: %v]", err), channelDocumentExtract
		}
		if (strings.HasPrefix(detectedMIME, "text/") || detectedMIME == "application/json") && len(data) <= maxTextFileBytes {
			return string(data), channelDocumentExtract
		}
		return fmt.Sprintf("[File received: %s (%s, %d bytes)]", att.FileName, detectedMIME, len(data)), channelDocumentExtract
	}
}

func sanitizeAttr(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '<' || r == '>' || r == '"' {
			continue
		}
		b.WriteRune(r)
	}
	res := strings.TrimSpace(b.String())
	if res == "" {
		return "unknown"
	}
	return res
}
