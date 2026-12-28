package server

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/zalo"
	"vazy/internal/zalo/antiban"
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
	if mgr, ok := s.zaloMgr.(*zalo.Manager); ok {
		accounts, err := mgr.ListAccounts(r.Context())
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
		writeJSON(w, http.StatusOK, map[string]any{keyAccount: s.signAccountDTO(dto)})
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
	s.uploadMu.Lock()
	delete(s.uploadSlots, id)
	s.uploadMu.Unlock()
	s.invalidateAccountExistsCache(id)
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
