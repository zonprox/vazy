// Package api implements clean-room Personal Zalo REST and WS-RPC endpoints
// using encrypted session payloads, per-account isolated HTTP clients, and Anti-Ban
// pacing/circuit-breaking.
package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // register GIF decoder for ReadImageDimensions
	_ "image/jpeg" // register JPEG decoder for ReadImageDimensions
	_ "image/png"  // register PNG decoder for ReadImageDimensions
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "golang.org/x/image/webp" // register WebP decoder for ReadImageDimensions

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
	"vazy/internal/zalo/ws"
)

const (
	defaultAPIBaseURL = "https://tt-chat2-wpa.chat.zalo.me"
	defaultWPABaseURL = "https://wpa.chat.zalo.me"
	maxAPIRespBytes   = 8 << 20 // 8 MiB

	DefaultMaxImageUploadBytes int64 = 10 << 20 // 10 MiB
	DefaultMinImageDim               = 16
	DefaultMaxImageDim               = 8192

	// All 23 zpw_service_map_v3 service keys.
	svcChat              = "chat"
	svcGroup             = "group"
	svcGroupBoard        = "group_board"
	svcGroupPoll         = "group_poll"
	svcGroupCloudMessage = "group_cloud_message"
	svcProfile           = "profile"
	svcFriend            = "friend"
	svcAlias             = "alias"
	svcLabel             = "label"
	svcFile              = "file"
	svcReaction          = "reaction"
	paramNRetry          = "nretry"
	paramZSource         = "zsource"
	paramOffset          = "offset"
	kindGIF              = "gif"
	svcConversation      = "conversation"
	svcSticker           = "sticker"
	svcQuickMessage      = "quick_message"
	svcAutoReply         = "auto_reply"
	svcCatalog           = "catalog"
	svcZimsg             = "zimsg"
	svcAext              = "aext"
	svcFriendBoard       = "friend_board"
	svcSyncAction        = "sync_action"
	svcGID               = "gid"
	svcBank              = "bank"
	svcBiz               = "biz"
	svcWPA               = "wpa"

	threadTypeUser  = "user"
	threadTypeGroup = "group"

	attachmentTypeImage = "image"
	attachmentTypeFile  = "file"

	paramToID           = "toid"
	paramToIDCamel      = "toId"
	paramToUID          = "toUid"
	paramGroupID        = "grid"
	paramClientID       = "clientId"
	paramTopicID        = "topicId"
	paramTitle          = "title"
	paramStartTime      = "startTime"
	paramType           = "type"
	paramPage           = "page"
	paramCount          = "count"
	paramAvatarSize     = "avatar_size"
	paramLanguage       = "language"
	paramLink           = "link"
	paramTTL            = "ttl"
	paramMsgID          = "msgId"
	paramCliMsgID       = "cliMsgId"
	paramIMEI           = "imei"
	paramMessage        = "message"
	paramMsgInfo        = "msgInfo"
	paramMsgType        = "msgType"
	paramData           = "data"
	paramGlobalMsgID    = "globalMsgId"
	paramSrc            = "src"
	paramWidth          = "width"
	paramHeight         = "height"
	paramTotalSize      = "totalSize"
	paramFileName       = "fileName"
	paramVersion        = "version"
	paramThreadID       = "threadId"
	paramConversationID = "conversationId"
	paramIsGroup        = "isGroup"
	paramStatus         = "status"
	paramContent        = "content"
	paramUID            = "uid"
	paramUIDs           = "uids"
	paramFID            = "fid"
	paramFriendID       = "friendId"
	paramMembers        = "members"
	paramName           = "name"
	paramKeyword        = "keyword"
	paramMedia          = "media"
	paramEmoji          = "emoji"
	paramRepeat         = "repeat"
	paramPollID         = "poll_id"
	paramCatalogID      = "catalog_id"
	paramDescription    = "description"
	paramLimit          = "limit"
	paramParams         = "params"
	paramMPage          = "mpage"

	mimeImageJPEG = "image/jpeg"
	mimeImagePNG  = "image/png"
	mimeImageWebP = "image/webp"
	extJPG        = ".jpg"
	extPNG        = ".png"
	extWebP       = ".webp"

	pathMessageForward = "/api/message/forward"
	pathGroupForward   = "/api/group/forward"
)

