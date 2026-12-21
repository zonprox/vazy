// Package auth implements Personal Zalo dynamic API version discovery, the
// 2-layer QR login state machine, cookie session bootstrap, keep-alive, and
// encrypted session serialization for Vault storage.
package auth

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
)

const (
	DefaultAPIVersion = 695
	DefaultAPIType    = 30 // 30 = web, 31 = embed
	DefaultUserAgent  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.36"

	maxHTTPBodyBytes = 4 << 20 // 4 MiB
)

var (
	embedScriptPattern = regexp.MustCompile(`https?://[^"'\s]*zalo-chat-static[^"'\s]*/default-embed-render\.([a-zA-Z0-9_-]+)\.js`)
	apiVersionPattern  = regexp.MustCompile(`(?i)(?:api[_]?version|zpw_version)\s*[:=]\s*["']?(\d{3,4})["']?`)
	apiTypePattern     = regexp.MustCompile(`(?i)(?:api[_]?type|zpw_type)\s*[:=]\s*["']?(30|31)["']?`)
	loginBundlePattern = regexp.MustCompile(`stc-zlogin\.zdn\.vn/main-([a-zA-Z0-9._-]+)\.js`)
)

// Endpoints configures Zalo authentication and bootstrap URLs (defaults to production Zalo hosts).
type Endpoints struct {
	ChatBaseURL string // https://chat.zalo.me
	IDBaseURL   string // https://id.zalo.me
	JRBaseURL   string // https://jr.chat.zalo.me
	WPABaseURL  string // https://wpa.chat.zalo.me
}

// DefaultEndpoints returns production Personal Zalo endpoints.
func DefaultEndpoints() Endpoints {
	return Endpoints{
		ChatBaseURL: "https://chat.zalo.me",
		IDBaseURL:   "https://id.zalo.me",
		JRBaseURL:   "https://jr.chat.zalo.me",
		WPABaseURL:  "https://wpa.chat.zalo.me",
	}
}

func (e Endpoints) withDefaults() Endpoints {
	def := DefaultEndpoints()
	if e.ChatBaseURL == "" {
		e.ChatBaseURL = def.ChatBaseURL
	}
	if e.IDBaseURL == "" {
		e.IDBaseURL = def.IDBaseURL
	}
	if e.JRBaseURL == "" {
		e.JRBaseURL = def.JRBaseURL
	}
	if e.WPABaseURL == "" {
		e.WPABaseURL = def.WPABaseURL
	}
	return e
}

// VersionInfo holds dynamically discovered API version and type.
type VersionInfo struct {
	ScriptHash string `json:"script_hash"`
	APIVersion int    `json:"api_version"`
	APIType    int    `json:"api_type"`
}

// VersionDiscovery caches discovered API versions by script hash.
type VersionDiscovery struct {
	mu    sync.RWMutex
	cache map[string]VersionInfo
}

// NewVersionDiscovery constructs a VersionDiscovery cache.
func NewVersionDiscovery() *VersionDiscovery {
	return &VersionDiscovery{
		cache: make(map[string]VersionInfo),
	}
}

// Discover fetches chat.zalo.me, finds default-embed-render.<hash>.js, and extracts apiVersion/apiType.
// Falls back to DefaultAPIVersion (695) and DefaultAPIType (30) if extraction is unavailable.
func (d *VersionDiscovery) Discover(ctx context.Context, client *http.Client, endpoints Endpoints, userAgent string) VersionInfo {
	ep := endpoints.withDefaults()
	if userAgent == "" {
		userAgent = DefaultUserAgent
	}
	fallback := VersionInfo{APIVersion: DefaultAPIVersion, APIType: DefaultAPIType}

	htmlBody, err := getText(ctx, client, strings.TrimRight(ep.ChatBaseURL, "/")+"/", userAgent)
	if err != nil {
		return fallback
	}
	match := embedScriptPattern.FindStringSubmatch(htmlBody)
	if len(match) < 2 {
		return fallback
	}
	scriptURL := match[0]
	hash := match[1]

	d.mu.RLock()
	if cached, ok := d.cache[hash]; ok {
		d.mu.RUnlock()
		return cached
	}
	d.mu.RUnlock()

	info := VersionInfo{
		ScriptHash: hash,
		APIVersion: DefaultAPIVersion,
		APIType:    DefaultAPIType,
	}

	jsBody, err := getText(ctx, client, scriptURL, userAgent)
	if err == nil {
		if m := apiVersionPattern.FindStringSubmatch(jsBody); len(m) >= 2 {
			if v, convErr := strconv.Atoi(m[1]); convErr == nil && v > 0 {
				info.APIVersion = v
			}
		}
		if m := apiTypePattern.FindStringSubmatch(jsBody); len(m) >= 2 {
			if t, convErr := strconv.Atoi(m[1]); convErr == nil && (t == 30 || t == 31) {
				info.APIType = t
			}
		}
	}

	d.mu.Lock()
	d.cache[hash] = info
	d.mu.Unlock()
	return info
}

