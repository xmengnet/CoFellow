package webapi

import (
	"encoding/json"
	"net/http"

	"liyp.cc/cofellow/internal/config"
)

// handleConfig 读取或更新配置
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := config.LoadConfig()
		if err != nil {
			cfg = config.DefaultConfig()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"appName":       config.AppName,
			"workspacePath": s.cfg.WorkspacePath,
			"config":        cfg,
			"appHome":       config.AppHome(),
		})

	case http.MethodPost:
		var newCfg config.AppConfig
		if err := json.NewDecoder(r.Body).Decode(&newCfg); err != nil {
			writeError(w, http.StatusBadRequest, "invalid config body")
			return
		}
		if err := config.SaveConfig(&newCfg); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": newCfg})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
