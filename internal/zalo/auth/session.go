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
	"maps"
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
	paramKeyIMEI     = "imei"
)

var (
	// ErrSessionExpired indicates Zalo rejected the session credentials (HTTP 401/403 or error_code 600).
	ErrSessionExpired = errors.New("zalo session expired")
	// ErrRenewNotApplicable indicates proactive renewal is not applicable (missing zpw_kt or aext service).
	ErrRenewNotApplicable = errors.New("session renewal not applicable")
)

var (
	embedScriptPattern = regexp.MustCompile(`https://[^"'\s]*zalo-chat-static[^"'\s]*/default-embed-render\.([a-zA-Z0-9_-]+)\.js`)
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
	// Validate discovered bundle script URL strictly against allowed Zalo static hosts (or test ChatBaseURL host).
	if parsedScript, parseErr := url.Parse(scriptURL); parseErr != nil || !isAllowedZaloScriptURL(parsedScript, ep.ChatBaseURL) {
		return fallback
	}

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

// SharefileSettings holds server-advertised file/media upload limits and chunk sizing.
type SharefileSettings = wire.SharefileSettings

// PersistedSession holds all session state stored encrypted in Vault (PurposeZaloSession).
type PersistedSession struct {
	UID                string              `json:"uid"`
	DisplayName        string              `json:"display_name"`
	AvatarURL          string              `json:"avatar_url"`
	IMEI               string              `json:"imei"`
	UserAgent          string              `json:"user_agent"`
	ZpwEnk             string              `json:"zpw_enk"`
	ZpwKT              string              `json:"zpw_kt,omitempty"`
	AuthEndTS          int64               `json:"auth_end_ts,omitempty"`
	ViewerKey          string              `json:"viewer_key"`
	Send2MeID          string              `json:"send2me_id,omitempty"`
	Language           string              `json:"language,omitempty"`
	ExtraVer           map[string]int64    `json:"extra_ver,omitempty"`
	SharefileSettings  SharefileSettings   `json:"sharefile_settings,omitzero"`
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

	language := strings.TrimSpace(loginInfo.Language)
	if language == "" {
		language = "vi"
	}

	extraVer := make(map[string]int64)
	maps.Copy(extraVer, preInfo.ExtraVer)
	maps.Copy(extraVer, loginInfo.ExtraVer)
	maps.Copy(extraVer, postInfo.ExtraVer)
	if len(extraVer) == 0 {
		extraVer = nil
	}

	sf := postInfo.SharefileSettings
	if sf.ChunkSizeFile <= 0 {
		sf.ChunkSizeFile = preInfo.SharefileSettings.ChunkSizeFile
	}
	if sf.MaxSizeFile <= 0 {
		sf.MaxSizeFile = preInfo.SharefileSettings.MaxSizeFile
	}
	if sf.MaxSizePhoto <= 0 {
		sf.MaxSizePhoto = preInfo.SharefileSettings.MaxSizePhoto
	}
	if sf.MaxSizeVideo <= 0 {
		sf.MaxSizeVideo = preInfo.SharefileSettings.MaxSizeVideo
	}
	if sf.ConcurrentFileCount <= 0 {
		sf.ConcurrentFileCount = preInfo.SharefileSettings.ConcurrentFileCount
	}

	cookies := CaptureCookies(client.Jar, "https://zalo.me", "https://zaloapp.com", ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL, "https://jr.zaloapp.com")

	return PersistedSession{
		UID:                loginInfo.UID,
		IMEI:               imei,
		UserAgent:          userAgent,
		ZpwEnk:             loginInfo.ZpwEnk,
		ZpwKT:              loginInfo.ZpwKT,
		AuthEndTS:          loginInfo.AuthEndTS,
		ViewerKey:          loginInfo.ViewerKey,
		Send2MeID:          loginInfo.Send2MeID,
		Language:           language,
		ExtraVer:           extraVer,
		SharefileSettings:  sf,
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

// CookiesEqual reports whether two CookieRecord slices contain the same normalized
// domain/path/name -> value/secure entries regardless of slice order.
func CookiesEqual(a, b []CookieRecord) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	norm := func(records []CookieRecord) map[string]CookieRecord {
		m := make(map[string]CookieRecord, len(records))
		for _, r := range records {
			if r.Name == "" {
				continue
			}
			p := r.Path
			if p == "" {
				p = "/"
			}
			key := strings.ToLower(r.Domain) + "|" + p + "|" + r.Name
			m[key] = CookieRecord{
				Name:   r.Name,
				Value:  r.Value,
				Domain: strings.ToLower(r.Domain),
				Path:   p,
				Secure: r.Secure,
			}
		}
		return m
	}
	ma := norm(a)
	mb := norm(b)
	return maps.Equal(ma, mb)
}

// RenewResult holds updated credentials returned by RenewSession.
type RenewResult struct {
	ZpwEnk         string
	ZpwKT          string
	AuthEndTS      int64
	SkippedCode266 bool
}

// RenewSession proactively renews an authenticated Zalo session via POST {aext}/api/exta/rnw.
// Returns ErrRenewNotApplicable when ZpwKT or the aext service endpoint is absent.
// Handles error_code 266 cleanly as a non-fatal skip (SkippedCode266=true) and classifies
// HTTP 401/403 or error_code 600 as ErrSessionExpired.
func RenewSession(ctx context.Context, client *http.Client, sess PersistedSession) (RenewResult, error) {
	if client == nil {
		return RenewResult{}, errors.New("http client must not be nil")
	}
	if strings.TrimSpace(sess.ZpwKT) == "" {
		return RenewResult{}, ErrRenewNotApplicable
	}
	aextURLs := sess.ServiceMapV3["aext"]
	if len(aextURLs) == 0 || strings.TrimSpace(aextURLs[0]) == "" {
		return RenewResult{}, ErrRenewNotApplicable
	}

	apiVer := max(sess.APIVersion, DefaultAPIVersion)
	apiType := max(sess.APIType, DefaultAPIType)
	ua := strings.TrimSpace(sess.UserAgent)
	if ua == "" {
		ua = DefaultUserAgent
	}

	target := strings.TrimRight(strings.TrimSpace(aextURLs[0]), "/") + "/api/exta/rnw"
	u, err := url.Parse(target)
	if err != nil {
		return RenewResult{}, fmt.Errorf("parse aext url: %w", err)
	}
	q := u.Query()
	q.Set("zpw_ver", strconv.Itoa(apiVer))
	q.Set("zpw_type", strconv.Itoa(apiType))
	u.RawQuery = q.Encode()

	form := url.Values{}
	if strings.TrimSpace(sess.ZpwEnk) != "" {
		payloadBytes, err := json.Marshal(map[string]any{
			"zpw_kt":     sess.ZpwKT,
			paramKeyIMEI: sess.IMEI,
			"zpw_ver":    apiVer,
			"zpw_type":   apiType,
		})
		if err != nil {
			return RenewResult{}, err
		}
		encParams, err := crypto.EncryptSessionPayload(sess.ZpwEnk, payloadBytes)
		if err != nil {
			return RenewResult{}, fmt.Errorf("encrypt renew params: %w", err)
		}
		form.Set("params", encParams)
	} else {
		form.Set("zpw_kt", sess.ZpwKT)
		form.Set(paramKeyIMEI, sess.IMEI)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return RenewResult{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "vi-VN,vi;q=0.9,en-US;q=0.8,en;q=0.7")
	req.Header.Set("Origin", "https://chat.zalo.me")
	req.Header.Set("Referer", "https://chat.zalo.me/")

	resp, err := client.Do(req)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			return RenewResult{}, &url.Error{Op: urlErr.Op, URL: stripURLQuery(urlErr.URL), Err: urlErr.Err}
		}
		return RenewResult{}, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return RenewResult{}, fmt.Errorf("%w: HTTP %d from /api/exta/rnw", ErrSessionExpired, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return RenewResult{}, fmt.Errorf("HTTP %d from /api/exta/rnw", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBodyBytes))
	if err != nil {
		return RenewResult{}, err
	}

	var decryptFn func(string) ([]byte, error)
	if strings.TrimSpace(sess.ZpwEnk) != "" {
		decryptFn = func(s string) ([]byte, error) {
			return crypto.DecryptSessionPayload(sess.ZpwEnk, s)
		}
	}
	data, err := wire.UnwrapEnvelope(body, decryptFn)
	if err != nil {
		if apiErr, ok := errors.AsType[*wire.APIError](err); ok {
			switch apiErr.Code {
			case 266:
				return RenewResult{SkippedCode266: true}, nil
			case 600:
				return RenewResult{}, fmt.Errorf("%w: %w", ErrSessionExpired, apiErr)
			}
		}
		return RenewResult{}, err
	}

	res := RenewResult{
		ZpwEnk:    sess.ZpwEnk,
		ZpwKT:     sess.ZpwKT,
		AuthEndTS: sess.AuthEndTS,
	}
	if len(data) == 0 || string(data) == jsonLiteralNull {
		return res, nil
	}

	var parsed struct {
		ZpwEnk    string             `json:"zpw_enk"`
		ZpwSek    string             `json:"zpw_sek"`
		SecretKey string             `json:"secretKey"`
		ZpwKT     string             `json:"zpw_kt"`
		EndTS     wire.FlexibleInt64 `json:"end_ts"`
		AuthEndTS wire.FlexibleInt64 `json:"auth_end_ts"`
		Settings  struct {
			Authen struct {
				EndTS wire.FlexibleInt64 `json:"end_ts"`
			} `json:"authen"`
		} `json:"settings"`
		Setttings struct {
			Authen struct {
				EndTS wire.FlexibleInt64 `json:"end_ts"`
			} `json:"authen"`
		} `json:"setttings"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return RenewResult{}, fmt.Errorf("decode renew response: %w", err)
	}
	if enk := firstNonEmpty(parsed.ZpwEnk, parsed.ZpwSek, parsed.SecretKey); enk != "" {
		res.ZpwEnk = enk
	}
	if kt := strings.TrimSpace(parsed.ZpwKT); kt != "" {
		res.ZpwKT = kt
	}
	for _, cand := range []int64{
		int64(parsed.AuthEndTS),
		int64(parsed.EndTS),
		int64(parsed.Settings.Authen.EndTS),
		int64(parsed.Setttings.Authen.EndTS),
	} {
		if cand > 0 {
			if cand > 1_000_000_000_000 {
				cand /= 1000
			}
			res.AuthEndTS = cand
			break
		}
	}
	return res, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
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

var logoutSetSidPattern = regexp.MustCompile(`listSetSidUrls\s*:\s*(\[[^\]]*\])`)

// Logout terminates the remote Zalo web session cleanly using Zalo Web's logoutV2 flow
// (POST id.zalo.me/jr/logout-token -> POST id.zalo.me/account/logout -> SSRF-checked setsid GETs).
func Logout(ctx context.Context, client *http.Client, endpoints Endpoints, sess PersistedSession) error {
	ep := endpoints.withDefaults()
	idBase := strings.TrimRight(ep.IDBaseURL, "/")
	ua := sess.UserAgent
	if strings.TrimSpace(ua) == "" {
		ua = DefaultUserAgent
	}

	// Step 1: Request short-lived logout token.
	tokenForm := url.Values{"continue": {chatContinueURL(ep)}}
	tokenReq, err := http.NewRequestWithContext(ctx, http.MethodPost, idBase+"/jr/logout-token", strings.NewReader(tokenForm.Encode()))
	if err != nil {
		return err
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReq.Header.Set("User-Agent", ua)
	tokenReq.Header.Set("Referer", idBase+"/")

	tokenResp, err := client.Do(tokenReq)
	if err != nil {
		return err
	}
	tokenBody, readErr := io.ReadAll(io.LimitReader(tokenResp.Body, 64<<10))
	_ = tokenResp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if tokenResp.StatusCode < 200 || tokenResp.StatusCode >= 300 {
		return fmt.Errorf("logout-token HTTP %d", tokenResp.StatusCode)
	}
	var tokenEnvelope struct {
		ErrorCode int `json:"error_code"`
		Data      struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(tokenBody, &tokenEnvelope); err != nil {
		return fmt.Errorf("decode logout-token: %w", err)
	}
	if tokenEnvelope.ErrorCode != 0 || strings.TrimSpace(tokenEnvelope.Data.Token) == "" {
		return fmt.Errorf("logout-token failed (error_code=%d)", tokenEnvelope.ErrorCode)
	}

	// Step 2: Submit logout token to invalidate primary session and obtain domain setsid URLs.
	logoutForm := url.Values{"token": {tokenEnvelope.Data.Token}}
	logoutReq, err := http.NewRequestWithContext(ctx, http.MethodPost, idBase+"/account/logout", strings.NewReader(logoutForm.Encode()))
	if err != nil {
		return err
	}
	logoutReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	logoutReq.Header.Set("User-Agent", ua)
	logoutReq.Header.Set("Referer", idBase+"/")

	logoutResp, err := client.Do(logoutReq)
	if err != nil {
		return err
	}
	logoutHTML, readErr := io.ReadAll(io.LimitReader(logoutResp.Body, maxHTTPBodyBytes))
	_ = logoutResp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if logoutResp.StatusCode < 200 || logoutResp.StatusCode >= 300 {
		return fmt.Errorf("account/logout HTTP %d", logoutResp.StatusCode)
	}

	// Step 3: Expire cookies across trusted Zalo domains listed in listSetSidUrls.
	m := logoutSetSidPattern.FindSubmatch(logoutHTML)
	if len(m) < 2 {
		return nil
	}
	var setSidURLs []string
	if json.Unmarshal(m[1], &setSidURLs) == nil {
		allowedHosts := collectAllowedEndpointHosts(ep)
		const maxSetSidCalls = 10
		for i, rawURL := range setSidURLs {
			if i >= maxSetSidCalls {
				break
			}
			parsed, pErr := url.Parse(strings.TrimSpace(rawURL))
			if pErr != nil || !isAllowedLogoutSetSidURL(parsed, allowedHosts) {
				continue
			}
			req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
			if rErr != nil {
				continue
			}
			req.Header.Set("User-Agent", ua)
			req.Header.Set("Referer", idBase+"/")
			if resp, doErr := client.Do(req); doErr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
			}
		}
	}
	return nil
}

func isAllowedLogoutSetSidURL(u *url.URL, allowedHosts map[string]struct{}) bool {
	if u == nil || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	// Allow explicit test endpoint hosts (including local httptest servers) or HTTPS Zalo domains only.
	if _, ok := allowedHosts[host]; ok && (scheme == schemeHTTPS || scheme == "http") {
		return true
	}
	if scheme != schemeHTTPS {
		return false
	}
	if port := u.Port(); port != "" && port != "443" {
		return false
	}
	return host == "zalo.me" || strings.HasSuffix(host, ".zalo.me") ||
		host == "zaloapp.com" || strings.HasSuffix(host, ".zaloapp.com") ||
		host == "zing.vn" || strings.HasSuffix(host, ".zing.vn")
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
		paramKeyIMEI:     imei,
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
		if apiErr, ok := errors.AsType[*wire.APIError](err); ok && apiErr.Code == 600 {
			return wire.ServerInfo{}, fmt.Errorf("%w: %w", ErrSessionExpired, apiErr)
		}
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
		paramKeyIMEI:    imei,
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
		if apiErr, ok := errors.AsType[*wire.APIError](err); ok && apiErr.Code == 600 {
			return wire.LoginInfo{}, fmt.Errorf("%w: %w", ErrSessionExpired, apiErr)
		}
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
		// Strip query parameters (imei, signkey, params) from *url.Error before propagating to logs/last_error.
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			return nil, &url.Error{Op: urlErr.Op, URL: stripURLQuery(urlErr.URL), Err: urlErr.Err}
		}
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: HTTP %d from %s", ErrSessionExpired, resp.StatusCode, req.URL.Path)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, req.URL.Path)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxHTTPBodyBytes))
}

func isAllowedZaloScriptURL(u *url.URL, chatBaseURL string) bool {
	if u == nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return false
	}
	if strings.EqualFold(u.Scheme, "https") &&
		(host == "zdn.vn" || strings.HasSuffix(host, ".zdn.vn") ||
			host == "zadn.vn" || strings.HasSuffix(host, ".zadn.vn") ||
			host == "zalo.me" || strings.HasSuffix(host, ".zalo.me") ||
			host == "zaloapp.com" || strings.HasSuffix(host, ".zaloapp.com")) {
		return true
	}
	if chatParsed, err := url.Parse(chatBaseURL); err == nil && strings.EqualFold(chatParsed.Hostname(), host) {
		return true
	}
	return false
}

func stripURLQuery(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		u.RawQuery = ""
		u.User = nil
		return u.String()
	}
	if base, _, ok := strings.Cut(raw, "?"); ok {
		return base
	}
	return raw
}