var (
	// ErrWSNotConnected is returned when a WS-RPC or async upload callback requires an active socket.
	ErrWSNotConnected = errors.New("zalo websocket transport not connected")
	// ErrUserNotFound indicates Zalo returned error_code 216 (user lookup miss).
	ErrUserNotFound = errors.New("zalo user not found")
	// ErrInvalidImage indicates an image upload failed size, magic-byte MIME, or pixel dimension validation.
	ErrInvalidImage = errors.New("invalid or unsupported image upload")
)

// HTTPStatusError represents a non-2xx HTTP response returned by a Zalo gateway.
type HTTPStatusError struct {
	StatusCode int
	Host       string
	Path       string
	ServiceKey string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("zalo HTTP %d on %s%s (svc=%s)", e.StatusCode, e.Host, e.Path, e.ServiceKey)
}

// IsHTTPNotFound reports whether err represents an upstream HTTP 404 Not Found from Zalo.
func IsHTTPNotFound(err error) bool {
	httpErr, ok := errors.AsType[*HTTPStatusError](err)
	return ok && httpErr.StatusCode == http.StatusNotFound
}

// WSTransport bridges api.Client RPC and async upload callbacks to ws.Listener.
type WSTransport interface {
	RequestWS(ctx context.Context, cmd uint16, subCmd uint8, data map[string]any) (jsontext.Value, error)
	AwaitUpload(ctx context.Context, clientFileID string) (ws.UploadResult, error)
}

type cacheEntry struct {
	value     any
	expiresAt time.Time
}

// Client executes authenticated, encrypted Personal Zalo REST and WS-RPC calls for one AccountRuntime.
type Client struct {
	httpClient  *http.Client
	limiter     *antiban.Limiter
	sessionMu   sync.RWMutex
	session     auth.PersistedSession
	fallbackURL string

	wsMu        sync.RWMutex
	wsTransport WSTransport

	cacheMu sync.Mutex
	cache   map[string]cacheEntry
}

// NewClient constructs an API Client bound to a single account's isolated HTTP client,
// Anti-Ban limiter, and bootstrapped session.
func NewClient(httpClient *http.Client, limiter *antiban.Limiter, session auth.PersistedSession) (*Client, error) {
	if httpClient == nil {
		return nil, errors.New("httpClient must not be nil")
	}
	if strings.TrimSpace(session.ZpwEnk) == "" {
		return nil, errors.New("session zpw_enk must not be empty")
	}
	if limiter == nil {
		limiter = antiban.NewLimiter(antiban.DefaultConfig())
	}
	return &Client{
		httpClient:  httpClient,
		limiter:     limiter,
		session:     session,
		fallbackURL: defaultAPIBaseURL,
		cache:       make(map[string]cacheEntry),
	}, nil
}

// SetFallbackBaseURL overrides the default service base URL (primarily for offline tests).
func (c *Client) SetFallbackBaseURL(baseURL string) {
	c.fallbackURL = strings.TrimRight(baseURL, "/")
}

// SetWSTransport attaches or clears the active WebSocket transport for RequestWS and AwaitUpload.
func (c *Client) SetWSTransport(t WSTransport) {
	c.wsMu.Lock()
	c.wsTransport = t
	c.wsMu.Unlock()
}

func (c *Client) getWSTransport() (WSTransport, error) {
	c.wsMu.RLock()
	t := c.wsTransport
	c.wsMu.RUnlock()
	if t == nil {
		return nil, ErrWSNotConnected
	}
	return t, nil
}

// Session returns a snapshot of the client's PersistedSession.
func (c *Client) Session() auth.PersistedSession {
	c.sessionMu.RLock()
	s := c.session
	c.sessionMu.RUnlock()
	return s
}

