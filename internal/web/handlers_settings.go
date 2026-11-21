package web

import (
	"encoding/json"
	"errors"
	"net/http"

	"zcode-go/internal/config"
)

// handleUserInstructions 读取或保存「个性化」用户自定义指令（{AppHome}/AGENTS.md）。
// 该文件由内核在每轮组装系统提示词时注入，保存后即刻作用于后续轮次。
func (s *Server) handleUserInstructions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		instructions, err := config.LoadUserInstructions()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"content":   instructions.Content,
			"filePath":  instructions.FilePath,
			"truncated": instructions.Truncated,
			"maxBytes":  config.UserInstructionsMaxBytes,
			"fileName":  config.UserInstructionsFileName,
		})

	case http.MethodPut, http.MethodPost:
		var req struct {
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := config.SaveUserInstructions(req.Content); err != nil {
			if errors.Is(err, config.ErrUserInstructionsTooLarge) {
				writeError(w, http.StatusRequestEntityTooLarge, err.Error())
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		instructions, err := config.LoadUserInstructions()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"content":  instructions.Content,
			"filePath": instructions.FilePath,
		})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleMCPServers 列出已配置的 MCP 服务器。
// 只暴露环境变量键名，绝不返回值：MCP 环境里常放 API Key，经 Web 端泄露等于凭据外泄。
func (s *Server) handleMCPServers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}

	type mcpServerView struct {
		Name     string   `json:"name"`
		Command  string   `json:"command"`
		Args     []string `json:"args,omitempty"`
		EnvKeys  []string `json:"envKeys,omitempty"`
		Disabled bool     `json:"disabled"`
	}

	servers := make([]mcpServerView, 0, len(cfg.MCPServers))
	for name, srv := range cfg.MCPServers {
		envKeys := make([]string, 0, len(srv.Env))
		for k := range srv.Env {
			envKeys = append(envKeys, k)
		}
		servers = append(servers, mcpServerView{
			Name:     name,
			Command:  srv.Command,
			Args:     srv.Args,
			EnvKeys:  envKeys,
			Disabled: srv.Disabled,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"servers": servers,
		"count":   len(servers),
	})
}
