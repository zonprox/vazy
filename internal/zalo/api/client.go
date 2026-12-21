// Package api implements clean-room Tier 1 and Tier 2 Personal Zalo REST endpoints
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
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
)

const (
	defaultAPIBaseURL = "https://tt-chat2-wpa.chat.zalo.me"
	maxAPIRespBytes   = 8 << 20 // 8 MiB

	svcChat       = "chat"
	svcGroup      = "group"
	svcGroupBoard = "group_board"
	svcGroupPoll  = "group_poll"
	svcProfile    = "profile"
	svcFriend     = "friend"
	svcAlias      = "alias"
	svcLabel      = "label"
	svcFile       = "file"

	threadTypeGroup = "group"

	paramToID       = "toid"
	paramToUID      = "toUid"
	paramGroupID    = "grid"
	paramClientID   = "clientId"
	paramTopicID    = "topicId"
	paramTitle      = "title"
	paramStartTime  = "startTime"
	paramType       = "type"
	paramPage       = "page"
	paramCount      = "count"
	paramAvatarSize = "avatar_size"
	paramLanguage   = "language"
	paramLink       = "link"
)

// Client executes authenticated, encrypted Personal Zalo REST calls for one AccountRuntime.
type Client struct {
	httpClient  *http.Client
	limiter     *antiban.Limiter
	session     auth.PersistedSession
	fallbackURL string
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
	}, nil
}

// SetFallbackBaseURL overrides the default service base URL (primarily for offline tests).
func (c *Client) SetFallbackBaseURL(baseURL string) {
	c.fallbackURL = strings.TrimRight(baseURL, "/")
}

// ServiceURL resolves a Zalo service key from zpw_service_map_v3, falling back to fallbackURL.
func (c *Client) ServiceURL(serviceKey, path string) string {
	base := c.fallbackURL
	if urls, ok := c.session.ServiceMapV3[serviceKey]; ok && len(urls) > 0 && urls[0] != "" {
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
	return c.doEncrypted(ctx, http.MethodPost, serviceKey, path, antiban.ClassRead, "", params)
}

// DoClassEncryptedPOST executes an encrypted POST under an explicit Anti-Ban action class and thread scope.
func (c *Client) DoClassEncryptedPOST(ctx context.Context, serviceKey, path string, class antiban.ActionClass, threadID string, params map[string]any) (jsontext.Value, error) {
	return c.doEncrypted(ctx, http.MethodPost, serviceKey, path, class, threadID, params)
}

// DoEncryptedGET encrypts params into query string `params=...` with zpw_enk and performs GET.
func (c *Client) DoEncryptedGET(ctx context.Context, serviceKey, path string, params map[string]any) (jsontext.Value, error) {
	return c.doEncrypted(ctx, http.MethodGet, serviceKey, path, antiban.ClassRead, "", params)
}

// DoClassEncryptedGET executes an encrypted GET under an explicit Anti-Ban action class.
func (c *Client) DoClassEncryptedGET(ctx context.Context, serviceKey, path string, class antiban.ActionClass, params map[string]any) (jsontext.Value, error) {
	return c.doEncrypted(ctx, http.MethodGet, serviceKey, path, class, "", params)
}

// DoUnencryptedGET performs an authenticated GET with zpw_ver/zpw_type (and optional plain query params)
// without adding an encrypted `params=` field (required by endpoints like /api/group/getlg/v4),
// while still decrypting the encrypted response envelope with zpw_enk.
func (c *Client) DoUnencryptedGET(ctx context.Context, serviceKey, path string, class antiban.ActionClass, extraQuery map[string]string) (jsontext.Value, error) {
	if err := c.limiter.AcquireClass(ctx, class, ""); err != nil {
		return nil, err
	}

	apiVer := max(c.session.APIVersion, auth.DefaultAPIVersion)
	apiType := max(c.session.APIType, auth.DefaultAPIType)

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
	c.applyBrowserHeaders(req, "")
	return c.executeAndUnwrap(req, path)
}

// KeepAlive invokes the official Zalo Web /keepalive endpoint (GET ${chat[0]}/keepalive?params=<AES({imei})>)
// matching zca-js keepAlive.ts to keep session cookies fresh without triggering unusual traffic.
func (c *Client) KeepAlive(ctx context.Context) error {
	_, err := c.DoClassEncryptedGET(ctx, svcChat, "/keepalive", antiban.ClassRead, map[string]any{})
	return err
}

func (c *Client) doEncrypted(ctx context.Context, method, serviceKey, path string, class antiban.ActionClass, threadID string, params map[string]any) (jsontext.Value, error) {
	if err := c.limiter.AcquireClass(ctx, class, threadID); err != nil {
		return nil, err
	}

	if params == nil {
		params = map[string]any{}
	}
	if _, ok := params["imei"]; !ok && c.session.IMEI != "" {
		params["imei"] = c.session.IMEI
	}

	rawJSON, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("marshal params: %w", err)
	}
	encParams, err := crypto.EncryptSessionPayload(c.session.ZpwEnk, rawJSON)
	if err != nil {
		return nil, fmt.Errorf("encrypt params: %w", err)
	}

	apiVer := max(c.session.APIVersion, auth.DefaultAPIVersion)
	apiType := max(c.session.APIType, auth.DefaultAPIType)

	u, err := url.Parse(c.ServiceURL(serviceKey, path))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("zpw_ver", strconv.Itoa(apiVer))
	q.Set("zpw_type", strconv.Itoa(apiType))

	var bodyReader io.Reader
	contentType := ""
	if method == http.MethodGet {
		q.Set("params", encParams)
	} else {
		form := url.Values{"params": {encParams}}
		bodyReader = strings.NewReader(form.Encode())
		contentType = "application/x-www-form-urlencoded"
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	c.applyBrowserHeaders(req, contentType)
	return c.executeAndUnwrap(req, path)
}

func (c *Client) applyBrowserHeaders(req *http.Request, contentType string) {
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "vi-VN,vi;q=0.9,en-US;q=0.8,en;q=0.7")
	req.Header.Set("Origin", "https://chat.zalo.me")
	req.Header.Set("Referer", "https://chat.zalo.me/")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.session.UserAgent != "" {
		req.Header.Set("User-Agent", c.session.UserAgent)
	}
}

