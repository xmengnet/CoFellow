package adapter

import (
	"strings"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/config"
)

// mcpServersFromACP 把 ACP 的 mcpServers 转成内核的 MCP 配置。
//
// 只做字段映射，不做连接：连接由 Runtime 按会话建立（连接池 key 已含
// sessionID，天然隔离）。
//
// 无法使用的条目（stdio 缺 command、http/sse 缺 url）直接跳过并记日志：
// 客户端可能塞了一条本机跑不起来的 server，为它拒绝整个 session/new
// 会让用户完全用不了。
func mcpServersFromACP(servers []acp.MCPServer, logf func(string, ...any)) map[string]config.MCPServerConfig {
	if len(servers) == 0 {
		return nil
	}
	out := make(map[string]config.MCPServerConfig, len(servers))
	for _, s := range servers {
		name := strings.TrimSpace(s.Name)
		if name == "" {
			logf("acp: 忽略没有名字的 MCP server")
			continue
		}
		cfg, ok := mcpServerConfigFromACP(s)
		if !ok {
			logf("acp: 忽略无法使用的 MCP server %q（传输 %q）", name, s.Type)
			continue
		}
		out[name] = cfg
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// mcpServerConfigFromACP 转换单条配置。
func mcpServerConfigFromACP(s acp.MCPServer) (config.MCPServerConfig, bool) {
	cfg := config.MCPServerConfig{
		// 会话级注入的 server 不属于任何项目作用域：客户端明确要求连它，
		// 就应当在本会话可见（mcpServerAvailableInProject 对非 workspace 放行）。
		Scope: "user",
		// 默认会话隔离：连接内状态不跨会话。
		Isolation: "session",
	}

	switch strings.ToLower(strings.TrimSpace(s.Type)) {
	case "", "stdio":
		cfg.Type = "stdio"
		cfg.Command = strings.TrimSpace(s.Command)
		if cfg.Command == "" {
			return config.MCPServerConfig{}, false
		}
		cfg.Args = append([]string(nil), s.Args...)
		if len(s.Env) > 0 {
			cfg.Env = make(map[string]string, len(s.Env))
			for _, e := range s.Env {
				if e.Name == "" {
					continue
				}
				cfg.Env[e.Name] = e.Value
			}
		}

	case "http", "streamable-http", "streamablehttp":
		cfg.Type = "http"
		cfg.URL = strings.TrimSpace(s.URL)
		if cfg.URL == "" {
			return config.MCPServerConfig{}, false
		}
		cfg.Headers = headersFromACP(s.Headers)

	case "sse":
		cfg.Type = "sse"
		cfg.URL = strings.TrimSpace(s.URL)
		if cfg.URL == "" {
			return config.MCPServerConfig{}, false
		}
		cfg.Headers = headersFromACP(s.Headers)

	default:
		return config.MCPServerConfig{}, false
	}

	return cfg, true
}

func headersFromACP(headers []acp.HTTPHeader) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for _, h := range headers {
		if h.Name == "" {
			continue
		}
		out[h.Name] = h.Value
	}
	return out
}
