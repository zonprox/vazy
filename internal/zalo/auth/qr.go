package auth

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
)

const (
	qrStatusWaitingScan    = "waiting_scan"
	qrStatusSecondScan     = "second_scan_required"
	qrStatusWaitingConfirm = "waiting_confirm"
	qrStatusConfirmed      = "confirmed"
	qrStatusDeclined       = "declined"
	qrStatusExpired        = "expired"
	qrStatusError          = "error"

	// Zalo Web enforces a 100-second validity window per generated QR code,
	// reset when Zalo issues a 2-layer verification QR (status == 4).
	qrCodeTTL            = 100 * time.Second
	qrRetryBackoff       = 1 * time.Second
	formKeyContinue      = "continue"
	jsonLiteralNull      = "null"
	domainZaloMe         = "zalo.me"
	domainZaloApp        = "zaloapp.com"
	secChUAHeader        = `"Chromium";v="134", "Google Chrome";v="134", "Not?A_Brand";v="99"`
	acceptLanguageHeader = "vi-VN,vi;q=0.9,en-US;q=0.6,en;q=0.5"
)

// QRUpdate conveys state transitions during the 2-layer QR login flow.
type QRUpdate struct {
	SessionID   string
	QRPNGData   string
	Status      string // waiting_scan | second_scan_required | waiting_confirm | confirmed | declined | expired | error
	ExpiresAt   int64
	DisplayName string
	AvatarURL   string
	ErrorMsg    string
	Session     *PersistedSession
	Err         error
}

// RunQRLogin executes the complete 2-layer Personal Zalo QR login state machine,
// emitting QR state updates onto updates and closing updates when finished.
func RunQRLogin(
	ctx context.Context,
	client *http.Client,
	endpoints Endpoints,
	userAgent string,
	discovery *VersionDiscovery,
	updates chan<- QRUpdate,
) {
	RunQRLoginWithLogger(ctx, client, endpoints, userAgent, discovery, nil, updates)
}

