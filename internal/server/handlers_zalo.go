package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/netguard"
	"vazy/internal/storage"
	"vazy/internal/zalo"
	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/ws"
	"vazy/internal/zalobot"
)

const (
	keyAccounts       = "accounts"
	keyAccount        = "account"
	keyAccountID      = "account_id"
	keyStatus         = "status"
	keyError          = "error"
	keyThreadsSynced  = "threads_synced"
	keyMessagesSynced = "messages_synced"
	keyMembers        = "members"
	eventConvUpdated  = "zalo.conversation_updated"
	eventSyncBatch    = "zalo.sync_batch"
	bucketPriority    = "priority"
	bucketOther       = "other"

	proxyErrInvalidURL     = "invalid_proxy_url"
	proxyErrDisallowedHost = "disallowed_proxy_host"
	proxyErrTimeout        = "timeout"
)

func (s *Server) signAccountDTO(dto zalo.AccountDTO) zalo.AccountDTO {
	if dto.AvatarURL != "" {
		dto.AvatarURL = s.signMediaURL(dto.ID, dto.AvatarURL, false)
	}
	return dto
}

func (s *Server) handleListZaloAccounts(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{keyAccounts: []zalo.AccountDTO{}})
		return
	}
	if lister, ok := s.zaloMgr.(zaloAccountLister); ok {
		accounts, err := lister.ListAccounts(r.Context())
		if err != nil {
			s.writeInternalError(w, "accounts_list_failed", "Failed to load Zalo accounts", err)
			return
		}
		if accounts == nil {
			accounts = []zalo.AccountDTO{}
		}
		for i := range accounts {
			accounts[i] = s.signAccountDTO(accounts[i])
		}
		writeJSON(w, http.StatusOK, map[string]any{keyAccounts: accounts})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyAccounts: []zalo.AccountDTO{}})
}

