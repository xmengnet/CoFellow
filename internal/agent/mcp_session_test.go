package agent

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools/mcp"
)

// mergedServers 是测试用的加锁包装：mcpServersForSessionLocked 要求持有 mcpMu。
func mergedServers(rt *Runtime, sessionID string) map[string]config.MCPServerConfig {
	rt.mcpMu.Lock()
	defer rt.mcpMu.Unlock()
	return rt.mcpServersForSessionLocked(sessionID)
}

func TestMCPServersForSession_NoInjectionReturnsGlobal(t *testing.T) {
	rt := &Runtime{mcpServers: map[string]config.MCPServerConfig{
		"global": {Command: "/bin/global"},
	}}
	got := mergedServers(rt, "sess_1")
	if len(got) != 1 || got["global"].Command != "/bin/global" {
		t.Fatalf("无注入时应返回全局快照：%+v", got)
	}
}

func TestMCPServersForSession_InjectedOnlyServerAppears(t *testing.T) {
	rt := &Runtime{
		mcpServers: map[string]config.MCPServerConfig{"global": {Command: "/bin/global"}},
		sessionMCP: map[string]map[string]config.MCPServerConfig{
			"sess_1": {"editor": {Command: "/bin/editor"}},
		},
	}
	got := mergedServers(rt, "sess_1")
	if len(got) != 2 {
		t.Fatalf("应合并出 2 个 server，实际 %d：%+v", len(got), got)
	}
	if got["editor"].Command != "/bin/editor" {
		t.Fatalf("注入项缺失：%+v", got)
	}
	// 别的会话看不到注入项。
	if other := mergedServers(rt, "sess_2"); len(other) != 1 {
		t.Fatalf("注入项泄漏到别的会话：%+v", other)
	}
}

func TestMCPServersForSession_SameNameOverridesGlobal(t *testing.T) {
	// 同名冲突：本会话只看到客户端指定的那个（内部加会话后缀），
	// 别的会话仍看到全局定义。
	rt := &Runtime{
		mcpServers: map[string]config.MCPServerConfig{"fs": {Command: "/bin/global-fs"}},
		sessionMCP: map[string]map[string]config.MCPServerConfig{
			"sess_1": {"fs": {Command: "/bin/editor-fs"}},
		},
	}
	got := mergedServers(rt, "sess_1")
	if _, ok := got["fs"]; ok {
		t.Fatalf("同名全局项应被覆盖掉：%+v", got)
	}
	key := "fs@sess_1"
	if got[key].Command != "/bin/editor-fs" {
		t.Fatalf("注入项应以 %q 为键：%+v", key, got)
	}
	if other := mergedServers(rt, "sess_2"); other["fs"].Command != "/bin/global-fs" {
		t.Fatalf("别的会话应仍看到全局定义：%+v", other)
	}
}

func TestSetAndClearSessionMCPServers(t *testing.T) {
	rt := &Runtime{mcpServers: map[string]config.MCPServerConfig{}}

	rt.SetSessionMCPServers("sess_1", map[string]config.MCPServerConfig{
		"editor": {Command: "/bin/editor"},
	})
	if got := mergedServers(rt, "sess_1"); len(got) != 1 {
		t.Fatalf("注入失败：%+v", got)
	}

	rt.ClearSessionMCPServers("sess_1")
	if got := mergedServers(rt, "sess_1"); len(got) != 0 {
		t.Fatalf("清理失败：%+v", got)
	}

	// 空 map 等价于清理；空 sessionID 是 no-op（不能 panic）。
	rt.SetSessionMCPServers("sess_2", map[string]config.MCPServerConfig{"x": {Command: "/bin/x"}})
	rt.SetSessionMCPServers("sess_2", nil)
	if got := mergedServers(rt, "sess_2"); len(got) != 0 {
		t.Fatalf("空 map 应等价于清理：%+v", got)
	}
	rt.SetSessionMCPServers("", map[string]config.MCPServerConfig{"y": {Command: "/bin/y"}})
}

func TestMCPToolsForSessionProject_InjectedServerToolsVisible(t *testing.T) {
	// 注入的 server 只要工具目录已就绪，就应当出现在该会话的工具面里。
	rt := &Runtime{
		mcpServers: map[string]config.MCPServerConfig{},
		sessionMCP: map[string]map[string]config.MCPServerConfig{
			"sess_1": {"editor": {Command: "/bin/editor"}},
		},
		mcpDiscovered: map[string][]mcp.DiscoveredTool{
			"editor": {{Name: "echo", Description: "echo"}},
		},
	}

	got := rt.mcpToolsForSessionProject("sess_1", "/p")
	if len(got) != 1 {
		t.Fatalf("注入 server 的工具未出现：%d", len(got))
	}
	if name := got[0].Metadata().Name; name != "mcp__editor__echo" {
		t.Fatalf("工具名 = %q", name)
	}

	// 别的会话看不到。
	if other := rt.mcpToolsForSessionProject("sess_2", "/p"); len(other) != 0 {
		t.Fatalf("注入 server 的工具泄漏到别的会话：%d", len(other))
	}
}
