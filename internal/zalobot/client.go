package zalobot

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// DefaultBaseURL is the Official Zalo Bot Platform API origin.
	DefaultBaseURL = "https://bot-api.zaloplatforms.com"
	// MaxMessageUTF16Len is Zalo Bot Platform's per-message UTF-16 length limit.
	MaxMessageUTF16Len = 2000

	// MaxPhotoUploadBytes is the Official Zalo Bot Platform photo upload limit (15 MiB).
	MaxPhotoUploadBytes = 15 << 20
	// MaxVoiceUploadBytes is the Official Zalo Bot Platform voice upload limit (16 MiB).
	MaxVoiceUploadBytes = 16 << 20
	// MaxFileUploadBytes is the Official Zalo Bot Platform file upload limit (25 MiB).
	MaxFileUploadBytes = 25 << 20

	maxBotRespBytes = 4 << 20 // 4 MiB
)

var botTokenPathPattern = regexp.MustCompile(`/bot[0-9A-Za-z:_-]+/`)

// RedactToken replaces any bot token or /bot<token>/ URL segment in s with [REDACTED].
func RedactToken(s, token string) string {
	out := botTokenPathPattern.ReplaceAllString(s, "/bot[REDACTED]/")
	if token != "" {
		out = strings.ReplaceAll(out, token, "[REDACTED]")
		if escaped := url.PathEscape(token); escaped != token {
			out = strings.ReplaceAll(out, escaped, "[REDACTED]")
		}
	}
	return out
}

func sanitizeBotDescription(raw, token string) string {
	clean := strings.TrimSpace(RedactToken(raw, token))
	const maxDescBytes = 512
	if len(clean) > maxDescBytes {
		cut := maxDescBytes
		for cut > 0 && !utf8.RuneStart(clean[cut]) {
			cut--
		}
		clean = clean[:cut] + "..."
	}
	return clean
}

func sanitizeBotError(err error, token string) error {
	if err == nil {
		return nil
	}
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		cleanErr := urlErr.Err
		if cleanErr != nil && ((token != "" && strings.Contains(cleanErr.Error(), token)) || botTokenPathPattern.MatchString(cleanErr.Error())) {
			cleanErr = errors.New(RedactToken(cleanErr.Error(), token))
		}
		return &url.Error{
			Op:  urlErr.Op,
			URL: RedactToken(urlErr.URL, token),
			Err: cleanErr,
		}
	}
	msg := err.Error()
	redacted := RedactToken(msg, token)
	if redacted == msg {
		return err
	}
	return errors.New(redacted)
}

var (
	// ErrIdleTimeout indicates HTTP/API 408 on long-polling getUpdates (normal idle cycle).
	ErrIdleTimeout = errors.New("zalobot getUpdates idle timeout (408)")
	// ErrUpgradeRequired indicates HTTP/API 426.
	ErrUpgradeRequired = errors.New("zalobot client upgrade required (426)")
	// ErrQuotaExceeded indicates HTTP/API 429 rate/quota limit reached.
	ErrQuotaExceeded = errors.New("zalobot monthly or rate quota exceeded (429)")
	// ErrTransient indicates HTTP/API 403/503 or transient transport error.
	ErrTransient = errors.New("zalobot transient service error (503)")
)

