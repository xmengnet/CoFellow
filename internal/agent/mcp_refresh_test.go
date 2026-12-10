package agent

import (
	"context"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/mcp"
)

// 回合边界刷新必须按 server 端最新 tools/list 差分：新工具注册、
// 消失的工具摘掉，且不需要改配置或重启。
func TestRefreshMCPTools_PicksUpServerSideChanges(t *testing.T) {
	fake := newFakeMCPHTTPServer(t, "alpha")
	reg := tools.NewRegistry()
	rt := newMCPTestRuntime(reg)
	servers := map[string]config.MCPServerConfig{"srv": fake.config()}
	rt.Config = &config.AppConfig{MCPServers: servers}

	rt.reloadMCPServers(context.Background(), servers, "")
	if _, ok := rt.registryForWorkspace("", "", "").Get("mcp__srv__alpha"); !ok {
		t.Fatal("alpha tool not registered after mount")
	}

	fake.setTools("beta", "gamma")
	rt.refreshMCPTools(context.Background(), map[string]*mcp.Client{mcpCatalogPoolKey("srv"): rt.mcpClients[mcpCatalogPoolKey("srv")]})

	if _, ok := rt.registryForWorkspace("", "", "").Get("mcp__srv__alpha"); ok {
		t.Fatal("stale MCP tool was not removed")
	}
	for _, name := range []string{"mcp__srv__beta", "mcp__srv__gamma"} {
		if _, ok := rt.registryForWorkspace("", "", "").Get(name); !ok {
			t.Fatalf("%s not registered after refresh", name)
		}
	}
	status := rt.MCPStatus()
	if len(status) != 1 || status[0].ToolCount != 2 || status[0].State != MCPStateConnected {
		t.Fatalf("status after refresh = %+v", status)
	}

	// 同一份工具清单再刷一次：不应产生任何变化或误删。
	rt.refreshMCPTools(context.Background(), map[string]*mcp.Client{mcpCatalogPoolKey("srv"): rt.mcpClients[mcpCatalogPoolKey("srv")]})
	for _, name := range []string{"mcp__srv__beta", "mcp__srv__gamma"} {
		if _, ok := rt.registryForWorkspace("", "", "").Get(name); !ok {
			t.Fatalf("%s disappeared on idempotent refresh", name)
		}
	}
}