func (c *Client) sessionLang() string {
	c.sessionMu.RLock()
	lang := strings.TrimSpace(c.session.Language)
	c.sessionMu.RUnlock()
	if lang == "" {
		return "vi"
	}
	return lang
}

func (c *Client) setSessionLang(lang string) {
	c.sessionMu.Lock()
	c.session.Language = strings.TrimSpace(lang)
	c.sessionMu.Unlock()
}

// ServiceURL resolves a Zalo service key from zpw_service_map_v3, falling back to fallbackURL.
func (c *Client) ServiceURL(serviceKey, path string) string {
	base := c.fallbackURL
	if serviceKey == svcWPA && c.fallbackURL == defaultAPIBaseURL {
		base = defaultWPABaseURL
	}
	c.sessionMu.RLock()
	smap := c.session.ServiceMapV3
	c.sessionMu.RUnlock()
	if urls, ok := smap[serviceKey]; ok && len(urls) > 0 && urls[0] != "" {
		base = strings.TrimRight(urls[0], "/")
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path
}

// DoEncryptedPOST encrypts params with zpw_enk, posts x-www-form-urlencoded to serviceKey+path,
// enforces Anti-Ban pacing, and unwraps/decrypts the response envelope.
func (c *Client) DoEncryptedPOST(ctx context.Context, serviceKey, path string, params map[string]any) (jsontext.Value, error) {
	return c.doEncrypted(ctx, http.MethodPost, serviceKey, path, antiban.ClassRead, "", nil, params)
}

// DoClassEncryptedPOST executes an encrypted POST under an explicit Anti-Ban action class and thread scope.
func (c *Client) DoClassEncryptedPOST(ctx context.Context, serviceKey, path string, class antiban.ActionClass, threadID string, params map[string]any) (jsontext.Value, error) {
	return c.doEncrypted(ctx, http.MethodPost, serviceKey, path, class, threadID, nil, params)
}

// DoClassEncryptedPOSTWithQuery executes an encrypted POST with additional unencrypted query fields (e.g. nretry=0).
func (c *Client) DoClassEncryptedPOSTWithQuery(ctx context.Context, serviceKey, path string, class antiban.ActionClass, threadID string, extraQuery map[string]string, params map[string]any) (jsontext.Value, error) {
	return c.doEncrypted(ctx, http.MethodPost, serviceKey, path, class, threadID, extraQuery, params)
}

// DoClassEncryptedPOSTExact executes an encrypted POST without auto-injecting imei into params
// (required by strict Zalo endpoints such as /api/message/scanurl and 1-1 /api/message/link).
func (c *Client) DoClassEncryptedPOSTExact(ctx context.Context, serviceKey, path string, class antiban.ActionClass, threadID string, extraQuery map[string]string, params map[string]any) (jsontext.Value, error) {
	return c.doEncryptedOpts(ctx, http.MethodPost, serviceKey, path, class, threadID, extraQuery, params, false)
}

// DoEncryptedGET encrypts params into query string `params=...` with zpw_enk and performs GET.
func (c *Client) DoEncryptedGET(ctx context.Context, serviceKey, path string, params map[string]any) (jsontext.Value, error) {
	return c.doEncrypted(ctx, http.MethodGet, serviceKey, path, antiban.ClassRead, "", nil, params)
}

// DoEncryptedGETWithQuery encrypts params into `params=...` and attaches additional unencrypted query fields.
func (c *Client) DoEncryptedGETWithQuery(ctx context.Context, serviceKey, path string, extraQuery map[string]string, params map[string]any) (jsontext.Value, error) {
	return c.doEncrypted(ctx, http.MethodGet, serviceKey, path, antiban.ClassRead, "", extraQuery, params)
}

// DoClassEncryptedGET executes an encrypted GET under an explicit Anti-Ban action class.
func (c *Client) DoClassEncryptedGET(ctx context.Context, serviceKey, path string, class antiban.ActionClass, params map[string]any) (jsontext.Value, error) {
	return c.doEncrypted(ctx, http.MethodGet, serviceKey, path, class, "", nil, params)
}

// DoUnencryptedGET performs an authenticated GET with zpw_ver/zpw_type (and optional plain query params)
// without adding an encrypted `params=` field (required by endpoints like /api/group/getlg/v4),
// while still decrypting the encrypted response envelope with zpw_enk.
func (c *Client) DoUnencryptedGET(ctx context.Context, serviceKey, path string, class antiban.ActionClass, extraQuery map[string]string) (jsontext.Value, error) {
	if err := c.limiter.AcquireClass(ctx, class, ""); err != nil {
		return nil, err
	}
	probeRecorded := false
	defer func() {
		if !probeRecorded {
			c.limiter.ReleaseProbe()
		}
	}()

	sess := c.Session()
	apiVer := max(sess.APIVersion, auth.DefaultAPIVersion)
	apiType := max(sess.APIType, auth.DefaultAPIType)

	u, err := url.Parse(c.ServiceURL(serviceKey, path))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	for k, v := range extraQuery {
		q.Set(k, v)
	}
	q.Set("zpw_ver", strconv.Itoa(apiVer))
	q.Set("zpw_type", strconv.Itoa(apiType))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	c.applyBrowserHeaders(req, "", sess.UserAgent)
	return c.executeAndUnwrap(req, serviceKey, path, sess.ZpwEnk, &probeRecorded)
}

// KeepAlive invokes the official Zalo Web /keepalive endpoint (GET ${chat[0]}/keepalive?params=<AES({imei})>)
// matching the Personal Zalo web client keep-alive protocol to keep session cookies fresh without triggering unusual traffic.
func (c *Client) KeepAlive(ctx context.Context) error {
	_, err := c.DoClassEncryptedGET(ctx, svcChat, "/keepalive", antiban.ClassRead, map[string]any{})
	return err
}

func (c *Client) doEncrypted(ctx context.Context, method, serviceKey, path string, class antiban.ActionClass, threadID string, extraQuery map[string]string, params map[string]any) (jsontext.Value, error) {
	return c.doEncryptedOpts(ctx, method, serviceKey, path, class, threadID, extraQuery, params, true)
}

func (c *Client) doEncryptedOpts(ctx context.Context, method, serviceKey, path string, class antiban.ActionClass, threadID string, extraQuery map[string]string, params map[string]any, autoIMEI bool) (jsontext.Value, error) {
	if err := c.limiter.AcquireClass(ctx, class, threadID); err != nil {
		return nil, err
	}
	probeRecorded := false
	defer func() {
		if !probeRecorded {
			c.limiter.ReleaseProbe()
		}
	}()

	sess := c.Session()
	if params == nil {
		params = map[string]any{}
	}
	if autoIMEI {
		if _, ok := params[paramIMEI]; !ok && sess.IMEI != "" {
			params[paramIMEI] = sess.IMEI
		}
	}

	rawJSON, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("marshal params: %w", err)
	}
	encParams, err := crypto.EncryptSessionPayload(sess.ZpwEnk, rawJSON)
	if err != nil {
		return nil, fmt.Errorf("encrypt params: %w", err)
	}

	apiVer := max(sess.APIVersion, auth.DefaultAPIVersion)
	apiType := max(sess.APIType, auth.DefaultAPIType)

	u, err := url.Parse(c.ServiceURL(serviceKey, path))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	for k, v := range extraQuery {
		q.Set(k, v)
	}
	q.Set("zpw_ver", strconv.Itoa(apiVer))
	q.Set("zpw_type", strconv.Itoa(apiType))

	var bodyReader io.Reader
	contentType := ""
	if method == http.MethodGet {
		q.Set(paramParams, encParams)
	} else {
		form := url.Values{paramParams: {encParams}}
		bodyReader = strings.NewReader(form.Encode())
		contentType = "application/x-www-form-urlencoded"
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	c.applyBrowserHeaders(req, contentType, sess.UserAgent)
	return c.executeAndUnwrap(req, serviceKey, path, sess.ZpwEnk, &probeRecorded)
}

func (c *Client) applyBrowserHeaders(req *http.Request, contentType, userAgent string) {
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "vi-VN,vi;q=0.9,en-US;q=0.8,en;q=0.7")
	req.Header.Set("Origin", "https://chat.zalo.me")
	req.Header.Set("Referer", "https://chat.zalo.me/")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
}