func (c *Client) executeAndUnwrap(req *http.Request, path string) (jsontext.Value, error) {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.limiter.RecordFailure()
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
		c.limiter.RecordRateLimit(0)
		return nil, fmt.Errorf("zalo rate limited (HTTP %d) on %s", resp.StatusCode, path)
	}
	if resp.StatusCode >= 500 {
		c.limiter.RecordFailure()
		return nil, fmt.Errorf("zalo server HTTP %d on %s", resp.StatusCode, path)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		c.limiter.RecordFailure()
		return nil, fmt.Errorf("zalo HTTP %d on %s", resp.StatusCode, path)
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIRespBytes))
	if err != nil {
		c.limiter.RecordFailure()
		return nil, err
	}

	data, err := wire.UnwrapEnvelope(respBytes, func(s string) ([]byte, error) {
		return crypto.DecryptSessionPayload(c.session.ZpwEnk, s)
	})
	if err != nil {
		if apiErr, ok := errors.AsType[*wire.APIError](err); ok {
			if apiErr.Code == -69 {
				// -69 ("no more cloud messages") is an expected pagination termination sentinel.
				c.limiter.RecordSuccess()
				return nil, err
			}
			if isRateLimitError(apiErr) {
				c.limiter.RecordRateLimit(0)
			}
		}
		return nil, err
	}

	c.limiter.RecordSuccess()
	return data, nil
}

func isRateLimitError(apiErr *wire.APIError) bool {
	if apiErr == nil {
		return false
	}
	switch apiErr.Code {
	case 429, -429, 112, 113, 216, -216:
		return true
	}
	lower := strings.ToLower(apiErr.Message)
	return strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "too many") ||
		strings.Contains(lower, "spam") ||
		strings.Contains(lower, "flood")
}

// DoMultipartUpload uploads binary attachment bytes as multipart/form-data.
func (c *Client) DoMultipartUpload(ctx context.Context, serviceKey, path, fieldName, fileName string, fileData []byte, extraFields map[string]string) (jsontext.Value, error) {
	if err := c.limiter.Acquire(ctx); err != nil {
		return nil, err
	}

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

	apiVer := max(c.session.APIVersion, auth.DefaultAPIVersion)
	apiType := max(c.session.APIType, auth.DefaultAPIType)
	u, err := url.Parse(c.ServiceURL(serviceKey, path))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("zpw_ver", strconv.Itoa(apiVer))
	q.Set("zpw_type", strconv.Itoa(apiType))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), &buf)
	if err != nil {
		return nil, err
	}
	c.applyBrowserHeaders(req, mw.FormDataContentType())
	return c.executeAndUnwrap(req, path)
}