// RunQRLoginWithLogger executes the 2-layer Personal Zalo QR login state machine
// with structured lifecycle logging (redacting secrets and QR payloads).
func RunQRLoginWithLogger(
	ctx context.Context,
	client *http.Client,
	endpoints Endpoints,
	userAgent string,
	discovery *VersionDiscovery,
	logger *slog.Logger,
	updates chan<- QRUpdate,
) {
	defer close(updates)

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	ep := endpoints.withDefaults()
	if strings.TrimSpace(userAgent) == "" {
		userAgent = DefaultUserAgent
	}
	if client == nil {
		err := errors.New("http client must not be nil")
		sendUpdate(ctx, updates, QRUpdate{Status: qrStatusError, ErrorMsg: err.Error(), Err: err})
		return
	}

	sessionID := uuid.NewV4().String()

	// 1. Fetch id.zalo.me/account to establish session cookies and discover login bundle version v.
	bundleVer, err := fetchLoginBundleVersion(ctx, client, ep, userAgent)
	if err != nil {
		logger.Warn("zalo QR login page fetch failed", "session_id", sessionID, "error", err)
		sendUpdate(ctx, updates, QRUpdate{SessionID: sessionID, Status: qrStatusError, ErrorMsg: err.Error(), Err: err})
		return
	}

	// 2. POST /account/logininfo
	if err := postFormLoginInfo(ctx, client, ep, bundleVer, userAgent); err != nil {
		logger.Warn("zalo QR logininfo failed", "session_id", sessionID, "error", err)
		wrapped := fmt.Errorf("logininfo: %w", err)
		sendUpdate(ctx, updates, QRUpdate{SessionID: sessionID, Status: qrStatusError, ErrorMsg: wrapped.Error(), Err: wrapped})
		return
	}

	// 3. POST /account/authen/qr/generate
	qrGen, err := generateQR(ctx, client, ep, bundleVer, userAgent)
	if err != nil {
		logger.Warn("zalo QR generate failed", "session_id", sessionID, "error", err)
		wrapped := fmt.Errorf("qr generate: %w", err)
		sendUpdate(ctx, updates, QRUpdate{SessionID: sessionID, Status: qrStatusError, ErrorMsg: wrapped.Error(), Err: wrapped})
		return
	}

	expiresAt := time.Now().Add(qrCodeTTL).Unix()
	logger.Info("zalo QR generated",
		"session_id", sessionID,
		"bundle_version", bundleVer,
		"multi_layer_enabled", qrGen.Options.EnabledMultiLayer,
		"expires_at", expiresAt,
	)

	sendUpdate(ctx, updates, QRUpdate{
		SessionID: sessionID,
		QRPNGData: qrGen.Image,
		Status:    qrStatusWaitingScan,
		ExpiresAt: expiresAt,
	})

	// 4. Long-poll waiting-scan (handles 502/504, error_code=8 idle cycles,
	// status=4 2-layer verification QR with fresh 100s deadline, and status=5 failure).
	scanRes, currentImage, err := pollWaitingScan(
		ctx,
		client,
		ep,
		qrGen,
		bundleVer,
		userAgent,
		qrCodeTTL,
		func(newImage string, nextExpiresAt int64) {
			expiresAt = nextExpiresAt
			logger.Info("zalo QR second scan required", "session_id", sessionID, "expires_at", nextExpiresAt)
			sendUpdate(ctx, updates, QRUpdate{
				SessionID: sessionID,
				QRPNGData: newImage,
				Status:    qrStatusSecondScan,
				ExpiresAt: nextExpiresAt,
			})
		},
	)
	if err != nil {
		status := qrStatusError
		if errors.Is(err, errQRExpired) {
			status = qrStatusExpired
		}
		logger.Warn("zalo QR waiting-scan ended", "session_id", sessionID, "status", status, "error", err)
		sendUpdate(ctx, updates, QRUpdate{
			SessionID: sessionID,
			QRPNGData: currentImage,
			Status:    status,
			ExpiresAt: expiresAt,
			ErrorMsg:  err.Error(),
			Err:       err,
		})
		return
	}

	confirmExpiresAt := time.Now().Add(qrCodeTTL).Unix()
	logger.Info("zalo QR scanned; awaiting mobile confirmation", "session_id", sessionID)
	sendUpdate(ctx, updates, QRUpdate{
		SessionID:   sessionID,
		QRPNGData:   currentImage,
		Status:      qrStatusWaitingConfirm,
		ExpiresAt:   confirmExpiresAt,
		DisplayName: scanRes.DName,
		AvatarURL:   scanRes.Avatar,
	})

	// 5. Long-poll waiting-confirm (-13 declined, -14 expired, 0 confirmed with optional redirect URL).
	confirmRedirect, err := pollWaitingConfirm(ctx, client, ep, scanRes.Code, bundleVer, userAgent, qrCodeTTL)
	if err != nil {
		status := qrStatusError
		switch {
		case errors.Is(err, errQRDeclined):
			status = qrStatusDeclined
		case errors.Is(err, errQRExpired):
			status = qrStatusExpired
		}
		logger.Warn("zalo QR waiting-confirm ended", "session_id", sessionID, "status", status, "error", err)
		sendUpdate(ctx, updates, QRUpdate{
			SessionID:   sessionID,
			QRPNGData:   currentImage,
			Status:      status,
			ExpiresAt:   confirmExpiresAt,
			DisplayName: scanRes.DName,
			AvatarURL:   scanRes.Avatar,
			ErrorMsg:    err.Error(),
			Err:         err,
		})
		return
	}

	// 6. Follow checksession with manual redirects preserving Referer and capturing multi-cookie Set-Cookie.
	if err := followCheckSession(ctx, client, ep, confirmRedirect, qrLoginReferer(ep), userAgent); err != nil {
		logger.Warn("zalo QR checksession failed", "session_id", sessionID, "error", err)
		wrapped := fmt.Errorf("checksession: %w", err)
		sendUpdate(ctx, updates, QRUpdate{
			SessionID:   sessionID,
			QRPNGData:   currentImage,
			Status:      qrStatusError,
			ExpiresAt:   confirmExpiresAt,
			DisplayName: scanRes.DName,
			AvatarURL:   scanRes.Avatar,
			ErrorMsg:    wrapped.Error(),
			Err:         wrapped,
		})
		return
	}
	logger.Info("zalo QR checksession succeeded", "session_id", sessionID)

	// 7. Verify jr/userinfo -> logged == true and derive persistent IMEI.
	displayName, avatarURL, err := verifyJRUserInfo(ctx, client, ep, userAgent)
	if err != nil {
		logger.Warn("zalo QR jr/userinfo failed", "session_id", sessionID, "error", err)
		wrapped := fmt.Errorf("jr/userinfo: %w", err)
		sendUpdate(ctx, updates, QRUpdate{
			SessionID:   sessionID,
			QRPNGData:   currentImage,
			Status:      qrStatusError,
			ExpiresAt:   confirmExpiresAt,
			DisplayName: scanRes.DName,
			AvatarURL:   scanRes.Avatar,
			ErrorMsg:    wrapped.Error(),
			Err:         wrapped,
		})
		return
	}
	logger.Info("zalo QR jr/userinfo verified", "session_id", sessionID)
	if displayName == "" {
		displayName = scanRes.DName
	}
	if avatarURL == "" {
		avatarURL = scanRes.Avatar
	}

	imei := crypto.GenerateIMEI(userAgent)
	sess, err := BootstrapSession(ctx, client, ep, imei, userAgent, discovery)
	if err != nil {
		logger.Warn("zalo QR session bootstrap failed", "session_id", sessionID, "error", err)
		wrapped := fmt.Errorf("bootstrap session: %w", err)
		sendUpdate(ctx, updates, QRUpdate{
			SessionID:   sessionID,
			QRPNGData:   currentImage,
			Status:      qrStatusError,
			ExpiresAt:   confirmExpiresAt,
			DisplayName: displayName,
			AvatarURL:   avatarURL,
			ErrorMsg:    wrapped.Error(),
			Err:         wrapped,
		})
		return
	}
	if sess.DisplayName == "" {
		sess.DisplayName = displayName
	}
	if sess.AvatarURL == "" {
		sess.AvatarURL = avatarURL
	}

	logger.Info("zalo QR login confirmed", "session_id", sessionID, "zalo_uid", sess.UID)
	sendUpdate(ctx, updates, QRUpdate{
		SessionID:   sessionID,
		Status:      qrStatusConfirmed,
		ExpiresAt:   confirmExpiresAt,
		DisplayName: sess.DisplayName,
		AvatarURL:   sess.AvatarURL,
		Session:     &sess,
	})
}