func (c *Client) executeAndUnwrap(req *http.Request, serviceKey, path, zpwEnk string, probeRecorded *bool) (jsontext.Value, error) {
	markRecorded := func() {
		if probeRecorded != nil {
			*probeRecorded = true
		}
	}
	host := ""
	if req.URL != nil {
		host = req.URL.Host
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.limiter.RecordFailure()
		markRecorded()
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			safeURL := urlErr.URL
			if parsed, pErr := url.Parse(safeURL); pErr == nil {
				parsed.RawQuery = ""
				parsed.User = nil
				safeURL = parsed.String()
			}
			err = &url.Error{Op: urlErr.Op, URL: safeURL, Err: urlErr.Err}
		}
		return nil, fmt.Errorf("zalo request %s%s (svc=%s): %w", host, path, serviceKey, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
		c.limiter.RecordRateLimit(0)
		markRecorded()
		return nil, fmt.Errorf("zalo rate limited (HTTP %d) on %s%s (svc=%s)", resp.StatusCode, host, path, serviceKey)
	}
	if resp.StatusCode >= 500 {
		c.limiter.RecordFailure()
		markRecorded()
		return nil, fmt.Errorf("zalo server HTTP %d on %s%s (svc=%s)", resp.StatusCode, host, path, serviceKey)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Do not trip the account-wide anti-ban circuit breaker on non-429/403 4xx endpoint errors
		// (e.g., 404/400 on an unsupported or non-admin sub-endpoint); caller defer releases any half-open probe.
		return nil, &HTTPStatusError{
			StatusCode: resp.StatusCode,
			Host:       host,
			Path:       path,
			ServiceKey: serviceKey,
		}
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIRespBytes))
	if err != nil {
		c.limiter.RecordFailure()
		markRecorded()
		return nil, fmt.Errorf("zalo read body on %s%s (svc=%s): %w", host, path, serviceKey, err)
	}

	data, err := wire.UnwrapEnvelope(respBytes, func(s string) ([]byte, error) {
		return crypto.DecryptSessionPayload(zpwEnk, s)
	})
	if err != nil {
		if apiErr, ok := errors.AsType[*wire.APIError](err); ok {
			if apiErr.Code == -69 || apiErr.Code == 216 || (apiErr.Code == 112 && path == "/api/friend/requested/list") {
				// -69 ("no more cloud messages"), 216 ("user not found"), and 112 on /api/friend/requested/list
				// ("no sent friend requests") are non-rate-limit domain sentinels.
				c.limiter.RecordSuccess()
				markRecorded()
				return nil, fmt.Errorf("zalo %s%s (svc=%s): %w", host, path, serviceKey, err)
			}
			if isRateLimitError(apiErr) {
				c.limiter.RecordRateLimit(0)
				markRecorded()
			}
		}
		return nil, fmt.Errorf("zalo %s%s (svc=%s): %w", host, path, serviceKey, err)
	}

	c.limiter.RecordSuccess()
	markRecorded()
	return data, nil
}

