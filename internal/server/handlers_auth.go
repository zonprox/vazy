package server

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"uuid"

	"vazy/internal/ai"
	"vazy/internal/auth"
)

func newUUIDv7() string {
	return uuid.NewV7().String()
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	rawToken := s.readSessionToken(r)
	status, err := s.auth.Status(r.Context(), rawToken, r.UserAgent())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "auth_status_failed", "Failed to determine auth status")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		auth.AuthStatus
		AllowMicRecording bool `json:"allow_mic_recording"`
	}{
		AuthStatus:        status,
		AllowMicRecording: s.cfg.AllowMicRecording,
	})
}

func (s *Server) handleSetupAdmin(w http.ResponseWriter, r *http.Request) {
	// Permanently fail closed once initialized.
	initialized, err := s.auth.IsInitialized(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "setup_failed", "Database check failed")
		return
	}
	if initialized {
		writeError(w, http.StatusForbidden, "setup_closed", "Admin account is already initialized")
		return
	}

	var req struct {
		Username        string `json:"username"`
		Password        string `json:"password"`
		DisplayName     string `json:"display_name"`
		PreferredLocale string `json:"preferred_locale"`
		SetupCode       string `json:"setup_code"`
		TurnstileToken  string `json:"turnstile_token"`
	}
	if err := decodeLimitedJSONBody(w, r, maxAuthJSONBodyBytes, 10*time.Second, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	res, err := s.auth.SetupAdmin(r.Context(), auth.SetupRequest{
		Username:        req.Username,
		Password:        req.Password,
		DisplayName:     req.DisplayName,
		PreferredLocale: req.PreferredLocale,
		SetupCode:       req.SetupCode,
		TurnstileToken:  req.TurnstileToken,
		ClientIP:        auth.ClientIP(r, s.cfg.TrustCFHeaders),
		UserAgent:       r.UserAgent(),
	})
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrAlreadyInitialized):
			// Lost a concurrent BEGIN IMMEDIATE race -> 409 Conflict.
			writeError(w, http.StatusConflict, "already_initialized", "Concurrent admin setup already completed")
		case errors.Is(err, auth.ErrInvalidInput):
			writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
		case errors.Is(err, auth.ErrInvalidSetupCode):
			writeError(w, http.StatusForbidden, "invalid_setup_code", "Invalid setup code")
		case errors.Is(err, auth.ErrTurnstileFailed):
			writeError(w, http.StatusForbidden, "turnstile_failed", "Turnstile verification failed")
		case errors.Is(err, auth.ErrRateLimited):
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many setup attempts")
		default:
			writeError(w, http.StatusInternalServerError, "setup_failed", "Failed to create admin account")
		}
		return
	}

	s.setSessionCookie(w, r, res.Token, res.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{
		adminActor: res.Admin,
		"csrf_ok":  true,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username       string `json:"username"`
		Password       string `json:"password"`
		TurnstileToken string `json:"turnstile_token"`
	}
	if err := decodeLimitedJSONBody(w, r, maxAuthJSONBodyBytes, 10*time.Second, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	priorToken := s.readSessionToken(r)
	res, err := s.auth.Login(r.Context(), auth.LoginRequest{
		Username:       req.Username,
		Password:       req.Password,
		TurnstileToken: req.TurnstileToken,
		PriorToken:     priorToken,
		ClientIP:       auth.ClientIP(r, s.cfg.TrustCFHeaders),
		UserAgent:      r.UserAgent(),
	})
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "Invalid username or password")
		case errors.Is(err, auth.ErrTurnstileFailed):
			writeError(w, http.StatusForbidden, "turnstile_failed", "Turnstile verification failed")
		case errors.Is(err, auth.ErrRateLimited):
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many login attempts")
		default:
			writeError(w, http.StatusInternalServerError, "login_failed", "Authentication failed")
		}
		return
	}

	if priorToken != "" {
		s.wsHub.DisconnectSession(auth.SessionHash(priorToken))
	}
	s.setSessionCookie(w, r, res.Token, res.ExpiresAt)
	writeJSON(w, http.StatusOK, map[string]any{
		adminActor: res.Admin,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	rawToken := s.readSessionToken(r)
	sessionHash := auth.SessionHash(rawToken)
	err := s.auth.Logout(r.Context(), rawToken)
	s.wsHub.DisconnectSession(sessionHash)
	s.clearSessionCookies(w, r)
	w.Header().Set("Clear-Site-Data", `"cookies", "storage", "cache"`)
	if err != nil {
		s.logger.Error("logout session revocation failed", "error", err)
		writeError(w, http.StatusInternalServerError, "logout_failed", "Failed to sign out")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	res, err := s.auth.ChangePassword(r.Context(), req.CurrentPassword, req.NewPassword, r.UserAgent())
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidInput):
			writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "Current password is incorrect")
		case errors.Is(err, auth.ErrRateLimited):
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many concurrent password verification requests")
		default:
			writeError(w, http.StatusInternalServerError, "password_change_failed", "Failed to update password")
		}
		return
	}

	s.wsHub.DisconnectAll()
	s.setSessionCookie(w, r, res.Token, res.ExpiresAt)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUpdateLocale(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PreferredLocale string `json:"preferred_locale"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	locale, err := s.auth.UpdateLocale(r.Context(), req.PreferredLocale)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidInput) {
			writeError(w, http.StatusBadRequest, "invalid_locale", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "locale_update_failed", "Failed to update locale")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"preferred_locale": locale})
}

func (s *Server) handleListAIProviders(w http.ResponseWriter, r *http.Request) {
	providers, err := s.registry.ListProviders(r.Context())
	if err != nil {
		s.writeInternalError(w, "ai_list_failed", "Failed to list AI providers", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": providers})
}

func (s *Server) handleCreateAIProvider(w http.ResponseWriter, r *http.Request) {
	var req ai.ProviderCreateInput
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	created, err := s.registry.CreateOpenAICompatibleProvider(r.Context(), req)
	if err != nil {
		if errors.Is(err, ai.ErrInvalidProvider) {
			writeError(w, http.StatusBadRequest, "ai_create_failed", err.Error())
			return
		}
		s.writeInternalError(w, "ai_create_failed", "Failed to create AI provider", err)
		return
	}
	s.recordAudit(r.Context(), "settings.ai_created", "", "Added custom AI provider "+created.DisplayName)
	writeJSON(w, http.StatusCreated, map[string]any{"provider": created})
}

func (s *Server) handleUpdateAIProvider(w http.ResponseWriter, r *http.Request) {
	providerID := strings.TrimSpace(r.PathValue("provider_id"))
	var req ai.ProviderUpdateInput
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := s.registry.UpdateProvider(r.Context(), providerID, req)
	if err != nil {
		switch {
		case errors.Is(err, ai.ErrProviderNotFound):
			writeError(w, http.StatusNotFound, "provider_not_found", "Unknown AI provider")
		case errors.Is(err, ai.ErrInvalidProvider):
			writeError(w, http.StatusBadRequest, "ai_update_failed", err.Error())
		default:
			s.writeInternalError(w, "ai_update_failed", "Failed to update AI provider", err)
		}
		return
	}
	s.recordAudit(r.Context(), "settings.ai_updated", "", "Updated AI provider "+updated.DisplayName)
	writeJSON(w, http.StatusOK, map[string]any{"provider": updated})
}

func (s *Server) handleDeleteAIProvider(w http.ResponseWriter, r *http.Request) {
	providerID := strings.TrimSpace(r.PathValue("provider_id"))
	if err := s.registry.DeleteProvider(r.Context(), providerID); err != nil {
		switch {
		case errors.Is(err, ai.ErrProviderNotFound):
			writeError(w, http.StatusNotFound, "provider_not_found", "Unknown AI provider")
		case errors.Is(err, ai.ErrBuiltinProvider):
			writeError(w, http.StatusBadRequest, "builtin_provider", "Built-in AI providers cannot be deleted")
		default:
			s.writeInternalError(w, "ai_delete_failed", "Failed to delete AI provider", err)
		}
		return
	}
	s.recordAudit(r.Context(), "settings.ai_deleted", "", "Deleted custom AI provider "+providerID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleFetchAIProviderModels(w http.ResponseWriter, r *http.Request) {
	var req ai.ProviderProbeInput
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.registry.FetchProviderModels(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, ai.ErrProviderNotFound):
			writeError(w, http.StatusNotFound, "provider_not_found", "Unknown AI provider")
		case errors.Is(err, ai.ErrInvalidProvider):
			writeError(w, http.StatusBadRequest, "ai_models_invalid", err.Error())
		default:
			s.writeInternalError(w, "ai_models_failed", "Failed to fetch AI models", err)
		}
		return
	}
	if !res.OK {
		s.logger.Warn("ai provider model fetch failed", "provider_type", res.ProviderType, "endpoint", res.Endpoint, "latency_ms", res.LatencyMs, "error", res.Error)
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTestAIProvider(w http.ResponseWriter, r *http.Request) {
	var req ai.ProviderProbeInput
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.registry.TestProviderConnection(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, ai.ErrProviderNotFound):
			writeError(w, http.StatusNotFound, "provider_not_found", "Unknown AI provider")
		case errors.Is(err, ai.ErrInvalidProvider):
			writeError(w, http.StatusBadRequest, "ai_test_invalid", err.Error())
		default:
			s.writeInternalError(w, "ai_test_failed", "Failed to test AI provider connection", err)
		}
		return
	}
	if !res.OK {
		s.logger.Warn("ai provider connection test failed", "provider_type", res.ProviderType, "endpoint", res.Endpoint, "model", res.Model, "latency_ms", res.LatencyMs, "error", res.Message)
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.SQL().QueryContext(r.Context(), `
		SELECT id, event_type, account_id, actor, summary, created_at
		FROM audit_logs
		ORDER BY created_at DESC
		LIMIT 200
	`)
	if err != nil {
		s.writeInternalError(w, "audit_list_failed", "Failed to load audit logs", err)
		return
	}
	defer func() { _ = rows.Close() }()

	type auditDTO struct {
		ID        string  `json:"id"`
		EventType string  `json:"event_type"`
		AccountID *string `json:"account_id"`
		Actor     string  `json:"actor"`
		Summary   string  `json:"summary"`
		CreatedAt int64   `json:"created_at"`
	}
	logs := make([]auditDTO, 0)
	for rows.Next() {
		var item auditDTO
		var acct *string
		if err := rows.Scan(&item.ID, &item.EventType, &acct, &item.Actor, &item.Summary, &item.CreatedAt); err != nil {
			s.writeInternalError(w, "audit_scan_failed", "Failed to load audit logs", err)
			return
		}
		item.AccountID = acct
		logs = append(logs, item)
	}
	if err := rows.Err(); err != nil {
		s.writeInternalError(w, "audit_list_failed", "Failed to load audit logs", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}
