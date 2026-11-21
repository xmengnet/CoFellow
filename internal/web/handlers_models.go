package web

import (
	"encoding/json"
	"net/http"
	"strings"

	"zcode-go/internal/config"
)

// handleModels 提供所有可用模型与当前全局选中的模型列表
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := config.LoadConfig()
		if err != nil {
			cfg = config.DefaultConfig()
		}

		levels := []string{
			config.ReasoningNone,
			config.ReasoningMin,
			config.ReasoningLow,
			config.ReasoningMedium,
			config.ReasoningHigh,
			config.ReasoningXHigh,
			"max",
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"providers":       cfg.Providers,
			"selection":       cfg.Selection,
			"reasoningLevels": levels,
		})

	case http.MethodPost:
		// 切换全局默认模型
		var req struct {
			ProviderID     string `json:"providerId"`
			ModelID        string `json:"modelId"`
			ReasoningLevel string `json:"reasoningLevel"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		cfg, err := config.LoadConfig()
		if err != nil {
			cfg = config.DefaultConfig()
		}

		if req.ProviderID != "" {
			cfg.Selection.ProviderID = req.ProviderID
		}
		if req.ModelID != "" {
			cfg.Selection.ModelID = req.ModelID
		}
		if req.ReasoningLevel != "" {
			cfg.Selection.ReasoningLevel = req.ReasoningLevel
		}

		if err := config.SaveConfig(cfg); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"selection": cfg.Selection,
		})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleSessionModel 针对特定会话切换绑定的模型和思考强度
func (s *Server) handleSessionModel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/model")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	var req struct {
		ProviderID     *string `json:"providerId"`
		ModelID        *string `json:"modelId"`
		ReasoningLevel *string `json:"reasoningLevel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	sess, err := s.store.LoadSession(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	if req.ProviderID != nil {
		sess.ProviderID = *req.ProviderID
	}
	if req.ModelID != nil {
		sess.ModelID = *req.ModelID
	}
	if req.ReasoningLevel != nil {
		sess.ReasoningLevel = *req.ReasoningLevel
	}

	if err := s.store.SaveSession(sess); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	snap, err := s.service.Snapshot(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, snap)
}