// isRateLimitError checks Zalo error codes and messages for rate-limit signals.
// Error code 216 ("user not found") is explicitly excluded from anti-ban rate-limit tracking.
func isRateLimitError(apiErr *wire.APIError) bool {
	if apiErr == nil {
		return false
	}
	switch apiErr.Code {
	case 429, -429, 112, 113:
		return true
	}
	lower := strings.ToLower(apiErr.Message)
	return strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "too many") ||
		strings.Contains(lower, "spam") ||
		strings.Contains(lower, "flood")
}

// DoMultipartUpload uploads binary attachment bytes as multipart/form-data under ClassUpload pacing.
func (c *Client) DoMultipartUpload(ctx context.Context, serviceKey, path, fieldName, fileName string, fileData []byte, extraFields map[string]string) (jsontext.Value, error) {
	return c.doMultipartUploadWithQuery(ctx, serviceKey, path, fieldName, fileName, fileData, extraFields, nil)
}

func (c *Client) doMultipartUploadWithQuery(
	ctx context.Context,
	serviceKey, path, fieldName, fileName string,
	fileData []byte,
	extraFields map[string]string,
	encryptedQueryParams map[string]any,
) (jsontext.Value, error) {
	return c.doMultipartUploadWithQueries(ctx, serviceKey, path, fieldName, fileName, fileData, extraFields, nil, encryptedQueryParams)
}

