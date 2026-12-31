package server

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"vazy/internal/zalo"
)

func (s *Server) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	prof, err := s.zaloMgr.FetchAccountInfo(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "profile_get_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profile": s.toProfileDTO(r.Context(), accountID, prof),
	})
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Name     string `json:"name"`
		DOB      string `json:"dob"`
		Gender   int    `json:"gender"`
		Language string `json:"language"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.UpdateProfile(r.Context(), accountID, zalo.UpdateProfileRequest{
		Name:   req.Name,
		DOB:    req.DOB,
		Gender: req.Gender,
	}); err != nil {
		s.writeZaloDomainError(w, "profile_update_failed", err)
		return
	}
	if strings.TrimSpace(req.Language) != "" {
		_ = s.zaloMgr.UpdateLang(r.Context(), accountID, strings.TrimSpace(req.Language))
	}
	prof, err := s.zaloMgr.FetchAccountInfo(r.Context(), accountID)
	if err != nil {
		prof = zalo.AccountProfile{
			DisplayName: req.Name,
			DOB:         req.DOB,
			Gender:      req.Gender,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profile": s.toProfileDTO(r.Context(), accountID, prof),
	})
}

func (s *Server) handleUpdateProfileBio(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Bio string `json:"bio"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.UpdateProfileBio(r.Context(), accountID, req.Bio); err != nil {
		s.writeZaloDomainError(w, "profile_bio_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListAvatars(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	items, err := s.zaloMgr.GetAvatarList(r.Context(), accountID, 1, 30)
	if err != nil {
		s.writeZaloDomainError(w, "avatars_list_failed", err)
		return
	}
	out := make([]map[string]any, len(items))
	for i, it := range items {
		out[i] = map[string]any{
			"photo_id":   it.PhotoID,
			keyURL:       s.signMediaURL(accountID, it.FullURL, false),
			keyThumbURL:  s.signMediaURL(accountID, it.ThumbURL, false),
			keyCreatedAt: 0,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"avatars": out})
}

func (s *Server) handleUploadAvatar(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	imgData, _, ok := s.readValidatedImageUpload(w, r)
	if !ok {
		return
	}
	if err := s.zaloMgr.ChangeAccountAvatar(r.Context(), accountID, imgData); err != nil {
		s.writeZaloDomainError(w, "avatar_upload_failed", err)
		return
	}
	var avatarURL string
	if prof, err := s.zaloMgr.FetchAccountInfo(r.Context(), accountID); err == nil {
		avatarURL = s.signMediaURL(accountID, prof.AvatarURL, false)
	}
	writeJSON(w, http.StatusOK, map[string]string{keyAvatarURL: avatarURL})
}

func (s *Server) handleReuseAvatar(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	photoID := strings.TrimSpace(r.PathValue("aid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.ReuseAvatar(r.Context(), accountID, photoID); err != nil {
		s.writeZaloDomainError(w, "avatar_reuse_failed", err)
		return
	}
	var avatarURL string
	if prof, err := s.zaloMgr.FetchAccountInfo(r.Context(), accountID); err == nil {
		avatarURL = s.signMediaURL(accountID, prof.AvatarURL, false)
	}
	writeJSON(w, http.StatusOK, map[string]string{keyAvatarURL: avatarURL})
}

func (s *Server) handleDeleteAvatar(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	photoID := strings.TrimSpace(r.PathValue("aid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.DeleteAvatar(r.Context(), accountID, photoID); err != nil {
		s.writeZaloDomainError(w, "avatar_delete_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetAccountSettings(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	st, err := s.zaloMgr.GetSettings(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "settings_get_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keySettings: toPrivacySettingsDTO(st)})
}

func (s *Server) handleUpdateAccountSettings(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		ViewBirthday             *int  `json:"view_birthday"`
		ShowOnlineStatus         *bool `json:"show_online_status"`
		DisplaySeenStatus        *bool `json:"display_seen_status"`
		AddFriendViaPhone        *bool `json:"add_friend_via_phone"`
		AddFriendViaQR           *bool `json:"add_friend_via_qr"`
		AddFriendViaGroup        *bool `json:"add_friend_via_group"`
		AddFriendViaContact      *bool `json:"add_friend_via_contact"`
		AllowMessageFromStranger *bool `json:"allow_message_from_stranger"`
		AllowCallFromStranger    *bool `json:"allow_call_from_stranger"`
		QuickSearchByPhone       *bool `json:"quick_search_by_phone"`
		ArchivedChatStatus       *bool `json:"archived_chat_status"`
		EnableQuickMessage       *bool `json:"enable_quick_message"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	cur, err := s.zaloMgr.GetSettings(r.Context(), accountID)
	if err != nil {
		cur = zalo.ZaloSettings{}
	}
	if req.ViewBirthday != nil {
		cur.ViewBirthday = *req.ViewBirthday
	}
	if req.ShowOnlineStatus != nil {
		cur.ShowOnlineStatus = boolToIntVal(*req.ShowOnlineStatus)
	}
	if req.DisplaySeenStatus != nil {
		cur.DisplaySeenStatus = boolToIntVal(*req.DisplaySeenStatus)
	}
	if req.AddFriendViaPhone != nil {
		cur.AddFriendViaPhone = boolToIntVal(*req.AddFriendViaPhone)
	}
	if req.AddFriendViaQR != nil {
		cur.AddFriendViaQR = boolToIntVal(*req.AddFriendViaQR)
	}
	if req.AddFriendViaGroup != nil {
		cur.AddFriendViaGroup = boolToIntVal(*req.AddFriendViaGroup)
	}
	if req.AddFriendViaContact != nil {
		cur.AddFriendViaContact = boolToIntVal(*req.AddFriendViaContact)
	}
	if req.AllowMessageFromStranger != nil {
		cur.AcceptStrangerMsg = boolToIntVal(*req.AllowMessageFromStranger)
	}
	if req.AllowCallFromStranger != nil {
		cur.AcceptStrangerCall = boolToIntVal(*req.AllowCallFromStranger)
	}
	if req.QuickSearchByPhone != nil {
		cur.ShowSuggestFriend = boolToIntVal(*req.QuickSearchByPhone)
	}
	if req.ArchivedChatStatus != nil {
		cur.ArchivedChatStatus = boolToIntVal(*req.ArchivedChatStatus)
	}
	if req.EnableQuickMessage != nil {
		cur.EnableQuickMessage = boolToIntVal(*req.EnableQuickMessage)
	}

	if err := s.zaloMgr.UpdateSettings(r.Context(), accountID, cur); err != nil {
		s.writeZaloDomainError(w, "settings_update_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keySettings: toPrivacySettingsDTO(cur)})
}

func (s *Server) handleSetActiveStatus(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Active bool `json:"active"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.UpdateActiveStatus(r.Context(), accountID, req.Active); err != nil {
		s.writeZaloDomainError(w, "active_status_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetZaloLanguage(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Language string `json:"language"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.UpdateLang(r.Context(), accountID, req.Language); err != nil {
		s.writeZaloDomainError(w, "language_update_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	devices, err := s.zaloMgr.GetListDevice(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "devices_list_failed", err)
		return
	}
	out := make([]map[string]any, len(devices))
	for i, d := range devices {
		out[i] = map[string]any{
			"device_id":      d.DeviceID,
			"device_name":    d.DeviceName,
			"platform":       d.Platform,
			"last_active_at": d.LastActive,
			"is_current":     d.IsCurrent,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

func (s *Server) handleLostFocus(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.LostFocus(r.Context(), accountID, "", threadTypeUser); err != nil {
		s.writeZaloDomainError(w, "lost_focus_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListQuickMessages(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	items, err := s.zaloMgr.GetQuickMessageList(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "quick_messages_failed", err)
		return
	}
	out := make([]map[string]any, len(items))
	for i, qm := range items {
		out[i] = toQuickMessageDTO(qm)
	}
	writeJSON(w, http.StatusOK, map[string]any{"quick_messages": out})
}

func (s *Server) handleCreateQuickMessage(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Keyword string         `json:"keyword"`
		Title   string         `json:"title"`
		Media   map[string]any `json:"media"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	qm, err := s.zaloMgr.AddQuickMessage(r.Context(), accountID, zalo.QuickMessageRequest{
		Keyword: req.Keyword,
		Title:   req.Title,
		Media:   req.Media,
	})
	if err != nil {
		s.writeZaloDomainError(w, "create_quick_message_failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"quick_message": toQuickMessageDTO(qm)})
}

func (s *Server) handleUpdateQuickMessage(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	qmID := strings.TrimSpace(r.PathValue("qmid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Keyword string         `json:"keyword"`
		Title   string         `json:"title"`
		Media   map[string]any `json:"media"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.UpdateQuickMessage(r.Context(), accountID, qmID, zalo.QuickMessageRequest{
		Keyword: req.Keyword,
		Title:   req.Title,
		Media:   req.Media,
	}); err != nil {
		s.writeZaloDomainError(w, "update_quick_message_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"quick_message": toQuickMessageDTO(zalo.QuickMessage{
			ID:      qmID,
			Keyword: req.Keyword,
			Title:   req.Title,
			Media:   req.Media,
		}),
	})
}

func (s *Server) handleDeleteQuickMessage(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	qmID := strings.TrimSpace(r.PathValue("qmid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.RemoveQuickMessage(r.Context(), accountID, qmID); err != nil {
		s.writeZaloDomainError(w, "delete_quick_message_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListBanks(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	banks, err := s.zaloMgr.GetListBank(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "banks_list_failed", err)
		return
	}
	accounts, _ := s.zaloMgr.GetListBankAccount(r.Context(), accountID)

	banksOut := make([]map[string]any, len(banks))
	for i, b := range banks {
		banksOut[i] = map[string]any{
			keyBin:       b.BIN,
			"code":       b.Code,
			keyName:      b.Name,
			"short_name": b.ShortName,
			"logo_url":   s.signMediaURL(accountID, b.LogoURL, false),
		}
	}
	acctsOut := make([]map[string]any, len(accounts))
	for i, a := range accounts {
		acctsOut[i] = map[string]any{
			"id":          a.ID,
			keyBin:        a.BIN,
			"bank_name":   a.BankName,
			keyBankNumber: a.BankNumber,
			keyHolderName: a.HolderName,
			"is_default":  a.IsDefault,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"banks":    banksOut,
		"accounts": acctsOut,
	})
}

func (s *Server) handleCreateBankAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		BIN        string `json:"bin"`
		BankName   string `json:"bank_name"`
		BankNumber string `json:"bank_number"`
		HolderName string `json:"holder_name"`
		IsDefault  bool   `json:"is_default"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	acc, err := s.zaloMgr.CreateBankAccount(r.Context(), accountID, zalo.BankAccountRequest{
		BIN:        req.BIN,
		BankName:   req.BankName,
		BankNumber: req.BankNumber,
		HolderName: req.HolderName,
		IsDefault:  req.IsDefault,
	})
	if err != nil {
		s.writeZaloDomainError(w, "create_bank_account_failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"bank_account": acc})
}

func (s *Server) handleUpdateBankAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	baID := strings.TrimSpace(r.PathValue("baid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		BIN        *string `json:"bin"`
		BankName   *string `json:"bank_name"`
		BankNumber *string `json:"bank_number"`
		HolderName *string `json:"holder_name"`
		IsDefault  *bool   `json:"is_default"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var existing zalo.BankAccount
	foundExisting := false
	needExisting := req.BIN == nil || req.BankName == nil || req.BankNumber == nil || req.HolderName == nil || req.IsDefault == nil
	if needExisting {
		if s.db != nil {
			var isDefInt int
			if err := s.db.SQL().QueryRowContext(
				r.Context(),
				`SELECT bin, bank_name, bank_number, holder_name, is_default FROM zalo_bank_accounts WHERE account_id = ? AND bank_account_id = ?`,
				accountID, baID,
			).Scan(&existing.BIN, &existing.BankName, &existing.BankNumber, &existing.HolderName, &isDefInt); err == nil {
				existing.ID = baID
				existing.IsDefault = isDefInt == 1
				foundExisting = true
			}
		}
		if !foundExisting {
			if list, err := s.zaloMgr.GetListBankAccount(r.Context(), accountID); err == nil {
				for _, acc := range list {
					if acc.ID == baID {
						existing = acc
						break
					}
				}
			}
		}
	}

	merged := existing
	if req.BIN != nil {
		merged.BIN = strings.TrimSpace(*req.BIN)
	}
	if req.BankName != nil {
		merged.BankName = strings.TrimSpace(*req.BankName)
	} else if req.BIN != nil && strings.TrimSpace(existing.BIN) != merged.BIN {
		merged.BankName = ""
	}
	if req.BankNumber != nil {
		merged.BankNumber = strings.TrimSpace(*req.BankNumber)
	}
	if req.HolderName != nil {
		merged.HolderName = strings.TrimSpace(*req.HolderName)
	}
	if req.IsDefault != nil {
		merged.IsDefault = *req.IsDefault
	}

	if err := s.zaloMgr.UpdateBankAccount(r.Context(), accountID, baID, zalo.BankAccountRequest{
		BIN:        merged.BIN,
		BankName:   merged.BankName,
		BankNumber: merged.BankNumber,
		HolderName: merged.HolderName,
		IsDefault:  merged.IsDefault,
	}); err != nil {
		s.writeZaloDomainError(w, "update_bank_account_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bank_account": zalo.BankAccount{
			ID:         baID,
			BIN:        merged.BIN,
			BankName:   merged.BankName,
			BankNumber: merged.BankNumber,
			HolderName: merged.HolderName,
			IsDefault:  merged.IsDefault,
		},
	})
}

func (s *Server) handleDeleteBankAccount(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	baID := strings.TrimSpace(r.PathValue("baid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.DeleteBankAccount(r.Context(), accountID, baID); err != nil {
		s.writeZaloDomainError(w, "delete_bank_account_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetBusiness(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	biz, err := s.zaloMgr.GetBizAccount(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "business_get_failed", err)
		return
	}

	autoRepliesOut := make([]map[string]any, 0)
	catalogsOut := make([]map[string]any, 0)
	productsOut := make([]map[string]any, 0)

	if biz.IsBusiness {
		if ars, arErr := s.zaloMgr.GetAutoReplyList(r.Context(), accountID); arErr == nil {
			for _, ar := range ars {
				autoRepliesOut = append(autoRepliesOut, toAutoReplyDTO(ar))
			}
		}
		if cats, cErr := s.zaloMgr.GetCatalogList(r.Context(), accountID, 1, 50); cErr == nil {
			for _, cat := range cats {
				catalogsOut = append(catalogsOut, map[string]any{
					"id":             cat.ID,
					keyName:          cat.Name,
					keyTotalProducts: cat.TotalItems,
				})
				if prods, pErr := s.zaloMgr.GetProductCatalogList(r.Context(), accountID, cat.ID, 1, 50); pErr == nil {
					for _, p := range prods {
						productsOut = append(productsOut, s.toProductDTO(accountID, p))
					}
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		keyIsBusiness:  biz.IsBusiness,
		"package_name": biz.PackageName,
		"verified":     biz.IsBusiness,
		"auto_replies": autoRepliesOut,
		"catalogs":     catalogsOut,
		"products":     productsOut,
	})
}

func (s *Server) handleCreateAutoReply(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Content   string   `json:"content"`
		StartTime int64    `json:"start_time"`
		EndTime   int64    `json:"end_time"`
		Scope     int      `json:"scope"`
		Enabled   bool     `json:"enabled"`
		UIDs      []string `json:"uids"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ar, err := s.zaloMgr.CreateAutoReply(r.Context(), accountID, zalo.AutoReplyRequest{
		Content:   req.Content,
		StartTime: req.StartTime,
		EndTime:   req.EndTime,
		Scope:     req.Scope,
		Enable:    req.Enabled,
		UIDs:      req.UIDs,
	})
	if err != nil {
		s.writeZaloDomainError(w, "create_auto_reply_failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"auto_reply": toAutoReplyDTO(ar)})
}

func (s *Server) handleUpdateAutoReply(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	arID := strings.TrimSpace(r.PathValue("arid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Content   *string   `json:"content"`
		StartTime *int64    `json:"start_time"`
		EndTime   *int64    `json:"end_time"`
		Scope     *int      `json:"scope"`
		Enabled   *bool     `json:"enabled"`
		UIDs      *[]string `json:"uids"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var (
		existing      zalo.AutoReplyRule
		cachedRules   []zalo.AutoReplyRule
		foundExisting bool
	)
	needExisting := req.Content == nil || req.StartTime == nil || req.EndTime == nil || req.Scope == nil || req.Enabled == nil || req.UIDs == nil
	if needExisting {
		if s.db != nil {
			var rawRules string
			if err := s.db.SQL().QueryRowContext(
				r.Context(),
				`SELECT auto_replies_json FROM zalo_account_state WHERE account_id = ?`,
				accountID,
			).Scan(&rawRules); err == nil && strings.TrimSpace(rawRules) != "" {
				if json.Unmarshal([]byte(rawRules), &cachedRules) == nil {
					for _, rule := range cachedRules {
						if rule.ID == arID {
							existing = rule
							foundExisting = true
							break
						}
					}
				}
			}
		}
		if !foundExisting {
			if list, err := s.zaloMgr.GetAutoReplyList(r.Context(), accountID); err == nil {
				cachedRules = list
				for _, rule := range list {
					if rule.ID == arID {
						existing = rule
						break
					}
				}
			}
		}
	}

	merged := existing
	merged.ID = arID
	if req.Content != nil {
		merged.Content = *req.Content
	}
	if req.StartTime != nil {
		merged.StartTime = *req.StartTime
	}
	if req.EndTime != nil {
		merged.EndTime = *req.EndTime
	}
	if req.Scope != nil {
		merged.Scope = *req.Scope
	}
	if req.Enabled != nil {
		merged.Enable = *req.Enabled
	}
	if req.UIDs != nil {
		merged.UIDs = *req.UIDs
	}

	content := strings.TrimSpace(merged.Content)
	if content == "" {
		writeError(w, http.StatusBadRequest, "invalid_content", "Auto-reply content is required")
		return
	}
	merged.Content = content

	if err := s.zaloMgr.UpdateAutoReply(r.Context(), accountID, arID, zalo.AutoReplyRequest{
		Content:   merged.Content,
		StartTime: merged.StartTime,
		EndTime:   merged.EndTime,
		Scope:     merged.Scope,
		Enable:    merged.Enable,
		UIDs:      merged.UIDs,
	}); err != nil {
		s.writeZaloDomainError(w, "update_auto_reply_failed", err)
		return
	}
	if s.db != nil && len(cachedRules) > 0 {
		updatedCache := false
		for i := range cachedRules {
			if cachedRules[i].ID == arID {
				cachedRules[i] = merged
				updatedCache = true
				break
			}
		}
		if updatedCache {
			if raw, mErr := json.Marshal(cachedRules); mErr == nil {
				_, _ = s.db.SQL().ExecContext(r.Context(), `
					UPDATE zalo_account_state SET auto_replies_json = ?, updated_at = ? WHERE account_id = ?
				`, string(raw), time.Now().UTC().Unix(), accountID)
				s.db.MarkDirty()
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"auto_reply": toAutoReplyDTO(merged),
	})
}

func (s *Server) handleDeleteAutoReply(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	arID := strings.TrimSpace(r.PathValue("arid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.DeleteAutoReply(r.Context(), accountID, arID); err != nil {
		s.writeZaloDomainError(w, "delete_auto_reply_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRegisterCatalog(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.RegisterCatalog(r.Context(), accountID); err != nil {
		s.writeZaloDomainError(w, "register_catalog_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleCreateCatalog(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	cat, err := s.zaloMgr.CreateCatalog(r.Context(), accountID, zalo.CatalogRequest{
		Name:        req.Name,
		Description: req.Description,
	})
	if err != nil {
		s.writeZaloDomainError(w, "create_catalog_failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"catalog": map[string]any{
			"id":             cat.ID,
			keyName:          cat.Name,
			keyTotalProducts: cat.TotalItems,
		},
	})
}

func (s *Server) handleUpdateCatalog(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	catID := strings.TrimSpace(r.PathValue("cid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_name", "Catalog name is required")
		return
	}
	if err := s.zaloMgr.UpdateCatalog(r.Context(), accountID, catID, zalo.CatalogRequest{
		Name:        name,
		Description: req.Description,
	}); err != nil {
		s.writeZaloDomainError(w, "update_catalog_failed", err)
		return
	}
	totalProducts := 0
	if s.db != nil {
		var catalogsRaw string
		if err := s.db.SQL().QueryRowContext(
			r.Context(),
			`SELECT catalogs_json FROM zalo_account_state WHERE account_id = ?`,
			accountID,
		).Scan(&catalogsRaw); err == nil && strings.TrimSpace(catalogsRaw) != "" {
			var cached []zalo.CatalogItem
			if uErr := json.Unmarshal([]byte(catalogsRaw), &cached); uErr == nil {
				for _, c := range cached {
					if c.ID == catID {
						totalProducts = c.TotalItems
						break
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"catalog": map[string]any{
			"id":             catID,
			keyName:          name,
			keyTotalProducts: totalProducts,
		},
	})
}

func (s *Server) handleDeleteCatalog(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	catID := strings.TrimSpace(r.PathValue("cid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if err := s.zaloMgr.DeleteCatalog(r.Context(), accountID, catID); err != nil {
		s.writeZaloDomainError(w, "delete_catalog_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCreateProduct(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		CatalogID   string   `json:"catalog_id"`
		Name        string   `json:"name"`
		Price       string   `json:"price"`
		Description string   `json:"description"`
		PhotoURLs   []string `json:"photo_urls"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	rawPhotos := make([]string, len(req.PhotoURLs))
	for i, u := range req.PhotoURLs {
		rawPhotos[i] = s.unwrapMediaURL(accountID, u)
	}
	prod, err := s.zaloMgr.CreateProductCatalog(r.Context(), accountID, zalo.ProductRequest{
		CatalogID:   req.CatalogID,
		Name:        req.Name,
		Price:       req.Price,
		Description: req.Description,
		Photos:      rawPhotos,
	})
	if err != nil {
		s.writeZaloDomainError(w, "create_product_failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"product": s.toProductDTO(accountID, prod)})
}

func (s *Server) handleUpdateProduct(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	prodID := strings.TrimSpace(r.PathValue("pid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		CatalogID   *string   `json:"catalog_id"`
		Name        *string   `json:"name"`
		Price       *string   `json:"price"`
		Description *string   `json:"description"`
		PhotoURLs   *[]string `json:"photo_urls"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	catalogID := strings.TrimSpace(r.URL.Query().Get("catalog_id"))
	if req.CatalogID != nil && strings.TrimSpace(*req.CatalogID) != "" {
		catalogID = strings.TrimSpace(*req.CatalogID)
	}

	var existing zalo.ProductCatalogItem
	needExisting := req.CatalogID == nil || req.Name == nil || req.Price == nil || req.Description == nil || req.PhotoURLs == nil
	if needExisting {
		findInCatalog := func(ctx context.Context, cid string) bool {
			prods, err := s.zaloMgr.GetProductCatalogList(ctx, accountID, cid, 1, 50)
			if err != nil {
				return false
			}
			for _, p := range prods {
				if p.ID == prodID {
					existing = p
					if existing.CatalogID == "" {
						existing.CatalogID = cid
					}
					return true
				}
			}
			return false
		}
		if catalogID != "" {
			findInCatalog(r.Context(), catalogID)
		} else if cats, err := s.zaloMgr.GetCatalogList(r.Context(), accountID, 1, 50); err == nil {
			for _, cat := range cats {
				if findInCatalog(r.Context(), cat.ID) {
					catalogID = cat.ID
					break
				}
			}
		}
	}

	merged := existing
	merged.ID = prodID
	if catalogID != "" {
		merged.CatalogID = catalogID
	}
	if req.Name != nil {
		merged.Name = *req.Name
	}
	if req.Price != nil {
		merged.Price = *req.Price
	}
	if req.Description != nil {
		merged.Description = *req.Description
	}
	if req.PhotoURLs != nil {
		rawPhotos := make([]string, len(*req.PhotoURLs))
		for i, u := range *req.PhotoURLs {
			rawPhotos[i] = s.unwrapMediaURL(accountID, u)
		}
		merged.Photos = rawPhotos
	}

	if err := s.zaloMgr.UpdateProductCatalog(r.Context(), accountID, prodID, zalo.ProductRequest{
		CatalogID:   merged.CatalogID,
		Name:        merged.Name,
		Price:       merged.Price,
		Description: merged.Description,
		Photos:      merged.Photos,
	}); err != nil {
		s.writeZaloDomainError(w, "update_product_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"product": s.toProductDTO(accountID, merged),
	})
}

func (s *Server) handleDeleteProduct(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	prodID := strings.TrimSpace(r.PathValue("pid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	catalogID := strings.TrimSpace(r.URL.Query().Get("catalog_id"))
	if catalogID == "" {
		writeError(w, http.StatusBadRequest, "missing_catalog_id", "catalog_id query parameter is required")
		return
	}
	if err := s.zaloMgr.DeleteProductCatalog(r.Context(), accountID, prodID, catalogID); err != nil {
		s.writeZaloDomainError(w, "delete_product_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUploadProductPhoto(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	imgData, fileName, ok := s.readValidatedImageUpload(w, r)
	if !ok {
		return
	}
	rawURL, err := s.zaloMgr.UploadProductPhoto(r.Context(), accountID, imgData, fileName)
	if err != nil {
		s.writeZaloDomainError(w, "upload_product_photo_failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{
		keyURL: s.signMediaURL(accountID, rawURL, false),
	})
}

func (s *Server) toProfileDTO(ctx context.Context, accountID string, p zalo.AccountProfile) map[string]any {
	var send2meID string
	_ = s.db.SQL().QueryRowContext(ctx, `
		SELECT thread_id FROM zalo_conversations WHERE account_id = ? AND is_my_cloud = 1 LIMIT 1
	`, accountID).Scan(&send2meID)
	return map[string]any{
		paramAccountID: accountID,
		keyUserID:      p.UID,
		"zalo_name":    p.ZaloName,
		keyDisplayName: p.DisplayName,
		keyAvatarURL:   s.signMediaURL(accountID, p.AvatarURL, false),
		"cover_url":    s.signMediaURL(accountID, p.CoverURL, false),
		"bio":          p.BioStatus,
		"gender":       p.Gender,
		"dob":          p.DOB,
		keyPhoneNumber: p.Phone,
		"username":     p.Username,
		"send2me_id":   send2meID,
	}
}

func toPrivacySettingsDTO(st zalo.ZaloSettings) map[string]any {
	return map[string]any{
		"view_birthday":               st.ViewBirthday,
		"show_online_status":          st.ShowOnlineStatus == 1,
		"display_seen_status":         st.DisplaySeenStatus == 1,
		"add_friend_via_phone":        st.AddFriendViaPhone == 1,
		"add_friend_via_qr":           st.AddFriendViaQR == 1,
		"add_friend_via_group":        st.AddFriendViaGroup == 1,
		"add_friend_via_contact":      st.AddFriendViaContact == 1,
		"allow_message_from_stranger": st.AcceptStrangerMsg == 1,
		"allow_call_from_stranger":    st.AcceptStrangerCall == 1,
		"quick_search_by_phone":       st.ShowSuggestFriend == 1,
		"archived_chat_status":        st.ArchivedChatStatus == 1,
		"enable_quick_message":        st.EnableQuickMessage == 1,
	}
}

func toQuickMessageDTO(qm zalo.QuickMessage) map[string]any {
	idNum, _ := strconv.Atoi(qm.ID)
	return map[string]any{
		"id":      idNum,
		"keyword": qm.Keyword,
		keyTitle:  qm.Title,
		"media":   qm.Media,
		"version": qm.Version,
	}
}

func toAutoReplyDTO(ar zalo.AutoReplyRule) map[string]any {
	uids := ar.UIDs
	if uids == nil {
		uids = []string{}
	}
	return map[string]any{
		"id":         ar.ID,
		keyContent:   ar.Content,
		"start_time": ar.StartTime,
		"end_time":   ar.EndTime,
		keyScope:     ar.Scope,
		keyEnabled:   ar.Enable,
		"uids":       uids,
	}
}

func (s *Server) toProductDTO(accountID string, p zalo.ProductCatalogItem) map[string]any {
	photos := make([]string, len(p.Photos))
	for i, u := range p.Photos {
		photos[i] = s.signMediaURL(accountID, u, false)
	}
	return map[string]any{
		"id":           p.ID,
		"catalog_id":   p.CatalogID,
		keyName:        p.Name,
		"price":        p.Price,
		keyDescription: p.Description,
		"photo_urls":   photos,
	}
}
