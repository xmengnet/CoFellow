package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/tools"
)

// stubTool 是最小可注册工具（只用于注册表占位）。
type stubTool struct{ name string }

func (s stubTool) Metadata() tools.ToolMetadata { return tools.ToolMetadata{Name: s.name} }

func (s stubTool) Execute(context.Context, json.RawMessage) (string, error) { return "", nil }

// TestReprojectPluginsClearsStaleToolNames 覆盖插件的禁用/卸载回归：
// 重投影后 pluginToolNames 不能再记录已下线的工具。
//
// P2 起插件工具不再进全局 Registry，而是注入各会话自己的注册表，
// 所以“残留 adapter 留在全局表里”这条路径已不存在；这里保留名字簿记的断言。
func TestReprojectPluginsClearsStaleToolNames(t *testing.T) {
	rt := newTestRuntime(t)
	const staleName = "demo__old_tool"
	rt.pluginMu.Lock()
	rt.pluginToolNames = []string{staleName}
	rt.pluginMu.Unlock()

	if err := rt.ReprojectPlugins(context.Background()); err != nil {
		t.Fatalf("ReprojectPlugins: %v", err)
	}
	rt.pluginMu.RLock()
	names := append([]string(nil), rt.pluginToolNames...)
	rt.pluginMu.RUnlock()
	for _, name := range names {
		if name == staleName {
			t.Fatalf("pluginToolNames still records stale tool: %v", names)
		}
	}
}

// TestPluginToolsAreScopedPerWorkspace 锁定 P2 的核心：插件工具按执行目录
// 进入各自的会话注册表，不进全局 Registry，因此同名插件在两个项目可以并存。
func TestPluginToolsAreScopedPerWorkspace(t *testing.T) {
	rt := newTestRuntime(t)
	wsA, wsB := t.TempDir(), t.TempDir()
	rt.pluginTargetsMu.Lock()
	rt.pluginTargets = map[string]*pluginTarget{
		pluginTargetKey(wsA, ""): {execDir: wsA, tools: []tools.Tool{stubTool{name: "plugin__a_tool"}}},
		pluginTargetKey(wsB, ""): {execDir: wsB, tools: []tools.Tool{stubTool{name: "plugin__b_tool"}}},
	}
	rt.pluginTargetsMu.Unlock()

	has := func(reg *tools.Registry, name string) bool {
		if reg == nil {
			return false
		}
		_, ok := reg.Get(name)
		return ok
	}
	regA := rt.registryForWorkspace("", wsA, wsA)
	regB := rt.registryForWorkspace("", wsB, wsB)
	if !has(regA, "plugin__a_tool") || has(regA, "plugin__b_tool") {
		t.Error("workspace A's registry exposed the wrong plugin tools")
	}
	if !has(regB, "plugin__b_tool") || has(regB, "plugin__a_tool") {
		t.Error("workspace B's registry exposed the wrong plugin tools")
	}
	if has(rt.Registry, "plugin__a_tool") || has(rt.Registry, "plugin__b_tool") {
		t.Error("plugin tools must not be registered in the global registry")
	}
}

// TestReprojectPluginsSyncsSessionRunners 覆盖「插件变更对已打开会话生效」：
// 旧实现只更新主 TurnLoop 的 SkillsPrompt，多会话 runner 用的仍是旧技能清单。
func TestReprojectPluginsSyncsSessionRunners(t *testing.T) {
	rt := newTestRuntime(t)
	runner := rt.NewSessionRunner("sess_reproject", t.TempDir())
	if runner == nil {
		t.Fatal("NewSessionRunner returned nil")
	}

	// 先确认初始状态里没有插件技能。
	if prompt := runnerSkillsPrompt(t, rt, "sess_reproject"); strings.Contains(prompt, "plugin-demo-skill") {
		t.Fatalf("unexpected plugin skill before install: %q", prompt)
	}

	installSkillOnlyPlugin(t, rt)

	if err := rt.ReprojectPlugins(context.Background()); err != nil {
		t.Fatalf("ReprojectPlugins: %v", err)
	}

	// 1. 注册表侧：插件技能已进入 Runtime 的技能清单。
	if _, ok := rt.SkillReg.Get("plugin-demo-skill"); !ok {
		t.Fatal("plugin skill not registered after reprojection")
	}
	// 2. 会话侧：已打开的 runner 必须拿到新提示词（否则 / 菜单与模型看到两套清单）。
	if prompt := runnerSkillsPrompt(t, rt, "sess_reproject"); !strings.Contains(prompt, "plugin-demo-skill") {
		t.Fatalf("session runner skills prompt not refreshed: %q", prompt)
	}
}

// runnerSkillsPrompt 读取指定会话 runner 的当前技能清单提示词。
// runnerFor 返回 TurnRunner 接口，而 interface 没有 SkillsPrompt；这里通过
// Runtime 的 sessionRunner 表拿到具体 TurnLoop（同包可见）。
func runnerSkillsPrompt(t *testing.T, rt *Runtime, sessionID string) string {
	t.Helper()
	rt.runnersMu.RLock()
	defer rt.runnersMu.RUnlock()
	for key, runner := range rt.sessionRunners {
		if !strings.HasPrefix(key, sessionID+"\x00") {
			continue
		}
		if lp, ok := runner.(*loop.TurnLoop); ok {
			return lp.SkillsPrompt()
		}
	}
	t.Fatalf("no runner found for session %q", sessionID)
	return ""
}

