package agent

import (
	"fmt"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools/mcp"
)

const defaultMCPTimeout = 30 * time.Second

// mcpTransport 归一化配置里的传输类型。
//
// 历史配置可能只有 url 没有 type；此时按“有 URL 且无 Command”推断为 HTTP，
// 避免把远程服务误当成本地子进程而直接跳过。
func mcpTransport(cfg config.MCPServerConfig) string {
	switch strings.ToLower(strings.TrimSpace(cfg.Type)) {
	case "http", "streamable-http", "streamablehttp":
		return "http"
	case "sse", "stdio":
		return strings.ToLower(strings.TrimSpace(cfg.Type))
	}
	if strings.TrimSpace(cfg.URL) != "" && strings.TrimSpace(cfg.Command) == "" {
		return "http"
	}
	return "stdio"
}

// openMCPClient 按传输类型创建客户端；运行时挂载与配置测试共用同一套字段。
func openMCPClient(cfg config.MCPServerConfig) (*mcp.Client, error) {
	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = defaultMCPTimeout
	}
	remoteOpts := mcp.RemoteOptions{
		Headers:         cfg.Headers,
		Timeout:         timeout,
		ProtocolVersion: cfg.ProtocolVersion,
	}

	switch mcpTransport(cfg) {
	case "http":
		if strings.TrimSpace(cfg.URL) == "" {
			return nil, fmt.Errorf("HTTP MCP 缺少 URL")
		}
		return mcp.NewHTTPClientWithOptions(cfg.URL, remoteOpts), nil
	case "sse":
		if strings.TrimSpace(cfg.URL) == "" {
			return nil, fmt.Errorf("SSE MCP 缺少 URL")
		}
		return mcp.NewSSEClientWithOptions(cfg.URL, remoteOpts)
	default:
		if strings.TrimSpace(cfg.Command) == "" {
			return nil, fmt.Errorf("stdio MCP 缺少启动命令")
		}
		return mcp.StartSubprocessClient(cfg.Command, cfg.Args, cfg.Env)
	}
}

// mountConfiguredMCPClients 已由 Runtime.reloadMCPServers 取代：
// 新实现支持热重载、真实状态、workspace 作用域与工具命名空间。