// CookieRecord stores a serialized HTTP cookie for Vault persistence.
type CookieRecord struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Domain string `json:"domain"`
	Path   string `json:"path"`
	Secure bool   `json:"secure,omitempty"`
}

// PersistedSession holds all session state stored encrypted in Vault (PurposeZaloSession).
type PersistedSession struct {
	UID                string              `json:"uid"`
	DisplayName        string              `json:"display_name"`
	AvatarURL          string              `json:"avatar_url"`
	IMEI               string              `json:"imei"`
	UserAgent          string              `json:"user_agent"`
	ZpwEnk             string              `json:"zpw_enk"`
	ViewerKey          string              `json:"viewer_key"`
	ZpwWS              []string            `json:"zpw_ws"`
	ServiceMapV3       map[string][]string `json:"zpw_service_map_v3"`
	SPMTN              string              `json:"sp_mtn"`
	BKT                string              `json:"bkt"`
	APIVersion         int                 `json:"api_version"`
	APIType            int                 `json:"api_type"`
	PingIntervalMs     int                 `json:"ping_interval_ms,omitempty"`
	KeepAliveSec       int                 `json:"keepalive_sec,omitempty"`
	CloseAndRetryCodes []int               `json:"close_and_retry_codes,omitempty"`
	Cookies            []CookieRecord      `json:"cookies"`
}

// MarshalSession encodes PersistedSession using encoding/json/v2.
func MarshalSession(s PersistedSession) ([]byte, error) {
	return json.Marshal(s)
}

// UnmarshalSession decodes PersistedSession using encoding/json/v2.
func UnmarshalSession(raw []byte) (PersistedSession, error) {
	var s PersistedSession
	if err := json.Unmarshal(raw, &s); err != nil {
		return PersistedSession{}, fmt.Errorf("decode persisted session: %w", err)
	}
	return s, nil
}

// CaptureCookies extracts cookies from jar for the given base URLs.
// Parent domains (e.g., https://zalo.me, https://zaloapp.com) should be listed before
// subdomains so inherited cookies are captured once on the parent domain without duplication.
func CaptureCookies(jar http.CookieJar, urls ...string) []CookieRecord {
	if jar == nil {
		return nil
	}
	seen := make(map[string]struct{})
	seenByRoot := make(map[string]struct{})
	var out []CookieRecord
	for _, rawURL := range urls {
		u, err := url.Parse(rawURL)
		if err != nil {
			continue
		}
		host := strings.ToLower(u.Hostname())
		rootDomain := ""
		switch {
		case host == domainZaloMe || strings.HasSuffix(host, "."+domainZaloMe):
			rootDomain = domainZaloMe
		case host == domainZaloApp || strings.HasSuffix(host, "."+domainZaloApp):
			rootDomain = domainZaloApp
		}
		for _, c := range jar.Cookies(u) {
			if rootDomain != "" && host != rootDomain {
				rootKey := rootDomain + "|" + c.Name + "|" + c.Value
				if _, inherited := seenByRoot[rootKey]; inherited {
					continue
				}
			}
			domain := c.Domain
			if domain == "" {
				switch {
				case host == domainZaloMe:
					domain = "." + domainZaloMe
				case host == "chat."+domainZaloMe || strings.HasSuffix(host, ".chat."+domainZaloMe):
					domain = ".chat." + domainZaloMe
				case host == domainZaloApp:
					domain = "." + domainZaloApp
				default:
					domain = host
				}
			}
			path := c.Path
			if path == "" {
				path = "/"
			}
			key := domain + "|" + path + "|" + c.Name
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			if rootDomain != "" && host == rootDomain {
				seenByRoot[rootDomain+"|"+c.Name+"|"+c.Value] = struct{}{}
			}
			out = append(out, CookieRecord{
				Name:   c.Name,
				Value:  c.Value,
				Domain: domain,
				Path:   path,
				Secure: c.Secure,
			})
		}
	}
	return out
}

