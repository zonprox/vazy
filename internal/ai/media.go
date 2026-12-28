package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"vazy/internal/docpreview"
	"vazy/internal/mediacodec"
	"vazy/internal/netguard"
	"vazy/internal/zalo"
)

const (
	maxImageBytes          = 10 << 20 // 10 MiB
	maxAudioBytes          = 16 << 20 // 16 MiB
	maxTextFileBytes       = 64 << 10 // 64 KiB cap matching in-memory text extraction limit
	maxStickerCacheEntries = 512

	channelVoiceTranscript = "voice_transcript"
	channelImageVision     = "image_vision"
	channelZaloSticker     = "zalo_sticker"
	channelDocumentExtract = "document_extract"

	imageVisionPrompt = "Analyze this image sent in a Zalo conversation concisely. Describe the key visual content (scene, objects, screenshot, document, receipt, or error state) and transcribe all visible text, numbers, dates, amounts, or action items verbatim in their original language (Vietnamese or English). Keep it factual and concise (at most 5 short lines)."

	stickerVisionPrompt = "Describe this Zalo chat sticker concisely in 1-2 short sentences: identify the character or visual gesture, the emotion or intent (e.g., happy, laughing, grateful, apologetic, angry, agreeing, greeting, urging), and transcribe any text printed on the sticker verbatim in its original language (Vietnamese or English)."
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
// sticker/image visual descriptions, document extracts) inside strict <untrusted_input>
// delimiter tags, neutralizing any embedded tag-breakout attempts (case-insensitively).
func WrapUntrustedInput(channel, sender, content string) string {
	safeChannel := sanitizeAttr(channel)
	safeSender := sanitizeAttr(sender)
	escaped := untrustedTagPattern.ReplaceAllStringFunc(content, func(m string) string {
		return "&lt;" + m[1:]
	})
	return fmt.Sprintf("<untrusted_input channel=%q sender=%q>\n%s\n</untrusted_input>", safeChannel, safeSender, strings.TrimSpace(escaped))
}

// MediaProcessor fetches untrusted Zalo attachments via netguard.Fetcher (SSRF-hardened),
// transcribes voice attachments, analyzes images and Zalo stickers via VisionProvider,
// and emits isolated text blocks.
type MediaProcessor struct {
	fetcher      *netguard.Fetcher
	allowedHosts []string

	stickerCacheMu    sync.Mutex
	stickerCache      map[string]string
	stickerCacheOrder []string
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
		stickerCache: make(map[string]string),
	}
}

const (
	maxBatchAttachments    = 4
	maxBatchMediaTextBytes = 32 << 10 // 32 KiB combined media extract cap per coalesced batch
)

// ExtractBatchMedia processes bounded attachments across a coalesced batch, returning combined
// media extracts (transcriptions, vision descriptions, file extracts) and an untrusted-input wrapped payload.
func (m *MediaProcessor) ExtractBatchMedia(ctx context.Context, batch CoalescedBatch, provider Provider) (mediaExtract string, wrappedPromptInput string) {
	var extracts []string
	var sections []string
	processedAtts := 0
	totalMediaBytes := 0

	for _, ev := range batch.Events {
		sender := ev.SenderName
		if strings.TrimSpace(sender) == "" {
			sender = ev.SenderUID
		}
		if strings.TrimSpace(ev.Text) != "" {
			sections = append(sections, WrapUntrustedInput("zalo_text", sender, ev.Text))
		}
		for _, att := range ev.Attachments {
			if processedAtts >= maxBatchAttachments || totalMediaBytes >= maxBatchMediaTextBytes {
				break
			}
			processedAtts++
			ext, channel := m.processAttachment(ctx, att, provider)
			if ext != "" {
				if remaining := maxBatchMediaTextBytes - totalMediaBytes; len(ext) > remaining {
					ext = truncateUTF8Bytes(ext, remaining)
				}
				if ext != "" {
					totalMediaBytes += len(ext)
					extracts = append(extracts, ext)
					sections = append(sections, WrapUntrustedInput(channel, sender, ext))
				}
			}
		}
	}

	return strings.Join(extracts, "\n"), strings.Join(sections, "\n\n")
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func safeExtractPlainText(fileName, mimeType string, data []byte, maxRunes int) (out string, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			out = ""
			ok = false
		}
	}()
	return docpreview.ExtractPlainText(fileName, mimeType, data, maxRunes)
}

