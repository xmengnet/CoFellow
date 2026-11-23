package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"zcode-go/internal/config"
	"zcode-go/internal/tools"
	"zcode-go/internal/tools/mcp"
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

// mountConfiguredMCPClients 把用户配置的外部 MCP 服务器挂载进工具注册表。
//
// 任何单个服务失败都不阻断其他服务；返回成功客户端供 Runtime.Close 统一回收。
func mountConfiguredMCPClients(ctx context.Context, reg *tools.Registry, servers map[string]config.MCPServerConfig) []*mcp.Client {
	if reg == nil || len(servers) == 0 {
		return nil
	}

	clients := make([]*mcp.Client, 0, len(servers))
	for _, serverCfg := range servers {
		if serverCfg.Disabled {
			continue
		}
		client, err := openMCPClient(serverCfg)
		if err != nil {
			continue
		}

		timeout := time.Duration(serverCfg.TimeoutMS) * time.Millisecond
		if timeout <= 0 {
			timeout = defaultMCPTimeout
		}
		initCtx, cancel := context.WithTimeout(ctx, timeout)
		err = client.Initialize(initCtx)
		if err == nil {
			var discovered []mcp.DiscoveredTool
			discovered, err = client.ListTools(initCtx)
			if err == nil {
				for _, dt := range discovered {
					_ = reg.Register(mcp.NewToolAdapter(client, dt))
				}
			}
		}
		cancel()
		if err != nil {
			_ = client.Close()
			continue
		}
		clients = append(clients, client)
	}
	return clients
}
