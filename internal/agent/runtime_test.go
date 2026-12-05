package agent

import (
	"context"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

func TestRuntime_InitializationAndToolsCount(t *testing.T) {
	tmpDir := t.TempDir()

	// 隔离应用根目录：否则 SessStore 指向真实 ~/.cofellow/sessions，
	// EnsureDefaultSession 会按每次新的临时工作区名建一个空任务永久落盘。
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	// 隔离插件存储：默认会指向真实 ~/.zcode/cli/plugins，
	// 测试既不该读取用户已装插件，也不能通过启停写回真实配置。
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())

	ctx := context.Background()
	rt, err := NewRuntime(ctx, RuntimeConfig{
		WorkspacePath: tmpDir,
	})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()

	// 验证核心工具至少 18 个
	toolsList := rt.Registry.List()
	if len(toolsList) < 18 {
		t.Fatalf("expected at least 18 tools, got %d", len(toolsList))
	}

	toolNames := make(map[string]bool)
	for _, tl := range toolsList {
		toolNames[tl.Name] = true
	}

	expected := []string{
		"read", "write", "edit",
		"diff", "bash",
		"glob", "grep",
		"Skill",
		"EnterPlanMode", "ExitPlanMode", "AskUserQuestion",
		"Agent", "SendMessage",
		"CronCreate", "CronList", "CronDelete",
		"OffPeakCreate", "OffPeakList",
		"web_fetch",
		"WebSearch",
	}

	for _, exp := range expected {
		if !toolNames[exp] {
			t.Errorf("missing expected tool: %s", exp)
		}
	}

	// 验证 Tools() 导出方法与元数据 Category 自描述完整性
	rtTools := rt.Tools()
	if len(rtTools) != len(toolsList) {
		t.Fatalf("rt.Tools() len = %d, want %d", len(rtTools), len(toolsList))
	}
	for _, tmeta := range rtTools {
		if toolNames[tmeta.Name] && tmeta.Category == "" {
			t.Errorf("builtin tool %q has empty Category", tmeta.Name)
		}
	}

	// ToolSearch 必须注册且自身常驻：按需加载模式下它是模型取回 schema 的唯一入口。
	if !toolNames["ToolSearch"] {
		t.Fatal("ToolSearch must be registered")
	}
	for _, tmeta := range rtTools {
		if tmeta.Name == "ToolSearch" && tmeta.Deferrable {
			t.Fatal("ToolSearch must not be deferrable")
		}
		// 内置工具全部常驻：按需加载只针对 MCP/插件工具，
		// 若是内置工具被标成 Deferrable，模型每轮都会少一批常用工具。
		if toolNames[tmeta.Name] && tmeta.Deferrable && tmeta.Category != "MCP 工具" && tmeta.Category != "插件工具" {
			t.Errorf("builtin tool %q must not be deferrable", tmeta.Name)
		}
	}

	// 验证会话创建
	sess, err := rt.EnsureDefaultSession(tmpDir)
	if err != nil || sess == nil {
		t.Fatalf("EnsureDefaultSession failed: %v", err)
	}
	if sess.WorkspacePath != tmpDir {
		t.Errorf("expected session workspace %s, got %s", tmpDir, sess.WorkspacePath)
	}
}
