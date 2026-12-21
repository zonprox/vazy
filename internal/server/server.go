package server

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"vazy/internal/ai"
	"vazy/internal/approval"
	"vazy/internal/auth"
	"vazy/internal/config"
	"vazy/internal/policy"
	"vazy/internal/storage"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

const (
	sessionCookieSecureName = "__Host-vazy_session"
	sessionCookieLocalName  = "vazy_session"
	maxJSONBodyBytes        = 2 << 20  // 2 MiB
	maxMultipartBytes       = 10 << 20 // 10 MiB
)

// Dependencies groups all subsystem dependencies required by Server.
type Dependencies struct {
	Config    config.Config
	DB        *storage.DB
	Auth      *auth.Service
	ZaloMgr   zalo.AccountManager
	BotMgr    *zalobot.BotManager
	PolicyEng *policy.Engine
	Approvals *approval.Queue
	Tasks     *task.Service
	Agent     *ai.Agent
	Registry  *ai.Registry
	WSHub     *WSHub
	Logger    *slog.Logger
	StaticFS  fs.FS // Optional override; defaults to EmbeddedWebDist()
}

type qrSessionState struct {
	AccountID    string `json:"account_id"`
	SessionID    string `json:"session_id"`
	QRPNGData    string `json:"qr_png_data"`
	Status       string `json:"status"`
	ExpiresAt    int64  `json:"expires_at"`
	DisplayName  string `json:"display_name,omitempty"`
	AvatarURL    string `json:"avatar_url,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// Server exposes Vazy's REST API, WebSocket event hub, Zalo Bot webhooks, and embedded SPA.
type Server struct {
	cfg       config.Config
	db        *storage.DB
	auth      *auth.Service
	zaloMgr   zalo.AccountManager
	botMgr    *zalobot.BotManager
	policyEng *policy.Engine
	approvals *approval.Queue
	tasks     *task.Service
	agent     *ai.Agent
	registry  *ai.Registry
	wsHub     *WSHub
	logger    *slog.Logger
	headers   *HeaderPolicy
	spa       *SPAHandler
	mux       *http.ServeMux

	qrMu       sync.RWMutex
	qrSessions map[string]qrSessionState

	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

// New constructs a hardened HTTP/WS Server with strict CSP, Fetch Metadata, Origin, and session guards.
func New(deps Dependencies) (*Server, error) {
	if deps.DB == nil || deps.Auth == nil || deps.PolicyEng == nil || deps.Approvals == nil || deps.Tasks == nil || deps.Agent == nil || deps.Registry == nil {
		return nil, errors.New("server requires db, auth, policy, approvals, tasks, agent, and registry")
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	wsHub := deps.WSHub
	if wsHub == nil {
		wsHub = NewWSHub(logger)
	}

	staticFS := deps.StaticFS
	if staticFS == nil {
		sub, err := EmbeddedWebDist()
		if err != nil {
			return nil, err
		}
		staticFS = sub
	}

	indexHTML, _ := fs.ReadFile(staticFS, "index.html")
	headers := NewHeaderPolicy(deps.Config.AllowedOrigins, indexHTML)
	spa, err := NewSPAHandler(staticFS, headers)
	if err != nil {
		return nil, err
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())

	s := &Server{
		cfg:        deps.Config,
		db:         deps.DB,
		auth:       deps.Auth,
		zaloMgr:    deps.ZaloMgr,
		botMgr:     deps.BotMgr,
		policyEng:  deps.PolicyEng,
		approvals:  deps.Approvals,
		tasks:      deps.Tasks,
		agent:      deps.Agent,
		registry:   deps.Registry,
		wsHub:      wsHub,
		logger:     logger,
		headers:    headers,
		spa:        spa,
		mux:        http.NewServeMux(),
		qrSessions: make(map[string]qrSessionState),
		bgCtx:      bgCtx,
		bgCancel:   bgCancel,
	}
	s.registerRoutes()
	return s, nil
}

// Close cancels background server goroutines (e.g. QR watchers) and waits for them to exit.
func (s *Server) Close() {
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.bgWG.Wait()
}

// Handler returns the root http.Handler wrapped with global HTTPS HSTS and security routes.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isHTTPSRequest(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) registerRoutes() {
	// Health & External Webhooks (exempt from browser session & Sec-Fetch-Site)
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("POST /webhooks/zalobot/{bot_id}", s.handleZaloBotWebhook)

	// Public Auth / Bootstrap routes
	s.mux.HandleFunc("GET /api/v1/auth/status", s.publicAPI(s.handleAuthStatus))
	s.mux.HandleFunc("POST /api/v1/setup/admin", s.publicMutationAPI(s.handleSetupAdmin))
	s.mux.HandleFunc("POST /api/v1/auth/login", s.publicMutationAPI(s.handleLogin))

	// Authenticated Auth & Settings
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.authedMutationAPI(s.handleLogout))
	s.mux.HandleFunc("POST /api/v1/auth/password", s.authedMutationAPI(s.handleChangePassword))
	s.mux.HandleFunc("PATCH /api/v1/auth/locale", s.authedMutationAPI(s.handleUpdateLocale))
	s.mux.HandleFunc("GET /api/v1/settings/ai", s.authedAPI(s.handleListAIProviders))
	s.mux.HandleFunc("POST /api/v1/settings/ai", s.authedMutationAPI(s.handleCreateAIProvider))
	s.mux.HandleFunc("PUT /api/v1/settings/ai/{provider_id}", s.authedMutationAPI(s.handleUpdateAIProvider))
	s.mux.HandleFunc("DELETE /api/v1/settings/ai/{provider_id}", s.authedMutationAPI(s.handleDeleteAIProvider))
	s.mux.HandleFunc("GET /api/v1/audit-logs", s.authedAPI(s.handleListAuditLogs))

	// Connections Hub: Personal Zalo Accounts
	s.mux.HandleFunc("GET /api/v1/zalo/accounts", s.authedAPI(s.handleListZaloAccounts))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/qr", s.authedMutationAPI(s.handleStartQRLogin))
	s.mux.HandleFunc("GET /api/v1/zalo/accounts/qr/{session_id}", s.authedAPI(s.handleGetQRStatus))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/cookie", s.authedMutationAPI(s.handleImportCookie))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/reconnect", s.authedMutationAPI(s.handleReconnectZaloAccount))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/disconnect", s.authedMutationAPI(s.handleDisconnectZaloAccount))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/logout", s.authedMutationAPI(s.handleLogoutZaloAccount))
	s.mux.HandleFunc("PATCH /api/v1/zalo/accounts/{id}", s.authedMutationAPI(s.handleUpdateZaloAccount))
	s.mux.HandleFunc("DELETE /api/v1/zalo/accounts/{id}", s.authedMutationAPI(s.handleDeleteZaloAccount))
	s.mux.HandleFunc("POST /api/v1/zalo/accounts/{id}/sync", s.authedMutationAPI(s.handleSyncZaloAccount))

	// Connections Hub: Official Zalo Bots
	s.mux.HandleFunc("GET /api/v1/zalobots", s.authedAPI(s.handleListBots))
	s.mux.HandleFunc("POST /api/v1/zalobots", s.authedMutationAPI(s.handleCreateBot))
	s.mux.HandleFunc("PATCH /api/v1/zalobots/{id}", s.authedMutationAPI(s.handleUpdateBot))
	s.mux.HandleFunc("DELETE /api/v1/zalobots/{id}", s.authedMutationAPI(s.handleDeleteBot))
	s.mux.HandleFunc("POST /api/v1/zalobots/{id}/test-webhook", s.authedMutationAPI(s.handleTestBotWebhook))

	// Scopes & Personas
	s.mux.HandleFunc("GET /api/v1/scopes", s.authedAPI(s.handleListScopes))
	s.mux.HandleFunc("PUT /api/v1/scopes/{account_id}/{thread_id}", s.authedMutationAPI(s.handleUpdateScope))
	s.mux.HandleFunc("POST /api/v1/scopes/{account_id}/{thread_id}/takeover", s.authedMutationAPI(s.handleTriggerTakeover))

	// Unified Inbox
	s.mux.HandleFunc("GET /api/v1/inbox/threads", s.authedAPI(s.handleListInboxThreads))
	s.mux.HandleFunc("GET /api/v1/inbox/threads/{account_id}/{thread_id}/messages", s.authedAPI(s.handleListThreadMessages))
	s.mux.HandleFunc("POST /api/v1/inbox/threads/{account_id}/{thread_id}/messages", s.authedMutationAPI(s.handleSendThreadMessage))

	// Approval Queue
	s.mux.HandleFunc("GET /api/v1/approvals", s.authedAPI(s.handleListApprovals))
	s.mux.HandleFunc("POST /api/v1/approvals/{id}/approve", s.authedMutationAPI(s.handleApprove))
	s.mux.HandleFunc("POST /api/v1/approvals/{id}/reject", s.authedMutationAPI(s.handleReject))

	// Task Hub
	s.mux.HandleFunc("GET /api/v1/tasks", s.authedAPI(s.handleListTasks))
	s.mux.HandleFunc("POST /api/v1/tasks", s.authedMutationAPI(s.handleCreateTask))
	s.mux.HandleFunc("PATCH /api/v1/tasks/{id}", s.authedMutationAPI(s.handleUpdateTask))
	s.mux.HandleFunc("DELETE /api/v1/tasks/{id}", s.authedMutationAPI(s.handleDeleteTask))

	// Knowledge Base & Assistant Studio
	s.mux.HandleFunc("GET /api/v1/kb/documents", s.authedAPI(s.handleListKBDocuments))
	s.mux.HandleFunc("POST /api/v1/kb/documents", s.authedMultipartOrJSONAPI(s.handleCreateKBDocument))
	s.mux.HandleFunc("DELETE /api/v1/kb/documents/{id}", s.authedMutationAPI(s.handleDeleteKBDocument))
	s.mux.HandleFunc("POST /api/v1/assistant/chat", s.authedMutationAPI(s.handleAssistantChat))

	// Realtime WebSocket Event Hub
	s.mux.HandleFunc("GET /api/v1/events", s.handleEventsWS)

	// Guard unknown /api/ and /webhooks/ routes from falling through to SPA HTML
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		s.applyAPISecurityHeaders(w)
		writeError(w, http.StatusNotFound, "not_found", "API route not found")
	})
	s.mux.HandleFunc("/webhooks/", func(w http.ResponseWriter, _ *http.Request) {
		s.applyAPISecurityHeaders(w)
		writeError(w, http.StatusNotFound, "not_found", "Webhook route not found")
	})

	// Embedded SPA static assets + index.html fallback
	s.mux.Handle("/", s.spa)
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	s.headers.ApplySecurityHeaders(w, false)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleZaloBotWebhook(w http.ResponseWriter, r *http.Request) {
	s.headers.ApplySecurityHeaders(w, false)
	w.Header().Set("Cache-Control", "no-store")
	if s.botMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "bot_unavailable", "Zalo Bot manager unavailable")
		return
	}
	s.botMgr.ServeWebhook(w, r, r.PathValue("bot_id"))
}

func (s *Server) handleEventsWS(w http.ResponseWriter, r *http.Request) {
	s.headers.ApplySecurityHeaders(w, false)
	w.Header().Set("Cache-Control", "no-store")

	if !s.enforceFetchMetadata(w, r) {
		return
	}

	// Reject CSWSH BEFORE websocket.Accept: require explicit allowed Origin.
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" || !s.isOriginAllowed(r, origin) {
		writeError(w, http.StatusForbidden, "origin_rejected", "WebSocket origin not allowed")
		return
	}

	token := s.readSessionToken(r)
	verified, err := s.auth.AuthenticateSession(r.Context(), token, r.UserAgent())
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	s.wsHub.ServeWS(w, r, verified.SessionHash, verified.ExpiresAt)
}

// --- Middleware wrappers ---

func (s *Server) publicAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w)
		if !s.enforceFetchMetadata(w, r) {
			return
		}
		next(w, r)
	}
}

func (s *Server) publicMutationAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w)
		if !s.enforceMutationGuards(w, r, false) {
			return
		}
		next(w, r)
	}
}

func (s *Server) authedAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w)
		if !s.enforceFetchMetadata(w, r) {
			return
		}
		if !s.authenticateRequest(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
			return
		}
		next(w, r)
	}
}

func (s *Server) authedMutationAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w)
		if !s.enforceMutationGuards(w, r, false) {
			return
		}
		if !s.authenticateRequest(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
			return
		}
		next(w, r)
	}
}

func (s *Server) authedMultipartOrJSONAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.applyAPISecurityHeaders(w)
		if !s.enforceMutationGuards(w, r, true) {
			return
		}
		if !s.authenticateRequest(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
			return
		}
		next(w, r)
	}
}

func (s *Server) applyAPISecurityHeaders(w http.ResponseWriter) {
	s.headers.ApplySecurityHeaders(w, false)
	w.Header().Set("Cache-Control", "no-store")
}

func (s *Server) enforceFetchMetadata(w http.ResponseWriter, r *http.Request) bool {
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" {
		if !strings.EqualFold(sfs, "same-origin") && !strings.EqualFold(sfs, "none") {
			writeError(w, http.StatusForbidden, "cross_site_rejected", "Cross-site request rejected by Fetch Metadata policy")
			return false
		}
	}
	return true
}

func (s *Server) enforceMutationGuards(w http.ResponseWriter, r *http.Request, allowMultipart bool) bool {
	if !s.enforceFetchMetadata(w, r) {
		return false
	}

	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		if !s.isOriginAllowed(r, origin) {
			writeError(w, http.StatusForbidden, "origin_rejected", "Origin not in allowlist")
			return false
		}
	}

	// DELETE mutations with empty body do not require Content-Type.
	if r.Method == http.MethodDelete && r.ContentLength == 0 {
		return true
	}

	ct := strings.TrimSpace(r.Header.Get("Content-Type"))
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		writeError(w, http.StatusUnsupportedMediaType, "invalid_content_type", "Content-Type must be application/json")
		return false
	}
	if mediaType == "application/json" {
		return true
	}
	if allowMultipart && mediaType == "multipart/form-data" {
		return true
	}
	writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
	return false
}

func (s *Server) isOriginAllowed(r *http.Request, rawOrigin string) bool {
	u, err := url.Parse(strings.TrimSpace(rawOrigin))
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != schemeHTTP && scheme != schemeHTTPS {
		return false
	}
	norm := scheme + "://" + strings.ToLower(u.Host)
	if len(s.cfg.AllowedOrigins) > 0 {
		return slices.Contains(s.cfg.AllowedOrigins, norm)
	}
	reqScheme := schemeHTTP
	if s.isHTTPSRequest(r) {
		reqScheme = schemeHTTPS
	}
	return r.Host != "" && norm == reqScheme+"://"+strings.ToLower(r.Host)
}

func (s *Server) isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !s.cfg.TrustCFHeaders {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), schemeHTTPS) {
		return true
	}
	if cfVisitor := strings.TrimSpace(r.Header.Get("CF-Visitor")); cfVisitor != "" {
		var visitor struct {
			Scheme string `json:"scheme"`
		}
		if err := json.Unmarshal([]byte(cfVisitor), &visitor); err == nil && strings.EqualFold(strings.TrimSpace(visitor.Scheme), schemeHTTPS) {
			return true
		}
	}
	return false
}

func (s *Server) readSessionToken(r *http.Request) string {
	if s.isHTTPSRequest(r) {
		if c, err := r.Cookie(sessionCookieSecureName); err == nil && c.Value != "" {
			return c.Value
		}
		return ""
	}
	if c, err := r.Cookie(sessionCookieSecureName); err == nil && c.Value != "" {
		return c.Value
	}
	if c, err := r.Cookie(sessionCookieLocalName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expiresAt time.Time) {
	if s.isHTTPSRequest(r) {
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieSecureName,
			Value:    token,
			Path:     "/",
			Expires:  expiresAt,
			MaxAge:   int(time.Until(expiresAt).Seconds()),
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteStrictMode,
		})
		return
	}
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- loopback plain HTTP dev profile; HTTPS requests always receive Secure=true __Host-vazy_session
		Name:     sessionCookieLocalName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(time.Until(expiresAt).Seconds()),
		HttpOnly: true,
		Secure:   false,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearSessionCookies(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieSecureName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- clearing local HTTP session cookie; __Host- cookie above always sets Secure=true
		Name:     sessionCookieLocalName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   s.isHTTPSRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) authenticateRequest(r *http.Request) bool {
	token := s.readSessionToken(r)
	if token == "" {
		return false
	}
	_, err := s.auth.Authenticate(r.Context(), token, r.UserAgent())
	return err == nil
}

func decodeJSONBody(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxJSONBodyBytes {
		return errors.New("request body too large")
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return errors.New("empty request body")
	}
	return json.Unmarshal(body, dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":{"code":"encode_failed","message":"failed to encode response"}}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		keyError: map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

func (s *Server) writeInternalError(w http.ResponseWriter, code, clientMsg string, err error) {
	if err != nil {
		s.logger.Error(clientMsg, "code", code, "error", err)
	}
	writeError(w, http.StatusInternalServerError, code, clientMsg)
}

const adminActor = "admin"

func (s *Server) recordAudit(ctx context.Context, eventType, accountID, summary string) {
	var acctVal any
	if strings.TrimSpace(accountID) != "" {
		acctVal = strings.TrimSpace(accountID)
	}
	_, _ = s.db.SQL().ExecContext(ctx, `
		INSERT INTO audit_logs (id, admin_id, event_type, account_id, actor, summary, metadata_json, created_at)
		VALUES (?, 1, ?, ?, ?, ?, '{}', ?)
	`, newUUIDv7(), eventType, acctVal, adminActor, summary, time.Now().UTC().Unix())
	s.db.MarkDirty()
}
