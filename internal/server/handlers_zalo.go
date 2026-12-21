package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

const (
	keyAccounts  = "accounts"
	keyAccount   = "account"
	keyAccountID = "account_id"
	keyStatus    = "status"
	keyError     = "error"
)

func (s *Server) handleListZaloAccounts(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{keyAccounts: []zalo.AccountDTO{}})
		return
	}
	if mgr, ok := s.zaloMgr.(*zalo.Manager); ok {
		accounts, err := mgr.ListAccounts(r.Context())
		if err != nil {
			s.writeInternalError(w, "accounts_list_failed", "Failed to load Zalo accounts", err)
			return
		}
		if accounts == nil {
			accounts = []zalo.AccountDTO{}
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
		writeJSON(w, http.StatusCreated, map[string]any{keyAccount: dto})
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
	if err := s.zaloMgr.ReconnectAccount(r.Context(), id); err != nil {
		if errors.Is(err, zalo.ErrAccountNotFound) {
			writeError(w, http.StatusNotFound, "account_not_found", err.Error())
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
		Label    *string `json:"label"`
		ColorTag *string `json:"color_tag"`
		ProxyURL *string `json:"proxy_url"`
		Enabled  *bool   `json:"enabled"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if mgr, ok := s.zaloMgr.(*zalo.Manager); ok {
		dto, err := mgr.UpdateAccountMetadata(r.Context(), id, req.Label, req.ColorTag, req.ProxyURL, req.Enabled)
		if err != nil {
			if errors.Is(err, zalo.ErrAccountNotFound) {
				writeError(w, http.StatusNotFound, "account_not_found", err.Error())
				return
			}
			writeError(w, http.StatusBadRequest, "account_update_failed", err.Error())
			return
		}
		s.recordAudit(r.Context(), "zalo.account_updated", id, "Updated Personal Zalo account "+dto.Label)
		writeJSON(w, http.StatusOK, map[string]any{keyAccount: dto})
		return
	}
	writeError(w, http.StatusNotImplemented, "not_implemented", "Account update unavailable")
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
	s.recordAudit(r.Context(), "zalo.account_deleted", id, "Deleted Personal Zalo account "+id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSyncZaloAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	threads, err := s.zaloMgr.SyncFriendsAndGroups(r.Context(), id)
	if err != nil {
		s.logger.Warn("manual zalo sync failed", "account_id", id, "error", err)
		if errors.Is(err, zalo.ErrAccountNotFound) {
			writeError(w, http.StatusNotFound, "account_not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "sync_failed", err.Error())
		return
	}
	for _, th := range threads {
		if ensureErr := s.policyEng.EnsureThreadKnown(r.Context(), id, th.ThreadID, th.ThreadType, th.Name, th.AvatarURL); ensureErr != nil {
			s.logger.Warn("failed to upsert synced thread scope", "account_id", id, "thread_id", th.ThreadID, "error", ensureErr)
		}
	}
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "zalo.scopes_updated",
		AccountID: id,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			"threads_synced": len(threads),
		},
	})
	if enabled, err := s.policyEng.HasEnabledScopes(r.Context(), id); err == nil && enabled {
		if syncErr := s.zaloMgr.TriggerSyncV2(r.Context(), id); syncErr != nil {
			s.logger.Warn("failed to trigger Sync v2 after manual sync", "account_id", id, "error", syncErr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"threads_synced": len(threads),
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
					"display_name":  saved.DisplayName,
					"avatar_url":    saved.AvatarURL,
					"error_message": saved.ErrorMessage,
				},
			})
			switch saved.Status {
			case "confirmed":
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