var (
	errQRDeclined = errors.New("QR login declined on mobile device")
	errQRExpired  = errors.New("QR code expired")
	errQRFailed   = errors.New("QR login rejected by Zalo")
)

type qrGenerateOptions struct {
	EnabledCheckOCR   bool `json:"enabledCheckOCR"`
	EnabledMultiLayer bool `json:"enabledMultiLayer"`
}

type qrGenerateData struct {
	Image   string            `json:"image"`
	Code    string            `json:"code"`
	Token   string            `json:"token"`
	Options qrGenerateOptions `json:"options"`
}

type qrWaitScanData struct {
	Code   string `json:"code"`
	Token  string `json:"token"`
	Status int    `json:"status"`
	Image  string `json:"image"`
	Avatar string `json:"avatar"`
	DName  string `json:"display_name"`
}

type qrWaitConfirmData struct {
	RedirectURL string `json:"redirect_url"`
	URL         string `json:"url"`
}

func chatContinueURL(ep Endpoints) string {
	return strings.TrimRight(ep.ChatBaseURL, "/") + "/"
}

func qrLoginReferer(ep Endpoints) string {
	return strings.TrimRight(ep.IDBaseURL, "/") + "/account?continue=" + url.QueryEscape(chatContinueURL(ep))
}

func defaultCheckSessionURL(ep Endpoints) string {
	return strings.TrimRight(ep.IDBaseURL, "/") + "/account/checksession?continue=" + url.QueryEscape(strings.TrimRight(ep.ChatBaseURL, "/")+"/index.html")
}