// RestoreCookies populates an isolated http.CookieJar from stored CookieRecords or raw JSON.
func RestoreCookies(jar http.CookieJar, records []CookieRecord, fallbackURLs ...string) {
	if jar == nil || len(records) == 0 {
		return
	}
	byURL := make(map[string][]*http.Cookie)
	for _, r := range records {
		if r.Name == "" {
			continue
		}
		c := &http.Cookie{
			Name:     r.Name,
			Value:    r.Value,
			Domain:   r.Domain,
			Path:     r.Path,
			Secure:   true,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		}
		if r.Domain != "" {
			host := strings.TrimPrefix(r.Domain, ".")
			target := "https://" + host + "/"
			byURL[target] = append(byURL[target], c)
			continue
		}
		for _, rawURL := range fallbackURLs {
			byURL[rawURL] = append(byURL[rawURL], c)
		}
	}
	for rawURL, cookies := range byURL {
		if u, err := url.Parse(rawURL); err == nil {
			jar.SetCookies(u, cookies)
		}
	}
}

// ParseImportedCookiesJSON parses cookie exports (array of CookieRecord or name->value map).
func ParseImportedCookiesJSON(cookiesJSON string) ([]CookieRecord, error) {
	trimmed := strings.TrimSpace(cookiesJSON)
	if trimmed == "" {
		return nil, errors.New("cookies_json must not be empty")
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []CookieRecord
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, fmt.Errorf("parse cookies array: %w", err)
		}
		if len(list) == 0 {
			return nil, errors.New("cookies array is empty")
		}
		return list, nil
	}
	if strings.HasPrefix(trimmed, "{") {
		// Support either {"cookies":[...]} or {"zpw_sek":"...", ...}
		var wrapped struct {
			Cookies []CookieRecord `json:"cookies"`
		}
		if err := json.Unmarshal([]byte(trimmed), &wrapped); err == nil && len(wrapped.Cookies) > 0 {
			return wrapped.Cookies, nil
		}
		var kv map[string]string
		if err := json.Unmarshal([]byte(trimmed), &kv); err != nil {
			return nil, fmt.Errorf("parse cookies map: %w", err)
		}
		if len(kv) == 0 {
			return nil, errors.New("cookies map is empty")
		}
		out := make([]CookieRecord, 0, len(kv))
		for k, v := range kv {
			out = append(out, CookieRecord{
				Name:   k,
				Value:  v,
				Domain: ".zalo.me",
				Path:   "/",
				Secure: true,
			})
		}
		return out, nil
	}
	return nil, errors.New("cookies_json must be a JSON array or object")
}