func (s *Server) handleStartQRLogin(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	var req struct {
		AccountID string `json:"account_id"`
		Label     string `json:"label"`
		ColorTag  string `json:"color_tag"`
		ProxyURL  string `json:"proxy_url"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var (
		accountID    string
		qrCh         <-chan zalo.QRSession
		err          error
		isNewAccount = strings.TrimSpace(req.AccountID) == ""
	)
	if mgr, ok := s.zaloMgr.(*zalo.Manager); ok {
		if !isNewAccount {
			accountID, qrCh, err = mgr.RestartQRLogin(r.Context(), strings.TrimSpace(req.AccountID))
		} else {
			accountID, qrCh, err = mgr.StartQRLoginWithColor(r.Context(), req.Label, req.ColorTag, req.ProxyURL)
		}
	} else {
		accountID, qrCh, err = s.zaloMgr.StartQRLogin(r.Context(), req.Label, req.ProxyURL)
	}
	if err != nil {
		statusCode := http.StatusBadRequest
		if errors.Is(err, zalo.ErrAccountNotFound) {
			statusCode = http.StatusNotFound
		}
		writeError(w, statusCode, "qr_start_failed", err.Error())
		return
	}

	cleanupNewOnAbort := func(reqCtx context.Context) {
		if !isNewAccount {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(reqCtx), 5*time.Second)
		defer cancel()
		_ = s.zaloMgr.DeleteAccount(cleanupCtx, accountID)
		s.invalidateAccountExistsCache(accountID)
	}

	var (
		first zalo.QRSession
		ok    bool
	)
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()

	select {
	case first, ok = <-qrCh:
		if !ok || strings.TrimSpace(first.QRPNGData) == "" {
			cleanupNewOnAbort(r.Context())
			errMsg := "Zalo QR session closed before emitting QR image"
			if strings.TrimSpace(first.ErrorMessage) != "" {
				errMsg = first.ErrorMessage
			}
			writeError(w, http.StatusBadGateway, "qr_failed", errMsg)
			return
		}
	case <-timer.C:
		cleanupNewOnAbort(r.Context())
		s.bgWG.Go(func() {
			for {
				select {
				case <-s.bgCtx.Done():
					return
				case _, open := <-qrCh:
					if !open {
						return
					}
				}
			}
		})
		writeError(w, http.StatusGatewayTimeout, "qr_timeout", "Timed out waiting for QR code generation")
		return
	case <-r.Context().Done():
		cleanupNewOnAbort(r.Context())
		s.bgWG.Go(func() {
			for {
				select {
				case <-s.bgCtx.Done():
					return
				case _, open := <-qrCh:
					if !open {
						return
					}
				}
			}
		})
		return
	}

	if first.SessionID == "" {
		first.SessionID = newUUIDv7()
	}
	s.saveQRSession(accountID, first)
	s.bgWG.Go(func() {
		s.watchQRUpdates(s.bgCtx, accountID, first.SessionID, qrCh)
	})

	auditSummary := "Started Personal Zalo QR login"
	if strings.TrimSpace(req.Label) != "" {
		auditSummary += " for " + strings.TrimSpace(req.Label)
	}
	s.recordAudit(r.Context(), "zalo.qr_started", accountID, auditSummary)
	writeJSON(w, http.StatusCreated, map[string]any{
		keyAccountID:  accountID,
		"session_id":  first.SessionID,
		"qr_png_data": first.QRPNGData,
		keyStatus:     first.Status,
		"expires_at":  first.ExpiresAt,
	})
}

func (s *Server) handleGetQRStatus(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.PathValue("session_id"))
	s.qrMu.RLock()
	st, ok := s.qrSessions[sessionID]
	s.qrMu.RUnlock()
	if !ok {
		writeError(w, http.StatusNotFound, "qr_session_not_found", "QR login session not found")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleImportCookie(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	var req struct {
		Label       string `json:"label"`
		ColorTag    string `json:"color_tag"`
		CookiesJSON string `json:"cookies_json"`
		IMEI        string `json:"imei"`
		UserAgent   string `json:"user_agent"`
		ProxyURL    string `json:"proxy_url"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var (
		accountID string
		err       error
	)
	if mgr, ok := s.zaloMgr.(*zalo.Manager); ok {
		accountID, err = mgr.ImportCookieSessionWithColor(r.Context(), req.Label, req.ColorTag, req.CookiesJSON, req.IMEI, req.UserAgent, req.ProxyURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, "cookie_import_failed", err.Error())
			return
		}
		dto, getErr := mgr.GetAccount(r.Context(), accountID)
		if getErr != nil {
			s.writeInternalError(w, "account_load_failed", "Failed to load imported account", getErr)
			return
		}
		s.recordAudit(r.Context(), "zalo.cookie_imported", accountID, "Imported cookie session for "+req.Label)
		writeJSON(w, http.StatusCreated, map[string]any{keyAccount: s.signAccountDTO(dto)})
		return
	}

	accountID, err = s.zaloMgr.ImportCookieSession(r.Context(), req.Label, req.CookiesJSON, req.IMEI, req.UserAgent, req.ProxyURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "cookie_import_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{keyAccount: zalo.AccountDTO{ID: accountID, Label: req.Label}})
}

func (s *Server) handleReconnectZaloAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	s.ClearAccountSocialNegativeCache(id)
	if err := s.zaloMgr.ReconnectAccount(r.Context(), id); err != nil {
		if errors.Is(err, zalo.ErrAccountNotFound) {
			writeError(w, http.StatusNotFound, "account_not_found", err.Error())
			return
		}
		if errors.Is(err, zalo.ErrSessionExpired) || errors.Is(err, ws.ErrSessionExpired) {
			writeError(w, http.StatusConflict, "session_expired", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "reconnect_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDisconnectZaloAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.zaloMgr.DisconnectAccount(r.Context(), id); err != nil {
		if errors.Is(err, zalo.ErrAccountNotFound) {
			writeError(w, http.StatusNotFound, "account_not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "disconnect_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogoutZaloAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	mgr, ok := s.zaloMgr.(*zalo.Manager)
	if !ok {
		writeError(w, http.StatusNotImplemented, "not_implemented", "Account logout unavailable")
		return
	}
	if err := mgr.LogoutAccount(r.Context(), id); err != nil {
		if errors.Is(err, zalo.ErrAccountNotFound) {
			writeError(w, http.StatusNotFound, "account_not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "logout_failed", err.Error())
		return
	}
	s.recordAudit(r.Context(), "zalo.account_logged_out", id, "Signed out Personal Zalo account "+id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUpdateZaloAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Label           *string `json:"label"`
		ColorTag        *string `json:"color_tag"`
		ProxyURL        *string `json:"proxy_url"`
		Enabled         *bool   `json:"enabled"`
		AutoRecoverKick *bool   `json:"auto_recover_kick"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	hasMetadataFields := req.Label != nil || req.ColorTag != nil || req.ProxyURL != nil || req.Enabled != nil
	if !hasMetadataFields && req.AutoRecoverKick != nil {
		dto, err := s.zaloMgr.SetAccountAutoRecoverKick(r.Context(), id, *req.AutoRecoverKick)
		if err != nil {
			if errors.Is(err, zalo.ErrAccountNotFound) {
				writeError(w, http.StatusNotFound, "account_not_found", err.Error())
				return
			}
			writeError(w, http.StatusBadRequest, "account_update_failed", err.Error())
			return
		}
		s.recordAudit(r.Context(), "zalo.account_updated", id, "Updated kick auto-recovery policy for "+dto.Label)
		writeJSON(w, http.StatusOK, map[string]any{keyAccount: s.signAccountDTO(dto)})
		return
	}

	if mgr, ok := s.zaloMgr.(*zalo.Manager); ok {
		var (
			dto zalo.AccountDTO
			err error
		)
		if hasMetadataFields {
			dto, err = mgr.UpdateAccountMetadata(r.Context(), id, req.Label, req.ColorTag, req.ProxyURL, req.Enabled)
			if err != nil {
				if errors.Is(err, zalo.ErrAccountNotFound) {
					writeError(w, http.StatusNotFound, "account_not_found", err.Error())
					return
				}
				writeError(w, http.StatusBadRequest, "account_update_failed", err.Error())
				return
			}
		} else {
			dto, err = mgr.GetAccount(r.Context(), id)
			if err != nil {
				if errors.Is(err, zalo.ErrAccountNotFound) {
					writeError(w, http.StatusNotFound, "account_not_found", err.Error())
					return
				}
				writeError(w, http.StatusBadRequest, "account_update_failed", err.Error())
				return
			}
		}
		if req.AutoRecoverKick != nil {
			dto, err = mgr.SetAccountAutoRecoverKick(r.Context(), id, *req.AutoRecoverKick)
			if err != nil {
				writeError(w, http.StatusBadRequest, "account_update_failed", err.Error())
				return
			}
		}
		s.recordAudit(r.Context(), "zalo.account_updated", id, "Updated Personal Zalo account "+dto.Label)
		writeJSON(w, http.StatusOK, map[string]any{keyAccount: s.signAccountDTO(dto)})
		return
	}
	writeError(w, http.StatusNotImplemented, "not_implemented", "Account update unavailable")
}

type zaloProxyTestHooks struct {
	lookupIP   func(ctx context.Context, network, host string) ([]netip.Addr, error)
	dialAddr   func(ctx context.Context, network, addr string) (net.Conn, error)
	rootCAs    *x509.CertPool
	targetHost string
	targetPort string
}

type zaloProxyTestResult struct {
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latency_ms"`
	ErrorCode string `json:"error_code,omitempty"`
	Error     string `json:"error,omitempty"`
}

var errProxyAuthFailed = errors.New("proxy authentication failed")

type bufferedProxyConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedProxyConn) Read(p []byte) (int, error) {
	return b.r.Read(p)
}

func (s *Server) handleTestZaloProxy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProxyURL  string `json:"proxy_url"`
		AccountID string `json:"account_id"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	proxyURL := strings.TrimSpace(req.ProxyURL)
	if proxyURL == "" {
		accountID := strings.TrimSpace(req.AccountID)
		if accountID == "" {
			writeJSON(w, http.StatusOK, zaloProxyTestResult{
				OK:        false,
				ErrorCode: proxyErrInvalidURL,
				Error:     "proxy_url or account_id is required",
			})
			return
		}
		if !s.accountExists(r.Context(), accountID) {
			writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
			return
		}
		if s.vault == nil {
			writeJSON(w, http.StatusOK, zaloProxyTestResult{
				OK:        false,
				ErrorCode: proxyErrInvalidURL,
				Error:     "Proxy vault unavailable",
			})
			return
		}
		stored, err := s.vault.Open(r.Context(), storage.PurposeZaloProxy, accountID)
		if err != nil || strings.TrimSpace(string(stored)) == "" {
			writeJSON(w, http.StatusOK, zaloProxyTestResult{
				OK:        false,
				ErrorCode: proxyErrInvalidURL,
				Error:     "No stored proxy configured for this account",
			})
			return
		}
		proxyURL = strings.TrimSpace(string(stored))
	}

	res := s.runZaloProxyTest(r.Context(), proxyURL)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) runZaloProxyTest(parentCtx context.Context, rawProxyURL string) zaloProxyTestResult {
	trimmed := strings.TrimSpace(rawProxyURL)
	if trimmed == "" || len(trimmed) > 512 {
		return zaloProxyTestResult{OK: false, ErrorCode: proxyErrInvalidURL, Error: "Invalid proxy URL"}
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return zaloProxyTestResult{OK: false, ErrorCode: proxyErrInvalidURL, Error: "Proxy URL contains control characters"}
		}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return zaloProxyTestResult{OK: false, ErrorCode: proxyErrInvalidURL, Error: "Malformed proxy URL"}
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	if !slices.Contains([]string{schemeHTTP, schemeHTTPS, "socks5", "socks5h"}, scheme) {
		return zaloProxyTestResult{OK: false, ErrorCode: proxyErrInvalidURL, Error: "Unsupported proxy scheme"}
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(parsed.Hostname()), "."))
	if host == "" {
		return zaloProxyTestResult{OK: false, ErrorCode: proxyErrInvalidURL, Error: "Missing proxy host"}
	}
	port := strings.TrimSpace(parsed.Port())
	if port == "" {
		switch scheme {
		case schemeHTTP:
			port = "80"
		case schemeHTTPS:
			port = "443"
		default:
			port = "1080"
		}
	}
	if portNum, pErr := strconv.Atoi(port); pErr != nil || portNum < 1 || portNum > 65535 {
		return zaloProxyTestResult{OK: false, ErrorCode: proxyErrInvalidURL, Error: "Invalid proxy port"}
	}

	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		host == "r2.vazy.internal" || strings.HasSuffix(host, ".vazy.internal") ||
		host == "metadata.google.internal" || host == "metadata.goog" {
		return zaloProxyTestResult{OK: false, ErrorCode: proxyErrDisallowedHost, Error: "Disallowed proxy host"}
	}

	lookupIP := net.DefaultResolver.LookupNetIP
	dialAddr := (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	var rootCAs *x509.CertPool
	targetHost := "id.zalo.me"
	targetPort := "443"
	if s.proxyTestHooks != nil {
		if s.proxyTestHooks.lookupIP != nil {
			lookupIP = s.proxyTestHooks.lookupIP
		}
		if s.proxyTestHooks.dialAddr != nil {
			dialAddr = s.proxyTestHooks.dialAddr
		}
		rootCAs = s.proxyTestHooks.rootCAs
		if s.proxyTestHooks.targetHost != "" {
			targetHost = s.proxyTestHooks.targetHost
		}
		if s.proxyTestHooks.targetPort != "" {
			targetPort = s.proxyTestHooks.targetPort
		}
	}

	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()
	start := time.Now()

	var addrs []netip.Addr
	if literalIP, ipErr := netip.ParseAddr(strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")); ipErr == nil {
		if netguard.IsDisallowedAddr(literalIP) {
			return zaloProxyTestResult{OK: false, ErrorCode: proxyErrDisallowedHost, Error: "Proxy IP address is disallowed"}
		}
		addrs = []netip.Addr{literalIP.Unmap()}
	} else {
		resolved, resErr := lookupIP(ctx, "ip", host)
		if resErr != nil {
			if isProxyTimeoutErr(resErr) {
				return zaloProxyTestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), ErrorCode: proxyErrTimeout, Error: "Proxy DNS lookup timed out"}
			}
			return zaloProxyTestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), ErrorCode: "dns_failed", Error: "Failed to resolve proxy hostname"}
		}
		if len(resolved) == 0 {
			return zaloProxyTestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), ErrorCode: "dns_failed", Error: "Proxy hostname returned no IP addresses"}
		}
		var v4, v6 []netip.Addr
		for _, ip := range resolved {
			if netguard.IsDisallowedAddr(ip) {
				return zaloProxyTestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), ErrorCode: proxyErrDisallowedHost, Error: "Proxy host resolved to a disallowed IP address"}
			}
			unmapped := ip.Unmap()
			if unmapped.Is4() {
				v4 = append(v4, unmapped)
			} else {
				v6 = append(v6, unmapped)
			}
		}
		addrs = make([]netip.Addr, 0, len(v4)+len(v6))
		addrs = append(addrs, v4...)
		addrs = append(addrs, v6...)
	}

	var (
		conn    net.Conn
		dialErr error
	)
	for _, ip := range addrs {
		conn, dialErr = dialAddr(ctx, "tcp", net.JoinHostPort(ip.String(), port))
		if dialErr == nil {
			break
		}
	}
	if dialErr != nil {
		code := "connect_failed"
		if isProxyTimeoutErr(dialErr) {
			code = proxyErrTimeout
		}
		return zaloProxyTestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), ErrorCode: code, Error: "Failed to connect to proxy"}
	}
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	if scheme == schemeHTTPS {
		proxyTLS := tls.Client(conn, &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
			RootCAs:    rootCAs,
		})
		if err := proxyTLS.HandshakeContext(ctx); err != nil {
			code := "tls_failed"
			if isProxyTimeoutErr(err) {
				code = proxyErrTimeout
			}
			return zaloProxyTestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), ErrorCode: code, Error: "Proxy TLS handshake failed"}
		}
		conn = proxyTLS
	}

	targetAddr := net.JoinHostPort(targetHost, targetPort)
	var tunnelErr error
	if scheme == schemeHTTP || scheme == schemeHTTPS {
		conn, tunnelErr = dialHTTPConnectTunnel(ctx, conn, targetAddr, parsed.User)
	} else {
		tunnelErr = dialSOCKS5ConnectTunnel(conn, targetHost, targetPort, parsed.User)
	}
	if tunnelErr != nil {
		code := "connect_failed"
		msg := "Proxy tunnel failed"
		switch {
		case errors.Is(tunnelErr, errProxyAuthFailed):
			code = "proxy_auth_failed"
			msg = "Proxy authentication failed"
		case isProxyTimeoutErr(tunnelErr):
			code = proxyErrTimeout
			msg = "Proxy tunnel timed out"
		}
		return zaloProxyTestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), ErrorCode: code, Error: msg}
	}

	targetTLS := tls.Client(conn, &tls.Config{
		ServerName: targetHost,
		MinVersion: tls.VersionTLS12,
		RootCAs:    rootCAs,
	})
	if err := targetTLS.HandshakeContext(ctx); err != nil {
		code := "tls_failed"
		if isProxyTimeoutErr(err) {
			code = proxyErrTimeout
		}
		return zaloProxyTestResult{OK: false, LatencyMs: time.Since(start).Milliseconds(), ErrorCode: code, Error: "Target TLS handshake through proxy failed"}
	}
	_ = targetTLS.Close()
	conn = nil

	return zaloProxyTestResult{
		OK:        true,
		LatencyMs: time.Since(start).Milliseconds(),
	}
}

func dialHTTPConnectTunnel(ctx context.Context, conn net.Conn, targetAddr string, user *url.Userinfo) (net.Conn, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodConnect, "http://"+targetAddr, nil)
	if err != nil {
		return nil, err
	}
	req.Host = targetAddr
	var sb strings.Builder
	sb.WriteString("CONNECT ")
	sb.WriteString(targetAddr)
	sb.WriteString(" HTTP/1.1\r\nHost: ")
	sb.WriteString(targetAddr)
	sb.WriteString("\r\n")
	if user != nil {
		pw, _ := user.Password()
		creds := base64.StdEncoding.EncodeToString([]byte(user.Username() + ":" + pw))
		sb.WriteString("Proxy-Authorization: Basic ")
		sb.WriteString(creds)
		sb.WriteString("\r\n")
	}
	sb.WriteString("\r\n")
	if _, err := io.WriteString(conn, sb.String()); err != nil {
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusProxyAuthRequired {
		return nil, errProxyAuthFailed
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New("proxy CONNECT rejected")
	}
	if br.Buffered() > 0 {
		return &bufferedProxyConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

func dialSOCKS5ConnectTunnel(conn net.Conn, targetHost, targetPort string, user *url.Userinfo) error {
	portNum, err := strconv.Atoi(targetPort)
	if err != nil || portNum < 1 || portNum > 65535 {
		return errors.New("invalid target port")
	}
	if len(targetHost) == 0 || len(targetHost) > 255 {
		return errors.New("invalid target host")
	}

	greeting := []byte{0x05, 0x01, 0x00}
	if user != nil {
		greeting = []byte{0x05, 0x02, 0x00, 0x02}
	}
	if _, err := conn.Write(greeting); err != nil {
		return err
	}
	var methodResp [2]byte
	if _, err := io.ReadFull(conn, methodResp[:]); err != nil {
		return err
	}
	if methodResp[0] != 0x05 {
		return errors.New("invalid SOCKS5 greeting version")
	}
	switch methodResp[1] {
	case 0x00:
	case 0x02:
		if user == nil {
			return errProxyAuthFailed
		}
		uname := user.Username()
		pw, _ := user.Password()
		if len(uname) > 255 || len(pw) > 255 {
			return errProxyAuthFailed
		}
		authBuf := make([]byte, 0, 3+len(uname)+len(pw))
		authBuf = append(authBuf, 0x01, byte(len(uname))) // #nosec G115 -- uname length validated <= 255 above
		authBuf = append(authBuf, uname...)
		authBuf = append(authBuf, byte(len(pw))) // #nosec G115 -- pw length validated <= 255 above
		authBuf = append(authBuf, pw...)
		if _, err := conn.Write(authBuf); err != nil {
			return err
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			return err
		}
		if authResp[1] != 0x00 {
			return errProxyAuthFailed
		}
	default:
		return errProxyAuthFailed
	}

	reqBuf := make([]byte, 0, 7+len(targetHost))
	reqBuf = append(reqBuf, 0x05, 0x01, 0x00, 0x03, byte(len(targetHost))) // #nosec G115 -- targetHost length validated <= 255 above
	reqBuf = append(reqBuf, targetHost...)
	reqBuf = binary.BigEndian.AppendUint16(reqBuf, uint16(portNum)) // #nosec G115 -- validated 1..65535
	if _, err := conn.Write(reqBuf); err != nil {
		return err
	}

	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return err
	}
	if hdr[0] != 0x05 {
		return errors.New("invalid SOCKS5 reply version")
	}
	var addrLen int
	switch hdr[3] {
	case 0x01:
		addrLen = 4
	case 0x04:
		addrLen = 16
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return err
		}
		addrLen = int(l[0])
	default:
		return errors.New("invalid SOCKS5 address type")
	}
	drain := make([]byte, addrLen+2)
	if _, err := io.ReadFull(conn, drain); err != nil {
		return err
	}
	if hdr[1] != 0x00 {
		return errors.New("SOCKS5 CONNECT rejected")
	}
	return nil
}

func isProxyTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func (s *Server) handleDeleteZaloAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.zaloMgr.DeleteAccount(r.Context(), id); err != nil {
		if errors.Is(err, zalo.ErrAccountNotFound) {
			writeError(w, http.StatusNotFound, "account_not_found", err.Error())
			return
		}
		s.writeInternalError(w, "account_delete_failed", "Failed to delete Zalo account", err)
		return
	}
	s.uploadMu.Lock()
	delete(s.uploadSlots, id)
	s.uploadMu.Unlock()
	s.invalidateAccountExistsCache(id)
	s.ClearAccountSocialNegativeCache(id)
	s.recordAudit(r.Context(), "zalo.account_deleted", id, "Deleted Personal Zalo account "+id)
	w.WriteHeader(http.StatusNoContent)
}

const (
	syncJobTimeout        = 2 * time.Minute
	syncHistoryJobTimeout = 4 * time.Minute
	syncModeDirectory     = "sync"
	syncModeHistory       = "history"
)

func (s *Server) broadcastSyncProgress(accountID, mode, phase string, done bool, extra map[string]any) {
	if s.wsHub == nil {
		return
	}
	payload := map[string]any{
		keyAccountID: accountID,
		keyMode:      mode,
		"phase":      phase,
		"done":       done,
	}
	maps.Copy(payload, extra)
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventSyncProgress,
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload:   payload,
	})
}

func (s *Server) broadcastSyncBatch(accountID, mode, phase string, threadIDs []string, extra map[string]any) {
	if s.wsHub == nil {
		return
	}
	if threadIDs == nil {
		threadIDs = []string{}
	}
	payload := map[string]any{
		keyAccountID: accountID,
		keyMode:      mode,
		"phase":      phase,
		"thread_ids": threadIDs,
	}
	maps.Copy(payload, extra)
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventSyncBatch,
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload:   payload,
	})
}

func (s *Server) tryStartSyncJob(accountID, mode string) (started bool, existingMode string) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if cur, busy := s.syncInFlight[accountID]; busy {
		return false, cur
	}
	s.syncInFlight[accountID] = mode
	return true, mode
}

func (s *Server) finishSyncJob(accountID string) {
	s.syncMu.Lock()
	delete(s.syncInFlight, accountID)
	s.syncMu.Unlock()
}

func (s *Server) checkAccountReadyForAsyncSync(ctx context.Context, accountID string) (int, string, string) {
	if !s.accountExists(ctx, accountID) {
		return http.StatusNotFound, "account_not_found", "Zalo account not found"
	}
	var status string
	_ = s.db.SQL().QueryRowContext(ctx, `SELECT status FROM zalo_accounts WHERE id = ?`, accountID).Scan(&status)
	if status != "" && status != string(zalo.StatusConnected) {
		return http.StatusConflict, "account_not_connected", zalo.ErrAccountNotConnected.Error()
	}
	return 0, "", ""
}

func safeAsyncSyncErrorMessage(err error) string {
	switch {
	case errors.Is(err, zalo.ErrAccountNotFound):
		return zalo.ErrAccountNotFound.Error()
	case errors.Is(err, zalo.ErrAccountNotConnected):
		return zalo.ErrAccountNotConnected.Error()
	case errors.Is(err, antiban.ErrCircuitOpen),
		errors.Is(err, antiban.ErrHourlyQuotaExceeded),
		errors.Is(err, antiban.ErrDestructiveQuotaExceeded):
		return err.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "Zalo synchronization timed out"
	case errors.Is(err, context.Canceled):
		return "Zalo synchronization canceled"
	default:
		return "Zalo synchronization failed"
	}
}

func (s *Server) runAsyncAccountSync(bgCtx context.Context, accountID string) {
	defer s.finishSyncJob(accountID)
	ctx, cancel := context.WithTimeout(bgCtx, syncJobTimeout)
	defer cancel()

	s.resetHydrationCooldown(accountID)
	if mgr, ok := s.zaloMgr.(*zalo.Manager); ok {
		mgr.ClearUnresolvedCache(accountID)
	}
	s.broadcastSyncProgress(accountID, syncModeDirectory, "directory", false, nil)

	threads, err := s.zaloMgr.SyncFriendsAndGroups(ctx, accountID)
	if err != nil {
		s.logger.Warn("async zalo sync failed", paramAccountID, accountID, "error", err)
		s.broadcastSyncProgress(accountID, syncModeDirectory, "error", true, map[string]any{
			keyError: safeAsyncSyncErrorMessage(err),
		})
		return
	}
	dirThreadIDs := make([]string, 0, len(threads))
	for _, th := range threads {
		if th.ThreadID != "" {
			dirThreadIDs = append(dirThreadIDs, th.ThreadID)
		}
		if ensureErr := s.policyEng.EnsureThreadKnown(ctx, accountID, th.ThreadID, th.ThreadType, th.Name, th.AvatarURL); ensureErr != nil {
			s.logger.Warn("failed to upsert synced thread scope", paramAccountID, accountID, keyThreadID, th.ThreadID, "error", ensureErr)
		}
	}
	// Immediately notify UI once directory is saved so Scopes & Contacts update without waiting for states/hydration.
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventScopesUpdated,
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload:   map[string]any{keyThreadsSynced: len(threads)},
	})
	s.broadcastSyncBatch(accountID, syncModeDirectory, "directory", dirThreadIDs, map[string]any{
		keyThreadsSynced: len(threads),
	})

	hydrated := 0
	if mgr, ok := s.zaloMgr.(*zalo.Manager); ok {
		s.broadcastSyncProgress(accountID, syncModeDirectory, "states", false, map[string]any{
			keyThreadsSynced: len(threads),
		})
		mgr.SyncConversationStates(ctx, accountID)
		s.broadcastSyncBatch(accountID, syncModeDirectory, "states", nil, nil)
		s.broadcastSyncProgress(accountID, syncModeDirectory, "hydrating", false, map[string]any{
			keyThreadsSynced: len(threads),
		})
		hydrated = mgr.HydrateUnnamedThreads(ctx, accountID, 120)
		s.broadcastSyncBatch(accountID, syncModeDirectory, "hydrating", nil, map[string]any{
			keyHydrated: hydrated,
		})
	}
	s.ensureSyncedConversationScopes(ctx, accountID)

	nowMs := time.Now().UTC().UnixMilli()
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventScopesUpdated,
		AccountID: accountID,
		Timestamp: nowMs,
		Payload: map[string]any{
			keyThreadsSynced: len(threads),
			keyHydrated:      hydrated,
		},
	})
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventConvUpdated,
		AccountID: accountID,
		Timestamp: nowMs,
		Payload: map[string]any{
			keyAction: syncModeDirectory,
		},
	})
	if enabled, err := s.policyEng.HasEnabledScopes(ctx, accountID); err == nil && enabled {
		if syncErr := s.zaloMgr.TriggerSyncV2(ctx, accountID); syncErr != nil {
			s.logger.Warn("failed to trigger Sync v2 after async sync", paramAccountID, accountID, "error", syncErr)
		}
	}
	s.broadcastSyncProgress(accountID, syncModeDirectory, "done", true, map[string]any{
		keyThreadsSynced: len(threads),
		keyHydrated:      hydrated,
	})
}

func (s *Server) runAsyncHistorySync(bgCtx context.Context, accountID string, mgr *zalo.Manager) {
	defer s.finishSyncJob(accountID)
	ctx, cancel := context.WithTimeout(bgCtx, syncHistoryJobTimeout)
	defer cancel()

	s.resetHydrationCooldown(accountID)
	mgr.ClearUnresolvedCache(accountID)
	s.broadcastSyncProgress(accountID, syncModeHistory, "messages", false, nil)

	res, err := mgr.SyncOldMessages(ctx, accountID)
	if err != nil {
		s.logger.Warn("async zalo history sync failed", paramAccountID, accountID, "error", err)
		s.broadcastSyncProgress(accountID, syncModeHistory, "error", true, map[string]any{
			keyError: safeAsyncSyncErrorMessage(err),
		})
		return
	}

	s.ensureSyncedConversationScopes(ctx, accountID)

	nowMs := time.Now().UTC().UnixMilli()
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventScopesUpdated,
		AccountID: accountID,
		Timestamp: nowMs,
		Payload: map[string]any{
			keyThreadsSynced:  res.ThreadsSynced,
			keyMessagesSynced: res.MessagesSynced,
		},
	})
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventConvUpdated,
		AccountID: accountID,
		Timestamp: nowMs,
		Payload: map[string]any{
			keyAction:         "sync_history",
			keyMessagesSynced: res.MessagesSynced,
		},
	})
	s.broadcastSyncProgress(accountID, syncModeHistory, "done", true, map[string]any{
		keyThreadsSynced:   res.ThreadsSynced,
		keyMessagesSynced:  res.MessagesSynced,
		"reactions_synced": res.ReactionsSynced,
		"cloud_synced":     res.CloudSynced,
	})
}

func (s *Server) runPostSyncStatesAndHydration(bgCtx context.Context, accountID string, mgr *zalo.Manager) {
	ctx, cancel := context.WithTimeout(bgCtx, syncJobTimeout)
	defer cancel()
	mgr.SyncConversationStates(ctx, accountID)
	hydrated := mgr.HydrateUnnamedThreads(ctx, accountID, 120)
	s.ensureSyncedConversationScopes(ctx, accountID)
	if hydrated > 0 && s.wsHub != nil {
		s.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      eventScopesUpdated,
			AccountID: accountID,
			Timestamp: time.Now().UTC().UnixMilli(),
			Payload:   map[string]any{keyHydrated: hydrated},
		})
	}
}

func (s *Server) handleSyncZaloAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	asyncParam := strings.TrimSpace(r.URL.Query().Get("async"))
	if asyncParam == "1" || strings.EqualFold(asyncParam, "true") {
		if st, code, msg := s.checkAccountReadyForAsyncSync(r.Context(), id); st != 0 {
			writeError(w, st, code, msg)
			return
		}
		if s.bgCtx == nil || s.bgCtx.Err() != nil {
			writeError(w, http.StatusServiceUnavailable, "server_shutting_down", "Server is shutting down")
			return
		}
		started, activeMode := s.tryStartSyncJob(id, syncModeDirectory)
		if started {
			s.bgWG.Go(func() {
				s.runAsyncAccountSync(s.bgCtx, id)
			})
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":          true,
			"async":       true,
			"started":     started,
			"in_progress": true,
			keyMode:       activeMode,
		})
		return
	}

	threads, err := s.zaloMgr.SyncFriendsAndGroups(r.Context(), id)
	if err != nil {
		s.logger.Warn("manual zalo sync failed", paramAccountID, id, "error", err)
		if errors.Is(err, zalo.ErrAccountNotFound) {
			writeError(w, http.StatusNotFound, "account_not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "sync_failed", err.Error())
		return
	}
	for _, th := range threads {
		if ensureErr := s.policyEng.EnsureThreadKnown(r.Context(), id, th.ThreadID, th.ThreadType, th.Name, th.AvatarURL); ensureErr != nil {
			s.logger.Warn("failed to upsert synced thread scope", paramAccountID, id, keyThreadID, th.ThreadID, "error", ensureErr)
		}
	}
	s.resetHydrationCooldown(id)
	if mgr, ok := s.zaloMgr.(*zalo.Manager); ok {
		mgr.ClearUnresolvedCache(id)
		if s.bgCtx != nil && s.bgCtx.Err() == nil {
			s.bgWG.Go(func() {
				s.runPostSyncStatesAndHydration(s.bgCtx, id, mgr)
			})
		}
	}
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventScopesUpdated,
		AccountID: id,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			keyThreadsSynced: len(threads),
		},
	})
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventConvUpdated,
		AccountID: id,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			keyAction: syncModeDirectory,
		},
	})
	if enabled, err := s.policyEng.HasEnabledScopes(r.Context(), id); err == nil && enabled {
		if syncErr := s.zaloMgr.TriggerSyncV2(r.Context(), id); syncErr != nil {
			s.logger.Warn("failed to trigger Sync v2 after manual sync", paramAccountID, id, "error", syncErr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		keyThreadsSynced: len(threads),
	})
}

func (s *Server) ensureSyncedConversationScopes(ctx context.Context, accountID string) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT zc.thread_id,
		       CASE WHEN zg.group_id IS NOT NULL THEN 'group' ELSE zc.thread_type END,
		       COALESCE(
		           NULLIF(NULLIF(NULLIF(TRIM(zg.name), ''), zc.thread_id), 'Group ' || zc.thread_id),
		           NULLIF(NULLIF(TRIM(zct.alias), ''), zc.thread_id),
		           NULLIF(NULLIF(TRIM(zct.display_name), ''), zc.thread_id),
		           NULLIF(NULLIF(TRIM(zct.zalo_name), ''), zc.thread_id),
		           NULLIF(NULLIF(TRIM(zc.display_name), ''), zc.thread_id),
		           ''
		       ),
		       COALESCE(NULLIF(zg.avatar_url, ''), NULLIF(zct.avatar_url, ''), zc.avatar_url, ''),
		       zc.last_msg_at,
		       zc.is_my_cloud
		FROM zalo_conversations zc
		LEFT JOIN zalo_groups zg ON zg.account_id = zc.account_id AND zg.group_id = zc.thread_id
		LEFT JOIN zalo_contacts zct ON zct.account_id = zc.account_id AND zct.user_id = zc.thread_id AND zg.group_id IS NULL AND zc.thread_type = 'user'
		WHERE zc.account_id = ? AND zc.is_hidden = 0
		ORDER BY zc.last_msg_at DESC, zc.updated_at DESC
		LIMIT 500
	`, accountID)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			tid, tt, name, avatar string
			lastMsgAt             int64
			isMyCloud             int
		)
		if rows.Scan(&tid, &tt, &name, &avatar, &lastMsgAt, &isMyCloud) == nil && tid != "" {
			// Skip dead zero-activity stub rows (e.g. archived/muted deleted accounts) that have no resolvable name.
			if strings.TrimSpace(name) == "" && lastMsgAt == 0 && isMyCloud == 0 {
				continue
			}
			_ = s.policyEng.EnsureThreadKnown(ctx, accountID, tid, tt, name, avatar)
		}
	}
}

func (s *Server) handleSyncZaloHistory(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	mgr, ok := s.zaloMgr.(*zalo.Manager)
	if !ok {
		writeError(w, http.StatusNotImplemented, "not_implemented", "Historical sync unavailable")
		return
	}

	asyncParam := strings.TrimSpace(r.URL.Query().Get("async"))
	if asyncParam == "1" || strings.EqualFold(asyncParam, "true") {
		if st, code, msg := s.checkAccountReadyForAsyncSync(r.Context(), id); st != 0 {
			writeError(w, st, code, msg)
			return
		}
		if s.bgCtx == nil || s.bgCtx.Err() != nil {
			writeError(w, http.StatusServiceUnavailable, "server_shutting_down", "Server is shutting down")
			return
		}
		started, activeMode := s.tryStartSyncJob(id, syncModeHistory)
		if started {
			s.bgWG.Go(func() {
				s.runAsyncHistorySync(s.bgCtx, id, mgr)
			})
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":          true,
			"async":       true,
			"started":     started,
			"in_progress": true,
			keyMode:       activeMode,
		})
		return
	}

	s.resetHydrationCooldown(id)
	mgr.ClearUnresolvedCache(id)
	res, err := mgr.SyncOldMessages(r.Context(), id)
	if err != nil {
		s.logger.Warn("manual zalo history sync failed", paramAccountID, id, "error", err)
		s.writeZaloDomainError(w, "sync_history_failed", err)
		return
	}

	// Ensure newly discovered historical threads exist in thread_policies (defaulting to ignore).
	s.ensureSyncedConversationScopes(r.Context(), id)

	nowMs := time.Now().UTC().UnixMilli()
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventScopesUpdated,
		AccountID: id,
		Timestamp: nowMs,
		Payload: map[string]any{
			keyThreadsSynced:  res.ThreadsSynced,
			keyMessagesSynced: res.MessagesSynced,
		},
	})
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventConvUpdated,
		AccountID: id,
		Timestamp: nowMs,
		Payload: map[string]any{
			keyAction:         "sync_history",
			keyMessagesSynced: res.MessagesSynced,
		},
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		keyThreadsSynced:   res.ThreadsSynced,
		keyMessagesSynced:  res.MessagesSynced,
		"reactions_synced": res.ReactionsSynced,
		"cloud_synced":     res.CloudSynced,
	})
}

