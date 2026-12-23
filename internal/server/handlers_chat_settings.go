package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"vazy/internal/ai"
	"vazy/internal/zalo"
)

// ChatSettingsDTO models global Vazy chat privacy and messaging preferences.
type ChatSettingsDTO struct {
	BlockSeen        bool  `json:"block_seen"`
	BlockTyping      bool  `json:"block_typing"`
	BlockDelivered   bool  `json:"block_delivered"`
	PreserveRecalled bool  `json:"preserve_recalled"`
	EnterToSend      bool  `json:"enter_to_send"`
	ShowLinkPreviews bool  `json:"show_link_previews"`
	UpdatedAt        int64 `json:"updated_at"`
}

func defaultChatSettings() ChatSettingsDTO {
	return ChatSettingsDTO{
		BlockSeen:        false,
		BlockTyping:      false,
		BlockDelivered:   false,
		PreserveRecalled: true,
		EnterToSend:      true,
		ShowLinkPreviews: true,
		UpdatedAt:        0,
	}
}

type chatStealthSetter interface {
	SetChatStealthPolicy(zalo.ChatStealthPolicy)
}

func (s *Server) syncChatSettingsToManager(st ChatSettingsDTO) {
	if s.zaloMgr == nil {
		return
	}
	if setter, ok := s.zaloMgr.(chatStealthSetter); ok {
		setter.SetChatStealthPolicy(zalo.ChatStealthPolicy{
			BlockSeen:      st.BlockSeen,
			BlockTyping:    st.BlockTyping,
			BlockDelivered: st.BlockDelivered,
		})
	}
}

func (s *Server) getChatSettings(ctx context.Context) ChatSettingsDTO {
	s.chatSettingsMu.RLock()
	if s.chatSettingsLoaded {
		st := s.chatSettings
		s.chatSettingsMu.RUnlock()
		return st
	}
	s.chatSettingsMu.RUnlock()

	st := defaultChatSettings()
	var (
		blockSeen, blockTyping, blockDelivered int
		preserveRecalled, enterToSend, linkPv  int
		updatedAt                              int64
	)
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT block_seen, block_typing, block_delivered, preserve_recalled, enter_to_send, show_link_previews, updated_at
		FROM chat_settings
		WHERE id = 1
	`).Scan(&blockSeen, &blockTyping, &blockDelivered, &preserveRecalled, &enterToSend, &linkPv, &updatedAt)
	if err == nil {
		st = ChatSettingsDTO{
			BlockSeen:        blockSeen == 1,
			BlockTyping:      blockTyping == 1,
			BlockDelivered:   blockDelivered == 1,
			PreserveRecalled: preserveRecalled == 1,
			EnterToSend:      enterToSend == 1,
			ShowLinkPreviews: linkPv == 1,
			UpdatedAt:        updatedAt,
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		s.logger.Warn("failed to load chat_settings; using defaults", "error", err)
	}

	s.chatSettingsMu.Lock()
	s.chatSettings = st
	s.chatSettingsLoaded = true
	s.chatSettingsMu.Unlock()
	s.syncChatSettingsToManager(st)
	return st
}

func (s *Server) handleGetChatSettings(w http.ResponseWriter, r *http.Request) {
	st := s.getChatSettings(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{keySettings: st})
}

func (s *Server) handleUpdateChatSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BlockSeen        *bool `json:"block_seen"`
		BlockTyping      *bool `json:"block_typing"`
		BlockDelivered   *bool `json:"block_delivered"`
		PreserveRecalled *bool `json:"preserve_recalled"`
		EnterToSend      *bool `json:"enter_to_send"`
		ShowLinkPreviews *bool `json:"show_link_previews"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	st := s.getChatSettings(r.Context())
	if req.BlockSeen != nil {
		st.BlockSeen = *req.BlockSeen
	}
	if req.BlockTyping != nil {
		st.BlockTyping = *req.BlockTyping
	}
	if req.BlockDelivered != nil {
		st.BlockDelivered = *req.BlockDelivered
	}
	if req.PreserveRecalled != nil {
		st.PreserveRecalled = *req.PreserveRecalled
	}
	if req.EnterToSend != nil {
		st.EnterToSend = *req.EnterToSend
	}
	if req.ShowLinkPreviews != nil {
		st.ShowLinkPreviews = *req.ShowLinkPreviews
	}
	st.UpdatedAt = time.Now().UTC().Unix()

	if _, err := s.db.SQL().ExecContext(r.Context(), `
		INSERT INTO chat_settings (
			id, block_seen, block_typing, block_delivered, preserve_recalled, enter_to_send, show_link_previews, updated_at
		) VALUES (1, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			block_seen = excluded.block_seen,
			block_typing = excluded.block_typing,
			block_delivered = excluded.block_delivered,
			preserve_recalled = excluded.preserve_recalled,
			enter_to_send = excluded.enter_to_send,
			show_link_previews = excluded.show_link_previews,
			updated_at = excluded.updated_at
	`,
		boolToInt(st.BlockSeen),
		boolToInt(st.BlockTyping),
		boolToInt(st.BlockDelivered),
		boolToInt(st.PreserveRecalled),
		boolToInt(st.EnterToSend),
		boolToInt(st.ShowLinkPreviews),
		st.UpdatedAt,
	); err != nil {
		s.writeInternalError(w, "chat_settings_update_failed", "Failed to save chat settings", err)
		return
	}
	s.db.MarkDirty()

	s.chatSettingsMu.Lock()
	s.chatSettings = st
	s.chatSettingsLoaded = true
	s.chatSettingsMu.Unlock()
	s.syncChatSettingsToManager(st)

	s.recordAudit(r.Context(), "settings.chat.updated", "", "Updated chat privacy and messaging settings")
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      "settings.chat_updated",
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload:   map[string]any{keySettings: st},
	})
	writeJSON(w, http.StatusOK, map[string]any{keySettings: st})
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