// BootstrapSession runs pre-session getServerInfo -> getLoginInfo -> post-login getServerInfo.
func BootstrapSession(
	ctx context.Context,
	client *http.Client,
	endpoints Endpoints,
	imei string,
	userAgent string,
	discovery *VersionDiscovery,
) (PersistedSession, error) {
	if client == nil {
		return PersistedSession{}, errors.New("http client must not be nil")
	}
	if strings.TrimSpace(imei) == "" {
		return PersistedSession{}, errors.New("imei must not be empty")
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = DefaultUserAgent
	}
	ep := endpoints.withDefaults()

	ver := VersionInfo{APIVersion: DefaultAPIVersion, APIType: DefaultAPIType}
	if discovery != nil {
		ver = discovery.Discover(ctx, client, ep, userAgent)
	}

	// 1. Pre-session getServerInfo
	preInfo, err := fetchServerInfo(ctx, client, ep, imei, userAgent, ver, "-1", "-1", false)
	if err != nil {
		return PersistedSession{}, fmt.Errorf("pre-session getServerInfo: %w", err)
	}

	// 2. Encrypted getLoginInfo
	loginInfo, err := fetchLoginInfo(ctx, client, ep, imei, userAgent, ver)
	if err != nil {
		return PersistedSession{}, fmt.Errorf("getLoginInfo: %w", err)
	}

	// 3. Post-login getServerInfo (floatMenuPos="null")
	spMtn := preInfo.SPMTN
	if spMtn == "" {
		spMtn = "-1"
	}
	bkt := preInfo.BKT
	if bkt == "" {
		bkt = "-1"
	}
	postInfo, err := fetchServerInfo(ctx, client, ep, imei, userAgent, ver, spMtn, bkt, true)
	if err != nil {
		postInfo = preInfo
	}
	if postInfo.SPMTN == "" {
		postInfo.SPMTN = preInfo.SPMTN
	}
	if postInfo.BKT == "" {
		postInfo.BKT = preInfo.BKT
	}

	zpwWS := loginInfo.ZpwWS
	if len(zpwWS) == 0 {
		zpwWS = postInfo.ZpwWS
	}
	if len(zpwWS) == 0 {
		zpwWS = preInfo.ZpwWS
	}
	serviceMap := loginInfo.ServiceMapV3
	if len(serviceMap) == 0 {
		serviceMap = postInfo.ServiceMapV3
	}
	if len(serviceMap) == 0 {
		serviceMap = preInfo.ServiceMapV3
	}

	pingIntervalMs := postInfo.PingIntervalMs
	if pingIntervalMs <= 0 {
		pingIntervalMs = preInfo.PingIntervalMs
	}
	keepAliveSec := postInfo.KeepAliveSec
	if keepAliveSec <= 0 {
		keepAliveSec = preInfo.KeepAliveSec
	}
	retryCodes := postInfo.CloseAndRetryCodes
	if len(retryCodes) == 0 {
		retryCodes = preInfo.CloseAndRetryCodes
	}

	cookies := CaptureCookies(client.Jar, "https://zalo.me", "https://zaloapp.com", ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL, "https://jr.zaloapp.com")

	return PersistedSession{
		UID:                loginInfo.UID,
		IMEI:               imei,
		UserAgent:          userAgent,
		ZpwEnk:             loginInfo.ZpwEnk,
		ViewerKey:          loginInfo.ViewerKey,
		ZpwWS:              zpwWS,
		ServiceMapV3:       serviceMap,
		SPMTN:              postInfo.SPMTN,
		BKT:                postInfo.BKT,
		APIVersion:         ver.APIVersion,
		APIType:            ver.APIType,
		PingIntervalMs:     pingIntervalMs,
		KeepAliveSec:       keepAliveSec,
		CloseAndRetryCodes: retryCodes,
		Cookies:            cookies,
	}, nil
}

// KeepAlive pings the Zalo keep-alive / server-info endpoint to maintain cookie freshness.
func KeepAlive(ctx context.Context, client *http.Client, endpoints Endpoints, sess PersistedSession) error {
	ep := endpoints.withDefaults()
	ver := VersionInfo{APIVersion: sess.APIVersion, APIType: sess.APIType}
	if ver.APIVersion == 0 {
		ver.APIVersion = DefaultAPIVersion
	}
	if ver.APIType == 0 {
		ver.APIType = DefaultAPIType
	}
	spMtn := sess.SPMTN
	if spMtn == "" {
		spMtn = "-1"
	}
	bkt := sess.BKT
	if bkt == "" {
		bkt = "-1"
	}
	_, err := fetchServerInfo(ctx, client, ep, sess.IMEI, sess.UserAgent, ver, spMtn, bkt, true)
	return err
}