// --- Official Zalo Bot handlers ---

func (s *Server) handleListBots(w http.ResponseWriter, r *http.Request) {
	if s.botMgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{"bots": []zalobot.BotDTO{}})
		return
	}
	bots, err := s.botMgr.ListBots(r.Context())
	if err != nil {
		s.writeInternalError(w, "bots_list_failed", "Failed to load Zalo bots", err)
		return
	}
	if bots == nil {
		bots = []zalobot.BotDTO{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"bots": bots})
}

func (s *Server) handleCreateBot(w http.ResponseWriter, r *http.Request) {
	if s.botMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "bot_unavailable", "Zalo Bot manager unavailable")
		return
	}
	var req zalobot.CreateBotRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	bot, err := s.botMgr.CreateBot(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bot_create_failed", err.Error())
		return
	}
	s.recordAudit(r.Context(), "zalobot.created", "", "Registered Official Zalo Bot "+bot.Label)
	writeJSON(w, http.StatusCreated, map[string]any{"bot": bot})
}

func (s *Server) handleUpdateBot(w http.ResponseWriter, r *http.Request) {
	if s.botMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "bot_unavailable", "Zalo Bot manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req zalobot.UpdateBotRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	bot, err := s.botMgr.UpdateBot(r.Context(), id, req)
	if err != nil {
		if errors.Is(err, zalobot.ErrBotNotFound) {
			writeError(w, http.StatusNotFound, "bot_not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "bot_update_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bot": bot})
}

func (s *Server) handleDeleteBot(w http.ResponseWriter, r *http.Request) {
	if s.botMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "bot_unavailable", "Zalo Bot manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.botMgr.DeleteBot(r.Context(), id); err != nil {
		if errors.Is(err, zalobot.ErrBotNotFound) {
			writeError(w, http.StatusNotFound, "bot_not_found", err.Error())
			return
		}
		s.writeInternalError(w, "bot_delete_failed", "Failed to delete Zalo bot", err)
		return
	}
	s.recordAudit(r.Context(), "zalobot.deleted", "", "Deleted Official Zalo Bot "+id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestBotWebhook(w http.ResponseWriter, r *http.Request) {
	if s.botMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "bot_unavailable", "Zalo Bot manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	res, err := s.botMgr.TestBotWebhook(r.Context(), id)
	if err != nil {
		if errors.Is(err, zalobot.ErrBotNotFound) {
			writeError(w, http.StatusNotFound, "bot_not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "webhook_test_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) saveQRSession(accountID string, qr zalo.QRSession) {
	s.qrMu.Lock()
	defer s.qrMu.Unlock()
	if len(s.qrSessions) > 128 {
		now := time.Now().Unix()
		for k, v := range s.qrSessions {
			if v.ExpiresAt > 0 && v.ExpiresAt < now {
				delete(s.qrSessions, k)
			}
		}
	}
	prev := s.qrSessions[qr.SessionID]
	pngData := qr.QRPNGData
	if pngData == "" {
		pngData = prev.QRPNGData
	}
	displayName := qr.DisplayName
	if displayName == "" {
		displayName = prev.DisplayName
	}
	avatarURL := qr.AvatarURL
	if avatarURL == "" {
		avatarURL = prev.AvatarURL
	}
	s.qrSessions[qr.SessionID] = qrSessionState{
		AccountID:    accountID,
		SessionID:    qr.SessionID,
		QRPNGData:    pngData,
		Status:       qr.Status,
		ExpiresAt:    qr.ExpiresAt,
		DisplayName:  displayName,
		AvatarURL:    avatarURL,
		ErrorMessage: qr.ErrorMessage,
	}
}

func (s *Server) watchQRUpdates(ctx context.Context, accountID, sessionID string, qrCh <-chan zalo.QRSession) {
	for {
		select {
		case <-ctx.Done():
			return
		case u, ok := <-qrCh:
			if !ok {
				return
			}
			if u.SessionID == "" {
				u.SessionID = sessionID
			}
			s.saveQRSession(accountID, u)
			s.qrMu.RLock()
			saved := s.qrSessions[u.SessionID]
			s.qrMu.RUnlock()

			s.wsHub.Broadcast(ai.RealtimeEvent{
				Type:      "zalo.qr_update",
				AccountID: accountID,
				Timestamp: time.Now().UTC().UnixMilli(),
				Payload: map[string]any{
					keyAccountID:    accountID,
					"session_id":    saved.SessionID,
					"qr_png_data":   saved.QRPNGData,
					keyStatus:       saved.Status,
					"expires_at":    saved.ExpiresAt,
					keyDisplayName:  saved.DisplayName,
					keyAvatarURL:    s.signMediaURL(accountID, saved.AvatarURL, false),
					"error_message": saved.ErrorMessage,
				},
			})
			switch saved.Status {
			case "confirmed":
				s.ClearAccountSocialNegativeCache(accountID)
				s.wsHub.Broadcast(ai.RealtimeEvent{
					Type:      "zalo.account_status",
					AccountID: accountID,
					Timestamp: time.Now().UTC().UnixMilli(),
					Payload: map[string]any{
						keyStatus: "connecting",
					},
				})
			case "expired", "declined", keyError:
				s.wsHub.Broadcast(ai.RealtimeEvent{
					Type:      "zalo.account_status",
					AccountID: accountID,
					Timestamp: time.Now().UTC().UnixMilli(),
					Payload: map[string]any{
						keyStatus: keyError,
					},
				})
			}
		}
	}
}
