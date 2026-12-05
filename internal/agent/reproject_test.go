package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/tools"
)

// stubTool 是最小可注册工具（只用于注册表占位）。
type stubTool struct{ name string }

func (s stubTool) Metadata() tools.ToolMetadata { return tools.ToolMetadata{Name: s.name} }

func (s stubTool) Execute(context.Context, json.RawMessage) (string, error) { return "", nil }

// TestReprojectPluginsRemovesStaleTools 覆盖插件的禁用/卸载回归：
// 旧实现只用 Replace 覆盖新工具，从不移除已下线插件的 MCP 工具，
// 模型因此仍能调用一个指向已关闭子进程的 adapter（2026-11-27 复查发现）。
func TestReprojectPluginsRemovesStaleTools(t *testing.T) {
	rt := newTestRuntime(t)

	// 手工登记一条「上一轮投影出的插件工具」，模拟插件已下线后的残留。
	const staleName = "demo__old_tool"
	if err := rt.Registry.Replace(stubTool{name: staleName}); err != nil {
		t.Fatalf("seed stale tool: %v", err)
	}
	rt.pluginMu.Lock()
	rt.pluginToolNames = []string{staleName}
	rt.pluginMu.Unlock()

	if err := rt.ReprojectPlugins(context.Background()); err != nil {
		t.Fatalf("ReprojectPlugins: %v", err)
	}

	if _, ok := rt.Registry.Get(staleName); ok {
		t.Fatalf("stale plugin tool %q still registered after reprojection", staleName)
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