func (m *MediaProcessor) processAttachment(ctx context.Context, att zalo.AttachmentMeta, provider Provider) (string, string) {
	attType := strings.ToLower(strings.TrimSpace(att.Type))
	rawURL := strings.TrimSpace(att.URL)
	isSticker := strings.Contains(attType, "sticker") || att.StickerID > 0 || mediacodec.IsZaloStickerAssetURL(rawURL)

	if isSticker {
		return m.processStickerAttachment(ctx, att, provider)
	}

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
		if provider != nil {
			if txt, err := provider.Transcribe(ctx, data, detectedMIME); err == nil && strings.TrimSpace(txt) != "" {
				return txt, channelVoiceTranscript
			}
		}
		return fmt.Sprintf("[Voice audio received: %s, %d bytes]", detectedMIME, len(data)), channelVoiceTranscript

	case strings.Contains(attType, "image") || strings.Contains(attType, "photo") || strings.Contains(attType, "gif") || strings.HasPrefix(strings.ToLower(att.MIME), "image/"):
		return m.processImageAttachment(ctx, att, provider)

	default:
		if docpreview.IsSupported(att.FileName, att.MIME) {
			data, detectedMIME, err := m.fetcher.Fetch(ctx, rawURL, netguard.FetchOptions{
				AllowedHosts: m.allowedHosts,
				MaxBytes:     maxImageBytes,
				Timeout:      20 * time.Second,
			})
			if err == nil {
				docMIME := att.MIME
				if strings.TrimSpace(docMIME) == "" {
					docMIME = detectedMIME
				}
				if extracted, ok := safeExtractPlainText(att.FileName, docMIME, data, 12_000); ok {
					if att.FileName != "" {
						return fmt.Sprintf("[Document %s]\n%s", att.FileName, extracted), channelDocumentExtract
					}
					return extracted, channelDocumentExtract
				}
			}
		}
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

func (m *MediaProcessor) processImageAttachment(ctx context.Context, att zalo.AttachmentMeta, provider Provider) (string, string) {
	candidates := buildImageCandidateURLs(att)
	var data []byte
	var detectedMIME string
	var lastErr error

	for _, candidateURL := range candidates {
		fetched, mimeType, err := m.fetcher.Fetch(ctx, candidateURL, netguard.FetchOptions{
			AllowedHosts: m.allowedHosts,
			MaxBytes:     maxImageBytes,
			AllowedMIMEs: []string{mimeImageWildcard},
			Timeout:      15 * time.Second,
		})
		if err != nil {
			lastErr = err
			continue
		}
		normData, normMIME, normErr := normalizeVisionImageBytes(fetched, mimeType)
		if normErr != nil {
			lastErr = normErr
			continue
		}
		data = normData
		detectedMIME = normMIME
		lastErr = nil
		break
	}

	if len(data) == 0 {
		if att.FileName != "" {
			return fmt.Sprintf("[Image attachment %s unavailable: %v]", att.FileName, lastErr), channelImageVision
		}
		return fmt.Sprintf("[Image attachment unavailable: %v]", lastErr), channelImageVision
	}

	if vision, ok := provider.(VisionProvider); ok && vision != nil {
		if desc, err := vision.DescribeImage(ctx, data, detectedMIME, imageVisionPrompt); err == nil && strings.TrimSpace(desc) != "" {
			return fmt.Sprintf("[Image content: %s]", strings.TrimSpace(desc)), channelImageVision
		}
	}

	if att.FileName != "" {
		return fmt.Sprintf("[Image received: %s (%s, %d bytes)]", att.FileName, detectedMIME, len(data)), channelImageVision
	}
	return fmt.Sprintf("[Image received: %s, %d bytes]", detectedMIME, len(data)), channelImageVision
}

func (m *MediaProcessor) processStickerAttachment(ctx context.Context, att zalo.AttachmentMeta, provider Provider) (string, string) {
	metaHint := extractStickerTextMetadata(att)
	vision, hasVision := provider.(VisionProvider)

	// Fast cache hit by (category, sticker_id, provider_id) before fetching network bytes.
	if hasVision && vision != nil && att.StickerID > 0 {
		cacheKey := fmt.Sprintf("cat:%d:id:%d:%s", att.StickerCat, att.StickerID, provider.ID())
		if cached, ok := m.getCachedStickerDescription(cacheKey); ok {
			return formatStickerExtract(cached, metaHint), channelZaloSticker
		}
	}

	candidates := buildStickerCandidateURLs(att)
	var imgBytes []byte
	var imgMIME string
	var lastErr error

	for _, candidateURL := range candidates {
		fetched, detectedMIME, err := m.fetcher.Fetch(ctx, candidateURL, netguard.FetchOptions{
			AllowedHosts: m.allowedHosts,
			MaxBytes:     maxImageBytes,
			AllowedMIMEs: []string{mimeImageWildcard, "application/zip", "application/octet-stream"},
			Timeout:      15 * time.Second,
		})
		if err != nil {
			lastErr = err
			continue
		}
		normData, normMIME, normErr := normalizeVisionImageBytes(fetched, detectedMIME)
		if normErr != nil {
			lastErr = normErr
			continue
		}
		imgBytes = normData
		imgMIME = normMIME
		lastErr = nil
		break
	}

	if len(imgBytes) > 0 && hasVision && vision != nil {
		sum := sha256.Sum256(imgBytes)
		hashKey := "sha:" + hex.EncodeToString(sum[:12]) + ":" + provider.ID()
		if cached, ok := m.getCachedStickerDescription(hashKey); ok {
			return formatStickerExtract(cached, metaHint), channelZaloSticker
		}

		prompt := stickerVisionPrompt
		if metaHint != "" {
			prompt += "\n" + WrapUntrustedInput("sticker_meta", "", metaHint)
		}
		if desc, err := vision.DescribeImage(ctx, imgBytes, imgMIME, prompt); err == nil && strings.TrimSpace(desc) != "" {
			cleanDesc := strings.TrimSpace(desc)
			m.putCachedStickerDescription(hashKey, cleanDesc)
			if att.StickerID > 0 {
				idKey := fmt.Sprintf("cat:%d:id:%d:%s", att.StickerCat, att.StickerID, provider.ID())
				m.putCachedStickerDescription(idKey, cleanDesc)
			}
			return formatStickerExtract(cleanDesc, metaHint), channelZaloSticker
		}
	}

	if metaHint != "" {
		return fmt.Sprintf("[Zalo Sticker: %s]", metaHint), channelZaloSticker
	}
	if att.StickerID > 0 {
		return fmt.Sprintf("[Zalo Sticker #%d (category %d)]", att.StickerID, att.StickerCat), channelZaloSticker
	}
	if lastErr != nil {
		return fmt.Sprintf("[Zalo Sticker unavailable: %v]", lastErr), channelZaloSticker
	}
	return "[Zalo Sticker received]", channelZaloSticker
}

func (m *MediaProcessor) getCachedStickerDescription(key string) (string, bool) {
	m.stickerCacheMu.Lock()
	defer m.stickerCacheMu.Unlock()
	v, ok := m.stickerCache[key]
	return v, ok
}

func (m *MediaProcessor) putCachedStickerDescription(key, val string) {
	if key == "" || val == "" {
		return
	}
	m.stickerCacheMu.Lock()
	defer m.stickerCacheMu.Unlock()
	if m.stickerCache == nil {
		m.stickerCache = make(map[string]string)
	}
	if _, exists := m.stickerCache[key]; !exists {
		if len(m.stickerCacheOrder) >= maxStickerCacheEntries {
			evict := m.stickerCacheOrder[0]
			m.stickerCacheOrder = m.stickerCacheOrder[1:]
			delete(m.stickerCache, evict)
		}
		m.stickerCacheOrder = append(m.stickerCacheOrder, key)
	}
	m.stickerCache[key] = val
}

func buildImageCandidateURLs(att zalo.AttachmentMeta) []string {
	var out []string
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || slices.Contains(out, u) {
			return
		}
		out = append(out, u)
	}

	rawURL := strings.TrimSpace(att.URL)
	if compatURL, ok := mediacodec.ResolveZaloJXLCompatURL(rawURL, true); ok {
		add(compatURL)
	}
	add(rawURL)
	if thumb := strings.TrimSpace(att.ThumbURL); thumb != "" {
		if compatThumb, ok := mediacodec.ResolveZaloJXLCompatURL(thumb, true); ok {
			add(compatThumb)
		}
		add(thumb)
	}
	return out
}