func longPollHTTPClient(client *http.Client) *http.Client {
	cp := *client
	cp.Timeout = 0
	return &cp
}

func setZaloBrowserHeaders(req *http.Request, userAgent, referer, origin, dest, mode, site string) {
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	req.Header.Set("Accept-Language", acceptLanguageHeader)
	req.Header.Set("sec-ch-ua", secChUAHeader)
	req.Header.Set("sec-ch-ua-mobile", "?0")
	req.Header.Set("sec-ch-ua-platform", `"Windows"`)
	if dest != "" {
		req.Header.Set("sec-fetch-dest", dest)
	}
	if mode != "" {
		req.Header.Set("sec-fetch-mode", mode)
	}
	if site != "" {
		req.Header.Set("sec-fetch-site", site)
	}
}

func fetchLoginBundleVersion(ctx context.Context, client *http.Client, ep Endpoints, userAgent string) (string, error) {
	target := qrLoginReferer(ep)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8")
	req.Header.Set("Cache-Control", "max-age=0")
	req.Header.Set("Upgrade-Insecure-Requests", "1")
	req.Header.Set("sec-fetch-user", "?1")
	setZaloBrowserHeaders(req, userAgent, chatContinueURL(ep), "", "document", "navigate", "same-site")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch login page: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("fetch login page: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBodyBytes))
	if err != nil {
		return "", fmt.Errorf("read login page: %w", err)
	}
	if m := loginBundlePattern.FindStringSubmatch(string(body)); len(m) >= 2 {
		return m[1], nil
	}
	return "5.0.0", nil
}

func postFormLoginInfo(ctx context.Context, client *http.Client, ep Endpoints, bundleVer, userAgent string) error {
	form := url.Values{
		formKeyContinue: {chatContinueURL(ep)},
		"v":             {bundleVer},
	}
	_, err := postForm(
		ctx,
		client,
		strings.TrimRight(ep.IDBaseURL, "/")+"/account/logininfo",
		form,
		userAgent,
		qrLoginReferer(ep),
		strings.TrimRight(ep.IDBaseURL, "/"),
	)
	return err
}

func generateQR(ctx context.Context, client *http.Client, ep Endpoints, bundleVer, userAgent string) (qrGenerateData, error) {
	form := url.Values{
		"cliGenQR":      {"0"},
		formKeyContinue: {chatContinueURL(ep)},
		"v":             {bundleVer},
	}
	body, err := postForm(
		ctx,
		client,
		strings.TrimRight(ep.IDBaseURL, "/")+"/account/authen/qr/generate",
		form,
		userAgent,
		qrLoginReferer(ep),
		strings.TrimRight(ep.IDBaseURL, "/"),
	)
	if err != nil {
		return qrGenerateData{}, err
	}
	data, err := wire.UnwrapEnvelope(body, nil)
	if err != nil {
		return qrGenerateData{}, err
	}
	var res qrGenerateData
	if err := json.Unmarshal(data, &res); err != nil {
		return qrGenerateData{}, fmt.Errorf("decode qr generate data: %w", err)
	}
	if res.Code == "" || res.Image == "" {
		return qrGenerateData{}, errors.New("qr generate returned empty code or image")
	}
	return res, nil
}

func pollWaitingScan(
	ctx context.Context,
	client *http.Client,
	ep Endpoints,
	qr qrGenerateData,
	bundleVer string,
	userAgent string,
	ttl time.Duration,
	onSecondScan func(newImage string, expiresAt int64),
) (qrWaitScanData, string, error) {
	target := strings.TrimRight(ep.IDBaseURL, "/") + "/account/authen/qr/waiting-scan"
	continueVal := chatContinueURL(ep)
	referer := qrLoginReferer(ep)
	origin := strings.TrimRight(ep.IDBaseURL, "/")
	pollClient := longPollHTTPClient(client)

	code := qr.Code
	currentImage := qr.Image
	deadline := time.Now().Add(ttl)

	for {
		if err := ctx.Err(); err != nil {
			return qrWaitScanData{}, currentImage, err
		}
		if !time.Now().Before(deadline) {
			return qrWaitScanData{}, currentImage, errQRExpired
		}

		form := url.Values{
			"code":          {code},
			"gToken":        {""},
			"gAction":       {"CONFIRM_QR"},
			formKeyContinue: {continueVal},
			"v":             {bundleVer},
		}
		pollCtx, cancel := context.WithDeadline(ctx, deadline)
		body, statusCode, err := postFormRaw(pollCtx, pollClient, target, form, userAgent, referer, origin)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return qrWaitScanData{}, currentImage, ctx.Err()
			}
			if errors.Is(err, context.DeadlineExceeded) || !time.Now().Before(deadline) {
				return qrWaitScanData{}, currentImage, errQRExpired
			}
			if waitErr := sleepWithDeadline(ctx, deadline, qrRetryBackoff); waitErr != nil {
				return qrWaitScanData{}, currentImage, waitErr
			}
			continue
		}
		if statusCode == http.StatusBadGateway || statusCode == http.StatusGatewayTimeout {
			continue
		}
		if statusCode < 200 || statusCode >= 300 {
			return qrWaitScanData{}, currentImage, fmt.Errorf("waiting-scan HTTP %d", statusCode)
		}

		data, err := wire.UnwrapEnvelope(body, nil)
		if err != nil {
			if apiErr, ok := errors.AsType[*wire.APIError](err); ok {
				if apiErr.Code == 8 {
					continue // Normal ~20s idle long-poll cycle
				}
				if apiErr.Code == -14 {
					return qrWaitScanData{}, currentImage, errQRExpired
				}
			}
			return qrWaitScanData{}, currentImage, err
		}

		if len(data) == 0 || string(data) == jsonLiteralNull {
			return qrWaitScanData{}, currentImage, errors.New("waiting-scan returned empty payload")
		}

		var res qrWaitScanData
		if err := json.Unmarshal(data, &res); err != nil {
			return qrWaitScanData{}, currentImage, fmt.Errorf("decode waiting-scan data: %w", err)
		}
		switch res.Status {
		case 4:
			// Zalo 2-layer verification: first scan succeeded and Zalo issued a second QR code.
			if res.Code == "" || res.Image == "" {
				return qrWaitScanData{}, currentImage, errors.New("second scan required without replacement QR code")
			}
			code = res.Code
			currentImage = res.Image
			deadline = time.Now().Add(ttl)
			if onSecondScan != nil {
				onSecondScan(currentImage, deadline.Unix())
			}
			continue
		case 5:
			return qrWaitScanData{}, currentImage, errQRFailed
		default:
			if res.Code == "" {
				res.Code = code
			}
			return res, currentImage, nil
		}
	}
}