// Logout terminates the remote Zalo web session cleanly.
func Logout(ctx context.Context, client *http.Client, endpoints Endpoints, sess PersistedSession) error {
	ep := endpoints.withDefaults()
	u, err := url.Parse(strings.TrimRight(ep.WPABaseURL, "/") + "/api/login/logout")
	if err != nil {
		return err
	}
	q := u.Query()
	q.Set("imei", sess.IMEI)
	q.Set("zpw_ver", strconv.Itoa(max(sess.APIVersion, DefaultAPIVersion)))
	q.Set("zpw_type", strconv.Itoa(max(sess.APIType, DefaultAPIType)))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", sess.UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func fetchServerInfo(
	ctx context.Context,
	client *http.Client,
	ep Endpoints,
	imei string,
	userAgent string,
	ver VersionInfo,
	spMtn string,
	bkt string,
	postLogin bool,
) (wire.ServerInfo, error) {
	if spMtn == "" {
		spMtn = "-1"
	}
	if bkt == "" {
		bkt = "-1"
	}
	params := map[string]string{
		"imei":           imei,
		"type":           strconv.Itoa(ver.APIType),
		"client_version": strconv.Itoa(ver.APIVersion),
		"computer_name":  "Web",
		"sp_mtn":         spMtn,
		"bkt":            bkt,
	}
	if postLogin {
		params["floatMenuPos"] = jsonLiteralNull
	}
	sign := crypto.SignKey("getserverinfo", params)

	u, err := url.Parse(strings.TrimRight(ep.WPABaseURL, "/") + "/api/login/getServerInfo")
	if err != nil {
		return wire.ServerInfo{}, err
	}
	q := u.Query()
	for k, v := range params {
		q.Set(k, v)
	}
	q.Set("signkey", sign)
	u.RawQuery = q.Encode()

	body, err := getBytesWithOrigin(ctx, client, u.String(), userAgent, chatContinueURL(ep), strings.TrimRight(ep.ChatBaseURL, "/"))
	if err != nil {
		return wire.ServerInfo{}, err
	}
	data, err := wire.UnwrapEnvelope(body, nil)
	if err != nil {
		return wire.ServerInfo{}, err
	}
	return wire.ParseServerInfo(data)
}

func fetchLoginInfo(
	ctx context.Context,
	client *http.Client,
	ep Endpoints,
	imei string,
	userAgent string,
	ver VersionInfo,
) (wire.LoginInfo, error) {
	ts := time.Now().UnixMilli()
	enc, err := crypto.NewParamsEncryptorV2(ver.APIType, imei, ts)
	if err != nil {
		return wire.LoginInfo{}, err
	}

	rawParams := map[string]any{
		"imei":          imei,
		"computer_name": "Web",
		"language":      "vi",
		"ts":            ts,
	}
	paramsBytes, err := json.Marshal(rawParams)
	if err != nil {
		return wire.LoginInfo{}, err
	}
	encParams, err := enc.EncryptParams(paramsBytes)
	if err != nil {
		return wire.LoginInfo{}, err
	}

	signMap := map[string]string{
		"zcid":           enc.ZCID(),
		"zcid_ext":       enc.ZCIDExt(),
		"enc_ver":        "v2",
		"params":         encParams,
		"type":           strconv.Itoa(ver.APIType),
		"client_version": strconv.Itoa(ver.APIVersion),
	}
	sign := crypto.SignKey("getlogininfo", signMap)

	u, err := url.Parse(strings.TrimRight(ep.WPABaseURL, "/") + "/api/login/getLoginInfo")
	if err != nil {
		return wire.LoginInfo{}, err
	}
	q := u.Query()
	for k, v := range signMap {
		q.Set(k, v)
	}
	q.Set("signkey", sign)
	q.Set("nretry", "0")
	u.RawQuery = q.Encode()

	body, err := getBytesWithOrigin(ctx, client, u.String(), userAgent, chatContinueURL(ep), strings.TrimRight(ep.ChatBaseURL, "/"))
	if err != nil {
		return wire.LoginInfo{}, err
	}
	data, err := wire.UnwrapEnvelope(body, enc.DecryptParams)
	if err != nil {
		return wire.LoginInfo{}, err
	}
	info, err := wire.ParseLoginInfo(data)
	if err != nil {
		return wire.LoginInfo{}, err
	}
	if info.UID == "" || info.ZpwEnk == "" {
		return wire.LoginInfo{}, errors.New("getLoginInfo returned empty uid or zpw_enk")
	}
	return info, nil
}

// NewIsolatedCookieJar constructs a new isolated http.CookieJar for an account runtime.
func NewIsolatedCookieJar() (*cookiejar.Jar, error) {
	return cookiejar.New(nil)
}

func getText(ctx context.Context, client *http.Client, targetURL, userAgent string) (string, error) {
	b, err := getBytes(ctx, client, targetURL, userAgent, "")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func getBytes(ctx context.Context, client *http.Client, targetURL, userAgent, referer string) ([]byte, error) {
	return getBytesWithOrigin(ctx, client, targetURL, userAgent, referer, "")
}

func getBytesWithOrigin(ctx context.Context, client *http.Client, targetURL, userAgent, referer, origin string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "vi-VN,vi;q=0.9,en-US;q=0.8,en;q=0.7")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, req.URL.Path)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxHTTPBodyBytes))
}