// APIError represents an error returned by the Official Zalo Bot Platform API.
type APIError struct {
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
	HTTPStatus  int    `json:"-"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("zalobot api error %d (http %d): %s", e.ErrorCode, e.HTTPStatus, e.Description)
}

// Client is a typed 12-endpoint HTTP client for the Official Zalo Bot Platform.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient constructs an Official Zalo Bot Platform Client.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 45 * time.Second}
	}
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: httpClient,
	}
}

// GetMe calls /bot<token>/getMe.
func (c *Client) GetMe(ctx context.Context, token string) (BotInfo, error) {
	var out BotInfo
	if err := c.call(ctx, token, "getMe", struct{}{}, &out); err != nil {
		return BotInfo{}, err
	}
	return out, nil
}

// GetUpdates calls /bot<token>/getUpdates for long polling.
func (c *Client) GetUpdates(ctx context.Context, token string, req GetUpdatesRequest) ([]Update, error) {
	if req.Timeout <= 0 {
		req.Timeout = 30
	}
	raw, err := c.callRaw(ctx, token, "getUpdates", req)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if trimmed[0] == '[' {
		var list []Update
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, fmt.Errorf("decode getUpdates list: %w", err)
		}
		return list, nil
	}
	var single Update
	if err := json.Unmarshal(trimmed, &single); err != nil {
		return nil, fmt.Errorf("decode getUpdates item: %w", err)
	}
	if single.EventName == "" && single.Message == nil {
		return nil, nil
	}
	return []Update{single}, nil
}

// SetWebhook calls /bot<token>/setWebhook.
func (c *Client) SetWebhook(ctx context.Context, token, webhookURL, secretToken string) error {
	payload := map[string]any{
		"url":          webhookURL,
		"secret_token": secretToken,
	}
	return c.call(ctx, token, "setWebhook", payload, nil)
}

// TestWebhook calls /bot<token>/testWebhook.
func (c *Client) TestWebhook(ctx context.Context, token string) (WebhookTestResult, error) {
	raw, err := c.callRaw(ctx, token, "testWebhook", struct{}{})
	if err != nil {
		return WebhookTestResult{
			OK:         false,
			StatusCode: http.StatusBadGateway,
			Diagnostic: err.Error(),
		}, err
	}
	var out WebhookTestResult
	if len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if uErr := json.Unmarshal(raw, &out); uErr == nil {
			if out.StatusCode == 0 {
				out.StatusCode = http.StatusOK
				out.OK = true
			}
			return out, nil
		}
	}
	return WebhookTestResult{OK: true, StatusCode: http.StatusOK, Diagnostic: "ok"}, nil
}

// GetWebhookInfo calls /bot<token>/getWebhookInfo.
func (c *Client) GetWebhookInfo(ctx context.Context, token string) (WebhookInfo, error) {
	var out WebhookInfo
	if err := c.call(ctx, token, "getWebhookInfo", struct{}{}, &out); err != nil {
		return WebhookInfo{}, err
	}
	return out, nil
}

// DeleteWebhook calls /bot<token>/deleteWebhook.
func (c *Client) DeleteWebhook(ctx context.Context, token string) error {
	return c.call(ctx, token, "deleteWebhook", struct{}{}, nil)
}

// SendMessage calls /bot<token>/sendMessage, automatically splitting text into
// chunks <= 2000 UTF-16 code units at paragraph/line/sentence/word boundaries.
func (c *Client) SendMessage(ctx context.Context, token string, req SendMessageRequest) ([]Message, error) {
	if strings.TrimSpace(req.ChatID) == "" {
		return nil, errors.New("chat_id must not be empty")
	}
	chunks := ChunkTextUTF16(req.Text, MaxMessageUTF16Len)
	if len(chunks) == 0 {
		return nil, errors.New("message text must not be empty")
	}

	sent := make([]Message, 0, len(chunks))
	parseMode := strings.TrimSpace(req.ParseMode)
	hasParseMode := parseMode != ""
	replyToMsgID := strings.TrimSpace(req.ReplyToMessageID)
	for i, chunk := range chunks {
		payload := SendMessageRequest{
			ChatID:    req.ChatID,
			Text:      chunk,
			ParseMode: parseMode,
		}
		if i == 0 && replyToMsgID != "" {
			payload.ReplyToMessageID = replyToMsgID
		}
		if !hasParseMode && i == 0 && len(req.TextStyles) > 0 && len(chunks) == 1 {
			payload.TextStyles = req.TextStyles
		}
		var msg Message
		if err := c.call(ctx, token, "sendMessage", payload, &msg); err != nil {
			return sent, err
		}
		sent = append(sent, msg)
	}
	return sent, nil
}

// SendPhoto calls /bot<token>/sendPhoto.
func (c *Client) SendPhoto(ctx context.Context, token string, req SendPhotoRequest) (Message, error) {
	var out Message
	if err := c.call(ctx, token, "sendPhoto", req, &out); err != nil {
		return Message{}, err
	}
	return out, nil
}

// SendPhotoBytes uploads photo bytes via multipart/form-data to /bot<token>/sendPhoto (max 15 MiB).
func (c *Client) SendPhotoBytes(ctx context.Context, token, chatID, fileName string, data []byte, caption, replyToMsgID string) (*Message, error) {
	return c.sendMultipart(ctx, token, "sendPhoto", "photo", "photo.jpg", MaxPhotoUploadBytes, chatID, fileName, data, caption, replyToMsgID)
}

// SendSticker calls /bot<token>/sendSticker.
func (c *Client) SendSticker(ctx context.Context, token string, req SendStickerRequest) (Message, error) {
	var out Message
	if err := c.call(ctx, token, "sendSticker", req, &out); err != nil {
		return Message{}, err
	}
	return out, nil
}

// SendVoice calls /bot<token>/sendVoice (.aac audio URL).
func (c *Client) SendVoice(ctx context.Context, token string, req SendVoiceRequest) (Message, error) {
	var out Message
	if err := c.call(ctx, token, "sendVoice", req, &out); err != nil {
		return Message{}, err
	}
	return out, nil
}

// SendVoiceBytes uploads voice bytes via multipart/form-data to /bot<token>/sendVoice (max 16 MiB).
func (c *Client) SendVoiceBytes(ctx context.Context, token, chatID, fileName string, data []byte, replyToMsgID string) (*Message, error) {
	return c.sendMultipart(ctx, token, "sendVoice", "voice", "voice.aac", MaxVoiceUploadBytes, chatID, fileName, data, "", replyToMsgID)
}

// SendFile calls /bot<token>/sendFile.
func (c *Client) SendFile(ctx context.Context, token string, req SendFileRequest) (Message, error) {
	var out Message
	if err := c.call(ctx, token, "sendFile", req, &out); err != nil {
		return Message{}, err
	}
	return out, nil
}

// SendFileBytes uploads file bytes via multipart/form-data to /bot<token>/sendFile (max 25 MiB).
func (c *Client) SendFileBytes(ctx context.Context, token, chatID, fileName string, data []byte, caption, replyToMsgID string) (*Message, error) {
	return c.sendMultipart(ctx, token, "sendFile", "file", "file.bin", MaxFileUploadBytes, chatID, fileName, data, caption, replyToMsgID)
}

func (c *Client) sendMultipart(
	ctx context.Context,
	token, method, fieldName, defaultFileName string,
	maxBytes int,
	chatID, fileName string,
	data []byte,
	caption, replyToMsgID string,
) (*Message, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("bot token must not be empty")
	}
	if strings.TrimSpace(chatID) == "" {
		return nil, errors.New("chat_id must not be empty")
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%s payload must not be empty", fieldName)
	}
	if len(data) > maxBytes {
		return nil, fmt.Errorf("%s payload size %d exceeds %d byte limit", fieldName, len(data), maxBytes)
	}

	safeName := sanitizeMultipartFileName(fileName, defaultFileName)
	var body bytes.Buffer
	body.Grow(len(data) + 512)
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("chat_id", strings.TrimSpace(chatID)); err != nil {
		return nil, fmt.Errorf("write chat_id field: %w", err)
	}
	if strings.TrimSpace(caption) != "" {
		if err := writer.WriteField("caption", caption); err != nil {
			return nil, fmt.Errorf("write caption field: %w", err)
		}
	}
	if strings.TrimSpace(replyToMsgID) != "" {
		if err := writer.WriteField("reply_to_message_id", strings.TrimSpace(replyToMsgID)); err != nil {
			return nil, fmt.Errorf("write reply_to_message_id field: %w", err)
		}
	}
	part, err := writer.CreateFormFile(fieldName, safeName)
	if err != nil {
		return nil, fmt.Errorf("create %s form file: %w", fieldName, err)
	}
	if _, err := part.Write(data); err != nil {
		return nil, fmt.Errorf("write %s form bytes: %w", fieldName, err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("finalize %s multipart body: %w", method, err)
	}

	raw, err := c.doRaw(ctx, token, method, writer.FormDataContentType(), body.Bytes())
	if err != nil {
		return nil, err
	}
	var out Message
	if len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("decode %s response: %w", method, err)
		}
	}
	return &out, nil
}

func sanitizeMultipartFileName(raw, fallback string) string {
	clean := strings.TrimSpace(raw)
	clean = strings.ReplaceAll(clean, "\\", "/")
	clean = path.Base(clean)
	clean = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' || r == ';' {
			return -1
		}
		return r
	}, clean)
	clean = strings.TrimSpace(clean)
	if clean == "" || clean == "." || clean == ".." || clean == "/" {
		return fallback
	}
	return clean
}

// SendChatAction calls /bot<token>/sendChatAction ("typing" | "upload_photo").
func (c *Client) SendChatAction(ctx context.Context, token, chatID, action string) error {
	if strings.TrimSpace(chatID) == "" || strings.TrimSpace(action) == "" {
		return errors.New("chat_id and action must not be empty")
	}
	return c.call(ctx, token, "sendChatAction", map[string]any{
		"chat_id": chatID,
		"action":  action,
	}, nil)
}

func (c *Client) call(ctx context.Context, token, method string, body any, dst any) error {
	raw, err := c.callRaw(ctx, token, method, body)
	if err != nil {
		return err
	}
	if dst == nil || len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func (c *Client) callRaw(ctx context.Context, token, method string, body any) (jsontext.Value, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("bot token must not be empty")
	}
	reqBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal %s request: %w", method, err)
	}
	return c.doRaw(ctx, token, method, "application/json", reqBytes)
}

func (c *Client) doRaw(ctx context.Context, token, method, contentType string, reqBytes []byte) (jsontext.Value, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("bot token must not be empty")
	}

	endpoint := fmt.Sprintf("%s/bot%s/%s", c.baseURL, token, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBytes))
	if err != nil {
		return nil, fmt.Errorf("build %s request: %w", method, sanitizeBotError(err, token))
	}
	req.Header.Set("Content-Type", contentType)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTransient, sanitizeBotError(err, token))
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxBotRespBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read %s response: %w", ErrTransient, method, sanitizeBotError(err, token))
	}

	if resp.StatusCode == http.StatusRequestTimeout {
		return nil, ErrIdleTimeout
	}
	if resp.StatusCode == http.StatusUpgradeRequired {
		return nil, ErrUpgradeRequired
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, ErrQuotaExceeded
	}
	if resp.StatusCode == http.StatusServiceUnavailable {
		return nil, ErrTransient
	}

	var env struct {
		OK          bool           `json:"ok"`
		ErrorCode   int            `json:"error_code"`
		Description string         `json:"description"`
		Result      jsontext.Value `json:"result"`
	}
	if len(bytes.TrimSpace(respBytes)) > 0 {
		if uErr := json.Unmarshal(respBytes, &env); uErr == nil {
			if !env.OK {
				code := env.ErrorCode
				if code == 0 {
					code = resp.StatusCode
				}
				switch code {
				case http.StatusRequestTimeout:
					return nil, ErrIdleTimeout
				case http.StatusUpgradeRequired:
					return nil, ErrUpgradeRequired
				case http.StatusTooManyRequests:
					return nil, ErrQuotaExceeded
				case http.StatusServiceUnavailable:
					return nil, ErrTransient
				default:
					apiErr := &APIError{
						ErrorCode:   code,
						Description: sanitizeBotDescription(env.Description, token),
						HTTPStatus:  resp.StatusCode,
					}
					if code == http.StatusForbidden || resp.StatusCode == http.StatusForbidden {
						return nil, fmt.Errorf("%w: %w", ErrTransient, apiErr)
					}
					return nil, apiErr
				}
			}
			return env.Result, nil
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &APIError{
			ErrorCode:   resp.StatusCode,
			Description: sanitizeBotDescription(string(respBytes), token),
			HTTPStatus:  resp.StatusCode,
		}
		if resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("%w: %w", ErrTransient, apiErr)
		}
		return nil, apiErr
	}
	return jsontext.Value(respBytes), nil
}

// ChunkTextUTF16 splits text into chunks each having at most maxUnits UTF-16 code units,
// preferring paragraph, line, sentence, and whitespace boundaries without breaking surrogate pairs.
func ChunkTextUTF16(text string, maxUnits int) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || maxUnits <= 0 {
		return nil
	}
	if utf16Len(trimmed) <= maxUnits {
		return []string{trimmed}
	}

	var chunks []string
	rem := trimmed
	for len(rem) > 0 {
		rem = strings.TrimLeftFunc(rem, unicode.IsSpace)
		if rem == "" {
			break
		}
		if utf16Len(rem) <= maxUnits {
			chunks = append(chunks, rem)
			break
		}

		// Find byte index corresponding to at most maxUnits UTF-16 code units.
		cutByte := byteOffsetForUTF16Limit(rem, maxUnits)
		if cutByte == 0 {
			// Single rune > maxUnits (impossible when maxUnits >= 2)
			break
		}
		window := rem[:cutByte]

		splitIdx := findBestBoundary(window)
		if splitIdx <= 0 {
			splitIdx = cutByte
		}

		part := strings.TrimSpace(rem[:splitIdx])
		if part != "" {
			chunks = append(chunks, part)
		}
		rem = rem[splitIdx:]
	}
	return chunks
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func byteOffsetForUTF16Limit(s string, maxUnits int) int {
	units := 0
	lastByte := 0
	for i, r := range s {
		cost := len(utf16.Encode([]rune{r}))
		if units+cost > maxUnits {
			return i
		}
		units += cost
		lastByte = i + len(string(r))
	}
	return lastByte
}

func findBestBoundary(window string) int {
	if idx := strings.LastIndex(window, "\n\n"); idx > len(window)/3 {
		return idx + 2
	}
	if idx := strings.LastIndexByte(window, '\n'); idx > len(window)/3 {
		return idx + 1
	}
	for _, sep := range []string{". ", "! ", "? "} {
		if idx := strings.LastIndex(window, sep); idx > len(window)/3 {
			return idx + len(sep)
		}
	}
	if idx := strings.LastIndexByte(window, ' '); idx > len(window)/4 {
		return idx + 1
	}
	return len(window)
}