func pollWaitingConfirm(
	ctx context.Context,
	client *http.Client,
	ep Endpoints,
	code string,
	bundleVer string,
	userAgent string,
	ttl time.Duration,
) (string, error) {
	target := strings.TrimRight(ep.IDBaseURL, "/") + "/account/authen/qr/waiting-confirm"
	continueVal := chatContinueURL(ep)
	referer := qrLoginReferer(ep)
	origin := strings.TrimRight(ep.IDBaseURL, "/")
	pollClient := longPollHTTPClient(client)
	deadline := time.Now().Add(ttl)

	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !time.Now().Before(deadline) {
			return "", errQRExpired
		}

		form := url.Values{
			"code":          {code},
			"gToken":        {""},
			"gAction":       {"CONFIRM_QR"},
			formKeyContinue: {continueVal},
			"v":             {bundleVer},
		}
		pollCtx, cancel := context.WithDeadline(ctx, deadline)
		body, statusCode, err := postFormRaw(pollCtx, pollClient, target, form, userAgent, referer, origin)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if errors.Is(err, context.DeadlineExceeded) || !time.Now().Before(deadline) {
				return "", errQRExpired
			}
			if waitErr := sleepWithDeadline(ctx, deadline, qrRetryBackoff); waitErr != nil {
				return "", waitErr
			}
			continue
		}
		if statusCode == http.StatusBadGateway || statusCode == http.StatusGatewayTimeout {
			continue
		}
		if statusCode < 200 || statusCode >= 300 {
			return "", fmt.Errorf("waiting-confirm HTTP %d", statusCode)
		}

		data, err := wire.UnwrapEnvelope(body, nil)
		if err != nil {
			if apiErr, ok := errors.AsType[*wire.APIError](err); ok {
				switch apiErr.Code {
				case 8:
					continue
				case -13:
					return "", errQRDeclined
				case -14:
					return "", errQRExpired
				}
			}
			return "", err
		}

		var res qrWaitConfirmData
		if len(data) > 0 && string(data) != jsonLiteralNull {
			if err := json.Unmarshal(data, &res); err != nil {
				return "", fmt.Errorf("decode waiting-confirm data: %w", err)
			}
		}
		redirectURL := res.RedirectURL
		if redirectURL == "" {
			redirectURL = res.URL
		}
		if redirectURL == "" {
			redirectURL = defaultCheckSessionURL(ep)
		}
		return redirectURL, nil
	}
}