func buildStickerCandidateURLs(att zalo.AttachmentMeta) []string {
	var out []string
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || slices.Contains(out, u) {
			return
		}
		out = append(out, u)
	}

	rawURL := strings.TrimSpace(att.URL)
	thumbURL := strings.TrimSpace(att.ThumbURL)

	// Prefer sibling sprite PNG over proprietary Zalo .webpc container for Vision model compatibility.
	if mediacodec.IsZaloStickerWebpcURL(rawURL) {
		if sibling, ok := mediacodec.ZaloSiblingSpriteURL(rawURL); ok {
			add(sibling)
		}
	}
	if mediacodec.IsZaloStickerWebpcURL(thumbURL) {
		if sibling, ok := mediacodec.ZaloSiblingSpriteURL(thumbURL); ok {
			add(sibling)
		}
	}
	add(rawURL)
	add(thumbURL)
	if sibling, ok := mediacodec.ZaloSiblingSpriteURL(rawURL); ok {
		add(sibling)
	}
	return out
}

func normalizeVisionImageBytes(data []byte, detectedMIME string) ([]byte, string, error) {
	if len(data) == 0 {
		return nil, "", errors.New("empty image payload")
	}
	lowMIME := strings.ToLower(strings.TrimSpace(detectedMIME))
	if idx := strings.IndexByte(lowMIME, ';'); idx >= 0 {
		lowMIME = strings.TrimSpace(lowMIME[:idx])
	}
	if lowMIME == "" || lowMIME == "application/octet-stream" {
		lowMIME = strings.ToLower(http.DetectContentType(data))
	}

	// Animated sticker ZIP archive -> extract static first frame PNG.
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) || lowMIME == "application/zip" {
		pngBytes, err := mediacodec.TranscodeZaloStickerZIPToAPNG(data, true)
		if err != nil {
			return nil, "", fmt.Errorf("decode sticker zip: %w", err)
		}
		return pngBytes, mimeImagePNG, nil
	}

	// Horizontal Zalo sprite sheet PNG -> crop single crisp frame PNG.
	if mediacodec.IsHorizontalSpritePNG(data) {
		pngBytes, err := mediacodec.TranscodeZaloSpriteToAPNG(data, 100, true)
		if err != nil {
			return nil, "", fmt.Errorf("extract sprite frame: %w", err)
		}
		return pngBytes, mimeImagePNG, nil
	}

	// Animated PNG -> extract static first frame PNG.
	if mediacodec.IsAnimatedPNG(data) {
		pngBytes, err := mediacodec.ExtractStaticPNGFromAPNG(data)
		if err == nil && len(pngBytes) > 0 {
			return pngBytes, mimeImagePNG, nil
		}
	}

	switch lowMIME {
	case mimeImagePNG, mimeImageJPEG, "image/jpg", mimeImageWEBP, mimeImageGIF:
		return data, normalizeVisionImageMIME(lowMIME), nil
	default:
		return nil, "", fmt.Errorf("unsupported vision image format: %s", lowMIME)
	}
}

func extractStickerTextMetadata(att zalo.AttachmentMeta) string {
	if len(att.Payload) == 0 {
		return ""
	}
	for _, key := range []string{keyText, keyTitle, keyDescription, keyName} {
		if raw, ok := att.Payload[key].(string); ok && strings.TrimSpace(raw) != "" {
			return strings.TrimSpace(raw)
		}
	}
	return ""
}

func formatStickerExtract(desc, metaHint string) string {
	cleanDesc := strings.TrimSpace(desc)
	if metaHint != "" && !strings.Contains(strings.ToLower(cleanDesc), strings.ToLower(metaHint)) {
		return fmt.Sprintf("[Zalo Sticker (%s): %s]", metaHint, cleanDesc)
	}
	return fmt.Sprintf("[Zalo Sticker: %s]", cleanDesc)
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