func (c *Client) doMultipartUploadWithQueries(
	ctx context.Context,
	serviceKey, path, fieldName, fileName string,
	fileData []byte,
	extraFields map[string]string,
	extraQuery map[string]string,
	encryptedQueryParams map[string]any,
) (jsontext.Value, error) {
	if err := c.limiter.AcquireClass(ctx, antiban.ClassUpload, ""); err != nil {
		return nil, err
	}
	probeRecorded := false
	defer func() {
		if !probeRecorded {
			c.limiter.ReleaseProbe()
		}
	}()

	sess := c.Session()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range extraFields {
		if err := mw.WriteField(k, v); err != nil {
			return nil, err
		}
	}
	part, err := mw.CreateFormFile(fieldName, fileName)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(fileData); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	apiVer := max(sess.APIVersion, auth.DefaultAPIVersion)
	apiType := max(sess.APIType, auth.DefaultAPIType)
	u, err := url.Parse(c.ServiceURL(serviceKey, path))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	for k, v := range extraQuery {
		q.Set(k, v)
	}
	q.Set("zpw_ver", strconv.Itoa(apiVer))
	q.Set("zpw_type", strconv.Itoa(apiType))
	if len(encryptedQueryParams) > 0 {
		if _, ok := encryptedQueryParams[paramIMEI]; !ok && sess.IMEI != "" {
			encryptedQueryParams[paramIMEI] = sess.IMEI
		}
		rawJSON, mErr := json.Marshal(encryptedQueryParams)
		if mErr != nil {
			return nil, fmt.Errorf("marshal upload query params: %w", mErr)
		}
		encParams, encErr := crypto.EncryptSessionPayload(sess.ZpwEnk, rawJSON)
		if encErr != nil {
			return nil, fmt.Errorf("encrypt upload query params: %w", encErr)
		}
		q.Set("params", encParams)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), &buf)
	if err != nil {
		return nil, err
	}
	c.applyBrowserHeaders(req, mw.FormDataContentType(), sess.UserAgent)
	return c.executeAndUnwrap(req, serviceKey, path, sess.ZpwEnk, &probeRecorded)
}

// extractUIDSlice decodes a Zalo JSON array of UIDs encoded either as strings/numbers
// or as objects containing userId / uid / id fields.
func extractUIDSlice(raw jsontext.Value) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var items []jsontext.Value
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		t := bytes.TrimSpace(it)
		if len(t) == 0 || bytes.Equal(t, []byte("null")) {
			continue
		}
		if t[0] == '{' {
			var obj struct {
				UserID wire.FlexibleString `json:"userId"`
				UID    wire.FlexibleString `json:"uid"`
				ID     wire.FlexibleString `json:"id"`
			}
			if err := json.Unmarshal(t, &obj); err != nil {
				return nil, err
			}
			uid := strings.TrimSpace(string(obj.UserID))
			if uid == "" {
				uid = strings.TrimSpace(string(obj.UID))
			}
			if uid == "" {
				uid = strings.TrimSpace(string(obj.ID))
			}
			if uid != "" {
				out = append(out, uid)
			}
			continue
		}
		var s wire.FlexibleString
		if err := json.Unmarshal(t, &s); err != nil {
			return nil, err
		}
		if uid := strings.TrimSpace(string(s)); uid != "" {
			out = append(out, uid)
		}
	}
	return out, nil
}