func followCheckSession(ctx context.Context, client *http.Client, ep Endpoints, startURL, referer, userAgent string) error {
	// Shallow-copy client with manual redirect policy so we capture Set-Cookie headers
	// on every hop while preserving Referer and constraining hosts to Zalo endpoints.
	manualClient := *client
	manualClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	allowedHosts := collectAllowedEndpointHosts(ep)
	curURL := startURL
	prevHost := ""
	if refURL, err := url.Parse(referer); err == nil {
		prevHost = strings.ToLower(refURL.Hostname())
	}
	for range 12 {
		parsed, err := url.Parse(curURL)
		if err != nil {
			return fmt.Errorf("invalid redirect URL %q: %w", curURL, err)
		}
		if err := validateCheckSessionURL(parsed, allowedHosts); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8")
		req.Header.Set("Upgrade-Insecure-Requests", "1")
		reqHost := strings.ToLower(parsed.Hostname())
		fetchSite := "cross-site"
		switch {
		case prevHost == reqHost:
			fetchSite = "same-origin"
		case (prevHost == domainZaloMe || strings.HasSuffix(prevHost, "."+domainZaloMe)) &&
			(reqHost == domainZaloMe || strings.HasSuffix(reqHost, "."+domainZaloMe)):
			fetchSite = "same-site"
		case (prevHost == domainZaloApp || strings.HasSuffix(prevHost, "."+domainZaloApp)) &&
			(reqHost == domainZaloApp || strings.HasSuffix(reqHost, "."+domainZaloApp)):
			fetchSite = "same-site"
		}
		setZaloBrowserHeaders(req, userAgent, referer, "", "document", "navigate", fetchSite)

		resp, err := manualClient.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()

		if manualClient.Jar != nil {
			if cookies := resp.Cookies(); len(cookies) > 0 {
				manualClient.Jar.SetCookies(parsed, cookies)
			}
		}

		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc := resp.Header.Get("Location")
			if loc == "" {
				break
			}
			nextURL, err := parsed.Parse(loc)
			if err != nil {
				return fmt.Errorf("parse redirect Location %q: %w", loc, err)
			}
			prevHost = reqHost
			curURL = nextURL.String()
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			// Warm chat.zalo.me root so any final chat session cookies are set in the jar
			// before jr/userinfo and getLoginInfo.
			chatRoot := chatContinueURL(ep)
			if parsed.String() != chatRoot {
				if warmReq, wErr := http.NewRequestWithContext(ctx, http.MethodGet, chatRoot, nil); wErr == nil {
					warmReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
					setZaloBrowserHeaders(warmReq, userAgent, referer, "", "document", "navigate", "same-site")
					if warmResp, doErr := manualClient.Do(warmReq); doErr == nil {
						_, _ = io.Copy(io.Discard, io.LimitReader(warmResp.Body, 4096))
						_ = warmResp.Body.Close()
					}
				}
			}
			return nil
		}
		return fmt.Errorf("checksession HTTP %d", resp.StatusCode)
	}
	return errors.New("checksession exceeded maximum redirects")
}