// installSkillOnlyPlugin 在 Runtime 的插件目录里装一个只含技能的插件并启用它。
// 不声明 MCP，因此投影不需要启动任何子进程，测试与网络无关。
func installSkillOnlyPlugin(t *testing.T, rt *Runtime) {
	t.Helper()
	root := rt.PluginStore.BaseDir()
	pluginDir := filepath.Join(root, "cache", "zcode-plugins-official", "demo-skill-plugin", "1.0.0")
	writeTestFile(t, filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"),
		`{"name":"demo-skill-plugin","version":"1.0.0","skills":"skills"}`)
	writeTestFile(t, filepath.Join(pluginDir, "skills", "demo", "SKILL.md"),
		"---\nname: plugin-demo-skill\ndescription: demo skill\n---\nbody")

	if err := rt.PluginStore.SaveInstalled(&plugin.InstalledPluginRecord{
		ID:          "demo-skill-plugin@zcode-plugins-official",
		Name:        "demo-skill-plugin",
		Marketplace: plugin.OfficialMarketplaceID,
		Version:     "1.0.0",
		InstallPath: pluginDir,
		Enabled:     true,
		Scope:       "user",
	}); err != nil {
		t.Fatalf("save installed: %v", err)
	}
}

// writeTestFile 创建父目录并写入文件。
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestSetWorkspaceForAppliesProjectPluginOverrides 验证项目级启停覆盖会随
// SetWorkspaceFor 重新投影：项目 A 关闭插件后技能消失，切到项目 B 恢复。
func TestSetWorkspaceForAppliesProjectPluginOverrides(t *testing.T) {
	rt := newTestRuntime(t)
	installSkillOnlyPlugin(t, rt)

	const pluginID = "demo-skill-plugin@zcode-plugins-official"
	workspaceA := t.TempDir()
	workspaceB := t.TempDir()

	if err := rt.PluginStore.SetPluginEnabledForWorkspace(workspaceA, pluginID, false); err != nil {
		t.Fatalf("set project override: %v", err)
	}

	if err := rt.SetWorkspaceFor(workspaceA, workspaceA); err != nil {
		t.Fatalf("SetWorkspaceFor A: %v", err)
	}
	if _, ok := rt.SkillReg.Get("plugin-demo-skill"); ok {
		t.Fatal("plugin skill should be hidden in workspace A")
	}

	if err := rt.SetWorkspaceFor(workspaceB, workspaceB); err != nil {
		t.Fatalf("SetWorkspaceFor B: %v", err)
	}
	if _, ok := rt.SkillReg.Get("plugin-demo-skill"); !ok {
		t.Fatal("plugin skill should be visible in workspace B")
	}
}

// TestPluginTargetsAreScopedPerSession: 同一执行目录的两个会话各有自己的
// 插件投影/子进程池（原版插件 MCP 默认 session isolation），互不覆盖。
func TestPluginTargetsAreScopedPerSession(t *testing.T) {
	rt := newTestRuntime(t)
	ws := t.TempDir()
	rt.pluginTargetsMu.Lock()
	rt.pluginTargets = map[string]*pluginTarget{
		pluginTargetKey(ws, "sess-a"): {execDir: ws, project: ws, tools: []tools.Tool{stubTool{name: "plugin__a"}}},
		pluginTargetKey(ws, "sess-b"): {execDir: ws, project: ws, tools: []tools.Tool{stubTool{name: "plugin__b"}}},
	}
	rt.pluginTargetsMu.Unlock()

	has := func(reg *tools.Registry, name string) bool {
		if reg == nil {
			return false
		}
		_, ok := reg.Get(name)
		return ok
	}
	regA := rt.registryForWorkspace("sess-a", ws, ws)
	regB := rt.registryForWorkspace("sess-b", ws, ws)
	if !has(regA, "plugin__a") || has(regA, "plugin__b") {
		t.Error("session A saw the wrong plugin tools")
	}
	if !has(regB, "plugin__b") || has(regB, "plugin__a") {
		t.Error("session B saw the wrong plugin tools")
	}
}

// TestPluginTargetCloseDrainsInFlight: force 重投影关闭旧 target 时，
// 必须等在途插件工具调用结束（最多 pluginTargetDrainTimeout），
// 不能像旧实现那样直接关掉别的会话正在用的子进程。
func TestPluginTargetCloseDrainsInFlight(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	tool := &blockingTool{started: started, release: release}
	target := &pluginTarget{}
	target.tools = wrapPluginTargetTools([]tools.Tool{tool}, target)

	done := make(chan struct{})
	go func() {
		_, _ = target.tools[0].Execute(context.Background(), nil)
		close(done)
	}()
	<-started

	closed := make(chan struct{})
	go func() {
		target.close()
		close(closed)
	}()

	select {
	case <-closed:
		t.Fatal("close returned while a plugin tool call was still in flight")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("tool call did not finish")
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("close did not finish after the in-flight call drained")
	}
}

type blockingTool struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingTool) Metadata() tools.ToolMetadata { return tools.ToolMetadata{Name: "blocking"} }

func (b *blockingTool) Execute(context.Context, json.RawMessage) (string, error) {
	close(b.started)
	<-b.release
	return "ok", nil
}