// ReadImageDimensions decodes image dimensions and canonical MIME type in pure Go (no CGO),
// supporting PNG, JPEG, GIF, and WebP.
func ReadImageDimensions(data []byte) (width, height int, mimeType string, err error) {
	if len(data) == 0 {
		return 0, 0, "", fmt.Errorf("%w: empty payload", ErrInvalidImage)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, "", fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}
	switch strings.ToLower(format) {
	case "jpeg":
		mimeType = mimeImageJPEG
	case "png":
		mimeType = mimeImagePNG
	case "webp":
		mimeType = mimeImageWebP
	case kindGIF:
		mimeType = "image/gif"
	default:
		return 0, 0, "", fmt.Errorf("%w: unsupported format %q", ErrInvalidImage, format)
	}
	return cfg.Width, cfg.Height, mimeType, nil
}

// ValidateImageUpload enforces strict size caps, magic-byte MIME allowlisting
// (image/jpeg, image/png, image/webp only — rejecting SVG/HTML/GIF/corrupt payloads),
// and pixel dimension bounds without CGO.
func ValidateImageUpload(data []byte, maxBytes int64, minDim, maxDim int) (width, height int, mimeType string, err error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxImageUploadBytes
	}
	if minDim <= 0 {
		minDim = DefaultMinImageDim
	}
	if maxDim <= 0 {
		maxDim = DefaultMaxImageDim
	}
	if len(data) == 0 {
		return 0, 0, "", fmt.Errorf("%w: empty payload", ErrInvalidImage)
	}
	if int64(len(data)) > maxBytes {
		return 0, 0, "", fmt.Errorf("%w: size %d exceeds %d bytes", ErrInvalidImage, len(data), maxBytes)
	}
	detected := http.DetectContentType(data)
	switch detected {
	case mimeImageJPEG, mimeImagePNG, mimeImageWebP:
	default:
		return 0, 0, "", fmt.Errorf("%w: disallowed content type %q", ErrInvalidImage, detected)
	}

	width, height, mimeType, err = ReadImageDimensions(data)
	if err != nil {
		return 0, 0, "", err
	}
	if mimeType != mimeImageJPEG && mimeType != mimeImagePNG && mimeType != mimeImageWebP {
		return 0, 0, "", fmt.Errorf("%w: disallowed image format %q", ErrInvalidImage, mimeType)
	}
	if width < minDim || height < minDim || width > maxDim || height > maxDim {
		return 0, 0, "", fmt.Errorf("%w: dimensions %dx%d outside [%d, %d]", ErrInvalidImage, width, height, minDim, maxDim)
	}
	return width, height, mimeType, nil
}

const (
	maxStickerCacheEntries = 128
	defaultCacheTTL        = 15 * time.Minute
)

func (c *Client) cacheGet(key string) (any, bool) {
	now := time.Now()
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	ent, ok := c.cache[key]
	if !ok {
		return nil, false
	}
	if now.After(ent.expiresAt) {
		delete(c.cache, key)
		return nil, false
	}
	return ent.value, true
}

func (c *Client) cacheSet(key string, value any) {
	now := time.Now()
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if len(c.cache) >= maxStickerCacheEntries {
		for k, ent := range c.cache {
			if now.After(ent.expiresAt) {
				delete(c.cache, k)
			}
		}
		if len(c.cache) >= maxStickerCacheEntries {
			for k := range c.cache {
				delete(c.cache, k)
				break
			}
		}
	}
	c.cache[key] = cacheEntry{
		value:     value,
		expiresAt: now.Add(defaultCacheTTL),
	}
}

var clientTSSeq atomic.Int64

func nextClientTimestampID() int64 {
	for {
		now := time.Now().UnixMilli()
		prev := clientTSSeq.Load()
		next := max(now, prev+1)
		if clientTSSeq.CompareAndSwap(prev, next) {
			return next
		}
	}
}

func newClientID() string {
	return strconv.FormatInt(nextClientTimestampID(), 10)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