func collectAllowedEndpointHosts(ep Endpoints) map[string]struct{} {
	hosts := make(map[string]struct{})
	for _, raw := range []string{ep.ChatBaseURL, ep.IDBaseURL, ep.JRBaseURL, ep.WPABaseURL} {
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			hosts[strings.ToLower(u.Hostname())] = struct{}{}
		}
	}
	return hosts
}

const schemeHTTPS = "https"

func validateCheckSessionURL(u *url.URL, allowedHosts map[string]struct{}) error {
	scheme := strings.ToLower(u.Scheme)
	if scheme != schemeHTTPS {
		return fmt.Errorf("checksession rejected non-HTTPS scheme %q", u.Scheme)
	}
	if u.User != nil {
		return errors.New("checksession URL must not contain userinfo")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return errors.New("checksession URL missing host")
	}
	if _, ok := allowedHosts[host]; ok {
		return nil
	}
	port := u.Port()
	if port != "" && port != "443" {
		return fmt.Errorf("checksession rejected non-443 port %q", port)
	}
	if host == domainZaloMe || strings.HasSuffix(host, "."+domainZaloMe) || host == "jr."+domainZaloApp {
		return nil
	}
	return fmt.Errorf("checksession rejected untrusted redirect host %q", host)
}

func verifyJRUserInfo(ctx context.Context, client *http.Client, ep Endpoints, userAgent string) (displayName, avatarURL string, err error) {
	target := strings.TrimRight(ep.JRBaseURL, "/") + "/jr/userinfo"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Accept", "*/*")
	setZaloBrowserHeaders(req, userAgent, chatContinueURL(ep), strings.TrimRight(ep.ChatBaseURL, "/"), "empty", "cors", "same-site")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("HTTP %d from %s", resp.StatusCode, req.URL.Path)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBodyBytes))
	if err != nil {
		return "", "", err
	}

	data, err := wire.UnwrapEnvelope(body, nil)
	if err != nil {
		return "", "", err
	}
	var payload struct {
		Logged           bool `json:"logged"`
		SessionChatValid bool `json:"session_chat_valid"`
		Info             struct {
			Name   string `json:"name"`
			Avatar string `json:"avatar"`
		} `json:"info"`
		DisplayName string `json:"display_name"`
		Name        string `json:"name"`
		Avatar      string `json:"avatar"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", "", fmt.Errorf("decode jr/userinfo: %w", err)
	}
	if !payload.Logged {
		return "", "", errors.New("jr/userinfo reports logged=false")
	}
	name := payload.Info.Name
	if name == "" {
		name = payload.DisplayName
	}
	if name == "" {
		name = payload.Name
	}
	avatar := payload.Info.Avatar
	if avatar == "" {
		avatar = payload.Avatar
	}
	return name, avatar, nil
}

func postForm(ctx context.Context, client *http.Client, targetURL string, form url.Values, userAgent, referer, origin string) ([]byte, error) {
	body, status, err := postFormRaw(ctx, client, targetURL, form, userAgent, referer, origin)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("HTTP %d from %s", status, targetURL)
	}
	return body, nil
}

func postFormRaw(ctx context.Context, client *http.Client, targetURL string, form url.Values, userAgent, referer, origin string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	setZaloBrowserHeaders(req, userAgent, referer, origin, "empty", "cors", "same-origin")

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBodyBytes))
	return b, resp.StatusCode, err
}

func sleepWithDeadline(ctx context.Context, deadline time.Time, d time.Duration) error {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return errQRExpired
	}
	if d > remaining {
		d = remaining
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		if !time.Now().Before(deadline) {
			return errQRExpired
		}
		return nil
	}
}

func sendUpdate(ctx context.Context, ch chan<- QRUpdate, u QRUpdate) {
	select {
	case ch <- u:
	case <-ctx.Done():
	}
}
