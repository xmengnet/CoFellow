package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools/mcp"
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

// handleMemorySettings 读取或更新记忆偏好（总开关 / 自动语义召回）。
//
// 只改 memory 段：写入前先读盘上最新配置，避免手机端保存一个开关时
// 把桌面刚改的供应商/密钥覆盖掉（与桌面设置页同一顺序）。
// 保存成功后立即热应用运行时，下一轮生效；失败时不改运行时与响应。
func (s *Server) handleMemorySettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := config.LoadConfig()
		if err != nil {
			cfg = config.DefaultConfig()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":        cfg.MemoryEnabled(),
			"semanticRecall": cfg.MemorySemanticRecallEnabled(),
		})

	case http.MethodPatch, http.MethodPost:
		var req struct {
			Enabled        *bool `json:"enabled"`
			SemanticRecall *bool `json:"semanticRecall"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if req.Enabled == nil && req.SemanticRecall == nil {
			writeError(w, http.StatusBadRequest, "enabled or semanticRecall is required")
			return
		}

		cfg, err := config.LoadConfig()
		if err != nil {
			cfg = config.DefaultConfig()
		}
		if req.Enabled != nil {
			cfg.Memory.Enabled = req.Enabled
		}
		if req.SemanticRecall != nil {
			cfg.Memory.SemanticRecall = req.SemanticRecall
		}
		cfg.Memory.Normalize()
		if err := config.SaveConfig(cfg); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if s.runtime != nil {
			if req.Enabled != nil {
				s.runtime.SetMemoryEnabled(*req.Enabled)
			}
			if req.SemanticRecall != nil {
				s.runtime.SetMemorySemanticRecallEnabled(*req.SemanticRecall)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":             true,
			"enabled":        cfg.MemoryEnabled(),
			"semanticRecall": cfg.MemorySemanticRecallEnabled(),
		})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleMCPServers MCP 服务器管理：GET 列表 / POST·PUT 新增或更新 / DELETE 删除。
//
// 读取时只暴露环境变量与请求头的键名，绝不返回值：MCP 环境里常放 API Key，
// 经 Web 端泄露等于凭据外泄。写入时允许客户端提交新值（编辑必然要重新输入密钥）。
func (s *Server) handleMCPServers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleMCPList(w)
	case http.MethodPost, http.MethodPut:
		s.handleMCPUpsert(w, r)
	case http.MethodDelete:
		s.handleMCPDelete(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleMCPList(w http.ResponseWriter) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}

	// 运行态来自 Runtime（真实连接结果），而不是配置里的 Disabled。
	statusByName := make(map[string]agent.MCPServerStatus)
	if s.runtime != nil {
		for _, st := range s.runtime.MCPStatus() {
			statusByName[st.Name] = st
		}
	}

	type mcpServerView struct {
		Name            string   `json:"name"`
		Type            string   `json:"type,omitempty"`
		URL             string   `json:"url,omitempty"`
		Command         string   `json:"command"`
		Args            []string `json:"args,omitempty"`
		EnvKeys         []string `json:"envKeys,omitempty"`
		HeaderKeys      []string `json:"headerKeys,omitempty"`
		TimeoutMS       int      `json:"timeoutMs,omitempty"`
		ProtocolVersion string   `json:"protocolVersion,omitempty"`
		Scope           string   `json:"scope,omitempty"`
		ProjectID       string   `json:"projectId,omitempty"`
		ProjectName     string   `json:"projectName,omitempty"`
		ProjectPath     string   `json:"projectPath,omitempty"`
		Disabled        bool     `json:"disabled"`
		State           string   `json:"state,omitempty"`
		ToolCount       int      `json:"toolCount,omitempty"`
		Tools           []string `json:"tools,omitempty"`
		Error           string   `json:"error,omitempty"`
	}

	servers := make([]mcpServerView, 0, len(cfg.MCPServers))
	for name, srv := range cfg.MCPServers {
		envKeys := make([]string, 0, len(srv.Env))
		for k := range srv.Env {
			envKeys = append(envKeys, k)
		}
		sort.Strings(envKeys)
		headerKeys := make([]string, 0, len(srv.Headers))
		for k := range srv.Headers {
			headerKeys = append(headerKeys, k)
		}
		sort.Strings(headerKeys)

		view := mcpServerView{
			Name:            name,
			Type:            srv.Type,
			URL:             srv.URL,
			Command:         srv.Command,
			Args:            srv.Args,
			EnvKeys:         envKeys,
			HeaderKeys:      headerKeys,
			TimeoutMS:       srv.TimeoutMS,
			ProtocolVersion: srv.ProtocolVersion,
			Scope:           srv.Scope,
			ProjectID:       srv.ProjectID,
			ProjectName:     srv.ProjectName,
			ProjectPath:     srv.ProjectPath,
			Disabled:        srv.Disabled,
		}
		if st, ok := statusByName[name]; ok {
			view.State = string(st.State)
			view.ToolCount = st.ToolCount
			view.Tools = st.Tools
			view.Error = st.Error
		}
		servers = append(servers, view)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })

	writeJSON(w, http.StatusOK, map[string]any{
		"servers": servers,
		"count":   len(servers),
	})
}

func (s *Server) handleMCPUpsert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string                 `json:"name"`
		Server config.MCPServerConfig `json:"server"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "server name is required")
		return
	}
	transport := normalizeMCPTransport(req.Server)
	if transport == "stdio" && strings.TrimSpace(req.Server.Command) == "" {
		writeError(w, http.StatusBadRequest, "stdio server requires command")
		return
	}
	if (transport == "http" || transport == "sse") && strings.TrimSpace(req.Server.URL) == "" {
		writeError(w, http.StatusBadRequest, "http/sse server requires url")
		return
	}
	req.Server.Type = transport

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = make(map[string]config.MCPServerConfig)
	}
	cfg.MCPServers[name] = req.Server
	if err := config.SaveConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 配置文件监听器会在 1 秒内触发 ApplyConfig 并差分重挂；这里不直接改运行时，
	// 避免与监听回调并发应用同一份配置。
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "applied": "async"})
}

