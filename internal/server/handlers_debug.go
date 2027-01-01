package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"vazy/internal/logging"
)

const (
	defaultDebugDurationMinutes = 30
)

func (s *Server) getDebugCtrl() *logging.DebugController {
	if s.debugCtrl != nil {
		return s.debugCtrl
	}
	s.debugCtrlMu.Lock()
	defer s.debugCtrlMu.Unlock()
	if s.debugCtrl == nil {
		s.debugCtrl = logging.NewDebugController(slog.LevelInfo)
		s.ownsDebugCtrl = true
	}
	return s.debugCtrl
}

func (s *Server) handleGetDebugSettings(w http.ResponseWriter, _ *http.Request) {
	state := s.getDebugCtrl().State()
	writeJSON(w, http.StatusOK, map[string]any{
		"debug": state,
	})
}

func (s *Server) handleUpdateDebugSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled         bool `json:"enabled"`
		DurationMinutes int  `json:"duration_minutes"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	durationMinutes := req.DurationMinutes
	if req.Enabled {
		if durationMinutes == 0 {
			durationMinutes = defaultDebugDurationMinutes
		}
		if durationMinutes != 15 && durationMinutes != 30 && durationMinutes != 60 {
			writeError(w, http.StatusBadRequest, "invalid_duration", "duration_minutes must be 15, 30, or 60")
			return
		}
	}

	ttl := time.Duration(durationMinutes) * time.Minute
	state := s.getDebugCtrl().SetEnabled(req.Enabled, ttl)

	switch {
	case state.EnvForced:
		s.recordAudit(r.Context(), "debug_mode_enabled", "", "Runtime debug mode active (env forced)")
	case req.Enabled:
		s.recordAudit(r.Context(), "debug_mode_enabled", "", fmt.Sprintf("Runtime debug mode enabled for %d minutes", durationMinutes))
	default:
		s.recordAudit(r.Context(), "debug_mode_disabled", "", "Runtime debug mode disabled")
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"debug": state,
	})
}

func (s *Server) handleListDebugLogs(w http.ResponseWriter, r *http.Request) {
	limit := logging.DebugRingCapacity
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 0 {
			writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be a non-negative integer")
			return
		}
		if parsed > 0 {
			limit = min(parsed, logging.DebugRingCapacity)
		}
	}

	ctrl := s.getDebugCtrl()
	entries := ctrl.Snapshot(limit)
	if entries == nil {
		entries = []logging.DebugLogEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		keyEnabled: ctrl.IsActive(),
		"entries":  entries,
	})
}

func (s *Server) handleClearDebugLogs(w http.ResponseWriter, _ *http.Request) {
	s.getDebugCtrl().Clear()
	w.WriteHeader(http.StatusNoContent)
}