func (s *Server) handleMCPDelete(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		var req struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		name = strings.TrimSpace(req.Name)
	}
	if name == "" {
		writeError(w, http.StatusBadRequest, "server name is required")
		return
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if _, ok := cfg.MCPServers[name]; !ok {
		writeError(w, http.StatusNotFound, "mcp server not found: "+name)
		return
	}
	delete(cfg.MCPServers, name)
	if err := config.SaveConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
}

// handleMCPTest 用表单当前值做一次真实握手 + tools/list，不写配置。
func (s *Server) handleMCPTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Server config.MCPServerConfig `json:"server"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	transport := normalizeMCPTransport(req.Server)
	timeout := time.Duration(req.Server.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	tools, err := mcp.TestConnection(ctx, mcp.TestOptions{
		Transport:       transport,
		Command:         strings.TrimSpace(req.Server.Command),
		Args:            req.Server.Args,
		Env:             req.Server.Env,
		Headers:         req.Server.Headers,
		Endpoint:        strings.TrimSpace(req.Server.URL),
		Timeout:         timeout,
		ProtocolVersion: req.Server.ProtocolVersion,
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tools": tools})
}

// handleMCPReconnect 强制重连单个 server（异步执行，HTTP 请求不等待握手）。
func (s *Server) handleMCPReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "server name is required")
		return
	}
	if s.runtime == nil {
		writeError(w, http.StatusServiceUnavailable, "runtime unavailable")
		return
	}
	go s.runtime.ReconnectMCPServer(name)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "name": name})
}

// normalizeMCPTransport 把 Web 端提交的传输别名收敛为 stdio/http/sse。
func normalizeMCPTransport(cfg config.MCPServerConfig) string {
	switch strings.ToLower(strings.TrimSpace(cfg.Type)) {
	case "http", "streamable-http", "streamablehttp":
		return "http"
	case "sse":
		return "sse"
	case "stdio":
		return "stdio"
	}
	if strings.TrimSpace(cfg.URL) != "" && strings.TrimSpace(cfg.Command) == "" {
		return "http"
	}
	return "stdio"
}
